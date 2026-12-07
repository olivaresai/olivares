---
title: Integrar Claude Code
description: >-
  Incorpora Claude Code bajo el gobierno de Olivares AI: el conector, los managed settings,
  el hook PEP gobernado y lo que muestra la consola una vez en funcionamiento.
---

Esta integración incorpora Claude Code bajo el gobierno de Olivares AI sin convertir Olivares AI en un
proxy obligatorio. El conector `claude` recibe telemetría OTLP y eventos de hooks, correlaciona
sesiones y materializa accesos R/RW, costes y hallazgos. Cuando se necesita control preventivo,
el hook administrado `olivares claude-hook` consulta el PEP local de Olivares AI antes de cada uso
de herramienta. Ambos planos son independientes: recibir telemetría no implica estar imponiendo
política.

## Agregar Claude Code

### Requisitos previos

- Un binario de Olivares AI que incluya el conector de primera parte `claude`.
- El identificador UUID del tenant empresarial al que se atribuirán las observaciones.
- Claude Code instalado en los equipos que se van a gobernar. El receptor local no necesita una
  clave de la API de Anthropic.
- Conectividad local desde Claude Code al receptor de Olivares AI. Los valores predeterminados son
  `127.0.0.1:4317` para OTLP/gRPC y `127.0.0.1:4318` para OTLP/HTTP y hooks cooperativos.
- Una ruta temporal ejecutable para el servicio de Olivares AI. `claude` se ejecuta como plugin
  aislado; en sistemas con `/tmp` montado con `noexec`, configure `TMPDIR` en la unidad del
  servicio hacia un directorio dedicado, propiedad del usuario de Olivares AI.

No exponga los receptores OTLP o el endpoint cooperativo fuera de loopback. No autentican al
emisor y una máquina alcanzable podría fabricar telemetría. El PEP gobernado es otra superficie:
usa su propio socket local, autentica cada petición y registra la decisión.

1. Entre en **Administration** (`/console`) y abra la pestaña **Connectors**. El roster de
   conectores es global: se necesita una cuenta superadmin. Guardar, probar y recargar siguen
   la política de verificación adicional administrativa (`admin_step_up`, `none` por defecto).
2. Añada una fuente con tipo `claude`, un nombre operativo estable —por ejemplo,
   `claude-code-prod`—, el tenant correspondiente, modo `live`, intervalo `0` y estado habilitado.
   Un intervalo cero es correcto: este conector mantiene receptores, no realiza sondeos por lotes.
3. Guarde y ejecute **Reload**. La fila confirma nombre, tipo, modo y estado. El botón de prueba
   de la consola no está disponible para `claude` porque es un conector fuera de proceso; la
   validación ocurre al guardar y la prueba completa se hace con `olivares sources test`, que sí
   lanza el plugin.

<img class="light:sl-hidden" src="/console/guias-connectors-dark.png" alt="Configura quién entra y qué puede administrar: alta de usuarios, conexión de SSO y gestión de workspaces y grupos de agentes.">
<img class="dark:sl-hidden" src="/console/guias-connectors-light.png" alt="Configura quién entra y qué puede administrar: alta de usuarios, conexión de SSO y gestión de workspaces y grupos de agentes.">

## Configurar Claude Code

Hay dos configuraciones que conviene distribuir juntas: la fuente de observación y la política
administrada del agente.

### 1. Receptor y minimización de datos

La configuración segura inicial es la predeterminada:

| Ajuste de la fuente | Valor inicial | Efecto |
|---|---:|---|
| `enable_grpc` | `true` | Sirve OTLP/gRPC en `grpc_addr` (`127.0.0.1:4317`). |
| `enable_http` | `true` | Sirve OTLP/HTTP y el hook cooperativo en `http_addr` (`127.0.0.1:4318`). |
| `hook_path` | `/hooks` | Ruta del hook cooperativo dentro del receptor HTTP. |
| `content_capture` | vacío | Conserva estructura, no prompts, cuerpos de herramientas ni cuerpos de API. El razonamiento extendido siempre se redacta. |
| `enforcement` | vacío | Observa hooks; no devuelve decisiones preventivas desde esta fuente. |
| `allow_public_bind` | `false` | Rechaza el bind fuera de loopback. |

