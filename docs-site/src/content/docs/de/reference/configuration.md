---
title: "Konfigurationsreferenz"
description: "Die verifizierte Konfigurationsschnittstelle des Olivares-AI-Servers: serve-Flags, Umgebungsvariablen, Store-Auswahl und die sicheren Defaults, die out of the box ausgeliefert werden."
---

:::note[Olivares AI Business]
Audit-Export (`GET /v1/audit/export`, `olivares audit export`), Baumnachweise (`olivares audit tree verify`, `olivares audit tree prove`), Verzeichnisarchive und die Prüfung externer Archive erfordern Olivares AI Business. Jede Edition behält das signierte Ledger, dessen Lesezugriff, `olivares dr backup` und die Prüfung des eigenen Ledgers (`olivares audit verify`, `GET /v1/audit/verify`); in den anderen Editionen liefern die Olivares AI Business-Routen und -Befehle HTTP 501 oder Exit-Code 9. Audit-Weiterleitung und DDIL-Transfers mit Audit-Segmenten erfordern ebenfalls Olivares AI Business.
:::

Ab 0.1 benötigen KMS-versiegelte Signaturschlüssel und Konfigurationsdateien (CMEK) das Olivares AI Business-Binary. Olivares AI Community behält vom Betreiber bereitgestellte Signaturschlüssel und `keys status`. Die Custody-Zusicherungen BYOK (`OLIVARES_KEY_CUSTODY=byok`) und HYOK (`OLIVARES_LEDGER_CUSTODY=hyok`), der externe Checkpoint-Signierer (`OLIVARES_LEDGER_SIGNER`) und `olivares audit key-transition` erfordern das Olivares AI Business-Binary; Olivares AI Community verweigert sie mit Exit-Code 9. Olivares AI Community verweigert eine konfigurierte CMEK-Installation, bevor es den Speicher öffnet oder Schlüssel erzeugt. Verwenden Sie Olivares AI Business mit dem KMS des Kunden für `dr backup` und `keys unseal`; die Wiederherstellung benötigt keine aktive Lizenz.

Diese Seite dokumentiert die Konfigurationsschnittstelle der Engine — des einzelnen Go-Binarys namens `olivares`. Sie behandelt die vom `serve`-Subcommand akzeptierten Flags, die Umgebungsvariablen, die die Engine beim Boot liest, wie der Store und der Policy Decision Point ausgewählt werden, und die sicheren Defaults, die ganz ohne Konfiguration in Kraft sind.

Alles hier Aufgeführte stammt aus den eigenen Befehlsdefinitionen und der Composition Root der Engine. Wo eine Einstellung im Quellcode nicht bestätigt werden kann, wird sie nicht aufgeführt. Für die konzeptionelle Sicherheitshaltung hinter diesen Defaults siehe [das Security-Modell](/de/explanation/security/security-model/); für den ausführbaren End-to-End-Pfad siehe [Self-Hosting](/de/how-to/self-hosting/).

:::note[Konfigurationsphilosophie]
Die Engine wird über Flags und Umgebungsvariablen konfiguriert, nicht über eine wuchernde Konfigurationsdatei. Jede Variable, die sie liest, ist unten aufgeführt und aus den Quellen selbst generiert. Secrets, die echte Sources verdrahten, bleiben in betreibergehaltenen Dateien, auf die per Umgebungsvariable verwiesen wird — nie im Store. Die Defaults sind so gewählt, dass sie fehl-geschlossen (fail closed) sind: TLS an, keine Default-Credentials, ein einmalig verwendbares Setup-Token. Die Binds sind der Dual-Stack-Wildcard (`:8443`, `:8444`) — dies ist ein Server, und der Bind war nie das, was ihn sicher gemacht hat.
:::

**NATS-Ereigniszustellung:** Die Core-NATS-Brücke und NATS JetStream benötigen Olivares AI Business Identity & Scale. Olivares AI Community stellt Ereignisse innerhalb des Prozesses zu.

## Der `serve`-Subcommand

`olivares serve` betreibt den REST/Web-HTTP-Server und den gRPC-Server in einem Prozess, wobei die Web-UI vom selben Origin wie die API ausgeliefert wird. Die Flags unten sind die verifizierten Konfigurationseingaben für diesen Befehl.

| Flag | Default | Zweck |
| --- | --- | --- |
| `--listen` | `:8443` | HTTP-Listen-Adresse (REST API + eingebettete Web-UI). |
| `--login-trusted-proxies` | `$OLIVARES_LOGIN_TRUSTED_PROXIES`, sonst leer | Proxy-CIDRs, denen für die Adresse der Drosselung der Passwortanmeldung sowie für den weitergeleiteten Host und das Schema einer Anfrage vertraut wird. Ein ausdrücklich leerer Flag-Wert überschreibt die Umgebungsvariable; Netzwerkrichtlinien, Sitzungen und Audit verwenden weiterhin die Gegenstelle der Transportverbindung. |
| `--grpc-listen` | `:8444` | gRPC-Listen-Adresse (Server-API und Collector-Ingest). |
| `--data-dir` | `$OLIVARES_DATA_DIR`, eine vorhandene Installation in `./olivares-data`, sonst `$XDG_DATA_HOME/olivares` oder `~/.local/share/olivares` | Datenverzeichnis: Audit-Signaturschlüssel, TLS-Material und (bei SQLite) die Store-Datei. |
| `--engine` | `sqlite` | Store-Engine: `sqlite` oder `postgres`. |
| `--dsn` | leer (SQLite-Datei im Datenverzeichnis) | Store-Verbindungsstring. |
| `--checkpoint-interval` | `1h` | Wie oft ein signierter Audit-Checkpoint über jede Tenant-Chain geschrieben wird. `0` deaktiviert. |
| `--insecure` | aus | Stellt Klartext-HTTP/gRPC bereit. Gefährlich; nur für localhost-Entwicklung. |
| `--seed-demo` | aus | Lädt eine synthetische Beispiel-Estate für Demos/E2E. Weigert sich, auf einem Nicht-Loopback-Bind zu starten. |

TLS ist standardmäßig an. Ohne bereitgestelltes `--tls-cert`/`--tls-key` stellt die Engine einmal, im Voraus, ein selbstsigniertes Zertifikat im Datenverzeichnis sicher, bevor irgendein Listener eine Verbindung akzeptiert, sodass sowohl der HTTP- als auch der gRPC-Server dasselbe Zertifikat verwenden und keiner auf Klartext zurückfällt. Wenn sie ein selbstsigniertes Zertifikat generiert, protokolliert sie `cert_fingerprint_sha256` (den Zertifikats-Hash, den ein Browser anzeigt) und `pin_sha256` (den SPKI-Hash des Leaf-Zertifikats). `--pin-sha256` nimmt den zweiten, in Base64 oder Hex; der Zertifikatsfingerprint ist ein anderer Hash — er wird geparst, 32 Byte in beiden Schreibweisen, und scheitert dann beim Handshake mit `TLS SPKI pin mismatch`, was den zu verwendenden Wert nennt.

:::caution[`--insecure` ist absichtlich nur für Loopback]
`--insecure` stellt Klartext-HTTP und -gRPC bereit, was Bearer-Token auf der Leitung offenlegen würde. Der gRPC-Pfad **schlägt fehl-geschlossen (fail closed) fehl**: außerhalb von `--insecure` weigert sich der Server, einen Klartext-Listener zu konstruieren, statt stillschweigend herabzustufen. Verwenden Sie `--insecure` nur gegen `127.0.0.1` während der lokalen Entwicklung, nie auf einer veröffentlichten Adresse.
:::

:::danger[`--seed-demo` ist synthetisch und selbstschützend]
`--seed-demo` provisioniert einen Demo-Administrator mit einem **öffentlichen Passwort aus dem Quellbaum** und fabrizierten Estate-Daten. Es ist nur für Demos und E2E gedacht. Die Engine weigert sich, es auf einem Nicht-Loopback-Listener zu starten: wenn entweder `--listen` oder `--grpc-listen` keine Loopback-Adresse ist, beendet sich der Befehl mit einem Fehler. Verwenden Sie ein Wegwerf-Datenverzeichnis; richten Sie es nie auf echte Daten.
:::

Eine vollständige Flag-Auflistung — einschließlich der nur-Postgres- und mutual-TLS-Flags, die in verteilten Deployments verwendet werden — steht in der [CLI-Referenz](/de/reference/cli/). Diese Seite dokumentiert die übliche Konfigurationsschnittstelle; einige fortgeschrittene Flags steuern Multi-Node-Topologien, die in [der Architektur-Übersicht](/de/explanation/architecture/overview/) beschrieben sind.

## Umgebungsvariablen

Die drei folgenden Gruppen sind die Variablen, denen ein Operator zuerst begegnet; ihr Verhalten ist ausgeschrieben. Danach folgt das vollständige, aus den eigenen Quellen der Engine generierte Verzeichnis, damit es nicht hinter dem Binary zurückbleiben kann.

### Datenverzeichnis

| Variable | Wirkung |
| --- | --- |
| `OLIVARES_DATA_DIR` | Default-Datenverzeichnis, wenn `--data-dir` nicht angegeben ist. Ohne beides nutzt die Engine eine vorhandene `./olivares-data`-Installation, sonst `$XDG_DATA_HOME/olivares` bzw. `~/.local/share/olivares` — niemals das aktuelle Arbeitsverzeichnis, wo sie private Schlüssel hinterlassen würde. |

Das Datenverzeichnis hält den Audit-Signaturschlüssel, das TLS-Zertifikat und den Schlüssel und — bei der SQLite-Engine — die Store-Datei. Erhalten Sie es über Neustarts hinweg.

### Echte Sources verdrahten

| Variable | Wirkung |
| --- | --- |
| `OLIVARES_SOURCES_CONFIG` | Pfad zu einer JSON-Datei, die echte Beobachtungs-Sources und Identity-Roster-Provider verdrahtet, bevor die Engine startet. |

