---
title: "Collect redacted support bundles safely"
description: >-
  Generate a redacted support bundle from the CLI or console, verify its
  manifest SHA-256 digest and redaction summary, and confirm secret-scrubbing
  guarantees before sharing diagnostics.
---

Generating and downloading a redacted support bundle (`olivares support bundle`
and `POST /v1/console/support-bundle`) is available in **every edition**: **Olivares AI Community**, **Olivares AI Engineer**, and **Olivares AI Business**.
**Olivares AI Engineer** adds the commercial license, signed release channel,
and local traces, metrics, and health views; **Olivares AI Business** adds
business-hours email support as well as external audit export and
organization-wide compliance.

A support bundle is a closed, allowlisted `tar.gz` archive created with `0600`
permissions. It never walks arbitrary directories, never copies key files or
database blobs, and never resolves secret references (`file:`, `env:`, or
`store:`).

## What the support bundle collects

Every section in the archive comes from a fixed diagnostic allowlist:

| Archive path | Source | Redaction posture |
|---|---|---|
| `manifest.json` | Generated at write time | Lists `tool_version`, `olivares_version`, `created_at`, per-section `sha256`, `redaction_summary`, and `notice`. |
| `config/effective.txt` | Env file (`--config`) or live effective config | Public non-secret keys are kept; unknown keys and inline credentials become `[REDACTED]`; exact `file:`, `env:`, and `store:` references stay literal. |
| `status/status.json` | `GET /status` | Free-text and credential patterns are scrubbed. |
| `logs/engine.log` | `--logs` file and/or `journalctl` (`--journal`), or console log ring buffer | Scrubbed line by line; capped at 32 MiB (oldest bytes truncated with a header). |
| `manifests/schema.json` | Compiled schema collector (CLI) | Non-secret schema inventory (skipped note in the API layer). |
| `manifests/dr-001.json` | `--dr-bundle` inputs (CLI) | Non-secret DR bundle manifest only, scrubbed before writing. |
| `verify/doctor.json` | `olivares doctor` (CLI) | Scrubbed diagnostic report. |
| `verify/report-001.json` | `--verify-report` inputs (CLI) | Operator-supplied `audit verify` or restore-verify JSON, scrubbed before writing. |
| `secrets/inventory.txt` | Secret store metadata (`List` only) | Lists `NAME`, `DESCRIPTION`, and `UPDATED`; never includes secret values or value-derived fingerprints. |

## Built-in secret-scrubbing guarantees

The support bundle builder enforces four fail-closed rules before writing the
archive:

1. **Key material is refused**: inputs named `secret-store.key`, `*-signing.key`,
   `*.key`, or `*.pem`, as well as files inside the data directory, are rejected
   before reading.
2. **Secret references are never resolved**: `file:`, `env:`, and `store:`
   locators remain literal strings in `config/effective.txt`.
3. **Final content guard**: before sealing the tarball, every section passes
   through a sensitive-content check. If unredacted secret or PII patterns are
   detected, the command aborts and deletes the temporary archive.
4. **Status collection is fail-closed**: if the live `GET /status` request fails
   (for example, due to an untrusted self-signed certificate on first boot), the
   CLI aborts instead of emitting a silently incomplete bundle.

## Collect a bundle from the CLI

On the server host, run `olivares support bundle`. Pass `--ca-cert` or
`--pin-sha256` to verify a local TLS certificate, `--insecure` only if you
already trust a self-signed certificate on that host, or `--offline` to skip
the live `GET /status` call:

```bash
sudo olivares support bundle \
  --server https://127.0.0.1:8443 \
  --pin-sha256 <pin_sha256> \
  --journal \
  --since "24 hours ago" \
  --out /tmp/olivares-support.tar.gz
```

To attach DR bundle manifests and an existing audit verification report while
working offline:

```bash
olivares audit verify -o json > /tmp/audit-verify.json
sudo olivares support bundle \
  --offline \
  --logs /var/log/olivares/engine.log \
  --dr-bundle /var/backups/olivares/olivares-dr-latest.drbundle \
  --verify-report /tmp/audit-verify.json \
  --out /tmp/olivares-support-offline.tar.gz
```

Use `--include` or `--exclude` with `config`, `status`, `logs`, `manifests`,
`verify`, and `secrets` to narrow the sections collected. When `--dsn` is a
`file:`, `env:`, or `store:` reference, pass a literal DSN or `--exclude secrets`
because the support bundle never resolves secret references.

The CLI writes the archive atomically with mode `0600` and prints the output
path and the manifest digest:

```text
support bundle written to /tmp/olivares-support.tar.gz
manifest.json sha256:<64-hex-digest>
```

## Download a bundle from the console API

System administrators can generate and download a bundle from the running engine
with `POST /v1/console/support-bundle`. The endpoint requires an AAL3 step-up
session, records an audit event, sets `Cache-Control: no-store`, and returns the
manifest digest in the `X-Olivares-Manifest-SHA256` response header:

```bash
curl -sS -D /tmp/bundle-headers.txt \
  -X POST "https://<host>:8443/v1/console/support-bundle" \
  -H "Authorization: Bearer <aal3-step-up-token>" \
  -o /tmp/olivares-support-console.tar.gz
```

## Verify the manifest digest and inspect before sharing

Before attaching a support bundle to a ticket or incident report, verify that
`manifest.json` inside the archive matches the digest printed at generation time
and review the redaction summary:

```bash
mkdir -p /tmp/inspect-bundle
tar -xzf /tmp/olivares-support.tar.gz -C /tmp/inspect-bundle
sha256sum /tmp/inspect-bundle/manifest.json
cat /tmp/inspect-bundle/manifest.json
```

Confirm these checks before sending the archive:

1. The `sha256sum` output for `manifest.json` matches the `manifest.json sha256:...`
   line from the CLI or the `X-Olivares-Manifest-SHA256` response header.
2. `manifest.json` includes `notice`:
   `secret references (file:/env:/store:) are recorded verbatim and were NOT resolved; signing/sealer keys are excluded`.
3. `redaction_summary.total_redactions` and `sections_scrubbed` reflect the
   expected scrubbing, and spot-checks of `config/effective.txt`, `logs/engine.log`,
   and `secrets/inventory.txt` show no sensitive hostnames, credentials, or
   internal notes you need to withhold.
4. Remove the temporary extraction directory (`rm -rf /tmp/inspect-bundle`) once
   inspection is complete.

For symptom-driven diagnostics before opening a ticket, see
[Troubleshooting](/how-to/troubleshooting/) and
[Back up and restore](/how-to/backup-and-restore/).
