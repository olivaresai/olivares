---
title: "Ejecutar copias programadas y simulacros de restauración ante desastres"
description: >-
  Programe copias de seguridad y verificación automáticas, ejecute simulacros
  no destructivos en un host de pruebas aislado o base de datos temporal,
  verifique las cadenas de auditoría restauradas y documente RPO y RTO.
---

Las copias programadas, la replicación externa, `olivares dr verify`,
`olivares dr drill`, `olivares dr restore` y `olivares audit verify` están
disponibles en **todas las ediciones**: **Olivares AI Community**,
**Olivares AI Engineer** y **Olivares AI Business**. **Olivares AI Engineer**
añade trazas, métricas y supervisión de salud locales; **Olivares AI Business**
añade exportación externa de auditoría (`olivares audit export`,
`GET /v1/audit/export`), pruebas de árbol, informes de cumplimiento, envío a
SIEM/ITSM y claves de firma selladas con KMS (CMEK, BYOK y HYOK).

Una copia de seguridad no probada no es una copia de seguridad. Los simulacros
regulares no destructivos demuestran que sus archivos `.drbundle` cifrados se
descifran con su KEK almacenada, se restauran limpiamente y conservan un libro
mayor de auditoría continuo dentro de sus objetivos de RPO y RTO.

## Programar copias de seguridad y verificación automáticas

Configure copias automáticas desde la pantalla **Copias de seguridad** de la consola
(`/backups`) o mediante `PUT /v1/console/dr/schedule` con un token de
administrador del sistema (`system:admin`). El motor ejecuta un proceso
periódico controlado por líder (`dr-backup-schedule`, regulado por
`OLIVARES_DR_SCHEDULE_INTERVAL`, por defecto `1m`; `"0"` lo desactiva) que
evalúa las expresiones cron de 5 campos y registra los resultados en el libro
mayor de auditoría.

| Campo de programación | Propósito | Notas |
|---|---|---|
| `enabled` y `cron` | Cadencia de copias | Expresión cron de 5 campos (por ejemplo `0 2 * * *`). |
| `retain_days` | Retención local | Entero no negativo que controla la retención local de paquetes. |
| `local_target` | Directorio de copias gestionado | Debe estar montado y ser escribible; requiere superadministrador. |
| `verify_cron` | Cadencia de pruebas de restauración | Verifica automáticamente la copia programada más reciente y registra `last_verify_rto_ms`. |
| `rpo_hours` y `rto_minutes` | Objetivos de recuperación | Se usan para calcular `rpo_exceeded` y `rto_exceeded`. |
| `offsite` | Copia externa compatible con S3 | Acepta `endpoint`, `bucket`, `region`, `prefix`, `credential_ref` y `gfs` (`daily`, `weekly`, `monthly`, `yearly`, `keep_last`). |
| `require_dual_control_restore` | Control dual en restauración desde consola | Exige que una segunda cuenta de administrador apruebe restauraciones en consola (el armado es inmediato; el desarmado espera). |

Consulte `GET /v1/console/dr/schedule` para supervisar `last_run`, `next_run`,
`last_run_status`, `last_run_error`, `last_backup`, `backup_age_seconds`,
`last_verify`, `last_verify_status`, `last_verify_rto_ms`, `rpo_exceeded`,
`rto_exceeded` y `offsite_lock` (`compliance`, `governance`, `no_default`,
`none` o `unknown`).

Una copia o una prueba de restauración programada que se corta porque el servidor
se detiene o se reinicia termina como `failed` con el motivo `interrupted`
(`last_run_failure_reason`, `last_verify_failure_reason`) y se ejecuta una vez
más, pocos minutos después del siguiente arranque. Un servidor que terminó sin
aviso (un fallo, un corte de luz) lo registra al volver a arrancar. Si el segundo
intento también se corta, el siguiente se ejecuta a su hora programada. Con varios
nodos sobre una misma base de datos PostgreSQL, solo la ejecuta el nodo activo. Un
servidor restaurado desde una copia programada también arranca con esa copia
marcada como `interrupted`, porque se hizo mientras se ejecutaba, y crea una nueva.

Una prueba de restauración que toca antes de la primera copia programada todavía
no tiene nada que probar. No registra ningún resultado, `olivares dr status` y la
página de copias de seguridad lo indican, y se ejecuta después de esa copia. Si
tocaba una copia y no hay ninguna, o si las copias programadas están desactivadas,
la prueba termina como `failed`.

## Ejecutar simulacros de restauración no destructivos

### Simulacro de continuidad sintético

Ejecute `olivares dr drill` para inicializar un libro mayor firmado efímero en
un directorio temporal, respaldarlo, destruir el entorno efímero, restaurarlo y
verificar toda la cadena sin tocar ningún directorio de datos de producción:

```bash
olivares dr drill --events 100
```

