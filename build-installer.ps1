# Build the full Tiamat Harness release pipeline:
# 1. React frontend bundle (web/dist)
# 2. tiamat_console.exe & tiamat.exe (with embedded TiamatHarness.ico)
# 3. Self-contained Windows GUI Installer: TiamatHarness-Setup.exe

$ErrorActionPreference = "Stop"

Write-Host "==> 1/4 Building React frontend..." -ForegroundColor Cyan
Push-Location web
npm run build
Pop-Location

Write-Host "==> 2/4 Building tiamat_console.exe and tiamat.exe..." -ForegroundColor Cyan
go build -buildvcs=false -o tiamat_console.exe ./cmd/tiamat
go build -buildvcs=false -ldflags="-H=windowsgui" -o tiamat.exe ./cmd/tiamat-desktop

Write-Host "==> 3/4 Packaging installer payload..." -ForegroundColor Cyan
Copy-Item -Force assets\logo.png cmd\tiamat-installer\logo.png
Copy-Item -Force cmd\tiamat-desktop\rsrc_windows_amd64.syso cmd\tiamat-installer\rsrc_windows_amd64.syso
if (Test-Path cmd\tiamat-installer\payload.zip) { Remove-Item -Force cmd\tiamat-installer\payload.zip }
Compress-Archive -Path tiamat.exe, tiamat_console.exe, assets\TiamatHarness.ico -DestinationPath cmd\tiamat-installer\payload.zip -CompressionLevel Optimal

Write-Host "==> 4/4 Compiling TiamatHarness-Setup.exe..." -ForegroundColor Cyan
go build -buildvcs=false -ldflags="-H=windowsgui" -o TiamatHarness-Setup.exe ./cmd/tiamat-installer

$sizeMB = [math]::Round((Get-Item TiamatHarness-Setup.exe).Length / 1MB, 2)
Write-Host "`nDone! Created TiamatHarness-Setup.exe ($sizeMB MB)" -ForegroundColor Green
