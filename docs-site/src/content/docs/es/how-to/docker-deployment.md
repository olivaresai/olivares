---
title: Despliega con Docker
description: >-
  Descarga y verifica la imagen desde Docker Hub, y luego ejecuta Olivares AI en
  producción con Docker — SQLite endurecido de nodo único, Postgres multi-tenant,
  copias de seguridad DR programadas, terminación TLS en reverse proxy, actualizaciones y
  fijado por digest.
---

> Los paquetes de despliegue se suministran por el canal Olivares AI Business; su publicación no está verificada aquí. Verifica el paquete del chart y su editor con las instrucciones del canal antes de usar el chart local. El ejemplo de manifiesto usa un archivo Olivares AI Business llamado `business-install.yaml`. La instalación aislada requiere Olivares AI Enterprise.


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Air-gapped installation requires Olivares AI Enterprise.


Esta guía es para ingenieros y SRE que ponen Olivares AI en
producción con Docker. Todo el producto es una única imagen — el motor
con la UI web embebida — de modo que un único host puede ejecutar la topología SQLite sin
dependencias externas, y un override de Postgres te da la topología multi-tenant
cuando la necesitas. Las imágenes de contenedor se basan en AlmaLinux 10, el sistema de Olivares AI Server (con
Node.js 24 para las herramientas de agente), y se ejecutan como usuario no root. En amd64 la imagen
necesita una CPU con x86-64-v2, que tiene todo procesador de 64 bits de Intel y AMD desde 2009
aproximadamente; los procesadores anteriores y los modelos de CPU qemu64 y kvm64 de las máquinas
virtuales no están soportados, así que da a una máquina virtual el modelo de CPU del anfitrión o
x86-64-v2. Arrancado en una CPU sin ella, el contenedor dice por qué y se detiene. Cada vía mantiene los mismos valores por defecto seguros: sin credenciales por defecto,
un token de configuración de un solo uso y TLS activado por defecto. El puerto del host
se publica en todas las interfaces, porque esto es un servidor: restríngelo deliberadamente,
como se muestra abajo.

:::note[Imágenes de contenedor publicadas]
Las imágenes de contenedor de Olivares AI y sus atestaciones de firma y suma de verificación se publican en Docker Hub y GHCR en cada release. Verifica cada digest antes de usarlo en producción.
:::

Para la vista de página de decisión de todas las opciones de despliegue y sus valores por defecto, véase
[Autoaloja Olivares AI](/es/how-to/self-hosting/). Para sitios desconectados, véase
[Instala en un entorno air-gapped](/es/how-to/air-gap-install/); para scale-out, véase
la vía Kubernetes/Helm más abajo.

## 1. Descarga y verifica la imagen

La descarga principal del contenedor es **Docker Hub**:

```bash
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
{ docker pull "docker.io/olivaresai/olivares:$tag" || docker pull "ghcr.io/olivaresai/olivares:$tag"; }
```

El mismo contenido también se publica en `ghcr.io/olivaresai/olivares` — idéntico por
digest, usado como copia de respaldo y como registry de build. Docker Hub limita la tasa de
descargas **anónimas**; ghcr.io no limita las descargas anónimas de imágenes públicas, así que
`docker login` o la coordenada de ghcr.io es la salida si un nodo de CI o una flota grande topa
con el límite. Las tags no llevan **ningún `v` inicial**:
`:<version>` fija una release y `:latest` flota en ambos registros públicos
(`linux/amd64`, `linux/arm64`). Las imágenes endurecidas FIPS 140-3 y STIG se distribuyen
a través de `licenses.olivares.ai` como archivos firmados para `docker load` (solo `linux/amd64`)
en lugar de etiquetas en registros públicos.

Olivares AI corre en tus hosts, así que verifica antes de ejecutar. La firma es
**sin claves (keyless)** (Sigstore) contra la identidad de GitHub Actions del proyecto, y funciona
de forma idéntica contra cualquiera de los registries — las firmas y atestaciones se copian a
Docker Hub mediante `cosign copy`, de modo que el digest es el mismo:

