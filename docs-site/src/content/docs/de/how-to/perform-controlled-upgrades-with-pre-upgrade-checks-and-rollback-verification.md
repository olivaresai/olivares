---
title: Kontrollierte Upgrades mit Vorabprüfungen und Rollback-Verifizierung durchführen
description: >-
  Enterprise-Leitfaden für Upgrades und Rollbacks von selbst gehostetem
  Olivares AI: Vorabprüfungen mit doctor und Kanalprüfung, Verifizierung
  verschlüsselter DR-Backups, 90-Sekunden-Drain-Semantik, Binary-/Paket-/
  Docker-Compose-Upgrades, PostgreSQL-Migrationsprüfungen und geübte
  Rollback-Wiederherstellung.
---

## Zusammenfassung

Ein kontrolliertes Upgrade von Olivares AI umfasst fünf aufeinanderfolgende Phasen: Prüfung des Host-Zustands und der Upgrade-Berechtigung mit `olivares doctor`, `olivares migrate status` und `olivares upgrade --check`; Erstellung und Verifizierung eines verschlüsselten Disaster-Recovery-(DR-)Bundles mit dem **aktuell installierten** Binary vor jeder Änderung; Einhaltung des 90-Sekunden-Zeitfensters für geordnetes Herunterfahren und Drain; Durchführung des bereitstellungsspezifischen Upgrades (Paketmanager, `olivares upgrade` oder Digest-gepinntes Docker-Compose-Rollout); sowie Nachweis der Bereitschaft nach dem Upgrade zusammen mit einem erprobten Rollback-Pfad.

Da ein älteres Olivares-AI-Binary **den Start gegen eine neuere Core-Schemaversion als unterstützt verweigert**, ist ein reines Binary-Downgrade niemals ein Daten-Rollback. Ein verifiziertes DR-Backup vor dem Upgrade samt Passphrase oder KEK ist zwingend erforderlich, sobald ein Release das Core-Schema vorantreibt.

## Architektur und Voraussetzungen

Olivares AI unterstützt fünf Upgrade-Pfade, die jeweils das Datenverzeichnis (`/var/lib/olivares`), die Audit-Signierschlüssel und das TLS-Material erhalten und beim Start idempotente Online-Expand-Contract-Migrationen anwenden:

| Bereitstellungsart | Unterstützter Upgrade-Pfad | Verhalten bei Vorab-Snapshots |
|---|---|---|
| Natives `deb`-, `rpm`-, `apk`- oder Arch-Paket | Host-Paketmanager (`olivares upgrade` bricht bei Paketinstallationen mit Exit `2` ab) | Auf systemd-`deb`- und `rpm`-Hosts erstellen Upgrades einen lokalen Vorab-Snapshot unter `/var/lib/olivares/backups/pre-upgrade/` (behält die letzten 3; PostgreSQL-Hosts benötigen `--admin-dsn` in `/etc/olivares/olivares.env` und `pg_dump`) |
| Eigenständiges Host-Binary unter systemd | `olivares upgrade`, gefolgt von `systemctl restart olivares` | Behält eine mit Zeitstempel versehene Sicherung der ausführbaren Datei; erstellt **kein** Datenbank-Backup - führen Sie zuerst `olivares dr backup` aus |
| Lizenziertes Olivares AI Engineer oder Business | Lizenzierter Paketkanal bei `deb`/`rpm`; `olivares upgrade --edition engineer` oder `--edition business` bei eigenständigen Binaries | Ein einfaches `olivares upgrade` wird bei lizenzierten Builds abgelehnt, damit der öffentliche Community-Kanal die Edition nicht herabstuft |
| Docker oder Docker Compose | Verifiziertes Digest-gepinntes Image laden und Container auf demselben Volume `olivares-data` neu erstellen | Lizenzierte Container laden vor dem Bedienen den passenden lizenzierten Build in `ota/` im Datenvolume |
| Kubernetes / Helm (Olivares AI Business) | Deklaratives Image-Update (`helm upgrade` oder `ControlPlane` `spec.image`) | Führen Sie niemals `olivares upgrade` in einem Pod aus; der nächste Rollout überschreibt es |

### Zeitbudget für geordnetes Herunterfahren und Drain (90 Sekunden)

Sowohl `packaging/systemd/olivares.service` (`TimeoutStopSec=90s`, `KillMode=mixed`) als auch `deploy/compose/docker-compose.yml` (`stop_grace_period: 90s`) gewähren ein **90-Sekunden**-Zeitfenster. Bei einem kontrollierten Stopp durchläuft die Engine eine bis zu 89 Sekunden dauernde Sequenz:

