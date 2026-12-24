#!/usr/bin/env bash
# Runs one step of the CI checks. The stages of the Jenkinsfile and the jobs
# of .github/workflows/pr.yaml and .github/workflows/security.yaml call this
# script, so Varroa and GitHub Actions run the same commands. You can run a
# step on your machine too. Run it from any folder.
#
#   bash tools/ci.sh web            the workbench: install, licence check,
#                                   typecheck and lint, tests, build
#   bash tools/ci.sh web-csp        every page of the built workbench under the
#                                   content security policy, in a headless
#                                   browser (needs the build and SITE_BROWSER)
#   bash tools/ci.sh web-csp-daemon the same check against a spork binary that
#                                   runs in a temporary home, not a demo (Linux
#                                   only; needs Go, the build and SITE_BROWSER)
#   bash tools/ci.sh web-audit      npm audit of the packages that the
#                                   workbench ships
#   bash tools/ci.sh site           the brochure site: install, tests, build,
#                                   check, accessibility check (needs Edge
#                                   or Chrome)
#   bash tools/ci.sh docs           the tests of tools/check_links.py, then
#                                   the links of every tracked Markdown file
#                                   and the decision numbers in them and in
#                                   the comments of the Go files;
#                                   then the tests of tools/check_prose.py,
#                                   then the prose rules of the user documents,
#                                   then the tests of tools/check_api_page.py,
#                                   then the routes of docs/api.md against the
#                                   OpenAPI description
#   bash tools/ci.sh go-prepare     download the Go modules
#   bash tools/ci.sh go-licences    the tests of tools/notices.py, then the
#                                   licence check of the Go modules
#   bash tools/ci.sh go-vet         gofmt, then go vet for the host and for
#                                   windows/arm64
#   bash tools/ci.sh go-lint        golangci-lint for the host and for
#                                   windows/arm64; installs it in GOPATH/bin
#   bash tools/ci.sh go-test        the Go tests with the race detector
#   bash tools/ci.sh go-vulncheck   govulncheck of the Go code; installs it
#                                   in GOPATH/bin
#   bash tools/ci.sh api-schema     the OpenAPI description against the 3.1
#                                   schema, and each schema object against
#                                   JSON Schema 2020-12; installs jv in
#                                   GOPATH/bin. The check first proves that
#                                   jv refuses a broken document
#   bash tools/ci.sh linux-archive  the Linux archives of a release, for x86-64
#                                   and Arm64, in dist/out; starts the program
#                                   that is for the processor of a Linux host.
#                                   Build the workbench first. VERSION sets the
#                                   version (default: 0.0.0-dev+<commit>)
#   bash tools/ci.sh linux-start <amd64|arm64>
#                                   starts the program of an archive in dist/out
#                                   and checks the version that it prints, on
#                                   Linux with that processor (needs no Go).
#                                   VERSION is the version of the archive
#
# The check of the generated files is its own script: tools/check-generated.sh.
#
#   GOLANGCI_VERSION     the golangci-lint version (default below)
#   GOVULNCHECK_VERSION  the govulncheck version (default below)
#   JV_VERSION           the jv version (default below)
#
# The versions are pinned. A new release of a linter or a scanner can fail
# code that did not change. Change a version on purpose, in its own pull
# request.
set -euo pipefail

GOLANGCI_VERSION="${GOLANGCI_VERSION:-v2.12.2}"
GOVULNCHECK_VERSION="${GOVULNCHECK_VERSION:-v1.11.0}"
JV_VERSION="${JV_VERSION:-v0.7.0}"

cd "$(dirname "${BASH_SOURCE[0]}")/.."

# retry runs a command up to six times, with a longer wait after each failure.
# The module proxy sometimes drops a connection.
retry() {
    for attempt in 1 2 3 4 5; do
        if "$@"; then return 0; fi
        echo "attempt ${attempt} failed: $* -- trying again"
        sleep $((attempt * 15))
    done
    "$@"
}

step_web() {
    node --version
    npm --version
    cd web
    npm ci --no-audit --no-fund
    python3 ../tools/notices.py web --check
    npm run check
    npm test
    npm run build
    test -f ../internal/webui/dist/index.html
}

step_web_csp() {
    node --version
    # The decisions of the check run without a browser.
    node --test "tools/csp-check/*.test.mjs"
    # The self-test must fail when the policy does not hold. A passing check
    # proves nothing until the check has also failed once.
    node tools/csp-check/check.mjs --self-test
    node tools/csp-check/check.mjs
}

step_web_csp_daemon() {
    # The run refuses every system but Linux. Refuse here too, before the compile.
    if [ "$(uname -s)" != "Linux" ]; then
        echo "web-csp-daemon runs on Linux only. CI runs it on the Linux runner." >&2
        exit 1
    fi
    node --version
    # The binary embeds the built workbench, so the build of the web step comes first.
    if [ ! -f internal/webui/dist/index.html ]; then
        echo "The workbench is not built: run bash tools/ci.sh web first, then this step." >&2
        exit 1
    fi
    local out
    out="$(mktemp -d)"
    # The trap expands the folder now: a local variable is gone when the script exits.
    trap "rm -rf \"$out\"" EXIT
    CGO_ENABLED=0 go build -trimpath -o "$out/spork" ./cmd/spork
    node tools/csp-check/check.mjs --daemon-bin "$out/spork"
}

