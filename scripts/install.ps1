# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Olivares AI on Windows, in one command. There is no native Windows build: this puts the
# Linux build in its own WSL 2 distribution, named Olivares, makes it start with Windows,
# makes it reachable from the LAN and opens the console in the browser.
#
# In PowerShell opened with "Run as administrator", at this PC's desktop, signed in as the Windows
# user who will own it (the first line lets Windows PowerShell 5.1 speak TLS 1.2, which the site needs):
#   [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
#   irm https://olivares.ai/olivares/install.ps1 | iex
# With options:
#   & ([scriptblock]::Create((irm https://olivares.ai/olivares/install.ps1))) -Version 1.0.0 -Network PortProxy
#
# What it trusts and checks:
#   - The Debian base is Microsoft's Debian WSL image, downloaded from the address in Microsoft's
#     WSL distribution manifest and refused unless its SHA-256 equals the manifest's.
#   - Olivares AI is the release's own .deb, installed by packaging/wsl/provision.sh inside the
#     distribution: cosign checks checksums.txt against the release workflow's identity and the
#     package must match its row there, exactly as scripts/install.sh checks a release.
#   - Every step stops at the first failure with its cause. Running it again is safe: it keeps the
#     distribution and its data, installs a newer release over the old one and rewrites the settings.
[CmdletBinding()]
param(
  # The release, MAJOR.MINOR.PATCH. Empty: the latest release.
  [string]$Version = '',
  # Mirrored: WSL mirrored networking (Windows 11 22H2 and later) plus a Hyper-V firewall rule.
  # PortProxy: a Windows port proxy to the distribution's NAT address, refreshed at each start.
  # None: this PC only (https://localhost:8443).
  [ValidateSet('Mirrored', 'PortProxy', 'None')][string]$Network = 'Mirrored',
  # The name or address other machines type. Empty: this PC's full name as Windows resolves it.
  # Passkeys need a DNS name; an explicit IP address works for password sign-in only.
  [string]$PublicHost = '',
  [ValidatePattern('^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$')][string]$Name = 'Olivares',
  [string]$Dir = '',
  [switch]$NoAutostart,
  [switch]$NoBrowser,
  [switch]$Silent,
  [switch]$Uninstall,
  [switch]$KeepData
)

$OlivaresRepo = 'olivaresai/olivares'
# The variables scripts/install.sh and the recipe read to install a candidate release: where it is
# published, where cosign comes from, and the identity cosign verifies its checksums against. The
# recipe runs inside WSL, which sees none of the Windows environment, so each one that is set here
# is passed to it (Get-OlivaresRecipeEnv); the signature is checked as on Linux, against that identity.
$OlivaresRecipeVariables = @('OLIVARES_GITHUB_URL', 'OLIVARES_COSIGN_RELEASE_URL', 'OLIVARES_CERT_IDENTITY', 'OLIVARES_CERT_OIDC_ISSUER')
$OlivaresPorts = @(8443, 8444)
$WslManifestUrl = 'https://raw.githubusercontent.com/microsoft/WSL/master/distributions/DistributionInfo.json'
# WSL's Hyper-V VM creator id, from Microsoft's WSL networking documentation.
$WslVmCreatorId = '{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}'

function Stop-OlivaresInstall([string]$Cause) {
  throw "olivares install: $Cause"
}

function Write-OlivaresStep([string]$Message) {
  Write-Host "==> $Message"
}

# The command prefix that gives the recipe the candidate-origin variables set in $Environment
# (the Windows environment): /usr/bin/env and NAME=value for each, or nothing when none is set.
# A value on two lines, or an address that is not https, stops the install before anything changes.
function Get-OlivaresRecipeEnv([System.Collections.IDictionary]$Environment) {
  $pairs = @()
  foreach ($name in $OlivaresRecipeVariables) {
    $value = [string]$Environment[$name]
    if (-not $value) { continue }
    if ($value -match '[\r\n]') { Stop-OlivaresInstall "$name must be one line" }
    if ($name -like '*_URL' -and $value -notmatch '^https://[^\s/?#]+(/[^\s?#]*)?$') {
      Stop-OlivaresInstall "$name must be an https address: '$value'"
    }
    $pairs += "$name=$value"
  }
  if ($pairs.Count -eq 0) { return @() }
  return @('/usr/bin/env') + $pairs
}

# Where the latest release is asked for: GitHub's releases/latest redirect by default (no API
# call), or OLIVARES_GITHUB_API_URL when explicitly set, as in scripts/install.sh.
function Get-OlivaresLatestReleaseUrl([System.Collections.IDictionary]$Environment) {
  $api = [string]$Environment['OLIVARES_GITHUB_API_URL']
  if ($api) {
    if ($api -notmatch '^https://[^\s/?#]+(/[^\s?#]*)?$') { Stop-OlivaresInstall "OLIVARES_GITHUB_API_URL must be an https address: '$api'" }
    return "$($api.TrimEnd('/'))/repos/$OlivaresRepo/releases/latest"
  }
  $github = [string]$Environment['OLIVARES_GITHUB_URL']
  if (-not $github) { $github = 'https://github.com' }
  if ($github -notmatch '^https://[^\s/?#]+(/[^\s?#]*)?$') { Stop-OlivaresInstall "OLIVARES_GITHUB_URL must be an https address: '$github'" }
  return "$($github.TrimEnd('/'))/$OlivaresRepo/releases/latest"
}

# Extract a release tag from a /releases/tag/<tag> redirect target, or '' if absent.
function Get-OlivaresReleaseTagFromUrl([string]$Url) {
  if (-not $Url) { return '' }
  $clean = ($Url.Trim() -replace '[?#].*$', '').TrimEnd('/')
  $m = [regex]::Match($clean, '/releases/tag/([^/]+)$')
  if (-not $m.Success) { return '' }
  return $m.Groups[1].Value
}

# Resolve the latest release: honor OLIVARES_GITHUB_API_URL when set, otherwise follow the
# releases/latest redirect (without the GitHub API). $Curl and $ApiFetch stand in for tests.
function Resolve-OlivaresLatestVersion([System.Collections.IDictionary]$Environment, [string]$Curl = 'curl.exe', [scriptblock]$ApiFetch = $null) {
  $latestUrl = Get-OlivaresLatestReleaseUrl $Environment
  if ([string]$Environment['OLIVARES_GITHUB_API_URL']) {
    $tag = ''
    try {
      $resp = if ($ApiFetch) { & $ApiFetch $latestUrl } else { Invoke-RestMethod -UseBasicParsing $latestUrl }
      if ($resp -and $resp.PSObject.Properties.Name -contains 'tag_name') { $tag = [string]$resp.tag_name }
    } catch {
      $tag = ''
    }
    if (-not $tag) {
      Stop-OlivaresInstall "could not resolve the latest release from $latestUrl; pass -Version MAJOR.MINOR.PATCH"
    }
    return $tag
  }
  $curlCmd = Get-Command $Curl -ErrorAction SilentlyContinue
  if (-not $curlCmd) {
    Stop-OlivaresInstall "could not resolve the latest release from $latestUrl; pass -Version MAJOR.MINOR.PATCH"
  }
  $prevPref = $ErrorActionPreference
  $ErrorActionPreference = 'Continue'
  $code = 1
  $lines = @()
  try {
    $lines = @(& $Curl -fsSLI --proto '=https' --tlsv1.2 --max-redirs 5 $latestUrl 2>&1)
    $exitVar = Get-Variable -Name LASTEXITCODE -ErrorAction SilentlyContinue
    if ($null -ne $exitVar -and $null -ne $exitVar.Value) { $code = [int]$exitVar.Value }
  } catch {
    $code = 1
  } finally {
    $ErrorActionPreference = $prevPref
  }
  if ($code -ne 0) {
    Stop-OlivaresInstall "could not resolve the latest release from $latestUrl; pass -Version MAJOR.MINOR.PATCH"
  }
  $target = ''
  foreach ($line in $lines) {
    $m = [regex]::Match([string]$line, '(?i)^\s*location:\s*(\S+)')
    if ($m.Success) { $target = $m.Groups[1].Value }
  }
  $tag = Get-OlivaresReleaseTagFromUrl $target
  if (-not $tag) {
    Stop-OlivaresInstall "could not resolve the latest release from $latestUrl; pass -Version MAJOR.MINOR.PATCH"
  }
  return $tag
}

