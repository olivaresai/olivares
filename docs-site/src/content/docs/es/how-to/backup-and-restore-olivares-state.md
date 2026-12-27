---
title: "Hacer copia de seguridad y restaurar el estado de Olivares AI"
description: >-
  Inventario completo de estado y guía de recuperación para estaciones de trabajo y
  servidores de Olivares AI: instantáneas de SQLite y PostgreSQL, custodia de KEK
  y claves de sellado, replicación externa, rotación de claves y restauración
  verificada con olivares dr.
---

En Olivares AI, las copias de seguridad y restauración completas en una máquina limpia, las copias programadas, la replicación externa y la rotación de la clave del almacén pertenecen a **Olivares AI Community** y funcionan en **todas las ediciones** (Olivares AI Community, Olivares AI Engineer y Olivares AI Business). Según las reglas de custodia de ediciones de Olivares AI, los datos escritos por capacidades situadas por encima de Olivares AI Community permanecen guardados en la base de datos y dentro de los bundles de `olivares dr backup`, de modo que al restaurarlos en un servidor con licencia vuelven a estar accesibles sin pérdida de datos. **Olivares AI Business** añade firma externa de checkpoints (`OLIVARES_LEDGER_SIGNER`), custodia KMS obligatoria (`OLIVARES_KEY_CUSTODY`, `OLIVARES_LEDGER_CUSTODY`). Tanto `GET /v1/audit/verify` como `olivares audit verify` están disponibles en todas las ediciones.

Una copia de seguridad de Olivares AI no es una copia sin procesar de la base de datos. Cada bundle (`*.drbundle`) debe preservar la **continuidad de la cadena de hashes por tenant** y la **custodia de las claves de firma** para que el ledger de auditoría restaurado verifique de extremo a extremo. Si una restauración no puede demostrar la continuidad del ledger, `olivares dr restore` termina con código distinto de cero.

## 1. Qué incluye el estado de Olivares AI

`olivares dr backup` empaqueta la instantánea del almacén, la identidad criptográfica y el estado local del host en un bundle comprimido con gzip cuya instantánea del almacén va sellada en fragmentos AES-256-GCM de 1 MiB (`aes-256-gcm-chunked-v1`) y cuyo manifiesto se autentica con tu clave de cifrado de claves (`hmac-sha256-kek-v1`).

