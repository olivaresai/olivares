---
title: Herramientas compatibles y profundidad de integración
description: Qué puede hacer cada herramienta en Olivares AI, sus límites y recetas para trabajar en paralelo y revisar antes de entregar.
---

Elige una herramienta según la integración que necesites. Que una herramienta sea visible en el
inventario no significa que tenga una conversación gestionada. Estas tablas describen los
adaptadores de Olivares AI entre ediciones (las definiciones de columnas indican qué capacidades
pertenecen a Olivares AI Community o a Olivares AI Engineer); una versión instalada puede ser
anterior a un adaptador listado.
Empieza por [Tu primera hora](/es/how-to/first-hour/) y después
[opera una sesión de proveedor](/es/how-to/operate-provider-sessions/).

## Conversaciones gestionadas

**Sí** significa que existe un adaptador de Olivares AI; la herramienta aún debe estar instalada,
con sesión iniciada o vinculada a un proveedor, y lista en el host del motor.
**Hooks** significa los hooks de política de llamadas a herramientas de Olivares AI dentro de la
herramienta.
**Aprobaciones** significa que el controlador gestionado puede detener una llamada a una herramienta
para que alguien decida; no significa que cada acción bajo cada preajuste de permisos pida permiso.
**MCP** significa la entrega del **servidor MCP de sesión** gobernado de Olivares AI (Community),
sujeto a sus concesiones y, en las herramientas ACP, al soporte anunciado de MCP por HTTP; los
**servidores MCP gestionados por el administrador** están en **Engineer**.
**Skills** (**Engineer**) significa la entrega de skills fijados del catálogo en la carpeta de
descubrimiento de la herramienta para una conversación nueva. La entrega requiere confinamiento
nativo del sistema de archivos; los lanzamientos en contenedor no pueden recibir skills asignados.
No promete que un skill se ejecute.
**Ventanas de uso de la cuenta** significa que las ventanas de límite de 5 horas y semanales de
tus propias cuentas se muestran en **Community**; la **página de Uso** completa, las cuotas y los
límites de cuentas compartidas están en **Engineer**.

| Herramienta (`--tool`) | Profundidad | Sesión gestionada | Hooks | Aprobaciones | MCP | Skills | Reanudar | Traspaso de conversación | Ventanas de uso de la cuenta |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Claude Code (`claude`) | Flujo nativo + hooks | Sí | Sí | Sí | Sí | Sí | Sí | Sí | Sí, cuando se informa |
| Codex (`codex`) | Servidor de aplicación nativo | Sí | No | Sí | Sí | Sí | Sí | Sí | Sí, cuando se informa |
| Grok Build (`grok`) | ACP | Sí | No | Sí | Sí | Sí | Negociada | No | No |
| OpenCode (`opencode`) | ACP | Sí | No | Sí | Sí | Sí | Negociada | Sí | No |
| Cursor CLI (`cursor`) | ACP | Sí | No | Sí | No | No | Negociada | No | No |
| Antigravity (`antigravity`) | ACP (registro ACP, driver genérico) | Sí | No | Sí | Sí | Sí | Negociada | No | No |
| Mistral Vibe (`mistral-vibe`) | ACP (registro ACP, driver genérico) | Sí | No | Sí | No | No | Negociada | No | No |
| Muse Code (`muse-code`) | ACP (registro ACP, driver genérico) | Sí | No | Sí | Sí | No | Negociada | No | No |
| Qwen Code (`qwen-code`) | ACP (registro ACP, driver genérico) | Sí | No | Sí | Sí | No | Negociada | No | No |
| Kimi Code (`kimi-code`) | ACP (registro ACP, driver genérico) | Sí | No | Sí | Sí | No | Negociada | No | No |
| GLM Agent (`glm-agent`) | ACP (registro ACP, driver genérico) | Sí | No | Sí | Sí | No | Negociada | No | No |
| GitHub Copilot (`github-copilot`) | ACP (registro ACP, driver genérico) | Sí | No | Sí | Sí | No | Negociada | No | No |

