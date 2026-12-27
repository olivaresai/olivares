---
title: "Enforce step-up MFA, passkeys, and privileged approvals"
description: "Configure WebAuthn passkeys and TOTP, enforce AAL2/AAL3 step-up authentication for privileged console actions, and verify assurance records in the signed audit ledger."
---

:::note[Edition scope: Community, Engineer, Business, and Enterprise]
**Olivares AI Community** includes local accounts with passwords, WebAuthn passkeys (`AAL3`), TOTP authenticator apps with 10 single-use recovery codes, the administrative step-up policy (`none`, `totp`, `passkey`), fixed two-person approval floors for critical actions and emergency-stop re-enable, and the signed audit ledger with `olivares audit verify` (`GET /v1/audit/verify`). **Olivares AI Engineer** adds managed tool policy files, inline guardrails, and per-person agent secrets and limits. **Olivares AI Business** adds organization SSO (OIDC and SAML, capped at `AAL2`), LDAP/AD, smart cards (PIV/CAC), CAEP receiver/transmitter assurance degradation, custom approval policies, break-glass, and audit export or SIEM forwarding. **Olivares AI Enterprise** (contract) adds multi-organization management and scoped credentials by token exchange.
:::

This guide shows how to enroll WebAuthn passkeys and TOTP authenticators, configure administrative step-up for privileged console actions, and verify assurance events and denials in the signed audit ledger.

## 1. Understand assurance levels (`AAL1`, `AAL2`, `AAL3`)

Olivares AI tracks session assurance separately from RBAC permissions:

| Level | How it is reached | Notes |
|---|---|---|
| `AAL1` | Password sign-in (and TOTP login) | TOTP adds a second factor to the session's `amr` while remaining `AAL1` in the AAL algebra; it never substitutes for `AAL3`. |
| `AAL2` | Verified federated SSO assertion (OIDC/SAML, Business) | Capped at `AAL2` based on the selected provider's verified assertion and operator-owned mapping. |
| `AAL3` | WebAuthn passkey authentication or passkey sign-in | `POST /v1/auth/webauthn/authenticate` elevates the calling session to `AAL3`; `POST /v1/auth/webauthn/sign-in` issues a session carrying passkey step-up for 15 minutes. |

Inspect your current session's step-up policy and satisfaction state at any time via `GET /v1/auth/whoami` (`admin_step_up` and `step_up_satisfied`).

## 2. Enable WebAuthn passkeys and TOTP

### Register WebAuthn passkeys

Browsers only run WebAuthn passkeys on a **host name** (never a raw IP address). Front your server with a trusted TLS hostname before requiring passkeys; see [self-hosting](/how-to/self-hosting/).

1. Open **Settings → Sign-in and security** (or call `POST /v1/auth/webauthn/register/options` followed by `POST /v1/auth/webauthn/register`).
2. Registering a **first** passkey requires a session that has used a second factor or confirmed the password (`POST /v1/auth/confirm-password`); otherwise the API answers `403 password_confirmation_required`. Registering **additional** passkeys requires step-up.
3. List or remove registered passkeys via `GET /v1/auth/webauthn/credentials` and `DELETE /v1/auth/webauthn/credentials/{id}` (step-up required).

If an administrator loses all registered passkeys, use the host-local recovery command on the server:

```bash
olivares admin recover --email admin@example.com --actor "secops@example.com" --reason "recover locked administrator"
```

This removes the person's passkeys and ends their sessions so they can sign in and register a new passkey.

### Enroll TOTP and enforce administrator TOTP policy

1. Start enrollment from **Settings → Sign-in and security** or `POST /v1/auth/totp/enrol` (returns the secret and QR code once).
2. Activate the factor with `POST /v1/auth/totp/activate`, which verifies the first code and reveals **10 single-use recovery codes** once.
3. Require all administrators to enroll a TOTP factor before completing password login via `PUT /v1/auth/totp/policy` (requires system administration authority and an `AAL3` session). Read the current policy via `GET /v1/auth/totp/policy`.
4. Removing a TOTP factor (`DELETE /v1/auth/totp`) also requires an `AAL3` session.

For host-local password recovery, use `olivares admin password` (and `olivares admin passwordless` to list active accounts without a password).

## 3. Enforce step-up for privileged console actions

