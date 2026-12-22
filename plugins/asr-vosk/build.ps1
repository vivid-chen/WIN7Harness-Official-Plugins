# Build the asr-vosk plugin (386 only) and package it with the DLL and model.
# Run fetch.ps1 first to populate vendor/.
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    $vendor = Join-Path $PSScriptRoot 'vendor'
    $dllDir = Join-Path $vendor 'x86\vosk-win32-0.3.42'
    $model = Join-Path $vendor 'model'
    if (-not (Test-Path (Join-Path $dllDir 'libvosk.dll'))) { throw 'missing vendor\x86\...\libvosk.dll; run fetch.ps1' }
    if (-not (Test-Path $model)) { throw 'missing vendor\model; run fetch.ps1' }

    $out = Join-Path $PSScriptRoot 'out'
    Remove-Item $out -Recurse -Force -ErrorAction SilentlyContinue
    New-Item -ItemType Directory -Force $out | Out-Null

    $env:CGO_ENABLED = '0'
    $env:GOOS = 'windows'
    $env:GOARCH = '386'
    go build -trimpath -ldflags '-s -w' -o (Join-Path $out 'asr-vosk.exe') .
    if ($LASTEXITCODE -ne 0) { throw 'build failed' }

    # libvosk.dll 依赖 MinGW 运行时，必须一起随包分发。
    Get-ChildItem $dllDir -Filter *.dll | Copy-Item -Destination $out -Force
    Copy-Item $model (Join-Path $out 'model') -Recurse -Force
    Copy-Item 'harness-plugin.json' $out -Force

    $zip = Join-Path $out 'asr-vosk-0.1.0.zip'
    $pack = @('harness-plugin.json', 'asr-vosk.exe')
    if (Test-Path 'plugin.sig.json') { Copy-Item 'plugin.sig.json' (Join-Path $out 'plugin.sig.json') -Force; $pack += 'plugin.sig.json' }
    $pack += @(Get-ChildItem $out -Filter *.dll | ForEach-Object { $_.Name }) + @('model')
    Compress-Archive -Path ($pack | ForEach-Object { Join-Path $out $_ }) -DestinationPath $zip -Force
    Write-Host "built $zip"
} finally {
    Pop-Location
}
