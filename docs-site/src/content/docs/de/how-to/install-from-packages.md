---
title: Aus einem Paket installieren
description: >-
  Installieren Sie Olivares AI aus der .deb-, .rpm- oder .apk-Datei auf einem
  gehärteten Linux-Host: prüfen Sie die Release, bevor Sie ihr vertrauen, betreiben
  Sie sie unter der mitgelieferten systemd-Unit oder auf Alpine unter OpenRC,
  schließen Sie Ihre erste Quelle an und aktualisieren Sie — online, gepinnt oder
  vollständig air-gapped.
draft: false
---

Olivares AI stellt `.deb`-, `.rpm`- und `.apk`-Pakete für `linux/amd64` und `linux/arm64` bereit. Prüfen Sie jedes Paket vor der Installation anhand der signierten `checksums.txt`.

:::note[Veröffentlichte Paketnamen]
Jede GitHub-Release veröffentlicht `.deb`-, `.rpm`- und `.apk`-Artefakte für
`amd64` und `arm64`, zusammen mit `checksums.txt`, `checksums.txt.sig` und
`checksums.txt.pem`. Die Befehle unten verwenden die `amd64`-Dateinamen;
ersetzen Sie `amd64` auf einem 64-Bit-ARM-Host durch `arm64`.

**Qualifikation des Installers.** Wenn eine Release veröffentlicht wird, installiert die CI sie
mit dem verifizierten Shell-Installer (`install.sh`) und führt dessen Dienst- und Doctor-Prüfungen
in Container-Userlands von Debian stable, Ubuntu 24.04 LTS, Fedora, openSUSE Leap und Alpine
sowie auf macOS 14 aus. Diese Qualifikation zertifiziert nicht die Installation über den nativen
Paketmanager: Eine Paketdatei mit `apt`, `dnf`, `pacman` oder `apk` zu installieren, wie es
diese Anleitung tut, gehört nicht dazu.

**Das Paket-Repository.** Signierte APT- (`deb822`), DNF- (`rpm-md`) und APK-Paket-Repositories
sind unter `https://packages.olivares.ai` live (OpenPGP-Fingerabdruck
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`; APK-Schlüssel `olivares-packages-apk.rsa.pub`).
Abschnitt 6 zeigt, wie Sie es auf einem Host hinzufügen. Die verifizierten GitHub-Release-Artefakte
unten bleiben als direkter Rückfallpfad verfügbar.

**Qualifizierte Host-Systeme.** Das Release-Installations-Gate qualifiziert ausschließlich die in
`packaging/supported-systems.json` aufgeführten Host-Systeme: AlmaLinux 10, Rocky Linux 10,
Red Hat Enterprise Linux 10 (UBI), Fedora 44 und 45, openSUSE Leap 16.0, Debian 12 und 13 sowie
Ubuntu 24.04 und 26.04. Die Pakete `.apk` (Alpine) und `.pkg.tar.zst` (Arch) unten sind
veröffentlichte Release-Pakete außerhalb dieser qualifizierten Liste.
:::

Das ist der Weg für einen normalen Linux-Host, auf dem die Engine als Dienst laufen
soll, nicht in einem Container. Debian, Ubuntu und AlmaLinux 10 verwenden
standardmäßig **systemd**. Alpines Standard-Init ist **OpenRC**, nicht systemd. Für
Container siehe [Mit Docker bereitstellen](/de/how-to/docker-deployment/); für einen
Host ohne Ausgangsroute
[In einer air-gapped Umgebung installieren](/de/how-to/air-gap-install/), auf die
diese Seite beim Aktualisierungsschritt zurückverweist.

## 1. Prüfen Sie die Release, bevor Sie ihr vertrauen

Weil Olivares AI auf Ihren Hosts läuft, ist die Build-Pipeline Teil des Vertrauensmodells, daher
fordert hier nichts Sie auf, den Download auf Treu und Glauben zu nehmen. Legen Sie
das Paket, `checksums.txt` und die Signatur in ein Verzeichnis und führen Sie den
Prüfer **aus diesem Verzeichnis** aus:

```bash
# The verifier is in a source checkout of the release tag, not a release asset; running it
# trusts the checkout. Without one, INSTALL.md shows the cosign + sha256sum commands.
# keyless / Sigstore (default; reaches Rekor over the network)
/path/to/olivares/scripts/verify-release.sh
```

Releases werden schlüssellos signiert und veröffentlichen keinen öffentlichen cosign-Schlüssel;
verwenden Sie für Pakete aus einem Release daher den schlüssellosen Befehl. Er benötigt
Sigstore-Trusted-Root-Material, das cosign abruft, sofern es nicht bereits zwischengespeichert
ist. `--offline` entfernt nur die Rekor-Abfrage; die Prüfung wird dadurch nicht netzwerkfrei.
`--key` gilt nur für Dateien, die mit einem privaten Schlüssel unter Ihrer Kontrolle signiert
wurden, und den öffentlichen Schlüssel müssen Sie getrennt von den geprüften Dateien beziehen.

Was jeder Schritt prüft, wie er sich bei einer Teil-Release verhält und wie Sie das
Container-Image stattdessen prüfen, steht in
[Prüfen Sie, was Sie heruntergeladen haben](/de/how-to/verify-a-release/).

## 2. Installieren Sie das Paket

Die drei Paketformate tragen die Binärdatei unter `/usr/bin/olivares`, eine
kommentierte Umgebungsdatei unter `/etc/olivares/olivares.env` (`config|noreplace`),
das Datenverzeichnis `/var/lib/olivares` und die Lizenztexte unter
`/usr/share/doc/olivares/`. `.deb` und `.rpm` liefern die gehärtete **systemd**-Unit.
Die `.apk` legt eine ausführbare **OpenRC**-Unit
unter `/etc/init.d/olivares` ab, mit einem expliziten `package-init`-Stempel, damit die
Hooks nicht aus dem Vorhandensein von `systemctl` auf dem Host raten. Die Linux-Archive
tragen dieselben Dienst-Adapter: `scripts/install-service.sh` und `packaging/service/`.

Installieren Sie aus dem signierten Paket-Repository (`https://packages.olivares.ai`,
OpenPGP-Fingerabdruck `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`):

