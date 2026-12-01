// Copyright 2026 c-fraser
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Command unssh finds SSH config files whose hosts haven't shown up in bash/zsh history recently,
// then archives or deletes them.
//
// It walks ~/.ssh/config and every file it pulls in via Include, collects the Host aliases each
// file defines, and looks for those aliases in bash/zsh history. A file is stale when none of its
// hosts were used since the cutoff and the file itself wasn't modified since then. Hosts reached
// only as a ProxyJump/ProxyCommand hop inherit the last-used time of the hosts that go through
// them.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"github.com/kevinburke/ssh_config"
	"github.com/spf13/cobra"
)

// version is the application version, overridden at release time via
// -ldflags "-X main.version=...".
var version = "0.1.0"

// main is the entry point into the unssh application.
func main() {
	var opts options
	cmd := &cobra.Command{
		Use:     "unssh",
		Version: version,
		Short: "Finds SSH config files whose hosts haven't shown up in bash/zsh history recently, " +
			"then archives or deletes them",
		Long: `Finds SSH config files whose hosts haven't shown up in bash/zsh history recently, then
archives or deletes them.

Walks ~/.ssh/config and every file it pulls in via Include, collects the Host aliases each file
defines, and looks for those aliases in bash/zsh history. A file is stale when none of its hosts
were used since the cutoff and the file itself wasn't modified since then. Hosts reached only as a
ProxyJump/ProxyCommand hop inherit the last-used time of the hosts that go through them.

Only shell history is checked, so hosts reached only from an IDE, cron, or a trimmed history file
will appear unused. Review the dry run first, and prefer --archive over --delete.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         func(*cobra.Command, []string) error { return run(opts) },
	}
	f := cmd.Flags()
	f.StringVarP(&opts.config, "config", "c", "~/.ssh/config", "main SSH config")
	f.StringArrayVarP(&opts.histories, "history", "H", nil,
		"history file to scan, repeatable (default $HISTFILE, zsh and bash)")
	f.IntVarP(&opts.days, "days", "d", 180, "unused for this many days counts as stale")
	f.StringVar(&opts.archive, "archive", "", "move flagged files into `DIR`")
	f.BoolVar(&opts.delete, "delete", false, "delete flagged files")
	f.BoolVarP(&opts.yes, "yes", "y", false, "don't ask before moving or deleting")
	cmd.MarkFlagsMutuallyExclusive("archive", "delete")
	if err := cmd.Execute(); err != nil {
		os.Exit(1)
	}
}

// options holds the command line flags.
type options struct {
	config    string
	histories []string
	days      int
	archive   string
	delete    bool
	yes       bool
}

// run reports every config file's status, then archives or deletes the stale and orphaned
// ones if asked to.
func run(opts options) error {
	if opts.days < 0 {
		return errors.New("--days must not be negative")
	}
	histories := defaultHistories()
	if len(opts.histories) > 0 {
		histories = nil
		for _, h := range opts.histories {
			histories = append(histories, expandHome(h))
		}
	}
	if len(histories) == 0 {
		return errors.New("no history files found, pass one with --history")
	}
	// a missed history file makes every host it holds look unused, so show what was read
	lipgloss.Fprint(os.Stderr, statusStyles["global"].Render(
		"scanning "+strings.Join(histories, ", ")), "\n\n")

	cfg, err := parseConfig(expandHome(opts.config))
	if err != nil {
		return err
	}
	tokens, err := tokenLastUsed(histories)
	if err != nil {
		return err
	}
	cutoff := time.Now().AddDate(0, 0, -opts.days)
	reports := analyze(cfg, tokens, cutoff)
	printReport(reports, cfg.root)

	var targets []string
	for _, r := range reports {
		if r.status == "stale" || r.status == "orphan" {
			targets = append(targets, r.path)
		}
	}
	if len(targets) == 0 || (opts.archive == "" && !opts.delete) {
		return nil
	}
	archive := expandHome(opts.archive)
	if !opts.yes {
		verb := fmt.Sprintf("Delete %d files", len(targets))
		if archive != "" {
			verb = fmt.Sprintf("Move %d files to %s", len(targets), archive)
		}
		fmt.Fprintf(os.Stderr, "%s? [y/N] ", verb)
		answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			return errors.New("aborted")
		}
	}
	if archive != "" {
		if err := os.MkdirAll(archive, 0o755); err != nil {
			return err
		}
	}
	for _, p := range targets {
		if archive == "" {
			if err := os.Remove(p); err != nil {
				return err
			}
			continue
		}
		dest := filepath.Join(archive, filepath.Base(p))
		if _, err := os.Lstat(dest); err == nil {
			fmt.Fprintf(os.Stderr, "skipping %s: %s exists\n", p, dest)
		} else if err := move(p, dest); err != nil {
			return err
		}
	}
	return nil
}

// move renames src to dest, copying then removing src when they're on different filesystems,
// e.g. an archive on another mount.
func move(src, dest string) error {
	err := os.Rename(src, dest)
	if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return errors.Join(err, os.Remove(dest))
	}
	if err := f.Close(); err != nil {
		return errors.Join(err, os.Remove(dest))
	}
	// keep the mtime so the archived file still shows when it was last edited
	if err := os.Chtimes(dest, info.ModTime(), info.ModTime()); err != nil {
		return err
	}
	return os.Remove(src)
}

// defaultHistories returns the existing shell history files: $HISTFILE, then the usual zsh and
// bash locations.
func defaultHistories() []string {
	candidates := []string{os.Getenv("HISTFILE")}
	if zdot := os.Getenv("ZDOTDIR"); zdot != "" {
		candidates = append(candidates, filepath.Join(zdot, ".zsh_history"))
	}
	candidates = append(candidates, "~/.zsh_history", "~/.histfile", "~/.bash_history")
	var found []string
	for _, c := range candidates {
		if c == "" {
			continue
		}
		p, err := filepath.Abs(expandHome(c))
		if info, statErr := os.Stat(p); err == nil && statErr == nil && info.Mode().IsRegular() &&
			!slices.Contains(found, p) {
			found = append(found, p)
		}
	}
	return found
}

// expandHome replaces a leading ~ in p with the user's home directory.
func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, p[1:])
	}
	return p
}

// config is an SSH config file along with everything it includes.
type config struct {
	// root is the absolute path of the main config file.
	root string
	// files are the absolute paths of the root and every included file, in visit order.
	files []string
	// blocks are the Host and Match blocks across all files.
	blocks []block
	// includeGlobs are the resolved Include patterns, used to find orphaned files.
	includeGlobs []string
}

// block is a single Host or Match block and the file it came from.
type block struct {
	file string
	host *ssh_config.Host
	// jumps are the hosts this block connects through via ProxyJump or ProxyCommand.
	jumps []string
}

// minLiteralChars is how many literal characters a wildcard pattern needs before it counts as
// evidence of use, otherwise "Host *" would match every word in history.
const minLiteralChars = 3

// evidencePatterns returns the positive patterns specific enough to look for in history.
func (b block) evidencePatterns() []string {
	var out []string
	for _, p := range b.host.Patterns {
		s := p.String()
		literal := strings.NewReplacer("*", "", "?", "").Replace(s)
		if !strings.HasPrefix(s, "!") && len(literal) >= minLiteralChars {
			out = append(out, s)
		}
	}
	return out
}

// parseConfig parses the SSH config at root, following Include directives the way ssh does.
func parseConfig(root string) (*config, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	cfg := &config{root: root}
	seen := map[string]bool{}

	var visit func(string) error
	visit = func(file string) error {
		if info, err := os.Stat(file); seen[file] || err != nil || !info.Mode().IsRegular() {
			return nil
		}
		seen[file] = true
		parsed, includes, err := decodeFile(file)
		if err != nil {
			return err
		}
		cfg.files = append(cfg.files, file)
		for _, h := range parsed.Hosts {
			b := block{file: file, host: h}
			for _, node := range h.Nodes {
				if kv, ok := node.(*ssh_config.KV); ok {
					b.jumps = append(b.jumps, jumpHosts(kv)...)
				}
			}
			cfg.blocks = append(cfg.blocks, b)
		}
		for _, d := range includes {
			// like ssh, relative includes in a user config are relative to ~/.ssh
			g := expandHome(d)
			if !filepath.IsAbs(g) {
				g = filepath.Join(home, ".ssh", g)
			}
			cfg.includeGlobs = append(cfg.includeGlobs, g)
			matches, _ := filepath.Glob(g)
			for _, m := range matches {
				if err := visit(m); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return cfg, visit(root)
}

// directiveRE splits a config line into its keyword and arguments.
var directiveRE = regexp.MustCompile(`^\s*([A-Za-z]+)(?:\s*=\s*|\s+)(.*)$`)

// decodeFile parses the SSH config at file, returning its Include arguments separately.
//
// ssh_config follows Include itself and fails the whole parse on any Match criterion besides
// "all" and "host", so a single "Match exec" anywhere would make every config unusable. The file
// is rewritten before decoding so that Include lines are dropped (parseConfig follows them),
// "Match host X" becomes "Host X", and other Match blocks become "Match all", which carries no
// evidence of use. Host lines are lowercased since ssh matches host names case-insensitively.
func decodeFile(file string) (*ssh_config.Config, []string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, err
	}
	lines := strings.Split(string(data), "\n")
	var includes []string
	for i, line := range lines {
		m := directiveRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		args, _, _ := strings.Cut(m[2], "#")
		fields := strings.Fields(args)
		switch strings.ToLower(m[1]) {
		case "host":
			lines[i] = strings.ToLower(line)
		case "match":
			if len(fields) == 2 && strings.EqualFold(fields[0], "host") {
				lines[i] = "Host " + strings.ToLower(strings.ReplaceAll(fields[1], ",", " "))
			} else {
				lines[i] = "Match all"
			}
		case "include":
			includes = append(includes, fields...)
			lines[i] = ""
		}
	}
	cfg, err := ssh_config.DecodeBytes([]byte(strings.Join(lines, "\n")))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", file, err)
	}
	return cfg, includes, nil
}

// jumpHosts returns the hosts a ProxyJump or ProxyCommand option connects through.
func jumpHosts(kv *ssh_config.KV) []string {
	var hosts []string
	value := strings.ToLower(kv.Value)
	switch strings.ToLower(kv.Key) {
	case "proxyjump":
		for hop := range strings.SplitSeq(value, ",") {
			hop = strings.TrimPrefix(strings.TrimSpace(hop), "ssh://")
			hop = hop[strings.LastIndex(hop, "@")+1:]
			hop, _, _ = strings.Cut(hop, ":")
			if hop != "" && !strings.EqualFold(hop, "none") {
				hosts = append(hosts, hop)
			}
		}
	case "proxycommand":
		// free-form, so keep every token and let block matching decide
		for _, t := range tokenRE.FindAllString(value, -1) {
			if !strings.HasPrefix(t, "-") {
				hosts = append(hosts, t)
			}
		}
	}
	return hosts
}

var (
	// tokenRE matches the characters that can appear in a host alias. Anything else separates
	// tokens, so "rocky@host", "host:/path" and "ssh://host:22" all yield "host", while
	// "host.conf" stays one token and doesn't count as a use of "host".
	tokenRE = regexp.MustCompile(`[A-Za-z0-9_.\-]+`)
	// zshHeaderRE matches a zsh extended history entry, ": <start>:<duration>;<command>".
	zshHeaderRE = regexp.MustCompile(`(?s)^: (\d+):\d+;(.*)$`)
	// bashTSRE matches the "#<epoch>" line bash writes before a command when HISTTIMEFORMAT is set.
	bashTSRE = regexp.MustCompile(`^#(\d{9,})$`)
)

// tokenLastUsed maps every lowercased word in the history files to the last time it appeared.
// Every command counts, not just ssh, so hosts used via scp, rsync, ansible, git, etc. are found
// too.
func tokenLastUsed(histories []string) (map[string]time.Time, error) {
	last := map[string]time.Time{}
	for _, h := range histories {
		entries, err := readHistory(h)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			for _, tok := range tokenRE.FindAllString(strings.ToLower(e.cmd), -1) {
				if last[tok].Before(e.ts) {
					last[tok] = e.ts
				}
			}
		}
	}
	return last, nil
}

