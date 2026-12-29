---
title: "Gestionar claves API de cuentas de servicio, alcances y rotación superpuesta de doble clave"
description: >-
  Emite tokens de API vinculados a un tenant (olvk_) con privilegio mínimo,
  aplica techos de rol y confinamiento de workspace, ejecuta rotación sin tiempo
  de inactividad con doble clave activa y verifica la revocación en cascada en
  la auditoría.
---

Las cargas de trabajo no interactivas, pipelines de CI, colectores de telemetría y herramientas internas de gobernanza, se autentican en Olivares AI mediante tokens de API opacos con el prefijo **`olvk_`** (distintos de los tokens de sesión interactivos **`olvs_`**). El motor almacena únicamente un selector y un hash criptográfico, muestra el secreto **una sola vez** al emitirlo o rotarlo, y aplica en el servidor el aislamiento por tenant, los techos de rol y la revocación inmediata. Para rotar credenciales en servicios distribuidos con claves superpuestas, emite un token de reemplazo solapado, despliégalo en los consumidores, verifica la migración del tráfico mediante `last_used_at` y revoca después el token anterior; reserva el comando de un solo paso `olivares tokens rotate` para cortes inmediatos o respuesta ante compromisos.

## Requisitos previos

- Un servidor Olivares AI accesible por HTTPS y un contexto configurado de la CLI `olivares` (o un SDK de primera parte).
- Una credencial de operador con **`token:read`** (para listar tokens) y **`token:write`** (para emitir, rotar o revocar tokens) en el tenant objetivo, o una credencial de **superadmin** para tokens entre tenants.
- Un gestor de secretos o una ruta de archivo con permisos restringidos (`0600`) para guardar los secretos de un solo uso sin exponerlos en el historial del shell ni en argumentos de proceso.

## Tipos de token, alcances y controles deny-closed

| Propiedad | Token de API vinculado a tenant (recomendado) | Token de API superadmin sin vincular |
|---|---|---|
| Comando CLI | `olivares tokens issue --name <label> --tenant <id> --role <role>` | `olivares tokens issue --name <label> --superadmin` |
| Endpoint REST | `POST /v1/tokens` con `{"name", "tenant", "role"}` | `POST /v1/tokens` con `{"name", "superadmin": true}` |
| Alcance | Un único tenant no de sistema (`bound_tenant_id`) | Entre tenants (excluyente con `--tenant` y `--role`) |
| Roles permitidos | `viewer`, `member` (Olivares AI Business), `editor`, `admin`, `owner` | Superadmin completo del sistema |
| Quién puede emitirlo | Quien posea `token:write` en ese tenant (sujeto a techo de rol) | Solo un superadmin sin confinamiento |
| Almacenamiento del secreto | Selector + hash en el servidor; texto plano mostrado una sola vez | Selector + hash en el servidor; texto plano mostrado una sola vez |

El motor aplica cuatro reglas deny-closed en cada operación sobre tokens:

1. **Techo de rol**: No puedes emitir un token con un rol superior al que tú mismo tienes en el tenant objetivo. El techo también rige después: en cada solicitud, el token actúa con el rol con el que se emitió o con el que tú tienes en ese momento, el que sea inferior.
2. **Confinamiento de workspace**: Un principal confinado a un workspace no puede emitir un token de API vinculado a un tenant, ya que los tokens de API tienen alcance de todo el tenant y no transportan confinamiento de workspace.
3. **Prevención de oráculos entre tenants**: Intentar rotar o revocar un token fuera de tu autoridad devuelve `404 Not Found` en lugar de `403 Forbidden`, impidiendo descubrir si un ID de token existe en otro tenant.
4. **Identidad dedicada por carga de trabajo**: Emite un token por servicio o colector en lugar de compartir una misma credencial entre grupos de agentes; las credenciales compartidas degradan la atribución y amplían el impacto de una revocación.

Cuando se aplica el [step-up administrativo](/es/how-to/configure-hardware-passkeys-and-step-up-assurance/), una persona con sesión iniciada lo completa antes de emitir o rotar un token que puede administrar (`admin`, `owner` o superadmin). A un token de API que emite o rota otro token dentro de su propio techo de rol no se le pide.

## Paso 1: Emitir un token de API de privilegio mínimo

Elige el rol mínimo que requiera el servicio (`viewer` para informes de solo lectura, `editor` para actualizar configuraciones, `admin` para administración del tenant). Genera salida JSON en stdout para que la advertencia de un solo uso en stderr no contamine la captura automatizada del secreto:

