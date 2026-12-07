---
title: Open Core & Lizenzierung
description: >-
  Open Core: Olivares AI Community steht unter AGPL-3.0-only, das SDK und die
  Connectors stehen unter Apache-2.0, und die Editionen Olivares AI Engineer und Olivares AI Business sind
  kommerziell. Der AGPL-Build begrenzt niemanden nach
  Anzahl der Personen, enthält aber nicht die Fähigkeiten der kostenpflichtigen Editionen. Was das für Self-Hoster und
  Connector-Autoren bedeutet.
---

Olivares AI ist **Open Core**. Olivares AI Community wird unter der GNU Affero General
Public License veröffentlicht: Sessions und Chat, Ihre eigenen Provider, ein Terminal, Dateien,
Änderungen und Git, mit unbegrenzten Benutzern, lokalen Konten und integrierten Rollen. Olivares AI
Olivares AI Engineer und Olivares AI Business ergänzen Fähigkeiten, die eine Lizenz auf Ihrem Server einschaltet.
Ihre Module liegen im öffentlichen Verzeichnis `modules/`, und die Community-Binary verweigert sie unterhalb ihrer
Edition; der übrige kommerzielle Code liegt nicht im öffentlichen Repository. Olivares AI Business enthält vier
Funktionsfamilien in einem Abonnement. Olivares AI Enterprise deckt vertraglich vereinbarten Umfang ab. Eine
kommerzielle Lizenz bietet die rechtliche Ausnahme vom Copyleft.

## Die Lizenzgrenze

Die Lizenzierung folgt dem Quellbaum. Jede Datei trägt einen SPDX-Header, und die
Grenze wird in CI durchgesetzt (ein Connector darf niemals die Engine importieren):

| Pfad | Lizenz | Was es ist |
|---|---|---|
| `core/` | **AGPL-3.0-only** | die Engine: Ingest, Event-Bus, Datenmodell, Modul-Runtime, API, Authz, Audit |
| `modules/` | **AGPL-3.0-only** | die 33 Modulpakete hinter den 37 auswählbaren Modulen (Inventar, die R/RW-Map, FinOps, Evals, Guardrails, …) |
| `web/` | **AGPL-3.0-only** | die React-Oberfläche |
| `sdk/` | **Apache-2.0** | die Connector-/Modul-Schnittstellen, der gRPC-Kontrakt und die gemeinsamen Typen |
| `connectors/` | **Apache-2.0** | die Connectors (Claude, OpenAI, pgAudit, eBPF, Cloud, Slack, SIEM, …) |
| privates Overlay | **kommerziell** | der kommerzielle Code jenseits der Module von Engineer und Business in `modules/`, als lizenzierte Binaries ausgeliefert und nicht in diesem Repository enthalten (`LicenseRef-Olivares-Commercial`) |

Die Dokumentationsseite, die Sie gerade lesen, ist Teil des AGPL-Produkts. Welche Fähigkeit in welcher Edition liegt, steht nur an einer Stelle, in `docs/editions.md` im Repository; diese Seite wiederholt es nicht.

## Was das für Sie bedeutet

- **Self-Hosting des Produkts (AGPL).** Sie können Olivares AI Community unter der
  AGPL betreiben, untersuchen, modifizieren und weiterverbreiten. Die
  Netzwerknutzungsklausel der AGPL gilt: Wenn Sie anderen eine modifizierte Version
  über ein Netzwerk anbieten, müssen Sie ihnen Ihren modifizierten Quellcode anbieten.
  Beim internen Self-Hosting ist dies selten ein Problem; wenn Sie ein Produkt *auf
  Basis von* Olivares AI ohne diese Verpflichtung bauen möchten, existiert die
  kommerzielle Lizenz genau dafür.
- **Connectors bauen (Apache-2.0).** Das SDK und die Connectors stehen unter
  **Apache-2.0** — permissiv, kein Copyleft. Sie können einen Connector schreiben, ihn
  proprietär halten und ihn ausliefern, wie es Ihnen gefällt. Die architektonische
  Grenze, die dies sicher macht, wird durchgesetzt: ein Apache-2.0-Connector
  **importiert niemals die AGPL-Engine**; er hängt nur vom SDK ab. Das hält das
  Connector-Ökosystem frei von Copyleft-Reibung.
- **Eine kommerzielle Lizenz.** Organisationen, die eine Ausnahme von den
  AGPL-Pflichten benötigen, können **enterprise@olivares.ai** kontaktieren.
  Olivares AI Business enthält die vier unten genannten Funktionsfamilien in einem Abonnement.
  Olivares AI Enterprise-Bedingungen werden vereinbart; die Familien werden nicht separat verkauft.

