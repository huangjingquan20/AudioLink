#Requires -Version 5.1
[CmdletBinding()]
param([switch]$LocalSmoke)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
$out = Join-Path $root 'dist\windows'
$null = New-Item $out -ItemType Directory -Force
$dll = Join-Path $out 'libopus.dll'
$dllHash = '1B7EB801A17E37BFC4023369E0BE10A5FCEC51358302DAB5754B0487807E96C2'
if (!(Test-Path -LiteralPath $dll) -or (Get-FileHash -LiteralPath $dll).Hash -ne $dllHash) {
    $tmp = [IO.Path]::GetTempFileName()
    try {
        $uri = 'https://api.nuget.org/v3-flatcontainer/libopus/1.6.1.4/libopus.1.6.1.4.nupkg'
        Invoke-WebRequest -UseBasicParsing -Uri $uri -OutFile $tmp
        if ((Get-FileHash -LiteralPath $tmp).Hash -ne '6D01DF89CCF5903BDDDFADFA2F780F20324C67442313D496A86F00C6EA2A05A8') {
            throw 'Unexpected NuGet package digest'
        }
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $zip = [IO.Compression.ZipFile]::OpenRead($tmp)
        try {
            $entry = $zip.GetEntry('shared/win-x64/native/libopus.dll')
            [IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $dll, $true)
        } finally { $zip.Dispose() }
    } finally { Remove-Item -LiteralPath $tmp -Force }
}
if ((Get-FileHash -LiteralPath $dll).Hash -ne $dllHash) { throw 'Invalid libopus.dll' }
$oldUI = $env:AUDIOLINK_TEST_UI
$oldCapture = $env:AUDIOLINK_TEST_CAPTURE
Push-Location (Join-Path $root 'windows')
try {
    if ((go env GOOS) -ne 'windows' -or (go env GOARCH) -ne 'amd64') { throw 'Requires Windows amd64 Go' }
    if ($LocalSmoke) {
        $env:AUDIOLINK_TEST_UI = '1'
        $env:AUDIOLINK_TEST_CAPTURE = '1'
    }
    go mod verify
    if ($LASTEXITCODE) { throw 'Go module verification failed' }
    go vet ./...
    if ($LASTEXITCODE) { throw 'Go vet failed' }
    go test -v -count=1 ./...
    if ($LASTEXITCODE) { throw 'Windows tests failed' }
    $exe = Join-Path $out 'AudioLink.exe'
    go build -trimpath -buildvcs=false -ldflags '-s -w -H=windowsgui' -o $exe .
    if ($LASTEXITCODE) { throw 'Windows build failed' }
    $files = @($exe, $dll)
    foreach ($notice in @('NOTICE.txt','OPUS-LICENSE.txt','OPUS-PACKAGE-LICENSE.txt')) {
        Copy-Item -LiteralPath $notice -Destination $out
        $files += Join-Path $out $notice
    }
    $archive = Join-Path $out 'AudioLink-windows-x64.zip'
    Compress-Archive -LiteralPath $files -DestinationPath $archive -Force
    Get-FileHash -LiteralPath $archive
} finally {
    Pop-Location
    $env:AUDIOLINK_TEST_UI = $oldUI
    $env:AUDIOLINK_TEST_CAPTURE = $oldCapture
}
