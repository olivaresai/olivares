---
title: "Hooks y enforcement de Claude Code (el PEP)"
description: >-
  Una lista corta de reglas con las que el conector de Claude Code responde por sí mismo: rechazar
  una llamada a una herramienta o preguntar a la persona que usa Claude Code.
sidebar:
  order: 5
---

Esta página es para un Claude Code que una persona inicia fuera de Olivares AI. El conector `claude`
puede responder a sus hooks con una lista corta de reglas. Todas las ediciones lo incluyen.

Hay una segunda forma, el hook `olivares claude-hook`:

| | El conector (esta página) | El hook `olivares claude-hook` |
|---|---|---|
| Quién decide | Las reglas del conector, las mismas para todos. | El servidor, según la persona que usa Claude Code. |
| Qué necesita cada persona | El hook en la configuración de Claude Code. | Un token y dos variables. |
| Aprobaciones y kill switch | No los usa. | Los usa. |
| Si nada responde | La herramienta se ejecuta, salvo que el hook diga `"onFailure": "block"`. | La herramienta no se ejecuta. |

Para un equipo, elige la segunda forma. Los pasos están en
[Integrar Claude Code](/es/how-to/integrations/claude-code/). No combines las dos: el archivo que instala la
segunda desactiva los hooks que añaden las personas.

## Activarlo

1. Añade el conector `claude`, como en [Integrar Claude Code](/es/how-to/integrations/claude-code/).
2. Edita el conector y selecciona **Añadir ajuste**. El ajuste es `enforcement` y su valor son tus
   reglas:

   ```json
   {
     "rules": [
       { "tool": "Bash", "decision": "ask", "reason": "Los comandos de shell los decide una persona" },
       {
         "resource_kind": "file",
         "mode": "write",
         "decision": "deny",
         "reason": "Este ordenador solo lee"
       }
     ]
   }
   ```

3. Selecciona **Guardar conector**. Si las reglas no son correctas, el conector no se inicia y su
   **Estado** es **Con error**.
4. Añade el hook a `settings.json`, en la carpeta `~/.claude`, para una persona. Para todas las del
   ordenador, añádelo al archivo de configuración gestionada, que en Linux es
   `/etc/claude-code/managed-settings.json`.

   ```json
   {
     "hooks": {
       "PreToolUse": [
         {
           "hooks": [
             {
               "type": "http",
               "url": "http://127.0.0.1:4318/hooks",
               "timeout": 10,
               "onFailure": "block"
             }
           ]
         }
       ]
     }
   }
   ```

`onFailure` necesita Claude Code 2.1.295 o posterior. Sin él, la herramienta se ejecuta cuando el
conector no responde. Si el conector tiene un `auth_token`, el hook debe enviarlo. Consulta
[HTTP hook fields](https://code.claude.com/docs/en/hooks#http-hook-fields) en la documentación de
Claude Code.

Si configuras los conectores en el archivo de `OLIVARES_SOURCES_CONFIG`, escribe las reglas como una sola
cadena en `config.enforcement`.

## Las reglas

Decide la primera regla que coincide. Si no coincide ninguna, Claude Code sigue con sus propios permisos.

| Campo | Qué contiene |
|---|---|
| `tool` | El nombre de una herramienta, o su principio y `*`: `Bash`, `mcp__*`. |
| `resource_kind` | Qué toca la herramienta: `file`, `shell`, `http.url`, `web.search`, `mcp.tool` o `agent.task`. |
| `mode` | `read` o `write`. Solo lo tienen las herramientas de archivos y de web. |
| `decision` | `deny` o `ask`. Con `ask`, Claude Code pregunta a la persona que lo usa. |
| `reason` | El texto que muestra Claude Code. |

Un campo que omites en una regla coincide con todo. Solo `decision` es obligatorio.

## Qué ves en la consola

Un administrador abre la sesión en **Sesiones** y encuentra cada `deny` y cada `ask` en
**Comprobaciones**. La misma lista avisa cuando una sesión sigue llamando al hook pero lleva 2 minutos
sin enviar telemetría. Olivares AI Engineer también reúne estos hallazgos en **Seguridad**.

## Vigilar los archivos de configuración

Tres ajustes solo leen archivos del ordenador del servidor e informan de lo que encuentran:

| Conector | Ajuste | De qué informa |
|---|---|---|
| `managed-settings` | `config_path` | El archivo de configuración gestionada falta, no se puede leer o difiere de `expected_policy`. |
| `claude` | `managed_mcp_path` | Un servidor MCP está permitido solo por su nombre. |
| `claude` | `sandbox_path` | Los ajustes del sandbox dejan que un comando se ejecute fuera del sandbox. |

Los avisos aparecen en **Seguridad**, una página de Olivares AI Engineer. Olivares AI Community no tiene una
página para ellos. Olivares AI Engineer también comprueba y escribe el archivo de configuración gestionada
desde la consola, en **Política gestionada**.

<img class="light:sl-hidden" src="/console/claude-policy-dark.png" alt="Política gestionada: dos reglas de la política que faltan en el archivo de configuración de un equipo.">
<img class="dark:sl-hidden" src="/console/claude-policy-light.png" alt="Política gestionada: dos reglas de la política que faltan en el archivo de configuración de un equipo.">

## Límites

- Las reglas solo alcanzan a un Claude Code que tenga el hook en su configuración. Una persona puede
  quitarlo de su propio archivo, pero no del archivo de configuración gestionada.
- Una regla ve la llamada a la herramienta, no lo que hace un programa después de que Claude Code lo
  inicie. Para que un agente no salga de una carpeta, inicia la sesión en Olivares AI.
