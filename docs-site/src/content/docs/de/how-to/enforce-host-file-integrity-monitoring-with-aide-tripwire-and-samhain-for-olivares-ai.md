---
title: "Host-Dateiintegritätsüberwachung (FIM) mit AIDE, Tripwire und Samhain für Olivares AI erzwingen"
description: >-
  Kryptografische Host-Dateiintegritätsüberwachung (FIM) mit AIDE, Tripwire Enterprise und
  Samhain für Olivares AI-Binärdateien, systemd-Units, /etc/olivares/-Konfigurationen,
  SELinux-Module und Trust-Bundles mit extern signierten Baselines und SIEM-Drift-Alarmen.
---

Selbst gehostete Bereitstellungen von Olivares AI schützen Ereignisse auf Anwendungsebene
durch ein anhängeorientiertes, hash-verkettetes und mit Ed25519 signiertes Audit-Ledger.
Host-seitiges **File Integrity Monitoring (FIM)** ergänzt dies um eine unabhängige
Betriebssystemkontrolle: Es erkennt unbefugte Änderungen an der Olivares AI-Binärdatei,
an systemd-Service-Units, an Konfigurationsdateien unter `/etc/olivares/`, an
SELinux-Richtlinienmodulen und an System-Trust-Bundles - selbst dann, wenn Dateien
außerhalb des normalen Ausführungspfads der Engine manipuliert werden.

:::note[Ehrliche Integrationsgrenze]
Olivares AI enthält **kein** integriertes natives AIDE-, Tripwire Enterprise- oder
Samhain-Plugin, keinen eigenen FIM-Agenten und keinen entsprechenden CLI-Unterbefehl.
Host-FIM arbeitet auf Betriebssystemebene parallel zu Olivares AI und ergänzt die
[Release-Verifizierung](/de/how-to/verify-a-release/) sowie die
[Härtung einer Bereitstellung](/de/how-to/security-hardening/).
:::

## 1. Überwachungsumfang und Ausschlüsse festlegen

Eine wirksame FIM-Konfiguration auf einem Olivares AI-Host trennt unveränderliche oder
änderungskontrollierte Artefakte klar von hochfrequenten Laufzeitpfaden. Das Überwachen
aktiver Arbeitsverzeichnisse oder veränderlicher Datenbankdateien erzeugt ständige
Fehlalarme und verdeckt echte Manipulationen.

| Host-Pfad | Empfohlene FIM-Richtlinie | Begründung |
|---|---|---|
| `/usr/bin/olivares` oder `/usr/local/bin/olivares` | Strenger kryptografischer Hash (`SHA-256`/`SHA-512`), Berechtigungen, Eigentümer, Gruppe, Inode, SELinux-Kontext, xattrs | Erkennt unbefugten Austausch der Binärdatei zwischen geplanten Upgrades. |
| `/etc/systemd/system/olivares*.service`, `/usr/lib/systemd/system/olivares*.service` und Drop-in-Verzeichnisse | Strenger Hash, Berechtigungen, Eigentümer, SELinux-Kontext | Verhindert unbemerkte Änderungen an `ExecStart`, Umgebungsdateien oder Sandboxing-Direktiven. |
| `/etc/olivares/` (einschließlich `/etc/olivares/olivares.env`) | Strenger Hash, Berechtigungen (`0600`/`0640`), Eigentümer, SELinux-Kontext | Schützt TLS-Einstellungen, Datenbank-DSNs, Bind-Adressen und Governance-Konfiguration. |
| `/var/lib/selinux/targeted/active/modules/` und `/usr/share/selinux/packages/` | Strenger Hash, Berechtigungen, Eigentümer, SELinux-Kontext | Erkennt unbefugte Abschwächung von SELinux-Richtlinien oder unbeschränkte Übergangsregeln. |
| `/etc/pki/ca-trust/source/anchors/`, `/usr/local/share/ca-certificates/` und `/etc/ssl/certs/` | Strenger Hash, Berechtigungen, Eigentümer | Erkennt eingeschleuste CA-Zertifikate für ausgehende Modell-APIs oder Collector-mTLS. |
| `/var/lib/olivares/tls.crt` und statische Collector-CA-Dateien | Strenger Hash, Berechtigungen, Eigentümer (Baseline bei geplanter Zertifikatsrotation aktualisieren) | Schützt statisches TLS-Identitätsmaterial, ohne volatile Datenbankzustände zu prüfen. |
| Aktive Arbeitsverzeichnisse, veränderliche DB-/WAL-/SHM-Dateien unter `/var/lib/olivares/`, `/var/lib/olivares/backups/`, `/var/log/olivares/` | Von kryptografischem FIM **ausschließen** | Häufige reguläre Schreibvorgänge erzeugen Alarmstürme; schützen Sie diese Daten über OS-Rechte, SELinux und [Backups](/de/how-to/backup-and-restore/). |

