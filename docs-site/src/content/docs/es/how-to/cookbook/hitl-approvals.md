---
title: "Receta: aprobaciones human-in-the-loop"
description: >-
  Responde a lo que pregunta una sesión, haz que una acción espere a una persona y consulta quién
  puede aprobar cada cosa.
sidebar:
  order: 3
---

Una aprobación hace que una acción espere hasta que una persona responda. Hasta entonces, el servidor no
ejecuta la acción. El registro firmado guarda cada respuesta. Todas las ediciones incluyen aprobaciones.

## Responder a una solicitud

La solicitud aparece en la sesión, con el comando o el archivo. Elige una respuesta:

| Respuesta | Qué hace |
|---|---|
| **Aprobar una vez** | Esta acción se ejecuta. La siguiente vuelve a preguntar. |
| **Aprobar para esta sesión** | El mismo comando, o la misma herramienta con el mismo archivo, no vuelve a preguntar en esta sesión. En una edición, el contenido nuevo también debe ser el mismo. |
| **Rechazar** | La acción no se ejecuta. También puedes escribir qué debe hacer el agente en su lugar. |

Una sesión espera la respuesta 15 minutos. Después, el servidor rechaza la acción.

**Aprobar para esta sesión** no aparece con todas las herramientas, ni cuando una política de aprobación
afecta a la acción. Termina cuando la sesión se detiene. Un administrador puede terminarlo antes: abre el
panel **Detalles** de la sesión y selecciona **Revocar** en **Permisos de esta sesión**.

**Reglas > Aprobaciones** muestra las solicitudes que puedes leer. También puedes responder en un
terminal:

```sh
olivares session approve '<sesión>' '<solicitud>'
olivares session deny '<sesión>' '<solicitud>' --note "Usa la base de datos de pruebas"

olivares governance approvals ls --status pending
olivares governance approvals approve '<solicitud>' --note "He leído el comando"
```

## Quién puede responder

Un administrador es una persona con el rol Administrador o Propietario.

| Qué espera | Quién puede aprobarlo |
|---|---|
| Una llamada a una herramienta, un push o un pull request de una sesión | La persona que inició la sesión. En una carpeta compartida, también un administrador |
| Lo mismo en una carpeta compartida, cuando le afecta una política de aprobación | Un administrador |
| Una acción crítica | Dos administradores distintos |

- Nadie puede aprobar una solicitud que ha hecho. Una sesión pregunta en su propio nombre, así que la
  persona que la inició puede aprobar.
- Cada persona cuenta una vez.
- Son críticas, por ejemplo, volver a arrancar los agentes después del
  [kill switch](/es/how-to/cookbook/kill-switch-drill/) y reparar el registro firmado. Si tu servidor pide
  una comprobación adicional antes de las acciones administrativas, también la pide aquí.

## Hacer que una acción espere

El permiso de una sesión decide qué pregunta. **Supervisado** pregunta antes de cada acción que no sea una
lectura. Consulta [Permisos de sesión](/es/reference/permission-modes/).

Una política de aprobación hace que una acción espere en todas las sesiones, sea cual sea su permiso:

1. Abre **Reglas > Permisos > Políticas** y selecciona **Nueva regla**. En **Tipo**, selecciona **Aprobación**.
2. Escribe un nombre. Rellena **Acción coincidente** y **Solo para solicitudes que actúan sobre** con esta
   tabla y deja vacío **Aprobaciones requeridas**.
3. Selecciona **Crear política**. Se aplica al momento, también a las sesiones abiertas.

| Qué espera | Acción coincidente | Solo para solicitudes que actúan sobre |
|---|---|---|
| Cada llamada a una herramienta de Claude Code, también las lecturas | `claude.tool.use` | `claude.tool` |
| Cada acción por la que otra herramienta de IA pregunta al servidor | `sessions.provider.approval` | `session_run` |

En Olivares AI Business, **Nueva regla** abre el editor de todas las reglas. En **Qué**, selecciona **Usar
una herramienta dentro de una sesión** y después la herramienta de IA. Selecciona **Solo con aprobación** y
**Guardar la regla de aprobación**. Una regla para un departamento o un grupo se guarda desactivada: otro
administrador aprueba para quién es y después la activas en la lista de reglas.

Un administrador aprueba lo que cubre una política. Inicia en una carpeta compartida las sesiones que
necesiten esta aprobación.

En un terminal:

```sh
cat > policy.json <<'EOF'
{
  "name": "Revisar Claude Code",
  "kind": "approval",
  "enabled": true,
  "spec": { "match": { "action": "claude.tool.use", "subject_kind": "claude.tool" } }
}
EOF
olivares policy create --data @policy.json
```

`olivares policy ls` muestra las políticas y `olivares policy rm` quita una.

## Preguntar desde un script

Un script también puede esperar a una persona, por ejemplo antes de publicar una versión. Crea un token con
`olivares tokens issue --name ci --role editor`. El archivo `ci.header` contiene la línea
`Authorization: Bearer <token>`, y `olivares-ca.crt` es
[la autoridad de certificación de tu servidor](/es/how-to/install-on-your-network/#3-confía-en-la-autoridad-del-servidor-desde-la-segunda-máquina).

```sh
curl --cacert olivares-ca.crt -H @ci.header -H 'Content-Type: application/json' \
  -d '{"action":"release.publish","subject_kind":"release","subject_ref":"payments 2.4.1","reason":"Publicar la versión 2.4.1","expires_in_seconds":3600}' \
  https://<nombre>:8443/v1/m/governance/approvals
```

La respuesta contiene el `id` de la solicitud. Lee `/v1/m/governance/approvals/<id>` hasta que `status` deje
de ser `pending`, y continúa solo si es `approved`. La solicitud cuenta como una solicitud de la persona que
creó el token, así que debe aprobarla otro administrador.

## Qué añade Olivares AI Business

- Políticas de aprobación que piden más personas, cambian qué acciones son críticas, dependen de los
  archivos que toca un cambio o excluyen a la persona que inició la sesión.
- Un límite de tiempo para una aprobación.
- Otro grupo que recibe una solicitud que nadie responde.
- Acceso de emergencia: una persona actúa sin la aprobación, con un motivo escrito y durante un tiempo
  limitado, y otra persona lo revisa después.

Si vuelves a Olivares AI Community, las políticas que piden más siguen aplicándose. Las que piden menos, no.
