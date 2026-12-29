---
title: Unterstützte Werkzeuge und Integrationstiefe
description: Was jedes KI-Werkzeug in Olivares AI kann, welche Konten und Schlüssel es annimmt, und zwei Anleitungen für mehrere Werkzeuge an einer Aufgabe.
---

Olivares AI führt zwölf KI-Werkzeuge aus. Jedes ist das unveränderte Programm seines
Herstellers. Diese Seite vergleicht, was Sie mit jedem Werkzeug in einer Sitzung tun
können und welche Konten und Schlüssel es annimmt. Für eine erste Sitzung lesen Sie
[Ihre erste Stunde](/de/how-to/first-hour/).

## Was jedes Werkzeug kann

Mit jedem dieser Werkzeuge schreiben Sie in der Konsole oder in der Befehlszeile und
sehen, was es ändert. Jedes kann Sie fragen, bevor es handelt. Die
[Berechtigung der Sitzung](/de/reference/permission-modes/) bestimmt, wann es fragt.

| Werkzeug (`--tool`) | Werkzeuge von Olivares AI | Skills | Übergabe | Kontolimits |
| --- | --- | --- | --- | --- |
| Claude Code (`claude`) | Ja | Ja | Ja | Ja |
| Antigravity (`antigravity`) | Ja | Ja | Nein | Wenn gemeldet |
| OpenCode (`opencode`) | Ja | Ja | Ja | Nein |
| Kimi Code (`kimi-code`) | Ja | Nein | Nein | Nein |
| Codex (`codex`) | Ja | Ja | Ja | Ja |
| Grok Build (`grok`) | Ja | Ja | Nein | Wenn gemeldet |
| Qwen Code (`qwen-code`) | Ja | Ja | Nein | Nein |
| Mistral Vibe (`mistral-vibe`) | Ja | Nein | Nein | Nein |
| Cursor CLI (`cursor`) | Nein | Nein | Nein | Wenn gemeldet |
| Muse Code (`muse-code`) | Ja | Nein | Nein | Nein |
| GLM Agent (`glm-agent`) | Ja | Nein | Nein | Nein |
| GitHub Copilot (`github-copilot`) | Ja | Nein | Nein | Nein |

- **Werkzeuge von Olivares AI.** Die Sitzung kann die MCP-Werkzeuge von Olivares AI
  verwenden: Sie kann Ihre anderen Sitzungen lesen, neue starten und ihnen Nachrichten
  senden, einen Pull-Request beobachten und Sie um ein Geheimnis bitten. Sie erhält nicht
  mehr Rechte, als Sie haben. Bevor sie eine Sitzung in einem anderen Ordner startet oder
  eine Sitzung liest, unterbricht oder stoppt, die sie nicht gestartet hat, wartet sie auf
  Ihre Freigabe. Cursor CLI erhält diese Werkzeuge nicht. MCP-Server, die ein
  Administrator für alle Sitzungen verwaltet, gehören zu Olivares AI Engineer.
- **Skills** gehören zu Olivares AI Engineer. Die Skills, die Sie zuweisen, erreichen das
  Werkzeug, wenn eine neue Unterhaltung direkt auf dem Server beginnt, nicht in einem
  Container.
- **Übergabe.** Sie können eine Unterhaltung dieses Werkzeugs in einer neuen Sitzung eines
  beliebigen Werkzeugs fortsetzen: `olivares session handoff <Sitzung> --account <Konto>`.
  Die neue Sitzung erhält eine Zusammenfassung und das Transkript. Die Zusammenfassung
  können Sie vorher lesen und bearbeiten.
- **Kontolimits.** Olivares AI zeigt, wie viel Sie von den Limits Ihres Kontos verbraucht
  haben, zum Beispiel vom 5-Stunden- und vom Wochenlimit von Claude Code und Codex. Ein
  Limit, das das Werkzeug nicht meldet, erscheint als nicht gemeldet, nie als null.

Sie können eine Sitzung stoppen und später fortsetzen, wenn die installierte Version des
Werkzeugs eine Unterhaltung laden kann. Wenn sie das nicht kann, sagt Olivares AI es Ihnen.
Es beginnt nie stattdessen eine leere Unterhaltung.

Claude Code und Codex verbinden sich über ihre eigenen Protokolle, und Claude Code fragt
Olivares AI zusätzlich über seine Hooks. Die anderen Werkzeuge verwenden das Agent Client
Protocol (ACP).

Olivares AI Engineer verwaltet die MCP-Server, die Sitzungen verwenden:

<img class="light:sl-hidden" src="/overview/11-integrations-dark.webp" alt="Erweiterungen in Olivares AI Engineer: die MCP-Server der Sitzungen, mit den Werkzeugen, die ohne Genehmigung laufen, und denen, die vorher fragen.">
<img class="dark:sl-hidden" src="/overview/11-integrations-light.webp" alt="Erweiterungen in Olivares AI Engineer: die MCP-Server der Sitzungen, mit den Werkzeugen, die ohne Genehmigung laufen, und denen, die vorher fragen.">

## Konten und Schlüssel

Eine Sitzung läuft mit Ihrem eigenen Konto des Werkzeugs oder mit einem Schlüssel oder einem
lokalen Modell, die unter **Werkzeuge > Anbieter** gespeichert sind. Melden Sie sich
bei einem Werkzeug unter **Werkzeuge > KI-Werkzeuge** oder mit `olivares tool login <Werkzeug>`
an.

<img class="light:sl-hidden" src="/overview/04-ai-tools-dark.webp" alt="KI-Werkzeuge: jedes installierte Werkzeug mit seiner Version und den Konten und Schlüsseln, mit denen es läuft.">
<img class="dark:sl-hidden" src="/overview/04-ai-tools-light.webp" alt="KI-Werkzeuge: jedes installierte Werkzeug mit seiner Version und den Konten und Schlüsseln, mit denen es läuft.">

| Werkzeug | Ihr eigenes Konto | Ein Schlüssel oder ein lokales Modell |
| --- | --- | --- |
| Claude Code | Claude | Anthropic |
| Antigravity | Google, Gemini Enterprise oder Vertex AI | Gemini API |
| OpenCode | OpenCode (Zen, Go oder die kostenlosen Modelle) oder ChatGPT | Anthropic, OpenAI, xAI, OpenRouter, DeepSeek, Mistral, Moonshot, Z.ai, Ollama oder ein lokaler Server mit OpenAI-kompatibler API |
| Kimi Code | Kimi | Kimi Code, Anthropic oder OpenAI-kompatibel |
| Codex | ChatGPT | OpenAI, OpenAI-kompatibel oder Ollama |
| Grok Build | xAI | Nein |
| Qwen Code | Nein | OpenAI, OpenAI-kompatibel oder Ollama |
| Mistral Vibe | Nein | Mistral oder OpenAI-kompatibel |
| Cursor CLI | Cursor | Nein |
| Muse Code | Meta | Nein |
| GLM Agent | Nein | Z.ai, OpenAI-kompatibel oder Anthropic-kompatibel |
| GitHub Copilot | GitHub | Nein |

- **Nein** bedeutet, dass Olivares AI für dieses Werkzeug keine Anmeldung hat oder ihm keinen
  Schlüssel gibt. Eine Anmeldung, die das Werkzeug in seinem Ordner auf dem Server schon hat,
  funktioniert ebenfalls.
- GLM Agent kann auch den Schlüssel verwenden, den `glm-acp-agent --setup` gespeichert hat.
- Kimi Code, Qwen Code, GLM Agent und GitHub Copilot laufen auf Node.js. Olivares AI
  installiert es mit dem Werkzeug. Unter Alpine Linux installiert es das Paket `olivares`.

## Die Begrenzung hängt von der Verbindung ab

Jede Sitzung läuft in einem eigenen Netzwerk-Namespace hinter dem Sitzungs-Proxy, mit einem
Socket-Filter, und ebenso ein in einem Ordner geöffnetes Terminal. Sie erreicht das Netzwerk Ihrer
Organisation und das Internet so, wie dieser Server es täte (über jedes Protokoll, wenn die Engine über `/dev/net/tun` und `pasta` oder `slirp4netns` verfügt; auf einem Host oder in einem Container ohne `/dev/net/tun` nur HTTP und HTTPS über den Sitzungs-Proxy), aber nie das
eigene Loopback dieses Servers, seine eigenen Adressen oder den Cloud-Metadatendienst
(169.254.169.254), außer den Endpunkten, die ihr Start deklariert (das Inferenz-Gateway dieses
Servers, ein Anbieterdatensatz oder eine Registry auf diesem Server); sie öffnet keinen Unix-Socket.
Ein Server, der einer Sitzung diese Grenze nicht geben kann, startet sie nicht. Die Tabelle zeigt,
welche Hosts des Anbieters oder Herstellers der Sitzungs-Proxy für eine Sitzung deklariert: Dort
prüft er das Credential und setzt einen vom Server gehaltenen Schlüssel an die Stelle des Tokens der
Sitzung. Sie ist keine Aussage über vollständige Dateisystem-Isolation. Container-Isolation ist eine
eigene Option, mit dem eigenen Netzwerk der Container-Laufzeit.

