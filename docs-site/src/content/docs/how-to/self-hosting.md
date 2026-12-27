---
title: Self-host Olivares AI
description: >-
  Run Olivares AI yourself (single binary, Docker Compose, or Kubernetes) with
  secure defaults: no default credentials, a one-time setup token, TLS on, and no
  mandatory telemetry.
---

> Olivares AI Business deployment packages are supplied through the Olivares AI Business channel; their publication is unverified here. Verify the chart package and its publisher using the channel instructions before using the local chart below. The flat manifest example uses an Olivares AI Business-supplied file named `business-install.yaml`. Air-gapped installation requires Olivares AI Enterprise.


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Air-gapped installation requires Olivares AI Enterprise.

Olivares AI <!-- release -->`1.0.6`<!-- /release --> release artifacts are signed with cosign / Sigstore and ship with SBOM and SLSA provenance attestations. Verify every downloaded artifact before running it.

Olivares AI is **self-host-first**. The whole product is one static binary with the
web UI embedded, so the simplest deployment is a single file; Compose and Kubernetes
paths exist for multi-node and production. Every path has the same secure defaults: no
default credentials, a one-time setup token and TLS on.

There is no mandatory telemetry. Olivares AI Community never calls Olivares AI. Olivares AI Engineer and Olivares AI Business bought online call `licenses.olivares.ai` to activate the license and to renew its 72-hour lease. An Olivares AI Enterprise contract can include a license that the server verifies on its own, without that call. Everything else that leaves your network is something you set up or run: calls to your model APIs, SIEM and webhook outputs, an external embedding provider, `olivares upgrade`.

This guide is the deployment **decision page**: the options and their secure
defaults at a glance. For the step-by-step install of each scenario, the
getting-started tutorials walk every path end to end:
[single node (systemd)](/tutorials/getting-started/single-node/) ·
[Docker Compose](/tutorials/getting-started/docker-compose/) ·
[Kubernetes/Helm](/tutorials/getting-started/kubernetes/) ·
[air-gapped](/tutorials/getting-started/air-gapped/). To verify the artifacts
cryptographically first, see [Verify what you downloaded](/how-to/verify-a-release/);
for disconnected sites, see
[Install in an air-gapped environment](/how-to/air-gap-install/).

**NATS event delivery:** The Core NATS bridge and NATS JetStream require Olivares AI Business Identity & Scale. Olivares AI Community uses in-process delivery.

## Secure defaults (all paths)

| Default | Behavior |
|---|---|
| **Credentials** | none. First boot prints a **one-time, single-use setup token** (`olst_…`); you create the first admin with it. |
| **TLS** | on by default. `--insecure` (plaintext) is for localhost development only. |
| **Bind** | **every interface** (`:8443`, `:8444`) by default: this is a server. Pass `--listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444` to restrict it to this host. |
| **License** | In the open (AGPL) binary: validated **offline** (Ed25519), attestation only: it never gates or degrades the open product, and that does not change. Olivares AI Business includes Regulated Operations, AI Runtime Security, Compliance Packs, and Identity & Scale in one subscription. Customers can enable or disable each family. Olivares AI Engineer and Olivares AI Business use the same licensed binary. The remaining commercial code is private. |
| **Telemetry-home** | off. With Olivares AI Engineer or Olivares AI Business bought online, the server renews its license with `licenses.olivares.ai` within about a minute of each start. |

## Package repository (recommended)

On a Linux server, install Olivares AI from the signed package repository (`https://packages.olivares.ai`,
OpenPGP fingerprint `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`). See
[Install from a package](/how-to/install-from-packages/) for Alpine, direct package downloads, and
firewall rules.

```sh
# AlmaLinux / RHEL / Rocky Linux / Fedora (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Run in a POSIX shell (`bash`, `sh`, or `zsh`; not `fish`).

## Option 1: single binary

Build the one static artifact (pure-Go SQLite store, so no C toolchain) and run it:

```bash
task build                      # compiles ./bin/olivares with the web embedded
./bin/olivares serve \
  --listen 127.0.0.1:8443 \
  --grpc-listen 127.0.0.1:8444 \
  --data-dir /var/lib/olivares
