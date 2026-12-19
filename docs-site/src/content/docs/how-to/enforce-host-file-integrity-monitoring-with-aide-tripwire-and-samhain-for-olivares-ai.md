---
title: "Enforce host file integrity monitoring with AIDE, Tripwire, and Samhain for Olivares AI"
description: >-
  Implement cryptographic host File Integrity Monitoring (FIM) with AIDE, Tripwire Enterprise,
  and Samhain across Olivares AI binaries, systemd units, /etc/olivares/ configuration,
  SELinux modules, and trust bundles with off-host signed baselines and SIEM drift alerts.
---

Self-hosted Olivares AI deployments protect application-level events with an append-only,
hash-chained, Ed25519-signed audit ledger. Host-level **File Integrity Monitoring (FIM)**
adds an independent operating-system control: it detects unauthorized tampering with the
Olivares AI binary, systemd service units, `/etc/olivares/` configuration files, SELinux
policy modules, and system trust bundles - even if an attacker attempts to modify files
outside the engine's normal execution path.

:::note[Honest integration boundary]
Olivares AI does **not** ship a built-in native AIDE, Tripwire Enterprise, or Samhain
plugin, agent, or CLI subcommand. Host FIM runs at the operating-system layer alongside
Olivares AI and complements [release verification](/how-to/verify-a-release/) and
[hardening a deployment](/how-to/security-hardening/).
:::

## 1. Define what to monitor and what to exclude

Effective FIM on an Olivares AI host depends on separating immutable or change-controlled
artifacts from high-churn runtime paths. Monitoring active workspace directories or mutable
database files generates constant alert fatigue and obscures genuine tampering.

| Host path | Recommended FIM policy | Rationale |
|---|---|---|
| `/usr/bin/olivares` or `/usr/local/bin/olivares` | Strict cryptographic hash (`SHA-256`/`SHA-512`), permissions, owner, group, inode, SELinux context, xattrs | Detects unauthorized binary replacement or trojanized builds between planned upgrades. |
| `/etc/systemd/system/olivares*.service`, `/usr/lib/systemd/system/olivares*.service`, and drop-in directories | Strict hash, permissions, owner, SELinux context | Prevents silent modification of `ExecStart`, environment files, or sandboxing directives. |
| `/etc/olivares/` (including `/etc/olivares/olivares.env`) | Strict hash, permissions (`0600`/`0640`), owner, SELinux context | Guards TLS settings, database DSNs, bind addresses, and governance configuration. |
| `/var/lib/selinux/targeted/active/modules/` and `/usr/share/selinux/packages/` | Strict hash, permissions, owner, SELinux context | Catches unauthorized policy weakening or unconfined transition rules. |
| `/etc/pki/ca-trust/source/anchors/`, `/usr/local/share/ca-certificates/`, and `/etc/ssl/certs/` | Strict hash, permissions, owner | Detects rogue CA injection targeting outbound model API or collector mTLS trust. |
| `/var/lib/olivares/tls.crt` and static collector CA files | Strict hash, permissions, owner (update baseline on scheduled cert rotation) | Protects static TLS identity material without monitoring volatile database state. |
| Active workspace directories, `/var/lib/olivares/` mutable DB/WAL/SHM files, `/var/lib/olivares/backups/`, `/var/log/olivares/` | **Exclude** from cryptographic FIM | High-frequency legitimate writes cause alert storms; protect data integrity with OS permissions, SELinux, and [backups](/how-to/backup-and-restore/). |

## 2. Option A: AIDE (Advanced Intrusion Detection Environment)

AIDE is well suited for RHEL, Rocky Linux, Debian, and Ubuntu hosts running Olivares AI
where you want lightweight, package-managed cryptographic verification without a
commercial agent.

### Configure targeted AIDE rules

Create `/etc/aide/aide.conf.d/90-olivares-ai.conf` (or include it in `/etc/aide.conf` on
RHEL-family systems) with a strict rule set that avoids legacy `MD5` and explicitly
excludes active workspaces and mutable engine state:

```text
# /etc/aide/aide.conf.d/90-olivares-ai.conf
# Strict cryptographic and metadata rule for Olivares AI host artifacts
OLIVARES_STRICT = p+i+n+u+g+s+b+m+c+sha256+sha512+selinux+xattrs

# Binaries and systemd units
/usr/bin/olivares$ OLIVARES_STRICT
/usr/local/bin/olivares$ OLIVARES_STRICT
/etc/systemd/system/olivares.* OLIVARES_STRICT
/usr/lib/systemd/system/olivares.* OLIVARES_STRICT

# Configuration and environment files
/etc/olivares OLIVARES_STRICT

# SELinux policy modules and system trust bundles
/var/lib/selinux/targeted/active/modules OLIVARES_STRICT
/usr/share/selinux/packages OLIVARES_STRICT
/etc/pki/ca-trust/source/anchors OLIVARES_STRICT
/usr/local/share/ca-certificates OLIVARES_STRICT

# Static TLS certificates (re-baseline during planned certificate rotation)
/var/lib/olivares/tls\.crt$ OLIVARES_STRICT

# Exclude high-churn runtime state, backups, logs, and active workspaces
!/var/lib/olivares/backups
!/var/lib/olivares/.*\.(db|db-wal|db-shm|sqlite|sqlite-wal|sqlite-shm)$
!/var/log/olivares
!/srv/olivares-workspaces
```

### Initialize, sign, and store the baseline off-host

Never rely solely on an unsigned AIDE database stored on the same host it monitors. Sign
the baseline with an offline or KMS-backed GPG key and copy both the database and detached
signature to immutable off-host storage (such as an S3 bucket with Object Lock or a
read-only verification host):

```bash
# 1. Build the baseline immediately after verifying the Olivares AI release
sudo aide --config=/etc/aide/aide.conf --init
sudo mv /var/lib/aide/aide.db.new.gz /var/lib/aide/aide.db.gz
sudo chmod 0600 /var/lib/aide/aide.db.gz

# 2. Sign the baseline off-host (transfer to a signing workstation or HSM/KMS pipeline)
gpg --armor --detach-sign --output aide.db.gz.asc /var/lib/aide/aide.db.gz

# 3. Archive both aide.db.gz and aide.db.gz.asc to immutable off-host storage
```

### Schedule checks and forward drift alerts to SIEM

Run AIDE from a systemd timer (`olivares-aide-check.timer`) whose service verifies the
detached signature against your pinned public key before running `aide --check`. Emit a
structured syslog event (`logger -t olivares-fim -p authpriv.alert`) whenever `aide --check`
returns a non-zero exit code (codes `1`-`7` indicate added, removed, or changed entries).
Forward `authpriv.alert` to your SIEM alongside Olivares AI's own audit export
(forward audit to Splunk (Olivares AI Business) or
push to your SIEM (Olivares AI Business)).

## 3. Option B: Tripwire Enterprise

In regulated environments that already standardize on **Tripwire Enterprise**, centralizing
baselines on the Tripwire Enterprise Console removes the need to manage local GPG-signed
database files on each Olivares AI host.

1. **Create an Olivares AI rule group.** Define File System rules targeting
   `/usr/bin/olivares` (or `/usr/local/bin/olivares`), `/etc/systemd/system/olivares*`,
   `/usr/lib/systemd/system/olivares*`, `/etc/olivares/`,
   `/var/lib/selinux/targeted/active/modules/`, and system CA trust directories using SHA-256
   content hashing plus permission, ownership, and SELinux context attributes.
2. **Apply explicit exclusions.** Add rule exclusions for active workspace directories,
   `/var/lib/olivares/backups/`, and SQLite/WAL runtime files so normal Olivares AI
   operation produces zero drift noise.
3. **Keep baselines authoritative off-host.** Tripwire agents send element hashes over
   mutually authenticated TLS to the Tripwire Enterprise Console, where baselines remain
   outside the control of a compromised Olivares AI host.
4. **Integrate change approvals and SIEM alerts.** Map approved change tickets to planned
   Olivares AI upgrades, and configure Tripwire's syslog/CEF action to alert your SIEM on
   any unapproved high-severity change.

## 4. Option C: Samhain (Client-Server Mode)

**Samhain** provides a lightweight Linux FIM daemon with built-in client-server reporting
(`yule`), signed configurations, and optional stealth features.

### Configure `/etc/samhainrc`

