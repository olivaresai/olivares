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
| Latest published release (<!-- release -->`1.0.7`<!-- /release -->) | Yes: a fix ships in the next release |
| Earlier releases | No: upgrade to the latest release |

**No release installs itself on a system as shipped, a security release included.**
[Automatic updates](https://docs.olivares.ai/how-to/install-from-packages/#automatic-updates) says how to turn that on with each package
manager, and at what hour the service then restarts.

This table grows into a real support matrix as releases accumulate.

## Session network isolation

Your organization's router, firewall, DNS and Linux decide which addresses a session
reaches on the network. Olivares AI keeps a session from one place: **the server itself
and its local link**, and keeps the organization's stored provider keys and granted
session secrets inside the engine process.

Every native session (across all supported tools, whether on a stored provider key, the
tool's own sign-in, Claude Code Remote Control or this server's inference gateway) and
every folder terminal runs in its own Linux user and network namespace behind a
per-session engine proxy, with Landlock filesystem confinement and a seccomp socket
filter. A failed namespace, seccomp or Landlock setup refuses the launch before the tool
runs, and sessions do not start on hosts that cannot provide this boundary (including
non-Linux hosts).

What the boundary enforces on every non-offline native session and folder terminal:

- **No host loopback, server addresses, container bridges or cloud metadata.** The
  session proxy and the session's network route refuse connections (checked on the
  resolved IP at dial time and refreshed every second, failing closed if the host's
  interfaces cannot be read) to: the server's own loopback (`127.0.0.0/8`, `::1`,
  unspecified addresses), cloud metadata services (`169.254.169.254`, `fd00:ec2::254`,
  `fd00:ec2::23`, `fd20:ce::254`, `fd00:c1::a9fe:a9fe`, `fd00:a9fe:a9fe::1`, `fd00:42::42`,
  `100.100.100.200`, `100.96.0.96`, `168.63.129.16`, `192.0.0.192`), all other
  link-local addresses (`169.254.0.0/16`, `fe80::/10`), every address on the server's own
  interfaces, and container bridge or Compose networks attached to the engine. Where the
  server's `/etc/resolv.conf` names one of these metadata addresses as its DNS resolver,
  as some clouds do, port 53 of that address stays reachable, and nothing else of it.
  Only explicitly declared engine endpoints (hook/MCP relays, a configured inference
  gateway or a local provider record) are reachable through the session relay, and none
  of them at a metadata address.
- **A loopback of the session's own.** Inside the session's network namespace,
  `127.0.0.1`, `localhost` and `::1` are the session's: a server that the agent starts
  listens there, and the session's `NO_PROXY` names exactly these hosts, so its tools reach
  that server without the proxy. The server's loopback is in another namespace and stays
  refused, directly and through the proxy.
- **No host Unix sockets or namespace escapes.** The tool and its descendants receive a
  seccomp filter (`modules/sessions/egress/seccomp_linux.go`) that denies `AF_UNIX`
  `socket` creation (ssh-agent, gpg-agent, Docker socket), non-IP socket families,
  `setns`, `unshare`, namespace `clone`/`clone3`, `ptrace`, `process_vm_readv/writev`,
  `pidfd_getfd` and `io_uring`. Connected anonymous `AF_UNIX` `SOCK_STREAM` and
  `SOCK_SEQPACKET` `socketpair` calls remain permitted for subprocess IPC.
