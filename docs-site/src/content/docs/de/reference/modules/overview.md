---
title: "Modulkatalog: Übersicht"
description: >-
  Die 37 auswählbaren Module von Olivares AI — organisiert nach den neun Capability-Bereichen,
  mit der ehrlichen Reife jedes Moduls. Olivares AI integriert, verwaltet und
  sichert KI im Unternehmen, eine Ground Truth: Claude Code, Antigravity, Codex und Grok Build daneben; dies ist
  die Referenz pro Modul.
---

Olivares AI integriert, verwaltet und sichert KI im Unternehmen, eine Ground Truth:
Claude Code, Antigravity, Codex und Grok Build daneben. Es ist eine **modulare Plattform** — eine Engine,
eine Konsole und **37 auswählbare Module** im Katalog (zuzüglich 3 nicht auswählbarer Modul-Deskriptoren über alle Editionen hinweg in `core/modulespec/modules.json`) — die
beobachtet, wo Agenten laufen, regelt, was sie tun dürfen, und (auf einer
wachsenden Teilmenge) auf Ihrer realen Infrastruktur agiert. Jedes Modul (a)
konsumiert normalisierte Events/Daten aus dem Core, (b) deklariert seine
Entitäten im gemeinsamen Datenmodell und (c) stellt seine eigenen
API-Endpunkte und UI-Ansichten bereit — ohne den Core oder andere Module zu
berühren.

Diese 37 auswählbaren Module werden von **33 Modul-Packages** implementiert;
das Governance-Package stellt vier getrennt auswählbare Module bereit. Sie sind nach den **neun Capability-Bereichen** unten organisiert.
Lesen Sie den Status jedes Moduls als **zwei Hälften**: *Govern/Observe*
(katalogisieren, beobachten, gaten, berichten) ist heute gebaut und verdrahtet;
*Actuate* (das Agieren auf realer Infrastruktur — deployen, dispatchen, senden,
durchsetzen, ausführen) fällt in ehrliche Zustände — **live** im Standard-Binary
für eine Teilmenge, **on-demand** für mehrere (das Backend ist gebaut und an
einen Injektionspunkt verdrahtet, bleibt aber deny-closed oder degradiert, bis
ein Operator es per Env-Konfiguration bereitstellt), **PARTIAL**, wo die
Oberfläche gegatet/opt-in ist, und eine deklarierte **deny-closed Naht** für den
Rest. Insbesondere **plant und regelt** deploy Deployments, **wendet** sie aber
**nicht** auf Live-Infrastruktur an, bis ein Executor bereitgestellt ist:
`apply`/`retire` liefern ein klares `503`. Deploy ist eine Olivares AI Business-Funktion; Olivares AI Community antwortet auf jede Deploy-Route mit `501`. Die Tiefe variiert je nach Modul, und
Teile des Produkts befinden sich im Designstadium, wo vermerkt (siehe
[Grenzen](/de/start/honesty-and-limits/)).

Die **access map** (`iii-access-map`) — der Read-/Read-Write-Graph dessen, was
jeder Agent berühren kann und tatsächlich berührt, mit Least-Privilege-Drift =
`Permitted ≠ Observed` — ist **eine der nützlichsten Capabilities unter den 37**,
nicht das gesamte Produkt. Die Breite ist der Punkt: neun Bereiche, eine Engine,
eine Konsole.

## Die 37 auswählbaren Module, nach Capability-Bereich

Jede Zeile verlinkt auf ihre Modulseite (`/reference/modules/<slug>/`). Die
Spalte **Actuate** ist der ehrliche Zustand der agierenden Hälfte; `—` bedeutet,
dass das Modul von Natur aus regelt/beobachtet und keine Actuation-Oberfläche
hat.

### Observe

