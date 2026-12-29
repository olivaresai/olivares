---
title: Was ist Olivares AI?
description: >-
  Olivares AI ist ein KI-Server für mehrere Personen: die offiziellen KI-Werkzeuge und lokale
  Modelle auf Ihrem Linux-Rechner, im Browser genutzt. Was jede Edition enthält.
---

Olivares AI ist ein KI-Server für mehrere Personen: eine Familie, ein kleines Team oder ein
Unternehmen. Sie installieren ihn einmal auf einem Linux-Rechner, und jede Person arbeitet im Browser
mit Claude Code, Antigravity, OpenCode, Codex oder einem lokalen Modell. Server und Webkonsole sind ein einziges Programm.

Er sendet keine Telemetrie. Sie wählen die Modellanbieter und entscheiden, ob er Protokolle,
Webhooks oder Texte für Embeddings an einen anderen Dienst schickt.

<img class="light:sl-hidden" src="/overview/01-hero-now-dark.webp" alt="Übersicht: was auf Ihre Antwort wartet, was gerade läuft und Ihre Konten.">
<img class="dark:sl-hidden" src="/overview/01-hero-now-light.webp" alt="Übersicht: was auf Ihre Antwort wartet, was gerade läuft und Ihre Konten.">

## Die drei Editionen

In keiner Edition gibt es ein Limit für die Anzahl der Personen. Eine Lizenz ist auf einem Server
gleichzeitig aktiv.

- **Olivares AI Community** ist kostenlos (AGPL-3.0). Es betreibt die offiziellen KI-Werkzeuge auf
  Ihrem eigenen Server und lässt Sie im Browser damit arbeiten: Sessions, Chat, Ihre eigenen
  Provider, ein Terminal, Dateien, Änderungen und Git. Sessions sind durch das Betriebssystem
  abgeschottet, und das signierte Protokoll lässt sich mit `olivares audit verify` prüfen.
- **Olivares AI Engineer** ergänzt, was eine fortgeschrittene Person oder ein kleines Team verwaltet:
  das Cockpit vieler Sessions, die Access Map, Regeln, Skills, Wissen, MCP-Server, Nutzung und
  Limits, Ordner, die Personen freigegeben werden, geteilte Provider und die Secrets, die Ihre
  Agenten verwenden.
- **Olivares AI Business** ergänzt, was ein Unternehmen braucht: Jede Person meldet sich mit der
  Identität der Organisation an und findet, was die IT ihr oder ihrer Abteilung zugewiesen hat, dazu
  Aufsicht über andere Personen, Export und Aufbewahrung des Protokolls, Compliance und die Flotte.
  Seine vier Familien sind Schalter, die ein Administrator umlegt.

Eine Lizenz auf dem Server schaltet Engineer oder Business frei
([Lizenz installieren](/de/how-to/install-a-license/)). Welche Fähigkeit zu welcher Edition gehört,
steht an einer Stelle, in `docs/editions.md` im Repository. Jede Seite dieser Website, die eine
kostenpflichtige Fähigkeit beschreibt, nennt ihre Edition.

Das Cockpit von Olivares AI Engineer zeigt mehrere Sitzungen gleichzeitig:

<img class="light:sl-hidden" src="/overview/02-cockpit-dark.webp" alt="Das Cockpit: mehrere Sitzungen nebeneinander, jede mit ihrem Werkzeug, ihrem Zustand und ihren Kosten.">
<img class="dark:sl-hidden" src="/overview/02-cockpit-light.webp" alt="Das Cockpit: mehrere Sitzungen nebeneinander, jede mit ihrem Werkzeug, ihrem Zustand und ihren Kosten.">

Die Ansicht **Unterhaltungen** zeigt bis zu vier Unterhaltungen nebeneinander, und ein einziges Eingabefeld schreibt an die Sitzung, die Sie auswählen:

<img class="light:sl-hidden" src="/overview/13-cockpit-parallel-dark.webp" alt="Cockpit (Olivares AI Engineer): mehrere Sitzungen nebeneinander, jede mit ihrem eigenen Gespräch.">
<img class="dark:sl-hidden" src="/overview/13-cockpit-parallel-light.webp" alt="Cockpit (Olivares AI Engineer): mehrere Sitzungen nebeneinander, jede mit ihrem eigenen Gespräch.">

