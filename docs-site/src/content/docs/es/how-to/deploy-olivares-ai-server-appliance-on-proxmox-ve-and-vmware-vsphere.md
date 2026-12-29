---
title: "Desplegar el appliance Olivares AI Server en Proxmox VE y VMware vSphere"
description: >-
  Guía empresarial para desplegar el appliance virtual Olivares AI Server
  (QCOW2 y OVA) en Proxmox VE y VMware vSphere/ESXi con UEFI, aprovisionamiento
  NoCloud cloud-init, aislamiento de zonas firewalld, verificación SELinux y
  procedimientos seguros de actualización y reversión.
---

Olivares AI Server es una imagen de sistema instalable basada en AlmaLinux 10
que integra el motor de Olivares AI, la consola web, la política SELinux, las
zonas de `firewalld` y la administración del host (Cockpit). La imagen instala
Olivares AI Community; aplicar una licencia actualiza el appliance en ejecución
a Olivares AI Engineer u Olivares AI Business sin reconstruir la máquina virtual.

Esta guía cubre el despliegue del perfil `server` en **Proxmox VE** (imagen de
disco QCOW2) y **VMware vSphere / ESXi** (archivo OVA), la verificación de
integridad antes de importar, la inyección de configuración de host y red con
NoCloud `cloud-init`, la validación posterior al arranque de salud y SELinux, la
diferencia entre instantáneas del hipervisor y copias de seguridad consistentes
de recuperación ante desastres, y la actualización y reversión seguras.

## Requisitos previos y dimensionamiento

Revisa los requisitos de hardware, firmware y red antes de importar una imagen.

| Requisito | Mínimo / Predeterminado | Recomendación en producción | Notas |
|---|---|---|---|
| Arquitectura de CPU | x86-64-v3 (línea base de AlmaLinux 10) | Paso directo de CPU del host (`host` en Proxmox; modo EVC compatible en vSphere) | Obligatorio para AlmaLinux 10; un modelo genérico `kvm64` no arranca |
| vCPU | 2 vCPU | 4-8 vCPU | Coincide como mínimo con el valor predeterminado del OVA (`2 vCPU`) |
| Memoria | 4096 MiB (4 GiB) | 8-16 GiB | Aumenta al ejecutar PostgreSQL local o alto volumen de auditoría |
| Disco de sistema | Disco virtual de 12 GiB (tamaño de entrega) | 40-100 GiB con aprovisionamiento ligero | `cloud-init` (`growpart` y `resize_rootfs`) amplía el sistema de archivos raíz en el primer arranque |
| Disco de copias (opcional) | Ninguno | Disco virtual dedicado (ext4) | Montado en `/mnt/olivares-backups/<filesystem-uuid>` con contexto SELinux |
| Firmware | UEFI (con respaldo BIOS en disco) | OVMF UEFI / vSphere EFI + Secure Boot | El OVA solicita `efi` con `uefi.secureBoot.enabled=true` |
| Interfaz de red | DHCP en `eth0` | IP estática en VLAN dedicada de servicio/gestión | Las imágenes desactivan nombres predecibles (`net.ifnames=0` → `eth0`, `eth1`) |
| Sincronización horaria | UTC | UTC con servidores NTP internos | Registrada en `answers.json` (`host.time.timezone`, `host.time.servers`) |

### Puertos de red y zonas de firewalld

El appliance exige `firewalld` desde el primer arranque y rechaza iniciar el
producto si `firewalld` está inactivo o si `nftables.service` está habilitado.

| Puerto / Protocolo | Servicio | Zona firewalld predeterminada | Alcance de acceso |
|---|---|---|---|
| `22/tcp` | SSH | `olivares` | Administración del host (clave SSH obligatoria con semilla) |
| `443/tcp` | Consola y API del producto (reenviado a `8443`) | `olivares` | Tráfico HTTPS de operadores y clientes |
| `8443/tcp` | Consola, API y `/setup` | `olivares` | Puerto HTTPS directo (configurable con `olivares admin address --port`) |
| `8444/tcp` | API gRPC del producto | `olivares` | Tráfico gRPC de clientes e integraciones |
| `5353/udp` | mDNS (`avahi`) | `olivares` | Descubrimiento LAN `<hostname>.local` |
| `9090/tcp` | Administración de host Cockpit | `olivares-management` | Cerrado por defecto hasta vincular una interfaz a `olivares-management` |

