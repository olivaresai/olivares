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

Verwenden Sie diese Option auf einem Host, auf dem weder `firewalld` noch `ufw` läuft. Läuft dort einer der beiden, verwenden Sie Option B oder C.

Die Regeln sind eine einzige Tabelle, `inet olivares`, für die Verbindungen, die beim Host selbst eingehen. Die Regeln von Docker, fail2ban und anderen Programmen bleiben, wie sie sind, und eine Verbindung muss alle passieren.

#### Die Datei mit Ihren Werten schreiben

Lesen Sie, woher Ihre SSH-Sitzung kommt und welchen Port der SSH-Server nutzt:

```bash
echo "$SSH_CONNECTION"
sudo sshd -T | grep -i '^port '
```

Der erste Befehl gibt Ihre Adresse, Ihren Port, die Adresse des Hosts und dessen SSH-Port aus. Speichern Sie die folgende Datei als `/etc/nftables.d/olivares.nft` (`sudo mkdir -p /etc/nftables.d` legt den Ordner an) und ersetzen Sie die fünf Werte am Anfang. Ihre Adresse muss in `admin4` oder `admin6` liegen: Für jede andere Adresse schließt die Tabelle SSH. Hat Ihr Netzwerk kein IPv6, lassen Sie die beiden IPv6-Werte stehen; es sind Beispieladressen, die niemand hat.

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

Die Tabelle verwirft jede Verbindung, die sie nicht nennt. Bei Containern und virtuellen Maschinen des Hosts gehören dazu die von Docker veröffentlichten Ports, wenn ein Client über IPv6 kommt, sowie DNS und DHCP, die der Host für Podman-Netzwerke und libvirt-Gäste bereitstellt. Entfernen Sie das `#` vor den Zeilen, die Ihr Host braucht. Die Ports, die von root gestartete Container über IPv4 veröffentlichen, begrenzt sie nicht: Diese Verbindungen werden weitergeleitet und kommen nicht beim Host selbst an. Veröffentlichen Sie einen solchen Port auf `127.0.0.1` oder auf einer einzelnen Adresse des Hosts, oder begrenzen Sie ihn in der Docker-Kette `DOCKER-USER`.

#### Mit einem Rückweg laden

Der erste Befehl prüft die Datei, der zweite löscht die Tabelle fünf Minuten später, und der dritte lädt sie. Jeder Befehl läuft nur, wenn der vorige erfolgreich war:

```bash
sudo nft -c -f /etc/nftables.d/olivares.nft &&
  sudo systemd-run --collect --on-active=5min --unit=olivares-nft-undo /usr/sbin/nft delete table inet olivares &&
  sudo nft -f /etc/nftables.d/olivares.nft
```

Lassen Sie diese Sitzung offen. Starten Sie von Ihrem eigenen Rechner eine zweite SSH-Sitzung (auch über IPv6, falls Sie es nutzen) und öffnen Sie die Konsole. Funktioniert beides, behalten Sie die Tabelle:

```bash
sudo systemctl stop olivares-nft-undo.timer
```

Funktioniert es nicht, warten Sie. Nach etwa fünf Minuten ist die Tabelle gelöscht, und Sie können die Datei korrigieren und erneut laden. Gehen Sie bei jeder Änderung der Datei genauso vor. Ist die Unit weiter unten bereits aktiviert, meldet sie auch nach dem Löschen der Tabelle `active`. Ob die Tabelle geladen ist, zeigt `sudo nft list table inet olivares`.

#### Bei jedem Start laden

Speichern Sie diese Unit als `/etc/systemd/system/olivares-nft@.service`. Sie lädt und löscht nur die Tabelle, deren Name nach dem `@` steht:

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

Aktivieren Sie sie für die Tabelle:

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now olivares-nft@olivares
```

Aktivieren Sie `nftables.service` nicht für diese Tabelle. Wenn dieser Dienst stoppt oder neu startet, etwa bei einer Aktualisierung seines Pakets, löscht er alle Regeln auf dem Host, auch die von Docker. Lädt er bereits eigene Regeln von Ihnen, lädt die Unit diese Tabelle nach jedem Neustart des Dienstes wieder. Zum Entfernen der Tabelle führen Sie `sudo systemctl disable --now olivares-nft@olivares` aus. Enthält die Datei einen Fehler, lassen Neuladen, Neustart und Stopp der Unit die geladene Tabelle unverändert. Beim Start des Hosts ist noch keine Tabelle geladen; mit einem Fehler in der Datei startet er ohne diese Tabelle. Prüfen Sie die Datei mit `sudo nft -c -f /etc/nftables.d/olivares.nft`, bevor Sie den Host neu starten.

#### Die Datei einer früheren Version ersetzen

Bis Version 1.0.5<!-- release-fixed --> begann die Datei in dieser Anleitung mit `flush ruleset`. Das löscht bei jedem Laden die Regeln anderer Programme, zum Beispiel von Docker und fail2ban. Außerdem ließ die Datei SSH nur aus dem Beispielnetz zu und konnte Sie so von SSH aussperren. So wechseln Sie zur neuen Datei:

1. Laden Sie die neue Tabelle und aktivieren Sie ihre Unit wie oben beschrieben. Die alte Tabelle filtert bis Schritt 3 weiter. Läuft auf dem Host `firewalld` oder `ufw`, führen Sie statt dieses Schritts Option B oder C aus.
2. Entfernen Sie `flush ruleset` und die alte Tabelle aus der alten Datei, meist `/etc/nftables.conf` oder `/etc/sysconfig/nftables.conf`. Enthält die Datei sonst nichts, führen Sie `sudo systemctl disable nftables` ohne `--now` aus, denn das Stoppen dieses Dienstes löscht alle Regeln auf dem Host.
3. Löschen Sie die alte Tabelle über ihren Namen: `inet filter` in dieser Anleitung, `inet olivares_host`, `inet olivares_sovereign`, `inet olivares_filter` oder `inet olivares_mesh` in anderen. Sie schloss auch die Ports, die Ihre Container über IPv4 veröffentlichen; die neue Tabelle tut das nicht. Begrenzen Sie diese Ports deshalb zuerst, wie oben beschrieben. Sehen Sie sie zuerst an, denn auch andere Programme verwenden den Namen `inet filter`:

   ```bash
   sudo nft list table inet filter
   sudo nft delete table inet filter
   ```

4. Starten Sie den Host neu. Ist das jetzt nicht möglich, starten Sie die Programme neu, deren Regeln die alte Datei gelöscht hat. Ein Neustart von Docker startet auch dessen Container neu. Lassen Sie die Programme weg, die Ihr Host nicht hat:

   ```bash
   sudo systemctl restart docker
   sudo systemctl restart firewalld
   sudo systemctl restart ufw
   sudo systemctl restart fail2ban
   ```

   Startet Docker ohne den Host neu, bleibt seine Vorgabe für weitergeleitete Verbindungen auf `accept`. Ein Neustart des Hosts setzt sie wieder auf `drop`, außer eine Datei in `/etc/sysctl.d` schaltet `net.ipv4.ip_forward` ein. Starten Sie den Host so bald wie möglich neu.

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

Diese Einstellungen übernehmen die Sicherheitsupdates des Betriebssystems und kein
Release von Olivares AI: siehe [Automatische Updates](/de/how-to/install-from-packages/#automatische-updates).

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
