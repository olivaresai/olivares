---
title: Eine Lizenz installieren und zu Olivares AI Engineer oder Olivares AI Business wechseln
description: >-
  Wohin eine erworbene Lizenz gehört, wie Sie sie ohne Neustart der Engine installieren,
  wie Sie die installierte Lizenz prüfen und wie der Wechsel von Olivares AI Community zu Olivares AI Engineer oder Olivares AI Business in-place erfolgt. Die Ed25519-Verifizierung ist offline — kein Netzwerkaufruf
  begründet eine Berechtigung.
---

Sie haben einen Plan gekauft und eine Lizenz erhalten. Diese Seite erklärt, was Sie damit
tun: wo die Datei abgelegt wird, wie Sie sie auf eine laufende Engine anwenden, wie Sie die
installierte Lizenz auslesen und — falls Sie einen Olivares AI Engineer- oder Olivares AI Business-Plan gekauft haben — wie Sie
das Olivares AI Community-Binary ohne Neuinstallation gegen das kommerzielle Binary austauschen.

:::note[Die Lizenz, nicht das Binary, schaltet die kommerziellen Funktionen ein]
**Das lizenzierte Build (Olivares AI Engineer und Olivares AI Business sind ein Build) führt eine kommerzielle Funktion nur aus, solange eine gültige Lizenz
installiert ist, deren Berechtigungen sie umfassen.** Es prüft die Lizenz offline, auf dem
Rechner, bei jeder Nutzung. Ohne Lizenz oder mit einer abgelaufenen oder widerrufenen Lizenz
antwortet neue Arbeit dieser Funktion mit `403 edition_required`; Lesen, Prüfen und Exportieren
Ihrer Daten funktionieren weiter, und keine Lizenz begrenzt Benutzerkonten — selbst gehostete
Benutzer sind in jeder Stufe unbegrenzt. Das Olivares AI Community-Binary liest nie eine Lizenz, um etwas
ein- oder auszuschalten.

**Eine aktive Lizenz gewährt Zugang zu kommerziellen Artefakten.** Die Offline-Installation (`olivares upgrade --bundle`) erfordert das Olivares AI Enterprise-Binary. Olivares AI Enterprise installiert ein signiertes Olivares AI Community-Bundle ohne Lizenz; ein kommerzielles Bundle erfordert eine aktive, offline geprüfte Lizenz. Olivares AI Community, Olivares AI Engineer und Olivares AI Business unterstützen `--bundle --check`, ohne eine Lizenz zu lesen oder das Bundle zu installieren.
:::

## Was Sie erhalten haben

| Ihr Kauf | Was Sie erhalten | Was Sie damit tun |
|---|---|---|
| Olivares AI Community | nichts zu installieren | läuft bereits — nichts auf dieser Seite ist anwendbar |
| Olivares AI Engineer, selbst gehostet | eine **Lizenzdatei** und ein **Download-Token** | Lizenz installieren, dann zum lizenzierten Binary wechseln |
| Olivares AI Business (einschließlich Installationen mit einem Vertrag für Olivares AI Enterprise), selbst gehostet | eine **Lizenzdatei** und ein **Download-Token** | Lizenz installieren, dann zum kommerziellen Binary wechseln |

Die Lizenz ist ein einzelner signierter Blob. Speichern Sie ihn als Datei —
`customer.license`, oder unter einem beliebigen Namen — und bewahren Sie das Download-Token
aus derselben E-Mail auf: Beide werden in unterschiedlichen Schritten verwendet, und nur die
Lizenz wird installiert.

## Ohne Installation prüfen

Lesen Sie den Berechtigungsnachweis aus der Datei, damit er weder in den Prozessargumenten noch
in der Shell-Historie landet:

```sh
olivares license verify --file ./customer.license
```

Die Prüfung gibt die signierten Angaben und den aktuellen Status aus, ohne die Lizenz zu
installieren oder zu ändern. Um sie stattdessen von der Standardeingabe zu lesen:

```sh
olivares license verify - < ./customer.license
```

## 1 · Lizenz installieren

