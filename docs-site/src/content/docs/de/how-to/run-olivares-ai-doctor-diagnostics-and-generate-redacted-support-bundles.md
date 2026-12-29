---
title: "Olivares-AI-Doctor-Diagnosen ausführen und redigierte Support-Bundles erstellen"
description: >-
  Enterprise-Leitfaden zum Ausführen von olivares doctor auf Service-, lokalen
  und Client-Hosts, zum Prüfen von Health- und Readiness-Probes sowie zum
  Erzeugen fail-closed redigierter Support-Bundles per CLI oder Console-API.
---

## Zusammenfassung

Verwenden Sie `olivares doctor`, um Installationszustand, Dienst-Isolation, TLS-Probes, Store-Übereinstimmung und optionale Audit-Ketten-Integrität zu prüfen, ohne jemals Geheimwerte auszugeben. Für Vorfall-Eskalationen erstellt `olivares support bundle` (oder der Konsolen-Endpunkt `POST /v1/console/support-bundle`) ein atomares `0600`-`.tar.gz`-Archiv aus einer geschlossenen Diagnose-Allowlist mit fail-closed Konfigurationsredaktion, ganztextlicher Log-Bereinigung, Integritäts-`manifest.json` und einem abschließenden Schutzfilter, der die Ausgabe verweigert, sobald noch unredigierte katalogförmige Geheimnisse oder PII erkannt werden.

## Architektur und Voraussetzungen

Olivares AI trennt Live-Host-Diagnosen von weitergebbaren Diagnosearchiven:

| Ablauf | Befehl oder Endpunkt | Umgang mit Geheimnissen | Ausgabe |
|---|---|---|---|
| Host-Diagnose | `olivares doctor` (mit `-o json` für Automatisierung) | Liest niemals Env-Dateiewerte oder Hook-PEP-URLs in die Ausgabe | Strukturierter Prüfbericht (`olivares.ai/doctor/v1`) mit Exit-Code `0`, `1` oder `2` |
| Live-Probes | `GET /healthz`, `GET /livez`, `GET /readyz`, `GET /status`, `olivares status` | Nur unauthentifizierte Liveness-, Readiness- und öffentliche Statusdaten | HTTP `200` / `503` und JSON-Statusantwort |
| CLI-Support-Bundle | `olivares support bundle` | Geschlossene Allowlist, fail-closed `config/effective.txt`, kanonischer Redaktor, Nil-Sealer-Secret-Inventar, fail-closed Endprüfung (kein `--no-redact`) | `0600`-`.tar.gz` (`olivares.support.bundle.v1`) mit SHA-256-Digests in `manifest.json` |
| Console-API-Bundle | `POST /v1/console/support-bundle` | Ausschließlich In-Process-Daten (kein `journalctl`, kein Loopback-HTTP); erfordert Step-up-Authentifizierung und schreibt ein Audit-Ereignis | Gestreamtes `0600`-`.tar.gz` mit Header `X-Olivares-Manifest-SHA256` |

**Voraussetzungen:**

- Installierte `olivares`-CLI auf dem Zielhost (verwenden Sie `sudo` bei paketierten Systeminstallationen, damit `doctor` und `support bundle` `/var/lib/olivares` und `/etc/olivares/olivares.env` lesen können).
- Für Live-TLS-Statusprüfungen gegen ein selbstsigniertes First-Boot-Zertifikat entweder die CA-Datei (`/var/lib/olivares/tls.crt`) oder der Leaf-SPKI-Pin (`pin_sha256` aus dem Erststart-Log).
- `tar` und `jq` zur Prüfung des erzeugten Archivs vor dem Versand.

## Schritt 1: `olivares doctor` passend zur Installationsform ausführen

`olivares doctor` klassifiziert den Host automatisch anhand des Dateisystems (`install_shape` im Bericht):

- `service`: paketierte oder dienstverwaltete Installation mit Ownership-Manifest und/oder systemd-, OpenRC- oder launchd-Unit.
- `local`: `quickstart`- oder `serve`-Datenverzeichnis ohne Service-Unit (dienstbezogene Prüfungen melden `not_applicable`).
- `client`: reiner CLI-Arbeitsplatz ohne lokales Datenverzeichnis und mit gespeichertem `olivares login`-Kontext (prüft `build-and-anchors`, entferntes `/livez`, `/v1/auth/whoami` und Versionsgleichheit über `/v1/server-info`).

