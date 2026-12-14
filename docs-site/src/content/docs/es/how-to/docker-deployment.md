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
docker pull "docker.io/olivaresai/olivares:$tag"
```

El mismo contenido también se publica en `ghcr.io/olivaresai/olivares` — idéntico por
digest, usado como copia de respaldo y como registry de build. Docker Hub limita la tasa de
descargas **anónimas**; ghcr.io no limita las descargas anónimas de imágenes públicas, así que
`docker login` o la coordenada de ghcr.io es la salida si un nodo de CI o una flota grande topa
con el límite. Las tags no llevan **ningún `v` inicial**:
`:<version>` fija una release, `:latest` flota, y `:<version>-fips` / `:<version>-stig` son
las variantes endurecidas. Las tags base y `:latest` son multi-arch
(`linux/amd64`, `linux/arm64`); `fips`/`stig` son solo `amd64`.

Olivares AI corre en tus hosts, así que verifica antes de ejecutar. La firma es
**sin claves (keyless)** (Sigstore) contra la identidad de GitHub Actions del proyecto, y funciona
de forma idéntica contra cualquiera de los registries — las firmas y atestaciones se copian a
Docker Hub mediante `cosign copy`, de modo que el digest es el mismo:

```bash
# fallback: ghcr.io/olivaresai/olivares (same digest)
IMAGE=docker.io/olivaresai/olivares
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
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
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
docker volume create olivares-data &&
docker pull "docker.io/olivaresai/olivares:$tag" &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' "docker.io/olivaresai/olivares:$tag") &&
cosign verify "$img" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" \
  /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if grep -qsw userns_create /sys/kernel/security/apparmor/features/namespaces/mask; then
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
| `--security-opt seccomp=olivares-sessions.json $apparmor` | el perfil seccomp de sesiones, que el primer comando lee de la imagen: el de Docker por defecto más los espacios de nombres de usuario, red, montaje, PID e IPC en los que una sesión confina su herramienta (donde AppArmor restringe los espacios de nombres de usuario, como en Debian 13 y Ubuntu 24.04 y posteriores, `$apparmor` selecciona además el perfil AppArmor de sesiones que carga el bloque) |
| `--security-opt systempaths=unconfined` | en un servidor de dos o más personas una sesión monta un `/proc` propio, que el kernel niega mientras Docker cubra entradas del `/proc` del contenedor; sin esta opción esa sesión no arranca y la negativa nombra la opción. El perfil AppArmor de sesiones niega las rutas que Docker deja de cubrir ([lo medido](https://github.com/olivaresai/olivares/blob/main/SECURITY.md)) |
| `--device /dev/net/tun` | el dispositivo TUN que necesita la ruta de una sesión hacia tu red (pasta, en la imagen, da a cada sesión una red propia); sin él, una sesión llega solo a HTTP y HTTPS a través de su proxy, y Git por SSH o una base de datos de tu red no responden |
| `-v olivares-data:/var/lib/olivares` | persiste el directorio de datos (véase [§5](#5-notas-de-operación)) |
| `-e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443"` | `OLIVARES_PUBLIC_URL` es la dirección que se abre desde otras máquinas. Dentro del contenedor el servidor solo ve el nombre y las direcciones del propio contenedor, así que su certificado, la dirección que muestra y sus passkeys siguen este ajuste: `hostname -f` da el nombre completo de este host, el mismo que muestran los paquetes. Si se llega al servidor por otro nombre, ponga ese nombre, con el puerto que publica el primer `-p`. |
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

La línea `printf` guarda una vez en `deploy/compose/.env` la dirección que se abre desde otras máquinas: el nombre completo de este host según `hostname -f`, el mismo que muestran los paquetes. Dentro del contenedor el servidor solo ve el nombre del propio contenedor, así que su certificado, la dirección que muestra y sus passkeys siguen `OLIVARES_PUBLIC_URL`. Si se llega al servidor por otro nombre, cambie esa línea de `deploy/compose/.env` antes de `up`.

El fichero base fija por defecto la imagen a la tag de esa release en `docker.io/olivaresai/olivares` (Docker Hub); para un
despliegue de producción verificable, fija `OLIVARES_IMAGE` en `deploy/compose/.env` a una
referencia fijada por digest (véase [§8](#8-fija-por-digest-para-producción)). Los datos persisten en
el volumen `olivares-data`.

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

**Sondea la salud desde el host, no desde el contenedor.** La imagen
no define intencionadamente ningún `HEALTHCHECK` dentro del contenedor.
El motor expone `/livez` y `/readyz` en el puerto HTTPS; sondéalos desde el host
(o tu orquestador):

```bash
# liveness — process is up; no dependency checks, so a store outage never restart-loops:
curl -fsS -k https://127.0.0.1:8443/livez

# readiness — store ping (and HA leadership): 200 when serving, 503 when the store is down:
curl -fsS -k https://127.0.0.1:8443/readyz
```

La accesibilidad de `/readyz` es la señal de disponibilidad — cablearla a tu
monitorización externa (véase [Monitoriza con Prometheus](/es/how-to/monitor-with-prometheus/)).

**El token de configuración solo aparece una vez, en los logs.** El primer arranque imprime un
token `olst_…` de un solo uso en la salida del contenedor. Captúralo con
`docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'` (o el equivalente de Compose) antes de
que el búfer rote; se consume cuando creas el primer administrador.

**Haz copia de seguridad del directorio de datos.** `/var/lib/olivares` (el volumen `olivares-data`) contiene
el **store SQLite, la clave de firma de auditoría y el material TLS**. Perderlo pierde
la identidad de firma del ledger y rompe la continuidad de auditoría, así que protege y respalda el
volumen — usa el perfil de DR de [§4](#4-copias-de-seguridad-de-recuperación-ante-desastres), no una copia ad-hoc
de un store en vivo.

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

## 7. Actualizaciones

El volumen de datos persiste entre reemplazos de contenedor, así que una actualización es: copia de seguridad,
descarga la nueva tag fijada, recrea el contenedor.

```bash
# 1. Back up first (see §4).
# 2. Pull the new release and re-verify it (see §1):
docker pull docker.io/olivaresai/olivares:<new-version>

# docker run:
docker stop olivares && docker rm olivares
# re-run the §2 command with the new tag — the olivares-data volume is reused.

# Compose: set OLIVARES_IMAGE to the new digest in .env, then:
docker compose -f deploy/compose/docker-compose.yml up -d
```

Recrear el contenedor no toca el volumen con nombre, así que el store, la clave de firma
y el material TLS se conservan. **Haz siempre copia de seguridad antes de actualizar**, y re-verifica la nueva
imagen antes de recrear.

Un contenedor activado para Olivares AI Engineer u Olivares AI Business no necesita otro paso: en el primer arranque de la imagen nueva, el servidor descarga el build con licencia de la nueva versión en el volumen de datos antes de atender peticiones. Mientras ese build no está disponible, ejecuta el build con licencia que ya tiene ([Instalar una licencia](/how-to/install-a-license/#docker-and-compose)).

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
