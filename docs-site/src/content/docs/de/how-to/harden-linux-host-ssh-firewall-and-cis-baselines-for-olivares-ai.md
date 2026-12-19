---
title: "Linux-Host mit SSH, Firewall und CIS-Baselines härten"
description: >-
  Checkliste zur Härtung von Linux-Produktionshosts für Olivares AI:
  SSH-Bastion, nftables/ufw/firewalld Default-Deny, sicheres sysctl-Tuning und
  Vorbereitung auf CIS/DISA-STIG-Baselines (keine formale Konformitätszusage).
---

Olivares AI wird mit einer gehärteten systemd-Unit, standardmäßig aktiviertem
TLS und Betriebssystem-Isolation für jede Sitzung ausgeliefert. Diese
Anwendungskontrollen bauen jedoch auf einem gehärteten Linux-Host auf. Dieser
Leitfaden beschreibt die Host-Ebene für Produktionsserver unter Ubuntu, Debian,
Rocky Linux, AlmaLinux oder RHEL mit Olivares AI, ohne die
Sitzungsisolation zu beeinträchtigen.

:::note[Editionsumfang]
Host-Härtung, OS-Sitzungsisolation, AppArmor-Profile, `olivares doctor` und die
gehärtete systemd-Unit gelten für **jede Edition** (Community, Engineer und
Business). Gehärtete **FIPS- und DISA-STIG-Container-Images**, der Edge-Collector
über Mutual TLS auf Port `8444` sowie Netzwerk-Allowlists sind Funktionen von
**Olivares AI Business**. Air-Gapped-Installationen und Offline-Update-Pakete
erfordern einen **Olivares AI Enterprise**-Vertrag. Siehe
[Open Core und Lizenzierung](/de/explanation/open-core-and-licensing/).
:::

## 1. SSH hinter einem Bastion-Host mit Zertifikaten oder Schlüsseln absichern

Administratoren sollten Port `22/tcp` niemals im öffentlichen Internet freigeben
und keine Passwortauthentifizierung auf einem Host erlauben, der
`/var/lib/olivares` (Audit-Signaturschlüssel, versiegelter Secret-Store und
TLS-Material) speichert.

Erstellen Sie eine Drop-in-Konfiguration unter
`/etc/ssh/sshd_config.d/90-olivares-hardening.conf`:

```text
# Nur Schlüssel- oder SSH-Zertifikatsauthentifizierung zulassen
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
AuthenticationMethods publickey

# Weiterleitungen und inaktive Sitzungen einschränken
AllowTcpForwarding no
AllowAgentForwarding no
X11Forwarding no
PermitTunnel no
ClientAliveInterval 300
ClientAliveCountMax 2
MaxAuthTries 3

# Nur die dedizierte Betriebsgruppe zulassen
AllowGroups ops-admins
```

Wenn Ihre Organisation eine interne SSH-Zertifizierungsstelle (CA) betreibt,
fügen Sie `TrustedUserCAKeys /etc/ssh/trusted-user-ca.pub` hinzu, damit
Betreiber sich über einen Bastion-Host mit kurzlebigen signierten
SSH-Zertifikaten statt statischer Schlüssel anmelden.

Prüfen Sie die Konfiguration vor dem Neuladen:

```bash
sudo sshd -t && sudo systemctl reload sshd
```

## 2. Default-Deny-Regeln in der Host-Firewall konfigurieren

Paketierte `.deb`- und `.rpm`-Installationen öffnen Firewall-Ports **nicht**
automatisch. Standardmäßig lauscht Olivares AI auf `8443/tcp` (Konsole und
HTTP-API) sowie `8444/tcp` (gRPC-Listener für Business-Edge-Collectoren).
Browser benötigen nur `8443/tcp`. Wenn Sie auf demselben Host einen Reverse
Proxy betreiben, binden Sie Olivares AI an Loopback (`--listen 127.0.0.1:8443`)
und geben Sie extern nur `443/tcp` frei.

