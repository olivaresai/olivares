---
title: Eine Lizenz installieren und zu Olivares AI Engineer oder Olivares AI Business wechseln
description: >-
  Wie Sie eine gekaufte Lizenz für Olivares AI Engineer oder Olivares AI Business mit ihrem Aktivierungsschlüssel
  aktivieren, was sie verlängert, wie Sie aktualisieren, die Lizenz übertragen oder freigeben und zu Olivares AI Community
  zurückkehren, und der Weg mit der Lizenzdatei für Verträge über Olivares AI Enterprise und ältere Server ohne
  olivares activate. Signaturen werden lokal mit Ed25519 geprüft; Self-Serve-Lizenzen werden auf jeweils einem Server
  aktiviert und erneuern eine Online-Lease.
---

Sie haben einen Plan gekauft und einen Aktivierungsschlüssel erhalten. Diese Seite erklärt, was Sie damit tun: wie
Sie einen Server aktivieren, welchen Build er danach ausführt, was die Lizenz verlängert und was Sie dafür nie tun
müssen, wie Sie spätere Versionen übernehmen, die Lizenz auf einen anderen Server übertragen oder freigeben und wie Sie
zu Olivares AI Community zurückkehren. Danach folgt der Weg mit der Lizenzdatei für einen Vertrag über Olivares AI
Enterprise oder für einen Server, der vor 1.0.2<!-- release-fixed --> eingerichtet wurde.