# A release is its bare MAJOR.MINOR.PATCH tag, from 1.0.0 on.
function Test-OlivaresVersion([string]$Value) {
  return [bool]($Value -match '^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$')
}

# The Debian image of Microsoft's WSL manifest for this architecture: @{ Url; Sha256 }.
function Get-OlivaresDebianImage([string]$ManifestJson, [string]$Arch) {
  $manifest = $ManifestJson | ConvertFrom-Json
  $key = switch ($Arch) { 'amd64' { 'Amd64Url' } 'arm64' { 'Arm64Url' } default { $null } }
  if (-not $key) { Stop-OlivaresInstall "no Olivares AI build for this processor ($Arch): amd64 and arm64 only" }
  $debian = $null
  if ($manifest.PSObject.Properties.Name -contains 'ModernDistributions' -and
      $manifest.ModernDistributions.PSObject.Properties.Name -contains 'Debian') {
    $debian = @($manifest.ModernDistributions.Debian) | Where-Object { $_.Name -eq 'Debian' } | Select-Object -First 1
  }
  if (-not $debian -or -not ($debian.PSObject.Properties.Name -contains $key)) {
    Stop-OlivaresInstall "Microsoft's WSL manifest has no Debian image for $Arch ($WslManifestUrl)"
  }
  $url = [string]$debian.$key.Url
  $sha = ([string]$debian.$key.Sha256).ToLowerInvariant() -replace '^0x', ''
  if ($url -notmatch '^https://') { Stop-OlivaresInstall "the Debian image address in Microsoft's WSL manifest is not https: $url" }
  if ($sha -notmatch '^[0-9a-f]{64}$') { Stop-OlivaresInstall "Microsoft's WSL manifest has no valid SHA-256 for the Debian image" }
  return @{ Url = $url; Sha256 = $sha }
}

