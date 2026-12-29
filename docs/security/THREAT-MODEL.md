<!-- SPDX-FileCopyrightText: 2026 Olivares AI -->
<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# Olivares AI Security Architecture and Threat Model

This document is the engineering threat model for **Olivares AI**, a self-hosted control plane and confined runtime for AI coding tools and agents. It defines the system's trust boundaries, protected assets, concrete threat scenarios and mitigations, explicit out-of-scope boundaries, and vulnerability reporting process.

For the specialized threat model covering signed third-party connector plugins, see [`docs/security/PLUGIN-CONFINEMENT-THREAT-MODEL.md`](PLUGIN-CONFINEMENT-THREAT-MODEL.md). For operational network isolation details, supported host requirements, and release verification, see [`SECURITY.md`](../../SECURITY.md).

---

## 1. System Architecture and Trust Boundaries

Olivares AI runs on customer-controlled Linux infrastructure (`amd64` or `arm64`). The engine (`olivares`) acts as the control plane, policy enforcement point (PEP), credential custodian, and audit ledger. Agent sessions run as isolated child processes or rootless containers behind a per-session egress proxy.

```text
  OPERATOR / CLIENT                          OLIVARES AI ENGINE (Go)
  ┌────────────────────────┐   TB1 (HTTPS)   ┌──────────────────────────────────────────┐
  │ Browser / CLI / API    │ ──────────────▶ │ AuthN (opaque tokens) · RBAC / Cedar     │
  │ (no default creds)     │                 │ Sealed secret store · Policy Engine (PEP)│
  └────────────────────────┘                 │ Append-only hash-chained audit ledger    │
                                             └───────────┬──────────────────┬───────────┘
                                                         │ TB5 (write-path  │ TB2 (OS boundary:
  HOST / EDGE COLLECTORS                     ┌───────────▼──────────┐       │ namespaces, Landlock,
  ┌────────────────────────┐   TB6 (mTLS /   │ SQLite / PostgreSQL  │       │ seccomp, SELinux/AA4)
  │ OTLP · Audit · eBPF    │   TLS >= 1.2)   │ (redacted relations) │       ▼
  │ (push-only, no listen) │ ──────────────▶ └──────────────────────┘  ┌─────────────────────────┐
  └────────────────────────┘                                           │ Confined Agent Session  │
                                                                       │ (stand-in token only,   │
  EXTERNAL UPSTREAMS                         ┌──────────────────────┐  │  zero real keys in env) │
  ┌────────────────────────┐   TB4 (HTTPS    │ Per-Session Egress   │◀─┴─────────────────────────┘
  │ LLM APIs · MCP Servers │ ◀────────────── │ Proxy & Hook Relay   │  TB3 (loopback/metadata
  │ SIEM · WORM Archive    │   key swap +    │ (CONNECT / TLS swap) │       blocked; deny-closed)
  └────────────────────────┘   scrubbing)    └──────────────────────┘
```

### Trust Boundaries

| ID | Boundary | Crossing Data & Control | Primary Enforcement |
|---|---|---|---|
| **TB1** | **Operator / Browser / CLI → Engine** | Authentication, session steering, admin config, API calls on port `8443` | TLS, opaque revocable bearer tokens (no JWTs), one-time first-boot setup token (no default credentials), RBAC + narrowing-only ABAC/Cedar |
| **TB2** | **Engine → Confined Agent Session Process** | Process spawn, workspace filesystem mounts, terminal PTY, environment variables | Linux user & network namespaces, Landlock filesystem confinement, seccomp-BPF filter (`modules/sessions/egress/seccomp_linux.go`), SELinux `olivares_t` / AppArmor 4 / rootless container (`--cap-drop=ALL`, `no-new-privileges`, read-only rootfs); fail-closed on unsupported hosts |
| **TB3** | **Confined Session → Per-Session Egress Proxy & Relays** | Outbound HTTP/HTTPS/TUN traffic, Claude Code hook calls, MCP `tools/call` requests | Dial-time blocking of host loopback, server IPs, container bridges, and cloud metadata (`169.254.169.254`, `fd00:ec2::254`, `fd00:ec2::23`, `fd20:ce::254`, `fd00:c1::a9fe:a9fe`, `fd00:a9fe:a9fe::1`, `fd00:42::42`, `100.100.100.200`, `100.96.0.96`, `168.63.129.16`, `192.0.0.192`); deny-closed hook PEP and MCP `tools/call` gate |
| **TB4** | **Egress Proxy / Engine → External LLM & MCP Upstreams** | Model API requests, MCP tool calls, `git_read` fetches, SIEM/WORM exports | Key substitution (`olivares-session-...` → real key) only on exact bound host/port after verifying CONNECT authority, TLS SNI, and HTTP `Host`; response scrubbing |
| **TB5** | **Engine → Persistent Store** | Session metadata, access-map relations, sealed secrets, audit ledger | Write-path redaction/hashing of sensitive fields; sealed store for provider keys and secrets; append-only hash-chained ledger with Ed25519-signed checkpoints |
| **TB6** | **Host & Edge Collectors → Engine** | Out-of-band OTLP, database/cloud audit trails, eBPF (`CAP_BPF`/`CAP_PERFMON`) telemetry | Push-only architecture (no inbound collector listener); TLS ≥ 1.2 fail-closed + bearer token or verified-client-cert mTLS |