| Werkzeug | Sitzung mit Anbieterschlüssel | Sitzung mit Werkzeugkonto |
| --- | --- | --- |
| Claude Code | Ja, gebundener Endpunkt | Ja, die vom Hersteller dokumentierten Hosts; eine Remote-Control-Sitzung und eine, deren Inferenz über das Gateway dieses Servers läuft, deklarieren keinen Hersteller-Host |
| Antigravity | Ja, Endpunkt von Google mit vom Server gehaltenem Schlüssel | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |
| OpenCode | Ja, gebundener Endpunkt; nur Inventarnachweis | Ja, Anmelde-Hosts des erkannten Modellanbieters |
| Kimi Code | Ja, gebundener Endpunkt | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |
| Codex | Ja, gebundener Endpunkt | Ja, die vom Hersteller dokumentierten Hosts |
| Grok Build | Keine Bindung eines Anbieterschlüssels | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |
| Qwen Code | Ja, gebundener Endpunkt | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |
| Mistral Vibe | Ja, gebundener Endpunkt | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |
| Cursor CLI | Keine Bindung eines Anbieterschlüssels | Ja, vom Hersteller deklarierte Hosts; hinter dem Proxy wurde noch keine angemeldete Runde gemessen |
| Muse Code | Keine Bindung eines Anbieterschlüssels | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |
| GLM Agent | Ja, gebundener Endpunkt | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |
| GitHub Copilot | Keine Bindung eines Anbieterschlüssels | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |

Sitzungen mit Anbieterschlüssel aller acht oben gebundenen Werkzeuge heften den Credential-Header (`Authorization`, `X-Api-Key`, `X-Goog-Api-Key`, `Api-Key` sowie `?key=`-Abfrageprüfungen) an das Token der Sitzung, und der Proxy setzt den vom Server gehaltenen Schlüssel nur am gebundenen Endpunkt ein.
OpenCode lehnt einen Konto-Start ab, dessen Modell keine unterstützten Anbieter-Hosts erkennen lässt.
Eine Sitzung lädt Abhängigkeiten und erreicht Git-Remotes über das Netzwerk Ihrer Organisation; das
Veröffentlichen im Forge der Organisation mit deren Credential läuft über den serverseitigen
Veröffentlichungspfad. Ein Git-Worktree trennt Änderungen, teilt aber die Repository-Metadaten; er
ist keine Sicherheits-Sandbox.

## Lokale Modelle und andere Werkzeuge

- **Ollama** führt Modelle auf dem Server aus und braucht keinen Schlüssel. Olivares AI
  installiert es, startet es und lädt Modelle herunter: `olivares tool install ollama`,
  `olivares tool start ollama` und `olivares tool pull <Modell>`. Codex, OpenCode und Qwen
  Code können es verwenden.
- **llama.cpp** und **vLLM** führen ebenfalls Modelle auf dem Server aus. Sie installieren sie
  selbst, und `olivares tool start llama-cpp --model <Modell>` oder
  `olivares tool start vllm --model <Modell>` startet sie. Das Modell ist ein Pfad auf dem
  Server oder ein Repository bei Hugging Face. OpenCode kann sie verwenden.
- **OpenHands** hat keine Sitzung in Olivares AI. Ein Connector liest seine Konfiguration für
  den Bestand, der zu Olivares AI Engineer gehört.
- Andere KI-Werkzeuge haben keine Sitzung in Olivares AI.

Wie Sie einen Schlüssel oder ein lokales Modell speichern, steht unter
[Einen Anbieter hinzufügen](/de/how-to/add-a-provider/).

## Anleitung: mehrere Werkzeuge an derselben Aufgabe

`olivares session race` gibt eine Aufgabe an mehrere Werkzeuge. Jedes arbeitet in seinem
eigenen Git-Worktree, und alle beginnen beim selben Commit. Sie vergleichen die Ergebnisse
und behalten eines. Jedes Werkzeug nutzt sein eigenes Konto oder seinen eigenen Schlüssel:
Drei Werkzeuge kosten drei Läufe.

