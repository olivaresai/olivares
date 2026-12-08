# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The pure parts of packaging/windows/setup.ps1, the engine of the Windows setup, without running
# anything on the machine. Windows PowerShell 5.1 or PowerShell 7 (scripts/test-windows-installer.sh
# runs it in a PowerShell container): pwsh -NoProfile -File scripts/test-windows-installer.ps1
Set-StrictMode -Version 3
$ErrorActionPreference = 'Stop'
$env:OLIVARES_SETUP_LIBRARY = '1'
. (Join-Path $PSScriptRoot '../packaging/windows/setup.ps1')

$failed = 0
function Check([string]$Name, [bool]$Ok) {
  if ($Ok) { Write-Host "ok   $Name" } else { Write-Host "FAIL $Name"; $script:failed++ }
}
function Throws([scriptblock]$Block) { try { & $Block | Out-Null; return $false } catch { return $true } }

# Virtualization: a running hypervisor is enough; otherwise the exact fix for this PC.
Check 'hypervisor present: ready' ((Get-OlivaresVirtualizationFix $true $false $false $false 'Dell' 'OptiPlex') -eq '')
Check 'firmware, VT-x and SLAT: ready' ((Get-OlivaresVirtualizationFix $false $true $true $true 'Dell' 'OptiPlex') -eq '')
Check 'firmware off: names the UEFI/BIOS switch' ((Get-OlivaresVirtualizationFix $false $false $true $true 'Dell' 'OptiPlex') -match 'UEFI/BIOS')
Check 'VMware without nested: names the VMware setting' ((Get-OlivaresVirtualizationFix $false $true $false $false 'VMware, Inc.' 'VMware20,1') -match 'Virtualize Intel VT-x/EPT or AMD-V/RVI')
Check 'Hyper-V guest: names ExposeVirtualizationExtensions' ((Get-OlivaresVirtualizationFix $false $false $false $false 'Microsoft Corporation' 'Virtual Machine') -match 'ExposeVirtualizationExtensions')
Check 'no SLAT on hardware: says so' ((Get-OlivaresVirtualizationFix $false $true $true $false 'HP' 'EliteDesk') -match 'second-level address translation')

# A network Windows marks Public keeps the rules closed: the setup says so and how to change it.
$priv = [pscustomobject]@{ InterfaceAlias = 'Ethernet0'; Name = 'Network'; NetworkCategory = 'Private' }
$pub = [pscustomobject]@{ InterfaceAlias = 'Ethernet1'; Name = 'Network 2'; NetworkCategory = 'Public' }
$dom = [pscustomobject]@{ InterfaceAlias = 'Ethernet2'; Name = 'corp.example'; NetworkCategory = 'DomainAuthenticated' }
Check 'private network only: no note' ((Get-OlivaresPublicNetworkNote @($priv)) -eq '')
Check 'no network: no note' ((Get-OlivaresPublicNetworkNote @()) -eq '')
Check 'public network: named, with the Private setting' ((Get-OlivaresPublicNetworkNote @($priv, $pub)) -match "Ethernet1 \('Network 2'\).*Private network")
Check 'public network: the private one is not named' (-not ((Get-OlivaresPublicNetworkNote @($priv, $pub)) -match 'Ethernet0'))
Check 'private network: the LAN is reached' (Test-OlivaresLanNetwork @($pub, $priv))
Check 'domain network: the LAN is reached' (Test-OlivaresLanNetwork @($dom))
Check 'public only: the LAN is not reached' (-not (Test-OlivaresLanNetwork @($pub)))
Check 'no network: the LAN is not reached' (-not (Test-OlivaresLanNetwork @()))

