---
title: Desplegar Olivares AI en openSUSE Leap 16.0 con Zypper
description: >-
  Instale Olivares AI en openSUSE Leap 16.0 desde el repositorio firmado de Zypper: verifique
  la clave, abra el cortafuegos, compruebe el confinamiento, actualice y desinstale.
draft: false
---

Esta guía cubre el despliegue y la operación de Olivares AI como servicio `systemd` endurecido en **openSUSE Leap 16.0** desde el repositorio firmado en `https://packages.olivares.ai`.

:::note[Sistema anfitrión cualificado y ediciones]
Cada versión se instala con `zypper` y se arranca en **openSUSE Leap 16.0** antes de publicarse. openSUSE Leap 16.1, openSUSE Tumbleweed y SUSE Linux Enterprise Server no forman parte de esa prueba. **Olivares AI Community** (gratuito, AGPL-3.0) se instala sin licencia e incluye sesiones confinadas por el SO, libro de auditoría firmado con Ed25519 y copia/restauración. **Olivares AI Engineer** y **Olivares AI Business** se activan con una licencia en el mismo host: consulte [Instalar una licencia](/es/how-to/install-a-license/). Ninguna edición limita el número de usuarios.
:::

## 1. Verificar e importar la clave OpenPGP del repositorio

Olivares AI publica un repositorio `rpm-md` firmado en `https://packages.olivares.ai` para `x86_64` y `aarch64`. Antes de confiar en el repositorio, descargue la clave OpenPGP, compruebe su resumen SHA-256 y huella digital e impórtela en la base de datos RPM. Ejecute los comandos en un shell POSIX (`bash`, `sh` o `zsh`; no en `fish`):

```bash
# Asegurar que curl y gpg2 están instalados
sudo zypper --non-interactive install curl gpg2

# Descargar la clave en la ruta referenciada por olivares.repo
sudo install -d -m 0755 /etc/pki/rpm-gpg
sudo curl --proto '=https' --tlsv1.2 -fsSL \
  https://packages.olivares.ai/olivares-packages.asc \
  -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository

# Comprobar la suma SHA-256; eliminar el archivo si no coincide
echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' \
  | sudo sha256sum -c \
  || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }

# Confirmar la huella OpenPGP: AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8
gpg --show-keys --fingerprint /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository

# Importar la clave verificada en la base de datos RPM
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
```

Dado que el archivo de repositorio apunta al archivo local `/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository` con `gpgcheck=1` y `repo_gpgcheck=1`, las actualizaciones futuras nunca descargarán silenciosamente una clave sustituta de la red.

## 2. Añadir el repositorio de Zypper e instalar Olivares AI

Este comando guarda el archivo de repositorio en `/etc/zypp/repos.d/`, actualiza los metadatos e instala y arranca `olivares`. Repite los pasos anteriores de la clave, así que también funciona por sí solo:

```bash
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

En hosts con política SELinux targeted (predeterminada en openSUSE Leap 16.0), `olivares` instala automáticamente `olivares-selinux`. La instalación crea el usuario y grupo de sistema sin privilegios `olivares` (`/usr/sbin/nologin`), `/var/lib/olivares` (`0750`), `/etc/olivares/olivares.env` (`config|noreplace`) y `/usr/lib/systemd/system/olivares.service`, y habilita e inicia el servicio en un host `systemd` activo.

### Alternativa: instalar archivos RPM verificados de GitHub Release

Si instala archivos descargados de GitHub Release en lugar de usar el repositorio Zypper, verifíquelos primero: consulte [Verificar lo que descargó](/es/how-to/verify-a-release/). Como la release firma `checksums.txt` y no cada `.rpm` individual, pase `--allow-unsigned-rpm` solo tras superar la verificación criptográfica:

```bash
sudo zypper install -y --allow-unsigned-rpm \
  ./olivares-selinux_*_linux_noarch.rpm \
  ./olivares_*_linux_amd64.rpm \
  ./olivares-documents_*_linux_amd64.rpm
