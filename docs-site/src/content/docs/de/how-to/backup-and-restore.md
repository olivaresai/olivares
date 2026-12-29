---
title: "Sichern und wiederherstellen"
description: >-
  Verschlüsselte, ledger-kontinuitätssichere Backups mit olivares dr: geplante
  Bundles für SQLite und Postgres, die Wiederherstellung, die die Kette
  verifiziert, der Drill, den Sie ausführen können, ohne die Produktion zu
  berühren — und die zwei Schlüssel, die entscheiden, ob Ihre Nachweise
  überleben.
---

Das Backup von Olivares AI hat eine schwierigere Aufgabe als die meisten: es
muss mit seinem **manipulationserkennbaren Ledger nachweislich intakt**
zurückkehren. `olivares dr` ist um diese Anforderung herum gebaut — jedes Bundle
zeichnet pro-Tenant-Kettenspitzen auf, die Wiederherstellung **schlägt mit
ungleich null fehl, wenn das wiederhergestellte Ledger nicht
kontinuitätssicher ist**, und `dr drill` prüft die Ledger-Kontinuität von
Sicherung zu Wiederherstellung an einem synthetischen Ledger in einem
Scratch-Verzeichnis und gibt die gemessene RTO aus; mit `--scratch-dsn` führt er
denselben Durchlauf auf PostgreSQL in Wegwerf-Datenbanken aus und gibt diese RTO
neben der SQLite-RTO aus. Er prüft keine Berechtigungen, keine Schlüsselverwahrung
und keine Wirkungen nach dem Wiederherstellungspunkt, und er berührt kein
Produktions-Datenverzeichnis.

Das Bundle wird unter einem **KEK verschlüsselt, den Sie bereitstellen** — einer
Argon2id-abgeleiteten Passphrase (`--passphrase-file`) oder einem rohen 32-Byte-
Schlüssel aus Ihrem KMS (`--kek-key-file`); genau einer ist erforderlich. Die
Audit- und Katalog-Signierschlüssel reisen **versiegelt** innerhalb des Bundles.

**Die registrierte DR-Wiederherstellungssteuerung unterstützt PostgreSQL 15, 16, 17 und 18** (gemessen mit 15.19, 16.15, 17.11 und 18.6). Andere Hauptversionen werden mit `DR restore control contract: PostgreSQL major <major> is unsupported (verified contracts: 15, 16, 17, 18)` abgewiesen; `<major>` ist die erkannte Hauptversion des Servers. Eine Steuerung wird niemals repariert: Nach einem Upgrade der bestehenden Installation auf eine neue Hauptversion wird eine Steuerung abgewiesen, deren Katalog und Berechtigungen nicht zur neuen Hauptversion passen.

Auch die Lizenz des Servers reist versiegelt im Bundle mit, zusammen mit dem
Vertrauensdokument, das sie prüft. Auf dem Server wiederhergestellt, auf dem es
erstellt wurde, bringt das Bundle die Lizenz zurück und sie funktioniert weiter;
eine Lizenz, die dieser Server bereits hat, bleibt erhalten. Der Server wird an
seiner Maschinen-ID (`/etc/machine-id`) erkannt: Eine virtuelle Maschine, die mit
derselben Maschinen-ID geklont wurde, gilt als derselbe Server und erhält die
Lizenz zurück; geben Sie einem Klon daher vor der Wiederherstellung eine eigene ID
(`sudo rm /etc/machine-id && sudo systemd-machine-id-setup`). Eine Lizenz ist
jeweils nur auf einem Server aktiv, und der Lizenzdienst verschiebt sie. Auf einem
anderen Server wiederhergestellt, bringt das Bundle daher nur das
Vertrauensdokument mit: Die Wiederherstellung sagt vor dem Start und in ihrer
letzten Zeile, dass der Server ohne aktive Lizenz zurückkommt, und nennt den
Befehl, der sie dort aktiviert (`sudo olivares activate --transfer` oder
`sudo olivares license install <file>` für eine Lizenzdatei). Bundles, die vor
1.0.2<!-- release-fixed --> erstellt wurden, enthalten keine Lizenz; auf einer kostenpflichtigen Edition
sagt die Wiederherstellung das. Eine Lizenz, die die Bereitstellung über
`OLIVARES_LICENSE_PATH` oder `OLIVARES_LICENSE` liefert, bleibt die der
Bereitstellung: Die Sicherung nennt sie unter dem, was sie auslässt.

## Was ein Backup enthält und was es auslässt

Für jeden Eintrag im Datenverzeichnis gilt eine Regel: Das Bundle nimmt ihn entweder mit oder lässt ihn aus einem angegebenen Grund aus.

