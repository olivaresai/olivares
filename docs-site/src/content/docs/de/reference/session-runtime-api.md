---
title: Session-Runtime-API (offizielle CLIs)
description: >-
  Olivares AI Community-HTTP-Oberfläche zum Auflisten, Anhängen, Speisen und Stoppen eigener
  Claude-Code-, Codex- und Grok-CLI-Prozesse. Berechtigungen, Stdio-E/A, Resume und Reconnect.
---

Der Server **startet die Anbieter-CLI**. Sie ersetzt Claude Code, Codex
oder Grok Build nicht. Sitzungen und Terminals sind ein Modul dieses Produkts,
nicht das Produkt.

Diese Seite dokumentiert die Olivares AI Community-Operate-Routen unter
`/v1/m/sessions/runs`. Sie stehen im
[beta-OpenAPI-Dokument](/reference/api-beta/). Der Driver-Vertrag und das
Transport-Verfahren, das jede Start-Form braucht, stehen am Ende dieser Seite.

## Editionsgrenze

| Edition | Was sie tut | Was sie nicht tut |
|---|---|---|
| **Olivares AI Community (diese Seite)** | Eigenes lokales Kind: Start, stdin/stdout/stderr, Attach mit Cursor, Resume der exakten Konversation, Reconnect eines lebenden Streams, Stop mit beobachtetem Exit-Status. Sitzungszeilen und Evidenz bleiben in Modul II. | Olivares-AI-Engineer-Engine mit mehreren Panes, Cockpit-Pane-Eingabe, xterm-UI-Chunk und der mTLS-Listener für andere Maschinen (Olivares AI Business) |
| **Olivares-AI-Engineer-Overlay** | Kommerzielle session-cockpit-Engine (Panes, Aufzeichnungs-Ledger; der Listener für andere Maschinen ist Olivares AI Business). Routen unter `/v1/m/session-cockpit/`, wenn das Modul vorhanden ist. | Ersetzt `/v1/m/sessions/runs` nicht |

Ein Olivares AI Community-Build beantwortet den Overlay-Namespace durch **Abwesenheit**
(404). Es gibt keinen 501-Stub.

Der Claude-Code-Hook-Pfad bleibt `olivares claude-hook` (PreToolUse-PEP). Das ist
Beobachtung und Durchsetzung, keine Ersatz-CLI.

## Berechtigungen

Benutzerdefinierte Rollen können `sessions:stop:write` oder `sessions:output:read` getrennt vergeben. Stoppen verleiht keine Eingabe-, Resume- oder Git-Schreibberechtigung. Gespeicherte benutzerdefinierte Rollen, Berechtigungsgruppen und Cedar-Richtlinien behalten ihre bisherige Abdeckung: `sessions:run:write` schließt Stoppen ein, und `sessions:run:read` schließt die Ausgabe ein. Cedar-Richtlinien erhalten auf den aufgeteilten Routen standardmäßig die ursprüngliche Aktion und `context.permission`, auch bei Platzhalter- und Negativbedingungen. Eine Richtlinie, die ihre Aktion oder `context.permission` ausdrücklich mit der engeren Ersatzberechtigung vergleicht, verwendet die neue Berechtigung. Nicht damit zusammenhängende Ressourcenzeichenfolgen schalten sie nicht um. Verwenden Sie die engeren Berechtigungen für unabhängige Vergaben. Der Zugriff auf die Ausgabe ist privilegiert: Editoren, Administratoren und Eigentümer besitzen ihn standardmäßig.

Für die Helpdesk-Arbeit erlaubt `authenticator:write` das Zurücksetzen des TOTP eines Mandantenmitglieds auf AAL3, vorbehaltlich der bestehenden Prüfungen zu geteilten Konten und Mandanten-Custody. Es gewährt keine Schreibrechte für Mitgliedschaften oder Einladungen. `audit:read`, `authz:read` und `accessgraph:read` lassen sich ebenfalls einzeln vergeben. Diese Kernfähigkeiten erfordern den Mandantenbereich; sie sind keine Knoten des Workspace-Baums. Eine Vergabe im Mandantenbereich kann einen benannten Benutzer autorisieren, der kein Mandantenmitglied ist.

`user:read`, das Mitgliederverzeichnis der Organisation (`GET /v1/members`), lässt sich ebenso vergeben, damit ein Helpdesk die Person findet, die es unterstützt; kein anderes Verb auf Benutzern, Mitgliedschaften oder Einladungen wird damit vergebbar. In Olivares AI Business listet `sessions:oversight:read` (Administratoren und Eigentümer haben es, jede Rolle kann es erhalten) die Sitzungen anderer Personen der Organisation und liest, was jede ist: wer welches Werkzeug in welchem Ordner gestartet hat, ihr Zustand und ihre Zeiten. Mit `sessions:stop:write` stoppt es sie auch. Es liest keine ihrer Transkripte, Ausgaben, Änderungen oder Dateien und tippt nichts in sie ein; jeder Stopp damit wird als `sessions.run.oversight_act` aufgezeichnet. Ohne es stoppt `sessions:stop:write` nur die Sitzungen, die die Person bereits lesen kann, und jede andere Sitzung antwortet mit 404, wie eine unbekannte.

Bestehende Durchsetzung auf den Modulrouten:

| Berechtigung | Routen |
|---|---|
| `sessions:run:read` | `GET /runs`, `GET /runs/{ref}`, `POST /runs/{ref}/pin`, `DELETE /runs/{ref}/pin`, `GET /push/key`, `POST /push/subscriptions`, `DELETE /push/subscriptions/{id}`, `GET /email` |
| `sessions:output:read` | `GET /runs/{ref}/events`, `GET /runs/{ref}/attach`, `GET /runs/{ref}/changes`, `GET /runs/{ref}/changes/file`, `GET /runs/{ref}/git`, `GET /runs/{ref}/diff`, `GET /runs/{ref}/diff/file`, `GET /runs/{ref}/checkpoints`, `GET /runs/{ref}/handoff`, `GET /runs/{ref}/activity`, `GET /runs/{ref}/activity/agents/{agent}`, `GET /runs/{ref}/activity/agents/{agent}/stream`, `GET /runs/{ref}/messages`, `GET /runs/{ref}/attachments/{id}` |
| `sessions:run:write` | `POST /runs`, `POST /runs/{ref}/checkpoints/{seq}/rewind`, `POST /runs/{ref}/input`, `POST /runs/{ref}/interrupt`, `POST /runs/{ref}/resume`, `POST /runs/{ref}/move`, `POST /runs/{ref}/handoff`, `POST /runs/{ref}/switch`, `PUT /runs/{ref}/name`, `POST /runs/{ref}/title`, `POST /runs/{ref}/archive`, `DELETE /runs/{ref}/archive` |
| `sessions:stop:write` | `POST /runs/{ref}/stop` |
| `sessions:run:admin` | `POST /runs/{ref}/cleanup`, `DELETE /runs/{ref}` |

Viewer können Sitzungen auflisten und für sich anheften. Erstellen und Eingaben erfordern `sessions:run:write`; Stoppen erfordert `sessions:stop:write`. Die Ausgabe einer Sitzung erfordert jetzt `sessions:output:read`, das Editoren, Administratoren und Eigentümer besitzen. Viewer behalten Auflistung, Metadaten und persönliche Markierungen, verlieren aber Ereignisse, Anhänge, Transkripte, Handoff-Zusammenfassungen sowie Datei- oder Git-Inhalte, solange ihnen der Ausgabezugriff nicht ausdrücklich gewährt wird. Der Autorisierer auf der Route ist der Durchsetzungspunkt; eine fehlende Berechtigung ergibt 403.

Gespeicherte ABAC-Verbote schränken weiterhin sowohl die ältere Sitzungsberechtigung als auch ihre neue Ausgabe- oder Stopp-Berechtigung ein. OPA wertet jede aufgeteilte Anfrage zweimal aus: einmal mit `input.permission` auf der neuen Berechtigung und einmal mit dem älteren Wert. Beide Ergebnisse müssen erlauben; Fehler und undefinierte Entscheidungen verweigern weiterhin. Ressourcenidentität und übrige Anfrageattribute bleiben unverändert.

Gespeicherte Listen von benutzerdefinierten Rollen und Berechtigungsgruppen behalten beim Upgrade ihre ausdrückliche ältere Sitzungsabdeckung. Neu verfasste Listen sind exakt: `sessions:run:read` listet Sitzungen auf, ohne die Ausgabe zu lesen. Eingebaute Viewer-Vergaben nutzen dieselbe Grenze; Editoren können `sessions:output:read` aus einer benutzerdefinierten Rolle entfernen. Ein Ressourcenklassenfilter `sessions:run` schließt Ausgabe- und Stopp-Berechtigungen ein, die die Rolle bereits besitzt; er fügt keine von beiden hinzu. Von Hand geschriebene Cedar-Richtlinien behalten die älteren Eingaben, solange sie die neue Berechtigung nicht nennen, auch über `!=` oder ein passendes `like`-Muster. Eine deklarierte Cedar-Aktion wie `run:stop` bleibt unverändert, während die Kompatibilität für `context.permission` gilt.

## Routen, die die Konsole liest

Basis: `/v1/m/sessions`. Authentifizieren. `X-Olivares-Tenant` senden.

