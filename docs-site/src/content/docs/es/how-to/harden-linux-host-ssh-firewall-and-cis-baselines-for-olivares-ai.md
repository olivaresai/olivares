---
title: "Endurecer un host Linux con SSH, firewall y líneas base CIS"
description: >-
  Lista de endurecimiento Linux para servidores Olivares AI: acceso SSH
  por bastión, reglas default-deny con nftables/ufw/firewalld, sysctl seguro y
  preparación para líneas base CIS/DISA STIG (sin declarar conformidad formal).
---

Olivares AI incluye una unidad systemd endurecida, TLS activado por defecto y
confinamiento del sistema operativo para cada sesión. Esos controles de
aplicación siguen dependiendo de un host Linux bien endurecido debajo. Esta guía
cubre los controles a nivel de host para servidores en producción Ubuntu,
Debian, Rocky Linux, AlmaLinux o RHEL que ejecutan Olivares AI sin romper
el confinamiento de sesiones.

:::note[Alcance por edición]
El endurecimiento del host, el confinamiento de sesiones por el sistema
operativo, los perfiles de AppArmor, `olivares doctor` y la unidad systemd
endurecida aplican a **todas las ediciones** (Community, Engineer y Business).
Las **imágenes de contenedor FIPS y DISA STIG**, el colector perimetral por mTLS
en el puerto `8444` y las listas de red permitidas son capacidades de
**Olivares AI Business**. La instalación aislada (air-gap) y los paquetes de
actualización sin conexión requieren un contrato **Olivares AI Enterprise**.
Consulte [open core y licenciamiento](/es/explanation/open-core-and-licensing/).
:::

## 1. Restringir SSH tras un bastión con certificados o claves

Nunca exponga el puerto `22/tcp` a Internet público ni permita autenticación por
contraseña en un host que almacena `/var/lib/olivares` (clave de firma de
auditoría, almacén sellado de secretos y material TLS).

Cree un archivo drop-in en `/etc/ssh/sshd_config.d/90-olivares-hardening.conf`:

```text
# Exigir únicamente autenticación por clave o certificado SSH
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
AuthenticationMethods publickey

# Restringir reenvíos y sesiones inactivas
AllowTcpForwarding no
AllowAgentForwarding no
X11Forwarding no
PermitTunnel no
ClientAliveInterval 300
ClientAliveCountMax 2
MaxAuthTries 3

# Permitir solo el grupo dedicado de operaciones
AllowGroups ops-admins
```

Si su organización opera una Autoridad Certificadora (CA) SSH interna, agregue
`TrustedUserCAKeys /etc/ssh/trusted-user-ca.pub` para que los operadores se
autentiquen mediante certificados SSH firmados de corta duración emitidos desde
un host bastión en lugar de claves estáticas.

Valide la configuración antes de recargar el servicio:

```bash
sudo sshd -t && sudo systemctl reload sshd
```

## 2. Configurar reglas default-deny en el firewall del host

Las instalaciones mediante paquetes `.deb` y `.rpm` **no** abren puertos en el
firewall automáticamente. Por defecto, Olivares AI escucha en `8443/tcp`
(consola y API HTTP) y `8444/tcp` (listener gRPC para colectores perimetrales de
Business). Los navegadores solo necesitan `8443/tcp`. Si ejecuta un proxy
inverso en el mismo host, vincule Olivares AI a loopback
(`--listen 127.0.0.1:8443`) y permita únicamente `443/tcp` desde el exterior.

| Puerto | Protocolo | Propósito | Origen recomendado |
|---|---|---|---|
| `22` | TCP | Administración SSH | Solo subred de bastión o gestión |
| `8443` | TCP | Consola y API HTTP (TLS) | Proxy inverso, VPN o LAN corporativa |
| `8444` | TCP | Colector perimetral gRPC (mTLS, Business) | Solo subredes de colectores (cerrado si no se usa) |

### Opción A: `nftables` (denegación de entrada por defecto)

```nft
#!/usr/sbin/nft -f
flush ruleset

table inet filter {
  chain input {
    type filter hook input priority 0; policy drop;

    iifname "lo" accept
    ct state established,related accept
    ct state invalid drop

    # SSH solo desde la subred del bastión
    ip saddr 198.51.100.0/24 tcp dport 22 accept

    # Consola/API de Olivares AI desde LAN o VPN
    ip saddr 203.0.113.0/24 tcp dport 8443 accept

    # Opcional: colectores perimetrales Business sobre mTLS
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

### Opción B: `firewalld` (RHEL, AlmaLinux, Rocky Linux)

Los paquetes `.deb` y `.rpm` incluyen `/usr/lib/firewalld/services/olivares.xml`
(`8443/tcp` y `8444/tcp`). Para aplicar denegación por defecto con restricción
de origen, utilice reglas enriquecidas (rich rules) en lugar de abrir los
puertos globalmente:

```bash
sudo firewall-cmd --permanent --zone=public --add-rich-rule='rule family="ipv4" source address="203.0.113.0/24" port port="8443" protocol="tcp" accept'
sudo firewall-cmd --permanent --zone=public --add-rich-rule='rule family="ipv4" source address="198.51.100.0/24" service name="ssh" accept'
sudo firewall-cmd --permanent --zone=public --remove-service=ssh
sudo firewall-cmd --reload
```

### Opción C: `ufw` (Ubuntu y Debian)

El paquete `.deb` incluye el perfil `/etc/ufw/applications.d/olivares`
(`Olivares AI`). Aplique denegación de entrada por defecto y limite el acceso
por subred:

```bash
sudo ufw default deny incoming
sudo ufw default allow outgoing
sudo ufw allow from 198.51.100.0/24 to any port 22 proto tcp
sudo ufw allow from 203.0.113.0/24 to any port 8443 proto tcp
sudo ufw enable
```

Después de aplicar las reglas, verifíquelas con `sudo olivares doctor`. Su
comprobación `host-firewall` informa si el firewall admite los puertos
configurados sin exponer secretos.

## 3. Aplicar endurecimiento base `sysctl` de forma segura

Muchos perfiles CIS Linux Benchmark y DISA STIG incluyen parámetros `sysctl`.
Cree `/etc/sysctl.d/90-olivares-hardening.conf`:

```ini
# Endurecimiento de la pila de red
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