## 1. Descargar y verificar la imagen del appliance

Descarga la imagen correspondiente y el archivo `SHA256SUMS-server` de la misma
versión desde [downloads.olivares.ai/server/](https://downloads.olivares.ai/server/)
(o mediante los enlaces de las notas de lanzamiento en GitHub).

- **Proxmox VE / KVM**: `olivares-appliance-server-amd64.qcow2`
- **VMware vSphere / ESXi**: `olivares-appliance-server-amd64.ova`
- **Instalador interactivo (servidor físico o VM)**: `olivares-appliance-server-amd64.iso`

Verifica el archivo descargado frente a `SHA256SUMS-server` antes de
transferirlo al hipervisor:

```bash
set -euo pipefail
IMAGE=olivares-appliance-server-amd64.qcow2   # o olivares-appliance-server-amd64.ova
awk -v img="$IMAGE" '$2 == img { print; found = 1 } END { if (!found) { print img " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Continúa únicamente si `sha256sum` muestra `OK`. Para verificar binarios,
paquetes e imágenes de contenedor de Olivares AI con `cosign` y procedencia
SLSA, consulta [Verificar lo que descargaste](/es/how-to/verify-a-release/).

## 2. Preparar el documento de respuestas y la semilla NoCloud

En el primer arranque, `olivares-appliance-firstboot.service` lee un documento
JSON `appliance-answers/v1` desde un único portador (semilla NoCloud, propiedad
OVF, credencial de systemd o `/etc/olivares-appliance/answers.json`). Si dos
portadores entregan documentos contradictorios, el primer arranque se detiene en
lugar de adivinar.

Crea `answers.json` únicamente con ajustes públicos del host y del producto
(nunca incluyas contraseñas ni claves privadas):

```json
{
  "schema_version": "appliance-answers/v1",
  "source": "nocloud",
  "host": {
    "owner": "cloud-init",
    "hostname": "olivares-prod.corp.example",
    "network": {
      "mode": "static",
      "interfaces": [
        {
          "name": "eth0",
          "addresses": ["10.20.30.40/24"],
          "gateway4": "10.20.30.1",
          "nameservers": ["10.20.30.10", "10.20.30.11"]
        }
      ]
    },
    "time": {
      "timezone": "UTC",
      "servers": ["ntp1.corp.example", "ntp2.corp.example"]
    },
    "ssh_authorized_keys": [
      "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExamplePublicKeyMaterialOnly"
    ],
    "management_interfaces": ["eth0"]
  },
  "product": {
    "storage_profile": "single-node-prod",
    "public_console_url": "https://olivares-prod.corp.example:8443",
    "update_channel": "stable",
    "node_role": "control"
  }
}
```

Reglas clave de validación en el primer arranque:

- **`ssh_authorized_keys`**: indica solo `ssh-ed25519 <base64-key>` **sin
  comentario final** ni opciones. Cada clave listada debe estar además
  autorizada para `root` o para un usuario `wheel` creado en `user-data`.
- **`public_console_url`**: usa un nombre de dominio completo (o `<nombre>.local`
  en una LAN), ya que las passkeys WebAuthn no pueden vincularse a un nombre de
  host de una sola etiqueta.
- **`management_interfaces`**: enumera la interfaz (`eth0` o una NIC dedicada
  `eth1`) que expondrá Cockpit en el puerto `9090`. Omite este campo para
  mantener el puerto `9090` cerrado y acceder a Cockpit por túnel SSH.
- **Red estática**: `answers.json` declara el estado estático esperado, pero
  `cloud-init` lo aplica. Debes incluir un archivo `network-config` coincidente
  en la semilla; de lo contrario, el primer arranque falla con
  `static_network_source_missing`.

Codifica `answers.json` en una sola línea Base64:

```bash
ANSWERS_B64=$(base64 -w0 answers.json)
```

Crea `user-data`, `meta-data` y `network-config` en un directorio temporal:

```yaml
# user-data
#cloud-config
hostname: olivares-prod
fqdn: olivares-prod.corp.example
prefer_fqdn_over_hostname: true
users:
  - name: opsadmin
    groups: [wheel]
    shell: /bin/bash
    lock_passwd: true
    ssh_authorized_keys:
      - ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExamplePublicKeyMaterialOnly
write_files:
  - path: /etc/olivares-appliance/carriers/nocloud.json
    owner: root:root
    permissions: '0600'
    encoding: b64
    content: REPLACE_WITH_ANSWERS_B64
```

```yaml
# meta-data
instance-id: olivares-prod-01
local-hostname: olivares-prod.corp.example
```

```yaml
# network-config
version: 2
ethernets:
  eth0:
    dhcp4: false
    addresses:
      - 10.20.30.40/24
    routes:
      - to: default
        via: 10.20.30.1
    nameservers:
      addresses:
        - 10.20.30.10
        - 10.20.30.11
```

Genera una ISO NoCloud con etiqueta `cidata` (válida tanto para Proxmox VE como
para VMware vSphere):

```bash
sed -i "s|REPLACE_WITH_ANSWERS_B64|${ANSWERS_B64}|" user-data
genisoimage -output olivares-seed.iso -volid cidata -joliet -rock \
  user-data meta-data network-config
```

:::note[Despliegue sin semilla]
Si arrancas la imagen QCOW2 u OVA sin semilla, el appliance aplica los valores
predeterminados (`hostname: olivares`, `https://olivares.local:8443`, DHCP, sin
interfaz de gestión, sin clave SSH) y muestra un token de configuración de un
solo uso en `tty1` (nunca en la consola serie `ttyS0`). El asistente inicial en
`https://<dirección>:8443/setup` crea tanto el administrador del producto como
la cuenta de host `wheel`.
:::

