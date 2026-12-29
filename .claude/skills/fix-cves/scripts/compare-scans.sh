#!/usr/bin/env bash
# Compares two results of scan.sh.
#
#   compare-scans.sh before after   resolved, new and still open CVEs
set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "usage: $0 <label before> <label after>" >&2
  exit 2
fi

dir=${CVES_DIR:-/tmp/okteto-cves}

# One "binary<TAB>CVE" line per finding. Versions are left out on purpose: a
# binary can be updated and still have the CVE.
findings() {
  local file=$dir/$1/findings.tsv
  if [ ! -s "$file" ]; then
    echo "error: $file doesn't exist. Run scan.sh $1 until it finishes without errors" >&2
    return 1
  fi
  tail -n +2 "$file" | cut -f 1,2 | LC_ALL=C sort -u
}

section() {
  echo
  echo "## $1 ($(printf '%s' "$2" | grep -c '' || true))"
  if [ -n "$2" ]; then echo "$2"; fi
}

before=$(findings "$1")
after=$(findings "$2")

if ! cmp -s "$dir/$1/scanned" "$dir/$2/scanned"; then
  echo "error: the scans don't cover the same: $1 has $(cat "$dir/$1/scanned"), $2 has $(cat "$dir/$2/scanned")" >&2
  exit 1
fi

section "Resolved" "$(LC_ALL=C comm -23 <(echo "$before") <(echo "$after"))"
section "New" "$(LC_ALL=C comm -13 <(echo "$before") <(echo "$after"))"
section "Still open" "$(LC_ALL=C comm -12 <(echo "$before") <(echo "$after"))"
