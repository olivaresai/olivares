---
title: "Actualizar Olivares AI de forma segura"
description: >-
  Actualizaciones controladas en DEB, RPM, Docker Compose y Olivares AI
  Server, instantáneas y copias DR previas, verificación de salud, reversión segura
  y transiciones de edición entre Community, Engineer y Business.
---

Una actualización de Olivares AI sustituye el binario del motor conservando el directorio de datos, las claves de firma de auditoría y el material TLS. El motor aplica automáticamente las migraciones de esquema hacia delante al arrancar. Dado que un binario anterior rechaza un esquema central más reciente, realiza siempre una copia de seguridad verificada antes de actualizar.

Para detalles completos sobre canales y paquetes sin conexión, consulta [Actualizar y revertir](/es/how-to/upgrade-and-rollback/).

## 1. Buenas prácticas de instantáneas y copias previas a la actualización

Antes de cualquier actualización -incluidas las correcciones rutinarias - , realiza una copia de seguridad de recuperación ante desastres con la versión **actualmente instalada**:

Mientras el motor está en ejecución, `olivares dr backup` registra la copia en el
libro de auditoría a través del motor. Inicia sesión una vez en la CLI con la
misma cuenta que ejecuta la copia (`sudo` se ejecuta como `root`, así que
iniciar sesión con tu cuenta no root no basta), o pasa `--token-file <file>` (o
`OLIVARES_TOKEN`):

```bash
sudo olivares login
```

Inicia sesión con una cuenta superadmin o usa el token de una cuenta superadmin (`olivares tokens issue --superadmin`): la entrada de la copia en el ledger es de todo el servidor, así que el token de una organización, sea cual sea su rol, se rechaza antes de que empiece la copia.

```sh
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <tu-archivo-passphrase-dr>
```

En despliegues con PostgreSQL, pasa `--engine postgres` junto con `--dsn`, `--owner-dsn` y `--admin-dsn` (obligatorio para `pg_dump` frente a tablas con `FORCE ROW LEVEL SECURITY`). Verifica el paquete antes de tocar el binario:

```sh
sudo olivares dr verify \
  --in /var/backups/olivares/pre-upgrade-<marca-temporal>.drbundle \
  --passphrase-file <tu-archivo-passphrase-dr>
```

Guarda el archivo de frase de paso o la clave KMS (`--kek-key-file`) fuera del servidor. En hosts DEB y RPM con systemd, las actualizaciones de paquete también guardan una instantánea local previa a la migración en `/var/lib/olivares/backups/pre-upgrade/` (conservando las 3 últimas); los hosts PostgreSQL requieren `--admin-dsn` en `/etc/olivares/olivares.env` y `pg_dump`.

## 2. Actualizar según el método de instalación

### Debian y Ubuntu (DEB)

Community:

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares
```

Engineer o Business (desde el canal con licencia configurado por `olivares activate`):

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares-business
```

### RHEL, AlmaLinux, Rocky Linux y Fedora (RPM)

Community o ediciones de pago (actualiza `olivares` o `olivares-business` junto con `olivares-selinux` en hosts con SELinux targeted):

```sh
sudo dnf upgrade 'olivares*'
```

Las actualizaciones por paquete reinician un servicio `olivares` en ejecución con la nueva versión tras tomar la instantánea previa a la migración, y dejan detenido un servicio que ya estaba detenido.

### Docker y Docker Compose

Descarga la etiqueta de imagen objetivo y recrea el contenedor sobre el mismo volumen persistente de datos:

```sh
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up -d
```

Los contenedores activados para Engineer o Business descargan automáticamente la compilación con licencia correspondiente en `ota/` dentro del volumen de datos antes de servir. No ejecutes `olivares upgrade` sobre un binario `/usr/bin/olivares` gestionado por paquete (sale con código `2` por diseño).

### Olivares AI Server (appliance) y binarios independientes

En Olivares AI Server, inicia la unidad de actualización del appliance:

