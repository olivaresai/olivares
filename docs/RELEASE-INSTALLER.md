<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# Release installer trust contract

Olivares AI has two deliberately different installation paths. They must not be
described as if they begin at the same trust boundary.

## High-assurance path

Each release after this producer lands carries
`olivares-install-<version>.sh`. GoReleaser renders the exact release version
into that script, records its SHA-256 in `checksums.txt`, and uploads it with the
draft. The release workflow signs `checksums.txt` with cosign. An operator who
downloads the installer, `checksums.txt`, its signature and certificate can
verify the release identity and installer digest before running any installer
code. A missing or duplicate checksum row, a bad signature, a digest mismatch,
or a requested version different from the embedded version is a hard failure.

cosign is the verifier and is never optional, but it need not be pre-installed:
both scripts use the `cosign` on PATH and otherwise fetch cosign v2.6.4 from the
sigstore release into their temporary directory, accept it only if its SHA-256
equals the digest pinned in the script (the same per-platform rows
`scripts/assert-cosign-binary.sh` approves; `scripts/check-release-installer.sh`
keeps the two tables equal), and remove it afterwards. The printed plan says which
cosign will be used. `--install-cosign` keeps the verified copy next to `olivares`;
`OLIVARES_COSIGN=/path/to/cosign` names your own. A cosign whose digest differs from
the pin is never executed.

```sh
ver=MAJOR.MINOR.PATCH
tag=$ver
base=https://github.com/olivaresai/olivares/releases/download/$tag
curl -fsSLO "$base/olivares-install-$ver.sh"
curl -fsSLO "$base/checksums.txt"
curl -fsSLO "$base/checksums.txt.sig"
curl -fsSLO "$base/checksums.txt.pem"
cosign verify-blob \
  --certificate checksums.txt.pem \
  --signature checksums.txt.sig \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
grep " olivares-install-$ver.sh\$" checksums.txt | sha256sum --check
sh "olivares-install-$ver.sh" --version "$tag" --dry-run
sh "olivares-install-$ver.sh" --version "$tag" --user
```

The second stage itself repeats release-identity and archive-digest verification
before installing the binary. It has no cosign bypass. sudo runs only after a yes at the
terminal, in one case: a host that lets sessions start only from the signed package
(Ubuntu 24.04 and later). The installer shows the command first and runs exactly that
command. With no terminal, `CI=1` or `OLIVARES_NONINTERACTIVE=1` it asks nothing, prints
the command and exits 1. A
binary-only installation remains the default; `--user` or `--system` explicitly
adds the service adapter carried inside that same verified archive.

**Installer qualification.** The dedicated workflow runs in Debian stable,
Ubuntu 24.04 LTS, Fedora, openSUSE Leap and
Alpine containers and on a hosted macOS 14 runner. The macOS leg runs on a
maintainer dispatch, which includes the dispatch the release workflow makes after each
publication, and on the public release pull request (a `release/*` branch of the public
repository itself, never a fork), before the tag exists. It checks path, mode, owner and
reported version by content. Pull requests qualify an archive built from that
PR head, including its service helper and templates, without downloading a tag
that may not be published yet. These are unsigned development payloads; they do
not qualify release signatures. On `release: published`, the download uses the
event's exact tag. Manual dispatch accepts a published `release_version` and
defaults to `RELEASE-VERSION`. The release workflow also dispatches this matrix
after successful publication, because publication using `GITHUB_TOKEN` does not
trigger a `release` workflow run. Those runs qualify the signed public payload first,
then this commit's candidate with the opt-in service and `doctor -o json` TLS probes.
No-network release runs execute the dry-run but return unmeasurable, not green.
In the private repository no pull request starts a job of this workflow; a maintainer dispatch
runs the Linux legs there without the preprod variable. A dispatch with `candidate`
left false builds no archive: it needs a published `release_version` (it downloads that tag from the public
releases), and on a commit whose version is not published it ends in the unmeasurable answer, not green.
A dispatch there with `candidate: true` (and `release_version` empty) builds this commit's installer archive,
as a pull request does, and installs from it on the five userlands: that is how a release candidate that is
not published yet qualifies its own installers. It is an unsigned development payload; it does not exercise
the public download URL or the `checksums.txt` of a release, which stay for after publication.
The release train qualifies a draft before publication by calling this workflow from the default branch with the
release (`MAJOR.MINOR.PATCH`) and the release's commit (40 hexadecimal characters). No checkout takes that commit
as given: each leg checks out the workflow's own commit, with the repository's tags, and its next step proves that
the commit is the one this repository's tag of the release points to. Only then does it check out exactly that
commit, detached, and confirm that `HEAD` is that commit before the release's installer and service files run.
A commit that is not the tagged release's is refused before any of its files runs.
This matrix does not certify native
package-manager installation; package repositories remain a separate qualification.