1. Entleert primäre HTTP/gRPC-Listener (bis zu 20 s) und zusätzliche Editions-Listener (bis zu 5 s).
2. Schreibt den finalen Audit-Ledger-Checkpoint (bis zu 10 s).
3. Schließt verwaltete Agenten-Werkzeuge (bis zu 5 s).
4. Wartet auf Laufzeit-Schleifen zum Beenden aktiver Sitzungen und Widerrufen von Sitzungs-Zugangsdaten (bis zu 30 s).
5. Gibt die HA-Führungsrolle auf (bis zu 5 s) und gibt Editions-Ressourcen frei (bis zu 2 s).
6. Leert Traces und schließt Event-Bus sowie Pools (bis zu 5 s).
7. Schließt den Speicher sauber (bis zu 7 s).

Verkürzen Sie `TimeoutStopSec` oder `stop_grace_period` niemals unter `90s`. Dockers Standardfrist von 10 Sekunden sendet `SIGKILL` mitten im Drain und verwandelt reguläre Upgrades in unsaubere Abbrüche.

## Schritt 1: Vorabprüfungen für Gesundheit, Schema und Kanal ausführen

Prüfen Sie vor jedem Schreibvorgang den Ausgangszustand, den Migrationsstatus und den Upgrade-Plan:

```bash
# 1. Host-/Container-Zustand und Sitzungsabschottung prüfen
olivares doctor

# 2. Lokale Bereitschaft bestätigen (Exit 0 = bereit)
olivares readyz --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/public/tls.crt --timeout 3s

# 3. Aktuellen Schema-Migrationsstatus lesen (schreibgeschützt)
olivares migrate status --data-dir /var/lib/olivares

# 4. Upgrade-Plan ohne Dateiänderungen anzeigen
olivares upgrade --check
```

Beachten Sie die Statuszeile von `olivares upgrade --check`:

- `up to date` oder `upgrade available`: bereit für das weitere Vorgehen.
- `DOWNGRADE (blocked unless --force-rollback)`: anhalten und Zielkanal prüfen (`--channel stable` oder `--channel security`).
- `UNKNOWN`: die installierte Version konnte nicht ermittelt werden (z. B. bei `noexec`-Mount oder Eigenbau). Übergeben Sie `--current-version <installed-version>`, damit Anti-Rollback- und Mindestversionsprüfungen aktiv bleiben.

Für Air-Gap-Bereitstellungen (Offline-Installation erfordert Olivares AI Enterprise; Community unterstützt `--check` schreibgeschützt):

```bash
olivares upgrade --bundle ./olivares-release.tar.gz --check
```

## Schritt 2: DR-Backup vor dem Upgrade erstellen und verifizieren

Erstellen Sie vor dem Upgrade ein verschlüsseltes, Ledger-Kontinuitäts-sicheres DR-Bundle mit dem **aktuell installierten** Release. Bei laufender Engine protokolliert `olivares dr backup` den Vorgang im Audit-Ledger; melden Sie sich dazu als Superadmin an (`sudo olivares login`) oder nutzen Sie `--token-file <file>`.

### SQLite-Host-Bereitstellung

```bash
sudo install -d -m 0700 /var/backups/olivares
BUNDLE="/var/backups/olivares/olivares-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"

sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass

sudo olivares dr verify \
  --in "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass
```

### PostgreSQL-Bereitstellung (Owner-/App-/Admin-Rollentrennung)

```bash
sudo install -d -m 0700 /var/backups/olivares
BUNDLE="/var/backups/olivares/olivares-pg-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"

sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass

sudo olivares dr verify \
  --in "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass
```

### Docker-Compose-Bereitstellung

```bash
BACKUP_TS="$(date -u +%Y%m%dT%H%M%SZ)" \
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.backup.yml \
               -f - --profile backup run --rm backup <<'YAML'
services:
  backup:
    volumes:
      - /srv/olivares-dr/dr-pass:/run/secrets/dr-pass:ro
YAML
```

Kopieren Sie das verifizierte `.drbundle` an einen externen Standort und stellen Sie sicher, dass die Passphrase-Datei außerhalb des Hosts gesichert ist.

## Schritt 3: Kontrolliertes Upgrade ausführen

### Pfad A: Eigenständiges systemd-Binary (`olivares upgrade`)

`olivares upgrade` lädt das signierte Kanal-Manifest herunter, prüft dessen Ed25519-Signatur offline, erzwingt Anti-Rollback- und Mindestversionsregeln, bindet den Download an den signierten SHA-256-Digest, testet `version` am Kandidaten, tauscht atomar aus (mit zeitgestempelter Sicherung des vorherigen Binarys) und lässt den laufenden Prozess bis zum Neustart unberührt:

```bash
sudo olivares upgrade --yes
sudo systemctl restart olivares
```

Verwenden Sie `--channel security` für außerplanmäßige Sicherheitsreleases oder `--if-eligible --yes` für gestaffelte Rollout-Kohorten.

### Pfad B: Natives Paket (`deb`, `rpm`, `apk`, Arch)

