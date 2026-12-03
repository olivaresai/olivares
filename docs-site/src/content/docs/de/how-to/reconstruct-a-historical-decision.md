---
title: "Eine historische Autorisierungsentscheidung rekonstruieren"
description: >-
  Was eine Rekonstruktion beweist, was sie nicht beweisen kann, und wie ein
  Prüfer Montags Allow nach Dienstags Widerruf erneut auswertet.
sidebar:
  order: 22
---

Ein Prüfer kann fragen, was eine Richtlinie an einem vergangenen Datum
**entschieden** hat. Der Server antwortet aus dem **Evidenz-Ledger**: der
aufgezeichneten Richtlinienversion und den Eingaben, die diese Entscheidung
verarbeitet hat. Er wertet **nicht** die heute aktive Richtlinie aus.

## Befehl

```bash
olivares policy replay \
  --at 2026-09-15T12:00:00Z \
  --principal agent-7 \
  --resource public.customers \
  --resource-kind postgres.table \
  --source-instance pg-prod-1 \
  --action SELECT \
  --action-vocabulary postgres.sql.v1
```

Oder eine einzelne gespeicherte Zeile rekonstruieren:

```bash
olivares policy replay --decision-id <decision-id> -o json
```

HTTP:

- `POST /v1/m/governance/decisions/replay`
- `GET /v1/m/governance/decisions/{id}/reconstruct`

In dieser Version gibt es in der Konsole noch keine Schaltfläche zur
Rekonstruktion. Verwenden Sie die CLI oder den HTTP-Leseaufruf.

## Was eine Rekonstruktion beweist

Der Status `reconstructed` bedeutet alles Folgende zugleich:

1. Für diese Anfrage existiert zum Zeitpunkt `--at` oder davor eine
   aufgezeichnete `live_authorization`-Entscheidung (oder die angegebene
   Entscheidungs-ID existiert).
2. Das von dieser Entscheidung genannte Richtlinienartefakt ist zusammen mit
   dem Datensatz **aufbewahrt**.
3. Dieses Binary kann den Evaluator dieses Artefakts (Cedar) ausführen.
4. Die erneute Auswertung des **ursprünglichen** Artefakts und der Anfrage hat
   das ausgegebene Ergebnis geliefert.
5. Die Rekonstruktion hat **weder** den Live-PDP **noch** die aktuelle
   Autorenrevision gelesen.

Die ausgegebene `policy_version_id` ist die ID des aufbewahrten Artefakts. Sie
ist weder das Route-Witness-Feld `PolicyVersion` (ein Maximum unabhängiger
Faktenversionen) noch die Revisionsnummer in der Autorenkonsole.

## Was eine Rekonstruktion nicht beweisen kann

- Dass der ursprüngliche Durchsetzungspunkt richtig lag. Ein gespeichertes
  Allow ist eine historische Aussage über einen Evaluator, keine Berechtigung,
  die Wirkung zu wiederholen.
- Die Authentizität des Erzeugers oder die Integrität des Ledgers. Dafür gibt
  es eigene Export- und Verifikationspfade.
- Externe Aktivitäten, über die Olivares AI nie entschieden hat. Ohne
  aufgezeichnete Entscheidung lautet die Antwort `COULD NOT RECONSTRUCT`, nicht
  ein geratenes Deny.
- Engines, die dieses Binary nicht ausführen kann (OPA/Rego dient hier nur zum
  Verfassen).

## COULD NOT RECONSTRUCT

Fehlt eine erforderliche Tatsache, gibt der Befehl Folgendes aus:

```
COULD NOT RECONSTRUCT
missing: authorization_decision
```

Das Token hinter `missing` benennt die fehlende Tatsache. Bekannte Tokens:

| Token | Bedeutung |
|---|---|
| `authorization_decision` | Keine Live-Entscheidung für diese Anfrage zu `--at` |
| `policy_version_id` | Die Zeile nannte weder Richtlinienversion noch Artefakt |
| `policy_artifact` | Das genannte Artefakt lässt sich in diesem Mandanten nicht auflösen |
| `policy_artifact.content` | Nur ein Digest ist aufbewahrt; die Regeln liegen hier nicht vor |
| `evaluator` | Dieses Binary kann die genannte Engine nicht ausführen |
| `question` | Principal oder Aktion wurde ausgelassen |
| `at` | Weder Zeitpunkt noch Entscheidungs-ID angegeben |

Eine ältere Zeile, die ohne diesen Stempel geschrieben wurde, behält
`policy_version_id` und `inputs_digest` als **unknown**. Der Speicher füllt sie
nicht nachträglich aus der heutigen Richtlinie auf.

## Montag, Dienstag, Mittwoch

1. Montag: Eine Allow-Richtlinie wird aufbewahrt und ein Live-Allow
   aufgezeichnet.
2. Dienstag: Eine Widerrufsrichtlinie (forbid-all) wird aufbewahrt und ein
   Live-Deny aufgezeichnet.
3. Mittwoch: `olivares policy replay --at <Monday>` antwortet weiterhin mit
   **allow** — aus dem Artefakt vom Montag. Die Live-Richtlinie ist bereits der
   Widerruf vom Dienstag.

Würde das Replay am Mittwoch für den Zeitpunkt vom Montag mit Deny antworten,
hätte die Rekonstruktion die Live-Richtlinie gelesen. Das wäre ein Fehler.

## Konsole

Diese Version ergänzt keine Schaltfläche zur Rekonstruktion. Die
Entscheidungsdetails in der Konsole rufen künftig
`GET /v1/m/governance/decisions/{id}/reconstruct` auf, sobald diese Oberfläche
verdrahtet ist. Bis dahin ist die CLI der Weg für Betreiber.