# Protección de punteros del kernel, dmesg, ptrace y enlaces del sistema de archivos
kernel.kptr_restrict = 2
kernel.dmesg_restrict = 1
kernel.yama.ptrace_scope = 1
fs.protected_hardlinks = 1
fs.protected_symlinks = 1
fs.suid_dumpable = 0
```

Recargue los ajustes:

```bash
sudo sysctl --system
```

:::caution[Conserve el confinamiento por namespaces de Linux]
Olivares AI confina cada sesión mediante namespaces `user`, `net` y `mnt` de
Linux (además de `pid`, `ipc` y `uts` en hosts multiusuario y `/dev/net/tun`
para el enrutamiento de sesión). **No** configure
`kernel.unprivileged_userns_clone=0` ni `user.max_user_namespaces=0`, y **no**
añada `ProtectKernelTunables=true` ni `ProtectKernelLogs=true` a un override de
la unidad systemd `olivares`. Enmascarar entradas de `/proc` impide que las
sesiones monten su propio `/proc` en servidores multiusuario. Consulte
[instalar desde paquetes](/es/how-to/install-from-packages/).
:::

## 4. Activar actualizaciones de seguridad automáticas y proteger el directorio de datos

Mantenga el sistema operativo parcheado sin saltos de versión mayor desatendidos:

- **Debian / Ubuntu**: Instale `unattended-upgrades`, habilite únicamente
  orígenes de seguridad en `/etc/apt/apt.conf.d/50unattended-upgrades` y
  programe reinicios controlados en ventanas de mantenimiento.
- **RHEL / AlmaLinux / Rocky Linux**: Instale `dnf-automatic`, configure
  `upgrade_type = security` y `apply_updates = yes` en `/etc/dnf/automatic.conf`
  y active `dnf-automatic.timer`.

Verifique propietario y permisos en `/var/lib/olivares` para que solo el usuario
de servicio `olivares` pueda leer claves y secretos sellados:

```bash
sudo stat -c '%U:%G %a %n' /var/lib/olivares /var/lib/olivares/audit-signing.key
```

El directorio debe pertenecer a `olivares:olivares` con modo `0700` o `0750`, y
los archivos de clave privada (`audit-signing.key`, `secret-store.key`,
`tls.key`) deben mantenerse en `0600`.

## 5. Responsabilidades para líneas base CIS/DISA STIG

| Área de control | Responsabilidad del host (todas las ediciones) | Capa de Olivares AI |
|---|---|---|
| Control de acceso y MFA | Autenticación SSH por clave/certificado vía bastión, `AllowGroups` | Passkeys, TOTP, política step-up (todas las ediciones); SSO, tarjetas PIV/CAC, listas de red permitidas (Business) |
| Firewall del host y TLS | Default-deny con `nftables`/`firewalld`/`ufw`, terminación TLS | TLS activado por defecto, opción de enlace loopback, mTLS en puerto `8444` (Business) |
| Control de acceso obligatorio | SELinux en modo enforcing o perfiles AppArmor cargados | Perfiles AppArmor de sesión incluidos (todas las ediciones); unidad systemd endurecida |
| Líneas base criptográficas y STIG | Políticas criptográficas FIPS del SO y `sysctl` CIS Nivel 1/2 | Imágenes de contenedor FIPS y DISA STIG (Business); registro de auditoría firmado con Ed25519 (todas las ediciones) |
| Integridad y evidencia de auditoría | Reenvío off-box de syslog/journal, reglas `auditd` | `olivares audit verify` (todas las ediciones); envío SIEM y archivo WORM (Business) |

Para entornos regulados con Kubernetes o contenedores, despliegue las imágenes
de contenedor FIPS/STIG de **Olivares AI Business** por digest y verifique las
firmas del lanzamiento antes del despliegue. Consulte
[verificar un lanzamiento](/es/how-to/verify-a-release/) e
[instalación air-gap](/es/how-to/air-gap-install/) (Olivares AI Enterprise).

## 6. Lista de verificación posterior al endurecimiento

Ejecute estos comandos tras aplicar los cambios en el host:

```bash
sudo olivares doctor
olivares audit verify
sudo curl -fsS --cacert /var/lib/olivares/tls.crt https://127.0.0.1:8443/readyz
```

Confirme que `olivares doctor` devuelve `pass` en las comprobaciones requeridas,
que `olivares audit verify` valida el registro firmado y que `/readyz` responde
HTTP `200` con `"status":"ok"`.

## Relacionado

- [Endurecer un despliegue](/es/how-to/security-hardening/): valores seguros de aplicación, aprobaciones y mTLS.
- [Instalar desde paquetes](/es/how-to/install-from-packages/): perfiles de firewall empaquetados y unidad systemd endurecida.
- [Modelo de seguridad](/es/explanation/security/security-model/): límites de confianza y garantías de auditoría.
- [Autoalojamiento](/es/how-to/self-hosting/): topologías de proxy inverso y TLS.