- **Enthalten:** der Hauptspeicher (`VACUUM INTO` bei SQLite, `pg_dump` bei PostgreSQL) und jeder im Datenverzeichnis deklarierte Modulspeicher — einschließlich `session-cockpit` unter Olivares AI Engineer und Business (unter SQLite per `VACUUM INTO` gesichert; unter PostgreSQL enthält der Datenbank-Dump die Zeilen und `session-cockpit` Schlüssel und Zertifikat des Knotens); Signier- und Sealer-Schlüssel, lokale Kommunikations-Keyrings, `execution-environment-id`, TLS-Dateien im Datenverzeichnis, ACME-Verlängerungsdateien (`acme.json`, `acme-account.key`, `acme-credential-namespace`), der SFTP-Host-Schlüssel (`sftp-host-key`), Offline-Aktivierungs-Audit-Journale (`enterprise-activation.audit.jsonl`, `enterprise-activation.audit.draining.jsonl`), das Downgrade-Audit-Protokoll (`upgrade-audit.log`) und Lizenzverwahrung; die Datenbäume (`profile-homes`, `tool-logins`, `tools`, `tools.jobs`, `session-skill-homes`, `accounts`, `gitpublish`, `skills`, `enterprise-activation.d`, `session-checkpoints`, `outside-stores`, `session-cockpit`); sowie alle registrierten Ordner außer solchen mit `backup: false`.
- **Regelgemäß ausgelassen (in `not_included` genannt):** Nachrichtenanhänge (`session-attachments`), Sitzungs-Git-Worktrees einschließlich nicht committeter Arbeit (`session-worktrees`), Terminal-Verlauf (`terminal-history`), das Lizenzbindungs-Verzeichnis `connect/` (Identitätsdateien reisen auf demselben Host über die Lizenzverwahrung, hostgebundene Sperren bleiben zurück; auf einem anderen Host erneut aktivieren), Arbeitsordner von Sitzungen ohne registrierten Ordner (`session-workspaces` und unter Engineer/Business `local-node-workspaces` — führen Sie Sitzungen in einem registrierten Ordner aus oder sichern Sie diese Ordner separat mit), temporäre Dateien, Laufzeit-, Sperr-, Protokoll- (`olivares.log`) und Host-Metrikdateien, heruntergeladene Modelle (`ollama`, `model-servers`), `backups/` und `dr-recovery.key`, Lösch-Tombstones (`erasure-tombstones.jsonl`, `erasure-tombstone.key`, verlassen den Host nie) sowie Einhängepunkt-Einträge (`lost+found`, Quota-Dateien, `.snapshots`, `.snapshot`, `.zfs`).
- **Symbolische Links:** ein registrierter Ordner, dessen Pfad oder Elternverzeichnis seit der Registrierung ein Symlink geworden ist, wird abgelehnt und in `not_included` aufgeführt (am echten Pfad neu registrieren oder Bind-Mount nutzen). Ein per Symlink verknüpftes Unterverzeichnis auf oberster Ebene im Datenverzeichnis (`profile-homes`, `session-cockpit` usw.) wird beim Backup verfolgt und bei der Wiederherstellung als echtes Verzeichnis angelegt (Symlinks innerhalb eines Baums bleiben als Symlinks erhalten). Reguläre Verwahrungs- und Zustandsdateien (`*.key`, TLS, ACME, `sftp-host-key`, `upgrade-audit.log`) werden mit `O_NOFOLLOW` geöffnet: eine verlinkte Datei wird nicht kopiert und in `not_included` genannt.
- **Unbekannte Dateien oder Ordner (CLI-Exit `7`, API `failed`):** jeder Eintrag auf oberster Ebene wird einzeln entschieden (kein Platzhalter überspringt eine Datei stillschweigend). Enthält das Datenverzeichnis eine Datei oder einen Ordner, die keine Serverversion deklariert, schreiben und behalten CLI und API das Bundle ohne sie und nennen jeden Pfad in `not_included` (Art `unknown`). `olivares dr backup`, `dr verify` und `dr drill --from` enden mit `7`; Konsolen- und geplante Läufe sowie geplante Prüfungen enden als `failed` mit `failure_reason: "unknown_content"` und den ausgelassenen Pfaden. Verschieben Sie eigene Dateien aus dem Datenverzeichnis oder nennen Sie deren Namen auf oberster Ebene kommagetrennt in `OLIVARES_DR_LEAVE_OUT`, damit Sicherungen sie als ausgelassen vermerken und mit `0` enden. Namen, die der Server selbst führt, werden so nie ausgelassen. Ein Ordner, der einen registrierten Ordner und daneben noch etwas enthält, wird genauso entschieden, und sein Grund nennt, was daneben liegt.
- **Bundles aus 1.0.0<!-- release-fixed --> bis 1.0.5<!-- release-fixed -->:** sie lassen sich weiterhin wiederherstellen. Da sie kein `edition`-Feld enthalten, warnen `dr restore` und `dr verify` unter Engineer oder Business vor dem Schreiben, wenn `session-cockpit` fehlt (sowohl für SQLite als auch für Knotenschlüssel und -zertifikat unter PostgreSQL). Neuere Bundles speichern `edition`, sodass die Wiederherstellung eines Community-Bundles unter Business keine Fehlwarnung auslöst. Bundles aus 1.0.0<!-- release-fixed --> bis 1.0.5<!-- release-fixed --> enthielten `acme.json`, `acme-account.key`, `acme-credential-namespace`, `sftp-host-key`, `upgrade-audit.log` und `session-cockpit` noch nicht; bewahren Sie unter 1.0.5<!-- release-fixed --> Kopien neben jedem Backup auf und stellen Sie sie nach `dr restore` und vor dem ersten Start in `/var/lib/olivares/` wieder her (Dateien mit Modus `0600`, Eigentümer `olivares:olivares`, unter SELinux zusätzlich `restorecon`). `dr restore`, `dr verify` und die Notizen einer Wiederherstellung über die Konsole nennen diese Dateien in einer einzigen Warnung, außer `session-cockpit`, das unter Olivares AI Engineer und Olivares AI Business eine eigene Warnung hat. Eine Wiederherstellung über einen Server mit eigenen ACME-Dateien lässt diese an ihrem Platz, da das Bundle keine enthält, die sie ersetzen.

