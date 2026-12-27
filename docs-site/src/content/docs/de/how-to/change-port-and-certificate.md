---
title: "Port und Zertifikat ändern"
description: >-
  Verlegen Sie die Konsole von Port 8443 auf 443 oder einen anderen Port,
  liefern Sie das Zertifikat Ihres Unternehmens aus (ein Name, ein Platzhalter
  oder eine Let's-Encrypt-Kette) oder kehren Sie zum eigenen des Servers
  zurück, stellen Sie nginx davor und kommen Sie vom Server aus zurück, wenn die
  Konsole nicht mehr erreichbar ist.
---

Standardmäßig lauscht der Server auf **Port 8443** und liefert ein Zertifikat
**seiner eigenen Zertifizierungsstelle** aus, der jedes Gerät einmal über die
Seite `/trust` des Servers vertraut. Sie können beides einzeln ändern: Ein
neuer Port behält das Zertifikat, ein neues Zertifikat behält den Port.

Beide Änderungen erfordern Systemadministration und setzen voraus, dass
**Einstellungen › Anmeldung › Zusätzliche Prüfung für administrative Aktionen**
zuvor auf einen Authentifikator-Code oder einen Passkey gestellt ist; ohne diese
Einstellung lehnt der Server die Änderung ab. Melden Sie sich vor den
CLI-Befehlen unten mit `olivares login` an. Jede Änderung wird im
Audit-Protokoll festgehalten.

## Den Port ändern

**In der Konsole:** Einstellungen › Serveradresse › Port. Geben Sie den Port
ein, zum Beispiel `443`, wählen Sie **Speichern und neu starten** und
bestätigen Sie. Der Server prüft zuerst, ob er dort lauschen kann. Dann
speichert er den Port und startet neu. Die Konsole wartet, bis der Server unter
der neuen Adresse antwortet, und öffnet dort dieselbe Seite.

**Über die CLI:**

```sh
olivares port show
olivares port set 443
olivares port set 0     # back to the deployment's port, 8443 by default
```

Der Port wird mit den Einstellungen des Servers gespeichert. Er übersteht einen
Neustart und ein Upgrade, und Sie bearbeiten weder eine Unit-Datei noch eine
Umgebungsdatei. Haben Sie eine Serveradresse auf dem alten Port gespeichert,
zum Beispiel `https://ai.example.lan:8443`, wechselt sie auf den neuen Port.
Ebenso der Name des Zertifikats, der Ursprung der Passkeys und die
Einladungslinks. Passkeys, die vor der Änderung angelegt wurden, funktionieren
weiter, denn ein Passkey gehört zum Namen des Servers, nicht zu seinem Port.
`olivares port set` verschiebt auch die gespeicherte Anmeldung der CLI selbst.
Auf dem Server lesen `olivares readyz` und `olivares doctor` den neuen Port aus
dem eigenen Eintrag des Servers.

Der Server lehnt einen Port ab, auf dem er nicht lauschen kann, und behält
seinen bisherigen:

| Sie haben eingegeben | Der Server meldet |
|---|---|
| `70000`, `abc` | Die Konsole akzeptiert Ports von 1 bis 65535. |
| `0` | Die Konsole kann den Wert null nicht speichern. Der CLI-Befehl `olivares port set 0` oder `PUT /v1/server/port` mit `{"port": 0}` stellt den Port der Bereitstellung wieder her. |
| einen Port, den ein anderes Programm nutzt, oder 8444 (sein eigener gRPC-Port) | belegt |
| einen Port unter 1024 auf einer Installation, die das nicht erlaubt | nicht erlaubt (siehe unten) |

Kann ein späterer Start den gespeicherten Port nicht nutzen, etwa weil ein
anderes Programm ihn belegt hat, während der Server gestoppt war, lauscht der
Server stattdessen auf 8443. Einstellungen › Serveradresse nennt dann den
Grund.

`--listen` bestimmt weiterhin die Schnittstelle. Übergibt Ihre Bereitstellung
ein `--listen` mit einem anderen Port als 8443, zum Beispiel
`OLIVARES_EXTRA_ARGS="--listen=:9443"`, gilt dieser Port: Konsole und CLI sagen
das und ändern nichts. Entfernen Sie ihn aus `/etc/olivares/olivares.env`, um
den Port über die Konsole zu verwalten.

## Ports unter 1024, je nach Installation

Ports unter 1024, darunter 443, brauchen eine Berechtigung, die die Engine je
nach Installation hat oder nicht:

- **deb und rpm:** Die Service-Unit gibt allein der Engine die Berechtigung,
  sie zu belegen (`CAP_NET_BIND_SERVICE`); nichts, was die Engine startet,
  erbt sie. `olivares port set 443` funktioniert.
- **OpenRC (Alpine):** Der Dienst hat diese Berechtigung nicht, daher lehnt der
  Server einen Port unter 1024 ab. Verwenden Sie einen Port ab 1024 oder einen
  Reverse Proxy.
- **Container:** Der Server lauscht im Container weiter auf 8443; erreicht wird
  er über den Port, den der Container veröffentlicht. Ändern Sie die
  Zuordnung, zum Beispiel `docker run -p 443:8443` oder `"443:8443"` unter
  `ports:` in Compose, und setzen Sie `OLIVARES_PUBLIC_URL=https://<name>`.
  Konsole und `olivares port set` sagen das und ändern nichts. Siehe
  [Mit Docker bereitstellen](/de/how-to/docker-deployment/).
- **Das Image von Olivares AI Server:** Die Konsole bleibt auf 8443, und Port 443 erreicht sie
  bereits über die Umleitung der Firewall. Der Port lässt sich dort noch nicht
  ändern.

## Das Zertifikat ändern

**In der Konsole:** Einstellungen › Serveradresse › Zertifikat › Hochladen.
Geben Sie die Zertifikatskette und ihren privaten Schlüssel an, beide als PEM.
**Über die CLI:**

```sh
olivares certificate show
olivares certificate upload --cert chain.pem --key server-key.pem
olivares certificate revert --yes
```

Der Server prüft, ob der Schlüssel passt und stark genug ist, ob das
Zertifikat jetzt gültig ist und die Serveradresse nennt und ob die Kette zu
einer Zertifizierungsstelle führt. Dann liefert er es ohne Neustart aus. Eine
fehlgeschlagene Prüfung ändert nichts.

- **Ein Name:** ein Zertifikat für `ai.example.lan`, wenn die Serveradresse
  `https://ai.example.lan` ist.
- **Ein Platzhalter:** ein Zertifikat für `*.example.lan` deckt
  `https://ai.example.lan` ab.
- **Let's Encrypt oder eine andere öffentliche Stelle:** Laden Sie
  `fullchain.pem` (zuerst das Serverzertifikat, dann die
  Zwischenzertifikate) und `privkey.pem` hoch. Bei einer Erneuerung laden Sie
  das neue Paar genauso hoch.

**Zurücksetzen** legt das hochgeladene Paar beiseite und liefert wieder die
eigene Zertifizierungsstelle des Servers aus, ohne Neustart. Geräte, die nur
der Stelle Ihres Unternehmens vertrauen, warnen, bis sie der des Servers über
`/trust` vertrauen.

## Den Server sein Zertifikat selbst erneuern lassen

Wenn Ihr DNS-Anbieter vom Server unterstützt wird, kann der Server für seine
eigene Adresse ein Zertifikat von Let's Encrypt (oder einer anderen ACME-Stelle)
beziehen und es 30 Tage vor Ablauf erneuern. Den Namen weist er mit einem
TXT-Eintrag nach, den Ihr DNS-Anbieter veröffentlicht; ein öffentlicher Port ist
nicht nötig. Unterstützt wird heute Cloudflare, mit einem API-Token, das die
DNS-Einträge Ihrer Zone ändern darf.

Speichern Sie vorher die Serveradresse, die die Leute eingeben, als
`https`-Namen unter Einstellungen › Serveradresse. Das Zertifikat muss diese
Adresse nennen. Ein Betrieb, der sein Paar selbst mit `--tls-cert` und
`--tls-key` festlegt, behält es: Ändern Sie es dort.

**In der Konsole:** Einstellungen › Serveradresse › Ein Zertifikat, das der
Server selbst erneuert. Geben Sie die Kontaktadresse, den DNS-Anbieter und sein
Token an und wählen Sie **Speichern und Zertifikat beziehen**. Das Token ist ein
Passwortfeld und wird nie wieder angezeigt. **Über die CLI:**

```sh
olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt
olivares certificate acme show
olivares certificate acme remove --yes
```

`--token-file -` liest das Token von der Standardeingabe. Es ist nie ein
Argument des Befehls. `--directory` nennt die `https`-Adresse einer anderen
ACME-Stelle; ohne sie verwendet der Server Let's Encrypt. Ohne `--token-file`
bleibt das zuvor gespeicherte Token erhalten.

- Das Speichern braucht Systemadministration und die zusätzliche Prüfung für
  administrative Aktionen (Einstellungen › Anmeldung). Das Token geht
  in den versiegelten Geheimnisspeicher und wird nie ausgegeben, protokolliert
  oder auditiert.
- Das Speichern bezieht sofort ein Zertifikat. Der Server liefert das neue erst
  aus, wenn die Stelle es ausgestellt hat und der Server es geprüft hat. `olivares certificate acme show` sagt, wie der
  letzte Versuch verlief.
- Jeden Tag prüft der Server, ob das ausgelieferte Zertifikat fällig ist, und
  erneuert es 30 Tage vor Ablauf. Jede Ausstellung steht im Systemprotokoll.
- **Nicht mehr erneuern** (oder `acme remove --yes`) vergisst die Einstellungen
  und das Token. Das jetzt ausgelieferte Zertifikat bleibt bis zum Ablauf.
  `olivares certificate revert --yes` liefert wieder die eigene Stelle des
  Servers aus.

## Hinter einem Reverse Proxy

Die TLS-Ports unterstützen HTTP/2. Das älteste geprüfte Paket ist nginx 1.22.1 unter Debian 12. Dieselbe Datei besteht auch `nginx -t` mit nginx 1.24.0 unter Ubuntu 24.04.

[`deploy/reverse-proxy/nginx.conf`](https://github.com/olivaresai/olivares/blob/main/deploy/reverse-proxy/nginx.conf)
ist ein vollständiges Beispiel: nginx beendet TLS auf 443 mit Ihrem Zertifikat
und reicht jede Anfrage an den Server auf `127.0.0.1:8443` weiter. Die Tests
des Servers senden genau die Header, die diese Datei setzt. Auf dem Server:

1. Halten Sie ihn auf seiner eigenen Maschine: `OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444"`.
2. Speichern Sie die Serveradresse, die Menschen eingeben, **ohne Port**:
   `https://olivares.example.com`, unter Einstellungen › Serveradresse oder als
   `OLIVARES_PUBLIC_URL`. Passkeys werden genau unter dieser Adresse angelegt
   und verwendet.
3. Setzen Sie `OLIVARES_LOGIN_TRUSTED_PROXIES=127.0.0.1/32`. Der Server
   akzeptiert `X-Forwarded-Host`, `X-Forwarded-Proto` und `X-Forwarded-For`
   bei Verbindungen von dieser Quelladresse. Das gilt auch für andere lokale
   Prozesse mit Zugriff auf denselben Loopback-Port. Aktivieren Sie die
   Einstellung auf einem gemeinsam genutzten Host nur, wenn Netzisolation
   oder Zugriffsregeln Verbindungen zu diesem Port ausschließlich nginx erlauben.

Meldet die Anmeldung, dass dieser Server dem Reverse Proxy nicht vertraut, nennt das Log des
Servers die Adresse, von der sich der Proxy verbindet. Fügen Sie sie zu
`OLIVARES_LOGIN_TRUSTED_PROXIES` hinzu und starten Sie den Server neu.

Ein Proxy in einem Container kann sich auch mit unverschlüsseltem HTTP mit dem Server verbinden:
siehe [Der Proxy läuft in einem Container](/de/how-to/docker-deployment/#der-proxy-läuft-in-einem-container).

Ändern Sie den Port des Servers nicht, wenn ein Proxy davor steht: Ändern Sie
den Proxy.

## Wenn die Konsole nicht mehr erreichbar ist

Stoppen Sie auf dem Server die Engine, führen Sie die Reparatur aus und
starten Sie die Engine wieder:

```sh
sudo systemctl stop olivares
sudo -u olivares olivares admin address --data-dir /var/lib/olivares --actor "$USER" --reason "read the address"
sudo -u olivares olivares admin address --data-dir /var/lib/olivares \
  --port 0 --actor "$USER" --reason "console unreachable" --yes
sudo -u olivares olivares admin address --data-dir /var/lib/olivares \
  --revert-certificate --actor "$USER" --reason "wrong certificate" --yes
sudo systemctl start olivares
```

Ohne Option zeigt der Befehl die Adresse, die der letzte Start ausgeliefert
hat, sowie den gespeicherten Port und die gespeicherte Adresse. `--port 0`
kehrt zum Port der Bereitstellung zurück, `--revert-certificate` liefert
wieder die eigene Zertifizierungsstelle des Servers aus. Jede Reparatur wird
mit dem angegebenen `--actor` und `--reason` protokolliert.
