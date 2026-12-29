---
title: Operar una sesión de proveedor
description: >-
  Elige una herramienta de IA y su cuenta o proveedor, trabaja en una carpeta de
  proyecto, aprueba acciones, interrumpe un turno, detén y reanuda desde la
  consola o la CLI.
---

Completa [Tu primera hora](/es/how-to/first-hour/) antes de empezar aquí. Las
herramientas se ejecutan en el host del motor, incluido dentro del contenedor en
una instalación con Compose. El inicio de sesión y las carpetas de tu terminal
cliente no están disponibles allí automáticamente.

## Elige cómo se conecta la herramienta

**Herramientas de IA** (`/agent-tools`) instala herramientas y ejecuta sus propios
flujos de inicio de sesión. En un motor nativo, la instancia predeterminada usa
el inicio de sesión del propio usuario del motor; las cuentas con sesión iniciada
a través de Olivares AI siguen siendo instancias separadas. Selecciona la cuenta que
quieras usar. La instantánea de la cuenta muestra el correo, el plan, las
ventanas de uso y los modelos que informa la herramienta. Los valores que faltan
siguen sin estar disponibles, y las actualizaciones fallidas se marcan como
obsoletas.

**Proveedores** (`/providers`, en **Herramientas**) guarda las claves de API y
los endpoints de modelos locales. Añade y prueba allí el proveedor; después
úsalo desde **Nueva sesión**. Una clave de proveedor y una suscripción a una
herramienta son formas distintas de conectarse. Ollama necesita un endpoint
accesible y un modelo, sin clave de API. Consulta
[Añadir un proveedor](/es/how-to/add-a-provider/).

