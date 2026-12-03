---
title: "Erläuterung"
description: "Architektur, Access Map, Sicherheit, Bereitstellung und Lizenzierung von Olivares AI."
---

Hier stehen die Erläuterungen zu Architektur, Sicherheit und Lizenzierung.
Für Anleitungen nutzen Sie das [Tutorial](/de/tutorials/getting-started/single-node/) oder die
[Anleitungen](/de/how-to/connect-claude-code/). Details der Schnittstellen stehen in der
[Referenz](/de/reference/); die Seitentypen erklärt
[So ist die Dokumentation aufgebaut](/de/start/how-the-docs-are-organized/).

:::note[Grenzen]
Manche Fähigkeiten sind teilweise umgesetzt oder geplant. Prüfen Sie jede Seite und die
[Grenzen](/de/start/honesty-and-limits/), bevor Sie sie nutzen.
:::

## Eine modulare Plattform: Engine + Module + Konnektoren

Das Go-Binary `olivares` enthält die Konsole, die vom selben Origin wie die API ausgeliefert wird.
Die Engine stellt Ingestion, einen prozessinternen Event-Bus, das Connector-SDK, die Modul-Laufzeit,
mandantenfähige Speicherung, REST- und gRPC-APIs, Authentifizierung, Autorisierung und das
Append-only-Audit-Ledger bereit. Module nutzen diese Dienste; Connectors versorgen sie über das SDK
und importieren den Kern nicht.

SQLite ist der Standardspeicher für Einzelknoten- und Air-Gap-Betrieb. PostgreSQL ergänzt Row-Level
Security für mandantenfähige Bereitstellungen. NATS ist eine optionale Anbindung des Event-Bus. Die
33 Module sind unterschiedlich weit; die Registry eigener Modelle und das Fine-Tuning sind geplant.

Die [Architekturübersicht](/de/explanation/architecture/overview/) beschreibt die Engine, das
Datenmodell und die Bereitstellungstopologien.

## Die Access Map: read-first, minimal-data, Permitted-vs-Observed

Die R/RW-Access-Map zeigt, welcher Agent welche Ressource liest oder schreibt:

- **Read-first.** Die Map beobachtet über Telemetrie, native Audit-Logs und einen eBPF-Kernel-Backstop:
  Sie liegt außerhalb des Datenpfads, nie darin. Sie leitet keinen Live-Verkehr weiter, fängt ihn
  nicht ab und hält ihn nicht an.
- **Minimal-data.** Sie speichert nur die Beziehung (Agent → Ressource, lesend oder schreibend)
  mit der Signalquelle und einem Konfidenzniveau. Sie speichert keine Nutzdaten, Secrets oder
  personenbezogenen Daten.

Der Permitted-vs-Observed-Diff vergleicht den deklarierten Zugriff mit der beobachteten Aktivität.
Der kooperative Pfad hoher Genauigkeit ist Claude Code über OpenTelemetry plus MCP-Introspektion,
bestätigt durch das native Audit des Speichers (etwa pgAudit, das Lese- und Schreibzugriffe
klassifiziert, oder CloudTrail, das Lesezugriffe auf Objektspeicher zeigt); der nicht kooperative
Backstop ist eBPF im Kernel. MCP-Annotationen gelten gemäß der MCP-Spezifikation als nicht
vertrauenswürdig und werden bestätigt, nie allein geglaubt.

:::caution[Die Abdeckung ist gestuft]
Die Genauigkeit hängt von der Quelle ab. Sie ist sauber für SQL-Datenbanken, Objektspeicher und
Warehouses, verlustbehaftet für Systeme wie Dokument- und Vektordatenbanken und passiv für manche
Speicher nicht erreichbar (etwa Redis, SQLite oder D1). Die Map zeigt ihr Konfidenzniveau, statt
eine Zuordnung zu erfinden, die sie nicht hat.
:::

→ Lesen Sie das [Sicherheitsmodell](/de/explanation/security/security-model/) zur Haltung und das
[Bedrohungsmodell](/de/explanation/security/threat-model/) zu Annahmen und Grenzen.

## Self-hosted und Open-Core

Die Collectors laufen auf der Infrastruktur des Kunden. Die Engine wird als ein Binary bereitgestellt,
mit verteilten Collectors über gRPC und mTLS plus PostgreSQL, oder im Air-Gap mit einer
Offline-Lizenz. Eine verwaltete Variante ist künftige Arbeit.

Engine, Module und Konsole stehen unter AGPL-3.0-only. SDK und Connectors stehen unter Apache-2.0;
die kommerziellen Module sind getrennt.
[Open Core und Lizenzierung](/de/explanation/open-core-and-licensing/) erklärt die Grenze.

## Architekturentscheidungen

## Regulierung

[Nachweise zum EU AI Act](/de/explanation/eu-ai-act-evidence/) beschreibt Laufzeitnachweise für die
technische Dokumentation.
