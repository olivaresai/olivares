---
title: "Der Server, für Systemadministratoren"
description: >-
  Was der Olivares-AI-Server enthält und wo er es ablegt, wie sein Secret-Speicher
  versiegelt ist und wie man den Schlüssel wechselt, wer den Server erreicht, was
  geschieht, wenn eine Person geht, was das Netzwerk entscheidet und wie man ihn
  beobachtet, sichert, wiederherstellt und aktualisiert.
---

Diese Seite richtet sich an die Person, die den Server installiert und betreut. Sie
beschreibt, was der Server speichert, wo, und wer ihn erreichen kann. Jede
Fähigkeit nennt ihre Edition: Olivares AI Community, Olivares AI Engineer oder
Olivares AI Business. Der Speicher, seine Versiegelung, der Schlüsselwechsel,
Sicherung, Wiederherstellung und Aktualisierung gehören zu jeder Edition.

## Was der Server enthält und wo

Das Datenverzeichnis enthält alles, was der Server speichert. Ein Paket verwendet
`/var/lib/olivares`. Das Container-Image verwendet ein Volume unter demselben
Pfad. Eine Binärdatei, die ohne `--data-dir` läuft, verwendet `$OLIVARES_DATA_DIR`. Ist
diese Variable nicht gesetzt, verwendet sie `./olivares-data`, wenn dort bereits
eine Installation liegt (der frühere Standard), sonst `$XDG_DATA_HOME/olivares`,
sonst `~/.local/share/olivares`. Bei einem Paket
stehen die Diensteinstellungen in `/etc/olivares/olivares.env`.

| Im Datenverzeichnis | Was es ist |
| --- | --- |
| `olivares.db` | Der Speicher: Personen, Organisationen, Einstellungen, Sitzungsdatensätze, der Secret-Speicher und das Audit-Protokoll. Mit `--engine postgres` ist der Speicher die PostgreSQL-Datenbank, und die folgenden Dateien bleiben hier. |
| `audit-signing.key` und die übrigen `*-signing.key`-Dateien | Die Signaturschlüssel des Servers. |
| `secret-store.key`, `totp-seed.key`, `sso-secret.key`, `eventing-secret.key` | Die Schlüssel, die Anbieterschlüssel und Secrets, Authenticator-Seeds, Single-Sign-on-Secrets und Ereignis-Secrets versiegeln. Der Server lehnt eine Schlüsseldatei ab, die andere Benutzer lesen können. |
| `tls.crt`, `tls.key`, `tls.crt.ca`, `tls.key.ca` | Das Zertifikat des Servers und seine eigene Zertifizierungsstelle. |
| `setup.token` | Der Hash des einmaligen Setup-Tokens. Er wird entfernt, sobald der erste Administrator existiert. |
| `accounts/`, `tool-logins/`, `profile-homes/` | Die Home-Verzeichnisse und Anmeldungen der KI-Werkzeuge, unten beschrieben. |
| `tools/` | Die offiziellen Werkzeuge, die der Server installiert hat. |
| `backups/` und `dr-recovery.key` | Die geplanten Sicherungspakete und der Schlüssel, der sie versiegelt. |

Eine Sitzung erreicht das Datenverzeichnis nie, außer ihre eigenen
Konto-Home-Verzeichnisse und ihren Ordner. Der Server schränkt jede Sitzung so ein,
dass sie die Datenbank, `secret-store.key`, die Konfiguration des Servers und die
Werkzeug-Anmeldungen des Benutzers, der den Server ausführt, nicht lesen kann. Ein
Host, der Sitzungen nicht einschränken kann, startet keine.

## Was als root läuft

Der Server läuft als Benutzer `olivares`. Seine systemd-Unit gibt ihm eine einzige
Capability, `CAP_NET_BIND_SERVICE`, damit die Konsole auf einem Port unter 1024 wie
443 lauschen kann. Keine Sitzung, kein Terminal und kein Git-Befehl erhält sie.

Bei den Paketen `.deb` und `.rpm` führt `olivares.service` bei jedem Start zwei
kurze Befehle als root aus, bevor der Server startet. Der erste prüft, dass kein
unterbrochenes Rollback die Daten halb wiederhergestellt zurückgelassen hat. Der
zweite gibt die Lizenz- und Aktivierungsdateien an `olivares` zurück, wenn ein mit
`sudo` ausgeführter Befehl root als Eigentümer hinterlassen hat. Er arbeitet mit
einer festen Liste von Dateien in `/var/lib/olivares` und ändert nur Eigentümer und
Zugriffsrechte.

Diese Pakete installieren außerdem einen Dienst, der als root läuft:
`olivares-edition-switch.service`. Er ersetzt das Paket von Olivares AI Community
durch das lizenzierte Paket, damit ein Administrator die Edition in der Konsole
wechseln kann.

