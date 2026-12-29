---
title: Herramientas compatibles y profundidad de integración
description: Qué puede hacer cada herramienta de IA en Olivares AI, qué cuentas y claves acepta, y dos recetas para poner varias herramientas a trabajar en una tarea.
---

Olivares AI ejecuta doce herramientas de IA. Cada una es el programa de su fabricante, sin
cambios. Esta página compara lo que puedes hacer con cada herramienta en una sesión y qué
cuentas y claves acepta. Para una primera sesión, lee
[Tu primera hora](/es/how-to/first-hour/).

## Qué puede hacer cada herramienta

Con todas estas herramientas escribes desde la consola o la línea de comandos y ves lo que
cambian. Todas pueden preguntarte antes de actuar. El
[permiso de la sesión](/es/reference/permission-modes/) decide cuándo preguntan.

| Herramienta (`--tool`) | Herramientas de Olivares AI | Skills | Traspaso | Límites de la cuenta |
| --- | --- | --- | --- | --- |
| Claude Code (`claude`) | Sí | Sí | Sí | Sí |
| Antigravity (`antigravity`) | Sí | Sí | No | Si los informa |
| OpenCode (`opencode`) | Sí | Sí | Sí | No |
| Kimi Code (`kimi-code`) | Sí | No | No | No |
| Codex (`codex`) | Sí | Sí | Sí | Sí |
| Grok Build (`grok`) | Sí | Sí | No | Si los informa |
| Qwen Code (`qwen-code`) | Sí | Sí | No | No |
| Mistral Vibe (`mistral-vibe`) | Sí | No | No | No |
| Cursor CLI (`cursor`) | No | No | No | Si los informa |
| Muse Code (`muse-code`) | Sí | No | No | No |
| GLM Agent (`glm-agent`) | Sí | No | No | No |
| GitHub Copilot (`github-copilot`) | Sí | No | No | No |

- **Herramientas de Olivares AI.** La sesión puede usar las herramientas MCP de Olivares AI:
  puede leer tus otras sesiones, iniciar otras y enviarles mensajes, seguir un pull request y
  pedirte un secreto. No recibe más permisos de los que tienes tú. Espera tu aprobación antes
  de iniciar una sesión en otra carpeta, o de leer, interrumpir o detener una que no ha iniciado
  ella. Cursor CLI no las recibe.
  Los servidores MCP que un administrador gestiona para todas las sesiones están en Olivares AI
  Engineer.
- **Skills.** Están en Olivares AI Engineer. Los skills que asignas llegan a la herramienta
  cuando una conversación nueva empieza en el propio servidor, no en un contenedor.
- **Traspaso.** Puedes continuar una conversación de esta herramienta en una sesión nueva de
  cualquier herramienta: `olivares session handoff <sesión> --account <cuenta>`. La sesión nueva
  recibe un resumen y la transcripción. Antes puedes leer y editar el resumen.
- **Límites de la cuenta.** Olivares AI muestra cuánto has gastado de los límites de tu cuenta,
  como los de 5 horas y semanales de Claude Code y Codex. Un límite que la herramienta no
  informa aparece como no informado, nunca como cero.

Puedes detener una sesión y continuarla más tarde si la versión instalada de la herramienta
puede cargar una conversación. Si no puede, Olivares AI lo dice. Nunca empieza una conversación
vacía en su lugar.

Claude Code y Codex se conectan con sus propios protocolos, y Claude Code además consulta a
Olivares AI mediante sus hooks. Las demás herramientas usan el Agent Client Protocol (ACP).

Olivares AI Engineer gestiona los servidores MCP que usan las sesiones:

<img class="light:sl-hidden" src="/overview/11-integrations-dark.webp" alt="Extensiones en Olivares AI Engineer: los servidores MCP que usan las sesiones, con las herramientas que se ejecutan sin aprobación y las que preguntan antes.">
<img class="dark:sl-hidden" src="/overview/11-integrations-light.webp" alt="Extensiones en Olivares AI Engineer: los servidores MCP que usan las sesiones, con las herramientas que se ejecutan sin aprobación y las que preguntan antes.">

## Cuentas y claves

Una sesión funciona con tu propia cuenta de la herramienta, o con una clave o un modelo local
guardados en **Herramientas > Proveedores**. Inicia sesión en una herramienta desde
**Herramientas > Herramientas de IA** o con `olivares tool login <herramienta>`.