## Sichern

Während die Engine läuft, trägt `olivares dr backup` die Sicherung über die
Engine im Audit-Ledger ein. Melden Sie die CLI einmal unter demselben Konto an,
mit dem die Sicherung läuft (`sudo` läuft als `root`; eine Anmeldung mit Ihrem
eigenen Nicht-Root-Konto genügt daher nicht), oder übergeben Sie
`--token-file <file>` (oder `OLIVARES_TOKEN`):

```bash
sudo olivares login
```

Melden Sie sich mit einem Superadmin-Konto an oder verwenden Sie das Token eines Superadmin-Kontos (`olivares tokens issue --superadmin`): Der Ledger-Eintrag der Sicherung gilt für den ganzen Server, daher wird das Token einer Organisation, gleich mit welcher Rolle, abgelehnt, bevor die Sicherung beginnt.

**SQLite** (Single-Node) — sicher, während `serve` läuft (der Snapshot verwendet
`VACUUM INTO`; WAL erlaubt den gleichzeitigen Lesezugriff).

Bei einer Paketinstallation gehören das Datenverzeichnis und seine Schlüssel dem Dienstkonto `olivares`: Führen Sie die Sicherung mit `sudo` aus, wie die Wiederherstellung weiter unten, und schreiben Sie sie in ein Verzeichnis, das existiert. Legen Sie einmal eines an, das root gehört und für alle anderen gesperrt ist:

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

Fehlt das Ausgabeverzeichnis, sagt der Befehl das und nennt das Verzeichnis; ist eine Datei des Datenverzeichnisses nicht lesbar, nennt er sie und verlangt `sudo`.

**Postgres** — ein konsistentes `pg_dump --format=custom`, gesteuert durch
denselben Befehl (unten), oder Sie übergeben
einen vorgefertigten Dump mit `--snapshot-file`. Den Dump direkt auszuführen
**erfordert `--admin-dsn`**: `pg_dump` hält `row_security=off` und **bricht als
Anwendungsrolle ab**, sobald es Tabellen mit `FORCE ROW LEVEL SECURITY` erreicht.
Der Befehl **weist den Lauf deshalb von vornherein zurück**, statt ihn starten zu
lassen und am Ende nichts zu produzieren. Für nahezu null RPO erzeugt
`--pitr-ref` ein Keys+Manifest-Begleitbundle, das zu Ihrem WAL-archivierenden
PITR-Setup passt (`deploy/postgres/backup/pitr-setup.md`); die Wrapper-Skripte
`deploy/postgres/backup/pg-dump.sh` / `pg-restore.sh` paketieren denselben
Ablauf.

Auf einer postgres-prod-Installation führen Sie ihn als root (nach `sudo olivares login` oder bei laufender Engine mit `--token-file <file>`) mit den
Verbindungen aus, die `olivares setup` für den Dienst in `/etc/olivares/secrets`
geschrieben hat:

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out /var/backups/olivares/olivares-pg-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

`--owner-dsn` ist die Eigentümerrolle, die postgres-prod von der
Anwendungsrolle trennt: Das Backup führt seine Schemaprüfungen mit dieser Rolle
aus und verweigert sich ohne sie. Lassen Sie es nur bei einer Datenbank mit einer
einzigen Rolle weg.

Zwei Ehrlichkeitsschalter, die man kennen sollte:

- Das Backup **verweigert die Erfassung eines Ledgers, das zum
  Backup-Zeitpunkt nicht verifiziert** — `--allow-unverified` existiert, wird
  protokolliert und ist nicht empfohlen.