Si hay varios receptores OTLP en el mismo host, asigne a cada uno una dirección de loopback
distinta y use el mismo valor en el agente. Claude, Codex y Grok comparten `4318` como valor
predeterminado en algunas modalidades y no pueden reservar el mismo socket simultáneamente.

### 2. Managed settings y PEP gobernado

Genere el fichero de sistema de Claude Code con el propio binario de Olivares AI:

```sh
olivares agent managed-settings \
  --otel-endpoint http://127.0.0.1:4317 \
  --out /etc/claude-code/managed-settings.json
```

El generador instala `allowManagedHooksOnly: true`, un `PreToolUse` que ejecuta
`olivares claude-hook`, y el `PostToolUse` de redacción. También activa OTLP con protocolo
`grpc`; por eso el endpoint anterior usa el receptor `4317`, no el receptor HTTP `4318`.
El fichero vive en la capa administrada del sistema y no en el `HOME` de la sesión.

El servidor PEP se habilita al arrancar Olivares AI mediante un fichero indicado por
`OLIVARES_HOOK_PEP_CONFIG`. Esta es una política de ejemplo válida para un tenant:

```json
{
  "listen": "127.0.0.1:8447",
  "tenants": [
    {
      "tenant": "11111111-1111-4111-8111-111111111111",
      "require_firm_identity": true,
      "enforcement": "enforce",
      "policy": {
        "version": "claude-prod-v1",
        "default": "allow",
        "rules": [
          {
            "tool": "Bash",
            "decision": "ask",
            "reason": "Shell commands require human confirmation"
          }
        ]
      }
    }
  ]
}
```

Las sesiones lanzadas por Olivares AI reciben de forma efímera
`OLIVARES_HOOK_PEP_URL`, `OLIVARES_HOOK_PEP_TOKEN`, `OLIVARES_HOOK_PEP_TENANT` y la atribución
del agente. En un lanzamiento independiente, el operador debe suministrar esos valores por su
canal de secretos; no los escriba en `managed-settings.json`. Si el endpoint falta o no responde,
`olivares claude-hook` devuelve `deny`.

Para desplegar primero sin bloqueo, use el modo `observe` con un `observe_until` RFC3339 futuro.
Ese permiso es temporal; una fecha ausente, inválida o vencida resuelve a `enforce`. Las
invariantes de plataforma —identidad, tenant, kill switch, firewall y errores fail-closed— siguen
imponiéndose incluso durante la observación de reglas de negocio.

Una sesión a la que se sigue denegando se entrega a una persona. Cuando una ejecución acumula 3
denegaciones seguidas, o 20 en total, por política, firewall o reglas de plataforma, Olivares AI
interrumpe su turno si alguien la está observando y la detiene si no hay nadie. La ejecución pasa
entonces a `needs_person` con los últimos motivos, y se escribe en el ledger una entrada
`sessions.run.denial_budget`. Que una persona rechace una revisión no cuenta, y una llamada a
herramienta permitida reinicia el recuento de denegaciones seguidas. La entrada de una persona
inicia un presupuesto nuevo. Cambie los límites por tenant con `"denial_budget": {"consecutive": 3,
"total": 20}`; un campo omitido conserva su valor por defecto.

<img class="light:sl-hidden" src="/console/guias-config-step-up-dark.png" alt="Se requiere reautenticación reforzada: AAL3 (hardware, resistente al phishing)">
<img class="dark:sl-hidden" src="/console/guias-config-step-up-light.png" alt="Se requiere reautenticación reforzada: AAL3 (hardware, resistente al phishing)">

## Uso por CLI

Los fragmentos de salida siguientes se midieron con el binario construido desde este worktree el
30 de agosto de 2026. Se omiten los mensajes generales de arranque del motor.

### Registrar la fuente

En SQLite, detenga el motor antes de mutar el roster por CLI: es un perfil de escritor único. Con
PostgreSQL puede ejecutar la operación junto al motor. Para cambios en vivo sobre SQLite, use la
consola.

