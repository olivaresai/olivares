---
title: Einen Anbieter hinzufügen und Claude Code, Codex, Antigravity oder OpenCode starten
description: >-
  Registrieren Sie einen API-Schlüssel beim Server, testen Sie die
  Verbindung ohne etwas auszugeben, binden Sie ihn an ein Anbieterprofil und
  starten Sie die erste Sitzung — über die Konsole und über die CLI.
---

Diese Seite ist die erste Stunde der **Anbieter**-Ebene: wohin Ihr API-Schlüssel
gehört, woran Sie erkennen, dass er funktioniert, und wie eine Sitzung damit startet.

Eine Umgebungsvariable auf dem Server ist weiterhin eine Antwort auf die erste Frage,
und diese Variablen funktionieren weiterhin. Sie sind nicht mehr der einzige Weg, und sie
sind nicht mehr der Weg, mit dem eine neue Operatorin anfängt.

## Was die drei Wörter bedeuten

Je ein Satz, denn das Produkt hat sie vermischt, und die Ablehnungen, die es gibt,
benennen sie getrennt.

| Wort | Was es ist |
|---|---|
| **Anbieter** | Ein API-Schlüssel oder ein lokaler Modellendpunkt, eine optionale `base_url` und die Art (`anthropic`, `openai`, `xai`, `gemini`, `openai_compatible`, `ollama`). |
| **Anbieterprofil** | Eine Identität auf dieser Maschine: welche offizielle CLI läuft, und unter welchem Konfigurations- und Benutzer-Home. |
| **Sitzung** | Ein gestarteter Kindprozess, unter einem Profil, mit den Zugangsdaten eines Anbieters. |

## Erste Sitzung über die Konsole

Auf einer Neuinstallation kann eine Administratorin unter **Werkzeuge** auf **Anbieter** einen
Anthropic- oder OpenAI-Schlüssel oder einen Ollama-Endpunkt hinzufügen. Nach erfolgreichem
Verbindungstest bereitet Olivares AI jeweils Claude Code, Codex oder OpenCode vor: Es installiert
das Werkzeug bei Bedarf und ermittelt dessen Profil mit Home-Verzeichnissen innerhalb des
Datenvolumes. Wählen Sie **Neue Sitzung**, geben Sie einen Prompt ein und starten Sie. Es ist
kein Dateisystempfad erforderlich.

Schlägt die Vorbereitung fehl, bleibt der Anbieter gespeichert. **Einrichtung erneut versuchen**
verwendet das bereits installierte Werkzeug und das passende Profil weiter; der Schlüssel wird
nicht erneut abgefragt. Die Installation eines Werkzeugs setzt weiterhin die Berechtigung zur
Systemadministration voraus, und die Profilermittlung erfordert Schreibrechte für Profile. Die
Registrierung vorhandener Home-Verzeichnisse steht für fortgeschrittene Setups weiterhin zur
Verfügung. Vorhandene Werkzeug-Anmeldungen und Regeln zur Profilauswahl gelten unverändert.

## 1. Anbieter hinzufügen

### Über die Konsole

1. Öffnen Sie **Werkzeuge** in der oberen Leiste und wählen Sie **Anbieter**.
2. Wählen Sie **API-Schlüssel hinzufügen** in der Kopfzeile der Seite.
3. Wählen Sie den Anbieter, geben Sie ihm einen Namen, den Sie in einer Auswahl
   wiedererkennen, und fügen Sie den Schlüssel ein. Lassen Sie den Endpunkt leer,
   sofern Sie nicht auf Ihr eigenes Gateway zeigen; ein `openai_compatible`-Anbieter
   verlangt einen, weil es keinen offiziellen Endpunkt gibt, den man annehmen könnte.
4. Bestätigen Sie.

