---
title: Unterstützte Werkzeuge und Integrationstiefe
description: Was jedes Werkzeug in Olivares AI kann, seine Grenzen und Anleitungen für parallele Arbeit und Review vor der Auslieferung.
---

Wählen Sie ein Werkzeug nach der Integration, die Sie brauchen. Dass ein Werkzeug im Inventar
sichtbar ist, heißt nicht, dass es eine verwaltete Unterhaltung hat. Diese Tabellen beschreiben
die Olivares-AI-Adapter über die Editionen hinweg (die Spaltenbeschreibungen unten zeigen, welche
Funktionen zu Olivares AI Community oder Olivares AI Engineer gehören); ein installiertes Release
kann älter sein als ein aufgeführter Adapter. Beginnen Sie mit [Ihre erste Stunde](/de/how-to/first-hour/) und lesen Sie dann
[eine Anbietersitzung betreiben](/de/how-to/operate-provider-sessions/).

## Verwaltete Unterhaltungen

**Ja** bedeutet, dass ein Olivares-AI-Adapter existiert; das Werkzeug muss trotzdem installiert,
angemeldet oder an einen Anbieter gebunden und auf dem Engine-Host bereit sein.
**Hooks** bedeutet Richtlinien-Hooks von Olivares AI für Werkzeugaufrufe innerhalb des Werkzeugs.
**Genehmigungen** bedeutet, dass der verwaltete Treiber einen Werkzeugaufruf für eine Entscheidung
anhalten kann; es bedeutet nicht, dass jede Aktion unter jeder Berechtigungsvoreinstellung um
Erlaubnis fragt.
**MCP** bedeutet die Bereitstellung des gesteuerten **Sitzungs-MCP-Servers** von Olivares AI
(Community), abhängig von seinen Freigaben und, bei ACP-Werkzeugen, von der angebotenen
Unterstützung für HTTP-MCP; **vom Administrator verwaltete MCP-Server** gehören zu **Engineer**.
**Skills** (**Engineer**) bedeutet die Bereitstellung angehefteter Katalog-Skills im Auffindungsordner
des Werkzeugs für eine neue Unterhaltung. Die Bereitstellung erfordert native Dateisystem-Begrenzung;
Container-Starts können keine zugewiesenen Skills erhalten. Sie verspricht nicht, dass ein Skill
ausgeführt wird.
**Nutzungsfenster des Kontos** bedeutet, dass die 5-Stunden- und Wochenlimit-Fenster Ihrer eigenen
Konten in **Community** angezeigt werden; die vollständige **Nutzungsseite**, Kontingente und
Limits für geteilte Konten gehören zu **Engineer**.

| Werkzeug (`--tool`) | Tiefe | Verwaltete Sitzung | Hooks | Genehmigungen | MCP | Skills | Fortsetzen | Übergabe der Unterhaltung | Nutzungsfenster des Kontos |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Claude Code (`claude`) | Nativer Stream + Hooks | Ja | Ja | Ja | Ja | Ja | Ja | Ja | Ja, wenn gemeldet |
| Codex (`codex`) | Nativer App-Server | Ja | Nein | Ja | Ja | Ja | Ja | Ja | Ja, wenn gemeldet |
| Grok Build (`grok`) | ACP | Ja | Nein | Ja | Ja | Ja | Ausgehandelt | Nein | Nein |
| OpenCode (`opencode`) | ACP | Ja | Nein | Ja | Ja | Ja | Ausgehandelt | Ja | Nein |
| Cursor CLI (`cursor`) | ACP | Ja | Nein | Ja | Nein | Nein | Ausgehandelt | Nein | Nein |
| Antigravity (`antigravity`) | ACP (ACP-Registry, generischer Treiber) | Ja | Nein | Ja | Ja | Ja | Ausgehandelt | Nein | Nein |
| Mistral Vibe (`mistral-vibe`) | ACP (ACP-Registry, generischer Treiber) | Ja | Nein | Ja | Nein | Nein | Ausgehandelt | Nein | Nein |
| Muse Code (`muse-code`) | ACP (ACP-Registry, generischer Treiber) | Ja | Nein | Ja | Ja | Nein | Ausgehandelt | Nein | Nein |
| Qwen Code (`qwen-code`) | ACP (ACP-Registry, generischer Treiber) | Ja | Nein | Ja | Ja | Nein | Ausgehandelt | Nein | Nein |
| Kimi Code (`kimi-code`) | ACP (ACP-Registry, generischer Treiber) | Ja | Nein | Ja | Ja | Nein | Ausgehandelt | Nein | Nein |
| GLM Agent (`glm-agent`) | ACP (ACP-Registry, generischer Treiber) | Ja | Nein | Ja | Ja | Nein | Ausgehandelt | Nein | Nein |
| GitHub Copilot (`github-copilot`) | ACP (ACP-Registry, generischer Treiber) | Ja | Nein | Ja | Ja | Nein | Ausgehandelt | Nein | Nein |

