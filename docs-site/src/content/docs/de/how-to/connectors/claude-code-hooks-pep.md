---
title: "Claude Code Hooks & Enforcement (der PEP)"
description: >-
  Eine kurze Liste von Regeln, mit denen der Connector für Claude Code selbst antwortet: einen
  Werkzeugaufruf ablehnen oder die Person fragen, die Claude Code benutzt.
sidebar:
  order: 5
---

Diese Seite ist für ein Claude Code, das eine Person außerhalb von Olivares AI startet. Der Connector
`claude` kann dessen Hooks nach einer kurzen Liste von Regeln beantworten. Jede Edition enthält ihn.

Es gibt einen zweiten Weg, den Hook `olivares claude-hook`:

| | Der Connector (diese Seite) | Der Hook `olivares claude-hook` |
|---|---|---|
| Wer entscheidet | Die Regeln des Connectors, für alle dieselben. | Der Server, für die Person, die Claude Code benutzt. |
| Was jede Person braucht | Den Hook in den Einstellungen von Claude Code. | Ein Token und zwei Variablen. |
| Genehmigungen und Not-Aus | Er nutzt sie nicht. | Er nutzt sie. |
| Wenn nichts antwortet | Das Werkzeug läuft, außer im Hook steht `"onFailure": "block"`. | Das Werkzeug läuft nicht. |

Wählen Sie für ein Team den zweiten Weg. Die Schritte stehen unter
[Claude Code integrieren](/de/how-to/integrations/claude-code/). Kombinieren Sie die beiden nicht: Die Datei,
die der zweite Weg installiert, schaltet die Hooks ab, die Personen hinzufügen.

## Einschalten

1. Fügen Sie den Connector `claude` hinzu, wie unter [Claude Code integrieren](/de/how-to/integrations/claude-code/)
   beschrieben.
2. Bearbeiten Sie den Connector und wählen Sie **Einstellung hinzufügen**. Die Einstellung heißt
   `enforcement`, ihr Wert sind Ihre Regeln:

   ```json
   {
     "rules": [
       { "tool": "Bash", "decision": "ask", "reason": "Über Shell-Befehle entscheidet eine Person" },
       {
         "resource_kind": "file",
         "mode": "write",
         "decision": "deny",
         "reason": "Dieser Computer liest nur"
       }
     ]
   }
   ```

3. Wählen Sie **Connector speichern**. Sind die Regeln nicht korrekt, startet der Connector nicht, und
   sein **Status** ist **Fehlgeschlagen**.
4. Fügen Sie den Hook für eine Person in `settings.json` im Ordner `~/.claude` ein. Für alle auf dem
   Computer gehört er in die verwaltete Einstellungsdatei, unter Linux
   `/etc/claude-code/managed-settings.json`.

   ```json
   {
     "hooks": {
       "PreToolUse": [
         {
           "hooks": [
             {
               "type": "http",
               "url": "http://127.0.0.1:4318/hooks",
               "timeout": 10,
               "onFailure": "block"
             }
           ]
         }
       ]
     }
   }
   ```

`onFailure` braucht Claude Code 2.1.295 oder neuer. Ohne diese Angabe läuft das Werkzeug, wenn der
Connector nicht antwortet. Hat der Connector ein `auth_token`, muss der Hook es senden. Siehe
[HTTP hook fields](https://code.claude.com/docs/en/hooks#http-hook-fields) in der Dokumentation von
Claude Code.

Wenn Sie die Connectoren in der Datei von `OLIVARES_SOURCES_CONFIG` einrichten, schreiben Sie die Regeln
als eine Zeichenkette in `config.enforcement`.

## Die Regeln

Die erste passende Regel entscheidet. Passt keine, fährt Claude Code mit seinen eigenen Berechtigungen
fort.

| Feld | Was es enthält |
|---|---|
| `tool` | Den Namen eines Werkzeugs oder seinen Anfang und `*`: `Bash`, `mcp__*`. |
| `resource_kind` | Was das Werkzeug berührt: `file`, `shell`, `http.url`, `web.search`, `mcp.tool` oder `agent.task`. |
| `mode` | `read` oder `write`. Nur die Werkzeuge für Dateien und für das Web haben einen Wert. |
| `decision` | `deny` oder `ask`. Bei `ask` fragt Claude Code die Person, die es benutzt. |
| `reason` | Den Text, den Claude Code anzeigt. |

Ein Feld, das Sie in einer Regel weglassen, passt auf alles. Nur `decision` ist Pflicht.

## Was Sie in der Konsole sehen

Ein Administrator öffnet die Sitzung unter **Sitzungen** und findet jedes `deny` und `ask` unter
**Prüfungen**. Dieselbe Liste zeigt, wenn eine Sitzung den Hook noch aufruft, aber seit 2 Minuten keine
Telemetrie mehr sendet. Olivares AI Engineer sammelt diese Befunde auch unter **Sicherheit**.

## Die Einstellungsdateien beobachten

Drei Einstellungen lesen nur Dateien auf dem Computer des Servers und melden, was sie finden:

| Connector | Einstellung | Was gemeldet wird |
|---|---|---|
| `managed-settings` | `config_path` | Die verwaltete Einstellungsdatei fehlt, ist nicht lesbar oder weicht von `expected_policy` ab. |
| `claude` | `managed_mcp_path` | Ein MCP-Server ist nur über seinen Namen erlaubt. |
| `claude` | `sandbox_path` | Die Sandbox-Einstellungen lassen einen Befehl außerhalb der Sandbox laufen. |

Die Meldungen erscheinen unter **Sicherheit**, einer Seite von Olivares AI Engineer. Olivares AI Community
hat keine Seite dafür. Olivares AI Engineer prüft und schreibt die verwaltete Einstellungsdatei auch in der
Konsole, unter **Verwaltete Richtlinie**.

<img class="light:sl-hidden" src="/console/claude-policy-dark.png" alt="Verwaltete Richtlinie: zwei Regeln der Richtlinie, die in der Einstellungsdatei eines Rechners fehlen.">
<img class="dark:sl-hidden" src="/console/claude-policy-light.png" alt="Verwaltete Richtlinie: zwei Regeln der Richtlinie, die in der Einstellungsdatei eines Rechners fehlen.">

## Grenzen

- Die Regeln erreichen nur ein Claude Code, das den Hook in seinen Einstellungen hat. Aus der eigenen
  Datei kann eine Person ihn entfernen, aus der verwalteten Einstellungsdatei nicht.
- Eine Regel sieht den Werkzeugaufruf, nicht, was ein Programm tut, nachdem Claude Code es gestartet
  hat. Damit ein Agent in einem Ordner bleibt, starten Sie die Sitzung in Olivares AI.
