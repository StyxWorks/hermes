#!/usr/bin/env bash
# Tests for scan-gate.sh (text and --json modes), render-scan-comment.sh and
# post-scan-comment.sh. Fixtures live in testdata/scan-comment/. Needs bash
# and jq only; the comment is never posted (the upsert guards are exercised
# without a GitHub token).
#
# Usage: test-scan-comment.sh
set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
fixtures="$here/testdata/scan-comment"
gate="$here/scan-gate.sh"
render="$here/render-scan-comment.sh"
post="$here/post-scan-comment.sh"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

failures=0
pass() { echo "ok - $1"; }
fail() {
  echo "not ok - $1"
  failures=$((failures + 1))
}

# expect_eq <name> <expected> <actual>
expect_eq() {
  if [ "$2" = "$3" ]; then pass "$1"; else
    fail "$1"
    printf '  expected:\n%s\n  actual:\n%s\n' "$2" "$3" >&2
  fi
}

# expect_has <name> <haystack> <needle> (fixed string)
expect_has() {
  if printf '%s' "$2" | grep -Fq -- "$3"; then pass "$1"; else
    fail "$1"
    printf '  missing: %s\n' "$3" >&2
  fi
}

# expect_lacks <name> <haystack> <needle> (fixed string)
expect_lacks() {
  if printf '%s' "$2" | grep -Fq -- "$3"; then
    fail "$1"
    printf '  unexpected: %s\n' "$3" >&2
  else pass "$1"; fi
}

# --- scan-gate.sh: text mode keeps the gate log and exit codes -------------

out="$(bash "$gate" grype "$fixtures/grype.json" 2>/dev/null)"
rc=$?
expect_eq "grype text gate log" "grype: blocking findings:
High CVE-2026-0001 golang.org/x/net@v0.1.0 fixed-in=1.2.4 (go.mod)
Critical GHSA-xxxx-yyyy-zzzz <img src=x onerror=alert(1)>@evil@1.0.0 fixed-in=" "$out"
expect_eq "grype text gate exit code" "1" "$rc"

out="$(bash "$gate" trivy "$fixtures/trivy-clean.json" 2>/dev/null)"
rc=$?
expect_eq "trivy clean gate log" "trivy: no blocking findings" "$out"
expect_eq "trivy clean gate exit code" "0" "$rc"

bash "$gate" trivy "$fixtures/trivy-malformed.json" > /dev/null 2>&1
expect_eq "malformed report exits 2" "2" "$?"

bash "$gate" trivy "$tmp/does-not-exist.json" > /dev/null 2>&1
expect_eq "missing report exits 2" "2" "$?"

: > "$tmp/empty.json"
bash "$gate" grype "$tmp/empty.json" > /dev/null 2>&1
expect_eq "empty report exits 2" "2" "$?"

bash "$gate" bogus "$fixtures/grype.json" > /dev/null 2>&1
expect_eq "unknown scanner exits 2" "2" "$?"

bash "$gate" grype "$fixtures/grype.json" --bogus > /dev/null 2>&1
expect_eq "unknown option exits 2" "2" "$?"

# --- scan-gate.sh: --json mode -------------------------------------------

out="$(bash "$gate" grype "$fixtures/grype.json" --json 2>/dev/null)"
rc=$?
expect_eq "grype json rows" "2" "$(printf '%s\n' "$out" | grep -c '^{')"
expect_eq "grype json exit code" "1" "$rc"
expect_has "grype json carries aliases" "$out" '"aliases":["GHSA-aaaa-bbbb-cccc"]'
expect_has "grype json carries fixed version" "$out" '"fixed":"1.2.4"'

out="$(bash "$gate" trivy "$fixtures/trivy-clean.json" --json 2>/dev/null)"
expect_eq "trivy clean json output empty" "" "$out"
expect_eq "trivy clean json exit code" "0" "$?"

out="$(bash "$gate" trivy "$fixtures/trivy-findings.json" --json 2>/dev/null)"
expect_has "trivy json vulnerability row" "$out" '"package":"github.com/x/y","installed":"1.0.0","fixed":"1.0.1","location":"go.mod"'
expect_has "trivy json secret row" "$out" '"id":"secret:aws-access-key","aliases":[],"package":"","installed":"","fixed":"","location":"go.mod:7"'

out="$(bash "$gate" semgrep "$fixtures/semgrep.json" --json 2>/dev/null)"
expect_eq "semgrep json keeps only ERROR" "1" "$(printf '%s\n' "$out" | grep -c '^{')"

out="$(bash "$gate" govulncheck "$fixtures/govulncheck-called.json" --json 2>/dev/null)"
expect_eq "govulncheck json keeps only called symbols" "1" "$(printf '%s\n' "$out" | grep -c '^{')"
expect_has "govulncheck json alias from osv message" "$out" '"aliases":["CVE-2026-1111"]'
expect_has "govulncheck json location is the caller frame" "$out" '"location":"internal/run.go:12"'
expect_has "govulncheck json has no severity" "$out" '"severity":"n/a"'

bash "$gate" govulncheck "$fixtures/govulncheck-clean.json" --json > /dev/null 2>&1
expect_eq "govulncheck clean json exit code" "0" "$?"

bash "$gate" govulncheck "$fixtures/trivy-malformed.json" --json > /dev/null 2>&1
expect_eq "govulncheck rejects a non-govulncheck stream" "2" "$?"

