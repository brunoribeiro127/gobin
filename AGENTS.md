# gobin

Go CLI to manage the binaries installed with `go install`: it keeps several
versions, upgrades them and finds their issues.

Read `CONTRIBUTING.md` before changing anything. It has the workflow, the project
layout and the Go guidelines.

## Commands

- `task check` must pass before work is done.
- `task fmt` to format, `task test` to run the tests.

## Rules that are easy to break

- A bug fix starts with a test that fails without it.
- Do not use `nolint`.
- Commands that change files take the lock in `internal/state` first.
- Tests never use the network or the user's own Go directories.
- Update `docs/content` when the behavior changes. `docs/content/commands.md` is generated.
