---
title: "Deploy Olivares AI on KVM/libvirt with SR-IOV and VFIO GPU passthrough"
description: >-
  Harden bare-metal Linux KVM/QEMU (libvirt) hosts running self-hosted Olivares AI
  VMs with IOMMU/VFIO GPU passthrough for dedicated local inference, SR-IOV/MACVTAP
  network isolation, sVirt SELinux confinement, and encrypted qcow2/LUKS storage.
---

Running self-hosted Olivares AI inside hardened KVM/QEMU virtual machines on
bare-metal Linux lets you combine strict hypervisor-level isolation with
direct GPU and network passthrough. By separating the hypervisor
management plane from the Olivares AI control plane and any dedicated local
inference runtimes, you contain blast radius across compute, PCIe devices,
network interfaces, and persistent storage.

This playbook walks through configuring IOMMU/VFIO GPU passthrough, SR-IOV and
MACVTAP network isolation, sVirt SELinux confinement, LUKS-encrypted backing
volumes, and guest-side Olivares AI hardening.

:::note[Operational boundary]
Olivares AI runs inside the guest VM as a standard self-hosted Linux deployment
(signed package, static binary, or container) and does not ship a custom
`libvirt` driver or hypervisor plugin. The hypervisor controls below use
standard Linux KVM, QEMU, `libvirt`, VFIO, SR-IOV, SELinux sVirt, and LUKS
mechanisms to isolate the guest environment around Olivares AI.
:::

## 1. Reference architecture and blast-radius separation

Keep the bare-metal hypervisor minimal: run only KVM, `libvirtd`, host
monitoring, and storage encryption tooling on the host. Never run user-facing
services, inference models, or unprivileged workloads directly on the
hypervisor.

| Layer | Responsibility | Isolation control | Blast-radius benefit |
|---|---|---|---|
| **Bare-metal KVM host** | Hypervisor scheduling, IOMMU, SR-IOV PF management, LUKS volume unlocking | Dedicated out-of-band management VLAN, minimal packages, SELinux enforcing | Compromise inside a guest cannot reach host management sockets or sibling VMs |
| **Olivares AI control-plane VM** | Runs `olivares.service` (`:8443` HTTPS, `:8444` gRPC) and `/var/lib/olivares` | Dedicated SR-IOV VF or MACVTAP VLAN, sVirt MCS label, encrypted disk | Isolates audit signing keys, TLS material, and governance ledger from inference workloads |
| **Dedicated local inference VM (optional)** | Hosts local LLM/embedding runtimes on a passed-through GPU | Exclusive `vfio-pci` IOMMU group, separate VLAN, no access to Olivares AI host keys | GPU driver or model-runtime bugs remain confined to the inference guest |
| **Backing storage** | Persistent VM disks and `/var/lib/olivares` | Host-side LUKS2/dm-crypt or `libvirt` LUKS-encrypted volumes + guest LUKS | Protects data at rest against physical disk theft or decommissioned-drive leakage |

For the broader trust boundaries of Olivares AI itself, see the
[security model](/explanation/security/security-model/) and
[threat model](/explanation/security/threat-model/).

## 2. Enable IOMMU and bind GPUs to `vfio-pci`

Passing a physical GPU directly to a dedicated local inference VM gives the
guest direct PCIe access while preventing the host kernel from loading vendor
GPU drivers on that device.

### Step 1: Enable IOMMU in the host kernel

Edit `/etc/default/grub` and append the IOMMU flags to `GRUB_CMDLINE_LINUX`:

- **Intel CPUs:** `intel_iommu=on iommu=pt`
- **AMD CPUs:** `amd_iommu=on iommu=pt`

Regenerate the GRUB configuration and reboot:

```bash
# RHEL / AlmaLinux / Rocky Linux
sudo grub2-mkconfig -o /boot/grub2/grub.cfg
# Ubuntu / Debian
sudo update-grub
sudo systemctl reboot
```

### Step 2: Verify IOMMU group isolation

Confirm that the target GPU and its companion audio function sit in a clean
IOMMU group with no unrelated host devices (such as NVMe controllers or
management NICs):