| Methode | Pfad | Ergebnis |
|---|---|---|
| `GET` | `/runs` | Seite verwalteter Läufe. Optional `state`, `live_ref`, `claude_session_id` (legacy) |
| `GET` | `/runs/{ref}` | Ein Lauf. `state` ist abgeleitet. `exit_code` ist beobachtet. Kein erfundenes Success-Feld. `archived_at` (RFC 3339, UTC) ist vorhanden, solange die Sitzung archiviert ist |
| `GET` | `/runs/{ref}/events` | Lebenszyklus-Evidenzzeilen |
| `GET` | `/runs/{ref}/attach?from={seq}` | SSE: `output`-Rahmen, `lag`, wenn der Ring unter dem Cursor verdrängt hat, `end` oder eine not-live-`notice`. Eine Grok-, OpenCode- oder Antigravity-Sitzung, die nach einem Start eines Laufs mit Vault-Secrets, einem Repository-Credential, einem verwalteten Credential oder einem Package-Registry-Token fortgesetzt wird, streamt nicht die Konversation, die ihr Tool beim Resume wiedergibt, und meldet dies in einem einzigen `olivares_notice`-Rahmen (`history_withheld`). Mit `history=1` liest die Engine eine gespeicherte Konversation, die sie nicht lesen kann, weil der Start einer Sitzung das Home des Tools belegt, bis zu sechsmal erneut; jedes Warten meldet ein `history_wait`-Ereignis (`retry_after` in Sekunden und `try`) vor dem Verlauf |
| `POST` | `/runs/{ref}/input` | stdin. Stream-json nutzt `line`/`message`. Codex/Grok nutzen `text`. 202 `{accepted:true}`. Eine Sitzung im Zustand `stopped` startet zuerst wieder (`woke:true`) oder behält die Nachricht in ihrer Warteschlange, bis eine Genehmigung den Start erlaubt. Siehe Eine Nachricht an eine gestoppte Sitzung |
| `POST` | `/runs/{ref}/stop` | SIGTERM, dann SIGKILL der Prozessgruppe. Beobachteter Exit-Status auf der Zeile |
| `POST` | `/runs/{ref}/resume` | Neue Prozessgeneration. Exakte gespeicherte Konversation. Kein stiller Fallback auf eine neue Konversation |
| `POST` | `/runs/{ref}/interrupt` | Aktiven Turn abbrechen. Der Prozess bleibt |
| `POST`, `DELETE` | `/runs/{ref}/pin` | Sitzung für den Aufrufer anheften oder lösen. Der Pin gehört dem Aufrufer und folgt ihm in einen anderen Browser oder auf eine andere Maschine; er ändert nie die Liste einer anderen Person. Beide Aufrufe sind idempotent und antworten 200 `{run_ref, pinned, pinned_at}`. Eine Person behält höchstens 20 Pins: Beim Anheften eines 21. verschwindet der älteste. Das Freigeben oder Löschen einer Sitzung entfernt jeden Pin darauf. `GET /runs` und `GET /runs/{ref}` tragen das eigene `pinned` und `pinned_at` des Aufrufers; `GET /runs` liefert außerdem die angehefteten Sitzungen des Aufrufers, die außerhalb seiner Seite liegen (höchstens 20 Zeilen über `limit` hinaus; `pagination=cursor` fügt keine hinzu, da es jede Sitzung ohnehin einmal erreicht). Ein Pin gehört zu dem Credential, das ihn gesetzt hat: Die Konsole einer Person und ihre `olivares login`-Sitzungen teilen sich die Pins, ein API-Token behält seine eigenen. Eine freigegebene Sitzung antwortet 409 |
| `POST`, `DELETE` | `/live/by-id/{live_ref}/pin` | Derselbe Pin für eine Sitzung, die Olivares nur beobachtet (eine Live-Zeile, die zu keinem Lauf gehört), unter `sessions:live:read`. Antwortet 200 `{live_ref, pinned, pinned_at}`, in beide Richtungen idempotent. Beobachtete und gestartete Pins teilen sich eine Reihenfolge und das Limit von 20; ein Pin auf eine Sitzung, die inzwischen verschwunden ist, geht, wenn das Limit erreicht wird. `GET /live`, `GET /live/{ref}` und `GET /live/by-id/{live_ref}` tragen das eigene `pinned` und `pinned_at` des Aufrufers, und `GET /live` liefert außerdem die angehefteten Sitzungen des Aufrufers, die außerhalb seiner Seite liegen. Eine Live-Zeile, die zu einem Lauf gehört, liest den Pin dieses Laufs; Anheften antwortet 409: Heften Sie stattdessen den Lauf an |
| `GET` | `/push/key` | Der Anwendungsserver-Schlüssel, mit dem sich ein Browser abonniert (`PushManager.subscribe`); antwortet 200 `{public_key}`. 503, wenn diese Engine kein Web Push hat |
| `POST` | `/push/subscriptions` | Den Browser des Aufrufers für Web Push registrieren: `{endpoint, keys: {p256dh, auth}}`, die Form einer `PushSubscription` des Browsers. Antwortet 200 `{id}`, den hexadezimalen SHA-256 des Endpunkts; registriert sich derselbe Browser erneut, werden seine Schlüssel aktualisiert. Der Endpunkt muss `https` auf Port 443 sein und ein Name, nie eine Adresse (sonst 400). Er gehört dem Aufrufer, wie ein Pin: Eine Sitzung von ihm, die eine Genehmigung anfordert oder endet, außer durch seinen eigenen Stopp, wird an ihn gepusht, an den Browser verschlüsselt (RFC 8291) und mit dem VAPID-Schlüssel der Engine signiert (RFC 8292). Eine Person behält höchstens 10 Browser: Der älteste verschwindet, wenn sich ein 11. registriert. Ein Push-Dienst, der einen Browser nicht mehr kennt (404 oder 410), entfernt ihn |
| `DELETE` | `/push/subscriptions/{id}` | Einen der eigenen Browser des Aufrufers entfernen, über die `id`, die die Registrierung geantwortet hat. Idempotent: antwortet 204, ob er registriert war, schon weg war oder jemand anderem gehört |
| `GET` | `/email` | Wohin die Sitzungs-E-Mails des Aufrufers gehen: 200 `{address}`, die Adresse seines eigenen Kontos (leer, wenn das Konto keine hat). Eine seiner Sitzungen, die eine Genehmigung anfragt oder endet, wird für jedes Ereignis dorthin gemeldet, das er in der Spalte E-Mail unter Einstellungen › Benachrichtigungen eingeschaltet hat (standardmäßig aus), nie während seiner Ruhezeiten, über das E-Mail-Ziel, das das Deployment für Einladungen verwendet (`OLIVARES_INVITE_MAIL_DESTINATION`, keinem Mandanten zugeordnet, mit `--public-url`). 503, wenn dieser Server keine E-Mail-Einstellungen hat. Über das Ziel wird nichts geantwortet |
| `POST`, `DELETE` | `/runs/{ref}/snooze` | Sitzung für den Aufrufer bis zu einem Zeitpunkt zurückstellen oder die Zurückstellung beenden. `POST` nimmt `{until}`, eine RFC-3339-Zeit in der Zukunft (sonst 400); ein zweites `POST` verschiebt sie. Die Zurückstellung gehört dem Aufrufer, wie der Pin: Die Konsole nimmt die Sitzung bis `until` aus dessen Liste heraus, und keine andere Liste ändert sich. Beide Aufrufe antworten 200 `{run_ref, snoozed_until?, done, unread}`. `GET /runs` und `GET /runs/{ref}` tragen das `snoozed_until` des Aufrufers nur, solange die Zurückstellung läuft. Das Freigeben oder Löschen einer Sitzung entfernt jede Zurückstellung darauf. Eine freigegebene Sitzung antwortet 409 |
| `POST`, `DELETE` | `/runs/{ref}/done` | Sitzung für den Aufrufer als erledigt markieren oder die Markierung entfernen. Die Konsole legt eine erledigte Sitzung in der Liste dieser Person unter Früher ab. Beide Aufrufe sind idempotent und antworten 200 `{run_ref, snoozed_until?, done, unread}`. `GET /runs` und `GET /runs/{ref}` tragen das `done` des Aufrufers. Das Freigeben oder Löschen einer Sitzung entfernt jede Markierung darauf. Eine freigegebene Sitzung antwortet 409 |
| `POST`, `DELETE` | `/runs/{ref}/unread` | Sitzung für den Aufrufer als ungelesen (`POST`) oder gelesen (`DELETE`) markieren. Der Lesestatus gehört dem Aufrufer, wie die Anheftung: Eine Sitzung ist ungelesen, wenn sie nach dem Zeitpunkt, an dem der Aufrufer sie zuletzt gesehen hat, etwas getan hat. Die Konsole sendet `DELETE`, wenn sie eine Sitzung öffnet; `POST` lässt die Sitzung ungelesen erscheinen, was auch immer sie getan hat. Beide Aufrufe sind idempotent und antworten 200 `{run_ref, snoozed_until?, done, unread}`. `GET /runs` und `GET /runs/{ref}` tragen das `unread` des Aufrufers. Eine Sitzung, die niemand geöffnet oder markiert hat, hat keine Bezugsmarke und gilt als gelesen. Das Freigeben oder Löschen einer Sitzung entfernt jede Markierung darauf. Eine freigegebene Sitzung antwortet 409 |
| `GET`, `POST`, `PUT` | `/runs/{ref}/queue` | Die Nachrichten, die für die Sitzung bereitstehen, während ihr Werkzeug arbeitet. `GET` antwortet `{run_ref, items, hold?, can_steer}`: die Nachrichten in Sendereihenfolge (`id`, `text`, `queued_by`, `queued_at`), warum die erste noch nicht gegangen ist (`hold`: `turn`, `approval`, `limit` oder `stopped`; fehlt, wenn sie sofort geht) und ob das Werkzeug eine Nachricht in einen laufenden Durchgang aufnimmt (`can_steer`). `POST` nimmt `{text}` und antwortet 201 mit der Nachricht; ist die Sitzung nicht beschäftigt, wird sie sofort gesendet. `PUT` nimmt `{ids}`, jede Nachricht einmal in der neuen Reihenfolge (sonst 400), und antwortet mit der Warteschlange. Die Warteschlange liegt auf dem Server, übersteht ein Neuladen und erscheint auf jedem Gerät. Endet ein Durchgang, wird die erste Nachricht einmal über die Eingabe der Sitzung gesendet; eine gestoppte, unterbrochene oder durch ein Limit gehaltene Sitzung und eine, die auf eine Genehmigung wartet, behalten die Warteschlange. Gleiche Schreibberechtigung und Editionsregel wie `/input`; eine von einem Arbeitsvorgang gestartete und eine freigegebene Sitzung antworten 409. Das Freigeben einer Sitzung verwirft ihre Warteschlange, und die Antwort von `POST /runs/{ref}/cleanup` führt die verworfenen Nachrichten als `discarded_queue` auf |
| `PATCH`, `DELETE` | `/runs/{ref}/queue/{id}` | Den Text einer Nachricht in der Warteschlange ändern (`{text}`, 200 mit der Nachricht) oder sie ohne Senden aus der Warteschlange nehmen (200 mit der Warteschlange). Eine Id, die nicht in der Warteschlange ist, antwortet 404 |
| `POST` | `/runs/{ref}/queue/{id}/steer` | Eine Nachricht aus der Warteschlange jetzt über die Eingabe der Sitzung senden: in den laufenden Durchgang, wenn das Werkzeug das annimmt (`can_steer`), sonst als nächste Nachricht. Die Nachricht verlässt zuerst die Warteschlange und geht daher einmal; eine Ablehnung, bevor etwas geschrieben wurde, legt sie zurück. Antwortet 202 `{accepted}`. Ein Werkzeug, das keine Nachricht in einen laufenden Durchgang aufnimmt, antwortet 409, solange der Durchgang läuft |
| `PUT` | `/runs/{ref}/name` | Body `{name}`. Benennt die Sitzung um. Der Name wird getrimmt; ein leerer Name löscht ihn, und Clients greifen auf ihre eigene Benennung zurück. Mehr als 200 Zeichen, ein Steuer- oder unsichtbares Zeichen (Format-, Zeilen- oder Absatztrenner: Leerzeichen ohne Breite, Richtungsüberschreibungen) oder ein fehlendes `name` ergeben 400; ein Name, den eine nicht bereinigte Sitzung bereits trägt, ergibt 409. 200 Lauf. Der Name gehört der Sitzung, daher sieht ihn jeder Leser. Im Audit-Ledger als `sessions.run.renamed` mit der Lauf-Referenz, nicht dem Namen, aufgezeichnet; ein Name, den die Sitzung schon trägt, ändert nichts und zeichnet nichts auf |
| `POST` | `/runs/{ref}/title` | Optionaler Body `{style, if_untitled}`. Schneidet den Titel der Sitzung aus der ersten Nachricht der Person, auf dem eigenen Host der Engine: Es wird kein Modell gefragt, also verlässt nichts den Provider der Sitzung, und eine Sitzung, die mit dem eigenen Konto der Person angemeldet ist, wird genauso betitelt wie eine mit Schlüssel. `style` ist `short` (28 Zeichen), `sentence` (60, der Standard; in der Konsole „Normal“) oder `long` (100); jeder andere Wert ergibt 400. `if_untitled: true` erzeugt nur für eine Sitzung ohne Namen und ohne Titel einen Titel und antwortet sonst mit dem unveränderten Lauf, ohne das Transkript zu lesen. 200 Lauf, mit `title`. Eine Sitzung, deren Transkript noch keine Nachricht der Person enthält, antwortet 409 und behält keinen Titel; ebenso eine Sitzung mit Vault-Secrets, einem Repository-Credential, einem verwalteten Credential oder einem Paketregister-Token, deren Transkript sich nicht als frei davon beweisen lässt, und eine Sitzung eines anderen Werkzeugs als Claude Code und Codex antwortet 422: Der Titel wird überall verweigert, wo die Unterhaltung nicht gelesen wird. Der Titel dient nur der Anzeige: Er ist nicht der Name und nie eine Adresse, sodass zwei Sitzungen einen teilen dürfen und eine Umbenennung ihm nie unterliegt. Es erfordert `sessions:run:write` und, weil er aus der Unterhaltung geschnitten wird, `sessions:output:read`; ein Aufrufer ohne Letzteres erhält 403. Der Titel sind die eigenen Worte der Person, daher tragen `GET /runs` und `GET /runs/{ref}` und die Antworten, die einen Lauf zurückgeben, `title` nur für einen Aufrufer, der `sessions:output:read` auf diesem Lauf besitzt, entschieden für jeden Lauf; jeder andere Aufrufer liest den Lauf ohne ihn. Im Audit-Ledger als `sessions.run.title_generated` mit der Lauf-Referenz und nicht dem Titel aufgezeichnet; das Schneiden zeichnet kein eigenes Lesen der Nachricht auf. |
| `POST`, `DELETE` | `/runs/{ref}/archive` | Archiviert die Sitzung oder hebt die Archivierung auf. Kein Body. 200 Lauf, mit `archived_at`, solange sie archiviert ist. Archivieren stoppt die Sitzung nicht und entfernt sie nicht. Die Markierung gehört der Sitzung, nicht dem Aufrufer: Sie ist für alle archiviert. `GET /runs` wird dadurch nicht eingeschränkt; jeder Client lässt archivierte Sitzungen aus seiner Liste weg. Beide Aufrufe sind idempotent: Das Archivieren einer archivierten Sitzung behält ihr `archived_at` und zeichnet nichts auf. Im Audit-Ledger als `sessions.run.archived` und `sessions.run.unarchived` aufgezeichnet |
| `POST` | `/runs/{ref}/move` | Body `{provider_profile_ref}`. Bindet eine gestoppte oder fehlgeschlagene Claude-Code-Sitzung an ein anderes Profil desselben Tools um und überträgt ihre Konversation. Startet nichts. 200 Lauf |
| `GET` | `/runs/{ref}/handoff` | Die Zusammenfassung, mit der ein Handoff beginnen würde: `summary`, `source_driver`, `turns`, `transcript_bytes`. Schreibgeschützt, im Audit-Ledger aufgezeichnet. Eine laufende Sitzung wird so gelesen, wie sie ist; eine, die noch nicht gestartet ist, antwortet 409 |
| `POST` | `/runs/{ref}/handoff` | Body `{provider_profile_ref, summary?, name?}`. Startet in diesem Profil eine neue Sitzung, die mit dieser verknüpft ist. 201 Lauf plus `summary_state` (und `first_turn`, wenn dieser nicht `delivered` ist); 202, solange der Start auf Genehmigung wartet |
| `POST` | `/runs/{ref}/switch` | Body `{model?, effort?, provider_profile_ref?, summary?, name?, work_lease_fence?, dry_run?}`, mit mindestens einem der ersten drei. Ändert das Modell, den Aufwand oder das Konto einer Sitzung. 200 `{mode_applied, allowed}` mit `run` oder `handoff`; 202, solange die Änderung auf eine Genehmigung wartet. Siehe Modell, Aufwand oder Konto ändern |
| `GET` | `/runs/{ref}/activity` | Was das Tool einer Claude-Code- oder Codex-Sitzung gerade tut, bei jeder Anfrage aus seiner eigenen nativen Aufzeichnung gelesen: `agents`, `tasks` (Befehle und Hintergrundarbeit), `files` (Pfad, `added`, `removed`, `created`), `todos`, `skills`, `mcp_servers`, `model`, `context_tokens`, das nullbare `context_window`, wenn das Tool es meldet, und `context_percent` (Prozentwert für Claude Code, null, wenn unbekannt), `compactions` und `transcript` (`read`, `pending`, bevor das Tool es geschrieben hat, `missing`, wenn es vorhanden sein sollte). Agents und Tasks sind `running`, `completed`, `failed`, `stopped` oder `scheduled`. Codex verwendet seine Rollout-Datei, ohne eine weitere App-Server-Instanz zu starten; Kontext-Tokens beschreiben die letzte Anfrage, nicht die kumulierte Nutzung. Schreibgeschützt; einmal je Leser und Sitzung alle 15 Minuten im Audit-Ledger aufgezeichnet. Ein nicht unterstütztes Tool antwortet 422; eine Sitzung, der Vault-Secrets, ein Repository-Credential oder ein verwaltetes Credential gegeben wurden, antwortet 409, ebenso eine Sitzung, die ein Package-Registry-Token verwendet hat, wenn sie gestoppt ist oder nach einem Resume läuft, das auf einen Start folgt, der eines verwendet hat |
| `GET` | `/runs/{ref}/activity/agents/{agent}` | Das Transkript eines Claude-Code-Subagents in einfachen Turns (`role`, `text`). Schreibgeschützt, im Audit-Ledger aufgezeichnet. 404 für einen unbekannten Agent. Codex meldet den Zustand von Kindern in der Activity-Antwort der Wurzel; Lesen von Kind-Transkripten wird nicht angeboten |
| `GET` | `/runs/{ref}/activity/agents/{agent}/stream?after={n}` | SSE: das Transkript eines Subagents, während sein Tool es schreibt, für Claude Code und Antigravity. Zuerst kommt `meta` (`run_ref`, `agent_id`, `driver`, `transcript_supported`). Danach kommen `line`-Events (`index`, `next`, `line`) und `context`, wenn sich Modell, Kontext, Skills oder MCP-Server des Agents ändern. `end` (`next`, `state` und `reason`, wenn es kein Transkript gibt) kommt, wenn der Agent oder seine Sitzung endet. `after` ist der erste zu sendende Eintrag, standardmäßig 0: Senden Sie nach einer getrennten Verbindung das letzte `next`. Bei einem anderen Tool ist `transcript_supported` `false`, und der Stream endet. Nur die Person, die die Sitzung gestartet hat, kann ihn lesen (404 für alle anderen). Im Audit-Ledger aufgezeichnet. Die 409-Antworten sind die von `GET /runs/{ref}/activity` |
| `GET` | `/runs/{ref}/messages` | Die Nachrichten einer Claude-Code- oder Codex-Sitzung, bei jeder Anfrage aus dem eigenen Transkript des Tools gelesen, seitenweise: `items` (`id`, `role` `user` oder `assistant`, `at`, `first_line`), `total`, `next`, `transcript` (`read`, `pending`, `missing`). Standardmäßig nur, was die Person gesendet hat; `role=all` fügt die Antworten des Tools hinzu. `q` behält Nachrichten, die diese Phrase irgendwo enthalten (ohne Beachtung der Groß-/Kleinschreibung, höchstens 256 Bytes); `at` (RFC 3339) behält Nachrichten zu oder nach diesem Zeitpunkt, daher ist das erste Element der Anker; `order` ist `asc` (Standard) oder `desc`, `limit` höchstens 200 und `cursor` die ID, ab der eine Seite fortsetzt (`next`); die Elemente sind immer vom ältesten zum neuesten sortiert. `id` liest eine Nachricht vollständig (`text` und `later_same`, wie viele spätere Nachrichten desselben Absenders ihre erste Zeile wiederholen; kein Filter gilt, und `total` ist die Nachrichtenzahl der Sitzung). `text=1` fügt jedem Eintrag der Seite `text` hinzu, auf 64 KiB je Nachricht begrenzt wie ein Lesen per `id`, und kein `later_same`; ein an dieser Grenze gekürzter Text endet auf ` [...]`, und sein Eintrag trägt `clipped: true`, auch beim Lesen per `id`; eine solche Seite enthält höchstens 50 Nachrichten; folgen Sie `next`, um eine ganze Konversation zu kopieren. Die `id` einer Nachricht ist ihre Position unter den Nachrichten der Sitzung und ändert sich nicht, wenn das Transkript wächst. Schreibgeschützt; einmal je Leser, Sitzung und 15-Minuten-Fenster im Audit-Ledger aufgezeichnet, als `sessions.run.messages`, ein Lesen mit `text=1` als `sessions.run.messages.text`. Ein nicht unterstütztes Tool antwortet 422; eine Sitzung, der Vault-Secrets, ein Repository-Credential oder ein verwaltetes Credential gegeben wurden, antwortet 409; eine unbekannte `id` 404; ein ungültiger Parameter 400 |
| `DELETE` | `/runs/{ref}` | Benötigt `sessions:run:admin`. Löscht den Datensatz einer freigegebenen Sitzung. Eine nicht freigegebene Sitzung antwortet 409 `session must be cleaned before delete (state=…)`. Im Audit-Ledger als `sessions.run.deleted` in der Transaktion des Löschens aufgezeichnet. Lässt sich das eigene Zuhause, in dem das Werkzeug der Sitzung seine Dateien ablegte, nicht entfernen oder liegt es unter keinem Ordner, von dem der Server belegen kann, dass er es enthält, wird die Sitzung trotzdem gelöscht: Das Zuhause bleibt, wie es ist, die Antwort enthält `home_left` `{path, reason}`, und der Audit-Eintrag nennt es (`home_left`, `home_left_reason`) |
| `POST` | `/forwarded-variables/mask` | Body `{names, dry_run}`. Benötigt Mandantenverwaltung. Maskiert die aktuellen Werte der genannten Variablen der Serverumgebung in den Werkzeugdateien der Zuhause, in denen die Sitzung einer anderen Person laufen kann. 200 `{masked, files, touched, unproven}`; ein Name, der nicht in der Umgebung steht, ein Wert unter 8 Zeichen oder ein absoluter Pfad antwortet 400 |
| `POST` | `/tool-file-masks/give-up` | Body `{run, dry_run}`. Benötigt Mandantenverwaltung. Gibt die Maskierung der Werkzeugdateien einer Sitzung auf, die nicht abgeschlossen werden kann (`run` ist die Referenz der Sitzung, oder `variables-forwarded-by-hand` oder `sessions-before-this-version`): maskiert noch einmal, was sich mit den versiegelt aufbewahrten Werten der Sitzung maskieren lässt, behält dauerhaft gelistet, was sie nicht belegen kann, und entfernt den Eintrag der Sitzung mit diesen Werten. 200 `{run, paths, listed, complete, removed}`; mit `dry_run` ändert sich nichts. 404, wenn keine Maskierung dieser Sitzung wartet, 409, solange die Sitzung läuft |
| `GET` | `/runs/{ref}/diff` | Worktree-Branch gegenüber seinem Ausgangspunkt: `branch`, `base`, `head` und geänderte `files` (`path`, `status`). 404 ohne Worktree |
| `GET` | `/runs/{ref}/diff/file?path=` | Text eines Pfads an `base` und `head` (`original`, `modified`, jeweils höchstens das Minimum aus `max_read_bytes` des Workspace und 64 KiB) |
| `GET` | `/runs/{ref}/checkpoints` | Was jeder Turn der Sitzung geändert hat, ältester Turn zuerst: `available`, `reason` (wenn nicht verfügbar) und `turns`, jeweils `{seq, prompt, clipped, at, open, files, truncated}` mit den Dateien (`path`, `status`: added, modified oder deleted), die der Turn geändert hat. Ein Turn beginnt mit jeder Nachricht, die das Werkzeug annimmt, solange kein Turn offen ist; der neueste (`open`) listet die bisherigen Änderungen des Ordners. Die Engine hält pro Turn einen Snapshot des Ordners in ihrem eigenen Datenverzeichnis, nie im Ordner, und liest aus dem Ordner nur seine Dateien und `.gitignore`: Dateien, die `.gitignore` nennt, leere Ordner und verschachtelte Repositorys sind nicht in einem Snapshot. `available` ist false, mit seinem `reason`, wenn der Knoten keine Checkpoints führt oder die Sitzung keinen lesbaren Ordner hat. Jeder Turn trägt außerdem `checkpoint`: `complete`, `delayed` (sein Snapshot hat die 400 ms überschritten, die eine Nachricht wartet, und wird noch erstellt; der Turn behält seine Nummer) oder `failed`, mit `checkpoint_reason`, wenn er `failed` ist. Ein verzögerter Snapshot behält eine Datei oder die Auflistung eines Ordners nur, wenn sie zuletzt mehr als 2 Sekunden vor der Nachricht geändert wurde, sodass eine spätere Änderung nie für die Version der Nachricht gehalten wird; ein Pfad, der in diesen 2 Sekunden geändert oder nach der Nachricht entfernt, ersetzt oder zu einem Repository gemacht wurde, macht den Turn zu `failed`. Ein Fork (`from_checkpoint`) und das Lesen einer Datei eines Turns (`side=start` oder `end`) eines verzögerten oder fehlgeschlagenen Turns antworten 409 `checkpoint_delayed` oder `checkpoint_failed`, wie es ein Rewind tut. Grenzen: Dies vertraut darauf, dass die Änderungszeit einer Datei von der Uhr dieses Servers auf derselben Basis wie der Zeitpunkt der Nachricht stammt, sodass eine spätere Änderung auf einem Netzwerkdateisystem, dessen Serveruhr mehr als 2 Sekunden nachgeht, oder wenn die Systemuhr des Servers nach der Nachricht um mehr als 2 Sekunden zurückgestellt wird, als älter durchgehen kann |
| `POST` | `/runs/{ref}/checkpoints/{seq}/rewind` | Body `{to}`: `start` setzt den Ordner der Sitzung so zurück, wie er vor Turn `seq` war, `end` so, wie er am Ende dieses Turns war, was einen Rewind rückgängig macht. 200 `{seq, to, files}`, jede Datei `restored` oder `removed`; Dateien außerhalb der Snapshots bleiben unberührt, und die eigene Unterhaltung des Werkzeugs wird nicht geändert. 409, solange die Sitzung an einem Turn arbeitet oder auf eine Genehmigung wartet, 403 für einen schreibgeschützten Ordner oder einen, der das Entfernen von Dateien nicht erlaubt, 422, wenn zu viele Dateien abweichen, um sie auf einmal zurückzusetzen. Im Audit-Ledger als `sessions.workspace.git-rewind` aufgezeichnet, bevor die erste Datei sich ändert. 409 `checkpoint_delayed`, solange einer der Checkpoints der Sitzung noch erstellt wird, und 409 `checkpoint_failed` für einen Turn, dessen Checkpoint fehlgeschlagen ist |
| `GET` | `/source-items?workspace_ref=&url=` | Das GitHub-Issue oder der Pull Request, den ein Start nennt: `url`, `kind`, `number`, `title`, `body`. Erfordert Mandantenadministration; gelesen mit der genehmigten Repository-Bindung dieses Workspace. Siehe Mit einem GitHub-Issue oder Pull Request starten |

