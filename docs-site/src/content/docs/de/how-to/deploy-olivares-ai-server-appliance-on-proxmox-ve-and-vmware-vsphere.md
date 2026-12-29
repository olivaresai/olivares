---
title: "Olivares AI Server-Appliance auf Proxmox VE und VMware vSphere bereitstellen"
description: >-
  Enterprise-Playbook zur Bereitstellung der virtuellen Olivares AI Server-Appliance
  (QCOW2 und OVA) auf Proxmox VE und VMware vSphere/ESXi mit UEFI, NoCloud-Cloud-Init-Seed,
  firewalld-Zonenisolation, SELinux-Prüfung sowie sicheren Upgrade- und Rollback-Verfahren.
---

Olivares AI Server ist ein installierbares AlmaLinux-10-Systemabbild, das die
Olivares AI-Engine, die Webkonsole, die SELinux-Richtlinie, firewalld-Zonen und
die Host-Verwaltung (Cockpit) bündelt. Das Abbild installiert Olivares AI
Community; das Einspielen einer Lizenz hebt die laufende Appliance ohne
Neuaufbau der virtuellen Maschine auf Olivares AI Engineer oder Olivares AI
Business an.

Dieses Playbook beschreibt die Bereitstellung des `server`-Profils auf
**Proxmox VE** (QCOW2-Festplattenabbild) und **VMware vSphere / ESXi**
(OVA-Archiv), die Integritätsprüfung der Artefakte vor dem Import, das Seeding
der Host- und Netzwerkkonfiguration per NoCloud-`cloud-init`, die
Nachstart-Prüfung von Dienststatus und SELinux-Durchsetzung, die Abgrenzung von
Hypervisor-Snapshots gegenüber anwendungskonsistenten DR-Backups sowie sichere
Upgrades und Rollbacks.

## Voraussetzungen und Dimensionierung

Prüfen Sie die Hardware-, Firmware- und Netzwerkanforderungen vor dem Import
eines Abbilds.

| Anforderung | Minimum / Standard | Produktionsempfehlung | Hinweise |
|---|---|---|---|
| CPU-Architektur | x86-64-v3 (AlmaLinux-10-Basislinie) | Host-CPU-Passthrough (`host` auf Proxmox; kompatibler EVC-Modus auf vSphere) | Für AlmaLinux 10 erforderlich; generisches `kvm64` startet nicht |
| vCPU | 2 vCPU | 4-8 vCPU | Entspricht mindestens dem OVA-Standard (`2 vCPU`) |
| Arbeitsspeicher | 4096 MiB (4 GiB) | 8-16 GiB | Bei lokalem PostgreSQL oder hohem Audit-Aufkommen erhöhen |
| Systemdatenträger | 12 GiB virtueller Datenträger (Auslieferungsgröße) | 40-100 GiB Thin-Provisioned | `cloud-init` (`growpart` und `resize_rootfs`) vergrößert das Root-Dateisystem beim ersten Start |
| Backup-Datenträger (optional) | Keiner | Dedizierter virtueller Datenträger (ext4) | Einbindung unter `/mnt/olivares-backups/<filesystem-uuid>` mit SELinux-Kontext |
| Firmware | UEFI (mit BIOS-Fallback auf dem Datenträger) | OVMF UEFI / vSphere EFI + Secure Boot | OVA fordert `efi` mit `uefi.secureBoot.enabled=true` an |
| Netzwerkschnittstelle | DHCP auf `eth0` | Statische IP in dediziertem Verwaltungs-/Dienst-VLAN | Festplattenabbilder deaktivieren vorhersagbare Namen (`net.ifnames=0` → `eth0`, `eth1`) |
| Zeitsynchronisation | UTC | UTC mit internen NTP-Servern | In `answers.json` hinterlegt (`host.time.timezone`, `host.time.servers`) |

### Netzwerkports und firewalld-Zonen

Die Appliance erzwingt `firewalld` ab dem ersten Start und verweigert den Start
des Produkts, wenn `firewalld` inaktiv oder `nftables.service` aktiviert ist.

