---
title: Finding issues
weight: 5
---

# Finding issues

`gobin doctor` checks every binary in the Go binary path. If a command may solve
an issue, it shows that command:

```console
$ gobin doctor
✗ goimports  v0.54.0
    not managed  gobin cannot switch its versions  gobin migrate goimports
✗ hey  v0.1.4
    vulnerable   11 known vulnerabilities          gobin upgrade hey
                 GO-2022-0236, GO-2023-1571, GO-2024-2687 and 8 more (see all with --verbose)

3 binaries checked, 2 with issues
```

| Issue | Meaning |
|-------|---------|
| `broken link` | The file behind the link does not exist. |
| `not in path` | The directory of the binary is not in `PATH`. |
| `duplicated` | `PATH` has several binaries with this name. The first one is used. |
| `not managed` | It was not installed by gobin. [Migrate it](install-and-upgrade.md#binaries-installed-with-go-install) to switch between versions. |
| `pseudo version` | It was built from a commit, not from a release. |
| `no modules` | It was built without Go modules. |
| `local build` | Its source is unknown. It was likely built on this computer. |
| `go version` | It was built with another version of Go. |
| `platform` | It was built for another system or architecture. |
| `retracted` | The authors withdrew this version. |
| `deprecated` | The authors no longer recommend the module. |
| `vulnerable` | It has known vulnerabilities. |

## Vulnerabilities

The suggested command depends on what may remove the vulnerabilities:

- `gobin upgrade`, if there is a newer version of the binary.
- `gobin rebuild`, if they are in the Go standard library and you have a newer
  version of Go than the one that built the binary.
- None, if neither applies yet.

The command may not remove all of them. Use `--verbose` to see them with their
links.

## Checks that fail

Some checks need the network. If one of them fails, the report shows
`not checked` with the reason, and the command exits with an error. The other
results are still correct.