Für Codex-Code-Mode-Aufrufe, deren Plan-Argumente nicht im Rollout erhalten bleiben, liest Activity zusätzlich die zuletzt von der Live-Bridge empfangene Benachrichtigung `turn/plan/updated`. Ein Neuladen des Browsers verwendet dieselbe serverseitige Sitzung; für eine Aktualisierung wird kein App-Server gestartet. Ist das Live-Handle weg, können nur noch Daten gelesen werden, die Codex selbst aufbewahrt.

Bei Claude Code stammt das Fenster aus dem nativen Result-Frame `modelUsage[model].contextWindow` und bleibt über Stopp und Reconnect erhalten. Eine passende, eindeutige Meldung liefert `context_percent` als `100 × context_tokens / context_window`; andernfalls sind beide Felder `null`, und CLI und Konsole zeigen Tokens mit einem Hinweis auf ein unbekanntes Fenster an. Ein neuer Start des Tools löscht die vorherige Fenstermeldung.

Workflow-Tasks können `workflow` enthalten: `run_id`, `name`, `duration_ms`, `agents_total`, `agents_done`, `agents_failed` und `phases`. Jede Phase hat `index`, `title`, optional `detail` und `state` sowie dieselben Agent-Zähler. Die Zähler beschreiben die bisher beobachteten Agents. Im Live-Betrieb beschreibt ein Phasenzustand beobachtete laufende oder fehlgeschlagene Agents. Der Abschluss eines Agents beweist nicht, dass das Skript seine Phase verlassen hat; deshalb markiert er die Phase nicht als abgeschlossen und kennzeichnet keinen aktuellen Skriptschritt. Die abschließende Workflow-Zusammenfassung liefert die abgeschlossenen Phasenzustände.

