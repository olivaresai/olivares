---
title: Integrar GitHub Copilot
description: >-
  Ejecute GitHub Copilot CLI sin modificar bajo Olivares AI desde cualquier navegador: instalación desde el registro ACP, inicio de sesión privado por código de dispositivo, confinamiento del sistema operativo, aprobaciones en línea y auditoría Ed25519.
---

Olivares AI ejecuta la **CLI oficial de GitHub Copilot** (`@github/copilot`, `copilot --acp`) sin modificar en su servidor Linux y la expone en la consola del navegador. Cada sesión se ejecuta en su propio proceso confinado del sistema operativo, con aprobaciones en línea, un directorio privado de perfil y un registro de auditoría encadenado por hash y firmado con Ed25519 a prueba de manipulaciones.

Complete [Su primera hora](/es/how-to/first-hour/) antes de empezar aquí. Para los controles diarios de sesión, consulte [Operar una sesión de proveedor](/es/how-to/operate-provider-sessions/).

## Instalar y verificar GitHub Copilot

Olivares AI instala GitHub Copilot desde el registro oficial de Agent Client Protocol (ACP) (`github-copilot-cli`, compatible `>=1.0.115 <2.0.0`, que carga el binario nativo de la plataforma `@github/copilot-linux-x64` o `@github/copilot-linux-arm64`). Nunca modifica ni redistribuye el paquete original.

Desde **Herramientas de IA** (`/agent-tools`) en la consola, o desde la CLI del servidor:

```sh
olivares tool install github-copilot
olivares tool list -o json
```

El recibo de instalación registra la versión del paquete, el resumen criptográfico medido y la comprobación `--version`. Cada inicio vuelve a verificar el binario antes de arrancar.

## Iniciar sesión con su cuenta de GitHub

GitHub Copilot se ejecuta **únicamente con su propio inicio de sesión de GitHub** en el directorio privado de perfil del usuario (`COPILOT_HOME`, por defecto `~/.copilot`). No puede ejecutarse con una clave de **Proveedores** porque las solicitudes de GitHub Copilot van directamente a los endpoints de GitHub en lugar de pasar por el proxy de clave sellada del servidor, y las suscripciones personales de proveedor nunca se comparten entre usuarios.

1. Abra **Herramientas de IA** (`/agent-tools`), seleccione **GitHub Copilot** e inicie sesión (`copilot login --device-code`).
2. Olivares AI muestra el código de dispositivo y el enlace de verificación de `github.com` para que pueda autorizar desde cualquier navegador, incluso cuando el servidor es remoto o no tiene entorno gráfico.
3. Las credenciales se guardan dentro de su `COPILOT_HOME` privado y quedan aisladas de cualquier otro usuario del servidor.

## Iniciar una sesión gobernada

Abra **Sesiones → Nueva sesión**, seleccione **GitHub Copilot**, elija su perfil autenticado y carpeta de proyecto, e inicie. O desde la CLI:

```sh
olivares session start /path/to/project --tool github-copilot --name copilot-work
olivares session send copilot-work "Audit the Makefile targets and explain how releases are packaged."
olivares session follow copilot-work
```

Olivares AI lanza `copilot --acp` en su modo de consulta `agent` (`https://agentclientprotocol.com/protocol/session-modes#agent`) con `allow_all` desactivado de forma forzada (`OffOptions`), de modo que GitHub Copilot no puede eludir las solicitudes de aprobación. Los servidores MCP gestionados (Olivares AI Engineer) configurados para la sesión se conectan por ACP (`SessionMCP`).

## Confinamiento, aprobaciones y auditoría

- **Confinamiento en Linux:** Cada sesión se ejecuta en espacios de nombres Linux de usuario, red y montaje por sesión con filtrado seccomp, confinamiento de carpetas Landlock que restringe las escrituras a la carpeta de proyecto elegida y cumplimiento de SELinux o AppArmor del anfitrión.
- **Aprobaciones en línea:** En modo **Supervisado**, las ediciones de archivos y comandos de shell se detienen esperando su **Aprobar una vez** o **Rechazar** explícito en la consola del navegador (con notificaciones Web Push si la pestaña está cerrada) o `Allow? [y/N]` en la CLI. Consulte [Gobernar y aprobar](/es/how-to/govern-and-approve/).
- **Auditoría firmada con Ed25519:** Cada inicio de sesión, decisión de aprobación y ejecución de herramienta queda registrado en el libro mayor de auditoría de solo adición, encadenado por hash y firmado con Ed25519 en **Registro de auditoría** (`/audit`), con tokens y credenciales redactados.

## Límites por edición

| Capacidad | Community (AGPL-3.0) | Engineer | Business |
|---|---|---|---|
| Instalación oficial de GitHub Copilot CLI, inicio de sesión por código de dispositivo y `COPILOT_HOME` privado | Incluido | Incluido | Incluido |
| Consola web, terminal real con múltiples pestañas, archivos, diff, Git y PRs | Incluido | Incluido | Incluido |
| Confinamiento Linux namespace, Landlock, SELinux/AppArmor, aprobaciones en línea, auditoría Ed25519 | Incluido | Incluido | Incluido |
| Cockpit multisesión, servidores MCP gestionados, DLP/barreras de salida, presupuestos por persona | - | Incluido | Incluido |
| SSO/LDAP/Keycloak, concesiones por departamento, políticas Cedar personalizadas, firewall de ejecución IA, exportación de auditoría, gestión de flota | - | - | Incluido |

Para el endurecimiento del anfitrión y la exportación del libro mayor, consulte [Endurecimiento de seguridad](/es/how-to/security-hardening/).