## 2. Option A: AIDE (Advanced Intrusion Detection Environment)

AIDE eignet sich für RHEL-, Rocky-Linux-, Debian- und Ubuntu-Hosts mit Olivares AI, wenn
eine schlanke, über den Paketmanager verwaltete kryptografische Prüfung ohne kommerziellen
Agenten gewünscht ist.

### Gezielte AIDE-Regeln konfigurieren

Erstellen Sie `/etc/aide/aide.conf.d/90-olivares-ai.conf` (oder binden Sie die Datei auf
RHEL-Systemen in `/etc/aide.conf` ein) mit einem strengen Regelsatz ohne veraltetes `MD5`
und expliziten Ausschlüssen für aktive Arbeitsverzeichnisse und veränderliche Engine-Daten:

```text
# /etc/aide/aide.conf.d/90-olivares-ai.conf
# Strenge Kryptografie- und Metadatenregel für Olivares AI-Host-Artefakte
OLIVARES_STRICT = p+i+n+u+g+s+b+m+c+sha256+sha512+selinux+xattrs

# Binärdateien und systemd-Units
/usr/bin/olivares$ OLIVARES_STRICT
/usr/local/bin/olivares$ OLIVARES_STRICT
/etc/systemd/system/olivares.* OLIVARES_STRICT
/usr/lib/systemd/system/olivares.* OLIVARES_STRICT

# Konfigurations- und Umgebungsdateien
/etc/olivares OLIVARES_STRICT

# SELinux-Richtlinienmodule und System-Trust-Bundles
/var/lib/selinux/targeted/active/modules OLIVARES_STRICT
/usr/share/selinux/packages OLIVARES_STRICT
/etc/pki/ca-trust/source/anchors OLIVARES_STRICT
/usr/local/share/ca-certificates OLIVARES_STRICT

# Statische TLS-Zertifikate (bei geplanter Rotation neu baselinen)
/var/lib/olivares/tls\.crt$ OLIVARES_STRICT

# Hochfrequente Laufzeitdaten, Backups, Logs und aktive Arbeitsverzeichnisse ausschließen
!/var/lib/olivares/backups
!/var/lib/olivares/.*\.(db|db-wal|db-shm|sqlite|sqlite-wal|sqlite-shm)$
!/var/log/olivares
!/srv/olivares-workspaces
```

### Baseline initialisieren, signieren und extern speichern

Verlassen Sie sich niemals ausschließlich auf eine unsignierte AIDE-Datenbank auf dem
überwachten Host selbst. Signieren Sie die Baseline mit einem Offline- oder
KMS-gestützten GPG-Schlüssel und archivieren Sie Datenbank samt abgetrennter Signatur auf
unveränderlichem externem Speicher (z. B. S3 mit Object Lock oder ein schreibgeschützter
Prüf-Host):

```bash
# 1. Baseline unmittelbar nach Verifizierung des Olivares AI-Releases erstellen
sudo aide --config=/etc/aide/aide.conf --init
sudo mv /var/lib/aide/aide.db.new.gz /var/lib/aide/aide.db.gz
sudo chmod 0600 /var/lib/aide/aide.db.gz

# 2. Baseline extern signieren (auf Signier-Workstation oder HSM/KMS-Pipeline übertragen)
gpg --armor --detach-sign --output aide.db.gz.asc /var/lib/aide/aide.db.gz

# 3. Sowohl aide.db.gz als auch aide.db.gz.asc im unveränderlichen externen Speicher ablegen
```

### Prüfungen planen und Drift-Alarme an das SIEM weiterleiten