- Bei einem **vorgefertigten Snapshot** (`--snapshot-file` / `--pitr-ref`) ohne
  `--admin-dsn` warnt das Backup, dass die erfasste Tenant-Menge RLS-begrenzt und
  **unvollständig** sein kann — der Dump selbst ist korrekt; die Admin-Rolle wird
  für das **mandantenübergreifende Inventar des Manifests** benötigt. (`pg_dump`
  **direkt** auszuführen ist ein anderer Fall: Das wird rundweg zurückgewiesen,
  siehe oben.)

**Zeitplanung:** Jede Installation sichert sich vom ersten Start an selbst. Ist
kein Zeitplan gespeichert, hinterlegt die Engine eine tägliche Sicherung um
02:00 UTC mit 30 Tagen Aufbewahrung, einen wöchentlichen Wiederherstellungstest
am Sonntag um 03:00 UTC und ein RPO-Ziel von 24 Stunden. Sie schreibt die
Bundles nach `backups/` im Datenverzeichnis und versiegelt sie mit
`dr-recovery.key`, einem daneben erzeugten Schlüssel, sofern
`OLIVARES_DR_PASSPHRASE_FILE` keine eigene Passphrase-Datei benennt. Den Zeitplan
ändern oder deaktivieren Sie auf der Seite Backups in der Konsole; ein
gespeicherter Zeitplan — auch ein geleerter — wird bei einem Upgrade nie
überschrieben. Enthält `backups/` beim erstmaligen Speichern dieses Zeitplans
bereits Bundles, bleiben alle erhalten: Die Aufbewahrungsbereinigung bleibt aus,
bis Sie sie selbst einstellen. Da sich die Bundles den freien Speicherplatz mit
den Live-Daten teilen, behalten Sie diese Festplatte bei größeren Installationen
im Blick. `olivares dr status` zeigt den Zeitplan sowie die letzte Sicherung und
den letzten Wiederherstellungstest und meldet, wenn alle Kopien auf der
Datenplatte liegen:

```bash
olivares dr status
```

`olivares dr status` spricht mit der laufenden Engine und verwendet daher Ihre gespeicherte Anmeldung (oder `--server` / `OLIVARES_SERVER_URL` in Skripten). Melden Sie sich auf dem Server einmal mit `olivares login` an (siehe [Die CLI auf dem Server](/de/how-to/install-from-packages/)), oder führen Sie den Befehl ohne Anmeldung als Dienstkonto aus:

```bash
sudo -u olivares olivares dr status
```

Diese Kopien und ihr Schlüssel liegen auf derselben Platte wie die Daten — bei
einem Plattenausfall gehen alle drei verloren. Fügen Sie auf der Seite Backups
ein Offsite-Ziel hinzu (oder kopieren Sie ein Bundle mit `olivares dr push`) und
bewahren Sie den Wiederherstellungsschlüssel außerhalb des Hosts auf. Um ein
geplantes Bundle selbst zu prüfen, übergeben Sie diesen Schlüssel an
`olivares dr verify`: `--passphrase-file /var/lib/olivares/dr-recovery.key`.
Konnte jemand diesen
Schlüssel oder ein Bundle lesen,
[ersetzen Sie die Schlüssel des Servers](/de/how-to/replace-the-keys-of-a-server/).

