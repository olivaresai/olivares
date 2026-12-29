---
title: "Run Olivares AI doctor diagnostics and generate redacted support bundles"
description: >-
  Enterprise playbook for running olivares doctor across service, local, and
  client hosts, verifying health and readiness probes, and assembling fail-closed
  redacted support bundles via CLI or console API.
---

## Executive summary

Use `olivares doctor` to verify host installation health, service confinement, TLS probes, store alignment, and optional audit-chain integrity without ever printing secret values. When escalating an incident, run `olivares support bundle` (or the console's `POST /v1/console/support-bundle` endpoint) to produce an atomic `0600` `.tar.gz` archive built from a closed diagnostic allowlist with fail-closed configuration redaction, whole-text log scrubbing, an integrity `manifest.json`, and a final sensitive-content guard that refuses to emit unredacted catalog-shaped secrets or PII.

## Architecture and prerequisites

Olivares AI separates live host diagnostics from shareable diagnostic archives:

| Workflow | Command or endpoint | Secret handling | Output |
|---|---|---|---|
| Host diagnostic | `olivares doctor` (add `-o json` for automation) | Never reads env-file values or hook PEP URLs into output | Structured check report (`olivares.ai/doctor/v1`) with exit code `0`, `1`, or `2` |
| Live probe checks | `GET /healthz`, `GET /livez`, `GET /readyz`, `GET /status`, `olivares status` | Unauthenticated liveness, readiness, and public status only | HTTP `200` / `503` and JSON status payload |
| CLI support bundle | `olivares support bundle` | Closed allowlist, fail-closed `config/effective.txt`, canonical redactor, nil-sealer secret inventory, final fail-closed guard (no `--no-redact`) | `0600` `.tar.gz` (`olivares.support.bundle.v1`) with `manifest.json` SHA-256 digests |
| Console API bundle | `POST /v1/console/support-bundle` | In-process data only (no `journalctl` or loopback HTTP); requires step-up authentication and writes an audit event | Streamed `0600` `.tar.gz` with `X-Olivares-Manifest-SHA256` header |

**Prerequisites:**

- `olivares` CLI installed on the target host (use `sudo` on packaged system installations so `doctor` and `support bundle` can read `/var/lib/olivares` and `/etc/olivares/olivares.env`).
- For live TLS status checks against a self-signed first-boot certificate, either the CA file (`/var/lib/olivares/tls.crt`) or the leaf SPKI pin (`pin_sha256` printed at first boot).
- `tar` and `jq` for inspecting the generated archive before sharing it.

## Step 1: Run `olivares doctor` for your install shape

`olivares doctor` classifies the host automatically from the filesystem (`install_shape` in the report):

- `service`: a packaged or service-managed install with an ownership manifest and/or systemd, OpenRC, or launchd unit.
- `local`: a `quickstart` or `serve` data directory without a service unit (service-shaped checks report `not_applicable`).
- `client`: a CLI-only workstation with no local data directory and a saved `olivares login` context (checks `build-and-anchors`, remote `/livez`, `/v1/auth/whoami`, and `/v1/server-info` version match).

Run a full check on a packaged Linux host:

```bash
sudo olivares doctor --mode system --data-dir /var/lib/olivares
```

For automation or CI ticket attachment, emit machine-readable JSON (`olivares.ai/doctor/v1`):

```bash
sudo olivares doctor --mode system --data-dir /var/lib/olivares -o json
```

Include strict local audit-chain verification for a tenant and signed update-channel verification when diagnosing compliance or upgrade issues:

```bash
sudo olivares doctor \
  --mode system \
  --data-dir /var/lib/olivares \
  --audit-tenant t_abc123 \
  --check-updates
```

If `olivares serve` connects to PostgreSQL via `--dsn` rather than a store recorded in the data directory, pass the same `--engine` and `--dsn` flags (or `file:` / `env:` references) so the `secret-store-key` check can verify the store:

```bash
sudo olivares doctor \
  --mode system \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn env:OLIVARES_DSN
```

### Interpret `olivares doctor` exit codes

| Exit code | Meaning | Next action |
|---|---|---|
| `0` | Healthy - all required checks passed | No host-level remediation needed |
| `1` | Measured defect - one or more required checks failed | Follow the `remediation` string printed for each failing check |
| `2` | Indeterminate - a required check could not be measured (for example, unreadable `/var/lib/olivares` as a non-root user) | Rerun as `sudo olivares doctor` or supply missing `--engine`/`--dsn` flags |

### See whether this server takes releases by itself

The check `automatic-updates`, and `automatic_updates` in the JSON output, say whether this server installs
Olivares AI releases by itself:

| `answer` | Meaning |
|---|---|
| `yes` | Every condition was read and holds. `tool` says what installs the releases and `next_run` when it runs next. The service restarts when it installs one |
| `no` | `reason` says what leaves the releases out, and `command` changes it on this system |
| `unknown` | `reason` says what could not be read |

`doctor` reads local files and timers for this. It asks nothing over the network and changes nothing. A no is a
valid choice, so no answer changes the exit code. `GET /v1/console/health-summary` carries the same field. Where
SELinux confines the engine, the engine may not ask rpm and answers `unknown` there: run `sudo olivares doctor`
on that server. To turn the updates on, see [Automatic updates](/how-to/install-from-packages/#automatic-updates).

## Step 2: Verify live health, readiness, and status probes

Before collecting a bundle, confirm whether the engine process is alive, ready to accept writes, and serving status:

```bash
# Liveness probe (process is running)
sudo curl --cacert /var/lib/olivares/tls.crt -sS -w '\nHTTP %{http_code}\n' \
  https://127.0.0.1:8443/livez

# Readiness probe (200 when store is reachable, node is active writer, and setup state is valid; 503 otherwise)
sudo curl --cacert /var/lib/olivares/tls.crt -sS -w '\nHTTP %{http_code}\n' \
  https://127.0.0.1:8443/readyz

# CLI status check using the engine's CA certificate (or --pin-sha256 <pin_sha256>)
olivares status \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt
```

If `/livez` returns `200` but `/readyz` returns `503`, the process is running but either the store is unreachable, this node is a standby replica, or first-boot setup state is blocked or unreadable (`setup_token_unreadable`).

## Step 3: Generate a redacted support bundle

`olivares support bundle` collects only entries from a closed allowlist: `config/effective.txt`, `status/status.json`, `logs/engine.log`, `manifests/schema.json`, `manifests/dr-*.json`, `verify/report-*.json`, `secrets/inventory.txt`, and `manifest.json`. Private keys (`*-signing.key`, `secret-store.key`, TLS private keys) and arbitrary data-dir blobs have no path into the archive.

### Online bundle with systemd journald logs

```bash
sudo olivares support bundle \
  --out /var/tmp/olivares-support.tar.gz \
  --data-dir /var/lib/olivares \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt \
  --config /etc/olivares/olivares.env \
  --journal \
  --since "24 hours ago"
```

When `--journal` is set, the command runs `journalctl -u olivares -u run-*.scope --since "<since>" --no-pager -o short-iso` (capped at 32 MiB) and runs the whole-text canonical redactor across the output so multi-line PEM blocks are caught.

### Offline bundle when the engine is stopped

Use `--offline` to skip `GET /status` and select only the sections you need (`config`, `status`, `logs`, `manifests`, `verify`, `secrets`):

```bash
sudo olivares support bundle \
  --offline \
  --data-dir /var/lib/olivares \
  --config /etc/olivares/olivares.env \
  --journal \
  --since "6 hours ago" \
  --include config,logs,manifests,secrets \
  --out /var/tmp/olivares-support-offline.tar.gz
```

### Attach DR manifests and audit verification reports

Attach non-secret disaster-recovery bundle manifests (`--dr-bundle`) and redacted verification JSON (`--verify-report`):

```bash
olivares audit verify --tenant t_abc123 --pubkey "<base64-ed25519-pubkey>" -o json \
  > /var/tmp/audit-verify.json

sudo olivares support bundle \
  --out /var/tmp/olivares-support-audit.tar.gz \
  --data-dir /var/lib/olivares \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt \
  --journal \
  --since "24 hours ago" \
  --dr-bundle /backups/latest.drbundle \
  --verify-report /var/tmp/audit-verify.json
```

### Generate a bundle from the Console HTTP API

Administrators who have completed step-up authentication can download a redacted bundle directly from `POST /v1/console/support-bundle`. The API handler assembles the archive strictly from in-process state (effective config, live status, in-memory log ring, schema manifest note, and secret metadata - never invoking `journalctl` or loopback HTTP), records an audit ledger entry, and returns the manifest digest in the `X-Olivares-Manifest-SHA256` response header.

## Step 4: Verify redaction and manifest integrity before sharing

Always inspect the archive listing and `manifest.json` before attaching a bundle to an external ticket:

```bash
# 1. Confirm file mode is 0600 and only allowlisted entries exist (zero *.key files)
ls -l /var/tmp/olivares-support.tar.gz
tar tzf /var/tmp/olivares-support.tar.gz

# 2. Inspect redaction counts, per-section SHA-256 digests, and the security notice
tar xzf /var/tmp/olivares-support.tar.gz -O manifest.json \
  | jq '{tool_version, olivares_version, created_at, redaction_summary, notice, sections}'

# 3. Spot-check effective config to verify only public keys and verbatim references appear
tar xzf /var/tmp/olivares-support.tar.gz -O config/effective.txt
```

Confirm that `manifest.json` reports `"tool_version": "olivares.support.bundle.v1"` and includes the notice confirming that `file:`, `env:`, and `store:` references were recorded verbatim without resolution and signing/sealer keys were excluded.

## Troubleshooting

| Symptom | Diagnosis | Fix |
|---|---|---|
| `olivares doctor` exits with code `2` and reports `root-checks: unknown` | Ran as an unprivileged user against a packaged system installation | Re-run with `sudo olivares doctor --mode system --data-dir /var/lib/olivares` |
| `olivares doctor` fails `secret-store-key` | `OLIVARES_SECRET_STORE_KEY` or `secret-store.key` does not match the store, or `secret-store-next.key` remains from an interrupted rotation | Restore the matching key or complete `olivares keys rotate-store`; for PostgreSQL `--dsn` installs, pass `--engine postgres --dsn ...` to `doctor` |
| `olivares support bundle` fails with `refusing to emit <path>: unredacted secret/PII detected` | The fail-closed final guard caught a catalog-shaped secret or PII that remained in a channel | Do not try to bypass redaction; inspect the named source channel, remove or scrub the leaking line, and regenerate the bundle |
| TLS verification error during online `support bundle` or `status` | Self-signed first-boot certificate is not in the system trust store | Pass `--ca-cert /var/lib/olivares/tls.crt` or `--pin-sha256 <pin_sha256>` (avoid `--insecure` in production) |
| `logs/engine.log` is missing from the archive | Neither `--logs` nor `--journal` was passed to `olivares support bundle` | Re-run with `--journal --since "24 hours ago"` (for systemd) or `--logs /path/to/engine.log` |

## Security and governance notes

- **Fail-closed configuration redaction:** In `config/effective.txt`, key names are preserved, but values are emitted verbatim only if the key is on the reviewed public-settings allowlist (and contains no catalog secret or URL userinfo) or the value is an exact `file:`, `env:`, or `store:` reference. Unknown keys, DSNs, credentials, and `OLIVARES_EXTRA_ARGS` are structurally replaced with `[REDACTED]`.
- **Unreachable secret values:** `secrets/inventory.txt` lists only metadata (name, hint, description, updated timestamp) by opening the secret store with a nil sealer so `Resolve`/`Get` cannot execute.
- **Human review of free-text channels:** Free-text redaction in logs, status, and verify reports is catalog/shape-based (API keys, JWTs, bearer tokens, PEM blocks, credit cards, emails, IPs, and `key=value` secrets). An unstructured opaque string or non-catalog PII typed into a log line or secret description may not match a catalog rule - never paste raw secrets into descriptions or logs, and visually inspect the archive before sharing it externally.

## FAQ

### Is there a `--no-redact` flag for internal engineering bundles?

No. Redaction and the fail-closed final guard are unconditional in both `olivares support bundle` and `POST /v1/console/support-bundle`.

### Why does `config/effective.txt` still show `file:/etc/olivares/db.pass` or `store:smtp-pass`?

Canonical secret references (`file:`, `env:`, `store:`) are recorded verbatim without ever being resolved so support engineers can see which secret locator is configured while the underlying secret value stays untouched.

### When should I use `olivares doctor` versus `olivares support bundle`?

Run `olivares doctor` first for immediate, read-only host triage and automated health gating (exit codes `0`, `1`, `2`). Run `olivares support bundle` when you need a portable, integrity-hashed, redacted `.tar.gz` snapshot to hand off to an incident responder or support engineer.