| Clase de estado | Qué transporta el bundle | Notas y reglas de custodia |
|---|---|---|
| **Instantánea del almacén** | SQLite (`VACUUM INTO`) o PostgreSQL (`pg_dump --format=custom`), o un puntero de metadatos `--pitr-ref` | Las versiones principales de PostgreSQL admitidas son **15, 16, 17 y 18**; los bundles acompañantes de PITR omiten los bytes del almacén y se emparejan con el archivado WAL |
| **Claves de firma y keyrings** | `*-signing.key` (`audit-signing.key`, `catalog-signing.key`, `policy-signing.key`), `memory-portability.key`, `communication-content-keyring.json`, `communication-cursor-keyring.json` | Cifrado bajo la KEK del bundle; los keyrings deben ser archivos regulares con permisos `0400`, `0440`, `0600` o `0640`. `OLIVARES_AUDIT_SIGNING_KEY_FILE` en poder del operador y las claves envueltas por BYOK/CMEK quedan fuera del bundle (`operator_keys`) |
| **Claves de sellado y sondas** | `secret-store.key`, `totp-seed.key`, `sso-secret.key`, `eventing-secret.key`, más sondas HMAC-SHA-256 | Las claves proporcionadas por `OLIVARES_SECRET_STORE_KEY`, `OLIVARES_TOTP_SEED_KEY`, `OLIVARES_SSO_SECRET_KEY` u `OLIVARES_EVENTING_SECRET_KEY` pertenecen al despliegue y no se custodian en el bundle; configura los mismos valores al restaurar |
| **Identidad de ejecución** | `execution-environment-id` | Vincula las cuentas de proveedores; si `OLIVARES_EXECUTION_ENVIRONMENT_ID` tiene un valor distinto en el destino, la restauración rechaza la operación antes de escribir |
| **Material TLS y ACME** | `tls.crt`, `tls.key`, CA local, par de respaldo `.local` y estado de renovación ACME (`acme.json`, `acme-account.key`, `acme-credential-namespace`) del directorio de datos | Las rutas externas `--tls-cert` / `--tls-key` pertenecen al despliegue y aparecen en `not_included` |
| **Archivos de estado del servidor** | `sftp-host-key`, `enterprise-activation.audit.jsonl`, `enterprise-activation.audit.draining.jsonl`, `upgrade-audit.log` | Sellados bajo la KEK del bundle (`O_NOFOLLOW`: los archivos enlazados simbólicamente se excluyen y se listan en `not_included`); restaurados con modo `0600`, propiedad del motor y etiquetas SELinux |
| **Custodia de licencia** | `license.key`, `license-trust.json`, `activation-refresh.json`, `channel-credential.tok`, `connect/` (archivos de identidad) | Se restaura activa solo si coincide `/etc/machine-id`; un host nuevo recibe únicamente el documento de confianza (`sudo olivares activate --transfer` o `sudo olivares license install <file>`). Los bloqueos ligados al host en `connect/` se excluyen por regla. Las variables `OLIVARES_LICENSE_PATH` / `OLIVARES_LICENSE` pertenecen al despliegue |
| **Directorios de herramientas, almacenes de módulos y carpetas** | Copias de `profile-homes`, `tool-logins`, `tools`, `tools.jobs`, `session-skill-homes`, `accounts`, `gitpublish`, `skills`, `enterprise-activation.d`, `session-checkpoints`, `outside-stores`, almacenes de módulos declarados por la edición (`session-cockpit` en Engineer/Business, instantánea `VACUUM INTO` en SQLite y clave/certificado del nodo en PostgreSQL) y carpetas registradas. En las carpetas propias del directorio de datos se enmascaran los tokens de sesión y los valores que guarda el almacén de secretos del servidor. Los inicios de sesión propios de las herramientas de IA que hay en ellas y las carpetas registradas se copian tal cual, sellados con la KEK del bundle | Excluidos y nombrados en `not_included`: `session-attachments`, `session-worktrees` (incluido trabajo sin confirmar), `terminal-history`, `connect/` como árbol de datos, carpetas registradas con `backup: false` o enlaces simbólicos, carpetas de sesiones sin carpeta registrada (`session-workspaces`, `local-node-workspaces`), descargas de modelos (`ollama`, `model-servers`) y archivos SMB `/etc/olivares/netfolders/<name>.cred`. Las raíces enlazadas simbólicamente de subárboles del directorio de datos se siguen y se restauran como directorios reales. Toda entrada no declarada se registra como `unknown`: el bundle se escribe y se conserva sin ella, la CLI sale con `7` y los trabajos de API terminan en `failed` con `failure_reason: "unknown_content"` salvo que figure en `OLIVARES_DR_LEAVE_OUT` |

:::note[Clave de auditoría del operador en PostgreSQL de producción]
Con el perfil de configuración `postgres-prod`, el servidor firma eventos con `/etc/olivares/pki/audit-ed25519.pem` (`OLIVARES_AUDIT_SIGNING_KEY_FILE`). Como el bundle solo registra su huella pública (`operator_keys`) y nunca incluye esa clave privada, guarda una copia de `/etc/olivares/pki/audit-ed25519.pem` junto con tus bundles (separada de la KEK de DR).
:::

## 2. Elegir y proteger tu KEK de DR

Cada ejecución de `olivares dr backup`, `dr verify` y `dr restore` exige **exactamente una** fuente de clave de cifrado de claves (KEK):

