---
title: "Olivares AI in Ihrem Netzwerk installieren"
description: >-
  Installieren Sie Olivares AI auf einem Rechner Ihres Netzwerks, öffnen Sie es
  von einem zweiten Rechner unter https://<name>:8443 ohne Browserwarnung,
  vertrauen Sie der eigenen Zertifizierungsstelle des Servers und legen Sie den
  ersten Administrator an.
---

Diese Seite richtet sich an die Person in der IT, die den Server installiert. Sie
gilt für jede Edition. Am Ende öffnen die Mitarbeitenden Ihres Netzwerks den
Server von ihren eigenen Computern aus, und der erste Administrator existiert.

Sie benötigen einen Rechner, der dauerhaft läuft (den Server), einen zweiten
Rechner mit Browser, einen Namen, unter dem der zweite Rechner den Server
erreicht, und das Recht, auf dem zweiten Rechner ein Zertifikat zu installieren.
Der TCP-Port 8443 des Servers muss vom zweiten Rechner aus erreichbar sein. Die Pakete öffnen nichts in einer Host-Firewall (Schritt 2).

## 1. Den Namen wählen, den die Leute eingeben

Ein Browser akzeptiert das Zertifikat des Servers nur für einen Namen, den das
Zertifikat trägt. Ohne deklarierte Adresse nennt das Zertifikat `localhost`, den
Hostnamen des Rechners, `<Hostname>.local`, wenn der Hostname keinen Punkt
enthält, und jede LAN-Adresse des Rechners. Mit einer deklarierten Adresse nennt
es `localhost`, die Loopback-Adressen und genau diesen einen Namen oder diese
eine IP-Adresse.

Wenn die Leute den Hostnamen oder die IP-Adresse eingeben, müssen Sie nichts festlegen, mit einer Ausnahme: Ein Firmenzertifikat, das Sie unter **Einstellungen**, **Zertifikat** hochladen (Schritt 3), setzt voraus, dass die Adresse des Servers vorher festgelegt ist; bis dahin lehnt die Konsole den Upload mit «The certificate has no server address to name yet» ab. Legen Sie die Adresse wie unten fest oder speichern Sie sie vor dem Upload unter **Einstellungen**, **Serveradresse**. Wenn sie einen anderen Namen eingeben, zum Beispiel `ai.example.lan`,
deklarieren Sie ihn vor dem ersten Start mit
`OLIVARES_PUBLIC_URL=https://ai.example.lan:8443`. Bei einem Paket tragen Sie die
Zeile in `/etc/olivares/olivares.env` ein. Bei einem Container übergeben Sie sie
mit `-e`: In einem Container trägt keine Schnittstelle die veröffentlichte
Adresse, daher übernimmt das Zertifikat den Namen nur aus dieser Einstellung. Der
Name muss vom zweiten Rechner aus auf den Server auflösen. Passkeys benötigen
einen Namen mit Punkt, keine IP-Adresse.

Den Server können Sie später noch unter **Einstellungen**, **Serveradresse**
benennen. Die Konsole fragt zuerst «Save and restart?»: Das Speichern beendet offene Sitzungen und startet den Server neu. Deckt die Zertifizierungsstelle
des Servers den neuen Namen nicht ab, erstellt der Server eine neue, und jedes
Gerät muss ihr erneut vertrauen. Wählen Sie den Namen daher jetzt.

## 2. Auf dem Server installieren

Installieren Sie aus dem signierten Paket-Repository (`https://packages.olivares.ai`,
OpenPGP-Fingerabdruck `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`):

