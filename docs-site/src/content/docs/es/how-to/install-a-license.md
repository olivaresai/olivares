---
title: Instalar una licencia y pasar a Olivares AI Engineer o Olivares AI Business
description: >-
  Dónde se guarda una licencia adquirida, cómo instalarla sin reiniciar el motor,
  cómo comprobar qué hay instalado y el cambio in-place de Olivares AI Community a Olivares AI Engineer o Olivares AI Business.
  Las firmas se verifican localmente con Ed25519; las licencias de autoservicio se activan en un servidor a la vez y renuevan una concesión en línea.
---

Has comprado un plan y has recibido una licencia. Esta página explica qué hacer con ella:
dónde guardar el fichero, cómo aplicarla a un motor en ejecución, cómo leer qué hay instalado
y, si has comprado un plan Olivares AI Engineer o Olivares AI Business, cómo cambiar el binario de Olivares AI Community por el
comercial sin reinstalar nada.

:::note[La licencia, no el binario, activa las funciones comerciales]
**El build con licencia (Olivares AI Engineer y Olivares AI Business son un solo build) ejecuta una función comercial solo mientras haya instalada una licencia
válida cuyos derechos la incluyan.** Verifica la firma de la licencia localmente en la máquina; los servidores de autoservicio con Olivares AI Engineer y Olivares AI Business renuevan además su activación temporal de 72 horas cada 12 horas y en cada arranque con `licenses.olivares.ai` (más abajo), y `olivares upgrade`, `apt-refresh` y `dnf-refresh` también contactan el servicio cuando los ejecutas. Para usar capacidades de pago sin llamadas salientes a Olivares AI, utiliza una licencia por contrato offline de Olivares AI Enterprise.
Sin licencia, o con una caducada o revocada, el trabajo nuevo de esa función responde
`403 edition_required`; leer, verificar y exportar tus datos sigue funcionando, y ninguna
licencia limita las cuentas de usuario: los usuarios autoalojados son ilimitados en todos los
niveles. El binario Olivares AI Community nunca lee una licencia para activar o desactivar nada.

**Una licencia vigente permite acceder a los artefactos comerciales.** La instalación offline (`olivares upgrade --bundle`) requiere el binario Olivares AI Enterprise. Olivares AI Enterprise instala un bundle Olivares AI Community firmado sin licencia; un bundle comercial necesita una licencia vigente, verificada offline. Olivares AI Community, Olivares AI Engineer y Olivares AI Business admiten `--bundle --check` sin leer una licencia ni instalar el bundle.
:::

## Qué has recibido

| Has comprado | Qué recibes | Qué haces con ello |
|---|---|---|
| Olivares AI Community | nada que instalar | ya está en ejecución; nada de esta página se aplica |
| Olivares AI Engineer, autoalojado | un **fichero de licencia** (`olivares-license.key`) por correo y acceso al portal | instala la licencia, conecta el servidor y cambia al build con licencia |
| Olivares AI Business (incluidas las instalaciones con contrato de Olivares AI Enterprise), autoalojado | un **fichero de licencia** (`olivares-license.key`) por correo y acceso al portal | instala la licencia, conecta el servidor y cambia al build comercial |

La licencia es un único blob firmado adjunto como `olivares-license.key`. Guárdalo en tu
servidor, en el directorio desde el que ejecutes los comandos de abajo, como `olivares-license.key`; el token de descarga para cambios de binario o Docker aparece en la página **Downloads**
de tu portal de clientes (no en el correo), y solo se instala el fichero de licencia.

## Verificar sin instalar

Lee la credencial desde su archivo para mantenerla fuera de los argumentos del proceso y del
historial del shell:

```sh
olivares license verify --file ./olivares-license.key
```

La verificación informa de las declaraciones firmadas y del estado actual sin instalar ni
modificar la licencia. Para leerla desde la entrada estándar:

```sh
olivares license verify - < ./olivares-license.key
```