| Port / Protokoll | Dienst | Standard-firewalld-Zone | Zugriffsbereich |
|---|---|---|---|
| `22/tcp` | SSH | `olivares` | Host-Administration (SSH-Schlüssel bei Seed erforderlich) |
| `443/tcp` | Produktkonsole und API (weitergeleitet an `8443`) | `olivares` | HTTPS-Verkehr für Administratoren und Clients |
| `8443/tcp` | Produktkonsole, API und `/setup` | `olivares` | Direkter HTTPS-Port (änderbar über `olivares admin address --port`) |
| `8444/tcp` | Produkt-gRPC-API | `olivares` | gRPC-Verkehr für Clients und Integrationen |
| `5353/udp` | mDNS (`avahi`) | `olivares` | LAN-Erkennung über `<hostname>.local` |
| `9090/tcp` | Cockpit-Host-Administration | `olivares-management` | Standardmäßig geschlossen, bis eine Schnittstelle an `olivares-management` gebunden wird |

## 1. Appliance-Abbild herunterladen und prüfen

Laden Sie das Zielabbild und die Datei `SHA256SUMS-server` desselben Releases
von [downloads.olivares.ai/server/](https://downloads.olivares.ai/server/)
herunter (oder nutzen Sie die Links in den GitHub-Release-Notes).

- **Proxmox VE / KVM**: `olivares-appliance-server-amd64.qcow2`
- **VMware vSphere / ESXi**: `olivares-appliance-server-amd64.ova`
- **Interaktiver Installer (Bare Metal oder VM)**: `olivares-appliance-server-amd64.iso`

Prüfen Sie die heruntergeladene Datei gegen `SHA256SUMS-server`, bevor Sie sie
auf Ihren Hypervisor übertragen:

```bash
set -euo pipefail
IMAGE=olivares-appliance-server-amd64.qcow2   # oder olivares-appliance-server-amd64.ova
awk -v img="$IMAGE" '$2 == img { print; found = 1 } END { if (!found) { print img " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Fahren Sie nur fort, wenn `sha256sum` `OK` meldet. Zur Verifikation von
Olivares AI-Release-Binärdateien, Paketen und Container-Images mit `cosign` und
SLSA-Provenance siehe [Heruntergeladenes prüfen](/de/how-to/verify-a-release/).

## 2. Antwortdokument und NoCloud-Seed vorbereiten

Beim ersten Start liest `olivares-appliance-firstboot.service` ein
`appliance-answers/v1`-JSON-Dokument aus genau einem Träger (NoCloud-Seed,
OVF-Eigenschaft, systemd-Credential oder `/etc/olivares-appliance/answers.json`).
Liefern zwei Träger widersprüchliche Dokumente, bricht der Erststart ab, statt
zu raten.

Erstellen Sie `answers.json` ausschließlich mit öffentlichen Host- und
Produkteinstellungen (niemals Passwörter oder private Schlüssel einbetten):

```json
{
  "schema_version": "appliance-answers/v1",
  "source": "nocloud",
  "host": {
    "owner": "cloud-init",
    "hostname": "olivares-prod.corp.example",
    "network": {
      "mode": "static",
      "interfaces": [
        {
          "name": "eth0",
          "addresses": ["10.20.30.40/24"],
          "gateway4": "10.20.30.1",
          "nameservers": ["10.20.30.10", "10.20.30.11"]
        }
      ]
    },
    "time": {
      "timezone": "UTC",
      "servers": ["ntp1.corp.example", "ntp2.corp.example"]
    },
    "ssh_authorized_keys": [
      "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExamplePublicKeyMaterialOnly"
    ],
    "management_interfaces": ["eth0"]
  },
  "product": {
    "storage_profile": "single-node-prod",
    "public_console_url": "https://olivares-prod.corp.example:8443",
    "update_channel": "stable",
    "node_role": "control"
  }
}
```

Wichtige Validierungsregeln beim Erststart:

- **`ssh_authorized_keys`**: Geben Sie nur `ssh-ed25519 <base64-key>` **ohne
  nachgestellten Kommentar** und ohne Optionen an. Jeder aufgeführte Schlüssel
  muss zudem für `root` oder einen in `user-data` angelegten `wheel`-Benutzer
  autorisiert sein.
- **`public_console_url`**: Verwenden Sie einen vollqualifizierten Domainnamen
  (oder `<name>.local` im LAN), da WebAuthn-Passkeys nicht an einen einlabeligen
  Hostnamen gebunden werden können.
- **`management_interfaces`**: Nennen Sie die Schnittstelle (`eth0` oder eine
  dedizierte Management-NIC `eth1`), über die Cockpit auf Port `9090` erreichbar
  sein soll. Lassen Sie das Feld weg, um Port `9090` geschlossen zu halten und
  Cockpit per SSH-Tunnel zu nutzen.
- **Statisches Netzwerk**: `answers.json` deklariert den erwarteten statischen
  Zustand, `cloud-init` wendet ihn jedoch an. Sie müssen eine passende Datei
  `network-config` im Seed mitliefern; andernfalls verweigert der Erststart mit
  `static_network_source_missing`.

Kodieren Sie `answers.json` einzeilig in Base64:

```bash
ANSWERS_B64=$(base64 -w0 answers.json)
```

Erstellen Sie `user-data`, `meta-data` und `network-config` in einem
Arbeitsverzeichnis:

```yaml
# user-data
#cloud-config
hostname: olivares-prod
fqdn: olivares-prod.corp.example
prefer_fqdn_over_hostname: true
users:
  - name: opsadmin
    groups: [wheel]
    shell: /bin/bash
    lock_passwd: true
    ssh_authorized_keys:
      - ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExamplePublicKeyMaterialOnly
write_files:
  - path: /etc/olivares-appliance/carriers/nocloud.json
    owner: root:root
    permissions: '0600'
    encoding: b64
    content: REPLACE_WITH_ANSWERS_B64
```

```yaml
# meta-data
instance-id: olivares-prod-01
local-hostname: olivares-prod.corp.example
```

```yaml
# network-config
version: 2
ethernets:
  eth0:
    dhcp4: false
    addresses:
      - 10.20.30.40/24
    routes:
      - to: default
        via: 10.20.30.1
    nameservers:
      addresses:
        - 10.20.30.10
        - 10.20.30.11
```

Erzeugen Sie ein NoCloud-ISO mit der Datenträgerbezeichnung `cidata` (identisch
für Proxmox VE und VMware vSphere):

```bash
sed -i "s|REPLACE_WITH_ANSWERS_B64|${ANSWERS_B64}|" user-data
genisoimage -output olivares-seed.iso -volid cidata -joliet -rock \
  user-data meta-data network-config
```

:::note[Bereitstellung ohne Seed]
Starten Sie QCOW2 oder OVA ohne Seed, verwendet die Appliance Standardwerte
(`hostname: olivares`, `https://olivares.local:8443`, DHCP, keine
Management-Schnittstelle, kein SSH-Schlüssel) und zeigt ein Einmal-Setup-Token
auf `tty1` an (niemals auf der seriellen Konsole `ttyS0`). Der Einrichtungsassistent
unter `https://<adresse>:8443/setup` legt dann sowohl den Produktadministrator
als auch das `wheel`-Hostkonto an.
:::

