---
title: API de runtime de sesión (CLI oficiales)
description: >-
  Superficie HTTP Olivares AI Community que lista, adjunta, alimenta y detiene procesos
  propios de Claude Code, Codex y Grok CLI. Permisos, E/S stdio, reanudación y
  reconexión.
---

El servidor **lanza la CLI del proveedor**. No sustituye Claude Code,
Codex ni Grok Build. Las sesiones y los terminales son un módulo de este
producto, no el producto.

Esta página documenta las rutas Olivares AI Community de operate bajo `/v1/m/sessions/runs`.
Están en el [documento OpenAPI beta](/reference/api-beta/). El contrato de driver
y el transporte que necesita cada forma de lanzamiento están al final de esta página.

## Corte de edición

| Edición | Qué hace | Qué no hace |
|---|---|---|
| **Olivares AI Community (esta página)** | Hijo local propio: lanzar, stdin/stdout/stderr, attach con cursor, reanudar la conversación exacta, reconectar un stream vivo, detener con código de salida observado. Las filas de sesión y la evidencia siguen en el módulo II. | Motor Olivares AI Engineer de varios paneles, entrada de paneles del cockpit, chunk xterm y el listener mTLS para otras máquinas (Olivares AI Business) |
| **Overlay Olivares AI Engineer** | Motor comercial session-cockpit (paneles, ledger de grabación; el listener para otras máquinas es Olivares AI Business). Las rutas viven bajo `/v1/m/session-cockpit/` cuando el módulo está presente. | No sustituye `/v1/m/sessions/runs` |

Una build Olivares AI Community responde el namespace del overlay por **ausencia** (404).
No monta un stub 501.

La ruta del hook de Claude Code sigue siendo `olivares claude-hook` (PEP
PreToolUse). Es observación y enforcement, no una CLI de recambio.

## Permisos

Los roles personalizados pueden conceder `sessions:stop:write` o `sessions:output:read` por separado. Detener no confiere autoridad de entrada, de reanudación ni de escritura en Git. Los roles personalizados, los grupos de permisos y las políticas Cedar almacenados conservan su cobertura actual: `sessions:run:write` incluye detener, y `sessions:run:read` incluye la salida. Las políticas Cedar reciben en las rutas divididas, por defecto, la acción original y `context.permission`, incluidas las condiciones con comodines y las negativas. Una política que compara expresamente su acción o `context.permission` con el permiso más estrecho que lo sustituye usa el nuevo permiso. Las cadenas de recurso no relacionadas no la hacen optar por él. Use los permisos estrechos para concesiones independientes. El acceso a la salida es privilegiado: editores, administradores y propietarios lo tienen por defecto.

Para el trabajo de soporte, `authenticator:write` permite restablecer el TOTP de un miembro del tenant en AAL3, sujeto a las comprobaciones existentes de cuenta compartida y de custodia del tenant. No concede escrituras de pertenencia ni de invitaciones. `audit:read`, `authz:read` y `accessgraph:read` también se pueden conceder de forma individual. Estas capacidades del núcleo requieren ámbito de tenant; no son nodos del árbol de workspaces. Una concesión de ámbito de tenant puede autorizar a un usuario con nombre que no es miembro del tenant.

`user:read`, el directorio de miembros de la organización (`GET /v1/members`), se concede de la misma forma, para que un soporte encuentre a la persona a la que atiende; ningún otro verbo de usuarios, pertenencias o invitaciones pasa a ser concedible con él. En Olivares AI Business, `sessions:oversight:read` (lo tienen administradores y propietarios, y cualquier rol puede recibirlo) lista las sesiones de otras personas de la organización y lee qué es cada una: quién lanzó qué herramienta, en qué carpeta, su estado y sus horas. Con `sessions:stop:write` también las detiene. No lee ninguna de sus transcripciones, salidas, cambios ni archivos, y no escribe nada en ellas; cada detención con él queda registrada como `sessions.run.oversight_act`. Sin él, `sessions:stop:write` detiene solo las sesiones que la persona ya puede leer, y cualquier otra sesión responde 404, como una desconocida.

Enforcement existente en las rutas del módulo:

| Permiso | Rutas |
|---|---|
| `sessions:run:read` | `GET /runs`, `GET /runs/{ref}`, `POST /runs/{ref}/pin`, `DELETE /runs/{ref}/pin`, `GET /push/key`, `POST /push/subscriptions`, `DELETE /push/subscriptions/{id}`, `GET /email` |
| `sessions:output:read` | `GET /runs/{ref}/events`, `GET /runs/{ref}/attach`, `GET /runs/{ref}/changes`, `GET /runs/{ref}/changes/file`, `GET /runs/{ref}/git`, `GET /runs/{ref}/diff`, `GET /runs/{ref}/diff/file`, `GET /runs/{ref}/checkpoints`, `GET /runs/{ref}/handoff`, `GET /runs/{ref}/activity`, `GET /runs/{ref}/activity/agents/{agent}`, `GET /runs/{ref}/activity/agents/{agent}/stream`, `GET /runs/{ref}/messages`, `GET /runs/{ref}/attachments/{id}` |
| `sessions:run:write` | `POST /runs`, `POST /runs/{ref}/checkpoints/{seq}/rewind`, `POST /runs/{ref}/input`, `POST /runs/{ref}/interrupt`, `POST /runs/{ref}/resume`, `POST /runs/{ref}/move`, `POST /runs/{ref}/handoff`, `POST /runs/{ref}/switch`, `PUT /runs/{ref}/name`, `POST /runs/{ref}/title`, `POST /runs/{ref}/archive`, `DELETE /runs/{ref}/archive` |
| `sessions:stop:write` | `POST /runs/{ref}/stop` |
| `sessions:run:admin` | `POST /runs/{ref}/cleanup`, `DELETE /runs/{ref}` |

Un viewer puede listar y anclar sesiones para sí mismo. Crear y dar entrada requieren `sessions:run:write`; detener requiere `sessions:stop:write`. La salida de una sesión requiere ahora `sessions:output:read`, que tienen editores, administradores y propietarios. Los viewers conservan el listado, los metadatos y las marcas personales, pero pierden los eventos, los cuerpos de los adjuntos, las transcripciones, los resúmenes de traspaso y el contenido de archivos o de git, salvo que se les conceda expresamente el acceso a la salida. El autorizador de la ruta es el punto de aplicación; la falta de un permiso es 403.

Las denegaciones ABAC almacenadas siguen restringiendo tanto el permiso de sesión anterior como su nuevo permiso de salida o de detención. OPA evalúa cada petición dividida dos veces: una con `input.permission` puesto al nuevo permiso y otra con el valor anterior. Ambos resultados deben permitir; los errores y las decisiones indefinidas siguen denegando. La identidad del recurso y los demás atributos de la petición no cambian.

Las listas almacenadas de roles personalizados y grupos de permisos conservan su cobertura explícita anterior de sesión al actualizar. Las listas nuevas son exactas: `sessions:run:read` lista sesiones sin leer la salida. Las concesiones integradas del viewer usan ese mismo límite; los editores pueden restar `sessions:output:read` de un rol personalizado. Un filtro de clase de recurso `sessions:run` incluye los permisos de salida y de detención que el rol ya tiene; no añade ninguno de los dos. Las políticas Cedar escritas a mano conservan las entradas anteriores salvo que nombren el nuevo permiso, también mediante `!=` o un patrón `like` coincidente. Una acción Cedar declarada, como `run:stop`, no cambia mientras la compatibilidad se aplica a `context.permission`.

## Rutas que lee la consola

Base: `/v1/m/sessions`. Autentica. Envía `X-Olivares-Tenant`.