Führen Sie AIDE über einen systemd-Timer (`olivares-aide-check.timer`) aus, dessen Service
vor `aide --check` zuerst die abgetrennte Signatur gegen den hinterlegten öffentlichen
Schlüssel prüft. Melden Sie jeden Rückgabecode ungleich Null (`1`-`7` stehen für
hinzugefügte, entfernte oder geänderte Einträge) per strukturiertem Syslog
(`logger -t olivares-fim -p authpriv.alert`) an Ihr SIEM - parallel zum eigenen
Audit-Export von Olivares AI
(Audit an Splunk weiterleiten (Olivares AI Business) oder
an Ihr SIEM pushen (Olivares AI Business)).

## 3. Option B: Tripwire Enterprise

In regulierten Umgebungen mit **Tripwire Enterprise** entfällt die lokale Verwaltung
signierter Datenbankdateien auf jedem Olivares AI-Host, da die Baselines zentral auf der
Tripwire Enterprise Console liegen.

1. **Olivares AI-Regelgruppe anlegen.** Definieren Sie Dateisystemregeln für
   `/usr/bin/olivares` (bzw. `/usr/local/bin/olivares`), `/etc/systemd/system/olivares*`,
   `/usr/lib/systemd/system/olivares*`, `/etc/olivares/`,
   `/var/lib/selinux/targeted/active/modules/` und System-CA-Verzeichnisse mit SHA-256-Hash
   sowie Rechten, Eigentümern und SELinux-Kontext.
2. **Explizite Ausschlüsse setzen.** Schließen Sie aktive Arbeitsverzeichnisse,
   `/var/lib/olivares/backups/` und SQLite-/WAL-Dateien aus, damit der reguläre Betrieb
   keine Fehlalarme auslöst.
3. **Maßgebliche Baselines extern halten.** Tripwire-Agenten übertragen Hashes über
   gegenseitig authentifiziertes TLS an die Tripwire Enterprise Console außerhalb der
   Kontrolle eines potenziell kompromittierten Hosts.
4. **Change-Freigaben und SIEM-Alarme verbinden.** Verknüpfen Sie genehmigte
   Change-Tickets mit geplanten Olivares AI-Upgrades und leiten Sie ungenehmigte
   Änderungen hoher Kritikalität per Syslog/CEF an Ihr SIEM weiter.

## 4. Option C: Samhain (Client-Server-Modus)

**Samhain** bietet einen schlanken Linux-FIM-Daemon mit zentralem Server (`yule`),
signierten Konfigurationen und optionalen Stealth-Funktionen.

### `/etc/samhainrc` konfigurieren

```ini
# /etc/samhainrc (Auszug für einen Olivares AI-Host)
[ReadOnly]
file = /usr/bin/olivares
file = /usr/local/bin/olivares
dir  = 2/etc/olivares
dir  = 2/etc/systemd/system
dir  = 2/usr/lib/systemd/system
dir  = 3/var/lib/selinux/targeted/active/modules
dir  = 2/etc/pki/ca-trust/source/anchors
dir  = 2/usr/local/share/ca-certificates

[IgnoreAll]
dir  = -1/var/lib/olivares/backups
dir  = -1/srv/olivares-workspaces
dir  = -1/var/log/olivares

[Misc]
Daemon = yes
SetCheckSum = SHA256
SetLoopTime = 3600

[Log]
SyslogSeverity = err
ExportSeverity = err
```

### Betrieb mit zentralem `yule`-Server und signierten Datenbanken

Betreiben Sie Samhain produktiv im **Client-Server-Modus**, sodass der zentrale
`yule`-Server die GPG-signierte Konfiguration und Baseline-Datenbank verwaltet und
authentifizierte Drift-Meldungen empfängt. Leiten Sie `yule`-Alarme per Syslog oder CEF an
Ihr SIEM weiter, um Host-Manipulationen direkt mit dem externen Audit-Ledger von
Olivares AI zu korrelieren.

## 5. Change-Control-Ablauf für geplante Upgrades

Geplante Upgrades und Zertifikatsrotationen verändern überwachte Dateien legitim. Halten
Sie einen reproduzierbaren Ablauf ein:

1. **Release zuerst verifizieren.** Prüfen Sie Prüfsummen, Signaturen und Provenienz vor
   der Installation neuer Olivares AI-Binärdateien oder Pakete
   ([Release verifizieren](/de/how-to/verify-a-release/)).
2. **Upgrade im Wartungsfenster ausführen.** Folgen Sie
   [Upgrade und Rollback](/de/how-to/upgrade-and-rollback/) oder der
   [Paketinstallation](/de/how-to/install-from-packages/).