```bash
# AlmaLinux 10 (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

In einer POSIX-Shell ausführen (`bash`, `sh` oder `zsh`; nicht `fish`).

Oder installieren Sie direkt aus der in Schritt 1 geprüften Paketdatei, in einem Verzeichnis ohne
Paketdateien eines anderen Release:

```bash
# Debian / Ubuntu
sudo apt-get update && sudo apt-get install -y ./olivares_*_linux_amd64.deb

# RHEL / AlmaLinux / Fedora
# Mit dem SELinux-Richtlinienpaket, das das rpm auf einem Host mit der targeted-Richtlinie von SELinux verlangt
sudo dnf install -y ./olivares-selinux_*_linux_noarch.rpm ./olivares_*_linux_amd64.rpm

# openSUSE Leap 16 (SELinux's targeted policy too). The release signs checksums.txt, not each rpm:
# --allow-unsigned-rpm only after the cosign and sha256sum checks
sudo zypper install -y --allow-unsigned-rpm ./olivares-selinux_*_linux_noarch.rpm ./olivares_*_linux_amd64.rpm

# Arch Linux (nur amd64; den Dienst wie unten gezeigt starten)
sudo pacman -U ./olivares_*_linux_amd64.pkg.tar.zst

# Alpine (als root)
apk add --allow-untrusted ./olivares_*_linux_amd64.apk
```

Unter Alpine bleibt ein aus der Datei installiertes Paket auf seiner Version: `apk upgrade olivares` gibt `OK` aus und
ändert nichts. Um aus dem signierten Repository zu aktualisieren, fügen Sie es wie unten gezeigt hinzu und führen Sie
dann einmal als root `apk add olivares` aus. Die installierte Version bleibt dabei erhalten, und ab dann aktualisiert
`apk upgrade olivares` sie.

Das Arch-Linux-Paket wird nur für `amd64` veröffentlicht und liegt weder in den Arch-Repositorys noch im AUR.
Es enthält dieselbe Binärdatei und die systemd-Unit unter `/usr/lib/systemd/system/olivares.service`, legt
`/etc/olivares/olivares.env` aus dem mitgelieferten Beispiel an, wenn es keine gibt, hängt von `git` und
`passt` ab und startet den Dienst nie.

Das `.rpm` setzt `bubblewrap` voraus, das die eigene Sandbox von Grok Build ausführt, auf jedem System außer RHEL,
wo es `bubblewrap` nur empfiehlt: Die Repositorys des RHEL-10-UBI-Images enthalten es nicht. dnf installiert ein
empfohlenes Paket, wo ein aktiviertes Repository es enthält; wo keines es enthält, installiert und startet das
Produkt ohne es, und eine Grok-Build-Sitzung wird abgelehnt, mit dem Namen des Pakets, bis Sie `bubblewrap`
installieren.

Die Installation **erzeugt den Systembenutzer und die Gruppe `olivares`** (mit
`/usr/sbin/nologin` als Shell und `/var/lib/olivares` als Home), erzeugt
`/var/lib/olivares` mit Modus `0750` im Besitz dieses Benutzers und erzeugt
`/etc/olivares`. systemd-Pakete laden systemd neu, wenn `systemctl` vorhanden ist;
eine neue `.deb`- oder `.rpm`-Installation auf einem laufenden systemd-Host aktiviert und startet den Dienst zusätzlich, sodass er sofort antwortet, und gibt die Adresse aus, die Sie von einem anderen Rechner öffnen, den SHA-256 der Zertifizierungsstelle des Servers und den Befehl, der das einmalige Einrichtungs-Token erzeugt. In einem chroot, einem Container-Build oder einem Installer, bei maskierter Unit und bei einem OpenRC-`.apk`, das den Dienst nie aktiviert oder startet, wird nichts gestartet. Ein Upgrade startet einen laufenden Dienst nach einem Snapshot vor der Migration neu und lässt einen gestoppten gestoppt. Siehe auch [was das Paket nicht tut](#8-was-das-paket-nicht-tut).

### Engine starten

Auf Debian, Ubuntu, AlmaLinux, Rocky Linux, Fedora und openSUSE Leap hat eine Neuinstallation auf einem laufenden
systemd-Host den Dienst bereits gestartet: `systemctl status olivares` zeigt ihn. Wo das Paket ihn nicht gestartet hat
(in den oben genannten Fällen) und unter Arch Linux, dessen Paket den Dienst nie aktiviert oder startet:

```bash
sudo systemctl enable --now olivares
```

Auf **OpenRC** (`.apk` aus diesem Quellbaum):

```bash
rc-update add olivares default && rc-service olivares start
```

Bei einem systemd-Paket steht das einmalige Einrichtungs-Token in keinem Log und nicht im Journal: Erzeugen Sie es auf Ihrem Terminal als root mit `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`. Derselbe Befehl erzeugt ein neues, solange noch kein Administrator existiert. Unter OpenRC schreibt der erste Start das Token nach `/var/log/olivares.log`, das nur root und das Konto `olivares` lesen (0640); als root: `sed -n '/FIRST-BOOT SETUP/,/========================/p' /var/log/olivares.log`. Zusätzliche Flags in `OLIVARES_EXTRA_ARGS` werden mit deaktiviertem Globbing
angehängt und an Leerzeichen getrennt; verschachtelte Anführungszeichen werden nicht
interpretiert, und die Env-Datei wird nicht als Shell ausgewertet.

### Ports in einer Host-Firewall öffnen

Der Dienst lauscht auf allen Schnittstellen: Port 8443 für Konsole und API und Port 8444 für den gRPC-Listener, den Collector nutzen. Das Paket öffnet nichts in einer Host-Firewall. Auf einem Host mit firewalld, dem Standard einer Server-Installation von AlmaLinux 10, bleibt die Konsole von einem anderen Rechner aus unerreichbar, bis Sie die Ports öffnen. Die Pakete `.deb` und `.rpm` liefern einen firewalld-Dienst namens `olivares` (`/usr/lib/firewalld/services/olivares.xml`, 8443/tcp und 8444/tcp):

```bash
sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
```

Auf einem Host mit ufw liefert das `.deb` ein Anwendungsprofil namens «Olivares AI» (`/etc/ufw/applications.d/olivares`, 8443,8444/tcp):

```bash
sudo ufw allow 'Olivares AI'
```

Die Installationsmeldung einer Neuinstallation gibt den passenden Befehl aus, wenn firewalld oder ufw läuft und keinen der beiden Ports zulässt. Führen Sie bei einer Paketinstallation `sudo olivares doctor` aus, damit die Systeminstallation statt Ihres persönlichen Benutzerverzeichnisses geprüft wird; die Prüfung `host-firewall` (nicht erforderlich) warnt, wenn die Host-Firewall die Ports geschlossen hält, und nennt den Befehl, meldet `unknown`, wenn sie die Firewall ohne root nicht lesen kann, und `not_applicable`, wenn die Listener nur auf Loopback lauschen. Browser brauchen nur 8443.

## 3. Die gehärtete systemd-Unit

Die mitgelieferte systemd-Unit führt die Engine als unprivilegierten Benutzer
`olivares` mit einer einzigen Capability aus — derjenigen, mit der die Konsole auf einem Port
unterhalb von 1024 wie 443 lauschen kann (`olivares port set 443`):
`CapabilityBoundingSet=CAP_NET_BIND_SERVICE` und
`AmbientCapabilities=CAP_NET_BIND_SERVICE`. Die Engine behält sie für ihre eigenen Listener und
entfernt sie beim Start aus dem, was sie weitergibt, sodass die Shell einer Person, ein
Agenten-Tool oder `git` keinerlei Capability hält; `NoNewPrivileges=true` verhindert, dass
etwas von ihr Gestartetes eine hinzugewinnt. Darüber hinaus trägt sie `ProtectSystem=full` (`/usr`,
`/boot`, `/efi` und `/etc` sind schreibgeschützt), `PrivateDevices=true` mit genau einem zurückgegebenen Gerät, `BindPaths=-/dev/net/tun` und `DeviceAllow=/dev/net/tun rw` (das TUN-Gerät, das die Route einer Sitzung in Ihr Netzwerk braucht; Lesen und Schreiben, kein anderes Gerät),
`ProtectClock=true`, `ProtectKernelModules=true`,
`ProtectControlGroups=true`, `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing`, `RestrictNamespaces=user net mnt pid ipc uts`
(eine Session erhält ihren eigenen User- und Netzwerk-Namespace, und der Helfer, der die
Git-Hooks und die Konfiguration eines Ordners schreibgeschützt hält, einen eigenen
Mount-Namespace, in dem der Syscall-Filter `mount` erlaubt; auf einem Server mit zwei oder
mehr Personen erhält jede Session zusätzlich einen eigenen PID- und IPC-Namespace, in dem sie
nur ihre eigenen Prozesse sieht; pasta, die Route einer Sitzung in Ihr Netzwerk, legt seinen eigenen Dienst in einen UTS-Namespace; jeder andere Namespace-Typ wird verweigert), `RestrictSUIDSGID=true`, `RestrictRealtime=true`,
`LockPersonality=true`, `SystemCallArchitectures=native`, einen
`@system-service`-Syscall-Filter, der `@privileged` und `@resources` entfernt und dann namentlich wieder zulässt, was der Sitzungs-Helfer und die Werkzeuge einer Person brauchen (`capset`, `mount`, `setpriority`, `pivot_root` und `umount2` für pasta in seinem eigenen Mount-Namespace, die `chown`- und `setuid`-Familien, `setgroups`, `setrlimit`, `sched_setaffinity` und `ioprio_set`; der Kernel verweigert weiterhin jede Verwendung, die eine Capability braucht, die die Unit nie vergibt), und `UMask=0027`.


Die Unit setzt weder `ProtectKernelTunables=` noch `ProtectKernelLogs=`. Jede der beiden überdeckt
Einträge von `/proc`, und der Kernel verweigert einer Session dann ein eigenes `/proc`: Auf einem
Server mit zwei oder mehr Personen würde keine Session starten. Was die beiden Zeilen außerhalb von
`/proc` leisteten, bleibt: `/sys/fs/bpf`, `/sys/kernel/debug` und `/sys/kernel/tracing` bleiben schreibgeschützt, die Unit hat
kein `/dev/kmsg`, und ihr Syscall-Filter enthält kein `syslog`. Die Messung steht in
[SECURITY.md](https://github.com/olivaresai/olivares/blob/main/SECURITY.md).

Die Unit verbirgt **keine** Home- oder temporären Verzeichnisse und erlaubt ausführbaren
Speicher: Sie setzt `ProtectHome=false`, `PrivateTmp=false` und
`MemoryDenyWriteExecute=false`. Die Engine erreicht alles, was die normalen Dateirechte
dem Konto `olivares` erlauben, auch `/home`, `/tmp` und `/var/tmp`, damit die Ordner, die
Sie für Sessions wählen, erreichbar bleiben. Die Eingrenzung erfolgt stattdessen pro
Session: Bevor ein Agenten-Tool oder ein stdio-MCP-Server startet, wendet die Engine eine
Landlock-Richtlinie an, die ihm das Schreiben in seinen Session-Ordner, sein Tool-Home und
sein temporäres Verzeichnis erlaubt und das Datenverzeichnis der Engine, `/etc/olivares`
und die eigenen Zugangsdaten des Engine-Kontos nie erreichen lässt. Node/V8-Agenten- und
MCP-Laufzeiten brauchen ausführbaren JIT-Speicher, deshalb
`MemoryDenyWriteExecute=false`. Auf einem Kernel ohne Landlock verweigert die Engine den
Start von Sessions; `olivares doctor` nennt den Grund.

Ein Drop-in (`systemctl edit olivares`) kann die Unit verschärfen:

```ini
[Service]
# ProtectSystem=strict: das ganze Dateisystem schreibgeschützt außer dem Datenverzeichnis
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
MemoryDenyWriteExecute=true
```

Dann
funktionieren Session-Ordner unter Home-Verzeichnissen oder `/tmp` und JIT-basierte Tools
nicht mehr, und bei schreibgeschütztem Dateisystem braucht jeder Session-Ordner außerhalb
des Datenverzeichnisses eine eigene `ReadWritePaths=`-Zeile.

Auf Alpine greifen diese systemd-Direktiven nicht: Die `.apk` läuft unter OpenRC. Sie
verwendet das Konto `olivares`, schreibt das Erststart-Token nach `/var/log/olivares.log`
und setzt keine systemd-Sandbox-Direktiven um.

**Die Listener nehmen standardmäßig Verbindungen aus dem Netz an** — `--listen=:8443`
für HTTP (REST plus eingebettete Konsole) und `--grpc-listen=:8444` für gRPC, der
Dual-Stack-Wildcard. Dies ist ein Server, und was ihn schützt, ist TLS an, keine
Standard-Anmeldedaten und ein einmalig verwendbares Setup-Token. Beschränken Sie ihn
bewusst mit `OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` in
`/etc/olivares/olivares.env` — diese Flags werden nach den eigenen der Unit angehängt, und
das spätere gewinnt — und stellen Sie Ihre eigene TLS-Terminierung davor. Für
IPv6-Loopback verwenden Sie `--listen=[::1]:8443`.

### Ausführbares Scratch-Dateisystem

Das ist der Fehler, den man auf einem systemd-Host im Voraus kennen sollte, weil das
Symptom die Ursache nicht nennt.

Out-of-process-First-Party-Connectoren werden **in der Binärdatei eingebettet**
mitgeliefert. Beim Boot extrahiert die Engine die benötigten in privates Scratch und
führt sie als Unterprozesse aus. Wenn `TMPDIR` nicht gesetzt ist, wird Scratch unter
`<data-dir>/tmp` angelegt; nur ein nicht beschreibbares Datenverzeichnis lässt die
Engine auf das System-Temp-Verzeichnis zurückfallen. Ein explizites `TMPDIR` gewinnt
immer.

Der mitgelieferte systemd-Dienst verwendet daher standardmäßig
`/var/lib/olivares/tmp`, nicht `/tmp`. Prüfen Sie den Mount, der das ausführbare
Scratch tatsächlich hält:

```bash
check_scratch_mount() {
  target=${1:-/var/lib/olivares}
  opts=$(findmnt -no OPTIONS --target "$target") || {
    printf '%s\n' "cannot read mount options for $target (missing path or permission)" >&2
    return 1
  }
  [ -n "$opts" ] || {
    printf '%s\n' "mount options for $target are unknown" >&2
    return 1
  }
  case ",$opts," in
    *,noexec,*) printf '%s\n' 'noexec — set TMPDIR' ;;
    *) printf '%s\n' 'exec-capable — nothing to do' ;;
  esac
}
check_scratch_mount /var/lib/olivares
```

Wenn dort `noexec` steht, zeigen Sie `TMPDIR` auf ein Verzeichnis, das der Benutzer
`olivares` schreiben kann **und** das auf einem ausführbaren Mount liegt:

```bash
sudo install -d -o olivares -g olivares -m 0750 /run/olivares-exec-tmp
sudo systemctl edit olivares      # creates a drop-in; do not edit the shipped unit
```

```ini
[Service]
Environment=TMPDIR=/run/olivares-exec-tmp
ReadWritePaths=/run/olivares-exec-tmp
```

Dann neu starten. Wenn ein Exec mit `EACCES` oder `ENOEXEC` abgelehnt wird, nennt der
Fehler der Engine den Extraktions-Mount und die zwei Umplatzierungssteuerungen
(`TMPDIR` und data-dir); er meldet einen noexec-Mount nicht als fehlenden Connector.

Verwenden Sie `systemctl edit`, niemals eine direkte Bearbeitung von
`/usr/lib/systemd/system/olivares.service`: diese Datei gehört zum Paket und ein
Upgrade ersetzt sie.

## 4. Erster Start: `olivares quickstart`

`quickstart` ist `serve` mit freundlichen Vorgaben und einem geführten Banner. Es
erfindet niemals Standard-Anmeldedaten; es verweist Sie auf die eingebettete Konsole,
um den ersten Administrator mit einem **Einmal-Token** anzulegen.

Wenn Sie bereits unter der mitgelieferten systemd-Unit dienen, führen Sie
`quickstart` nicht aus — **das Journal zeigt das Setup-Token nie** (auch andere Konten als root lesen es); erzeugen Sie es als root in Ihrem Terminal, es wird einmal ausgegeben:

```bash
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

