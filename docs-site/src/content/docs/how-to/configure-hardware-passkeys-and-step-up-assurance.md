---
title: "Configure hardware passkeys and step-up assurance"
description: >-
  Configure WebAuthn/FIDO2 hardware passkeys, pin the relying party and trusted
  proxy headers, enforce minimum AAL step-up assurance for privileged actions,
  and verify audited passkey recovery in Olivares AI.
---

**Edition:** Local accounts, WebAuthn/FIDO2 hardware passkeys, TOTP, administrative step-up policy (`GET/PUT /v1/auth/step-up-policy`), host-local passkey recovery (`olivares admin recover`), and tamper-evident audit verification (`olivares audit verify`) are included in **every edition** - **Olivares AI Community**, **Olivares AI Engineer**, **Olivares AI Business**, and **Olivares AI Enterprise**. Federated OIDC/SAML sign-in with upstream AAL2 MFA claim mapping and CAEP session-assurance degradation require **Olivares AI Business** or **Olivares AI Enterprise**.

## Why enforce hardware passkeys and step-up assurance

Compromised passwords, phished session cookies, and leaked bearer tokens are the fastest path to modifying secrets, governance policies, identity providers, or TLS certificates. Olivares AI separates **read-only posture observation** from **deny-closed step-up enforcement**:

- **Observation is read-only:** Listing registered passkeys (`GET /v1/auth/webauthn/credentials`) or inspecting the active policy (`GET /v1/auth/step-up-policy`) returns metadata only - never private key material or credential secrets.
- **Step-up enforcement denies closed:** When a privileged action checks `StepUpSatisfied`, an unreadable policy store fails closed to `passkey` (AAL3) and returns HTTP `503 policy_unavailable` rather than weakening the gate. API bearer tokens (`AAL 0`) never satisfy step-up under any policy. Elevated AAL3 assurance expires after a hard 15-minute window (`StepUpTTL`) and degrades back to `AAL1`. Likewise, runtime enforcement - the Claude Code hook PEP and managed MCP tool calls - denies closed when a session is revoked or the engine is unreachable.

## Assurance levels and step-up policies

Olivares AI uses the NIST SP 800-63B-4 AAL vocabulary as an engineering target (without claiming formal NIST/FIPS conformance):

| Level | How it is established | Lifetime & limits |
|---|---|---|
| `AAL1` | Password sign-in or federated sign-in without verified upstream MFA claims | Base session assurance; never satisfies `totp` or `passkey` step-up. |
| `AAL2` | Verified upstream OIDC/SAML MFA (`amr: ["mfa"]`, configured `acr`, or SAML `https://refeds.org/profile/mfa`; **Business/Enterprise**) | Satisfies `totp` step-up policy when `sso` + `mfa` are present; never satisfies `passkey` (AAL3). |
| `AAL3` | First-party WebAuthn/FIDO2 ceremony with user verification (`POST /v1/auth/webauthn/authenticate`) or validated PIV/CAC client certificate | Hard 15-minute `StepUpTTL` window; past the deadline, effective assurance degrades automatically to `AAL1`. |

The deployment-wide `admin_step_up` policy controls what administrative actions demand beyond initial sign-in:

| Policy value | What privileged actions require | Lockout protection |
|---|---|---|
| `none` | Active human session (`AAL1`+); routes that accept only a person refuse API tokens under every policy value | When no policy has ever been saved (`default: true`), `default_asks` still prompts administrators who already hold a working passkey at the current console address. |
| `totp` | Session signed in with TOTP, elevated in place via `POST /v1/auth/totp/step-up`, verified `AAL2` SSO MFA, or fresh `AAL3` | Enabling `totp` requires the calling session to have already proven TOTP (`409 totp_sign_in_required` otherwise). |
| `passkey` | Fresh `AAL3` hardware passkey or PIV step-up within the 15-minute `StepUpTTL` window | Enabling `passkey` requires an enrolled passkey (`409 passkey_not_enrolled`) and a fresh passkey proof at the current console address (`403 step_up_required`). |

