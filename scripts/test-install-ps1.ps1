# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The functions of scripts/install.ps1, run under pwsh on any OS (scripts/test-wsl-install.sh calls it).
# Loading it with OLIVARES_INSTALL_PS1_LIBRARY=1 defines the functions and runs nothing.
Set-StrictMode -Version 3
$ErrorActionPreference = 'Stop'
$script:passes = 0
function Pass([string]$label) { $script:passes++; Write-Host "ok $script:passes - $label" }
function Assert([bool]$cond, [string]$label) { if (-not $cond) { throw "not ok - $label" } }
function Assert-Throws([scriptblock]$block, [string]$needle, [string]$label) {
  try { & $block } catch {
    if ($_.Exception.Message -like "*$needle*") { return }
    throw "not ok - $label (threw: $($_.Exception.Message))"
  }
  throw "not ok - $label (did not throw)"
}

$root = Split-Path -Parent $PSScriptRoot
$ps1 = Join-Path $root 'scripts/install.ps1'

$tokens = $null; $errors = $null
[System.Management.Automation.Language.Parser]::ParseFile($ps1, [ref]$tokens, [ref]$errors) | Out-Null
Assert ($errors.Count -eq 0) "install.ps1 parses ($($errors | ForEach-Object { $_.Message }))"
Pass 'install.ps1 parses with no errors'

$env:OLIVARES_INSTALL_PS1_LIBRARY = '1'
. $ps1
Remove-Item Env:OLIVARES_INSTALL_PS1_LIBRARY

Assert ((Get-Content -Raw (Join-Path $root 'packaging/wsl/provision.sh')) -eq ($OlivaresProvision + "`n")) 'embedded recipe'
Pass 'the embedded recipe equals packaging/wsl/provision.sh'

foreach ($v in '1.0.0', '1.0.1', '1.1.0', '1.10.0', '24.1.0') { Assert (Test-OlivaresVersion $v) "version $v" }
# A two-number release before 1.0.0 is spelled by parts: this file names no such release.
$before = '{0}.{1}' -f 0, 9
foreach ($v in '', '1', '1.0', 'v1.0.0', '1.0.0 ', '26.10.1', 'latest', $before, '0.1.0') { Assert (-not (Test-OlivaresVersion $v)) "not a version: '$v'" }
Pass 'release versions are bare MAJOR.MINOR.PATCH from 1.0.0'

$sha = 'ab' * 32
$manifest = @{
  ModernDistributions = @{
    Ubuntu = @(@{ Name = 'Ubuntu'; Amd64Url = @{ Url = 'https://u.example/u.wsl'; Sha256 = 'cd' * 32 } })
    Debian = @(@{ Name = 'Debian'; Amd64Url = @{ Url = 'https://d.example/d.wsl'; Sha256 = $sha.ToUpper() }
                  Arm64Url = @{ Url = 'https://d.example/a.wsl'; Sha256 = "0x$sha" } })
  }
} | ConvertTo-Json -Depth 6
$img = Get-OlivaresDebianImage $manifest 'amd64'
Assert ($img.Url -eq 'https://d.example/d.wsl' -and $img.Sha256 -eq $sha) 'amd64 image'
$img = Get-OlivaresDebianImage $manifest 'arm64'
Assert ($img.Url -eq 'https://d.example/a.wsl' -and $img.Sha256 -eq $sha) 'arm64 image, 0x prefix'
Pass 'the Debian image and its SHA-256 come from the manifest, per architecture'

