---
title: "Harden a Linux host with SSH, firewall, and CIS baselines"
description: >-
  Production Linux host hardening checklist for Olivares AI: SSH bastion
  access, nftables/ufw/firewalld default-deny rules, safe sysctl tuning, and
  CIS/DISA STIG baseline preparation (not a formal compliance claim).
---

Olivares AI ships with a hardened systemd unit, TLS enabled by default, and
operating-system confinement for every session. Those application controls still
depend on a hardened Linux host underneath. This guide covers the host-layer
controls to apply on production Ubuntu, Debian, Rocky Linux, AlmaLinux, or RHEL
servers running Olivares AI without breaking session confinement.

:::note[Edition scope]
Host-level hardening, OS session confinement, AppArmor profiles, `olivares doctor`,
and the hardened systemd unit apply to **every edition** (Community, Engineer,
and Business). Hardened **FIPS and DISA STIG container images**, the edge
collector over mutual TLS on port `8444`, and network allow-lists are **Olivares AI
Business** capabilities. Air-gapped installation and offline update bundles
require an **Olivares AI Enterprise** contract. See
[open core and licensing](/explanation/open-core-and-licensing/).
:::

## 1. Lock down SSH behind a bastion with certificates or keys

Administrators should never expose port `22/tcp` to the public internet or allow
password authentication on a host that holds `/var/lib/olivares` (the data
directory storing the audit signing key, sealed secret store, and TLS material).

Create a drop-in configuration at `/etc/ssh/sshd_config.d/90-olivares-hardening.conf`:

```text
# Enforce key or SSH certificate authentication only
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
AuthenticationMethods publickey

# Restrict forwarding and idle sessions
AllowTcpForwarding no
AllowAgentForwarding no
X11Forwarding no
PermitTunnel no
ClientAliveInterval 300
ClientAliveCountMax 2
MaxAuthTries 3

# Allow only the dedicated operations group
AllowGroups ops-admins
```

If your organization operates an internal SSH Certificate Authority (CA), add
`TrustedUserCAKeys /etc/ssh/trusted-user-ca.pub` so operators authenticate with
short-lived signed SSH certificates issued through a bastion host instead of
static authorized keys.

Validate the configuration before reloading:

```bash
sudo sshd -t && sudo systemctl reload sshd
```

## 2. Configure default-deny host firewall rules

Packaged `.deb` and `.rpm` installs do **not** open firewall ports
automatically. By default, Olivares AI listens on `8443/tcp` (console and HTTP
API) and `8444/tcp` (gRPC listener for Business edge collectors). Browsers only
need `8443/tcp`. If you run a reverse proxy on the same host, bind Olivares AI
to loopback (`--listen 127.0.0.1:8443`) and allow only `443/tcp` externally.

| Port | Protocol | Purpose | Recommended source scope |
|---|---|---|---|
| `22` | TCP | SSH administration | Bastion or management subnet only |
| `8443` | TCP | Console and HTTP API (TLS) | Reverse proxy, VPN, or corporate LAN |
| `8444` | TCP | Edge collector gRPC (mTLS, Business) | Collector subnets only (closed if unused) |

### Option A: `nftables` (default-deny ingress)

Use this option on a host that runs neither `firewalld` nor `ufw`. If yours runs one of them, use option B or C.

The rules are one table, `inet olivares`, for the connections that come in to the host itself. The rules of Docker, fail2ban and other programs stay as they are, and a connection has to pass all of them.

#### Write the file with your values

Read where your SSH session comes from and the port of the SSH server:

```bash
echo "$SSH_CONNECTION"
sudo sshd -T | grep -i '^port '
```

The first command prints your address, your port, the address of the host and its SSH port. Save the file below as `/etc/nftables.d/olivares.nft` (`sudo mkdir -p /etc/nftables.d` creates the folder) and replace the five values at its top. Your address must be in `admin4` or `admin6`: the table closes SSH to every other address. If your network has no IPv6, leave the two IPv6 values, which are example addresses that nobody has.

