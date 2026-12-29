---
title: Instalar desde un paquete
description: >-
  Instala Olivares AI desde el .deb, .rpm o .apk en un host Linux endurecido: verifica
  la release antes de confiar en ella, ejecútala bajo la unidad systemd empaquetada o,
  en Alpine, bajo OpenRC, conecta tu primera fuente y actualiza — en línea,
  con versión fijada o totalmente aislado de red.
draft: false
---

Olivares AI publica paquetes `.deb`, `.rpm` y `.apk` para `linux/amd64` y `linux/arm64`. Verifica cada paquete frente al manifiesto firmado `checksums.txt` antes de instalarlo.

:::note[Nombres de paquete publicados]
Cada release de GitHub publica artefactos `.deb`, `.rpm` y `.apk` para `amd64` y
`arm64`, con `checksums.txt`, `checksums.txt.sig` y `checksums.txt.pem`. Los comandos
de abajo usan los nombres de archivo `amd64`; sustituye `amd64` por `arm64` en un host
ARM de 64 bits.

**Cualificación del instalador.** Cuando se publica una release, la CI la instala con el
instalador de shell verificado (`install.sh`) y ejecuta sus comprobaciones de servicio y de doctor
en espacios de usuario de contenedor de Debian stable, Ubuntu 24.04 LTS, Fedora, openSUSE Leap
y Alpine, y en macOS 14. Esa cualificación no certifica la instalación con el gestor de paquetes
nativo: instalar un fichero de paquete con `apt`, `dnf`, `pacman` o `apk`, como hace esta guía,
no forma parte de ella.

**El repositorio de paquetes.** Los repositorios firmados de paquetes APT (`deb822`), DNF
(`rpm-md`) y APK están activos en `https://packages.olivares.ai` (huella OpenPGP
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`; clave APK `olivares-packages-apk.rsa.pub`); la
sección 6 explica cómo añadirlo a un host. Los artefactos verificados de la release de GitHub de
abajo siguen disponibles como alternativa directa.

**Sistemas anfitriones cualificados.** La puerta de instalación de la release cualifica únicamente
los sistemas enumerados en `packaging/supported-systems.json`: AlmaLinux 10, Rocky Linux 10,
Red Hat Enterprise Linux 10 (UBI), Fedora 44 y 45, openSUSE Leap 16.0, Debian 12 y 13, y
Ubuntu 24.04 y 26.04. Los paquetes `.apk` (Alpine) y `.pkg.tar.zst` (Arch) de abajo son paquetes
publicados de la release fuera de esa lista cualificada.
:::

Esta es la vía para un host Linux normal en el que quieres el motor como servicio, no
en un contenedor. Debian, Ubuntu y AlmaLinux 10 usan **systemd** por defecto. El init
por defecto de Alpine es **OpenRC**, no systemd. Para contenedores, véase
[Despliega con Docker](/es/how-to/docker-deployment/); para un host sin ruta de salida,
[Instala en un entorno aislado de red](/es/how-to/air-gap-install/), a la que esta
página vuelve en el paso de actualización.

## 1. Verifica la release antes de confiar en ella

Como Olivares AI corre en tus hosts, la cadena de construcción forma parte del modelo de
confianza, así que nada aquí te pide que te fíes de la descarga. Pon el paquete,
`checksums.txt` y la firma en un mismo directorio y ejecuta el verificador **desde ese
directorio**:

```bash
# The verifier is in a source checkout of the release tag, not a release asset; running it
# trusts the checkout. Without one, INSTALL.md shows the cosign + sha256sum commands.
# keyless / Sigstore (default; reaches Rekor over the network)
/path/to/olivares/scripts/verify-release.sh
```

Las releases se firman sin clave y no publican ninguna clave pública de cosign, así que usa el
comando sin clave para los paquetes descargados de una release. Necesita el material de raíz de
confianza de Sigstore, que cosign descarga salvo que ya esté en caché. `--offline` quita solo la
consulta a Rekor; no hace que la verificación funcione sin red. `--key` solo sirve para archivos
firmados con una clave privada que controlas, y esa clave pública debe obtenerse por separado de
los archivos que verifica.

Qué comprueba cada paso, cómo se comporta ante una release parcial y cómo verificar la
imagen de contenedor está en
[Verifica lo que has descargado](/es/how-to/verify-a-release/).

## 2. Instala el paquete

Los tres formatos llevan el binario en `/usr/bin/olivares`, un fichero de entorno en
`/etc/olivares/olivares.env` (`config|noreplace`), el directorio de datos
`/var/lib/olivares` y los textos de licencia bajo `/usr/share/doc/olivares/`.
`.deb` y `.rpm` entregan la unidad **systemd** endurecida. El
`.apk` pone una unidad **OpenRC** ejecutable en
`/etc/init.d/olivares`, con un sello `package-init` explícito para que los ganchos no
adivinen por la presencia de `systemctl` en el host. Los archivos Linux llevan los mismos
adaptadores de servicio: `scripts/install-service.sh` y `packaging/service/`.

Instala desde el repositorio firmado de paquetes (`https://packages.olivares.ai`,
huella OpenPGP `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`):

```bash
# AlmaLinux 10 (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Ejecuta el comando en un shell POSIX (`bash`, `sh` o `zsh`; no en `fish`).

O instala directamente desde el paquete que verificaste en el paso 1, en un directorio sin paquetes
de otra release:

```bash
# Debian / Ubuntu
sudo apt-get update && sudo apt-get install -y ./olivares_*_linux_amd64.deb

