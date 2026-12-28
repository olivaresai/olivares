---
title: "Ejecutar diagnósticos con olivares doctor y generar paquetes de soporte redactados"
description: >-
  Guía empresarial para ejecutar olivares doctor en hosts de servicio, locales
  y cliente, verificar sondas de salud y disponibilidad, y generar paquetes de
  soporte redactados con cierre seguro mediante CLI o API de consola.
---

## Resumen ejecutivo

Utilice `olivares doctor` para verificar la salud de la instalación en el host, el confinamiento del servicio, las sondas TLS, la coherencia del almacén y la integridad opcional de la cadena de auditoría sin imprimir nunca valores secretos. Al escalar un incidente, ejecute `olivares support bundle` (o el punto de conexión de consola `POST /v1/console/support-bundle`) para generar un archivo atómico `.tar.gz` con permisos `0600` construido a partir de una lista permitida cerrada, redacción de configuración con cierre seguro (*fail-closed*), depuración completa de registros, un `manifest.json` de integridad y una guarda final que rechaza la emisión si detecta cualquier secreto o PII con forma catalogada sin redactar.

## Arquitectura y requisitos previos

Olivares AI separa los diagnósticos en vivo en el host de los archivos compartibles de diagnóstico:

| Flujo | Comando o punto de conexión | Tratamiento de secretos | Salida |
|---|---|---|---|
| Diagnóstico del host | `olivares doctor` (añada `-o json` para automatización) | Nunca lee valores del archivo env ni URLs de hook PEP en la salida | Informe estructurado (`olivares.ai/doctor/v1`) con código de salida `0`, `1` o `2` |
| Sondas en vivo | `GET /healthz`, `GET /livez`, `GET /readyz`, `GET /status`, `olivares status` | Solo estado de actividad, disponibilidad y resumen público sin autenticación | HTTP `200` / `503` y carga útil JSON de estado |
| Paquete de soporte CLI | `olivares support bundle` | Lista permitida cerrada, `config/effective.txt` con cierre seguro, redactor canónico, inventario de secretos con sellador nulo, guarda final (sin `--no-redact`) | `.tar.gz` `0600` (`olivares.support.bundle.v1`) con resúmenes SHA-256 en `manifest.json` |
| Paquete de soporte API | `POST /v1/console/support-bundle` | Solo datos en proceso (sin `journalctl` ni HTTP loopback); requiere autenticación reforzada (*step-up*) y registra un evento de auditoría | `.tar.gz` `0600` transmitido con la cabecera `X-Olivares-Manifest-SHA256` |

**Requisitos previos:**

- CLI `olivares` instalada en el host de destino (use `sudo` en instalaciones de sistema empaquetadas para que `doctor` y `support bundle` puedan leer `/var/lib/olivares` y `/etc/olivares/olivares.env`).
- Para comprobaciones TLS en vivo frente a un certificado autofirmado de primer arranque, el archivo CA (`/var/lib/olivares/tls.crt`) o el pin SPKI de hoja (`pin_sha256` impreso en el primer arranque).
- `tar` y `jq` para inspeccionar el archivo generado antes de compartirlo.

## Paso 1: Ejecutar `olivares doctor` según la forma de instalación

`olivares doctor` clasifica el host automáticamente a partir del sistema de archivos (`install_shape` en el informe):

- `service`: instalación empaquetada o gestionada por servicio con manifiesto de propiedad y/o unidad systemd, OpenRC o launchd.
- `local`: directorio de datos de `quickstart` o `serve` sin unidad de servicio (las comprobaciones de servicio informan `not_applicable`).
- `client`: estación solo con CLI sin directorio de datos local y con un contexto guardado de `olivares login` (comprueba `build-and-anchors`, `/livez` remoto, `/v1/auth/whoami` y coincidencia de versión en `/v1/server-info`).

Ejecute una comprobación completa en un host Linux empaquetado:

```bash
sudo olivares doctor --mode system --data-dir /var/lib/olivares
```

Para automatización o adjuntos en tickets, genere JSON estructurado (`olivares.ai/doctor/v1`):

```bash
sudo olivares doctor --mode system --data-dir /var/lib/olivares -o json
```

Incluya verificación estricta local de la cadena de auditoría para un inquilino y comprobación del canal firmado de actualizaciones:

```bash
sudo olivares doctor \
  --mode system \
  --data-dir /var/lib/olivares \
  --audit-tenant t_abc123 \
  --check-updates
```

Si `olivares serve` se conecta a PostgreSQL mediante `--dsn` en lugar de un almacén registrado en el directorio de datos, pase las mismas banderas `--engine` y `--dsn` (o referencias `file:` / `env:`) para que `secret-store-key` pueda verificar el almacén:

```bash
sudo olivares doctor \
  --mode system \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn env:OLIVARES_DSN
```

### Interpretar los códigos de salida de `olivares doctor`

| Código de salida | Significado | Acción siguiente |
|---|---|---|
| `0` | Saludable: todas las comprobaciones obligatorias pasaron | No se requiere remediación en el host |
| `1` | Defecto medido: falló una o más comprobaciones obligatorias | Siga la cadena `remediation` impresa para cada comprobación fallida |
| `2` | Indeterminado: una comprobación obligatoria no pudo medirse (por ejemplo, `/var/lib/olivares` ilegible sin privilegios de root) | Vuelva a ejecutar con `sudo olivares doctor` o añada `--engine`/`--dsn` |

### Comprobar si este servidor instala las releases por sí mismo

La comprobación `automatic-updates`, y `automatic_updates` en la salida JSON, dicen si este servidor instala por sí
mismo las releases de Olivares AI:

| `answer` | Significado |
|---|---|
| `yes` | Se leyeron todas las condiciones y se cumplen. `tool` dice qué instala las releases y `next_run` cuándo se ejecuta la próxima vez. El servicio se reinicia cuando instala una |
| `no` | `reason` dice qué deja fuera las releases y `command` lo cambia en este sistema |
| `unknown` | `reason` dice qué no se pudo leer |

