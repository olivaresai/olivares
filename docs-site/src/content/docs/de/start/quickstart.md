---
title: Schnellstart
description: >-
  Olivares AI Community installieren, die Konsole von einem anderen Rechner
  öffnen, den ersten Administrator anlegen, einen Anbieter hinzufügen, in einem
  Ordner arbeiten und das signierte Protokoll prüfen.
---

Diese Seite führt Sie durch die erste Stunde mit Olivares AI Community. Jeder Schritt
nutzt nur, was die kostenlose Edition enthält. Schritte, die Olivares AI Engineer
brauchen, stehen am Ende in [einem eigenen Abschnitt](#olivares-ai-engineer-die-zugriffskarte).

Die Seite ist ein Lernpfad auf einem Server. Alle Installationsoptionen finden Sie unter
[Self-Hosting](/de/how-to/self-hosting/). Den Docker-Compose-Weg im Detail beschreibt
[Ihre erste Stunde](/de/how-to/first-hour/).

:::note[Linux-Host oder Docker Desktop für Sitzungen erforderlich]
Sitzungen (Schritte 5 und 6) brauchen einen Linux-Host für die Begrenzung auf Betriebssystemebene. Ein nativer macOS-Server lehnt den Start einer Sitzung ab: Er antwortet mit HTTP 502 und `this server cannot confine sessions`. Überspringen Sie auf einem Mac (oder unter Windows) die native Installation unten und betreiben Sie den Server stattdessen in Docker Desktop – siehe [Docker Desktop on macOS](https://github.com/olivaresai/olivares/blob/main/deploy/compose/README.md#session-confinement-on-docker-desktop).
:::

## 1. Installieren

Installieren Sie auf einem Linux-Server aus dem signierten Paket-Repository
(`https://packages.olivares.ai`, OpenPGP-Fingerabdruck
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`).

**AlmaLinux 10 (dnf):**

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

**Debian 12 und 13, Ubuntu 24.04 und 26.04 (apt):**

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

In einer POSIX-Shell ausführen (`bash`, `sh` oder `zsh`; nicht `fish`).

Erzeugen Sie bei einer Paketinstallation das einmalige Setup-Token als root im
Server-Terminal: `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`
(siehe [Aus einem Paket installieren](/de/how-to/install-from-packages/)). Das Paket hat
den Server bereits gestartet (`systemctl status olivares`): fahren Sie mit Schritt 2 und dem Namen oder der Adresse dieses Servers fort.

Um Olivares AI unter Linux ohne root in einem Terminal auszuprobieren (auf macOS verwenden Sie stattdessen Docker Desktop wie oben beschrieben), laden Sie das
Installationsskript herunter, lesen Sie es und führen Sie es dann aus. Unter Alpine führen Sie zuerst als root `apk add curl` aus.

```bash
curl -fsSLo install.sh https://olivares.ai/olivares/install.sh
less install.sh
sh install.sh
export PATH="$HOME/.local/bin:$PATH"
```

Das Installationsskript legt `olivares` in `~/.local/bin` ab, oder in `/usr/local/bin`,
wenn es dort schreiben kann. Wo `~/.local/bin` nicht in Ihrem `PATH` liegt (wie unter
Debian, Arch und Alpine), führen Sie die `export`-Zeile auch im zweiten Terminal aus. Auf Hosts, deren Kernel unprivilegierte Benutzer-Namespaces über AppArmor einschränkt (Standard auf Ubuntu-24.04- und Ubuntu-26.04-Hosts), installiert das Programm nichts und nennt den Grund: Installieren Sie dort aus dem [APT-Repository](/de/how-to/install-from-packages/).

Starten Sie den Server nach dem Installationsskript und lassen Sie ihn laufen. Führen Sie die Befehle der nächsten
Schritte in einem zweiten Terminal aus:

```bash
olivares quickstart
```

`olivares quickstart` startet den Server mit den sicheren Standardwerten: TLS mit einem
Zertifikat, das der Server selbst erzeugt, keine Standard-Anmeldedaten und ein
SQLite-Store. Er lauscht auf allen Schnittstellen, auf Port 8443 für die Konsole und auf
Port 8444 für gRPC. Er gibt die Konsolenadresse und ein einmaliges Setup-Token aus.

Um die Konsole nur auf diesem Rechner zu halten, fügen Sie die Loopback-Adressen hinzu:

```bash
olivares quickstart --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444
```

Weitere Installationswege stehen in [INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md).
Die Erste-Stunde-Prüfung eines Release läuft auf dem Docker-Compose-Weg.

## 2. Die Konsole von einem anderen Rechner öffnen

Öffnen Sie auf einem zweiten Rechner im selben Netzwerk `https://<host>:8443` in einem
Browser. `<host>` ist der Name oder die Adresse, die `olivares quickstart` als
`Console (LAN)` ausgegeben hat, oder nach einer Paketinstallation der Name oder die Adresse dieses Servers.

Der Browser warnt vor dem Zertifikat, weil der Server es selbst erzeugt hat. Um ihm
einmalig zu vertrauen, laden Sie die Zertifizierungsstelle des Servers herunter und
fügen Sie sie Ihrem Browser oder System hinzu:

```bash
curl -k -o olivares-ca.crt https://<host>:8443/v1/server/ca.crt
```

Der Download braucht keine Anmeldung. Er läuft über einen Kanal, dem Sie noch nicht
vertrauen. Vergewissern Sie sich daher, dass Sie Ihren eigenen Server öffnen, bevor Sie
die Zertifizierungsstelle hinzufügen.

Alle, die die Konsole nutzen, vertrauen dem Server einmalig auf ihrem eigenen Computer,
ohne Kommandozeile: Die Seite `https://<host>:8443/trust` bietet dieselbe Datei und die
Schritte für Windows, macOS, Linux, Firefox, Android und iPhone an. Hat Ihr Unternehmen
ein eigenes Zertifikat, lädt die IT es unter **Einstellungen**, **Serveradresse**,
**Zertifikat** hoch, und niemand muss etwas installieren. Siehe
[Im eigenen Netzwerk installieren](/de/how-to/install-on-your-network/).

## 3. Den ersten Administrator anlegen

Geben Sie in der Konsole das einmalige Token aus Schritt 1, Ihre E-Mail-Adresse und ein
Passwort ein. Die Konsole meldet Sie an und öffnet **Sitzungen**. Halten Sie Token und
Passwort geheim.

Lokale Benutzer sind kostenlos und unbegrenzt. Laden Sie weitere Personen aus der
Konsole ein, wenn Sie so weit sind.

## 4. Einen Anbieter hinzufügen

Öffnen Sie **KI-Werkzeuge** (`/agent-tools`). Jedes offizielle Werkzeug zeigt, ob es
installiert und angemeldet ist. Installieren Sie das gewünschte Werkzeug und schließen
Sie dessen eigene Anmeldung ab.

Um stattdessen einen API-Schlüssel oder ein lokales Modell zu verwenden, öffnen Sie
**Werkzeuge**, wählen **Anbieter** und drücken **API-Schlüssel hinzufügen**. Siehe
[Anbieter hinzufügen](/de/how-to/add-a-provider/).

## 5. Eine Sitzung in einem Ordner starten

1. Öffnen Sie **Sitzungen** und wählen Sie **Neue Sitzung**.
2. Wählen Sie ein bereites Werkzeug und einen Ordner auf dem Server.
3. Drücken Sie **Starten** und senden Sie Ihre erste Nachricht in der Unterhaltung.

Unter Linux läuft die Sitzung innerhalb der Isolation des Betriebssystems. Die Sitzungen
und Konten jeder Person gehören ihr allein, auch die des Administrators.

## 6. Terminal, Diff und Git verwenden

Jede Sitzung hat ein echtes Terminal in ihrem Ordner. Wählen Sie in der Sitzung
**Terminal öffnen**. **Neues Terminal** öffnet ein weiteres.

Der Tab **Änderungen** zeigt als Diff, was die Sitzung im Ordner geändert hat. Der Tab
**Dateien** durchsucht, zeigt, lädt hoch und lädt herunter die Dateien der Sitzung. Der
Bereich **Git** stagt, committet und wechselt Branches. Ein Push oder ein Pull Request
verlangt eine einzige Freigabe für die ganze Veröffentlichung.

Git läuft im Terminal nur in einem Repository, dessen Konfiguration kein Programm ausführen und keine Zugangsdaten anderswohin senden kann, oder in einem, das Sie so akzeptiert haben, wie es jetzt ist; jedes andere wird mit dem Befehl abgelehnt, der es akzeptiert, `olivares git trust <path>`, oder **Git-Repository akzeptieren…** im Menü des Terminals. Eine spätere Änderung der Konfiguration beendet die Akzeptanz, und ein Agent kann nie akzeptieren. Siehe [Git im Terminal einer Person](/de/reference/session-runtime-api/#git-im-terminal-einer-person-olivares-ai-community).

## 7. Das signierte Protokoll prüfen

Olivares AI schreibt ein signiertes Protokoll dessen, was gelaufen ist. Öffnen Sie in der
Konsole **Audit-Hauptbuch**, um es zu lesen. Um zu prüfen, dass das Protokoll unversehrt
ist, verifizieren Sie es auf der Kommandozeile.

Die Kommandozeile braucht `curl`, `python3` und die Datei `olivares-ca.crt`, die Sie in
Schritt 2 gespeichert haben. Lesen Sie zuerst Ihre Mandanten-ID vom Server. Geben Sie
Ihre eigene E-Mail-Adresse ein, dann das Passwort an der Eingabeaufforderung. Die Befehle
funktionieren in bash und in zsh:

```bash
BASE=https://<host>:8443
printf 'Email: '; read -r EMAIL
printf 'Password: '; stty -echo; read -r PASSWORD; stty echo; echo
TOKEN="$(EMAIL="$EMAIL" PASSWORD="$PASSWORD" python3 -c 'import json,os;print(json.dumps({"email":os.environ["EMAIL"],"password":os.environ["PASSWORD"]}))' \
  | curl -sf --cacert olivares-ca.crt -X POST "$BASE/v1/auth/login" \
      -H 'Content-Type: application/json' --data-binary @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')"
TENANT="$(printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sf --cacert olivares-ca.crt "$BASE/v1/auth/whoami" -H @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["grants"][0]["tenant"])')"
```

Führen Sie dann auf dem Server als der Benutzer aus, der ihn betreibt:

```bash
olivares audit verify --tenant "$TENANT"
```

Beide Audit-Befehle lesen das Datenverzeichnis, das `olivares quickstart` verwendet. Ein
Server, der aus der paketierten systemd-Unit gestartet wurde, hält seine Daten in
`/var/lib/olivares`, das nur der Benutzer `olivares` lesen kann: Führen Sie die Befehle
als dieser Benutzer aus und fügen Sie `--data-dir /var/lib/olivares` hinzu, zum Beispiel
`sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant "$TENANT"`.

Der Bericht ist JSON. `chain` und `event_sigs` decken jedes Ereignis ab. `status` ist
`ok`, wenn ein signierter Checkpoint die Kette abdeckt, und `latest_attested_at` nennt,
wann dieser Checkpoint signiert wurde. Der Server signiert einen, sobald die Einrichtung
abgeschlossen ist, bei jedem Start und nach einem Zeitplan, daher meldet ein neuer Server
bereits `ok`. `unattested` bedeutet, dass noch kein signierter Checkpoint existiert. Das
ist keine Manipulation. Einträge nach dem neuesten Checkpoint deckt der nächste ab. Um sie
jetzt abzudecken, schreiben Sie einen Checkpoint und verifizieren Sie erneut. Mit
`--strict` endet der Befehl nur dann mit Status 0, wenn der Status `ok` ist:

```bash
olivares audit checkpoint --tenant "$TENANT"
olivares audit verify --tenant "$TENANT" --strict
```

## Olivares AI Engineer: die Zugriffskarte

Die Zugriffskarte braucht Olivares AI Engineer. Nichts in den obigen Schritten nutzt sie.

Ein Server mit Olivares AI Community lehnt jede Anfrage an die Zugriffskarte ab, auch
lesende. Er antwortet mit `403` und dem Code `edition_required` und nennt
Olivares AI Engineer.

Auf einem Server mit einer Lizenz für Olivares AI Engineer
([Lizenz installieren](/de/how-to/install-a-license/)) ist die Zugriffskarte auf einem
frischen Server aus. Ein Administrator schaltet **Zugriffskarte** unter
**Einstellungen > Module** ein und wählt **Anwenden**. Die Änderung gilt sofort, und keine
laufende Sitzung wird gestoppt. Dann lesen zwei Anfragen den Graphen und seinen
Permitted-vs-Observed-Drift:

```bash
printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sS --cacert olivares-ca.crt "$BASE/v1/m/accessmap/graph?limit=200" \
      -H @- -H "X-Olivares-Tenant: $TENANT"
printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sS --cacert olivares-ca.crt "$BASE/v1/m/accessmap/drift" \
      -H @- -H "X-Olivares-Tenant: $TENANT"
```

Auf einem Server mit Olivares AI Community geben die beiden Anfragen, wie in dieser
Prüfung, die `403` aus.

`$BASE`, `$TOKEN` und `$TENANT` sind die aus Schritt 7. Der Graph ist nur so vollständig
wie die Quellen, die Sie anbinden: Siehe [Eine Quelle anbinden](/de/how-to/connect-a-source/)
und die Referenz der Zugriffskarte (Olivares AI Engineer). Die Prüfung
dieser Seite belegt die Ablehnung auf Olivares AI Community. Sie misst nicht die Antworten
eines Servers mit Olivares AI Engineer.

Die Routen `/v1/m/accessmap/*` gehören nicht zum stabilen Kernvertrag mit
{{core-paths}} Pfaden. Sie werden als eigenes Beta-Dokument veröffentlicht, die
[Modulrouten-Referenz](/reference/api-beta/).

## Diese Seite selbst prüfen

Die Befehle dieser Seite sind der Test. Aus einem Checkout des Repositorys liest
`scripts/check-docs-commands.py` jeden `bash`-Block dieser Seite und der beiden Tutorials
und führt genau diese Zeichen in dieser Reihenfolge auf einer frischen Installation eines
aus dem Baum gebauten Binarys aus. Ein Block, der nicht laufen darf, ist im Quelltext der
Seite mit seinem Grund markiert. Den Browser-Schritt, den ersten Administrator anzulegen,
erledigt die Prüfung mit der Setup-Anfrage. Sie startet keine Sitzung, daher sind die
Schritte 4 bis 6 nicht Teil davon. Ein zweiter Test, `TestFirstHourPagesMatchThePlacement`,
prüft die Edition-Markierungen und API-Befehlsblöcke dieser Seiten gegen die Platzierung
des Servers und prüft genannte kostenpflichtige Editionen gegen die Markierungen ihres
Absatzes.

```bash
task smoke:quickstart
```

## Nächste Schritte

- [Ihre erste Stunde](/de/how-to/first-hour/): die Docker-Compose-Installation, Schritt für Schritt.
- [Single Node (systemd)](/de/tutorials/getting-started/single-node/): ein Dienst auf einem Linux-Rechner.
- [Sichern und wiederherstellen](/de/how-to/backup-and-restore/): den Server sichern und auf einem zweiten Rechner wiederherstellen.
- [Security-Hardening](/de/how-to/security-hardening/): sichere Standardwerte und das Verifizieren eines Release.
- [Grenzen](/de/start/honesty-and-limits/): was heute läuft und was nicht.
