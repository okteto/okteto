# Okteto CLI

Go CLI that runs development environments on Kubernetes. This repo is public: code, commits, PRs and comments never mention customers or internal systems.

## Commands

- Build: `make build` (writes `bin/okteto`)
- One package: `go test ./pkg/env/...`. One test: `go test ./pkg/env -run TestLoadBoolean`
- All unit tests: `make test` (several minutes)
- Lint: `make lint` (needs `pre-commit` and `golangci-lint`)
- `tools/` is a separate Go module that the root commands don't reach: `cd tools && make test && make lint`
- `integration/` needs a cluster and build tags, so the commands above skip it. On a PR, the `run-e2e` label runs it.

## Conventions

- Don't add commands, flags or manifest fields the task doesn't ask for. Removing or changing one is a breaking change: say so.
- Errors the user can act on are a `UserError` from `pkg/errors`, with a hint.
- A new `.go` file starts with the license header of `.copyright-header.tmpl`, with the current year. The linter doesn't report a missing one.
- After changing the manifest schema in `pkg/schema`, run `make generate-schema`. CI fails if `schema.json` is out of date.
- Before adding, promoting or renaming an `OKTETO_*` variable, read the `feature-flags` skill.

## Gotchas

- The syncthing version is in the `Dockerfile` and in `pkg/syncthing/install.go`. Change both.
- "Debug level" means `Logger().Debugf`. `Infof` shows with `--log-level info`.
- Some modules in `go.mod` are pinned on purpose. Read the comment next to the version before updating one.

## Before you finish

- For a bug, reproduce it before the fix and repeat the same steps after it.
- Run the `verify` skill before you commit.
- Commit with `git commit -s` (DCO) and a Conventional Commits title.
- PRs fill in `.github/pull_request_template.md` and carry exactly one of `release/bug-fix`, `release/new-feature`, `release/breaking-change` or `release/internal`. CI blocks the merge without it.
- Show the user the PR title and description, and wait for their OK before you open it.
