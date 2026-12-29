---
title: "Manage service account API keys, scopes, and overlapping dual-key rotation"
description: >-
  Issue least-privilege tenant-bound API tokens (olvk_), enforce role ceilings
  and workspace confinement, perform overlapping dual-key rotation, and verify
  cascading revocation in the audit trail.
---

Non-interactive workloads, CI pipelines, telemetry collectors, and internal governance tools, authenticate to Olivares AI using opaque API tokens prefixed with **`olvk_`** (distinct from interactive **`olvs_`** session tokens). The engine stores only a selector and a cryptographic hash, shows the secret **once** at issuance or rotation, and enforces tenant scoping, role ceilings, and immediate revocation server-side. To rotate credentials across distributed services with overlapping keys, issue an overlapping replacement token, roll it out to consumers, verify traffic migration via `last_used_at`, and then revoke the old token; reserve single-step `olivares tokens rotate` for immediate cutover or compromise response.

## Prerequisites

- An Olivares AI server reachable over HTTPS and a configured `olivares` CLI context (or first-party SDK).
- An operator credential with **`token:read`** (to list tokens) and **`token:write`** (to issue, rotate, or revoke tokens) in the target tenant, or a **superadmin** credential for cross-tenant tokens.
- A secret manager or restricted-permission file path (`0600`) to store show-once token secrets without passing them in shell history or process arguments.

## Token types, scopes, and deny-closed guardrails

| Property | Tenant-bound API token (recommended) | Unbound superadmin API token |
|---|---|---|
| CLI command | `olivares tokens issue --name <label> --tenant <id> --role <role>` | `olivares tokens issue --name <label> --superadmin` |
| REST endpoint | `POST /v1/tokens` with `{"name", "tenant", "role"}` | `POST /v1/tokens` with `{"name", "superadmin": true}` |
| Scope | Single non-system tenant (`bound_tenant_id`) | Cross-tenant (mutually exclusive with `--tenant` and `--role`) |
| Allowed roles | `viewer`, `member` (Olivares AI Business), `editor`, `admin`, `owner` | Full system superadmin |
| Who can issue | Caller holding `token:write` in that tenant (subject to role ceiling) | Unconfined superadmin only |
| Secret storage | Selector + hash stored server-side; plaintext shown once | Selector + hash stored server-side; plaintext shown once |

The engine applies four deny-closed rules on every token operation:

1. **Role ceiling**: You cannot mint a token with a role higher than your own role in the target tenant. The ceiling holds afterwards too: at each request the token acts with the role it was issued with or with the role you have at that moment, whichever is lower.
2. **Workspace confinement**: A workspace-confined principal cannot mint a tenant-bound API token, because API tokens are tenant-wide in their bound tenant and do not carry workspace confinement.
3. **Cross-tenant oracle prevention**: Attempting to rotate or revoke a token outside your authority returns `404 Not Found` rather than `403 Forbidden`, preventing callers from probing whether a token ID exists in another tenant.
4. **Dedicated workload identity**: Issue one token per service or collector rather than sharing a single credential across agent pools; shared credentials collapse attribution and widen revocation blast radius.

When the [administrative step-up](/how-to/configure-hardware-passkeys-and-step-up-assurance/) applies, a signed-in person completes it before they issue or rotate a token that can administer (`admin`, `owner`, or superadmin). An API token that issues or rotates another token within its own role ceiling is not asked for it.

## Step 1: Issue a least-privilege API token

Choose the lowest role the workload requires (`viewer` for read-only reporting, `editor` for configuration updates, `admin` for tenant operations). Output JSON to stdout so the show-once warning on stderr never contaminates automated secret capture:

```bash
olivares tokens issue \
  --name "ci-compliance-export-2026q4" \
  --tenant "<tenant-id>" \
  --role viewer \
  -o json > /run/secrets/olivares-token-response.json
chmod 0600 /run/secrets/olivares-token-response.json
```

Extract the secret into your secret manager or a `0600` token file, then delete the temporary JSON response. When authenticating the CLI with a token, pass it via file or stdin - never via `--token` in argv:

```bash
jq -r .token /run/secrets/olivares-token-response.json | \
  olivares auth login --server https://olivares.example:8443 --tenant "<tenant-id>" --token-file -
```

For headless services and scripts, provide `OLIVARES_SERVER_URL`, `OLIVARES_TENANT`, and `--token-file` (or `OLIVARES_TOKEN` injected from a secret manager).

## Step 2: Perform overlapping dual-key rotation (dual-active overlap)

Single-step `POST /v1/tokens/{id}/rotate` creates the replacement and revokes the previous token in one transaction, which immediately breaks any running replica still holding the old secret. For overlapping dual-key rotation across multi-instance services or scheduled CI jobs, use an overlapping two-token cutover:

1. **Inspect the active token** and record its `id`, `bound_tenant_id`, and `role`:

   ```bash
   olivares tokens ls --tenant "<tenant-id>" -o json
   ```

2. **Issue a second overlapping token** with the same tenant and role and a distinct generation label:

   ```bash
   olivares tokens issue \
     --name "ci-compliance-export-2026q4-v2" \
     --tenant "<tenant-id>" \
     --role viewer \
     -o json
   ```

3. **Roll out the new secret** to your secret manager and restart or reload every consumer (CI runners, Kubernetes workloads, internal tools).
4. **Verify cutover before revoking** by checking `GET /v1/auth/whoami` with the new token and confirming in `olivares tokens ls --tenant "<tenant-id>" -o json` that `last_used_at` advances on the new token ID while remaining idle on the old token ID across at least one full polling or job cycle.
5. **Revoke the old token** once zero callers remain on it:

   ```bash
   olivares tokens revoke "<old-token-id>" --yes
   ```