# --- render-scan-comment.sh ------------------------------------------------

mkdir -p "$tmp/mixed"
cp "$fixtures/govulncheck-called.json" "$tmp/mixed/govulncheck-root.json"
cp "$fixtures/govulncheck-clean.json" "$tmp/mixed/govulncheck-mqtt.json"
cp "$fixtures/semgrep.json" "$tmp/mixed/semgrep.json"
cp "$fixtures/grype.json" "$tmp/mixed/grype.json"
cp "$fixtures/trivy-malformed.json" "$tmp/mixed/trivy.json"

body="$(RUN_URL="https://example.invalid/run/1" HEAD_SHA="0123456789abcdef" bash "$render" "$tmp/mixed")"
expect_has "marker is the first line" "$(printf '%s' "$body" | head -n 1)" "<!-- hermes-security-scan -->"
expect_has "headline says incomplete and blocking" "$body" "## Security scan: Blocking findings and an incomplete scan"
expect_has "missing report is a scanner error" "$body" "| govulncheck (providers/matrix/e2ee) | Scanner error: no report was produced"
expect_has "malformed report is a scanner error" "$body" "| Trivy (filesystem) | Scanner error: report is malformed"
expect_has "clean scanner is shown as passed" "$body" "| govulncheck (providers/mqtt) | Passed, no blocking findings |"
expect_has "semgrep count" "$body" "| Semgrep | 1 blocking finding(s) |"
expect_has "grype count" "$body" "| Grype | 2 blocking finding(s) |"
expect_has "govulncheck row has the CVE alias" "$body" "CVE-2026-1111"
expect_has "govulncheck location is module-relative" "$body" "internal/run.go\\:12"
expect_has "footer shows short commit" "$body" "Commit \`0123456789ab\`"
expect_has "footer links the run" "$body" "[Workflow run](https://example.invalid/run/1)"

# Untrusted package names must not produce HTML, mentions or raw markup.
expect_has "package HTML is escaped" "$body" "&lt;img src=x onerror=alert\\(1\\)&gt;&#64;evil"
expect_lacks "no raw HTML from report data" "$body" "<img"
expect_lacks "no raw mention from report data" "$body" "@evil"

mkdir -p "$tmp/clean"
for f in govulncheck-root govulncheck-e2ee govulncheck-mqtt; do
  cp "$fixtures/govulncheck-clean.json" "$tmp/clean/$f.json"
done
cp "$fixtures/trivy-clean.json" "$tmp/clean/trivy.json"
# Grype with no findings above the bar: the gate passes.
printf '{"matches":[]}\n' > "$tmp/clean/grype.json"
printf '{"results":[]}\n' > "$tmp/clean/semgrep.json"
clean_body="$(bash "$render" "$tmp/clean")"
expect_has "all passed headline" "$clean_body" "## Security scan: All scanners passed"
expect_has "all passed verdict" "$clean_body" "No blocking findings were reported by any scanner."
expect_lacks "all passed has no detail tables" "$clean_body" "| Severity |"

# Row cap: 20 grype findings show 15 and say so.
{
  printf '{"matches":['
  for i in $(seq 1 20); do
    [ "$i" -gt 1 ] && printf ','
    printf '{"vulnerability":{"id":"CVE-2026-%04d","severity":"High"},"artifact":{"name":"pkg%d","version":"1.0.0"}}' "$i" "$i"
  done
  printf ']}\n'
} > "$tmp/many.json"
mkdir -p "$tmp/many"
cp "$tmp/many.json" "$tmp/many/grype.json"
many_body="$(bash "$render" "$tmp/many")"
expect_has "row cap says it truncated" "$many_body" "Showing 15 of 20."
expect_has "row cap keeps count of all findings" "$many_body" "| Grype | 20 blocking finding(s) |"
expect_eq "row cap renders 15 rows" "15" "$(printf '%s\n' "$many_body" | grep -c '^| High |')"

bash "$render" "$tmp/mixed" > /dev/null 2>&1
expect_eq "render exits 0 with scanner errors" "0" "$?"

bash "$render" > /dev/null 2>&1
expect_eq "render without a directory exits 2" "2" "$?"

# --- post-scan-comment.sh: guards never fail the run ----------------------

bash "$post" "$tmp/does-not-exist.md" > "$tmp/post.out" 2>&1
expect_eq "post without a body exits 0" "0" "$?"
expect_has "post without a body warns" "$(cat "$tmp/post.out")" "::warning::"

printf 'plain body\n' > "$tmp/nomarker.md"
REPO=o/r PR_NUMBER=1 bash "$post" "$tmp/nomarker.md" > "$tmp/post.out" 2>&1
expect_eq "post without the marker exits 0" "0" "$?"
expect_has "post without the marker warns" "$(cat "$tmp/post.out")" "does not start with the marker"

printf '%s\n' "$clean_body" > "$tmp/ok.md"
env -u REPO -u PR_NUMBER bash "$post" "$tmp/ok.md" > "$tmp/post.out" 2>&1
expect_eq "post without repo context exits 0" "0" "$?"
expect_has "post without repo context warns" "$(cat "$tmp/post.out")" "REPO or PR_NUMBER is not set"

if [ "$failures" -gt 0 ]; then
  echo "$failures test(s) failed" >&2
  exit 1
fi
echo "all scan comment tests passed"
