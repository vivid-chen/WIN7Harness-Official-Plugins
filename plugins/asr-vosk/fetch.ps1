# Fetch the Vosk runtime DLLs and the small Chinese model into vendor/.
# vendor/ is gitignored; build.ps1 packages it into the plugin ZIP.
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    $vendor = Join-Path $PSScriptRoot 'vendor'
    New-Item -ItemType Directory -Force $vendor | Out-Null

    $targets = @(
        @{ Arch = 'x64'; Url = 'https://github.com/alphacep/vosk-api/releases/download/v0.3.45/vosk-win64-0.3.45.zip'; Zip = 'vosk-win64-0.3.45.zip' },
        @{ Arch = 'x86'; Url = 'https://github.com/alphacep/vosk-api/releases/download/v0.3.42/vosk-win32-0.3.42.zip'; Zip = 'vosk-win32-0.3.42.zip' }
    )
    foreach ($t in $targets) {
        $zip = Join-Path $vendor $t.Zip
        if (-not (Test-Path $zip)) {
            Write-Host "downloading $($t.Zip)"
            Invoke-WebRequest -Uri ('https://ghfast.top/' + $t.Url) -OutFile $zip -UseBasicParsing
        }
        $out = Join-Path $vendor $t.Arch
        if (-not (Test-Path (Join-Path $out 'vosk-*\libvosk.dll'))) {
            Expand-Archive -Path $zip -DestinationPath $out -Force
        }
    }

    $modelZip = Join-Path $vendor 'vosk-model-small-cn-0.22.zip'
    if (-not (Test-Path $modelZip)) {
        Write-Host 'downloading vosk-model-small-cn-0.22.zip'
        Invoke-WebRequest -Uri 'https://alphacephei.com/vosk/models/vosk-model-small-cn-0.22.zip' -OutFile $modelZip -UseBasicParsing
    }
    if (-not (Test-Path (Join-Path $vendor 'model'))) {
        Expand-Archive -Path $modelZip -DestinationPath $vendor -Force
        Rename-Item (Join-Path $vendor 'vosk-model-small-cn-0.22') 'model'
    }
    Write-Host 'vendor ready'
} finally {
    Pop-Location
}
