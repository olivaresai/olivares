---
title: "Recopilar paquetes de soporte censurados de forma segura"
description: >-
  Genere un paquete de soporte censurado desde la CLI o la consola, verifique el
  resumen SHA-256 del manifiesto y las garantías de limpieza de secretos antes de
  compartir diagnósticos.
---

La generación y descarga de un paquete de soporte censurado (`olivares support bundle`
y `POST /v1/console/support-bundle`) está disponible en **todas las ediciones**:
**Olivares AI Community**, **Olivares AI Engineer** y **Olivares AI Business**.
**Olivares AI Engineer** añade la licencia comercial, el canal de lanzamientos
firmado y trazas, métricas y vistas de salud locales; **Olivares AI Business**
añade soporte por correo en horario laboral, exportación externa de auditoría y
cumplimiento a nivel de organización.

Un paquete de soporte es un archivo `tar.gz` cerrado y sujeto a lista de
permitidos con permisos `0600`. Nunca recorre directorios arbitrarios, nunca
copia archivos de claves ni blobs de base de datos, y nunca resuelve referencias
de secretos (`file:`, `env:` o `store:`).

## Qué recopila el paquete de soporte

Cada sección del archivo procede de una lista fija de diagnóstico permitida:

| Ruta en el archivo | Origen | Postura de censura |
|---|---|---|
| `manifest.json` | Generado al escribir | Incluye `tool_version`, `olivares_version`, `created_at`, `sha256` por sección, `redaction_summary` y `notice`. |
| `config/effective.txt` | Archivo de entorno (`--config`) o configuración efectiva activa | Las claves públicas no secretas se conservan; las claves desconocidas y credenciales en línea pasan a `[REDACTED]`; las referencias exactas `file:`, `env:` y `store:` permanecen literales. |
| `status/status.json` | `GET /status` | Se limpian patrones de texto libre y credenciales. |
| `logs/engine.log` | Archivo `--logs` y/o `journalctl` (`--journal`), o búfer de registros de la consola | Censurado línea por línea; límite de 32 MiB (los bytes más antiguos se truncan con cabecera). |
| `manifests/schema.json` | Recopilador de esquema compilado (CLI) | Inventario de esquema no secreto (nota de omisión en la capa API). |
| `manifests/dr-001.json` | Entradas `--dr-bundle` (CLI) | Solo el manifiesto no secreto del paquete DR, censurado antes de escribir. |
| `verify/doctor.json` | `olivares doctor` (CLI) | Informe de diagnóstico censurado. |
| `verify/report-001.json` | Entradas `--verify-report` (CLI) | JSON de `audit verify` o verificación de restauración aportado por el operador, censurado antes de escribir. |
| `secrets/inventory.txt` | Metadatos del almacén de secretos (solo `List`) | Lista `NAME`, `DESCRIPTION` y `UPDATED`; nunca incluye valores secretos ni huellas derivadas de valores. |

## Garantías integradas de limpieza de secretos

El generador de paquetes de soporte aplica cuatro reglas de cierre seguro antes
de escribir el archivo:

1. **Se rechaza el material de claves**: las entradas llamadas `secret-store.key`,
   `*-signing.key`, `*.key` o `*.pem`, así como los archivos dentro del
   directorio de datos, se rechazan antes de leerlos.
2. **Las referencias de secretos nunca se resuelven**: los localizadores `file:`,
   `env:` y `store:` permanecen como cadenas literales en `config/effective.txt`.
3. **Guardia final de contenido**: antes de sellar el archivo, cada sección pasa
   por una comprobación de contenido sensible. Si se detectan secretos sin
   censurar o datos personales, el comando aborta y elimina el archivo temporal.
4. **La recopilación de estado falla de forma cerrada**: si la petición en vivo
   `GET /status` falla (por ejemplo, por un certificado autofirmado no confiable
   en el primer arranque), la CLI aborta en lugar de emitir un paquete
   silenciosamente incompleto.