| Modul | Actuate | Zweck |
|---|---|---|
| [Dokumente](/de/reference/modules/documents/) | local | Lokale Markdown-Konvertierung mit MarkItDown; Originaldateien bleiben erhalten, kein Netzwerkzugriff. |
| [Scanned documents (OCR)](/de/reference/modules/ocr/) | on-demand | Optional Unlimited-OCR 2 backend; local endpoint, off by default. |
| Inventar & Discovery (Olivares AI Engineer) | — | Entdecken und katalogisieren Sie die Agenten, Sessions, MCP-Server, Tools, Modelle und Identitäten, die Konnektoren beobachtet haben. |
| [Live-Betrieb & Sessions](/de/reference/modules/ii-sessions/) | — | Echtzeitzustand jedes Agenten und jeder Session; beherbergt außerdem die geregelte Claude-Code-Session-Runtime. |
| Access- & Resource-Map (R/RW) (Olivares AI Engineer) | — | Worauf jeder Agent zugreift und ob er liest oder schreibt; Least-Privilege-Drift = `Permitted ≠ Observed`. |
| Orchestrierung & A2A (Olivares AI Business) | on-demand | Beobachten und regeln des Live-Delegations-/Kommunikationsgraphen; Dispatch ist on-demand verdrahtet, deny-closed bis bereitgestellt. |
| MCP, Skills & Capabilities (Olivares AI Engineer) | — | Die Tools und Capabilities der Agenten visuell regeln. |
| Health, SLA & Uptime (Olivares AI Engineer) | — | Zuverlässigkeit der Agenten und MCP-Server des Estates; Checks, Incidents, Abhängigkeitskarte. |
| Observability-Read-Model (Olivares AI Engineer) | — | Das Read-Model der Engine über sich selbst: fixierte Interop-Standards, W3C-korrelierte Ledger-/Trace-Sicht, Lieferketten-Attestation. |
| Claude-Code-Adoption (Olivares AI Business) | — | Read-Model der Claude-Code-Adoption/-Produktivität: Sessions, Lines of Code, Commits, PRs, Tool-Accept-Reject, Tokens pro Modell, nach Team/Entwickler/Tag; per Team als Standard, Drill-down pro Entwickler opt-in. Nur-Claude-API-Grenze; trägt nie Kosten. |
| [Live-ingest](/de/reference/modules/live-ingest/) | PARTIAL | In-Process-Produzent detektivischer Events, die ein Connector nicht emittieren kann; env-gegatet, deny-closed, minimal-data. |

### Govern & enforce

| Modul | Actuate | Zweck |
|---|---|---|
| [Identität, Berechtigungen & Governance](/de/reference/modules/vi-governance/) | — | Wer und was was tun darf, granular: Cedar RBAC + Deny-Overlay + scoped Grants, Roster-Abgleich, scoped Admin-/Custom-Rollen, Break-Glass, Kill-Switch. |
| [Identität (`identity`)](/reference/modules/identity/) | — | Schreibgeschützte Workload-Identity-Federation, SSO-, External-Key- und Residency-Posture. |
| Source- & Credential-Scoping (Olivares AI Engineer) | — | Quellen an einen Workspace/eine Agent-Gruppe binden; deny-closed scoped Resolver + scoped Credentials zum Auflösungszeitpunkt. |
| Deployment & Integration (Olivares AI Business) | Olivares AI Business, on-demand (503) | Olivares AI Business-Funktion: Olivares AI Community antwortet mit `501`. Deployments auf reale Infrastruktur planen und regeln; der Executor ist on-demand — live `apply`/`retire` liefern `503`, bis bereitgestellt. |
| [Gesteuerte Git-Veröffentlichung](/de/reference/modules/gitpublish/) | on-demand | Commits übertragen, Pull Requests öffnen und zusammenführen: mit genehmigten Git-Host-Bindungen, aktueller Berechtigung und aufgezeichneten Ergebnissen. |

> **Identität** ist ein separat auswählbares Modul für die schreibgeschützte
> Identitäts-Posture-Konsole. Es teilt das Governance-Package und benötigt
> [Governance](/de/reference/modules/vi-governance/), das Autorisierungsmodell und
> Identitätslebenszyklus verwaltet. Ein gemeinsames Package bedeutet keinen
> gemeinsamen Modulschalter.

### Claude- & Agenten-Ökosystem

