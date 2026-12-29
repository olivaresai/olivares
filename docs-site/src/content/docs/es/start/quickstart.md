---
title: Inicio rápido
description: >-
  Instala Olivares AI en un servidor Linux con dos comandos, ábrelo desde tu ordenador y empieza la primera sesión con Claude Code u otra herramienta de IA.
---

Necesitas un servidor Linux en el que puedas usar `sudo` y un ordenador con navegador.

## 1. Instálalo en el servidor

<!-- olv-check: skip: installs from the published package repository, not the binary built from this tree -->
```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

El primer comando instala el paquete firmado y arranca el servicio. El segundo muestra un código de configuración de un solo uso.

Para Docker, Windows, macOS o una imagen de servidor ya preparada, consulta [otras formas de instalar](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md). Para instalarlo en toda una empresa, consulta [instalar en tu red](/es/how-to/install-on-your-network/).

**Para probarlo sin root**, ejecuta estos comandos en su lugar y deja el terminal abierto:

<!-- olv-check: skip: installs the latest published release, not the build of this tree; the check runs the binary built from this tree as `olivares` -->
```bash
curl -fsSL https://olivares.ai/olivares/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
```

<!-- olv-check: background -->
```bash
olivares quickstart
```

`olivares quickstart` muestra la dirección y el código. En Ubuntu 24.04 y posteriores, el instalador ofrece en su lugar el paquete firmado y pregunta antes de ejecutar `sudo`.

## 2. Ábrelo desde tu ordenador

1. Abre `https://<server>:8443`. El navegador te avisa porque el servidor firma su propio certificado. La página `https://<server>:8443/trust` explica cómo confiar en él una sola vez.
2. Pega el código y escribe tu correo y una contraseña. Ya eres el administrador.
<!-- olv-act: first-admin -->

## 3. Inicia sesión en una herramienta

Abre **Herramientas de IA**, instala la que quieras e inicia sesión con tu propia cuenta. Para usar una clave de API o un modelo local, elige **Proveedores**: consulta [añadir un proveedor](/es/how-to/add-a-provider/).

<img class="light:sl-hidden" src="/overview/05-connect-account-dark.webp" alt="El diálogo para iniciar sesión en Claude Code: un botón abre la página de inicio de sesión y un campo recibe el código de esa página.">
<img class="dark:sl-hidden" src="/overview/05-connect-account-light.webp" alt="El diálogo para iniciar sesión en Claude Code: un botón abre la página de inicio de sesión y un campo recibe el código de esa página.">

## 4. Empieza una sesión

1. Abre **Sesiones** y elige **Nueva sesión**.
2. Elige la herramienta y una carpeta del servidor.
3. Pulsa **Iniciar** y escribe lo que quieres hacer.

El agente trabaja en el servidor, así que puedes cerrar el navegador y volver más tarde. En la sesión, **Abrir terminal** te da un terminal en la misma carpeta y **Cambios** muestra el diff.

<img class="light:sl-hidden" src="/overview/03-session-dark.webp" alt="Una sesión: la conversación, cada comando y cada cambio, y los archivos que han cambiado.">
<img class="dark:sl-hidden" src="/overview/03-session-light.webp" alt="Una sesión: la conversación, cada comando y cada cambio, y los archivos que han cambiado.">

## Si algo te detiene

- **La página no abre:** abre el puerto TCP 8443 en el cortafuegos del servidor.
- **`this server cannot confine sessions`:** el servidor es un Mac, o su Linux no permite el confinamiento. En Mac o Windows, ejecútalo en [Docker Desktop](https://github.com/olivaresai/olivares/blob/main/deploy/compose/README.md#session-confinement-on-docker-desktop).
- **Cualquier otra cosa:** ejecuta `olivares doctor` en el servidor y cuéntanos en [Discussions](https://github.com/olivaresai/olivares/discussions) dónde se detuvo.

## Siguiente

- [Instalarlo para un equipo](/es/how-to/install-on-your-network/): el nombre, el certificado y las primeras personas.
- [Comprobar el registro firmado](/es/tutorials/zero-to-graph/) de lo que se ejecutó.
- [Copias de seguridad y restauración](/es/how-to/backup-and-restore/).
- [Lo que puede hacer cada herramienta](/es/reference/supported-tools/) y [los límites](/es/start/honesty-and-limits/).
