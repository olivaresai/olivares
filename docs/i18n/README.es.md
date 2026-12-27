<div align="center">

<h1><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/olivares-mark-dark.svg"><img src="../../.github/assets/olivares-mark-light.svg" height="34" align="absmiddle" alt=""></picture> Olivares AI</h1>

**Olivares AI es un servidor de IA para varias personas: una familia, un equipo pequeño o una empresa.** Instálalo una vez en una máquina Linux y cada persona trabaja con Claude Code, Antigravity, OpenCode, Codex o un modelo local desde el navegador.

Cada persona tiene su acceso, sus cuentas y sus sesiones. El trabajo sigue cuando cierras el portátil, y puedes retomarlo desde el móvil.

[![versión](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=versi%C3%B3n)](https://github.com/olivaresai/olivares/releases/latest)
[![licencia: AGPL-3.0](https://img.shields.io/badge/licencia-AGPL--3.0-28282B)](../../LICENSING.md)
[![preguntas: Discussions](https://img.shields.io/badge/preguntas-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · **Español** · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Una sesión de Claude Code en la consola de Olivares AI. Ha corregido un aviso de certificado que llegaba tarde, ha editado dos archivos Go y ha pasado las pruebas. Un panel a la derecha muestra sus dos subagentes y la barra lateral, otras tres sesiones.">
</picture>

<sub>Una sesión de Claude Code en Olivares AI. La herramienta, los cambios y las pruebas son reales; las palabras del modelo siguen un guion.</sub>

</div>

## Instalar

En el servidor Linux:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

El primer comando instala el paquete firmado y arranca el servicio. El segundo muestra un token de configuración de un solo uso.

1. Abre `https://<servidor>:8443` en cualquier ordenador. El navegador avisa una vez, porque el servidor firma su propio certificado: `https://<servidor>:8443/trust` explica cómo confiar en él. Si el servidor tiene cortafuegos, abre el puerto 8443.
2. Pega el token y crea el administrador.
3. En **Herramientas de IA**, instala una herramienta e inicia sesión en ella. Una clave de API o un modelo local se añaden en **Proveedores**.
4. En **Sesiones**, elige una carpeta y empieza.

Está probado en AlmaLinux, Rocky Linux y RHEL 10, Fedora 44 y 45, Debian 12 y 13, Ubuntu 24.04 y 26.04, y openSUSE Leap 16 (con [sus propios pasos](../../INSTALL.md#native-package-rpm-with-zypper-opensuse-leap-160)).

**De otra forma:** [Docker](../../INSTALL.md#docker) · [Windows](https://docs.olivares.ai/es/how-to/install-on-windows/) · [macOS](../INSTALL-OTHER-WAYS.md#macos-and-homebrew) · [repositorios apt, dnf y apk](../INSTALL-OTHER-WAYS.md#the-signed-package-repository) · [una imagen de servidor lista para usar](../INSTALL-OTHER-WAYS.md#olivares-ai-server) · [desde el código fuente](../INSTALL-OTHER-WAYS.md#from-source) · [todas](../INSTALL-OTHER-WAYS.md)

## En qué se diferencia de una herramienta que arrancas con `npx`

- **Linux confina cada sesión.** Cada una tiene sus propios espacios de nombres de usuario, red y procesos, y encima Landlock y seccomp. Si el servidor no puede prepararlo, la sesión no arranca.
- **Tus claves de API no llegan nunca al agente.** La clave se queda en el servidor. El agente recibe un token que solo vale para su propia sesión.
- **Un servidor para varias personas y herramientas de varios fabricantes.** No hay límite de personas. Empieza en Claude Code y sigue en OpenCode o en Codex: una sesión nueva arranca con un resumen de la primera, que puedes editar.

<p>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/claude-code-dark.png"><img src="../../.github/assets/tools/claude-code-light.png" height="34" alt="Claude Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/antigravity-dark.png"><img src="../../.github/assets/tools/antigravity-light.png" height="34" alt="Antigravity"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/opencode-dark.png"><img src="../../.github/assets/tools/opencode-light.png" height="34" alt="OpenCode"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/kimi-code-dark.png"><img src="../../.github/assets/tools/kimi-code-light.png" height="34" alt="Kimi Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/codex-dark.png"><img src="../../.github/assets/tools/codex-light.png" height="34" alt="Codex"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/grok-build-dark.png"><img src="../../.github/assets/tools/grok-build-light.png" height="34" alt="Grok Build"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/qwen-code-dark.png"><img src="../../.github/assets/tools/qwen-code-light.png" height="34" alt="Qwen Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/mistral-vibe-dark.png"><img src="../../.github/assets/tools/mistral-vibe-light.png" height="34" alt="Mistral Vibe"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/cursor-cli-dark.png"><img src="../../.github/assets/tools/cursor-cli-light.png" height="34" alt="Cursor CLI"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/github-copilot-dark.png"><img src="../../.github/assets/tools/github-copilot-light.png" height="34" alt="GitHub Copilot"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/muse-code-dark.png"><img src="../../.github/assets/tools/muse-code-light.png" height="34" alt="Muse Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/glm-agent-dark.png"><img src="../../.github/assets/tools/glm-agent-light.png" height="34" alt="GLM Agent"></picture>
</p>

Instalamos cada herramienta sin modificar, desde su editor o el ACP Registry. GLM Agent es un proyecto de la comunidad, no un producto de Z.ai. Los modelos locales funcionan con Ollama, vLLM, llama.cpp o LM Studio. Junto al agente tienes terminales en el servidor, los archivos, el diff de cada cambio y Git hasta la pull request. Respondes a sus preguntas desde el navegador, puedes parar todas las sesiones con un solo interruptor, y un registro firmado guarda lo que se ejecutó. [Qué puede hacer cada herramienta](https://docs.olivares.ai/es/reference/supported-tools/).

## Lo que no hace

- **No trae una IA propia.** Usas tus suscripciones, tus claves de API o tus modelos, y pagas directamente a sus fabricantes.
- **No ejecuta sesiones en macOS o Windows por sí solo.** Ahí necesita Docker Desktop o WSL 2.
- **No es un cortafuegos.** Una sesión llega a donde tu red la deja llegar, salvo al propio servidor.
- **No oculta un inicio de sesión personal a su propia herramienta.** Cuando entras en Claude Code con tu suscripción, ese acceso vive en tu carpeta privada del servidor, igual que en tu portátil.
- **No es lo más rápido para una persona con un portátil.** Para eso, usa directamente la herramienta del fabricante.

## Ediciones

- **Olivares AI Community**, gratis y de código abierto: todo lo que hay en esta página.
- **Olivares AI Engineer**, 19 US$ al mes: muchas sesiones en una pantalla, proveedores y carpetas compartidos, reglas, skills, conocimiento y límites de uso.
- **Olivares AI Business**, 99 US$ al mes: inicio de sesión con la identidad de tu empresa, departamentos, coste por persona y evidencias para auditorías.

El precio es por servidor, nunca por persona. [Compáralas](https://olivares.ai/es/pricing). Para varias organizaciones, o un sitio sin internet, está Olivares AI Enterprise, por contrato.

## Pregunta, o cuéntanos dónde se paró

- Una pregunta, o una instalación atascada: [Discussions](https://github.com/olivaresai/olivares/discussions)
- Un fallo: [abre un issue](https://github.com/olivaresai/olivares/issues/new/choose)
- Una vulnerabilidad: en privado, como dice [`SECURITY.md`](../../SECURITY.md)

## Más

[Inicio rápido](https://docs.olivares.ai/es/start/quickstart/) · [Documentación](https://docs.olivares.ai/es/) · [Modelo de seguridad](https://docs.olivares.ai/es/explanation/security/security-model/) · [Arquitectura](../ARCHITECTURE.md) · [Hoja de ruta](../ROADMAP.md) · [Cambios](../../CHANGELOG.md) · [Contribuir](../../.github/CONTRIBUTING.md) · [Patrocinar](https://github.com/sponsors/olivaresai)

Olivares AI Community no necesita clave de licencia y no envía telemetría. El servidor y la consola son AGPL-3.0; el SDK, los conectores y los clientes son Apache-2.0 ([licencias](../../LICENSING.md)). Se entrega sin garantía ([aviso legal](../../DISCLAIMER.md)).