```bash
olivares tokens issue \
  --name "ci-compliance-export-2026q4" \
  --tenant "<tenant-id>" \
  --role viewer \
  -o json > /run/secrets/olivares-token-response.json
chmod 0600 /run/secrets/olivares-token-response.json
```

Extrae el secreto hacia tu gestor de secretos o un archivo de token `0600` y elimina después la respuesta JSON temporal. Al autenticar la CLI con un token, pásalo por archivo o stdin - nunca con `--token` en argv:

```bash
jq -r .token /run/secrets/olivares-token-response.json | \
  olivares auth login --server https://olivares.example:8443 --tenant "<tenant-id>" --token-file -
```

En servicios desatendidos y scripts, define `OLIVARES_SERVER_URL`, `OLIVARES_TENANT` y `--token-file` (o `OLIVARES_TOKEN` inyectado desde el gestor de secretos).

## Paso 2: Ejecutar una rotación superpuesta de doble clave (solapamiento activo dual)

La operación en un solo paso `POST /v1/tokens/{id}/rotate` crea el reemplazo y revoca el token anterior en una misma transacción, lo que interrumpe de inmediato cualquier réplica que todavía utilice el secreto anterior. Para rotar con claves superpuestas en servicios con múltiples instancias o trabajos de CI programados, usa un corte solapado de dos tokens:

1. **Inspecciona el token activo** y anota su `id`, `bound_tenant_id` y `role`:

   ```bash
   olivares tokens ls --tenant "<tenant-id>" -o json
   ```

2. **Emite un segundo token solapado** con el mismo tenant, el mismo rol y una etiqueta de generación distinta:

   ```bash
   olivares tokens issue \
     --name "ci-compliance-export-2026q4-v2" \
     --tenant "<tenant-id>" \
     --role viewer \
     -o json
   ```

3. **Despliega el nuevo secreto** en tu gestor de secretos y reinicia o recarga progresivamente todos los consumidores (runners de CI, cargas de Kubernetes, herramientas internas).
4. **Verifica el corte antes de revocar**: Comprueba `GET /v1/auth/whoami` con el nuevo token y confirma en `olivares tokens ls --tenant "<tenant-id>" -o json` que `last_used_at` avanza en el nuevo ID de token mientras permanece sin cambios en el anterior durante al menos un ciclo completo de sondeo o ejecución.
5. **Revoca el token anterior** cuando no quede ningún cliente utilizándolo:

   ```bash
   olivares tokens revoke "<old-token-id>" --yes
   ```

Revocar un token padre se propaga de forma recursiva a todos los tokens delegados intercambiados a partir de él (cadena RFC 8693 (Olivares AI Enterprise contract) por `parent_token_id`), cerrando de inmediato todo el subárbol de delegación.

## Paso 3: Rotación de emergencia en un solo paso

Cuando un secreto se ha expuesto o lo utiliza un único script síncrono que requiere invalidación inmediata, ejecuta `olivares tokens rotate`:

```bash
olivares tokens rotate "<token-id>" -o json
```

El motor emite un reemplazo con el mismo `name`, `bound_tenant_id`, `role` y `expires_at`, revoca el token anterior (y su subárbol delegado) en la misma transacción y devuelve `{"token", "id", "name", "revoked_id"}`.

:::caution[Gestión de errores de transporte durante la rotación]
Si un error de red o tiempo de espera interrumpe `olivares tokens rotate`, la CLI consulta automáticamente `GET /v1/tokens?include_revoked=true` para informar si el token anterior sigue activo o ya fue revocado. Si el token anterior quedó revocado y el nuevo secreto se perdió en tránsito, revoca el reemplazo huérfano que aparece en `olivares tokens ls` y emite uno nuevo con `olivares tokens issue`.
:::

## Paso 4: Verificar los eventos del ciclo de vida en la auditoría

Cada emisión y revocación de token registra un evento inmutable de auditoría sobre el recurso `core.api_token`:

| Acción del ciclo de vida | Endpoint HTTP | Acción de auditoría | Verificación esperada |
|---|---|---|---|
| Listar tokens activos | `GET /v1/tokens` | - | Devuelve solo metadatos (`id`, `name`, `bound_tenant_id`, `role`, `last_used_at`, `created_at`); nunca secreto ni hash |
| Listar incluidos los revocados | `GET /v1/tokens?include_revoked=true` | - | Confirma `revoked: true` en los tokens retirados |
| Emitir token | `POST /v1/tokens` | `token.issue` | La entrada de auditoría registra actor, ID objetivo de `core.api_token` y marca temporal |
| Rotar token | `POST /v1/tokens/{id}/rotate` | `token.issue` + `token.revoke` | Nuevo token emitido y token anterior (más hijos delegados) revocado |
| Revocar token | `DELETE /v1/tokens/{id}` | `token.revoke` | Devuelve `204 No Content`; las llamadas posteriores con el secreto anterior fallan con `401` |

