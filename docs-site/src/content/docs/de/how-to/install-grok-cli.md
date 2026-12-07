---
title: Die Grok-CLI installieren
description: >-
  Die offizielle Grok-Build-CLI mit Olivares AI installieren oder prüfen, die Sonde festhalten,
  verwaltete Anforderungen erstellen und eine gesteuerte Sitzung starten oder beenden.
---

Olivares AI installiert die **offizielle Grok-Build-CLI**. Es bündelt keine eigene Kopie von Grok
und ersetzt `grok` nicht.

## 1. Installieren oder prüfen

```sh
olivares agent tool detect --driver grok --probe
olivares agent tool plan --driver grok --version stable
olivares agent tool install --driver grok --version stable --yes
olivares agent tool list -o json
```

**Fragen Sie nach dem Kanal, den der Ursprung veröffentlicht.** Der Grok-Ursprung veröffentlicht
`stable`. Für `latest` antwortet er mit HTTP 404, und Olivares AI lehnt dann mit `version_unknown`
ab und gibt die URL und den Status aus. Kanalnamen gehören dem Hersteller.

Der Beleg (Receipt) hält die Version, den gemessenen Digest, die `--version`-Sonde und die
Verifikationsklasse fest. Eine Sonde ist keine Authentifizierung. Das Vorhandensein von
`~/.grok/config.toml` wird nur als Dateivorhandensein gemeldet.

**Verifikationsklasse:** Die Ursprungsinstallation von Grok ist `none-origin-only`. Olivares AI
lädt vom offiziellen HTTPS-Ursprung, legt `bin/grok` ab und prüft mit `--version`. Das ist
**keine** Signatur des Herausgebers. Der Beleg sagt das auch so.

Linux auf amd64 und arm64 wird angeboten. macOS und Windows werden in diesem Ausbauschritt nicht
angeboten.

## 2. Verwaltete Konfiguration

Die Richtliniendatei-Verwaltung (`olivares grok managed-config`) erfordert
**Olivares AI Engineer** (in Olivares AI Community endet der Befehl mit Exit-Code `9`):

```sh
olivares grok managed-config --policy policy.json \
  --requirements-out /etc/grok/requirements.toml
```

Grok **hält sich zwingend an** `/etc/grok/requirements.toml` als oberste Ebene (Sandbox-Profil und
MCP-Allowlist). Ein Benutzer kann einen Hook dennoch abschalten, indem er seinen Namen in
`~/.grok/disabled-hooks` einträgt; diese Datei ist **nur beobachtbar**.

Die Tabelle dazu, was sich durchsetzen und was sich nur beobachten lässt, steht unter
[Grok Build integrieren](/de/how-to/integrations/grok/).

## 3. Starten und beenden

Legen Sie das offizielle Binary fest oder verwenden Sie einen Beleg einer verwalteten
Installation:

```sh
export OLIVARES_SESSION_RUNTIME_GROK_BIN=/var/lib/olivares/tools/grok/<version>-<platform>/bin/grok
```

Ist diese Variable nicht gesetzt, verwendet die Sitzungslaufzeit die neueste verifizierte
verwaltete Installation und danach `grok` im `PATH` der Engine. Das Programm wird beim Start
aufgelöst.

```sh
olivares agent session create --name "grok-work" --workspace ws-123 --provider-profile prof-123
olivares agent session stop run-123
```

Erstellen und Beenden laufen über die Sitzungs-API und hinterlassen einen Datensatz des verwalteten
Laufs. Die Kompatibilität mit einem angemeldeten offiziellen Grok-Konto wird hier **nicht
behauptet**.

## 4. Anforderungen und Grenzen

Jeder Schritt einer Grok-Build-Sitzung, gemessen auf der Engine mit der offiziellen CLI (der Inhalt
des Container-Images wird aus dessen Dockerfile gelesen):

| Schritt | Was man wissen muss |
| --- | --- |
| Installation | `olivares tool install grok` nimmt den Kanal `stable` vom offiziellen Ursprung. Die Prüfung gilt nur dem Ursprung, wie oben beschrieben. |
| Bindung | Grok Build läuft nur mit seiner eigenen Anmeldung. Es kann nicht mit einem Schlüssel aus „Anbieter“ laufen: Der Schlüssel bleibt im Server, und die Anfragen von Grok Build laufen nicht über den Server. Verwenden Sie OpenCode mit einem `xai`-Schlüssel an der eigenen Adresse von xAI, oder melden Sie Grok Build unter **KI-Werkzeuge** an. In diesem Release läuft kein Werkzeug mit einem `xai`-Schlüssel und einer eigenen `base_url`. |
| Start | Unter Linux starten die Voreinstellungen ask, read-only, edits-only und edits-and-commands Groks eigene Sandbox, die bubblewrap (`bwrap`) braucht. Ohne sie wird der Start abgelehnt, bevor etwas läuft, und die Meldung nennt das Paket. Das offizielle Container-Image liefert bubblewrap nicht mit; installieren Sie bubblewrap daher auf dem Host der Engine, um Grok-Build-Sitzungen zu starten. |
| Antworten, beenden, fortsetzen | Eine fortgesetzte Sitzung führt dieselbe Unterhaltung weiter. |

Weitere Betriebsregeln: [Eine Anbietersitzung betreiben](/de/how-to/operate-provider-sessions/).
