---
title: "Reemplazar las claves de un servidor"
description: >-
  Reemplaza una clave del directorio de datos que alguien pudo leer o cambiar: qué
  hace cada clave, cómo se reemplaza y qué cambia para personas, dispositivos y copias.
---

Usa esta página cuando creas que alguien leyó o cambió una clave del directorio de datos del
servidor. En una instalación por paquete es `/var/lib/olivares`. Busca el archivo en la tabla y
sigue su sección.

Una clave nueva no deshace lo que alguien ya leyó. Si esa persona pudo leer todo el directorio
de datos, reemplaza todas las claves de la tabla que tienen pasos aquí. Después cambia las claves de los proveedores y
los secretos que guarda el servidor, en el servicio que los emitió.

## Antes de empezar

1. Cierra la vía de entrada: la cuenta, la copia del disco o la copia de seguridad que alguien leyó.
2. [Haz una copia de seguridad](/es/how-to/backup-and-restore/) y guárdala fuera del servidor.
3. Detén el servidor: `sudo systemctl stop olivares`. Solo
   `olivares certificate replace-authority` lo necesita en marcha.
4. Si varios servidores usan una misma base de datos, detenlos todos.

Los comandos `olivares keys` preguntan quién eres (`--actor`) y por qué lo haces (`--reason`). El
registro de auditoría guarda ambas cosas.

## Las claves