- **Organization network reach (HTTP/HTTPS and non-HTTP protocols).**
  Destinations not declared in the session policy are forwarded to the organization's
  network and the internet through the proxy (plain `http://` forwarded; `https://` and
  `wss://` carried as opaque `CONNECT` tunnels without TLS decryption; plaintext HTTP
  WebSocket upgrades are refused). When `/dev/net/tun` and `pasta` (`passt`) or
  `slirp4netns` are available to the engine (as in the packages' systemd unit, a foreground
  binary, an Alpine OpenRC install, or a Docker/Compose run with `--device /dev/net/tun`), the engine also attaches
  a user-mode network stack (`169.254.1.0/24`, `--no-map-gw` / `--disable-host-loopback`,
  with dynamic kernel `prohibit` routes blocking server interfaces, container bridges,
  link-local and metadata ranges) so non-HTTP TCP and UDP traffic (such as Git over SSH
  or direct database connections) routes to the organization's network.
  - **TUN in the packaged unit.** The shipped systemd unit
    (`packaging/systemd/olivares.service`, used by `.deb`, `.rpm`, Arch,
    `install-service.sh --system` and Olivares AI Server) keeps `PrivateDevices=true` and
    puts back one device, `BindPaths=-/dev/net/tun` with `DeviceAllow=/dev/net/tun rw`.
    Opening it creates no interface without `CAP_NET_ADMIN`, which the engine does not hold
    on the host; `pasta` and `slirp4netns` use it inside the session's own user and network
    namespaces. A session's tool cannot reach the namespace calls pasta needs for itself:
    its seccomp filter denies `unshare` and `setns`, and Landlock denies it `mount`,
    `umount2` and `pivot_root`. Without the device (a host without TUN, a container run
    without `--device /dev/net/tun`), sessions keep the HTTP and HTTPS route only.
  - **`/dev` in a per-user install.** The unit that `install.sh --user` writes has no
    `PrivateDevices=`. systemd's user manager may not create device nodes, so its private
    `/dev` has a `/dev/ptmx` that no process can open, and no session terminal starts. Without
    the line the engine sees the host's `/dev`, with the access that the account itself has
    there. A session is still limited by its own Landlock rules: `/dev/null`, `/dev/zero`,
    `/dev/full`, `/dev/random`, `/dev/urandom`, `/dev/tty`, `/dev/ptmx`, `/dev/pts` and
    `/dev/shm`. The packages' unit and `install-service.sh --system` keep the line.
- **Offline sessions.** Stopped-session Git commands and terminals of stopped sessions
  run with `Offline` policy inside the same namespace boundary and reach no external host.
- **Server-held provider keys and granted secrets.** For sessions bound to a stored
  provider key on Claude Code (`anthropic`), Codex (`openai`, `openai_compatible`),
  Antigravity (`gemini`, and the legacy `gemini-cli` driver), OpenCode (`anthropic`, `openai`, `xai`,
  `openai_compatible`), Qwen Code (`openai`, `openai_compatible`), Mistral Vibe
  (`openai_compatible`), Kimi Code (`anthropic`, `openai_compatible`) and GLM Agent
  (`anthropic`, `openai_compatible`), the organization's key stays in engine memory. The
  session receives a random per-launch token (`olivares-session-...`), and the proxy
  substitutes the real key only on the bound provider's exact host and port after
  verifying CONNECT authority, TLS SNI and the decrypted HTTP host (with launch-pinned
  DNS rechecked by smokescreen). Requests carrying another key in `Authorization`
  (Bearer), `X-Api-Key`, `X-Goog-Api-Key`, `Api-Key` or the `?key=` query parameter, or
  carrying the session token to any other host or in a URL, are refused with `403` and
  recorded once per host and header without the value. `TRACE` is refused; responses
  echoing the key in the body (raw, base64 or URL-encoded) are scrubbed back to the
  session token, and responses echoing the key in headers or using unexpected
  `Content-Encoding` return `502`. Granted session secrets (`SecretDoor`) use the same
  stand-in substitution, live grant re-check, audit recording and response scrubbing on
  each secret's declared `https://host[:port]`. Because undeclared `CONNECT` tunnels are
  not decrypted, a session token sent through an opaque tunnel is not inspected, but it
  holds no value outside that session's proxy. On declared HTTPS destinations where the
  proxy terminates TLS (using a per-launch CA certificate whose private key stays in
  engine memory), only `http/1.1` is negotiated and protocol upgrades (`Upgrade`) are
  refused; clients that pin certificates, speak only HTTP/2 or upgrade to WebSocket are
  refused on those declared destinations.