Qwen Code, Kimi Code, GLM Agent y GitHub Copilot son paquetes npm del registro ACP: se ejecutan con el Node.js del host, en el rango que cada paquete declara en su package.json (`engines`); un Node.js fuera de él se rechaza indicando ese rango. Muse Code, Antigravity y Mistral Vibe son programas propios. Qwen Code, Mistral Vibe, Kimi Code y GLM Agent pueden ejecutarse con un proveedor vinculado en Olivares AI (**Herramientas → Claves de API**): Qwen Code con una clave de OpenAI, un endpoint compatible con OpenAI o un modelo local (Ollama); Mistral Vibe con una clave de Mistral o compatible con OpenAI; Kimi Code con una clave de Kimi Code, de Anthropic o compatible con OpenAI; GLM Agent con una clave de Z.ai, compatible con OpenAI o compatible con Anthropic. GitHub Copilot inicia sesión a través de Olivares AI con un código de dispositivo de github.com. Muse Code solo se ejecuta con el inicio de sesión que ya guarda el directorio personal de su perfil: iniciar su sesión a través de Olivares AI aún no está en esta versión. Sin un proveedor vinculado, un inicio de sesión a través de Olivares AI ni un inicio de sesión en ese directorio, Muse Code, Qwen Code, Mistral Vibe, Kimi Code y GitHub Copilot se niegan a abrir una sesión y piden un inicio de sesión. GLM Agent abre una sesión sin él: su clave es entonces la que `glm-acp-agent --setup` guarda en ese directorio.

ACP es el Agent Client Protocol. Reanudar usa la capacidad de reanudar/cargar que anuncia la
herramienta; una herramienta sin la capacidad necesaria se niega en lugar de iniciar en silencio una
conversación nueva. Claude Code y Codex usan sus identificadores nativos de sesión e hilo. Un
traspaso exporta la conversación almacenada como contexto para una sesión nueva; no transfiere el
razonamiento privado ni las credenciales de la herramienta original. La conversación de origen debe
estar disponible en el directorio personal autorizado de la herramienta.

Las ventanas de uso son límites de la cuenta, distintos de las observaciones de tokens y de coste por
sesión. Un valor ausente es desconocido, nunca cero. La entrega de skills de Cursor no es compatible
porque el contrato de descubrimiento del CLI y su directorio de inicio de sesión no se pueden
combinar de forma segura con el adaptador actual. Cursor tampoco tiene entrega de MCP de sesión
gobernado.

## El confinamiento depende de la conexión

Cada sesión se ejecuta en un espacio de nombres de red propio detrás del proxy de sesión, con un
filtro de sockets, y también una terminal abierta en una carpeta. Llega a la red de tu organización
y a internet como llegaría este servidor (por cualquier protocolo cuando el motor dispone de `/dev/net/tun` y `pasta` o `slirp4netns`; solo HTTP y HTTPS a través del proxy de sesión en un host o contenedor sin `/dev/net/tun`), y nunca al loopback propio de este
servidor, a sus propias direcciones ni al servicio de metadatos de la nube (169.254.169.254), salvo
los endpoints que declara su lanzamiento (la pasarela de inferencia de este servidor, un registro de
proveedor o un registro de paquetes en este servidor); no abre ningún socket Unix. Un servidor que no
puede dar a una sesión este límite no la inicia. La tabla indica qué hosts del proveedor o del
fabricante declara el proxy de sesión para una sesión: allí comprueba la credencial y escribe una
clave custodiada en el servidor en lugar del token de la sesión. No es una afirmación de aislamiento
completo del sistema de archivos. El aislamiento por contenedor es una opción distinta, con la red
propia del entorno de contenedores.

| Herramienta | Sesión con clave de proveedor | Sesión con cuenta de la herramienta |
| --- | --- | --- |
| Claude Code | Sí, endpoint vinculado | Sí, los hosts documentados por el fabricante; una sesión de Remote Control, y una cuya inferencia pasa por la pasarela de este servidor, no declaran ningún host del fabricante |
| Codex | Sí, endpoint vinculado | Sí, los hosts documentados por el fabricante |
| Grok Build | Sin vinculación de clave de proveedor | Sin hosts declarados; sus hosts no están medidos |
| OpenCode | Sí, endpoint vinculado; solo evidencia de inventario | Sí, hosts de inicio de sesión del proveedor de modelos reconocido |
| Cursor CLI | Sin vinculación de clave de proveedor | Sí, hosts declarados por el fabricante; aún no se ha medido ningún turno con sesión iniciada detrás del proxy |
| Antigravity | Sí, endpoint de Google con clave custodiada en el servidor | Sin hosts declarados; sus hosts no están medidos |
| Mistral Vibe | Sí, endpoint vinculado | Sin hosts declarados; sus hosts no están medidos |
| Muse Code | Sin vinculación de clave de proveedor | Sin hosts declarados; sus hosts no están medidos |
| Qwen Code | Sí, endpoint vinculado | Sin hosts declarados; sus hosts no están medidos |
| Kimi Code | Sí, endpoint vinculado | Sin hosts declarados; sus hosts no están medidos |
| GLM Agent | Sí, endpoint vinculado | Sin hosts declarados; sus hosts no están medidos |
| GitHub Copilot | Sin vinculación de clave de proveedor | Sin hosts declarados; sus hosts no están medidos |

