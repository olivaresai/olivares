---
title: "Troubleshooting (symptom → diagnosis → fix)"
description: >-
  The operator's failure-mode guide, distilled from the product's own
  runbooks: boot and first-run problems, readiness failures, ingest
  backpressure, ledger verification failures, and the warnings the engine
  prints on purpose.
---

Each entry follows the same shape: the symptom you see, how to confirm what
it is, and the fix. The log lines quoted are the engine's actual strings, so
you can grep for them. Where a deeper runbook exists, the entry links the
relevant page instead of re-deriving it.

## First boot and setup

### I missed the setup token

A restart does **not** re-print it (only the token's hash is stored, in
`setup.token` in the data dir). While no users exist yet, mint a replacement on the host:
`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` (in a container, `docker exec olivares olivares first-boot --new-token`).
The previous token stops working at once. This works *only* on an install with no users, so it
is not a takeover path. The engine prints a token only where its output is not a log other
accounts read: on a terminal, or in the container log on Docker/Kubernetes. Under systemd its
output is the journal, which the `adm` and `wheel` groups read, so there it prints none and its
first-start panel names the command above.

### Setup answers `setup_token_unreadable` (HTTP 503)

The engine has a setup token file but cannot read a token from it: another
account owns the file, its mode is wider than `0600`, or its content is
damaged. A wrong token still answers `403 forbidden`; this answer means no
token can work until the file is fixed. The engine log names the file and
the reason on the `api: refused by design` line with
`code=setup_token_unreadable`. Replace the token as root or as the engine's
account, then finish setup with the token it prints (no restart needed):

```sh
sudo olivares first-boot --data-dir /var/lib/olivares --new-token
```

### `=== FIRST-BOOT SETUP ===` never appeared

Users already exist in that data directory, so you are not on first boot.
Either log in with the existing administrator or, for a genuinely fresh
start, use a fresh `--data-dir`.

### The engine warns about keys on first boot

```text
generated a new audit signing key; back it up path=/var/lib/olivares/audit-signing.key
generated a local TLS certificate; clients must trust it, or pin it with --pin-sha256=<pin_sha256> (that value, verbatim) cert=/var/lib/olivares/tls.crt cert_fingerprint_sha256=d38567e8…378c4e7f pin_sha256=JsdrhrY77Me8miAmobJsqamE3NDWIOSBrDTwbHkyCD0
```