| Modul | Actuate | Zweck |
|---|---|---|
| Claude-Code-Managed-Policy (`claude-policy`) (Olivares AI Engineer) | — | Managed-Policy validieren und in Vorschau prüfen; Olivares AI Business veröffentlicht sie flottenweit und prüft Verteilung und beobachteten Drift. |
| [Claude-Agentenbestätigungen (`claude-agents`)](/reference/modules/claude-agents/) | — | Managed-Agent-Thread-Events lesen und ausstehende Tool-Bestätigungen genehmigen oder ablehnen. |
| Skills-Katalog & Zuweisungen (Olivares AI Engineer) | — | Immuanter Skills-Katalog und gepinnte Zuweisungen: anhand ihres Digests validierte Packs unter `/v1/m/skills/packs` installiert, pro Ziel gepinnt, nie an Ort und Stelle editiert. |
| Modell- & Provider-Verwaltung (Olivares AI Engineer) | on-demand (503) | Über den gesamten Modell-/Provider-Stack regeln: Model-Access, Kontextfenster pro Oberfläche, Model-Group-Gate; die Modell-*Ausführung* ist on-demand — `503`, bis ein Inferenz-Credential bereitgestellt ist. |
| Inline-Inferenz-Proxy (Olivares AI Engineer) | PARTIAL | Inferenz-Egress-Konfiguration pro Tenant + DLP für den Inline-`/v1/messages`-PEP-Proxy; die Modulkonfiguration ist live, der Listener ist opt-in, loopback-default, fail-CLOSED. |
| Interner Katalog & Marketplace (Olivares AI Business) | — | Kuratierter Marketplace genehmigter/signierter Agenten, MCP-Server und Skills. |
| Voice- & Realtime-Agenten (Olivares AI Engineer) | on-demand | Konversations-/Realtime-Agenten beobachten und regeln (default-DENY, zweiphasiges HITL); öffnet nie einen Media-Stream; Dispatch on-demand. |

### Sicherheit & Datenschutz

| Modul | Actuate | Zweck |
|---|---|---|
| Sicherheit, Guardrails & Audit (Olivares AI Engineer) | live | Guardrails (PII/Injection/Jailbreak), Anomalien, Incident-Timelines; BYOK/DLP/RTBF/Retention/WORM/Residency leben in dieser Ebene. |
| Aufzeichnung privilegierter Sessions (Olivares AI Business) | live | PAM-konforme Aufzeichnung privilegierter Sessions: hash-verkettete Frames, Maskierung beim Schreiben, ledger-verankert. |
| Daten, Wissen & Kontext (Olivares AI Engineer) | on-demand | Geregelte Datenebene: KBs + RAG, geregeltes Retrieval, Lineage, Prompt-Registry, Agent-Memory; modellgestützte semantische Embeddings sind on-demand. |

### Compliance & Evidenz

| Modul | Actuate | Zweck |
|---|---|---|
| Compliance & Regulatorik (Olivares AI Business) | — | 26 Framework-Kataloge + versiegelte, ledger-abgeleitete Evidenz mit Live-Chain-Verify. |
| SIEM/ITSM-Forwarder (Olivares AI Business) | live | Versendet das versiegelte Ledger + Findings an SIEM-Towers (OCSF 1.8/CEF/LEEF/syslog/OTLP), leader-gegateter Cursor-Walk, at-least-once. |
| Posture-Export (Olivares AI Business) | PARTIAL | Schreibgeschützter Posture-/Inventar-Pull für externe Governance-Werkzeuge (neutrales JSON); beansprucht **keinen** verifizierten Downstream-Push. |
| Reporting (Olivares AI Business) | — | Professionelle PDF-/HTML-Berichte aus den Compliance-, Audit- und FinOps-Daten der Plattform — fünf integrierte Berichtstypen; Auditoren laden ein Dokument herunter, statt JSON zu kopieren. |

### FinOps

| Modul | Actuate | Zweck |
|---|---|---|
| Cost & AI-FinOps (Olivares AI Business) | live | Agierende Budgets, die am Cap verweigern/drosseln, Cost-per-Outcome, Cancellation-Risk; Budget fest an die Identität gebunden. |

### Evals & Safety

| Modul | Actuate | Zweck |
|---|---|---|
| Qualität, Evals & Testing (Olivares AI Engineer) | — | Kalibrierter LLM-Judge + ein blockierendes CI-Regressions-Gate; Offline-Judge → SKIPPED, nie ein stiller Pass. |
| Agent-Sandbox (Olivares AI Engineer) | on-demand | Sichere Umgebung zum Testen von Agenten vor der Produktion; echte OS-Isolation (gVisor/Firecracker) ist on-demand. |
| Red-Teaming & Adversarial Testing (Olivares AI Business) | on-demand | Consent-gegatete Adversarial-Batterie; DEGRADED — nie ein falscher Pass — bis eine Sandbox-Runtime bereitgestellt ist. |

