---
title: "PostgreSQL-Verbindungspooling und Major-Version-Upgrades konfigurieren"
description: >-
  Dimensionieren Sie PostgreSQL-Verbindungspools in Olivares AI mit
  OLIVARES_DB_MAX_CONNS, setzen Sie Session-Pooling und Least-Privilege-Rollen
  durch, führen Sie Online-Expand-Contract-Migrationen aus und planen Sie
  verifizierte PostgreSQL-Upgrades für die Versionen 15 bis 18.
---

**Kurzfassung:** Olivares AI begrenzt den PostgreSQL-Anwendungspool pro Knoten standardmäßig über `OLIVARES_DB_MAX_CONNS` auf **20 Verbindungen**, zuzüglich dedizierter Verbindungen für die HA-Leader-Wahl, Schemamigrationen und optional die mandantenübergreifende Administration (`--admin-dsn`). Wenn Sie einen Connection-Pooler wie PgBouncer einsetzen, **müssen Sie Session-Pooling (`pool_mode = session`) verwenden**: Transaction-Pooling unterbricht sowohl die fail-closed-`search_path`-Fixierung der Engine als auch sitzungsbasierte Advisory-Locks. Für PostgreSQL-Major-Upgrades innerhalb der unterstützten Versionen (**PostgreSQL 15, 16, 17 und 18**) kombinieren Sie ein verschlüsseltes `olivares dr`-Backup samt Scratch-Verifizierung mit `olivares db check --strict` und `olivares migrate status`.

## Architektur und Voraussetzungen

Olivares AI nutzt PostgreSQL für mandantenfähige Skalierung, Row-Level Security (`FORCE ROW LEVEL SECURITY`) und Active-Passive-HA-Koordination. Prüfen Sie vor der Pool-Dimensionierung oder einem Major-Upgrade folgende Voraussetzungen:

- **Unterstützte PostgreSQL-Hauptversionen:** PostgreSQL **15, 16, 17 und 18** (verifizierte DR-Restore-Control-Verträge decken 15, 16, 17 und 18 ab).
- **Passende Client-Werkzeuge:** Installieren Sie `postgresql-client-<major>`, damit `pg_dump --version` und `pg_restore --version` exakt zur Hauptversion des PostgreSQL-Zielservers passen.
- **Least-Privilege-Rollenmodell:**
  - `--dsn` (Anwendungsrolle, z. B. `olivares_app`): muss `NOSUPERUSER NOBYPASSRLS` besitzen. Die Engine verweigert den Start mit einer Superuser- oder `BYPASSRLS`-Rolle.
  - `--owner-dsn` (optionale Owner/App-Trennung, z. B. `olivares_owner`): muss `NOSUPERUSER NOBYPASSRLS` besitzen; hält das Tabelleneigentum und führt DDL-Migrationen aus.
  - `--admin-dsn` (mandantenübergreifende Admin-Rolle, z. B. `olivares_admin`; Olivares AI Community braucht sie oder die Mandanteninventar-Routine zum Starten): muss `NOSUPERUSER BYPASSRLS` besitzen; wird für DR-Backups, das Mandantenverzeichnis und mandantenübergreifende Aufgaben genutzt.
- **Geheimnissichere DSN-Referenzen:** Übergeben Sie DSNs per `file:/etc/olivares/secrets/app.dsn` (`0600`) oder `env:DATABASE_URL`, niemals als Klartext-Zugangsdaten in Prozessargumenten.

## 1. PostgreSQL-Verbindungspools dimensionieren

Jeder Olivares-AI-Knoten öffnet mehr als nur den Anwendungspool. Dimensionieren Sie `max_connections` in PostgreSQL so, dass alle Verbindungsklassen über sämtliche Knoten abgedeckt sind:

| Verbindungsklasse | Gesteuert über | Bedarf pro Knoten | Zweck |
| --- | --- | --- | --- |
| Anwendungspool | `OLIVARES_DB_MAX_CONNS` (Standard `20`) | Bis zu `OLIVARES_DB_MAX_CONNS` | Mandantengebundene Lese- und Schreibzugriffe unter RLS |
| HA-Leader-Lock | Dedizierte Keepalive-Sitzung | `1` dauerhafte Verbindung | Hält den sitzungsbasierten Advisory-Lock `olivares.leader.v1` |
| Mandantenübergreifender Admin-Pool | `--admin-dsn` | Begrenzter Admin-Pool | Hintergrund-Mandanteninventar, DR-Dumps, mandantenübergreifende Jobs |
| DDL-/Migrationssitzung | `--owner-dsn` (oder `--dsn` im Einzelrollenmodus) | Temporär beim Start oder `migrate apply` | Führt Expand-Contract-Migrationen unter einem Advisory-Lock aus |
| DR-Koordinationssperre | Dedizierte Einzelsitzung | Temporär während `olivares dr` | Serialisiert Backup-/Restore-Läufe ohne Konkurrenz zum Anwendungspool |

