---
title: Instalar con Homebrew
description: >-
  La coordenada del cask de Homebrew en macOS para Olivares AI, los límites de
  confinamiento del kernel en macOS y lo que el cask hace con Gatekeeper.
draft: false
---

:::caution[macOS ejecuta la CLI y el cliente web; ejecuta sesiones de agentes en Linux o Docker Desktop]
macOS carece de confinamiento de sesiones del kernel de Linux (`cgroup`, memoria y aislamiento de procesos). Un servidor ejecutándose de forma nativa en macOS rechaza iniciar sesiones interactivas de agentes con **`HTTP 502`**, aunque la CLI, la interfaz cliente y `--seed-demo` siguen funcionando. Para alojar sesiones reales en un Mac, usa [Docker Desktop](/es/how-to/docker-deployment/) o conéctate a un [servidor Linux](/es/how-to/install-from-packages/).
:::

El cask de Homebrew de la release <!-- release -->`1.0.7`<!-- /release --> es la vía macOS que `INSTALL.md` recomienda para la CLI y la interfaz cliente. Instala el binario `olivares` firmado y limpia la cuarentena de Gatekeeper. Para servidores Linux usa [Instalar desde un paquete](/es/how-to/install-from-packages/) o [Desplegar con Docker](/es/how-to/docker-deployment/).

:::note[Cómo sigue el cask a la release]
El trabajo de release actualiza `Casks/olivares.rb` del tap desde `.goreleaser.yaml` `homebrew_casks:` para la release <!-- release -->`1.0.7`<!-- /release -->, con cuatro archivos de plataforma cuyos SHA-256 coinciden con el `checksums.txt` firmado. Verifica cada artefacto en [Verificar una versión](/es/how-to/verify-a-release/) y consulta <!-- release -->`docs/releases/1.0.7-install-surfaces.json`<!-- /release -->.
:::

## 1. Instalar el cask

```sh
brew install olivaresai/tap/olivares
```

Homebrew comprueba cada descarga del cask contra su SHA-256 registrado
(`INSTALL.md`). El cask instala el binario firmado y **limpia la cuarentena
de Gatekeeper**.

Los binarios Darwin están firmados por cosign (confianza de cadena de
suministro) y **no están notarizados por Apple**. Una descarga manual del
archivo queda en cuarentena; el cask lo gestiona, o lo limpias con
`xattr -d com.apple.quarantine olivares` como muestra `INSTALL.md` en la vía
manual.

## 2. Primer arranque

```sh
olivares quickstart
```

Valores seguros: TLS activo, escucha en todas las interfaces, sin credenciales predeterminadas. El
motor imprime la URL de la consola y el token de configuración de un solo
uso. Sigue con [Tu primera hora](/es/how-to/first-hour/).

Un estate sintético efímero (loopback, texto plano) es solo para mirar:

```sh
olivares serve --seed-demo --insecure --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444 \
  --data-dir "$(mktemp -d)"
```

`--seed-demo` no es un recorrido del producto. Véase
[Tu primera hora](/es/how-to/first-hour/).

## Relacionado

- [Autoalojar Olivares AI](/es/how-to/self-hosting/) — otras formas de instalación.
- [Verificar una versión](/es/how-to/verify-a-release/) — cosign, SBOM, procedencia.
- [Instalar desde un paquete](/es/how-to/install-from-packages/) — `.deb` / `.rpm` / `.apk` en Linux.