Qwen Code, Kimi Code, GLM Agent und GitHub Copilot sind npm-Pakete in der ACP-Registry: Sie laufen mit dem Node.js des Hosts, im Bereich, den jedes Paket in seiner package.json angibt (`engines`); ein Node.js außerhalb davon wird mit diesem Bereich abgelehnt. Muse Code, Antigravity und Mistral Vibe sind eigenständige Programme. Qwen Code, Mistral Vibe, Kimi Code und GLM Agent können mit einem in Olivares AI gebundenen Anbieter laufen (**Werkzeuge → API-Schlüssel**): Qwen Code mit einem OpenAI-Schlüssel, einem OpenAI-kompatiblen Endpunkt oder einem lokalen Modell (Ollama); Mistral Vibe mit einem Mistral- oder OpenAI-kompatiblen Schlüssel; Kimi Code mit einem Kimi-Code-, Anthropic- oder OpenAI-kompatiblen Schlüssel; GLM Agent mit einem Z.ai-, OpenAI-kompatiblen oder Anthropic-kompatiblen Schlüssel. GitHub Copilot meldet sich über Olivares AI mit einem Gerätecode von github.com an. Muse Code läuft nur mit der Anmeldung, die das Home-Verzeichnis seines Profils bereits enthält: Es über Olivares AI anzumelden, ist in diesem Build noch nicht enthalten. Ohne gebundenen Anbieter, ohne Anmeldung über Olivares AI und ohne Anmeldung im Home-Verzeichnis öffnen Muse Code, Qwen Code, Mistral Vibe, Kimi Code und GitHub Copilot keine Sitzung und verlangen eine Anmeldung. GLM Agent öffnet eine Sitzung auch ohne: Sein Schlüssel ist dann der, den `glm-acp-agent --setup` in diesem Home-Verzeichnis ablegt.

ACP ist das Agent Client Protocol. Das Fortsetzen nutzt die angebotene Resume-/Load-Fähigkeit des
Werkzeugs; ein Werkzeug ohne die nötige Fähigkeit lehnt ab, statt stillschweigend eine neue
Unterhaltung zu beginnen. Claude Code und Codex verwenden ihre nativen Sitzungs- bzw.
Thread-Kennungen. Eine Übergabe exportiert die gespeicherte Unterhaltung als Kontext für eine neue
Sitzung; sie überträgt weder das private Schlussfolgern des ursprünglichen Werkzeugs noch dessen
Zugangsdaten. Die Quellunterhaltung muss im autorisierten Werkzeug-Home verfügbar sein.