# RHEL / AlmaLinux / Fedora
# Con el paquete de política SELinux que el rpm requiere en un host con la política targeted de SELinux
sudo dnf install -y ./olivares-selinux_*_linux_noarch.rpm ./olivares_*_linux_amd64.rpm

# openSUSE Leap 16 (SELinux's targeted policy too). The release signs checksums.txt, not each rpm:
# --allow-unsigned-rpm only after the cosign and sha256sum checks
sudo zypper install -y --allow-unsigned-rpm ./olivares-selinux_*_linux_noarch.rpm ./olivares_*_linux_amd64.rpm

# Arch Linux (solo amd64; arranca el servicio como se muestra abajo)
sudo pacman -U ./olivares_*_linux_amd64.pkg.tar.zst

# Alpine (como root)
apk add --allow-untrusted ./olivares_*_linux_amd64.apk
```

En Alpine, un paquete instalado desde su archivo se queda en esa versión: `apk upgrade olivares` muestra `OK` y no cambia
nada. Para actualizar desde el repositorio firmado, añádelo como se muestra más abajo y ejecuta una vez, como root,
`apk add olivares`. Eso conserva la versión instalada y, desde entonces, `apk upgrade olivares` la actualiza.

El paquete de Arch Linux se publica solo para `amd64` y no está en los repositorios de Arch ni en AUR. Lleva
el mismo binario y la unidad systemd en `/usr/lib/systemd/system/olivares.service`, crea
`/etc/olivares/olivares.env` a partir del ejemplo que incluye cuando no existe, depende de `git` y `passt`, y
nunca arranca el servicio.

El `.rpm` requiere `bubblewrap`, que ejecuta el sandbox propio de Grok Build, en todos los sistemas salvo RHEL, donde
solo lo recomienda: los repositorios de la imagen UBI de RHEL 10 no lo incluyen. dnf instala un paquete recomendado
donde un repositorio habilitado lo incluye; donde ninguno lo incluye, el producto se instala y arranca sin él, y una
sesión de Grok Build se rechaza, nombrando el paquete, hasta que instales `bubblewrap`.

La instalación **crea el usuario y el grupo de sistema `olivares`** (con
`/usr/sbin/nologin` como shell y `/var/lib/olivares` como directorio de inicio), crea
`/var/lib/olivares` con modo `0750` propiedad de ese usuario y crea `/etc/olivares`. Los
paquetes systemd recargan systemd cuando `systemctl` está presente; una instalación nueva de `.deb` o `.rpm` en un host con systemd en ejecución además habilita y arranca el servicio, de modo que responde enseguida, e imprime la dirección que hay que abrir desde otra máquina, el SHA-256 de la autoridad de certificación del servidor y el comando que genera el token de configuración de un solo uso. No arranca nada en un chroot, en una compilación de contenedor ni en un instalador, ni cuando la unidad está enmascarada, ni con un `.apk` de OpenRC, que nunca habilita ni arranca el servicio. Una actualización reinicia un servicio que estaba en marcha, tras una instantánea previa a la migración, y deja parado uno que estaba parado. Véase también [lo que el paquete no hace](#8-lo-que-el-paquete-no-hace).

### Arrancar el motor

En Debian, Ubuntu, AlmaLinux, Rocky Linux, Fedora y openSUSE Leap, una instalación nueva en un host con systemd en
marcha ya ha arrancado el servicio: `systemctl status olivares` lo muestra. Donde el paquete no lo arrancó (los casos
anteriores), y en Arch Linux, cuyo paquete nunca habilita ni arranca el servicio:

```bash
sudo systemctl enable --now olivares
```

En **OpenRC** (`.apk` de este árbol fuente):

```bash
rc-update add olivares default && rc-service olivares start
```

En un paquete systemd, el token de configuración de un solo uso no está en ningún registro ni en el journal: genérelo en su terminal, como root, con `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`. El mismo comando genera uno nuevo mientras no exista ningún administrador. En OpenRC, el primer arranque escribe el token en `/var/log/olivares.log`, que solo leen root y la cuenta `olivares` (0640); como root: `sed -n '/FIRST-BOOT SETUP/,/========================/p' /var/log/olivares.log`. Los flags adicionales de `OLIVARES_EXTRA_ARGS` se añaden con el globbing
desactivado y separados por espacios; el entrecomillado anidado no se interpreta, y el
fichero de entorno no se evalúa como shell.

### Abre los puertos en un cortafuegos del host

El servicio escucha en todas las interfaces: el puerto 8443 para la consola y la API, y el puerto 8444 para el listener gRPC que usan los colectores. El paquete no abre nada en un cortafuegos del host. En un host con firewalld, el valor por defecto de una instalación Server de AlmaLinux 10, la consola sigue inaccesible desde otra máquina hasta que abras los puertos. Los paquetes `.deb` y `.rpm` incluyen un servicio de firewalld llamado `olivares` (`/usr/lib/firewalld/services/olivares.xml`, 8443/tcp y 8444/tcp):

```bash
sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
```

En un host con ufw, el `.deb` incluye un perfil de aplicación llamado «Olivares AI» (`/etc/ufw/applications.d/olivares`, 8443,8444/tcp):

```bash
sudo ufw allow 'Olivares AI'
```

El mensaje de instalación de una instalación nueva imprime el comando correspondiente cuando firewalld o ufw está en marcha y no admite ninguno de los dos puertos. En una instalación por paquete, ejecuta `sudo olivares doctor` para que inspeccione la instalación del sistema en lugar de tu directorio personal de usuario; su comprobación `host-firewall` (no obligatoria) avisa cuando el cortafuegos del host mantiene los puertos cerrados y da el comando, informa `unknown` cuando no puede leer el cortafuegos sin root y `not_applicable` cuando los listeners solo están en loopback. Los navegadores solo necesitan el 8443.

## 3. La unidad systemd endurecida

La unidad systemd empaquetada ejecuta el motor como el usuario no privilegiado
`olivares` con una única capacidad, la que permite que la consola escuche en un puerto por
debajo de 1024 como el 443 (`olivares port set 443`):
`CapabilityBoundingSet=CAP_NET_BIND_SERVICE` y
`AmbientCapabilities=CAP_NET_BIND_SERVICE`. El motor la conserva para sus propios listeners y
la retira de lo que transmite al arrancar, de modo que el shell de una persona, una herramienta
de agente o `git` no conservan ninguna capacidad, y `NoNewPrivileges=true` impide que nada de
lo que lance obtenga alguna. Encima lleva `ProtectSystem=full` (`/usr`, `/boot`, `/efi` y `/etc` son de solo
lectura), `PrivateDevices=true` con un solo dispositivo devuelto, `BindPaths=-/dev/net/tun` y `DeviceAllow=/dev/net/tun rw` (el dispositivo TUN que necesita la ruta de una sesión hacia tu red; lectura y escritura, ningún otro dispositivo), `ProtectClock=true`, `ProtectKernelModules=true`, `ProtectControlGroups=true`,
`ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing`, `RestrictNamespaces=user net mnt pid ipc uts` (una sesión obtiene su propio namespace de usuario y de
red, y el ayudante que mantiene de solo lectura los hooks y la configuración de Git de una
carpeta obtiene su propio namespace de montaje, donde el filtro de syscalls permite
`mount`; en un servidor de dos o más personas cada sesión obtiene además su propio namespace de PID y de IPC, donde solo ve sus propios procesos; pasta, la ruta de una sesión hacia tu red, pone su propio demonio en un namespace UTS; se deniega cualquier otro tipo), `RestrictSUIDSGID=true`, `RestrictRealtime=true`,
`LockPersonality=true`, `SystemCallArchitectures=native`, un filtro de syscalls
`@system-service` que descarta `@privileged` y `@resources` y luego admite por nombre lo que necesitan el ayudante de sesión y las herramientas de una persona (`capset`, `mount`, `setpriority`, `pivot_root` y `umount2` de pasta en su propio namespace de montaje, las familias `chown` y `setuid`, `setgroups`, `setrlimit`, `sched_setaffinity` e `ioprio_set`; el kernel sigue rechazando cada uso que exige una capability, que la unidad nunca concede), y `UMask=0027`.


La unidad no establece `ProtectKernelTunables=` ni `ProtectKernelLogs=`. Cada una cubre entradas
de `/proc`, y el kernel niega entonces a una sesión un `/proc` propio, de modo que ninguna sesión
arrancaría en un servidor de dos o más personas. Lo que esas dos líneas daban fuera de `/proc` se
mantiene: `/sys/fs/bpf`, `/sys/kernel/debug` y `/sys/kernel/tracing` siguen de solo lectura, la unidad no
tiene `/dev/kmsg` y su filtro de syscalls no incluye `syslog`. La medición está en
[SECURITY.md](https://github.com/olivaresai/olivares/blob/main/SECURITY.md).

La unidad **no** oculta los directorios personales ni los temporales, y permite memoria
ejecutable: fija `ProtectHome=false`, `PrivateTmp=false` y `MemoryDenyWriteExecute=false`.
El motor llega a todo lo que los permisos normales de ficheros permiten a la cuenta
`olivares`, incluidos `/home`, `/tmp` y `/var/tmp`, para que las carpetas que elijas para
las sesiones sigan accesibles. El confinamiento es por sesión: antes de que arranque cada
herramienta de agente o servidor MCP stdio, el motor aplica una política Landlock que le
deja escribir en su carpeta de sesión, su home de herramienta y su directorio temporal, y
nunca alcanzar el directorio de datos del motor, `/etc/olivares` ni las credenciales
propias de la cuenta del motor. Los runtimes de agentes y MCP sobre Node/V8 necesitan
memoria JIT ejecutable; por eso `MemoryDenyWriteExecute=false`. En un kernel sin Landlock,
el motor se niega a iniciar sesiones; `olivares doctor` indica la causa.

Un drop-in (`systemctl edit olivares`) puede endurecer la unidad:

```ini
[Service]
# ProtectSystem=strict: todo el sistema de ficheros de solo lectura salvo el directorio de datos
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
MemoryDenyWriteExecute=true
```

Entonces las carpetas
de sesión bajo directorios personales o `/tmp` y las herramientas basadas en JIT dejan de
funcionar, y con el sistema de ficheros de solo lectura cada carpeta de sesión fuera del
directorio de datos necesita su propia línea `ReadWritePaths=`.

En Alpine esas directivas systemd no aplican: el `.apk` corre bajo OpenRC. Usa la cuenta
`olivares`, escribe el token de primer arranque en `/var/log/olivares.log` y no
implementa las directivas de sandbox de systemd.

**Los listeners aceptan conexiones de la red por defecto** — `--listen=:8443` para HTTP
(REST más la consola embebida) y `--grpc-listen=:8444` para gRPC, el comodín dual-stack.
Esto es un servidor, y lo que lo protege es TLS activado, cero credenciales por defecto y
un token de un solo uso. Restríngelo de forma deliberada con
`OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` en
`/etc/olivares/olivares.env` — esos flags se añaden después de los de la unidad y gana el
último — y pon delante tu propia terminación TLS. Para loopback IPv6 usa `--listen=[::1]:8443`.

### Montaje de scratch ejecutable

Este es el fallo que conviene conocer de antemano en un host systemd, porque el síntoma
no nombra la causa.

Los conectores de primera parte fuera de proceso viajan **embebidos en el binario**. En
el arranque el motor extrae los que necesita a un scratch privado y los ejecuta como
subprocesos. Cuando `TMPDIR` no está definido, el scratch se crea bajo
`<data-dir>/tmp`; solo un directorio de datos no escribible hace que el motor caiga al
directorio temporal del sistema. Un `TMPDIR` explícito siempre gana.

El servicio systemd empaquetado usa por tanto `/var/lib/olivares/tmp`, no `/tmp`, por
defecto. Comprueba el montaje que realmente sostendrá el scratch ejecutable:

```bash
check_scratch_mount() {
  target=${1:-/var/lib/olivares}
  opts=$(findmnt -no OPTIONS --target "$target") || {
    printf '%s\n' "cannot read mount options for $target (missing path or permission)" >&2
    return 1
  }
  [ -n "$opts" ] || {
    printf '%s\n' "mount options for $target are unknown" >&2
    return 1
  }
  case ",$opts," in
    *,noexec,*) printf '%s\n' 'noexec — set TMPDIR' ;;
    *) printf '%s\n' 'exec-capable — nothing to do' ;;
  esac
}
check_scratch_mount /var/lib/olivares
```

Si dice `noexec`, apunta `TMPDIR` a un directorio que el usuario `olivares` pueda
escribir **y** que esté en un montaje capaz de ejecutar:

```bash
sudo install -d -o olivares -g olivares -m 0750 /run/olivares-exec-tmp
sudo systemctl edit olivares      # creates a drop-in; do not edit the shipped unit
```

```ini
[Service]
Environment=TMPDIR=/run/olivares-exec-tmp
ReadWritePaths=/run/olivares-exec-tmp
```

Luego reinicia. Si un exec se rechaza con `EACCES` o `ENOEXEC`, el error del motor
nombra el montaje de extracción y los dos controles de reubicación (`TMPDIR` y
data-dir); no informa un montaje `noexec` como un conector ausente.

Usa `systemctl edit`, nunca una edición directa de
`/usr/lib/systemd/system/olivares.service`: ese fichero pertenece al paquete y una
actualización lo sustituye.

## 4. Primer arranque: `olivares quickstart`

`quickstart` es `serve` con valores por defecto amistosos y un banner guiado. Nunca
inventa credenciales por defecto; te señala la consola embebida para crear el primer
administrador con un **token de un solo uso**.

Si ya estás sirviendo bajo la unidad systemd empaquetada, no ejecutes `quickstart` —
**el journal nunca muestra el token de configuración** (otras cuentas además de root pueden leerlo); genéralo como root en tu terminal, se imprime una vez:

```bash
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

