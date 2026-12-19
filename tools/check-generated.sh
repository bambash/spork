#!/usr/bin/env bash
# Runs the code generators and fails when a generated file in the repository
# is stale. CI runs it. Run it from the root of the repository.
#
# A generator that a directive starts with "go run <package>@<version>" is not
# in go.mod, so "go mod download" does not fetch it. The go command downloads
# it when the directive runs, and it asks the module proxy about the newest
# version of the generator on every run, also when the download is in the
# module cache. A short network fault therefore fails "go generate".
#
# So this script runs "go generate" again after a failure. A later try keeps
# what an earlier try downloaded. A generator that fails for another reason
# fails every try and prints its own message each time.
#
#   GENERATE_TRIES   how many times to run "go generate" at most (default 3)
#   GENERATE_PAUSE   the seconds to wait after the first failure; the wait
#                    grows by the same amount after each later one (default 15)
#   WEB_DIST         the folder of the web build, which is not compared
#                    (default internal/webui/dist)
set -euo pipefail

tries="${GENERATE_TRIES:-3}"
pause="${GENERATE_PAUSE:-15}"
web_dist="${WEB_DIST:-internal/webui/dist}"

case "$tries" in
    *[!0-9]*)
        echo "GENERATE_TRIES must be a whole number above zero, not '${tries}'." >&2
        exit 2
        ;;
esac
case "$pause" in
    *[!0-9]*)
        echo "GENERATE_PAUSE must be a whole number of seconds, not '${pause}'." >&2
        exit 2
        ;;
esac

# A number with a leading zero is still a decimal number here.
tries=$((10#$tries))
pause=$((10#$pause))
if [ "$tries" -lt 1 ]; then
    echo "GENERATE_TRIES must be a whole number above zero." >&2
    exit 2
fi

attempt=1
until go generate ./...; do
    if [ "$attempt" -ge "$tries" ]; then
        echo "go generate failed ${tries} times. Its own messages above say why." >&2
        exit 1
    fi
    wait_seconds=$((attempt * pause))
    echo "go generate failed (try ${attempt} of ${tries}). Trying again in ${wait_seconds} seconds." >&2
    sleep "$wait_seconds"
    attempt=$((attempt + 1))
done

if ! git diff --exit-code -- . ":(exclude)${web_dist}"; then
    echo "Generated files are stale. Run 'go generate ./...' and commit the result." >&2
    exit 1
fi
