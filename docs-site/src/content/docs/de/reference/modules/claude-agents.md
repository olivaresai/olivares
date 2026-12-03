---
title: Bestätigungen der Claude-Agenten
description: Thread-Ereignisse verwalteter Agenten und die Genehmigung oder Ablehnung ausstehender Werkzeugbestätigungen durch Menschen.
---

**Edition:** jede Edition, von Olivares AI Community an aufwärts.

`claude-agents` stellt das Backend für Werkzeugbestätigungen verwalteter Agenten bereit. Das
Modul ist bei einer frischen Installation **standardmäßig ausgeschaltet** und setzt
[Governance](/de/reference/modules/vi-governance/) voraus. Sein Deskriptor ist
`olivares.claude-agents`, seine API-Routen liegen unter `/v1/m/claude-agents/`.

Das Modul liest die Thread-Ereignisse einer Sitzung und lässt einen Menschen eine ausstehende
Werkzeugbestätigung genehmigen oder ablehnen. Es nutzt die Genehmigungs-Zustandsmaschine der
Governance; das Einschalten dieses Moduls startet keinen Agenten und genehmigt dessen Werkzeuge
nicht automatisch. Entscheidungen werden gegen einen geschwärzten Fingerabdruck der Sitzung und
der Werkzeugnutzung protokolliert, statt die rohe Werkzeug-Nutzlast im Entscheidungsdatensatz zu
speichern.

Das Lesen von Ereignissen erfordert `governance:approval:read`. Bestätigungen erfordern
`governance:approval:admin` und eine stabile menschliche Benutzeridentität; ein Systemtoken kann
kein Werkzeug bestätigen. Ohne Quelle für Thread-Ereignisse ist die Ereignisliste leer; ein
Fehler einer angebundenen Quelle wird als Fehler der vorgelagerten Seite (Upstream) gemeldet.

Verwenden Sie **Einstellungen > Module** in der Konsole oder die CLI:

```sh
olivares modules ls
olivares modules on claude-agents
olivares modules off claude-agents
```

Siehe [Governance](/de/reference/modules/vi-governance/) für das Genehmigungsmodell und
[Live-Betrieb und Sitzungen](/de/reference/modules/ii-sessions/) für die Sitzungslaufzeit.
