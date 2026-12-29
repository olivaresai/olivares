---
title: "Ejecutar Claude Code con Olivares AI (co-despliegue)"
description: "Co-despliega Olivares AI y un runtime de Claude Code en una misma máquina Linux, seguro por defecto, de modo que el motor lance, gobierne y desmonte sesiones de Claude Code compartiendo un workspace — en cuatro topologías."
---

Esta es la mitad **Operate** de la historia Anthropic-first: no solo *observar* y
*gobernar* Claude Code, sino **conducirlo**. Olivares AI lanza un proceso `claude`
real, puentea su I/O hacia un stream gobernado, ancla cada transición de ciclo de vida en
el audit ledger y lo desmonta —sobre un workspace compartido, desde la API/CLI (y,
más adelante, el portal), **sin SSH**—. Esta página co-despliega ambas mitades en un único host Linux
en cuatro topologías, seguro por defecto.

Para la vía de *observación cooperativa* (telemetría OTLP → access map) consulta
[Conectar Claude Code](/es/how-to/connect-claude-code/); para la vía de *gobierno* (hooks PreToolUse
como PEP) consulta el [ejemplo govern-claude-code](https://github.com/olivaresai/olivares/tree/main/examples/govern-claude-code).
Esta página trata el **co-despliegue**: poner ambos runtimes en marcha juntos.
Para lanzar Claude, Codex o Grok bajo un perfil de proveedor cuando los
runtimes ya existen, consulta
[Operar una sesión de proveedor](/es/how-to/operate-provider-sessions/).

:::note[Cómo llega realmente el gobierno a la sesión]
Una sesión está gobernada porque **el motor es dueño del stdin/stdout de `claude`** —el
transporte headless `stream-json`—. El motor genera `claude` como proceso hijo (el
procRunner nativo) y puentea cada frame NDJSON. Eso solo funciona cuando el motor y
`claude` comparten un contexto de ejecución (el mismo host, o el mismo contenedor). Las
topologías recomendadas los ponen juntos por exactamente esta razón; las topologías mixtas,
y sus restricciones honestas, están más abajo.
:::

## Dos principios antes de empezar

1. **Opt-in.** La imagen de Olivares AI **no lleva `claude`**. En Docker, Olivares AI instala las
   herramientas de agente en su volumen de datos y las conecta a través del producto cuando
   las pides; en nativo lo hace el add-on de instalación de abajo. Si no ejecutas Claude
   Code gobernado, no se instala nada.
2. **Fuente oficial, nunca redistribuida.** Los términos de Anthropic no permiten
   redistribuir el binario `claude`, así que lo **instalamos desde la fuente oficial de
   Anthropic, firmada con GPG**, al instalarlo (en nativo, los repositorios apt/dnf/apk
   firmados; en la imagen, la release firmada de Anthropic, comprobada con la misma clave),
   fijado y con el auto-updater desactivado. No distribuimos ningún binario de
   terceros. También puedes **traer el tuyo** (`claude`) y apuntar el motor a él.

## Las cuatro topologías de un vistazo

| # | Olivares AI | Claude Code | Cómo lo conduce el motor | Estado |
|---|----------|-------------|----------------------------|--------|
| 1 | Docker | Docker | **Mismo contenedor** (la imagen estándar), hijo del procRunner | **Recomendada** (misma vía gobernada que la 2) |
| 2 | Nativo | Nativo | Mismo host (systemd), hijo del procRunner | **Recomendada**, probada end-to-end con smoke test |
| 3 | Docker | Nativo (host) | Cross-namespace — no gobernable tal cual | Co-localiza en su lugar (ver abajo) |
| 4 | Nativo | Contenedor por sesión (podman o Docker) | Contenedor por sesión mediante la CLI de contenedores | Disponible donde el host tiene podman o Docker |

Las dos topologías **co-localizadas** (1, 2) son el valor por defecto seguro. La topología 2 (nativa) está
probada end-to-end por [`scripts/smoke-agentops.sh`](https://github.com/olivaresai/olivares/blob/main/scripts/smoke-agentops.sh);
la topología 1 reutiliza la **misma** vía gobernada del procRunner, y la CI ejecuta la comprobación
del runtime de agentes de la imagen (`scripts/qualify-container-agent-runtime.sh`). La topología 3 quiere al gobernador y al gobernado en espacios de nombres *distintos*, algo
que el motor no puede puentear. La topología 4 inicia el contenedor de la sesión con la CLI
de contenedores del propio host, así que no necesita acceso a la API de Docker. Ambas están
detalladas en [Topologías mixtas](#topologías-mixtas-3-y-4).

---

## Topología 1 — ambos en Docker (recomendada)

El contenedor estándar del motor también ejecuta `claude`: Olivares AI instala las herramientas de
agente en su volumen de datos y las conecta a través del producto. Non-root,
sistema de ficheros raíz de solo lectura —la postura del compose base, sin segunda imagen ni
fichero override.

### Levantarlo

Fija el motor por digest y verifícalo primero:

```sh
# resolve the latest release, verify its image by digest, and start Compose with that digest
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
img="docker.io/olivaresai/olivares:$tag" && { docker pull "$img" || { img="ghcr.io/olivaresai/olivares:$tag" && docker pull "$img"; }; } &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' "$img") &&
cosign verify "$img" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
export OLIVARES_IMAGE="$img" &&
export OLIVARES_BIND=127.0.0.1 &&
docker compose -f deploy/compose/docker-compose.yml up -d
```

### Instalar y conectar Claude Code

Desde **Herramientas de IA** en la consola, o con la CLI:

```sh
olivares tool install claude
olivares tool login claude
```

El comando inicia sesión con una suscripción a Claude. Para una cuenta de Anthropic Console,
que se factura por uso, ejecuta `olivares tool login claude --method console`. En **Herramientas de IA**,
**Iniciar sesión** pregunta cuál de las dos quieres.

La herramienta vive en el volumen de datos y la conexión pertenece a tu organización; las sesiones
nunca usan una conexión guardada en el home de la cuenta del servidor.

---

## Topología 2 — ambos nativos (sin Docker)

Motor y `claude` en el host; systemd ejecuta el motor, que conduce `claude`. El
workspace vive en `/var/lib/olivares/workspaces`.

### Descargar, verificar y ejecutar

No canalices el instalador hacia una shell. Verifica la lista de sumas firmada de la
versión, haz checkout exactamente del commit que nombra y ejecuta el instalador desde esa
copia. Así lee `install.sh` y sus ficheros de empaquetado de la copia, nunca de una rama. El
bloque se ejecuta en una subshell con `set -eu`: se detiene en el primer paso que falla y
nunca llega al instalador tras una comprobación fallida.

```sh
(
set -eu
cd "$(mktemp -d)"
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}"
base="https://github.com/olivaresai/olivares/releases/download/$tag"
curl -fsSLO "$base/checksums.txt"
curl -fsSLO "$base/checksums.txt.sig"
curl -fsSLO "$base/checksums.txt.pem"
curl -fsSLO "$base/release-commit.txt"
cosign verify-blob \
  --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
grep ' release-commit.txt$' checksums.txt | sha256sum --check
git clone https://github.com/olivaresai/olivares.git
cd olivares && git checkout --detach "$(cat ../release-commit.txt)"
OLIVARES_TOPOLOGY=native OLIVARES_VERSION="$tag" sh scripts/install-agentops.sh
)
```

Detecta automáticamente la topología nativa, instala el binario del motor **verificado** (el
`install.sh` con verificación cosign), instala `claude` desde el repositorio apt/dnf/apk firmado (con
verificación de la huella de la clave —o `OLIVARES_CLAUDE_INSTALL=byo` para omitirlo—), crea el
usuario de servicio `olivares` sin login y el directorio de workspace, y coloca el override systemd
endurecido + el ejemplo de entorno. **No** arranca automáticamente un plano de gobierno —ejecutar uno
es tu decisión explícita.

### Qué cablea el instalador (y por qué)

- `packaging/systemd/olivares.service.d/agentops.conf` — un drop-in que da al
  `claude` conducido un `HOME` escribible para `~/.claude` (mantenido bajo `/var/lib/olivares`),
  garantiza que exista el directorio de workspace y repite la política de sistema de ficheros
  de la unidad base: `ProtectSystem=full`, `ProtectHome=false`, `PrivateTmp=false` y
  `MemoryDenyWriteExecute=false` (el runtime de `claude` compila JIT y necesita memoria W→X).
  Los directorios personales y `/tmp` siguen visibles para el motor, así que las carpetas que
  elijas siguen accesibles; el `claude` de cada sesión y sus servidores MCP stdio quedan
  confinados por carpeta con Landlock. El resto de directivas de endurecimiento de la unidad
  base permanece en vigor.
- `/etc/olivares/agentops.env` — la configuración del session-runtime (fichero de token, TTL, URL base
  opcional del gateway, ruta opcional al `claude` BYO).

Luego, deliberadamente:

```sh
sudo nano /etc/olivares/agentops.env     # wire the short-lived inference token (refresher)
sudo systemctl enable --now olivares     # listens on every interface by default
```

:::note[Por qué no hay un servicio `claude` separado]
Un demonio `claude` de larga ejecución pondría su stdin/stdout fuera del alcance del motor —y
el transporte gobernado *es* stdio—. Así que el motor lanza y posee el propio proceso `claude`;
la "unidad de runtime" es el propio servicio del motor, configurado para el rol Operate por el
drop-in.
:::

---

## Lanzar la primera sesión gobernada

Los mismos pasos en cualquiera de las topologías co-localizadas. Autentica la CLI, registra el workspace
compartido, lanza:

```sh
export OLIVARES_SERVER_URL=https://127.0.0.1:8443
export OLIVARES_TOKEN=<your-api-token>
export OLIVARES_TENANT=<your-tenant-id>

# 1) register the shared workspace (the session's working dir; jailed file API on top)
olivares agent workspace add /var/lib/olivares/workspaces/project-x --name project-x --mode rw --dlp off

# 2) launch a governed session over the stream-json transport
olivares agent session create --transport stream-json \
  --permission-mode acceptEdits --model opus \
  --workspace <workspace-ref> --isolation native

# 3) attach to its live, bridged I/O (lossless replay from a cursor); send input; stop
olivares agent session attach <run-ref>
olivares agent session input  <run-ref> --line '{"type":"user","message":{"role":"user","content":"…"}}'
olivares agent session stop   <run-ref>
```

`--dlp off` registra la carpeta sin clasificación de contenido, que Olivares AI Community no incluye. Desde Olivares AI Engineer se puede omitir la opción y el contenido que se lee queda etiquetado.

Cada transición (`created → launched → … → stopped`) queda **anclada en el audit ledger
firmado** (`olivares agent session events <run-ref>`); la API de archivos del workspace
(`olivares agent workspace files|get|put|…`) está enjaulada y auditada. El contrato de reproducibilidad
de todo esto es [`scripts/smoke-agentops.sh`](https://github.com/olivaresai/olivares/blob/main/scripts/smoke-agentops.sh),
que levanta el co-despliegue nativo contra un `claude` falso hermético y comprueba que la
sesión es gobernable de extremo a extremo.

:::note[`--isolation container` necesita podman o Docker en el host del motor]
`native` es el valor predeterminado. `container` ejecuta la sesión en un contenedor propio donde
el host tiene podman o Docker (ver
[Topología 4](#topología-4--olivares-ai-nativo-claude-en-un-contenedor-por-sesión)); donde no tiene ninguno de los dos, y para `sandbox`, que ningún runner
ofrece todavía, el motor **rechaza** el lanzamiento con HTTP 422 (`isolation_unsupported`)
antes de crear una ejecución, un directorio de workspace o una credencial. Ejecuta
`olivares doctor` para ver qué runtime encontró el motor.
:::

:::caution[`bypassPermissions` debe ir detrás del gobierno]
Ejecutar `claude` headless con un `--permission-mode` permisivo (`bypassPermissions`,
`dontAsk`) es exactamente cuando quieres el plano de gobierno. El entorno con allowlist
del motor nunca filtra un secreto `OLIVARES_*`/`ANTHROPIC_*` al agente, y el
PEP PreToolUse / presupuesto / kill-switch deciden qué puede hacer realmente la sesión.
:::

---

## Topologías mixtas (3 y 4)

Estas separan al gobernador y al gobernado a través de una frontera de contenedor. Sé lúcido
sobre lo que eso cuesta.

### Topología 3 — Olivares AI en Docker, Claude en el host

**No hay vía gobernada limpia**: un motor contenedorizado no puede poseer el stdio de un
proceso en los namespaces del host, y el transporte gobernado es stdio. Alcanzar un `claude`
del host exigiría compartir el namespace PID del host y montajes dentro del contenedor del motor
—una des-aislación grande y deliberada que anula el sentido de contener el motor—. **Co-localiza
en su lugar**: ejecuta ambos en la imagen estándar (eso *es* la topología 1), o
ejecuta ambos nativos (topología 2). Es un límite real, declarado en vez de disimulado.

### Topología 4 — Olivares AI nativo, Claude en un contenedor por sesión

Cada sesión se ejecuta en un contenedor nuevo y propio: el sistema de archivos raíz es de
solo lectura, no se conserva ninguna capability, no se puede ganar ningún privilegio, y la
sesión solo ve su workspace, el directorio de cuenta de la herramienta y el programa de la
herramienta, montados desde el host. El motor lo inicia con la CLI de contenedores del host
(`podman run` o `docker run`) y puentea su stdio exactamente como hace con un proceso hijo
nativo. El motor no necesita socket de Docker ni privilegios adicionales: ejecuta la CLI
como su propio usuario, que con podman es sin root (rootless).

```bash
olivares session start . --isolation container
```

**El runtime.** El motor usa podman cuando está instalado y Docker en caso contrario; podman
es lo que incluyen AlmaLinux y RHEL 10. `OLIVARES_SESSION_CONTAINER_RUNTIME` fija `podman` o
`docker`, o desactiva (`off`) el aislamiento por contenedor. Para usar Docker CE en un
Olivares AI Server, instálalo desde el repositorio oficial de Docker para tu distribución,
elimina `podman-docker` (es el dueño del comando `docker`) y define
`OLIVARES_SESSION_CONTAINER_RUNTIME=docker`. Reinicia el motor; `olivares doctor` muestra el
runtime que encontró.

**podman rootless en una instalación por paquete.** El servicio del paquete tiene `NoNewPrivileges=true`, así que
podman rootless no puede preparar su espacio de nombres de usuario desde dentro. Conserva ese ajuste, que
protege el servidor, y activa una vez el servicio podman de la cuenta `olivares`. El motor lo encuentra e
inicia sus contenedores a través de él, con la misma cuenta:

```bash
sudo systemctl --user -M olivares@ enable --now podman.socket
```

Mientras ese servicio está apagado, podman responde `cannot set user namespace` y la sesión en contenedor no
arranca. Las sesiones nativas no están afectadas. Un Olivares AI Server trae podman ya preparado.

**Dónde empiezan las sesiones en contenedor.** El primer proceso del contenedor es el
programa del propio motor: comprueba que cada carpeta montada en el contenedor es la carpeta
que el motor verificó (el mismo dispositivo y el mismo inodo) y solo entonces inicia la
herramienta. Eso requiere un runtime que ejecute el contenedor en el propio kernel Linux del
motor, como el usuario del motor: podman, rootless o rootful, o Docker Engine. Donde no se
puede hacer la comprobación, el motor rechaza la sesión y nombra el runtime: un runtime en
una máquina virtual (Docker Desktop, podman machine), un motor que no se ejecuta en Linux, o
un usuario de contenedor distinto del del motor (Docker rootless, Docker con
`userns-remap`). Una carpeta cuyo nombre llevaba a otro sitio cuando se creó el contenedor
se rechaza con HTTP 409 y se registra en el registro de auditoría.

**La imagen.** `OLIVARES_SESSION_CONTAINER_IMAGE` la nombra. La predeterminada,
`localhost/olivares-session:latest`, se construye desde
`packaging/container/session/Containerfile`: una shell, `git`, `ssh`, `curl`, `jq` y `rg` sobre
Debian 13, y nada de la herramienta ni de sus ajustes, que monta el host. Los paquetes
instalan la receta; construye la imagen una vez, desde el paquete o desde una copia del
código fuente (`docker build` acepta los mismos argumentos). Desde el paquete:

```bash
cd /
sudo -u olivares podman build -f /usr/share/olivares/session-image/Containerfile -t localhost/olivares-session:latest /usr/share/olivares/session-image
```

**Si instalaste podman después de Olivares AI,** reinicia una vez el gestor de usuario de la cuenta `olivares` antes de construir la imagen. Si no, la construcción se detiene en su primer paso `RUN` y podman avisa con `couldn't determine address of session bus`. Las sesiones se ejecutan bajo ese gestor, así que hazlo cuando no haya ninguna en marcha. Reiniciar el servidor hace lo mismo.

```bash
sudo systemctl restart "user@$(id -u olivares).service"
```

Desde una copia del código fuente:

```bash
podman build -f packaging/container/session/Containerfile -t localhost/olivares-session:latest packaging/container/session
```

Los almacenes de imágenes pertenecen a un usuario: construye la imagen como el usuario con el
que se ejecuta el motor, y ejecuta `olivares doctor` como ese usuario para comprobarla.
Mientras falte la imagen, `olivares doctor` lo indica, la preparación para lanzar sesiones
informa `container_image_missing` y un lanzamiento en contenedor se rechaza con HTTP 422
antes de que empiece nada. Nombra tu propia imagen con el prefijo `localhost/` para que se
compruebe; una imagen nombrada de cualquier otra forma la descarga el runtime en el primer
uso y no se comprueba. Tu propia imagen debe ser compatible con el programa de la herramienta
del host, que se monta en ella, y contener lo que la herramienta invoca: una shell y `git`.

**Rootless y etiquetas.** podman se ejecuta sin root cuando el motor se ejecuta con un usuario
distinto de root, que es como lo ejecuta el usuario de servicio de un servidor. Un motor que
se ejecuta como root obtiene contenedores rootful, igual que obtiene sesiones de root. En un
host que aplica SELinux, los montajes de la sesión llevan la etiqueta `z`, que cambia para
siempre la etiqueta de la carpeta y del directorio de cuenta, y una carpeta grande tarda en
reetiquetarse.

**Gobierno y red.** Un servidor que gobierna las llamadas de herramienta con hooks (el valor
predeterminado) los mantiene en el contenedor. El programa del hook y los ajustes de la
ejecución se montan en solo lectura, los managed settings de Claude Code del host se montan
donde el contenedor los lee (`/etc/claude-code`), y un hook que no puede ejecutarse en la
imagen (otra arquitectura, sin `/bin/sh`) bloquea la llamada de herramienta en lugar de
dejarla pasar. Los hooks llaman al motor en su dirección de loopback. Una sesión vinculada a
un proveedor en Proveedores, incluido un endpoint local de Ollama, lo alcanza a través de un
proxy del lado del motor que guarda la clave de la organización y la añade solo a las
peticiones al endpoint vinculado; los relays de loopback transportan las peticiones de
proveedor y de hook. Si no se pueden preparar, la sesión no se inicia. Vinculado o no, el
contenedor conserva la red propia de su runtime, también en hosts con SELinux: un programa de
la sesión puede conectarse directamente, sin ese proxy, a la red de tu organización y a
Internet, pero nunca al loopback de este servidor. Limita sus demás destinos, incluidas las
direcciones de metadatos de tu nube, en el cortafuegos del servidor, y deja abierto el puerto
53 en una dirección que el servidor use también para la resolución DNS.

**Requisitos de la imagen.** Una herramienta que es un único archivo de programa funciona;
una que necesita su propio directorio a su lado, o un runtime como Node, necesita una imagen
que lo contenga. La imagen necesita `/bin/sh`, `git` y lo que la herramienta invoca. Las
skills asignadas y los worktrees de git necesitan aislamiento nativo. La co-localización, la
imagen estándar, sigue siendo el valor predeterminado.

---

## Postura de seguridad (todas las topologías)

- **Puertos publicados.** Docker Compose publica HTTPS y gRPC en todas las interfaces
  del host (`0.0.0.0`) por defecto. Usa `OLIVARES_BIND=127.0.0.1`, como en el comando
  anterior, para limitarlos a este host. El motor escucha en `0.0.0.0` dentro del
  contenedor; el mapeo de puertos del host controla la exposición. Los listeners
  nativos/systemd también escuchan en todas las interfaces por defecto; configura
  sus direcciones de escucha para limitar el acceso.
- **Sin root, mínimo privilegio.** uid/gid 65532, sistema de archivos raíz de solo lectura, `cap_drop:
  ALL`, `no-new-privileges` (Docker) / las directivas `Protect*`/`Restrict*` de kernel y
  namespaces, con los directorios personales y `/tmp` visibles, W^X permitido y cada sesión
  confinada a su carpeta por Landlock (systemd).
- **Datos mínimos, entorno con allowlist.** El `claude` hijo hereda solo una allowlist
  explícita (PATH, HOME, locale…) más el token de inferencia en memoria —**ninguna** clave de firma
  `OLIVARES_*`, **ningún** `ANTHROPIC_*`/`CLAUDE_CODE_*` ambiental que pudiera ensombrecer la
  credencial emitida.
- **Cadena de suministro verificada.** El motor está firmado con cosign (verifícalo / fíjalo por digest);
  `claude` se instala desde los repos firmados de Anthropic con la huella de la clave fijada. El
  instalador **se niega a ejecutar un motor no verificado**, sin bypass de verificación.
- **Auditoría anclada.** Cada transición de ciclo de vida y cada mutación del workspace queda sellada en
  el ledger hash-chained y firmado mediante `PayloadHash` —los bytes de los archivos y el contenido
  de los frames nunca se persisten.

## Véase también

- [Conectar Claude Code](/es/how-to/connect-claude-code/) — la vía de observación cooperativa.
- [Seguridad y endurecimiento](/es/how-to/security-hardening/) — la postura base del motor.
- [Verificar una release](/es/how-to/verify-a-release/) — verificación cosign / SBOM / SLSA.
- [INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#installation-qualification) — la matriz de instalación.