## 3. Desplegar en Proxmox VE (QCOW2)

Sube `olivares-appliance-server-amd64.qcow2` y `olivares-seed.iso` a tu nodo
Proxmox (por ejemplo, `/var/lib/vz/template/iso/` para la ISO semilla y una ruta
de preparación para el QCOW2).

Ejecuta los siguientes comandos en el host Proxmox VE sustituyendo `VMID`, el
almacenamiento (`local-lvm`), el puente (`vmbr0`) y la etiqueta VLAN (`20`):

```bash
VMID=410
STORAGE=local-lvm
BRIDGE=vmbr0
VLAN_TAG=20

# 1. Crear la VM con modelo de CPU host, OVMF UEFI, VirtIO SCSI y NIC VirtIO
qm create "$VMID" \
  --name olivares-prod \
  --ostype l26 \
  --machine q35 \
  --cpu host \
  --cores 4 \
  --memory 8192 \
  --bios ovmf \
  --efidisk0 "${STORAGE}:1,efitype=4m,pre-enrolled-keys=1" \
  --scsihw virtio-scsi-single \
  --net0 "virtio,bridge=${BRIDGE},tag=${VLAN_TAG},firewall=1" \
  --serial0 socket \
  --vga std \
  --agent enabled=0

# 2. Importar el disco QCOW2 verificado y conectarlo como scsi0
qm importdisk "$VMID" /root/olivares-appliance-server-amd64.qcow2 "$STORAGE" --format raw
qm set "$VMID" --scsi0 "${STORAGE}:vm-${VMID}-disk-1,discard=on,iothread=1"
qm set "$VMID" --boot order=scsi0

# 3. Ampliar el disco de sistema de 12 GiB a 60 GiB antes del primer arranque
qm disk resize "$VMID" scsi0 60G

# 4. Conectar la ISO semilla NoCloud cidata
qm set "$VMID" --ide2 local:iso/olivares-seed.iso,media=cdrom

# 5. Iniciar el appliance
qm start "$VMID"
```

Opcional: añade un segundo disco VirtIO SCSI (`scsi1`) dedicado a bundles DR
locales. Formatéalo en `ext4` desde el huésped (o en Cockpit Storage), móntalo
en `/mnt/olivares-backups/<filesystem-uuid>` con las opciones
`nofail,nodev,nosuid,noexec,context=system_u:object_r:olivares_backups_t:s0` y
propietario `olivares:olivares` (`0700`), y regístralo con
`olivares dr target /mnt/olivares-backups/<filesystem-uuid>`.

Si aíslas Cockpit en una VLAN de gestión, añade una segunda NIC
(`--net1 virtio,bridge=vmbr0,tag=<mgmt-vlan>,firewall=1`) e incluye `"eth1"` en
`host.management_interfaces`.

## 4. Desplegar en VMware vSphere y ESXi (OVA)

El archivo OVA publicado (`olivares-appliance-server-amd64.ova`) emplea hardware
virtual `vmx-13`, firmware UEFI con Secure Boot activado, 2 vCPU y 4096 MiB de
RAM por defecto, y declara la propiedad OVF `olivares-appliance-answers`.

