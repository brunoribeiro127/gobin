---
title: gobin
---

# gobin

gobin is a command-line tool to manage the binaries installed with
`go install`.

`go install` puts a binary in a directory and forgets about it. It does not tell
you which binaries are outdated or vulnerable, and installing another version
replaces the one you had. gobin uses the same `go` command to install, but it
also keeps several versions, upgrades them and finds their issues.

```console
$ gobin outdated
NAME       CURRENT  LATEST   MODULE
gofumpt    v0.7.0   v0.12.0  mvdan.cc/gofumpt
goimports  v0.24.0  v0.54.0  golang.org/x/tools

2 of 3 binaries outdated. To upgrade them: gobin upgrade --all
```

## Where to start

1. [Install gobin](installation.md).
2. Run `gobin list` to see the binaries that you already have.
3. Run `gobin migrate --all` to let gobin
   [manage them](install-and-upgrade.md#binaries-installed-with-go-install).
4. Run `gobin doctor` to [find their issues](doctor.md).

## Requirements

gobin needs the `go` command, and uses its settings as they are. It never
changes them.