## 1 · Instalar la licencia

```sh
sudo olivares license install ./olivares-license.key --data-dir /var/lib/olivares
```

En una instalación deb o rpm, el directorio de datos `/var/lib/olivares` pertenece a la cuenta de servicio `olivares` y ninguna otra cuenta puede leerlo: ejecute los comandos de esta página con `sudo`. Lo que escriben allí pasa a esa cuenta, como los archivos del propio motor. Ejecutados por cualquier otra cuenta, se niegan antes de leer nada y nombran los dos comandos que funcionan.

El comando **verifica el blob antes de escribir nada** con la clave pública Ed25519 integrada
en tu compilación, de modo que un copia y pega truncado falla aquí y no en el siguiente
arranque. Si todo va bien, escribe `<data-dir>/license.key` con modo `0600`: la licencia
canónica en reposo que el motor lee de forma predeterminada.

Pasa `-` en lugar de una ruta para leer el blob desde la entrada estándar:

```sh
pbpaste | sudo olivares license install - --data-dir /var/lib/olivares
```

Instalar sobre una licencia existente la **sustituye** de forma atómica e indica cuál ha
sustituido.

### Aplicarla a un motor en ejecución, sin reiniciar

Un motor en ejecución recoge la nueva licencia in-place. Usa el comando de tu método de instalación (paquete systemd, paquete Alpine OpenRC, binario iniciado por ti o API):

```sh
sudo systemctl kill --signal=HUP olivares
sudo rc-service olivares restart
kill -HUP "$(pidof olivares)"
curl -X POST .../v1/console/runtime/reload
```

…o el propio control de recarga de la consola. Reiniciar también funciona; simplemente no es
necesario.

### Dónde busca el motor, en orden

Si ya inyectas la licencia de otra forma, ten en cuenta que el fichero del directorio de datos
es la fuente de **menor prioridad** de las cuatro. El motor las resuelve en este orden, de
mayor a menor prioridad:

1. `--license <path>` (o `LicenseFile` en el fichero de configuración)
2. `OLIVARES_LICENSE_PATH=<path>`
3. `OLIVARES_LICENSE=<blob>` — la licencia incluida directamente en el entorno
4. `<data-dir>/license.key` — lo que escribe `license install`

`license install` **se niega** cuando puede ver que un override tiene prioridad sobre el fichero
que va a escribir: instalar por debajo de uno dejaría un fichero que el motor nunca lee, y
verías una salida 0 sin ningún cambio. Indica qué override ha encontrado, y `--force` deja
preparado el fichero de todos modos; el caso legítimo es un override que estás a punto de
retirar.

:::caution[Qué puede y qué no puede ver esa negativa]
Lee `OLIVARES_LICENSE_PATH` y `OLIVARES_LICENSE` **del entorno de su propio proceso**. No puede ver
un flag `--license` (ni una entrada `LicenseFile` de la configuración) proporcionado a un motor que ya
se ejecuta como un proceso independiente: `install` y `uninstall` ni siquiera admiten un flag
`--license`. Por tanto, en un host donde el servicio se haya iniciado con una ruta explícita,
ambos comandos pueden salir con éxito sin cambiar nada de lo que lee el motor.

Ejecuta `olivares license status` después de cualquiera de los dos. Resuelve la licencia con la
misma precedencia que usa el motor e indica qué fuente está realmente en vigor, que es la
pregunta importante.
:::

## 2 · Comprobar qué hay instalado

```sh
sudo olivares license status --data-dir /var/lib/olivares
```

En el host del motor y con `--data-dir`, `status` funciona offline y resuelve la licencia con la misma precedencia que usa el motor,
por lo que responde a la pregunta importante —*qué licencia está realmente en vigor*— en vez
de limitarse a decir «hay un fichero». Informa de la fuente resuelta, el titular, el plan y la
fecha de caducidad. Con la sesión iniciada en un motor de otro host, consulta ese motor.

