<p align="center">
    <img alt="gobin logo" src="assets/gobin-logo.png" height="150" />
    <h3 align="center">gobin</h3>
    <p align="center">CLI to manage Go binaries</p>
</p>

---

**gobin** is a CLI tool that leverages the Go toolchain to list, inspect, upgrade, uninstall and diagnose Go binaries installed in the system.

[![ci](https://img.shields.io/github/actions/workflow/status/brunoribeiro127/gobin/ci.yml?&branch=main)](https://github.com/brunoribeiro127/gobin/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/brunoribeiro127/gobin.svg)](https://github.com/brunoribeiro127/gobin/releases/latest)
[![license](https://img.shields.io/badge/license-MIT%20or%20Apache--2.0-blue.svg)](#license)
[![go version](https://img.shields.io/github/go-mod/go-version/brunoribeiro127/gobin)](./go.mod)
[![go reference](https://pkg.go.dev/badge/github.com/brunoribeiro127/gobin.svg)](https://pkg.go.dev/github.com/brunoribeiro127/gobin)
[![codecov](https://codecov.io/github/brunoribeiro127/gobin/graph/badge.svg?token=KPQGGWGGCC)](https://codecov.io/github/brunoribeiro127/gobin)
[![go report card](https://goreportcard.com/badge/github.com/brunoribeiro127/gobin)](https://goreportcard.com/report/github.com/brunoribeiro127/gobin)

## Features

- Install, pin, upgrade, rebuild and uninstall binaries
- Keep several versions of the same binary
- List installed and outdated binaries
- Find issues in the installed binaries, such as vulnerabilities, and how to solve them
- Migrate binaries installed with `go install`

## Installation

### Via Go Module System

```sh
go install github.com/brunoribeiro127/gobin/cmd/gobin@latest
```

### Via Prebuilt Binaries

**Linux/MacOS:**
```sh
curl -L -o gobin_<version>_<os>_<arch>.tar.gz https://github.com/brunoribeiro127/gobin/releases/download/v<version>/gobin_<version>_<os>_<arch>.tar.gz
tar -xzf gobin_<version>_<os>_<arch>.tar.gz
mv gobin $HOME/go/bin  # adjust to your Go binaries path
```

**Windows (PowerShell):**
```powershell
Invoke-WebRequest https://github.com/brunoribeiro127/gobin/releases/download/v<version>/gobin_<version>_windows_<arch>.tar.gz -OutFile gobin.tar.gz
tar -xzf gobin.tar.gz
Move-Item .\gobin.exe "$env:USERPROFILE\go\bin"  # adjust to your Go binaries path
```

> **Note:** All releases include checksums and cryptographic signatures for verification. Use [cosign](https://docs.sigstore.dev/cosign/installation/) to verify signatures if desired.

### Via Source

Requirements:
- Go >= v1.27
- [Taskfile](https://taskfile.dev/installation/) >= v3

```sh
git clone https://github.com/brunoribeiro127/gobin.git
cd gobin
task install
```

## Usage

| Command                | Description                                                  | Flags                                                                                                                                                              |
|------------------------|--------------------------------------------------------------|--------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `completion [shell]`   | Generate shell completion scripts                            |                                                                                                                                                                    |
| `doctor`               | Find issues in the installed binaries, and how to solve them | `--json` – print as JSON                                                                                                                                           |
| `info [binary]`        | Show info about a binary                                     | `--json` – print as JSON                                                                                                                                           |
| `install [packages]`   | Install and pin packages                                     | `-k`, `--kind` – pin kind: [latest (default), major, minor]<br>`--name` – binary name, instead of the default one                                                  |
| `list`                 | List installed binaries                                      | `-m`, `--managed` – list all managed binaries<br>`--json` – print as JSON                                                                                          |
| `man [directory]`      | Generate the man pages                                       |                                                                                                                                                                    |
| `migrate [binaries]`   | Migrate binaries to be managed internally                    | `-a`, `--all` – migrate all binaries in the Go binary path<br>`-n`, `--dry-run` – show what would be migrated                                                      |
| `outdated`             | List outdated binaries                                       | `-m`, `--major` – include major version updates<br>`--json` – print as JSON                                                                                        |
| `pin [binaries]`       | Pin binaries to the Go binary path                           | `-k`, `--kind` – pin kind: [latest (default), major, minor]                                                                                                        |
| `prune [binaries]`     | Delete managed binaries that are not pinned                  | `-a`, `--all` – prune all binaries, after asking for confirmation<br>`-y`, `--yes` – do not ask for confirmation<br>`-n`, `--dry-run` – show what would be deleted |
| `rebuild [binaries]`   | Rebuild specific binaries or all with --all                  | `-a`, `--all` – rebuild all binaries                                                                                                                               |
| `repo [binary]`        | Show binary repository                                       | `-o`, `--open` – open repository URL in the default browser                                                                                                        |
| `uninstall [binaries]` | Remove binaries from the Go binary path                      |                                                                                                                                                                    |
| `upgrade [binaries]`   | Upgrade specific binaries or all with --all                  | `-a`, `--all` – upgrade all binaries<br>`-m`, `--major` – allow major version upgrade<br>`-n`, `--dry-run` – show what would be upgraded                           |
| `version`              | Show version info                                            | `-s`, `--short` – print short version                                                                                                                              |

For more information for each command, run `gobin help <command>`.

### Global Flags

These flags can be used with any command:

| Flag | Description |
|------|-------------|
| `-v`, `--verbose` | Show the logs and the output of the `go` command |
| `-p`, `--parallelism` | Number of concurrent operations (default: number of CPU cores) |

### Output

Commands that change binaries show a line per result and a summary:

```
$ gobin upgrade --all
✓ gofumpt      v0.7.0 → v0.12.0
✓ staticcheck  v0.6.0 → v0.8.2
2 upgraded, 1 already up to date
```

To see what `migrate`, `prune` or `upgrade` would do, without changing anything, use `--dry-run`.

In a terminal, commands that take longer also show the current step of each binary while they work, except with `--verbose`. Colors are only used in a terminal, and never if the `NO_COLOR` environment variable is set.

Errors are printed at the end. The exit code is 1 if there is any error, or 130 if the command is stopped with Ctrl-C.

For scripts, `list`, `outdated`, `info` and `doctor` can print JSON. For example, to get the names of the vulnerable binaries:

```sh
gobin doctor --json | jq -r '.[] | select(any(.issues[]; .type == "vulnerable")) | .name'
```

### Man Pages

To read the help with `man gobin` or `man gobin-install`, generate the pages in a directory where `man` looks for them. If `~/go/bin` is in your `PATH`:

```sh
gobin man ~/go/share/man/man1
```

Run it again after upgrading gobin.

## Binary Management

### Where Binaries Are Stored

Managed binaries are stored as `<binary>@<version>` in an internal directory:

- Linux/MacOS: `$HOME/.gobin/bin`
- Windows: `%USERPROFILE%\AppData\Local\gobin\bin`

The Go binary path only has links to them, so several versions of a binary can be kept. It is `GOBIN`, if set, or else the `bin` directory of the first `GOPATH` entry, which is `$HOME/go` by default. Both are read with `go env`, so the `go` command must be installed. To use several Go binary paths, which is not recommended, set `GOBIN` or `GOPATH` when running each command.

### Versions and Names

- `install <package>@<branch or commit>` installs changes that are not released yet. It does not follow the branch: `upgrade` only replaces it with a newer release.
- `pin` changes the version that a link uses. With `--kind major` or `--kind minor`, the link has the version in its name, such as `dlv-v1`, and `upgrade` stays within that version.
- `rebuild` builds the installed version again, for example after updating Go. Binaries built from local source code are skipped.
- `uninstall` only removes the link of a managed binary. To delete its file, use `prune`.
- `prune` keeps pinned binaries, including the ones linked from other Go binary paths. Paths used only by versions before v0.4.0 are not known until gobin creates a link in them again. In scripts, `prune --all` needs `--yes`.
- On Windows, the `.exe` of binary names is optional: `gobin upgrade dlv` and `gobin upgrade dlv.exe` do the same.
- A binary name belongs to a single package. To install another package with the same name, use `gobin install <package> --name <name>`.

### Diagnosing Issues

`doctor` suggests a command for each issue that may have a solution. Upgrading a binary often removes its vulnerabilities, but not always. Use `--verbose` to see all of them with their links. If a check cannot be done, for example without network access, the report says which one and the command exits with an error.

### Private Modules and Mirrors

All Go environment variables are passed to the `go` command, such as `GOPRIVATE` for private modules. To use another [vulnerability database](https://vuln.go.dev), set `GOVULNDB` to its URL (`https://` or `file://`).

## License

This project is dual-licensed under [MIT](LICENSE-MIT) or [Apache 2.0](LICENSE-APACHE).
