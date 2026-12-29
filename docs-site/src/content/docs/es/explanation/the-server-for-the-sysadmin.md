---
title: "El servidor, para el administrador de sistemas"
description: >-
  Qué guarda el servidor de Olivares AI y dónde, cómo se sella su almacén de
  secretos y cómo cambiar la clave, quién llega al servidor, qué ocurre cuando una
  persona se va, qué decide la red y cómo observar, hacer copias de seguridad,
  restaurar y actualizar.
---

Esta página es para la persona que instala y mantiene el servidor. Dice qué guarda
el servidor, dónde, y quién puede llegar a él. Cada capacidad nombra su edición:
Olivares AI Community, Olivares AI Engineer u Olivares AI Business. El almacén, su
sellado, el cambio de clave, la copia de seguridad, la restauración y la
actualización están en todas las ediciones.

## Qué guarda el servidor y dónde

El directorio de datos contiene todo lo que guarda el servidor. Un paquete usa
`/var/lib/olivares`. La imagen de contenedor usa un volumen montado en la misma
ruta. Un binario que se ejecuta sin `--data-dir` usa `$OLIVARES_DATA_DIR`. Si esa
variable no está definida, usa `./olivares-data` cuando ya hay una instalación allí
(el valor anterior por defecto), si no `$XDG_DATA_HOME/olivares`, si no
`~/.local/share/olivares`. En un paquete, los
ajustes del servicio están en `/etc/olivares/olivares.env`.

| En el directorio de datos | Qué es |
| --- | --- |
| `olivares.db` | El almacén: personas, organizaciones, ajustes, registros de sesiones, el almacén de secretos y el registro de auditoría. Con `--engine postgres` el almacén es la base de datos PostgreSQL y los archivos siguientes se quedan aquí. |
| `audit-signing.key` y los demás archivos `*-signing.key` | Las claves de firma del servidor. |
| `secret-store.key`, `totp-seed.key`, `sso-secret.key`, `eventing-secret.key` | Las claves que sellan las claves de proveedor y los secretos, las semillas del autenticador, los secretos del inicio de sesión único y los secretos de eventos. El servidor rechaza un archivo de clave que otros usuarios puedan leer. |
| `tls.crt`, `tls.key`, `tls.crt.ca`, `tls.key.ca` | El certificado del servidor y su propia autoridad certificadora. |
| `setup.token` | El hash del token de configuración de un solo uso. Se elimina cuando existe el primer administrador. |
| `accounts/`, `tool-logins/`, `profile-homes/` | Los directorios personales y los inicios de sesión de las herramientas de IA, descritos abajo. |
| `tools/` | Las herramientas oficiales que instaló el servidor. |
| `backups/` y `dr-recovery.key` | Los paquetes de copia de seguridad programados y la clave que los sella. |

Una sesión nunca llega al directorio de datos, salvo a sus propios directorios de
cuenta y a su carpeta. El servidor confina cada sesión para que no pueda leer la
base de datos, `secret-store.key`, la configuración del servidor ni los inicios de
sesión de herramientas del usuario que ejecuta el servidor. Un host que no puede
confinar sesiones se niega a iniciarlas.

## Qué se ejecuta como root

El servidor se ejecuta como el usuario `olivares`. Su unidad de systemd le da una
sola capability, `CAP_NET_BIND_SERVICE`, para que la consola pueda escuchar en un
puerto por debajo del 1024, como el 443. Ninguna sesión, terminal ni comando de Git
la recibe.

Con los paquetes `.deb` y `.rpm`, `olivares.service` ejecuta dos comandos cortos
como root en cada arranque, antes del servidor. El primero comprueba que ninguna
reversión interrumpida dejó los datos restaurados a medias. El segundo devuelve a
`olivares` los archivos de licencia y activación cuando un comando ejecutado con
`sudo` dejó a root como propietario. Trabaja con una lista fija de archivos de
`/var/lib/olivares` y solo cambia el propietario y los permisos.

Estos paquetes instalan además un servicio que se ejecuta como root,
`olivares-edition-switch.service`. Sustituye el paquete de Olivares AI Community
por el paquete con licencia, para que un administrador pueda cambiar de edición
desde la consola.

- **Cuándo se ejecuta.** El paquete activa `olivares-edition-switch.path`, que
  vigila el archivo `/var/lib/olivares/public/license.changed`. El servidor lo
  cambia cuando alguien activa o quita una licencia, y cuando la licencia se renueva
  o termina. Un servidor que nunca tuvo licencia no inicia el servicio.
