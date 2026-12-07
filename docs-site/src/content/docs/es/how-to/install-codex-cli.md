---
title: Instalar el CLI de Codex
description: >-
  Instala o verifica el CLI oficial de OpenAI Codex con Olivares AI, registra la sonda,
  redacta la configuración gestionada y lanza o detén una sesión gobernada.
---

Olivares AI instala el **CLI oficial de Codex**. No incluye una copia de Codex y no sustituye a
`codex`.

## 1. Instalar o verificar

```sh
olivares agent tool detect --driver codex --probe-path /usr/local/bin/codex
olivares agent tool plan --driver codex --version latest
olivares agent tool install --driver codex --version latest --yes
olivares agent tool list -o json
```

Olivares AI obtiene Codex de las versiones publicadas del repositorio oficial `openai/codex` en
GitHub. Para `latest` y `stable` lee la versión que GitHub nombra como la última. Descarga el
archivo de la plataforma y compara su SHA-256 con el resumen del fichero de sumas de verificación
de la propia versión (`codex-package_SHA256SUMS`) antes de colocar nada. Nunca ejecuta el script
de instalación del fabricante. Una versión que las versiones oficiales no nombran como estable se
rechaza con `version_unknown`.

El recibo registra la versión, el resumen del objeto descargado, la sonda `--version` y la clase
de verificación `github-release-sha256`. Una sonda no es autenticación. La presencia de
`~/.codex/auth.json` se informa solo como presencia de archivo.

**Clase de verificación.** La comparación SHA-256 demuestra que el archivo es el que la versión
oficial indica. No es una firma del editor, y el recibo no la presenta como tal. Un binario de
Codex que ya está en el host no necesita instalación: `detect` lo encuentra, lo sondea con
`--version` y Olivares AI lo gobierna.

Se ofrece Linux en amd64 y arm64. macOS y Windows no se ofrecen en esta etapa.

## 2. Configuración gestionada

La gestión de archivos de políticas (`olivares codex managed-config`) requiere
**Olivares AI Engineer** (en Olivares AI Community termina con código `9`):

```sh
olivares codex managed-config --policy policy.json \
  --requirements-out /etc/codex/requirements.toml \
  --managed-config-out /etc/codex/managed_config.toml
```

`requirements.toml` es la capa que no se puede sobrescribir. `managed_config.toml` contiene los
valores por defecto. Consulta [Integrar Codex](/es/how-to/integrations/codex/) para la tabla de
lo que se puede imponer frente a lo que solo se puede observar.

## 3. Lanzar y detener

El motor puede usar una instalación gestionada o su `PATH`. Para elegir un binario oficial de
forma explícita:

```sh
export OLIVARES_SESSION_RUNTIME_CODEX_BIN=/var/lib/olivares/tools/codex/<version>-<platform>/bin/codex
```

Si esa variable no está definida, el entorno de ejecución de sesiones usa la instalación gestionada
verificada más reciente y, después, `codex` en el `PATH` del motor. Resuelve el programa al
lanzar.

```sh
olivares agent session create --name "codex-work" --workspace ws-123 --provider-profile prof-123
olivares agent session stop run-123
```

Crear y detener pasan por la API de sesiones y dejan un registro de ejecución gestionada. El CLI
no lanza Codex por sí mismo.

Más reglas de operación: [Operar una sesión de proveedor](/es/how-to/operate-provider-sessions/).
