---
title: "Live-Erfassung"
description: >-
  Der Teil des Servers, der Fakten über laufende Sitzungen an andere Module weitergibt. Den Inhalt eines
  Prompts, einer Antwort oder einer Datei gibt er nie weiter.
---

**Edition:** jede Edition, von Olivares AI Community an aufwärts.

Die Live-Erfassung gibt Fakten über laufende Sitzungen an andere Module weiter. Sie hat keine eigene
Seite und keine eigene API, und Sitzungen brauchen sie nicht. Ein Administrator schaltet sie unter
**Einstellungen > Module** ein oder aus.

| Was sie weitergibt | Wer es nutzt | Wann |
|---|---|---|
| Die Namen dessen, was eine Sitzung nutzt: ein Dateipfad, eine Webadresse ohne Abfrageteil, der Name eines Programms, ein MCP-Werkzeug | Die Schutzleitplanken von Olivares AI Engineer, die in diesen Namen nach Geheimnissen und personenbezogenen Daten suchen | Nur wenn Sie es einschalten |
| Die Kosten der Modellaufrufe, die der Server selbst macht | Die Kostenangaben in der Konsole | Immer |

Sie gibt nur Namen und Zahlen weiter. Der Inhalt von Prompts, Antworten, Dateien und Befehlen bleibt, wo
er ist.

## Die Namen auf Geheimnisse prüfen

Wenn Olivares AI Engineer aus einem Paket installiert ist, setzen Sie die Variable auf dem Server und
starten ihn neu:

```bash
echo 'OLIVARES_LIVEINGEST_INSPECT_OBSERVED_REFS=1' | sudo tee -a /etc/olivares/olivares.env
sudo systemctl restart olivares
```

Die Schutzleitplanken können dann ein Geheimnis in einem Dateipfad finden. Ein Geheimnis in einer Datei,
einem Prompt oder einer Antwort finden sie nicht, weil die Live-Erfassung diesen Inhalt nicht weitergibt.

## Verwandte Seiten

- [Alle Module](/de/reference/modules/overview/)
- [Umgebungsvariablen](/de/reference/configuration/)
