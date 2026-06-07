# Workspace Browser Companion — Build Script
# Builds both the Go service and the Chrome extension.

param(
    [switch]$SkipService,
    [switch]$SkipExtension
)

$ErrorActionPreference = "Stop"
$root = $PSScriptRoot

# ── Go Service ──────────────────────────────────────────────────────────

if (-not $SkipService) {
    Write-Host "`n== Building Go Service ==" -ForegroundColor Cyan
    Push-Location "$root\service"
    try {
        go build -o workspace-service.exe ./cmd/workspace-service
        if ($LASTEXITCODE -ne 0) { throw "go build failed" }
        Write-Host "  -> service\workspace-service.exe" -ForegroundColor Green
    }
    finally { Pop-Location }
}

# ── Chrome Extension ────────────────────────────────────────────────────

if (-not $SkipExtension) {
    Write-Host "`n== Building Chrome Extension ==" -ForegroundColor Cyan
    Push-Location "$root\extension"
    try {
        # Ensure placeholder icons exist
        $iconDir = "public\icons"
        if (-not (Test-Path "$iconDir\icon16.png")) {
            $png = [Convert]::FromBase64String("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8/5+hHgAHggJ/PchI7wAAAABJRU5ErkJggg==")
            foreach ($s in @(16, 48, 128)) {
                [IO.File]::WriteAllBytes("$iconDir\icon$s.png", $png)
            }
            Write-Host "  -> generated placeholder icons" -ForegroundColor Yellow
        }

        npm run build
        if ($LASTEXITCODE -ne 0) { throw "npm build failed" }

        # Copy icons into dist (Vite only copies what's referenced in code)
        Copy-Item "$iconDir\*.png" "dist\icons\" -Force
        Write-Host "  -> extension\dist\" -ForegroundColor Green
    }
    finally { Pop-Location }
}

Write-Host "`nDone! See README.md for usage." -ForegroundColor Cyan
