param(
  [string]$Go = "go",
  [string]$Version = "1.0.0",
  [string]$BaseURL = "https://raw.githubusercontent.com/zarakane1337-arch/WIN7Harness-Official-Plugins/main/registry/plugins",
  [switch]$GenKeys
)

$ErrorActionPreference = "Stop"

$root = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$registry = Join-Path $root "registry"
$plugins = Join-Path $registry "plugins"
$trust = Join-Path $registry "trust"
$keysDir = Join-Path $root "keys"
$buildDir = Join-Path $env:TEMP ("w7h-registry-" + [guid]::NewGuid().ToString("N"))

New-Item -ItemType Directory -Force -Path $registry, $plugins, $trust, $keysDir, $buildDir | Out-Null

function Write-TextNoBom([string]$path, [string]$text) {
  [System.IO.File]::WriteAllText($path, $text, (New-Object System.Text.UTF8Encoding -ArgumentList $false))
}

function Write-CrlfNoBom([string]$path, [string]$text) {
  Write-TextNoBom $path ($text -replace "`r?`n", "`r`n")
}

# registry/*.json 由 Ed25519 按原始字节签名；仓库 .gitattributes 要求 LF，
# 因此生成时必须统一成 LF，不能在 Windows 上留下 CRLF。
function Write-JsonNoBom([string]$path, $obj, [int]$depth = 8) {
  $text = ($obj | ConvertTo-Json -Depth $depth) -replace "`r`n", "`n"
  if (-not $text.EndsWith("`n")) { $text += "`n" }
  Write-TextNoBom $path $text
}

function Ensure-KeyPair([string]$prefix, [string]$label) {
  $key = $prefix + ".key"
  $pub = $prefix + ".pub"
  if ((Test-Path $key) -and (Test-Path $pub)) {
    return
  }
  if (-not $GenKeys) {
    throw "缺少 $label 密钥对：$key / $pub。请从安全备份恢复；如确认要生成新密钥，显式加 -GenKeys（旧客户端将无法验证新索引）。"
  }
  & $Go run ./cmd/pluginsign -gen -prefix $prefix
  if ($LASTEXITCODE -ne 0) { throw "$label 密钥生成失败" }
}