Ejecútalo después de cada instalación y después de retirar un override.

Una licencia de Olivares AI Business o de Olivares AI Engineer activada en un servidor le concede un arrendamiento de 72 horas. El arrendamiento queda sellado a esa máquina y a ese despliegue. El servidor lo renueva cada 12 horas y en cada arranque mientras pueda contactar con el servicio de licencias (para renovar al instante, reinicia el motor) y conserva su edición hasta que termine el arrendamiento que posee. El servicio de licencias puede finalizar el arrendamiento de inmediato: cuando rechaza una renovación porque este servidor ya no puede mantener el arrendamiento, la edición termina en esa renovación y las horas restantes no cuentan. Solo un servidor puede mantener una licencia a la vez: liberarla desde el servidor anterior accesible libera el arrendamiento al instante, mientras que recuperar una clave perdida (`connect recover`) o liberar en el portal espera a que venza el arrendamiento de 72 horas restante del servidor anterior antes de que el nuevo renueve automáticamente.

Cuando ocurre algún problema con el arrendamiento, `status` y **Ajustes › Edición** muestran una de estas frases. `status` también indica el estado en su campo `renewal`.

- `license renewal failed: N hours left; connect this server to renew` (estado `failing`). Falló una renovación. El arrendamiento sigue activo durante las horas indicadas.
- `license renewal refused by the license service: <reason>; N hours left` (estado `refused`). El servicio de licencias respondió y rechazó la renovación. El motivo es uno de `this server is no longer the one this license is activated on`, `the license no longer covers this server` o `another server holds the lease of this license`. `; N hours left` cierra la frase solo mientras siga activo un arrendamiento. Un rechazo que haya puesto fin al arrendamiento no muestra horas. Un rechazo con un motivo que no esté en esta lista no muestra motivo: `license renewal refused by the license service`, añadiendo `; N hours left` mientras siga activo un arrendamiento. El rechazo `another server holds the lease of this license` no finaliza un arrendamiento en curso. Los demás rechazos pueden finalizarlo en el acto.
- `license not renewed: connect this server to renew` (estado `not_renewed`). El arrendamiento terminó sin renovarse.

Cuando no hay ningún arrendamiento activo, las páginas y rutas de pago rechazan las solicitudes. Responden `license_renewal_refused` cuando el servicio de licencias rechazó la renovación y `license_not_renewed` en los demás casos. Permanecen bloqueadas hasta que una renovación tenga éxito.

`status` también indica cómo llega el siguiente periodo pagado a este servidor, en su campo `renewed_by` y en la frase de `renewal_note`. **Ajustes › Edición** muestra lo mismo como **Renewal**.

- `service`: este servidor renueva la licencia por sí mismo ante el servicio de licencias. Una suscripción renovada le llega sin archivo nuevo, sin reinstalar y sin reiniciar. No hay que hacer nada.
- `file`: nada en este servidor renueva la licencia. No se conecta al servicio de licencias, o la licencia proviene de un override externo al directorio de datos. El archivo instalado termina en su fecha **Expires**, y cada nuevo periodo requiere un nuevo archivo de licencia incluido en el correo de renovación. Instálalo antes de esa fecha. Desde 30 días antes, todos los administradores ven un aviso al respecto.

## 3 · Community → Business, in-place

