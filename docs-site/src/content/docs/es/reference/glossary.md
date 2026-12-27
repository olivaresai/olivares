---
title: Glosario
description: >-
  Las palabras que usa Olivares AI en la consola, en la línea de comandos y en esta documentación,
  cada una explicada en una o dos frases.
---

Estas son las palabras de la consola, de la línea de comandos y de esta documentación. La primera
lista tiene las palabras del trabajo diario. La segunda tiene las del mapa de acceso y los
conectores.

## Trabajo diario

### Sesión

Una conversación con una herramienta de IA en un espacio de trabajo. Sigue funcionando en el
servidor cuando cierras el navegador. Consulta [Sesiones](/es/reference/modules/ii-sessions/).

### Espacio de trabajo

Una carpeta del servidor en la que trabajan las sesiones. La registras una vez en **Espacios de
trabajo** y después la eliges para cada sesión.

### Herramienta de IA

Un programa oficial que hace el trabajo en una sesión, como Claude Code, Antigravity u OpenCode.
Consulta [Herramientas compatibles](/es/reference/supported-tools/).

### Agente

La IA que actúa en una sesión: lee archivos, ejecuta comandos y hace cambios.

### Proveedor

Quien ejecuta el modelo de IA: una empresa, como Anthropic, Google u OpenAI, o un programa en tu
propia máquina, como Ollama.

### Perfil de proveedor

Una herramienta de IA con sus propios ajustes y su propio inicio de sesión en el servidor. Con dos
perfiles, la misma herramienta puede trabajar con dos cuentas.

### Permiso

Lo que una sesión puede hacer sin preguntarte, desde **Solo lectura** hasta **Acceso total**.
Consulta [Permisos de sesión](/es/reference/permission-modes/).

### Aprobación

Tu respuesta cuando un agente pregunta antes de actuar: aprobar una vez, aprobar para esta sesión o
denegar. Consulta [Aprobaciones](/es/how-to/cookbook/hitl-approvals/).

### Kill switch

Detiene agentes de inmediato: todos, uno solo, o los de una persona, un grupo, un proveedor o un
servidor. Consulta [Kill switch](/es/how-to/cookbook/kill-switch-drill/).

### Registro firmado (ledger)

La lista firmada de lo que pasó en el servidor: quién hizo qué y cuándo. La consola lo llama **Libro
mayor**. `olivares audit verify` muestra si alguien lo cambió.

### Rol

Lo que una persona puede hacer en el servidor. Un **Lector** lee. Un **Miembro** (Olivares AI
Business) trabaja solo en las carpetas que se le dan, con sesiones y el explorador de archivos. Un
**Desarrollador** lee y escribe en toda la organización. Un **Administrador** gestiona también
personas y ajustes. Un **Propietario** tiene todos los permisos.

### Organización

Las personas, los espacios de trabajo, las claves y el registro que van juntos. La API la llama
`tenant`. Tener varias organizaciones en un servidor es parte de Olivares AI Enterprise.

### Passkey

Un inicio de sesión con tu huella, tu cara o el PIN de tu dispositivo, sin contraseña.

### Token de configuración

El código que crea el primer administrador. El servidor lo muestra cuando arranca por primera vez.
Empieza por `olst_` y funciona una sola vez.

### Clave de API

Un secreto que un script usa en lugar de una contraseña. Empieza por `olvk_` y puedes revocarla en
cualquier momento. Consulta [Claves de
API](/es/how-to/manage-service-account-api-keys-scopes-and-zero-downtime-rotation/).

### Worktree

Una segunda copia de trabajo de un repositorio Git, en su propia rama. Dos sesiones en dos worktrees
no cambian los mismos archivos.

### Módulo

Una parte del servidor que un administrador activa o desactiva en **Ajustes > Módulos**. Consulta
[Módulos](/es/reference/modules/).

### Edición

Lo que incluye tu servidor: Olivares AI Community, Engineer, Business o Enterprise. Consulta [Open
core y licencias](/es/explanation/open-core-and-licensing/).

### Paquete de copia de seguridad (bundle)

Un archivo cifrado con los datos y las claves del servidor. Nadie puede abrirlo sin su clave de
recuperación, así que guarda esa clave en otro lugar. Consulta [Copia de seguridad y
restauración](/es/how-to/backup-and-restore/).

## El mapa de acceso y los conectores

### Mapa de acceso

Muestra qué agente lee o escribe qué recurso, como un archivo, una base de datos o un servicio. Es
parte de Olivares AI Engineer.

### Atribución

Con qué seguridad sabe el mapa de acceso qué agente actuó. **Exacta**: el agente tiene su propia
identidad. **Aproximada**: la cuenta es compartida. **Desconocida**: el recurso no registra quién lo
usó.

### Desvío (drift)

La diferencia entre lo que los agentes pueden hacer y lo que hicieron: un acceso inesperado, un
acceso permitido que nunca se usó o uno que el servidor todavía no puede decidir.

### Identidad

Una persona, o un programa con su propia credencial, como una cuenta de servicio. La segunda clase
se llama también identidad no humana (NHI).

### Parque (estate)

Todo lo que conoce el servidor: agentes, identidades, modelos, recursos y cómo dependen unos de
otros. La consola lo muestra en **Recursos**.

### Hallazgo

Algo que el servidor detectó y que una persona debería mirar, como un secreto en un comando.

### Conector

Un programa que conecta el servidor con otro sistema. Una fuente lee de él, por ejemplo el registro
de auditoría de una base de datos. Un destino (`sink`) le envía algo, por ejemplo un mensaje a
Slack.

### Cobertura

Cuántas de las lecturas y escrituras reales puede ver una fuente. **Limpia**: todas. **Parcial**:
una parte. **Opaca**: ninguna. **Mixta**: varias fuentes, y cada una ve una parte distinta.

### Colector

Un programa, `olivares collector`, que se ejecuta junto a los sistemas que observas y envía al
servidor lo que ve. No abre ningún puerto. Es parte de Olivares AI Business.

### Servidor MCP

Un programa que da más herramientas a los agentes mediante el Model Context Protocol. Lo que dice de
sus propias herramientas, como `readOnlyHint`, es una pista y no una prueba.

### Acceso de emergencia (break-glass)

Un permiso que una persona recibe por poco tiempo y con un motivo. No puede volver a poner en marcha
a los agentes después de un kill switch. Es parte de Olivares AI Business.
