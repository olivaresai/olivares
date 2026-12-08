# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The engine of the Olivares AI setup for Windows. The setup wizard (installer.nsi) runs it,
# elevated, and shows its lines on the Install page; it is not meant to be run by hand.
#
#   -Phase Platform   check this PC and turn on what WSL 2 needs (exit 3010 when Windows must restart).
#   -Phase Install    check this PC, turn on what WSL 2 needs (asks for one restart when Windows
#                     needs it, then the wizard resumes by itself), import the Olivares AI Linux
#                     environment shipped inside the setup, or upgrade the one already there,
#                     start it with Windows, open it to the LAN, trust its certificate authority.
#   -Phase Open       open the console: the first-administrator page with a fresh one-time
#                     setup token while setup is pending, the console otherwise. The token goes
#                     only into the address's fragment, never to a file, a log or the screen.
#   -Phase Uninstall  remove everything the setup added; -KeepData keeps the server's disk.
#
# Exit codes: 0 done, 3010 done for now and Windows must restart (the wizard resumes after
# sign-in), 1 failed (the cause is the last line and in the log; nothing is left half-made).
[CmdletBinding()]
param(
  [ValidateSet('Install', 'Platform', 'Open', 'Uninstall', 'Check')][string]$Phase = 'Install',
  # Folder of the files the wizard unpacked: olivares-wsl.tar, olivares.deb, olivares.version, and optionally
  # Microsoft's WSL MSI placed beside the setup by IT.
  [string]$Payload = '',
  # The folder the setup itself was started from (for an offline WSL MSI beside it).
  [string]$SourceDir = '',
  # The name other machines type. Empty: this PC's name.
  [string]$PublicHost = '',
  # 1: reachable from the LAN (default). 0: this PC only.
  [ValidateSet('0', '1')][string]$Lan = '1',
  # 1: start with Windows (default).
  [ValidateSet('0', '1')][string]$Autostart = '1',
  [switch]$KeepData,
  [switch]$Silent,
  [string]$LogFile = ''
)

$OlivaresName = 'Olivares'
$OlivaresVendor = 'Olivares AI'
$OlivaresPorts = @(8443, 8444)
# Microsoft's WSL, pinned: the release, its MSI's SHA-256 (the digest GitHub records for the
# release asset) and the publisher that must sign it.
$WslVersion = [version]::new(3, 0, 5, 0)
$WslMsiName = 'wsl.3.0.5.0.x64.msi'
$WslMsiUrl = 'https://github.com/microsoft/WSL/releases/download/3.0.5/wsl.3.0.5.0.x64.msi'
$WslMsiSha256 = '2313efc5873e3f8552f42e77f950fabd913c0289078fa89d2100f3421a525eaa'
# WSL's Hyper-V VM creator id, from Microsoft's WSL networking documentation.
$WslVmCreatorId = '{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}'
$FirewallGroup = 'Olivares AI'
$TaskFolder = '\Olivares AI\'
$KeepTask = 'Olivares AI server'
$ResumeTask = 'Olivares AI setup (resume)'
$DataRoot = Join-Path ([Environment]::GetFolderPath('CommonApplicationData')) 'Olivares AI'
$DistroDir = Join-Path $DataRoot 'WSL'
$KeptDisk = Join-Path $DataRoot 'Kept data\ext4.vhdx'
$KeptVersion = Join-Path $DataRoot 'Kept data\olivares.version'
$CaSubjectMark = 'Olivares'

function Stop-OlivaresSetup([string]$Cause) { throw "Olivares AI setup: $Cause" }

$script:LogPath = $null
function Write-OlivaresStep([string]$Message) {
  $line = '{0:u}  {1}' -f (Get-Date).ToUniversalTime(), $Message
  Write-Host $Message
  if ($script:LogPath) { Add-Content -LiteralPath $script:LogPath -Value $line -Encoding UTF8 }
}

# --- pure helpers (scripts/test-windows-installer.ps1 loads these without running anything) ---

# Whether this PC can run WSL 2: a hypervisor already running counts, else the processor must offer
# virtualization with second-level address translation and the firmware must have it on.
# Returns '' when it can, otherwise the exact fix for this PC.
function Get-OlivaresVirtualizationFix([bool]$HypervisorPresent, [bool]$FirmwareEnabled, [bool]$MonitorMode,
                                       [bool]$Slat, [string]$Manufacturer, [string]$Model) {
  if ($HypervisorPresent) { return '' }
  if ($FirmwareEnabled -and $MonitorMode -and $Slat) { return '' }
  $vm = "$Manufacturer $Model"
  if ($vm -match 'VMware') {
    return 'this PC is a VMware virtual machine without nested virtualization. Power it off, open its Settings > Processors, turn on "Virtualize Intel VT-x/EPT or AMD-V/RVI", start it and run the setup again.'
  }
  if ($vm -match 'Microsoft Corporation Virtual Machine|Hyper-V') {
    return 'this PC is a Hyper-V virtual machine without nested virtualization. On the host, with the VM off, run: Set-VMProcessor -VMName <name> -ExposeVirtualizationExtensions $true, then start it and run the setup again.'
  }
  if ($vm -match 'VirtualBox') {
    return 'this PC is a VirtualBox virtual machine without nested virtualization. With the VM off, turn on Settings > System > Processor > "Enable Nested VT-x/AMD-V", then run the setup again.'
  }
  if ($vm -match 'QEMU|KVM') {
    return 'this PC is a KVM/QEMU virtual machine without nested virtualization. Give it the host CPU model (cpu mode host-passthrough) with kvm nested=1 on the host, then run the setup again.'
  }
  if (-not $MonitorMode -or -not $Slat) {
    return 'this processor has no hardware virtualization with second-level address translation (Intel VT-x with EPT, or AMD-V with RVI), which WSL 2 needs. Use another PC, or the Olivares AI Server ISO on a server.'
  }
  return 'virtualization is turned off in this PC''s firmware. Restart into the UEFI/BIOS setup, turn on Intel Virtualization Technology (VT-x) or AMD SVM Mode, save, and run the setup again.'
}

# The address other machines type, as OLIVARES_PUBLIC_URL takes it: a bare https origin.
function Get-OlivaresPublicUrl([string]$HostName) {
  $h = $HostName.Trim().TrimEnd('.').ToLowerInvariant()
  if ($h -notmatch '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$') {
    Stop-OlivaresSetup "PUBLICHOST must be a host name or IPv4 address: '$HostName'"
  }
  return "https://${h}:8443"
}

# This PC's full name as Windows resolves it (its primary DNS suffix included), or '' when it has none.
function Get-OlivaresResolvedHostName {
  try { return [string][System.Net.Dns]::GetHostEntry('').HostName } catch { return '' }
}

# The default name for OLIVARES_PUBLIC_URL, one a passkey can belong to: this PC's DNS name, or its mDNS
# name (<name>.local) when Windows knows no domain for it, as the Server image and the packages declare
# theirs. The bare PC name is a single label, which no relying party can be. Refuses localhost, an IP
# literal and a name that is no host name: passkeys need a DNS name.
function Get-OlivaresDefaultPublicHost([string]$ResolvedName, [string]$ComputerName) {
  $candidate = "$ResolvedName".Trim().TrimEnd('.').ToLowerInvariant()
  if (-not $candidate) { $candidate = "$ComputerName".Trim().TrimEnd('.').ToLowerInvariant() }
  $parts = $candidate.Split('.', 2)
  $ip = $null
  if (-not $candidate -or $parts[0] -eq 'localhost' -or [System.Net.IPAddress]::TryParse($candidate, [ref]$ip) -or
      $candidate -notmatch '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$') {
    Stop-OlivaresSetup 'this PC has no name other machines and passkeys can use: give it one, or run the setup again with PUBLICHOST=<name>'
  }
  if ($parts.Count -lt 2 -or -not $parts[1] -or $parts[1] -match '^localdomain\d*$') { return "$($parts[0]).local" }
  return $candidate
}

# A warning when PUBLICHOST is an IP address: password sign-in works there, and passkeys do not.
function Get-OlivaresPublicUrlWarning([string]$HostName) {
  $ip = $null
  if ([System.Net.IPAddress]::TryParse("$HostName".Trim(), [ref]$ip)) {
    return "PUBLICHOST '$HostName' is an IP address: password sign-in works, and passkeys do not (passkeys need a DNS name)"
  }
  return ''
}

# The address this PC opens the console at: the OLIVARES_PUBLIC_URL the server declares, so a passkey
# made here is one for every machine. Localhost only when that is the declared address (the setup for
# this PC only), when none is declared, or when the user keeps hostAddressLoopback off and this PC
# cannot reach its own name.
function Get-OlivaresConsoleBase([string]$EnvText, [string]$WslConfig) {
  $declared = [regex]::Match("$EnvText", '(?m)^OLIVARES_PUBLIC_URL=(https://[A-Za-z0-9.-]+:8443)[ \t]*\r?$')
  if (-not $declared.Success -or $declared.Groups[1].Value -eq 'https://localhost:8443') { return 'https://localhost:8443' }
  $loop = [regex]::Match("$WslConfig", '(?im)^[ \t]*hostAddressLoopback[ \t]*=[ \t]*([^\s#;]+)')
  if (-not $loop.Success -or $loop.Groups[1].Value -ine 'true') { return 'https://localhost:8443' }
  return $declared.Groups[1].Value
}

