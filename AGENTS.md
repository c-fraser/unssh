# AGENTS.md

This file provides guidance to AI agents working with code in this repository.

## Project

`main.go` is the whole tool. Go, `just`, and goreleaser come from the Nix dev shell (`nix develop`,
or `nix develop -c <cmd>` for one-off commands). Dev tools are `tool` directives in `go.mod` (run
via `go tool`), and [`just`](https://github.com/casey/just) recipes wrap them (`just --list`).

- Run `just format` before committing and `just build` to verify (vet, staticcheck, unit tests in
  `main_test.go`, build), or `just test` to run only the tests
- After changing dependencies outside `just upgrade`, refresh `vendorHash` in `flake.nix` with
  `nix run nixpkgs#nix-update -- --flake --version=skip default`, then check with `nix build`

## Requirements

- Err on the side of keeping files. A false "used" is harmless, but a false "stale" can delete a needed config
- `ssh_config` gives every file an implicit `Host *` block, which must never count as evidence of use
- Prefer a well-maintained dependency over a bespoke implementation when it covers the need
- Favor concrete and consolidated over abstract and separated

## Code Style

- Every function (except `Test*` functions), type, and package-level var/const has a short doc comment
  (full sentences) explaining its purpose
- Inline comments begin with a lowercase letter and don't end with punctuation
- Only use standard ASCII characters (0-127). No emojis, curly quotes, or other UTF-8 symbols
- Don't use banner/divider comments like `// ---- Section ----`
- Use contractions in documentation and comments where natural (e.g. "don't", "it's")
