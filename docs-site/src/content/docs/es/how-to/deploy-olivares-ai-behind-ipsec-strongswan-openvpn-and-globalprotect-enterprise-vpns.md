---
title: "Desplegar Olivares AI detrás de VPN corporativas IPsec, strongSwan, OpenVPN y GlobalProtect"
description: >-
  Publique Olivares AI autoalojado exclusivamente a través de VPN corporativas
  con enrutamiento split-tunnel, ajuste MTU/MSS para estabilidad de SSE y
  WebSocket, split-DNS interno, coherencia de SAN TLS y orígenes de passkey, y
  verificación de cero exposición pública.
---

Muchas empresas reguladas prohíben exponer consolas administrativas en la
Internet pública -incluso detrás de proxies conscientes de la identidad- y
exigen que el personal remoto acceda a las herramientas internas exclusivamente
mediante la VPN corporativa.

Esta guía explica cómo publicar un servidor Olivares AI autoalojado detrás de
**strongSwan IKEv2/IPsec**, **OpenVPN Access Server**, **Palo Alto
GlobalProtect** y **Cisco Secure Client (AnyConnect)** manteniendo estables los
flujos Server-Sent Events (SSE), coherentes las passkeys entre la oficina y el
acceso remoto, y con cero exposición pública.

## Comparativa de plataformas VPN corporativas

| Plataforma VPN | Transporte del túnel | Control split-tunnel | Mecanismo split-DNS | Control de estabilidad MTU / MSS |
|---|---|---|---|---|
| **strongSwan (IKEv2/IPsec)** | ESP / UDP 4500 (NAT-T) | Selector de tráfico `local_ts` estricto (`10.24.10.20/32`) | IKEv2 `INTERNAL_IP4_DNS` + `INTERNAL_DNS_DOMAIN` | Ajuste TCP MSS con `nftables` (`1360` bytes) + DPD |
| **OpenVPN Access Server** | UDP 1194 (preferido) / TCP 443 | `push "route 10.24.10.0 255.255.255.0"` | `push "dhcp-option DNS ..."` + `DOMAIN` | `tun-mtu 1500` + `mssfix 1360` |
| **Palo Alto GlobalProtect** | IPSec (UDP 4500) con respaldo SSL | Gateway → Client Settings → Split Tunnel Include Route | Network Services → Sufijo DNS y DNS interno | MTU de interfaz de túnel (`1400`) + ajuste MSS en zona |
| **Cisco Secure Client (AnyConnect)** | DTLS (UDP 443) con respaldo TLS | Group Policy `split-tunnel-policy tunnelspecified` + ACL | `split-dns value corp.example` | `svc dtls` + `sysopt connection tcpmss 1360` |

## 1. Vincular Olivares AI a una dirección privada y un FQDN canónico

Nunca exponga Olivares AI en una interfaz pública. Declare el único FQDN
corporativo canónico que abrirán tanto los usuarios en oficina como por VPN
(por ejemplo, `https://ai.corp.example`), cargue un certificado de su PKI
interna y, opcionalmente, mueva la consola al puerto `443` (consulte
[Cambiar el puerto y el certificado](/es/how-to/change-port-and-certificate/)).

```bash
# /etc/olivares/olivares.env
OLIVARES_PUBLIC_URL=https://ai.corp.example
OLIVARES_EXTRA_ARGS="--listen=10.24.10.20:8443 --grpc-listen=10.24.10.20:8444"
```

Tras activar la verificación adicional administrativa (código autenticador o
passkey) en **Configuración → Inicio de sesión y seguridad**, cambie el puerto
si lo desea y cargue la cadena de certificados corporativa cuyo Subject
Alternative Name (SAN) incluya `DNS:ai.corp.example`:

```bash
olivares port set 443
olivares certificate upload --cert /etc/pki/olivares/chain.pem --key /etc/pki/olivares/server-key.pem
olivares certificate show
```

### Coherencia de origen para passkeys y SAN TLS

Las passkeys WebAuthn quedan vinculadas criptográficamente al nombre de host de
la parte que confía (`ai.corp.example`). Mantenga tres reglas estrictas:

1. **Un único FQDN canónico en todos los accesos:** Tanto el DNS de la LAN de
   oficina como el split-DNS de la VPN deben resolver `ai.corp.example` a
   `10.24.10.20`. Nunca asigne un alias exclusivo de VPN como
   `ai-vpn.corp.example` ni una IP directa: los navegadores rechazan passkeys en
   IP literales y no reutilizan credenciales registradas bajo otro origen.
2. **Confianza en la CA raíz corporativa en todos los equipos gestionados:**
   Despliegue la CA emisora interna en Windows, macOS y Linux mediante MDM para
   evitar avisos de certificado (consulte
   [Instalar Olivares AI en su red](/es/how-to/install-on-your-network/)).
3. **`OLIVARES_PUBLIC_URL` alineado:** Asegúrese de que la URL declarada coincide
   exactamente con el esquema, nombre de host y puerto usados sobre la VPN.

## 2. Configurar enrutamiento split-tunnel y split-DNS interno

### strongSwan IKEv2/IPsec (`swanctl.conf`)

Envíe únicamente la subred de Olivares AI (o una ruta de host `/32`) y los
servidores DNS internos a los clientes remotos autenticados:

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

Utilice modo TUN enrutado de capa 3 sobre UDP con empuje explícito de rutas, DNS
interno y ajuste MSS para evitar cortes de SSE sobre conexiones domésticas PPPoE:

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