Live-Workflow-Snapshots stammen aus der Ausgabe `system/task_progress` von Claude Code, die sich den Attach-Stream teilt. Die abgeschlossene `workflows/<runId>.json` des Tools füllt die abschließende Zusammenfassung unter den Home-, Link- und Größenregeln des Transkripts. Lesevorgänge der Zusammenfassung sind auf 8 MiB je Datei und 64 MiB je Anfrage begrenzt; größere native Logs oder Ergebnisse machen die Zusammenfassung unlesbar, bewahren aber den verfügbaren Live-Fortschritt. Unlesbare Zusammenfassungen und Lücken im begrenzten Live-Puffer tragen zu `unreadable` bei.

### Eine Nachricht an eine gestoppte Sitzung

`POST /runs/{ref}/input` startet eine Sitzung im Zustand `stopped` wieder und gibt ihr dann die
Nachricht. Es ist der Start von `POST /runs/{ref}/resume`: dieselbe Sitzung, dieselbe Konversation,
dasselbe Profil und derselbe Ordner, mit denselben Prüfungen. Die Antwort ist 202
`{accepted:true, woke:true}`.

Wenn der Start eine Genehmigung braucht, wartet die Nachricht in der Warteschlange der Sitzung. Die
Antwort ist 202 `{accepted:false, waking:true, stashed:true, resume_approval_ref, approval_url}`, und
`Location` nennt die Genehmigung. Sobald sie erteilt ist, startet die Sitzung und erhält die Nachricht.
Wird sie abgelehnt, bleibt die Sitzung gestoppt und die Nachricht in der Warteschlange. Eine
Warteschlange mit 50 Nachrichten nimmt keine weitere an: Die Antwort ist 409.

Eine Nachricht startet keine Sitzung im Zustand `failed` (verwenden Sie `POST /runs/{ref}/resume`),
keine Remote-Control-Sitzung und keine Sitzung, die an ihrer Kostenobergrenze gestoppt hat. Die Antwort
ist 409. Auch eine Nachricht mit `work_lease_fence` startet keine Sitzung.

`hibernated` ist `true` bei einer Sitzung, die der Server gestoppt hat, um Speicher freizugeben. Kann
das Tool einer solchen Sitzung seine Konversation nicht fortsetzen, startet der Server das Tool ohne
sie. Der frühere Verlauf bleibt sichtbar, und ein `olivares_notice`-Frame (`resume_fallback_fresh`)
weist darauf hin.

### Modell, Aufwand oder Konto ändern

`POST /runs/{ref}/switch` ändert eine Sitzung, die läuft oder im Zustand `stopped` oder `failed` ist.
Jeder andere Zustand antwortet 409. Senden Sie nur, was sich ändert: `model`, `effort`,
`provider_profile_ref` oder mehrere davon. Der Rest bleibt, wie er ist; nur ein Konto mit einem
Standardmodell bringt dieses Modell mit. Nur die Person, die die Sitzung gestartet hat, kann sie
ändern. `mode_applied` in der Antwort sagt, wie die Änderung erfolgt:

| `mode_applied` | Wann | Was geschieht |
|---|---|---|
| `live_hot` | Die Sitzung läuft, und ihr Tool übernimmt die Änderung: das Modell bei Claude Code, Cursor CLI und Qwen Code, das Modell und den Aufwand bei Antigravity, Codex, OpenCode und GLM Agent | Die Änderung gilt ab der nächsten Nachricht. Nichts wird neu gestartet |
| `in_place_relaunch` | Ein anderes Claude-Code-Konto; eine Änderung, die das laufende Tool nicht übernimmt, etwa der Aufwand bei Claude Code; ein anderes Modell oder ein anderer Aufwand bei einer Sitzung, die nicht läuft | Das Tool startet mit derselben Konversation neu, in derselben Sitzung und im selben Ordner. Solange die Sitzung an einem Turn arbeitet oder auf eine Genehmigung wartet, ist die Antwort 409, und nichts ändert sich |
| `handoff_created` | Ein anderes Tool oder ein anderes Konto eines anderen Tools als Claude Code, sobald die Sitzung eine Konversation hat | Eine neue Sitzung startet aus `summary`, wie bei `POST /runs/{ref}/handoff`, und `handoff` in der Antwort beschreibt sie. Eine laufende Sitzung wird zuerst gestoppt. Nur aus einer Claude-Code-, Codex- oder OpenCode-Sitzung: Bei einem anderen Tool ist die Antwort 422 |

Mit `dry_run: true` ändert sich nichts. Die Antwort ist 200 mit `mode_applied` und `allowed`; ist
`allowed` `false`, nennen `refusal_code` und `refusal_reason` den Grund.

Wenn ein Neustart eine Genehmigung braucht, ist die Antwort 202, und `Location` nennt die Genehmigung.
Die Sitzung ist gestoppt, solange sie wartet. Sobald die Genehmigung erteilt ist, startet die Sitzung
mit der Änderung; wird sie abgelehnt, behält die Sitzung ihre früheren Einstellungen und bleibt
gestoppt. Eine `live_hot`-Änderung, die eine Genehmigung braucht, antwortet 409 `approval_required` und
ändert nichts: Senden Sie sie nach der Genehmigung erneut.

Bestätigt das laufende Tool ein neues Modell oder einen neuen Aufwand nicht rechtzeitig, ist die Antwort
504. Was das Tool dann verwendet, ist unbekannt, und das Audit-Ledger zeichnet das Ergebnis als unbekannt
auf.