| Port | Protokoll | Zweck | Empfohlener Quellbereich |
|---|---|---|---|
| `22` | TCP | SSH-Administration | Nur Bastion- oder Management-Subnetz |
| `8443` | TCP | Konsole und HTTP-API (TLS) | Reverse Proxy, VPN oder Firmen-LAN |
| `8444` | TCP | Edge-Collector gRPC (mTLS, Business) | Nur Collector-Subnetze (sonst geschlossen) |

### Option A: `nftables` (Default-Deny für eingehenden Verkehr)

```nft
#!/usr/sbin/nft -f
flush ruleset

table inet filter {
  chain input {
    type filter hook input priority 0; policy drop;

    iifname "lo" accept
    ct state established,related accept
    ct state invalid drop

    # SSH nur aus dem Bastion-Subnetz
    ip saddr 198.51.100.0/24 tcp dport 22 accept

    # Olivares AI Konsole/API aus LAN oder VPN
    ip saddr 203.0.113.0/24 tcp dport 8443 accept

    # Optional: Business-Edge-Collectoren über mTLS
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

Die `.deb`- und `.rpm`-Pakete enthalten `/usr/lib/firewalld/services/olivares.xml`
(`8443/tcp` und `8444/tcp`). Nutzen Sie für Default-Deny mit Quellbeschränkung
Rich Rules statt einer globalen Freigabe:

```bash
sudo firewall-cmd --permanent --zone=public --add-rich-rule='rule family="ipv4" source address="203.0.113.0/24" port port="8443" protocol="tcp" accept'
sudo firewall-cmd --permanent --zone=public --add-rich-rule='rule family="ipv4" source address="198.51.100.0/24" service name="ssh" accept'
sudo firewall-cmd --permanent --zone=public --remove-service=ssh
sudo firewall-cmd --reload
```

### Option C: `ufw` (Ubuntu und Debian)

Das `.deb`-Paket enthält das Anwendungsprofil `/etc/ufw/applications.d/olivares`
(`Olivares AI`). Aktivieren Sie Default-Deny und beschränken Sie den Zugriff nach
Subnetz:

```bash
sudo ufw default deny incoming
sudo ufw default allow outgoing
sudo ufw allow from 198.51.100.0/24 to any port 22 proto tcp
sudo ufw allow from 203.0.113.0/24 to any port 8443 proto tcp
sudo ufw enable
```

Prüfen Sie die Regeln anschließend mit `sudo olivares doctor`. Der Check
`host-firewall` meldet, ob die Firewall die konfigurierten Listener zulässt, ohne
Geheimnisse auszugeben.

## 3. Basis-Kernel-Härtung mit `sysctl` sicher anwenden

Viele CIS-Linux-Benchmark- und DISA-STIG-Profile enthalten `sysctl`-Regeln.
Legen Sie die Netzwerk- und Kernel-Parameter unter
`/etc/sysctl.d/90-olivares-hardening.conf` an:

```ini
# Härtung des Netzwerk-Stacks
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

