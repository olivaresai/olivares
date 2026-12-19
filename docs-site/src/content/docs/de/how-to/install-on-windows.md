---
title: Unter Windows installieren
description: >-
  Installieren Sie Olivares AI auf einem Windows-PC mit dem Setup: Weiter,
  Ich stimme zu, Fertigstellen. Das Setup aktiviert WSL 2, installiert den
  Server, startet ihn mit Windows und öffnet ihn für das LAN. Docker Desktop
  und das Server-ISO in einer virtuellen Maschine sind die anderen Wege.
draft: false
---

Unter Windows wird Olivares AI wie jedes andere Windows-Programm installiert: ein Setup
herunterladen, auf Weiter, Ich stimme zu und Fertigstellen klicken. Den Rest erledigt das
Setup selbst.

Es gibt bewusst keinen nativen Windows-Build. Was eine Sitzung absichert, baut auf dem
Linux-Kernel auf: Landlock-Ordnerabschottung, sitzungseigene Benutzer- und
Netzwerk-Namespaces, seccomp, ein systemd-Scope (cgroup v2) und ein Linux-PTY (SQLite- und
PostgreSQL-Speicher sind portabel und nicht das Hindernis). Ein nativer Windows-Server würde
sich so verhalten wie heute der macOS-Server und jede Sitzung mit HTTP 502 ablehnen
(`this server cannot confine sessions`); dies nativ auf Windows nachzubilden würde erfordern,
eine zweite Abschottungs-Engine neben der für Linux zu bauen und zu pflegen. Daher führt
das Setup denselben Linux-Build von Olivares AI in seiner eigenen WSL-2-Umgebung aus, die
Windows für Sie verwaltet. Linux bleibt die primäre Plattform: siehe
[Aus einem Paket installieren](/de/how-to/install-from-packages/) und
[Mit Docker bereitstellen](/de/how-to/docker-deployment/).

## Das Setup

Erfordert 64-Bit-Windows 11 Version 22H2 (Build 22621) oder neuer, 4 GB Arbeitsspeicher,
10 GB freien Speicher auf dem Systemlaufwerk und aktivierte Virtualisierung in der Firmware.
Unter Windows 10 (Version 2004 oder neuer) installiert das Setup nur für diesen PC
(`LAN=0`). Aktivieren Sie in einer virtuellen Maschine zuerst verschachtelte Virtualisierung
(Nested Virtualization).

