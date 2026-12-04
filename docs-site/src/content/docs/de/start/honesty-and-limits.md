---
title: Grenzen
description: >-
  Was Olivares AI heute leistet, was sich im Design-Stadium oder nach v1 befindet
  und was das Produkt bewusst nicht tut. Keine erfundenen Fähigkeiten.
---

:::note[Olivares AI Business]
Audit-Export (`GET /v1/audit/export`, `olivares audit export`), Baumnachweise (`olivares audit tree verify`, `olivares audit tree prove`), Verzeichnisarchive und die Prüfung externer Archive erfordern Olivares AI Business. Jede Edition behält das signierte Ledger, dessen Lesezugriff, `olivares dr backup` und die Prüfung des eigenen Ledgers (`olivares audit verify`, `GET /v1/audit/verify`); in den anderen Editionen liefern die Business-Routen und -Befehle HTTP 501 oder Exit-Code 9. Audit-Weiterleitung und DDIL-Transfers mit Audit-Segmenten erfordern ebenfalls Olivares AI Business.
:::

Olivares AI verwaltet KI-Werkzeuge, die auf Ihren Hosts laufen. Wenn es überzeichnet, was es abdeckt, vermittelt es ein falsches Sicherheitsgefühl — was schlimmer ist als
gar kein Werkzeug. Deshalb ist diese Seite der explizite Vertrag darüber, **was
heute läuft, was geplant ist und was bewusst außerhalb des Geltungsbereichs liegt.**
Die restliche Dokumentation hält sich daran: Befehle in Tutorials und How-to-Guides
sind so gemeint, dass sie wie geschrieben ausgeführt werden, und wo das Produkt
etwas noch nicht abdeckt, sagt die Seite das, statt es zu suggerieren.

**NATS-Ereigniszustellung:** Die Core-NATS-Brücke und NATS JetStream benötigen Olivares AI Business Identity & Scale. Olivares AI Community stellt Ereignisse innerhalb des Prozesses zu.

## Was heute läuft

- **Das einzelne Binary baut, bootet und führt eine erste Session aus.** Das `olivares`-Binary kompiliert zu einem einzigen statischen Artefakt mit eingebetteter Web-UI. Das [Tutorial zur ersten Stunde](/de/tutorials/zero-to-graph/) führt von einer frischen Installation zum ersten Administrator, einer Session auf einem Ordner und einem verifizierten signierten Protokoll. Sein letzter Abschnitt erreicht die Access Map, die Olivares AI Engineer braucht.
- **Die Ersteinrichtung ist credential-frei.** Eine frische Installation hat
  **keine Standard-Credentials**; die Engine gibt beim ersten Boot ein einmaliges,
  nur einmal verwendbares Setup-Token aus.
- **Offizielle Claude Code-, Antigravity-, Codex-, Grok Build-, OpenCode-, Cursor-CLI- und kuratierte ACP-Registry-CLIs können als Anbieter-Sitzungen laufen.**
  Die Engine registriert diese Treiber beim Start. Beim Sitzungsstart verwendet
  sie die neueste verifizierte verwaltete Installation, danach die CLI im `PATH`
  der Engine. `OLIVARES_SESSION_RUNTIME_CLAUDE_BIN`, `OLIVARES_SESSION_RUNTIME_ANTIGRAVITY_BIN`,
  `OLIVARES_SESSION_RUNTIME_CODEX_BIN`, `OLIVARES_SESSION_RUNTIME_GROK_BIN`
  und `OLIVARES_SESSION_RUNTIME_OPENCODE_BIN` überschreiben diese Auflösung.
  Wird keine Programmdatei gefunden, wird der Start verweigert. Starts laufen über ein
  [Anbieterprofil](/how-to/operate-provider-sessions/).
  Grok Build läuft nur mit seiner eigenen Anmeldung (ein Gerätecode bei `accounts.x.ai`,
  unter **KI-Werkzeuge** weitergereicht), nie mit einem Schlüssel aus **Anbieter**.
- **Die REST-API und das Audit-Ledger sind real.** Die [API-Referenz](/reference/api/)
  wird aus dem eigenen OpenAPI-3.1-Vertrag des Produkts gerendert. Das Audit-Ledger
  ist append-only und hash-chained mit Ed25519-signierten Checkpoints und kann in
  mehreren SIEM-Formaten exportiert werden.
- **Releases sind signiert und verifizierbar.** Signatur, SLSA-Provenienz, SBOM und OpenVEX lassen sich allesamt
  [verifizieren](/de/how-to/verify-a-release/). Schlüssellose Prüfungen nutzen online Sigstore-Trusted-Root-Material, während Air-Gap-Bundles Offline-Verifikation für Offline-Updates bieten. Die aktuelle Version ist **<!-- release -->1.0.0<!-- /release -->**.

