---
title: Realizar actualizaciones controladas con comprobaciones previas y verificación de reversión
description: >-
  Guía empresarial de actualización y reversión para Olivares AI autoalojado:
  comprobaciones previas con doctor y canal, verificación de copias DR cifradas,
  semántica de drenaje ordenado de 90 segundos, actualizaciones de binario/paquete/
  Docker Compose, comprobaciones de migración PostgreSQL y recuperación ensayada.
---

## Resumen ejecutivo

Realizar una actualización controlada de Olivares AI consta de cinco fases secuenciales: validar la postura del host y la elegibilidad con `olivares doctor`, `olivares migrate status` y `olivares upgrade --check`; capturar y verificar un paquete cifrado de recuperación ante desastres (DR) con el binario **actualmente instalado** antes de modificar nada; respetar la ventana de 90 segundos de apagado ordenado y drenaje durante el relevo; ejecutar la actualización correspondiente al tipo de despliegue (gestor de paquetes, `olivares upgrade` o despliegue Docker Compose fijado por digest); y comprobar la disponibilidad posterior junto con un procedimiento de reversión verificado.

Dado que un binario anterior de Olivares AI **rechaza arrancar contra una versión de esquema principal más nueva de la que soporta**, bajar de versión el binario nunca equivale a revertir los datos. Un paquete DR previo verificado junto con su frase de paso o KEK es obligatorio siempre que una versión avance el esquema principal.

## Arquitectura y requisitos previos

Olivares AI ofrece cinco rutas de actualización que preservan el directorio de datos (`/var/lib/olivares`), las claves de firma de auditoría y el material TLS mientras aplican migraciones idempotentes online expand-contract al arrancar:

| Tipo de despliegue | Ruta de actualización soportada | Comportamiento de instantánea previa |
|---|---|---|
| Paquete nativo `deb`, `rpm`, `apk` o Arch | Gestor de paquetes del host (`olivares upgrade` devuelve código `2` en instalaciones por paquete) | En hosts systemd `deb` y `rpm`, las actualizaciones capturan una instantánea local previa en `/var/lib/olivares/backups/pre-upgrade/` (conservando las últimas 3; PostgreSQL requiere `--admin-dsn` en `/etc/olivares/olivares.env` y `pg_dump`) |
| Binario independiente bajo systemd | `olivares upgrade` seguido de `systemctl restart olivares` | Conserva una copia del ejecutable con marca temporal junto al binario; **no** respalda la base de datos - ejecuta primero `olivares dr backup` |
| Olivares AI Engineer o Business con licencia | Canal de paquetes con licencia en `deb`/`rpm`; `olivares upgrade --edition engineer` o `--edition business` en binarios independientes | `olivares upgrade` sin opciones se rechaza en compilaciones con licencia para evitar que el canal público Community reduzca la edición |
| Docker o Docker Compose | Descargar la imagen verificada fijada por digest y recrear el contenedor sobre el mismo volumen `olivares-data` | Los contenedores con licencia descargan la compilación licenciada correspondiente en `ota/` dentro del volumen de datos antes de servir |
| Kubernetes / Helm (Olivares AI Business) | Actualización declarativa de imagen (`helm upgrade` o `spec.image` en `ControlPlane`) | Nunca ejecutes `olivares upgrade` dentro de un pod; el siguiente despliegue lo sobrescribirá |

### Presupuesto de apagado ordenado y drenaje (90 segundos)

Tanto `packaging/systemd/olivares.service` (`TimeoutStopSec=90s`, `KillMode=mixed`) como `deploy/compose/docker-compose.yml` (`stop_grace_period: 90s`) conceden una ventana de **90 segundos**. Durante una detención controlada, el motor ejecuta una secuencia de hasta 89 segundos:

1. Drena los listeners HTTP/gRPC principales (hasta 20 s) y los listeners auxiliares de edición (hasta 5 s).
2. Escribe el checkpoint final del registro de auditoría (hasta 10 s).
3. Cierra las herramientas de agente gestionadas (hasta 5 s).
4. Espera a que los bucles de ejecución detengan las sesiones activas y revoquen sus credenciales (hasta 30 s).
5. Renuncia al liderazgo HA (hasta 5 s) y libera recursos de edición (hasta 2 s).
6. Vacía trazas y cierra el bus de eventos y los pools (hasta 5 s).
7. Cierra el almacén limpiamente (hasta 7 s).

