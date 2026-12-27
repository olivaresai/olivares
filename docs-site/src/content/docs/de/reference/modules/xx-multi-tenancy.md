---
title: "Modul XX — Mandantenfähigkeit & Org-Verwaltung"
description: >-
  Wem die Daten eines Servers gehören, wie der Server sie getrennt hält und was
  Teams innerhalb einer Organisation trennt, nach Edition.
---

Modul XX hält die Daten einer Organisation von den Daten einer anderen getrennt. Diese Trennung ist in
jeder Edition enthalten. Ein Server hat eine Organisation; mehrere Organisationen auf einem Server
gehören zu Olivares AI Enterprise.

## Die Organisation

Die Einrichtung des Servers legt die Organisation an. Personen, Arbeitsbereiche, Ordner, Sitzungen,
Anbieter und das signierte Protokoll gehören zu ihr. In den anderen Editionen lehnt der Server eine
zweite Organisation ab und nennt Olivares AI Enterprise.

## Teams innerhalb der Organisation

| Was Sie trennen | Womit | Ab |
|---|---|---|
| Was eine Person darf | Die eingebauten Rollen: Betrachter, Entwickler, Administrator und Eigentümer | Olivares AI Community |
| Die Dateien eines Projekts | Arbeitsbereiche und Ordner, die alle Personen des Servers teilen | Olivares AI Community |
| Einen Ordner für eine Person | Ein Ordner, der dieser Person zugewiesen ist, zum Lesen oder zum Arbeiten | Olivares AI Engineer |
| Eine Person, die nur ihre eigenen Ordner braucht | Die Rolle Mitglied: Sitzungen und der Dateibrowser in den Ordnern, die der Person zugewiesen sind, ohne Terminal, ohne Git und ohne Daten der ganzen Organisation | Olivares AI Business |
| Ein Team oder eine Abteilung | Gruppen und Abteilungen: Mitglieder, eigene Administratoren, eine Grenze für Berechtigungen und die Ordner und Anbieter, die ihnen zugewiesen sind | Olivares AI Business |

[Identität, Berechtigungen & Governance](/de/reference/modules/vi-governance/) beschreibt die Rollen
und die Berechtigungen.

## Wie die Daten getrennt bleiben

Jeder Datensatz trägt die Kennung seiner Organisation, `tenant_id`. Der Server ermittelt die
Organisation aus dem Konto oder dem Token einer Anfrage, und ein Konto erreicht nur die
Organisationen, zu denen es gehört. Die Datenbank prüft das noch einmal:

- **PostgreSQL** hat Row-Level Security auf jeder Tabelle mit einer `tenant_id`, auch für den
  Eigentümer der Tabelle. Eine Abfrage ohne Organisation schlägt fehl; sie liefert kein leeres
  Ergebnis.
- **SQLite** hat keine Row-Level Security. Der Server ergänzt die Organisation in jeder Abfrage, und
  ein Trigger stoppt das Schreiben für eine andere Organisation.

Bei jedem Start prüft der Server, ob jede dieser Tabellen ihren Schutz hat. Fehlt er bei einer,
startet der Server nicht.

## Grenzen

- **Eine einzige Datenbankrolle auf PostgreSQL.** Wenn eine Rolle alles tut, gehören ihr die Tabellen,
  und sie kann deren Schutz entfernen. `olivares db init --owner-role` macht eine zweite Rolle zum
  Eigentümer. Die Schritte stehen in der
  [Anleitung zu PostgreSQL](/de/how-to/configure-postgresql-connection-pooling-and-major-version-upgrades/).
- **Die Datei auf SQLite.** Wer die Datenbankdatei lesen kann, kann alles darin lesen. Schützen Sie
  das Datenverzeichnis mit den Rechten des Systems und einer verschlüsselten Festplatte.
