---
title: "Configure custom CA bundles and corporate outbound TLS proxies"
description: >-
  Enterprise playbook for trusting private corporate root CAs in Linux,
  systemd, and container deployments, configuring outbound HTTPS_PROXY and
  NO_PROXY rules, and maintaining strict TLS verification across connectors,
  providers, and isolated sessions.
---

## Executive summary

Use this playbook to run Olivares AI behind a corporate outbound HTTPS proxy or against internal services signed by a private enterprise Certificate Authority (CA) without disabling TLS verification. Installing your corporate root CA into the Linux host trust store (or pointing `SSL_CERT_FILE` to a combined root bundle) propagates trust across the Olivares AI engine, model providers, connectors, OIDC federation, and isolated agent sessions, while `HTTPS_PROXY` and `NO_PROXY` route outbound traffic through your corporate proxy without breaking local control traffic.

## Architecture: how Olivares AI resolves CA roots and outbound proxies

Olivares AI verifies TLS certificates by default on every outbound connection and never enables `InsecureSkipVerify` unless an operator explicitly opts in on a specific executor or development CLI flag.

| Component | Trust store resolution | Outbound proxy behavior |
|---|---|---|
| **Olivares AI engine** (connectors, model providers, webhooks) | Go `crypto/x509` Linux system roots (`/etc/ssl/certs/ca-certificates.crt`, `/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem`, `/etc/ssl/cert.pem`, etc.) or `SSL_CERT_FILE` / `SSL_CERT_DIR`. | Honors `HTTPS_PROXY`, `HTTP_PROXY`, and `NO_PROXY` (upper or lowercase) via Go's `http.ProxyFromEnvironment`. |
| **OIDC / Federation** (Olivares AI Business) | Reads host trust files and directories (or `SSL_CERT_FILE` / `SSL_CERT_DIR`) and tracks file size and modification timestamps so updated host roots take effect. | Honors standard proxy environment variables. |
| **Isolated agent sessions** (per-session egress proxy) | Reads `SSL_CERT_FILE` (or the first Linux system trust bundle), appends the ephemeral per-run session proxy CA, and writes a mode-`0600` trust bundle exported to the child via `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE`, and `GIT_SSL_CAINFO`. | Sessions run in an isolated network namespace behind the engine's session proxy, which blocks loopback, host addresses, container bridges, and `169.254.169.254`. |
| **ACME DNS-01 helper** | Inherits `SSL_CERT_FILE` and `SSL_CERT_DIR` from the engine environment. | Inherits `HTTPS_PROXY`, `HTTP_PROXY`, and `NO_PROXY` from the engine environment. |
| **CLI (`olivares`)** | Uses system trust store, `--ca-cert <path>`, or leaf SPKI pinning (`--pin-sha256`). | Honors `HTTPS_PROXY` / `NO_PROXY`. |
| **Deployment executors** (Kubernetes, Nomad, Docker remote; Olivares AI Business) | Uses system roots or explicit `ca_file` / `remote_ca_file` / `status_ca_file` PEM paths in executor configuration. | Honors environment proxy variables unless bypassed by `NO_PROXY`. |

## Prerequisites

Before starting, prepare:

1. **PEM-encoded corporate CA certificate(s)** (`.crt` or `.pem` containing `-----BEGIN CERTIFICATE-----` blocks - root CA and any required intermediates, never private keys).
2. **Corporate proxy URL** (for example `http://proxy.corp.example:3128`) and the exact list of internal hostnames, domains, and CIDRs that must bypass the proxy.
3. **Host administrative privileges** (`sudo`) to update system CA stores and edit `/etc/olivares/olivares.env` (for packaged systemd/OpenRC installs) or container volume mounts (for Docker/Compose).

## Step 1: Install your corporate root CA in the Linux host trust store

Updating the OS trust store is the cleanest approach because it preserves public CAs alongside your private enterprise CA and is automatically inherited by the engine, federation, and session egress proxies.

### Debian and Ubuntu

```bash
sudo cp corp-root-ca.pem /usr/local/share/ca-certificates/corp-root-ca.crt
sudo chmod 0644 /usr/local/share/ca-certificates/corp-root-ca.crt
sudo update-ca-certificates
```

This rebuilds `/etc/ssl/certs/ca-certificates.crt`.

### RHEL, Rocky Linux, AlmaLinux, and Fedora

```bash
sudo cp corp-root-ca.pem /etc/pki/ca-trust/source/anchors/corp-root-ca.crt
sudo chmod 0644 /etc/pki/ca-trust/source/anchors/corp-root-ca.crt
sudo update-ca-trust extract
```

This rebuilds `/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem` (and `/etc/pki/tls/certs/ca-bundle.crt`).

