#!/usr/bin/env bash
# Scans the CLI image with Trivy, Grype and govulncheck, and merges what they find.
#
#   scan.sh before               builds the image from this repo and scans it
#   scan.sh release <image>      scans an image that Docker already has
#
# The image stays on this machine. The scanners read an exported file, so none of
# them contacts a registry for it. The localhost/ in its name is on purpose: if
# someone pushes it by mistake, Docker looks for a registry on this machine.
#
# Results go to $CVES_DIR/<label>, by default /tmp/okteto-cves/<label>.
set -euo pipefail

label=${1:-}
if [[ ! "$label" =~ ^[a-z0-9][a-z0-9.-]*$ ]] || [ "$#" -gt 2 ]; then
  echo "usage: $0 <label> [image]" >&2
  exit 2
fi

# First of all, so a scan that fails doesn't leave an old result to compare.
out=${CVES_DIR:-/tmp/okteto-cves}/$label
rm -rf "$out"
mkdir -p "$out/bin" "$out/govulncheck"

# A missing scanner is an error: without it, its findings would look fixed.
missing=()
for tool in docker jq go trivy grype govulncheck; do
  command -v "$tool" >/dev/null || missing+=("$tool")
done
if [ "${#missing[@]}" -gt 0 ]; then
  echo "error: not installed: ${missing[*]}" >&2
  echo "  trivy and grype: brew install trivy grype" >&2
  echo "  govulncheck: go install golang.org/x/vuln/cmd/govulncheck@latest" >&2
  exit 1
fi

export TRIVY_DISABLE_TELEMETRY=true TRIVY_SKIP_VERSION_CHECK=true GRYPE_CHECK_FOR_APP_UPDATE=false

image=${2:-}
if [ -z "$image" ]; then
  image=localhost/okteto-cli:$label
  root=$(git rev-parse --show-toplevel)
  docker build --load -t "$image" "$root"
  # git is linked statically, so its libraries are only visible in its build stage.
  docker build --load --target git-builder -t "$image-git" "$root"
  docker save -o "$out/git.tar" "$image-git"
  echo "image and git libraries" >"$out/scanned"
else
  echo "The libraries inside git are not scanned: that needs the build stage" >&2
  echo "image" >"$out/scanned"
fi
docker save -o "$out/image.tar" "$image"

echo "Scanning with Trivy" >&2
trivy image --quiet --scanners vuln --format json -o "$out/trivy.json" --input "$out/image.tar"
if [ -f "$out/git.tar" ]; then
  trivy image --quiet --scanners vuln --ignore-unfixed --list-all-pkgs --format json -o "$out/trivy-git.json" --input "$out/git.tar"
  if ! jq -e '[.Results[]?.Packages[]?.Name] | contains(["libc6-dev", "libssl-dev", "zlib1g-dev"])' "$out/trivy-git.json" >/dev/null; then
    echo "error: the git-builder stage no longer has the Debian packages that this script looks for" >&2
    exit 1
  fi
else
  echo '{}' >"$out/trivy-git.json"
fi

echo "Scanning with Grype" >&2
grype --quiet "docker-archive:$out/image.tar" -o json --file "$out/grype.json"