- **En qué confía.** No hace caso del contenido de ese archivo. Comprueba la
  firma de la licencia y de la credencial de paquetes con la clave que lleva el
  programa, y no sigue ningún enlace simbólico.
- **Qué cambia.** Con una licencia válida, escribe el repositorio de paquetes de
  Olivares AI e instala `olivares-business` con `apt-get`, `dnf` o `zypper`, nunca
  en una versión anterior a la que está en marcha. Sin una licencia válida,
  desactiva ese repositorio y no quita ningún paquete.
- **Cómo desactivarlo.** Ejecuta
  `sudo systemctl disable --now olivares-edition-switch.path`. Una actualización
  respeta tu elección. Para cambiar de edición más tarde, ejecuta
  `sudo olivares edition-switch`.

El paquete de Arch Linux tiene los mismos archivos y no los activa. Olivares AI
Server tiene su propio servicio para esto y no usa este.

## Cómo se sella el almacén de secretos

Cada secreto que guarda el servidor es una fila del almacén, sellada con AES-256-GCM
bajo una sola clave, la clave del almacén de secretos. La fila está ligada a su
ámbito, de modo que un valor sellado no se puede trasladar a otro ámbito. Las filas
son claves de proveedor, los secretos que usan las sesiones, las credenciales de MCP
y de conexión, las credenciales de hosts Git y los elementos de la bóveda. Si no hay
clave disponible, el servidor se niega a guardar o abrir un secreto. Nunca guarda
uno en texto claro.

La clave es el archivo `secret-store.key` del directorio de datos, creado en el
primer arranque. Cuando varios servidores comparten un almacén, define en su lugar
`OLIVARES_SECRET_STORE_KEY` (32 bytes, base64) con el mismo valor en cada servidor.

El servidor arranca solo con la clave bajo la que está sellado el almacén. El
almacén guarda un valor de comprobación de su clave: un MAC con clave sobre una
etiqueta fija, nunca la clave misma. Todos los servidores del almacén leen el mismo
valor. Al arrancar, `olivares serve` compara la clave que recibió con ese valor
antes de abrir un listener. Si difieren, el servidor no arranca y sale con un
código distinto de cero. Imprime esto, donde `<source>` es la ruta del archivo de
clave o `OLIVARES_SECRET_STORE_KEY`:

```text
Error: secret store key does not match the key in effect for this store: this node reads it from <source>. Give this node the key the store's other nodes use: set OLIVARES_SECRET_STORE_KEY to their value (after `olivares keys rotate-store`, the key in its --next-key-file), or put back the secret-store.key this store was sealed under (a backup taken with it holds it). No stored secret was opened or written.
```

El rechazo no abre ningún secreto ni escribe ninguno. Un almacén creado antes de
que existiera el valor de comprobación no lo tiene: entonces el servidor arranca
solo si su clave abre un secreto guardado, y registra el valor en ese arranque. Un
almacén sin secretos lo registra en su primer arranque. Una clave que no abre
ninguno de los secretos se rechaza, y no se registra nada. Un servidor PostgreSQL
que no es el escritor activo no registra nada y no se rechaza por eso. Un comando
distinto de `serve` al que se da una clave que no es la del almacén se ejecuta con
el almacén de secretos cerrado, de modo que no abre ni guarda ningún secreto. La
escritura que sella un secreto también comprueba la clave con el valor de
comprobación del almacén en su propia transacción, y la API informa de un rechazo
como `503 secret_store_key_mismatch`. `olivares doctor` dice la misma frase con su
comprobación `secret-store-key` y no cambia nada. Sus estados están en
[Solución de problemas](/es/how-to/troubleshooting/#comprobación-secret-store-key) (en
inglés).

Para cambiar la clave, detén el servidor, haz una copia de seguridad y rota:

```sh
sudo olivares dr backup --data-dir /var/lib/olivares --out /srv/backups/before-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase
sudo olivares keys rotate-store --data-dir /var/lib/olivares --backup /srv/backups/before-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase --actor ops-oncall --reason scheduled-rotation
sudo olivares dr backup --data-dir /var/lib/olivares --out /srv/backups/after-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase
```