| Método | Ruta | Resultado |
|---|---|---|
| `GET` | `/runs` | Página de ejecuciones gestionadas. `state`, `live_ref`, `claude_session_id` (legado) opcionales |
| `GET` | `/runs/{ref}` | Una ejecución. `state` se deriva. `exit_code` se observa. No hay campo de éxito fabricado. `archived_at` (RFC 3339, UTC) está presente mientras la sesión está archivada |
| `GET` | `/runs/{ref}/events` | Filas de evidencia de ciclo de vida |
| `GET` | `/runs/{ref}/attach?from={seq}` | SSE: marcos `output`, `lag` si el anillo desalojó por debajo del cursor, `end` o un `notice` de no vivo. Una sesión de Grok, OpenCode o Antigravity reanudada después de un lanzamiento de una ejecución a la que se dieron secretos de vault, una credencial de repositorio, una credencial gestionada o un token de registro de paquetes no transmite la conversación que su herramienta repite al reanudar, y lo indica en un único marco `olivares_notice` (`history_withheld`). Con `history=1`, una conversación guardada que el motor no puede leer porque el inicio de una sesión mantiene ocupado el home de la herramienta se vuelve a leer, hasta seis veces; cada espera se anuncia con un evento `history_wait` (`retry_after` en segundos y `try`) antes del historial |
| `POST` | `/runs/{ref}/input` | stdin. Stream-json usa `line`/`message`. Codex/Grok usan `text`. 202 `{accepted:true}`. Una sesión en `stopped` vuelve a arrancar primero (`woke:true`), o guarda el mensaje en su cola hasta que una aprobación le permita arrancar. Consulta Un mensaje a una sesión detenida |
| `POST` | `/runs/{ref}/stop` | SIGTERM y luego SIGKILL del grupo de procesos. Código de salida observado en la fila |
| `POST` | `/runs/{ref}/resume` | Nueva generación de proceso. Conversación almacenada exacta. Sin reserva silenciosa a una conversación nueva |
| `POST` | `/runs/{ref}/interrupt` | Cancela el turno activo. El proceso permanece |
| `POST`, `DELETE` | `/runs/{ref}/pin` | Fija la sesión para el llamante, o la desfija. El fijado es propio del llamante y lo sigue a otro navegador o máquina; nunca cambia la lista de otra persona. Ambas llamadas son idempotentes y responden 200 `{run_ref, pinned, pinned_at}`. Una persona conserva como máximo 20 fijados: al fijar un 21.º sale el más antiguo. Liberar o borrar una sesión elimina todos los fijados sobre ella. `GET /runs` y `GET /runs/{ref}` llevan el `pinned` y el `pinned_at` del llamante, y `GET /runs` devuelve además las sesiones fijadas del llamante que quedan fuera de su página (como máximo 20 filas más que `limit`; `pagination=cursor` no añade ninguna, ya que alcanza cada sesión una sola vez). Un fijado pertenece a la credencial que lo creó: la consola de una persona y sus sesiones de `olivares login` comparten fijados, y un token de API conserva los suyos. Una sesión liberada responde 409 |
| `POST`, `DELETE` | `/live/by-id/{live_ref}/pin` | El mismo fijado para una sesión que Olivares solo observa (una fila live que no pertenece a ninguna ejecución), con `sessions:live:read`. Responde 200 `{live_ref, pinned, pinned_at}`, idempotente en ambos sentidos. Los fijados observados y los lanzados comparten un orden y el límite de 20; un fijado sobre una sesión que ya desapareció sale cuando se alcanza el límite. `GET /live`, `GET /live/{ref}` y `GET /live/by-id/{live_ref}` llevan el `pinned` y el `pinned_at` del llamante, y `GET /live` devuelve además las sesiones fijadas del llamante que quedan fuera de su página. Una fila live que pertenece a una ejecución lee el fijado de esa ejecución, y fijarla responde 409: fija la ejecución |
| `GET` | `/push/key` | La clave del servidor de aplicación con la que se suscribe un navegador (`PushManager.subscribe`); responde 200 `{public_key}`. 503 cuando este motor no tiene Web Push |
| `POST` | `/push/subscriptions` | Registra el navegador del llamante para Web Push: `{endpoint, keys: {p256dh, auth}}`, la forma de una `PushSubscription` de un navegador. Responde 200 `{id}`, el SHA-256 hexadecimal del endpoint; el mismo navegador que se registra de nuevo actualiza sus claves. El endpoint debe ser `https` en el puerto 443 y un nombre, nunca una dirección (400 en otro caso). Es del propio llamante, como un pin: una sesión suya que pide una aprobación o termina, salvo por su propia detención, se envía como push a él, cifrada para el navegador (RFC 8291) y firmada con la clave VAPID del motor (RFC 8292). Una persona conserva como máximo 10 navegadores: el más antiguo se va cuando se registra un 11.º. Un servicio push que ya no conoce un navegador (404 o 410) lo elimina |
| `DELETE` | `/push/subscriptions/{id}` | Elimina uno de los navegadores del propio llamante, por el `id` que respondió el registro. Idempotente: responde 204 tanto si estaba registrado como si ya no estaba o es de otra persona |
| `GET` | `/email` | Adónde va el correo de sesiones del llamante: 200 `{address}`, la dirección de su propia cuenta (vacía cuando la cuenta no tiene ninguna). Una sesión suya que pide una aprobación o termina se le envía allí por cada evento que haya activado en la columna Correo de Ajustes › Notificaciones (apagado por defecto), nunca durante sus horas de silencio, a través del destino de correo que el despliegue usa para las invitaciones (`OLIVARES_INVITE_MAIL_DESTINATION`, sin tenant, con `--public-url`). 503 cuando este servidor no tiene ajustes de correo. No se responde nada sobre el destino |
| `POST`, `DELETE` | `/runs/{ref}/snooze` | Pospone la sesión para el llamante hasta un momento, o termina el aplazamiento. `POST` recibe `{until}`, una hora RFC 3339 en el futuro (400 en otro caso); un segundo `POST` la mueve. El aplazamiento es propio del llamante, como el fijado: la consola deja la sesión fuera de la lista de esa persona hasta `until`, y no cambia la lista de nadie más. Ambos responden 200 `{run_ref, snoozed_until?, done, unread}`. `GET /runs` y `GET /runs/{ref}` llevan el `snoozed_until` del llamante solo mientras dura el aplazamiento. Liberar o borrar una sesión elimina todos los aplazamientos sobre ella. Una sesión liberada responde 409 |
| `POST`, `DELETE` | `/runs/{ref}/done` | Marca la sesión como terminada para el llamante, o quita la marca. La consola archiva una sesión terminada en Anteriores en la lista de esa persona. Ambas son idempotentes y responden 200 `{run_ref, snoozed_until?, done, unread}`. `GET /runs` y `GET /runs/{ref}` llevan el `done` del llamante. Liberar o borrar una sesión elimina todas las marcas sobre ella. Una sesión liberada responde 409 |
| `POST`, `DELETE` | `/runs/{ref}/unread` | Marca la sesión como no leída para el llamante (`POST`) o como leída (`DELETE`). El estado de lectura es del propio llamante, como la fijación: una sesión es no leída cuando hizo algo después del momento en que el llamante la vio por última vez. La consola envía `DELETE` al abrir una sesión; `POST` hace que la sesión figure como no leída haga lo que haga. Ambas son idempotentes y responden 200 `{run_ref, snoozed_until?, done, unread}`. `GET /runs` y `GET /runs/{ref}` llevan el `unread` del llamante. Una sesión que nadie abrió ni marcó no tiene punto de partida y figura como leída. Liberar o borrar una sesión elimina todas las marcas sobre ella. Una sesión liberada responde 409 |
| `GET`, `POST`, `PUT` | `/runs/{ref}/queue` | Los mensajes preparados para la sesión mientras su herramienta trabaja. `GET` responde `{run_ref, items, hold?, can_steer}`: los mensajes en cola en orden de envío (`id`, `text`, `queued_by`, `queued_at`), por qué el primero no ha salido (`hold`: `turn`, `approval`, `limit` o `stopped`; ausente cuando sale de inmediato) y si la herramienta admite un mensaje en un turno en curso (`can_steer`). `POST` recibe `{text}` y responde 201 con el mensaje; si la sesión no está ocupada, se envía de inmediato. `PUT` recibe `{ids}`, cada id en cola una vez en el nuevo orden (400 en otro caso), y responde con la cola. La cola se guarda en el servidor, así que sobrevive a una recarga y aparece en cada dispositivo. Cuando termina un turno, el primer mensaje se envía una sola vez por la entrada de la sesión; una sesión detenida, interrumpida o limitada, y una que espera una aprobación, conservan la cola. Mismo permiso de escritura y misma regla de edición que `/input`; una sesión iniciada por un elemento de trabajo y una sesión liberada responden 409. Liberar una sesión descarta su cola, y la respuesta de `POST /runs/{ref}/cleanup` lista los mensajes descartados como `discarded_queue` |
| `PATCH`, `DELETE` | `/runs/{ref}/queue/{id}` | Cambia el texto de un mensaje en cola (`{text}`, 200 con el mensaje) o lo saca de la cola sin enviarlo (200 con la cola). Un id que no está en la cola responde 404 |
| `POST` | `/runs/{ref}/queue/{id}/steer` | Envía ahora un mensaje en cola por la entrada de la sesión: dentro del turno en curso cuando la herramienta lo admite (`can_steer`), y si no como el siguiente mensaje. El mensaje sale primero de la cola, así que se envía una sola vez; un rechazo antes de escribir nada lo devuelve a su sitio. Responde 202 `{accepted}`. Una herramienta que no admite un mensaje en un turno en curso responde 409 mientras el turno dura |
| `PUT` | `/runs/{ref}/name` | Cuerpo `{name}`. Renombra la sesión. El nombre se recorta; uno vacío lo borra y los clientes vuelven a su propia forma de nombrarla. Más de 200 caracteres, un carácter de control o invisible (de formato, separador de línea o de párrafo: espacios de ancho cero, anulaciones de dirección) o la falta de `name` responden 400; un nombre que otra sesión no limpiada ya lleva responde 409. 200 con la ejecución. El nombre es de la sesión, así que todo lector lo ve. Se registra en el registro de auditoría como `sessions.run.renamed` con la referencia de la ejecución, no con el nombre; un nombre que ya es el de la sesión no cambia nada ni registra nada |
| `POST` | `/runs/{ref}/title` | Cuerpo opcional `{style, if_untitled}`. Saca el título de la sesión del primer mensaje que envió la persona, en el propio host del motor: no se consulta ningún modelo, así que nada sale del proveedor de la sesión, y una sesión iniciada con la cuenta propia de la persona se titula igual que una con clave. `style` es `short` (28 caracteres), `sentence` (60, el valor por defecto; el «Normal» de la consola) o `long` (100); cualquier otro valor responde 400. `if_untitled: true` hace un título solo para una sesión sin nombre y sin título, y en otro caso responde la ejecución sin cambios, sin leer la transcripción. 200 con la ejecución, con `title`. Una sesión cuya transcripción aún no contiene ningún mensaje de la persona responde 409 y no guarda título; lo mismo una sesión con secretos de vault, una credencial de repositorio, una credencial gestionada o un token de registro de paquetes, cuya transcripción no se puede probar libre de ellos, y una sesión de una herramienta distinta de Claude Code y Codex responde 422: el título se rechaza dondequiera que la conversación no se lee. El título es solo para mostrar: no es el nombre y nunca una dirección, así que dos sesiones pueden compartir uno y un cambio de nombre nunca pierde frente a él. Requiere `sessions:run:write` y, porque se saca de la conversación, `sessions:output:read`; un llamante sin lo segundo recibe 403. El título son las palabras de la propia persona, así que `GET /runs` y `GET /runs/{ref}` y las respuestas que devuelven una ejecución llevan `title` solo para un llamante que tiene `sessions:output:read` sobre esa ejecución, decidido para cada ejecución; cualquier otro llamante lee la ejecución sin él. Se registra en el registro de auditoría como `sessions.run.title_generated` con la referencia de la ejecución y no el título; sacarlo no registra una lectura de mensaje aparte. |
| `POST`, `DELETE` | `/runs/{ref}/archive` | Archiva la sesión o la desarchiva. Sin cuerpo. 200 con la ejecución, con `archived_at` mientras está archivada. Archivar no detiene ni elimina la sesión. La marca es de la sesión, no del llamante: queda archivada para todos. `GET /runs` no se restringe por ella; cada cliente deja las sesiones archivadas fuera de su lista. Ambas llamadas son idempotentes: archivar una sesión archivada conserva su `archived_at` y no registra nada. Se registra en el registro de auditoría como `sessions.run.archived` y `sessions.run.unarchived` |
| `POST` | `/runs/{ref}/move` | Cuerpo `{provider_profile_ref}`. Revincula una sesión de Claude Code detenida o fallida a otro perfil de la misma herramienta y lleva su conversación. No inicia nada. 200 con la ejecución |
| `GET` | `/runs/{ref}/handoff` | El resumen desde el que partiría un traspaso: `summary`, `source_driver`, `turns`, `transcript_bytes`. Solo lectura, registrado en el registro de auditoría. Una sesión en ejecución se lee tal como está; una que no ha empezado responde 409 |
| `POST` | `/runs/{ref}/handoff` | Cuerpo `{provider_profile_ref, summary?, name?}`. Inicia una sesión nueva en ese perfil, vinculada a esta. 201 con la ejecución más `summary_state` (y `first_turn` cuando no es `delivered`); 202 mientras el lanzamiento espera aprobación |
| `POST` | `/runs/{ref}/switch` | Cuerpo `{model?, effort?, provider_profile_ref?, summary?, name?, work_lease_fence?, dry_run?}`, con al menos uno de los tres primeros. Cambia el modelo, el esfuerzo o la cuenta de una sesión. 200 `{mode_applied, allowed}` con `run` o `handoff`; 202 mientras el cambio espera una aprobación. Consulta Cambiar el modelo, el esfuerzo o la cuenta |
| `GET` | `/runs/{ref}/activity` | Lo que hace la herramienta de una sesión de Claude Code o Codex, leído en cada petición de su propio registro nativo: `agents`, `tasks` (comandos y trabajo en segundo plano), `files` (ruta, `added`, `removed`, `created`), `todos`, `skills`, `mcp_servers`, `model`, `context_tokens`, `context_window` anulable cuando la herramienta lo informa y `context_percent` (porcentaje para Claude Code, null cuando se desconoce), `compactions` y `transcript` (`read`, `pending` antes de que la herramienta lo escriba, `missing` cuando debería estar). Los agentes y las tareas están en `running`, `completed`, `failed`, `stopped` o `scheduled`. Codex usa su archivo rollout sin lanzar otro app-server; los tokens de contexto describen la última petición, no el uso acumulado. Solo lectura; se registra en el registro de auditoría una vez por lector y sesión cada 15 minutos. Una herramienta no admitida responde 422; una sesión a la que se dieron secretos de vault, una credencial de repositorio o una credencial gestionada responde 409, y también responde 409 una sesión que usó un token de registro de paquetes cuando está detenida o se ejecuta tras una reanudación que sigue a un lanzamiento que usó uno |
| `GET` | `/runs/{ref}/activity/agents/{agent}` | La transcripción de un subagente de Claude Code en turnos simples (`role`, `text`). Solo lectura, registrada en el registro de auditoría. 404 para un agente desconocido. Codex informa del estado de sus hijos en la respuesta Activity raíz; no se ofrecen lecturas de transcripciones de hijos |
| `GET` | `/runs/{ref}/activity/agents/{agent}/stream?after={n}` | SSE: la transcripción de un subagente mientras su herramienta la escribe, para Claude Code y Antigravity. Primero llega `meta` (`run_ref`, `agent_id`, `driver`, `transcript_supported`). Después llegan eventos `line` (`index`, `next`, `line`), y `context` cuando cambian el modelo, el contexto, las skills o los servidores MCP del agente. `end` (`next`, `state`, y `reason` cuando no hay transcripción) llega cuando termina el agente o su sesión. `after` es el primer registro que enviar, 0 por defecto: tras un corte de la conexión, envía el último `next`. Con otra herramienta, `transcript_supported` es `false` y el stream termina. Solo puede leerlo la persona que inició la sesión (404 para cualquier otra). Registrado en el registro de auditoría. Las respuestas 409 son las de `GET /runs/{ref}/activity` |
| `GET` | `/runs/{ref}/messages` | Los mensajes de una sesión de Claude Code o Codex, leídos en cada petición de la transcripción propia de la herramienta, por páginas: `items` (`id`, `role` `user` o `assistant`, `at`, `first_line`), `total`, `next`, `transcript` (`read`, `pending`, `missing`). Por defecto solo lo que envió la persona; `role=all` añade las respuestas de la herramienta. `q` conserva los mensajes que contengan esa frase en cualquier punto (sin distinguir mayúsculas, como máximo 256 bytes); `at` (RFC 3339) conserva los mensajes desde esa hora en adelante, de modo que el primer elemento es el ancla; `order` es `asc` (por defecto) o `desc`, `limit` como máximo 200 y `cursor` el `id` desde el que continúa una página (`next`); los elementos siempre van del más antiguo al más reciente. `id` lee un mensaje completo (`text`, y `later_same`, cuántos mensajes posteriores del mismo remitente repiten su primera línea; no se aplica ningún filtro y `total` es el número de mensajes de la sesión). `text=1` añade `text` a cada elemento de la página, limitado a 64 KiB por mensaje como en una lectura por `id`, y sin `later_same`; un texto cortado en ese límite termina en ` [...]` y su elemento lleva `clipped: true`, también en una lectura por `id`; una página así contiene como máximo 50 mensajes; sigue `next` para copiar una conversación completa. El `id` de un mensaje es su posición entre los mensajes de la sesión y no cambia a medida que crece la transcripción. Solo lectura; se registra en el registro de auditoría una vez por lector, sesión y ventana de 15 minutos, como `sessions.run.messages`, y una lectura con `text=1` como `sessions.run.messages.text`. Una herramienta no admitida responde 422; una sesión a la que se dieron secretos de vault, una credencial de repositorio o una credencial gestionada responde 409; un `id` desconocido, 404; un parámetro no válido, 400 |
| `DELETE` | `/runs/{ref}` | Requiere `sessions:run:admin`. Borra el registro de una sesión liberada. Una sesión no liberada responde 409 `session must be cleaned before delete (state=…)`. Se registra en el registro de auditoría como `sessions.run.deleted`, en la transacción del borrado. Cuando el hogar propio en el que la herramienta de la sesión guardó sus archivos no puede quitarse, o no está bajo ninguna carpeta que el servidor pueda probar que lo contiene, la sesión se borra igualmente: el hogar se deja como está, la respuesta lleva `home_left` `{path, reason}` y el registro de auditoría lo nombra (`home_left`, `home_left_reason`) |
| `POST` | `/forwarded-variables/mask` | Cuerpo `{names, dry_run}`. Requiere administración del inquilino. Enmascara los valores actuales de las variables nombradas del entorno del servidor en los archivos de herramientas de los hogares donde puede ejecutarse la sesión de otra persona. 200 `{masked, files, touched, unproven}`; un nombre que no está en el entorno, un valor de menos de 8 caracteres o una ruta absoluta responde 400 |
| `POST` | `/tool-file-masks/give-up` | Cuerpo `{run, dry_run}`. Requiere administración del inquilino. Abandona el enmascarado de los archivos de herramientas de una sesión que no puede completarse (`run` es la referencia de la sesión, o `variables-forwarded-by-hand` o `sessions-before-this-version`): enmascara una vez más lo que puede enmascararse con los valores que la sesión guardó sellados, deja listado para siempre lo que no puede probar y quita la cuenta de la sesión con esos valores. 200 `{run, paths, listed, complete, removed}`; con `dry_run` no cambia nada. 404 cuando no espera ningún enmascarado de esa sesión, 409 mientras la sesión se ejecuta |
| `GET` | `/runs/{ref}/diff` | Rama de una sesión con worktree frente a su punto de partida: `branch`, `base`, `head` y los `files` modificados (`path`, `status`). 404 sin worktree |
| `GET` | `/runs/{ref}/diff/file?path=` | Texto de una ruta en `base` y en `head` (`original`, `modified`, cada uno como máximo el menor entre `max_read_bytes` del workspace y 64 KiB) |
| `GET` | `/runs/{ref}/checkpoints` | Lo que cambió cada turno de la sesión, del turno más antiguo al más reciente: `available`, `reason` (cuando no está disponible) y `turns`, cada uno `{seq, prompt, clipped, at, open, files, truncated}` con los archivos (`path`, `status`: added, modified o deleted) que cambió el turno. Un turno empieza con cada mensaje que toma la herramienta mientras no hay ningún turno abierto; el más reciente (`open`) lista los cambios de la carpeta hasta ahora. El motor guarda una instantánea de la carpeta por turno en su propio directorio de datos, nunca en la carpeta, y de la carpeta solo lee sus archivos y `.gitignore`: los archivos que `.gitignore` nombra, las carpetas vacías y los repositorios anidados no están en una instantánea. `available` es false, con su `reason`, cuando el nodo no guarda checkpoints o la sesión no tiene carpeta legible. Cada turno lleva además `checkpoint`: `complete`, `delayed` (su instantánea superó los 400 ms que espera un mensaje y aún se está tomando; el turno conserva su número) o `failed`, con `checkpoint_reason` cuando es `failed`. Una instantánea retrasada conserva un archivo, o el listado de una carpeta, solo cuando se cambió por última vez más de 2 segundos antes del mensaje, de modo que un cambio posterior nunca se toma por la versión del mensaje; una ruta cambiada en esos 2 segundos, o eliminada, sustituida o convertida en repositorio después del mensaje, hace que el turno sea `failed`. Un fork (`from_checkpoint`) y la lectura de un archivo de un turno (`side=start` o `end`) de un turno retrasado o fallido responden 409 `checkpoint_delayed` o `checkpoint_failed`, como lo hace un rewind. Límites: esto confía en que la hora de cambio de un archivo viene del reloj de este servidor, en la misma base que el momento del mensaje, de modo que un cambio posterior puede pasar por más antiguo en un sistema de archivos de red cuyo reloj de servidor va más de 2 segundos atrasado, o cuando el reloj del servidor se retrasa más de 2 segundos después del mensaje |
| `POST` | `/runs/{ref}/checkpoints/{seq}/rewind` | Cuerpo `{to}`: `start` devuelve la carpeta de la sesión a como estaba antes del turno `seq`, `end` a como estaba cuando ese turno terminó, lo que deshace un rewind. 200 `{seq, to, files}`, cada archivo `restored` o `removed`; los archivos fuera de las instantáneas no se tocan, y la conversación propia de la herramienta no cambia. 409 mientras la sesión trabaja en un turno o espera una aprobación, 403 para una carpeta de solo lectura o una que no permite eliminar archivos, 422 cuando difieren demasiados archivos para revertirlos de una vez. Se registra en el registro de auditoría como `sessions.workspace.git-rewind` antes de que cambie el primer archivo. 409 `checkpoint_delayed` mientras alguno de los checkpoints de la sesión aún se está tomando, y 409 `checkpoint_failed` para un turno cuyo checkpoint falló |
| `GET` | `/source-items?workspace_ref=&url=` | El issue o pull request de GitHub que nombra un inicio: `url`, `kind`, `number`, `title`, `body`. Requiere administración del tenant; se lee con el vínculo de repositorio aprobado de ese workspace. Véase Empezar desde un issue o un pull request de GitHub |

