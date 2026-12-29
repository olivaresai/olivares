---
title: Claude Code integrieren
description: >-
  Für ein Claude Code, das jemand außerhalb von Olivares AI startet: Zeichnen Sie auf Ihrem
  Server auf, was es tut, und lassen Sie es vor jedem Werkzeugaufruf den Server fragen.
---

Eine Sitzung, die Sie in Olivares AI starten, braucht nichts von dieser Seite. Siehe
[Claude Code mit Olivares AI betreiben](/de/how-to/run-claude-code-with-olivares/).

Diese Seite gilt für ein Claude Code, das jemand im eigenen Terminal startet, auf dem Computer, auf
dem der Server läuft. Sie hat zwei Teile. Jeder funktioniert ohne den anderen, und jede Edition
enthält beide.

| Teil | Was er tut | Was er nicht tut |
|---|---|---|
| Der Connector `claude` | Er zeichnet jede Sitzung auf: die Werkzeuge, die gelesenen und geschriebenen Dateien, die Tokens und die Kosten. | Er hält nichts auf. |
| Der Hook `olivares claude-hook` | Er fragt den Server vor jedem Werkzeugaufruf. Ohne Antwort läuft das Werkzeug nicht. | Er verfolgt kein Programm, das Claude Code gestartet hat. |

## Aufzeichnen, was Claude Code tut

1. Öffnen Sie in der Konsole **Personen > Verwaltung > Anbindungen** und wählen Sie **Connector hinzufügen**.
   Sie brauchen ein Konto, das die gesamte Installation verwaltet.
2. Wählen Sie den Connector `claude`, geben Sie einen Namen ein und wählen Sie unter **Mandant** Ihre
   Organisation. Lassen Sie den Rest unverändert.
3. Wählen Sie **Connector speichern**. Der Connector startet ohne Neustart.
4. Jede Person ergänzt dies in `settings.json` im Ordner `~/.claude` ihres Home-Verzeichnisses. Hat
   die Datei schon einen Block `env`, fügen Sie die Zeilen dort ein.

   ```json
   {
     "env": {
       "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
       "OTEL_METRICS_EXPORTER": "otlp",
       "OTEL_LOGS_EXPORTER": "otlp",
       "OTEL_EXPORTER_OTLP_PROTOCOL": "grpc",
       "OTEL_EXPORTER_OTLP_ENDPOINT": "http://127.0.0.1:4317"
     }
   }
   ```

5. Starten Sie Claude Code und geben Sie ihm eine Aufgabe. Ein Administrator sieht die Sitzung unter
   **Sitzungen** als **Beobachtet**.

Der Connector behält Werkzeugnamen, Pfade, Token-Zahlen und Kosten. Prompts, Werkzeugausgaben und
API-Inhalte behält er nicht.

Er lauscht nur auf diesem Computer: `127.0.0.1:4317` für gRPC und `127.0.0.1:4318` für HTTP. Zwei
Fälle brauchen weitere Einstellungen, die Sie mit **Einstellung hinzufügen** eintragen:

- **Sie nutzen auch den Connector für Codex oder Grok.** Auch diese können Port 4318 verwenden. Geben
  Sie jedem Connector eine eigene Adresse: `http_addr` in diesem, `otlp_http_addr` in den beiden
  anderen.
- **Claude Code läuft auf anderen Computern.** Setzen Sie `grpc_addr` auf eine Adresse dieses Servers,
  `allow_public_bind` auf `true` und `auth_token` auf ein Geheimnis. Jedes Claude Code sendet das
  Geheimnis in `OTEL_EXPORTER_OTLP_HEADERS`. Der Empfänger verschlüsselt die Daten nicht. Setzen Sie
  deshalb ein VPN oder einen Proxy mit TLS davor.

## Vor jedem Werkzeugaufruf den Server fragen

Diese Schritte gelten für die Linux-Pakete. Führen Sie die Befehle auf dem Server aus, mit
`olivares login` als Administrator angemeldet.

1. Schreiben Sie die Regeln in `/etc/olivares/claude-rules.json`. Die ID Ihrer Organisation steht in
   der Zeile `TENANT` von `olivares auth status`. Dieses Beispiel lehnt Webseiten ab und erlaubt den
   Rest:

   ```json
   {
     "listen": "127.0.0.1:8447",
     "tenants": [
       {
         "tenant": "<ID-der-Organisation>",
         "require_firm_identity": true,
         "policy": {
           "version": "1",
           "default": "allow",
           "rules": [
             {
               "tool": "WebFetch",
               "decision": "deny",
               "reason": "Webseiten sind hier nicht erlaubt"
             }
           ]
         }
       }
     ]
   }
   ```

2. Geben Sie dem Server die Datei und starten Sie ihn neu. Fehlt die Datei oder ist sie nicht
   korrekt, startet der Server nicht, und `journalctl -u olivares` nennt den Grund.

   ```sh
   echo 'OLIVARES_HOOK_PEP_CONFIG=/etc/olivares/claude-rules.json' | sudo tee -a /etc/olivares/olivares.env
   sudo systemctl restart olivares
   ```

3. Erstellen Sie für jede Person ein Token. Der Befehl zeigt es einmal.

   ```sh
   olivares tokens issue --name claude-code-ana
   ```

