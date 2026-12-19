#!/usr/bin/env bash
# Publishes the files of one folder as a rolling pre-release of this repository
# on a Forgejo server. The release and its tag are deleted and made again at
# the given commit, so the download links stay the same and serve the newest
# build. Between the delete and the last upload the release is incomplete.
#
#   publish-release.sh --check <folder>     changes nothing: may this token
#                                           publish, and what would it upload
#   publish-release.sh <folder> <commit>    publish; <commit> is a full id
#
# FORGEJO_TOKEN  a token that may push to the repository (required)
# FORGEJO_API    the repository's API address. Default: made from the origin
#                remote, https://<host>/api/v1/repos/<owner>/<name>
# RELEASE_TAG    the tag, and so the download address (default latest)
# RELEASE_NOTE   one more line for the release text, such as the build that
#                made the files
set -euo pipefail
export LC_ALL=C

usage() {
    sed -n '2,16s/^# \{0,1\}//p' "$0" >&2
    exit 2
}

check=false
if [[ ${1:-} == --check ]]; then
    check=true
    shift
fi
folder=${1:-}
commit=${2:-}
[[ -n $folder ]] || usage
[[ -d $folder ]] || { echo "publish-release: no folder at $folder" >&2; exit 2; }
: "${FORGEJO_TOKEN:?publish-release: set FORGEJO_TOKEN}"

# api_from_origin prints the API address for the origin remote, for both the
# https and the ssh form of the address.
api_from_origin() {
    local url host path
    url=$(git config --get remote.origin.url) || return 1
    url=${url%.git}
    if [[ $url =~ ^https?://([^/@]+@)?([^/]+)/(.+)$ ]]; then
        host=${BASH_REMATCH[2]}
        path=${BASH_REMATCH[3]}
    elif [[ $url =~ ^(ssh://)?[^@]+@([^:/]+)(:[0-9]+/|[:/])(.+)$ ]]; then
        host=${BASH_REMATCH[2]}
        path=${BASH_REMATCH[4]}
    else
        return 1
    fi
    printf 'https://%s/api/v1/repos/%s\n' "$host" "$path"
}

api=${FORGEJO_API:-}
if [[ -z $api ]]; then
    api=$(api_from_origin) \
        || { echo "publish-release: set FORGEJO_API (cannot read it from the origin remote)" >&2; exit 2; }
fi
tag=${RELEASE_TAG:-latest}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# The token reaches curl through a config on stdin, so it is never part of a
# command line. Prints the HTTP status; the answer goes to $tmp/answer.
request() {
    local method=$1 url=$2
    shift 2
    printf 'header = "Authorization: token %s"\n' "$FORGEJO_TOKEN" \
        | curl -sS -K - -o "$tmp/answer" -w '%{http_code}' -X "$method" "$@" "$url"
}

# expect <status> <what was asked> <acceptable status>...
expect() {
    local status=$1 what=$2 ok
    shift 2
    for ok in "$@"; do
        [[ $status == "$ok" ]] && return 0
    done
    echo "publish-release: $what answered HTTP $status" >&2
    if [[ -s $tmp/answer ]]; then
        head -c 300 "$tmp/answer" >&2
        echo >&2
    fi
    exit 1
}

mapfile -t files < <(find "$folder" -maxdepth 1 -type f | sort)
(( ${#files[@]} > 0 )) || { echo "publish-release: $folder holds no files" >&2; exit 1; }
for file in "${files[@]}"; do
    name=${file##*/}
    [[ $name =~ ^[A-Za-z0-9._-]+$ ]] \
        || { echo "publish-release: '$name' is not a plain file name" >&2; exit 1; }
done

status=$(request GET "$api")
expect "$status" "reading the repository" 200
repository=$(jq -r '.full_name' "$tmp/answer")
if [[ $(jq -r '.permissions.push' "$tmp/answer") != true ]]; then
    echo "publish-release: this token may not push to $repository" >&2
    exit 1
fi

if $check; then
    echo "The token may push to $repository. A publish would replace release $tag with:"
    for file in "${files[@]}"; do
        printf '  %s (%s bytes)\n' "${file##*/}" "$(stat -c %s "$file")"
    done
    exit 0
fi

[[ $commit =~ ^[0-9a-f]{40}$ ]] \
    || { echo "publish-release: give the full commit id, not '$commit'" >&2; exit 2; }

status=$(request GET "$api/releases/tags/$tag")
expect "$status" "reading release $tag" 200 404
if [[ $status == 200 ]]; then
    old=$(jq -r '.id' "$tmp/answer")
    status=$(request DELETE "$api/releases/$old")
    expect "$status" "deleting the old release $tag" 204
fi
status=$(request DELETE "$api/tags/$tag")
expect "$status" "deleting the old tag $tag" 204 404

{
    echo "The newest build of \`main\`. Every green build of \`main\` replaces these"
    echo "files, so this is not a versioned release. It is for testing only."
    echo
    echo "Commit: $commit"
    if [[ -n ${RELEASE_NOTE:-} ]]; then
        echo
        echo "$RELEASE_NOTE"
    fi
    echo
    echo "| File | Bytes |"
    echo "| --- | ---: |"
    for file in "${files[@]}"; do
        printf '| `%s` | %s |\n' "${file##*/}" "$(stat -c %s "$file")"
    done
} > "$tmp/text.md"
jq -n --arg tag "$tag" --arg commit "$commit" --rawfile text "$tmp/text.md" \
    '{tag_name: $tag, target_commitish: $commit, name: "Spork, newest build of main",
      body: $text, draft: false, prerelease: true}' > "$tmp/release.json"
status=$(request POST "$api/releases" -H 'Content-Type: application/json' -d "@$tmp/release.json")
expect "$status" "creating release $tag" 201
release=$(jq -r '.id' "$tmp/answer")
page=$(jq -r '.html_url' "$tmp/answer")

for file in "${files[@]}"; do
    name=${file##*/}
    status=$(request POST "$api/releases/$release/assets?name=$name" \
        -F "attachment=@$file;type=application/octet-stream")
    expect "$status" "uploading $name" 201
    echo "attached $name"
done

status=$(request GET "$api/releases/$release")
expect "$status" "reading the new release" 200
attached=$(jq '.assets | length' "$tmp/answer")
if (( attached != ${#files[@]} )); then
    echo "publish-release: the release holds $attached files, not ${#files[@]}" >&2
    exit 1
fi
if [[ $(jq -r '.target_commitish' "$tmp/answer") != "$commit" ]]; then
    echo "publish-release: the release does not point at $commit" >&2
    exit 1
fi
echo "Published $attached files at $commit: $page"
jq -r '.assets[].browser_download_url' "$tmp/answer"