Si arrancaste `serve` en primer plano (Alpine por defecto), el mismo banner está en stdout.

Abre la consola en `https://127.0.0.1:8443` (en el primer arranque se genera un
certificado autofirmado), presenta ese token y crea el administrador. El token es de un
solo uso.

En una estación de trabajo, para mirar sin instalar un servicio, `olivares quickstart`
hace lo mismo en primer plano con `--listen`/`--grpc-listen`/`--data-dir` si necesitas
moverlo de los valores por defecto.

### La CLI en el servidor

La cuenta del propio servicio es dueña de `/var/lib/olivares` y no necesita iniciar sesión: sus
órdenes llegan al motor como operador local, también con `--server` nombrando la dirección
del propio servidor. Root y las demás personas que administran inician sesión una vez;
`olivares login` sin opciones encuentra el motor del paquete. Cuando el servidor ya tiene un
nombre y un certificado para él (de la autoridad propia del servidor o de la empresa, en
Ajustes › Dirección del servidor), la CLI sigue conectando con el motor en este equipo y
comprueba el certificado con ese nombre. A una cuenta con segundo factor se le pide el
código de su aplicación de autenticación; un script lo pasa, o uno de los códigos de
recuperación de la cuenta, con `--totp-code-file` (`-` lee la entrada estándar).