Instalar una licencia Olivares AI Engineer, Olivares AI Business o Olivares AI Enterprise válida en una compilación Olivares AI Community no
detiene esa compilación. El cockpit de sesiones y las demás páginas comerciales solo
aparecen después de que cambies esta instalación al build con licencia: el cockpit necesita Olivares AI Engineer y las páginas de Olivares AI Business necesitan Olivares AI Business. La vista **Ajustes › Edición**
de la consola nombra la licencia instalada por separado de la compilación. **Expires** es el
plazo de pago; **Lease until**, cuando se muestra, es el arrendamiento provisional de la
instancia, que es independiente. ¿Ejecutas en Docker? Ve a
[Docker y Compose](#docker-y-compose) más abajo.

:::note[Olivares AI Business y el canal de artefactos comerciales]
Las opciones `--edition engineer`, `--edition business` y `--enterprise` seleccionan el canal de artefactos comerciales. La licencia instalada determina qué capacidades ofrece el binario con licencia.
Las tres ediciones son Olivares AI Community, Olivares AI Engineer y Olivares AI Business. Con Olivares AI Enterprise, la empresa acuerda por contrato las capacidades y el servicio que necesita además de lo que incluye Olivares AI Business.
Olivares AI Business incluye Regulated Operations,
AI Runtime Security, Compliance Packs e Identity & Scale en una suscripción.
Cada familia se puede activar o desactivar; ninguna se vende por separado, y una licencia Olivares AI Engineer no las activa.
:::

Un archivo de licencia solo activa las funciones comerciales en el build con licencia y no mueve la instalación a ese build. Todo servidor Engineer o Business se conecta a la compra (más abajo). Una instalación de binario o de contenedor cambia después con el token de descarga de la página **Downloads** del portal (o sin token mediante esa conexión). Una instalación por paquete deb o rpm usa esa conexión para obtener el paquete con licencia desde el canal de paquetes.

### Conecta este servidor a la compra

```sh
sudo olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
```

Los tres identificadores son los que el portal de clientes muestra para la compra. El comando crea la clave propia del servidor, pide al servicio de licencias que la vincule e imprime una URL de aprobación y la huella de la clave. El propietario de la compra abre la URL en cualquier navegador con sesión iniciada en el portal de clientes, comprueba que muestra la misma huella y aprueba. Después ejecuta el mismo comando otra vez: completa el vínculo. `olivares license connect status` muestra el vínculo. El servidor necesita una ruta al servicio de licencias para la activación (`https://licenses.olivares.ai`; `--endpoint` indica otro origen en la primera ejecución y el directorio de datos lo conserva). Una vez activado, un servidor de autoservicio con Engineer o Business renueva su concesión de 72 horas cada 12 horas y en cada arranque mientras haya conexión, y `olivares upgrade`, `apt-refresh` y `dnf-refresh` llaman al servicio cuando los ejecutas. Funcionar sin llamadas salientes a Olivares AI está disponible en Olivares AI Community o con una licencia por contrato offline de Olivares AI Enterprise.

Con una licencia instalada, el binario comercial está a una descarga de distancia. No se
reinstala nada ni se mueve ningún dato:

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
olivares upgrade --edition engineer
```

Si el motor está instalado en `/usr/bin/olivares` (donde lo instala la guía de nodo único), indica el archivo, conserva el token y reinicia el servicio:

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition engineer --target /usr/bin/olivares --data-dir /var/lib/olivares
sudo systemctl restart olivares
```

Usa `--edition business` con una licencia Olivares AI Business.

`olivares license install` y `olivares license status` muestran el comando exacto para la forma en que se instaló esta instalación. En una instalación de binario o Docker, la vista **Ajustes › Edición** de la consola ofrece el mismo paso como un botón con el nombre de tu licencia (**Cambiar a Olivares AI Engineer** o **Cambiar a Olivares AI Business**; ambas ediciones usan el mismo build con licencia): el motor descarga el build, lo verifica, lo sustituye en su sitio y se reinicia con él. En una instalación por paquete deb o rpm, cambia desde el canal de paquetes con los comandos de abajo. El token de descarga está en la página **Downloads** de tu portal de clientes ([https://licenses.olivares.ai/portal/downloads](https://licenses.olivares.ai/portal/downloads)), no en tu correo de licencia; pásalo por su nombre, como arriba, para que no aparezca en la lista de procesos. Una instalación conectada (`olivares license connect start`) no necesita token. `--enterprise` es la grafía antigua de la misma ruta. El botón de la consola necesita una de las dos cosas, el token en el entorno del propio motor o esta conexión; sin ninguna de las dos, la vista muestra el comando. Las versiones posteriores llegan del mismo modo con `olivares upgrade` o desde **Operaciones → Actualizaciones** (`/updates`) en la consola.

:::caution[Instalaciones por paquete]
En una instalación por paquete deb, rpm, Alpine (apk) o Arch Linux, o en cualquier instalación cuyo motor sea `/usr/bin/olivares`, este comando se rechaza: termina con código 2 antes de descargar nada. Una instalación deb o rpm toma el paquete con licencia del canal de paquetes con derecho de acceso, cuando la conexión anterior está completa:

1. Coloca la clave pública del repositorio de paquetes donde la nombra el archivo de repositorio del canal. Es la clave de packages.olivares.ai, huella `AE27 B5B8 18C9 BCFE 485B 4D8B 155E 5EC6 550A 6EF8` (`gpg --show-keys` sobre el archivo la muestra). En Debian y Ubuntu:

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/apt/keyrings/olivares-package-repository.asc)
   ```

   En AlmaLinux 10, un host configurado desde el repositorio de packages.olivares.ai ya tiene el archivo; si no:

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository)
   ```

2. Como root, pide al servicio de licencias la credencial de descarga del canal y escribe el repositorio: `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares` en Debian y Ubuntu, `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares` en AlmaLinux 10. La credencial vale 24 horas: ejecuta el comando otra vez antes de una actualización posterior. Sin conexión termina con `not_bound`.
3. Instala el paquete con licencia: `sudo apt-get update && sudo apt-get install olivares-business` (sustituye a `olivares`) o `sudo dnf swap olivares olivares-business && sudo systemctl enable --now olivares` (inicia el servicio tras el cambio y lo mantiene habilitado en reinicios). Un mismo build sirve para una licencia Engineer y una Business. Tu directorio de datos y tu configuración se conservan. El primer arranque tras cambiar de paquete puede tardar varios minutos mientras el servidor migra su almacén; espera a que responda en lugar de reiniciar el servicio.
4. Mantén limpias las actualizaciones del sistema tras el cambio: la credencial escrita por `apt-refresh` o `dnf-refresh` caduca a las 24 horas; si dejas el archivo del canal, `apt-get update`, `unattended-upgrades` o `dnf upgrade` recibirán HTTP `401` al día siguiente. Elimínalo al terminar de instalar `olivares-business`:

   ```sh
   sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   En AlmaLinux 10:

   ```sh
   sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   Para instalar una actualización posterior de pago, ejecuta otra vez `apt-refresh` o `dnf-refresh`, instala la actualización y vuelve a eliminar el archivo del canal.

En Windows WSL 2, activa primero desde Windows PowerShell (`Get-Content -Raw olivares-license.key | wsl.exe -d Olivares -u root -- olivares license install --data-dir /var/lib/olivares -`, `wsl.exe -d Olivares -u root -- olivares license connect start --data-dir /var/lib/olivares --business-id <id> --holder-id <id> --license-id <id>` y luego `wsl.exe -d Olivares -u root -- systemctl kill --signal=HUP olivares`), y después cambia el paquete desde la misma PowerShell. El primer comando descarga la clave con el `curl.exe` de Windows, así que no necesita nada del entorno Linux, comprueba allí su SHA-256 y la coloca en su sitio; el segundo ejecuta `apt-refresh` e instala `olivares-business`; el tercero elimina los archivos temporales de 24 horas. `--exec` entrega cada comando al entorno Linux sin cambios, de modo que un paso que falla deja un `$LASTEXITCODE` distinto de cero:

```powershell
curl.exe --proto =https --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | wsl.exe -d Olivares -u root --exec sh -c 'set -f; t=$(mktemp) || exit 1; tr -d \\r >$t && printf %s\\040\\040%s\\n d78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3 $t | sha256sum -c - && install -D -m 0644 $t /etc/apt/keyrings/olivares-package-repository.asc.new && mv -f /etc/apt/keyrings/olivares-package-repository.asc.new /etc/apt/keyrings/olivares-package-repository.asc; rc=$?; rm -f $t /etc/apt/keyrings/olivares-package-repository.asc.new; exit $rc'
wsl.exe -d Olivares -u root --exec sh -c 'olivares license connect apt-refresh --data-dir /var/lib/olivares && apt-get update && apt-get install -y olivares-business'
wsl.exe -d Olivares -u root --exec rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
```

`zypper` no es compatible con el cambio de pago en 1.0.0<!-- release-fixed -->; usa el comando siguiente con `--target /usr/bin/olivares`.

En Alpine (apk), Arch Linux o `zypper` (cambia `business` por `engineer` con una licencia Engineer):
`sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition business --target /usr/bin/olivares --data-dir /var/lib/olivares`,
y reinicia después (`sudo systemctl restart olivares`, o `sudo rc-service olivares restart` en Alpine OpenRC).
La base de datos de paquetes dejará de coincidir con ese archivo y una actualización posterior volverá a instalar Community: ejecuta el comando de nuevo tras ella. `--check` sigue mostrando el plan.

En Olivares AI Server 1.0.0<!-- release-fixed -->, el cambio de edición se hace con nosotros: escribe a `enterprise@olivares.ai` con tu número de pedido tras conectar el servidor arriba.
:::

:::danger[Las actualizaciones de paquetes sobrescriben el binario alternativo con Community]
Usar `--target /usr/bin/olivares` en un host gestionado por paquetes deja el paquete Community `olivares` instalado en la base de datos de paquetes. La siguiente actualización de paquetes (incluidas `unattended-upgrades`, `apt-get upgrade` o `dnf upgrade`) sustituye `/usr/bin/olivares` en silencio por el binario de Olivares AI Community y detiene las capacidades de Engineer y Business hasta que vuelvas a cambiarlo o pases al paquete `olivares-business`. En Debian y Ubuntu bloquea el paquete Community con `sudo apt-mark hold olivares` (y ejecuta `sudo apt-mark unhold olivares` antes de instalar `olivares-business`); en AlmaLinux 10 instala el plugin versionlock y bloquéalo con `sudo dnf install -y 'dnf-command(versionlock)' && sudo dnf versionlock add olivares` (y ejecuta `sudo dnf versionlock delete olivares` antes de cambiar a `olivares-business`).
:::

Descarga la compilación comercial firmada para tu plataforma y **verifica la firma
offline**; un artefacto manipulado aborta la actualización y deja intacto el binario en
ejecución. Después lo sustituye de forma atómica y conserva una copia de seguridad del
anterior. El build con licencia usa el mismo número de versión que Olivares AI Community, así que también funciona cuando ya
ejecutas esa versión. Usa primero `--check` si quieres ver el plan sin aplicarlo; indica el cambio como
`edition: community -> enterprise`:

```sh
olivares upgrade --edition business --check
```

Reinicia el servicio. Con una licencia Olivares AI Business, activa después los módulos (`starter`, `regulated` o `full`):

```sh
olivares enterprise enable <preset>
```

El comando y los nombres de preset son lo que acepta el binario comercial. Los presets no son ediciones y no se corresponden uno a uno con las cuatro familias de capacidades de Olivares AI Business.
La activación está gobernada y auditada: primero muestra un diff y deja en preparación
cualquier módulo que necesite un secreto o una revisión, en lugar de activarlo a medias.
`olivares enterprise status` informa de qué está activo. Estos comandos existen **solo en el
binario comercial**: si `olivares enterprise` no es un comando, todavía ejecutas la
compilación Olivares AI Community y el cambio anterior aún no se ha producido.

La consola hace lo mismo para cada familia: la vista **Ajustes › Edición** lista cada familia
con cuántos de sus módulos están activados. **Activar** muestra el mismo diff antes de aplicarlo,
y **Desactivar** nombra los módulos que se detienen. Una familia que tu licencia no incluye
mantiene **Activar** deshabilitado y lo dice: *Esta licencia no incluye* la familia. El motor
vuelve a comprobar la licencia en cada activación, desde la consola o la CLI, de modo que una
licencia caducada o ausente no puede activar una familia.

:::caution[Haz una copia de seguridad antes del cambio]
El cambio sustituye un binario, no tus datos, pero haz igualmente la misma copia de seguridad
que pide [Actualizar y revertir](/es/how-to/upgrade-and-rollback/). Esa página también explica
cómo volver al binario anterior.
:::

### Docker y Compose

La imagen pública `docker.io/olivaresai/olivares` es Olivares AI Community.

Instala la licencia y conecta el contenedor desde su interior antes de cambiar de edición. Con Docker Compose, desde la raíz de tu clon de `olivaresai/olivares` (tal como lo configura `olivares.ai/download`):

```sh
cat olivares-license.key | docker compose -f deploy/compose/docker-compose.yml exec -T olivares olivares license install --data-dir /var/lib/olivares -
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
docker compose -f deploy/compose/docker-compose.yml kill -s HUP olivares
```

Con `docker run --name olivares` independiente (si tu contenedor tiene otro nombre, usa ese nombre o el ID de `docker ps`):

```sh
cat olivares-license.key | docker exec -i olivares olivares license install --data-dir /var/lib/olivares -
docker exec olivares olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
docker kill -s HUP olivares
```

Aprueba la huella en el portal de clientes, vuelve a ejecutar `connect start` para completar el vínculo y envía `HUP` de nuevo (como en la sección 1 y arriba).

En un contenedor, `olivares upgrade` instala la versión en el volumen de datos y no en la imagen, así que
recrear el contenedor la vuelve a iniciar. Esto aplica la versión con licencia cuando es más
reciente que la imagen o tiene la misma versión (`--check` indica el cambio como `edition: community -> enterprise`);
construir tú mismo la imagen, como se describe más abajo, es la alternativa. Con la licencia instalada
(sección 1) y el contenedor conectado, ejecuta la actualización en el contenedor en ejecución y reinícialo (usa `--edition engineer` para Engineer o `--edition business` para Business). El token está
en la página **Downloads** de tu portal de clientes; pásalo por nombre para que no aparezca en la lista de procesos:

Docker Compose (desde la raíz de tu clon de `olivaresai/olivares`, tal como lo configura `olivares.ai/download`):

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
docker compose -f deploy/compose/docker-compose.yml exec -e OLIVARES_UPGRADE_TOKEN olivares olivares upgrade --edition business --yes
docker compose -f deploy/compose/docker-compose.yml restart olivares
```

Docker independiente (`docker run --name olivares`):

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
docker exec -e OLIVARES_UPGRADE_TOKEN olivares olivares upgrade --edition business --yes
docker restart olivares
```

La versión se guarda en `ota/` bajo el directorio de datos (`/var/lib/olivares/ota` en la
imagen publicada), junto con el manifiesto firmado y el artefacto con los que se verificó. El
binario de la imagen la inicia cuando es más reciente que la imagen, o cuando es la misma
versión compilada de otra forma (una imagen Olivares AI Community de la versión que aplicaste como
Olivares AI Business). Nada del volumen se da por bueno por sí solo: cada arranque comprueba la firma del
manifiesto con la clave OTA incrustada en la imagen y el artefacto con el digest que firma el
manifiesto. La prueba se guarda en el directorio temporal del contenedor (el Compose publicado
monta ahí un `tmpfs`), no en el volumen; al recrear el contenedor se vacía. Si la imagen es más
reciente que la versión aplicada, se ejecuta la imagen y el registro de arranque lo indica;
vuelve a ejecutar la actualización. La evidencia que no se verifica se ignora con un mensaje y
se ejecuta la imagen. `docker compose -f deploy/compose/docker-compose.yml exec olivares olivares ...` y `docker exec olivares olivares ...` también ejecutan la versión aplicada. El volumen no guarda copia del binario anterior: para volver al binario de
la imagen, elimina `ota/`. Hace falta un volumen que permita ejecutar archivos (un volumen con
nombre lo permite; en un montaje `noexec`, `olivares serve` se detiene y explica por qué, en
lugar de ejecutar en silencio el binario de la imagen).

También puedes construir la imagen tú mismo. Descarga el binario con licencia de la **misma versión y la misma arquitectura Linux** a través del
[portal de descargas con licencia](https://licenses.olivares.ai/portal) y verifica su firma y su
suma de verificación con las instrucciones de la descarga. Después puedes superponer ese binario
verificado sobre la imagen de ejecución Olivares AI Community correspondiente, en tu propio host. En un
directorio que contenga el binario verificado con el nombre `olivares`, usa este `Dockerfile`:

```dockerfile
ARG COMMUNITY_IMAGE
FROM ${COMMUNITY_IMAGE}
COPY olivares /usr/local/bin/olivares
```

Compila con el digest de la imagen Olivares AI Community de esa versión, verificado como en
[Verificar una release](/es/how-to/verify-a-release/). El resultado conserva el usuario no root, el
entrypoint y los puertos de esa imagen, así que el `Dockerfile` no necesita ninguna línea `USER`:

```sh
chmod 0755 olivares
docker build --build-arg COMMUNITY_IMAGE=docker.io/olivaresai/olivares@sha256:<digest> \
  --tag olivares-business-local:X.Y .
```

Mantén esta imagen privada y conserva la licencia comercial y los avisos que acompañan a la
descarga. No pongas tu fichero de licencia ni el token de descarga en el contexto de compilación.
Establece el `image` de tu servicio de Compose en `olivares-business-local:X.Y` y recrea
ese servicio con `docker compose -f deploy/compose/docker-compose.yml up -d --no-deps --force-recreate olivares`. Con Docker
independiente, recrea el contenedor con esta imagen y el mismo volumen y los mismos
argumentos. Conserva el volumen de datos: no uses `down --volumes`.

Comprueba **Ajustes › Edición** tras el reinicio: muestra tu edición con licencia (**Olivares AI Engineer** o **Olivares AI Business**) y **Active on this server**, y la
licencia instalada permanece en el volumen de datos. Los contratos Olivares AI Enterprise usan también esta
compilación comercial; cualquier artefacto específico del contrato sigue las instrucciones de su descarga.

## Retirar una licencia

```sh
sudo olivares license uninstall --data-dir /var/lib/olivares --yes
```

El comando elimina `<data-dir>/license.key` e indica qué ha retirado. Al igual que `install`,
**se niega** mientras pueda ver un override `OLIVARES_LICENSE*`: ese fichero no es lo que está
en vigor, por lo que eliminarlo no cambiaría nada; y tiene el mismo punto ciego: un flag
`--license` pasado a un motor que se ejecuta en otro proceso le resulta invisible. Esta es la
mitad offline del propio `DELETE /v1/console/license` de la consola.

Retirar la licencia **no** desactiva nada de lo que estabas ejecutando. Retira la atestación;
el binario comercial sigue comportándose como tal hasta que vuelvas a cambiarlo.

## Qué *no* contiene esta página

- **Emitir licencias** (`license keygen` / `sign`) es la parte del proveedor del mismo comando.
  No la necesitas como cliente.
- **Qué incluye cada plan** está en las páginas de precios, no aquí.
- **Cómo funciona el modelo** —por qué una suscripción da acceso a artefactos en vez de ser un
  interruptor— se explica en [Open core y licencias](/es/explanation/open-core-and-licensing/).
