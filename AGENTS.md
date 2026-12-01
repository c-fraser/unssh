# AGENTS.md

This file provides guidance to AI agents working with code in this repository.

## Project

`main.go` is the whole tool. Go, `just`, and goreleaser come from the Nix dev shell (`nix develop`,
or `nix develop -c <cmd>` for one-off commands). Dev tools are `tool` directives in `go.mod` (run
via `go tool`), and [`just`](https://github.com/casey/just) recipes wrap them (`just --list`).

- Run `just format` before committing and `just build` (vet, staticcheck, tests, build) to verify
- After changing dependencies outside `just upgrade`, refresh `vendorHash` in `flake.nix` with
  `nix run nixpkgs#nix-update -- --flake --version=skip default`, then check with `nix build`
- Run `just test` (unit tests in `main_test.go`), and for behavior tests can't show, `go run .`
  against a real or temporary ssh config and history file. It's read-only unless `--archive` or
  `--delete` is passed

## Requirements

- Err on the side of keeping files: a false "used" is harmless, a false "stale" can delete a config someone needs
- `ssh_config` gives every file an implicit `Host *` block, which must never count as evidence of use
- Prefer a well-maintained dependency over a bespoke implementation when it covers the need
- Favor concrete and consolidated over abstract and separated

## Code Style

- Every function, type, and package-level var/const has a short doc comment (full sentences) explaining its purpose
- Inline comments begin with a lowercase letter and don't end with punctuation
- Only use standard ASCII characters (0-127): no emojis, curly quotes, or other UTF-8 symbols
- Don't use banner/divider comments like `// ---- Section ----`
- Use contractions in documentation and comments where natural (e.g. "don't", "it's")
