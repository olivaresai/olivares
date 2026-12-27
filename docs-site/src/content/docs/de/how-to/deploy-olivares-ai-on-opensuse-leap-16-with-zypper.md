---
title: Olivares AI auf openSUSE Leap 16.0 mit Zypper bereitstellen
description: >-
  Olivares AI auf openSUSE Leap 16.0 aus dem signierten Zypper-Repository installieren:
  Schlüssel prüfen, Firewall öffnen, Begrenzung prüfen, aktualisieren und deinstallieren.
draft: false
---

Diese Anleitung beschreibt die Bereitstellung und den Betrieb von Olivares AI als gehärteten `systemd`-Dienst auf **openSUSE Leap 16.0** aus dem signierten Paket-Repository unter `https://packages.olivares.ai`.

:::note[Qualifiziertes Host-System und Editionen]
Jedes Release wird vor der Veröffentlichung auf **openSUSE Leap 16.0** mit `zypper` installiert und gestartet. openSUSE Leap 16.1, openSUSE Tumbleweed und SUSE Linux Enterprise Server gehören nicht zu diesem Test. **Olivares AI Community** (kostenlos, AGPL-3.0) wird ohne Lizenz installiert und enthält OS-begrenzte Sitzungen, das Ed25519-signierte Audit-Ledger sowie Backup/Restore. **Olivares AI Engineer** und **Olivares AI Business** werden auf demselben Host mit einer Lizenz aktiviert: siehe [Eine Lizenz installieren](/de/how-to/install-a-license/). Keine Edition begrenzt die Anzahl der Benutzer.
:::

## 1. OpenPGP-Schlüssel des Repositorys prüfen und importieren

Olivares AI veröffentlicht unter `https://packages.olivares.ai` ein signiertes `rpm-md`-Repository für `x86_64` und `aarch64`. Laden Sie vor dem Vertrauen in das Repository den OpenPGP-Schlüssel herunter, prüfen Sie SHA-256-Prüfsumme und Fingerabdruck und importieren Sie ihn in die RPM-Datenbank. Führen Sie die Befehle in einer POSIX-Shell aus (`bash`, `sh` oder `zsh`; nicht `fish`):

```bash
# Sicherstellen, dass curl und gpg2 installiert sind
sudo zypper --non-interactive install curl gpg2

# Signaturschlüssel am von olivares.repo referenzierten Pfad speichern
sudo install -d -m 0755 /etc/pki/rpm-gpg
sudo curl --proto '=https' --tlsv1.2 -fsSL \
  https://packages.olivares.ai/olivares-packages.asc \
  -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository

# SHA-256-Prüfsumme verifizieren; Datei bei Abweichung sofort entfernen
echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' \
  | sudo sha256sum -c \
  || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }

# OpenPGP-Fingerabdruck prüfen: AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8
gpg --show-keys --fingerprint /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository

# Geprüften Schlüssel in die RPM-Datenbank importieren
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
```

Da die Repository-Datei mit `gpgcheck=1` und `repo_gpgcheck=1` auf die lokale Datei `/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository` verweist, lädt Zypper bei späteren Aktualisierungen niemals stillschweigend einen Ersatzschlüssel aus dem Netz.

## 2. Zypper-Repository hinzufügen und Olivares AI installieren

Dieser Befehl speichert die Repository-Datei unter `/etc/zypp/repos.d/`, aktualisiert die Metadaten und installiert und startet `olivares`. Er wiederholt die obigen Schritte zum Schlüssel und funktioniert daher auch für sich allein:

```bash
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

Auf Hosts mit SELinux-Targeted-Richtlinie (Standard bei openSUSE Leap 16.0) zieht `olivares` automatisch `olivares-selinux` mit. Die Installation legt den unprivilegierten Systembenutzer und die Gruppe `olivares` (`/usr/sbin/nologin`), `/var/lib/olivares` (`0750`), `/etc/olivares/olivares.env` (`config|noreplace`) sowie `/usr/lib/systemd/system/olivares.service` an und aktiviert sowie startet den Dienst auf laufenden `systemd`-Hosts.

### Rückfallpfad: Verifizierte GitHub-Release-RPM-Dateien installieren

Wenn Sie heruntergeladene GitHub-Release-Dateien installieren, statt das Zypper-Repository zu verwenden, prüfen Sie die Dateien zuerst: siehe [Prüfen Sie, was Sie heruntergeladen haben](/de/how-to/verify-a-release/). Da das Release `checksums.txt` statt einzelner `.rpm`-Dateien signiert, verwenden Sie `--allow-unsigned-rpm` erst nach bestandener kryptografischer Prüfung:

```bash
sudo zypper install -y --allow-unsigned-rpm \
  ./olivares-selinux_*_linux_noarch.rpm \
  ./olivares_*_linux_amd64.rpm \
  ./olivares-documents_*_linux_amd64.rpm
