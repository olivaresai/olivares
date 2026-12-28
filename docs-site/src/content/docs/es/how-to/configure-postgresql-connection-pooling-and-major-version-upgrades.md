---
title: "Configurar el pooling de conexiones de PostgreSQL y actualizaciones de versión mayor"
description: >-
  Dimensiona los pools de conexiones PostgreSQL de Olivares AI con
  OLIVARES_DB_MAX_CONNS, aplica pooling en modo sesión y roles de mínimo
  privilegio, ejecuta migraciones expand-contract en línea y realiza
  actualizaciones verificadas de PostgreSQL 15 a 18.
---

**Resumen ejecutivo:** Olivares AI limita por defecto el pool de aplicación de PostgreSQL por nodo a **20 conexiones** mediante `OLIVARES_DB_MAX_CONNS`, más conexiones dedicadas para la elección de líder en HA, migraciones de esquema y administración multitenant opcional (`--admin-dsn`). Si despliegas un pooler como PgBouncer, **debes usar pooling de sesión (`pool_mode = session`)**: el pooling de transacción rompe tanto el fijado fail-closed de `search_path` como los bloqueos consultivos (*advisory locks*) de sesión. Para actualizar entre versiones mayores compatibles (**PostgreSQL 15, 16, 17 y 18**), combina un respaldo cifrado `olivares dr` y su verificación en una base temporal con `olivares db check --strict` y `olivares migrate status`.

## Arquitectura y requisitos previos

Olivares AI emplea PostgreSQL para escala multitenant, seguridad a nivel de fila (`FORCE ROW LEVEL SECURITY`) y coordinación HA activo-pasivo. Antes de ajustar los pools o planificar una actualización mayor, verifica estos requisitos:

- **Versiones mayores de PostgreSQL compatibles:** PostgreSQL **15, 16, 17 y 18** (los contratos verificados de control de restauración DR cubren 15, 16, 17 y 18).
- **Herramientas cliente alineadas:** Instala `postgresql-client-<major>` para que `pg_dump --version` y `pg_restore --version` coincidan con la versión mayor del servidor PostgreSQL de destino.
- **Modelo de roles de mínimo privilegio:**
  - `--dsn` (rol de aplicación, p. ej., `olivares_app`): debe ser `NOSUPERUSER NOBYPASSRLS`. El motor rechaza arrancar con un superusuario o un rol con `BYPASSRLS`.
  - `--owner-dsn` (separación opcional propietario/aplicación, p. ej., `olivares_owner`): debe ser `NOSUPERUSER NOBYPASSRLS`; es propietario de las tablas y ejecuta las migraciones DDL.
  - `--admin-dsn` (rol administrativo multitenant, p. ej., `olivares_admin`; Olivares AI Community lo necesita, o bien la rutina de inventario de inquilinos, para arrancar): debe ser `NOSUPERUSER BYPASSRLS`; se usa para respaldos DR, inventario de inquilinos y tareas multitenant.
- **Referencias DSN seguras:** Pasa las DSN mediante `file:/etc/olivares/secrets/app.dsn` (`0600`) o `env:DATABASE_URL`, nunca como credenciales en texto claro en los argumentos del proceso.

## 1. Dimensionar los pools de conexiones de PostgreSQL

Cada nodo de Olivares AI abre más conexiones que las de su pool de aplicación. Dimensiona `max_connections` en PostgreSQL para cubrir todas las clases de conexión de todos los nodos:

| Clase de conexión | Controlada por | Consumo por nodo | Propósito |
| --- | --- | --- | --- |
| Pool de aplicación | `OLIVARES_DB_MAX_CONNS` (por defecto `20`) | Hasta `OLIVARES_DB_MAX_CONNS` | Lecturas y escrituras en ejecución aisladas por inquilino bajo RLS |
| Bloqueo de líder HA | Sesión dedicada con keepalive | `1` conexión persistente | Mantiene el bloqueo consultivo de sesión `olivares.leader.v1` |
| Pool administrativo multitenant | `--admin-dsn` | Pool administrativo acotado | Inventario de inquilinos en segundo plano, volcados DR y trabajos multitenant |
| Sesión de DDL / migración | `--owner-dsn` (o `--dsn` en modo de rol único) | Transitoria al arrancar o en `migrate apply` | Ejecuta migraciones expand-contract bajo bloqueo consultivo |
| Bloqueo de coordinación DR | Sesión única dedicada | Transitoria durante `olivares dr` | Serializa copias y restauraciones sin competir con el pool de aplicación |