El comando se niega a ejecutarse mientras un servidor responde sobre el directorio
de datos. Comprueba la copia de seguridad, abre cada secreto con la clave vigente y
lo vuelve a sellar con la clave nueva en una sola transacción de base de datos; a
continuación reemplaza el archivo de clave. Funciona con SQLite y con PostgreSQL. Si
se interrumpe a medias, ejecútalo de nuevo para terminar, o añade `--abandon` para
conservar la clave antigua cuando ningún secreto se selló con la nueva. Hasta que se
haga una de las dos cosas, el servidor no arranca. Cuando la clave viene de la
variable, el comando escribe la clave nueva en el archivo indicado con
`--next-key-file` y vuelve a sellar los secretos solo con
`--confirm-every-node-gets-the-next-key`: define la variable en cada servidor a
partir de ese archivo antes de arrancar ninguno. La copia de seguridad anterior al
cambio contiene la clave antigua. La posterior es la primera que contiene la nueva. El comando también mueve el valor de comprobación del almacén a
la clave nueva en la misma transacción, de modo que tras una rotación el servidor
arranca con la clave nueva y rechaza la antigua.

## Los tipos de secreto y quién puede hacer qué

El servidor guarda dos tipos. Un secreto que usan los agentes lo abre el servidor
para una sesión, un conector o un proveedor. Nadie lo vuelve a leer, ni siquiera un
administrador. Un secreto que leen las personas es un elemento de la bóveda: su
propietario, o una persona con una concesión sobre una bóveda compartida, lo vuelve
a leer, y ninguna sesión lo recibe nunca.

| Secreto | Quién lo introduce | Quién lee el valor | Qué lo usa | Edición |
| --- | --- | --- | --- | --- |
| Un secreto de toda la instalación, llamado `store:<name>` en una configuración | Un superadministrador, en la consola o con `olivares secrets` | Nadie | El servidor, para conectores y otra configuración | Olivares AI Community |
| Una clave de proveedor | La persona o el administrador que la añade en Proveedores | Nadie | El servidor, para las sesiones con esa clave (siguiente sección) | Olivares AI Community; un proveedor compartido con todos en el servidor es Olivares AI Engineer |
| Un secreto para sesiones, registrado con su variable y una dirección HTTPS, y después concedido | Un administrador de la organización lo guarda, lo registra y lo concede | Nadie | Las sesiones de cada persona a la que se concede, con las herramientas que se nombran bajo la tabla | Olivares AI Engineer para una persona; Olivares AI Business para un grupo o un departamento |
| Un elemento de bóveda personal | Esa persona | Esa persona | Nada: ninguna sesión lo recibe | Olivares AI Community |
| Un elemento de bóveda compartida | Una persona con la concesión de editor | Personas con una concesión de lector | Nada: ninguna sesión lo recibe | Olivares AI Business para crear y compartir una bóveda |


Un secreto concedido nunca entra en la sesión. La sesión guarda un valor
provisional, y el servidor añade el valor real a las peticiones que van a la única
dirección HTTPS que declara el secreto. El servidor vuelve a preguntar en cada
petición si la concesión sigue cubriendo a la persona y qué valor guarda el almacén,
de modo que una concesión retirada o caducada detiene el siguiente uso y un valor
reemplazado se usa al instante. Retirar una concesión detiene las sesiones que ya no
cubre. El primer uso de un secreto por una sesión es una entrada del registro de
auditoría, con la persona, la sesión, el secreto y la dirección, y nunca el valor.

En Olivares AI Engineer y Business, el servidor además escribe cada uso de un
secreto guardado en el registro de auditoría firmado antes de entregar el valor.
La entrada `secret.use` nombra el tipo de uso, la persona, la sesión, la
concesión por la que llegó el secreto y, en Olivares AI Business, el departamento
de la persona. Nunca contiene el valor. Esto cubre los secretos de una sesión,
concedidos o adjuntos, las credenciales de servidores MCP y de publicaciones Git,
las credenciales de conexiones (Olivares AI Business) y las referencias `store:`
de una configuración. Hay una entrada por secreto y sesión, y fuera de una sesión
una por secreto y consumidor cada vez que arranca el servidor. Un uso cuya
entrada no se puede escribir se rechaza, y un uso rechazado es una entrada
`secret.use.refused` con su motivo. El último uso del secreto, con la persona y
la sesión, se guarda con el secreto, sobrevive a un reinicio y aparece en la
respuesta de `GET /v1/console/secrets`. Olivares AI Community no escribe ninguna
entrada de uso y guarda el último uso solo hasta que el servidor se detiene. En
todas las ediciones, cada apertura de un elemento de la bóveda propia de una
persona es una entrada del registro de auditoría.

