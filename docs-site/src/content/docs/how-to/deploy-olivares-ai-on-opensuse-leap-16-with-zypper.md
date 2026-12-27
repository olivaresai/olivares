---
title: Deploy Olivares AI on openSUSE Leap 16.0 with Zypper
description: >-
  Install Olivares AI on openSUSE Leap 16.0 from the signed Zypper repository: verify the
  key, open the firewall, check the confinement, upgrade, and uninstall.
draft: false
---

This guide covers deploying and operating Olivares AI as a hardened `systemd` service on **openSUSE Leap 16.0** from the signed package repository at `https://packages.olivares.ai`.

:::note[Qualified host system and editions]
Each release is installed with `zypper` and started on **openSUSE Leap 16.0** before it is published. openSUSE Leap 16.1, openSUSE Tumbleweed, and SUSE Linux Enterprise Server are not part of that test. **Olivares AI Community** (free, AGPL-3.0) installs with no license and includes OS-confined sessions, the Ed25519-signed audit ledger, and backup/restore. **Olivares AI Engineer** and **Olivares AI Business** are activated with a license on the same host: see [Install a license](/how-to/install-a-license/). No edition limits the number of users.
:::

## 1. Verify and import the repository OpenPGP key

Olivares AI publishes a signed `rpm-md` repository at `https://packages.olivares.ai` for `x86_64` and `aarch64`. Before trusting the repository, download the OpenPGP key, verify its SHA-256 digest and fingerprint, and import it into the RPM database. Run the commands in a POSIX shell (`bash`, `sh`, or `zsh`; not `fish`):

```bash
# Ensure curl and gpg2 are present
sudo zypper --non-interactive install curl gpg2

# Download the repository signing key to the path referenced by olivares.repo
sudo install -d -m 0755 /etc/pki/rpm-gpg
sudo curl --proto '=https' --tlsv1.2 -fsSL \
  https://packages.olivares.ai/olivares-packages.asc \
  -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository

# Verify the key file SHA-256 checksum; remove the file if it does not match
echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' \
  | sudo sha256sum -c \
  || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }

# Confirm the OpenPGP fingerprint: AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8
gpg --show-keys --fingerprint /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository

# Import the verified key into the RPM database
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
```

Because the repository definition points to the local file `/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository` with `gpgcheck=1` and `repo_gpgcheck=1`, future refreshes never silently fetch a replacement key from the network.

## 2. Add the Zypper repository and install Olivares AI

This command saves the repository file into `/etc/zypp/repos.d/`, refreshes the metadata, and installs and starts `olivares`. It repeats the key steps above, so it also works on its own:

```bash
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

On hosts running SELinux targeted policy (the default on openSUSE Leap 16.0), `olivares` pulls in `olivares-selinux` automatically. Installing creates the unprivileged `olivares` system user and group (`/usr/sbin/nologin`), `/var/lib/olivares` (`0750`), `/etc/olivares/olivares.env` (`config|noreplace`), and `/usr/lib/systemd/system/olivares.service`, and enables and starts the service on a running `systemd` host.

### Fallback: installing verified GitHub Release RPM files

If you install downloaded GitHub Release files instead of using the Zypper repository, verify them first: see [Verify what you downloaded](/how-to/verify-a-release/). Because the release signs `checksums.txt` rather than individual `.rpm` files, pass `--allow-unsigned-rpm` only after cryptographic verification passes:

```bash
sudo zypper install -y --allow-unsigned-rpm \
  ./olivares-selinux_*_linux_noarch.rpm \
  ./olivares_*_linux_amd64.rpm \
  ./olivares-documents_*_linux_amd64.rpm