Verwenden Sie folgende Kapazitätsformel für `max_connections`:

```text
max_connections >= (Knoten * (OLIVARES_DB_MAX_CONNS + admin_conns + 4)) + superuser_reserved_connections + Betriebsreserve
```

Für ein Active-Passive-HA-Setup mit zwei Knoten, dem Standardwert `OLIVARES_DB_MAX_CONNS=20` und einem kleinen Admin-Pool bietet der PostgreSQL-Standardwert `max_connections = 100` ausreichend Reserve. Erhöhen Sie bei hoher Parallelität `OLIVARES_DB_MAX_CONNS` in der Dienstumgebung und passen Sie `max_connections` in PostgreSQL entsprechend an:

```bash
# Beispiel: systemd-Drop-in oder Umgebungsdatei (/etc/olivares/olivares.env)
OLIVARES_DB_MAX_CONNS=32
```

Ist `OLIVARES_DB_MAX_CONNS` nicht gesetzt, nicht positiv oder nicht numerisch, protokolliert Olivares AI eine Warnung und fällt auf `20` zurück, statt einen unbegrenzten Pool zu öffnen.

## 2. Externe Connection-Pooler sicher konfigurieren

Olivares AI arbeitet zuverlässig hinter einem Session-Mode-Pooler (wie PgBouncer), ohne fragile Startup-Parameter zu erzwingen:

1. **Zwingend `pool_mode = session` verwenden:** Betreiben Sie Olivares AI niemals hinter einem Transaction-Mode- (`pool_mode = transaction`) oder Statement-Mode-Pooler.
   - **Fail-closed-`search_path`-Fixierung:** Auf jeder neuen physischen Verbindung fixiert Olivares AI `search_path` über `SELECT pg_catalog.set_config('search_path', $1, false)` sowohl bei der Verbindungsvalidierung als auch nach dem Verbindungsaufbau und prüft den Rückgabewert. Die Engine setzt bewusst keine `RuntimeParams` im Startup-Paket, damit Pooler Verbindungen nicht mit `FATAL: unsupported startup parameter` ablehnen. Im Transaction-Pooling geht der sitzungsgebundene `search_path` zwischen Transaktionen verloren oder wird zurückgesetzt.
   - **Sitzungsbasierte Advisory-Locks:** Die HA-Leader-Wahl (`olivares.leader.v1`), die Serialisierung von Schemamigrationen und die DR-Koordination basieren auf sitzungsgebundenen PostgreSQL-Advisory-Locks (`pg_try_advisory_lock`). Transaction-Pooling multiplext Backend-Sitzungen und bricht den Sperrbesitz.
2. **Startup-Parameter nicht stillschweigend verwerfen:** Verzichten Sie auf `ignore_startup_parameters`-Workarounds für sicherheitskritische Parameter; Olivares AI verifiziert `search_path` auf jeder physischen Verbindung und lehnt manipulierte Verbindungen ab.
3. **TCP-Keepalives beibehalten:** Stellen Sie sicher, dass Idle-Timeouts zwischen Olivares AI, Pooler und PostgreSQL die Leader-Election-Sitzung nicht unbemerkt trennen.

Minimalbeispiel für PgBouncer:

```ini
[pgbouncer]
pool_mode = session
max_client_conn = 200
default_pool_size = 40
server_reset_query =
tcp_keepalive = 1
```

## 3. Rollen prüfen und Expand-Contract-Migrationen steuern

Prüfen Sie vor jedem Engine- oder PostgreSQL-Upgrade die Rollenberechtigungen und den Migrationsstand.

### Rollenstatus lesend überprüfen

```bash
olivares db check \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --strict
```

- Exit-Code `0`: Alle geprüften Rollen erfüllen die Boot-Guards.
- Exit-Code `1`: Eine Rolle verstößt gegen eine Startanforderung (z. B. `SUPERUSER`, `BYPASSRLS` auf `--dsn`/`--owner-dsn` oder fehlendes `BYPASSRLS` auf `--admin-dsn`).
- Exit-Code `6`: Ein Verbindungs- oder Zugriffsproblem verhinderte eine Bewertung.

### Migrationshistorie prüfen

```bash
olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
```

Olivares AI nutzt ein Online-**Expand-Contract**-Modell (`schema_migrations_core` plus modulbezogene Tracking-Tabellen). Ein Binary-Rollback über eine `contract`-Migration hinweg ist nicht sicher; prüfen Sie vor einem Downgrade immer `migrate status`.