Wenn Sie `serve` im Vordergrund gestartet haben (Standard-Alpine), steht dasselbe Banner
auf stdout.

Öffnen Sie die Konsole unter `https://127.0.0.1:8443` (beim ersten Start wird ein
selbstsigniertes Zertifikat erzeugt), legen Sie das Token vor und erstellen Sie den
Administrator. Das Token ist einmalig.

Auf einer Workstation, um ohne Dienstinstallation umzusehen, macht
`olivares quickstart` dasselbe im Vordergrund mit `--listen`/`--grpc-listen`/`--data-dir`,
falls Sie die Vorgaben verschieben müssen.

### Die CLI auf dem Server

Das eigene Konto des Dienstes besitzt `/var/lib/olivares` und braucht keine Anmeldung: Seine
Befehle erreichen die Engine als lokaler Operator, auch wenn `--server` die eigene Adresse
des Servers nennt. Root und die anderen Administratoren melden sich einmal an;
`olivares login` ohne Flags findet die Engine des Pakets. Sobald der Server einen Namen und
ein Zertifikat dafür hat (von der eigenen Zertifizierungsstelle des Servers oder vom
Unternehmen, unter Einstellungen › Serveradresse), verbindet sich die CLI weiterhin mit der
Engine auf diesem Rechner und prüft das Zertifikat auf diesen Namen. Ein Konto mit zweitem
Faktor wird nach dem Code seiner Authenticator-App gefragt; ein Skript übergibt ihn, oder
einen der Wiederherstellungscodes des Kontos, mit `--totp-code-file` (`-` liest die
Standardeingabe).