# .wslconfig with networkingMode=mirrored. Returns @{ Text; Changed; Conflict }: an existing
# networkingMode other than mirrored is never overwritten (it is the user's, for every distribution).
function Set-OlivaresMirroredMode([string]$Text) {
  if ($null -eq $Text) { $Text = '' }
  $existing = [regex]::Match($Text, '(?im)^[ \t]*networkingMode[ \t]*=[ \t]*([^\s#;]+)')
  if ($existing.Success) {
    if ($existing.Groups[1].Value -ieq 'mirrored') { return @{ Text = $Text; Changed = $false; Conflict = '' } }
    return @{ Text = $Text; Changed = $false; Conflict = $existing.Groups[1].Value }
  }
  $section = [regex]'(?im)^[ \t]*\[wsl2\][ \t]*(?=\r?$)'
  if ($section.IsMatch($Text)) {
    $new = $section.Replace($Text, "[wsl2]`r`nnetworkingMode=mirrored", 1)
  } else {
    $prefix = $Text.TrimEnd()
    if ($prefix) { $prefix += "`r`n`r`n" }
    $new = $prefix + "[wsl2]`r`nnetworkingMode=mirrored`r`n"
  }
  return @{ Text = $new; Changed = $true; Conflict = '' }
}

# .wslconfig with [experimental] hostAddressLoopback=true, so this PC reaches the server by its own
# name and LAN address too (mirrored networking otherwise answers those only from other machines).
# A hostAddressLoopback the user set, to any value, is theirs and stays. Returns @{ Text; Changed }.
function Set-OlivaresHostLoopback([string]$Text) {
  if ($null -eq $Text) { $Text = '' }
  if ([regex]::IsMatch($Text, '(?im)^[ \t]*hostAddressLoopback[ \t]*=')) { return @{ Text = $Text; Changed = $false } }
  $section = [regex]'(?im)^[ \t]*\[experimental\][ \t]*(?=\r?$)'
  if ($section.IsMatch($Text)) {
    $new = $section.Replace($Text, "[experimental]`r`nhostAddressLoopback=true", 1)
  } else {
    $prefix = $Text.TrimEnd()
    if ($prefix) { $prefix += "`r`n`r`n" }
    $new = $prefix + "[experimental]`r`nhostAddressLoopback=true`r`n"
  }
  return @{ Text = $new; Changed = $true }
}

# The .wslconfig this setup writes when the user had none: removed again on uninstall.
function Get-OlivaresOwnWslConfig { return (Set-OlivaresHostLoopback (Set-OlivaresMirroredMode '').Text).Text }

# The one-time token in the output of `olivares first-boot --new-token`: the first non-empty line
# after "single-use:". Empty when there is none.
function Get-OlivaresMintedToken([string[]]$Lines) {
  $seen = $false
  foreach ($l in $Lines) {
    if (-not $seen) { if ($l -match 'single-use:') { $seen = $true }; continue }
    $t = $l.Trim()
    if (-not $t) { continue }
    if ($t -match '^[A-Za-z0-9._~+/=-]{16,}$') { return $t }
    return ''
  }
  return ''
}

# Compares two package versions of the release scheme, MAJOR.MINOR[.PATCH][~rc.N] (Debian's
# order: a candidate sorts before its release). -1, 0 or 1; $null when either is another form.
function Compare-OlivaresVersion([string]$A, [string]$B) {
  $key = {
    param([string]$v)
    if ($v -notmatch '^(\d+)\.(\d+)(?:\.(\d+))?(?:[~-]rc\.(\d+))?$') { return $null }
    $rc = if ($Matches[4]) { [int]$Matches[4] } else { [int]::MaxValue }
    $patch = if ($Matches[3]) { [int]$Matches[3] } else { 0 }
    return @([int]$Matches[1], [int]$Matches[2], $patch, $rc)
  }
  $ka = & $key $A.Trim(); $kb = & $key $B.Trim()
  if ($null -eq $ka -or $null -eq $kb) { return $null }
  for ($i = 0; $i -lt 4; $i++) { if ($ka[$i] -ne $kb[$i]) { return [Math]::Sign($ka[$i] - $kb[$i]) } }
  return 0
}

