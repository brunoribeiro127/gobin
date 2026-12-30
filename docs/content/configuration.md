---
title: Configuration
weight: 7
---

# Configuration

gobin has no configuration file. It uses the settings of Go, read with `go env`,
so values set with `go env -w` work too.

## Directories

| Directory | Location |
|-----------|----------|
| Go binary path | `GOBIN`, if set, or else the `bin` directory of the first `GOPATH` entry. By default, `$HOME/go/bin`. |
| Managed binaries | `$HOME/.gobin/bin`, or `%USERPROFILE%\AppData\Local\gobin\bin` on Windows. |

The Go binary path must be in your `PATH`.

You can use several Go binary paths by setting `GOBIN` or `GOPATH` when running
each command, but it is not recommended.

## Private modules and build flags

All environment variables are passed to the `go` command, such as `GOPRIVATE` for
private modules, `GOPROXY` for mirrors and `GOFLAGS` for build flags.

## Vulnerability database

`gobin doctor` uses the [Go vulnerability database](https://vuln.go.dev). To use
another one, set the `GOVULNDB` environment variable to its URL, which starts with
`https://` or `file://`.

## Windows

The `.exe` of binary names is optional: `gobin upgrade gofumpt` and
`gobin upgrade gofumpt.exe` do the same.

## Logs

`--verbose` shows what gobin does and the output of the `go` command. Include it
when you [report a bug](https://github.com/brunoribeiro127/gobin/issues).