```bash
sudo -u olivares olivares agent workspace add /srv/accounting --name accounting --dlp off
sudo olivares login
olivares login --email it@example.com --password-file ./pw --totp-code-file -
```

`--dlp off` registriert den Ordner ohne Inhaltsklassifizierung, die Olivares AI Community nicht enthält. Ab Olivares AI Engineer kann die Option entfallen; gelesene Inhalte werden dann gekennzeichnet.

## 5. Ihre erste Quelle: pgAudit

Eine Quelle ist der Ort, aus dem die Engine Beobachtungen aufnimmt. Die Verben sind
nach dem aufgeteilt, was jedes kostet, und es lohnt sich, sie in dieser Reihenfolge zu
nutzen: `plan` sagt, was sich ändern würde, und schreibt nichts, `validate` sagt, dass
die Konfiguration für sich kohärent ist, **ohne das Netz zu berühren**, `test` öffnet
die Quelle wirklich, um zu beweisen, dass sie antwortet, und `set` wendet an.
Konfiguration trägt Geheimnis-**Referenzen** (`store:<name>`), niemals Werte.

pgAudit liest das PostgreSQL-Audit-Protokoll, daher ist `log_path` das einzige
pflichtige Feld:

```bash
# coherent by itself? (writes nothing, opens no socket)
sudo -u olivares olivares sources validate --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --data-dir /var/lib/olivares

# Quelle mit ihren Einstellungen öffnen; die Antwort sagt, ob sie kontaktiert wurde
sudo -u olivares olivares sources test --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --data-dir /var/lib/olivares

# apply it
sudo -u olivares olivares sources set --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --actor "$(id -un)" --reason "onboard the production audit log" \
  --data-dir /var/lib/olivares
```

