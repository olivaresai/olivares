---
title: Confirmaciones de los agentes de Claude
description: Eventos de hilo de agentes gestionados y aprobación o rechazo por una persona de las confirmaciones de herramienta pendientes.
---

**Edición:** todas las ediciones, desde Olivares AI Community.

`claude-agents` ofrece el backend de confirmación de herramientas de los agentes gestionados. Está
**desactivado por defecto** en una instalación nueva y requiere
[gobernanza](/es/reference/modules/vi-governance/). Su descriptor es
`olivares.claude-agents`, con rutas de API bajo `/v1/m/claude-agents/`.

El módulo lee los eventos de hilo de una sesión y permite que una persona apruebe o rechace una
confirmación de herramienta pendiente. Usa la máquina de estados de aprobación de la gobernanza;
activar este módulo no inicia ningún agente ni aprueba sus herramientas automáticamente. Las
decisiones se auditan contra una huella redactada de la sesión y del uso de la herramienta, en
lugar de guardar la carga útil sin procesar de la herramienta en el registro de la decisión.

La lectura de eventos requiere `governance:approval:read`. Las confirmaciones requieren
`governance:approval:admin` y una identidad de usuario humana estable; un token de sistema no puede
confirmar una herramienta. Si no hay una fuente de eventos de hilo, la lista de eventos está vacía;
un error de una fuente conectada se notifica como un fallo del servicio de origen (upstream).

Usa **Ajustes > Módulos** en la consola, o el CLI:

```sh
olivares modules ls
olivares modules on claude-agents
olivares modules off claude-agents
```

Consulta [gobernanza](/es/reference/modules/vi-governance/) para el modelo de aprobación y
[operación en vivo y sesiones](/es/reference/modules/ii-sessions/) para el entorno de ejecución de sesiones.
