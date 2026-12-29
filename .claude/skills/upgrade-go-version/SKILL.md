---
name: upgrade-go-version
description: Upgrade the Go version that builds the Okteto CLI in both modules, the Dockerfile and the golang-ci image, checking the release for breaking changes and known regressions. Use only when asked to upgrade Go.
---

# Upgrade Go

You need the exact target version, such as `1.27.5`. If the user didn't give it, ask.

## 1. Check that the target is safe

Read the notes of every minor between the current version and the target:

- `https://go.dev/doc/go1.<minor>` for changes in the language, the tools, the standard library and the oldest supported macOS and Windows.
- `https://go.dev/doc/godebug` for defaults that change with the `go` line. Our `go.mod` keeps `x509sslcertoverrideplatform=0` on purpose: don't remove it.
- `https://go.dev/doc/devel/release` for the fixes in each patch.

Then search the golang/go issues for regressions reported against the target. The release notes don't list them: go1.27.0 to go1.27.3 broke connections through some TLS-inspecting middleboxes (golang/go#81199) and only the tracker said so. If a regression affects a CLI that talks to clusters behind proxies, on macOS, Linux and Windows, stop and tell the user.

For a minor, search both modules for what the notes say changed. The built-in `Explore` agent is good for this.

## 2. Check the golang-ci image

CI and `okteto test unit` run inside `okteto/golang-ci`, which has its own Go and `GOTOOLCHAIN=local`. If its Go is older than the `go` line in `go.mod`, every job fails. See what the pinned image has:

```bash
image=$(grep -om1 'okteto/golang-ci:[^ ]*' okteto.yml)
docker buildx imagetools inspect "$image" --format '{{json .Image}}' \
  | jq -r '(.config // (to_entries[0].value.config)).Env[]' | grep -E 'GOLANG|GOTOOLCHAIN'
```

If its Go is older than the target, ask the user for an image that has it. Without one, the upgrade can't pass CI: tell the user and stop.

## 3. Change the version

| Where                                   | What                                                   |
| --------------------------------------- | ------------------------------------------------------ |
| `go.mod` and `tools/go.mod`             | `go mod edit -go=<target>`, without a `toolchain` line |
| `Dockerfile`                            | `GOLANG_VERSION` and `GOLANG_SHA`                      |
| `.circleci/config.yml` and `okteto.yml` | The `okteto/golang-ci` image, the same in both files   |
| `contributing.md`                       | The Go version it names, when the minor changes        |

Get the digest with the command below. It covers every architecture:

```bash
docker buildx imagetools inspect golang:<target>-bookworm --format '{{.Manifest.Digest}}'
```

Then run `go mod tidy` in the root and in `tools/`. If more than the `go` line changes, find out why.

Leave `okteto/golang:1` in `okteto.yml` and the Go images inside `pkg/schema` tests and `integration/validate/manifests/`: they are sample data.

Check that nothing was missed:

```bash
grep -rnF '<old version>' go.mod tools/go.mod Dockerfile
grep -rhno 'okteto/golang-ci:[^ ]*' .circleci/config.yml okteto.yml
```

## 4. Check the result

1. `make test` and `make lint` in the root, and `cd tools && make test && make lint`. Run `go version` first: a local Go older than the target downloads the new one, unless `GOTOOLCHAIN=local`.
2. `docker build -t okteto-cli:test .`, or `okteto build cli` with an Okteto context.
3. `go version -m bin/okteto` after `make build` shows the target version.

If code has to change, change only what the new version needs. If the build breaks in a way you don't understand, stop and tell the user.

## 5. Open the PR

- **Title:** `chore: upgrade Go to <target>`. Add a ticket only if the user gives you one.
- **Description:** the template, with the old and new versions, the new image digests, which breaking changes you reviewed and why they do or don't affect us, and what you ran.
- **Labels:** `release/internal` and `run-e2e`.
- **Backports:** ask the user which release branches need it. The golang-ci image has to reach that branch first.
