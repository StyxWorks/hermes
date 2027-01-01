#!/usr/bin/env bash
# Renders the sticky pull request comment for .github/workflows/security-scan.yml.
#
# Usage: render-scan-comment.sh <reports-dir>
#
# Reads the report files the scanner jobs uploaded (all flat in reports-dir,
# named as in REPORTS below) and writes the comment body to stdout. Findings
# come from scan-gate.sh --json, so the comment applies the same blocking rules
# as the gate. A missing or malformed report is shown as a scanner error,
# never as a clean result.
#
# Report contents are untrusted (package names, rule ids and paths can come
# from the scanned tree). Every cell goes through esc() in the jq program
# below before it is written. Environment: RUN_URL and HEAD_SHA (optional,
# shown in the footer).
set -euo pipefail

if [ "$#" -ne 1 ]; then
  echo "usage: $0 <reports-dir>" >&2
  exit 2
fi

reports="$1"
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
gate="$script_dir/scan-gate.sh"

# Must match the marker that post-scan-comment.sh looks for.
marker='<!-- hermes-security-scan -->'
max_rows_per_scanner=15
max_rows_total=40

# label | scan-gate tool | report file | module directory (for locations)
REPORTS=(
  'govulncheck (root module)|govulncheck|govulncheck-root.json|'
  'govulncheck (providers/matrix/e2ee)|govulncheck|govulncheck-e2ee.json|providers/matrix/e2ee'
  'govulncheck (providers/mqtt)|govulncheck|govulncheck-mqtt.json|providers/mqtt'
  'Semgrep|semgrep|semgrep.json|'
  'Grype|grype|grype.json|'
  'Trivy (filesystem)|trivy|trivy.json|'
)

# Escapes one untrusted value for a markdown table cell: no raw HTML, no
# mentions, no issue or emoji autolinks, no pipes, one line, bounded length.
# shellcheck disable=SC2016
read -r -d '' jq_lib <<'JQ' || true
def esc:
  tostring
  | gsub("[\r\n\t]+"; " ")
  | .[0:120]
  | gsub("&"; "&amp;")
  | gsub("<"; "&lt;")
  | gsub(">"; "&gt;")
  | gsub("#"; "&#35;")
  | gsub("@"; "&#64;")
  | gsub("(?<c>[\\\\`*_{}\\[\\]()+!|~:])"; "\\\(.c)");
def cell: if . == null or . == "" then "-" else esc end;
JQ

# One table row per finding, capped by $limit.
# shellcheck disable=SC2016
row_program='
  .[:$limit][]
  | "| \(.severity | cell) | \(.id | cell) | "
    + (if (.aliases // []) == [] then "-" else ((.aliases | map(esc) | join(", "))) end)
    + " | \(.package | cell) | \(.installed | cell) | \(.fixed | cell) | "
    + ((if .location == "" or $prefix == "" then .location else $prefix + "/" + .location end) | cell)
    + " |"'

rows_shown_total=0
summary_rows=()
detail_sections=()
scanner_errors=0
findings_total=0

for entry in "${REPORTS[@]}"; do
  IFS='|' read -r label tool file prefix <<< "$entry"
  path="$reports/$file"

  rc=0
  findings="$(bash "$gate" "$tool" "$path" --json 2>/dev/null)" || rc=$?

  if [ "$rc" -eq 2 ]; then
    scanner_errors=$((scanner_errors + 1))
    if [ -s "$path" ]; then
      result="Scanner error: report is malformed, so it cannot be read"
    else
      result="Scanner error: no report was produced (the scanner failed or did not run)"
    fi
    summary_rows+=("| $label | $result |")
    continue
  fi

  if [ "$rc" -eq 0 ]; then
    summary_rows+=("| $label | Passed, no blocking findings |")
    continue
  fi

  count="$(printf '%s\n' "$findings" | jq -Rs 'split("\n") | map(select(length > 0)) | length')"
  findings_total=$((findings_total + count))
  summary_rows+=("| $label | $count blocking finding(s) |")

  remaining=$((max_rows_total - rows_shown_total))
  limit=$max_rows_per_scanner
  if [ "$remaining" -lt "$limit" ]; then
    limit=$remaining
  fi
  shown=0
  if [ "$limit" -gt 0 ]; then
    rows="$(printf '%s\n' "$findings" | jq -rs --arg prefix "$prefix" --argjson limit "$limit" \
      "$jq_lib $row_program")"
    shown="$(printf '%s\n' "$rows" | grep -c '^|' || true)"
  fi
  rows_shown_total=$((rows_shown_total + shown))

  section="### $label: $count blocking finding(s)"$'\n\n'
  section+="| Severity | ID | Aliases | Package | Installed | Fixed in | Location |"$'\n'
  section+="|---|---|---|---|---|---|---|"$'\n'
  if [ "$shown" -gt 0 ]; then
    section+="$rows"$'\n'
  fi
  if [ "$shown" -lt "$count" ]; then
    section+=$'\n'"Showing $shown of $count. The full report is in the security-report artifacts of the workflow run."$'\n'
  fi
  detail_sections+=("$section")
done

verdict=""
if [ "$scanner_errors" -gt 0 ] && [ "$findings_total" -gt 0 ]; then
  headline="Blocking findings and an incomplete scan"
elif [ "$findings_total" -gt 0 ]; then
  headline="Blocking findings"
elif [ "$scanner_errors" -gt 0 ]; then
  headline="Scan incomplete"
else
  headline="All scanners passed"
fi
if [ "$scanner_errors" -gt 0 ]; then
  verdict="A scanner did not produce a usable report, so this result is not a clean pass. Check the job log for that scanner."
elif [ "$findings_total" -eq 0 ]; then
  verdict="No blocking findings were reported by any scanner."
fi

echo "$marker"
echo "## Security scan: $headline"
echo
if [ -n "$verdict" ]; then
  echo "$verdict"
  echo
fi
echo "| Scanner | Result |"
echo "|---|---|"
printf '%s\n' "${summary_rows[@]}"
echo
for section in "${detail_sections[@]+"${detail_sections[@]}"}"; do
  printf '%s\n' "$section"
done

footer="Blocking rules match the workflow gates: govulncheck (called symbols), Semgrep (ERROR), Grype and Trivy (High and Critical)."
if [ -n "${HEAD_SHA:-}" ]; then
  footer+=" Commit \`${HEAD_SHA:0:12}\`."
fi
if [ -n "${RUN_URL:-}" ]; then
  footer+=" [Workflow run]($RUN_URL)."
fi
echo "---"
echo "$footer"
echo
echo "Rows shown: $rows_shown_total of $findings_total finding(s), at most $max_rows_total in total."