## Editionen und Preise

Die drei Editionen heißen Olivares AI Community, Olivares AI Engineer und Olivares AI Business.

| Edition | Preis | Umfang |
| --- | --- | --- |
| Olivares AI Community | Kostenlos, AGPL-3.0-only | Unbegrenzte Benutzer; lokale Konten und integrierte Rollen. Keine Lizenz. |
| Olivares AI Engineer | 19 USD/Monat oder 190 USD/Jahr | Unbegrenzte Benutzer; ein gleichzeitig aktiver Server. Alles aus Olivares AI Community und dazu, was eine fortgeschrittene Person oder ein kleines Team verwaltet: das Cockpit, die Access Map, Regeln, Skills, Wissen, MCP-Server, Nutzung und Limits, geteilte Provider und die Secrets der Agenten. |
| Olivares AI Business | 99 USD/Monat oder 990 USD/Jahr | Unbegrenzte Benutzer; eine juristische Person; eine gleichzeitig aktive Instanz. Alles aus Olivares AI Engineer und dazu, was ein Unternehmen braucht: Anmeldung mit der Identität der Organisation, Abteilungen, Aufsicht über andere Personen, Export und Aufbewahrung des Protokolls, Compliance und die Flotte. |

Bei Olivares AI Enterprise vereinbart ein Unternehmen vertraglich, welche Funktionen und Leistungen es über Olivares AI Business hinaus erhält. Der Vertrag kann mehrere juristische Personen, weitere Deployments, Air-Gap-Mirrors, individuelles LTS und begrenzte Upstream-Credentials per OAuth-2.0-Token-Exchange (RFC 8693) umfassen.

Olivares AI Server ist das Installationsabbild, das einen Rechner mit Olivares AI Community einrichtet.

Olivares AI Business enthält **Regulated Operations**, **AI Runtime Security**,
**Compliance Packs** und **Identity & Scale**. Eine Business-Lizenz berechtigt alle vier.
Sie können jede Familie aktivieren oder deaktivieren; keine wird separat verkauft.
Die Business-Module liegen im öffentlichen Verzeichnis `modules/`, und die Community-Binary
verweigert sie unterhalb ihrer Edition; die private Implementierung wird als kommerzielles
Binary außerhalb des öffentlichen Repositorys verteilt.

### Kann ich eine Funktionsfamilie separat kaufen?