<img class="light:sl-hidden" src="/overview/04-ai-tools-dark.webp" alt="Herramientas de IA: cada herramienta instalada con su versión, y las cuentas y claves que usa.">
<img class="dark:sl-hidden" src="/overview/04-ai-tools-light.webp" alt="Herramientas de IA: cada herramienta instalada con su versión, y las cuentas y claves que usa.">

| Herramienta | Tu propia cuenta | Una clave o un modelo local |
| --- | --- | --- |
| Claude Code | Claude | Anthropic |
| Antigravity | Google, Gemini Enterprise o Vertex AI | Gemini API |
| OpenCode | OpenCode (Zen, Go o los modelos gratuitos) o ChatGPT | Anthropic, OpenAI, xAI, OpenRouter, DeepSeek, Mistral, Moonshot, Z.ai, Ollama o un servidor local con una API compatible con OpenAI |
| Kimi Code | Kimi | Kimi Code, Anthropic o compatible con OpenAI |
| Codex | ChatGPT | OpenAI, compatible con OpenAI o Ollama |
| Grok Build | xAI | No |
| Qwen Code | No | OpenAI, compatible con OpenAI o Ollama |
| Mistral Vibe | No | Mistral o compatible con OpenAI |
| Cursor CLI | Cursor | No |
| Muse Code | Meta | No |
| GLM Agent | No | Z.ai, compatible con OpenAI o compatible con Anthropic |
| GitHub Copilot | GitHub | No |

- **No** significa que Olivares AI no tiene inicio de sesión para esa herramienta, o que no le da
  ninguna clave. También funciona un inicio de sesión que la herramienta ya tenga en su carpeta
  del servidor.
- GLM Agent también puede usar la clave que guardó `glm-acp-agent --setup`.
- Kimi Code, Qwen Code, GLM Agent y GitHub Copilot funcionan sobre Node.js. Olivares AI lo
  instala con la herramienta. En Alpine Linux lo instala el paquete `olivares`.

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
| Antigravity | Sí, endpoint de Google con clave custodiada en el servidor | Sin hosts declarados; sus hosts no están medidos |
| OpenCode | Sí, endpoint vinculado; solo evidencia de inventario | Sí, hosts de inicio de sesión del proveedor de modelos reconocido |
| Kimi Code | Sí, endpoint vinculado | Sin hosts declarados; sus hosts no están medidos |
| Codex | Sí, endpoint vinculado | Sí, los hosts documentados por el fabricante |
| Grok Build | Sin vinculación de clave de proveedor | Sin hosts declarados; sus hosts no están medidos |
| Qwen Code | Sí, endpoint vinculado | Sin hosts declarados; sus hosts no están medidos |
| Mistral Vibe | Sí, endpoint vinculado | Sin hosts declarados; sus hosts no están medidos |
| Cursor CLI | Sin vinculación de clave de proveedor | Sí, hosts declarados por el fabricante; aún no se ha medido ningún turno con sesión iniciada detrás del proxy |
| Muse Code | Sin vinculación de clave de proveedor | Sin hosts declarados; sus hosts no están medidos |
| GLM Agent | Sí, endpoint vinculado | Sin hosts declarados; sus hosts no están medidos |
| GitHub Copilot | Sin vinculación de clave de proveedor | Sin hosts declarados; sus hosts no están medidos |

Las sesiones con clave de proveedor de las ocho herramientas vinculadas arriba fijan el encabezado de credencial (`Authorization`, `X-Api-Key`, `X-Goog-Api-Key`, `Api-Key`, además de comprobaciones de consulta `?key=`) al token de la sesión, y el proxy sustituye la clave custodiada en el servidor solo en el endpoint vinculado. OpenCode rechaza
un lanzamiento con cuenta cuyo modelo no identifica hosts de proveedor compatibles. Una sesión
descarga dependencias y llega a los remotos de git por la red de tu organización; publicar en la
forja de la organización con su credencial pasa por la vía de publicación del lado del servidor. Un
worktree de git separa los cambios pero comparte los metadatos del repositorio; no es un sandbox de
seguridad.

## Modelos locales y otras herramientas

- **Ollama** ejecuta modelos en el servidor y no necesita clave. Olivares AI lo instala, lo
  inicia y descarga modelos: `olivares tool install ollama`, `olivares tool start ollama` y
  `olivares tool pull <modelo>`. Lo pueden usar Codex, OpenCode y Qwen Code.
- **llama.cpp** y **vLLM** también ejecutan modelos en el servidor. Los instalas tú, y
  `olivares tool start llama-cpp --model <modelo>` u
  `olivares tool start vllm --model <modelo>` los inicia. El modelo es una ruta del servidor o un
  repositorio de Hugging Face. OpenCode puede usarlos.