1. Schreiben Sie die Aufgabe in eine Datei und sagen Sie, wie das Ergebnis geprüft werden
   soll:

   ```sh
   cat > task.md <<'EOF'
   Fix the failing parser case. Reproduce it first, make the smallest fix, run the
   affected tests, and report the commands and the results. Do not commit or push.
   EOF
   ```

2. Melden Sie sich auf dem Server mit `olivares login` an und starten Sie den Vergleich. Der
   Ordner ist der oberste Ordner eines Git-Repositorys mit mindestens einem Commit, und jedes
   Werkzeug ist installiert und angemeldet:

   ```sh
   olivares session race /path/to/project --tools claude,antigravity,opencode --prompt task.md
   ```

   Die Sitzungen heißen `race-claude`, `race-antigravity` und `race-opencode`. Damit Sie vor
   jeder Änderung gefragt werden, ergänzen Sie `--permission supervised`. Mit Docker Compose
   schreiben Sie `docker compose exec -T olivares` vor den Befehl und
   `--prompt - < task.md` statt `--prompt task.md`.

3. Öffnen Sie den Link, den der Befehl ausgibt. Die Seite **Sitzungen vergleichen** zeigt die
   Commits und die Kosten jeder Sitzung. Lesen Sie unter **Nicht committete Änderungen und
   Git**, was noch nicht committet ist, und committen Sie, was Sie behalten möchten.

4. Ein Administrator kann dann **Diese behalten** wählen. Olivares AI stoppt die Sitzungen,
   führt diesen Branch in den Ordner zusammen und löscht die anderen Worktrees. Wenn sich der
   Ordner geändert hat und Git ihn nicht vorspulen kann (Fast-Forward), wird nichts
   zusammengeführt und nichts gelöscht.

Wenn ein Werkzeug nicht startet, bleiben die gestarteten Sitzungen bestehen, und der Befehl
gibt ihren Link aus. Um für jedes Werkzeug ein Konto oder ein Modell zu wählen, starten Sie
jede Sitzung mit `olivares session start <Ordner> --tool <Werkzeug> --worktree` und ergänzen
`--account` oder `--model`.

## Anleitung: das Ergebnis prüfen und einen Pull-Request öffnen

Dieses Beispiel macht mit `race-claude` weiter.

1. Lesen Sie die Änderungen in der Sitzung unter **Änderungen**. Ein Kommentar zu einer Zeile
   geht an die Sitzung. Sie können auch in der Befehlszeile mehr verlangen:

   ```sh
   olivares session send race-claude "Handle empty input and run the parser test again."
   ```

2. Für eine zweite Meinung starten Sie ein anderes Werkzeug auf demselben Branch mit der
   Berechtigung **Nur lesen**. Es sieht nur, was committet ist. `olivares session show race-claude`
   gibt den Branch aus:

   ```sh
   olivares session start /path/to/project "Review the last commit: is it correct, and is it tested?" \
     --tool antigravity --name review-claude --worktree-from <Branch> --permission read-only
   ```

3. Legen Sie fest, wohin der Ordner veröffentlicht. Das ist einmal nötig: Öffnen Sie den Ordner
   unter **Dateien**, wählen Sie **Remote-Repository** und geben Sie das Repository und ein Token
   ein, das dorthin pushen darf. Bei einem gemeinsamen Ordner macht das ein Administrator. Das
   Konto eines KI-Werkzeugs gibt keinen Zugriff auf ein Repository.

4. Wenn die Sitzung ihre Arbeit beendet hat, veröffentlichen Sie sie:

   ```sh
   olivares session ship race-claude --title "Fix parser on empty input" \
     --body "Reproduces the failure on empty input, fixes it and passes the parser tests."
   ```

   Der Befehl committet, was diese Sitzung geändert hat, mit dem Namen und der E-Mail-Adresse
   Ihres Profils. Was er auslässt, listet er auf. Danach wartet der Push auf eine Genehmigung,
   und der Befehl endet mit dem Exit-Code 11. Genehmigen Sie ihn unter
   **Regeln > Genehmigungen** und führen Sie denselben Befehl noch einmal aus: Er pusht den
   Branch und öffnet den Pull-Request. Er führt ihn nicht zusammen. Wenn eine
   [Genehmigungsrichtlinie](/de/how-to/cookbook/hitl-approvals/) für den Push gilt, muss ihn ein
   Administrator genehmigen.

5. Nach dem Zusammenführen löscht `olivares session rm race-claude` die Sitzung, ihren Worktree
   und ihren Branch. Um ein Ergebnis zu löschen, das Sie nicht behalten haben, ergänzen Sie
   `--discard-worktree`.
