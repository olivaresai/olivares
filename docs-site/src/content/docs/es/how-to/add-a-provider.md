---
title: Añadir un proveedor y lanzar Claude Code, Codex, Antigravity u OpenCode
description: >-
  Registra una clave de API en el servidor, prueba la conexión sin
  gastar nada, vincúlala a un perfil de proveedor y lanza la primera sesión
  — desde la consola y desde el CLI.
---

Esta página es la primera hora del plano de **proveedores**: dónde va tu clave de
API, cómo sabes que funciona y cómo arranca una sesión con ella.

Una variable de entorno del servidor sigue siendo una respuesta a la primera pregunta, y esas
variables siguen funcionando. Ya no son el único camino, y ya no son
como empieza una operadora nueva.

## Qué significan las tres palabras

Una frase para cada una, porque el producto las mezclaba y las negativas que te da
las nombran por separado.

| Palabra | Qué es |
|---|---|
| **Proveedor** | Una clave de API o un endpoint de modelo local, una `base_url` opcional y su tipo (`anthropic`, `openai`, `xai`, `gemini`, `openai_compatible`, `ollama`). |
| **Perfil de proveedor** | Una identidad en esta máquina: qué CLI oficial corre, y bajo qué home de configuración y qué home de usuario. |
| **Sesión** | Un proceso hijo lanzado, bajo un perfil, usando la credencial de un proveedor. |

## Primera sesión desde la consola

En una instalación recién creada, una persona administradora puede añadir una clave de Anthropic
o de OpenAI, o un endpoint de Ollama, en **Proveedores** dentro de **Herramientas**. Cuando la
prueba de conexión tiene éxito, Olivares AI prepara Claude Code, Codex u OpenCode según
corresponda: instala la herramienta si hace falta y resuelve su perfil usando directorios dentro
del volumen de datos. Elige **Nueva sesión**, escribe un prompt e inicia. No hace falta ninguna
ruta del sistema de archivos.

Si la preparación falla, el proveedor queda guardado. **Reintentar configuración** reutiliza la
herramienta instalada y el perfil correspondiente; no vuelve a pedir la clave. La instalación de
herramientas sigue requiriendo permiso de administración del sistema, y la resolución del perfil
requiere permiso de escritura sobre perfiles. El registro de directorios existentes sigue
disponible para configuraciones avanzadas. Los inicios de sesión existentes de las herramientas
y las reglas de selección de perfiles siguen aplicándose.

## 1. Añade el proveedor

### Desde la consola

1. Abre **Herramientas** en la barra superior y elige **Proveedores**.
2. Elige **Añadir una clave de API** en la cabecera de la página.
3. Elige el proveedor, ponle un nombre que reconozcas en un selector y pega la clave.
   Deja el endpoint vacío salvo que apuntes a tu propio gateway; un proveedor
   `openai_compatible` exige uno, porque no hay ningún endpoint oficial que suponer.
4. Confirma.

El motor sella la clave en reposo y devuelve una pista de cuatro caracteres. **La
clave no se devuelve nunca más**, ni siquiera justo después de escribirla. Si la
pierdes, rótala: no hay ninguna lectura que la recupere.

### Desde el CLI

```sh
# La clave se lee de stdin. Nunca es el valor de un flag: un flag deja la credencial
# en el historial del shell y en la tabla de procesos.
olivares provider add --kind anthropic --name "Anthropic (prod)" < key.txt

# O desde una variable de entorno de tu propio shell:
ANTHROPIC_KEY=sk-ant-... olivares provider add \
  --kind openai --name "Codex" --key-env ANTHROPIC_KEY
```

## 2. Prueba la conexión

```sh
olivares provider test prv_01J8ABCDEF
```

La prueba le pregunta al proveedor qué modelos sirve. **No envía ninguna compleción y
no gasta nada.**

Contesta una de tres cosas, y son tres preguntas distintas:

| Resultado | Qué significa | Qué hacer |
|---|---|---|
| `ok` | El proveedor contestó y aceptó la credencial. | Nada. Vincúlala. |
| `refused` | El proveedor contestó y rechazó la credencial. | Rota la clave. |
| `unreachable` | No se obtuvo respuesta. | Revisa el endpoint, la red y cualquier proxy. **Esto no dice nada sobre la clave**: no la regeneres. |

Un proveedor que no has probado se muestra como **sin probar**, nunca como
funcionando. Registrar una credencial es una intención; una prueba es un hecho.

### Comprobar un modelo autoalojado

Para un proveedor `openai_compatible` autoalojado sin preajuste de fabricante, ejecuta
`olivares provider test <ref> --deep`. El equivalente en la API es
`POST /v1/m/sessions/providers/{ref}/test?deep=true`. Esta comprobación opcional genera tokens
y puede generar consumo: tres solicitudes, cada una limitada a 64 tokens de salida, dentro del
tiempo máximo de diez segundos del sondeo. Define antes un modelo predeterminado si el servidor
enumera más de un modelo.

La observación `capabilities` guardada indica el modelo probado e informa de `tools`,
`streaming`, `usage` y `max_context`. La longitud de contexto proviene de los metadatos
`max_model_len` o `context_length` del servidor; cero significa desconocido. No es un máximo
medido. La consola muestra estos resultados junto al modelo predeterminado. Una comprobación de
capacidades fallida termina con código 7. La ausencia de resultados en un motor anterior termina
con código 8. Las pruebas ordinarias conservan sus códigos de salida de conexión y no envían
ninguna compleción. Volver a probar, cambiar el modelo predeterminado, rotar la clave o cambiar
el endpoint borra la observación de capacidades anterior.