---

## 2. Assets Protected

| Asset | Why It Is Sensitive | Protection Controls |
|---|---|---|
| **Provider API Keys & OAuth Tokens** | Direct financial and data-access exposure if exfiltrated by prompt injection or a rogue tool | Held in the engine's sealed store; never injected into session environment variables or written to logs/transcripts/backups; sessions receive a random per-launch stand-in token (`olivares-session-...`) |
| **Granted Session Secrets (`SecretDoor`) & Connections** | Access to internal APIs, SSH hosts, and databases | Engine-held credentials with live grant re-checks, host-bound proxy substitution, response scrubbing, and full audit logging without secret values |
| **Source Repositories & Workspaces** | Intellectual property and production code integrity | Landlock read/write scoping to granted roots; `git_read` mints short-lived `contents:read` tokens revoked at session end; Git publication requires explicit approval |
| **MCP Tool Schemas & Credentials** | Compromised or mutated tool definitions can hijack agent behavior ("rug-pull") | Admin-managed `mcp-gateway` isolated from user tool configs; deny-closed `tools/call` gate; MCP tool digest pinning and threat-intel feeds in Business |
| **Audit Ledger Integrity** | Silent alteration would invalidate forensic and compliance evidence | Append-only hash-chained ledger with Ed25519-signed checkpoints; `olivares audit verify` in every edition; tree proofs, WORM archive, and SIEM/OTLP push in Business |
| **Signed Offline Licenses & Signing Keys** | Forgery would bypass edition gates; key theft would allow forged checkpoints | Ed25519 offline license verification; operator-supplied signing keys (`A3`) and external KMS (CMEK/BYOK/HYOK) support in Business |

---

## 3. Concrete Threat Scenarios and Mitigations

