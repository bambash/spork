# The hardware preflight: the checks that CI cannot do, because CI has no
# Windows on Arm agent. Run it on an RTX Spark before a pull request that
# changes Windows-only code is merged.
#
# It runs vet and the tests on this machine, with a temporary Spork home and
# with SPORK_TEST_HARDWARE=1, which turns on the tests that read real machine
# facts. Those tests only read. No test starts an engine, loads a model, or
# changes a system setting.
#
#   tools\preflight.ps1                 every package
#   tools\preflight.ps1 ./internal/winsys/...   chosen packages
param(
    [Parameter(ValueFromRemainingArguments = $true)]
    [string[]]$Packages
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root
if (-not $Packages -or $Packages.Count -eq 0) { $Packages = @('./...') }

$sporkHome = Join-Path ([System.IO.Path]::GetTempPath()) ("spork-preflight-" + [System.Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force $sporkHome | Out-Null

$env:GOFLAGS = '-p=2'
$env:SPORK_HOME = $sporkHome
$env:SPORK_TEST_HARDWARE = '1'
$failed = $false
try {
    Write-Output "preflight: go vet $($Packages -join ' ')"
    go vet @Packages
    if ($LASTEXITCODE -ne 0) { $failed = $true }

    Write-Output "preflight: go test $($Packages -join ' ')"
    go test -count=1 -timeout=15m @Packages
    if ($LASTEXITCODE -ne 0) { $failed = $true }
}
finally {
    Remove-Item Env:\SPORK_HOME -ErrorAction SilentlyContinue
    Remove-Item Env:\SPORK_TEST_HARDWARE -ErrorAction SilentlyContinue
    Remove-Item -Recurse -Force $sporkHome -ErrorAction SilentlyContinue
}

if ($failed) {
    Write-Output 'preflight: FAILED'
    exit 1
}
Write-Output 'preflight: passed'
