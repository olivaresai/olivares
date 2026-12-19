---
title: "Déployer Olivares AI derrière des VPN d'entreprise IPsec, strongSwan, OpenVPN et GlobalProtect"
description: >-
  Publiez Olivares AI auto-hébergé exclusivement via vos VPN d'entreprise avec
  routage split-tunnel, clamping MTU/MSS pour la stabilité SSE et WebSocket,
  split-DNS interne, cohérence des SAN TLS et origines passkey, et vérification
  d'une exposition publique nulle.
---

De nombreuses entreprises réglementées interdisent d'exposer les consoles
d'administration sur l'Internet public - même derrière des proxys conscients de
l'identité - et imposent aux collaborateurs distants de passer exclusivement
par le VPN d'entreprise.

Ce guide explique comment publier un serveur Olivares AI auto-hébergé derrière
**strongSwan IKEv2/IPsec**, **OpenVPN Access Server**, **Palo Alto
GlobalProtect** et **Cisco Secure Client (AnyConnect)** tout en préservant la
stabilité des flux Server-Sent Events (SSE), la cohérence des passkeys entre le
bureau et le télétravail, et une exposition publique strictement nulle.

## Comparatif des plateformes VPN d'entreprise

| Plateforme VPN | Transport du tunnel | Contrôle split-tunnel | Mécanisme split-DNS | Levier de stabilité MTU / MSS |
|---|---|---|---|---|
| **strongSwan (IKEv2/IPsec)** | ESP / UDP 4500 (NAT-T) | Sélecteur de trafic `local_ts` restreint (`10.24.10.20/32`) | IKEv2 `INTERNAL_IP4_DNS` + `INTERNAL_DNS_DOMAIN` | Clamping TCP MSS via `nftables` (`1360` octets) + DPD |
| **OpenVPN Access Server** | UDP 1194 (recommandé) / TCP 443 | `push "route 10.24.10.0 255.255.255.0"` | `push "dhcp-option DNS ..."` + `DOMAIN` | `tun-mtu 1500` + `mssfix 1360` |
| **Palo Alto GlobalProtect** | IPSec (UDP 4500) avec repli SSL | Gateway → Client Settings → Split Tunnel Include Route | Network Services → Suffixe DNS et DNS interne | MTU d'interface tunnel (`1400`) + ajustement MSS de zone |
| **Cisco Secure Client (AnyConnect)** | DTLS (UDP 443) avec repli TLS | Group Policy `split-tunnel-policy tunnelspecified` + ACL | `split-dns value corp.example` | `svc dtls` + `sysopt connection tcpmss 1360` |

## 1. Lier Olivares AI à une adresse privée et un FQDN canonique

N'exposez jamais Olivares AI sur une interface publique. Déclarez l'unique FQDN
d'entreprise canonique que les utilisateurs ouvriront au bureau comme via VPN
(par exemple `https://ai.corp.example`), importez un certificat issu de votre
PKI interne et déplacez si souhaité la console sur le port `443` (voir
[Changer le port et le certificat](/fr/how-to/change-port-and-certificate/)).

```bash
# /etc/olivares/olivares.env
OLIVARES_PUBLIC_URL=https://ai.corp.example
OLIVARES_EXTRA_ARGS="--listen=10.24.10.20:8443 --grpc-listen=10.24.10.20:8444"
```

Après avoir activé la vérification supplémentaire d'administration (code
d'authentification ou passkey) dans **Paramètres → Connexion et sécurité**,
ajustez le port si nécessaire et importez la chaîne de certificats d'entreprise
dont le Subject Alternative Name (SAN) couvre `DNS:ai.corp.example` :

```bash
olivares port set 443
olivares certificate upload --cert /etc/pki/olivares/chain.pem --key /etc/pki/olivares/server-key.pem
olivares certificate show
```

### Cohérence d'origine entre passkeys et SAN TLS

Les passkeys WebAuthn sont liés cryptographiquement au nom d'hôte de la partie
utilisatrice (`ai.corp.example`). Appliquez strictement ces trois règles :

1. **Un seul FQDN canonique partout :** Le DNS du réseau de bureau et le
   split-DNS du VPN doivent tous deux résoudre `ai.corp.example` vers
   `10.24.10.20`. Ne créez jamais d'alias dédié au VPN (`ai-vpn.corp.example`)
   ni d'accès par adresse IP brute : les navigateurs refusent les passkeys sur
   IP et ne font pas correspondre un identifiant enregistré sur une autre
   origine.
2. **Confiance dans la CA racine d'entreprise sur tous les postes gérés :**
   Déployez la CA émettrice interne sur Windows, macOS et Linux par MDM afin
   d'éviter tout avertissement de certificat (voir
   [Installer Olivares AI sur votre réseau](/fr/how-to/install-on-your-network/)).
3. **`OLIVARES_PUBLIC_URL` aligné :** Vérifiez que l'URL déclarée correspond
   exactement au schéma, au nom d'hôte et au port utilisés via le VPN.

## 2. Configurer le routage split-tunnel et le split-DNS interne

### strongSwan IKEv2/IPsec (`swanctl.conf`)

Poussez uniquement le sous-réseau d'Olivares AI (ou une route hôte `/32`) et
les résolveurs DNS internes aux clients distants authentifiés :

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

Utilisez le mode TUN routé de couche 3 sur UDP avec envoi explicite de routes,
DNS interne et clamping MSS afin d'éviter les blocages SSE sur les accès
résidentiels PPPoE :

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

