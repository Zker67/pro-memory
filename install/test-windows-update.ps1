# No installer, executable, registry lookup or user configuration is used here.
# Run with Windows PowerShell 5.1 or pwsh: ./install/test-windows-update.ps1
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'windows-update.ps1')

function Assert-Check($Pass, [string]$Message) {
    if (!$Pass) { throw "Assertion failed: $Message" }
}
function Assert-Rejected([scriptblock]$Call, [string]$Expected) {
    try { & $Call } catch {
        if ($_.Exception.Message -notlike "*$Expected*") { throw }
        return
    }
    throw "Expected rejection: $Expected"
}
function Write-Sample([string]$Path, [string]$Body) {
    $null = [IO.Directory]::CreateDirectory((Split-Path -Parent $Path))
    [IO.File]::WriteAllText($Path, $Body)
}

# Only exercise the real staging, preflight, publishing and rollback logic.
function Get-PmRunningImages { return $script:images }
function Get-PmRegisteredDesktop { return $script:registration }
function Build-PmCli([string]$RepoRoot, [string]$Name, [string]$Output) {
    if ($script:mode -eq 'history-error' -and $Name -eq 'pro-memory-history') { throw 'history build failed' }
    Write-Sample $Output "new-$Name"
    if ($script:mode -eq 'mismatch' -and $Name -eq 'pro-memory-history') { return '2' }
    return '1'
}
function Build-PmDesktop {
    if ($script:mode -eq 'desktop-error') { throw 'desktop build failed' }
    return 'simulation'
}
function Invoke-PmDesktopSetup {
    if ($script:mode -eq 'locked-restore') {
        $script:lock = [IO.File]::Open($history, 'Open', 'Read', 'None')
    }
    if ($script:mode -in 'locked-restore','setup-error') { throw 'simulated desktop failure' }
    throw 'Unexpected setup request'
}
function Assert-Original {
    Assert-Check ([IO.File]::ReadAllText($cli) -eq 'old-main') 'CLI preserved'
    Assert-Check ([IO.File]::ReadAllText($history) -eq 'old-history') 'history preserved'
    Assert-Check ([IO.File]::ReadAllText($skill) -eq 'old-skill') 'skill preserved'
    Assert-Check ([IO.File]::ReadAllText($custom) -eq 'personal') 'custom file preserved'
}
function Invoke-Simulation {
    Invoke-ProMemoryUpdate -RepoRoot $repo -BinDir $bin -SkillTarget $skills
}

