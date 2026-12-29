---
title: Upgrade und Rollback
description: >-
  So bringen Sie eine selbst gehostete Olivares-AI-Bereitstellung auf ein neueres
  Release: Plan vorab prüfen, Austausch durchführen, verifizieren und bei Bedarf
  zurückgehen. Behandelt den Self-Service-Befehl `olivares upgrade`, Air-Gap-Bundles
  und den Austausch des Plattform-Images.
---

Ein Upgrade ersetzt das Binary; es migriert Sie nicht auf ein anderes Produkt. Das
Data-Directory, der Audit-Signierschlüssel und das TLS-Material bleiben an ihrem Platz,
und die Engine wendet neue Schema-Migrationen beim Boot selbst an. Diese Seite führt
Betreiber vom „Soll ich dieses Release einspielen?“ bis zum „Ich brauche die vorige
Version zurück“.

:::caution[Zuerst sichern]
Erstellen Sie vor jedem Upgrade mit `dr backup` des installierten Releases ein DR-Backup.
Die Konsole unter **Sicherungen** (`/backups`) und [Sichern und wiederherstellen](/de/how-to/backup-and-restore/)
beschreiben das Verfahren. **Nach einer Schemaerhöhung sind das Backup von vor dem Upgrade
und seine private Passphrase oder sein KEK für die Rückkehr zum vorigen Release erforderlich.**
`olivares upgrade` sichert die ausführbare Datei, nicht die Datenbank.
:::

## Welcher Upgrade-Pfad ist Ihrer?

Es gibt fünf Wege, das Binary vorwärtszubringen; alle führen zum selben Ziel.

