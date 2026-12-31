# Contributing

This guide is for people (and coding agents) working on gobin itself. The user
documentation is in [`docs/`](docs/content/).

## Setup

1. Install [Go](https://go.dev/doc/install), with the version in `go.mod` or
   newer.
2. Install these tools:

   | Tool | Used for |
   |------|----------|
   | [Task](https://taskfile.dev/installation/) | Running the tasks below |
   | [typos](https://github.com/crate-ci/typos) | Checking the spelling |

   With Homebrew: `brew install go-task typos-cli`. The other tools are in
   `tools`, and Go downloads them when they are needed.
3. Run `task check`. It must pass on a fresh clone.

## Tasks

| Task | What it does |
|------|--------------|
| `task check` | Every check that CI requires. Run it before pushing. |
| `task fmt` | Format the code. |
| `task test` | Run all tests. |
| `task mocks` | Generate the mocks, after changing an interface. |
| `task coverage` | Write the coverage reports. |
| `task docs` | Generate the command reference and build the docs site. |
| `task docs-serve` | Open the docs site on this computer. |
| `task install` | Install gobin from this checkout. |
| `task release -- <version>` | Release the current commit of `main` (see [Releases](#releases)). |

## Commits and PRs

- Use [Conventional Commits](https://www.conventionalcommits.org): `feat:`,
  `fix:`, `docs:`, `test:`, `refactor:`, `chore:`, `ci:`. The release notes are
  generated from them.
- Sign the commits: `main` only accepts signed ones.
- Every commit lands on `main` unchanged, so each one must stand on its own.
- Changes to what users see include the docs.
- Breaking changes use `!`, such as `feat!:`, and a page of the docs site explains
  what changes for users.
- Maintainers merge by fast-forwarding `main` once CI passes:
  `git push origin <branch>:main`. The "Rebase and merge" button drops the
  signatures.

## Releases

On an up-to-date `main`, run `task release -- <version>`, such as `1.2.3`. It
pushes a signed tag, which starts the release workflow. The workflow runs all
checks again, publishes the binaries and the docs, and updates the Homebrew tap.

## Project layout

| Path | Contents |
|------|----------|
| `cmd/gobin` | The commands and their flags. |
| `internal/gobin` | What each command does, and its output. |
| `internal/manager` | Installing, upgrading, pinning and removing binaries. |
| `internal/toolchain` | The `go` command and `govulncheck`. |
| `internal/state` | What gobin remembers between runs. |
| `internal/system` | Files, commands, environment and Go settings. |
| `internal/model` | Data shared by the other packages. |
| `docs` | The docs site, built with [Hugo](https://gohugo.io). |
| `test/e2e` | Tests that run the real binary, without network access. |
| `tools` | Versions of the development tools. |

## Go guidelines

### Baseline

- [Google Go Style Guide](https://google.github.io/styleguide/go/).
- [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments), for what
  the first one does not cover.
- The linters in [`.golangci.yml`](.golangci.yml).

### Adopted rules

**Names and docs**
- No `Get` in function names: `BinaryInfo`, not `GetBinaryInfo`.
- Package names say what the package does. No `util`, `common` or `helpers`.
- Every package and exported name has a comment.

**Order in a file**, from the
[Uber Go Style Guide](https://github.com/uber-go/guide/blob/master/style.md#function-grouping-and-ordering)
- A type comes first, then its constructor, its exported methods, and its
  unexported methods. The linter checks the order of the methods.
- Functions that are not methods or constructors go at the end of the file.
- Functions that call each other stay close, with the caller first.

**Errors**
- Handle an error once: return it or log it, not both. Log it when it is skipped,
  or replaced by a simpler one, so that `--verbose` shows the cause.
- Add context with `%w` when the error alone does not say what failed.
- Compare errors with `errors.Is` and `errors.AsType`, never by their text. The
  output of the `go` command is the exception.

**Tests**
- A bug fix starts with a test that fails without it.
- Tests are table-driven, with one test function for each function under test.
- Test helpers call `t.Helper()`.

### Not adopted

- No assertion libraries or generated mocks: the tests use `testify` and
  `mockery`.
- Interfaces belong to the package that uses them: here they stay next to their
  implementation, because several packages share them.
- Option structs for functions with many parameters: only when they make the
  calls clearer.

### Project choices

- Do not silence linters with `nolint`. Fix the code, or change
  `.golangci.yml` and say why.
- Add a dependency only when the standard library cannot reasonably do the job.
- Go settings come from `go env`, never directly from environment variables. Only
  `GOVULNDB` is read directly, because `go env` does not have it.
- All commands are in `cmd/gobin/main.go`. Shared data types are in
  `internal/model`.
