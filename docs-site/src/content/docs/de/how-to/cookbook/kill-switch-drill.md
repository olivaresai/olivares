---
title: "Rezept: der Estate-Kill-Switch (und wie man ihn übt)"
description: >-
  Stoppen Sie alle Agenten oder einen einzelnen mit einem Klick. Für den Neustart brauchen Sie
  zwei weitere Administratoren und eine Nachprüfung. Üben Sie das, bevor Sie es brauchen.
sidebar:
  order: 5
---

Ein Administrator kann alle KI-Agenten auf dem Server stoppen, allein und ohne Genehmigung. Für den
Neustart müssen zwei andere Administratoren zustimmen, und danach prüft eine Person, was geschehen
ist. Jede Edition enthält den Not-Aus.

<img class="light:sl-hidden" src="/console/killswitch-dark.png" alt="Die Seite Not-Aus: die Schaltflächen zum Stoppen eines Agenten oder aller Agenten, die Folgen eines Stopps und die laufenden Sitzungen." />
<img class="dark:sl-hidden" src="/console/killswitch-light.png" alt="Die Seite Not-Aus: die Schaltflächen zum Stoppen eines Agenten oder aller Agenten, die Folgen eines Stopps und die laufenden Sitzungen." />

:::caution[Sie brauchen drei Administratorkonten]
Wer den Neustart anfordert, kann ihn nicht selbst genehmigen, und einen anderen Weg gibt es nicht. Mit
weniger Konten stoppen Sie stattdessen die Sitzung (`olivares session stop <Name>`), oder Sie legen
die Konten vorher an. Das geht auch noch nach einem Stopp:

```sh
olivares users create --email '<E-Mail>' --password-file '<Datei>' --member-of '<Organisations-ID>' --role admin
```
:::

## Was ein Stopp bewirkt

- Offene Sitzungen enden. Ihre Ordner bleiben, wie sie sind.
- Der Server lehnt jede Aktion eines Agenten ab: Werkzeugaufrufe, MCP-Aufrufe, Zeitpläne, Sprache,
  Modellaufrufe, Bereitstellungen und die Zustellung von Ereignissen.
- Die Genehmigungsanfragen von Sitzungen und Agentenaktionen werden abgebrochen. Eine Anfrage, die
  eine Person außerhalb einer Sitzung gestellt hat, bleibt bestehen.
- Das signierte Protokoll hält fest, wer wann und warum gestoppt hat.

Die Konsole funktioniert weiter. Ein Stopp gilt für alle Agenten oder für einen Agenten.
Olivares AI Business kann auch die Sitzungen einer Person, einer Gruppe, eines Anbieters oder eines
Knotens stoppen.

Der Server beendet die offenen Sitzungen auch dann, wenn er nicht lesen kann, ob ein Stopp aktiv ist,
zum Beispiel solange PostgreSQL nicht antwortet. Sobald er es wieder lesen kann und kein Stopp für sie
gilt, laufen die Sitzungen von selbst weiter, wie nach einem Neustart des Servers.

## Stoppen

1. Solange eine Sitzung arbeitet, zeigt die Leiste am unteren Rand der Konsole **Alle stoppen**. Die
   Seite **Sicherheit > Not-Aus** bietet immer **Alle Agenten stoppen** und
   **Einen Agenten stoppen…**.
2. Geben Sie den Grund an, wenn Zeit dafür ist, und bestätigen Sie.

Ein Skript kann die Agenten mit einem Token stoppen, das die Rolle `admin` hat. In diesem Beispiel ist
`olivares-ca.crt` [die Zertifizierungsstelle Ihres Servers](/de/how-to/install-on-your-network/#3-der-zertifizierungsstelle-des-servers-vom-zweiten-rechner-aus-vertrauen),
und die Datei `admin.header` enthält die Zeile `Authorization: Bearer <Token>`:

```sh
curl --cacert olivares-ca.crt -H @admin.header -H 'Content-Type: application/json' \
  -d '{"scope_kind":"estate","reason":"Ein Agent löscht Dateien"}' \
  https://<Name>:8443/v1/m/governance/killswitch
```

Für einen einzelnen Agenten senden Sie `"scope_kind":"agent"` und die ID des Agenten in `"scope_ref"`.
Die API verlangt einen Grund. Sie antwortet mit `409`, wenn derselbe Stopp schon aktiv ist. Was gerade
gestoppt ist, zeigt `olivares governance killswitch state`.

## Neu starten

1. Suchen Sie den Stopp unter **Sicherheit > Not-Aus** im **Verlauf**, wählen Sie **Wiederfreigeben**
   und dann **Wiederfreigabe anfordern**.
2. Zwei andere Administratoren genehmigen die Anfrage unter **Regeln > Genehmigungen**.
3. Wählen Sie **Status prüfen**. Die Agenten können wieder arbeiten. Eine beendete Sitzung bleibt
   beendet, bis jemand sie fortsetzt.
4. Eine Person, die weder gestoppt noch den Neustart angefordert oder abgeschlossen hat, wählt
   **Nachprüfen** und schreibt auf, was geschehen ist. Das kann einer der beiden Genehmigenden sein.
   Bis dahin können Sie erneut stoppen, aber nicht erneut starten.

**Nachweispaket herunterladen** speichert den Vorfall in einer Datei: den Stopp, die abgebrochenen
Anfragen, die beiden Genehmigungen und die Einträge des Protokolls.

## Üben

Tun Sie das an einem ruhigen Tag, zum Beispiel einmal im Quartal:

1. Stoppen Sie einen Agenten, der nichts Wichtiges tut. Prüfen Sie, dass sein nächster Werkzeugaufruf
   abgelehnt wird.
2. Starten Sie ihn mit zwei anderen Administratoren neu und schreiben Sie die Nachprüfung.
3. Speichern Sie das Nachweispaket. Führen Sie dann `olivares audit verify` aus, um zu prüfen, dass das
   Protokoll unversehrt ist.