## Recopilar un paquete desde la CLI

En el host del servidor, ejecute `olivares support bundle`. Pase `--ca-cert` o
`--pin-sha256` para verificar un certificado TLS local, `--insecure` solo si ya
confía en un certificado autofirmado de ese host, o `--offline` para omitir la
llamada en vivo `GET /status`:

```bash
sudo olivares support bundle \
  --server https://127.0.0.1:8443 \
  --pin-sha256 <pin_sha256> \
  --journal \
  --since "24 hours ago" \
  --out /tmp/olivares-support.tar.gz
```

Para adjuntar manifiestos de paquetes DR y un informe de verificación de
auditoría existente trabajando sin conexión:

```bash
olivares audit verify -o json > /tmp/audit-verify.json
sudo olivares support bundle \
  --offline \
  --logs /var/log/olivares/engine.log \
  --dr-bundle /var/backups/olivares/olivares-dr-latest.drbundle \
  --verify-report /tmp/audit-verify.json \
  --out /tmp/olivares-support-offline.tar.gz
```

Use `--include` o `--exclude` con `config`, `status`, `logs`, `manifests`,
`verify` y `secrets` para acotar las secciones recopiladas. Cuando `--dsn` sea
una referencia `file:`, `env:` o `store:`, pase un DSN literal o
`--exclude secrets`, ya que el paquete de soporte nunca resuelve referencias de
secretos.

La CLI escribe el archivo de forma atómica con modo `0600` e imprime la ruta de
salida y el resumen del manifiesto:

```text
support bundle written to /tmp/olivares-support.tar.gz
manifest.json sha256:<64-hex-digest>
```

## Descargar un paquete desde la API de consola

Los administradores del sistema pueden generar y descargar un paquete desde el
motor en ejecución mediante `POST /v1/console/support-bundle`. El punto de
conexión requiere una sesión con elevación AAL3, registra un evento de
auditoría, establece `Cache-Control: no-store` y devuelve el resumen del
manifiesto en la cabecera `X-Olivares-Manifest-SHA256`:

```bash
curl -sS -D /tmp/bundle-headers.txt \
  -X POST "https://<host>:8443/v1/console/support-bundle" \
  -H "Authorization: Bearer <aal3-step-up-token>" \
  -o /tmp/olivares-support-console.tar.gz
```

## Verificar el resumen del manifiesto e inspeccionar antes de compartir

Antes de adjuntar un paquete de soporte a un ticket o informe de incidente,
verifique que `manifest.json` dentro del archivo coincida con el resumen impreso
al generarlo y revise el resumen de censura:

```bash
mkdir -p /tmp/inspect-bundle
tar -xzf /tmp/olivares-support.tar.gz -C /tmp/inspect-bundle
sha256sum /tmp/inspect-bundle/manifest.json
cat /tmp/inspect-bundle/manifest.json
```

Confirme estas comprobaciones antes de enviar el archivo:

1. La salida de `sha256sum` para `manifest.json` coincide con la línea
   `manifest.json sha256:...` de la CLI o con la cabecera
   `X-Olivares-Manifest-SHA256`.
2. `manifest.json` incluye `notice`:
   `secret references (file:/env:/store:) are recorded verbatim and were NOT resolved; signing/sealer keys are excluded`.
3. `redaction_summary.total_redactions` y `sections_scrubbed` reflejan la
   limpieza esperada, y la revisión de `config/effective.txt`, `logs/engine.log`
   y `secrets/inventory.txt` no muestra nombres de host sensibles, credenciales
   ni notas internas que deba retener.
4. Elimine el directorio temporal de extracción (`rm -rf /tmp/inspect-bundle`) al
   terminar la inspección.

Para diagnósticos guiados por síntomas antes de abrir un ticket, consulte
[Solución de problemas](/es/how-to/troubleshooting/) y
[Copia de seguridad y restauración](/es/how-to/backup-and-restore/).