Die Engine versiegelt den Schlüssel im Ruhezustand und gibt einen Hinweis aus vier
Zeichen zurück. **Der Schlüssel wird nie wieder zurückgegeben**, auch nicht direkt
nach dem Schreiben. Wenn Sie ihn verlieren, wechseln Sie ihn: es gibt keinen Lesepfad,
der ihn wiederherstellt.

### Über die CLI

```sh
# Der Schlüssel wird von stdin gelesen. Er ist nie ein Flag-Wert: ein Flag legt die
# Zugangsdaten in der Shell-Historie und in der Prozesstabelle ab.
olivares provider add --kind anthropic --name "Anthropic (prod)" < key.txt

# Oder aus einer Umgebungsvariablen Ihrer eigenen Shell:
ANTHROPIC_KEY=sk-ant-... olivares provider add \
  --kind openai --name "Codex" --key-env ANTHROPIC_KEY
```

## 2. Verbindung testen

```sh
olivares provider test prv_01J8ABCDEF
```

Der Test fragt den Anbieter, welche Modelle er anbietet. **Er sendet keine Completion
und gibt nichts aus.**

Er antwortet eines von drei Dingen, und das sind drei verschiedene Fragen:

| Ergebnis | Was es bedeutet | Was zu tun ist |
|---|---|---|
| `ok` | Der Anbieter hat geantwortet und die Zugangsdaten akzeptiert. | Nichts. Binden Sie sie. |
| `refused` | Der Anbieter hat geantwortet und die Zugangsdaten abgelehnt. | Wechseln Sie den Schlüssel. |
| `unreachable` | Es kam keine Antwort. | Prüfen Sie Endpunkt, Netz und jeden Proxy. **Das sagt nichts über den Schlüssel** — erzeugen Sie ihn nicht neu. |

Ein Anbieter, den Sie nicht getestet haben, wird als **nicht getestet** angezeigt, nie
als funktionierend. Zugangsdaten zu registrieren ist eine Absicht; ein Test ist eine
Tatsache.

### Ein selbst gehostetes Modell prüfen

Führen Sie für einen selbst gehosteten `openai_compatible`-Anbieter ohne Hersteller-Preset
`olivares provider test <ref> --deep` aus. Das API-Äquivalent lautet
`POST /v1/m/sessions/providers/{ref}/test?deep=true`. Diese optionale Prüfung erzeugt Tokens
und kann Kosten verursachen: drei Anfragen mit jeweils höchstens 64 Ausgabe-Tokens innerhalb
des Zehn-Sekunden-Timeouts der Sonde. Legen Sie zuerst ein Standardmodell fest, falls der Server
mehr als ein Modell auflistet.

Die gespeicherte Beobachtung `capabilities` nennt das getestete Modell und meldet `tools`,
`streaming`, `usage` und `max_context`. Die Kontextlänge stammt aus den Metadaten
`max_model_len` oder `context_length` des Servers; null bedeutet unbekannt. Es handelt sich
nicht um ein gemessenes Maximum. Die Konsole zeigt diese Ergebnisse neben dem Standardmodell an.
Eine fehlgeschlagene Fähigkeitsprüfung endet mit Exit-Code 7. Fehlende Ergebnisse einer älteren
Engine enden mit Exit-Code 8. Reguläre Tests behalten ihre bestehenden Verbindungs-Exit-Codes
und senden keine Completion. Ein erneuter Test, das Ändern des Standardmodells, das Rotieren des
Schlüssels oder das Ändern des Endpunkts löscht die vorherige Fähigkeitsbeobachtung.

