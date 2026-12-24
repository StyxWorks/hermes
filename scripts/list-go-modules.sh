#!/usr/bin/env bash
# Prints the directory of every Go module in this repository, one per line,
# relative to the repository root: "." first, then any nested modules. Hidden,
# testdata and vendor directories are skipped.
#
# `go ... ./...` stops at a nested go.mod, so CI, the hooks and the coverage
# script run once for each directory listed here, with GOWORK=off.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

find . -mindepth 1 \
    \( -type d \( -name '.*' -o -name testdata -o -name vendor \) -prune \) \
    -o \( -type f -name go.mod -print \) |
    sed -e 's|/go\.mod$||' -e 's|^\./||' |
    LC_ALL=C sort
