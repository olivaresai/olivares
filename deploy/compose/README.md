<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->
# Olivares AI: Docker Compose (single node)

The one-command single-host deployment. The base file runs the engine with the
embedded pure-Go SQLite store: zero external dependencies, air-gap-ready.

## Quickstart (SQLite, one command)

On hosts that mediate user namespace creation, complete
[the AppArmor setup](#session-confinement-on-apparmor-hosts) before starting the stack.

```sh
grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

The `printf` line records the address people open from other machines in `deploy/compose/.env`, once: this host's full name from `hostname -f`. Inside the container the server sees only the container's own name, so its certificate, the address it prints and its passkeys follow `OLIVARES_PUBLIC_URL`. If people reach the server by another name, edit that line in `deploy/compose/.env` before `up`.

Then, without a shell, these four commands are the whole operator surface:

```sh
# where the console answers, and whether first setup is still pending
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares first-boot

# the one-time setup token, printed once at first boot
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

# what is running, and how to stop it
docker compose -f deploy/compose/docker-compose.yml ps
docker compose -f deploy/compose/docker-compose.yml down
```

**Every one of them needs the `-f`.** Compose looks for a compose file in the working
directory and this one lives in `deploy/compose/`, so a bare `docker compose ps` at the
repository root answers *"no configuration file provided"*. Run `export
COMPOSE_FILE=deploy/compose/docker-compose.yml` once if you would rather not repeat it.

**`olivares quickstart` is the local-binary path, not this one.** In Docker the server is
already running: the container's command is `serve`, and `quickstart` would start a second
engine inside the container. Use the commands above instead.

The engine is named `olivares` (the project is named in the compose file, so the container
is not `compose-olivares-1`), and the Postgres and backup services of the overrides are
`olivares-postgres-1` and `olivares-backup-1`.

The host ports are published on **every interface** by default: this is a server, the
console serves TLS with a self-signed first-boot certificate, and there are no default
credentials. Set `OLIVARES_BIND=127.0.0.1` in `.env` to restrict it to the host itself. Note
that a published Docker port is DNAT'd ahead of a host firewall's INPUT chain, so that
variable, not `ufw deny 8443`, is what closes it. Data persists in the `olivares-data`
volume (audit signing key, TLS material, the SQLite store).

If the setup token scrolled away or the log rotated, and no administrator exists yet, mint a
replacement without a restart:

```sh
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares first-boot --new-token
```

### Choose the setup token

A platform that generates values can show the token to the person who installs, so that nobody
looks for it in the log. Set at least 32 random characters, for example from
`openssl rand -hex 32`, as `OLIVARES_SETUP_TOKEN` in `deploy/compose/.env`. The server then
prints no token. It refuses to start with a short or guessable one, and it no longer reads the
setting when the first account exists.

A person who administers Docker can read a variable with `docker inspect`. To keep the token in
a file, write one that the engine's user, UID 65532, can read:

```sh
sudo install -d /srv/olivares
openssl rand -hex 32 | sudo install -o 65532 -g 65532 -m 0400 /dev/stdin /srv/olivares/setup-token
```

Then name it in a Compose secret, in an override file of your own:

```yaml
services:
  olivares:
    environment:
      OLIVARES_SETUP_TOKEN_FILE: /run/secrets/olivares_setup_token
    secrets:
      - olivares_setup_token
secrets:
  olivares_setup_token:
    file: /srv/olivares/setup-token
```

**Compose readiness contract.** The image carries `olivares readyz`,
and the reference stack invokes it directly, with no shell, curl, or wget. The hermetic
battery proves local HTTP 200 → rc 0, a received non-200 → rc 1, and an input/TLS/
transport failure → rc 2; `up --wait` consumes that health state. The probe trusts the
certificate chain the engine serves (`/var/lib/olivares/public/tls.crt`), so it follows an
operator-supplied certificate as well as the first-boot one. **Docker qualification
remains unmeasured until the dispatch workflow succeeds** for this commit, so the
workflow's presence alone is not a recorded hosted-Docker result.

## Olivares AI Engineer or Olivares AI Business

The stack runs the public Olivares AI Community image, and it stays that image. To run a paid
edition, activate the license in the running engine, from any folder:

```sh
docker exec -it olivares olivares activate
```

Paste the activation key from your license email when it asks. The command activates the key,
downloads the licensed build of the image's version, verifies it with the key that the image
carries, keeps it in the `olivares-data` volume (`ota/`) and restarts the engine on it. The
container keeps its ID, its data and its configuration. A later `pull` and `up -d`, a `restart` or a
recreate keeps the licensed build; with a newer image, the engine first downloads the licensed build
of that version, and runs the one it has while that version is not available.

`olivares` is the `container_name` of this file. If you changed it, use your name or the ID from
`docker ps`. To activate at the first start with no prompt, give the key as a Compose secret and point
`OLIVARES_ACTIVATION_KEY_FILE` at it in an override file of your own:

```yaml
services:
  olivares:
    environment:
      OLIVARES_ACTIVATION_KEY_FILE: /run/secrets/olivares_activation_key
    secrets:
      - olivares_activation_key
secrets:
  olivares_activation_key:
    file: ./activation-key.txt
```

[Install a license](../../docs-site/src/content/docs/how-to/install-a-license.md#docker-and-compose)
says what each refusal means.

## Reach the engine from another machine

The first-boot certificate names what the engine can see from inside the container:
`localhost`, the container's hostname and its container addresses. The address other
machines type is the host's, which the container does not know, so a CLI or API client
there is refused with `The engine's certificate covers …, not <address>`, even with the
right pin. Declare that address with `OLIVARES_PUBLIC_URL` in `.env` and the engine adds
its host, an IP address or a DNS name, to the certificate next to those names:

```sh
OLIVARES_PUBLIC_URL=https://olivares.example.com:8443
```

```sh
docker compose -f deploy/compose/docker-compose.yml up -d    # start-time only
docker compose -f deploy/compose/docker-compose.yml logs olivares | grep pin_sha256
```

Then, from the other machine, with the `pin_sha256` value that line prints:

```sh
olivares auth login --server https://olivares.example.com:8443 --pin-sha256 <pin_sha256> --token-file <file>
```

Setting, changing or clearing the variable re-issues the certificate at the next start
from the same local CA and key, so the trust bundle and the `pin_sha256` that clients
already hold keep working. Without the variable the certificate is what it was. A
certificate you supply with `--tls-cert` and `--tls-key` is never changed: it has to name
the address itself. The variable also sets the console address the startup banner prints
and the passkey relying party.

### Serve the console on port 443

Inside the container the console always listens on 8443; the port people reach is the one
the host publishes. To serve it on 443, publish 443 as well in a Compose override (Compose
adds an override's `ports` to the base file's, so 8443 keeps answering), and declare the
address without a port, so the banner, the certificate and the passkey relying party name
443:

```yaml
# deploy/compose/docker-compose.https.yml, next to the base file
services:
  olivares:
    ports:
      - "${OLIVARES_BIND:-0.0.0.0}:443:8443"
```

```sh
OLIVARES_PUBLIC_URL=https://olivares.example.com    # in .env
docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/docker-compose.https.yml up -d --wait
```

Docker's daemon binds the host's 443, so the container needs no capability for it. The
console's port setting (Settings › Server address, `olivares port set`) does not apply in a
container and says so: moving the port inside would leave the mapping pointing at nothing.
Change the mapping instead. The health check keeps probing 8443 inside the container.

### Use your own certificate

To serve a certificate from your own CA, mount it and restate the container's command with
`--tls-cert` and `--tls-key` in a Compose override. Compose replaces a `command` list as a
whole, so the override repeats the base file's flags:

```yaml
# deploy/compose/docker-compose.tls.yml, next to the base file; ./certs is deploy/compose/certs
services:
  olivares:
    command:
      - serve
      - --listen=:8443
      - --grpc-listen=:8444
      - --data-dir=/var/lib/olivares
      - --checkpoint-interval=1h
      - --tls-cert=/certs/tls.crt
      - --tls-key=/certs/tls.key
    volumes:
      - ./certs:/certs:ro
```

The certificate has to name the address your machines type, and the engine refuses a key
file readable by anyone but its owner, so give the key mode `0600` and owner UID 65532, the
container user. Then start both files together and give clients your CA, not a pin:

```sh
docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/docker-compose.tls.yml up -d --wait
olivares auth login --server https://olivares.example.com:8443 --ca-cert <your-ca.pem> --token-file <file>
```

The container's health check follows the certificate the engine serves, so it stays healthy
with yours: the engine publishes the chain it serves at `/var/lib/olivares/public/tls.crt`
and the probe trusts that file.

## Behind a reverse proxy that terminates TLS

A proxy in a container on the same Docker host can hold the certificate and connect to the
engine over plain HTTP: your own Traefik, nginx or Caddy, or the proxy of a platform such as
Dokploy, Coolify or Easypanel. `docker-compose.proxy.yml` is the stack for that. It is a
complete file, used in place of `docker-compose.yml`:

```sh
OLIVARES_PUBLIC_URL=https://olivares.example.com \
  docker compose -f deploy/compose/docker-compose.proxy.yml up --wait --wait-timeout 120
docker network connect olivares_default <proxy container>
```

Send the domain to `http://olivares:8443`. In a platform, choose this file from the repository,
send your domain to the service `olivares`, port 8443, over HTTP, and set `OLIVARES_PUBLIC_URL`
to the `https://` address of the domain.

- **It publishes no port. Do not add one.** Passwords and tokens cross 8443 and 8444 without
  encryption, so only the containers on the networks of the stack may reach them.
- The engine refuses to start this way if `OLIVARES_PUBLIC_URL` does not start with `https://`.
- `OLIVARES_LOGIN_TRUSTED_PROXIES` names the networks that a proxy connects from. The default in
  this file is every private range that Docker uses. When you know the network of the proxy, set
  its range. If the proxy connects from another address, sign-in is refused with the reason, and
  the engine's log names the address to add.
- If people open the console from private addresses, such as a company network or a VPN, set
  `OLIVARES_LOGIN_TRUSTED_PROXIES` to the network of the proxy only. The default trusts every
  private range, so a browser in one of them could choose the address that its failed sign-ins
  count against. Make the proxy replace `X-Forwarded-For` too; in nginx:
  `proxy_set_header X-Forwarded-For $remote_addr;`.
- The Postgres, backup and agentops overrides layer on this file as on `docker-compose.yml`.
- Collectors on other machines need the gRPC port. Send it through the proxy too, as HTTP/2
  without TLS (h2c) to `olivares:8444`.

To keep the TLS of the engine between the two, use `docker-compose.yml` with
`OLIVARES_BIND=127.0.0.1` and a proxy on the host:
[Change the port and the certificate](../../docs-site/src/content/docs/how-to/change-port-and-certificate.md#behind-a-reverse-proxy).

## Agent tools and first-session resources

The engine and its child tools share a ceiling of **4 GiB RAM** and the host's
CPUs: the file sets no CPU limit, because a Docker daemon refuses a container
whose CPU limit exceeds the daemon's CPU count, so any limit above 1 would stop
`docker compose up` on a 1-CPU host. The reservation remains 0.1 CPU and 256 MiB.
To cap the CPUs or lower the memory, add a Compose override, with a CPU limit of
at most the host's CPU count:

```yaml
services:
  olivares:
    deploy:
      resources:
        limits:
          cpus: "1.0"
          memory: 1G
```

Agent CLIs, including Claude Code, are not bundled in the image. Install them
from **AI tools** after setup: the managed installer verifies vendor downloads
and places them under `/var/lib/olivares/tools`, as UID 65532 with a read-only
root filesystem. Keep the `olivares-data` volume when recreating the container;
it also holds tool receipts, account homes and caches.

The `managed-tools` PR job measures the former 1 CPU / 1 GiB limits and the
shipped defaults on fresh volumes, installs OpenCode and Claude Code through
the authenticated API, and checks cold tool status again after recreation.
The default profile must answer each tool status request within five seconds.
This does not qualify a provider login, a model response, or native deb/rpm
installation; package install/upgrade qualification remains in the release gate.

## Size it for many sessions

The defaults hold the engine and a few light sessions. With more sessions at once, three
limits decide whether the stack stays up: memory, processes and `/tmp`. Each one below is an
override. The shipped defaults do not change.

| Limit | Shipped default | For N concurrent sessions |
| --- | --- | --- |
| Memory | `4G` | 0.25 GiB + 0.4 GiB × N (0.8 GiB for an OpenCode session), plus the largest build or test run a session starts, plus what `/tmp` holds while it is in RAM |
| Processes | none set here, so the Docker daemon's default | 256 + 128 × N |
| `/tmp` | RAM tmpfs, `2g`, `noexec` | keep session scratch out of RAM once N is more than a few (below) |

Where the figures come from. The engine itself is small: a fresh idle container measured about
90 MiB and 12 processes (`docker exec olivares cat /sys/fs/cgroup/memory.current
/sys/fs/cgroup/pids.current`), an engine that has been in use sits near 250 MiB (the 0.25 GiB
above), and each live session adds about 0.3 MiB, one thread and four file descriptors
([measured](../../docs/SIZING-AND-CAPACITY.md)). The agent tool is the cost:
on one development host a Claude Code session used about 350 MiB of resident memory, 16
sessions held 529 processes at rest (about 33 each), and 65 turns started at once ran past
a limit of 4096 (at least 63 each). The rules above carry headroom over those figures.
They are one host's numbers and one tool's: measure yours with `docker stats` and the two
cgroup files above, then adjust. OpenCode costs more: on an Ubuntu 26.04 host without swap
(OpenCode 1.19.6) a session peaked at 0.5 GiB (0.64 GiB on another host), plus 0.13 GiB of
the session's own helpers. A first hour with a session in each of OpenCode, Codex and Claude
Code peaked at 0.9 GiB of the container's own memory; the shipped 4 GiB leaves the rest to
the page cache of the tools' program files and data.

For eight Claude Code sessions that may each run a 4 GiB build, with the shipped 2 GiB `/tmp`
that could fill, that is memory 0.25 + 0.4 × 8 + 4 + 2 = 9.45 GiB, so `10G`, and
256 + 128 × 8 = 1280 processes. Put them in a Compose override and add it as a second `-f`
file. Set the process limit as `pids` in the same `limits` block as `memory`. In testing,
Compose refused the service-level `pids_limit` key on this file ("can't set distinct values
on 'pids_limit' and 'deploy.resources.limits.pids'").

```yaml
# docker-compose.sessions.yml
services:
  olivares:
    deploy:
      resources:
        limits:
          memory: 10G
          pids: 1280
```

```sh
docker compose -f deploy/compose/docker-compose.yml -f docker-compose.sessions.yml up --wait --wait-timeout 120
```

### Where `/tmp` lives

Every session gets a private `TMPDIR` in `/tmp`, which the engine removes when the session's
tool exits. Tools also leave task output, compile caches and link temp files there. The
shipped file mounts `/tmp` as a tmpfs of `size=${OLIVARES_TMP_SIZE:-2g}` with `noexec,nosuid,nodev`. A tmpfs
is RAM, so what is written there counts against the memory limit: measured on the
default stack, writing 300 MiB to `/tmp` raised the container's memory by 300 MiB, and writing
2000 MiB killed the container, which restarted and ended every session in it. With many
sessions, do one of these:

1. **Keep the tmpfs and size it.** Set `OLIVARES_TMP_SIZE` in `deploy/compose/.env` (for example
   `OLIVARES_TMP_SIZE=1g`) and add the same amount to the memory limit. Give it a plain size
   such as `512m` or `4g`: `0` removes the cap, and a percentage is a share of the host's RAM.
   A value Docker cannot read, such as `bogus`, stops `up` with an invalid-argument mount error.
2. **Put `/tmp` on disk.** An override drops the tmpfs and mounts a volume. It needs
   Compose >= 2.24.4 for `!reset`:

   ```yaml
   # docker-compose.tmp-on-disk.yml
   services:
     olivares:
       tmpfs: !reset []
       volumes:
         - olivares-tmp:/tmp
   volumes:
     olivares-tmp:
   ```

   ```sh
   docker compose -f deploy/compose/docker-compose.yml -f docker-compose.tmp-on-disk.yml up --wait --wait-timeout 120
   ```

   Measured with the memory limit still at 2 GiB, writing 3000 MiB to a disk `/tmp` finished
   and the engine stayed healthy: those pages are cache the kernel can write out and drop.
   What you give up:

   - A volume is not `noexec`. On the tmpfs, `noexec` is one layer between a session and a
     file it wrote, next to the session's own Landlock and seccomp filters. On disk that layer
     is gone for every session, and what a session builds in `/tmp` can run.
   - It survives a restart. The engine removes a session's directory when its tool exits, but
     not after a crash or a kill, so stale `olivares-session-*` directories (build caches,
     task output) stay on disk until you remove them. Treat the volume as session data: keep it
     out of backups and clear old directories.
   - `OLIVARES_TMP_SIZE` no longer caps it. It uses the Docker data disk, and a runaway
     session can fill that disk.

   For a host directory instead of a volume, create it for the container user and mount it the
   same way: `sudo install -d -o 65532 -g 65532 -m 0700 /srv/olivares-tmp`, then
   `- /srv/olivares-tmp:/tmp`. Give it to this container alone.

## Session confinement on AppArmor hosts

Where Docker uses AppArmor (Debian and Ubuntu, among others), its `docker-default` profile
refuses every mount in the container, and on hosts that mediate `userns_create` (Debian 13,
Ubuntu 24.04 and later) also the user namespace every session needs: there the engine stays
healthy, but starting a session fails before it reaches the project. From Docker 29.5 that
profile allows the user namespace: one person's sessions start, and no session starts when the
server has a second person. Some platforms install an older Docker. A platform that creates the
container from a template cannot load a profile, so do this step on its host yourself. Load the shipped
Docker-default-derived profile **on the Docker daemon host**, then select it before `up`:

```sh
set -e
sudo install -m 0644 deploy/apparmor/olivares-sessions.conf /etc/apparmor.d/olivares-sessions
sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions
export OLIVARES_APPARMOR_PROFILE=olivares-sessions
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

The README install block asks Docker whether it uses AppArmor
(`docker info --format '{{.SecurityOptions}}'`) and takes this step only then. Profile load
errors must be fixed before `up`; a selected but unloaded profile makes Docker refuse to
create the container.
The installed file lets AppArmor load it again at boot. For later `up` commands, keep
the export or set `OLIVARES_APPARMOR_PROFILE=olivares-sessions` in the Compose environment.
If you use a remote Docker context, install/load it on that daemon's host and set the
variable on the client.

The profile retains [Docker's default AppArmor rules](https://github.com/moby/moby/blob/v26.1.5/profiles/apparmor/template.go)
and adds `mount` (the session helper's read-only bind mounts of a folder's Git
hooks and configuration, and the `/proc`, `/dev/shm` and `/dev/pts` of a session's own on a
server of two or more people, each inside the session's own mount namespace), with the profile
and daemon signal peer names fixed for this deployment. It names the AppArmor 3.0 feature set,
so AppArmor 3 and 4 both load it, and neither keeps the engine from creating a session's user
namespace. It also refuses the paths Docker masks
in a container: Compose starts the engine with `systempaths=unconfined`, because the kernel
refuses a session a `/proc` of its own while entries of the container's `/proc` are covered.
`SECURITY.md` lists what was measured with the profile and without it. A host that keeps
`docker-default` refuses every mount: there a session on a server of two or more people is not
started, and the refusal names this profile. On a server of one person, where the host still
allows user namespaces, sessions start with less confinement, and the engine's log,
`olivares doctor` and the console name this profile as the remedy.
A daemon confined under a custom AppArmor profile needs that profile as an additional
`signal (receive)` peer. This permission applies to every process in the engine container;
it does not change the session's own Landlock or seccomp filters. Keep the non-root user,
read-only root, dropped capabilities and `no-new-privileges` enabled.

After uninstalling the stack (`down`), unload the profile with
`sudo apparmor_parser -R /etc/apparmor.d/olivares-sessions`, then remove that file.
Other containers using this profile must be stopped first.

## Session confinement on Docker Desktop

Docker Desktop runs the engine in a Linux VM, so the engine's kernel is Docker's, not the Mac's.
Landlock, user namespaces and AppArmor reach a session only as that kernel offers them, and a Mac has
no host AppArmor to load a profile into: the install blocks look for it and skip that step.

Ask the running engine what it found:

```sh
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares doctor
```

- `session-confinement` `ok`, `landlock (ABI n)`: sessions run confined to their folder, as on Linux.
- `session-confinement` `fail`, `Landlock is disabled at boot…` or `this Linux kernel has no Landlock…`:
  the stack is still healthy (`up --wait` passes) and the console and the API answer. Starting a session
  answers HTTP 502, `this server cannot confine sessions … the session was not started`: a session never
  runs unconfined. A tool's sign-in, status read and probe run with the engine user's rights inside the
  container, and the engine log says so at start (`agent tools: … run UNCONFINED`). The Mac has nothing to
  change: sessions start once a Docker Desktop release enables Landlock in its kernel.

Measured on a Linux host by taking Landlock away from this stack with a seccomp profile that answers its
three calls with `ENOSYS` (a kernel without it), `EOPNOTSUPP` (disabled at boot) or `EPERM` (a Docker
profile that does not allow them): in each case the stack was healthy, `doctor` failed and the session
start was refused. Docker Desktop's own kernel is not measured here.

## Work on a host project folder

The base file has one project mount at `/project`, read-write: the host folder whose
absolute path is in `OLIVARES_PROJECT_DIR`, in `.env` or exported before `up`:

```sh
export OLIVARES_PROJECT_DIR=/home/you/code/my-app
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

In the console, choose **Folder → Another folder…** on the New session form and enter `/project`; the
form offers it again for the next session. A session in `/project` is confined to that
folder like any session folder: Landlock, where the host kernel supports it, keeps the
engine's data out of its reach.

- **Without the variable.** `/project` is the empty `olivares-project` volume, never the
  directory you run Compose from: that is usually this checkout, and `deploy/compose/`
  holds `dr-pass` and `.env`. The container user cannot write to the volume.
- **Use a dedicated project folder.** A session in `/project` can change everything in it,
  including files that later run on your host, such as `.git/hooks`, `.envrc` and shell
  startup files. Never point the variable at your home directory, `/` or this checkout.
- **Check the path.** Give an absolute path: Compose resolves a relative one, such as `.`,
  against `deploy/compose/`, which holds `dr-pass`. Compose 2 can create a missing folder as
  root, and the container cannot write to it.
- **Linux write access.** The container runs as UID 65532. Without write access to the
  folder a session can read it and cannot change it. Grant it on the project folder only,
  never on your home directory:
  `setfacl -R -m u:65532:rwX -m d:u:65532:rwX "$OLIVARES_PROJECT_DIR"`. The grant covers every
  file in the tree, including `.env` files and keys, and 65532 is the usual non-root user
  of minimal images, so other containers share it. Files a session creates belong to
  UID 65532 on the host.
- **macOS (Docker Desktop).** Use a folder under a path Docker Desktop shares: `/Users`, `/Volumes`,
  `/private`, `/tmp` and `/var/folders` by default, others in Settings → Resources → File sharing. A Mac
  has no `setfacl`, and whether UID 65532 may write depends on Docker Desktop's file sharing, so test it
  once, with the folder you will use, before the first session:

  ```sh
  docker run --rm --user 65532:65532 -v "$OLIVARES_PROJECT_DIR:/project" --entrypoint touch \
    "$(docker compose -f deploy/compose/docker-compose.yml config --images)" /project/.olivares-write-test &&
    rm "$OLIVARES_PROJECT_DIR/.olivares-write-test"
  ```

  `Permission denied` means a session in `/project` can read the folder and cannot change it. Do not
  widen the folder's permissions to fix that.
- **SELinux hosts (Fedora, RHEL).** Access from the container may be refused until the
  folder is relabelled for containers. That relabels the whole tree, so it is your decision.
  This path is not measured here.
- **Changing the folder.** `/project` is the registered session folder, so pointing
  `OLIVARES_PROJECT_DIR` elsewhere and running `up` again moves every session folder
  registered at `/project` to the new host folder. The data volume is untouched.

## Reach a model server on the host

A model server on the host (Ollama, LM Studio, vLLM, llama.cpp) is not at `127.0.0.1` for an engine in a
container: that address is the container itself. Docker Desktop names the host `host.docker.internal`,
but the engine takes a plain-http endpoint only at `localhost`, a loopback address or a literal private
IP address, never at another name. Ask Docker for the address behind the name and give the provider that
address (`http://<address>:11434` for Ollama, under **API keys** on **Tools**):

```sh
docker run --rm --add-host host.docker.internal:host-gateway --entrypoint getent \
  "$(docker compose -f deploy/compose/docker-compose.yml config --images)" hosts host.docker.internal
```

Run it again if the connection test starts failing after a Docker Desktop update. On Linux the same
command prints the Docker bridge's address, and the server has to listen on it.

## Postgres (multi-tenant)

```sh
cp deploy/compose/.env.example deploy/compose/.env   # then set the three passwords below
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up --wait --wait-timeout 120
```

The override brings up Postgres and, **on first cluster init only**, runs both canonical
role files through `initdb/10-app-role.sh` to provision **two distinct, deliberately
unequal principals**:

| Role | Attributes | What it is for |
|---|---|---|
| `olivares_app` | `NOSUPERUSER NOBYPASSRLS` | Owns the `olivares` database and serves **all** traffic. FORCE ROW LEVEL SECURITY isolates tenants on it, even as the table owner. Provisioned by `deploy/postgres/01-app-role.sql`. Its append-only protections are unchanged. |
| `olivares_admin` | `NOSUPERUSER BYPASSRLS`, **read-only** | The cross-tenant System read pool behind `--admin-dsn`. Holds exactly `CONNECT`, schema `USAGE` and `SELECT` on the app role's current and future tables, with no write privilege on any engine relation, no `CREATE`, no sequences. (PostgreSQL's `PUBLIC` default also leaves it `TEMP` on the database, as it does for the product's own provisioner; that creates temporary objects in its own session and cannot touch the estate.) Provisioned by `deploy/postgres/02-admin-role.sql`. |

so the FORCE-RLS tenant backstop holds (`docs/SECURITY-HARDENING.md`; the engine refuses
to start against a superuser/BYPASSRLS **application** role), while the authoritative
cross-tenant reads still have a pool that can actually perform them.

### The administrative read role is REQUIRED on Postgres, not optional

`POST /v1/setup` resolves the first organization through an authoritative cross-tenant
read (`Store.System` → `SystemScope.ListOrgs`). Under FORCE RLS the `NOBYPASSRLS`
application role is filtered to the bound tenant, so that read is **refused** rather than
reported as an empty estate. A Postgres stack with only `olivares_app` therefore answers:

* `POST /v1/setup` → `501 cross_tenant_admin_pool_not_configured`
* `GET /readyz` → `503 {"status":"setup_blocked","setup_required":true,"code":"cross_tenant_admin_pool_not_configured"}`, with the remedy in the body

The `olivares` container also reports **unhealthy**, because the healthcheck consumes
`/readyz`. That is the intended refusal: the install genuinely cannot be set up. It is
not something to work around by relaxing the probe or by passing
`--allow-privileged-db-role`. The same read also backs the org list, multi-tenant
checkpoint coverage and DR backup, so the pool keeps earning its place after first boot.

`02-admin-role.sql` refuses rather than report a read-only pool that is not one: before it
grants anything it checks whether `olivares_admin` can reach write authority on schema
`public` (a table or column privilege, ownership of a relation, or membership of
`pg_write_all_data`), counting grants made to it, to `PUBLIC`, or to any role it can
`SET ROLE` into. Sequences, functions, other schemas and other databases are outside that
check, and it is a bootstrap rather than a monitor: it says nothing about a privilege
granted after it runs.

An **already-configured** installation stays usable without the pool for work that
invokes no cross-tenant ceremony; the refusals above are about reaching, and completing,
first setup.

### Passwords

Three principals, three **different** passwords, none of them reused:

| `.env` variable | Principal |
|---|---|
| `POSTGRES_SUPERUSER_PASSWORD` | the Postgres superuser, used once at cluster init |
| `OLIVARES_DB_PASSWORD` | `olivares_app` (the engine's traffic role) |
| `OLIVARES_ADMIN_PASSWORD` | `olivares_admin` (the cross-tenant read role) |

Each is referenced as `${VAR:?…}`, so a missing one fails the `docker compose`
invocation **by name** instead of starting a half-configured stack. Nothing is
defaulted, and no credential is written into the repository.

Set all three password variables after copying `.env.example`. Compose refuses to
start when a required value is empty and identifies the missing variable.

> ⛔ **URI-safe passwords only: a real restriction of this demo, not advice.** Both
> DSNs are built by interpolating the password into a
> `postgres://user:password@host/db` URI in the override, so a password containing
> `@ : / ? # [ ] %` or a space is parsed as URI structure and the engine either fails to
> connect or connects somewhere unintended. Use `A-Z a-z 0-9 . _ ~ -` only, e.g.
> `openssl rand -base64 33 | tr -d '=+/'`. This is **not** arbitrary-password support.
> A deployment that needs the full character set uses the Helm chart, which passes a
> DSN Secret instead of interpolating a URI.

### Adding the administrative read role to an existing volume

`docker-entrypoint-initdb.d` runs **only when the data directory is empty**. If this
stack was first started before `olivares_admin` existed, the retained `pg-data` volume
has the app role and your data but no administrative role, and **editing the initdb hook
or the SQL changes nothing there**. Provision it explicitly instead: two commands, no
data loss, no volume deletion:

```sh
# 1 · RECREATE THE POSTGRES SERVICE FIRST. A container's bind mounts and environment are
#     fixed when it is created, so the one holding your old volume has neither
#     /sql/02-admin-role.sql nor OLIVARES_ADMIN_PASSWORD — both arrived with this release.
#     The pg-data volume is RETAINED and initdb does NOT re-run, which is exactly why
#     step 2 is still needed.
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d postgres

# 2 · apply the shipped file, as the superuser. The SQL stays mounted for the container's
#     whole lifetime, not only during initdb, so this is the exact file initdb would have
#     run. Use the LITERAL user and database: POSTGRES_USER/POSTGRES_DB are derived by the
#     image's entrypoint inside PID 1 and an `exec` process does not inherit them, so
#     `-U "$POSTGRES_USER"` expands to `-U ""`, which libpq treats as unset and falls back
#     to the OS user — a confusing `FATAL: role "root" does not exist`.
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml \
  exec postgres sh -c 'psql -v ON_ERROR_STOP=1 -U postgres -d postgres \
    -v admin_password="$OLIVARES_ADMIN_PASSWORD" -f /sql/02-admin-role.sql'

# 3 · recreate the engine so it opens the second pool (its command line gained
#     --admin-dsn). The data volume is reused; no migration is triggered by this.
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d olivares
```

> **Where that password is, and is not, visible.** `$OLIVARES_ADMIN_PASSWORD` is expanded by
> the shell **inside** the container, so it stays out of your own shell history. The outer
> command carries the name, not the value. It does **not** stay out of the process list:
> `-v admin_password=…` puts the value in the `psql` process's argv, readable through
> `/proc` by anything in that container's PID namespace for as long as the command runs.
> That is inherent to `psql -v`. If your threat model does not accept it, provision with
> the binary instead: `olivares db init --admin-role olivares_admin --admin-password-file
> …` reads the credential from a **file** and never places it in an argument
> (`../postgres/README.md`).

`02-admin-role.sql` is safe to apply to a populated database: it creates the role only
if absent, **never runs `DROP ROLE` or `ALTER ROLE`**, grants `SELECT` on the tables that
already exist as well as on future ones, and **refuses out loud** if a role of that name
already exists with the wrong posture rather than silently changing an existing
principal's authority. Re-running it does not rotate an existing password, so if the role
already existed, the value in `.env` must be the one it already has; the file verifies the
role's privileges, not that the credential you supplied authenticates, and a mismatch
surfaces later as the engine failing to open the admin pool at boot. It also
refuses if `olivares_app` is missing, if the database is missing, or if either role is a
member of the other. Membership would let the application role `SET ROLE` into
`BYPASSRLS` and make the tenant backstop inert.

If you would rather let the binary do it, `olivares db init --admin-role olivares_admin
--admin-password-file …` provisions the same role and grants, and verifies them by
reconnecting (`../postgres/README.md`).

> `sslmode=disable` in the override is for the in-network compose demo only.
> Production uses TLS + `sslmode=verify-full`. Prefer the Helm chart with a DSN
> Secret for that, and a managed/your-own Postgres.

## Operate Claude Code (co-deployment)

The standard stack runs governed Claude Code sessions: the engine installs the agent tools
into its data volume and signs them in through the product, so the server launches,
governs and tears down Claude Code sessions with no second image and no override file:

HTTPS and gRPC publish on every host interface (`0.0.0.0`) by default. Restrict them
to this host for the local walkthrough:

```sh
export OLIVARES_BIND=127.0.0.1
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

Then install and sign in to Claude Code from **AI tools** in the console, or with
`olivares tool install claude` and `olivares tool login claude`. The posture is the base
stack's (non-root 65532, read-only root, cap-drop); the command above restricts the published
ports to loopback. Full walkthrough + the other
three topologies:
`../../docs-site/src/content/docs/how-to/run-claude-code-with-olivares.md`.

## Supply chain

Pin the image by **digest** for a verifiable deploy. Set `OLIVARES_IMAGE` in
`.env` to `docker.io/olivaresai/olivares@sha256:<digest>` (the official registry;
the `ghcr.io/olivaresai/olivares` fallback carries identical content under the same
digest) and verify it first:

```sh
cosign verify docker.io/olivaresai/olivares@sha256:<digest> \
  --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

The same `cosign verify` works verbatim against `ghcr.io/olivaresai/olivares@sha256:…`.
The mirror is a `cosign copy` by digest, so the signatures and attestations travel
with the image. Docker Hub applies a **rate limit to anonymous pulls**; ghcr.io does
not rate-limit anonymous pulls of public images, which is what the fallback is for
(authenticate with `docker login` on Docker Hub, or point `OLIVARES_IMAGE` at the
ghcr.io coordinate, if a CI node or a large fleet hits the ceiling).

### The installation's trust

Security, Supply chain verifies each component the server runs against the signed evidence its image
carries under `/usr/share/olivares/evidence/v1/`, once the installation's trust is in place: the signed
release receipt (`installed-release.json` and `installed-release.sig`) and the pin selected for this
installation (`installed-release.pin.json`). They live in the `olivares-trust` volume, which the base file
mounts at `/etc/olivares/trust`. The engine only reads it; until it holds a trust, every component reads
as not verifiable.

`olivares release install-trust` places them there, once, as root in a one-off container of the service.
It checks the receipt and the pin under the update key the image's engine embeds and changes nothing
when they do not match. With the three files in `./transaction/`, readable by everyone:

```sh
docker compose -f deploy/compose/docker-compose.yml run --rm -T --no-deps --user 0:0 \
  -v "$PWD/transaction:/run/olivares-transaction:ro,z" \
  olivares release install-trust --receipt /run/olivares-transaction/installed-release.json \
  --signature /run/olivares-transaction/installed-release.sig --pin /run/olivares-transaction/installed-release.pin.json
```

The running server reads the new trust at its next supply-chain read, without a restart. A plain
`docker run` mounts the same volume with `-v olivares-trust:/etc/olivares/trust`. `docker compose down
--volumes` removes it with the others.

Kubernetes deployment packages are supplied through Olivares AI Business; offline installation requires Olivares AI Enterprise. See `../../docs/RELEASE-VERIFICATION.md`.

## Upgrades, rollback & reconfiguration

To move to a new version, use that release's Compose files or set `OLIVARES_IMAGE`
to the new (verified) digest. Remove an old `OLIVARES_IMAGE=…:latest` override from
your environment or `.env` to use the release default. Keep the same Compose
overrides used for installation so the engine keeps its database configuration.
For the base SQLite installation, pull before recreating:

```sh
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares version
```

For PostgreSQL, include its override in each command:

```sh
docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/docker-compose.postgres.yml pull
docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/docker-compose.postgres.yml up --wait --wait-timeout 120
docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/docker-compose.postgres.yml exec olivares olivares version
```

The last command reports the running binary's version. The data volume is reused and schema migrations apply on
boot. Schema changes use the online expand-contract model, so **rollback is redeploying
the previous digest**, not reversing the database (the one exception, rolling back across
a destructive `contract` migration, and how to check for it with `olivares migrate
status`, plus the table of which config changes need a restart, are in the
[Upgrade & rollback runbook](../../docs/UPGRADE-AND-ROLLBACK.md)). Back up first
(below).

## Disaster recovery (backup/restore)

Scheduled, ledger-continuity-safe DR bundles: store snapshot + signing
keys encrypted under your KEK + a manifest of the per-tenant chain tips:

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

Wrap that in host cron for a scheduled RPO, prune old bundles on the host
(`find <backups> -name '*.drbundle' -mtime +14 -delete`), and **mirror the
`olivares-backups` volume OFFSITE** (a same-host backup is not DR). Restore + verify
with `olivares dr restore --in <bundle> --data-dir <dir> --passphrase-file /path/to/private-passphrase`.
The full procedure (RPO/RTO, key custody, DR drill) is `../../docs/DR-RUNBOOK.md`.

The backup service runs as the image's non-root user (65532). The image seeds `/backups`
for that user with mode 0700, so a **fresh** `olivares-backups` volume is writable, exactly
as the data volume is. A volume that already exists is not changed by a new image: check
its ownership before relying on scheduled backups, and change it only as a deliberate
operator step. Nothing in the image or in Compose chowns, empties or deletes it.

## Release first-hour qualification

See the [release verification contract](../../docs/RELEASE-VERIFICATION.md#container-first-hour-qualification)
for the required pre-tag replay of this Quickstart on the candidate container.