Nutzungsfenster sind Kontolimits, getrennt von den Beobachtungen zu Token und Kosten je Sitzung. Ein
fehlender Wert ist unbekannt, nie null. Die Skill-Bereitstellung für Cursor wird nicht unterstützt,
weil sich der Auffindungsvertrag der CLI und ihr Anmelde-Home mit dem aktuellen Adapter nicht sicher
kombinieren lassen. Cursor hat außerdem keine gesteuerte Bereitstellung eines Sitzungs-MCP.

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
| Codex | Ja, gebundener Endpunkt | Ja, die vom Hersteller dokumentierten Hosts |
| Grok Build | Keine Bindung eines Anbieterschlüssels | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |
| OpenCode | Ja, gebundener Endpunkt; nur Inventarnachweis | Ja, Anmelde-Hosts des erkannten Modellanbieters |
| Cursor CLI | Keine Bindung eines Anbieterschlüssels | Ja, vom Hersteller deklarierte Hosts; hinter dem Proxy wurde noch keine angemeldete Runde gemessen |
| Antigravity | Ja, Endpunkt von Google mit vom Server gehaltenem Schlüssel | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |
| Mistral Vibe | Ja, gebundener Endpunkt | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |
| Muse Code | Keine Bindung eines Anbieterschlüssels | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |
| Qwen Code | Ja, gebundener Endpunkt | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |
| Kimi Code | Ja, gebundener Endpunkt | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |
| GLM Agent | Ja, gebundener Endpunkt | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |
| GitHub Copilot | Keine Bindung eines Anbieterschlüssels | Keine deklarierten Hosts; seine Hosts sind nicht gemessen |

Sitzungen mit Anbieterschlüssel aller acht oben gebundenen Werkzeuge (sowie des Legacy-Treibers `gemini-cli`) heften den Credential-Header (`Authorization`, `X-Api-Key`, `X-Goog-Api-Key`, `Api-Key` sowie `?key=`-Abfrageprüfungen) an das Token der Sitzung, und der Proxy setzt den vom Server gehaltenen Schlüssel nur am gebundenen Endpunkt ein.
OpenCode lehnt einen Konto-Start ab, dessen Modell keine unterstützten Anbieter-Hosts erkennen lässt.
Eine Sitzung lädt Abhängigkeiten und erreicht Git-Remotes über das Netzwerk Ihrer Organisation; das
Veröffentlichen im Forge der Organisation mit deren Credential läuft über den serverseitigen
Veröffentlichungspfad. Ein Git-Worktree trennt Änderungen, teilt aber die Repository-Metadaten; er
ist keine Sicherheits-Sandbox.

## Modelldienste und leichtere Integrationen

Die übrigen im README genannten Werkzeuge liefern nicht alle einen verwalteten Agenten. In dieser
Tabelle gilt **Nein** für von Olivares AI verwaltete Funktionen, nicht für Funktionen, die ein
eigenständiges Werkzeug selbst bieten kann.

| Werkzeug | Tiefe | Verwaltete Sitzung | Hooks / Genehmigungen | Sitzungs-MCP | Skills | Fortsetzen | Übergabe | Nutzungsfenster | Sitzungsbegrenzung |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Ollama | Installierbarer lokaler Modelldienst; Nutzung über Codex oder OpenCode | Nein | Nein | Nein | Nein | Nein | Nein | Nein | Nein |
| llama.cpp (`llama-cpp`) | Einen installierten Modellserver starten/stoppen | Nein | Nein | Nein | Nein | Nein | Nein | Nein | Nein |
| vLLM (`vllm`) | Einen installierten Modellserver starten/stoppen | Nein | Nein | Nein | Nein | Nein | Nein | Nein | Nein |
| OpenHands | Connector / Inventar | Nein | Nein | Nein | Nein | Nein | Nein | Nein | Nein |
| Andere CLI-Agenten | Kein generischer Adapter für verwaltete Sitzungen | Nein | Nein | Nein | Nein | Nein | Nein | Nein | Nein |

Eine Verbindung zu einem lokalen Modell erbt die Fähigkeiten des Agenten, der es ansteuert. Wählen
Sie den erreichbaren Endpunkt und das getestete Modell unter **Werkzeuge → API-Schlüssel**; Ollama
braucht keinen Schlüssel. Siehe [Einen Anbieter hinzufügen](/de/how-to/add-a-provider/).

## Anleitung: Drei Agenten bei einer Aufgabe um die Wette laufen lassen

