# Helpers are separate so the transaction can be tested without running install.ps1.
function Test-PmReparsePoint([string]$Path) {
    # Test-Path alone can miss dangling junctions.
    $parent = Split-Path -Parent $Path
    if (-not [IO.Directory]::Exists($parent)) { return $false }
    $entry = ([IO.DirectoryInfo]$parent).GetFileSystemInfos([IO.Path]::GetFileName($Path))
    return $entry.Count -gt 0 -and ($entry[0].Attributes -band [IO.FileAttributes]::ReparsePoint)
}

function Assert-PmTree([string]$Path) {
    foreach ($entry in ([IO.DirectoryInfo]$Path).GetFileSystemInfos()) {
        if ($entry.Attributes -band [IO.FileAttributes]::ReparsePoint) {
            throw "Unexpected link under $Path. Update this skill manually."
        }
        if ($entry -is [IO.DirectoryInfo]) { Assert-PmTree $entry.FullName }
    }
}

function Get-PmRegisteredDesktop([string]$Identifier) {
    $key = "HKEY_CURRENT_USER\Software\Microsoft\Windows\CurrentVersion\Uninstall\$Identifier"
    return [Microsoft.Win32.Registry]::GetValue($key, 'InstallLocation', $null)
}

function Get-PmDesktopDirectory([string]$Identifier, [switch]$SkipGui) {
    # MyGo's NSIS template uses InstallDirRegKey and closes processes under that folder.
    $dir = Join-Path $env:LOCALAPPDATA 'Programs\Pro Memory'
    $registered = ([string](Get-PmRegisteredDesktop $Identifier)).TrimEnd('\')
    if ($SkipGui) {
        if ($registered) { return $registered }
        if ([IO.File]::Exists((Join-Path $dir 'Pro Memory.exe'))) { return $dir }
        return ''
    }
    if (($registered -and $registered -ne $dir) -or
        (Test-PmReparsePoint $dir) -or (Test-PmReparsePoint (Split-Path -Parent $dir))) {
        throw 'Nonstandard desktop location. Use -SkipGui and update the desktop app manually.'
    }
    return $dir
}

function Assert-PmIdle([string[]]$Binaries, [string]$Desktop, $Processes, [switch]$SkipGui) {
    $names = @($Binaries | ForEach-Object { [IO.Path]::GetFileName($_) })
    $bin = [IO.Path]::GetDirectoryName($Binaries[0])
    $oldCli = '^pro-memory(?:-history)?\.old-[^\\]+\.exe$'
    if ($Desktop) { $names += 'Pro Memory.exe' }
    foreach ($p in $Processes) {
        $path = $p.ExecutablePath
        if (-not $path) {
            if (($names -contains $p.Name) -or $p.Name -match $oldCli) {
                throw "Cannot verify $($p.Name) (PID $($p.ProcessId)). Close it and retry."
            }
            continue
        }
        # Older installers renamed busy binaries in place. The process can still write the same database.
        $renamed = [IO.Path]::GetFileName($path) -match $oldCli -and [IO.Path]::GetDirectoryName($path) -eq $bin
        $busyApp = $Desktop -and $path.StartsWith($Desktop+'\',[StringComparison]::OrdinalIgnoreCase) -and
            (-not $SkipGui -or $path -eq "$Desktop\Pro Memory.exe")
        if (($Binaries -contains $path) -or $renamed -or $busyApp) {
            throw "Busy: $path (PID $($p.ProcessId)). Close the app, stop MCP and wait for hooks/sync to finish, then retry."
        }
    }
}

function Get-PmRunningImages {
    Get-CimInstance -ClassName Win32_Process -Property Name,ProcessId,ExecutablePath -ErrorAction Stop
}

function New-PmStage([string]$Parent, [string]$Name) {
    $target = Join-Path $Parent $Name
    if (Test-PmReparsePoint $target) { throw "Cannot replace link: $target" }
    $root = Join-Path $Parent ('.pm-update-' + [guid]::NewGuid().ToString('N'))
    $null = [IO.Directory]::CreateDirectory($Parent)
    New-Item -ItemType Directory -Path $root -ErrorAction Stop | Out-Null
    foreach ($dir in 'new','previous','failed') {
        $null = [IO.Directory]::CreateDirectory((Join-Path $root $dir))
    }
    Write-Host "Update workspace and backup for $Name -> $root"
    return [pscustomobject]@{
        Target = $target
        Incoming = Join-Path $root "new\$Name"
        Backup = Join-Path $root "previous\$Name"
        Failed = Join-Path $root "failed\$Name"
        Original = Test-Path -LiteralPath $target
        Saved = $false
        Published = $false
    }
}

function Invoke-PmPublish($Items, [scriptblock]$Finish) {
    # Catch locks and missing staged files before changing even the first target.
    foreach ($item in $Items) {
        if (-not (Test-Path -LiteralPath $item.Incoming)) { throw "Staged file missing: $($item.Incoming)" }
        if ($item.Original -and [IO.File]::Exists($item.Target)) {
            try { [IO.File]::Open($item.Target, 'Open', 'Read', 'None').Dispose() }
            catch { throw "Cannot access $($item.Target). Wait for sync, hooks or MCP to exit and retry." }
        }
    }
    try {
        foreach ($item in $Items) {
            if (Test-PmReparsePoint $item.Target) { throw "Target changed to a link: $($item.Target)" }
            if ($item.Original -and [IO.File]::Exists($item.Incoming)) {
                [IO.File]::Replace($item.Incoming, $item.Target, $item.Backup)
                $item.Saved = $true
                $item.Published = $true
                continue
            }
            if ($item.Original) {
                Move-Item -LiteralPath $item.Target -Destination $item.Backup -ErrorAction Stop
                $item.Saved = $true
            }
            if (Test-Path -LiteralPath $item.Target) { throw "Target appeared during update: $($item.Target)" }
            Move-Item -LiteralPath $item.Incoming -Destination $item.Target -ErrorAction Stop
            $item.Published = $true
        }
        & $Finish
    } catch {
        $reason = $_.Exception.Message
        $problems = @()
        for ($i=$Items.Count-1; $i -ge 0; $i--) {
            $item = $Items[$i]
            try {
                if ($item.Published) {
                    if (Test-PmReparsePoint $item.Target) { throw 'Target changed to a link.' }
                    Move-Item -LiteralPath $item.Target -Destination $item.Failed -ErrorAction Stop
                }
                if ($item.Saved) {
                    if (Test-Path -LiteralPath $item.Target) { throw 'Restore destination is occupied.' }
                    # Keep the original backup intact even if restore runs out of space.
                    $restore = $item.Failed + '.restore'
                    Copy-Item -LiteralPath $item.Backup -Destination $restore -Recurse -Force -ErrorAction Stop
                    Move-Item -LiteralPath $restore -Destination $item.Target -ErrorAction Stop
                }
            } catch {
                $problems += "Manual recovery required for $($item.Target) (backup: $($item.Backup)): $($_.Exception.Message)"
            }
        }
        if ($problems.Count) { throw ($reason + [Environment]::NewLine + ($problems -join [Environment]::NewLine)) }
        throw "CLI and skill changes rolled back. Backups retained. $reason"
    }
}

function Build-PmCli([string]$RepoRoot, [string]$Name, [string]$Output) {
    & go -C $RepoRoot build -trimpath -ldflags '-s -w' -o $Output "./cmd/$Name" | Out-Host
    if ($LASTEXITCODE -ne 0) { throw "Build failed: $Name" }
    # Both version handlers return before loading any configuration or opening a database.
    $line = & $Output version
    if ($LASTEXITCODE -ne 0 -or $line -notmatch "^$Name (\S+)$") { throw "Version check failed: $Name" }
    return $Matches[1]
}

function Build-PmDesktop([string]$RepoRoot, [string]$Output) {
    & go -C (Join-Path $RepoRoot 'gui') tool mygo build -o $Output | Out-Host
    if ($LASTEXITCODE -ne 0) { throw 'Desktop build failed.' }
    $dir = Join-Path $Output 'windows-amd64'
    $setup = @(Get-ChildItem -LiteralPath $dir -Filter 'pro-memory-setup-*-amd64.exe' -File)
    $app = Get-Item -LiteralPath (Join-Path $dir 'Pro Memory.exe')
    if ($setup.Count -ne 1 -or !$setup[0].Length -or !$app.Length) { throw 'Desktop build is incomplete.' }
    return [pscustomobject]@{ Setup=$setup[0].FullName; Digest=(Get-FileHash -LiteralPath $app.FullName).Hash }
}

function Invoke-PmDesktopSetup($Package, [string]$Desktop) {
    try {
        $p = Start-Process -FilePath $Package.Setup -ArgumentList '/S' -WindowStyle Hidden -Wait -PassThru
        if ($p.ExitCode -ne 0) { throw "Desktop setup exited with code $($p.ExitCode)." }
        if ((Get-FileHash -LiteralPath (Join-Path $Desktop 'Pro Memory.exe')).Hash -ne $Package.Digest) {
            throw 'Installed desktop app differs from the staged build.'
        }
    } catch {
        throw "Desktop setup may have made changes. Verify files, shortcuts and registration, and repair with the previous installer if needed. $($_.Exception.Message)"
    }
}

function Invoke-ProMemoryUpdate {
    param([string]$RepoRoot, [string]$BinDir, [string]$SkillTarget, [switch]$SkipSkill, [switch]$SkipGui)
    $names = @('pro-memory','pro-memory-history')
    $paths = @($names | ForEach-Object { Join-Path $BinDir "$_.exe" })
    $manifest = Join-Path $RepoRoot 'gui\mygo.json'
    $identifier = 'io.github.zker67.pro-memory'
    if (-not $SkipGui -or [IO.File]::Exists($manifest)) {
        $identifier = (Get-Content -Raw -LiteralPath $manifest | ConvertFrom-Json).identifier
    }
    $desktop = Get-PmDesktopDirectory $identifier -SkipGui:$SkipGui
    if (-not $SkipGui) {
        foreach ($dir in @($BinDir, $(if (-not $SkipSkill) { $SkillTarget }))) {
            if ($dir -and ($dir.TrimEnd('\')+'\').StartsWith($desktop+'\',[StringComparison]::OrdinalIgnoreCase)) {
                throw 'The desktop installer owns this destination. Choose a separate folder.'
            }
        }
    }
    if (-not $SkipSkill) {
        $dest = Join-Path $SkillTarget 'pro-memory'
        $source = Join-Path $RepoRoot 'skills\pro-memory'
        foreach ($dir in @($BinDir, $source)) {
            if (($dir.TrimEnd('\')+'\').StartsWith($dest+'\',[StringComparison]::OrdinalIgnoreCase)) {
                throw 'The skill destination contains the CLI or bundled sources. Use -SkipSkill.'
            }
        }
        if (($dest+'\').StartsWith($source+'\',[StringComparison]::OrdinalIgnoreCase)) { throw 'Cannot install inside the bundled skill.' }
    }
    Assert-PmIdle $paths $desktop (Get-PmRunningImages) -SkipGui:$SkipGui
    $items = @()
    $versions = foreach ($name in $names) {
        $item = New-PmStage $BinDir "$name.exe"
        if ([IO.Directory]::Exists($item.Target)) { throw "Expected a file: $($item.Target)" }
        $items += $item
        Build-PmCli $RepoRoot $name $item.Incoming
    }
    if ($versions.Count -ne 2 -or $versions[0] -ne $versions[1]) { throw 'CLI versions do not match.' }
    if (-not $SkipSkill) {
        if ((Test-PmReparsePoint $dest) -or (Test-PmReparsePoint $SkillTarget)) {
            Write-Host "Skipped linked skill: $dest. Update it at its source."
        } else {
            if ([IO.File]::Exists($dest)) { throw 'Invalid skill destination. Use -SkipSkill.' }
            if (Test-Path -LiteralPath $dest) { Assert-PmTree $dest }
            Assert-PmTree $source
            $item = New-PmStage $SkillTarget 'pro-memory'
            Copy-Item -LiteralPath $source -Destination $item.Incoming -Recurse -Force
            foreach ($file in 'SKILL.md','references\history.md','references\shared-memory.md') {
                if (!(Get-Item -LiteralPath (Join-Path $item.Incoming $file)).Length) { throw "Missing skill file: $file" }
            }
            $items += $item
        }
    }
    if (-not $SkipGui) {
        $output = Join-Path (Split-Path -Parent $items[0].Incoming) 'desktop'
        $package = Build-PmDesktop $RepoRoot $output
    }
    $desktop = Get-PmDesktopDirectory $identifier -SkipGui:$SkipGui
    Assert-PmIdle $paths $desktop (Get-PmRunningImages) -SkipGui:$SkipGui
    Invoke-PmPublish $items {
        if (-not $SkipGui) {
            if ((Get-PmDesktopDirectory $identifier) -ne $desktop) { throw 'Desktop path changed.' }
            Assert-PmIdle $paths $desktop (Get-PmRunningImages)
            Invoke-PmDesktopSetup $package $desktop
        }
    }
}
