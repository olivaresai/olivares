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

```nft
#!/usr/sbin/nft -f
flush ruleset

table inet filter {
  chain input {
    type filter hook input priority 0; policy drop;

    iifname "lo" accept
    ct state established,related accept
    ct state invalid drop

    # SSH from bastion subnet only
    ip saddr 198.51.100.0/24 tcp dport 22 accept

    # Olivares AI console/API from LAN or VPN subnet
    ip saddr 203.0.113.0/24 tcp dport 8443 accept

    # Optional: Business edge collectors over mTLS
    # ip saddr 192.0.2.0/24 tcp dport 8444 accept

    icmp type { echo-request, destination-unreachable, time-exceeded } limit rate 10/second accept
    icmpv6 type { echo-request, nd-neighbor-solicit, nd-neighbor-advert, nd-router-advert } limit rate 10/second accept
  }

  chain forward {
    type filter hook forward priority 0; policy drop;
  }

  chain output {
    type filter hook output priority 0; policy accept;
  }
}
```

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
