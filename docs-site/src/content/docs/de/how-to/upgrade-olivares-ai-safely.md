---
title: "Olivares AI sicher aktualisieren"
description: >-
  Kontrollierte Upgrades über DEB, RPM, Docker Compose und Olivares AI
  Server, Pre-Upgrade-Snapshots und DR-Backups, Gesundheitsprüfungen,
  sicheres Rollback sowie Editionswechsel zwischen Community, Engineer und Business.
---

Ein Olivares-AI-Upgrade ersetzt die Engine-Binärdatei und behält Ihr Datenverzeichnis, die Audit-Signaturschlüssel sowie das TLS-Material bei. Die Engine wendet Vorwärts-Schemamigrationen beim Start automatisch an. Da eine ältere Binärdatei ein neueres Kernschema ablehnt, erstellen Sie vor jedem Upgrade ein verifiziertes Backup.

Ausführliche Informationen zu Kanälen und Air-Gapped-Bundles finden Sie unter [Aktualisieren und zurückrollen](/de/how-to/upgrade-and-rollback/).

## 1. Bewährte Praxis für Pre-Upgrade-Snapshots und Backups

Erstellen Sie vor jedem Upgrade - auch bei routinemäßigen Patch-Releases - ein Disaster-Recovery-Backup mit dem **aktuell installierten** Release:

Während die Engine läuft, trägt `olivares dr backup` die Sicherung über die
Engine im Audit-Ledger ein. Melden Sie die CLI einmal unter demselben Konto an,
mit dem die Sicherung läuft (`sudo` läuft als `root`; eine Anmeldung mit Ihrem
eigenen Nicht-Root-Konto genügt daher nicht), oder übergeben Sie
`--token-file <file>` (oder `OLIVARES_TOKEN`):

```bash
sudo olivares login
```

Melden Sie sich mit einem Superadmin-Konto an oder verwenden Sie das Token eines Superadmin-Kontos (`olivares tokens issue --superadmin`): Der Ledger-Eintrag der Sicherung gilt für den ganzen Server, daher wird das Token einer Organisation, gleich mit welcher Rolle, abgelehnt, bevor die Sicherung beginnt.

```sh
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <ihre-dr-passphrase-datei>
```

Übergeben Sie bei PostgreSQL-Bereitstellungen `--engine postgres` mit `--dsn`, `--owner-dsn` und `--admin-dsn` (erforderlich für `pg_dump` gegen `FORCE ROW LEVEL SECURITY`-Tabellen). Verifizieren Sie das Bundle vor der Änderung an der Binärdatei:

```sh
sudo olivares dr verify \
  --in /var/backups/olivares/pre-upgrade-<zeitstempel>.drbundle \
  --passphrase-file <ihre-dr-passphrase-datei>
```

Bewahren Sie die Passphrase-Datei oder den KMS-Schlüssel (`--kek-key-file`) außerhalb des Hosts auf. Auf systemd-DEB- und -RPM-Hosts legen Paket-Upgrades zusätzlich einen lokalen Vorab-Snapshot unter `/var/lib/olivares/backups/pre-upgrade/` an (die letzten 3 bleiben erhalten); PostgreSQL-Hosts benötigen `--admin-dsn` in `/etc/olivares/olivares.env` sowie `pg_dump`.

## 2. Upgrade nach Installationsmethode

### Debian und Ubuntu (DEB)

Community:

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares
```

Engineer oder Business (über den von `olivares activate` konfigurierten lizenzierten Kanal):

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares-business
```

### RHEL, AlmaLinux, Rocky Linux und Fedora (RPM)

Community oder kostenpflichtige Editionen (aktualisiert `olivares` bzw. `olivares-business` zusammen mit `olivares-selinux` auf SELinux-Targeted-Hosts):

```sh
sudo dnf upgrade 'olivares*'
```

Paket-Upgrades starten einen laufenden `olivares`-Dienst nach dem Pre-Migration-Snapshot auf der neuen Version neu und belassen einen gestoppten Dienst gestoppt.

### Docker und Docker Compose

Ziehen Sie das Ziel-Image-Tag und erstellen Sie den Container mit demselben persistenten Datenvolume neu:

```sh
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up -d
```

Für Engineer oder Business aktivierte Container laden vor dem Start automatisch den passenden lizenzierten Build in `ota/` innerhalb des Datenvolumes herunter. Führen Sie `olivares upgrade` nicht gegen eine paketverwaltete `/usr/bin/olivares`-Binärdatei aus (der Befehl beendet sich absichtlich mit Exit-Code `2`).

### Olivares AI Server (Appliance) und eigenständige Binärdateien

Starten Sie auf Olivares AI Server die Appliance-Update-Unit:

