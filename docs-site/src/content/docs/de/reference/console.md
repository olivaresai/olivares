---
title: Konsolenreferenz — jeder Bildschirm und seine erforderliche Berechtigung
description: >-
  Alle von der Olivares-AI-Konsole veröffentlichten Routen, gruppiert nach den
  Bereichen der Konsole, mit der jeweils erforderlichen RBAC-Berechtigung und
  der Referenzseite, die der Hilfe-Link im Produkt öffnet. Aus dem
  Routeninventar der Konsole generiert.
---

:::note[Edition]
SSO über einen OIDC- oder SAML-Provider, SCIM, Verzeichnisquellen (LDAP, Okta/Entra und Agent-/Workload-IdPs) und der Lebenszyklus verwalteter Identitäten, die das Identitätsinventar füllen, erfordern Olivares AI Business. Das Lesen des Identitätsinventars bleibt in jeder Edition. Access Map und Sicherheitsbefunde gehören zu Olivares AI Engineer und Olivares AI Business. Olivares AI Community behält allgemeinen Source-Ingest, Ressourcenkatalog, lokale Konten, Rollen und Bindungen, Policies und Freigaben. Kostenpflichtige Konsolenbereiche und CLI-Befehle sind ausgeblendet; ihre veröffentlichten API-Routen liefern HTTP `501`. Das Aktivieren eines Moduls fügt seine Olivares AI Business-Implementierung nicht hinzu.
:::

Diese Seite ist die Karte der Konsole. Sie listet **jede von der Anwendung gemountete
Route** — keine Auswahl und nicht nur die Routen, an deren Dokumentation sich jemand
erinnert hat — samt der Berechtigung, die ein Principal zum Öffnen benötigt, und der
weiterführenden Dokumentation.

Die Konsole hat **eine Navigation: die linke Seitenleiste**. Sie listet **Sitzungen**,
**Dateien** und **Werkzeuge**, dann **Mehr**, das darunter **Übersicht**, **Regeln**,
**Nutzung**, **Audit**, **Personen**, **Sicherheit** und **Betrieb** öffnet, und
Einstellungen ganz unten; Edition und Lizenz sind ein Abschnitt der Einstellungen. Mehr ist
anfangs geschlossen, und ein Ort darunter bleibt sichtbar, solange Sie dort sind oder dort
etwas auf Sie wartet (Regeln mit einer offenen Genehmigung). Jeder Bildschirm gehört zu
einem Ort, und die Linkzeile über einem Bildschirm listet die anderen Bildschirme dieses
Orts. Ein Ort erscheint nur, wenn Ihre Berechtigungen mindestens einen seiner Bildschirme
erlauben, und ein Olivares AI Business-Bildschirm nur in der Olivares AI Business-Edition. Die Seitenleiste lässt
sich auf ihre Symbole einklappen und wieder öffnen; auf einem schmalen Bildschirm öffnet sie
sich als Schublade über die Menütaste. Die obere Leiste enthält den Seitentitel, die Suche
(⌘K oder Strg+K), die Benachrichtigungen und das Kontomenü. Die Befehlspalette durchsucht
dieselben Bildschirme mit denselben Berechtigungen. Die früheren
Bereichsverzeichnis-Adressen (`/areas/…`) öffnen den Ort, der ihre Bildschirme jetzt
enthält, und behalten Abfrage und Fragment.

Eine neue Installation listet nur die erste Aufgabe: Übersicht, Sitzungen, KI-Werkzeuge,
Genehmigungen, den Einrichtungsassistenten und Einstellungen. Jeder andere
Bildschirm ist dort eine Vorschau: Adresse, API und CLI funktionieren weiter, und Navigation,
Befehlspalette und Tastenkürzel listen ihn nicht. Eine Installation, die vor dem Upgrade
bestand, listet jeden Bildschirm, den sie bisher gelistet hat, ebenso eine Installation,
deren Administrator ihre Module gewählt hat (ab dem nächsten Start), oder eine, die die
Demo-Daten nutzt.