- **Archivo de frase de paso Argon2id:** `--passphrase-file <path>` u `OLIVARES_DR_PASSPHRASE_FILE`
- **Archivo de clave de 32 bytes sin procesar o en base64 (ruta KMS):** `--kek-key-file <path>` u `OLIVARES_DR_KEK_FILE`

Sin la KEK, no es posible descifrar ni las claves de firma ni la instantánea del almacén. Guarda la KEK en un sistema separado de los archivos `.drbundle`.

En el primer arranque, una instalación sin programación guardada crea una programación diaria (`02:00 UTC`, retención de 30 días, verificación semanal los domingos a las `03:00 UTC`) que escribe en `<data-dir>/backups/` y sella con `<data-dir>/dr-recovery.key`, salvo que `OLIVARES_DR_PASSPHRASE_FILE` esté definida. Inspecciona ese estado y mueve copias fuera del host:

```bash
sudo -u olivares olivares dr status
```

Para dirigir las copias programadas a un punto de montaje local dedicado (como `/mnt/olivares-backups/<uuid>`):

```bash
sudo olivares dr target /mnt/olivares-backups/<filesystem-uuid>
# O volver a la carpeta backups/ del directorio de datos:
sudo olivares dr target --default
```

## 3. Realizar copias de seguridad consistentes

Cuando `olivares serve` está en ejecución, `olivares dr backup` registra el evento de copia de seguridad en el ledger de auditoría del sistema mediante la API del motor. Inicia sesión como superadmin (`sudo olivares login` en instalaciones de paquete como root) o pasa `--token-file <file>` / `OLIVARES_TOKEN` con un token de superadmin (`olivares tokens issue --superadmin`).

### SQLite (estaciones de trabajo y servidores de un solo nodo)

Las copias de SQLite usan `VACUUM INTO` sobre WAL, lo cual es seguro mientras `serve` sigue en marcha:

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/olivares-sqlite-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

Si alguna clave de sellado en vigor (como `OLIVARES_SECRET_STORE_KEY` o `secret-store.key`) no coincide con el almacén, `dr backup` rechaza la operación antes de escribir el bundle.

### PostgreSQL (instantánea lógica o acompañante PITR)

En PostgreSQL, `pg_dump` mantiene `row_security=off` y falla bajo `FORCE ROW LEVEL SECURITY` si se ejecuta con el rol de aplicación. Pasa `--dsn`, `--owner-dsn` (en el modelo separado propietario/aplicación) y `--admin-dsn` (`NOSUPERUSER BYPASSRLS`) usando referencias `file:` o `env:`:

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out /var/backups/olivares/olivares-pg-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

Existen otros dos flujos de PostgreSQL en `olivares dr backup`:

- **Volcado previo (`--snapshot-file <path>`):** empaqueta un archivo `pg_dump --format=custom` creado externamente junto con las claves y el manifiesto de puntas de cadena (pasa igualmente `--admin-dsn` para que el manifiesto multitenant quede completo).
- **Acompañante de recuperación a un punto en el tiempo (`--pitr-ref <uri>`):** genera un bundle solo con claves y manifiesto (sin bytes del almacén) para emparejarlo con el archivado continuo de WAL (`deploy/postgres/backup/pitr-setup.md`).

Para un recorrido detallado de programaciones estándar y en contenedores, consulta [Copia de seguridad y restauración](/es/how-to/backup-and-restore/).

## 4. Replicar fuera del sitio y aplicar retención (3-2-1)

Un bundle almacenado solo en el host que protege no es recuperación ante desastres. Replica directamente a un bucket compatible con S3 (AWS S3, Cloudflare R2, MinIO, Wasabi) y poda con retención Grandfather-Father-Son (GFS):

```bash
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --offsite-bucket olivares-dr \
  --offsite-region eu-west-1 \
  --offsite-prefix prod \
  --offsite-access-key-id-file /run/secrets/dr-akid \
  --offsite-secret-access-key-file /run/secrets/dr-secret \
  --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3
```

