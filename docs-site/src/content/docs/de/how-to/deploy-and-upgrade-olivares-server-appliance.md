---
title: "Olivares AI Server-Appliance bereitstellen und aktualisieren"
description: >-
  Die gehärtete AlmaLinux- und SELinux-Appliance Olivares AI Server bereitstellen,
  Antwortdatei-Träger für unbeaufsichtigte Installationen einrichten, den
  SELinux-Modus Enforcing und TLS/ACME-Zertifikate prüfen sowie sichere
  In-Place-Upgrades mit DR-Snapshots durchführen.
---

**Olivares AI Server** ist das installierbare Systemabbild auf AlmaLinux-Basis, das einen Host mit **Olivares AI Community** (kostenlos, AGPL-3.0) bereitstellt. Durch Aktivieren einer kommerziellen Lizenz wird die Appliance direkt vor Ort auf **Olivares AI Engineer** (Session-Cockpit, Access Map, Regeln, Skills, Knowledge, MCP-Server, geteilte Provider, Session-Secrets, lokale Observability) oder **Olivares AI Business** (Organisations-SSO, Abteilungsfreigaben, Flotten-Workstation-Governance, Compliance-Pakete, Audit-Export und -Aufbewahrung) hochgestuft. Air-Gapped-Installationen und Offline-Update-Bundles erfordern **Olivares AI Enterprise** (Vertrag).

## 1. Appliance-Abbild verifizieren

Laden Sie das Appliance-Abbild (`olivares-appliance-server-amd64.iso`, `olivares-appliance-server-gnome-amd64.iso`, QCOW2 oder OVA) sowie `SHA256SUMS-server` derselben Version herunter und prüfen Sie die Prüfsumme vor dem Start oder Import:

```sh
set -euo pipefail
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) { print iso " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Fahren Sie nur fort, wenn `sha256sum` `OK` meldet. Siehe [Release verifizieren](/de/how-to/verify-a-release/#ein-server-image-verifizieren) für Desktop-ISO-, QCOW2- und OVA-Tabellen.

## 2. Interaktiv oder über Antwortdatei-Träger bereitstellen

Sie können die Appliance interaktiv einrichten oder einen unbeaufsichtigten Konfigurationsträger mitgeben:

- **Interaktiver ISO- / Hypervisor-Start:** Starten Sie `olivares-appliance-server-amd64.iso` auf Bare Metal, Hyper-V (Generation 2, UEFI, mindestens 2 vCPUs, 2 GiB RAM, 12 GiB Datenträger) oder VMware Workstation (UEFI, Bridged-Adapter). Vergeben Sie ein Root-Passwort oder lassen Sie Root gesperrt und nutzen Sie das Administratorkonto; ein leerer Hostname wird zu `olivares`.
- **Unbeaufsichtigte ISO (Kickstart-Träger):** Hängen Sie ein `OEMDRV`-Volume mit Ihrer Kickstart-Datei (`ks.cfg`) ein oder übergeben Sie `inst.ks=<url-or-device>` auf der Kernel-Startzeile, um Hostname, Netzwerk, Partitionierung und erste Einträge in `/etc/olivares/olivares.env` zu setzen.
- **VM-Abbilder (cloud-init-Seed-Träger):** Hängen Sie beim Start von QCOW2- oder OVA-Abbildern eine `cidata`-NoCloud-Seed-ISO (`user-data` und `meta-data`) ein, um Hostname, SSH-Schlüssel und `/etc/olivares/olivares.env` vor dem ersten Start festzulegen.

Deklarieren Sie vor dem ersten Start die öffentliche Server-URL in `/etc/olivares/olivares.env`, wenn Benutzer die Konsole über einen DNS-Namen statt des reinen Hostnamens öffnen:

```ini
OLIVARES_PUBLIC_URL=https://ai.example.lan:8443
```

Öffnen Sie die benötigten Firewall-Ports (`8443/tcp` für Konsole und API, `8444/tcp` für den gRPC-Collector-Listener; auf dem Olivares AI Server-Abbild leitet die Firewall zusätzlich `443/tcp` auf `8443/tcp` um):

```sh
sudo firewall-cmd --permanent --add-service=olivares
sudo firewall-cmd --reload
```

Erzeugen Sie das einmalige First-Boot-Setup-Token in einer Root-Shell auf der Appliance und lösen Sie es im Browser eines zweiten Rechners unter `https://<address>:8443` ein:

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