Las sesiones con clave de proveedor de las ocho herramientas vinculadas arriba (y el controlador heredado `gemini-cli`) fijan el encabezado de credencial (`Authorization`, `X-Api-Key`, `X-Goog-Api-Key`, `Api-Key`, además de comprobaciones de consulta `?key=`) al token de la sesión, y el proxy sustituye la clave custodiada en el servidor solo en el endpoint vinculado. OpenCode rechaza
un lanzamiento con cuenta cuyo modelo no identifica hosts de proveedor compatibles. Una sesión
descarga dependencias y llega a los remotos de git por la red de tu organización; publicar en la
forja de la organización con su credencial pasa por la vía de publicación del lado del servidor. Un
worktree de git separa los cambios pero comparte los metadatos del repositorio; no es un sandbox de
seguridad.

## Servicios de modelos e integraciones más ligeras

Las demás herramientas que menciona el README no aportan todas un agente gestionado. En esta tabla,
**No** se aplica a las funciones gestionadas por Olivares AI, no a las que una herramienta
independiente pueda ofrecer por sí misma.

| Herramienta | Profundidad | Sesión gestionada | Hooks / aprobaciones | MCP de sesión | Skills | Reanudar | Traspaso | Ventanas de uso | Confinamiento de sesión |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Ollama | Servicio de modelos local instalable; se usa mediante Codex u OpenCode | No | No | No | No | No | No | No | No |
| llama.cpp (`llama-cpp`) | Iniciar/detener un servidor de modelos instalado | No | No | No | No | No | No | No | No |
| vLLM (`vllm`) | Iniciar/detener un servidor de modelos instalado | No | No | No | No | No | No | No | No |
| OpenHands | Conector / inventario | No | No | No | No | No | No | No | No |
| Otros agentes de CLI | Sin adaptador genérico de sesión gestionada | No | No | No | No | No | No | No | No |

Una conexión a un modelo local hereda las capacidades del agente que la usa. Elige el endpoint
accesible y el modelo probado en **Herramientas → Claves de API**; Ollama no necesita clave. Consulta
[Añadir un proveedor](/es/how-to/add-a-provider/).

## Receta: poner a competir a tres agentes en una tarea

Úsala cuando quieras tres soluciones independientes. Pagas tres ejecuciones. En el host del motor,
inicia sesión con `olivares login` y comprueba después `olivares tool ls` y
`olivares tool providers`. Instala Claude Code, Codex y OpenCode e inicia sesión en ellos en
**Herramientas de IA**, o configura sus proveedores. Con varias cuentas, añade
`--account <account-name>` a cada inicio. Los lanzamientos con clave de proveedor que necesitan un
modelo también necesitan un valor predeterminado guardado o `--model <tested-model-id>`.

Usa la carpeta superior de un repositorio git limpio con al menos un commit. Sustituye
`/path/to/project` más abajo por su ruta **en el host del motor**. Todos los worktrees deben partir
del mismo commit; estos inicios no llevan prompt, así que nada se edita antes de que existan los tres
worktrees. Aprueba primero el comando de configuración de una carpeta si lo tiene. Con Compose,
ejecuta los comandos dentro del contenedor del motor como se describe en
[Operar una sesión de proveedor](/es/how-to/operate-provider-sessions/).

```sh
olivares session start /path/to/project --tool claude --name race-claude --worktree --permission supervised
olivares session start /path/to/project --tool codex --name race-codex --worktree --permission supervised
olivares session start /path/to/project --tool opencode --name race-opencode --worktree --permission supervised
```

Elige nombres sin usar. Define una tarea con una comprobación de aceptación observable y envíala a
cada sesión. `--detach` vuelve tras la aceptación para que los turnos se puedan solapar.

```sh
prompt='Fix the failing parser case. Reproduce it first, make the smallest fix, run the affected tests, and report the commands and results. Do not commit or push.'
olivares session send race-claude "$prompt" --detach
olivares session send race-codex "$prompt" --detach
olivares session send race-opencode "$prompt" --detach
```