```bash
# fallback: ghcr.io/olivaresai/olivares (same digest)
IMAGE=docker.io/olivaresai/olivares
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
{ crane digest "$IMAGE:$tag" >/dev/null || IMAGE=ghcr.io/olivaresai/olivares; } &&
DIGEST="$(crane digest "$IMAGE:$tag")" &&
REF="$IMAGE@$DIGEST" &&
cosign verify "$REF" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
cosign verify-attestation "$REF" --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

La cadena completa — firma de checksums, SBOM, OpenVEX, procedencia SLSA — está en
[Verifica lo que descargaste](/es/how-to/verify-a-release/). Una vez verificada, despliega por el
**digest** que verificaste, nunca por una tag mutable (véase [§8](#8-fija-por-digest-para-producción)).

## 2. Nodo único, SQLite

### Con `docker run` (endurecido)

El comando por defecto de la imagen enlaza `0.0.0.0` **dentro del contenedor** para que puedas ponerle
un ingress delante; el mapeo de puerto del lado del host decide la exposición. Abajo publica en todas
las interfaces del host — usa `-p 127.0.0.1:8443:8443` para dejar la consola solo en el host. Ejecútalo
non-root, de solo lectura, con todas las capabilities eliminadas:

```bash
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
docker volume create olivares-data &&
img="docker.io/olivaresai/olivares:$tag" && { docker pull "$img" || { img="ghcr.io/olivaresai/olivares:$tag" && docker pull "$img"; }; } &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' "$img") &&
cosign verify "$img" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" \
  /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf >olivares-sessions.apparmor &&
  test -s olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --restart unless-stopped --name olivares \
  --hostname olivares \
  --user 65532:65532 \
  --read-only \
  --tmpfs /tmp \
  --cap-drop ALL \
  --security-opt no-new-privileges \
  --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined \
  --device /dev/net/tun \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  -p 8443:8443 \
  -p 8444:8444 \
  "$img" \
  serve \
    --listen=0.0.0.0:8443 \
    --grpc-listen=0.0.0.0:8444 \
    --data-dir=/var/lib/olivares \
    --checkpoint-interval=1h
```

El bloque comprueba con cosign el digest que acabas de descargar y se detiene si la comprobación falla (cosign debe estar instalado). Después ejecuta la imagen por ese digest, no por la tag.

| Flag | Por qué |
|---|---|
| `--user 65532:65532` | ejecuta como el UID non-root `nonroot` integrado en la imagen |
| `--read-only` | el sistema de ficheros raíz es inmutable; solo el volumen de datos y `/tmp` son escribibles |
| `--tmpfs /tmp` | un tmpfs de scratch escribible, requerido porque el rootfs es de solo lectura |
| `--cap-drop ALL` | el motor no necesita ninguna capability de Linux |
| `--security-opt no-new-privileges` | bloquea la escalada de privilegios vía binarios setuid |
| `--security-opt seccomp=olivares-sessions.json $apparmor` | el perfil seccomp de sesiones, que el primer comando lee de la imagen: el de Docker por defecto más los espacios de nombres de usuario, red, montaje, PID e IPC en los que una sesión confina su herramienta (donde Docker usa AppArmor, como en Debian y Ubuntu, `$apparmor` selecciona además el perfil AppArmor de sesiones que carga el bloque) |
| `--security-opt systempaths=unconfined` | en un servidor de dos o más personas una sesión monta un `/proc` propio, que el kernel niega mientras Docker cubra entradas del `/proc` del contenedor; sin esta opción esa sesión no arranca y la negativa nombra la opción. El perfil AppArmor de sesiones niega las rutas que Docker deja de cubrir ([lo medido](https://github.com/olivaresai/olivares/blob/main/SECURITY.md)) |
| `--device /dev/net/tun` | el dispositivo TUN que necesita la ruta de una sesión hacia tu red (pasta, en la imagen, da a cada sesión una red propia); sin él, una sesión llega solo a HTTP y HTTPS a través de su proxy, y Git por SSH o una base de datos de tu red no responden |
| `-v olivares-data:/var/lib/olivares` | persiste el directorio de datos (véase [§5](#5-notas-de-operación)) |
| `-e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443"` | `OLIVARES_PUBLIC_URL` es la dirección que se abre desde otras máquinas. Dentro del contenedor el servidor solo ve el nombre y las direcciones del propio contenedor, así que su certificado, la dirección que muestra y sus passkeys siguen este ajuste: `hostname -f` da el nombre completo de este host. Si se llega al servidor por otro nombre, ponga ese nombre, con el puerto que publica el primer `-p`. |
| `-p 8443:8443` | publica HTTPS (REST + UI web) **en todas las interfaces del host** |
| `-p 8444:8444` | publica gRPC (ingesta y API gRPC) en todas las interfaces del host |

