---
title: Integrar Qwen Code
description: >-
  Ejecute Qwen Code sin modificar bajo Olivares AI desde cualquier navegador: instalación desde el registro ACP, proxy de clave sellada para modelos compatibles con OpenAI u Ollama, confinamiento del sistema operativo, aprobaciones en línea y auditoría Ed25519.
---

Olivares AI ejecuta la **CLI oficial de Qwen Code** (`@qwen-code/qwen-code`, `qwen --acp --experimental-skills`) sin modificar en su servidor Linux y la expone en la consola del navegador. Cada sesión se ejecuta en su propio proceso confinado del sistema operativo, con aprobaciones en línea, credenciales de proveedor selladas y un registro de auditoría encadenado por hash y firmado con Ed25519 a prueba de manipulaciones.

Complete [Su primera hora](/es/how-to/first-hour/) antes de empezar aquí. Para los controles diarios de sesión, consulte [Operar una sesión de proveedor](/es/how-to/operate-provider-sessions/).

## Instalar y verificar Qwen Code

Olivares AI instala Qwen Code desde el registro oficial de Agent Client Protocol (ACP) (`qwen-code`, compatible `>=0.28.4 <1.0.0`, en Node.js 22 o superior). No modifica ni redistribuye la CLI original.

Desde **Herramientas de IA** (`/agent-tools`) en la consola, o desde la CLI del servidor:

```sh
olivares tool install qwen-code
olivares tool list -o json
```

El recibo de instalación registra la versión del paquete, el resumen criptográfico y la comprobación `--version`. Cada lanzamiento de sesión vuelve a verificar el ejecutable antes de arrancar.

## Elegir cómo se conecta Qwen Code

Qwen Code se autentica mediante su método ACP `openai` o su directorio privado de perfil (`QWEN_HOME`, por defecto `~/.qwen`; habilidades de espacio de trabajo en `.agents/skills`):

1. **Proveedor OpenAI o compatible con OpenAI (`openai`, `openai_compatible`):** Añada su clave API y endpoint en **Proveedores** (`/providers`). Consulte [Añadir un proveedor](/es/how-to/add-a-provider/).
2. **Modelos locales (`ollama`):** Apunte un registro de proveedor a un endpoint Ollama accesible con un nombre de modelo, sin necesidad de clave API.

Al usar una clave de **Proveedores**, Olivares AI **mantiene la clave real en el servidor**. El proceso de Qwen Code recibe un token efímero `olivares-session-...` en `OPENAI_API_KEY` y el modelo vinculado en `OPENAI_MODEL` (por defecto `qwen3.5-plus` para `openai_compatible` si no se fija un modelo). El proxy por sesión del motor inyecta la clave real solo en el endpoint configurado tras verificar TLS. La clave real nunca entra en el entorno del proceso hijo, registros, transcripciones ni copias de seguridad, y el token de sesión caduca al finalizar el lanzamiento.

## Iniciar una sesión gobernada

Abra **Sesiones → Nueva sesión**, seleccione **Qwen Code**, elija su perfil de proveedor y carpeta de proyecto, e inicie. O desde la CLI:

```sh
olivares session start /path/to/project --tool qwen-code --name qwen-work
olivares session send qwen-work "Review the API handlers and list missing input checks."
olivares session follow qwen-work
```

Olivares AI lanza Qwen Code en modo de consulta `default` (nunca `auto`, `auto-edit` ni `yolo`), exigiendo aprobación explícita antes de editar archivos o ejecutar comandos de shell. La selección de modelo se transmite mediante `configOptions` de ACP (`CarriesModel`) y los servidores MCP de sesión se conectan por ACP (`SessionMCP`).

## Confinamiento, aprobaciones y auditoría

- **Confinamiento en Linux:** Cada sesión se ejecuta en espacios de nombres Linux de usuario, red y montaje por sesión con filtrado seccomp, confinamiento de carpetas Landlock que limita las escrituras a la carpeta de proyecto elegida y cumplimiento de SELinux o AppArmor del anfitrión.
- **Aprobaciones en línea:** En modo **Supervisado**, las ediciones de archivos y comandos de shell se detienen esperando su **Aprobar una vez** o **Rechazar** explícito en la consola del navegador (con notificaciones Web Push si la pestaña está cerrada) o `Allow? [y/N]` en la CLI. Consulte [Gobernar y aprobar](/es/how-to/govern-and-approve/).
- **Auditoría firmada con Ed25519:** Cada inicio de sesión, decisión de aprobación y ejecución de herramienta queda registrado en el libro mayor de auditoría de solo adición, encadenado por hash y firmado con Ed25519 en **Registro de auditoría** (`/audit`), con secretos y tokens de sesión redactados.

## Límites por edición

| Capacidad | Community (AGPL-3.0) | Engineer | Business |
|---|---|---|---|
| Instalación oficial de Qwen Code y `QWEN_HOME` privado | Incluido | Incluido | Incluido |
| Consola web, terminal real con múltiples pestañas, archivos, diff, Git y PRs | Incluido | Incluido | Incluido |
| Proveedores propios OpenAI, compatibles con OpenAI u Ollama con proxy de clave sellada | Incluido | Incluido | Incluido |
| Confinamiento Linux namespace, Landlock, SELinux/AppArmor, aprobaciones en línea, auditoría Ed25519 | Incluido | Incluido | Incluido |
| Cockpit multisesión, proveedores compartidos de organización, servidores MCP gestionados, DLP/barreras de salida, presupuestos por persona | - | Incluido | Incluido |
| SSO/LDAP/Keycloak, concesiones por departamento, políticas Cedar personalizadas, firewall de ejecución IA, exportación de auditoría, gestión de flota | - | - | Incluido |

Para el endurecimiento del anfitrión y la exportación del libro mayor, consulte [Endurecimiento de seguridad](/es/how-to/security-hardening/).