Es gelten die Prüfungen eines Resume, und die Engine führt sie aus, bevor sie das Tool stoppt. Auch
diese Änderungen werden abgelehnt:

- 409 bei einem anderen Konto oder Tool, wenn der Sitzung Vault-Secrets, ein Repository-Credential, ein
  verwaltetes Credential oder ein Package-Registry-Token gegeben wurden.
- 409 `template_pins_model` oder `template_pins_effort`, wenn die Vorlage der Sitzung diesen Wert
  festlegt.
- 409 `work_bound_relaunch_unsupported`, wenn die Sitzung zu einer Arbeitsaufgabe gehört und ihr Tool
  neu starten müsste.
- 403 `data_class_exceeded`, wenn das Konto die Datenklasse des Ordners nicht zulässt.

Jede Änderung wird im Audit-Ledger als `sessions.run.switched` aufgezeichnet, mit altem und neuem
Konto, Modell und Aufwand.

### Eine Sitzung verschieben und per Handoff übergeben

Eine Sitzung läuft auf drei Wegen in einem anderen Konto weiter. Die oben beschriebene Änderung
(`POST /runs/{ref}/switch`) erledigt es in einem Aufruf; die Konsole bietet sie im Nachrichtenfeld
an. Die beiden anderen Wege bieten die Konsole sowie `olivares session move` /
`olivares session handoff` an. Ein Move trägt die gespeicherte
Konversation einer Claude-Code-Sitzung in ein anderes Profil desselben Tools; nur Claude-Code-Sitzungen können
daher verschoben werden. Ein Handoff startet eine neue Sitzung aus der Konversation einer Claude-Code-,
Codex- oder OpenCode-Sitzung.

Ein Lauf trägt `limit`, wenn sein Tool den letzten Turn an einem Limit beendet hat:
`{kind, resets_at, account_ref}`. `kind` ist `usage` (das Plankontingent des Kontos ist
aufgebraucht) oder `rate` (der Provider drosselt Anfragen). `resets_at` ist RFC 3339, vorhanden,
wenn das Tool meldet, wann das Limit aufgehoben wird, und fehlt andernfalls; `account_ref` ist
das Profil, unter dem der Turn lief. Claude Code liefert die Tatsache in seinem eigenen Ergebnis
(`api_error: usage_limit_reached` oder HTTP 429) und die Rücksetzzeit in seinem
`rate_limit_event`; Codex liefert sie in einem fehlgeschlagenen Turn vom Typ `usageLimitExceeded`
oder `rateLimitExceeded` und die Rücksetzzeit in den Fenstern von `account/rateLimits/updated`;
sind zwei Fenster aufgebraucht, wird das spätere Zurücksetzen aufgezeichnet, und eine
Rücksetzzeit, die mehr als ein Jahr in der Zukunft liegt, wird weggelassen. Das Ledger erhält ein
Event `limit_reached`, wenn die Tatsache erstmals aufgezeichnet wird; dieselbe erneut festgestellte
Tatsache fügt keines hinzu. Der nächste erfolgreiche Turn löscht `limit`, ebenso ein Wechsel zu
einem anderen Konto. Ein Ergebnis anderer Art setzt es nie.

`POST /runs/{ref}/move` behält dieselbe Sitzung bei. Es braucht eine Sitzung im Zustand
`stopped` oder `failed`, deren Konversation in ihrem Konto-Home liegt, und ein Zielprofil
desselben Tools, das ein Start unter ihm akzeptieren würde (aktiv, Umgebung dieses Knotens, eine
autorisierte Quelle). Die Engine kopiert genau diese eine Konversation, das Transkript samt seinen
Subagent- und Tool-Result-Dateien, in das Ziel-Home, niemals eine Anmeldung, eine Einstellung oder
eine andere Konversation, und bindet die Lauf-Zeile, die Live-Zeile und das Ledger in einer
Transaktion um. Der Lauf behält seine `run_ref` und seine Provider-Konversations-ID; das Ledger
erhält ein Event `moved`, dessen Detail beide Profile per Referenz nennt und die übertragenen
Dateien zählt, und eine fehlgeschlagene Sitzung behält ihren `reason`. Das Quell-Home wird nur
gelesen. Eine Ablehnung schreibt nichts und entfernt, was der Move angelegt hat:

- 409 für eine laufende Sitzung, eine Sitzung, der Vault-Secrets, ein Repository-Credential, ein
  verwaltetes Credential oder ein Package-Registry-Token gegeben wurden (was sie ausgegeben hat, lässt sich nicht als frei
  davon nachweisen), eine Zeile, deren Home ihr Profil nicht besitzt, eine Konversations-ID, die
  unter dem Ziel bereits an eine andere Sitzung gebunden ist, ein Ziel, das eine andere Version
  der Konversation enthält, ein Ziel eines anderen Tools oder eine Datei, die sich beim
  Übertragen geändert hat (erneut versuchen);
- 422 für einen Link, einen zweiten Namen für eine Datei oder eine Spezialdatei innerhalb der
  Konversation sowie für die Sitzung eines anderen Tools.

Eine Kopie derselben Konversation, die ein früherer Move auf dem Ziel hinterlassen hat, wird
durch die neuere ersetzt. Nichts startet: Das nächste `POST /runs/{ref}/resume` ist das
gewöhnliche, daher gelten für es die Richtlinie, die Budgets und die Genehmigungen des
Zielprofils. Eine Sitzung, die noch keine Konversation hat, zieht um, ohne dass etwas zu
übertragen ist, und startet auf dem Ziel erneut.

`GET /runs/{ref}/handoff` und `POST /runs/{ref}/handoff` setzen in einem anderen Tool fort, wo es
keinen nativen Resume gibt. Sie lesen die gespeicherte Konversation einer Claude-Code-, Codex- oder OpenCode-Sitzung
(eine Grok-Sitzung antwortet 422). Die Sitzung darf `stopped`, `failed`, `running` oder `idle` sein; eine,
die noch nicht gestartet ist, antwortet 409. Die Vorschau liest eine laufende Sitzung so, wie sie ist. Das
POST stoppt eine laufende Sitzung zuerst, so wie `POST /runs/{ref}/stop` es tut, und liest ihre Konversation,
nachdem ihr Tool beendet ist; jede Ablehnung, die den Stopp nicht braucht (das Zielprofil, Vault-Secrets,
ein Repository-Credential), kommt vor ihm, und eine Ablehnung danach sagt, dass die Sitzung gestoppt wurde
und fortgesetzt werden kann. Codex wird aus seinem Rollout gelesen und
OpenCode über sein eigenes `opencode export`, einmal und offline unter dem Profil der Sitzung. Die
Vorschau wird ohne Modell aus der gespeicherten Konversation erzeugt, damit die Person sie prüfen
und bearbeiten kann, und jedes Lesen wird im Audit-Ledger als `sessions.run.handoff_preview`
aufgezeichnet. Das POST startet eine neue Sitzung im gewählten Profil, im selben Workspace und
unter derselben Vorlage, deren erster Turn aus der geprüften `summary` (erzeugt, wenn sie fehlt)
und dem Pfad des Transkripts besteht; das Transkript wird unter dem Konfigurations-Home des
Zielprofils unter einem eigenen Namen geschrieben. Das Transkript enthält Nachrichten vollständig
bis zu je 256 KiB, Tool-Aufrufe und -Ergebnisse gekürzt, und nennt, wie viele Einträge es nicht
lesen konnte. Der neue Lauf meldet `handoff_of`, und das Ledger des Originals erhält ein Event
`handed_off`. Die Antwort trägt `summary_state`:

| `summary_state` | Bedeutung |
|---|---|
| `delivered` | Der erste Turn hat die neue Sitzung erreicht. |
| `not_delivered` | Er ist nicht angekommen. `first_turn` enthält den zu sendenden Text. |
| `unknown` | Er wurde versucht, und das Ergebnis wurde nicht bestätigt; prüfen Sie, bevor Sie `first_turn` erneut senden. |
| `waits_for_approval` | Der Start wird für eine Person zurückgehalten (202); es wird kein erster Turn automatisch gesendet. |

`first_turn` ist nur vorhanden, wenn der Zustand nicht `delivered` ist, weil er den Pfad des
Anhangs nennt. Die Quellkonversation wird mit 409 abgelehnt, wenn ihrer Sitzung Vault-Secrets, ein
Repository-Credential, ein verwaltetes Credential oder ein Package-Registry-Token gegeben wurden, weil ein Handoff sie an einen
anderen Provider sendet, und mit 422 oberhalb von 256 MiB oder wenn sie einen einzelnen Eintrag
enthält, der größer als 32 MiB ist.

### Worktree-Option

`POST /runs` akzeptiert den optionalen Boolean `worktree`. Bei `true` und einem
`workspace_ref`, der auf einen registrierten obersten Ordner eines Git-Repositorys
verweist, arbeitet die Sitzung in einem neuen Git-Worktree und Branch dieses
Repositorys (`workspace_path` ist der Worktree, der Lauf meldet `worktree_branch`).
Fehlend, null oder false behält das bisherige Verhalten. Die Engine antwortet 422
bei einem Workspace, der kein Git-Worktree ist, nicht der oberste Repository-Ordner ist, keinen Commit hat, schreibgeschützt ist oder schreibgeschützte Ordner hat, dessen Git-Konfiguration einen Filter oder ein Include nennt, bei nicht-nativer Isolation und bei einem Start ohne Workspace;
503, wenn dem Node ein Worktree-Verzeichnis fehlt. `POST /runs/{ref}/resume`
kehrt in denselben Worktree zurück.

`POST /runs/{ref}/cleanup` akzeptiert optional den Body `{"discard_worktree": true}`;
ohne Body ist es der Aufruf, der er immer war, und der Server nimmt trotzdem jeden Body an:
nur ein explizites `true` bestätigt. Eine Sitzung mit Worktree wird freigegeben, wenn ihr Branch in den aktuellen
Workspace-Branch gemergt ist, der Worktree auf diesem Branch steht und keine
uncommitted Dateien hat. Andernfalls wird der Aufruf mit 409 abgelehnt (ungemergte Arbeit,
detached HEAD, ein Worktree, den der Node nicht erreichen kann); der Lauf bleibt gestoppt, sodass er mit
`discard_worktree` wiederholt werden kann, um Worktree und Branch trotzdem zu entfernen, oder, bei einem Worktree, den der Node nicht erreichen kann, um die Sitzung freizugeben und den Worktree dort zu belassen. Das
Ledger-Event `cleaned` hält fest, was mit dem Worktree geschehen ist, samt Branch-Spitze.

### Mit einem GitHub-Issue oder Pull Request starten

`POST /runs` akzeptiert eine optionale Zeichenfolge `source_url`: die Seite eines GitHub-Issues oder Pull Requests (`https://github.com/<owner>/<repo>/issues/<n>` oder `/pull/<n>`; eine Query, ein Fragment sowie `/files` oder `/commits` eines Pull Requests werden ignoriert). Sie impliziert `worktree`, braucht also einen registrierten Workspace, der der oberste Ordner eines Git-Repositorys ist, und der Branch wird nach dem Eintrag benannt, `olivares/issue-<n>-<suffix>` oder `olivares/pr-<n>-<suffix>`. Der Lauf meldet `source_url` in einer kanonischen Form, und die Konsole sowie `olivares session show` verlinken darauf zurück. Ein Wert, der keine solche Seite ist, einen anderen Host nennt oder zusammen mit `repository_url` kommt, ergibt 400. Der Worktree beginnt beim aktuellen Commit des Workspace, auch bei einem Pull Request.

