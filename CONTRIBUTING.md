# Contributing

Run `task check` before pushing. It runs every check that CI requires.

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