Für einen eigenen Takt oder ein eigenes Ziel liefert der Compose-Stack außerdem ein
[Backup-Profil](/de/tutorials/getting-started/docker-compose/#3-verschlüsselte-dr-backups-das-backup-profil),
das Helm-Chart einen
[CronJob](/de/tutorials/getting-started/kubernetes/#4-geplante-verschlüsselte-backups);
auf Bare Metal cronen Sie den obigen Befehl. Die Zahlen in der Tabelle sind
Ziele. Für die Cron-Stufen ist das RPO-Ziel das Cron-Intervall. `dr drill`
misst die RTO an einem synthetischen Ledger (Wiederherstellung, Start und
Prüfung): SQLite immer, PostgreSQL, wenn Sie `--scratch-dsn` angeben. Er misst
kein RPO. Die gemessenen RTO-Werte, mit Ereigniszahl und Host, stehen in
`docs/DR-RUNBOOK.md`; sie sind nicht die Ziele dieser Tabelle.

| Stufe | Mechanismus | Ziel-RPO | Ziel-RTO |
|---|---|---|---|
| SQLite | `dr backup` per cron | das cron-Intervall | < 15 Min |
| Postgres logisch | `pg-dump.sh` per cron | das cron-Intervall | < 30 Min |
| Postgres PITR | Base-Backup + WAL-Archivierung | ≈ Sekunden | < 30 Min |

Spiegeln Sie Bundles **offsite** und halten Sie den KEK **getrennt von den
Bundles** (3-2-1): ein Backup auf demselben Host ist kein Disaster Recovery, und
ein Bundle, das mit seiner Passphrase reist, ist in keinem relevanten Sinne
verschlüsselt.

## Drill — bevor Sie ihn brauchen

`dr verify` prüft ein Bundle, **ohne Ihr Data-Dir zu berühren**. Unter SQLite
stellt es in einem Scratch-Verzeichnis wieder her und prüft die
Ledger-Kontinuität; bei einem Fehlschlag endet es ungleich null. Unter
Postgres geben Sie ihm einen Scratch-Server mit `--scratch-dsn`: Dort legt es
eine Wegwerf-Datenbank mit eigenen Rollen an, stellt das Bundle darin wieder her,
prüft das Ledger und löscht die Datenbank und die Rollen wieder. Führen Sie die
Prüfung so aus:

```bash
sudo olivares dr verify --in /var/backups/olivares/olivares-dr-<ts>.drbundle \
  --passphrase-file <your-dr-passphrase-file>

# Postgres: a superuser maintenance DSN of the server (the role olivares setup uses)
sudo olivares dr verify --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --passphrase-file <your-dr-passphrase-file> \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

Die DSN ist eine `file:`- oder `env:`-Referenz, nie Zugangsdaten inline. Ohne
`--scratch-dsn` wird ein Postgres-Bundle nur auf seinen Digest und die
Entschlüsselbarkeit seiner Schlüssel geprüft, und die Ausgabe sagt, dass das
Ledger nicht wiederhergestellt wurde.

`dr inspect --in <bundle>` gibt das Manifest aus (kein KEK nötig, keine Secrets
gezeigt) — welche Engine, welche Tenants, welche Kettenspitzen. Führen Sie den
Drill in derselben Kadenz wie das Backup aus; ein nicht verifiziertes Backup ist
eine Hoffnung, keine Kontrolle.

## Wiederherstellen

Installieren Sie zuerst dasselbe Release auf der Maschine, aus dem Paket oder als
Olivares AI Server. Das Paket startet den Dienst sofort nach der Installation, die
Maschine enthält also bereits einen neuen, leeren Server: Die Wiederherstellung
ersetzt ihn. Das erfordert `--force` und eine Erklärung, wer wiederherstellt und
warum (`--operator` und `--reason`), die im wiederhergestellten Ledger festgehalten
wird. Die Engine darf nicht laufen, während ihre Dateien ersetzt werden: Stoppen Sie
sie, stellen Sie wieder her und starten Sie sie dann. Eine Wiederherstellung
verweigert sich, solange eine Engine für das Datenverzeichnis antwortet, und ändert
nichts.

**SQLite:**

```bash
sudo systemctl stop olivares
sudo olivares dr restore --in /var/backups/olivares/olivares-dr-<ts>.drbundle \
  --data-dir /var/lib/olivares --engine sqlite \
  --passphrase-file <your-dr-passphrase-file> \
  --force --operator "<your name>" --reason "<why>"
sudo systemctl start olivares
```

**PostgreSQL:** Legen Sie zuerst den Audit-Schlüssel, den Sie mit Ihren Backups
aufbewahrt haben (`/etc/olivares/pki/audit-ed25519.pem` der ersten Maschine), unter
demselben Pfad auf dieser Maschine ab, statt einen neuen zu erzeugen, wie es die
Installationsanleitung für einen neuen Server tut:

```bash
sudo install -d -m 0750 -g olivares /etc/olivares/pki
sudo install -m 0640 -g olivares <kept-audit-key> /etc/olivares/pki/audit-ed25519.pem
```

Das Bundle nennt diesen Schlüssel, enthält ihn aber nicht: Mit einem anderen
Schlüssel lehnt die Wiederherstellung ab und ändert nichts. Führen Sie dann
`sudo olivares setup` mit dem Profil postgres-prod aus, wie auf der ersten
Maschine, damit diese Maschine ihre Datenbank, ihre Rollen und deren
Verbindungsdateien hat, und geben Sie diese Datei an, wenn nach dem
Audit-Signaturschlüssel gefragt wird. Dann dasselbe, mit diesen Verbindungen und
der eines Datenbank-Superusers:

```bash
sudo systemctl stop olivares
sudo olivares dr restore --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --data-dir /var/lib/olivares --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --superuser-dsn file:<dba-dsn-file> \
  --passphrase-file <your-dr-passphrase-file> \
  --force --operator "<your name>" --reason "<why>"
sudo systemctl start olivares
```

`--superuser-dsn` nennt eine nur für root lesbare Datei mit einer
PostgreSQL-Superuser-Verbindung zur Datenbank von Olivares AI selbst: die
Superuser-Verbindung, nach der setup gefragt hat, mit `/olivares` am Ende statt
`/postgres`. Die Wiederherstellung nutzt sie nur, um das Tenant-Inventar
wiederherzustellen, das setup installiert hat und das die Rollen von Olivares AI
nicht neu anlegen können; löschen Sie die Datei, sobald die Wiederherstellung
verifiziert ist. Bei einer Datenbank mit einer einzigen Rolle lassen Sie
`--owner-dsn` weg.

Setzen Sie unter PostgreSQL 15, 16, 17 und 18 vor der Wiederherstellung
`max_locks_per_transaction = 256` in der `postgresql.conf` des Servers und
starten Sie PostgreSQL neu: Das Ersetzen des Bestands des neuen Servers löscht
und erstellt jede Tabelle in einer einzigen Transaktion neu, und die
Standard-Sperrtabelle ist dafür zu klein. Ohne diese Einstellung scheitert die
Wiederherstellung als Ganzes, ändert nichts und nennt die Einstellung. Um diese Datei zu
finden, führen Sie `SHOW config_file` als PostgreSQL-Superuser auf dem Datenbankserver aus; bei
einem als Paket installierten PostgreSQL:
`sudo -u postgres psql -c 'SHOW config_file'`.

Bevor sie etwas schreibt, prüft die Wiederherstellung, was sie außerhalb des Datenverzeichnisses und auf jedem Dateisystem braucht, auf das sie schreibt: dass sie jeden registrierten Ordner anlegen und beschreiben kann; unter SELinux, dass jeder Ordner die Regel hat, die ihn kennzeichnet; dass jedes Dateisystem Platz für alles hat, was darauf landet, wobei Store, Ordner und die Dateien des Datenverzeichnisses zusammengezählt werden, wenn sie eines teilen (der Platz und die Inodes, die das Konto nutzen kann, das die Wiederherstellung ausführt: als root zählen die für root reservierten Blöcke mit); und dass weder das Datenverzeichnis noch ein Ordner unter einem Einhängepunkt liegt, den das System deklariert und an dem nichts eingehängt ist. Eine Zeile in `/etc/fstab` deklariert ihren Einhängepunkt, außer sie hat `noauto`; eine systemd-Mount-Unit deklariert ihn, wenn sie aktiviert und nicht maskiert ist. Fehlt etwas, bricht sie mit Exit-Code 5 ab, nennt, was fehlt und was auszuführen ist, und lässt das Datenverzeichnis, wie es war. Für einen Einhängepunkt, an dem nichts eingehängt ist, nennt sie jeden Ausweg in dieser Reihenfolge: den Befehl, der ihn einhängt; `--files-root <directory>`, um die Ordner an einem anderen Ort wiederherzustellen; `--force`, um auf die darunterliegende Platte zu schreiben (die Wiederherstellung gibt dann für jeden solchen Pfad eine Warnzeile aus, und die Platte verdeckt diese Dateien, sobald sie eingehängt ist); und für eine Platte, die nicht mehr existiert, die Zeile in `/etc/fstab` oder die Unit, die ihn deklariert. Füllt ein anderes Programm eine Platte, während die Wiederherstellung schreibt, stellt eine SQLite-Wiederherstellung den vorgefundenen Zustand wieder her und sagt es: Die Kopien `*.pre-restore-*` erhalten ihre Namen zurück, was sie geschrieben hat, wird entfernt, und eine Datei, die sie in einem Ordner ersetzt hat, kommt zurück.

Die Wiederherstellung läuft als root, weil das Bundle und seine Passphrase root
gehören. Der Dienst läuft unter seinem eigenen Konto, `olivares`, dem das
Datenverzeichnis gehört: Jede Datei, die die Wiederherstellung dort schreibt, wird
diesem Konto übergeben, mit dem Modus, den die Engine ihr gibt, sodass der Dienst
ohne weiteren Schritt auf den wiederhergestellten Dateien startet. Was dort vorher
root gehörte, behält seinen Eigentümer. Mit `--force` bleiben der vorherige Store und
die Schlüssel als `*.pre-restore-*` neben den wiederhergestellten; entfernen Sie sie,
sobald Sie zufrieden sind.

In registrierten Ordnern außerhalb des Datenverzeichnisses gehen die Dateien, die auf dem
ersten Server `olivares` gehörten, an `olivares` auf diesem Server, welche Nummer es hier
auch hat, ebenso die ACL-Einträge, die es nannten. Die Wiederherstellung gibt aus, wie
viele Dateien und Ordner sie geändert hat, mit einem Beispiel. Dateien anderer Konten
behalten ihre Nummern. Ist eine dieser Nummern die, die `olivares` auf diesem Server hat,
warnen die letzten Zeilen der Wiederherstellung davor und nennen bis zu fünf der Dateien:
Prüfen Sie, wem sie gehören.

Eine Wiederherstellung mit einer früheren Version tut das nicht: Die Dateien in diesen
Ordnern behalten die Eigentümer- und Gruppennummern des ersten Servers. Hat `olivares` auf
diesem Server eine andere Nummer, kann der Dienst einen solchen Ordner nicht öffnen und
antwortet, dass die Berechtigung zum Öffnen fehlt. Eine frühere Version antwortet
`workspace root is not a directory on this node`. Das passiert, wenn der erste
Server mit 1.0.0<!-- release-fixed --> oder 1.0.1<!-- release-fixed --> installiert wurde und
dieser mit einer späteren Version, oder wenn das Konto aus einem anderen Grund eine
andere Nummer bekam. Vergleichen Sie nach der Wiederherstellung die Nummern, mit dem
Pfad Ihres eigenen Ordners:

```bash
sudo stat -c '%u:%g %n' /var/lib/olivares
sudo stat -c '%u:%g %n' /srv/larkspur/platform-api
```

Zeigt die zweite Zeile die Nummern, die `olivares` auf dem ersten Server hatte, und nicht
die der ersten Zeile, übergeben Sie diese Dateien dem Konto dieses Servers, bevor Sie den
Dienst starten, einmal für jeden solchen Ordner. Hier sind die alten Nummern 999 und 989:

```bash
sudo find /srv/larkspur/platform-api -xdev -uid 999 -exec chown -h olivares {} +
sudo find /srv/larkspur/platform-api -xdev -gid 989 -exec chgrp -h olivares {} +
```

Geändert wird nur, was diese beiden Nummern trägt: Dateien einer anderen Person behalten
ihren Eigentümer, ein symbolischer Link wird selbst geändert und nicht die Datei, auf die
er zeigt, und der Inhalt eines im Ordner eingehängten Dateisystems bleibt unberührt. Olivares AI legt in
diesen Ordnern keine ACL-Einträge an; haben Sie dem Konto selbst einen gegeben, ersetzen
Sie ihn, mit den Rechten, die er hatte: `sudo setfacl -x u:999 -m u:olivares:rw <file>`.

Die Wiederherstellungssequenz ist bewusst gewählt: zuerst die Signierschlüssel
(fail-closed beim Überschreiben — `--force` ist die explizite Überschreibung),
dann der Store-Snapshot, dann **bootet sie den wiederhergestellten Store und
beweist die Ledger-Kontinuität**, mit Beendigung ungleich null, falls die Kette
nicht sicher ist. Verifizieren Sie nach jeder Wiederherstellung erneut gegen
Ihren **off-box** Checkpoint-Pin — ein wiederhergestellter älterer Snapshot kann
einen naiven Walk bestehen, aber den Off-Box-Vergleich nicht
([Fehlerbehebung § Ledger](/de/how-to/troubleshooting/#das-ledger-besteht-die-verifizierung-nicht)).

Bei Postgres wird eine Wiederherstellung in eine Datenbank, die bereits einen
Datenbestand enthält, abgelehnt, es sei denn, Sie erklären das: `--operator` und
`--reason` (werden im wiederhergestellten Ledger festgehalten) sowie `--force`.
Dann ersetzen die Objekte des Backups die der Datenbank in einer einzigen
Transaktion, sodass der alte Bestand entweder vollständig oder gar nicht ersetzt
wird. Bevor die Wiederherstellung etwas anfasst, sichert sie einen `pg_dump` der
Datenbank (über `--admin-dsn`, das hier erforderlich ist) neben den bisherigen
Signierschlüsseln, die als `*.pre-restore-*` erhalten bleiben; entfernen Sie sie,
sobald Sie damit zufrieden sind.

## In einem Container

Ein Server, der wie im [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) mit `docker run` gestartet wurde, hält seine Daten
im Volume `olivares-data` und läuft als eigener Benutzer des Images, UID 65532.
Sichern und wiederherstellen Sie ihn mit einmaligen Containern desselben Images
auf diesem Volume, damit jede Datei als dieser Benutzer geschrieben wird, und
legen Sie Passphrase und Bundles in Host-Verzeichnisse, die diesem Benutzer
gehören.

Einmal, auf dem Server:

```bash
sudo install -d -m 0700 -o 65532 -g 65532 /srv/olivares-dr /srv/olivares-backups
sudo sh -c 'umask 077; openssl rand -base64 32 > /srv/olivares-dr/passphrase'
sudo chown 65532:65532 /srv/olivares-dr/passphrase
```

Sichern und prüfen, während der Server weiterläuft:

```bash
img=$(docker inspect --format '{{.Image}}' olivares)
docker run --rm -v olivares-data:/var/lib/olivares \
  -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups \
  --entrypoint olivares "$img" dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /backups/olivares-dr.drbundle --passphrase-file /dr/passphrase
docker run --rm -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups:ro \
  --entrypoint olivares "$img" dr verify --in /backups/olivares-dr.drbundle \
  --passphrase-file /dr/passphrase
```

Kopieren Sie `/srv/olivares-backups/olivares-dr.drbundle` vom Server weg und
bewahren Sie `/srv/olivares-dr/passphrase` getrennt davon auf.

Zum Wiederherstellen auf einer zweiten Maschine starten Sie dort einen Server wie
im [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) (einen neuen, leeren Server auf seinem eigenen Volume `olivares-data`).
Kopieren Sie Bundle und Passphrase dorthin und legen Sie sie dort ab, wo der
Benutzer dieses Servers sie liest:

```bash
sudo install -d -m 0700 -o 65532 -g 65532 /srv/olivares-dr /srv/olivares-backups
sudo install -m 0600 -o 65532 -g 65532 olivares-dr.drbundle /srv/olivares-backups/
sudo install -m 0600 -o 65532 -g 65532 passphrase /srv/olivares-dr/
```

Stoppen Sie dann den Server, stellen Sie in sein Volume wieder her und starten
Sie ihn erneut. Die Wiederherstellung ersetzt den neuen, leeren Server; das
erfordert `--force` und die Erklärung (`--operator`, `--reason`):

```bash
img=$(docker inspect --format '{{.Image}}' olivares)
docker stop olivares
docker run --rm -v olivares-data:/var/lib/olivares \
  -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups:ro \
  --entrypoint olivares "$img" dr restore --in /backups/olivares-dr.drbundle \
  --data-dir /var/lib/olivares --engine sqlite --passphrase-file /dr/passphrase \
  --force --operator "<your name>" --reason "<why>"
docker start olivares
```

Der Compose-Stack hat sein eigenes
[Backup-Profil](/de/tutorials/getting-started/docker-compose/#3-verschlüsselte-dr-backups-das-backup-profil).

## Die zwei Schlüssel, die alles entscheiden

| Schlüssel | Regel |
|---|---|
| **Der DR-KEK** (Passphrase oder roher Schlüssel) | ohne ihn ist jedes Bundle Rauschen. Speichern Sie ihn in einem anderen System als die Bundles; beide gleichzeitig zu verlieren ist der Fehlerfall |
| **`/etc/olivares/pki/audit-ed25519.pem`** (postgres-prod) | der Server signiert sein Ledger mit diesem Betreiberschlüssel, und ein Bundle nennt ihn, ohne ihn zu enthalten. Bewahren Sie eine Kopie bei Ihren Bundles auf, an einem anderen Ort als den DR-KEK: Eine Wiederherstellung auf einer anderen Maschine braucht denselben Schlüssel |
| **`audit-signing.key`** (im Data-Dir) | sichern Sie ihn beim Provisioning off-box — die Engine **warnt** nur beim ersten Boot, es gibt keinen erzwungenen Escrow, und ein verlorener Schlüssel macht das Ledger dauerhaft nicht verifizierbar. Pinnen Sie auch den Public Key off-box (`GET /v1/audit/pubkey`) |

## Die Versiegelungsschlüssel

Vier weitere Schlüssel im Datenverzeichnis versiegeln, was der Server speichert:
`secret-store.key` (die gespeicherten Secrets), `totp-seed.key` (Registrierungen der
Authenticator-Apps), `sso-secret.key` (Secrets für Single Sign-on) und `eventing-secret.key`
(Secrets der Ereignis-Abonnements). Die Engine erzeugt sie beim ersten Start, und jedes Bundle
enthält sie versiegelt; eine Wiederherstellung bringt sie also zusammen mit dem zurück, was sie
versiegelt haben. Ein Schlüssel, den die Umgebung liefert (`OLIVARES_SECRET_STORE_KEY` und die
entsprechenden Variablen), gehört zum Deployment: Bewahren Sie ihn auf wie den DR-KEK.

Erstellen Sie das erste Backup, sobald das Setup abgeschlossen ist. Geht die Datei verloren, ist ein
mit dem Schlüssel erstelltes Backup der einzige Weg, das darunter Versiegelte zurückzubekommen: Bis
1.0.5<!-- release-fixed --> konnte ein Stromausfall in den ersten Sekunden nach dem ersten Start
diese Dateien leer zurücklassen. In den Releases danach schreibt die Engine jeden Schlüssel auf die
Platte, bevor sie ihn verwendet, und ein Start, der eine Schlüsseldatei leer vorfindet, sagt, was
darunter versiegelt war und wie Sie es wiederherstellen
([nach einem Stromausfall](/de/how-to/troubleshooting/#nach-einem-stromausfall-ist-eine-versiegelungsschlüssel-datei-leer)).

Für die KMS-basierte Verwahrung der Signierschlüssel selbst (BYOK-Envelopes,
Rotationszeremonien, `olivares keys`) siehe die
[CLI-Referenz](/de/reference/cli/); für die Durchläufe der Fehlerfälle die
[Seite zur Fehlerbehebung](/de/how-to/troubleshooting/).
