---
title: "Deploy Olivares AI Server appliance on Proxmox VE and VMware vSphere"
description: >-
  Enterprise playbook for deploying the Olivares AI Server virtual appliance
  (QCOW2 and OVA) on Proxmox VE and VMware vSphere/ESXi with UEFI, NoCloud
  cloud-init seeding, firewalld zone isolation, SELinux verification, and safe
  upgrade and rollback procedures.
---

Olivares AI Server is an installable AlmaLinux 10 system image that bundles the
Olivares AI engine, web console, SELinux policy, firewalld zones, and host
management (Cockpit). The image installs Olivares AI Community; applying a
license upgrades the running appliance to Olivares AI Engineer or Olivares AI
Business without rebuilding the virtual machine.

This playbook covers deploying the `server` profile on **Proxmox VE** (QCOW2
disk image) and **VMware vSphere / ESXi** (OVA archive), verifying artifact
integrity before import, seeding host and network configuration with NoCloud
`cloud-init`, validating post-boot health and SELinux enforcement, separating
hypervisor snapshots from application-consistent disaster recovery backups, and
executing safe upgrades and rollbacks.

## Prerequisites and sizing

Review the hardware, firmware, and network requirements before importing an
image.

| Requirement | Minimum / Default | Production recommendation | Notes |
|---|---|---|---|
| CPU architecture | x86-64-v3 (AlmaLinux 10 baseline) | Host CPU passthrough (`host` on Proxmox; compatible EVC mode on vSphere) | Required for AlmaLinux 10; generic `kvm64` will not boot |
| vCPU | 2 vCPU | 4-8 vCPU | Matches OVA descriptor default (`2 vCPU`) at minimum |
| Memory | 4096 MiB (4 GiB) | 8-16 GiB | Increase when running PostgreSQL locally or high audit volume |
| System disk | 12 GiB virtual disk (shipped image size) | 40-100 GiB thin-provisioned | `cloud-init` (`growpart` and `resize_rootfs`) expands the root filesystem on first boot |
| Backup disk (optional) | None | Dedicated virtual disk (ext4) | Mounted at `/mnt/olivares-backups/<filesystem-uuid>` with SELinux context |
| Firmware | UEFI (with BIOS fallback on disk) | OVMF UEFI / vSphere EFI + Secure Boot | OVA requests `efi` with `uefi.secureBoot.enabled=true` |
| Network interface | DHCP on `eth0` | Static IP on dedicated management/service VLAN | Disk images use predictable kernel naming disabled (`net.ifnames=0` → `eth0`, `eth1`) |
| Time sync | UTC | UTC with internal NTP servers | Recorded in `answers.json` (`host.time.timezone`, `host.time.servers`) |

### Network ports and firewalld zones

The appliance enforces `firewalld` from first boot and refuses to start the
product if `firewalld` is inactive or `nftables.service` is enabled.

| Port / Protocol | Service | Default firewalld zone | Access scope |
|---|---|---|---|
| `22/tcp` | SSH | `olivares` | Host administration (SSH key required when seeded) |
| `443/tcp` | Product console and API (forwarded to `8443`) | `olivares` | Operator and client HTTPS traffic |
| `8443/tcp` | Product console, API, and `/setup` | `olivares` | Direct HTTPS port (changeable via `olivares admin address --port`) |
| `8444/tcp` | Product gRPC API | `olivares` | Client and integration gRPC traffic |
| `5353/udp` | mDNS (`avahi`) | `olivares` | LAN `<hostname>.local` discovery |
| `9090/tcp` | Cockpit host administration | `olivares-management` | Closed by default until an interface is bound to `olivares-management` |

## 1. Download and verify the appliance image

Download the target image and the `SHA256SUMS-server` file from the same release
at [downloads.olivares.ai/server/](https://downloads.olivares.ai/server/) (or
follow the links in the release notes on GitHub).

- **Proxmox VE / KVM**: `olivares-appliance-server-amd64.qcow2`
- **VMware vSphere / ESXi**: `olivares-appliance-server-amd64.ova`
- **Interactive installer (bare metal or VM)**: `olivares-appliance-server-amd64.iso`