echo "Scanning with govulncheck" >&2
container=$(docker create "$image")
trap 'docker rm "$container" >/dev/null' EXIT
docker cp --quiet "$container:/usr/local/bin/." "$out/bin"
docker cp --quiet "$container:/usr/bin-image/bin/." "$out/bin"
for binary in "$out"/bin/*; do
  # Only Go binaries have build information. The rest are scripts.
  if [[ "$(go version -m "$binary" 2>/dev/null)" == *$'\tpath\t'* ]]; then
    name=$(basename "$binary")
    govulncheck -mode=binary -format json "$binary" |
      jq --arg binary "$name" '. + {binary: $binary}' >"$out/govulncheck/$name.json"
  fi
done
jq -s . "$out"/govulncheck/*.json >"$out/govulncheck.json"

# A scanner that ends well but writes nothing would look like a clean image.
jq -e .SchemaVersion "$out/trivy.json" >/dev/null || { echo "error: Trivy wrote no report" >&2; exit 1; }
jq -e '.matches | type == "array"' "$out/grype.json" >/dev/null || { echo "error: Grype wrote no report" >&2; exit 1; }
for report in "$out"/govulncheck/*.json; do
  jq -es 'any(.config)' "$report" >/dev/null || { echo "error: govulncheck wrote no report in $report" >&2; exit 1; }
done

# One line per binary, CVE and package, with the scanners that report it. The
# scanners use different IDs for the same problem, so GO and GHSA IDs become
# their CVEs. An ID without a CVE stays as it is, and GO wins over GHSA.
jq -rn \
  --slurpfile trivy "$out/trivy.json" \
  --slurpfile git "$out/trivy-git.json" \
  --slurpfile grype "$out/grype.json" \
  --slurpfile go "$out/govulncheck.json" '
  def rank: {CRITICAL: 0, HIGH: 1, UNKNOWN: 2, MEDIUM: 3, LOW: 4, NEGLIGIBLE: 5}[.] // 2;
  ([$go[0][] | .osv // empty | [.id] + (.aliases // [])] | unique) as $groups
  | (reduce $groups[] as $group ({}; reduce $group[] as $id (.; .[$id] = ((.[$id] // []) + $group)))) as $aliases
  | def cves: map(select(startswith("CVE-"))) | unique;
    def ids: (map(., ($aliases[.] // [])[]) | unique) as $all
      | if (cves | length) > 0 then cves
        elif ($all | cves | length) > 0 then $all | cves
        else [($all | map(select(startswith("GO-")))[0]) // .[0]] end;
  [
    ($trivy[0].Results[]? | .Target as $target | .Vulnerabilities[]?
      | {scanner: "trivy", binary: $target, id: ([.VulnerabilityID] | ids[]), severity: .Severity,
         package: .PkgName, version: .InstalledVersion, fixed: .FixedVersion}),
    ($git[0].Results[]?.Vulnerabilities[]?
      | select(.PkgName | IN("libc6-dev", "libssl-dev", "zlib1g-dev"))
      | {scanner: "trivy", binary: "git", id: ([.VulnerabilityID] | ids[]), severity: .Severity,
         package: .PkgName, version: .InstalledVersion, fixed: .FixedVersion}),
    ($grype[0].matches[]
      | . as $match | .artifact.locations[]
      | {scanner: "grype", binary: .path, id: ([$match.vulnerability.id, $match.relatedVulnerabilities[]?.id] | ids[]),
         severity: ($match.vulnerability.severity | ascii_upcase), package: $match.artifact.name,
         version: $match.artifact.version, fixed: ($match.vulnerability.fix.versions | join(", "))}),
    ($go[0][] | select(.finding) | .binary as $binary | .finding
      | {scanner: "govulncheck", $binary, id: ([.osv] | ids[]), severity: "UNKNOWN",
         package: .trace[0].module, version: .trace[0].version, fixed: .fixed_version})
  ]
  | map(.binary |= (split("/") | last))
  | group_by([.binary, .id, .package])
  | map({
      binary: .[0].binary, id: .[0].id,
      severity: (map(.severity) | map(select(. != "UNKNOWN")) | min_by(rank) // "UNKNOWN"),
      package: .[0].package, version: .[0].version,
      fixed: (map(.fixed | select(. != null and . != ""))[0] // "-"),
      scanners: (map(.scanner) | unique | join(","))
    })
  | sort_by([(.severity | rank), .binary, .id, .package])
  | (["binary", "id", "severity", "package", "version", "fixed", "scanners"] | @tsv),
    (.[] | [.binary, .id, .severity, .package, .version, .fixed, .scanners] | @tsv)
' >"$out/findings.tsv.tmp"
mv "$out/findings.tsv.tmp" "$out/findings.tsv"
rm -r "${out:?}/bin" "$out"/*.tar

cat "$out/findings.tsv"
