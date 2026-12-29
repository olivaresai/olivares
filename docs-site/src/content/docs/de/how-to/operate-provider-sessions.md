---
title: Eine Anbietersitzung betreiben
description: >-
  Ein KI-Werkzeug und sein Konto oder seinen Anbieter auswählen, in einem
  Projektordner arbeiten, Aktionen genehmigen, einen Turn unterbrechen, stoppen
  und fortsetzen, über die Konsole oder die CLI.
---

Schließen Sie zuerst [Ihre erste Stunde](/de/how-to/first-hour/) ab, bevor Sie hier
beginnen. Werkzeuge laufen auf dem Host der Engine, bei einer Compose-Installation
auch im Container. Die Anmeldung und die Ordner Ihres Client-Terminals sind dort
nicht automatisch verfügbar.

## Wie das Tool sich verbindet

**KI-Werkzeuge** (`/agent-tools`) installiert Werkzeuge und führt deren eigene
Anmeldeabläufe aus. Bei einer nativen Engine verwendet die Standardinstanz des
Werkzeugs die Anmeldung des Engine-Benutzers; über Olivares AI angemeldete Konten
bleiben getrennte Instanzen. Wählen Sie das Konto, das Sie verwenden möchten. Die
Kontoübersicht zeigt E-Mail, Tarif, Nutzungszeiträume und Modelle, die das Werkzeug
meldet. Fehlende Werte bleiben nicht verfügbar, und fehlgeschlagene Aktualisierungen
werden als veraltet markiert.

**Anbieter** (`/providers`, unter **Werkzeuge**) enthält API-Schlüssel und
Endpunkte für lokale Modelle. Fügen Sie den Anbieter dort hinzu und testen Sie ihn;
danach verwenden Sie ihn über **Neue Sitzung**. Ein Anbieterschlüssel und ein
Werkzeug-Abonnement sind unterschiedliche Wege, sich zu verbinden. Ollama benötigt
einen erreichbaren Endpunkt und ein Modell, aber keinen API-Schlüssel. Siehe
[Anbieter hinzufügen](/de/how-to/add-a-provider/).