:::note[Die Lizenz, nicht das Binary, schaltet die kommerziellen Funktionen ein]
**Das lizenzierte Build (Olivares AI Engineer und Olivares AI Business sind ein Build) führt eine kommerzielle Funktion nur aus, solange eine gültige Lizenz
installiert ist, deren Berechtigungen sie umfassen.** Es verifiziert die Lizenzsignatur lokal
auf dem Rechner; Self-Serve-Server mit Olivares AI Engineer und Olivares AI Business erneuern
zudem etwa alle 12 Stunden und beim Start der Engine eine 72-Stunden-Online-Aktivierung bei `licenses.olivares.ai` ([Was die Lizenz verlängert](#was-die-lizenz-verlängert)); auch `olivares activate`, `olivares deactivate`, `olivares upgrade`, `apt-refresh` und `dnf-refresh` kontaktieren den Dienst bei Ausführung. Um bezahlte Funktionen ohne ausgehende Aufrufe an Olivares AI auszuführen, nutzen Sie eine Offline-Vertragslizenz für Olivares AI Enterprise. Ohne Lizenz oder mit einer abgelaufenen oder widerrufenen Lizenz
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
| Olivares AI Engineer oder Olivares AI Business, selbst gehostet | einen **Aktivierungsschlüssel** (`OAI-…`) in einer eigenen E-Mail und eine zweite E-Mail mit der Lizenzdatei `olivares-license.key` und dem Link zu Ihrem Kundenportal | [mit Ihrem Schlüssel aktivieren](#mit-ihrem-schlüssel-aktivieren); die Lizenzdatei ist für den [Weg mit der Lizenzdatei](#der-weg-mit-der-lizenzdatei) |
| Olivares AI Business mit einem Vertrag über Olivares AI Enterprise | eine **Lizenzdatei** (`olivares-license.key`) nach den Bedingungen des Vertrags | der [Weg mit der Lizenzdatei](#der-weg-mit-der-lizenzdatei) |

Der Aktivierungsschlüssel wird nur einmal angezeigt. Haben Sie ihn verloren, öffnen Sie **Licenses** in Ihrem
Kundenportal und wählen **Rotate activation key**: Das Portal zeigt einmal einen neuen Schlüssel, und der alte
funktioniert nicht mehr. Der Server, auf dem die Lizenz aktiv ist, behält sie, außer Sie wählen zusätzlich **Also
release active server**. Geben Sie den Schlüssel nie in einer Befehlszeile an und bewahren Sie ihn nicht in einer Datei
auf, die Sie nicht brauchen: Die Befehle unten fragen ohne Echo danach.

## Mit Ihrem Schlüssel aktivieren

`olivares activate` kommt mit Olivares AI Community 1.0.2<!-- release-fixed -->. Aktualisieren Sie auf einem älteren Server zuerst Olivares AI
Community ([Aus einem Paket installieren](/de/how-to/install-from-packages/#6-aktualisieren)) oder nutzen Sie den
[Weg mit der Lizenzdatei](#der-weg-mit-der-lizenzdatei). Der Server braucht ausgehendes HTTPS zu `licenses.olivares.ai`, das auch den
lizenzierten Paketkanal bereitstellt.

Auf dem Server:

```sh
sudo olivares activate
```

Der Befehl fragt ohne Echo nach dem Aktivierungsschlüssel (`--key-file <path>` liest ihn aus einer Datei, `-` von der
Standardeingabe), sendet dem Lizenzdienst den Hostnamen, die Version und einen Fingerabdruck dieses Rechners, prüft die
signierte Lizenz und die Berechtigung für den Paketkanal, die er erhält, bevor er etwas schreibt, und stellt diese
Installation dann auf den lizenzierten Build um:

- **deb- und rpm-Pakete** (Debian, Ubuntu, AlmaLinux, Rocky Linux, RHEL, Fedora und openSUSE Leap mit `zypper`): Er
  schreibt den lizenzierten Paketkanal, installiert `olivares-business` in der Version der laufenden Engine oder neuer,
  nie in einer älteren, und startet den Dienst damit. Am Ende steht `Olivares AI Business is active on this server.`
  (oder Engineer). Der erste Start nach dem Wechsel kann mehrere Minuten dauern, während der Server seinen Speicher
  vorbereitet: Warten Sie darauf, statt den Dienst neu zu starten. Hält der Kanal `olivares-business` noch nicht in Ihrer
  Version, ändert sich nichts, und Olivares AI Community läuft weiter; sobald dieses Release veröffentlicht ist, führen
  Sie `sudo olivares edition-switch` aus (ohne Schlüssel) oder lassen den Server es bei der nächsten Verlängerung seiner
  Lizenz erneut versuchen.
- **Alpine- (apk) und Arch-Linux-Pakete**: Er installiert die Lizenz und hält mit
  `No supported package manager (apt, dnf, zypper) detected.` an; wechseln Sie das Binary mit dem Befehl mit `--target`
  unter [Paketinstallationen](#3--community--business-in-place).
- **Ein selbst installiertes Binary** (`install.sh`): Er lädt den lizenzierten Build herunter, prüft seine Signatur und
  tauscht ihn an Ort und Stelle aus; starten Sie danach den Dienst neu (`sudo systemctl restart olivares`).
- **Docker und Compose**: Führen Sie ihn im Container aus
  (`docker compose -f deploy/compose/docker-compose.yml exec olivares olivares activate` oder
  `docker exec -it olivares olivares activate`) und starten Sie den Container danach neu. Das Release bleibt im
  Datenvolume, wie [Docker und Compose](#docker-und-compose) beschreibt.

Oder in der Konsole: Melden Sie sich als Systemadministrator an, öffnen Sie **Einstellungen › Edition**, fügen Sie den
Schlüssel unter **Mit einem Lizenzschlüssel aktivieren** ein und wählen Sie **Aktivieren und wechseln** (mit einer
Step-up-Bestätigung, wenn Ihre Organisation eine verlangt). Bei einer deb- oder rpm-Installation wechselt der Dienst
`olivares-edition-switch` das Paket, und die Seite verfolgt den Wechsel, bis der Server wieder bereit ist; wo dieser
Dienst nicht aktiviert ist, zeigt die Seite den auszuführenden Befehl, `sudo olivares edition-switch`.

Prüfen Sie dann:

```sh
sudo olivares license status --data-dir /var/lib/olivares
```

Die Ausgabe nennt die Lizenz und ihre Edition, `renewed_by: service` und unter `key_activation` das Ende der laufenden
Lease und die nächste Verlängerung. **Einstellungen › Edition** zeigt dasselbe, mit **Auf diesem Server aktiv**. Mit
einer Lizenz für Olivares AI Business schalten Sie die Module ein (`starter`, `regulated` oder `full`; siehe
[Die Business-Module einschalten](#die-business-module-einschalten)).

Ist die Lizenz bereits auf einem anderen Server aktiv, ändert `activate` nichts und sagt das: Geben Sie sie dort frei
oder übertragen Sie sie mit `--transfer` hierher ([Die Lizenz auf einen anderen Server übertragen](#die-lizenz-auf-einen-anderen-server-übertragen)).

## Was die Lizenz verlängert

Ein mit seinem Schlüssel aktivierter Server hält eine 72-Stunden-Lease, gebunden an diesen Rechner und diese
Bereitstellung. Er verlängert die Lease selbst beim Lizenzdienst, etwa alle 12 Stunden und beim Start der Engine (ein
Start fragt den Lizenzdienst höchstens einmal in 15 Minuten). Jede Verlängerung erneuert auch die Berechtigung für den
Paketkanal und schreibt die Kanaldateien unter `/etc/apt`, `/etc/yum.repos.d` oder `/etc/zypp` neu. So erreicht ein
verlängertes Abonnement den Server.

Es ist nichts zu tun. Sie installieren nie eine neue Lizenzdatei, installieren nichts neu, starten die Engine nicht
wegen der Lizenz neu, führen weder `license connect apt-refresh` noch `dnf-refresh` aus und entfernen nicht die
Kanaldateien, die `olivares activate` geschrieben hat: Diese Dateien sagen selbst, dass `olivares deactivate` sie
entfernt, und der Paketmanager braucht sie für bezahlte Updates.

Solange der Lizenzdienst nicht erreichbar ist, behält der Server seine Edition, bis die gehaltene Lease endet, und
versucht es weiter. Lehnt der Dienst eine Verlängerung ab, weil dieser Server die Lizenz nicht mehr halten darf, endet
die Edition bei dieser Verlängerung, und verbleibende Stunden zählen nicht; gespeicherte Daten bleiben lesbar.
[Installierte Lizenz prüfen](#2--installierte-lizenz-prüfen) zeigt, was `status` und **Einstellungen › Edition** dann melden.

## Auf eine spätere Version aktualisieren

Eine deb- oder rpm-Installation bezieht bezahlte Updates mit ihrem Paketmanager aus dem lizenzierten Kanal, den
`olivares activate` eingerichtet hat und den der Server verlängert hält, so wie sie die Updates des Betriebssystems
bezieht:

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares-business
```

```sh
sudo dnf upgrade 'olivares*'
```

```sh
sudo zypper --non-interactive update olivares-business
```

Die erste Zeile gilt für Debian und Ubuntu, die zweite für AlmaLinux, Rocky Linux, RHEL und Fedora, die dritte für
openSUSE Leap. Das Muster der zweiten Zeile erfasst `olivares-business` und, auf einem Server mit der
SELinux-Richtlinie targeted, `olivares-selinux`. Das Upgrade startet einen laufenden Dienst nach einem Snapshot vor
der Migration mit der neuen Version neu und lässt einen gestoppten Dienst gestoppt; `systemctl status olivares` zeigt
den Neustart. `olivares upgrade` lehnt bei einer Paketinstallation ab (Exit-Code 2): `/usr/bin/olivares` gehört dem
Paketmanager. Bei einer Binary- oder Container-Installation übernimmt `olivares upgrade --edition business` das
Update, mit der eigenen Berechtigung der Aktivierung und ohne Download-Token.

## Die Lizenz auf einen anderen Server übertragen

Eine Lizenz ist jeweils auf einem Server aktiv.

1. Geben Sie sie auf dem Server frei, der sie hält. Der Befehl fragt nach dem Aktivierungsschlüssel:

   ```sh
   sudo olivares deactivate
   ```

   Er gibt die Lizenz beim Lizenzdienst frei, ohne dass das als Übertragung zählt, und erst wenn der Dienst die Freigabe
   bestätigt, entfernt er Lizenz, Berechtigung für den Paketkanal, Aktivierungszustand und Kanaldateien dieses Servers.
   Das Paket `olivares-business` bleibt installiert, und der Server läuft mit den Funktionen von Olivares AI Community
   weiter; jeder gespeicherte Datensatz bleibt lesbar, exportierbar und löschbar.
2. Auf dem neuen Server: [mit Ihrem Schlüssel aktivieren](#mit-ihrem-schlüssel-aktivieren).

Ist der alte Server nicht mehr vorhanden oder erreicht er den Lizenzdienst nicht, übertragen Sie die Lizenz vom neuen
Server aus:

```sh
sudo olivares activate --transfer
```

Eine Lizenz lässt sich so höchstens dreimal in 30 Tagen übertragen. Der alte Server nutzt die bezahlte Edition nicht mehr
ab seinem nächsten Start oder seiner nächsten Verlängerung, die den Lizenzdienst erreicht, spätestens wenn seine Lease
endet, 72 Stunden nach seiner letzten Verlängerung. In der Konsole bietet dieselbe Ablehnung **Auf diesen Server
übertragen** an. Ist die Grenze erreicht, geben Sie die Lizenz auf dem Server, der sie hält, mit
`sudo olivares deactivate` frei oder schreiben Sie an den Support.

Ein nicht mehr vorhandener Server, der über den Weg mit der Lizenzdatei verbunden wurde (`license connect start`), wird
in Ihrem Kundenportal freigegeben: **Licenses** nennt jeden Server, an den die Lizenz gebunden ist, und bietet die
Freigabe an.

## Zurück zu Olivares AI Community

`sudo olivares deactivate` (oben) — oder `sudo olivares license uninstall --data-dir /var/lib/olivares --yes` auf dem
Weg mit der Lizenzdatei — ist der Weg zurück: Der Server läuft weiter, mit den Funktionen von Olivares AI Community, und
die kostenpflichtigen Seiten und Routen antworten mit `403 edition_required`, während Ihre Daten bleiben, wo sie sind.
Beide Befehle schalten die von der Lizenz eingeschalteten Add-ons (`licensed-defaults`) automatisch aus und
protokollieren die Freigabe beim nächsten Start im Audit-Ledger. Wenn `/etc/olivares/olivares.env` `OLIVARES_LICENSE`
oder `OLIVARES_LICENSE_PATH` setzt, verweigert `olivares license uninstall`, bis Sie diese Zeile entfernen.

Jedes Add-on, das Sie von Hand eingeschaltet, hochgestuft oder konfiguriert haben, bleibt eingeschaltet, und das Paket
von Olivares AI Community verweigert den Start, solange eines davon konfiguriert ist, damit niemand einen Schutz für
wirksam hält, der es nicht ist. Die Ablehnung nennt jedes Add-on, wo es gesetzt ist (in der Umgebung, in
`/etc/olivares/olivares.env` oder im Aktivierungsmanifest) und den genauen Befehl
`sudo olivares enterprise disable <add-on> --data-dir /var/lib/olivares --yes` zum Ausschalten (oder
`sudo olivares enterprise disable full --data-dir /var/lib/olivares --yes`, um alle fünf Self-Service-Pakete
auszuschalten, einschließlich von Hand eingeschalteter Self-Service-Add-ons, jedoch ohne Add-ons des Enterprise-Pakets).
Dieser Befehl braucht keine Lizenz, behält vorbereitete Konfigurationen und ist in Sekunden fertig, ohne den Dienst zu
stoppen oder eine Engine zu starten; wird er mitten im Schreibvorgang unterbrochen, bleibt das Manifest für den Dienst
lesbar.

Auf Olivares AI Server übernimmt `sudo systemctl start olivares-edition.service` den Rückwechsel, nachdem die Lizenz
entfernt wurde; der Dienst bricht ab, bevor er `olivares-business` ersetzt, wenn `/etc/olivares/olivares.env` noch eine
Lizenzvariable setzt, wenn noch ein von Hand eingeschaltetes Add-on aktiv ist oder wenn das öffentliche Repository nur
eine ältere Community-Version anbietet.

Bei einer Paketinstallation wechseln Sie in derselben Version aus dem öffentlichen Paket-Repository, aus dem der Server
installiert wurde, zurück zum Paket von Olivares AI Community:

```sh
sudo apt-get install olivares="$(dpkg-query -W -f='${Version}' olivares-business)" && sudo systemctl enable --now olivares
sudo dnf swap olivares-business "olivares = $(rpm -q --qf '%{VERSION}' olivares-business)" && sudo systemctl enable --now olivares
```

Die erste Zeile gilt für Debian und Ubuntu, die zweite für AlmaLinux, Rocky Linux, RHEL und Fedora. Unter openSUSE Leap,
wo Olivares AI Community aus den geprüften Release-`.rpm`-Dateien statt aus einem öffentlichen `zypper`-Repository
installiert wird, entfernen Sie das bezahlte Paket mit `sudo zypper remove olivares-business` und installieren das
geprüfte Release-`.rpm` von `olivares` in derselben Version ([Aus Paketen installieren](/de/how-to/install-from-packages/)).
Datenverzeichnis und Konfiguration bleiben erhalten (unter openSUSE Leap wird eine geänderte
`/etc/olivares/olivares.env` als `/etc/olivares/olivares.env.rpmsave` gesichert); um später wieder zu aktivieren, führen
Sie `sudo olivares activate` aus, wodurch die Standard-Add-ons der Lizenz wieder eingeschaltet werden.

## Deinstallieren

Geben Sie zuerst die Lizenz frei (`sudo olivares deactivate`, oder
`sudo olivares license uninstall --data-dir /var/lib/olivares --yes` auf dem Weg mit der Lizenzdatei — entfernen Sie
zuvor `OLIVARES_LICENSE` oder `OLIVARES_LICENSE_PATH` aus `/etc/olivares/olivares.env`, falls gesetzt), damit ein
anderer Server sie ohne Übertragung übernehmen kann und die von der Lizenz eingeschalteten Add-ons automatisch
ausgeschaltet werden. Wenn Sie Add-ons von Hand eingeschaltet haben, schalten Sie sie mit
`sudo olivares enterprise disable <add-on> --data-dir /var/lib/olivares --yes` aus (in Sekunden erledigt), damit das
Paket von Olivares AI Community mit den erhaltenen Daten startet, falls Sie es später installieren. Entfernen Sie dann
das Paket: `sudo apt-get remove olivares-business` unter Debian und Ubuntu, `sudo dnf remove olivares-business` unter
AlmaLinux, Rocky Linux, RHEL und Fedora, `sudo zypper remove olivares-business` unter openSUSE Leap. Wie bei Olivares AI
Community behält das Entfernen des Pakets `/var/lib/olivares`, seine Konfiguration, das Audit-Ledger und die Schlüssel
und stoppt und deaktiviert den Dienst; [Deinstallieren oder migrieren, ohne Pfade zu
raten](/de/how-to/install-from-packages/#7-deinstallieren-oder-migrieren-ohne-pfade-zu-raten) löscht sie, wenn das die
Absicht ist; auf den rpm-Systemen (einschließlich openSUSE Leap) bleibt eine Konfigurationsdatei, die Sie geändert
haben, als `/etc/olivares/olivares.env.rpmsave` erhalten, aus der Sie Ihre Einstellungen zurückkopieren. Wird das Paket
später unter Debian und Ubuntu erneut installiert, bleibt der Dienst gestoppt, und `sudo systemctl enable --now olivares`
startet ihn mit den erhaltenen Daten; auf den rpm-Systemen (einschließlich openSUSE Leap) aktiviert und startet das
Paket ihn mit diesen Daten, wie bei einer Erstinstallation.

## Der Weg mit der Lizenzdatei

Nutzen Sie diesen Weg für eine Vertragslizenz über Olivares AI Enterprise und für einen Server, der vor 1.0.2<!-- release-fixed -->
eingerichtet wurde und kein `olivares activate` hat. Er installiert die Lizenzdatei, verbindet den Server mit drei
Kennungen aus dem Kundenportal und der Freigabe durch den Inhaber des Kaufs mit dem Kauf und wechselt dann den Build. Die
Lizenz ist ein einzelner signierter Blob im Anhang Ihrer Lizenz-E-Mail als `olivares-license.key`. Speichern Sie sie auf
Ihrem Server in dem Verzeichnis, in dem Sie die folgenden Befehle ausführen, als `olivares-license.key`; das
Download-Token für Binary- oder Docker-Wechsel steht auf der Seite **Downloads** in Ihrem Kundenportal (nicht in der
E-Mail), und nur die Lizenzdatei wird installiert.

## Ohne Installation prüfen

Lesen Sie den Berechtigungsnachweis aus der Datei, damit er weder in den Prozessargumenten noch
in der Shell-Historie landet:

```sh
olivares license verify --file ./olivares-license.key
```

Die Prüfung gibt die signierten Angaben und den aktuellen Status aus, ohne die Lizenz zu
installieren oder zu ändern. Um sie stattdessen von der Standardeingabe zu lesen:

```sh
olivares license verify - < ./olivares-license.key
```

## 1 · Lizenz installieren

```sh
sudo olivares license install ./olivares-license.key --data-dir /var/lib/olivares
```

Bei einer deb- oder rpm-Installation gehört das Datenverzeichnis `/var/lib/olivares` dem Dienstkonto `olivares`, und kein anderes Konto kann es lesen: Führen Sie die Befehle dieser Seite mit `sudo` aus. Was sie dort schreiben, geht an dieses Konto über, wie die eigenen Dateien der Engine. Unter einem anderen Konto lehnen sie ab, bevor sie etwas lesen, und nennen die beiden Befehle, die funktionieren.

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

Eine laufende Engine übernimmt die neue Lizenz in-place. Verwenden Sie den Befehl für Ihre Installationsart (systemd-Paket, Alpine-OpenRC-Paket, selbst gestartete Binärdatei oder API):

```sh
sudo systemctl kill --signal=HUP olivares
sudo rc-service olivares restart
kill -HUP "$(pidof olivares)"
curl -X POST .../v1/console/runtime/reload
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

Eine auf einem Server aktivierte Lizenz für Olivares AI Business oder Olivares AI Engineer gibt ihm eine 72-Stunden-Lease. Die Lease ist an diesen Rechner und diese Bereitstellung gebunden. Solange der Server den Lizenzdienst erreicht, verlängert er sie etwa alle 12 Stunden und beim Start der Engine ([Was die Lizenz verlängert](#was-die-lizenz-verlängert)) und behält seine Edition, bis die gehaltene Lease endet. Der Lizenzdienst kann die Lease sofort beenden: Lehnt er eine Verlängerung ab, weil dieser Server die Lease nicht mehr halten darf, endet die Edition bei dieser Verlängerung, und verbleibende Stunden zählen nicht. Eine Lizenz darf immer nur auf einem Server aktiv sein: Eine Freigabe direkt vom erreichbaren alten Server gibt die Lease sofort frei, während eine Wiederherstellung nach Schlüsselverlust (`connect recover`) oder eine Freigabe im Portal die verbleibende 72-Stunden-Lease des vorherigen Servers abwartet, bevor der neue Server seine Lease automatisch verlängert.

Wenn etwas mit der Lease nicht stimmt, zeigen `status` und **Einstellungen › Edition** einen dieser Sätze an. `status` nennt den Zustand außerdem im Feld `renewal`.

- `license renewal failed: N hours left; connect this server to renew` (Zustand `failing`). Eine Verlängerung ist fehlgeschlagen. Die Lease läuft noch für die angezeigten Stunden weiter.
- `license renewal refused by the license service: <reason>; N hours left` (Zustand `refused`). Der Lizenzdienst hat geantwortet und die Verlängerung abgelehnt. Der Grund ist einer von `this server is no longer the one this license is activated on`, `the license no longer covers this server` oder `another server holds the lease of this license`. `; N hours left` steht nur solange am Satzende, wie noch eine Lease läuft. Eine Ablehnung, die die Lease beendet hat, zeigt keine Stunden an. Eine Ablehnung mit einem Grund außerhalb dieser Liste zeigt keinen Grund an: `license renewal refused by the license service`, ergänzt um `; N hours left`, solange noch eine Lease läuft. Die Ablehnung `another server holds the lease of this license` beendet eine laufende Lease nicht. Andere Ablehnungen können sie sofort beenden.
- `license not renewed: connect this server to renew` (Zustand `not_renewed`). Die Lease ist ohne Verlängerung abgelaufen.

Wenn keine Lease läuft, verweigern die kostenpflichtigen Seiten und Routen den Zugriff. Sie antworten mit `license_renewal_refused`, wenn der Lizenzdienst die Verlängerung abgelehnt hat, und andernfalls mit `license_not_renewed`. Sie bleiben gesperrt, bis eine Verlängerung gelingt.

`status` gibt im Feld `renewed_by` und im Satz unter `renewal_note` außerdem an, wie die nächste bezahlte Laufzeit diesen Server erreicht. **Einstellungen › Edition** zeigt dasselbe unter **Renewal**.

- `service`: Dieser Server verlängert die Lizenz selbst beim Lizenzdienst. Ein verlängertes Abonnement erreicht ihn ohne neue Datei, ohne Neuinstallation und ohne Neustart. Es ist nichts zu tun.
- `file`: Nichts auf diesem Server verlängert die Lizenz. Er verbindet sich nicht mit dem Lizenzdienst, oder die Lizenz stammt aus einem Override außerhalb des Datenverzeichnisses. Die installierte Datei endet an ihrem Datum **Expires**, und jede neue Laufzeit ist eine neue Lizenzdatei aus der Verlängerungs-E-Mail. Installieren Sie sie vor diesem Datum. Ab 30 Tagen vorher sehen alle Administratoren einen entsprechenden Hinweis.

## 3 · Community → Business, in-place

Mit einem Aktivierungsschlüssel: [mit Ihrem Schlüssel aktivieren](#mit-ihrem-schlüssel-aktivieren). `olivares activate` und
**Einstellungen › Edition** erledigen jeden Schritt dieses Abschnitts für Sie. Was folgt, ist der Weg mit der
Lizenzdatei.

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

Eine Lizenzdatei schaltet die kommerziellen Funktionen nur im lizenzierten Build frei und bringt die Installation nicht auf diesen Build. Jeder Engineer- oder Business-Server wird mit dem Kauf verbunden (unten). In einem Container erledigt `olivares activate` beides: siehe [Docker und Compose](#docker-und-compose). Eine Binary-Installation wechselt anschließend mit dem Download-Token aus dem Kundenportal (oder ohne Token über diese Verbindung). Eine deb- oder rpm-Paketinstallation nutzt diese Verbindung, um das lizenzierte Paket aus dem Paketkanal zu beziehen.

### Diesen Server mit dem Kauf verbinden

```sh
sudo olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
```

Die drei Kennungen zeigt das Kundenportal für den Kauf an. Der Befehl erzeugt den eigenen Schlüssel des Servers, bittet den Lizenzdienst, ihn zu binden, und gibt eine Freigabe-URL und den Fingerabdruck des Schlüssels aus. Der Inhaber des Kaufs öffnet die URL in einem beliebigen Browser, in dem er im Kundenportal angemeldet ist, prüft, dass derselbe Fingerabdruck angezeigt wird, und gibt frei. Führen Sie danach denselben Befehl noch einmal aus: Er schließt die Bindung ab. `olivares license connect status` zeigt die Bindung. Der Server braucht für die Aktivierung eine Route zum Lizenzdienst (`https://licenses.olivares.ai`; `--endpoint` nennt beim ersten Lauf einen anderen Ursprung, den das Datenverzeichnis speichert). Nach der Aktivierung erneuert ein Self-Serve-Server mit Engineer oder Business bei Erreichbarkeit etwa alle 12 Stunden sowie beim Start der Engine seine 72-Stunden-Lease, und `olivares upgrade`, `apt-refresh` sowie `dnf-refresh` rufen den Dienst bei Ausführung auf. Der Betrieb ohne ausgehende Aufrufe an Olivares AI ist mit Olivares AI Community oder einer Offline-Vertragslizenz für Olivares AI Enterprise möglich.

Mit installierter Lizenz ist das kommerzielle Binary nur noch einen Download entfernt. Nichts
wird neu installiert, und keine Daten werden verschoben:

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
olivares upgrade --edition engineer
```

Wenn die Engine aus dem Archiv unter `/usr/bin/olivares` installiert ist (so richtet die Single-Node-Anleitung sie ein) und kein Paket diese Datei besitzt, geben Sie die Datei an, behalten das Token bei und starten den Dienst neu:

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition engineer --target /usr/bin/olivares --data-dir /var/lib/olivares
sudo systemctl restart olivares
```

Verwenden Sie `--edition business` für eine Olivares AI Business-Lizenz.

`olivares license install` und `olivares license status` geben den genauen Befehl für die Art aus, wie diese Installation installiert wurde. Bei einer Binary- oder Docker-Installation zeigt die Ansicht **Einstellungen › Edition** der Konsole denselben Schritt als einen Button, benannt nach Ihrer Lizenz (**Zu Olivares AI Engineer wechseln** oder **Zu Olivares AI Business wechseln**; beide Editionen nutzen denselben lizenzierten Build): Die Engine lädt den Build herunter, prüft ihn, tauscht ihn an Ort und Stelle aus und startet damit neu. Bei einer deb- oder rpm-Paketinstallation wechseln Sie über den Paketkanal mit den Befehlen unten. Das Download-Token steht auf der Seite **Downloads** Ihres Kundenportals ([https://licenses.olivares.ai/portal/downloads](https://licenses.olivares.ai/portal/downloads)), nicht in Ihrer Lizenz-E-Mail; übergeben Sie es wie oben über den Namen, damit es nicht in der Prozessliste erscheint. Eine verbundene Installation (`olivares license connect start`) braucht kein Token. `--enterprise` ist die ältere Schreibweise derselben Route. Der Button der Konsole braucht eines von beiden, das Token in der Umgebung der Engine selbst oder diese Verbindung; ohne beides zeigt die Ansicht stattdessen den Befehl. Spätere Releases kommen auf demselben Weg über `olivares upgrade` oder **Betrieb → Updates** (`/updates`) in der Konsole.

:::caution[Paketinstallationen]
Bei einer deb-, rpm-, openSUSE-, Alpine- (apk) oder Arch-Linux-Paketinstallation wird dieser Befehl abgelehnt, mit oder ohne `--target`: Er endet mit Exit-Code 2, bevor etwas heruntergeladen wird, denn das nächste Paket-Update würde das Community-Build wieder über eine ausgetauschte Datei legen. Bei einer Paketinstallation ist der Editionswechsel ein Paketwechsel. Unter Debian, Ubuntu, AlmaLinux 10 und openSUSE Leap 16 ist der empfohlene Weg ein einziger Befehl, `sudo olivares activate`: Er fragt nach Ihrem Aktivierungsschlüssel, bindet diesen Server und installiert `olivares-business` in der Version der laufenden Engine oder neuer, nie in einer älteren. Hält der Kanal diese Version noch nicht, ändert er nichts und sagt das; sobald das Release veröffentlicht ist, führen Sie `sudo olivares activate` erneut aus (er schließt den Wechsel mit der gespeicherten Aktivierung ab und braucht keinen Schlüssel) oder lassen den Server es bei der nächsten Lizenzerneuerung erneut versuchen. Derselbe Befehl schließt einen Wechsel ab, der aus einem anderen Grund angehalten hat, etwa wegen eines nicht erreichbaren Repositorys oder einer beschäftigten Paketverwaltung.

Um von Hand mit einer Lizenzdatei zu wechseln, bezieht eine deb- oder rpm-Installation das lizenzierte Paket aus dem berechtigten Paketkanal, sobald die Verbindung oben abgeschlossen ist:

1. Legen Sie den öffentlichen Schlüssel des Paket-Repositorys dort ab, wo die Repository-Datei des Kanals ihn erwartet. Es ist der Schlüssel von packages.olivares.ai, Fingerabdruck `AE27 B5B8 18C9 BCFE 485B 4D8B 155E 5EC6 550A 6EF8` (`gpg --show-keys` auf die Datei zeigt ihn). Unter Debian und Ubuntu:

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/apt/keyrings/olivares-package-repository.asc)
   ```

   Unter AlmaLinux, Rocky Linux, RHEL und Fedora hat ein Host, der aus dem Repository von packages.olivares.ai eingerichtet wurde, die Datei bereits; sonst:

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository)
   ```

2. Fragen Sie als root beim Lizenzdienst die Download-Berechtigung des Kanals ab und schreiben Sie das Repository: `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares` unter Debian und Ubuntu, `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares` unter AlmaLinux, Rocky Linux, RHEL und Fedora. Die Berechtigung gilt 24 Stunden: Führen Sie den Befehl vor einem späteren Paket-Update erneut aus. Ohne Verbindung endet er mit `not_bound`.
3. **Wenn dieser Host seine Daten in PostgreSQL speichert**, stellen Sie vor dem Wechsel sicher, dass `pg_dump` installiert ist und `--admin-dsn=file:<path>` in `OLIVARES_EXTRA_ARGS` in `/etc/olivares/olivares.env` steht, damit der erste Start von `olivares-business` einen Snapshot vor der Migration erstellen kann (siehe [Aktualisieren und zurückrollen](/de/how-to/upgrade-and-rollback/)). Der Wechsel über die Konsole oder `sudo olivares edition-switch` prüft das, bevor er den Paketmanager aufruft, und lehnt sauber ab, wenn eines fehlt: `olivares` (Community) bleibt installiert, konfiguriert und in Betrieb. Wenn Sie den Paketmanager ohne beides von Hand ausführen, wird `olivares-business` installiert, PostgreSQL bleibt unberührt und unmigriert, und `olivares` bleibt gestoppt, mit einer Meldung, die nennt, was vor `sudo systemctl start olivares` hinzuzufügen ist.
4. Installieren Sie das lizenzierte Paket in der Version der laufenden Engine oder neuer, nie in einer älteren; es ersetzt `olivares`. Unter Debian und Ubuntu:

   ```sh
   sudo apt-get update &&
   v=$(dpkg-query -W -f='${Version}' olivares) &&
   c=$(LC_ALL=C apt-cache policy olivares-business | sed -n '/Candidate: [0-9]/s/^ *Candidate: //p') &&
   if dpkg --compare-versions "$c" ge "$v"; then sudo apt-get install olivares-business="$c"; else echo "No olivares-business at version $v or newer in the channel, candidate ${c:-none}: nothing was changed." >&2; fi
   ```

   Unter AlmaLinux, Rocky Linux, RHEL und Fedora (der zweite Befehl startet den Dienst nach dem Wechsel und hält ihn über Neustarts hinweg aktiviert):

   ```sh
   sudo dnf swap olivares "olivares-business >= $(rpm -q --qf '%{VERSION}' olivares)" && sudo systemctl enable --now olivares
   ```

   Hält der Kanal `olivares-business` noch nicht in der Version des laufenden `olivares`, ändert sich nichts: apt gibt die Zeile oben aus, und dnf bricht mit `No match for argument: olivares-business >=` und dieser Version ab. Wiederholen Sie den Schritt, sobald das Release veröffentlicht ist. Ein Build bedient eine Engineer- und eine Business-Lizenz. Datenverzeichnis und Konfiguration bleiben erhalten. Der erste Start nach dem Paketwechsel kann mehrere Minuten dauern, während der Server seinen Speicher migriert; warten Sie, bis er bereit ist, statt den Dienst neu zu starten.
5. Halten Sie System-Updates nach dem Wechsel sauber: Die Zugangsdaten von `apt-refresh` oder `dnf-refresh` laufen nach 24 Stunden ab; bleibt die Kanaldatei liegen, erhalten `apt-get update`, `unattended-upgrades` oder `dnf upgrade` am nächsten Tag HTTP `401`. Entfernen Sie die Kanaldatei nach der Installation von `olivares-business`. Dieser Schritt gilt nur für diesen Weg: Nach `olivares activate` oder **Einstellungen › Edition** behalten Sie die Kanaldateien, die der Server mit seiner Lizenz erneuert.

   ```sh
   sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   Unter AlmaLinux, Rocky Linux, RHEL und Fedora:

   ```sh
   sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   Für ein späteres bezahltes Paket-Update auf diesem Weg schreiben Sie den Kanal erneut, installieren das Update und
   entfernen die Kanaldateien danach wieder. Unter Debian und Ubuntu:

   ```sh
   sudo olivares license connect apt-refresh --data-dir /var/lib/olivares && sudo apt-get update && sudo apt-get install --only-upgrade olivares-business; sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   Unter AlmaLinux, Rocky Linux, RHEL und Fedora:

   ```sh
   sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares && sudo dnf upgrade --refresh olivares-business olivares-selinux; sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   Das Upgrade startet einen laufenden Dienst nach einem Snapshot vor der Migration mit der neuen Version neu.

Unter Windows WSL 2 aktivieren Sie zuerst in Windows PowerShell (`Get-Content -Raw olivares-license.key | wsl.exe -d Olivares -u root -- olivares license install --data-dir /var/lib/olivares -`, `wsl.exe -d Olivares -u root -- olivares license connect start --data-dir /var/lib/olivares --business-id <id> --holder-id <id> --license-id <id>`, danach `wsl.exe -d Olivares -u root -- systemctl kill --signal=HUP olivares`) und wechseln anschließend in derselben PowerShell das Paket. Der erste Befehl lädt den Schlüssel mit dem `curl.exe` von Windows, braucht also nichts aus der Linux-Umgebung, prüft dort seine SHA-256-Summe und legt ihn ab; der zweite führt `apt-refresh` aus und installiert `olivares-business` in der Version der Engine oder neuer, oder ändert nichts und sagt das, wenn der Kanal nur ältere hält; der dritte entfernt die 24-Stunden-Kanaldateien. `--exec` übergibt jeden Befehl unverändert an die Linux-Umgebung, sodass ein fehlgeschlagener Schritt einen von null verschiedenen `$LASTEXITCODE` hinterlässt:

```powershell
curl.exe --proto =https --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | wsl.exe -d Olivares -u root --exec sh -c 'set -f; t=$(mktemp) || exit 1; tr -d \\r >$t && printf %s\\040\\040%s\\n d78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3 $t | sha256sum -c - && install -D -m 0644 $t /etc/apt/keyrings/olivares-package-repository.asc.new && mv -f /etc/apt/keyrings/olivares-package-repository.asc.new /etc/apt/keyrings/olivares-package-repository.asc; rc=$?; rm -f $t /etc/apt/keyrings/olivares-package-repository.asc.new; exit $rc'
wsl.exe -d Olivares -u root --exec sh -c 'set -f; olivares license connect apt-refresh --data-dir /var/lib/olivares && apt-get update && v=$(dpkg-query -W -f=\${Version} olivares) && c=$(LC_ALL=C apt-cache policy olivares-business | sed -n /Candidate:.[0-9]/s/.*Candidate:.//p) && if dpkg --compare-versions ${c:-0} ge $v; then apt-get install -y olivares-business=$c; else echo No olivares-business at version $v or newer in the channel, candidate ${c:-none}: nothing was changed. >&2; exit 1; fi'
wsl.exe -d Olivares -u root --exec rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
```

Unter openSUSE Leap 16 ist `sudo olivares activate` der Wechsel: Er installiert `olivares-business` über zypper.

Alpine (apk) und Arch Linux haben kein lizenziertes Paket. Dort läuft der lizenzierte Build aus dem Binärarchiv unter einem Pfad, den kein Paket besitzt: Entfernen Sie das Paket `olivares` und installieren Sie das Archiv, wie es die Binärinstallation oben beschreibt.

Auf Olivares AI Server 1.0.0<!-- release-fixed --> führen wir den Editionswechsel gemeinsam mit Ihnen durch: Schreiben Sie nach der obigen Serververbindung mit Ihrer Bestellnummer an `enterprise@olivares.ai`.
:::

:::caution[Eine vor 1.0.2<!-- release-fixed --> mit `--target` gewechselte Paketinstallation]
Vor 1.0.2<!-- release-fixed --> hat diese Anleitung eine Paketinstallation mit `olivares upgrade --edition … --target /usr/bin/olivares` gewechselt. Damit liegt der lizenzierte Build auf der Datei des Community-Pakets `olivares`, und das nächste Paket-Update (`unattended-upgrades`, `apt-get upgrade`, `dnf upgrade`, `zypper update`) spielt wieder das Community-Build ein. Ein Befehl als root holt einen solchen Server aus diesem Zustand:

```sh
sudo olivares activate
```

Er installiert `olivares-business` über die Paketverwaltung, das `olivares` ersetzt; danach behalten Paket-Updates den lizenzierten Build bei. Er fragt nach Ihrem Aktivierungsschlüssel, sofern dieser Server nicht schon mit einem aktiviert ist. Haben Sie das Paket `olivares` gesperrt, wie es eine frühere Fassung dieser Seite empfahl, geben Sie es zuerst frei: `sudo apt-mark unhold olivares` unter Debian und Ubuntu, `sudo dnf versionlock delete olivares` unter AlmaLinux 10.

`olivares activate` gibt es ab 1.0.2<!-- release-fixed -->. Antwortet dieser Server mit `unknown command "activate"`, läuft noch der ältere lizenzierte Build: Aktualisieren Sie zuerst das Paket `olivares` mit dem üblichen Update des Systems (`sudo apt-get update && sudo apt-get install olivares` unter Debian und Ubuntu, `sudo dnf upgrade olivares` unter AlmaLinux 10 und Fedora, `sudo zypper update olivares` unter openSUSE) und führen Sie dann `sudo olivares activate` aus.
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

Starten Sie den Dienst neu.

### Die Business-Module einschalten

Beim ersten Start mit einer Lizenz für Olivares AI Business schaltet die Engine jedes Modul Ihrer Lizenz ein, das
ohne Ihre Angaben sicher läuft: `olivares enterprise status` führt sie als `active` mit dem Preset `licensed-defaults`.
Um weitere einzuschalten (`starter`, `regulated` oder `full`), melden Sie die CLI zuerst am Server an
(`olivares login`); der Befehl fragt dann die Engine:

```sh
olivares enterprise enable <preset>
```

Der Befehl und die Preset-Namen sind das, was das kommerzielle Binary akzeptiert. Die Presets sind keine Editionen und entsprechen nicht eins zu eins den vier Olivares AI Business-Funktionsfamilien.
Die Aktivierung wird gesteuert und auditiert: Sie sehen zuerst einen Diff, und jedes Modul,
das ein Secret oder eine Prüfung benötigt, wird bereitgestellt statt nur teilweise aktiviert.
`olivares enterprise status` meldet, was aktiv ist; auf dem Host der Engine ohne Anmeldung nennen Sie wie bei den
Lizenzbefehlen das Datenverzeichnis des Dienstes: `sudo olivares enterprise status --data-dir /var/lib/olivares` bei
einer deb- oder rpm-Installation. Diese Befehle gibt es **nur im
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

Das öffentliche Image `docker.io/olivaresai/olivares` ist Olivares AI Community. Sie behalten dieses
Image: Ein Befehl im laufenden Container aktiviert Ihre Lizenz, und der Container führt danach den
lizenzierten Build derselben Version aus.

```sh
docker exec -it olivares olivares activate
```

`olivares` ist der Containername, den der `docker run`-Block der Installationsanleitung und die
Compose-Datei des Repositorys vergeben. Wenn Ihr Container anders heißt, verwenden Sie diesen Namen oder
die ID aus `docker ps`. `olivares license status` im Container gibt diesen Befehl mit der eigenen ID des
Containers aus. Der Befehl ist für Compose und für `docker run` derselbe und funktioniert aus jedem
Verzeichnis. Fügen Sie den Aktivierungsschlüssel aus Ihrer Lizenz-E-Mail ein, wenn er danach fragt. Der
Schlüssel wird weder angezeigt noch gespeichert.

Der Befehl führt diese Schritte aus:

1. Er aktiviert den Schlüssel beim Lizenzdienst und schreibt die Lizenz in das Datenvolume.
2. Er lädt den lizenzierten Build der Image-Version herunter, prüft seine Signatur mit dem Schlüssel, den
   das Image enthält, und legt ihn unter `ota/` im Datenvolume ab.
3. Er startet den Server im Container mit dem lizenzierten Build neu. Der Container behält seine ID, seine
   Daten und seine Konfiguration.

**Settings › Edition** zeigt danach Ihre Edition und **Active on this server**. Solange der Server läuft,
erneuert er die Lizenz alle 12 Stunden beim Lizenzdienst (die Lease gilt 72 Stunden).

Der lizenzierte Build bleibt nach einem Neustart, nach einem Neuerstellen und nach einem neuen Image (ein
Compose-`pull` mit `up -d` oder ein neues `docker run` auf demselben Volume). Bei jedem Start prüft das
Image den lizenzierten Build im Volume erneut und startet ihn. Ist das Image neuer, lädt der Server zuerst
den lizenzierten Build der neuen Version. Gelingt das nicht (kein Netzwerk, oder dieser lizenzierte Build
ist noch nicht veröffentlicht), startet er den lizenzierten Build, den er bereits hat, in der älteren
Version, und das Log und **Settings › Edition** sagen das. Die neue Version übernimmt er selbst, sobald
sie verfügbar ist. Ein Container mit aktiver Lizenz startet nicht als Olivares AI Community.

Um ohne Abfrage zu aktivieren, zum Beispiel beim ersten Start einer neuen Bereitstellung, setzen Sie
`OLIVARES_ACTIVATION_KEY_FILE` auf eine Datei im Container, die den Aktivierungsschlüssel enthält, etwa ein
Compose-Secret. Bei einem Start ohne Aktivierung im Datenvolume aktiviert der Server mit diesem Schlüssel,
bevor er Anfragen bedient. Spätere Starts verwenden die Datei nicht.

Wird die Aktivierung abgelehnt, ändert sich nichts: Das Datenvolume und der laufende Server bleiben, wie
sie waren, und der Befehl nennt den Grund:

- **Der Schlüssel wurde nicht erkannt.** Prüfen Sie den Schlüssel in Ihrer Lizenz-E-Mail oder im Kundenportal.
- **Die Lizenz ist auf einem anderen Server aktiv.** Führen Sie `olivares deactivate` auf dem anderen
  Server aus oder hier `olivares activate --transfer` (höchstens 3 Übertragungen in 30 Tagen).
- **Der Lizenzdienst war nicht erreichbar.** Der Container braucht eine Route zu
  `https://licenses.olivares.ai`. Führen Sie den Befehl erneut aus, sobald er sie hat.
- **Der lizenzierte Build dieser Version ist nicht verfügbar.** Der Lizenzdienst hat noch keinen
  lizenzierten Build für die Version des Images. Führen Sie den Befehl später erneut aus, oder verwenden
  Sie das Image des neuesten Release.
- **Das Datenvolume erlaubt keine ausführbaren Dateien.** Das Volume ist mit `noexec` eingehängt. Ein
  benanntes Volume erlaubt sie; hängen Sie das Volume ohne `noexec` ein.

Um die Lizenz auf diesem Server freizugeben, führen Sie `docker exec -it olivares olivares deactivate` aus.
Der Server bietet danach die Funktionen von Olivares AI Community, und Ihre Daten bleiben lesbar. Um wieder
den eigenen Build des Images auszuführen, entfernen Sie `ota/` aus dem Datenvolume und starten Sie den
Container neu.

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

### Was Ihre Organisation gespeichert hat, gilt weiter

Eine Einschränkung, die Ihre Organisation unter einer Lizenz gespeichert hat, gilt weiter, wenn
diese Lizenz entfernt wird, abläuft oder eine Sicherung auf einem Server ohne sie
wiederhergestellt wird:

- **Unter Olivares AI Engineer freigegebene Ordner** bleiben nur über ihre Freigaben
  erreichbar: Personen ohne Freigabe sehen sie nicht, lesen und schreiben sie nicht.
- **Unter Olivares AI Business zugewiesene Anbieter** bleiben nur für die Personen
  erreichbar, denen sie zugewiesen wurden: niemand sonst startet darauf eine Sitzung oder liest sie.

Ein Administrator kann eine gespeicherte Freigabe weiterhin entfernen, und das ist endgültig: Die Freigabe
lässt sich erst wieder erteilen, wenn die Lizenz erneut installiert ist. Ohne die Lizenz kann niemand eine Freigabe oder Zuweisung hinzufügen oder ändern. Ein
Administrator der Organisation hat daher zwei Auswege: die Lizenz wieder installieren oder die
Einschränkung aufheben. Die Konsole sagt es dort, wo Ordner und Anbieter aufgelistet sind. Über
die Befehlszeile:

```sh
olivares governance restrictions show
olivares governance restrictions lift folders --yes
```

`show` listet genau auf, was eine Aufhebung öffnet und für wen; `lift` ohne `--yes` zeigt
dieselbe Liste und ändert nichts. Nur ein Administrator oder Eigentümer der Organisation hebt
auf, und das Audit-Protokoll hält fest, wer. Nach der Aufhebung ist jeder Ordner wieder nach
Rolle erreichbar, bzw. die Anbieter der Organisation sind wie ohne Olivares AI Business
erreichbar. Die Installation der Lizenz der Edition stellt die Einschränkung wieder her;
solange diese Lizenz gilt, wird die Aufhebung abgelehnt und die Einschränkung Freigabe für
Freigabe geändert.

## Was auf dieser Seite *nicht* behandelt wird

- **Lizenzen ausstellen** (`license keygen` / `sign`) ist die Anbieterseite desselben Befehls.
  Als Kunde benötigen Sie sie nicht.
- **Was jeder Plan enthält**, steht auf den Preisseiten, nicht hier.
- **Wie das Modell funktioniert** — warum ein Abonnement Zugriff auf Artefakte und keinen
  Schalter darstellt — erklärt [Open Core & Lizenzierung](/de/explanation/open-core-and-licensing/).