Lee el token de configuración de un solo uso desde los logs y crea el primer administrador:

```bash
docker exec olivares olivares first-boot   # the console address(es) + setup state
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

curl -fsS -k -X POST https://127.0.0.1:8443/v1/setup \
  -H 'Content-Type: application/json' \
  -d '{"token":"<olst_ token>","email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'
```

`-k` acepta el certificado autofirmado que el motor emite en el primer arranque; reemplázalo
con un certificado real mediante un reverse proxy ([§6](#6-reverse-proxy--terminación-tls))
o tu propio material TLS. El token se muestra **una sola vez** y es de un solo uso.

### Con Docker Compose

El repositorio incluye un stack de Compose que cablea el volumen, los puertos publicados
y los mismos flags de endurecimiento que arriba:

```bash
grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up -d

# Where the console answers, and whether first setup is still pending:
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares first-boot

# Read the one-time first-boot setup token:
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

# What is running, and how to stop it. Every command needs the -f: this file lives in
# deploy/compose/, so a bare `docker compose ps` answers "no configuration file provided".
docker compose -f deploy/compose/docker-compose.yml ps
docker compose -f deploy/compose/docker-compose.yml down

# Then open https://localhost:8443 (self-signed TLS by default)
```

La línea `printf` guarda una vez en `deploy/compose/.env` la dirección que se abre desde otras máquinas: el nombre completo de este host según `hostname -f`. Dentro del contenedor el servidor solo ve el nombre del propio contenedor, así que su certificado, la dirección que muestra y sus passkeys siguen `OLIVARES_PUBLIC_URL`. Si se llega al servidor por otro nombre, cambie esa línea de `deploy/compose/.env` antes de `up`.

El fichero base fija por defecto la imagen a la tag de esa release en `docker.io/olivaresai/olivares` (Docker Hub); para un
despliegue de producción verificable, fija `OLIVARES_IMAGE` en `deploy/compose/.env` a una
referencia fijada por digest (véase [§8](#8-fija-por-digest-para-producción)). Los datos persisten en
el volumen `olivares-data`.

### Elegir el token de configuración

El servidor crea el token de un solo uso y lo imprime en su log. También puedes elegirlo tú, por
ejemplo en una plataforma que genera valores y los muestra en su formulario. Pon al menos 32
caracteres aleatorios (`openssl rand -hex 32` imprime 64) en uno de estos ajustes:

| Ajuste | Uso |
|---|---|
| `OLIVARES_SETUP_TOKEN` | El propio token. Con Compose, ponlo en `deploy/compose/.env`. Quien administra Docker puede leerlo con `docker inspect`. |
| `OLIVARES_SETUP_TOKEN_FILE` | La ruta, dentro del contenedor, de un fichero que contiene el token, como un secreto de Compose o de Kubernetes. El UID `65532` debe poder leerlo. |

El servidor no imprime entonces ningún token: su log nombra el ajuste. Con un token corto o fácil de
adivinar no arranca, y deja de leer el ajuste cuando existe la primera cuenta.

### Si los terminales y las sesiones de herramientas no arrancan

Un contenedor sin los perfiles de sesiones sirve la consola, pero rechaza los terminales y las
sesiones de herramientas. El rechazo, los primeros pasos de la consola y la página **Personas**
nombran la opción que falta.

| Qué falta | Qué ves |
|---|---|
| el perfil seccomp de sesiones | No arranca ninguna sesión: `operation not permitted`. |
| el perfil AppArmor de sesiones, donde Docker usa AppArmor | Las sesiones de una sola persona arrancan, y no arranca ninguna cuando el servidor tiene una segunda persona. Con Docker anterior a 29.5 en Debian 13, no arranca ninguna sesión. |
| `systempaths=unconfined` | No arranca ninguna sesión cuando el servidor tiene una segunda persona. |

Vuelve a crear el contenedor con el bloque de arriba; el volumen de datos conserva lo que guarda el
servidor. Una plataforma que crea el contenedor a partir de una plantilla no puede cargar un perfil
de AppArmor: cárgalo una vez en el host, con los comandos del bloque.

## 3. Postgres multi-tenant

Para la topología multi-tenant, superpón el override de Postgres sobre el fichero base.
Fija primero tres contraseñas distintas, usando solo `A-Z a-z 0-9 . _ ~ -`
para esta demo de Compose, y luego levanta el stack:

```bash
cp deploy/compose/.env.example deploy/compose/.env   # set three distinct passwords in deploy/compose/.env:
# POSTGRES_SUPERUSER_PASSWORD, OLIVARES_DB_PASSWORD, OLIVARES_ADMIN_PASSWORD
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d
```

El override levanta `postgres:16-alpine`, aprovisiona el rol **de mínimo privilegio**
`olivares_app` y la base de datos `olivares` en la primera inicialización (ejecutando el canónico
`deploy/postgres/01-app-role.sql` vía `initdb/10-app-role.sh`), y apunta el motor
a ese rol no-superusuario con `--engine=postgres`. Esto hace real el backstop de tenant FORCE-RLS:
el motor **se niega a arrancar** contra un rol superusuario/`BYPASSRLS`.

El override también aprovisiona `olivares_admin`, un rol separado con
`NOSUPERUSER BYPASSRLS` y acceso de solo lectura a las tablas del motor. El motor
lo usa mediante `--admin-dsn` para lecturas entre tenants, incluida la
configuración inicial.

:::caution[`sslmode=disable` es solo para la demo en red]
El DSN del override usa `sslmode=disable` porque ambos contenedores comparten una red
Docker. **Producción usa TLS con `sslmode=verify-full`.** Para un despliegue endurecido
prefiere el chart de Helm con un Secret de DSN y un Postgres gestionado (o propio) — véase
[§8](#8-fija-por-digest-para-producción).
:::

## 4. Copias de seguridad de recuperación ante desastres

El perfil de backup produce bundles de DR programados y seguros para la continuidad del ledger: la
instantánea del store más las claves de firma, cifradas bajo tu KEK, con un manifiesto de las
puntas de cadena por tenant.

Guarda la passphrase en un archivo privado fuera del repositorio y de la imagen,
y conserva una copia en un lugar seguro fuera de este host: sin ella no se puede
restaurar ningún bundle. Dale al contenedor de backup acceso de solo lectura
(la imagen se ejecuta con el UID `65532`):

```bash
sudo install -d -o 65532 -g 65532 -m 0700 /srv/olivares-dr
sudo install -o 65532 -g 65532 -m 0400 /path/to/private-passphrase /srv/olivares-dr/dr-pass

BACKUP_TS="$(date -u +%Y%m%dT%H%M%SZ)" \
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.backup.yml \
               -f - --profile backup run --rm backup <<'YAML'
services:
  backup:
    volumes:
      - /srv/olivares-dr/dr-pass:/run/secrets/dr-pass:ro
YAML
```

El job comparte el volumen de datos del motor, escribe el bundle en el volumen `olivares-backups`,
y deja la retención al host: poda los bundles antiguos
con un cron del host (`find <backups> -name '*.drbundle' -mtime +14 -delete`). Envuelve
la ejecución en un cron del host para un RPO programado y **replica el volumen `olivares-backups`
fuera del sitio** — una copia en el mismo host no es recuperación ante desastres. Restaura y verifica con:

```bash
olivares dr restore --in <bundle> --data-dir <dir> --passphrase-file /path/to/private-passphrase
```

El procedimiento completo de RPO/RTO, custodia de claves y simulacro de DR vive con el runbook de DR
del repositorio; el recorrido de más alto nivel es [Copia de seguridad y restauración](/es/how-to/backup-and-restore/).

## 5. Notas de operación

**Salud.** La comprobación de salud de la imagen ejecuta `olivares readyz`, así que `docker ps` y tu
plataforma muestran `healthy` cuando el motor está listo. El motor también responde a `/livez` y
`/readyz` en el puerto HTTPS, para una sonda desde el host o desde tu orquestador:

```bash
# liveness — process is up; no dependency checks, so a store outage never restart-loops:
curl -fsS -k https://127.0.0.1:8443/livez

# readiness — store ping (and HA leadership): 200 when serving, 503 when the store is down:
curl -fsS -k https://127.0.0.1:8443/readyz
```

La accesibilidad de `/readyz` es la señal de disponibilidad — cablearla a tu
monitorización externa (véase [Monitoriza con Prometheus](/es/how-to/monitor-with-prometheus/)).

**El token de configuración solo aparece una vez, en los logs**, salvo que lo elijas tú
([§2](#elegir-el-token-de-configuración)). El primer arranque imprime un
token `olst_…` de un solo uso en la salida del contenedor. Captúralo con
`docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'` (o el equivalente de Compose) antes de
que el búfer rote; se consume cuando creas el primer administrador.

**Haz copia de seguridad del directorio de datos.** `/var/lib/olivares` (el volumen `olivares-data`) contiene
el **store SQLite, la clave de firma de auditoría y el material TLS**. Perderlo pierde
la identidad de firma del ledger y rompe la continuidad de auditoría, así que protege y respalda el
volumen — usa el perfil de DR de [§4](#4-copias-de-seguridad-de-recuperación-ante-desastres), no una copia ad-hoc
de un store en vivo.

### Servir la consola en el puerto 443

La consola escucha en el 8443 dentro del contenedor; la asignación del host decide el puerto al que llegan
las personas. Publica el 443 hacia ella y declara la dirección sin puerto, para que el mensaje de arranque,
el certificado y el nombre de la relying party de las passkeys usen el 443:

- `docker run`: añade `-p 443:8443` (o sustituye con ello `-p 8443:8443`) y `-e OLIVARES_PUBLIC_URL=https://olivares.example.com`.
- Compose: añade `- "${OLIVARES_BIND:-0.0.0.0}:443:8443"` bajo `ports:` en un archivo override
  y define `OLIVARES_PUBLIC_URL` en `.env` (`deploy/compose/README.md`, «Serve the console on port 443»).

El daemon de Docker abre el puerto del host, así que `--cap-drop ALL` se queda. El ajuste del puerto de la
consola (Ajustes › Dirección del servidor, `olivares port set`) no se aplica en un contenedor: responde
`port_set_by_deployment` con la indicación de cambiar la asignación, porque mover el puerto por dentro
dejaría la asignación apuntando a la nada. Un puerto guardado antes (un volumen de datos que viene de una
instalación por paquete) se conserva y no se sirve. Los paquetes abren el 443 ellos mismos
([Instalar desde un paquete](/es/how-to/install-from-packages/)).

## 6. Reverse proxy / terminación TLS

De serie el motor sirve su propio certificado **autofirmado**, que está bien
para evaluación pero no para clientes que validan la confianza. En producción, pon delante del
motor restringido a loopback (`OLIVARES_BIND=127.0.0.1`) un reverse proxy que termine TLS con un
certificado proporcionado por el operador (de tu CA o ACME), y deja que el proxy sea lo único
expuesto en la red.

Como el propio motor habla TLS, el proxy se conecta a él sobre HTTPS en el
puerto restringido. Un bloque server mínimo de nginx:

```nginx
server {
  listen 443 ssl;
  server_name olivares.example.com;

  ssl_certificate     /etc/ssl/olivares/fullchain.pem;   # operator-provided cert
  ssl_certificate_key /etc/ssl/olivares/privkey.pem;

  location / {
    proxy_pass         https://127.0.0.1:8443;   # engine restricted to loopback, own TLS
    proxy_ssl_verify   off;                       # engine cert is self-signed
    proxy_set_header   Host              $host;
    proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;
    proxy_set_header   X-Forwarded-Proto $scheme;
  }
}
```

El equivalente con Caddy, que aprovisiona un certificado público automáticamente:

```caddy
olivares.example.com {
  reverse_proxy https://127.0.0.1:8443 {
    transport http {
      tls_insecure_skip_verify   # the engine's cert is self-signed
    }
  }
}
```

Mantén los puertos de host del motor enlazados a `127.0.0.1` (los valores por defecto de arriba) para que solo el
proxy sea accesible. El puerto de ingesta gRPC (`8444`) es para colectores; exponlo
deliberadamente, con su propia vía TLS, solo si ejecutas la topología distribuida.

### El proxy se ejecuta en un contenedor

Traefik, nginx o Caddy en su propio contenedor, o el proxy de una plataforma como Dokploy, Coolify o
Easypanel, puede conectarse al motor por HTTP sin cifrar en una red de Docker que ambos comparten.
Usa `docker-compose.proxy.yml` en lugar de `docker-compose.yml`:

```bash
OLIVARES_PUBLIC_URL=https://olivares.example.com \
  docker compose -f deploy/compose/docker-compose.proxy.yml up --wait --wait-timeout 120
docker network connect olivares_default <proxy container>
```

Dirige el dominio a `http://olivares:8443`. En una plataforma, elige este fichero del repositorio,
dirige tu dominio al servicio `olivares`, puerto 8443, por HTTP, y pon en `OLIVARES_PUBLIC_URL` la
dirección `https://` del dominio.

Si la gente abre la consola desde direcciones privadas, como la red de una empresa o una VPN, pon en
`OLIVARES_LOGIN_TRUSTED_PROXIES` solo la red del proxy. El valor por defecto de este fichero confía en
todos los rangos privados, así que un navegador de uno de ellos podría elegir la dirección a la que se
cuentan sus inicios de sesión fallidos. Haz también que el proxy sustituya `X-Forwarded-For`; en
nginx: `proxy_set_header X-Forwarded-For $remote_addr;`.

Con `docker run`, parte del bloque de [§2](#con-docker-run-endurecido) y cambia esto:

- Quita las dos opciones `-p`.
- Añade `--network <network>`, la red del proxy.
- Añade `-e OLIVARES_PLAIN_HTTP_BEHIND_PROXY=true`.
- Pon en `OLIVARES_PUBLIC_URL` la dirección `https://` del proxy. Sin ella, el servidor no arranca.
- Añade `-e OLIVARES_LOGIN_TRUSTED_PROXIES=<range>`, el rango de esa red:
  `docker network inspect <network> --format '{{range .IPAM.Config}}{{.Subnet}} {{end}}'` lo imprime.

:::caution[Nunca publiques estos puertos]
Aquí las contraseñas y los tokens pasan por 8443 y 8444 sin cifrar. Solo los contenedores de la red
del proxy pueden llegar a ellos.
:::

Si el inicio de sesión dice que el servidor no confía en el reverse proxy, añade la dirección del
proxy a `OLIVARES_LOGIN_TRUSTED_PROXIES` y vuelve a crear el contenedor. El log del servidor nombra
esa dirección.

## 7. Actualizaciones

El volumen de datos persiste entre reemplazos de contenedor, así que una actualización es: copia de seguridad,
descarga la nueva tag fijada, recrea el contenedor.

```bash
# docker run: back up first (see §4), then run the whole §2 block again with this line added right
# before its "docker run -d". The old container is removed only once the new image is verified and
# its session profiles are ready, and the olivares-data volume is reused. If a step fails, correct
# what it names and run the whole block again.
if docker container inspect olivares >/dev/null 2>&1; then docker stop olivares && docker rm olivares; fi &&
```

```bash
# Compose: back up first (see §4), pull the new release and re-verify it (see §1):
docker pull docker.io/olivaresai/olivares:<new-version>
# then set OLIVARES_IMAGE to the new digest in .env, and:
docker compose -f deploy/compose/docker-compose.yml up -d
```

Recrear el contenedor no toca el volumen con nombre, así que el store, la clave de firma
y el material TLS se conservan. **Haz siempre copia de seguridad antes de actualizar**, y re-verifica la nueva
imagen antes de recrear.

Un contenedor activado para Olivares AI Engineer u Olivares AI Business no necesita otro paso: en el primer arranque de la imagen nueva, el servidor descarga el build con licencia de la nueva versión en el volumen de datos antes de atender peticiones. Mientras ese build no está disponible, ejecuta el build con licencia que ya tiene ([Instalar una licencia](/es/how-to/install-a-license/#docker-y-compose)).

## 8. Fija por digest para producción

Las tags mutables (`:<version>`, `:latest`) son para evaluación. En producción, fija el
**digest** que verificaste — un digest es inmutable y es exactamente lo que aprobaste:

```bash
docker run ... docker.io/olivaresai/olivares@sha256:<digest> serve ...
```

Para Compose, fija la referencia de digest en `deploy/compose/.env`:

```bash
OLIVARES_IMAGE=docker.io/olivaresai/olivares@sha256:<digest>
```

Para scale-out y multi-nodo, usa el chart de `./business-chart` y fija la imagen
publicada por digest. La publicación OCI del chart no está verificada (`publication-unverified`): nunca se ha publicado desde este repositorio, y el lado del registro no es observable.
Véase [Autoaloja Olivares AI](/es/how-to/self-hosting/) para el comando desde fuente e
[Instala en un entorno air-gapped](/es/how-to/air-gap-install/) para sitios totalmente
desconectados.