```bash
sudo -u olivares olivares agent workspace add /srv/accounting --name accounting --dlp off
sudo olivares login
olivares login --email it@example.com --password-file ./pw --totp-code-file -
```

`--dlp off` registra la carpeta sin clasificación de contenido, que Olivares AI Community no incluye. Desde Olivares AI Engineer se puede omitir la opción y el contenido que se lee queda etiquetado.

## 5. Tu primera fuente: pgAudit

Una fuente es de donde el motor ingiere observaciones. Los verbos se parten por lo que
cuesta cada uno, y conviene usarlos en ese orden: `plan` dice qué cambiaría y no
escribe nada, `validate` dice que la configuración es coherente por sí misma **sin
tocar la red**, `test` abre la fuente de verdad para demostrar que responde, y `set`
aplica. La configuración lleva **referencias** a secretos (`store:<name>`), nunca
valores.

pgAudit lee el registro de auditoría de PostgreSQL, así que `log_path` es el único
campo obligatorio:

```bash
# coherent by itself? (writes nothing, opens no socket)
sudo -u olivares olivares sources validate --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --data-dir /var/lib/olivares

# Abrir la fuente con su configuración; la respuesta dice si se contactó con ella
sudo -u olivares olivares sources test --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --data-dir /var/lib/olivares

# apply it
sudo -u olivares olivares sources set --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --actor "$(id -un)" --reason "onboard the production audit log" \
  --data-dir /var/lib/olivares
```