Verify the downloaded file against `SHA256SUMS-server` before transferring it to
your hypervisor:

```bash
set -euo pipefail
IMAGE=olivares-appliance-server-amd64.qcow2   # or olivares-appliance-server-amd64.ova
awk -v img="$IMAGE" '$2 == img { print; found = 1 } END { if (!found) { print img " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Continue only if `sha256sum` prints `OK`. For verifying Olivares AI release
binaries, packages, and container images with `cosign` and SLSA provenance, see
[Verify what you downloaded](/how-to/verify-a-release/).

## 2. Prepare the answers document and NoCloud seed

On first boot, `olivares-appliance-firstboot.service` reads an
`appliance-answers/v1` JSON document from a single carrier (NoCloud seed, OVF
property, systemd credential, or `/etc/olivares-appliance/answers.json`). If two
carriers provide conflicting documents, first boot refuses to proceed rather
than guessing.

Create `answers.json` with public host and product settings only (never embed
passwords or private keys):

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

Key validation rules enforced by first boot:

- **`ssh_authorized_keys`**: supply only `ssh-ed25519 <base64-key>` with **no
  trailing comment** and no key options. Every listed key must also be
  authorized for `root` or a `wheel` user created in `user-data`.
- **`public_console_url`**: use a fully qualified domain name (or `<name>.local`
  on a LAN) because WebAuthn passkeys cannot be bound to a single-label
  hostname.
- **`management_interfaces`**: list the interface (`eth0` or a dedicated
  management NIC `eth1`) that should expose Cockpit on port `9090`. Omit this
  field to keep port `9090` closed and reach Cockpit over an SSH tunnel.
- **Static networking**: `answers.json` declares the expected static state, but
  `cloud-init` applies it. You must provide a matching `network-config` file in
  the seed; otherwise first boot refuses with `static_network_source_missing`.

Encode `answers.json` on a single line:

```bash
ANSWERS_B64=$(base64 -w0 answers.json)
```

Create `user-data`, `meta-data`, and `network-config` in a staging directory:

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

Build a NoCloud ISO labeled `cidata` (works identically on Proxmox VE and
VMware vSphere):

```bash
sed -i "s|REPLACE_WITH_ANSWERS_B64|${ANSWERS_B64}|" user-data
genisoimage -output olivares-seed.iso -volid cidata -joliet -rock \
  user-data meta-data network-config
```

:::note[Deploying without a seed]
If you boot the QCOW2 or OVA without a seed, the appliance applies defaults
(`hostname: olivares`, `https://olivares.local:8443`, DHCP, no management
interface, no SSH key) and prints a one-time setup token on `tty1` (never on
serial `ttyS0`). The first-run wizard at `https://<address>:8443/setup` then
creates both the product administrator and the `wheel` host account.
:::

## 3. Deploy on Proxmox VE (QCOW2)

Upload `olivares-appliance-server-amd64.qcow2` and `olivares-seed.iso` to your
Proxmox node (for example `/var/lib/vz/template/iso/` for the seed ISO and a
staging path for the QCOW2).

Run the following commands on the Proxmox VE host, replacing `VMID`, storage
pool (`local-lvm`), bridge (`vmbr0`), and VLAN tag (`20`) with your values:

```bash
VMID=410
STORAGE=local-lvm
BRIDGE=vmbr0
VLAN_TAG=20

# 1. Create the VM with host CPU model, OVMF UEFI, VirtIO SCSI, and VirtIO NIC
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

# 2. Import the verified QCOW2 disk and attach it as scsi0
qm importdisk "$VMID" /root/olivares-appliance-server-amd64.qcow2 "$STORAGE" --format raw
qm set "$VMID" --scsi0 "${STORAGE}:vm-${VMID}-disk-1,discard=on,iothread=1"
qm set "$VMID" --boot order=scsi0

# 3. Expand the system disk from 12 GiB to 60 GiB before first boot
qm disk resize "$VMID" scsi0 60G

# 4. Attach the NoCloud cidata seed ISO
qm set "$VMID" --ide2 local:iso/olivares-seed.iso,media=cdrom

# 5. Start the appliance
qm start "$VMID"
```