```sh
# Licensed Olivares AI Engineer or Business builds only (without a license, this unit exits without updating):
sudo systemctl start olivares-appliance-update.service

# Community builds (unlicensed):
sudo dnf upgrade
```

Prüfen Sie bei eigenständigen Binärinstallationen (`install.sh`) zuerst den Plan und führen Sie dann das Upgrade aus:

```sh
olivares upgrade --check
sudo olivares upgrade
```

Geben Sie bei lizenzierten eigenständigen Binärdateien die aktive Edition (`--edition engineer` oder `--edition business`) an, damit nicht der Community-only-Standardkanal verwendet wird.

## 3. Gesundheit nach dem Upgrade prüfen

Bestätigen Sie die laufende Version, den Kanalstatus und die Host-Prüfungen:

```sh
olivares version
olivares upgrade --check
sudo olivares doctor
```

Prüfen Sie sowohl den Liveness- als auch den Readiness-Endpunkt am HTTPS-Listener der Engine:

```sh
curl -fsS -k https://127.0.0.1:8443/healthz
curl -fsS -k https://127.0.0.1:8443/readyz
```

`/healthz` bestätigt, dass der HTTP-Server antwortet (`200 {"status":"ok"}`); `/readyz` bestätigt, dass Store-Ping (und ggf. HA-Leadership) gesund sind, bevor Sie wieder Datenverkehr auf den Knoten leiten.

## 4. Sicheres Rollback

`olivares upgrade --force-rollback` erlaubt die Installation einer älteren ausführbaren Datei und schreibt einen Audit-Eintrag, **aber eine ältere Binärdatei lehnt ein neueres Kernschema ab** (einschließlich additiver Migrationen). Bearbeiten Sie niemals die Migrationshistorie.

So rollen Sie nach einem Schema-Fortschritt zurück:

1. Stoppen Sie die Engine (`sudo systemctl stop olivares` oder stoppen Sie den Container).
2. Sichern Sie das aktualisierte Datenverzeichnis, die Konfiguration, das TLS-Material und externe Sealer-Schlüssel zur Nachprüfung.
3. Stellen Sie mit der **Binärdatei des vorherigen Releases** das in Schritt 1 erstellte Pre-Upgrade-`.drbundle` wieder her (siehe [Sichern und wiederherstellen](/de/how-to/backup-and-restore/)).
4. Bestätigen Sie, dass Ledger-Kontinuität und Audit-Schlüsselprüfung erfolgreich sind, starten Sie dann das vorherige Release und prüfen Sie erneut `/readyz`.

## 5. Editionswechsel (Community → Engineer → Business)

Gemäß dem Editionsmodell:

- **Community** (kostenlos, AGPL-3.0) bietet die Grundlagen für Einzelpersonen und kleine Server: Sessions, Chat, eigene Provider, Terminal, Dateien, Git, lokale Benutzer, Backup, Update, OS-Confinement und das signierte Audit-Protokoll.
- **Engineer** (19 US$/Monat oder 190 US$/Jahr, 1 aktiver Server) enthält alles aus Community plus Multi-Session-Cockpit, Access Map, Regeln, Skills, Knowledge, MCP-Server, Nutzung und Limits, Ordnerfreigaben für Personen, geteilte Provider und Agenten-Geheimnisse.
- **Business** (99 US$/Monat oder 990 US$/Jahr, 1 aktiver Server) enthält alles aus Engineer plus Organisationsidentität (SSO/LDAP), Gruppen und Abteilungen, administrativ zugewiesene Provider und Limits, Mitgliederportal, personenübergreifende Aufsicht, Verbindungen, Protokollexport/-aufbewahrung, Compliance und Flottenverwaltung. Alle vier Business-Familien sind ohne Benutzerlimit enthalten.

Für den direkten Wechsel von Community zu Engineer oder Business:

```sh
sudo olivares activate
sudo olivares license status --data-dir /var/lib/olivares
```

Auf DEB- und RPM-Hosts richtet `olivares activate` den lizenzierten Kanal ein und wechselt auf das Paket `olivares-business` (das Engineer und Business enthält). Falls der lizenzierte Kanal Ihre aktuelle Engine-Version noch nicht führt, starten Sie nach Veröffentlichung `sudo olivares edition-switch`. Um eine Lizenz auf einen anderen Server zu verschieben, führen Sie `sudo olivares deactivate` auf dem alten Host aus (oder `sudo olivares activate --transfer` auf dem neuen, bis zu 3 Transfers in 30 Tagen).

Bei Deaktivierung oder Ablauf bleiben gespeicherte Daten lesbar, exportierbar und löschbar; kostenpflichtige Routen antworten bis zur Reaktivierung mit `403 edition_required`.