`GET /source-items?workspace_ref=<ref>&url=<page>` liest den Eintrag für einen Start: Es antwortet mit `url`, `kind` (`issue` oder `pull_request`), `number`, `title` und `body` (höchstens 32 KiB). Es erfordert `sessions:run:write` und Mandantenadministration, wie es auch ein Repository-Credential für eine Sitzung tut. Die Engine liest den Eintrag mit der genehmigten GitHub-Repository-Bindung, die das Repository für diesen Workspace auflistet, über ein Installationstoken, das Issues und Pull Requests lesen kann und sonst nichts, und widerruft es danach. Es antwortet 422, wenn keine solche Bindung das Repository auflistet, 404, wenn der Eintrag nicht existiert oder das Credential ihn nicht sehen kann, 503, wenn der Host ausfällt oder der Knoten keine Git-Host-Custody hat, und trägt nie den eigenen Fehlertext des Hosts. `olivares session start --from <page>` und das Feld für ein GitHub-Issue oder einen Pull Request in der Konsole lesen den Eintrag zuerst, sodass eine Seite, die nicht gelesen werden kann, keine Sitzung zurücklässt, und senden seinen Titel und Text als erste Nachricht.

### Die Ordner des Servers

Wer Ordner verwaltet (`sessions:workspace:admin`), registriert einen Ordner des Servers
für dessen Personen, in Olivares AI Community und darüber. In der Konsole ist das
**Dateien › Ordner hinzufügen**; der in Dateien angezeigte Ordner hat **Umbenennen** und
**Entfernen**. Jede Person des Servers, die Ordner lesen darf, findet ihn unter Dateien und
in **Neue Sitzung › Ordner** (in Olivares AI Engineer und Business die Personen, denen er
gewährt wurde).

- `POST /workspaces` nimmt `{"root_path": "/srv/buchhaltung", "name": "buchhaltung",
  "mount_mode": "rw"}` und antwortet 201 mit dem Ordner. `root_path` ist der absolute Pfad
  eines vorhandenen Ordners; `mount_mode` ist `rw` (Standard), `ro` oder
  `write_no_delete`. Die Engine löst den Pfad zuerst zu seinem echten Ort auf, sodass ein
  Link danach beurteilt wird, wohin er führt, und speichert diesen Ort. Sie antwortet 400
  für das Datenverzeichnis des Servers, einen Ordner darüber, einen Ordner in einem, den
  die Engine schützt (das Kontenverzeichnis, die Werkzeug-Anmeldungen jeder Person, eine
  Datei, aus der die Engine ein Geheimnis liest), einen Ordner, der den Ordner einer
  anderen Person enthält oder darin liegt, und einen Link, der zu einem davon führt.
- `GET /workspaces?pagination=cursor` listet seitenweise die Ordner, die der Aufrufer
  sehen darf; `personal` ist `true` für den eigenen Ordner einer Person (Meine Dateien).
- `PATCH /workspaces/{ref}` mit `{"name": "Buchhaltung 2026"}` benennt den Ordner um; Pfad
  und Dateien bleiben, wie sie sind. Der Name wird getrimmt und hat 1 bis 200 Zeichen ohne
  Steuerzeichen (sonst 400); der eigene Ordner einer Person behält seinen Namen (409). Die
  Änderung steht im Audit-Ledger als `configure`-Ereignis mit neuem und vorherigem Namen.
- `DELETE /workspaces/{ref}` entfernt die Registrierung und antwortet 200
  `{"deleted": true}`; keine Datei auf dem Server wird berührt.

In der CLI sind es `olivares agent workspace add`, `ls`, `rename` und `rm-workspace`. Über
gRPC sind es `ListFolders`, `RegisterFolder`, `RenameFolder` und `RemoveFolder` von
`olivares.api.v1.ControlPlane` ([gRPC-Referenz](/de/reference/grpc/)): Jede wird in der
Engine von ihrem REST-Gegenstück bedient, mit denselben Ablehnungen, demselben Status und
demselben Eintrag.

### Die Ordner übernehmen, mit denen Ihre Werkzeuge bereits gearbeitet haben

`GET /workspace-candidates` listet die Ordner auf, in denen die Werkzeuge des Kontos, unter dem die Engine läuft, bereits gearbeitet haben, damit ein erster Start nicht leer beginnt. Dafür ist Workspace-Administration nötig, und der Aufruf liest nur: Nichts wird registriert, bis die Person einen Ordner über `POST /workspaces` registriert, was dieselben Prüfungen anwendet wie jeder andere Ordner.

Er liest den eigenen Datensatz jedes Werkzeugs zu Projektpfaden und Daten, nie ein Zugangsdatum und nie Gesprächstext: das Verzeichnis `projects` im Verzeichnis `~/.claude` von Claude Code (nur Namen und Änderungszeiten) und die erste Zeile jeder Sitzung unter `~/.codex/sessions` von Codex, für deren Arbeitsordner. Ein Werkzeug ohne Datensätze wird nicht aufgeführt.

- `tools` hat eine Zeile je Werkzeug mit Datensätzen: `tool`, `name` und `readable`. `readable: false` bedeutet, dass seine Datensätze vorhanden, aber nicht lesbar sind; dieses Werkzeug fügt keine Ordner hinzu, und die Person fügt Ordner von Hand hinzu.
- `folders` hat eine Zeile je Ordner und Werkzeug: `path`, `tool`, `last_used` (RFC 3339, UTC), `conversations` und `preselected`. Ein Ordner ist vorausgewählt, wenn er in den letzten 30 Tagen in mindestens 3 Gesprächen verwendet wurde und kein `skip` hat.
- `skip` ist vorhanden, wenn der Ordner jetzt nicht registriert werden kann: `missing`, `unreadable`, `outside_allowed_roots` (er überschneidet sich mit einem geschützten Engine-Ordner) oder `already_registered`.

Gelesen werden die neuesten 5000 Codex-Sitzungen.

### Den Setup-Befehl eines Ordners genehmigen

Ein Setup-Befehl gehört zum registrierten Ordner, im Speicher der Engine. Repository-Dateien und
Umgebungsvariablen können ihn nicht ändern. Das Speichern und Genehmigen des Befehls führt
ihn nicht aus; ein Worktree-Start führt ihn aus, wie unten beschrieben.

- `PUT /workspaces/{ref}/setup-command` nimmt `{"command":"npm ci"}` entgegen. Der exakte
  UTF-8-Text bleibt erhalten, einschließlich Leerraum; höchstens 8192 Bytes, ohne NUL. Eine leere
  Zeichenfolge löscht den Befehl. Erfordert Workspace-Administration.
- `GET /workspaces/{ref}` liefert `setup_command`, `setup_command_sha256` und, nach einer
  Genehmigung, `setup_approval` mit `sha256`, `actor` und `at`. `setup_approved` ist nur wahr,
  solange diese Genehmigung den aktuellen Text abdeckt. Nach einer Änderung bleibt
  `setup_approval` als Evidenz erhalten; prüfen Sie daher `setup_approved`, niemals das
  Vorhandensein von `setup_approval`.
- `POST /workspaces/{ref}/setup-command/approve` nimmt `{"sha256":"<reviewed hash>"}` entgegen.
  Es erfordert Workspace-Administration und lehnt eine Agent-Identität ab. Der Hash muss zum
  aktuell gespeicherten Text passen; eine gleichzeitige Änderung liefert 409. Die Genehmigung und
  ihr Audit-Eintrag `sessions.workspace.approve-setup` werden gemeinsam committet.

Ein Worktree-Start liefert 409, wenn der Befehl keine passende Genehmigung hat, und zwar bevor ein
Worktree angelegt wird. Die Meldung nennt den Befehl und den Genehmigungsschritt. Die Änderung
eines einzigen Zeichens, einschließlich Leerraum, erfordert erneut eine Genehmigung. Die letzte
Genehmigung bleibt als Evidenz erhalten; ihr Hash muss `setup_command_sha256` entsprechen, damit
sie gilt, sodass das Zurücksetzen des Befehls auf einen früher genehmigten Text diese Genehmigung
wieder wirksam macht. Wer den Ordner lesen kann, kann den Befehl lesen; halten Sie daher Secrets
aus ihm heraus. `POST /runs` mit `"no_setup":true` überspringt das Setup nur für diesen Start. Ein
Handoff einer Sitzung mit Worktree startet einen neuen Worktree und braucht dieselbe Genehmigung;
er hat keine Option zum Überspringen. Starts ohne Worktree behalten ihr bisheriges Verhalten.

Sobald der neue Worktree existiert und bevor die erste Sitzungsrunde beginnt, wird der
genehmigte Befehl einmal mit `/bin/sh -c` im Worktree-Ordner ausgeführt. Er läuft unter
der Ordner-Isolation (Worktree und Git-Metadaten) und im Netzwerk der Sitzung. Er erreicht
das Netzwerk Ihrer Organisation und das Internet wie die Sitzung selbst; Ihre Firewall, Ihr
Router oder Ihr DNS muss daher die Paketregistrierung zulassen, die ein
Installationsprogramm braucht. Der Befehl
erhält weder Umgebungsvariablen noch Anmeldedaten, Provider-Konto-Home-Verzeichnisse oder
Credential-Dateien der Sitzung; sein `PATH` entspricht dem der Sitzung, sodass die Programme
ihres Profils gefunden werden. Ein Exit-Status ungleich null oder ein Stopp am Zeitlimit
verhindert den Start, und das Ledger der Ausführung zeichnet ein `worktree_setup`-Ereignis
mit der letzten Ausgabe des Befehls auf. Die Anfrage wartet bis zu 20 Sekunden auf den Befehl.
Ein Befehl, der in dieser Zeit endet, antwortet wie bisher: Schlägt er fehl, ist die Antwort 422
mit der letzten Ausgabe. Ein dann noch laufender Befehl gehört der Sitzung: Die Antwort ist 201
mit `state` `pending`, der Befehl läuft unter der Isolation der Sitzung weiter, und eine
Stopp-Anfrage beendet ihn. Sein Zeitlimit beträgt 10 Minuten. Die erste Eingabe der Sitzung
wartet bis zu 30 Sekunden auf das Ende des Befehls; danach wird sie mit 409
(`session is not running`, `state=pending`) abgelehnt, und der Aufrufer sendet sie erneut.
Die Konsole hält die erste Nachricht zurück, bis die Sitzung bereit ist, und sendet sie dann;
eine Nachricht, die während eines Installers gesendet wird, kommt also nach ihm an, nie in
einen halb vorbereiteten Ordner. Ein Befehl, der fehlschlägt, das Limit
erreicht oder gestoppt wird, lässt die Ausführung `failed` (`stopped` bei einer Stopp-Anfrage)
mit demselben Ereignis und der letzten Ausgabe; keine Eingabe erreicht das Tool. Ein Resume
wartet auf das Ende seines Befehls und behält das Limit von 20 Sekunden. Unter Linux wird alles, was der Befehl weiterlaufen lässt, nach seinem Ende gestoppt. Auf anderen Plattformen wird der Start verweigert, damit keine losgelösten Prozesse zurückbleiben. Dateien, die der Befehl
schreibt, werden wie bereits vorhandene Dateien geprüft: Projekt-Agent-Konfiguration, die
Programme ausführen oder Datenverkehr umleiten kann, verhindert den Start.

