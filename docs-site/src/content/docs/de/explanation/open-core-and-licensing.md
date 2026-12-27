---
title: Open Core & Lizenzierung
description: >-
  Olivares AI Community ist kostenlos und Open Source unter AGPL-3.0-only. Das SDK, die Connectors
  und die Client-Bibliotheken stehen unter Apache-2.0. Olivares AI Engineer, Business und Enterprise
  sind kommerziell.
---

Olivares AI Community ist kostenlos und Open Source, für beliebig viele Personen. Olivares AI Engineer,
Olivares AI Business und Olivares AI Enterprise ergänzen Fähigkeiten, die eine Lizenz einschaltet. Ihr
Code ist privat und liegt nicht im öffentlichen Repository.

## Was Open Source ist

Jede Quelldatei nennt ihre Lizenz in den ersten Zeilen.

| Ordner | Lizenz | Inhalt |
|---|---|---|
| `cmd/`, `core/` | **AGPL-3.0-only** | Der Server und seine Befehlszeile |
| `modules/` | **AGPL-3.0-only** | Die Module von Community, zum Beispiel Sitzungen, Dateien, Genehmigungen, Dokumente und das Veröffentlichen mit Git |
| `web/` | **AGPL-3.0-only** | Die Konsole |
| `sdk/`, `connectors/`, `clients/` | **Apache-2.0** | Das SDK, die Connectors und die Client-Bibliotheken |
| Nicht im Repository | **Kommerziell** | Die kostenpflichtigen Editionen, geliefert als signierte Programme und Pakete |

## Was die Lizenzen Ihnen erlauben

- **Auf dem eigenen Server betreiben.** Sie können Olivares AI Community nutzen, untersuchen, ändern und
  weitergeben. Wenn Sie es ändern und andere Ihre Version über ein Netzwerk nutzen, verlangt die AGPL,
  dass Sie ihnen Ihren geänderten Quellcode anbieten. Wenn Sie es unverändert betreiben, gilt diese
  Pflicht nicht.
- **Einen Connector schreiben.** Das SDK steht unter Apache-2.0. Sie wählen also die Lizenz Ihres
  Connectors selbst, auch eine private. Ein Connector nutzt das SDK und importiert nie den Code des
  Servers.
- **Ein Produkt darauf bauen, ohne die Pflichten der AGPL.** Schreiben Sie an
  **enterprise@olivares.ai**, um eine kommerzielle Lizenz zu erhalten.

## Was jede Edition kostet

| Edition | Preis | Was Sie bekommen |
|---|---|---|
| Olivares AI Community | Kostenlos | Sitzungen mit den offiziellen KI-Werkzeugen, Dateien, Terminal, Git, Ihre eigenen Genehmigungen, das signierte Protokoll und Backups. Keine Lizenz. |
| Olivares AI Engineer | 19 USD im Monat oder 190 USD im Jahr | Alles aus Community, dazu gemeinsame Schlüssel der Organisation, Skills, Wissen, MCP-Server, Regeln, die Zugriffskarte sowie Nutzung und Limits. Ein gleichzeitig aktiver Server. |
| Olivares AI Business | 99 USD im Monat oder 990 USD im Jahr | Alles aus Engineer, dazu Anmeldung mit der Identität der Organisation, Abteilungen, Budgets, Compliance, Export des Protokolls, Hochverfügbarkeit und die Flotte. Eine juristische Person und ein gleichzeitig aktiver Server. |
| Olivares AI Enterprise | Per Vertrag | Alles aus Business, dazu was der Vertrag nennt, zum Beispiel mehrere Organisationen, mehrere aktive Server, Installation ohne Internetzugang und Langzeitversionen. |

Der Preis gilt pro Server, nie pro Person: Keine Edition begrenzt die Anzahl der Benutzer. Eine Lizenz
ist auf einem Server gleichzeitig aktiv, und Sie können sie
[auf einen anderen Server übertragen](/de/how-to/install-a-license/#die-lizenz-auf-einen-anderen-server-übertragen).

Olivares AI Business enthält vier Familien von Fähigkeiten: **Regulated Operations**,
**AI Runtime Security**, **Compliance Packs** und **Identity & Scale**. Ein Administrator schaltet jede
ein oder aus. Keine wird einzeln verkauft.

Olivares AI Server ist das Installationsabbild, das einen Rechner mit Olivares AI Community einrichtet.

[`docs/editions.md`](https://github.com/olivaresai/olivares/blob/main/docs/editions.md) führt jede
Fähigkeit mit ihrer Edition auf. Die aktuellen Preise stehen auf der
[Preisseite](https://olivares.ai/pricing).

## Was eine Lizenz bewirkt

**Olivares AI Community braucht keine Lizenz und stellt keine Verbindung zu uns her.** Der Code der kostenpflichtigen
Editionen ist nicht enthalten. Wenn Sie eine kostenpflichtige Fähigkeit anfordern, nennt die Antwort die
Edition: Die API antwortet mit `403 edition_required` oder `501 business_required`, und die Befehlszeile
endet mit Code 9. Eine Lizenz fügt diesem Programm keinen Code hinzu:
[Installieren Sie an seiner Stelle das Programm der kostenpflichtigen Editionen](/de/how-to/install-a-license/).
Ihre Daten bleiben, wo sie sind.

**Eine online gekaufte Lizenz braucht eine Aktivierung.** Ihr Server prüft die Lizenz selbst und erneuert
danach etwa alle 12 Stunden bei `licenses.olivares.ai` eine 72-Stunden-Lease. Wenn er diese Adresse
nicht erreicht, arbeiten die kostenpflichtigen Fähigkeiten bis zum Ende der Lease weiter.

**Ein Vertrag für Olivares AI Enterprise kann eine Offline-Lizenz enthalten.** Ein Server mit dieser
Lizenz stellt keine Verbindung zu uns her.

**Wenn eine Lizenz endet, behalten Sie Ihre Daten.** Die kostenpflichtigen Fähigkeiten lehnen neue Arbeit
ab. Community arbeitet weiter, kein Konto wird eingeschränkt oder gelöscht, und Sie können lesen,
exportieren und entfernen, was Sie gespeichert haben.

## Warum dieses Modell

Die AGPL hält das Produkt offen: Wer eine geänderte Version anbietet, muss die Änderung teilen. Apache-2.0
für das SDK und die Connectors erlaubt jedem, ein Werkzeug zu den eigenen Bedingungen anzubinden. Die
kostenpflichtigen Editionen bezahlen die Arbeit.

## Mitwirken

Signieren Sie jeden Commit (DCO), und unterschreiben Sie einmal die Vereinbarung für Mitwirkende (CLA),
bevor Ihre erste Änderung übernommen wird. Die Schritte stehen im
[Leitfaden für Beiträge](https://github.com/olivaresai/olivares/blob/main/.github/CONTRIBUTING.md).

## Verwandt

- [Eine Lizenz installieren](/de/how-to/install-a-license/): aktivieren, zum kostenpflichtigen Programm wechseln und übertragen.
- [Grenzen](/de/start/honesty-and-limits/): was Olivares AI nicht tut.
- [Sicherheitsmodell](/de/explanation/security/security-model/): wie der Server schützt, was er speichert.
