---
title: "Copia de seguridad y restauración"
description: >-
  Copias de seguridad cifradas y seguras para la continuidad del ledger con
  olivares dr: bundles programados para SQLite y Postgres, la restauración que
  verifica la cadena, el simulacro que puedes ejecutar sin tocar producción — y
  las dos claves que deciden si tu evidencia sobrevive.
---

La copia de seguridad de Olivares AI tiene un trabajo más difícil que la mayoría:
debe volver con su **ledger con alteraciones detectables demostrablemente intacto**. `olivares dr`
está construido en torno a ese requisito — cada bundle registra las puntas de cadena
por tenant, la restauración **falla con código distinto de cero si el ledger restaurado
no es seguro para la continuidad**, y `dr drill` comprueba la continuidad del
ledger del backup a la restauración sobre un ledger sintético en un directorio
temporal e imprime el RTO medido; con `--scratch-dsn` ejecuta la misma ida y vuelta
sobre PostgreSQL, en bases de datos desechables, e imprime ese RTO junto al de SQLite.
No comprueba concesiones, la custodia de claves ni los efectos posteriores al punto de
restauración, y no toca un directorio de datos de producción.

El bundle se cifra bajo una **KEK que tú proporcionas** — una passphrase derivada con
Argon2id (`--passphrase-file`) o una clave en bruto de 32 bytes de tu KMS
(`--kek-key-file`); se requiere exactamente una. Las claves de firma de auditoría y de
catálogo viajan **selladas** dentro del bundle.

**El control de restauración de DR registrado admite PostgreSQL 15, 16, 17 y 18** (medido en 15.19, 16.15, 17.11 y 18.6). Las demás versiones principales se rechazan con `DR restore control contract: PostgreSQL major <major> is unsupported (verified contracts: 15, 16, 17, 18)`, donde `<major>` es la versión principal detectada del servidor. Un control nunca se repara: tras actualizar la instalación existente a una nueva versión principal, se rechaza un control que no coincida con el catálogo y los permisos de esa versión.

La licencia del servidor también viaja sellada en el bundle, junto con el
documento de confianza que la verifica. Restaurado en el servidor donde se creó,
el bundle devuelve la licencia y esta sigue funcionando; una licencia que ese
servidor ya tenga se conserva. El servidor se reconoce por su identificador de
máquina (`/etc/machine-id`): una máquina virtual clonada con el mismo
identificador cuenta como el mismo servidor y recupera la licencia, así que da a
un clon su propio identificador (`sudo rm /etc/machine-id && sudo systemd-machine-id-setup`)
antes de restaurar en él. Una licencia está activa en un solo servidor a la
vez y es el servicio de licencias quien la mueve, así que, restaurado en otro
servidor, el bundle solo aporta el documento de confianza: la restauración lo dice
antes de empezar y en su última línea, el servidor vuelve sin licencia activa, y
da el comando que la activa allí (`sudo olivares activate --transfer`, o
`sudo olivares license install <file>` para un archivo de licencia). Los bundles
creados antes de la 1.0.2<!-- release-fixed --> no llevan licencia; en una edición de pago la
restauración lo indica. Una licencia que el despliegue aporta con
`OLIVARES_LICENSE_PATH` u `OLIVARES_LICENSE` sigue siendo del despliegue: la copia
la nombra entre lo que deja fuera.

## Qué incluye una copia de seguridad y qué deja fuera

Cada entrada del directorio de datos tiene una regla: el bundle la incluye o la deja fuera por un motivo declarado.

