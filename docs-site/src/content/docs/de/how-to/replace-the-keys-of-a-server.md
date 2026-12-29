---
title: "Die Schlüssel eines Servers ersetzen"
description: >-
  Einen Schlüssel des Datenverzeichnisses ersetzen, den jemand gelesen oder geändert haben
  könnte: was jeder Schlüssel tut, wie Sie ihn ersetzen und was sich für Personen, Geräte
  und Backups ändert.
---

Nutzen Sie diese Seite, wenn Sie glauben, dass jemand einen Schlüssel im Datenverzeichnis des
Servers gelesen oder geändert hat. Bei einer Paketinstallation ist das `/var/lib/olivares`. Suchen
Sie die Datei in der Tabelle und folgen Sie ihrem Abschnitt.

Ein neuer Schlüssel macht nicht rückgängig, was jemand schon gelesen hat. Konnte diese Person das
ganze Datenverzeichnis lesen, ersetzen Sie jeden Schlüssel der Tabelle, für den es hier Schritte gibt. Ändern Sie danach die
Provider-Schlüssel und die Secrets, die der Server speichert, bei dem Dienst, der sie ausgestellt hat.

## Bevor Sie beginnen

1. Schließen Sie den Zugang: das Konto, die Kopie der Festplatte oder das Backup, das jemand gelesen hat.
2. [Erstellen Sie ein Backup](/de/how-to/backup-and-restore/) und bewahren Sie es außerhalb des Servers auf.
3. Stoppen Sie den Server: `sudo systemctl stop olivares`. Nur
   `olivares certificate replace-authority` braucht einen laufenden Server.
4. Nutzen mehrere Server eine Datenbank, stoppen Sie alle.

Die Befehle `olivares keys` fragen, wer Sie sind (`--actor`) und warum Sie es tun (`--reason`). Das
Audit-Protokoll bewahrt beides auf.

## Die Schlüssel

