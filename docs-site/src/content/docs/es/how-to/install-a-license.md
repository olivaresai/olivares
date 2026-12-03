---
title: Instalar una licencia y pasar a Olivares AI Engineer o Olivares AI Business
description: >-
  Dónde se guarda una licencia adquirida, cómo instalarla sin reiniciar el motor,
  cómo comprobar qué hay instalado y el cambio in-place de Olivares AI Community a Olivares AI Engineer o Olivares AI Business.
  La verificación Ed25519 es offline: ninguna llamada de red establece el derecho.
---

Has comprado un plan y has recibido una licencia. Esta página explica qué hacer con ella:
dónde guardar el fichero, cómo aplicarla a un motor en ejecución, cómo leer qué hay instalado
y, si has comprado un plan Olivares AI Engineer o Olivares AI Business, cómo cambiar el binario de Olivares AI Community por el
comercial sin reinstalar nada.

:::note[La licencia, no el binario, activa las funciones comerciales]
**El build con licencia (Olivares AI Engineer y Olivares AI Business son un solo build) ejecuta una función comercial solo mientras haya instalada una licencia
válida cuyos derechos la incluyan.** Comprueba la licencia offline, en la máquina, en cada uso.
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
| Olivares AI Engineer, autoalojado | un **fichero de licencia** y un **token de descarga** | instala la licencia y cambia al binario con licencia |
| Olivares AI Business (incluidas las instalaciones con contrato de Olivares AI Enterprise), autoalojado | un **fichero de licencia** y un **token de descarga** | instala la licencia y cambia al binario comercial |

La licencia es un único blob firmado. Guárdalo como fichero —`customer.license`, o con
cualquier otro nombre— y conserva el token de descarga del mismo correo: se usan en pasos
distintos y solo se instala la licencia.

## Verificar sin instalar

Lee la credencial desde su archivo para mantenerla fuera de los argumentos del proceso y del
historial del shell:

```sh
olivares license verify --file ./customer.license
```

La verificación informa de las declaraciones firmadas y del estado actual sin instalar ni
modificar la licencia. Para leerla desde la entrada estándar:

```sh
olivares license verify - < ./customer.license
```

## 1 · Instalar la licencia

```sh
sudo olivares license install ./customer.license --data-dir /var/lib/olivares
```

En una instalación deb o rpm, el directorio de datos `/var/lib/olivares` pertenece a la cuenta de servicio `olivares` y ninguna otra cuenta puede leerlo: ejecute los comandos de esta página con `sudo`. Lo que escriben allí pasa a esa cuenta, como los archivos del propio motor. Ejecutados por cualquier otra cuenta, se niegan antes de leer nada y nombran los dos comandos que funcionan. Para ejecutarlos como la cuenta de servicio, dé la licencia por la entrada estándar: `sudo -u olivares olivares license install - --data-dir /var/lib/olivares < ./customer.license`.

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

Un motor en ejecución recoge la nueva licencia in-place. Cualquiera de estas opciones lo
hace:

```sh
sudo systemctl reload olivares                # a package install: its unit signals the engine
kill -HUP "$(pidof olivares)"                 # an engine you started yourself
curl -X POST .../v1/console/runtime/reload    # the API half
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

Una licencia de Olivares AI Business o de Olivares AI Engineer activada en un servidor le concede un arrendamiento de 72 horas. El arrendamiento queda sellado a esa máquina y a ese despliegue. El servidor lo renueva cada 12 horas mientras pueda contactar con el servicio de licencias y conserva su edición hasta que termine el arrendamiento que posee. El servicio de licencias puede finalizar el arrendamiento de inmediato: cuando rechaza una renovación porque este servidor ya no puede mantener el arrendamiento, la edición termina en esa renovación y las horas restantes no cuentan.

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

Un archivo de licencia solo activa las funciones comerciales en el build con licencia y no mueve la instalación a ese build. Una instalación de binario o de contenedor obtiene el build con el token de descarga (más abajo). Una instalación por paquete y la imagen de Olivares AI Server lo obtienen conectando el servidor a la compra. Una instalación conectada tampoco necesita token.

### Conecta este servidor a la compra

```sh
sudo olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
```

Los tres identificadores son los que el portal de clientes muestra para la compra. El comando crea la clave propia del servidor, pide al servicio de licencias que la vincule e imprime una URL de aprobación y la huella de la clave. El propietario de la compra abre la URL en cualquier navegador con sesión iniciada en el portal de clientes, comprueba que muestra la misma huella y aprueba. Después ejecuta el mismo comando otra vez: completa el vínculo. `olivares license connect status` muestra el vínculo. El servidor necesita una ruta al servicio de licencias (`https://licenses.olivares.ai`; `--endpoint` indica otro origen en la primera ejecución). Solo estos comandos hacen la conexión, nunca el arranque. Un cambio de edición sin conexión o en una red aislada es un asunto de Olivares AI Enterprise por contrato.