## 3. Bereitstellung auf Proxmox VE (QCOW2)

Laden Sie `olivares-appliance-server-amd64.qcow2` und `olivares-seed.iso` auf
Ihren Proxmox-Knoten hoch (z. B. nach `/var/lib/vz/template/iso/` für das
Seed-ISO und einen Staging-Pfad für die QCOW2-Datei).

Führen Sie die folgenden Befehle auf dem Proxmox-VE-Host aus und ersetzen Sie
`VMID`, Speicherpool (`local-lvm`), Bridge (`vmbr0`) und VLAN-Tag (`20`):

```bash
VMID=410
STORAGE=local-lvm
BRIDGE=vmbr0
VLAN_TAG=20

# 1. VM mit Host-CPU-Modell, OVMF-UEFI, VirtIO-SCSI und VirtIO-NIC anlegen
qm create "$VMID" \
  --name olivares-prod \
  --ostype l26 \
  --machine q35 \
  --cpu host \
  --cores 4 \
  --memory 8192 \
  --bios ovmf \
  --efidisk0 "${STORAGE}:1,efitype=4m,pre-enrolled-keys=1" \
  --scsihw virtio-scsi-single \
  --net0 "virtio,bridge=${BRIDGE},tag=${VLAN_TAG},firewall=1" \
  --serial0 socket \
  --vga std \
  --agent enabled=0

# 2. Verifiziertes QCOW2-Abbild importieren und als scsi0 einhängen
qm importdisk "$VMID" /root/olivares-appliance-server-amd64.qcow2 "$STORAGE" --format raw
qm set "$VMID" --scsi0 "${STORAGE}:vm-${VMID}-disk-1,discard=on,iothread=1"
qm set "$VMID" --boot order=scsi0

# 3. Systemdatenträger vor dem ersten Start von 12 GiB auf 60 GiB erweitern
qm disk resize "$VMID" scsi0 60G

# 4. NoCloud-cidata-Seed-ISO anhängen
qm set "$VMID" --ide2 local:iso/olivares-seed.iso,media=cdrom

# 5. Appliance starten
qm start "$VMID"
```