## Open Core — was offen ist vs. kommerziell

Das Produkt ist **Open Core**: Das Standard-Binary (AGPL) ist Olivares AI Community, und eine **additive** kommerzielle Linie (Olivares AI Engineer und Olivares AI Business; privater Code, der nicht im öffentlichen Repository liegt) enthält die Fähigkeiten der kostenpflichtigen Editionen. Zwei Grenzen sind für den täglichen Gebrauch relevant, und das offene Build beantwortet sie ehrlich, statt sie vorzutäuschen:

- **SSO ist Olivares AI Business.** Die Konfiguration der Anmeldung über einen Identitätsanbieter der Organisation — **OIDC**
  (Authorization Code + PKCE) oder **SAML 2.0** (signierte Responses, Anti-Replay) — gehört zu Olivares AI Business
  (Identity & Scale); unterhalb von Olivares AI Business beantworten die Konfigurationsrouten mit einer Edition-Ablehnung
  (`403 edition_required`), die Olivares AI Business nennt. Der Community-Build meldet niemanden über SSO an: Eine Anmeldung antwortet `501 sso_not_configured`, auch wenn früher ein Anbieter gespeichert wurde. Ein gespeicherter Identitätsanbieter bleibt lesbar, und ein Administrator kann ihn entfernen. **Mehr als einen aktiven IdP**
  (pro Tenant / nach Domain), die **SSO-Durchsetzung** (SSO-Pflicht / Passwort-Login blockieren) und der
  eingehende **SCIM**-Server gehören ebenfalls zu Olivares AI Business; das Aktivieren eines zweiten aktiven IdP gibt
  `multi_idp_requires_enterprise` zurück — eine explizite Produktgrenze, niemals ein vorgetäuschtes 501.
- **Es gibt kein Benutzerlimit — Konten sind in jeder Edition unbegrenzt.** Olivares AI Community,
  Olivares AI Engineer und Olivares AI Business self-hosted lassen alle unbegrenzt viele
  Benutzerkonten zu, unabhängig vom Lizenzzustand: gültig, abgelaufen oder gar keine.
  Das Limit von drei aktiven Konten, das vor dem 2026-07-27 galt, wurde vollständig
  entfernt (die Seat-Naht bleibt als Kompatibilitäts-No-op im Code und lehnt nichts
  ab), und ein Lizenzablauf begrenzt, deaktiviert oder löscht nie ein Konto. Das
  kommerzielle Modell ist eine laufzeitbasierte Berechtigung für die Module, niemals
  eine Abrechnung pro Sitzplatz.
- **Was Community enthält.** Sessions und Chat, Ihre eigenen Provider, ein Terminal, Dateien, Änderungen und Git, die integrierten Rollen und Deny-Regeln, das versiegelte Audit-Ledger mit `olivares audit verify` und die deny-closed MCP-Prüfungen laufen im offenen Binary. Das Inventar und die R/RW-Access-Map gehören zu Olivares AI Engineer: das offene Build antwortet mit `403 edition_required` und nennt Engineer. FinOps-Budgets und Ausgabenanalyse, Compliance-Frameworks und Berichte, SIEM-Push, aktiv-passives HA-Leader-Routing und der Edge-Collector gehören zu Olivares AI Business. Das offene Build lehnt sie ab und nennt Business: eine API-Route antwortet mit `501`, ein CLI-Befehl endet mit Code 9, und ein Server, der mit gesetztem HA-Leader-Routing-Schalter gestartet wird, startet nicht. Die Edition ist das Build, das Sie betreiben, keine Lizenzprüfung im offenen Binary. Die kommerziellen Fähigkeiten sind neuer Code, der nie im offenen Produkt war, keine daraus entfernten Funktionen; welche Fähigkeit in welcher Edition liegt, steht einmal, in `docs/editions.md` im Repository. Die Lizenzvalidierung im offenen Binary ist **reine Attestierung**: sie aktiviert, deaktiviert oder blockiert nichts, außer dass das Installieren eines Update-Bundles, das nicht die Olivares AI Community-Edition ausweist, eine gültige Lizenz braucht (siehe [Open Core & Lizenzierung](/de/explanation/open-core-and-licensing/)).


## Was sich im Design-Stadium befindet

Die Produkt-Designdokumente sind explizit, dass große
Teile der Plattform sich stellenweise im Design-Stadium befinden, selbst wo die
Engine bereits läuft. Behandeln Sie die Tiefe auf Modulebene als **Work in
Progress**, sofern eine Seite nichts anderes angibt.

