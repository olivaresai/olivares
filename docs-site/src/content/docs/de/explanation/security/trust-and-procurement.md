---
title: Vertrauen & Beschaffung
description: >-
  Was das Sicherheitsteam eines Käufers heute prüfen kann: Zertifizierungsbereitschaft
  (keine Behauptungen), der Umfang eines Penetrationstests, Support, Barrierefreiheit und
  maschinenlesbare Compliance-Nachweise, und was es noch nicht gibt.
---

Diese Seite ist der Einstiegspunkt für Sicherheits-, Compliance- und
Beschaffungsteams, die Olivares AI evaluieren. Im Code wie im Text gilt eine Regel:
**benenne, was gebaut und überprüfbar ist; behaupte niemals eine Attestierung, die nicht
existiert.** In Olivares AI Business meldet das Compliance-Modul eine Anforderung, die nur
durch Design-Nachweise gestützt ist, als `by_design`, niemals als `satisfied`, und jedes
Framework im Katalog trägt einen Hinweis, der sagt, was die Zuordnung nicht belegt.

:::note[Aktueller Stand, keine Überraschungen]
Olivares AI besitzt **keinen SOC-2-Bericht, kein ISO/IEC-27001- oder
-42001-Zertifikat**, hat sich **noch keinem Penetrationstest durch Dritte
unterzogen** und ist **nicht** im CSA STAR Registry gelistet. Für nichts davon gibt es
einen Termin. Was es gibt, ist ein Bereitschaftspaket, das Sie prüfen können: Es ordnet
Anforderungen den Funktionen des Produkts und den Nachweisen zu. FedRAMP/ATO ist für
das selbst gehostete Produkt explizit außerhalb des Geltungsbereichs.
:::

## Das Vertrauenspaket

Das vollständige käuferseitige Paket befindet sich im Repository unter
`docs/trust/`:

- **Zertifizierungsbereitschaft** — Anforderungen von SOC 2 Type II, ISO/IEC 27001:2022
  und ISO/IEC 42001:2023, jeweils mit der Funktion des Produkts und dem Nachweis, der sie
  stützt. Dazu gehört, was ein Auditor zu KI fragt: Protokolle von Prompts und
  Interaktionen, Modellversionen, Lineage und die Liste der LLM-Anbieter. Die Dokumente
  sagen, welche Nachweise eine kostenpflichtige Edition brauchen.
- **Antwortbank für Fragebögen** — Anbieterantworten zu den Domänen des Shared Assessments
  SIG 2026, mit dem Datum ihrer letzten Prüfung. Das Paket enthält auch
  Selbstbewertungen zu den Fragebögen CSA CAIQ v4 und AI-CAIQ.
- **Penetrationstests** — Ein Test durch Dritte wurde noch nicht durchgeführt und ist
  nicht beauftragt, deshalb gibt es keinen Termin. Das Dokument sagt, was ein Test
  abdecken wird und was Kunden erhalten. Für die Befunde gelten dann die in `SECURITY.md`
  veröffentlichten CVE-Behebungsziele.
- **Referenzarchitektur** — Bereitstellungstopologien (Single-Node, HA
  Active-Passive, Multi-Region, air-gapped), Trust Zones, datierte Messungen zur
  Dimensionierung mit Workload-Grenzen, Planungsannahmen, RPO/RTO-Ziele und die
  IdP-/SIEM-/ITSM-/KMS-Integrationsfläche.
- **EU-Beschaffungsartefakte** — eine Vorlage für die technische Dokumentation gemäß
  Anhang IV des EU AI Act, die sagt, welche Nachweise der Server liefert und was Sie
  selbst schreiben, sowie ein klauselweiser Abgleich mit den
  MCC-AI-Mustervertragsklauseln der Kommission (High-Risk- und Light-Varianten).
- **Agent-Safety-Case** — eine vorausschauende, CAE-artige strukturierte
  Argumentationsvorlage mit Restrisiko-Spalten.
- **Single-Vendor-Risiko** — was passiert, wenn der Anbieter verschwindet. Olivares AI
  Community, der AGPL-Build, läuft weiter: Er braucht keinen Lizenzschlüssel und ruft den
  Anbieter nie auf, und Sie können ihn aus dem öffentlichen Quellcode neu bauen. Olivares
  AI Engineer und Olivares AI Business werden separat gebaut und privat verteilt. Eine
  online gekaufte Lizenz erneuert eine 72-Stunden-Lease bei unserem Lizenzdienst. Ohne
  diesen Dienst enden die kostenpflichtigen Funktionen mit der Lease; der Server, die
  Funktionen von Community und Ihre Daten bleiben.

## Was Sie überprüfen können, ohne uns zu vertrauen