Die Führungsübersicht von Olivares AI Business zeigt Kosten, Nutzung, Risiken und Compliance auf einer Seite:

<img class="light:sl-hidden" src="/overview/12-executive-overview-dark.webp" alt="Die Führungsübersicht von Olivares AI Business: Kosten, Nutzung, Risiken und Compliance auf einer Seite.">
<img class="dark:sl-hidden" src="/overview/12-executive-overview-light.webp" alt="Die Führungsübersicht von Olivares AI Business: Kosten, Nutzung, Risiken und Compliance auf einer Seite.">

## Die Access Map (Olivares AI Engineer)

Die Access Map gehört zu Olivares AI Engineer und Olivares AI Business.
Sie ist eine Fähigkeit unter mehreren, nicht das ganze Produkt.

<img class="light:sl-hidden" src="/overview/08-access-map-dark.webp" alt="Die Zugriffskarte eines Ordners: die Personen, ihre Sitzungen und was jede Sitzung liest oder schreibt.">
<img class="dark:sl-hidden" src="/overview/08-access-map-light.webp" alt="Die Zugriffskarte eines Ordners: die Personen, ihre Sitzungen und was jede Sitzung liest oder schreibt.">

Zu diesen Fähigkeiten gehört die **R/RW-Zugriffskarte**. Für jeden Ursprung, den
eine Quelle beobachtet hat (einen Agenten, eine nicht-menschliche Identität, eine
Session), baut sie eine Kante zu jeder Ressource, die dieses Signal als berührt
zeigt, klassifiziert als **read**, **write**, **read-write** oder **unknown**,
und markiert mit:

- **woher das Signal kam** (`SignalSource`) — OpenTelemetry von einem kooperativen
  Agenten, eine Postgres-pgAudit-READ/WRITE-Klassifizierung, ein
  AWS-CloudTrail-Eintrag, ein kernel-level-eBPF/Tetragon-Backstop, eine
  MCP-Annotation (als **untrusted** behandelt und korroboriert, niemals allein
  vertraut), ein deklarierter Policy-Grant oder ein Agent-zu-Agent-Signal (A2A);
  und
- **wie sehr der Attribution zu trauen ist** (`Confidence`) — `attributed`, wenn
  sie fest an eine Pro-Agent-Identität gebunden ist, `approximate`, wenn sie
  abgeleitet ist (ein geteiltes Service-Konto oder ein verlustbehafteter Store).

In ihrem Zentrum steht der Diff: **Permitted vs Observed**. Permitted-Kanten
stammen aus deklarierten Grants; observed-Kanten stammen aus echter Telemetrie und
Audit. Ihr Vergleich deckt *unerwartete Zugriffe* auf (ein Agent, der eine Tabelle
liest, die ihm nie gewährt wurde), *ungenutzte Grants* (eine Berechtigung, die nie
ein Agent genutzt hat) und *reconciliation-pending*-Kanten (ein Zugriff, den das
System noch nicht fest zuschreiben kann).

Das Produkt ist **ehrlich über die Genauigkeit**. Die Abdeckung ist **gestaffelt**:
clean bei Stores mit nativem Audit (SQL, Object Storage, Warehouses), lossy bei
einigen Stores (Dokument/Vektor) und passiv nicht rekonstruierbar bei anderen (z. B.
Redis, SQLite, D1). Wo die Read/Write-Natur nicht bestimmt werden kann, ist der
Modus `unknown` — das Produkt erfindet niemals eine Klassifizierung.

## Was die Module abdecken

Die 33 Module decken Inventar, Sessions, Ressourcenzugriff, Orchestrierung (in Entwicklung), MCP und
Skills, Identität, Deployment, Wissen, Security, Modelle und Provider, Kosten, Evals, Sandboxing,
Red-Teaming, Compliance, Kataloge, Output-Integrationen, Voice und Health ab. Die API gehört in jeder
Edition zur Engine. Manage-as-Code und Executive-Dashboards gehören zu Olivares AI Business, und
mehrere Organisationen in einem Deployment gehören zu Olivares AI Enterprise, einem Vertrag. Es
gibt 135 Integrationen; diese Zahl belegt nicht die Reife jeder einzelnen. Manche Fähigkeiten sind
teilweise umgesetzt, geplant oder erfordern Konfiguration.