# The public address.
Check 'PC name lowercased' ((Get-OlivaresPublicUrl 'DESKTOP-AB12CD3') -eq 'https://desktop-ab12cd3:8443')
Check 'FQDN kept' ((Get-OlivaresPublicUrl 'ai.example.com.') -eq 'https://ai.example.com:8443')
Check 'IPv4 kept' ((Get-OlivaresPublicUrl '192.0.2.10') -eq 'https://192.0.2.10:8443')
Check 'path refused' (Throws { Get-OlivaresPublicUrl 'host/evil' })
Check 'quote refused' (Throws { Get-OlivaresPublicUrl 'a"b' })

# The default name is one a passkey can belong to: this PC's DNS name, or its mDNS name
# (<name>.local) when Windows knows no domain for it. The single-label PC name is not one, so a
# server declared at it refuses every passkey, at localhost too.
Check 'resolved DNS name kept' ((Get-OlivaresDefaultPublicHost 'WORKSTATION-01.corp.example.' 'WORKSTATION-01') -eq 'workstation-01.corp.example')
Check 'single label: its mDNS name' ((Get-OlivaresDefaultPublicHost 'DESKTOP-AB12CD3' 'DESKTOP-AB12CD3') -eq 'desktop-ab12cd3.local')
Check 'localdomain: its mDNS name' ((Get-OlivaresDefaultPublicHost 'desktop-ab12cd3.localdomain' 'DESKTOP-AB12CD3') -eq 'desktop-ab12cd3.local')
Check 'nothing resolved: the PC name at its mDNS name' ((Get-OlivaresDefaultPublicHost '' 'DESKTOP-AB12CD3') -eq 'desktop-ab12cd3.local')
foreach ($bad in @('localhost', '192.0.2.10')) {
  Check "no usable name ($bad): refused, naming PUBLICHOST" (Throws { Get-OlivaresDefaultPublicHost $bad '' })
}
Check 'explicit IPv4: warns that passkeys do not work' ((Get-OlivaresPublicUrlWarning '192.0.2.10') -match 'passkeys do not')
Check 'DNS name: no warning' ((Get-OlivaresPublicUrlWarning 'pc.example') -eq '')

# This PC opens the console at the address it declared, so the first administrator's passkey is one
# for every machine; localhost only when that is the address, or when this PC cannot reach its name.
$envLan = "OLIVARES_DATA_DIR=/var/lib/olivares`nOLIVARES_PUBLIC_URL=https://desktop-ab12cd3.local:8443`n"
$own = "[wsl2]`r`nnetworkingMode=mirrored`r`n`r`n[experimental]`r`nhostAddressLoopback=true`r`n"
Check 'console at the declared address' ((Get-OlivaresConsoleBase $envLan $own) -eq 'https://desktop-ab12cd3.local:8443')
Check 'this PC only: localhost' ((Get-OlivaresConsoleBase "OLIVARES_PUBLIC_URL=https://localhost:8443`n" '') -eq 'https://localhost:8443')
Check 'loopback off by the user: localhost' ((Get-OlivaresConsoleBase $envLan "[experimental]`r`nhostAddressLoopback=false`r`n") -eq 'https://localhost:8443')
Check 'no declared address: localhost' ((Get-OlivaresConsoleBase '' $own) -eq 'https://localhost:8443')
$source = Get-Content -Raw (Join-Path $PSScriptRoot '../packaging/windows/setup.ps1')
Check 'the first-administrator page is not sent to localhost whatever the address' ($source -notmatch "\`$base = 'https://localhost:8443'")
$nsis = Get-Content -Raw (Join-Path $PSScriptRoot '../packaging/windows/installer.nsi')
Check 'the Finish page names the DNS name, not the bare PC name' ($nsis -match 'Tcpip\\Parameters" "Domain"' -and $nsis -match '\.local')

