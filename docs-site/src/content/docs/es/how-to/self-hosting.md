---
title: Autoaloja Olivares AI
description: >-
  Ejecuta Olivares AI por tu cuenta (binario único, Docker Compose o Kubernetes) con
  valores seguros por defecto: sin credenciales por defecto, un token de configuración
  de un solo uso, TLS activado y sin telemetría obligatoria.
---

> Los paquetes de despliegue se suministran por el canal Olivares AI Business; su publicación no está verificada aquí. Verifica el paquete del chart y su editor con las instrucciones del canal antes de usar el chart local. El ejemplo de manifiesto usa un archivo Olivares AI Business llamado `business-install.yaml`. La instalación aislada requiere Olivares AI Enterprise.


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Air-gapped installation requires Olivares AI Enterprise.

Los artefactos publicados de Olivares AI <!-- release -->`1.0.7`<!-- /release --> están firmados con cosign / Sigstore e incluyen atestaciones SBOM y SLSA. Verifica cada artefacto descargado antes de ejecutarlo.

Olivares AI está pensado **ante todo para que lo alojes tú**. Todo el producto es un único binario
estático con la interfaz web incluida, así que el despliegue más sencillo es un solo archivo;
para varios nodos y producción están Compose y Kubernetes. Todas las rutas tienen los mismos
valores seguros por defecto: sin credenciales por defecto, un token de configuración de un solo
uso y TLS activado.

No hay telemetría obligatoria. Olivares AI Community nunca llama a Olivares AI. Olivares AI Engineer y Olivares AI Business comprados en línea llaman a `licenses.olivares.ai` para activar la licencia y renovar su arrendamiento de 72 horas. Un contrato de Olivares AI Enterprise puede incluir una licencia que el servidor comprueba por sí mismo, sin esa llamada. Todo lo demás que sale de tu red lo configuras o lo ejecutas tú: las llamadas a tus API de modelos, las salidas SIEM y webhook, un proveedor externo de embeddings, `olivares upgrade`.

Esta guía es la **página de decisión** del despliegue — las opciones y sus valores por defecto
seguros de un vistazo. Para la instalación paso a paso de cada escenario, los tutoriales de inicio
recorren cada ruta de principio a fin:
[nodo único (systemd)](/es/tutorials/getting-started/single-node/) ·
[Docker Compose](/es/tutorials/getting-started/docker-compose/) ·
[Kubernetes/Helm](/es/tutorials/getting-started/kubernetes/) ·
[aislado de red (air-gapped)](/es/tutorials/getting-started/air-gapped/). Para verificar los artefactos
criptográficamente primero, consulta [Verifica lo que has descargado](/es/how-to/verify-a-release/);
para sitios desconectados, consulta
[Instala en un entorno aislado de red](/how-to/air-gap-install/).

**Entrega de eventos NATS:** El puente Core NATS y NATS JetStream requieren Olivares AI Business Identity & Scale. Olivares AI Community entrega los eventos dentro del proceso.

## Valores por defecto seguros (todas las rutas)

| Valor por defecto | Comportamiento |
|---|---|
| **Credenciales** | ninguna. El primer arranque imprime un **token de configuración de un solo uso** (`olst_…`); con él creas el primer administrador. |
| **TLS** | activado por defecto. `--insecure` (texto plano) es solo para desarrollo en localhost. |
| **Bind** | **todas las interfaces** (`:8443`, `:8444`) por defecto: esto es un servidor. Usa `--listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444` para restringirlo a este host. |
| **Licencia** | En el binario abierto (AGPL), la licencia se valida **offline** (Ed25519) y solo sirve como atestación. nunca restringe ni degrada el producto abierto, y eso no cambia. Olivares AI Business incluye Regulated Operations, AI Runtime Security, Compliance Packs e Identity & Scale en una sola suscripción. Los clientes pueden activar o desactivar cada familia. Olivares AI Engineer y Olivares AI Business utilizan el mismo binario con licencia. El resto del código comercial es privado. |
| **Telemetría-home** | desactivada. Con Olivares AI Engineer u Olivares AI Business comprados en línea, el servidor renueva su licencia con `licenses.olivares.ai` más o menos en el primer minuto después de cada arranque. |