Utiliza esta fórmula de capacidad para `max_connections`:

```text
max_connections >= (nodos * (OLIVARES_DB_MAX_CONNS + admin_conns + 4)) + superuser_reserved_connections + margen_operativo
```

Para un despliegue HA activo-pasivo de dos nodos con el valor por defecto `OLIVARES_DB_MAX_CONNS=20` y un pool administrativo reducido, el valor predeterminado `max_connections = 100` de PostgreSQL ofrece margen suficiente. En clústeres multitenant de alta concurrencia, aumenta `OLIVARES_DB_MAX_CONNS` en el entorno del servicio y eleva `max_connections` en PostgreSQL en proporción:

```bash
# Ejemplo: archivo de entorno del servicio (/etc/olivares/olivares.env)
OLIVARES_DB_MAX_CONNS=32
```

Si `OLIVARES_DB_MAX_CONNS` no está definido, no es positivo o no es numérico, Olivares AI registra una advertencia y vuelve a `20` en lugar de operar sin límite.

## 2. Configurar poolers externos de forma segura

Olivares AI funciona de forma limpia detrás de un pooler en modo sesión (como PgBouncer) sin depender de parámetros frágiles en el paquete de inicio:

1. **Exige `pool_mode = session`:** Nunca apuntes Olivares AI a un pooler en modo transacción (`pool_mode = transaction`) ni en modo sentencia.
   - **Fijado fail-closed de `search_path`:** En cada nueva conexión física, Olivares AI fija `search_path` al esquema del motor mediante `SELECT pg_catalog.set_config('search_path', $1, false)` tanto en la validación de conexión como tras conectarse, verificando el valor devuelto. No añade nada a `RuntimeParams` en el paquete de arranque para que los poolers nunca rechacen conexiones con `FATAL: unsupported startup parameter`. En modo transacción, el estado de sesión de `search_path` se pierde o se reinicia entre transacciones.
   - **Bloqueos consultivos de sesión:** La elección de líder HA (`olivares.leader.v1`), la serialización de migraciones y la coordinación DR usan bloqueos consultivos de sesión (`pg_try_advisory_lock`). El pooling de transacción multiplexa sesiones backend y rompe la titularidad del bloqueo.
2. **No descartes parámetros de inicio en silencio:** Evita recurrir a `ignore_startup_parameters` para omitir ajustes de seguridad; Olivares AI comprueba `search_path` en cada conexión física y rechaza la conexión si un intermediario lo reescribe.
3. **Mantén los keepalives TCP:** Asegúrate de que los tiempos de inactividad entre Olivares AI, el pooler y PostgreSQL no cierren en silencio la sesión del líder.

Extracto mínimo de configuración de PgBouncer para Olivares AI:

```ini
[pgbouncer]
pool_mode = session
max_client_conn = 200
default_pool_size = 40
server_reset_query =
tcp_keepalive = 1
```

## 3. Validar roles y gestionar migraciones expand-contract

Antes de actualizar el motor o PostgreSQL, comprueba la postura de roles y el historial de migraciones aplicadas.

### Verificar la postura de roles sin modificar datos

```bash
olivares db check \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --strict
```

- Código de salida `0`: todos los roles comprobados cumplen las guardas de arranque.
- Código de salida `1`: algún rol incumple un requisito (por ejemplo, `SUPERUSER`, `BYPASSRLS` en `--dsn`/`--owner-dsn` o falta de `BYPASSRLS` en `--admin-dsn`).
- Código de salida `6`: un error de conexión o acceso impidió emitir un veredicto.

### Inspeccionar el historial de migraciones

```bash
olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
```

Olivares AI utiliza un modelo de esquema **expand-contract** en línea (`schema_migrations_core` más tablas de seguimiento por módulo). Revertir el binario cruzando una migración `contract` no es seguro; consulta siempre `migrate status` antes de planificar un retroceso.

### Satisfacer la comprobación previa de privilegios en el modelo propietario/aplicación