```sh
sudo -u olivares olivares sources set \
  --data-dir /var/lib/olivares \
  --name claude-code-prod \
  --kind claude \
  --tenant 11111111-1111-4111-8111-111111111111 \
  --poll-seconds 0 \
  --config mode=live \
  --actor platform-operator \
  --reason integration-guide-rollout
```

```text
created source "claude-code-prod" (kind "claude", tenant "11111111-1111-4111-8111-111111111111", enabled true)
  kind: - → claude
  tenant: - → 11111111-1111-4111-8111-111111111111
  poll_seconds: - → 0
  enabled: - → true
  config.mode: - → live
→ reload a running engine to apply: POST /v1/console/runtime/reload, or `kill -HUP <pid>` (it also applies at next boot)
```

`--actor` y `--reason` son obligatorios porque el cambio altera la procedencia de datos y queda
registrado en el ledger de auditoría.

### Validar y abrir el conector

```sh
sudo -u olivares olivares sources validate \
  --data-dir /var/lib/olivares \
  --name claude-code-prod

sudo -u olivares olivares sources test \
  --data-dir /var/lib/olivares \
  --name claude-code-prod \
  --timeout 20s
```

```text
source "claude-code-prod"
configuration: VALID (everything that can be decided without the network)
  ? not checked here: the "claude" connector runs out-of-process, so its connector identity is only known once the binary is launched (`olivares sources test` launches it)
configuration: VALID (everything that can be decided without the network)
  ? not checked here: the "claude" connector runs out-of-process, so its connector identity is only known once the binary is launched (`olivares sources test` launches it)
source "claude-code-prod" (claude): ANSWERED — the connector opened with this configuration and was closed again
NO SOURCE ROW WAS WRITTEN and nothing was wired into a running engine.
```

`validate` no abre sockets. `test` ejecuta `Open` y `Close`, pero no llama a `Gather`, no conecta
la fuente al motor y no demuestra que Claude Code ya esté enviando telemetría. Si el plugin falla
con `permission denied` aun teniendo bit de ejecución, revise si el `TMPDIR` del proceso está en
un volumen `noexec`.

### Comprobar el comportamiento fail-closed del hook

Con el endpoint deliberadamente sin configurar, el cliente produce una negativa en el formato
que Claude Code entiende:

```sh
printf '%s\n' '{"hook_event_name":"PreToolUse","tool_name":"Read","tool_input":{"file_path":"/repo/README.md"}}' | olivares claude-hook
```

```json
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"governed PEP endpoint not configured (deny-closed)"}}
```

Esta sonda comprueba el cliente local, no una decisión de política remota. En producción, pruebe
además una regla permitida, una regla denegada y una solicitud `ask` con identidad firme antes de
ampliar el despliegue.

## Panel de control

Una fuente añadida no crea datos históricos por sí sola. Después de recargar y recibir el primer
evento, el operador encuentra:

| Dónde | Qué se ve | Cómo interpretar el estado |
|---|---|---|
| **Administration > Connectors** (`/console`) | Nombre, tipo `claude`, modo, configuración no secreta y estado del roster; acciones de guardar y recargar. | “Guardado” prueba persistencia. No prueba que haya llegado un evento. |
| **Health > Connectors** (`/health`) | Salud del conector, mensaje operativo, tendencia y último sondeo/actividad conocidos. | Un receptor abierto puede estar sano aunque el agente todavía esté silencioso. |
| **Observability > Ingestion** (`/observability`) | Registros por fuente, tipos `edge`, `cost` y `finding`, señal, primer y último evento. | Son contadores globales del proceso desde el arranque; se reinician al reiniciar y no son una vista por tenant. |
| **Sessions** (`/sessions`) | Sesión, estado, acción, modelo, tokens, coste, última actividad y postura `enforced` u `observed`. | La postura resume la evidencia de eventos; no se deduce del mero alta del conector. |
| **Access map** (`/access-map`) | Aristas R/RW atribuidas desde herramientas, MCP y recursos observados. | Una arista observada describe actividad; no equivale a una autorización previa. |
| **Budgets** (`/stored-budgets`) | Consumo frente a cada límite de presupuesto guardado, calculado a partir de muestras de coste y tokens derivadas de la telemetría recibida. | Solo cubre lo exportado por la flota; no reconstruye llamadas que nunca emitieron OTLP. |
| **Security** (`/security`) | Brechas de telemetría, postura de sandbox/MCP y otros hallazgos emitidos. | Un hallazgo ausente no convierte una superficie no observada en conforme. |
| **Claude Policy** (`/claude-policy`) | Validación y vista previa de las superficies administradas de Claude Code; Olivares AI Business añade publicación, distribución, versiones y check-in. | La distribución y la verificación de drift son hechos distintos y se muestran por separado. |

