---
title: Deploy with Docker
description: >-
  Pull and verify the image from Docker Hub, then run Olivares AI in
  production with Docker: hardened single-node SQLite, multi-tenant Postgres,
  scheduled DR backups, reverse-proxy TLS termination, upgrades and
  digest-pinning.
---

> Olivares AI Business deployment packages are supplied through the Olivares AI Business channel; their publication is unverified here. Verify the chart package and its publisher using the channel instructions before using the local chart below. The flat manifest example uses an Olivares AI Business-supplied file named `business-install.yaml`. Air-gapped installation requires Olivares AI Enterprise.


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Air-gapped installation requires Olivares AI Enterprise.


This guide is for engineers and SREs putting Olivares AI into
production with Docker. The whole product is a single image, the engine
with the web UI embedded, so a single host can run the SQLite topology with no
external dependencies, and a Postgres override gives you the multi-tenant topology
when you need it. Container images are based on AlmaLinux 10, the system of Olivares AI Server (with
Node.js 24 for the agent tools), and run as a non-root user. On amd64 the image needs a CPU with
x86-64-v2, which every 64-bit Intel and AMD processor from about 2009 on has; older processors and
the qemu64 and kvm64 CPU models of virtual machines are not supported, so give a virtual machine the
host's CPU model or x86-64-v2. Started on a CPU without it, the container prints why and stops. Every path keeps the same secure defaults: no default credentials,
a one-time setup token and TLS on by default. The host port is published on every
interface, because this is a server: restrict it deliberately, as shown below.

:::note[Published container images]
Olivares AI container images and checksum/signature attestations are published on Docker Hub and GHCR for every release. Verify each pulled digest before running it in production.
:::

For the decision-page view of all deployment options and their defaults, see
[Self-host Olivares AI](/how-to/self-hosting/). For disconnected sites, see
[Install in an air-gapped environment](/how-to/air-gap-install/); for scale-out, see
the Kubernetes/Helm path below.

## 1. Pull and verify the image

The official container pull is **Docker Hub**:

```bash
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
{ docker pull "docker.io/olivaresai/olivares:$tag" || docker pull "ghcr.io/olivaresai/olivares:$tag"; }
```

The same content is also published to `ghcr.io/olivaresai/olivares`: identical by digest,
and used as the build registry and the fallback. Docker Hub rate-limits **anonymous**
pulls; ghcr.io does not rate-limit anonymous pulls of public images, so `docker login`
or the ghcr.io coordinate is the way out if a CI node or a large fleet hits the ceiling.
Tags carry **no leading `v`**:
`:<version>` pins a release and `:latest` floats on both public registries
(`linux/amd64`, `linux/arm64`). The hardened FIPS 140-3 and STIG container images are distributed
through `licenses.olivares.ai` as signed `docker load` archives (`linux/amd64`-only) rather than
public registry tags.

Olivares AI runs on your hosts, so verify before you run. Signing is
**keyless** (Sigstore) against the project's GitHub Actions identity, and works
identically against either registry: the signatures and attestations are copied to
Docker Hub by `cosign copy`, so the digest is the same:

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

