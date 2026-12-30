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

- Inspect binary information
- List and show outdated binaries
- Upgrade individual or all outdated binaries
- Install, uninstall and pin binaries
- Diagnose and troubleshoot issues with installed binaries
- Migrate binaries to be managed internally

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

| Command                | Description                                       | Flags                                                                                                    |
|------------------------|---------------------------------------------------|----------------------------------------------------------------------------------------------------------|
| `completion [shell]`   | Generate shell completion scripts                 |                                                                                                          |
| `doctor`               | Diagnose issues for binaries                      |                                                                                                          |
| `info [binary]`        | Show info about a binary                          |                                                                                                          |
| `install [packages]`   | Install and pin packages                          | `-k`, `--kind` – pin kind: [latest (default), major, minor]<br>`--name` – binary name, instead of the default one |
| `list`                 | List installed binaries                           | `-m`, `--managed` – list all managed binaries                                                            |
| `man [directory]`      | Generate the man pages                            |                                                                                                          |
| `migrate [binaries]`   | Migrate binaries to be managed internally         | `-a`, `--all` – migrate all binaries in the Go binary path                                               |
| `outdated`             | List outdated binaries                            | `-m`, `--major` – include major version updates                                                          |
| `pin [binaries]`       | Pin binaries to the Go binary path                | `-k`, `--kind` – pin kind: [latest (default), major, minor]                                              |
| `prune [binaries]`     | Prune binaries from the internal binary directory | `-a`, `--all` – prune all binaries, after asking for confirmation<br>`-y`, `--yes` – do not ask for confirmation |
| `rebuild [binaries]`   | Rebuild specific binaries or all with --all       | `-a`, `--all` – rebuild all binaries                                                                     |
| `repo [binary]`        | Show binary repository                            | `-o`, `--open` – open repository URL in the default browser                                              |
| `uninstall [binaries]` | Uninstall binaries                                |                                                                                                          |
| `upgrade [binaries]`   | Upgrade specific binaries or all with --all       | `-a`, `--all` – upgrade all binaries<br>`-m`, `--major` – allow major version upgrade |
| `version`              | Show version info                                 | `-s`, `--short` – print short version                                                                    |

For more information for each command, run `gobin help <command>`.

### Global Flags

These flags can be used with any command:

| Flag | Description |
|------|-------------|
| `-v`, `--verbose` | Enable verbose output (debug logging) |
| `-p`, `--parallelism` | Number of concurrent operations (default: number of CPU cores) |

### Output

Commands that change binaries show a line per result and a summary. In a terminal, commands that can take long, such as `install`, `upgrade` or `doctor`, also show the current step of each binary while they work. With `--verbose`, the output of the `go` command is shown instead.

Colors are only used in a terminal. To turn them off there too, set the `NO_COLOR` environment variable.

Errors are printed at the end, one per binary or package. The exit code is 1 if there is any error, or 130 if the command is stopped with Ctrl-C.

### Man Pages

To read the help with `man gobin` or `man gobin-install`, generate the pages in a directory where `man` looks for them. If `~/go/bin` is in your `PATH`:

```sh
gobin man ~/go/share/man/man1
```

Run it again after upgrading gobin.

## Binary Management

Installation of multiple versions of the same binary is supported. The `GOBIN` environment variable is used to redirect the binary installation to an internal temporary directory. Then, the binary is moved to the internal binary path with the format `<binary>@<version>`. Finally, a symbolic link is created to the Go binary path to ensure the binary is available in the system path.

Binaries are installed internally in the following paths:

- Linux/MacOS: `$HOME/.gobin/bin`
- Windows: `%USERPROFILE%\AppData\Local\gobin\bin`

The Go binary installation path is determined by the following:
- uses `GOBIN`, if set
- if not, uses the `bin` directory of the first `GOPATH` entry, which is `$HOME/go` by default

Both are read from `go env`, which uses the environment variables and then the values saved with `go env -w`. The `go` command must be installed. Go commands do not run in the current directory, so a project there does not affect them.

The directories where links are created are recorded in `state.json`, next to the internal binary directory. The `prune` command keeps binaries linked from any of them, which are the pinned ones. To delete the others in a script, use `gobin prune --all --yes`, because there is nobody to confirm it. Directories used only by versions before v0.4.0 are not recorded until gobin creates a link in them again.

A binary name belongs to a single package. To install another package with the same binary name, use `gobin install <package> --name <name>`. The `upgrade` and `pin` commands keep that name.

The `rebuild` command builds the installed version of a binary again, for example after updating Go. It never changes the version, and skips binaries built from local source code. To get a newer version, use `upgrade`.

Although not recommended, it is possible to manage multiple binary paths by passing the `GOBIN` or `GOPATH` environment variables to the command. The tool leverages the Go toolchain and injects all Go environment variables to the commands used to manage binaries. The support for private modules is guaranteed by setting the `GOPRIVATE` environment variable.

The `doctor` command shows a command that may solve each issue, if there is one. For example, upgrading a binary often removes its vulnerabilities, but not always. Use `--verbose` to see all vulnerabilities with their links.

If the `doctor` command cannot do a check, for example without network access, it still shows the other results. It lists the checks that failed and exits with an error.

The `doctor` command checks for vulnerabilities in the [Go vulnerability database](https://vuln.go.dev). To use another one, such as a company mirror, set the `GOVULNDB` environment variable to its URL (`https://` or `file://`).

## License

This project is dual-licensed under [MIT](LICENSE-MIT) or [Apache 2.0](LICENSE-APACHE).