Optional: attach a second VirtIO SCSI disk (`scsi1`) dedicated to local DR
bundles. Format it as `ext4` inside the guest (or through Cockpit Storage) and
mount it at `/mnt/olivares-backups/<filesystem-uuid>` with options
`nofail,nodev,nosuid,noexec,context=system_u:object_r:olivares_backups_t:s0`,
owned by `olivares:olivares` (`0700`), then register it with
`olivares dr target /mnt/olivares-backups/<filesystem-uuid>`.

If you isolate Cockpit on a management VLAN, add a second NIC
(`--net1 virtio,bridge=vmbr0,tag=<mgmt-vlan>,firewall=1`) and list `"eth1"` in
`host.management_interfaces`.

## 4. Deploy on VMware vSphere and ESXi (OVA)

The published OVA (`olivares-appliance-server-amd64.ova`) uses virtual hardware
`vmx-13`, UEFI firmware with Secure Boot enabled, 2 vCPU, and 4096 MiB RAM by
default, and declares the OVF property `olivares-appliance-answers`.

### Option A: Deploy with `ovftool` (repeatable automation)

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

### Option B: Deploy via vSphere Client

1. Right-click your cluster or ESXi host and select **Deploy OVF Template**.
2. Select the verified `olivares-appliance-server-amd64.ova` file.
3. Choose thin-provisioned storage and map the network adapter to your isolated
   service VLAN port group.
4. Before powering on the VM, open **Edit Settings**:
   - Confirm **VM Options › Boot Options › Firmware** is **EFI** with **Secure
     Boot** enabled.
   - Verify the network adapter type is **VMXNET 3** (and optionally add a
     second VMXNET 3 adapter on your management VLAN for `eth1` / Cockpit).
   - Expand Hard Disk 1 from `12 GB` to `60 GB` (or your production size).
   - Upload `olivares-seed.iso` to a datastore and attach it to the VM's CD/DVD
     drive (**Connect at power on** checked).
5. Power on the VM.

:::caution[OVF property vs. NoCloud ISO on vSphere]
First boot reads the `olivares-appliance-answers` OVF property through
`vmtoolsd`. Because the base appliance recipe does not bundle VMware Tools,
attach the NoCloud `cidata` ISO (`olivares-seed.iso`) as a CD-ROM so first boot
always receives your answers document and static network configuration without
relying on `vmtoolsd`.
:::

## 5. Post-boot verification and TLS bootstrap

After first boot finishes (typically 1-2 minutes), sign in over SSH as the
seeded `wheel` administrator (`ssh opsadmin@10.20.30.40`) and verify every
subsystem before exposing the console to users.

| Check | Command | Expected result |
|---|---|---|
| First-boot state | `sudo appliance-firstboot status` | Exit code `0` (`ready`); `1` = refused, `2` = pending |
| First-boot journal | `journalctl -u olivares-appliance-firstboot --no-pager` | No errors; answers verified and product started |
| Olivares service | `sudo systemctl is-active olivares` | `active` |
| System health | `sudo olivares doctor` | Passing checks across runtime, store, and firewall |
| SELinux mode | `getenforce` | `Enforcing` |
| Firewalld zones | `sudo firewall-cmd --get-active-zones` | `eth0` (or `eth1`) bound to expected `olivares` / `olivares-management` zone |
| Root disk growth | `df -h /` | Reflects resized virtual disk (e.g., `60G`) |
| Console TLS CA | `openssl x509 -in /var/lib/olivares/tls.crt.ca -noout -fingerprint -sha256` | Matches SHA-256 fingerprint shown on `tty1` |

Retrieve the one-time setup token (root-only):

```bash
sudo cat /var/lib/olivares-appliance/setup-token
```