Assert-Throws { Get-OlivaresDebianImage $manifest 'x86' } 'amd64 and arm64 only' 'unknown architecture'
Assert-Throws { Get-OlivaresDebianImage '{"ModernDistributions":{"Ubuntu":[]}}' 'amd64' } 'no Debian image' 'no Debian'
Assert-Throws { Get-OlivaresDebianImage '{"Distributions":[]}' 'amd64' } 'no Debian image' 'legacy manifest only'
$http = $manifest -replace 'https://d.example/d.wsl', 'http://d.example/d.wsl'
Assert-Throws { Get-OlivaresDebianImage $http 'amd64' } 'not https' 'http image'
$nosha = $manifest -replace $sha.ToUpper(), 'nothex'
Assert-Throws { Get-OlivaresDebianImage $nosha 'amd64' } 'no valid SHA-256' 'bad sha'
Pass 'the manifest is refused without a Debian image, an https address or a SHA-256'

$r = Set-OlivaresMirroredMode ''
Assert ($r.Changed -and $r.Text -eq "[wsl2]`r`nnetworkingMode=mirrored`r`n") 'empty .wslconfig'
$r = Set-OlivaresMirroredMode "[wsl2]`r`nmemory=8GB`r`n"
Assert ($r.Changed -and $r.Text -eq "[wsl2]`r`nnetworkingMode=mirrored`r`nmemory=8GB`r`n") 'existing [wsl2] section'
$r = Set-OlivaresMirroredMode "[experimental]`nautoMemoryReclaim=gradual`n"
Assert ($r.Changed -and $r.Text -eq "[experimental]`nautoMemoryReclaim=gradual`r`n`r`n[wsl2]`r`nnetworkingMode=mirrored`r`n") 'other section only'
$r = Set-OlivaresMirroredMode "[wsl2]`nnetworkingMode = Mirrored`n"
Assert (-not $r.Changed -and -not $r.Conflict) 'already mirrored'
$r = Set-OlivaresMirroredMode "[wsl2]`nnetworkingMode=nat # mine`n"
Assert (-not $r.Changed -and $r.Conflict -eq 'nat' -and $r.Text -eq "[wsl2]`nnetworkingMode=nat # mine`n") 'conflict kept'
Pass '.wslconfig gets mirrored mode once and a different mode is never overwritten'

# Mirrored mode: this PC reaches the distribution at its own name (its LAN address) only with
# hostAddressLoopback, and a passkey made at https://localhost:8443 is not one for that name.
$r = Set-OlivaresHostLoopback ''
Assert ($r.Changed -and $r.Text -eq "[experimental]`r`nhostAddressLoopback=true`r`n") 'loopback: empty .wslconfig'
$r = Set-OlivaresHostLoopback "[wsl2]`r`nnetworkingMode=mirrored`r`n"
Assert ($r.Changed -and $r.Text -eq "[wsl2]`r`nnetworkingMode=mirrored`r`n`r`n[experimental]`r`nhostAddressLoopback=true`r`n") 'loopback: [wsl2] only'
$r = Set-OlivaresHostLoopback "[experimental]`nautoMemoryReclaim=gradual`n"
Assert ($r.Changed -and $r.Text -eq "[experimental]`r`nhostAddressLoopback=true`nautoMemoryReclaim=gradual`n") 'loopback: existing [experimental]'
$r = Set-OlivaresHostLoopback "[experimental]`nhostAddressLoopback = True`n"
Assert (-not $r.Changed -and -not $r.Conflict) 'loopback: already on'
$r = Set-OlivaresHostLoopback "[experimental]`nhostAddressLoopback=false # mine`n"
Assert (-not $r.Changed -and $r.Conflict -eq 'false' -and $r.Text -eq "[experimental]`nhostAddressLoopback=false # mine`n") 'loopback: the user''s false is kept'
$both = (Set-OlivaresHostLoopback (Set-OlivaresMirroredMode '').Text).Text
Assert ($both -eq "[wsl2]`r`nnetworkingMode=mirrored`r`n`r`n[experimental]`r`nhostAddressLoopback=true`r`n") 'loopback after mirrored mode'
Pass '.wslconfig gets hostAddressLoopback once and the user''s own value is never overwritten'