## Step 1: Pin the console URL and WebAuthn relying party

WebAuthn ceremonies bind cryptographically to the relying party ID (a bare domain name - never an IP address) and the exact browser origin (`scheme://host[:port]`).

1. **Declare the canonical console URL** in `/etc/olivares/olivares.env` (or via `--public-url` on startup):

   ```bash
   OLIVARES_PUBLIC_URL=https://olivares.example.com
   ```

   When `OLIVARES_PUBLIC_URL` is set, Olivares AI derives the relying party ID (`olivares.example.com`) and origin (`https://olivares.example.com`) from it. If the declared address is an IP or single-label hostname (other than `localhost`), WebAuthn ceremonies fail explicitly with HTTP `503` rather than silently trusting an untrusted `Host` header.

2. **Optionally pin explicit WebAuthn RP settings** (for example, when serving multiple origins or setting a custom authenticator display name):

   ```bash
   OLIVARES_WEBAUTHN_RPID=example.com
   OLIVARES_WEBAUTHN_ORIGINS=https://olivares.example.com
   OLIVARES_WEBAUTHN_RP_NAME="Olivares AI"
   ```

   Explicit relying-party settings are validated strictly at startup: invalid domains, IP addresses, or empty origins refuse startup rather than falling back silently.

3. **If the console sits behind a reverse proxy**, explicitly list the proxy CIDRs so `X-Forwarded-Host` and `X-Forwarded-Proto` are trusted only from your proxy:

   ```bash
   OLIVARES_LOGIN_TRUSTED_PROXIES=10.0.10.0/24
   ```

   Alternatively pass `--login-trusted-proxies 10.0.10.0/24` at startup. Restart the service after changing startup-only variables:

   ```bash
   sudo systemctl restart olivares
   ```

## Step 2: Enroll primary and backup hardware passkeys

Every administrator should enroll **at least two independent hardware authenticators** (a daily FIDO2 security key plus an offline backup key stored in a physical safe) before enforcing the `passkey` policy.

1. Sign in to the Olivares AI Console at `https://olivares.example.com` as an administrator session (not an API token).
2. Open your account security settings and register your primary hardware key. Behind the UI, the browser completes the two-step ceremony:
   - `POST /v1/auth/webauthn/register/options`: issues the WebAuthn creation challenge (`{"publicKey": ...}`).
   - `POST /v1/auth/webauthn/register`: verifies the attestation with user verification and stores the credential (`{"credential": ..., "name": "YubiKey Primary"}`), recording `auth.webauthn.register` in the audit ledger.
3. Repeat the ceremony immediately for a second hardware key (`"YubiKey Backup"`).
4. Verify your registered credentials (metadata only - `id`, `name`, `created_at`, and `backup_eligible`):

   ```bash
   curl -fsS \
     --cookie /path/to/session-cookies.txt \
     "https://olivares.example.com/v1/auth/webauthn/credentials"
   ```

5. Test discoverable passkey sign-in in a separate private browser window (`POST /v1/auth/webauthn/sign-in/options` and `POST /v1/auth/webauthn/sign-in`). Because the sign-in options carry no allow-list, they never disclose whether an account exists.

:::note[Last-passkey protection]
When `admin_step_up` is set to `passkey`, `DELETE /v1/auth/webauthn/credentials/{id}` requires an active step-up and refuses to delete an administrator's **last remaining** passkey so the account cannot strand itself. Always enroll a replacement key before removing a lost or rotated key.
:::

## Step 3: Enforce minimum step-up assurance for privileged actions

1. **Inspect the current deployment step-up policy** (requires system administration authority):

   ```bash
   curl -fsS \
     --cookie /path/to/session-cookies.txt \
     "https://olivares.example.com/v1/auth/step-up-policy"
   ```

2. **Elevate your active session to `AAL3` in place** by completing a WebAuthn assertion (`POST /v1/auth/webauthn/authenticate/options` followed by `POST /v1/auth/webauthn/authenticate`, which returns `{"ok": true, "aal": 3}` and records `auth.stepup` in the ledger).

