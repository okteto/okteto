---
name: verify
description: Prove that a CLI change works. Reproduces a bug before it is fixed, then tests the changed packages, runs the linters and tries the change in the built binary. Use before fixing a bug and before every commit.
---

# Verify a change

## Before fixing a bug: reproduce it

1. Get the failure with the smallest thing that shows it: a failing unit test, or a command run with `bin/okteto`. Run `make build` first, because `bin/okteto` can be from another branch.
2. Keep the exact command, its output and its exit code. You will repeat them after the fix.
3. If you can't reproduce it, stop and tell the user what you tried.

Reproducing the symptom doesn't prove the cause. Change only the suspected cause and check that the result changes with it.

## Before committing: check the change

1. **List what changed.** `git diff HEAD` alone misses new files and what is already committed on the branch:

   ```bash
   git status --short -uall
   git diff --name-only origin/master...HEAD
   ```

   If only documentation changed, go to step 3.

2. **Test the changed packages**: `go test -race ./pkg/env/... ./cmd/up/...`. If many packages import what you changed (`pkg/model`, `pkg/okteto`, `pkg/k8s`, `pkg/env`), run `make test` instead. For files under `tools/`, run `cd tools && make test`: the root `make test` skips them and still passes.

   If you changed an exported name, signature or type, or a file under `integration/`, check that the integration tests still compile. It needs no cluster. `make build-integration` doesn't catch it, because it only builds the root package:

   ```bash
   go vet -tags "common integration actions" ./integration/...
   ```

3. **Lint**: `pre-commit run --files <changed files>`, then `golangci-lint run ./<changed package>/...`. From `tools/`, run `make lint`. Some hooks fix the file and fail: run them again. If a tool isn't installed, say which check didn't run.

4. **Try the real binary**: `make build`, then run the command you changed with `bin/okteto`. For a bug, repeat the steps that reproduced it. Use a separate home, so the test doesn't touch the user's contexts:

   ```bash
   OKTETO_HOME=$(mktemp -d) bin/okteto validate -f okteto.yml
   ```

5. **If it needs a cluster** (`up`, `deploy`, `build`, `test`), ask the user which context and namespace to use. Without one, say that this part wasn't tested. Don't run `make integration*` unless the user asks: it creates and deletes namespaces.

## Report

List each command with its result, and what you couldn't check. Fix failures your change caused. If a failure also happens without your change, report it and leave it alone.
