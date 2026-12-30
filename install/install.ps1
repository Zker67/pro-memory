<#
.SYNOPSIS
    Build and install pro-memory, its history CLI, and optionally the desktop app and bundled skill.
.DESCRIPTION
    Stages and checks the whole requested set first. Close the installed desktop app and pause
    sync, hooks and MCP before updating. Linked skills are skipped. Previous CLI and skill
    versions are retained in the reported backup folders. Desktop setup is an external
    installer. If it fails after starting, check the app and repair it with the prior installer.
    Use -SkipGui to leave the desktop installation unchanged.
#>
param(
    [string]$BinDir = "$HOME\.local\bin",
    [string]$SkillTarget = "",
    [switch]$SkipSkill,
    [switch]$SkipGui
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'windows-update.ps1')
$RepoRoot = Split-Path -Parent $PSScriptRoot
if (-not $SkipSkill -and [string]::IsNullOrWhiteSpace($SkillTarget)) {
    if ($env:CODEX_HOME) { $SkillTarget = Join-Path $env:CODEX_HOME 'skills' }
    else { $SkillTarget = Join-Path $HOME '.codex\skills' }
}
$BinDir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($BinDir)
if (-not $SkipSkill) {
    $SkillTarget = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($SkillTarget).TrimEnd('\')
    if ($SkillTarget -match '^[A-Za-z]:$') { throw 'Choose a skill directory below the drive root.' }
}
Invoke-ProMemoryUpdate -RepoRoot $RepoRoot -BinDir $BinDir -SkillTarget $SkillTarget -SkipSkill:$SkipSkill -SkipGui:$SkipGui

Write-Host "Done. Next steps:"
Write-Host "  1. Ensure $BinDir is in your PATH."
Write-Host "  2. Run: pro-memory setup"
Write-Host "  3. Run: pro-memory doctor"
Write-Host "  4. Optional: pro-memory hooks install --host all --dry-run"