# Download the Debian image to $File and refuse it unless its SHA-256 is the manifest's. With curl.exe
# (Windows 10 1803 and later), not Invoke-WebRequest: the image's host answers Windows PowerShell with a
# proof-of-work HTML page, so the hash never matched. $Curl stands in for curl.exe in the self-test.
function Save-OlivaresDebianImage([hashtable]$Image, [string]$File, [string]$Curl = 'curl.exe') {
  & $Curl -fsSL --proto '=https' --tlsv1.2 -o $File $Image.Url
  if ($LASTEXITCODE -ne 0) { Stop-OlivaresInstall "could not download the Debian image ($($Image.Url)): curl exit code $LASTEXITCODE" }
  $got = (Get-FileHash $File -Algorithm SHA256).Hash.ToLowerInvariant()
  if ($got -ne $Image.Sha256) { Stop-OlivaresInstall "the Debian image does not match the SHA-256 in Microsoft's manifest (want $($Image.Sha256), got $got)" }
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

# .wslconfig with hostAddressLoopback=true in [experimental]: in mirrored networking it is what lets this PC
# reach the distribution at its own name, the address OLIVARES_PUBLIC_URL declares and the passkeys belong to.
# Returns @{ Text; Changed; Conflict }: a value the user set is never overwritten.
function Set-OlivaresHostLoopback([string]$Text) {
  if ($null -eq $Text) { $Text = '' }
  $existing = [regex]::Match($Text, '(?im)^[ \t]*hostAddressLoopback[ \t]*=[ \t]*([^\s#;]+)')
  if ($existing.Success) {
    if ($existing.Groups[1].Value -ieq 'true') { return @{ Text = $Text; Changed = $false; Conflict = '' } }
    return @{ Text = $Text; Changed = $false; Conflict = $existing.Groups[1].Value }
  }
  $section = [regex]'(?im)^[ \t]*\[experimental\][ \t]*(?=\r?$)'
  if ($section.IsMatch($Text)) {
    $new = $section.Replace($Text, "[experimental]`r`nhostAddressLoopback=true", 1)
  } else {
    $prefix = $Text.TrimEnd()
    if ($prefix) { $prefix += "`r`n`r`n" }
    $new = $prefix + "[experimental]`r`nhostAddressLoopback=true`r`n"
  }
  return @{ Text = $new; Changed = $true; Conflict = '' }
}

# The address this PC opens: the one OLIVARES_PUBLIC_URL declares, so a passkey made here is one for every
# machine. Localhost only when it is that address (-Network None), or when the user keeps hostAddressLoopback
# off and this PC cannot reach its own name.
function Get-OlivaresConsoleUrl([string]$Network, [string]$PublicUrl, [string]$LoopbackConflict) {
  if ($Network -eq 'Mirrored' -and $LoopbackConflict) { return 'https://localhost:8443' }
  return $PublicUrl
}

# True for an IPv4 or IPv6 literal address (passkeys require a DNS name, never an IP address).
function Test-OlivaresIPAddress([string]$HostName) {
  if (-not $HostName) { return $false }
  if ($HostName -match '^(\d{1,3}\.){3}\d{1,3}$' -or $HostName -match ':') {
    $parsed = $null
    return [System.Net.IPAddress]::TryParse($HostName, [ref]$parsed)
  }
  return $false
}

# Default host name for OLIVARES_PUBLIC_URL: this PC's full name as Windows resolves it, or its mDNS
# name (<name>.local) when that name is a single label or only qualified by localdomain, as the Server
# image and the packages declare theirs. Refuses an empty name, localhost and IP literals: passkeys need a DNS name.
function Get-OlivaresDefaultPublicHost([string]$ResolvedName) {
  $candidate = if ($null -ne $ResolvedName) { $ResolvedName.Trim().TrimEnd('.').ToLowerInvariant() } else { '' }
  $parts = $candidate.Split('.', 2)
  if (-not $candidate -or $parts[0] -eq 'localhost' -or (Test-OlivaresIPAddress $candidate) -or $candidate -notmatch '^[A-Za-z0-9.-]+$') {
    Stop-OlivaresInstall 'this PC has no DNS name: give it one, or run again with -PublicHost <name> (passkeys need a DNS name)'
  }
  if ($parts.Count -lt 2 -or -not $parts[1] -or $parts[1] -match '^localdomain\d*$') { return "$($parts[0]).local" }
  return $candidate
}

# Warning when the caller explicitly passes an IP address to -PublicHost.
function Get-OlivaresPublicUrlWarning([string]$HostName) {
  if (Test-OlivaresIPAddress $HostName) {
    return "-PublicHost '$HostName' is an IP address: password sign-in works, and passkeys do not (passkeys need a DNS name)"
  }
  return ''
}

# The console's address for other machines, as OLIVARES_PUBLIC_URL takes it.
function Get-OlivaresPublicUrl([string]$HostName) {
  if ($HostName -notmatch '^[A-Za-z0-9.-]+$') { Stop-OlivaresInstall "-PublicHost must be a host name or IPv4 address: '$HostName'" }
  return "https://${HostName}:8443"
}

# Why `wsl --install` failed, from what was measured: wsl.exe's own answer, then the next step. A
# session that is not at the desktop (session 0: OpenSSH, WinRM, a service) cannot install WSL,
# whatever the firmware says. The firmware is named only when Windows reports both that no
# hypervisor runs and that the firmware has virtualization off ($null: not measured, never a cause).
function Get-OlivaresWslInstallFailure([string]$WslAnswer, [bool]$Desktop, $HypervisorPresent, $FirmwareEnabled) {
  $answer = (($WslAnswer -replace "`0", '') -split '\r?\n' | ForEach-Object { $_.Trim() } | Where-Object { $_ }) -join ' '
  $cause = 'wsl --install --no-distribution failed'
  if ($answer) { $cause += " (wsl.exe: $answer)" }
  if (-not $Desktop) {
    return "${cause}: this PowerShell is not at this PC's desktop (a remote or service session, such as OpenSSH or WinRM), and WSL installs only from there. Sign in at this PC's desktop, open PowerShell with ""Run as administrator"" and run the command again"
  }
  if ($HypervisorPresent -eq $false -and $FirmwareEnabled -eq $false) {
    return "${cause}: virtualization is turned off in this PC's firmware. Turn it on in the UEFI/BIOS setup (Intel VT-x or AMD SVM) and run the command again"
  }
  return "${cause}: fix what wsl.exe says above, then run the command again"
}

# Whether the distribution named -Name is this command's own: the recipe marks it before anything
# that can fail, and one imported into this command's own folder is ours even if the import was the
# last thing that worked (BasePath is WSL's record of where it lives).
function Test-OlivaresOwned([bool]$HasMarker, [string]$BasePath, [string]$Location) {
  if ($HasMarker) { return $true }
  if (-not $BasePath -or -not $Location) { return $false }
  $norm = { param($p) ($p -replace '^\\\\\?\\', '').TrimEnd('\', '/') }
  return [string]::Equals((& $norm $BasePath), (& $norm $Location), [StringComparison]::OrdinalIgnoreCase)
}

# Validate the WSL distribution name before using it in paths or recursive deletes.
function Assert-OlivaresName([string]$DistroName) {
  if (-not $DistroName -or $DistroName -eq '.' -or $DistroName -eq '..' -or $DistroName -match '[/\\]' -or $DistroName -notmatch '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$') {
    Stop-OlivaresInstall "-Name must start with a letter or digit and contain only letters, digits, '.', '_', or '-' (1-64 chars): '$DistroName'"
  }
}

# Per-distro kept-data directory and disk path so uninstalls never overwrite another distro's disk.
function Get-OlivaresKeptDirPath([string]$OlivaresDir, [string]$DistroName) {
  Assert-OlivaresName $DistroName
  return (Join-Path (Join-Path $OlivaresDir 'Kept data') $DistroName)
}

function Get-OlivaresKeptDiskPath([string]$OlivaresDir, [string]$DistroName) {
  return (Join-Path (Get-OlivaresKeptDirPath $OlivaresDir $DistroName) 'ext4.vhdx')
}

# Move a distribution's ext4.vhdx into its kept-data slot without overwriting an existing backup.
function Move-OlivaresKeptDisk([string]$SourceDisk, [string]$DestDisk) {
  if (-not $SourceDisk -or -not (Test-Path -LiteralPath $SourceDisk)) {
    Stop-OlivaresInstall "cannot keep data: disk not found at '$SourceDisk' (refusing to unregister)"
  }
  if (Test-Path -LiteralPath $DestDisk) {
    Stop-OlivaresInstall "kept data already exists at ${DestDisk}: remove or move it before running -Uninstall -KeepData"
  }
  $destDir = Split-Path -Parent $DestDisk
  New-Item -ItemType Directory -Force -Path $destDir | Out-Null
  Move-Item -LiteralPath $SourceDisk -Destination $DestDisk
}

# Fail closed before deleting a distribution folder if any .vhdx still exists inside it.
function Assert-OlivaresNoVhdx([string]$DirPath) {
  if (-not $DirPath -or -not (Test-Path -LiteralPath $DirPath)) { return }
  $remaining = @(Get-ChildItem -LiteralPath $DirPath -Recurse -Filter '*.vhdx' -File -ErrorAction SilentlyContinue)
  if ($remaining.Count -gt 0) {
    Stop-OlivaresInstall "refusing to delete $DirPath because it still contains a virtual disk ($($remaining[0].FullName))"
  }
}

# The .wslconfig text produced by applying this command's mirrored-mode transform to $BeforeText.
function Get-OlivaresExpectedWslConfig([string]$BeforeText) {
  $mode = Set-OlivaresMirroredMode $BeforeText
  $loopback = Set-OlivaresHostLoopback $mode.Text
  return $loopback.Text
}

# The .wslconfig this command writes when the user had none: removed again on uninstall.
function Get-OlivaresOwnWslConfig {
  return (Get-OlivaresExpectedWslConfig '')
}

# Restore .wslconfig from backup only if it still equals our exact transform of the backup.
function Restore-OlivaresWslConfig([string]$ConfigPath) {
  $backup = "$ConfigPath.before-olivares"
  if (Test-Path -LiteralPath $backup) {
    $beforeText = [IO.File]::ReadAllText($backup)
    $expected = Get-OlivaresExpectedWslConfig $beforeText
    if ((Test-Path -LiteralPath $ConfigPath) -and ([IO.File]::ReadAllText($ConfigPath) -eq $expected)) {
      Move-Item -LiteralPath $backup -Destination $ConfigPath -Force
      return 'restored'
    }
    Write-OlivaresStep "leaving $ConfigPath untouched because it changed after install (backup kept at $backup)"
    return 'kept'
  } elseif ((Test-Path -LiteralPath $ConfigPath) -and ([IO.File]::ReadAllText($ConfigPath) -eq (Get-OlivaresOwnWslConfig))) {
    Remove-Item -LiteralPath $ConfigPath -Force
    return 'removed'
  }
  return 'unchanged'
}

# Validate flag combinations before touching the machine.
function Assert-OlivaresOptions([bool]$UninstallMode, [bool]$KeepDataFlag) {
  if ($KeepDataFlag -and -not $UninstallMode) {
    Stop-OlivaresInstall '-KeepData can only be used with -Uninstall'
  }
}

# Whether to open the console in the browser at the end of an install.
function Test-OlivaresOpenBrowser([bool]$NoBrowserFlag, [bool]$SilentFlag) {
  return (-not $NoBrowserFlag) -and (-not $SilentFlag)
}

# Where the server listens: loopback only for -Network None, every interface for the LAN modes.
function Get-OlivaresListenMode([string]$NetworkMode) {
  if ($NetworkMode -eq 'None') { return 'local' }
  return 'all'
}

# packaging/wsl/provision.sh, embedded byte for byte so this one file is the whole command.
# scripts/test-wsl-install.sh fails when this copy and the file differ.
$OlivaresProvision = @'
#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The recipe that turns a fresh Debian WSL 2 distribution into a ready Olivares AI server.
# scripts/install.ps1 imports Microsoft's Debian image (checked against the SHA-256 in
# Microsoft's distribution manifest) and runs this file in it as root. A copy of this file
# is embedded in scripts/install.ps1; scripts/test-wsl-install.sh fails when they differ.
#
# It installs the release's own Debian package, verified the way scripts/install.sh verifies
# a release: cosign checks checksums.txt against the release workflow's identity, and the
# package must match its one row in that signed file. It never installs anything unverified
# and it is safe to run again: the same version is not downloaded twice, a newer one is
# installed over the old one with apt, and the address and WSL settings are rewritten.
set -eu

REPO="olivaresai/olivares"
GITHUB="${OLIVARES_GITHUB_URL:-https://github.com}"
GITHUB="${GITHUB%/}"
# By default cosign binds the certificate identity to the exact release workflow and tag requested.
# OLIVARES_CERT_IDENTITY overrides that (e.g. for candidate rehearsals): a leading '^' selects
# --certificate-identity-regexp; any other value selects exact --certificate-identity.
CERT_IDENTITY_OVERRIDE="${OLIVARES_CERT_IDENTITY:-}"
CERT_OIDC_ISSUER="${OLIVARES_CERT_OIDC_ISSUER:-https://token.actions.githubusercontent.com}"
# The same cosign and the same digests as scripts/install.sh (scripts/check-release-installer.sh
# keeps them equal to scripts/assert-cosign-binary.sh).
COSIGN_VERSION='v2.6.4'
COSIGN_RELEASE="${OLIVARES_COSIGN_RELEASE_URL:-https://github.com/sigstore/cosign/releases/download}"
cosign_digest() { # cosign_digest <os> <arch> -> pinned SHA-256 of cosign-<os>-<arch>
  case "$1-$2" in
    linux-amd64) printf '%s' 309779b0c4e409186b0a80daba99041fe2cf65a920ce645013901df6211895a9 ;;
    linux-arm64) printf '%s' df408e5418129306fed7349ec46e27be0445d05c5127c07f435e9a566af67593 ;;
    *) return 1 ;;
  esac
}
# Tests point this at a scratch tree; on a real distribution it is the root.
ROOT="${OLIVARES_WSL_ROOT:-}"

