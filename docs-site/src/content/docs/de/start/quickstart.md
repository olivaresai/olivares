---
title: Schnellstart
description: >-
  Installieren Sie Olivares AI mit zwei Befehlen auf einem Linux-Server, öffnen Sie es von Ihrem Computer aus und starten Sie die erste Sitzung mit Claude Code oder einem anderen KI-Tool.
---

Sie brauchen einen Linux-Server, auf dem Sie `sudo` verwenden können, und einen Computer mit einem Browser.

## 1. Auf dem Server installieren

<!-- olv-check: skip: installs from the published package repository, not the binary built from this tree -->
```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

Der erste Befehl installiert das signierte Paket und startet den Dienst. Der zweite gibt ein einmaliges Einrichtungstoken aus.

Für Docker, Windows, macOS oder ein fertiges Server-Image siehe [andere Installationswege](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md). Für ein ganzes Unternehmen siehe [im eigenen Netzwerk installieren](/de/how-to/install-on-your-network/).

**Zum Ausprobieren ohne root** führen Sie stattdessen diese Befehle aus und lassen das Terminal offen:

<!-- olv-check: skip: installs the latest published release, not the build of this tree; the check runs the binary built from this tree as `olivares` -->
```bash
curl -fsSL https://olivares.ai/olivares/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
```

<!-- olv-check: background -->
```bash
olivares quickstart
```

`olivares quickstart` gibt die Adresse und das Token aus. Unter Ubuntu 24.04 und neuer bietet der Installer stattdessen das signierte Paket an und fragt, bevor er `sudo` ausführt.

## 2. Von Ihrem Computer aus öffnen

1. Öffnen Sie `https://<server>:8443`. Der Browser warnt Sie, weil der Server sein Zertifikat selbst signiert. Die Seite `https://<server>:8443/trust` zeigt, wie Sie ihm einmalig vertrauen.
2. Fügen Sie das Token ein und geben Sie Ihre E-Mail-Adresse und ein Passwort ein. Sie sind jetzt der Administrator.
<!-- olv-act: first-admin -->

## 3. Bei einem Tool anmelden

Öffnen Sie **KI-Werkzeuge**, installieren Sie das gewünschte Tool und melden Sie sich mit Ihrem eigenen Konto an. Für einen API-Schlüssel oder ein lokales Modell wählen Sie **Anbieter**: siehe [einen Anbieter hinzufügen](/de/how-to/add-a-provider/).

<img class="light:sl-hidden" src="/overview/05-connect-account-dark.webp" alt="Der Dialog zur Anmeldung bei Claude Code: eine Schaltfläche öffnet die Anmeldeseite, und ein Feld nimmt den Code von dieser Seite auf.">
<img class="dark:sl-hidden" src="/overview/05-connect-account-light.webp" alt="Der Dialog zur Anmeldung bei Claude Code: eine Schaltfläche öffnet die Anmeldeseite, und ein Feld nimmt den Code von dieser Seite auf.">

## 4. Eine Sitzung starten

1. Öffnen Sie **Sitzungen** und wählen Sie **Neue Sitzung**.
2. Wählen Sie das Tool und einen Ordner auf dem Server.
3. Drücken Sie **Starten** und schreiben Sie, was erledigt werden soll.

Der Agent arbeitet auf dem Server. Sie können den Browser schließen und später zurückkommen. In der Sitzung öffnet **Terminal öffnen** ein Terminal im selben Ordner, und **Änderungen** zeigt den Diff.

<img class="light:sl-hidden" src="/overview/03-session-dark.webp" alt="Eine Sitzung: das Gespräch, jeder Befehl und jede Änderung und die geänderten Dateien.">
<img class="dark:sl-hidden" src="/overview/03-session-light.webp" alt="Eine Sitzung: das Gespräch, jeder Befehl und jede Änderung und die geänderten Dateien.">

## Wenn es nicht weitergeht

- **Die Seite öffnet sich nicht:** Öffnen Sie den TCP-Port 8443 in der Firewall des Servers.
- **`this server cannot confine sessions`:** Der Server ist ein Mac, oder sein Linux erlaubt die Abschottung nicht. Auf Mac oder Windows verwenden Sie [Docker Desktop](https://github.com/olivaresai/olivares/blob/main/deploy/compose/README.md#session-confinement-on-docker-desktop).
- **Alles andere:** Führen Sie auf dem Server `olivares doctor` aus und schreiben Sie uns in den [Discussions](https://github.com/olivaresai/olivares/discussions), wo es stehen geblieben ist.

## Weiter

- [Für ein Team installieren](/de/how-to/install-on-your-network/): der Name, das Zertifikat und die ersten Personen.
- [Das signierte Protokoll prüfen](/de/tutorials/zero-to-graph/): was ausgeführt wurde.
- [Sichern und wiederherstellen](/de/how-to/backup-and-restore/).
- [Was jedes Tool kann](/de/reference/supported-tools/) und [die Grenzen](/de/start/honesty-and-limits/).
