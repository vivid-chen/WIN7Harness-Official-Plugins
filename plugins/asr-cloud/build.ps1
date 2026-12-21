# Build the asr-cloud plugin and package it as a locally installable ZIP.
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    $manifest = Get-Content harness-plugin.json -Raw -Encoding UTF8 | ConvertFrom-Json
    $exe = ($manifest.mcp.command -replace '^\.\\', '')
    $env:CGO_ENABLED = '0'
    go build -trimpath -ldflags "-s -w" -o $exe .
    if ($LASTEXITCODE -ne 0) { throw 'build failed' }
    $zip = "$($manifest.id)-$($manifest.version).zip"
    Remove-Item $zip -ErrorAction SilentlyContinue
    $files = @('harness-plugin.json', $exe)
    if (Test-Path plugin.sig.json) { $files += 'plugin.sig.json' }
    Compress-Archive -Path $files -DestinationPath $zip -Force
    Write-Host "built $exe and $zip"
} finally {
    Pop-Location
}
