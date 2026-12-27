---
title: "Olivares AI-Zustand sichern und wiederherstellen"
description: >-
  Vollständiges Zustandsinventar und Wiederherstellungs-Playbook für Olivares AI-
  Workstations und -Server: SQLite- und PostgreSQL-Snapshots, KEK- und Sealer-
  Schlüsselverwahrung, Offsite-Replikation, Schlüsselrotation und verifizierte
  Wiederherstellung mit olivares dr.
---

In Olivares AI gehören vollständige Sicherung und Wiederherstellung auf einem sauberen System, geplante Sicherungen, Offsite-Replikation und die Rotation des Store-Schlüssels zu **Olivares AI Community** und funktionieren in **jeder Edition** (Olivares AI Community, Olivares AI Engineer und Olivares AI Business). Gemäß den Editions-Verwahrungsregeln von Olivares AI bleiben alle Daten, die von Funktionen oberhalb von Olivares AI Community geschrieben wurden, in der Datenbank sowie in `olivares dr backup`-Bundles erhalten, sodass eine Wiederherstellung auf einem lizenzierten Server den Zugriff darauf ohne Datenverlust zurückbringt. **Olivares AI Business** ergänzt Checkpoint-Signaturen außerhalb des Hosts (`OLIVARES_LEDGER_SIGNER`), erzwungene KMS-Schlüsselverwahrung (`OLIVARES_KEY_CUSTODY`, `OLIVARES_LEDGER_CUSTODY`). Sowohl `GET /v1/audit/verify` als auch `olivares audit verify` sind in jeder Edition verfügbar.

Eine Sicherung von Olivares AI ist keine einfache Datenbankkopie. Jedes Bundle (`*.drbundle`) muss die **Hash-Ketten-Kontinuität pro Mandant** und die **Verwahrung der Signierschlüssel** bewahren, damit das wiederhergestellte Audit-Ledger lückenlos verifiziert werden kann. Kann eine Wiederherstellung die Ledger-Kontinuität nicht nachweisen, beendet sich `olivares dr restore` mit einem Rückgabecode ungleich null.

## 1. Was der Zustand von Olivares AI umfasst

`olivares dr backup` verpackt den Store-Snapshot, die kryptografische Identität und den host-lokalen Zustand in ein gzip-komprimiertes Bundle, dessen Store-Snapshot in 1-MiB-AES-256-GCM-Chunks (`aes-256-gcm-chunked-v1`) versiegelt und dessen Manifest mit Ihrem Key-Encryption-Key authentifiziert wird (`hmac-sha256-kek-v1`).

