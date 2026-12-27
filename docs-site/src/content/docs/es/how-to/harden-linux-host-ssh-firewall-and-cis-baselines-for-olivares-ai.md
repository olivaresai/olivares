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

Use esta opción en un host que no ejecute ni `firewalld` ni `ufw`. Si el suyo ejecuta uno de ellos, use la opción B o C.

Las reglas son una sola tabla, `inet olivares`, para las conexiones que entran en el propio host. Las reglas de Docker, fail2ban y otros programas quedan como están, y una conexión tiene que pasar por todas.

#### Escribir el archivo con sus valores

Consulte desde dónde llega su sesión SSH y el puerto del servidor SSH:

```bash
echo "$SSH_CONNECTION"
sudo sshd -T | grep -i '^port '
```

El primer comando muestra su dirección, su puerto, la dirección del host y su puerto SSH. Guarde el archivo siguiente como `/etc/nftables.d/olivares.nft` (`sudo mkdir -p /etc/nftables.d` crea la carpeta) y sustituya los cinco valores del principio. Su dirección debe estar en `admin4` o `admin6`: la tabla cierra SSH a cualquier otra dirección. Si su red no tiene IPv6, deje los dos valores IPv6; son direcciones de ejemplo que nadie tiene.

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

La tabla descarta toda conexión que no nombra. En los contenedores y máquinas virtuales del host, eso incluye los puertos que publica Docker cuando un cliente llega por IPv6, y el DNS y el DHCP que el host da a las redes de Podman y a los invitados de libvirt. Quite el `#` de las líneas que su host necesite. No limita los puertos que publican por IPv4 los contenedores iniciados por root: esas conexiones se reenvían y no entran en el propio host. Publique ese puerto en `127.0.0.1` o en una sola dirección del host, o limítelo en la cadena `DOCKER-USER` de Docker.

#### Cargarlo con una vuelta atrás

El primer comando comprueba el archivo, el segundo borra la tabla cinco minutos después y el tercero la carga. Cada comando se ejecuta solo si el anterior funcionó:

```bash
sudo nft -c -f /etc/nftables.d/olivares.nft &&
  sudo systemd-run --collect --on-active=5min --unit=olivares-nft-undo /usr/sbin/nft delete table inet olivares &&
  sudo nft -f /etc/nftables.d/olivares.nft
```

Deje abierta esta sesión. Desde su propio equipo, inicie una segunda sesión SSH (también por IPv6, si lo usa) y abra la consola. Si ambas funcionan, conserve la tabla:

```bash
sudo systemctl stop olivares-nft-undo.timer
```

Si no funcionan, espere. Al cabo de unos cinco minutos la tabla se borra, y usted puede corregir el archivo y cargarlo de nuevo. Siga los mismos pasos cada vez que cambie el archivo. Si la unidad de más abajo ya está habilitada, sigue indicando `active` después de borrarse la tabla. `sudo nft list table inet olivares` muestra si la tabla está cargada.

#### Cargarlo en cada arranque

Guarde esta unidad como `/etc/systemd/system/olivares-nft@.service`. Solo carga y borra la tabla cuyo nombre sigue a la `@`:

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

Habilítela para la tabla:

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now olivares-nft@olivares
```

No habilite `nftables.service` para esta tabla. Cuando ese servicio se detiene o se reinicia, por ejemplo al actualizar su paquete, borra todas las reglas del host, también las de Docker. Si ya carga reglas propias de usted, la unidad vuelve a cargar esta tabla después de cada reinicio del servicio. Para quitar la tabla, ejecute `sudo systemctl disable --now olivares-nft@olivares`. Si el archivo tiene un error, recargar, reiniciar o detener la unidad deja como está la tabla cargada. Al arrancar el host todavía no hay ninguna tabla cargada, así que con un error en el archivo arranca sin esta tabla. Compruebe el archivo con `sudo nft -c -f /etc/nftables.d/olivares.nft` antes de reiniciar el host.

#### Sustituir el archivo de una versión anterior

Hasta la versión 1.0.5<!-- release-fixed -->, el archivo de esta guía empezaba con `flush ruleset`, que borra las reglas de otros programas, como Docker y fail2ban, cada vez que se carga. Además, aceptaba SSH solo desde la red de ejemplo, así que podía cerrarle el acceso por SSH. Para pasar al archivo nuevo:

1. Cargue la tabla nueva y habilite su unidad, como arriba. La tabla antigua sigue filtrando hasta el paso 3. Si el host usa `firewalld` o `ufw`, haga la opción B o C en lugar de este paso.
2. Quite `flush ruleset` y la tabla antigua del archivo antiguo, que suele ser `/etc/nftables.conf` o `/etc/sysconfig/nftables.conf`. Si el archivo no tiene nada más, ejecute `sudo systemctl disable nftables` sin `--now`, porque detener ese servicio borra todas las reglas del host.
3. Borre la tabla antigua por su nombre: `inet filter` en esta guía, e `inet olivares_host`, `inet olivares_sovereign`, `inet olivares_filter` o `inet olivares_mesh` en otras. También cerraba los puertos que sus contenedores publican por IPv4, y la tabla nueva no lo hace: limítelos primero, como se explica arriba. Mírela antes, porque otros programas también usan el nombre `inet filter`:

   ```bash
   sudo nft list table inet filter
   sudo nft delete table inet filter
   ```

4. Reinicie el host. Si no puede hacerlo ahora, reinicie los programas cuyas reglas borró el archivo antiguo. Reiniciar Docker también reinicia sus contenedores. Omita los programas que su host no tenga:

   ```bash
   sudo systemctl restart docker
   sudo systemctl restart firewalld
   sudo systemctl restart ufw
   sudo systemctl restart fail2ban
   ```

   Si Docker se reinicia sin el host, su valor predeterminado para las conexiones reenviadas se queda en `accept`. Al reiniciar el host vuelve a `drop`, salvo que un archivo de `/etc/sysctl.d` active `net.ipv4.ip_forward`. Reinicie el host en cuanto pueda.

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

Estos ajustes toman las actualizaciones de seguridad del sistema operativo y ninguna
release de Olivares AI: consulte [Actualizaciones automáticas](/es/how-to/install-from-packages/#actualizaciones-automáticas).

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
