---
title: "Olivares AI hinter IPsec, strongSwan, OpenVPN und GlobalProtect Unternehmens-VPNs bereitstellen"
description: >-
  Veröffentlichen Sie selbst gehostetes Olivares AI ausschließlich über
  Unternehmens-VPNs mit Split-Tunnel-Routing, MTU/MSS-Clamping für stabile
  SSE- und WebSocket-Ströme, internem Split-DNS, konsistenten TLS-SAN- und
  Passkey-Origins sowie nachgewiesener Null-Exposition im Internet.
---

Viele regulierte Unternehmen untersagen es, Administrationskonsolen im
öffentlichen Internet erreichbar zu machen - selbst hinter Identity-Aware
Proxys - und verlangen, dass Remote-Mitarbeitende interne Werkzeuge
ausschließlich über das Unternehmens-VPN erreichen.

Dieses Handbuch zeigt, wie Sie einen selbst gehosteten Olivares-AI-Server hinter
**strongSwan IKEv2/IPsec**, **OpenVPN Access Server**, **Palo Alto
GlobalProtect** und **Cisco Secure Client (AnyConnect)** bereitstellen, dabei
Server-Sent-Events-(SSE-)Ströme stabil halten, Passkeys im Büro wie im
Homeoffice konsistent nutzen und null öffentliche Exposition sicherstellen.

## Vergleich der Unternehmens-VPN-Plattformen

| VPN-Plattform | Tunnel-Transport | Split-Tunnel-Steuerung | Split-DNS-Mechanismus | MTU-/MSS-Stabilitätshebel |
|---|---|---|---|---|
| **strongSwan (IKEv2/IPsec)** | ESP / UDP 4500 (NAT-T) | Enger `local_ts`-Traffic-Selector (`10.24.10.20/32`) | IKEv2 `INTERNAL_IP4_DNS` + `INTERNAL_DNS_DOMAIN` | `nftables` TCP-MSS-Clamping (`1360` Bytes) + DPD |
| **OpenVPN Access Server** | UDP 1194 (bevorzugt) / TCP 443 | `push "route 10.24.10.0 255.255.255.0"` | `push "dhcp-option DNS ..."` + `DOMAIN` | `tun-mtu 1500` + `mssfix 1360` |
| **Palo Alto GlobalProtect** | IPSec (UDP 4500) mit SSL-Fallback | Gateway → Client Settings → Split Tunnel Include Route | Network Services → DNS-Suffix & internes DNS | Tunnel-Interface-MTU (`1400`) + Zone-MSS-Anpassung |
| **Cisco Secure Client (AnyConnect)** | DTLS (UDP 443) mit TLS-Fallback | Group Policy `split-tunnel-policy tunnelspecified` + ACL | `split-dns value corp.example` | `svc dtls` + `sysopt connection tcpmss 1360` |

## 1. Olivares AI an eine private Adresse und kanonische FQDN binden

Exponieren Sie Olivares AI niemals auf einer öffentlichen Schnittstelle. Legen
Sie eine einzige kanonische Unternehmens-FQDN fest, die sowohl im Büro als auch
über VPN geöffnet wird (z. B. `https://ai.corp.example`), laden Sie ein
Zertifikat Ihrer internen PKI hoch und verlegen Sie die Konsole optional auf
Port `443` (siehe
[Port und Zertifikat ändern](/de/how-to/change-port-and-certificate/)).

```bash
# /etc/olivares/olivares.env
OLIVARES_PUBLIC_URL=https://ai.corp.example
OLIVARES_EXTRA_ARGS="--listen=10.24.10.20:8443 --grpc-listen=10.24.10.20:8444"
```

Aktivieren Sie unter **Einstellungen → Anmeldung und Sicherheit** die
zusätzliche administrative Prüfung (Authenticator-Code oder Passkey), ändern Sie
bei Bedarf den Port und laden Sie die Unternehmens-Zertifikatskette hoch, deren
Subject Alternative Name (SAN) `DNS:ai.corp.example` enthält:

```bash
olivares port set 443
olivares certificate upload --cert /etc/pki/olivares/chain.pem --key /etc/pki/olivares/server-key.pem
olivares certificate show
```

### Konsistenz von Passkey-Origin und TLS-SAN

WebAuthn-Passkeys sind kryptografisch an den Relying-Party-Hostnamen (z. B.
`ai.corp.example`) gebunden. Halten Sie drei Regeln strikt ein:

1. **Eine kanonische FQDN überall:** Sowohl das Büro-LAN-DNS als auch das
   VPN-Split-DNS müssen `ai.corp.example` auf `10.24.10.20` auflösen. Vergeben
   Sie niemals einen separaten VPN-Alias wie `ai-vpn.corp.example` oder eine
   reine IP-Adresse - Browser lehnen Passkeys für IP-Adressen ab und ordnen
   Zugangsdaten keinem abweichenden Origin zu.
2. **Unternehmens-Root-CA auf allen verwalteten Endgeräten vertrauen:** Rollen
   Sie die interne ausstellende CA per MDM auf Windows, macOS und Linux aus,
   damit keine Zertifikatswarnungen erscheinen (siehe
   [Olivares AI im Netzwerk installieren](/de/how-to/install-on-your-network/)).
3. **`OLIVARES_PUBLIC_URL` deckungsgleich halten:** Schema, Hostname und Port in
   `OLIVARES_PUBLIC_URL` müssen exakt der Adresse entsprechen, die über das VPN
   aufgerufen wird.

## 2. Split-Tunnel-Routing und internes Split-DNS konfigurieren

### strongSwan IKEv2/IPsec (`swanctl.conf`)

Pushen Sie ausschließlich das Olivares-AI-Subnetz (oder eine `/32`-Hostroute)
sowie interne DNS-Resolver an authentifizierte Remote-Clients:

```ini
connections {
  corp-remote-access {
    version = 2
    pools = vpn-pool-v4
    dpd_delay = 30s
    dpd_timeout = 120s
    local {
      auth = pubkey
      certs = vpn-gw.corp.example.crt
      id = vpn.corp.example
    }
    remote {
      auth = eap-radius
      eap_id = %any
    }
    children {
      olivares-split {
        local_ts = 10.24.10.20/32, 10.24.0.53/32
        esp_proposals = aes256gcm16-prfsha384-ecp384
        rekey_time = 1h
      }
    }
  }
}

pools {
  vpn-pool-v4 {
    addrs = 10.99.0.0/22
    dns = 10.24.0.53
    25 = corp.example
  }
}
```

### OpenVPN Access Server

Verwenden Sie gerouteten Layer-3-TUN-Modus über UDP mit explizitem Route-Push,
internem DNS und MSS-Clamping, damit SSE-Ströme über Privatkunden-/PPPoE-Leitungen
nicht abbrechen:

```text
dev tun
proto udp
port 1194
topology subnet
server 10.99.4.0 255.255.252.0
push "route 10.24.10.20 255.255.255.255"
push "route 10.24.0.53 255.255.255.255"
push "dhcp-option DNS 10.24.0.53"
push "dhcp-option DOMAIN corp.example"
tun-mtu 1500
mssfix 1360
keepalive 10 60
```

### Palo Alto GlobalProtect & Cisco Secure Client

- **GlobalProtect:** Fügen Sie unter **Network → GlobalProtect → Gateways → Agent → Client Settings → Split Tunnel** die Route `10.24.10.20/32` als **Access Route (Include)** hinzu, hinterlegen Sie internes DNS (`10.24.0.53`) und das Suffix `corp.example` unter **Network Services** und setzen Sie die Tunnel-MTU auf `1400` bei aktivierter TCP-MSS-Anpassung auf der VPN-Zone.
- **Cisco Secure Client (AnyConnect):** Weisen Sie eine Group Policy mit `split-tunnel-policy tunnelspecified` und passender ACL für `10.24.10.20/32` sowie internes DNS zu, setzen Sie `split-dns value corp.example`, lassen Sie DTLS aktiv und konfigurieren Sie `sysopt connection tcpmss 1360` auf dem Headend.

## 3. SSE- und WebSocket-Abbrüche durch MTU/MSS-Clamping verhindern

Olivares AI nutzt langlebige HTTPS-Server-Sent-Events-(SSE-) und
WebSocket-Verbindungen für Live-Sitzungsströme. Über IPsec ESP + UDP NAT-T +
PPPoE (`1492` Bytes) verursachen zu große TLS-Records Path-MTU-Blackholes, wenn
unterwegs ICMP-Fragmentation-Needed-Pakete verworfen werden.