Para las llamadas de Codex Code Mode cuyos argumentos de plan no se conservan en
el rollout, Activity lee además la última notificación `turn/plan/updated` que ya
recibió el puente en vivo. Recargar el navegador usa la misma sesión del lado del
servidor; no se lanza ningún app-server para refrescar. Una vez desaparecido el
handle en vivo, solo se pueden leer los datos que conserva el propio Codex.

Para Claude Code, la ventana procede de `modelUsage[model].contextWindow` en el
marco de resultado nativo, y se conserva tras detener y reconectar. Un informe
coincidente y sin ambigüedad aporta `context_percent` como
`100 × context_tokens / context_window`; en otro caso ambos campos son `null` y la
CLI y la consola muestran los tokens con un aviso de ventana desconocida. Un nuevo
lanzamiento de la herramienta borra el informe de ventana anterior.

Las tareas de workflow pueden incluir `workflow`: `run_id`, `name`, `duration_ms`,
`agents_total`, `agents_done`, `agents_failed` y `phases`. Cada fase tiene `index`,
`title`, `detail` opcional y `state`, y los mismos recuentos de agentes. Los
recuentos describen los agentes observados hasta el momento. Mientras está en vivo,
el estado de una fase describe los agentes observados en ejecución o fallidos. Que
un agente termine no demuestra que el script haya salido de su fase, así que no
marca la fase como completada ni identifica un paso actual del script. El resumen
final del workflow aporta los estados de fase completados.