```nft
#!/usr/sbin/nft -f

# Replace these five values before you load the file.
define ssh_port = 22
define admin4 = { 198.51.100.0/24 }
define admin6 = { 2001:db8:100::/64 }
define users4 = { 203.0.113.0/24 }
define users6 = { 2001:db8:200::/64 }

# Replace this table and no other.
add table inet olivares
delete table inet olivares

table inet olivares {
  chain input {
    type filter hook input priority filter + 10; policy drop;

    iifname "lo" accept
    ct state established,related accept

    # IPv6 does not work without these messages: never limit them.
    icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, nd-router-solicit, nd-router-advert, mld-listener-query } accept
    ct state invalid drop

    # Answers to a host that gets its address from DHCP
    udp sport 67 udp dport 68 accept
    ip6 saddr fe80::/10 udp sport 547 udp dport 546 accept

    # SSH
    ip saddr $admin4 tcp dport $ssh_port accept
    ip6 saddr $admin6 tcp dport $ssh_port accept

    # Olivares AI console and API
    ip saddr $users4 tcp dport 8443 accept
    ip6 saddr $users6 tcp dport 8443 accept

    # Olivares AI Business: collectors over mTLS
    # ip saddr 192.0.2.0/24 tcp dport 8444 accept

    # A port that Docker publishes, for clients that come over IPv6
    # tcp dport 8080 accept

    # DNS for Podman networks, DNS and DHCP for libvirt guests
    # iifname "podman*" meta l4proto { tcp, udp } th dport 53 accept
    # iifname "virbr*" meta l4proto { tcp, udp } th dport { 53, 67 } accept

    # Errors and ping
    icmp type { destination-unreachable, time-exceeded, parameter-problem } accept
    icmpv6 type { destination-unreachable, packet-too-big, time-exceeded, parameter-problem } accept
    icmp type echo-request limit rate 10/second accept
    icmpv6 type echo-request limit rate 10/second accept
  }
}
```

The table drops every connection that it does not name. For the containers and virtual machines of the host, that includes the ports that Docker publishes when a client comes over IPv6, and the DNS and DHCP that the host gives to Podman networks and libvirt guests. Remove the `#` from the lines that your host needs. It does not limit the ports that containers started by root publish over IPv4: those connections are forwarded and do not come in to the host itself. Publish such a port on `127.0.0.1` or on one address of the host, or limit it in Docker's `DOCKER-USER` chain.

#### Load it with a way back

The first command checks the file, the second one deletes the table five minutes later, and the third one loads it. Each command runs only if the one before it worked:

```bash
sudo nft -c -f /etc/nftables.d/olivares.nft &&
  sudo systemd-run --collect --on-active=5min --unit=olivares-nft-undo /usr/sbin/nft delete table inet olivares &&
  sudo nft -f /etc/nftables.d/olivares.nft
```

Keep this session open. From your own computer, start a second SSH session (over IPv6 too, if you use it) and open the console. If both work, keep the table:

```bash
sudo systemctl stop olivares-nft-undo.timer
```

If they do not work, wait. After about five minutes the table is deleted, and you can correct the file and load it again. Follow the same steps each time you change the file. If the unit below is already enabled, it still says `active` after the table was deleted. `sudo nft list table inet olivares` shows whether the table is loaded.

#### Load it at every start

Save this unit as `/etc/systemd/system/olivares-nft@.service`. It loads and deletes only the table whose name follows the `@`:

```ini
[Unit]
Description=Firewall table inet %i
DefaultDependencies=no
After=local-fs.target nftables.service ufw.service
Wants=network-pre.target
Before=network-pre.target
PartOf=nftables.service
ReloadPropagatedFrom=nftables.service
# A restart that systemd refuses as one too many would leave the host without the table.
StartLimitIntervalSec=0

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/sbin/nft -f /etc/nftables.d/%i.nft
ExecReload=/usr/sbin/nft -f /etc/nftables.d/%i.nft
# A file with an error keeps the table that is loaded, also on a restart.
ExecStop=/bin/sh -c '/usr/sbin/nft -c -f /etc/nftables.d/%i.nft && /usr/sbin/nft delete table inet %i'

[Install]
WantedBy=sysinit.target
```