Optional: Fügen Sie einen zweiten VirtIO-SCSI-Datenträger (`scsi1`) für lokale
DR-Bundles hinzu. Formatieren Sie ihn im Gastsystem (oder über Cockpit Storage)
mit `ext4`, binden Sie ihn unter `/mnt/olivares-backups/<filesystem-uuid>` mit
den Optionen `nofail,nodev,nosuid,noexec,context=system_u:object_r:olivares_backups_t:s0`
und Eigentümer `olivares:olivares` (`0700`) ein und registrieren Sie ihn mit
`olivares dr target /mnt/olivares-backups/<filesystem-uuid>`.

Wenn Sie Cockpit in ein separates Management-VLAN auslagern, fügen Sie eine
zweite NIC hinzu (`--net1 virtio,bridge=vmbr0,tag=<mgmt-vlan>,firewall=1`) und
tragen Sie `"eth1"` unter `host.management_interfaces` ein.

## 4. Bereitstellung auf VMware vSphere und ESXi (OVA)

Das veröffentlichte OVA (`olivares-appliance-server-amd64.ova`) nutzt die
virtuelle Hardware `vmx-13`, UEFI-Firmware mit aktiviertem Secure Boot, 2 vCPU
und 4096 MiB RAM als Standard und deklariert die OVF-Eigenschaft
`olivares-appliance-answers`.

### Option A: Bereitstellung mit `ovftool` (reproduzierbare Automatisierung)

```bash
ovftool \
  --acceptAllEulas \
  --diskMode=thin \
  --datastore="vsanDatastore" \
  --network="VLAN20-Olivares-Prod" \
  --name="olivares-prod" \
  --numberOfCpus:olivares-prod=4 \
  --memorySize:olivares-prod=8192 \
  olivares-appliance-server-amd64.ova \
  "vi://administrator%40vsphere.local@vcenter.corp.example/Datacenter/host/Cluster01"
```

### Option B: Bereitstellung über den vSphere Client

1. Klicken Sie mit der rechten Maustaste auf Ihren Cluster oder ESXi-Host und
   wählen Sie **OVF-Vorlage bereitstellen**.
2. Wählen Sie die geprüfte Datei `olivares-appliance-server-amd64.ova`.
3. Wählen Sie Thin-Provisioning-Speicher und ordnen Sie den Netzwerkadapter
   Ihrer isolierten Dienst-VLAN-Portgruppe zu.
4. Öffnen Sie vor dem Einschalten der VM **Einstellungen bearbeiten**:
   - Prüfen Sie unter **VM-Optionen › Startoptionen › Firmware**, dass **EFI**
     mit aktiviertem **Secure Boot** eingestellt ist.
   - Vergewissern Sie sich, dass der Netzwerkadapter **VMXNET 3** ist (und fügen
     Sie bei Bedarf einen zweiten VMXNET-3-Adapter in Ihrem Management-VLAN für
     `eth1` / Cockpit hinzu).
   - Vergrößern Sie Festplatte 1 von `12 GB` auf `60 GB` (oder Ihre
     Produktionsgröße).
   - Laden Sie `olivares-seed.iso` in einen Datenspeicher hoch und verbinden Sie
     es mit dem CD/DVD-Laufwerk der VM (**Beim Einschalten verbinden**
     aktivieren).