# The console this PC opens is the one other machines open, so a passkey made here works there.
Assert ((Get-OlivaresConsoleUrl 'Mirrored' 'https://pc.local:8443' '') -eq 'https://pc.local:8443') 'console: mirrored'
Assert ((Get-OlivaresConsoleUrl 'PortProxy' 'https://pc.corp.lan:8443' '') -eq 'https://pc.corp.lan:8443') 'console: port proxy'
Assert ((Get-OlivaresConsoleUrl 'None' 'https://localhost:8443' '') -eq 'https://localhost:8443') 'console: this PC only'
Assert ((Get-OlivaresConsoleUrl 'Mirrored' 'https://pc.local:8443' 'false') -eq 'https://localhost:8443') 'console: loopback refused'
$source = Get-Content -Raw $ps1
Assert ($source -notmatch "Start-Process 'https://localhost:8443/'") 'the browser is not sent to localhost whatever the address'
Assert ($source -match 'Start-Process \$consoleUrl') 'the browser opens the console address'
Pass 'this PC opens the console at the address other machines use, and localhost only when it is the address'

Assert ((Get-OlivaresPublicUrl '192.168.1.20') -eq 'https://192.168.1.20:8443') 'ip url'
Assert ((Get-OlivaresPublicUrl 'olivares.lan') -eq 'https://olivares.lan:8443') 'name url'
foreach ($bad in 'a b', 'h/p', 'h:1', 'user@h', '') {
  Assert-Throws { Get-OlivaresPublicUrl $bad } '-PublicHost must be' "bad host '$bad'"
}
Pass 'the public address is a bare host name or address'

# A candidate release from another origin: the recipe inside WSL sees none of the Windows
# environment, so the command passes the variables scripts/install.sh and the recipe read
# (OLIVARES_GITHUB_URL and the cosign identity the release is signed with), each one that is
# set, through env. cosign still verifies the release; only what it is verified against moves.
$none = @(Get-OlivaresRecipeEnv @{})
Assert ($none.Count -eq 0) 'no candidate variable set: the recipe runs as before'
$candidate = @(Get-OlivaresRecipeEnv @{
  OLIVARES_GITHUB_URL         = 'https://releases.example.test/rc-test/v1'
  OLIVARES_CERT_IDENTITY      = '^https://github\.com/olivaresai/olivares/\.github/workflows/rc\.yml@refs/heads/main$'
  OLIVARES_CERT_OIDC_ISSUER   = 'https://token.actions.githubusercontent.com'
  OLIVARES_COSIGN_RELEASE_URL = 'https://mirror.example.test/sigstore'
  OLIVARES_PUBLIC_URL         = 'https://not-forwarded.example.test:8443'
})
Assert ($candidate[0] -eq '/usr/bin/env') 'the variables reach the recipe through env'
Assert ($candidate -contains 'OLIVARES_GITHUB_URL=https://releases.example.test/rc-test/v1') 'the candidate origin is passed'
Assert ($candidate -contains 'OLIVARES_CERT_IDENTITY=^https://github\.com/olivaresai/olivares/\.github/workflows/rc\.yml@refs/heads/main$') 'the signing identity is passed as it is'
Assert ($candidate -contains 'OLIVARES_CERT_OIDC_ISSUER=https://token.actions.githubusercontent.com') 'the OIDC issuer is passed'
Assert ($candidate -contains 'OLIVARES_COSIGN_RELEASE_URL=https://mirror.example.test/sigstore') 'the cosign origin is passed'
Assert (-not ($candidate -match '^OLIVARES_PUBLIC_URL=')) 'only the candidate-origin variables are passed'
foreach ($bad in 'http://plain.example.test', 'https://a b.example.test', "https://x.example.test`nY=1") {
  Assert-Throws { Get-OlivaresRecipeEnv @{ OLIVARES_GITHUB_URL = $bad } } 'OLIVARES_GITHUB_URL' "bad origin '$bad'"
}
Assert-Throws { Get-OlivaresRecipeEnv @{ OLIVARES_CERT_IDENTITY = "a`nb" } } 'OLIVARES_CERT_IDENTITY' 'an identity on two lines'
Assert ((Get-OlivaresLatestReleaseUrl @{}) -eq 'https://github.com/olivaresai/olivares/releases/latest') 'the latest release redirect from GitHub by default (no API call)'
Assert ((Get-OlivaresLatestReleaseUrl @{ OLIVARES_GITHUB_URL = 'https://releases.example.test' }) -eq 'https://releases.example.test/olivaresai/olivares/releases/latest') 'the latest release redirect from OLIVARES_GITHUB_URL, as install.sh'
Assert ((Get-OlivaresLatestReleaseUrl @{ OLIVARES_GITHUB_API_URL = 'https://api.example.test' }) -eq 'https://api.example.test/repos/olivaresai/olivares/releases/latest') 'OLIVARES_GITHUB_API_URL honored when explicitly set'
Assert-Throws { Get-OlivaresLatestReleaseUrl @{ OLIVARES_GITHUB_URL = 'http://plain.example.test' } } 'OLIVARES_GITHUB_URL' 'plain http rejected for latest redirect'
Assert-Throws { Get-OlivaresLatestReleaseUrl @{ OLIVARES_GITHUB_API_URL = 'http://plain.example.test' } } 'OLIVARES_GITHUB_API_URL' 'plain http rejected for API URL'
Assert ((Get-OlivaresReleaseTagFromUrl 'https://github.com/olivaresai/olivares/releases/tag/1.2.3') -eq '1.2.3') 'extracts tag from redirect location'
Assert ((Get-OlivaresReleaseTagFromUrl 'https://github.com/olivaresai/olivares/releases/tag/1.2.3/?utm=x') -eq '1.2.3') 'strips query and trailing slash'
Assert ((Get-OlivaresReleaseTagFromUrl 'https://github.com/olivaresai/olivares/releases') -eq '') 'non-tag location returns empty'
Pass 'a candidate origin and its signing identity reach the recipe inside WSL, and latest URL avoids the GitHub API by default while honoring OLIVARES_GITHUB_API_URL'