Die Seite ist **generiert**. Das Verzeichnis stammt aus
`web/src/features/route-census.json`, dem append-only Inventar, das
`registry.route-conservation.test.ts` gegen den gebauten Router prüft. Ein Bildschirm
kann daher nicht hinzugefügt, verschoben oder verloren werden, ohne dass sich diese
Seite mitändert. Name und Kurzbeschreibung jedes Bildschirms sind die **eigenen Strings
der Konsole** aus demselben Übersetzungskatalog, den die Konsole rendert. Was Sie
hier lesen, sehen Sie auch im Produkt. Die Tabellen darunter gruppieren diese Zeilen nach Bereichen, nach Übersicht
und vor Anmeldung, Einrichtung und Konto. Die neun früheren Bereichsverzeichnis-Adressen stehen bei den
Routen, die außerhalb der Feature-Registry gemountet sind; jede leitet jetzt zu ihrem Ort weiter.

:::note[Berechtigungen erzwingt die Engine, nicht diese Tabelle]
Die Spalte `Erforderlich` nennt die Berechtigung, die die Konsole vor dem Anbieten einer
Route anhand der von der Engine gelieferten effektiven Berechtigungen prüft. Die Engine
autorisiert API-Anfragen unabhängig davon, auch Anfragen außerhalb der Konsole.
Ein sichtbarer Eintrag belegt nicht, dass das Modul konfiguriert oder betriebsbereit ist.
Siehe [Rollen und Berechtigungen](/de/reference/modules/vi-governance/).
:::

## So lesen Sie diese Seite

- **Bildschirm** — der Name in der Linkzeile über einem Bildschirm und in der Befehlspalette.
- **Pfad** — die URL unter dem Origin Ihrer Konsole. Sie ist ein veröffentlichter
  Contract: Bookmark, Deep-Link im Runbook und Querverweis aus der Dokumentation
  verwenden alle genau diesen String.
- **Erforderlich** — die RBAC-Berechtigung. `any signed-in user` bedeutet,
  dass jeder authentifizierte Principal die Route öffnen kann; **no sign-in**
  bedeutet, dass sie bereits vor dem Bestehen einer Session bereitgestellt wird.
- **Referenz** — die Seite, die der eigene Hilfe-Link der Konsole für diesen Bildschirm
  öffnet.

Die folgenden Überschriften sind die Registry-Bereiche, nach denen der Routenzensus die
Bildschirme gruppiert: Infrastruktur, KI, Daten & Kontext, Arbeit & Kommunikation, Automatisierung,
Sicherheit & Identität, Auslieferung, Aufsicht, dann System &
Einstellungen.

<!-- BEGIN GENERATED olivares-console-routes: regenerate with `bash scripts/check-guide-docs.sh --write`; do not edit by hand -->

Die Konsole veröffentlicht **74 Routen**. Jede steht mit der erforderlichen
Berechtigung und der vom Hilfe-Link geöffneten Referenzseite in den Tabellen unten.
Ein Bildschirm mit der Markierung Engineer oder Business gehört zu dieser Edition und zu den
Editionen darüber; eine Community-Konsole beantwortet seine Adresse, indem sie die Edition nennt.

### Übersicht

| Bildschirm | Pfad | Funktion | Erforderlich | Referenz |
|---|---|---|---|---|
| Übersicht | `/now` | Estate-Übersicht und Zustand auf einen Blick | any signed-in user | [Dokumentationsstart](/de/) |

### Infrastruktur