# Schutz von Kernel-Zeigern, dmesg, ptrace und Dateisystem-Links
kernel.kptr_restrict = 2
kernel.dmesg_restrict = 1
kernel.yama.ptrace_scope = 1
fs.protected_hardlinks = 1
fs.protected_symlinks = 1
fs.suid_dumpable = 0
```

Laden Sie die Parameter neu:

```bash
sudo sysctl --system
```

:::caution[Linux-Namespace-Isolation bewahren]
Olivares AI isoliert jede Sitzung über Linux-`user`-, `net`- und `mnt`-Namespaces
(auf Mehrbenutzer-Hosts zusätzlich `pid`, `ipc` und `uts` sowie `/dev/net/tun`
für das Sitzungs-Routing). Setzen Sie **nicht**
`kernel.unprivileged_userns_clone=0` oder `user.max_user_namespaces=0` und fügen
Sie dem systemd-Override von `olivares` **nicht** `ProtectKernelTunables=true`
oder `ProtectKernelLogs=true` hinzu. Das Maskieren von `/proc`-Einträgen
verhindert, dass Sitzungen auf Mehrbenutzer-Servern ein eigenes `/proc`
einbinden. Siehe [Installation aus Paketen](/de/how-to/install-from-packages/).
:::

## 4. Automatische Sicherheitsupdates aktivieren und das Datenverzeichnis schützen

Halten Sie das Betriebssystem aktuell, ohne unbeaufsichtigte Hauptversionssprünge:

- **Debian / Ubuntu**: Installieren Sie `unattended-upgrades`, aktivieren Sie in
  `/etc/apt/apt.conf.d/50unattended-upgrades` ausschließlich Sicherheitsquellen
  und planen Sie kontrollierte Neustarts in Wartungsfenstern.
- **RHEL / AlmaLinux / Rocky Linux**: Installieren Sie `dnf-automatic`, setzen
  Sie in `/etc/dnf/automatic.conf` `upgrade_type = security` sowie
  `apply_updates = yes` und aktivieren Sie `dnf-automatic.timer`.

Prüfen Sie Eigentümer und Berechtigungen von `/var/lib/olivares`, damit nur der
Dienstbenutzer `olivares` Schlüssel und versiegelte Geheimnisse lesen kann:

```bash
sudo stat -c '%U:%G %a %n' /var/lib/olivares /var/lib/olivares/audit-signing.key
```

Das Verzeichnis sollte `olivares:olivares` mit Modus `0700` oder `0750` gehören,
und private Schlüsseldateien (`audit-signing.key`, `secret-store.key`, `tls.key`)
müssen `0600` behalten.

## 5. Zuständigkeiten für CIS/DISA-STIG-Baselines

| Kontrollbereich | Verantwortung auf dem Host (alle Editionen) | Olivares AI Ebene |
|---|---|---|
| Zugriffskontrolle und MFA | SSH-Schlüssel/Zertifikate über Bastion, `AllowGroups` | Passkeys, TOTP, Step-up-Policy (alle Editionen); SSO, PIV/CAC-Smartcards, Netzwerk-Allowlists (Business) |
| Host-Firewall und TLS | Default-Deny mit `nftables`/`firewalld`/`ufw`, TLS-Terminierung | TLS standardmäßig an, Loopback-Bind, mTLS auf Port `8444` (Business) |
| Mandatory Access Control | SELinux Enforcing oder geladene AppArmor-Profile | Mitgelieferte AppArmor-Sitzungsprofile (alle Editionen); gehärtete systemd-Unit |
| Kryptografie- und STIG-Baselines | OS-FIPS-Kryptopolicies und CIS-Level-1/2-`sysctl` | FIPS- und DISA-STIG-Container-Images (Business); Ed25519-signiertes Audit-Ledger (alle Editionen) |
| Integrität und Audit-Evidenz | Off-Box-Syslog/Journal-Weiterleitung, `auditd`-Regeln | `olivares audit verify` (alle Editionen); SIEM-Push und WORM-Audit-Archiv (Business) |

Für regulierte Kubernetes- oder Container-Umgebungen stellen Sie die
**Olivares AI Business** FIPS/STIG-Container-Images per Digest bereit und
verifizieren Sie Release-Signaturen vor dem Rollout. Siehe
[Release verifizieren](/de/how-to/verify-a-release/) und
[Air-Gap-Installation](/de/how-to/air-gap-install/) (Olivares AI Enterprise).

## 6. Verifizierung nach der Härtung

Führen Sie nach den Host-Änderungen folgende Prüfungen aus:

```bash
sudo olivares doctor
olivares audit verify
sudo curl -fsS --cacert /var/lib/olivares/tls.crt https://127.0.0.1:8443/readyz
```

Stellen Sie sicher, dass `olivares doctor` für alle erforderlichen Checks `pass`
meldet, `olivares audit verify` das signierte Ledger bestätigt und `/readyz`
HTTP `200` mit `"status":"ok"` liefert.

## Weiterführend

- [Ein Deployment härten](/de/how-to/security-hardening/): sichere Anwendungs-Defaults, Genehmigungen und mTLS.
- [Installation aus Paketen](/de/how-to/install-from-packages/): paketierte Firewall-Profile und gehärtete systemd-Unit.
- [Sicherheitsmodell](/de/explanation/security/security-model/): Vertrauensgrenzen und Audit-Garantien.
- [Self-Hosting](/de/how-to/self-hosting/): Reverse-Proxy- und TLS-Topologien.