Vollständige Prüfung auf einem paketierten Linux-Host:

```bash
sudo olivares doctor --mode system --data-dir /var/lib/olivares
```

Maschinenlesbares JSON (`olivares.ai/doctor/v1`) für Automatisierung oder Tickets:

```bash
sudo olivares doctor --mode system --data-dir /var/lib/olivares -o json
```

Strikte lokale Audit-Ketten-Prüfung für einen Tenant sowie Prüfung des signierten Update-Kanals einbeziehen:

```bash
sudo olivares doctor \
  --mode system \
  --data-dir /var/lib/olivares \
  --audit-tenant t_abc123 \
  --check-updates
```

Wenn `olivares serve` PostgreSQL über `--dsn` statt eines im Datenverzeichnis hinterlegten Stores nutzt, übergeben Sie dieselben Flags `--engine` und `--dsn` (auch `file:`- oder `env:`-Referenzen), damit `secret-store-key` den Store prüfen kann:

```bash
sudo olivares doctor \
  --mode system \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn env:OLIVARES_DSN
```

### Exit-Codes von `olivares doctor` interpretieren

| Exit-Code | Bedeutung | Nächster Schritt |
|---|---|---|
| `0` | Gesund - alle erforderlichen Prüfungen bestanden | Keine Host-Korrektur erforderlich |
| `1` | Gemessener Defekt - mindestens eine erforderliche Prüfung fehlgeschlagen | Der ausgegebenen `remediation`-Anweisung je fehlgeschlagener Prüfung folgen |
| `2` | Unbestimmt - eine erforderliche Prüfung konnte nicht gemessen werden (z. B. unlesbares `/var/lib/olivares` ohne Root-Rechte) | Mit `sudo olivares doctor` wiederholen oder fehlende `--engine`/`--dsn`-Flags angeben |

### Prüfen, ob dieser Server Releases von selbst übernimmt

Die Prüfung `automatic-updates` und das Feld `automatic_updates` der JSON-Ausgabe sagen, ob dieser Server
Releases von Olivares AI von selbst installiert:

| `answer` | Bedeutung |
|---|---|
| `yes` | Jede Bedingung wurde gelesen und ist erfüllt. `tool` nennt, was die Releases installiert, und `next_run` den nächsten Lauf. Der Dienst startet neu, wenn dabei eines installiert wird |
| `no` | `reason` nennt, was die Releases ausschließt, und `command` ändert es auf diesem System |
| `unknown` | `reason` nennt, was nicht gelesen werden konnte |