### Berechtigungs-Preflight bei Owner/App-Trennung erfüllen

Bei getrennten Owner- und App-Rollen prüft der Startvorgang vor der ersten dauerhaften Schemaänderung, ob `olivares_app` effektive DML-Rechte auf neu erstellten Relationen erhält. Wählen Sie einen der beiden unterstützten Abläufe:

```bash
# Option A: Standardrechte für künftige Tabellen (automatisch durch `olivares db init --owner-role`)
psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'ALTER DEFAULT PRIVILEGES IN SCHEMA public
     GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO olivares_app;'

# Option B: Expliziter Dreiphasen-Rollout (migrate -> grant -> serve) für manuelle Rechtevergabe
olivares migrate apply \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn

psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app;'

olivares serve \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn
```

`olivares migrate apply` wendet das Schema an und beendet sich ohne Netzwerk-Listener, Leader-Wahl oder `--admin-dsn`.

## 4. PostgreSQL-Major-Version-Upgrade durchführen (15 auf 16, 17 oder 18)

Berücksichtigen Sie bei einem Hauptversionswechsel drei Besonderheiten von Olivares AI:

1. **DR-Restore-Control-Vertrag:** Hinterlegte DR-Restore-Controls sind an die PostgreSQL-Hauptversion gebunden (verifizierte Verträge: **15, 16, 17 und 18**). Ein Control wird nach einem In-Place-`pg_upgrade` niemals automatisch repariert; passen Katalog oder Rechte nicht mehr zur neuen Hauptversion, lehnt die DR-Prüfung es ab.
2. **PostgreSQL-17+-`pg_maintain`-Guard:** Ab PostgreSQL 17 vergibt die vordefinierte Rolle `pg_maintain` das `MAINTAIN`-Recht. Olivares AI liest `server_version_num` aus und lehnt Anwendungsrollen ab, die effektive `MAINTAIN`- bzw. `pg_maintain`-Rechte besitzen. Vergeben Sie `pg_maintain` niemals an `olivares_app`.
3. **Parität der Client-Binaries:** Stellen Sie sicher, dass `pg_dump` und `pg_restore` auf dem Olivares-AI-Host zur neuen PostgreSQL-Hauptversion passen, bevor neue Backups laufen.

### Schritt-für-Schritt-Upgrade

1. **Vorabprüfungen ausführen:**

   ```bash
   olivares doctor
   olivares db check --dsn file:/etc/olivares/secrets/app.dsn --owner-dsn file:/etc/olivares/secrets/owner.dsn --admin-dsn file:/etc/olivares/secrets/admin.dsn --strict
   olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
   ```

2. **Verschlüsseltes DR-Backup erstellen und in einer Scratch-Datenbank verifizieren:**

   ```bash
   sudo olivares login
   sudo install -d -m 0700 /var/backups/olivares
   BUNDLE="/var/backups/olivares/pre-pg-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"
   sudo olivares dr backup \
     --data-dir /var/lib/olivares \
     --engine postgres \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn \
     --admin-dsn file:/etc/olivares/secrets/admin.dsn \
     --out "$BUNDLE" \
     --passphrase-file /run/secrets/dr-pass

   sudo olivares dr verify \
     --in "$BUNDLE" \
     --passphrase-file /run/secrets/dr-pass \
     --scratch-dsn file:/run/secrets/scratch.dsn
   ```

3. **Olivares-AI-Knoten geordnet stoppen:**
   Stoppen Sie zuerst die Standby-Knoten und danach den aktiven Leader. Der Leader gibt seinen Advisory-Lock innerhalb der 5-Sekunden-Frist frei, sodass keine aktiven Sitzungen offen bleiben.
4. **PostgreSQL aktualisieren (empfohlen: sauberer Zielcluster + logisches Restore, alternativ gestuftes `pg_upgrade`):**
   - **Sauberer Zielcluster (empfohlen bei Hauptversionssprüngen):** Stellen Sie die neue PostgreSQL-Hauptversion bereit, initialisieren Sie die Rollen mit `olivares db init`, installieren Sie das passende `postgresql-client-<major>`-Paket und stellen Sie das verifizierte DR-Bundle wieder her (mit gesetztem `--owner-dsn file:/etc/olivares/secrets/owner.dsn` bei Owner/App-Trennung).
   - **In-Place-`pg_upgrade`:** Folgen Sie der offiziellen PostgreSQL-`pg_upgrade`-Prozedur, führen Sie `VACUUM ANALYZE` aus, aktualisieren Sie `postgresql-client-<major>` auf dem Host und validieren Sie Ihre DR-Restore-Konfiguration neu, bevor geplante Backups fortgesetzt werden.