Las instantáneas de workflow en vivo proceden de la salida `system/task_progress`
de Claude Code, compartida con el stream de attach. El archivo completado
`workflows/<runId>.json` de la herramienta rellena el resumen final bajo las reglas
de home, enlaces y tamaño de la transcripción. Las lecturas del resumen están
limitadas a 8 MiB por archivo y 64 MiB por petición; los registros o resultados
nativos mayores hacen ilegible el resumen, y se conserva el progreso en vivo
disponible. Los resúmenes ilegibles y los huecos en el búfer en vivo acotado
contribuyen a `unreadable`.

### Un mensaje a una sesión detenida

`POST /runs/{ref}/input` vuelve a arrancar una sesión en `stopped` y después le da el
mensaje. Es el arranque de `POST /runs/{ref}/resume`: la misma sesión, conversación,
perfil y carpeta, con las mismas comprobaciones. La respuesta es 202
`{accepted:true, woke:true}`.

Cuando el arranque necesita una aprobación, el mensaje espera en la cola de la sesión.
La respuesta es 202
`{accepted:false, waking:true, stashed:true, resume_approval_ref, approval_url}`, y
`Location` nombra la aprobación. Cuando se aprueba, la sesión arranca y recibe el
mensaje. Si se rechaza, la sesión sigue detenida y el mensaje sigue en la cola. Una cola
con 50 mensajes no admite más: la respuesta es 409.

Un mensaje no arranca una sesión en `failed` (usa `POST /runs/{ref}/resume`), una sesión
de control remoto ni una sesión que se detuvo al llegar a su límite de coste. La
respuesta es 409. Un mensaje con `work_lease_fence` tampoco arranca una sesión.

`hibernated` es `true` en una sesión que el servidor detuvo para liberar memoria. Si la
herramienta de esa sesión no puede reanudar su conversación, el servidor arranca la
herramienta sin ella. El historial anterior sigue visible, y un frame `olivares_notice`
(`resume_fallback_fresh`) lo indica.

### Cambiar el modelo, el esfuerzo o la cuenta

`POST /runs/{ref}/switch` cambia una sesión en marcha, en `stopped` o en `failed`.
Cualquier otro estado responde 409. Envía solo lo que cambia: `model`, `effort`,
`provider_profile_ref` o varios de ellos. Lo demás se queda como está, salvo que una
cuenta con un modelo predeterminado trae ese modelo. Solo la persona que inició la sesión
puede cambiarla. `mode_applied` indica en la respuesta cómo se hace el cambio:

| `mode_applied` | Cuándo | Qué pasa |
|---|---|---|
| `live_hot` | La sesión está en marcha y su herramienta admite el cambio: el modelo en Claude Code, Cursor CLI y Qwen Code; el modelo y el esfuerzo en Antigravity, Codex, OpenCode y GLM Agent | El cambio se aplica desde el próximo mensaje. No se reinicia nada |
| `in_place_relaunch` | Otra cuenta de Claude Code; un cambio que la herramienta en marcha no admite, como el esfuerzo en Claude Code; otro modelo u otro esfuerzo en una sesión que no está en marcha | La herramienta vuelve a arrancar con la misma conversación, en la misma sesión y carpeta. Mientras la sesión trabaja en un turno o espera una aprobación, la respuesta es 409 y no cambia nada |
| `handoff_created` | Otra herramienta, u otra cuenta de una herramienta distinta de Claude Code cuando la sesión ya tiene una conversación | Una sesión nueva empieza a partir de `summary`, como con `POST /runs/{ref}/handoff`, y `handoff` la describe en la respuesta. Una sesión en marcha se detiene primero. Solo desde una sesión de Claude Code, Codex u OpenCode: con otra herramienta, la respuesta es 422 |

Con `dry_run: true` no cambia nada. La respuesta es 200 con `mode_applied` y `allowed`;
cuando `allowed` es `false`, `refusal_code` y `refusal_reason` dicen por qué.

Cuando un reinicio necesita una aprobación, la respuesta es 202 y `Location` nombra la
aprobación. La sesión está detenida mientras espera. Cuando se aprueba, la sesión arranca
con el cambio; si se rechaza, la sesión conserva sus ajustes anteriores y sigue detenida.
Un cambio `live_hot` que necesita una aprobación responde 409 `approval_required` y no
cambia nada: envíalo otra vez cuando se apruebe.

Cuando la herramienta en marcha no confirma a tiempo un modelo o un esfuerzo nuevo, la respuesta
es 504. No se sabe entonces qué usa la herramienta, y el registro de auditoría anota el
resultado como desconocido.

Se aplican las comprobaciones de una reanudación, y el motor las hace antes de detener la
herramienta. También se rechazan estos cambios:

- 409 para otra cuenta u otra herramienta, cuando a la sesión se le dieron secretos de
  vault, una credencial de repositorio, una credencial gestionada o un token de registro
  de paquetes.
- 409 `template_pins_model` o `template_pins_effort`, cuando la plantilla de la sesión
  fija ese valor.
- 409 `work_bound_relaunch_unsupported`, cuando la sesión pertenece a un elemento de
  trabajo y su herramienta tendría que volver a arrancar.
