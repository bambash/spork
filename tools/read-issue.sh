#!/usr/bin/env bash
# Prints an issue or a pull request with only the text that the owner of the
# repository wrote. The tracker is public, so any account can write a comment,
# and a comment can hold text that reads as an instruction to an agent. A lane
# reads its issue with this script, so text of another account never reaches it.
# Text of another account is left out and counted, and this script never prints it.
#
#   bash tools/read-issue.sh <number>
#
#   SPORK_REPO   the repository as owner/name (default: the repository of the
#                current folder, from gh)
set -euo pipefail

usage() {
    echo "usage: tools/read-issue.sh <number>" >&2
    exit 2
}

if [ "$#" -ne 1 ]; then
    usage
fi
n="$1"
case "$n" in
    ''|*[!0-9]*) usage ;;
esac
case "$n" in
    *[1-9]*) ;;
    *) usage ;;
esac
n=$((10#$n))

repo="${SPORK_REPO:-}"
if [ -z "$repo" ]; then
    repo="$(gh repo view --json nameWithOwner -q .nameWithOwner)"
fi

gh api "repos/$repo/issues/$n" --jq '
  "# #\(.number): \(.title)\nstate: \(.state)\n",
  (if .author_association == "OWNER" then .body // "" else "(The text of this item is by another account. It is left out.)" end)'

gh api "repos/$repo/issues/$n/comments" --paginate --jq '
  .[] | select(.author_association == "OWNER") | "\n---\n### Comment of \(.created_at)\n\n\(.body)"'

left=$(gh api "repos/$repo/issues/$n/comments" --paginate \
    --jq '[.[] | select(.author_association != "OWNER")] | length' |
    awk '{ s += $1 } END { print s + 0 }')
if [ "$left" != "0" ]; then
    printf '\n---\nLeft out: %s comment(s) of other accounts.\n' "$left"
fi
