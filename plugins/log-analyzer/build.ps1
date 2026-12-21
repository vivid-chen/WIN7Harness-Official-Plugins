# 构建 log-analyzer 插件，并打包成可本地安装的 ZIP
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    $manifest = Get-Content harness-plugin.json -Raw -Encoding UTF8 | ConvertFrom-Json
    $exe = ($manifest.mcp.command -replace '^\.\\', '')
    $env:CGO_ENABLED = '0'
    go build -trimpath -ldflags "-s -w" -o $exe .
    if ($LASTEXITCODE -ne 0) { throw '构建失败' }
    $zip = "$($manifest.id)-$($manifest.version).zip"
    Remove-Item $zip -ErrorAction SilentlyContinue
    $files = @('harness-plugin.json', $exe)
    if (Test-Path plugin.sig.json) { $files += 'plugin.sig.json' }
    Compress-Archive -Path $files -DestinationPath $zip -Force
    Write-Host "已生成 $exe 与 $zip"
} finally {
    Pop-Location
}