### Opción A: Despliegue con `ovftool` (automatización repetible)

```bash
ovftool \
  --acceptAllEulas \
  --diskMode=thin \
  --datastore="vsanDatastore" \
  --network="VLAN20-Olivares-Prod" \
  --name="olivares-prod" \
  --numberOfCpus:olivares-prod=4 \
  --memorySize:olivares-prod=8192 \
  olivares-appliance-server-amd64.ova \
  "vi://administrator%40vsphere.local@vcenter.corp.example/Datacenter/host/Cluster01"
```

### Opción B: Despliegue mediante vSphere Client

1. Haz clic derecho sobre tu clúster o host ESXi y elige **Implementar plantilla
   OVF**.
2. Selecciona el archivo verificado `olivares-appliance-server-amd64.ova`.
3. Elige almacenamiento de aprovisionamiento ligero y asigna el adaptador de red
   al grupo de puertos de tu VLAN de servicio aislada.
4. Antes de encender la VM, abre **Editar configuración**:
   - Confirma en **Opciones de VM › Opciones de arranque › Firmware** que está
     en **EFI** con **Arranque seguro (Secure Boot)** habilitado.
   - Verifica que el adaptador de red sea **VMXNET 3** (y, si corresponde, añade
     un segundo adaptador VMXNET 3 en la VLAN de gestión para `eth1` / Cockpit).
   - Amplía el Disco duro 1 de `12 GB` a `60 GB` (o el tamaño de producción).
   - Sube `olivares-seed.iso` a un almacén de datos y conéctalo a la unidad de
     CD/DVD de la VM (marca **Conectar al encender**).
5. Enciende la VM.

:::caution[Propiedad OVF frente a ISO NoCloud en vSphere]
El primer arranque lee la propiedad OVF `olivares-appliance-answers` a través de
`vmtoolsd`. Como la receta base del appliance no incluye VMware Tools, conecta
la ISO NoCloud `cidata` (`olivares-seed.iso`) como CD-ROM para garantizar que el
primer arranque reciba tu documento de respuestas y la configuración de red
estática sin depender de `vmtoolsd`.
:::

## 5. Verificación posterior al arranque y arranque TLS

Cuando finalice el primer arranque (normalmente 1-2 minutos), inicia sesión por
SSH como el administrador `wheel` configurado (`ssh opsadmin@10.20.30.40`) y
comprueba cada subsistema antes de abrir la consola a los usuarios.

| Comprobación | Comando | Resultado esperado |
|---|---|---|
| Estado del primer arranque | `sudo appliance-firstboot status` | Código de salida `0` (`ready`); `1` = rechazado, `2` = pendiente |
| Registro del primer arranque | `journalctl -u olivares-appliance-firstboot --no-pager` | Sin errores; respuestas validadas y producto iniciado |
| Servicio Olivares | `sudo systemctl is-active olivares` | `active` |
| Diagnóstico del sistema | `sudo olivares doctor` | Comprobaciones superadas en motor, almacén y firewall |
| Modo SELinux | `getenforce` | `Enforcing` |
| Zonas de firewalld | `sudo firewall-cmd --get-active-zones` | `eth0` (o `eth1`) vinculada a la zona `olivares` / `olivares-management` esperada |
| Expansión del disco raíz | `df -h /` | Refleja el tamaño ampliado del disco virtual (p. ej., `60G`) |
| CA TLS de la consola | `openssl x509 -in /var/lib/olivares/tls.crt.ca -noout -fingerprint -sha256` | Coincide con la huella SHA-256 mostrada en `tty1` |

Obtén el token de configuración de un solo uso (solo root):

```bash
sudo cat /var/lib/olivares-appliance/setup-token
```

Abre `https://olivares-prod.corp.example:8443/setup` (o
`https://olivares-prod.corp.example/setup`), comprueba que la huella de la CA
coincide con la salida anterior, introduce el token y crea el administrador
inicial del producto. Para sustituir la CA local del appliance por un
certificado de tu PKI corporativa, sube tu cadena en **Ajustes › Dirección del
servidor › Certificado** (o sigue
[Cambiar puerto y certificado](/es/how-to/change-port-and-certificate/)).

Desconecta el CD-ROM `olivares-seed.iso` una vez completado y verificado el
primer arranque.

## 6. Instantáneas de VM frente a copias de seguridad consistentes