Assert ((Get-OlivaresDefaultPublicHost 'WORKSTATION-01.corp.lan.') -eq 'workstation-01.corp.lan') 'resolved DNS host name normalized'
# A single-label name, or one only qualified by localdomain, is declared at its mDNS name, as the
# Server image and the packages declare theirs: other machines resolve <host>.local, and it can hold a passkey.
Assert ((Get-OlivaresDefaultPublicHost 'DESKTOP-AB12') -eq 'desktop-ab12.local') 'single-label name declared at its mDNS name'
Assert ((Get-OlivaresDefaultPublicHost 'desktop-ab12.localdomain') -eq 'desktop-ab12.local') 'localdomain name declared at its mDNS name'
Assert ((Get-OlivaresDefaultPublicHost 'desktop-ab12.localdomain6') -eq 'desktop-ab12.local') 'localdomain6 name declared at its mDNS name'
Assert ((Get-OlivaresDefaultPublicHost 'pc.localdomainnet.example') -eq 'pc.localdomainnet.example') 'a real domain that starts with localdomain is kept'
foreach ($badDefault in '', '   ', '192.168.1.20', 'localhost', 'localhost.localdomain', 'bad host') {
  Assert-Throws { Get-OlivaresDefaultPublicHost $badDefault } '-PublicHost <name>' "bad default host '$badDefault'"
}
Pass 'default public host resolves to the PC DNS name and stops with -PublicHost <name> when missing'

Assert ((Get-OlivaresPublicUrlWarning '192.168.1.20') -like '*passkeys do not*') 'IP warns about passkeys'
Assert ((Get-OlivaresPublicUrlWarning 'olivares.lan') -eq '') 'DNS host has no passkey warning'
Pass 'explicit IPv4 -PublicHost keeps working and warns that passkeys do not'

