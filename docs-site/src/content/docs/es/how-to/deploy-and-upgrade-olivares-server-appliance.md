---
title: "Desplegar y actualizar el appliance Olivares AI Server"
description: >-
  Aprovisionar el appliance endurecido Olivares AI Server con AlmaLinux y SELinux,
  usar portadores de archivos de respuesta para instalación desatendida, verificar
  SELinux en modo enforcing y certificados TLS/ACME, y ejecutar actualizaciones
  seguras en sitio con instantáneas DR.
---

**Olivares AI Server** es la imagen de sistema instalable basada en AlmaLinux que aprovisiona un host con **Olivares AI Community** (gratuita, AGPL-3.0). Al activar una licencia comercial en el appliance, se actualiza en sitio a **Olivares AI Engineer** (cabina de sesiones, mapa de acceso, reglas, habilidades, conocimiento, servidores MCP, proveedores compartidos, secretos de sesión, observabilidad local) o **Olivares AI Business** (SSO de la organización, concesiones por departamento, gobierno de estaciones de trabajo de la flota, paquetes de cumplimiento, exportación y retención de auditoría). Las instalaciones aisladas (air-gapped) y los paquetes de actualización sin conexión requieren **Olivares AI Enterprise** (contrato).

## 1. Verificar la imagen del appliance

Descargue la imagen (`olivares-appliance-server-amd64.iso`, `olivares-appliance-server-gnome-amd64.iso`, QCOW2 u OVA) y el archivo `SHA256SUMS-server` de la misma versión, y compruebe la suma de verificación antes de arrancar o importar:

```sh
set -euo pipefail
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) { print iso " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Continúe solo si `sha256sum` informa `OK`. Consulte [Verificar una versión](/es/how-to/verify-a-release/#verificar-una-imagen-server) para la ISO de escritorio, QCOW2 y OVA.

## 2. Aprovisionar de forma interactiva o con portadores de archivos de respuesta

Puede aprovisionar el appliance de forma interactiva o entregar un portador de configuración desatendida:

- **Arranque interactivo de ISO / hipervisor:** Arranque `olivares-appliance-server-amd64.iso` en metal desnudo, Hyper-V (Generación 2, UEFI, al menos 2 vCPU, 2 GiB de RAM, disco de 12 GiB) o VMware Workstation (UEFI, adaptador en puente). Defina una contraseña de root o deje root bloqueado y use la cuenta de administrador; un nombre de host vacío toma `olivares`.
- **ISO desatendida (portador Kickstart):** Adjunte un volumen `OEMDRV` con su archivo Kickstart (`ks.cfg`) o pase `inst.ks=<url-o-dispositivo>` en la línea de arranque del kernel para configurar el nombre de host, la red, el particionado y los ajustes iniciales en `/etc/olivares/olivares.env`.
- **Imágenes de máquina virtual (portador cloud-init):** Adjunte una ISO semilla NoCloud `cidata` (`user-data` y `meta-data`) al arrancar imágenes QCOW2 u OVA para definir el nombre de host, las claves SSH y las variables de `/etc/olivares/olivares.env` antes del primer arranque.

Antes del primer inicio, declare la URL pública del servidor en `/etc/olivares/olivares.env` si los usuarios accederán a la consola mediante un nombre DNS:

```ini
OLIVARES_PUBLIC_URL=https://ai.example.lan:8443
```

Abra los puertos necesarios del cortafuegos (`8443/tcp` para consola y API, `8444/tcp` para el receptor gRPC de colectores; en la imagen Olivares AI Server, las reglas de cortafuegos también redirigen `443/tcp` a `8443/tcp`):

```sh
sudo firewall-cmd --permanent --add-service=olivares
sudo firewall-cmd --reload
```

Genere el token de configuración inicial de un solo uso desde una shell root en el appliance y reclámelo desde el navegador de otra máquina en `https://<address>:8443`:

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

## 3. Verificar el modo enforcing de SELinux y el confinamiento del host

Olivares AI Server ejecuta AlmaLinux con SELinux en modo `Enforcing` bajo la política `targeted` y el paquete `olivares-selinux`. Verifique que SELinux esté en modo enforcing y que el paquete esté instalado:

```sh
getenforce
sestatus
rpm -q olivares-selinux
```

`getenforce` debe devolver `Enforcing`. En hosts con SELinux enforcing:

- Las carpetas de sesión registradas y los montajes NFS (`olivares netfolder add`, Olivares AI Engineer) llevan la etiqueta `olivares_workspace_t` (`system_u:object_r:olivares_workspace_t:s0`).
- Los runtimes de modelos locales en loopback están permitidos en los puertos `11434` (Ollama), `1234` (LM Studio), `8000` (vLLM) y `8080` (`llama-server`). Si usa otro puerto, etiquételo una vez como root:

  ```sh
  sudo semanage port -l | awk -v p=11435 -v t=tcp '$2==t && $1 !~ /(reserved|ephemeral)_port_t$/ {for (i=3; i<=NF; i++) {split($i, r, /[-,]/); if (p>=r[1] && p<=(r[2] ? r[2] : r[1])) {print; n=1}}} END {exit (n || !NR)}' && sudo semanage port -a -t olivares_model_runtime_port_t -p tcp 11435
  ```

  Si el comando imprime una línea, el puerto ya tiene una etiqueta y no se cambia nada. Si esa etiqueta es de otro servicio, hay que usar otro puerto: cambiarla podría dejar a ese servicio sin el suyo.