- **Wann er läuft.** Das Paket aktiviert `olivares-edition-switch.path`. Diese
  Unit beobachtet die Datei `/var/lib/olivares/public/license.changed`. Der Server
  ändert sie, wenn jemand eine Lizenz aktiviert oder entfernt und wenn die Lizenz
  erneuert wird oder endet. Ein Server, der nie eine Lizenz hatte, startet den Dienst nicht.
- **Worauf er vertraut.** Den Inhalt dieser Datei beachtet er nicht. Er
  prüft die Signatur der Lizenz und der Paket-Zugangsdaten mit dem Schlüssel im
  Programm und folgt keinem symbolischen Link.
- **Was er ändert.** Mit einer gültigen Lizenz trägt er das Paket-Repository von
  Olivares AI ein und installiert `olivares-business` mit `apt-get`, `dnf` oder
  `zypper`, nie in einer älteren Version als der laufenden. Ohne gültige Lizenz
  schaltet er dieses Repository ab und entfernt kein Paket.
- **Wie Sie ihn abschalten.** Führen Sie
  `sudo systemctl disable --now olivares-edition-switch.path` aus. Eine
  Aktualisierung behält Ihre Wahl bei. Um die Edition später zu wechseln, führen
  Sie `sudo olivares edition-switch` aus.

Das Paket für Arch Linux enthält dieselben Dateien und aktiviert sie nicht.
Olivares AI Server hat dafür einen eigenen Dienst und nutzt diesen nicht.

## Wie der Secret-Speicher versiegelt ist

Jedes Secret, das der Server hält, ist eine Zeile des Speichers, versiegelt mit
AES-256-GCM unter einem einzigen Schlüssel, dem Schlüssel des Secret-Speichers.
Die Zeile ist an ihren Geltungsbereich gebunden, sodass ein versiegelter Wert nicht
in einen anderen Bereich verschoben werden kann. Die Zeilen sind Anbieterschlüssel,
die Secrets, die Sitzungen verwenden, MCP- und Verbindungs-Zugangsdaten,
Git-Host-Zugangsdaten und Tresor-Einträge. Steht kein Schlüssel zur Verfügung,
lehnt der Server das Speichern und Öffnen eines Secrets ab. Er speichert nie eines
im Klartext.

Der Schlüssel ist die Datei `secret-store.key` im Datenverzeichnis, beim ersten
Start erzeugt. Wenn mehrere Server einen Speicher teilen, setzen Sie stattdessen
`OLIVARES_SECRET_STORE_KEY` (32 Bytes, Base64) auf denselben Wert auf jedem Server.

Der Server startet nur mit dem Schlüssel, unter dem der Speicher versiegelt ist.
Der Speicher hält einen Prüfwert seines Schlüssels: einen MAC mit Schlüssel über
eine feste Bezeichnung, nie den Schlüssel selbst. Jeder Server des Speichers liest
denselben Wert. Beim Start vergleicht `olivares serve` den erhaltenen Schlüssel mit
diesem Wert, bevor er einen Listener öffnet. Weichen sie ab, startet der Server
nicht und beendet sich mit einem Exit-Code ungleich null. Er gibt Folgendes aus,
wobei `<source>` der Pfad der Schlüsseldatei oder `OLIVARES_SECRET_STORE_KEY` ist:

```text
Error: secret store key does not match the key in effect for this store: this node reads it from <source>. Give this node the key the store's other nodes use: set OLIVARES_SECRET_STORE_KEY to their value (after `olivares keys rotate-store`, the key in its --next-key-file), or put back the secret-store.key this store was sealed under (a backup taken with it holds it). No stored secret was opened or written.
```

Die Ablehnung öffnet kein Secret und schreibt keines. Ein Speicher, der vor dem
Prüfwert entstand, hat keinen: Dann startet der Server nur, wenn sein Schlüssel ein
gespeichertes Secret öffnet, und hält den Wert bei diesem Start fest. Ein Speicher
ohne Secrets hält ihn beim ersten Start fest. Ein Schlüssel, der kein einziges
Secret öffnet, wird abgelehnt, und nichts wird festgehalten. Ein PostgreSQL-Server,
der nicht der aktive Schreiber ist, hält nichts fest und wird dafür nicht abgelehnt.
Ein anderer Befehl als `serve`, der einen Schlüssel erhält, der nicht der des
Speichers ist, läuft mit geschlossenem Secret-Speicher: Er öffnet und speichert kein
Secret. Der Schreibvorgang, der ein Secret versiegelt, prüft den Schlüssel außerdem
in seiner eigenen Transaktion gegen den Prüfwert des Speichers, und die API meldet
eine Ablehnung als `503 secret_store_key_mismatch`. `olivares doctor` nennt denselben
Satz mit seiner Prüfung `secret-store-key` und ändert nichts. Ihre Statuswerte
stehen in [Fehlerbehebung](/de/how-to/troubleshooting/#prüfung-secret-store-key) (auf
Englisch).