```sh
sudo olivares license install ./customer.license --data-dir /var/lib/olivares
```

Bei einer deb- oder rpm-Installation gehört das Datenverzeichnis `/var/lib/olivares` dem Dienstkonto `olivares`, und kein anderes Konto kann es lesen: Führen Sie die Befehle dieser Seite mit `sudo` aus. Was sie dort schreiben, geht an dieses Konto über, wie die eigenen Dateien der Engine. Unter einem anderen Konto lehnen sie ab, bevor sie etwas lesen, und nennen die beiden Befehle, die funktionieren. Um sie stattdessen als Dienstkonto auszuführen, geben Sie die Lizenz über die Standardeingabe: `sudo -u olivares olivares license install - --data-dir /var/lib/olivares < ./customer.license`.

Der Befehl **verifiziert den Blob, bevor er etwas schreibt**, und zwar gegen den in Ihrem
Build eingebetteten öffentlichen Ed25519-Schlüssel. So schlägt ein abgeschnittenes Copy-and-
Paste hier fehl und nicht erst beim nächsten Start. Bei Erfolg schreibt er
`<data-dir>/license.key` mit Modus `0600` — die kanonische ruhende Lizenz, die die Engine
standardmäßig liest.

Übergeben Sie `-` statt eines Pfads, um den Blob von der Standardeingabe zu lesen:

```sh
pbpaste | sudo olivares license install - --data-dir /var/lib/olivares
```

Die Installation über eine vorhandene Lizenz **ersetzt** diese atomar und gibt aus, welche
Lizenz ersetzt wurde.

### Auf eine laufende Engine anwenden — ohne Neustart

Eine laufende Engine übernimmt die neue Lizenz in-place. Jede dieser Optionen bewirkt das:

```sh
sudo systemctl reload olivares                # a package install: its unit signals the engine
kill -HUP "$(pidof olivares)"                 # an engine you started yourself
curl -X POST .../v1/console/runtime/reload    # the API half
```

…oder die Reload-Steuerung der Konsole. Ein Neustart funktioniert ebenfalls, ist aber nicht
erforderlich.

### Wo die Engine sucht — in dieser Reihenfolge

Falls Sie die Lizenz bereits auf andere Weise einspeisen, beachten Sie, dass die Datei im
Datenverzeichnis die **niedrigste** von vier Quellen ist. Die Engine löst sie mit der höchsten
Priorität zuerst auf:

1. `--license <path>` (oder `LicenseFile` in der Konfigurationsdatei)
2. `OLIVARES_LICENSE_PATH=<path>`
3. `OLIVARES_LICENSE=<blob>` — die Lizenz direkt in der Umgebung
4. `<data-dir>/license.key` — was `license install` schreibt

`license install` **verweigert** den Vorgang, wenn der Befehl erkennen kann, dass ein Override
Vorrang vor der Datei hat, die er schreiben will: Eine Installation unter einem solchen Override
würde eine Datei hinterlassen, die die Engine nie liest, und Sie sähen Exit 0 ohne Änderung. Der
Befehl nennt den gefundenen Override, und `--force` stellt die Datei trotzdem bereit — der
legitime Fall ist ein Override, den Sie gleich entfernen werden.

:::caution[Was diese Verweigerung erkennen kann — und was nicht]
Der Befehl liest `OLIVARES_LICENSE_PATH` und `OLIVARES_LICENSE` **aus seiner eigenen
Prozessumgebung**. Er kann weder ein `--license`-Flag noch einen `LicenseFile`-Eintrag in der
Konfiguration einer bereits als separater Prozess laufenden Engine erkennen — `install` und
`uninstall` akzeptieren überhaupt kein `--license`-Flag. Daher können beide
Befehle auf einem Host, auf dem der Dienst mit einem expliziten Pfad gestartet wurde, erfolgreich
ausgeführt werden, ohne etwas an dem zu ändern, was die Engine liest.