### Palo Alto GlobalProtect y Cisco Secure Client

- **GlobalProtect:** En **Network → GlobalProtect → Gateways → Agent → Client Settings → Split Tunnel**, añada `10.24.10.20/32` en **Access Route (Include)**, configure el DNS interno (`10.24.0.53`) y el sufijo `corp.example` en **Network Services**, y establezca la MTU de la interfaz de túnel en `1400` con ajuste TCP MSS activo en la zona VPN.
- **Cisco Secure Client (AnyConnect):** Asigne una directiva de grupo con `split-tunnel-policy tunnelspecified` y una ACL que permita `10.24.10.20/32` y el DNS interno, establezca `split-dns value corp.example`, mantenga DTLS habilitado y configure `sysopt connection tcpmss 1360` en la cabecera.

## 3. Evitar bloqueos de SSE y WebSocket mediante ajuste MTU/MSS

Olivares AI utiliza conexiones HTTPS Server-Sent Events (SSE) y WebSocket de
larga duración para la transmisión en vivo de sesiones. Sobre IPsec ESP + UDP
NAT-T + PPPoE residencial (`1492` bytes), los registros TLS de gran tamaño
provocan agujeros negros de Path MTU cuando firewalls intermedios descartan los
paquetes ICMP Fragmentation Needed.

Limite el TCP MSS en la pasarela VPN (o en la interfaz del servidor Olivares AI
orientada a la VPN) para que ambos extremos negocien un tamaño de segmento
seguro:

```bash
# nftables: fijar TCP MSS a 1360 bytes para el tráfico desde/hacia los rangos VPN.
sudo nft add table inet vpn_mss
sudo nft add chain inet vpn_mss forward '{ type filter hook forward priority mangle; policy accept; }'
sudo nft add rule inet vpn_mss forward ip saddr 10.99.0.0/21 tcp flags syn tcp option maxseg size set 1360
sudo nft add rule inet vpn_mss forward ip daddr 10.99.0.0/21 tcp flags syn tcp option maxseg size set 1360
```

Si existe un proxy inverso interno (como nginx) entre la pasarela VPN y
Olivares AI, desactive el almacenamiento en búfer para rutas SSE y configure
tiempos de espera de lectura superiores al intervalo DPD (`proxy_buffering off;`,
`proxy_read_timeout 3600s;`, keep-alive HTTP/1.1).

## 4. Restringir el cortafuegos del host y verificar cero exposición pública

Restrinja el puerto TCP `443` (u `8443`) en el servidor Olivares AI únicamente a
la LAN de oficina y a los rangos de clientes VPN, y el puerto gRPC `8444` a las
subredes de colectores:

```bash
# Ejemplo con firewalld: admitir solo rango VPN y subred administrativa LAN
sudo firewall-cmd --permanent --new-zone=olivares-vpn
sudo firewall-cmd --permanent --zone=olivares-vpn --add-source=10.99.0.0/21
sudo firewall-cmd --permanent --zone=olivares-vpn --add-source=10.24.0.0/16
sudo firewall-cmd --permanent --zone=olivares-vpn --add-port=443/tcp
sudo firewall-cmd --reload
```

Verifique sockets en escucha, política de exposición e inaccesibilidad externa:

```bash
# 1. Confirmar que Olivares AI escucha únicamente en la dirección privada RFC 1918.
ss -ltnp | grep -E ':(443|8443|8444)\b'

# 2. Comprobar diagnósticos de exposición y cortafuegos de Olivares AI.
sudo olivares doctor

# 3. Desde un host externo sin VPN, confirmar que DNS no resuelve y TCP agota el tiempo.
dig +short ai.corp.example @1.1.1.1
curl --connect-timeout 5 https://ai.corp.example/ || echo "Verified unreachable off-VPN"
```

## Lista de verificación operativa

- [ ] `ss -ltn` confirma que los puertos HTTP/HTTPS y gRPC de Olivares AI están vinculados únicamente a direcciones internas privadas.
- [ ] El DNS recursivo público no devuelve ningún registro A/AAAA para `ai.corp.example`; el split-DNS interno lo resuelve solo con la VPN conectada.
- [ ] El SAN del certificado TLS cargado coincide con `ai.corp.example` y encadena correctamente con la CA raíz corporativa sin avisos en el navegador.
- [ ] Una passkey registrada en la LAN de oficina inicia sesión sin incidencias a través de la VPN corporativa (y viceversa).
- [ ] La transmisión en vivo (SSE/WebSocket) permanece ininterrumpida durante al menos 15 minutos sobre la VPN con `mssfix` / ajuste TCP MSS (`1360`) activo.
- [ ] `olivares doctor` supera las comprobaciones `console-exposure` y `host-firewall`, y la verificación adicional administrativa está activada.
- [ ] Las pruebas externas fuera de la VPN confirman cero exposición pública.

## Véase también

- [Instalar Olivares AI en su red](/es/how-to/install-on-your-network/)
- [Cambiar el puerto y el certificado](/es/how-to/change-port-and-certificate/)
- [Alcanzar la consola fuera de la LAN](/es/how-to/remote-console/)
- [Endurecer el despliegue](/es/how-to/security-hardening/)
- [Autoalojamiento](/es/how-to/self-hosting/)
- [Modelo de seguridad](/es/explanation/security/security-model/)