Tres cosas de la línea de comandos anterior que no son relleno:

- **`--tenant` es obligatorio.** Una fuente debe nombrar el tenant de negocio al que
  pertenecen sus observaciones; sin él el comando se niega en vez de adivinar un dueño
  para tus datos de auditoría.
- **`--actor` y `--reason` los exige `set`, y solo `set`.** Una operación privilegiada
  fuera de línea tiene que registrar quién la hizo y por qué. `validate` no necesita
  ninguno, porque no escribe nada — la asimetría es el punto.
- **`format` vale por defecto `csvlog` y `follow` vale `true`**, así que un despliegue
  estándar de pgAudit no necesita ninguno de los dos.

Al aplicar se imprime lo que cambió, campo a campo, y se te dice cómo hacer que un motor
**en ejecución** lo recoja sin reiniciar — `POST /v1/console/runtime/reload`, o un
`SIGHUP`. Bajo la unidad systemd empaquetada eso es `sudo systemctl reload olivares`.
Si arrancaste `serve` en primer plano, envía `SIGHUP` a ese proceso.

El usuario de servicio necesita lectura sobre ese fichero de registro; en la mayoría de
distribuciones eso significa añadir `olivares` al grupo `adm` o `postgres` — una
concesión deliberada tuya, no algo que el paquete haga por ti.

## 6. Actualizar

### Desde el repositorio de paquetes (apt, dnf y apk)

Los repositorios firmados APT (`deb822`), DNF (`rpm-md`) y APK están activos en
`https://packages.olivares.ai`. Un host que añade el repositorio recibe cada release de Olivares AI
con las mismas órdenes que las actualizaciones del sistema operativo, cuando las ejecutas. `apt` verifica los metadatos firmados
del repositorio, que contienen el hash de cada paquete; `dnf` verifica esos metadatos y además la
firma de cada paquete; `apk` verifica el índice `APKINDEX.tar.gz` firmado con RSA. El repositorio
ofrece `amd64` y `arm64` para apt y `x86_64` y `aarch64` para dnf y apk. En apt, el archivo
`.sources` que descargas nombra el repositorio e incluye la clave OpenPGP. En dnf, primero
guardas la clave OpenPGP y después descargas el archivo `.repo` que la referencia. En Alpine apk,
guardas `olivares-packages-apk.rsa.pub` y añades la URL `stable/apk`.

```bash
# AlmaLinux 10
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares

# Alpine Linux (as root)
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

```bash
# openSUSE Leap 16
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

Ejecuta el comando en un shell POSIX (`bash`, `sh` o `zsh`; no en `fish`). Si falla la verificación SHA-256, el comando se detiene y elimina el archivo en esa ruta (en una instalación existente esto es inofensivo para `dnf`, que ya importó la clave, mientras que en `apt` elimina `/etc/apt/sources.list.d/olivares.sources` hasta la siguiente ejecución verificada).

**En qué confías.** Las claves provienen de la misma dirección que los archivos del repositorio, así
que el host confía en `https://packages.olivares.ai` en el primer uso. La huella OpenPGP y el
SHA-256 de la clave APK de abajo son las comprobaciones que no dependen de esa dirección.
Compáralos antes de instalar; `gpg` imprime la huella OpenPGP en grupos de cuatro.

```bash
sudo apt update && sudo apt install -y ca-certificates curl gnupg && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | gpg --show-keys --fingerprint    # Debian/Ubuntu; with dnf: sudo dnf install -y gnupg2 && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | gpg --show-keys --fingerprint
# fingerprint: AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8
```

En Alpine, como root, después de que la línea `curl` del bloque de Alpine haya guardado la clave APK:

```bash
sha256sum /etc/apk/keys/olivares-packages-apk.rsa.pub
# 467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0
```

En dnf, `dnf` muestra la huella de la clave guardada cuando importa esa clave en la primera
instalación: compárala con la anterior y no añadas
`-y` a esa primera instalación. dnf conserva las claves que importa en la base de datos rpm —
donde una clave vale para todos los repositorios del host que comprueban firmas — y bajo
`/var/cache/dnf`; `dnf clean all` no las elimina. El archivo de repositorio instalado nombra el
archivo de clave guardado y ninguna dirección, de modo que un `dnf upgrade` posterior (con o
sin `-y`) y `dnf-automatic` nunca piden una clave al repositorio: los metadatos firmados con
otra clave se rechazan. Para pasar a una clave nueva, compara su huella y sustituye ese archivo
tú mismo. Después de eso, `sudo apt-get update && sudo apt-get install --only-upgrade olivares`,
`sudo dnf upgrade` y, como root, `apk upgrade olivares` llevan el host a la versión más reciente.
Usa ese comando de apt y no `apt-get upgrade`: cuando una release añade una dependencia (git, desde
la 1.0), `apt-get upgrade` retiene el paquete y el host permanece en la versión anterior.