Für Claude-Profile mit `managed_injection`, die keinen Anbieter nennen,
liefern `OLIVARES_SESSION_RUNTIME_WIF` oder `OLIVARES_SESSION_RUNTIME_TOKEN_FILE`
die Inferenz-Zugangsdaten des Hosts. Ein Profil, das an einen Anbieter-Eintrag
gebunden ist, verwendet stattdessen diesen Eintrag; kann dessen Zugangsdaten nicht
geöffnet werden, wird der Start verweigert, ohne auf die Zugangsdaten des Hosts
zurückzugreifen. Ein Profil mit `provider_account_home` verwendet seine autorisierte
Werkzeuganmeldung und benötigt keine der beiden Variablen. Siehe
[wo die Umgebungsvariablen gelten](/de/how-to/add-a-provider/#die-umgebungsvariablen-und-wo-sie-weiterhin-gelten).

## Starten und Nachrichten senden

Öffnen Sie **Sitzungen → Neue Sitzung** und wählen Sie ein bereites Werkzeug. Die
Engine füllt Profil und Ordner aus. Für die [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker-compose)-Compose-Installation wählen Sie
**Ordner → Anderer Ordner …** und geben `/project` ein, um an Ihrem eingebundenen Host-Projekt
zu arbeiten. Mit dem Standardordner müssen Sie keinen Pfad eintippen. Lassen Sie
**Erste Nachricht** leer, um zu starten, und schreiben Sie dann in der Unterhaltung,
oder geben Sie die Nachricht ein, bevor Sie **Starten** drücken.

Ein Werkzeug, das einen Anbieterschlüssel verwendet, nutzt sein gespeichertes Modell
oder lässt Sie ein Modell wählen, das der Verbindungstest zurückgegeben hat. Wird ein
Modell benötigt, hat der Test aber noch keines zurückgegeben, testen Sie zuerst die
Verbindung unter **Anbieter**. Claude Code kann sein natives
Standardmodell verwenden.

Für die [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker-compose)-Compose-Installation führen Sie die CLI im Engine-Container aus. Dort
findet sie die lokale Engine und deren Zertifikat. Melden Sie sich mit dem
Olivares-Administratorkonto an, das Sie bei der Einrichtung angelegt haben, nicht
mit Ihrem Werkzeug-Abonnement.

Wenn Sie einen Anbieterschlüssel mit einem Werkzeug verwenden, das ein Modell
verlangt, etwa Codex, speichern Sie unter **Anbieter** ein
Standardmodell, bevor Sie `session start` unten ausführen. Wenn weder der Anbieter
noch das Profil des Werkzeugs ein konfiguriertes Modell hat, hängen Sie
`--model <tested-model-id>` an den Befehl `session start` an und ersetzen den
Platzhalter durch eine Modell-ID, die der Verbindungstest zurückgegeben hat. Ein in
**Neue Sitzung** gewähltes Modell gilt nur für diesen Start in der Konsole; es legt
kein Modell für einen CLI-Start fest.

Legen Sie die Compose-Datei einmal in Ihrem Host-Terminal fest:

```sh
export COMPOSE_FILE="$HOME/olivares/deploy/compose/docker-compose.yml"
docker compose exec olivares olivares login
docker compose exec olivares olivares tool ls
docker compose exec olivares olivares tool providers
docker compose exec olivares olivares session start /project --name first-hour
docker compose exec olivares olivares session send first-hour "Explain this project."
```

Für eine native Installation führen Sie dieselben Olivares-Befehle direkt auf dem
Engine-Host aus und ersetzen `/project` durch Ihren Projektpfad. Der Client gibt
aus, welches Werkzeug und welche Verbindung er gewählt hat. Bei mehreren Werkzeugen
wählen Sie eines mit `--tool`; `--profile` wählt ein vorhandenes Profil. Wenn Sie
das Client-Terminal schließen, läuft die Sitzung auf der Engine weiter. Um sich
wieder mit ihrer Ausgabe zu verbinden:

```sh
docker compose exec olivares olivares session follow first-hour
```

## Genehmigen, unterbrechen, stoppen und fortsetzen

Unter **Was der Agent tun darf** veranlasst **Vor jeder Aktion nachfragen**, dass das
Werkzeug vor jeder Aktion fragt. Unter **Regeln** steht die Anfrage, die auf Sie
wartet, offen neben der Warteschlange, mit ihrem Befehl, dem Ziel, das sie erreicht,
und der Regel, die nachgefragt hat. Wählen Sie **Einmal genehmigen** (`A`) oder
**Ablehnen** (`D`) und fügen Sie eine Notiz hinzu. Ein Start, der eine Genehmigung
der Organisation verlangt, wartet ebenfalls dort; senden Sie Ihre Nachricht, sobald
der Start genehmigt ist.

Im Terminal zeigen `olivares session start`, `send` und `follow` dieselbe Anfrage,
während ein Turn läuft, mit dem Befehl oder Pfad, den das Werkzeug ausführen wird.
An einem Terminal fragen sie `Allow? [y/N]` (Enter lehnt ab). Ohne Terminal geben
sie die Anfrage und die Befehle aus, die sie beantworten, mit bereits eingesetzter
ID: `olivares session approve <session> <request>` oder
`olivares session deny <session> <request> --note "why"`. Jeder Befehl beantwortet
genau diese Anfrage und verweigert eine, auf die die Sitzung nicht mehr wartet. Die
Engine lehnt den Werkzeugaufruf ab, wenn niemand vor dessen Frist antwortet.

Verwenden Sie **Turn unterbrechen**, um den aktuellen Turn zu beenden und die Unterhaltung
offen zu lassen. Verwenden Sie **Stoppen**, um den Prozess zu beenden, und bestätigen
Sie gegebenenfalls. **Fortsetzen** startet dieselbe Sitzung mit demselben Profil,
Konto und Ordner neu; Zugangsdaten und Richtlinie werden erneut geprüft. Senden Sie
nach dem Fortsetzen eine neue Nachricht.

```sh
docker compose exec olivares olivares session interrupt first-hour
docker compose exec olivares olivares session stop first-hour
docker compose exec olivares olivares session resume first-hour
docker compose exec olivares olivares session send first-hour "Continue explaining this project."
```

Ein geändertes oder nicht verfügbares Konto führt zu einer Startverweigerung, nicht
zu einer Erlaubnis, auf eine andere Anmeldung zu wechseln. Ein unterbrochener
Grok-Turn verwendet ACP-Abbruch ohne Bestätigung; warten Sie auf das korrelierte
Turn-Ergebnis, bevor Sie ihn als beendet betrachten.

## Modell, Aufwand oder Konto ändern

Sie können diese Angaben in einer geöffneten Sitzung ändern. Öffnen Sie im
Nachrichtenfeld die Schaltfläche, die das Modell zeigt. Wählen Sie ein anderes
**Konto**, ein anderes Modell oder einen anderen **Aufwand**. Die Konsole sagt dann,
was die Änderung bewirkt:

- **Ab der nächsten Nachricht. Nichts wird neu gestartet.**
- **Das Werkzeug startet neu und setzt dasselbe Gespräch fort.** Warten Sie, bis
  der laufende Turn beendet ist: Während eines Turns lehnt die Konsole diese Änderung
  ab.
- **Eine neue Sitzung macht mit einer Zusammenfassung weiter, die Sie zuerst lesen.**
  Das gilt für ein anderes Werkzeug und für ein anderes Konto eines anderen Werkzeugs
  als Claude Code.

Wählen Sie **Diese Sitzung ändern**, oder **Zusammenfassung lesen…**, wenn die Änderung
eine neue Sitzung braucht. In den ersten beiden Fällen behält die Sitzung ihren Namen,
ihren Ordner und ihren Verlauf. Im dritten Fall ist die neue Sitzung mit dieser
verknüpft.

Muss jemand die Änderung zuerst genehmigen, heißt die Schaltfläche **Genehmigung
anfordern**. Nach der Genehmigung macht eine Sitzung, deren Werkzeug neu starten muss,
von selbst mit der Änderung weiter. Eine Änderung ohne Neustart wählen Sie dann noch
einmal.

Nur die Person, die die Sitzung gestartet hat, kann sie ändern. In diesen Fällen lehnt
die Konsole eine Änderung ab:

- Die Sitzung hat Geheimnisse erhalten. Sie bleibt bei ihrem Konto.
- Die Vorlage der Sitzung legt das Modell oder den Aufwand fest.
- Die Sitzung gehört zu einer Aufgabe, und die Änderung würde ihr Werkzeug neu starten.
- Das andere Konto hat sein Limit erreicht.
- Die Änderung braucht eine neue Sitzung, und diese ist keine Claude-Code-, Codex- oder
  OpenCode-Sitzung.

Auf der Befehlszeile setzt `move` eine gestoppte Claude-Code-Sitzung mit derselben
Unterhaltung in einem anderen Konto fort. `olivares provider account ls` listet die
Namen der Konten auf.

```sh
docker compose exec olivares olivares session stop first-hour
docker compose exec olivares olivares session move first-hour --account work-2 --resume
```

`handoff` startet eine neue Sitzung aus einer Zusammenfassung, auch in einem anderen
Werkzeug:

```sh
docker compose exec olivares olivares session handoff first-hour --account codex-main
```

Kein Befehl ändert das Modell oder den Aufwand einer bestehenden Sitzung. Verwenden Sie
die Konsole oder die [Session-Runtime-API](/de/reference/session-runtime-api/).

## Einer schlafenden Sitzung schreiben

Der Server kann eine fertige Sitzung stoppen, um Speicher freizugeben. Die Konsole
zeigt sie als **Schläft**. Schreiben Sie Ihre Nachricht und senden Sie sie: Die Sitzung
startet mit derselben Unterhaltung und demselben Ordner wieder und erhält die
Nachricht. **Aufwecken** startet sie ohne Nachricht. Braucht der Start eine
Genehmigung, wartet Ihre Nachricht in der Warteschlange und wird gesendet, sobald die
Anfrage genehmigt ist.

Eine Sitzung, die Sie selbst gestoppt haben, startet nicht aus dem Nachrichtenfeld:
Wählen Sie zuerst **Fortsetzen**. Führen Sie auf der Befehlszeile in beiden Fällen
`olivares session resume` vor `olivares session send` aus. Eine Person mit
Administratorrechten stellt das automatische Stoppen unter **Einstellungen →
Sitzungsspeicher** ein.

## Einem Agenten einer Sitzung folgen

Ein Werkzeug kann eigene Agenten starten. Die Seitenleiste der Sitzung listet sie unter
**Agenten** auf. Wählen Sie einen aus, um seine Seite zu öffnen: Sie zeigt, was der
Agent gerade tut, mit seinem Zustand und seiner Zeit. **Zurück zur Sitzung** führt
wieder zur Unterhaltung. Die Seite eines Agenten hat kein Nachrichtenfeld.

Claude Code und Antigravity führen für jeden Agenten eine Unterhaltung. Bei Codex zeigt
die Seite nur den Zustand und das Ergebnis des Agenten. Nur die Person, die die Sitzung
gestartet hat, kann die Unterhaltung eines Agenten lesen. Auf der Befehlszeile listet
`olivares session show first-hour --activity` die Agenten und ihren Zustand auf, ohne
ihre Unterhaltung.

## Benachrichtigt werden, wenn eine Sitzung Sie braucht, auch bei geschlossenem Tab

Wählen Sie unter **Einstellungen**, **Sitzungsbenachrichtigungen** die Option
**Benachrichtigen**. Solange ein Tab der Konsole im Hintergrund geöffnet ist,
benachrichtigt Sie der Browser wie bisher. In einem Browser, der Web Push
unterstützt, registriert derselbe Schalter diesen Browser außerdem bei Ihrer Engine,
sodass eine von Ihnen gestartete Sitzung, die eine Genehmigung anfordert oder endet,
ihn auch bei geschlossenem Tab erreicht. Tippen Sie auf die Benachrichtigung, um
diese Sitzung zu öffnen; ihre Genehmigung wartet dort. Wenn Sie den Schalter
ausschalten, wird die Registrierung entfernt. Eine Person kann bis zu 10 Browser
registrieren; für einen elften entfällt der älteste.

Um die Konsole zu installieren, verwenden Sie die eigene Aktion **Installieren**
oder **Zum Home-Bildschirm** des Browsers. Unter Android bietet Chrome **App
installieren** an. Auf einem iPhone oder iPad funktionieren Benachrichtigungen nur
aus der installierten App: Tippen Sie auf **Teilen**, dann auf **Zum
Home-Bildschirm**, öffnen Sie Olivares AI vom Home-Bildschirm aus und schalten Sie
den Schalter dort ein. Die Engine muss über HTTPS erreichbar sein, das Browser für
installierte Apps und für Push verlangen. Mit dem eingebauten lokalen Zertifikat der
Engine behält die Konsole Benachrichtigungen im offenen Tab und lässt Web Push aus.
Verwenden Sie für Benachrichtigungen bei geschlossenem Tab ein vertrauenswürdiges
TLS-Zertifikat oder einen Reverse Proxy, der TLS terminiert.

Die Engine sendet jede Benachrichtigung verschlüsselt mit dem eigenen Schlüssel
Ihres Browsers. Google, Mozilla oder Apple betreiben den Push-Dienst, der sie
weiterleitet, und dieser Dienst sieht einen verschlüsselten Inhalt und den
Sendezeitpunkt, nie den Text. Eine Benachrichtigung enthält den Namen, den Sie der
Sitzung gegeben haben, oder keinen, und einen festen Satz in Ihrer Sprache; sie
enthält nie, was die Sitzung geschrieben hat. Ihre Engine muss den Push-Dienst über
Port 443 erreichen; wo sie das nicht kann, funktioniert der Schalter weiterhin für
offene Tabs, und **Einstellungen** meldet, dass dieses Gerät nicht registriert
werden konnte.

## Optionale Profil- und Git-Einstellungen

Für ein vorhandenes konfiguriertes Werkzeug-Home lässt der Reiter **Anbieterprofile**
unter **Sitzungen** (`/sessions?tab=profiles`) einen Administrator ein Profil
registrieren und die Startbereitschaft prüfen. Profil und Quellenbindungen eines
benannten Kontos stehen außerdem in dessen Detailansicht unter **KI-Werkzeuge**. Die
Homes müssen auf dem Ausführungshost existieren. Verwenden Sie **Weitere Optionen →
Erweiterte Startoptionen** im Dialog **Neue Sitzung**, um dieses Profil auszuwählen.
Binary-Überschreibungen wählen ein ausführbares Programm; andernfalls versucht die
Engine die neueste verifizierte verwaltete Installation und danach das Werkzeug in
ihrem `PATH`. Siehe [Konfiguration](/de/reference/configuration/).

Für das oberste Verzeichnis eines Git-Repositorys mit mindestens einem Commit
erstellt **In einem neuen Git-Worktree arbeiten** einen Branch und ein eigenes
Arbeitsverzeichnis für die Sitzung. Fortsetzen verwendet diese wieder. Eine Übergabe
mit Branch und Commit bietet **In einem neuen Sitzungs-Worktree öffnen** an; wählen
Sie einen registrierten Ordner, dessen Repository diesen Commit enthält. Die Engine
verweigert nicht unterstützte oder unsichere Repository-Einstellungen, bevor sie den
Worktree anlegt.

Ein Ordner kann einen Setup-Befehl für neue Worktrees speichern. Eine Person muss
dessen exakten Text per SHA-256 genehmigen, bevor ein Worktree-Start akzeptiert
wird; die Änderung eines einzigen Zeichens erfordert erneut eine Genehmigung. Der
genehmigte Befehl läuft einmal im neuen Worktree vor der ersten Sitzungsrunde; ein
Fehlschlag verhindert den Start und zeigt seine Ausgabe. Schlägt das Setup fehl, führt ein
Resume den Befehl erneut aus; nach einem erfolgreichen Setup oder einem Start mit
aufgezeichnetem `--no-setup` nicht. Siehe
[Den Setup-Befehl eines Ordners genehmigen](/de/reference/session-runtime-api/#den-setup-befehl-eines-ordners-genehmigen).

**Aufräumen** verweigert das Verwerfen nicht committeter oder nicht zusammengeführter
Arbeit. **Auch Worktree und Branch verwerfen** erlaubt diesen Verlust ausdrücklich;
von Git ignorierte Dateien werden mit dem Worktree entfernt. Worktrees teilen die
Git-Metadaten des Repositorys. Siehe die
[CLI-Referenz](/de/reference/cli/#command-olivares-session-start) für
Worktree-Optionen und die [Session-Runtime-API](/de/reference/session-runtime-api/)
für Profilberechtigungen, Lebenszyklusaufrufe und Isolationsgrenzen.

## Voreinstellungen für die KI-Nutzung in Kursen

Die Liste der eingebauten Vorlagen enthält fünf **AIAS**-Kursvorlagen. Sie sind
betriebliche Umsetzungen der [AI Assessment Scale](https://researchonline.jcu.edu.au/87283/),
keine Zertifizierung und keine Behauptung, dass ein Modell akademische Integrität
überwachen kann.

| Vorlage | Verhalten der Sitzung |
| --- | --- |
| AIAS 1, No AI | Verweigert Start und Fortsetzen der Sitzung. |
| AIAS 2: Plan only tutor | Macht den Sitzungsordner schreibgeschützt; weist den Tutor an, Hinweise und Fragen ohne Code oder endgültige Antwort zu geben. |
| AIAS 3: Scratch practice | Erlaubt Änderungen in einem separat konfigurierten Scratch-Arbeitsbereich; binden Sie den Kursordner wie unten beschrieben schreibgeschützt ein. |
| AIAS 4: AI with review | Erlaubt Änderungen, bittet die Lernenden, KI-Beiträge zu prüfen und zu kennzeichnen, und verlangt die Aufzeichnung der Unterhaltung. |
| AIAS 5: Full AI | Erlaubt die volle Werkzeugnutzung innerhalb der Dateisystemgrenze der Sitzung; Run-Administration, Governance-Genehmigungen und die Aufzeichnung der Unterhaltung gelten weiterhin. |

Wählen Sie die Vorlage beim Starten einer Sitzung. Die Bedingungen der Vorlage wendet
der Server beim Start und beim Fortsetzen an. Eine ausdrücklich engere
Berechtigungswahl bleibt erhalten; die Wahl von **Vollzugriff** kann den Planmodus des
Tutors nicht aufheben. Abteilungsstandards und Zuweisung bleiben Funktionen von
Olivares AI Business und nutzen die vorhandene Einstellung für die Abteilungsvorlage.
Ein Standard verbietet weder die Wahl einer anderen Vorlage noch den Start einer
Sitzung anderswo.

Wählen Sie für **Plan only tutor** den Kursordner. Native Sitzungen verwenden Linux
Landlock; Container-Sitzungen verwenden eine schreibgeschützte Einbindung des
Arbeitsbereichs. Die Voreinstellung verlangt Schutz vor dem Kürzen von Dateien.
Landlock ABI 3 oder neuer (Linux 6.2) bietet ihn; bei einem älteren ABI, etwa unter
Linux 6.1 von Debian 12, wird der Kursordner im eigenen Mount-Namespace der Sitzung
schreibgeschützt eingebunden. Ein Host, der keines von beiden bieten kann, verweigert
den Start, statt das Kürzen vorhandener Dateien zuzulassen, und `olivares doctor`
nennt den Schritt.

Registrieren Sie für **Scratch practice** einen separaten, leeren Scratch-Ordner als
Wurzel des Arbeitsbereichs (`root_path`, `mount_mode: "rw"`). Binden Sie den
Kursordner über `read_only_folders` dieses Arbeitsbereichs ein. Halten Sie die beiden
Ordner getrennt: Der Kursordner darf den beschreibbaren Scratch-Ordner nicht
enthalten, und keiner von beiden darf sich mit einem beschreibbaren Konto-Home
überschneiden. Starten Sie die Sitzung im Scratch-Arbeitsbereich mit dieser
Voreinstellung. Die vorhandene Eingrenzung erlaubt Schreiben im Scratch-Ordner und
Lesen im Kursordner, während der Kontostatus des Werkzeugs und sein privates
temporäres Verzeichnis beschreibbar bleiben. Fehlen Eingrenzung oder Schutz vor dem
Kürzen, wird der Start verweigert. Die Vorlage legt keine Ordner an und ändert keine
Registrierungen von Arbeitsbereichen. Sie verweigert Start oder Fortsetzen ohne
registrierten Arbeitsbereich und schreibgeschützte Referenzordner. Die Lehrenden
müssen den tatsächlichen Kursordner einbinden und den Lernenden Zugriff auf den
Scratch-Arbeitsbereich gewähren; das Einbinden eines fremden Ordners schützt den
Kurs nicht.

Die Anleitung des Tutors ist eine Anweisung an das Modell. Die
Dateisystembeschränkung verhindert Schreibzugriffe auf den Kursordner, auch wenn das
Modell nicht gehorcht, kann aber nicht verhindern, dass es Lösungstext ausgibt. Die
Aufzeichnung erfasst die Unterhaltung; sie bescheinigt weder die Kennzeichnung noch
die Einhaltung von Prüfungsregeln. Die Vorlage No AI sperrt Starts, die sie
verwenden, nicht aber andere Vorlagen, externe KI-Dienste oder bereits laufende
Sitzungen.