`OLIVARES_SOURCES_CONFIG` ist die einzige Eingabe, über die Nicht-Demo-Signal-Sources und Identity-Roster-Provider aufgelöst werden. Es ist die secret-tragende Konfiguration des Betreibers und wird bewusst aus dem Store herausgehalten. Die Engine liest sie während des Boots und registriert jede Source, **bevor** die Runtime startet.

Beim Start wird zwischen einer nicht gesetzten Variable und einer konfigurierten Datei unterschieden:

- Eine **fehlende** Variable ergibt eine leere Konfiguration, und die Engine warnt, dass nichts Echtes verdrahtet ist.
- Wenn die konfigurierte Datei **fehlt, nicht lesbar ist oder ungültiges JSON enthält**, beendet sich `olivares serve` **mit Exit-Code `1`**. Der Fehler beginnt mit `load sources operator config: OLIVARES_SOURCES_CONFIG` und enthält `refusing to start instead of silently omitting operator configuration`.
- Eine konfigurierte-aber-**leere** Source-Liste warnt, dass kein Connector ingestieren wird, sodass die Estate auf keinem Live-Traffic läuft, statt stillschweigend gesund zu wirken.
- Eine leere **Identity**-Liste warnt, dass der Roster leer bleibt und die Roster-Synchronisation ein No-op ist.

Korrigieren Sie bei einer konfigurierten Datei den Pfad, die Leserechte oder das JSON und starten Sie neu. Die Engine lässt die Operator-Konfiguration nicht stillschweigend weg. Um die Zugriffskarte (Access Map) zu befüllen, konfigurieren Sie mindestens eine Source — siehe [Eine Quelle anbinden](/de/how-to/connect-a-source/) und, für den kooperativen Claude-Code-Pfad über OpenTelemetry und MCP, [Claude Code anbinden](/de/how-to/connect-claude-code/).

### Autorisierungs-Entscheidungspunkt (PDP)

**Edition:** Der externe PDP ist eine Olivares AI Business-Funktion. Ein Olivares AI Community-Build verweigert den Start, wenn `OLIVARES_PDP_ENGINE` auf `cedar`, `opa` oder einen anderen Engine-Wert gesetzt ist; die Verweigerung nennt Olivares AI Business und endet mit Exit-Code 9. Nicht gesetzt, leer oder `none` ist in jeder Edition gültig.

Der Policy Decision Point für Autorisierung wird an der Composition Root per Umgebung ausgewählt. Die native attributbasierte Zugriffskontrolle (ABAC) und die rollenbasierte Zugriffskontrolle (RBAC) regieren immer; der externe PDP ist, wenn ausgewählt, eine zusätzliche **restrict-only**-Schicht, die den Zugriff nie erweitern kann.

| Variable | Wirkung |
| --- | --- |
| `OLIVARES_PDP_ENGINE` | Wählt den externen PDP aus: `cedar`, `opa` oder `none` (leer oder `none` bedeutet nur natives ABAC). |
| `OLIVARES_PDP_CEDAR_FILE` | Nur Cedar-Engine: Pfad zur Cedar-Policy-Datei des Betreibers. |
| `OLIVARES_PDP_OPA_URL` | Nur OPA-Engine: Basis-URL des Open-Policy-Agent-Endpunkts. |
| `OLIVARES_PDP_OPA_PATH` | Nur OPA-Engine: Entscheidungspfad, der unter diesem Endpunkt abgefragt wird. |
| `OLIVARES_PDP_OPA_TOKEN` | Nur OPA-Engine: Bearer-Token für den OPA-Endpunkt. |

Zwei Adapter sitzen hinter einer Naht: ein **eingebetteter Cedar**-Evaluator (der primäre, pure-Go-Pfad) und ein **OPA-over-HTTP**-Adapter. Der Betreiber wählt eine Engine; beide können die Entscheidung, die das eingebaute RBAC bereits getroffen hat, nur einschränken, nie erweitern.

:::note[Eine ungültige externe PDP-Konfiguration verhindert den Modulaufbau]
Wenn `OLIVARES_PDP_ENGINE` ausdrücklich eine externe Engine auswählt, deren Konfiguration ungültig ist, kann der Modulsatz nicht aufgebaut werden. Befehle, die ihn aufbauen, einschließlich `serve`, melden einen Konfigurationsfehler, statt stillschweigend auf ausschließlich native Autorisierung zurückzufallen. Korrigieren Sie die Konfiguration. Ein ausdrückliches `none` wählt bewusst den Betrieb ohne die zusätzliche, ausschließlich einschränkende externe Schicht; natives ABAC und RBAC bleiben wirksam. Dies ist weder ein automatischer Fallback noch ein Ersatz für eine erforderliche externe Richtlinie.

Ein nicht gesetzter oder leerer Selektor sowie `none` bleiben gültig und verwenden native Autorisierung. Bei `cedar` ist der Name der Policy-Datei optional: Ein nicht gesetztes oder leeres `OLIVARES_PDP_CEDAR_FILE` oder eine lesbare, leere Datei ergibt ein gültiges leeres Overlay. Der Aufbau des OPA-Adapters sendet keine Netzwerkanfrage und bestätigt nicht die Erreichbarkeit seines Endpunkts.
:::

Für das Deny-by-Default-Modell, die privilegierte Natur des Betrachtens des Zugriffsgraphen (Access Graph) und wie jeder Autorisierungs-Read auditiert wird, siehe [das Security-Modell](/de/explanation/security/security-model/).

Setzen Sie `OLIVARES_OTEL_PROVIDER_BAGGAGE_ALLOWLIST` auf ein JSON-Array von Regeln mit den Feldern `origin`, `key` und `values`. Jede Regel erlaubt nur den exakt angegebenen HTTP(S)-Ursprung, Baggage-Schlüssel und die angegebenen nicht geheimen Werte. Es gelten Grenzen von 16 KiB JSON, 32 Regeln, acht Werten pro Regel und 1–64 ASCII-Bytes pro Schlüssel oder Wert. Die Fortsetzung von `traceparent` und `tracestate` ist von dieser Richtlinie getrennt, ebenso die Zielautorisierung.

<!-- BEGIN GENERATED olivares-env-reference: regenerate with `bash scripts/check-config-env-docs.sh --write`; do not edit by hand -->

### Complete variable reference

The table below is generated from the product's own sources: 296 variables and 18 runtime-constructed families, covering the engine, the CLI and the connectors. It is regenerated and checked against those sources on every change, so it does not fall behind the binary.

**Required** means the feature that reads the variable does not start without it; most variables are optional and the engine runs with none of them set.