Both are deliberate, and the first is the one that bites later: there is
**no enforced escrow**: copy `audit-signing.key` off-box now, and pin the
public key (`GET /v1/audit/pubkey`) off-box, or a future host compromise
leaves you unable to prove your own ledger
([backup & restore](/how-to/backup-and-restore/#the-two-keys-that-decide-everything)).

The TLS line prints **two** digests, and they are not interchangeable:
`cert_fingerprint_sha256` is the certificate digest, the one a browser shows;
`pin_sha256` is the leaf SPKI digest, and it is the only one `--pin-sha256`
compares. Copy that value verbatim:

```bash
olivares status --server https://127.0.0.1:8443 \
  --pin-sha256 JsdrhrY77Me8miAmobJsqamE3NDWIOSBrDTwbHkyCD0
```

Pinning the certificate fingerprint instead does not fail as a bad flag value:
it is a well-formed 32-byte digest, so the connection is attempted and refused
with `TLS SPKI pin mismatch`, which reports the value you should have used.
With `curl --pinnedpubkey sha256//…` add the trailing `=` padding: the engine
prints unpadded base64 on purpose, so the value renders unquoted in the log and
survives a copy-paste, but curl requires the padded form.

## Host install diagnostic

The generated CLI reference describes `olivares doctor` as: diagnose this host
installation without printing secrets
([CLI](/reference/cli/#command-olivares-doctor)). Flags include `--data-dir`,
`--mode` (`auto` \| `user` \| `system`), `--init` (`auto` \| `systemd` \|
`openrc` \| `launchd`), `--config`, `--unit`, `--binary`, `--server`,
`--timeout`, `--ca-cert`, `--audit-tenant`, `--check-updates`. Do not treat
this table as extra help text; it is that generated command. On a packaged
install, run `sudo olivares doctor` so it checks the system installation rather
than your personal user directory.

### `agentops-layout` check

`olivares doctor` reports a check named `agentops-layout`
(`cmd/olivares/cmd_doctor.go` `doctorAgentOpsCheck`). It is not a
subcommand. It measures the native AgentOps layout the ownership manifest
records: the managed drop-in must exist with its mode and must name the
recorded claude `HOME`, token dir and workspace; the runtime env must exist
with a config mode (values are never read); the workspace must be a directory
(`docs/RELEASE-INSTALLER.md`).

Statuses the check returns:

| Status | When |
|---|---|
| `not_applicable` | no readable manifest; malformed manifest; or the manifest records no AgentOps files (`dropin`, `runtime-env`, `workspace_dir` all empty) |
| `fail` | drop-in does not reference a recorded token (`$dataDir/claude-home`, `$dataDir/run`, or `workspace_dir`); workspace path is absent or is not a directory |
| `unknown` | drop-in or workspace is not readable |
| `pass` | drop-in, runtime-env (values not read) and workspace directory agree with the record |

Required is false until the manifest records at least one AgentOps file; then
the check is required. Remediation strings the engine prints include
`rerun install-agentops.sh; the managed drop-in and the recorded layout disagree`
and `recreate the recorded workspace or rerun install-agentops.sh with OLIVARES_WORKSPACE_DIR`.

Both text and `-o json` contain key names and paths but never configuration
values (`docs/RELEASE-INSTALLER.md`).

### `secret-store-key` check

`olivares doctor` reports a check named `secret-store-key`. It compares the store
key this host's engine would use (`OLIVARES_SECRET_STORE_KEY`, or else
`secret-store.key` in the data directory) with the check value the store records
for the key it is sealed under. It reads the store without starting the engine and
changes nothing. The check value is a keyed MAC of a fixed label under the key,
never the key.

| Status | When |
|---|---|
| `not_applicable` | no store key yet, so nothing is sealed |
| `pass` | the key is the store's; on a store made before the check value existed, the key opens the stored secrets and the engine records the check value at its next start |
| `fail` | `secret store key does not match the key in effect for this store`, or `secret-store-next.key` is left from an interrupted `olivares keys rotate-store` |
| `unknown` | the key or the store cannot be read by the account that ran doctor |

A key that is not the store's is the reason the engine does not start: `olivares serve`
stops with the same sentence, and the same next step. Give the node the key the
store's other nodes use: set `OLIVARES_SECRET_STORE_KEY` to their value (after
`olivares keys rotate-store`, the key in its `--next-key-file`), or put back the
`secret-store.key` the store was sealed under (a backup taken with it holds it).
The check is required once there is a key to compare.

For a store `olivares serve` is given only by `--dsn`, pass doctor the same
`--engine` and `--dsn` (a `file:` or `env:` reference too); without them doctor
cannot name that store and reports `unknown`.

When the store's key is lost for good (no node has it and no backup holds it), run
`olivares keys reset-store --confirm-lost-key --actor <who> --reason <why>` with the
engine stopped. In one transaction it removes every stored secret the key in effect
does not open and the store's record of its lost key, and writes one entry in the
audit ledger (`secret.store_key.reset`) with the actor, the reason and what it
removed, by name and kind, never a value. Start the engine, which records the key in
effect, and enter the removed secrets again under the same names. It cannot be undone.

## Sources and the access map

### The map is empty

First check whether anything is wired. The engine says so explicitly at
boot:

```text
ingest: no observation sources configured (OLIVARES_SOURCES_CONFIG.sources is empty); no connector will ingest — the estate runs on no live traffic
```

### The engine does not start with a sources configuration

If `OLIVARES_SOURCES_CONFIG` names a missing, unreadable, or invalid-JSON file, `olivares serve` exits with code `1`. Look for the startup error `load sources operator config: OLIVARES_SOURCES_CONFIG`, including `refusing to start instead of silently omitting operator configuration`. Check the path as seen by the service or container, ensure its user can read the file, validate the JSON, then restart. This is a startup failure, so the engine will not be running with an empty map because of that file error.

After startup succeeds, look for `ingest: wired source … kind=…` per source. A source that fails to construct logs `ingest: failed to register in-process source; not wired` with the reason.

### pgAudit is wired but no edges arrive

Three causes cover nearly every case, all by design
([the pgAudit guide](/how-to/connectors/pgaudit/)):

1. **The server does not log in UTC.** Records with a non-UTC zone
   abbreviation are **skipped** rather than mis-timestamped: set
   `log_timezone = 'UTC'`.
2. **csvlog is batch, not tail.** `follow` applies to `jsonlog` only; a
   csvlog source ingests on each pass, not continuously.
3. **The audited classes are off**: check `pgaudit.log` includes
   `read, write`.

### Everything shows as drift

Expected on a fresh install: with no grants declared, every observed access
is "unexpected". That is the starting state, not a bug:
triage it (Olivares AI Engineer) by declaring the grants you
intend.

## Availability

### `/readyz` returns 503

Read the body. A 503 is not ready and is not success. `/livez` staying 200
only means the process is up; `/pod-readyz` staying 200 only means pod health
(store reachable) without a leadership check or a first-boot capability
probe. Neither unblocks the default Helm chart or the flat manifest, which
wire `/readyz` as the container `readinessProbe`.

- `{"status":"unavailable","store":"down"}`: the store is unreachable. On
  SQLite: disk full, PVC problems, file permissions. On Postgres:
  reachability and credentials. **Liveness deliberately keeps passing** (the
  process is alive), so nothing restart-loops on a store outage; restart the
  pod/service manually after fixing the store if it stays wedged.
- `{"status":"standby","store":"up","leader":false}`: an HA standby answering. Not an error: the Service routes to the leader; standbys drain
  by design. If **all** replicas report standby, the leader election is
  stuck: check Postgres advisory-lock connectivity.
- `{"status":"setup_blocked","store":"up","leader":true,"setup_required":true,"code":"cross_tenant_admin_pool_not_configured"}`:
  PostgreSQL first boot cannot enumerate organizations authoritatively.
  Provision the `NOSUPERUSER BYPASSRLS` administrative role and `--admin-dsn`
  ([Postgres on Kubernetes](/tutorials/getting-started/kubernetes/#2-postgres-multi-tenant)).
  The body carries a fixed remedy. Until that prerequisite is corrected, the
  default readiness probe keeps the pod Not Ready. Do not retarget the probe
  to conceal this.
- `{"status":"setup_unavailable","store":"up","leader":true,"code":"setup_state_unavailable"}`:
  this node could not observe whether the install is set up. `setup_required`
  is **omitted** because its value is unknown. That is not a known empty
  install.
- `{"status":"setup_unavailable","store":"up","leader":true,"setup_required":true,"code":"setup_probe_unavailable"}`:
  the install is known not set up, but the first-boot capability probe
  failed for a reason other than the administrative-pool refusal. A timeout
  is not evidence of an empty estate.

A 200 `{"status":"ok",…,"setup_required":true}` is a different observation:
first-boot setup can be attempted. `POST /v1/setup` still repeats its
authority checks. That 200 does not consume availability budget; these 503s
do.

### The pod died and nothing took over

On the **default single-replica** topology there is no automatic failover:
recovery is the StatefulSet rescheduling plus the RWO volume re-attaching
(watch for Multi-Attach errors; the volume pins recovery to its AZ).
Automatic failover is a property of the
[HA topology](/tutorials/getting-started/kubernetes/#3-active-passive-ha)
(Postgres + replicas + shared signing key). Never run production with
persistence disabled: an `emptyDir` loses the signing key on every
reschedule.

## Performance

### Ingest latency p99 is rising (backpressure)

The bus **blocks rather than drops**: rising
`olivares_ingest_duration_seconds` p99 is the designed signal that a
subscriber is saturated, not data loss. Name the culprit directly:

```promql
olivares_eventbus_queue_depth / olivares_eventbus_queue_capacity > 0.9
```

The per-subscriber labels point at the slow module;
`olivares_eventbus_publish_blocked_total` counts the backpressure events.
The usual root cause is **store write throughput** (the SQLite single-writer
ceiling), that is a capacity fix (move to Postgres, or reduce write
amplification), not a tuning knob. Slow output connectors (a webhook, a
SIEM) must never be synchronous subscribers.

With the distributed bus enabled (`OLIVARES_BUS_CONFIG`), remember the
cross-node bridge is **at-most-once**: a saturated bridge fills
`olivares_eventbus_bridge_pending_messages` and then **drops remote events**,
counted in `olivares_eventbus_bridge_dropped_total`: alert on any increase,
and page when `olivares_eventbus_bridge_connected == 0`.

### Logins fail with "locked out"

`olivares_auth_login_attempts_total{outcome="locked_out"}` rising means the
throttle refused an attempt: an account locked out by its own repeated failures,
or one that a client address with a run of failures behind it was already guessing
at. An account with a clean record is never locked out by other people's failures
from the same address, and it waits a second instead. Both clear themselves;
investigate the source of the failures rather than raising limits.

## Evidence

### The ledger fails verification

First, know what you ran: `audit verify` **exits 1 when it finds the ledger
corrupt**, with or without `--strict`. Only `--strict` also fails on the two
softer answers: exit 8 while no signed checkpoint exists yet (`unattested`) and
exit 1 for a `recovered` incident; the default mode reports those two in the
JSON report and exits 0, so automation should use `--strict`:

```bash
sudo -u olivares olivares audit verify --tenant $TENANT --data-dir /var/lib/olivares --strict \
  --pubkey <BASE64-PINNED-OFF-BOX>
```

Pin the **off-box** public key: with no pins the verifier trusts keys read
from the (possibly compromised) host: fine as an advisory check, not as
tamper evidence. Then classify by the `reason` field:

| Reason | Class | Response |
|---|---|---|
| `hash-mismatch`, `prev-mismatch`, `head-mismatch`, `tail-truncated` | tampering or truncation | treat as a SEV1: preserve the box, reconcile against the off-box checkpoint |
| `checkpoint-sig-invalid`, `checkpoint-link-mismatch`, `event-sig-invalid` | tampering or wrong key | SEV1 unless you can prove a key-custody mix-up |
| `seq-gap` | deletion **or** a restore inconsistency | compare against the off-box checkpoint before crying tamper |
| `event-sig-missing` | possibly legacy records from before signing was enabled | bound it with `--from` at the enablement boundary; pre-boundary absence is expected |

A cut at the end of the ledger reads `tail-truncated` until the next entry is
written; from then on it reads `seq-gap` at the first missing entry, and a
restart does not clear it.

A restored backup that passes a naive walk but disagrees with your pinned
off-box checkpoint is the restore-anomaly case, and that comparison is why the
pin exists.

### `olivares_audit_checkpoint_age_seconds` keeps growing

Checkpoints have stopped being written (default cadence 1h;
`OlivaresAuditCheckpointStale` fires at 2h). Check the engine log for
checkpoint errors and the store's writability. While it grows, your
tamper-evidence anchor ages.

## Notifications and sinks

### A destination never receives anything

A destination with an unknown kind is **skipped and logged**
(`notify: destination has unknown connector kind; skipped`): check the
`kind` spelling). A destination of a Business kind (`siem`, `pagerduty`, `servicenow`, `teamsbot` and the other
Business connectors) in a binary below Business is skipped with
`notify: destination connector kind is a Business capability; skipped`. For eventing sinks, `POST …/subscriptions/{id}/test`
sends a delivery you can watch, and endpoints must be HTTPS
(push to SIEM (Olivares AI Business)).

---

If a symptom is not here and the engine's own message does not explain it,
that is a documentation bug, so please report it with the log line.