```

Sustituya `amd64` por `arm64` en hosts ARM de 64 bits.

## 3. Abrir puertos del cortafuegos y comprobar el confinamiento

Por defecto, Olivares AI escucha en `:8443` (consola HTTPS y API REST) y `:8444` (API gRPC, que usan los colectores). El paquete incluye la definición de servicio de `firewalld` en `/usr/lib/firewalld/services/olivares.xml`, pero no abre puertos automáticamente:

```bash
sudo firewall-cmd --permanent --add-service=olivares
sudo firewall-cmd --reload
```

Para restringir los listeners a loopback detrás de su propio proxy inverso, defina `OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` en `/etc/olivares/olivares.env` y reinicie el servicio.

### Verificar endurecimiento de systemd, Landlock, SELinux y montaje scratch

Compruebe el estado del servicio y ejecute `olivares doctor` como root para inspeccionar la instalación del sistema:

```bash
sudo systemctl status olivares
sudo olivares doctor
```

Verifique que `/var/lib/olivares` no esté montado con `noexec` (los conectores embebidos se extraen por defecto en `/var/lib/olivares/tmp`):

```bash
findmnt -no OPTIONS --target /var/lib/olivares
```

Si aparece `noexec`, cree un directorio ejecutable propiedad de `olivares:olivares` (`0750`) y configure `Environment=TMPDIR=...` y `ReadWritePaths=...` mediante `sudo systemctl edit olivares` en lugar de modificar `/usr/lib/systemd/system/olivares.service`.

Capas principales de confinamiento del SO activas en openSUSE Leap 16.0:

| Capa | Protección aplicada |
| --- | --- |
| Unidad `systemd` | Ejecuta como `olivares` con `NoNewPrivileges=true`, `ProtectSystem=full`, `PrivateDevices=true` (solo `/dev/net/tun` restaurado), `RestrictSUIDSGID=true`, `UMask=0027` y filtrado de syscalls `@system-service`. |
| SELinux (`olivares-selinux`) | Ejecuta el motor en su propio dominio (`olivares_t`), y las herramientas de agente, los comandos y los terminales en dominios confinados (`olivares_tool_t`, `olivares_cmd_t`, `olivares_terminal_t`). |
| Landlock | Permite que cada sesión de agente escriba solo en su carpeta de sesión, directorio privado de herramienta y directorio temporal; bloquea los archivos propios del servidor en `/var/lib/olivares` y `/etc/olivares`. |
| Espacios de nombres de red | Ejecuta cada sesión en su propio espacio de nombres de red detrás del proxy de sesión, con filtro de sockets; bloquea el loopback del servidor, sus propias direcciones y el servicio de metadatos de la nube (`169.254.169.254`). |

## 4. Completar la configuración inicial del administrador

En paquetes `systemd`, el token de configuración de un solo uso nunca se escribe en el journal. Genérelo como root directamente en su terminal:

```bash
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

El comando muestra la dirección de la página de configuración con el token ya incluido. Abra esa dirección en un navegador y cree la cuenta de administrador inicial. Tras la configuración, verifique el libro de auditoría firmado:

```bash
sudo -u olivares olivares audit verify --data-dir /var/lib/olivares
```

Con PostgreSQL o varias organizaciones, añada `--tenant <tenant-id>`.

## 5. Actualizar y desinstalar

En un host gestionado por paquetes, Zypper es propietario de `/usr/bin/olivares`. Ejecutar `olivares upgrade` devuelve el código `2` en lugar de sobrescribir archivos del paquete, mientras que `olivares upgrade --check` muestra versiones disponibles sin modificar el disco.

Actualice con Zypper:

```bash
# Comprobar actualizaciones disponibles sin cambiar el disco
sudo olivares upgrade --check

# Actualizar metadatos del repositorio y actualizar con Zypper
sudo zypper refresh olivares
sudo zypper update olivares
```

`zypper update` no instala paquetes recomendados nuevos. Si el conversor de documentos sin conexión aún no está instalado, añádalo una vez con `sudo zypper install olivares-documents`.

Antes de ejecutar migraciones de esquema en una actualización o cambio de edición, Olivares AI toma una instantánea previa en `/var/lib/olivares/backups/pre-upgrade/` (conserva las últimas 3 instantáneas completadas) y reinicia el servicio solo si ya estaba en ejecución. Si usa PostgreSQL en lugar de SQLite, asegúrese de instalar `pg_dump` y definir `--admin-dsn=file:<path>` en `OLIVARES_EXTRA_ARGS` dentro de `/etc/olivares/olivares.env` antes de actualizar.

Antes de eliminar paquetes o migrar hosts, haga una copia de seguridad ([Copia de seguridad y restauración](/es/how-to/backup-and-restore/)) y revise el plan de desinstalación:

```bash
sudo olivares uninstall --plan --data-dir /var/lib/olivares
# La eliminación predeterminada preserva datos y configuración:
sudo zypper remove olivares
```

Si cambió `/etc/olivares/olivares.env`, el archivo se conserva como `/etc/olivares/olivares.env.rpmsave`; al volver a instalar el paquete, este lo devuelve a su sitio.

Eliminar `olivares-selinux` retira limpiamente su módulo de política y los registros locales de SELinux, restaurando las etiquetas predeterminadas. Una actualización mantiene el módulo, los registros y las etiquetas intactos.

## Véase también

- [Instalar desde un paquete](/es/how-to/install-from-packages/)
- [Verificar lo que descargó](/es/how-to/verify-a-release/)
- [Actualizar y revertir](/es/how-to/upgrade-and-rollback/)
- [Endurecer un despliegue](/es/how-to/security-hardening/)
- [Copia de seguridad y restauración](/es/how-to/backup-and-restore/)
- [Instalar en un entorno air-gapped](/es/how-to/air-gap-install/)