Ejecute `olivares doctor` como root para confirmar SELinux, el confinamiento Landlock, la clave del almacén de secretos y el cortafuegos:

```sh
sudo olivares doctor --data-dir /var/lib/olivares
```

## 4. Configurar TLS y ACME DNS-01

En el primer arranque, el servidor genera su propia autoridad de certificación (`Olivares AI local CA`) en `/var/lib/olivares` y sirve `/v1/server/ca.crt` y `/trust` para que los navegadores de su red confíen en ella.

Para sustituir la CA local por un certificado de empresa o renovación automática ACME DNS-01:

1. Active **Ajustes › Inicio de sesión › Verificación adicional para acciones administrativas** con un código autenticador (`totp`) o una `passkey` (requerido antes de cambiar TLS o ACME).
2. Guarde la dirección `https://` del servidor en **Ajustes › Dirección del servidor** e inicie sesión en la CLI (`olivares login`).
3. Suba una cadena PEM y clave existentes, o configure ACME DNS-01 (renueva 30 días antes de caducar sin abrir puertos públicos entrantes):

   ```sh
   # Opción A: subir un certificado de empresa o renovado externamente
   olivares certificate show
   olivares certificate upload --cert chain.pem --key server-key.pem

   # Opción B: ACME DNS-01 automático (ejemplo Cloudflare; token leído desde archivo)
   olivares certificate acme show
   olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt
   ```

Para volver a la autoridad propia del servidor en cualquier momento, ejecute `olivares certificate acme remove --yes` (si ACME estaba activo) y `olivares certificate revert --yes`. Consulte [Cambiar el puerto y el certificado](/es/how-to/change-port-and-certificate/).

## 5. Activar una edición (opcional)

En Olivares AI Server, activar una licencia actualiza el appliance de **Olivares AI Community** a **Olivares AI Engineer** o **Olivares AI Business** conservando `/var/lib/olivares` y `/etc/olivares/olivares.env`:

```sh
sudo olivares activate
```

El código de salida `0` significa que la licencia está puesta en este servidor. Mientras el canal de paquetes no ofrezca el paquete con licencia, el servidor sigue con **Olivares AI Community**: la salida lo dice e indica el motivo y el siguiente comando, y `olivares-edition.service` lo vuelve a intentar cada seis horas. Un cambio que falla termina con otro código de salida y dice el motivo; la licencia sigue puesta.

Para volver más adelante a **Olivares AI Community**, libere la licencia (`sudo olivares deactivate`) y ejecute el servicio de edición del appliance:

```sh
sudo olivares deactivate
sudo systemctl start olivares-edition.service
```

Consulte [Instalar una licencia](/es/how-to/install-a-license/) para rutas con archivo de licencia (`olivares license install`) y requisitos en PostgreSQL.

## 6. Actualizaciones seguras en sitio con instantáneas DR

:::caution[Haga copia de seguridad antes de cada actualización]
`olivares dr backup` genera un paquete cifrado de recuperación ante desastres con continuidad verificada del libro de auditoría. Tome y verifique siempre una copia DR **antes** de actualizar, ya que un binario anterior rechaza un esquema de base de datos más reciente que el que soporta.
:::

1. Inicie sesión como superadministrador (`sudo olivares login`) y cree una copia DR en `/var/backups/olivares`:

   ```sh
   sudo install -d -m 0700 /var/backups/olivares
   sudo olivares dr backup \
     --data-dir /var/lib/olivares --engine sqlite \
     --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
     --passphrase-file /run/secrets/dr-passphrase
   sudo olivares dr verify \
     --in /var/backups/olivares/olivares-dr-<timestamp>.drbundle \
     --passphrase-file /run/secrets/dr-passphrase
   ```

2. Ejecute el actualizador del appliance. `olivares upgrade` por sí solo termina con código `2` en instalaciones de paquete y appliance para que el gestor de paquetes siga siendo la autoridad:

   ```sh
   # Licensed Olivares AI Engineer or Business builds only (without a license, this unit exits without updating):
   sudo systemctl start olivares-appliance-update.service

   # Community builds (unlicensed):
   sudo dnf upgrade
   ```

   En hosts RPM con systemd, la actualización también captura una instantánea local previa a la migración en `/var/lib/olivares/backups/pre-upgrade/` (conservando las 3 últimas).

3. Verifique la versión en ejecución, la salud del host y la disponibilidad tras el reinicio del servicio:

   ```sh
   olivares version
   sudo olivares doctor --data-dir /var/lib/olivares
   curl -fsS --cacert /var/lib/olivares/tls.crt https://127.0.0.1:8443/readyz
   ```

4. Si una actualización falla y debe revertir en Olivares AI Server, utilice `olivares upgrade rollback` (licensed route; uses the snapshot taken by `olivares-appliance-update.service`) para devolver paquetes y datos al estado previo a la actualización, o restaure el paquete DR previo con el binario anterior siguiendo [Actualizar y revertir](/es/how-to/upgrade-and-rollback/#revertir) y [Copia de seguridad y restauración](/es/how-to/backup-and-restore/).