Las instantáneas del hipervisor (`qm snapshot` en Proxmox o instantáneas en
VMware vSphere) capturan bloques de disco en un instante, no un estado del
ledger consistente a nivel de aplicación.

- **Nunca dependas de instantáneas de VM como copia de seguridad principal.**
  Una instantánea consistente ante fallos tomada mientras el motor o PostgreSQL
  escriben puede dejar estado WAL sin confirmar o fallar las verificaciones
  externas de continuidad del ledger.
- **Genera siempre un bundle DR cifrado** con `olivares dr backup` (y replícalo
  fuera del host hacia S3/MinIO/Ceph con Object Lock) antes de actualizaciones o
  ventanas de mantenimiento. Consulta
  [Copia de seguridad y restauración](/es/how-to/backup-and-restore/).
- **Nunca clones un appliance en ejecución sin regenerar `/etc/machine-id`.**
  Olivares AI identifica un host licenciado mediante `/etc/machine-id`. Antes de
  restaurar un bundle en una VM clonada, restablece el identificador de máquina:

  ```bash
  sudo rm /etc/machine-id
  sudo systemd-machine-id-setup
  ```

## 7. Actualización y reversión seguras

Los parches de seguridad de AlmaLinux se aplican automáticamente con
`dnf-automatic`, que excluye expresamente los paquetes `olivares*` para que las
actualizaciones del producto permanezcan bajo control operativo.

1. **Toma una copia DR previa a la actualización** y verifícala con
   `olivares dr verify` antes de modificar el appliance.
2. **Appliance licenciado (Engineer / Business)**: ejecuta la unidad de
   actualización del appliance, que detiene el motor, toma una instantánea de
   solo lectura de `/var/lib/olivares`, conserva los paquetes reemplazados,
   actualiza y reinicia el servicio (rechaza ejecutarse si el volumen de datos
   alcanza el 95 % de ocupación):

   ```bash
   sudo systemctl start olivares-appliance-update.service
   journalctl -u olivares-appliance-update.service --no-pager
   ```

   Para revertir una actualización licenciada a la instantánea previa y a los
   paquetes conservados (descartando escrituras posteriores):

   ```bash
   sudo systemctl start olivares-appliance-rollback.service
   ```

3. **Appliance Community (sin licencia)**: actualiza desde el repositorio RPM
   público firmado (`sudo dnf upgrade`) y verifica después
   `sudo systemctl is-active olivares` y `sudo olivares doctor`. Como la vía RPM
   pública no crea la instantánea de volumen licenciada, volver a una versión
   anterior tras una migración de esquema requiere restaurar tu bundle
   `olivares dr` previo a la actualización.

## Resolución de problemas

| Síntoma | Causa probable | Solución |
|---|---|---|
| Kernel panic o fallo inmediato al arrancar la VM | El modelo de CPU no expone instrucciones x86-64-v3 | Configura el tipo de CPU en `host` en Proxmox VE o activa una línea base EVC compatible con x86-64-v3 en vSphere |
| `appliance-firstboot status` sale con `1` y `network_owner_unmeasured` | Sin enlace de red activo en el primer arranque | Verifica el puente/grupo de puertos VLAN y el estado del enlace, y reinicia la VM |
| `static_network_source_missing` en el registro del primer arranque | `answers.json` declara modo `static` sin un `network-config` coincidente en cloud-init | Añade `network-config` a `olivares-seed.iso`, ejecuta `sudo appliance-firstboot reconcile` y reinicia `olivares-appliance-firstboot.service` |
| El primer arranque rechaza la clave SSH | Comentario final o algoritmo no admitido en `host.ssh_authorized_keys` | Usa `ssh-ed25519 <base64>` sin comentario final y asegúrate de incluir la misma clave bajo `users:` en `user-data` |
| Cockpit (`:9090`) rechaza la conexión | Ninguna interfaz vinculada a `olivares-management` | Conéctate con `ssh -L 9090:127.0.0.1:9090 opsadmin@<ip>` o vincula la NIC de gestión con `sudo firewall-cmd --permanent --zone=olivares-management --change-interface=eth1 && sudo firewall-cmd --reload` |
| Semilla modificada rechazada en un arranque posterior | El primer arranque ya registró respuestas anteriores | Ejecuta `sudo appliance-firstboot reconcile` y `sudo systemctl start olivares-appliance-firstboot.service` mientras el producto aún no ha arrancado |