```bash
for g in $(find /sys/kernel/iommu_groups/* -maxdepth 0 -type d | sort -V); do
  echo "IOMMU Group ${g##*/}:"
  for d in "$g"/devices/*; do
    echo -e "\t$(lspci -nns "${d##*/}")"
  done
done
```

### Step 3: Bind the GPU to `vfio-pci`

Record the PCI vendor:device IDs (for example `10de:26b1,10de:22ba`) and bind
them to `vfio-pci` before vendor GPU drivers load:

```bash
cat <<'EOF' | sudo tee /etc/modprobe.d/vfio.conf
options vfio-pci ids=10de:26b1,10de:22ba
softdep nouveau pre: vfio-pci
softdep nvidia pre: vfio-pci
softdep amdgpu pre: vfio-pci
EOF

# Rebuild initramfs (RHEL/AlmaLinux/Rocky)
sudo dracut --force
# Or on Ubuntu/Debian: sudo update-initramfs -u
```

After rebooting, verify the kernel driver in use is `vfio-pci`:

```bash
lspci -nnk -d 10de:26b1
```

Attach the PCI device to the inference guest in its `libvirt` domain XML:

```xml
<hostdev mode='subsystem' type='pci' managed='yes'>
  <source>
    <address domain='0x0000' bus='0x41' slot='0x00' function='0x0'/>
  </source>
</hostdev>
```

## 3. Isolate guest networking with SR-IOV and MACVTAP

Avoid attaching Olivares AI guests to the same Linux bridge that carries
hypervisor SSH or IPMI management traffic.

### Option A: SR-IOV Virtual Functions (recommended for bare metal)

Enable Virtual Functions on the physical NIC (PF), assign a dedicated VLAN,
enable anti-spoofing, and keep `trust off` so the guest cannot alter its own
VLAN tag or enter promiscuous mode:

```bash
echo 4 | sudo tee /sys/class/net/ens1f0/device/sriov_numvfs
sudo ip link set ens1f0 vf 0 vlan 210 spoofchk on trust off
```

Attach the VF directly to the Olivares AI guest via `libvirt` PCI hostdev:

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

### Option B: MACVTAP in `vepa` or `private` mode

If the NIC does not support SR-IOV, use MACVTAP in `private` mode on a
dedicated VLAN sub-interface (`ens1f0.210`) so guests cannot communicate
directly with the hypervisor host over the data interface:

```xml
<interface type='direct'>
  <source dev='ens1f0.210' mode='private'/>
  <model type='virtio'/>
</interface>
```

Configure network firewall rules for the guest's `:8443` (HTTPS) and `:8444`
(gRPC) ports according to [Install on your network](/how-to/install-on-your-network/).

## 4. Enforce sVirt SELinux confinement

sVirt pairs KVM with SELinux Multi-Category Security (MCS) so every QEMU
process receives a unique category pair (for example `svirt_t:s0:c112,c409`).
Even if a guest escapes QEMU into the host process context, SELinux blocks it
from opening another VM's disk image or `/dev/vfio/*` device node.

Verify `/etc/libvirt/qemu.conf` enforces SELinux labeling:

```ini
security_driver = "selinux"
security_default_confined = 1
security_require_confined = 1
dynamic_ownership = 1
```

Restart `libvirtd` (or `virtqemud`) and ensure each domain XML uses dynamic
SELinux labeling:

```xml
<seclabel type='dynamic' model='selinux' relabel='yes'/>
```

Verify active QEMU process labels on the host:

```bash
ps -eZ | grep qemu-kvm
```

Each running VM must display `svirt_t` with a distinct `cX,cY` MCS pair.

## 5. Encrypt guest storage with LUKS and `qcow2`

The Olivares AI data directory (`/var/lib/olivares`) stores the database,
Ed25519 audit signing key, and TLS material. Protect it at rest with layered
encryption:

1. **Host-level LUKS2 volume:** Place VM disk images on a host-side LUKS2
   (`dm-crypt`) logical volume or use `libvirt` LUKS-encrypted `qcow2` volumes
   backed by a `virsh secret` passphrase stored with `0600` permissions on the
   host.
