# 鏋勫缓 text-encode 鎻掍欢锛屽苟鎵撳寘鎴愬彲鏈湴瀹夎鐨?ZIP
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    $manifest = Get-Content harness-plugin.json -Raw -Encoding UTF8 | ConvertFrom-Json
    $exe = ($manifest.mcp.command -replace '^\.\\', '')
    $env:CGO_ENABLED = '0'
    go build -trimpath -ldflags "-s -w" -o $exe .
    if ($LASTEXITCODE -ne 0) { throw '鏋勫缓澶辫触' }
    $zip = "$($manifest.id)-$($manifest.version).zip"
    Remove-Item $zip -ErrorAction SilentlyContinue
    $files = @('harness-plugin.json', $exe)
    if (Test-Path plugin.sig.json) { $files += 'plugin.sig.json' }
    Compress-Archive -Path $files -DestinationPath $zip -Force
    Write-Host "宸茬敓鎴?$exe 涓?$zip"
} finally {
    Pop-Location
}
