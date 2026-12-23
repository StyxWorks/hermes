#!/usr/bin/env bash
# Runs the full test suite with coverage and enforces a minimum coverage
# threshold on every package.
# NOTIFY_MIN_COVERAGE sets the threshold (default 85). NOTIFY_TEST_TIMEOUT sets
# the go test -timeout for each package's test binary (default 60s).
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

MIN_COVERAGE="${NOTIFY_MIN_COVERAGE:-85}"
COVERAGE_FILE="$ROOT_DIR/coverage.out"

echo "Running tests with coverage (minimum ${MIN_COVERAGE}%)..."

go test -timeout "${NOTIFY_TEST_TIMEOUT:-60s}" -coverprofile="$COVERAGE_FILE" -covermode=atomic ./...

echo ""
echo "Per-function coverage:"
go tool cover -func="$COVERAGE_FILE"

# go tool cover -func reports per-function lines; the last line is the total.
TOTAL_LINE=$(go tool cover -func="$COVERAGE_FILE" | tail -1)
TOTAL_PCT=$(echo "$TOTAL_LINE" | awk '{print $3}' | tr -d '%')

echo "$TOTAL_LINE"

if [[ -z "$TOTAL_PCT" ]]; then
    echo "Could not determine total coverage." >&2
    exit 1
fi

# Check each package on its own, from the profile: a healthy total can hide a
# package below the minimum. Profile lines are
# "<import path>/<file>.go:<range> <statements> <hit count>".
if ! awk -v min="$MIN_COVERAGE" '
    NR > 1 {
        pkg = $1
        sub(/\/[^\/]*$/, "", pkg)
        stmts[pkg] += $2
        if ($3 > 0) hit[pkg] += $2
    }
    END {
        for (pkg in stmts) {
            if (hit[pkg] * 100 < min * stmts[pkg]) {
                printf "FAIL: %s coverage %.2f%% is below the minimum %s%%.\n", pkg, hit[pkg] * 100 / stmts[pkg], min
                failed = 1
            }
        }
        exit failed
    }
' "$COVERAGE_FILE" >&2; then
    exit 1
fi

echo ""
echo "OK: every package meets the minimum ${MIN_COVERAGE}% threshold (total ${TOTAL_PCT}%)."