3. **FIM-Diff prüfen.** Führen Sie direkt nach dem Upgrade eine Prüfung aus und stellen
   Sie sicher, dass sich ausschließlich die erwarteten Hashes geändert haben.
4. **Baseline neu erstellen und extern signieren.** Erzeugen Sie die neue FIM-Datenbank,
   signieren Sie sie extern (oder geben Sie die Version in Tripwire/Samhain `yule` frei)
   und bewahren Sie die vorherige Baseline unveränderlich für forensische Vergleiche auf.

## 6. Verifizierungs-Checkliste

- [ ] Eine kontrollierte Teständerung (z. B. eine Testdatei unter `/etc/olivares/`) löst innerhalb eines Prüfintervalls einen Drift-Alarm im SIEM aus.
- [ ] Das Erstellen, Ändern und Löschen von Dateien in aktiven Arbeitsverzeichnissen und `/var/lib/olivares/backups/` erzeugt **null** FIM-Alarme.
- [ ] Eine unsignierte Änderung an der lokalen AIDE-/Samhain-Datenbank schlägt bei der Signaturprüfung vor dem Scan fehl.
- [ ] Der externe unveränderliche Speicher enthält die aktuelle signierte Baseline sowie mindestens die Baseline des vorherigen Releases.
- [ ] Der administrative Host-Zugriff für FIM-Richtlinienänderungen erfolgt ohne öffentliches SSH.

## 7. Fehlerbehebung

| Symptom | Wahrscheinliche Ursache | Lösung |
|---|---|---|
| Hunderte Alarme pro Stunde unter `/var/lib/olivares/` oder in Arbeitsverzeichnissen | Veränderliche SQLite-/WAL-Dateien, Backups oder aktive Workspaces werden rekursiv überwacht | Explizite Ausschlüsse (`!` in AIDE, `[IgnoreAll]` in Samhain oder Ausschlussregeln in Tripwire) für Workspaces, Backups und `*.db-wal`/`*.db-shm` ergänzen. |
| Unerwartete Drift-Alarme direkt nach OS-Patching oder Olivares AI-Upgrade | FIM-Baseline wurde im Wartungsfenster nicht erneuert | Geänderte Pfade gegen Paketmanager-Historie (`rpm -V` / `debsums`) und Release-Prüfsummen prüfen, danach Baseline neu erstellen und signieren. |
| AIDE meldet Fehler zu `selinux` oder `xattrs` | AIDE-Binärdatei ohne SELinux-/xattr-Unterstützung gebaut oder Dateisystem ohne xattrs | Mit `aide --version` auf `WITH_SELINUX` und `WITH_XATTR` prüfen; nicht unterstützte Attribute nur auf Systemen ohne SELinux entfernen. |
| Signaturprüfung der lokalen AIDE-/Samhain-Datenbank schlägt vor dem Scan fehl | Lokale Datenbank beschädigt, manipuliert oder ohne Neusignatur aktualisiert | Letzte bekannte signierte Baseline aus dem unveränderlichen externen Speicher abrufen, Hashes vergleichen und mögliche Manipulation untersuchen. |
| Drift lokal erkannt, aber kein Alarm im SIEM | Falsche Syslog-Facility, SELinux blockiert Logger/Forwarder oder verworfenes UDP-Syslog | FIM-Alarme über TLS-Syslog oder strukturiertes File-Tail-Forwarding senden und SIEM-Aufnahme per kontrolliertem Canary-Test prüfen. |

## Weiterführende Seiten

- [Bereitstellung härten](/de/how-to/security-hardening/): grundlegende Sicherheitskonfiguration für Olivares AI.
- [Release verifizieren](/de/how-to/verify-a-release/): kryptografische Prüfung vor Installation oder Upgrade.
- [Upgrade und Rollback](/de/how-to/upgrade-and-rollback/): geplanter Wartungsablauf vor neuer FIM-Baseline.
- Audit an Splunk weiterleiten (Olivares AI Business) und an Ihr SIEM pushen (Olivares AI Business): Anwendungs-Audit-Trails mit Host-FIM-Alarmen korrelieren.
- [Sicherheitsmodell](/de/explanation/security/security-model/) und [Bedrohungsmodell](/de/explanation/security/threat-model/): Vertrauensgrenzen und Annahmen bei Host-Kompromittierung.