Para entornos PostgreSQL, pase `--scratch-dsn` apuntando a un DSN de
mantenimiento con privilegios de superusuario para que `dr drill` ejecute el
mismo ciclo en bases de datos desechables junto a la comprobación de SQLite:

```bash
olivares dr drill --events 100 --scratch-dsn env:OLIVARES_SCRATCH_DSN
```

### Simulacro sobre un paquete SQLite real (`--from`)

Para probar un `.drbundle` real de producción SQLite en un directorio temporal
sin motor ni red, volver a verificar todo su libro mayor y sellar un evento
firmado `dr.drill` en el libro mayor de auditoría del entorno:

```bash
sudo olivares dr drill \
  --from /var/backups/olivares/olivares-dr-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --rto-target 30m \
  --rpo-target 24h
```

Añada `--no-record` para ejecutar el simulacro sin añadir un evento `dr.drill`
al libro mayor. El código de salida `7` indica que el paquete se restauró
correctamente y la cadena se verificó, pero el RPO o RTO medido superó el
objetivo indicado.

### Verificación no destructiva de paquetes (`dr verify`)

Tanto para paquetes SQLite como PostgreSQL, `olivares dr verify` extrae el
paquete a un directorio temporal, lo autentica, descifra sus claves y restaura
en una ubicación temporal:

```bash
# Paquete SQLite
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-dr-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase

# Paquete PostgreSQL (con base de datos temporal)
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-pg-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

Sin `--scratch-dsn`, `dr verify` sobre PostgreSQL comprueba únicamente la
integridad del paquete y el descifrado de claves, e informa de que el libro
mayor no se restauró ni se volvió a verificar.

### Simulacro completo en un host de pruebas aislado

Al menos trimestralmente, restaure un `.drbundle` real en un host de pruebas
limpio y aislado (nunca en el host de producción activo) para probar de extremo
a extremo la preparación del host, el arranque del servicio y los procedimientos:

1. En una máquina virtual clonada, regenere `/etc/machine-id` antes de restaurar
   para que el host de pruebas no suplante la identidad de la máquina de
   producción:

   ```bash
   sudo rm -f /etc/machine-id && sudo systemd-machine-id-setup
   ```

2. Detenga el servicio de Olivares AI en el host de pruebas y ejecute
   `olivares dr restore`:

   ```bash
   sudo systemctl stop olivares
   sudo olivares dr restore \
     --in /srv/dr-staging/olivares-dr-latest.drbundle \
     --passphrase-file /run/secrets/dr-passphrase \
     --data-dir /var/lib/olivares \
     --operator "sre-oncall" \
     --reason "Quarterly DR restore drill"
   ```

   Pase `--force` si sustituye un directorio ocupado, o
   `--files-root <directorio>` para restaurar carpetas registradas bajo otra
   ruta. En otro host, la restauración se completa sin licencia comercial activa;
   no necesita transferir la licencia de producción para verificar la integridad
   de la base de datos y del libro mayor en pruebas.

3. Inicie el motor de pruebas (`sudo systemctl start olivares`) y verifique su
   estado.

## Verificar cadenas de auditoría restauradas e integridad de la base de datos

`olivares dr restore` autentica el paquete (`hmac-sha256-kek-v1`), descifra las
claves de firma selladas, restaura el almacén SQLite o PostgreSQL y falla con
código distinto de cero si el libro mayor restaurado no mantiene la continuidad.
Tras iniciar el motor en pruebas, ejecute ambas comprobaciones:

```bash
sudo olivares doctor --data-dir /var/lib/olivares
sudo olivares audit verify --data-dir /var/lib/olivares
```

Con `olivares audit verify -o json` puede archivar la salida como evidencia del
simulacro (y opcionalmente adjuntarla a un paquete de soporte mediante
`--verify-report`).

## Documentar RPO y RTO

Registre las siguientes métricas tras cada verificación programada y cada
simulacro en pruebas:

1. **Metadatos del paquete**: nombre de archivo, marca temporal (`taken_at`) y
   resumen SHA-256 (`bundle_sha256`).
2. **RPO medido**: antigüedad de la copia verificada más reciente
   (`backup_age_seconds` o `rpo_seconds` de `dr drill --from`) frente a
   `rpo_hours` o `--rpo-target`.
3. **RTO medido**: tiempo total para extraer, autenticar, descifrar, restaurar,
   arrancar y verificar el libro mayor (`last_verify_rto_ms` o `rto_ms` de
   `dr drill`) frente a `rto_minutes` o `--rto-target`.
4. **Prueba del libro mayor**: `chain_ok`, número de inquilinos y eventos, y el
   `ledger_seq` del evento de auditoría sellado `dr.drill`.

Para la creación completa de copias, custodia de claves y contratos de
restauración de PostgreSQL, consulte
[Copia de seguridad y restauración](/es/how-to/backup-and-restore/) y
[Actualizar y revertir](/es/how-to/upgrade-and-rollback/).