Para almacenamiento resistente a ransomware en un bucket con S3 Object Lock, separa las credenciales de escritura y de poda:

1. Ejecuta `dr backup ... --offsite-immutable` con al menos un nivel `--gfs-*` usando una credencial de escritura sin `s3:DeleteObject`. Cada bundle queda bloqueado en modo `COMPLIANCE` durante el periodo GFS más corto.
2. Ejecuta `olivares dr prune --offsite --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3` desde un host administrativo usando una credencial de poda distinta.

Gestiona los bundles externos existentes directamente con `olivares dr push`, `olivares dr ls --offsite` y `olivares dr pull`:

```bash
olivares dr ls --offsite --offsite-bucket olivares-dr --offsite-region eu-west-1
olivares dr pull --name olivares-dr-20261214T020000Z.drbundle \
  --out /var/backups/olivares/restore.drbundle \
  --offsite-bucket olivares-dr --offsite-region eu-west-1
```

## 5. Inspeccionar, verificar y hacer simulacros antes de un incidente

Inspecciona el manifiesto no secreto de un bundle (motor, tenants, puntas de cadena, rutas `not_included`) sin descifrarlo:

```bash
olivares dr inspect --in /var/backups/olivares/olivares-dr-<ts>.drbundle
```

Verifica un bundle de forma no destructiva (extrae, descifra, restaura en un destino temporal y verifica cada firma de evento, checkpoint y punta de cadena):

```bash
# SQLite (no requiere servidor de base de datos):
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase

# PostgreSQL (crea una base de datos y roles temporales mediante --scratch-dsn):
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

Para medir el RTO y registrar un evento firmado `dr.drill` sobre un bundle real de SQLite frente a tus objetivos SLO:

```bash
sudo olivares dr drill \
  --from /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --data-dir /var/lib/olivares \
  --rto-target 15m --rpo-target 24h
```

## 6. Restaurar el estado limpiamente

Detén el motor en ejecución antes de restaurar para que ningún escritor activo interfiera con el almacén ni con los archivos restaurados. Si un motor responde en `--data-dir`, `olivares dr restore` rechaza la operación y no modifica nada.

### Comprobaciones previas a la restauración

1. Instala la misma versión (o una más reciente compatible) de Olivares AI en el host de destino.
2. Asegúrate de que `/etc/machine-id` sea único en máquinas virtuales clonadas (`sudo rm /etc/machine-id && sudo systemd-machine-id-setup`) antes de restaurar si no deseas clonar la identidad de la máquina de origen.
3. Exporta o configura todas las claves de sellado propias del despliegue (`OLIVARES_SECRET_STORE_KEY`, `OLIVARES_TOTP_SEED_KEY`, `OLIVARES_SSO_SECRET_KEY`, `OLIVARES_EVENTING_SECRET_KEY`) y `OLIVARES_EXECUTION_ENVIRONMENT_ID` para que coincidan con el entorno de origen.
4. En PostgreSQL, coloca la clave de firma de auditoría del operador en `/etc/olivares/pki/audit-ed25519.pem` (`0640`, grupo `olivares`) y aprovisiona los roles de base de datos con `olivares setup` u `olivares db init`.
5. En PostgreSQL 15, 16, 17 y 18, configura `max_locks_per_transaction = 256` en `postgresql.conf` y reinicia PostgreSQL antes de una restauración que reemplace un entorno existente.

### Restauración en SQLite

Usa `--in-place` en una instalación SQLite existente para preparar y verificar la restauración antes de apartar el almacén y las claves actuales como `*.pre-restore-<timestamp>`:

```bash
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --passphrase-file /run/secrets/dr-passphrase \
  --in-place --force \
  --operator "ops@example.com" --reason "Workstation recovery from nightly bundle"
