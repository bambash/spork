#!/usr/bin/env bash
# The hardware preflight for Linux: the checks that CI cannot do, because CI
# has no GPU. Run it on a Linux x86-64 machine with an NVIDIA RTX GPU, with or
# without WSL2. tools/preflight.ps1 does the same on an RTX Spark.
#
# It sets SPORK_TEST_HARDWARE=1, which turns on the tests that read the real
# machine, and runs only those tests. They only read: they run nvidia-smi with
# the queries of Spork, and they read files of Linux. The script starts no
# engine, loads no model, sends no request, changes no system setting,
# installs nothing and needs no root. Go can fetch the modules and the
# toolchain that go.mod names into its own cache.
#
# The output holds no host name, no user name and no personal path, so you can
# paste the output of a run that passes into a pull request.
#
#   bash tools/preflight.sh
#
#   GOFLAGS   the flags of the go command (default: -p=2)
set -euo pipefail

fail() {
    echo "preflight: $*" >&2
    exit 1
}

[ "$(uname -s)" = "Linux" ] || fail "this script runs on Linux only. On an RTX Spark, run tools/preflight.ps1."
[ "$(uname -m)" = "x86_64" ] || fail "this script needs an x86-64 processor."
command -v go >/dev/null 2>&1 || fail "Go is not on the PATH. Install the Go version that go.mod names."

cd "$(dirname "${BASH_SOURCE[0]}")/.."

# A test that this list names must pass. go test also ends well when a test
# skips itself and when no test has the name.
packages=(./internal/winsys ./internal/machine ./internal/telemetry ./internal/doctor)
tests=(TestHardwareLinuxMemory TestHardwareLinuxProfile TestHardwareLinuxVitals TestHardwareLinuxDoctor)

# Another user must not be able to change the temporary folders of the tests.
umask 022
# The folder is under /tmp, whatever TMPDIR says: a failed test can print the
# path of its temporary folder, and TMPDIR can hold a name.
work="$(TMPDIR=/tmp mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -m 700 "$work/home"

export SPORK_HOME="$work/home"
export TMPDIR="$work"
export GOFLAGS="${GOFLAGS:--p=2}"
# The release program has cgo off, and a test without cgo needs no C compiler.
export CGO_ENABLED=0 GOOS=linux GOARCH=amd64

echo "preflight: $(go version)"
echo "preflight: read this machine. The first build can take minutes."
status=0
# -trimpath keeps the folder of the checkout out of a stack trace.
SPORK_TEST_HARDWARE=1 go test -trimpath -count=1 -timeout=5m -v -run '^TestHardwareLinux' \
    "${packages[@]}" 2>&1 | tee "$work/output.txt" || status=$?

echo
missing=0
for name in "${tests[@]}"; do
    if grep -q -- "^--- PASS: ${name} " "$work/output.txt"; then
        echo "preflight: ${name} passed"
    else
        echo "preflight: ${name} did not pass"
        missing=$((missing + 1))
    fi
done

if [ "$status" -ne 0 ] || [ "$missing" -ne 0 ]; then
    echo "preflight: FAILED. The lines above say why."
    exit 1
fi
echo "preflight: passed"
