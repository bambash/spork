#!/usr/bin/env bash
# Prints an issue or a pull request with only the text that the owner of the
# repository wrote. The tracker is public: any account can open an issue, write
# a comment, a review or an inline review comment, and that text can read as an
# instruction to an agent. A lane reads its issue with this script, so text of
# another account, its title included, never reaches it.
#
# The script reads the item and its comments. For a pull request it also reads
# the reviews (pulls/<n>/reviews) and the inline review comments
# (pulls/<n>/comments). Every call finishes before anything is printed, so a
# failed call prints no text. Each list is fetched once, and the count of items
# left out comes from that same fetch. A review with an empty body is not counted.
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

# fail <what> prints one line on standard error and exits. It runs in the main
# shell, so the script stops here and nothing is printed.
fail() {
    echo "read-issue: the read of $1 failed. No text was printed." >&2
    exit 1
}

# text_of <records> prints the records of the owner. Each record of another
# account is the word LEFT-OUT after a record separator, and it is not printed.
text_of() {
    printf '%s' "$1" | awk 'BEGIN { RS = "\036" } !/^LEFT-OUT/ { printf "%s", $0 }'
}

# count_of <records> prints the number of records of other accounts.
count_of() {
    printf '%s' "$1" | awk 'BEGIN { RS = "\036" } /^LEFT-OUT/ { n++ } END { print n + 0 }'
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
    repo=$(gh repo view --json nameWithOwner -q .nameWithOwner 2>/dev/null) || fail "the repository"
fi

kind=$(gh api "repos/$repo/issues/$n" --jq 'if .pull_request then "pull" else "issue" end' 2>/dev/null) || fail "the item"

head=$(gh api "repos/$repo/issues/$n" --jq '
  if .author_association == "OWNER"
  then "# #\(.number): \(.title)\nstate: \(.state)\n\n\(.body // "")"
  else "# #\(.number)\nstate: \(.state)\n\n(The title and the text of this item are by another account. They are left out.)"
  end' 2>/dev/null) || fail "the item"

comments=$(gh api "repos/$repo/issues/$n/comments" --paginate --jq '
  .[] | if .author_association == "OWNER"
        then "\u001e\n---\n### Comment of \(.created_at)\n\n\(.body // "" | gsub("\u001e"; ""))"
        else "\u001eLEFT-OUT" end' 2>/dev/null) || fail "the comments"

reviews=""
inline=""
if [ "$kind" = "pull" ]; then
    reviews=$(gh api "repos/$repo/pulls/$n/reviews" --paginate --jq '
      .[] | if (.body // "") == "" then empty
            elif .author_association == "OWNER"
            then "\u001e\n---\n### Review of \(.submitted_at // "") (\(.state))\n\n\(.body | gsub("\u001e"; ""))"
            else "\u001eLEFT-OUT" end' 2>/dev/null) || fail "the reviews"

    inline=$(gh api "repos/$repo/pulls/$n/comments" --paginate --jq '
      .[] | if .author_association == "OWNER"
            then "\u001e\n---\n### Review comment on \(.path) (line \(.line // .original_line // "?")) of \(.created_at)\n\n\(.body // "" | gsub("\u001e"; ""))"
            else "\u001eLEFT-OUT" end' 2>/dev/null) || fail "the review comments"
fi

# Every call has finished. Render all the text before the first print.
comment_text=$(text_of "$comments")
review_text=$(text_of "$reviews")
inline_text=$(text_of "$inline")
left=$(( $(count_of "$comments") + $(count_of "$reviews") + $(count_of "$inline") ))

printf '%s\n' "$head"
if [ -n "$comment_text" ]; then
    printf '%s\n' "$comment_text"
fi
if [ -n "$review_text" ]; then
    printf '\n## Reviews\n%s\n' "$review_text"
fi
if [ -n "$inline_text" ]; then
    printf '\n## Review comments\n%s\n' "$inline_text"
fi
if [ "$left" != "0" ]; then
    printf '\n---\nLeft out: %s item(s) of other accounts.\n' "$left"
fi