# .wslconfig: mirrored added, an existing mirrored kept, another mode never overwritten.
$m = Set-OlivaresMirroredMode ''
Check 'empty .wslconfig gets [wsl2] mirrored' ($m.Changed -and $m.Text -match '(?m)^\[wsl2\]\r?\nnetworkingMode=mirrored')
$m = Set-OlivaresMirroredMode "[wsl2]`r`nmemory=4GB`r`n"
Check 'existing [wsl2] gets the key, memory kept' ($m.Changed -and $m.Text -match 'networkingMode=mirrored' -and $m.Text -match 'memory=4GB')
$m = Set-OlivaresMirroredMode "[wsl2]`r`nnetworkingMode=mirrored`r`n"
Check 'mirrored already: unchanged' (-not $m.Changed -and -not $m.Conflict)
$m = Set-OlivaresMirroredMode "[wsl2]`r`nnetworkingMode=nat`r`n"
Check 'nat: conflict, unchanged' (-not $m.Changed -and $m.Conflict -eq 'nat')

# hostAddressLoopback: added, kept when the user set it, and the setup's own file recognized.
$l = Set-OlivaresHostLoopback "[wsl2]`r`nnetworkingMode=mirrored`r`n"
Check 'loopback added in [experimental]' ($l.Changed -and $l.Text -match '(?m)^\[experimental\]\r?\nhostAddressLoopback=true' -and $l.Text -match 'networkingMode=mirrored')
$l = Set-OlivaresHostLoopback "[experimental]`r`nhostAddressLoopback=false`r`n"
Check 'user hostAddressLoopback kept' (-not $l.Changed -and $l.Text -match 'hostAddressLoopback=false')
$l = Set-OlivaresHostLoopback "[experimental]`r`nautoMemoryReclaim=gradual`r`n"
Check 'existing [experimental] gets the key, other key kept' ($l.Changed -and $l.Text -match 'hostAddressLoopback=true' -and $l.Text -match 'autoMemoryReclaim=gradual')
Check 'own .wslconfig has both keys' ((Get-OlivaresOwnWslConfig) -match 'networkingMode=mirrored' -and (Get-OlivaresOwnWslConfig) -match 'hostAddressLoopback=true')

# This PC's own server authority: our subject and a name constraint naming this PC exactly.
function New-Der([byte]$Tag, [byte[]]$Body) { if ($Body.Length -gt 127) { throw 'test DER: short form only' }; return [byte[]](@($Tag, [byte]$Body.Length) + $Body) }
function New-Constraints([string[]]$Names) {
  $subtrees = @(); foreach ($n in $Names) { $subtrees += New-Der 0x30 (New-Der 0x82 ([Text.Encoding]::ASCII.GetBytes($n))) }
  return New-Der 0x30 (New-Der 0xA0 ([byte[]]$subtrees))
}
$ext = { param([string[]]$names) New-Object System.Security.Cryptography.X509Certificates.X509Extension ('2.5.29.30', (New-Constraints $names), $true) }
$own = [pscustomobject]@{ Subject = 'CN=Olivares AI local CA, O=Olivares AI'; Extensions = @(& $ext @('localhost', 'desktop-ab12cd3', 'desktop-ab12cd3.local')) }
$other = [pscustomobject]@{ Subject = 'CN=Olivares AI local CA, O=Olivares AI'; Extensions = @(& $ext @('localhost', 'desktop-ab12cd3x')) }
$foreign = [pscustomobject]@{ Subject = 'CN=Some CA'; Extensions = @(& $ext @('desktop-ab12cd3')) }
Check 'constraint names decoded' ((@(Get-OlivaresConstraintNames (New-Constraints @('localhost', 'pc1'))) -join ',') -eq 'localhost,pc1')
Check "this PC's server CA recognized" (Test-OlivaresOwnCA $own 'DESKTOP-AB12CD3')
Check "another server's CA left alone, even when its name contains this PC's" (-not (Test-OlivaresOwnCA $other 'DESKTOP-AB12CD3'))
Check 'another subject left alone' (-not (Test-OlivaresOwnCA $foreign 'DESKTOP-AB12CD3'))

