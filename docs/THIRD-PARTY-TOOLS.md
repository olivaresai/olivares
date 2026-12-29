# Install a tool from a Git or release URL

An administrator first curates an `agent` (CLI) or `mcp` catalog entry with a
pinned `spec.tool_install`. Create it through Catalog or
`olivares catalog entries create --spec-file declaration.json` with the entry's
kind, name, slug and version. The spec file contains:

```json
{
  "tool_install": {
    "source_url": "https://github.com/example/fixture-mcp.git",
    "version": "1.0.0",
    "sha256": "<SHA-256 of the compressed archive, 64 lowercase hexadecimal characters>",
    "program": "fixture-mcp",
    "config_home": "fixture-mcp",
    "kind": "mcp"
  }
}
```

The entry's version must match the declaration. `program` and `config_home` are
lowercase identifiers. Approval freezes the declaration in the catalog's
content hash and signs it when catalog signing is configured. Existing MCP
attestation policies still apply; a tenant that requires signing must supply
its verified attestation before approval.

Admit the entry, then install its exact approved payload:

```sh
olivares catalog admit <entry-id>
olivares tool install --from https://github.com/example/fixture-mcp.git --version 1.0.0
```

In the console, open **AI tools** (`/agent-tools`), **Install from a URL**, enter
the same URL and version, then review and approve the plan. CLI and console use
the same administrator routes, step-up policy, digest-bound plan, job, receipt
and audit ledger. A declaration must remain approved in the selected tenant
when installation starts. Select that organization in the console or with the
CLI’s `--tenant`; REST uses `X-Olivares-Tenant`. Host authority and its ledger
remain system-scoped. Deprecated, unknown and ambiguous declarations return
`unadmitted_declaration` (CLI exit 5). A failed archive digest returns
`digest_mismatch` (CLI exit 1), with no tools destination created or modified.
The job and audit ledger retain the refusal.

This installs Linux amd64/arm64 `.tar.gz` payloads containing `bin/<program>`
and optional `lib/<program>/...` resources. A GitHub repository URL selects the
`v<version>` tag archive. Other Git hosts need an explicit HTTPS `archive_url`
in the declaration; release URLs can point directly to the archive. Set
`archive_prefix` when the payload has a single enclosing directory. GitHub tag
archives infer `<repository>-<version>` unless explicitly overridden.

Downloads are bounded to 64 MiB compressed, 256 MiB expanded and 4096 members.
Paths and links cannot escape placement; links and special files are refused.
Other ordinary source files are skipped. No build scripts or package lifecycle
scripts run. The declared executable must support `--version` and report the
pinned version. Resources and the executable are rechecked against the receipt
on inventory and repeated installation. `config_home` remains part of the
pinned declaration and receipt; it does not import a login or configure a
session.

## Give a provider profile's sessions programs and npm registries

A provider profile can declare the installed programs and the npm registries
every session launched under it gets:

```sh
olivares agent profile update <profile-ref> --program fixture-mcp
olivares agent profile update <profile-ref> \
  --npm-registry url=https://npm.example.com/,scope=@example,secret=env/npm-example
```

REST uses `session_programs` and `session_registries` on
`PATCH /v1/m/sessions/provider-profiles/{ref}`; `[]` (or `--program ""`,
`--npm-registry ""`) withdraws a declaration. A change applies from the next
launch or resume. AI tools > Installed here lists, for each installed tool, the
programs and registries (URL and scope) of the profile its new session would
use; `GET /v1/m/sessions/provider-profiles/resolve?driver=<tool>` returns that
profile, without creating one.

Each program's newest verified install goes first on the session's `PATH`; a
launch whose program is not installed is refused with its name. A registry
names its `https` URL (`http` only on a loopback host), an optional scope and,
optionally, a session secret (`env/...`) holding its token. Declaring or
withdrawing programs or registries needs tenant administration: the token is
then given to every session launched under the profile, as the profile's
provider key is, and its agent can read it. Giving a registry a token also asks
what storing the secret asks: a signed-in person who meets the server's
administrative step-up, never an API token. At launch the engine writes the npm configuration
for that session alone, mode 0600, removes it when the session ends and points
npm at it with `npm_config_globalconfig`: the token is never in the session's
environment, argv or the run's record, and its output shows `[secret <name>]`
in its place. A session whose network is confined to its provider also
reaches the declared registry hosts and nothing else, so a session on another
profile cannot reach them. A launch that forwards `npm_config_*` through
`env_allow` beside declared registries is refused.

Limits: npm only, native sessions only. A registry that serves its tarballs
from another host fails in a confined session. A session held to no host (Grok
Build, or another tool whose hosts are not measured) declares no registry host:
it reaches the registry over the organization's network, as a session of another
profile can, which has no token for it. An
engine stopped before a session ends leaves that session's file in its data
directory, as a repository read credential does.

## The network a session reaches

Your organization's router, firewall, DNS and Linux decide which addresses a
session reaches, as they do for this server. A session's tool and its terminal
reach your organization's network and the internet over any protocol, on an
API-key provider as on a vendor's own sign-in, so the agent can `git push`,
call `gh` and fetch modules with nothing declared. Olivares AI keeps a session
from one place only, the server itself: its loopback and its own addresses, the
networks of the containers it runs on, and link-local addresses such as the
cloud metadata service. The organization's provider key never enters a session:
the session holds a token of its own, which only the server's session proxy
turns into the key, on the provider's own address. Every session runs in a
network namespace of its own behind the session proxy, Grok Build and a Claude
Code Remote Control child included, and so does a terminal opened in a folder:
none reaches the server's loopback, its own addresses or the cloud metadata
service (169.254.169.254). The docs-site reference page
"Network destinations per tool" lists what each tool calls, for your firewall.