// entry is a single shell history command and when it ran.
type entry struct {
	ts  time.Time
	cmd string
}

// readHistory parses zsh and bash history. Entries carry the timestamps of zsh extended history
// or bash's HISTTIMEFORMAT when present, otherwise the file's mtime, which is the latest they
// could have run and so never makes a host look older than it is.
func readHistory(file string) ([]entry, error) {
	info, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var entries []entry
	var pending time.Time
	continued := false
	for line := range strings.SplitSeq(string(unmetafy(data)), "\n") {
		if continued && len(entries) > 0 {
			entries[len(entries)-1].cmd += "\n" + line
		} else if m := zshHeaderRE.FindStringSubmatch(line); m != nil {
			entries = append(entries, entry{unix(m[1]), m[2]})
		} else if m := bashTSRE.FindStringSubmatch(line); m != nil {
			pending, continued = unix(m[1]), false
			continue
		} else {
			ts := pending
			if ts.IsZero() {
				ts = info.ModTime()
			}
			entries = append(entries, entry{ts, line})
			pending = time.Time{}
		}
		continued = strings.HasSuffix(line, `\`)
	}
	return entries, nil
}

// unmetafy undoes zsh's history encoding, which writes some bytes as 0x83 followed by byte^0x20.
// It mirrors zsh's own unmetafy, the inverse of the metafy it applies when saving history.
func unmetafy(data []byte) []byte {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); i++ {
		if data[i] == 0x83 && i+1 < len(data) {
			i++
			out = append(out, data[i]^0x20)
		} else {
			out = append(out, data[i])
		}
	}
	return out
}

// unix converts a string of epoch seconds to a time.
func unix(s string) time.Time {
	n, _ := strconv.ParseInt(s, 10, 64)
	return time.Unix(n, 0)
}

// report is the analysis result for a single config file.
type report struct {
	path string
	// hosts counts the patterns usage could be measured against.
	hosts int
	// lastUsed is when any of the file's hosts last appeared in history, zero if never.
	lastUsed time.Time
	mtime    time.Time
	// status is "stale", "keep", "orphan" or "global".
	status string
}

// analyze determines each included file's status, plus any orphaned files:
//   - stale: no host used, and the file not modified, since the cutoff
//   - keep: a host was used, or the file was modified, since the cutoff
//   - global: only has patterns like "Host *", so usage can't be measured; never flagged
//   - orphan: in an Include directory but not loaded by any Include (see findOrphans)
func analyze(cfg *config, tokens map[string]time.Time, cutoff time.Time) []report {
	used := blockLastUsed(cfg, tokens)
	var reports []report
	for _, file := range cfg.files {
		// the main config is never a candidate for removal
		if file == cfg.root {
			continue
		}
		r := report{path: file}
		for i, b := range cfg.blocks {
			// blocks like "Host *" match every ProxyJump hop, so their time says nothing
			if n := len(b.evidencePatterns()); b.file == file && n > 0 {
				r.hosts += n
				if r.lastUsed.Before(used[i]) {
					r.lastUsed = used[i]
				}
			}
		}
		if info, err := os.Stat(file); err == nil {
			r.mtime = info.ModTime()
		}
		switch {
		case r.hosts == 0:
			// nothing usage could be measured against, e.g. a file of "Host *" defaults
			r.status = "global"
		// a recently modified file is kept, so a newly added host isn't flagged before its first use
		case r.lastUsed.Before(cutoff) && r.mtime.Before(cutoff):
			r.status = "stale"
		default:
			r.status = "keep"
		}
		reports = append(reports, r)
	}
	return append(reports, findOrphans(cfg)...)
}

// blockLastUsed returns when each block was last used, directly in history or as a hop for
// another block.
func blockLastUsed(cfg *config, tokens map[string]time.Time) []time.Time {
	used := make([]time.Time, len(cfg.blocks))
	bump := func(i int, ts time.Time) bool {
		if used[i].Before(ts) {
			used[i] = ts
			return true
		}
		return false
	}
	for i, b := range cfg.blocks {
		for _, p := range b.evidencePatterns() {
			// host.Matches applies ssh's matching rules, so a negated pattern like the
			// "!web-test" in "Host web-* !web-test" excludes that host from the block
			if !strings.ContainsAny(p, "*?") {
				if ts, ok := tokens[p]; ok && b.host.Matches(p) {
					bump(i, ts)
				}
				continue
			}
			for tok, ts := range tokens {
				if ok, _ := path.Match(p, tok); ok && b.host.Matches(tok) {
					bump(i, ts)
				}
			}
		}
	}

	// a hop is as recently used as anything that goes through it, transitively, so a bastion is
	// kept for as long as any host behind it is
	for changed := true; changed; {
		changed = false
		for i, b := range cfg.blocks {
			if used[i].IsZero() {
				continue
			}
			for _, hop := range b.jumps {
				for j, target := range cfg.blocks {
					if j != i && target.host.Matches(hop) && bump(j, used[i]) {
						changed = true
					}
				}
			}
		}
	}
	return used
}

// findOrphans reports SSH configs next to wildcard Include targets that no Include matches, e.g.
// editor backups.
func findOrphans(cfg *config) []report {
	included := map[string]bool{}
	for _, f := range cfg.files {
		included[f] = true
	}
	var dirs []string
	for _, g := range cfg.includeGlobs {
		d := filepath.Dir(g)
		// only a wildcard name like "config.d/*.conf" marks a directory as dedicated to SSH
		// configs, while a single file like "~/.orbstack/ssh/config" sits next to keys and other
		// tool state. The main config's directory is never swept either, since it holds keys and known_hosts
		if strings.ContainsAny(filepath.Base(g), "*?[") && !strings.ContainsAny(d, "*?[") &&
			d != filepath.Dir(cfg.root) && !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	slices.Sort(dirs)
	var found []report
	for _, d := range dirs {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			p := filepath.Join(d, e.Name())
			info, err := e.Info()
			if err == nil && info.Mode().IsRegular() && !included[p] && isConfig(p) {
				found = append(found, report{path: p, mtime: info.ModTime(), status: "orphan"})
			}
		}
	}
	return found
}

// isConfig reports whether the file at p is an SSH config with at least one host specific
// enough to measure, so keys, certificates, known_hosts and other files that share a config
// directory are never orphans.
func isConfig(p string) bool {
	parsed, _, err := decodeFile(p)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(parsed.Hosts, func(h *ssh_config.Host) bool {
		return len(block{host: h}.evidencePatterns()) > 0
	})
}

// printReport renders the reports as a table, followed by a count of each status.
func printReport(reports []report, root string) {
	// sorted by status name, which puts the flagged files last, right above the summary
	shown := slices.Clone(reports)
	slices.SortFunc(shown, func(a, b report) int {
		if c := strings.Compare(a.status, b.status); c != 0 {
			return c
		}
		if c := a.lastUsed.Compare(b.lastUsed); c != 0 {
			return c
		}
		return strings.Compare(a.path, b.path)
	})

	if len(shown) > 0 {
		base := filepath.Dir(root)
		t := table.New().
			Border(lipgloss.NormalBorder()).
			BorderTop(false).BorderBottom(false).BorderLeft(false).BorderRight(false).
			BorderColumn(false).
			Headers("STATUS", "LAST USED", "MODIFIED", "HOSTS", "FILE").
			StyleFunc(func(row, col int) lipgloss.Style {
				s := lipgloss.NewStyle()
				switch {
				case row == table.HeaderRow:
					s = s.Bold(true)
				case col == 0:
					s = statusStyles[shown[row].status]
				case col == 3:
					s = s.Align(lipgloss.Right)
				}
				if col < 4 {
					s = s.PaddingRight(2)
				}
				return s
			})
		for _, r := range shown {
			display := r.path
			if rel, err := filepath.Rel(base, r.path); err == nil && !strings.HasPrefix(rel, "..") {
				display = rel
			}
			t.Row(r.status, fmtTime(r.lastUsed), fmtTime(r.mtime), strconv.Itoa(r.hosts), display)
		}
		lipgloss.Println(t)
	}

	var counts []string
	for _, s := range statuses {
		n := 0
		for _, r := range reports {
			if r.status == s {
				n++
			}
		}
		if n > 0 {
			counts = append(counts, statusStyles[s].Render(fmt.Sprintf("%d %s", n, s)))
		}
	}
	if len(counts) == 0 {
		fmt.Fprintln(os.Stderr, "no included config files")
		return
	}
	lipgloss.Fprintln(os.Stderr, "\n"+strings.Join(counts, ", "))
}

var (
	// statuses lists every status in the order the summary shows them.
	statuses = []string{"stale", "orphan", "keep", "global"}
	// statusStyles colors each status in the report.
	statusStyles = map[string]lipgloss.Style{
		"stale":  lipgloss.NewStyle().Foreground(lipgloss.Red),
		"orphan": lipgloss.NewStyle().Foreground(lipgloss.Magenta),
		"keep":   lipgloss.NewStyle().Foreground(lipgloss.Green),
		"global": lipgloss.NewStyle().Faint(true),
	}
)

// fmtTime formats t as a date, or "never" for the zero time.
func fmtTime(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.Format(time.DateOnly)
}