- **Tool-specific policy rules and `git_read`.** OpenCode on its own sign-in declares
  its sign-in hosts (`opencode.ai` and `models.opencode.ai` for Zen/Go; `chatgpt.com`,
  `auth.openai.com` and `models.opencode.ai` for ChatGPT) and refuses launch when no
  supported provider can be determined from the requested or configured model. Hook and session MCP endpoints
  use an HTTP relay with exact path checks and no `CONNECT` access to the engine API.
  Managed stdio companions inherit the session's policy; operator-configured remote MCP
  services are engine operations outside it. A `git_read` binding mints a short-lived
  GitHub App `contents:read` token, adds the repository's HTTPS host when needed, and
  revokes it when the session ends.
- **Container sessions (`isolation=container`, Podman or Docker).** Sessions with a
  declared provider or vendor policy run inside a read-only container with
  `--cap-drop=ALL`, `no-new-privileges`, the container runtime's own network (or
  `--network=none` when offline), the same engine-side proxy and key/secret substitution
  reached over a mounted keyed Unix socket, and the same socket seccomp filter. Unbound
  container launches (`Policy.Open`) keep the runtime's own network too, and relay only
  engine loopback hook/MCP/gateway endpoints over the mounted Unix socket, without proxy
  environment variables or the socket filter. SELinux hosts are no exception: no container
  session uses `--network=host`, so none reaches the server's loopback. The runtime's own
  network does not refuse the cloud metadata services or the server's other addresses:
  block both for containers in the server's firewall, and leave port 53 open at an address
  that the server also uses as its DNS resolver.

