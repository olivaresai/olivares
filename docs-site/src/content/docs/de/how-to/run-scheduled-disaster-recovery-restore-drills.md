---
title: "Geplante Notfallwiederherstellung und Restore-Drills durchführen"
description: >-
  Automatisierte Backups und Verifizierung planen, zerstörungsfreie
  Restore-Drills auf einem isolierten Staging-Host oder in einer
  Wegwerf-Datenbank ausführen, Audit-Ketten prüfen und RPO/RTO dokumentieren.
---

Geplante Backups, Offsite-Replikation, `olivares dr verify`, `olivares dr drill`,
`olivares dr restore` und `olivares audit verify` sind in **jeder Edition**
verfügbar - **Olivares AI Community**, **Olivares AI Engineer** und
**Olivares AI Business**. **Olivares AI Engineer** ergänzt lokale Traces,
Metriken und Zustandsüberwachung; **Olivares AI Business** ergänzt den externen
Audit-Export (`olivares audit export`, `GET /v1/audit/export`), Baum-Nachweise,
Compliance-Berichte, SIEM/ITSM-Push sowie KMS-versiegelte Signierschlüssel
(CMEK, BYOK und HYOK).

Ein ungetestetes Backup ist kein Backup. Regelmäßige zerstörungsfreie
Restore-Drills belegen, dass sich Ihre verschlüsselten `.drbundle`-Dateien mit
Ihrem hinterlegten KEK entschlüsseln, sauber wiederherstellen lassen und ein
kontinuitätssicheres Audit-Ledger innerhalb Ihrer RPO- und RTO-Ziele erhalten.

## Automatisierte Backups und Verifizierung planen

Konfigurieren Sie automatisierte Backups über den Konsolenbereich **Sicherungen**
(`/backups`) oder per `PUT /v1/console/dr/schedule` mit einem
Systemadministrator-Token (`system:admin`). Die Engine betreibt einen
Leader-gesteuerten periodischen Pump (`dr-backup-schedule`, gesteuert über
`OLIVARES_DR_SCHEDULE_INTERVAL`, Standard `1m`; `"0"` deaktiviert den Pump),
der die 5-Felder-Cron-Ausdrücke auswertet und Ergebnisse im Audit-Ledger
festhält.

| Planungsfeld | Zweck | Hinweise |
|---|---|---|
| `enabled` und `cron` | Sicherungstakt | 5-Felder-Cron-Ausdruck (z. B. `0 2 * * *`). |
| `retain_days` | Lokale Aufbewahrung | Nicht-negative Ganzzahl für die lokale Bundle-Aufbewahrung. |
| `local_target` | Verwaltetes Backup-Verzeichnis | Muss eingehängt und beschreibbar sein; erfordert Superadmin. |
| `verify_cron` | Takt für geplante Restore-Tests | Prüft automatisch das neueste geplante Backup und erfasst `last_verify_rto_ms`. |
| `rpo_hours` und `rto_minutes` | Wiederherstellungsziele | Grundlage für `rpo_exceeded` und `rto_exceeded`. |
| `offsite` | S3-kompatible Offsite-Kopie | Akzeptiert `endpoint`, `bucket`, `region`, `prefix`, `credential_ref` und `gfs` (`daily`, `weekly`, `monthly`, `yearly`, `keep_last`). |
| `require_dual_control_restore` | Konsolen-Restore-Sperre | Erfordert die Freigabe durch ein zweites Administratorkonto (Aktivierung sofort; Deaktivierung mit Wartefrist). |

Lesen Sie `GET /v1/console/dr/schedule`, um `last_run`, `next_run`,
`last_run_status`, `last_run_error`, `last_backup`, `backup_age_seconds`,
`last_verify`, `last_verify_status`, `last_verify_rto_ms`, `rpo_exceeded`,
`rto_exceeded` und `offsite_lock` (`compliance`, `governance`, `no_default`,
`none` oder `unknown`) zu überwachen.

Ein geplantes Backup oder ein geplanter Restore-Test, den ein Stopp oder Neustart
des Servers abbricht, endet als `failed` mit dem Grund `interrupted`
(`last_run_failure_reason`, `last_verify_failure_reason`) und läuft innerhalb
weniger Minuten nach dem nächsten Start noch einmal. Ein Server, der ohne
Vorwarnung endete (Absturz, Stromausfall), vermerkt das beim nächsten Start. Wird
auch der zweite Versuch abgebrochen, läuft der nächste zur geplanten Zeit. Bei
mehreren Knoten an einer PostgreSQL-Datenbank führt ihn nur der aktive Knoten
aus. Auch ein aus einem geplanten Backup wiederhergestellter Server startet mit
diesem Backup als `interrupted`, weil die Kopie während des Laufs entstand, und
erstellt ein neues.

Ein Wiederherstellungstest, der vor dem ersten geplanten Backup fällig wird, hat
noch nichts zu testen. Er vermerkt kein Ergebnis, `olivares dr status` und die
Backup-Seite der Konsole sagen das, und er läuft nach diesem Backup. War ein
Backup fällig und es gibt keines, oder sind die geplanten Backups ausgeschaltet,
endet der Test als `failed`.

## Zerstörungsfreie Restore-Drills ausführen

### Synthetischer Kontinuitäts-Drill

Führen Sie `olivares dr drill` aus, um ein ephemeres signiertes Ledger in einem
Scratch-Verzeichnis zu erzeugen, zu sichern, den temporären Bestand zu
zerstören, wiederherzustellen und die gesamte Kette zu prüfen, ohne ein
Produktions-Datenverzeichnis zu berühren:

```bash
olivares dr drill --events 100
```

Für PostgreSQL-Bestände übergeben Sie `--scratch-dsn` mit einem
Superuser-Wartungs-DSN, damit `dr drill` denselben Durchlauf zusätzlich in
Wegwerf-Datenbanken ausführt:

```bash
olivares dr drill --events 100 --scratch-dsn env:OLIVARES_SCRATCH_DSN
```

### Drill mit einem echten SQLite-Bundle (`--from`)

Um ein produktives SQLite-`.drbundle` ohne Engine und ohne Netzwerk in ein
Wegwerf-Verzeichnis wiederherzustellen, das gesamte Ledger erneut zu prüfen und
ein signiertes `dr.drill`-Ereignis im Audit-Ledger dieses Bestands zu
versiegeln:

```bash
sudo olivares dr drill \
  --from /var/backups/olivares/olivares-dr-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --rto-target 30m \
  --rpo-target 24h
```

Mit `--no-record` läuft der Drill ohne Eintrag eines `dr.drill`-Ereignisses im
Ledger. Exit-Code `7` bedeutet, dass das Bundle sauber wiederhergestellt und
verifiziert wurde, die gemessene RPO oder RTO jedoch das gesetzte Ziel
überschritten hat.

### Zerstörungsfreie Bundle-Prüfung (`dr verify`)

Für SQLite- und PostgreSQL-Bundles entpackt `olivares dr verify` das Bundle in
ein temporäres Verzeichnis, authentifiziert es, entschlüsselt die Schlüssel und
stellt es in einer Scratch-Umgebung wieder her:

```bash
# SQLite-Bundle
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-dr-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase

# PostgreSQL-Bundle (mit Wegwerf-Datenbank)
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-pg-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

Ohne `--scratch-dsn` prüft `dr verify` bei PostgreSQL nur Bundle-Integrität und
Schlüsselentschlüsselung und weist darauf hin, dass das Ledger nicht
wiederhergestellt oder erneut verifiziert wurde.

### Vollständiger Drill auf einem isolierten Staging-Host

Stellen Sie mindestens vierteljährlich ein echtes `.drbundle` auf einem sauberen,
isolierten Staging-Host (niemals auf dem Live-Produktionshost) wieder her, um
Host-Vorbereitung, Dienststart und Runbooks Ende-zu-Ende zu testen:

1. Erzeugen Sie auf einer geklonten VM vor der Wiederherstellung eine neue
   `/etc/machine-id`, damit der Staging-Host nicht die Produktions-Identität
   übernimmt:

   ```bash
   sudo rm -f /etc/machine-id && sudo systemd-machine-id-setup
   ```

2. Stoppen Sie den Olivares-AI-Dienst auf dem Staging-Host und führen Sie
   `olivares dr restore` aus:

   ```bash
   sudo systemctl stop olivares
   sudo olivares dr restore \
     --in /srv/dr-staging/olivares-dr-latest.drbundle \
     --passphrase-file /run/secrets/dr-passphrase \
     --data-dir /var/lib/olivares \
     --operator "sre-oncall" \
     --reason "Quarterly DR restore drill"
   ```

   Übergeben Sie `--force`, wenn ein belegtes Zielverzeichnis ersetzt wird, oder
   `--files-root <Verzeichnis>`, um registrierte Ordner unter einem anderen Pfad
   wiederherzustellen. Auf einem anderen Host wird die Wiederherstellung ohne
   aktive kommerzielle Lizenz abgeschlossen; eine Übertragung der
   Produktionslizenz ist für den Staging-Test nicht erforderlich.

3. Starten Sie die Staging-Engine (`sudo systemctl start olivares`) und prüfen
   Sie den Zustand.

## Wiederhergestellte Audit-Ketten und Datenbankintegrität prüfen

`olivares dr restore` authentifiziert das Bundle (`hmac-sha256-kek-v1`),
entschlüsselt die versiegelten Signierschlüssel, stellt den SQLite- oder
PostgreSQL-Store wieder her und schlägt mit einem Wert ungleich null fehl, wenn
das wiederhergestellte Ledger nicht kontinuitätssicher ist. Führen Sie nach dem
Start der Staging-Engine beide Prüfungen aus:

```bash
sudo olivares doctor --data-dir /var/lib/olivares
sudo olivares audit verify --data-dir /var/lib/olivares
```

Mit `olivares audit verify -o json` lässt sich die Ausgabe als Drill-Nachweis
archivieren (und optional per `--verify-report` an ein Support-Bundle anhängen).

## RPO und RTO dokumentieren

Erfassen Sie nach jeder geplanten Verifizierung und jedem Staging-Drill diese
Kennzahlen:

1. **Bundle-Metadaten**: Dateiname des Bundles, Zeitstempel (`taken_at`) und
   SHA-256-Digest (`bundle_sha256`).
2. **Gemessene RPO**: Alter des neuesten geprüften Backups
   (`backup_age_seconds` oder `rpo_seconds` aus `dr drill --from`) im Vergleich
   zu `rpo_hours` bzw. `--rpo-target`.
3. **Gemessene RTO**: Gesamtzeit für Entpacken, Authentifizieren, Entschlüsseln,
   Wiederherstellen, Starten und Verifizieren des Ledgers (`last_verify_rto_ms`
   oder `rto_ms` aus `dr drill`) im Vergleich zu `rto_minutes` bzw.
   `--rto-target`.
4. **Ledger-Nachweis**: `chain_ok`, Anzahl der Mandanten und Ereignisse sowie
   die `ledger_seq` des versiegelten `dr.drill`-Audit-Ereignisses.

Vollständige Hinweise zur Backup-Erstellung, Schlüsselverwahrung und zu den
PostgreSQL-Restore-Verträgen finden Sie unter
[Sichern und wiederherstellen](/de/how-to/backup-and-restore/) und
[Aktualisieren und zurückrollen](/de/how-to/upgrade-and-rollback/).
