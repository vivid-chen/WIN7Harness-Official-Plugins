# 构建 pdf-tools 插件，并打包成可本地安装的 ZIP
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    $env:CGO_ENABLED = '0'
    go build -trimpath -ldflags "-s -w" -o pdf-tools.exe .
    if ($LASTEXITCODE -ne 0) { throw '构建失败' }
    $ver = (Get-Content harness-plugin.json -Raw -Encoding UTF8 | ConvertFrom-Json).version
    $zip = "pdf-tools-$ver.zip"
    Remove-Item $zip -ErrorAction SilentlyContinue
    $files = @('harness-plugin.json', 'pdf-tools.exe')
    if (Test-Path plugin.sig.json) { $files += 'plugin.sig.json' }
    Compress-Archive -Path $files -DestinationPath $zip -Force
    Write-Host "已生成 pdf-tools.exe 与 $zip"
} finally {
    Pop-Location
}