3. **Set the deployment policy to `passkey`**:

   ```bash
   curl -fsS -X PUT \
     --cookie /path/to/session-cookies.txt \
     -H "Content-Type: application/json" \
     -d '{"admin_step_up":"passkey"}' \
     "https://olivares.example.com/v1/auth/step-up-policy"
   ```

   Policy updates take effect immediately on the writing node and propagate within the 5-second cache TTL across other nodes. Lowering or disabling the policy later requires meeting the current policy level first.

### Privileged surfaces protected by step-up

| Surface | Example endpoints | Requirement |
|---|---|---|
| Vault & sealed secrets | `PUT /v1/console/secrets`, `DELETE /v1/console/secrets` | `AAL3` required on writes |
| Step-up & TOTP policies | `PUT /v1/auth/step-up-policy`, `DELETE /v1/auth/totp` | Step-up / `AAL3` required; audited as `auth.stepup.policy` |
| Federation / SSO posture | `DELETE /v1/console/sso/require-sso` | Superadmin + step-up |
| Members, roles & invitations | `POST /v1/memberships`, `DELETE /v1/members/{id}`, `DELETE /v1/invites/{id}` | Administrative step-up of a signed-in person; an API token acts within its role |
| Groups, grants, custom roles & Cedar policies (Olivares AI Business) | `PUT /v1/groups/{id}/role`, `PUT /v1/groups/{id}/members/{user_id}`, `PUT /v1/m/governance/rbac/roles/{name}`, publishing, rolling back, or disabling a Cedar policy | Administrative step-up of a signed-in person; an API token acts within its role. `POST /v1/m/governance/rbac/grants` asks for it only when the grant can administer |
| People and groups over SCIM (Olivares AI Business) | `POST /v1/scim/v2/Users`, `PUT`, `PATCH`, or `DELETE /v1/scim/v2/Users/{id}`, `PUT` or `PATCH /v1/scim/v2/Groups/{id}` | Administrative step-up of a signed-in person; the identity provider's API token acts within its role |
| Sharing a vault (Olivares AI Business) | `PUT /v1/m/governance/vaults/{id}/shares` | Administrative step-up; API tokens are refused |
| API tokens that can administer (`admin`, `owner`, or superadmin) | `POST /v1/tokens`, `POST /v1/tokens/{id}/rotate`, `POST /v1/auth/token-exchange` | Administrative step-up of the signed-in person who obtains the token |
| Server address, TLS & ACME | `PUT /v1/server/address`, `PUT /v1/server/certificate`, `PUT /v1/server/acme` | System admin + configured `totp`/`passkey` step-up (`409 address_strands_passkeys` prevents stranding) |
| DR backups & authenticators | `DELETE /v1/console/dr/backups/{id}`, `DELETE /v1/auth/webauthn/credentials/{id}` | Step-up / `AAL3` required; audited |

## Step 4: Verify account recovery and the audit trail

If an administrator loses their only hardware passkey while `admin_step_up` is `passkey`, recover the account locally on the engine host - never by weakening the deployment-wide policy:

1. **Stop the `olivares` service first.** The store has a single writer, on SQLite and on PostgreSQL:

   ```bash
   sudo systemctl stop olivares
   ```

2. **Run host-local passkey recovery** with an explicit operator identity and reason:

   ```bash
   sudo olivares admin recover \
     --email ops@example.com \
     --actor secops-oncall \
     --reason "INC-2026-104: lost primary hardware key" \
     --yes
   ```

   In one audited transaction (`auth.webauthn.recover`), this command removes all passkeys for the user and revokes all of their active sessions. It leaves the deployment step-up policy, other users, the user's password, and API tokens untouched - and prints any active API token IDs so you can revoke compromised tokens immediately with `olivares tokens revoke <token-id>`.

3. **Start the engine.** The recovered administrator signs in with their password, enrolls a fresh hardware passkey, and completes step-up.

