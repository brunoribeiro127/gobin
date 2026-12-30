---
title: Scripting
weight: 6
---

# Scripting

## JSON

`list`, `outdated`, `info`, `doctor` and `export` print JSON with `--json`. For
example, to get the names of the vulnerable binaries:

```sh
gobin doctor --json | jq -r '.[] | select(any(.issues[]; .type == "vulnerable")) | .name'
```

## Output and errors

Results are printed to the standard output, and errors to the standard error, at
the end. If a command works on several binaries, one that fails does not stop the
others.

| Exit code | Meaning |
|-----------|---------|
| `0` | Everything worked. Issues found by `doctor` are not errors. |
| `1` | There was an error, in at least one binary. |
| `130` | It was stopped with Ctrl-C. |

Progress and colors are only shown in a terminal. To turn colors off there too,
set the `NO_COLOR` environment variable.

## Confirmation

Only `gobin prune --all` asks for confirmation. Use `--yes` to skip it.

## Parallelism

Commands work on several binaries at the same time, one for each CPU core. To
change it, use `--parallelism`.