- **Die Abdeckung der R/RW-Map ist by design gestaffelt.** Die Genauigkeit hängt
  davon ab, was die Quelle nachweisen kann. Sie ist **sauber** bei Stores mit
  nativem Audit (SQL via pgAudit, Object Storage via CloudTrail, Warehouses/Lakes),
  **verlustbehaftet** bei einigen Stores (Document/Vector) und **passiv nicht
  rekonstruierbar** bei anderen (z. B. Redis, SQLite, D1) — wo sich Lesen vs.
  Schreiben nicht bestimmen lässt, wird die Kante als `unknown` markiert. Die
  Zuordnung ist **firm**, wenn eine Quelle eine Identität pro Agent trägt, und fällt
  auf **`approximate`** zurück, wenn ein gemeinsam genutztes Service-Konto sie
  verbirgt. Das Produkt zeigt dies ehrlich; es erfindet keine Gewissheit.
- **Die kanonischen R/RW-Quellen sind im Standard-`serve` verdrahtet.** Die
  Composition-Root registriert die Observer auf Host-Ebene — `pgaudit`,
  `s3cloudtrail`, `ebpf`, `runtime` und die `mcp`-Introspektionsquelle — neben den
  Warehouse-/Lake-Observern (snowflake/databricks/bigquery/mssql/mongo/redshift/gcs/
  azure-blob/iceberg/openlineage/delta-sharing), alle konfigurierbar über
  `OLIVARES_SOURCES_CONFIG` (die [Connector-Referenz](/de/reference/connectors/) zeigt die Konfiguration jeder Art). Die
  **Dokumentenquellen** der Wissensbasis (gdrive/notion/s3content)
  sind bewusst *keine* Laufzeitquellen — sie werden bei Bedarf durch
  Knowledge-Ingest-Anfragen geladen. Die
  [Connectors-Referenz](/de/reference/connectors/) kennzeichnet jede Art.
- **Der Standard ist ein einzelnes Binary; der verteilte Event-Bus existiert und
  ist über seine Semantik ehrlich.** Der Standard läuft als ein Binary mit einem
  **In-Process**-Event-Bus. Der **Datenpfad vom Remote-Collector zum Core ist gebaut
  und ausgeliefert**: Edge-Collectors führen Source-Connectors lokal aus und pushen
  Beobachtungen über verified-client-cert-mTLS an einen zentralen Core, ohne
  eingehenden Listener (der `collector`-Modus, ein Olivares AI Business-Feature). Der **verteilte Event-Bus** wurde mit
  der Scale-out-Arbeit ausgeliefert: ein Hybrid, der das In-Process-Fan-out
  für die lokale Zustellung beibehält (blockierender Backpressure, kein lokaler
  Verlust) und Events über **NATS** über Knoten hinweg überbrückt, aktiviert durch
  `OLIVARES_BUS_CONFIG` (eine fehlkonfigurierte Bus-Konfiguration **lässt den Boot
  fehlschlagen**, statt den Bus still zu partitionieren). Die knotenübergreifende
  Zustellung ist ehrlich als **at-most-once** dokumentiert — Bridge-Trennungen und
  -Verluste werden in dedizierten Metriken gezählt, niemals still
  ([Monitoring](/de/how-to/monitor-with-prometheus/)).
- **Governte *Aktuierung* hat drei ehrliche Zustände: live, on-demand und Seam.**
  Das Produkt beobachtet und governt heute breit. Eine kleine Menge an Aktuierungen
  ist **live im Standard-Binary** ohne Bereitstellung: FinOps-Budgetdurchsetzung (ein
  durchsetzendes Budget an seinem Limit verweigert die Ausgabe), der
  Benachrichtigungs-Dispatch-Transport (er routet, sobald ein Ziel konfiguriert ist),
  die Security-Detective-Findings/Guardrails und der In-Process-Synthetic-Sandbox-Runner
  (per Konstruktion isoliert). Das Anlegen von Budgets gehört zu Olivares AI Business; Benachrichtigungs-Routing, Security-Findings und die Sandbox gehören zu Olivares AI Engineer. Mehrere weitere sind **on-demand verdrahtet** — das
  Backend ist gebaut und verdrahtet, bleibt aber **deny-closed oder degradiert, bis
  ein Operator es bereitstellt** via Env-Konfiguration: Modul VII (Deploy)
  `apply`/`retire` (nur Olivares AI Business: in Olivares AI Community `501`, sonst ein `503`, bis ein Executor bereitgestellt ist), Modul-IV-Orchestrierung
  *fire* und Modul-XVI-Voice-Dispatch (beide deny-closed, bis ein Dispatcher
  konfiguriert ist), die OS-isolierte Sandbox-/Red-Team-Laufzeit (synthetisch /
  DEGRADED, bis bereitgestellt), modellgestütztes **semantisches** Retrieval (lexikalisch
  und standardmäßig nur öffentlich) und Modell-*Ausführung* in Modul X (`503`, bis ein
  Inferenz-Credential bereitgestellt ist). Was ein **deklarierter, deny-closed Seam**
  ganz ohne Backend bleibt, ist die ruhende Voice-Telemetrie-Sonde (der verteilte
  Event-Bus hat diese Liste verlassen, als die NATS-Bridge ausgeliefert wurde — siehe
  oben). Der [Modulkatalog](/de/reference/modules/overview/) kennzeichnet den
  Govern/Observe- und Actuate-Status jedes Moduls; nichts behauptet zu handeln, wo es
  das nicht tut.