Um den Schlüssel zu wechseln, stoppen Sie den Server, erstellen Sie eine Sicherung
und rotieren Sie dann:

```sh
sudo olivares dr backup --data-dir /var/lib/olivares --out /srv/backups/before-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase
sudo olivares keys rotate-store --data-dir /var/lib/olivares --backup /srv/backups/before-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase --actor ops-oncall --reason scheduled-rotation
sudo olivares dr backup --data-dir /var/lib/olivares --out /srv/backups/after-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase
```

Der Befehl läuft nicht, solange ein Server auf dem Datenverzeichnis antwortet. Er
prüft die Sicherung, öffnet jedes Secret mit dem gültigen Schlüssel und versiegelt
es in einer einzigen Datenbanktransaktion unter dem neuen Schlüssel, dann ersetzt
er die Schlüsseldatei. Er funktioniert mit SQLite und mit PostgreSQL. Bricht er
unterwegs ab, führen Sie ihn erneut aus, um ihn abzuschließen, oder fügen Sie
`--abandon` hinzu, um den alten Schlüssel zu behalten, wenn kein Secret mit dem
neuen versiegelt wurde. Bis eines von beidem erledigt ist, startet der Server
nicht. Stammt der Schlüssel aus der Variablen, schreibt der Befehl den neuen
Schlüssel in die mit `--next-key-file` benannte Datei und versiegelt die Secrets
nur mit `--confirm-every-node-gets-the-next-key`: Setzen Sie die Variable auf
jedem Server aus dieser Datei, bevor Sie einen davon starten. Die Sicherung vor
dem Wechsel enthält den alten Schlüssel. Die Sicherung danach ist die erste, die
den neuen enthält. Der Befehl legt außerdem den Prüfwert des Speichers in
derselben Transaktion auf den neuen Schlüssel um, sodass der Server nach einem
Wechsel mit dem neuen Schlüssel startet und den alten ablehnt.

## Die Arten von Secrets und wer was damit tun darf

Der Server hält zwei Arten. Ein Secret, das Agenten verwenden, öffnet der Server
für eine Sitzung, einen Connector oder einen Anbieter. Niemand liest es zurück,
auch kein Administrator. Ein Secret, das Menschen lesen, ist ein Tresor-Eintrag:
Seine Eigentümerin oder sein Eigentümer oder eine Person mit einer Freigabe auf
einen gemeinsamen Tresor liest es zurück, und keine Sitzung erhält es je.

| Secret | Wer es einträgt | Wer den Wert liest | Was es verwendet | Edition |
| --- | --- | --- | --- | --- |
| Ein Secret für die ganze Installation, in einer Konfiguration als `store:<name>` benannt | Ein Superadmin, in der Konsole oder mit `olivares secrets` | Niemand | Der Server, für Connectoren und andere Konfiguration | Olivares AI Community |
| Ein Anbieterschlüssel | Die Person oder der Administrator, die ihn unter Anbieter hinzufügt | Niemand | Der Server, für Sitzungen mit diesem Schlüssel (nächster Abschnitt) | Olivares AI Community; ein Anbieter, der für alle auf dem Server freigegeben ist, ist Olivares AI Engineer |
| Ein Secret für Sitzungen, mit seiner Variablen und einer HTTPS-Adresse registriert und dann freigegeben | Ein Organisationsadministrator speichert, registriert und gibt es frei | Niemand | Die Sitzungen jeder Person, der es freigegeben ist, mit den Werkzeugen, die unter der Tabelle genannt sind | Olivares AI Engineer für eine Person; Olivares AI Business für eine Gruppe oder eine Abteilung |
| Ein persönlicher Tresor-Eintrag | Diese Person | Diese Person | Nichts: keine Sitzung erhält ihn | Olivares AI Community |
| Ein Eintrag in einem gemeinsamen Tresor | Eine Person mit der Editor-Freigabe | Personen mit einer Betrachter-Freigabe | Nichts: keine Sitzung erhält ihn | Olivares AI Business, um einen Tresor anzulegen und zu teilen |