Consulta los eventos recientes mediante la API REST o el SDK (`get_v1_audit()` / `getV1Audit()`) y comprueba que el token retirado quede rechazado de inmediato:

```bash
olivares tokens ls --tenant "<tenant-id>" --include-revoked
```

## Observación frente a aplicación deny-closed

Listar tokens (`GET /v1/tokens`) y consultar registros de auditoría (`GET /v1/audit`) son lecturas de **observación fuera de banda**. La autenticación, la autorización (`token:read` / `token:write`), el techo de rol, el rechazo por confinamiento de workspace y la revocación de tokens operan en modo **deny-closed**: las credenciales revocadas o fuera de alcance se rechazan de inmediato, y los hooks de aplicación respaldados por el motor deniegan el acceso si el motor no es accesible.

## Resolución de problemas

| Síntoma | Causa | Solución |
|---|---|---|
| Secreto del token de API perdido | El motor solo guarda selector y hash; los secretos nunca se pueden recuperar | Emite un nuevo token (`olivares tokens issue`), despliégalo y revoca el ID del token perdido |
| `403 Forbidden` en `tokens issue` | El llamante carece de `token:write`, el rol solicitado supera su techo de rol o está confinado a un workspace | Solicita la emisión desde un `admin`/`owner` del tenant sin confinamiento con rol igual o superior al objetivo |
| `403 step_up_required` en `tokens issue` o `tokens rotate` | El token puede administrar y tu sesión no ha completado el step-up administrativo | Completa el step-up en la consola y crea allí el token, o solicita un rol inferior |
| `403 Forbidden` en llamadas que un token hacía antes | Se rebajó el rol de la persona que emitió el token, y el token no actúa con más que el rol de esa persona | Emite un token nuevo desde una cuenta que tenga el rol que la carga necesita, despliégalo y revoca el anterior |
| `401 Unauthorized` en llamadas que un token hacía antes | La persona que emitió el token ya no tiene un rol en el tenant, o pasó de `viewer` a `member` (Olivares AI Business) o al revés: ninguno de estos dos roles incluye al otro | Emite un token nuevo desde una cuenta que tenga el rol que la carga necesita, despliégalo y revoca el anterior |
| `404 Not Found` en `tokens rotate` o `tokens revoke` | El ID de token no existe o pertenece a un tenant fuera de la autoridad del llamante | Comprueba el ID de token y el contexto de tenant activo con `olivares tokens ls --include-revoked` |
| `400 Bad Request` (`cannot rotate a revoked token`) | Intento de rotar un ID de token ya revocado | Emite en su lugar un nuevo token con `olivares tokens issue` |
| Error de uso al combinar `--superadmin` con `--tenant` o `--role` | Los tokens superadmin son entre tenants y no están vinculados | Omite `--tenant` y `--role` con `--superadmin`, u omite `--superadmin` para un token vinculado a tenant |
| Las cargas fallan con `401` durante la rotación | Se utilizó `tokens rotate` de un paso antes de desplegar el nuevo secreto | Usa el procedimiento de solapamiento activo dual del Paso 2 en servicios con múltiples instancias |

## Lista de verificación operativa

- [ ] Asignar un token `olvk_` dedicado y vinculado a tenant por cada servicio o pipeline con el rol mínimo necesario (`viewer`, `member` (Olivares AI Business), `editor`, `admin` u `owner`).
- [ ] Evitar tokens `--superadmin` en automatizaciones rutinarias; reservarlos para acceso de emergencia o aprovisionamiento de plataforma.
- [ ] Guardar los secretos en un gestor de secretos o archivos `0600` y autenticar scripts con `--token-file` o `OLIVARES_TOKEN`, nunca en argv.
- [ ] Aplicar rotación solapada de doble clave (`issue` → despliegue → verificar `last_used_at` → `revoke`) en servicios con claves superpuestas.
- [ ] Confirmar los registros `token.issue` y `token.revoke` en `/v1/audit` tras cada rotación o baja de servicio.
- [ ] Revisar periódicamente `olivares tokens ls --include-revoked` para revocar tokens inactivos según `last_used_at`.

## Relacionado

- [Usa los SDK de cliente (Go, Java, Python, TypeScript)](/es/how-to/use-the-client-sdks/)
- [Endurecimiento de seguridad](/es/how-to/security-hardening/)
- [Referencia de la API REST](/reference/api/)