Qualification evidence must include both workflow run URLs: a release PR run
using that PR head's archives and a published-assets run using the exact release
tag. Record the head SHA, event and results for all six platforms; a skipped leg
does not qualify. Hermetic fixtures and a native install of an older binary do
not establish either result. Keep release qualification open until both runs
pass, with any pending run tracked explicitly.

**Signed package repositories.** Signed DNF (`rpm-md`), APT (`deb822`), and APK package
repositories are live at `https://packages.olivares.ai`. DNF and APT metadata are signed
with the production repository OpenPGP key
(`https://packages.olivares.ai/olivares-packages.asc`, fingerprint
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`), and APK indexes are signed with the
production APK RSA public key (`https://packages.olivares.ai/olivares-packages-apk.rsa.pub`).
Operators install the repository definitions from `https://packages.olivares.ai/olivares.repo`
(AlmaLinux, RHEL, Rocky Linux, Fedora, openSUSE Leap 16.0),
`https://packages.olivares.ai/olivares.sources` (Debian, Ubuntu), or
`https://packages.olivares.ai/stable/apk` (Alpine Linux), with the verified GitHub Release assets
remaining available as a direct fallback.

## Convenience HTTPS bootstrap

The HTTPS bootstrap is a convenience path, not a pre-verification of its own bytes.
Its printed plan says so. It downloads the versioned second stage and verifies that
stage against the cosign-signed checksum manifest before executing it. CI, pipes and
other non-interactive callers must pass `--version`; `--dry-run` performs no download
or filesystem mutation.

The route contract is tracked in `deploy/distribution/install-endpoints.json`. Its
status is `live`: `https://olivares.ai/olivares/install.sh` serves `scripts/install.sh`
(which verifies the release with `cosign` before installing) for Linux and macOS, and
`https://olivares.ai/olivares/install.ps1` serves `scripts/install.ps1` for Windows
WSL 2.

As root, on Alpine Linux and on the systems of `packaging/supported-systems.json`, the installer adds
the signed package repository and installs the package with `apt`, `dnf`, `yum`, `zypper` or `apk`. On
every other system it installs the binary. `scripts/test-release-installer.sh` compares the installer
with that list and fails when they differ.

Where a package already installed Olivares AI at `/usr/bin/olivares`, the installer updates that
package, or, where it cannot, changes nothing, prints the command that does and ends with exit
status 1. `--bindir`, `--method`, `--user` and `--system` go on and print a warning.

## Service installation and first boot

The installer selects Linux or macOS and amd64 or arm64, then installs the binary to
an explicitly writable directory. With no service flag it stops there. `--user` and
`--system` opt into one of the adapters shipped in the signed archive:

- systemd user or system service on Linux;
- OpenRC system service on Linux;
- launchd LaunchAgent or LaunchDaemon on macOS.

The systemd policy lives in `packaging/service/systemd.service`. The native release
packager renders it with `scripts/render-package-systemd.sh`; regenerate the checked-in
package copy with `sh scripts/render-package-systemd.sh > packaging/systemd/olivares.service`.
Packages retain `StateDirectory=olivares`, while the archive installer manages its selected
data directory itself. The service-install test checks that both units otherwise agree.
The `systemd-*.service` files in `packaging/service/` are frozen
upgrade-recognition templates, not sources for new units; unedited installs of those releases can
upgrade and operator-edited units remain protected.

`--system` requires an already privileged process: neither stage asks for `sudo` there.
System mode creates a no-login service identity, a 0750 data directory, a create-only
0640 env file, and a 0644 unit (the OpenRC entry point is 0755). User mode keeps all
state below the user's XDG/home paths with a 0700 data directory and 0600 env file.
An existing data/config path with broader modes is a hard failure, and the installer
does not recursively take ownership of an existing system data directory.

`--data-dir` selects the data directory. The tuple's default (`/var/lib/olivares`,
`/Library/Application Support/Olivares`, or the XDG/home path in user mode) records
`"layout": "default"` in the manifest. Any other directory records `"layout": "custom"`
and must satisfy a shape policy rather than an allowlist: absolute and canonical, at
least two levels deep (`/srv/olivares`, never a top-level directory, because a purge
removes it as a tree), not containing the binary, config or unit, with an existing
parent that the adapter never creates under privilege, and with no symbolic link in
any component (the operator passes the resolved path; nothing is rewritten for them).
The directory is rendered into the unit, quoted when it contains a space (systemd
unquotes whole or partial words; OpenRC cannot represent it and refuses). Config and
unit paths stay inside the closed `install_layout`.