Un secreto concedido está disponible en cada sesión nativa de este servidor (toda sesión
nativa se ejecuta tras el proxy por sesión) y en sesiones en contenedor con política
declarada. OpenCode con su inicio de sesión propio solo arranca con un modelo de OpenCode
Zen, OpenCode Go o un inicio de sesión de ChatGPT; con cualquier otro modelo, o sin modelo
en el arranque ni en la configuración de OpenCode, el arranque se rechaza con el motivo.
Las sesiones en contenedor no vinculadas y las sesiones que corren en otro nodo empiezan
sin secretos concedidos, y la sesión lo dice en una frase.

En SQLite, ejecuta `olivares secrets` contra un servidor detenido. La consola y la
API funcionan mientras el servidor está en marcha.

## La clave de proveedor de la organización y lo que recibe una herramienta

La clave se queda en el servidor. Una sesión con una clave de Proveedores recibe un
token propio, creado para ese arranque, en la variable de la que su herramienta lee
la clave. El proxy de sesión del servidor guarda la clave y la pone en lugar del
token, solo en la dirección propia del proveedor. Un token copiado fuera de la
sesión no recibe respuesta del proveedor. El proxy de otra sesión lo rechaza, y
ningún proxy lo conserva cuando termina la sesión. Esto funciona con Claude Code
con una clave de Anthropic, Codex con una clave de OpenAI o compatible con OpenAI,
Antigravity con una clave de Gemini, OpenCode con
una clave de Anthropic, OpenAI, xAI o compatible con OpenAI, Qwen Code con una clave de
OpenAI o compatible con OpenAI, Mistral Vibe con una clave compatible con OpenAI, y Kimi
Code o GLM Agent con una clave de Anthropic o compatible con OpenAI. Para cualquier otra herramienta o tipo de clave, la
sesión se rechaza con el motivo. Nunca recurre a una clave en el entorno. Un
proveedor compartido con todos en el servidor es Olivares AI Engineer. Asignar
proveedores y herramientas a personas, grupos o departamentos es Olivares AI
Business.

## Lo que queda fuera del almacén

Dos cosas no están en el almacén, y cada una tiene su motivo.

El inicio de sesión propio de un proveedor, el de una suscripción, pertenece a su
propietario. La herramienta lo escribe en sus propios archivos, en un directorio
personal bajo `accounts/`, `tool-logins/` o `profile-homes/`. Un directorio
personal bajo `accounts/` tiene modo 0700, así que solo el usuario que ejecuta el
servidor puede leerlo. Una cuenta creada como inicio de sesión propio de una persona
solo la usa esa persona. Ninguna otra persona llega a ella, y un administrador solo
ve sus metadatos. El servidor no copia el inicio de sesión en el almacén.

Las claves propias del servidor son archivos del directorio de datos: las claves de
firma, las cuatro claves de sellado y la clave TLS. Una clave no puede estar en el
almacén que sella.

## La red, tal como es

El router, el cortafuegos, el DNS y el Linux de tu organización deciden a qué
direcciones llegan este servidor y sus sesiones. Olivares AI aparta una sesión de
un solo sitio, el propio servidor: la herramienta de una sesión y su terminal llegan
a la red de tu organización y a internet, nunca al loopback del servidor ni a sus
propias direcciones, a las redes de los contenedores en que se ejecuta (una red de
Compose o de puente) ni al servicio de metadatos de la nube o cualquier otra
dirección de enlace local. Un rechazo dice cuál de ellos fue. La clave
del proveedor de la organización nunca entra en una sesión: la sesión tiene un token
propio, que solo el servidor convierte en la clave, en la dirección del propio
proveedor. Lo que llama cada herramienta, para tu cortafuegos, figura en
[Network destinations per tool](/es/reference/network-destinations/) (en inglés).