Verwenden Sie das, wenn Sie drei voneinander unabhängige Lösungen wollen. Sie bezahlen drei Läufe.
Melden Sie sich auf dem Engine-Host mit `olivares login` an und prüfen Sie dann `olivares tool ls`
und `olivares tool providers`. Installieren Sie Claude Code, Codex und OpenCode unter
**KI-Werkzeuge** und melden Sie sie an, oder konfigurieren Sie deren Anbieter. Bei mehreren Konten
hängen Sie an jeden Start `--account <account-name>` an. Starts mit Anbieterschlüssel, die ein
Modell brauchen, benötigen außerdem einen gespeicherten Standard oder `--model <tested-model-id>`.

Verwenden Sie den obersten Ordner eines sauberen Git-Repositorys mit mindestens einem Commit. Ersetzen
Sie `/path/to/project` unten durch seinen Pfad **auf dem Engine-Host**. Alle Worktrees müssen beim
selben Commit beginnen; diese Starts haben keinen Prompt, sodass noch nichts bearbeitet wird, bevor
die drei Worktrees existieren. Genehmigen Sie zuerst den Einrichtungsbefehl eines Ordners, falls er
einen hat. Führen Sie bei Compose die Befehle im Engine-Container aus, wie unter
[Eine Anbietersitzung betreiben](/de/how-to/operate-provider-sessions/) beschrieben.

```sh
olivares session start /path/to/project --tool claude --name race-claude --worktree --permission supervised
olivares session start /path/to/project --tool codex --name race-codex --worktree --permission supervised
olivares session start /path/to/project --tool opencode --name race-opencode --worktree --permission supervised
```

Wählen Sie unbenutzte Namen. Legen Sie eine Aufgabe mit einer beobachtbaren Abnahmeprüfung fest und
senden Sie sie an jede Sitzung. `--detach` kehrt nach der Annahme zurück, sodass sich die Runden
überlappen können.

```sh
prompt='Fix the failing parser case. Reproduce it first, make the smallest fix, run the affected tests, and report the commands and results. Do not commit or push.'
olivares session send race-claude "$prompt" --detach
olivares session send race-codex "$prompt" --detach
olivares session send race-opencode "$prompt" --detach
```

Öffnen Sie **Sitzungen** und dessen Parallelansicht, um den Unterhaltungen zu folgen und
Genehmigungen zu beantworten. Oder verwenden Sie `olivares session follow <name>` in getrennten
Terminals. Wenn jede Runde endet, vergleichen Sie `olivares session diff <name>`, die
Testnachweise und die Sitzungskosten. Wählen Sie eine Lösung nach Korrektheit und Wartbarkeit.
Stoppen Sie die anderen mit `olivares session stop <name>`; beim Stoppen bleibt ihre Arbeit für
das Review erhalten. Verwerfen Sie einen unterlegenen Worktree erst, wenn Sie ihn auf nützliche
nicht committete Arbeit geprüft haben. Diese Anleitung verwendet getrennte Starts; sie erfordert
keinen Fan-out-Befehl und führt den ersten fertigen Agenten nicht automatisch zusammen.

## Anleitung: Die gewählte Lösung prüfen und ausliefern

Beispiel: Wenn `race-codex` gewinnt:

1. Prüfen Sie `olivares session diff race-codex`. Öffnen Sie in der Konsole die geänderte Datei und
   senden Sie einen Zeilenkommentar zurück an diese Unterhaltung, oder senden Sie eine konkrete
   Anfrage mit `olivares session send race-codex "Handle empty input and rerun the parser test."`.
2. Lassen Sie eine zweite Person den entstandenen Diff und die tatsächliche Testausgabe prüfen. Für
   ein Agent-Review starten Sie eine eigene schreibgeschützte Sitzung auf dem Ordner des
   Gewinner-Worktrees, der im Sitzungsdetail steht. Geben Sie ihr die Abnahmekriterien; lassen Sie
   sie die Dateien des Gewinners nicht bearbeiten. Beheben Sie Befunde in der ursprünglichen Sitzung
   und wiederholen Sie dann die betroffenen Prüfungen.
