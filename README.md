# unssh

[![Release](https://img.shields.io/github/v/release/c-fraser/unssh?logo=github&sort=semver)](https://github.com/c-fraser/unssh/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/c-fraser/unssh.svg)](https://pkg.go.dev/github.com/c-fraser/unssh)
[![Go Report Card](https://goreportcard.com/badge/github.com/c-fraser/unssh)](https://goreportcard.com/report/github.com/c-fraser/unssh)
[![Apache License 2.0](https://img.shields.io/badge/License-Apache2-blue.svg)](https://www.apache.org/licenses/LICENSE-2.0)

`unssh` finds your _unused_ SSH config files, determined by your bash/zsh history, then archives or deletes them.

## Install

### Go

```shell
go install github.com/c-fraser/unssh@latest
```

### Nix

```shell
# run without installing
nix run github:c-fraser/unssh
# or, add it to your profile
nix profile add github:c-fraser/unssh
```

### Releases

Download an `unssh` binary from a [release](https://github.com/c-fraser/unssh/releases).

## Usage

```shell
unssh                                     # dry run; list every file and its status
unssh --archive ~/.ssh/config.d.archive   # move stale and orphan files (with confirmation)
unssh --delete --yes                      # delete stale and orphan files (without confirmation)
```

| Option          | Purpose                                                              |
| --------------- | -------------------------------------------------------------------- |
| `-c, --config`  | main ssh config (default `~/.ssh/config`)                            |
| `-H, --history` | history file to scan, repeatable (default `$HISTFILE`, zsh and bash) |
| `-d, --days`    | unused for this many days counts as stale (default 180)              |
| `--archive DIR` | move flagged files into `DIR`                                        |
| `--delete`      | delete flagged files                                                 |
| `-y, --yes`     | don't ask before moving or deleting                                  |

Only shell history is checked, so hosts reached only from an IDE, cron, or a trimmed history file
will appear unused. Review the dry run first, and prefer `--archive` over `--delete`.

## License

    Copyright 2026 c-fraser

    Licensed under the Apache License, Version 2.0 (the "License");
    you may not use this file except in compliance with the License.
    You may obtain a copy of the License at

        https://www.apache.org/licenses/LICENSE-2.0

    Unless required by applicable law or agreed to in writing, software
    distributed under the License is distributed on an "AS IS" BASIS,
    WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
    See the License for the specific language governing permissions and
    limitations under the License.
