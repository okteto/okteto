---
name: fix-cves
description: Scan the Okteto CLI Docker image for vulnerabilities and update the binaries, base images and Go modules that have a fix. Use only when asked to scan or fix CVEs in the CLI image.
hooks:
  PreToolUse:
    - matcher: 'Bash|PowerShell'
      hooks:
        - type: command
          command: 'cd "${CLAUDE_PROJECT_DIR}" && "$(git rev-parse --show-toplevel)"/.claude/skills/fix-cves/scripts/block-push.sh'
          onFailure: block
---

# Fix CVEs in the CLI image

The image has the CLI, its tools (`okteto-remote`, `okteto-supervisor`, `clean`), syncthing, kubectl, Helm 3, Helm 4, kustomize and git. Fix CRITICAL and HIGH first.

The PR and its commits describe what changes: the updated components and the CVEs that those updates resolve. Everything else from the scan goes in your reply to the user.

**The images stay on this machine.** Never push them to a registry, not even with another name or to a private one. Don't use `okteto build` here, because it pushes what it builds. Their names start with `localhost/`, so a push by mistake doesn't leave the machine. A hook also stops the commands that push, but it only reads their text, so don't rely on it.

## 1. Scan

```bash
.claude/skills/fix-cves/scripts/scan.sh before
```

It builds the image, scans it with three tools and prints one line per binary, CVE and package, with the scanners that report it. Each scanner sees things that the others miss, so the script fails if one isn't installed:

- **Trivy** covers the Go binaries, and the libraries inside git (glibc, OpenSSL and zlib). For these it lists only the CVEs that Debian has already fixed.
- **Grype** also covers busybox.
- **govulncheck** uses the Go team's database, which has problems in Go modules before the others or without a CVE. It gives no severity, so those lines say `UNKNOWN`: read the report at `https://pkg.go.dev/vuln/<id>`.

What no scanner gets right:

- **git itself.** Compare `GIT_VERSION` with <https://github.com/git/git/security/advisories> and the release notes.
- **CVE-2017-1000420 in syncthing is a false positive.** Its build info has a `v0.0.0-…` version, which Trivy reads as older than 0.14.33.

## 2. Choose the updates

| Update                                                       | What to do                                       |
| ------------------------------------------------------------ | ------------------------------------------------ |
| Patch version                                                | Apply it                                         |
| Minor or major version                                       | Ask the user first                               |
| `stdlib` CVEs in `okteto`, `remote`, `supervisor` or `clean` | Separate PR, with the `upgrade-go-version` skill |
| No fixed version yet                                         | Leave it and tell the user                       |

Versions and digests are `ARG`s at the top of the `Dockerfile`.

**Every image with a `_SHA`:** the digest wins over the tag, so a new tag alone still builds the old image. Update both. A tag can also be rebuilt with fixes under the same name, so check the digest even when the version doesn't change:

```bash
docker buildx imagetools inspect syncthing/syncthing:<version> --format '{{.Manifest.Digest}}'
```

**Every downloaded binary (kubectl, Helm, kustomize, syncthing):** check which Go built it with `go version -m <binary>`. Skip builds made with go1.27.0 to go1.27.3: some TLS-inspecting middleboxes reset their connections (golang/go#81199).

- **kubectl:** the latest patch of the highest Kubernetes minor that the latest Okteto release supports. Never remove it from the image.
- **syncthing:** three places change together: `SYNCTHING_VERSION`, `SYNCTHING_SHA` and `syncthingVersion` in `pkg/syncthing/install.go`, which is the version the CLI downloads on the user's machine. For a new minor, check that it still accepts the flags that `pkg/syncthing` and `tools/supervisor` pass.
- **Helm:** `HELM3_VERSION` and `HELM4_VERSION` are independent. Keep each one on its major.
- **git:** keep `NO_RUST=YesPlease` in both `make` calls, because the build stage has no cargo. Git 3.0 makes Rust mandatory, so it needs cargo first. Its libraries come from Debian when the image is built: a new `DEBIAN_BOOKWORM_SLIM_SHA` updates them.
- **ca-certificates:** `CA_CERTIFICATES_MIN_VERSION` is the oldest package that the build accepts. Raise it when a fix is in the certificates.

**Go modules:** `go get <module>@<version>` without `-u`, then `go mod tidy`. Do it in the root and in `tools/`, which has its own `go.mod`.

- Some versions are pinned on purpose, such as go-git. Read the comment next to them.
- `github.com/moby/buildkit` is replaced by Okteto's fork. Don't update it here.

## 3. Check

```bash
.claude/skills/fix-cves/scripts/scan.sh after
.claude/skills/fix-cves/scripts/compare-scans.sh before after
```

Only the CVEs listed as resolved count as fixed. If a CVE is in two packages of a binary, updating one of them doesn't resolve it. A new release can still carry the old dependency, whatever its notes say.

Then run the `verify` skill and every binary that you updated:

```bash
docker run --rm localhost/okteto-cli:after sh -c 'okteto version; kubectl version --client; helm version --short; helm4 version --short; kustomize version; git --version; /usr/bin-image/bin/syncthing --version'
```

If something fails after an update, revert that update, keep the others and tell the user.

## 4. Open the PR

If nothing changed, don't open one.

- **Title:** `fix: update vulnerable dependencies`
- **Description:** the template, with a table of component, before, after and resolved CVEs. Take the CVEs from the comparison.
- **Labels:** `area/security`, `release/internal` and `run-e2e`.
- **Backports:** ask the user which release branches need it. Each one takes a `backport release-X.Y` label.

In your reply, tell the user what you didn't update and why. Then delete the images and the results:

```bash
docker image rm localhost/okteto-cli:{before,before-git,after,after-git}
rm -r /tmp/okteto-cves
```

## Unattended runs

Only when the prompt says that nobody is there to answer:

- Don't apply anything that needs an answer. List it in your final message.
- If there is already an open PR against `master` with the `area/security` label, don't open another. Report in your final message.
- With `DRY_RUN=true`, stop after step 1 and report.
