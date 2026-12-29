---
title: Integrar Claude Code
description: >-
  Para un Claude Code que una persona inicia fuera de Olivares AI: registra en tu servidor lo
  que hace y haz que pregunte al servidor antes de cada llamada a una herramienta.
---

Una sesión que inicias en Olivares AI no necesita nada de esta página. Consulta
[Ejecutar Claude Code con Olivares AI](/es/how-to/run-claude-code-with-olivares/).

Esta página es para un Claude Code que una persona inicia en su propio terminal, en el ordenador
donde se ejecuta el servidor. Tiene dos partes. Cada una funciona sin la otra y todas las ediciones
incluyen las dos.

| Parte | Qué hace | Qué no hace |
|---|---|---|
| El conector `claude` | Registra cada sesión: las herramientas, los archivos leídos y escritos, los tokens y el coste. | No detiene nada. |
| El hook `olivares claude-hook` | Pregunta al servidor antes de cada llamada a una herramienta. Sin respuesta, la herramienta no se ejecuta. | No sigue a un programa que Claude Code ha iniciado. |

## Registrar lo que hace Claude Code

1. En la consola, abre **Personas > Administración > Conectores** y selecciona **Añadir conector**. Necesitas
   una cuenta que administre toda la instalación.
2. Elige el conector `claude`, escribe un nombre y elige tu organización en **Organización**. Deja el
   resto como está.
3. Selecciona **Guardar conector**. El conector se inicia sin reiniciar el servidor.
4. Cada persona añade esto a `settings.json` en `~/.claude`, dentro de su propia carpeta personal. Si
   el archivo ya tiene un bloque `env`, añade las líneas a ese bloque.

   ```json
   {
     "env": {
       "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
       "OTEL_METRICS_EXPORTER": "otlp",
       "OTEL_LOGS_EXPORTER": "otlp",
       "OTEL_EXPORTER_OTLP_PROTOCOL": "grpc",
       "OTEL_EXPORTER_OTLP_ENDPOINT": "http://127.0.0.1:4317"
     }
   }
   ```

5. Inicia Claude Code y dale una tarea. Un administrador ve la sesión en **Sesiones** como
   **Observada**.

El conector guarda nombres de herramientas, rutas, cantidades de tokens y costes. No guarda prompts,
salidas de herramientas ni contenidos de la API.

Solo escucha en este ordenador: `127.0.0.1:4317` para gRPC y `127.0.0.1:4318` para HTTP. Dos casos
necesitan más ajustes, que escribes con **Añadir ajuste**:

- **También usas el conector de Codex o el de Grok.** También pueden usar el puerto 4318. Da a cada
  conector su propia dirección: `http_addr` en este, `otlp_http_addr` en esos dos.
- **Claude Code se ejecuta en otros ordenadores.** Pon en `grpc_addr` una dirección de este servidor,
  en `allow_public_bind` el valor `true` y en `auth_token` un secreto. Cada Claude Code envía el secreto
  en `OTEL_EXPORTER_OTLP_HEADERS`. El receptor no cifra los datos, así que pon delante una VPN o un
  proxy con TLS.

## Preguntar al servidor antes de cada llamada a una herramienta

Estos pasos son para los paquetes de Linux. Ejecuta los comandos en el servidor, con la sesión
iniciada como administrador mediante `olivares login`.

1. Escribe las reglas en `/etc/olivares/claude-rules.json`. El ID de tu organización está en la línea
   `TENANT` de `olivares auth status`. Este ejemplo rechaza las páginas web y permite lo demás:

   ```json
   {
     "listen": "127.0.0.1:8447",
     "tenants": [
       {
         "tenant": "<id-de-la-organización>",
         "require_firm_identity": true,
         "policy": {
           "version": "1",
           "default": "allow",
           "rules": [
             {
               "tool": "WebFetch",
               "decision": "deny",
               "reason": "Aquí no se permiten páginas web"
             }
           ]
         }
       }
     ]
   }
   ```

2. Indica el archivo al servidor y reinícialo. Si el archivo falta o no es correcto, el servidor no se
   inicia y `journalctl -u olivares` dice por qué.

   ```sh
   echo 'OLIVARES_HOOK_PEP_CONFIG=/etc/olivares/claude-rules.json' | sudo tee -a /etc/olivares/olivares.env
   sudo systemctl restart olivares
   ```

3. Crea un token para cada persona. El comando lo muestra una sola vez.

   ```sh
   olivares tokens issue --name claude-code-ana
   ```

