<#
.SYNOPSIS
    Build and install the pro-memory CLI, the desktop app Pro Memory, and optionally the bundled skill.
.DESCRIPTION
    The CLI goes to $BinDir. A running pro-memory.exe (a background sync, a hook) keeps its file busy, so
    the new build is moved in after the old one is renamed aside, and the old one is deleted once free.
    The desktop app is built with MyGo and installed for the current user by its own installer, silently,
    in %LOCALAPPDATA%\Programs\Pro Memory (a newer one installs over it); a running Pro Memory is closed first.
    A skill folder that is a link (a shared skill library) is left alone.
#>
param(
    [string]$BinDir = "$HOME\.local\bin",
    [string]$SkillTarget = "",
    [switch]$SkipSkill,
    [switch]$SkipGui
)

$ErrorActionPreference = "Stop"

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$RepoRoot = Resolve-Path (Join-Path $ScriptDir "..")

# --- CLI ---
New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
$OutExe = Join-Path $BinDir "pro-memory.exe"
$NewExe = Join-Path $BinDir "pro-memory.new.exe"

Write-Host "Building pro-memory -> $OutExe"
Push-Location $RepoRoot
try {
    go build -trimpath -ldflags "-s -w" -o $NewExe .\cmd\pro-memory
    if ($LASTEXITCODE -ne 0) { throw "go build failed" }
} finally {
    Pop-Location
}
if (Test-Path $OutExe) {
    # A running exe can be renamed but not overwritten: move it aside under a name of its own.
    Move-Item $OutExe (Join-Path $BinDir ("pro-memory.old-{0}.exe" -f (Get-Date -Format "yyyyMMddHHmmss"))) -Force
}
Move-Item $NewExe $OutExe -Force
# Old binaries go once nothing runs them; those still running wait for the next install.
$Busy = 0
foreach ($old in Get-ChildItem $BinDir -Filter "pro-memory.old*.exe") {
    Remove-Item $old.FullName -Force -ErrorAction SilentlyContinue
    if (Test-Path $old.FullName) { $Busy++ }
}
if ($Busy -gt 0) {
    Write-Host "  $Busy old binary(ies) still running; removed on the next install."
}

# --- Skill ---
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
    $Linked = (Test-Path $Dest) -and ((Get-Item $Dest -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)
    if ($Linked) {
        # Deleting through a link would empty the shared library it points at.
        Write-Host "Skipped skill: $Dest is a link (update it where it points, e.g. skills-manager-cli skills update)."
    } else {
        if (Test-Path $Dest) {
            Remove-Item -Path $Dest -Recurse -Force
        }
        Copy-Item -Path (Join-Path $RepoRoot "skills\pro-memory") -Destination $SkillTarget -Recurse -Force
        Write-Host "Installed skill -> $Dest"
    }
}

# --- Desktop app ---
if (-not $SkipGui) {
    Write-Host "Building the desktop app Pro Memory"
    # A running Pro Memory keeps its build folder and its install busy.
    Get-Process -Name "Pro Memory" -ErrorAction SilentlyContinue | Stop-Process -Force
    Start-Sleep -Milliseconds 500
    Push-Location $RepoRoot
    try {
        go -C gui tool mygo build
        if ($LASTEXITCODE -ne 0) { throw "mygo build failed" }
    } finally {
        Pop-Location
    }
    $Setup = Get-ChildItem (Join-Path $RepoRoot "gui\build\windows-amd64") -Filter "pro-memory-setup-*-amd64.exe" |
        Sort-Object LastWriteTime -Descending | Select-Object -First 1
    if (-not $Setup) { throw "the installer was not built" }
    $p = Start-Process -FilePath $Setup.FullName -ArgumentList "/S" -Wait -PassThru
    if ($p.ExitCode -ne 0) { throw "the installer failed ($($p.ExitCode))" }
    Write-Host "Installed Pro Memory -> $env:LOCALAPPDATA\Programs\Pro Memory (Start menu: Pro Memory)"
}

Write-Host ""
Write-Host "Done. Next steps:"
Write-Host "  1. Ensure $BinDir is in your PATH."
Write-Host "  2. Run: pro-memory setup"
Write-Host "  3. Run: pro-memory doctor"
Write-Host "  4. Optional: pro-memory hooks install --host all --dry-run"