```sh
# AlmaLinux / RHEL / Rocky Linux / Fedora (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

In einer POSIX-Shell ausführen (`bash`, `sh` oder `zsh`; nicht `fish`).

Für andere Systeme siehe [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md). Eine neue `.deb`- oder `.rpm`-Installation auf einem laufenden systemd-Host startet den Dienst selbst und gibt die Adresse aus, die Sie öffnen, den SHA-256 der Zertifizierungsstelle des Servers und den Befehl unten; die anderen Pakete starten nichts und geben den Startbefehl aus. Der Dienst lauscht auf allen Schnittstellen: Port 8443 für Konsole und API und Port 8444 für den gRPC-Listener, den Collector nutzen. Browser brauchen nur 8443.

Stellen Sie auf einem Host mit dem Paket sicher, dass der Dienst läuft (`systemctl status olivares`; hat das Paket ihn nicht gestartet, `sudo systemctl enable --now olivares`), und erzeugen Sie das einmalige Einrichtungs-Token als root auf Ihrem Terminal (das Journal, das auch andere Konten als root lesen können, zeigt es nie):

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

Beim Container aus der [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) lesen Sie dasselbe Startfenster mit
`docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'`.

Das Startfenster zeigt die Konsolenadresse, das einmalige Setup-Token sowie die
SHA-256- und SHA-1-Fingerabdrücke der eigenen Zertifizierungsstelle des Servers.
Bewahren Sie das Startfenster für Schritt 3 auf. Das Token wird einmal angezeigt,
und der Server speichert nur einen Hash davon.

Läuft auf dem Server firewalld oder ufw, öffnen Sie die Ports für die anderen Rechner. Unter firewalld liefern die Pakete `.deb` und `.rpm` einen Dienst namens `olivares`: `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`. Unter ufw liefert das `.deb` ein Profil: `sudo ufw allow 'Olivares AI'`. Die Installationsmeldung gibt den passenden Befehl aus, wenn die Firewall keinen der beiden Ports zulässt, und `sudo olivares doctor` warnt davor (Prüfung `host-firewall`).

## 3. Der Zertifizierungsstelle des Servers vom zweiten Rechner aus vertrauen

Beim ersten Start erstellt der Server seine eigene Zertifizierungsstelle mit dem
Namen `Olivares AI local CA` und signiert sein Zertifikat damit. Der zweite
Rechner kennt diese Stelle nicht, deshalb warnt sein Browser. Klicken Sie die
Warnung nicht weg. Laden Sie stattdessen die Datei der Zertifizierungsstelle
herunter. Sie ist öffentlich und erfordert keine Anmeldung:

```sh
curl --insecure --output olivares-ca.crt https://<name>:8443/v1/server/ca.crt
```

`--insecure` ist nur deshalb vertretbar, weil der nächste Befehl die Datei prüft:

```sh
openssl x509 -in olivares-ca.crt -noout -fingerprint -sha256
```

Das Ergebnis muss der SHA-256-Zeile des Startfensters entsprechen. Windows zeigt
beim Öffnen der Datei nur den SHA-1-Fingerabdruck; vergleichen Sie ihn mit der
SHA-1-Zeile. Weichen die Werte ab, brechen Sie ab. Installieren Sie die Datei
dann als vertrauenswürdige Zertifizierungsstelle:

| System | Befehl |
| --- | --- |
| Windows, Administrator-Terminal | `certutil -addstore -f Root olivares-ca.crt` |
| macOS | `sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain olivares-ca.crt` |
| Debian, Ubuntu | `sudo cp olivares-ca.crt /usr/local/share/ca-certificates/ && sudo update-ca-certificates` |
| Fedora, AlmaLinux | `sudo cp olivares-ca.crt /etc/pki/ca-trust/source/anchors/ && sudo update-ca-trust` |
| Chrome, Chromium unter Linux (als jede Person; Paket libnss3-tools oder nss-tools) | `certutil -d sql:$HOME/.pki/nssdb -A -t C,, -n 'Olivares AI' -i olivares-ca.crt` |