err() { printf 'olivares wsl: error: %s\n' "$*" >&2; exit 1; }
say() { printf 'olivares wsl: %s\n' "$*"; }

# Compare two release versions [EPOCH:]MAJOR.MINOR[.PATCH][~rc.N|-rc.N][-DEB_REV]
# (Debian order: epoch first, then upstream version with a candidate before its release).
# Prints -1, 0, or 1; exits non-zero if either does not match the scheme.
compare_version() {
  awk -v a="$1" -v b="$2" '
    function parse(v, out,    epoch, rc, base, n, parts) {
      gsub(/^[ \t]+|[ \t]+$/, "", v)
      epoch = 0
      if (v ~ /^[0-9]+:/) {
        epoch = v
        sub(/:.*$/, "", epoch)
        epoch = epoch + 0
        sub(/^[0-9]+:/, "", v)
      }
      if (v ~ /-[0-9A-Za-z.+~]+$/ && v !~ /-rc\.[0-9]+$/) {
        sub(/-[^-]+$/, "", v)
      }
      if (v !~ /^[0-9]+\.[0-9]+(\.[0-9]+)?([~-]rc\.[0-9]+)?$/) return 0
      rc = 2147483647
      base = v
      if (v ~ /[~-]rc\.[0-9]+$/) {
        sub(/^.*[~-]rc\./, "", v)
        rc = v + 0
        sub(/[~-]rc\.[0-9]+$/, "", base)
      }
      n = split(base, parts, ".")
      out[1] = epoch
      out[2] = parts[1] + 0
      out[3] = parts[2] + 0
      out[4] = (n >= 3 ? parts[3] + 0 : 0)
      out[5] = rc
      return 1
    }
    BEGIN {
      if (!parse(a, ka) || !parse(b, kb)) exit 2
      for (i = 1; i <= 5; i++) {
        if (ka[i] < kb[i]) { print -1; exit 0 }
        if (ka[i] > kb[i]) { print 1; exit 0 }
      }
      print 0
    }
  '
}

version=""
public_url=""
listen=all
while [ "$#" -gt 0 ]; do
  case "$1" in
    --version) [ "$#" -ge 2 ] || err "--version needs a value"; version="$2"; shift 2 ;;
    --public-url) [ "$#" -ge 2 ] || err "--public-url needs a value"; public_url="$2"; shift 2 ;;
    --listen) [ "$#" -ge 2 ] || err "--listen needs a value"; listen="$2"; shift 2 ;;
    *) err "unknown argument: $1" ;;
  esac
done
printf '%s\n' "$version" | grep -Eq '^(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' || err "--version must be a release, MAJOR.MINOR.PATCH: '$version'"
# A bare https origin, as OLIVARES_PUBLIC_URL requires: no path, query or credentials.
printf '%s\n' "$public_url" | grep -Eq '^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?$' ||
  err "--public-url must be https://<host>[:port] with nothing after it: '$public_url'"
case "$listen" in local|all) ;; *) err "--listen must be local or all: '$listen'" ;; esac
[ "$(id -u)" = 0 ] || err "run as root (install.ps1 runs it with wsl -u root)"

# Mark the distribution as Olivares AI's before anything that can fail, so that install.ps1
# recognises its own half-made distribution on the next run. The version replaces "pending" at the end.
marker="$ROOT/etc/olivares/wsl-distribution"
mkdir -p "$ROOT/etc/olivares"
[ -s "$marker" ] || printf 'pending\n' >"$marker"

arch="$(dpkg --print-architecture)" || err "dpkg is missing: this is not a Debian distribution"
case "$arch" in
  amd64|arm64) ;;
  *) err "no Olivares AI package for architecture $arch (amd64 and arm64 only)" ;;
esac
deb="olivares_${version}_linux_${arch}.deb"

installed="$(dpkg-query -W -f='${Version}' olivares 2>/dev/null || true)"
if [ "$installed" = "$version" ]; then
  say "olivares $version is already installed: not downloading it again"