Drei Dinge an der obigen Kommandozeile sind kein Füllmaterial:

- **`--tenant` ist Pflicht.** Eine Quelle muss den Geschäftstenant nennen, dem ihre
  Beobachtungen gehören; ohne ihn weigert sich der Befehl, statt einen Eigentümer für
  Ihre Audit-Daten zu raten.
- **`--actor` und `--reason` verlangt `set`, und nur `set`.** Eine privilegierte
  Offline-Operation muss festhalten, wer sie ausgeführt hat und warum. `validate`
  braucht keines von beiden, weil es nichts schreibt — die Asymmetrie ist der Punkt.
- **`format` ist standardmäßig `csvlog` und `follow` ist `true`**, daher braucht ein
  übliches pgAudit-Deployment keines von beiden.

Das Anwenden druckt, was sich Feld für Feld geändert hat, und sagt Ihnen, wie eine
**laufende** Engine das ohne Neustart aufnimmt — `POST /v1/console/runtime/reload`
oder ein `SIGHUP`. Unter der mitgelieferten systemd-Unit ist das
`sudo systemctl reload olivares`. Wenn Sie `serve` im Vordergrund gestartet haben,
senden Sie `SIGHUP` an diesen Prozess.

Der Dienstbenutzer braucht Lesezugriff auf diese Protokolldatei; auf den meisten
Distributionen bedeutet das, `olivares` zur Gruppe `adm` oder `postgres` hinzuzufügen —
eine bewusste Freigabe von Ihnen, nichts, was das Paket für Sie tut.

## 6. Aktualisieren

### Aus dem Paket-Repository (apt, dnf und apk)

Signierte APT- (`deb822`), DNF- (`rpm-md`) und APK-Paket-Repositories sind unter
`https://packages.olivares.ai` live. Ein Host, der das Repository einbindet, bezieht jedes Release
von Olivares AI mit denselben Befehlen wie die Updates des Betriebssystems, sobald Sie sie ausführen. `apt` verifiziert die
signierten Repository-Metadaten, die den Hash jedes Pakets enthalten; `dnf` verifiziert diese
Metadaten und zusätzlich die Signatur jedes einzelnen Pakets; `apk` verifiziert den mit RSA
signierten Index `APKINDEX.tar.gz`. Das Repository stellt `amd64` und `arm64` für apt sowie
`x86_64` und `aarch64` für dnf und apk bereit. Für apt nennt die heruntergeladene `.sources`-Datei
das Repository und enthält zugleich den OpenPGP-Signierschlüssel. Für dnf legen Sie zuerst den
OpenPGP-Schlüssel ab und laden danach die `.repo`-Datei herunter, die auf ihn verweist. Für
Alpine apk hinterlegen Sie `olivares-packages-apk.rsa.pub` und tragen die URL `stable/apk` ein.

```bash
# AlmaLinux 10
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares

# Alpine Linux (as root)
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

```bash
# openSUSE Leap 16
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

In einer POSIX-Shell ausführen (`bash`, `sh` oder `zsh`; nicht `fish`). Schlägt die SHA-256-Prüfung fehl, bricht der Befehl ab und entfernt die Datei an diesem Pfad (bei einer bestehenden Installation ist dies für `dnf` unschädlich, da der Schlüssel bereits importiert wurde; bei `apt` wird `/etc/apt/sources.list.d/olivares.sources` bis zum nächsten verifizierten Durchlauf entfernt).

**Wem Sie vertrauen.** Die Schlüssel stammen von derselben Adresse wie die Repository-Dateien; der
Host vertraut `https://packages.olivares.ai` daher bei der ersten Nutzung. Der OpenPGP-Fingerabdruck
und die SHA-256-Prüfsumme des APK-Schlüssels unten sind die Prüfungen, die nicht von dieser
Adresse abhängen. Vergleichen Sie sie vor der Installation; `gpg` gibt den Fingerabdruck in
Vierergruppen aus.

```bash
sudo apt update && sudo apt install -y ca-certificates curl gnupg && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | gpg --show-keys --fingerprint    # Debian/Ubuntu; with dnf: sudo dnf install -y gnupg2 && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | gpg --show-keys --fingerprint
# fingerprint: AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8
```

Unter Alpine, als root, nachdem die `curl`-Zeile des Alpine-Blocks den APK-Schlüssel gespeichert hat:

```bash
sha256sum /etc/apk/keys/olivares-packages-apk.rsa.pub
# 467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0
```

Unter dnf zeigt `dnf` den Fingerabdruck des gespeicherten Schlüssels an, wenn es diesen
Schlüssel bei der ersten Installation importiert: Vergleichen Sie ihn mit dem Wert oben und fügen Sie bei dieser ersten Installation kein `-y`
hinzu. dnf behält importierte Schlüssel in der rpm-Datenbank, wo ein Schlüssel für jedes
signaturprüfende Repository auf dem Host gilt, sowie unter `/var/cache/dnf`; `dnf clean all`
entfernt sie nicht. Die installierte Repository-Datei nennt die gespeicherte Schlüsseldatei und
keine Adresse, sodass ein späteres `dnf upgrade` (mit oder ohne `-y`) und `dnf-automatic` nie
einen Schlüssel vom Repository abfragen: Mit einem anderen Schlüssel signierte Metadaten werden
abgelehnt. Um auf einen neuen Schlüssel zu wechseln, vergleichen Sie dessen Fingerabdruck und
ersetzen die Datei selbst. Danach bringen
`sudo apt-get update && sudo apt-get install --only-upgrade olivares`, `sudo dnf upgrade` und
(als root) `apk upgrade olivares` den Host auf das neueste Release. Verwenden Sie
diesen apt-Befehl und nicht `apt-get upgrade`: Wenn ein Release eine Abhängigkeit ergänzt (git,
seit 1.0), hält `apt-get upgrade` das Paket zurück und der Host bleibt auf der alten Version.

