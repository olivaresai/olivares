<div align="center">
<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-hero-dark.webp">
  <img src="../../.github/assets/readme-hero-light.webp" width="880" alt="Olivares AI. Todas las herramientas de IA. Un servidor. Cualquier navegador. La Vista general de la consola muestra una solicitud que necesita aprobación, seis sesiones en marcha con Claude Code, Antigravity, OpenCode, Kimi Code, Codex y un modelo local, las herramientas listas y el registro firmado verificado.">
</picture></a><br><sub>Imagen dibujada con datos de ejemplo.</sub>

**Tu propio servidor de IA.** Instálalo una vez en Linux y todo el mundo trabaja con las herramientas oficiales de IA y tus modelos locales desde el navegador: una persona, un equipo o una empresa entera.

[**Instalar**](#instalar) · [Primera sesión](#primera-sesión) · [Qué incluye](#qué-incluye) · [Ediciones](#ediciones) · [Demo en vivo](https://demo.olivares.ai) · [Documentación](https://docs.olivares.ai/es/)

[![Última versión](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=release)](https://github.com/olivaresai/olivares/releases/latest)
[![AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-28282B)](../../LICENSING.md)
[![Discussions](https://img.shields.io/badge/questions-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · **Español** · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

</div>

## Instalar

<p>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/almalinux-dark.png"><img src="../../.github/assets/systems/almalinux-light.png" height="34" alt="AlmaLinux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/rocky-dark.png"><img src="../../.github/assets/systems/rocky-light.png" height="34" alt="Rocky Linux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/redhat-dark.png"><img src="../../.github/assets/systems/redhat-light.png" height="34" alt="Red Hat Enterprise Linux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/fedora-dark.png"><img src="../../.github/assets/systems/fedora-light.png" height="34" alt="Fedora"></picture></a>
<a href="#deb"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/debian-dark.png"><img src="../../.github/assets/systems/debian-light.png" height="34" alt="Debian"></picture></a>
<a href="#deb"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/ubuntu-dark.png"><img src="../../.github/assets/systems/ubuntu-light.png" height="34" alt="Ubuntu"></picture></a>
<a href="#opensuse"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/opensuse-dark.png"><img src="../../.github/assets/systems/opensuse-light.png" height="34" alt="openSUSE"></picture></a>
<a href="#alpine"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/alpine-dark.png"><img src="../../.github/assets/systems/alpine-light.png" height="34" alt="Alpine Linux"></picture></a>
<a href="../INSTALL-OTHER-WAYS.md#arch-linux"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/arch-dark.png"><img src="../../.github/assets/systems/arch-light.png" height="34" alt="Arch Linux"></picture></a>
<a href="#docker"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/docker-dark.png"><img src="../../.github/assets/systems/docker-light.png" height="34" alt="Docker"></picture></a>
<a href="#windows"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/windows-dark.png"><img src="../../.github/assets/systems/windows-light.png" height="34" alt="Windows"></picture></a>
<a href="#macos"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/macos-dark.png"><img src="../../.github/assets/systems/macos-light.png" height="34" alt="macOS"></picture></a>
<a href="#server"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/server-dark.png"><img src="../../.github/assets/systems/server-light.png" height="34" alt="Olivares AI Server"></picture></a>
</p>

**En un servidor Linux, un solo comando.** Reconoce tu sistema, instala el paquete firmado y arranca el servicio:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
```

Los paquetes están probados en AlmaLinux, Rocky Linux y RHEL 10, Fedora 44 y 45, Debian 12 y 13, Ubuntu 24.04 y 26.04, y openSUSE Leap 16. Los comandos son para `bash`, `sh` y `zsh`. En `fish`, ejecuta antes `bash`.

Después abre `https://<servidor>:8443` desde cualquier ordenador y sigue [Primera sesión](#primera-sesión). Para usar el gestor de paquetes de tu sistema, u otra plataforma, abre su bloque:

<details>
<summary><a id="rpm"></a><b>AlmaLinux, Rocky Linux, RHEL y Fedora</b></summary>

AlmaLinux 10, Rocky Linux 10, RHEL 10, Fedora 44 y Fedora 45. Incluye la política de SELinux.

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="deb"></a><b>Debian y Ubuntu</b></summary>

Debian 12 y 13, Ubuntu 24.04 y 26.04. Incluye el perfil de AppArmor.

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="opensuse"></a><b>openSUSE Leap 16</b></summary>

```sh
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="alpine"></a><b>Alpine Linux</b></summary>

Como root:

```sh
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

</details>

<details>
<summary><a id="docker"></a><b>Docker</b></summary>

En cualquier equipo con Docker Engine. El bloque toma la última versión, lee de la imagen los perfiles de seguridad de las sesiones y arranca el servidor:

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
img=docker.io/olivaresai/olivares:$tag && { docker pull $img || img=ghcr.io/olivaresai/olivares:$tag; } && apparmor= &&
docker run --rm --entrypoint cat $img \
  /usr/share/olivares/olivares-sessions.json > olivares-sessions.json &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat $img \
    /usr/share/olivares/olivares-sessions.conf > olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --name olivares --hostname olivares --restart unless-stopped \
  -p 8443:8443 -p 8444:8444 -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  --device /dev/net/tun --security-opt no-new-privileges \
  --security-opt systempaths=unconfined \
  --security-opt seccomp=olivares-sessions.json $apparmor \
  $img serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```

El token de configuración está en el registro del contenedor:

```sh
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
```

La misma imagen está en `ghcr.io/olivaresai/olivares:$tag`, para amd64 y arm64. Con un archivo que puedes guardar en Git, PostgreSQL y copias de seguridad: [Docker Compose](../INSTALL-OTHER-WAYS.md#docker-compose).

</details>

<details>
<summary><a id="windows"></a><b>Windows</b></summary>

En PowerShell, como administrador. Instala la versión de Linux en su propio entorno WSL 2, la arranca con Windows y abre la consola:

```powershell
irm https://olivares.ai/olivares/install.ps1 | iex
```

También hay un programa de instalación, `OlivaresAI-Setup-<version>-x64.exe`, en la [última versión](https://github.com/olivaresai/olivares/releases/latest). Windows 11 22H2 o posterior: [todos los pasos](https://docs.olivares.ai/es/how-to/install-on-windows/).

</details>

<details>
<summary><a id="macos"></a><b>macOS</b></summary>

La línea de comandos y la consola, con Homebrew:

```sh
brew install olivaresai/tap/olivares && olivares quickstart
```

Para ejecutar sesiones en el Mac, usa [Docker Desktop](../../deploy/compose/README.md#session-confinement-on-docker-desktop).

</details>

<details>
<summary><a id="server"></a><b>Olivares AI Server: ISO, qcow2 y OVA</b></summary>

El sistema operativo y Olivares AI en una sola imagen, para una máquina vacía. Queda listo en el primer arranque. Descárgalo de la [última versión de Server](https://github.com/olivaresai/olivares-server/releases/latest).

| Dónde | Imagen |
|---|---|
| Un servidor físico o cualquier máquina virtual | `olivares-appliance-server-amd64.iso` |
| Lo mismo, con escritorio GNOME | `olivares-appliance-server-gnome-amd64.iso` |
| Proxmox, KVM y libvirt | `olivares-appliance-server-amd64.qcow2` |
| VMware y VirtualBox | `olivares-appliance-server-amd64.ova` |

Desde 2 vCPU (x86-64-v3), 4 GB de memoria y 12 GB de disco: [Proxmox y vSphere, paso a paso](https://docs.olivares.ai/es/how-to/deploy-olivares-ai-server-appliance-on-proxmox-ve-and-vmware-vsphere/).

</details>

Con un paquete, las versiones nuevas llegan con las actualizaciones del sistema. La huella de la clave del repositorio es `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`.

Más formas, cada una con sus comandos: [Arch Linux, un `.rpm`, `.deb` o `.apk` descargado, el binario solo, desde el código fuente](../INSTALL-OTHER-WAYS.md). Para comprobar lo que descargas: [verificar una versión](../../INSTALL.md#verifying-a-release).

## Primera sesión

1. **Muestra el token de configuración** en el servidor:

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   ```

2. **Abre `https://<servidor>:8443`** en cualquier navegador, desde un ordenador o un móvil. El servidor firma su propio certificado: confía en él una vez en `https://<servidor>:8443/trust`.

   <details>
   <summary>Si hay un cortafuegos, abre sus puertos</summary>

   ```sh
   # firewalld: AlmaLinux, Rocky Linux, RHEL, Fedora, openSUSE
   sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
   # ufw: Debian, Ubuntu
   sudo ufw allow 'Olivares AI'
   ```

   </details>

3. **Crea el administrador** con el token.
4. En **Herramientas de IA**, instala una herramienta e inicia sesión en ella. Una clave de API o un modelo local se añaden en **Proveedores**.
5. En **Sesiones**, elige una carpeta y empieza.

Pantalla a pantalla: [Tu primera hora](https://docs.olivares.ai/es/how-to/first-hour/).

## Qué incluye

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Una sesión de Claude Code en la consola: la conversación con un push que espera aprobación, un agente principal con tres subagentes, el diff de un archivo Go con los botones Commit y Create PR, y dos terminales que ejecutan go test y git diff.">
</picture><br><sub>Una sesión: la conversación, sus subagentes, el diff, la pull request y las terminales. Imagen dibujada con datos de ejemplo.</sub>
</p>

- **Todas las herramientas oficiales, una junto a otra.** Cada una se instala sin modificar, y cada persona usa su propia cuenta. GLM Agent es un proyecto de la comunidad, no un producto de Z.ai.
- **Tus claves y tus modelos.** Una clave de API se queda en el servidor y cada sesión recibe un token propio. Los modelos locales van con Ollama, vLLM, llama.cpp o LM Studio.
- **Trabajo que sigue.** Cierra el portátil y la sesión continúa en el servidor. Retómala desde el móvil.
- **Terminal, archivos y Git.** Varias terminales, el diff de cada cambio y Git hasta la pull request.
- **Sesiones confinadas por Linux.** Namespaces, seccomp y Landlock alrededor de cada una. Las sesiones y las cuentas de cada persona son suyas.
- **Tú decides.** Aprueba lo importante desde el navegador, detén todas las sesiones con un interruptor y comprueba el registro firmado con `olivares audit verify`.
- **Sin límite de personas,** en ninguna edición.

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

Qué puede hacer cada herramienta en una sesión: [herramientas compatibles](https://docs.olivares.ai/es/reference/supported-tools/).

## Ediciones

El precio es por servidor, sin límite de personas. Cada edición incluye la anterior, y una licencia la activa en el servidor que ya tienes.

| | Para | Añade |
|---|---|---|
| **Olivares&nbsp;AI&nbsp;Community**<br>Gratis,&nbsp;AGPL-3.0 | Una persona, una familia, un primer equipo | Sesiones, chat, tus propios proveedores, terminal, archivos, Git, aprobaciones y el registro firmado |
| **Olivares&nbsp;AI&nbsp;Engineer**<br>19&nbsp;US$&nbsp;al&nbsp;mes | Una persona avanzada o un equipo pequeño | Muchas sesiones en una pantalla, el mapa de accesos, reglas, skills, conocimiento, memoria, servidores MCP, uso y límites, proveedores compartidos, carpetas concedidas a personas y secretos que los agentes usan y nadie lee |
| **Olivares&nbsp;AI&nbsp;Business**<br>99&nbsp;US$&nbsp;al&nbsp;mes | Una empresa | Acceso con tu directorio (LDAP, SAML, OIDC, SCIM), grupos y departamentos, conexiones a tus servidores, bases de datos y API, un portal para quien no programa, coste por persona y departamento, y evidencias para auditorías |
| **Olivares&nbsp;AI&nbsp;Enterprise**<br>Por&nbsp;contrato | Varias organizaciones, o un sitio sin internet | Muchas organizaciones en un mismo despliegue e instalaciones aisladas de la red |

### Olivares AI Engineer

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-engineer-dark.webp">
  <img src="../../.github/assets/readme-engineer-light.webp" width="880" alt="Olivares AI Engineer: seis sesiones en marcha en una pantalla con Claude Code, Antigravity, Kimi Code, Codex, OpenCode y Grok Build, con pruebas, un diff, un push que espera aprobación y un modelo local. Debajo, las tareas, los relevos entre agentes y un mapa de lo que cada sesión leyó, escribió y llamó.">
</picture>
</p>

### Olivares AI Business

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-business-dark.webp">
  <img src="../../.github/assets/readme-business-light.webp" width="880" alt="Olivares AI Business: un servidor para ingeniería, finanzas, operaciones y legal, con las personas del directorio de la empresa. Un despliegue espera una segunda aprobación, finanzas cruza facturas con pedidos sin terminal, un evento firmado arranca un agente y un flujo compara contratos. El servidor guarda las claves de GitHub, servidores SSH, PostgreSQL, API HTTP y servidores MCP, y lleva el registro firmado.">
</picture>
</p>

### Olivares AI Server

El sistema, el motor y las herramientas en una sola imagen, para una máquina vacía. [Instálalo](#server).

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-server-dark.webp">
  <img src="../../.github/assets/readme-server-light.webp" width="880" alt="Qué contiene Olivares AI Server: las personas, los programas, SSH y el administrador entran por los puertos que abre firewalld. El motor guarda el acceso, los roles, las aprobaciones, la parada de emergencia, las claves, el proxy de cada sesión, el registro firmado y los certificados. Cada herramienta se ejecuta tras namespaces, seccomp y Landlock, sobre AlmaLinux 10 con SELinux, firewalld y Cockpit.">
</picture>
</p>

[Comparar las ediciones](https://olivares.ai/pricing) · [Activar una licencia](https://docs.olivares.ai/es/how-to/install-a-license/) · [Probar la demo](https://demo.olivares.ai)

## Documentación

[Inicio rápido](https://docs.olivares.ai/es/start/quickstart/) · [Tu primera hora](https://docs.olivares.ai/es/how-to/first-hour/) · [En tu red](https://docs.olivares.ai/es/how-to/install-on-your-network/) · [Docker](https://docs.olivares.ai/es/how-to/docker-deployment/) · [Copia y restauración](https://docs.olivares.ai/es/how-to/backup-and-restore/) · [Actualizar](https://docs.olivares.ai/es/how-to/upgrade-and-rollback/) · [Reforzar la seguridad](https://docs.olivares.ai/es/how-to/security-hardening/) · [Modelo de seguridad](https://docs.olivares.ai/es/explanation/security/security-model/) · [Arquitectura](../ARCHITECTURE.md) · [Hoja de ruta](../ROADMAP.md) · [Cambios](../../CHANGELOG.md)

Olivares AI Community no necesita clave de licencia, no envía telemetría y nunca se conecta con nosotros.

## Comunidad

- Una pregunta, o una instalación atascada: [Discussions](https://github.com/olivaresai/olivares/discussions).
- Un fallo: [abre una issue](https://github.com/olivaresai/olivares/issues/new/choose). Una vulnerabilidad: en privado, como indica [`SECURITY.md`](../../SECURITY.md).
- Un cambio: [`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md) explica la preparación y la firma.

<div align="center">

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="44" height="44"></a>

<sub><strong>Todas las herramientas de IA. Un servidor. Cualquier navegador.</strong><br>
Servidor y consola: AGPL-3.0. SDK, conectores y clientes: Apache-2.0. <a href="../../LICENSING.md">Licencias</a> · <a href="../../DISCLAIMER.md">Aviso legal</a> · <a href="https://olivares.ai">olivares.ai</a></sub>

</div>