Ein freigegebenes Secret gelangt nie in die Sitzung. Die Sitzung hält einen
Platzhalterwert, und der Server fügt den echten Wert zu Anfragen hinzu, die an die
eine HTTPS-Adresse gehen, die das Secret angibt. Der Server fragt bei jeder
Anfrage erneut, ob die Freigabe die Person noch abdeckt und welchen Wert der
Speicher hält. Eine entfernte oder abgelaufene Freigabe stoppt also die nächste
Verwendung, und ein ersetzter Wert wird sofort verwendet. Das Entfernen einer
Freigabe stoppt die Sitzungen, die sie nicht mehr abdeckt. Die erste Verwendung
eines Secrets durch eine Sitzung ist ein Eintrag im Audit-Protokoll, mit der
Person, der Sitzung, dem Secret und der Adresse, nie mit dem Wert.

In Olivares AI Engineer und Business schreibt der Server außerdem jede
Verwendung eines gespeicherten Secrets in das signierte Audit-Protokoll, bevor er
den Wert herausgibt. Der Eintrag `secret.use` nennt die Art der Verwendung, die
Person, die Sitzung, die Freigabe, über die das Secret kam, und in Olivares AI
Business die Abteilung der Person. Er enthält nie den Wert. Das gilt für die
Secrets einer Sitzung, freigegeben oder angehängt, für die Zugangsdaten von
MCP-Servern und Git-Veröffentlichungen, für die Zugangsdaten von Verbindungen
(Olivares AI Business) und für `store:`-Verweise in einer Konfiguration. Es gibt
einen Eintrag pro Secret und Sitzung, und außerhalb einer Sitzung einen pro
Secret und Verbraucher bei jedem Start des Servers. Eine Verwendung, deren
Eintrag nicht geschrieben werden kann, wird abgelehnt, und eine abgelehnte
Verwendung ist ein Eintrag `secret.use.refused` mit ihrem Grund. Die letzte
Verwendung des Secrets, mit der Person und der Sitzung, wird beim Secret
gespeichert, übersteht einen Neustart und steht in der Antwort von
`GET /v1/console/secrets`. Olivares AI Community schreibt keinen
Verwendungseintrag und behält die letzte Verwendung nur, bis der Server stoppt.
In jeder Edition ist jedes Öffnen eines eigenen Tresorelements einer Person ein
Eintrag im Audit-Protokoll.

Ein gewährtes Secret steht in jeder nativen Sitzung auf diesem Server zur Verfügung (jede
native Sitzung läuft hinter dem Proxy pro Sitzung) sowie in Container-Sitzungen mit
deklarierter Richtlinie. OpenCode auf seiner eigenen Anmeldung startet nur mit einem Modell
von OpenCode Zen, OpenCode Go oder einer ChatGPT-Anmeldung: Mit jedem anderen Modell oder
ohne ein Modell im Start oder in der OpenCode-Konfiguration wird der Start mit dem Grund
abgelehnt. Ungebundene Container-Sitzungen und Sitzungen auf einem anderen Knoten starten
ohne gewährte Secrets, und die Sitzung sagt das in einem Satz.

Führen Sie auf SQLite `olivares secrets` gegen einen gestoppten Server aus. Die
Konsole und die API funktionieren, während der Server läuft.

## Der Anbieterschlüssel der Organisation und was ein Werkzeug erhält

Der Schlüssel bleibt im Server. Eine Sitzung mit einem Schlüssel aus Anbieter
erhält ein eigenes Token, für diesen Start erzeugt, in der Variablen, aus der ihr
Werkzeug den Schlüssel liest. Der Sitzungs-Proxy des Servers hält den Schlüssel und
setzt ihn anstelle des Tokens ein, nur an der eigenen Adresse des Anbieters. Ein
aus der Sitzung kopiertes Token bekommt vom Anbieter keine Antwort. Der Proxy einer
anderen Sitzung lehnt es ab, und nach dem Ende der Sitzung hält kein Proxy es mehr.
Das funktioniert für Claude Code mit einem Anthropic-Schlüssel, Codex mit einem
OpenAI- oder OpenAI-kompatiblen Schlüssel, Antigravity mit
einem Gemini-Schlüssel, OpenCode mit einem Anthropic-, OpenAI-, xAI- oder OpenAI-kompatiblen
Schlüssel, Qwen Code mit einem OpenAI- oder OpenAI-kompatiblen Schlüssel, Mistral Vibe mit
einem OpenAI-kompatiblen Schlüssel sowie Kimi Code oder GLM Agent mit einem Anthropic- oder
OpenAI-kompatiblen Schlüssel. Für
jedes andere Werkzeug oder jede andere Schlüsselart wird die Sitzung mit Begründung
abgelehnt. Sie fällt nie auf einen Schlüssel in der Umgebung zurück. Ein Anbieter,
der für alle auf dem Server freigegeben ist, gehört zu Olivares AI Engineer. Das
Zuweisen von Anbietern und Werkzeugen an Personen, Gruppen oder Abteilungen gehört
zu Olivares AI Business.