2. **Create an encrypted `qcow2` disk image:**

   ```bash
   qemu-img create -f qcow2 \
     --object secret,id=sec0,file=/etc/libvirt/secrets/olivares-disk.key,format=raw \
     -o encrypt.format=luks,encrypt.key-secret=sec0 \
     /var/lib/libvirt/images/olivares-ai.qcow2 100G
   ```

3. **Guest-level LUKS for `/var/lib/olivares`:** For maximum separation between
   hypervisor administrators and Olivares AI operators, encrypt the guest's
   `/var/lib/olivares` block device with LUKS inside the VM and manage unlock
   via Tang/Clevis or operator-attended unlock.
4. **Off-box disaster recovery:** Storage encryption protects media at rest,
   not against logical corruption or host loss. Schedule regular `olivares dr
   backup` exports off-box as described in
   [Back up and restore](/how-to/backup-and-restore/).

## 6. Deploy and harden Olivares AI inside the guest VM

Once the isolated guest VM is booted on its dedicated VLAN:

1. Install Olivares AI from the signed package repository using
   [Install from a package](/how-to/install-from-packages/) or follow
   [Self-host Olivares AI](/how-to/self-hosting/).
2. Keep TLS enabled by default, consume the one-time setup token to create the
   first administrator, and front `:8443` with your organization's trusted TLS
   ingress.
3. If remote collectors push telemetry from other hosts or VMs, require mutual
   TLS with `--grpc-client-ca` (Olivares AI Business) on `:8444`.
4. Apply the full operator checklist in
   [Harden a deployment](/how-to/security-hardening/).

## 7. Verification checklist

- [ ] `dmesg | grep -iE 'DMAR|IOMMU'` confirms IOMMU remapping is enabled on the bare-metal host.
- [ ] `lspci -nnk` confirms the passed-through GPU is bound to `vfio-pci` and sits in an isolated IOMMU group.
- [ ] `ip link show ens1f0` confirms the Olivares AI VF has the expected VLAN ID, `spoofchk on`, and `trust off`.
- [ ] `ps -eZ | grep qemu` confirms every VM runs under `svirt_t` with unique MCS categories and `getenforce` returns `Enforcing`.
- [ ] `cryptsetup status` / `qemu-img info` confirms disk encryption is active for the Olivares AI backing volume.
- [ ] `systemctl is-active olivares` inside the guest returns `active`, and the guest cannot reach the hypervisor management VLAN.

## 8. Troubleshooting

| Symptom | Likely cause | Resolution |
|---|---|---|
| VM fails to start with `group N is not viable` | Another PCI device shares the GPU's IOMMU group and is still bound to a host driver | Move the GPU to a CPU-direct PCIe slot with dedicated ACS support; avoid unsafe `pcie_acs_override` patches on production hosts |
| GPU passthrough hangs on second VM boot | GPU lacks clean PCIe Function-Level Reset (FLR) | Enable vendor reset tooling where supported or reboot the host before reassigning the GPU to a different guest |
| Guest has no network connectivity on SR-IOV VF | Switch trunk port is missing the configured VF VLAN or `spoofchk` dropped a mismatched MAC | Verify the upstream switch allows the VF VLAN tag and match the guest interface MAC to the `libvirt` XML |
| `libvirt` denies disk access with SELinux AVC | Backing image is outside `/var/lib/libvirt/images` or lacks `virt_image_t` context | Move the image to the standard storage pool or apply `semanage fcontext` and `restorecon -Rv` on the custom path |
| Encrypted VM fails unattended boot | LUKS passphrase or `virsh secret` unavailable at host startup | Verify `virsh secret-list` and secret file permissions (`0600`, `root:root`), or configure network-bound disk encryption (Tang/Clevis) |

## Related guides

- [Harden a deployment](/how-to/security-hardening/)
- [Self-host Olivares AI](/how-to/self-hosting/)
- [Install from a package](/how-to/install-from-packages/)
- [Back up and restore](/how-to/backup-and-restore/)
- [Threat model](/explanation/security/threat-model/)