```

Replace `amd64` with `arm64` on 64-bit ARM hosts.

## 3. Open host firewall ports and check confinement

By default, Olivares AI listens on `:8443` (HTTPS console and REST API) and `:8444` (gRPC API, which collectors use). The package ships a `firewalld` service definition at `/usr/lib/firewalld/services/olivares.xml` but does not open ports automatically:

```bash
sudo firewall-cmd --permanent --add-service=olivares
sudo firewall-cmd --reload
```

To restrict listeners to loopback behind your own reverse proxy, set `OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` in `/etc/olivares/olivares.env` and restart the service.

### Verify systemd hardening, Landlock, SELinux, and scratch mount

Check service status and run `olivares doctor` as root so it inspects the system installation:

```bash
sudo systemctl status olivares
sudo olivares doctor
```

Check that `/var/lib/olivares` is not mounted `noexec` (embedded first-party connectors extract to `/var/lib/olivares/tmp` by default):

```bash
findmnt -no OPTIONS --target /var/lib/olivares
```

If `noexec` is present, create an exec-capable directory owned by `olivares:olivares` (mode `0750`) and set `Environment=TMPDIR=...` and `ReadWritePaths=...` using `sudo systemctl edit olivares` rather than editing `/usr/lib/systemd/system/olivares.service`.

Key OS confinement layers active on openSUSE Leap 16.0:

| Layer | Protection enforced |
| --- | --- |
| `systemd` unit | Runs as `olivares` with `NoNewPrivileges=true`, `ProtectSystem=full`, `PrivateDevices=true` (only `/dev/net/tun` restored), `RestrictSUIDSGID=true`, `UMask=0027`, and `@system-service` syscall filtering. |
| SELinux (`olivares-selinux`) | Runs the engine in its own domain (`olivares_t`), and agent tools, commands, and terminals in confined ones (`olivares_tool_t`, `olivares_cmd_t`, `olivares_terminal_t`). |
| Landlock | Lets each agent session write only to its session folder, private tool home, and temp directory; blocks the server's own files in `/var/lib/olivares` and `/etc/olivares`. |
| Network namespaces | Runs every session in its own network namespace behind the session proxy, with a socket filter; blocks the server's own loopback, its own addresses, and the cloud metadata service (`169.254.169.254`). |

## 4. Complete first-boot administrator setup

On `systemd` packages, the one-time setup token is never written to the journal. Mint it directly on your terminal as root:

```bash
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

The command prints the address of the setup page with the token already in it. Open that address in a browser and create the initial administrator account. After setup, verify the signed audit ledger:

```bash
sudo -u olivares olivares audit verify --data-dir /var/lib/olivares
```

With PostgreSQL or several organizations, add `--tenant <tenant-id>`.

## 5. Upgrade and uninstall

On a package-managed host, Zypper owns `/usr/bin/olivares`. Running `olivares upgrade` exits with status `2` rather than overwriting package-owned files, while `olivares upgrade --check` safely reports available versions without modifying disk.

Upgrade through Zypper:

```bash
# Preview available update without changing disk
sudo olivares upgrade --check

# Refresh repository metadata and upgrade via Zypper
sudo zypper refresh olivares
sudo zypper update olivares
```

`zypper update` does not install newly recommended packages. If the offline document converter is not installed yet, add it once with `sudo zypper install olivares-documents`.

Before schema migrations run on a package upgrade or edition switch, Olivares AI captures a pre-migration snapshot under `/var/lib/olivares/backups/pre-upgrade/` (retaining the last 3 completed snapshots) and restarts the service only if it was already running. If you use PostgreSQL instead of SQLite, ensure `pg_dump` is installed and `--admin-dsn=file:<path>` is set in `OLIVARES_EXTRA_ARGS` in `/etc/olivares/olivares.env` before upgrading.

Before removing packages or migrating hosts, take a backup ([Back up and restore](/how-to/backup-and-restore/)) and review the uninstall plan:

```bash
sudo olivares uninstall --plan --data-dir /var/lib/olivares
# Default package removal preserves data and config:
sudo zypper remove olivares
```

If you changed `/etc/olivares/olivares.env`, it is kept as `/etc/olivares/olivares.env.rpmsave`; installing the package again puts it back.

Erasing `olivares-selinux` cleanly removes its policy module and local SELinux records while restoring default file labels. Upgrading keeps the module, records, and labels intact.

## See also

- [Install from a package](/how-to/install-from-packages/)
- [Verify what you downloaded](/how-to/verify-a-release/)
- [Upgrade and roll back](/how-to/upgrade-and-rollback/)
- [Harden a deployment](/how-to/security-hardening/)
- [Back up and restore](/how-to/backup-and-restore/)
- [Install in an air-gapped environment](/how-to/air-gap-install/)
