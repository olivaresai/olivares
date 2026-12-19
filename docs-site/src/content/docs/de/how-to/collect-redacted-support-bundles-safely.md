---
title: "Geschwärzte Support-Bundles sicher erfassen"
description: >-
  Erstellen Sie ein geschwärztes Support-Bundle über CLI oder Konsole, prüfen Sie
  den SHA-256-Digest des Manifests und die Schwärzungszusammenfassung und
  bestätigen Sie die Geheimnisschutz-Garantien vor der Weitergabe.
---

Das Erstellen und Herunterladen eines geschwärzten Support-Bundles (`olivares support bundle`
und `POST /v1/console/support-bundle`) steht in **jeder Edition** zur Verfügung -
**Olivares AI Community**, **Olivares AI Engineer** und **Olivares AI Business**.
**Olivares AI Engineer** ergänzt die kommerzielle Lizenz, den signierten
Release-Kanal sowie lokale Traces, Metriken und Zustandsansichten;
**Olivares AI Business** ergänzt den E-Mail-Support zu Geschäftszeiten sowie
den externen Audit-Export und unternehmensweite Compliance.

Ein Support-Bundle ist ein geschlossenes `tar.gz`-Archiv mit fester Positivliste
und Dateiberechtigung `0600`. Es durchläuft niemals beliebige Verzeichnisse,
kopiert niemals Schlüsseldateien oder Datenbank-Blobs und löst niemals
Geheimnisreferenzen (`file:`, `env:` oder `store:`) auf.

## Was das Support-Bundle erfasst

Jeder Abschnitt im Archiv stammt aus einer festen Diagnose-Positivliste:

| Archivpfad | Quelle | Schwärzungsstatus |
|---|---|---|
| `manifest.json` | Beim Schreiben erzeugt | Enthält `tool_version`, `olivares_version`, `created_at`, `sha256` pro Abschnitt, `redaction_summary` und `notice`. |
| `config/effective.txt` | Umgebungsdatei (`--config`) oder aktive effektive Konfiguration | Öffentliche, nicht geheime Schlüssel bleiben erhalten; unbekannte Schlüssel und eingebettete Zugangsdaten werden zu `[REDACTED]`; exakte `file:`-, `env:`- und `store:`-Referenzen bleiben wörtlich stehen. |
| `status/status.json` | `GET /status` | Freitext- und Zugangsdatenmuster werden geschwärzt. |
| `logs/engine.log` | `--logs`-Datei und/oder `journalctl` (`--journal`) oder Ringpuffer der Konsole | Zeile für Zeile geschwärzt; auf 32 MiB begrenzt (älteste Bytes werden mit Kopfzeile abgeschnitten). |
| `manifests/schema.json` | Kompilierter Schema-Sammler (CLI) | Nicht geheimes Schema-Inventar (Hinweis auf Überspringen in der API-Schicht). |
| `manifests/dr-001.json` | `--dr-bundle`-Eingaben (CLI) | Nur das nicht geheime DR-Bundle-Manifest, vor dem Schreiben geschwärzt. |
| `verify/doctor.json` | `olivares doctor` (CLI) | Geschwärzter Diagnosebericht. |
| `verify/report-001.json` | `--verify-report`-Eingaben (CLI) | Vom Betreiber bereitgestelltes `audit verify`- oder Restore-Verify-JSON, vor dem Schreiben geschwärzt. |
| `secrets/inventory.txt` | Metadaten des Secret-Stores (nur `List`) | Listet `NAME`, `DESCRIPTION` und `UPDATED`; enthält niemals geheime Werte oder wertabgeleitete Fingerabdrücke. |

## Eingebaute Geheimnisschutz-Garantien

Der Support-Bundle-Builder erzwingt vor dem Schreiben vier Fail-Closed-Regeln:

1. **Schlüsselmaterial wird abgelehnt**: Eingaben namens `secret-store.key`,
   `*-signing.key`, `*.key` oder `*.pem` sowie Dateien im Datenverzeichnis
   werden vor dem Lesen abgewiesen.
2. **Geheimnisreferenzen werden niemals aufgelöst**: `file:`-, `env:`- und
   `store:`-Verweise bleiben in `config/effective.txt` wörtlich erhalten.
3. **Abschließende Inhaltsprüfung**: Vor dem Versiegeln des Archivs durchläuft
   jeder Abschnitt eine Prüfung auf sensible Inhalte. Werden ungeschwärzte
   Geheimnisse oder personenbezogene Muster erkannt, bricht der Befehl ab und
   löscht das temporäre Archiv.
