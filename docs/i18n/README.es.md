<div align="center">
<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="64" height="64"></a>

# Olivares AI

**Todas las herramientas de IA. Un servidor. Cualquier navegador.**

[Instalar](#instalar) · [Documentación](https://docs.olivares.ai) · [Versiones](https://github.com/olivaresai/olivares/releases) · [Arquitectura](../ARCHITECTURE.md)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](../../LICENSING.md) [![Latest release](https://img.shields.io/github/v/release/olivaresai/olivares?color=28282B&label=release)](https://github.com/olivaresai/olivares/releases/latest)

[English](../../README.md) · **Español** · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-overview-dark.webp">
  <img src="../../.github/assets/readme-overview-light.webp" width="840" alt="La pantalla Vista general de la consola de Olivares AI Community para la organización Larkspur Freight: las sesiones y las aprobaciones de hoy, las solicitudes que te necesitan y las sesiones en marcha con las herramientas oficiales de IA">
</picture>

</div>

Olivares AI ejecuta los agentes oficiales de programación con IA y tus modelos locales en un servidor Linux propio, y todo el mundo trabaja con ellos desde un navegador. Inicia Claude Code, Codex, Antigravity, Grok Build, OpenCode, Cursor CLI y las herramientas del ACP Registry tal como las entregan sus fabricantes, junto a modelos en Ollama, vLLM o llama.cpp, confina cada sesión con el kernel de Linux y anota lo que se ejecutó en un libro de registro firmado. Este repositorio es Olivares AI Community: el servidor, el motor y la consola web de código abierto.

## Qué incluye

- **Sesiones en el navegador.** Inicia, sigue, dirige, detén y reanuda sesiones de las herramientas oficiales, y sigue cada llamada a herramienta y cada subagente mientras se ejecutan. Una sesión sigue en marcha cuando se cierra un portátil.
- **Tus propios proveedores y modelos locales.** Un inicio de sesión de un proveedor, una clave de API, un endpoint compatible con OpenAI, u Ollama, vLLM y llama.cpp. Una clave guardada se queda en el servidor: cada sesión recibe un token propio, nunca la clave.
- **Una terminal, archivos y Git.** Terminales en el host Linux junto al agente, un explorador de archivos, el diff de cada cambio y Git hasta la pull request.
- **Sesiones confinadas por el kernel.** Cada sesión se ejecuta confinada en Linux, y las sesiones, las transcripciones y las cuentas de cada persona son suyas, también frente al administrador. Hasta dónde llega el confinamiento depende de la herramienta: [herramientas compatibles](https://docs.olivares.ai/es/reference/supported-tools/).
- **Aprobaciones, parada de emergencia y registro firmado.** Tú respondes a las preguntas que plantea tu agente, un interruptor detiene todas las sesiones y [`olivares audit verify`](https://docs.olivares.ai/start/quickstart/#7-check-the-signed-record) comprueba el registro de lo que se ejecutó, encadenado por hash y firmado con Ed25519.
- **Comprobaciones deny-closed.** Olivares AI tiene cuatro puntos de aplicación deny-closed que comprueban una acción antes de que se ejecute. Olivares AI Community incluye dos: el hook de Claude Code y la puerta de las llamadas a herramientas MCP.
- **Sin límite de personas.** Usuarios locales sin contar puestos. Cada instalación hace una copia de seguridad diaria y prueba una restauración cada semana.
- **Un solo binario de Go.** 33 módulos y 136 integraciones detrás de una API REST, un subconjunto de gRPC y una CLI, sobre SQLite o sobre PostgreSQL con seguridad a nivel de fila.

## Instalar

El servidor se ejecuta en Linux (o en Docker Desktop en macOS y Windows); las personas usan la consola desde un navegador en cualquier sistema. Cada versión está firmada con Sigstore.

**AlmaLinux 10, Rocky Linux 10, RHEL 10 (UBI), Fedora 44 y Fedora 45.** El paquete `.rpm` añade un servicio `olivares` reforzado con su política de SELinux, trae `git` y, en un host con systemd en ejecución, arranca el servicio.

**openSUSE Leap 16.0.** El mismo `.rpm`, instalado con `zypper` junto a su política de SELinux, añade el mismo servicio `olivares` reforzado y lo arranca en un host con systemd en ejecución.

**Debian 12, Debian 13, Ubuntu 24.04 LTS y Ubuntu 26.04 LTS.** El paquete `.deb` añade un servicio `olivares` reforzado y, en un host con systemd en ejecución, lo arranca. En Ubuntu 24.04 y posteriores también carga el perfil de AppArmor que necesitan las sesiones.

Los pasos de los paquetes de `INSTALL.md` verifican las sumas firmadas con `cosign` y el paquete con `sha256sum` antes de instalarlo, y explican cómo abrir el cortafuegos. Todos los archivos de la versión: la [página de la versión](https://github.com/olivaresai/olivares/releases/latest).

**Docker.** Una imagen multiarquitectura basada en AlmaLinux 10 que se ejecuta como usuario sin privilegios. Los [pasos de Docker](../../INSTALL.md#docker) verifican la firma de la imagen con `cosign`, cargan los perfiles de las sesiones y ejecutan el digest verificado. En Windows: el instalador `OlivaresAI-Setup-<version>-x64.exe`, `install.ps1` (WSL 2) o Docker Desktop, en [instalar en Windows](https://docs.olivares.ai/how-to/install-on-windows/).

El primer arranque, el token de configuración de un solo uso y el certificado del servidor: [`INSTALL.md`](../../INSTALL.md) e [instalar en tu red](https://docs.olivares.ai/es/how-to/install-on-your-network/).

## Documentación

Todo está en [docs.olivares.ai](https://docs.olivares.ai): [Quickstart](https://docs.olivares.ai/es/start/quickstart/) · [Tu primera hora](https://docs.olivares.ai/es/how-to/first-hour/) · [Copia de seguridad y restauración](https://docs.olivares.ai/es/how-to/backup-and-restore/) · [Actualizar y revertir](https://docs.olivares.ai/es/how-to/upgrade-and-rollback/) · [Destinos de red](https://docs.olivares.ai/reference/network-destinations/) · [Todos los módulos](https://docs.olivares.ai/es/reference/modules/overview/).

Cómo encaja todo: [`ARCHITECTURE.md`](../ARCHITECTURE.md). Todos los conectores: [`connectors/README.md`](../../connectors/README.md). Qué ha cambiado: [`CHANGELOG.md`](../../CHANGELOG.md).

## Seguridad

¿Has encontrado una vulnerabilidad? Comunícala en privado siguiendo [`SECURITY.md`](../../SECURITY.md). Olivares AI no tiene telemetría obligatoria. Olivares AI Community nunca llama a Olivares AI. Una licencia de autoservicio de Olivares AI Engineer u Olivares AI Business requiere una activación en línea con el servicio de licencias (`licenses.olivares.ai`) y renueva un arrendamiento de 72 horas cada 12 horas mientras es alcanzable; los comandos de actualización y canal de paquetes también contactan con el servicio al ejecutarse. Para operar sin llamadas salientes a Olivares AI, utiliza Olivares AI Community o una licencia sin conexión por contrato de Olivares AI Enterprise. Cuando una comprobación de uno de los cuatro puntos de aplicación deny-closed no puede decidir, la acción no se ejecuta. [Modelo de seguridad](https://docs.olivares.ai/es/explanation/security/security-model/) · [Reforzar una instalación](https://docs.olivares.ai/es/how-to/security-hardening/).

## Contribuir

Las contribuciones son bienvenidas. [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md) explica la preparación del entorno, el sign-off y cómo encajan los conectores. [Código de conducta](../../.github/CODE_OF_CONDUCT.md) · [Gobernanza](../../.github/GOVERNANCE.md) · [`SUPPORT.md`](../../.github/SUPPORT.md) indica adónde van las preguntas y los errores.

## Licencia

El motor, los módulos y la consola son **AGPL-3.0-only**; el SDK, los conectores y los clientes son **Apache-2.0**: [`LICENSING.md`](../../LICENSING.md). Las contribuciones necesitan un sign-off DCO (`git commit -s`) y el [CLA](../../.github/CLA.md). Se proporciona **tal cual**, sin garantía de ningún tipo ni responsabilidad por pérdida de datos, interrupción del negocio o lucro cesante: [`DISCLAIMER.md`](../../DISCLAIMER.md).
