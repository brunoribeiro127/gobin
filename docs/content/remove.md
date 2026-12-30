---
title: Removing binaries
weight: 4
---

# Removing binaries

Removing a managed binary has two steps, so that you can go back to it without
building it again.

## Uninstall

`gobin uninstall` removes the link from the Go binary path. The file of a managed
binary is kept, and `gobin pin` brings it back.

Binaries that are not managed are deleted, because they have no other file.

## Prune

`gobin prune` deletes the files of managed binaries that are not pinned:

```console
$ gobin prune gofumpt
✓ gofumpt  v0.7.0
1 pruned, 7.0 MB freed
```

It takes a version too, such as `gofumpt@v0.7`. With `--all`, it shows what will
be deleted and asks for confirmation. In scripts, add `--yes`.

Versions linked from another Go binary path are also kept. gobin knows the paths
where it has created links since v0.4.0. If you used others before, run a command
that creates a link in them, such as `gobin pin`, before pruning.