4. **Statuserfassung ist Fail-Closed**: Schlägt die Live-Anfrage `GET /status`
   fehl (etwa wegen eines nicht vertrauenswürdigen selbstsignierten Zertifikats
   beim ersten Start), bricht die CLI ab, statt ein stillschweigend unvollständiges
   Bundle zu erzeugen.

## Bundle über die CLI erfassen

Führen Sie auf dem Server-Host `olivares support bundle` aus. Übergeben Sie
`--ca-cert` oder `--pin-sha256` zur Prüfung eines lokalen TLS-Zertifikats,
`--insecure` nur dann, wenn Sie einem selbstsignierten Zertifikat auf diesem
Host bereits vertrauen, oder `--offline`, um den Live-Aufruf `GET /status` zu
überspringen:

```bash
sudo olivares support bundle \
  --server https://127.0.0.1:8443 \
  --pin-sha256 <pin_sha256> \
  --journal \
  --since "24 hours ago" \
  --out /tmp/olivares-support.tar.gz
```

Um im Offline-Betrieb DR-Bundle-Manifeste und einen vorhandenen
Audit-Prüfbericht anzuhängen:

```bash
olivares audit verify -o json > /tmp/audit-verify.json
sudo olivares support bundle \
  --offline \
  --logs /var/log/olivares/engine.log \
  --dr-bundle /var/backups/olivares/olivares-dr-latest.drbundle \
  --verify-report /tmp/audit-verify.json \
  --out /tmp/olivares-support-offline.tar.gz
```

Nutzen Sie `--include` oder `--exclude` mit `config`, `status`, `logs`,
`manifests`, `verify` und `secrets`, um die erfassten Abschnitte einzugrenzen.
Wenn `--dsn` eine `file:`-, `env:`- oder `store:`-Referenz ist, übergeben Sie
einen literalen DSN oder `--exclude secrets`, da das Support-Bundle keine
Geheimnisreferenzen auflöst.

Die CLI schreibt das Archiv atomar mit Modus `0600` und gibt den Ausgabepfad
sowie den Manifest-Digest aus:

```text
support bundle written to /tmp/olivares-support.tar.gz
manifest.json sha256:<64-hex-digest>
```

## Bundle über die Konsolen-API herunterladen

Systemadministratoren können ein Bundle über `POST /v1/console/support-bundle`
von der laufenden Engine erzeugen und herunterladen. Der Endpunkt erfordert
eine AAL3-Step-up-Sitzung, schreibt ein Audit-Ereignis, setzt
`Cache-Control: no-store` und liefert den Manifest-Digest im Antwort-Header
`X-Olivares-Manifest-SHA256`:

```bash
curl -sS -D /tmp/bundle-headers.txt \
  -X POST "https://<host>:8443/v1/console/support-bundle" \
  -H "Authorization: Bearer <aal3-step-up-token>" \
  -o /tmp/olivares-support-console.tar.gz
```

## Manifest-Digest prüfen und vor der Weitergabe sichten

Prüfen Sie vor dem Anhängen an ein Ticket oder einen Vorfallsbericht, ob
`manifest.json` im Archiv mit dem bei der Erstellung ausgegebenen Digest
übereinstimmt, und kontrollieren Sie die Schwärzungszusammenfassung:

```bash
mkdir -p /tmp/inspect-bundle
tar -xzf /tmp/olivares-support.tar.gz -C /tmp/inspect-bundle
sha256sum /tmp/inspect-bundle/manifest.json
cat /tmp/inspect-bundle/manifest.json
```

Bestätigen Sie diese Punkte vor dem Versand:

1. Die Ausgabe von `sha256sum` für `manifest.json` stimmt mit der Zeile
   `manifest.json sha256:...` der CLI oder dem Header `X-Olivares-Manifest-SHA256`
   überein.
2. `manifest.json` enthält `notice`:
   `secret references (file:/env:/store:) are recorded verbatim and were NOT resolved; signing/sealer keys are excluded`.
3. `redaction_summary.total_redactions` und `sections_scrubbed` entsprechen der
   erwarteten Schwärzung, und Stichproben in `config/effective.txt`,
   `logs/engine.log` und `secrets/inventory.txt` enthalten keine internen
   Hostnamen, Zugangsdaten oder Notizen, die zurückgehalten werden müssen.
4. Entfernen Sie das temporäre Entpackverzeichnis (`rm -rf /tmp/inspect-bundle`)
   nach Abschluss der Prüfung.

Für symptomorientierte Diagnose vor dem Eröffnen eines Tickets siehe
[Fehlerbehebung](/de/how-to/troubleshooting/) und
[Sichern und wiederherstellen](/de/how-to/backup-and-restore/).