En un host Alpine que instaló el archivo `.apk`, ejecuta antes `apk add olivares` una vez; sin eso, `apk upgrade olivares`
muestra `OK` y no cambia nada.

Usa un único actualizador por host. Un host instalado desde un paquete o desde el repositorio
se actualiza con su gestor de paquetes (`apt`, `dnf`, `apk` o un paquete más nuevo);
`olivares upgrade` se niega a sustituir el binario que pertenece al paquete, como explica la
siguiente sección.

En hosts deb y rpm con systemd, las actualizaciones de paquete y los cambios de edición toman una instantánea previa a la migración en `/var/lib/olivares/backups/pre-upgrade/` antes de migrar el esquema, y conservan las 3 últimas instantáneas completas (si el volumen de datos está lleno, el arranque se niega antes de migrar y nombra ese directorio). En PostgreSQL, instala `pg_dump` y configura `--admin-dsn=file:<path>` en `OLIVARES_EXTRA_ARGS` de `/etc/olivares/olivares.env` antes de actualizar o cambiar a `olivares-business`: una actualización normal se niega limpiamente antes de desempaquetar si falta alguno, un cambio de edición desde la consola o la CLI se niega antes de llamar al gestor de paquetes y deja Community en servicio, y un cambio manual con el gestor de paquetes deja `olivares-business` instalado, PostgreSQL intacto y `olivares` detenido hasta que añadas lo que falta y ejecutes `sudo systemctl start olivares`. Reinstalar la misma versión y edición (`apt install --reinstall`, `apt remove && apt install` o `dnf remove && dnf install`) no ejecuta ninguna migración, no necesita instantánea y no se rechaza.

### Actualizaciones automáticas

**Tal como viene el sistema, ninguna release de Olivares AI se instala sola, tampoco una de seguridad.** El
paquete no activa nada: el servicio solo se reinicia por sí mismo donde un administrador lo ha pedido. Hasta
entonces, ejecuta el comando de actualización de arriba después de cada release.

`sudo olivares doctor` dice si este servidor instala las releases por sí mismo: sí, no o desconocido, con el
motivo, la próxima ejecución y el comando que cambia un «no» en este sistema. Un «no» no es un fallo, así que el
código de salida no cambia.