| Zustandsklasse | Inhalt des Bundles | Hinweise und Verwahrungsregeln |
|---|---|---|
| **Store-Snapshot** | SQLite (`VACUUM INTO`) oder PostgreSQL (`pg_dump --format=custom`) oder ein `--pitr-ref`-Metadatenzeiger | Unterstützte PostgreSQL-Hauptversionen sind **15, 16, 17 und 18**; PITR-Begleitbundles enthalten keine Store-Bytes und ergänzen die WAL-Archivierung |
| **Signierschlüssel & Keyrings** | `*-signing.key` (`audit-signing.key`, `catalog-signing.key`, `policy-signing.key`), `memory-portability.key`, `communication-content-keyring.json`, `communication-cursor-keyring.json` | Mit dem Bundle-KEK verschlüsselt; Keyrings müssen reguläre Dateien mit den Rechten `0400`, `0440`, `0600` oder `0640` sein. Vom Betreiber gehaltene `OLIVARES_AUDIT_SIGNING_KEY_FILE` und per BYOK/CMEK gewrappte Schlüssel bleiben außerhalb des Bundles (`operator_keys`) |
| **Sealer-Schlüssel & Probes** | `secret-store.key`, `totp-seed.key`, `sso-secret.key`, `eventing-secret.key` sowie HMAC-SHA-256-Probes | Durch `OLIVARES_SECRET_STORE_KEY`, `OLIVARES_TOTP_SEED_KEY`, `OLIVARES_SSO_SECRET_KEY` oder `OLIVARES_EVENTING_SECRET_KEY` bereitgestellte Schlüssel gehören dem Deployment und werden nicht mitgeführt; setzen Sie bei der Wiederherstellung dieselben Werte |
| **Ausführungsidentität** | `execution-environment-id` | Bindet Anbieterkonten; ist `OLIVARES_EXECUTION_ENVIRONMENT_ID` auf dem Ziel anders gesetzt, verweigert die Wiederherstellung vor jedem Schreibvorgang |
| **TLS- & ACME-Material** | `tls.crt`, `tls.key`, lokale CA, `.local`-Sicherungspaar sowie ACME-Verlängerungszustand (`acme.json`, `acme-account.key`, `acme-credential-namespace`) aus dem Datenverzeichnis | Externe `--tls-cert`- / `--tls-key`-Pfade bleiben beim Deployment und erscheinen unter `not_included` |
| **Server-Zustandsdateien** | `sftp-host-key`, `enterprise-activation.audit.jsonl`, `enterprise-activation.audit.draining.jsonl`, `upgrade-audit.log` | Unter dem Bundle-KEK versiegelt (`O_NOFOLLOW`: verlinkte Dateien werden ausgelassen und in `not_included` genannt); Wiederherstellung mit Modus `0600`, Engine-Eigentümer und SELinux-Labels |
| **Lizenzverwahrung** | `license.key`, `license-trust.json`, `activation-refresh.json`, `channel-credential.tok`, `connect/` (Identitätsdateien) | Aktiv nur bei übereinstimmender `/etc/machine-id` wiederhergestellt; ein neuer Host erhält nur das Trust-Dokument (`sudo olivares activate --transfer` oder `sudo olivares license install <file>`). Hostgebundene Sperren in `connect/` werden ausgelassen. Überschreibungen per `OLIVARES_LICENSE_PATH` / `OLIVARES_LICENSE` bleiben beim Deployment |
| **Tool-Homes, Modulspeicher & Ordner** | Kopien von `profile-homes`, `tool-logins`, `tools`, `tools.jobs`, `session-skill-homes`, `accounts`, `gitpublish`, `skills`, `enterprise-activation.d`, `session-checkpoints`, `outside-stores`, von Editionen deklarierten Modulspeichern (`session-cockpit` unter Engineer/Business, bei SQLite per `VACUUM INTO` gesichert, unter PostgreSQL mit Knotenschlüssel/-zertifikat) und registrierten Ordnern. In den eigenen Ordnern des Datenverzeichnisses werden Sitzungstoken und die Werte aus dem Secret Store des Servers maskiert. Die eigenen Anmeldedaten der KI-Tools darin und die registrierten Ordner werden unverändert übernommen, versiegelt mit dem KEK des Bundles | Ausgeschlossen und in `not_included` genannt: `session-attachments`, `session-worktrees` (einschließlich nicht committeter Arbeit), `terminal-history`, `connect/` als Datenbaum, registrierte Ordner mit `backup: false` oder Symlink-Pfaden, Ad-hoc-Sitzungsordner (`session-workspaces`, `local-node-workspaces`), heruntergeladene Modelle (`ollama`, `model-servers`) und SMB-Dateien `/etc/olivares/netfolders/<name>.cred`. Verlinkte Datenverzeichnis-Unterbäume werden verfolgt und als echte Ordner wiederhergestellt. Nicht deklarierte Einträge erhalten die Art `unknown`: das Bundle wird ohne sie geschrieben und behalten, die CLI endet mit Exit `7` und API-Jobs als `failed` mit `failure_reason: "unknown_content"`, sofern nicht in `OLIVARES_DR_LEAVE_OUT` genannt |

:::note[Vom Betreiber gehaltener Audit-Schlüssel unter Produktions-PostgreSQL]
Im Einrichtungsprofil `postgres-prod` signiert der Server Ereignisse mit `/etc/olivares/pki/audit-ed25519.pem` (`OLIVARES_AUDIT_SIGNING_KEY_FILE`). Da das Bundle nur den öffentlichen Fingerabdruck (`operator_keys`) speichert und diesen privaten Schlüssel niemals mitführt, sichern Sie `/etc/olivares/pki/audit-ed25519.pem` zusammen mit Ihren Bundles (getrennt vom DR-KEK).
:::

## 2. Den DR-KEK wählen und schützen

Jeder Aufruf von `olivares dr backup`, `dr verify` und `dr restore` erfordert **genau eine** Quelle für den Key-Encryption-Key (KEK):

- **Argon2id-Passphrase-Datei:** `--passphrase-file <path>` oder `OLIVARES_DR_PASSPHRASE_FILE`
- **Rohe oder Base64-codierte 32-Byte-Schlüsseldatei (KMS-Pfad):** `--kek-key-file <path>` oder `OLIVARES_DR_KEK_FILE`

