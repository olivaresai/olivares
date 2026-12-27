---
title: Glossar
description: >-
  Die Wörter, die Olivares AI in der Konsole, auf der Befehlszeile und in dieser Dokumentation
  verwendet, jedes in ein oder zwei Sätzen erklärt.
---

Das sind die Wörter der Konsole, der Befehlszeile und dieser Dokumentation. Die erste Liste enthält
die Wörter der täglichen Arbeit, die zweite die der Zugriffskarte und der Konnektoren.

## Tägliche Arbeit

### Sitzung

Ein Gespräch mit einem KI-Werkzeug in einem Arbeitsbereich. Sie läuft auf dem Server weiter, wenn
Sie den Browser schließen. Siehe [Sitzungen](/de/reference/modules/ii-sessions/).

### Arbeitsbereich

Ein Ordner auf dem Server, in dem Sitzungen arbeiten. Sie registrieren ihn einmal unter
**Arbeitsbereiche** und wählen ihn dann für jede Sitzung aus.

### KI-Werkzeug

Ein offizielles Programm, das in einer Sitzung die Arbeit erledigt, zum Beispiel Claude Code,
Antigravity oder OpenCode. Siehe [Unterstützte Werkzeuge](/de/reference/supported-tools/).

### Agent

Die KI, die in einer Sitzung handelt: Sie liest Dateien, führt Befehle aus und nimmt Änderungen vor.

### Anbieter

Wer das KI-Modell betreibt: ein Unternehmen wie Anthropic, Google oder OpenAI oder ein Programm auf
Ihrem eigenen Rechner wie Ollama.

### Anbieterprofil

Ein KI-Werkzeug mit eigenen Einstellungen und eigener Anmeldung auf dem Server. Mit zwei Profilen
kann dasselbe Werkzeug mit zwei Konten arbeiten.

### Berechtigung

Was eine Sitzung tun darf, ohne Sie zu fragen, von **Nur lesen** bis **Vollzugriff**. Siehe
[Sitzungsberechtigungen](/de/reference/permission-modes/).

### Genehmigung

Ihre Antwort, wenn ein Agent vor einer Aktion fragt: einmal genehmigen, für diese Sitzung genehmigen
oder ablehnen. Siehe [Genehmigungen](/de/how-to/cookbook/hitl-approvals/).

### Not-Aus (Kill-Switch)

Er stoppt Agenten sofort: alle, einen einzelnen oder die einer Person, einer Gruppe, eines Anbieters
oder eines Servers. Siehe [Not-Aus](/de/how-to/cookbook/kill-switch-drill/).

### Signiertes Protokoll (Ledger)

Die signierte Liste dessen, was auf dem Server geschehen ist: wer was wann getan hat. Die Konsole
nennt sie **Hauptbuch**. `olivares audit verify` zeigt, ob jemand sie verändert hat.

### Rolle

Was eine Person auf dem Server tun darf. Ein **Betrachter** liest. Ein **Mitglied** (Olivares AI
Business) arbeitet nur in den Ordnern, die ihm zugewiesen sind, mit Sitzungen und dem Dateibrowser.
Ein **Entwickler** liest und schreibt in der ganzen Organisation. Ein **Administrator** verwaltet
auch Personen und Einstellungen. Ein **Eigentümer** hat alle Berechtigungen.

### Organisation

Die Personen, Arbeitsbereiche, Schlüssel und das Protokoll, die zusammengehören. Die API nennt sie
`tenant`. Mehrere Organisationen auf einem Server gehören zu Olivares AI Enterprise.

### Passkey

Eine Anmeldung mit Fingerabdruck, Gesicht oder PIN Ihres Geräts, ohne Passwort.

### Einrichtungs-Token

Der Code, der den ersten Administrator anlegt. Der Server zeigt ihn beim ersten Start an. Er beginnt
mit `olst_` und gilt nur einmal.

### API-Schlüssel