```

On first boot the engine prints the setup banner:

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

Create the first administrator, then log in:

```bash
curl --cacert /var/lib/olivares/tls.crt -fsS -X POST https://localhost:8443/v1/setup \
  -H 'Content-Type: application/json' \
  -d '{"token":"<olst_ token>","email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'

curl --cacert /var/lib/olivares/tls.crt -fsS -X POST https://localhost:8443/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'
```

The data directory holds the SQLite database, the audit signing key and the TLS
material: back it up and protect it.

### Use the company's certificate

A browser trusts the server after a person installs the server's own authority from `https://<name>:8443/trust`, or at once when the server serves the company's own certificate. To serve the company's certificate:

1. Save the server address in **Settings › Server address**. The certificate must name it.
2. In **Certificate**, paste or choose the certificate chain (the server's certificate first, then the intermediate certificates, PEM), and choose the file of its private key (PEM, without a passphrase). The page never shows the key: it names the file, its size and the key's algorithm, such as «RSA key, 2048 bits». A file that holds the chain and the key together goes in the chain field, and the page takes the key out of it.
3. Select **Upload and use**. The running server serves the certificate at once. It does not restart.

From a terminal, `olivares certificate upload --cert chain.pem --key server-key.pem` does the same, and `olivares certificate show` shows the certificate in use.

A change needs the administrative step-up (totp or passkey), and the audit ledger records it. The server refuses a key that does not match the certificate, a key weaker than RSA 2048 or ECDSA P-256, a certificate that is expired or that does not name the server's address, and a chain that does not reach an authority. A refused upload changes nothing. Convert a `.pfx` or `.p12` file to PEM first: `openssl pkcs12 -in company.pfx -nokeys -out chain.pem` and `openssl pkcs12 -in company.pfx -nocerts -nodes -out server-key.pem`.

The server writes the key where it keeps its own TLS key: `tls.key` in the data directory, readable only by the server's account. No route returns it. While the company's certificate is in use, the server keeps its own pair as `tls.crt.local` and `tls.key.local`. **Use the server's own authority** (or `olivares certificate revert --yes`) brings that pair back. Each certificate that an upload replaces or a revert removes is kept as `tls.crt.operator-<UTC>` and `tls.key.operator-<UTC>`. The server keeps the three newest of these pairs and deletes older ones. Delete them by hand when you do not need them.

### Custom data directory (`layout: custom`)

The default native layout is `/var/lib/olivares`. The signed service adapter
(`install.sh --data-dir`, `scripts/install-service.sh`) admits a **custom**
data directory by **shape**, not by allowlist. The ownership manifest records
`"layout": "custom"` (`INSTALL.md`).

SDD 04 §6: every configurable field declares owner, schema, accepted sources
and validator. Here the adapter owns the dedicated directory; the operator
owns the parent. These are the adapter's own refusal strings
(`scripts/install-service.sh`):

| Condition | What the adapter prints and exits 1 |
|---|---|
| Path is not `/*/*` (a top-level directory) | `custom data directory must be a dedicated directory at least two levels deep (for example /srv/olivares), not a top-level directory: $data_dir` |
| The data directory would contain the binary, config or unit | `custom data directory $data_dir must not contain the installed path $path` |
| Any path component is a symbolic link | `path component is a symbolic link ($prefix -> …); pass the resolved path instead of provisioning through a link: $1` |
| Parent of a new custom directory does not exist | `parent of the custom data directory does not exist; create it with the intended owner first: $(dirname -- "$data_target")` |
| Existing system directory mode is not 0700 or 0750 | `existing system data directory mode is $data_mode; require 0700 or 0750` |
| Path is under `/dev`, `/proc` or `/sys` | `data directory $data_dir is under an API file system (/dev, /proc, /sys): choose a real directory` |

`install-agentops.sh` uses the same two-level rule for `OLIVARES_DATA_DIR`:
`OLIVARES_DATA_DIR must name a dedicated directory at least two levels deep
(for example /srv/olivares), not a top-level directory`. It honors
`OLIVARES_DATA_DIR` and an explicitly selected `OLIVARES_WORKSPACE_DIR`.

The unit renders the directory as `ReadWritePaths=<data-dir>`. It sets
`ProtectHome=false` and `PrivateTmp=false`, so a directory under `/home`,
`/root`, `/run/user`, `/tmp` or `/var/tmp` needs no extra mount. The installer
warns that `/tmp` and `/var/tmp` may be cleared on boot or on a timer.

`olivares uninstall` admits that custom directory only when the unit at its
indexed path executes the engine with it, or when a preserve already left an
uninstall witness beside the service config. Diagnose the recorded AgentOps
layout with `olivares doctor`: see
[Troubleshooting](/how-to/troubleshooting/#agentops-layout-check).

For package installs the default remains `/var/lib/olivares`. See
[Install from a package](/how-to/install-from-packages/). On macOS see
[Install with Homebrew](/how-to/install-from-homebrew/).

## Option 2: Docker Compose (single node, SQLite)

The repository ships a Compose stack:

```bash
grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up -d

# Read the one-time first-boot setup token from the logs:
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

# Then open https://localhost:8443 (self-signed TLS by default)
```

The `printf` line records the address people open from other machines in `deploy/compose/.env`, once: this host's full name from `hostname -f`. Inside the container the server sees only the container's own name, so its certificate, the address it prints and its passkeys follow `OLIVARES_PUBLIC_URL`. If people reach the server by another name, edit that line in `deploy/compose/.env` before `up`.

For a multi-tenant Postgres backend, set the passwords and layer the Postgres
override:

```bash
cp deploy/compose/.env.example deploy/compose/.env     # set the two passwords
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d
```

:::note[Which host interfaces the ports listen on]
The container's default command binds `0.0.0.0` *inside the container*; the host-side
port mapping decides exposure. The Compose stack publishes ports 8443 and 8444 on every
host interface by default: set `OLIVARES_BIND=127.0.0.1` in `deploy/compose/.env` to keep
them on the host itself. To run one container without Compose, follow the hardened
`docker run` recipe in [Deploy with Docker](/how-to/docker-deployment/). If a reverse proxy
in a container terminates TLS, use `docker-compose.proxy.yml`, which publishes no port:
[The proxy runs in a container](/how-to/docker-deployment/#the-proxy-runs-in-a-container).
:::

## Option 3: Kubernetes (Helm)

Olivares AI Business deployment packages are supplied through the Olivares AI Business channel; their publication is unverified here. Verify the chart package and its publisher using the channel instructions before using the local chart below. The flat manifest example uses an Olivares AI Business-supplied file named `business-install.yaml`. Air-gapped installation requires Olivares AI Enterprise.

```bash
# Set these inputs from the authenticated Business channel after verification.
helm upgrade --install olivares "$BUSINESS_CHART_PACKAGE" \
  --set image.repository="$BUSINESS_IMAGE_REPOSITORY" \
  --set image.digest="$BUSINESS_IMAGE_DIGEST"
```

## Choosing a topology

| Topology | When | Store | Event bus |
|---|---|---|---|
| **Single binary** | single node, lab, small estate, air-gap | SQLite (embedded) | in-process |
| **Distributed** | multi-host, scale, multi-tenant | Postgres + RLS | in-process + **NATS bridge** (`OLIVARES_BUS_CONFIG`; cross-node delivery is at-most-once) |
| **Air-gapped** | no egress allowed | SQLite or Postgres | in-process (NATS bridge optional inside the perimeter) |

The **data-plane (collectors) always runs on your infrastructure**: the server
is the only thing you choose where to host. The
[architecture overview](/explanation/architecture/overview/) explains the trade-offs.

## Connect real sources

A fresh install has an empty estate. Wire real sources (Postgres pgAudit,
CloudTrail, OpenTelemetry from agents, eBPF) so the access map populates: see
[connect a source](/how-to/connect-a-source/) and
[connect Claude Code](/how-to/connect-claude-code/). For the configuration surface,
see the [configuration reference](/reference/configuration/).