Enable it for the table:

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now olivares-nft@olivares
```

Do not enable `nftables.service` for this table. When that service stops or restarts, as in an update of its package, it deletes all the rules on the host, those of Docker included. If it already loads rules of your own, the unit loads this table again after each restart. To remove the table, run `sudo systemctl disable --now olivares-nft@olivares`. If the file has an error, a reload, a restart or a stop of the unit leaves the loaded table as it is. When the host starts, no table is loaded yet, so with an error in the file it starts without this table. Check the file with `sudo nft -c -f /etc/nftables.d/olivares.nft` before you restart the host.

#### Replace the file of an earlier version

Up to version 1.0.5<!-- release-fixed --> the file in this guide began with `flush ruleset`, which deletes the rules of other programs, such as Docker and fail2ban, each time it is loaded. It also accepted SSH only from the example network, so it could close SSH to you. To change to the new file:

1. Load the new table and enable its unit, as above. The old table keeps filtering until step 3. If the host runs `firewalld` or `ufw`, do option B or C in place of this step.
2. Remove `flush ruleset` and the old table from the old file, which is usually `/etc/nftables.conf` or `/etc/sysconfig/nftables.conf`. If the file has nothing else, run `sudo systemctl disable nftables` without `--now`, because stopping that service deletes all the rules on the host.
3. Delete the old table by its name: `inet filter` in this guide, and `inet olivares_host`, `inet olivares_sovereign`, `inet olivares_filter` or `inet olivares_mesh` in others. It also closed the ports that your containers publish over IPv4, and the new table does not: limit them first, as described above. Look at it first, because other programs also use the name `inet filter`:

   ```bash
   sudo nft list table inet filter
   sudo nft delete table inet filter
   ```

4. Restart the host. If you cannot do it now, restart the programs whose rules the old file deleted. Restarting Docker also restarts its containers. Leave out the programs that your host does not have:

   ```bash
   sudo systemctl restart docker
   sudo systemctl restart firewalld
   sudo systemctl restart ufw
   sudo systemctl restart fail2ban
   ```

   If Docker restarts without the host, its default for forwarded connections stays at `accept`. A restart of the host sets it back to `drop`, unless a file in `/etc/sysctl.d` turns on `net.ipv4.ip_forward`. Restart the host as soon as you can.

### Option B: `firewalld` (RHEL, AlmaLinux, Rocky Linux)

The `.deb` and `.rpm` packages ship `/usr/lib/firewalld/services/olivares.xml`
(`8443/tcp` and `8444/tcp`). For default-deny with source restrictions, use rich
rules instead of opening the ports globally:

```bash
sudo firewall-cmd --permanent --zone=public --add-rich-rule='rule family="ipv4" source address="203.0.113.0/24" port port="8443" protocol="tcp" accept'
sudo firewall-cmd --permanent --zone=public --add-rich-rule='rule family="ipv4" source address="198.51.100.0/24" service name="ssh" accept'
sudo firewall-cmd --permanent --zone=public --remove-service=ssh
sudo firewall-cmd --reload
```

### Option C: `ufw` (Ubuntu and Debian)

The `.deb` package ships `/etc/ufw/applications.d/olivares` (`Olivares AI`).
Apply default-deny ingress and restrict access by subnet:

```bash
sudo ufw default deny incoming
sudo ufw default allow outgoing
sudo ufw allow from 198.51.100.0/24 to any port 22 proto tcp
sudo ufw allow from 203.0.113.0/24 to any port 8443 proto tcp
sudo ufw enable
```

After applying firewall rules, verify them with `sudo olivares doctor`. Its
`host-firewall` check reports whether the firewall admits the configured
listeners without exposing secrets.

## 3. Apply baseline kernel `sysctl` hardening safely

Many CIS Linux Benchmark and DISA STIG profiles include kernel `sysctl` rules.
Apply the network and kernel hardening parameters in
`/etc/sysctl.d/90-olivares-hardening.conf`:

```ini
# Network stack hardening
net.ipv4.conf.all.rp_filter = 1
net.ipv4.conf.default.rp_filter = 1
net.ipv4.tcp_syncookies = 1
net.ipv4.conf.all.accept_redirects = 0
net.ipv4.conf.default.accept_redirects = 0
net.ipv4.conf.all.send_redirects = 0
net.ipv4.conf.default.send_redirects = 0
net.ipv4.conf.all.accept_source_route = 0
net.ipv4.conf.default.accept_source_route = 0
net.ipv6.conf.all.accept_redirects = 0
net.ipv6.conf.default.accept_redirects = 0

