---
title: Actualizar y revertir
description: >-
  Cómo mover un despliegue autoalojado de Olivares AI a una release más reciente:
  previsualiza el plan, realiza el cambio, verifícalo y vuelve atrás si es necesario.
  Cubre el comando autoservicio `olivares upgrade`, los bundles air-gap y el cambio de
  imagen de plataforma.
---

Una actualización sustituye el binario; no te migra a un producto diferente. El directorio
de datos, la clave de firma de auditoría y el material TLS permanecen donde están, y el motor
aplica por sí mismo las nuevas migraciones de esquema al arrancar. Esta página guía al
operador desde «¿debo instalar esta release?» hasta «necesito recuperar la anterior».

:::caution[Haz primero una copia de seguridad]
Antes de cada actualización, crea una copia DR con `dr backup` de la versión instalada.
La pantalla **Copias de seguridad** (`/backups`) y [Copias de seguridad y restauración](/es/how-to/backup-and-restore/)
describen el procedimiento. **Tras avanzar el esquema, necesitas la copia anterior a la
actualización y su frase de paso privada o KEK para volver a la versión anterior.**
`olivares upgrade` conserva el ejecutable; no crea una copia de la base de datos.
:::

## Qué vía de actualización te corresponde

Hay cinco formas de avanzar el binario y todas llegan al mismo punto.