- **Incluido:** el almacén principal (`VACUUM INTO` en SQLite, `pg_dump` en PostgreSQL) y todos los almacenes de módulos declarados en el directorio de datos — incluido `session-cockpit` en Olivares AI Engineer y Business (instantánea con `VACUUM INTO` en SQLite; en PostgreSQL la base de datos lleva las filas y `session-cockpit` la clave y el certificado del nodo); claves de firma y sellado, keyrings locales de comunicación, `execution-environment-id`, archivos TLS del directorio de datos, archivos de renovación ACME (`acme.json`, `acme-account.key`, `acme-credential-namespace`), clave de host SFTP (`sftp-host-key`), diarios de auditoría de activación sin conexión (`enterprise-activation.audit.jsonl`, `enterprise-activation.audit.draining.jsonl`), registro de auditoría de retroceso forzado (`upgrade-audit.log`) y custodia de licencia; los árboles de datos (`profile-homes`, `tool-logins`, `tools`, `tools.jobs`, `session-skill-homes`, `accounts`, `gitpublish`, `skills`, `enterprise-activation.d`, `session-checkpoints`, `outside-stores`, `session-cockpit`); y cada carpeta registrada salvo las marcadas con `backup: false`.
- **Excluido por regla (nombrado en `not_included`):** adjuntos de mensajes (`session-attachments`), worktrees Git de sesión incluido el trabajo sin confirmar (`session-worktrees`), historial de terminal (`terminal-history`), el directorio de vinculación de licencia `connect/` (sus archivos de identidad viajan mediante la custodia de licencia en el mismo host, mientras los bloqueos ligados al host quedan fuera; en otro host reactiva para vincular), carpetas de sesiones ejecutadas sin carpeta registrada (`session-workspaces` y, en Engineer y Business, `local-node-workspaces`: ejecuta las sesiones en una carpeta registrada o copia esas carpetas junto a cada respaldo), archivos temporales, de ejecución, bloqueos, registros (`olivares.log`) y métricas del host, modelos descargados (`ollama`, `model-servers`), `backups/` y `dr-recovery.key`, lápidas de borrado (`erasure-tombstones.jsonl`, `erasure-tombstone.key`, que nunca salen del host) y entradas de puntos de montaje (`lost+found`, archivos de cuotas, `.snapshots`, `.snapshot`, `.zfs`).
- **Enlaces simbólicos:** una carpeta registrada cuya ruta o directorio padre pasó a ser un enlace simbólico se rechaza y aparece en `not_included` (regístrala de nuevo en su ruta real o usa un bind mount). Un subárbol del directorio de datos cuya raíz sea un enlace simbólico (`profile-homes`, `session-cockpit`, etc.) se sigue al hacer la copia y se restaura como un directorio real (los enlaces internos se conservan como enlaces). Los archivos regulares de custodia y estado (`*.key`, TLS, ACME, `sftp-host-key`, `upgrade-audit.log`) se abren con `O_NOFOLLOW`: un archivo enlazado simbólicamente no se copia y figura en `not_included`.
- **Archivos o carpetas desconocidos (CLI salida `7`, API `failed`):** cada archivo o carpeta de primer nivel se decide individualmente (ningún comodín omite un archivo en silencio). Si el directorio de datos contiene una entrada que ninguna versión del servidor declara, tanto la CLI como la API escriben y conservan el bundle sin ella y listan cada ruta en `not_included` (tipo `unknown`). `olivares dr backup`, `dr verify` y `dr drill --from` salen con `7`; las copias desde consola, programadas y verificaciones programadas terminan como `failed` con `failure_reason: "unknown_content"` y las rutas omitidas. Saca tus archivos del directorio de datos o indícalos en `OLIVARES_DR_LEAVE_OUT` (nombres de primer nivel separados por comas) para registrarlos como excluidos y salir con `0`. Los nombres que gestiona el servidor nunca se omiten así. Una carpeta que contiene una carpeta registrada y algo más junto a ella se decide igual, y su motivo nombra lo que hay junto a ella.
- **Bundles de 1.0.0<!-- release-fixed --> a 1.0.5<!-- release-fixed -->:** siguen restaurándose. Como esos bundles no registran `edition`, `dr restore` y `dr verify` en Engineer o Business avisan antes de escribir cuando falta `session-cockpit` (tanto en SQLite como para la clave y el certificado del nodo en PostgreSQL). Los bundles más recientes registran `edition`, por lo que restaurar un bundle de Community en Business no produce falsos avisos. Los bundles de 1.0.0<!-- release-fixed --> a 1.0.5<!-- release-fixed --> no incluían `acme.json`, `acme-account.key`, `acme-credential-namespace`, `sftp-host-key`, `upgrade-audit.log` ni `session-cockpit`; en 1.0.5<!-- release-fixed --> guarda copias junto a cada copia de seguridad y devuélvelas a `/var/lib/olivares/` (modo `0600` en archivos, propietario `olivares:olivares` y `restorecon` en SELinux) después de `dr restore` y antes del primer arranque. `dr restore`, `dr verify` y las notas de una restauración desde la consola nombran estos archivos en un único aviso, salvo `session-cockpit`, que tiene su propio aviso en Olivares AI Engineer y Olivares AI Business. Una restauración sobre un servidor que tiene sus propios archivos de ACME los deja en su sitio, porque el bundle no contiene otros que los sustituyan.

