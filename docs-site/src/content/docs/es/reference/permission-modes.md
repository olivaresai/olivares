---
title: Permisos de sesión
description: Los permisos con los que puede ejecutarse una sesión, qué entrega cada uno a Claude Code, Codex, OpenCode, Grok Build y Antigravity, y dónde una herramienta pregunta en su lugar.
---

Cada sesión se ejecuta con un permiso. Elígelo por su nombre en el formulario Nueva sesión, en
**Ajustes → Permisos** o con `olivares session start --permission <name>`. Los nombres son los
mismos en todas partes.

## El valor predeterminado

Una sesión se inicia con **Editar archivos y ejecutar comandos**: el agente lee, edita archivos y
ejecuta comandos en la carpeta de la sesión sin preguntar, y cualquier otra herramienta se rechaza.
Ningún valor predeterminado es nunca **Acceso total**. Acceso total se elige a propósito, para una
sola sesión, y solo lo hace quien administra sesiones.

## Un valor predeterminado para una carpeta

Una carpeta puede guardar el permiso con el que se inician sus sesiones. Abre la carpeta en
**Espacios de trabajo**, elige **Permiso predeterminado** y guarda. El formulario Nueva sesión y
`olivares session start` lo usan cuando no indicas ningún permiso, y lo dicen. Si indicas tú un
permiso, o una plantilla con `--template`, ese tiene prioridad. Hacer que **Acceso total** sea el
valor predeterminado de una carpeta exige la misma autoridad que ejecutar con Acceso total, y cada
cambio queda registrado en el libro de auditoría. El formulario Nueva sesión ofrece un valor
predeterminado de Acceso total con el estilo de advertencia; una línea de comandos no tiene pantalla
donde mostrarlo, así que `olivares session start` inicia con Acceso total desde una carpeta solo con
`--permission full`.

## Qué hace cada permiso

La tabla indica qué se entrega a cada herramienta cuando se inicia la sesión, con las palabras de la
propia herramienta. Está escrita a partir del código que construye el lanzamiento, así que es el
lanzamiento.

<!-- permission-table:start -->
| Permiso | Qué hace | Claude Code | Codex | OpenCode | Grok Build | Antigravity |
|---|---|---|---|---|---|---|
| **Solo lectura**<br>`read-only` | Lee y planifica. Se rechaza cualquier cambio. | `--permission-mode plan` | `sandbox read-only`, `approval on-request` | `permission deny` | `sandbox read-only`, `mode plan` | `mode default` |
| **Supervisado**<br>`supervised` | Pregunta antes de cada acción que no sea una lectura. | `--permission-mode default` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **Aceptar ediciones automáticamente**<br>`auto-accept-edits` | Lee y edita archivos sin preguntar. Todo lo demás pregunta. | `--permission-mode acceptEdits` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **Editar archivos y ejecutar comandos** (predeterminado)<br>`edits-and-commands` | Lee, edita archivos y ejecuta comandos sin preguntar. Se rechazan las demás herramientas. | `--permission-mode dontAsk`, `--allowedTools Bash,Edit,Glob,Grep,LS,MultiEdit,NotebookEdit,Read,TodoWrite,Write` | `sandbox workspace-write`, `approval untrusted` | `permission ask` | `sandbox workspace`, `mode default` | `mode default` |
| **Automático**<br>`auto` | Decide el modo automático revisado de la propia herramienta. Una herramienta que no lo tiene pregunta, como en Supervisado. Requiere administración de ejecuciones. | `--permission-mode auto` | Sin modo automático: pregunta, como en Supervisado (`sandbox workspace-write`, `approval untrusted`) | Sin modo automático: pregunta, como en Supervisado (`permission ask`) | Sin modo automático: pregunta, como en Supervisado (`sandbox workspace`, `mode default`) | Sin modo automático: pregunta, como en Supervisado (`mode default`) |
| **Acceso total**<br>`full` | Nada pregunta. Olivares AI sigue confinando la sesión y registra cada acción. Requiere administración de ejecuciones. | `--permission-mode bypassPermissions` | `sandbox danger-full-access`, `approval untrusted` | `permission ask` | `mode default` | `mode default` |
<!-- permission-table:end -->

## Cómo leer la tabla

- **Los nombres antiguos siguen funcionando.** `ask` es `supervised`, y `edits-only` es
  `auto-accept-edits`.
- **Automático** es el modo automático revisado de la propia herramienta. Solo Claude Code tiene
  uno. Una sesión con otra herramienta pregunta antes de cada acción, como en Supervisado, y la
  tabla lo indica en su celda. Automático se inicia como todos los permisos salvo Acceso total, sin
  una aprobación propia: se aplican la revisión de la herramienta, tu política en vivo, el
  interruptor de emergencia y el libro de auditoría a lo que hace.
- **Acceso total** elimina todas las preguntas. Olivares AI sigue confinando la sesión, aplica tu
  política y registra cada acción. Las herramientas que tienen un sandbox propio se ejecutan sin él
  con Acceso total, porque Olivares AI las confina desde fuera.
- **Las herramientas distintas de Claude Code** reciben sus aprobaciones de Olivares AI. Cuando una
  de ellas pide hacer algo, Olivares AI responde según el permiso: con una negativa en Solo lectura
  y, en Editar archivos y ejecutar comandos, para todo lo que no sea una lectura, una edición de
  archivos o un comando; con una pregunta a una persona cuando el permiso indica preguntar; y, en
  los demás casos, con la decisión de tu política en vivo. Así, un `ask` nativo en una celda, como
  en Aceptar ediciones automáticamente o en Acceso total con Codex, no significa que se te
  pregunte: Olivares AI lo responde.
- **El sandbox de Codex** es el que muestra la tabla en un host donde Codex puede ejecutarlo. En un
  host donde no puede, Olivares AI confina la sesión por sí mismo e inicia Codex sin su propio
  sandbox; la tabla no lo muestra.
- **Antigravity** no tiene un modo propio de solo lectura, así que su celda dice `mode default` también
  en Solo lectura. Olivares AI rechaza los cambios que pide, y la sesión no puede escribir en su
  carpeta.