Nein. Die vier genannten Familien sind im Olivares AI Business-Abonnement enthalten.
Wählen Sie monatliche oder jährliche Abrechnung unter [Preise](https://olivares.ai/pricing).

### Was gilt, wenn ich mehr als eine gleichzeitig aktive Instanz benötige?

Kontaktieren Sie **enterprise@olivares.ai** für Olivares AI Enterprise. Eine Engineer- oder Business-Lizenz ist
gleichzeitig auf einem Server aktiv; Sie können einen Server im Kundenportal freigeben, um die Lizenz nach Ablauf der laufenden 72-Stunden-Lease des bisherigen Servers auf einen anderen Server zu übertragen (siehe die [Kaufbedingungen](https://olivares.ai/legal/terms-of-purchase)). Olivares AI Enterprise umfasst
mehrere gleichzeitig aktive Instanzen.


## Was offen ist und was kommerziell ist

Das offene Binary ist Olivares AI Community; die kostenpflichtigen Editionen ergänzen Fähigkeiten, die es nicht enthält. Das Cockpit,
die Access Map, das Inventar, Skills, Wissen, Evals und die Sandbox gehören zu Engineer: der offene Build
antwortet mit `403 edition_required` und nennt Olivares AI Engineer, und was Sie gespeichert haben, bleibt lesbar,
soweit die Seite des Moduls das sagt. FinOps-Budgets und Ausgabenanalyse, Compliance-Frameworks und Berichte,
SIEM-Push und aktiv-passives HA-Leader-Routing gehören zu Business: der offene Build lehnt sie ab und nennt Business
(eine API-Route antwortet mit `403 edition_required` oder `501 business_required`, ein CLI-Befehl endet mit Code 9, ein HA-Leader-Routing-Schalter verhindert den
Serverstart). Zwei Grenzen sind besonders hervorzuheben, weil der offene Build sie ehrlich beantwortet, statt sie vorzutäuschen:

- **SSO** — Die Konfiguration der Anmeldung über einen OIDC- oder SAML-2.0-Identitätsanbieter gehört zu
  **Olivares AI Business** (Basislinie); unterhalb von Olivares AI Business antwortet sie mit `403 edition_required`. Der Community-Build meldet niemanden über SSO an (eine Anmeldung antwortet `501 sso_not_configured`); ein früher gespeicherter Identitätsanbieter bleibt lesbar und kann weiterhin entfernt werden.
  Mehrere aktive IdPs (pro Tenant / nach Domain), Gruppenzuordnung beim Login, SSO-Pflicht und der eingehende
  SCIM-Server gehören ebenfalls zu Olivares AI Business; das Aktivieren eines zweiten aktiven IdP gibt
  `multi_idp_requires_enterprise` zurück.
- **Benutzerkonten** — **unbegrenzt in jeder Edition**. Weder der
  Olivares AI Community-Build noch der kommerzielle Build erzwingt ein Sitzlimit:
  kein Lizenzzustand (gültig, abgelaufen, keine) begrenzt, deaktiviert oder löscht je ein Konto.

Siehe [Grenzen](/de/start/honesty-and-limits/) für das vollständige Bild
von offen gegenüber kommerziell.

## Der Lizenzschlüssel beschränkt niemals das offene Produkt

Dies ist wichtig und beabsichtigt: Im offenen (AGPL-)Binary ist die
Lizenzvalidierung **reine Attestierung**. Die Engine erfasst, wer eine Lizenz hält
und welchen Status sie hat; sie **deaktiviert, degradiert oder blockiert niemals**
irgendeine Anfrage, irgendein Modul und den Boot-Vorgang aufgrund einer Lizenzprüfung, und sie
läuft **offline** (eine Ed25519-Signatur, kein Lizenzserver), weshalb das offene
Produkt air-gapped (vom Netz getrennt) funktioniert. Die einzige Stelle, an der die
Lizenz *konsumiert* statt nur angezeigt wird, ist der lizenzierte Build, um die
von der kommerziellen Lizenz abgedeckten Fähigkeiten zu berechtigen: Eine online erworbene Lizenz für Olivares AI Engineer oder Olivares AI Business prüft ihre Ed25519-Signatur lokal, aktiviert den Server online über `licenses.olivares.ai` (einmalig im Kundenportal bestätigt) und erneuert alle 12 Stunden eine 72-Stunden-Lease, während eine Offline-Vertragslizenz für Olivares AI Enterprise keinen Aufruf an den Lizenzdienst sendet. Beides ist niemals eine Prüfung im offenen Binary. Benutzer werden nie
gedeckelt: Konten sind in jeder Edition unbegrenzt. So ist der offene Build von der Lizenz her
nicht gedeckelt; was sich in der lizenzierten Edition unterscheidet, sind die Fähigkeiten, die sie über Community hinaus ausführt,
nicht ein Lizenzschlüssel, der Community-Funktionen innerhalb desselben Binary abschaltet.
Die oben beschriebenen Antworten `403 edition_required` sind keine Lizenzprüfung: Das offene
Binary ist als Olivares AI Community gebaut, das die Funktionen von Olivares AI Engineer und
Olivares AI Business nicht enthält, und eine darauf installierte Lizenz fügt sie nicht hinzu.

## Warum dieses Modell

Die offene Edition leistet, was eine Person braucht, um mit einem
Agenten an einem Ordner zu arbeiten, und keine Edition begrenzt sie nach der Anzahl der Personen. Permissiv-für-alles (MIT/Apache auf dem Core) würde den Core ohne kommerzielle Grundlage verschenken.
Source-available, nicht-OSS-Lizenzen (BSL, SSPL und ähnliche) würden die Open-Source-Adoption abwürgen, die der ganze
Sinn eines erweiterbaren Connector-Ökosystems ist. Das Modell ist also **Open Core**: ein Copyleft-Produkt, das für
sich genommen glaubwürdig ist, ein permissives SDK, das das Connector-Ökosystem reibungslos hält, und kommerzielle Editionen, die
Fähigkeiten ergänzen, die Community nicht enthält, plus eine saubere kommerzielle Ausnahme.

## Mitwirken

Beiträge werden unter den Beitragsbedingungen des Projekts angenommen (das Repository
liefert sowohl ein DCO als auch ein CLA, plus eine Markenrichtlinie). Den aktuellen
Prozess finden Sie im `CONTRIBUTING`-Leitfaden des Repositorys.

## Verwandt

- [Eine Lizenz installieren und zu Olivares AI Business wechseln](/de/how-to/install-a-license/) —
  wohin eine erworbene Lizenz gehört und wie der Olivares AI Community-→-Olivares AI Business-Austausch in-place
  erfolgt. Diese Seite erklärt das Modell; die andere beschreibt die Schritte.
- [Sicherheitsmodell](/de/explanation/security/security-model/) — warum
  attestierungsbasierte Lizenzierung für ein air-gapped Server wichtig ist.