# Versions: a candidate sorts before its release; an unknown form compares as unknown.
Check 'rc.91 newer than rc.90' ((Compare-OlivaresVersion '1.0.0~rc.91' '1.0.0~rc.90') -eq 1)
Check 'release newer than its candidate' ((Compare-OlivaresVersion '1.0.0' '1.0.0~rc.99') -eq 1)
Check '1.1.0~rc.1 newer than 1.0.0' ((Compare-OlivaresVersion '1.1.0~rc.1' '1.0.0') -eq 1)
Check '1.0.1 newer than 1.0.0' ((Compare-OlivaresVersion '1.0.1' '1.0.0') -eq 1)
Check 'equal' ((Compare-OlivaresVersion '1.0.0-rc.90' '1.0.0~rc.90') -eq 0)
Check 'older' ((Compare-OlivaresVersion '1.0.0~rc.90' '1.0.0~rc.91') -eq -1)
Check 'unknown form' ($null -eq (Compare-OlivaresVersion '1.0.0+local' '1.0.0'))

# The env file.
$e = Set-OlivaresEnv "# comment`nOLIVARES_EXTRA_ARGS=`n" 'https://pc:8443' $true
Check 'LAN: URL added, comment kept, no listen flags' ($e -match '(?m)^OLIVARES_PUBLIC_URL=https://pc:8443$' -and $e -match '(?m)^# comment$' -and $e -notmatch '127\.0\.0\.1')
$e = Set-OlivaresEnv "OLIVARES_PUBLIC_URL=https://old:8443`nOLIVARES_EXTRA_ARGS=`"--log-level=debug`"`n" 'https://localhost:8443' $false
Check 'local: URL replaced once, loopback flags added, own flag kept' (([regex]::Matches($e, 'OLIVARES_PUBLIC_URL=')).Count -eq 1 -and $e -match 'OLIVARES_EXTRA_ARGS="--log-level=debug --listen=127\.0\.0\.1:8443 --grpc-listen=127\.0\.0\.1:8444"')
$e2 = Set-OlivaresEnv $e 'https://pc:8443' $true
Check 'back to LAN: loopback flags removed, own flag kept' ($e2 -match 'OLIVARES_EXTRA_ARGS="--log-level=debug"' -and $e2 -notmatch '127\.0\.0\.1')
Check 'idempotent' ((Set-OlivaresEnv $e2 'https://pc:8443' $true) -eq $e2)

# The token comes out of first-boot's report, and nothing else does.
$report = @('Setup is PENDING', 'A replacement one-time token has been minted. The previous one no longer',
  'works. This is shown ONCE and is single-use:', '', '         abcDEF0123456789_-xyz', '', '=======')
Check 'token read' ((Get-OlivaresMintedToken $report) -eq 'abcDEF0123456789_-xyz')
Check 'no token: empty' ((Get-OlivaresMintedToken @('Setup is complete', '=====')) -eq '')
Check 'refused: empty' ((Get-OlivaresMintedToken @('--new-token was refused: a setup token exists only before the first')) -eq '')