- 403 `data_class_exceeded`, cuando la cuenta no admite la clase de datos de la carpeta.

Cada cambio se registra en el registro de auditoría como `sessions.run.switched`, con la
cuenta, el modelo y el esfuerzo anteriores y los nuevos.

### Mover una sesión y traspasarla

Una sesión continúa en otra cuenta de tres maneras. El cambio descrito arriba
(`POST /runs/{ref}/switch`) lo hace en una sola llamada, y la consola lo ofrece en el
cuadro de mensaje. La consola y `olivares session move` / `olivares session handoff`
ofrecen las otras dos. Un traslado
(`move`) lleva la conversación almacenada de una sesión de Claude Code a otro perfil
de la misma herramienta, así que solo las sesiones de Claude Code se pueden
trasladar. Un traspaso (`handoff`) inicia una sesión nueva a partir de la
conversación de una sesión de Claude Code, Codex u OpenCode.

Una ejecución lleva `limit` cuando su herramienta terminó el último turno por un
límite: `{kind, resets_at, account_ref}`. `kind` es `usage` (se agotó la asignación
del plan de la cuenta) o `rate` (el proveedor está limitando las peticiones).
`resets_at` es RFC 3339, está presente cuando la herramienta informa de cuándo se
levanta el límite y ausente en otro caso, y `account_ref` es el perfil bajo el que
se ejecutó el turno. Claude Code aporta el hecho en su propio resultado
(`api_error: usage_limit_reached` o HTTP 429) y la hora de reinicio en su
`rate_limit_event`; Codex lo aporta en un turno fallido de tipo
`usageLimitExceeded` o `rateLimitExceeded` y la hora de reinicio en sus ventanas
`account/rateLimits/updated`. Cuando se agotan dos ventanas, se registra el reinicio
más tardío, y una hora de reinicio a más de un año desde ahora se omite. El ledger
gana un evento `limit_reached` cuando el hecho se registra por primera vez; el mismo
hecho encontrado de nuevo no añade ninguno. El siguiente turno que tenga éxito borra
`limit`, y también lo borra un traslado a otra cuenta. Un resultado de cualquier otro
tipo nunca lo establece.

`POST /runs/{ref}/move` conserva la misma sesión. Necesita una sesión `stopped` o
`failed` cuya conversación esté en el home de su cuenta, y un perfil de destino de
la misma herramienta que aceptaría un lanzamiento bajo él (activo, del entorno de
este nodo, de una fuente autorizada). El motor copia esa única conversación, la
transcripción y sus archivos de subagentes y de resultados de herramientas, al home
de destino; nunca copia un inicio de sesión, un ajuste ni otra conversación. Después
revincula la fila de la ejecución, la fila en vivo y el ledger en una sola
transacción. La ejecución conserva su `run_ref` y su id de conversación del
proveedor; el ledger gana un evento `moved` cuyo detalle nombra ambos perfiles por
referencia y cuenta los archivos trasladados, y una sesión fallida conserva su
`reason`. El home de origen solo se lee. Un rechazo no escribe nada y elimina lo que
hizo el traslado:

- 409 para una sesión en ejecución, una sesión a la que se dieron secretos de vault,
  una credencial de repositorio, una credencial gestionada o un token de registro de
  paquetes (no se puede demostrar que lo que imprimió esté libre de ellos), una fila
  cuyo home no es propiedad de su perfil, un id de conversación ya vinculado a otra
  sesión bajo el destino, un destino que guarda una versión distinta de la
  conversación, un destino de otra herramienta, o un archivo que cambió mientras se
  trasladaba (reintenta);
- 422 para un enlace, un segundo nombre para un archivo o un archivo especial dentro
  de la conversación, y para la sesión de otra herramienta.

Una copia de la misma conversación que dejó en el destino un traslado anterior se
sustituye por la más reciente. No se inicia nada: el siguiente
`POST /runs/{ref}/resume` es el ordinario, de modo que le aplican la política, los
presupuestos y las aprobaciones del perfil de destino. Una sesión que todavía no
tiene conversación se traslada sin nada que llevar y vuelve a empezar en el destino.

`GET /runs/{ref}/handoff` y `POST /runs/{ref}/handoff` continúan en otra herramienta,
donde no existe reanudación nativa. Leen la conversación almacenada de una sesión de
Claude Code, Codex u OpenCode (una sesión de Grok responde 422). La
sesión puede estar `stopped`, `failed`, `running` o `idle`; una que no ha empezado
responde 409. La vista previa lee una sesión en ejecución tal como está. El POST
detiene primero una sesión en ejecución, como lo hace `POST /runs/{ref}/stop`, y lee
su conversación cuando su herramienta ha terminado. Toda negativa que no necesita la
detención (el perfil de destino, los secretos de vault, una credencial de repositorio)
llega antes de ella, y una negativa posterior dice que la sesión se detuvo y que
puede reanudarse. Codex se lee de su rollout y
OpenCode con su propio `opencode export`, ejecutado una vez y sin conexión bajo el
perfil de la sesión. La vista previa se genera a partir de la conversación almacenada
sin un modelo, de modo que la persona pueda revisarla y editarla, y cada lectura de
ella se registra en el registro de auditoría como `sessions.run.handoff_preview`. El
POST inicia una sesión nueva en el perfil elegido, en el mismo workspace y con la
misma plantilla, cuyo primer turno es el `summary` revisado (generado si falta) y la
ruta de la transcripción, escrita en el home de configuración del perfil de destino
con un nombre propio. La transcripción lleva los mensajes completos hasta 256 KiB
cada uno, las llamadas a herramientas y los resultados acortados, e indica cuántos
registros no pudo leer. La ejecución nueva informa `handoff_of`, y el ledger de la
original gana un evento `handed_off`. La respuesta lleva `summary_state`:

| `summary_state` | Significado |
|---|---|
| `delivered` | El primer turno llegó a la sesión nueva. |
| `not_delivered` | No llegó. `first_turn` contiene el texto que enviar. |
| `unknown` | Se intentó y no se confirmó el resultado; comprueba antes de volver a enviar `first_turn`. |
| `waits_for_approval` | El lanzamiento queda retenido para una persona (202); no se envía ningún primer turno automáticamente. |

`first_turn` está presente solo cuando el estado no es `delivered`, porque nombra la
ruta del archivo adjunto. La conversación de origen se rechaza con 409 cuando a su
sesión se le dieron secretos de vault, una credencial de repositorio, una credencial
gestionada o un token de registro de paquetes, porque un traspaso la envía a otro
proveedor. Se rechaza con 422 por encima de 256 MiB o cuando contiene un registro
mayor de 32 MiB.

### Opción de worktree

`POST /runs` admite el booleano opcional `worktree`. Si es true y `workspace_ref`
nombra un workspace registrado que es la raíz de un repositorio Git, la sesión
trabaja en un worktree y una rama nuevos de ese repositorio (`workspace_path` es el
worktree y la ejecución informa `worktree_branch`). Ausente, null o false conserva el
comportamiento actual. El motor responde 422 para un workspace que no sea un árbol de
trabajo Git o que no sea la raíz del repositorio, que no tenga commit, que sea de solo
lectura o tenga carpetas de solo lectura, cuya configuración Git nombre un filtro o
incluya un archivo; también para un aislamiento no nativo y para un lanzamiento sin
workspace. Responde 503 cuando el nodo no tiene directorio de worktrees.
`POST /runs/{ref}/resume` vuelve al mismo worktree.

`POST /runs/{ref}/cleanup` admite un cuerpo opcional `{"discard_worktree": true}`;
sin cuerpo, es la llamada de siempre, y el servidor sigue aceptando cualquier cuerpo:
solo un `true` explícito confirma. Una sesión con worktree se libera cuando su rama
está fusionada en la rama actual del workspace, el worktree está en esa rama y no
tiene archivos sin commit. Si no, la llamada se rechaza con 409 (trabajo sin
fusionar, HEAD separado o un worktree que el nodo no puede alcanzar) y la ejecución
queda detenida. Entonces puede repetirse con `discard_worktree` para eliminar de todos
modos el worktree y la rama, o, en el caso de un worktree inaccesible, para liberar la
sesión y dejar el worktree donde está. El evento `cleaned` del ledger indica qué
ocurrió con el worktree, junto con la punta de la rama.

### Empezar desde un issue o un pull request de GitHub

`POST /runs` acepta una cadena opcional `source_url`: la página de un issue o de un pull request de GitHub (`https://github.com/<owner>/<repo>/issues/<n>` o `/pull/<n>`; se ignoran una query, un fragmento y los `/files` o `/commits` de un pull request). Implica `worktree`, así que necesita un workspace registrado que sea la carpeta superior de un repositorio git, y la rama se nombra según el elemento, `olivares/issue-<n>-<suffix>` u `olivares/pr-<n>-<suffix>`. La ejecución informa de `source_url` en una forma canónica, y la consola y `olivares session show` enlazan de vuelta a ella. Un valor que no es una página así, nombra otro host o llega junto con `repository_url` responde 400. El worktree parte del commit actual del workspace, también para un pull request.