Una sesión conserva una red propia, que pasta (paquete `passt`), o slirp4netns donde
pasta falta o no puede unirse a una sesión (el pasta antiguo de Debian 12), encamina a la red del servidor; los paquetes exigen uno de
los dos. Cuando `/dev/net/tun` es visible para el motor (la unidad systemd de los paquetes, que
mantiene `PrivateDevices=true` y monta solo ese dispositivo, binario en primer plano, Alpine
OpenRC o un contenedor con `--device /dev/net/tun`), sale cualquier protocolo: Git por SSH,
una base de datos de tu red, cualquier TCP o UDP. El loopback propio del servidor (su API,
una base de datos local) queda fuera del alcance de una sesión, y nada del servidor se
reenvía a una sesión. Sin `/dev/net/tun` (un host o un contenedor sin
`--device /dev/net/tun` que no lo tenga), las sesiones nativas y los terminales de carpeta llegan solo a
HTTP y HTTPS a través del proxy de sesión.

## Quién llega al servidor

El servidor escucha por defecto en todas las interfaces: el puerto 8443 para la
consola y la API, y el puerto 8444 para el listener gRPC que usan los colectores.
Los navegadores solo necesitan el 8443. Define
`--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` en `OLIVARES_EXTRA_ARGS` para
limitar el servidor a su propia máquina. Detrás de un proxy inverso, incluye el
proxy en `--login-trusted-proxies`.
Para mover la consola a otro puerto o servir el certificado de tu empresa, consulta [Cambiar el puerto y el certificado](/es/how-to/change-port-and-certificate/).

No hay ninguna cuenta por defecto. El primer administrador sale del token de
configuración de un solo uso, como en
[Instala Olivares AI en tu red](/es/how-to/install-on-your-network/). Las personas
inician sesión con una dirección de correo y una contraseña. Un administrador puede
pedir un código del autenticador o una passkey como comprobación adicional para las
acciones administrativas. Iniciar sesión con el proveedor de identidad propio de la
organización es Olivares AI Business.

## Lo que alcanza una persona

En Olivares AI Engineer la consola responde a un administrador una pregunta: ¿qué alcanza esta persona y mediante qué concesión? En Personas, elija **Lo que alcanza <nombre>** en la fila de una persona. La vista enumera las carpetas, los proveedores, los secretos que usan los agentes y los servidores MCP que la persona alcanza, y nombra la concesión por la que llega cada uno: «Mediante Engineering», «Mediante el rol de miembro», «Concedido a <nombre>», «Todas las sesiones».

El servidor calcula la vista con las reglas que deciden una sesión, así que no puede enumerar algo que una sesión no recibiría. Muestra nombres y etiquetas, nunca un valor secreto, una credencial ni una dirección, y nada que sea de la propia persona: su carpeta personal, su propia bóveda, su propio inicio de sesión en una herramienta. Una persona lee su propio alcance. El de otra lo lee un administrador de personas, y cada lista solo con el permiso de la página donde se administra ese tipo de cosa. Una persona suspendida o eliminada no alcanza nada, y la vista lo dice.

El alcance de un grupo y de un departamento, y las conexiones y bóvedas compartidas de una persona, son parte de Olivares AI Business; con Olivares AI Engineer la vista los nombra como tales. Olivares AI Community no tiene la vista.

## Cuando una persona se va

Un administrador quita a una persona de la organización en la consola (Personas,
Quitar) o con `DELETE /v1/members/{id}`. Ningún comando `olivares members` quita a
nadie. Quitar a una persona existe en todas las ediciones. Lo que una persona
alcanzaba mediante un secreto para sesiones es de Olivares AI Engineer, y lo que le
llegaba por un grupo o un departamento es de Olivares AI Business. Los párrafos
siguientes dicen qué parte necesita qué edición. El servidor se niega a quitar la
cuenta del propio administrador, a una persona con un rol por encima del suyo y al
último propietario activo de la organización.

La baja es un solo acto. En una transacción el servidor borra la pertenencia de la
persona y sus filas en los grupos de la organización, la saca de los destinos de
los servidores MCP de la organización que la nombran (los servidores MCP son de
Olivares AI Engineer), y revoca los tokens y las
sesiones de inicio de sesión limitados a la organización. Su token se rechaza desde
ese momento. La cuenta en sí y las demás organizaciones de la persona no cambian.
En Olivares AI Business, un directorio que desaprovisiona o desactiva a la persona ejecuta el
mismo acto sin administrador.

