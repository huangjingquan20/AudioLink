$ErrorActionPreference = 'Stop'
Push-Location "$PSScriptRoot/../windows"
try {
    $modules = go list -m -f '{{if .Dir}}{{.Path}} {{.Version}} {{.Dir}}{{end}}' all
    if ($LASTEXITCODE) { throw 'go list failed' }
    $entries = foreach ($module in $modules) {
        if (!$module -or $module.StartsWith('audiolink/windows ')) { continue }
        $name, $version, $dir = $module -split ' ',3
        $license = Get-ChildItem -LiteralPath $dir -File -Filter 'LICENSE*' | Select-Object -First 1
        if (!$license) { throw "Missing license for $name" }
        "$name $version"
        (Get-Content -Raw -Encoding UTF8 -LiteralPath $license.FullName).Trim()
        ''
    }
    $entries += "Go runtime"
    $entries += (Get-Content -Raw -Encoding UTF8 -LiteralPath "$(go env GOROOT)/LICENSE").Trim()
    [IO.File]::WriteAllText("$PWD/NOTICE.txt", ($entries -join "`n").Replace("`r`n","`n") + "`n", [Text.UTF8Encoding]::new($false))
} finally { Pop-Location }