| Archivo | Qué hace | Cómo se reemplaza | Qué cambia |
|---|---|---|---|
| `totp-seed.key` | Protege los registros de las aplicaciones de autenticación | [`olivares keys rotate-totp`](#aplicaciones-de-autenticación-totp-seedkey) | Nadie tiene que registrarse otra vez |
| `secret-store.key` | Protege las claves de los proveedores y los demás secretos guardados | [`olivares keys rotate-store`](#secretos-guardados-secret-storekey) | No hay que introducir nada otra vez |
| `erasure-tombstone.key` | Protege el registro de personas borradas, que se aplica de nuevo al restaurar una copia | [`olivares keys rotate-erasure`](#registro-de-borrados-erasure-tombstonekey) | Nada: el registro se conserva |
| `sso-secret.key` | Protege los secretos del inicio de sesión único | [`olivares keys reset-sealer --key sso`](#inicio-de-sesión-único-y-eventos) | Community: nada. Business: introduce otra vez cada secreto de cliente |
| `eventing-secret.key` | Protege los secretos de las suscripciones a eventos | [`olivares keys reset-sealer --key eventing`](#inicio-de-sesión-único-y-eventos) | Community: nada. Engineer y Business: da un secreto nuevo a cada suscripción |
| `tls.key` y `tls.key.ca` | La clave del servidor y la de su propia autoridad de certificación | [`olivares certificate replace-authority`](#el-certificado-del-servidor-tlskey-y-tlskeyca) | Cada dispositivo debe volver a confiar en el servidor |
| `audit-signing.key` | Firma el registro de auditoría | [Aún sin pasos](#registro-de-auditoría-audit-signingkey) | No se sabe |
| `dr-recovery.key` | Protege las copias de seguridad programadas | [A mano](#copias-programadas-dr-recoverykey) | Las copias programadas antiguas solo se abren con la clave antigua |
| `sftp-host-key` | Identifica el servidor ante los clientes SFTP | [A mano](#otras-claves) | Los clientes SFTP avisan de que la clave del host cambió |
| `policy-signing.key` | Firma los archivos de políticas que otros equipos descargan | [A mano](#otras-claves) | Esos equipos rechazan los archivos nuevos hasta que fijes la clave nueva en cada uno |
| `catalog-signing.key` y `memory-portability.key` | Firman las entradas del catálogo y la memoria exportada | [A mano](#otras-claves) | Community: nada. Engineer y Business: no se sabe |
| `communication-content-keyring.json` y `communication-cursor-keyring.json` | Protegen los mensajes (Engineer y Business) | [Aquí no hay pasos](#otras-claves) | Sin las claves antiguas, el servidor no puede abrir los mensajes anteriores |
| `acme-account.key` | La cuenta del servidor en el servicio de certificados (ACME) | No se sabe | No se sabe |

### Aplicaciones de autenticación (`totp-seed.key`)

```sh
sudo systemctl stop olivares
sudo olivares keys rotate-totp --data-dir /var/lib/olivares --actor <tú> --reason "la clave pudo ser leída"
sudo systemctl start olivares
```

Todos inician sesión con la aplicación de autenticación y los códigos de recuperación que ya
tienen. Haz después una copia de seguridad nueva. Una copia anterior trae de vuelta la clave
antigua: después de restaurar una, ejecuta el comando otra vez.

Si la clave viene de `OLIVARES_TOTP_SEED_KEY`, ejecuta el comando con `--next-key-file <ruta>` y
sigue lo que imprime.

### Secretos guardados (`secret-store.key`)

Este comando necesita una copia de seguridad hecha justo antes, con el servidor detenido:

```sh
sudo systemctl stop olivares
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/before-rotation.drbundle --passphrase-file <archivo-de-frase>
sudo olivares keys rotate-store --data-dir /var/lib/olivares \
  --backup /var/backups/olivares/before-rotation.drbundle --passphrase-file <archivo-de-frase> \
  --actor <tú> --reason "la clave pudo ser leída"
sudo systemctl start olivares
```

El ejemplo es para SQLite. Haz después una copia de seguridad nueva: es la primera que contiene la
clave nueva.

### Registro de borrados (`erasure-tombstone.key`)

```sh
sudo systemctl stop olivares
sudo olivares keys rotate-erasure --data-dir /var/lib/olivares --actor <tú> --reason "la clave pudo ser leída"
sudo systemctl start olivares
```

Un servidor que nunca borró a una persona no tiene ese archivo, y el comando lo dice. Ninguna
copia de seguridad contiene el registro ni su clave. Si guardas una copia de
`erasure-tombstones.jsonl` y `erasure-tombstone.key` para restaurar en otro host, copia los dos
otra vez.

### Inicio de sesión único y eventos

Ningún comando abre estos secretos con la clave antigua. Olivares AI Community no guarda ninguno, así
que solo recibe una clave nueva. En Olivares AI Engineer y Business el servidor los elimina y tú los
introduces otra vez.

```sh
sudo systemctl stop olivares
sudo mv /var/lib/olivares/sso-secret.key /root/
sudo olivares keys reset-sealer --key sso --confirm-lost-key --data-dir /var/lib/olivares --actor <tú> --reason "la clave pudo ser leída"
sudo systemctl start olivares
```

Después introduce otra vez el secreto de cliente de cada configuración de inicio de sesión único.
Para los eventos, mueve `eventing-secret.key` y usa `--key eventing`. Después da a cada suscripción
un secreto de firma nuevo y su credencial de entrega, y pon el secreto nuevo en el programa que
recibe los eventos. No hemos ejecutado estos pasos en Engineer ni en Business, y no
sabemos qué ocurre con las notificaciones del navegador.

### El certificado del servidor (`tls.key` y `tls.key.ca`)

Ejecuta esto con el servidor en marcha y con sesión iniciada como administrador:

```sh
olivares certificate replace-authority --reason "la clave pudo ser leída" --yes
```

El servidor se reinicia con una autoridad nueva y una clave nueva. Cada dispositivo lo rechaza
hasta que abras `/trust` en él y confíes en la autoridad nueva. Quita la autoridad antigua de cada
dispositivo, porque su clave todavía puede firmar para los nombres del servidor.

Si el servidor usa el certificado de tu empresa, pide a tu autoridad de certificación uno nuevo
con una clave nueva y revoca el antiguo. Después ejecuta `olivares certificate upload`. Consulta
[Cambiar el puerto y el certificado](/es/how-to/change-port-and-certificate/).

### Registro de auditoría (`audit-signing.key`)

No muevas ni reemplaces este archivo a mano. Las entradas antiguas del registro ya no se podrían
verificar con la clave nueva y el servidor podría negarse a hacer una copia de seguridad. Si crees que
alguien leyó esta clave, deja el servidor como está.

Si la clave está en un archivo sellado o en un KMS (Olivares AI Business), sigue en su lugar la
[guía de operación para rotar claves](https://github.com/olivaresai/olivares/blob/main/deploy/runbooks/key-rotation.md) (en inglés).

### Copias programadas (`dr-recovery.key`)

El servidor no vuelve a crear esta clave, así que pon una nueva en su lugar:

```sh
sudo systemctl stop olivares
sudo mv /var/lib/olivares/dr-recovery.key /root/dr-recovery-old.key
openssl rand -base64 32 | sudo install -m 0600 -o olivares -g olivares /dev/stdin /var/lib/olivares/dr-recovery.key
sudo systemctl start olivares
```

Guarda una copia de la clave nueva fuera del servidor. Guarda la antigua con las copias antiguas:
solo se abren con ella. Quien leyó la clave antigua también puede abrirlas, así que mantén esas
copias fuera de su alcance.

### Otras claves

Para `sftp-host-key`, `catalog-signing.key`, `policy-signing.key` y `memory-portability.key`, detén
el servidor, saca el archivo de él y arráncalo otra vez. El servidor crea uno nuevo. Los clientes
SFTP avisan de que la clave del host cambió hasta que la aceptes en cada uno.

Después de reemplazar `policy-signing.key`, cada equipo que descarga su política de este servidor
(`olivares claude-policy pull`) rechaza los archivos nuevos. Pon la huella de la clave nueva en cada
uno con `--pin-key-fingerprint`. `olivares claude-policy publish` la imprime.

Olivares AI Engineer y Business guardan además dos anillos de claves para los mensajes:
`communication-content-keyring.json` y `communication-cursor-keyring.json`. Esta página no tiene pasos
para ellos. No los muevas ni quites ninguna de sus claves: el servidor no puede abrir un mensaje sin la
clave que lo selló. La [referencia de configuración](/es/reference/configuration/) describe los dos archivos.