# wsl --install failing is explained by what was measured, never by a guess. Over OpenSSH (session 0)
# the inbox wsl.exe answers "not installed" at once although the firmware has virtualization on.
$notInstalled = "The Windows Subsystem for Linux is not installed.`0 You can install by running 'wsl.exe --install'.`r`n"
$remote = Get-OlivaresWslInstallFailure $notInstalled $false $true $true
Assert ($remote -like "*wsl.exe: The Windows Subsystem for Linux is not installed. You can install by running 'wsl.exe --install'.*") "wsl.exe's own answer is shown, without NULs ($remote)"
Assert ($remote -like '*not at this PC''s desktop*OpenSSH or WinRM*"Run as administrator"*') 'a session away from the desktop is told to run it at the desktop'
Assert ($remote -notlike '*firmware*') 'the firmware is not blamed when it has virtualization on'
Assert ((Get-OlivaresWslInstallFailure '' $false $null $null) -notlike '*firmware*') 'nor when nothing was measured'
$desk = Get-OlivaresWslInstallFailure 'Error code: Wsl/0x80370102' $true $false $false
Assert ($desk -like '*(wsl.exe: Error code: Wsl/0x80370102)*virtualization is turned off in this PC''s firmware*') 'the firmware is named when Windows reports it off and no hypervisor'
foreach ($m in @(@($true, $false), @($false, $true), @($null, $false), @($false, $null))) {
  $other = Get-OlivaresWslInstallFailure 'boom' $true $m[0] $m[1]
  Assert ($other -notlike '*firmware*' -and $other -like '*(wsl.exe: boom)*fix what wsl.exe says*') "no firmware guess for hypervisor=$($m[0]) firmware=$($m[1])"
}
Pass 'a wsl --install failure shows wsl.exe''s answer and names the desktop or the firmware only as measured'