step_web_audit() {
    cd web
    # The development packages build and test the workbench. They do not end
    # up in spork.exe. npm audit reads the lock file and installs nothing.
    npm audit --omit=dev --audit-level=moderate
}

step_site() {
    node --version
    # The site build copies the font files from web/node_modules.
    (cd web && npm ci --no-audit --no-fund)
    (cd site && npm ci --no-audit --no-fund)
    node --test "site/test/*.test.mjs"
    node site/build.mjs
    node site/check.mjs
    node site/a11y.mjs
}

step_docs() {
    python3 --version
    python3 -m unittest discover -s tools -p 'test_check_links.py'
    # The check makes no network request: it reads the files of the checkout.
    git ls-files -z '*.md' '*.go' | xargs -0 python3 tools/check_links.py
    # The prose rules that a program can test. The limits are in tools/prose-rules.json.
    python3 -m unittest discover -s tools -p 'test_check_prose.py'
    python3 tools/check_prose.py
    # The routes of the API page against the OpenAPI description.
    python3 -m unittest discover -s tools -p 'test_check_api_page.py'
    python3 tools/check_api_page.py
}

step_go_prepare() {
    go version
    # The module proxy sometimes drops a connection.
    for attempt in 1 2 3 4 5; do
        if go mod download; then break; fi
        echo "go mod download failed (attempt ${attempt}); trying again"
        sleep $((attempt * 15))
    done
}

step_go_licences() {
    # The check reads the module cache that go-prepare filled. It makes no
    # network request.
    python3 -m unittest discover -s tools -p 'test_notices.py'
    python3 tools/notices.py go --check
}

step_go_vet() {
    test -z "$(gofmt -l cmd internal)" || { echo "gofmt needed:"; gofmt -l cmd internal; exit 1; }
    go vet ./...
    GOOS=windows GOARCH=arm64 go vet ./...
}

step_go_lint() {
    retry go install "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@${GOLANGCI_VERSION}"
    LINT="$(go env GOPATH)/bin/golangci-lint"
    "$LINT" run --timeout=20m
    GOOS=windows GOARCH=arm64 "$LINT" run --timeout=20m
}

step_go_test() {
    # The race detector needs cgo. Leave CGO_ENABLED alone here.
    go test -race -failfast -timeout=20m ./...
}

step_api_schema() {
    retry go install "github.com/santhosh-tekuri/jsonschema/cmd/jv@${JV_VERSION}"
    local jv data schema broken
    jv="$(go env GOPATH)/bin/jv"
    data=internal/api/openapigen/testdata
    # The official schema says nothing about the inside of a schema object.
    # This one adds the JSON Schema 2020-12 meta-schema, which jv holds, so
    # the check loads nothing from the network.
    schema="$data/openapi-3.1-with-schema-objects.json"
    # The validator must refuse a wrong document, or its yes says nothing.
    # jv exits 1 for a refusal and for a file it cannot open or read, so the
    # exit code alone proves nothing. A refusal prints the line below; the
    # other failures print other text.
    "$jv" "$schema" "$data/small.json"
    for broken in broken-parameter broken-schema broken-type; do
        local doc="$data/${broken}.json" out
        if [ ! -f "$doc" ]; then
            echo "the broken document $doc is missing" >&2
            exit 1
        fi
        out="$("$jv" "$schema" "$doc" 2>&1 || true)"
        if ! grep -q "jsonschema validation failed" <<<"$out"; then
            echo "jv did not refuse ${broken}.json as an invalid document:" >&2
            echo "$out" >&2
            exit 1
        fi
    done
    "$jv" "$schema" internal/api/openapi.json
}

step_go_vulncheck() {
    retry go install "golang.org/x/vuln/cmd/govulncheck@${GOVULNCHECK_VERSION}"
    local scanner rc
    scanner="$(go env GOPATH)/bin/govulncheck"
    # Exit code 3 means that the code calls a vulnerable symbol: the step
    # fails at once. Another failure means that the scan did not finish, most
    # often for a network fault: the step tries again.
    for attempt in 1 2 3; do
        rc=0
        "$scanner" ./... || rc=$?
        case "$rc" in
            0) return 0 ;;
            3)
                echo "The code calls a vulnerable symbol. The report above names the fixed version." >&2
                return 3
                ;;
        esac
        echo "govulncheck stopped with exit code ${rc} before the scan finished (attempt ${attempt} of 3)." >&2
        if [ "$attempt" -lt 3 ]; then sleep 30; fi
    done
    echo "govulncheck did not finish in 3 attempts." >&2
    return 1
}

# linux_machine prints the name that "uname -m" gives for a Go architecture.
linux_machine() {
    case "$1" in
        amd64) echo x86_64 ;;
        arm64) echo aarch64 ;;
        *)
            echo "The Linux archives are for amd64 and arm64, not for '$1'." >&2
            return 1
            ;;
    esac
}