### Palo Alto GlobalProtect et Cisco Secure Client

- **GlobalProtect :** Dans **Network → GlobalProtect → Gateways → Agent → Client Settings → Split Tunnel**, ajoutez `10.24.10.20/32` sous **Access Route (Include)**, renseignez le DNS interne (`10.24.0.53`) et le suffixe `corp.example` dans **Network Services**, puis fixez la MTU de l'interface tunnel à `1400` avec ajustement TCP MSS activé sur la zone VPN.
- **Cisco Secure Client (AnyConnect) :** Attribuez une stratégie de groupe avec `split-tunnel-policy tunnelspecified` et une ACL autorisant `10.24.10.20/32` ainsi que le DNS interne, configurez `split-dns value corp.example`, gardez DTLS actif et appliquez `sysopt connection tcpmss 1360` sur la tête de pont.

## 3. Prévenir les blocages SSE et WebSocket grâce au clamping MTU/MSS

Olivares AI s'appuie sur des connexions HTTPS Server-Sent Events (SSE) et
WebSocket persistantes pour le flux d'activité en direct. Sur IPsec ESP + UDP
NAT-T + PPPoE résidentiel (`1492` octets), des enregistrements TLS trop grands
provoquent des trous noirs Path MTU lorsque des pare-feu intermédiaires filtrent
les paquets ICMP Fragmentation Needed.

Limitez la TCP MSS sur la passerelle VPN (ou sur l'interface du serveur
Olivares AI orientée vers le VPN) afin que les deux extrémités négocient une
taille de segment sûre :

```bash
# nftables : limiter la TCP MSS à 1360 octets pour le trafic depuis/vers les pools VPN.
sudo nft add table inet vpn_mss
sudo nft add chain inet vpn_mss forward '{ type filter hook forward priority mangle; policy accept; }'
sudo nft add rule inet vpn_mss forward ip saddr 10.99.0.0/21 tcp flags syn tcp option maxseg size set 1360
sudo nft add rule inet vpn_mss forward ip daddr 10.99.0.0/21 tcp flags syn tcp option maxseg size set 1360
```

Si un proxy inverse interne (tel que nginx) se trouve entre la passerelle VPN et
Olivares AI, désactivez la mise en tampon sur les routes SSE et réglez les
délais de lecture au-delà de l'intervalle DPD (`proxy_buffering off;`,
`proxy_read_timeout 3600s;`, keep-alive HTTP/1.1).

## 4. Restreindre le pare-feu hôte et vérifier l'absence d'exposition publique

Limitez le port TCP `443` (ou `8443`) sur le serveur Olivares AI au seul réseau
de bureau et aux pools clients VPN, et réservez le port gRPC `8444` aux
sous-réseaux de collecteurs :

```bash
# Exemple avec firewalld : autoriser uniquement le pool VPN et le sous-réseau d'administration LAN
sudo firewall-cmd --permanent --new-zone=olivares-vpn
sudo firewall-cmd --permanent --zone=olivares-vpn --add-source=10.99.0.0/21
sudo firewall-cmd --permanent --zone=olivares-vpn --add-source=10.24.0.0/16
sudo firewall-cmd --permanent --zone=olivares-vpn --add-port=443/tcp
sudo firewall-cmd --reload
```

Contrôlez les sockets en écoute, la politique d'exposition et l'inaccessibilité
depuis l'extérieur :

```bash
# 1. Confirmer qu'Olivares AI n'écoute que sur l'adresse privée RFC 1918.
ss -ltnp | grep -E ':(443|8443|8444)\b'

# 2. Vérifier les diagnostics d'exposition et de pare-feu d'Olivares AI.
sudo olivares doctor

# 3. Depuis un hôte externe hors VPN, confirmer que le DNS ne résout pas et que TCP expire.
dig +short ai.corp.example @1.1.1.1
curl --connect-timeout 5 https://ai.corp.example/ || echo "Verified unreachable off-VPN"
```

## Liste de vérification opérationnelle

- [ ] `ss -ltn` confirme que les ports HTTP/HTTPS et gRPC d'Olivares AI sont liés uniquement à des adresses internes privées.
- [ ] Le DNS récursif public ne renvoie aucun enregistrement A/AAAA pour `ai.corp.example` ; le split-DNS interne ne le résout que VPN connecté.
- [ ] Le SAN du certificat TLS importé correspond à `ai.corp.example` et remonte proprement vers la CA racine d'entreprise sans avertissement navigateur.
- [ ] Un passkey enregistré sur le LAN du bureau permet de se connecter sans erreur via le VPN d'entreprise (et inversement).
- [ ] Le flux de session en direct (SSE/WebSocket) reste continu pendant au moins 15 minutes via le VPN avec `mssfix` / clamping TCP MSS (`1360`) actif.
- [ ] `olivares doctor` valide les contrôles `console-exposure` et `host-firewall`, et la vérification administrative supplémentaire est activée.
- [ ] Les tests externes hors VPN confirment une exposition publique nulle.

## Voir aussi

- [Installer Olivares AI sur votre réseau](/fr/how-to/install-on-your-network/)
- [Changer le port et le certificat](/fr/how-to/change-port-and-certificate/)
- [Accéder à la console hors du LAN](/fr/how-to/remote-console/)
- [Durcir le déploiement](/fr/how-to/security-hardening/)
- [Auto-hébergement](/fr/how-to/self-hosting/)
- [Modèle de sécurité](/fr/explanation/security/security-model/)
