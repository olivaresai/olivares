<div align="center">

<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-banner-dark.svg">
  <img src=".github/assets/olivares-banner-light.svg" alt="Olivares AI: todas las herramientas de IA. Un servidor. Cualquier navegador." width="720">
</picture></a>

### Todas las herramientas de IA. Un servidor. Cualquier navegador.

Ejecuta los agentes oficiales de programación con IA y los modelos locales en un servidor Linux propio, para quien desarrolla en solitario, un equipo de ingeniería o todos los departamentos, sin instalar nada en el equipo de nadie.

<a href="https://olivares.ai/business"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/hero-showcase-dark.webp">
  <img src=".github/assets/hero-showcase-light.webp" alt="Olivares AI: todas las herramientas de IA, un servidor, cualquier navegador. Una sesión de Claude Code en la consola de Olivares AI, con pestañas para Antigravity, OpenCode, Kimi Code, Codex y Ollama, en ejecución en un servidor de tu propia red" width="840">
</picture></a>

**Idiomas:** [English](./README.md) · **Español** · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

[Por qué Olivares AI](#por-qué-olivares-ai) · [Qué incluye](#qué-incluye-olivares-ai-community) · [Herramientas](#las-herramientas-que-ejecuta-olivares-ai) · [Arquitectura](#arquitectura) · [Ediciones](#ediciones) · [Instalar](#instalar-en-linux) · [Primera hora](#la-primera-hora) · [Documentación](https://docs.olivares.ai)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSING.md)
[![SDK & connectors: Apache-2.0](https://img.shields.io/badge/SDK%20%26%20connectors-Apache--2.0-blue)](LICENSING.md) <!-- release -->
[![Latest release: 1.0.0](https://img.shields.io/badge/release-1.0.0-28282B)](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->
[![Contributor Covenant](https://img.shields.io/badge/Contributor%20Covenant-2.1-4baaaa)](CODE_OF_CONDUCT.md)

</div>

## Por qué Olivares AI

La mayoría de los equipos adoptan las herramientas de IA portátil a portátil: una CLI distinta en cada máquina, claves de API copiadas en dotfiles, sesiones que mueren al cerrar la tapa y ninguna forma segura de que TI o los departamentos no técnicos se sumen.

Olivares AI es el servidor de IA de una organización. TI lo instala una vez en una máquina de la red y lo gestiona allí. Todos los demás abren `https://<host>:8443` desde cualquier navegador, y no se instala nada en sus equipos. Sirve a una persona, a un equipo de diez o a una empresa de cientos.

Ejecuta las herramientas oficiales de IA tal como las entregan sus fabricantes, Claude Code primero, y no las reimplementa. Olivares AI inicia cada herramienta, la conecta con personas, carpetas, cuentas y modelos locales, guarda los secretos que necesita, la confina con el kernel de Linux y anota lo que se ejecutó en un libro de registro firmado.

| Principio | Qué significa en la práctica |
|---|---|
| **Herramientas oficiales, sin modificar** | El programa de cada fabricante, tal como se entrega, junto a los entornos de ejecución de modelos locales que uses. |
| **Sesiones en el servidor** | El trabajo se ejecuta donde están tus repositorios, tus GPU, tus hosts y tus bases de datos. Una sesión sigue en marcha cuando se cierra un portátil y se vuelve a abrir desde cualquier navegador. |
| **Privacidad garantizada por el kernel** | Las sesiones, las transcripciones y las cuentas de cada persona son suyas, también frente al administrador, y cada sesión se ejecuta confinada en Linux. |
| **Claves que usan los agentes y nadie lee** | Una clave de proveedor guardada se queda en el servidor: cada sesión recibe un token propio, nunca la clave. |
| **Personas ilimitadas en todas las ediciones** | Empieza gratis con Olivares AI Community (AGPL-3.0) para una persona o para toda una empresa. Ninguna edición cuenta puestos. |

Este repositorio es **Olivares AI Community**: el servidor, el motor y la consola web integrada, de código abierto. Ejecuta las herramientas oficiales de IA en tu propio servidor y trabaja con ellas desde el navegador: sesiones, chat, tus propios proveedores, una terminal, archivos, cambios y Git.

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-overview-dark.webp">
  <img src=".github/assets/console-overview-light.webp" width="840" alt="La pantalla Vista general de la consola de Olivares AI Community para la organización Larkspur Freight: las sesiones y las aprobaciones de hoy, las solicitudes que te necesitan y las sesiones en marcha con las herramientas oficiales de IA">
</picture>
<br><sub><b>Vista general</b>: lo que te necesita, según tus reglas, y cada sesión en marcha con su herramienta, su modelo y su coste.</sub>
<br><br>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-changed-files-dark.webp">
  <img src=".github/assets/console-changed-files-light.webp" width="840" alt="Una sesión de Claude Code en la consola de Olivares AI Community: la conversación, el diff de la edición que hizo en el componente de pago (checkout) y el panel Cambios con los archivos que cambió">
</picture>
<br><sub><b>Sesión</b>: la conversación, el diff de cada edición y los archivos que cambió la sesión, listos para Git y una pull request.</sub>
</div>

## Qué incluye Olivares AI Community

- **Sesiones, chat y subagentes.** Inicia, sigue, dirige, detén y reanuda sesiones de las herramientas oficiales desde el navegador, y sigue cada llamada a herramienta y cada subagente mientras se ejecutan. [Las herramientas](#las-herramientas-que-ejecuta-olivares-ai) enumera las que ejecuta esta versión.
- **Tus propios proveedores y modelos locales.** Un inicio de sesión de un proveedor, una clave de API, un endpoint o un modelo local (Ollama, vLLM, llama.cpp). Una clave guardada se queda en el servidor: la herramienta recibe un token para su sesión, nunca la clave.
- **Una terminal real** en cada sesión, en el host Linux junto al agente, con varias terminales, pestañas y vista dividida.
- **Archivos, cambios y Git.** Explora, sube y descarga archivos, lee lo que la sesión ha cambiado como un diff y llévalo con Git hasta la pull request.
- **Usuarios locales, copia de seguridad y actualización.** Sin límite de personas. Cada instalación hace una copia de seguridad diaria y prueba una restauración cada semana.
- **Sesiones confinadas por el sistema operativo.** En Linux cada sesión se ejecuta confinada, y las sesiones, las transcripciones y las cuentas de cada persona son suyas, también frente al administrador. El confinamiento depende de la herramienta y de la conexión: consulta las [herramientas compatibles](https://docs.olivares.ai/es/reference/supported-tools/#el-confinamiento-depende-de-la-conexión). La red es de tu organización: su router, su cortafuegos, su DNS y su Linux, no Olivares AI, deciden a qué direcciones llega una sesión ([destinos de red por herramienta](https://docs.olivares.ai/reference/network-destinations/)).
- **Tus propias aprobaciones, la parada de emergencia y el registro firmado.** Tú respondes a las confirmaciones y preguntas que plantea tu agente, un interruptor detiene todas las sesiones y un registro de lo que se ejecutó, encadenado por hash y firmado con Ed25519, se puede verificar con `olivares audit verify`.
- **Comprobaciones deny-closed.** Olivares AI tiene cuatro puntos de aplicación deny-closed que comprueban una acción antes de que se ejecute. Olivares AI Community incluye dos: el hook de Claude Code y la puerta de las llamadas a herramientas MCP. El proxy de modelos forma parte de Olivares AI Engineer, y la delegación entre agentes, de Olivares AI Business.

## Las herramientas que ejecuta Olivares AI

Cada herramienta se ejecuta sin modificar, como el programa del propio fabricante, junto con los modelos que elijas, bajo un mismo espacio de trabajo y un mismo conjunto de reglas:

| Tipo | En esta versión | Cómo se conecta |
|---|---|---|
| **Herramientas oficiales de IA** | **Claude Code** primero; **Codex**, **Antigravity** (la herramienta de Google), **Grok Build**, **OpenCode** y **Cursor CLI** | El inicio de sesión propio del fabricante, una clave de API o un proveedor que añades en Olivares AI. |
| **Desde el ACP Registry** | **Muse Code**, **Qwen Code**, **Mistral Vibe**, **Kimi Code**, **GLM Agent** y **GitHub Copilot** | Qwen Code, Mistral Vibe, Kimi Code y GLM Agent también se ejecutan con un proveedor que añades en Olivares AI, y GitHub Copilot inicia sesión a través de Olivares AI con un código de dispositivo. Muse Code se ejecuta con el inicio de sesión que ya guarda el directorio personal de su perfil: iniciar su sesión a través de Olivares AI aún no está en esta versión. |
| **Proveedores y modelos locales** | Claves de Anthropic, OpenAI, Google, xAI, DeepSeek, Mistral, Kimi y Z.ai; endpoints compatibles con OpenAI; **Ollama**, **vLLM** y **llama.cpp** | Se añaden una vez en el servidor, así que las cuentas en la nube y los modelos de tus propias GPU aparecen juntos en un mismo selector. |

Cada sesión se ejecuta confinada por el sistema operativo; hasta dónde llega el confinamiento depende de la herramienta y de cómo inicia sesión o se conecta. Qué puede hacer cada herramienta en una sesión y el confinamiento según el tipo de inicio de sesión: [herramientas compatibles](https://docs.olivares.ai/es/reference/supported-tools/).

## Arquitectura

Olivares AI es un único binario de Go autoalojado para Linux con la consola web integrada: **33 módulos** y **136 integraciones** detrás de una API REST, un subconjunto acotado de gRPC, una CLI y un proveedor de Terraform. Guarda sus datos en SQLite de serie, o en PostgreSQL con seguridad a nivel de fila forzada.

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/02-architecture-dark.svg">
  <img src=".github/assets/02-architecture-light.svg" width="840" alt="Arquitectura de Olivares AI: las herramientas oficiales de IA, los modelos locales, los servidores MCP, las skills y la memoria, y 136 integraciones se conectan a un único servidor Linux autoalojado; dentro, un binario de Go con una consola web integrada, 33 módulos confinados, políticas en cuatro puntos de aplicación deny-closed y un libro de auditoría firmado sobre SQLite o PostgreSQL; sirve la consola web, las API REST y gRPC, las terminales del host y Git, y la CLI">
</picture>
</div>

Cómo encaja todo, sus límites de confianza y su mapa de paquetes: [`ARCHITECTURE.md`](ARCHITECTURE.md).

## Ediciones

Ninguna edición limita el número de personas. Una licencia está activa en un solo servidor a la vez.

| Edición | Precio | Qué es |
|---|---|---|
| **Olivares AI Community** | Gratis, AGPL-3.0 | Ejecuta las herramientas oficiales de IA en tu propio servidor y trabaja con ellas desde el navegador: todo lo que se enumera arriba. |
| **Olivares AI Engineer** | US$19 al mes o US$190 al año | Todo lo de Olivares AI Community, más lo que gestiona una persona avanzada o un equipo pequeño: el **cockpit** de muchas sesiones, el **mapa de acceso**, **reglas**, **skills**, **conocimiento**, **memoria** de los agentes, **servidores MCP**, el punto de aplicación del proxy de modelos, uso y límites (el tuyo y, para los administradores, el de cada persona y el total), carpetas concedidas a personas, proveedores compartidos y los secretos que usan tus agentes. |
| **Olivares AI Business** | US$99 al mes o US$990 al año | Todo lo de Olivares AI Engineer, más lo que necesita una empresa: cada persona inicia sesión con la identidad de la organización (usuarios internos, LDAP/AD, Keycloak o cualquier SSO), **grupos y departamentos**, carpetas, proveedores, conexiones y secretos concedidos a personas, grupos y departamentos, el **portal del miembro** para las personas que nunca abren una terminal, el uso por departamento, el coste por persona y por departamento, la supervisión, la exportación y la retención del registro, y la flota. Sus Compliance Packs vinculan las evidencias a **26 catálogos de marcos** y generan informes para tu equipo de seguridad y tus auditores. |
| **Olivares AI Enterprise** | Por contrato | Varias organizaciones en un mismo despliegue y sitios aislados de la red (air-gapped). |
| **Olivares AI Server** | Olivares AI Community; una licencia añade Olivares AI Engineer u Olivares AI Business | El sistema instalable sobre AlmaLinux 10 con SELinux en modo enforcing (una ISO, un disco qcow2 y un OVA) que arranca directamente en las ediciones anteriores. |

Una licencia en el servidor activa Olivares AI Engineer u Olivares AI Business en el build con licencia ([instalar una licencia](https://docs.olivares.ai/es/how-to/install-a-license/)). [Compara ediciones y compra](https://olivares.ai/pricing) · [Olivares AI Business](https://olivares.ai/business) · [Qué es abierto y qué es comercial](LICENSING.md)

## Instalar en Linux

Linux es la plataforma del servidor: las sesiones necesitan un host Linux, y todos los demás se conectan desde un navegador en cualquier sistema. Elige un método y copia su bloque. Cada versión está firmada. Los bloques de paquetes verifican lo que descargan antes de instalarlo, y la imagen de Docker tiene su propio paso de verificación ([verifica una descarga tú mismo](INSTALL.md#verifying-a-release)). La comprobación de instalación de la versión cubre el paquete `.rpm` en AlmaLinux 10, el paquete `.deb` en Debian 12 y 13 y Ubuntu 24.04 y 26.04 LTS, y la imagen de contenedor: consulta [qué está cualificado](INSTALL.md#installation-qualification).

**Antes de copiar un bloque de paquetes:** comprueba la firma de la versión con `cosign` (Sigstore), que una máquina AlmaLinux, Debian o Ubuntu recién instalada no trae; instala cosign primero ([verificar una versión](INSTALL.md#verifying-a-release)).

<!-- install-blocks -->
**AlmaLinux 10.** El paquete añade un usuario `olivares` sin inicio de sesión y un servicio reforzado, trae `git` y, en un host con systemd en ejecución, arranca el servicio.

<!-- release -->
```sh
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares_1.0.0_linux_amd64.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares-selinux_1.0.0_linux_noarch.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep -E ' olivares(-selinux)?_1.0.0_linux_(amd64|noarch).rpm$' checksums.txt | sha256sum -c &&
sudo dnf install -y ./olivares-selinux_1.0.0_linux_noarch.rpm ./olivares_1.0.0_linux_amd64.rpm && sudo systemctl enable --now olivares
```
<!-- /release -->

**Debian 12, Debian 13, Ubuntu 24.04 LTS y Ubuntu 26.04 LTS.** El paquete añade un usuario `olivares` sin inicio de sesión y un servicio reforzado, y en un host con systemd en ejecución lo arranca. El bloque ejecuta primero `apt-get update`: el paquete depende de `git`, que las listas de paquetes de una máquina nueva pueden no ofrecer todavía. En Ubuntu 24.04 y posteriores, el paquete también carga el perfil de AppArmor que permite a las sesiones crear sus espacios de nombres de usuario; no hace falta nada más.

<!-- release -->
```sh
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares_1.0.0_linux_amd64.deb" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep ' olivares_1.0.0_linux_amd64.deb$' checksums.txt | sha256sum -c &&
sudo apt-get update && sudo apt-get install -y ./olivares_1.0.0_linux_amd64.deb && sudo systemctl enable --now olivares
```
<!-- /release -->

En un host con firewalld, el valor por defecto de una instalación Server de AlmaLinux, las otras máquinas solo llegan a la consola cuando abres sus puertos: `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`. En Ubuntu con ufw: `sudo ufw allow 'Olivares AI'`. El mensaje de instalación del paquete imprime el comando correspondiente.

Todos los archivos de la versión: la <!-- release -->[página de la versión](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->.

**Docker.** Multiarquitectura. La imagen se basa en AlmaLinux 10, el sistema de Olivares AI Server (con Node.js 24 para las herramientas de los agentes), y se ejecuta como usuario sin privilegios. En amd64 necesita una CPU con x86-64-v2, que tiene todo procesador de 64 bits de Intel y AMD desde 2009 aproximadamente; los procesadores anteriores y los modelos de CPU qemu64 y kvm64 de las máquinas virtuales no están soportados, así que da a una máquina virtual el modelo de CPU del anfitrión o x86-64-v2. Escucha en todas las interfaces del host; pon `127.0.0.1:` delante de cada `-p` para dejarlo solo en local. Descarga la imagen:

<!-- release -->
```sh
docker pull docker.io/olivaresai/olivares:1.0.0 &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' docker.io/olivaresai/olivares:1.0.0) &&
cosign verify "$img" \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if grep -qsw userns_create /sys/kernel/security/apparmor/features/namespaces/mask; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf |
    sudo tee /etc/apparmor.d/olivares-sessions >/dev/null &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --restart unless-stopped --name olivares --hostname olivares -p 8443:8443 -p 8444:8444 \
  --security-opt no-new-privileges --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  "$img" \
  serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```
<!-- /release -->

`OLIVARES_PUBLIC_URL` es la dirección que se abre desde otras máquinas. Dentro del contenedor el servidor solo ve el nombre y las direcciones del propio contenedor, así que su certificado, la dirección que muestra y sus passkeys siguen este ajuste: `hostname -f` da el nombre completo de este host, el mismo que muestran los paquetes. Si se llega al servidor por otro nombre, ponga ese nombre, con el puerto que publica el primer `-p`.

Cada imagen está firmada sin claves con Sigstore. El bloque comprueba con cosign (debe estar instalado) la firma del digest que acabas de descargar y se detiene si la comprobación falla. Antes de ejecutar el contenedor, extrae los perfiles de la imagen, porque las sesiones necesitan el perfil de seccomp que incluye la imagen y, en los hosts cuyo AppArmor restringe los espacios de nombres de usuario (Debian 13, Ubuntu 24.04 y posteriores), el perfil de AppArmor, que el bloque carga con `sudo`. `--security-opt systempaths=unconfined` permite que las sesiones confinadas multiusuario monten su propio `/proc`, mientras el perfil AppArmor de sesión bloquea las rutas del host que Docker deja de enmascarar. Ejecuta la imagen por el digest que verificó, no por la etiqueta: consulta [Docker](INSTALL.md#docker) para Docker Compose (`deploy/compose/docker-compose.yml`) y [Windows](https://docs.olivares.ai/how-to/install-on-windows/) para `OlivaresAI-Setup-<version>-x64.exe` (verificado con `checksums.txt` y `cosign`), `install.ps1` (WSL 2), Docker Desktop y la ISO de servidor.
<!-- /install-blocks -->

## La primera hora

1. **Lee el token de configuración de un solo uso.** Se imprime una sola vez y solo se guarda como hash. Usa la línea de tu método de instalación:

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
   ```

   La primera línea es para un paquete: el journal, que pueden leer otras cuentas además de root, nunca muestra el token, así que este comando genera uno y lo imprime una vez en tu terminal. La segunda línea es para Docker.
2. **Abre la consola desde otra máquina:** `https://<name>:8443`, donde `<name>` es el nombre de host o la dirección del servidor. Un navegador acepta el certificado solo para un nombre que este incluya. Si la gente va a escribir otro nombre, decláralo con `OLIVARES_PUBLIC_URL` antes del primer arranque, o después en **Ajustes**, **Dirección del servidor**: [instalar en tu red](https://docs.olivares.ai/es/how-to/install-on-your-network/).
3. **Confía en la autoridad de certificación del servidor.** El servidor creó su propia autoridad de certificación y firmó su certificado con ella, por eso el navegador avisa. Descarga la autoridad desde `https://<name>:8443/v1/server/ca.crt` o abre `https://<name>:8443/trust`, compara sus huellas con las del panel de configuración y añádela una vez al navegador o al sistema de cada máquina. Si tu empresa ya tiene una autoridad de certificación, sube en su lugar el certificado de la empresa en **Ajustes**, **Certificado**.
4. **Crea el primer administrador** con el token de configuración, tu correo electrónico y una contraseña.
5. **Inicia sesión en una herramienta o añade un modelo.** Abre **Herramientas de IA**, instala la herramienta que quieras y completa su propio inicio de sesión, o añade una clave de API o un modelo local en **Herramientas de IA**.
6. **Inicia una sesión.** Abre **Sesiones**, elige **Nueva sesión**, una herramienta lista y una carpeta, y pulsa **Iniciar**.
7. **Añade a las personas que lo usarán.** Abre **Personas**, invita a cada persona y define una contraseña inicial. Cada persona elige su propia contraseña en el primer inicio de sesión, y sus sesiones, cuentas y bóveda siguen siendo suyas.

Los mismos pasos con cada pantalla: [Quickstart](https://docs.olivares.ai/es/start/quickstart/) · [Tu primera hora](https://docs.olivares.ai/es/how-to/first-hour/).

## Documentación

Todo está en [docs.olivares.ai](https://docs.olivares.ai):

- **Primeros pasos:** [Qué es Olivares AI](https://docs.olivares.ai/es/start/what-is-olivares-ai/) · [Quickstart](https://docs.olivares.ai/es/start/quickstart/) · [Tu primera hora](https://docs.olivares.ai/es/how-to/first-hour/)
- **Operación:** [Instalar en tu red](https://docs.olivares.ai/es/how-to/install-on-your-network/) · [Copia de seguridad y restauración](https://docs.olivares.ai/es/how-to/backup-and-restore/) · [Actualizar y revertir](https://docs.olivares.ai/es/how-to/upgrade-and-rollback/) · [Reforzar una instalación](https://docs.olivares.ai/es/how-to/security-hardening/)
- **Referencia:** [Herramientas compatibles](https://docs.olivares.ai/es/reference/supported-tools/) · [Destinos de red](https://docs.olivares.ai/reference/network-destinations/) · Olivares AI tiene 33 módulos y 136 integraciones: [todos los módulos](https://docs.olivares.ai/es/reference/modules/overview/) · [todos los conectores](connectors/README.md) · Cómo encaja todo: [`ARCHITECTURE.md`](ARCHITECTURE.md)
- **Versiones:** [GitHub](https://github.com/olivaresai/olivares/releases) · [`CHANGELOG.md`](CHANGELOG.md)

## Seguridad

¿Has encontrado una vulnerabilidad? Comunícala en privado siguiendo [`SECURITY.md`](SECURITY.md). Olivares AI no tiene telemetría obligatoria. Olivares AI Community nunca llama a Olivares AI. Un servidor activado con una licencia de Olivares AI Engineer u Olivares AI Business renueva su arrendamiento con el servicio de licencias; un servidor con licencia por archivo no hace ninguna llamada. Cuando una comprobación de uno de los cuatro puntos de aplicación deny-closed no puede decidir, la acción no se ejecuta. [Modelo de seguridad](https://docs.olivares.ai/es/explanation/security/security-model/) · [Reforzar una instalación](https://docs.olivares.ai/es/how-to/security-hardening/).

## Contribuir

Las contribuciones son bienvenidas. [`CONTRIBUTING.md`](CONTRIBUTING.md) explica la preparación del entorno, el sign-off y cómo encajan los conectores. [Código de conducta](CODE_OF_CONDUCT.md) · [Gobernanza](GOVERNANCE.md).

## Soporte

Los errores y las preguntas van a los issues y a las discusiones de GitHub: [`SUPPORT.md`](SUPPORT.md) explica cuál usar. Olivares AI se desarrolla de forma abierta. Si te resulta útil, apoya su desarrollo en GitHub Sponsors o invítanos a un café en Ko-fi. Los patrocinadores que quieran aparecer figuran en [`SUPPORTERS.md`](SUPPORTERS.md). El patrocinio no es un contrato de soporte.

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

## Licencia

El motor, los módulos y la consola son **AGPL-3.0-only**; el SDK, los conectores y los clientes son **Apache-2.0**. El código comercial se compila por separado y no está en este repositorio; licencias comerciales: `enterprise@olivares.ai`. Las contribuciones necesitan un sign-off DCO (`git commit -s`) y el [CLA](CLA.md).

> Se proporciona **tal cual**, sin garantía de ningún tipo ni responsabilidad por pérdida de datos, interrupción del negocio o lucro cesante. Consulta [`DISCLAIMER.md`](DISCLAIMER.md).

---

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-mark-dark.svg">
  <img src=".github/assets/olivares-mark-light.svg" alt="Olivares AI" width="44">
</picture>

<sub><strong>Todas las herramientas de IA. Un servidor. Cualquier navegador.</strong> · Ground truth para la IA empresarial · <a href="https://olivares.ai">olivares.ai</a> · <a href="LICENSING.md">AGPL-3.0 + comercial</a></sub>

</div>
