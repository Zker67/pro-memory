<#
.SYNOPSIS
    Build pro-memory single binary and optionally install the bundled pro-memory skill.
#>
param(
    [string]$BinDir = "$HOME\.local\bin",
    [string]$SkillTarget = "",
    [switch]$SkipSkill
)

$ErrorActionPreference = "Stop"

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$RepoRoot = Resolve-Path (Join-Path $ScriptDir "..")

New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
$OutExe = Join-Path $BinDir "pro-memory.exe"

Write-Host "Building pro-memory -> $OutExe"
Push-Location $RepoRoot
try {
    go build -trimpath -ldflags "-s -w" -o $OutExe .\cmd\pro-memory
} finally {
    Pop-Location
}

if (-not $SkipSkill) {
    if ([string]::IsNullOrWhiteSpace($SkillTarget)) {
        if ($env:CODEX_HOME) {
            $SkillTarget = Join-Path $env:CODEX_HOME "skills"
        } else {
            $SkillTarget = Join-Path $HOME ".codex\skills"
        }
    }
    New-Item -ItemType Directory -Force -Path $SkillTarget | Out-Null
    $Dest = Join-Path $SkillTarget "pro-memory"
    if (Test-Path $Dest) {
        Remove-Item -Path $Dest -Recurse -Force
    }
    Copy-Item -Path (Join-Path $RepoRoot "skills\pro-memory") -Destination $SkillTarget -Recurse -Force
    Write-Host "Installed skill -> $Dest"
}

Write-Host ""
Write-Host "Done. Next steps:"
Write-Host "  1. Ensure $BinDir is in your PATH."
Write-Host "  2. Run: pro-memory setup"
Write-Host "  3. Run: pro-memory doctor"
Write-Host "  4. Optional: pro-memory hooks install --host all --dry-run"