Open `https://olivares-prod.corp.example:8443/setup` (or
`https://olivares-prod.corp.example/setup`), verify the CA fingerprint matches
the output above, enter the setup token, and create the initial product
administrator. To replace the appliance's local CA with your corporate PKI
certificate, upload your certificate chain in **Settings › Server address ›
Certificate** (or follow
[Change port and certificate](/how-to/change-port-and-certificate/)).

Detach the `olivares-seed.iso` CD-ROM once first boot is complete and verified.

## 6. VM snapshots vs. application-consistent backups

Hypervisor snapshots (Proxmox `qm snapshot` or VMware vSphere snapshots) capture
disk blocks at a point in time, not an application-consistent ledger state.

- **Never rely on VM snapshots as your primary backup.** A crash-consistent
  snapshot taken while the engine or PostgreSQL is writing can leave uncommitted
  WAL state or fail off-box ledger continuity checks.
- **Always take an encrypted DR bundle** with `olivares dr backup` (and mirror
  it offsite to S3/MinIO/Ceph Object Lock) before upgrades or maintenance windows.
  See [Back up and restore](/how-to/backup-and-restore/).
- **Never clone a running appliance without regenerating `/etc/machine-id`.**
  Olivares AI identifies a licensed host by `/etc/machine-id`. Before restoring
  a bundle onto a cloned VM, reset the machine ID:

  ```bash
  sudo rm /etc/machine-id
  sudo systemd-machine-id-setup
  ```

## 7. Safe upgrade and rollback

AlmaLinux OS security patches apply automatically via `dnf-automatic`, which
explicitly excludes `olivares*` packages so product upgrades remain under
operator control.

1. **Take a pre-upgrade DR backup** and verify it with `olivares dr verify`
   before touching the appliance.
2. **Licensed appliance (Engineer / Business)**: trigger the appliance update
   unit, which stops the engine, takes a read-only snapshot of
   `/var/lib/olivares`, retains the replaced packages, upgrades, and restarts
   the service (it refuses to run if the data volume is 95% full or higher):

   ```bash
   sudo systemctl start olivares-appliance-update.service
   journalctl -u olivares-appliance-update.service --no-pager
   ```

   To roll back a licensed appliance update to the pre-update snapshot and
   retained packages (discarding writes since the upgrade):

   ```bash
   sudo systemctl start olivares-appliance-rollback.service
   ```

3. **Community appliance (unlicensed)**: upgrade from the signed public RPM
   repository (`sudo dnf upgrade`), then verify `sudo systemctl is-active
   olivares` and `sudo olivares doctor`. Because the public RPM route does not
   create the licensed volume snapshot, returning to an earlier version after a
   schema migration requires restoring your pre-upgrade `olivares dr` bundle.

## Troubleshooting

| Symptom | Likely cause | Resolution |
|---|---|---|
| VM kernel panics or fails to boot immediately | CPU model does not expose x86-64-v3 instructions | Set CPU type to `host` on Proxmox VE or enable an x86-64-v3-compatible EVC baseline on vSphere |
| `appliance-firstboot status` exits `1` with `network_owner_unmeasured` | No active network link at first boot | Verify bridge/VLAN port group attachment and link state, then reboot the VM |
| `static_network_source_missing` in first-boot journal | `answers.json` specifies `static` mode without a matching cloud-init `network-config` | Add `network-config` to `olivares-seed.iso`, run `sudo appliance-firstboot reconcile`, and restart `olivares-appliance-firstboot.service` |
| First boot refuses SSH key | Trailing comment or unsupported algorithm in `host.ssh_authorized_keys` | Use `ssh-ed25519 <base64>` with no trailing comment and ensure the same key is listed under `users:` in `user-data` |
| Cockpit (`:9090`) refuses connection | No interface bound to `olivares-management` | Connect via `ssh -L 9090:127.0.0.1:9090 opsadmin@<ip>` or bind the management NIC with `sudo firewall-cmd --permanent --zone=olivares-management --change-interface=eth1 && sudo firewall-cmd --reload` |
| Changed seed rejected on subsequent boot | First boot already recorded earlier answers | Run `sudo appliance-firstboot reconcile` and `sudo systemctl start olivares-appliance-firstboot.service` while the product has not started |