Ohne den KEK lassen sich weder die Signierschlüssel noch der Store-Snapshot entschlüsseln. Bewahren Sie den KEK in einem System getrennt von den `.drbundle`-Dateien auf.

Beim ersten Start legt eine Installation ohne gespeicherten Sicherungszeitplan einen täglichen Plan (`02:00 UTC`, 30 Tage Aufbewahrung, wöchentliche Verifizierung sonntags `03:00 UTC`) in `<data-dir>/backups/` an, versiegelt mit `<data-dir>/dr-recovery.key`, sofern `OLIVARES_DR_PASSPHRASE_FILE` nicht gesetzt ist. Prüfen Sie diesen Zustand und verschieben Sie Kopien auf ein externes Ziel:

```bash
sudo -u olivares olivares dr status
```

Um geplante Sicherungen auf ein dediziertes lokales Einhängeverzeichnis (z. B. `/mnt/olivares-backups/<uuid>`) zu richten:

```bash
sudo olivares dr target /mnt/olivares-backups/<filesystem-uuid>
# Oder zurück zum backups/-Ordner des Datenverzeichnisses:
sudo olivares dr target --default
```

## 3. Konsistente Sicherungen erstellen

Während `olivares serve` läuft, protokolliert `olivares dr backup` das Sicherungsereignis über die Engine-API im System-Audit-Ledger. Melden Sie sich als Superadmin an (`sudo olivares login` bei Paketinstallationen unter root) oder übergeben Sie `--token-file <file>` bzw. `OLIVARES_TOKEN` mit einem Superadmin-Token (`olivares tokens issue --superadmin`).

### SQLite (Workstations und Einzelknoten-Server)

SQLite-Sicherungen nutzen `VACUUM INTO` über WAL und sind im laufenden Betrieb von `serve` sicher:

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/olivares-sqlite-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

Passt ein wirksamer Sealer-Schlüssel (wie `OLIVARES_SECRET_STORE_KEY` oder `secret-store.key`) nicht zum Store, bricht `dr backup` vor dem Schreiben ab.

### PostgreSQL (logischer Snapshot oder PITR-Begleitbundle)

Unter PostgreSQL setzt `pg_dump` `row_security=off` und bricht unter `FORCE ROW LEVEL SECURITY` ab, wenn es als Anwendungsrolle ausgeführt wird. Übergeben Sie `--dsn`, `--owner-dsn` (bei der Owner/App-Aufteilung) und `--admin-dsn` (`NOSUPERUSER BYPASSRLS`) über `file:`- oder `env:`-Referenzen:

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out /var/backups/olivares/olivares-pg-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

Zwei weitere PostgreSQL-Varianten stehen in `olivares dr backup` bereit:

- **Vorab erstellter Dump (`--snapshot-file <path>`):** verpackt eine extern mit `pg_dump --format=custom` erzeugte Datei zusammen mit den Schlüsseln und dem Ketten-Manifest (übergeben Sie weiterhin `--admin-dsn` für eine vollständige Mandantenliste).
- **PITR-Begleitbundle (`--pitr-ref <uri>`):** schreibt ein Schlüssel- und Manifest-Bundle ohne Store-Bytes zur Kombination mit kontinuierlicher WAL-Archivierung (`deploy/postgres/backup/pitr-setup.md`).

Eine ausführliche Schritt-für-Schritt-Anleitung für Standard- und Container-Zeitpläne finden Sie unter [Sichern und wiederherstellen](/de/how-to/backup-and-restore/).

## 4. Offsite replizieren und Aufbewahrung erzwingen (3-2-1)

Ein Bundle, das nur auf dem geschützten Host liegt, ist kein Disaster Recovery. Replizieren Sie direkt in einen S3-kompatiblen Bucket (AWS S3, Cloudflare R2, MinIO, Wasabi) und bereinigen Sie nach dem Grandfather-Father-Son-Schema (GFS):

```bash
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --offsite-bucket olivares-dr \
  --offsite-region eu-west-1 \
  --offsite-prefix prod \
  --offsite-access-key-id-file /run/secrets/dr-akid \
  --offsite-secret-access-key-file /run/secrets/dr-secret \
  --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3
```

Für Ransomware-resistente Speicherung auf einem Bucket mit S3 Object Lock trennen Sie Schreib- und Bereinigungszugangsdaten:

1. Führen Sie `dr backup ... --offsite-immutable` mit mindestens einer `--gfs-*`-Stufe über ein Schreib-Credential ohne `s3:DeleteObject` aus. Jedes Bundle wird im Modus `COMPLIANCE` für die kürzeste GFS-Stufe gesperrt.
2. Führen Sie `olivares dr prune --offsite --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3` von einem Administrationshost mit einem separaten Pruner-Credential aus.

Verwalten Sie vorhandene Offsite-Bundles direkt mit `olivares dr push`, `olivares dr ls --offsite` und `olivares dr pull`:

```bash
olivares dr ls --offsite --offsite-bucket olivares-dr --offsite-region eu-west-1
olivares dr pull --name olivares-dr-20261214T020000Z.drbundle \
  --out /var/backups/olivares/restore.drbundle \
  --offsite-bucket olivares-dr --offsite-region eu-west-1
```

## 5. Vor einem Vorfall prüfen, verifizieren und üben

Lesen Sie das nicht-geheime Manifest eines Bundles (Engine, Mandanten, Kettenspitzen, `not_included`-Pfade) ohne Entschlüsselung:

```bash
olivares dr inspect --in /var/backups/olivares/olivares-dr-<ts>.drbundle
```

Verifizieren Sie ein Bundle zerstörungsfrei (entpackt, entschlüsselt, stellt in ein temporäres Ziel wieder her und prüft jede Ereignissignatur, jeden Checkpoint und jede Kettenspitze):

```bash
# SQLite (kein Datenbankserver erforderlich):
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase

# PostgreSQL (nutzt eine temporäre Datenbank samt Rollen über --scratch-dsn):
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

Um die RTO gegen Ihre SLO-Ziele an einem echten SQLite-Bundle zu messen und ein signiertes `dr.drill`-Audit-Ereignis aufzuzeichnen:

```bash
sudo olivares dr drill \
  --from /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --data-dir /var/lib/olivares \
  --rto-target 15m --rpo-target 24h
```

## 6. Zustand sauber wiederherstellen

Stoppen Sie die laufende Engine vor der Wiederherstellung, damit kein aktiver Schreiber mit dem wiederhergestellten Store oder den Dateien kollidiert. Antwortet eine Engine für `--data-dir`, bricht `olivares dr restore` ohne Änderungen ab.

### Prüfungen vor der Wiederherstellung

1. Installieren Sie dieselbe (oder eine neuere kompatible) Version von Olivares AI auf dem Zielhost.
2. Stellen Sie bei geklonten VMs eine eindeutige `/etc/machine-id` sicher (`sudo rm /etc/machine-id && sudo systemd-machine-id-setup`), sofern Sie nicht die Identität der Quellmaschine übernehmen wollen.
3. Exportieren oder konfigurieren Sie alle deployment-eigenen Sealer-Schlüssel (`OLIVARES_SECRET_STORE_KEY`, `OLIVARES_TOTP_SEED_KEY`, `OLIVARES_SSO_SECRET_KEY`, `OLIVARES_EVENTING_SECRET_KEY`) und `OLIVARES_EXECUTION_ENVIRONMENT_ID` passend zur Quellumgebung.
4. Legen Sie unter PostgreSQL einen vom Betreiber gehaltenen Audit-Signierschlüssel unter `/etc/olivares/pki/audit-ed25519.pem` (`0640`, Gruppe `olivares`) ab und provisionieren Sie die Datenbankrollen mit `olivares setup` oder `olivares db init`.
5. Setzen Sie unter PostgreSQL 15, 16, 17 und 18 `max_locks_per_transaction = 256` in `postgresql.conf` und starten Sie PostgreSQL neu, bevor eine Wiederherstellung einen bestehenden Bestand ersetzt.

### Wiederherstellung auf SQLite

Nutzen Sie `--in-place` auf einer bestehenden SQLite-Installation, um die Wiederherstellung vorab zu prüfen, bevor der aktive Store und die Schlüssel als `*.pre-restore-<timestamp>` beiseitegeschoben werden:

```bash
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --passphrase-file /run/secrets/dr-passphrase \
  --in-place --force \
  --operator "ops@example.com" --reason "Workstation recovery from nightly bundle"