| ID | Threat Scenario | Attack Vector | Mitigations in Olivares AI |
|---|---|---|---|
| **T1** | **Prompt injection attempting environment-variable or credential exfiltration** | Untrusted repository content or tool output instructs the agent to dump `env`, read config files, or `curl` API keys to an attacker server | **Zero real keys in session env:** the session receives only a random per-launch token (`olivares-session-...`). The per-session egress proxy substitutes the real provider key (or `SecretDoor` secret) only on the bound upstream's exact host and port after verifying CONNECT authority, TLS SNI, and decrypted HTTP `Host` (with launch-pinned DNS). On the bound upstream, a request with a foreign key or the `TRACE` method is refused with `403`. On every declared HTTPS endpoint and in plain HTTP, so is a request that carries the session token to another host or in a URL. A refused credential is recorded without its value. The proxy does not decrypt a tunnel to a host that is not declared; the session token has no value there. Responses echoing the key (raw, base64, or URL-encoded) are scrubbed back to the stand-in token. |
| **T2** | **Rogue subprocess escaping workspace or pivoting to the host** | Malicious build script, MCP stdio companion, or tool attempts to access host loopback services, cloud metadata, `ssh-agent`/Docker sockets, or `/etc` | **OS-level confinement (fail-closed):** every native session and folder terminal runs in its own Linux user and network namespace with Landlock filesystem confinement and a seccomp-BPF filter (`modules/sessions/egress/seccomp_linux.go`) that denies `AF_UNIX` `socket` creation (allowing only connected `socketpair` IPC), `setns`, `unshare`, namespace `clone`/`clone3`, `ptrace`, `process_vm_readv`/`writev`, `pidfd_getfd`, and `io_uring`. Egress blocks host loopback, server interface IPs, container bridges, and cloud metadata at dial time (refreshed every second). Container sessions (`isolation=container`) enforce read-only rootfs, `--cap-drop=ALL`, and `no-new-privileges`; Server appliances confine the engine in SELinux domain `olivares_t` and hosts use the AppArmor 4 session profile. |
| **T3** | **MCP rug-pull / tool schema drift** | A remote or third-party MCP server silently alters a tool's description or input schema after initial approval to inject instructions or exfiltrate arguments | **Gateway isolation & digest pinning:** administrator-managed MCP servers run through `mcp-gateway`, separate from individual tool configs. Every `tools/call` passes through a deny-closed gate. In **Olivares AI Business**, `ent:tool-pinning` pins admitted MCP tool schemas by digest and blocks or alerts on schema drift, paired with `ent:threatintel` and the AI runtime security firewall (`ent:content-firewall`). |
| **T4** | **Audit ledger tampering or repudiation** | An attacker or insider attempts to delete or rewrite local audit records to hide unauthorized agent actions | **Cryptographic tamper-evidence + immutable export:** every event is appended to a hash-chained ledger with Ed25519-signed checkpoints. Any operator can verify chain integrity locally with `olivares audit verify` (`GET /v1/audit/verify`). In **Olivares AI Business**, cryptographic tree proofs (`olivares audit tree prove` / `verify`), legal hold, and automated export to external **WORM** storage (e.g., S3 Object Lock) and SIEM/OTLP collectors ensure tampering on the local host cannot erase off-box evidence. |
| **T5** | **Incomplete account offboarding / stale credentials** | A departing employee or decommissioned non-human identity retains active tokens or session access | **Immediate server-side revocation:** Olivares AI uses opaque bearer tokens rather than self-contained JWTs; revoking a token or removing a local user immediately terminates their active sessions while preserving workspace files. In **Olivares AI Business**, inbound SCIM 2.0 and directory sync (`LDAP`/`AD`/`OIDC`/`SAML`) revoke a leaver's access in a single act. Rotating, offboarding, and finalizing the offboard of stored non-human identities (`M7`) remains available even without an active license in Engineer and Business builds so remediation is never blocked. |
| **T6** | **Supply-chain compromise or binary tampering** | Tampered release binary, poisoned dependency, or unverified container base image | **Verifiable build provenance:** releases are signed with **Cosign / Sigstore**, accompanied by **Syft SBOM** attestations, **OpenVEX** reachability documents, and **SLSA Build L3** provenance, all verifiable offline via `scripts/verify-release.sh`. Container images use digest-pinned minimal non-root bases (AlmaLinux 10; UBI 9 minimal for STIG). CI gates every change with `govulncheck` reachability analysis and secret scanning. |

---

## 4. Out-of-Scope and Shared Responsibility Boundaries

Stating what the threat model does **not** cover is essential for accurate risk assessment:

- **Compromised host root, kernel 0-days, or database superuser:** A host-level root compromise or kernel exploit can bypass Linux namespaces, Landlock, and seccomp, and can alter local SQLite/PostgreSQL state prior to checkpointing. Mitigate by hardening the host OS, running the SELinux `olivares_t` / AppArmor 4 profiles, and exporting the audit ledger to an external WORM/SIEM destination the host cannot modify.
- **Physical access and hardware side channels:** Physical attacks and CPU/cache timing side channels are outside the software boundary.
- **Network destinations of a session:** Apart from the blocked server, container, link-local and metadata addresses, Olivares AI does not limit which hosts a session reaches. Your router, firewall and DNS decide that, and data that a session can read can leave through any destination they allow.
- **Upstream LLM provider and third-party SaaS policies:** Once an authorized request leaves the per-session egress proxy for a configured model API or external webhook/SIEM, Olivares AI does not control how that third party logs, retains, or forwards the payload.
- **Non-Linux hosts:** Native OS confinement (namespaces, Landlock, seccomp) requires Linux (`amd64` or `arm64`). Sessions refuse to launch on hosts that cannot provide this boundary.
- **Third-party dependency vulnerabilities:** Vulnerabilities in upstream dependencies are reported upstream and tracked via `govulncheck` and OpenVEX attestations.

---

## 5. Vulnerability Reporting

Report suspected vulnerabilities privately to **security@olivares.ai** (or via `https://olivares.ai/.well-known/security.txt`). Do **not** open a public issue, pull request, or discussion for a security flaw.

See [`SECURITY.md`](../../SECURITY.md) for PGP key instructions, coordinated disclosure terms, safe harbor, supported versions, and remediation targets (72-hour critical advisory target; 7-day critical / 14-day high / 30-day medium patched release targets).
