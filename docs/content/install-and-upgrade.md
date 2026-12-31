---
title: Installing and upgrading
weight: 2
---

# Installing and upgrading binaries

## Install

`gobin install` takes the same package paths as `go install`. The version is
optional:

```console
$ gobin install mvdan.cc/gofumpt@v0.7.0
✓ gofumpt  v0.7.0
1 installed
```

To install several binaries, give the path of each one. A path that matches more
than one binary, such as `golang.org/x/tools/cmd/...`, is not accepted.

### Changes that are not released

The version can also be a branch or a commit:

```sh
gobin install golang.org/x/tools/cmd/stringer@master
```

It does not follow the branch: `gobin upgrade` only replaces it with a newer
release.

### Build tags

Some packages have optional features that need build tags:

```sh
gobin install github.com/golang-migrate/migrate/v4/cmd/migrate --tags postgres,mysql
```

Separate them with commas. They replace the ones in `GOFLAGS`. `gobin upgrade` and
`gobin rebuild` keep the tags of each binary. `gobin info` shows them. To
change them, install the binary again.

### Two packages with the same name

A name belongs to a single package, so gobin never replaces a binary with one
from another tool. To install both, give one of them another name:

```sh
gobin install <package> --name <name>
```

## Upgrade

`gobin outdated` shows what can be upgraded, and `gobin upgrade` does it:

```console
$ gobin upgrade --all
✓ gofumpt    v0.7.0 → v0.12.0
✓ goimports  v0.24.0 → v0.54.0
2 upgraded, 1 already up to date
```

Give names instead of `--all` to upgrade only some of them. New major versions
can break what you use, so they are only included with `--major`.

## Rebuild

`gobin rebuild` builds the installed version again, for example after updating
Go. It keeps the [build tags](#build-tags), but not other build flags: set them
again with the `GOFLAGS` environment variable.

### Local builds

A binary built from local source code can only be rebuilt or
[exported](#use-the-same-binaries-on-another-computer) if all its code was
committed and pushed, which needs the network to check. The others are skipped,
such as the ones with a `replace` line in `go.mod`, or built in a workspace with
other modules.

## Binaries installed with go install

gobin lists, upgrades and checks these binaries too, but it cannot keep several
versions of them. They are marked as `not managed`:

```console
$ gobin list
NAME       VERSION  MODULE
gofumpt    v0.12.0  mvdan.cc/gofumpt
goimports  v0.24.0  golang.org/x/tools  not managed
```

`gobin migrate` moves them to where gobin keeps its binaries, and leaves a link in
their place. They work as before:

```console
$ gobin migrate goimports
✓ goimports  v0.24.0
1 migrated
```

Use `--all` to migrate all of them. Upgrading a binary also makes it managed.

## Use the same binaries on another computer

`gobin export` prints the installed binaries. Save them to a file:

```sh
gobin export > binaries.txt
```

On the other computer, `gobin import` installs them in the same versions:

```console
$ gobin import binaries.txt
✓ gofumpt    v0.12.0
✓ goimports  v0.54.0
2 installed
```

It skips the ones that are already installed, and replaces the ones with another
version or build tags. It never removes other binaries.

The file has a package in each line, with the `--name`, `--kind` and `--tags` flags
of `gobin install` if needed, so you can also write it by hand:

```text
# Formatters
mvdan.cc/gofumpt@v0.12.0
golang.org/x/tools/cmd/goimports@v0.54.0 --kind minor
```

`gobin import` also reads the JSON of `gobin export --json`.

`gobin export` shows a warning for the [local builds](#local-builds) that it cannot
include.

## See changes first

`migrate`, `upgrade` and `prune` have a `--dry-run` flag, which shows what they
would do without changing anything.