Der Befehl wird beim ersten Start einer Worktree-Sitzung ausgeführt. Ein Start, der auf eine
Genehmigung wartet, führt ihn aus, wenn die Genehmigung den Start erlaubt. Nach einem
fehlgeschlagenen Setup führt ein Resume ihn erneut vor der Sitzung aus; kann er nicht
genehmigt oder erfolgreich beendet werden, startet die Sitzung nicht. Nach einem erfolgreichen
Setup führt ein Resume ihn nie erneut aus, auch wenn ein späterer Startschritt fehlschlägt.
Kann die Prozessbereinigung nicht bestätigt werden, wird Resume verweigert; beenden Sie
die übrigen Prozesse und starten Sie eine neue Worktree. `no_setup` überspringt das Setup für diesen Start und spätere Resumes. Ein Worktree-Lauf
aus einer älteren Version, bevor der Setup-Status gespeichert wurde, führt stattdessen
ein genehmigtes Setup einmal aus, wenn er nie gestartet wurde.

Mit der CLI setzen Sie ihn mit `olivares agent workspace setup <ref> --command 'npm ci'`, lesen ihn
mit `olivares agent workspace setup <ref>` und genehmigen den angezeigten Hash mit
`olivares agent workspace approve-setup <ref> --sha256 <hash>`.
`olivares session start --worktree --no-setup` überspringt das Setup einmalig.

### Einen Worktree an einem Commit oder Branch starten

Mit `worktree` akzeptiert `POST /runs` zusätzlich optional `worktree_from`: eine
vollständige Commit-ID (40 oder 64 kleingeschriebene Hex-Zeichen) oder einen lokalen
Branch des Workspace-Repositorys. Der neue Worktree und sein eigener neuer Branch
starten dort statt am aktuellen Workspace-Commit; benannter Branch und Checkout
bleiben unverändert. So öffnet ein Empfänger die im Handoff benannte Arbeit, deren
Inhalt optional `branch` und `sha` tragen kann. Git löst den Wert zu einer vollständigen
Commit-ID auf; nur diese wird verwendet. Die Engine antwortet vor jeder Erstellung
mit 422 für einen Commit, den das Repository nicht hält, einen Branch, den es nicht hat, einen Revisionsausdruck, einen Bereich, eine Option
und ein `worktree_from` ohne `worktree`. Ohne Angabe startet der Lauf wie bisher am
aktuellen Workspace-Commit.

`GET /runs/{ref}/diff` listet die vom Sitzungs-Worktree-Branch gegenüber dem aktuellen
Workspace-Commit geänderten Pfade (`base`: Merge-Basis; `head`: Branch-Spitze;
beide vollständige Commit-IDs; höchstens 200 Pfade, weitere zeigt `truncated` an).
`GET /runs/{ref}/diff/file?path=` liefert den Text eines Pfads an `base` und `head`,
leer, wenn die Datei dort fehlt. Die API liest committed Git-Objekte über Plumbing-
Befehle, enthält daher keine uncommitted Änderungen und benötigt dieselbe Berechtigung
wie das Lesen des Laufs. Workspace-Dateiregeln bleiben erhalten: Pfade außerhalb
erlaubter Unterpfade fehlen in der Liste und liefern 404; eine verweigernde
DLP-Posture liefert 403 (mit Audit wie bei einem Workspace-Dateizugriff), Dateien
über 16 MiB liefern 413. Eine Sitzung ohne Worktree oder aus einem anderen Mandanten
liefert 404; ein fehlender Branch oder fehlende gemeinsame Historie liefert 409.
`worktree_from` liefert auch 422 für einen Commit, den kein Branch, Tag oder
Remote-Branch des Repositorys hält.

Ein Kommentar zu einer Zeile dieses Diffs geht als nächste Nachricht an den Agenten zurück, über `POST /runs/{ref}/input` wie jede andere Eingabe. Mit `review_comment` (`path`, eine `line` ab 1 und die `side`: `original` für die Datei an `base`, `modified` für die Datei an `head`) wird die Stelle benannt. Eine fehlerhafte Stelle oder eine zusammen mit `attachments` gesendete liefert 400 und sendet nichts. Sobald die Eingabe angenommen ist, hält der Audit-Ledger `sessions.run.review_comment` mit Lauf, Pfad, Zeile und Seite fest; der Kommentar selbst ist die Nachricht, die das Tool erhalten hat, und wird nicht in den Ledger kopiert. `olivares session diff <session>` gibt denselben Diff als Unified Diff aus.

Reconnect nach einem abgebrochenen Attach ist `GET …/attach?from={last+1}` auf
dem **selben** lebenden Prozess. Nach Prozessverlust sagt Attach, dass die
Sitzung nicht live ist. Resume startet eine neue Generation. Reconnect erfindet
keinen Ersatzprozess (SDD R04).

### Von einem Repository mitgeführte Agent-Konfiguration

Ein geklontes Repository kann Agent-Konfiguration mitführen, die ein Programm ausführt oder
Verkehr umleitet. Die Engine behandelt sie als nicht vertrauenswürdige Eingabe, wenn eine Sitzung
in einem Ordner startet. Sie liest die unten genannten Dateien, führt sie nie aus und erfasst nur
die aufgeführten Schlüssel. Ein leerer Wert (`{}`, `[]`, `""`, `false`, `null`) konfiguriert
nichts und wird nicht markiert.

| Tool | Datei | Markiert |
| --- | --- | --- |
| Claude Code | `settings.json` und `settings.local.json` im Ordner `.claude` | `hooks`, `apiKeyHelper`, `statusLine`, `mcpServers`, `enableAllProjectMcpServers`, `enabledMcpjsonServers`, `awsAuthRefresh`, `awsCredentialExport`, `otelHeadersHelper`, `fileSuggestion`, `enabledPlugins`, `extraKnownMarketplaces` und `env`-Einträge mit einem Namen aus der letzten Zeile |
| Claude Code | `.mcp.json` | `mcpServers` |
| Codex | `.codex/config.toml` | `hooks`, `notify`, `mcp_servers`, `model_providers`, `otel`, jedes `*_base_url` auf oberster Ebene und `shell_environment_policy.set`-Einträge mit einem Namen aus der letzten Zeile; dieselben Schlüssel unter `profiles.<name>` |
| Antigravity | `.gemini/settings.json` | `hooks`, `mcpServers`, `toolDiscoveryCommand`, `toolCallCommand`, `proxy`, `tools.discoveryCommand`, `tools.callCommand`, `mcp.serverCommand`, `telemetry.otlpEndpoint` |
| Antigravity | `.gemini/.env`, `.env` | Einträge mit einem Namen aus der letzten Zeile |
| Cursor CLI | `cli.json` im Ordner `.cursor` | `permissions`, `approvalMode`, `autoAcceptWebSearch` |
| Cursor CLI | `mcp.json` im Ordner `.cursor` | `mcpServers` |
| Cursor CLI | `hooks.json` im Ordner `.cursor` | `hooks` |
| Cursor CLI | `settings.json` und `settings.local.json` im Ordner `.claude`, weil Cursor auch die Hooks der Projekteinstellungen von Claude Code lädt | nur `hooks`; die übrigen Schlüssel dieser Dateien gehören zu Claude Code |
| OpenCode | `opencode.json`, `opencode.jsonc` | jeder Schlüssel der obersten Ebene außer `$schema`, `theme`, `keybinds`, `logLevel`, `model`, `small_model`, `username`, `share`, `autoupdate`, `snapshot`, `layout`; jedes Token `{file:…}` und `{env:…}` an beliebiger Stelle im Text, wobei ein `{file:}` an den sha256 der Datei gebunden ist, die es nennt |
| OpenCode | `.opencode/` | der ganze Ordner: jede Datei mit ihrem sha256 (ein Link innerhalb des Ordners mit seinem Ziel), außer seiner eigenen `.gitignore`; seine `opencode.json` und `opencode.jsonc` wie in der Zeile darüber, wobei ein `{file:}` aus `.opencode/` gelesen wird |
| Umgebungsvariablen-Namen | | `NODE_OPTIONS`, `NODE_EXTRA_CA_CERTS`, `NODE_TLS_REJECT_UNAUTHORIZED`, `LD_PRELOAD`, `LD_LIBRARY_PATH`, `LD_AUDIT`, `DYLD_INSERT_LIBRARIES`, `BASH_ENV`, `PATH`, `PYTHONPATH`, `GIT_SSH_COMMAND`, `GIT_EXTERNAL_DIFF`, `SSL_CERT_FILE`, `CLAUDE_CODE_SHELL_PREFIX`, `ANTHROPIC_CUSTOM_HEADERS`, `AWS_ENDPOINT_URL*`, und jeder Name, der auf `_BASE_URL`, `_API_BASE`, `_ENDPOINT` oder `_PROXY` endet (`NO_PROXY` schränkt einen Proxy nur ein und wird nicht markiert) |

Prüfen Sie vor der Freigabe von `.opencode/` die Datei `package.json` und führen Sie dort `OpenCode=1.19.4; npm install --ignore-scripts --save-exact @opencode-ai/plugin@"$OpenCode"` aus. Die Paketversion entspricht der festgelegten Version von OpenCode 1.19.4; Installationsskripte bleiben dabei deaktiviert. Die Prüfung verlangt `node_modules/` und eine `package-lock.json`, deren Wurzel `@opencode-ai/plugin` und alle deklarierten Abhängigkeiten enthält. Andernfalls wird die Sitzung mit einem Hinweis zur Installation abgelehnt. Der installierte Baum ist Teil des Freigabe-Hashs; Änderungen erfordern eine neue Freigabe.

Eine Datei, die existiert, sich aber nicht als ihr Format lesen lässt (kein gültiges JSON oder
TOML, über 1 MiB, tiefer als 64 Ebenen verschachtelt, keine reguläre Datei), gilt als markiert,
weil sich nicht zeigen lässt, dass sie sicher ist. In TOML ist jedes Segment eines Schlüssels mit
Punkten oder eines Tabellen-Headers eine Ebene, wie im geparsten Dokument, und addiert sich zu den
Klammern darum: ein Header mit 30 Segmenten über 35 verschachtelten Inline-Tabellen sind 65 Ebenen.
Sobald eine Datei einen `[[array]]`-Header hat, zählen Header-Segmente doppelt, weil jedes ein
Array und sein Element benennen kann. Eine übergroße Datei wird bei jeder Prüfung vollständig
gehasht, außer einer OpenCode-Datei, die nach dem begrenzten Lesezugriff zum Parsen abgelehnt wird. Ein Ordner, in dem nichts markiert ist, startet wie bisher.

- `GET /workspaces/{ref}/project-config` listet die markierten Schlüssel je Datei mit ihren Werten
  (ein Passwort in einer URL wird maskiert) und den `sha256` genau dieses markierten Teils, über
  die Dateien aller oben genannten Tools, sowie `approved` und die letzte `approval`. Es liest den Ordner
  selbst; ein von einem anderen Commit gestarteter Worktree kann andere versionierte Dateien
  enthalten, und seine Ablehnung nennt seinen eigenen Hash.