Sie betreiben den Server und können diese Punkte deshalb selbst prüfen:

- **Releases:** cosign-Signaturen, SBOM, SLSA-Build-L3-Provenance (SLSA v1.2), OpenVEX — siehe
  [Ein Release verifizieren](/de/how-to/verify-a-release/).
- **Sicherheitskontakt & Offenlegung:** der Meldekanal, die Frist für die koordinierte
  Offenlegung und die CVE-Behebungsziele werden in `SECURITY.md` veröffentlicht und
  maschinenlesbar unter [`/.well-known/security.txt`](https://olivares.ai/.well-known/security.txt)
  (RFC 9116) bekannt gegeben, sodass ein Scanner oder Forscher den Kanal ohne Nachfrage findet.
- **Manipulationsnachweis:** das append-only, hash-chained, pro Ereignis
  signierte Audit-Ledger verifiziert offline — siehe das
  [Sicherheitsmodell](/de/explanation/security/security-model/).
- **Live-Compliance-Nachweise (Olivares AI Business):** Framework-Status, Gap-Analyse,
  versiegelte Nachweispakete (JSON/CSV/OSCAL), Modell-AIBOMs
  (CycloneDX 1.6 / SPDX 3.0.1 AI Profile) und der Regulierungskalender sind API-Antworten,
  die ein Skript lesen kann. Das Produkt führt Termine und Zuordnungen als
  versionsfixierte Daten. Model Cards gehören zu Olivares AI Engineer.
- **Betriebliche Aussagen:** Betriebsziele, abgegrenzte historische Messungen und
  Kundenzusagen sind getrennt zu betrachten. SLO- und RPO/RTO-Ziele sind keine
  gemessenen Baselines; Dimensionierungsmessungen gelten nur für die dokumentierte
  Last und Plattform. Die gemessenen SQLite-Wiederherstellungszeiten qualifizieren
  weder PostgreSQL-Recovery noch einen vollständigen Wiederaufbau mit Schlüsseln,
  Berechtigungen und dem Abgleich externer Auswirkungen. Qualifizierungsstand,
  Herkunft und Grenzen stehen in `deploy/support-matrix.md`,
  `docs/17-PRODUCTION-READINESS-SLO.md` und `docs/SIZING-AND-CAPACITY.md`.

## Support und Barrierefreiheit

- Olivares AI Business beinhaltet E-Mail-Support während der Geschäftszeiten nach bestem
  Bemühen, ohne Reaktionsziel. Olivares AI Enterprise ergänzt unverbindliche Ziele für die
  erste Antwort, die im Vertrag vereinbart werden. Das Support-Modell und der
  Eskalationsweg stehen in `SUPPORT.md` und im
  [aktuellen Angebot](https://olivares.ai/pricing); die Eskalationskette umfasst
  heute eine Person.
- Der Barrierefreiheits-Konformitätsbericht ist eine Selbstbewertung nach
  **VPAT 2.5Rev INT** (WCAG 2.1/2.2 AA + Revised Section 508 + EN 301 549 V3.2.1) unter
  `docs/accessibility/VPAT-olivares-admin.md`. Bisher hat kein Mensch die Konsole mit
  einem Screenreader getestet, und der Bericht sagt das.
- Die Konsole gibt es in 11 Sprachen: Englisch, Spanisch, Deutsch, Französisch,
  Italienisch, Japanisch, Koreanisch, Russisch, Chinesisch, Ukrainisch und
  Portugiesisch. Das Sprachdokument im Vertrauenspaket sagt, welche Übersetzungen noch auf
  eine Prüfung durch Muttersprachler warten.

## Öffentliches Trust Center

Das [Trust Center](https://olivares.ai/trust) auf der Produktwebsite erklärt dieselben
Release-Nachweise auf einer öffentlichen Seite: SLSA-Build-L3-Provenance,
Cosign-Signaturen, die SBOM, OpenVEX-Hinweise und das Verifizierungsskript. Wenn Sie eine
kommerzielle Lizenz haben, zeigt Ihnen auch das
[Kundenportal](https://licenses.olivares.ai/portal) die Prüfschritte für das aktuelle
Release.

## Wie es weitergeht

- [Sicherheitsmodell](/de/explanation/security/security-model/) — wie sich die
  Plattform selbst verteidigt.
- [Bedrohungsmodell](/de/explanation/security/threat-model/) — Angreifer und
  Vertrauensgrenzen.
- [Grenzen](/de/start/honesty-and-limits/) — was heute läuft im
  Vergleich zu dem, was produktweit geplant ist.
- [Trust Center](https://olivares.ai/trust) — öffentliche Lieferkettenverifizierung und Compliance-Status.