# Kernel pointer, dmesg, ptrace, and filesystem link hardening
kernel.kptr_restrict = 2
kernel.dmesg_restrict = 1
kernel.yama.ptrace_scope = 1
fs.protected_hardlinks = 1
fs.protected_symlinks = 1
fs.suid_dumpable = 0
```

Reload the settings:

```bash
sudo sysctl --system
```

:::caution[Preserve Linux namespace confinement]
Olivares AI confines every session using Linux `user`, `net`, and `mnt`
namespaces (plus `pid`, `ipc`, and `uts` namespaces on multi-user hosts and
`/dev/net/tun` for session routing). Do **not** set
`kernel.unprivileged_userns_clone=0` or `user.max_user_namespaces=0`, and do
**not** add `ProtectKernelTunables=true` or `ProtectKernelLogs=true` to the
`olivares` systemd unit override. Masking `/proc` entries prevents sessions from
mounting a private `/proc` on multi-user servers. See
[install from packages](/how-to/install-from-packages/#3-the-hardened-systemd-unit).
:::

## 4. Enable automatic security updates and protect the data directory

Keep the operating system patched without unattended major jumps that could
interrupt active sessions:

- **Debian / Ubuntu**: Install `unattended-upgrades`, enable security origins
  only in `/etc/apt/apt.conf.d/50unattended-upgrades`, and schedule controlled
  maintenance reboots.
- **RHEL / AlmaLinux / Rocky Linux**: Install `dnf-automatic`, set
  `upgrade_type = security` and `apply_updates = yes` in
  `/etc/dnf/automatic.conf`, and enable `dnf-automatic.timer`.

These settings take the operating system's security updates and no Olivares AI
release: see [Automatic updates](/how-to/install-from-packages/#automatic-updates).

Verify ownership and permissions on the Olivares AI data directory so only the
`olivares` service user can read keys and sealed secrets:

```bash
sudo stat -c '%U:%G %a %n' /var/lib/olivares /var/lib/olivares/audit-signing.key
```

The directory should be owned by `olivares:olivares` with mode `0700` or `0750`,
and private key files (`audit-signing.key`, `secret-store.key`, `tls.key`) must
remain `0600`.

## 5. Host and product responsibilities for CIS/DISA STIG baselines

| Control area | Host responsibility (all editions) | Olivares AI layer |
|---|---|---|
| Access control and MFA | SSH key/certificate auth via bastion, `AllowGroups` | Passkeys, TOTP, step-up policy (all editions); SSO, PIV/CAC smart cards, network allow-lists (Business) |
| Host firewall and TLS | Default-deny `nftables`/`firewalld`/`ufw`, TLS termination | TLS on by default, loopback bind option, mTLS on port `8444` (Business) |
| Mandatory access control | SELinux enforcing or AppArmor profiles loaded | Shipped AppArmor session profiles (all editions); hardened systemd unit |
| Cryptographic and STIG baselines | OS FIPS crypto policies and CIS Level 1/2 `sysctl` | FIPS and DISA STIG container images (Business); Ed25519 signed audit ledger (all editions) |
| Integrity and audit evidence | Off-box syslog/journal forwarding, `auditd` rules | `olivares audit verify` (all editions); SIEM push and WORM audit archive (Business) |

For regulated environments running Kubernetes or containerized deployments,
deploy the **Olivares AI Business** FIPS/STIG container images by digest and
verify release signatures before rollout. See
[verify a release](/how-to/verify-a-release/) and
[air-gap install](/how-to/air-gap-install/) (Olivares AI Enterprise).

## 6. Post-hardening verification checklist

Run these commands after applying host changes:

```bash
sudo olivares doctor
olivares audit verify
sudo curl -fsS --cacert /var/lib/olivares/tls.crt https://127.0.0.1:8443/readyz
```

Confirm that `olivares doctor` reports `pass` for required checks,
`olivares audit verify` validates the signed ledger, and `/readyz` returns HTTP
`200` with `"status":"ok"`.

## Related

- [Harden a deployment](/how-to/security-hardening/): application-level defaults, approvals, and mTLS.
- [Install from packages](/how-to/install-from-packages/): packaged firewall profiles and the hardened systemd unit.
- [Security model](/explanation/security/security-model/): trust boundaries and audit guarantees.
- [Self-hosting](/how-to/self-hosting/): reverse proxy and TLS topologies.
