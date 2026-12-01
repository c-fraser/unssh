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

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kevinburke/ssh_config"
)

func TestExpandHome(t *testing.T) {
	t.Setenv("HOME", "/home/test")
	for in, want := range map[string]string{
		"~":           "/home/test",
		"~/.ssh":      "/home/test/.ssh",
		"~other/.ssh": "~other/.ssh",
		"/etc/ssh":    "/etc/ssh",
		"rel/~/x":     "rel/~/x",
	} {
		if got := expandHome(in); got != want {
			t.Errorf("expandHome(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEvidencePatterns(t *testing.T) {
	for line, want := range map[string][]string{
		"Host *":                     nil,
		"Host a? db":                 nil,
		"Host web-* !web-test":       {"web-*"},
		"Host bastion prod.example":  {"bastion", "prod.example"},
		"Host *.internal.example.io": {"*.internal.example.io"},
	} {
		cfg, err := ssh_config.DecodeBytes([]byte(line + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		// index 0 is the implicit "Host *" ssh_config adds to every file
		got := block{host: cfg.Hosts[1]}.evidencePatterns()
		if !slices.Equal(got, want) {
			t.Errorf("%q: got %v, want %v", line, got, want)
		}
	}
}

func TestDecodeFile(t *testing.T) {
	dir := t.TempDir()
	p := write(t, dir, "config", `Include config.d/*  other # trailing
Host BASTION Web
  User me
Match host db,cache
  User db
Match exec "test -f /x" user root
  User x
Match all
  User y
`, now)
	cfg, includes, err := decodeFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(includes, []string{"config.d/*", "other"}) {
		t.Errorf("includes = %v", includes)
	}
	var patterns []string
	for _, h := range cfg.Hosts {
		for _, pat := range h.Patterns {
			patterns = append(patterns, pat.String())
		}
	}
	// unsupported Match criteria become "Match all", which ssh_config reads as "*"
	want := []string{"*", "bastion", "web", "db", "cache", "*", "*"}
	if !slices.Equal(patterns, want) {
		t.Errorf("patterns = %v, want %v", patterns, want)
	}
}

func TestJumpHosts(t *testing.T) {
	for _, tc := range []struct {
		key, value string
		want       []string
	}{
		{"ProxyJump", "Bastion", []string{"bastion"}},
		{"ProxyJump", "user@hop1:2222, ssh://u@hop2:22", []string{"hop1", "hop2"}},
		{"ProxyJump", "none", nil},
		{"ProxyCommand", "ssh -W %h:%p -q jump", []string{"ssh", "h", "p", "jump"}},
		{"User", "bastion", nil},
	} {
		got := jumpHosts(&ssh_config.KV{Key: tc.key, Value: tc.value})
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s %q: got %v, want %v", tc.key, tc.value, got, tc.want)
		}
	}
}

func TestUnmetafy(t *testing.T) {
	in := []byte{'a', 0x83, 0xa3, 'b', 0x83}
	// a trailing 0x83 has nothing to decode, so it's kept as is
	want := []byte{'a', 0x83, 'b', 0x83}
	if got := unmetafy(in); !slices.Equal(got, want) {
		t.Errorf("got %x, want %x", got, want)
	}
}

func TestReadHistory(t *testing.T) {
	dir := t.TempDir()
	mtime := time.Unix(1_700_000_000, 0)
	for _, tc := range []struct {
		name, content string
		want          []entry
	}{
		{
			name:    "zsh extended",
			content: ": 1600000000:0;ssh alpha\n: 1600000100:5;echo one \\\nscp beta:/x .\n",
			want: []entry{
				{time.Unix(1600000000, 0), "ssh alpha"},
				{time.Unix(1600000100, 0), "echo one \\\nscp beta:/x ."},
				{mtime, ""},
			},
		},
		{
			name:    "bash timestamps",
			content: "#1600000000\nssh alpha\nssh beta\n",
			want: []entry{
				{time.Unix(1600000000, 0), "ssh alpha"},
				{mtime, "ssh beta"},
				{mtime, ""},
			},
		},
		{
			name:    "plain",
			content: "ssh gamma",
			want:    []entry{{mtime, "ssh gamma"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := write(t, dir, tc.name, tc.content, mtime)
			got, err := readHistory(p)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if !got[i].ts.Equal(tc.want[i].ts) || got[i].cmd != tc.want[i].cmd {
					t.Errorf("entry %d = %v, want %v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestTokenLastUsed(t *testing.T) {
	dir := t.TempDir()
	h1 := write(t, dir, "h1", ": 100:0;ssh rocky@Alpha\n: 300:0;rsync x alpha:/tmp\n", now)
	h2 := write(t, dir, "h2", ": 200:0;cat alpha.conf; ssh ssh://beta:22\n", now)
	tokens, err := tokenLastUsed([]string{h1, h2})
	if err != nil {
		t.Fatal(err)
	}
	for tok, want := range map[string]int64{"alpha": 300, "beta": 200, "alpha.conf": 200} {
		if got := tokens[tok]; !got.Equal(time.Unix(want, 0)) {
			t.Errorf("%s = %v, want %v", tok, got, time.Unix(want, 0))
		}
	}
	if _, err := tokenLastUsed([]string{filepath.Join(dir, "missing")}); err == nil {
		t.Error("expected an error for a missing history file")
	}
}

func TestParseConfigFollowsIncludes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	write(t, dir, ".ssh/config.d/a.conf", "Host a-host\nInclude "+dir+"/.ssh/config\n", now)
	write(t, dir, ".ssh/config.d/b.conf", "Host b-host\n", now)
	write(t, dir, ".ssh/extra", "Host extra-host\n", now)
	root := write(t, dir, ".ssh/config", "Include config.d/*.conf ~/.ssh/extra missing\n", now)

	cfg, err := parseConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		root,
		filepath.Join(dir, ".ssh/config.d/a.conf"),
		filepath.Join(dir, ".ssh/config.d/b.conf"),
		filepath.Join(dir, ".ssh/extra"),
	}
	// the include cycle back to the root config must not revisit it
	if !slices.Equal(cfg.files, want) {
		t.Errorf("files = %v, want %v", cfg.files, want)
	}
	if !slices.Contains(cfg.includeGlobs, filepath.Join(dir, ".ssh/config.d/*.conf")) {
		t.Errorf("includeGlobs = %v", cfg.includeGlobs)
	}
}

func TestAnalyze(t *testing.T) {
	recent := now.AddDate(0, 0, -1)
	for _, tc := range []struct {
		name   string
		files  map[string]string
		mtime  time.Time
		tokens map[string]time.Time
		want   map[string]string
	}{
		{
			name:   "recent use keeps a file",
			files:  map[string]string{"a.conf": "Host alpha\n", "b.conf": "Host beta\n"},
			mtime:  old,
			tokens: map[string]time.Time{"alpha": recent, "beta": old},
			want:   map[string]string{"a.conf": "keep", "b.conf": "stale"},
		},
		{
			name:  "recent modification keeps an unused file",
			files: map[string]string{"a.conf": "Host alpha\n"},
			mtime: recent,
			want:  map[string]string{"a.conf": "keep"},
		},
		{
			name:   "wildcard-only file is global",
			files:  map[string]string{"g.conf": "Host *\n  ServerAliveInterval 60\nHost a?\n"},
			mtime:  old,
			tokens: map[string]time.Time{},
			want:   map[string]string{"g.conf": "global"},
		},
		{
			name:   "wildcard pattern matches history",
			files:  map[string]string{"w.conf": "Host web-*\n"},
			mtime:  old,
			tokens: map[string]time.Time{"web-01": recent},
			want:   map[string]string{"w.conf": "keep"},
		},
		{
			name:   "negated pattern excludes a host",
			files:  map[string]string{"w.conf": "Host web-* !web-test\n"},
			mtime:  old,
			tokens: map[string]time.Time{"web-test": recent},
			want:   map[string]string{"w.conf": "stale"},
		},
		{
			name: "hop inherits use transitively",
			files: map[string]string{
				"bastion.conf": "Host bastion\n",
				"mid.conf":     "Host mid\n  ProxyJump bastion\n",
				"app.conf":     "Host app\n  ProxyCommand ssh -W %h:%p mid\n",
			},
			mtime:  old,
			tokens: map[string]time.Time{"app": recent},
			want: map[string]string{
				"bastion.conf": "keep",
				"mid.conf":     "keep",
				"app.conf":     "keep",
			},
		},
		{
			name:   "host matching is case-insensitive",
			files:  map[string]string{"a.conf": "Host Alpha\n"},
			mtime:  old,
			tokens: map[string]time.Time{"alpha": recent},
			want:   map[string]string{"a.conf": "keep"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := analyzeFixture(t, tc.files, tc.mtime, tc.tokens)
			// the root config is never reported
			if _, ok := got["config"]; ok {
				t.Error("root config was reported")
			}
			delete(got, "config")
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for name, want := range tc.want {
				if got[name] != want {
					t.Errorf("%s = %q, want %q", name, got[name], want)
				}
			}
		})
	}
}

func TestFindOrphans(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	write(t, dir, ".ssh/config.d/a.conf", "Host alpha\n", now)
	write(t, dir, ".ssh/config.d/a.conf.bak", "Host alpha\n", now)
	write(t, dir, ".ssh/config.d/defaults", "Host *\n  User me\n", now)
	write(t, dir, ".ssh/config.d/id_ed25519", "-----BEGIN OPENSSH PRIVATE KEY-----\n", now)
	// a single-file include doesn't make its directory a config directory
	write(t, dir, "tool/config", "Host tool\n", now)
	write(t, dir, "tool/other", "Host other\n", now)
	// nor is the main config's directory ever swept
	write(t, dir, ".ssh/old_config", "Host legacy\n", now)
	root := write(t, dir, ".ssh/config",
		"Include config.d/*.conf ~/tool/config ~/.ssh/*_nothing\n", now)

	cfg, err := parseConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range findOrphans(cfg) {
		got = append(got, strings.TrimPrefix(r.path, dir+"/"))
		if r.status != "orphan" {
			t.Errorf("%s status = %q", r.path, r.status)
		}
	}
	if want := []string{".ssh/config.d/a.conf.bak"}; !slices.Equal(got, want) {
		t.Errorf("orphans = %v, want %v", got, want)
	}
}

func TestMove(t *testing.T) {
	dir := t.TempDir()
	src := write(t, dir, "src", "Host alpha\n", old)
	dest := filepath.Join(dir, "archive", "src")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := move(src, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Errorf("source still exists: %v", err)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) {
		t.Errorf("mtime = %v, want %v", info.ModTime(), old)
	}
}

func TestRunArchivesStaleFiles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	stale := write(t, dir, ".ssh/config.d/stale.conf", "Host gone\n", old)
	kept := write(t, dir, ".ssh/config.d/kept.conf", "Host alive\n", old)
	orphan := write(t, dir, ".ssh/config.d/stale.conf~", "Host gone\n", old)
	write(t, dir, ".ssh/config", "Include config.d/*.conf\n", now)
	hist := write(t, dir, "history",
		": "+strconv.FormatInt(time.Now().Unix(), 10)+":0;ssh alive\n", now)

	err := run(options{
		config:    "~/.ssh/config",
		histories: []string{hist},
		days:      180,
		archive:   "~/archive",
		yes:       true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{stale, orphan} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s wasn't archived", p)
		}
		if _, err := os.Stat(filepath.Join(dir, "archive", filepath.Base(p))); err != nil {
			t.Errorf("%s missing from archive: %v", p, err)
		}
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("kept file was moved: %v", err)
	}
}

func TestRunRejectsNegativeDays(t *testing.T) {
	if err := run(options{days: -1}); err == nil {
		t.Error("expected an error for negative --days")
	}
}

// analyzeFixture writes the root config and included files under a temp HOME, then analyzes them
// against the history tokens.
func analyzeFixture(
	t *testing.T,
	files map[string]string,
	mtime time.Time,
	tokens map[string]time.Time,
) map[string]string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	for name, content := range files {
		write(t, dir, ".ssh/config.d/"+name, content, mtime)
	}
	root := write(t, dir, ".ssh/config", "Include config.d/*.conf\n", now)
	cfg, err := parseConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	return statusByName(analyze(cfg, tokens, cutoff))
}

var (
	// now is a fixed reference time so tests don't depend on the clock.
	now = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	// old is well before the cutoff used in the tests.
	old = now.AddDate(-1, 0, 0)
	// cutoff is the staleness cutoff used in the tests.
	cutoff = now.AddDate(0, 0, -180)
)

// write creates the file at dir/name with content and the given mtime, returning its path.
func write(t *testing.T, dir, name, content string, mtime time.Time) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return p
}

// statusByName maps each report's file name to its status.
func statusByName(reports []report) map[string]string {
	out := map[string]string{}
	for _, r := range reports {
		out[filepath.Base(r.path)] = r.status
	}
	return out
}