4. **Verify the tamper-evident audit trail** for enrollment, step-up, policy, and recovery events:

   ```bash
   olivares audit ls --system --limit 25
   olivares audit verify
   ```

   Confirm that `auth.webauthn.register`, `auth.stepup`, `auth.stepup.policy`, and (after a drill) `auth.webauthn.recover` appear in the system ledger and that `olivares audit verify` reports an unbroken chain.

:::caution[Obtain an administrative API token from a stepped-up session]
An API token carries `AAL 0` and never satisfies a step-up, whether `admin_step_up` is `none`, `totp`, or `passkey`. What it can do depends on the route:

- **Routes that accept only a person** refuse every API token with `403 step_up_required`: for example onboarding and password resets, SSO configuration, connectors and secrets, license and updates, server address and certificate, and backup download, restore, and deletion.
- **Routes that automation may also call** accept an API token within the role it was issued with, and ask only people to step up: for example changing a role, removing a member, or canceling an invitation and, in Olivares AI Business, giving a group a role or a member.

For the second kind, the step-up therefore comes when the token is obtained. A signed-in person who issues or rotates a token with the `admin` or `owner` role or a superadmin token, or who exchanges their session for one, must meet the administrative step-up first. Tokens with a lower role ask for none, except those of a person who administers through a grant (Olivares AI Business): a token keeps the grants made to its owner. Tokens already issued keep working. List them with `olivares tokens ls` and revoke those you no longer need with `olivares tokens revoke <token-id>`.
:::

## Operational troubleshooting

| Symptom | Cause | Action |
|---|---|---|
| Every WebAuthn ceremony fails with HTTP `403` behind a reverse proxy | Proxy is not forwarding `X-Forwarded-Proto: https` or its CIDR is missing from `--login-trusted-proxies` / `OLIVARES_LOGIN_TRUSTED_PROXIES` | Inspect the server log for `api: webauthn ceremony refused` (`rp_id`, `origins`), add the proxy CIDR, set `OLIVARES_PUBLIC_URL`, and restart `olivares`. |
| WebAuthn returns HTTP `503` on registration or sign-in | Console address is an IP address or single-label hostname that cannot be a WebAuthn relying party | Access the console via a DNS domain name and set `OLIVARES_PUBLIC_URL=https://<domain>`. |
| `PUT /v1/auth/step-up-policy` returns `409 passkey_not_enrolled` or `403 step_up_required` | Anti-lockout guard requires an enrolled passkey and a fresh `AAL3` ceremony at the current console address | Enroll a hardware passkey, complete `POST /v1/auth/webauthn/authenticate`, and retry the policy update within 15 minutes. |
| Privileged write returns `403 step_up_required` after working earlier | The 15-minute `StepUpTTL` window expired and the session degraded to `AAL1`, or the caller used an API bearer token | Re-run the in-place passkey step-up ceremony (no new login required) using an interactive browser session. |
| Issuing, rotating, or exchanging a token returns `403 step_up_required` | The token could administer (`admin`, `owner`, or superadmin, or any role if you administer through a grant) and your session has not met the administrative step-up | Complete the step-up and repeat the request, or ask for a lower role (`scope=write` or `scope=read` on an exchange). |
| `PUT /v1/server/address` returns `409 address_strands_passkeys` | Changing the server hostname would invalidate existing passkeys while `admin_step_up` is `passkey` | Pin `OLIVARES_WEBAUTHN_RPID` to a shared registrable parent domain or enroll passkeys valid for the target domain before switching. |
| Step-up route returns `503 policy_unavailable` | The engine could not read the step-up policy store within the 2-second timeout and failed closed | Check store health and connectivity; retry once storage latency recovers - no configuration was modified. |

## Related

- [Security hardening](/how-to/security-hardening/)
- [Remote console access](/how-to/remote-console/)
- [Change port and TLS certificate](/how-to/change-port-and-certificate/)
- [Security model](/explanation/security/security-model/)
- [CLI reference](/reference/cli/)
- [Configuration reference](/reference/configuration/)
- [API errors](/reference/api-errors/)