## Was außerhalb des Speichers bleibt

Zwei Dinge liegen nicht im Speicher, und jedes hat einen Grund.

Die eigene Anmeldung eines Anbieters, die Anmeldung eines Abonnements, gehört ihrem
Eigentümer. Das Werkzeug schreibt sie in seine eigenen Dateien in einem
Home-Verzeichnis unter `accounts/`, `tool-logins/` oder `profile-homes/`. Ein
Home-Verzeichnis unter `accounts/` hat den Modus 0700, daher kann nur der Benutzer,
der den Server ausführt, es lesen. Ein Konto, das als eigene Anmeldung einer Person
angelegt wurde, wird nur von dieser Person verwendet. Keine andere Person erreicht
es, und ein Administrator sieht nur seine Metadaten. Der Server kopiert die Anmeldung
nicht in den Speicher.

Die eigenen Schlüssel des Servers sind Dateien im Datenverzeichnis: die
Signaturschlüssel, die vier Versiegelungsschlüssel und der TLS-Schlüssel. Ein
Schlüssel kann nicht in dem Speicher liegen, den er versiegelt.

## Das Netzwerk, wie es ist

Der Router, die Firewall, das DNS und das Linux Ihrer Organisation entscheiden,
welche Adressen dieser Server und seine Sitzungen erreichen. Olivares AI hält eine
Sitzung nur von einem Ort fern, dem Server selbst: Das Werkzeug einer Sitzung und
ihr Terminal erreichen das Netzwerk Ihrer Organisation und das Internet, nie das
eigene Loopback des Servers oder seine eigenen Adressen, die Netzwerke der Container,
in denen er läuft (ein Compose- oder Bridge-Netzwerk), oder den Metadatendienst der
Cloud und jede andere Link-Local-Adresse. Eine Ablehnung nennt, was davon es war. Der Anbieterschlüssel der Organisation gelangt nie in eine Sitzung: Die
Sitzung hält ein eigenes Token, das nur der Server an der Adresse des Anbieters in
den Schlüssel umsetzt. Was jedes Werkzeug aufruft, für Ihre Firewall, steht unter
[Network destinations per tool](/de/reference/network-destinations/) (englisch).

Eine Sitzung behält ein eigenes Netzwerk, das pasta (Paket `passt`) oder, wo pasta
fehlt oder einer Sitzung nicht beitreten kann (das ältere pasta von Debian 12),
slirp4netns in das Netzwerk des Servers routet; die Pakete
setzen eines davon voraus. Wenn `/dev/net/tun` für die Engine sichtbar ist (die systemd-Unit der Pakete, die
`PrivateDevices=true` beibehält und genau dieses Gerät einbindet, Vordergrund-Binary,
Alpine OpenRC oder ein Container mit `--device /dev/net/tun`), geht jedes Protokoll hinaus: Git
über SSH, eine Datenbank in Ihrem Netzwerk, beliebiges TCP oder UDP. Das eigene Loopback des
Servers (seine API, eine lokale Datenbank) ist für eine Sitzung unerreichbar, und nichts vom
Server wird in eine Sitzung weitergeleitet. Ohne `/dev/net/tun` (ein Host oder ein Container ohne
`--device /dev/net/tun`, der keines hat) erreichen native Sitzungen und
Ordner-Terminals nur HTTP und HTTPS über ihren Sitzungs-Proxy.

## Wer den Server erreicht

Der Server lauscht standardmäßig auf jeder Schnittstelle: Port 8443 für die Konsole
und die API und Port 8444 für den gRPC-Listener, den Collector verwenden. Browser
benötigen nur 8443. Setzen Sie `--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444`
in `OLIVARES_EXTRA_ARGS`, um den Server auf seinen eigenen Rechner zu beschränken.
Hinter einem Reverse-Proxy tragen Sie den Proxy in `--login-trusted-proxies` ein.
Wie Sie die Konsole auf einen anderen Port verlegen oder das Zertifikat Ihres Unternehmens ausliefern, steht unter [Port und Zertifikat ändern](/de/how-to/change-port-and-certificate/).

Es gibt kein Standardkonto. Der erste Administrator entsteht mit dem einmaligen
Setup-Token, wie in
[Olivares AI in Ihrem Netzwerk installieren](/de/how-to/install-on-your-network/).
Personen melden sich mit E-Mail-Adresse und Passwort an. Ein Administrator kann für
administrative Aktionen einen Authenticator-Code oder einen Passkey als zusätzliche
Prüfung verlangen. Die Anmeldung über den eigenen Identitätsanbieter der Organisation
gehört zu Olivares AI Business.

## Was eine Person erreicht