<img class="light:sl-hidden" src="/console/sessions-dark.png" alt="Operación de agentes en vivo: qué hace cada sesión ahora mismo, sus tokens, coste y cadencia, actualizado por un flujo en directo.">
<img class="dark:sl-hidden" src="/console/sessions-light.png" alt="Operación de agentes en vivo: qué hace cada sesión ahora mismo, sus tokens, coste y cadencia, actualizado por un flujo en directo.">
<img class="light:sl-hidden" src="/console/security-dark.png" alt="Hallazgos de guardrail, la postura de enforcement, la cola de anomalías y el forense de incidentes con evidencias cuya manipulación puede detectarse. El plano es detective por defecto. Registra, no bloquea por su cuenta salvo que el enforcement esté habilitado y gobernado.">
<img class="dark:sl-hidden" src="/console/security-light.png" alt="Hallazgos de guardrail, la postura de enforcement, la cola de anomalías y el forense de incidentes con evidencias cuya manipulación puede detectarse. El plano es detective por defecto. Registra, no bloquea por su cuenta salvo que el enforcement esté habilitado y gobernado.">

## Uso profesional

- **Despliegue gradual:** empiece con contenido estructural y reglas en modo observado con fecha
  de caducidad; revise falsos positivos, después promocione a `enforce` por tenant.
- **Administración de flota:** distribuya `/etc/claude-code/managed-settings.json` mediante RPM,
  imagen inmutable, Ansible, Salt o el gestor corporativo equivalente. Compruebe el fichero vivo
  con una segunda fuente de tipo `managed-settings` para detectar ausencia o drift.
- **Separación de funciones:** el equipo de plataforma mantiene receptores y disponibilidad; el
  equipo de seguridad versiona reglas; los propietarios del tenant revisan solicitudes `ask` y
  hallazgos. Todas las mutaciones privilegiadas quedan atribuidas.
- **Mínimo dato:** mantenga `content_capture` vacío salvo que exista una necesidad forense
  aprobada, con residencia y retención definidas. Para adopción y coste suelen bastar los datos
  estructurales.
- **Hosts endurecidos:** preserve loopback, un directorio temporal ejecutable mínimo para el
  plugin y permisos de solo lectura sobre la política. No relaje `noexec` globalmente para resolver
  el arranque del conector.

## Qué impone y qué solo observa

| Superficie | Resultado real |
|---|---|
| Telemetría OTLP y hook cooperativo del conector `claude` | **Observa.** El emisor coopera; el receptor loopback no autentica y una señal puede faltar o ser fabricada por un proceso local. |
| `enforcement` vacío en la fuente | **Observa.** Es el valor predeterminado y no bloquea herramientas. |
| `olivares claude-hook` + PEP + managed settings | **Impone** `allow`, `ask` o `deny` en eventos que Claude Code puede vetar, y registra la decisión. Un fallo del endpoint se niega cerrado. |
| `allowManagedHooksOnly` en la capa administrada | **Endurece la instalación** frente a hooks de usuario o proyecto que compitan con el PEP. |
| `PostToolUse` | **Observa y redacta después del acto.** No puede deshacer efectos que la herramienta ya produjo. |
| Acciones fuera del proceso/hook de Claude Code | **No quedan cubiertas por este wire.** Use controles del sistema operativo, auditoría nativa y políticas de red como respaldo. |

La comprobación operativa completa requiere cuatro pruebas diferentes: roster persistido,
conector abierto, evento visible en **Ingestion**, y una herramienta realmente bloqueada por el
PEP. Ninguna de ellas sustituye a las otras tres.
