---
title: "Deploy Olivares AI behind IPsec, strongSwan, OpenVPN, and GlobalProtect enterprise VPNs"
description: >-
  Publish self-hosted Olivares AI exclusively over corporate VPNs with
  split-tunnel routing, MTU/MSS clamping for SSE and WebSocket stability,
  internal split-DNS, consistent TLS SAN and passkey origins, and verified zero
  public exposure.
---

Many regulated enterprises prohibit exposing administrative consoles to the
public internet - even behind identity-aware proxies - and require remote staff to
reach internal tools exclusively over the corporate VPN.

This playbook shows how to publish a self-hosted Olivares AI server behind
**strongSwan IKEv2/IPsec**, **OpenVPN Access Server**, **Palo Alto
GlobalProtect**, and **Cisco Secure Client (AnyConnect)** while keeping live
Server-Sent Events (SSE) streams stable, passkeys consistent across office and
remote networks, and public exposure at zero.

## Enterprise VPN platform comparison

| VPN platform | Tunnel transport | Split-tunnel control | Split-DNS mechanism | MTU / MSS stability lever |
|---|---|---|---|---|
| **strongSwan (IKEv2/IPsec)** | ESP / UDP 4500 (NAT-T) | Narrow `local_ts` traffic selector (`10.24.10.20/32`) | IKEv2 `INTERNAL_IP4_DNS` + `INTERNAL_DNS_DOMAIN` | `nftables` TCP MSS clamping (`1360` bytes) + DPD |
| **OpenVPN Access Server** | UDP 1194 (preferred) / TCP 443 | `push "route 10.24.10.0 255.255.255.0"` | `push "dhcp-option DNS ..."` + `DOMAIN` | `tun-mtu 1500` + `mssfix 1360` |
| **Palo Alto GlobalProtect** | IPSec (UDP 4500) with SSL fallback | Gateway → Client Settings → Split Tunnel Include Route | Network Services → DNS Suffix & Internal DNS | Tunnel Interface MTU (`1400`) + Zone MSS adjust |
| **Cisco Secure Client (AnyConnect)** | DTLS (UDP 443) with TLS fallback | Group Policy `split-tunnel-policy tunnelspecified` + ACL | `split-dns value corp.example` | `svc dtls` + `sysopt connection tcpmss 1360` |

## 1. Bind Olivares AI to a private address and canonical FQDN

Never expose Olivares AI on a public interface. Declare the single canonical
corporate FQDN that both on-campus and VPN users will open (for example,
`https://ai.corp.example`), upload a certificate from your internal PKI, and
optionally move the console to port `443` (see
[Change the port and the certificate](/how-to/change-port-and-certificate/)).

```bash
# /etc/olivares/olivares.env
OLIVARES_PUBLIC_URL=https://ai.corp.example
OLIVARES_EXTRA_ARGS="--listen=10.24.10.20:8443 --grpc-listen=10.24.10.20:8444"
```

After enabling administrative step-up (authenticator code or passkey) under
**Settings → Sign-in and security**, move the console port if desired and upload
your corporate certificate chain whose Subject Alternative Name (SAN) includes
`DNS:ai.corp.example`:

```bash
olivares port set 443
olivares certificate upload --cert /etc/pki/olivares/chain.pem --key /etc/pki/olivares/server-key.pem
olivares certificate show
```

### Passkey and TLS SAN origin consistency

WebAuthn passkeys are cryptographically bound to the relying-party hostname
(such as `ai.corp.example`). Keep three rules strict:

1. **One canonical FQDN everywhere:** Office LAN DNS and VPN split-DNS must both
   resolve `ai.corp.example` to `10.24.10.20`. Never give VPN users a separate
   alias like `ai-vpn.corp.example` or a raw IP address - browsers refuse passkeys
   on raw IPs and will not match credentials registered under a different origin.
2. **Trust the corporate root CA on all managed endpoints:** Deploy the internal
   issuing CA to Windows, macOS, and Linux trust stores via MDM so browsers
   never show certificate warnings (see
   [Install Olivares AI on your network](/how-to/install-on-your-network/)).
3. **Keep `OLIVARES_PUBLIC_URL` aligned:** Ensure the declared public URL matches
   the exact scheme, hostname, and port users type over the VPN.

## 2. Configure split-tunnel routing and internal split-DNS

### strongSwan IKEv2/IPsec (`swanctl.conf`)

Push only the Olivares AI subnet (or `/32` host route) and internal DNS
resolvers to authenticated remote clients:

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

Use routed Layer-3 TUN mode over UDP with explicit route push, internal DNS,
and MSS clamping so SSE streams do not stall over home Broadband/PPPoE links:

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

