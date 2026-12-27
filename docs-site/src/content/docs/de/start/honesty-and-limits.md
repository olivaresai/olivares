---
title: Grenzen
description: >-
  Was Olivares AI heute nicht tut: die KI, die es braucht, die Server, auf denen es läuft, seine
  Größengrenzen, was noch nicht fertig ist und welche Zertifikate es nicht hat.
---

Diese Seite nennt, was Olivares AI nicht tut.
Die aktuelle Version ist **<!-- release -->1.0.6<!-- /release -->**.

## Die KI

- **Olivares AI hat kein eigenes KI-Modell.** Sie bringen für jedes Werkzeug ein Konto oder einen
  Schlüssel mit, oder Sie betreiben ein lokales Modell.
- **Claude, Gemini, GPT und Grok laufen bei ihren Herstellern.** Was Sie dort fragen, verlässt Ihren
  Server. Nur ein Modell, das Sie selbst betreiben, zum Beispiel mit Ollama oder vLLM, behält alles auf
  Ihren Maschinen und funktioniert ohne Internetzugang.
- **Jede Person nutzt ihr eigenes Konto oder ihren eigenen Schlüssel.** Sollen mehrere Personen
  denselben Schlüssel nutzen, fügen Sie ihn mit Olivares AI Engineer als Schlüssel der Organisation
  hinzu.
- **Grok Build, Cursor CLI, GitHub Copilot und Muse Code nutzen Ihre gespeicherten Schlüssel nicht.**
  Sie arbeiten mit ihrer eigenen Anmeldung. [Unterstützte Werkzeuge](/de/reference/supported-tools/)
  zeigt, was jedes Werkzeug kann.
- **Olivares AI trainiert keine Modelle, auch nicht durch Fine-Tuning.**

## Der Server

- **Sitzungen brauchen Linux.** Unter Windows nutzen Sie WSL 2 oder Docker Desktop. Unter macOS nutzen
  Sie Docker Desktop: Ein Server, der direkt unter macOS läuft, startet keine Sitzung und antwortet mit
  HTTP 502.
- **Eine Sitzung, die Linux nicht begrenzen kann, startet nicht.** `olivares doctor` sagt, was der
  Server braucht.
- **Olivares AI ist keine Firewall.** Ihr Router, Ihre Firewall und Ihr DNS entscheiden, was eine
  Sitzung in Ihrem Netzwerk erreicht.
- **Eine Installation ist ein Server.** Ein Standby-Server, entfernte Kollektoren und Kubernetes gehören
  zu Olivares AI Business.
- **Es gibt keine gehostete Version.** Sie betreiben den Server.
- **Der Server aktualisiert sich nicht selbst.** Der Paketmanager Ihres Systems kann
  [das für Sie übernehmen](/de/how-to/install-from-packages/#automatische-updates).
- **Eine ältere Version öffnet keine Datenbank, die eine neuere Version geändert hat.** Erstellen Sie
  vor jedem Update ein [Backup](/de/how-to/backup-and-restore/).

## Größen

| Was | Grenze |
|---|---|
| Personen | Keine, in keiner Edition |
| Gleichzeitige Sitzungen | Standardmäßig keine. `OLIVARES_SESSION_MAX_PER_USER` setzt eine pro Person |
| Speicher einer Sitzung | Standardmäßig die Hälfte des Arbeitsspeichers, sofern der Server das durchsetzen kann. `OLIVARES_SESSION_MEMORY_MAX` ändert den Wert |
| Bild in einer Nachricht | Je 3,75 MiB, bis zu 100 in einer Nachricht |
| Dokument in einer Nachricht | 64 MiB |
| Datei, die Sie in der Konsole öffnen oder in einen Ordner hochladen | Standardmäßig 5 MiB. `olivares agent workspace add --max-read` setzt für einen Ordner eine andere Grenze |

## Noch nicht fertig

- **Die meisten Modulrouten der API sind Beta.** Die {{core-paths}} Pfade der
  [stabilen API](/reference/api/) brechen innerhalb von 1.x nicht. Die
  [Beta-Routen](/reference/api-beta/) können sich mit jeder Version ändern.
- **Die Client-Bibliotheken liegen nicht auf npm, PyPI oder Maven Central.**
  [Nehmen Sie sie aus dem Repository](/de/how-to/use-the-client-sdks/).
- **Die Zugriffskarte (Olivares AI Engineer) rät nicht.** Manche Speicher, etwa Redis, SQLite und D1,
  zeichnen nicht auf, wer gelesen oder geschrieben hat: Dort zeigt die Karte `unknown`. Teilen sich
  mehrere Agenten ein Konto, zeigt sie `approximate`.
- **Deploy (Olivares AI Business) ändert nichts, bis Sie einen Executor anbinden.** Bis dahin plant es
  jede Änderung und bittet um Genehmigung.
- **Splunk (Olivares AI Business) erhält das Protokoll über HEC oder einen Universal Forwarder.** Eine
  native Splunk-zu-Splunk-Ausgabe gibt es nicht.

## Zertifikate und Support

- **Es gibt keinen SOC-2-Bericht, kein ISO-27001-Zertifikat und keinen Penetrationstest durch Dritte.**
  [Vertrauen & Beschaffung](/de/explanation/security/trust-and-procurement/) sagt, was Sie selbst
  prüfen können.
- **Olivares AI Community hat keinen Support.** Fragen Sie in den
  [GitHub Discussions](https://github.com/olivaresai/olivares/discussions). Olivares AI Business enthält
  Support per E-Mail.

Tut ein Befehl nicht, was diese Dokumentation sagt,
[eröffnen Sie ein Issue](https://github.com/olivaresai/olivares/issues). Bei einem Sicherheitsproblem
schreiben Sie an **security@olivares.ai**.
