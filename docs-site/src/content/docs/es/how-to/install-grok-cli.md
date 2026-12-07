---
title: Instalar el CLI de Grok
description: >-
  Instala o verifica el CLI oficial de Grok Build con Olivares AI, registra la sonda, redacta los
  requisitos gestionados y lanza o detén una sesión gobernada.
---

Olivares AI instala el **CLI oficial de Grok Build**. No incluye una copia de Grok y no sustituye a
`grok`.

## 1. Instalar o verificar

```sh
olivares agent tool detect --driver grok --probe
olivares agent tool plan --driver grok --version stable
olivares agent tool install --driver grok --version stable --yes
olivares agent tool list -o json
```

**Pide el canal que publica el origen.** El origen de Grok publica `stable`. Para `latest`
responde HTTP 404, y entonces Olivares AI lo rechaza con `version_unknown` e imprime la URL y el
estado. Los nombres de canal pertenecen al fabricante.

El recibo registra la versión, el resumen medido, la sonda `--version` y la clase de verificación.
Una sonda no es autenticación. La presencia de `~/.grok/config.toml` se informa solo como presencia
de archivo.

**Clase de verificación:** la instalación de Grok desde el origen es `none-origin-only`.
Olivares AI descarga del origen HTTPS oficial, coloca `bin/grok` y sondea `--version`. Eso **no**
es una firma del editor. El recibo lo dice así.

Se ofrece Linux en amd64 y arm64. macOS y Windows no se ofrecen en esta etapa.

## 2. Configuración gestionada

La gestión de archivos de políticas (`olivares grok managed-config`) requiere
**Olivares AI Engineer** (en Olivares AI Community termina con código `9`):

```sh
olivares grok managed-config --policy policy.json \
  --requirements-out /etc/grok/requirements.toml
```

Grok **se ajusta obligatoriamente a** `/etc/grok/requirements.toml` como capa más alta (perfil de sandbox y
lista de MCP permitidos). Una persona usuaria aún puede desactivar un hook escribiendo su nombre en
`~/.grok/disabled-hooks`; ese archivo es **solo observable**.

Consulta [Integrar Grok Build](/es/how-to/integrations/grok/) para la tabla de lo que se puede
imponer frente a lo que solo se puede observar.

## 3. Lanzar y detener

Fija el binario oficial, o usa un recibo de instalación gestionada:

```sh
export OLIVARES_SESSION_RUNTIME_GROK_BIN=/var/lib/olivares/tools/grok/<version>-<platform>/bin/grok
```

Si esa variable no está definida, el entorno de ejecución de sesiones usa la instalación gestionada
verificada más reciente y, después, `grok` en el `PATH` del motor. Resuelve el programa al lanzar.

```sh
olivares agent session create --name "grok-work" --workspace ws-123 --provider-profile prof-123
olivares agent session stop run-123
```

Crear y detener pasan por la API de sesiones y dejan un registro de ejecución gestionada. Aquí
**no se afirma** la compatibilidad con una cuenta oficial de Grok autenticada.

## 4. Requisitos y límites

Cada paso de una sesión de Grok Build, medido en el motor con el CLI oficial (el contenido de la
imagen de contenedor se lee de su Dockerfile):

| Paso | Qué hay que saber |
| --- | --- |
| Instalación | `olivares tool install grok` toma el canal `stable` del origen oficial. La comprobación es solo del origen, como se explicó antes. |
| Vinculación | Grok Build solo funciona con su propio inicio de sesión. No puede funcionar con una clave de Proveedores: la clave se queda en el servidor, y las solicitudes de Grok Build no pasan por el servidor. Usa OpenCode con una clave `xai` en la dirección propia de xAI, o inicia sesión en Grok Build en **Herramientas de IA**. En esta versión ninguna herramienta funciona con una clave `xai` con una `base_url` personalizada. |
| Inicio | En Linux, los preajustes ask, read-only, edits-only y edits-and-commands ejecutan el sandbox propio de Grok, que necesita bubblewrap (`bwrap`). Sin él, el inicio se rechaza antes de que se ejecute nada, y el mensaje nombra el paquete. La imagen de contenedor oficial no incluye bubblewrap, así que instala bubblewrap en el host del motor para iniciar sesiones de Grok Build. |
| Responder, detener, reanudar | Una sesión reanudada continúa la misma conversación. |

Más reglas de operación: [Operar una sesión de proveedor](/es/how-to/operate-provider-sessions/).