$temp = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\')
$sandbox = Join-Path $temp ('pm-update-test-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $sandbox | Out-Null
$repo = Join-Path $sandbox 'source'
$bin = Join-Path $sandbox 'local bin'
$skills = Join-Path $sandbox 'skills'
$cli = Join-Path $bin 'pro-memory.exe'
$history = Join-Path $bin 'pro-memory-history.exe'
$skill = Join-Path $skills 'pro-memory\SKILL.md'
$custom = Join-Path $skills 'pro-memory\custom.txt'
$link = Join-Path $sandbox 'linked\pro-memory'
$originalLocal = $env:LOCALAPPDATA
$script:images = @()
$script:registration = ''
try {
    $env:LOCALAPPDATA = $sandbox
    Write-Sample $cli 'old-main'
    Write-Sample $history 'old-history'
    Write-Sample $skill 'old-skill'
    Write-Sample $custom 'personal'
    Write-Sample (Join-Path $repo 'gui\mygo.json') '{"identifier":"synthetic"}'
    foreach ($file in 'SKILL.md','references\history.md','references\shared-memory.md') {
        Write-Sample (Join-Path $repo "skills\pro-memory\$file") 'fresh'
    }
    $other = [pscustomobject]@{Name='pro-memory.exe'; ProcessId=12; ExecutablePath=(Join-Path $sandbox 'other\pro-memory.exe')}
    Assert-PmIdle @($cli) '' @($other)
    $other.ExecutablePath = $null
    Assert-Rejected { Assert-PmIdle @($cli) '' @($other) } 'Cannot verify'
    $other.ExecutablePath = $cli
    Assert-Rejected { Assert-PmIdle @($cli) '' @($other) } 'Busy'
    $other.Name = 'helper.exe'
    $other.ExecutablePath = Join-Path $sandbox 'desktop\auxiliary\helper.exe'
    Assert-Rejected { Assert-PmIdle @($cli) (Join-Path $sandbox 'desktop') @($other) } 'Busy'
    $script:images = @($other)
    $other.Name = 'pro-memory.old-20261229103551.exe'
    $other.ExecutablePath = Join-Path $sandbox "other\$($other.Name)"
    Assert-PmIdle @($cli) '' @($other)
    $other.ExecutablePath = Join-Path $bin $other.Name
    Assert-Rejected { Invoke-Simulation } 'Busy'
    Assert-Rejected { Invoke-ProMemoryUpdate -RepoRoot $repo -BinDir $bin -SkipSkill -SkipGui } 'Busy'
    $other.ExecutablePath = $null
    Assert-Rejected { Invoke-Simulation } 'Cannot verify'
    $other.Name = 'Pro Memory.exe'
    $script:registration = Join-Path $sandbox 'custom app'
    $other.ExecutablePath = Join-Path $script:registration $other.Name
    Assert-Rejected { Invoke-Simulation } 'Nonstandard desktop'
    Assert-Rejected { Invoke-ProMemoryUpdate -RepoRoot $repo -BinDir $bin -SkipSkill -SkipGui } 'Busy'
    $other.ExecutablePath = Join-Path $sandbox 'other\Pro Memory.exe'
    Assert-PmIdle @($cli) $script:registration @($other) -SkipGui
    $script:registration = ''
    $other.ExecutablePath = Join-Path $sandbox 'Programs\Pro Memory\Pro Memory.exe'
    Write-Sample $other.ExecutablePath 'desktop'
    Assert-Rejected { Invoke-ProMemoryUpdate -RepoRoot $repo -BinDir $bin -SkipSkill -SkipGui } 'Busy'
    [IO.File]::Move($other.ExecutablePath, $other.ExecutablePath+'.disabled')
    $other.ExecutablePath = $null
    # With no installed desktop app, even an unrelated inaccessible image cannot block CLI-only setup.
    Invoke-ProMemoryUpdate -RepoRoot $repo -BinDir (Join-Path $sandbox 'cli-only') -SkipSkill -SkipGui
    $script:images = @()
    Assert-Original
    $script:mode='history-error'
    Assert-Rejected { Invoke-Simulation } 'history build failed'
    Assert-Original
    $script:mode='mismatch'
    Assert-Rejected { Invoke-Simulation } 'versions do not match'
    Assert-Original
    $script:mode='desktop-error'
    Assert-Rejected { Invoke-Simulation } 'desktop build failed'
    Assert-Original
    $script:mode='setup-error'
    $busy = [IO.File]::Open($history, 'Open', 'Read', 'None')
    try { Assert-Rejected { Invoke-Simulation } 'Cannot access' } finally { $busy.Dispose() }
    Assert-Original
    Assert-Rejected { Invoke-Simulation } 'changes rolled back'
    Assert-Original

    $script:mode='locked-restore'
    try { Assert-Rejected { Invoke-Simulation } 'Manual recovery required' }
    finally { if ($script:lock) { $script:lock.Dispose() } }
    Assert-Check ([IO.File]::ReadAllText($cli) -eq 'old-main') 'restored earlier item despite rollback failure'
    Assert-Check ([IO.File]::ReadAllText($history) -eq 'new-pro-memory-history') 'locked destination preserved'
    Assert-Check ([IO.File]::ReadAllText($custom) -eq 'personal') 'skill restored before rollback failure'
    $copies = @(Get-ChildItem -LiteralPath $bin -Force -Directory | ForEach-Object {
        $backup = Join-Path $_.FullName 'previous\pro-memory-history.exe'
        if ([IO.File]::Exists($backup) -and [IO.File]::ReadAllText($backup) -eq 'old-history') { $backup }
    })
    Assert-Check ($copies.Count -eq 2) 'backups after successful and blocked rollback'

    $script:mode='success'
    Invoke-ProMemoryUpdate -RepoRoot $repo -BinDir $bin -SkillTarget $skills -SkipGui
    Assert-Check ([IO.File]::ReadAllText($cli) -eq 'new-pro-memory') 'new CLI'
    Assert-Check ([IO.File]::ReadAllText($skill) -eq 'fresh') 'new skill'
    Assert-Check ([IO.File]::ReadAllText((Join-Path $skills 'pro-memory\references\shared-memory.md')) -eq 'fresh') 'skill reference'
    $fresh = Join-Path $sandbox 'fresh'
    Assert-Rejected { Invoke-ProMemoryUpdate -RepoRoot $repo -BinDir (Split-Path $skill -Parent) -SkillTarget $skills -SkipGui } 'contains the CLI'
    Invoke-ProMemoryUpdate -RepoRoot $repo -BinDir $fresh -SkipGui -SkipSkill
    Assert-Check ([IO.File]::ReadAllText((Join-Path $fresh 'pro-memory-history.exe')) -eq 'new-pro-memory-history') 'history fresh install'
    $shared = Join-Path $sandbox 'external'
    Write-Sample (Join-Path $shared 'SKILL.md') 'shared'
    $null = [IO.Directory]::CreateDirectory((Split-Path -Parent $link))
    New-Item -ItemType Junction -Path $link -Target $shared | Out-Null
    Invoke-ProMemoryUpdate -RepoRoot $repo -BinDir $fresh -SkillTarget (Split-Path -Parent $link) -SkipGui
    Assert-Check ((Test-PmReparsePoint $link) -and [IO.File]::ReadAllText((Join-Path $shared 'SKILL.md')) -eq 'shared') 'linked skill untouched'
    Write-Output "PASS Windows update dry simulation on $($PSVersionTable.PSVersion)"
} finally {
    $env:LOCALAPPDATA = $originalLocal
    $resolved = (Resolve-Path -LiteralPath $sandbox).ProviderPath
    if ($resolved -ne $sandbox -or (Split-Path -Parent $resolved) -ne $temp -or
        (Split-Path -Leaf $resolved) -notmatch '^pm-update-test-[0-9a-f]{32}$' -or (Test-PmReparsePoint $resolved)) {
        throw 'Unsafe temporary test directory. Cleanup skipped.'
    }
    if (Test-PmReparsePoint $link) { [IO.Directory]::Delete($link) }
    Remove-Item -LiteralPath $resolved -Recurse -Force
}