`GET /source-items?workspace_ref=<ref>&url=<page>` lee el elemento para un inicio: responde `url`, `kind` (`issue` o `pull_request`), `number`, `title` y `body` (como máximo 32 KiB). Requiere `sessions:run:write` y administración del tenant, igual que una credencial de repositorio para una sesión. El motor lee el elemento con el vínculo de repositorio de GitHub aprobado que lista el repositorio para ese workspace, usando un token de instalación que puede leer issues y pull requests y nada más, y lo revoca después. Responde 422 cuando ningún vínculo así lista el repositorio, 404 cuando el elemento no existe o la credencial no puede verlo, 503 cuando el host falla o el nodo no tiene custodia de host Git, y nunca lleva el texto de error propio del host. `olivares session start --from <page>` y el campo de issue o pull request de GitHub de la consola leen primero el elemento, así que una página que no se puede leer no deja ninguna sesión atrás, y envían su título y su cuerpo como primer mensaje.

### Las carpetas del servidor

Una persona que administra carpetas (`sessions:workspace:admin`) registra una carpeta
del servidor para sus personas, en Olivares AI Community y superiores. En la consola es
**Archivos › Añadir carpeta**; la carpeta que muestra Archivos tiene **Cambiar nombre** y
**Quitar**. Cada persona del servidor que puede leer carpetas la encuentra en Archivos y
en **Nueva sesión › Carpeta** (en Olivares AI Engineer y Business, las personas a las que
se concedió).

- `POST /workspaces` recibe `{"root_path": "/srv/contabilidad", "name": "contabilidad",
  "mount_mode": "rw"}` y responde 201 con la carpeta. `root_path` es la ruta absoluta de
  una carpeta que ya existe; `mount_mode` es `rw` (por defecto), `ro` o `write_no_delete`.
  El motor resuelve antes la ruta a su ubicación real, de modo que un enlace se juzga por
  adónde lleva, y guarda esa ubicación. Responde 400 para el directorio de datos del
  servidor, una carpeta que lo contiene, una carpeta dentro de una que el motor protege
  (la raíz de cuentas, los inicios de sesión de las herramientas de cada persona, un
  archivo del que el motor lee un secreto), una carpeta que contiene la carpeta de otra
  persona o está dentro de ella, y un enlace que lleva a cualquiera de ellas.
- `GET /workspaces?pagination=cursor` lista por páginas las carpetas que puede ver quien
  llama; `personal` es `true` en la carpeta propia de una persona (Mis archivos).
- `PATCH /workspaces/{ref}` con `{"name": "Contabilidad 2026"}` cambia el nombre de la
  carpeta; su ruta y sus archivos quedan como están. El nombre se recorta y tiene de 1 a
  200 caracteres, sin caracteres de control (si no, 400); la carpeta propia de una
  persona conserva su nombre (409). El cambio queda en el registro de auditoría como un
  evento `configure` con el nombre nuevo y el anterior.
- `DELETE /workspaces/{ref}` quita el registro y responde 200 `{"deleted": true}`; no se
  toca ningún archivo del servidor.

En la CLI son `olivares agent workspace add`, `ls`, `rename` y `rm-workspace`. En gRPC
son `ListFolders`, `RegisterFolder`, `RenameFolder` y `RemoveFolder` de
`olivares.api.v1.ControlPlane` ([referencia gRPC](/es/reference/grpc/)): cada una la
sirve en el motor su gemela REST, con los mismos rechazos, estado y registro.

### Traer las carpetas que tus herramientas ya usaban

`GET /workspace-candidates` lista las carpetas en las que ya trabajaban las herramientas de la cuenta con la que se ejecuta el motor, para que una primera ejecución no empiece vacía. Requiere administración de workspaces y solo lee: no se registra nada hasta que la persona registra una carpeta mediante `POST /workspaces`, que aplica las mismas comprobaciones que cualquier otra carpeta.

Lee el registro propio de cada herramienta sobre rutas de proyecto y fechas, nunca una credencial ni texto de conversaciones: el directorio `projects` dentro de `~/.claude` de Claude Code (solo nombres y fechas de modificación) y la primera línea de cada sesión bajo `~/.codex/sessions` de Codex, para su carpeta de trabajo. Una herramienta sin registros no aparece en la lista.

- `tools` tiene una fila por herramienta con registros: `tool`, `name` y `readable`. `readable: false` significa que sus registros existen pero no pudieron leerse; esa herramienta no añade carpetas y la persona añade las carpetas a mano.
- `folders` tiene una fila por carpeta y herramienta: `path`, `tool`, `last_used` (RFC 3339, UTC), `conversations` y `preselected`. Una carpeta queda preseleccionada cuando se usó en los últimos 30 días en al menos 3 conversaciones y no tiene `skip`.
- `skip` aparece cuando la carpeta no puede registrarse ahora: `missing`, `unreadable`, `outside_allowed_roots` (se solapa con una carpeta protegida del motor) o `already_registered`.

Los registros de Codex que se leen son las 5000 sesiones más recientes.

### Aprobar el comando de preparación de una carpeta

Un comando de preparación pertenece a la carpeta registrada, en el almacenamiento del
motor. Los archivos del repositorio y las variables de entorno no pueden cambiarlo.
Guardar y aprobar el comando no lo ejecuta; un inicio con worktree lo ejecuta, como se describe abajo.

- `PUT /workspaces/{ref}/setup-command` recibe `{"command":"npm ci"}`. Se conserva el
  texto UTF-8 exacto, incluidos los espacios en blanco; como máximo 8192 bytes, sin
  NUL. Una cadena vacía borra el comando. Requiere administración del workspace.
- `GET /workspaces/{ref}` devuelve `setup_command`, `setup_command_sha256` y, tras la
  aprobación, `setup_approval` con `sha256`, `actor` y `at`. `setup_approved` es true
  solo mientras esa aprobación cubra el texto actual. Tras una edición,
  `setup_approval` permanece como evidencia, así que comprueba `setup_approved`, nunca
  la presencia de `setup_approval`.
- `POST /workspaces/{ref}/setup-command/approve` recibe `{"sha256":"<reviewed hash>"}`.
  Requiere administración del workspace y rechaza una identidad de agente. El hash
  debe coincidir con el texto almacenado en ese momento; una edición concurrente
  devuelve 409. La aprobación y su entrada de auditoría
  `sessions.workspace.approve-setup` se confirman juntas.

Un inicio con worktree devuelve 409 cuando el comando no tiene una aprobación
coincidente, antes de crear ningún worktree. Su frase nombra el comando y el paso de
aprobación. Cambiar un solo carácter, incluidos los espacios en blanco, exige aprobar
de nuevo. La última aprobación permanece como evidencia; su hash debe ser igual a
`setup_command_sha256` para aplicarse, de modo que volver a fijar el comando a un
texto que ya se aprobó antes vuelve a aplicar esa aprobación. Quien pueda leer la
carpeta puede leer el comando, así que no pongas secretos en él.
`POST /runs` con `"no_setup":true` omite la preparación solo para ese inicio. Un
traspaso de una sesión que tiene un worktree inicia un worktree nuevo y necesita la
misma aprobación; no tiene opción para omitirla. Los inicios sin worktree conservan
su comportamiento actual.

Cuando el nuevo worktree existe y antes del primer turno de la sesión, el comando aprobado
se ejecuta una vez con `/bin/sh -c`, en la carpeta del worktree. Se ejecuta con el
confinamiento de la carpeta (el worktree y sus metadatos git) y en la red de la sesión. Llega
a la red de tu organización y a internet igual que la sesión, así que tu cortafuegos, tu
router o tu DNS debe permitir el registro de paquetes que necesite un instalador. No recibe
el entorno, las
credenciales, los directorios personales de la cuenta del proveedor ni los archivos de
credenciales de la sesión; su `PATH` es el de la sesión, por lo que encuentra los programas
de su perfil. Un código de salida distinto de cero o una detención al límite de tiempo detiene el inicio,
y el ledger de la ejecución registra un evento `worktree_setup` con la última salida del
comando. La solicitud espera hasta 20 segundos al comando. Un comando que termina en ese
tiempo responde como siempre: si falla, la respuesta es 422 y contiene la última salida.
Un comando que sigue en ejecución pasa a ser de la sesión: la respuesta es 201 con `state`
`pending`, el comando sigue ejecutándose bajo el confinamiento de la sesión y una solicitud
de detención lo termina. Su límite de tiempo es de 10 minutos. La primera entrada de la
sesión espera hasta 30 segundos a que el comando termine; después se rechaza con 409
(`session is not running`, `state=pending`) y quien la envía debe enviarla de nuevo. La consola
retiene el primer mensaje hasta que la sesión esté lista y lo envía entonces, así que un
mensaje enviado mientras corre un instalador llega después, nunca a una carpeta a medio preparar. Un comando que falla, llega al límite o se detiene deja
la ejecución en `failed` (`stopped` si fue una solicitud de detención) con el mismo evento y
la última salida; ninguna entrada llega a la herramienta. Un resume espera a que su comando
termine y conserva el límite de 20 segundos. En Linux, todo lo que el comando deje en ejecución se detiene cuando termina. En otras plataformas, el inicio se rechaza para no dejar procesos separados en ejecución. Los archivos que escribe se comprueban como los
que ya estaban: una configuración de agente del proyecto que pueda ejecutar programas o
redirigir el tráfico detiene el inicio.

El comando se ejecuta en el primer inicio de una sesión con worktree. Un inicio que espera
aprobación lo ejecuta cuando la aprobación le permite iniciarse. Reanudar después de una
preparación fallida lo ejecuta de nuevo antes de que se inicie la sesión; si no puede
aprobarse o completarse, la sesión no se inicia. Después de una preparación correcta,
reanudar nunca lo ejecuta de nuevo, incluso si falla un paso posterior del lanzamiento.
Si no se confirma la limpieza de procesos, resume se rechaza; detén los procesos
restantes y crea un worktree nuevo. `no_setup` omite la preparación para ese inicio y las reanudaciones posteriores. Una
ejecución de worktree de una versión anterior, antes de que se registrara el estado de
preparación, ejecuta en cambio una preparación aprobada una vez si nunca se inició.