| Tu instalación | Vía |
|---|---|
| Un paquete deb, rpm, apk o Arch | El gestor de paquetes. En hosts deb y rpm con systemd, las actualizaciones y los cambios de edición toman una instantánea local previa a la migración en `/var/lib/olivares/backups/pre-upgrade/` (se conservan las 3 últimas; un host PostgreSQL necesita `--admin-dsn` en `/etc/olivares/olivares.env` y `pg_dump`; una reinstalación de la misma versión no la necesita). [Instalar desde un paquete](/es/how-to/install-from-packages/) |
| Un binario en un host o systemd (que no viene de un paquete) | `olivares upgrade`: esta página |
| Una compilación de Olivares AI Engineer u Olivares AI Business | En una instalación deb o rpm, el gestor de paquetes, desde el canal de paquetes con licencia que la activación mantiene renovado ([Actualizar a una versión posterior](/es/how-to/install-a-license/#actualizar-a-una-versión-posterior)); `olivares upgrade` se niega ahí. En una instalación de binario o de contenedor, `olivares upgrade --edition engineer` o `--edition business`, con una licencia vigente. Engineer y Business son una sola compilación con licencia. Una compilación con licencia lee un `olivares upgrade` simple de la misma forma: nunca instala desde el canal público, que solo lleva Community, porque el cambio perdería la edición. [Instalar una licencia](/es/how-to/install-a-license/) |
| Un contenedor Docker o Podman | Descarga la imagen de la nueva versión y recrea el contenedor sobre el mismo volumen de datos. Un contenedor activado para Olivares AI Engineer u Olivares AI Business descarga el build con licencia de la nueva versión en su volumen de datos (`ota/` bajo el directorio de datos) antes de atender peticiones; mientras ese build no está disponible, ejecuta el build con licencia que ya tiene. `olivares upgrade` en el contenedor también instala una versión más reciente en `ota/`, y cada arranque del binario de la imagen la inicia mientras sea más reciente que la imagen o la misma versión construida de otra forma. Borrar `ota/` devuelve el contenedor al binario de su imagen. Lo que hay en `ota/` solo se ejecuta cuando `ota/` pertenece a la cuenta del motor. El motor retira al grupo de `ota/` y a los demás el acceso de escritura a ese directorio; si el volumen no lo permite, o si `ota/` pertenece a otra cuenta, cada arranque registra el motivo y ejecuta el binario de la imagen, y `olivares upgrade` rechaza el directorio. Ejecuta los comandos en el contenedor con la cuenta del motor, no con otra. [Docker y Compose](/es/how-to/install-a-license/#docker-y-compose) |
| Kubernetes / Helm (Olivares AI Business) | Define la imagen de la nueva versión (`helm upgrade`, o `spec.image` de un `ControlPlane`) y deja que se despliegue. Un motor activado descarga el build con licencia de esa versión en su volumen de datos antes de atender peticiones ([Primeros pasos en Kubernetes](/es/tutorials/getting-started/kubernetes/), sección 6). Ese build solo se ejecuta cuando `ota/` en el volumen pertenece a la cuenta del motor y el volumen permite que el motor retire a su grupo y a los demás el acceso de escritura; en otro caso, cada arranque registra el motivo y ejecuta el binario de la imagen. No ejecutes `olivares upgrade` dentro de un pod: el despliegue es declarativo y el siguiente lo desharía. |

### Cuando el gestor de paquetes no ofrece la versión nueva

Una versión puede estar en `packages.olivares.ai` antes de que tu gestor de paquetes la ofrezca a este host.

| Sistema | Qué ocurre | Qué ejecutar |
|---|---|---|
| Debian, Ubuntu | `apt-get upgrade` pone `olivares` bajo `The following packages have been kept back`. La versión necesita un paquete que este host aún no tiene, y `apt-get upgrade` nunca instala paquetes nuevos | `sudo apt-get update && sudo apt-get install --only-upgrade olivares`. `sudo apt upgrade` y `sudo apt-get upgrade --with-new-pkgs` también la instalan, junto con las demás actualizaciones del host |
| Alpine 3.21, 3.22 | `apk update` conserva la copia del índice que descargó en las últimas horas, así que `apk upgrade` no encuentra nada | Como root: `apk update --force-refresh && apk upgrade olivares` |

**Tal como viene el sistema, ninguna release de Olivares AI se instala sola, tampoco una de seguridad.** Para
activar las actualizaciones automáticas con tu gestor de paquetes, consulta [Actualizaciones automáticas](/es/how-to/install-from-packages/#actualizaciones-automáticas).
La release se instala entonces, y el servicio se reinicia, entre las 06:00 y las 07:00 en Debian, Ubuntu,
AlmaLinux, Rocky Linux, RHEL y Fedora, entre las 00:00 y las 02:00 en openSUSE Leap y entre las 02:00 y las
04:00 en Alpine, salvo que elijas otra hora.

## Antes de nada: lee el plan

`--check` descarga y verifica el manifiesto del canal, lo compara con lo instalado e imprime
lo que ocurriría. No sustituye nada.

```sh
olivares upgrade --check
```

Responde con la versión instalada, la disponible y una línea de estado que será `up to date`,
`upgrade available`, `DOWNGRADE (blocked unless --force-rollback)` o `UNKNOWN`. Lee esa línea
en vez de comparar por tu cuenta los dos números de versión.

**`UNKNOWN` no significa «probablemente está bien».** Significa que no se pudo medir la versión
instalada —por ejemplo, por un directorio de staging de otra arquitectura, un montaje `noexec`
o una compilación desde el código fuente— y tanto la protección antirretroceso como el requisito
de versión mínima afirman algo *sobre* esa versión instalada, por lo que ninguna puede evaluarse.
El comando se niega a adivinar. Declara la versión que sabes que está instalada y las
protecciones seguirán activas:

```sh
olivares upgrade --check --current-version <installed-version>
```

## Canales de release

<!-- BEGIN GENERATED olivares-upgrade-channels: regenerate with `bash scripts/check-guide-docs.sh --write`; do not edit by hand -->

`olivares upgrade` sigue un **canal** de release. Hay **4**, declarados en
`core/release/manifest.go` por orden creciente de estabilidad:

| Valor de `--channel` | Declarado como |
|---|---|
| `nightly` | `release.ChannelNightly` |
| `stable` | `release.ChannelStable` |
| `security` | `release.ChannelSecurity` |
| `lts` | `release.ChannelLTS` |

Los valores que no figuren en esta tabla se rechazan antes de descargar nada
(`release.ValidChannel`).

<!-- END GENERATED olivares-upgrade-channels -->

`stable` es la línea de disponibilidad general y la predeterminada. `security` lleva
correcciones fuera de banda y nada más, por lo que un despliegue que la siga recibe releases
de seguridad sin recibir releases de funcionalidades.

:::caution[`lts` se valida, pero nadie lo publica]
La tabla anterior se genera a partir de las constantes de canal que declara el código, por lo
que enumera todos los valores que acepta `--channel`, incluido `lts`. **No se produce ni se
publica ningún manifiesto `lts`**, así que un despliegue que lo siga pedirá al host de
actualizaciones un objeto que no existe. El soporte de seguridad dura solo el periodo
contratado, sin backports generales, y no hay una línea congelada: los derechos duran el plazo
pagado, sin fallback adquirido ni derecho perpetuo. Elige `stable` o `security`.
:::

Elige el canal que corresponda a tu forma de operar y mantenlo:

```sh
olivares upgrade --channel security
```

Una release de seguridad se marca como tal en el manifiesto y `--check` imprime los avisos que
corrige. Si utilizas el canal de seguridad, recibirás esas correcciones fuera de banda respecto
a la línea de disponibilidad general. `--channel security` no recurre a `stable`: cuando la
última versión no incluye un manifiesto de seguridad propio, el comando termina con código 1 y
HTTP 404. Usa `--channel stable` (el valor predeterminado) para las versiones generales.

## Realizar la actualización

```sh
olivares upgrade
```

En una instalación por paquete (deb, rpm, apk, Arch) esto se rechaza con código de salida 2 antes de
descargar nada: usa el gestor de paquetes, como indica la tabla anterior. `--check` sigue mostrando el plan.

Esto es lo que hace el comando, en orden, y el motivo de cada paso:

1. **Descarga el manifiesto del canal y verifica su firma sin conexión** frente a la clave de
   release Ed25519 integrada en la compilación. El ancla de confianza es la firma, no el
   transporte. Una compilación sin clave integrada exige que proporciones una con `--pubkey`;
   no existe una vía sin verificar.
2. **Se niega a retroceder.** Instalar una versión más antigua que la que se está ejecutando se
   bloquea salvo que pases `--force-rollback`, lo que registra una entrada de auditoría.
3. **Vincula el artefacto al SHA-256 firmado del manifiesto** antes de ejecutar sus bytes. El artefacto se escribe en un archivo junto al binario a medida que llega y el binario nuevo
   se extrae de ese archivo, así que la memoria que usa una actualización no crece con el tamaño de
   la versión; ese directorio necesita espacio para la descarga, el binario nuevo y la copia de
   seguridad.
4. **Sondea el candidato** y luego lo sustituye de forma atómica, conservando una copia con
   timestamp del binario reemplazado. Si el binario recién instalado no arranca, el comando
   vuelve por sí solo a esa copia.
5. **No altera el proceso en ejecución.** El cambio sustituye el archivo en disco. El código
   nuevo toma el control al reiniciar el servicio.

Añade `--yes` cuando lo ejecutes desde un script y no haya nadie para responder a la
confirmación.

La reversión automática del paso 4 prueba `version`, no el arranque del servicio ni la
compatibilidad de la base de datos. No recupera un almacén migrado al reiniciar.

:::note[No hay parcheo en caliente]
Un binario Go no se parchea in-process. «Cero tiempo de inactividad» significa aquí un drenado
y relevo ordenados o un rolling restart, nunca un parche dentro del proceso. Lo que sí se
aplica en vivo y sin reiniciar son los datos y la configuración: sources, connectors, secrets,
policy y licencia.
:::

## Instalaciones air-gap

Un despliegue air-gap nunca contacta con un host de actualizaciones. Introduce el bundle por el
medio que ya consideres fiable e instálalo desde el archivo local: la verificación es idéntica,
porque la red nunca fue aquello en lo que se confiaba.

La instalación sin conexión requiere Olivares AI Enterprise. Olivares AI Community verifica un bundle con `--bundle --check`, sin leer una licencia ni instalarlo.

```sh
olivares upgrade --bundle ./olivares-release.tar.gz --check
```


## Despliegue gradual y comprobaciones desatendidas

Un manifiesto puede nombrar una cohorte de despliegue gradual para que una release alcance
primero solo a una fracción del estate. `--if-eligible` hace que un nodo actúe únicamente si
pertenece a esa cohorte; de lo contrario, no hace nada:

```sh
olivares upgrade --if-eligible --yes
```

Esa es la forma que ejecuta el temporizador integrado. Para emitir un temporizador y un
servicio systemd que la invoquen dentro de una ventana de mantenimiento:

```sh
olivares upgrade --install-timer --timer-schedule 'Sun *-*-* 03:00:00'
```

De forma predeterminada imprime las unidades; `--timer-dir` las escribe donde indiques. Es
opt-in: nada se programa por sí solo.

En una instalación por paquete el comando se niega: `/usr/bin/olivares` pertenece al gestor de
paquetes, así que termina con 2, no escribe ninguna unidad y nombra la vía: el gestor de paquetes
del host y, en el appliance de Olivares AI, `systemctl start olivares-appliance-update.service` (ruta con licencia; sin licencia termina sin actualizar, y Community se actualiza con `sudo dnf upgrade`). Con `--enterprise --connect`
nombra además `olivares license connect refresh`. La comprobación es por ruta, así que también
se niega un binario que `install.sh --bindir /usr/bin` haya dejado ahí.

La consola ofrece la mitad de solo lectura de la misma información: **Operaciones → Actualizaciones** (`/updates`) llama a `POST /v1/console/update-check`, que ejecuta bajo demanda una comprobación del
canal configurado. Un despliegue air-gap o sin canal configurado responde `501` y explica el
motivo, en lugar de afirmar que no hay actualización.

## Verificar la actualización

```sh
olivares version
olivares upgrade --check
```

`--check` debería indicar ahora `up to date`. Después, confirma que el propio servicio está
sano: la pantalla **Salud** de la consola (`/health`) o el endpoint de readiness del motor
descrito en [Monitorizar con Prometheus](/es/how-to/monitor-with-prometheus/).

## Revertir

El ejecutable anterior se conserva junto al nuevo y el comando imprime su ruta. Esa copia
no es un punto de recuperación de los datos.

**Un binario antiguo rechaza una versión del esquema core superior a la que admite**,
incluso después de migraciones aditivas. Reinstalar el binario o la imagen anterior no deshace
el avance del esquema. No edites el historial de migraciones ni evites el rechazo.

1. Detén todos los motores que usan el almacén. Conserva los datos actualizados, la configuración
   del servicio, el material TLS y las claves externas de sellado.
2. Usa el **binario de la versión anterior** para restaurar el bundle DR tomado **antes** de
   actualizar: [Copias de seguridad y restauración](/es/how-to/backup-and-restore/). SQLite:
   directorio nuevo o `dr restore --in-place` con `--operator` y `--reason`; conserva los archivos
   preservados hasta confirmar la recuperación. PostgreSQL: destino vacío con `olivares db init`,
   sus `--dsn`, `--owner-dsn` y `--admin-dsn`, y un directorio nuevo para la clave de firma restaurada.
3. Exige que la verificación del ledger y la clave de auditoría termine correctamente. Apunta
   el directorio de datos, los volúmenes y los DSN PostgreSQL del servicio al almacén restaurado
   y a sus claves de firma correspondientes antes de arrancar la versión anterior.
4. Inicia sesión y comprueba los datos recuperados y la salud del servicio.

La recuperación vuelve al punto guardado. Las escrituras posteriores a la copia no están en
el almacén restaurado; conserva el actualizado para reconciliarlas. Sin el bundle y su frase
de paso o KEK, sustituir el ejecutable no permite esta recuperación.

`--force-rollback` permite instalar un ejecutable anterior y registra la anulación en el audit log.
No evita la comprobación del esquema core ni el requisito de versión mínima y no restaura datos.
Si la versión instalada está por debajo del mínimo, pasa por una versión intermedia.

### Prueba la recuperación antes de actualizar producción

Usa un directorio de datos SQLite desechable y los binarios verificados de la versión
anterior y de la candidata. Arranca la versión anterior, completa el setup, inicia sesión
y detenla. Define `PREVIOUS` y `CANDIDATE` con las rutas de esos ejecutables; define
`DATA`, `RESTORED`, `BUNDLE` y `PASSPHRASE` en rutas temporales, con `RESTORED`
inicialmente inexistente y el archivo con la frase de paso privada fuera de ambos
directorios de datos. Crea y verifica la copia de seguridad **con la versión anterior**:

```sh
"$PREVIOUS" dr backup --engine sqlite --data-dir "$DATA" --out "$BUNDLE" --passphrase-file "$PASSPHRASE"
"$PREVIOUS" dr verify --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

Arranca la candidata sobre `DATA`, inicia sesión y detenla. Arranca la versión anterior
sobre ese mismo directorio: si el esquema core avanzó más allá de su límite, debe terminar
con un código distinto de cero y
`core schema version newer than this binary supports: database=… binary=…`.
A continuación, restaura el bundle guardado con la versión anterior:

```sh
"$PREVIOUS" dr restore --engine sqlite --data-dir "$RESTORED" --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

Exige código de salida cero y verificación correcta del ledger; arranca la versión
anterior sobre `RESTORED`, inicia sesión con la cuenta original y comprueba la clave
pública de auditoría original y los datos guardados. Un fallo al restaurar o al iniciar
sesión es una prueba de recuperación fallida. Esto prueba la recuperación a partir de un
bundle previo a la actualización, en lugar de demostrar únicamente que un binario puede
ejecutar `version`.

## Cuando algo sale mal

| Síntoma | Qué significa | Qué hacer |
|---|---|---|
| `--check` imprime `UNKNOWN` | No se pudo medir la versión instalada, así que no puede afirmarse ningún orden | Pasa a `--current-version` la versión que sabes que está instalada |
| `min_ver` dice que tu versión es demasiado antigua | La release se niega a instalarse directamente sobre la tuya | Actualiza primero a la release intermedia indicada |
| El ejecutable instalado falla la prueba `version` tras el cambio | Falló la comprobación del ejecutable | El comando restaura el ejecutable guardado; revisa los logs |
| El servicio falla al reiniciar o el binario antiguo detecta un esquema core más nuevo | La prueba del ejecutable no cubre el servicio ni el almacén | Detén el servicio y restaura el bundle DR anterior a la actualización según Revertir |
| `--install-timer` se activa pero no ocurre nada | El nodo no pertenece a la cohorte de despliegue gradual | Es lo esperado con `--if-eligible`; la cohorte se amplía conforme avanza el despliegue |
| "another olivares upgrade is already installing", exit **5** | Solo puede actualizar un proceso cada binario. El bloqueo se mantiene durante toda la secuencia de descarga y sustitución | Espera al que está en curso y vuelve a ejecutar el comando. Si no hay ninguno, el kernel ya ha liberado el bloqueo: ejecútalo de nuevo |
| "it CHANGED while this upgrade was downloading" | Otro proceso sustituyó el binario después de preparar el plan: un gestor de paquetes, un despliegue de imagen o una ejecución de gestión de configuración | Vuelve a ejecutarlo: las protecciones se reevalúan frente a lo que realmente está instalado. Si persiste, dos sistemas están gestionando el mismo binario |

**Un solo agente de actualización por binario.** `olivares upgrade` toma un bloqueo exclusivo
sobre el destino durante toda la secuencia de preparación, descarga y sustitución, por lo que
una segunda ejecución termina con código `5` en vez de instalar. Instala **un** temporizador y
cambia su `--channel`, en vez de ejecutar uno por canal: antes, dos instalaciones que
terminaban en el mismo segundo sobrescribían mutuamente su copia de reversión, y la reversión
automática de la perdedora restauraba entonces el *otro* binario y declaraba el éxito. Justo
antes de sustituirlo, el comando vuelve a leer los bytes del destino y se niega a continuar si
no son aquellos sobre los que preparó el plan, porque los veredictos antirretroceso y de
versión mínima afirman algo sobre un archivo instalado concreto.
Una ejecución que terminó antes de acabar (la mataron o se fue la luz) no retiene nada: el núcleo
liberó su bloqueo con ella, y la siguiente ejecución lo dice en una línea y elimina los archivos
que dejó junto al binario.

Para cualquier otro problema, [Resolución de problemas](/es/how-to/troubleshooting/) es la vía
general, y la pantalla **Registros** de la consola (`/logs`) transmite el log del propio motor.
