---
title: EU-AI-Act-Evidenz aus Laufzeitdaten
description: >-
  Was die KI-Verordnung der EU verlangt, welche Aufzeichnungen ein Server mit
  Olivares AI bereits führt, was Sie selbst schreiben und ab wann die Regeln für
  Hochrisiko-Systeme gelten.
---

Die KI-Verordnung der EU (Verordnung (EU) 2024/1689, auch EU AI Act) verlangt Aufzeichnungen: was ein
KI-System getan hat, wer es beaufsichtigt hat und wer es anhalten konnte. Ein Server, der die Werkzeuge
startet und ihre Arbeit aufzeichnet, hat viele davon bereits.

:::caution[Keine Rechtsberatung]
Keine Datei von Olivares AI ist ein Zertifikat. Ihre Pflichten hängen von zwei Fragen an Ihre
Rechtsberatung ab: Ist Ihr System hochriskant, und sind Sie sein Anbieter oder sein Betreiber?
:::

## Was Olivares AI Ihnen gibt

| Artikel | Das Gesetz verlangt | Olivares AI gibt Ihnen | Edition |
|---|---|---|---|
| 4 | Maßnahmen, mit denen Ihr Personal KI besser versteht | Eine Datei mit Ihren Nutzungsbedingungen für KI, wer sie wann angenommen hat, und den Schulungen, die Sie erfasst haben | Business |
| 9 | Ein Risikomanagementsystem | Eine vorgeschlagene Risikostufe für jeden Agenten. Eine Person entscheidet | Business |
| 11 und Anhang IV | Technische Dokumentation | Eine Datei für jedes KI-System. Sie markiert die Abschnitte, die Sie schreiben müssen | Business |
| 12 | Automatische Aufzeichnung von Ereignissen | Das [signierte Protokoll](/de/reference/glossary/#signiertes-protokoll-ledger). `olivares audit verify` zeigt, ob jemand es geändert hat | Jede Edition |
| 14 | Personen, die das System beaufsichtigen und anhalten können | [Genehmigungen](/de/how-to/cookbook/hitl-approvals/) vor einer Aktion und der [Not-Aus](/de/how-to/cookbook/kill-switch-drill/) | Jede Edition |
| 15 | Genauigkeit, Robustheit und Sicherheit | Die Ergebnisse der Tests, mit denen Sie die Antworten eines Modells prüfen (Evals) | Engineer |
| 19 und 26 | Automatische Protokolle, mindestens sechs Monate aufbewahrt | Das signierte Protokoll bleibt auf Ihrem Server, und kein Aufbewahrungsplan löscht es | Jede Edition |
| 72 | Ein Plan, um das System im Einsatz zu beobachten | Sicherheitsbefunde, Alarme und Zugriffe, mit denen niemand gerechnet hat | Engineer |

Jede Edition enthält die vorherigen: Community, Engineer, Business.

## Was Sie selbst schreiben

- Den Zweck des Systems, seinen Entwurf und die Gründe für Ihre Entscheidungen.
- Die Trainingsdaten, ihre Qualität und Verzerrungen sowie die dafür eingesetzte Rechenleistung.
- Den Hinweis an Personen, dass sie mit einer KI sprechen, und die Kennzeichnung von KI-erzeugten
  Inhalten (Artikel 50).
- Die EU-Konformitätserklärung (Artikel 47).

## Ab wann

Die Verordnung (EU) 2026/1744 hat die Regeln für Hochrisiko-Systeme verschoben: auf den
**2. Dezember 2027** für die Systeme in Anhang III und auf den **2. August 2028** für die in Anhang I.
Andere Artikel haben eigene Termine. Olivares AI Business führt sie mit ihrer Quelle unter
**Compliance > Regulatorischer Kalender** auf, und `olivares compliance calendar --framework eu_ai_act`
gibt dieselbe Liste aus.

## Die Dateien abrufen

Dafür brauchen Sie Olivares AI Business.

- **Nachweispaket.** Wählen Sie unter **Compliance > Nachweise** den EU AI Act und exportieren Sie das
  Paket als JSON, CSV oder OSCAL. Das Paket ist versiegelt, eine spätere Änderung fällt also auf.
- **Datei nach Anhang IV.** Senden Sie Ihre eigenen Angaben als JSON an
  `POST /v1/m/compliance/eu-ai-act/annex-iv?system_ref=<system>`. In den Abschnitten, die der Server
  nicht füllen kann, steht `operator_input_required`. Laden Sie die Datei über
  `GET /v1/m/compliance/eu-ai-act/annex-iv/{id}/export` herunter.
- **Datei zur KI-Kompetenz.** `GET /v1/m/compliance/eu-ai-act/literacy/export` liefert sie als JSON oder
  CSV.

Für die beiden letzten hat die Konsole noch keine Seite. Ein Server mit Olivares AI Business beschreibt
diese Routen in `/openapi.beta.json`.

## Wo die Aufzeichnungen liegen

Auf Ihrem eigenen Server, in einer Datenbank, die Sie betreiben. Sie entscheiden, wohin eine Kopie geht.
Was Personen ein Werkzeug fragen, geht an den Hersteller des Modells: [Grenzen](/de/start/honesty-and-limits/) nennt sie.