- **GlobalProtect:** Under **Network → GlobalProtect → Gateways → Agent → Client Settings → Split Tunnel**, add `10.24.10.20/32` to **Access Route (Include)**, configure internal DNS (`10.24.0.53`) and suffix `corp.example` under **Network Services**, and set the tunnel interface MTU to `1400` with TCP MSS adjustment enabled on the VPN zone.
- **Cisco Secure Client (AnyConnect):** Assign a group policy with `split-tunnel-policy tunnelspecified`, reference an ACL permitting `10.24.10.20/32` and internal DNS, set `split-dns value corp.example`, keep DTLS enabled, and configure `sysopt connection tcpmss 1360` on the headend.

## 3. Prevent SSE and WebSocket stalls with MTU/MSS clamping

Olivares AI uses long-lived HTTPS Server-Sent Events (SSE) and WebSocket
connections for live session streaming. Over IPsec ESP + UDP NAT-T + residential
PPPoE (`1492` bytes), oversized TLS records or JSON frames trigger Path MTU
black holes when intermediate firewalls drop ICMP Fragmentation Needed packets.

Clamp TCP MSS on the VPN gateway (or on the Olivares AI host interface facing
the VPN) so both directions negotiate a safe segment size:

```bash
# nftables: clamp TCP MSS to 1360 bytes for traffic to/from the VPN client pools.
sudo nft add table inet vpn_mss
sudo nft add chain inet vpn_mss forward '{ type filter hook forward priority mangle; policy accept; }'
sudo nft add rule inet vpn_mss forward ip saddr 10.99.0.0/21 tcp flags syn tcp option maxseg size set 1360
sudo nft add rule inet vpn_mss forward ip daddr 10.99.0.0/21 tcp flags syn tcp option maxseg size set 1360
```

If an internal reverse proxy (such as nginx) sits between the VPN gateway and
Olivares AI, disable proxy buffering for SSE routes and set read timeouts above
your VPN dead-peer-detection interval (`proxy_buffering off;`,
`proxy_read_timeout 3600s;`, HTTP/1.1 keep-alive).

## 4. Restrict host firewall and verify zero public exposure

Restrict TCP `443` (or `8443`) on the Olivares AI server to your office LAN and
VPN client pools only, and restrict gRPC port `8444` to collector subnets:

```bash
# Example with nftables / firewalld rich rules: admit only VPN pool and LAN admin subnet
sudo firewall-cmd --permanent --new-zone=olivares-vpn
sudo firewall-cmd --permanent --zone=olivares-vpn --add-source=10.99.0.0/21
sudo firewall-cmd --permanent --zone=olivares-vpn --add-source=10.24.0.0/16
sudo firewall-cmd --permanent --zone=olivares-vpn --add-port=443/tcp
sudo firewall-cmd --reload
```

Verify listeners, exposure policy, and external unreachability from both the
server and an unauthenticated external network:

```bash
# 1. Confirm Olivares AI binds only to the private RFC 1918 address, never 0.0.0.0 or a public IP.
ss -ltnp | grep -E ':(443|8443|8444)\b'

# 2. Check Olivares AI exposure and firewall diagnostics.
sudo olivares doctor

# 3. From a disconnected external host (VPN off), confirm DNS does not resolve and TCP times out.
dig +short ai.corp.example @1.1.1.1
curl --connect-timeout 5 https://ai.corp.example/ || echo "Verified unreachable off-VPN"
```

## Operational verification checklist

- [ ] `ss -ltn` confirms the Olivares AI HTTP/HTTPS and gRPC listeners bind only to private internal addresses.
- [ ] Public recursive DNS returns no A/AAAA record for `ai.corp.example`; internal split-DNS resolves it only when the VPN is connected.
- [ ] The uploaded TLS certificate SAN matches `ai.corp.example` and chains cleanly to the corporate root CA without browser warnings.
- [ ] A passkey enrolled on the office LAN signs in cleanly over the corporate VPN (and vice versa).
- [ ] Live session streaming (SSE/WebSocket) remains uninterrupted for at least 15 minutes over the VPN with `mssfix` / TCP MSS clamping (`1360`) active.
- [ ] `olivares doctor` passes `console-exposure` and `host-firewall` checks, and administrative step-up is enabled.
- [ ] External off-VPN probes to the corporate perimeter confirm zero public exposure.

## See also

- [Install Olivares AI on your network](/how-to/install-on-your-network/)
- [Change the port and the certificate](/how-to/change-port-and-certificate/)
- [Reach the console outside your LAN](/how-to/remote-console/)
- [Harden your deployment](/how-to/security-hardening/)
- [Self-hosting](/how-to/self-hosting/)
- [Security model](/explanation/security/security-model/)