Estos pasos necesitan el repositorio de paquetes de Olivares AI en el host. Si instalaste desde un archivo
descargado, añádelo primero: [apt, dnf, zypper y apk](#desde-el-repositorio-de-paquetes-apt-dnf-y-apk). Con una licencia de Olivares AI Engineer
o Business, `olivares activate` añade en su lugar el [canal de paquetes con licencia](/es/how-to/install-a-license/).

Se activa con la herramienta del propio gestor de paquetes. La release se instala entonces a la hora de esa
herramienta, según el reloj del host, y un servicio en marcha se reinicia justo después:

| Sistema | Cómo activarlo | Instalación y reinicio |
|---|---|---|
| Debian, Ubuntu | `sudo apt-get install -y unattended-upgrades` y el primer archivo de abajo | Entre las 06:00 y las 07:00 |
| AlmaLinux, Rocky Linux, RHEL | El comando de la clave de abajo y `sudo dnf install -y dnf-automatic && sudo systemctl enable --now dnf-automatic-install.timer` | Entre las 06:00 y las 07:00 |
| Fedora | El comando de la clave de abajo, `sudo dnf install -y dnf5-plugin-automatic`, el segundo archivo de abajo y `sudo systemctl enable --now dnf5-automatic.timer` | Entre las 06:00 y las 07:00 |
| openSUSE Leap | El comando de la clave de abajo y `sudo zypper install -y os-update && sudo systemctl enable --now os-update.timer` | Entre las 00:00 y las 02:00 |
| Alpine Linux | Como root: `apk add apk-cron && rc-update add crond default && rc-service crond start` | Entre las 02:00 y las 04:00 |
| Arch Linux | `pacman` no instala nada por sí mismo | Cuando reinicias el servicio |
| Olivares AI Server | Sus actualizaciones nocturnas de AlmaLinux dejan fuera `olivares*`. [Actualízalo tú](/es/explanation/the-server-for-the-sysadmin/) | Cuando ejecutas la actualización |

En AlmaLinux, Rocky Linux, RHEL, Fedora y openSUSE, ejecuta además este comando una vez. La herramienta
programada no puede aceptar por ti la clave de firma del repositorio: si rpm no la tiene, como ocurre
tras instalar desde un archivo descargado, no se instala ninguna release de Olivares AI, y en Fedora la
herramienta puede terminar aun así con éxito:

```bash
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
```

En Debian y Ubuntu, `unattended-upgrades` solo toma los orígenes que se le dan. La segunda línea es el canal
de una licencia de Olivares AI Engineer o Business:

```text
// /etc/apt/apt.conf.d/52olivares
Unattended-Upgrade::Origins-Pattern {
    "origin=Olivares AI,suite=stable,site=packages.olivares.ai";
    "origin=Olivares AI,suite=entitled-stable,site=licenses.olivares.ai";
};
```

En Fedora, la herramienta tal como viene descarga las actualizaciones y no instala ninguna:

```ini
# /etc/dnf/automatic.conf
[commands]
apply_updates = yes
```

- En Debian y Ubuntu, una release que necesita un paquete del sistema de un origen que no está en la lista
  queda retenida. `/var/log/unattended-upgrades/` dice cuál.
- Las demás herramientas instalan todas las actualizaciones de los repositorios activados, no solo las de
  Olivares AI. En AlmaLinux, Rocky Linux, RHEL y Fedora, `upgrade_type = security` no toma ninguna release de
  Olivares AI. `os-update` además reinicia el host cuando una actualización lo pide, salvo que
  `/etc/os-update.conf` diga `REBOOT_CMD=none`.
- Un host apagado a esa hora se actualiza tras su siguiente arranque en Debian, Ubuntu, AlmaLinux, Rocky Linux,
  RHEL y Fedora, y la noche siguiente en openSUSE y Alpine.
- El reinicio detiene las sesiones que están en marcha; después puedes reanudarlas. En PostgreSQL la
  actualización se rechaza hasta que se cumplen los dos requisitos de [arriba](#desde-el-repositorio-de-paquetes-apt-dnf-y-apk).

Para elegir la hora en un host con systemd, ejecuta `sudo systemctl edit` con el nombre del temporizador
(`apt-daily-upgrade.timer`, `dnf-automatic-install.timer`, `dnf5-automatic.timer` u `os-update.timer`). Estas
líneas fijan el domingo a las 03:00; `systemctl list-timers` muestra la próxima ejecución:

```ini
[Timer]
OnCalendar=
OnCalendar=Sun *-*-* 03:00
RandomizedDelaySec=0
```

En Alpine la hora está en la línea `daily` de `/etc/crontabs/root`, y `apk-cron` empieza hasta dos horas
después.

### `olivares upgrade` en una instalación por paquete

El gestor de paquetes es el dueño de `/usr/bin/olivares` en toda instalación por paquete (deb,
rpm, apk, Arch). Sustituir ese fichero en el sitio dejaría la base de datos de paquetes
describiendo un fichero que ya no existe tal cual, así que `olivares upgrade` se niega: termina
con 2 antes de descargar nada y nombra la vía del paquete. Actualiza con el gestor de paquetes.
`olivares upgrade --check` sigue funcionando; muestra el plan y no cambia nada:

```bash
sudo olivares upgrade --check    # what would change, without changing anything
```

Donde ningún gestor de paquetes es dueño del binario (uno colocado por `install.sh` o a mano),
`olivares upgrade` lo sustituye en el sitio, y las propiedades de seguridad son la razón para
usarlo allí: **nunca sustituye el binario hasta que el candidato descargado se ha sondeado con
éxito mediante exec**, conserva una copia de seguridad con marca de tiempo y **vuelve a esa
copia si el sondeo posterior al intercambio falla**. `--target <ruta>` es la anulación del
operador: sustituye el fichero que nombras, incluido `/usr/bin/olivares`, y desde entonces la
base de datos de paquetes ya no coincide con ese fichero.

Tres flags importan para `--check` y para una ejecución con `--target`:

- **`--endpoint`** — toma actualizaciones de un repositorio de GitHub que controlas en
  vez del predeterminado. Es la vía de escape para un espejo o una bifurcación.
- **`--bundle`** — La instalación sin conexión requiere Olivares AI Enterprise. Olivares AI Community verifica un bundle con `--bundle --check`, sin leer una licencia ni instalarlo.
- **`--install-timer`** — emite un temporizador y un servicio **systemd opcionales**
  que comprueban actualizaciones según una programación. Nada lo instala por ti; véase
  [lo que el paquete no hace](#8-lo-que-el-paquete-no-hace). Es un generador systemd.
  En una instalación por paquete se niega: `/usr/bin/olivares` pertenece al gestor de paquetes,
  así que `--install-timer` termina con 2 y no escribe ninguna unidad. Actualiza con el gestor de
  paquetes (en el appliance de Olivares AI: `systemctl start olivares-appliance-update.service` para compilaciones con licencia — sin licencia termina sin actualizar; Community se actualiza con `sudo dnf upgrade`).

Ten en cuenta que la puesta en escena y el sondeo exec ocurren **en el directorio de
instalación, junto al destino — no en `/tmp`**, así que el montaje `noexec` comentado
[arriba](#montaje-de-scratch-ejecutable) no rompe una actualización. Un montaje
`noexec` en el directorio de **instalación** es otro asunto y deja la versión
instalada como no medible; ese caso, los canales de release, el despliegue por etapas
y la reversión están en
[Actualizar y revertir](/es/how-to/upgrade-and-rollback/).

## 7. Desinstalar o migrar sin adivinar rutas

El paquete escribe `/var/lib/olivares/install-manifest.json`. El desinstalador valida
el manifiesto completo contra el índice de distribución firmado antes de tocar el
servicio o el sistema de ficheros; una ruta inesperada devuelve 2. Inspecciona primero
y elige la retención de forma explícita:

```bash
sudo olivares uninstall --plan --data-dir /var/lib/olivares
sudo olivares uninstall --preserve --data-dir /var/lib/olivares
sudo olivares uninstall --purge --data-dir /var/lib/olivares --yes
```

Preserve es la política de retirada del paquete: retiene configuración, datos,
registros, claves y su identidad de servicio. En los paquetes systemd el gancho de
retirada ejecuta `--preserve`. En los paquetes `.apk` OpenRC construidos desde este árbol
fuente, el gancho detiene el servicio si está activo, retira la entrada del runlevel por
defecto sin fallar si nunca se habilitó, valida el manifiesto completo con `--plan` y deja
que apk elimine los ficheros propiedad del paquete.
Ejecuta `--purge` antes de quitar el paquete solo cuando la intención es el borrado.
Exige confirmación y borra únicamente rutas indexadas.

En un host con la política targeted de SELinux, borrar `olivares-selinux` quita su módulo de política y todo registro
local de SELinux que nombre uno de sus tipos o booleanos: sus registros de puertos, los registros de las carpetas que
etiquetaste para Olivares AI y los booleanos que fijaste. Los ficheros de esas carpetas reciben las etiquetas que sus
rutas tienen por defecto. Si SELinux rechaza quitar el módulo, el borrado muestra la respuesta de SELinux y nombra la
orden que la vuelve a mostrar. Una actualización conserva el módulo, los registros y las etiquetas.

Para un traslado de finca, crea primero un `olivares dr backup`, instala el destino y
ejecuta allí `olivares dr restore`. Los bundles actuales usan `hmac-sha256-kek-v1` para
autenticar el manifiesto y cada carga bajo tu KEK. Una exportación de un motor más
nuevo se rechaza antes de escribir; un bundle autenticado por separado sin la firma de manifiesto con clave
necesita `--allow-legacy-unsigned` de forma explícita. La
[guía de copia de seguridad y restauración](/es/how-to/backup-and-restore/) cubre la
custodia del KEK y la prueba de continuidad posterior a la importación.

## 8. Lo que el paquete no hace

Dicho con claridad, porque un software vago aquí no merece la
instalación:

- **No añade un repositorio.** No se escribe nada en `/etc/apt/sources.list.d`,
  `/etc/yum.repos.d` ni `/etc/apk/repositories`. Instalaste un fichero; solo ese
  fichero se instaló. Las actualizaciones las disparas tú — con un paquete nuevo;
  `olivares upgrade` se niega a sustituir un binario que pertenece al paquete.
- **Arranca el servicio solo en una instalación nueva de `.deb` o `.rpm` en un host con systemd en ejecución.** Allí habilita y arranca el servicio. Donde systemd no está en ejecución (un chroot, una compilación de contenedor, un instalador), cuando la unidad está enmascarada y con cualquier otro paquete, no arranca nada e imprime `systemctl enable --now olivares` (`rc-service olivares start` en OpenRC, sin `rc-update add`; el paquete de Arch Linux nunca habilita ni arranca el servicio). Una actualización reinicia un servicio que estaba en marcha; un servicio inactivo sigue inactivo.
- **Olivares AI Community nunca llama a Olivares AI; las licencias de pago en autoservicio se activan una vez y renuevan su concesión.**
  La verificación de firma de la licencia es Ed25519 local, y ninguna clave de licencia restringe
  ni degrada el build AGPL Olivares AI Community. Una licencia de autoservicio de Olivares AI
  Engineer o Olivares AI Business requiere una activación en línea con `licenses.olivares.ai`
  (`olivares activate` con la clave de activación, o `olivares license connect start` con el archivo de licencia) y renueva una concesión de 72 horas aproximadamente cada 12 horas y
  cuando arranca el motor, mientras haya conexión; `apt-refresh`, `dnf-refresh` y `olivares upgrade` también
  contactan el servicio cuando los ejecutas. Para funcionar sin llamadas salientes a Olivares AI,
  usa Olivares AI Community o una licencia por contrato offline de Olivares AI Enterprise.
  **No hay telemetría obligatoria**: aparte de las llamadas de licencia anteriores en instalaciones
  de pago en autoservicio, lo que cruza tu perímetro es lo que configuras para que lo cruce —
  llamadas a tus API de modelos, las salidas SIEM/webhook que cableas, un proveedor externo de
  embeddings si aprovisionas uno, y cualquier fuente que un conector consulte (su `addr`,
  `base_url` o `endpoint`) en el intervalo que fijes.
- **`olivares upgrade` hace una llamada de red cuando lo ejecutas** —
  ese es el punto de una comprobación de actualización, y `--check` te muestra el plan antes de que
  se mueva nada. Usa `--bundle` (Olivares AI Enterprise) si quieres que la vía de actualización
  tampoco haga ninguna llamada de red.
- **Abre un puerto a la red.** La unidad enlaza todas las interfaces hasta que tú la
  amplías.

## Véase también

- [Verifica lo que has descargado](/es/how-to/verify-a-release/) — la vía completa de
  verificación
- [Actualizar y revertir](/es/how-to/upgrade-and-rollback/) — canales, despliegue por
  etapas, reversión
- [Endurece un despliegue](/es/how-to/security-hardening/) — más allá de lo que la
  unidad ya hace
- [Instala en un entorno aislado de red](/es/how-to/air-gap-install/)
- [Despliega con Docker](/es/how-to/docker-deployment/)
- [Conecta una fuente](/es/how-to/connect-a-source/)
- [Copia de seguridad y restauración](/es/how-to/backup-and-restore/)
