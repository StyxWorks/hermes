#!/usr/bin/env bash
# Findings gate for the scanners in .github/workflows/security-scan.yml.
#
# Usage: scan-gate.sh <semgrep|grype|trivy|govulncheck> <report.json> [--json]
#
# Reads the scanner's native JSON report and lists every blocking finding:
#   semgrep      severity ERROR (or the newer HIGH / CRITICAL labels)
#   grype        severity High or Critical
#   trivy        severity HIGH or CRITICAL (vulnerabilities and secrets)
#   govulncheck  called vulnerabilities (`govulncheck -format json` stream)
#
# Default output is the gate log: one text line per finding, exit 1 if any.
# With --json, each finding is one compact JSON object per line with the
# fields severity, id, aliases, package, installed, fixed and location. An
# empty string or [] means the scanner did not provide that field. Both modes
# share the same filters and exit codes; only the output differs.
#
# Exit codes: 0 no blocking findings, 1 blocking findings, 2 the report is
# missing or not shaped like that scanner's output (never treated as clean).
set -euo pipefail

if [ "$#" -lt 2 ] || [ "$#" -gt 3 ]; then
  echo "usage: $0 <semgrep|grype|trivy|govulncheck> <report.json> [--json]" >&2
  exit 2
fi

tool="$1"
report="$2"
mode="text"
if [ "$#" -eq 3 ]; then
  if [ "$3" != "--json" ]; then
    echo "unknown option: $3" >&2
    exit 2
  fi
  mode="json"
fi

# jq programs below are single-quoted on purpose.
# shellcheck disable=SC2016
case "$tool" in
  semgrep)
    shape='(.results | type) == "array"'
    slurp=()
    filter='.results[]
      | select(.extra.severity | ascii_upcase | IN("ERROR", "HIGH", "CRITICAL"))
      | {severity: .extra.severity, id: .check_id, aliases: [], package: "",
         installed: "", fixed: "", location: "\(.path):\(.start.line)"}'
    ;;
  grype)
    shape='(.matches | type) == "array"'
    slurp=()
    filter='.matches[]
      | select(.vulnerability.severity | ascii_upcase | IN("HIGH", "CRITICAL"))
      | {severity: .vulnerability.severity, id: .vulnerability.id,
         aliases: [.relatedVulnerabilities[]?.id], package: .artifact.name,
         installed: .artifact.version,
         fixed: (.vulnerability.fix.versions // [] | join(",")),
         location: (.artifact.locations[0].path // "")}'
    ;;
  trivy)
    # Trivy omits .Results entirely when it has nothing to report.
    shape='(.SchemaVersion | type) == "number"'
    slurp=()
    filter='.Results[]? as $r
      | (
          ($r.Vulnerabilities[]?
            | select(.Severity | IN("HIGH", "CRITICAL"))
            | {severity: .Severity, id: .VulnerabilityID, aliases: [],
               package: .PkgName, installed: .InstalledVersion,
               fixed: (.FixedVersion // ""), location: $r.Target}),
          ($r.Secrets[]?
            | select(.Severity | IN("HIGH", "CRITICAL"))
            | {severity: .Severity, id: ("secret:" + .RuleID), aliases: [],
               package: "", installed: "", fixed: "",
               location: "\($r.Target):\(.StartLine)"})
        )'
    ;;
  govulncheck)
    # The report is a stream of messages, read as one array with -s. Only
    # called symbols block, the same rule as the govulncheck text gate. The
    # location is the last trace frame, the caller inside this module.
    # govulncheck has no severity field, so it is reported as n/a.
    shape='any(.[]; has("config"))'
    slurp=(-s)
    # Aliases (CVE and GHSA ids) come from the osv message for the finding.
    filter='(reduce (.[] | .osv? // empty) as $o ({}; .[$o.id] = ($o.aliases // []))) as $aliases
      | .[] | .finding? // empty
      | select((.trace[0].function // "") != "")
      | {severity: "n/a", id: .osv, aliases: ($aliases[.osv] // []),
         package: .trace[0].module, installed: (.trace[0].version // ""),
         fixed: (.fixed_version // ""),
         location: ((.trace[-1].position // {}) as $p
           | if $p.filename then "\($p.filename):\($p.line)" else "" end)}'
    ;;
  *)
    echo "unknown scanner: $tool" >&2
    exit 2
    ;;
esac

# Gate log line: "<severity> <id> <package>@<installed> fixed-in=<fixed> (<location>)".
# Rows without a package (semgrep, secrets) print "<severity> <id> <location>".
# shellcheck disable=SC2016
text_format='"\(.severity) \(.id) " + (
  if .package == "" then .location
  else "\(.package)@\(.installed) fixed-in=\(.fixed)"
    + (if .location == "" then "" else " (\(.location))" end)
  end)'

if [ ! -s "$report" ] || ! jq "${slurp[@]}" -e "$shape" "$report" >/dev/null 2>&1; then
  echo "ERROR: $tool report missing or malformed: $report" >&2
  exit 2
fi

if [ "$mode" = "json" ]; then
  if ! findings="$(jq "${slurp[@]}" -c "$filter" "$report")"; then
    echo "ERROR: could not evaluate $tool report: $report" >&2
    exit 2
  fi
  if [ -n "$findings" ]; then
    printf '%s\n' "$findings"
    exit 1
  fi
  exit 0
fi

if ! findings="$(jq "${slurp[@]}" -r "$filter | $text_format" "$report")"; then
  echo "ERROR: could not evaluate $tool report: $report" >&2
  exit 2
fi

if [ -n "$findings" ]; then
  echo "$tool: blocking findings:"
  echo "$findings"
  exit 1
fi

echo "$tool: no blocking findings"