# Uninstall: each person's own Olivares AI folder (the Start menu entry's logs) goes with the data and
# stays when the data is kept. The uninstall runs elevated: it never removes anything through a link.
# What it does to this PC is stubbed; the folders are real ones under a temporary root.
$t = Join-Path ([IO.Path]::GetTempPath()) ('olivares-uninstall-' + [guid]::NewGuid())
function Get-TestPath([string[]]$Parts) { $p = $t; foreach ($x in $Parts) { $p = Join-Path $p $x }; return $p }
function New-TestFile([string[]]$Parts) {
  $f = Get-TestPath $Parts
  New-Item -ItemType Directory -Force -Path (Split-Path -Parent $f) | Out-Null
  Set-Content -LiteralPath $f -Value 'kept'
}
function Test-OlivaresAdministrator { $true }
function Unregister-OlivaresResume { }
function Unregister-ScheduledTask { }
function Get-OlivaresWslExe { $null }
function Remove-OlivaresFirewall { }
function Remove-OlivaresCertificateTrust { }
function Get-OlivaresProfilePaths { @('ana', 'ben', 'eve', 'dan', 'zoe') | ForEach-Object { Get-TestPath @('Users', $_) } }
$DataRoot = Get-TestPath @('ProgramData', 'Olivares AI')
$DistroDir = Join-Path $DataRoot 'WSL'
$env:USERPROFILE = Get-TestPath @('own')
$env:LOCALAPPDATA = Get-TestPath @('own', 'AppData', 'Local')
$userLog = @('AppData', 'Local', 'Olivares AI', 'Logs', 'setup-open.log')
New-TestFile (@('Users', 'ana') + $userLog)
New-TestFile (@('Users', 'ben') + $userLog)
New-TestFile (@('own') + $userLog)
New-TestFile @('ProgramData', 'Olivares AI', 'Kept data', 'ext4.vhdx')
# A link inside a person's folder, a link on the way to one, and a link in place of one.
New-TestFile @('outside', 'precious.txt')
New-Item -ItemType SymbolicLink -Path (Get-TestPath @('Users', 'ana', 'AppData', 'Local', 'Olivares AI', 'out')) -Target (Get-TestPath @('outside')) | Out-Null
New-TestFile @('elsewhere', 'Local', 'Olivares AI', 'precious.txt')
New-Item -ItemType Directory -Force -Path (Get-TestPath @('Users', 'eve', 'AppData')) | Out-Null
New-Item -ItemType SymbolicLink -Path (Get-TestPath @('Users', 'eve', 'AppData', 'Local')) -Target (Get-TestPath @('elsewhere', 'Local')) | Out-Null
New-TestFile @('precious', 'precious.txt')
New-Item -ItemType Directory -Force -Path (Get-TestPath @('Users', 'dan', 'AppData', 'Local')) | Out-Null
New-Item -ItemType SymbolicLink -Path (Get-TestPath @('Users', 'dan', 'AppData', 'Local', 'Olivares AI')) -Target (Get-TestPath @('precious')) | Out-Null
New-Item -ItemType Directory -Force -Path (Get-TestPath @('Users', 'zoe')) | Out-Null
New-TestFile @('outside-logs', 'precious.txt')
New-Item -ItemType SymbolicLink -Path (Get-TestPath @('Users', 'ana', 'AppData', 'Local', 'Olivares AI', 'Logs', 'deeper')) -Target (Get-TestPath @('outside-logs')) | Out-Null

$KeepData = $true
$said = @(Uninstall-Olivares 6>&1 | ForEach-Object { [string]$_ })
Check 'uninstall keeping the data keeps each person''s Olivares AI folder' ((Test-Path -LiteralPath (Get-TestPath (@('Users', 'ana') + $userLog))) -and
  (Test-Path -LiteralPath (Get-TestPath (@('own') + $userLog))) -and (Test-Path -LiteralPath (Get-TestPath @('ProgramData', 'Olivares AI', 'Kept data', 'ext4.vhdx'))))
$KeepData = $false
$said = @(Uninstall-Olivares 6>&1 | ForEach-Object { [string]$_ })
Check 'uninstall removing the data removes the Olivares AI folder of the account that runs it' (-not (Test-Path -LiteralPath (Get-TestPath @('own', 'AppData', 'Local', 'Olivares AI'))))
Check 'and of every profile of this PC' (-not (Test-Path -LiteralPath (Get-TestPath @('Users', 'ana', 'AppData', 'Local', 'Olivares AI'))) -and
  -not (Test-Path -LiteralPath (Get-TestPath @('Users', 'ben', 'AppData', 'Local', 'Olivares AI'))))