Con la CLI, usa `olivares agent workspace setup <ref> --command 'npm ci'`, léelo con
`olivares agent workspace setup <ref>` y aprueba el hash mostrado con
`olivares agent workspace approve-setup <ref> --sha256 <hash>`.
`olivares session start --worktree --no-setup` omite la preparación una vez.

### Iniciar un worktree en un commit o una rama

Con `worktree`, `POST /runs` también admite `worktree_from`: un id de commit completo
(40 o 64 dígitos hexadecimales en minúsculas) o una rama local del repositorio del
workspace. El nuevo worktree y su propia rama nueva parten de ahí, en lugar de partir
del commit actual del workspace; la rama nombrada y el checkout del workspace no se
mueven. Así se abre el trabajo que nombra un traspaso, cuyo contenido puede incluir un
`branch` y un `sha` opcionales. Git resuelve el valor a un id de commit completo, y
solo se usa ese id. El motor responde 422, antes de crear nada, para un commit que el
repositorio no tiene, una rama que no existe, una expresión de revisión, un rango, una
opción y un `worktree_from` sin `worktree`. Si se omite, el lanzamiento parte del commit
actual del workspace como antes.

`GET /runs/{ref}/diff` lista las rutas que la rama del worktree de la sesión ha
cambiado desde que salió del commit actual del workspace (`base` es su base de
fusión, `head` la punta de la rama, ambos ids de commit completos; como máximo 200
rutas, `truncated` indica cuándo hay más). `GET /runs/{ref}/diff/file?path=` devuelve
el texto de una ruta en `base` y en `head`, vacío donde el archivo no existe. Lee los
objetos confirmados de Git con comandos plumbing, así que no incluye las ediciones sin
commit, y requiere el mismo permiso que leer la ejecución. Mantiene las reglas de
archivos propias del workspace: una ruta fuera de las subrutas permitidas no se lista y
responde 404; un workspace cuya postura DLP deniega responde 403 (y la lectura se audita
como una lectura de archivo de workspace); y un archivo mayor de 16 MiB responde 413.
Una sesión sin worktree y una ejecución de otro tenant responden 404; una rama que ya
no existe, o que no comparte historia con el workspace, responde 409. `worktree_from`
también responde 422 para un id de commit que ninguna rama, tag o rama remota del
repositorio contiene.

Un comentario sobre una línea de ese diff vuelve al agente como su siguiente mensaje, por `POST /runs/{ref}/input` como cualquier otra entrada. Añade `review_comment` (`path`, una `line` desde 1 y el `side`: `original` para el archivo en `base`, `modified` para el archivo en `head`) para indicar el lugar. Un lugar mal formado, o enviado junto con `attachments`, responde 400 y no envía nada. Cuando la entrada se acepta, el ledger registra `sessions.run.review_comment` con la ejecución, la ruta, la línea y el lado; el comentario en sí es el mensaje que recibió la herramienta y no se copia al ledger. `olivares session diff <session>` imprime el mismo diff como diff unificado.

Reconectar tras un attach cortado es `GET …/attach?from={last+1}` sobre el **mismo**
proceso vivo. Tras una pérdida de proceso, attach indica que la sesión no está viva.
Resume arranca una generación nueva. Reconnect no inventa un proceso de recambio
(SDD R04).

### Configuración de agente que lleva un repositorio

Un repositorio clonado puede llevar configuración de agente que ejecuta un programa o
redirige el tráfico. El motor la trata como entrada no confiable cuando una sesión
comienza en una carpeta. Lee los archivos siguientes, nunca los ejecuta, y recoge
solo las claves indicadas. Un valor vacío (`{}`, `[]`, `""`, `false`, `null`) no
configura nada y no se marca.

| Herramienta | Archivo | Se marca |
| --- | --- | --- |
| Claude Code | `settings.json` y `settings.local.json` en la carpeta `.claude` | `hooks`, `apiKeyHelper`, `statusLine`, `mcpServers`, `enableAllProjectMcpServers`, `enabledMcpjsonServers`, `awsAuthRefresh`, `awsCredentialExport`, `otelHeadersHelper`, `fileSuggestion`, `enabledPlugins`, `extraKnownMarketplaces` y las entradas de `env` con un nombre de los listados en la última fila |
| Claude Code | `.mcp.json` | `mcpServers` |
| Codex | `.codex/config.toml` | `hooks`, `notify`, `mcp_servers`, `model_providers`, `otel`, cualquier `*_base_url` de nivel superior y las entradas de `shell_environment_policy.set` con un nombre de los listados en la última fila; las mismas claves bajo `profiles.<name>` |
| Antigravity | `.gemini/settings.json` | `hooks`, `mcpServers`, `toolDiscoveryCommand`, `toolCallCommand`, `proxy`, `tools.discoveryCommand`, `tools.callCommand`, `mcp.serverCommand`, `telemetry.otlpEndpoint` |
| Antigravity | `.gemini/.env`, `.env` | las entradas con un nombre de los listados en la última fila |
| Cursor CLI | `cli.json` en la carpeta `.cursor` | `permissions`, `approvalMode`, `autoAcceptWebSearch` |
| Cursor CLI | `mcp.json` en la carpeta `.cursor` | `mcpServers` |
| Cursor CLI | `hooks.json` en la carpeta `.cursor` | `hooks` |
| Cursor CLI | `settings.json` y `settings.local.json` en la carpeta `.claude`, porque Cursor también carga los hooks de los ajustes de proyecto de Claude Code | solo `hooks`; las demás claves de esos archivos pertenecen a Claude Code |
| OpenCode | `opencode.json`, `opencode.jsonc` | toda clave de primer nivel salvo `$schema`, `theme`, `keybinds`, `logLevel`, `model`, `small_model`, `username`, `share`, `autoupdate`, `snapshot`, `layout`; todo token `{file:…}` y `{env:…}` en cualquier parte del texto, con cada `{file:}` ligado al sha256 del archivo que nombra |
| OpenCode | `.opencode/` | la carpeta entera: cada archivo por su sha256 (un enlace dentro de la carpeta, por su destino), salvo su propio `.gitignore`; su `opencode.json` y su `opencode.jsonc` como en la fila anterior, con los `{file:}` leídos desde `.opencode/` |
| Nombres de entorno | | `NODE_OPTIONS`, `NODE_EXTRA_CA_CERTS`, `NODE_TLS_REJECT_UNAUTHORIZED`, `LD_PRELOAD`, `LD_LIBRARY_PATH`, `LD_AUDIT`, `DYLD_INSERT_LIBRARIES`, `BASH_ENV`, `PATH`, `PYTHONPATH`, `GIT_SSH_COMMAND`, `GIT_EXTERNAL_DIFF`, `SSL_CERT_FILE`, `CLAUDE_CODE_SHELL_PREFIX`, `ANTHROPIC_CUSTOM_HEADERS`, `AWS_ENDPOINT_URL*` y cualquier nombre que termine en `_BASE_URL`, `_API_BASE`, `_ENDPOINT` o `_PROXY` (`NO_PROXY` solo restringe un proxy y no se marca) |

Antes de aprobar `.opencode/`, revisa su `package.json` y ejecuta allí `OpenCode=1.19.4; npm install --ignore-scripts --save-exact @opencode-ai/plugin@"$OpenCode"`. La versión del paquete corresponde a OpenCode 1.19.4; los scripts de instalación permanecen desactivados. Se requieren `node_modules/` y un `package-lock.json` cuya raíz incluya `@opencode-ai/plugin` y todas las dependencias declaradas. De lo contrario, la sesión se rechaza con una indicación de instalar las dependencias. El árbol instalado forma parte del hash aprobado; cualquier cambio requiere otra aprobación.

Un archivo que existe pero no se puede leer en su formato (JSON o TOML no válido,
de más de 1 MiB, anidado a más de 64 niveles, o que no es un archivo regular) cuenta
como marcado, porque no se puede demostrar que sea seguro. En TOML, cada segmento de
una clave con puntos o de un encabezado de tabla es un nivel, como en el documento
analizado, y se suma a los corchetes que lo rodean: un encabezado de 30 segmentos
sobre 35 tablas en línea anidadas son 65 niveles. Una vez que un archivo tiene un
encabezado `[[array]]`, los segmentos de encabezado cuentan el doble, porque cada uno
puede nombrar un array y su elemento. Un archivo demasiado grande se somete a hash
completo en cada comprobación, salvo un archivo de OpenCode, que se rechaza tras la lectura acotada para su análisis. Una carpeta sin nada marcado se inicia como antes.

- `GET /workspaces/{ref}/project-config` lista las claves marcadas por archivo, con
  sus valores (una contraseña dentro de una URL se enmascara), y el `sha256` exacto de
  esa parte marcada, sobre los archivos de todas las herramientas de arriba; además devuelve
  `approved` y la última `approval`. Lee la propia carpeta; un worktree iniciado desde
  otro commit puede llevar archivos rastreados distintos, y su rechazo nombra su propio
  hash.
- `POST /workspaces/{ref}/project-config/approve` recibe `{"sha256":"<reviewed hash>"}`,
  requiere administración del workspace y rechaza una identidad de agente. La
  aprobación almacena quién, cuándo y el hash, con una entrada de auditoría
  `sessions.workspace.approve-project-config` en la misma transacción.