In Olivares AI Engineer beantwortet die Konsole einer Administration eine Frage: Was erreicht diese Person, und über welche Berechtigung? Wählen Sie unter Personen in der Zeile einer Person **Was <Name> erreicht**. Die Ansicht listet die Ordner, die Anbieter, die Secrets, die Agenten verwenden, und die MCP-Server, die die Person erreicht, und nennt zu jedem die Berechtigung, über die er kommt: „Über Engineering“, „Über die Rolle Mitglied“, „Gewährt an <Name>“, „Jede Sitzung“.

Der Server berechnet die Ansicht nach den Regeln, die über eine Sitzung entscheiden, sie kann also nichts auflisten, was eine Sitzung nicht bekäme. Sie zeigt Namen und Bezeichnungen, nie einen Wert, Zugangsdaten oder eine Adresse, und nichts, was der Person selbst gehört: ihren persönlichen Ordner, ihren eigenen Tresor, ihre eigene Anmeldung bei einem Werkzeug. Eine Person liest ihre eigene Reichweite. Die einer anderen Person liest eine Administration der Personen, und jede Liste nur mit der Berechtigung der Seite, auf der diese Art von Ding verwaltet wird. Eine gesperrte oder entfernte Person erreicht nichts, und die Ansicht sagt es.

Die Reichweite einer Gruppe und einer Abteilung sowie die Verbindungen und geteilten Tresore einer Person gehören zu Olivares AI Business; unter Olivares AI Engineer nennt die Ansicht sie als solche. Olivares AI Community hat die Ansicht nicht.

## Wenn eine Person geht

Ein Administrator entfernt eine Person aus der Organisation in der Konsole
(Personen, Entfernen) oder mit `DELETE /v1/members/{id}`. Kein Befehl
`olivares members` entfernt eine Person. Das Entfernen einer Person gibt es in
jeder Edition. Was eine Person über ein Secret für Sitzungen erreichte, gehört zu
Olivares AI Engineer, und was ihr über eine Gruppe oder eine Abteilung zukam, zu
Olivares AI Business. Die folgenden Absätze sagen, welcher Teil welche Edition
braucht. Der Server lehnt es ab, das eigene Konto des Administrators, eine Person
über der eigenen Rolle des Administrators und den letzten aktiven Inhaber der
Organisation zu entfernen.

Das Entfernen ist ein einziger Vorgang. In einer Transaktion löscht der Server die
Mitgliedschaft der Person und ihre Zeilen in den Gruppen der Organisation, nimmt
sie aus den Zielen der MCP-Server der Organisation heraus, die sie nennen (MCP-Server
gehören zu Olivares AI Engineer), und widerruft die Token und Anmeldesitzungen, die auf die Organisation begrenzt
waren. Ihr Token wird ab dann abgelehnt. Das Konto selbst und die anderen
Organisationen der Person bleiben unverändert. In Olivares AI Business führt ein Verzeichnis,
das die Person deprovisioniert oder deaktiviert, denselben Vorgang ohne
Administrator aus.

Der Stilllegungsdurchlauf, den das Entfernen weckt, erledigt dann den Rest. Er
löscht die Freigaben, die der Person erteilt wurden, stoppt die laufenden
Sitzungen der Person mit dem Grund `Access ended for <person>`, beendet ihre
Terminals, legt die eigenen KI-Werkzeug-Konten der Person still und entfernt ihre
Anmelde-Homes von diesem Knoten. Die Arbeit der Person bleibt erhalten: Die
Sitzungsaufzeichnungen, Ordner und Dateien bleiben, gestoppt, damit ein
Administrator sie übergeben kann. Eine Sitzung, deren Werkzeugprozess noch laufen
könnte, hält die Stilllegung offen, bis der Prozess beendet ist.

Wer eine Gruppe oder Abteilung verlässt (Olivares AI Business), behält die eigenen Freigaben,
aber nicht, was über die Gruppe kam. Ein Secret für Sitzungen, das einer Gruppe
erteilt wurde, wird von jeder laufenden Sitzung ihrer Mitglieder gehalten, und
wenn ein Mitglied die Gruppe verlässt, ändert sich keine Freigabe. Deshalb fragt
der Server nach: Alle fünf Sekunden oder öfter fragt er jede laufende Sitzung, die
ein erteiltes Secret hält, ob ihre Person es noch erhält. Eine Sitzung, deren
Person es nicht mehr erhält, stoppt mit diesem Grund:

```text
stopped because <secret> is no longer granted to the person who started this session; resume it to continue without that secret
```

Das gilt für jeden Weg aus einer Gruppe: einen Administrator, SCIM oder LDAP. Eine
Sitzung, die die Person danach startet, hält nichts aus der Gruppe, und wer in ihr
bleibt, behält das Seine.

