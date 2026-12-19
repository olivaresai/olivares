---
title: "Olivares AI auf KVM/libvirt mit SR-IOV und VFIO-GPU-Passthrough bereitstellen"
description: >-
  Härten Sie Bare-Metal-Linux-KVM/QEMU-(libvirt)-Hosts für selbst gehostete
  Olivares AI-VMs mit IOMMU/VFIO-GPU-Passthrough für lokale Inferenz,
  SR-IOV/MACVTAP-Netzwerkisolation, sVirt-SELinux-Confinement und verschlüsseltem qcow2/LUKS-Speicher.
---

Der Betrieb von selbst gehostetem Olivares AI in gehärteten KVM/QEMU-VMs auf
Bare-Metal-Linux verbindet strenge Hypervisor-Isolation mit direktem GPU-
und Netzwerk-Passthrough. Durch die Trennung von Hypervisor-Management-Ebene,
Olivares AI-Steuerungsebene und dedizierten lokalen Inferenz-Runtimes begrenzen
Sie den Blast Radius über Rechenleistung, PCIe-Geräte, Netzwerkschnittstellen
und persistenten Speicher hinweg.

Dieses Playbook beschreibt IOMMU/VFIO-GPU-Passthrough, SR-IOV- und
MACVTAP-Netzwerkisolation, sVirt-SELinux-Confinement, LUKS-verschlüsselte
Backing-Volumes und die Härtung von Olivares AI innerhalb der Gast-VM.

:::note[Betriebsgrenze]
Olivares AI läuft in der Gast-VM als reguläres selbst gehostetes
Linux-Deployment (signiertes Paket, statisches Binary oder Container) und
liefert keinen eigenen `libvirt`-Treiber oder Hypervisor-Plugin aus. Die
folgenden Hypervisor-Kontrollen nutzen Standardmechanismen von Linux KVM, QEMU,
`libvirt`, VFIO, SR-IOV, SELinux sVirt und LUKS zur Isolation der Gastumgebung.
:::

## 1. Referenzarchitektur und Trennung des Blast Radius

Halten Sie den Bare-Metal-Hypervisor minimal: Betreiben Sie auf dem Host nur
KVM, `libvirtd`, Host-Monitoring und Speicherverschlüsselung. Führen Sie
niemals nutzerseitige Dienste, Inferenzmodelle oder unprivilegierte Workloads
direkt auf dem Hypervisor aus.

| Schicht | Aufgabe | Isolationskontrolle | Vorteil für den Blast Radius |
|---|---|---|---|
| **Bare-Metal-KVM-Host** | Hypervisor-Scheduling, IOMMU, SR-IOV-PF-Verwaltung, LUKS-Entsperrung | Dediziertes Out-of-Band-Management-VLAN, minimale Pakete, SELinux enforcing | Eine Kompromittierung im Gast erreicht weder Host-Management-Sockets noch Nachbar-VMs |
| **Olivares AI-Control-Plane-VM** | Betreibt `olivares.service` (`:8443` HTTPS, `:8444` gRPC) und `/var/lib/olivares` | Dedizierte SR-IOV-VF oder MACVTAP-VLAN, sVirt-MCS-Label, verschlüsselter Datenträger | Trennt Audit-Signierschlüssel, TLS-Material und Governance-Ledger von Inferenz-Workloads |
| **Dedizierte lokale Inferenz-VM (optional)** | Betreibt lokale LLM-/Embedding-Runtimes auf durchgereichter GPU | Exklusive `vfio-pci`-IOMMU-Gruppe, separates VLAN, kein Zugriff auf Olivares AI-Hostschlüssel | Fehler im GPU-Treiber oder Modell-Runtime bleiben auf den Inferenz-Gast begrenzt |
| **Backing-Speicher** | Persistente VM-Images und `/var/lib/olivares` | Host-seitiges LUKS2/dm-crypt oder `libvirt`-LUKS-Volumes + Gast-LUKS | Schützt ruhende Daten gegen physischen Diebstahl oder ausgemusterte Datenträger |

Die übergreifenden Vertrauensgrenzen von Olivares AI beschreiben das
[Sicherheitsmodell](/de/explanation/security/security-model/) und das
[Bedrohungsmodell](/de/explanation/security/threat-model/).

## 2. IOMMU aktivieren und GPUs an `vfio-pci` binden

Das Durchreichen einer physischen GPU an eine dedizierte lokale Inferenz-VM
ermöglicht direkten PCIe-Zugriff im Gast und verhindert, dass der Host-Kernel
Hersteller-GPU-Treiber für dieses Gerät lädt.

### Schritt 1: IOMMU im Host-Kernel aktivieren

Ergänzen Sie `GRUB_CMDLINE_LINUX` in `/etc/default/grub`:

- **Intel-CPUs:** `intel_iommu=on iommu=pt`
- **AMD-CPUs:** `amd_iommu=on iommu=pt`

Erzeugen Sie die GRUB-Konfiguration neu und starten Sie neu:

```bash
# RHEL / AlmaLinux / Rocky Linux
sudo grub2-mkconfig -o /boot/grub2/grub.cfg
# Ubuntu / Debian
sudo update-grub
sudo systemctl reboot
```

### Schritt 2: IOMMU-Gruppenisolation prüfen

Stellen Sie sicher, dass Ziel-GPU und zugehörige Audiofunktion in einer
sauberen IOMMU-Gruppe ohne fremde Host-Geräte liegen:

```bash
for g in $(find /sys/kernel/iommu_groups/* -maxdepth 0 -type d | sort -V); do
  echo "IOMMU Group ${g##*/}:"
  for d in "$g"/devices/*; do
    echo -e "\t$(lspci -nns "${d##*/}")"
  done
done
```

### Schritt 3: GPU an `vfio-pci` binden

Notieren Sie die PCI-Vendor:Device-IDs (z. B. `10de:26b1,10de:22ba`) und binden
Sie sie vor dem Laden von Hersteller-Treibern an `vfio-pci`:

```bash
cat <<'EOF' | sudo tee /etc/modprobe.d/vfio.conf
options vfio-pci ids=10de:26b1,10de:22ba
softdep nouveau pre: vfio-pci
softdep nvidia pre: vfio-pci
softdep amdgpu pre: vfio-pci
EOF

# Initramfs neu erzeugen (RHEL/AlmaLinux/Rocky)
sudo dracut --force
# Oder unter Ubuntu/Debian: sudo update-initramfs -u
```

Prüfen Sie nach dem Neustart, dass `vfio-pci` aktiv ist:

```bash
lspci -nnk -d 10de:26b1
```

Binden Sie das PCI-Gerät im `libvirt`-Domain-XML der Inferenz-VM ein:

```xml
<hostdev mode='subsystem' type='pci' managed='yes'>
  <source>
    <address domain='0x0000' bus='0x41' slot='0x00' function='0x0'/>
  </source>
</hostdev>
```

## 3. Gast-Netzwerke mit SR-IOV und MACVTAP isolieren

Verbinden Sie Olivares AI-Gäste niemals mit derselben Linux-Bridge, die
Hypervisor-SSH oder IPMI-Management-Verkehr transportiert.

### Option A: SR-IOV Virtual Functions (empfohlen für Bare Metal)

Aktivieren Sie Virtual Functions auf der physischen NIC, weisen Sie ein
dediziertes VLAN zu, aktivieren Sie Anti-Spoofing und lassen Sie `trust off`,
damit der Gast sein VLAN-Tag nicht ändern kann:

```bash
echo 4 | sudo tee /sys/class/net/ens1f0/device/sriov_numvfs
sudo ip link set ens1f0 vf 0 vlan 210 spoofchk on trust off
```

Binden Sie die VF direkt im `libvirt`-XML des Olivares AI-Gasts ein:

```xml
<interface type='hostdev' managed='yes'>
  <source>
    <address type='pci' domain='0x0000' bus='0x18' slot='0x10' function='0x0'/>
  </source>
  <vlan>
    <tag id='210'/>
  </vlan>
</interface>
```

### Option B: MACVTAP im `private`-Modus

Falls die NIC kein SR-IOV unterstützt, nutzen Sie MACVTAP im Modus `private`
auf einem dedizierten VLAN-Subinterface (`ens1f0.210`), sodass Gäste den
Hypervisor nicht direkt über die Datenschnittstelle erreichen:

```xml
<interface type='direct'>
  <source dev='ens1f0.210' mode='private'/>
  <model type='virtio'/>
</interface>
```

Konfigurieren Sie Firewall-Regeln für `:8443` (HTTPS) und `:8444` (gRPC) gemäß
[In Ihrem Netzwerk installieren](/de/how-to/install-on-your-network/).

## 4. sVirt-SELinux-Confinement durchsetzen

sVirt kombiniert KVM mit SELinux Multi-Category Security (MCS), sodass jeder
QEMU-Prozess ein eindeutiges Kategorienpaar erhält (z. B.
`svirt_t:s0:c112,c409`). Selbst bei einem Ausbruch aus QEMU blockiert SELinux
den Zugriff auf Disk-Images oder `/dev/vfio/*`-Geräteknoten anderer VMs.

Prüfen Sie `/etc/libvirt/qemu.conf`:

```ini
security_driver = "selinux"
security_default_confined = 1
security_require_confined = 1
dynamic_ownership = 1
```

Stellen Sie im Domain-XML dynamisches SELinux-Labeling sicher:

```xml
<seclabel type='dynamic' model='selinux' relabel='yes'/>
```

Prüfen Sie laufende QEMU-Prozesslabels auf dem Host:

```bash
ps -eZ | grep qemu-kvm
```

Jede laufende VM muss unter `svirt_t` mit einem eindeutigen `cX,cY`-Paar laufen.

## 5. Gast-Speicher mit LUKS und `qcow2` verschlüsseln

Das Datenverzeichnis von Olivares AI (`/var/lib/olivares`) enthält Datenbank,
Ed25519-Audit-Signierschlüssel und TLS-Material. Schützen Sie es ruhend durch
mehrschichtige Verschlüsselung:

1. **Host-seitiges LUKS2-Volume:** Legen Sie VM-Images auf einem
   Host-LUKS2-Volume (`dm-crypt`) ab oder nutzen Sie LUKS-verschlüsselte
   `qcow2`-Images mit `virsh secret` (`0600`-Rechte).
2. **Verschlüsseltes `qcow2`-Image anlegen:**

   ```bash
   qemu-img create -f qcow2 \
     --object secret,id=sec0,file=/etc/libvirt/secrets/olivares-disk.key,format=raw \
     -o encrypt.format=luks,encrypt.key-secret=sec0 \
     /var/lib/libvirt/images/olivares-ai.qcow2 100G
   ```

3. **Gast-seitiges LUKS für `/var/lib/olivares`:** Für maximale Trennung
   zwischen Hypervisor-Administratoren und Olivares AI-Betreibern verschlüsseln
   Sie das Blockgerät für `/var/lib/olivares` zusätzlich im Gast per LUKS.
4. **Off-Box-Disaster-Recovery:** Planen Sie regelmäßige `olivares dr backup`-
   Exporte außerhalb des Hosts ein; siehe
   [Sichern und wiederherstellen](/de/how-to/backup-and-restore/).

## 6. Olivares AI in der Gast-VM bereitstellen und härten

1. Installieren Sie Olivares AI aus dem signierten Paket-Repository gemäß
   [Aus einem Paket installieren](/de/how-to/install-from-packages/) oder
   [Olivares AI selbst hosten](/de/how-to/self-hosting/).
2. Lassen Sie TLS standardmäßig aktiviert, lösen Sie das einmalige Setup-Token
   ein und stellen Sie Ihren vertrauenswürdigen TLS-Ingress vor `:8443`.
3. Aktivieren Sie für entfernte Collectoren Mutual TLS via `--grpc-client-ca` (Olivares AI Business)
   auf `:8444`.
4. Wenden Sie die vollständige Checkliste unter
   [Ein Deployment härten](/de/how-to/security-hardening/) an.

## 7. Verifizierungs-Checkliste

- [ ] `dmesg | grep -iE 'DMAR|IOMMU'` bestätigt aktives IOMMU-Remapping auf dem Bare-Metal-Host.
- [ ] `lspci -nnk` bestätigt die Bindung der durchgereichten GPU an `vfio-pci` in einer isolierten IOMMU-Gruppe.
- [ ] `ip link show ens1f0` zeigt für die Olivares AI-VF das erwartete VLAN, `spoofchk on` und `trust off`.
- [ ] `ps -eZ | grep qemu` zeigt für jede VM `svirt_t` mit eindeutigen MCS-Kategorien bei `getenforce` = `Enforcing`.
- [ ] `cryptsetup status` / `qemu-img info` bestätigt aktive Datenträgerverschlüsselung.
- [ ] `systemctl is-active olivares` im Gast meldet `active` und das Hypervisor-Management-VLAN ist nicht erreichbar.

## 8. Fehlerbehebung

| Symptom | Wahrscheinliche Ursache | Lösung |
|---|---|---|
| VM startet nicht mit `group N is not viable` | Ein weiteres PCI-Gerät teilt sich die IOMMU-Gruppe der GPU und ist an einen Host-Treiber gebunden | GPU in einen CPU-direkten PCIe-Slot mit ACS-Unterstützung umsetzen; keine unsicheren `pcie_acs_override`-Patches in Produktion nutzen |
| GPU-Passthrough hängt beim zweiten VM-Start | GPU unterstützt keinen sauberen PCIe Function-Level Reset (FLR) | Hersteller-Reset-Werkzeug nutzen oder Host vor der Neuzuweisung der GPU neu starten |
| Keine Netzwerkverbindung über SR-IOV-VF | Switch-Trunk erlaubt das VF-VLAN nicht oder `spoofchk` verwirft eine abweichende MAC | VLAN-Tag auf dem Upstream-Switch prüfen und Gast-MAC mit dem `libvirt`-XML abgleichen |
| `libvirt` verweigert Disk-Zugriff mit SELinux-AVC | Backing-Image liegt außerhalb von `/var/lib/libvirt/images` ohne `virt_image_t`-Kontext | Image in den Standard-Pool verschieben oder `semanage fcontext` und `restorecon -Rv` anwenden |
| Verschlüsselte VM startet nicht unbeaufsichtigt | LUKS-Passphrase oder `virsh secret` beim Host-Boot nicht verfügbar | `virsh secret-list` und Dateirechte (`0600`, `root:root`) prüfen oder Tang/Clevis einrichten |

## Weiterführende Leitfäden

- [Ein Deployment härten](/de/how-to/security-hardening/)
- [Olivares AI selbst hosten](/de/how-to/self-hosting/)
- [Aus einem Paket installieren](/de/how-to/install-from-packages/)
- [Sichern und wiederherstellen](/de/how-to/backup-and-restore/)
- [Bedrohungsmodell](/de/explanation/security/threat-model/)