Begrenzen Sie die TCP-MSS am VPN-Gateway (oder auf der dem VPN zugewandten
Schnittstelle des Olivares-AI-Hosts), sodass beide Richtungen eine sichere
Segmentgröße aushandeln:

```bash
# nftables: TCP-MSS auf 1360 Bytes für Verkehr von/zu den VPN-Client-Pools begrenzen.
sudo nft add table inet vpn_mss
sudo nft add chain inet vpn_mss forward '{ type filter hook forward priority mangle; policy accept; }'
sudo nft add rule inet vpn_mss forward ip saddr 10.99.0.0/21 tcp flags syn tcp option maxseg size set 1360
sudo nft add rule inet vpn_mss forward ip daddr 10.99.0.0/21 tcp flags syn tcp option maxseg size set 1360
```

Steht ein interner Reverse Proxy (z. B. nginx) zwischen VPN-Gateway und
Olivares AI, deaktivieren Sie Proxy-Buffering für SSE-Routen und setzen Sie die
Lese-Timeouts höher als das DPD-Intervall (`proxy_buffering off;`,
`proxy_read_timeout 3600s;`, HTTP/1.1 Keep-Alive).

## 4. Host-Firewall einschränken und Null-Exposition nachweisen

Beschränken Sie TCP `443` (oder `8443`) auf dem Olivares-AI-Server auf Büro-LAN
und VPN-Client-Pools sowie gRPC-Port `8444` auf Kollektor-Subnetze:

```bash
# Beispiel mit firewalld: nur VPN-Pool und LAN-Admin-Subnetz zulassen
sudo firewall-cmd --permanent --new-zone=olivares-vpn
sudo firewall-cmd --permanent --zone=olivares-vpn --add-source=10.99.0.0/21
sudo firewall-cmd --permanent --zone=olivares-vpn --add-source=10.24.0.0/16
sudo firewall-cmd --permanent --zone=olivares-vpn --add-port=443/tcp
sudo firewall-cmd --reload
```

Prüfen Sie Listener, Expositionsrichtlinie und Nicht-Erreichbarkeit von außen:

```bash
# 1. Bestätigen, dass Olivares AI nur an der privaten RFC-1918-Adresse lauscht.
ss -ltnp | grep -E ':(443|8443|8444)\b'

# 2. Expositions- und Firewall-Diagnose von Olivares AI prüfen.
sudo olivares doctor

# 3. Von einem externen Host (VPN aus) prüfen, dass DNS nichts auflöst und TCP im Timeout endet.
dig +short ai.corp.example @1.1.1.1
curl --connect-timeout 5 https://ai.corp.example/ || echo "Verified unreachable off-VPN"
```

## Betriebliche Verifikations-Checkliste

- [ ] `ss -ltn` bestätigt, dass HTTP/HTTPS- und gRPC-Listener von Olivares AI ausschließlich an private interne Adressen gebunden sind.
- [ ] Öffentliches rekursives DNS liefert keinen A/AAAA-Eintrag für `ai.corp.example`; internes Split-DNS löst den Namen nur bei aktivem VPN auf.
- [ ] Der SAN des hochgeladenen TLS-Zertifikats entspricht `ai.corp.example` und verkettet sauber zur Unternehmens-Root-CA ohne Browserwarnung.
- [ ] Ein im Büro-LAN registrierter Passkey funktioniert nahtlos über das Unternehmens-VPN (und umgekehrt).
- [ ] Live-Sitzungsstreaming (SSE/WebSocket) läuft bei aktivem `mssfix` / TCP-MSS-Clamping (`1360`) mindestens 15 Minuten unterbrechungsfrei über das VPN.
- [ ] `olivares doctor` besteht `console-exposure` und `host-firewall`, und die administrative Zusatzprüfung ist aktiv.
- [ ] Externe Prüfungen außerhalb des VPN bestätigen null öffentliche Exposition.

## Siehe auch

- [Olivares AI im Netzwerk installieren](/de/how-to/install-on-your-network/)
- [Port und Zertifikat ändern](/de/how-to/change-port-and-certificate/)
- [Konsole außerhalb des LAN erreichen](/de/how-to/remote-console/)
- [Bereitstellung härten](/de/how-to/security-hardening/)
- [Self-Hosting](/de/how-to/self-hosting/)
- [Sicherheitsmodell](/de/explanation/security/security-model/)