## Repositorio de paquetes (recomendado)

En un servidor Linux, instala Olivares AI desde el repositorio firmado de paquetes
(`https://packages.olivares.ai`, huella OpenPGP
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`). Consulta
[Instalar desde un paquete](/es/how-to/install-from-packages/) para Alpine, descargas directas
de paquetes y reglas de cortafuegos.

```sh
# AlmaLinux / RHEL / Rocky Linux / Fedora (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Ejecuta el comando en un shell POSIX (`bash`, `sh` o `zsh`; no en `fish`).

## Opción 1 — binario único

Compila el único artefacto estático (almacén SQLite en Go puro, sin cadena de herramientas C) y ejecútalo:

```bash
task build                      # compiles ./bin/olivares with the web embedded
./bin/olivares serve \
  --listen 127.0.0.1:8443 \
  --grpc-listen 127.0.0.1:8444 \
  --data-dir /var/lib/olivares
```

En el primer arranque el motor imprime el banner de configuración:

```text
=== FIRST-BOOT SETUP ===
No accounts exist yet. Open the console and create the first administrator
with this one-time token — setup also creates your first organization and
makes that administrator its owner:

  Console:  https://127.0.0.1:8443
  Token:    olst_…

The console serves HTTPS with this server's own certificate on first boot. Trust
it once from /trust in your browser instead of clicking through the warning.

Passkeys will not work at that address:
a browser will not run a passkey ceremony at an IP address. Reach the
console by a host name.
On this machine the same console also answers at
  https://localhost:8443
and at that address the relying party is derived from the name, which the
verifier accepts.

The token is shown ONCE and is
single-use. Prefer the API? POST /v1/setup {"token":"…","email":"…",
"password":"…"} — add "organization":"…" to name it (default: "Default
Organization"). The reply carries the new organization's tenant_id.
========================
```

Crea el primer administrador y luego inicia sesión:

```bash
curl --cacert /var/lib/olivares/tls.crt -fsS -X POST https://localhost:8443/v1/setup \
  -H 'Content-Type: application/json' \
  -d '{"token":"<olst_ token>","email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'

curl --cacert /var/lib/olivares/tls.crt -fsS -X POST https://localhost:8443/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'
```

El directorio de datos contiene la base de datos SQLite, la clave de firma de auditoría y el material
TLS — haz copia de seguridad y protégelo.

### Usar el certificado de la empresa

Un navegador confía en el servidor cuando una persona instala la autoridad propia del servidor desde `https://<nombre>:8443/trust`, o al momento cuando el servidor sirve el certificado de la empresa. Para servir el certificado de la empresa:

1. Guarda la dirección del servidor en **Ajustes › Dirección del servidor**. El certificado debe nombrarla.
2. En **Certificado**, pega o elige la cadena de certificados (primero el certificado del servidor y después los certificados intermedios, PEM) y elige el archivo de su clave privada (PEM, sin frase de contraseña). La página nunca muestra la clave: nombra el archivo, su tamaño y el algoritmo de la clave, por ejemplo «Clave RSA, 2048 bits». Un archivo que contiene la cadena y la clave juntas va en el campo de la cadena, y la página saca la clave de él.
3. Selecciona **Subir y usar**. El servidor en marcha sirve el certificado al momento. No se reinicia.

Desde una terminal, `olivares certificate upload --cert chain.pem --key server-key.pem` hace lo mismo, y `olivares certificate show` muestra el certificado en uso.

Un cambio exige la verificación administrativa adicional (totp o llave de acceso), y el registro de auditoría lo guarda. El servidor rechaza una clave que no corresponde al certificado, una clave más débil que RSA 2048 o ECDSA P-256, un certificado caducado o que no nombra la dirección del servidor, y una cadena que no llega a una autoridad. Una subida rechazada no cambia nada. Convierte antes a PEM un archivo `.pfx` o `.p12`: `openssl pkcs12 -in company.pfx -nokeys -out chain.pem` y `openssl pkcs12 -in company.pfx -nocerts -nodes -out server-key.pem`.

El servidor escribe la clave donde guarda su propia clave TLS: `tls.key` en el directorio de datos, que solo puede leer la cuenta del servidor. Ninguna ruta la devuelve. Mientras el certificado de la empresa está en uso, el servidor guarda su propio par como `tls.crt.local` y `tls.key.local`. **Usar la autoridad propia del servidor** (o `olivares certificate revert --yes`) recupera ese par. Cada certificado que una subida sustituye o que una vuelta atrás retira se guarda como `tls.crt.operator-<UTC>` y `tls.key.operator-<UTC>`. El servidor conserva los tres pares más recientes y borra los anteriores. Bórralos a mano cuando no los necesites.

### Directorio de datos personalizado (`layout: custom`)

El diseño nativo predeterminado es `/var/lib/olivares`. El adaptador de servicio
firmado (`install.sh --data-dir`, `scripts/install-service.sh`) admite un
directorio de datos **personalizado** por **forma**, no por lista de permitidos.
El manifiesto de propiedad registra `"layout": "custom"`
(`INSTALL.md`).

SDD 04 §6: cada campo configurable declara propietario, esquema, fuentes
aceptadas y validador. Aquí el adaptador posee el directorio dedicado; el
operador posee el padre. Estas son las cadenas de rechazo del propio adaptador
(`scripts/install-service.sh`):

| Condition | What the adapter prints and exits 1 |
|---|---|
| Path is not `/*/*` (a top-level directory) | `custom data directory must be a dedicated directory at least two levels deep (for example /srv/olivares), not a top-level directory: $data_dir` |
| The data directory would contain the binary, config or unit | `custom data directory $data_dir must not contain the installed path $path` |
| Any path component is a symbolic link | `path component is a symbolic link ($prefix -> …); pass the resolved path instead of provisioning through a link: $1` |
| Parent of a new custom directory does not exist | `parent of the custom data directory does not exist; create it with the intended owner first: $(dirname -- "$data_target")` |
| Existing system directory mode is not 0700 or 0750 | `existing system data directory mode is $data_mode; require 0700 or 0750` |
| Path is under `/dev`, `/proc` or `/sys` | `data directory $data_dir is under an API file system (/dev, /proc, /sys): choose a real directory` |

`install-agentops.sh` usa la misma regla de dos niveles para `OLIVARES_DATA_DIR`:
`OLIVARES_DATA_DIR must name a dedicated directory at least two levels deep
(for example /srv/olivares), not a top-level directory`. Honra `OLIVARES_DATA_DIR` y un `OLIVARES_WORKSPACE_DIR`
seleccionado de forma explícita.

La unidad representa el directorio como `ReadWritePaths=<data-dir>`. Fija
`ProtectHome=false` y `PrivateTmp=false`, así que un directorio bajo `/home`, `/root`,
`/run/user`, `/tmp` o `/var/tmp` no necesita ningún montaje adicional. El instalador
avisa de que `/tmp` y `/var/tmp` pueden vaciarse al arrancar o con un temporizador.

`olivares uninstall` admite ese directorio personalizado solo cuando la unidad
en su ruta indexada ejecuta el motor con él, o cuando un preserve ya dejó un
testigo de desinstalación junto a la configuración del servicio. Diagnostica el
layout AgentOps registrado con `olivares doctor` — véase
[Resolución de problemas](/es/how-to/troubleshooting/#agentops-layout-check).

En instalaciones por paquete el valor predeterminado sigue siendo
`/var/lib/olivares`. Véase [Instalar desde un paquete](/es/how-to/install-from-packages/).
En macOS, [Instalar con Homebrew](/es/how-to/install-from-homebrew/).

## Opción 2 — Docker Compose (nodo único, SQLite)

El repositorio incluye un stack de Compose:

```bash
grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up -d

# Read the one-time first-boot setup token from the logs:
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

# Then open https://localhost:8443 (self-signed TLS by default)
```

La línea `printf` guarda una vez en `deploy/compose/.env` la dirección que se abre desde otras máquinas: el nombre completo de este host según `hostname -f`. Dentro del contenedor el servidor solo ve el nombre del propio contenedor, así que su certificado, la dirección que muestra y sus passkeys siguen `OLIVARES_PUBLIC_URL`. Si se llega al servidor por otro nombre, cambie esa línea de `deploy/compose/.env` antes de `up`.

Para un backend Postgres multiinquilino, define las contraseñas y superpón el override de Postgres:

```bash
cp deploy/compose/.env.example deploy/compose/.env     # set the two passwords
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d
```

:::note[En qué interfaces del host escuchan los puertos]
El comando por defecto del contenedor se enlaza a `0.0.0.0` *dentro del contenedor*; el
mapeo de puertos del host decide quién lo alcanza. El stack de Compose publica los puertos
8443 y 8444 en todas las interfaces del host por defecto: pon `OLIVARES_BIND=127.0.0.1` en
`deploy/compose/.env` para dejarlos solo en el propio host. Para un único contenedor sin
Compose, sigue la receta endurecida de `docker run` en [Despliega con Docker](/es/how-to/docker-deployment/).
Si un reverse proxy en un contenedor termina TLS, usa `docker-compose.proxy.yml`, que no publica
ningún puerto: [El proxy se ejecuta en un contenedor](/es/how-to/docker-deployment/#el-proxy-se-ejecuta-en-un-contenedor).
:::

## Opción 3 — Kubernetes (Helm)

Los paquetes de despliegue se suministran por el canal Olivares AI Business; su publicación no está verificada aquí. Verifica el paquete del chart y su editor con las instrucciones del canal antes de usar el chart local. El ejemplo de manifiesto usa un archivo Olivares AI Business llamado `business-install.yaml`. La instalación aislada requiere Olivares AI Enterprise.

```bash
# Set these inputs from the authenticated Business channel after verification.
helm upgrade --install olivares "$BUSINESS_CHART_PACKAGE" \
  --set image.repository="$BUSINESS_IMAGE_REPOSITORY" \
  --set image.digest="$BUSINESS_IMAGE_DIGEST"
```

## Elegir una topología

| Topología | Cuándo | Almacén | Bus de eventos |
|---|---|---|---|
| **Binario único** | nodo único, laboratorio, estate pequeño, aislado de red | SQLite (embebido) | en proceso |
| **Distribuida** | multi-host, escala, multiinquilino | Postgres + RLS | en proceso + **puente NATS** (`OLIVARES_BUS_CONFIG`; la entrega entre nodos es, con honestidad, como mucho una vez) |
| **Aislada de red** | sin egreso permitido | SQLite o Postgres | en proceso (puente NATS opcional dentro del perímetro) |

El **data-plane (colectores) siempre se ejecuta en tu infraestructura** — el servidor
es lo único cuya ubicación de alojamiento eliges. La
[visión general de la arquitectura](/es/explanation/architecture/overview/) explica las disyuntivas.

## Conectar fuentes reales

Una instalación nueva tiene un estate vacío. Cablea fuentes reales (Postgres pgAudit,
CloudTrail, OpenTelemetry desde agentes, eBPF) para que el access map se pueble — consulta
[conectar una fuente](/es/how-to/connect-a-source/) y
[conectar Claude Code](/es/how-to/connect-claude-code/). Para la superficie de configuración,
consulta la [referencia de configuración](/es/reference/configuration/).