Führen Sie `olivares license status` nach jedem der beiden Befehle aus. Der Befehl löst die
Lizenz mit derselben Rangfolge wie die Engine auf und zeigt, welche Quelle tatsächlich wirksam
ist — und genau das ist die entscheidende Frage.
:::

## 2 · Installierte Lizenz prüfen

```sh
sudo olivares license status --data-dir /var/lib/olivares
```

Auf dem Host der Engine und mit `--data-dir` arbeitet `status` offline und löst die Lizenz mit derselben Rangfolge wie die Engine auf. Der
Befehl beantwortet damit die entscheidende Frage — *welche Lizenz tatsächlich wirksam ist* —
statt nur „existiert eine Datei?“. Er meldet die aufgelöste Quelle, den Inhaber, den Plan und
das Ablaufdatum. Ist die CLI an einer Engine auf einem anderen Host angemeldet, fragt der Befehl stattdessen diese Engine.

Führen Sie ihn nach jeder Installation und nach dem Entfernen eines Overrides aus.

Eine auf einem Server aktivierte Lizenz für Olivares AI Business oder Olivares AI Engineer gibt ihm eine 72-Stunden-Lease. Die Lease ist an diesen Rechner und diese Bereitstellung gebunden. Solange der Server den Lizenzdienst erreicht, verlängert er sie alle 12 Stunden und behält seine Edition, bis die gehaltene Lease endet. Der Lizenzdienst kann die Lease sofort beenden: Lehnt er eine Verlängerung ab, weil dieser Server die Lease nicht mehr halten darf, endet die Edition bei dieser Verlängerung, und verbleibende Stunden zählen nicht.

Wenn etwas mit der Lease nicht stimmt, zeigen `status` und **Einstellungen › Edition** einen dieser Sätze an. `status` nennt den Zustand außerdem im Feld `renewal`.

- `license renewal failed: N hours left; connect this server to renew` (Zustand `failing`). Eine Verlängerung ist fehlgeschlagen. Die Lease läuft noch für die angezeigten Stunden weiter.
- `license renewal refused by the license service: <reason>; N hours left` (Zustand `refused`). Der Lizenzdienst hat geantwortet und die Verlängerung abgelehnt. Der Grund ist einer von `this server is no longer the one this license is activated on`, `the license no longer covers this server` oder `another server holds the lease of this license`. `; N hours left` steht nur solange am Satzende, wie noch eine Lease läuft. Eine Ablehnung, die die Lease beendet hat, zeigt keine Stunden an. Eine Ablehnung mit einem Grund außerhalb dieser Liste zeigt keinen Grund an: `license renewal refused by the license service`, ergänzt um `; N hours left`, solange noch eine Lease läuft. Die Ablehnung `another server holds the lease of this license` beendet eine laufende Lease nicht. Andere Ablehnungen können sie sofort beenden.
- `license not renewed: connect this server to renew` (Zustand `not_renewed`). Die Lease ist ohne Verlängerung abgelaufen.

Wenn keine Lease läuft, verweigern die kostenpflichtigen Seiten und Routen den Zugriff. Sie antworten mit `license_renewal_refused`, wenn der Lizenzdienst die Verlängerung abgelehnt hat, und andernfalls mit `license_not_renewed`. Sie bleiben gesperrt, bis eine Verlängerung gelingt.

`status` gibt im Feld `renewed_by` und im Satz unter `renewal_note` außerdem an, wie die nächste bezahlte Laufzeit diesen Server erreicht. **Einstellungen › Edition** zeigt dasselbe unter **Renewal**.

- `service`: Dieser Server verlängert die Lizenz selbst beim Lizenzdienst. Ein verlängertes Abonnement erreicht ihn ohne neue Datei, ohne Neuinstallation und ohne Neustart. Es ist nichts zu tun.
- `file`: Nichts auf diesem Server verlängert die Lizenz. Er verbindet sich nicht mit dem Lizenzdienst, oder die Lizenz stammt aus einem Override außerhalb des Datenverzeichnisses. Die installierte Datei endet an ihrem Datum **Expires**, und jede neue Laufzeit ist eine neue Lizenzdatei aus der Verlängerungs-E-Mail. Installieren Sie sie vor diesem Datum. Ab 30 Tagen vorher sehen alle Administratoren einen entsprechenden Hinweis.

