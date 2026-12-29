---
title: "Deploy and upgrade the Olivares AI Server appliance"
description: >-
  Provision the hardened AlmaLinux and SELinux Olivares AI Server appliance,
  configure unattended answer-file carriers, verify SELinux enforcing mode and
  TLS/ACME certificates, and run safe in-place upgrades with DR snapshots.
---

**Olivares AI Server** is the installable AlmaLinux-based system image that provisions a host with **Olivares AI Community** (free, AGPL-3.0). Activating a commercial license on the appliance upgrades it in place to **Olivares AI Engineer** (session cockpit, access map, rules, skills, knowledge, MCP servers, shared providers, session secrets, local observability) or **Olivares AI Business** (organization SSO, department grants, fleet workstation governance, compliance packs, audit export and retention). Air-gapped installations and offline update bundles require **Olivares AI Enterprise** (contract).

## 1. Verify the appliance image

Download the appliance image (`olivares-appliance-server-amd64.iso`, `olivares-appliance-server-gnome-amd64.iso`, QCOW2, or OVA) and `SHA256SUMS-server` from the same release, then verify the checksum before booting or importing:

```sh
set -euo pipefail
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) { print iso " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Continue only when `sha256sum` reports `OK`. See [Verify a release](/how-to/verify-a-release/#verifying-a-server-image) for the desktop ISO, QCOW2, and OVA tables.

## 2. Provision with interactive or answer-file carriers

You can provision the appliance interactively or supply an unattended configuration carrier:

- **Interactive ISO / hypervisor boot:** Boot `olivares-appliance-server-amd64.iso` on bare metal, Hyper-V (Generation 2, UEFI, at least 2 vCPUs, 2 GiB RAM, 12 GiB disk), or VMware Workstation (UEFI, bridged adapter). Set a root password or leave root locked and use the administrator account; an empty host name defaults to `olivares`.
- **Unattended ISO (Kickstart carrier):** Attach an `OEMDRV` volume containing your Kickstart file (`ks.cfg`) or pass `inst.ks=<url-or-device>` on the kernel boot line to configure hostname, networking, storage partitioning, and initial `/etc/olivares/olivares.env` settings.
- **Virtual machine images (cloud-init seed carrier):** Attach a `cidata` NoCloud seed ISO (`user-data` and `meta-data`) when booting QCOW2 or OVA images to set the host name, SSH keys, and `/etc/olivares/olivares.env` variables before first boot.

Before first start, declare the public server URL in `/etc/olivares/olivares.env` if users will reach the console by a DNS name rather than the bare host name:

```ini
OLIVARES_PUBLIC_URL=https://ai.example.lan:8443
```

Open the required firewall ports (`8443/tcp` for the console and API, `8444/tcp` for the gRPC collector listener; on the Olivares AI Server image, firewall rules also redirect `443/tcp` to `8443/tcp`):

```sh
sudo firewall-cmd --permanent --add-service=olivares
sudo firewall-cmd --reload
```

Mint the one-time first-boot setup token from a root shell on the appliance and claim it from another machine's browser at `https://<address>:8443`:

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

## 3. Verify SELinux enforcing mode and host confinement

Olivares AI Server runs AlmaLinux with SELinux in `Enforcing` mode under the `targeted` policy and the `olivares-selinux` policy package. Verify that SELinux is enforcing and that the policy package is present:

```sh
getenforce
sestatus
rpm -q olivares-selinux
```

`getenforce` must return `Enforcing`. On SELinux-enforcing hosts:

- Registered session folders and NFS mounts (`olivares netfolder add`, Olivares AI Engineer) carry the `olivares_workspace_t` label (`system_u:object_r:olivares_workspace_t:s0`).
- Local model runtimes on loopback are permitted on ports `11434` (Ollama), `1234` (LM Studio), `8000` (vLLM), and `8080` (`llama-server`). If you run a local model runtime on another port, label it once as root:

  ```sh
  sudo semanage port -l | awk -v p=11435 -v t=tcp '$2==t && $1 !~ /(reserved|ephemeral)_port_t$/ {for (i=3; i<=NF; i++) {split($i, r, /[-,]/); if (p>=r[1] && p<=(r[2] ? r[2] : r[1])) {print; n=1}}} END {exit (n || !NR)}' && sudo semanage port -a -t olivares_model_runtime_port_t -p tcp 11435
  ```

  If the command prints a line, the port already has a label and nothing changes. If that label belongs to another service, use another port: taking the label could cost that service its port.