Führen Sie auf einem Alpine-Host, der die `.apk`-Datei installiert hat, vorher einmal `apk add olivares` aus; sonst gibt
`apk upgrade olivares` nur `OK` aus und ändert nichts.

Nutzen Sie einen einzigen Updater pro Host. Ein aus einem Paket oder aus dem Repository
installierter Host wird mit seinem Paketmanager aktualisiert (`apt`, `dnf`, `apk` oder ein
neueres Paket); `olivares upgrade` weigert sich, die vom Paket verwaltete Binärdatei zu
ersetzen, wie der nächste Abschnitt beschreibt.

Auf deb- und rpm-Hosts mit systemd erstellen Paket-Updates und Editionswechsel vor jeder Schemamigration einen Snapshot unter `/var/lib/olivares/backups/pre-upgrade/` und behalten die letzten 3 vollständigen Snapshots (ist das Datenvolume voll, verweigert der Start vor der Migration und nennt dieses Verzeichnis). Installieren Sie auf PostgreSQL `pg_dump` und setzen Sie `--admin-dsn=file:<path>` in `OLIVARES_EXTRA_ARGS` in `/etc/olivares/olivares.env`, bevor Sie aktualisieren oder zu `olivares-business` wechseln: Ein normales Update lehnt sauber vor dem Entpacken ab, wenn eines fehlt; ein Editionswechsel über Konsole oder CLI lehnt ab, bevor er den Paketmanager aufruft, und lässt Community laufen; ein manueller Wechsel mit dem Paketmanager lässt `olivares-business` installiert, PostgreSQL unberührt und `olivares` gestoppt, bis Sie das Fehlende ergänzen und `sudo systemctl start olivares` ausführen. Eine Neuinstallation derselben Version und Edition (`apt install --reinstall`, `apt remove && apt install` oder `dnf remove && dnf install`) führt keine Migration aus, braucht keinen Snapshot und wird nicht abgelehnt.

### Automatische Updates

**Im Auslieferungszustand des Systems installiert sich kein Release von Olivares AI von selbst, auch kein
Sicherheitsrelease.** Das Paket schaltet nichts ein: Der Dienst startet nur dort von selbst neu, wo ein
Administrator es so eingerichtet hat. Führen Sie bis dahin nach jedem Release den Upgrade-Befehl oben aus.

`sudo olivares doctor` sagt, ob dieser Server Releases von selbst übernimmt: ja, nein oder unbekannt, mit dem
Grund, dem nächsten Lauf und dem Befehl, der ein Nein auf diesem System ändert. Ein Nein ist kein Fehler, der
Exit-Code bleibt also gleich.