Ein Geheimnis, das ein Skript anstelle eines Passworts verwendet. Er beginnt mit `olvk_`, und Sie
können ihn jederzeit widerrufen. Siehe
[API-Schlüssel](/de/how-to/manage-service-account-api-keys-scopes-and-zero-downtime-rotation/).

### Worktree

Eine zweite Arbeitskopie eines Git-Repositorys auf einem eigenen Branch. Zwei Sitzungen in zwei
Worktrees ändern nicht dieselben Dateien.

### Modul

Ein Teil des Servers, den ein Administrator unter **Einstellungen > Module** ein- oder ausschaltet.
Siehe [Module](/de/reference/modules/).

### Edition

Was Ihr Server enthält: Olivares AI Community, Engineer, Business oder Enterprise. Siehe [Open Core
und Lizenzierung](/de/explanation/open-core-and-licensing/).

### Sicherungspaket (Bundle)

Eine verschlüsselte Datei mit den Daten und den Schlüsseln des Servers. Ohne den
Wiederherstellungsschlüssel kann niemand sie öffnen. Bewahren Sie ihn deshalb an einem anderen Ort
auf. Siehe [Sichern und wiederherstellen](/de/how-to/backup-and-restore/).

## Zugriffskarte und Konnektoren

### Zugriffskarte

Sie zeigt, welcher Agent welche Ressource liest oder schreibt, zum Beispiel eine Datei, eine
Datenbank oder einen Dienst. Teil von Olivares AI Engineer.

### Zuordnung

Wie sicher die Zugriffskarte weiß, welcher Agent gehandelt hat. **Exakt**: Der Agent hat eine eigene
Identität. **Näherungsweise**: Das Konto wird gemeinsam genutzt. **Unbekannt**: Die Ressource
zeichnet nicht auf, wer sie genutzt hat.

### Abweichung (Drift)

Der Unterschied zwischen dem, was Agenten dürfen, und dem, was sie getan haben: ein unerwarteter
Zugriff, ein erlaubter, aber nie genutzter Zugriff oder einer, über den der Server noch nicht
entscheiden kann.

### Identität

Eine Person oder ein Programm mit eigenen Anmeldedaten, etwa ein Dienstkonto. Die zweite Art heißt
auch nicht-menschliche Identität (NHI).

### Bestand (Estate)

Alles, was der Server kennt: Agenten, Identitäten, Modelle, Ressourcen und wie sie voneinander
abhängen. Die Konsole zeigt ihn unter **Ressourcen**.

### Befund

Etwas, das dem Server aufgefallen ist und das sich eine Person ansehen sollte, zum Beispiel ein
Geheimnis in einem Befehl.

### Konnektor

Ein Programm, das den Server mit einem anderen System verbindet. Eine Quelle liest daraus, zum
Beispiel das Audit-Log einer Datenbank. Ein Ziel (`sink`) sendet dorthin, zum Beispiel eine
Nachricht an Slack.

### Abdeckung

Wie viele der tatsächlichen Lese- und Schreibzugriffe eine Quelle sehen kann. **Sauber**: alle.
**Verlustbehaftet**: einen Teil. **Undurchsichtig**: keine. **Gemischt**: mehrere Quellen, von denen
jede einen anderen Teil sieht.

### Kollektor

Ein Programm, `olivares collector`, das neben den beobachteten Systemen läuft und dem Server sendet,
was es sieht. Es öffnet keinen Port. Teil von Olivares AI Business.

### MCP-Server

Ein Programm, das Agenten über das Model Context Protocol weitere Werkzeuge gibt. Was es über seine
eigenen Werkzeuge sagt, etwa `readOnlyHint`, ist ein Hinweis und kein Beweis.

### Notfallzugriff (Break-Glass)

Eine Berechtigung, die eine Person für kurze Zeit und mit einer Begründung erhält. Sie kann Agenten
nach einem Not-Aus nicht wieder starten. Teil von Olivares AI Business.