4. La persona guarda el token en un archivo que solo ella puede leer y define dos variables antes de
   iniciar Claude Code:

   ```sh
   export OLIVARES_HOOK_PEP_URL=http://127.0.0.1:8447
   export OLIVARES_HOOK_PEP_TOKEN="$(cat ~/.config/olivares/claude-code.token)"
   ```

5. Instala el hook para todas las personas de este ordenador. El comando sustituye el archivo, así que
   guarda antes tu propia versión si tienes una. Los dos límites de tiempo dejan margen para responder
   a las aprobaciones de las sesiones que se ejecutan en Olivares AI.

   ```sh
   sudo mkdir -p /etc/claude-code
   sudo olivares agent managed-settings \
     --pep-command 'olivares claude-hook --timeout 15m30s' --timeout 990 \
     --out /etc/claude-code/managed-settings.json
   ```

Desde ahora, todo Claude Code de este ordenador pregunta al servidor antes de cada llamada a una
herramienta. Nadie puede desactivarlo en su propia configuración. Los hooks que haya añadido una
persona o un proyecto dejan de ejecutarse, y un Claude Code sin las dos variables no ejecuta ninguna
herramienta.

Para probarlo, ejecuta esto en la shell de la persona:

```sh
printf '%s\n' '{"hook_event_name":"PreToolUse","tool_name":"WebFetch","tool_input":{"url":"https://example.com"}}' | olivares claude-hook
```

La respuesta contiene `"permissionDecision":"deny"` y el motivo de tu regla. Si el motivo es
`governed PEP endpoint not configured (deny-closed)`, las variables no están definidas.

### Las reglas

Decide la primera regla que coincide. Reinicia el servidor después de cada cambio en el archivo.

| Campo | Qué contiene |
|---|---|
| `tool` | El nombre de una herramienta, o su principio y `*`: `Bash`, `mcp__*`. |
| `resource_kind`, `mode` | Qué toca la herramienta (`file`, `shell`, `http.url`, `mcp.tool`) y si lee o escribe (`read`, `write`). |
| `subtree`, `paths` | La carpeta, o la lista de rutas, que abarca la regla. Ambas son absolutas. |
| `decision` | `allow`, `ask` o `deny`. |
| `reason` | El texto que leen el agente y la persona. |
| `default` | La decisión cuando no coincide ninguna regla. Si falta, la decisión es `deny`. |

- **También se aplican dentro de Olivares AI.** Las sesiones que Olivares AI inicia en esa organización
  siguen las mismas reglas. Una sesión que recibe 3 rechazos seguidos, o 20 en total, se detiene y
  espera a una persona. `denial_budget` cambia esos números.
- **`ask` espera a una persona.** En una sesión que inicia Olivares AI, la solicitud aparece en la
  sesión. Con un Claude Code iniciado fuera, Claude Code pregunta a la persona que lo usa, y la solicitud
  aparece también en **Reglas > Aprobaciones**.
- **Las rutas son estrictas.** Con una regla para rutas, una llamada cuya ruta el servidor no puede
  determinar pasa a ser `ask`. Un ejemplo es un comando de shell que construye su ruta.
- **Puedes probar antes las reglas.** Junto a `policy`, escribe `"enforcement": "observe"` y
  `"observe_until": "2027-01-31T00:00:00Z"`. Hasta esa fecha, el servidor registra lo que rechazaría y
  deja que se ejecute.
- **Kill switch.** Después de **Parar todos los agentes**, el servidor rechaza todas las llamadas a
  herramientas.

## Qué ves en la consola

El registro firmado contiene cada respuesta del servidor, y **Sesiones** muestra a los administradores
las sesiones registradas. Olivares AI Engineer añade el **Mapa de acceso**, los hallazgos en
**Seguridad** y el estado del conector en **Salud**. Olivares AI Business añade presupuestos e informes
de coste en **Coste y FinOps**.

<img class="light:sl-hidden" src="/overview/09-budgets-finops-dark.webp" alt="Coste y FinOps en Olivares AI Business: el gasto del mes, su evolución y en qué se ha ido.">
<img class="dark:sl-hidden" src="/overview/09-budgets-finops-light.webp" alt="Coste y FinOps en Olivares AI Business: el gasto del mes, su evolución y en qué se ha ido.">

## Límites

- El hook ve las llamadas a herramientas de Claude Code, no lo que hace un programa después de que
  Claude Code lo inicie. Para que un agente no salga de una carpeta, inicia la sesión en Olivares AI.
  Consulta
  [de qué depende el confinamiento de cada herramienta](/es/reference/supported-tools/#el-confinamiento-depende-de-la-conexión).
- El registro depende de la configuración de cada persona, que puede quitar el bloque. Otro programa
  del ordenador puede enviar datos falsos si no defines `auth_token`.