```

Ersetzen Sie auf 64-Bit-ARM-Hosts `amd64` durch `arm64`.

## 3. Firewall-Ports öffnen und Begrenzung prüfen

Standardmäßig lauscht Olivares AI auf `:8443` (HTTPS-Konsole und REST-API) und `:8444` (gRPC-API, die Collector nutzen). Das Paket liefert die `firewalld`-Dienstdefinition `/usr/lib/firewalld/services/olivares.xml` mit, öffnet die Ports jedoch nicht automatisch:

```bash
sudo firewall-cmd --permanent --add-service=olivares
sudo firewall-cmd --reload
```

Um die Listener hinter einem eigenen Reverse-Proxy auf Loopback zu beschränken, setzen Sie `OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` in `/etc/olivares/olivares.env` und starten Sie den Dienst neu.

### systemd-Härtung, Landlock, SELinux und Scratch-Mount prüfen

Prüfen Sie den Dienststatus und führen Sie `olivares doctor` als root aus, damit die Systeminstallation untersucht wird:

```bash
sudo systemctl status olivares
sudo olivares doctor
```

Prüfen Sie, ob `/var/lib/olivares` nicht mit `noexec` eingehängt ist (eingebettete First-Party-Connectoren werden standardmäßig nach `/var/lib/olivares/tmp` entpackt):

```bash
findmnt -no OPTIONS --target /var/lib/olivares
```

Falls `noexec` gesetzt ist, erstellen Sie ein ausführbares Verzeichnis im Besitz von `olivares:olivares` (`0750`) und setzen Sie `Environment=TMPDIR=...` sowie `ReadWritePaths=...` über `sudo systemctl edit olivares`, statt `/usr/lib/systemd/system/olivares.service` direkt zu bearbeiten.

Wesentliche OS-Schutzebenen auf openSUSE Leap 16.0:

| Ebene | Durchgesetzter Schutz |
| --- | --- |
| `systemd`-Unit | Läuft als `olivares` mit `NoNewPrivileges=true`, `ProtectSystem=full`, `PrivateDevices=true` (nur `/dev/net/tun` freigegeben), `RestrictSUIDSGID=true`, `UMask=0027` und `@system-service`-Syscall-Filter. |
| SELinux (`olivares-selinux`) | Führt die Engine in ihrer eigenen Domäne (`olivares_t`) aus, Agent-Tools, Befehle und Terminals in begrenzten Domänen (`olivares_tool_t`, `olivares_cmd_t`, `olivares_terminal_t`). |
| Landlock | Lässt jede Agent-Sitzung nur in Sitzungsordner, privates Tool-Home und Temp-Verzeichnis schreiben; blockiert die eigenen Dateien des Servers in `/var/lib/olivares` und `/etc/olivares`. |
| Netzwerk-Namespaces | Führt jede Sitzung in einem eigenen Netzwerk-Namespace hinter dem Sitzungs-Proxy mit Socket-Filter aus; blockiert das eigene Loopback des Servers, seine eigenen Adressen und den Cloud-Metadatendienst (`169.254.169.254`). |

## 4. Ersteinrichtung des Administrators abschließen

Bei `systemd`-Paketen wird das einmalige Setup-Token niemals ins Journal geschrieben. Erzeugen Sie es als root direkt im Terminal:

```bash
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

Der Befehl gibt die Adresse der Einrichtungsseite aus, die das Token bereits enthält. Öffnen Sie diese Adresse im Browser und legen Sie das erste Administratorkonto an. Prüfen Sie anschließend das signierte Audit-Ledger:

```bash
sudo -u olivares olivares audit verify --data-dir /var/lib/olivares
```

Ergänzen Sie bei PostgreSQL oder mehreren Organisationen `--tenant <tenant-id>`.

## 5. Aktualisieren und deinstallieren

Auf einem paketverwalteten Host gehört `/usr/bin/olivares` zu Zypper. `olivares upgrade` beendet sich mit Exit-Code `2`, anstatt paketverwaltete Dateien zu überschreiben, während `olivares upgrade --check` verfügbare Versionen sicher ohne Schreibzugriffe anzeigt.

Aktualisierung über Zypper:

```bash
# Verfügbare Version prüfen, ohne Änderungen vorzunehmen
sudo olivares upgrade --check

# Repository-Metadaten aktualisieren und Paket via Zypper aktualisieren
sudo zypper refresh olivares
sudo zypper update olivares
```

`zypper update` installiert keine neu empfohlenen Pakete. Falls der Offline-Dokumentkonverter noch nicht installiert ist, fügen Sie ihn einmalig mit `sudo zypper install olivares-documents` hinzu.

Vor Schema-Migrationen bei einem Paket-Upgrade oder Editionswechsel erstellt Olivares AI einen Pre-Migration-Snapshot unter `/var/lib/olivares/backups/pre-upgrade/` (behält die letzten 3 abgeschlossenen Snapshots) und startet den Dienst nur dann neu, wenn er zuvor lief. Wenn Sie PostgreSQL statt SQLite einsetzen, stellen Sie vor dem Upgrade sicher, dass `pg_dump` installiert und `--admin-dsn=file:<path>` in `OLIVARES_EXTRA_ARGS` in `/etc/olivares/olivares.env` gesetzt ist.

Erstellen Sie vor Paketentfernung oder Host-Migration ein Backup ([Sichern und wiederherstellen](/de/how-to/backup-and-restore/)) und prüfen Sie den Deinstallationsplan:

```bash
sudo olivares uninstall --plan --data-dir /var/lib/olivares
# Standardmäßige Paketentfernung bewahrt Daten und Konfiguration:
sudo zypper remove olivares
```

Haben Sie `/etc/olivares/olivares.env` geändert, bleibt die Datei als `/etc/olivares/olivares.env.rpmsave` erhalten; eine erneute Installation des Pakets stellt sie wieder her.

Das Entfernen von `olivares-selinux` entfernt sauber dessen Policy-Modul und lokale SELinux-Einträge und stellt Standard-Dateilabels wieder her. Ein Upgrade behält Modul, Einträge und Labels bei.

## Siehe auch

- [Aus einem Paket installieren](/de/how-to/install-from-packages/)
- [Prüfen Sie, was Sie heruntergeladen haben](/de/how-to/verify-a-release/)
- [Aktualisieren und zurückrollen](/de/how-to/upgrade-and-rollback/)
- [Bereitstellung härten](/de/how-to/security-hardening/)
- [Sichern und wiederherstellen](/de/how-to/backup-and-restore/)
- [In einer air-gapped Umgebung installieren](/de/how-to/air-gap-install/)