La comprobación de herramientas pide al modelo que llame a una función inocua con
`tool_choice: auto`. Forzar una herramienta con nombre puede omitir el analizador automático de
vLLM y ocultar la falta de una opción de configuración. Si no se observa ninguna llamada a
herramienta utilizable, revisa `--enable-auto-tool-choice` y `--tool-call-parser` para el modelo
seleccionado. Consulta la
[documentación de llamadas a herramientas de vLLM](https://docs.vllm.ai/en/latest/features/tool_calling/).
No se ejecuta ninguna función devuelta.

## 3. Registra un perfil y vincula el proveedor

Las rutas de los homes que especifiques tienen que existir ya en la máquina que
corre el servidor. El servidor las valida allí y no crea los homes
indicados que falten: un home vacío de repuesto le daría a una sesión una identidad
de proveedor que nadie configuró.

```sh
olivares agent profile create \
  --driver claude \
  --config-home /home/ops/.claude \
  --user-home /home/ops \
  --name "Claude (work)" \
  --auth-source managed_injection \
  --provider prv_01J8ABCDEF
```

`--auth-source` decide de dónde sale la identidad de proveedor del hijo, y los dos
valores no son una cadena de respaldo:

- `provider_account_home`: el login ya guardado dentro de los homes del propio perfil.
  Olivares AI no inyecta nada y nunca lee ese fichero.
- `managed_injection`: una credencial que suministra el motor. Con un proveedor
  vinculado, es la de ese proveedor.

El atajo combina la detección, el registro y el vínculo con el proveedor. Si no
se indica ni `--config-home` ni `--user-home`, el motor gestiona los homes. Sin
`--provider`, elige el perfil que usaría una sesión nueva del driver; con
`--provider`, crea un perfil con sus propios homes:

```sh
olivares agent deploy claude --provider prv_01J8ABCDEF
```

Instala la herramienta en **Herramientas de IA** antes de usar este atajo. No inicia
sesión en tu cuenta del proveedor.

Para vincular (o revincular) después:

```sh
olivares provider bind prv_01J8ABCDEF --profile ppf_01J8ZZZZZZ
```

El motor rechaza una credencial que el driver del perfil no puede leer. Una clave de
OpenAI en un perfil de Claude es una negativa que nombra a los dos, al vincular y otra
vez al lanzar; no una sesión que falla a mitad de un handshake.

| Tipo de proveedor | Drivers que lo leen | Con una `base_url` propia |
|---|---|---|
| `anthropic` | `claude`, `opencode`, `kimi-code`, `glm-agent` | `claude`, `kimi-code`, `glm-agent` |
| `openai` | `codex`, `opencode`, `qwen-code` | `codex`, `qwen-code` |
| `xai` | `opencode` |  |
| `gemini` | `gemini-cli`, `antigravity` |  |
| `openai_compatible` | `codex`, `opencode`, `qwen-code`, `mistral-vibe`, `kimi-code`, `glm-agent` | `codex`, `qwen-code`, `mistral-vibe`, `kimi-code`, `glm-agent` |
| `ollama` | `codex`, `opencode`, `qwen-code` | `codex`, `opencode`, `qwen-code` |

Grok Build solo funciona con su propio inicio de sesión. No puede usar una clave de **Proveedores**: la clave se queda en el servidor y las solicitudes de Grok Build no pasan por el servidor. Usa OpenCode con una clave `xai` en la dirección propia de xAI, o inicia sesión en Grok Build en **Herramientas de IA**. En esta versión ninguna herramienta funciona con una clave `xai` con una `base_url` propia.

Para `anthropic`, `openai` y `xai`, OpenCode solo acepta el endpoint del propio proveedor: deja `base_url` vacía. Usa `codex` para una pasarela `openai_compatible`; usa `codex` u `opencode` para `ollama` y para un servidor local `openai_compatible` cuya `base_url` sea `http` simple en una dirección de loopback o privada, como `http://127.0.0.1:8080/v1` (vLLM, llama.cpp). La `base_url` incluye `/v1`.

Antigravity, la herramienta de Google, usa una clave de proveedor `gemini` en la dirección
de API de la propia Google; no acepta un endpoint propio. Instálala en
**Herramientas de IA** o con `olivares tool install antigravity`: viene del ACP Registry,
tal como Google la publica. Con su propio inicio de sesión ofrece una cuenta de Google
(`--method oauth-personal`, la predeterminada), Gemini Enterprise en Google Cloud
(`oauth-business`) y Vertex AI / Agent Platform (`agent-platform`). Los dos métodos de Google Cloud necesitan además `--gcp-project <project>`
y `--gcp-location <region>` (por ejemplo `us-central1` o `global`). Después de iniciar
sesión en el enlace que muestra, `olivares tool login antigravity --account <name>` pide la
URL de redirección de la barra de direcciones del navegador.

Gemini CLI también usa una clave de proveedor `gemini` en la dirección de API de la propia
Google; no acepta un endpoint personalizado. Instálalo en **Herramientas de IA** o con
`olivares tool install gemini`. El paquete portátil oficial requiere Node.js 20 o superior en el
host del motor. Empieza con una clave de API. Desde el 18 de junio de 2026, Gemini CLI funciona
con una clave de API de Gemini de pago o con una cuenta Gemini Code Assist Standard o
Enterprise; las cuentas personales gratuitas de Google, Google AI Pro y Google AI Ultra ya no
funcionan. Para una cuenta de Google de Code Assist, crea un perfil de Gemini y usa
`olivares tool login gemini --account <name>`; cada perfil tiene su propio directorio nativo de
autenticación `.gemini`. Los perfiles con clave de API rechazan los ajustes nativos en conflicto
de Google, Vertex o pasarela en lugar de seleccionar otra identidad.

## 4. Lanza la primera sesión

```sh
olivares agent workspace add /srv/projects/platform-api --name platform-api --mode ro --dlp deny
olivares agent session create \
  --name platform-api-1 \
  --workspace ws-123 \
  --provider-profile ppf_01J8ZZZZZZ
olivares agent session attach run-123
```

`--provider-profile` selecciona un perfil explícitamente. Si los lanzamientos con
perfil están habilitados, al omitirlo el motor resuelve un perfil para Claude Code,
la herramienta predeterminada: reutiliza o crea un perfil para el inicio de sesión
propio de la herramienta o, si no lo hay, para un registro de proveedor compatible.
Esto requiere `sessions:profile:write`; sin ese permiso, elige un perfil
explícitamente. Siguen aplicándose los rechazos de resolución del perfil y de
lanzamiento.

Desde la consola, el mismo camino es **Onboarding → Agentes y primera sesión**, o
**Sesiones → Nueva sesión**.

## Rotación y revocación

```sh
olivares provider rotate prv_01J8ABCDEF < new-key.txt   # resella en el sitio
olivares provider rm prv_01J8ABCDEF --yes               # irreversible
```

La rotación sustituye el valor bajo la misma referencia, así que todos los perfiles
vinculados siguen funcionando y el **siguiente** lanzamiento usa la clave nueva. Una
sesión que ya está corriendo conserva la credencial con la que arrancó. Se borra la
prueba de conexión anterior: un veredicto medido sobre una credencial que ya no existe
no es prueba sobre la que la sustituye.

La revocación destruye el valor sellado y rechaza **por nombre** todos los
lanzamientos futuros. El registro y los vínculos se conservan a propósito: un perfil
que dejara de nombrar nada en silencio se leería como un perfil que nadie configuró.
Revocar aquí no revoca la clave en el proveedor; eso se hace en su propia consola.

## Un runtime de modelos local en el Olivares AI Server

En el Olivares AI Server (el appliance, con SELinux en modo enforcing), una sesión vinculada a un proveedor en una dirección de loopback solo puede alcanzarlo en un puerto que la política etiqueta para runtimes de modelos locales: 11434 (Ollama), 1234 (LM Studio), 8000 (vLLM) y 8080 (`llama-server` de llama.cpp). Para un runtime en otro puerto, etiquétalo una vez, como root:

```bash
semanage port -a -t olivares_model_runtime_port_t -p tcp 11435
# If the base policy already labels that port (semanage port -l | grep -w 11435), modify it instead:
semanage port -m -t olivares_model_runtime_port_t -p tcp 11435
```

Hasta entonces la sesión no arranca, y su error nombra este comando.

## Qué rechaza el motor, y por qué

| Ves | Significa |
|---|---|
| `provider credentials cannot be stored on this deployment` | No hay ningún almacén sellado conectado. El motor se niega a guardar una clave en vez de guardar una que no puede proteger. |
| `the provider connection test is not available` | No hay probe conectado. **Lanzar no se ve afectado.** |
| `a … credential is not readable by driver …` | El tipo y el driver no casan. Mira la tabla de arriba. |
| `the provider this profile is bound to is revoked` | Vincula un proveedor activo. |
| `this launch has two endpoints` | Aplican a la vez el gateway de inferencia del despliegue y el `base_url` propio del proveedor. Quita uno; el motor no elige. |
| `the registered provider credential could not be opened` | El lanzamiento se deniega. **No recae en una credencial del host**: eso correría tu sesión con una cuenta que no elegiste. |

## Las variables de entorno, y dónde siguen aplicando

Para los perfiles de Claude con `managed_injection` que no nombran un proveedor,
`OLIVARES_SESSION_RUNTIME_WIF` o `OLIVARES_SESSION_RUNTIME_TOKEN_FILE` aporta la
credencial de inferencia del host. Un perfil vinculado a un proveedor usa su
credencial; si falla, se rechaza el inicio sin recurrir a la del host.
Un perfil con `provider_account_home` usa el inicio de sesión autorizado de la
herramienta y no necesita ninguna de las dos variables.

## Relacionado

- [Proveedores y herramientas](/reference/providers-and-tools/)
- [Operar una sesión de proveedor](/es/how-to/operate-provider-sessions/)
- [Tu primera hora](/es/how-to/first-hour/)
- [Referencia del CLI](/es/reference/cli/)