```sh
# Licensed Olivares AI Engineer or Business builds only (without a license, this unit exits without updating):
sudo systemctl start olivares-appliance-update.service

# Community builds (unlicensed):
sudo dnf upgrade
```

En instalaciones con binario independiente (`install.sh`), previsualiza primero el plan y luego aplícalo:

```sh
olivares upgrade --check
sudo olivares upgrade
```

En binarios independientes con licencia, indica la edición activa (`--edition engineer` o `--edition business`) para que no consulte el canal público exclusivo de Community.

## 3. Verificar la salud tras la actualización

Confirma la versión en ejecución, el estado del canal y las comprobaciones del host:

```sh
olivares version
olivares upgrade --check
sudo olivares doctor
```

Verifica tanto el endpoint de actividad como el de disponibilidad en el listener HTTPS del motor:

```sh
curl -fsS -k https://127.0.0.1:8443/healthz
curl -fsS -k https://127.0.0.1:8443/readyz
```

`/healthz` confirma que el servidor HTTP responde (`200 {"status":"ok"}`); `/readyz` confirma que el almacén (y el liderazgo de alta disponibilidad cuando aplique) está sano antes de volver a dirigir tráfico al nodo.

## 4. Reversión segura

`olivares upgrade --force-rollback` permite instalar un ejecutable anterior y registra una entrada de auditoría, **pero un binario anterior rechaza un esquema central más reciente** (incluidas las migraciones aditivas). Nunca edites el historial de migraciones.

Para revertir tras un avance de esquema:

1. Detén el motor (`sudo systemctl stop olivares` o detén el contenedor).
2. Conserva el directorio de datos actualizado, la configuración, el material TLS y las claves externas de sellado para conciliación.
3. Usa el **binario de la versión anterior** para restaurar el `.drbundle` previo a la actualización obtenido en el paso 1 (consulta [Copia de seguridad y restauración](/es/how-to/backup-and-restore/)).
4. Confirma que la continuidad del ledger y la verificación de la clave de auditoría tienen éxito, arranca la versión anterior y vuelve a comprobar `/readyz`.

## 5. Transiciones de edición (Community → Engineer → Business)

Según el modelo de ediciones:

- **Community** (gratuita, AGPL-3.0) ofrece lo esencial para una persona o un servidor pequeño: sesiones, chat, proveedores propios, terminal, archivos, Git, usuarios locales, copia de seguridad, actualización, confinamiento del sistema operativo y registro de auditoría firmado.
- **Engineer** (19 US$/mes o 190 US$/año, 1 servidor activo) incluye todo lo de Community más el cockpit multisesión, mapa de acceso, reglas, skills, conocimiento, servidores MCP, uso y límites, permisos de carpetas por persona, proveedores compartidos y secretos usados por agentes.
- **Business** (99 US$/mes o 990 US$/año, 1 servidor activo) incluye todo lo de Engineer más identidad de la organización (SSO/LDAP), grupos y departamentos, proveedores y límites asignados por administración, portal de miembros, supervisión entre personas, conexiones, exportación/retención del registro, cumplimiento y gestión de flota. Las cuatro familias de Business están incluidas sin límite de usuarios.

Para pasar directamente de Community a Engineer o Business:

```sh
sudo olivares activate
sudo olivares license status --data-dir /var/lib/olivares
```

En hosts DEB y RPM, `olivares activate` configura el canal con licencia y cambia el paquete a `olivares-business` (que incluye Engineer y Business). Si el canal con licencia aún no tiene tu versión actual del motor, ejecuta `sudo olivares edition-switch` cuando se publique. Para trasladar una licencia a otro servidor, ejecuta `sudo olivares deactivate` en el host anterior (o `sudo olivares activate --transfer` en el nuevo, hasta 3 transferencias cada 30 días).

Si una licencia se desactiva o caduca, los datos almacenados siguen siendo legibles, exportables y eliminables; las rutas de pago devuelven `403 edition_required` hasta la reactivación.