## Hacer la copia de seguridad

Mientras el motor está en ejecución, `olivares dr backup` registra la copia en el
libro de auditoría a través del motor. Inicia sesión una vez en la CLI con la
misma cuenta que ejecuta la copia (`sudo` se ejecuta como `root`, así que
iniciar sesión con tu cuenta no root no basta), o pasa `--token-file <file>` (o
`OLIVARES_TOKEN`):

```bash
sudo olivares login
```

Inicia sesión con una cuenta superadmin o usa el token de una cuenta superadmin (`olivares tokens issue --superadmin`): la entrada de la copia en el ledger es de todo el servidor, así que el token de una organización, sea cual sea su rol, se rechaza antes de que empiece la copia.

**SQLite** (nodo único) — segura mientras `serve` está en ejecución (el snapshot usa
`VACUUM INTO`; el WAL permite la lectura concurrente).

En una instalación por paquete, el directorio de datos y sus claves pertenecen a la cuenta de servicio `olivares`: ejecute la copia con `sudo`, como la restauración más abajo, y escríbala en un directorio que exista. Cree uno una sola vez, propiedad de root y cerrado a los demás:

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

Si falta el directorio de salida, el comando lo dice y lo nombra; si un archivo del directorio de datos no se puede leer, dice cuál y pide `sudo`.

**Postgres** — un `pg_dump --format=custom` consistente impulsado por el mismo comando
(el de abajo), o entrégale un dump prefabricado con
`--snapshot-file`. Ejecutar el dump directamente **requiere `--admin-dsn`**: `pg_dump`
mantiene `row_security=off` y **aborta** como rol de aplicación contra las tablas
`FORCE ROW LEVEL SECURITY`, así que el comando rechaza de entrada en vez de no producir
nada. Para un RPO casi nulo, `--pitr-ref` produce un bundle compañero de claves+manifiesto que
se empareja con tu configuración PITR de archivado de WAL
(`deploy/postgres/backup/pitr-setup.md`); los scripts envoltorio
`deploy/postgres/backup/pg-dump.sh` / `pg-restore.sh` empaquetan el mismo flujo.

En una instalación postgres-prod, ejecútalo como root (tras `sudo olivares login`, o con `--token-file <file>` mientras el motor está en ejecución) con las conexiones que
`olivares setup` escribió para el servicio en `/etc/olivares/secrets`:

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out /var/backups/olivares/olivares-pg-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

`--owner-dsn` es el rol propietario que postgres-prod separa del rol de
aplicación: la copia ejecuta sus comprobaciones de esquema con ese rol y se niega
sin él. Omítelo solo en una base de datos de un único rol.

Dos interruptores de honestidad que conviene conocer:

- La copia de seguridad **se niega a capturar un ledger que no verifica** en el momento
  del backup — `--allow-unverified` existe, queda registrado y no se recomienda.