A tenant administrator can also declare hosts on a provider profile:

```sh
olivares agent profile update <profile-ref> --egress-host github.com --egress-host api.github.com
olivares agent profile update <profile-ref> --egress-host ""   # withdraw them
```

Declared hosts neither widen nor narrow the network a session reaches. REST
uses `session_egress_hosts` on `PATCH /v1/m/sessions/provider-profiles/{ref}`.
`olivares agent profile get` and `olivares provider account get` list them, and
`olivares audit` records each change (`sessions.provider_profile.egress_hosts`).
A change applies from the next launch or resume. Declaring or withdrawing hosts
needs tenant administration, and no host is declared by default.

A host is a DNS name such as `github.com`: no scheme, port, path, wildcard or
address, and at most four per profile. A launch whose declared host does not
resolve, or resolves to a loopback, private or other reserved address, does not
start, and the error names the host. A profile that declares hosts starts
native sessions only: a container launch on it is refused by name.

## Give sessions a GPU

A confined session reaches no GPU or accelerator until a tenant administrator
declares it on the provider profile, under a name of your choice. `olivares
doctor` lists what the server has (`gpu-devices`):

```sh
olivares agent profile update <profile-ref> \
  --device name=gpu0,node=/dev/nvidia0,node=/dev/nvidiactl,node=/dev/nvidia-uvm,cdi=nvidia.com/gpu=0
olivares agent profile update <profile-ref> --device ""   # withdraw them
```

`node=` is a device node, for native sessions: the session may open exactly the
listed ones, read, write and send them ioctl calls. `cdi=` is a Container Device
Interface name, for container sessions, which the container runtime gets as
`--device`. An allowance that serves both kinds of session has both. A session on
a profile without the allowance is refused the device (EACCES).

Only GPU and accelerator nodes can be declared: `/dev/nvidia*`, `/dev/dri/card*`
and `/dev/dri/renderD*`, `/dev/kfd`, `/dev/accel/accel*` and `/dev/dxg`. A launch
is refused, and says why, when a declared node is not on the server, when the
allowance has nothing for that kind of session, or when the session runs on
another host. REST uses `session_devices` on
`PATCH /v1/m/sessions/provider-profiles/{ref}`. `olivares audit` records each
change (`sessions.provider_profile.devices`), and each launch names the
allowances and devices it gave.

The Linux permissions of the node still apply: the account the engine runs as
has to be in the group that owns it, often `render` or `video`. The installed
systemd service has a `/dev` of its own without the GPU. `olivares doctor` says
so and gives the lines to add; for one device they are:

```ini
# sudo systemctl edit olivares
[Service]
BindPaths=-/dev/nvidia0
DeviceAllow=/dev/nvidia0 rw
```

## Update a tool with the installer that owns it

`olivares tool update <tool>` asks the server which installer put the tool there and updates it
with that installer. The owner is proven from the executable's real path:

| Owner | Proof | What runs |
|---|---|---|
| Olivares AI | a release in the managed tools directory with a verified receipt | the verified installer; the new release goes beside the old one |
| npm | a package in `<prefix>/lib/node_modules` that the prefix links | `npm install -g <package>@latest` for that prefix |
| Homebrew | a keg or cask with its receipt, in a prefix with its own `brew` | `brew upgrade <name>` |
| The vendor | the vendor's own installation directory in the server account's home | the tool's own update command |

An update in place runs confined to that installer's directories. On a host that cannot confine it
(no Landlock) it is refused when the server has two or more people, and runs with the rights of the
server's account when it has one. It is refused while a session uses the tool, and a new session of
that tool is refused until it ends. It succeeds only when the tool reports another version
afterwards; otherwise the command shows the installer's output and the version still
in use. Requests and results are in the audit log.

The command does not update a tool whose owner cannot be proven, one the server's configuration
pins (`OLIVARES_SESSION_RUNTIME_*_BIN`), one `brew pin` holds, or one the server's account cannot
write. It says why and prints the command to run on the server. Until the owner is proven and the
program's file is one no other account can rewrite, the server does not run it, not even for its
version; a read-only server runs none. It never installs a second copy
beside another installer's. To run Olivares AI's own copy instead, use `olivares tool install`.

## Use an installed MCP server in sessions

Add the installed release as a local MCP server, pinned to its version:

```sh
olivares mcp add rea --tool rea@1.0.0 -- serve
olivares mcp enable rea
```

The engine takes the command and the SHA-256 of the executable from the
verified install. A version that is not installed here is refused. A session
start whose executable no longer has that digest is refused with
`process_start`; reinstall the release or pin the server again. Add
`--egress-host <host>` to limit the server's network to those HTTPS hosts.

A new server reaches no session until you say who reaches it. Give it to
every session, or to the targets skills use, to a person or to a group:

```sh
olivares mcp assign rea --reach everyone
olivares mcp assign rea --workspace <workspace-id>
olivares mcp assign rea --agent <agent-id>
olivares mcp assign rea --target user:<user-id>
olivares mcp unassign rea --workspace <workspace-id>
```

A session gets the server's tools when its reach is every session, or when its
workspace, registered folder, template, agent groups, agent, the session itself,
the person who started it or a group that person is in is a target. A person as
target is part of Olivares AI Engineer, a group of Olivares AI Business. A server
that existed before 0.10 without a target keeps reaching every session;
`olivares mcp ls` shows who each server reaches. Every change is in the audit
ledger.