Con roles separados de propietario y aplicación, el arranque verifica antes de su primer cambio duradero que `olivares_app` dispondrá de privilegios DML efectivos sobre las nuevas relaciones. Elige uno de los dos flujos admitidos:

```bash
# Opción A: Privilegios por defecto para tablas futuras (configurado por `olivares db init --owner-role`)
psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'ALTER DEFAULT PRIVILEGES IN SCHEMA public
     GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO olivares_app;'

# Opción B: Despliegue explícito en tres fases (migrate -> grant -> serve) para entornos con GRANT manual
olivares migrate apply \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn

psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app;'

olivares serve \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn
```

`olivares migrate apply` aplica el esquema y finaliza sin abrir puertos de escucha, sin elección de líder y sin aceptar `--admin-dsn`.

## 4. Ejecutar una actualización de versión mayor de PostgreSQL (15 a 16, 17 o 18)

Al saltar entre versiones mayores de PostgreSQL, ten en cuenta tres aspectos específicos de Olivares AI:

1. **Contrato de control de restauración DR:** Los controles de restauración DR inscritos están vinculados a la versión mayor de PostgreSQL (contratos verificados: **15, 16, 17 y 18**). Un control nunca se repara automáticamente tras un `pg_upgrade` in situ; si su catálogo o permisos dejan de coincidir con la nueva versión mayor, la verificación DR lo rechaza.
2. **Guarda `pg_maintain` en PostgreSQL 17+:** Desde PostgreSQL 17, el rol predefinido `pg_maintain` otorga privilegios `MAINTAIN`. Olivares AI consulta `server_version_num` y rechaza roles de aplicación con privilegios efectivos `MAINTAIN` / `pg_maintain`. Comprueba que tus scripts de actualización no concedan `pg_maintain` a `olivares_app`.
3. **Paridad de binarios cliente:** Asegúrate de que `pg_dump` y `pg_restore` en el host de Olivares AI coincidan con la nueva versión mayor antes de ejecutar copias posteriores.

### Procedimiento paso a paso

1. **Ejecutar comprobaciones previas de salud y migraciones:**

   ```bash
   olivares doctor
   olivares db check --dsn file:/etc/olivares/secrets/app.dsn --owner-dsn file:/etc/olivares/secrets/owner.dsn --admin-dsn file:/etc/olivares/secrets/admin.dsn --strict
   olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
   ```

2. **Crear y verificar un respaldo DR cifrado antes de tocar PostgreSQL:**

   ```bash
   sudo olivares login
   sudo install -d -m 0700 /var/backups/olivares
   BUNDLE="/var/backups/olivares/pre-pg-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"
   sudo olivares dr backup \
     --data-dir /var/lib/olivares \
     --engine postgres \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn \
     --admin-dsn file:/etc/olivares/secrets/admin.dsn \
     --out "$BUNDLE" \
     --passphrase-file /run/secrets/dr-pass

   sudo olivares dr verify \
     --in "$BUNDLE" \
     --passphrase-file /run/secrets/dr-pass \
     --scratch-dsn file:/run/secrets/scratch.dsn
   ```

3. **Drenar y detener los nodos de Olivares AI:**
   Detén primero los nodos en espera (*standby*) y después el líder activo. El líder renuncia a su bloqueo consultivo dentro del plazo de 5 segundos para no dejar sesiones abiertas.
4. **Actualizar PostgreSQL (recomendado: clúster destino limpio + restauración lógica, o `pg_upgrade` escalonado):**
   - **Clúster destino limpio (recomendado para saltos mayores):** Aprovisiona la nueva versión mayor de PostgreSQL, inicializa los roles con `olivares db init`, instala el paquete `postgresql-client-<major>` correspondiente y restaura el paquete DR verificado (definiendo `--owner-dsn file:/etc/olivares/secrets/owner.dsn` si usas separación propietario/aplicación).
   - **`pg_upgrade` in situ:** Sigue el procedimiento oficial de `pg_upgrade`, ejecuta `VACUUM ANALYZE`, actualiza `postgresql-client-<major>` en el host de Olivares AI y vuelve a validar tu postura de restauración DR antes de reanudar los respaldos programados.
