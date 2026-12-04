# Security Policy

Olivares AI runs on hosts you operate and connects your people to the AI tools they use. A flaw in it can become a flaw in the systems it connects, so we hold the bar high by design and we want to hear about problems quickly. Thank you for helping keep it safe.

## Reporting a vulnerability

Report security issues privately to **security@olivares.ai**. Please do **not** open a public issue, pull request, or discussion for a suspected vulnerability.

Include where you can:

- A clear description of the issue and its impact.
- Affected component(s) and version / commit (`olivares version`).
- Steps to reproduce, a minimal proof of concept, and relevant configuration.
- Any suggested remediation.

If you wish to encrypt your report, request our PGP key at the same address before sending details.

This contact is also published machine-readably as an [RFC 9116](https://www.rfc-editor.org/rfc/rfc9116) `security.txt`, served at `https://olivares.ai/.well-known/security.txt`. No PGP key is published yet, so that file advertises no `Encryption` field: request the key as above.

## Coordinated disclosure

We follow coordinated disclosure and operate under a good-faith safe harbor: to the extent permitted by applicable law, we will not pursue or support legal action against researchers who act in good faith, stay within the scope below, and give us a reasonable chance to fix the issue before going public. This safe harbor is a unilateral statement by Olivares AI about its own conduct: it binds no one else (not a customer whose deployment you probe, not a hosting or cloud provider, and not a public authority), and it authorizes nothing against systems you do not own or lack permission to test.

- **Acknowledgement:** within 3 business days.
- **Initial assessment / triage:** within 10 business days.
- **Coordinated disclosure window:** up to 90 days from acknowledgement, shortened when a fix ships earlier or extended by mutual agreement for complex issues.

These timeframes are **targets of a single-maintainer project, not contractual commitments**: they are not an SLA, they create no right or remedy for anyone, and missing one is not a breach of any agreement.

We will keep you updated through triage and fix, and we are glad to credit reporters in the release notes unless you prefer to remain anonymous.

## Supported versions

Security fixes are applied to the `main` branch and ship as the next signed release (`1.x` maintenance and security patch releases). Each release's cut date is in its own [`CHANGELOG.md`](CHANGELOG.md) section.

| Version | Supported |
|---|---|
| `main` (development) | Yes |
| The latest published release | Yes: a fix ships in the next release |
| Earlier releases | No: upgrade to the latest release |

This table grows into a real support matrix as releases accumulate.

## Session network isolation

A Claude Code, Codex or OpenCode session bound to a provider key, and an OpenCode
session on the tool's own sign-in, runs in its own user and network namespace with only
loopback. Its traffic leaves through a per-session smokescreen
proxy outside that namespace, which allows only the exact host and port of the key's
endpoint. The session reaches that endpoint or it does not start: a failed namespace,
seccomp or Landlock setup refuses the launch before the tool runs.

An OpenCode session on its own sign-in is held to its sign-in's hosts: `opencode.ai`
for OpenCode Zen and Go, `chatgpt.com` and `auth.openai.com` for ChatGPT, and OpenCode's
model catalog at `models.opencode.ai`. The model the launch names, or the one the
account's OpenCode configuration sets, chooses the sign-in. A launch whose model names
another provider, or that names none and whose configuration sets none Olivares AI can
read, does not start, and says so. OpenCode's own local server is reached directly on
one pinned loopback port, which the proxy environment exempts by host and port.
A package registry is reached only when the provider profile declares it.

Like every isolated session, these OpenCode sessions do not start under container
isolation, on an engine that is not Linux, or on a host that does not allow
unprivileged user and network namespaces and Landlock.

**Other sessions are not network-isolated yet.** Grok Build sessions, account-login
sessions of other tools and Claude Code sessions routed through the engine's
inference gateway can reach any host the network permits.
Provider binding still configures those tools to use the bound provider; it does not
stop a child process from connecting elsewhere.
Beyond these boundaries the network is your organization's: its router, firewall, DNS and
Linux, not Olivares AI, decide which addresses a session reaches, and
[Network destinations per tool](https://docs.olivares.ai/reference/network-destinations/) lists
what each tool needs.

For Codex, Grok Build and OpenCode, an inventory has been taken.
In one test turn bound to a synthetic provider at a local TLS endpoint, plus 12 seconds
of background work, each tool's process tree sent HTTP requests and opened TCP
connections only to that endpoint. Each trusted the endpoint's certificate authority
through the trust variables the boundary uses:

| Tool | Requests to the bound endpoint |
| --- | --- |
| Codex 0.160.1, OpenAI key | inference |
| Grok Build 1.0.13, xAI key | model list, key check, inference |
| OpenCode 1.18.34, local model | inference |

OpenCode on an Anthropic key requested only the vendor's API host. Without the models
base URL that the launch sets, Grok Build also contacted its vendor's chat proxy.
The inventory does not cover UDP or DNS, connections shorter than its 50 ms sampling,
the vendors' default endpoints, resumed sessions or long-running background work.
Codex joined the boundary after its turn passed inside the namespace, with its
seccomp and Landlock filters, while the proxy refused a second loopback host and a
public host. OpenCode joined it after an own-login session on OpenCode 1.19.4 answered
behind the proxy in its namespace while a request to another public host was refused;
record-bound OpenCode turns rest on the inventory above. Grok Build sessions can still
reach any host the network permits; Grok Build joins the boundary once the same turn
has passed.

How the boundary works:

- DNS is resolved once per launch and pinned; a resume or relaunch resolves again.
  Failover uses only addresses pinned at launch, each rechecked by smokescreen.
  Inherited proxy settings cannot widen the policy.
- HTTPS CONNECT terminates TLS at the proxy, which checks SNI and every HTTP authority
  before forwarding and verifies upstream certificates with the engine's trust roots.
  The tool receives only a per-launch CA certificate, through its private scratch
  directory and standard trust variables; the CA signing key stays in engine memory
  and no system trust store changes.
- The tool and its descendants keep the filesystem Landlock policy and receive a
  seccomp filter that denies host Unix sockets, other socket families, namespace
  changes, descriptor theft and io_uring. IP sockets work inside the namespace;
  anonymous stream socket pairs remain available for subprocess IPC.
- Hook and session MCP endpoints use an HTTP relay with exact path checks and no
  CONNECT access to the engine API. Managed stdio companions inherit the session's
  policy. Operator-configured remote MCP services are engine operations outside it.

A bound Claude Code or Codex session cannot reach any other host: git remotes,
package registries, pages fetched by the tool and SSH included, so such a session
cannot use a `git_read` binding. It cannot reach host Unix
sockets such as ssh-agent, gpg-agent or the Docker socket. Clients that pin
certificates, speak only HTTP/2 or upgrade the protocol (WebSocket) are refused.
The provider's endpoint accepts any key, so the proxy forwards only the session's
own: a request whose `Authorization` bearer, `X-Api-Key` or `Api-Key` header carries
another key is refused with 403 before it is forwarded, and the refusal is recorded
once per host and header as a finding on the session, without the value. A request
with no key header is forwarded unchanged. This covers Claude Code and Codex sessions
on an Anthropic, OpenAI or OpenAI-compatible key. A key in a query string, a body or
another header is not checked. An allowed upstream can
itself forward data elsewhere, and a request that carries the session's own key reaches
the provider's own services; this boundary does not constrain them.

Requirements: Linux amd64 or arm64 with Landlock and unprivileged user and network
namespaces.

- The systemd units shipped in the packages allow exactly five namespace types
  (`RestrictNamespaces=user net mnt pid ipc`), with the `mount` system call: those two, a
  mount namespace, and a PID and an IPC namespace. The last two are for the private view
  of processes: on a server of two or more people every session, terminal, SFTP session,
  Git command and MCP server runs in its own PID and IPC namespace, where it sees only its
  own processes, and a child that cannot be given that view is not started. In those
  namespaces its first process mounts a `/proc` of its PID namespace, an empty `tmpfs` on
  `/dev/shm` and a `devpts` instance on `/dev/pts`, so another person's processes, shared
  memory files and terminal devices are not in its view. Each person has one temporary
  directory there, shared by that person's sessions and terminals and never given to another
  person (the engine keeps it by person, in memory; 0700; removed when the person's last session
  and terminal end). A child with no network boundary of its own, which may make unix sockets,
  also gets an empty `tmpfs` over the root of the confined children's temporary directories,
  with its person's directory and what its launch hands it (its folder, what its confinement
  grants, its program) bound back at its own path, and its person's directory at `/tmp`:
  Landlock does not govern a connection to a socket at a path, so the sockets another person's
  tools made in that person's temporary directory are kept out of view. From Landlock ABI 6 an
  abstract unix socket is kept to the child that bound it; below, the child's confinement
  reason says it is not. An SFTP session is refused every unix socket (`socket` and `socketpair` for
  `AF_UNIX`, `io_uring` and `pidfd_getfd`, by a seccomp filter): it needs none. seccomp
  cannot judge a `connect` by the path it names, since it sees the call's registers, not
  the address they point to. The session helper uses `mount`
  only inside its own user and mount namespace, to keep a folder's Git hooks and configuration
  read-only and to cover the runtime directory of the engine's user, where its user
  manager listens (its D-Bus bus, when the host has one, and its own private socket,
  `systemd/private`), with an empty read-only filesystem (Landlock does not govern a
  connection to a socket at a path, and a unit started through either socket would run
  outside the child's confinement); every confined child gets that, and a child that must
  be confined is not started on a host that cannot give it (`olivares doctor` reports it
  under `session-confinement`). The engine itself holds no
  capability, so a mount outside that namespace fails. The units set neither
  `ProtectKernelTunables=` nor `ProtectKernelLogs=`, which cover entries of `/proc`: what that
  gives up and what keeps the rest is measured in
  [the section below](#what-a-sessions-own-view-of-processes-changes-in-each-deployment).
- On kernels with AppArmor's unprivileged user namespace restriction, the deb also
  installs and loads `/etc/apparmor.d/usr.bin.olivares` for `/usr/bin/olivares`.
  It permits `userns` with an otherwise unconfined profile, without changing the
  host's global restriction. Package removal unloads and removes this profile.
  Hosts without that kernel restriction keep their existing AppArmor policy, and so does
  a container, which has no AppArmor filesystem: the host's policy applies there.
- Docker Compose uses `deploy/seccomp/olivares-sessions.json`: Docker's default
  profile plus those five namespace types (`clone` with a new UTS or cgroup namespace
  stays denied), the masked `setns`, `unshare`, `pivot_root` and `umount2(MNT_DETACH)`
  calls of the session network router (`pasta` and `slirp4netns`), and the `mount`
  system call in four forms only: with the bind flag, with the private-propagation flag,
  with `MS_REC|MS_UNBINDABLE` (`pasta`'s mount-tree isolation), and of a new filesystem
  mounted `nosuid` with no other flag than `ro`, `nodev` and `noexec` (the flags of a
  `/proc`, a `/dev/shm` and a `/dev/pts` of a session's own, and of the empty read-only
  `tmpfs` `pasta` pivots its daemon into). The profile cannot tell which filesystem a
  mount creates, so any that a user namespace may mount passes in that fourth form. A
  new filesystem that honors set-user-ID programs (with or without `ro`), a remount of a
  filesystem and a move stay denied (the container drops every capability, so a mount
  outside the caller's own namespace still fails). A container has no user manager, so
  there is no bus to cover there.
  Compose and the documented `docker run` also set `--security-opt systempaths=unconfined`,
  without which no session starts on a server of two or more people; its measured cost is
  in the same section.
  AppArmor hosts that mediate user namespace creation also need the shipped
  `deploy/apparmor/olivares-sessions.conf` profile loaded and selected, as the
  [README install](README.md#install) shows. It retains Docker default restrictions,
  permits `userns` and `mount` for the engine container, and refuses the paths Docker masks.
- Both settings apply to every process the engine starts, including sessions outside
  this boundary and stdio MCP servers, so those may also create user, network, mount, PID
  and IPC namespaces. Inside a bound session the seccomp filter denies it again.
- Kubernetes `RuntimeDefault` refuses them; Olivares AI Business chart documentation shows how to use
  the same profile.
- A host that restricts unprivileged user namespaces, such as Ubuntu 23.10 and later
  through AppArmor or an SELinux domain without the user namespace permission,
  refuses these sessions until the engine is allowed to create one.
- The proxy socket lives under the engine's `TMPDIR`. When its path is over the 107-byte
  Unix limit, the engine and the relay reach it through `/proc/self/fd`; a host with no
  `/proc` needs a `TMPDIR` of up to 82 bytes.

## What a session's own view of processes changes in each deployment

Every session runs in its own PID and IPC namespace and mounts a `/proc` of its own there, so
it lists only its own processes: on a server of a single person too, where it does not see
the engine's process, list its descriptors or read its command line (the engine is not the
person's process). The kernel refuses that
mount, in the session's user namespace, while any entry of the `/proc` the engine itself sees
is covered by another mount. Each shipped deployment therefore stops covering those entries,
and keeps what the covers gave by a narrower setting where one exists. Where the view cannot
be built on a server of two or more people the session is not started, and the refusal and
`olivares doctor` name the setting of that deployment. Every statement below was measured on the hosts it names; what was not
measured is listed as such.

Where the host cannot build the view (one of the hosts below that are not supported for two
or more people), the number of active people when a child starts decides unless
`OLIVARES_SESSION_CONFINEMENT=required` is set (which refuses to start any session without a
private view of processes even on a single-person server). Without `OLIVARES_SESSION_CONFINEMENT=required`, a server with a
single person then gives none: its sessions, terminals and SFTP sessions see the host's
processes, the engine's included, `/dev/shm` and `/dev/pts`, and their confinement reason says
so. While such a
child runs, the engine reads the number of people every two seconds. When a second person
joins, or when the number cannot be read, it stops every session, terminal, SFTP session,
session Git command and worktree setup command that sees the host's processes, and each says
why: a stopped session says a second person joined and can be resumed, and a resumed session,
a new terminal and a new SFTP session get a view of only their own processes. Until the next read stops it, such a child
can read the arguments of the new person's processes and, on a kernel
before 6.12 (Landlock ABI 6), signal them. It also keeps the host's `/tmp` and the whole root of the confined children's
temporary directories, so until then it can connect to a unix socket the new person's tools make in that person's temporary
directory, such as a tmux server or an ssh agent: their full paths are listed in `/proc/net/unix` of the host's network,
which it can read.

### The packaged systemd unit

The unit sets neither `ProtectKernelTunables=` nor `ProtectKernelLogs=`. Measured as a system
unit with the unit's other lines, on AlmaLinux 10.2 (kernel 6.12, systemd 257) and on Ubuntu
24.04 (kernel 6.8, systemd 255): with either line alone the mount of the session's `/proc` is
refused (`EPERM`) and the session is not started; without both, a second person's session
starts and lists 5 processes, all its own. `ProtectKernelTunables=` covers `/proc/acpi`,
`/proc/bus`, `/proc/fs`, `/proc/irq`, `/proc/kallsyms`, `/proc/kcore`, `/proc/mtrr`,
`/proc/scsi`, `/proc/sys` and `/proc/sysrq-trigger`; `ProtectKernelLogs=` covers `/proc/kmsg`.
`ProtectProc=` and `ProcSubset=` were tried too and do not refuse the mount.

What the two lines gave outside `/proc`, and what holds it now:

- `ProtectKernelTunables=` made `/sys/fs/bpf`, `/sys/kernel/debug` and `/sys/kernel/tracing`
  read-only. `ReadOnlyPaths=` names the three, with the same result (measured as root in the
  unit: a new directory in each is refused with `EROFS`). `/sys` itself was writable in the
  unit with `ProtectKernelTunables=` too, so nothing changed there.
- `ProtectKernelLogs=` hid `/dev/kmsg` and filtered `syslog(2)`. The unit has no `/dev/kmsg`
  (`PrivateDevices=`), and its system call filter has no `syslog`: with
  `kernel.dmesg_restrict=0`, `dmesg` from the engine's context and from inside a session is
  killed by the filter, with the line and without it.

What the engine's user gains, from the engine's context and from inside a session:

| | Before (both lines) | Now |
|---|---|---|
| `/proc/kallsyms` | refused | readable, every address zero (263775 lines on AlmaLinux, 235499 on Ubuntu) |
| `/proc/kcore`, `/proc/kmsg`, `/proc/timer_list`, `/proc/sysrq-trigger` | refused | refused, by the file's owner and mode |
| a write to `/proc/sys/kernel/sysrq`, or to a file under `/proc/irq`, `/proc/bus`, `/proc/fs` or `/sys` | refused | refused, by the file's owner and mode |
| a read of `/proc/acpi`, `/proc/interrupts`, `/proc/keys`, `/proc/scsi`, `/proc/bus`, `/proc/fs`, `/proc/irq`, `/proc/sys` | allowed | allowed, unchanged |

The read-only mounts over `/proc/sys`, `/proc/irq`, `/proc/bus`, `/proc/fs` and
`/proc/sysrq-trigger` are gone. For the engine's user, which holds no capability, the files'
owner and mode refuse the same writes. A process that ran as root in the unit could write
them (measured); the unit starts none (`User=olivares`, `NoNewPrivileges=true`, an empty
capability bounding set).

### The container

Compose and every documented `docker run` start the engine with
`--security-opt systempaths=unconfined`. Docker covers entries of a container's `/proc` (its
masked and read-only paths); with them in place the kernel refuses a session a `/proc` of its
own (`EPERM`), the session is not started, and the refusal names the option. The option
uncovers every path Docker masks or makes read-only, under `/sys` too. The session AppArmor
profile (`deploy/apparmor/olivares-sessions.conf`) refuses in Docker's place a read of each
masked path and a write under each read-only path. A host without AppArmor has only the
files' owner and mode, and the engine's user (65532) holds no capability.

Measured as uid 65532 with the documented options (`--read-only`, `--cap-drop ALL`,
`no-new-privileges`, the shipped seccomp profile) on Ubuntu 24.04 with Docker 29.1 and
AppArmor 4.0. In the two right-hand columns the engine's process and a second person's
session gave the same answer unless both are shown.

| Path | Docker's own masking (before) | With the option, the shipped AppArmor profile | With the option, no AppArmor |
|---|---|---|---|
| `/proc/acpi`, `/proc/scsi` | lists nothing | refused | lists and reads (`wakeup` 37 bytes, `sg/debug` 45 bytes) |
| `/proc/interrupts` | reads 0 bytes | refused | reads 2102 bytes |
| `/proc/keys` | reads 0 bytes | refused | reads the caller's own keys (136 bytes in the engine, 0 in a session) |
| `/proc/latency_stats` | reads 0 bytes | refused | reads 27 bytes |
| `/proc/timer_list` | reads 0 bytes | refused | refused (owner and mode) |
| `/proc/kcore` | refused | refused | refused (owner and mode) |
| `/sys/firmware` | lists nothing | refused | lists 3 entries, reads `memmap/5/end` (11 bytes) |
| `/proc/bus`, `/proc/fs`, `/proc/irq`, `/proc/sys` | reads, a write is refused | reads, a write is refused | reads, a write is refused (owner and mode) |
| `/proc/sysrq-trigger` | refused | refused | refused (owner and mode) |

`/proc/asound`, `/proc/sched_debug`, `/proc/timer_stats` and `/sys/devices/virtual/powercap`
are not present on that guest; the profile refuses them like the others. In every column
`/proc/kmsg` is refused, `/dev/kmsg` is absent, `syslog(2)` is refused by the seccomp profile,
and `/proc/kallsyms` is readable with every address zero, as it is under Docker's masking.

Where the engine's container gives the view without the session profile in enforce mode (a
host without AppArmor, or another profile), the engine logs a warning when it starts and
`olivares doctor` warns under `session-confinement`, with the paths of the right-hand column
and the profile to select.

Docker's default AppArmor profile, which stays in force where the install block does not load
the session profile, refuses every mount of the view: the session is not started, and the
refusal names the session profile. The session profile uses an AppArmor 4 rule and was
measured on AppArmor 4 only.

Not measured, and not supported for a server of two or more people: a Docker host
with AppArmor 3 (Debian 12, Ubuntu 22.04), a Docker host that SELinux confines, Podman,
rootless Docker, Docker Desktop and Kubernetes. On each of them a server with a single person
runs its sessions, and a second person's session is refused with the reason where the view
cannot be built.

### The Server appliance

The appliance runs the engine in the SELinux domain `olivares_t`, with the packaged unit. Its
policy lets that domain make the mounts of the view and nothing wider (rows `PVIEW-01` to
`PVIEW-09` of the policy's table of accesses, in the policy package of this release): a mount of the
`proc`, `tmpfs` and `devpts` filesystems, over `/proc`, `/dev/shm`, `/dev/pts`, `/dev/ptmx`
and a terminal's own device name, and the change that keeps those mounts in the session's own
namespace. No domain a session runs in may mount, and the engine may neither remount a
`/proc` nor mount a disk filesystem; the hosted policy check holds those refusals against the
installed policy.

Measured on an enforcing AlmaLinux 10.2 guest (not the appliance image) with the engine in
`olivares_t` under the installed unit: with the earlier policy the engine's own check is
refused at the first mount; with these rows it builds the view, and a session's child finds no
process of the engine. The enforcing run on the appliance image itself, with a second
person's session and a terminal, is still to be made.

## Scope

In scope: the code in this repository, the `olivares` engine (`core/`), modules (`modules/`), the embedded web UI (`web/`), the SDK and first-party connectors (`sdk/`, `connectors/`). Issues in the security model itself are explicitly welcome: collector privilege/escape, mTLS handling, multi-tenant isolation, tamper-evidence of the audit ledger, license-key forgery, panel auth, and data-minimization / redaction failures (a persisted secret or payload that should have been dropped).

Out of scope: third-party dependencies (report upstream; tell us so we can pin/patch), social engineering, physical attacks, and findings that require an already-compromised host or root. Denial of service via unrealistic load is generally out of scope.

## Supply-chain and build integrity

Olivares AI runs on your hosts, so build integrity is part of the trust model, not an afterthought:

- **Signed releases** with cosign / Sigstore, published **SBOMs** (syft), and checksums.
  Verify every Olivares AI <!-- release -->1.0.0<!-- /release --> artifact with `scripts/verify-release.sh` before use.
- **Minimal, non-root** container images on a digest-pinned AlmaLinux 10 base (the STIG image on UBI 9 minimal), and a single static, memory-safe Go binary, which removes whole classes of C memory-corruption CVEs.
- **Minimal, pinned dependencies**; no `curl | bash` without checksums.
- **CI gates:** dependency scanning with `govulncheck` and secret scanning on every change.
- **Code review:** the review policy for Olivares AI <!-- release -->1.0.0<!-- /release --> is one maintainer and an
  independent automated review, recorded as `ACCEPT <commit>` at a pull request's exact head before it merges.
  On the public repository, which receives release exports, OpenSSF Scorecard's Code-Review check counts only
  human approvals and its Branch-Protection check reads that repository's settings, so both score low there.
  This is an accepted risk for this release.

When a vulnerability is fixed, we publish an advisory, affected versions, and remediation.

## Vulnerability remediation targets

Hardening is a program, not a one-time build: a shipped image's CVE posture decays the day after release, so we run a **patch-velocity** cadence and publish remediation targets. These have been in effect since the first signed release (see *Supported versions*).

> **What these targets are, and are not.** They are the objectives of this project's engineering practice. **They do not constitute an SLA, a warranty, or a contractual commitment**. No edition carries a contractual remediation SLA and nothing on this page creates one; they confer no right or remedy, and they are always subject to what an upstream fix, a reproducible test and a verified signed build actually allow. Where a commercial agreement exists, its own terms govern and prevail over this page.

We track **two clocks**, because they answer different questions and a small team can hold them only if they are kept apart. The first is how fast we *tell you and give you a mitigation*; the second is how fast we *ship a patched, signed release*. Both run only for a vulnerability that is *reachable* in our shipped artifacts.

**Clock 1: time to a signed advisory and a mitigation.** From when we confirm a reachable vulnerability, to a published machine-readable advisory (OSV format, see below) naming affected versions and a workaround or configuration mitigation where one exists:

| Severity (CVSS v3.1) | Target to advisory + mitigation |
|---|---|
| Critical (9.0–10.0) | **72 hours** |
| High (7.0–8.9) | **7 days** |
| Medium / Low | next scheduled release |

**Clock 2: time to a patched, signed release.** From when a fix is available upstream (or a workaround exists), to a patched, signed release:

| Severity (CVSS v3.1) | Target to a patched, signed release |
|---|---|
| Critical (9.0–10.0) | **7 days** |
| High (7.0–8.9) | **14 days** |
| Medium (4.0–6.9) | **30 days** |
| Low (< 4.0) | next scheduled release |

**When the clock starts** depends on where the flaw is:

- **A dependency CVE**: the clock starts when an upstream fix or a workaround exists and `govulncheck` shows the vulnerable code is reachable in our artifacts.
- **A flaw in our own code**: there is no upstream to wait for, so the clock starts when we confirm the report at triage.

Actively-exploited vulnerabilities (CISA KEV, or credible in-the-wild reports) are treated as Critical regardless of base score and may ship out of band on the `security` release channel.

> Why the two clocks carry different numbers: Clock 1 is a document plus a VEX statement plus a workaround, which one maintainer can sustain in 72 hours; Clock 2 ships a verified, signed release, which needs longer and additionally depends on an upstream fix existing. That is why Clock 2's targets are wider, and why both remain targets rather than promises, per the note above. Note that the 72-hour figure here is our *own* advisory target. It is **not** the EU CRA Article 14 72-hour *reporting-to-authorities* deadline, which is a separate obligation (see *EU CRA reporting* below).

**How the clock is kept:**

- **Reachability first.** We gate every change on `govulncheck`, whose Go call-graph analysis tells us whether a dependency CVE is actually reachable. Unreachable CVEs are documented in a signed **OpenVEX** statement (`not_affected`, justification `vulnerable_code_not_in_execute_path`) so your scanner isn't lit up by noise: they do not start a remediation clock; reachable ones do.
- **Scheduled rebuilds.** A weekly job rebuilds the image from the latest patched base, re-scans the result (grype + trivy, reporting the findings that have a fix available), refreshes the SBOM and VEX, and opens an internal tracking issue when remediation is due. The base image is pinned by digest and bumped by automation.
- **Verifiable output.** Every release, including a patch release, ships signed (cosign), with an SBOM attestation, an OpenVEX document and SLSA Build L3 provenance (via the `slsa-github-generator` reusable workflows). `scripts/verify-release.sh` verifies the signature, the checksums and the provenance; the SBOM and OpenVEX attestations verify against the container image by digest.

The reference bar for this cadence is a continuously-rebuilt image program (e.g. Chainguard's nightly rebuilds with a 7/14-day SLA); we target the same shape, scaled to a single-maintainer project, and will tighten it as the project matures.

## Security advisories (GHSA → OSV)

When a reported vulnerability is fixed, we publish it as a **GitHub Security
Advisory (GHSA)**: drafted privately, published with the patched signed release
and, because a `GHSA-…` ID is a valid OSV home-database identifier, the same
advisory becomes available in **OSV-schema** format for OSV-aware scanners. A
CVE can be requested through the advisory (GitHub is a CNA), and the fix is
recorded in the **Security** section of [`CHANGELOG.md`](CHANGELOG.md), crediting
the reporter. The full flow (triage → fix → GHSA → OSV → changelog, and the
open question of whether Olivares AI itself should become a CNA (it is **not**
one today)) is documented in
[`docs/security-advisories.md`](docs/security-advisories.md). This is the public
output of the disclosure and remediation process above; it does not change the
reporting channel or the remediation targets.

We also publish the same advisories as a **signed, machine-readable feed** in
OSV-schema format, so an installed product can check itself. The feed is signed
offline with the release key (the same key that signs releases; a per-purpose
domain tag keeps an advisory signature from ever being reused as a release
signature), and the binary self-checks against it with **`olivares security
check`**: it verifies the feed offline, then reports whether the running version
is affected and which release to upgrade to. Air-gapped installs run the same
check against the advisories carried in an update or DDIL bundle, with no network.

When a response cannot wait for a binary (block a malicious MCP server, add an
injection signature, deny-list an indicator) we ship a **signed hot-reload
rule-pack** the engine applies at runtime without a restart (verify → anti-rollback →
atomic swap → audit, with instant rollback). The full operational pipeline (
out-of-band security release, advisory-feed publishing, and rule-pack rollout) is in
[`docs/PSIRT-RUNBOOK.md`](docs/PSIRT-RUNBOOK.md).

### EU CRA reporting

For EU Cyber Resilience Act readiness, Article 14 reporting for actively
exploited vulnerabilities and severe incidents applies from 2026-09-11, and
from launch day when Olivares AI is placed on the EU market. Once published as <!-- release -->1.0.0<!-- /release -->,
Article 14 reporting follows the active EU market-placement schedule documented in
[`docs/CRA-READINESS.md`](docs/CRA-READINESS.md), with the operational
authority-reporting procedure (clocks, channel, records, drill) in
[`docs/CRA-ART14-RUNBOOK.md`](docs/CRA-ART14-RUNBOOK.md).

## What not to include in a report

To avoid making the situation worse, do **not** include in your report:

- Real secrets, credentials, API keys, or tokens: redact them.
- Customer or third-party personal data (PII), or production data dumps.
- Live exploitation against systems or data you do not own or lack permission to test.

If demonstrating impact requires sensitive data, describe it rather than attaching it, and we will arrange a secure channel.