### Plattform & Integrationen

| Modul | Actuate | Zweck |
|---|---|---|
| Output-Integrationen & Benachrichtigungen (Olivares AI Engineer) | live | Benachrichtigungs-Router zu den Systemen, die das Unternehmen bereits betreibt; Dispatch ist live verdrahtet, Ziele vom Operator bereitgestellt. |
| Eventing (Olivares AI Engineer) | live | Externe Subscription-Oberfläche über den Bus: typisierte Subscriptions, durable At-least-once-Delivery, Retry/Backoff, DLQ, Cursor-Replay. |
| [Gespeicherte Konsolenansichten](/de/reference/modules/consoleviews/) | — | Benannte, teilbare Snapshots des Konsolen-View-Zustands (Filter, Zeiträume), serverseitig pro Mandant gespeichert: eine Untersuchung speichern, mit dem Team teilen. Akzeptiert ein größenbegrenztes JSON-Objekt (4096 Bytes) für View-Parameter — keine sensiblen Daten oder Abfrageergebnisse darin speichern. Erstellen/Aktualisieren nur durch den Owner; Mandanten-Admins/-Owner und Superadmins können zum Aufräumen löschen; jede Mutation wird auditiert. |

Spalte **Actuate**: `live` = Actuation ist verdrahtet und live im Standard-Binary,
keine Bereitstellung nötig (z. B. die FinOps-Budgetdurchsetzung verweigert am
Cap, der Benachrichtigungs-Router dispatcht); `on-demand` / `on-demand (503)` =
das Backend ist gebaut und an einen Injektionspunkt verdrahtet, bleibt aber
**deny-closed oder degradiert, bis ein Operator es bereitstellt** per
Env-Konfiguration (deploy, eine Olivares AI Business-Funktion, antwortet in Olivares AI Community mit `501` und mit `503`, bis ein Executor existiert;
Orchestrierungs-/Voice-Dispatch ist deny-closed, bis konfiguriert; Red-Team läuft
DEGRADED, bis eine Sandbox-Runtime bereitgestellt ist; Modell-Ausführung und
semantische Embeddings liefern `503`, bis ein Credential bereitgestellt ist);
`PARTIAL` = die Oberfläche ist real, aber gegatet/opt-in oder beansprucht keinen
verifizierten Downstream (der Inferenz-Proxy-Listener ist opt-in und
loopback-default; live-ingest ist env-gegatet; posture-export ist eine neutrale
schreibgeschützte Projektion); `—` = das Modul regelt/beobachtet von Natur aus
und hat keine Actuation-Oberfläche. Dieser Split ist der ehrliche Vertrag: das
Produkt **beobachtet und regelt heute breit und agiert auf einer wachsenden,
überwiegend bereitstellungs-gegateten Teilmenge** — siehe
[Grenzen](/de/start/honesty-and-limits/). Der auswählbare Katalog stammt aus
`core/modulespec/modules.json`, derselben Quelle wie `olivares modules ls` und
die Liste **Module** der Konsole. `npm run test:modules` prüft jeden
auswählbaren Namensraum auf eine verlinkte Referenzseite und verifiziert die Anzahl.

## Editions-Verfügbarkeitsnaht (nicht zu den 37 auswählbaren Modulen gezählt)

Der Katalog oben umfasst die **37 auswählbaren Module** der gemeinsamen
Modulspezifikation. Zusätzlich registriert Olivares AI Community einen Verfügbarkeitsdeskriptor
unter dem API-Namensraum `session-cockpit`. Er ist keines dieser 37.

- Session-Cockpit (Verfügbarkeit), Olivares AI Engineer. Das Lesen des Cockpits, also
  die eigenen laufenden Sessions einer Person mit ihren Zählern, ist
  `GET /v1/m/sessions/cockpit`. Ein Community-Server verweigert diese Route und jede
  Route des Namensraums `session-cockpit` mit `403 edition_required` und nennt
  Olivares AI Engineer. Der offene Build registriert keinen Handler unter dem Namensraum `session-cockpit`, daher ist das
  Cockpit die obige Route. Jede Session bleibt in jeder Edition lesbar, über
  [Live-Betrieb und Sessions](/de/reference/modules/ii-sessions/) und
  [Claude Code mit Olivares AI ausführen](/de/how-to/run-claude-code-with-olivares/).

