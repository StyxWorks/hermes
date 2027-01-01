#!/usr/bin/env bash
# Creates or updates the sticky security-scan comment on a pull request.
#
# Usage: post-scan-comment.sh <comment-body.md>
#
# Environment: GH_TOKEN (token with pull-requests: write), REPO (owner/name),
# PR_NUMBER. The first line of the body is the marker. Only a comment that
# carries the marker and was written by github-actions[bot] is updated, so a
# user cannot hijack the sticky comment by copying the marker.
#
# Commenting is best effort: every failure is a workflow warning and exit 0.
# A fork PR has a read-only token, so it cannot comment; the caller skips it.
set -uo pipefail

body="${1:-}"
if [ "$#" -ne 1 ] || [ ! -s "$body" ]; then
  echo "::warning::No security scan comment body to post"
  exit 0
fi

marker="$(head -n 1 "$body")"
case "$marker" in
  "<!-- hermes-security-scan"*) ;;
  *)
    echo "::warning::Security scan comment body does not start with the marker; not posting"
    exit 0
    ;;
esac

if [ -z "${REPO:-}" ] || [ -z "${PR_NUMBER:-}" ]; then
  echo "::warning::REPO or PR_NUMBER is not set; not posting the security scan comment"
  exit 0
fi

# Ids of earlier sticky comments written by the bot, oldest first.
if ! ids="$(gh api --paginate "repos/$REPO/issues/$PR_NUMBER/comments" \
  | jq -r --arg marker "$marker" '
      .[]
      | select(.user.login == "github-actions[bot]" and ((.body // "") | startswith($marker)))
      | .id')"; then
  echo "::warning::Could not list the pull request comments; not posting the security scan comment"
  exit 0
fi

existing="$(printf '%s\n' "$ids" | head -n 1)"
if [ -n "$existing" ]; then
  if ! gh api --method PATCH "repos/$REPO/issues/comments/$existing" -F body=@"$body" > /dev/null; then
    echo "::warning::Could not update the security scan comment"
  fi
  exit 0
fi

if ! gh api --method POST "repos/$REPO/issues/$PR_NUMBER/comments" -F body=@"$body" > /dev/null; then
  echo "::warning::Could not create the security scan comment"
fi
exit 0