sudo systemctl start olivares
```

Müssen registrierte Ordner auf einem Ersatzhost unter einem neuen übergeordneten Verzeichnis landen, ergänzen Sie `--files-root /srv/olivares-folders`.

### Wiederherstellung auf PostgreSQL

Wenn ein Bundle die isolierte Verzeichnisinventar-Routine enthält, übergeben Sie `--superuser-dsn` mit Ziel auf die Zieldatenbank (z. B. `.../olivares` statt `.../postgres`) und löschen Sie diese temporäre Superuser-DSN-Datei nach der Verifizierung:

```bash
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --superuser-dsn file:/run/secrets/target-dba.dsn \
  --passphrase-file /run/secrets/dr-passphrase \
  --force \
  --operator "ops@example.com" --reason "Disaster recovery restore"
sudo rm -f /run/secrets/target-dba.dsn
sudo systemctl start olivares
```

Den lokalen Wiederherstellungsstatus können Sie ohne Starten der Engine über `olivares dr restore-status --data-dir /var/lib/olivares -o json` einsehen.

### Verifizierung nach der Wiederherstellung

1. Bestätigen Sie, dass der Dienst gesund startet, und prüfen Sie `olivares doctor` sowie `olivares dr status`.
2. Verifizieren Sie das Audit-Ledger über die CLI erneut und gleichen Sie es mit Ihrem Off-Box-Checkpoint-Pin ab:
   ```bash
   sudo -u olivares olivares audit verify --data-dir /var/lib/olivares
   ```
3. Wenn das Deployment unter PostgreSQL den Eventing-Writer-Fence nutzt (**Olivares AI Engineer** und **Business**), prüfen Sie seine Durchsetzung:
   ```bash
   sudo olivares eventing fence verify --engine postgres \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn
   ```
4. Nach der Wiederherstellung auf einem anderen Server in einer kostenpflichtigen Edition übertragen oder installieren Sie die Lizenz (`sudo olivares activate --transfer` oder `sudo olivares license install <file>`).

## 7. Store-Verschlüsselungsschlüssel rotieren oder wiederherstellen

`secret-store.key` (der Anbieterschlüssel, von Agenten genutzte Secrets, Verbindungsdaten und Tresoreinträge versiegelt) lässt sich bei gestoppter Engine mit `olivares keys rotate-store` rotieren:

```bash
sudo systemctl stop olivares
sudo olivares dr backup --data-dir /var/lib/olivares \
  --out /var/backups/olivares/before-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase
sudo olivares keys rotate-store \
  --data-dir /var/lib/olivares \
  --backup /var/backups/olivares/before-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --actor "ops-oncall" --reason "Scheduled store key rotation"
sudo systemctl start olivares
sudo olivares dr backup --data-dir /var/lib/olivares \
  --out /var/backups/olivares/after-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

- Wenn `OLIVARES_SECRET_STORE_KEY` den Schlüssel aus der Umgebung bereitstellt (etwa über mehrere PostgreSQL-HA-Replikate hinweg), übergeben Sie `--next-key-file /run/secrets/next-store.key --confirm-every-node-gets-the-next-key` und aktualisieren Sie `OLIVARES_SECRET_STORE_KEY` auf jedem Knoten, bevor Sie einen davon starten.
- Wurde eine Rotation unterbrochen und hinterließ `secret-store-next.key`, führen Sie `olivares keys rotate-store` erneut aus, um sie abzuschließen, oder übergeben Sie `--abandon`, falls noch kein Secret neu versiegelt wurde.
- Nur wenn der Store-Schlüssel über alle Backups und Knoten hinweg dauerhaft verloren ist, führen Sie bei gestoppter Engine `olivares keys reset-store --confirm-lost-key --actor <name> --reason <why>` aus, um nicht mehr entschlüsselbare Secrets zu entfernen und den Vorgang im Audit-Ledger zu protokollieren, bevor Sie Anmeldedaten neu eintragen.
- Prüfen Sie die Verwahrung von Signierschlüsseln und KMS-Umschlägen jederzeit mit `olivares keys status` (oder `--verify-envelopes`, um versiegelte Umschläge gegen das konfigurierte KMS-Backend zu authentifizieren).

## Weiterführende Anleitungen

- [Sichern und wiederherstellen](/de/how-to/backup-and-restore/)
- [Upgrade und Rollback](/de/how-to/upgrade-and-rollback/)
- [Deployment härten](/de/how-to/security-hardening/)
- [Fehlerbehebung](/de/how-to/troubleshooting/)