La pasada de retirada que despierta la baja termina el trabajo. Borra las
concesiones hechas a la persona, detiene sus sesiones en vivo con el motivo
`Access ended for <person>`, termina sus terminales, retira las cuentas propias de
herramientas de IA de la persona y quita sus homes de inicio de sesión de este
nodo. El trabajo de la persona se conserva: los registros de sesión, las carpetas y
los archivos quedan, detenidos, para que un administrador los traspase. Una sesión
cuyo proceso de herramienta podría seguir en marcha mantiene abierta la retirada
hasta que el proceso termine.

Quien sale de un grupo o de un departamento (Olivares AI Business) conserva sus propias
concesiones, pero no lo que le llegaba por el grupo. Un secreto para sesiones
concedido a un grupo lo mantiene cada sesión en vivo de sus miembros, y sacar a un
miembro del grupo no cambia ninguna concesión. Por eso el servidor pregunta: cada
cinco segundos o antes, pregunta a cada sesión en vivo que mantiene un secreto
concedido si su persona sigue teniéndolo concedido. Una sesión cuya persona ya no
lo tiene se detiene con este motivo:

```text
stopped because <secret> is no longer granted to the person who started this session; resume it to continue without that secret
```

Esto vale para cualquier forma de salir de un grupo: un administrador, SCIM o LDAP.
Una sesión que la persona inicia después no mantiene nada del grupo, y quienes
siguen en él conservan lo suyo.

Quien pudo leer una contraseña la sigue conociendo cuando se va. La baja conserva,
por nombre, lo que la organización debería sustituir. Un administrador lo lee una
vez que la persona se ha ido con `GET /v1/members/{id}/to-replace` (permiso
`user:write`). La respuesta contiene `session_secrets`, los secretos que se dieron
a las sesiones de la persona, y `vault_items`, los elementos de las bóvedas
compartidas que la persona podía leer. La segunda lista está siempre vacía fuera de
Olivares AI Business, la única edición con bóvedas compartidas. También contiene `removed_at`,
y `unread` cuando las listas no se pudieron leer antes de la baja. Contiene solo
nombres, nunca un valor. La ruta responde 404 para una persona que nunca fue
quitada. Cada lectura es una entrada del registro de auditoría. Ninguna pantalla de
la consola ni ningún comando muestra aún esta lista, así que léela por la API. Si el
servidor se detiene entre la baja y el guardado de la lista, la lista se pierde.

## Copia de seguridad y restauración en otra máquina

Un servidor hace copias de seguridad por sí solo desde su primer arranque: se guarda
una copia diaria como programación, se escribe en `backups/` y se sella con
`dr-recovery.key`, salvo que indiques tu propio archivo de contraseña. Esos archivos
comparten disco con los datos, así que copia los paquetes a otro lugar y guarda la
clave fuera del servidor.
[Copia de seguridad y restauración](/es/how-to/backup-and-restore/) tiene los
comandos.

Para restaurar en otra máquina:

1. Instala Olivares AI en la máquina nueva. Un paquete arranca el servicio en el acto:
   detenlo con `sudo systemctl stop olivares`. Una restauración se niega mientras un
   motor responde por el directorio de datos.
2. Copia un paquete y su archivo de contraseña o de clave.
3. Ejecuta `sudo olivares dr restore --in <paquete> --passphrase-file <archivo> --data-dir /var/lib/olivares --force --operator "<your name>" --reason "<why>"`.
   `--force` y la declaración de quién restaura y por qué reemplazan el servidor
   nuevo y vacío que arrancó el paquete. Lo que escribe la restauración pertenece a la
   cuenta del servicio, como los archivos propios del motor.
   Añade `--files-root <directorio>` para colocar las carpetas registradas bajo un
   directorio de la máquina nueva.
4. Lee la última línea. `key custody intact` significa que se abre cada valor
   sellado. Si dice `sealer keys NOT restored`, nombra cada clave. Una clave que en
   el servidor antiguo venía de una variable `OLIVARES_*_KEY` no está en el paquete:
   define el mismo valor en la máquina nueva, para la restauración y para el
   servicio. Haz lo mismo con `OLIVARES_EXECUTION_ENVIRONMENT_ID` si el servidor
   antiguo la definía.
5. Detén el servidor antiguo. El servidor restaurado es el mismo servidor movido,
   con la misma identidad, así que no deben funcionar los dos.