`doctor` liest dafür lokale Dateien und Timer. Es fragt nichts über das Netzwerk ab und ändert nichts. Ein Nein ist
eine gültige Entscheidung, daher ändert keine Antwort den Exit-Code. `GET /v1/console/health-summary` enthält dasselbe
Feld. Wo SELinux die Engine einschränkt, darf sie rpm nicht fragen und antwortet dort `unknown`: Führen Sie auf diesem
Server `sudo olivares doctor` aus. Zum Einschalten siehe [Automatische Updates](/de/how-to/install-from-packages/#automatische-updates).

## Schritt 2: Live-Health-, Readiness- und Status-Probes prüfen

Prüfen Sie vor der Bundle-Erstellung, ob die Engine läuft, schreibbereit ist und Status liefert:

```bash
# Liveness-Probe (Prozess läuft)
sudo curl --cacert /var/lib/olivares/tls.crt -sS -w '\nHTTP %{http_code}\n' \
  https://127.0.0.1:8443/livez

# Readiness-Probe (200 wenn Store erreichbar, Knoten aktiver Writer und Setup-Zustand gültig; sonst 503)
sudo curl --cacert /var/lib/olivares/tls.crt -sS -w '\nHTTP %{http_code}\n' \
  https://127.0.0.1:8443/readyz

# CLI-Statusprüfung mit dem CA-Zertifikat der Engine (oder --pin-sha256 <pin_sha256>)
olivares status \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt
```

Liefert `/livez` HTTP `200`, `/readyz` jedoch `503`, läuft der Prozess zwar, aber der Store ist nicht erreichbar, der Knoten ist ein Standby-Replikat oder der First-Boot-Zustand ist blockiert bzw. unlesbar (`setup_token_unreadable`).

## Schritt 3: Ein redigiertes Support-Bundle erzeugen

`olivares support bundle` sammelt ausschließlich Einträge aus einer geschlossenen Allowlist: `config/effective.txt`, `status/status.json`, `logs/engine.log`, `manifests/schema.json`, `manifests/dr-*.json`, `verify/report-*.json`, `secrets/inventory.txt` und `manifest.json`. Private Schlüssel (`*-signing.key`, `secret-store.key`, TLS-Privatschlüssel) und beliebige Datenverzeichnis-Blobs können das Archiv niemals betreten.

### Online-Bundle mit systemd-journald-Logs

```bash
sudo olivares support bundle \
  --out /var/tmp/olivares-support.tar.gz \
  --data-dir /var/lib/olivares \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt \
  --config /etc/olivares/olivares.env \
  --journal \
  --since "24 hours ago"
```

Mit `--journal` ruft der Befehl `journalctl -u olivares -u run-*.scope --since "<since>" --no-pager -o short-iso` (begrenzt auf 32 MiB) auf und führt den ganztextlichen kanonischen Redaktor aus, sodass auch mehrzeilige PEM-Blöcke entfernt werden.

### Offline-Bundle bei gestoppter Engine

Verwenden Sie `--offline`, um `GET /status` zu überspringen, und wählen Sie gezielt die gewünschten Sektionen (`config`, `status`, `logs`, `manifests`, `verify`, `secrets`):

```bash
sudo olivares support bundle \
  --offline \
  --data-dir /var/lib/olivares \
  --config /etc/olivares/olivares.env \
  --journal \
  --since "6 hours ago" \
  --include config,logs,manifests,secrets \
  --out /var/tmp/olivares-support-offline.tar.gz
```

### DR-Manifeste und Audit-Verifizierungsberichte anhängen

Fügen Sie nicht-geheime Disaster-Recovery-Manifeste (`--dr-bundle`) und redigierte Prüfberichte (`--verify-report`) hinzu:

```bash
olivares audit verify --tenant t_abc123 --pubkey "<base64-ed25519-pubkey>" -o json \
  > /var/tmp/audit-verify.json

sudo olivares support bundle \
  --out /var/tmp/olivares-support-audit.tar.gz \
  --data-dir /var/lib/olivares \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt \
  --journal \
  --since "24 hours ago" \
  --dr-bundle /backups/latest.drbundle \
  --verify-report /var/tmp/audit-verify.json
```

### Bundle über die Console-HTTP-API erstellen

Administratoren mit abgeschlossener Step-up-Authentifizierung können über `POST /v1/console/support-bundle` direkt ein redigiertes Bundle herunterladen. Der API-Handler stellt das Archiv ausschließlich aus In-Process-Daten zusammen (effektive Konfiguration, Live-Status, In-Memory-Logring, Schema-Manifest-Hinweis und Secret-Metadaten - ohne `journalctl` oder Loopback-HTTP), protokolliert einen Audit-Ledger-Eintrag und liefert den Manifest-Digest im Header `X-Olivares-Manifest-SHA256`.

## Schritt 4: Redaktion und Manifest-Integrität vor dem Versand prüfen

Prüfen Sie vor dem Anhängen an ein externes Ticket stets den Archivinhalt und `manifest.json`:

```bash
# 1. Modus 0600 und geschlossene Allowlist bestätigen (keine *.key-Dateien)
ls -l /var/tmp/olivares-support.tar.gz
tar tzf /var/tmp/olivares-support.tar.gz

# 2. Redaktionszähler, SHA-256-Digests je Sektion und Sicherheitshinweis prüfen
tar xzf /var/tmp/olivares-support.tar.gz -O manifest.json \
  | jq '{tool_version, olivares_version, created_at, redaction_summary, notice, sections}'

# 3. Stichprobe in config/effective.txt: nur öffentliche Schlüssel und wörtliche Referenzen
tar xzf /var/tmp/olivares-support.tar.gz -O config/effective.txt
```

Bestätigen Sie, dass `manifest.json` `"tool_version": "olivares.support.bundle.v1"` sowie den Hinweis enthält, dass `file:`-, `env:`- und `store:`-Referenzen unaufgelöst übernommen und Signier-/Sealer-Schlüssel ausgeschlossen wurden.

## Fehlerbehebung

| Symptom | Diagnose | Behebung |
|---|---|---|
| `olivares doctor` endet mit Exit-Code `2` und meldet `root-checks: unknown` | Als unprivilegierter Benutzer gegen eine paketierte Systeminstallation ausgeführt | Mit `sudo olivares doctor --mode system --data-dir /var/lib/olivares` erneut ausführen |
| `olivares doctor` meldet Fehler bei `secret-store-key` | `OLIVARES_SECRET_STORE_KEY` oder `secret-store.key` passt nicht zum Store, oder `secret-store-next.key` blieb nach einer unterbrochenen Rotation zurück | Passenden Schlüssel wiederherstellen oder `olivares keys rotate-store` abschließen; bei PostgreSQL-`--dsn`-Instanzen `--engine postgres --dsn ...` an `doctor` übergeben |
| `olivares support bundle` bricht mit `refusing to emit <path>: unredacted secret/PII detected` ab | Die fail-closed Endprüfung hat ein unredigiertes katalogförmiges Geheimnis oder PII entdeckt | Redaktion niemals umgehen; genannten Quellkanal prüfen, problematische Zeile bereinigen und Bundle neu erstellen |
| TLS-Verifizierungsfehler bei Online-`support bundle` oder `status` | Selbstsigniertes First-Boot-Zertifikat ist nicht im System-Trust-Store | `--ca-cert /var/lib/olivares/tls.crt` oder `--pin-sha256 <pin_sha256>` angeben (`--insecure` in Produktion vermeiden) |
| `logs/engine.log` fehlt im Archiv | Weder `--logs` noch `--journal` wurde an `olivares support bundle` übergeben | Mit `--journal --since "24 hours ago"` (systemd) oder `--logs /pfad/zu/engine.log` erneut ausführen |

## Sicherheits- und Governance-Hinweise

- **Fail-closed Konfigurationsredaktion:** In `config/effective.txt` bleiben Schlüsselnamen erhalten, Werte werden jedoch nur wörtlich ausgegeben, wenn der Schlüssel auf der geprüften Allowlist öffentlicher Einstellungen steht (ohne katalogförmige Geheimnisse oder URL-Userinfo) oder der Wert eine exakte `file:`-, `env:`- oder `store:`-Referenz ist. Unbekannte Schlüssel, DSNs, Zugangsdaten und `OLIVARES_EXTRA_ARGS` werden strukturell durch `[REDACTED]` ersetzt.
- **Unerreichbare Geheimwerte:** `secrets/inventory.txt` listet ausschließlich Metadaten (Name, Hinweis, Beschreibung, Aktualisierungszeitpunkt), da der Secret Store mit einem Nil-Sealer geöffnet wird und `Resolve`/`Get` nicht ausführbar sind.
- **Manuelle Sichtprüfung von Freitext-Kanälen:** Die Freitext-Redaktion in Logs, Status und Prüfberichten arbeitet katalog-/musterbasiert (API-Keys, JWTs, Bearer-Tokens, PEM-Blöcke, Kreditkarten, E-Mails, IPs und `key=value`-Geheimnisse). Unstrukturierte opake Zeichenketten oder nicht-katalogisierte PII in Freitextzeilen oder Secret-Beschreibungen werden dort möglicherweise nicht erkannt - fügen Sie niemals rohe Geheimnisse in Beschreibungen oder Logs ein und prüfen Sie das Archiv vor externer Weitergabe visuell.

## Häufige Fragen (FAQ)

### Gibt es ein `--no-redact`-Flag für interne Engineering-Bundles?

Nein. Die Redaktion und die fail-closed Endprüfung sind sowohl in `olivares support bundle` als auch in `POST /v1/console/support-bundle` bedingungslos aktiv.

### Warum zeigt `config/effective.txt` weiterhin `file:/etc/olivares/db.pass` oder `store:smtp-pass` an?

Kanonische Secret-Referenzen (`file:`, `env:`, `store:`) werden wörtlich und ohne Auflösung protokolliert, damit Support-Ingenieure sehen, welcher Locator konfiguriert ist, während der eigentliche Geheimwert unberührt bleibt.

### Wann sollte ich `olivares doctor` statt `olivares support bundle` verwenden?

Führen Sie `olivares doctor` zuerst für eine sofortige, schreibgeschützte Host-Triage und automatisierte Health-Gates (Exit-Codes `0`, `1`, `2`) aus. Verwenden Sie `olivares support bundle`, wenn Sie einen portablen, integritätsgehashten und redigierten `.tar.gz`-Schnappschuss zur Weitergabe an Incident Response oder den Support benötigen.
