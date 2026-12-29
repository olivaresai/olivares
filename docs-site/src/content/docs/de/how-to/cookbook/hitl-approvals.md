---
title: "Rezept: Human-in-the-Loop-Genehmigungen"
description: >-
  Beantworten Sie, was eine Sitzung fragt, lassen Sie eine Aktion auf eine Person warten, und sehen
  Sie, wer was genehmigen kann.
sidebar:
  order: 3
---

Eine Genehmigung lässt eine Aktion warten, bis eine Person antwortet. Vorher führt der Server die
Aktion nicht aus. Das signierte Protokoll hält jede Antwort fest. Jede Edition enthält Genehmigungen.

## Eine Anfrage beantworten

Die Anfrage erscheint in der Sitzung, mit dem Befehl oder der Datei. Wählen Sie eine Antwort:

| Antwort | Was sie bewirkt |
|---|---|
| **Einmal genehmigen** | Diese Aktion läuft. Die nächste fragt wieder. |
| **Für diese Sitzung genehmigen** | Derselbe Befehl oder dasselbe Werkzeug mit derselben Datei fragt in dieser Sitzung nicht noch einmal. Bei einer Bearbeitung muss auch der neue Inhalt gleich sein. |
| **Ablehnen** | Die Aktion läuft nicht. Sie können auch schreiben, was der Agent stattdessen tun soll. |

Eine Sitzung wartet 15 Minuten auf eine Antwort. Danach lehnt der Server die Aktion ab.

**Für diese Sitzung genehmigen** gibt es nicht bei jedem Werkzeug und nicht, wenn eine
Genehmigungsrichtlinie für die Aktion gilt. Es endet, wenn die Sitzung stoppt. Ein Administrator kann es
früher beenden: Öffnen Sie den Bereich **Details** der Sitzung und wählen Sie **Widerrufen** unter
**Berechtigungen dieser Sitzung**.

**Regeln > Genehmigungen** zeigt die Anfragen, die Sie lesen dürfen. Sie können auch im Terminal
antworten:

```sh
olivares session approve '<Sitzung>' '<Anfrage>'
olivares session deny '<Sitzung>' '<Anfrage>' --note "Nimm die Testdatenbank"

olivares governance approvals ls --status pending
olivares governance approvals approve '<Anfrage>' --note "Befehl gelesen"
```

## Wer antworten kann

Ein Administrator ist eine Person mit der Rolle Administrator oder Eigentümer.

| Was wartet | Wer es genehmigen kann |
|---|---|
| Ein Werkzeugaufruf, ein Push oder ein Pull Request einer Sitzung | Die Person, die die Sitzung gestartet hat. In einem gemeinsamen Ordner auch ein Administrator |
| Dasselbe in einem gemeinsamen Ordner, wenn eine Genehmigungsrichtlinie dafür gilt | Ein Administrator |
| Eine kritische Aktion | Zwei verschiedene Administratoren |

- Niemand kann eine eigene Anfrage genehmigen. Eine Sitzung fragt im eigenen Namen, deshalb kann die
  Person genehmigen, die sie gestartet hat.
- Eine Person zählt einmal.
- Kritisch sind zum Beispiel der Neustart der Agenten nach dem [Not-Aus](/de/how-to/cookbook/kill-switch-drill/)
  und die Reparatur des signierten Protokolls. Wenn Ihr Server vor Verwaltungsaktionen eine zusätzliche
  Prüfung verlangt, verlangt er sie auch hier.

## Eine Aktion warten lassen

Die Berechtigung einer Sitzung bestimmt, was sie fragt. **Beaufsichtigt** fragt vor jeder Aktion, die
kein Lesen ist. Siehe [Sitzungsberechtigungen](/de/reference/permission-modes/).

Eine Genehmigungsrichtlinie lässt eine Aktion in jeder Sitzung warten, egal welche Berechtigung die
Sitzung hat:

1. Öffnen Sie **Regeln > Berechtigungen > Richtlinien** und wählen Sie **Neue Regel**. Wählen Sie
   unter **Art** **Genehmigung**.
2. Geben Sie einen Namen ein. Füllen Sie **Aktion abgleichen** und **Nur für Anfragen, die wirken auf**
   nach dieser Tabelle aus und lassen Sie **Erforderliche Genehmigungen** leer.
3. Wählen Sie **Richtlinie erstellen**. Sie gilt sofort, auch für offene Sitzungen.

| Was wartet | Aktion abgleichen | Nur für Anfragen, die wirken auf |
|---|---|---|
| Jeder Werkzeugaufruf von Claude Code, auch Lesen | `claude.tool.use` | `claude.tool` |
| Jede Aktion, zu der ein anderes KI-Werkzeug den Server fragt | `sessions.provider.approval` | `session_run` |

In Olivares AI Business öffnet **Neue Regel** den Editor für alle Regeln. Wählen Sie unter **Was** **Ein
Werkzeug in einer Sitzung verwenden** und dann das KI-Werkzeug. Wählen Sie **Nur mit Genehmigung** und
**Genehmigungsregel speichern**. Eine Regel für eine Abteilung oder Gruppe wird ausgeschaltet gespeichert:
Ein anderer Administrator genehmigt, für wen sie gilt, und danach schalten Sie sie in der Liste der Regeln
ein.

Was eine Richtlinie erfasst, genehmigt ein Administrator. Starten Sie die Sitzungen, die diese
Genehmigung brauchen, in einem gemeinsamen Ordner.

Im Terminal:

```sh
cat > policy.json <<'EOF'
{
  "name": "Claude Code prüfen",
  "kind": "approval",
  "enabled": true,
  "spec": { "match": { "action": "claude.tool.use", "subject_kind": "claude.tool" } }
}
EOF
olivares policy create --data @policy.json
```

`olivares policy ls` zeigt die Richtlinien, und `olivares policy rm` entfernt eine.

## Aus einem Skript fragen

Auch ein Skript kann auf eine Person warten, zum Beispiel bevor es eine Version veröffentlicht. Erstellen
Sie ein Token mit `olivares tokens issue --name ci --role editor`. Die Datei `ci.header` enthält die Zeile
`Authorization: Bearer <Token>`, und `olivares-ca.crt` ist
[die Zertifizierungsstelle Ihres Servers](/de/how-to/install-on-your-network/#3-der-zertifizierungsstelle-des-servers-vom-zweiten-rechner-aus-vertrauen).

```sh
curl --cacert olivares-ca.crt -H @ci.header -H 'Content-Type: application/json' \
  -d '{"action":"release.publish","subject_kind":"release","subject_ref":"payments 2.4.1","reason":"Version 2.4.1 veröffentlichen","expires_in_seconds":3600}' \
  https://<Name>:8443/v1/m/governance/approvals
```

Die Antwort enthält die `id` der Anfrage. Lesen Sie `/v1/m/governance/approvals/<id>`, bis `status` nicht
mehr `pending` ist, und machen Sie nur bei `approved` weiter. Die Anfrage zählt als Anfrage der Person,
die das Token erstellt hat. Deshalb muss ein anderer Administrator sie genehmigen.

## Was Olivares AI Business hinzufügt

- Genehmigungsrichtlinien, die mehr Personen verlangen, festlegen, welche Aktionen kritisch sind, sich
  nach den geänderten Dateien richten oder die Person ausschließen, die die Sitzung gestartet hat.
- Eine Frist, nach der eine Genehmigung endet.
- Eine andere Gruppe, die eine unbeantwortete Anfrage erhält.
- Notfallzugriff: Eine Person handelt ohne die Genehmigung, mit schriftlichem Grund und für begrenzte
  Zeit, und eine andere Person prüft es danach.

Wenn Sie zu Olivares AI Community zurückkehren, gelten die Richtlinien weiter, die mehr verlangen. Die
Richtlinien, die weniger verlangen, gelten nicht mehr.