## Plattform- & Core-Capabilities (nicht zu den 37 auswählbaren Modulen gezählt)

Dies sind reale, ausgelieferte Capabilities, aber es sind
**Engine-/Core-/Web-Capabilities**, keine separat auswählbaren Module — daher
werden sie nicht zu den 37 gezählt:

- [Eigene API + Manage-as-Code](/de/reference/modules/xix-api-manage-as-code/) —
  **Engine-/Core-Capability.** Die eigene versionierte REST-/gRPC-API der Engine
  plus der Terraform-Provider (Olivares AI Business); verwalten Sie den Server selbst per API und
  IaC. Die API ist in jeder Edition offen.
- [Mandantenfähigkeit & Org-Verwaltung](/de/reference/modules/xx-multi-tenancy/) —
  **Engine-/Core-Capability.** Org-Hierarchie und delegierte Administration, mit
  Postgres-Row-Level-Security-Mandantentrennung. Mehrere Organisationen in einer
  Bereitstellung gehören zu Olivares AI Enterprise, einem Vertrag.
- Executive-Dashboards (Olivares AI Business) —
  **Web-Capability.** Leadership-Konsolenansichten neben der technischen UI.
  (Das Backend für die Berichtserzeugung ist das Modul
  Reporting (Olivares AI Business), das zu den 37 gezählt wird.)
- Modellbetrieb (eigene Modelle) (Olivares AI Engineer) —
  **Capability des Models-Moduls** (über die Zeile von Modul X gezählt, keine
  eigene Zeile): die governte Registry eigener Modelle, Admission signierter
  Modelle, Lineage-Datensätze für Datasets/Fine-Tuning-Jobs, Governance lokaler
  Inferenz-Deployments und AIBOM-/Model-Card-Belege.

**Geplant:** die **Ausführung** von Eigenmodell-Fine-Tuning und lokaler Inferenz
(xxiii-fine-tuning (Olivares AI Engineer)) — die Plattform
governt und erfasst diese Arbeit heute (siehe Modellbetrieb oben), führt aber
selbst kein Training aus und bedient keine Inferenz; die ausführende Hälfte ist
dokumentierte **geplante** Arbeit, **nicht ausgeliefert** und keines der 37.

## Wie Module in der API und im Bus erscheinen

- **REST.** Die [API-Referenz](/reference/api/) rendert die stabile Core-REST-Oberfläche
  aus dem OpenAPI-3.1-Vertrag des Produkts, mit den Modul-Operationen, die in 1.0<!-- release-fixed --> stable sind
  (Session-Runs, Workspaces, Provider, Tool-Installationen, Freigaben und Veröffentlichung).
  Die übrigen Modulrouten (`/v1/m/<ns>/…`) werden separat als **Beta**-Dokument veröffentlicht — in der
  [Modulrouten-Referenz](/reference/api-beta/); ihre feldgenauen Verträge leben in den
  typisierten Schnittstellen des Produkts.
- **Events.** Module reagieren auf den Event-Bus (Olivares AI Engineer): die
  access map konsumiert `edge.observed`, FinOps konsumiert `cost.sampled`, und
  Security konsumiert `finding.reported` und `guardrail.observed`.

## Schichten

Die 37 auswählbaren Module bauen auf Schichten über der Engine auf, neben den oben genannten
Engine-/Core- und Web-Capabilities:

- **Engine (Schicht 0)** — die Capabilities Eigene-API/Manage-as-Code und
  Mandantenfähigkeit (Core, nicht zu den 37 gezählt).
- **Core (Schicht 1)** — inventory, sessions, access-map, models, health,
  observability.
- **Management (Schicht 2)** — capabilities, governance, identity, claude-policy, claude-agents,
  skills, sourcescope, deploy, gitpublish, knowledge.
- **Intelligence (Schicht 3)** — orchestration, security, recording, inference
  proxy, finops, evals, compliance, reporting, siemforward, posture-export, catalog, notify,
  eventing, voice, sandbox, redteam, live-ingest, consoleviews.
- **Web (Schicht 4)** — die UI und die Executive-Dashboards-Capability.

Siehe die [Architektur-Übersicht](/de/explanation/architecture/overview/) dazu,
wie die Engine und diese Schichten zusammengesetzt werden.