- **OpenHands** no tiene sesión en Olivares AI. Un conector lee su configuración para el
  inventario, que está en Olivares AI Engineer.
- Las demás herramientas de IA no tienen sesión en Olivares AI.

Para guardar una clave o un modelo local, lee [Añadir un proveedor](/es/how-to/add-a-provider/).

## Receta: varias herramientas en la misma tarea

`olivares session race` da una tarea a varias herramientas. Cada una trabaja en su propio
worktree de Git, y todas parten del mismo commit. Comparas los resultados y te quedas con uno.
Cada herramienta usa su propia cuenta o clave: tres herramientas cuestan tres ejecuciones.

1. Escribe la tarea en un archivo e indica cómo quieres que se pruebe el resultado:

   ```sh
   cat > task.md <<'EOF'
   Fix the failing parser case. Reproduce it first, make the smallest fix, run the
   affected tests, and report the commands and the results. Do not commit or push.
   EOF
   ```

2. Inicia sesión en el servidor con `olivares login` y lanza la carrera. La carpeta es la
   carpeta superior de un repositorio Git con al menos un commit, y cada herramienta está
   instalada y con la sesión iniciada:

   ```sh
   olivares session race /path/to/project --tools claude,antigravity,opencode --prompt task.md
   ```

   Las sesiones se llaman `race-claude`, `race-antigravity` y `race-opencode`. Para que te
   pregunten antes de cada cambio, añade `--permission supervised`. Con Docker Compose, escribe
   `docker compose exec -T olivares` delante del comando, y `--prompt - < task.md` en lugar de
   `--prompt task.md`.

3. Abre el enlace que imprime el comando. La página **Comparar sesiones** muestra los commits y
   el coste de cada sesión. En **Cambios sin confirmar y Git**, lee lo que todavía no está en un
   commit y crea un commit con lo que quieras conservar.

4. Después, un administrador puede elegir **Conservar esta**. Olivares AI detiene las sesiones,
   fusiona esa rama en la carpeta y elimina los demás worktrees. Si la carpeta ha cambiado y Git
   no puede avanzarla (fast-forward), no se fusiona ni se elimina nada.

Si una herramienta no se inicia, las sesiones que sí se iniciaron se quedan, y el comando imprime
su enlace. Para elegir una cuenta o un modelo para cada herramienta, inicia cada sesión con
`olivares session start <carpeta> --tool <herramienta> --worktree` y añade `--account` o
`--model`.

## Receta: revisar el resultado y abrir un pull request

Este ejemplo sigue con `race-claude`.

1. Lee los cambios en la sesión, en **Cambios**. Un comentario en una línea llega a la sesión.
   También puedes pedir más desde la línea de comandos:

   ```sh
   olivares session send race-claude "Handle empty input and run the parser test again."
   ```

2. Para tener una segunda opinión, inicia otra herramienta en la misma rama con el permiso
   **Solo lectura**. Solo ve lo que está en un commit. `olivares session show race-claude` imprime
   la rama:

   ```sh
   olivares session start /path/to/project "Review the last commit: is it correct, and is it tested?" \
     --tool antigravity --name review-claude --worktree-from <rama> --permission read-only
   ```

3. Indica dónde publica la carpeta. Solo se hace una vez: abre la carpeta en **Archivos**, elige
   **Remoto** e introduce el repositorio y un token que pueda hacer push. En una carpeta
   compartida lo hace un administrador. La cuenta de una herramienta de IA no da acceso a ningún
   repositorio.

4. Cuando la sesión haya terminado su trabajo, publícalo:

   ```sh
   olivares session ship race-claude --title "Fix parser on empty input" \
     --body "Reproduces the failure on empty input, fixes it and passes the parser tests."
   ```

   El comando crea un commit con lo que ha cambiado esta sesión, con el nombre y el correo de tu
   perfil. Enumera lo que deja fuera. Después el push espera una aprobación, y el comando termina
   con el código de salida 11. Apruébalo en **Reglas > Aprobaciones** y ejecuta otra vez el mismo
   comando: hace el push de la rama y abre el pull request. No lo fusiona. Si una
   [política de aprobación](/es/how-to/cookbook/hitl-approvals/) cubre el push, tiene que aprobarlo
   un administrador.

5. Después de la fusión, `olivares session rm race-claude` elimina la sesión, su worktree y su
   rama. Para eliminar un resultado con el que no te quedaste, añade `--discard-worktree`.