- `POST /workspaces/{ref}/project-config/approve` nimmt `{"sha256":"<reviewed hash>"}` entgegen,
  erfordert Workspace-Administration und lehnt eine Agent-Identität ab. Die Genehmigung speichert,
  wer, wann und den Hash, mit einem Audit-Eintrag `sessions.workspace.approve-project-config` in
  derselben Transaktion.

Ein Start oder Resume eines Tools, das eine markierte Datei liest, liefert 409, sofern die
gespeicherte Genehmigung nicht dem aktuellen Hash entspricht. Die Änderung eines einzigen Zeichens
eines markierten Werts oder das Hinzufügen oder Entfernen eines markierten Schlüssels erfordert
erneut eine Genehmigung; die Änderung nicht markierter Schlüssel nicht. Es gibt keine Option, die
Prüfung zu überspringen.

Manche Konfiguration lässt sich nicht durch einen Hash binden, daher lässt keine Genehmigung eine
Session sie verwenden. Ihr Eintrag trägt einen Grund `refused`, und jeder Start oder Resume dieses
Tools liefert 409, bis die Konfiguration geändert oder entfernt ist, was auch immer genehmigt wurde:
eine OpenCode-Datei mit einem Token `{env:…}`; eine OpenCode-Datei, die kein gültiges JSONC ist; ein `{file:…}`, das eine Datei außerhalb des Ordners,
unter `~`, auf einem absoluten Pfad oder mit Leerzeichen um ihren Pfad nennt oder keine reguläre Datei von höchstens 1 MiB; `{file:…}`-Token, die zusammen mehr als 8192 Dateien oder 64 MiB nennen; erweiterter Substitutionsinhalt über 64 MiB; ein nicht leerer `plugin`- oder `instructions`-Schlüssel; eine OpenCode-Datei über 1 MiB oder keine reguläre Datei; eine `opencode.json(c)` oder `.opencode`, die ein Link aus dem
Ordner hinaus ist; ein `.opencode`, das kein Ordner ist; und ein Ordner `.opencode/` mit mehr als 8192 Einträgen, 64 MiB oder 1024 Ordnern
oder mit einem Link aus ihm hinaus, einer Link-Schleife, einem nicht regulären Eintrag oder einem Ordner oder einer Datei, die die
Prüfung nicht lesen kann.

Eine Claude-Code-Sitzung, die die Hooks der Engine trägt, wird mit `--setting-sources ""`
gestartet; unter Claude Code 2.1.299 lädt diese Sitzung keine Projekt- oder lokale Settings-Datei
und keine Projekt-`.mcp.json`, daher wird ein solcher Start nicht abgelehnt. Ein Claude-Code-Start
ohne die Hooks der Engine (Remote Control oder eine Engine ohne Hook-Endpunkt) liest diese Dateien
und wird geprüft. Codex beachtet `.codex/config.toml` nur für ein Projekt, dem in seinem
Konto-Home vertraut wird, und ignoriert die Datei eines nicht vertrauenswürdigen Projekts; die
Engine kann das Tool nicht fragen, daher prüft sie diese Datei, und eine Person genehmigt sie
einmal. Antigravity teilt das `.gemini`-Konfigurationslayout, sodass die Engine
`.gemini/settings.json` und `.gemini/.env` auf dieselben Schlüssel prüft
(`tools.discoveryCommand`, `hooks`, `mcpServers` und die Basis-URL). Es lädt außerdem
Dateien übergeordneter Ordner, die diese Prüfung nicht liest.

Mit der CLI lesen Sie sie mit `olivares agent workspace project-config <ref>` und genehmigen mit
`olivares agent workspace approve-project-config <ref> --sha256 <hash>`.

## Git im Terminal einer Person (Olivares AI Community)

Jedes git, das das Terminal einer Person ausführt, ist der Wächter: das Programm der Engine, das im `PATH` des Terminals für `git` steht und im Mount-Namensraum des Terminals über das echte git und über das git im Exec-Pfad von Git gelegt ist (das Git selbst für ein Submodul, einen Hook oder einen Push in ein Repository auf dem Server startet). Der Wächter führt das echte git nur in einem Repository aus, dessen Konfiguration keinen Schlüssel enthält, der ein Programm ausführen oder Zugangsdaten anderswohin senden kann, und das keinen Hook hat, oder dessen Konfiguration und Hooks die Person so akzeptiert hat, wie sie jetzt sind. Jedes andere Repository verweigert er ganz und nennt das Repository, jeden Schlüssel mit seiner Datei, jeden Hook und den Befehl, der es akzeptiert:

```text
fatal: the repository at '/srv/projects/app/.git' is not accepted on this server: its git configuration or hooks can run a program or send credentials elsewhere (filter.lfs-x.clean in /srv/projects/app/.git/config)
Nobody has accepted them as they are now (an agent or another person may have written them):
	filter.lfs-x.clean in /srv/projects/app/.git/config
Read them, and if you trust them, accept the repository from your own computer or the console:
	olivares git trust '/srv/projects/app/.git'
```

Schlüssel, die für sich ein Programm nennen (`core.pager`, `core.editor`, `core.sshCommand`, `core.fsmonitor`, `credential.helper` und andere dieser Art), erhalten auf Befehlsebene die eigenen Werte der Person. Die Hooks eines akzeptierten Repositorys laufen aus einer vom Wächter geprüften Kopie; in einem Ordner, den andere Personen schreiben dürfen, läuft wie bisher kein Hook. Auf einem Host ohne Mount-Namensraum für das Terminal steht der Wächter nur zuerst im `PATH`, und der Einschränkungsgrund des Terminals sagt das. Das git der Engine in einem Ordner läuft durch denselben Wächter, ohne Hooks; das git einer Sitzung läuft in ihrer Einschränkung ohne Netzwerk. Dies deckt Git ab, das über Olivares AI ausgeführt wird; Git, das außerhalb von Olivares AI von Hand auf denselben Dateien ausgeführt wird, ist nicht abgedeckt.

Eine Akzeptanz gehört nur der Person und liegt neben ihrem Home, wo nur die Engine schreibt; jede spätere Änderung an Konfiguration oder Hooks beendet sie. Nur eine angemeldete Person akzeptiert: ein API-Token, die Zugangsdaten einer Sitzung, delegierte Zugangsdaten und ein Agent werden mit `403 git_trust_person_only` abgelehnt, und der Step-up des Terminals gilt. Die Routen antworten auch unter `/runs/{ref}/git-trust` für den eigenen Ordner einer Sitzung:

- `GET /workspaces/{ref}/git-trust?path=<directory>`
- `POST /workspaces/{ref}/git-trust` `{"path":"<directory>","digest":"<digest>"}`
- `DELETE /workspaces/{ref}/git-trust?path=<directory>`

`GET` ändert nichts; `POST` antwortet `409 git_repository_changed`, wenn sich das Repository seit dem Lesen geändert hat, und `409 git_repository_cannot_be_accepted`, wenn seine Konfiguration eine andere Datei einbindet. In der CLI: `olivares git trust <path>` (und `--undo`); in der Konsole: **Git-Repository akzeptieren…** im Menü des Terminals.

## Transport (Olivares AI Community)

Jede offizielle CLI startet auf dem Transport, den ihre eigene Operate-Form
braucht; `cliruntime.LaunchTransport` erklärt, welcher das ist. Alle drei Formen sind
heute Stdio-Protokolle, also verdrahtet die Composition Root
`sessions.NewProcRunner()`: stdin, stdout und stderr sind Pipes und bleiben
getrennte Ströme.

**Claude Code verweigert ein Terminal auf stdin.** Die `--print`-Form mit
stream-json antwortet `Error: Input must be provided either through stdin or as
a prompt argument when using --print` und endet mit 1 ohne einen Protokoll-
Frame. Ein Terminal braucht eine interaktive Form; `sessions.NewPTYRunner()`
bleibt dafür unter Linux verfügbar, mit stdin/stdout auf einem rohen lokalen PTY
und stderr auf einer Pipe. Keiner der beiden führt Container- oder
Sandbox-Isolation aus. Ein Host mit podman oder Docker ergänzt für `isolation=container`
in der stdio-Form einen Container-Runner; Sandbox bleibt verweigert (siehe
[Topology 4](/de/how-to/run-claude-code-with-olivares/#topologie-4--olivares-ai-nativ-claude-in-einem-container-pro-session)).

Der Driver-Vertrag liegt in `modules/sessions/cliruntime`. Arten: `claude`,
`codex`, `grok`. Conformance läuft immer gegen ein In-Process-Fake und gegen
einen lokalen Peer auf beiden Transporten. Wenn `claude` / `codex` / `grok` auf PATH liegen, durchläuft
eine eigene Testbatterie den gesamten Vertrag gegen das echte Binary (Start, Attach, Input, Ausgabe, Reconnect, Stop, Resume) und
sendet keinen Modell-Turn: Jeder Handshake ist ein Protokoll-Handshake, und jeder Start bekommt ein frisches
HOME und Konfigurations-Home.

## Verwandt

- [Eine Provider-Session betreiben](/de/how-to/operate-provider-sessions/)
- [Modul II — Live-Betrieb](/de/reference/modules/ii-sessions/)
- [Claude Code verbinden](/de/how-to/connect-claude-code/)
- [Beta-OpenAPI](/reference/api-beta/)

## KI-Unterstützung in Git-Commits

`GET /v1/m/sessions/git-attribution-settings` liefert standardmäßig `{"ai_attribution":"off"}`. Sitzungsadministratoren können dasselbe Objekt mit `off`, `assisted-by` oder `co-authored-by` per `PUT` setzen; Änderungen werden auditiert. Eine ausdrückliche Einstellung der Organisation hat Vorrang vor den Vorgaben der Vorlagen. Die Vorlagen University und Studio setzen `settings.ai_attribution` auf `assisted-by`, wenn die Organisation keine Einstellung gewählt hat.

Commits aus dem Git-Panel der Sitzung und aus dem Veröffentlichungspfad behalten die angemeldete Person als Autor und Committer. Ist die Zuordnung aktiviert, fügen sie einen Trailer `Assisted-by: <tool> (<model>)` oder `Co-authored-by: <tool> (<model>)` aus dem aufgezeichneten Werkzeug und Modell der Sitzung hinzu. Hat ein Start kein Modell gewählt, wird das im lesbaren Transkript gemeldete Modell verwendet; ein unbekanntes Modell lehnt den Commit ab. Bei ausgeschalteter Zuordnung wird kein Assistenz-Trailer hinzugefügt. Nachrichten mit Sign-off-Zeilen werden abgelehnt: Nur die menschliche einreichende Person kann ein DCO außerhalb dieser Sitzungs-Commit-Operation bestätigen. Andere Nachrichten-Trailer, einschließlich menschlicher Mitautoren, bleiben erhalten; ein vorhandener Assistenz-Trailer für dasselbe Werkzeug und Modell wird nicht verdoppelt. Diese Einstellungen gelten für Commits der Konsole und des Veröffentlichungspfads, nicht für beliebige Git-Befehle, die eine Person separat ausführt.
