---
title: "Resolución de problemas (síntoma → diagnóstico → solución)"
description: >-
  La guía de modos de fallo para el operador, destilada de los propios runbooks
  del producto: problemas de arranque y de primera ejecución, fallos de
  readiness, contrapresión de ingesta, fallos de verificación del ledger y los
  avisos que el motor imprime a propósito.
---

Cada entrada sigue la misma forma: el síntoma que ves, cómo confirmar qué
es y la solución. Las líneas de log citadas son las cadenas reales del motor,
así que puedes hacer grep sobre ellas. Donde existe un runbook más profundo, la
entrada enlaza la página correspondiente en lugar de rederivarla.

## Primer arranque y configuración

### Me he perdido el token de configuración

Un reinicio **no** lo vuelve a imprimir (solo se almacena el hash del token, en
`setup.token` en el directorio de datos). Mientras no exista todavía ningún usuario, genera uno de repuesto en el host:
`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` (en un contenedor, `docker exec olivares olivares first-boot --new-token`).
El token anterior deja de funcionar al instante. Esto funciona *solo* en una instalación sin
usuarios, así que no es una vía de toma de control. El motor imprime un token solo donde su salida
no es un log que leen otras cuentas: en una terminal, o en el log del contenedor en
Docker/Kubernetes. Bajo systemd su salida es el journal, que leen los grupos `adm` y `wheel`; ahí
no imprime ninguno y su panel de primer arranque nombra el comando de arriba.
Para elegir tú el token, consulta
[Elegir el token de configuración](/es/how-to/docker-deployment/#elegir-el-token-de-configuración).

### El setup responde `setup_token_unreadable` (HTTP 503)

El motor tiene un fichero de token de setup pero no puede leer un token de él: otra cuenta
es propietaria del fichero, su modo es más amplio que `0600` o su contenido está dañado.
Un token equivocado sigue respondiendo `403 forbidden`; esta respuesta significa que ningún
token puede funcionar hasta que se arregle el fichero. El log del motor nombra el fichero y
el motivo en la línea `api: refused by design` con `code=setup_token_unreadable`. Sustituye
el token como root o como la cuenta del motor y termina el setup con el token que imprime
(no hace falta reiniciar):

```sh
sudo olivares first-boot --data-dir /var/lib/olivares --new-token
```

### `=== FIRST-BOOT SETUP ===` nunca apareció

Ya existen usuarios en ese directorio de datos — no estás en el primer arranque.
O inicias sesión con el administrador existente o, para un arranque genuinamente
nuevo, usa un `--data-dir` nuevo.

### El inicio de sesión dice que el servidor no confía en el proxy inverso

El proxy se conecta desde una dirección que el servidor no conoce, así que el servidor no puede
confirmar que la petición viene de su propia consola. El log del servidor nombra la dirección en la
línea que empieza por `refused a request of this server's console`. Si esa dirección es la de tu
proxy, añádela a `OLIVARES_LOGIN_TRUSTED_PROXIES` (por ejemplo `127.0.0.1/32`) y reinicia el servidor.

Si la página dice que el proxy no transmitió la dirección que abrió el navegador, configura el proxy
para que la envíe en `X-Forwarded-Proto` y `X-Forwarded-Host`, como en
[Detrás de un proxy inverso](/es/how-to/change-port-and-certificate/#detrás-de-un-proxy-inverso).

### En un contenedor, un terminal o una sesión de herramienta no arranca

El contenedor se inició sin una opción que una sesión necesita. El rechazo la nombra, y
[Si los terminales y las sesiones de herramientas no arrancan](/es/how-to/docker-deployment/#si-los-terminales-y-las-sesiones-de-herramientas-no-arrancan)
dice qué cambiar.

### El motor advierte sobre claves en el primer arranque

```text
generated a new audit signing key; back it up path=/var/lib/olivares/audit-signing.key
generated a local TLS certificate; clients must trust it, or pin it with --pin-sha256=<pin_sha256> (that value, verbatim) cert=/var/lib/olivares/tls.crt cert_fingerprint_sha256=d38567e8…378c4e7f pin_sha256=JsdrhrY77Me8miAmobJsqamE3NDWIOSBrDTwbHkyCD0
```

Ambos son deliberados, y el primero es el que muerde más tarde: **no hay
escrow forzado** — copia `audit-signing.key` fuera de la máquina ahora, y fija la
clave pública (`GET /v1/audit/pubkey`) fuera de la máquina, o un futuro compromiso del host
te dejará sin poder demostrar la integridad de tu propio ledger
([copia de seguridad y restauración](/es/how-to/backup-and-restore/#las-dos-claves-que-lo-deciden-todo)).

La línea de TLS imprime **dos** resúmenes, y no son intercambiables:
`cert_fingerprint_sha256` es el resumen del certificado, el que muestra un
navegador; `pin_sha256` es el resumen del SPKI de la hoja, y es el único que
compara `--pin-sha256`. Copia ese valor literalmente:

```bash
olivares status --server https://127.0.0.1:8443 \
  --pin-sha256 JsdrhrY77Me8miAmobJsqamE3NDWIOSBrDTwbHkyCD0
```

Fijar en su lugar la huella del certificado no falla como valor de bandera
inválido — es un resumen de 32 bytes bien formado, así que se intenta la
conexión y se rechaza con `TLS SPKI pin mismatch`, que indica el valor que
deberías haber usado. Con `curl --pinnedpubkey sha256//…` añade el relleno `=`
final: el motor imprime base64 sin relleno a propósito, para que el valor salga
sin comillas en el log y sobreviva a un copiar y pegar, pero curl exige la forma
con relleno.

### Tras un corte de luz, un archivo de clave de sellado está vacío

El motor guarda cuatro claves de sellado en su directorio de datos y las crea en el primer
arranque:

| Archivo | Qué se sella con ella |
|---|---|
| `secret-store.key` | los secretos guardados: claves de proveedor, credenciales de conexiones y de MCP, elementos de la caja fuerte |
| `totp-seed.key` | los registros de la aplicación de autenticación (inicio de sesión en dos pasos) |
| `sso-secret.key` | los secretos de cliente y las claves de proveedor de servicio del inicio de sesión único |
| `eventing-secret.key` | los secretos de firma y las credenciales de entrega de las suscripciones a eventos; la clave de Web Push se deriva de ella |

Hasta la 1.0.5<!-- release-fixed --> el motor las escribía sin forzar su paso al disco. Un corte
de luz, o una máquina virtual detenida en seco, en los primeros segundos tras el primer arranque
podía dejar las cuatro con 0 bytes: se midieron hasta 25 a 40 segundos en ext4 y de 3 a 22
segundos en XFS. Todo lo que se guardó en esos segundos quedó sellado con una clave que nunca
llegó al disco, así que nada puede abrirlo ya. No se pierde nada más: los usuarios, las sesiones,
el ledger de auditoría y las claves de firma están enteros. En las versiones posteriores a la
1.0.5<!-- release-fixed --> cada clave está en el disco antes de que el motor la use.

En una versión hasta la 1.0.5<!-- release-fixed -->, cada arranque registra entonces:

```text
level=ERROR msg="secret-store: sealer unavailable; secret writes and store: references are disabled until fixed" err="eventing: \"/var/lib/olivares/secret-store.key\" is not a valid sealer key file"
```

y cada secreto nuevo se rechaza con `503 secret_store_unavailable`.

**Qué hacen al arrancar las versiones posteriores a la 1.0.5<!-- release-fixed -->.** Para cada
archivo de clave de sellado que esté vacío, cortado o ausente, el motor cuenta lo que el store
guarda sellado con ella, sin abrir nada:

- **Nada.** Una clave nueva ocupa su lugar, en el disco antes de usarse, y el registro dice
  `sealer keys: … nothing was sealed under it: a new key took its place`. Un archivo que tenía
  algo se conserva a su lado como `<name>.unusable-<time>`; uno vacío se elimina. Un comando que
  se ejecuta a mano, como `olivares secrets put`, no sustituye la clave del store de secretos y
  dice por qué: solo el motor sabe si tiene esa clave de su propio entorno. Arranca antes el
  motor una vez.
- **Algo, o no se puede contar** (el store no responde, o una organización está suspendida). No se
  crea ninguna clave nueva, porque ocultaría que esos valores ya no se pueden abrir nunca. El
  archivo se deja como está, esa función queda apagada y el resto del servidor arranca. El registro
  dice qué se ha perdido y el único comando que empieza de nuevo
  (`level=ERROR msg="sealer keys: /var/lib/olivares/secret-store.key is empty, and 1 stored
  secret(s) sealed under it cannot be opened any more …"`), `olivares doctor` falla su comprobación
  `sealer-keys` con la misma frase, la página Secretos de la consola dice que la clave se ha perdido
  y que un administrador ejecute `olivares doctor`, la lista de claves (`GET /v1/console/keys`) marca
  la clave como perdida con el recuento y el comando, y la escritura de un secreto rechazada lleva
  la clave de solución `secret_store_key_lost`.

Mientras una clave está perdida se siguen haciendo copias de seguridad y no se borra ninguna
anterior, porque una de ellas puede contener la única copia de la clave. Si el archivo de la clave se
borró con el servidor en marcha, `olivares dr backup` solo puede saberlo por una copia anterior, en la
misma carpeta que la nueva, que contenga la clave. Si ejecutas `olivares dr prune --offsite`,
detenlo hasta que la clave haya vuelto.

**La salida.** Si una copia hecha con la clave la contiene, devuélvela a su sitio: restaura la copia
(`olivares dr restore`) o copia el archivo de vuelta con modo `0600` y la cuenta del motor como
propietaria. Si no, empieza de nuevo con el motor detenido:

```sh
sudo systemctl stop olivares
sudo olivares doctor
sudo olivares keys reset-store --data-dir /var/lib/olivares --confirm-lost-key --actor <you> --reason "secret-store.key empty after a power cut"
sudo systemctl start olivares
```

`reset-store` aparta el archivo inservible, escribe una clave nueva, elimina los secretos guardados
que ya nada puede abrir y registra `secret.store_key.reset` en el ledger de auditoría. Vuelve a
introducir esos secretos con los mismos nombres y haz después una copia nueva. Para las otras tres
claves, `olivares doctor` nombra `olivares keys reset-sealer --key totp|sso|eventing` con los mismos
flags: escribe una clave nueva y registra `keys.sealer.reset`. Con `totp` elimina también los registros
que ya nada puede verificar, así que esas personas inician sesión con su contraseña y vuelven a
registrar su aplicación de autenticación; con `sso`, vuelve a introducir el secreto de cliente o la
clave de proveedor de servicio de cada configuración; con `eventing`, da a cada suscripción un secreto
de firma nuevo y otra vez su credencial de entrega.

Cuando varios servidores comparten un store PostgreSQL, no empieces de nuevo como primera medida: un servidor sin
la clave es casi siempre uno al que no se le dio. Dale la clave que usan los demás (el mismo
`OLIVARES_SECRET_STORE_KEY` o las variables equivalentes de las otras claves, o una copia del archivo de
la clave). Empezar de nuevo elimina lo que los otros servidores aún abren. En un store así, un servidor
cuya `secret-store.key` está vacía, cortada o ausente no crea una clave propia mientras el store tenga
registrada la clave con la que trabaja.

La copia de seguridad que hagas antes de recuperarte también se hace: deja fuera los archivos que no
contienen clave, los nombra y lleva el resto.

**En una versión hasta la 1.0.5<!-- release-fixed -->.** Actualiza a la versión que la sigue y sigue la
salida de arriba. Si aún no puedes actualizar: no basta con eliminar los archivos vacíos, porque el
siguiente arranque crea claves nuevas y luego se niega con
`secret store key does not match the key in effect for this store`. Detén el motor, elimina solo los
archivos de clave vacíos (`sudo find /var/lib/olivares -maxdepth 1 -name '*.key' -size 0 -delete`),
ejecuta el comando `olivares keys reset-store` de arriba y da la clave que escribió a la cuenta del
motor, porque esas versiones la dejan a `root`
(`sudo chown olivares:olivares /var/lib/olivares/secret-store.key`). Después ejecuta
`sudo systemctl reset-failed olivares` y arranca el motor.

## Diagnóstico de la instalación del host

La referencia CLI generada describe `olivares doctor` así: diagnose this host
installation without printing secrets
([CLI](/es/reference/cli/#command-olivares-doctor)). Los flags incluyen `--data-dir`, `--mode` (`auto` \| `user` \| `system`), `--init` (`auto` \| `systemd` \| `openrc` \| `launchd`), `--config`, `--unit`, `--binary`, `--server`, `--timeout`, `--ca-cert`, `--audit-tenant`, `--check-updates`.
No trates esta tabla como texto de ayuda extra; es ese comando generado. En una
instalación por paquete, ejecuta `sudo olivares doctor` para que compruebe la
instalación del sistema en lugar de tu directorio personal de usuario.

### `agentops-layout` check

`olivares doctor` informa una comprobación llamada `agentops-layout`
(`cmd/olivares/cmd_doctor.go` `doctorAgentOpsCheck`).
No es un subcomando. Mide el layout AgentOps nativo que registra el manifiesto
de propiedad: el drop-in gestionado debe existir con su mode y debe nombrar el
`HOME` de claude, el directorio de tokens y el workspace registrados; el runtime
env debe existir con un mode de configuración (los valores nunca se leen); el
workspace debe ser un directorio (`docs/RELEASE-INSTALLER.md`).

Estados que devuelve la comprobación:

| Status | When |
|---|---|
| `not_applicable` | no readable manifest; malformed manifest; or the manifest records no AgentOps files (`dropin`, `runtime-env`, `workspace_dir` all empty) |
| `fail` | drop-in does not reference a recorded token (`$dataDir/claude-home`, `$dataDir/run`, or `workspace_dir`); workspace path is absent or is not a directory |
| `unknown` | drop-in or workspace is not readable |
| `pass` | drop-in, runtime-env (values not read) and workspace directory agree with the record |

Required es false hasta que el manifiesto registra al menos un fichero AgentOps;
entonces la comprobación es required. Las cadenas de remediación que imprime el
motor incluyen
`rerun install-agentops.sh; the managed drop-in and the recorded layout disagree`
y `recreate the recorded workspace or rerun install-agentops.sh with OLIVARES_WORKSPACE_DIR`.

Tanto el texto como `-o json` contienen nombres de clave y rutas, pero nunca
valores de configuración (`docs/RELEASE-INSTALLER.md`).

### Comprobación `secret-store-key`

`olivares doctor` informa de una comprobación llamada `secret-store-key`. Compara la clave del store que
usaría el motor de este host (`OLIVARES_SECRET_STORE_KEY`, o si no `secret-store.key` en el directorio de
datos) con el valor de comprobación que el store registra para la clave bajo la que está sellado. Lee el
store sin arrancar el motor y no cambia nada. El valor de comprobación es un MAC con clave de una
etiqueta fija bajo la clave, nunca la clave.

| Estado | Cuándo |
|---|---|
| `not_applicable` | todavía no hay clave del store, así que no hay nada sellado |
| `pass` | la clave es la del store; en un store creado antes de que existiera el valor de comprobación, la clave abre los secretos almacenados y el motor registra el valor de comprobación en su próximo arranque |
| `fail` | `secret store key does not match the key in effect for this store`, o `secret-store-next.key` quedó de un `olivares keys rotate-store` interrumpido |
| `unknown` | la clave o el store no los puede leer la cuenta que ejecutó doctor |

Una clave que no es la del store es la razón por la que el motor no arranca: `olivares serve` se detiene
con la misma frase y el mismo siguiente paso. Dale al nodo la clave que usan los demás nodos del store:
define `OLIVARES_SECRET_STORE_KEY` con su valor (tras `olivares keys rotate-store`, la clave de su
`--next-key-file`), o devuelve la `secret-store.key` bajo la que se selló el store (una copia de seguridad
hecha con ella la contiene). La comprobación es obligatoria en cuanto hay una clave que comparar.

Para un store que `olivares serve` recibe solo con `--dsn`, pase a doctor los mismos
`--engine` y `--dsn` (también como referencia `file:` o `env:`); sin ellos doctor no
puede nombrar ese store e informa `unknown`.
En una instalación con paquete, doctor toma la clave y el store que usted no indique de
la configuración del servicio, `/etc/olivares/olivares.env`.

Si la clave del store se ha perdido para siempre (ningún nodo la tiene y ninguna copia de
seguridad la guarda), ejecute con el motor detenido
`olivares keys reset-store --confirm-lost-key --actor <quién> --reason <por qué>`. En una
sola transacción elimina cada secreto guardado que la clave en vigor no abre y el registro
del store de su clave perdida, y escribe una entrada en el registro de auditoría
(`secret.store_key.reset`) con el actor, el motivo y lo que eliminó, por nombre y tipo,
nunca un valor. Arranque el motor, que registra la clave en vigor, y vuelva a introducir
los secretos eliminados con los mismos nombres. No se puede deshacer.

### Comprobación `sealer-keys`

`olivares doctor` informa de una comprobación llamada `sealer-keys`. Mira los cuatro archivos de clave de
sellado del directorio de datos, lee el store sin arrancar el motor y no cambia nada. Una clave que dan
`OLIVARES_SECRET_STORE_KEY`, `OLIVARES_TOTP_SEED_KEY`, `OLIVARES_SSO_SECRET_KEY` u
`OLIVARES_EVENTING_SECRET_KEY`, en el archivo de configuración del servicio o en el entorno del comando,
no es un archivo y no se mira. Cuando ese archivo de configuración nombra un store PostgreSQL, la
comprobación lee ese store; para otro, pasa `--engine` y `--dsn`.

| Estado | Cuándo |
|---|---|
| `pass` | cada archivo contiene una clave entera, o el motor la crea en su primer arranque |
| `warn` | un archivo de clave está vacío o cortado y no hay nada sellado con ella: el siguiente arranque pone una clave nueva en su lugar |
| `fail` | un archivo de clave está vacío o cortado, o un arranque del motor la registró como perdida, y el store guarda valores sellados con ella o no se puede leer para saberlo; o el archivo está y el motor lo rechaza, porque otras cuentas pueden leerlo o no es un archivo normal |
| `unknown` | falta un archivo de clave, el store guarda valores sellados con ella y ningún arranque del motor la ha registrado como perdida; o esta cuenta no puede leer un archivo de clave; o doctor no puede usar el archivo de configuración del servicio, que puede dar la clave que parece perdida |

El motor puede tener una clave que doctor no ve, por ejemplo de un drop-in de su unidad. Esa clave no está
perdida, así que doctor dice `unknown` de un archivo que falta hasta que un arranque del motor comprueba
que él tampoco tiene clave. Ese arranque registra la pérdida junto al archivo, como `<name>.lost`. Por sí
solo, `unknown` de un archivo que falta no cambia el código de salida de doctor.

Una comprobación fallida nombra cada archivo y lo que queda apagado. De una clave perdida dice cuántos
valores están sellados con ella y el comando que empieza de nuevo
([tras un corte de luz](#tras-un-corte-de-luz-un-archivo-de-clave-de-sellado-está-vacío)); de un archivo
que el motor rechaza, el `chmod` que lo corrige. Mientras el archivo de la clave del store no contiene una
clave entera, la comprobación `secret-store-key` informa `unknown` y esta dice por qué.

## Fuentes y el access map

### El mapa está vacío

Primero comprueba si hay algo cableado. El motor lo dice explícitamente en el
arranque:

```text
ingest: no observation sources configured (OLIVARES_SOURCES_CONFIG.sources is empty); no connector will ingest — the estate runs on no live traffic
```

### El motor no arranca con una configuración de fuentes

Si `OLIVARES_SOURCES_CONFIG` apunta a un fichero ausente, ilegible o con JSON inválido, `olivares serve` termina con código `1`. Busca el error de arranque `load sources operator config: OLIVARES_SOURCES_CONFIG`, que incluye `refusing to start instead of silently omitting operator configuration`. Comprueba la ruta tal como la ve el servicio o contenedor, asegúrate de que su usuario puede leer el fichero, valida el JSON y reinicia. Este error del fichero impide el arranque; no deja al motor funcionando con un mapa vacío.

Tras un arranque correcto, busca `ingest: wired source … kind=…` por cada fuente. Una fuente que no consigue construirse registra `ingest: failed to register in-process source; not wired` con el motivo.

### pgAudit está cableado pero no llegan edges

Tres causas cubren casi todos los casos, todas por diseño
([la guía de pgAudit](/es/how-to/connectors/pgaudit/)):

1. **El servidor no registra en UTC.** Los registros con una abreviatura de zona
   distinta de UTC se **omiten** en lugar de marcarse con una marca de tiempo errónea —
   define `log_timezone = 'UTC'`.
2. **csvlog es por lotes, no por seguimiento.** `follow` aplica solo a `jsonlog`; una
   fuente csvlog ingesta en cada pasada, no de forma continua.
3. **Las clases auditadas están desactivadas** — comprueba que `pgaudit.log` incluya
   `read, write`.

### Todo aparece como drift

Es lo esperado en una instalación nueva: sin grants declarados, todo acceso observado
es, con honestidad, "inesperado". Ese es el estado inicial, no un fallo —
tríalo (Olivares AI Engineer) declarando los grants que pretendes.

## Disponibilidad

### `/readyz` devuelve 503

Lee el cuerpo. Un 503 no está ready y no es un éxito. Que `/livez` siga en 200
solo significa que el proceso está arriba; que `/pod-readyz` siga en 200 solo
significa salud del pod (almacén alcanzable) sin comprobación de liderazgo ni
sonda de capacidad de primer arranque. Ninguno desbloquea el chart Helm por
defecto ni el manifiesto plano, que cablean `/readyz` como `readinessProbe`
del contenedor.

- `{"status":"unavailable","store":"down"}` — el almacén es inalcanzable. En
  SQLite: disco lleno, problemas de PVC, permisos de fichero. En Postgres:
  alcanzabilidad y credenciales. **La liveness sigue pasando deliberadamente** (el
  proceso está vivo), así que nada entra en bucle de reinicio por una caída del almacén;
  reinicia el pod/servicio manualmente tras arreglar el almacén si se queda atascado.
- `{"status":"standby","store":"up","leader":false}` — un standby de HA respondiendo
  con honestidad. No es un error: el Service enruta al líder; los standbys se drenan
  por diseño. Si **todas** las réplicas reportan standby, la elección de líder está
  atascada — comprueba la conectividad de los advisory-lock de Postgres.
- `{"status":"setup_blocked","store":"up","leader":true,"setup_required":true,"code":"cross_tenant_admin_pool_not_configured"}`
  — el primer arranque de PostgreSQL no puede enumerar organizaciones de forma
  autoritativa. Aprovisiona el rol administrativo `NOSUPERUSER BYPASSRLS` y
  `--admin-dsn` ([Postgres en Kubernetes](/es/tutorials/getting-started/kubernetes/#2-postgres-multi-tenant)).
  El cuerpo lleva un remedio fijo. Hasta que se corrija ese prerrequisito, la
  sonda de readiness por defecto mantiene el pod Not Ready. No reorientes la
  sonda para ocultarlo.
- `{"status":"setup_unavailable","store":"up","leader":true,"code":"setup_state_unavailable"}`
  — este nodo no pudo observar si la instalación está configurada. `setup_required`
  se **omite** porque su valor es desconocido. Eso no es una instalación vacía
  conocida.
- `{"status":"setup_unavailable","store":"up","leader":true,"setup_required":true,"code":"setup_probe_unavailable"}`
  — se sabe que la instalación no está configurada, pero la sonda de capacidad
  de primer arranque falló por una razón distinta de la negativa del pool
  administrativo. Un timeout no es evidencia de un estate vacío.

Un 200 `{"status":"ok",…,"setup_required":true}` es otra observación: el setup
de primer arranque puede intentarse. `POST /v1/setup` sigue repitiendo sus
comprobaciones de autoridad. Ese 200 no consume presupuesto de disponibilidad;
estos 503 sí.

### El pod murió y nada tomó el relevo

En la topología **por defecto de una sola réplica** no hay failover automático —
la recuperación es la reprogramación del StatefulSet más la reconexión del volumen RWO
(vigila los errores de Multi-Attach; el volumen ata la recuperación a su AZ).
El failover automático es una propiedad de la
[topología de HA](/es/tutorials/getting-started/kubernetes/#3-ha-activo-pasivo)
(Postgres + réplicas + clave de firma compartida). Nunca ejecutes producción con
la persistencia desactivada: un `emptyDir` pierde la clave de firma en cada
reagendamiento.

## Rendimiento

### La latencia de ingesta p99 está subiendo (contrapresión)

El bus **bloquea en lugar de descartar** — una subida de
`olivares_ingest_duration_seconds` p99 es la señal diseñada de que un
suscriptor está saturado, no pérdida de datos. Nombra al culpable directamente:

```promql
olivares_eventbus_queue_depth / olivares_eventbus_queue_capacity > 0.9
```

Las etiquetas por suscriptor apuntan al módulo lento;
`olivares_eventbus_publish_blocked_total` cuenta los eventos de contrapresión.
La causa raíz habitual es el **throughput de escritura del almacén** (el techo de
escritor único de SQLite) — eso es un arreglo de capacidad (pasar a Postgres, o reducir la
amplificación de escritura), no un parámetro de ajuste. Los conectores de salida lentos (un webhook,
un SIEM) nunca deben ser suscriptores síncronos.

Con el bus distribuido activado (`OLIVARES_BUS_CONFIG`), recuerda que el
puente entre nodos es **como mucho una vez**: un puente saturado llena
`olivares_eventbus_bridge_pending_messages` y luego **descarta eventos remotos**,
contabilizados en `olivares_eventbus_bridge_dropped_total` — alerta ante cualquier aumento,
y haz page cuando `olivares_eventbus_bridge_connected == 0`.

### Los inicios de sesión fallan con "locked out"

Que `olivares_auth_login_attempts_total{outcome="locked_out"}` suba significa que el
throttle rechazó un intento: una cuenta bloqueada por sus propios fallos repetidos, o
una que ya estaba probando una dirección de cliente con una racha de fallos detrás. Una
cuenta con historial limpio nunca queda bloqueada por los fallos de otros desde la misma
dirección: espera un segundo en su lugar. Ambos se limpian solos; investiga el origen de
los fallos en lugar de subir los límites.

## Evidencia

### El ledger falla la verificación

Primero, ten claro qué ejecutaste: `audit verify` **sale con 1 cuando encuentra el
ledger corrupto (`corrupt`)**, con o sin `--strict`. Solo `--strict` también falla ante las dos
respuestas más suaves: sale con 8 mientras aún no exista un checkpoint firmado (`unattested`) y
con 1 ante un incidente recuperado (`recovered`); el modo por defecto informa de ambas en el
informe JSON y sale con 0 — la automatización debería usar `--strict`:

```bash
sudo -u olivares olivares audit verify --tenant $TENANT --data-dir /var/lib/olivares --strict \
  --pubkey <BASE64-PINNED-OFF-BOX>
```

Fija la clave pública **fuera de la máquina**: sin pins el verificador confía en claves leídas
del host (posiblemente comprometido) — válido como comprobación orientativa, no como
evidencia de manipulación. Luego clasifica por el campo `reason`:

| Motivo | Clase | Respuesta |
|---|---|---|
| `hash-mismatch`, `prev-mismatch`, `head-mismatch`, `tail-truncated` | manipulación o truncamiento | trátalo como un SEV1: preserva la máquina, reconcilia contra el checkpoint fuera de la máquina |
| `checkpoint-sig-invalid`, `checkpoint-link-mismatch`, `event-sig-invalid` | manipulación o clave equivocada | SEV1 salvo que puedas demostrar una confusión en la custodia de claves |
| `seq-gap` | borrado **o** una inconsistencia de restauración | compara contra el checkpoint fuera de la máquina antes de gritar manipulación |
| `event-sig-missing` | posiblemente registros heredados de antes de habilitar la firma | acótalo con `--from` en la frontera de habilitación; la ausencia previa a la frontera es esperada |

Un corte al final del registro se lee como `tail-truncated` hasta que se escribe la
siguiente entrada; a partir de entonces se lee como `seq-gap` en la primera entrada que
falta, y un reinicio no lo borra.

Una copia de seguridad restaurada que pasa un recorrido ingenuo pero discrepa de tu checkpoint
fijado fuera de la máquina es el caso de anomalía de restauración — esa comparación es para lo que
existe el pin.

### `olivares_audit_checkpoint_age_seconds` no para de crecer

Los checkpoints han dejado de escribirse (cadencia por defecto 1h;
`OlivaresAuditCheckpointStale` se dispara a las 2h). Revisa el log del motor en busca de
errores de checkpoint y la escribibilidad del almacén — mientras crece, tu ancla de
evidencia de manipulación envejece.

## Notificaciones y sinks

### Un destino nunca recibe nada

Un destino con un kind desconocido se **omite y se registra**
(`notify: destination has unknown connector kind; skipped` — comprueba la
escritura del `kind`). Un destino de un kind de Business (`siem`, `pagerduty`, `servicenow`, `teamsbot` y los demás conectores de Business) en un binario por debajo de Business se omite con `notify: destination connector kind is a Business capability; skipped`. Para los sinks de eventing, `POST …/subscriptions/{id}/test`
envía una entrega que puedes observar, y los endpoints deben ser HTTPS
(push a SIEM (Olivares AI Business)).

---

Si un síntoma no está aquí y el propio mensaje del motor no lo explica,
eso es un fallo de documentación — por favor, repórtalo con la línea de log.