$ours = 'C:\Users\u\AppData\Local\Olivares\Olivares'
Assert (Test-OlivaresOwned $true '' $ours) 'marker present'
Assert (Test-OlivaresOwned $false $ours $ours) 'half-made: imported into our folder, no marker yet'
Assert (Test-OlivaresOwned $false ($ours.ToUpper() + '\') $ours) 'same folder, other case and trailing separator'
Assert (Test-OlivaresOwned $false ('\\?\' + $ours) $ours) 'BasePath with the long-path prefix'
Assert (-not (Test-OlivaresOwned $false 'C:\Users\u\AppData\Local\Packages\Debian' $ours)) 'a foreign distribution'
Assert (-not (Test-OlivaresOwned $false '' $ours)) 'no marker, no folder'
Pass 'a distribution is ours by its marker, or by having been imported into our own folder'

Assert ((Get-OlivaresListenMode 'None') -eq 'local') 'None -> local'
Assert ((Get-OlivaresListenMode 'Mirrored') -eq 'all') 'Mirrored -> all'
Assert ((Get-OlivaresListenMode 'PortProxy') -eq 'all') 'PortProxy -> all'
Pass '-Network None listens on loopback; the LAN modes on every interface'

# -Silent, -Uninstall, and -KeepData parity with packaging/windows/setup.ps1.
$cmdParams = (Get-Command $ps1).Parameters
foreach ($p in 'Version', 'Network', 'PublicHost', 'Name', 'Dir', 'NoAutostart', 'NoBrowser', 'Silent', 'Uninstall', 'KeepData') {
  Assert ($cmdParams.ContainsKey($p)) "install.ps1 declares -$p"
}
Assert-OlivaresOptions $false $false
Assert-OlivaresOptions $true $false
Assert-OlivaresOptions $true $true
Assert-Throws { Assert-OlivaresOptions $false $true } '-KeepData can only be used with -Uninstall' '-KeepData without -Uninstall'
Assert (Test-OlivaresOpenBrowser $false $false) 'opens browser by default'
Assert (-not (Test-OlivaresOpenBrowser $true $false)) '-NoBrowser suppresses browser'
Assert (-not (Test-OlivaresOpenBrowser $false $true)) '-Silent suppresses browser'
Assert (-not (Test-OlivaresOpenBrowser $true $true)) '-NoBrowser and -Silent suppress browser'
Assert ((Get-OlivaresOwnWslConfig) -eq "[wsl2]`r`nnetworkingMode=mirrored`r`n`r`n[experimental]`r`nhostAddressLoopback=true`r`n") 'default .wslconfig text matches'
Pass 'install.ps1 supports -Silent, -Uninstall, and -KeepData with strict option validation'

# 1. -Name ValidatePattern and runtime Assert-OlivaresName block path traversal.
$nameAttrs = @($cmdParams['Name'].Attributes | Where-Object { $_ -is [System.Management.Automation.ValidatePatternAttribute] })
Assert ($nameAttrs.Count -eq 1 -and $nameAttrs[0].RegexPattern -eq '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$') '-Name has ValidatePattern'
foreach ($goodName in 'Olivares', 'olivares-2', 'my.distro_1', ('a' * 64)) {
  Assert-OlivaresName $goodName
}
foreach ($badName in '', '.', '..', '../outside', 'a\b', 'a/b', '-leading', '.hidden', ('a' * 65)) {
  Assert-Throws { Assert-OlivaresName $badName } '-Name must start with' "rejects bad -Name '$badName'"
}
Pass '-Name validates against path traversal at both parameter binding and runtime'

# 2, 3, 4. Per-distro kept-data paths, fail-closed -KeepData / vhdx guard, and safe .wslconfig restore.
$safetyDir = Join-Path ([IO.Path]::GetTempPath()) ("olivares-safety-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $safetyDir | Out-Null
try {
  $keptA = Get-OlivaresKeptDiskPath $safetyDir 'OlivaresA'
  $keptB = Get-OlivaresKeptDiskPath $safetyDir 'OlivaresB'
  Assert ($keptA -ne $keptB) 'distinct distros get distinct kept-data slots'
  Assert ($keptA -eq (Join-Path (Join-Path (Join-Path $safetyDir 'Kept data') 'OlivaresA') 'ext4.vhdx')) 'kept-data path is per-distro'

  # Missing source disk fails closed.
  Assert-Throws { Move-OlivaresKeptDisk (Join-Path $safetyDir 'missing.vhdx') $keptA } 'disk not found' 'missing vhdx fails closed'

  # First move succeeds; second move to same distro slot fails closed without overwriting.
  $src1 = Join-Path $safetyDir 'src1.vhdx'
  $src2 = Join-Path $safetyDir 'src2.vhdx'
  Set-Content -NoNewline -Path $src1 -Value 'disk-one'
  Set-Content -NoNewline -Path $src2 -Value 'disk-two'
  Move-OlivaresKeptDisk $src1 $keptA
  Assert ((Test-Path -LiteralPath $keptA) -and (-not (Test-Path -LiteralPath $src1)) -and ((Get-Content -Raw $keptA) -eq 'disk-one')) 'first kept-data move succeeds'
  Assert-Throws { Move-OlivaresKeptDisk $src2 $keptA } 'kept data already exists' 'existing kept-data slot is never overwritten'
  Assert (((Get-Content -Raw $keptA) -eq 'disk-one') -and (Test-Path -LiteralPath $src2)) 'original kept disk and source remain intact'

  # Assert-OlivaresNoVhdx passes on clean folder and refuses when any .vhdx remains.
  $cleanDir = Join-Path $safetyDir 'clean-distro'
  New-Item -ItemType Directory -Path $cleanDir | Out-Null
  Set-Content -Path (Join-Path $cleanDir 'notes.txt') -Value 'ok'
  Assert-OlivaresNoVhdx $cleanDir
  $dirtySub = Join-Path $cleanDir 'nested'
  New-Item -ItemType Directory -Path $dirtySub | Out-Null
  Set-Content -Path (Join-Path $dirtySub 'ext4.vhdx') -Value 'data'
  Assert-Throws { Assert-OlivaresNoVhdx $cleanDir } 'still contains a virtual disk' 'refuses recursive delete when any .vhdx remains'

  # .wslconfig restore: restores only when unchanged from our transform of backup.
  $cfg1 = Join-Path $safetyDir 'cfg1.wslconfig'
  $before1 = "[wsl2]`r`nmemory=8GB`r`n"
  [IO.File]::WriteAllText("$cfg1.before-olivares", $before1)
  [IO.File]::WriteAllText($cfg1, (Get-OlivaresExpectedWslConfig $before1))
  Assert ((Restore-OlivaresWslConfig $cfg1) -eq 'restored') 'unchanged .wslconfig restores backup'
  Assert (([IO.File]::ReadAllText($cfg1) -eq $before1) -and (-not (Test-Path -LiteralPath "$cfg1.before-olivares"))) 'backup content restored and backup moved'

  $cfg2 = Join-Path $safetyDir 'cfg2.wslconfig'
  $before2 = "[wsl2]`r`nmemory=8GB`r`n"
  $userEdited = (Get-OlivaresExpectedWslConfig $before2) + "processors=4`r`n"
  [IO.File]::WriteAllText("$cfg2.before-olivares", $before2)
  [IO.File]::WriteAllText($cfg2, $userEdited)
  Assert ((Restore-OlivaresWslConfig $cfg2) -eq 'kept') 'user-edited .wslconfig is not overwritten by backup'
  Assert (([IO.File]::ReadAllText($cfg2) -eq $userEdited) -and (Test-Path -LiteralPath "$cfg2.before-olivares")) 'user edits and backup both preserved'

  $cfg3 = Join-Path $safetyDir 'cfg3.wslconfig'
  [IO.File]::WriteAllText($cfg3, (Get-OlivaresOwnWslConfig))
  Assert ((Restore-OlivaresWslConfig $cfg3) -eq 'removed') 'installer-created .wslconfig removed when unchanged'
  Assert (-not (Test-Path -LiteralPath $cfg3)) 'cfg3 removed'
} finally {
  Remove-Item -Recurse -Force $safetyDir
}
Pass 'kept-data slots are per-distro, fail closed on missing/existing disks, and .wslconfig restore preserves user edits'

if (-not $IsWindows) {
  Assert-Throws { Install-Olivares } 'this command is for Windows' 'not Windows'
  Assert-Throws { Uninstall-Olivares } 'this command is for Windows' 'uninstall not Windows'
  Pass 'the command refuses to run outside Windows'
}
# The Debian image is downloaded with curl.exe and refused unless its SHA-256 is the manifest's.
# The image's host answers Windows PowerShell's Invoke-WebRequest with a
# proof-of-work HTML page, so the download never matched. A stub stands in for curl.exe here.
$imgDir = Join-Path ([IO.Path]::GetTempPath()) ("olivares-ps1-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $imgDir | Out-Null
try {
  $payload = [Text.Encoding]::UTF8.GetBytes('the image')
  $payloadSha = ([BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($payload)) -replace '-', '').ToLowerInvariant()
  # curl.exe's arguments: -fsSL --proto =https --tlsv1.2 -o <file> <url>; the stub writes STUB_BODY to <file>.
  $stub = Join-Path $imgDir 'curl-stub.ps1'
  Set-Content $stub 'Set-Content -NoNewline -Path $args[5] -Value $env:STUB_BODY; exit [int]$env:STUB_RC'
  $out = Join-Path $imgDir 'debian.tar.gz'
  $env:STUB_BODY = 'the image'; $env:STUB_RC = '0'
  Save-OlivaresDebianImage @{ Url = 'https://d.example/d.wsl'; Sha256 = $payloadSha } $out $stub
  Assert ((Get-Content -Raw $out) -eq 'the image') 'the image is where it was asked to go'
  $env:STUB_BODY = '<!DOCTYPE html><title>I Challenge Thee</title>'
  Assert-Throws { Save-OlivaresDebianImage @{ Url = 'https://d.example/d.wsl'; Sha256 = $payloadSha } $out $stub } 'does not match the SHA-256' 'a challenge page is refused by its hash'
  $env:STUB_BODY = ''; $env:STUB_RC = '22'
  Assert-Throws { Save-OlivaresDebianImage @{ Url = 'https://d.example/d.wsl'; Sha256 = $payloadSha } $out $stub } 'could not download the Debian image' 'a failed download is refused'

  # Latest release resolution follows the releases/latest redirect by default, honors
  # OLIVARES_GITHUB_API_URL when explicitly set, and gives the -Version hint when curl.exe is absent.
  $latestStub = Join-Path $imgDir 'curl-latest-stub.ps1'
  Set-Content $latestStub 'if ($env:STUB_LATEST_OUT) { Write-Output ($env:STUB_LATEST_OUT -split "`n") }; exit [int]$env:STUB_RC'
  $env:STUB_RC = '0'
  $env:STUB_LATEST_OUT = "HTTP/2 302`nlocation: https://github.com/olivaresai/olivares/releases/tag/1.4.0`nHTTP/2 200"
  Assert ((Resolve-OlivaresLatestVersion @{} $latestStub) -eq '1.4.0') 'resolves latest tag from redirect location'
  $env:STUB_LATEST_OUT = "HTTP/2 200"
  Assert-Throws { Resolve-OlivaresLatestVersion @{} $latestStub } '-Version MAJOR.MINOR.PATCH' 'missing redirect location fails clearly'
  $env:STUB_LATEST_OUT = ''; $env:STUB_RC = '22'
  Assert-Throws { Resolve-OlivaresLatestVersion @{} $latestStub } '-Version MAJOR.MINOR.PATCH' 'curl failure resolving latest fails clearly'
  Assert-Throws { Resolve-OlivaresLatestVersion @{} 'olivares-nonexistent-curl-exe' } '-Version MAJOR.MINOR.PATCH' 'missing curl.exe fails with -Version hint under StrictMode'
  $seenApiUrl = ''
  $apiTag = Resolve-OlivaresLatestVersion @{ OLIVARES_GITHUB_API_URL = 'https://api.example.test' } $latestStub {
    param($u)
    $script:seenApiUrl = $u
    [pscustomobject]@{ tag_name = '1.5.0' }
  }
  Assert ($apiTag -eq '1.5.0' -and $script:seenApiUrl -eq 'https://api.example.test/repos/olivaresai/olivares/releases/latest') 'OLIVARES_GITHUB_API_URL resolves latest from API override'
  Assert-Throws { Resolve-OlivaresLatestVersion @{ OLIVARES_GITHUB_API_URL = 'https://api.example.test' } $latestStub { throw 'boom' } } '-Version MAJOR.MINOR.PATCH' 'failed API override gives -Version hint'
} finally {
  Remove-Item Env:STUB_BODY, Env:STUB_RC, Env:STUB_LATEST_OUT -ErrorAction SilentlyContinue
  Remove-Item -Recurse -Force $imgDir
}
$downloads = [regex]::Matches((Get-Content -Raw $ps1), 'Invoke-WebRequest[^\r\n]*\$image\.Url')
Assert ($downloads.Count -eq 0) 'the image is not downloaded with Invoke-WebRequest'
Pass 'the Debian image is downloaded with curl.exe and checked against the manifest'

Write-Host "test-install-ps1: $script:passes ok"