Installieren Sie das neue Release-Paket über den Paketmanager Ihres Hosts (z. B. `apt-get install --only-upgrade olivares`, `dnf upgrade` oder `apk upgrade`). Auf systemd-`deb`- und `rpm`-Hosts erstellt das Paketskript einen Vorab-Snapshot unter `/var/lib/olivares/backups/pre-upgrade/` und startet den Dienst sauber innerhalb von `TimeoutStopSec=90s` neu.

### Pfad C: Docker Compose (Digest-gepinntes Rollout)

Prüfen Sie das neue Release-Image mit `cosign verify`, aktualisieren Sie `OLIVARES_IMAGE` in `deploy/compose/.env` auf das neue `@sha256:<digest>` und führen Sie vor dem Neuerstellen ein `pull` aus:

```bash
# Single-Node-SQLite:
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up -d --wait --wait-timeout 120

# Mandantenfähiges PostgreSQL-Override:
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml pull
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d --wait --wait-timeout 120
```

### Pfad D: PostgreSQL mit manueller Rechtevergabe (`migrate -> grant -> serve`)

Wenn Ihre PostgreSQL-Bereitstellung `olivares_owner` und `olivares_app` trennt und Tabellenrechte manuell vergibt (ohne `ALTER DEFAULT PRIVILEGES`), verweigert der Start Migrationen, die die App-Rolle nicht lesen könnte. Wenden Sie das Schema explizit an, vergeben Sie DML-Rechte und starten Sie erst danach die Engine:

```bash
olivares migrate apply --dsn env:DATABASE_URL --owner-dsn env:OWNER_DSN
psql "$OWNER_DSN" -c 'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app'
sudo systemctl start olivares
```

## Schritt 4: Aktualisierte Bereitstellung verifizieren

Führen Sie alle Nachprüfungen vor dem Schließen des Wartungsfensters aus:

```bash
# 1. Laufende Version gegen Zielrelease prüfen
olivares version

# 2. Bestätigen, dass der Kanal up to date meldet
olivares upgrade --check

# 3. Bereitschaft prüfen (HTTP 200, Exit 0)
olivares readyz --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/public/tls.crt --timeout 3s

# 4. Angewandte Migrationen prüfen (schreibgeschützt)
olivares migrate status --data-dir /var/lib/olivares

# 5. Abschottung und Dienstgesundheit erneut prüfen
olivares doctor
```

Bei Docker Compose führen Sie dieselben Befehle über `docker compose -f deploy/compose/docker-compose.yml exec olivares ...` aus.

## Schritt 5: Rollback-Verifizierung proben und durchführen

### Wiederherstellungsprobe vor dem Produktions-Upgrade

Prüfen Sie vor dem Produktions-Upgrade in einem temporären Verzeichnis, dass Ihr bisheriges Binary das Vorab-DR-Bundle wiederherstellen kann:

```bash
# PREVIOUS und CANDIDATE zeigen auf die geprüften bisherigen und neuen Binaries.
# DATA, RESTORED, BUNDLE und PASSPHRASE sind Arbeitsverzeichnisse (RESTORED zunächst nicht vorhanden).
"$PREVIOUS" dr backup --engine sqlite --data-dir "$DATA" --out "$BUNDLE" --passphrase-file "$PASSPHRASE"
"$PREVIOUS" dr verify --in "$BUNDLE" --passphrase-file "$PASSPHRASE"

# CANDIDATE auf DATA starten, anmelden und stoppen.
# Falls das Core-Schema gestiegen ist, muss PREVIOUS auf DATA fehlschlagen mit:
#   core schema version newer than this binary supports: database=... binary=...

"$PREVIOUS" dr restore --engine sqlite --data-dir "$RESTORED" --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

Verlangen Sie Exit `0` und bestätigte Ledger-Kontinuität, starten Sie `$PREVIOUS` auf `$RESTORED`, melden Sie sich mit dem ursprünglichen Konto an und prüfen Sie den Audit-Public-Key sowie die gespeicherten Daten. Für zerstörungsfreie RTO-Prüfungen steht außerdem `olivares dr drill` (mit `--scratch-dsn` für PostgreSQL) bereit.

### Produktions-Rollback-Verfahren

Falls das aktualisierte Release die Nachprüfung nicht besteht:

1. **Stoppen Sie jede Engine**, die auf den Speicher zugreift, und sichern Sie das aktualisierte Datenverzeichnis, die Konfiguration, TLS-Material und externe Sealer-Schlüssel für die Nachbereitung.
2. **Stellen Sie das Vorab-DR-Bundle mit dem Binary des vorherigen Releases wieder her**:
   - **SQLite:** in ein neues Verzeichnis wiederherstellen (`olivares dr restore --engine sqlite --data-dir <new-dir> --in <bundle> --passphrase-file <file>`) oder `--in-place --operator <name> --reason <ticket>` zum Ersetzen des ursprünglichen Verzeichnisses verwenden.
   - **PostgreSQL:** leere Zieldatenbank mit `olivares db init` vorbereiten und `olivares dr restore` mit `--engine postgres`, `--dsn`, `--owner-dsn`, `--admin-dsn` sowie einem frischen Signierschlüssel-Verzeichnis ausführen.
3. **Verifizieren Sie Ledger- und Audit-Schlüssel-Kontinuität** (Exit `0` von `dr restore` verlangen).
4. **Richten Sie Dienst oder Compose-Volume** auf den wiederhergestellten Speicher aus, wechseln Sie Binary oder Digest zurück auf das vorherige Release, starten Sie den Dienst und prüfen Sie mit `olivares readyz` und `olivares doctor`.

## Fehlerbehebung

| Symptom | Ursache | Lösung |
|---|---|---|
| `olivares upgrade` endet mit Exit `2` auf einem Linux-Server | Das Binary wird über `deb`, `rpm`, `apk` oder Arch verwaltet (`/usr/bin/olivares`) | Host-Paketmanager verwenden; `olivares upgrade --check` zeigt weiterhin den Plan |
| `olivares upgrade` endet mit Exit `5` („another olivares upgrade is already installing“) | Exklusive Upgrade-Sperre durch anderen Upgrade-Prozess aktiv | Auf Abschluss warten und erneut starten; nach einem Absturz gibt der Kernel die Sperre automatisch frei |
| `olivares upgrade --check` meldet `UNKNOWN` | Installierte Version nicht messbar (`noexec`-Mount oder Eigenbau) | Mit `--current-version <installed-version>` ausführen, damit Anti-Rollback- und `min_ver`-Schutz aktiv bleiben |
| Vorheriges Binary startet nach Rollback nicht (`core schema version newer than this binary supports`) | Das neue Release hat das Core-Schema erhöht; ein Binary-Downgrade macht Migrationen nicht rückgängig | Vorab-DR-Bundle mit dem vorherigen Binary wiederherstellen; niemals die Migrationshistorie manuell bearbeiten |
| Engine stoppt mit Exit-Code `15` und systemd startet nicht neu | `RestartPreventExitStatus=15` verhindert Neustartschleifen bei behebbaren Konfigurations-/Speicherfehlern | `journalctl -u olivares` prüfen, Ursache beheben und Unit neu starten |
| `olivares.service` überspringt Start wegen `ExecCondition` | Unterbrochener Rollback hinterließ `/var/lib/olivares-snapshots/rollback-in-progress` | Rollback erneut ausführen, um die Wiederherstellung sauber abzuschließen und die Markierung zu entfernen |

## Sicherheits- und Governance-Hinweise

- **Kein Hot-Patching im Betrieb:** Olivares AI patcht niemals laufende Binaries im Speicher. Live-Änderungen gelten für Daten, Quellen, Konnektoren, Secrets, Richtlinien und Lizenzen; Binary-Wechsel erfolgen stets über geordneten Drain und Neustart.
- **Nachvollziehbarkeit von `--force-rollback`:** `--force-rollback` erlaubt die Installation eines älteren Binarys und erzeugt einen Audit-Eintrag, umgeht jedoch weder die Core-Schema-Obergrenze noch die `min_ver`-Prüfung eines Manifests.
- **Ein Upgrade-Agent pro Binary:** Planen Sie keine überlappenden Timer über mehrere Kanäle; richten Sie höchstens einen Timer (`olivares upgrade --install-timer`) ein und ändern Sie bei Bedarf `--channel` an dieser einen Unit.

## Häufig gestellte Fragen

### Sichert `olivares upgrade` automatisch meine Datenbank?

Nein. `olivares upgrade` bewahrt lediglich eine zeitgestempelte Kopie der ersetzten ausführbaren Datei auf. Führen Sie vor jedem Upgrade `olivares dr backup` und `olivares dr verify` aus.

### Was geschieht bei einem Rollback mit Schreibvorgängen nach dem Vorab-Backup?

Die Wiederherstellung eines Vorab-DR-Bundles setzt Speicher und Audit-Ledger exakt auf den Zeitpunkt dieses Backups zurück. Bewahren Sie den aktualisierten Speicher vor dem Restore auf, um spätere Schreibvorgänge gesondert abzugleichen.

### Wie erkenne ich, ob ein Rollback per reinem Image-Wechsel ausreicht?

Prüfen Sie `olivares migrate status --data-dir /var/lib/olivares` vor und nach dem Upgrade und testen Sie das Kandidaten-Release vorab an einer Wegwerf-Kopie. Sobald ein Release die Core-Schemaversion anhebt, verweigert ein älteres Binary die Datenbank und erfordert die Wiederherstellung des Vorab-DR-Bundles.
