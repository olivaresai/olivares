---
title: "Harden a deployment"
description: >-
  Operator steps to run Olivares AI securely: keep the secure defaults, govern
  destructive actions with human-in-the-loop approvals, verify a release before
  running it, and keep your evidence off-box. Defensive posture, by design.
---

This is the **operator's hardening guide**: the concrete steps to run the
server securely. It sits *on top of* the explanatory pages: the
[security model](/explanation/security/security-model/) and
[threat model](/explanation/security/threat-model/) explain the assets, trust
boundaries and why the posture is what it is. This page is the *how*.

:::note[Defensive by design]
Olivares AI is a defensive product. It helps you **govern your own estate**; it is not
a command-and-control framework and does not scan anyone else's credentials. Reading the
access map is a privileged, tenant-scoped, **audited** action (admin role and up, never
the lowest viewer). This guide hardens the deployment: it does not teach you to map an
estate you do not own.
:::

## 1. Keep the secure defaults

A fresh install is secure by default. The job here is mostly *not weakening* it.

| Default | Keep it because | Operator action |
|---|---|---|
| **No default credentials** | The #1 self-hosted footgun. First boot mints a **one-time, single-use setup token**; you create the first administrator with it. | Read the token from the boot output (or container logs), create the admin, then it is consumed. Never bake a credential into an image. |
| **TLS on by default** | The collector→core and user→panel channels carry sensitive metadata. | Leave TLS on. `--insecure` (plaintext) is **localhost development only**, never on an exposed bind. Behind a proxy that terminates TLS, a container can serve plain HTTP on a network that only the proxy shares ([how](/how-to/docker-deployment/#the-proxy-runs-in-a-container)). |
| **The bind is not the protection** | The engine binds **every interface** by default: it is a server. What protects it is TLS on, no default credentials and a single-use setup token: none of which depends on the bind. | Restrict it **deliberately** when you want to: `--listen 127.0.0.1:8443` for the binary, `OLIVARES_BIND=127.0.0.1` for the Compose stack. Front it with your own ingress/TLS for a certificate browsers trust and a host name passkeys accept: see [self-hosting](/how-to/self-hosting/). |
| **No telemetry-home** | A security tool that phones home is a liability. | No action. With Olivares AI Engineer or Olivares AI Business bought online, leave `licenses.olivares.ai` reachable: the server renews its license there within about a minute of each start. |

Every dangerous departure from the defaults is a **named, explicit opt-in** (for
example the development plaintext flag, or allowing a privileged database role). If you
did not set one, it is off. The full secure-defaults posture and the cryptographic
guarantees of the audit ledger are in the [security model](/explanation/security/security-model/).

### Sign-in and security settings

Open **Settings → Sign-in** to see sign-in methods, the engine's
session lifetime, the administrative step-up policy and your registered passkeys.
The session lifetime is read-only; refreshing a session renews its expiry.
Register or rename your passkeys and enroll an authenticator app on this page.
System administrators can change the existing step-up and authenticator policies;
other users see the step-up requirement without an editing control. Requiring a
passkey or authenticator code first requires proof that your session can use it.
Until you choose, role changes, member removals, invitations, adding or deleting
a passkey and the step-up setting ask an administrator who has a passkey that works
at this address for it. That is a confirmation, not a barrier: only choosing
**Passkey** stops a stolen or unattended session.
Use **Manage identity providers** to configure single sign-on.

A registered passkey also signs you in: the login page offers **Use a passkey** at any
address that is a host name (a browser runs no passkey at an IP address). The passkey
must verify you with its PIN or biometric, and that sign-in counts as the passkey proof
that **Passkey** as the extra check asks, for 15 minutes.

### Mutual TLS for remote collectors

The edge collector is an Olivares AI Business feature; an Olivares AI Community build refuses `olivares collector`. The `--grpc-client-ca` flag below is set on the core.

In the distributed topology, edge collectors push observations to the core over
verified-client-cert **mutual TLS**. Turn it on by giving the core a client CA so it
**requires and verifies** a client certificate:

```bash
./bin/olivares serve \
  --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444 \
  --grpc-client-ca /path/to/collector-ca.pem \
  --data-dir /var/lib/olivares
```

Collectors run on **your** infrastructure with **no inbound listener** (a pure push
model), so they add no open ports to your production hosts. Protect and back up the
data directory (restrictive permissions). It holds the audit signing key and TLS
material. Keep an off-box copy of the audit public key.
If somebody may have read this directory,
[replace its keys](/how-to/replace-the-keys-of-a-server/).

## 2. Govern destructive actions with human-in-the-loop approvals

The server is governed by a **deny-by-default** authorization core (RBAC, with an
optional restrict-only Cedar/OPA policy decision point that can only *take access away*,
never widen it). For the model (roles, the policy seam, and the recorded-decisions
guarantee) see [govern and approve](/how-to/govern-and-approve/). The operational steps:

1. **Wire the approval gate.** Any module action that would mutate your infrastructure
   (a deployment apply, an orchestration fire, a voice open) passes through a
   human-in-the-loop approval gate that opens a governed approval bound to the exact
   plan, deny-closed and time-boxed. It is enabled by providing the bridge's
   configuration; without it, those actions stay deny-closed.
2. **Use a dedicated approver service account, never a human's.** The component that
   *opens* approvals must run as its **own service account that is never in the approver
   pool**. Separation of duty is enforced engine-side: the identity that opened a request
   cannot decide it, and a system token cannot approve at all. If the opener's account is
   also an approver, you create a liveness deadlock, so keep them separate.
3. **Approvers decide, the ledger remembers.** An authorized human approves or rejects;
   the decision is appended to the tamper-evident ledger with the real actor in the same
   transaction. An expired request can never receive a binding decision. You cannot make
   a governed change the ledger silently forgets.

The approval routes live under the governance module's namespace and are subject to the
same deny-by-default RBAC and per-read auditing as everything else.

## 3. Verify a release before you run it

Olivares AI runs with access to your hosts and credentials, so prove a release is the one the project published
before you run it. The full chain (signature over the checksums, SLSA provenance, SBOM
and OpenVEX attestations, online keyless or fully offline) is in
[verify what you downloaded](/how-to/verify-a-release/).

:::caution[`curl | sh`, or download first]
The install script checks what it installs. Nothing checks the script itself before it runs. When
your policy needs that check, download the artifacts, **verify them**, and only then run them.
Deploy container images and the Helm chart **by digest**, never by a mutable tag.
:::

## 4. Keep your evidence, and your data, at your perimeter

- **Export the ledger off-box.** The append-only, hash-chained, Ed25519-signed audit
  ledger is exposed as an authenticated **pull** export in several SIEM formats, so your
  SIEM or WORM store keeps an immutable copy that re-verifies the chain offline. The
  off-box copy is the real control against a fully compromised host: see
  forward audit to Splunk (Olivares AI Business).
- **Know what leaves your network.** The collectors run on your infrastructure, and the access map keeps **relations, never payloads, secrets or PII**. There is no mandatory telemetry. Olivares AI Community never calls Olivares AI. Olivares AI Engineer and Olivares AI Business bought online renew their license with `licenses.olivares.ai`, and an Olivares AI Enterprise contract can include a license that needs no call. [What leaves your network](/explanation/security/security-model/#self-hosted-what-crosses-the-customer-perimeter) lists every case. This describes the architecture and your configuration; it is **not a guarantee**.
- **The AI tools' release check is off unless you turn it on.** With
  `OLIVARES_TOOL_RELEASE_CHECK=true`, a served engine asks the release channel of each AI
  tool installed on it for its newest version, at boot and then every 6 hours, so the AI
  tools page can say «Update to x». Each check is an HTTPS `GET` (for Codex and Ollama also
  a `HEAD` that asks the archive's size) with the installer's user agent and nothing else:
  no token, no install id, no Olivares AI version. The hosts are the vendors' own:
  `downloads.claude.ai` (Claude Code), `x.ai` (Grok Build), `cursor.com` (Cursor CLI), and
  `api.github.com` and `github.com` for the tools published as GitHub releases (Codex,
  OpenCode, Ollama), which redirect Codex's and Ollama's reads to
  `release-assets.githubusercontent.com`. Antigravity is not asked: its version is the one
  the server's own release carries from the ACP Registry, so it moves when the server is
  updated. The source address and
  the set of channels asked still tell each vendor that this host runs Olivares AI and which
  tools it has. Leave it unset on an air-gapped or egress-monitored network: then the
  engine asks nothing, and «Update» stays in each tool's menu for an administrator to
  plan by hand.

## Related

- [Security model](/explanation/security/security-model/): privilege, tenant scoping, self-audit, minimal-data.
- [Threat model](/explanation/security/threat-model/): assets, trust boundaries, and what each coverage tier can attest.
- [Govern and approve](/how-to/govern-and-approve/): the RBAC/PDP model and the approval workflow in depth.
- [Verify what you downloaded](/how-to/verify-a-release/): the full release-verification chain.
- [Self-hosting](/how-to/self-hosting/) and [air-gap install](/how-to/air-gap-install/): the deployment topologies.
