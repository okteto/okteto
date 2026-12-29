# Review instructions

The CLI runs on macOS, Linux and Windows, and in CI. It talks to Okteto platforms that can be older than itself.

## Report as important

- Wrong behavior, lost data, leaked processes, goroutines or port-forwards, and credentials printed in logs or errors.
- A command, flag, `OKTETO_*` variable or manifest field that is removed, renamed or changes meaning without the `release/breaking-change` label.
- `deploy` or `destroy` changes that alter the ConfigMap or the JSON logs. The Okteto UI, `preview`, `pipeline` and the GitHub Actions read them.
- `up` or `down` changes that alter their output or exit codes. The VS Code and Docker extensions use them.
- GraphQL calls that fail against the previous Okteto chart version.
- Values that reach a shell or a remote command without quoting.
- Paths, signals or file permissions that don't work on Windows.
- Errors that the user can fix but that don't say how. They should be a `UserError` with a hint.
- An error that is neither returned nor logged.
- New behavior or a fixed bug without a test, error paths included.
- Customer names or internal systems in code, comments, tests or fixtures. This repo is public.

## Don't report

- What CI already checks: formatting, `golangci-lint`, spelling, and `schema.json` being out of date.
- Existing tests that use `assert` or branch in the body. Only new tests follow `.claude/rules/tests.md`.
- Problems in lines that the change doesn't touch, unless the change makes them worse.

Give at most five minor comments. If there are more, say how many you left out.