Administrative step-up is configured under **Settings → Sign-in and security** or via `GET /v1/auth/step-up-policy` and `PUT /v1/auth/step-up-policy`:

| Policy value | Meaning |
|---|---|
| `none` | No saved requirement. While unsaved (`default: true`), role changes, member removals, invitations, passkey changes, and changing this setting still ask an administrator who holds a passkey valid for the current hostname (`default_asks: passkey`). |
| `totp` | Privileged administrative actions require a TOTP or recovery-code step-up (`POST /v1/auth/totp/step-up`). |
| `passkey` | Privileged administrative actions require a WebAuthn passkey step-up (`AAL3`, `POST /v1/auth/webauthn/authenticate`). |

Two safety rules govern `PUT /v1/auth/step-up-policy`:

- **Lowering or disabling** the policy requires the caller's session to satisfy the **current** level (`403 step_up_required` otherwise).
- **Raising** the policy requires the caller's session to satisfy the **new** level.
- **Public exposure and address changes**: enabling managed public exposure requires `admin_step_up` to be `totp` or `passkey`, and changing the console address refuses if `passkey` step-up is active and no active system administrator holds a passkey for the new relying party (`rpId`).

### Privileged actions gated by step-up and `AAL3`

When step-up is missing or stale, the engine refuses before executing the handler with `403 step_up_required` (repeat the ceremony and retry):

- **License and server configuration**: license activation (`POST /v1/console/license/activate`), SSO configuration (Olivares AI Business), server certificates, module selection, and OS account bindings.
- **Secrets and connectors**: vault secret operations and secret-bearing connector connectivity tests (which require `AAL3` step-up).
- **People and organization**: inviting people (`POST /v1/onboard`, `DELETE /v1/invites/{id}`), changing roles, resetting member passwords (`POST /v1/members/{id}/password`), suspending or reactivating members (`POST /v1/members/{id}/suspend`, `reactivate`), removing members (`DELETE /v1/members/{id}`), and creating or reparenting workspaces/departments (departments: Olivares AI Business) (`POST /v1/workspaces`, `PUT /v1/workspaces/{id}/parent`).
- **API tokens, groups, and grants**: issuing or rotating an API token that can administer (`POST /v1/tokens`, `POST /v1/tokens/{id}/rotate`) or exchanging your session for one (`POST /v1/auth/token-exchange`); in Olivares AI Business also giving a group a role or a member (`PUT /v1/groups/{id}/role`, `PUT /v1/groups/{id}/members/{user_id}`), creating a grant that can administer, editing a custom role or permission group, sharing a vault, creating, changing, or removing a person over SCIM, and publishing, rolling back, or disabling a Cedar policy. An API token already issued acts within its role.
- **Human-in-the-loop approvals**: critical actions and re-enabling the emergency stop require two-person approval with server-side separation of duty (the identity that opened a request cannot decide it) and time-boxed expiry; see [govern and approve](/how-to/govern-and-approve/).

### Elevate a session for step-up

- **Passkey (`AAL3`)**: request options from `POST /v1/auth/webauthn/authenticate/options`, complete the WebAuthn assertion, and submit to `POST /v1/auth/webauthn/authenticate`.
- **TOTP**: submit a current authenticator code or unused recovery code to `POST /v1/auth/totp/step-up`.

## 4. Verify assurance records in the audit log

Every passkey registration, removal, recovery, TOTP activation, policy change, and step-up refusal is recorded in the append-only, Ed25519-signed audit ledger:

```bash
# List recent audit events
olivares audit ls

# Verify the cryptographic chain and signed checkpoints
olivares audit verify
```

You can also query system audit events over the API (`GET /v1/audit/system?action=<action>`) for specific assurance actions:

- `auth.webauthn.register`, `auth.webauthn.unregister`, `auth.webauthn.recover`, `auth.webauthn.rename`
- `auth.totp.activate`, `auth.totp.recovery_used`, `auth.totp.reset`, `auth.totp.policy`
- Step-up refusals (`403 step_up_required`), recorded as deny evidence with `precondition: step_up_required`.

## Related guides

- [Harden a deployment](/how-to/security-hardening/)
- [Govern and approve (human-in-the-loop)](/how-to/govern-and-approve/)