5. Schalten Sie die VM ein.

:::caution[OVF-Eigenschaft vs. NoCloud-ISO unter vSphere]
Der Erststart liest die OVF-Eigenschaft `olivares-appliance-answers` über
`vmtoolsd`. Da das Basisrezept der Appliance keine VMware Tools bündelt,
hängen Sie das NoCloud-`cidata`-ISO (`olivares-seed.iso`) als CD-ROM ein, damit
der Erststart Ihr Antwortdokument und die statische Netzwerkkonfiguration
zuverlässig ohne `vmtoolsd` erhält.
:::

## 5. Nachstart-Prüfung und TLS-Bootstrap

Melden Sie sich nach Abschluss des Erststarts (in der Regel 1-2 Minuten) per
SSH als angelegter `wheel`-Administrator an (`ssh opsadmin@10.20.30.40`) und
prüfen Sie jedes Subsystem, bevor Sie die Konsole freigeben.

| Prüfung | Befehl | Erwartetes Ergebnis |
|---|---|---|
| Erststart-Status | `sudo appliance-firstboot status` | Exit-Code `0` (`ready`); `1` = abgelehnt, `2` = ausstehend |
| Erststart-Journal | `journalctl -u olivares-appliance-firstboot --no-pager` | Keine Fehler; Antworten geprüft und Produkt gestartet |
| Olivares-Dienst | `sudo systemctl is-active olivares` | `active` |
| Systemdiagnose | `sudo olivares doctor` | Bestandene Prüfungen für Laufzeit, Speicher und Firewall |
| SELinux-Modus | `getenforce` | `Enforcing` |
| Firewalld-Zonen | `sudo firewall-cmd --get-active-zones` | `eth0` (oder `eth1`) an die erwartete Zone `olivares` / `olivares-management` gebunden |
| Wachstum der Root-Partition | `df -h /` | Spiegelt die vergrößerte virtuelle Festplatte wider (z. B. `60G`) |
| Konsolen-TLS-CA | `openssl x509 -in /var/lib/olivares/tls.crt.ca -noout -fingerprint -sha256` | Stimmt mit dem auf `tty1` angezeigten SHA-256-Fingerabdruck überein |

Lesen Sie das Einmal-Setup-Token aus (nur root):

```bash
sudo cat /var/lib/olivares-appliance/setup-token
```

Öffnen Sie `https://olivares-prod.corp.example:8443/setup` (oder
`https://olivares-prod.corp.example/setup`), vergleichen Sie den
CA-Fingerabdruck mit der Ausgabe oben, geben Sie das Setup-Token ein und legen
Sie den ersten Produktadministrator an. Um die lokale CA der Appliance durch
Ihre Unternehmens-PKI zu ersetzen, laden Sie Ihre Zertifikatskette unter
**Einstellungen › Serveradresse › Zertifikat** hoch (oder folgen Sie
[Port und Zertifikat ändern](/de/how-to/change-port-and-certificate/)).

Trennen Sie die CD-ROM `olivares-seed.iso`, sobald der Erststart abgeschlossen
und verifiziert ist.

## 6. VM-Snapshots vs. anwendungskonsistente Backups

Hypervisor-Snapshots (Proxmox `qm snapshot` oder VMware-vSphere-Snapshots)
sichern Festplattenblöcke zu einem Zeitpunkt, keinen anwendungskonsistenten
Ledger-Zustand.

- **Verlassen Sie sich niemals auf VM-Snapshots als primäres Backup.** Ein
  absturz-konsistenter Snapshot während aktiver Schreibvorgänge der Engine oder
  von PostgreSQL kann unvollständige WAL-Zustände hinterlassen oder
  Off-Box-Prüfungen der Ledger-Kontinuität verfehlen.
- **Erstellen Sie immer ein verschlüsseltes DR-Bundle** mit `olivares dr backup`
  (und spiegeln Sie es extern in S3/MinIO/Ceph mit Object Lock) vor jedem
  Upgrade oder Wartungsfenster. Siehe
  [Sichern und wiederherstellen](/de/how-to/backup-and-restore/).