- **Air-Gap gilt für den Server, nicht für Claude-Inferenz.** Der
  Server läuft vollständig self-hosted und kann air-gapped werden (SQLite Single-Node,
  signiertes Offline-Release, Air-Gap-Bundle). **Claude selbst ist nicht
  self-hostbar** — Anthropic veröffentlicht keine Gewichte —, sodass jede
  Claude-*Inferenz* die API von Anthropic erreicht, direkt oder über
  Bedrock/Vertex/Foundry. "Air-gapped" bedeutet hier die *Governance- und
  Beobachtungs*-Plane und dass ihre Daten innerhalb Ihres Perimeters bleiben; es
  bedeutet **nicht**, dass Claude offline läuft. Modelle, die Sie wirklich selbst
  hosten (z. B. via vLLM/Ollama unter Modul XXIII), können air-gapped laufen;
  vermittelte Frontier-Modelle können das nicht.
- **Die meisten Modul-Routen sind ein separater, Beta-Vertrag.** Die Modul-Operationen, die die
  Journeys von 1.0<!-- release-fixed --> nutzen (Session-Runs, Workspaces, Provider, Tool-Installationen, Freigaben und
  Veröffentlichung), sind stable. Die übrigen Modul-Endpunkte (zum
  Beispiel der Access-Map-Graph und der Drift) sind nicht Teil des stabilen
  {{core-paths}}-Pfad-Core-Vertrags; sie werden als separates **Beta**-Dokument veröffentlicht —
  die [Modul-Routen-Referenz](/reference/api-beta/) (ausgeliefert unter
  `/openapi.beta.json`). Beta bedeutet, dass sich die Formen mit Vorankündigung
  ändern können, und der Detailgrad auf Feldebene lebt weiterhin in den typisierten
  Interfaces des Produkts. Die [Core-API-Referenz](/reference/api/) dokumentiert die
  stabile Oberfläche; sie ist nicht die gesamte Produktoberfläche.

## Was das Produkt bewusst **nicht** tut

- **Keine offensiven Funktionen.** Olivares AI ist **kein**
  Command-and-Control-Framework und scannt **nicht** die Credentials anderer Leute.
  Die Access Map ist ein mächtiges Aufklärungswerkzeug *für Verteidiger, um ihr
  eigenes Estate zu governen* — sie anzusehen ist eine privilegierte,
  tenant-scoped, vollständig auditierte Aktion. Diese defensive Linie ist
  beabsichtigt und wird explizit gehalten (siehe
  [Threat Model](/de/explanation/security/threat-model/)).
- **Kein nativer Splunk-S2S-Forwarder.** Das Weiterleiten an Splunk ist eine
  dokumentierte *Posture* — richten Sie einen Universal Forwarder auf eine Datei,
  die der Server anhängt, oder pushen Sie über Splunk HEC — **kein** nativer
  Splunk-zu-Splunk-Emitter. Das Splunk-How-to (Olivares AI Business)
  ist explizit darüber, welcher Stream welcher ist.
- **Keine ausgehenden Webhooks im REST-Vertrag.** Das OpenAPI-Dokument definiert
  keine `webhooks`. Signierte ausgehende Zustellung existiert als interner
  Benachrichtigungs-*Destination-Connector*, und der
  SCIM-Security-Event-Token-Endpunkt ist ein *eingehender* Empfänger — keiner von
  beiden ist ein OpenAPI-Webhook. Siehe [API-Referenz](/reference/api/).
- **Modell-Fine-Tuning (Modul XXIII) ist post-v1.** Sein Fehlen ist eine
  Entscheidung, keine Lücke.

Wenn Sie einen Befehl finden, der sich nicht wie dokumentiert verhält, ist das ein
Bug in den Docs oder im Produkt — bitte melden Sie ihn.