Check 'a link inside a person''s folder goes as a link: what it points to stays' (Test-Path -LiteralPath (Get-TestPath @('outside', 'precious.txt')))
Check 'a link inside its Logs folder goes as a link: what it points to stays' (Test-Path -LiteralPath (Get-TestPath @('outside-logs', 'precious.txt')))
Check 'a link on the way to a person''s folder is not followed' (Test-Path -LiteralPath (Get-TestPath @('elsewhere', 'Local', 'Olivares AI', 'precious.txt')))
Check 'a link in place of a person''s folder is not followed' (Test-Path -LiteralPath (Get-TestPath @('precious', 'precious.txt')))
$leftEve = Get-TestPath @('Users', 'eve', 'AppData', 'Local', 'Olivares AI')
$leftDan = Get-TestPath @('Users', 'dan', 'AppData', 'Local', 'Olivares AI')
Check 'the uninstall names each folder it left' ((@($said | Where-Object { $_ -like "$leftEve is left*" }).Count -eq 1) -and
  (@($said | Where-Object { $_ -like "$leftDan is left*" }).Count -eq 1))
Check 'a profile without the folder is not named' (@($said | Where-Object { $_ -like '*zoe*' }).Count -eq 0)
# The account that runs the uninstall has a profile too: its own %LOCALAPPDATA% never takes the place of the walk from
# its profile's root, so a link at that profile's AppData is not followed either, and its folder is named once.
New-TestFile @('elsewhere-mia', 'Local', 'Olivares AI', 'precious.txt')
New-Item -ItemType Directory -Force -Path (Get-TestPath @('Users', 'mia')) | Out-Null
New-Item -ItemType SymbolicLink -Path (Get-TestPath @('Users', 'mia', 'AppData')) -Target (Get-TestPath @('elsewhere-mia')) | Out-Null
$leftMia = @(Remove-OlivaresUserData @(Get-TestPath @('Users', 'mia')) (Get-TestPath @('Users', 'mia', 'AppData', 'Local')))
Check 'the running account''s own folder is walked from its profile''s root: a link at AppData is not followed' (
  (Test-Path -LiteralPath (Get-TestPath @('elsewhere-mia', 'Local', 'Olivares AI', 'precious.txt'))) -and $leftMia.Count -eq 1)
# A profile path or %LOCALAPPDATA% that ends in a separator names the same folder: a link there is still a link.
New-TestFile @('elsewhere-tim', 'AppData', 'Local', 'Olivares AI', 'precious.txt')
New-Item -ItemType SymbolicLink -Path (Get-TestPath @('Users', 'tim')) -Target (Get-TestPath @('elsewhere-tim')) | Out-Null
New-TestFile @('elsewhere-una', 'Olivares AI', 'precious.txt')
New-Item -ItemType Directory -Force -Path (Get-TestPath @('Users', 'una', 'AppData')) | Out-Null
New-Item -ItemType SymbolicLink -Path (Get-TestPath @('Users', 'una', 'AppData', 'Local')) -Target (Get-TestPath @('elsewhere-una')) | Out-Null
$sep = [IO.Path]::DirectorySeparatorChar
$leftTrail = @(Remove-OlivaresUserData @((Get-TestPath @('Users', 'tim')) + $sep) ((Get-TestPath @('Users', 'una', 'AppData', 'Local')) + $sep))
Check 'a profile path ending in a separator is not followed through its link' (Test-Path -LiteralPath (Get-TestPath @('elsewhere-tim', 'AppData', 'Local', 'Olivares AI', 'precious.txt')))
Check 'a %LOCALAPPDATA% ending in a separator is not followed through its link' (Test-Path -LiteralPath (Get-TestPath @('elsewhere-una', 'Olivares AI', 'precious.txt')))
Check 'and both folders are named as left' ($leftTrail.Count -eq 2)
Remove-Item -LiteralPath $t -Recurse -Force -ErrorAction SilentlyContinue

