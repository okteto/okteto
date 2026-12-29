---
paths:
  - '**/*_test.go'
---

# Tests

- Use `require`, not `assert`.
- One path per test: no `if` or `switch` in the test body. When cases need different checks, write separate tests. A loop over table cases is fine.
- Cover the error paths, not only the happy one.
- A helper that takes `*testing.T` starts with `t.Helper()`.
- Reuse the fakes in `internal/test/` and `internal/test/client/` before writing new ones. Unit tests don't use the network or a cluster.
- Set variables with `t.Setenv`, and use `t.TempDir()` or an `afero` in-memory filesystem for files.
- CI also runs the unit tests on Windows: close files before the test ends, and don't hardcode `/` in paths.

Many existing tests use `assert` or branch in the body. Don't copy that into new tests, and don't rewrite them in an unrelated change.

Tests in `integration/` have a build tag and need a cluster. `docs/how-to-run-tests.md` lists the variables they need. Never run them without asking.