Firefox führt eine eigene Liste von Zertifizierungsstellen: Öffnen Sie unter
**Einstellungen**, **Datenschutz & Sicherheit**, **Verbindungs- und
Softwaresicherheit** die **Erweiterten Einstellungen**, wählen Sie **Zertifikate
verwalten**, dann **Zertifizierungsstellen**, **Importieren** und die Datei. Der
Importdialog zeigt den Fingerabdruck nicht: Klicken Sie auf **Ansehen**, um den
SHA-256-Fingerabdruck des Zertifikats zu sehen und zu vergleichen, schließen Sie
diese Seite und wählen Sie **Dieser CA vertrauen, um Websites zu
identifizieren**. Die Konsolenseite `/trust` listet die Schritte für
jedes System auf, auch für Android und iPhone. Ein Unternehmen kann dieselbe
Datei per Gruppenrichtlinie oder Geräteverwaltungsprofil auf jedem Computer
installieren. Schließen Sie den Browser und öffnen Sie ihn erneut.

Vertrauen Ihre Geräte bereits der Zertifizierungsstelle eines Zertifikats, das
Sie bereitstellen (`--tls-cert` und `--tls-key` oder ein Upload unter
**Einstellungen**, **Zertifikat**), hat der Server keine eigene Zertifizierungsstelle,
und `/trust` meldet, dass nichts zu installieren ist. Überspringen Sie dann
diesen Schritt.  Ein Upload setzt voraus, dass die Serveradresse vorher gespeichert ist (Schritt 1) und die zusätzliche Prüfung für administrative Aktionen eingeschaltet ist; die Kette muss bis zu einer Zertifizierungsstelle reichen, ergänzen Sie also die Zwischenzertifikate und das Stammzertifikat der Firma, wenn es nicht öffentlich ist.

## 4. Den ersten Administrator anlegen

Öffnen Sie vom zweiten Rechner aus `https://<name>:8443`. Es erscheint keine
Browserwarnung. Geben Sie das Setup-Token, eine E-Mail-Adresse und ein Passwort
mit mindestens 8 Zeichen ein. Der erste Administrator wird Eigentümer der ersten
Organisation. Die Konsole meldet den Administrator an. Ein Schritt namens **Die
Adresse absichern** bietet dann den Zertifikatsdownload erneut an und, bei einem
einfachen Namen oder einer IP-Adresse, einen Link zum Benennen des Servers.
Wählen Sie **Weiter**, um **Sitzungen** zu öffnen.

Ist das Token verloren und existiert noch kein Administrator, löschen Sie
`setup.token` im Datenverzeichnis (bei einem Paket `/var/lib/olivares`) und
starten Sie den Server neu. Er gibt ein neues Token aus. Das Token öffnet nur die
erste Einrichtung.

## 5. Passkeys per Name oder SSH-Tunnel verwenden

Passkeys benötigen einen Namen und ein gültiges, vertrauenswürdiges Zertifikat,
keine IP-Adresse. Öffnen Sie die Konsole unter dem Namen aus Schritt 1 und
vertrauen Sie der Zertifizierungsstelle wie in Schritt 3. Die administrative
Bestätigung kann einen Passkey verlangen; dann verlangt ihn auch die Admin-Shell
in Business, ebenso wenn Ihr Konto einen Passkey hat. Sonst öffnen Sie die
Admin-Shell mit Ihrem Passwort und einem Code aus einer Authenticator-App, auch
unter einer IP-Adresse. Eine PIV-Karte ersetzt beides.

Ein SSH-Tunnel funktioniert nur ohne deklarierte Konsolenadresse und ohne
`OLIVARES_WEBAUTHN_RPID` und `OLIVARES_WEBAUTHN_ORIGINS`. Lassen Sie auf Ihrem
Computer diesen Befehl laufen (ersetzen Sie den letzten Port durch den
Serverport, bei Containern durch den veröffentlichten Hostport):

```sh
ssh -L 8443:127.0.0.1:8443 <you>@<server>
```