Diese Schritte setzen das Paket-Repository von Olivares AI auf dem Host voraus. Wenn Sie aus einer
heruntergeladenen Datei installiert haben, richten Sie es zuerst ein:
[apt, dnf, zypper und apk](#aus-dem-paket-repository-apt-dnf-und-apk). Mit einer Lizenz für Olivares AI Engineer
oder Business richtet `olivares activate` stattdessen den [lizenzierten Paketkanal](/de/how-to/install-a-license/) ein.

Einschalten lässt es sich mit dem Werkzeug des Paketmanagers. Das Release wird dann zu dessen Uhrzeit
installiert, nach der Uhr des Hosts, und ein laufender Dienst startet direkt danach neu:

| System | Einschalten | Installation und Neustart |
|---|---|---|
| Debian, Ubuntu | `sudo apt-get install -y unattended-upgrades` und die erste Datei unten | Zwischen 06:00 und 07:00 Uhr |
| AlmaLinux, Rocky Linux, RHEL | Der Schlüsselbefehl unten und `sudo dnf install -y dnf-automatic && sudo systemctl enable --now dnf-automatic-install.timer` | Zwischen 06:00 und 07:00 Uhr |
| Fedora | Der Schlüsselbefehl unten, `sudo dnf install -y dnf5-plugin-automatic`, die zweite Datei unten und `sudo systemctl enable --now dnf5-automatic.timer` | Zwischen 06:00 und 07:00 Uhr |
| openSUSE Leap | Der Schlüsselbefehl unten und `sudo zypper install -y os-update && sudo systemctl enable --now os-update.timer` | Zwischen 00:00 und 02:00 Uhr |
| Alpine Linux | Als root: `apk add apk-cron && rc-update add crond default && rc-service crond start` | Zwischen 02:00 und 04:00 Uhr |
| Arch Linux | `pacman` installiert nichts von selbst | Wenn Sie den Dienst neu starten |
| Olivares AI Server | Die nächtlichen AlmaLinux-Updates lassen `olivares*` aus. [Aktualisieren Sie ihn selbst](/de/explanation/the-server-for-the-sysadmin/) | Wenn Sie das Upgrade ausführen |

Unter AlmaLinux, Rocky Linux, RHEL, Fedora und openSUSE führen Sie außerdem einmal diesen Befehl aus.
Das zeitgesteuerte Werkzeug kann den Signaturschlüssel des Repositorys nicht für Sie annehmen: Kennt rpm
ihn nicht, etwa nach der Installation aus einer heruntergeladenen Datei, wird kein Release von Olivares
AI installiert, und unter Fedora kann das Werkzeug trotzdem erfolgreich enden:

```bash
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
```

Unter Debian und Ubuntu übernimmt `unattended-upgrades` nur die angegebenen Quellen. Die zweite Zeile ist
der Kanal einer Lizenz für Olivares AI Engineer oder Business:

```text
// /etc/apt/apt.conf.d/52olivares
Unattended-Upgrade::Origins-Pattern {
    "origin=Olivares AI,suite=stable,site=packages.olivares.ai";
    "origin=Olivares AI,suite=entitled-stable,site=licenses.olivares.ai";
};
```

Unter Fedora lädt das Werkzeug im Auslieferungszustand Updates nur herunter und installiert keine:

```ini
# /etc/dnf/automatic.conf
[commands]
apply_updates = yes
```

- Unter Debian und Ubuntu bleibt ein Release zurück, das ein Systempaket aus einer nicht angegebenen Quelle
  braucht. `/var/log/unattended-upgrades/` nennt das Paket.
- Die anderen Werkzeuge installieren alle Updates der aktivierten Repositorys, nicht nur Olivares AI. Unter
  AlmaLinux, Rocky Linux, RHEL und Fedora übernimmt `upgrade_type = security` kein Release von Olivares AI.
  `os-update` startet außerdem den Host neu, wenn ein Update es verlangt, außer `/etc/os-update.conf` enthält
  `REBOOT_CMD=none`.
- Ein Host, der zu dieser Uhrzeit ausgeschaltet ist, wird unter Debian, Ubuntu, AlmaLinux, Rocky Linux, RHEL
  und Fedora nach dem nächsten Start aktualisiert, unter openSUSE und Alpine in der nächsten Nacht.
- Der Neustart beendet die laufenden Sitzungen; Sie können sie danach fortsetzen. Auf PostgreSQL wird das
  Upgrade abgelehnt, bis beide [oben](#aus-dem-paket-repository-apt-dnf-und-apk) genannten Voraussetzungen erfüllt sind.

Um die Uhrzeit auf einem Host mit systemd zu wählen, führen Sie `sudo systemctl edit` mit dem Namen des Timers
aus (`apt-daily-upgrade.timer`, `dnf-automatic-install.timer`, `dnf5-automatic.timer` oder `os-update.timer`).
Diese Zeilen legen Sonntag 03:00 Uhr fest; `systemctl list-timers` zeigt den nächsten Lauf:

```ini
[Timer]
OnCalendar=
OnCalendar=Sun *-*-* 03:00
RandomizedDelaySec=0
```

Unter Alpine steht die Uhrzeit in der Zeile `daily` von `/etc/crontabs/root`, und `apk-cron` beginnt bis zu zwei
Stunden danach.

### `olivares upgrade` auf einer Paketinstallation

Der Paketmanager besitzt `/usr/bin/olivares` bei jeder Paketinstallation (deb, rpm, apk,
Arch). Würde man diese Datei an Ort und Stelle ersetzen, beschriebe die Paketdatenbank eine
Datei, die so nicht mehr existiert; deshalb verweigert `olivares upgrade` das: Es endet mit 2,
bevor es etwas herunterlädt, und nennt den Paketweg. Aktualisieren Sie mit dem Paketmanager.
`olivares upgrade --check` funktioniert weiterhin; es zeigt den Plan und ändert nichts:

```bash
sudo olivares upgrade --check    # what would change, without changing anything
```

Wo kein Paketmanager die Binärdatei besitzt (eine von `install.sh` oder von Hand abgelegte),
ersetzt `olivares upgrade` sie an Ort und Stelle, und die Sicherheitseigenschaften sind der
Grund, es dort zu nutzen: es **ersetzt die Binärdatei erst, wenn der heruntergeladene Kandidat
erfolgreich per Exec geprüft wurde**, behält eine zeitgestempelte Sicherung und **kehrt zu
dieser Sicherung zurück, wenn die Prüfung nach dem Tausch fehlschlägt**. `--target <Pfad>` ist
die Ausnahme des Operators: Es ersetzt die Datei, die Sie nennen, auch `/usr/bin/olivares`, und
die Paketdatenbank passt danach nicht mehr zu dieser Datei.

Drei Flags sind für `--check` und für einen Lauf mit `--target` relevant:

- **`--endpoint`** — Updates aus einem GitHub-Repository, das Sie kontrollieren, statt
  der Vorgabe. Das ist der Ausweg für einen Spiegel oder einen Fork.
- **`--bundle`** — Offline-Installation erfordert Olivares AI Enterprise. Olivares AI Community prüft ein Bundle mit `--bundle --check`, ohne eine Lizenz zu lesen oder es zu installieren.
- **`--install-timer`** — gibt einen **optionalen systemd**-Timer und -Dienst aus, der
  nach Plan nach Updates sucht. Nichts installiert das für Sie; siehe
  [was das Paket nicht tut](#8-was-das-paket-nicht-tut). Es ist ein systemd-Generator.
  Bei einer Paketinstallation verweigert er das: `/usr/bin/olivares` gehört dem Paketmanager,
  daher endet `--install-timer` mit dem Exit-Code 2 und schreibt keine Unit. Aktualisieren Sie mit dem
  Paketmanager (auf der Olivares-Appliance: `systemctl start olivares-appliance-update.service` für lizenzierte Builds — ohne Lizenz beendet es sich ohne Aktualisierung; Community aktualisiert mit `sudo dnf upgrade`).

Beachten Sie, dass Staging und Exec-Prüfung **im Installationsverzeichnis, neben dem
Ziel — nicht in `/tmp`** stattfinden, sodass der [oben](#ausführbares-scratch-dateisystem)
besprochene `noexec`-Mount ein Upgrade nicht bricht. Ein `noexec`-Mount auf dem
**Installationsverzeichnis** ist eine andere Sache und macht die installierte Version
unmessbar; dieser Fall, die Release-Kanäle, gestuftes Rollout und Zurückrollen stehen
in [Aktualisieren und zurückrollen](/de/how-to/upgrade-and-rollback/).

## 7. Deinstallieren oder migrieren, ohne Pfade zu raten

Das Paket schreibt `/var/lib/olivares/install-manifest.json`. Der Deinstaller prüft das
vollständige Manifest gegen den signierten Distributionsindex, bevor er Dienst oder
Dateisystem anfasst; ein unerwarteter Pfad liefert 2. Zuerst inspizieren, dann die
Aufbewahrung ausdrücklich wählen:

```bash
sudo olivares uninstall --plan --data-dir /var/lib/olivares
sudo olivares uninstall --preserve --data-dir /var/lib/olivares
sudo olivares uninstall --purge --data-dir /var/lib/olivares --yes
```

Preserve ist die Paketentfernungsrichtlinie: sie behält Konfiguration, Daten, Protokolle,
Schlüssel und ihre Dienstidentität. Bei systemd-Paketen führt der Entfernungs-Hook
`--preserve` aus. Bei aus diesem Quellbaum gebauten OpenRC-`.apk`-Paketen stoppt der Hook
den Dienst, falls er aktiv ist, entfernt den Eintrag im Standard-Runlevel, ohne
fehlzuschlagen, wenn er nie aktiviert war, prüft das vollständige Manifest mit `--plan`
und lässt apk die paketeigenen Dateien entfernen.
Führen Sie `--purge` vor dem Entfernen des Pakets nur aus, wenn Löschen die Absicht
ist. Es verlangt Bestätigung und löscht nur indizierte Pfade.

Auf einem Host mit der targeted-Richtlinie von SELinux entfernt das Löschen von `olivares-selinux` sein
Richtlinienmodul und jeden lokalen SELinux-Eintrag, der einen seiner Typen oder Booleans nennt: seine Port-Einträge,
die Einträge der Ordner, die Sie für Olivares AI markiert haben, und die Booleans, die Sie gesetzt haben. Die Dateien
dieser Ordner erhalten die Labels, die ihre Pfade standardmäßig haben. Verweigert SELinux das Entfernen des Moduls,
zeigt das Löschen die Antwort von SELinux und nennt den Befehl, der sie erneut zeigt. Ein Update behält das Modul,
die Einträge und die Labels.

Für einen Standortumzug erstellen Sie zuerst ein `olivares dr backup`, installieren das
Ziel und führen dort `olivares dr restore` aus. Aktuelle Bundles verwenden
`hmac-sha256-kek-v1`, um das Manifest und jede Nutzlast unter Ihrem KEK zu
authentifizieren. Ein Export einer neueren Engine wird vor Schreibvorgängen
abgelehnt; ein getrennt authentifiziertes Bundle ohne die schlüsselgebundene Manifest-Signatur braucht ausdrücklich
`--allow-legacy-unsigned`. Der
[Leitfaden zu Sicherung und Wiederherstellung](/de/how-to/backup-and-restore/)
behandelt KEK-Verwahrung und den Kontinuitätsnachweis nach dem Import.

## 8. Was das Paket nicht tut

Klar gesagt, weil Software, die hier vage ist, die Installation nicht
verdient:

- **Es fügt kein Repository hinzu.** Nichts wird nach `/etc/apt/sources.list.d`,
  `/etc/yum.repos.d` oder `/etc/apk/repositories` geschrieben. Sie haben eine Datei
  installiert; nur diese Datei wurde installiert. Updates lösen Sie aus — durch ein
  neues Paket; `olivares upgrade` weigert sich, eine vom Paket verwaltete Binärdatei
  zu ersetzen.
- **Es startet den Dienst nur bei einer neuen `.deb`- oder `.rpm`-Installation auf einem laufenden systemd-Host.** Dort aktiviert und startet es den Dienst. Wo systemd nicht läuft (chroot, Container-Build, Installer), bei maskierter Unit und bei jedem anderen Paket startet es nichts und gibt `systemctl enable --now olivares` aus (`rc-service olivares start` unter OpenRC, ohne `rc-update add`; das Arch-Linux-Paket aktiviert oder startet den Dienst nie). Ein Upgrade startet einen laufenden Dienst neu; ein inaktiver Dienst bleibt inaktiv.
- **Olivares AI Community ruft Olivares AI niemals an; bezahlte Self-Serve-Lizenzen aktivieren einmalig und erneuern ihre Lease.**
  Die Prüfung der Lizenzsignatur läuft lokal mit Ed25519, und kein Lizenzschlüssel sperrt oder
  degradiert den AGPL-Build Olivares AI Community. Eine Self-Serve-Lizenz für Olivares AI Engineer
  oder Olivares AI Business erfordert eine einmalige Online-Aktivierung bei `licenses.olivares.ai`
  (`olivares activate` mit dem Aktivierungsschlüssel oder `olivares license connect start` mit der Lizenzdatei) und erneuert bei Erreichbarkeit etwa alle 12 Stunden sowie beim
  Start der Engine eine 72-Stunden-Lease; auch `apt-refresh`, `dnf-refresh` und `olivares upgrade` kontaktieren
  den Dienst bei Ausführung. Um ohne ausgehende Aufrufe an Olivares AI zu laufen, nutzen Sie
  Olivares AI Community oder eine Offline-Vertragslizenz für Olivares AI Enterprise.
  Es gibt **keine verpflichtende Telemetrie**: Abgesehen von den oben genannten Lizenzaufrufen auf
  bezahlten Self-Serve-Installationen überquert nur das Ihre Perimetergrenze, was Sie selbst
  konfigurieren — Aufrufe Ihrer Modell-APIs, die SIEM-/Webhook-Ausgänge, die Sie verdrahten, ein
  externer Embedding-Anbieter, wenn Sie einen provisionieren, und jede Quelle, die ein Connector
  abfragt (sein `addr`, `base_url` oder `endpoint`) im Intervall, das Sie setzen.
- **`olivares upgrade` macht einen Netzaufruf, wenn Sie es ausführen** —
  das ist der Sinn einer Update-Prüfung, und `--check` zeigt Ihnen den Plan, bevor sich etwas
  bewegt. Verwenden Sie `--bundle` (Olivares AI Enterprise), wenn der Update-Pfad ebenfalls keinen
  Netzaufruf machen soll.
- **Es öffnet einen Port ins Netz.** Die Unit bindet alle Schnittstellen, bis Sie sie selbst
  erweitern.

## Siehe auch

- [Prüfen Sie, was Sie heruntergeladen haben](/de/how-to/verify-a-release/) — der
  vollständige Prüfpfad
- [Aktualisieren und zurückrollen](/de/how-to/upgrade-and-rollback/) — Kanäle,
  gestuftes Rollout, Rollback
- [Eine Bereitstellung härten](/de/how-to/security-hardening/) — über das hinaus, was
  die Unit bereits tut
- [In einer air-gapped Umgebung installieren](/de/how-to/air-gap-install/)
- [Mit Docker bereitstellen](/de/how-to/docker-deployment/)
- [Eine Quelle anschließen](/de/how-to/connect-a-source/)
- [Sichern und wiederherstellen](/de/how-to/backup-and-restore/)
