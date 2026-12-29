---
title: Olivares AI Engineer oder Olivares AI Business aktivieren
description: >-
  Einen Server mit Ihrem Aktivierungsschlüssel von Olivares AI Community auf Olivares AI Engineer oder Olivares AI
  Business umstellen, in der Konsole oder auf der Befehlszeile, und prüfen, dass es funktioniert hat. Was sich ändert
  und was bleibt, was die Lizenz verlängert, wie Sie aktualisieren, die Lizenz übertragen oder freigeben und zu
  Olivares AI Community zurückkehren. Danach folgt der Weg mit der Lizenzdatei für Verträge über Olivares AI Enterprise.
---

Auf Ihrem Server läuft Olivares AI Community, und Sie möchten dort Olivares AI Engineer oder Olivares AI Business
nutzen. Sie behalten denselben Server und seine Daten. Sie geben ihm Ihren Aktivierungsschlüssel; er installiert den
lizenzierten Build und startet damit neu.

1. Kaufen Sie einen Plan auf der [Preisseite](https://olivares.ai/pricing). Ihr Aktivierungsschlüssel (`OAI-…`) kommt
   per E-Mail.
2. Öffnen Sie in der Konsole **Einstellungen › Edition**, fügen Sie den Schlüssel ein und wählen Sie **Aktivieren und
   wechseln**. Oder führen Sie auf dem Server `sudo olivares activate` aus.
3. Warten Sie, bis die Seite meldet, dass Olivares AI Engineer oder Olivares AI Business auf diesem Server aktiv ist.

Diese Seite zeigt jeden Schritt und danach, was sich ändert, was die Lizenz verlängert, wie Sie aktualisieren und wie
Sie zurückkehren.

## Was Sie erhalten haben

| Ihr Kauf | Was Sie erhalten | Was Sie damit tun |
|---|---|---|
| Olivares AI Community | nichts zu installieren | läuft bereits — nichts auf dieser Seite ist anwendbar |
| Olivares AI Engineer oder Olivares AI Business, selbst gehostet | eine E-Mail mit Ihrem **Aktivierungsschlüssel** (`OAI-…`), der angehängten Lizenzdatei `olivares-license.key` und dem Link zu Ihrem Kundenportal | [mit Ihrem Schlüssel aktivieren](#mit-ihrem-schlüssel-aktivieren); die Lizenzdatei ist für den [Weg mit der Lizenzdatei](#der-weg-mit-der-lizenzdatei) |
| Olivares AI Business mit einem Vertrag über Olivares AI Enterprise | eine **Lizenzdatei** (`olivares-license.key`) nach den Bedingungen des Vertrags | der [Weg mit der Lizenzdatei](#der-weg-mit-der-lizenzdatei) |

Der Aktivierungsschlüssel steht nur in dieser E-Mail, und wir können ihn nicht erneut senden. Haben Sie ihn verloren, öffnen Sie **Licenses** in Ihrem
Kundenportal und wählen **Rotate activation key**: Das Portal zeigt einmal einen neuen Schlüssel, und der alte
funktioniert nicht mehr. Der Server, auf dem die Lizenz aktiv ist, behält sie, außer Sie wählen zusätzlich **Also
release active server**. Geben Sie den Schlüssel nie in einer Befehlszeile an und bewahren Sie ihn nicht in einer Datei
auf, die Sie nicht brauchen: Die Befehle unten fragen ohne Echo danach.

## Mit Ihrem Schlüssel aktivieren

### Bevor Sie beginnen

- Auf dem Server läuft Version 1.0.2<!-- release-fixed --> oder neuer. `olivares version` nennt sie.
  [Aktualisieren Sie einen älteren Server](/de/how-to/install-from-packages/#6-aktualisieren) zuerst, oder nutzen Sie den
  [Weg mit der Lizenzdatei](#der-weg-mit-der-lizenzdatei).
- Der Server erreicht `licenses.olivares.ai` über HTTPS. Die lizenzierten Pakete kommen von derselben Adresse.
- Sie sind Systemadministrator in der Konsole, oder Sie können auf dem Server `sudo` verwenden. Eines von beiden genügt.
- Keine Sitzung steckt mitten in einer langen Aufgabe. Der Dienst startet einmal neu, und das beendet den Befehl, den
  eine Sitzung gerade ausführt.

Diese Schritte gelten für einen Server, der aus den deb- oder rpm-Paketen installiert wurde: Debian, Ubuntu, AlmaLinux,
Rocky Linux, RHEL, Fedora und openSUSE Leap. Für Docker, Kubernetes, Olivares AI Server, Alpine, Arch Linux oder eine
selbst installierte Binärdatei siehe [Andere Installationsarten](#andere-installationsarten).

### In der Konsole

1. Melden Sie sich als Systemadministrator an und öffnen Sie **Einstellungen › Edition**.
2. Fügen Sie den Schlüssel unter **Mit Ihrem Aktivierungsschlüssel aktivieren** ein und wählen Sie **Aktivieren und
   wechseln**. Verlangt Ihre Organisation eine Step-up-Bestätigung, fragt die Konsole hier danach.

   <img class="light:sl-hidden" src="/console/activation-key-dark.png" alt="Die Seite Edition eines Servers mit Olivares AI Community: Der Aktivierungsschlüssel steht als Punkte verdeckt in seinem Feld, daneben die Schaltfläche Activate and switch.">
   <img class="dark:sl-hidden" src="/console/activation-key-light.png" alt="Die Seite Edition eines Servers mit Olivares AI Community: Der Aktivierungsschlüssel steht als Punkte verdeckt in seinem Feld, daneben die Schaltfläche Activate and switch.">

3. Lassen Sie die Seite offen. Sie zeigt jeden Schritt, während der Server die Lizenz prüft, das Paket installiert und
   den Dienst neu startet. Die Seite verbindet sich von selbst wieder. Der erste Start kann mehrere Minuten dauern,
   während der Server seinen Speicher vorbereitet: Warten Sie darauf, und starten Sie den Dienst nicht neu.

   <img class="light:sl-hidden" src="/console/activation-progress-dark.png" alt="Dieselbe Seite während des Wechsels: Der Dienst startet neu, die Verbindung wird wiederhergestellt, und ein Hinweis sagt, dass die Seite weitermacht, sobald der Server antwortet.">
   <img class="dark:sl-hidden" src="/console/activation-progress-light.png" alt="Dieselbe Seite während des Wechsels: Der Dienst startet neu, die Verbindung wird wiederhergestellt, und ein Hinweis sagt, dass die Seite weitermacht, sobald der Server antwortet.">

4. Die Seite nennt die Edition, die auf diesem Server aktiv ist, und die nächste Verlängerung der Lizenz.

   <img class="light:sl-hidden" src="/console/activation-done-dark.png" alt="Die Seite Edition nach dem Wechsel: Olivares AI Engineer ist auf diesem Server aktiv, die Lizenz ist gültig und verlängert sich von selbst, und die Seite listet auf, was der Plan enthält.">
   <img class="dark:sl-hidden" src="/console/activation-done-light.png" alt="Die Seite Edition nach dem Wechsel: Olivares AI Engineer ist auf diesem Server aktiv, die Lizenz ist gültig und verlängert sich von selbst, und die Seite listet auf, was der Plan enthält.">

5. Wenn die Seite außerdem meldet, dass Teile Ihres Plans auf diesem Server ausgeschaltet sind, wählen Sie
   **In Einstellungen › Module einschalten**, schalten Sie die gewünschten ein und wählen Sie **Anwenden**.
   [Module zum Einschalten](#module-die-sie-nach-einer-späteren-lizenz-einschalten) beschreibt, wann jedes davon startet.
6. Wählen Sie bei Olivares AI Business auf derselben Seite **Enthaltene Funktionen aktivieren**, lesen Sie die Liste und
   wählen Sie **Anwenden**. Danach kennzeichnet die Seite die Funktionen, die vor dem Start noch eine Eingabe von Ihnen
   brauchen, zum Beispiel ein Geheimnis.

Zeigt die Seite statt des Fortschritts einen Befehl, ist der Dienst `olivares-edition-switch` auf diesem Server nicht
aktiviert. Führen Sie den Befehl dort aus. Diesmal braucht er keinen Schlüssel:

```sh
sudo olivares activate
```

### Auf der Befehlszeile

Auf dem Server:

```sh
sudo olivares activate
```

Fügen Sie den Schlüssel ein, wenn der Befehl danach fragt. Der Schlüssel erscheint nicht auf dem Bildschirm. Ein
gelungener Wechsel gibt diese Zeilen aus:

```text
Activation key:
Contacting https://licenses.olivares.ai...
License verified for Olivares AI Engineer (instance inst_…).
Switching package to olivares-business...
Olivares AI Engineer is active on this server.
```

`olivares-business` ist das Paket beider Editionen; Ihre Lizenz entscheidet, welche auf dem Server läuft. Der Befehl
installiert es in Ihrer laufenden Version oder neuer, nie in einer älteren.

Um den Schlüssel nicht einzutippen, liest `--key-file <path>` ihn aus einer Datei und `-` von der Standardeingabe. Der
Befehl sendet dem Lizenzdienst den Hostnamen, die Version und einen Fingerabdruck dieses Rechners und prüft die
signierte Lizenz und die Berechtigung für den Paketkanal, die er erhält, bevor er etwas schreibt.

### Prüfen, dass es funktioniert hat

```sh
sudo olivares license status --data-dir /var/lib/olivares
```

Suchen Sie diese drei Zeilen:

```text
"licensed_edition": "engineer",
"renewed_by": "service",
"status": "valid",
```

Unter `key_activation` nennt die Ausgabe außerdem das Ende der laufenden Lease und die nächste Verlängerung.
**Einstellungen › Edition** zeigt die Edition und die nächste Verlängerung ebenfalls.

### Wenn der Wechsel nicht abschließt

Der Exit-Code `0` bedeutet, dass die Lizenz auf diesem Server eingerichtet ist. Muss der lizenzierte Build noch folgen,
nennt die Ausgabe den nächsten Schritt. Ein fehlgeschlagener Wechsel endet mit einem anderen Exit-Code und nennt den
Grund; die Lizenz bleibt eingerichtet, und `sudo olivares activate` braucht beim nächsten Mal keinen Schlüssel.

Nach diesen beiden Antworten ist der Server unverändert:

| Der Befehl meldet | Exit-Code | Was zu tun ist |
|---|---|---|
| `The license service refused the key (invalid_key)` | `2` | Kopieren Sie den ganzen Schlüssel noch einmal aus der E-Mail, einschließlich `OAI-`. Wurde er rotiert, verwenden Sie den neuen aus Ihrem Kundenportal. |
| `Could not reach https://licenses.olivares.ai` | `6` | Erlauben Sie dem Server den Zugriff auf diese Adresse über HTTPS und führen Sie den Befehl erneut aus. |

Ist die Lizenz bereits auf einem anderen Server aktiv, ändert `activate` nichts und sagt das: Geben Sie sie dort frei
oder übertragen Sie sie mit `--transfer` hierher ([Die Lizenz auf einen anderen Server übertragen](#die-lizenz-auf-einen-anderen-server-übertragen)).

## Was sich ändert und was bleibt

| | Nach dem Wechsel |
|---|---|
| Personen, Rollen und Anmeldungen | Bleiben. Niemand muss sich neu anmelden. |
| Sitzungen | Bleiben mit ihren Nachrichten in der Liste. Eine Sitzung, die gerade arbeitete, beendet ihren Befehl; senden Sie ihr eine Nachricht, damit sie weitermacht. |
| Ordner, Dateien, Anbieter und Einstellungen | Bleiben. Das Datenverzeichnis ist weiterhin `/var/lib/olivares`, die Konfiguration `/etc/olivares/olivares.env`. |
| Funktionen | Olivares AI Engineer ergänzt unter anderem das Cockpit, die Zugriffskarte, Leitplanken, Skills, Wissen, verwaltete MCP-Server, Nutzung und Limits sowie Webhooks. Olivares AI Business ergänzt darüber hinaus Verzeichnisse und Single Sign-on, Abteilungen, Compliance und Berichte sowie die Flottenbereitstellung. Die vollständige Liste steht auf der [Preisseite](https://olivares.ai/pricing). |
| Das Programm | Das Paket `olivares-business` tritt an die Stelle von `olivares`. Befehl und Dienst heißen weiterhin `olivares`. |
| Aktualisierungen | Kommen aus dem lizenzierten Paketkanal, mit demselben Paketmanager. |
| Vor dem Wechsel | Der Server legt eine Kopie seiner SQLite-Datenbank unter `/var/lib/olivares/backups/pre-upgrade/` ab. |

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

Wenn Sie einen ursprünglich mit Olivares AI Community erstellten SQLite-Speicher umgestellt haben, finden Sie unter [Kanäle, Posteingang und Übergaben nach der Umstellung von Community](#kanäle-posteingang-und-übergaben-nach-der-umstellung-von-community) Informationen zu den beiden lokalen Schlüsseldateien.

## Module, die Sie nach einer späteren Lizenz einschalten

Ein Server schaltet die Module seiner Edition selbst ein: beim ersten Start, wenn die Lizenz schon vorhanden ist, und bei
einem zuerst ohne Lizenz installierten Server, etwa einem Olivares AI Community-Server, den Sie später aktivieren, sobald
er die Lizenz übernimmt: mit `olivares activate`, durch Neuladen oder durch einen Neustart. Das geschieht einmal je
Edition, und es kommen nur Module hinzu. Ein Modul, das Sie danach ausschalten, bleibt bei Neustarts und Verlängerungen
ausgeschaltet.

Einzelne können noch ausgeschaltet sein: Ein Server, der seine Lizenz schon mit 1.0.5<!-- release-fixed --> oder früher hatte, behält eine von der Administration geänderte Auswahl, und `eventing` (Webhooks; auch Kanäle, Posteingang und
Übergaben benötigen es) wartet auf den nächsten Start, wenn eine Sitzung läuft. Solange ein Modul ausgeschaltet ist, zeigt
die Konsole seine Seiten nicht an.

Melden Sie die CLI als Administrator am Server an und listen Sie die Module auf; `off` unter `RUNNING` kennzeichnet die
ausgeschalteten:

```sh
olivares login
olivares modules ls
```

Schalten Sie die gewünschten Module ein, jeweils einen Namen pro Aufruf. Für diese vier:

```sh
olivares modules on capabilities
olivares modules on claude-policy
olivares modules on skills
olivares modules on eventing
```

In der Konsole öffnen Sie **Einstellungen › Module**, schalten sie zusammen ein und wenden die Änderung einmal an.

Schalten Sie `eventing` zuletzt ein. Läuft keine Sitzung, startet sich der Server danach einmal selbst neu. Läuft eine
Sitzung, wird nichts beendet: Die Änderung ist gespeichert, der Befehl endet mit einem Fehler, der dies sagt, und
`eventing` startet beim nächsten Start des Servers. Sitzungen erhalten die Pakete von Skills erst nach einem Start mit
eingeschaltetem `skills`: War `eventing` bereits eingeschaltet, starten Sie den Dienst selbst neu, wenn keine Sitzung läuft.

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

Im Auslieferungszustand des Systems installiert sich kein Update von selbst, auch kein Sicherheitsrelease. Wie Sie das
einschalten, steht unter [Automatische Updates](/de/how-to/install-from-packages/#automatische-updates).

Der lizenzierte Paketkanal behält das aktuelle Release und das davor. Das frühere Release fehlt, wenn es nicht mehr
angeboten werden darf. Um dorthin zurückzukehren, verwenden Sie die Zeile für Ihr System, in derselben Reihenfolge wie
oben:

```sh
sudo apt-get install --allow-downgrades olivares-business=<previous-version>
```

```sh
sudo dnf downgrade olivares-business-<previous-version>
```

```sh
sudo zypper install --oldpackage olivares-business=<previous-version>
```

Das ältere Release startet nicht mit einer Datenbank, die ein späteres bereits migriert hat. Sobald es installiert ist,
stellen Sie das Backup von vor dem Upgrade wieder her, wie unter
[Rollback](/de/how-to/upgrade-and-rollback/#rollback) beschrieben. Diese Schritte gelten nicht für
Olivares AI Server, der ein eigenes Wiederherstellungsverfahren hat.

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

Sowohl per Aktivierungsschlüssel aktivierte Server (`olivares activate`) als auch über die Lizenzdatei verbundene Server
(`license connect start`) lassen sich in Ihrem Kundenportal freigeben: **Licenses** nennt jeden Server, der die Lizenz
hält, und bietet **Release this server** an (für Eigentümer oder Administratoren; das Freigeben eines per Schlüssel
aktivierten Servers erfordert eine frische Anmeldung innerhalb der letzten 10 Minuten). Eine Freigabe im Portal zählt
nicht gegen das `--transfer`-Limit von 3 Wechseln in 30 Tagen.

## Zurück zu Olivares AI Community

Auf dem Server, in dieser Reihenfolge. Es werden keine Daten gelöscht.

1. Geben Sie die Lizenz frei. Der Befehl fragt nach dem Aktivierungsschlüssel:

   ```sh
   sudo olivares deactivate
   ```

2. Schalten Sie bei Olivares AI Business die Add-ons aus, die Sie selbst eingeschaltet haben, auch die aus
   **Enthaltene Funktionen aktivieren**. Olivares AI Community startet nicht, solange eines davon eingeschaltet ist.
   Dieser Befehl braucht keine Lizenz:

   ```sh
   sudo olivares enterprise disable full --data-dir /var/lib/olivares --yes
   ```

3. Installieren Sie das Paket von Olivares AI Community in derselben Version aus dem öffentlichen Paket-Repository, aus
   dem der Server installiert wurde. Der Paketmanager meldet, dass er `olivares-business` entfernt und `olivares`
   installiert: Das ist der Austausch, bestätigen Sie ihn also. Danach meldet `olivares version` `Community`.

   Unter Debian und Ubuntu:

   ```sh
   sudo apt-get install olivares="$(dpkg-query -W -f='${Version}' olivares-business)" && sudo systemctl enable --now olivares
   ```

   Unter AlmaLinux, Rocky Linux, RHEL und Fedora:

   ```sh
   sudo dnf swap olivares-business "olivares = $(rpm -q --qf '%{VERSION}' olivares-business)" && sudo systemctl enable --now olivares
   ```

   Unter openSUSE Leap:

   ```sh
   sudo zypper install --force-resolution "olivares=$(rpm -q --qf '%{VERSION}' olivares-business)" && sudo systemctl enable --now olivares
   ```

Auf einem Server mit openSUSE Leap, der aus den Release-Dateien installiert wurde und kein öffentliches
Repository hat, entfernen Sie das bezahlte Paket mit `sudo zypper remove olivares-business` und installieren das
geprüfte Release-`.rpm` von `olivares` in derselben Version ([Aus Paketen installieren](/de/how-to/install-from-packages/)).
Datenverzeichnis und Konfiguration bleiben erhalten. Unter openSUSE Leap sichert `zypper` eine von Ihnen geänderte
`/etc/olivares/olivares.env` zuerst als `/etc/olivares/olivares.env.rpmsave`, und das Paket `olivares` stellt sie wieder
her; ist die gesicherte Datei danach noch vorhanden, kopieren Sie Ihre Einstellungen daraus zurück. Um später wieder zu
aktivieren, führen Sie `sudo olivares activate` aus, wodurch die Standard-Add-ons der Lizenz wieder eingeschaltet werden.

`sudo olivares deactivate` (oben) — oder `sudo olivares license uninstall --data-dir /var/lib/olivares --yes` auf dem
Weg mit der Lizenzdatei — ist der Weg zurück: Der Server läuft weiter, mit den Funktionen von Olivares AI Community, und
die kostenpflichtigen Routen beantworten jedes Anlegen und Ändern mit `403 edition_required`, während Ihre Daten
bleiben, wo sie sind. Beide Befehle schalten die von der Lizenz eingeschalteten Add-ons (`licensed-defaults`)
automatisch aus und protokollieren die Freigabe beim nächsten Start im Audit-Ledger. Wenn `/etc/olivares/olivares.env`
`OLIVARES_LICENSE` oder `OLIVARES_LICENSE_PATH` setzt, verweigert `olivares license uninstall`, bis Sie diese Zeile
entfernen.

Solange der Server noch den lizenzierten Build ausführt, öffnet sich eine Seite der kostenpflichtigen Edition, die Daten
speichert, unter ihrer eigenen Adresse: Sie nennt die Edition, zeigt das Gespeicherte und lässt Sie es löschen. Eine
Seite, die ihre Antwort nur berechnet, etwa die Zugriffskarte, zeigt allein den Namen ihrer Edition.

Jedes Add-on, das Sie von Hand eingeschaltet, hochgestuft oder konfiguriert haben, bleibt eingeschaltet, und das Paket
von Olivares AI Community verweigert den Start, solange eines davon konfiguriert ist, damit niemand einen Schutz für
wirksam hält, der es nicht ist. Die Ablehnung nennt jedes Add-on, wo es gesetzt ist (in der Umgebung, in
`/etc/olivares/olivares.env` oder im Aktivierungsmanifest) und den genauen Befehl
`sudo olivares enterprise disable <add-on> --data-dir /var/lib/olivares --yes` zum Ausschalten (oder
`sudo olivares enterprise disable full --data-dir /var/lib/olivares --yes`, um alle fünf Self-Service-Pakete
auszuschalten, einschließlich von Hand eingeschalteter Self-Service-Add-ons, jedoch ohne Add-ons des Enterprise-Pakets).
Dieser Befehl braucht keine Lizenz, behält vorbereitete Konfigurationen und ist in Sekunden fertig, ohne den Dienst zu
stoppen oder eine Engine zu starten; wird er mitten im Schreibvorgang unterbrochen, bleibt das Manifest für den Dienst
lesbar. Die Binärdatei von Olivares AI Community hat `olivares enterprise disable` ebenfalls; ein Add-on, das nach dem
Paketwechsel noch aktiv ist, wird also mit der Binärdatei ausgeschaltet, die der Server dann hat. Dort nimmt der Befehl
die Add-on-Schlüssel, die die Ablehnung nennt, oder `full`, das jedes Add-on im Aktivierungsmanifest ausschaltet,
einschließlich der Add-ons des Enterprise-Pakets; Preset- oder Paketnamen nimmt er nicht an (ein Name, der nicht aktiv
ist, wird als `not on` gemeldet), und er schaltet nie etwas ein.

Auf Olivares AI Server übernimmt `sudo systemctl start olivares-edition.service` den Rückwechsel, nachdem die Lizenz
entfernt wurde; der Dienst bricht ab, bevor er `olivares-business` ersetzt, wenn `/etc/olivares/olivares.env` noch eine
Lizenzvariable setzt, wenn noch ein von Hand eingeschaltetes Add-on aktiv ist oder wenn das öffentliche Repository nur
eine ältere Community-Version anbietet.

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
haben, als `/etc/olivares/olivares.env.rpmsave` erhalten. Wird das Paket später erneut installiert, stellt es diese Datei
wieder her und aktiviert und startet den Dienst mit den erhaltenen Daten, wie bei einer Erstinstallation.
Unter Debian und Ubuntu bleibt ein Dienst, den Sie deaktiviert hatten, deaktiviert, und gestoppt, wenn er nicht lief, bis
Sie das Paket mit purge entfernen; auf den rpm-Systemen endet diese Einstellung mit dem Entfernen, wie dort bei jedem
Paket.

## Andere Installationsarten

Schlüssel und Lizenz sind überall gleich. Unterschiedlich ist nur, wie der lizenzierte Build auf den Server kommt.

- **Alpine- (apk) und Arch-Linux-Pakete**: Für beide gibt es kein lizenziertes Paket. `sudo olivares activate`
  speichert die Lizenz und hält mit `No supported package manager (apt, dnf, zypper) detected.` an, und
  `olivares upgrade` lehnt mit oder ohne `--target` ab (Exit 2), solange das Paket `olivares` die Datei
  `/usr/bin/olivares` besitzt. Das lizenzierte Linux-Archiv (`olivares_<version>_linux_<arch>.tar.gz`) enthält nur die
  Binärdatei `olivares` sowie die Lizenz- und Dokumentationsdateien (es enthält kein `scripts/install-service.sh`).
  Entfernen Sie das Paket und betreiben Sie die lizenzierte Binärdatei an einem Pfad, der keinem Paket gehört, über
  einen Systemdienst unter `olivares:olivares`, damit er das behaltene Datenverzeichnis (`/var/lib/olivares`, Modus
  `0750`, Eigentümer `olivares:olivares`, einschließlich aller Daten-, Schlüssel- und Lizenzdateien darin unter
  `olivares:olivares`) und die Konfiguration (`/etc/olivares/olivares.env`, Modus `0640`, Eigentümer `root:olivares`)
  öffnen kann:
  1. Paket vorbereiten und entfernen:
     - **Alpine** (als root, oder mit `sudo`, falls installiert): `apk del olivares` entfernt auch
       Laufzeitabhängigkeiten, die nur für `olivares` installiert wurden. Markieren Sie sie zuerst als explizit
       installiert und entfernen Sie dann das Paket:
       `apk add git passt bubblewrap nodejs && apk del olivares`. Das stoppt den Dienst, entfernt ihn aus dem Runlevel
       `default` und löscht `/usr/bin/olivares`, `/etc/init.d/olivares` und `/usr/lib/olivares/openrc-load-env.sh`.
     - **Arch Linux**: Sichern Sie vor dem Entfernen von `olivares` eine angepasste Kopie der paketierten gehärteten
       systemd-Einheit (`pacman -R` behält `git`, `passt` und `bubblewrap`):
       `sudo sed 's|/usr/bin/olivares|/usr/local/bin/olivares|g' /usr/lib/systemd/system/olivares.service | sudo tee /etc/olivares/olivares.service.licensed >/dev/null && sudo pacman -R olivares`.
       Das stoppt und deaktiviert `olivares.service` und löscht `/usr/bin/olivares` sowie
       `/usr/lib/systemd/system/olivares.service`.
     Beide behalten `/var/lib/olivares` (`0750`, `olivares:olivares`), `/etc/olivares/olivares.env` (`0640`,
     `root:olivares`), `/var/lib/olivares/install-manifest.json` (`0640`, `root:olivares`), das Dienstkonto `olivares`
     sowie (unter Alpine) `/var/log/olivares.log` (`0640`, `olivares:olivares`).
  2. Laden Sie das lizenzierte Linux-Archiv (`olivares_<version>_linux_<arch>.tar.gz`) von der Seite **Downloads**
     Ihres Kundenportals herunter, entpacken Sie es und installieren Sie die Binärdatei `olivares` unter
     `/usr/local/bin/olivares` (`0755`, `root:root`):
     `sudo install -m 0755 -o root -g root olivares /usr/local/bin/olivares` (unter Alpine als root).
  3. Erstellen Sie den Systemdienst unter `olivares:olivares` neu und aktualisieren Sie
     `/var/lib/olivares/install-manifest.json` (mit Modus `0640` und Eigentümer `root:olivares`, damit `olivares doctor`
     die neuen Pfade anerkennt):
     - **Alpine (OpenRC)**: Schreiben Sie `/etc/init.d/olivares` (`0755`, `root:root`):

       ```sh
       #!/sbin/openrc-run
       name="Olivares AI"
       description="Olivares AI server"
       olivares_config="/etc/olivares/olivares.env"
       command="/usr/local/bin/olivares"
       command_args_base="serve --data-dir=/var/lib/olivares --listen=:8443 --grpc-listen=:8444 --checkpoint-interval=1h"
       command_args="$command_args_base"
       command_user="olivares:olivares"
       command_background=true
       pidfile="/run/olivares.pid"
       output_log="/var/log/olivares.log"
       error_log="/var/log/olivares.log"

       depend() {
         use net
         after firewall
       }

       start_pre() {
         command_args="$command_args_base"
         olivares_extra_args=
         if [ -r "$olivares_config" ]; then
           while IFS= read -r line || [ -n "$line" ]; do
             case "$line" in
               ""|"#"*) continue ;;
               *=*)
                 key=${line%%=*}
                 val=${line#*=}
                 case "$key" in ""|*[!A-Za-z0-9_]*|[0-9]*) return 1 ;; esac
                 case "$val" in
                   \"*\") val=${val#\"}; val=${val%\"} ;;
                   \'*\') val=${val#\'}; val=${val%\'} ;;
                 esac
                 if [ "$key" = OLIVARES_EXTRA_ARGS ]; then
                   olivares_extra_args=$val
                 else
                   export "${key}=${val}" || return 1
                 fi
                 ;;
               *) return 1 ;;
             esac
           done <"$olivares_config"
         fi
         set -f
         command_args="$command_args_base $olivares_extra_args"
         set +f
         checkpath -d -m 0700 -o "$command_user" /run/olivares || return 1
         checkpath -f -m 0640 -o "$command_user" /var/log/olivares.log || return 1
         export RUNTIME_DIRECTORY=/run/olivares
         return 0
       }
       ```

       Setzen Sie dann die Rechte und aktualisieren Sie das Installationsmanifest (als root):
       `chmod 0755 /etc/init.d/olivares && tmp=$(mktemp) && sed 's|/usr/bin/olivares|/usr/local/bin/olivares|g' /var/lib/olivares/install-manifest.json > "$tmp" && install -m 0640 -o root -g olivares "$tmp" /var/lib/olivares/install-manifest.json && rm -f "$tmp"`.
     - **Arch Linux (systemd)**: Installieren Sie die gesicherte Einheit (die `User=olivares`, `Group=olivares` und die
       gesamte Einheitenhärtung beibehält), aktualisieren Sie das Installationsmanifest und laden Sie systemd neu:

       ```sh
       sudo install -m 0644 -o root -g root /etc/olivares/olivares.service.licensed /etc/systemd/system/olivares.service && sudo rm -f /etc/olivares/olivares.service.licensed
       tmp=$(mktemp) && sudo sed -e 's|/usr/bin/olivares|/usr/local/bin/olivares|g' -e 's|/usr/lib/systemd/system/olivares.service|/etc/systemd/system/olivares.service|g' /var/lib/olivares/install-manifest.json > "$tmp" && sudo install -m 0640 -o root -g olivares "$tmp" /var/lib/olivares/install-manifest.json && rm -f "$tmp"
       sudo systemctl daemon-reload
       ```

       Wenn Sie `olivares` unter Arch Linux bereits entfernt haben, bevor Sie die Einheit gesichert haben, entpacken Sie
       `scripts/install-service.sh` und `packaging/service/` aus dem geprüften Community-Linux-Archiv
       (`olivares_<version>_linux_amd64.tar.gz` aus GitHub Releases, geprüft gegen `checksums.txt`) und führen Sie
       `sudo scripts/install-service.sh --system --binary /usr/local/bin/olivares` aus.
  4. Wenn dieser Server noch nicht aktiviert ist, führen Sie
     `sudo /usr/local/bin/olivares activate --data-dir /var/lib/olivares` aus (unter Alpine ohne `sudo` als root).
     `--data-dir /var/lib/olivares` nutzt das behaltene Verzeichnis weiter und übergibt neu geschriebene Lizenzdateien
     an `olivares:olivares`.
  5. Für den Systemstart aktivieren und den Dienst starten: `rc-update add olivares default && rc-service olivares start`
     unter Alpine (als root oder mit `sudo`; `rc-update add` ist nötig, weil `apk del olivares` den Dienst aus dem
     Runlevel `default` entfernt hat) oder `sudo systemctl enable --now olivares` unter Arch Linux. Der Dienst führt
     dann `/usr/local/bin/olivares` als `olivares:olivares` aus und startet nach einem Neustart automatisch.
- **Ein selbst installiertes Binary** (`install.sh`): Er lädt den lizenzierten Build herunter, prüft seine Signatur und
  tauscht ihn an Ort und Stelle aus; starten Sie danach den Dienst neu (`sudo systemctl restart olivares`).
- **Docker und Compose**: Führen Sie ihn im Container aus
  (`docker compose -f deploy/compose/docker-compose.yml exec olivares olivares activate` oder
  `docker exec -it olivares olivares activate`). Ein Neustart des Containers ist nicht nötig: Der Befehl startet den
  Server im Container automatisch mit dem lizenzierten Build neu (läuft kein Serverprozess, startet er beim nächsten
  Start mit dem lizenzierten Build). Das Release bleibt im Datenvolume, wie [Docker und Compose](#docker-und-compose)
  beschreibt.
- **Kubernetes** mit dem Helm-Chart von Olivares AI Business: Sie führen `olivares activate` nicht aus. Legen Sie den
  Schlüssel in einem Secret ab und nennen Sie es in `license.activationKeySecret`. Der Server aktiviert sich beim ersten
  Start, wie [Erste Schritte auf Kubernetes](/de/tutorials/getting-started/kubernetes/) zeigt.
- **Olivares AI Server**: Er aktualisiert den lizenzierten Paketkanal und startet `olivares-edition.service`, das
  `olivares-business` installiert. Er endet mit `Olivares AI Business is active on this Olivares AI Server.` (oder
  Engineer). Liefert der Kanal das Paket noch nicht, sagt er, dass der Server weiter mit Olivares AI Community läuft,
  und nennt den Grund und den nächsten Befehl; die Lizenz ist eingerichtet, und der Server versucht es alle sechs
  Stunden erneut.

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

### Auf eine laufende Engine anwenden

Eine laufende Engine übernimmt die neue Lizenz in-place. Verwenden Sie den Befehl für Ihre Installationsart (systemd-Paket, Alpine-OpenRC-Paket, selbst gestartete Binärdatei oder API):

```sh
sudo systemctl kill --signal=HUP olivares
sudo rc-service olivares restart
kill -HUP "$(pidof olivares)"
curl -X POST .../v1/console/runtime/reload
```

…oder die Reload-Steuerung der Konsole. Der Alpine-Befehl startet den Dienst neu; die anderen laden die Lizenz in-place.

Auf einem Server, der bereits den lizenzierten Build ausführt, schaltet das Neuladen auch die Module Ihrer Edition ein.
Für `eventing` startet sich der Server einmal selbst neu, wenn keine Sitzung läuft. Läuft eine Sitzung, wird nichts
beendet: Die anderen Module werden sofort eingeschaltet, und `eventing` startet beim nächsten Start des Servers. Ein
Neustart des Dienstes schaltet sie ebenfalls ein: siehe
[Module, die Sie nach einer späteren Lizenz einschalten](#module-die-sie-nach-einer-späteren-lizenz-einschalten).

### Wo die Engine sucht — in dieser Reihenfolge

Falls Sie die Lizenz bereits auf andere Weise einspeisen, beachten Sie, welche Quelle Vorrang hat.
Die Engine löst sie mit der höchsten Priorität zuerst auf:

1. `--license <path>` im Befehl, der die Engine startet
2. `<data-dir>/license.key` auf einem Server, der mit seinem Schlüssel aktiviert ist
   (`olivares activate`) und diese Datei selbst erneuert
3. `OLIVARES_LICENSE_PATH=<path>`
4. `OLIVARES_LICENSE=<blob>` — die Lizenz direkt in der Umgebung
5. `<data-dir>/license.key` auf jedem anderen Server — was `license install` schreibt

Nur `--license` hat Vorrang vor einer Aktivierung. `olivares activate` fragt den laufenden Server,
welche Lizenz er verwendet. Startet sein Dienst mit `--license`, ist die Aktivierung gespeichert,
wird aber nicht verwendet: Der Befehl sagt das, nennt diese Lizenzdatei und endet mit Exit-Code 7.
Entfernen Sie `--license` aus dem Befehl, der den Server startet, und starten Sie ihn neu. Den
Schlüssel brauchen Sie dafür nicht noch einmal.

`license install` **verweigert** den Vorgang, wenn der Befehl erkennen kann, dass ein Override
Vorrang vor der Datei hat, die er schreiben will: Eine Installation unter einem solchen Override
würde eine Datei hinterlassen, die die Engine nie liest, und Sie sähen Exit 0 ohne Änderung. Der
Befehl nennt den gefundenen Override, und `--force` stellt die Datei trotzdem bereit — der
legitime Fall ist ein Override, den Sie gleich entfernen werden.

:::caution[Was diese Verweigerung erkennen kann — und was nicht]
Der Befehl liest `OLIVARES_LICENSE_PATH` und `OLIVARES_LICENSE` **aus seiner eigenen
Prozessumgebung**. Er kann kein `--license`-Flag einer bereits als separater Prozess
laufenden Engine erkennen — `install` und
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

Eine auf einem Server aktivierte Lizenz für Olivares AI Business oder Olivares AI Engineer gibt ihm eine 72-Stunden-Lease. Die Lease ist an diesen Rechner und diese Bereitstellung gebunden. Solange der Server den Lizenzdienst erreicht, verlängert er sie etwa alle 12 Stunden und beim Start der Engine ([Was die Lizenz verlängert](#was-die-lizenz-verlängert)) und behält seine Edition, bis die gehaltene Lease endet. Der Lizenzdienst kann die Lease sofort beenden: Lehnt er eine Verlängerung ab, weil dieser Server die Lease nicht mehr halten darf, endet die Edition bei dieser Verlängerung, und verbleibende Stunden zählen nicht. Eine Lizenz darf immer nur auf einem Server aktiv sein, und was bei einer Freigabe passiert, hängt von der Aktivierungsart ab:

- **Per Aktivierungsschlüssel aktiviert (`olivares activate`)**: Die Freigabe auf dem Server (`sudo olivares deactivate`) oder im Kundenportal deaktiviert diesen Server sofort. Ein anderer Server kann den Schlüssel sofort ohne Wartezeit aktivieren. Der bisherige Server beendet bezahlte Funktionen bei der nächsten Verlängerung oder beim nächsten Start mit Kontakt zum Lizenzdienst, oder wenn seine 72-Stunden-Lease offline abläuft.
- **Über die Lizenzdatei verbunden (`license connect start`)**: Die Freigabe auf einem erreichbaren Server löst seine Lease-Bindung sofort. Die Freigabe im Kundenportal entfernt die Bindung und markiert die laufende Instanz-Lease als freigegeben, ohne sie zu verkürzen: Ein anderer Server kann sofort gebunden werden, und ein mit `olivares activate` aktivierter Server kann sofort aktiviert werden, während die Instanz-Lease eines neuen Lizenzdatei-Servers wartet, bis die verbleibende 72-Stunden-Lease des vorherigen Servers abläuft. Eine Wiederherstellung nach Schlüsselverlust (`connect recover`) ersetzt die Bindungs-Epoche nach Genehmigung durch den Eigentümer, und eine noch laufende Lease der vorherigen Bindung blockiert bis zu ihrem Ablauf weiterhin eine andere Bindung.

Wenn etwas mit der Lease nicht stimmt, zeigen `status` und **Einstellungen › Edition** einen dieser Sätze an. `status` nennt den Zustand außerdem im Feld `renewal`.

- `license renewal failed: N hours left; connect this server to renew` (Zustand `failing`). Eine Verlängerung ist fehlgeschlagen. Die Lease läuft noch für die angezeigten Stunden weiter.
- `license renewal refused by the license service: <reason>; N hours left` (Zustand `refused`). Der Lizenzdienst hat geantwortet und die Verlängerung abgelehnt. Der Grund ist einer von `this server is no longer the one this license is activated on`, `the license no longer covers this server` oder `another server holds the lease of this license`. `; N hours left` steht nur solange am Satzende, wie noch eine Lease läuft. Eine Ablehnung, die die Lease beendet hat, zeigt keine Stunden an. Eine Ablehnung mit einem Grund außerhalb dieser Liste zeigt keinen Grund an: `license renewal refused by the license service`, ergänzt um `; N hours left`, solange noch eine Lease läuft. Die Ablehnung `another server holds the lease of this license` beendet eine laufende Lease nicht. Andere Ablehnungen können sie sofort beenden.
- `license not renewed: connect this server to renew` (Zustand `not_renewed`). Die Lease ist ohne Verlängerung abgelaufen.

Wenn keine Lease läuft, verweigern die kostenpflichtigen Seiten und Routen den Zugriff. Sie antworten mit `license_renewal_refused`, wenn der Lizenzdienst die Verlängerung abgelehnt hat, und andernfalls mit `license_not_renewed`. Sie bleiben gesperrt, bis eine Verlängerung gelingt.

`status` gibt im Feld `renewed_by` und im Satz unter `renewal_note` außerdem an, wie die nächste bezahlte Laufzeit diesen Server erreicht. **Einstellungen › Edition** zeigt dasselbe unter **Verlängerung**.

- `service`: Dieser Server verlängert die Lizenz selbst beim Lizenzdienst. Ein verlängertes Abonnement erreicht ihn ohne neue Datei, ohne Neuinstallation und ohne Neustart. Es ist nichts zu tun.
- `file`: Nichts auf diesem Server verlängert die Lizenz. Er verbindet sich nicht mit dem Lizenzdienst, oder die Lizenz stammt aus einem Override außerhalb des Datenverzeichnisses. Die installierte Datei endet an ihrem Datum **Läuft ab**. Die Verlängerungs-E-Mail einer online gekauften Lizenz enthält keine Datei: [Aktivieren Sie diesen Server](#mit-ihrem-schlüssel-aktivieren) vor diesem Datum mit Ihrem Schlüssel, dann verlängert er die Lizenz selbst. Bei einem Vertrag ist jede neue Laufzeit eine neue Lizenzdatei; installieren Sie sie vor diesem Datum. Ab 30 Tagen vorher sehen alle Administratoren einen entsprechenden Hinweis.

## 3 · Community → Business, in-place

Mit einem Aktivierungsschlüssel: [mit Ihrem Schlüssel aktivieren](#mit-ihrem-schlüssel-aktivieren). `olivares activate` und
**Einstellungen › Edition** erledigen jeden Schritt dieses Abschnitts für Sie. Was folgt, ist der Weg mit der
Lizenzdatei.

Wenn Sie eine gültige Olivares AI Engineer-, Olivares AI Business- oder Olivares AI Enterprise-Lizenz auf einem Olivares AI Community-Build installieren,
läuft dieser Build weiter. Das Session-Cockpit und die übrigen kommerziellen Seiten erscheinen
erst, nachdem Sie diese Installation auf den lizenzierten Build umgestellt haben: Das Cockpit braucht Olivares AI Engineer, die Olivares AI Business-Seiten brauchen Olivares AI Business. Die Ansicht
**Einstellungen › Edition** der Konsole nennt die installierte Lizenz getrennt vom Build. **Läuft ab**
ist die bezahlte Laufzeit; **Vorläufige Laufzeit bis**, sofern angezeigt, ist die davon getrennte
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

`olivares license install` und `olivares license status` geben den genauen Befehl für die Art aus, wie diese Installation installiert wurde. Bei einer Binary- oder Docker-Installation zeigt die Ansicht **Einstellungen › Edition** der Konsole denselben Schritt als einen Button, benannt nach Ihrer Lizenz (**Zu Olivares AI Engineer wechseln** oder **Zu Olivares AI Business wechseln**; beide Editionen nutzen denselben lizenzierten Build): Die Engine lädt den Build herunter, prüft ihn, tauscht ihn an Ort und Stelle aus und startet damit neu. Bei einer deb- oder rpm-Paketinstallation wechseln Sie über den Paketkanal mit den Befehlen unten. Das Download-Token steht auf der Seite **Downloads** Ihres Kundenportals ([https://licenses.olivares.ai/portal/downloads](https://licenses.olivares.ai/portal/downloads)), nicht in Ihrer Lizenz-E-Mail; übergeben Sie es wie oben über den Namen, damit es nicht in der Prozessliste erscheint. Eine verbundene Installation (`olivares license connect start`) braucht kein Token. `--enterprise` ist die ältere Schreibweise derselben Route. Der Button der Konsole braucht eines von beiden, das Token in der Umgebung der Engine selbst oder diese Verbindung; ohne beides zeigt die Ansicht stattdessen den Befehl. Spätere Releases kommen auf demselben Weg über `olivares upgrade` oder **Betrieb → Aktualisierungen** (`/updates`) in der Konsole.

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

Alpine (apk) und Arch Linux haben kein lizenziertes Paket. Dort läuft der lizenzierte Build aus dem Binärarchiv unter einem Pfad, den kein Paket besitzt, etwa `/usr/local/bin/olivares`, unter einem Systemdienst als `olivares:olivares`, damit er das behaltene Verzeichnis `/var/lib/olivares` (`0750`, `olivares:olivares`) und `/etc/olivares/olivares.env` (`0640`, `root:olivares`) öffnen kann. Da das Entfernen von `olivares` die paketierte Diensteinheit löscht (und unter Alpine den Dienst aus dem Runlevel `default` entfernt sowie nicht angepinnte Abhängigkeiten löscht), folgen Sie der vollständigen Schrittfolge im Abschnitt zur Schlüsselaktivierung oben: Pinnen Sie unter Alpine `git passt bubblewrap nodejs` vor `apk del olivares`, schreiben Sie `/etc/init.d/olivares` und fügen Sie `olivares` wieder zu `default` hinzu; sichern Sie unter Arch Linux vor `sudo pacman -R olivares` eine angepasste Kopie von `/usr/lib/systemd/system/olivares.service`, installieren Sie sie unter `/etc/systemd/system/olivares.service` und führen Sie `sudo systemctl enable --now olivares` aus.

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
sehen möchten, ohne ihn auszuführen; er nennt den Wechsel `edition: Community -> Business`:

```sh
olivares upgrade --edition business --check
```

Starten Sie den Dienst neu. Bei diesem Start schaltet er die Module Ihrer Edition ein. Ist eines noch ausgeschaltet, siehe
[Module, die Sie nach einer späteren Lizenz einschalten](#module-die-sie-nach-einer-späteren-lizenz-einschalten).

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
einer deb- oder rpm-Installation. `olivares enterprise enable` und
`olivares enterprise status` gibt es **nur im kommerziellen Binary** — wenn `olivares enterprise status` kein Befehl ist,
führen Sie noch den Olivares AI Community-Build aus, und der obige Austausch hat noch nicht stattgefunden. (Das
Community-Binary hat nur `olivares enterprise disable`, das Add-ons ausschaltet.)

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

**Einstellungen › Edition** zeigt danach Ihre Edition und **Auf diesem Server aktiv**. Solange der Server läuft,
erneuert er die Lizenz alle 12 Stunden beim Lizenzdienst (die Lease gilt 72 Stunden).

Der lizenzierte Build bleibt nach einem Neustart, nach einem Neuerstellen und nach einem neuen Image (ein
Compose-`pull` mit `up -d` oder ein neues `docker run` auf demselben Volume). Bei jedem Start prüft das
Image den lizenzierten Build im Volume erneut und startet ihn. Ist das Image neuer, lädt der Server zuerst
den lizenzierten Build der neuen Version. Gelingt das nicht (kein Netzwerk, oder dieser lizenzierte Build
ist noch nicht veröffentlicht), startet er den lizenzierten Build, den er bereits hat, in der älteren
Version, und das Log und **Einstellungen › Edition** sagen das. Die neue Version übernimmt er selbst, sobald
sie verfügbar ist. Solange `ota/` einen lizenzierten Build enthält, der starten kann, startet ein
Container mit aktiver Lizenz nicht als Olivares AI Community.

Der lizenzierte Build startet nur, wenn `ota/` dem Konto gehört, unter dem die Engine läuft (Benutzer-ID
65532, sofern Sie keine andere festgelegt haben). Bei jedem Start entzieht die Engine der Gruppe von `ota/`
und anderen den Schreibzugriff darauf. Lässt das Volume das nicht zu oder gehört `ota/` einem anderen
Konto, startet der Container das Programm des öffentlichen Images, also Olivares AI Community, auch mit
aktiver Lizenz. Das Log enthält dann eine Zeile, die mit
`olivares: ignoring the applied release in` beginnt und den Grund nennt:

- `it belongs to user id` oder `permission denied`: `ota/` gehört einem anderen Konto, oder die Engine
  kann den Inhalt nicht lesen. Machen Sie das Konto, unter dem die Engine läuft, zum Eigentümer von `ota/` und
  des gesamten Inhalts, mit Vollzugriff, oder entfernen Sie `ota/`, und starten Sie den Container neu. Wenn Sie es entfernt haben, lädt der Server den lizenzierten Build erneut herunter.
  Zeigt das Volume für jede Datei denselben Eigentümer, verwenden Sie stattdessen ein Datenvolume, das
  Eigentümer beibehält.
- `it is writable by its group or by others`: Das Volume behält Dateimodi nicht bei. Verwenden Sie ein
  Datenvolume, das sie beibehält, oder führen Sie das lizenzierte Image aus Ihrer eigenen Registry aus.

Um ohne Abfrage zu aktivieren, zum Beispiel beim ersten Start einer neuen Bereitstellung, setzen Sie
`OLIVARES_ACTIVATION_KEY_FILE` auf eine Datei im Container, die den Aktivierungsschlüssel enthält, etwa ein
Compose-Secret. Bei einem Start ohne Aktivierung im Datenvolume aktiviert der Server mit diesem Schlüssel,
bevor er Anfragen bedient. Spätere Starts verwenden die Datei nicht.

Wird die Aktivierung abgelehnt, ändert sich nichts: Das Datenvolume und der laufende Server bleiben, wie
sie waren, und der Befehl nennt den Grund:

- **Der Schlüssel wurde nicht erkannt.** Prüfen Sie den Schlüssel in Ihrer Lizenz-E-Mail. Haben Sie ihn
  verloren oder ersetzt, erstellen Sie im Kundenportal unter **Licenses** mit **Rotate activation key** einen neuen.
- **Die Lizenz ist auf einem anderen Server aktiv.** Führen Sie `olivares deactivate` auf dem anderen
  Server aus oder hier `olivares activate --transfer` (höchstens 3 Übertragungen in 30 Tagen).
- **Der Lizenzdienst war nicht erreichbar.** Der Container braucht eine Route zu
  `https://licenses.olivares.ai`. Führen Sie den Befehl erneut aus, sobald er sie hat.
- **Der lizenzierte Build dieser Version ist nicht verfügbar.** Der Lizenzdienst hat noch keinen
  lizenzierten Build für die Version des Images. Führen Sie den Befehl später erneut aus, oder verwenden
  Sie das Image des neuesten Release.
- **Das Datenvolume erlaubt keine ausführbaren Dateien.** Das Volume ist mit `noexec` eingehängt. Ein
  benanntes Volume erlaubt sie; hängen Sie das Volume ohne `noexec` ein.
- **Der lizenzierte Build kann nicht aus dem Datenvolume laufen.** `ota/` gehört einem anderen Konto, oder
  seine Gruppe oder andere können weiterhin hineinschreiben; der Befehl nennt den Fall. Kann der Befehl
  `ota/` nicht öffnen, meldet er, dass das Datenvolume nicht geprüft werden konnte. Übertragen Sie `ota/`
  dem Konto, unter dem die Engine läuft, oder verwenden Sie ein Datenvolume, das Dateimodi beibehält. Führen
  Sie den Befehl dann mit diesem Konto erneut aus (`docker exec` ohne `-u root`).

Um die Lizenz auf diesem Server freizugeben, führen Sie `docker exec -it olivares olivares deactivate` aus.
Der Server bietet danach die Funktionen von Olivares AI Community, und Ihre Daten bleiben lesbar. Um wieder
den eigenen Build des Images auszuführen, entfernen Sie `ota/` aus dem Datenvolume und starten Sie den
Container neu.

Wenn Sie einen ursprünglich mit Olivares AI Community erstellten SQLite-Speicher umgestellt haben, finden Sie unter [Kanäle, Posteingang und Übergaben nach der Umstellung von Community](#kanäle-posteingang-und-übergaben-nach-der-umstellung-von-community) Informationen zu den beiden lokalen Schlüsseldateien.

## Lizenz entfernen

```sh
sudo olivares license uninstall --data-dir /var/lib/olivares --yes
```

Der Befehl löscht `<data-dir>/license.key` und meldet, was entfernt wurde. Wie `install`
**verweigert** er den Vorgang, solange er einen `OLIVARES_LICENSE*`-Override erkennen kann — die
Datei ist nicht wirksam, daher würde ihre Entfernung nichts ändern — und hat dieselbe blinde
Stelle: Ein `--license`-Flag, das einer separat laufenden Engine übergeben wurde, ist für ihn
unsichtbar. Dies ist die Offline-Hälfte des konsoleneigenen `DELETE /v1/console/license`.

Auf einem per Schlüssel aktivierten Server verwenden Sie stattdessen
`sudo olivares deactivate`: Nach `license uninstall` erhält der Server seine Lizenz innerhalb
von etwa einer Stunde erneut vom Lizenzdienst. `license uninstall` endet mit dem Exit-Code `7`,
wenn die Lizenz entfernt ist, ein von ihr eingeschaltetes Add-on aber nicht abgeschaltet werden
konnte.

Ohne die Lizenz läuft der Server mit den Funktionen von Olivares AI Community weiter: Die
kostenpflichtigen Seiten und Routen antworten mit `403 edition_required`, und Ihre Daten bleiben,
wo sie sind. Der lizenzierte Build bleibt installiert, bis Sie ihn
[zurücktauschen](#zurück-zu-olivares-ai-community).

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

## Kanäle, Posteingang und Übergaben nach der Umstellung von Community

Kanäle (Channels), Posteingang (Inbox) und Übergaben (Handoffs) benötigen zwei Schlüsseldateien im Datenverzeichnis (`/var/lib/olivares` bei einer Paketinstallation): `communication-content-keyring.json` und `communication-cursor-keyring.json`. Ein Server, der zuerst als Olivares AI Community installiert wurde, hat sie nicht. Olivares AI Engineer und Olivares AI Business erstellen beide Dateien auf SQLite, beim ersten Start mit eingeschaltetem Modul `eventing`. Von Hand ist nichts zu erstellen. Ältere Versionen erstellen sie nicht: [Aktualisieren Sie zuerst](#auf-eine-spätere-version-aktualisieren).

**1. Schalten Sie das Modul `eventing` ein**, unter **Einstellungen › Module** oder, als Administrator angemeldet, mit `olivares modules on eventing`. Die drei Module benötigen es. Wann es startet, steht unter [Module, die Sie nach einer späteren Lizenz einschalten](#module-die-sie-nach-einer-späteren-lizenz-einschalten).

**2. Prüfen Sie den Server.**

```bash
sudo olivares doctor
```

Die Engine benötigt einen Moment, bevor sie antwortet. Wenn `livez`, `readyz` oder `store` fehlschlägt, warten Sie und führen Sie `sudo olivares doctor` erneut aus; die Aussage zu `communication-keyrings` zählt erst, wenn diese drei Prüfungen erfolgreich sind.

`olivares doctor` darf `communication-keyrings` nicht anzeigen. Öffnen Sie anschließend Kanäle, senden Sie eine Nachricht, lesen Sie sie wieder aus und starten Sie eine Sitzung.

**3. Eine neue Sicherung erstellen und prüfen.** Sie enthält nun beide Schlüsseldateien. Bewahren Sie sie auf: Wenn Sie die Dateien verlieren und keine Sicherung davon haben, können die damit versiegelten Nachrichten nicht mehr gelesen werden. Bewahren Sie die Sicherungs-Passphrase getrennt vom Bundle in einer Datei auf, die nur `root` lesen kann.

```bash
sudo systemctl stop olivares
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --out /var/backups/olivares/after-channel-keys.drbundle \
  --passphrase-file <passphrase-file>
sudo olivares dr verify \
  --in /var/backups/olivares/after-channel-keys.drbundle \
  --passphrase-file <passphrase-file>
sudo systemctl start olivares
```

**Wann der Server keine Schlüssel erstellt.** Nachrichten, die mit einem Schlüsselsatz versiegelt wurden, lassen sich mit einem anderen nicht lesen. Deshalb erstellt der Server beide Dateien oder keine und ersetzt nie eine. Er erstellt keine, wenn:

- eine der beiden Dateien bereits vorhanden ist: Stellen Sie die andere aus einer Sicherung wieder her;
- dieser Server bereits Kanäle enthält, auch die einer gelöschten Organisation: Stellen Sie beide Dateien aus einer Sicherung wieder her;
- `/etc/olivares/olivares.env` eine Variable `OLIVARES_COMMUNICATION_...` oder `OLIVARES_KEY_WRAP` setzt: Die Engine verwendet dann keine Schlüsseldateien im Datenverzeichnis;
- der Speicher PostgreSQL ist oder der Server eine einzelne Datenregion bedient;
- der Speicher noch nicht für Kanäle bereit ist: Mit vorhandenen Schlüsseln würde der Server jede Sitzung ablehnen. Wenden Sie sich an den Olivares AI-Support.

Wenn keine der beiden Dateien vorhanden und keine dieser Variablen gesetzt ist, nennt das Protokoll den Grund: `sudo journalctl -u olivares -b | grep 'were not created'`. `sudo olivares doctor` zeigt dann die Warnung `communication-keyrings`.

**Wenn Sitzungen danach abgelehnt werden.** Die Engine startet, aber Kanäle, Posteingang und Übergaben bleiben deaktiviert, und jede neue Sitzung schlägt mit HTTP `503` und `session communication readiness is not effective; launch denied` fehl. Dies geschieht, wenn nur eine der beiden Dateien vorhanden ist, das Konto `olivares` eine nicht lesen kann, die Berechtigungen nicht `0400`, `0440`, `0600` oder `0640` sind oder eine Datei leer bzw. kein gültiger Schlüsselbund ist. `sudo olivares doctor` schlägt dann mit Exit-Code 1 fehl und nennt Datei und Grund. Die Ursache steht auch im Protokoll: `sudo journalctl -u olivares -b | grep 'custody is unavailable'`. Wenn `olivares doctor` nur warnt, dass die Dateien gültig, aber nicht bereit sind, und das Protokoll `staged and not activated` meldet, machen Sie die Änderung wie unten beschrieben rückgängig und wenden Sie sich an den Olivares AI-Support.

**Rückgängig machen, nur solange noch kein Kanal existiert:** Stoppen Sie den Dienst, verschieben Sie beide Dateien aus `/var/lib/olivares` heraus und starten Sie den Dienst. Sitzungen starten wieder, und Kanäle bleiben deaktiviert. Auf einem Speicher, der für Kanäle bereit ist, erstellt dieser Start beide Dateien erneut.

**Um eine fehlende Schlüsseldatei aus einer Sicherung wiederherzustellen,** verwenden Sie die neueste Sicherung, die sie enthält. Die Befehle entpacken die Sicherung in ein separates Verzeichnis und kopieren nur fehlende Dateien zurück; eine vorhandene Schlüsseldatei wird nicht überschrieben. Ist eine Datei vorhanden, aber beschädigt, verschieben Sie sie zuerst aus `/var/lib/olivares`. Der Datenträger benötigt Platz für eine zweite Kopie des Speichers und der registrierten Ordner.

```bash
sudo systemctl stop olivares
sudo install -d -m 0700 -o olivares -g olivares /var/lib/olivares-restored
sudo olivares dr restore \
  --in /var/backups/olivares/<backup>.drbundle \
  --passphrase-file <passphrase-file> \
  --data-dir /var/lib/olivares-restored \
  --files-root /var/lib/olivares-restored/registered-folders
for f in communication-content-keyring.json communication-cursor-keyring.json; do
  sudo test -e "/var/lib/olivares/$f" ||
    sudo install -o olivares -g olivares -m 0600 "/var/lib/olivares-restored/$f" "/var/lib/olivares/$f"
done
sudo systemctl start olivares
sudo olivares doctor
```

Sobald `olivares doctor` `livez`, `readyz` und `store` besteht und `communication-keyrings` nicht mehr anzeigt, entfernen Sie die entpackte Kopie, die alle Schlüssel des Servers enthält: `sudo rm -rf /var/lib/olivares-restored`.

## Was auf dieser Seite *nicht* behandelt wird

- **Lizenzen ausstellen** (`license keygen` / `sign`) ist die Anbieterseite desselben Befehls.
  Als Kunde benötigen Sie sie nicht.
- **Was jeder Plan enthält**, steht auf den Preisseiten, nicht hier.
- **Wie das Modell funktioniert** — warum ein Abonnement Zugriff auf Artefakte und keinen
  Schalter darstellt — erklärt [Open Core & Lizenzierung](/de/explanation/open-core-and-licensing/).