## 3 · Community → Business, in-place

Wenn Sie eine gültige Olivares AI Engineer-, Olivares AI Business- oder Olivares AI Enterprise-Lizenz auf einem Olivares AI Community-Build installieren,
läuft dieser Build weiter. Das Session-Cockpit und die übrigen kommerziellen Seiten erscheinen
erst, nachdem Sie diese Installation auf den lizenzierten Build umgestellt haben: Das Cockpit braucht Olivares AI Engineer, die Olivares AI Business-Seiten brauchen Olivares AI Business. Die Ansicht
**Einstellungen › Edition** der Konsole nennt die installierte Lizenz getrennt vom Build. **Expires**
ist die bezahlte Laufzeit; **Lease until**, sofern angezeigt, ist die davon getrennte
vorläufige Instanz-Lease. Läuft die Installation in Docker? Gehen Sie unten zu
[Docker und Compose](#docker-und-compose).

:::note[Olivares AI Business und der kommerzielle Artefaktkanal]
Die Optionen `--edition engineer`, `--edition business` und `--enterprise` wählen den kommerziellen Artefaktkanal. Die installierte Lizenz bestimmt den Funktionsumfang des lizenzierten Builds.
Die drei Editionen heißen Olivares AI Community, Olivares AI Engineer und Olivares AI Business. Bei Olivares AI Enterprise vereinbart ein Unternehmen vertraglich, welche Funktionen und Leistungen es über Olivares AI Business hinaus erhält.
Olivares AI Business enthält Regulated Operations,
AI Runtime Security, Compliance Packs und Identity & Scale in einem Abonnement.
Jede Familie kann aktiviert oder deaktiviert werden; keine wird separat verkauft, und eine Olivares AI Engineer-Lizenz aktiviert sie nicht.
:::

Eine Lizenzdatei schaltet die kommerziellen Funktionen nur im lizenzierten Build frei und bringt die Installation nicht auf diesen Build. Eine Binary- oder Container-Installation erhält den Build mit dem Download-Token (unten). Eine Paketinstallation und das Image von Olivares AI Server erhalten ihn, indem der Server mit dem Kauf verbunden wird. Eine verbundene Installation braucht ebenfalls kein Token.

### Diesen Server mit dem Kauf verbinden

```sh
sudo olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
```

Die drei Kennungen zeigt das Kundenportal für den Kauf an. Der Befehl erzeugt den eigenen Schlüssel des Servers, bittet den Lizenzdienst, ihn zu binden, und gibt eine Freigabe-URL und den Fingerabdruck des Schlüssels aus. Der Inhaber des Kaufs öffnet die URL in einem beliebigen Browser, in dem er im Kundenportal angemeldet ist, prüft, dass derselbe Fingerabdruck angezeigt wird, und gibt frei. Führen Sie danach denselben Befehl noch einmal aus: Er schließt die Bindung ab. `olivares license connect status` zeigt die Bindung. Der Server braucht dafür eine Route zum Lizenzdienst (`https://licenses.olivares.ai`; `--endpoint` nennt beim ersten Lauf einen anderen Ursprung). Die Verbindung stellen nur diese Befehle her, nie der Start. Ein Editionswechsel ohne Verbindung oder in einem abgeschotteten Netz ist vertraglich eine Sache von Olivares AI Enterprise.

Mit installierter Lizenz ist das kommerzielle Binary nur noch einen Download entfernt. Nichts
wird neu installiert, und keine Daten werden verschoben:

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>   # not needed once this installation is connected
olivares upgrade --edition engineer   # mit Engineer-Lizenz; business für eine Business-Lizenz
```

`olivares license install` und `olivares license status` geben den genauen Befehl für die Art aus, wie diese Installation installiert wurde, und die Ansicht **Einstellungen › Edition** der Konsole zeigt denselben Schritt als einen Button, **Zu Olivares AI Business wechseln**, auch bei einer Olivares AI Engineer-Lizenz (Olivares AI Engineer und Olivares AI Business sind ein Build): Die Engine lädt den Build herunter, prüft ihn, tauscht ihn an Ort und Stelle aus und startet damit neu. Das Download-Token steht auf der Seite **Downloads** des lizenzierten Download-Portals ([https://licenses.olivares.ai/portal/downloads](https://licenses.olivares.ai/portal/downloads)), neben diesen Befehlen, und in Ihrer Lizenz-E-Mail; übergeben Sie es wie oben über den Namen, damit es nicht in der Prozessliste erscheint. Eine verbundene Installation (`olivares license connect start`) braucht kein Token. `--enterprise` ist die ältere Schreibweise derselben Route. Der Button der Konsole braucht eines von beiden, das Token in der Umgebung der Engine selbst oder diese Verbindung; ohne beides zeigt die Ansicht stattdessen den Befehl.

:::caution[Paketinstallationen]
Bei einer deb-, rpm-, apk- oder AUR-Installation gehört `/usr/bin/olivares` dem Paketmanager, daher wird dieser Befehl abgelehnt: Er endet mit Exit-Code 2, bevor etwas heruntergeladen wird. Eine deb- oder rpm-Installation bezieht das lizenzierte Paket aus dem berechtigten Paketkanal, sobald die Verbindung oben abgeschlossen ist:

1. Fragen Sie als root beim Lizenzdienst die Download-Berechtigung des Kanals ab und schreiben Sie das Repository: `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares` unter Debian und Ubuntu, `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares` unter Fedora, RHEL und AlmaLinux. Der öffentliche Schlüssel des Paket-Repositorys muss schon an seinem Platz liegen (`/etc/apt/keyrings/olivares-package-repository.asc` oder `/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository`). Die Berechtigung gilt 24 Stunden: Führen Sie den Befehl vor einem späteren Paket-Update erneut aus. Ohne Verbindung endet er mit `not_bound`.
2. Installieren Sie das lizenzierte Paket: `sudo apt-get install olivares-business` (es ersetzt `olivares`) oder `sudo dnf swap olivares olivares-business`. Ein Build bedient eine Engineer- und eine Business-Lizenz. Datenverzeichnis und Konfiguration bleiben erhalten.

Solange der Kanal Ihre Lizenz nicht bedient, ersetzen Sie die Datei selbst mit `--target /usr/bin/olivares --data-dir /var/lib/olivares` am Befehl oben; die Paketdatenbank passt dann nicht mehr zu ihr. `--check` zeigt weiterhin den Plan.

Auf dem Olivares AI Server-Image genügt die Verbindung: Die Edition-Unit aktualisiert den Kanal und tauscht das Paket selbst aus.
:::

Der Befehl lädt den signierten kommerziellen Build für Ihre Plattform herunter und **verifiziert
die Signatur offline** — ein manipuliertes Artefakt bricht das Upgrade ab, während das
laufende Binary unverändert bleibt. Anschließend tauscht er es atomar aus und behält ein
Backup des vorigen Binary. Der lizenzierte Build hat dieselbe Versionsnummer wie Olivares AI Community; der Befehl funktioniert
also auch, wenn Sie diese Version bereits ausführen. Verwenden Sie zuerst `--check`, wenn Sie den Plan
sehen möchten, ohne ihn auszuführen; er nennt den Wechsel `edition: community -> enterprise`:

```sh
olivares upgrade --edition business --check
```

Starten Sie den Dienst neu. Mit einer Olivares AI Business-Lizenz schalten Sie anschließend die Module ein:

```sh
olivares enterprise enable <preset>     # starter | regulated | full
```

Der Befehl und die Preset-Namen sind das, was das kommerzielle Binary akzeptiert. Die Presets sind keine Editionen und entsprechen nicht eins zu eins den vier Olivares AI Business-Funktionsfamilien.
Die Aktivierung wird gesteuert und auditiert: Sie sehen zuerst einen Diff, und jedes Modul,
das ein Secret oder eine Prüfung benötigt, wird bereitgestellt statt nur teilweise aktiviert.
`olivares enterprise status` meldet, was aktiv ist. Diese Befehle gibt es **nur im
kommerziellen Binary** — wenn `olivares enterprise` kein Befehl ist, führen Sie noch den
Olivares AI Community-Build aus, und der obige Austausch hat noch nicht stattgefunden.

Die Konsole tut dasselbe für jede Familie: Die Ansicht **Einstellungen › Edition** listet jede Familie
mit der Anzahl ihrer eingeschalteten Module. **Einschalten** zeigt vor dem Anwenden denselben Diff,
und **Ausschalten** nennt die Module, die anhalten. Bei einer Familie, die Ihre Lizenz nicht
umfasst, bleibt **Einschalten** deaktiviert, und die Zeile sagt es: *Diese Lizenz umfasst* die
Familie *nicht*. Die Engine prüft die Lizenz bei jedem Einschalten erneut, ob über die Konsole
oder die CLI; eine abgelaufene oder fehlende Lizenz kann also keine Familie einschalten.

:::caution[Vor dem Austausch sichern]
Der Austausch ersetzt ein Binary, nicht Ihre Daten — erstellen Sie trotzdem dasselbe Backup,
das [Upgrade und Rollback](/de/how-to/upgrade-and-rollback/) verlangt. Dort wird auch die
Rückkehr zum vorigen Binary beschrieben.
:::

### Docker und Compose

Das öffentliche Image `docker.io/olivaresai/olivares` ist Olivares AI Community. In einem Container
installiert `olivares upgrade` das Release in das Datenvolume statt in das Image, sodass das
Neuerstellen des Containers es erneut startet. Das wendet das lizenzierte Release an, wenn es
neuer ist als das Image oder dieselbe Version hat (`--check` nennt den Wechsel `edition: community -> enterprise`);
das Image selbst zu bauen, wie unten beschrieben, ist die Alternative. Ist die Lizenz installiert
(Abschnitt 2), führen Sie das Upgrade im laufenden Container aus und starten ihn neu. Das Token
steht in Ihrer Fulfilment-E-Mail; übergeben Sie es per Namen, damit es nicht in der
Prozessliste erscheint:

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
docker compose exec -e OLIVARES_UPGRADE_TOKEN olivares olivares upgrade --edition business --yes
docker compose restart olivares
```

Das Release liegt in `ota/` im Datenverzeichnis (`/var/lib/olivares/ota` im ausgelieferten
Image), zusammen mit dem signierten Manifest und dem Artefakt, aus dem es verifiziert wurde.
Das Image-Binary startet es, wenn es neuer ist als das Image oder dieselbe Version anders
gebaut wurde (ein Olivares AI Community-Image der Version, die Sie als lizenzierten Build angewendet haben). Dem
Volume wird nichts für sich allein vertraut: Jeder Start prüft die Signatur des Manifests
gegen den im Image eingebetteten OTA-Schlüssel und das Artefakt gegen den Digest, den das
Manifest signiert. Der Nachweis wird im temporären Verzeichnis des Containers gehalten (die
ausgelieferte Compose-Datei mountet dort ein `tmpfs`), nicht im Volume; ein Neuerstellen leert
ihn. Ist das Image neuer als das angewendete Release, läuft das Image und das Startlog sagt es;
führen Sie das Upgrade dann erneut aus. Evidenz, die sich nicht verifizieren lässt, wird mit
einer Meldung ignoriert, und das Image läuft. Das Volume hält keine Sicherung des vorigen
Binary: Um zum Binary des Images zurückzukehren, entfernen Sie `ota/`. Das erfordert ein Volume,
das Ausführen erlaubt (ein benanntes Volume tut das; bei einem `noexec`-Mount stoppt
`olivares serve` und nennt den Grund, statt stillschweigend das Binary des Images auszuführen).

Sie können das Image auch selbst bauen. Laden Sie das lizenzierte Binary **derselben Version und Linux-Architektur** über das
[Portal für lizenzierte Downloads](https://licenses.olivares.ai/portal) herunter und verifizieren
Sie Signatur und Prüfsumme anhand der Anleitung des Downloads. Anschließend können Sie dieses
verifizierte Binary auf Ihrem eigenen Host als zusätzliche Schicht auf das passende
Olivares AI Community-Runtime-Image legen. Verwenden Sie in einem Verzeichnis, das das verifizierte Binary
mit dem Namen `olivares` enthält, dieses `Dockerfile`:

```dockerfile
ARG COMMUNITY_IMAGE
FROM ${COMMUNITY_IMAGE}
COPY --chmod=0755 olivares /usr/local/bin/olivares
```

Bauen Sie mit dem Digest des Olivares AI Community-Images dieser Version, verifiziert wie in
[Ein Release verifizieren](/de/how-to/verify-a-release/). Das Ergebnis behält den Non-Root-Benutzer,
den Entrypoint und die Ports dieses Images, daher braucht das `Dockerfile` keine `USER`-Zeile:

```sh
docker build --build-arg COMMUNITY_IMAGE=docker.io/olivaresai/olivares@sha256:<digest> \
  --tag olivares-business-local:X.Y .
```

Halten Sie dieses Image privat und bewahren Sie die mit dem Download gelieferte kommerzielle
Lizenz und die Hinweise (notices) auf. Legen Sie weder Ihre Lizenzdatei noch Ihr Download-Token in den
Build-Kontext. Setzen Sie das `image` Ihres Compose-Dienstes auf `olivares-business-local:X.Y` und
erstellen Sie diesen Dienst dann mit `docker compose up -d --no-deps --force-recreate olivares`
neu. Erstellen Sie bei eigenständigem Docker den Container mit diesem Image und demselben Volume
und denselben Argumenten neu. Behalten Sie das Datenvolume: Verwenden Sie nicht `down --volumes`.

Prüfen Sie nach dem Neustart **Einstellungen › Edition**: Die Edition sollte auch bei einer Olivares AI Engineer-Lizenz **Olivares AI Business** anzeigen (ein Build; die separat angezeigte Lizenz nennt Ihren Plan), und
die installierte Lizenz bleibt im Datenvolume. Olivares AI Enterprise-Verträge verwenden ebenfalls diesen
kommerziellen Build; ein vertragsspezifisches Artefakt folgt den Anweisungen seines Downloads.

## Lizenz entfernen

```sh
sudo olivares license uninstall --data-dir /var/lib/olivares --yes
```

Der Befehl löscht `<data-dir>/license.key` und meldet, was entfernt wurde. Wie `install`
**verweigert** er den Vorgang, solange er einen `OLIVARES_LICENSE*`-Override erkennen kann — die
Datei ist nicht wirksam, daher würde ihre Entfernung nichts ändern — und hat dieselbe blinde
Stelle: Ein `--license`-Flag, das einer separat laufenden Engine übergeben wurde, ist für ihn
unsichtbar. Dies ist die Offline-Hälfte des konsoleneigenen `DELETE /v1/console/license`.

Das Entfernen der Lizenz deaktiviert **nichts**, was bereits ausgeführt wurde. Es zieht die
Attestierung zurück; das kommerzielle Binary verhält sich weiter wie das kommerzielle Binary,
bis Sie es zurücktauschen.

## Was auf dieser Seite *nicht* behandelt wird

- **Lizenzen ausstellen** (`license keygen` / `sign`) ist die Anbieterseite desselben Befehls.
  Als Kunde benötigen Sie sie nicht.
- **Was jeder Plan enthält**, steht auf den Preisseiten, nicht hier.
- **Wie das Modell funktioniert** — warum ein Abonnement Zugriff auf Artefakte und keinen
  Schalter darstellt — erklärt [Open Core & Lizenzierung](/de/explanation/open-core-and-licensing/).
- **Die Probe von Kauf → Erstattung** (Sandbox-Fixtures, keine echte Karte) ist
  [Den kommerziellen Zyklus proben](/how-to/rehearse-commercial-cycle/).