# build_linux_archive runs in a subshell: its trap must not replace another one.
build_linux_archive() (
    arch="$1"
    archive="dist/out/spork-linux-${arch}.tar.gz"
    program="dist/stage/linux-${arch}/spork"
    module="$(go list -m)"
    commit="$(git rev-parse HEAD)"
    version="${VERSION:-0.0.0-dev+${commit:0:12}}"
    # The commit time, not the clock, so a second build of a commit gives the same bytes.
    epoch="$(git log -1 --format=%ct HEAD)"
    date="$(TZ=UTC0 git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ HEAD)"
    ldflags="-s -w -X ${module}/internal/version.Version=${version} -X ${module}/internal/version.Commit=${commit} -X ${module}/internal/version.Date=${date}"
    # The release job keeps its Windows files in the same folders. Remove only the Linux files.
    mkdir -p "dist/stage/linux-${arch}" dist/out
    rm -f "$program" "$archive"
    # GOAMD64=v1 runs on every x86-64 processor, and GOARM64=v8.0 on every Arm64
    # processor. The go command reads only the one of GOARCH.
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOAMD64=v1 GOARM64=v8.0 go build -trimpath -buildvcs=false \
        -ldflags "$ldflags" -o "$program" ./cmd/spork
    if [ "$(head -c4 "$program")" != $'\x7fELF' ]; then
        echo "$program is not a Linux program." >&2
        exit 1
    fi
    info="$(go version -m "$program")"
    for want in GOOS=linux "GOARCH=$arch" CGO_ENABLED=0; do
        grep -q "$want" <<<"$info" || { echo "The build information of $program has no $want." >&2; exit 1; }
    done
    # tools/notices.py reads the modules of the Windows build. A module that
    # only a Linux build has must be in NOTICE too.
    while read -r dep; do
        grep -qxF "$dep" NOTICE || { echo "NOTICE has no entry for $dep." >&2; exit 1; }
    done < <(awk '$1 == "dep" { print $2 " " $3 }' <<<"$info")
    python3 tools/release_files.py tar --epoch "$epoch" --program "$program" "$archive" \
        LICENSE NOTICE README.md
    work="$(mktemp -d)"
    trap 'rm -rf "$work"' EXIT
    tar -xzf "$archive" -C "$work"
    cmp "$program" "$work/spork"
    sha256sum "$archive"
)

step_linux_archive() {
    local arch
    if [ ! -f internal/webui/dist/index.html ]; then
        echo "The workbench is not built: build it in web first, then run this step." >&2
        exit 1
    fi
    for arch in amd64 arm64; do
        build_linux_archive "$arch"
        if [ "$(uname -s)-$(uname -m)" = "Linux-$(linux_machine "$arch")" ]; then
            step_linux_start "$arch"
        fi
    done
}

# step_linux_start starts the program of an archive in dist/out. It needs no
# Go, so a job that only downloads the archive can run it. It runs in a
# subshell for its trap.
step_linux_start() (
    arch="$1"
    machine="$(linux_machine "$arch")"
    if [ "$(uname -s)-$(uname -m)" != "Linux-$machine" ]; then
        echo "The program for linux/$arch starts on Linux $machine only." >&2
        exit 1
    fi
    commit="$(git rev-parse HEAD)"
    version="${VERSION:-0.0.0-dev+${commit:0:12}}"
    work="$(mktemp -d)"
    trap 'rm -rf "$work"' EXIT
    tar -xzf "dist/out/spork-linux-${arch}.tar.gz" -C "$work"
    # A program that names a loader needs the C library of the system. The
    # output is kept in a variable: grep -q can stop reading early, and
    # pipefail would then fail the pipe.
    phdr="$(readelf -lW "$work/spork")"
    if grep -q INTERP <<<"$phdr"; then
        echo "spork is not a static program." >&2
        exit 1
    fi
    got="$(SPORK_HOME="$work/home" "$work/spork" version)"
    echo "$got"
    [ "$got" = "spork ${version} (${commit:0:7}, linux/${arch})" ] || { echo "spork prints another version." >&2; exit 1; }
)

case "${1:-}" in
    web) step_web ;;
    web-csp) step_web_csp ;;
    web-csp-daemon) step_web_csp_daemon ;;
    web-audit) step_web_audit ;;
    site) step_site ;;
    docs) step_docs ;;
    go-prepare) step_go_prepare ;;
    go-licences) step_go_licences ;;
    go-vet) step_go_vet ;;
    go-lint) step_go_lint ;;
    go-test) step_go_test ;;
    go-vulncheck) step_go_vulncheck ;;
    api-schema) step_api_schema ;;
    linux-archive) step_linux_archive ;;
    linux-start) step_linux_start "${2:-}" ;;
    *)
        echo "usage: bash tools/ci.sh {web|web-csp|web-csp-daemon|web-audit|site|docs|go-prepare|go-licences|go-vet|go-lint|go-test|go-vulncheck|api-schema|linux-archive|linux-start <arch>}" >&2
        exit 2
        ;;
esac
