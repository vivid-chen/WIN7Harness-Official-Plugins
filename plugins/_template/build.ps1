# 构建插件并打包成可本地安装的 ZIP
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    $manifest = Get-Content harness-plugin.json -Raw | ConvertFrom-Json
    $exe = ($manifest.mcp.command -replace '^\.\\', '')
    $env:CGO_ENABLED = '0'
    go build -trimpath -ldflags "-s -w" -o $exe .
    if ($LASTEXITCODE -ne 0) { throw '构建失败' }
    $zip = "$($manifest.id)-$($manifest.version).zip"
    Remove-Item $zip -ErrorAction SilentlyContinue
    Compress-Archive -Path harness-plugin.json, $exe -DestinationPath $zip -Force
    Write-Host "已生成 $exe 与 $zip"
} finally {
    Pop-Location
}