**1. Herunterladen und verifizieren:** Laden Sie `OlivaresAI-Setup-<version>-x64.exe` von
der [Download-Seite](https://olivares.ai/download) (oder vom GitHub-Release) herunter.
Verifizieren Sie die signierte `checksums.txt` mit `cosign verify-blob` und gleichen Sie den
SHA-256-Wert der `.exe` (`Get-FileHash .\OlivaresAI-Setup-<version>-x64.exe -Algorithm SHA256`)
mit `checksums.txt` ab: siehe [Ein Release verifizieren](/de/how-to/verify-a-release/). Da
das GA-Setup noch nicht mit einem kommerziellen Authenticode-Zertifikat signiert ist, zeigt
Windows Defender SmartScreen eine Warnung wegen eines unbekannten Herausgebers; prüfen Sie
zuerst, dass der SHA-256-Digest übereinstimmt, und klicken Sie dann auf
**Weitere Informationen -> Trotzdem ausführen**. Melden Sie sich als der Windows-Benutzer
mit Administratorrechten an, dem der Server gehören soll.

**2. Weiter, Ich stimme zu.** Olivares AI Community ist freie Software unter der GNU Affero
General Public License 3.0. Engineer und Business werden später in der Konsole mit einer
Lizenz aktiviert.

**3. Installieren.** Das Setup prüft diesen PC und erledigt anschließend alles selbst:

- Es aktiviert das Windows-Feature, das WSL 2 benötigt (Virtual Machine Platform), und
  installiert Microsofts WSL, geprüft gegen dessen SHA-256 und Microsofts Signatur. Muss
  Windows dafür neu starten, bietet die Abschlussseite an, jetzt neu zu starten, und nach
  der erneuten Anmeldung setzt das Setup selbstständig fort.
- Es importiert die im Setup enthaltene Olivares-AI-Linux-Umgebung: Debian mit systemd und
  Olivares AI, gebaut vom Release. Es wird nichts von Dritten heruntergeladen. Die Umgebung
  hängt die Windows-Laufwerke nicht ein und kann keine Windows-Programme starten, sodass eine
  Sitzung Ihre Windows-Dateien nicht erreichen kann.
- Es startet den Server mit Windows, bevor sich jemand anmeldet.
- Es öffnet den Server für Ihr lokales Netzwerk: gespiegeltes WSL-Netzwerk und
  Windows-Firewall-Regeln für TCP 8443 und 8444 in privaten und Domänennetzwerken (nicht in
  einem Netzwerk, das Windows als öffentlich einstuft: das Setup nennt jedes solche Netzwerk
  am Ende, und andere Maschinen können diesen PC dort nicht erreichen, bis Sie ein
  vertrauenswürdiges Netzwerk unter Einstellungen > Netzwerk und Internet > (Ihre Verbindung) >
  Eigenschaften auf **Privates Netzwerk** umstellen). Andere Maschinen öffnen
  `https://<pc-name>.<domain>:8443`, den DNS-Namen des PCs, oder
  `https://<pc-name>.local:8443`, wenn der PC keine Domäne hat. Dieser PC öffnet dieselbe
  Adresse, damit ein hier erstellter Passkey überall funktioniert: ein Passkey gehört zu dem
  Namen, unter dem er erstellt wurde. `PUBLICHOST=<name>` setzt einen anderen Namen.
- Es beschränkt seinen Ordner `C:\ProgramData\Olivares AI` auf Administratoren und SYSTEM: die
  Festplatte des Servers (Datenbank, Geheimnisse und Schlüssel), die Protokolle und das, was
  das Setup nach einem Neustart ausführt. Nur der Windows-Benutzer, dem der Server gehört,
  wird auf dem Ordner der Festplatte hinzugefügt, was WSL benötigt.
- Es lässt diesen PC der eigenen Zertifizierungsstelle des Servers vertrauen, die nur für die
  Namen dieses Servers signieren kann, sodass der Browser die Konsole ohne Warnung öffnet.
- Es fügt **Olivares AI** zum Startmenü und zu Einstellungen > Apps hinzu.

Schlägt eine Prüfung fehl, nennt das Setup den Grund und was zu ändern ist (zum Beispiel wie
Sie Virtualisierung in der Firmware oder verschachtelte Virtualisierung in VMware oder Hyper-V
einschalten) und installiert nichts.

**4. Fertigstellen.** Lassen Sie „Olivares AI öffnen und den ersten Administrator erstellen“
aktiviert. Der Browser öffnet die Seite für den ersten Administrator mit bereits ausgefülltem
Einmal-Setup-Token. Das Token wird niemals angezeigt, gedruckt oder in ein Protokoll
geschrieben; es gelangt über die Adresse in den Browser, erscheint also für einen Moment in
der Befehlszeile des Browsers (wie jede geöffnete Adresse) und funktioniert genau einmal.
Fahren Sie fort mit [Ihre erste Stunde](/de/how-to/first-hour/).

Später öffnet **Olivares AI** im Startmenü die Konsole. Solange noch kein Administrator
existiert, öffnet es die Seite für den ersten Administrator mit einem frischen Token für den
Windows-Benutzer, der es installiert hat.

### Befehlszeile des Servers, Backups und Ordner

Die eigene Befehlszeile des Servers, `olivares`, läuft innerhalb seiner Linux-Umgebung.
Öffnen Sie sie als root aus PowerShell als Administrator:

```powershell
wsl -d Olivares -u root
```

Sie sind dort root und es gibt kein `sudo`: lassen Sie `sudo` bei den Linux-Befehlen auf den
anderen Seiten weg.

**Sichern.** Der laufende Server verzeichnet jedes Backup in seinem signierten Protokoll.
Melden Sie sich daher zuerst einmal an (es fragt nach E-Mail und Passwort) und führen Sie
dann den SQLite-Block aus [Sichern und Wiederherstellen](/de/how-to/backup-and-restore/) ohne
`sudo` aus:

```sh
olivares login
install -d -m 0700 /var/backups/olivares
olivares dr backup \
  --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

Ein Skript meldet sich mit `olivares login --email <you> --password-file -` oder
`--token-file <file>` an.

**Ein Ordner für die Benutzer des Servers.** Die Umgebung sieht die Windows-Laufwerke nicht,
daher wird der Ordner, den Sie in der Konsole registrieren (Dateien > Ordner hinzufügen),
darin angelegt und gehört dem Konto des Servers. In PowerShell als Administrator zum Beispiel:

```powershell
wsl -d Olivares -u root -- install -d -o olivares -g olivares /srv/projects
```

Fügen Sie dann `/srv/projects` unter Dateien > Ordner hinzufügen hinzu.

### Aktualisieren

Führen Sie das Setup der neueren Version aus. Es aktualisiert den Server direkt vor Ort und
behält Personen, Ordner, Geheimnisse und das Protokoll bei. Ein Setup, das älter ist als die
Version auf dem PC oder älter als die nach einer Deinstallation behaltenen Daten, verweigert
und ändert nichts.

### Deinstallieren

Einstellungen > Apps > Olivares AI > Deinstallieren. Es fragt, ob Ihre Daten behalten werden
sollen:

- **Ja** behält die Festplatte des Servers in `C:\ProgramData\Olivares AI\Kept data`. Eine
  erneute Installation von Olivares AI stellt sie wieder so her, wie sie war.
- **Nein** löscht alles, auch den Ordner `Olivares AI`, den der Startmenü-Eintrag jeder
  Person in ihrem `%LOCALAPPDATA%` angelegt hat. Das Deinstallationsprotokoll bleibt in
  `%TEMP%\OlivaresAI-uninstall.log`.

In beiden Fällen entfernt es das Programm, die Linux-Umgebung, den Startmenü-Eintrag, den
Start mit Windows, die Firewall-Regeln und die vertrauenswürdige Zertifizierungsstelle. WSL
selbst bleibt erhalten, da andere Programme es nutzen könnten.

### Unbeaufsichtigte Installation

Für die IT: Führen Sie das Setup von einer Eingabeaufforderung mit erhöhten Rechten aus,
angemeldet als der Windows-Benutzer, dem der Server gehören soll. Das Protokoll liegt in
`C:\ProgramData\Olivares AI\Logs`.

```powershell
.\OlivaresAI-Setup-<version>-x64.exe /quiet PUBLICHOST=ai.example.com
```

<!-- silent-options -->
| Option | Wirkung |
| --- | --- |
| `/quiet` | Kein Fenster (`/S` ist identisch). Windows startet selbst neu, wenn WSL 2 es benötigt, und das Setup schließt nach der erneuten Anmeldung desselben Benutzers ab. |
| `/S` | Dasselbe wie `/quiet`. |
| `/norestart` | Niemals neu starten. Der Exit-Code 3010 besagt, dass ein Neustart fällig ist; das Setup schließt bei der nächsten Anmeldung ab. |
| `/resume` | Wird vom Setup selbst nach dem Neustart verwendet. |
| `PUBLICHOST=<name>` | Der Name, den andere Maschinen eingeben und der im Serverzertifikat steht. Standard ist der Name dieses PCs. Passkeys benötigen einen DNS-Namen. |
| `LAN=` | `LAN=0`: nur dieser PC, keine Firewall-Regeln. Standard ist `1`, das lokale Netzwerk. |
| `AUTOSTART=` | `AUTOSTART=0`: nicht mit Windows starten. Standard ist `1`. |
| `OPEN=` | `OPEN=1`: Konsole am Ende öffnen. Standard ist `1` mit Fenster und `0` im Silent-Modus. |
| `LOG=<file>` | Das Setup-Protokoll in diese Datei schreiben. |
| `KEEPDATA=` | Für `uninstall.exe`: `KEEPDATA=0` löscht die Daten. Standard im Silent-Modus ist `1`, behalten. |
| `/D=<folder>` | Der Programmordner, als letzter Parameter auf der Zeile. Standard ist `C:\Program Files\Olivares AI`. |
<!-- /silent-options -->

Exit-Codes: `0` installiert, `3010` ein Neustart ist fällig, `1` fehlgeschlagen (die Ursache
steht im Protokoll), `2` abgebrochen. Unbeaufsichtigt deinstallieren mit
`"C:\Program Files\Olivares AI\uninstall.exe" /S`; dabei bleiben die Daten erhalten, sofern
Sie nicht `KEEPDATA=0` hinzufügen.

## Ein Befehl in PowerShell (install.ps1)

Dasselbe Ergebnis wie das Setup, über ein Skript statt eines Installers: `install.ps1` legt
den Linux-Build in eine eigene WSL-2-Distribution namens `Olivares`, startet ihn mit Windows,
macht ihn im LAN erreichbar und öffnet die Konsole im Browser. Die Anforderungen entsprechen
denen des obigen Setups.

Öffnen Sie PowerShell mit **Als Administrator ausführen** auf dem Desktop dieses PCs,
angemeldet als der Windows-Benutzer, dem der Server gehören soll, und führen Sie beide Zeilen
aus. Die erste erlaubt es Windows PowerShell 5.1, TLS 1.2 zu verwenden, was der Download
benötigt; PowerShell 7 braucht sie nicht, und dort schadet sie nicht.

```powershell
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
irm https://olivares.ai/olivares/install.ps1 | iex
```

Was es vor jeder Installation prüft: Die Debian-Basis ist Microsofts Debian-WSL-Image, das
abgelehnt wird, sofern sein SHA-256 nicht dem in Microsofts WSL-Distributionsmanifest
entspricht; Olivares AI ist das eigene `.deb`-Paket des Releases, das in der Distribution
erst installiert wird, nachdem cosign `checksums.txt` gegen die Identität des
Release-Workflows verifiziert hat und das Paket seiner dortigen Zeile entspricht, wie unter
Linux. Sie installieren cosign nicht selbst: Das Skript holt sich eine fixierte,
prüfsummenverifizierte Kopie innerhalb der Distribution. Es stoppt beim ersten Fehler und
nennt dessen Ursache. Eine erneute Ausführung ist sicher: Es behält die Distribution und ihre
Daten, installiert ein neueres Release über das alte und schreibt die Einstellungen neu.

Um Optionen zu übergeben, führen Sie das heruntergeladene Skript als Skriptblock aus:

```powershell
& ([scriptblock]::Create((irm https://olivares.ai/olivares/install.ps1))) -Network PortProxy
```

| Option | Standard | Was sie bewirkt |
| --- | --- | --- |
| `-Version` | das neueste Release | Das zu installierende Release als `MAJOR.MINOR.PATCH` (ab `1.0.0`<!-- release-fixed -->). |
| `-Network` | `Mirrored` | `Mirrored`: gespiegeltes WSL-Netzwerk (Windows 11 22H2 und neuer) und eine Hyper-V-Firewall-Regel. `PortProxy`: ein Windows-Port-Proxy zur Adresse der Distribution, bei jedem Start aktualisiert. `None`: nur dieser PC, unter `https://localhost:8443`. |
| `-PublicHost` | vollständiger Name dieses PCs | Der Name oder die Adresse, die andere Maschinen eingeben. Passkeys benötigen einen DNS-Namen; eine IP-Adresse funktioniert nur für die Passwortanmeldung. |
| `-Name` | `Olivares` | Der Name der WSL-Distribution. |
| `-Dir` | `%LOCALAPPDATA%\Olivares` | Der Ordner, der die Festplatte der Distribution enthält. |
| `-NoAutostart` | aus | Olivares AI nicht beim Windows-Start starten. |
| `-NoBrowser` | aus | Die Konsole am Ende nicht öffnen. |

Zum Entfernen entfernen Sie in PowerShell als Administrator die Startaufgabe, die
Netzwerkregeln und die Distribution. Das Aufheben der Registrierung der Distribution löscht
deren Festplatte samt allen Serverdaten; sichern Sie also zuerst
([Sichern und Wiederherstellen](/de/how-to/backup-and-restore/)). Bei einem anderen `-Name`
oder `-Dir` tragen Sie Ihre Werte in `$name` und `$dir` ein.

```powershell
$name = 'Olivares'; $dir = Join-Path $env:LOCALAPPDATA 'Olivares'
Unregister-ScheduledTask -TaskName "Olivares AI ($name)" -Confirm:$false -ErrorAction SilentlyContinue
Unregister-ScheduledTask -TaskName "Olivares AI ($name) port proxy" -Confirm:$false -ErrorAction SilentlyContinue
Get-NetFirewallHyperVRule -Name 'Olivares-AI' -ErrorAction SilentlyContinue | Remove-NetFirewallHyperVRule
Get-NetFirewallRule -DisplayName 'Olivares AI (WSL 2 port proxy)' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
foreach ($p in 8443, 8444) { netsh interface portproxy delete v4tov4 listenaddress=0.0.0.0 listenport=$p | Out-Null }
wsl --unregister $name
Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
```

Im Modus `Mirrored` hat das Skript außerdem `networkingMode=mirrored` und
`hostAddressLoopback=true` in `%USERPROFILE%\.wslconfig` gesetzt. Diese Einstellungen gelten
für jede WSL-Distribution, daher belässt die Entfernung sie; löschen Sie die beiden Zeilen
selbst, falls nichts anderes sie benötigt.

## Andere Methoden

| Methode | Wann verwenden |
| --- | --- |
| [Ein Befehl in PowerShell](#ein-befehl-in-powershell-installps1) | Sie möchten das Ergebnis des Setups über ein Skript oder benötigen dessen Optionen. |
| [WSL 2, Schritt für Schritt](#wsl-2-schritt-für-schritt) | Sie verwalten Ihre eigene WSL-Distribution. |
| [Docker Desktop und Compose](#docker-desktop-und-compose-unter-windows) | Docker Desktop ist bereits installiert. Die veröffentlichte Compose-Datei startet den Container. |
| [Das Server-ISO in einer virtuellen Maschine](#das-server-iso-in-hyper-v-oder-vmware) | Eine Organisation möchte ein Server-Image auf einem Windows-Host mit Hyper-V oder VMware Workstation. |

## WSL 2, Schritt für Schritt

Dasselbe Ergebnis in Ihrer eigenen Ubuntu-24.04-Distribution, einem System, das das
Release-Installations-Gate für das `.deb`-Paket qualifiziert (siehe
[Installationsqualifikation](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#installation-qualification)).

**1. Distribution installieren.** In PowerShell als Administrator. Starten Sie neu, falls
Windows danach fragt, öffnen Sie dann Ubuntu einmal und legen Sie den Linux-Benutzer an:

```powershell
wsl --install -d Ubuntu-24.04
```

**2. systemd aktivieren.** Das Paket startet den Server als systemd-Dienst. In der
Ubuntu-Shell:

```sh
ps -p 1 -o comm=
```

Wenn `systemd` ausgegeben wird, gehen Sie zu Schritt 3. Wenn etwas anderes ausgegeben wird,
fügen Sie die Einstellung hinzu (falls `/etc/wsl.conf` bereits einen Abschnitt `[boot]` hat,
setzen Sie die Zeile stattdessen dort ein), starten Sie die Distribution dann aus PowerShell
neu und öffnen Sie Ubuntu wieder:

```sh
printf '[boot]\nsystemd=true\n' | sudo tee -a /etc/wsl.conf
```

```powershell
wsl --shutdown
```

**3. Olivares AI installieren.** Führen Sie in der Ubuntu-Shell die Debian- und
Ubuntu-Blöcke aus dem
[Installationsabschnitt von INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#install)
aus. Sie verifizieren das Release vor der Installation, und das Paket startet den Dienst. Sie
benötigen `cosign` im `PATH`: Installieren Sie es zuerst aus den Releases des
Sigstore-Projekts, da die Blöcke ohne es abbrechen.

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} &&
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares_${tag}_linux_amd64.deb" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep " olivares_${tag}_linux_amd64.deb\$" checksums.txt | sha256sum -c &&
sudo apt-get update && sudo apt-get install -y ./olivares_${tag}_linux_amd64.deb && sudo systemctl enable --now olivares
```

**4. Setup-Token erzeugen und Konsole öffnen.** In der Ubuntu-Shell (das Journal zeigt das
Token niemals an):

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
sudo olivares doctor --mode system --data-dir /var/lib/olivares
```

Öffnen Sie dann in PowerShell die Konsole im Windows-Browser:

```powershell
Start-Process https://localhost:8443
```

In `doctor` bedeutet `session-confinement` `ok`, dass Sitzungen abgeschottet laufen, wie
unter Linux. Schlägt es fehl, wird eine Sitzung abgelehnt und niemals unabgeschottet
ausgeführt. Fahren Sie fort mit [Ihre erste Stunde](/de/how-to/first-hour/).

**5. Von einer anderen Maschine im LAN erreichen.** WSL 2 legt die Distribution standardmäßig
hinter NAT, und eine NAT-Adresse ist aus dem LAN nicht erreichbar. Nutzen Sie gespiegeltes
Netzwerk. In PowerShell:

```powershell
Add-Content "$env:USERPROFILE\.wslconfig" "[wsl2]`nnetworkingMode=mirrored`n[experimental]`nhostAddressLoopback=true"
wsl --shutdown
```

Falls `.wslconfig` bereits einen Abschnitt `[wsl2]` oder `[experimental]` hat, setzen Sie die
Zeile stattdessen darunter. `hostAddressLoopback` lässt diesen PC den Server genau wie die
anderen Maschinen unter seinem eigenen Namen erreichen. Der gespiegelte Modus sitzt hinter
der Hyper-V-Firewall, die eingehenden Verkehr standardmäßig ablehnt. Erlauben Sie die beiden
Ports in PowerShell als Administrator:

```powershell
New-NetFirewallHyperVRule -Name Olivares -DisplayName "Olivares AI (WSL 2)" -Direction Inbound `
  -VMCreatorId '{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}' -Protocol TCP -LocalPorts 8443,8444 -Action Allow
```

Teilen Sie dem Server die Adresse mit, die Benutzer eingeben (siehe
[die Adresse, unter der ein Browser die Konsole erreicht](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#the-address-a-browser-reaches-the-console-at)).
Verwenden Sie den vollständigen DNS-Namen des Windows-PCs, damit Passkeys funktionieren, oder
`<pc-name>.local`, wenn er keine Domäne hat (eine IP-Adresse dient nur der
Passwortanmeldung). In der Ubuntu-Shell:

```sh
echo 'OLIVARES_PUBLIC_URL=https://<windows-dns-name>:8443' | sudo tee -a /etc/olivares/olivares.env
sudo systemctl restart olivares
```

Öffnen Sie fortan auch auf diesem PC `https://<windows-dns-name>:8443`: Ein Passkey gehört zu
dem Namen, unter dem er erstellt wurde, und einer, der unter `https://localhost:8443` erstellt
wurde, funktioniert nicht unter dem Namen des PCs. Folgen Sie dann
[Ihrer ersten Stunde](/de/how-to/first-hour/) von der anderen Maschine aus.

Ist der Windows-Build älter als 22621 oder funktioniert der gespiegelte Modus nicht, nutzen
Sie einen Port-Proxy auf dem standardmäßigen NAT-Setup. Entfernen Sie zuerst die Zeile
`networkingMode=mirrored`. In PowerShell als Administrator:

```powershell
$wsl = ((wsl -d Ubuntu-24.04 hostname -I).Trim() -split ' ')[0]
foreach ($port in 8443, 8444) {
  netsh interface portproxy add v4tov4 listenaddress=0.0.0.0 listenport=$port connectaddress=$wsl connectport=$port
}
New-NetFirewallRule -DisplayName "Olivares AI (WSL 2)" -Direction Inbound -Protocol TCP -LocalPort 8443,8444 -Action Allow
```

Die Distribution erhält bei jedem WSL-Start eine neue Adresse; wiederholen Sie daher die erste
Zeile und die Schleife nach jedem Start.

**6. Mit Windows starten.** Eine WSL-2-Distribution läuft nur, solange etwas sie offenhält.
Eine geplante Aufgabe hält sie ab dem Systemstart offen, bevor sich jemand anmeldet. In
PowerShell als Administrator:

```powershell
$action = New-ScheduledTaskAction -Execute wsl.exe -Argument '-d Ubuntu-24.04 --exec /usr/bin/sleep infinity'
$trigger = New-ScheduledTaskTrigger -AtStartup
$principal = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType S4U
Register-ScheduledTask -TaskName 'Olivares AI (WSL 2)' -Action $action -Trigger $trigger -Principal $principal
```

## Docker Desktop und Compose unter Windows

Erfordert Docker Desktop for Windows mit dem WSL-2-Backend sowie Git (siehe
[Git](https://git-scm.com/downloads)). Docker Desktop hat eigene Lizenzbedingungen: Lesen Sie
diese, bevor Sie es beruflich nutzen. Dieser Weg führt den Compose-Stack aus `deploy/compose/`
aus einem Klon des Repositorys aus, ohne den AppArmor-Schritt, den ein Linux-Host ausführt:
Dieser Schritt prüft auf eine Datei, die nur ein Linux-Host hat, und ein Windows-Host hat
keinen Ort, in den ein Profil geladen werden könnte.

**1. Stack starten.** In PowerShell, bei laufendem Docker Desktop. Der Klon nimmt das Tag des
neuesten Releases, sodass die Compose-Datei zum Release passt:

```powershell
$tag = (curl.exe -fsSI -o NUL -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) -replace '.*/'
if (-not $tag) { throw "could not read the latest release" }
git clone --depth 1 --branch $tag https://github.com/olivaresai/olivares.git
cd olivares
$name = [string][System.Net.Dns]::GetHostEntry('').HostName
if (-not $name) { throw 'this PC has no name: give it one, or the name IT gives it in DNS, and run this block again' }
if (-not ((Test-Path deploy/compose/.env) -and (Select-String -Quiet -Pattern '^OLIVARES_PUBLIC_URL=' -Path deploy/compose/.env))) {
  Add-Content deploy/compose/.env "OLIVARES_PUBLIC_URL=https://$($name.ToLowerInvariant()):8443"
}
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

Die `Add-Content`-Zeile schreibt die Adresse, die andere Maschinen öffnen, in
`deploy/compose/.env`: den vollständigen Namen dieses PCs, wie Windows ihn auflöst.
`Test-Path` steht zuerst, weil ein frischer Klon noch keine `.env` besitzt und Windows
PowerShell 5.1 `Select-String` bei einer fehlenden Datei selbst mit
`-ErrorAction SilentlyContinue` abbricht; in PowerShell 7 funktioniert der Block genauso. Bei
erneuter Ausführung behält der Block die geschriebene Zeile bei. Innerhalb des Containers
sieht der Server nur den eigenen Namen des Containers, daher folgen sein Zertifikat, die
ausgegebene Adresse und seine Passkeys `OLIVARES_PUBLIC_URL`, während `https://localhost:8443`
auf diesem PC weiterhin funktioniert. Passkeys benötigen diesen Namen: Ein Passkey gehört zu
einem Namen, niemals zu einer IP-Adresse; stünde hier also eine Adresse, ließe sich kein
Passkey registrieren oder verwenden, nicht einmal auf localhost. Andere Maschinen müssen den
Namen auflösen können: über das DNS des Netzwerks (bitten Sie die IT um einen Eintrag) oder
die hosts-Datei jeder Maschine. Um einen anderen Namen zu verwenden, bearbeiten Sie diese
Zeile vor `up`.

**2. Setup-Token auslesen und Konsole öffnen:**

```powershell
docker compose -f deploy/compose/docker-compose.yml logs olivares | Select-String -Context 0,20 'FIRST-BOOT SETUP'
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares doctor
Start-Process https://localhost:8443
```

In `doctor` bedeutet `session-confinement` `ok`, dass Sitzungen abgeschottet laufen, wie
unter Linux. Schlägt es fehl, bietet der Kernel von Docker Desktop kein Landlock: Die Konsole
und die API funktionieren, und eine Sitzung wird abgelehnt und niemals unabgeschottet
ausgeführt (siehe Sitzungsabschottung unter Docker Desktop in `deploy/compose/README.md`).

**3. In einem Projektordner arbeiten.** Setzen Sie den Ordner vor `up` in demselben
PowerShell-Fenster auf einen eigenen Ordner unter einem Pfad, den Docker Desktop freigibt:

```powershell
$env:OLIVARES_PROJECT_DIR = 'C:\Users\you\code\my-app'
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

Testen Sie anschließend einmal mit dem zu verwendenden Ordner, dass der Container-Benutzer
darin schreiben kann:

```powershell
docker run --rm --user 65532:65532 -v "${env:OLIVARES_PROJECT_DIR}:/project" --entrypoint touch `
  (docker compose -f deploy/compose/docker-compose.yml config --images) /project/.olivares-write-test
Remove-Item "$env:OLIVARES_PROJECT_DIR\.olivares-write-test"
```

`Permission denied` bedeutet, dass eine Sitzung den Ordner lesen, aber nicht ändern kann.
Weiten Sie zur Behebung nicht die Berechtigungen des Ordners aus. Siehe
„Work on a host project folder“ in `deploy/compose/README.md`.

**4. Von einer anderen Maschine im LAN erreichen.** Docker Desktop veröffentlicht die Ports auf
jeder Windows-Schnittstelle, und die Windows-Firewall entscheidet, wer hereinkommt. Die
Adresse, die andere Maschinen öffnen, ist jene, die Schritt 1 in `deploy/compose/.env`
geschrieben hat. Öffnen Sie die beiden Ports wie das Setup in privaten und Domänennetzwerken
in PowerShell als Administrator:

```powershell
New-NetFirewallRule -DisplayName "Olivares AI (Docker Desktop)" -Direction Inbound -Protocol TCP -LocalPort 8443,8444 -Action Allow -Profile Domain,Private
```

Die Regel lässt ein Netzwerk geschlossen, das Windows als öffentlich einstuft. Können andere
Maschinen diesen PC nicht erreichen, prüfen Sie die Kategorie seines Netzwerks unter
Einstellungen > Netzwerk und Internet > (Ihre Verbindung) > Eigenschaften und stellen Sie es
auf **Privates Netzwerk**, sofern es ein vertrauenswürdiges Netzwerk ist.

**Mit Windows starten.** Die Compose-Datei setzt `restart: unless-stopped`, sodass Docker den
Container bei jedem Start der Docker-Engine wieder startet, sofern Sie ihn nicht mit
`docker compose stop` oder `down` gestoppt haben. Docker Desktop startet bei der Anmeldung
einer Person, nicht beim Systemstart. Stellen Sie es so ein, dass es bei Ihrer Anmeldung
startet (Settings, General).

## Das Server-ISO in Hyper-V oder VMware

Olivares AI Server ist ein Linux-Image, das Olivares AI Community auf AlmaLinux 10 installiert
und beim ersten Start hochfährt. Es benötigt eine CPU mit x86-64-v3 (geben Sie dem Gast in
einer virtuellen Maschine die CPU des Hosts), 2 vCPUs, 2 GiB Arbeitsspeicher, 12 GiB
Festplatte und während der Installation ein Netzwerk: Das Installationsprogramm lädt seine
Pakete herunter.

**1. Image herunterladen und prüfen.** Laden Sie das ISO und `SHA256SUMS-server` eines
Releases von [downloads.olivares.ai/server](https://downloads.olivares.ai/server/) (das
neueste ist als «latest» markiert) in einen Ordner herunter, zum Beispiel `C:\iso`. Die
Seite des Releases unter [Server releases](https://github.com/olivaresai/olivares-server/releases)
auf GitHub enthält dieselbe Prüfsummendatei, die Release-Notes und einen Link zu jedem
Image. Führen Sie den Prüfsummen-Block von
[Ein Release verifizieren](/de/how-to/verify-a-release/#ein-server-image-verifizieren) in einer
[WSL-2](#wsl-2-schritt-für-schritt)-Shell in diesem Ordner aus (`cd /mnt/c/iso`). Fahren Sie
nur fort, wenn das ISO `OK` meldet.

**2a. Hyper-V.** Erfordert Windows 11 Pro, Enterprise oder Education mit aktiviertem Hyper-V
sowie einen externen virtuellen Switch (Hyper-V-Manager, Manager für virtuelle Switches),
damit das LAN die VM erreicht. Ersetzen Sie in PowerShell als Administrator
`<external switch>` durch dessen Namen:

```powershell
$name = 'olivares-server'
New-VM -Name $name -Generation 2 -MemoryStartupBytes 2GB -NewVHDPath "C:\Hyper-V\$name.vhdx" `
  -NewVHDSizeBytes 12GB -SwitchName '<external switch>'
Set-VMProcessor -VMName $name -Count 2
Add-VMDvdDrive -VMName $name -Path 'C:\iso\olivares-appliance-server-amd64.iso'
Set-VMFirmware -VMName $name -SecureBootTemplate MicrosoftUEFICertificateAuthority `
  -FirstBootDevice (Get-VMDvdDrive -VMName $name)
Start-VM -Name $name
vmconnect.exe localhost $name
```

Arbeitsspeicher und Festplatte sind die obigen Mindestwerte. Geben Sie einem Server, den Sie
dauerhaft betreiben, mehr von beidem.

**2b. VMware Workstation.** Erstellen Sie eine virtuelle Maschine aus dem ISO mit diesen
Einstellungen: ein Linux-Gast des Typs 64-Bit-Kernel 6.x, UEFI-Firmware, 2 Prozessoren, 2 GiB
Arbeitsspeicher, eine 12-GiB-Festplatte und ein Bridged-Netzwerkadapter (VM, Settings,
Network Adapter, Bridged). Schalten Sie sie dann ein.

**3. Installieren, dann Konsole öffnen.** Das Installationsprogramm bittet Sie, ein
root-Passwort festzulegen oder root gesperrt zu lassen und den angelegten Administrator zu
verwenden. Ein leerer Hostname wird zu `olivares`. Nachdem das installierte System gebootet
hat, öffnen Sie `https://<address of the VM>:8443` von jeder Maschine im LAN und folgen
[Ihrer ersten Stunde](/de/how-to/first-hour/).