6. Arranca el servidor nuevo (`sudo systemctl start olivares`). El paquete lleva los
   archivos TLS del servidor, así que el servidor nuevo sirve el certificado que tenía
   el antiguo, en los nombres para los que se creó su autoridad. Haz que esos nombres
   apunten a la máquina nueva: los dispositivos que confiaban en el servidor antiguo no
   necesitan nada. Un dispositivo que confió en la primera autoridad de la máquina nueva
   debe confiar en la restaurada, como en
   [Instala Olivares AI en tu red](/es/how-to/install-on-your-network/). Los archivos
   propios de la máquina nueva quedan al lado como `*.pre-restore-<time>`.

## Vigilar el servidor desde la consola

La consola tiene tres pantallas para quien administra el servidor. Están en todas
las ediciones. Copias de seguridad y Actualizaciones son para un administrador del
servidor: la cuenta superadmin, permiso `system:admin`. Operaciones se abre con
`health:status:read` y muestra el host solo a un administrador del servidor. Quien
puede abrirla sin ese permiso ve una nota que dice quién puede.

**Operaciones** (`/operations`). La sección Host empieza con una frase. Es «El host
tiene disco y memoria suficientes.» salvo que el disco que guarda las carpetas de
sesión, o la memoria, estén al 90 % o más. Entonces nombra cada uno, por ejemplo
«El disco que guarda tus datos está lleno al 95 %. La memoria está en uso al
94 %.» Debajo están la carga, la CPU y la memoria de las últimas 24 horas, cada
sistema de archivos y el disco que usa cada carpeta de sesión. Un host que no es
Linux dice que no puede informar de estas cifras. Quien tiene `sessions:live:read` ve también las
sesiones en vivo por herramienta y por persona. Un administrador del servidor ve
también, entre las cifras de arriba, la última copia. Dice hace cuánto se hizo, o «Aún ninguna», o «Más antigua que tu
objetivo de copias» cuando se supera el objetivo de punto de recuperación de la
programación. Abre Copias de seguridad.

**Copias de seguridad** (`/backups`). La lista muestra cada paquete con su fecha,
tamaño, duración, motor y si fue verificado. Puedes crear una copia (la frase de
contraseña que das sella el paquete), descargar una, inspeccionar su manifiesto, que
es lo que traería una restauración y lo que no está en ella, y borrar una. La
pestaña Programación fija la expresión cron, la retención en días y el control
dual. Para restaurar, sube un archivo `.drbundle`, da su frase de contraseña y
escribe `RESTORE`. La restauración termina con la instrucción de reiniciar el
servidor. Con el control dual activado, una restauración que empieza desde la
consola espera a que la apruebe una segunda cuenta de administrador distinta, y lo
mismo el borrado de una copia. Desactivar el control dual surte efecto una hora
después. No cubre `olivares dr restore` en el host. Un almacén PostgreSQL se
restaura solo en un destino separado y vacío, y un segundo administrador debe
aprobarlo. [Copia de seguridad y restauración](/es/how-to/backup-and-restore/) tiene
los comandos.

**Actualizaciones** (`/updates`). Muestra la versión que se ejecuta, la versión
firmada más reciente del canal del servidor, si su firma está verificada y las
cinco primeras líneas de sus notas. **Comprobar de nuevo** consulta el canal por la
red. La página dice que hagas antes una copia. Su botón de instalar verifica la
versión firmada, reemplaza el binario y reinicia el servidor una vez. El reinicio
detiene las sesiones en ejecución, y cada una se puede reanudar después. Donde la
consola no puede instalar, la página dice que ejecutes `olivares upgrade` en el
servidor. Para volver atrás, restaura en la versión anterior la copia que hiciste
primero. En el appliance de Olivares AI, `sudo olivares upgrade rollback` lo hace.

## Actualizar

Haz primero una copia de seguridad. Actualiza un paquete con el gestor de paquetes,
o un binario con `olivares upgrade`. Una actualización `.deb` o `.rpm` toma una
instantánea del almacén antes de que el servidor lo migre. En PostgreSQL, el
paquete rechaza la actualización antes de desempaquetar salvo que el servicio tenga
`--admin-dsn` en `OLIVARES_EXTRA_ARGS` (o `--allow-privileged-db-role`) o, para el
PostgreSQL que el servidor gestiona él mismo, un `postgres/admin.dsn` guardado en el
directorio de datos, y `pg_dump` esté instalado. El rechazo nombra lo que falta.
[Actualizar y revertir](/es/how-to/upgrade-and-rollback/) tiene los pasos y el
camino de vuelta.