else
  if [ -n "$installed" ]; then
    cmp_rc="$(compare_version "$installed" "$version")" ||
      err "cannot compare installed olivares version '$installed' with requested '$version': refusing to proceed"
    if [ "$cmp_rc" = "1" ]; then
      err "installed olivares $installed is newer than requested $version: refusing downgrade (install $installed or newer)"
    fi
    say "upgrading olivares $installed -> $version (data preserved)"
  fi
  say "installing the system packages the server needs (systemd, curl, CA certificates)"
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -q >/dev/null || err "apt-get update failed: is the network up inside WSL?"
  apt-get install -y -q --no-install-recommends ca-certificates curl jq systemd systemd-sysv dbus >/dev/null ||
    err "apt-get could not install systemd, curl and ca-certificates"

  tmp="$(mktemp -d)" || err "cannot create a temporary directory"
  trap 'rm -rf "$tmp"' EXIT HUP INT TERM
  # Fetch the same asset through the release API if the GitHub download endpoint fails.
  # Explicit mirrors remain authoritative. Both routes feed the same verification steps.
  dl() { # direct URL, destination, repository, tag, asset name
    curl -fsSL --proto '=https' --tlsv1.2 -o "$2" "$1" && return 0
    [ "$1" = "https://github.com/$3/releases/download/$4/$5" ] || err "download failed: $1"
    api="https://api.github.com/repos/$3/releases"
    curl -fsSL --proto '=https' --tlsv1.2 -o "$tmp/release.json" "$api/tags/$4" || err "download failed: $1"
    asset_id=$(jq -er --arg name "$5" '[.assets[] | select(.name == $name)] |
      if length == 1 then .[0].id else empty end | numbers | select(. > 0 and . == floor)' "$tmp/release.json") ||
      err "release API did not identify one asset: $5"
    curl -fsSL --proto '=https' --tlsv1.2 -H 'Accept: application/octet-stream' \
      -o "$2" "$api/assets/$asset_id" || err "download failed: $1"
  }

  cosign_bin="${OLIVARES_COSIGN:-}"
  if [ -z "$cosign_bin" ] && command -v cosign >/dev/null 2>&1; then cosign_bin="$(command -v cosign)"; fi
  if [ -z "$cosign_bin" ]; then
    want="$(cosign_digest linux "$arch")"
    dl "$COSIGN_RELEASE/$COSIGN_VERSION/cosign-linux-$arch" "$tmp/cosign" sigstore/cosign "$COSIGN_VERSION" "cosign-linux-$arch"
    got="$(sha256sum "$tmp/cosign" | awk '{print tolower($1)}')"
    [ "$want" = "$got" ] || err "the downloaded cosign does not match its pinned SHA-256 (want $want, got $got)"
    chmod 0755 "$tmp/cosign"
    cosign_bin="$tmp/cosign"
  fi

  base="$GITHUB/$REPO/releases/download/$version"
  say "downloading the signed checksums of release $version"
  for f in checksums.txt checksums.txt.sig checksums.txt.pem; do dl "$base/$f" "$tmp/$f" "$REPO" "$version" "$f"; done
  say "verifying the release identity and the signed checksums"
  if [ -n "$CERT_IDENTITY_OVERRIDE" ]; then
    case "$CERT_IDENTITY_OVERRIDE" in
      ^*) cert_id_flag='--certificate-identity-regexp'; cert_id_value="$CERT_IDENTITY_OVERRIDE" ;;
      *) cert_id_flag='--certificate-identity'; cert_id_value="$CERT_IDENTITY_OVERRIDE" ;;
    esac
  else
    cert_id_flag='--certificate-identity'
    cert_id_value="https://github.com/$REPO/.github/workflows/release.yml@refs/tags/$version"
  fi
  "$cosign_bin" verify-blob \
    --certificate "$tmp/checksums.txt.pem" \
    --signature "$tmp/checksums.txt.sig" \
    "$cert_id_flag" "$cert_id_value" \
    --certificate-oidc-issuer "$CERT_OIDC_ISSUER" \
    "$tmp/checksums.txt" >/dev/null 2>&1 ||
    err "checksums.txt of release $version is not signed by the release workflow: nothing was installed"
  say "downloading $deb"
  dl "$base/$deb" "$tmp/$deb" "$REPO" "$version" "$deb"
  if ! want="$(awk -v name="$deb" '
    $2 == name && length($1) == 64 && $1 !~ /[^0-9a-fA-F]/ { count++; value=tolower($1) }
    END { if (count == 1) print value; else exit 1 }
  ' "$tmp/checksums.txt")"; then
    err "the signed checksums.txt must list exactly one SHA-256 for $deb: nothing was installed"
  fi
  got="$(sha256sum "$tmp/$deb" | awk '{print tolower($1)}')"
  [ "$want" = "$got" ] || err "$deb does not match the signed checksums.txt (signed $want, got $got): nothing was installed"

  say "installing $deb"
  apt-get install -y -q "$tmp/$deb" >/dev/null || err "apt-get could not install $deb"
fi

# The address other machines type: it goes into the first-boot certificate.
env_file="$ROOT/etc/olivares/olivares.env"
if [ ! -f "$env_file" ]; then
  : >"$env_file"
  chmod 0640 "$env_file"
fi
if grep -q '^OLIVARES_PUBLIC_URL=' "$env_file"; then
  sed -i "s|^OLIVARES_PUBLIC_URL=.*|OLIVARES_PUBLIC_URL=$public_url|" "$env_file"
else
  printf 'OLIVARES_PUBLIC_URL=%s\n' "$public_url" >>"$env_file"
fi

# Where the server listens. "local" (install.ps1 -Network None) restricts both listeners to loopback
# with the env file's documented OLIVARES_EXTRA_ARGS flags; "all" removes exactly those flags again.
# Any other flag in OLIVARES_EXTRA_ARGS is the user's and is kept.
local_flags='--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444'
# The env file may hold credentials: the rewrite goes through a 0600 file beside it (mktemp), which is removed
# on every exit, and is copied back over the original so that the file keeps its own mode and owner.
tmp_env="$(mktemp "$env_file.XXXXXX")" || err "cannot create a temporary file beside $env_file"
trap 'rm -f "$tmp_env"; [ -z "${tmp:-}" ] || rm -rf "$tmp"' EXIT HUP INT TERM
awk -v mode="$listen" -v flags="$local_flags" '
  function trim(v) { gsub(/^[ \t]+|[ \t]+$/, "", v); gsub(/[ \t]+/, " ", v); return v }
  function emit(v) { v = trim(v); if (v == "") print "OLIVARES_EXTRA_ARGS="; else print "OLIVARES_EXTRA_ARGS=\"" v "\"" }
  /^OLIVARES_EXTRA_ARGS=/ {
    seen = 1
    v = substr($0, 21)
    if (v ~ /^".*"$/ || v ~ /^\047.*\047$/) v = substr(v, 2, length(v) - 2)
    had = index(v, flags) > 0
    if (had) { i = index(v, flags); v = substr(v, 1, i - 1) substr(v, i + length(flags)) }
    if (mode == "local") emit(v " " flags)
    else if (had) emit(v)
    else print
    next
  }
  { print }
  END { if (!seen && mode == "local") emit(flags) }
' "$env_file" >"$tmp_env" || err "could not rewrite $env_file"
cat "$tmp_env" >"$env_file" || err "could not write $env_file"
rm -f "$tmp_env"

# This distribution belongs to Olivares AI alone. systemd runs the service; Windows drives are
# not mounted and Windows programs cannot be started from inside, so a session confined here
# cannot reach the user's Windows files or leave Linux through interop.
cat >"$ROOT/etc/wsl.conf" <<'EOF'
# Written by Olivares AI (packaging/wsl/provision.sh). Run it again rather than editing this file.
[boot]
systemd=true

[automount]
enabled=false
mountFsTab=false

[interop]
enabled=false
appendWindowsPath=false

[user]
default=root
EOF
printf '%s\n' "$version" >"$marker"

systemctl enable olivares >/dev/null 2>&1 || err "systemctl could not enable the olivares service"
if [ -d "$ROOT/run/systemd/system" ]; then
  systemctl restart olivares || err "the olivares service did not start: journalctl -u olivares -n 100"
  say "olivares $version is running; address for other machines: $public_url"
else
  say "olivares $version is installed; it starts when the distribution restarts with systemd"
fi
'@

# A native command whose output is not wanted, judged by its exit code alone. Windows PowerShell 5.1
# turns redirected stderr into errors, which would stop the script under ErrorActionPreference Stop.
function Invoke-OlivaresQuiet([string]$Exe, [string[]]$Arguments) {
  $ErrorActionPreference = 'Continue'
  & $Exe @Arguments *> $null
  return $LASTEXITCODE
}