3. Konfigurieren Sie ein Veröffentlichungsziel für den Arbeitsbereich der Sitzung, mit einem
   Repository-Credential, das zum Pushen und Öffnen eines PR berechtigt ist. Der Server braucht
   `git`; Ihr Olivares-AI-Benutzerprofil braucht für den Commit einen Namen und eine E-Mail-Adresse.
   Das Modell-Abonnement des Werkzeugs ist kein Repository-Credential. Wählen Sie das Ziel mit
   `--target <target-id>`, wenn mehrere existieren.
4. Stoppen Sie die gewinnende Sitzung mit `olivares session stop race-codex`, damit während des
   Commits keine Runde mehr bearbeiten kann. Ship committet nur die Änderungen dieser Sitzung
   (direkt aus dem geprüften Snapshot) und lässt alle übrigen Änderungen im Ordner uncommittet,
   mit einer Liste der ausgelassenen Dateien und dem Grund; manuelle Korrekturen im Ordner werden
   über den Git-Bereich committet. Eine Bearbeitung außerhalb von Olivares (z. B. in einem externen
   Editor oder Ihrem eigenen Terminal) während einer Runde oder kurz vor Abschluss des Snapshots am
   Rundenende zählt als Änderung dieser Runde. Vor dem Push zeigt Ship diesen Commit sowie alle
   bereits auf dem Branch vorhandenen Commits an, die nicht von dieser Sitzung stammen. Führen Sie den Ship-Befehl aus. Verlangt die
   Richtlinie eine Veröffentlichungsgenehmigung, endet er mit dem Exit-Code 11; eine zweite Person
   genehmigt unter **Genehmigungen**, danach führen Sie denselben Ship-Befehl erneut aus. Ein
   fehlendes Repository, ein fehlender Branch, ein fehlendes Credential oder Ziel ist eine zu
   behebende Ablehnung, keine Erlaubnis, die Richtlinie zu umgehen.

```sh
olivares session ship race-codex --title "Fix parser empty input" --body "Reproduces the empty-input failure, fixes it, and passes the parser tests."
```

Verwenden Sie einen Titel und Text, die zu Ihrer tatsächlichen Änderung und Ihren Nachweisen passen.
Ship committet, pusht und öffnet einen PR; es führt ihn nicht zusammen. Öffnen Sie den
zurückgegebenen PR, schließen Sie Review und Prüfungen des Repositorys ab und mergen Sie dann über
dessen normalen Prozess. Räumen Sie erst danach die Sitzungs-Worktrees auf. Das Aufräumen weigert sich,
nicht committete oder nicht gemergte Arbeit zu verwerfen, es sei denn, Sie genehmigen diesen Verlust
ausdrücklich.

## Quellen und Pflege

Diese Seite ist maßgeblich für den Vergleich der Integrationstiefe. Das README und die
Dokumentations-Startseite verlinken hierher. Prüfen Sie die Tabellen erneut, wann immer sich
Treiberregistrierung, Skill-Auffindung, Übergabe-Leser, Nutzungssonden oder die Richtlinie für
Netzwerk-Starts ändern:

- `core/driverfacts/facts.go`: Werkzeuge, Installer, Bindungen und Skill-Verzeichnisse.
- `cmd/olivares/sessionruntime.go` und `modules/sessions/driver_*.go`: registrierte Treiber,
  Genehmigungen und Aushandlung der Fortsetzung.
- `modules/sessions/child_launch.go` und `session_mcp_launch.go`: Hooks, Netzwerkrichtlinie und
  gesteuerte MCP-Bereitstellung.
- `modules/sessions/session_skills.go` und `session_handoff.go`: Skill-Bereitstellung und die
  ausdrückliche Menge der Exporter für Unterhaltungen.
- `cmd/olivares/internal/agenttoolsapi/providers_probe.go`: Sonden für Kontonutzung.
- [CLI-Referenz](/de/reference/cli/#command-olivares-session-start) und
  [Session-Runtime-API](/de/reference/session-runtime-api/): Befehlsoptionen, Berechtigungen und
  Lebenszyklusverträge. Zu Veröffentlichungszielen siehe
  [Gesteuerte Git-Veröffentlichung](/de/reference/modules/gitpublish/).