| Datei | Was sie tut | Wie Sie sie ersetzen | Was sich ändert |
|---|---|---|---|
| `totp-seed.key` | Schützt die Registrierungen der Authenticator-Apps | [`olivares keys rotate-totp`](#authenticator-apps-totp-seedkey) | Niemand registriert sich neu |
| `secret-store.key` | Schützt die Provider-Schlüssel und die anderen gespeicherten Secrets | [`olivares keys rotate-store`](#gespeicherte-secrets-secret-storekey) | Nichts ist neu einzugeben |
| `erasure-tombstone.key` | Schützt das Protokoll gelöschter Personen, das ein wiederhergestelltes Backup erneut anwendet | [`olivares keys rotate-erasure`](#protokoll-der-löschungen-erasure-tombstonekey) | Nichts: Das Protokoll bleibt erhalten |
| `sso-secret.key` | Schützt die Secrets des Single Sign-on | [`olivares keys reset-sealer --key sso`](#single-sign-on-und-ereignisse) | Community: nichts. Business: jedes Client-Secret neu eingeben |
| `eventing-secret.key` | Schützt die Secrets der Ereignisabonnements | [`olivares keys reset-sealer --key eventing`](#single-sign-on-und-ereignisse) | Community: nichts. Engineer und Business: jedem Abonnement ein neues Secret geben |
| `tls.key` und `tls.key.ca` | Der Schlüssel des Servers und der seiner eigenen Zertifizierungsstelle | [`olivares certificate replace-authority`](#das-zertifikat-des-servers-tlskey-und-tlskeyca) | Jedes Gerät muss dem Server erneut vertrauen |
| `audit-signing.key` | Signiert das Audit-Protokoll | [Noch keine Schritte](#audit-protokoll-audit-signingkey) | Nicht bekannt |
| `dr-recovery.key` | Schützt die geplanten Backups | [Von Hand](#geplante-backups-dr-recoverykey) | Ältere geplante Backups öffnen sich nur mit dem alten Schlüssel |
| `sftp-host-key` | Weist den Server gegenüber SFTP-Clients aus | [Von Hand](#andere-schlüssel) | SFTP-Clients melden einen geänderten Host-Schlüssel |
| `policy-signing.key` | Signiert die Richtliniendateien, die andere Computer abrufen | [Von Hand](#andere-schlüssel) | Diese Computer lehnen neue Dateien ab, bis Sie den neuen Schlüssel auf jedem hinterlegen |
| `catalog-signing.key` und `memory-portability.key` | Signieren Katalogeinträge und exportierten Speicher | [Von Hand](#andere-schlüssel) | Community: nichts. Engineer und Business: nicht bekannt |
| `communication-content-keyring.json` und `communication-cursor-keyring.json` | Schützen die Nachrichten (Engineer und Business) | [Hier keine Schritte](#andere-schlüssel) | Ohne die alten Schlüssel kann der Server ältere Nachrichten nicht öffnen |
| `acme-account.key` | Das Konto des Servers beim Zertifikatsdienst (ACME) | Nicht bekannt | Nicht bekannt |

### Authenticator-Apps (`totp-seed.key`)

```sh
sudo systemctl stop olivares
sudo olivares keys rotate-totp --data-dir /var/lib/olivares --actor <Sie> --reason "Schlüssel evtl. gelesen"
sudo systemctl start olivares
```

Alle melden sich mit der Authenticator-App und den Wiederherstellungscodes an, die sie haben.
Erstellen Sie danach ein neues Backup. Ein älteres Backup bringt den alten Schlüssel zurück: Führen
Sie den Befehl nach dessen Wiederherstellung noch einmal aus.

Kommt der Schlüssel aus `OLIVARES_TOTP_SEED_KEY`, führen Sie den Befehl mit `--next-key-file <Pfad>`
aus und folgen Sie seiner Ausgabe.

### Gespeicherte Secrets (`secret-store.key`)

Dieser Befehl braucht ein unmittelbar davor erstelltes Backup, bei gestopptem Server:

```sh
sudo systemctl stop olivares
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/before-rotation.drbundle --passphrase-file <Passphrase-Datei>
sudo olivares keys rotate-store --data-dir /var/lib/olivares \
  --backup /var/backups/olivares/before-rotation.drbundle --passphrase-file <Passphrase-Datei> \
  --actor <Sie> --reason "Schlüssel evtl. gelesen"
sudo systemctl start olivares
```

Das Beispiel gilt für SQLite. Erstellen Sie danach ein neues Backup: Es ist das erste, das den neuen
Schlüssel enthält.

### Protokoll der Löschungen (`erasure-tombstone.key`)

```sh
sudo systemctl stop olivares
sudo olivares keys rotate-erasure --data-dir /var/lib/olivares --actor <Sie> --reason "Schlüssel evtl. gelesen"
sudo systemctl start olivares
```

Ein Server, der nie eine Person gelöscht hat, hat diese Datei nicht, und der Befehl sagt es. Kein
Backup enthält das Protokoll oder seinen Schlüssel. Wenn Sie eine Kopie von
`erasure-tombstones.jsonl` und `erasure-tombstone.key` für eine Wiederherstellung auf einem anderen
Host aufbewahren, kopieren Sie beide erneut.

### Single Sign-on und Ereignisse

Kein Befehl öffnet diese Secrets mit dem alten Schlüssel. Olivares AI Community speichert keine davon und
erhält nur einen neuen Schlüssel. In Olivares AI Engineer und Business entfernt der Server sie, und Sie
geben sie neu ein.

```sh
sudo systemctl stop olivares
sudo mv /var/lib/olivares/sso-secret.key /root/
sudo olivares keys reset-sealer --key sso --confirm-lost-key --data-dir /var/lib/olivares --actor <Sie> --reason "Schlüssel evtl. gelesen"
sudo systemctl start olivares
```

Geben Sie danach das Client-Secret jeder Single-Sign-on-Konfiguration neu ein. Für Ereignisse
verschieben Sie `eventing-secret.key` und verwenden `--key eventing`. Geben Sie danach jedem
Abonnement ein neues Signatur-Secret und seine Zugangsdaten für die Zustellung, und tragen Sie das
neue Secret in dem Programm ein, das die Ereignisse empfängt. Diese Schritte haben wir auf Engineer und Business nicht ausgeführt,
und wir wissen nicht, was mit Browser-Benachrichtigungen geschieht.

### Das Zertifikat des Servers (`tls.key` und `tls.key.ca`)

Führen Sie dies bei laufendem Server aus, angemeldet als Administrator:

```sh
olivares certificate replace-authority --reason "Schlüssel evtl. gelesen" --yes
```

Der Server startet mit einer neuen Zertifizierungsstelle und einem neuen Schlüssel neu. Jedes Gerät
lehnt ihn ab, bis Sie dort `/trust` öffnen und der neuen Zertifizierungsstelle vertrauen. Entfernen
Sie die alte von jedem Gerät, denn ihr Schlüssel kann weiterhin für die Namen des Servers signieren.

Verwendet der Server das Zertifikat Ihres Unternehmens, fordern Sie bei Ihrer Zertifizierungsstelle
ein neues mit einem neuen Schlüssel an und widerrufen Sie das alte. Führen Sie dann
`olivares certificate upload` aus. Siehe
[Port und Zertifikat ändern](/de/how-to/change-port-and-certificate/).

### Audit-Protokoll (`audit-signing.key`)

Verschieben oder ersetzen Sie diese Datei nicht von Hand. Die älteren Einträge des Protokolls ließen
sich mit dem neuen Schlüssel nicht mehr prüfen, und der Server könnte ein Backup verweigern. Wenn Sie
glauben, dass jemand diesen Schlüssel gelesen hat, lassen Sie den Server, wie er ist.

Liegt der Schlüssel in einer versiegelten Datei oder einem KMS (Olivares AI Business), folgen Sie
stattdessen dem [Runbook zur Schlüsselrotation](https://github.com/olivaresai/olivares/blob/main/deploy/runbooks/key-rotation.md) (auf Englisch).

### Geplante Backups (`dr-recovery.key`)

Der Server erzeugt diesen Schlüssel nicht erneut. Legen Sie einen neuen an seine Stelle:

```sh
sudo systemctl stop olivares
sudo mv /var/lib/olivares/dr-recovery.key /root/dr-recovery-old.key
openssl rand -base64 32 | sudo install -m 0600 -o olivares -g olivares /dev/stdin /var/lib/olivares/dr-recovery.key
sudo systemctl start olivares
```

Bewahren Sie eine Kopie des neuen Schlüssels außerhalb des Servers auf. Bewahren Sie den alten bei
den älteren Backups auf: Sie öffnen sich nur mit ihm. Wer den alten Schlüssel gelesen hat, kann sie
ebenfalls öffnen. Halten Sie diese Backups also unter Verschluss.

### Andere Schlüssel

Für `sftp-host-key`, `catalog-signing.key`, `policy-signing.key` und `memory-portability.key` stoppen
Sie den Server, nehmen die Datei herunter und starten ihn wieder. Der Server erzeugt eine neue.
SFTP-Clients melden einen geänderten Host-Schlüssel, bis Sie ihn auf jedem akzeptieren.

Nach dem Ersetzen von `policy-signing.key` lehnt jeder Computer, der seine Richtlinie von diesem
Server abruft (`olivares claude-policy pull`), die neuen Dateien ab. Geben Sie auf jedem den
Fingerabdruck des neuen Schlüssels mit `--pin-key-fingerprint` an. `olivares claude-policy publish`
gibt ihn aus.

Olivares AI Engineer und Business führen außerdem zwei Keyrings für Nachrichten: `communication-content-keyring.json`
und `communication-cursor-keyring.json`. Diese Seite hat keine Schritte dafür. Verschieben Sie die
Dateien nicht und entfernen Sie keinen Schlüssel daraus: Der Server kann eine Nachricht ohne den Schlüssel,
mit dem sie versiegelt wurde, nicht öffnen. Die [Konfigurationsreferenz](/de/reference/configuration/) beschreibt beide Dateien.
