---
title: "Fehlerbehebung (Symptom → Diagnose → Behebung)"
description: >-
  Der Leitfaden des Betreibers zu Fehlermodi, destilliert aus den
  produkteigenen Runbooks: Probleme beim Start und ersten Lauf,
  Readiness-Fehler, Ingest-Backpressure, fehlgeschlagene
  Ledger-Verifizierungen und die Warnungen, die die Engine bewusst ausgibt.
---

Jeder Eintrag folgt demselben Aufbau: das Symptom, das Sie sehen, wie Sie bestätigen,
worum es sich handelt, und die Behebung. Die zitierten Log-Zeilen sind die tatsächlichen
Strings der Engine, sodass Sie danach greppen können. Wo ein tiefergehendes Runbook
existiert, verlinkt der Eintrag die relevante Seite, statt sie erneut herzuleiten.

## Erster Start und Setup

### Ich habe den Setup-Token verpasst

Ein Neustart gibt ihn **nicht** erneut aus (nur der Hash des Tokens wird gespeichert, in
`setup.token` im Datenverzeichnis). Solange noch keine Benutzer existieren, erzeugen Sie auf dem Host einen Ersatz:
`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` (im Container `docker exec olivares olivares first-boot --new-token`).
Der vorherige Token gilt sofort nicht mehr. Das funktioniert *nur* bei einer Installation ohne
Benutzer, ist also kein Übernahmeweg. Die Engine gibt einen Token nur dort aus, wo ihre Ausgabe
kein Log ist, das andere Konten lesen: im Terminal oder im Container-Log bei Docker/Kubernetes.
Unter systemd ist ihre Ausgabe das Journal, das die Gruppen `adm` und `wheel` lesen; dort gibt
sie keinen aus, und ihr Startfenster nennt den Befehl oben.
Wie Sie den Token stattdessen selbst wählen, steht unter
[Das Setup-Token wählen](/de/how-to/docker-deployment/#das-setup-token-wählen).

### Setup antwortet mit `setup_token_unreadable` (HTTP 503)

Die Engine hat eine Setup-Token-Datei, kann daraus aber kein Token lesen: Ein anderes
Konto besitzt die Datei, ihr Modus ist weiter als `0600` oder ihr Inhalt ist beschädigt.
Ein falsches Token antwortet weiterhin mit `403 forbidden`; diese Antwort bedeutet, dass
kein Token funktionieren kann, bis die Datei repariert ist. Das Engine-Log nennt die Datei
und den Grund in der Zeile `api: refused by design` mit `code=setup_token_unreadable`.
Ersetzen Sie das Token als root oder als Konto der Engine und schließen Sie das Setup dann
mit dem Token ab, das ausgegeben wird (ein Neustart ist nicht nötig):

```sh
sudo olivares first-boot --data-dir /var/lib/olivares --new-token
```

### `=== FIRST-BOOT SETUP ===` ist nie erschienen

In diesem Datenverzeichnis existieren bereits Benutzer — Sie befinden sich nicht im ersten
Start. Melden Sie sich entweder mit dem vorhandenen Administrator an oder verwenden Sie für
einen wirklich frischen Start ein frisches `--data-dir`.

### Die Anmeldung meldet, dass der Server dem Reverse-Proxy nicht vertraut

Der Proxy verbindet sich von einer Adresse, die der Server nicht kennt; der Server kann daher nicht
bestätigen, dass die Anfrage von seiner eigenen Konsole kommt. Das Log des Servers nennt die Adresse
in der Zeile, die mit `refused a request of this server's console` beginnt. Gehört die Adresse zu
Ihrem Proxy, fügen Sie sie zu `OLIVARES_LOGIN_TRUSTED_PROXIES` hinzu (zum Beispiel `127.0.0.1/32`)
und starten Sie den Server neu.

Meldet die Seite, dass der Proxy die im Browser geöffnete Adresse nicht weitergegeben hat, stellen
Sie den Proxy so ein, dass er sie in `X-Forwarded-Proto` und `X-Forwarded-Host` sendet, wie unter
[Hinter einem Reverse Proxy](/de/how-to/change-port-and-certificate/#hinter-einem-reverse-proxy).

### Im Container startet ein Terminal oder eine Tool-Sitzung nicht

Der Container wurde ohne eine Option gestartet, die eine Sitzung braucht. Die Ablehnung nennt sie,
und [Wenn Terminals und Tool-Sitzungen nicht starten](/de/how-to/docker-deployment/#wenn-terminals-und-tool-sitzungen-nicht-starten)
sagt, was zu ändern ist.

### Die Engine warnt beim ersten Start vor Schlüsseln

```text
generated a new audit signing key; back it up path=/var/lib/olivares/audit-signing.key
generated a local TLS certificate; clients must trust it, or pin it with --pin-sha256=<pin_sha256> (that value, verbatim) cert=/var/lib/olivares/tls.crt cert_fingerprint_sha256=d38567e8…378c4e7f pin_sha256=JsdrhrY77Me8miAmobJsqamE3NDWIOSBrDTwbHkyCD0
```

Beides ist beabsichtigt, und das erste ist das, was Sie später beißt: es gibt **kein
erzwungenes Escrow** — kopieren Sie `audit-signing.key` jetzt vom System weg und pinnen
Sie den öffentlichen Schlüssel (`GET /v1/audit/pubkey`) außerhalb des Systems, sonst lässt
eine künftige Host-Kompromittierung Sie unfähig zurück, Ihr eigenes Ledger zu beweisen
([Backup & Restore](/de/how-to/backup-and-restore/#die-zwei-schlüssel-die-alles-entscheiden)).

Die TLS-Zeile gibt **zwei** Digests aus, und sie sind nicht austauschbar:
`cert_fingerprint_sha256` ist der Zertifikats-Digest, der, den ein Browser
anzeigt; `pin_sha256` ist der SPKI-Digest des Leaf-Zertifikats, und nur diesen
vergleicht `--pin-sha256`. Kopieren Sie diesen Wert wortwörtlich:

```bash
olivares status --server https://127.0.0.1:8443 \
  --pin-sha256 JsdrhrY77Me8miAmobJsqamE3NDWIOSBrDTwbHkyCD0
```

Stattdessen den Zertifikats-Fingerprint zu pinnen scheitert nicht als ungültiger
Flag-Wert — er ist ein wohlgeformter 32-Byte-Digest, also wird die Verbindung
versucht und mit `TLS SPKI pin mismatch` abgelehnt, was den Wert nennt, den Sie
hätten verwenden sollen. Bei `curl --pinnedpubkey sha256//…` ergänzen Sie das
abschließende `=`-Padding: die Engine gibt absichtlich base64 ohne Padding aus,
damit der Wert im Log unquotiert erscheint und ein Copy-Paste übersteht — curl
verlangt jedoch die gepaddete Form.

## Diagnose der Host-Installation

Die generierte CLI-Referenz beschreibt `olivares doctor` so: diagnose this host
installation without printing secrets
([CLI](/reference/cli/#command-olivares-doctor)). Flags umfassen `--data-dir`, `--mode` (`auto` \| `user` \| `system`), `--init` (`auto` \| `systemd` \| `openrc` \| `launchd`), `--config`, `--unit`, `--binary`, `--server`, `--timeout`, `--ca-cert`, `--audit-tenant`, `--check-updates`.
Behandeln Sie diese Tabelle nicht als extra Hilfetext; sie ist dieser
generierte Befehl. Führen Sie bei einer Paketinstallation `sudo olivares doctor`
aus, damit die Systeminstallation statt Ihres persönlichen Benutzerverzeichnisses
geprüft wird.

### `agentops-layout` check

`olivares doctor` berichtet eine Prüfung namens `agentops-layout`
(`cmd/olivares/cmd_doctor.go` `doctorAgentOpsCheck`).
Es ist kein Unterbefehl. Sie misst das native AgentOps-Layout, das das
Ownership-Manifest aufzeichnet: das verwaltete Drop-in muss mit seinem Mode
existieren und das aufgezeichnete claude `HOME`, Token-Verzeichnis und Workspace
nennen; die Runtime-Env muss mit einem Config-Mode existieren (Werte werden nie
gelesen); der Workspace muss ein Verzeichnis sein (`docs/RELEASE-INSTALLER.md`).

Statuswerte, die die Prüfung zurückgibt:

| Status | When |
|---|---|
| `not_applicable` | no readable manifest; malformed manifest; or the manifest records no AgentOps files (`dropin`, `runtime-env`, `workspace_dir` all empty) |
| `fail` | drop-in does not reference a recorded token (`$dataDir/claude-home`, `$dataDir/run`, or `workspace_dir`); workspace path is absent or is not a directory |
| `unknown` | drop-in or workspace is not readable |
| `pass` | drop-in, runtime-env (values not read) and workspace directory agree with the record |

Required ist false, bis das Manifest mindestens eine AgentOps-Datei aufzeichnet;
dann ist die Prüfung required. Remediation-Strings, die die Engine druckt,
umfassen
`rerun install-agentops.sh; the managed drop-in and the recorded layout disagree`
und `recreate the recorded workspace or rerun install-agentops.sh with OLIVARES_WORKSPACE_DIR`.

Text und `-o json` enthalten Schlüsselnamen und Pfade, aber niemals
Konfigurationswerte (`docs/RELEASE-INSTALLER.md`).

### Prüfung `secret-store-key`

`olivares doctor` meldet eine Prüfung namens `secret-store-key`. Sie vergleicht den Store-Schlüssel, den
die Engine dieses Hosts verwenden würde (`OLIVARES_SECRET_STORE_KEY`, sonst `secret-store.key` im
Datenverzeichnis), mit dem Prüfwert, den der Store für den Schlüssel aufzeichnet, unter dem er versiegelt
ist. Sie liest den Store, ohne die Engine zu starten, und ändert nichts. Der Prüfwert ist ein
schlüsselabhängiger MAC einer festen Bezeichnung unter dem Schlüssel, niemals der Schlüssel selbst.

| Status | Wann |
|---|---|
| `not_applicable` | noch kein Store-Schlüssel, also ist nichts versiegelt |
| `pass` | der Schlüssel ist der des Stores; bei einem Store, der vor dem Prüfwert angelegt wurde, öffnet der Schlüssel die gespeicherten Secrets, und die Engine zeichnet den Prüfwert beim nächsten Start auf |
| `fail` | `secret store key does not match the key in effect for this store`, oder `secret-store-next.key` ist von einem unterbrochenen `olivares keys rotate-store` übrig |
| `unknown` | der Schlüssel oder der Store kann von dem Konto, das doctor ausgeführt hat, nicht gelesen werden |

Ein Schlüssel, der nicht der des Stores ist, ist der Grund, warum die Engine nicht startet: `olivares serve`
bricht mit demselben Satz und demselben nächsten Schritt ab. Geben Sie dem Node den Schlüssel, den die
anderen Nodes des Stores verwenden: setzen Sie `OLIVARES_SECRET_STORE_KEY` auf deren Wert (nach
`olivares keys rotate-store` der Schlüssel in dessen `--next-key-file`), oder legen Sie die
`secret-store.key` zurück, unter der der Store versiegelt wurde (ein Backup, das mit ihr erstellt wurde,
enthält sie). Die Prüfung ist verpflichtend, sobald es einen Schlüssel zum Vergleichen gibt.

Für einen Store, den `olivares serve` nur über `--dsn` erhält, übergeben Sie doctor
dieselben `--engine` und `--dsn` (auch als `file:`- oder `env:`-Verweis); ohne sie kann
doctor diesen Store nicht benennen und meldet `unknown`.
Bei einer Paketinstallation nimmt doctor den Schlüssel und den Store, die Sie nicht
angeben, aus der Konfiguration des Dienstes, `/etc/olivares/olivares.env`.

Ist der Schlüssel des Stores endgültig verloren (kein Node hat ihn, kein Backup enthält
ihn), führen Sie bei gestoppter Engine
`olivares keys reset-store --confirm-lost-key --actor <wer> --reason <warum>` aus. In
einer Transaktion entfernt der Befehl jedes gespeicherte Secret, das der aktive Schlüssel
nicht öffnet, und den Eintrag des Stores zu seinem verlorenen Schlüssel, und schreibt einen
Eintrag ins Audit-Ledger (`secret.store_key.reset`) mit Akteur, Grund und dem Entfernten,
nach Name und Art, nie einem Wert. Starten Sie die Engine, die den aktiven Schlüssel
festhält, und geben Sie die entfernten Secrets unter denselben Namen erneut ein. Das lässt
sich nicht rückgängig machen.

## Quellen und die access map

### Die Karte ist leer

Prüfen Sie zuerst, ob überhaupt etwas verdrahtet ist. Die Engine sagt es beim Start
ausdrücklich:

```text
ingest: no observation sources configured (OLIVARES_SOURCES_CONFIG.sources is empty); no connector will ingest — the estate runs on no live traffic
```

### Die Engine startet mit einer Quellenkonfiguration nicht

Wenn `OLIVARES_SOURCES_CONFIG` eine fehlende, unlesbare oder ungültige JSON-Datei bezeichnet, beendet sich `olivares serve` mit Exit-Code `1`. Suchen Sie nach dem Startfehler `load sources operator config: OLIVARES_SOURCES_CONFIG` mit `refusing to start instead of silently omitting operator configuration`. Prüfen Sie den Pfad aus Sicht des Dienstes oder Containers, stellen Sie sicher, dass dessen Benutzer die Datei lesen kann, validieren Sie das JSON und starten Sie neu. Dieser Dateifehler verhindert den Start; die Engine läuft dadurch nicht mit einer leeren Karte weiter.

Nach erfolgreichem Start erscheint `ingest: wired source … kind=…` pro Quelle. Eine Quelle, die sich nicht konstruieren lässt, loggt `ingest: failed to register in-process source; not wired` mit dem Grund.

### pgAudit ist verdrahtet, aber es kommen keine Kanten an

Drei Ursachen decken nahezu jeden Fall ab, alle by design
([der pgAudit-Leitfaden](/de/how-to/connectors/pgaudit/)):

1. **Der Server loggt nicht in UTC.** Datensätze mit einer Nicht-UTC-Zonenabkürzung
   werden **übersprungen**, statt falsch zeitgestempelt zu werden — setzen Sie
   `log_timezone = 'UTC'`.
2. **csvlog ist Batch, kein Tail.** `follow` gilt nur für `jsonlog`; eine csvlog-Quelle
   ingestiert bei jedem Durchlauf, nicht kontinuierlich.
3. **Die auditierten Klassen sind aus** — prüfen Sie, dass `pgaudit.log` `read, write`
   enthält.

### Alles erscheint als drift

Bei einer frischen Installation erwartet: ohne deklarierte Grants ist jeder beobachtete
Zugriff ehrlicherweise „unerwartet“. Das ist der Ausgangszustand, kein Bug —
priorisieren Sie ihn (Olivares AI Engineer), indem Sie die Grants deklarieren,
die Sie beabsichtigen.

## Verfügbarkeit

### `/readyz` gibt 503 zurück

Lesen Sie den Body. Ein 503 ist nicht ready und kein Erfolg. Dass `/livez`
weiter 200 liefert, bedeutet nur, dass der Prozess läuft; dass `/pod-readyz`
weiter 200 liefert, bedeutet nur Pod-Gesundheit (Store erreichbar) ohne
Leadership-Prüfung und ohne First-Boot-Fähigkeitssonde. Keines von beiden
entblockt das Standard-Helm-Chart oder das Flat-Manifest, die `/readyz` als
Container-`readinessProbe` verdrahten.

- `{"status":"unavailable","store":"down"}` — der Store ist nicht erreichbar. Bei
  SQLite: Festplatte voll, PVC-Probleme, Dateiberechtigungen. Bei Postgres:
  Erreichbarkeit und Anmeldedaten. **Liveness besteht bewusst weiter** (der Prozess
  lebt), sodass bei einem Store-Ausfall nichts in eine Restart-Schleife gerät; starten
  Sie Pod/Service nach Behebung des Stores manuell neu, falls er festgefahren bleibt.
- `{"status":"standby","store":"up","leader":false}` — ein HA-Standby, der ehrlich antwortet. Kein
  Fehler: der Service routet zum Leader; Standbys drainen by design. Wenn **alle**
  Replikas Standby melden, ist die Leader-Wahl festgefahren — prüfen Sie die
  Konnektivität der Postgres-Advisory-Locks.
- `{"status":"setup_blocked","store":"up","leader":true,"setup_required":true,"code":"cross_tenant_admin_pool_not_configured"}`
  — der PostgreSQL-Erststart kann Organisationen nicht autoritativ enumerieren.
  Provisionieren Sie die administrative Rolle `NOSUPERUSER BYPASSRLS` und
  `--admin-dsn` ([Postgres auf Kubernetes](/de/tutorials/getting-started/kubernetes/#2-postgres-mandantenfähig)).
  Der Body trägt ein festes Remedy. Bis diese Voraussetzung korrigiert ist,
  hält die Standard-Readiness-Sonde den Pod Not Ready. Binden Sie die Sonde
  nicht um, um das zu verbergen.
- `{"status":"setup_unavailable","store":"up","leader":true,"code":"setup_state_unavailable"}`
  — dieser Knoten konnte nicht beobachten, ob die Installation eingerichtet
  ist. `setup_required` wird **weggelassen**, weil sein Wert unbekannt ist.
  Das ist keine bekannte leere Installation.
- `{"status":"setup_unavailable","store":"up","leader":true,"setup_required":true,"code":"setup_probe_unavailable"}`
  — die Installation ist bekanntermaßen nicht eingerichtet, aber die
  First-Boot-Fähigkeitssonde ist aus einem anderen Grund als der
  Administrative-Pool-Verweigerung fehlgeschlagen. Ein Timeout ist kein
  Beleg für einen leeren Bestand.

Ein 200 `{"status":"ok",…,"setup_required":true}` ist eine andere Beobachtung:
das First-Boot-Setup kann versucht werden. `POST /v1/setup` wiederholt
weiterhin seine Autoritätsprüfungen. Dieses 200 verbraucht kein
Verfügbarkeitsbudget; diese 503 schon.

### Der Pod ist gestorben und nichts hat übernommen

In der **Standard-Topologie mit einer einzigen Replika** gibt es kein automatisches
Failover — die Wiederherstellung besteht aus dem Reschedule des StatefulSet plus dem
erneuten Anhängen des RWO-Volumes (achten Sie auf Multi-Attach-Fehler; das Volume pinnt
die Wiederherstellung an seine AZ). Automatisches Failover ist eine Eigenschaft der
[HA-Topologie](/de/tutorials/getting-started/kubernetes/#3-active-passive-ha)
(Postgres + Replikas + gemeinsamer Signierschlüssel). Betreiben Sie die Produktion
niemals mit deaktivierter Persistenz: ein `emptyDir` verliert den Signierschlüssel bei
jedem Reschedule.

## Performance

### Ingest-Latenz p99 steigt (Backpressure)

Der Bus **blockiert, statt zu verwerfen** — ein steigender
`olivares_ingest_duration_seconds`-p99 ist das vorgesehene Signal, dass ein Subscriber
gesättigt ist, kein Datenverlust. Benennen Sie den Verursacher direkt:

```promql
olivares_eventbus_queue_depth / olivares_eventbus_queue_capacity > 0.9
```

Die Per-Subscriber-Labels zeigen auf das langsame module;
`olivares_eventbus_publish_blocked_total` zählt die Backpressure-Ereignisse. Die übliche
Grundursache ist der **Schreibdurchsatz des Stores** (die SQLite-Single-Writer-Grenze) —
das ist eine Kapazitätsbehebung (Wechsel zu Postgres oder Reduzierung der
Schreibverstärkung), kein Tuning-Regler. Langsame Output-connectors (ein Webhook, ein
SIEM) dürfen niemals synchrone Subscriber sein.

Mit aktiviertem verteiltem Bus (`OLIVARES_BUS_CONFIG`) denken Sie daran, dass die
knotenübergreifende Bridge **at-most-once** ist: eine gesättigte Bridge füllt
`olivares_eventbus_bridge_pending_messages` und **verwirft dann Remote-Ereignisse**,
gezählt in `olivares_eventbus_bridge_dropped_total` — alarmieren Sie bei jedem Anstieg und
schlagen Sie Alarm, wenn `olivares_eventbus_bridge_connected == 0`.

### Anmeldungen schlagen mit „locked out“ fehl

Ein steigender `olivares_auth_login_attempts_total{outcome="locked_out"}` bedeutet, dass
die Drosselung einen Versuch abgelehnt hat: ein Konto, das durch seine eigenen
wiederholten Fehlschläge gesperrt ist, oder eines, das eine Client-Adresse mit einer Serie
von Fehlschlägen bereits durchprobiert hat. Ein Konto mit sauberer Historie wird nie durch
die Fehlschläge anderer von derselben Adresse gesperrt — es wartet stattdessen eine Sekunde.
Beides löst sich von selbst auf; untersuchen Sie die Ursache der Fehlschläge, statt die
Limits anzuheben.

## Nachweis

### Das Ledger besteht die Verifizierung nicht

Wissen Sie zunächst, was Sie ausgeführt haben: `audit verify` **beendet sich mit 1, wenn es das
Ledger als beschädigt (`corrupt`) findet**, mit oder ohne `--strict`. Nur `--strict` schlägt auch bei den
beiden milderen Antworten fehl: mit 8, solange noch kein signierter Checkpoint existiert (`unattested`), und
mit 1 bei einem wiederhergestellten Vorfall (`recovered`); der Standardmodus meldet beides im
JSON-Bericht und beendet sich mit 0 — Automatisierung sollte `--strict` verwenden:

```bash
sudo -u olivares olivares audit verify --tenant $TENANT --data-dir /var/lib/olivares --strict \
  --pubkey <BASE64-PINNED-OFF-BOX>
```

Pinnen Sie den **off-box** öffentlichen Schlüssel: ohne Pins vertraut der Verifizierer
den vom (möglicherweise kompromittierten) Host gelesenen Schlüsseln — in Ordnung als
beratende Prüfung, nicht als Manipulationsnachweis. Klassifizieren Sie dann anhand des
Feldes `reason`:

| Grund | Klasse | Reaktion |
|---|---|---|
| `hash-mismatch`, `prev-mismatch`, `head-mismatch`, `tail-truncated` | Manipulation oder Trunkierung | als SEV1 behandeln: das System sichern, gegen den off-box Checkpoint abgleichen |
| `checkpoint-sig-invalid`, `checkpoint-link-mismatch`, `event-sig-invalid` | Manipulation oder falscher Schlüssel | SEV1, es sei denn, Sie können eine Verwechslung der Schlüsselverwahrung beweisen |
| `seq-gap` | Löschung **oder** eine Restore-Inkonsistenz | gegen den off-box Checkpoint vergleichen, bevor Sie Manipulation rufen |
| `event-sig-missing` | möglicherweise Alt-Datensätze von vor Aktivierung der Signierung | mit `--from` an der Aktivierungsgrenze eingrenzen; ein Fehlen vor der Grenze ist erwartet |

Ein Schnitt am Ende des Ledgers meldet `tail-truncated`, bis der nächste Eintrag
geschrieben wird; danach meldet er `seq-gap` beim ersten fehlenden Eintrag, und ein
Neustart beseitigt das nicht.

Ein wiederhergestelltes Backup, das einen naiven Walk besteht, aber Ihrem gepinnten
off-box Checkpoint widerspricht, ist der Restore-Anomalie-Fall — genau dieser Vergleich
ist der Grund, warum der Pin existiert.

### `olivares_audit_checkpoint_age_seconds` wächst stetig

Es werden keine Checkpoints mehr geschrieben (Standardtakt 1h;
`OlivaresAuditCheckpointStale` feuert bei 2h). Prüfen Sie das Engine-Log auf
Checkpoint-Fehler und die Schreibbarkeit des Stores — während es wächst, altert Ihr
Anker für den Manipulationsnachweis.

## Benachrichtigungen und Sinks

### Ein Ziel empfängt nie etwas

Ein Ziel mit unbekannter Art wird **übersprungen und geloggt**
(`notify: destination has unknown connector kind; skipped` — prüfen Sie die Schreibweise
von `kind`). Ein Ziel einer Business-Art (`siem`, `pagerduty`, `servicenow`, `teamsbot` und die übrigen Business-Connectors) in einem Binary unterhalb von Business wird mit `notify: destination connector kind is a Business capability; skipped` übersprungen. Für Eventing-Sinks sendet `POST …/subscriptions/{id}/test` eine Zustellung,
die Sie beobachten können, und Endpunkte müssen HTTPS sein
(Push an SIEM (Olivares AI Business)).

---

Wenn ein Symptom hier nicht steht und die eigene Meldung der Engine es nicht erklärt, ist
das ein Dokumentationsfehler — bitte melden Sie ihn zusammen mit der Log-Zeile.