Revoking a parent token cascades recursively to every delegated token exchanged from it (RFC 8693 (Olivares AI Enterprise contract) `parent_token_id` chain), closing the entire delegation subtree immediately.

## Step 3: Emergency single-step rotation

When a secret is exposed or used by a single synchronous job where immediate invalidation is required, use `olivares tokens rotate`:

```bash
olivares tokens rotate "<token-id>" -o json
```

The engine issues a replacement carrying the same `name`, `bound_tenant_id`, `role`, and `expires_at`, revokes the old token (and its delegated subtree) in the same transaction, and returns `{"token", "id", "name", "revoked_id"}`.

:::caution[Handling transport errors during rotation]
If a network or timeout error interrupts `olivares tokens rotate`, the CLI automatically queries `GET /v1/tokens?include_revoked=true` to report whether the old token is still active or already revoked. If the old token was revoked and the new secret was lost in transit, revoke the orphaned replacement shown in `olivares tokens ls` and issue a fresh token with `olivares tokens issue`.
:::

## Step 4: Verify lifecycle events in the audit trail

Every token issuance and revocation writes an immutable audit event on resource `core.api_token`:

| Lifecycle action | HTTP endpoint | Audit action | Expected verification |
|---|---|---|---|
| List active tokens | `GET /v1/tokens` | - | Returns metadata only (`id`, `name`, `bound_tenant_id`, `role`, `last_used_at`, `created_at`); never returns secret or hash |
| List including revoked | `GET /v1/tokens?include_revoked=true` | - | Confirms `revoked: true` on retired tokens |
| Issue token | `POST /v1/tokens` | `token.issue` | Audit entry records actor, target `core.api_token` ID, and timestamp |
| Rotate token | `POST /v1/tokens/{id}/rotate` | `token.issue` + `token.revoke` | New token issued and previous token (plus delegated children) revoked |
| Revoke token | `DELETE /v1/tokens/{id}` | `token.revoke` | Returns `204 No Content`; subsequent calls with old secret fail with `401` |

Query recent token lifecycle events via the REST API or SDK (`get_v1_audit()` / `getV1Audit()`), and verify that the retired token is rejected immediately:

```bash
olivares tokens ls --tenant "<tenant-id>" --include-revoked
```

## Observation versus deny-closed enforcement

Listing tokens (`GET /v1/tokens`) and querying audit logs (`GET /v1/audit`) are **out-of-band observation** reads. Authentication, authorization (`token:read` / `token:write`), role-ceiling enforcement, workspace-confinement refusal, and token revocation are **deny-closed**: revoked or out-of-scope credentials are rejected immediately, and engine-backed enforcement hooks fail closed if the engine is unreachable.

## Troubleshooting

| Symptom | Cause | Resolution |
|---|---|---|
| Lost API token secret | Engine stores only selector and hash; secrets are never recoverable | Issue a new token (`olivares tokens issue`), roll it out, and revoke the lost token ID |
| `403 Forbidden` on `tokens issue` | Caller lacks `token:write`, requested role exceeds caller's role ceiling, or caller is workspace-confined | Request issuance from a tenant `admin`/`owner` with an unconfined membership at or above the target role |
| `403 step_up_required` on `tokens issue` or `tokens rotate` | The token can administer and your session has not completed the administrative step-up | Complete the step-up in the console and create the token there, or request a lower role |
| `403 Forbidden` on calls that a token used to make | The role of the person who issued the token was lowered, and the token acts with no more than that person's role | Issue a new token from an account that holds the role the workload needs, roll it out, and revoke the old one |
| `401 Unauthorized` on calls that a token used to make | The person who issued the token has no role in the tenant any more, or changed between `viewer` and `member` (Olivares AI Business): neither of these two roles includes the other | Issue a new token from an account that holds the role the workload needs, roll it out, and revoke the old one |
| `404 Not Found` on `tokens rotate` or `tokens revoke` | Token ID does not exist, or belongs to a tenant outside the caller's authority | Verify the token ID and active tenant context with `olivares tokens ls --include-revoked` |
| `400 Bad Request` (`cannot rotate a revoked token`) | Attempted to rotate an already-revoked token ID | Issue a new token with `olivares tokens issue` instead |
| Usage error combining `--superadmin` with `--tenant` or `--role` | Superadmin tokens are cross-tenant and unbound | Omit `--tenant` and `--role` when using `--superadmin`, or omit `--superadmin` for a tenant-bound token |
| Workloads fail with `401` during rotation | Used single-step `tokens rotate` before rolling out the new secret | Switch to the dual-active overlap procedure in Step 2 for multi-instance services |

## Operational checklist

- [ ] Assign one dedicated, tenant-bound `olvk_` token per service or pipeline with the minimum required role (`viewer`, `member` (Olivares AI Business), `editor`, `admin`, or `owner`).
- [ ] Avoid `--superadmin` tokens for routine automation; confine cross-tenant tokens to break-glass or platform-level provisioning.
- [ ] Store secrets in a secret manager or `0600` files and authenticate scripts via `--token-file` or `OLIVARES_TOKEN`, never CLI argv.
- [ ] Use dual-active overlap rotation (`issue` → rollout → verify `last_used_at` → `revoke`) to avoid cutting off active replicas.
- [ ] Confirm `token.issue` and `token.revoke` audit entries in `/v1/audit` after every rotation or offboarding event.
- [ ] Periodically audit `olivares tokens ls --include-revoked` to retire stale tokens whose `last_used_at` is inactive.

## Related

- [Use the client SDKs (Go, Java, Python, TypeScript)](/how-to/use-the-client-sdks/)
- [Security hardening](/how-to/security-hardening/)
- [REST API reference](/reference/api/)