No reduzcas `TimeoutStopSec` ni `stop_grace_period` por debajo de `90s`. El plazo predeterminado de 10 segundos de Docker envía `SIGKILL` a mitad del drenaje y convierte actualizaciones rutinarias en detenciones abruptas.

## Paso 1: Ejecutar comprobaciones previas de salud, esquema y canal

Valida la línea base del servicio, el estado de migraciones y el plan de la versión objetivo antes de realizar cambios:

```bash
# 1. Confirmar postura del host/contenedor y confinamiento de sesiones
olivares doctor

# 2. Confirmar disponibilidad local (código 0 = listo)
olivares readyz --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/public/tls.crt --timeout 3s

# 3. Inspeccionar estado actual de migraciones de esquema (solo lectura)
olivares migrate status --data-dir /var/lib/olivares

# 4. Previsualizar el plan de actualización sin modificar archivos
olivares upgrade --check
```

Revisa la línea de estado devuelta por `olivares upgrade --check`:

- `up to date` o `upgrade available`: puedes continuar.
- `DOWNGRADE (blocked unless --force-rollback)`: detente y verifica el canal objetivo (`--channel stable` o `--channel security`).
- `UNKNOWN`: no se pudo medir la versión instalada (por ejemplo en un montaje `noexec` o compilación desde código fuente). Pasa `--current-version <installed-version>` para mantener activas las protecciones contra reversión y versión mínima.

En entornos aislados (la instalación sin conexión requiere Olivares AI Enterprise; Community permite `--check` en solo lectura):

```bash
olivares upgrade --bundle ./olivares-release.tar.gz --check
```

## Paso 2: Crear y verificar una copia DR previa a la actualización

Genera un paquete DR cifrado con garantía de continuidad del registro usando la versión **actualmente instalada** antes de actualizar. Con el motor en ejecución, `olivares dr backup` registra la copia en el libro de auditoría, por lo que debes iniciar sesión como superadministrador (`sudo olivares login`) o pasar `--token-file <file>`.

### Despliegue SQLite en host

```bash
sudo install -d -m 0700 /var/backups/olivares
BUNDLE="/var/backups/olivares/olivares-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"

sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass

sudo olivares dr verify \
  --in "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass
```

### Despliegue PostgreSQL (separación owner/app/admin)

```bash
sudo install -d -m 0700 /var/backups/olivares
BUNDLE="/var/backups/olivares/olivares-pg-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"

sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass

sudo olivares dr verify \
  --in "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass
```

### Despliegue Docker Compose

```bash
BACKUP_TS="$(date -u +%Y%m%dT%H%M%SZ)" \
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.backup.yml \
               -f - --profile backup run --rm backup <<'YAML'
services:
  backup:
    volumes:
      - /srv/olivares-dr/dr-pass:/run/secrets/dr-pass:ro
YAML
```

Copia el archivo `.drbundle` verificado fuera del host y confirma que dispones de una copia segura de la frase de paso antes de continuar.

## Paso 3: Ejecutar la actualización controlada

### Ruta A: Binario independiente con systemd (`olivares upgrade`)

`olivares upgrade` descarga el manifiesto firmado del canal, verifica su firma Ed25519 sin conexión, aplica las protecciones de anti-reversión y versión mínima, vincula la descarga a su SHA-256 firmado, comprueba `version` en el candidato, realiza el intercambio atómico guardando una copia con marca temporal del binario anterior y deja intacto el proceso en ejecución hasta que reinicies:

```bash
sudo olivares upgrade --yes
sudo systemctl restart olivares
```

Usa `--channel security` para recibir solo correcciones de seguridad fuera de banda, o `--if-eligible --yes` para cohortes de despliegue gradual.

### Ruta B: Paquete nativo (`deb`, `rpm`, `apk`, Arch)