For firewall planning, [Network destinations per tool](https://docs.olivares.ai/reference/network-destinations/)
lists each tool's endpoints and sources. An allowed upstream can itself forward data
elsewhere, and a request carrying the session's own key reaches the provider's own
services; this boundary does not constrain upstream providers.

Requirements: Linux amd64 or arm64 with Landlock and unprivileged user and network
namespaces.

- The systemd units shipped in the packages allow exactly six namespace types
  (`RestrictNamespaces=user net mnt pid ipc uts`), with the `mount` system call: those two, a
  mount namespace, a PID and an IPC namespace, and a UTS namespace that only `pasta`, a
  session's route to the organization's network, puts its own daemon in, with `pivot_root`
  and `umount2` to jail that daemon in an empty filesystem (`chroot` stays refused). The last two are for the private view
  of processes: on a server of two or more people every session, terminal, SFTP session,
  Git command and MCP server runs in its own PID and IPC namespace, where it sees only its
  own processes, and a child that cannot be given that view is not started. In those
  namespaces its first process mounts a `/proc` of its PID namespace, an empty `tmpfs` on
  `/dev/shm` and a `devpts` instance on `/dev/pts`, so another person's processes, shared
  memory files and terminal devices are not in its view. Each person has one temporary
  directory there, its `$TMPDIR`, shared by that person's sessions and terminals and never given
  to another person (the engine keeps it by person, in memory; 0700; removed when the person's
  last session and terminal end). Every such child also gets an empty `tmpfs` over the root of
  the confined children's temporary directories, with its person's directory and what its launch
  hands it (its folder, what its confinement grants, its program) bound back at its own path:
  Landlock does not govern a connection to a socket at a path, so the sockets another person's
  tools made in that person's temporary directory are kept out of view. Its `/tmp` and
  `/var/tmp` are its own: a `tmpfs` of that launch alone (mode 1777, no set-user-ID files and no
  devices) that no other session or terminal sees, its person's included, and that goes with it.
  A session's AI tool and its terminal are two launches, each with its own `/tmp` and
  `/var/tmp`; they share the session's folder and the person's `$TMPDIR`, where ssh-agent keeps
  its socket and tmux its server's (the engine sets `TMUX_TMPDIR` to it). Each holds at most
  `OLIVARES_SESSION_TMP_MAX` (1 GiB by default) and one file or directory per 4 KiB of it: a
  write past either fails in that session alone with «No space left on device», and nothing of
  it reaches the server's disk; what it holds counts toward the session's memory
  (`OLIVARES_SESSION_MEMORY_MAX`). Where SELinux labels the person's `$TMPDIR`, the own `tmpfs`
  takes that label at its root (`rootcontext=`), so the session's domains write it as they write
  `$TMPDIR`; a policy that does not let the engine give a `tmpfs` that label leaves it with the
  default `tmpfs` label, which those domains may not write, and a program then writes its
  temporary files in `$TMPDIR`. The confinement helper grants the child its `/tmp` and
  `/var/tmp` only where its mount table shows that launch's own `tmpfs` there, so a child that
  keeps the host's view of processes never writes the server's `/tmp`. Where the launch hands
  the child a path inside `/tmp` or `/var/tmp` (its folder there, say), that directory is an
  empty one with the path bound back, not writable, and its confinement reason says so. A
  session in a container gets the same size limit on its `/tmp` and `/var/tmp` (the number of
  files there is the container runtime's default). From Landlock ABI 6 an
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
  under `session-confinement`). A mount outside that namespace fails, because it needs
  `CAP_SYS_ADMIN` and the engine does not hold it. The system service holds one capability,
  `CAP_NET_BIND_SERVICE`, so that the console can listen on a port below 1024 such as 443. The
  engine passes it to no session, terminal or Git command, and a user service holds none. The
  units set neither `ProtectKernelTunables=` nor `ProtectKernelLogs=`, which cover entries of
  `/proc`: what that gives up and what keeps the rest is measured in
  [the section below](#what-a-sessions-own-view-of-processes-changes-in-each-deployment).
- On kernels with AppArmor's unprivileged user namespace restriction, the deb also
  installs and loads `/etc/apparmor.d/usr.bin.olivares` for `/usr/bin/olivares`.
  It permits `userns` with an otherwise unconfined profile, without changing the
  host's global restriction. Package removal unloads and removes this profile.
  Hosts without that kernel restriction keep their existing AppArmor policy, and so does
  a container, which has no AppArmor filesystem: the host's policy applies there.
- On Debian and Ubuntu with AppArmor, `olivares-documents` loads the profile `olivares-documents`
  (`/etc/apparmor.d/olivares-documents`) for the document converter, as the SELinux policy gives it
  the domain `olivares_documents_t`: it reads its own Python, the system's libraries, fonts, file
  types and time zones, and what the processors and the memory are, and nothing else. Where the
  profile is not loaded, conversion works with its other limits, and `olivares doctor` warns under
  `document-converter-confinement`.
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
  Where Docker uses AppArmor, the shipped `deploy/apparmor/olivares-sessions.conf` profile
  must also be loaded and selected, as the [Docker install](docs/INSTALL-OTHER-WAYS.md#docker) shows. It
  retains Docker default restrictions, permits user namespaces and `mount` for the engine
  container, and refuses the paths Docker masks.
- Both settings apply to every process the engine starts, including sessions outside
  this boundary and stdio MCP servers, so those may also create user, network, mount, PID
  and IPC namespaces. Inside a bound session the seccomp filter denies it again.
- Kubernetes `RuntimeDefault` refuses them; Olivares AI Business chart documentation shows how to use
  the same profile.
- A host that restricts unprivileged user namespaces, such as Ubuntu 23.10 and later
  through AppArmor or an SELinux domain without the user namespace permission,
  refuses these sessions until the engine is allowed to create one.
- Under systemd (`RuntimeDirectory=olivares`), the proxy socket lives under
  `$RUNTIME_DIRECTORY` (`/run/olivares`), outside `/tmp` age cleaners; elsewhere (such
  as the container image and foreground runs), it lives under `<data directory>/tmp/egress`.
  A session's own view keeps that directory at its own path, where its network helper
  reaches the socket, and never under its own `/tmp`. When its
  path is over the 107-byte Unix limit, the engine and the relay reach it through
  `/proc/self/fd`; a host with no `/proc` needs a runtime directory of up to 82 bytes.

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
- `ProtectKernelLogs=` hid `/dev/kmsg` and filtered `syslog(2)`. The system unit has no
  `/dev/kmsg` (`PrivateDevices=`), and its system call filter has no `syslog`: with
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
`/proc/sysrq-trigger` are gone. For the engine's user, the files' owner and mode refuse the same
writes: its one capability, `CAP_NET_BIND_SERVICE`, gives no access to files. A process that ran
as root in the unit could write them (measured). The engine and the programs that it starts run as
`olivares` and cannot gain root from a set-user-ID program (`User=olivares`,
`NoNewPrivileges=true`, and no other capability in the bounding set). Two short commands of the
unit do run as root, and both end before the engine starts:
[What the Linux packages run as root](#what-the-linux-packages-run-as-root) describes them.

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

Docker's default AppArmor profile, which stays in force where nobody loads the session profile,
refuses every mount of the view: on a server of two or more people the session is not started, and
the refusal names the session profile. It also refuses the mounts that make everything a session may
not write read-only. On a server of one person, on a host that still allows user namespaces, the
session then starts with Landlock alone, as in 1.0.5<!-- release-fixed -->, and the engine's log, the session's record,
`olivares doctor` and the console's security page say so; `OLIVARES_SESSION_CONFINEMENT=required`
refuses it instead. Docker before 29.5 refuses the user namespace too on a host such as Debian 13
(measured with Docker 28.5.0): no session starts there without the session profile, on a server of
one person either. The session profile loads with AppArmor 3 and 4: measured on Debian 12 (3.0.8),
Ubuntu 24.04 (4.0.1) and Debian 13 (4.1.0).

Measured with one person and with two, with the install steps of this version: Docker with AppArmor 3
(Debian 12, Ubuntu 22.04) starts both persons' sessions. Rootless Podman (Debian 13, and AlmaLinux 9
and 10 with SELinux) and Kubernetes (k3s on Debian 13, with the session seccomp profile) run the
sessions of a server of one person and refuse a second person's with the reason: they are not
supported for a server of two or more people. An unprivileged LXC container (Debian 13) is the same with
`nesting` on. With `nesting` off, and on Kubernetes with the runtime's default seccomp profile, no
session starts. On Kubernetes with the session seccomp profile and without the session AppArmor profile,
a host with AppArmor refuses the read-only mounts too, and the session of a server of one person starts
with Landlock alone; with both profiles it has its read-only mounts.

A server of two or more people starts no session on a host that refuses those mounts, and the refusal
names the setting that allows them.

A network mount that does not answer when a session starts (measured with NFS 4.2 on Debian 12 and 13
and Ubuntu 24.04) does not hold the session back: that mount stays as the server has it, Landlock alone
keeps the session from what it may not write there, and the session's record names the mount. A session
that must keep a path on that mount read-only is not started, and the next one tries again.

SELinux also decides which mounts of a container may be made read-only. Podman started plainly, or with
`--read-only` and the session seccomp profile, gives a session its read-only mounts. With that profile
and no `--read-only`, or with `systempaths=unconfined`, it refuses one of them, and the session of a
server of one person starts with Landlock alone, as with Docker's default AppArmor profile above.

Not measured, and not supported for a server of two or more people: a Docker host that SELinux
confines, rootless Docker and Docker Desktop.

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

## What the Linux packages run as root

The server runs as the user `olivares`. Its systemd unit gives it one capability,
`CAP_NET_BIND_SERVICE`. With the `.deb` and `.rpm` packages, two start commands of that unit and one
more service run as root.

### The two start commands of `olivares.service`

systemd runs them with full privileges (the `+` prefix) at each start, and both end before the
engine starts. Neither one opens a network connection.

- `ExecCondition=+/usr/bin/test ! -e /var/lib/olivares-snapshots/rollback-in-progress` checks that a
  file does not exist. That file marks a rollback that a power loss interrupted, and the engine does
  not start while it exists. Only root can read that directory.
- `ExecStartPre=+/usr/bin/env /usr/bin/olivares __repair-license-owner --data-dir=/var/lib/olivares`
  gives the license and activation files back to the user `olivares` when a command that ran with
  `sudo` left root as their owner. It works on a fixed list of files in the data directory. It skips
  a symbolic link, a file with more than one link and a file whose content is not what it expects,
  and it changes only the owner and the mode. Its code is `cmd/olivares/cmd_repair_license_owner.go`.

### `olivares-edition-switch.service`

This service replaces the Olivares AI Community package with the licensed package, so that an
administrator can change the edition from the console. Its code is `core/license/editionswitch`.

- **When it runs.** The package enables `olivares-edition-switch.path`, which starts the service when
  `/var/lib/olivares/public/license.changed` changes. The server changes that file when someone
  activates or removes a license, and when the license renews or ends. A server that never had a
  license does not start the service.
- **What it trusts.** The user `olivares` can write that file, so the service ignores its content. It
  checks the signature of the license and of the package credential in
  `/var/lib/olivares` with the key inside the program, and it follows no symbolic link. Only files
  that root owns in `/etc/olivares` can add a key or change the address of the license service.
- **What it changes.** With a valid license, it writes the package repository of Olivares AI and
  installs `olivares-business` with `apt-get`, `dnf` or `zypper`, with fixed arguments and never an
  older version than the one that runs. Without a valid license, it turns that repository off and
  removes no package.
- **SELinux.** It runs outside the policy that confines the server, because it installs packages.
- **How to turn it off.** `sudo systemctl disable --now olivares-edition-switch.path`. An update keeps
  this choice. To change the edition later, run `sudo olivares edition-switch`.

The Arch Linux package has the same files and does not enable them. Olivares AI Server has its own
service for this and does not use this one.

On Alpine Linux there is no systemd. The OpenRC script prepares the data directory and the log file
as root and starts the server as `olivares`.

## Scope

In scope: the code in this repository, the `olivares` engine (`core/`), modules (`modules/`), the embedded web UI (`web/`), the SDK and first-party connectors (`sdk/`, `connectors/`). Issues in the security model itself are explicitly welcome: collector privilege/escape, mTLS handling, multi-tenant isolation, tamper-evidence of the audit ledger, license-key forgery, panel auth, and data-minimization / redaction failures (a persisted secret or payload that should have been dropped).

Out of scope: third-party dependencies (report upstream; tell us so we can pin/patch), social engineering, physical attacks, and findings that require an already-compromised host or root. Denial of service via unrealistic load is generally out of scope.

## Supply-chain and build integrity

Olivares AI runs on your hosts, so build integrity is part of the trust model, not an afterthought:

- **Signed releases** with cosign / Sigstore, published **SBOMs** (syft), and checksums.
  Verify every Olivares AI <!-- release -->1.0.7<!-- /release --> artifact with `scripts/verify-release.sh` before use.
- **Minimal, non-root** container images on a digest-pinned AlmaLinux 10 base (the STIG image on UBI 9 minimal), and a single static, memory-safe Go binary, which removes whole classes of C memory-corruption CVEs.
- **Minimal, pinned dependencies**; no `curl | bash` without checksums.
- **CI gates:** secret scanning on every change; dependency scanning with `govulncheck` and the npm registry's advisories on every change to a dependency, on everything every night, and on what ships before a release.
- **Code review:** the review policy for Olivares AI <!-- release -->1.0.7<!-- /release --> is one maintainer and an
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

- **Reachability first.** Every change to a dependency, every night and every release go through `govulncheck`, whose Go call-graph analysis tells us whether a dependency CVE is actually reachable. Unreachable CVEs are documented in a signed **OpenVEX** statement (`not_affected`, justification `vulnerable_code_not_in_execute_path`) so your scanner isn't lit up by noise: they do not start a remediation clock; reachable ones do.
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
from launch day when Olivares AI is placed on the EU market. Once published as <!-- release -->1.0.7<!-- /release -->,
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