Abre **Sesiones** y su vista en paralelo para seguir las conversaciones y responder a las
aprobaciones. O usa `olivares session follow <name>` en terminales separados. Cuando termine cada
turno, compara `olivares session diff <name>`, la evidencia de las pruebas y el coste de la sesión.
Elige una solución por su corrección y su mantenibilidad. Detén las demás con
`olivares session stop <name>`; al detenerlas se conserva su trabajo para la revisión. No descartes un
worktree perdedor hasta haber comprobado si hay trabajo útil sin confirmar. Esta receta usa inicios
separados; no requiere un comando de fan-out ni fusiona automáticamente al primer agente que termine.

## Receta: revisar y entregar la solución elegida

Por ejemplo, si gana `race-codex`:

1. Inspecciona `olivares session diff race-codex`. En la consola, abre el archivo modificado y envía
   un comentario de línea de vuelta a esa conversación, o envía una petición concreta con
   `olivares session send race-codex "Handle empty input and rerun the parser test."`.
2. Pide a una segunda persona que revise el diff resultante y la salida real de las pruebas. Para una
   revisión por un agente, inicia una sesión de solo lectura aparte sobre la carpeta del worktree
   ganador que se muestra en el detalle de la sesión. Dale los criterios de aceptación; no le dejes
   editar los archivos del ganador. Resuelve los hallazgos en la sesión original y repite después
   las comprobaciones afectadas.
3. Configura un destino de publicación para el espacio de trabajo de la sesión, con una credencial de
   repositorio autorizada para hacer push y abrir un PR. El servidor necesita `git`; tu perfil de
   usuario de Olivares AI necesita un nombre y un correo para el commit. La suscripción de modelos de
   la herramienta no es una credencial de repositorio. Selecciona el destino con
   `--target <target-id>` cuando haya varios.
4. Detén la sesión ganadora con `olivares session stop race-codex` para que ningún turno pueda editar
   mientras se hace el commit. Ship confirma solo los cambios de esta sesión (construidos a partir de
   la instantánea evaluada) y deja sin confirmar el resto de cambios de la carpeta, listando qué quedó
   fuera y por qué; los ajustes manuales hechos en la carpeta se confirman desde el panel de Git. Una
   edición hecha fuera de Olivares (por ejemplo, en un editor externo o en tu propia terminal) mientras
   corre un turno, o justo antes de que termine la instantánea de cierre de turno, cuenta como cambio
   de ese turno. Antes de hacer push, Ship muestra el commit de este envío y cuántos commits ya en la
   rama no fueron hechos por esta sesión. Ejecuta el comando ship. Si la política exige aprobación de publicación, termina
   con el código de salida 11; una segunda persona aprueba en **Aprobaciones**, y después vuelves a
   ejecutar el mismo comando ship. Que falte el repositorio, la rama, la credencial o el destino es una
   negativa que hay que corregir, no un permiso para saltarse la política.

```sh
olivares session ship race-codex --title "Fix parser empty input" --body "Reproduces the empty-input failure, fixes it, and passes the parser tests."
```

Usa un título y un cuerpo que correspondan a tu cambio real y a tu evidencia. Ship confirma, hace
push y abre un PR; no lo fusiona. Abre el PR devuelto, completa la revisión y las comprobaciones del
repositorio y fusiona después por su proceso normal. Solo entonces limpia los worktrees de sesión. La
limpieza se niega a descartar trabajo sin confirmar o sin fusionar, a menos que autorices esa
pérdida de forma explícita.

## Fuentes y mantenimiento

Esta página es la dueña de la comparación de profundidad de integración. El README y la página de
inicio de la documentación enlazan aquí. Vuelve a comprobar las tablas siempre que cambien el
registro de controladores, el descubrimiento de skills, los lectores de traspaso, las sondas de uso o
la política de lanzamiento en red:

- `core/driverfacts/facts.go`: herramientas, instaladores, vinculaciones y directorios de skills.
- `cmd/olivares/sessionruntime.go` y `modules/sessions/driver_*.go`: controladores registrados,
  aprobaciones y negociación de la reanudación.
- `modules/sessions/child_launch.go` y `session_mcp_launch.go`: hooks, política de red y entrega de
  MCP gobernado.
- `modules/sessions/session_skills.go` y `session_handoff.go`: entrega de skills y el conjunto
  explícito de exportadores de conversaciones.
- `cmd/olivares/internal/agenttoolsapi/providers_probe.go`: sondas de uso de la cuenta.
- [Referencia del CLI](/es/reference/cli/#command-olivares-session-start) y
  [API de runtime de sesión](/es/reference/session-runtime-api/): opciones de comandos, permisos y
  contratos del ciclo de vida. Para los destinos de publicación, consulta
  [Publicación Git gobernada](/es/reference/modules/gitpublish/).