sudo systemctl start olivares
```

Si las carpetas registradas deben quedar bajo un nuevo directorio padre en un host de reemplazo, añade `--files-root /srv/olivares-folders`.

### Restauración en PostgreSQL

Al restaurar un bundle que incluye la rutina aislada de inventario de directorio, pasa `--superuser-dsn` apuntando a la base de datos de destino (por ejemplo, `.../olivares` en lugar de `.../postgres`) y elimina ese archivo DSN temporal de superusuario tras la verificación:

```bash
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --superuser-dsn file:/run/secrets/target-dba.dsn \
  --passphrase-file /run/secrets/dr-passphrase \
  --force \
  --operator "ops@example.com" --reason "Disaster recovery restore"
sudo rm -f /run/secrets/target-dba.dsn
sudo systemctl start olivares
```

Puedes consultar los controles locales de restauración sin iniciar el motor con `olivares dr restore-status --data-dir /var/lib/olivares -o json`.

### Verificación posterior a la restauración

1. Confirma que el servicio arranca sano y revisa `olivares doctor` y `olivares dr status`.
2. Reverifica el ledger de auditoría desde la CLI y compáralo con tu pin de checkpoint externo:
   ```bash
   sudo -u olivares olivares audit verify --data-dir /var/lib/olivares
   ```
3. En PostgreSQL, si el despliegue usa el cerco de escritor de eventing (**Olivares AI Engineer** y **Business**), verifica que esté aplicando reglas:
   ```bash
   sudo olivares eventing fence verify --engine postgres \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn
   ```
4. Si restauraste en un servidor distinto con una edición de pago, transfiere o instala la licencia (`sudo olivares activate --transfer` o `sudo olivares license install <file>`).

## 7. Rotar o recuperar claves de cifrado del almacén

`secret-store.key` (que sella claves de proveedores, secretos usados por agentes, credenciales de conexión y elementos del almacén privado) puede rotarse con el motor detenido mediante `olivares keys rotate-store`:

```bash
sudo systemctl stop olivares
sudo olivares dr backup --data-dir /var/lib/olivares \
  --out /var/backups/olivares/before-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase
sudo olivares keys rotate-store \
  --data-dir /var/lib/olivares \
  --backup /var/backups/olivares/before-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --actor "ops-oncall" --reason "Scheduled store key rotation"
sudo systemctl start olivares
sudo olivares dr backup --data-dir /var/lib/olivares \
  --out /var/backups/olivares/after-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

- Cuando `OLIVARES_SECRET_STORE_KEY` suministra la clave desde el entorno (por ejemplo entre réplicas PostgreSQL multinodo), pasa `--next-key-file /run/secrets/next-store.key --confirm-every-node-gets-the-next-key` y actualiza `OLIVARES_SECRET_STORE_KEY` en todos los nodos antes de arrancar ninguno.
- Si una rotación se interrumpe y deja `secret-store-next.key`, vuelve a ejecutar `olivares keys rotate-store` para completarla o pasa `--abandon` cuando ningún secreto se haya vuelto a sellar.
- Solo si la clave del almacén se perdió de forma definitiva en todas las copias de seguridad y nodos, ejecuta `olivares keys reset-store --confirm-lost-key --actor <name> --reason <why>` con el motor detenido para limpiar los secretos irrecuperables y registrar el evento en el ledger antes de volver a introducir las credenciales.
- Inspecciona en cualquier momento la custodia de claves de firma y los sobres KMS con `olivares keys status` (o `--verify-envelopes` para autenticar sobres sellados frente al backend KMS configurado).

## Guías relacionadas

- [Copia de seguridad y restauración](/es/how-to/backup-and-restore/)
- [Actualizar y revertir](/es/how-to/upgrade-and-rollback/)
- [Endurecer un despliegue](/es/how-to/security-hardening/)
- [Resolución de problemas](/es/how-to/troubleshooting/)
