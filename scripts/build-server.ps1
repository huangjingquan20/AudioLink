# Generates Debian 12 amd64 binaries with no runtime dependencies.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$out = Join-Path $root 'dist/server'
$binary = Join-Path $out 'audiolink-server'
$archive = Join-Path $out 'audiolink-server-linux-amd64.tar.gz'
New-Item -ItemType Directory -Force -Path $out | Out-Null
$oldOS, $oldArch, $oldCGO = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
Push-Location (Join-Path $root 'server')
try {
    $env:GOOS = $null
    $env:GOARCH = $null
    $env:CGO_ENABLED = '0'
    go test -mod=readonly ./...
    if ($LASTEXITCODE) { throw 'Server tests failed' }
    go vet -mod=readonly ./...
    if ($LASTEXITCODE) { throw 'Server vet failed' }
    $env:GOOS = 'linux'
    $env:GOARCH = 'amd64'
    go build -mod=readonly -trimpath -buildvcs=false -ldflags '-s -w' -o $binary .
    if ($LASTEXITCODE) { throw 'Server build failed' }
    tar -czf $archive -C $out audiolink-server -C $root deploy/install.sh deploy/uninstall.sh deploy/preflight.sh deploy/systemd/audiolink.service docs/deployment.md server/NOTICE.txt
    if ($LASTEXITCODE) { throw 'Server package failed' }
    Get-FileHash -Algorithm SHA256 -Path $binary, $archive | Format-List
} finally {
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $oldOS, $oldArch, $oldCGO
    Pop-Location
}