# The env file with OLIVARES_PUBLIC_URL set and the listen flags for -Lan 0 added or removed.
# Every other line, and any other flag in OLIVARES_EXTRA_ARGS, is kept.
function Set-OlivaresEnv([string]$Text, [string]$PublicUrl, [bool]$LanReach) {
  $flags = '--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444'
  $lines = @()
  if ($Text) { $lines = @($Text -split "`n" | ForEach-Object { $_.TrimEnd("`r") }) }
  if ($lines.Count -gt 0 -and $lines[-1] -eq '') { $lines = @($lines[0..($lines.Count - 2)]) }
  $out = New-Object System.Collections.Generic.List[string]
  $urlSeen = $false; $argsSeen = $false
  foreach ($l in $lines) {
    if ($l -match '^OLIVARES_PUBLIC_URL=') { $out.Add("OLIVARES_PUBLIC_URL=$PublicUrl"); $urlSeen = $true; continue }
    if ($l -match '^OLIVARES_EXTRA_ARGS=(.*)$') {
      $argsSeen = $true
      $v = $Matches[1]
      if ($v -match '^"(.*)"$' -or $v -match "^'(.*)'$") { $v = $Matches[1] }
      $v = ($v.Replace($flags, '') -replace '\s+', ' ').Trim()
      if (-not $LanReach) { $v = ("$v $flags").Trim() }
      if ($v) { $out.Add("OLIVARES_EXTRA_ARGS=`"$v`"") } else { $out.Add('OLIVARES_EXTRA_ARGS=') }
      continue
    }
    $out.Add($l)
  }
  if (-not $urlSeen) { $out.Add("OLIVARES_PUBLIC_URL=$PublicUrl") }
  if (-not $argsSeen -and -not $LanReach) { $out.Add("OLIVARES_EXTRA_ARGS=`"$flags`"") }
  return (($out -join "`n") + "`n")
}

# --- the machine --------------------------------------------------------------------------------

function Invoke-OlivaresNative([string]$Exe, [string[]]$Arguments) {
  # Windows PowerShell (the powershell.exe Windows ships) turns a native command's stderr into errors
  # under Stop.
  $ErrorActionPreference = 'Continue'
  $out = & $Exe @Arguments 2>&1 | ForEach-Object { ([string]$_) -replace "`0", '' }
  return @{ Code = $LASTEXITCODE; Out = @($out) }
}

function Get-OlivaresWslExe {
  $p = Join-Path $env:ProgramFiles 'WSL\wsl.exe'
  if (Test-Path -LiteralPath $p) { return $p }
  return $null
}

function Get-OlivaresWslVersion {
  $p = Get-OlivaresWslExe
  if (-not $p) { return $null }
  $v = (Get-Item -LiteralPath $p).VersionInfo.ProductVersion
  if (-not $v) { return $null }
  try { return [version](($v -split '[^0-9.]')[0]) } catch { return $null }
}

function Invoke-OlivaresWsl([string[]]$Arguments) {
  $wsl = Get-OlivaresWslExe
  if (-not $wsl) { Stop-OlivaresSetup 'WSL is not installed' }
  $env:WSL_UTF8 = '1'
  return Invoke-OlivaresNative $wsl $Arguments
}

function Test-OlivaresDistribution {
  $r = Invoke-OlivaresWsl @('--list', '--quiet')
  if ($r.Code -ne 0) { return $false }
  return [bool](@($r.Out | ForEach-Object { $_.Trim() }) -contains $OlivaresName)
}

function Invoke-OlivaresRoot([string[]]$Command) {
  return Invoke-OlivaresWsl (@('-d', $OlivaresName, '-u', 'root', '--exec') + $Command)
}

# A file into the distribution, byte for byte: cmd.exe's redirection is binary, PowerShell's is not.
function Copy-OlivaresIntoDistribution([string]$Source, [string]$Destination) {
  $wsl = Get-OlivaresWslExe
  $cmd = "`"$wsl`" -d $OlivaresName -u root --exec /bin/sh -c `"cat > '$Destination'`" < `"$Source`""
  $r = Invoke-OlivaresNative "$env:SystemRoot\System32\cmd.exe" @('/d', '/c', $cmd)
  if ($r.Code -ne 0) { Stop-OlivaresSetup "could not copy $(Split-Path -Leaf $Source) into the Linux environment: $($r.Out -join ' ')" }
}

function Test-OlivaresAdministrator {
  $me = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
  return $me.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

function Assert-OlivaresMachine {
  if (-not (Test-OlivaresAdministrator)) { Stop-OlivaresSetup 'the setup needs administrator rights: start it again and accept the Windows prompt' }
  $who = [Security.Principal.WindowsIdentity]::GetCurrent()
  if ($who.IsSystem) {
    Stop-OlivaresSetup 'run the setup as the Windows user who will own Olivares AI (an administrator), not as SYSTEM: WSL keeps each user''s Linux environments apart'
  }
  if ($env:PROCESSOR_ARCHITECTURE -ne 'AMD64') { Stop-OlivaresSetup "this setup is for 64-bit x64 Windows; this PC is $($env:PROCESSOR_ARCHITECTURE)" }
  $os = Get-CimInstance Win32_OperatingSystem
  $build = [int]$os.BuildNumber
  if ($build -lt 19041) { Stop-OlivaresSetup "WSL 2 needs Windows 10 version 2004 (build 19041) or later; this PC has build $build. Update Windows, then run the setup again." }
  if ($Lan -eq '1' -and $build -lt 22621) {
    # WSL mirrored networking, which the LAN needs, starts with Windows 11 22H2.
    $script:Lan = '0'
    Write-OlivaresStep "This Windows (build $build) cannot open WSL 2 to the LAN: Olivares AI is installed for this PC only (https://localhost:8443). Windows 11 22H2 or later opens it to the LAN."
  }
  $memGiB = [math]::Round($os.TotalVisibleMemorySize / 1MB, 1)
  if ($memGiB -lt 4) { Stop-OlivaresSetup "Olivares AI needs at least 4 GB of memory; this PC has $memGiB GB" }
  $drive = Get-PSDrive -Name ($env:SystemDrive.TrimEnd(':'))
  $freeGiB = [math]::Round($drive.Free / 1GB, 1)
  if ($freeGiB -lt 10) { Stop-OlivaresSetup "Olivares AI needs 10 GB free on $($env:SystemDrive); there are $freeGiB GB. Free some space, then run the setup again." }
  $cs = Get-CimInstance Win32_ComputerSystem
  $cpu = @(Get-CimInstance Win32_Processor)[0]
  $fix = Get-OlivaresVirtualizationFix ([bool]$cs.HypervisorPresent) ([bool]$cpu.VirtualizationFirmwareEnabled) `
    ([bool]$cpu.VMMonitorModeExtensions) ([bool]$cpu.SecondLevelAddressTranslationExtensions) ([string]$cs.Manufacturer) ([string]$cs.Model)
  if ($fix) { Stop-OlivaresSetup $fix }
  Write-OlivaresStep "This PC: Windows build $build, $memGiB GB memory, $freeGiB GB free, virtualization ready"
}

# --- the setup's own folder -------------------------------------------------------------------

# Well-known accounts, made when used (the engine's helpers are also loaded off Windows, by tests).
function Get-OlivaresSid([string]$Sid) { return New-Object Security.Principal.SecurityIdentifier $Sid }
$SidSystemValue = 'S-1-5-18'
$SidAdminsValue = 'S-1-5-32-544'
$SidTrustedInstaller = 'S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464'

# A protected DACL: SYSTEM and Administrators full control, inherited by everything inside, nothing
# from ProgramData (whose default lets every user create files). $Also adds full control for one
# more account (the Windows user who owns the WSL distribution, which WSL opens the disk as).
function New-OlivaresLockedAcl($Also = $null) {
  $acl = New-Object Security.AccessControl.DirectorySecurity
  $acl.SetOwner((Get-OlivaresSid $SidAdminsValue))
  $acl.SetAccessRuleProtection($true, $false)
  $ids = @((Get-OlivaresSid $SidSystemValue), (Get-OlivaresSid $SidAdminsValue))
  if ($Also) { $ids += $Also }
  foreach ($id in $ids) {
    $acl.AddAccessRule((New-Object Security.AccessControl.FileSystemAccessRule($id, 'FullControl', 'ContainerInherit,ObjectInherit', 'None', 'Allow')))
  }
  return $acl
}

# %ProgramData%\Olivares AI, locked before the setup puts anything in it: the resume copy of the
# setup, Microsoft's MSI, the logs and the server's disk. A folder another account made first (it
# could own it, or plant files and links in it) is refused, never used.
function Initialize-OlivaresDataRoot {
  if (Test-Path -LiteralPath $DataRoot) {
    $item = Get-Item -LiteralPath $DataRoot -Force
    if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) {
      Stop-OlivaresSetup "$DataRoot is a link, not a folder: an administrator removes it, then runs the setup again"
    }
    $owner = (Get-Acl -LiteralPath $DataRoot).GetOwner([Security.Principal.SecurityIdentifier])
    if ($owner.Value -notin @($SidSystemValue, $SidAdminsValue, $SidTrustedInstaller)) {
      $name = try { $owner.Translate([Security.Principal.NTAccount]).Value } catch { $owner.Value }
      Stop-OlivaresSetup "$DataRoot belongs to another account ($name), so nothing in it can be trusted: an administrator removes the folder, then runs the setup again"
    }
    $links = @(Get-ChildItem -LiteralPath $DataRoot -Recurse -Force -ErrorAction SilentlyContinue | Where-Object { $_.Attributes -band [IO.FileAttributes]::ReparsePoint })
    if ($links.Count) {
      Stop-OlivaresSetup "$DataRoot holds a link ($($links[0].FullName)) the setup did not make: an administrator removes the folder, then runs the setup again"
    }
    Set-Acl -LiteralPath $DataRoot -AclObject (New-OlivaresLockedAcl)
    # Everything inside: owned by Administrators, with only the locked folder's inherited DACL; then
    # the server's disk folders get their owner's entry back (Protect-OlivaresDiskFolder).
    $null = & "$env:SystemRoot\System32\icacls.exe" (Join-Path $DataRoot '*') /setowner '*S-1-5-32-544' /T /C /Q 2>&1
    $null = & "$env:SystemRoot\System32\icacls.exe" (Join-Path $DataRoot '*') /reset /T /C /Q 2>&1
    foreach ($d in @($DistroDir, (Split-Path -Parent $KeptDisk))) { if (Test-Path -LiteralPath $d) { Protect-OlivaresDiskFolder $d } }
  } else {
    # Created with its DACL in one step: there is no moment in which another account may write in it.
    $null = [IO.Directory]::CreateDirectory($DataRoot, (New-OlivaresLockedAcl))
  }
}

# The folder of the server's disk (WSL\ or Kept data\): the locked DACL plus the Windows user who
# owns the distribution. Every file inside inherits it, the disk included.
function Protect-OlivaresDiskFolder([string]$Path) {
  $me = [Security.Principal.WindowsIdentity]::GetCurrent().User
  if (-not (Test-Path -LiteralPath $Path)) {
    $null = [IO.Directory]::CreateDirectory($Path, (New-OlivaresLockedAcl $me))
  } else {
    Set-Acl -LiteralPath $Path -AclObject (New-OlivaresLockedAcl $me)
    $null = & "$env:SystemRoot\System32\icacls.exe" (Join-Path $Path '*') /reset /T /C /Q 2>&1
  }
}

# --- WSL 2 itself -------------------------------------------------------------------------------

# Returns $true when Windows must restart before WSL 2 can run.
function Enable-OlivaresWslPlatform {
  $restart = $false
  $f = Get-WindowsOptionalFeature -Online -FeatureName VirtualMachinePlatform
  if ($f.State -ne 'Enabled') {
    Write-OlivaresStep 'Turning on the Windows feature Virtual Machine Platform'
    $r = Enable-WindowsOptionalFeature -Online -FeatureName VirtualMachinePlatform -All -NoRestart
    if ($r.RestartNeeded) { $restart = $true }
  } else {
    Write-OlivaresStep 'Virtual Machine Platform is on'
  }
  $have = Get-OlivaresWslVersion
  if ($have -and $have -ge $WslVersion) {
    Write-OlivaresStep "WSL $have is installed"
    return $restart
  }
  # The MSI is checked and run from the setup's own folder, which only administrators and SYSTEM
  # can write (Initialize-OlivaresDataRoot): a copy from beside the setup, or Microsoft's download.
  $cache = Join-Path $DataRoot 'Setup'
  New-Item -ItemType Directory -Force -Path $cache | Out-Null
  $msi = Join-Path $cache $WslMsiName
  $offline = $null
  foreach ($dir in @($SourceDir, $Payload)) {
    if ($dir -and (Test-Path -LiteralPath (Join-Path $dir $WslMsiName))) { $offline = Join-Path $dir $WslMsiName; break }
  }
  if ($offline) {
    Write-OlivaresStep "Using $WslMsiName from $(Split-Path -Parent $offline)"
    Copy-Item -LiteralPath $offline -Destination $msi -Force
  } elseif (-not (Test-Path -LiteralPath $msi) -or (Get-FileHash -LiteralPath $msi -Algorithm SHA256).Hash.ToLowerInvariant() -ne $WslMsiSha256) {
    Write-OlivaresStep "Downloading WSL $WslVersion from Microsoft (about 370 MB)"
    $r = Invoke-OlivaresNative "$env:SystemRoot\System32\curl.exe" @('-fsSL', '--proto', '=https', '--retry', '3', '-o', $msi, $WslMsiUrl)
    if ($r.Code -ne 0) { Stop-OlivaresSetup "could not download WSL from Microsoft ($WslMsiUrl): check the Internet connection, or place $WslMsiName beside the setup and run it again" }
  }
  $got = (Get-FileHash -LiteralPath $msi -Algorithm SHA256).Hash.ToLowerInvariant()
  if ($got -ne $WslMsiSha256) { Stop-OlivaresSetup "$WslMsiName is not Microsoft's WSL $WslVersion (SHA-256 $got, want $WslMsiSha256)" }
  $sig = Get-AuthenticodeSignature -LiteralPath $msi
  if ($sig.Status -ne 'Valid' -or $sig.SignerCertificate.Subject -notmatch 'O=Microsoft Corporation') {
    Stop-OlivaresSetup "$WslMsiName does not carry Microsoft's valid signature ($($sig.Status))"
  }
  Write-OlivaresStep "Installing WSL $WslVersion"
  $log = Join-Path (Split-Path -Parent $script:LogPath) 'wsl-msi.log'
  $p = Start-Process -FilePath "$env:SystemRoot\System32\msiexec.exe" -Wait -PassThru `
    -ArgumentList @('/i', "`"$msi`"", '/qn', '/norestart', '/l*v', "`"$log`"")
  switch ($p.ExitCode) {
    0 { }
    3010 { $restart = $true }
    1641 { $restart = $true }
    default { Stop-OlivaresSetup "Microsoft's WSL installer failed (code $($p.ExitCode)); its log: $log" }
  }
  return $restart
}

# --- the Linux environment ----------------------------------------------------------------------

function Set-OlivaresNetworking {
  $cfg = Join-Path $env:USERPROFILE '.wslconfig'
  $text = if (Test-Path -LiteralPath $cfg) { [IO.File]::ReadAllText($cfg) } else { '' }
  $mode = Set-OlivaresMirroredMode $text
  if ($mode.Conflict) {
    Stop-OlivaresSetup ".wslconfig already sets networkingMode=$($mode.Conflict) for every WSL distribution of this user. Remove that line, or run the setup with LAN=0."
  }
  $loop = Set-OlivaresHostLoopback $mode.Text
  if ($mode.Changed -or $loop.Changed) {
    if ((Test-Path -LiteralPath $cfg) -and -not (Test-Path -LiteralPath "$cfg.before-olivares")) { Copy-Item -LiteralPath $cfg "$cfg.before-olivares" -Force }
    [IO.File]::WriteAllText($cfg, $loop.Text)
    Write-OlivaresStep 'WSL mirrored networking set for this user (.wslconfig)'
    Invoke-OlivaresWsl @('--shutdown') | Out-Null
  }
}

# Networks Windows marks Public keep the firewall rules closed (they take Domain and Private only), so
# other machines there cannot reach this PC. Given the connected networks (InterfaceAlias, Name,
# NetworkCategory), the line that says so and how to change it, or '' when none is Public.
function Get-OlivaresPublicNetworkNote($Networks) {
  $public = @($Networks | Where-Object { "$($_.NetworkCategory)" -eq 'Public' })
  if ($public.Count -eq 0) { return '' }
  $names = ($public | ForEach-Object { "$($_.InterfaceAlias) ('$($_.Name)')" }) -join ', '
  return "Other machines cannot reach this PC on a network Windows marks Public: $names. On a network you trust, set it to Private in Settings > Network & internet > (the connection) > Properties > Private network"
}

# True when at least one connected network is Private or Domain, where the firewall rules apply.
function Test-OlivaresLanNetwork($Networks) {
  return @($Networks | Where-Object { "$($_.NetworkCategory)" -in @('Private', 'DomainAuthenticated') }).Count -gt 0
}

function Set-OlivaresFirewall {
  Remove-OlivaresFirewall
  Write-OlivaresStep 'Opening TCP 8443 and 8444 on private and domain networks in Windows Firewall'
  New-NetFirewallRule -Name 'OlivaresAI-TCP-In' -DisplayName 'Olivares AI (HTTPS 8443, gRPC 8444)' -Group $FirewallGroup `
    -Direction Inbound -Protocol TCP -LocalPort $OlivaresPorts -RemoteAddress LocalSubnet -Action Allow -Profile Domain, Private | Out-Null
  if (Get-Command New-NetFirewallHyperVRule -ErrorAction SilentlyContinue) {
    New-NetFirewallHyperVRule -Name 'OlivaresAI-WSL-In' -DisplayName 'Olivares AI (WSL 2) 8443-8444' -Direction Inbound `
      -VMCreatorId $WslVmCreatorId -Protocol TCP -LocalPorts $OlivaresPorts -Action Allow -Profiles Domain, Private | Out-Null
  } else {
    Stop-OlivaresSetup 'this Windows has no Hyper-V firewall, which WSL mirrored networking needs: update Windows, or run the setup with LAN=0'
  }
}

function Remove-OlivaresFirewall {
  Get-NetFirewallRule -Name 'OlivaresAI-TCP-In' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
  if (Get-Command Get-NetFirewallHyperVRule -ErrorAction SilentlyContinue) {
    Get-NetFirewallHyperVRule -Name 'OlivaresAI-WSL-In' -ErrorAction SilentlyContinue | Remove-NetFirewallHyperVRule
  }
}

function Import-OlivaresDistribution {
  $rootfs = Join-Path $Payload 'olivares-wsl.tar'
  Protect-OlivaresDiskFolder $DistroDir
  if (Test-Path -LiteralPath $KeptDisk) {
    Write-OlivaresStep 'Reattaching the Olivares AI data kept by the earlier uninstall'
    $disk = Join-Path $DistroDir 'ext4.vhdx'
    Move-Item -LiteralPath $KeptDisk -Destination $disk -Force
    $null = & "$env:SystemRoot\System32\icacls.exe" $disk /reset /C /Q 2>&1
    $r = Invoke-OlivaresWsl @('--import-in-place', $OlivaresName, $disk)
    if ($r.Code -ne 0) {
      Move-Item -LiteralPath $disk -Destination $KeptDisk -Force
      Stop-OlivaresSetup "WSL could not reattach the kept data: $($r.Out -join ' ')"
    }
    Remove-Item -LiteralPath $KeptVersion -Force -ErrorAction SilentlyContinue
    return $true
  }
  if (-not (Test-Path -LiteralPath $rootfs)) { Stop-OlivaresSetup "the setup is incomplete: $rootfs is missing" }
  # WSL greets a person after the first distribution of their account with its own Welcome window;
  # this distribution is the setup's, so that greeting is marked as seen.
  $lxss = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Lxss'
  if (-not (Test-Path $lxss)) { New-Item -Path $lxss -Force | Out-Null }
  if ($null -eq (Get-ItemProperty -Path $lxss -Name OOBEComplete -ErrorAction SilentlyContinue)) {
    New-ItemProperty -Path $lxss -Name OOBEComplete -PropertyType DWord -Value 1 | Out-Null
  }
  Write-OlivaresStep 'Importing the Olivares AI Linux environment (Debian, systemd, Olivares AI)'
  $r = Invoke-OlivaresWsl @('--import', $OlivaresName, $DistroDir, $rootfs, '--version', '2')
  if ($r.Code -ne 0) { Stop-OlivaresSetup "WSL could not import the Olivares AI Linux environment: $($r.Out -join ' ')" }
  return $false
}

function Update-OlivaresPackage {
  $deb = Join-Path $Payload 'olivares.deb'
  if (-not (Test-Path -LiteralPath $deb)) { Stop-OlivaresSetup "the setup is incomplete: $deb is missing" }
  $want = (Get-Content -LiteralPath (Join-Path $Payload 'olivares.version') -TotalCount 1).Trim()
  $have = Invoke-OlivaresRoot @('/usr/bin/dpkg-query', '-W', '--showformat=${Version}', 'olivares')
  # WSL may print its own notice on the first start of a distribution: the version is one line of it.
  if ($have.Code -eq 0 -and (@($have.Out | ForEach-Object { $_.Trim() }) -contains $want)) {
    Write-OlivaresStep "Olivares AI $want is installed in the Linux environment"
    return
  }
  Write-OlivaresStep "Installing Olivares AI $want in the Linux environment (people, folders, secrets and the record are kept)"
  Copy-OlivaresIntoDistribution $deb '/root/olivares-setup.deb'
  $r = Invoke-OlivaresRoot @('/bin/sh', '-c', 'DEBIAN_FRONTEND=noninteractive dpkg -i --force-confdef --force-confold /root/olivares-setup.deb; rc=$?; rm -f /root/olivares-setup.deb; exit $rc')
  $r.Out | ForEach-Object { if ($_) { Write-OlivaresStep "  $_" } }
  if ($r.Code -ne 0) { Stop-OlivaresSetup "the Olivares AI package did not install in the Linux environment (dpkg exit $($r.Code))" }
}

function Set-OlivaresServerAddress([string]$PublicUrl) {
  $read = Invoke-OlivaresRoot @('/bin/sh', '-c', 'cat /etc/olivares/olivares.env 2>/dev/null || true')
  $text = ($read.Out -join "`n")
  $new = Set-OlivaresEnv $text $PublicUrl ($Lan -eq '1')
  $b64 = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($new))
  $r = Invoke-OlivaresRoot @('/bin/sh', '-c', "umask 027; mkdir -p /etc/olivares; echo $b64 | base64 -d > /etc/olivares/olivares.env.new && chgrp olivares /etc/olivares/olivares.env.new 2>/dev/null; chmod 0640 /etc/olivares/olivares.env.new && mv /etc/olivares/olivares.env.new /etc/olivares/olivares.env")
  if ($r.Code -ne 0) { Stop-OlivaresSetup "could not write the server's address: $($r.Out -join ' ')" }
  Write-OlivaresStep "Server address for other machines: $PublicUrl"
}

function Register-OlivaresAutostart {
  $wsl = Get-OlivaresWslExe
  $user = [Security.Principal.WindowsIdentity]::GetCurrent().Name
  Unregister-ScheduledTask -TaskPath $TaskFolder -TaskName $KeepTask -Confirm:$false -ErrorAction SilentlyContinue
  # A WSL 2 distribution runs while a process holds it; this task holds it from boot, before anyone
  # signs in (S4U: no password is stored), and starts it again if it stops.
  $action = New-ScheduledTaskAction -Execute $wsl -Argument "-d $OlivaresName -u root --exec /bin/sleep infinity"
  $settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries `
    -DontStopIfGoingOnBatteries -DontStopOnIdleEnd -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -MultipleInstances IgnoreNew
  $triggers = @()
  if ($Autostart -eq '1') { $triggers += New-ScheduledTaskTrigger -AtStartup }
  $principal = New-ScheduledTaskPrincipal -UserId $user -LogonType S4U -RunLevel Limited
  Register-ScheduledTask -TaskPath $TaskFolder -TaskName $KeepTask -Action $action -Settings $settings -Principal $principal `
    -Trigger $triggers -Description 'Keeps the Olivares AI server (WSL 2 distribution Olivares) running from Windows startup.' | Out-Null
  Start-ScheduledTask -TaskPath $TaskFolder -TaskName $KeepTask
  if ($Autostart -eq '1') { Write-OlivaresStep 'Olivares AI starts with Windows, before anyone signs in' }
}

function Wait-OlivaresReady {
  Write-OlivaresStep 'Starting the server (the first start takes a minute or two)'
  $deadline = (Get-Date).AddMinutes(6)
  do {
    Start-Sleep -Seconds 4
    $r = Invoke-OlivaresRoot @('/usr/bin/olivares', 'readyz', '--server=https://127.0.0.1:8443',
      '--ca-cert=/var/lib/olivares/public/tls.crt', '--timeout=3s')
    if ($r.Code -eq 0) { Write-OlivaresStep 'The server is ready'; return }
  } until ((Get-Date) -gt $deadline)
  $j = Invoke-OlivaresRoot @('/bin/journalctl', '-u', 'olivares', '-n', '30', '--no-pager')
  $j.Out | ForEach-Object { Write-OlivaresStep "  $_" }
  Stop-OlivaresSetup 'the server did not report ready in 6 minutes (its last journal lines are above and in the log)'
}

function Set-OlivaresCertificateTrust {
  $r = Invoke-OlivaresRoot @('/bin/cat', '/var/lib/olivares/tls.crt.ca')
  $pem = ($r.Out -join "`n")
  if ($r.Code -ne 0 -or $pem -notmatch '-----BEGIN CERTIFICATE-----') {
    Write-OlivaresStep 'The server serves a certificate of your own (no local authority to trust): nothing to add to Windows'
    return
  }
  $b64 = ($pem -replace '-----(BEGIN|END) CERTIFICATE-----', '' -replace '\s', '')
  $cert = New-Object System.Security.Cryptography.X509Certificates.X509Certificate2 (, [Convert]::FromBase64String($b64))
  $store = New-Object System.Security.Cryptography.X509Certificates.X509Store 'Root', 'LocalMachine'
  $store.Open('ReadWrite')
  try {
    $store.Add($cert)
    $idFile = Join-Path $DataRoot 'trusted-ca.thumbprint'
    # @() around the whole if: a one-line file would otherwise come back as a string, and + would
    # glue the thumbprints into one line that matches nothing.
    $old = @(if (Test-Path -LiteralPath $idFile) { Get-Content -LiteralPath $idFile })
    Set-Content -LiteralPath $idFile -Value (@($old) + @($cert.Thumbprint) | Where-Object { $_ } | Select-Object -Unique) -Encoding ascii
  } finally { $store.Close() }
  Set-OlivaresFirefoxRootPolicy
  $tsFile = Join-Path $DataRoot 'trusted-ca.utc'
  Set-Content -LiteralPath $tsFile -Value ([DateTime]::UtcNow.ToString('o')) -Encoding ascii
  Write-OlivaresStep "This PC trusts the server's own certificate authority ($($cert.Subject), limited to this server's names)"
}

# Firefox on Windows reads LocalMachine\Root when its enterprise root policy is enabled (and only
# when a Firefox process starts). Enable ImportEnterpriseRoots only if an administrator has not
# already configured it, and record a marker so uninstall removes only what this setup set.
function Set-OlivaresFirefoxRootPolicy {
  $policyPath = 'HKLM:\SOFTWARE\Policies\Mozilla\Firefox\Certificates'
  $marker = Join-Path $DataRoot 'firefox-enterprise-roots.owned'
  try {
    $existing = $null
    if (Test-Path -LiteralPath $policyPath) {
      $prop = Get-ItemProperty -LiteralPath $policyPath -Name 'ImportEnterpriseRoots' -ErrorAction SilentlyContinue
      if ($null -ne $prop -and ($prop.PSObject.Properties.Name -contains 'ImportEnterpriseRoots')) {
        $existing = $prop.ImportEnterpriseRoots
      }
    }
    if ($null -eq $existing) {
      if (-not (Test-Path -LiteralPath $policyPath)) { New-Item -Path $policyPath -Force | Out-Null }
      New-ItemProperty -LiteralPath $policyPath -Name 'ImportEnterpriseRoots' -PropertyType DWord -Value 1 -Force | Out-Null
      Set-Content -LiteralPath $marker -Value '1' -Encoding ascii
    }
  } catch {
    # Non-fatal: Firefox may not be installed or policy key may be managed by Group Policy.
  }
}

function Remove-OlivaresFirefoxRootPolicy {
  $policyPath = 'HKLM:\SOFTWARE\Policies\Mozilla\Firefox\Certificates'
  $marker = Join-Path $DataRoot 'firefox-enterprise-roots.owned'
  if (-not (Test-Path -LiteralPath $marker)) { return }
  try {
    Remove-ItemProperty -LiteralPath $policyPath -Name 'ImportEnterpriseRoots' -ErrorAction SilentlyContinue
  } catch {}
  Remove-Item -LiteralPath $marker -Force -ErrorAction SilentlyContinue
}

# True when the signed-in user's default HTTPS browser ProgId belongs to Mozilla Firefox.
function Test-OlivaresFirefoxDefaultBrowser([string]$ProgId) {
  return [bool]($ProgId -and ($ProgId -like 'FirefoxURL*'))
}

# Firefox loads Windows LocalMachine\Root certificates only at browser startup. If Firefox is the
# default browser and an existing Firefox process started before this PC trusted the server's CA,
# opening the console in that running process would fail with SEC_ERROR_UNKNOWN_ISSUER (plus HSTS).
function Test-OlivaresFirefoxNeedsRestart([string]$DefaultProgId, [datetime[]]$FirefoxStartUtc, $CaTrustedUtc) {
  if (-not (Test-OlivaresFirefoxDefaultBrowser $DefaultProgId)) { return $false }
  if ($null -eq $CaTrustedUtc -or $null -eq $FirefoxStartUtc -or $FirefoxStartUtc.Count -eq 0) { return $false }
  $caUtc = ([datetime]$CaTrustedUtc).ToUniversalTime()
  foreach ($started in $FirefoxStartUtc) {
    if ($started.ToUniversalTime() -lt $caUtc) { return $true }
  }
  return $false
}

# Whether a certificate is this PC's own server authority: the server's local CA (its subject) whose
# name constraints name this PC. Another server's CA, limited to that server's names, is not.
function Test-OlivaresOwnCA($Cert, [string]$PcName) {
  if ($Cert.Subject -ne 'CN=Olivares AI local CA, O=Olivares AI') { return $false }
  $nc = $Cert.Extensions | Where-Object { $_.Oid.Value -eq '2.5.29.30' } | Select-Object -First 1
  if (-not $nc) { return $false }
  $own = @($PcName.ToLowerInvariant(), ($PcName.ToLowerInvariant() + '.local'))
  return [bool](@(Get-OlivaresConstraintNames $nc.RawData) | Where-Object { $own -contains $_.ToLowerInvariant() })
}

# The dNSName entries ([2] IA5String) of a NameConstraints extension's DER, by walking its TLVs.
function Get-OlivaresConstraintNames([byte[]]$Der) {
  $names = New-Object System.Collections.Generic.List[string]
  $walk = {
    param([int]$start, [int]$end)
    $i = $start
    while ($i -lt $end) {
      $tag = $Der[$i]; $i++
      $len = [int]$Der[$i]; $i++
      if ($len -band 0x80) { $n = $len -band 0x7f; $len = 0; for ($k = 0; $k -lt $n; $k++) { $len = ($len -shl 8) -bor $Der[$i]; $i++ } }
      if ($tag -eq 0x82) { $names.Add([Text.Encoding]::ASCII.GetString($Der, $i, $len)) }
      elseif ($tag -band 0x20) { & $walk $i ($i + $len) }
      $i += $len
    }
  }
  & $walk 0 $Der.Length
  return $names.ToArray()
}

function Remove-OlivaresCertificateTrust {
  $idFile = Join-Path $DataRoot 'trusted-ca.thumbprint'
  $listed = if (Test-Path -LiteralPath $idFile) { @(Get-Content -LiteralPath $idFile | ForEach-Object { $_.Trim() } | Where-Object { $_ }) } else { @() }
  $store = New-Object System.Security.Cryptography.X509Certificates.X509Store 'Root', 'LocalMachine'
  $store.Open('ReadWrite')
  $removed = 0
  try {
    # What the setup recorded, and any authority of this PC's own server it did not record.
    foreach ($c in @($store.Certificates)) {
      if (($listed -contains $c.Thumbprint) -or (Test-OlivaresOwnCA $c $env:COMPUTERNAME)) {
        $store.Remove($c)
        $removed++
        Write-OlivaresStep "This PC no longer trusts $($c.Subject) ($($c.Thumbprint))"
      }
    }
  } finally { $store.Close() }
  if ($removed -eq 0) { Write-OlivaresStep 'No certificate authority of the server was trusted by this PC' }
  Remove-OlivaresFirefoxRootPolicy
  Remove-Item -LiteralPath $idFile -Force -ErrorAction SilentlyContinue
  Remove-Item -LiteralPath (Join-Path $DataRoot 'trusted-ca.utc') -Force -ErrorAction SilentlyContinue
}

function Register-OlivaresResume {
  $user = [Security.Principal.WindowsIdentity]::GetCurrent().Name
  $copy = Join-Path $DataRoot 'Setup\OlivaresAI-Setup.exe'
  Unregister-ScheduledTask -TaskPath $TaskFolder -TaskName $ResumeTask -Confirm:$false -ErrorAction SilentlyContinue
  $action = New-ScheduledTaskAction -Execute $copy -Argument '/resume'
  $trigger = New-ScheduledTaskTrigger -AtLogOn -User $user
  $principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Highest
  Register-ScheduledTask -TaskPath $TaskFolder -TaskName $ResumeTask -Action $action -Trigger $trigger -Principal $principal `
    -Description 'Finishes the Olivares AI setup after the restart Windows needed. It removes itself.' | Out-Null
}

function Unregister-OlivaresResume {
  Unregister-ScheduledTask -TaskPath $TaskFolder -TaskName $ResumeTask -Confirm:$false -ErrorAction SilentlyContinue
}

# --- phases -------------------------------------------------------------------------------------

# What WSL 2 needs from Windows. 3010: Windows must restart first (the setup resumes after sign-in).
function Install-OlivaresPlatform {
  Assert-OlivaresMachine
  if (Enable-OlivaresWslPlatform) {
    Register-OlivaresResume
    Write-OlivaresStep 'Windows must restart to finish turning on WSL 2. After you sign in again, the setup continues by itself.'
    return 3010
  }
  Unregister-OlivaresResume
  return 0
}

function Install-Olivares {
  $rc = @(Install-OlivaresPlatform)[-1]
  if ($rc -ne 0) { return $rc }
  $publicUrl = 'https://localhost:8443'
  if ($Lan -eq '1') {
    $hostName = if ($PublicHost) { $PublicHost } else { Get-OlivaresDefaultPublicHost (Get-OlivaresResolvedHostName) $env:COMPUTERNAME }
    $publicUrl = Get-OlivaresPublicUrl $hostName
    $urlWarning = Get-OlivaresPublicUrlWarning $hostName
    if ($urlWarning) { Write-OlivaresStep "warning: $urlWarning" }
  }
  $existed = Test-OlivaresDistribution
  # Never older over newer: data a newer server has used is not handed to an older one.
  $want = (Get-Content -LiteralPath (Join-Path $Payload 'olivares.version') -TotalCount 1).Trim()
  $have = ''
  if ($existed) {
    $q = Invoke-OlivaresRoot @('/usr/bin/dpkg-query', '-W', '--showformat=${Version}', 'olivares')
    if ($q.Code -eq 0) { $have = @($q.Out | ForEach-Object { $_.Trim() } | Where-Object { $_ -match '^\d' })[-1] }
  } elseif ((Test-Path -LiteralPath $KeptDisk) -and (Test-Path -LiteralPath $KeptVersion)) {
    $have = (Get-Content -LiteralPath $KeptVersion -TotalCount 1).Trim()
  }
  if ($have -and (Compare-OlivaresVersion $have $want) -eq 1) {
    Stop-OlivaresSetup "Olivares AI $have is on this PC, newer than this setup's $want. Run the setup of $have or later; nothing was changed."
  }
  $cfg = Join-Path $env:USERPROFILE '.wslconfig'
  $cfgBefore = if (Test-Path -LiteralPath $cfg) { [IO.File]::ReadAllText($cfg) } else { $null }
  $made = $false
  try {
    if ($Lan -eq '1') { Set-OlivaresNetworking; Set-OlivaresFirewall } else { Remove-OlivaresFirewall }
    if ($existed) {
      $mark = Invoke-OlivaresRoot @('/bin/cat', '/etc/olivares/wsl-distribution')
      if ($mark.Code -ne 0) { Stop-OlivaresSetup "a WSL distribution named $OlivaresName exists and was not made by Olivares AI: rename or remove it, then run the setup again" }
      Write-OlivaresStep 'Upgrading the Olivares AI Linux environment in place'
    } else {
      $made = -not (Import-OlivaresDistribution)
    }
    Update-OlivaresPackage
    # The environment's WSL settings are this setup's: rewritten on every install and upgrade.
    Copy-OlivaresIntoDistribution (Join-Path $Payload 'wsl.conf') '/etc/wsl.conf'
    Set-OlivaresServerAddress $publicUrl
    Invoke-OlivaresRoot @('/bin/systemctl', 'enable', 'olivares') | Out-Null
    Invoke-OlivaresWsl @('--terminate', $OlivaresName) | Out-Null
    Register-OlivaresAutostart
    Wait-OlivaresReady
    Set-OlivaresCertificateTrust
  } catch {
    if (-not $existed) {
      # Nothing half-made: what this run added goes again. A distribution this run imported is
      # removed; one reattached from kept data is left registered, so its data is never deleted.
      Write-OlivaresStep 'Undoing what this run changed'
      Unregister-ScheduledTask -TaskPath $TaskFolder -TaskName $KeepTask -Confirm:$false -ErrorAction SilentlyContinue
      if ($made) { Invoke-OlivaresWsl @('--unregister', $OlivaresName) | Out-Null }
      Remove-OlivaresFirewall
      if ($null -eq $cfgBefore) { Remove-Item -LiteralPath $cfg -Force -ErrorAction SilentlyContinue }
      else { [IO.File]::WriteAllText($cfg, $cfgBefore) }
      Remove-Item -LiteralPath "$cfg.before-olivares" -Force -ErrorAction SilentlyContinue
    }
    throw
  }
  $networks = @()
  if ($Lan -eq '1') { $networks = @(Get-NetConnectionProfile -ErrorAction SilentlyContinue) }
  $note = Get-OlivaresPublicNetworkNote $networks
  if ($note) { Write-OlivaresStep $note }
  if ($Lan -eq '1' -and (Test-OlivaresLanNetwork $networks)) {
    Write-OlivaresStep "Olivares AI is installed: $publicUrl/ on this PC and from the LAN"
  } else {
    Write-OlivaresStep "Olivares AI is installed: $publicUrl/ on this PC"
  }
  return 0
}

function Open-OlivaresConsole {
  $envText = ''
  if ((Get-OlivaresWslExe) -and (Test-OlivaresDistribution)) {
    $envText = (Invoke-OlivaresRoot @('/bin/sh', '-c', 'cat /etc/olivares/olivares.env 2>/dev/null || true')).Out -join "`n"
  }
  $cfg = Join-Path $env:USERPROFILE '.wslconfig'
  $wslConfig = if (Test-Path -LiteralPath $cfg) { [IO.File]::ReadAllText($cfg) } else { '' }
  $base = Get-OlivaresConsoleBase $envText $wslConfig
  $url = "$base/"
  try {
    # WSL mirrored networking forwards IPv4 loopback only: ask 127.0.0.1, not localhost (which
    # .NET tries as ::1 first and waits out). The browser falls back from ::1 by itself.
    $info = Invoke-RestMethod -UseBasicParsing -TimeoutSec 10 -Uri 'https://127.0.0.1:8443/v1/server-info'
    if ($info.setup_required -and (Get-OlivaresWslExe) -and (Test-OlivaresDistribution)) {
      $r = Invoke-OlivaresRoot @('/usr/bin/olivares', 'first-boot', '--data-dir=/var/lib/olivares', '--new-token')
      $token = Get-OlivaresMintedToken $r.Out
      $r = $null
      if ($token) { $url = "$base/setup#token=$token" } else { $url = "$base/setup" }
      $token = $null
    }
  } catch {
    # The server may still be starting: the console says so itself.
  }
  # If Firefox is the default browser and was already running before the CA was trusted (for
  # example restored automatically by Windows after the WSL reboot), opening the URL in that stale
  # process can hit SEC_ERROR_UNKNOWN_ISSUER because Firefox reads LocalMachine\Root only at
  # startup. Never close the user's browser without asking: record the step and, in an interactive
  # session, show a notice advising a Firefox restart if a certificate warning appears.
  $tsFile = Join-Path $DataRoot 'trusted-ca.utc'
  if (Test-Path -LiteralPath $tsFile) {
    try {
      $caUtc = [DateTime]::Parse((Get-Content -LiteralPath $tsFile -TotalCount 1).Trim(), $null, [Globalization.DateTimeStyles]::RoundtripKind)
      $uc = Get-ItemProperty -LiteralPath 'HKCU:\Software\Microsoft\Windows\Shell\Associations\UrlAssociations\https\UserChoice' -Name 'ProgId' -ErrorAction SilentlyContinue
      $progId = if ($null -ne $uc -and ($uc.PSObject.Properties.Name -contains 'ProgId')) { [string]$uc.ProgId } else { '' }
      $ffProcs = @(Get-Process -Name 'firefox' -ErrorAction SilentlyContinue)
      $starts = @()
      foreach ($p in $ffProcs) {
        try { $starts += $p.StartTime.ToUniversalTime() } catch {}
      }
      if (Test-OlivaresFirefoxNeedsRestart $progId $starts $caUtc) {
        Write-OlivaresStep "Firefox was already open before this PC trusted the server certificate; restart Firefox and open $base/ if Firefox shows a certificate warning"
        if (-not $Silent -and [Environment]::UserInteractive) {
          try {
            Add-Type -AssemblyName System.Windows.Forms -ErrorAction Stop
            $null = [System.Windows.Forms.MessageBox]::Show(
              "Firefox was already open before this PC trusted the Olivares AI certificate.`r`n`r`nFirefox loads newly trusted certificates only when it restarts. If Firefox shows a certificate warning, close and reopen Firefox, then open $base/.",
              'Olivares AI',
              [System.Windows.Forms.MessageBoxButtons]::OK,
              [System.Windows.Forms.MessageBoxIcon]::Information
            )
          } catch {}
        }
      }
    } catch {}
  }
  # The setup runs elevated; the browser must not. Explorer hands the address to the signed-in
  # user's own default browser, unelevated.
  Start-Process -FilePath "$env:SystemRoot\explorer.exe" -ArgumentList "`"$url`""
  $url = $null
  return 0
}

# The Start menu entry (-Phase Open) runs unelevated, as the signed-in person, and logs in their own
# %LOCALAPPDATA%\Olivares AI. The uninstall runs elevated, maybe by another administrator than that
# person, so the folder goes for every person's profile Windows lists and for the account that runs it.
function Get-OlivaresProfilePaths {
  $list = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList'
  $listed = @(Get-ChildItem -LiteralPath $list -ErrorAction SilentlyContinue |
      ForEach-Object { [pscustomobject]@{ Sid = $_.PSChildName; Path = [string]$_.GetValue('ProfileImagePath') } })
  return @(Select-OlivaresProfilePaths $listed)
}

# The profiles of people: an account of this PC or its domain (S-1-5-21-...) or of Microsoft Entra ID (S-1-12-1-...),
# never a service account's (S-1-5-18, 19, 20) and never Windows' Default, Default User, Public or All Users folder.
function Select-OlivaresProfilePaths([object[]]$Profiles) {
  foreach ($p in $Profiles) {
    if (-not $p.Path -or $p.Sid -notmatch '^S-1-(5-21|12-1)-') { continue }
    $leaf = [regex]::Match($p.Path.TrimEnd([char[]]@('\', '/')), '[^\\/]+$').Value
    if (@('Default', 'Default User', 'Public', 'All Users') -contains $leaf) { continue }
    $p.Path
  }
}

# On Windows the removal holds a handle on each folder from the volume's root down and opens the next one
# relative to it, never following a link (FILE_OPEN_REPARSE_POINT); it decides on the handle it then uses, lists a
# folder from its own handle, and deletes through the handle (FileDispositionInfo). A person can rename a folder of
# their profile, or put a link in its place, while the elevated uninstall runs: nothing reaches it by its name, so no
# such swap redirects the removal (a name checked first and then deleted by name, as Directory.Delete does at each
# level, could be swapped in between). A link inside the folder is removed as the link. C# 5, as Windows PowerShell
# compiles it.
$OlivaresUserDataSource = @'
using System;
using System.Collections.Generic;
using System.ComponentModel;
using System.Runtime.InteropServices;
using Microsoft.Win32.SafeHandles;

public static class OlivaresUserData
{
    const int Synchronize = 0x00100000, DeleteAccess = 0x00010000, ListDirectory = 0x1, Traverse = 0x20;
    const int ReadAttributes = 0x80, WriteAttributes = 0x100, ShareAll = 7, FileOpen = 1;
    const int DirectoryFile = 0x1, SynchronousIo = 0x20, OpenReparsePoint = 0x00200000, CaseInsensitive = 0x40;
    const uint ReadOnly = 0x1, Directory = 0x10, ReparsePoint = 0x400, Normal = 0x80, Settable = 0x2 | 0x4 | 0x20 | 0x100 | 0x1000 | 0x2000;
    const int FileBasicInfo = 0, FileDispositionInfo = 4, FileAttributeTagInfo = 9, FileFullDirectoryInfo = 14, FileFullDirectoryRestartInfo = 15;
    const int NoMoreFiles = 18;
    static readonly int NotFound = unchecked((int)0xC0000034), PathNotFound = unchecked((int)0xC000003A);
    static readonly int AccessDenied = unchecked((int)0xC0000022), NotADirectory = unchecked((int)0xC0000103);

    [StructLayout(LayoutKind.Sequential)]
    struct UnicodeString { public ushort Length; public ushort MaximumLength; public IntPtr Buffer; }
    [StructLayout(LayoutKind.Sequential)]
    struct ObjectAttributes { public int Length; public IntPtr RootDirectory; public IntPtr ObjectName; public int Attributes; public IntPtr SecurityDescriptor; public IntPtr SecurityQualityOfService; }
    [StructLayout(LayoutKind.Sequential)]
    struct IoStatusBlock { public IntPtr Status; public IntPtr Information; }
    [StructLayout(LayoutKind.Sequential)]
    struct AttributeTagInfo { public uint FileAttributes; public uint ReparseTag; }
    [StructLayout(LayoutKind.Sequential)]
    struct BasicInfo { public long CreationTime; public long LastAccessTime; public long LastWriteTime; public long ChangeTime; public uint FileAttributes; public uint Padding; }
    [StructLayout(LayoutKind.Sequential)]
    struct DispositionInfo { [MarshalAs(UnmanagedType.U1)] public bool DeleteFile; }

    [DllImport("ntdll.dll")]
    static extern int NtCreateFile(out SafeFileHandle handle, int access, ref ObjectAttributes attributes, out IoStatusBlock io,
        IntPtr allocationSize, int fileAttributes, int share, int disposition, int options, IntPtr ea, int eaLength);
    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern SafeFileHandle CreateFileW(string name, int access, int share, IntPtr security, int disposition, int flags, IntPtr template);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool GetFileInformationByHandleEx(SafeFileHandle handle, int infoClass, out AttributeTagInfo info, int size);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool GetFileInformationByHandleEx(SafeFileHandle handle, int infoClass, IntPtr buffer, int size);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool SetFileInformationByHandle(SafeFileHandle handle, int infoClass, ref DispositionInfo info, int size);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool SetFileInformationByHandle(SafeFileHandle handle, int infoClass, ref BasicInfo info, int size);

    // Remove removes root\parts[0]\...\parts[n-1] with everything in it, and returns whether nothing is left there.
    // A folder on the way, or the folder itself, that is a link leaves everything in place (false); one that is not
    // there means nothing is (true).
    public static bool Remove(string root, string[] parts)
    {
        List<SafeFileHandle> held = new List<SafeFileHandle>();
        try
        {
            SafeFileHandle folder = CreateFileW(@"\\?\" + root, Traverse | ReadAttributes | Synchronize, ShareAll, IntPtr.Zero, 3,
                0x02000000 | 0x00200000, IntPtr.Zero);
            held.Add(folder);
            if (folder.IsInvalid) throw new Win32Exception(Marshal.GetLastWin32Error());
            for (int i = 0; i < parts.Length; i++)
            {
                int access = Traverse | ReadAttributes | Synchronize;
                if (i == parts.Length - 1) access |= ListDirectory | DeleteAccess | WriteAttributes;
                SafeFileHandle next;
                int status = Open(folder, parts[i], access, DirectoryFile, out next);
                held.Add(next);
                if (status == NotFound || status == PathNotFound) return true;
                if (status == NotADirectory) return false;
                Check(status, parts[i]);
                if ((Attributes(next) & ReparsePoint) != 0) return false;
                folder = next;
            }
            return Empty(folder) && Delete(folder);
        }
        finally
        {
            for (int i = held.Count - 1; i >= 0; i--) held[i].Dispose();
        }
    }

    // Empty deletes what the folder holds, through handles opened relative to the folder's: a folder inside it is
    // emptied first; a link is deleted as the link; a read-only file loses that attribute first.
    static bool Empty(SafeFileHandle folder)
    {
        for (int round = 0; round < 3; round++)
        {
            List<string> names = Names(folder);
            if (names.Count == 0) return true;
            foreach (string name in names)
            {
                SafeFileHandle child;
                int status = Open(folder, name, DeleteAccess | ReadAttributes | WriteAttributes | Synchronize | ListDirectory, 0, out child);
                if (status == AccessDenied)
                {
                    child.Dispose();
                    status = Open(folder, name, DeleteAccess | ReadAttributes | WriteAttributes | Synchronize, 0, out child);
                }
                using (child)
                {
                    if (status == NotFound || status == PathNotFound) continue;
                    Check(status, name);
                    uint attributes = Attributes(child);
                    if ((attributes & Directory) != 0 && (attributes & ReparsePoint) == 0)
                    {
                        if (!Empty(child)) return false;
                    }
                    else if ((attributes & ReadOnly) != 0 && (attributes & Directory) == 0)
                    {
                        BasicInfo basic = new BasicInfo();
                        basic.FileAttributes = (attributes & Settable) == 0 ? Normal : attributes & Settable;
                        SetFileInformationByHandle(child, FileBasicInfo, ref basic, Marshal.SizeOf(typeof(BasicInfo)));
                    }
                    if (!Delete(child)) return false;
                }
            }
        }
        return Names(folder).Count == 0;
    }

    static int Open(SafeFileHandle folder, string name, int access, int options, out SafeFileHandle handle)
    {
        UnicodeString unicode = new UnicodeString();
        unicode.Length = (ushort)(name.Length * 2);
        unicode.MaximumLength = unicode.Length;
        unicode.Buffer = Marshal.StringToHGlobalUni(name);
        IntPtr objectName = Marshal.AllocHGlobal(Marshal.SizeOf(typeof(UnicodeString)));
        bool added = false;
        try
        {
            Marshal.StructureToPtr(unicode, objectName, false);
            folder.DangerousAddRef(ref added);
            ObjectAttributes attributes = new ObjectAttributes();
            attributes.Length = Marshal.SizeOf(typeof(ObjectAttributes));
            attributes.RootDirectory = folder.DangerousGetHandle();
            attributes.ObjectName = objectName;
            attributes.Attributes = CaseInsensitive;
            IoStatusBlock io;
            return NtCreateFile(out handle, access, ref attributes, out io, IntPtr.Zero, 0, ShareAll, FileOpen,
                options | SynchronousIo | OpenReparsePoint, IntPtr.Zero, 0);
        }
        finally
        {
            if (added) folder.DangerousRelease();
            Marshal.FreeHGlobal(objectName);
            Marshal.FreeHGlobal(unicode.Buffer);
        }
    }

    static void Check(int status, string name)
    {
        if (status < 0) throw new InvalidOperationException(name + ": NTSTATUS 0x" + status.ToString("X8"));
    }

    static uint Attributes(SafeFileHandle handle)
    {
        AttributeTagInfo info;
        if (!GetFileInformationByHandleEx(handle, FileAttributeTagInfo, out info, Marshal.SizeOf(typeof(AttributeTagInfo))))
            throw new Win32Exception(Marshal.GetLastWin32Error());
        return info.FileAttributes;
    }

    static bool Delete(SafeFileHandle handle)
    {
        DispositionInfo info = new DispositionInfo();
        info.DeleteFile = true;
        return SetFileInformationByHandle(handle, FileDispositionInfo, ref info, Marshal.SizeOf(typeof(DispositionInfo)));
    }

    static List<string> Names(SafeFileHandle folder)
    {
        List<string> names = new List<string>();
        const int size = 65536;
        IntPtr buffer = Marshal.AllocHGlobal(size);
        try
        {
            int infoClass = FileFullDirectoryRestartInfo;
            while (GetFileInformationByHandleEx(folder, infoClass, buffer, size))
            {
                infoClass = FileFullDirectoryInfo;
                long offset = 0;
                while (true)
                {
                    IntPtr entry = new IntPtr(buffer.ToInt64() + offset);
                    int next = Marshal.ReadInt32(entry, 0);
                    int length = Marshal.ReadInt32(entry, 60);
                    string name = Marshal.PtrToStringUni(new IntPtr(entry.ToInt64() + 68), length / 2);
                    if (name != "." && name != "..") names.Add(name);
                    if (next == 0) break;
                    offset += next;
                }
            }
            int error = Marshal.GetLastWin32Error();
            if (error != NoMoreFiles) throw new Win32Exception(error);
        }
        finally
        {
            Marshal.FreeHGlobal(buffer);
        }
        return names;
    }
}
'@

# Removes the folder at Path with everything in it, and returns whether nothing is left there. Path is made full and
# loses a trailing separator first (with one, a link check would read what the link points to), then every folder from
# the volume's root down is checked: a link anywhere on the way, or in the folder's place, leaves everything (false).
# Windows: the handle-pinned removal above. Elsewhere (the tests of this file, on Linux): the same walk by name, and
# .NET's Directory.Delete, which removes a link as a link.
function Remove-OlivaresUserDataFolder([string]$Path) {
  $full = [IO.Path]::GetFullPath($Path).TrimEnd([char[]]@('\', '/'))
  $root = [IO.Path]::GetPathRoot($full)
  $parts = @($full.Substring($root.Length).Split([char[]]@('\', '/'), [StringSplitOptions]::RemoveEmptyEntries))
  if (-not $root -or $parts.Count -lt 2) { return $false }
  if ([Environment]::OSVersion.Platform -eq [PlatformID]::Win32NT) {
    if (-not ('OlivaresUserData' -as [type])) { Add-Type -TypeDefinition $OlivaresUserDataSource }
    return [OlivaresUserData]::Remove($root, [string[]]$parts)
  }
  $current = $root
  foreach ($part in $parts) {
    $current = Join-Path $current $part
    try { $attributes = [IO.File]::GetAttributes($current) } catch [IO.FileNotFoundException], [IO.DirectoryNotFoundException] { return $true }
    if (($attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) { return $false }
  }
  if (($attributes -band [IO.FileAttributes]::Directory) -eq 0) { return $false }
  [IO.Directory]::Delete($current, $true)
  return -not (Test-Path -LiteralPath $current)
}

# Each person's own Olivares AI folder: of every profile path given, then of the account that runs the uninstall (its
# %LOCALAPPDATA%), each folder once. Returns the folders it had to leave.
function Remove-OlivaresUserData([string[]]$ProfilePaths, [string]$OwnLocalAppData) {
  $folders = @(foreach ($p in $ProfilePaths) { if ($p) { Join-Path (Join-Path (Join-Path $p 'AppData') 'Local') $OlivaresVendor } })
  if ($OwnLocalAppData) { $folders += Join-Path $OwnLocalAppData $OlivaresVendor }
  $seen = @{}
  $left = @()
  foreach ($folder in $folders) {
    $full = [IO.Path]::GetFullPath($folder).TrimEnd([char[]]@('\', '/'))
    if ($seen.ContainsKey($full)) { continue }
    $seen[$full] = $true
    $gone = $false
    try { $gone = Remove-OlivaresUserDataFolder $full } catch { }
    if (-not $gone) { $left += $full }
  }
  return $left
}

function Uninstall-Olivares {
  if (-not (Test-OlivaresAdministrator)) { Stop-OlivaresSetup 'removing Olivares AI needs administrator rights' }
  Unregister-OlivaresResume
  Unregister-ScheduledTask -TaskPath $TaskFolder -TaskName $KeepTask -Confirm:$false -ErrorAction SilentlyContinue
  if ((Get-OlivaresWslExe) -and (Test-OlivaresDistribution)) {
    Invoke-OlivaresWsl @('--terminate', $OlivaresName) | Out-Null
    if ($KeepData) {
      $q = Invoke-OlivaresRoot @('/usr/bin/dpkg-query', '-W', '--showformat=${Version}', 'olivares')
      $keptAt = if ($q.Code -eq 0) { @($q.Out | ForEach-Object { $_.Trim() } | Where-Object { $_ -match '^\d' })[-1] } else { '' }
      Invoke-OlivaresWsl @('--terminate', $OlivaresName) | Out-Null
      $disk = Join-Path $DistroDir 'ext4.vhdx'
      if (Test-Path -LiteralPath $disk) {
        Protect-OlivaresDiskFolder (Split-Path -Parent $KeptDisk)
        Invoke-OlivaresWsl @('--shutdown') | Out-Null
        Move-Item -LiteralPath $disk -Destination $KeptDisk -Force
        # A move keeps the file's old DACL: it takes the Kept data folder's instead.
        $null = & "$env:SystemRoot\System32\icacls.exe" $KeptDisk /reset /C /Q 2>&1
        if ($keptAt) { Set-Content -LiteralPath $KeptVersion -Value $keptAt -Encoding ascii }
        Write-OlivaresStep "Your Olivares AI data is kept in $KeptDisk; installing Olivares AI again reattaches it"
      }
    }
    $r = Invoke-OlivaresWsl @('--unregister', $OlivaresName)
    if ($r.Code -ne 0 -and -not $KeepData) { Stop-OlivaresSetup "WSL could not remove the Olivares AI Linux environment: $($r.Out -join ' ')" }
  }
  Remove-OlivaresFirewall
  Remove-OlivaresCertificateTrust
  # The tasks' folder in Task Scheduler goes too once it is empty.
  try {
    $svc = New-Object -ComObject Schedule.Service
    $svc.Connect()
    $folder = $svc.GetFolder($TaskFolder.TrimEnd('\'))
    if ($folder.GetTasks(1).Count -eq 0 -and $folder.GetFolders(0).Count -eq 0) { $svc.GetFolder('\').DeleteFolder($TaskFolder.Trim('\'), 0) }
  } catch { }
  Remove-Item -LiteralPath $DistroDir -Recurse -Force -ErrorAction SilentlyContinue
  Remove-Item -LiteralPath (Join-Path $DataRoot 'Setup') -Recurse -Force -ErrorAction SilentlyContinue
  if (-not $KeepData) {
    Remove-Item -LiteralPath (Join-Path $DataRoot 'Kept data') -Recurse -Force -ErrorAction SilentlyContinue
    foreach ($left in @(Remove-OlivaresUserData (Get-OlivaresProfilePaths) $env:LOCALAPPDATA)) {
      Write-OlivaresStep "$left is left: it, or a folder on its way, is a link or cannot be removed now; delete it by hand"
    }
  }
  # .wslconfig: the line this setup added goes; the user's own settings stay.
  $cfg = Join-Path $env:USERPROFILE '.wslconfig'
  if (Test-Path -LiteralPath "$cfg.before-olivares") {
    Move-Item -LiteralPath "$cfg.before-olivares" -Destination $cfg -Force
  } elseif ((Test-Path -LiteralPath $cfg) -and ([IO.File]::ReadAllText($cfg) -eq (Get-OlivaresOwnWslConfig))) {
    Remove-Item -LiteralPath $cfg -Force
  }
  Write-OlivaresStep 'Olivares AI is removed. WSL itself stays: other programs may use it.'
  # Everything under ProgramData goes with the data, the logs too: this run's log stays in %TEMP%.
  if (-not $KeepData -and $script:LogPath) {
    Copy-Item -LiteralPath $script:LogPath -Destination (Join-Path $env:TEMP 'OlivaresAI-uninstall.log') -Force -ErrorAction SilentlyContinue
  }
  return 0
}

function Invoke-OlivaresSetup {
  Set-StrictMode -Version 3
  $ErrorActionPreference = 'Stop'
  $ProgressPreference = 'SilentlyContinue'
  if ($Phase -eq 'Open') {
    # The Start menu entry runs unelevated, as the signed-in user: its log is the user's own.
    $logDir = Join-Path $env:LOCALAPPDATA 'Olivares AI\Logs'
  } else {
    try { Initialize-OlivaresDataRoot } catch {
      # The folder of the logs is the one refused: this message goes to LOG= or to %TEMP%.
      $msg = [string]$_.Exception.Message
      Write-Host $msg
      $to = if ($LogFile) { $LogFile } else { Join-Path $env:TEMP 'OlivaresAI-setup.log' }
      Add-Content -LiteralPath $to -Value ('{0:u}  {1}' -f (Get-Date).ToUniversalTime(), $msg) -Encoding UTF8 -ErrorAction SilentlyContinue
      return 1
    }
    $logDir = Join-Path $DataRoot 'Logs'
  }
  New-Item -ItemType Directory -Force -Path $logDir | Out-Null
  $script:LogPath = if ($LogFile) { $LogFile } else { Join-Path $logDir ('setup-{0:yyyyMMdd-HHmmss}-{1}.log' -f (Get-Date), $Phase.ToLowerInvariant()) }
  try {
    # Only a phase's last value is its exit code: anything a cmdlet let through comes before it.
    $rc = switch ($Phase) {
      'Check' { Assert-OlivaresMachine; 0 }
      'Platform' { Install-OlivaresPlatform }
      'Install' { Install-Olivares }
      'Open' { Open-OlivaresConsole }
      'Uninstall' { Uninstall-Olivares }
    }
    return [int](@($rc)[-1])
  } catch {
    Write-OlivaresStep ([string]$_.Exception.Message)
    Write-OlivaresStep "The setup log: $script:LogPath"
    return 1
  }
}

# scripts/test-windows-installer.ps1 loads the functions above without running anything.
if ($env:OLIVARES_SETUP_LIBRARY -ne '1') { exit (Invoke-OlivaresSetup) }
