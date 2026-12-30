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

```sh
brew install brunoribeiro127/tap/gobin
```

Or with Go:

```sh
go install github.com/brunoribeiro127/gobin/cmd/gobin@latest
```

Or download a prebuilt binary for Linux, macOS or Windows from the [latest release](https://github.com/brunoribeiro127/gobin/releases/latest).

Or from source, with [Go](https://go.dev/doc/install) 1.27 or newer and [Task](https://taskfile.dev/installation/):

```sh
git clone https://github.com/brunoribeiro127/gobin.git
cd gobin
task install
```

The [installation guide](https://brunoribeiro127.github.io/gobin/main/installation/) also explains how to verify a download, and set up the shell completions and man pages.

## Usage

```console
$ gobin install mvdan.cc/gofumpt@v0.7.0
✓ gofumpt  v0.7.0
1 installed

$ gobin outdated
NAME     CURRENT  LATEST   MODULE
gofumpt  v0.7.0   v0.12.0  mvdan.cc/gofumpt

1 of 1 binaries outdated. To upgrade them: gobin upgrade --all

$ gobin upgrade --all
✓ gofumpt  v0.7.0 → v0.12.0
1 upgraded
```

| Command | Description |
|---------|-------------|
| `install`, `upgrade`, `rebuild` | Install, upgrade or build binaries again |
| `pin` | Change the version in use |
| `uninstall`, `prune` | Remove binaries |
| `migrate` | Manage binaries installed with `go install` |
| `list`, `outdated`, `info`, `repo` | Show the installed binaries |
| `doctor` | Find issues in the installed binaries, and how to solve them |

For more, see the [documentation](https://brunoribeiro127.github.io/gobin/) or run `gobin help <command>`.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). To report a vulnerability, see [SECURITY.md](SECURITY.md).

## License

This project is dual-licensed under [MIT](LICENSE-MIT) or [Apache 2.0](LICENSE-APACHE).