| Bildschirm | Pfad | Funktion | Erforderlich | Referenz |
|---|---|---|---|---|
| Ressourcen | `/estate` | Was Sie eingerichtet haben und wie die Teile voneinander abhängen, einschließlich Arbeitseinheiten. | `tenant:admin` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |
| Inventar · **[Engineer](https://olivares.ai/pricing)** | `/inventory` | Agenten, MCP-Server und Modelle, die Konnektoren beobachtet haben, und wann sie zuletzt gesehen wurden. | `inventory:catalog:read` | reference/modules/i-inventory (Olivares AI Engineer) |
| Arbeitsbereich | `/workspace` | Agenten, Sessions, Ressourcen und Aktivität im Scope eines Workspace | `sessions:workspace:read` | [reference/modules/xx-multi-tenancy](/de/reference/modules/xx-multi-tenancy/) |

### KI

| Bildschirm | Pfad | Funktion | Erforderlich | Referenz |
|---|---|---|---|---|
| KI-Werkzeuge | `/agent-tools` | Die Konten sehen, mit denen Sitzungen laufen; Werkzeuge installieren und anmelden nur Bereitstellungsadministratoren | `sessions:account:read` | [how-to/add-a-provider](/de/how-to/add-a-provider/) |
| Sitzungen betreiben | `/agentops` | Sitzungen starten und verfolgen, was jede tut, auch die, die Olivares findet | `sessions:run:read` | [how-to/run-claude-code-with-olivares](/de/how-to/run-claude-code-with-olivares/) |
| Modellbetrieb · **[Engineer](https://olivares.ai/pricing)** | `/model-operations` | Eigene Modelle, Zulassung und Deployments | `models:registry:read` | reference/modules/xxiii-model-operations (Olivares AI Engineer) |
| Modelle · **[Engineer](https://olivares.ai/pricing)** | `/models` | Modelle, Routing und Governance | `models:catalog:read` | reference/modules/x-models (Olivares AI Engineer) |
| Plattformen · **[Engineer](https://olivares.ai/pricing)** | `/platforms` | Plattformoberflächen der Anbieter, Compliance-Matrix und Modelllebenszyklus je Plattform; Referenz, nicht Ihre Server | `models:platforms:read` | reference/modules/x-models (Olivares AI Engineer) |
| Anbieterkonten | `/provider-accounts` | Benannte Anbieterkonten auflisten und ein vorhandenes Anbieterprofil als Konto übernehmen | `sessions:account:read` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |
| Quellenbindungen | `/provider-bindings` | Konfigurierte Quellen mit Anbieterprofilen verknüpfen | `sessions:profile-binding:read` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |
| Anbieterprofile | `/provider-profiles` | Die Anbieter-Home-Verzeichnisse registrieren und verwalten, unter denen Sessions starten, und ihre Konfiguration bei Bedarf auslesen | `sessions:profile:write` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |
| Anbieter | `/providers` | Die API-Schlüssel und Endpunkte registrieren, mit denen Sessions starten; sie testen, wechseln und widerrufen | `sessions:provider:read` | [how-to/add-a-provider](/de/how-to/add-a-provider/) |
| Ratenbegrenzungen · **[Engineer](https://olivares.ai/pricing)** | `/rate-limits` | Inventar der Anthropic-Ratenlimits und ihre Verfügbarkeit (schreibgeschützte Referenz) | `models:ratelimits:read` | reference/modules/x-models (Olivares AI Engineer) |
| Sandbox · **[Engineer](https://olivares.ai/pricing)** | `/sandbox` | Isolierte Agententests und Replay | `sandbox:run:read` | reference/modules/xvii-sandbox (Olivares AI Engineer) |
| Sitzungen | `/sessions` | Sitzungen starten und verfolgen, was jede tut, auch die, die Olivares findet | `sessions:live:read` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |
| Sprache · **[Engineer](https://olivares.ai/pricing)** | `/voice` | Voice- und Realtime-Sessions | `voice:session:read` | reference/modules/xvi-voice (Olivares AI Engineer) |
| Vorlagen · **[Engineer](https://olivares.ai/pricing)** | `/workspace-templates` | Wiederverwendbare Snapshots der Session-Konfiguration: Hooks, Einstellungen, Connectors und Policies. | `sessions:template:read` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |

### Daten & Kontext

| Bildschirm | Pfad | Funktion | Erforderlich | Referenz |
|---|---|---|---|---|
| Agent Artifacts · **[Engineer](https://olivares.ai/pricing)** | `/agent-artifacts` | Skills, MCP-Erweiterungen und Anweisungsdateien: Registry, Posture und Supply-Chain-BOM | `models:registry:read` | reference/modules/xxiii-model-operations (Olivares AI Engineer) |
| Erweiterungen · **[Engineer](https://olivares.ai/pricing)** | `/capabilities` | MCP-Server, Skills und Tools regeln | `capabilities:catalog:read` | reference/modules/v-capabilities (Olivares AI Engineer) |
| Katalog · **[Business](https://olivares.ai/pricing)** | `/catalog` | Kuratierte und genehmigte Agenten und Capabilities | `catalog:entry:read` | reference/modules/xiv-catalog (Olivares AI Business) |
| Wissen · **[Engineer](https://olivares.ai/pricing)** | `/knowledge` | Wissensbasen, RAG und Data Lineage | `knowledge:kb:read` | reference/modules/viii-knowledge (Olivares AI Engineer) |

### Arbeit & Kommunikation

| Bildschirm | Pfad | Funktion | Erforderlich | Referenz |
|---|---|---|---|---|
| Kanäle · **[Engineer](https://olivares.ai/pricing)** | `/communications` | Nachrichten zwischen Personen und Sitzungen und die Kanäle, die sie tragen | `sessions:channel:read` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |
| Kanalverwaltung · **[Engineer](https://olivares.ai/pricing)** | `/communications/administration` | Kanäle und ihren Zugriff verwalten; das erlaubt nie, ihre Nachrichten zu lesen | `sessions:channel:admin` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |
| Übergaben · **[Engineer](https://olivares.ai/pricing)** | `/communications/handoffs` | Arbeit, die andere Ihnen übergeben möchten: lesen, dann annehmen oder ablehnen | `sessions:delivery:read` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |
| Kommunikations-Posteingang · **[Engineer](https://olivares.ai/pricing)** | `/communications/inbox` | An Sie gesendete Nachrichten: jede öffnen und bestätigen | `sessions:delivery:read` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |
| Neuer Kanal · **[Engineer](https://olivares.ai/pricing)** | `/communications/new` | Einen Kanal erstellen und festlegen, wer ihn nutzen darf | `sessions:channel:write` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |
| Protokollbindungen · **[Engineer](https://olivares.ai/pricing)** | `/communications/protocol-bindings` | Agenten mit anderen Agenten und mit MCP-Servern verbinden und sehen, ob jede Verbindung funktioniert | `sessions:protocol-binding:read` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |
| Cockpit · **[Engineer](https://olivares.ai/pricing)** | `/sessions/cockpit` | Ihre laufenden Sitzungen auf einen Blick, zuerst die, die Sie brauchen | `sessions:run:read` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |
| Sitzungszeitpläne · **[Engineer](https://olivares.ai/pricing)** | `/sessions/schedules` | Sitzungen, die in einem Takt im Namen ihres Eigentümers starten, und warum ein Start abgelehnt wurde | `sessions:schedule:read` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |
| Arbeit · **[Engineer](https://olivares.ai/pricing)** | `/work` | Gemeinsame Arbeit: Einheiten, Abhängigkeiten, Abnahme und Entscheidungen | `sessions:work:read` | [reference/modules/ii-sessions](/de/reference/modules/ii-sessions/) |

### Automatisierung

| Bildschirm | Pfad | Funktion | Erforderlich | Referenz |
|---|---|---|---|---|
| Benachrichtigungen · **[Engineer](https://olivares.ai/pricing)** | `/alerting` | Findings an Ziele routen und Zustellungen prüfen | `notify:route:read` | reference/modules/xv-notify (Olivares AI Engineer) |
| Webhooks · **[Engineer](https://olivares.ai/pricing)** | `/eventing` | Ausgehende Webhook-Abonnements, das Protokoll erfasster Ereignisse, Zustellungen und die Dead-Letter-Queue | `eventing:subscription:read` | reference/modules/eventing (Olivares AI Engineer) |

### Sicherheit & Identität

| Bildschirm | Pfad | Funktion | Erforderlich | Referenz |
|---|---|---|---|---|
| Zugriffskarte · **[Engineer](https://olivares.ai/pricing)** | `/access-map` | Was jeder Agent liest und schreibt (R/RW) | `accessmap:graph:read` | reference/modules/iii-access-map (Olivares AI Engineer) |
| Richtlinienexport · **[Business](https://olivares.ai/pricing)** | `/agentcore-export` | Die Projektion der Governance-Regeln dieses Mandanten auf AWS AgentCore als Cedar-Richtlinien planen, prüfen und anwenden; das Planen schreibt nichts | `governance:agentcore-export:admin` | [reference/modules/vi-governance](/de/reference/modules/vi-governance/) |
| Verwaltete Richtlinie · **[Engineer](https://olivares.ai/pricing)** | `/claude-policy` | Verwaltete Policy, Hooks, MCP, Sandbox und Policy-as-Code | `governance:claude-policy:read` | [how-to/connectors/claude-code-hooks-pep](/de/how-to/connectors/claude-code-hooks-pep/) |
| Agentenrisiko | `/agent-risk` | Welche Aktionen jeder Agent ausführen darf, welche Risiken er birgt und welche Entscheidungen dazu getroffen wurden. | `governance:agent-risk:read` | [reference/modules/vi-governance](/de/reference/modules/vi-governance/) |
| Identitäten | `/identities` | Die Identitäten, Gruppen und Agentenzuordnungen hinter jeder Aktion, manuell gepflegt oder aus einem Verzeichnis übernommen. | `governance:identity:read` | [reference/modules/vi-governance](/de/reference/modules/vi-governance/) |
| Personen | `/identity` | SSO, SCIM und die Identitäten, die Ihre Agenten verwenden | `user:read` | [reference/modules/vi-governance](/de/reference/modules/vi-governance/) |
| Inferenz-Proxy · **[Engineer](https://olivares.ai/pricing)** | `/inference-proxy` | Proxy-Gates, Egress-DLP-Regeln und Gerätefreigaben | `inferenceproxy:config:read` | reference/modules/inferenceproxy (Olivares AI Engineer) |
| Not-Aus | `/killswitch` | Notstopp, Wiederherstellung durch zwei Personen und Guardian-Containment | `governance:killswitch:admin` | [how-to/cookbook/kill-switch-drill](/de/how-to/cookbook/kill-switch-drill/) |
| Berechtigungen | `/permissions` | Identität, Rollen und Freigaben | `governance:identity:read` | [reference/modules/vi-governance](/de/reference/modules/vi-governance/) |
| Routine-Richtlinien · **[Engineer](https://olivares.ai/pricing)** | `/routine-policies` | Kadenzuntergrenzen, Parallelitätsobergrenzen, Genehmigungspflichten, Cron-Zulassungslisten und gesperrte Umgebungen für Claude-Code-Routinen | `governance:routine:read` | [reference/modules/vi-governance](/de/reference/modules/vi-governance/) |
| Sicherheit · **[Engineer](https://olivares.ai/pricing)** | `/security` | Guardrails, Forensik und Anomalien | `security:finding:read` | reference/modules/ix-security (Olivares AI Engineer) |

### Auslieferung

| Bildschirm | Pfad | Funktion | Erforderlich | Referenz |
|---|---|---|---|---|
| Git-Veröffentlichung | `/git-publication` | Commits pushen, Pull Requests öffnen und über freigegebene Git-Ziele mergen | `gitpublish:target:read` | [reference/modules/gitpublish](/de/reference/modules/gitpublish/) |

### Aufsicht

| Bildschirm | Pfad | Funktion | Erforderlich | Referenz |
|---|---|---|---|---|
| Adoption · **[Business](https://olivares.ai/pricing)** | `/adoption` | Produktivität, Akzeptanz und Modellmix | `adoption:metrics:read` | reference/modules/claudeadoption (Olivares AI Business) |
| Lieferkette | `/attestation` | Release-Attestierung: SLSA, SBOM, VEX und Scorecard | `observability:attestation:read` | [how-to/verify-a-release](/de/how-to/verify-a-release/) |
| Hauptbuch | `/audit` | Manipulationserkennbares Evidenz-Ledger | `audit:read` | reference/modules/ix-security (Olivares AI Engineer) |
| Übersichten · **[Business](https://olivares.ai/pricing)** | `/dashboards` | Executive-KPIs und Reporting | `tenant:admin` | reference/modules/xxi-executive-dashboards (Olivares AI Business) |
| Bewertungen · **[Engineer](https://olivares.ai/pricing)** | `/evals` | Qualität, Evaluierungen und Regression | `evals:run:read` | reference/modules/xii-evals (Olivares AI Engineer) |
| Zustand · **[Engineer](https://olivares.ai/pricing)** | `/health` | Uptime und SLAs für Agenten und MCP | `health:status:read` | reference/modules/xxii-health (Olivares AI Engineer) |
| Beobachtbarkeit · **[Engineer](https://olivares.ai/pricing)** | `/observability` | Ingestion-Zustand nach Standard und Trace-Drilldown | `health:status:read` | reference/modules/observability (Olivares AI Engineer) |
| Betrieb | `/operations` | Der Host, seine Laufwerke, die laufenden Sitzungen und ihre Nutzung, über 24 Stunden, 7 oder 30 Tage. | `health:read` | [reference/console](/de/reference/console/) |
| Reichweite · **[Engineer](https://olivares.ai/pricing)** | `/reach` | Sehen Sie, welche Ziele jedes Werkzeug erreichen kann und welche auf Genehmigung warten. | `accessmap:graph:read` | reference/modules/iii-access-map (Olivares AI Engineer) |
| Aufbewahrung · **[Business](https://olivares.ai/pricing)** | `/retention` | Wie lange jede Datenklasse aufbewahrt wird, der Lauf, der das umsetzt, und seine versiegelten Zertifikate | `compliance:retention:read` | reference/modules/xiii-compliance (Olivares AI Business) |
| Budgets · **[Business](https://olivares.ai/pricing)** | `/stored-budgets` | Verbrauch gegenüber jedem gespeicherten Limit. Reservierte Kapazität wird auf das Limit angerechnet. | `finops:budget:read` | reference/modules/xi-finops (Olivares AI Business) |
| Nutzung · **[Engineer](https://olivares.ai/pricing)** | `/usage` | Was Sitzungen an den gewählten Tagen verbraucht haben, neben den 5-Stunden- und Wochenlimits jedes Kontos. | `sessions:run:read` | [reference/console](/de/reference/console/) |

### System & Einstellungen

| Bildschirm | Pfad | Funktion | Erforderlich | Referenz |
|---|---|---|---|---|
| API Playground | `/api-playground` | Die API des Servers interaktiv erkunden und testen | `tenant:admin` | [reference/modules/xix-api-manage-as-code](/de/reference/modules/xix-api-manage-as-code/) |
| Sicherungen | `/backups` | Verschlüsselte Server-Backups: erstellen, planen, herunterladen und wiederherstellen | `system:admin` | [how-to/backup-and-restore](/de/how-to/backup-and-restore/) |
| Verwaltung | `/console` | Benutzer, SSO/IdP, Arbeitsbereiche, Agentengruppen, Rollen, Geheimnisse, Konnektoren, API-Schlüssel und die Lizenz dieser Installation | `tenant:admin` | [reference/modules/xx-multi-tenancy](/de/reference/modules/xx-multi-tenancy/) |
| Quellvergleich · **[Engineer](https://olivares.ai/pricing)** | `/console/sources/diff` | Vergleichen Sie eine Basis- und eine Head-Revision eines verbundenen Git-Repositorys, Datei für Datei | `system:admin` | [reference/console](/de/reference/console/) |
| Protokolle | `/logs` | Live-Log-Stream der Engine, nach Level und Modul filterbar, mit Suche und Pause. | `system:admin` | [how-to/troubleshooting](/de/how-to/troubleshooting/) |
| Einrichtung | `/onboarding` | Schrittweise Konfiguration der Bereitstellung | `system:admin` | [start/quickstart](/de/start/quickstart/) |
| Aktualisierungen | `/updates` | Die Version, die diese Engine ausführt, das neueste signierte Release ihres Kanals und eine Aktion zum Installieren | `system:admin` | [how-to/upgrade-and-rollback](/de/how-to/upgrade-and-rollback/) |
| Tresor | `/vault` | Ihre Passwörter, Notizen und Authenticator-Codes | `tenant:read` | [reference/console](/de/reference/console/) |

### Anmeldung, Einrichtung und Konto

Diese Routen werden außerhalb der Feature-Registry gemountet. Die mit **no sign-in**
gekennzeichneten Routen werden bereits vor dem Bestehen einer Session
bereitgestellt. Nur diese Konsolenrouten verhalten sich so.

| Bildschirm | Pfad | Funktion | Erforderlich | Referenz |
|---|---|---|---|---|
| Startseite | `/` | Öffnet deine gespeicherte Startseite oder Sitzungen, wenn du keine gespeichert hast. | any signed-in user | none |
| Einladung annehmen | `/accept-invite` | Ziel eines per E-Mail versendeten Einladungslinks: Der Eingeladene legt ohne vorherige Session ein Passwort fest und tritt dem Workspace bei. | **no sign-in** | none |
| Neues Passwort wählen | `/choose-password` | Hier legt eine Sitzung, die noch ein von einer Administratorin oder einem Administrator vergebenes Passwort hält, zuerst ein eigenes fest; bis dahin lehnt die Engine ihre übrigen Anfragen ab. | **no sign-in** | none |
| Anmelden | `/login` | Seite zur Anmeldung mit Zugangsdaten oder Token für ein bereits bereitgestelltes Konto. | **no sign-in** | none |
| Gerät koppeln | `/pair` | Ziel eines einmaligen Links zur Gerätekopplung: Das neue Gerät meldet sich ohne vorherige Sitzung an. | **no sign-in** | none |
| Einstellungen | `/settings` | Workspace- und Kontoeinstellungen | any signed-in user | none |
| Ersteinrichtung | `/setup` | Einmalige Seite, die eine frische Bereitstellung nutzbar macht: Sie verbraucht das Setup-Token und erstellt das erste Owner-Konto. | **no sign-in** | none |
| Öffentlicher Status | `/status-page` | Komponentenzustand für nicht angemeldete Personen; wird bei geöffneter Seite selbstständig aktualisiert. | **no sign-in** | none |
| Diesem Server vertrauen | `/trust` | Hier lädt eine Person die eigene Zertifizierungsstelle des Servers herunter, vergleicht deren Fingerabdruck und folgt den Schritten für ihr System, ohne vorherige Sitzung. | **no sign-in** | none |

<!-- END GENERATED olivares-console-routes -->

## Was diese Seite nicht erklärt

Sie ist eine Karte, kein Handbuch. Sie nennt vorhandene Bildschirme, ihre Position und
wer sie öffnen darf; sie führt nicht durch eine Aufgabe. Beginnen Sie dafür bei den
[Pfaden nach Rolle](/de/start/paths-by-role/) oder den
[How-to-Anleitungen](/de/how-to/self-hosting/).

Bildschirme, deren Backend deny-closed bleibt, bis ein Betreiber es bereitstellt,
erscheinen hier wie alle anderen — die Route existiert und die Berechtigung ist real.
Welches Modul aktuiert und welches gegatet ist, steht in der
[Modulübersicht](/de/reference/modules/overview/); die Seite
[Grenzen](/de/start/honesty-and-limits/) nennt die allgemeine Regel.
Die Liste eines Bereichsverzeichnisses ist keine Live-Ablesung von Fähigkeit oder
Bereitschaft.