Para ello, `doctor` lee archivos y temporizadores locales. No consulta nada por la red y no cambia nada. Un «no» es una
elección válida, así que ninguna respuesta cambia el código de salida. `GET /v1/console/health-summary` incluye el mismo
campo. Donde SELinux confina el motor, este no puede consultar rpm y responde `unknown`: ejecute `sudo olivares doctor`
en ese servidor. Para activarlas, consulte [Actualizaciones automáticas](/es/how-to/install-from-packages/#actualizaciones-automáticas).

## Paso 2: Verificar sondas en vivo de salud, disponibilidad y estado

Antes de recopilar un paquete, confirme si el proceso del motor está vivo, listo para escrituras y respondiendo estado:

```bash
# Sonda de actividad (el proceso está en ejecución)
sudo curl --cacert /var/lib/olivares/tls.crt -sS -w '\nHTTP %{http_code}\n' \
  https://127.0.0.1:8443/livez

# Sonda de disponibilidad (200 cuando el almacén responde, el nodo es escritor activo y el estado de configuración es válido; 503 en caso contrario)
sudo curl --cacert /var/lib/olivares/tls.crt -sS -w '\nHTTP %{http_code}\n' \
  https://127.0.0.1:8443/readyz

# Comprobación de estado CLI usando el certificado CA del motor (o --pin-sha256 <pin_sha256>)
olivares status \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt
```

Si `/livez` devuelve `200` pero `/readyz` devuelve `503`, el proceso está activo pero el almacén no es alcanzable, el nodo está en modo réplica en espera (*standby*) o el estado de primer arranque está bloqueado o ilegible (`setup_token_unreadable`).

## Paso 3: Generar un paquete de soporte redactado

`olivares support bundle` recopila únicamente entradas de una lista permitida cerrada: `config/effective.txt`, `status/status.json`, `logs/engine.log`, `manifests/schema.json`, `manifests/dr-*.json`, `verify/report-*.json`, `secrets/inventory.txt` y `manifest.json`. Las claves privadas (`*-signing.key`, `secret-store.key`, claves privadas TLS) y los blobs arbitrarios del directorio de datos no tienen ninguna vía de entrada al archivo.

### Paquete en línea con registros de systemd journald

```bash
sudo olivares support bundle \
  --out /var/tmp/olivares-support.tar.gz \
  --data-dir /var/lib/olivares \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt \
  --config /etc/olivares/olivares.env \
  --journal \
  --since "24 hours ago"
```

Con `--journal`, el comando ejecuta `journalctl -u olivares -u run-*.scope --since "<since>" --no-pager -o short-iso` (con tope de 32 MiB) y aplica el redactor canónico de texto completo para capturar también bloques PEM multilínea.

### Paquete sin conexión cuando el motor está detenido

Use `--offline` para omitir `GET /status` y seleccione solo las secciones necesarias (`config`, `status`, `logs`, `manifests`, `verify`, `secrets`):

```bash
sudo olivares support bundle \
  --offline \
  --data-dir /var/lib/olivares \
  --config /etc/olivares/olivares.env \
  --journal \
  --since "6 hours ago" \
  --include config,logs,manifests,secrets \
  --out /var/tmp/olivares-support-offline.tar.gz
```

### Adjuntar manifiestos DR e informes de verificación de auditoría

Incluya manifiestos no secretos de paquetes de recuperación ante desastres (`--dr-bundle`) e informes JSON de verificación redactados (`--verify-report`):

```bash
olivares audit verify --tenant t_abc123 --pubkey "<base64-ed25519-pubkey>" -o json \
  > /var/tmp/audit-verify.json

sudo olivares support bundle \
  --out /var/tmp/olivares-support-audit.tar.gz \
  --data-dir /var/lib/olivares \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt \
  --journal \
  --since "24 hours ago" \
  --dr-bundle /backups/latest.drbundle \
  --verify-report /var/tmp/audit-verify.json
```

### Generar un paquete desde la API HTTP de la consola

Los administradores que hayan completado la autenticación reforzada (*step-up*) pueden descargar un paquete redactado directamente desde `POST /v1/console/support-bundle`. El controlador ensambla el archivo estrictamente con datos en proceso (configuración efectiva, estado en vivo, búfer circular de registros en memoria, nota de manifiesto de esquema y metadatos de secretos, sin invocar `journalctl` ni HTTP loopback), escribe una entrada en el ledger de auditoría y devuelve el resumen del manifiesto en la cabecera `X-Olivares-Manifest-SHA256`.

## Paso 4: Verificar redacción e integridad del manifiesto antes de compartir

Inspeccione siempre el listado del archivo y `manifest.json` antes de adjuntar un paquete a un ticket externo:

```bash
# 1. Confirmar modo 0600 y que solo existen entradas permitidas (cero archivos *.key)
ls -l /var/tmp/olivares-support.tar.gz
tar tzf /var/tmp/olivares-support.tar.gz

# 2. Inspeccionar conteos de redacción, resúmenes SHA-256 por sección y aviso de seguridad
tar xzf /var/tmp/olivares-support.tar.gz -O manifest.json \
  | jq '{tool_version, olivares_version, created_at, redaction_summary, notice, sections}'

# 3. Comprobar config/effective.txt para verificar que solo figuran claves públicas y referencias literales
tar xzf /var/tmp/olivares-support.tar.gz -O config/effective.txt
```

Confirme que `manifest.json` indica `"tool_version": "olivares.support.bundle.v1"` e incluye el aviso de que las referencias `file:`, `env:` y `store:` se registraron literalmente sin resolverse y las claves de firma y sellado se excluyeron.

## Resolución de problemas

| Síntoma | Diagnóstico | Solución |
|---|---|---|
| `olivares doctor` sale con código `2` e informa `root-checks: unknown` | Se ejecutó como usuario sin privilegios sobre una instalación de sistema empaquetada | Vuelva a ejecutar con `sudo olivares doctor --mode system --data-dir /var/lib/olivares` |
| `olivares doctor` falla en `secret-store-key` | `OLIVARES_SECRET_STORE_KEY` o `secret-store.key` no coincide con el almacén, o queda `secret-store-next.key` de una rotación interrumpida | Restaure la clave coincidente o complete `olivares keys rotate-store`; en instalaciones PostgreSQL con `--dsn`, pase `--engine postgres --dsn ...` a `doctor` |
| `olivares support bundle` falla con `refusing to emit <path>: unredacted secret/PII detected` | La guarda final con cierre seguro detectó un secreto o PII catalogado aún presente en un canal | No intente eludir la redacción; inspeccione el canal indicado, elimine o limpie la línea expuesta y regenere el paquete |
| Error de verificación TLS en `support bundle` o `status` en línea | El certificado autofirmado de primer arranque no está en el almacén de confianza del sistema | Pase `--ca-cert /var/lib/olivares/tls.crt` o `--pin-sha256 <pin_sha256>` (evite `--insecure` en producción) |
| Falta `logs/engine.log` en el archivo | No se pasó ni `--logs` ni `--journal` a `olivares support bundle` | Vuelva a ejecutar con `--journal --since "24 hours ago"` (en systemd) o `--logs /ruta/a/engine.log` |

## Notas de seguridad y gobernanza

- **Redacción de configuración con cierre seguro:** En `config/effective.txt` se conservan los nombres de clave, pero los valores solo se muestran literalmente si la clave figura en la lista permitida de ajustes públicos (sin secretos catalogados ni credenciales en URL) o si el valor es una referencia exacta `file:`, `env:` o `store:`. Las claves desconocidas, DSNs, credenciales y `OLIVARES_EXTRA_ARGS` se sustituyen estructuralmente por `[REDACTED]`.
- **Valores secretos inaccesibles:** `secrets/inventory.txt` enumera solo metadatos (nombre, pista, descripción, fecha de actualización) abriendo el almacén de secretos con un sellador nulo para que `Resolve`/`Get` sea inalcanzable.
- **Revisión humana de canales de texto libre:** La redacción en registros, estado e informes de verificación se basa en formas catalogadas (claves API, JWT, tokens bearer, bloques PEM, tarjetas de crédito, correos, IPs y secretos `clave=valor`). Una cadena opaca sin estructura o PII fuera de catálogo en una línea de registro o descripción de secreto podría no coincidir con una regla; nunca pegue secretos en descripciones o registros y revise visualmente el archivo antes de compartirlo externamente.

## Preguntas frecuentes (FAQ)

### ¿Existe una bandera `--no-redact` para paquetes internos de ingeniería?

No. La redacción y la guarda final con cierre seguro son incondicionales tanto en `olivares support bundle` como en `POST /v1/console/support-bundle`.

### ¿Por qué `config/effective.txt` sigue mostrando `file:/etc/olivares/db.pass` o `store:smtp-pass`?

Las referencias canónicas de secretos (`file:`, `env:`, `store:`) se registran literalmente sin resolverse nunca, para que el equipo de soporte pueda ver qué localizador está configurado mientras el valor secreto subyacente permanece intacto.

### ¿Cuándo debo usar `olivares doctor` frente a `olivares support bundle`?

Ejecute `olivares doctor` primero para diagnóstico inmediato de solo lectura en el host y puertas automáticas de salud (códigos `0`, `1`, `2`). Ejecute `olivares support bundle` cuando necesite una instantánea `.tar.gz` portátil, con hashes de integridad y redactada para entregar a respuesta ante incidentes o soporte técnico.