| Ihre Installation | Pfad |
|---|---|
| Ein deb-, rpm-, apk- oder Arch-Paket | Der Paketmanager. Auf deb- und rpm-Hosts mit systemd erstellen Updates und Editionswechsel einen lokalen Snapshot vor der Migration unter `/var/lib/olivares/backups/pre-upgrade/` (die letzten 3 bleiben; ein PostgreSQL-Host braucht `--admin-dsn` in `/etc/olivares/olivares.env` und `pg_dump`; eine Neuinstallation derselben Version braucht keinen). [Aus einem Paket installieren](/de/how-to/install-from-packages/) |
| Binary auf einem Host, systemd (nicht aus einem Paket) | `olivares upgrade`: diese Seite |
| Ein Olivares-AI-Engineer- oder Olivares-AI-Business-Build | Bei einer deb- oder rpm-Installation der Paketmanager, aus dem lizenzierten Paket-Channel, den die Aktivierung verlängert hält ([Auf eine spätere Version aktualisieren](/de/how-to/install-a-license/#auf-eine-spätere-version-aktualisieren)); `olivares upgrade` lehnt dort ab. Bei einer Binary- oder Container-Installation `olivares upgrade --edition engineer` oder `--edition business`, mit einer gültigen Lizenz. Engineer und Business sind ein lizenzierter Build. Ein lizenzierter Build liest ein einfaches `olivares upgrade` genauso: er installiert nie aus dem öffentlichen Kanal, der nur Community enthält, denn der Austausch würde die Edition verlieren. [Eine Lizenz installieren](/de/how-to/install-a-license/) |
| Ein Docker- oder Podman-Container | Ziehen Sie das Image der neuen Version und erstellen Sie den Container auf demselben Datenvolume neu. Ein für Olivares AI Engineer oder Olivares AI Business aktivierter Container lädt den lizenzierten Build der neuen Version in sein Datenvolume (`ota/` im Datenverzeichnis), bevor er Anfragen bedient; solange dieser Build nicht verfügbar ist, führt er den lizenzierten Build aus, den er bereits hat. `olivares upgrade` im Container installiert ebenfalls ein neueres Release in `ota/`, und jeder Start des Image-Binary startet es, solange es neuer ist als das Image oder dieselbe Version anders gebaut ist. Wenn Sie `ota/` entfernen, läuft der Container wieder mit dem Binary seines Images. Was in `ota/` liegt, läuft nur, wenn `ota/` dem Konto der Engine gehört. Die Engine entzieht der Gruppe von `ota/` und anderen den Schreibzugriff darauf; wo das Volume das nicht zulässt oder `ota/` einem anderen Konto gehört, protokolliert jeder Start den Grund und führt das Binary des Images aus, und `olivares upgrade` lehnt das Verzeichnis ab. Führen Sie Befehle im Container mit dem Konto der Engine aus, nicht mit einem anderen. [Docker und Compose](/de/how-to/install-a-license/#docker-und-compose) |
| Kubernetes / Helm (Olivares AI Business) | Setzen Sie das Image der neuen Version (`helm upgrade` oder `spec.image` eines `ControlPlane`) und lassen Sie den Rollout durchlaufen. Eine aktivierte Engine lädt den lizenzierten Build dieser Version in ihr Datenvolume, bevor sie Anfragen bedient ([Erste Schritte auf Kubernetes](/de/tutorials/getting-started/kubernetes/), Abschnitt 6). Dieser Build läuft nur, wenn `ota/` im Volume dem Konto der Engine gehört und das Volume der Engine erlaubt, der Gruppe und anderen den Schreibzugriff darauf zu entziehen; andernfalls protokolliert jeder Start den Grund und führt das Binary des Images aus. Führen Sie `olivares upgrade` nicht in einem Pod aus: Die Bereitstellung ist deklarativ, und der nächste Rollout würde die Änderung rückgängig machen. |

### Wenn der Paketmanager kein neues Release anbietet

Ein Release kann in `packages.olivares.ai` liegen, bevor Ihr Paketmanager es diesem Host anbietet.

| System | Was geschieht | Was Sie ausführen |
|---|---|---|
| Debian, Ubuntu | `apt-get upgrade` führt `olivares` unter `The following packages have been kept back` auf. Das Release braucht ein Paket, das dieser Host noch nicht hat, und `apt-get upgrade` installiert nie ein neues | `sudo apt-get update && sudo apt-get install --only-upgrade olivares`. `sudo apt upgrade` und `sudo apt-get upgrade --with-new-pkgs` nehmen es ebenfalls, zusammen mit den übrigen Updates des Hosts |
| Alpine 3.21, 3.22 | `apk update` behält die Kopie des Index, die es in den letzten Stunden geholt hat, daher findet `apk upgrade` nichts | Als root: `apk update --force-refresh && apk upgrade olivares` |

**Im Auslieferungszustand des Systems installiert sich kein Release von Olivares AI von selbst, auch kein
Sicherheitsrelease.** Wie Sie automatische Updates mit Ihrem Paketmanager einschalten, steht unter
[Automatische Updates](/de/how-to/install-from-packages/#automatische-updates). Das Release wird dann installiert und der Dienst neu gestartet: unter Debian,
Ubuntu, AlmaLinux, Rocky Linux, RHEL und Fedora zwischen 06:00 und 07:00 Uhr, unter openSUSE Leap zwischen
00:00 und 02:00 Uhr und unter Alpine zwischen 02:00 und 04:00 Uhr, sofern Sie keine andere Uhrzeit wählen.

## Vor allem anderen: den Plan lesen

`--check` lädt das Channel-Manifest herunter, verifiziert es, vergleicht es mit der
installierten Version und gibt aus, was geschehen würde. Es wird nichts ausgetauscht.

```sh
olivares upgrade --check
```

Die Ausgabe nennt die installierte und die verfügbare Version sowie eine Statuszeile:
`up to date`, `upgrade available`,
`DOWNGRADE (blocked unless --force-rollback)` oder `UNKNOWN`. Lesen Sie die
Statuszeile, statt die beiden Versionsnummern selbst zu vergleichen.

**`UNKNOWN` bedeutet nicht „wahrscheinlich in Ordnung“.** Die installierte Version
konnte nicht ermittelt werden (etwa bei einem Staging-Verzeichnis für eine andere
Architektur, einem `noexec`-Mount oder einem Build aus dem Quellcode). Sowohl der
Anti-Rollback-Schutz als auch das Mindestversions-Gate treffen Aussagen *über* die
installierte Version und können daher nicht ausgewertet werden. Der Befehl verweigert
den Vorgang, statt zu raten. Geben Sie die bekannte Version an; dann bleiben die
Schutzmechanismen aktiv:

```sh
olivares upgrade --check --current-version <installed-version>
```

## Release-Channels

<!-- BEGIN GENERATED olivares-upgrade-channels: regenerate with `bash scripts/check-guide-docs.sh --write`; do not edit by hand -->

`olivares upgrade` folgt einem Release-**Channel**. Es gibt **4**; sie sind in
`core/release/manifest.go` nach steigender Stabilität deklariert:

| Wert für `--channel` | Deklariert als |
|---|---|
| `nightly` | `release.ChannelNightly` |
| `stable` | `release.ChannelStable` |
| `security` | `release.ChannelSecurity` |
| `lts` | `release.ChannelLTS` |

Ein Wert außerhalb dieser Tabelle wird abgelehnt, bevor etwas heruntergeladen wird
(`release.ValidChannel`).

<!-- END GENERATED olivares-upgrade-channels -->

`stable` ist die allgemein verfügbare Linie und der Standard. `security` enthält
ausschließlich außerplanmäßige Sicherheitskorrekturen. Eine Bereitstellung auf diesem
Channel erhält daher Sicherheits-, aber keine Feature-Releases.

:::caution[`lts` wird validiert, aber nicht veröffentlicht]
Die Tabelle oben wird aus den im Code deklarierten Channel-Konstanten erzeugt und listet
daher jeden von `--channel` akzeptierten Wert, einschließlich `lts`. **Es wird kein
`lts`-Manifest erzeugt oder veröffentlicht**. Eine Bereitstellung auf diesem Channel
fragt den Update-Host daher nach einem nicht vorhandenen Objekt. Security-Support gilt
nur für die Vertragslaufzeit und umfasst keine allgemeinen Backports; es gibt keine
eingefrorene Linie. Ansprüche gelten für die bezahlte Laufzeit, ohne erworbenen Fallback
und ohne unbefristetes Recht. Wählen Sie `stable` oder `security`.
:::

Wählen Sie den Channel, der zu Ihrem Betrieb passt, und bleiben Sie dabei:

```sh
olivares upgrade --channel security
```

Ein Security-Release ist im Manifest entsprechend markiert, und `--check` gibt die
behobenen Advisories aus. Auf dem Security-Channel erhalten Sie diese außerhalb der
GA-Linie. `--channel security` fällt nicht auf `stable` zurück: Wenn die neueste
Version kein eigenes Security-Manifest hat, endet der Befehl mit Exit-Code 1 und
HTTP 404. Verwenden Sie `--channel stable` (den Standard) für allgemeine Releases.

## Upgrade durchführen

```sh
olivares upgrade
```

Auf einer Paketinstallation (deb, rpm, apk, Arch) wird das mit Exit-Code 2 abgelehnt, bevor etwas
heruntergeladen wird: Nutzen Sie den Paketmanager, wie die Tabelle oben zeigt. `--check` zeigt weiterhin den Plan.

Der Befehl führt der Reihe nach folgende Schritte aus:

1. Er **lädt das Channel-Manifest herunter und verifiziert dessen Signatur offline**
   gegen den im Build eingebetteten Ed25519-Release-Schlüssel. Der Trust Anchor ist die
   Signatur, nicht der Transport. Bei einem Build ohne eingebetteten Schlüssel müssen
   Sie mit `--pubkey` einen bereitstellen; es gibt keinen unverifizierten Pfad.
2. Er **verweigert den Rückwärtsgang**. Eine ältere als die laufende Version wird nur
   mit `--force-rollback` installiert; der Override erzeugt einen Audit-Eintrag.
3. Er **bindet das Artefakt an den signierten SHA-256 des Manifests**, bevor die Bytes
   ausgeführt werden. Das Artefakt wird beim Eintreffen in eine Datei neben dem Binary geschrieben, und das neue
   Binary wird aus dieser Datei entpackt; der Speicher, den ein Upgrade braucht, wächst daher nicht
   mit der Größe des Releases. Dieses Verzeichnis braucht Platz für den Download, das neue Binary
   und die Sicherung.
4. Er **prüft den Kandidaten** und tauscht ihn anschließend atomar aus. Dabei bleibt
   ein mit Zeitstempel versehenes Backup des ersetzten Binary erhalten. Läuft das neu
   installierte Binary nicht, stellt der Befehl dieses Backup selbst wieder her.
5. Er **lässt den laufenden Prozess unangetastet**. Der Austausch ändert die Datei auf
   der Platte. Der neue Code übernimmt nach dem Neustart des Dienstes.

Fügen Sie `--yes` hinzu, wenn ein Skript den Vorgang steuert und niemand die
Bestätigungsfrage beantworten kann.

Der automatische Rollback in Schritt 4 prüft `version`, nicht den Dienststart oder die
Datenbankkompatibilität. Er stellt keinen beim nächsten Neustart migrierten Store wieder her.

:::note[Kein Hot-Patching]
Ein Go-Binary wird nicht im laufenden Prozess gepatcht. „Zero Downtime“ bedeutet hier
Graceful Drain und Übergabe oder einen Rolling Restart: niemals einen In-Process-Patch.
Ohne Neustart werden hingegen Daten und Konfiguration live wirksam: Sources,
Connectors, Secrets, Policy und Lizenz.
:::

## Air-Gap-Installationen

Eine Air-Gap-Bereitstellung erreicht niemals einen Update-Host. Übertragen Sie das
Bundle mit einem bereits vertrauenswürdigen Verfahren und installieren Sie es aus der
lokalen Datei. Die Verifikation ist identisch, denn dem Netzwerk wurde nie vertraut.

Offline-Installation erfordert Olivares AI Enterprise. Olivares AI Community prüft ein Bundle mit `--bundle --check`, ohne eine Lizenz zu lesen oder es zu installieren.

```sh
olivares upgrade --bundle ./olivares-release.tar.gz --check
```


## Gestaffelter Rollout und unbeaufsichtigte Prüfungen

Ein Manifest kann eine Kohorte für den gestaffelten Rollout benennen, sodass ein
Release zunächst nur einen Teil der Estate erreicht. Mit `--if-eligible` handelt ein
Node nur dann, wenn er dieser Kohorte angehört; andernfalls geschieht nichts:

```sh
olivares upgrade --if-eligible --yes
```

In dieser Form läuft der eingebaute Timer. Um einen systemd-Timer samt Dienst
auszugeben, der den Befehl innerhalb eines Wartungsfensters aufruft:

```sh
olivares upgrade --install-timer --timer-schedule 'Sun *-*-* 03:00:00'
```

Standardmäßig gibt der Befehl die Units aus; `--timer-dir` schreibt sie in das von
Ihnen angegebene Verzeichnis. Das ist opt-in: Nichts plant sich selbst ein.

Bei einer Paketinstallation verweigert der Befehl das: `/usr/bin/olivares` gehört dem Paketmanager,
daher endet er mit dem Exit-Code 2, schreibt keine Unit und nennt den Weg: den Paketmanager des Hosts, auf der
Olivares-AI-Appliance `systemctl start olivares-appliance-update.service` (lizenzierter Pfad; ohne Lizenz beendet sich der Dienst ohne Aktualisierung, Community aktualisiert mit `sudo dnf upgrade`). Mit `--enterprise --connect` nennt er zusätzlich
`olivares license connect refresh`. Die Prüfung erfolgt über den Pfad; eine Binärdatei, die
`install.sh --bindir /usr/bin` dort abgelegt hat, wird also ebenfalls verweigert.

Die Konsole bietet die schreibgeschützte Hälfte derselben Information:
**Betrieb → Aktualisierungen** (`/updates`) ruft `POST /v1/console/update-check` auf und führt bei
Bedarf eine Prüfung gegen den konfigurierten Channel aus. Eine Air-Gap-Bereitstellung
oder eine ohne konfigurierten Channel antwortet mit `501` und nennt den Grund, statt
zu melden, es gebe kein Update.

## Upgrade verifizieren

```sh
olivares version
olivares upgrade --check
```

`--check` sollte jetzt `up to date` melden. Prüfen Sie anschließend den Dienst
selbst: in der Konsole unter **Zustand** (`/health`) oder über den Readiness-Endpunkt
der Engine aus [Mit Prometheus überwachen](/de/how-to/monitor-with-prometheus/).

## Rollback

Die vorige ausführbare Datei bleibt neben ihrem Ersatz erhalten; der Befehl gibt ihren
Pfad aus. Diese Kopie ist kein Wiederherstellungspunkt für Ihre Daten.

**Ein älteres Binary verweigert eine Core-Schemaversion, die neuer ist als die von ihm
unterstützte**, auch nach additiven Migrationen. Das alte Binary oder Image zurückzuspielen
macht die Schemaerhöhung nicht rückgängig. Ändern Sie weder die Migrationshistorie noch den Schutz.

1. Stoppen Sie alle Engines am Store. Bewahren Sie die aktualisierten Daten, Dienstkonfiguration,
   das TLS-Material und externe Sealer-Schlüssel auf.
2. Stellen Sie mit dem **Binary des vorigen Releases** das DR-Bundle **von vor dem Upgrade**
   wieder her: [Sichern und wiederherstellen](/de/how-to/backup-and-restore/). SQLite: frisches
   Datenverzeichnis oder `dr restore --in-place` mit `--operator` und `--reason`; bewahren Sie
   die automatisch gesicherten Dateien bis zur bestätigten Wiederherstellung auf. PostgreSQL:
   leeres Ziel mit `olivares db init`, dessen `--dsn`, `--owner-dsn` und `--admin-dsn` sowie
   ein frisches Verzeichnis für den wiederhergestellten Signierschlüssel verwenden.
3. Ledger und Audit-Schlüssel müssen erfolgreich verifiziert sein. Richten Sie Datenverzeichnis,
   Volumes und PostgreSQL-DSNs des Dienstes auf den wiederhergestellten Store und die passenden
   Signierschlüssel aus, bevor Sie das vorige Release starten.
4. Melden Sie sich an und prüfen Sie die wiederhergestellten Daten und den Dienstzustand.

Die Wiederherstellung kehrt zum gesicherten Zeitpunkt zurück. Spätere Schreibvorgänge fehlen;
bewahren Sie den aktualisierten Store zum Abgleich auf. Ohne das Bundle und seine Passphrase
oder seinen KEK ersetzt die ausführbare Datei keine Wiederherstellung.

`--force-rollback` erlaubt die Installation eines älteren Binary und protokolliert den Override
im Audit-Log. Es umgeht weder die Core-Schemaprüfung noch das Mindestversions-Gate und stellt
keine Daten wieder her. Unterhalb der Mindestversion ist ein Zwischenrelease erforderlich.

### Wiederherstellung vor dem Produktionsupgrade testen

Verwenden Sie ein temporäres SQLite-Datenverzeichnis sowie die verifizierten Binaries des
vorigen Releases und des Kandidaten. Starten Sie das vorige Release, schließen Sie das
Setup ab, melden Sie sich an und stoppen Sie es. Setzen Sie `PREVIOUS` und `CANDIDATE` auf
diese ausführbaren Pfade; setzen Sie `DATA`, `RESTORED`, `BUNDLE` und `PASSPHRASE` auf
temporäre Pfade, wobei `RESTORED` zunächst nicht existiert und die Datei mit der privaten
Passphrase außerhalb beider Datenverzeichnisse liegt. Erstellen und verifizieren Sie das
Backup **mit dem vorigen Release**:

```sh
"$PREVIOUS" dr backup --engine sqlite --data-dir "$DATA" --out "$BUNDLE" --passphrase-file "$PASSPHRASE"
"$PREVIOUS" dr verify --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

Starten Sie den Kandidaten auf `DATA`, melden Sie sich an und stoppen Sie ihn. Starten Sie
das vorige Release auf demselben Verzeichnis: Wenn das Core-Schema über seine Obergrenze
hinaus erhöht wurde, muss es sich mit einem Exit-Code ungleich null und
`core schema version newer than this binary supports: database=… binary=…` beenden.
Stellen Sie anschließend das gesicherte Bundle mit dem vorigen Release wieder her:

```sh
"$PREVIOUS" dr restore --engine sqlite --data-dir "$RESTORED" --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

Verlangen Sie Exit-Code null und eine erfolgreiche Ledger-Verifikation; starten Sie das
vorige Release auf `RESTORED`, melden Sie sich mit dem ursprünglichen Konto an und prüfen
Sie den ursprünglichen Audit-Public-Key sowie die gesicherten Daten. Ein fehlgeschlagener
Restore oder eine fehlgeschlagene Anmeldung ist ein fehlgeschlagener Wiederherstellungstest.
Damit prüfen Sie die Wiederherstellung aus einem vor dem Upgrade erstellten Bundle, statt
nur nachzuweisen, dass ein Binary `version` ausführen kann.

## Wenn etwas schiefgeht

| Symptom | Bedeutung | Maßnahme |
|---|---|---|
| `--check` gibt `UNKNOWN` aus | Die installierte Version konnte nicht ermittelt werden, daher ist keine Aussage über die Reihenfolge möglich | Übergeben Sie mit `--current-version` die bekanntermaßen installierte Version |
| `min_ver` meldet eine zu alte Version | Das Release verweigert die direkte Installation über Ihrer Version | Aktualisieren Sie zuerst auf das genannte Zwischenrelease |
| Die installierte Datei besteht die `version`-Prüfung nach dem Austausch nicht | Die Prüfung der ausführbaren Datei ist fehlgeschlagen | Der Befehl stellt die gesicherte Datei wieder her; prüfen Sie die Logs |
| Dienststart nach dem Neustart fehlgeschlagen oder Core-Schema zu neu für das alte Binary | Das liegt außerhalb der Prüfung der ausführbaren Datei | Dienst stoppen und gemäß Rollback das DR-Bundle von vor dem Upgrade wiederherstellen |
| `--install-timer` löst aus, aber nichts geschieht | Der Node gehört nicht zur Kohorte des gestaffelten Rollouts | Mit `--if-eligible` ist das erwartet; die Kohorte wird im Verlauf des Rollouts erweitert |
| "another olivares upgrade is already installing", exit **5** | Je Binary kann nur ein Upgrade laufen. Die Sperre gilt für die gesamte Download-und-Austausch-Sequenz | Warten Sie auf den laufenden Vorgang und starten Sie erneut. Läuft nichts mehr, hat der Kernel die Sperre bereits freigegeben; starten Sie jetzt erneut |
| "it CHANGED while this upgrade was downloading" | Nach der Planung hat etwas anderes das Binary ersetzt: Paketmanager, Image-Rollout oder Konfigurationsverwaltung | Starten Sie erneut: Die Schutzmechanismen werden gegen die tatsächlich installierte Datei neu ausgewertet. Wiederholt sich das, verwalten zwei Systeme dasselbe Binary |

**Ein Upgrade-Agent pro Binary.** `olivares upgrade` hält während der gesamten
Prepare-Download-Swap-Sequenz eine exklusive Sperre auf dem Ziel. Ein zweiter Lauf
beendet sich daher mit `5`, statt zu installieren. Installieren Sie **einen** Timer
und ändern Sie darin `--channel`, statt je Channel einen Timer zu betreiben: Zwei
Installationen, die in derselben Sekunde endeten, konnten früher das Rollback-Backup
der jeweils anderen überschreiben; der automatische Rollback des Verlierers stellte
dann das *andere* Binary wieder her und meldete Erfolg. Unmittelbar vor dem Austausch
liest der Befehl außerdem die Bytes des Ziels erneut und verweigert den Vorgang, wenn
sie nicht der eingeplanten Datei entsprechen. Anti-Rollback- und
Mindestversionsurteile beziehen sich auf eine konkrete installierte Datei.
Ein Lauf, der vor seinem Ende abbrach (beendet oder Stromausfall), hält nichts mehr: Der Kernel
hat seine Sperre mit ihm freigegeben, und der nächste Lauf sagt das in einer Zeile und entfernt
die Dateien, die er neben dem Binary hinterlassen hat.

Für alles Weitere ist [Fehlerbehebung](/de/how-to/troubleshooting/) der allgemeine
Einstieg; die Konsole zeigt unter **Protokolle** (`/logs`) den eigenen Log-Stream der Engine.