| Variable | Required | Default | What it configures |
| --- | --- | --- | --- |
| `OLIVARES_ACTOR` | No | — | Default `--actor` for the decision-bearing eventing verbs, so a scripted change still records who made it. |
| `OLIVARES_ADMIN_DSN` | No | — | Privileged connection string the Kubernetes operator uses for schema migration, separate from the least-privilege runtime role. |
| `OLIVARES_AGENTCORE_EXPORT_CONFIG` | No | — | Path to the JSON configuration of the AgentCore usage export. |
| `OLIVARES_AGENT_GATEWAY_CONFIG` | No | — | Path to the JSON configuration of the MCP agent gateway. |
| `OLIVARES_ALLOW_CLEARTEXT` | No | — | Dangerous opt-in: lets a request carrying a credential reach a NON-loopback host over plain HTTP, for surfaces with no --allow-cleartext flag of their own. |
| `OLIVARES_APPROVAL_BRIDGE_CONFIG` | No | — | Path to the JSON configuration of the bridge that routes approvals to an external system. |
| `OLIVARES_AUDIT_ARCHIVE_CONFIG` | No | — | Path to the JSON settings for the Business Regulated Operations `s3archive` sink. Secret-bearing, so it is a file rather than a value. |
| `OLIVARES_AUDIT_ARCHIVE_DIR` | No | — | Root directory for the `dir` archive sink. |
| `OLIVARES_AUDIT_ARCHIVE_INTERVAL` | No | `24h` | How often sealed audit segments are archived, as a Go duration. |
| `OLIVARES_AUDIT_ARCHIVE_RETAIN_DAYS` | No | `2555` | How long archived audit segments are retained, in days. |
| `OLIVARES_AUDIT_ARCHIVE_SEGMENT_EVENTS` | No | — | How many events a sealed archive segment holds before the next one is started. |
| `OLIVARES_AUDIT_ARCHIVE_SINK` | No | — | Where sealed audit segments are archived: unset for off, `dir` for a local directory, `s3archive` for object storage in Business Regulated Operations. |
| `OLIVARES_AUDIT_LEGALHOLD_INTERVAL` | No | — | How often the long-horizon legal-hold sweep runs, as a Go duration. |
| `OLIVARES_AUDIT_LEGALHOLD_RECONCILE` | No | — | Boolescher Schalter, kein Dateipfad, für den Legal-Hold-Reconciler mit langem Zeithorizont, der Object-Lock-Legal-Holds auf die archivierten Audit-Segmente von Tenants mit aktivem Legal Hold setzt. Wird nur von Builds gelesen, die mit den Tags `enterprise` und `addon_reg` kompiliert wurden, und zwar beim Start der Engine; eine Änderung wirkt erst nach einem Neustart. Nur ein Wert, den `strconv.ParseBool` als true akzeptiert, etwa `true` oder `1`, schaltet ihn ein; ist die Variable nicht gesetzt, false oder nicht parsbar, bleibt er ohne Fehler ausgeschaltet. Außerdem bleibt er ausgeschaltet, sofern das Audit-Archiv nicht auf einem Sink konfiguriert ist, der Object-Lock-Legal-Holds setzen kann. |
| `OLIVARES_AUDIT_META_BLINDING` | No | — | Whether audit metadata commitments are written blinded, and how strictly that is required. |
| `OLIVARES_AUDIT_SIGNING_KEY` | No | — | The Ed25519 key that signs every audit event, inline: a PKCS#8 PEM or the base64 of the 64-byte key. Prefer the file form so the key never sits in a process environment. |
| `OLIVARES_AUDIT_SIGNING_KEY_FILE` | No | — | Path to the operator-held Ed25519 key that signs every audit event: a PKCS#8 PEM (`openssl genpkey -algorithm ed25519 -out <file>`) or the base64 of the 64-byte key, readable by the service account and not by others (0640 root:olivares or 0600 olivares). Keep a copy with the backups: a restore needs it. |
| `OLIVARES_AUDIT_SIGNING_KEY_WRAPPED_FILE` | No | — | Path to the audit signing key wrapped by a key management service, unwrapped at boot. |
| `OLIVARES_AUDIT_SPOOL_MAX_BYTES` | No | — | Upper bound on the on-disk audit spool before the full-spool rule applies. |
| `OLIVARES_AUDIT_SPOOL_ON_FULL` | No | — | What happens when the audit spool is full: the deny-closed posture refuses the write rather than dropping the record. |
| `OLIVARES_AUTHZEN_ALLOWED_CIDRS` | No | — | Comma-separated CIDR ranges allowed to reach the AuthZEN endpoints. Unset leaves the endpoint reachable wherever the listener is. |
| `OLIVARES_AUTHZEN_DISABLED` | No | — | Set to a true value to turn the AuthZEN decision endpoint off. |
| `OLIVARES_AUTHZEN_EXPORT_DISABLED` | No | — | Set to a true value to turn the AuthZEN export endpoint off. |
| `OLIVARES_AUTHZEN_SEARCH_DISABLED` | No | — | Set to a true value to turn the AuthZEN search endpoints off while leaving decisions on. |
| `OLIVARES_BASE_URL` | No | — | Public base URL of this engine, used where an absolute link back to it has to be produced. |
| `OLIVARES_BUS_CONFIG` | No | — | Path to the JSON configuration of the message bus the engine publishes on. |
| `OLIVARES_CAEP_TRANSMITTER_CONFIG` | No | — | Path to the JSON configuration of the CAEP transmitter that pushes shared-signal events. |
| `OLIVARES_CATALOG_SIGNING_KEY` | No | — | Catalog signing key, inline. Prefer the file form. |
| `OLIVARES_CATALOG_SIGNING_KEY_FILE` | No | — | Path to the catalog signing key. |
| `OLIVARES_CATALOG_SIGNING_KEY_WRAPPED_FILE` | No | — | Path to the catalog signing key wrapped by a key management service. |
| `OLIVARES_CIRCUIT_BREAKER_CONFIG` | No | — | Boolescher Schalter, trotz des Suffixes `_CONFIG` kein Dateipfad, für den Runtime-Circuit-Breaker; seine Regeln pro Tenant werden nicht hier festgelegt. Wird nur von Builds gelesen, die mit den Tags `enterprise` und `addon_airs` kompiliert wurden, und zwar beim Start der Engine; eine Änderung wirkt erst nach einem Neustart. Ist die Variable nicht gesetzt oder hat sie einen Wert, den `strconv.ParseBool` als false akzeptiert, bleibt der Breaker ausgeschaltet. Ein Wert, der kein boolescher Wert ist, wird als Fehler protokolliert und lässt ihn ebenfalls ausgeschaltet. Ein true-Wert schaltet ihn ein, wenn Moduldaten verfügbar sind; andernfalls wird eine Warnung protokolliert und er bleibt ausgeschaltet. |
| `OLIVARES_CLAUDE_ADMIN_ACTUATOR_CONFIG` | No | — | Path to the JSON configuration of the administrative actuator that applies changes at the model provider. |
| `OLIVARES_CLAUDE_ADMIN_KEY` | No | — | Administrative API key used to read identity posture from the model provider. |
| `OLIVARES_CLAUDE_ERASER_CONFIG` | No | — | Path to the JSON configuration of the erasure actuator that carries out deletion requests. |
| `OLIVARES_CLAUDE_FILES_CONFIG` | No | — | Path to the JSON configuration of the provider file inventory scan. |
| `OLIVARES_CLAUDE_INFERENCE_KEY` | No | — | API key the engine uses for its own inference calls. Unset leaves the inference-backed features off. |
| `OLIVARES_CLAUDE_WORKSPACE_ID` | No | — | Workspace whose identity posture is read, when the administrative key spans several. |
| `OLIVARES_CLI_CONFIG` | No | — | Path to the CLI configuration file, replacing the default per-user location. Used by hermetic automation. |
| `OLIVARES_CLI_TRAMPOLINE` | No | — | Set to `1` inside a re-executed child process so the binary runs the requested subcommand instead of the outer test harness. |
| `OLIVARES_CODEX_HOOK_ACCOUNT` | No | — | Account the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_AGENT` | No | — | Agent identity the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_ORG` | No | — | Organization the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_PEP_CONFIG` | No | — | Path to the JSON configuration of the Codex hook enforcement point server. |
| `OLIVARES_CODEX_HOOK_TENANT` | No | — | Tenant the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_TOKEN` | No | — | Token the Codex hook client presents to the enforcement point. |
| `OLIVARES_CODEX_HOOK_URL` | No | — | Base URL of the enforcement point the Codex hook client calls. |
| `OLIVARES_COMMUNICATION_ACTIVATION` | No | — | REQUESTED K3 communication activation (`on` or `off`; default off), read at boot only by Engineer and Business; a Community binary logs once that the variable is ignored. `on` binds the local outbox pump witness and enables the dual runtime credential posture before the first leadership election; whether a communication credential can actually be minted is decided per launch from the EFFECTIVE readiness conjunction (store proof, sealer, directory resolver, permissions, pump), never from this flag alone. `on` needs both keyring files below; when either is not declared, cannot be opened or does not load, boot continues with K3 OFF and the cause visible (composition log, pump lane verdict `custody_unavailable`, non-effective readiness) while core, K1 and K2 serve. Only an unrecognized value is a configuration error. |
| `OLIVARES_COMMUNICATION_CONTENT_KEYRING_FILE` | Yes | — | Path to the JSON keyring the communication content sealer loads at boot (cmd/olivares/boot.go). Secret-bearing, so it is a file rather than a value: sealed message bodies are verified against the keys it carries, and an engine started without it cannot open content sealed by a peer that had one. |
| `OLIVARES_COMMUNICATION_CURSOR_KEYRING_FILE` | Yes | — | Path to the JSON keyring (`olivares.communication-cursor-keyring.v1`) that signs and verifies inbox cursor navigation tokens, loaded at boot through the same custody mechanism as the content keyring. Read only by Engineer and Business; a Community binary logs once that the variable is ignored. Secret-bearing, so it is a file rather than a value; a rotated-out key marked `retired_at` keeps verifying for the token retention window and is dropped afterwards, and a restart never mints a fresh key. |
| `OLIVARES_COMMUNICATION_TOKEN` | Yes | — | Die sitzungseigenen Zugangsdaten für die Kommunikation, vom Sitzungsstarter injiziert und von Nachrichtenbefehlen gelesen. Auf dem Startpfad reserviert; Betreiber dürfen sie nicht bereitstellen. Ihr Wert wird immer ausgeblendet. |
| `OLIVARES_COMPUTER_USE_CONFIG` | No | — | Pfad zur JSON-Policy-Datei des Computer-Use-Gates. Wird nur von Builds gelesen, die mit den Tags `enterprise` und `addon_airs` kompiliert wurden. Ist die Variable nicht gesetzt, bleibt das Gate ausgeschaltet; eine nicht lesbare oder nicht parsbare Datei lässt es jede Nutzung von Computer Use verweigern, bis die Datei korrigiert und die Engine neu gestartet ist. |
| `OLIVARES_CONFIG_STRICT` | No | — | Set to `1` to make `olivares config effective` and `config validate` reject any unrecognized `OLIVARES_*` key. |
| `OLIVARES_CONTENT_FIREWALL_CONFIG` | No | — | Pfad zur JSON-Policy-Datei der Content-Firewall, die den Inferenz-Traffic im Inline-Proxy prüft. Wird nur von Builds gelesen, die mit den Tags `enterprise` und `addon_airs` kompiliert wurden. Ist die Variable nicht gesetzt, bleibt diese Prüfung ausgeschaltet; eine nicht lesbare oder nicht parsbare Datei lässt die Firewall jede von ihr geprüfte Anfrage verweigern, bis die Datei korrigiert und die Engine neu gestartet ist. |
| `OLIVARES_CONTEXT_MAX_TOKENS` | No | — | Upper bound on the context a governed session may assemble, in tokens. |
| `OLIVARES_CONTEXT_STRATEGY` | No | — | Which strategy assembles a governed session's context when the bound is reached. |
| `OLIVARES_CREDENTIAL_MINTER_CONFIG` | No | — | Pfad zur JSON-Konfiguration des serverbezogenen Minters für Upstream-Credentials (Token Exchange nach RFC 8693) des MCP-Gateways. Enthält Secrets und ist deshalb eine Datei statt eines Werts. Wird von Builds gelesen, die mit dem Tag `enterprise` kompiliert wurden, wenn die Engine startet und das Gateway für eine Upstream-URL aufbaut. Ist die Variable nicht gesetzt, bleibt das statische Upstream-Credential erhalten; eine nicht lesbare oder nicht parsbare Datei verweigert jedes Upstream-Credential, bis die Datei korrigiert und die Engine neu gestartet ist. |
| `OLIVARES_DATA_DIR` | No | — | Data directory used when `--data-dir` is not given: audit signing key, TLS material and, for SQLite, the store file. |
| `OLIVARES_DB_MAX_CONNS` | No | — | Upper bound on pooled database connections. Unset leaves the driver default. |
| `OLIVARES_DEPLOY_EXECUTOR_CONFIG` | No | — | Path to the JSON configuration of the executor that applies deployment changes. |
| `OLIVARES_DR_KEK_FILE` | No | — | Path to a raw 32-byte key-encryption key for backups, for the path where a key management service does the unwrapping. |
| `OLIVARES_DR_OFFSITE_ACCESS_KEY_ID_FILE` | No | — | Path to the file holding the offsite access key id, so the credential stays out of the environment. |
| `OLIVARES_DR_OFFSITE_BUCKET` | No | — | Offsite bucket for disaster-recovery bundles. Setting it turns offsite replication on. |
| `OLIVARES_DR_OFFSITE_ENDPOINT` | No | — | S3-compatible endpoint for offsite replication. Unset means AWS S3 in the configured region. |
| `OLIVARES_DR_OFFSITE_PREFIX` | No | — | Key prefix for bundles inside the offsite bucket. |
| `OLIVARES_DR_OFFSITE_REGION` | No | — | Region for offsite replication. |
| `OLIVARES_DR_OFFSITE_SECRET_ACCESS_KEY_FILE` | No | — | Path to the file holding the offsite secret access key. |
| `OLIVARES_DR_OFFSITE_SESSION_TOKEN_FILE` | No | — | Path to the file holding an offsite session token, for temporary credentials. |
| `OLIVARES_DR_PASSPHRASE_FILE` | No | — | Path to the backup passphrase file, from which the backup key-encryption key is derived. |
| `OLIVARES_DR_SCHEDULE_INTERVAL` | No | — | How often the scheduled backup runs, as a Go duration. |
| `OLIVARES_DSN` | No | — | Store connection string injected by the Kubernetes operator into the engine it manages. |
| `OLIVARES_DURABLE_BUS_CONFIG` | No | — | Path to the JSON configuration of the durable bus, for at-least-once delivery across replicas. |
| `OLIVARES_ELICITATION_MEDIATOR_CONFIG` | No | — | Pfad zur JSON-Policy-Datei des MCP-Elicitation-Mediators. Wird nur von Builds gelesen, die mit den Tags `enterprise` und `addon_airs` kompiliert wurden. Ist die Variable nicht gesetzt, bleibt die Mediation ausgeschaltet; eine nicht lesbare oder nicht parsbare Datei lässt den Mediator jede Elicitation verweigern, bis die Datei korrigiert und die Engine neu gestartet ist. |
| `OLIVARES_EMBEDDINGS_BASE_URL` | No | — | Endpoint the openai-compatible embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_DIM` | No | — | Vector dimension the openai-compatible provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_GEO` | No | — | Region or data-residency hint sent to the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_KEY` | No | — | Api key for the openai-compatible embeddings provider. |
| `OLIVARES_EMBEDDINGS_MODEL` | No | — | Embedding model requested from the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_BASE_URL` | No | — | Endpoint the openai embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_BASE_URL` | No | — | Endpoint the openai-compatible embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_DIM` | No | — | Vector dimension the openai-compatible provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_GEO` | No | — | Region or data-residency hint sent to the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_KEY` | No | — | Api key for the openai-compatible embeddings provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_MODEL` | No | — | Embedding model requested from the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_DIM` | No | — | Vector dimension the openai provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_OPENAI_GEO` | No | — | Region or data-residency hint sent to the openai provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_KEY` | No | — | Api key for the openai embeddings provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_MODEL` | No | — | Embedding model requested from the openai provider. |
| `OLIVARES_EMBEDDINGS_PROVIDER` | No | — | Which embeddings provider is used, pinning one instead of taking the first that is configured. |
| `OLIVARES_EMBEDDINGS_REQUIRE` | No | — | Set to a true value to make a missing or unusable embeddings provider a refusal rather than a degraded index. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_BASE_URL` | No | — | Endpoint the self-hosted embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_DIM` | No | — | Vector dimension the self-hosted provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_GEO` | No | — | Region or data-residency hint sent to the self-hosted provider. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_KEY` | No | — | Api key for the self-hosted embeddings provider. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_MODEL` | No | — | Embedding model requested from the self-hosted provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_BASE_URL` | No | — | Endpoint the voyage embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_VOYAGE_DIM` | No | — | Vector dimension the voyage provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_VOYAGE_GEO` | No | — | Region or data-residency hint sent to the voyage provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_KEY` | No | — | Api key for the voyage embeddings provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_MODEL` | No | — | Embedding model requested from the voyage provider. |
| `OLIVARES_EVALS_MONITOR_WINDOW` | No | — | Time window the evaluation monitor scores, as a Go duration. |
| `OLIVARES_EVENTING_ALLOW_LOOPBACK` | No | — | Set to a true value to allow loopback destinations. Single-box development only, because the default refusal is what blocks server-side request forgery. |
| `OLIVARES_EVENTING_DISPATCH_INTERVAL` | No | `15s` | How often queued events are dispatched, as a Go duration. `0` disables the pump. |
| `OLIVARES_EVENTING_EGRESS_POLICY` | No | — | Path to the JSON policy that decides which destinations outbound events may reach. A policy that does not parse leaves eventing unwired rather than open. |
| `OLIVARES_EVENTING_RETENTION` | No | `168h` | How long delivered events are kept for replay, as a Go duration. |
| `OLIVARES_EVENTING_SECRET_KEY` | No | — | Key that encrypts eventing subscription signing secrets at rest. |
| `OLIVARES_EXECUTION_ENVIRONMENT_ID` | No | — | Explicit execution-environment reference for this node, read at boot by cmd/olivares/providerprofiles.go. Unset, the engine generates one identity once into `execution-environment-id` in the data directory (0600, atomic exclusive create) and reuses it; set, the value must be 1..256 printable bytes with no whitespace, colon or vertical bar, and a malformed value refuses boot instead of degrading in silence. It is REQUIRED on a topology with only shared state and no node-local data directory: there, without it, profiled session launches stay deny-closed. |
| `OLIVARES_EXTRA_ARGS` | No | — | Extra `serve` arguments appended by the packaged service unit, for operators who configure the daemon through an environment file. |
| `OLIVARES_FINOPS_ADMISSION_LEGACY_WRITERS_STOPPED_AT` | No | — | Instant every writer of the earlier FinOps admission build stopped, as an RFC 3339 time in UTC ending in `Z`. Read once at startup. Recovery retires a claim those writers left, but only once five minutes have passed since this instant and only while no row they left is dated later; empty, the default, or text that is not such an instant retires none. |
| `OLIVARES_GITPUBLISH_SWEEP_INTERVAL` | No | `1m` | Intervall als Go-Dauer, in dem der Git-Publikations-Sweep veraltete Dispatches abschließt und ungewisse Publikationen erneut beobachtet. `0` deaktiviert ihn. |
| `OLIVARES_GROK_HOOK_ACCOUNT` | No | — | Account the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_AGENT` | No | — | Agent identity the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_ORG` | No | — | Organization the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_PEP_CONFIG` | No | — | Path to the JSON configuration of the Grok Build hook enforcement point server. Absent mounts nothing; a path given must be readable and valid or startup fails closed. |
| `OLIVARES_GROK_HOOK_TENANT` | No | — | Tenant the Grok Build hook client acts in. |
| `OLIVARES_GROK_HOOK_TOKEN` | No | — | Bearer credential the Grok Build hook client presents to the enforcement point. |
| `OLIVARES_GROK_HOOK_URL` | No | — | Endpoint of the enforcement point the Grok Build hook client calls; unset denies, deny-closed. |
| `OLIVARES_GUARDIAN_SWEEP_INTERVAL` | No | — | How often the guardian sweep runs, as a Go duration. `0` disables it. |
| `OLIVARES_HA_LEADER_GATE` | No | — | Set to `1` to make background loops run only on the elected leader, so a multi-replica deployment does not run them twice. Business edition only: a Community binary with this set refuses to start and names Business. |
| `OLIVARES_HA_LEADER_LABEL` | No | — | Label this replica publishes when it holds leadership, so an operator can route to the leader. Business edition only: a Community binary with this set refuses to start and names Business. |
| `OLIVARES_HITL_CONFIG` | No | — | Path to the JSON configuration of the human-in-the-loop review path. |
| `OLIVARES_HOOK_FIREWALL_CONFIG` | No | — | Path to the JSON configuration of the data-loss firewall that runs inside the hook. Unset leaves that half off. |
| `OLIVARES_HOOK_PEP_ACCOUNT` | No | — | Account the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_AGENT` | No | — | Agent identity the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_CONFIG` | No | — | Path to the JSON configuration of the hook enforcement point server. |
| `OLIVARES_HOOK_PEP_ORG` | No | — | Organization the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_TENANT` | No | — | Tenant the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_TOKEN` | No | — | Token the Claude Code hook client presents to the enforcement point. |
| `OLIVARES_HOOK_PEP_URL` | No | — | Base URL of the enforcement point the Claude Code hook client calls. |
| `OLIVARES_INCIDENTLOOP_CONFIG` | No | — | Path to the JSON configuration of the incident close-the-loop subscriber. Read by the Business edition. |
| `OLIVARES_INFERENCE_PROXY_CONFIG` | No | — | Path to the JSON configuration of the governed inference proxy. |
| `OLIVARES_INGEST_TOKEN` | No | — | Bearer token the collector ingest endpoint requires from telemetry senders. |
| `OLIVARES_INSECURE` | No | — | Set to `1` to let the CLI talk to a plaintext or untrusted-TLS endpoint. Local development only. |
| `OLIVARES_INVITE_MAIL_DESTINATION` | No | — | Name of the email destination in the notification file, scoped to no tenant, that invitations are mailed through. Without it, and without a declared console address, invite mode is unavailable. |
| `OLIVARES_KEY_CUSTODY` | No | — | Business edition only. Custody posture required of the audit signing key: whether a raw on-disk key is accepted or a wrapped one is demanded. Community refuses to run with `byok` or `cmek`; unset is valid in every edition. |
| `OLIVARES_KEY_WRAP_AWS_KEY_ID` | No | — | Key identifier in AWS KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AWS_REGION` | No | — | Region of the AWS KMS key. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_KEY_NAME` | No | — | Key name in Azure Key Vault. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_KEY_VERSION` | No | — | Key version in Azure Key Vault. Unset uses the current version. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_TOKEN` | No | — | Token used against Azure Key Vault. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_VAULT_URL` | No | — | Azure Key Vault URL. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_KEY` | No | — | Fully qualified key version name in Google Cloud KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_TOKEN` | No | — | Token used against Google Cloud KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_TOKEN_FILE` | No | — | Path to the file holding the token used against Google Cloud KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_OLD` | No | — | Previous key management backend during a rewrap migration, so keys wrapped by it can still be unwrapped. |
| `OLIVARES_LEDGER_CUSTODY` | No | — | Business edition only. Custody posture required of the ledger checkpoint signer, the ledger counterpart of the audit key posture. Community refuses to run with `hyok`; unset is valid in every edition. |
| `OLIVARES_LEDGER_KMS_AWS_KEY_ID` | No | — | Business edition only. Key identifier in AWS KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AWS_REGION` | No | — | Business edition only. Region of the AWS KMS key. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AWS_SIGNING_ALG` | No | — | Business edition only. Signing algorithm requested from AWS KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_KEY_NAME` | No | — | Business edition only. Key name in Azure Key Vault. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_KEY_VERSION` | No | — | Business edition only. Key version in Azure Key Vault. Unset uses the current version. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_TOKEN` | No | — | Business edition only. Token used against Azure Key Vault. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_VAULT_URL` | No | — | Business edition only. Azure Key Vault URL. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_KEY` | No | — | Business edition only. Fully qualified key version name in Google Cloud KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_TOKEN` | No | — | Business edition only. Token used against Google Cloud KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_TOKEN_FILE` | No | — | Business edition only. Path to the file holding the token used against Google Cloud KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_SIGNER` | No | — | Business edition only. Off-box checkpoint signer to use: which key management backend signs audit checkpoints instead of a local key. Community refuses to run with any value except unset, `on-box` or `ed25519`. |
| `OLIVARES_LICENSE` | No | — | License document itself, inline, for deployments that cannot mount a file. |
| `OLIVARES_LICENSE_PATH` | No | — | Path to the license document on disk. Takes effect before the inline form. |
| `OLIVARES_LICENSE_PUBKEY` | No | — | Public key the engine verifies the license signature against. |
| `OLIVARES_LIVEINGEST_INSPECT_OBSERVED_REFS` | No | — | Set to `1` to make live ingest inspect observed references, which costs more per event. |
| `OLIVARES_LOGIN_ENFORCEMENT` | No | — | Break-Glass-Schalter, kein Dateipfad, für die Login-Durchsetzung (require-SSO und die IP-Allow-List für Logins). Wird von jedem Build beim Start der Engine gelesen; eine Änderung wirkt erst nach einem Neustart. `off`, `0`, `false`, `no` oder `disabled`, in beliebiger Groß- und Kleinschreibung und ohne Rücksicht auf umgebende Leerzeichen, wählt das Break-Glass des Betreibers; nicht gesetzt oder ein beliebiger anderer Wert überlässt die Durchsetzung der über die Konsole gespeicherten Posture. Ein Build, der die Durchsetzungskomponente einbindet, setzt diese Posture dann unabhängig vom gespeicherten Wert nicht mehr durch und protokolliert eine Warnung. Ein Build, der sie nicht einbindet, hält dieselbe bewusste Auswahl fest: Die Engine überspringt die Startverweigerung, die sie sonst vornehmen würde, wenn diese Installation Durchsetzungshistorie und eine konfigurierte Posture hat, und hängt beim Promoten des Knotens ein dauerhaftes Operator-Recovery-Ereignis an. |
| `OLIVARES_LOGIN_TRUSTED_PROXIES` | No | — | Kommagetrennte IPv4/IPv6-Proxy-CIDRs, denen vertraut wird, über X-Forwarded-For die Adresse für die Drosselung der Passwortanmeldung und über X-Forwarded-Host und X-Forwarded-Proto die Adresse anzugeben, an die eine Anfrage ging (Passkey-Relying-Party, Step-up-Standard, Same-Origin-Prüfung, Links). Ein leerer Wert vertraut keinem Proxy: Diese Header werden von jeder anderen Gegenstelle ignoriert. Das Flag --login-trusted-proxies hat Vorrang, auch mit einem ausdrücklich leeren Wert. Ungültige CIDRs oder leere Listeneinträge verhindern den Start. Wird einmal beim Start gelesen; Richtlinien, Sitzungen und Audit verwenden weiterhin die Gegenstelle der Transportverbindung. Die Anfragelimits von 8192 Byte und 64 Einträgen sind in docs/SECURITY-HARDENING.md beschrieben. |
| `OLIVARES_LOG_LEVEL` | No | — | Minimum log level the engine emits: `debug`, `info`, `warn` or `error`. |
| `OLIVARES_MCP_TASK_KILLSWITCH_SWEEP` | No | — | How often a running MCP task is re-checked against the kill switch, as a Go duration. |
| `OLIVARES_METRICS_ALLOWED_CIDRS` | No | — | Comma-separated CIDR ranges allowed to scrape the metrics endpoint. |
| `OLIVARES_METRICS_TOKEN` | No | — | Bearer token the metrics endpoint requires. Unset leaves the endpoint unauthenticated behind whatever the listener exposes. |
| `OLIVARES_MODEL_GATEWAY_CHAT_MODE` | Nein | `disabled` | Aktivierungsmodus für den synchronen, kontrollierten Chat-Versand. Nicht gesetzt oder `disabled` hält ihn ausgeschaltet; `development_precheck` aktiviert ausdrücklich die bestehende nicht atomare Fail-open-Routing-Vorprüfung, keinen verbindlichen Kostenrahmen. Jeder andere Wert verhindert den Start. |
| `OLIVARES_MODEL_GATEWAY_PROFILES_CONFIG` | Nein | — | Pfad zur lokalen JSON-Datei mit unveränderlichen Ausführungsprofilen für das Modell-Gateway. Ist die Variable nicht gesetzt, werden keine Profile geladen; eine nicht lesbare oder ungültige Datei verhindert den Start. |
| `OLIVARES_NHI_ACTUATORS_CONFIG` | No | — | Path to the JSON configuration of the actuators that act on non-human identities. |
| `OLIVARES_NIS2INCIDENT_CONFIG` | No | — | Path to the JSON configuration of NIS2 incident reporting. Read by the Business edition. |
| `OLIVARES_NOTIFY_CONFIG` | No | — | Path to the JSON list of notification destinations. Secret-bearing, so it stays out of the store. |
| `OLIVARES_NOTIFY_DISPATCH_INTERVAL` | No | — | How often queued notifications are dispatched, as a Go duration. `0` disables the pump. |
| `OLIVARES_OIDC_CLIENT_ID` | Yes | — | OIDC client id for this engine. Required when the protocol is `oidc`. |
| `OLIVARES_OIDC_CLIENT_SECRET` | Yes | — | OIDC client secret for this engine. Required when the protocol is `oidc`. |
| `OLIVARES_OIDC_GROUPS_CLAIM` | No | — | ID-token or UserInfo claim carrying group membership. Unset leaves group mapping off. |
| `OLIVARES_OIDC_ISSUER` | Yes | — | OIDC issuer URL. Required when the protocol is `oidc`. |
| `OLIVARES_ONBOARDING_CONFIG` | No | — | Pfad zur JSON-Konfiguration des Assessors für die Onboarding-Readiness. Wird von Builds gelesen, die mit dem Tag `enterprise` kompiliert wurden, und zwar bei jeder Ausführung von `olivares enterprise readiness`, nicht beim Start der Engine. `{}` wählt das Standardprofil. Ist die Variable nicht gesetzt oder ist die Datei nicht lesbar oder nicht parsbar, meldet dieser Befehl, dass die Onboarding-Readiness nicht konfiguriert ist. |
| `OLIVARES_ORCH_CADENCE_INTERVAL` | No | — | How often the orchestration cadence loop runs, as a Go duration. `0` disables it. |
| `OLIVARES_ORCH_DISPATCH_CONFIG` | No | — | Path to the JSON configuration for orchestration dispatch targets. |
| `OLIVARES_ORCH_WORKFLOW_INTERVAL` | No | `15s` | How often the orchestration workflow loop advances waiting runs, as a Go duration. |
| `OLIVARES_ORCH_WORKFLOW_MAX` | No | — | Upper bound on concurrently advancing workflow runs. |
| `OLIVARES_ORCH_WORKFLOW_STEPS_MAX` | No | — | Upper bound on the steps one workflow run may take, which stops a loop from running forever. |
| `OLIVARES_OTA_PUBKEY` | No | — | Public key the engine verifies a downloaded update bundle against. |
| `OLIVARES_OTEL_ENABLED` | No | — | Set to a true value to export traces. Setting an endpoint turns export on as well. |
| `OLIVARES_OTEL_ENDPOINT` | No | — | OTLP endpoint traces are exported to. Falls back to the standard `OTEL_EXPORTER_OTLP_ENDPOINT`. |
| `OLIVARES_OTEL_GENAI_COMPAT` | No | — | Set to a true value to also emit the generative-AI semantic-convention attributes on spans. |
| `OLIVARES_OTEL_INSECURE` | No | — | Set to a true value to export traces over plaintext. Local development only. |
| `OLIVARES_OTEL_PROTOCOL` | No | — | OTLP protocol used for export. Falls back to the standard `OTEL_EXPORTER_OTLP_PROTOCOL`. |
| `OLIVARES_OTEL_PROVIDER_BAGGAGE_ALLOWLIST` | No | `[]` | JSON array of exact HTTP(S) origin, baggage key and non-secret control values allowed through the mounted AnthropicHTTPClient; empty denies baggage. Invalid policy reports a bounded reason once at construction and suppresses baggage without blocking inference. |
| `OLIVARES_OTEL_SAMPLE_RATIO` | No | — | Fraction of traces sampled, between 0 and 1. |
| `OLIVARES_OTEL_SERVICE_NAME` | No | — | Service name reported on exported traces. |
| `OLIVARES_PDF_RENDER_TIMEOUT` | No | `30s` | Maximale Dauer eines einzelnen Chromium-Rendervorgangs für einen PDF-Bericht, als positive Go-Dauer mit Einheit. Das Reporting-Add-on liest den Wert bei jedem Rendervorgang; ein Wert, der keine positive Dauer ist, wird unter Angabe des Variablennamens abgelehnt, bevor Chromium startet. Auf langsamen Hosts erhöhen, wenn ein struktureller Rendervorgang das Standardlimit überschreitet. |
| `OLIVARES_PDP_CEDAR_FILE` | No | — | Business edition only. Path to the Cedar policy file, for the `cedar` decision point. |
| `OLIVARES_PDP_ENGINE` | No | — | Business edition only. External policy decision point to add on top of the native engine: `cedar`, `opa` or `none`. Community refuses serving with `cedar`, `opa` or any other engine value; unset, blank or `none` is valid there. |
| `OLIVARES_PDP_OPA_PATH` | No | — | Business edition only. Decision path queried under the Open Policy Agent endpoint. |
| `OLIVARES_PDP_OPA_TOKEN` | No | — | Business edition only. Bearer token for the Open Policy Agent endpoint. |
| `OLIVARES_PDP_OPA_URL` | No | — | Business edition only. Base URL of the Open Policy Agent endpoint, for the `opa` decision point. |
| `OLIVARES_PIV_CONFIG` | No | — | Path to the JSON configuration for Business Identity & Scale smart-card privileged login. Community refuses serving with this setting; data backup remains available. |
| `OLIVARES_PLUGIN` | No | — | Handshake cookie an out-of-process connector plugin must present. Set by the engine when it launches the plugin, not by the operator. |
| `OLIVARES_POLICY_MAX_STALENESS` | No | — | How stale a cached policy decision may be before it is refused, as a Go duration. |
| `OLIVARES_POLICY_SIGNING_KEY` | No | — | Policy bundle signing key, inline. Prefer the file form. |
| `OLIVARES_POLICY_SIGNING_KEY_FILE` | No | — | Path to the policy bundle signing key. |
| `OLIVARES_POLICY_SIGNING_KEY_WRAPPED_FILE` | No | — | Path to the policy signing key wrapped by a key management service. |
| `OLIVARES_PQC_POSTURE_CONFIG` | No | — | Pfad zur JSON-Konfiguration des Assessors für die Post-Quanten-Posture. Wird von Builds gelesen, die mit dem Tag `enterprise` kompiliert wurden, und zwar bei jeder Ausführung von `olivares enterprise pqc-posture`, nicht beim Start der Engine. `{}` wählt CNSA 2.0 mit dem Zieljahr 2033. Ist die Variable nicht gesetzt oder ist die Datei nicht lesbar oder nicht parsbar, meldet dieser Befehl, dass die PQC-Posture nicht konfiguriert ist. |
| `OLIVARES_PUBLIC_URL` | No | — | The address a browser reaches this console at, as scheme://host[:port]. It is what the startup panel prints and what the WebAuthn relying party is derived from, and it is independent of the listen address. The --public-url flag wins over this variable, and passing that flag empty clears it. Read at start-up only: a change takes a restart. Refused values are reported by field and failure class and are never echoed, and support bundles keep this value redacted. |
| `OLIVARES_RATELIMIT_CONFIG` | No | — | Path to the JSON rate-limit policy the engine applies to its own endpoints. Without it, each person of an organization writes up to 20 requests per second (bursts of 40) and reads up to 50 (bursts of 100), and the people of one organization together up to 1000 writes per second (bursts of 2000) and 2500 reads (bursts of 5000); the policy's tiers `default` and `organization` change them. |
| `OLIVARES_RATELIMIT_STORE` | No | — | Where rate-limit counters live, which decides whether limits are per replica or shared. |
| `OLIVARES_RENDER_INSPECTOR_CONFIG` | No | — | Pfad zur JSON-Policy-Datei des Inspektors für gerenderte MCP-App-Inhalte. Wird nur von Builds gelesen, die mit den Tags `enterprise` und `addon_airs` kompiliert wurden. Ist die Variable nicht gesetzt, bleibt diese Prüfung ausgeschaltet; eine nicht lesbare oder nicht parsbare Datei lässt den Inspektor sämtliche gerenderten Inhalte verweigern, bis die Datei korrigiert und die Engine neu gestartet ist. |
| `OLIVARES_REPORTING_CONFIG` | No | — | Path to the JSON configuration of the reporting add-on. Read by the Business edition. |
| `OLIVARES_REPORTING_SCHEDULE_INTERVAL` | No | — | How often scheduled reports are generated, as a Go duration. |
| `OLIVARES_REPORT_CACHE_DIR` | No | — | Directory where generated report artifacts are cached. |
| `OLIVARES_REPORT_MAIL_DESTINATION` | No | — | Name of the email destination in the notification file that scheduled reports are mailed through, as the schedule's tenant: the destination's tenants list applies. Read only by the Business edition. Without it, or without a declared console address, a schedule refuses recipients. |
| `OLIVARES_RETENTION_GOVERNOR_CONFIG` | No | — | Pfad zur JSON-Konfiguration des Governors für regulatorische Mindestaufbewahrungsfristen. Wird nur von Builds gelesen, die mit den Tags `enterprise` und `addon_reg` kompiliert wurden, und zwar beim Start der Engine. Ist die Variable nicht gesetzt, wird keine Mindestaufbewahrungsfrist erzwungen; eine nicht lesbare oder nicht parsbare Datei setzt die Mindestaufbewahrungsfrist jeder Aufbewahrungsklasse auf 100 Jahre, bis die Datei korrigiert und die Engine neu gestartet ist. |
| `OLIVARES_RETENTION_SWEEP_INTERVAL` | No | — | How often the retention sweep deletes data past its retention window, as a Go duration. Read only by the Business edition; Community runs no sweep and ignores it. |
| `OLIVARES_RTBF_DEPTH_CONFIG` | No | — | Pfad zur JSON-Konfiguration des RTBF-Koordinators für Crypto-Shredding. Wird nur von Builds gelesen, die mit den Tags `enterprise` und `addon_reg` kompiliert wurden, und zwar beim Start der Engine. Ist die Variable nicht gesetzt, bleibt das Crypto-Shredding des Open Core unverändert; eine nicht lesbare oder nicht parsbare Datei blockiert jedes Shredding, bis die Datei korrigiert und die Engine neu gestartet ist. |
| `OLIVARES_SAML_ACS_URL` | Yes | — | Assertion consumer service URL of this service provider, where the identity provider posts the assertion. |
| `OLIVARES_SAML_EMAIL_ATTRIBUTE` | No | — | Assertion attribute carrying the user's email. Unset tries the common attribute names. |
| `OLIVARES_SAML_GROUPS_ATTRIBUTE` | No | — | Multi-valued assertion attribute carrying group membership. Unset leaves group mapping off. |
| `OLIVARES_SAML_IDP_METADATA_URL` | No | — | Identity-provider metadata URL, from which the SAML endpoints and certificate are read. |
| `OLIVARES_SAML_IDP_SSO_URL` | No | — | Identity-provider single sign-on URL, for the path where metadata is not fetched. |
| `OLIVARES_SAML_SP_CERT_PEM` | No | — | Service-provider encryption certificate in PEM, published as the encryption key descriptor. |
| `OLIVARES_SAML_SP_ENTITY_ID` | Yes | — | Entity id this engine presents as the SAML service provider. Required when the protocol is `saml`. |
| `OLIVARES_SAML_SP_KEY_PEM` | No | — | Service-provider encryption private key in PEM, which decrypts encrypted assertions. |
| `OLIVARES_SAML_SP_SIGN_CERT_PEM` | No | — | Service-provider signing certificate in PEM, published as the signing key descriptor. |
| `OLIVARES_SAML_SP_SIGN_KEY_PEM` | No | — | Service-provider signing private key in PEM, which signs authentication requests. |
| `OLIVARES_SANDBOX_RUNTIME_CONFIG` | No | — | Path to the JSON configuration of the sandbox runtime that isolates agent execution. |
| `OLIVARES_SECRETREF_AWS_REGION` | No | — | Region used for AWS Secrets Manager references. Falls back to `AWS_REGION` and `AWS_DEFAULT_REGION`. |
| `OLIVARES_SECRETREF_AZURE_API_VERSION` | No | — | Azure Key Vault API version requested. |
| `OLIVARES_SECRETREF_AZURE_TOKEN` | No | — | Token used against Azure Key Vault. |
| `OLIVARES_SECRETREF_AZURE_VAULT_URL` | No | — | Default Azure Key Vault URL for references that do not name one. |
| `OLIVARES_SECRETREF_GCP_ENDPOINT` | No | — | Endpoint override for Google Secret Manager. |
| `OLIVARES_SECRETREF_GCP_PROJECT` | No | — | Default Google Cloud project for Secret Manager references that do not name one. |
| `OLIVARES_SECRETREF_GCP_TOKEN` | No | — | Token used against Google Secret Manager. |
| `OLIVARES_SECRETREF_INFISICAL_ENV` | No | — | Default Infisical environment for references that do not name one. |
| `OLIVARES_SECRETREF_INFISICAL_TOKEN` | No | — | Token used against Infisical. |
| `OLIVARES_SECRETREF_INFISICAL_URL` | No | — | Base URL of the Infisical server secret references resolve against. |
| `OLIVARES_SECRETREF_INFISICAL_WORKSPACE_ID` | No | — | Default Infisical workspace for references that do not name one. |
| `OLIVARES_SECRETREF_K8S_APISERVER` | No | — | Kubernetes API server secret references resolve against. |
| `OLIVARES_SECRETREF_K8S_CA_FILE` | No | — | Path to the certificate authority bundle used to verify the Kubernetes API. |
| `OLIVARES_SECRETREF_K8S_TOKEN_FILE` | No | — | Path to the service-account token file used against the Kubernetes API. |
| `OLIVARES_SECRETREF_VAULT_ADDR` | No | — | Address of the HashiCorp Vault server secret references resolve against. Falls back to `VAULT_ADDR`. |
| `OLIVARES_SECRETREF_VAULT_NAMESPACE` | No | — | Vault namespace secret references resolve in. Falls back to `VAULT_NAMESPACE`. |
| `OLIVARES_SECRETREF_VAULT_TOKEN` | No | — | Token used against HashiCorp Vault. |
| `OLIVARES_SECRET_STORE_KEY` | No | — | Key that encrypts operator secrets held in the store. |
| `OLIVARES_SERVERTOOL_EGRESS_CONFIG` | No | — | Pfad zur JSON-Grants-Datei des Egress-Gates für Server-Tools von Providern (Websuche, Web-Abruf, Codeausführung) im Inline-Proxy. Wird nur von Builds gelesen, die mit den Tags `enterprise` und `addon_airs` kompiliert wurden. Ist die Variable nicht gesetzt, bleiben diese Tools im reinen Beobachtungsmodus; eine nicht lesbare oder nicht parsbare Datei verweigert jedes erkannte Server-Tool mit Egress, bis die Datei korrigiert und die Engine neu gestartet ist. |
| `OLIVARES_SERVER_URL` | No | — | Base URL of the engine the CLI talks to, when `--server` is not given. |
| `OLIVARES_SESSIONS_AGENT_BOOTSTRAP_LISTEN` | No | — | Lauschadresse des Registrierungsendpunkts der Agenten im Format `host:port`: der Endpunkt mit reinem Server-TLS, an dem sich ein Knotenagent mit einem Einmal-Token registriert, bevor er ein Zertifikat besitzt. Wird beim Start gelesen; ein leerer Wert ist der Standard und bedeutet, dass kein Listener gestartet wird. Der Community-Build liest diese Variable nicht. |
| `OLIVARES_SESSIONS_AGENT_LINK_LISTEN` | No | — | Lauschadresse der Agentenverbindung im Format `host:port`: der Endpunkt mit gegenseitigem TLS, den eine auf diesem Quellbaum basierende Edition für ihre Knotenagenten bereitstellt. Wird beim Start gelesen; ein leerer Wert ist der Standard und bedeutet, dass kein Listener gestartet wird. Der Community-Build liest diese Variable nicht. |
| `OLIVARES_SESSIONS_MANAGED_STOP_ADMISSION_TIMEOUT` | No | `10s` | Maximale Zeit für die Zulassung einer verwalteten Stop-Anfrage, als positive Go-Dauer mit Einheit. Wird beim Start gelesen; ungültige oder nicht positive Werte verhindern den Start. Begrenzt nicht die Dauer der Prozessbeendigung. |
| `OLIVARES_SESSION_BUDGET_AVAILABILITY` | No | — | Whether session budget enforcement is required, and what happens when the budget service cannot answer. |
| `OLIVARES_SESSION_CONTEXT_AVAILABILITY` | No | — | Whether session context governance is required, and what happens when the context service cannot answer. |
| `OLIVARES_SESSION_KILLSWITCH_SWEEP` | No | `15s` | How often an active session is re-checked against the kill switch, as a Go duration. `0` leaves only the check at launch. |
| `OLIVARES_SESSION_PEP_TOKEN_FILE` | No | — | Path to the file holding the token the session enforcement point requires. |
| `OLIVARES_SESSION_PEP_URL` | No | — | Base URL of the policy enforcement point a governed agent session calls before acting. |
| `OLIVARES_SESSION_RUNTIME_BASE_URL` | No | — | Base URL the launched session runtime calls back to. |
| `OLIVARES_SESSION_RUNTIME_CLAUDE_BIN` | No | `claude` | Executable the session runtime launches. |
| `OLIVARES_SESSION_RUNTIME_CODEX_BIN` | No | — | Explicit override selecting the official Codex executable instead of the newest verified managed install or `codex` on the engine's `PATH`. The driver is registered at boot even when unset; launch is refused if no executable resolves. |
| `OLIVARES_SESSION_RUNTIME_GEMINI_BIN` | No | — | Pinned official Gemini CLI executable the session runtime may operate; unset, the Gemini CLI installed on this node is found when a session launches. |
| `OLIVARES_SESSION_RUNTIME_GROK_BIN` | No | — | Explicit override selecting the official Grok executable instead of the newest verified managed install or `grok` on the engine's `PATH`. The driver is registered at boot even when unset; launch is refused if no executable resolves. |
| `OLIVARES_SESSION_RUNTIME_OPENCODE_BIN` | No | — | Explizite Auswahl der offiziellen OpenCode-Programmdatei anstelle der neuesten verifizierten verwalteten Installation oder `opencode` im `PATH` der Engine. Der Treiber wird auch ohne diese Variable beim Start registriert; wird keine Programmdatei gefunden, wird der Sitzungsstart verweigert. |
| `OLIVARES_SESSION_RUNTIME_TOKEN_FILE` | No | — | Path to the file holding the session runtime's credential, refreshed by rotation. |
| `OLIVARES_SESSION_RUNTIME_TOKEN_TTL` | No | `15m` | Lifetime of a minted session runtime credential, as a Go duration. |
| `OLIVARES_SESSION_RUNTIME_WIF` | No | — | Whether the session runtime takes its credential from workload identity federation instead of a token file. |
| `OLIVARES_SESSION_RUNTIME_WIF_RULE` | No | — | Which federation rule the session runtime exchanges its workload identity under. |
| `OLIVARES_SESSION_WORKTREE_BRANCH_PREFIX` | No | `olivares/` | Prefix of the branch a session gets when it is started with a new git worktree; git checks the resulting branch name. |
| `OLIVARES_SESSION_WORKTREE_DIR` | No | — | Directory that holds the git worktrees of sessions started with a new worktree; the default is session-worktrees in the data directory. |
| `OLIVARES_SIEM_FORWARD_INTERVAL` | No | — | How often signed ledger records are forwarded to the configured SIEM, as a Go duration. |
| `OLIVARES_SOURCES_CONFIG` | No | — | Path to the JSON file that wires real observation sources and identity roster providers before the engine starts. |
| `OLIVARES_SSO_PROTOCOL` | No | — | Single sign-on protocol to wire: `oidc` or `saml`. Unset means no federation, and the endpoints report it rather than half-wiring one. |
| `OLIVARES_SSO_SECRET_KEY` | No | — | Key that encrypts the federation client secret and service-provider private keys at rest. |
| `OLIVARES_TARGET_BINDING_KEY` | No | — | Key that binds an orchestration target to this deployment, inline. Prefer the file form. |
| `OLIVARES_TARGET_BINDING_KEY_FILE` | No | — | Path to the orchestration target binding key. |
| `OLIVARES_TENANT` | No | — | Default tenant for CLI commands, when `--tenant` is not given. |
| `OLIVARES_THREATINTEL_CONFIG` | No | — | Path to the JSON configuration of threat-intelligence ingest. Read by the Business edition. |
| `OLIVARES_THREATINTEL_SIGNING_KEY` | No | — | Signing key for threat-intelligence bundles the engine publishes. |
| `OLIVARES_TOKEN` | No | — | API token the CLI authenticates with, when no token flag such as `--token-file` is given. |
| `OLIVARES_TOOL_PIN_CONFIG` | No | — | Pfad zur optionalen JSON-Konfiguration (`require_pin_approval`) des MCP-Tool-Pin-Stores, den mit dem Tag `enterprise` kompilierte Builds unabhängig davon betreiben, ob diese Variable gesetzt ist. Wird beim Start der Engine gelesen. Ist die Variable nicht gesetzt, bleibt es bei Trust on First Use; eine nicht lesbare oder nicht parsbare Datei verlangt für unbekannte Tools die Freigabe durch einen Operator, bis die Datei korrigiert und die Engine neu gestartet ist. |
| `OLIVARES_TOTP_SEED_KEY` | No | — | Base64-kodierter 32-Byte-Schlüssel, der gespeicherte TOTP-Seeds versiegelt. Auf HA-Knoten denselben Schlüssel setzen; wenn er nicht gesetzt ist, erstellt die Engine eine private Datei namens totp-seed.key in ihrem Datenverzeichnis. |
| `OLIVARES_UPDATE_CHANNEL` | No | — | Release channel the update check asks for, such as `stable`. |
| `OLIVARES_UPDATE_ENDPOINT` | No | — | Base URL the update check queries. Unset leaves the update check off. |
| `OLIVARES_UPGRADE_TOKEN` | No | — | Download token `olivares upgrade` presents when fetching a build from a credentialed repository. |
| `OLIVARES_VECTOR_API_KEY` | No | — | API key for the external vector index. |
| `OLIVARES_VECTOR_BACKEND` | No | — | Which vector index backs knowledge search. Unset keeps the in-process index, which is the air-gapped default. |
| `OLIVARES_VECTOR_DIM` | No | — | Vector dimension of the index, which has to match the embeddings model. |
| `OLIVARES_VECTOR_DSN` | No | — | Connection string for the external vector index. |
| `OLIVARES_VECTOR_NAMESPACE` | No | `knowledge_ann` | Table or collection the vector index writes to. |
| `OLIVARES_VECTOR_TIMEOUT` | No | — | Per-request timeout for the vector index, as a Go duration. |
| `OLIVARES_VOICE_CALL_CONFIG` | No | — | Path to the JSON configuration of the inbound voice webhook. |
| `OLIVARES_VOICE_DISPATCH_CONFIG` | No | — | Path to the JSON configuration of outbound voice dispatch. |
| `OLIVARES_WEBAUTHN_ORIGINS` | No | — | Comma-separated origins accepted for WebAuthn ceremonies. |
| `OLIVARES_WEBAUTHN_RPID` | No | — | WebAuthn relying-party id for the privileged-login flow. It has to match the site's registrable domain. |
| `OLIVARES_WEBAUTHN_RP_NAME` | No | — | Display name of the WebAuthn relying party, as shown by the authenticator. |
| `OLIVARES_WIF_BASE_URL` | No | — | Endpoint the workload identity exchange is performed against. |
| `OLIVARES_WIF_REFRESH_SLACK` | No | `60s` | How long before expiry a federated credential is refreshed, as a Go duration. |
| `OLIVARES_WIF_SPIFFE_SOCKET` | No | — | Path to the SPIFFE workload API socket the engine fetches its identity from. |
| `OLIVARES_WIF_TRUST_DOMAIN` | No | — | SPIFFE trust domain accepted for workload identity. |
| `OLIVARES_WORK_OUTBOX_INTERVAL` | No | — | How often the work-kernel outbox is drained, as a Go duration. `0` disables the pump. |
| `OLIVARES_WORK_TOKEN` | No | — | Die eigenen, im Geltungsbereich begrenzten Zugangsdaten der Sitzung für die Arbeit, vom Sitzungsstarter injiziert und von Arbeitsbefehlen gelesen. Betreiber dürfen sie nicht bereitstellen. Ihr Wert wird immer ausgeblendet. |

### Variable families

These prefixes name families whose member variables are built at runtime — the per-provider and per-backend keys the engine composes from a provider name. The concrete members it composes are in the table above.

| Prefix | Required | Default | What it configures |
| --- | --- | --- | --- |
| `OLIVARES_AUDIT_ARCHIVE_` | No | — | Family prefix for the audit archive settings listed above. |
| `OLIVARES_CODEX_HOOK_` | No | — | Family prefix for the Codex hook client and server settings listed above. |
| `OLIVARES_DR_OFFSITE_` | No | — | Family prefix for the offsite replication settings listed above. |
| `OLIVARES_EMBEDDINGS` | No | — | Family stem for the unprefixed embeddings settings, which configure the OpenAI-compatible provider. |
| `OLIVARES_EMBEDDINGS_` | No | — | Family prefix from which the per-provider embeddings keys are built, by appending the provider name and then the setting. |
| `OLIVARES_GROK_HOOK_` | No | — | Family prefix for the Grok Build hook client and server settings listed above. |
| `OLIVARES_HOOK_PEP_` | No | — | Family prefix for the Claude Code hook client and server settings listed above. |
| `OLIVARES_KEY_WRAP` | No | — | Family stem naming the key management backend that wraps signing keys. |
| `OLIVARES_KEY_WRAP_` | No | — | Family prefix from which the per-backend key-wrapping keys are built. |
| `OLIVARES_LEDGER_KMS_` | No | — | Business edition only. Family prefix from which the per-backend ledger signer keys are built. |
| `OLIVARES_OIDC_` | No | — | Family prefix for the OIDC federation settings listed above. |
| `OLIVARES_OTEL_` | No | — | Family prefix for the trace export settings listed above. |
| `OLIVARES_SAML_` | No | — | Family prefix for the SAML federation settings listed above. |
| `OLIVARES_SECRETREF_` | No | — | Family of settings for external secret-reference backends, including token-file references. |
| `OLIVARES_SESSION_RUNTIME_` | No | — | Family prefix for the session runtime settings listed above. |
| `OLIVARES_VECTOR_` | No | — | Family prefix for the vector index settings listed above. |
| `OLIVARES_WIF_` | No | — | Family prefix for the workload identity federation settings listed above. |
| `OLIVARES_WORK_` | No | — | Family prefix for the per-run values the engine passes into a launched work session. |

<!-- END GENERATED olivares-env-reference -->

## Store-Auswahl

Die Engine wählt ihre Store-Engine aus `--engine`.

| Engine | Wann verwenden | Hinweise |
| --- | --- | --- |
| `sqlite` (Default) | Einzelnes Binary, Single Node, air-gapped Installationen. | Pure-Go-eingebetteter Store; null externe Abhängigkeiten. Ohne `--dsn` liegt die Store-Datei im Datenverzeichnis. |
| `postgres` | Multi-Tenant- und Scale-out-Deployments. | Fügt Row-Level-Security-Tenant-Isolation hinzu. Erfordert eine Least-Privilege-Anwendungsrolle. |

SQLite ist der Default und braucht keinen externen Dienst. `postgres` zu wählen entscheidet sich für die Row-Level-Security-Absicherung, die Tenants isoliert: die Engine **weigert sich zu starten** gegen einen Postgres-Superuser oder eine `BYPASSRLS`-Rolle, sofern dieser Schutz nicht ausdrücklich überschrieben wird, da eine solche Rolle die Tenant-Isolations-Absicherung deaktivieren würde. Das Compose-Postgres-Overlay provisioniert beim ersten Init die Least-Privilege-Anwendungsrolle, damit diese Absicherung real ist.

:::tip[Der Default-Store ist absichtlich langweilig]
SQLite ist hier kein Spielzeug-Default. Es ist der air-gap-fähige, abhängigkeitsfreie Store für die Single-Node-Topologie, und es ist der Store, den das Ein-Befehl-Docker-Compose-Deployment ausführt. Wechseln Sie zu Postgres, wenn Sie Multi-Tenant-Isolation oder horizontale Skalierung brauchen, nicht früher. Siehe [Self-Hosting](/de/how-to/self-hosting/) und [die Architektur-Übersicht](/de/explanation/architecture/overview/).
:::

## Audit-Checkpoint-Intervall

Der Audit-Ledger ist append-only, hash-chained und durch Ed25519-signierte Checkpoints verankert. `--checkpoint-interval` steuert, wie oft ein signierter Checkpoint über jede Tenant-Chain geschrieben wird (Default `1h`; `0` deaktiviert das Checkpointing). Ein finaler Shutdown-Checkpoint wird geschrieben, bevor der Store schließt, sodass die Chain sowohl beim sauberen Shutdown als auch im Intervall verankert ist. Der signierte Export- und Weiterleitungspfad wird in Audit an Splunk weiterleiten (Olivares AI Business) behandelt.

## Sichere Defaults

Dies sind die Haltungen, die ganz ohne Konfiguration über `serve` hinaus in Kraft sind. Sie sind die Default-Sicherheitsposition des Produkts, kein optionales Hardening.

| Bereich | Default | Was es bedeutet |
| --- | --- | --- |
| Credentials | Keine ausgeliefert | Es existiert kein Default-Benutzername und kein Default-Passwort. Beim ersten Boot ohne Nutzer prägt die Engine ein single-use Setup-Token und gibt es nur auf Standard-Output aus — nie in die Logs. |
| First-Boot-Setup | Einmaliges Token | Der Administrator erstellt mit diesem Token den ersten Nutzer und meldet sich dann an. Das Token wird einmal angezeigt und ist single-use. |
| Transport | TLS an | HTTP und gRPC liefern standardmäßig über TLS aus; ein selbstsigniertes Zertifikat wird im Datenverzeichnis generiert, wenn keines bereitgestellt wird, und sowohl sein Zertifikatsfingerprint als auch sein `--pin-sha256`-Wert werden protokolliert. |
| Bind-Adresse | Alle Schnittstellen | `--listen` und `--grpc-listen` binden standardmäßig `:8443` und `:8444`. Beschränken Sie die Engine bewusst auf ihren eigenen Host, mit `--listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444`. |
| Klartext-Modus | Aus | `--insecure` ist die einzige Möglichkeit, Klartext auszuliefern, und der gRPC-Pfad schlägt fehl-geschlossen (fail closed) fehl, statt herabzustufen. Nur für localhost-Entwicklung gedacht. |
| Demo-Seeding | Aus | `--seed-demo` ist standardmäßig aus und verweigert jeden Nicht-Loopback-Bind, weil es einen Demo-Administrator mit öffentlichem Passwort prägt. |
| Telemetrie nach Hause | Aus | Die Engine telefoniert nicht nach Hause: Es gibt keinen Telemetrie-zum-Hersteller-Kanal, und im laufenden Betrieb wird nichts als Nebeneffekt gesendet. Ausgehende Verbindungen bestehen zu den Sources, die Sie konfigurieren, sowie zu `olivares upgrade`, wenn Sie es ausführen, und für die Lizenz-Lease eines Servers, der mit einer Engineer- oder Business-Lizenz aktiviert ist. `olivares upgrade` ruft den Update-Kanal auf, sofern `--endpoint` oder `--bundle` nicht woanders hinzeigt. Das ist es, was die [air-gapped Installation](/de/how-to/air-gap-install/) mit null Egress möglich macht. |

:::caution[Standardmäßig erreichbar, absichtlich beschränkt]
Die Default-Binds nehmen Verbindungen auf allen Schnittstellen an: dies ist ein Server, und was ihn schützt, ist TLS an, keine Default-Credentials und ein einmalig verwendbares Setup-Token. Ihn zu beschränken ist die bewusste Betreiberentscheidung — `--listen 127.0.0.1:8443` für das Binary, `OLIVARES_BIND=127.0.0.1` für den Compose-Stack. Paaren Sie niemals einen Nicht-Loopback-Bind mit `--insecure`: die Engine verweigert diese Kombination.
:::

### First Boot, in der Praxis

Bei einer frischen Installation gibt die Engine einen `FIRST-BOOT SETUP`-Block auf Standard-Output aus, der das einmalige Setup-Token enthält. Der Administrator verwendet es, um den ersten Nutzer zu erstellen, und authentifiziert sich dann. Unter Docker Compose wird das Token aus den Container-Logs gelesen:

```sh
docker compose -f deploy/compose/docker-compose.yml up -d
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
# dann https://localhost:8443 öffnen (standardmäßig selbstsigniertes TLS)
```

Der Setup-Endpunkt und der Login-Endpunkt sind Teil des OpenAPI-Vertrags des Produkts; siehe die [API-Referenz](/reference/api/). Das opake Session- und API-Key-Token-Modell dahinter wird in [dem Security-Modell](/de/explanation/security/security-model/) beschrieben.

## Was diese Seite nicht abdeckt

Dies ist die verifizierte, übliche Konfigurationsschnittstelle. Sie zählt **nicht** jedes fortgeschrittene Flag für Multi-Node- und mutual-TLS-Topologien auf — die gehören zu den verteilten und air-gapped Deployments, die in [der Architektur-Übersicht](/de/explanation/architecture/overview/) beschrieben und vollständig in der [CLI-Referenz](/de/reference/cli/) aufgelistet sind. Wo eine Einstellung im Design-Stadium oder topologiespezifisch ist, wird sie dort dokumentiert, statt hier als stabiler Knopf präsentiert zu werden.

Für die Grenzen dessen, was das Produkt beobachtet, und wo die Abdeckung gestuft ist, lesen Sie [Grenzen](/de/start/honesty-and-limits/).