- Con un snapshot **prefabricado** (`--snapshot-file`/`--pitr-ref`) y sin `--admin-dsn`
  (un rol dedicado `NOSUPERUSER BYPASSRLS`), la copia advierte de que el conjunto de
  tenants capturado puede estar limitado por RLS e **incompleto** — el dump en sí es
  correcto; lo que necesita el rol de administrador es el inventario cross-tenant del
  manifiesto. (Ejecutar `pg_dump` *directamente* es un caso distinto: se rechaza de
  plano, ver arriba.)

**Programación:** cada instalación hace copias de seguridad de sí misma desde su
primer arranque. Si no hay ninguna programación guardada, el motor registra una
copia diaria a las 02:00 UTC conservada 30 días, una prueba semanal de
restauración los domingos a las 03:00 UTC y un objetivo de RPO de 24 horas.
Escribe los bundles en `backups/` dentro del directorio de datos y los sella con
`dr-recovery.key`, una clave generada junto a ellos, salvo que
`OLIVARES_DR_PASSPHRASE_FILE` indique tu propio archivo de passphrase. Puedes
cambiar o desactivar la programación en la página Copias de seguridad de la
consola; una programación guardada, incluida una que hayas dejado vacía, nunca
se sustituye al actualizar. Si una instalación ya contiene bundles en `backups/`
cuando guarda esta programación por primera vez, los conserva todos: la
retención permanece desactivada hasta que la configures. Los bundles comparten
espacio libre con los datos en vivo, así que vigila ese disco en instalaciones
grandes. `olivares dr status` muestra la programación, la última copia y la
última prueba de restauración, y avisa cuando todas las copias residen en el
disco de datos:

```bash
olivares dr status
```

`olivares dr status` se comunica con el motor en ejecución, por lo que usa tu sesión iniciada guardada (o `--server` / `OLIVARES_SERVER_URL` en scripts). En el servidor, inicia sesión una vez con `olivares login` (consulta [La CLI en el servidor](/es/how-to/install-from-packages/)), o ejecútalo con la cuenta del servicio sin iniciar sesión:

```bash
sudo -u olivares olivares dr status
```

Esas copias y su clave comparten disco con los datos, de modo que un fallo del
disco pierde las tres cosas. Añade un destino externo en la página Copias de
seguridad (o copia un bundle con `olivares dr push`) y guarda la clave de
recuperación fuera del host. Para verificar manualmente un bundle programado,
pasa esa clave a `olivares dr verify`:
`--passphrase-file /var/lib/olivares/dr-recovery.key`.
Si alguien pudo leer esa clave o un
bundle, [reemplaza las claves del servidor](/es/how-to/replace-the-keys-of-a-server/).