Olivares AI Community deckt Sessions und Chat, Provider, Dateien, Änderungen, Git, lokale Benutzer, Backup und
Update sowie das signierte Protokoll ab. Lokale Traces und Metriken, Webhooks und Alerting gehören
zu Olivares AI Engineer. SIEM- und ITSM-Push, Posture-Export, Reporting und Compliance gehören zu
Olivares AI Business.


Siehe den [Modul-Katalog](/de/reference/modules/overview/) für die vollständige Liste und die
[Architektur-Übersicht](/de/explanation/architecture/overview/) dazu, wie die Engine und die Module
zusammenpassen.

## Wie es beobachtet: read-first, minimal-data

Die Access Map beobachtet Logs, OpenTelemetry und eBPF außerhalb des Datenpfads.
Ein Ausfall eines Beobachtungs-Collectors erzeugt eine Sichtbarkeitslücke, ohne
den Agentenverkehr zu sperren. Der Zugriffsgraph speichert Relationen — Ursprung
→ Ressource, read/write, Quelle, Konfidenz, Zeitstempel — niemals Payloads,
SQL-Bodies, Secrets oder PII.

Durchsetzungspunkte arbeiten inline und deny-closed. Verwaltete Claude-Code-Sitzungen
installieren Tool-Aufruf-Hooks, die den Policy Enforcement Point (PEP) der Engine
aufrufen. Die Engine stellt diesen Hook-PEP standardmäßig bereit. Ist er während
eines Engine-Ausfalls oder Neustarts nicht erreichbar, wird jeder geregelte
Tool-Aufruf verweigert. Planen Sie die Engine-Verfügbarkeit entsprechend.
Der Inline-Inferenz-Proxy, das MCP-tools/call-Gate und das A2A-Delegations-Gate
setzen Regeln für den durch sie geleiteten Verkehr durch; Modellaufrufe laufen
standardmäßig nicht durch den Inferenz-Proxy.

Das ist auch der Grund, warum es self-hostbar und air-gap-freundlich ist: Es gibt keine
verpflichtende Telemetrie und standardmäßig keine ausgehenden Aufrufe an den Anbieter. Ihren
Perimeter überschreitet nur, was **Sie** dafür konfigurieren — Aufrufe an Ihre
Modell-APIs, die von Ihnen eingerichteten SIEM-/Webhook-Ausgaben und ein externer
Embedding-Anbieter, falls Sie einen bereitstellen. Olivares AI gehört nicht zu dieser
Liste: Der Anbieter liegt nie im Datenpfad. Er wird nur erreicht, wenn Sie etwas von ihm
anfordern — `olivares upgrade` oder ein Abo-Download kommerzieller Module und ihrer
Updates — nie als Nebeneffekt des Betriebs. Und `olivares upgrade --endpoint` richtet selbst das auf Ihren eigenen Mirror. Das ist ein starkes Argument für
Datenresidenz, DSGVO und air-gapped-Umgebungen.

## Wohin als Nächstes

- **Probieren Sie es aus:** das [Tutorial zur ersten Stunde](/de/tutorials/zero-to-graph/) bootet das
  einzelne Binary, legt den ersten Administrator an und führt eine Session auf einem Ordner aus.
  Sein letzter Abschnitt erreicht den Permitted-vs-Observed-Graphen, der Olivares AI Engineer braucht.
- **Verstehen Sie es:** die [Architektur-Übersicht](/de/explanation/architecture/overview/)
  und das [Security- & Bedrohungsmodell](/de/explanation/security/threat-model/).
- **Betreiben Sie es:** [Self-Hosting](/de/how-to/self-hosting/) und
  [Air-Gapped-Installation](/de/how-to/air-gap-install/).

:::note[Status]
Mehrere Fähigkeiten sind im Design-Stadium oder geplant.
Den Stand finden Sie unter [Grenzen](/de/start/honesty-and-limits/).
:::