- **Klonen Sie niemals eine laufende Appliance ohne neue `/etc/machine-id`.**
  Olivares AI identifiziert lizenzierte Hosts anhand von `/etc/machine-id`.
  Setzen Sie die Maschinen-ID zurück, bevor Sie ein Bundle auf einem Klon
  wiederherstellen:

  ```bash
  sudo rm /etc/machine-id
  sudo systemd-machine-id-setup
  ```

## 7. Sicheres Upgrade und Rollback

Sicherheitsupdates für AlmaLinux werden automatisch über `dnf-automatic`
eingespielt; `olivares*`-Pakete sind dabei ausdrücklich ausgenommen, sodass
Produkt-Upgrades unter Ihrer Kontrolle bleiben.

1. **Erstellen Sie ein Pre-Upgrade-DR-Backup** und prüfen Sie es mit
   `olivares dr verify`, bevor Sie Änderungen an der Appliance vornehmen.
2. **Lizenzierte Appliance (Engineer / Business)**: Starten Sie die
   Appliance-Update-Unit. Sie stoppt die Engine, erstellt einen schreibgeschützten
   Snapshot von `/var/lib/olivares`, behält die ersetzten Pakete auf, führt das
   Upgrade durch und startet den Dienst neu (bei 95 % oder mehr Belegung des
   Datenvolumens verweigert sie die Ausführung):

   ```bash
   sudo systemctl start olivares-appliance-update.service
   journalctl -u olivares-appliance-update.service --no-pager
   ```

   So setzen Sie ein lizenziertes Appliance-Update auf den Pre-Update-Snapshot
   und die aufbewahrten Pakete zurück (Schreibvorgänge seit dem Upgrade gehen
   verloren):

   ```bash
   sudo systemctl start olivares-appliance-rollback.service
   ```

3. **Community-Appliance (ohne Lizenz)**: Aktualisieren Sie über das signierte
   öffentliche RPM-Repository (`sudo dnf upgrade`) und prüfen Sie anschließend
   `sudo systemctl is-active olivares` und `sudo olivares doctor`. Da der
   öffentliche RPM-Pfad keinen lizenzierten Volume-Snapshot anlegt, erfordert die
   Rückkehr auf eine ältere Version nach einer Schemamigration die
   Wiederherstellung Ihres Pre-Upgrade-`olivares dr`-Bundles.

## Fehlerbehebung

| Symptom | Wahrscheinliche Ursache | Lösung |
|---|---|---|
| VM stürzt beim Start sofort ab (Kernel-Panic) | CPU-Modell stellt keine x86-64-v3-Befehle bereit | CPU-Typ auf `host` unter Proxmox VE setzen oder eine x86-64-v3-kompatible EVC-Basislinie in vSphere aktivieren |
| `appliance-firstboot status` endet mit `1` und `network_owner_unmeasured` | Keine aktive Netzwerkverbindung beim ersten Start | Bridge-/VLAN-Portgruppenzuordnung und Link-Status prüfen, danach VM neu starten |
| `static_network_source_missing` im Erststart-Journal | `answers.json` setzt `static` ohne passende `network-config` für cloud-init | `network-config` in `olivares-seed.iso` aufnehmen, `sudo appliance-firstboot reconcile` ausführen und `olivares-appliance-firstboot.service` neu starten |
| Erststart lehnt SSH-Schlüssel ab | Nachgestellter Kommentar oder nicht unterstützter Algorithmus in `host.ssh_authorized_keys` | `ssh-ed25519 <base64>` ohne Kommentar verwenden und denselben Schlüssel unter `users:` in `user-data` eintragen |
| Cockpit (`:9090`) lehnt Verbindung ab | Keine Schnittstelle an `olivares-management` gebunden | Per `ssh -L 9090:127.0.0.1:9090 opsadmin@<ip>` verbinden oder Management-NIC mit `sudo firewall-cmd --permanent --zone=olivares-management --change-interface=eth1 && sudo firewall-cmd --reload` binden |
| Geänderter Seed wird bei späterem Start abgewiesen | Erststart hat frühere Antworten bereits gespeichert | `sudo appliance-firstboot reconcile` und `sudo systemctl start olivares-appliance-firstboot.service` ausführen, solange das Produkt noch nicht läuft |
