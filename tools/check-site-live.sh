#!/usr/bin/env bash
# Checks the live site after a deploy. It fails unless:
#
#   - https://<host>/ answers with the home page that the build made,
#   - http://<host>/ leads to https://<host>/,
#   - https://www.<host>/ leads to https://<host>/.
#
# GitHub Pages serves a new deploy after a short delay, so the script asks
# again until the page matches or the wait is over. Each request adds a new
# query string, so a cached copy of the old page does not answer.
#
#   bash tools/check-site-live.sh <sha256 of the built index.html>
#
#   SITE_HOST   the host of the site (default rtxspork.com)
#   SITE_WAIT   the seconds to wait for the new page at most (default 600)
set -euo pipefail

want="${1:-}"
if ! [[ "$want" =~ ^[0-9a-f]{64}$ ]]; then
    echo "usage: bash tools/check-site-live.sh <sha256 of the built index.html>" >&2
    exit 2
fi
host="${SITE_HOST:-rtxspork.com}"
wait_seconds="${SITE_WAIT:-600}"
case "$wait_seconds" in
    '' | *[!0-9]*)
        echo "SITE_WAIT must be a whole number of seconds, not '${wait_seconds}'." >&2
        exit 2
        ;;
esac

# fetch_hash prints the SHA-256 of the page at the address, or nothing when
# the request fails.
fetch_hash() {
    local body
    body="$(mktemp)"
    if curl --fail --silent --show-error --proto '=https' --max-time 30 --output "$body" "$1"; then
        sha256sum "$body" | cut -d ' ' -f 1
    fi
    rm -f "$body"
}

# redirect_of prints the status code and the target of the first answer at
# the address.
redirect_of() {
    curl --silent --output /dev/null --max-time 30 --write-out '%{http_code} %{redirect_url}' "$1" || true
}

deadline=$((SECONDS + wait_seconds))
try=1
while :; do
    got="$(fetch_hash "https://${host}/?deploy-check=$(date +%s)-${try}")"
    if [ "$got" = "$want" ]; then
        echo "https://${host}/ serves the page that the build made."
        break
    fi
    if [ "$SECONDS" -ge "$deadline" ]; then
        echo "https://${host}/ does not serve the page that the build made after ${wait_seconds} seconds." >&2
        exit 1
    fi
    try=$((try + 1))
    sleep 20
done

failed=0
for from in "http://${host}/" "https://www.${host}/"; do
    answer="$(redirect_of "$from")"
    case "$answer" in
        "301 https://${host}/" | "308 https://${host}/")
            echo "${from} leads to https://${host}/."
            ;;
        *)
            echo "${from} does not lead to https://${host}/: the answer was '${answer}'." >&2
            failed=1
            ;;
    esac
done
exit "$failed"