The full chain (checksums signature, SBOM, OpenVEX, SLSA provenance) is in
[Verify what you downloaded](/how-to/verify-a-release/). Once verified, deploy by the
**digest** you verified, never a mutable tag (see [§8](#8-pin-by-digest-for-production)).

## 2. Single node, SQLite

### With `docker run` (hardened)

The image's default command binds `0.0.0.0` **inside the container** so you can front
it with ingress; the host-side port mapping decides exposure. It publishes on every
host interface below: use `-p 127.0.0.1:8443:8443` instead to keep the console on the
host itself. Run it non-root, read-only, with all capabilities dropped:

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

The block verifies the digest you just pulled with cosign and stops if the check fails (cosign must be installed). It then runs the image by that digest, not by the tag.

| Flag | Why |
|---|---|
| `--user 65532:65532` | run as the non-root `nonroot` UID baked into the image |
| `--read-only` | the root filesystem is immutable; only the data volume and `/tmp` are writable |
| `--tmpfs /tmp` | a writable scratch tmpfs, required because the rootfs is read-only |
| `--cap-drop ALL` | the engine needs no Linux capabilities |
| `--security-opt no-new-privileges` | block privilege escalation via setuid binaries |
| `--security-opt seccomp=olivares-sessions.json $apparmor` | the session seccomp profile, read from the image by the first command: Docker's default plus the user, network, mount, PID and IPC namespaces a session confines its tool in (where Docker uses AppArmor, as on Debian and Ubuntu, `$apparmor` also selects the session AppArmor profile the block loads) |
| `--security-opt systempaths=unconfined` | on a server of two or more people a session mounts a `/proc` of its own, which the kernel refuses while Docker covers entries of the container's `/proc`; without this option such a session is not started, and the refusal names the option. The session AppArmor profile refuses the paths Docker stops covering ([what was measured](https://github.com/olivaresai/olivares/blob/main/SECURITY.md)) |
| `--device /dev/net/tun` | the TUN device a session's route to your network needs (pasta, in the image, gives each session a network of its own); without it a session reaches HTTP and HTTPS through its proxy only, and Git over SSH or a database on your network does not answer |
| `-v olivares-data:/var/lib/olivares` | persist the data directory (see [§5](#5-operating-notes)) |
| `-e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443"` | `OLIVARES_PUBLIC_URL` is the address people open from other machines. Inside the container the server sees only the container's own name and addresses, so its certificate, the address it prints and its passkeys follow this setting: `hostname -f` gives this host's full name. If people reach the server by another name, put that name there, with the port the first `-p` publishes. |
| `-p 8443:8443` | publish HTTPS (REST + web UI) on **every host interface** |
| `-p 8444:8444` | publish gRPC (ingest and gRPC API) on every host interface |

Read the one-time setup token from the logs and create the first administrator:

```bash
docker exec olivares olivares first-boot   # the console address(es) + setup state
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

curl -fsS -k -X POST https://127.0.0.1:8443/v1/setup \
  -H 'Content-Type: application/json' \
  -d '{"token":"<olst_ token>","email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'
```

`-k` accepts the self-signed certificate the engine mints on first boot; replace it
with a real certificate via a reverse proxy ([§6](#6-reverse-proxy--tls-termination))
or your own TLS material. The token is shown **once** and is single-use.

### With Docker Compose

The repository ships a Compose stack that wires the volume, the published ports and the
same hardening flags as above. The engine's container is named `olivares`, so the
commands below are one argv each and need no shell in the image:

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

The `printf` line records the address people open from other machines in `deploy/compose/.env`, once: this host's full name from `hostname -f`. Inside the container the server sees only the container's own name, so its certificate, the address it prints and its passkeys follow `OLIVARES_PUBLIC_URL`. If people reach the server by another name, edit that line in `deploy/compose/.env` before `up`.

The base file defaults the image to that release's tag on `docker.io/olivaresai/olivares`; for a
verifiable production deploy set `OLIVARES_IMAGE` in `deploy/compose/.env` to a
digest-pinned reference (see [§8](#8-pin-by-digest-for-production)). Data persists in
the `olivares-data` volume.

### Choose the setup token

The server makes the one-time token and prints it in its log. You can choose it instead,
for example on a platform that generates values and shows them on its form. Set at least
32 random characters (`openssl rand -hex 32` prints 64) in one of these settings:

| Setting | Use |
|---|---|
| `OLIVARES_SETUP_TOKEN` | The token itself. With Compose, set it in `deploy/compose/.env`. A person who administers Docker can read it with `docker inspect`. |
| `OLIVARES_SETUP_TOKEN_FILE` | The path, in the container, of a file that holds the token, such as a Compose or Kubernetes secret. UID `65532` must be able to read it. |

The server then prints no token: its log names the setting. It refuses to start with a short
or guessable token, and no longer reads the setting when the first account exists.

### If terminals and tool sessions do not start

A container without the session profiles serves the console, but refuses terminals and tool
sessions. The refusal, the first steps of the console and the **People** page name the option
that is missing.

| What is missing | What you see |
|---|---|
| the session seccomp profile | No session starts: `operation not permitted`. |
| the session AppArmor profile, where Docker uses AppArmor | The sessions of one person start, and no session starts when the server has a second person. With Docker before 29.5 on Debian 13, no session starts at all. |
| `systempaths=unconfined` | No session starts when the server has a second person. |

Create the container again with the block above; the data volume keeps what the server holds.
A platform that creates the container from a template cannot load an AppArmor profile: load it
once on the host, with the commands in the block.

## 3. Multi-tenant Postgres

For the multi-tenant topology, layer the Postgres override on top of the base file.
Set three distinct passwords first, using only `A-Z a-z 0-9 . _ ~ -` for this
Compose demo, then bring the stack up:

```bash
cp deploy/compose/.env.example deploy/compose/.env   # set three distinct passwords in deploy/compose/.env:
# POSTGRES_SUPERUSER_PASSWORD, OLIVARES_DB_PASSWORD, OLIVARES_ADMIN_PASSWORD
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d
```

The override brings up `postgres:16-alpine`, provisions the **least-privilege**
`olivares_app` role and `olivares` database on first init (running the canonical
`deploy/postgres/01-app-role.sql` via `initdb/10-app-role.sh`), and points the engine
at that non-superuser role with `--engine=postgres`. This makes the FORCE-RLS tenant
backstop real: the engine **refuses to start** against a superuser/`BYPASSRLS` role.

The override also provisions `olivares_admin`, a separate `NOSUPERUSER BYPASSRLS`
role with read-only access to the engine tables. The engine uses it through
`--admin-dsn` for cross-tenant reads, including first setup.

:::caution[`sslmode=disable` is for the in-network demo only]
The DSN in the override uses `sslmode=disable` because both containers share a Docker
network. **Production uses TLS with `sslmode=verify-full`.** For a hardened deployment
prefer the Helm chart with a DSN Secret and a managed (or your own) Postgres: see
[§8](#8-pin-by-digest-for-production).
:::

## 4. Disaster-recovery backups

The backup profile produces scheduled, ledger-continuity-safe DR bundles: the store
snapshot plus the signing keys, encrypted under your KEK, with a manifest of the
per-tenant chain tips.

Keep the passphrase in a private file outside the checkout and the image, and keep
a copy somewhere safe off this host: without it, no bundle can be restored. Give
the backup container read-only access to it (the image runs as UID `65532`):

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

The job shares the engine's data volume, writes the bundle to the `olivares-backups`
volume, and leaves retention to the host: prune old
bundles with a host cron (`find <backups> -name '*.drbundle' -mtime +14 -delete`). Wrap
the run in host cron for a scheduled RPO and **mirror the `olivares-backups` volume
offsite**: a same-host backup is not disaster recovery. Restore and verify with:

```bash
olivares dr restore --in <bundle> --data-dir <dir> --passphrase-file /path/to/private-passphrase
```

The full RPO/RTO, key-custody and DR-drill procedure lives with the repository's DR
runbook; the higher-level walkthrough is [Back up and restore](/how-to/backup-and-restore/).

## 5. Operating notes

**Health.** The image's health check runs `olivares readyz`, so `docker ps` and your platform
show `healthy` when the engine is ready. The engine also answers `/livez` and `/readyz` on the
HTTPS port, for a probe from the host or from your orchestrator:

```bash
# liveness — process is up; no dependency checks, so a store outage never restart-loops:
curl -fsS -k https://127.0.0.1:8443/livez

# readiness — store ping (and HA leadership): 200 when serving, 503 when the store is down:
curl -fsS -k https://127.0.0.1:8443/readyz
```

`/readyz` reachability is the availability signal: wire it into your external
monitoring (see [Monitor with Prometheus](/how-to/monitor-with-prometheus/)).

**The setup token only appears once, in the logs**, unless you chose it
([§2](#choose-the-setup-token)). First boot prints a single-use
`olst_…` token in the container output. Capture it with
`docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'` (or the Compose equivalent) before
the buffer rotates; it is consumed when you create the first administrator.

**Back up the data directory.** `/var/lib/olivares` (the `olivares-data` volume) holds
the **SQLite store, the audit signing key, and the TLS material**. Losing it loses the
ledger's signing identity and breaks audit continuity, so protect and back up the
volume: use the DR profile in [§4](#4-disaster-recovery-backups), not an ad-hoc copy
of a live store.

### Serve the console on port 443

The console listens on 8443 inside the container; the host's mapping decides the port people
reach. Publish 443 to it and declare the address without a port, so the startup banner, the
certificate and the passkey relying party name 443:

- `docker run`: add `-p 443:8443` (or replace `-p 8443:8443` with it) and `-e OLIVARES_PUBLIC_URL=https://olivares.example.com`.
- Compose: add `- "${OLIVARES_BIND:-0.0.0.0}:443:8443"` under `ports:` in an override file
  and set `OLIVARES_PUBLIC_URL` in `.env` (`deploy/compose/README.md`, "Serve the console on port 443").

The Docker daemon binds the host's port, so `--cap-drop ALL` stays. The console's port
setting (Settings › Server address, `olivares port set`) does not apply in a container: it
answers `port_set_by_deployment` with the sentence to change the mapping, because moving the
port inside would leave the mapping pointing at nothing. A port saved before (a data volume
moved from a package install) is kept and not served. The packages bind 443 themselves
([Install from packages](/how-to/install-from-packages/)).

## 6. Reverse proxy / TLS termination

Out of the box the engine serves its own **self-signed** certificate, which is fine
for evaluation but not for clients that validate trust. In production, restrict the engine to
loopback (`-p 127.0.0.1:8443:8443`, or `OLIVARES_BIND=127.0.0.1` in Compose) and front
it with a reverse proxy that terminates TLS with an operator-provided certificate (from
your CA or ACME), so the proxy is the only thing exposed on the network.

Because the engine itself speaks TLS, the proxy connects to it over HTTPS on that
restricted port. A minimal nginx server block:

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

The equivalent with Caddy, which provisions a public certificate automatically:

```caddy
olivares.example.com {
  reverse_proxy https://127.0.0.1:8443 {
    transport http {
      tls_insecure_skip_verify   # the engine's cert is self-signed
    }
  }
}
```

Keep the engine's host ports bound to `127.0.0.1` (the defaults above) so only the
proxy is reachable. The gRPC ingest port (`8444`) is for collectors; expose it
deliberately, with its own TLS path, only if you run the distributed topology.

### The proxy runs in a container

Traefik, nginx or Caddy in a container of its own, or the proxy of a platform such as Dokploy,
Coolify or Easypanel, can connect to the engine over plain HTTP on a Docker network that both
share. Use `docker-compose.proxy.yml` in place of `docker-compose.yml`:

```bash
OLIVARES_PUBLIC_URL=https://olivares.example.com \
  docker compose -f deploy/compose/docker-compose.proxy.yml up --wait --wait-timeout 120
docker network connect olivares_default <proxy container>
```

Send the domain to `http://olivares:8443`. In a platform, choose this file from the repository,
send your domain to the service `olivares`, port 8443, over HTTP, and set `OLIVARES_PUBLIC_URL`
to the `https://` address of the domain.

If people open the console from private addresses, such as a company network or a VPN, set
`OLIVARES_LOGIN_TRUSTED_PROXIES` to the network of the proxy only. The default of this file trusts
every private range, so a browser in one of them could choose the address that its failed sign-ins
count against. Make the proxy replace `X-Forwarded-For` too; in nginx:
`proxy_set_header X-Forwarded-For $remote_addr;`.

With `docker run`, start from the block in [§2](#with-docker-run-hardened) and change this:

- Leave out both `-p` options.
- Add `--network <network>`, the network of the proxy.
- Add `-e OLIVARES_PLAIN_HTTP_BEHIND_PROXY=true`.
- Set `OLIVARES_PUBLIC_URL` to the `https://` address of the proxy. The server refuses to start
  without it.
- Add `-e OLIVARES_LOGIN_TRUSTED_PROXIES=<range>`, the range of that network:
  `docker network inspect <network> --format '{{range .IPAM.Config}}{{.Subnet}} {{end}}'` prints it.

:::caution[Never publish these ports]
Passwords and tokens cross 8443 and 8444 without encryption here. Only the containers on the
network of the proxy may reach them.
:::

If sign-in says that the server does not trust the reverse proxy, add the address of the proxy
to `OLIVARES_LOGIN_TRUSTED_PROXIES` and create the container again. The server's log names that
address.

## 7. Upgrades

The data volume persists across container replacements, so an upgrade is: back up,
pull the new pinned tag, recreate the container.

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

Recreating the container does not touch the named volume, so the store, signing key
and TLS material carry over. Always **back up before upgrading**, and re-verify the new
image before recreating.

A container activated for Olivares AI Engineer or Olivares AI Business needs no other step: at the first start of the new image, the server downloads the licensed build of the new version into the data volume before it serves. While that build is not available, it runs the licensed build it already has ([Install a license](/how-to/install-a-license/#docker-and-compose)).

## 8. Pin by digest for production

Mutable tags (`:<version>`, `:latest`) are for evaluation. In production, pin the
**digest** you verified: a digest is immutable and is exactly what you signed off on:

```bash
docker run ... docker.io/olivaresai/olivares@sha256:<digest> serve ...
```

For Compose, set the digest reference in `deploy/compose/.env`:

```bash
OLIVARES_IMAGE=docker.io/olivaresai/olivares@sha256:<digest>
```

For scale-out and multi-node, use the chart source at `./business-chart` and pin
the published container image by digest. The chart's OCI publication is unverified (`publication-unverified`): it has never been published from this repository, and the registry side is not observable.
See [Self-host Olivares AI](/how-to/self-hosting/) for the source command and
[Install in an air-gapped environment](/how-to/air-gap-install/) for fully
disconnected sites.