5. **Revalidar roles, iniciar Olivares AI y confirmar el estado tras la actualización:**

   ```bash
   olivares db check \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn \
     --admin-dsn file:/etc/olivares/secrets/admin.dsn \
     --strict

   # Iniciar el servicio y verificar disponibilidad y esquema
   curl -fsS https://olivares.internal:8443/readyz
   olivares status
   olivares doctor
   olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
   ```

6. **Generar un nuevo respaldo DR de línea base en la nueva versión mayor** y verificarlo con `olivares dr verify --scratch-dsn ...`.

## Solución de problemas

| Síntoma | Causa probable | Resolución |
| --- | --- | --- |
| `FATAL: sorry, too many clients already` | `OLIVARES_DB_MAX_CONNS` × nodos más conexiones de líder/admin/operación superan `max_connections` | Reduce `OLIVARES_DB_MAX_CONNS` o aumenta `max_connections` según la fórmula de capacidad |
| El arranque falla con `search_path reads back as ...` o bloqueos inestables | El pooler usa modo `transaction` o `statement`, o un intermediario reescribe `search_path` | Cambia PgBouncer a `pool_mode = session` y desactiva reescrituras de sesión |
| `olivares db check --strict` sale con código `1` tras actualizar | `olivares_app` adquirió `SUPERUSER`, `BYPASSRLS` o (en PostgreSQL 17+) `pg_maintain` | Revoca los privilegios elevados de `olivares_app` y vuelve a ejecutar `olivares db check --strict` |
| El arranque rechaza la actualización por comprobación previa de privilegios (`SQLSTATE 42501` prevenido) | Faltan privilegios por defecto o `GRANT` manual en la separación propietario/aplicación | Ejecuta `ALTER DEFAULT PRIVILEGES` o sigue el flujo `migrate apply` → `GRANT` → `serve` |
| `DR restore control contract: PostgreSQL major <major> is unsupported` | Versión mayor fuera de 15-18 o un `pg_upgrade` in situ dejó un control desfasado | Actualiza a PostgreSQL 15-18 y valida un ciclo completo de respaldo/restauración DR en la versión destino |
| `pg_dump: server version mismatch` durante un respaldo | El paquete `postgresql-client` del host es anterior al servidor actualizado | Instala `postgresql-client-<major>` acorde al servidor y verifica `pg_dump --version` |

## Notas de seguridad y gobernanza

- **Integridad de Row-Level Security:** Nunca relajes `NOSUPERUSER NOBYPASSRLS` en `--dsn` ni en `--owner-dsn` para sortear un error de migración o actualización; eso desactiva silenciosamente `FORCE ROW LEVEL SECURITY`.
- **Higiene de credenciales:** Mantén los archivos DSN con permisos `0600` propiedad del usuario del servicio y nunca pases contraseñas en argumentos de shell ni en unidades systemd.
- **Continuidad de auditoría:** Acompaña siempre las actualizaciones mayores de un respaldo cifrado `olivares dr` y conserva bajo custodia separada la clave de firma de auditoría (`OLIVARES_AUDIT_SIGNING_KEY_FILE`) y la KEK.

## Preguntas frecuentes

### ¿Puedo usar PgBouncer en modo transaction pooling con Olivares AI?

No. Olivares AI fija `search_path` por conexión física con verificación fail-closed y utiliza bloqueos consultivos de sesión en PostgreSQL para la elección de líder HA (`olivares.leader.v1`), serialización de migraciones y coordinación DR. Utiliza `pool_mode = session` o conéctate directamente a PostgreSQL con `OLIVARES_DB_MAX_CONNS` ajustado a tu presupuesto de `max_connections`.

### ¿Qué ocurre si no configuro `OLIVARES_DB_MAX_CONNS`?

Olivares AI limita automáticamente el pool de aplicación de PostgreSQL a `20` conexiones por nodo. Un valor no positivo o no válido registra una advertencia y vuelve a `20`.

### ¿Qué versiones mayores de PostgreSQL son compatibles con los controles de restauración DR?

PostgreSQL 15, 16, 17 y 18 cuentan con contratos verificados de control de restauración DR. Mantén siempre `pg_dump` y `pg_restore` alineados con la versión mayor del servidor y ejecuta una verificación en base temporal tras cada actualización mayor.