Utiliza el gestor de paquetes del host para instalar la nueva versión (por ejemplo `apt-get install --only-upgrade olivares`, `dnf upgrade` o `apk upgrade`). En hosts systemd `deb` y `rpm`, el script del paquete guarda una instantánea previa en `/var/lib/olivares/backups/pre-upgrade/` y reinicia el servicio limpiamente dentro de `TimeoutStopSec=90s`.

### Ruta C: Docker Compose (despliegue fijado por digest)

Verifica la nueva imagen con `cosign verify`, actualiza `OLIVARES_IMAGE` en `deploy/compose/.env` con el nuevo `@sha256:<digest>` y descarga antes de recrear:

```bash
# SQLite de nodo único:
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up -d --wait --wait-timeout 120

# Override PostgreSQL multi-tenant:
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml pull
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d --wait --wait-timeout 120
```

### Ruta D: PostgreSQL con permisos manuales (`migrate -> grant -> serve`)

Si tu despliegue PostgreSQL separa `olivares_owner` y `olivares_app` con concesiones manuales (sin `ALTER DEFAULT PRIVILEGES`), el arranque rechaza aplicar migraciones que el rol de aplicación no podrá leer. Aplica primero el esquema explícitamente, otorga DML y luego inicia el motor:

```bash
olivares migrate apply --dsn env:DATABASE_URL --owner-dsn env:OWNER_DSN
psql "$OWNER_DSN" -c 'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app'
sudo systemctl start olivares
```

## Paso 4: Verificar el despliegue actualizado

Ejecuta todas las comprobaciones posteriores antes de cerrar la ventana de mantenimiento:

```bash
# 1. Confirmar que la versión en ejecución coincide con la versión objetivo
olivares version

# 2. Confirmar que el canal informa up to date
olivares upgrade --check

# 3. Confirmar disponibilidad HTTP 200 (código 0)
olivares readyz --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/public/tls.crt --timeout 3s

# 4. Inspeccionar migraciones aplicadas (solo lectura)
olivares migrate status --data-dir /var/lib/olivares

# 5. Reejecutar doctor para confirmar confinamiento y salud del servicio
olivares doctor
```

En Docker Compose, ejecuta estos mismos comandos mediante `docker compose -f deploy/compose/docker-compose.yml exec olivares ...`.

## Paso 5: Ensayar y ejecutar la verificación de reversión

### Ensayo de recuperación previo a producción

Antes de actualizar producción, demuestra en un directorio desechable que tu binario anterior puede restaurar el paquete DR previo:

```bash
# PREVIOUS y CANDIDATE apuntan a los binarios verificado anterior y candidato.
# DATA, RESTORED, BUNDLE y PASSPHRASE son rutas temporales (RESTORED inicialmente ausente).
"$PREVIOUS" dr backup --engine sqlite --data-dir "$DATA" --out "$BUNDLE" --passphrase-file "$PASSPHRASE"
"$PREVIOUS" dr verify --in "$BUNDLE" --passphrase-file "$PASSPHRASE"

# Inicia CANDIDATE sobre DATA, inicia sesión y detenlo.
# Si el esquema principal avanzó, iniciar PREVIOUS sobre DATA debe fallar con:
#   core schema version newer than this binary supports: database=... binary=...

"$PREVIOUS" dr restore --engine sqlite --data-dir "$RESTORED" --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

Exige código `0` y continuidad verificada del registro, inicia `$PREVIOUS` sobre `$RESTORED`, accede con la cuenta original y comprueba que la clave pública de auditoría y los datos permanecen intactos. También puedes ejecutar `olivares dr drill` (y `--scratch-dsn` en PostgreSQL) para pruebas no destructivas de RTO.

### Procedimiento de reversión en producción

Si la nueva versión falla las comprobaciones posteriores:

1. **Detén cada motor** conectado al almacén y conserva el directorio de datos actualizado, la configuración, el material TLS y las claves externas de sellado para la conciliación posterior.
2. **Restaura el paquete DR previo con el binario de la versión anterior**:
   - **SQLite:** restaura en un directorio nuevo (`olivares dr restore --engine sqlite --data-dir <new-dir> --in <bundle> --passphrase-file <file>`) o usa `--in-place --operator <name> --reason <ticket>` al reemplazar el directorio original.
   - **PostgreSQL:** aprovisiona una base de datos destino vacía con `olivares db init` y ejecuta `olivares dr restore` con `--engine postgres`, `--dsn`, `--owner-dsn`, `--admin-dsn` y un directorio nuevo para claves de firma.
3. **Verifica la continuidad del registro y de las claves de auditoría** (exige salida `0` de `dr restore`).
4. **Apunta el servicio o volumen de Compose** al almacén restaurado, vuelve al binario o digest anterior, inicia el servicio y valida con `olivares readyz` y `olivares doctor`.

## Resolución de problemas

| Síntoma | Causa raíz | Solución |
|---|---|---|
| `olivares upgrade` sale con código `2` en un servidor Linux | El binario pertenece a `deb`, `rpm`, `apk` o Arch (`/usr/bin/olivares`) | Usa el gestor de paquetes del host; `olivares upgrade --check` sigue mostrando el plan |
| `olivares upgrade` sale con código `5` («another olivares upgrade is already installing») | Otro proceso mantiene el bloqueo exclusivo de actualización | Espera a que termine y reintenta; si el proceso anterior cayó, el kernel ya liberó el bloqueo |
| `olivares upgrade --check` imprime `UNKNOWN` | No se pudo medir la versión instalada (montaje `noexec` o compilación propia) | Reejecuta con `--current-version <installed-version>` para mantener activas las protecciones anti-reversión y `min_ver` |
| El binario anterior rechaza arrancar tras revertir con `core schema version newer than this binary supports` | La versión candidata avanzó el esquema principal; cambiar solo el binario no revierte migraciones | Restaura el paquete DR previo usando el binario anterior; nunca edites el historial de migraciones |
| El motor sale con código `15` y systemd no lo reinicia | `RestartPreventExitStatus=15` evita bucles ante rechazos de configuración o almacén | Revisa `journalctl -u olivares`, corrige el rechazo y vuelve a iniciar la unidad |
| `olivares.service` omite el arranque por `ExecCondition` | Una reversión interrumpida dejó `/var/lib/olivares-snapshots/rollback-in-progress` | Reejecuta la reversión para completar la restauración y eliminar la marca |

## Notas de seguridad y gobernanza

- **Sin parcheo en caliente:** Olivares AI nunca parchea un binario en ejecución. Los cambios en vivo aplican a datos, fuentes, conectores, secretos, políticas y licencias; los cambios de binario siempre requieren drenaje y reinicio controlados.
- **Trazabilidad de `--force-rollback`:** `--force-rollback` permite instalar un ejecutable más antiguo y registra una entrada de auditoría, pero nunca omite el techo de versión del esquema principal ni la puerta `min_ver` del manifiesto.
- **Un único agente de actualización por binario:** no programes temporizadores superpuestos para varios canales; instala como máximo un temporizador (`olivares upgrade --install-timer`) y ajusta `--channel` en esa única unidad.

## Preguntas frecuentes

### ¿`olivares upgrade` hace una copia de seguridad automática de mi base de datos?

No. `olivares upgrade` solo conserva una copia con marca temporal del ejecutable reemplazado. Ejecuta siempre `olivares dr backup` y `olivares dr verify` antes de actualizar.

### ¿Qué ocurre con las escrituras posteriores a la copia previa si hago una reversión?

Restaurar un paquete DR previo devuelve el almacén y el registro de auditoría exactamente al punto de esa copia. Conserva el almacén actualizado antes de restaurar para conciliar aparte cualquier escritura posterior.

### ¿Cómo sé si basta con revertir la imagen del contenedor sin restaurar el backup?

Inspecciona `olivares migrate status --data-dir /var/lib/olivares` antes y después de actualizar y prueba siempre la versión candidata en un entorno desechable. Cuando una versión avanza el esquema principal, un binario anterior rechaza abrir la base de datos y la reversión exige restaurar el paquete DR previo.