Un inicio o una reanudación de una herramienta que lee un archivo marcado devuelve 409,
a menos que la aprobación almacenada sea igual al hash actual. Cambiar un solo carácter
de un valor marcado, o añadir o quitar una clave marcada, exige aprobar de nuevo;
cambiar claves que no están marcadas, no. No hay opción para omitir la comprobación.

Hay configuración que un hash no puede ligar, así que ninguna aprobación permite que una
sesión la use. Su entrada lleva un motivo `refused`, y todo inicio o reanudación de esa
herramienta devuelve 409 hasta que la configuración se cambie o se quite, sea cual sea
la aprobación: un archivo de OpenCode con un token `{env:…}`; un archivo de OpenCode que no es JSONC válido; un `{file:…}` que nombra
un archivo fuera de la carpeta, bajo `~`, en una ruta absoluta o con espacios alrededor de su ruta, o uno que
no es un archivo regular de 1 MiB como máximo; los `{file:…}` que juntos nombran más de 8192 archivos o 64 MiB; contenido expandido por sustitución de más de 64 MiB; una clave `plugin` o `instructions` no vacía; un archivo de OpenCode de más de 1 MiB o que no es un archivo regular;
un `opencode.json(c)` o un `.opencode` que es un enlace fuera de la carpeta; un `.opencode` que no es una carpeta; y una
carpeta `.opencode/` de más de 8192 entradas, 64 MiB o 1024 carpetas, o con un enlace
hacia fuera, un bucle de enlaces, una entrada no regular o una carpeta o un archivo que la comprobación no puede
leer.

Una sesión de Claude Code que lleva los hooks del motor se lanza con
`--setting-sources ""`; en Claude Code 2.1.299 esa sesión no carga ningún archivo de
ajustes de proyecto ni local, ni ningún `.mcp.json` de proyecto, así que ese inicio no
se rechaza. Un lanzamiento de Claude Code sin los hooks del motor (control remoto, o un
motor sin endpoint de hooks) lee esos archivos y se comprueba. Codex respeta
`.codex/config.toml` solo para un proyecto de confianza en su home de cuenta, e ignora
el archivo de un proyecto no confiable; el motor no puede preguntarle a la herramienta,
así que comprueba ese archivo y una persona lo aprueba una vez. Antigravity comparte
la estructura de configuración `.gemini`, por lo que el motor comprueba `.gemini/settings.json`
y `.gemini/.env` buscando las mismas claves (`tools.discoveryCommand`, `hooks`, `mcpServers`
y la URL base). También carga archivos de carpetas superiores, que esta comprobación no lee.

Con la CLI, usa `olivares agent workspace project-config <ref>` para leerla y
`olivares agent workspace approve-project-config <ref> --sha256 <hash>` para aprobar.

## Git en el terminal de una persona (Olivares AI Community)

Cada git que ejecuta el terminal de una persona es el guardián: el programa del motor, que ocupa el lugar de `git` en el `PATH` del terminal y, en el espacio de nombres de montaje del terminal, se monta sobre el git real y sobre el git de la ruta de ejecución de Git (el que Git lanza para un submódulo, un hook o un push a un repositorio del servidor). El guardián solo ejecuta el git real en un repositorio cuya configuración no tiene ninguna clave capaz de ejecutar un programa o enviar credenciales a otro sitio y que no tiene hooks, o cuya configuración y hooks la persona aceptó tal como están ahora. Rechaza entero cualquier otro repositorio y nombra el repositorio, cada clave con su archivo, cada hook y el comando que lo acepta:

```text
fatal: the repository at '/srv/projects/app/.git' is not accepted on this server: its git configuration or hooks can run a program or send credentials elsewhere (filter.lfs-x.clean in /srv/projects/app/.git/config)
Nobody has accepted them as they are now (an agent or another person may have written them):
	filter.lfs-x.clean in /srv/projects/app/.git/config
Read them, and if you trust them, accept the repository from your own computer or the console:
	olivares git trust '/srv/projects/app/.git'
```

Las claves que por sí solas nombran un programa (`core.pager`, `core.editor`, `core.sshCommand`, `core.fsmonitor`, `credential.helper` y otras de la misma clase) reciben, en el ámbito del comando, los valores propios de la persona. Los hooks de un repositorio aceptado se ejecutan desde una copia que el guardián comprobó; en una carpeta que otras personas pueden escribir no se ejecuta ningún hook, como antes. En un host sin espacio de nombres de montaje para el terminal, el guardián solo va primero en el `PATH`, y el motivo de confinamiento del terminal lo dice. El git del motor en una carpeta pasa por el mismo guardián, sin hooks; el git de una sesión se ejecuta en su confinamiento, sin red. Esto cubre Git ejecutado a través de Olivares AI; Git ejecutado a mano fuera de Olivares AI sobre los mismos archivos no está cubierto.

Una aceptación es solo de la persona y se guarda junto a su carpeta personal, donde solo escribe el motor; cualquier cambio posterior en la configuración o en los hooks la anula. Solo acepta una persona con sesión iniciada: un token de API, la credencial de una sesión, una credencial delegada y un agente se rechazan con `403 git_trust_person_only`, y se aplica la verificación adicional del terminal. Las rutas también responden bajo `/runs/{ref}/git-trust` para la carpeta propia de una sesión:

- `GET /workspaces/{ref}/git-trust?path=<directory>`
- `POST /workspaces/{ref}/git-trust` `{"path":"<directory>","digest":"<digest>"}`
- `DELETE /workspaces/{ref}/git-trust?path=<directory>`

`GET` no cambia nada; `POST` responde `409 git_repository_changed` si el repositorio cambió desde que se leyó, y `409 git_repository_cannot_be_accepted` si su configuración incluye otro archivo. En la CLI: `olivares git trust <path>` (y `--undo`); en la consola: **Aceptar un repositorio Git…** en el menú del terminal.

## Transporte (Olivares AI Community)

Cada CLI oficial se lanza en el transporte que necesita su propia forma de operate, y
`cliruntime.LaunchTransport` declara cuál. Hoy las tres formas son protocolos stdio,
así que el composition root conecta `sessions.NewProcRunner()`: stdin, stdout y stderr
son tuberías y siguen siendo flujos distintos.

**Claude Code rechaza un terminal en stdin.** Su forma `--print` con stream-json
responde `Error: Input must be provided either through stdin or as a prompt argument
when using --print` y sale con código 1 sin un solo marco de protocolo. El app-server
de Codex y el agente stdio de Grok hablan JSON-RPC sobre los mismos flujos. Un terminal
es lo que necesitaría una forma interactiva; `sessions.NewPTYRunner()` sigue disponible
en Linux para eso, con stdin/stdout en un PTY local en crudo y stderr en una tubería.
Ninguno de los dos ejecuta aislamiento de contenedor ni de sandbox. Un host con podman o
Docker añade un runner de contenedor para `isolation=container` en la forma stdio;
sandbox sigue rechazado (véase
[Topología 4](/es/how-to/run-claude-code-with-olivares/#topología-4--olivares-ai-nativo-claude-en-un-contenedor-por-sesión)).

El contrato de driver vive en `modules/sessions/cliruntime`. Clases: `claude`,
`codex`, `grok`. La conformidad corre siempre contra un fake en proceso y contra un peer
local en ambos transportes. Cuando `claude` / `codex` / `grok` están en PATH, una batería
aparte ejercita todo el contrato contra el binario real (lanzar, attach, input, salida,
reconectar, detener, reanudar) y no envía ningún turno de modelo: cada handshake es un
handshake de protocolo, y cada lanzamiento obtiene un HOME y un home de configuración
nuevos.

## Relacionado

- [Operar una sesión de proveedor](/es/how-to/operate-provider-sessions/)
- [Módulo II — operación en vivo](/es/reference/modules/ii-sessions/)
- [Conectar Claude Code](/es/how-to/connect-claude-code/)
- [OpenAPI beta](/reference/api-beta/)

## Asistencia de IA en los commits de Git

`GET /v1/m/sessions/git-attribution-settings` devuelve por defecto `{"ai_attribution":"off"}`. Los administradores de sesiones pueden hacer `PUT` del mismo objeto con `off`, `assisted-by` o `co-authored-by`; los cambios se auditan. Un ajuste explícito de la organización prevalece sobre los valores por defecto de las plantillas. Las plantillas University y Studio ponen `settings.ai_attribution` en `assisted-by` cuando la organización no ha elegido ningún ajuste.

Los commits del panel de Git de la sesión y de la ruta de publicación mantienen a la persona con sesión iniciada como autora y como committer. Cuando la atribución está activada, añaden un único trailer `Assisted-by: <tool> (<model>)` o `Co-authored-by: <tool> (<model>)` a partir de la herramienta y el modelo registrados de la sesión. Si un lanzamiento no eligió modelo, se usa el modelo que consta en su transcripción legible; un modelo desconocido rechaza el commit. Con la atribución desactivada, no se añade ningún trailer de asistencia. Se rechazan los mensajes que contienen líneas de sign-off: solo la persona humana que envía puede certificar un DCO fuera de esta operación de commit de sesión. Los demás trailers del mensaje, incluidos los coautores humanos, se conservan; un trailer de asistencia existente para la misma herramienta y modelo no se duplica. Estos ajustes rigen los commits de la consola y de la ruta de publicación, no los comandos Git arbitrarios que una persona ejecute por separado.