The systemd unit sets `ProtectSystem=full`, `ProtectHome=false` and `PrivateTmp=false`:
`/usr`, `/boot`, `/efi` and `/etc` are read-only, and homes and the host's temporary
directories stay visible, so the folders an operator chooses for sessions remain
reachable. Each session's agent tool and stdio MCP servers are confined by the product's
per-folder Landlock policy instead. The adapter renders the data directory the same way
wherever it lies:

| data directory | rendered | effect |
| --- | --- | --- |
| anywhere, including `/home`, `/root`, `/run/user`, `/tmp` and `/var/tmp` | `ReadWritePaths=<data-dir>` | writable by the service account |
| `/dev`, `/proc`, `/sys` (system mode) | refused | kernel and device interfaces, not durable state |

26.10.0 rendered `ProtectHome=` and `BindPaths=` for a data directory under a home or a
temporary directory; that unit is kept only as `systemd-26.10.service` to recognize and
upgrade an unedited install.

`/tmp` and `/var/tmp` are shared, world-writable directories that many distributions
clear on boot or on a timer (`systemd-tmpfiles`), which would delete the estate under a
running service. The installers say so and still render it: the location is the
operator's decision, not the adapter's veto.

A reinstall (an engine upgrade through the same adapter) rewrites the manifest and
carries the AgentOps records a previous run added (`workspace_dir`, `dropin`,
`runtime-env`) the way it carries the account flags, after validating each against the
layout it renders: the workspace must be a canonical absolute path, the drop-in must be
this unit's `agentops.conf`, the runtime env must sit beside this config. Any other
previous record is refused with the manifest path named. An uninstall witness is not
carried: the rendered unit is the witness again.

The service is not started unless `--start` is present. Immediately before touching
the init manager, the adapter validates every `OLIVARES_*` key without printing its
value. First boot stays on loopback with TLS; a started service must answer both
`/livez` and `/readyz` inside a wait bounded twice, at most 60 polling attempts, and a
60-second budget of whole-second wall clock. The remaining budget is read before every
request and every sleep, and each request's 2-second connect and 5-second total limits are
clipped to what is left, so no request starts or runs past the deadline. A response that
arrives after it is refused as a late answer rather than reported healthy. That budget
comes from `date +%s` and POSIX shell has no monotonic clock, so it is subject to clock
adjustment: a backward step stalls the elapsed reading until the clock catches up, and the
real wait can then run past 60 seconds by about the size of that step. The attempt limit
and each request's own limits do not depend on the clock, and the total can exceed the
budget by curl's own shutdown granularity. When the
wait ends without both endpoints healthy, the adapter runs one further probe, bounded
separately at 5 seconds, asking the installed binary for its own `olivares readyz` verdict,
and prints that fixed local diagnosis and remedy. No HTTP response body or header is ever
printed; a probe that could not be measured instead reports the input, TLS or transport
failure that stopped it, in that error's own unfiltered words, which on loopback describe
this host's own engine. The failure leaves the service, its configuration and its data
exactly as installed. A binary without that subcommand is reported as such instead of
being guessed at. The final output names the init-specific log
that holds the one-time token and emits a JSON result. The adapter also records
`<data-dir>/install-manifest.json`, so later lifecycle work can distinguish files it
owns from operator data.

Examples:

```sh
# Per-user systemd/launchd service, installed but not started.
sh "olivares-install-$ver.sh" --version "$tag" --user

# System service: privilege is an explicit act outside the installer.
sudo sh "olivares-install-$ver.sh" --version "$tag" --system --start
```

The installer does not create an administrator, widen listeners, enable insecure TLS,
activate demo data, invent a database DSN, or remove pre-existing data.

## Removal and estate migration

Every service installation records a strict v2 ownership manifest whose paths must belong
to the `install_layout` in the signed release index. Both the installed command and the
verified shell installer expose the same three actions:

```sh
olivares uninstall --plan --data-dir /var/lib/olivares
olivares uninstall --preserve --data-dir /var/lib/olivares
olivares uninstall --purge --data-dir /var/lib/olivares --yes
sh "olivares-install-$ver.sh" --uninstall --plan --data-dir /var/lib/olivares
```

Plan lists the service, binary, unit, identity, configuration, data, logs and keys without
mutation. Preserve stops the service and removes installer-managed software while retaining
configuration, data, logs, keys and their service identity. Purge requires explicit
confirmation; where the data directory is a mount point, it empties it and leaves the directory. The complete manifest is validated before the init manager or filesystem is
touched; any path outside the index returns 2. Package removal applies the preserve policy
while the package manager remains responsible for its own binary and unit. Its systemd hook
stops/disables the service; Alpine validates the manifest without inventing a systemd action.

A manifest with `"layout": "custom"` names a data directory outside the fixed tuples. The
manifest alone never authorizes its removal: the data directory must pass the same shape
policy the adapter applied, and a second, owner-checked witness at a fixed indexed path
must name exactly that directory before even a plan is printed. The first witness is the
unit: only its execution directive counts (`ExecStart=` with continuation lines and
systemd quoting, OpenRC `command_args=`, the launchd `ProgramArguments` program), read
by the same parser `doctor` uses; a mention in a comment, `Environment=`, `ExecStartPre=`
or any other directive never corroborates, and a unit that names several data
directories is refused as ambiguous. When preserve (or an interrupted purge) removes that
unit, it first records an uninstall witness beside the service configuration
(`olivares-uninstall-witness-<digest>.json`, root-owned, never read through a link) that
names the same data directory and unit; that record is the second witness for the later
plan or purge and is removed last by the purge. A manifest with neither witness is refused
with the two options named: re-run the signed installer to render the unit, or remove the
estate by hand. A forged manifest in an arbitrary directory therefore has no witness.
Manifests written before the field existed keep validating as default layouts.

Preserve then purge on one host works in that order. When the witness rather than a
live unit corroborates the estate, the plan keeps every closed-path software file (this
product already removed its own), and it removes the shared configuration files only
when no service definition is live at the unit path, so purging a preserved estate never
removes the unit, binary or configuration of a later installation. A purge removes the
data tree before the manifest and the manifest before the directory, so a purge that
fails inside the tree leaves the manifest and the witness for the retry.

The native AgentOps installer records two more roles and the selected workspace in the
same manifest: `dropin` (`<unit>.d/agentops.conf`, managed, removed by preserve and purge
together with its directory when empty) and `runtime-env` (`agentops.env` beside the
service config, operator content after creation: kept by preserve, removed by purge).
`workspace_dir` is disclosed and never removed by any operation; when it lies inside the
data directory, a purge reports `remove-tree` because the data tree removal covers it,
and a link there is unlinked without following it. `olivares doctor` measures the same
record as `agentops-layout`: drop-in mode and references to the recorded claude `HOME`,
token dir and workspace, runtime env mode (values never read) and the workspace directory.

Migration reuses the existing `olivares dr backup` and `dr restore` contract rather than
adding a second export format. New bundles carry a per-file SHA-256 inventory authenticated
under the operator KEK with `hmac-sha256-kek-v1`. Restore verifies it before writing and
refuses a bundle produced by a newer engine with the required minimum version in the error.
Unsigned older bundles require the explicit `--allow-legacy-unsigned` exception and must be
authenticated separately. Continuity is still proved after import; see the DR runbook.

## Local diagnostic

`olivares doctor` is the host-install diagnostic; `olivares health` remains the
remote subject-health namespace. Doctor measures the build and independent anchor
fingerprints, file modes, manifest, service account, init state, TLS live/readiness,
store status, the secret store's key against the check value the store records
(`secret-store-key`: it fails with «secret store key does not match the key in effect
for this store», the reason the engine then does not start) and installed license. Strict audit verification and a signed-channel
check are opt-in with `--audit-tenant` and `--check-updates`; the latter reports the
measured installed version, available version and signed ordering verdict.

Both text and `-o json` contain key names and paths but never configuration values,
license blobs, tokens or subprocess reports. Its exit contract is: **0 healthy, 1 a
measured defect, and 2 unmeasurable** because at least one required check could not
run. Optional, unrequested checks are `not_applicable`, never silently green.

```sh
olivares doctor --mode user
olivares doctor --mode system --data-dir /var/lib/olivares -o json
```
