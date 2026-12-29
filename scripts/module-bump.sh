#!/usr/bin/env bash
# Moves one nested module to a released version of the root module. Used by
# .github/workflows/e2ee-bump.yml, which opens the pull request. It changes only
# that module's go.mod and go.sum, and never lowers the required version.
#
# Environment:
#   MODULE         directory of the nested module, for example providers/mqtt
#   VERSION        root tag (vX.Y.Z); empty means the latest one
#   GITHUB_OUTPUT  if set, receives changed, version and previous
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

readonly module="${MODULE:-}"
readonly dep=github.com/styxworks/hermes
readonly attempts=6
readonly delay=30 # seconds, multiplied by the attempt number
readonly tag_pattern='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'

fail() {
    echo "::error::$*" >&2
    exit 1
}

output() {
    echo "$1" >>"${GITHUB_OUTPUT:-/dev/null}"
}

required_version() {
    (cd "$module" && GOWORK=off go mod edit -json) |
        jq -r --arg dep "$dep" '.Require[] | select(.Path == $dep) | .Version'
}

# Only a nested module of this checkout: "." is the root itself.
modules="$(bash scripts/list-go-modules.sh)"
if [[ -z "$module" || "$module" == . ]] || ! grep -qxF -- "$module" <<<"$modules"; then
    fail "MODULE is not a nested module: $(printf '%q' "$module")"
fi

version="${VERSION:-}"
if [[ -z "$version" ]]; then
    version="$(git tag --list 'v*' | { grep -E "$tag_pattern" || true; } | sort -V | tail -n1)"
    [[ -n "$version" ]] || fail "No root tag vX.Y.Z found."
fi
[[ "$version" =~ $tag_pattern ]] || fail "Not a root version tag (vX.Y.Z): $(printf '%q' "$version")"
git rev-parse --quiet --verify "refs/tags/$version" >/dev/null || fail "Tag $version does not exist."

previous="$(required_version)"
[[ -n "$previous" ]] || fail "$module/go.mod does not require $dep."

# The required version can be a pre-release or pseudo-version. One with a higher
# X.Y.Z than the tag is newer than it; one with the same X.Y.Z is older.
core="${previous%%[-+]*}"
highest="$(printf '%s\n%s\n' "$core" "$version" | sort -V | tail -n1)"
if [[ "$previous" == "$version" || ("$core" != "$version" && "$highest" == "$core") ]]; then
    echo "$module already requires $dep $previous; nothing to do for $version."
    output changed=false
    exit 0
fi

export GOWORK=off
cd "$module"

# The module proxy can lag behind a tag that was just pushed.
for ((i = 1; ; i++)); do
    if go get "$dep@$version"; then
        break
    fi
    ((i < attempts)) || fail "go get $dep@$version failed $attempts times."
    echo "go get failed (attempt $i of $attempts); retrying in $((i * delay))s."
    sleep $((i * delay))
done
go mod tidy

cd - >/dev/null
[[ "$(required_version)" == "$version" ]] || fail "$module/go.mod does not require $version after go mod tidy."

# No build, vet or test here, on purpose: the workflow job later holds
# HERMES_BOT_TOKEN, so no dependency code may run in it. CI's required check
# does all three on the pull request, with GOWORK=off.

unexpected="$(git status --porcelain --untracked-files=all -- . \
    ":(exclude)$module/go.mod" ":(exclude)$module/go.sum")"
[[ -z "$unexpected" ]] || fail "Files other than $module/go.mod and go.sum changed:"$'\n'"$unexpected"

output changed=true
output "version=$version"
output "previous=$previous"
echo "$module now requires $dep $version (was $previous)."
