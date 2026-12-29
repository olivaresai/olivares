---
title: Activar Olivares AI Engineer u Olivares AI Business
description: >-
  Pasa un servidor de Olivares AI Community a Olivares AI Engineer u Olivares AI Business con tu clave de activación,
  desde la consola o desde la línea de comandos, y comprueba que ha funcionado. Qué cambia y qué se queda, qué renueva
  la licencia, cómo actualizar, mover o liberar la licencia y cómo volver a Olivares AI Community. Después, la vía del
  archivo de licencia para los contratos de Olivares AI Enterprise.
---

Tu servidor ejecuta Olivares AI Community y quieres tener en él Olivares AI Engineer u Olivares AI Business. Sigues con
el mismo servidor y con sus datos. Le das tu clave de activación; el servidor instala el build con licencia y se
reinicia con él.

1. Compra un plan en la [página de precios](https://olivares.ai/pricing). La clave de activación (`OAI-…`) llega por
   correo.
2. En la consola, abre **Ajustes › Edición**, pega la clave y elige **Activar y cambiar**. O ejecuta
   `sudo olivares activate` en el servidor.
3. Espera a que la página diga que Olivares AI Engineer u Olivares AI Business está activa en este servidor.

Esta página muestra cada paso y, después, qué cambia, qué renueva la licencia, cómo actualizar y el camino de vuelta.

## Qué has recibido

| Has comprado | Qué recibes | Qué haces con ello |
|---|---|---|
| Olivares AI Community | nada que instalar | ya está en marcha: nada de esta página se aplica |
| Olivares AI Engineer u Olivares AI Business, autoalojado | un correo con tu **clave de activación** (`OAI-…`), el archivo de licencia `olivares-license.key` adjunto y el enlace a tu portal de clientes | [activar con tu clave](#activar-con-tu-clave); el archivo de licencia es para la [vía del archivo de licencia](#la-vía-del-archivo-de-licencia) |
| Olivares AI Business con un contrato de Olivares AI Enterprise | un **archivo de licencia** (`olivares-license.key`) según los términos del contrato | la [vía del archivo de licencia](#la-vía-del-archivo-de-licencia) |

La clave de activación está solo en ese correo y no podemos volver a enviarla. Si la pierdes, abre **Licenses** en tu portal de clientes y elige
**Rotate activation key**: el portal muestra una clave nueva una vez y la anterior deja de funcionar. El servidor en el
que está activa la licencia la conserva, salvo que elijas también **Also release active server**. No pongas nunca la
clave en una línea de comandos ni la guardes en un archivo que no necesites: los comandos siguientes la piden sin eco.

## Activar con tu clave

### Antes de empezar

- El servidor ejecuta la versión 1.0.2<!-- release-fixed --> o una posterior. `olivares version` dice cuál es.
  [Actualiza antes un servidor más antiguo](/es/how-to/install-from-packages/#6-actualizar) o usa la
  [vía del archivo de licencia](#la-vía-del-archivo-de-licencia).
- El servidor llega a `licenses.olivares.ai` por HTTPS. Los paquetes con licencia vienen de la misma dirección.
- Eres administrador del sistema en la consola, o puedes usar `sudo` en el servidor. Basta con una de las dos cosas.
- Ninguna sesión está a mitad de una tarea larga. El servicio se reinicia una vez, y eso detiene el comando que una
  sesión esté ejecutando.

Estos pasos son para un servidor instalado con los paquetes deb o rpm: Debian, Ubuntu, AlmaLinux, Rocky Linux, RHEL,
Fedora y openSUSE Leap. Para Docker, Kubernetes, Olivares AI Server, Alpine, Arch Linux o un binario que instalaste tú,
consulta [Otros tipos de instalación](#otros-tipos-de-instalación).

### Desde la consola

1. Inicia sesión como administrador del sistema y abre **Ajustes › Edición**.
2. Pega la clave en **Activar con tu clave de activación** y elige **Activar y cambiar**. Cuando tu organización exige
   una confirmación de step-up, la consola la pide aquí.

   <img class="light:sl-hidden" src="/console/activation-key-dark.png" alt="La página Edición de un servidor con Olivares AI Community: la clave de activación está pegada en su campo, oculta con puntos, junto al botón Activate and switch.">
   <img class="dark:sl-hidden" src="/console/activation-key-light.png" alt="La página Edición de un servidor con Olivares AI Community: la clave de activación está pegada en su campo, oculta con puntos, junto al botón Activate and switch.">

3. Deja la página abierta. Muestra cada paso mientras el servidor verifica la licencia, instala el paquete y reinicia
   el servicio. La página vuelve a conectarse sola. El primer arranque puede tardar varios minutos mientras el servidor
   prepara su almacén: espéralo y no reinicies el servicio.

   <img class="light:sl-hidden" src="/console/activation-progress-dark.png" alt="La misma página durante el cambio: reiniciando el servicio y reconectando, con una nota que dice que la página sigue cuando el servidor responda.">
   <img class="dark:sl-hidden" src="/console/activation-progress-light.png" alt="La misma página durante el cambio: reiniciando el servicio y reconectando, con una nota que dice que la página sigue cuando el servidor responda.">

4. La página dice qué edición está activa en este servidor y cuándo se renueva la licencia.

   <img class="light:sl-hidden" src="/console/activation-done-dark.png" alt="La página Edición después del cambio: Olivares AI Engineer está activa en este servidor, la licencia es válida y se renueva sola, y la página enumera lo que incluye el plan.">
   <img class="dark:sl-hidden" src="/console/activation-done-light.png" alt="La página Edición después del cambio: Olivares AI Engineer está activa en este servidor, la licencia es válida y se renueva sola, y la página enumera lo que incluye el plan.">

5. Si la página dice además que hay partes de tu plan desactivadas en este servidor, elige **Activar en Ajustes ›
   Módulos**, activa las que quieras y elige **Aplicar**.
   [Módulos que activar](#módulos-que-activar-cuando-añades-la-licencia-después) explica cuándo arranca cada uno.
6. Con Olivares AI Business, elige **Activar funciones incluidas** en la misma página, lee la lista y elige **Aplicar**.
   La página marca después las funciones que necesitan un dato tuyo antes de arrancar, por ejemplo un secreto.

Si la página muestra un comando en lugar del progreso, el servicio `olivares-edition-switch` no está habilitado en ese
servidor. Ejecuta el comando allí. Esta vez no necesita la clave:

```sh
sudo olivares activate
```

### Desde la línea de comandos

En el servidor:

```sh
sudo olivares activate
```

Pega la clave cuando el comando la pida. La clave no aparece en la pantalla. Un cambio que ha funcionado muestra estas líneas:

```text
Activation key:
Contacting https://licenses.olivares.ai...
License verified for Olivares AI Engineer (instance inst_…).
Switching package to olivares-business...
Olivares AI Engineer is active on this server.
```

`olivares-business` es el paquete de las dos ediciones; tu licencia decide cuál ejecuta el servidor. El comando lo
instala en la versión que ejecutas o una más reciente, nunca una anterior.

Para dar la clave sin escribirla, `--key-file <path>` la lee de un archivo y `-` de la entrada estándar. El comando
envía al servicio de licencias el nombre de host, la versión y una huella de la máquina, y verifica la licencia firmada
y la credencial del canal de paquetes que recibe antes de escribir nada.

### Comprobar que ha funcionado

```sh
sudo olivares license status --data-dir /var/lib/olivares
```

Busca estas tres líneas:

```text
"licensed_edition": "engineer",
"renewed_by": "service",
"status": "valid",
```

Bajo `key_activation`, la salida da también el final del arrendamiento en curso y la próxima renovación. **Ajustes ›
Edición** muestra igualmente la edición y la próxima renovación.

### Si el cambio no termina

El código de salida `0` significa que la licencia está puesta en este servidor. Si aún falta pasar al build con
licencia, la salida indica el siguiente paso. Un cambio que falla termina con otro código de salida y dice el motivo;
la licencia sigue puesta, y `sudo olivares activate` no necesita la clave la próxima vez.

Tras estas dos respuestas el servidor queda como estaba:

| El comando dice | Código de salida | Qué hacer |
|---|---|---|
| `The license service refused the key (invalid_key)` | `2` | Copia otra vez la clave entera del correo, con `OAI-` incluido. Si alguien la rotó, usa la nueva de tu portal de cliente. |
| `Could not reach https://licenses.olivares.ai` | `6` | Permite que el servidor llegue a esa dirección por HTTPS y vuelve a ejecutar el comando. |

Si la licencia ya está activa en otro servidor, `activate` no cambia nada y lo dice: libérala allí o muévela aquí con
`--transfer` ([Mover la licencia a otro servidor](#mover-la-licencia-a-otro-servidor)).

## Qué cambia y qué se queda

| | Después del cambio |
|---|---|
| Personas, roles e inicios de sesión | Se quedan. Nadie tiene que volver a iniciar sesión. |
| Sesiones | Siguen en la lista con sus mensajes. Una sesión que estaba trabajando detiene su comando; envíale un mensaje para seguir. |
| Carpetas, archivos, proveedores y ajustes | Se quedan. El directorio de datos sigue siendo `/var/lib/olivares`, y la configuración `/etc/olivares/olivares.env`. |
| Capacidades | Olivares AI Engineer añade, entre otras, la cabina, el mapa de acceso, las barreras de protección, las skills, el conocimiento, los servidores MCP gestionados, el uso y los límites y los webhooks. Olivares AI Business suma a lo anterior los directorios y el inicio de sesión único, los departamentos, el cumplimiento y los informes, y el despliegue en flota. La [página de precios](https://olivares.ai/pricing) tiene la lista completa. |
| El programa | El paquete `olivares-business` ocupa el lugar de `olivares`. El comando y el servicio se siguen llamando `olivares`. |
| Actualizaciones | Llegan por el canal de paquetes con licencia, con el mismo gestor de paquetes. |
| Antes del cambio | El servidor guarda una copia de su base de datos SQLite en `/var/lib/olivares/backups/pre-upgrade/`. |

:::note[La licencia, no el binario, activa las funciones comerciales]
**El build con licencia (Olivares AI Engineer y Olivares AI Business son un solo build) ejecuta una función comercial solo mientras haya instalada una licencia
válida cuyos derechos la incluyan.** Verifica la firma de la licencia localmente en la máquina; los servidores de autoservicio con Olivares AI Engineer y Olivares AI Business renuevan además su activación temporal de 72 horas con `licenses.olivares.ai` aproximadamente cada 12 horas y cuando arranca el motor ([Qué renueva la licencia](#qué-renueva-la-licencia)), y `olivares activate`, `olivares deactivate`, `olivares upgrade`, `apt-refresh` y `dnf-refresh` también contactan el servicio cuando los ejecutas. Para usar capacidades de pago sin llamadas salientes a Olivares AI, utiliza una licencia por contrato offline de Olivares AI Enterprise.
Sin licencia, o con una caducada o revocada, el trabajo nuevo de esa función responde
`403 edition_required`; leer, verificar y exportar tus datos sigue funcionando, y ninguna
licencia limita las cuentas de usuario: los usuarios autoalojados son ilimitados en todos los
niveles. El binario Olivares AI Community nunca lee una licencia para activar o desactivar nada.

**Una licencia vigente permite acceder a los artefactos comerciales.** La instalación offline (`olivares upgrade --bundle`) requiere el binario Olivares AI Enterprise. Olivares AI Enterprise instala un bundle Olivares AI Community firmado sin licencia; un bundle comercial necesita una licencia vigente, verificada offline. Olivares AI Community, Olivares AI Engineer y Olivares AI Business admiten `--bundle --check` sin leer una licencia ni instalar el bundle.
:::

Si ha convertido un almacén SQLite creado inicialmente en Olivares AI Community, consulte [Canales, Bandeja de entrada y Traspasos tras convertir desde Community](#canales-bandeja-de-entrada-y-traspasos-tras-convertir-desde-community), que trata de los dos archivos locales de claves.

## Módulos que activar cuando añades la licencia después

Un servidor activa por sí mismo los módulos de su edición: en su primer arranque si la licencia ya está y, en un servidor
instalado primero sin ella, como uno de Olivares AI Community que activas después, cuando recibe la licencia, con
`olivares activate`, una recarga o un reinicio. Lo hace una vez por edición y solo añade módulos. Un módulo que
desactives después sigue desactivado tras los reinicios y las renovaciones.

Alguno puede seguir desactivado: un servidor que ya tenía su licencia con 1.0.5<!-- release-fixed --> o anterior conserva la
selección que hubiera cambiado un administrador, y `eventing` (webhooks; Canales, Bandeja de entrada y Traspasos también lo
necesitan) espera al siguiente arranque si hay una sesión en marcha. Mientras un módulo está desactivado, la consola no
muestra sus páginas.

Inicia sesión con la CLI en el servidor como administrador y lista los módulos; `off` en `RUNNING` marca los que están
desactivados:

```sh
olivares login
olivares modules ls
```

Activa los que quieras, un nombre cada vez. Para estos cuatro:

```sh
olivares modules on capabilities
olivares modules on claude-policy
olivares modules on skills
olivares modules on eventing
```

En la consola, abre **Ajustes › Módulos**, actívalos juntos y aplica el cambio una sola vez.

Activa `eventing` el último. Si no hay ninguna sesión en marcha, el servidor se reinicia entonces una vez por sí mismo. Si
hay una sesión en marcha, no se detiene nada: el cambio queda guardado, el comando termina con un error que lo dice y
`eventing` arranca la próxima vez que arranque el servidor. Las sesiones reciben los paquetes de Skills solo después de un
arranque con `skills` activado: si `eventing` ya estaba activado, reinicia tú el servicio cuando no haya ninguna sesión en
marcha.

## Qué renueva la licencia

Un servidor activado con su clave tiene un arrendamiento de 72 horas, sellado a esa máquina y a ese despliegue. El
propio servidor lo renueva con el servicio de licencias aproximadamente cada 12 horas y cuando arranca el motor (un
arranque consulta el servicio de licencias como máximo una vez cada 15 minutos). Cada renovación renueva también la
credencial del canal de paquetes y reescribe los archivos del canal en `/etc/apt`, `/etc/yum.repos.d` o `/etc/zypp`.
Así llega al servidor una suscripción renovada.

No hay nada que hacer. Nunca tienes que instalar un archivo de licencia nuevo, reinstalar, reiniciar el motor por la
licencia, ejecutar `license connect apt-refresh` o `dnf-refresh` ni borrar los archivos del canal que escribió
`olivares activate`: esos archivos dicen que los elimina `olivares deactivate`, y el gestor de paquetes los necesita
para las actualizaciones de pago.

Mientras no se puede contactar con el servicio de licencias, el servidor conserva su edición hasta que termina el
arrendamiento que tiene, y lo sigue intentando. Cuando el servicio rechaza una renovación porque este servidor ya no
puede tener la licencia, la edición termina en esa renovación y las horas restantes no cuentan; los datos guardados
siguen siendo legibles. [Comprobar qué hay instalado](#2--comprobar-qué-hay-instalado) recoge lo que dicen entonces `status` y
**Ajustes › Edición**.

## Actualizar a una versión posterior

Una instalación deb o rpm recibe las actualizaciones de pago con su gestor de paquetes, desde el canal con licencia que
configuró `olivares activate` y que el servidor mantiene renovado, igual que recibe las del propio sistema operativo:

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares-business
```

```sh
sudo dnf upgrade 'olivares*'
```

```sh
sudo zypper --non-interactive update olivares-business
```

La primera línea es para Debian y Ubuntu, la segunda para AlmaLinux, Rocky Linux, RHEL y Fedora, la tercera para
openSUSE Leap. El patrón de la segunda línea abarca `olivares-business` y, en un servidor con la política SELinux
targeted, `olivares-selinux`. La actualización reinicia en la nueva versión un servicio que estaba en marcha, tras una
instantánea previa a la migración, y deja parado uno que estaba parado; `systemctl status olivares` muestra el
reinicio. `olivares upgrade` se niega en una instalación por paquete (código 2): `/usr/bin/olivares` pertenece al
gestor de paquetes. En una instalación de binario o de contenedor, `olivares upgrade --edition business` instala la
actualización, con la credencial propia de la activación y sin token de descarga.

Tal como viene el sistema, ninguna actualización se instala sola, tampoco una de seguridad. Para activarlo, consulta
[Actualizaciones automáticas](/es/how-to/install-from-packages/#actualizaciones-automáticas).

El canal de paquetes con licencia conserva la versión actual y la anterior. La anterior se retira cuando ya no debe
ofrecerse. Para volver a ella, usa la línea de tu sistema, en el mismo orden que arriba:

```sh
sudo apt-get install --allow-downgrades olivares-business=<previous-version>
```

```sh
sudo dnf downgrade olivares-business-<previous-version>
```

```sh
sudo zypper install --oldpackage olivares-business=<previous-version>
```

La versión anterior no arranca con una base de datos que otra posterior ya ha migrado. Cuando esté instalada, restaura la
copia de antes de la actualización, como explica [Revertir](/es/how-to/upgrade-and-rollback/#revertir). Estos pasos
no son para Olivares AI Server, que tiene su propio procedimiento de recuperación.

## Mover la licencia a otro servidor

Una licencia está activa en un solo servidor a la vez.

1. En el servidor que la tiene, libérala. El comando pide la clave de activación:

   ```sh
   sudo olivares deactivate
   ```

   Libera la licencia en el servicio de licencias sin contar como transferencia, y solo cuando el servicio confirma la
   liberación elimina la licencia, la credencial del canal de paquetes, el estado de activación y los archivos del canal
   de este servidor. El paquete `olivares-business` sigue instalado y el servidor sigue en marcha con las funciones de
   Olivares AI Community; todos los registros guardados siguen siendo legibles, exportables y eliminables.
2. En el servidor nuevo, [activa con tu clave](#activar-con-tu-clave).

Si el servidor anterior ya no existe o no puede contactar con el servicio de licencias, mueve la licencia desde el
servidor nuevo:

```sh
sudo olivares activate --transfer
```

Una licencia se puede mover así como máximo 3 veces en 30 días. El servidor anterior deja de usar la edición de pago en
su siguiente arranque o renovación que llegue al servicio de licencias, y como muy tarde cuando termina su
arrendamiento, 72 horas después de su última renovación. En la consola, el mismo rechazo ofrece **Transferir a este
servidor**. Si se alcanza el límite, libera la licencia en el servidor que la tiene con `sudo olivares deactivate`, o
escribe a soporte.

Tanto los servidores activados con clave (`olivares activate`) como los conectados por la vía del archivo de licencia
(`license connect start`) pueden liberarse en tu portal de clientes: **Licenses** muestra cada servidor que mantiene la
licencia y ofrece **Release this server** (para un propietario o administrador; liberar un servidor activado con clave
requiere haber iniciado sesión hace menos de 10 minutos). Una liberación en el portal no cuenta contra el límite de
`--transfer` de 3 traslados en 30 días.

## Volver a Olivares AI Community

En el servidor, en este orden. No se borra ningún dato.

1. Libera la licencia. El comando pide la clave de activación:

   ```sh
   sudo olivares deactivate
   ```

2. Con Olivares AI Business, desactiva los complementos que activaste tú, también los de **Activar funciones
   incluidas**. Olivares AI Community no arranca mientras alguno esté activo. Este comando no necesita licencia:

   ```sh
   sudo olivares enterprise disable full --data-dir /var/lib/olivares --yes
   ```

3. Instala el paquete de Olivares AI Community en la misma versión, desde el repositorio público de paquetes desde el
   que se instaló el servidor. El gestor de paquetes dice que elimina `olivares-business` e instala `olivares`: ese es
   el intercambio, así que confírmalo. Después, `olivares version` dice `Community`.

   En Debian y Ubuntu:

   ```sh
   sudo apt-get install olivares="$(dpkg-query -W -f='${Version}' olivares-business)" && sudo systemctl enable --now olivares
   ```

   En AlmaLinux, Rocky Linux, RHEL y Fedora:

   ```sh
   sudo dnf swap olivares-business "olivares = $(rpm -q --qf '%{VERSION}' olivares-business)" && sudo systemctl enable --now olivares
   ```

   En openSUSE Leap:

   ```sh
   sudo zypper install --force-resolution "olivares=$(rpm -q --qf '%{VERSION}' olivares-business)" && sudo systemctl enable --now olivares
   ```

En un servidor openSUSE Leap que se instaló desde los archivos de la versión y no tiene el repositorio
público, elimina el paquete de pago con `sudo zypper remove olivares-business` e instala el `.rpm` verificado de
`olivares` en la misma versión ([Instalar desde paquetes](/es/how-to/install-from-packages/)). El directorio de datos y
la configuración se conservan. En openSUSE Leap, `zypper` guarda primero un `/etc/olivares/olivares.env` que hayas
cambiado como `/etc/olivares/olivares.env.rpmsave`, y el paquete `olivares` lo devuelve a su sitio; si después sigue ahí,
copia tus ajustes desde él. Para volver a activar más adelante, ejecuta `sudo olivares activate`, que vuelve a activar
los complementos predeterminados de la licencia.

`sudo olivares deactivate` (arriba) — o `sudo olivares license uninstall --data-dir /var/lib/olivares --yes` en la vía
del archivo de licencia — es el camino de vuelta: el servidor sigue en marcha con las funciones de Olivares AI
Community, y las rutas de pago responden `403 edition_required` a cada alta o cambio mientras tus datos siguen donde
están. Ambos comandos desactivan automáticamente los complementos que activó la licencia (`licensed-defaults`) y
registran la liberación en el registro de auditoría en el siguiente arranque. Si `/etc/olivares/olivares.env` define
`OLIVARES_LICENSE` o `OLIVARES_LICENSE_PATH`, `olivares license uninstall` se niega hasta que elimines esa línea.

Mientras el servidor siga ejecutando la compilación con licencia, una página de la edición de pago que guarda datos se
abre en su propia dirección: nombra la edición, muestra lo guardado y te deja borrarlo. Una página que solo calcula su
respuesta, como el mapa de acceso, muestra únicamente el nombre de su edición.

Cualquier complemento que hayas activado, promovido o configurado a mano sigue activo, y el paquete de Olivares AI
Community se niega a arrancar mientras alguno esté configurado, para que nadie crea que está en vigor una protección que
no lo está. El rechazo nombra cada complemento, dónde está definido (el entorno, `/etc/olivares/olivares.env` o el
manifiesto de activación) y el comando exacto `sudo olivares enterprise disable <add-on> --data-dir /var/lib/olivares --yes`
para desactivarlo (o `sudo olivares enterprise disable full --data-dir /var/lib/olivares --yes` para desactivar los
cinco paquetes de autoservicio, incluidos los complementos de autoservicio activados a mano, sin afectar a los del
paquete Enterprise). Ese comando no necesita licencia, conserva la configuración preparada y termina en segundos sin
detener el servicio ni arrancar un motor; si se interrumpe a mitad de la escritura, el manifiesto sigue siendo legible
para el servicio. El binario de Olivares AI Community también tiene `olivares enterprise disable`, así que un complemento que siga activo
tras el cambio de paquete se desactiva con el binario que el servidor tiene entonces. Allí acepta las claves de
complemento que nombra el rechazo, o `full`, que desactiva todos los complementos del manifiesto de activación, incluidos
los del paquete Enterprise; no acepta nombres de preset ni de paquete (un nombre que no está activo se informa como
`not on`) y nunca activa nada.

En Olivares AI Server, `sudo systemctl start olivares-edition.service` realiza el cambio de vuelta una vez retirada la
licencia y se niega antes de sustituir `olivares-business` si `/etc/olivares/olivares.env` todavía define una variable
de licencia, si sigue activo algún complemento activado a mano o si el repositorio público solo ofrece una versión
anterior de Community.

## Desinstalar

Libera primero la licencia (`sudo olivares deactivate`, o
`sudo olivares license uninstall --data-dir /var/lib/olivares --yes` en la vía del archivo de licencia, eliminando antes
`OLIVARES_LICENSE` o `OLIVARES_LICENSE_PATH` de `/etc/olivares/olivares.env` si está definido), para que otro servidor
pueda tomarla sin transferencia y los complementos que activó la licencia se desactiven automáticamente. Si activaste
algún complemento a mano, desactívalo con `sudo olivares enterprise disable <add-on> --data-dir /var/lib/olivares --yes`
(termina en segundos) para que el paquete de Olivares AI Community arranque sobre los datos conservados si lo instalas
más adelante. Después elimina el paquete: `sudo apt-get remove olivares-business` en Debian y Ubuntu,
`sudo dnf remove olivares-business` en AlmaLinux, Rocky Linux, RHEL y Fedora, `sudo zypper remove olivares-business` en
openSUSE Leap. Igual que con Olivares AI Community, eliminar el paquete conserva `/var/lib/olivares`, su configuración,
el registro de auditoría y las claves, y detiene y deshabilita el servicio; [Desinstalar o migrar sin adivinar
rutas](/es/how-to/install-from-packages/#7-desinstalar-o-migrar-sin-adivinar-rutas) los borra cuando esa es la intención;
en los sistemas rpm (incluido openSUSE Leap), un archivo de configuración que hayas cambiado se conserva como
`/etc/olivares/olivares.env.rpmsave`. Si vuelves a instalar el paquete más adelante, este devuelve ese archivo a su sitio
y habilita y arranca el servicio sobre los datos conservados, como en una primera instalación. En Debian y
Ubuntu, un servicio que habías deshabilitado sigue deshabilitado, y parado si no estaba en marcha, hasta que purgues el
paquete; en los sistemas rpm, la eliminación pone fin a esa elección, como con cualquier paquete.

## Otros tipos de instalación

La clave y la licencia son las mismas en todas partes. Lo que cambia es cómo llega el build con licencia al servidor.

- **Paquetes de Alpine (apk) y Arch Linux**: ninguno tiene paquete con licencia. `sudo olivares activate` guarda la
  licencia y se detiene con `No supported package manager (apt, dnf, zypper) detected.`, y `olivares upgrade` se
  niega con o sin `--target` (código de salida 2) mientras el paquete `olivares` sea dueño de `/usr/bin/olivares`. El
  archivo binario con licencia para Linux (`olivares_<version>_linux_<arch>.tar.gz`) contiene solo el binario `olivares`
  y los archivos de licencia y documentación (no incluye `scripts/install-service.sh`). Elimina el paquete y ejecuta el
  binario con licencia en una ruta que no pertenezca a ningún paquete, mediante un servicio del sistema que se ejecute
  como `olivares:olivares` para que pueda abrir el directorio de datos conservado (`/var/lib/olivares`, modo `0750`,
  propietario `olivares:olivares`, con todos los datos, claves y archivos de licencia dentro pertenecientes a
  `olivares:olivares`) y la configuración (`/etc/olivares/olivares.env`, modo `0640`, propietario `root:olivares`):
  1. Prepara y elimina el paquete:
     - **Alpine** (como root, o con `sudo` donde esté instalado): `apk del olivares` también purga las dependencias de
       ejecución instaladas solo para `olivares`, así que márcalas primero como instaladas explícitamente y luego
       elimina el paquete: `apk add git passt bubblewrap nodejs && apk del olivares`. Esto detiene el servicio, lo quita
       del nivel `default` y borra `/usr/bin/olivares`, `/etc/init.d/olivares` y `/usr/lib/olivares/openrc-load-env.sh`.
     - **Arch Linux**: guarda una copia adaptada de la unidad systemd endurecida del paquete antes de eliminar
       `olivares` (`pacman -R` conserva `git`, `passt` y `bubblewrap`):
       `sudo sed 's|/usr/bin/olivares|/usr/local/bin/olivares|g' /usr/lib/systemd/system/olivares.service | sudo tee /etc/olivares/olivares.service.licensed >/dev/null && sudo pacman -R olivares`.
       Esto detiene y deshabilita `olivares.service` y borra `/usr/bin/olivares` y
       `/usr/lib/systemd/system/olivares.service`.
     Ambos conservan `/var/lib/olivares` (`0750`, `olivares:olivares`), `/etc/olivares/olivares.env` (`0640`,
     `root:olivares`), `/var/lib/olivares/install-manifest.json` (`0640`, `root:olivares`), la cuenta de servicio
     `olivares` y (en Alpine) `/var/log/olivares.log` (`0640`, `olivares:olivares`).
  2. Descarga el archivo binario con licencia para Linux (`olivares_<version>_linux_<arch>.tar.gz`) desde la página
     **Downloads** de tu portal de clientes, descomprímelo e instala el binario `olivares` en `/usr/local/bin/olivares`
     (`0755`, `root:root`): `sudo install -m 0755 -o root -g root olivares /usr/local/bin/olivares` (como root en
     Alpine).
  3. Vuelve a crear el servicio del sistema ejecutándose como `olivares:olivares` y actualiza
     `/var/lib/olivares/install-manifest.json` (manteniendo modo `0640` y propietario `root:olivares` para que
     `olivares doctor` reconozca las nuevas rutas):
     - **Alpine (OpenRC)**: escribe `/etc/init.d/olivares` (`0755`, `root:root`):

       ```sh
       #!/sbin/openrc-run
       name="Olivares AI"
       description="Olivares AI server"
       olivares_config="/etc/olivares/olivares.env"
       command="/usr/local/bin/olivares"
       command_args_base="serve --data-dir=/var/lib/olivares --listen=:8443 --grpc-listen=:8444 --checkpoint-interval=1h"
       command_args="$command_args_base"
       command_user="olivares:olivares"
       command_background=true
       pidfile="/run/olivares.pid"
       output_log="/var/log/olivares.log"
       error_log="/var/log/olivares.log"

       depend() {
         use net
         after firewall
       }

       start_pre() {
         command_args="$command_args_base"
         olivares_extra_args=
         if [ -r "$olivares_config" ]; then
           while IFS= read -r line || [ -n "$line" ]; do
             case "$line" in
               ""|"#"*) continue ;;
               *=*)
                 key=${line%%=*}
                 val=${line#*=}
                 case "$key" in ""|*[!A-Za-z0-9_]*|[0-9]*) return 1 ;; esac
                 case "$val" in
                   \"*\") val=${val#\"}; val=${val%\"} ;;
                   \'*\') val=${val#\'}; val=${val%\'} ;;
                 esac
                 if [ "$key" = OLIVARES_EXTRA_ARGS ]; then
                   olivares_extra_args=$val
                 else
                   export "${key}=${val}" || return 1
                 fi
                 ;;
               *) return 1 ;;
             esac
           done <"$olivares_config"
         fi
         set -f
         command_args="$command_args_base $olivares_extra_args"
         set +f
         checkpath -d -m 0700 -o "$command_user" /run/olivares || return 1
         checkpath -f -m 0640 -o "$command_user" /var/log/olivares.log || return 1
         export RUNTIME_DIRECTORY=/run/olivares
         return 0
       }
       ```

       Luego ajusta permisos y actualiza el manifiesto de instalación (como root):
       `chmod 0755 /etc/init.d/olivares && tmp=$(mktemp) && sed 's|/usr/bin/olivares|/usr/local/bin/olivares|g' /var/lib/olivares/install-manifest.json > "$tmp" && install -m 0640 -o root -g olivares "$tmp" /var/lib/olivares/install-manifest.json && rm -f "$tmp"`.
     - **Arch Linux (systemd)**: instala la unidad guardada (que conserva `User=olivares`, `Group=olivares` y todo el
       endurecimiento de systemd), actualiza el manifiesto de instalación y recarga systemd:

       ```sh
       sudo install -m 0644 -o root -g root /etc/olivares/olivares.service.licensed /etc/systemd/system/olivares.service && sudo rm -f /etc/olivares/olivares.service.licensed
       tmp=$(mktemp) && sudo sed -e 's|/usr/bin/olivares|/usr/local/bin/olivares|g' -e 's|/usr/lib/systemd/system/olivares.service|/etc/systemd/system/olivares.service|g' /var/lib/olivares/install-manifest.json > "$tmp" && sudo install -m 0640 -o root -g olivares "$tmp" /var/lib/olivares/install-manifest.json && rm -f "$tmp"
       sudo systemctl daemon-reload
       ```

       Si ya eliminaste `olivares` antes de guardar la unidad en Arch Linux, extrae `scripts/install-service.sh` y
       `packaging/service/` del archivo verificado de Olivares AI Community para Linux
       (`olivares_<version>_linux_amd64.tar.gz` en GitHub Releases, verificado contra `checksums.txt`) y ejecuta
       `sudo scripts/install-service.sh --system --binary /usr/local/bin/olivares`.
  4. Si este servidor aún no está activado, ejecuta
     `sudo /usr/local/bin/olivares activate --data-dir /var/lib/olivares` (como root en Alpine sin `sudo`). Pasar
     `--data-dir /var/lib/olivares` reutiliza el directorio conservado y asigna a `olivares:olivares` los archivos de
     licencia que escribe.
  5. Habilita al arranque e inicia el servicio: `rc-update add olivares default && rc-service olivares start` en Alpine
     (como root o con `sudo`; `rc-update add` es necesario porque `apk del olivares` quitó `olivares` del nivel
     `default`), o `sudo systemctl enable --now olivares` en Arch Linux. El servicio ejecuta `/usr/local/bin/olivares`
     como `olivares:olivares` y arranca automáticamente tras un reinicio.
- **Un binario que instalaste tú** (`install.sh`): descarga el build con licencia, verifica su firma y lo sustituye en
  su sitio; después reinicia el servicio (`sudo systemctl restart olivares`).
- **Docker y Compose**: ejecútalo en el contenedor
  (`docker compose -f deploy/compose/docker-compose.yml exec olivares olivares activate`, o
  `docker exec -it olivares olivares activate`). No hace falta reiniciar el contenedor: el comando reinicia
  automáticamente el servidor dentro del contenedor con el build con licencia (si no hay ningún proceso de servidor en
  ejecución, arrancará con el build con licencia en el próximo inicio). La versión se guarda en el volumen de datos,
  como explica [Docker y Compose](#docker-y-compose).
- **Kubernetes**, con el chart de Helm de Olivares AI Business: no ejecutes `olivares activate`. Pon la clave en un Secret
  e indícalo en `license.activationKeySecret`. El servidor se activa en su primer arranque, como muestra
  [Primeros pasos en Kubernetes](/es/tutorials/getting-started/kubernetes/).
- **Olivares AI Server**: renueva el canal de paquetes con licencia e inicia `olivares-edition.service`, que instala
  `olivares-business`. Termina con `Olivares AI Business is active on this Olivares AI Server.` (o Engineer). Si el
  canal aún no ofrece el paquete, dice que el servidor sigue con Olivares AI Community, por qué, y cuál es el siguiente
  comando; la licencia ya está puesta y el servidor lo vuelve a intentar cada seis horas.

## La vía del archivo de licencia

Usa esta vía con una licencia por contrato de Olivares AI Enterprise y con un servidor instalado antes de 1.0.2<!-- release-fixed -->, que no
tiene `olivares activate`. Instala el archivo de licencia, conecta el servidor a la compra con tres identificadores del
portal de clientes y la aprobación del propietario de la compra, y después cambia el build. La licencia es un único blob
firmado adjunto a tu correo de licencia como `olivares-license.key`. Guárdala en tu servidor, en el directorio donde
ejecutes los comandos siguientes, como `olivares-license.key`; el token de descarga para los cambios de binario o
Docker aparece en la página **Downloads** de tu portal de clientes (no en el correo), y solo se instala el archivo de
licencia.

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

### Aplicarla a un motor en ejecución

Un motor en ejecución recoge la nueva licencia in-place. Usa el comando de tu método de instalación (paquete systemd, paquete Alpine OpenRC, binario iniciado por ti o API):

```sh
sudo systemctl kill --signal=HUP olivares
sudo rc-service olivares restart
kill -HUP "$(pidof olivares)"
curl -X POST .../v1/console/runtime/reload
```

…o el propio control de recarga de la consola. El comando de Alpine reinicia el servicio; los demás recargan la licencia
in-place.

En un servidor que ya ejecuta la compilación con licencia, la recarga también activa los módulos de tu edición. Para
`eventing`, el servidor se reinicia una vez por sí mismo cuando no hay ninguna sesión en marcha; si hay una, no se detiene
nada: los demás módulos se activan ya y `eventing` arranca la próxima vez que arranque el servidor. Reiniciar el servicio
también los activa: consulta
[Módulos que activar cuando añades la licencia después](#módulos-que-activar-cuando-añades-la-licencia-después).

### Dónde busca el motor, en orden

Si ya inyectas la licencia de otra forma, ten en cuenta qué fuente tiene prioridad. El motor las
resuelve en este orden, de mayor a menor prioridad:

1. `--license <path>` en el comando que arranca el motor
2. `<data-dir>/license.key` en un servidor activado con su clave (`olivares activate`), que renueva
   ese fichero él mismo
3. `OLIVARES_LICENSE_PATH=<path>`
4. `OLIVARES_LICENSE=<blob>` — la licencia incluida directamente en el entorno
5. `<data-dir>/license.key` en cualquier otro servidor — lo que escribe `license install`

Solo `--license` tiene prioridad sobre una activación. `olivares activate` pregunta al servidor en
marcha qué licencia usa. Si su servicio arranca con `--license`, la activación queda guardada pero no
se usa: el comando lo dice, nombra ese fichero de licencia y termina con el código de salida 7. Quita
`--license` del comando que arranca el servidor y reinícialo. No necesitas la clave otra vez.

`license install` **se niega** cuando puede ver que un override tiene prioridad sobre el fichero
que va a escribir: instalar por debajo de uno dejaría un fichero que el motor nunca lee, y
verías una salida 0 sin ningún cambio. Indica qué override ha encontrado, y `--force` deja
preparado el fichero de todos modos; el caso legítimo es un override que estás a punto de
retirar.

:::caution[Qué puede y qué no puede ver esa negativa]
Lee `OLIVARES_LICENSE_PATH` y `OLIVARES_LICENSE` **del entorno de su propio proceso**. No puede ver
un flag `--license` proporcionado a un motor que ya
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

Una licencia de Olivares AI Business o de Olivares AI Engineer activada en un servidor le concede un arrendamiento de 72 horas. El arrendamiento queda sellado a esa máquina y a ese despliegue. El servidor lo renueva aproximadamente cada 12 horas y cuando arranca el motor, mientras pueda contactar con el servicio de licencias ([Qué renueva la licencia](#qué-renueva-la-licencia)), y conserva su edición hasta que termine el arrendamiento que posee. El servicio de licencias puede finalizar el arrendamiento de inmediato: cuando rechaza una renovación porque este servidor ya no puede mantener el arrendamiento, la edición termina en esa renovación y las horas restantes no cuentan. Solo un servidor puede mantener una licencia a la vez, y lo que ocurre al liberarla depende de cómo se activó:

- **Activado con clave de activación (`olivares activate`)**: liberarlo desde el servidor (`sudo olivares deactivate`) o desde el portal de clientes desactiva ese servidor de inmediato. Otro servidor puede activar la clave al instante, sin espera. El servidor anterior detiene las capacidades de pago en su próxima renovación o arranque que contacte con el servicio de licencias, o cuando venza su arrendamiento de 72 horas si permanece sin conexión.
- **Conectado por la vía del archivo de licencia (`license connect start`)**: liberarlo desde un servidor accesible libera la custodia de su arrendamiento al instante. Liberarlo en el portal de clientes elimina el vínculo y marca el arrendamiento de instancia activo como liberado sin acortarlo: otro servidor puede vincularse de inmediato, y un servidor activado con `olivares activate` puede activarse al instante, mientras que el arrendamiento de instancia de un nuevo servidor por archivo de licencia espera a que venza el arrendamiento de 72 horas restante del servidor anterior. Recuperar una clave perdida (`connect recover`) sustituye la época de vínculo con aprobación del propietario, y cualquier arrendamiento activo del vínculo anterior sigue bloqueando un vínculo distinto hasta que venza.

Cuando ocurre algún problema con el arrendamiento, `status` y **Ajustes › Edición** muestran una de estas frases. `status` también indica el estado en su campo `renewal`.

- `license renewal failed: N hours left; connect this server to renew` (estado `failing`). Falló una renovación. El arrendamiento sigue activo durante las horas indicadas.
- `license renewal refused by the license service: <reason>; N hours left` (estado `refused`). El servicio de licencias respondió y rechazó la renovación. El motivo es uno de `this server is no longer the one this license is activated on`, `the license no longer covers this server` o `another server holds the lease of this license`. `; N hours left` cierra la frase solo mientras siga activo un arrendamiento. Un rechazo que haya puesto fin al arrendamiento no muestra horas. Un rechazo con un motivo que no esté en esta lista no muestra motivo: `license renewal refused by the license service`, añadiendo `; N hours left` mientras siga activo un arrendamiento. El rechazo `another server holds the lease of this license` no finaliza un arrendamiento en curso. Los demás rechazos pueden finalizarlo en el acto.
- `license not renewed: connect this server to renew` (estado `not_renewed`). El arrendamiento terminó sin renovarse.

Cuando no hay ningún arrendamiento activo, las páginas y rutas de pago rechazan las solicitudes. Responden `license_renewal_refused` cuando el servicio de licencias rechazó la renovación y `license_not_renewed` en los demás casos. Permanecen bloqueadas hasta que una renovación tenga éxito.

`status` también indica cómo llega el siguiente periodo pagado a este servidor, en su campo `renewed_by` y en la frase de `renewal_note`. **Ajustes › Edición** muestra lo mismo como **Renovación**.

- `service`: este servidor renueva la licencia por sí mismo ante el servicio de licencias. Una suscripción renovada le llega sin archivo nuevo, sin reinstalar y sin reiniciar. No hay que hacer nada.
- `file`: nada en este servidor renueva la licencia. No se conecta al servicio de licencias, o la licencia proviene de un override externo al directorio de datos. El archivo instalado termina en su fecha **Caduca**. El correo de renovación de una licencia comprada en línea no trae ningún archivo: [activa este servidor con tu clave](#activar-con-tu-clave) antes de esa fecha y renovará la licencia por sí mismo. Con un contrato, cada nuevo periodo es un nuevo archivo de licencia; instálalo antes de esa fecha. Desde 30 días antes, todos los administradores ven un aviso al respecto.

## 3 · Community → Business, in-place

Con una clave de activación, [activa con tu clave](#activar-con-tu-clave): `olivares activate` y **Ajustes › Edición** hacen
por ti todos los pasos de esta sección. Lo que sigue es la vía del archivo de licencia.

Instalar una licencia Olivares AI Engineer, Olivares AI Business o Olivares AI Enterprise válida en una compilación Olivares AI Community no
detiene esa compilación. El cockpit de sesiones y las demás páginas comerciales solo
aparecen después de que cambies esta instalación al build con licencia: el cockpit necesita Olivares AI Engineer y las páginas de Olivares AI Business necesitan Olivares AI Business. La vista **Ajustes › Edición**
de la consola nombra la licencia instalada por separado de la compilación. **Caduca** es el
plazo de pago; **Periodo provisional hasta**, cuando se muestra, es el arrendamiento provisional de la
instancia, que es independiente. ¿Ejecutas en Docker? Ve a
[Docker y Compose](#docker-y-compose) más abajo.

:::note[Olivares AI Business y el canal de artefactos comerciales]
Las opciones `--edition engineer`, `--edition business` y `--enterprise` seleccionan el canal de artefactos comerciales. La licencia instalada determina qué capacidades ofrece el binario con licencia.
Las tres ediciones son Olivares AI Community, Olivares AI Engineer y Olivares AI Business. Con Olivares AI Enterprise, la empresa acuerda por contrato las capacidades y el servicio que necesita además de lo que incluye Olivares AI Business.
Olivares AI Business incluye Regulated Operations,
AI Runtime Security, Compliance Packs e Identity & Scale en una suscripción.
Cada familia se puede activar o desactivar; ninguna se vende por separado, y una licencia Olivares AI Engineer no las activa.
:::

Un archivo de licencia solo activa las funciones comerciales en el build con licencia y no mueve la instalación a ese build. Todo servidor Engineer o Business se conecta a la compra (más abajo). En un contenedor, `olivares activate` hace ambas cosas: consulta [Docker y Compose](#docker-y-compose). Una instalación de binario cambia después con el token de descarga de la página **Downloads** del portal (o sin token mediante esa conexión). Una instalación por paquete deb o rpm usa esa conexión para obtener el paquete con licencia desde el canal de paquetes.

### Conecta este servidor a la compra

```sh
sudo olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
```

Los tres identificadores son los que el portal de clientes muestra para la compra. El comando crea la clave propia del servidor, pide al servicio de licencias que la vincule e imprime una URL de aprobación y la huella de la clave. El propietario de la compra abre la URL en cualquier navegador con sesión iniciada en el portal de clientes, comprueba que muestra la misma huella y aprueba. Después ejecuta el mismo comando otra vez: completa el vínculo. `olivares license connect status` muestra el vínculo. El servidor necesita una ruta al servicio de licencias para la activación (`https://licenses.olivares.ai`; `--endpoint` indica otro origen en la primera ejecución y el directorio de datos lo conserva). Una vez activado, un servidor de autoservicio con Engineer o Business renueva su concesión de 72 horas aproximadamente cada 12 horas y cuando arranca el motor, mientras haya conexión, y `olivares upgrade`, `apt-refresh` y `dnf-refresh` llaman al servicio cuando los ejecutas. Funcionar sin llamadas salientes a Olivares AI está disponible en Olivares AI Community o con una licencia por contrato offline de Olivares AI Enterprise.

Con una licencia instalada, el binario comercial está a una descarga de distancia. No se
reinstala nada ni se mueve ningún dato:

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
olivares upgrade --edition engineer
```

Si el motor está instalado desde el archivo en `/usr/bin/olivares` (donde lo instala la guía de nodo único) y ningún paquete es dueño de ese archivo, indica el archivo, conserva el token y reinicia el servicio:

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition engineer --target /usr/bin/olivares --data-dir /var/lib/olivares
sudo systemctl restart olivares
```

Usa `--edition business` con una licencia Olivares AI Business.

`olivares license install` y `olivares license status` muestran el comando exacto para la forma en que se instaló esta instalación. En una instalación de binario o Docker, la vista **Ajustes › Edición** de la consola ofrece el mismo paso como un botón con el nombre de tu licencia (**Cambiar a Olivares AI Engineer** o **Cambiar a Olivares AI Business**; ambas ediciones usan el mismo build con licencia): el motor descarga el build, lo verifica, lo sustituye en su sitio y se reinicia con él. En una instalación por paquete deb o rpm, cambia desde el canal de paquetes con los comandos de abajo. El token de descarga está en la página **Downloads** de tu portal de clientes ([https://licenses.olivares.ai/portal/downloads](https://licenses.olivares.ai/portal/downloads)), no en tu correo de licencia; pásalo por su nombre, como arriba, para que no aparezca en la lista de procesos. Una instalación conectada (`olivares license connect start`) no necesita token. `--enterprise` es la grafía antigua de la misma ruta. El botón de la consola necesita una de las dos cosas, el token en el entorno del propio motor o esta conexión; sin ninguna de las dos, la vista muestra el comando. Las versiones posteriores llegan del mismo modo con `olivares upgrade` o desde **Operaciones → Actualizaciones** (`/updates`) en la consola.

:::caution[Instalaciones por paquete]
En una instalación por paquete deb, rpm, openSUSE, Alpine (apk) o Arch Linux este comando se rechaza, con o sin `--target`: termina con código 2 antes de descargar nada, porque la siguiente actualización de paquetes volvería a poner la compilación Community sobre un archivo sustituido. En una instalación por paquete, el cambio de edición es un cambio de paquete. En Debian, Ubuntu, AlmaLinux 10 y openSUSE Leap 16 la forma recomendada es un solo comando, `sudo olivares activate`: pide tu clave de activación, vincula este servidor e instala `olivares-business` en la versión del motor que ejecutas o una más reciente, nunca una anterior. Si el canal aún no tiene esa versión, no cambia nada y lo dice; cuando se publique, ejecuta de nuevo `sudo olivares activate` (termina el cambio con la activación guardada y no necesita clave) o deja que el servidor lo reintente al renovarse su licencia. El mismo comando termina un cambio que se detuvo por cualquier otro motivo, como un repositorio inalcanzable o un gestor de paquetes ocupado.

Para cambiar a mano con un archivo de licencia, una instalación deb o rpm toma el paquete con licencia del canal de paquetes con derecho de acceso, cuando la conexión anterior está completa:

1. Coloca la clave pública del repositorio de paquetes donde la nombra el archivo de repositorio del canal. Es la clave de packages.olivares.ai, huella `AE27 B5B8 18C9 BCFE 485B 4D8B 155E 5EC6 550A 6EF8` (`gpg --show-keys` sobre el archivo la muestra). En Debian y Ubuntu:

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/apt/keyrings/olivares-package-repository.asc)
   ```

   En AlmaLinux, Rocky Linux, RHEL y Fedora, un host configurado desde el repositorio de packages.olivares.ai ya tiene el archivo; si no:

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository)
   ```

2. Como root, pide al servicio de licencias la credencial de descarga del canal y escribe el repositorio: `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares` en Debian y Ubuntu, `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares` en AlmaLinux, Rocky Linux, RHEL y Fedora. La credencial vale 24 horas: ejecuta el comando otra vez antes de una actualización posterior. Sin conexión termina con `not_bound`.
3. **Si este host guarda sus datos en PostgreSQL**, comprueba que `pg_dump` está instalado y que `--admin-dsn=file:<path>` figura en `OLIVARES_EXTRA_ARGS` de `/etc/olivares/olivares.env` antes del cambio, para que el primer arranque de `olivares-business` tome una instantánea previa a la migración (consulta [Actualizar y revertir](/es/how-to/upgrade-and-rollback/)). El cambio desde la consola o con `sudo olivares edition-switch` lo comprueba antes de llamar al gestor de paquetes y se niega limpiamente si falta alguno: `olivares` (Community) sigue instalado, configurado y en servicio. Si ejecutas el gestor de paquetes a mano sin ellos, `olivares-business` queda instalado, PostgreSQL queda intacto y sin migrar, y `olivares` queda detenido con un mensaje que nombra qué añadir antes de `sudo systemctl start olivares`.
4. Instala el paquete con licencia en la versión del motor que ejecutas o una más reciente, nunca una anterior; sustituye a `olivares`. En Debian y Ubuntu:

   ```sh
   sudo apt-get update &&
   v=$(dpkg-query -W -f='${Version}' olivares) &&
   c=$(LC_ALL=C apt-cache policy olivares-business | sed -n '/Candidate: [0-9]/s/^ *Candidate: //p') &&
   if dpkg --compare-versions "$c" ge "$v"; then sudo apt-get install olivares-business="$c"; else echo "No olivares-business at version $v or newer in the channel, candidate ${c:-none}: nothing was changed." >&2; fi
   ```

   En AlmaLinux, Rocky Linux, RHEL y Fedora (el segundo comando inicia el servicio tras el cambio y lo mantiene habilitado en reinicios):

   ```sh
   sudo dnf swap olivares "olivares-business >= $(rpm -q --qf '%{VERSION}' olivares)" && sudo systemctl enable --now olivares
   ```

   Si el canal aún no tiene `olivares-business` en la versión del `olivares` que ejecutas, no cambia nada: apt imprime la línea de arriba y dnf se detiene con `No match for argument: olivares-business >=` y esa versión. Repite el paso cuando se publique esa versión. Un mismo build sirve para una licencia Engineer y una Business. Tu directorio de datos y tu configuración se conservan. El primer arranque tras cambiar de paquete puede tardar varios minutos mientras el servidor migra su almacén; espera a que responda en lugar de reiniciar el servicio.
5. Mantén limpias las actualizaciones del sistema tras el cambio: la credencial escrita por `apt-refresh` o `dnf-refresh` caduca a las 24 horas; si dejas el archivo del canal, `apt-get update`, `unattended-upgrades` o `dnf upgrade` recibirán HTTP `401` al día siguiente. Elimínalo al terminar de instalar `olivares-business`. Este paso es solo para esta vía: después de `olivares activate` o de **Ajustes › Edición**, conserva los archivos del canal, que el servidor renueva con su licencia.

   ```sh
   sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   En AlmaLinux, Rocky Linux, RHEL y Fedora:

   ```sh
   sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   Para instalar una actualización de pago posterior en esta vía, vuelve a escribir el canal, instala la actualización y
   vuelve a eliminar los archivos del canal. En Debian y Ubuntu:

   ```sh
   sudo olivares license connect apt-refresh --data-dir /var/lib/olivares && sudo apt-get update && sudo apt-get install --only-upgrade olivares-business; sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   En AlmaLinux, Rocky Linux, RHEL y Fedora:

   ```sh
   sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares && sudo dnf upgrade --refresh olivares-business olivares-selinux; sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   La actualización reinicia en la nueva versión un servicio que estaba en marcha, tras una instantánea previa a la
   migración.

En Windows WSL 2, activa primero desde Windows PowerShell (`Get-Content -Raw olivares-license.key | wsl.exe -d Olivares -u root -- olivares license install --data-dir /var/lib/olivares -`, `wsl.exe -d Olivares -u root -- olivares license connect start --data-dir /var/lib/olivares --business-id <id> --holder-id <id> --license-id <id>` y luego `wsl.exe -d Olivares -u root -- systemctl kill --signal=HUP olivares`), y después cambia el paquete desde la misma PowerShell. El primer comando descarga la clave con el `curl.exe` de Windows, así que no necesita nada del entorno Linux, comprueba allí su SHA-256 y la coloca en su sitio; el segundo ejecuta `apt-refresh` e instala `olivares-business` en la versión del motor o una más reciente, o no cambia nada y lo dice si el canal solo tiene versiones anteriores; el tercero elimina los archivos temporales de 24 horas. `--exec` entrega cada comando al entorno Linux sin cambios, de modo que un paso que falla deja un `$LASTEXITCODE` distinto de cero:

```powershell
curl.exe --proto =https --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | wsl.exe -d Olivares -u root --exec sh -c 'set -f; t=$(mktemp) || exit 1; tr -d \\r >$t && printf %s\\040\\040%s\\n d78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3 $t | sha256sum -c - && install -D -m 0644 $t /etc/apt/keyrings/olivares-package-repository.asc.new && mv -f /etc/apt/keyrings/olivares-package-repository.asc.new /etc/apt/keyrings/olivares-package-repository.asc; rc=$?; rm -f $t /etc/apt/keyrings/olivares-package-repository.asc.new; exit $rc'
wsl.exe -d Olivares -u root --exec sh -c 'set -f; olivares license connect apt-refresh --data-dir /var/lib/olivares && apt-get update && v=$(dpkg-query -W -f=\${Version} olivares) && c=$(LC_ALL=C apt-cache policy olivares-business | sed -n /Candidate:.[0-9]/s/.*Candidate:.//p) && if dpkg --compare-versions ${c:-0} ge $v; then apt-get install -y olivares-business=$c; else echo No olivares-business at version $v or newer in the channel, candidate ${c:-none}: nothing was changed. >&2; exit 1; fi'
wsl.exe -d Olivares -u root --exec rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
```

En openSUSE Leap 16, `sudo olivares activate` es el cambio: instala `olivares-business` con zypper.

Alpine (apk) y Arch Linux no tienen paquete con licencia. Allí la compilación con licencia se ejecuta desde el archivo binario en una ruta que no pertenece a ningún paquete, como `/usr/local/bin/olivares`, mediante un servicio del sistema ejecutado como `olivares:olivares` para abrir el directorio conservado `/var/lib/olivares` (`0750`, `olivares:olivares`) y `/etc/olivares/olivares.env` (`0640`, `root:olivares`). Como desinstalar `olivares` elimina la unidad de servicio empaquetada (y en Alpine quita `olivares` del nivel `default` y purga dependencias no fijadas), sigue la secuencia completa de la sección de activación con clave de arriba: en Alpine fija `git passt bubblewrap nodejs` antes de `apk del olivares`, escribe `/etc/init.d/olivares` y vuelve a añadir `olivares` a `default`; en Arch Linux guarda una copia adaptada de `/usr/lib/systemd/system/olivares.service` antes de `sudo pacman -R olivares`, instálala en `/etc/systemd/system/olivares.service` y ejecuta `sudo systemctl enable --now olivares`.

En Olivares AI Server 1.0.0<!-- release-fixed -->, el cambio de edición se hace con nosotros: escribe a `enterprise@olivares.ai` con tu número de pedido tras conectar el servidor arriba.
:::

:::caution[Una instalación por paquete cambiada con `--target` antes de 1.0.2<!-- release-fixed -->]
Antes de 1.0.2<!-- release-fixed -->, esta guía cambiaba una instalación por paquete con `olivares upgrade --edition … --target /usr/bin/olivares`. Eso deja la compilación con licencia sobre el archivo del paquete Community `olivares`, y la siguiente actualización de paquetes (`unattended-upgrades`, `apt-get upgrade`, `dnf upgrade`, `zypper update`) vuelve a poner la compilación Community. Un comando, como root, saca a ese servidor de ese estado:

```sh
sudo olivares activate
```

Instala `olivares-business` con el gestor de paquetes, que sustituye a `olivares`; desde entonces las actualizaciones de paquetes conservan la compilación con licencia. Pide tu clave de activación salvo que este servidor ya esté activado con una. Si retuviste o bloqueaste el paquete `olivares` como decía una versión anterior de esta página, libéralo antes: `sudo apt-mark unhold olivares` en Debian y Ubuntu, `sudo dnf versionlock delete olivares` en AlmaLinux 10.

`olivares activate` llega con 1.0.2<!-- release-fixed -->. Si este servidor responde `unknown command "activate"`, todavía ejecuta la compilación con licencia anterior: actualiza primero el paquete `olivares` con la actualización habitual del sistema (`sudo apt-get update && sudo apt-get install olivares` en Debian y Ubuntu, `sudo dnf upgrade olivares` en AlmaLinux 10 y Fedora, `sudo zypper update olivares` en openSUSE) y después ejecuta `sudo olivares activate`.
:::

Descarga la compilación comercial firmada para tu plataforma y **verifica la firma
offline**; un artefacto manipulado aborta la actualización y deja intacto el binario en
ejecución. Después lo sustituye de forma atómica y conserva una copia de seguridad del
anterior. El build con licencia usa el mismo número de versión que Olivares AI Community, así que también funciona cuando ya
ejecutas esa versión. Usa primero `--check` si quieres ver el plan sin aplicarlo; indica el cambio como
`edition: Community -> Business`:

```sh
olivares upgrade --edition business --check
```

Reinicia el servicio. En ese arranque activa los módulos de tu edición. Si alguno sigue desactivado, consulta
[Módulos que activar cuando añades la licencia después](#módulos-que-activar-cuando-añades-la-licencia-después).

### Activar los módulos de Business

En su primer arranque con una licencia de Olivares AI Business, el motor activa todos los módulos de tu licencia que
funcionan de forma segura sin datos tuyos: `olivares enterprise status` los muestra como `active`, con el preset
`licensed-defaults`. Para activar más (`starter`, `regulated` o `full`), inicia antes la sesión de la CLI en el servidor
(`olivares login`); el comando consulta entonces al motor:

```sh
olivares enterprise enable <preset>
```

El comando y los nombres de preset son lo que acepta el binario comercial. Los presets no son ediciones y no se corresponden uno a uno con las cuatro familias de capacidades de Olivares AI Business.
La activación está gobernada y auditada: primero muestra un diff y deja en preparación
cualquier módulo que necesite un secreto o una revisión, en lugar de activarlo a medias.
`olivares enterprise status` informa de qué está activo; en el host del motor sin sesión iniciada, indica el
directorio de datos del servicio, como con los comandos de licencia:
`sudo olivares enterprise status --data-dir /var/lib/olivares` en una instalación deb o rpm. `olivares enterprise enable` y
`olivares enterprise status` existen **solo en el binario comercial**: si `olivares enterprise status` no es un comando,
todavía ejecutas la compilación Olivares AI Community y el cambio anterior aún no se ha producido. (El binario de
Community solo tiene `olivares enterprise disable`, que desactiva complementos.)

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

La imagen pública `docker.io/olivaresai/olivares` es Olivares AI Community. Conservas esa imagen: un
comando en el contenedor en ejecución activa tu licencia, y el contenedor ejecuta después el build con
licencia de la misma versión.

```sh
docker exec -it olivares olivares activate
```

`olivares` es el nombre que dan al contenedor el bloque `docker run` de la guía de instalación y el archivo
Compose del repositorio. Si tu contenedor tiene otro nombre, usa ese nombre o el ID que muestra
`docker ps`. `olivares license status` en el contenedor imprime este comando con el ID del propio
contenedor. El comando es el mismo para Compose y para `docker run`, y funciona desde cualquier carpeta.
Pega la clave de activación de tu correo de licencia cuando la pida. La clave no se muestra ni se guarda.

El comando hace estos pasos:

1. Activa la clave con el servicio de licencias y escribe la licencia en el volumen de datos.
2. Descarga el build con licencia de la versión de la imagen, verifica su firma con la clave que lleva la
   imagen y lo guarda en `ota/` dentro del volumen de datos.
3. Reinicia el servidor del contenedor con el build con licencia. El contenedor conserva su ID, sus datos y
   su configuración.

**Ajustes › Edición** muestra entonces tu edición y **Activa en este servidor**. Mientras el servidor está en
marcha, renueva la licencia con el servicio de licencias cada 12 horas (la concesión dura 72 horas).

El build con licencia se mantiene tras un reinicio, tras recrear el contenedor y tras una imagen nueva (un
`pull` y `up -d` de Compose, o un `docker run` nuevo sobre el mismo volumen). En cada arranque la imagen
vuelve a verificar el build con licencia del volumen y lo arranca. Si la imagen es más nueva, el servidor
descarga primero el build con licencia de la nueva versión. Si no puede (sin red, o ese build con licencia
aún no está publicado), arranca el build con licencia que ya tiene, en su versión anterior, y el registro y
**Ajustes › Edición** lo indican. Después toma la nueva versión por sí solo cuando está disponible.
Mientras `ota/` contenga un build con licencia que pueda arrancar, un contenedor con una licencia activa no
arranca como Olivares AI Community.

El build con licencia solo arranca cuando `ota/` pertenece a la cuenta con la que se ejecuta el motor (ID de
usuario 65532, salvo que hayas definido otro). En cada arranque, el motor retira al grupo de `ota/` y a
los demás el acceso de escritura a ese directorio. Si el volumen no lo permite, o si `ota/` pertenece a otra cuenta, el
contenedor arranca el programa de la imagen pública, que es Olivares AI Community, incluso con una licencia
activa. El registro contiene entonces una línea que empieza por
`olivares: ignoring the applied release in` e indica el motivo:

- `it belongs to user id` o `permission denied`: `ota/` pertenece a otra cuenta, o el motor no puede leer
  su contenido. Haz que la cuenta con la que se ejecuta el motor sea la propietaria de `ota/` y de todo su
  contenido, con acceso completo, o borra `ota/`, y vuelve a arrancar el contenedor. Si
  lo has borrado, el servidor descarga de nuevo el build con licencia. Si el volumen muestra el mismo
  propietario para todos los archivos, usa en su lugar un volumen de datos que conserve los propietarios.
- `it is writable by its group or by others`: el volumen no conserva los permisos de los archivos. Usa un
  volumen de datos que los conserve, o ejecuta la imagen con licencia desde tu propio registro de imágenes.

Para activar sin preguntar, por ejemplo en el primer arranque de un despliegue nuevo, define
`OLIVARES_ACTIVATION_KEY_FILE` con un archivo del contenedor que contenga la clave de activación, como un
secreto de Compose. En un arranque sin activación en el volumen de datos, el servidor se activa con esa
clave antes de atender peticiones. Los arranques posteriores no usan el archivo.

Si la activación se rechaza, no cambia nada: el volumen de datos y el servidor en marcha quedan como
estaban, y el comando dice por qué:

- **La clave no se reconoció.** Comprueba la clave en tu correo de licencia. Si la perdiste o la
  sustituiste, crea una nueva con **Rotate activation key** en **Licenses**, en tu portal de clientes.
- **La licencia está activa en otro servidor.** Ejecuta `olivares deactivate` en el otro servidor, o
  `olivares activate --transfer` aquí (como máximo 3 transferencias en 30 días).
- **No se pudo contactar con el servicio de licencias.** El contenedor necesita una ruta a
  `https://licenses.olivares.ai`. Vuelve a ejecutar el comando cuando la tenga.
- **El build con licencia de esta versión no está disponible.** El servicio de licencias aún no tiene un
  build con licencia para la versión de la imagen. Vuelve a ejecutar el comando más tarde, o usa la imagen
  de la última versión.
- **El volumen de datos no permite ejecutar archivos.** El volumen está montado con `noexec`. Un volumen con
  nombre lo permite; vuelve a montar el volumen sin `noexec`.
- **El build con licencia no se puede ejecutar desde el volumen de datos.** `ota/` pertenece a otra cuenta, o
  su grupo o los demás aún pueden escribir en él, y el comando indica cuál es el caso. Si el comando no puede
  abrir `ota/`, dice que no se pudo comprobar el volumen de datos. Asigna `ota/` a la cuenta con la que se
  ejecuta el motor, o usa un volumen de datos que conserve los permisos de los archivos. Después vuelve a
  ejecutar el comando con esa cuenta (`docker exec` sin `-u root`).

Para liberar la licencia en este servidor, ejecuta `docker exec -it olivares olivares deactivate`. El
servidor ofrece entonces las funciones de Olivares AI Community, y tus datos siguen legibles. Para volver a
ejecutar el build propio de la imagen, borra `ota/` del volumen de datos y reinicia el contenedor.

Si ha convertido un almacén SQLite creado inicialmente en Olivares AI Community, consulte [Canales, Bandeja de entrada y Traspasos tras convertir desde Community](#canales-bandeja-de-entrada-y-traspasos-tras-convertir-desde-community), que trata de los dos archivos locales de claves.

## Retirar una licencia

```sh
sudo olivares license uninstall --data-dir /var/lib/olivares --yes
```

El comando elimina `<data-dir>/license.key` e indica qué ha retirado. Al igual que `install`,
**se niega** mientras pueda ver un override `OLIVARES_LICENSE*`: ese fichero no es lo que está
en vigor, por lo que eliminarlo no cambiaría nada; y tiene el mismo punto ciego: un flag
`--license` pasado a un motor que se ejecuta en otro proceso le resulta invisible. Esta es la
mitad offline del propio `DELETE /v1/console/license` de la consola.

En un servidor activado con su clave, usa `sudo olivares deactivate`: tras `license uninstall`,
el servidor vuelve a recibir su licencia del servicio de licencias en aproximadamente una hora.
`license uninstall` termina con el código de salida `7` cuando la licencia ya está retirada
pero no se pudo desactivar un complemento que ella activó.

Sin la licencia, el servidor sigue en marcha con las funciones de Olivares AI Community: las
páginas y rutas de pago responden `403 edition_required` y tus datos siguen donde están. La
compilación con licencia sigue instalada hasta que
[la cambies de vuelta](#volver-a-olivares-ai-community).

### Lo que tu organización guardó sigue vigente

Una restricción que tu organización guardó con una licencia sigue vigente cuando esa licencia
se retira, caduca o se restaura una copia de seguridad en un servidor sin ella:

- **Las carpetas concedidas con Olivares AI Engineer** solo se alcanzan por sus permisos: quien
  no tiene permiso no las lista, ni las lee ni escribe en ellas.
- **Los proveedores asignados con Olivares AI Business** solo los alcanzan las personas a las
  que se asignaron: nadie más inicia una sesión en ellos ni los lee.

Un administrador aún puede retirar un permiso guardado, y es irreversible: el permiso no se puede
volver a dar hasta que se instale de nuevo la licencia. Sin la licencia nadie puede añadir ni cambiar un permiso o una asignación, así que un
administrador de la organización tiene dos salidas: volver a instalar la licencia o levantar la
restricción. La consola lo indica donde se listan las carpetas y los proveedores. Desde la línea
de órdenes:

```sh
olivares governance restrictions show
olivares governance restrictions lift folders --yes
```

`show` lista exactamente qué abre un levantamiento, y a quién; `lift` sin `--yes` muestra la
misma lista y no cambia nada. Solo un administrador o propietario de la organización levanta la
restricción, y el registro de auditoría recoge quién. Tras levantarla, a cada carpeta se vuelve
a llegar por rol, o a los proveedores de la organización como sin Olivares AI Business. Instalar
la licencia de la edición restablece la restricción; mientras esa licencia está en vigor, el
levantamiento se rechaza y la restricción se cambia permiso a permiso.

## Canales, Bandeja de entrada y Traspasos tras convertir desde Community

Canales (Channels), Bandeja de entrada (Inbox) y Traspasos (Handoffs) necesitan dos archivos de claves en el directorio de datos (`/var/lib/olivares` en una instalación por paquete): `communication-content-keyring.json` y `communication-cursor-keyring.json`. Un servidor instalado primero como Olivares AI Community no los tiene. Olivares AI Engineer y Olivares AI Business crean ambos en SQLite, en el primer arranque con el módulo `eventing` activado. No hay que crear nada a mano. Las versiones más antiguas no los crean: [actualice primero](#actualizar-a-una-versión-posterior).

**1. Active el módulo `eventing`**, en **Ajustes › Módulos** o, con la sesión iniciada como administrador, con `olivares modules on eventing`. Los tres módulos lo necesitan. Consulte [Módulos que activar cuando añades la licencia después](#módulos-que-activar-cuando-añades-la-licencia-después) para saber cuándo arranca.

**2. Compruebe el servidor.**

```bash
sudo olivares doctor
```

El motor necesita un momento antes de responder. Si fallan `livez`, `readyz` o `store`, espere y vuelva a ejecutar `sudo olivares doctor`; su resultado sobre `communication-keyrings` solo cuenta cuando esos tres pasan.

`olivares doctor` no debe mostrar `communication-keyrings`. Después abra Canales, envíe un mensaje, vuelva a leerlo e inicie una sesión.

**3. Haga y verifique una copia de seguridad nueva.** Ahora contiene ambos archivos de claves. Consérvela: si pierde los archivos y no tiene copia de seguridad, los mensajes sellados con ellos no podrán volver a leerse. Guarde la frase de paso de la copia en un archivo que solo `root` pueda leer, separado del paquete.

```bash
sudo systemctl stop olivares
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --out /var/backups/olivares/after-channel-keys.drbundle \
  --passphrase-file <passphrase-file>
sudo olivares dr verify \
  --in /var/backups/olivares/after-channel-keys.drbundle \
  --passphrase-file <passphrase-file>
sudo systemctl start olivares
```

**Cuándo el servidor no crea claves.** Los mensajes sellados con unas claves no pueden leerse con otras. Por eso el servidor crea ambos archivos o ninguno, y nunca sustituye uno. No crea ninguno cuando:

- uno de los dos archivos ya existe: restaure el otro desde una copia de seguridad;
- este servidor ya contiene canales, aunque sean de una organización eliminada: restaure ambos archivos desde una copia de seguridad;
- `/etc/olivares/olivares.env` define una variable `OLIVARES_COMMUNICATION_...` u `OLIVARES_KEY_WRAP`: el motor no usa entonces los archivos de claves del directorio de datos;
- el almacén es PostgreSQL, o el servidor atiende una sola región de datos;
- el almacén no está listo para los canales: con las claves en su sitio, el servidor rechazaría todas las sesiones. Contacte con el soporte de Olivares AI.

Si no existe ninguno de los dos archivos y no hay ninguna de esas variables, el registro indica el motivo: `sudo journalctl -u olivares -b | grep 'were not created'`. `sudo olivares doctor` muestra entonces el aviso `communication-keyrings`.

**Si después se rechazan las sesiones.** El motor arranca, pero Canales, Bandeja de entrada y Traspasos permanecen desactivados y cada sesión nueva falla con HTTP `503` y `session communication readiness is not effective; launch denied`. Esto ocurre cuando solo existe uno de los dos archivos, cuando la cuenta `olivares` no puede leer uno, cuando sus permisos no son `0400`, `0440`, `0600` o `0640`, o cuando está vacío o no es un llavero válido. Entonces `sudo olivares doctor` falla con código de salida 1 e indica el archivo y el motivo. La causa también aparece en el registro: `sudo journalctl -u olivares -b | grep 'custody is unavailable'`. Si `olivares doctor` solo avisa de que los archivos son válidos pero no están listos y el registro indica `staged and not activated`, deshaga el cambio como se describe abajo y contacte con el soporte de Olivares AI.

**Para deshacer, solo mientras no exista ningún canal:** detenga el servicio, mueva ambos archivos fuera de `/var/lib/olivares` e inicie el servicio. Las sesiones volverán a iniciarse y Canales permanecerá desactivado. En un almacén listo para los canales, ese arranque vuelve a crear ambos archivos.

**Para restaurar un archivo de claves faltante desde una copia de seguridad,** use la copia más reciente que lo contenga. Los comandos extraen la copia en un directorio separado y devuelven solo el archivo que falte; no sustituyen ningún archivo de claves que ya exista. Si un archivo existe pero está dañado, muévalo primero fuera de `/var/lib/olivares`. El disco necesita espacio para una segunda copia del almacén y de las carpetas registradas.

```bash
sudo systemctl stop olivares
sudo install -d -m 0700 -o olivares -g olivares /var/lib/olivares-restored
sudo olivares dr restore \
  --in /var/backups/olivares/<backup>.drbundle \
  --passphrase-file <passphrase-file> \
  --data-dir /var/lib/olivares-restored \
  --files-root /var/lib/olivares-restored/registered-folders
for f in communication-content-keyring.json communication-cursor-keyring.json; do
  sudo test -e "/var/lib/olivares/$f" ||
    sudo install -o olivares -g olivares -m 0600 "/var/lib/olivares-restored/$f" "/var/lib/olivares/$f"
done
sudo systemctl start olivares
sudo olivares doctor
```

Cuando `olivares doctor` supere `livez`, `readyz` y `store` y ya no muestre `communication-keyrings`, elimine la copia extraída, que contiene todas las claves del servidor: `sudo rm -rf /var/lib/olivares-restored`.

## Qué *no* contiene esta página

- **Emitir licencias** (`license keygen` / `sign`) es la parte del proveedor del mismo comando.
  No la necesitas como cliente.
- **Qué incluye cada plan** está en las páginas de precios, no aquí.
- **Cómo funciona el modelo** —por qué una suscripción da acceso a artefactos en vez de ser un
  interruptor— se explica en [Open core y licencias](/es/explanation/open-core-and-licensing/).