## 3. SELinux-Modus Enforcing und Host-Abschottung prüfen

Olivares AI Server läuft auf AlmaLinux mit SELinux im Modus `Enforcing`, Policy `targeted` und dem Paket `olivares-selinux`. Prüfen Sie, ob SELinux aktiv erzwingt und das Policy-Paket installiert ist:

```sh
getenforce
sestatus
rpm -q olivares-selinux
```

`getenforce` muss `Enforcing` ausgeben. Auf SELinux-Enforcing-Hosts gilt:

- Registrierte Session-Ordner und NFS-Mounts (`olivares netfolder add`, Olivares AI Engineer) tragen das Label `olivares_workspace_t` (`system_u:object_r:olivares_workspace_t:s0`).
- Lokale Modell-Runtimes auf Loopback sind auf den Ports `11434` (Ollama), `1234` (LM Studio), `8000` (vLLM) und `8080` (`llama-server`) erlaubt. Für einen anderen Port setzen Sie das Label einmalig als Root:

  ```sh
  sudo semanage port -l | awk -v p=11435 -v t=tcp '$2==t && $1 !~ /(reserved|ephemeral)_port_t$/ {for (i=3; i<=NF; i++) {split($i, r, /[-,]/); if (p>=r[1] && p<=(r[2] ? r[2] : r[1])) {print; n=1}}} END {exit (n || !NR)}' && sudo semanage port -a -t olivares_model_runtime_port_t -p tcp 11435
  ```

  Gibt der Befehl eine Zeile aus, trägt der Port bereits ein Label, und nichts wird geändert. Gehört dieses Label einem anderen Dienst, verwenden Sie einen anderen Port: Sonst könnte jener Dienst seinen Port verlieren.

Führen Sie `olivares doctor` als Root aus, um SELinux, Landlock-Abschottung, Secret-Store-Schlüssel und Firewall-Regeln zu prüfen:

```sh
sudo olivares doctor --data-dir /var/lib/olivares
```

## 4. TLS und ACME DNS-01 konfigurieren

Beim ersten Start erzeugt der Server eine eigene Zertifizierungsstelle (`Olivares AI local CA`) in `/var/lib/olivares` und stellt `/v1/server/ca.crt` sowie `/trust` bereit, damit Browser im Netz ihr vertrauen können.

Um die lokale CA durch ein Unternehmenszertifikat oder automatische ACME-DNS-01-Erneuerung zu ersetzen:

1. Aktivieren Sie **Einstellungen › Anmeldung › Zusätzliche Prüfung für administrative Aktionen** mit Authenticator-Code (`totp`) oder `passkey` (vor TLS- oder ACME-Änderungen erforderlich).
2. Speichern Sie die `https://`-Adresse des Servers unter **Einstellungen › Serveradresse** und melden Sie sich per CLI an (`olivares login`).
3. Laden Sie eine vorhandene PEM-Kette samt Schlüssel hoch oder richten Sie ACME DNS-01 ein (erneuert 30 Tage vor Ablauf ohne offenen öffentlichen Port):

   ```sh
   # Option A: Unternehmens- oder extern erneuertes Zertifikat hochladen
   olivares certificate show
   olivares certificate upload --cert chain.pem --key server-key.pem

   # Option B: automatisches ACME DNS-01 (Cloudflare-Beispiel; Token aus Datei)
   olivares certificate acme show
   olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt
   ```

Um jederzeit zur eigenen CA des Servers zurückzukehren, führen Sie `olivares certificate acme remove --yes` (falls ACME aktiv war) und `olivares certificate revert --yes` aus. Siehe [Port und Zertifikat ändern](/de/how-to/change-port-and-certificate/).