4. Die Person bewahrt das Token in einer Datei auf, die nur sie lesen kann, und setzt zwei
   Variablen, bevor sie Claude Code startet:

   ```sh
   export OLIVARES_HOOK_PEP_URL=http://127.0.0.1:8447
   export OLIVARES_HOOK_PEP_TOKEN="$(cat ~/.config/olivares/claude-code.token)"
   ```

5. Installieren Sie den Hook für alle auf diesem Computer. Der Befehl ersetzt die Datei. Sichern Sie
   vorher Ihre eigene Version, falls Sie eine haben. Die beiden Zeitlimits lassen Zeit, um die
   Genehmigungen der Sitzungen zu beantworten, die in Olivares AI laufen.

   ```sh
   sudo mkdir -p /etc/claude-code
   sudo olivares agent managed-settings \
     --pep-command 'olivares claude-hook --timeout 15m30s' --timeout 990 \
     --out /etc/claude-code/managed-settings.json
   ```

Ab jetzt fragt jedes Claude Code auf diesem Computer den Server vor jedem Werkzeugaufruf. Niemand
kann das in den eigenen Einstellungen abschalten. Hooks, die eine Person oder ein Projekt hinzugefügt
hat, laufen nicht mehr, und ein Claude Code ohne die beiden Variablen führt kein Werkzeug aus.

Führen Sie zum Testen dies in der Shell der Person aus:

```sh
printf '%s\n' '{"hook_event_name":"PreToolUse","tool_name":"WebFetch","tool_input":{"url":"https://example.com"}}' | olivares claude-hook
```

Die Antwort enthält `"permissionDecision":"deny"` und den Grund aus Ihrer Regel. Lautet der Grund
`governed PEP endpoint not configured (deny-closed)`, sind die Variablen nicht gesetzt.

### Die Regeln

Die erste passende Regel entscheidet. Starten Sie den Server nach jeder Änderung der Datei neu.

| Feld | Was es enthält |
|---|---|
| `tool` | Den Namen eines Werkzeugs oder seinen Anfang und `*`: `Bash`, `mcp__*`. |
| `resource_kind`, `mode` | Was das Werkzeug berührt (`file`, `shell`, `http.url`, `mcp.tool`) und ob es liest oder schreibt (`read`, `write`). |
| `subtree`, `paths` | Den Ordner oder die Liste der Pfade, für die die Regel gilt. Beide sind absolut. |
| `decision` | `allow`, `ask` oder `deny`. |
| `reason` | Den Text, den der Agent und die Person lesen. |
| `default` | Die Entscheidung, wenn keine Regel passt. Fehlt sie, gilt `deny`. |

- **Sie gelten auch in Olivares AI.** Die Sitzungen, die Olivares AI in dieser Organisation startet,
  folgen denselben Regeln. Eine Sitzung mit 3 Ablehnungen in Folge oder 20 insgesamt hält an und
  wartet auf eine Person. `denial_budget` ändert diese Zahlen.
- **`ask` wartet auf eine Person.** In einer Sitzung, die Olivares AI startet, zeigt die Sitzung die
  Anfrage. Bei einem Claude Code, das außerhalb gestartet wurde, fragt Claude Code die Person, die es
  benutzt. Die Anfrage erscheint auch unter **Regeln > Genehmigungen**.
- **Pfade sind streng.** Gibt es eine Regel für Pfade, wird ein Aufruf, dessen Pfad der Server nicht
  bestimmen kann, zu `ask`. Ein Beispiel ist ein Shell-Befehl, der seinen Pfad zusammensetzt.
- **Sie können die Regeln zuerst ausprobieren.** Schreiben Sie neben `policy` die Felder
  `"enforcement": "observe"` und `"observe_until": "2027-01-31T00:00:00Z"`. Bis zu diesem Datum
  zeichnet der Server auf, was er ablehnen würde, und lässt es laufen.
- **Not-Aus.** Nach **Alle Agenten stoppen** lehnt der Server jeden Werkzeugaufruf ab.

## Was Sie in der Konsole sehen

Das signierte Protokoll enthält jede Antwort des Servers, und **Sitzungen** zeigt Administratoren die
aufgezeichneten Sitzungen. Olivares AI Engineer ergänzt die **Zugriffskarte**, die Befunde unter
**Sicherheit** und den Zustand des Connectors unter **Zustand**. Olivares AI Business ergänzt Budgets
und Kostenberichte unter **Kosten & FinOps**.

<img class="light:sl-hidden" src="/overview/09-budgets-finops-dark.webp" alt="Kosten & FinOps in Olivares AI Business: die Ausgaben des Monats, ihr Verlauf und wofür sie anfielen.">
<img class="dark:sl-hidden" src="/overview/09-budgets-finops-light.webp" alt="Kosten & FinOps in Olivares AI Business: die Ausgaben des Monats, ihr Verlauf und wofür sie anfielen.">

## Grenzen

- Der Hook sieht die Werkzeugaufrufe von Claude Code, nicht, was ein Programm tut, nachdem Claude
  Code es gestartet hat. Damit ein Agent in einem Ordner bleibt, starten Sie die Sitzung in
  Olivares AI. Siehe
  [wovon die Begrenzung jedes Werkzeugs abhängt](/de/reference/supported-tools/#die-begrenzung-hängt-von-der-verbindung-ab).
- Die Aufzeichnung hängt von den Einstellungen jeder Person ab, die den Block entfernen kann. Ein
  anderes Programm auf dem Computer kann falsche Daten senden, solange Sie `auth_token` nicht setzen.