Run `olivares doctor` as root to confirm SELinux, Landlock session confinement, secret-store key custody, and host firewall rules:

```sh
sudo olivares doctor --data-dir /var/lib/olivares
```

## 4. Configure TLS and ACME DNS-01

At first boot, the server generates its own certificate authority (`Olivares AI local CA`) in `/var/lib/olivares` and serves `/v1/server/ca.crt` and `/trust` so browsers on your network can trust it.

To replace the local CA with a company certificate or automated ACME DNS-01 renewal:

1. Enable **Settings › Sign-in › Extra check for administrative actions** with an authenticator code (`totp`) or a `passkey` (required before TLS or ACME changes).
2. Save the server's `https://` address in **Settings › Server address**, then sign in from the CLI (`olivares login`).
3. Upload an existing PEM chain and key, or configure ACME DNS-01 (renews 30 days before expiry without opening an inbound public port):

   ```sh
   # Option A: upload a company or externally renewed certificate
   olivares certificate show
   olivares certificate upload --cert chain.pem --key server-key.pem

   # Option B: automated ACME DNS-01 (Cloudflare example; token read from file)
   olivares certificate acme show
   olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt
   ```

To return to the server's own authority at any time, run `olivares certificate acme remove --yes` (if ACME was enabled) and `olivares certificate revert --yes`. See [Change the port and the certificate](/how-to/change-port-and-certificate/) for all options.

## 5. Activate an edition (optional)

On Olivares AI Server, activating a license upgrades the appliance from **Olivares AI Community** to **Olivares AI Engineer** or **Olivares AI Business** while preserving `/var/lib/olivares` and `/etc/olivares/olivares.env`:

```sh
sudo olivares activate
```

Exit code `0` means that the license is in place on this server. While the package channel does not give the licensed package yet, the server keeps running **Olivares AI Community**: the output says so, why, and the next command, and `olivares-edition.service` tries again every six hours. A switch that fails ends with another exit code and the reason; the license stays in place.

To return to **Olivares AI Community** later, release the license (`sudo olivares deactivate`) and run the appliance edition service:

```sh
sudo olivares deactivate
sudo systemctl start olivares-edition.service
```

See [Install a license](/how-to/install-a-license/) for license-file (`olivares license install`) and PostgreSQL pre-switch snapshot requirements.

## 6. Safe in-place upgrades with DR snapshots

:::caution[Back up before every upgrade]
`olivares dr backup` captures a ledger-continuity-safe, encrypted disaster-recovery bundle. Always take and verify a DR backup **before** upgrading, because an older binary refuses a core database schema newer than it supports.
:::

1. Sign in as a superadmin (`sudo olivares login`) and take a DR backup under `/var/backups/olivares`:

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

2. Run the appliance updater. Plain `olivares upgrade` exits `2` on package and appliance installs so the package manager stays authoritative:

   ```sh
   # Licensed Olivares AI Engineer or Business builds only (without a license, this unit exits without updating):
   sudo systemctl start olivares-appliance-update.service

   # Community builds (unlicensed):
   sudo dnf upgrade
   ```

   On systemd RPM hosts, the upgrade also captures a local pre-migration snapshot under `/var/lib/olivares/backups/pre-upgrade/` (retaining the last 3 snapshots).

3. Verify the running version, host health, and readiness after the service restarts:

   ```sh
   olivares version
   sudo olivares doctor --data-dir /var/lib/olivares
   curl -fsS --cacert /var/lib/olivares/tls.crt https://127.0.0.1:8443/readyz
   ```

4. If an upgrade fails and you must roll back on Olivares AI Server, use `olivares upgrade rollback` (licensed route; uses the snapshot taken by `olivares-appliance-update.service`) to return the packages and data to the pre-update state, or restore the pre-upgrade DR bundle with the previous release's binary following [Upgrade and roll back](/how-to/upgrade-and-rollback/#rolling-back) and [Back up and restore](/how-to/backup-and-restore/).