Wer ein Passwort lesen konnte, kennt es auch nach dem Weggang. Das Entfernen hält
deshalb namentlich fest, was die Organisation ersetzen sollte. Ein Administrator
liest es, wenn die Person gegangen ist, mit `GET /v1/members/{id}/to-replace`
(Berechtigung `user:write`). Die Antwort enthält `session_secrets`, die Secrets,
die den Sitzungen der Person gegeben wurden, und `vault_items`, die Einträge der
geteilten Tresore, die die Person lesen konnte. Die zweite Liste ist außerhalb von
Olivares AI Business immer leer, der einzigen Edition mit geteilten Tresoren. Dazu kommen
`removed_at` und `unread`, wenn die Listen vor dem Entfernen nicht gelesen werden
konnten. Sie enthält nur Namen, nie einen Wert. Für eine Person, die nie entfernt
wurde, antwortet die Route mit 404. Jedes Lesen ist ein Eintrag im Audit-Protokoll.
Noch zeigt weder ein Konsolenbildschirm noch ein Befehl diese Liste, lesen Sie sie
also über die API. Hält der Server zwischen dem Entfernen und dem Speichern der
Liste an, geht die Liste verloren.

## Sichern und auf einem anderen Rechner wiederherstellen

Ein Server sichert sich ab seinem ersten Start selbst: Eine tägliche Sicherung ist
als Zeitplan hinterlegt, wird in `backups/` geschrieben und mit `dr-recovery.key`
versiegelt, sofern Sie keine eigene Passphrase-Datei angeben. Diese Dateien liegen
auf demselben Datenträger wie die Daten. Kopieren Sie die Pakete daher an einen
anderen Ort und bewahren Sie den Schlüssel nicht auf dem Server auf.
[Sichern und wiederherstellen](/de/how-to/backup-and-restore/) enthält die Befehle.

So stellen Sie auf einem anderen Rechner wieder her:

1. Installieren Sie Olivares AI auf dem neuen Rechner. Ein Paket startet den Dienst
   sofort: Stoppen Sie ihn mit `sudo systemctl stop olivares`. Eine Wiederherstellung
   verweigert sich, solange eine Engine für das Datenverzeichnis antwortet.
2. Kopieren Sie ein Paket und seine Passphrase- oder Schlüsseldatei dorthin.
3. Führen Sie `sudo olivares dr restore --in <Paket> --passphrase-file <Datei> --data-dir /var/lib/olivares --force --operator "<your name>" --reason "<why>"` aus.
   `--force` und die Erklärung, wer wiederherstellt und warum, ersetzen den neuen,
   leeren Server, den das Paket gestartet hat. Was die Wiederherstellung schreibt,
   gehört dem Konto des Dienstes, wie die eigenen Dateien der Engine.
   Mit `--files-root <Verzeichnis>` legen Sie die registrierten Ordner unter einem
   Verzeichnis des neuen Rechners ab.
4. Lesen Sie die letzte Zeile. `key custody intact` bedeutet, dass sich jeder
   versiegelte Wert öffnen lässt. Steht dort `sealer keys NOT restored`, nennt die
   Zeile jeden Schlüssel. Ein Schlüssel, der auf dem alten Server aus einer
   `OLIVARES_*_KEY`-Variablen stammte, ist nicht im Paket: Setzen Sie denselben Wert
   auf dem neuen Rechner, für die Wiederherstellung und für den Dienst. Tun Sie
   dasselbe für `OLIVARES_EXECUTION_ENVIRONMENT_ID`, falls der alte Server sie
   gesetzt hatte.
5. Stoppen Sie den alten Server. Der wiederhergestellte Server ist derselbe Server,
   nur umgezogen, mit derselben Identität, daher dürfen nicht beide laufen.
6. Starten Sie den neuen Server (`sudo systemctl start olivares`). Das Paket enthält die
   TLS-Dateien des Servers. Der neue Server liefert daher das Zertifikat des alten
   unter den Namen, für die dessen Zertifizierungsstelle erstellt wurde. Lassen Sie
   diese Namen auf die neue Maschine zeigen: Geräte, die dem alten Server vertraut
   haben, brauchen nichts. Ein Gerät, das der ersten Zertifizierungsstelle der neuen
   Maschine vertraut hat, muss der wiederhergestellten vertrauen, wie in
   [Olivares AI in Ihrem Netzwerk installieren](/de/how-to/install-on-your-network/).
   Die eigenen Dateien der neuen Maschine bleiben daneben als `*.pre-restore-<time>`.

## Den Server in der Konsole beobachten