Push-Location $root
try {
  # ---------- 1. 密钥 ----------
  $indexPrefix = Join-Path $keysDir "registry-index"
  $authorPrefix = Join-Path $keysDir "registry-example-author"
  $officialAuthorPrefix = Join-Path $keysDir "registry-official-author"
  Ensure-KeyPair $indexPrefix "官方索引"
  Ensure-KeyPair $authorPrefix "示例作者"
  Ensure-KeyPair $officialAuthorPrefix "官方作者"

  $indexKey = $indexPrefix + ".key"
  $indexPubFile = $indexPrefix + ".pub"
  $authorKey = $authorPrefix + ".key"
  $authorPubFile = $authorPrefix + ".pub"
  $officialAuthorPubFile = $officialAuthorPrefix + ".pub"
  $indexPub = (Get-Content $indexPubFile -Raw).Trim()
  $authorPub = (Get-Content $authorPubFile -Raw).Trim()
  $officialAuthorPub = (Get-Content $officialAuthorPubFile -Raw).Trim()

  $trustIndexPub = Join-Path $trust "index.pub"
  if ((Test-Path $trustIndexPub) -and ((Get-Content $trustIndexPub -Raw).Trim() -ne $indexPub)) {
    throw "registry/trust/index.pub 与 keys/registry-index.pub 不一致。官方索引公钥是客户端的信任根；请恢复旧私钥，或显式轮换并同步 pkg/plugin/index.go 的 OfficialIndexPubkey。"
  }

  # ---------- 2. 构建双架构示例插件 ----------
  $amdExe = Join-Path $buildDir "example-echo-amd64.exe"
  $x86Exe = Join-Path $buildDir "example-echo-386.exe"
  $oldGOOS, $oldGOARCH, $oldCGO = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
  try {
    $env:GOOS = "windows"
    $env:CGO_ENABLED = "0"
    foreach ($pair in @(@("amd64", $amdExe), @("386", $x86Exe))) {
      $env:GOARCH = $pair[0]
      & $Go build -trimpath -ldflags "-s -w" -o $pair[1] ./docs/examples/plugin-src
      if ($LASTEXITCODE -ne 0) { throw "go build 失败（$($pair[0])）" }
    }
  } finally {
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $oldGOOS, $oldGOARCH, $oldCGO
  }

  $runCmd = @'
@echo off
setlocal
if /I "%PROCESSOR_ARCHITECTURE%"=="AMD64" (
  "%~dp0example-echo-amd64.exe"
) else (
  "%~dp0example-echo-386.exe"
)
endlocal
'@
  $runPath = Join-Path $buildDir "run.cmd"
  Write-CrlfNoBom $runPath $runCmd

  # ---------- 3. 清单与作者签名 ----------
  $manifest = [ordered]@{
    schema_version  = 1
    id              = "example-echo"
    name            = "Example Echo"
    version         = $Version
    description     = "Minimal read-only MCP echo example"
    author          = "WIN7Harness examples"
    homepage        = "https://github.com/zarakane1337-arch/WIN7Harness-Official-Plugins"
    license         = "MIT"
    api_version     = 1
    min_app_version = "1.0.0"
    permissions     = @("process.exec")
    dependencies    = @()
    runtime         = @()
    mcp             = [ordered]@{ command = "cmd.exe"; args = @("/c", "run.cmd"); env = @(); cwd = "." }
    tags            = @("example", "mcp")
  }
  $manifestPath = Join-Path $buildDir "harness-plugin.json"
  Write-JsonNoBom $manifestPath $manifest 8

  $pluginSigPath = Join-Path $buildDir "plugin.sig.json"
  & $Go run ./cmd/pluginsign -kind plugin -key $authorKey -in $manifestPath -out $pluginSigPath
  if ($LASTEXITCODE -ne 0) { throw "清单签名失败" }

  # ---------- 4. 打包 ----------
  $zip = Join-Path $plugins ("example-echo-" + $Version + ".zip")
  if (Test-Path $zip) { Remove-Item $zip -Force }
  Compress-Archive -Path @($manifestPath, $pluginSigPath, $runPath, $amdExe, $x86Exe) -DestinationPath $zip -Force
  $hash = (Get-FileHash $zip -Algorithm SHA256).Hash.ToLower()
  $size = (Get-Item $zip).Length

  # ---------- 5. 官方索引与签名 ----------
  $download = $BaseURL.TrimEnd("/") + "/example-echo-" + $Version + ".zip"
  $now = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
  $index = [ordered]@{
    schema_version = 1
    generated_at   = $now
    plugins        = @([ordered]@{
      id       = "example-echo"
      name     = "Example Echo"
      summary  = "Minimal read-only MCP echo example"
      author   = "WIN7Harness examples"
      homepage = "https://github.com/zarakane1337-arch/WIN7Harness-Official-Plugins"
      tags     = @("example", "mcp")
      versions = @([ordered]@{
        version       = $Version
        min_app_version = "1.0.0"
        download      = $download
        sha256        = $hash
        size          = $size
        permissions   = @("process.exec")
        dependencies  = @()
        author_pubkey = $authorPub
        published_at  = $now
        yanked        = $false
      })
    })
  }
  $indexPath = Join-Path $registry "index.json"
  Write-JsonNoBom $indexPath $index 8

  & $Go run ./cmd/pluginsign -kind index -key $indexKey -key-id official -in $indexPath -out (Join-Path $registry "index.sig.json")
  if ($LASTEXITCODE -ne 0) { throw "索引签名失败" }

  # ---------- 6. 公开信任根 ----------
  Write-TextNoBom (Join-Path $trust "index.pub") ($indexPub + "`n")
  Write-TextNoBom (Join-Path $trust "index.keys") ("official=" + $indexPub + "`n")
  Write-TextNoBom (Join-Path $trust "example-author.pub") ($authorPub + "`n")
  Write-TextNoBom (Join-Path $trust "official-author.pub") ($officialAuthorPub + "`n")

  # ---------- 7. 自检 ----------
  & $Go run ./cmd/plugincheck -index $indexPath -packages $plugins -keys (Join-Path $trust "index.keys") -offline
  if ($LASTEXITCODE -ne 0) { throw "官方索引自检失败" }

  Write-Host ""
  Write-Host "官方索引已生成：" -ForegroundColor Green
  Write-Host "  index:      $indexPath"
  Write-Host "  signature:  $(Join-Path $registry 'index.sig.json')"
  Write-Host "  plugin:     $zip"
  Write-Host "  official:   $indexPub"
  Write-Host ""
  Write-Host "私钥在 $keysDir；不要提交、不要贴到聊天/日志。请备份到安全位置。" -ForegroundColor Yellow
} finally {
  Pop-Location
  Remove-Item $buildDir -Recurse -Force -ErrorAction SilentlyContinue
}