# A native command shown as it runs, and kept: @{ Code; Text }. inbox wsl.exe writes UTF-16, so its NULs go.
function Invoke-OlivaresShown([string]$Exe, [string[]]$Arguments) {
  $ErrorActionPreference = 'Continue'
  $lines = @(& $Exe @Arguments 2>&1 | ForEach-Object { $line = ([string]$_) -replace "`0", ''; Write-Host $line; $line })
  return @{ Code = $LASTEXITCODE; Text = ($lines -join "`n") }
}

function Get-OlivaresDistributions {
  $ErrorActionPreference = 'Continue'
  $out = & wsl.exe --list --quiet 2>$null
  if ($LASTEXITCODE -ne 0) { return @() }
  return @($out | ForEach-Object { ($_ -replace "`0", '').Trim() } | Where-Object { $_ })
}

function Install-Olivares {
  Set-StrictMode -Version 3
  $ErrorActionPreference = 'Stop'
  $ProgressPreference = 'SilentlyContinue'
  $env:WSL_UTF8 = '1'
  # Windows PowerShell 5.1 keeps .NET's old default, TLS 1.0, unless told otherwise, and GitHub's
  # hosts answer only TLS 1.2 and later: a download there would end in "the connection was closed".
  [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

  # --- 1. this machine ------------------------------------------------------------------
  if ([Environment]::OSVersion.Platform -ne 'Win32NT') { Stop-OlivaresInstall 'this command is for Windows; on Linux use install.sh (see INSTALL.md)' }
  $me = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
  if (-not $me.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Stop-OlivaresInstall 'open PowerShell with "Run as administrator", signed in as the user who will own Olivares AI, and run the command again'
  }
  $arch = switch ($env:PROCESSOR_ARCHITECTURE) { 'AMD64' { 'amd64' } 'ARM64' { 'arm64' } default { $env:PROCESSOR_ARCHITECTURE } }
  $build = [Environment]::OSVersion.Version.Build
  if ($build -lt 19041) { Stop-OlivaresInstall "WSL 2 needs Windows 10 version 2004 (build 19041) or later; this is build $build" }
  if ($Network -eq 'Mirrored' -and $build -lt 22621) {
    Stop-OlivaresInstall "mirrored networking needs Windows 11 22H2 (build 22621) or later; this is build $build. Run again with -Network PortProxy"
  }
  Assert-OlivaresName $Name
  $olivaresDir = if ($Dir) { $Dir } else { Join-Path $env:LOCALAPPDATA 'Olivares' }
  $release = $Version
  if (-not $release) {
    $release = Resolve-OlivaresLatestVersion ([Environment]::GetEnvironmentVariables())
  }
  if (-not (Test-OlivaresVersion $release)) { Stop-OlivaresInstall "the release must be MAJOR.MINOR.PATCH, for example 1.0.0: '$release'" }
  $recipeEnv = @(Get-OlivaresRecipeEnv ([Environment]::GetEnvironmentVariables()))
  if ($recipeEnv.Count -gt 0) {
    Write-OlivaresStep "installing the release from the origin and signing identity set in $($recipeEnv[1..($recipeEnv.Count - 1)] -replace '=.*$' -join ', ')"
  }
  $loopbackConflict = ''
  if ($Network -eq 'None') {
    $publicUrl = 'https://localhost:8443'
  } else {
    $lanHost = $PublicHost
    if (-not $lanHost) {
      $resolvedName = ''
      try { $resolvedName = [string][System.Net.Dns]::GetHostEntry('').HostName } catch { $resolvedName = '' }
      $lanHost = Get-OlivaresDefaultPublicHost $resolvedName
    }
    $publicUrl = Get-OlivaresPublicUrl $lanHost
    $urlWarning = Get-OlivaresPublicUrlWarning $lanHost
    if ($urlWarning) { Write-OlivaresStep "warning: $urlWarning" }
  }
  Write-OlivaresStep "Olivares AI $release in WSL 2 (distribution $Name, network $Network, address $publicUrl)"

  # --- 2. WSL itself --------------------------------------------------------------------
  if ((Invoke-OlivaresQuiet wsl.exe @('--version')) -ne 0) {
    Write-OlivaresStep 'installing WSL'
    $wsl = Invoke-OlivaresShown wsl.exe @('--install', '--no-distribution')
    if ($wsl.Code -ne 0) {
      $desktop = [Environment]::UserInteractive -and (Get-Process -Id $PID).SessionId -ne 0
      $hypervisor = $null; $firmware = $null
      try {
        $hypervisor = (Get-CimInstance Win32_ComputerSystem).HypervisorPresent
        $firmware = @(Get-CimInstance Win32_Processor)[0].VirtualizationFirmwareEnabled
      } catch { $hypervisor = $null; $firmware = $null }
      Stop-OlivaresInstall (Get-OlivaresWslInstallFailure $wsl.Text $desktop $hypervisor $firmware)
    }
    Write-Host 'WSL is installed. Restart Windows, then run the same command again.'
    return
  }

  # --- 3. networking before anything runs (a change restarts every WSL distribution) ---
  # What an earlier run in another mode opened is closed first, so -Network None leaves nothing open.
  $task = "Olivares AI ($Name)"
  if ($Network -ne 'Mirrored' -and (Get-Command Get-NetFirewallHyperVRule -ErrorAction SilentlyContinue)) {
    Get-NetFirewallHyperVRule -Name 'Olivares-AI' -ErrorAction SilentlyContinue | Remove-NetFirewallHyperVRule
  }
  if ($Network -ne 'PortProxy') {
    $proxyTask = Get-ScheduledTask -TaskName "$task port proxy" -ErrorAction SilentlyContinue
    $proxyRule = Get-NetFirewallRule -DisplayName 'Olivares AI (WSL 2 port proxy)' -ErrorAction SilentlyContinue
    if ($proxyTask -or $proxyRule) {
      if ($proxyTask) { Unregister-ScheduledTask -TaskName "$task port proxy" -Confirm:$false }
      if ($proxyRule) { $proxyRule | Remove-NetFirewallRule }
      foreach ($p in $OlivaresPorts) {
        Invoke-OlivaresQuiet netsh.exe @('interface', 'portproxy', 'delete', 'v4tov4', 'listenaddress=0.0.0.0', "listenport=$p") | Out-Null
      }
    }
  }
  if ($Network -eq 'Mirrored') {
    $cfg = Join-Path $env:USERPROFILE '.wslconfig'
    $text = if (Test-Path $cfg) { [IO.File]::ReadAllText($cfg) } else { '' }
    $mode = Set-OlivaresMirroredMode $text
    if ($mode.Conflict) {
      Stop-OlivaresInstall ".wslconfig already sets networkingMode=$($mode.Conflict) for every WSL distribution. Change it yourself, or run again with -Network PortProxy"
    }
    $loopback = Set-OlivaresHostLoopback $mode.Text
    $loopbackConflict = $loopback.Conflict
    if ($loopbackConflict) {
      Write-OlivaresStep "warning: .wslconfig sets hostAddressLoopback=$loopbackConflict, so this PC opens https://localhost:8443 and passkeys made there do not work at $publicUrl. Set it to true, or run again with -Network PortProxy"
    }
    if ($mode.Changed -or $loopback.Changed) {
      if (Test-Path $cfg) { Copy-Item $cfg "$cfg.before-olivares" -Force }
      [IO.File]::WriteAllText($cfg, $loopback.Text)
      Write-OlivaresStep 'mirrored networking and host address loopback set in .wslconfig; restarting WSL (this stops every running WSL distribution)'
      & wsl.exe --shutdown
    }
    if (-not (Get-Command New-NetFirewallHyperVRule -ErrorAction SilentlyContinue)) {
      Stop-OlivaresInstall 'this Windows has no Hyper-V firewall cmdlets, which mirrored networking needs: update WSL and Windows, or run again with -Network PortProxy'
    }
    Get-NetFirewallHyperVRule -Name 'Olivares-AI' -ErrorAction SilentlyContinue | Remove-NetFirewallHyperVRule
    New-NetFirewallHyperVRule -Name 'Olivares-AI' -DisplayName 'Olivares AI (WSL 2) 8443-8444' -Direction Inbound `
      -VMCreatorId $WslVmCreatorId -Protocol TCP -LocalPorts $OlivaresPorts -Action Allow | Out-Null
  }

  # --- 4. the distribution: Microsoft's Debian, checked, imported once ---------------------
  $tmp = Join-Path ([IO.Path]::GetTempPath()) ('olivares-' + [guid]::NewGuid())
  New-Item -ItemType Directory -Path $tmp | Out-Null
  try {
    if ((Get-OlivaresDistributions) -contains $Name) {
      $hasMarker = (Invoke-OlivaresQuiet wsl.exe @('-d', $Name, '-u', 'root', '--exec', '/bin/cat', '/etc/olivares/wsl-distribution')) -eq 0
      $basePath = @(Get-ChildItem 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Lxss' -ErrorAction SilentlyContinue |
        Get-ItemProperty | Where-Object { $_.PSObject.Properties.Name -contains 'DistributionName' -and $_.DistributionName -eq $Name } |
        ForEach-Object { [string]$_.BasePath }) | Select-Object -First 1
      if (-not (Test-OlivaresOwned $hasMarker $basePath (Join-Path $olivaresDir $Name))) {
        Stop-OlivaresInstall "a WSL distribution named $Name exists and was not made by this command: run again with -Name <another name>"
      }
      Write-OlivaresStep "distribution $Name exists: keeping it and its data"
    } else {
      $location = Join-Path $olivaresDir $Name
      $keptDisk = Get-OlivaresKeptDiskPath $olivaresDir $Name
      if (Test-Path -LiteralPath $keptDisk) {
        Write-OlivaresStep 'reattaching the Olivares AI data kept by the earlier uninstall'
        New-Item -ItemType Directory -Force -Path $location | Out-Null
        $disk = Join-Path $location 'ext4.vhdx'
        Move-Item -LiteralPath $keptDisk -Destination $disk -Force
        & wsl.exe --import-in-place $Name $disk
        if ($LASTEXITCODE -ne 0) {
          Move-Item -LiteralPath $disk -Destination $keptDisk -Force
          Stop-OlivaresInstall "wsl --import-in-place of $Name failed (see the message above)"
        }
      } else {
        $image = Get-OlivaresDebianImage (Invoke-WebRequest -UseBasicParsing $WslManifestUrl).Content $arch
        $file = Join-Path $tmp 'debian.tar.gz'
        Write-OlivaresStep "downloading Microsoft's Debian WSL image"
        Save-OlivaresDebianImage $image $file
        New-Item -ItemType Directory -Force -Path $location | Out-Null
        & wsl.exe --import $Name $location $file --version 2
        if ($LASTEXITCODE -ne 0) { Stop-OlivaresInstall "wsl --import of $Name failed (see the message above)" }
      }
    }

    # --- 5. the recipe, inside the distribution, as root --------------------------------
    $recipe = ($OlivaresProvision -replace "`r", '')
    $b64 = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($recipe))
    & wsl.exe -d $Name -u root --exec /bin/sh -c "echo $b64 | base64 -d > /root/olivares-provision.sh"
    if ($LASTEXITCODE -ne 0) { Stop-OlivaresInstall "could not copy the recipe into $Name" }
    $listen = Get-OlivaresListenMode $Network
    & wsl.exe (@('-d', $Name, '-u', 'root', '--exec') + $recipeEnv + @('/bin/sh', '/root/olivares-provision.sh',
      '--version', $release, '--public-url', $publicUrl, '--listen', $listen))
    if ($LASTEXITCODE -ne 0) { Stop-OlivaresInstall "the recipe failed inside $Name (its cause is printed above); nothing unverified was installed" }
  } finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
  }
  # Restart the distribution so /etc/wsl.conf (systemd, no Windows drives, no interop) applies.
  & wsl.exe --terminate $Name | Out-Null

  # --- 6. LAN reach through a port proxy, when asked --------------------------------------
  $user = "$env:USERDOMAIN\$env:USERNAME"
  if ($Network -eq 'PortProxy') {
    $proxy = Join-Path $olivaresDir 'portproxy.ps1'
    New-Item -ItemType Directory -Force -Path $olivaresDir | Out-Null
    Set-Content -Path $proxy -Encoding ascii -Value @"
`$env:WSL_UTF8 = '1'
`$ip = @((wsl.exe -d $Name --exec hostname -I) -split '\s+' | Where-Object { `$_ -match '^[0-9]+\.' })[0]
if (-not `$ip) { exit 1 }
foreach (`$p in 8443, 8444) {
  netsh interface portproxy delete v4tov4 listenaddress=0.0.0.0 listenport=`$p | Out-Null
  netsh interface portproxy add v4tov4 listenaddress=0.0.0.0 listenport=`$p connectaddress=`$ip connectport=`$p | Out-Null
}
"@
    Get-NetFirewallRule -DisplayName 'Olivares AI (WSL 2 port proxy)' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
    New-NetFirewallRule -DisplayName 'Olivares AI (WSL 2 port proxy)' -Direction Inbound -Protocol TCP `
      -LocalPort $OlivaresPorts -Action Allow -Profile Domain, Private | Out-Null
  }

  # --- 7. start with Windows ---------------------------------------------------------------
  # A WSL 2 distribution runs while a process holds it; this task holds it from boot, before sign-in.
  $keep = New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\wsl.exe" -Argument "-d $Name --exec /bin/sleep infinity"
  if ($NoAutostart) {
    Start-Process "$env:SystemRoot\System32\wsl.exe" -ArgumentList "-d $Name --exec /bin/sleep infinity" -WindowStyle Hidden
  } else {
    $settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries `
      -DontStopIfGoingOnBatteries -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1) -MultipleInstances IgnoreNew
    Register-ScheduledTask -TaskName $task -Force -Action $keep -Settings $settings -Trigger (New-ScheduledTaskTrigger -AtStartup) `
      -Principal (New-ScheduledTaskPrincipal -UserId $user -LogonType S4U -RunLevel Limited) | Out-Null
    Start-ScheduledTask -TaskName $task
    if ($Network -eq 'PortProxy') {
      $trigger = New-ScheduledTaskTrigger -AtStartup
      $trigger.Delay = 'PT45S'
      Register-ScheduledTask -TaskName "$task port proxy" -Force -Trigger $trigger `
        -Action (New-ScheduledTaskAction -Execute 'powershell.exe' -Argument "-NoProfile -ExecutionPolicy Bypass -File `"$proxy`"") `
        -Principal (New-ScheduledTaskPrincipal -UserId $user -LogonType S4U -RunLevel Highest) | Out-Null
    }
  }

  # --- 8. ready, setup token, browser --------------------------------------------------------
  Write-OlivaresStep 'waiting for the server (the first start takes up to a few minutes)'
  $deadline = (Get-Date).AddMinutes(5)
  do {
    Start-Sleep -Seconds 5
    $ready = (Invoke-OlivaresQuiet wsl.exe @('-d', $Name, '-u', 'root', '--exec', 'olivares', 'readyz',
        '--server=https://127.0.0.1:8443', '--ca-cert=/var/lib/olivares/public/tls.crt', '--timeout=3s')) -eq 0
  } until ($ready -or (Get-Date) -gt $deadline)
  if (-not $ready) { Stop-OlivaresInstall "the server did not report ready in 5 minutes: wsl -d $Name -u root -- journalctl -u olivares -n 100" }
  if ($Network -eq 'PortProxy') {
    & powershell.exe -NoProfile -ExecutionPolicy Bypass -File $proxy
    if ($LASTEXITCODE -ne 0) { Stop-OlivaresInstall "the port proxy could not find the address of $Name" }
  }
  # The journal never shows the one-time setup token: root mints it here, on this terminal.
  & wsl.exe -d $Name -u root --exec olivares first-boot --data-dir=/var/lib/olivares --new-token
  $consoleUrl = Get-OlivaresConsoleUrl $Network $publicUrl $loopbackConflict
  if ($consoleUrl -eq $publicUrl) {
    Write-OlivaresStep "console, on this PC and from other machines: $publicUrl/ (CA page: $publicUrl/trust)"
  } else {
    Write-OlivaresStep "console on this PC: $consoleUrl/ (password sign-in)   from other machines: $publicUrl/ (CA page: $publicUrl/trust)"
  }
  Write-OlivaresStep "manage it: wsl -d $Name -u root -- systemctl status olivares   remove it: rerun with -Uninstall (add -KeepData to keep server data)"
  if (Test-OlivaresOpenBrowser $NoBrowser $Silent) { Start-Process $consoleUrl }
}

function Uninstall-Olivares {
  Set-StrictMode -Version 3
  $ErrorActionPreference = 'Stop'
  $ProgressPreference = 'SilentlyContinue'
  $env:WSL_UTF8 = '1'

  if ([Environment]::OSVersion.Platform -ne 'Win32NT') { Stop-OlivaresInstall 'this command is for Windows; on Linux use install.sh (see INSTALL.md)' }
  $me = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
  if (-not $me.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Stop-OlivaresInstall 'removing Olivares AI needs administrator rights: open PowerShell with "Run as administrator" and run the command again'
  }
  Assert-OlivaresName $Name
  $olivaresDir = if ($Dir) { $Dir } else { Join-Path $env:LOCALAPPDATA 'Olivares' }
  $location = Join-Path $olivaresDir $Name
  $keptRoot = Join-Path $olivaresDir 'Kept data'
  $keptDir = Get-OlivaresKeptDirPath $olivaresDir $Name
  $keptDisk = Get-OlivaresKeptDiskPath $olivaresDir $Name
  $task = "Olivares AI ($Name)"

  Write-OlivaresStep "removing Olivares AI (distribution $Name, keep data: $([bool]$KeepData))"
  Unregister-ScheduledTask -TaskName $task -Confirm:$false -ErrorAction SilentlyContinue
  Unregister-ScheduledTask -TaskName "$task port proxy" -Confirm:$false -ErrorAction SilentlyContinue

  if (Get-Command Get-NetFirewallHyperVRule -ErrorAction SilentlyContinue) {
    Get-NetFirewallHyperVRule -Name 'Olivares-AI' -ErrorAction SilentlyContinue | Remove-NetFirewallHyperVRule
  }
  Get-NetFirewallRule -DisplayName 'Olivares AI (WSL 2 port proxy)' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
  foreach ($p in $OlivaresPorts) {
    Invoke-OlivaresQuiet netsh.exe @('interface', 'portproxy', 'delete', 'v4tov4', 'listenaddress=0.0.0.0', "listenport=$p") | Out-Null
  }

  if ((Invoke-OlivaresQuiet wsl.exe @('--version')) -eq 0 -and (Get-OlivaresDistributions) -contains $Name) {
    $hasMarker = (Invoke-OlivaresQuiet wsl.exe @('-d', $Name, '-u', 'root', '--exec', '/bin/cat', '/etc/olivares/wsl-distribution')) -eq 0
    $basePath = @(Get-ChildItem 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Lxss' -ErrorAction SilentlyContinue |
      Get-ItemProperty | Where-Object { $_.PSObject.Properties.Name -contains 'DistributionName' -and $_.DistributionName -eq $Name } |
      ForEach-Object { [string]$_.BasePath }) | Select-Object -First 1
    if (-not (Test-OlivaresOwned $hasMarker $basePath $location)) {
      Stop-OlivaresInstall "a WSL distribution named $Name exists and was not made by this command: refusing to remove it"
    }
    Invoke-OlivaresQuiet wsl.exe @('--terminate', $Name) | Out-Null
    if ($KeepData) {
      $disk = Join-Path $location 'ext4.vhdx'
      if (-not (Test-Path -LiteralPath $disk) -and $basePath) {
        $normBase = ($basePath -replace '^\\\\\?\\', '').TrimEnd('\', '/')
        $disk = Join-Path $normBase 'ext4.vhdx'
      }
      if (Test-Path -LiteralPath $disk) {
        if (Test-Path -LiteralPath $keptDisk) {
          Stop-OlivaresInstall "kept data already exists at ${keptDisk}: remove or move it before running -Uninstall -KeepData for $Name"
        }
        Invoke-OlivaresQuiet wsl.exe @('--shutdown') | Out-Null
        Move-OlivaresKeptDisk $disk $keptDisk
        Write-OlivaresStep "your Olivares AI data is kept in $keptDisk; running install.ps1 again reattaches it"
      } else {
        Stop-OlivaresInstall "cannot keep data for ${Name}: ext4.vhdx was not found in $location (refusing to unregister $Name)"
      }
    }
    $r = Invoke-OlivaresShown wsl.exe @('--unregister', $Name)
    if ($r.Code -ne 0 -and -not $KeepData) {
      Stop-OlivaresInstall "wsl --unregister of $Name failed: $($r.Text)"
    }
  }

  Remove-Item -LiteralPath (Join-Path $olivaresDir 'portproxy.ps1') -Force -ErrorAction SilentlyContinue
  Assert-OlivaresNoVhdx $location
  Remove-Item -LiteralPath $location -Recurse -Force -ErrorAction SilentlyContinue
  if (-not $KeepData) {
    Remove-Item -LiteralPath $keptDir -Recurse -Force -ErrorAction SilentlyContinue
    if ((Test-Path -LiteralPath $keptRoot) -and @(Get-ChildItem -LiteralPath $keptRoot -Force -ErrorAction SilentlyContinue).Count -eq 0) {
      Remove-Item -LiteralPath $keptRoot -Force -ErrorAction SilentlyContinue
    }
    if ((Test-Path -LiteralPath $olivaresDir) -and @(Get-ChildItem -LiteralPath $olivaresDir -Force -ErrorAction SilentlyContinue).Count -eq 0) {
      Remove-Item -LiteralPath $olivaresDir -Force -ErrorAction SilentlyContinue
    }
  }

  $cfg = Join-Path $env:USERPROFILE '.wslconfig'
  Restore-OlivaresWslConfig $cfg | Out-Null

  Write-OlivaresStep 'Olivares AI is removed. WSL itself stays: other programs may use it.'
}

# scripts/test-install-ps1.ps1 loads the functions above without running anything.
if ($env:OLIVARES_INSTALL_PS1_LIBRARY -ne '1') {
  Assert-OlivaresOptions $Uninstall $KeepData
  if ($Uninstall) { Uninstall-Olivares } else { Install-Olivares }
}
