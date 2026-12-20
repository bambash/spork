# Builds Spork on a Windows development machine: the workbench first, then the
# Go programs into bin\. The web build and the Go build run one after the
# other, and the Go build is limited to two packages at a time, because the
# machine may have a model loaded and little free RAM.
#
#   tools\build.ps1             workbench and Go programs
#   tools\build.ps1 -SkipWeb    Go programs only (uses the workbench already built)
param(
    [switch]$SkipWeb
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

if (-not $SkipWeb) {
    Push-Location (Join-Path $root 'web')
    try {
        if (-not (Test-Path 'node_modules')) {
            npm ci --no-audit --no-fund
            if ($LASTEXITCODE -ne 0) { throw 'npm ci failed' }
        }
        npm run build
        if ($LASTEXITCODE -ne 0) { throw 'the workbench build failed' }
    }
    finally {
        Pop-Location
    }
}

$commit = (git rev-parse HEAD 2>$null)
if (-not $commit) { $commit = '' }
$date = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')
$ldflags = "-X github.com/bambash/spork/internal/version.Commit=$commit -X github.com/bambash/spork/internal/version.Date=$date"

$env:GOFLAGS = '-p=2'
$env:CGO_ENABLED = '0'
New-Item -ItemType Directory -Force (Join-Path $root 'bin') | Out-Null

Get-ChildItem -Directory (Join-Path $root 'cmd') | ForEach-Object {
    $name = $_.Name
    go build -trimpath -ldflags $ldflags -o "bin\$name.exe" "./cmd/$name"
    if ($LASTEXITCODE -ne 0) { throw "go build of $name failed" }
    Write-Output "built bin\$name.exe"
}