Con una licencia instalada, el binario comercial está a una descarga de distancia. No se
reinstala nada ni se mueve ningún dato:

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>   # not needed once this installation is connected
olivares upgrade --edition engineer   # con una licencia Engineer; business para una licencia Business
```

`olivares license install` y `olivares license status` muestran el comando exacto para la forma en que se instaló esta instalación, y la vista **Ajustes › Edición** de la consola ofrece el mismo paso como un botón, **Cambiar a Olivares AI Business**, también con una licencia Olivares AI Engineer (Olivares AI Engineer y Olivares AI Business son un solo build): el motor descarga el build, lo verifica, lo sustituye en su sitio y se reinicia con él. El token de descarga está en la página **Downloads** del portal de descargas con licencia ([https://licenses.olivares.ai/portal/downloads](https://licenses.olivares.ai/portal/downloads)), junto a estos comandos, y en tu correo de licencia; pásalo por su nombre, como arriba, para que no aparezca en la lista de procesos. Una instalación conectada (`olivares license connect start`) no necesita token. `--enterprise` es la grafía antigua de la misma ruta. El botón de la consola necesita una de las dos cosas, el token en el entorno del propio motor o esta conexión; sin ninguna de las dos, la vista muestra el comando.

:::caution[Instalaciones por paquete]
En una instalación deb, rpm, apk o AUR el gestor de paquetes es el dueño de `/usr/bin/olivares`, así que este comando se rechaza: termina con código 2 antes de descargar nada. Una instalación deb o rpm toma el paquete con licencia del canal de paquetes con derecho de acceso, cuando la conexión anterior está completa:

1. Como root, pide al servicio de licencias la credencial de descarga del canal y escribe el repositorio: `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares` en Debian y Ubuntu, `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares` en Fedora, RHEL y AlmaLinux. La clave pública del repositorio de paquetes ya debe estar en su sitio (`/etc/apt/keyrings/olivares-package-repository.asc` o `/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository`). La credencial vale 24 horas: ejecuta el comando otra vez antes de una actualización posterior. Sin conexión termina con `not_bound`.
2. Instala el paquete con licencia: `sudo apt-get install olivares-business` (sustituye a `olivares`) o `sudo dnf swap olivares olivares-business`. Un mismo build sirve para una licencia Engineer y una Business. Tu directorio de datos y tu configuración se conservan.

Hasta que el canal sirva tu licencia, añade `--target /usr/bin/olivares --data-dir /var/lib/olivares` al comando de arriba para sustituir ese archivo tú mismo; la base de datos de paquetes dejará de coincidir con él. `--check` sigue mostrando el plan.

En la imagen Olivares AI Server basta con la conexión: su unidad de edición actualiza el canal y cambia el paquete por sí sola.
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

Reinicia el servicio. Con una licencia Olivares AI Business, activa después los módulos:

```sh
olivares enterprise enable <preset>     # starter | regulated | full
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

La imagen pública `docker.io/olivaresai/olivares` es Olivares AI Community. En un contenedor,
`olivares upgrade` instala la versión en el volumen de datos y no en la imagen, así que
recrear el contenedor la vuelve a iniciar. Esto aplica la versión con licencia cuando es más
reciente que la imagen o tiene la misma versión (`--check` indica el cambio como `edition: community -> enterprise`);
construir tú mismo la imagen, como se describe más abajo, es la alternativa. Con la licencia instalada
(sección 2), ejecuta la actualización en el contenedor en ejecución y reinícialo. El token viene
en tu correo de entrega; pásalo por nombre para que no aparezca en la lista de procesos:

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
docker compose exec -e OLIVARES_UPGRADE_TOKEN olivares olivares upgrade --edition business --yes
docker compose restart olivares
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
se ejecuta la imagen. El volumen no guarda copia del binario anterior: para volver al binario de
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
COPY --chmod=0755 olivares /usr/local/bin/olivares
```

Compila con el digest de la imagen Olivares AI Community de esa versión, verificado como en
[Verificar una release](/es/how-to/verify-a-release/). El resultado conserva el usuario no root, el
entrypoint y los puertos de esa imagen, así que el `Dockerfile` no necesita ninguna línea `USER`:

```sh
docker build --build-arg COMMUNITY_IMAGE=docker.io/olivaresai/olivares@sha256:<digest> \
  --tag olivares-business-local:X.Y .
```

Mantén esta imagen privada y conserva la licencia comercial y los avisos que acompañan a la
descarga. No pongas tu fichero de licencia ni el token de descarga en el contexto de compilación.
Establece el `image` de tu servicio de Compose en `olivares-business-local:X.Y` y recrea
ese servicio con `docker compose up -d --no-deps --force-recreate olivares`. Con Docker
independiente, recrea el contenedor con esta imagen y el mismo volumen y los mismos
argumentos. Conserva el volumen de datos: no uses `down --volumes`.

Comprueba **Ajustes › Edición** tras el reinicio: la edición debe indicar **Olivares AI Business** también con una licencia Olivares AI Engineer (un solo build; la licencia, mostrada aparte, indica tu plan), y la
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
- **El ensayo de compra → reembolso** (con fixtures de sandbox, no con una tarjeta real) es
  [Ensayar el ciclo comercial](/how-to/rehearse-commercial-cycle/).
