---
title: Versions and pins
weight: 3
---

# Versions and pins

## How binaries are stored

gobin keeps each version in its own file, in an
[internal directory](configuration.md#directories). The Go binary path, which is
the one in your `PATH`, only has links to them:

```text
~/go/bin/gofumpt       →  ~/.gobin/bin/gofumpt@v0.12.0
~/go/bin/gofumpt-v0.7  →  ~/.gobin/bin/gofumpt@v0.7.0
```

A version with a link is **pinned**. To list all versions, and see which are
pinned:

```console
$ gobin list --managed
NAME     VERSION  MODULE
gofumpt  v0.12.0  mvdan.cc/gofumpt  pinned
gofumpt  v0.7.0   mvdan.cc/gofumpt
```

## Change the version in use

`gobin pin` changes the link to another version that is already installed, without
building it again:

```sh
gobin pin gofumpt@v0.7.0
```

The version can be incomplete: `gofumpt@v0.7` is the latest `v0.7` installed, and
`gofumpt` is the latest of all.

## Use several versions together

The `--kind` flag of `install` and `pin` sets the name of the link:

| Kind | Link | `gobin upgrade` moves it to |
|------|------|-----------------------------|
| `latest` (default) | `gofumpt` | The latest version |
| `major` | `gofumpt-v0` | The latest `v0` version |
| `minor` | `gofumpt-v0.7` | The latest `v0.7` version |

```console
$ gobin pin gofumpt@v0.7 --kind minor
✓ gofumpt  v0.7.0
1 pinned
```

Now `gofumpt` and `gofumpt-v0.7` both work. The other commands use the name of the
link, such as `gobin upgrade gofumpt-v0.7`.