# The profiles are people's: no service account (S-1-5-18, 19, 20) and none of Windows' Default, Default User, Public
# or All Users folders, whatever ProfileList holds.
$listed = @(
  [pscustomobject]@{ Sid = 'S-1-5-18'; Path = 'C:\WINDOWS\system32\config\systemprofile' },
  [pscustomobject]@{ Sid = 'S-1-5-19'; Path = 'C:\WINDOWS\ServiceProfiles\LocalService' },
  [pscustomobject]@{ Sid = 'S-1-5-20'; Path = 'C:\WINDOWS\ServiceProfiles\NetworkService' },
  [pscustomobject]@{ Sid = 'S-1-5-21-1-2-3-1001'; Path = 'C:\Users\ana' },
  [pscustomobject]@{ Sid = 'S-1-12-1-4-5-6-7'; Path = 'C:\Users\ben' },
  [pscustomobject]@{ Sid = 'S-1-5-21-1-2-3-1002'; Path = 'C:\Users\Default' },
  [pscustomobject]@{ Sid = 'S-1-5-21-1-2-3-1003'; Path = 'C:\Users\Public\' },
  [pscustomobject]@{ Sid = 'S-1-5-21-1-2-3-1004'; Path = 'C:\Users\Default User' },
  [pscustomobject]@{ Sid = 'S-1-5-21-1-2-3-1005'; Path = 'C:\Users\All Users' },
  [pscustomobject]@{ Sid = 'S-1-5-21-1-2-3-1006'; Path = '' })
$people = try { @(Select-OlivaresProfilePaths $listed) -join ',' } catch { 'no profile filter' }
Check 'the profiles are people''s: no service account, Default, Default User, Public or All Users' ($people -eq 'C:\Users\ana,C:\Users\ben')

# On Windows the removal is the handle-pinned one (OlivaresUserData): it compiles as Windows PowerShell 5.1 compiles it.
# PowerShell 7+ enforces C# 5 via -CompilerOptions; Windows PowerShell 5.1 compiles as C# 5 natively and lacks that parameter.
$compiled = try {
  if ($PSVersionTable.PSVersion.Major -ge 7) {
    Add-Type -TypeDefinition $OlivaresUserDataSource -CompilerOptions '-langversion:5'
  } else {
    Add-Type -TypeDefinition $OlivaresUserDataSource
  }
  [bool]('OlivaresUserData' -as [type])
} catch { Write-Host $_; $false }
Check 'the Windows removal compiles as C# 5 (Windows PowerShell 5.1)' $compiled

# Firefox CA trust race: only a Firefox process started before the CA was trusted needs a restart notice.
$caAt = [datetime]::SpecifyKind([datetime]'2026-12-03T11:02:36', [DateTimeKind]::Utc)
$beforeCa = [datetime]::SpecifyKind([datetime]'2026-12-03T11:00:10', [DateTimeKind]::Utc)
$afterCa = [datetime]::SpecifyKind([datetime]'2026-12-03T11:03:00', [DateTimeKind]::Utc)
Check 'Firefox ProgId detected' (Test-OlivaresFirefoxDefaultBrowser 'FirefoxURL-308046B0AF4A39CB')
Check 'Edge ProgId is not Firefox' (-not (Test-OlivaresFirefoxDefaultBrowser 'MSEdgeHTM'))
Check 'stale Firefox started before CA trust needs restart' (Test-OlivaresFirefoxNeedsRestart 'FirefoxURL-308046B0AF4A39CB' @($beforeCa) $caAt)
Check 'fresh Firefox started after CA trust does not need restart' (-not (Test-OlivaresFirefoxNeedsRestart 'FirefoxURL-308046B0AF4A39CB' @($afterCa) $caAt))
Check 'no running Firefox does not need restart' (-not (Test-OlivaresFirefoxNeedsRestart 'FirefoxURL-308046B0AF4A39CB' @() $caAt))
Check 'non-Firefox default browser never triggers Firefox restart' (-not (Test-OlivaresFirefoxNeedsRestart 'ChromeHTML' @($beforeCa) $caAt))
$setupText = Get-Content -LiteralPath (Join-Path $PSScriptRoot '../packaging/windows/setup.ps1') -Raw
Check 'setup.ps1 never closes Firefox windows without asking' ($setupText -notmatch 'CloseMainWindow')

if ($failed) { Write-Host "$failed check(s) failed"; exit 1 }
Write-Host 'all checks passed'