Para los perfiles de Claude con `managed_injection` que no nombran un
proveedor, `OLIVARES_SESSION_RUNTIME_WIF` o `OLIVARES_SESSION_RUNTIME_TOKEN_FILE`
aporta la credencial de inferencia de todo el host. Un perfil vinculado a un
registro de Proveedores usa ese registro en su lugar; si no se puede abrir su
credencial, el lanzamiento se rechaza sin recurrir a la credencial del host. Un
perfil `provider_account_home` usa su inicio de sesión autorizado de la
herramienta y no necesita ninguna de las dos variables. Consulta
[dónde se aplican las variables de entorno](/es/how-to/add-a-provider/#las-variables-de-entorno-y-dónde-siguen-aplicando).

## Inicia y conversa

Abre **Sesiones → Nueva sesión** y elige una herramienta lista. El motor rellena
el perfil y la carpeta. Para la instalación de Compose del [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker-compose), elige
**Carpeta → Otra carpeta…** e introduce `/project` para trabajar en tu proyecto del host
montado. Dejar la carpeta predeterminada no requiere escribir ninguna ruta. Deja
**Primer mensaje** vacío para empezar y escribe después en la conversación, o
escríbelo antes de pulsar **Iniciar**.

Una herramienta que usa una clave de proveedor utiliza su modelo guardado o te
deja seleccionar un modelo devuelto por la prueba de conexión. Si el modelo es
obligatorio pero la prueba no ha devuelto ninguno, prueba primero la conexión en
**Proveedores**. Claude Code puede usar su modelo
predeterminado nativo.

Para la instalación de Compose del [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker-compose), ejecuta la CLI dentro del contenedor
del motor. Allí encuentra el motor local y su certificado. Inicia sesión con la
cuenta de administrador de Olivares AI que creaste durante la configuración, no con
tu suscripción a la herramienta.

Al usar una clave de proveedor con una herramienta que requiere un modelo, como
Codex, guarda un valor predeterminado en **Proveedores**
antes de ejecutar `session start` más abajo. Si ni el proveedor ni el perfil de
la herramienta tienen un modelo configurado, añade `--model <tested-model-id>` al
comando `session start`, sustituyendo el marcador por un ID de modelo devuelto
por la prueba de conexión. Un modelo seleccionado en **Nueva sesión** se aplica
solo a ese lanzamiento desde la consola; no establece el modelo de un lanzamiento
desde la CLI.

Define el archivo de Compose una sola vez en tu terminal del host:

```sh
export COMPOSE_FILE="$HOME/olivares/deploy/compose/docker-compose.yml"
docker compose exec olivares olivares login
docker compose exec olivares olivares tool ls
docker compose exec olivares olivares tool providers
docker compose exec olivares olivares session start /project --name first-hour
docker compose exec olivares olivares session send first-hour "Explain this project."
```

Para una instalación nativa, ejecuta los mismos comandos de Olivares AI directamente
en el host del motor y sustituye `/project` por la ruta de tu proyecto. El cliente
imprime qué herramienta y qué conexión ha elegido. Si hay varias herramientas,
selecciona una con `--tool`; `--profile` selecciona un perfil existente. Cerrar la
terminal del cliente deja la sesión en marcha en el motor. Para volver a conectar
con su salida:

```sh
docker compose exec olivares olivares session follow first-hour
```

## Aprueba, interrumpe, detén y reanuda

En **Qué puede hacer el agente**, **Pedir confirmación antes de cada acción** hace que la
herramienta pida confirmación antes de actuar. En **Reglas**, la solicitud que
espera tu respuesta aparece abierta junto a la cola, con su comando, a qué afecta
y la regla que la pidió. Elige **Aprobar una vez** (`A`), o **Rechazar** (`D`) y
añade una nota. Un lanzamiento que requiere aprobación de la organización también
espera ahí; envía tu mensaje una vez aprobado el lanzamiento.

Desde una terminal, `olivares session start`, `send` y `follow` muestran la misma
solicitud mientras se ejecuta un turno, con el comando o la ruta que la herramienta
ejecutará. En una terminal preguntan `Allow? [y/N]` (Intro rechaza). Sin ella,
imprimen la solicitud y los comandos que la responden, con su id ya completado:
`olivares session approve <session> <request>` o
`olivares session deny <session> <request> --note "why"`. Cada uno responde
exactamente a esa solicitud y rechaza una que la sesión ya no espera. El motor
rechaza la llamada a la herramienta si nadie responde antes de su plazo.

Usa **Interrumpir turno** para terminar el turno actual dejando la conversación abierta.
Usa **Parar** para terminar el proceso, confirmando si se te pide. **Reanudar**
reinicia esa misma sesión con el mismo perfil, cuenta y carpeta; vuelve a
comprobar credenciales y política. Envía un mensaje nuevo después de reanudar.

```sh
docker compose exec olivares olivares session interrupt first-hour
docker compose exec olivares olivares session stop first-hour
docker compose exec olivares olivares session resume first-hour
docker compose exec olivares olivares session send first-hour "Continue explaining this project."
```

Una cuenta cambiada o no disponible es un rechazo de lanzamiento, no permiso para
cambiar a otro inicio de sesión. Un turno de Grok interrumpido usa cancelación ACP
sin acuse de recibo; espera al resultado correlacionado del turno antes de
considerarlo terminado.

## Cambia el modelo, el esfuerzo o la cuenta

Puedes cambiarlos en una sesión abierta. En el cuadro de mensaje, abre el botón que
muestra el modelo. Elige otra **Cuenta**, otro modelo u otro **Esfuerzo**. La consola
dice entonces qué hace el cambio:

- **Desde el próximo mensaje. No se reinicia nada.**
- **La herramienta se reinicia y sigue con la misma conversación.** Espera a que
  termine el turno en curso: durante un turno, la consola rechaza este cambio.
- **Una sesión nueva sigue a partir de un resumen que lees antes.** Es el caso de otra
  herramienta, y de otra cuenta de una herramienta distinta de Claude Code.

Elige **Cambiar esta sesión**, o **Leer el resumen…** cuando el cambio necesita una
sesión nueva. En los dos primeros casos la sesión conserva su nombre, su carpeta y su
historial. En el tercero, la sesión nueva queda vinculada a esta.

Cuando alguien tiene que aprobar antes el cambio, el botón es **Pedir aprobación**. Una
vez aprobado, una sesión cuya herramienta tiene que reiniciarse sigue sola con el cambio.
Si el cambio no necesita reinicio, elígelo otra vez.

Solo la persona que inició la sesión puede cambiarla. La consola rechaza un cambio en
estos casos:

- La sesión recibió secretos. Se queda en su cuenta.
- La plantilla de la sesión fija el modelo o el esfuerzo.
- La sesión pertenece a una tarea y el cambio reiniciaría su herramienta.
- La otra cuenta ha llegado a su límite.
- El cambio necesita una sesión nueva y esta no es de Claude Code, Codex ni OpenCode.

Desde la línea de comandos, `move` continúa una sesión detenida de Claude Code en otra
cuenta con la misma conversación. `olivares provider account ls` muestra los nombres de
las cuentas.

```sh
docker compose exec olivares olivares session stop first-hour
docker compose exec olivares olivares session move first-hour --account work-2 --resume
```

`handoff` inicia una sesión nueva a partir de un resumen, también en otra herramienta:

```sh
docker compose exec olivares olivares session handoff first-hour --account codex-main
```

Ningún comando cambia el modelo ni el esfuerzo de una sesión que ya existe. Usa la
consola, o la [API de runtime de sesión](/es/reference/session-runtime-api/).

## Escribe a una sesión dormida

El servidor puede detener una sesión terminada para liberar memoria. La consola la
muestra como **Dormida**. Escribe tu mensaje y envíalo: la sesión vuelve a arrancar con
la misma conversación y carpeta, y recibe el mensaje. **Despertar** la arranca sin
mensaje. Si el arranque necesita una aprobación, tu mensaje espera en la cola y se envía
cuando se aprueba la solicitud.

Una sesión que detuviste tú no arranca desde el cuadro de mensaje: elige antes
**Reanudar**. Desde la línea de comandos, ejecuta `olivares session resume` antes de
`olivares session send` en los dos casos. Un administrador configura la parada automática
en **Ajustes → Memoria de sesiones**.

## Sigue a un agente de una sesión

Una herramienta puede lanzar sus propios agentes. El panel lateral de la sesión los
muestra en **Agentes**. Elige uno para abrir su página: muestra lo que hace el agente en
cada momento, con su estado y su tiempo. **Volver a la sesión** regresa a la
conversación. La página de un agente no tiene cuadro de mensaje.

Claude Code y Antigravity guardan una conversación por cada agente. Con Codex, la página
muestra solo el estado y el resultado del agente. Solo la persona que inició la sesión
puede leer la conversación de un agente. Desde la línea de comandos,
`olivares session show first-hour --activity` muestra los agentes y su estado, sin su
conversación.

## Recibe un aviso cuando una sesión te necesite, con la pestaña cerrada

En **Ajustes**, **Notificaciones de sesiones**, elige **Avisarme**. Mientras una
pestaña de la consola esté abierta en segundo plano, el navegador te avisa, como
antes. En un navegador compatible con Web Push, el mismo interruptor también
registra ese navegador en tu motor, de modo que una sesión que iniciaste y que pide
una aprobación, o termina, llega a él con la pestaña cerrada. Toca la notificación
para abrir esa sesión; su aprobación te espera allí. Desactivar el interruptor
elimina el registro. Una persona puede registrar hasta 10 navegadores; el más
antiguo sale para dejar sitio a un undécimo.

Para instalar la consola, usa la acción propia del navegador **Instalar** o
**Añadir a pantalla de inicio**. En Android, Chrome ofrece **Instalar aplicación**.
En un iPhone o iPad, las notificaciones solo funcionan desde la aplicación
instalada: toca **Compartir**, después **Añadir a pantalla de inicio**, abre
Olivares AI desde la pantalla de inicio y activa allí el interruptor. Al motor hay
que llegar por HTTPS, que los navegadores exigen para las aplicaciones instaladas y
para push. Con el certificado local integrado del motor, la consola mantiene las
notificaciones en la pestaña abierta y omite Web Push. Usa un certificado TLS de
confianza o un proxy inverso que termine TLS para recibir notificaciones con la
pestaña cerrada.

El motor envía cada notificación cifrada con la clave propia de tu navegador.
Google, Mozilla o Apple gestionan el servicio push que la retransmite, y ese
servicio ve un cuerpo cifrado y la hora de envío, nunca el texto. Una notificación
lleva el nombre que diste a la sesión, o ninguno, y una frase fija en tu idioma;
nunca lleva lo que escribió la sesión. Tu motor necesita llegar al servicio push en
el puerto 443; donde no pueda, el interruptor sigue funcionando para las pestañas
abiertas y **Ajustes** indica que este dispositivo no se pudo registrar.

## Ajustes opcionales de perfil y git

Para un home de herramienta configurado que ya exista, la pestaña **Perfiles de
proveedor** de **Sesiones** (`/sessions?tab=profiles`) permite a un administrador
registrar un perfil e inspeccionar si está listo para lanzar. El perfil y los
enlaces de origen de una cuenta con nombre también aparecen en su detalle en
**Herramientas de IA**. Los homes deben existir en el host de ejecución. Usa **Más
opciones → Opciones avanzadas de lanzamiento** en **Nueva sesión** para
seleccionar ese perfil. Las sustituciones de binario eligen un ejecutable; si no,
el motor prueba primero la instalación gestionada verificada más reciente y
después la herramienta en su `PATH`. Consulta [Configuración](/es/reference/configuration/).

Para la carpeta raíz de un repositorio Git con al menos un commit, **Trabajar en
un nuevo worktree Git** crea una rama y un directorio de trabajo para la sesión.
Reanudar los reutiliza. Un traspaso con rama y commit ofrece **Abrir en un nuevo
worktree de sesión**; elige una carpeta registrada cuyo repositorio contenga ese
commit. El motor rechaza antes de crear el worktree los ajustes de repositorio no
soportados o inseguros.

Una carpeta puede guardar un comando de preparación para los nuevos worktrees. Una
persona debe aprobar su texto exacto, por SHA-256, antes de que se acepte un inicio
con worktree; cambiar un solo carácter exige aprobarlo de nuevo. El comando aprobado
se ejecuta una vez en el nuevo worktree antes del primer turno de la sesión; un fallo
detiene el inicio y muestra su salida. Si la preparación falla, la reanudación ejecuta
el comando de nuevo; después de una preparación correcta o de un inicio con `--no-setup` registrado,
no lo hace. Consulta
[Aprobar el comando de preparación de una carpeta](/es/reference/session-runtime-api/#aprobar-el-comando-de-preparación-de-una-carpeta).

La limpieza se niega a descartar trabajo sin confirmar o sin fusionar.
**Descartar también el worktree y la rama** autoriza explícitamente esa pérdida; los
archivos ignorados se eliminan junto con el worktree. Los worktrees comparten los
metadatos de Git del repositorio. Consulta la
[referencia de CLI de sesión](/es/reference/cli/#command-olivares-session-start) para
las opciones de worktree y la [API de runtime de sesión](/es/reference/session-runtime-api/)
para los permisos de perfil, las llamadas de ciclo de vida y los límites de
aislamiento.

## Preajustes de uso de IA para cursos

La lista de plantillas integradas incluye cinco preajustes de curso **AIAS**. Son
adaptaciones operativas de la [AI Assessment Scale](https://researchonline.jcu.edu.au/87283/),
no una certificación ni una afirmación de que un modelo pueda vigilar la integridad
académica.

| Plantilla | Comportamiento de la sesión |
| --- | --- |
| AIAS 1, No AI | Rechaza el lanzamiento y la reanudación de la sesión. |
| AIAS 2: Plan only tutor | Hace que la carpeta de la sesión sea de solo lectura; indica al tutor que dé pistas y preguntas sin código ni una respuesta final. |
| AIAS 3: Scratch practice | Permite ediciones en un espacio de trabajo de borrador configurado por separado; adjunta la carpeta del curso en solo lectura como se describe más abajo. |
| AIAS 4: AI with review | Permite ediciones, pide al estudiante que revise y atribuya las aportaciones de la IA, y exige la grabación de la conversación. |
| AIAS 5: Full AI | Permite el uso completo de la herramienta dentro del límite del sistema de archivos de la sesión; la administración de ejecuciones, las aprobaciones de gobernanza y la grabación de la conversación siguen aplicándose. |

Selecciona la plantilla al iniciar una sesión. El servidor aplica las condiciones de
la plantilla al lanzar y al reanudar. Se conserva una elección de permisos
explícitamente más restrictiva; seleccionar **Acceso total** no puede anular el modo
de plan del tutor. Los valores predeterminados por departamento y la asignación
siguen siendo funciones de Olivares AI Business y usan el ajuste existente de
plantilla de departamento. Un valor predeterminado no prohíbe seleccionar otra
plantilla ni iniciar una sesión en otro lugar.

Para **Plan only tutor**, selecciona la carpeta del curso. Las sesiones nativas usan
Linux Landlock; las sesiones en contenedor usan un montaje del espacio de trabajo de
solo lectura. El preajuste exige protección contra el truncamiento. Landlock ABI 3 o
posterior (Linux 6.2) la proporciona; con una ABI anterior, como Linux 6.1 de
Debian 12, la carpeta del curso se monta en solo lectura en el propio espacio de
nombres de montaje de la sesión. Un host que no puede proporcionar ninguna de las
dos rechaza el lanzamiento en lugar de permitir que se trunquen archivos existentes,
y `olivares doctor` indica el paso.

Para **Scratch practice**, registra una carpeta de borrador separada y vacía como
raíz del espacio de trabajo (`root_path`, `mount_mode: "rw"`). Adjunta la carpeta
del curso mediante `read_only_folders` de ese espacio de trabajo. Mantén las dos
carpetas separadas: la carpeta del curso no debe contener la carpeta de borrador
con escritura, y ninguna de las dos puede solaparse con un home de cuenta con
escritura. Inicia la sesión en el espacio de trabajo de borrador usando este
preajuste. El confinamiento existente concede escritura en el borrador y lectura en
la carpeta del curso, mientras que el estado de la cuenta de la herramienta y su
directorio temporal privado siguen admitiendo escritura. Si falta el confinamiento o
la protección contra el truncamiento, el lanzamiento se rechaza. La plantilla no
crea carpetas ni cambia los registros de espacios de trabajo. Rechaza un lanzamiento
o una reanudación sin un espacio de trabajo registrado y carpetas de referencia de
solo lectura. El docente debe adjuntar la carpeta real del curso y conceder al
estudiante acceso al espacio de trabajo de borrador; adjuntar una carpeta no
relacionada no protege el curso.

La guía del tutor es una instrucción para el modelo. La restricción del sistema de
archivos impide escribir en la carpeta del curso aunque el modelo desobedezca, pero
no puede impedir que imprima el texto de una solución. La grabación captura la
conversación; no certifica la atribución ni el cumplimiento de la evaluación. La
plantilla No AI desactiva los lanzamientos que la usan, no otras plantillas,
servicios de IA externos ni sesiones que ya estén en marcha.
