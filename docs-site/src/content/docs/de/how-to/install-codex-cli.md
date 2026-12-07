---
title: Die Codex-CLI installieren
description: >-
  Die offizielle OpenAI-Codex-CLI mit Olivares AI installieren oder prüfen, die Sonde
  festhalten, verwaltete Konfiguration erstellen und eine gesteuerte Sitzung starten oder
  beenden.
---

Olivares AI installiert die **offizielle Codex-CLI**. Es bündelt keine eigene Kopie von Codex
und ersetzt `codex` nicht.

## 1. Installieren oder prüfen

```sh
olivares agent tool detect --driver codex --probe-path /usr/local/bin/codex
olivares agent tool plan --driver codex --version latest
olivares agent tool install --driver codex --version latest --yes
olivares agent tool list -o json
```

Olivares AI bezieht Codex aus den Releases des offiziellen Repositorys `openai/codex` auf
GitHub. Für `latest` und `stable` liest es das Release, das GitHub als neuestes nennt. Es lädt das
Archiv für die Plattform herunter und vergleicht dessen SHA-256 mit dem Digest aus der
Prüfsummendatei des Releases (`codex-package_SHA256SUMS`), bevor es etwas ablegt. Das
Installationsskript des Herstellers führt es nie aus. Eine Version, die die offiziellen Releases
nicht als stabiles Release nennen, wird mit `version_unknown` abgelehnt.

Der Beleg (Receipt) hält die Version, den Digest des geladenen Objekts, die `--version`-Sonde und
die Verifikationsklasse `github-release-sha256` fest. Eine Sonde ist keine Authentifizierung. Das
Vorhandensein von `~/.codex/auth.json` wird nur als Dateivorhandensein gemeldet.

**Verifikationsklasse.** Der SHA-256-Vergleich zeigt, dass das Archiv dasjenige ist, das das
offizielle Release aufführt. Er ist keine Signatur des Herausgebers, und der Beleg bezeichnet ihn
nicht als solche. Ein Codex-Binary, das bereits auf dem Host liegt, braucht keine Installation:
`detect` findet es, prüft es mit `--version`, und Olivares AI steuert es.

Linux auf amd64 und arm64 wird angeboten. macOS und Windows werden in diesem Ausbauschritt nicht
angeboten.

## 2. Verwaltete Konfiguration

Die Richtliniendatei-Verwaltung (`olivares codex managed-config`) erfordert
**Olivares AI Engineer** (in Olivares AI Community endet der Befehl mit Exit-Code `9`):

```sh
olivares codex managed-config --policy policy.json \
  --requirements-out /etc/codex/requirements.toml \
  --managed-config-out /etc/codex/managed_config.toml
```

`requirements.toml` ist die Ebene, die sich nicht überschreiben lässt. `managed_config.toml`
enthält Standardwerte. Die Tabelle dazu, was sich durchsetzen und was sich nur beobachten lässt,
steht unter [Codex integrieren](/de/how-to/integrations/codex/).

## 3. Starten und beenden

Die Engine kann eine verwaltete Installation oder ihren `PATH` verwenden. So wählen Sie ein
offizielles Binary ausdrücklich aus:

```sh
export OLIVARES_SESSION_RUNTIME_CODEX_BIN=/var/lib/olivares/tools/codex/<version>-<platform>/bin/codex
```

Ist diese Variable nicht gesetzt, verwendet die Sitzungslaufzeit die neueste verifizierte
verwaltete Installation und danach `codex` im `PATH` der Engine. Das Programm wird beim Start
aufgelöst.

```sh
olivares agent session create --name "codex-work" --workspace ws-123 --provider-profile prof-123
olivares agent session stop run-123
```

Erstellen und Beenden laufen über die Sitzungs-API und hinterlassen einen Datensatz des verwalteten
Laufs. Die CLI startet Codex nicht selbst.

Weitere Betriebsregeln: [Eine Anbietersitzung betreiben](/de/how-to/operate-provider-sessions/).