5. **Rollen erneut prüfen, Olivares AI starten und Nachprüfungen durchführen:**

   ```bash
   olivares db check \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn \
     --admin-dsn file:/etc/olivares/secrets/admin.dsn \
     --strict

   # Dienst starten, dann Bereitschaft und Schemastand prüfen
   curl -fsS https://olivares.internal:8443/readyz
   olivares status
   olivares doctor
   olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
   ```

6. **Neues Basis-DR-Backup auf der neuen PostgreSQL-Hauptversion erstellen** und mit `olivares dr verify --scratch-dsn ...` prüfen.

## Fehlerbehebung

| Symptom | Wahrscheinliche Ursache | Lösung |
| --- | --- | --- |
| `FATAL: sorry, too many clients already` | `OLIVARES_DB_MAX_CONNS` × Knoten plus Leader-/Admin-/Betriebsverbindungen überschreiten `max_connections` | `OLIVARES_DB_MAX_CONNS` senken oder PostgreSQL-`max_connections` gemäß Kapazitätsformel erhöhen |
| Start schlägt mit `search_path reads back as ...` oder instabilen Advisory-Locks fehl | Pooler läuft im `transaction`- oder `statement`-Modus oder Middleware schreibt `search_path` um | PgBouncer auf `pool_mode = session` umstellen und Sitzungs-Umschreibungen deaktivieren |
| `olivares db check --strict` liefert nach Upgrade Exit-Code `1` | `olivares_app` erhielt `SUPERUSER`, `BYPASSRLS` oder (ab PostgreSQL 17) `pg_maintain` | Erhöhte Rechte von `olivares_app` entziehen und `olivares db check --strict` erneut ausführen |
| Start bricht mit Berechtigungs-Preflight-Fehler ab (`SQLSTATE 42501` verhindert) | Owner/App-Trennung ohne Standardrechte oder manuelle `GRANT`s auf neue Tabellen | `ALTER DEFAULT PRIVILEGES` setzen oder `migrate apply` → `GRANT` → `serve` ausführen |
| `DR restore control contract: PostgreSQL major <major> is unsupported` | Hauptversion liegt außerhalb von 15-18 oder In-Place-`pg_upgrade` hinterließ ein veraltetes Control | Auf PostgreSQL 15-18 wechseln und einen frischen DR-Backup-/Restore-Zyklus validieren |
| `pg_dump: server version mismatch` beim Backup | Installiertes `postgresql-client`-Paket ist älter als der aktualisierte PostgreSQL-Server | Passendes `postgresql-client-<major>` installieren und `pg_dump --version` prüfen |

## Sicherheits- und Governance-Hinweise

- **Integrität der Row-Level Security:** Lockern Sie niemals `NOSUPERUSER NOBYPASSRLS` auf `--dsn` oder `--owner-dsn`, um ein Upgrade-Problem zu umgehen - damit wird `FORCE ROW LEVEL SECURITY` wirkungslos.
- **Zugangsdaten-Hygiene:** Speichern Sie DSN-Dateien mit Modus `0600` im Besitz des Dienstbenutzers und vermeiden Sie Passwörter in Shell-Argumenten oder Unit-Dateien.
- **Audit-Kontinuität:** Führen Sie vor jedem Major-Upgrade ein verschlüsseltes `olivares dr`-Backup aus und verwahren Sie den Audit-Signaturschlüssel (`OLIVARES_AUDIT_SIGNING_KEY_FILE`) sowie den KEK getrennt.

## Häufig gestellte Fragen

### Kann ich PgBouncer im Transaction-Pooling-Modus mit Olivares AI verwenden?

Nein. Olivares AI fixiert `search_path` pro physischer Verbindung mit fail-closed-Verifizierung und nutzt sitzungsbasierte Advisory-Locks für HA-Leader-Wahl (`olivares.leader.v1`), Migrationsserialisierung und DR-Koordination. Verwenden Sie `pool_mode = session` oder verbinden Sie direkt mit abgestimmtem `OLIVARES_DB_MAX_CONNS`.

### Was passiert, wenn `OLIVARES_DB_MAX_CONNS` nicht gesetzt ist?

Olivares AI begrenzt den PostgreSQL-Anwendungspool automatisch auf `20` Verbindungen pro Knoten. Ein ungültiger oder nicht positiver Wert erzeugt eine Warnung und fällt ebenfalls auf `20` zurück.

### Welche PostgreSQL-Hauptversionen werden für DR-Restore-Controls unterstützt?

PostgreSQL 15, 16, 17 und 18 verfügen über verifizierte DR-Restore-Control-Verträge. Halten Sie `pg_dump` und `pg_restore` auf dem Host stets synchron zur Server-Hauptversion und führen Sie nach jedem Major-Upgrade einen Scratch-Verifizierungslauf durch.
