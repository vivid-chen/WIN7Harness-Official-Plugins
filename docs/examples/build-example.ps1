param(
  [ValidateSet("amd64", "386")]
  [string]$Arch = "amd64",
  [string]$Version = "1.0.0",
  [string]$Go = "go"
)

$ErrorActionPreference = "Stop"
$example = $PSScriptRoot
$root = (Resolve-Path (Join-Path $example "..\..")).Path
$build = Join-Path $example "build"
New-Item -ItemType Directory -Force -Path $build | Out-Null

function Write-TextNoBom([string]$path, [string]$text) {
  [System.IO.File]::WriteAllText($path, $text, (New-Object System.Text.UTF8Encoding -ArgumentList $false))
}

Push-Location $root
try {
  $env:GOOS = "windows"
  $env:GOARCH = $Arch
  $env:CGO_ENABLED = "0"

  $exe = Join-Path $build "example-echo.exe"
  & $Go build -trimpath -ldflags "-s -w" -o $exe ./docs/examples/plugin-src
  if ($LASTEXITCODE -ne 0) { throw "go build 失败" }

  $authorKey = Join-Path $build "author.key"
  $authorPubFile = Join-Path $build "author.pub"
  if (-not (Test-Path $authorKey)) {
    & $Go run ./cmd/pluginsign -gen -prefix (Join-Path $build "author")
    if ($LASTEXITCODE -ne 0) { throw "作者密钥生成失败" }
  }
  $authorPub = (Get-Content $authorPubFile -Raw).Trim()

  $manifest = @{
    schema_version = 1; id = "example-echo"; name = "Example Echo"; version = $Version
    description = "Minimal read-only MCP echo example"; author = "WIN7Harness examples"
    homepage = "https://github.com/MC5lan/WIN7Harness"; license = "MIT"
    api_version = 1; min_app_version = "1.0.0"; permissions = @("process.exec")
    dependencies = @(); runtime = @()
    mcp = @{ command = ".\\example-echo.exe"; args = @(); env = @(); cwd = "." }
    tags = @("example", "mcp")
  }
  $manifestPath = Join-Path $build "harness-plugin.json"
  Write-TextNoBom $manifestPath ($manifest | ConvertTo-Json -Depth 6)
  & $Go run ./cmd/pluginsign -kind plugin -key $authorKey -in $manifestPath -out (Join-Path $build "plugin.sig.json")
  if ($LASTEXITCODE -ne 0) { throw "清单签名失败" }

  $zip = Join-Path $build ("example-echo-" + $Version + ".zip")
  if (Test-Path $zip) { Remove-Item $zip -Force }
  Compress-Archive -Path $manifestPath, (Join-Path $build "plugin.sig.json"), $exe -DestinationPath $zip -Force
  $hash = (Get-FileHash $zip -Algorithm SHA256).Hash.ToLower()
  $size = (Get-Item $zip).Length

  $indexKey = Join-Path $build "index.key"
  $indexPubFile = Join-Path $build "index.pub"
  if (-not (Test-Path $indexKey)) {
    & $Go run ./cmd/pluginsign -gen -prefix (Join-Path $build "index")
    if ($LASTEXITCODE -ne 0) { throw "索引密钥生成失败" }
  }
  $indexPub = (Get-Content $indexPubFile -Raw).Trim()

  $index = @{
    schema_version = 1; generated_at = "2026-12-10T00:00:00Z"
    plugins = @(@{
      id = "example-echo"; name = "Example Echo"; summary = "Minimal read-only MCP echo example"
      author = "WIN7Harness examples"; homepage = "https://github.com/MC5lan/WIN7Harness"
      tags = @("example", "mcp")
      versions = @(@{
        version = $Version; min_app_version = "1.0.0"
        download = ("https://example.com/plugins/example-echo-" + $Version + ".zip")
        sha256 = $hash; size = $size; permissions = @("process.exec"); dependencies = @()
        author_pubkey = $authorPub; published_at = "2026-12-10T00:00:00Z"
      })
    })
  }
  $indexPath = Join-Path $build "index.json"
  Write-TextNoBom $indexPath ($index | ConvertTo-Json -Depth 8)
  & $Go run ./cmd/pluginsign -kind index -key $indexKey -key-id local-index -in $indexPath -out (Join-Path $build "index.sig.json")
  if ($LASTEXITCODE -ne 0) { throw "索引签名失败" }
  Write-TextNoBom (Join-Path $build "index.keys") ("local-index=" + $indexPub + "`n")

  Write-Host "Built: $zip"
  Write-Host "Validate:"
  Write-Host "  go run ./cmd/plugincheck -index `"$indexPath`" -packages `"$build`" -keys `"$build\index.keys`" -offline"
  Write-Host "注意：build 目录里的 .key 是私钥，不要提交或分享。"
}
finally {
  Pop-Location
}