Die Tool-Prüfung bittet das Modell mit `tool_choice: auto`, eine harmlose Funktion aufzurufen.
Ein erzwungen benanntes Tool kann den automatischen Parser von vLLM umgehen und ein fehlendes
Setup-Flag verdecken. Wenn kein nutzbarer Tool-Aufruf beobachtet wird, prüfen Sie
`--enable-auto-tool-choice` und `--tool-call-parser` für das gewählte Modell. Siehe die
[vLLM-Dokumentation zu Tool-Aufrufen](https://docs.vllm.ai/en/latest/features/tool_calling/).
Keine zurückgegebene Funktion wird ausgeführt.

## 3. Profil registrieren und Anbieter binden

Explizit angegebene Home-Verzeichnisse müssen auf der Maschine, die die
Server ausführt, bereits existieren. Der Server validiert sie dort und
legt fehlende explizit angegebene Homes nicht an: ein leeres Ersatz-Home gäbe
einer Sitzung eine Anbieteridentität, die niemand konfiguriert hat.

```sh
olivares agent profile create \
  --driver claude \
  --config-home /home/ops/.claude \
  --user-home /home/ops \
  --name "Claude (work)" \
  --auth-source managed_injection \
  --provider prv_01J8ABCDEF
```

`--auth-source` entscheidet, woher die Anbieteridentität des Kindes kommt, und die
beiden Werte sind keine Rückfallkette:

- `provider_account_home` — die bereits in den Homes des Profils gespeicherte
  Anmeldung. Olivares AI injiziert nichts und liest diese Datei nie.
- `managed_injection` — Zugangsdaten, die die Engine liefert. Mit einem gebundenen
  Anbieter sind es dessen.

Die Abkürzung verbindet Erkennung, Registrierung und Anbieterbindung. Wenn weder
`--config-home` noch `--user-home` angegeben wird, verwaltet die Engine die
Home-Verzeichnisse. Ohne `--provider` wählt sie das Profil, das eine neue Sitzung
des Treibers verwenden würde; mit `--provider` erstellt sie ein Profil mit eigenen
Home-Verzeichnissen:

```sh
olivares agent deploy claude --provider prv_01J8ABCDEF
```

Installieren Sie das Werkzeug unter **KI-Werkzeuge**, bevor Sie diese Abkürzung
verwenden. Sie meldet Sie nicht bei Ihrem Anbieterkonto an.

Zum späteren Binden (oder Neubinden):

```sh
olivares provider bind prv_01J8ABCDEF --profile ppf_01J8ZZZZZZ
```

Die Engine lehnt Zugangsdaten ab, die der Treiber des Profils nicht lesen kann. Ein
OpenAI-Schlüssel auf einem Claude-Profil ist eine Ablehnung, die beide benennt — beim
Binden und noch einmal beim Start — und keine Sitzung, die mitten im Handshake
scheitert.

| Anbieterart | Treiber, die sie lesen | Mit eigener `base_url` |
|---|---|---|
| `anthropic` | `claude`, `opencode`, `kimi-code`, `glm-agent` | `claude`, `kimi-code`, `glm-agent` |
| `openai` | `codex`, `opencode`, `qwen-code` | `codex`, `qwen-code` |
| `xai` | `opencode` |  |
| `gemini` | `gemini-cli`, `antigravity` |  |
| `openai_compatible` | `codex`, `opencode`, `qwen-code`, `mistral-vibe`, `kimi-code`, `glm-agent` | `codex`, `qwen-code`, `mistral-vibe`, `kimi-code`, `glm-agent` |
| `ollama` | `codex`, `opencode`, `qwen-code` | `codex`, `opencode`, `qwen-code` |

Grok Build läuft nur mit seiner eigenen Anmeldung. Es kann nicht mit einem Schlüssel aus **Anbieter** laufen: Der Schlüssel bleibt auf dem Server, und die Anfragen von Grok Build laufen nicht über den Server. Verwenden Sie OpenCode mit einem `xai`-Schlüssel an der eigenen Adresse von xAI, oder melden Sie Grok Build unter **KI-Werkzeuge** an. In dieser Version läuft kein Werkzeug mit einem `xai`-Schlüssel mit eigener `base_url`.

Für `anthropic`, `openai` und `xai` akzeptiert OpenCode nur den eigenen Endpunkt des Anbieters: Lassen Sie `base_url` leer. Verwenden Sie `codex` für ein `openai_compatible`-Gateway und `codex` oder `opencode` für `ollama` sowie für einen lokalen `openai_compatible`-Server, dessen `base_url` einfaches `http` an einer Loopback- oder privaten Adresse ist, etwa `http://127.0.0.1:8080/v1` (vLLM, llama.cpp). Die `base_url` enthält `/v1`.

Antigravity, das Werkzeug von Google, verwendet einen `gemini`-Anbieterschlüssel an der
eigenen API-Adresse von Google; es akzeptiert keinen eigenen Endpunkt. Installieren Sie es
unter **KI-Werkzeuge** oder mit `olivares tool install antigravity`: Es kommt aus der
ACP Registry, so wie Google es veröffentlicht. Bei seiner eigenen Anmeldung bietet es ein
Google-Konto (`--method oauth-personal`, die Voreinstellung), Gemini Enterprise in Google
Cloud (`oauth-business`) und Vertex AI / Agent Platform (`agent-platform`) an. Die beiden Google-Cloud-Methoden brauchen zusätzlich
`--gcp-project <project>` und `--gcp-location <region>` (etwa `us-central1` oder `global`). Nachdem Sie
sich über den angezeigten Link angemeldet haben, fragt
`olivares tool login antigravity --account <name>` nach der Weiterleitungs-URL aus der
Adressleiste Ihres Browsers.

Gemini CLI verwendet ebenfalls einen `gemini`-Anbieterschlüssel an der eigenen API-Adresse
von Google; es akzeptiert keinen eigenen Endpunkt. Installieren Sie es unter
**KI-Werkzeuge** oder mit `olivares tool install gemini`. Das offizielle portable
Bundle benötigt Node.js 20 oder neuer auf dem Engine-Host. Beginnen Sie mit einem
API-Schlüssel. Seit dem 18. Juni 2026 funktioniert Gemini CLI mit einem bezahlten
Gemini-API-Schlüssel oder einem Gemini-Code-Assist-Konto der Standard- oder
Enterprise-Edition; kostenlose persönliche Google-Konten, Google AI Pro und Google
AI Ultra funktionieren nicht mehr. Für ein Code-Assist-Google-Konto legen Sie ein
Gemini-Profil an und verwenden `olivares tool login gemini --account <name>`; jedes
Profil hat ein eigenes natives `.gemini`-Authentifizierungs-Home. API-Schlüssel-Profile
lehnen widersprüchliche native Google-, Vertex- oder Gateway-Einstellungen ab, statt
eine andere Identität zu wählen.

## 4. Die erste Sitzung starten

```sh
olivares agent workspace add /srv/projects/platform-api --name platform-api --mode ro --dlp deny
olivares agent session create \
  --name platform-api-1 \
  --workspace ws-123 \
  --provider-profile ppf_01J8ZZZZZZ
olivares agent session attach run-123
```

`--provider-profile` wählt ein Profil ausdrücklich aus. Wenn profilbasierte Starts
aktiviert sind, ermittelt die Engine beim Weglassen ein Profil für das
Standardwerkzeug Claude Code: Sie verwendet ein passendes vorhandenes Profil oder
erstellt eines für die eigene Anmeldung des Werkzeugs, andernfalls für einen
kompatiblen Anbieterdatensatz. Dafür ist `sessions:profile:write` erforderlich; ohne
diese Berechtigung wählen Sie ein Profil ausdrücklich aus. Ablehnungen bei der
Profilermittlung und beim Start gelten weiterhin.

In der Konsole ist derselbe Weg **Einstieg → Agenten und erste Sitzung** oder
**Sitzungen → Neue Sitzung**.

## Wechsel und Widerruf

```sh
olivares provider rotate prv_01J8ABCDEF < new-key.txt   # versiegelt neu
olivares provider rm prv_01J8ABCDEF --yes               # unumkehrbar
```

Der Wechsel ersetzt den Wert unter derselben Referenz, also funktionieren alle
gebundenen Profile weiter und der **nächste** Start verwendet den neuen Schlüssel. Eine
bereits laufende Sitzung behält die Zugangsdaten, mit denen sie gestartet ist. Der
vorherige Verbindungstest wird gelöscht: ein Urteil über Zugangsdaten, die es nicht
mehr gibt, belegt nichts über die, die sie ersetzen.

Der Widerruf zerstört den versiegelten Wert und verweigert jeden künftigen Start
**namentlich**. Der Datensatz und die Bindungen bleiben absichtlich erhalten: ein
Profil, das stillschweigend nichts mehr benennt, läse sich als ein Profil, das niemand
konfiguriert hat. Ein Widerruf hier widerruft den Schlüssel nicht beim Anbieter; das
tun Sie in dessen eigener Konsole.

## Eine lokale Modell-Laufzeit auf dem Olivares AI Server

Auf dem Olivares AI Server (der Appliance, SELinux enforcing) erreicht eine Sitzung, die an einen Anbieter auf einer Loopback-Adresse gebunden ist, ihn nur auf einem Port, den die Richtlinie für lokale Modell-Laufzeiten kennzeichnet: 11434 (Ollama), 1234 (LM Studio), 8000 (vLLM) und 8080 (`llama-server` von llama.cpp). Für eine Laufzeit auf einem anderen Port kennzeichnen Sie ihn einmalig als root:

```bash
semanage port -a -t olivares_model_runtime_port_t -p tcp 11435
# If the base policy already labels that port (semanage port -l | grep -w 11435), modify it instead:
semanage port -m -t olivares_model_runtime_port_t -p tcp 11435
```

Bis dahin startet die Sitzung nicht, und ihre Fehlermeldung nennt diesen Befehl.

## Was die Engine ablehnt, und warum

| Sie sehen | Es bedeutet |
|---|---|
| `provider credentials cannot be stored on this deployment` | Es ist kein versiegelter Tresor verdrahtet. Die Engine verweigert das Speichern eines Schlüssels, statt einen zu speichern, den sie nicht schützen kann. |
| `the provider connection test is not available` | Es ist keine Sonde verdrahtet. **Das Starten ist nicht betroffen.** |
| `a … credential is not readable by driver …` | Art und Treiber passen nicht zusammen. Siehe die Tabelle oben. |
| `the provider this profile is bound to is revoked` | Binden Sie einen aktiven Anbieter. |
| `this launch has two endpoints` | Das Inferenz-Gateway der Installation und die eigene `base_url` des Anbieters gelten beide. Entfernen Sie eines; die Engine wählt nicht. |
| `the registered provider credential could not be opened` | Der Start wird verweigert. **Er fällt nicht auf Zugangsdaten des Hosts zurück** — das würde Ihre Sitzung auf einem Konto ausführen, das Sie nicht gewählt haben. |

## Die Umgebungsvariablen, und wo sie weiterhin gelten

Für Claude-Profile mit `managed_injection`, die keinen Anbieter nennen, liefert
`OLIVARES_SESSION_RUNTIME_WIF` oder `OLIVARES_SESSION_RUNTIME_TOKEN_FILE` die
Inferenz-Zugangsdaten des Hosts. Ein Profil mit einem gebundenen Anbieter nutzt
dessen Zugangsdaten; bei einem Fehler wird der Start ohne Fallback verweigert.
Ein Profil mit `provider_account_home` nutzt die autorisierte Anmeldung des Tools
und benötigt keine der beiden Variablen.

## Verwandt

- [Anbieter und Tools](/reference/providers-and-tools/)
- [Eine Anbieter-Session betreiben](/de/how-to/operate-provider-sessions/)
- [Ihre erste Stunde](/de/how-to/first-hour/)
- [CLI-Referenz](/de/reference/cli/)