### Alpine Linux (OpenRC)

```bash
sudo cp corp-root-ca.pem /usr/local/share/ca-certificates/corp-root-ca.crt
sudo update-ca-certificates
```

This updates `/etc/ssl/cert.pem`.

## Step 2: Configure `SSL_CERT_FILE` and outbound proxies for systemd or OpenRC

Packaged installations read operator environment overrides from `/etc/olivares/olivares.env` (mode `root:olivares`, preserved across upgrades).

:::caution[`SSL_CERT_FILE` replaces the default system CA bundle]
Setting `SSL_CERT_FILE` tells Go's `crypto/x509` and the session egress proxy to read **only** that file instead of the OS CA bundle. If your engine contacts both internal hosts (signed by your corporate CA) and public endpoints (such as `api.anthropic.com` or `api.github.com`) without a TLS-intercepting proxy re-signing public traffic, concatenate the OS bundle and your corporate CA into one combined PEM file first.
:::

### Build a combined CA bundle (when using `SSL_CERT_FILE`)

```bash
# Example on Debian/Ubuntu (use /etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem on RHEL-family)
sudo install -d -m 0755 /etc/olivares/certs
sudo sh -c 'cat /etc/ssl/certs/ca-certificates.crt /usr/local/share/ca-certificates/corp-root-ca.crt > /etc/olivares/certs/ca-bundle.pem'
sudo chmod 0644 /etc/olivares/certs/ca-bundle.pem
```

### Add proxy and trust variables to `/etc/olivares/olivares.env`

Edit `/etc/olivares/olivares.env` and set your corporate proxy and `NO_PROXY` exclusions:

```dotenv
# Optional: set only if you use a custom combined bundle instead of the OS trust store
SSL_CERT_FILE=/etc/olivares/certs/ca-bundle.pem

# Outbound corporate proxy
HTTPS_PROXY=http://proxy.corp.example:3128
HTTP_PROXY=http://proxy.corp.example:3128
https_proxy=http://proxy.corp.example:3128
http_proxy=http://proxy.corp.example:3128

# Always exclude loopback and internal infrastructure that must not traverse the proxy
NO_PROXY=localhost,127.0.0.1,::1,.corp.example,10.0.0.0/8
no_proxy=localhost,127.0.0.1,::1,.corp.example,10.0.0.0/8
```

Restart the service to apply environment changes:

```bash
sudo systemctl restart olivares
sudo systemctl status olivares --no-pager
```

## Step 3: Configure custom CA bundles and proxies in container deployments

In Docker or Docker Compose deployments, mount your combined CA bundle read-only into the container and pass `SSL_CERT_FILE`, `HTTPS_PROXY`, and `NO_PROXY` via environment variables:

```yaml
services:
  olivares:
    environment:
      SSL_CERT_FILE: /etc/olivares/certs/ca-bundle.pem
      HTTPS_PROXY: http://proxy.corp.example:3128
      HTTP_PROXY: http://proxy.corp.example:3128
      NO_PROXY: localhost,127.0.0.1,::1,.corp.example,postgres
    volumes:
      - /etc/olivares/certs/ca-bundle.pem:/etc/olivares/certs/ca-bundle.pem:ro
```

If you run native sessions inside a container, keep the container's `/dev/net/tun` device mapping as documented in [Deploy with Docker](/how-to/docker-deployment/) and [Network destinations per tool](/reference/network-destinations/) so the per-session egress proxy can enforce namespace isolation while inheriting your mounted `SSL_CERT_FILE`.

## Step 4: Configure CLI clients, collectors, and incoming engine TLS

- **CLI to engine trust**: Pass `--ca-cert /path/to/corp-root-ca.pem` (or pin the leaf certificate with `--pin-sha256 <hash>`) when signing in with `olivares login`. Avoid `--insecure` outside local development.
- **Serving your corporate certificate on the console**: Upload your server chain and private key with `olivares certificate upload --cert chain.pem --key server-key.pem`, or pin them in `/etc/olivares/olivares.env` via `OLIVARES_EXTRA_ARGS=--tls-cert=/etc/olivares/tls.crt --tls-key=/etc/olivares/tls.key`. See [Change the port and the certificate](/how-to/change-port-and-certificate/).
- **Collector mutual TLS (Olivares AI Business)**: Pass `--grpc-client-ca /path/to/collector-ca.pem` on the core so edge collectors authenticate with client certificates signed by your enterprise CA.

## Step 5: Verify trust chain and outbound connectivity

Verify both the PEM bundle and live TLS handshakes through the proxy before opening the server to users:

```bash
# 1. Confirm the corporate CA is valid PEM and inspect subject/expiry
openssl x509 -in /usr/local/share/ca-certificates/corp-root-ca.crt -noout -subject -issuer -dates

# 2. Verify an outbound HTTPS call through the corporate proxy using the exact bundle
SSL_CERT_FILE=/etc/olivares/certs/ca-bundle.pem \
HTTPS_PROXY=http://proxy.corp.example:3128 \
curl --cacert /etc/olivares/certs/ca-bundle.pem -I https://api.github.com

# 3. Verify engine health and diagnostics
olivares readyz
olivares doctor

# 4. Inspect service logs for TLS or proxy errors
sudo journalctl -u olivares -n 100 --no-pager
```

## Troubleshooting

| Symptom | Likely cause | Resolution |
|---|---|---|
| `x509: certificate signed by unknown authority` for internal forge or IdP | Corporate root or intermediate CA missing from host trust store or `SSL_CERT_FILE` | Add the full CA chain (root + intermediates) to the OS trust store and run `update-ca-certificates` / `update-ca-trust extract`, then restart `olivares`. |
| Internal hosts succeed, but public model providers fail with `unknown authority` | `SSL_CERT_FILE` points only to the private corporate CA, replacing public roots | Concatenate the OS CA bundle with your corporate CA into one file, or remove `SSL_CERT_FILE` and rely on the updated OS trust store. |
| `git` inside an agent session fails TLS verification while `node` or `curl` succeeds | Custom CA installed only in `NODE_EXTRA_CA_CERTS` rather than host trust store / `SSL_CERT_FILE` | Install the CA in the OS trust store or engine `SSL_CERT_FILE` so the session egress proxy automatically exports `GIT_SSL_CAINFO` alongside `SSL_CERT_FILE` and `CURL_CA_BUNDLE`. |
| Local health checks, Postgres, or loopback calls time out or return `502`/`403` | Missing `NO_PROXY` entries caused loopback or internal services to route through the corporate proxy | Add `localhost,127.0.0.1,::1` and internal service hostnames/CIDRs to both `NO_PROXY` and `no_proxy`. |
| Proxy authentication fails or leaks credentials in logs | Special characters unencoded or proxy URL echoed in shell scripts | Keep proxy credentials in `/etc/olivares/olivares.env` (`0640 root:olivares`), URL-encode reserved characters, and prefer IP-allowlisted or Kerberos/mTLS egress proxies where possible. |
| OIDC login fails after rotating the corporate IdP CA | Old CA removed before new CA propagated to the host trust store | Append the new CA alongside the old CA during rotation, run `update-ca-certificates` / `update-ca-trust extract`, verify logins, and remove the retired CA after cutover. |

## Security and governance notes

- **Protection against trust-store hijacking**: Olivares AI blocks untrusted workspace project configs from overriding `SSL_CERT_FILE` or `NODE_EXTRA_CA_CERTS`, and the MCP gateway (Olivares AI Engineer) strips user-supplied `SSL_CERT_FILE`, `SSL_CERT_DIR`, `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE`, `AWS_CA_BUNDLE`, and proxy variables when launching managed MCP servers.
- **Never disable TLS verification in production**: Avoid `--insecure` on the CLI and `insecure_skip_verify` on deployment executors; fixing the CA bundle preserves certificate validation and prevents man-in-the-middle attacks.
- **Protect `/etc/olivares/olivares.env`**: Keep permissions restricted (`root:olivares`, mode `0640`), especially if `HTTPS_PROXY` embeds proxy credentials.

## FAQ

### Do I need to configure `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE`, and `GIT_SSL_CAINFO` separately for agent sessions?
No. When the corporate CA is installed in the host Linux trust store (or configured in the engine's `SSL_CERT_FILE`), Olivares AI's per-session egress proxy merges the host trust bundle with the ephemeral session proxy CA and exports `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE`, and `GIT_SSL_CAINFO` automatically to each session.

### Should I set both uppercase (`HTTPS_PROXY`, `NO_PROXY`) and lowercase (`https_proxy`, `no_proxy`) variables?
Yes. Go's `net/http` checks uppercase first and falls back to lowercase, while some child utilities and libraries check lowercase first. Setting both consistently prevents split routing behavior.

### Does setting `HTTPS_PROXY` on the engine bypass Olivares AI's session network isolation?
No. Native agent sessions remain confined inside their own network namespace with a socket filter behind the per-session egress proxy, which still blocks access to the server's loopback, host addresses, container networks, and link-local cloud metadata (`169.254.169.254`).

### How do I verify which destinations my firewall and corporate proxy must allow for each coding tool?
Review [Network destinations per tool](/reference/network-destinations/), which inventories the provider APIs, vendor-login hosts, and profile package registries per supported tool.
