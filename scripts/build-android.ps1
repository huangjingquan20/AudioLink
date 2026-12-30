[CmdletBinding()]
param(
    [switch]$Release,
    [string]$KeyStore,
    [string]$KeyAlias = "audiolink"
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$out = Join-Path $root 'dist/android'
$oldSdk = $env:ANDROID_HOME
if ($Release) {
    if (!$KeyStore) { throw 'Pass -KeyStore with a private signing keystore outside the project' }
    $KeyStore = (Resolve-Path -LiteralPath $KeyStore).Path
}
New-Item -ItemType Directory -Force -Path $out | Out-Null
Push-Location (Join-Path $root 'android')
try {
    if (!$env:ANDROID_HOME) { $env:ANDROID_HOME = $env:ANDROID_SDK_ROOT }
    if (!$env:ANDROID_HOME) { $env:ANDROID_HOME = Join-Path $env:LOCALAPPDATA 'Android/Sdk' }
    $tools = Join-Path $env:ANDROID_HOME 'build-tools/35.0.0'
    $signer = Join-Path $tools 'apksigner.bat'
    if (!(Test-Path $signer)) { throw 'Android SDK Build Tools 35.0.0 required' }
    $task = if ($Release) { ':app:assembleRelease' } else { ':app:assembleDebug' }
    & .\gradlew.bat :app:testDebugUnitTest $task
    if ($LASTEXITCODE) { throw 'Android build or tests failed' }
    $apk = Join-Path $out 'AudioLink.apk'
    if ($Release) {
        $apk = Join-Path $out 'AudioLink-release.apk'
        & $signer sign --ks $KeyStore --ks-key-alias $KeyAlias --out $apk 'app/build/outputs/apk/release/app-release-unsigned.apk'
        if ($LASTEXITCODE) { throw 'Signing failed' }
    } else {
        Copy-Item 'app/build/outputs/apk/debug/app-debug.apk' $apk -Force
    }
    & $signer verify --verbose $apk
    if ($LASTEXITCODE) { throw 'Signature verification failed' }
    $permissions = & (Join-Path $tools 'aapt.exe') dump permissions $apk
    if ($LASTEXITCODE -or ($permissions -match 'android.permission.RECORD_AUDIO')) {
        throw 'Permission check failed'
    }
    Get-FileHash -Algorithm SHA256 -Path $apk | Format-List
} finally {
    $env:ANDROID_HOME = $oldSdk
    Pop-Location
}