Öffnen Sie `https://localhost:8443`. Das Serverzertifikat nennt immer `localhost`.
Laden Sie die Zertifizierungsstelle durch den Tunnel herunter:
`curl --insecure --output olivares-ca.crt https://localhost:8443/v1/server/ca.crt`.
Prüfen und installieren Sie sie wie in Schritt 3; öffnen Sie die Konsole ohne
Zertifikatswarnung. Registrieren Sie den Passkey unter den Anmeldeeinstellungen.
Ein bei `localhost` registrierter Passkey gilt dort, ein beim Servernamen
registrierter nur beim Namen.

Explizite WebAuthn-Einstellungen haben Vorrang: verwenden Sie einen Ursprung aus
`OLIVARES_WEBAUTHN_ORIGINS` mit gültigem, vertrauenswürdigem Zertifikat. Für den
Tunnel beide Einstellungen löschen und neu starten. Ohne diese Einstellungen
bindet eine deklarierte Adresse (`OLIVARES_PUBLIC_URL`, `--public-url` oder die
Serveradresse in den Einstellungen) Passkeys an diese Adresse: verwenden Sie den
Namen statt des Tunnels. Eine deklarierte IP erlaubt nirgends Passkeys; deklarieren
Sie einen Namen oder löschen Sie die Adresse vor der Tunnelnutzung.

Verwenden Sie weder `sslip.io` noch `nip.io`: solche öffentlichen DNS-Dienste
übermitteln die Serveradresse an öffentliche Resolver. Nutzen Sie einen eigenen
Netzwerknamen oder den Tunnel.

## 6. Ein öffentliches Zertifikat per ACME beziehen lassen

Liegt der Name des Servers in einer öffentlichen DNS-Zone, kann der Server ein
Zertifikat bei einer ACME-Zertifizierungsstelle beziehen (Let's Encrypt, sofern
Sie keine andere angeben) und es 30 Tage vor Ablauf erneuern. Den Namen weist er
mit einem TXT-Eintrag nach, den Ihr DNS-Anbieter veröffentlicht; der Server
braucht daher keinen öffentlichen Port. Wählen Sie unter **Einstellungen**,
**Serveradresse**, **Zertifikat** den DNS-Anbieter und füllen Sie die Felder aus,
die er verlangt. Im Terminal listet `olivares certificate acme show` die Anbieter
und ihre Felder auf, und `olivares certificate acme set` speichert sie. Die
Zugangsdaten liegen im versiegelten Speicher und werden nie wieder angezeigt.
Eine Änderung verlangt die zusätzliche Prüfung für Administratoren.

Jeder Knoten hat eigene Zugangsdaten für den Anbieter, sodass zwei Server mit
derselben Datenbank die Daten des anderen weder lesen noch löschen. Ein einzelnes
Cloudflare-Token, das für die ganze Installation gespeichert ist, bleibt
erhalten: Ein Knoten ohne eigene Zugangsdaten liest es weiterhin, und das
Entfernen der Einstellungen eines Knotens löscht es nicht. `olivares certificate
acme show` nennt dieses Token, wann es gespeichert wurde und welche Knoten es
bekanntermaßen lesen. Geben Sie jedem Knoten mit `olivares certificate acme set`
eigene Zugangsdaten; ein Knoten mit eigenen Zugangsdaten liest das gemeinsame
Token nie wieder. Danach listet `olivares certificate acme retire-legacy-token`
die Knoten auf, die es noch lesen, und derselbe Befehl mit `--yes` löscht es für
alle Knoten. Die Stilllegung wird protokolliert. Ein Knoten, der offline war,
kann in der Liste fehlen; stellen Sie deshalb zuerst alle Knoten um.

## Weiter

- [Ihre erste Stunde](/de/how-to/first-hour/): ein Werkzeug anmelden, eine
  Sitzung in einem Ordner starten, eine Aktion genehmigen, anhalten und
  fortsetzen.
- [Der Server, für Systemadministratoren](/de/explanation/the-server-for-the-sysadmin/):
  was der Server enthält, wer ihn erreicht, Sicherung und Aktualisierung.
- [Sichern und wiederherstellen](/de/how-to/backup-and-restore/).