## 5. Edition aktivieren (optional)

Auf Olivares AI Server stuft die Lizenzaktivierung die Appliance von **Olivares AI Community** auf **Olivares AI Engineer** oder **Olivares AI Business** hoch, während `/var/lib/olivares` und `/etc/olivares/olivares.env` erhalten bleiben:

```sh
sudo olivares activate
```

Der Exit-Code `0` bedeutet, dass die Lizenz auf diesem Server eingerichtet ist. Solange der Paketkanal das lizenzierte Paket noch nicht liefert, läuft der Server mit **Olivares AI Community** weiter: Die Ausgabe sagt das und nennt den Grund und den nächsten Befehl, und `olivares-edition.service` versucht es alle sechs Stunden erneut. Ein fehlgeschlagener Wechsel endet mit einem anderen Exit-Code und nennt den Grund; die Lizenz bleibt eingerichtet.

Um später zu **Olivares AI Community** zurückzukehren, geben Sie die Lizenz frei (`sudo olivares deactivate`) und starten Sie den Editionsdienst der Appliance:

```sh
sudo olivares deactivate
sudo systemctl start olivares-edition.service
```

Siehe [Lizenz installieren](/de/how-to/install-a-license/) für Lizenzdateien (`olivares license install`) und PostgreSQL-Anforderungen.

## 6. Sichere In-Place-Upgrades mit DR-Snapshots

:::caution[Vor jedem Upgrade sichern]
`olivares dr backup` erstellt ein verschlüsseltes, Ledger-kontinuitätssicheres Disaster-Recovery-Bundle. Erstellen und prüfen Sie **vor** jedem Upgrade ein DR-Backup, da eine ältere Binärdatei ein neueres Core-Datenbankschema ablehnt.
:::

1. Melden Sie sich als Superadmin an (`sudo olivares login`) und erstellen Sie ein DR-Backup unter `/var/backups/olivares`:

   ```sh
   sudo install -d -m 0700 /var/backups/olivares
   sudo olivares dr backup \
     --data-dir /var/lib/olivares --engine sqlite \
     --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
     --passphrase-file /run/secrets/dr-passphrase
   sudo olivares dr verify \
     --in /var/backups/olivares/olivares-dr-<timestamp>.drbundle \
     --passphrase-file /run/secrets/dr-passphrase
   ```

2. Starten Sie den Appliance-Updater. Ein direktes `olivares upgrade` bricht auf Paket- und Appliance-Installationen mit Exit-Code `2` ab, damit der Paketmanager maßgeblich bleibt:

   ```sh
   # Licensed Olivares AI Engineer or Business builds only (without a license, this unit exits without updating):
   sudo systemctl start olivares-appliance-update.service

   # Community builds (unlicensed):
   sudo dnf upgrade
   ```

   Auf Systemd-RPM-Hosts legt das Upgrade zusätzlich einen lokalen Vor-Migrations-Snapshot unter `/var/lib/olivares/backups/pre-upgrade/` an (die letzten 3 Snapshots bleiben erhalten).

3. Prüfen Sie nach dem Neustart Version, Host-Zustand und Bereitschaft:

   ```sh
   olivares version
   sudo olivares doctor --data-dir /var/lib/olivares
   curl -fsS --cacert /var/lib/olivares/tls.crt https://127.0.0.1:8443/readyz
   ```

4. Falls ein Upgrade fehlschlägt, setzt `olivares upgrade rollback` (licensed route; uses the snapshot taken by `olivares-appliance-update.service`) auf Olivares AI Server Pakete und Daten auf den Stand vor dem letzten Update zurück, oder Sie stellen das Vor-Upgrade-DR-Bundle mit der vorherigen Version gemäß [Upgrade und Rollback](/de/how-to/upgrade-and-rollback/#rollback) und [Backup und Restore](/de/how-to/backup-and-restore/) wieder her.