Die Konsole hat drei Bildschirme für die Person, die den Server betreibt. Sie sind
in jeder Edition enthalten. Backups und Updates sind für einen Serveradministrator:
das Superadmin-Konto, Berechtigung `system:admin`. Betrieb öffnet sich für eine
Person mit `health:status:read` und zeigt den Host nur einem Serveradministrator.
Wer die Seite ohne diese Berechtigung öffnen kann, sieht einen Hinweis, wer das
darf.

**Betrieb** (`/operations`). Der Abschnitt Host beginnt mit einem Satz. Er lautet
„Der Host hat genug Speicherplatz und Arbeitsspeicher.“, solange der Datenträger
mit den Sitzungsordnern und der Arbeitsspeicher nicht zu 90 % oder mehr belegt
sind. Sonst nennt er jeden davon, zum Beispiel „Der Datenträger mit Ihren Daten
ist zu 95 % voll. Der Arbeitsspeicher ist zu 94 % belegt.“ Darunter stehen Last,
CPU und Arbeitsspeicher der letzten 24 Stunden, jedes Dateisystem und der
Speicherplatz, den jeder Sitzungsordner belegt. Ein Host, der nicht Linux ist,
sagt, dass er diese Werte nicht melden kann. Wer `sessions:live:read` hat, sieht
auch die laufenden Sitzungen nach Werkzeug und nach Person. Ein Serveradministrator
sieht zudem unter den Kennzahlen oben die letzte Sicherung. Sie zeigt, wie lange sie her ist, oder „Noch keine“, oder
„Älter als Ihr Sicherungsziel“, wenn das Wiederherstellungspunkt-Ziel des
Zeitplans überschritten ist. Ein Klick darauf öffnet Backups.

**Sicherungen** (`/backups`). Die Liste zeigt jedes Bundle mit Datum, Größe, Dauer,
Engine und ob es verifiziert wurde. Sie können ein Backup erstellen (die
Passphrase, die Sie angeben, versiegelt das Bundle), eines herunterladen, sein
Manifest ansehen, also was eine Wiederherstellung zurückbringen würde und was
nicht darin ist, und eines löschen. Der Reiter Zeitplan legt den Cron-Ausdruck,
die Aufbewahrung in Tagen und die Dual Control fest. Zum Wiederherstellen laden
Sie eine `.drbundle`-Datei hoch, geben ihre Passphrase an und tippen `RESTORE`.
Die Wiederherstellung endet mit der Anweisung, den Server neu zu starten. Ist
Dual Control an, wartet eine Wiederherstellung, die in der Konsole beginnt, auf die
Freigabe durch ein zweites, anderes Administratorkonto, ebenso das Löschen eines
Backups. Das Abschalten von Dual Control wirkt eine Stunde später. Es gilt nicht für
`olivares dr restore` auf dem Host. Ein PostgreSQL-Speicher wird nur auf ein
getrenntes, leeres Ziel wiederhergestellt, und ein zweiter Administrator muss es
freigeben. [Sichern und wiederherstellen](/de/how-to/backup-and-restore/) enthält die
Befehle.

**Aktualisierungen** (`/updates`). Die Seite zeigt die laufende Version, das neueste
signierte Release im Kanal des Servers, ob seine Signatur verifiziert ist, und die
ersten fünf Zeilen seiner Hinweise. **Erneut prüfen** fragt den Kanal über das
Netzwerk ab. Die Seite rät, zuerst zu sichern. Ihre Installationsschaltfläche
verifiziert das signierte Release, ersetzt die Binärdatei und startet den Server
einmal neu. Der Neustart stoppt die laufenden Sitzungen, und jede lässt sich danach
fortsetzen. Wo die Konsole nicht installieren kann, sagt die Seite, dass Sie
`olivares upgrade` auf dem Server ausführen sollen. Für den Rückweg stellen Sie die
Sicherung, die Sie zuerst gemacht haben, auf der vorherigen Version wieder her. Auf
der Olivares-AI-Appliance erledigt das `sudo olivares upgrade rollback`.

## Aktualisieren

Erstellen Sie zuerst eine Sicherung. Aktualisieren Sie ein Paket mit dem
Paketmanager oder eine Binärdatei mit `olivares upgrade`. Ein Upgrade per `.deb`
oder `.rpm` erstellt einen Snapshot des Speichers, bevor der Server ihn migriert. Auf PostgreSQL
lehnt das Paket das Upgrade ab, bevor es entpackt, außer der Dienst hat
`--admin-dsn` in `OLIVARES_EXTRA_ARGS` (oder `--allow-privileged-db-role`) oder, bei
der PostgreSQL, die der Server selbst verwaltet, eine gespeicherte
`postgres/admin.dsn` im Datenverzeichnis, und `pg_dump` ist installiert. Die
Ablehnung nennt, was fehlt.
[Upgrade und Rollback](/de/how-to/upgrade-and-rollback/) enthält die
Schritte und den Rückweg.