Para tu propia cadencia o destino, el stack de Compose también incluye un
[perfil de backup](/es/tutorials/getting-started/docker-compose/#3-copias-de-seguridad-dr-cifradas-el-perfil-backup),
el chart de Helm un
[CronJob](/es/tutorials/getting-started/kubernetes/#4-copias-de-seguridad-cifradas-programadas);
en bare metal, programa con cron el comando de arriba. Las cifras de la tabla
son objetivos. En los niveles con cron, el RPO objetivo es el intervalo de
cron. `dr drill` mide el RTO sobre un ledger sintético (restauración,
arranque y verificación): SQLite siempre, PostgreSQL cuando le das
`--scratch-dsn`. No mide el RPO. Los valores de RTO medidos, con su número de
eventos y el host en que se tomaron, están en `docs/DR-RUNBOOK.md`; no son los
objetivos de esta tabla.

| Nivel | Mecanismo | RPO objetivo | RTO objetivo |
|---|---|---|---|
| SQLite | `dr backup` con cron | el intervalo de cron | < 15 min |
| Postgres lógico | `pg-dump.sh` con cron | el intervalo de cron | < 30 min |
| Postgres PITR | base backup + archivado de WAL | ≈ segundos | < 30 min |

Refleja los bundles **fuera del sitio** y mantén la KEK **separada de los bundles**
(3-2-1): una copia en el mismo host no es recuperación ante desastres, y un bundle que
viaja con su passphrase no está cifrado en ningún sentido que importe.

## Simulacro — antes de necesitarlo

`dr verify` comprueba un bundle **sin tocar tu directorio de datos**. En SQLite
lo restaura en un directorio temporal y verifica la continuidad del ledger, y
sale con código distinto de cero si esa comprobación falla. En Postgres, dale un
servidor temporal con `--scratch-dsn`: crea allí una base de datos desechable con
sus propios roles, restaura el bundle en ella, verifica el ledger y elimina ambas
cosas. Ejecuta la comprobación con:

```bash
sudo olivares dr verify --in /var/backups/olivares/olivares-dr-<ts>.drbundle \
  --passphrase-file <your-dr-passphrase-file>

# Postgres: a superuser maintenance DSN of the server (the role olivares setup uses)
sudo olivares dr verify --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --passphrase-file <your-dr-passphrase-file> \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

El DSN es una referencia `file:` o `env:`, nunca una credencial en línea. Sin
`--scratch-dsn`, un bundle de Postgres solo se comprueba por su digest y porque sus
claves se descifran, y la salida indica que el ledger no se restauró.

`dr inspect --in <bundle>` imprime el manifiesto (sin necesidad de KEK, sin mostrar
secretos) — qué motor, qué tenants, qué puntas de cadena. Ejecuta el simulacro con la
misma cadencia que la copia de seguridad; un backup no verificado es una esperanza, no
un control.

## Restaurar

Instala primero la misma versión en la máquina, desde el paquete o como
Olivares AI Server. El paquete arranca el servicio en cuanto se instala, así que la
máquina ya tiene un servidor nuevo y vacío: la restauración lo reemplaza. Eso
requiere `--force` y una declaración de quién restaura y por qué (`--operator` y
`--reason`), que se registra en el ledger restaurado. El motor no debe estar en
marcha mientras se reemplazan sus archivos: detenlo, restaura y vuelve a arrancarlo.
Una restauración se niega mientras un motor responde por el directorio de datos, y no
cambia nada.

**SQLite:**

```bash
sudo systemctl stop olivares
sudo olivares dr restore --in /var/backups/olivares/olivares-dr-<ts>.drbundle \
  --data-dir /var/lib/olivares --engine sqlite \
  --passphrase-file <your-dr-passphrase-file> \
  --force --operator "<your name>" --reason "<why>"
sudo systemctl start olivares
```

**PostgreSQL:** primero pon la clave de auditoría que guardaste con tus copias,
el `/etc/olivares/pki/audit-ed25519.pem` de la primera máquina, en la misma ruta de
esta máquina, en lugar de crear una nueva como hace la guía de instalación para un
servidor nuevo:

```bash
sudo install -d -m 0750 -g olivares /etc/olivares/pki
sudo install -m 0640 -g olivares <kept-audit-key> /etc/olivares/pki/audit-ed25519.pem
```

El bundle nombra esa clave y no la lleva: con otra clave, la restauración se niega
y no cambia nada. Después ejecuta `sudo olivares setup` con el perfil
postgres-prod, como en la primera máquina, para que esta tenga su base de datos,
sus roles y sus archivos de conexión, y dale ese archivo cuando pregunte por la
clave de firma de auditoría. Después, lo mismo, con esas conexiones y la de un
superusuario de la base de datos:

```bash
sudo systemctl stop olivares
sudo olivares dr restore --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --data-dir /var/lib/olivares --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --superuser-dsn file:<dba-dsn-file> \
  --passphrase-file <your-dr-passphrase-file> \
  --force --operator "<your name>" --reason "<why>"
sudo systemctl start olivares
```

`--superuser-dsn` nombra un archivo, legible solo por root, con una conexión de
superusuario de PostgreSQL a la propia base de datos de Olivares AI: la conexión
de superusuario que pidió setup, terminada en `/olivares` en lugar de
`/postgres`. La restauración la usa solo para restablecer el inventario de
tenants que instaló setup, que los roles de Olivares AI no pueden recrear; borra
el archivo cuando la restauración esté verificada. En una base de datos de un
único rol, omite `--owner-dsn`.

En PostgreSQL 15, 16, 17 y 18, pon `max_locks_per_transaction = 256` en el
`postgresql.conf` del servidor y reinicia PostgreSQL antes de restaurar:
reemplazar el estado del servidor nuevo borra y vuelve a crear todas las tablas
en una sola transacción, y la tabla de bloqueos por defecto se queda corta para
eso. Sin ello, la restauración falla entera, no cambia nada y nombra el
parámetro. Para encontrar ese archivo, ejecuta `SHOW config_file` como superusuario de
PostgreSQL en el servidor de la base de datos; con PostgreSQL instalado desde paquete:
`sudo -u postgres psql -c 'SHOW config_file'`.

Antes de escribir nada, la restauración comprueba lo que necesita fuera del directorio de datos y en cada sistema de archivos en el que escribe: que puede crear y escribir cada carpeta registrada; en SELinux, que cada carpeta tiene la regla que la etiqueta; que cada sistema de archivos tiene espacio para todo lo que cae en él, contando juntos el almacén, las carpetas y los archivos del directorio de datos cuando comparten uno (el espacio y los inodos que puede usar la cuenta que ejecuta la restauración: como root, cuentan también los bloques que el sistema de archivos reserva para root); y que ni el directorio de datos ni ninguna carpeta están bajo un punto de montaje que el sistema declara sin nada montado. Una línea de `/etc/fstab` declara su punto de montaje salvo que tenga `noauto`; una unidad de montaje de systemd lo declara cuando está habilitada y no enmascarada. Si falta algo, se detiene con el código de salida 5, nombra lo que falta y lo que hay que ejecutar, y deja el directorio de datos como estaba. Para un punto de montaje sin nada montado nombra cada salida, en este orden: el comando que lo monta; `--files-root <directory>`, para restaurar las carpetas en otro lugar; `--force`, para escribir en el disco de debajo (la restauración muestra entonces una línea de aviso por cada una de esas rutas, y el disco, una vez montado, oculta esos archivos); y, para un disco que ya no existe, la línea de `/etc/fstab` o la unidad que lo declara. Si otro programa llena un disco mientras la restauración escribe, una restauración de SQLite devuelve el estado que encontró y lo dice: las copias `*.pre-restore-*` recuperan sus nombres, lo que escribió se elimina y un archivo que reemplazó en una carpeta vuelve.

La restauración se ejecuta como root, porque el bundle y su frase de paso son de
root. El servicio se ejecuta con su propia cuenta, `olivares`, que es la dueña del
directorio de datos: cada archivo que la restauración escribe allí pasa a esa cuenta,
con el modo que le da el motor, así que el servicio arranca sobre los archivos
restaurados sin nada más que hacer. Lo que root ya tenía allí conserva su
propietario. Con `--force`, el store y las claves anteriores quedan junto a los
restaurados como `*.pre-restore-*`; elimínalos cuando estés conforme.

En las carpetas registradas fuera del directorio de datos, los archivos que eran de
`olivares` en el primer servidor pasan a `olivares` en este, sea cual sea su número aquí, y
también las entradas ACL que lo nombraban. La restauración muestra cuántos archivos y
carpetas cambió, con un ejemplo. Los archivos de otras cuentas conservan sus números.
Cuando uno de esos números es el que `olivares` tiene en este servidor, las últimas líneas
de la restauración lo avisan y nombran hasta cinco de los archivos: comprueba de quién son.

Una restauración hecha con una versión anterior no lo hace: los archivos de esas carpetas
conservan los números de propietario y grupo que tenían en el primer servidor. Si
`olivares` tiene otro número en este servidor, el servicio no puede abrir esa carpeta y
responde que no tiene permiso para abrirla. Una versión anterior responde
`workspace root is not a directory on this node`. Ocurre cuando el primer servidor se
instaló con la 1.0.0<!-- release-fixed --> o la 1.0.1<!-- release-fixed --> y este con una versión
posterior, o cuando la cuenta recibió otro número por cualquier otro motivo. Después de
restaurar, compara los números, con la ruta de tu carpeta:

```bash
sudo stat -c '%u:%g %n' /var/lib/olivares
sudo stat -c '%u:%g %n' /srv/larkspur/platform-api
```

Si la segunda línea muestra los números que `olivares` tenía en el primer servidor y no los
de la primera línea, entrega esos archivos a la cuenta de este servidor antes de arrancar el
servicio, una vez por cada carpeta así. Aquí los números antiguos son 999 y 989:

```bash
sudo find /srv/larkspur/platform-api -xdev -uid 999 -exec chown -h olivares {} +
sudo find /srv/larkspur/platform-api -xdev -gid 989 -exec chgrp -h olivares {} +
```

Solo cambia lo que lleva esos dos números: los archivos de otra persona conservan su
propietario, un enlace simbólico cambia él mismo y no el archivo al que lleva, y el contenido
de un sistema de archivos montado dentro de la carpeta no se toca. Olivares AI no añade entradas ACL a
estas carpetas; si tú le diste una a la cuenta, sustitúyela, con los permisos que tenía:
`sudo setfacl -x u:999 -m u:olivares:rw <file>`.

La secuencia de restauración es deliberada: primero las claves de firma (fail-closed al
sobrescribir — `--force` es la anulación explícita), luego el snapshot del store, y
después **arranca el store restaurado y demuestra la continuidad del ledger**, saliendo
con código distinto de cero si la cadena no es segura. Tras cualquier restauración,
vuelve a verificar contra tu pin de checkpoint **fuera de banda** — un snapshot más
antiguo restaurado puede pasar un recorrido ingenuo y aun así fallar la comparación
fuera de banda
([troubleshooting § ledger](/es/how-to/troubleshooting/#el-ledger-falla-la-verificación)).

En Postgres, restaurar en una base de datos que ya contiene un estate se rechaza salvo que lo declares: `--operator` y `--reason` (que se registran en el ledger restaurado) y `--force`. Entonces los objetos del backup reemplazan a los de la base de datos en una sola transacción, así que el estate anterior se reemplaza entero o no se reemplaza nada. Antes de tocar nada guarda un `pg_dump` de la base de datos (a través de `--admin-dsn`, que aquí es obligatorio) junto a las claves de firma anteriores, que permanecen como `*.pre-restore-*`; elimínalas cuando estés conforme.

## En un contenedor

Un servidor arrancado con `docker run` como muestra el [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) guarda sus datos en
el volumen `olivares-data` y se ejecuta con el usuario propio de la imagen, UID
65532. Haz la copia y la restauración con contenedores de un solo uso de la misma
imagen sobre ese volumen, para que cada archivo se escriba como ese usuario, y
guarda la frase de paso y los bundles en directorios del host que sean de ese
usuario.

Una vez, en el servidor:

```bash
sudo install -d -m 0700 -o 65532 -g 65532 /srv/olivares-dr /srv/olivares-backups
sudo sh -c 'umask 077; openssl rand -base64 32 > /srv/olivares-dr/passphrase'
sudo chown 65532:65532 /srv/olivares-dr/passphrase
```

Copia de seguridad y verificación, mientras el servidor sigue en marcha:

```bash
img=$(docker inspect --format '{{.Image}}' olivares)
docker run --rm -v olivares-data:/var/lib/olivares \
  -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups \
  --entrypoint olivares "$img" dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /backups/olivares-dr.drbundle --passphrase-file /dr/passphrase
docker run --rm -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups:ro \
  --entrypoint olivares "$img" dr verify --in /backups/olivares-dr.drbundle \
  --passphrase-file /dr/passphrase
```

Copia `/srv/olivares-backups/olivares-dr.drbundle` fuera del servidor y guarda
`/srv/olivares-dr/passphrase` aparte.

Para restaurar en una segunda máquina, arranca allí un servidor como muestra el
[`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) (un servidor nuevo y vacío en su propio volumen `olivares-data`). Copia en
ella el bundle y la frase de paso y déjalos donde los lee el usuario de ese
servidor:

```bash
sudo install -d -m 0700 -o 65532 -g 65532 /srv/olivares-dr /srv/olivares-backups
sudo install -m 0600 -o 65532 -g 65532 olivares-dr.drbundle /srv/olivares-backups/
sudo install -m 0600 -o 65532 -g 65532 passphrase /srv/olivares-dr/
```

Después detén el servidor, restaura en su volumen y vuelve a arrancarlo. La
restauración reemplaza el servidor nuevo y vacío, lo que requiere `--force` y la
declaración (`--operator`, `--reason`):

```bash
img=$(docker inspect --format '{{.Image}}' olivares)
docker stop olivares
docker run --rm -v olivares-data:/var/lib/olivares \
  -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups:ro \
  --entrypoint olivares "$img" dr restore --in /backups/olivares-dr.drbundle \
  --data-dir /var/lib/olivares --engine sqlite --passphrase-file /dr/passphrase \
  --force --operator "<your name>" --reason "<why>"
docker start olivares
```

El stack de Compose tiene su propio
[perfil de backup](/es/tutorials/getting-started/docker-compose/#3-copias-de-seguridad-dr-cifradas-el-perfil-backup).

## Las dos claves que lo deciden todo

| Clave | Regla |
|---|---|
| **La DR KEK** (passphrase o clave en bruto) | sin ella todo bundle es ruido. Guárdala en un sistema distinto al de los bundles; perder ambas a la vez es el modo de fallo |
| **`/etc/olivares/pki/audit-ed25519.pem`** (postgres-prod) | el servidor firma su ledger con esta clave del operador, y un bundle la nombra sin llevarla. Guarda una copia con tus bundles, en otro lugar que la DR KEK: una restauración en otra máquina necesita la misma clave |
| **`audit-signing.key`** (en el directorio de datos) | haz una copia fuera de banda en el aprovisionamiento — el motor solo **advierte** en el primer arranque, no hay escrow obligatorio, y una clave perdida deja el ledger permanentemente inverificable. Fija también la clave pública fuera de banda (`GET /v1/audit/pubkey`) |

## Las claves de sellado

Otras cuatro claves del directorio de datos sellan lo que guarda el servidor: `secret-store.key` (los
secretos guardados), `totp-seed.key` (registros de la aplicación de autenticación), `sso-secret.key`
(secretos del inicio de sesión único) y `eventing-secret.key` (secretos de las suscripciones a eventos).
El motor las crea en su primer arranque y cada bundle las lleva selladas, así que una restauración las
devuelve junto con lo que sellaron. Una clave que da el entorno (`OLIVARES_SECRET_STORE_KEY` y las
variables equivalentes) es del despliegue: guárdala como guardas la DR KEK.

Haz la primera copia en cuanto termine la configuración inicial. Si se pierde el archivo, una copia hecha
con la clave es la única forma de recuperar lo que se selló con ella: hasta la 1.0.5<!-- release-fixed -->,
un corte de luz en los primeros segundos tras el primer arranque podía dejar esos archivos vacíos. En las
versiones posteriores, el motor escribe cada clave en el disco antes de usarla, y un arranque que encuentra
un archivo de clave vacío dice qué había sellado con ella y cómo recuperarse
([tras un corte de luz](/es/how-to/troubleshooting/#tras-un-corte-de-luz-un-archivo-de-clave-de-sellado-está-vacío)).

Para la custodia basada en KMS de las propias claves de firma (envelopes BYOK, ceremonias
de rotación, `olivares keys`), consulta la
[referencia de la CLI](/es/reference/cli/); para los recorridos de los modos de fallo, la
[página de troubleshooting](/es/how-to/troubleshooting/).