```ini
# /etc/samhainrc (excerpt for an Olivares AI host)
[ReadOnly]
file = /usr/bin/olivares
file = /usr/local/bin/olivares
dir  = 2/etc/olivares
dir  = 2/etc/systemd/system
dir  = 2/usr/lib/systemd/system
dir  = 3/var/lib/selinux/targeted/active/modules
dir  = 2/etc/pki/ca-trust/source/anchors
dir  = 2/usr/local/share/ca-certificates

[IgnoreAll]
dir  = -1/var/lib/olivares/backups
dir  = -1/srv/olivares-workspaces
dir  = -1/var/log/olivares

[Misc]
Daemon = yes
SetCheckSum = SHA256
SetLoopTime = 3600

[Log]
SyslogSeverity = err
ExportSeverity = err
```

### Run with central `yule` server and signed databases

In production, deploy Samhain in **client-server mode** so the central `yule` server hosts
the GPG-signed configuration and baseline database and receives authenticated drift
reports. Forward `yule` alerts via syslog or CEF to your SIEM so host tampering alerts
correlate directly with Olivares AI's off-box audit ledger.

## 5. Change-control workflow for planned upgrades

Planned upgrades and certificate rotations will legitimately change monitored files. Follow
a repeatable sequence so FIM never degrades into rubber-stamping alerts:

1. **Verify the release first.** Confirm checksums, signatures, and provenance before
   installing any new Olivares AI binary or package
   ([verify what you downloaded](/how-to/verify-a-release/)).
2. **Apply the upgrade in a tracked window.** Follow
   [upgrade and rollback](/how-to/upgrade-and-rollback/) or your package manager workflow
   ([install from packages](/how-to/install-from-packages/)).
3. **Inspect the FIM diff.** Run a check immediately after the upgrade and confirm that
   only the expected binary, unit file, or SELinux module hashes changed.
4. **Re-baseline and re-sign off-host.** Generate the new FIM database, sign it with your
   off-host key (or promote the approved version in Tripwire/Samhain `yule`), and retain the
   previous signed baseline in immutable storage for forensic comparison.

## 6. Verification checklist

- [ ] A controlled test edit (for example, `touch` or adding a comment to a test file inside `/etc/olivares/`) triggers a drift alert in your SIEM within one check interval.
- [ ] Creating, modifying, and deleting files inside active workspace directories and `/var/lib/olivares/backups/` produces **zero** FIM alerts.
- [ ] Modifying the local AIDE/Samhain database without re-signing fails signature verification before the check runs.
- [ ] Off-host immutable storage holds the current signed baseline and at least the previous release's baseline.
- [ ] Host administrative access used to update FIM policies is itself governed without public SSH.

## 7. Troubleshooting

| Symptom | Likely cause | Resolution |
|---|---|---|
| Hundreds of alerts per hour under `/var/lib/olivares/` or workspace paths | Mutable SQLite/WAL files, backups, or active workspaces are included in recursive FIM rules | Add explicit exclusions (`!` in AIDE, `[IgnoreAll]` in Samhain, or exclusion rules in Tripwire) for workspaces, backups, and `*.db-wal`/`*.db-shm` files. |
| Unexpected drift alerts immediately after OS patching or Olivares AI upgrade | FIM baseline was not refreshed as part of the change window | Verify the changed paths against package manager history (`rpm -V` / `debsums`) and release checksums, then regenerate and re-sign the baseline. |
| AIDE reports `selinux` or `xattrs` attribute errors | AIDE binary was built without SELinux/xattr support or filesystem lacks xattrs | Verify `aide --version` lists `WITH_SELINUX` and `WITH_XATTR`; remove unsupported attribute flags only on non-SELinux distributions. |
| Local AIDE/Samhain baseline verification fails before scanning | Local database was corrupted, altered, or updated without re-signing | Fetch the last known-good signed baseline from immutable off-host storage, compare hashes, and investigate potential tampering. |
| Drift detected locally but no alert arrives in SIEM | Syslog facility mismatch, SELinux blocking logger/forwarder, or dropped UDP syslog | Send FIM alerts over TLS syslog or structured file-tail forwarding and verify SIEM ingestion rules with a controlled canary change. |

## Related

- [Harden a deployment](/how-to/security-hardening/): baseline operator security posture for Olivares AI.
- [Verify what you downloaded](/how-to/verify-a-release/): cryptographic verification before installing or upgrading.
- [Upgrade and rollback](/how-to/upgrade-and-rollback/): planned maintenance procedure before re-baselining FIM.
- Forward audit to Splunk (Olivares AI Business) and push to your SIEM (Olivares AI Business): correlating application audit trails with host FIM alerts.
- [Security model](/explanation/security/security-model/) and [threat model](/explanation/security/threat-model/): trust boundaries and host compromise assumptions.
