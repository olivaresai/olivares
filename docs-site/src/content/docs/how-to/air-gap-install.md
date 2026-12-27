---
title: Install in an air-gapped environment
description: >-
  Assemble a signed Air-Gap Kit on a connected host, carry it across the gap,
  verify every artifact offline, import packages and AI tools, mirror images
  and charts by digest, and operate with zero outbound network access.
---

Air-gapped installation, offline update bundles, local mirroring, and external-anchored offline leases are available under an Olivares AI Enterprise contract. See [License scope](/explanation/open-core-and-licensing/) for edition boundaries.

## Edition boundaries

The `olivares airgap` command group enforces edition rules fail-closed before reading a bundle or changing local state:

| Command or setting | Community | Business | Enterprise (contract) |
|---|---|---|---|
| `olivares airgap verify` | Allowed (read-only offline check) | Allowed (read-only offline check) | Allowed |
| `olivares airgap status` | Read-only mode and health | Read-only mode and health | Full status |
| `olivares airgap bundle` | Refused (exit `9`) | Refused (exit `9`) | Allowed |
| `olivares airgap import` | Refused (exit `9`) | Refused (exit `9`) | Allowed |
| `olivares airgap mirror` | Refused (exit `9`) | Refused (exit `9`) | Allowed |
| `olivares airgap lease {request,install,status}` | Refused (exit `9`) | Refused (exit `9`) | Allowed |
| `olivares upgrade --bundle <path> --check` | Allowed (verify-only) | Allowed (verify-only) | Allowed |
| `olivares upgrade --bundle <path>` (install) | Refused (exit `9`) | Refused (exit `9`) | Allowed |
| `OLIVARES_AIRGAP=1` (zero-egress fence) | Allowed (security floor) | Allowed | Allowed |

Notes on boundaries:

- **Offline governance transfer vs. software kits:** `olivares ddil` (Business and Enterprise) transfers governance state (audit segments, policy snapshots, and evidence) between disconnected sites. `olivares airgap` (Enterprise) transfers software binaries, OS package repositories, OCI images, Helm charts, pinned AI tool tarballs, and offline leases.
- **Stored data stays yours:** If an offline Enterprise lease expires, new Enterprise mutations are refused with `403 edition_required` (CLI exit `9`), while all stored data remains readable, exportable, and removable.

## Before you disconnect

Plan these prerequisites before moving a server into a disconnected network:

- **Deployment binding for offline leases:** If your Olivares AI Enterprise license uses the `instance-lease-v1` policy (which replaces the 72-hour online instance lease with an offline lease under `olivares airgap lease`), the server must complete one online `olivares license connect start` while it still has network access to create an active deployment binding in `<data-dir>/connect/state.json`. There is no offline command to create a deployment binding; running `olivares airgap lease request` on a server that has never been bound fails with `no active deployment binding in this data directory`. Only Enterprise contract licenses issued without `instance-lease-v1` run with no initial online connection.
- **Hardware anchor access for the service:** On a packaged Linux host or Olivares AI Server using a TPM 2.0 offline lease (`tpm2_nv`), `olivares.service` runs with `PrivateDevices=true` and `User=olivares`, which hides `/dev/tpmrm0` from the engine. Plan the systemd drop-in—and, on SELinux enforcing hosts, the `olivares_airgap_tpm` boolean—documented in [External-anchored offline lease](#3-external-anchored-offline-lease) so the running service can open `/dev/tpmrm0`.

## 1. Build the bundle (online, once)

On a connected staging host running an Olivares AI Enterprise build, assemble and sign a deterministic Air-Gap Kit (`.tar.gz` works on every supported Linux host including minimal Olivares AI Server images without `zstd`; `.tar.zst` is also supported natively by `olivares airgap` when you carry the Enterprise binary separately or have `zstd` installed on the target):

```bash
olivares airgap bundle \
  --version <version> \
  --set ent \
  --channel stable \
  --ota-dir ./dist/ota \
  --rpm-dir ./dist/packages/rpm \
  --rpm-gpg ./dist/trust/rpm-gpg.asc \
  --image registry.example.com/olivares/engine@sha256:<digest> \
  --fips-image registry.example.com/olivares/engine-fips@sha256:<digest> \
  --chart ./dist/chart/olivares-<version>.tgz \
  --tools-dir ./dist/tools \
  --sbom-dir ./dist/sbom \
  --vex-dir ./dist/vex \
  --provenance-dir ./dist/provenance \
  --sign-key @/secure/ota-priv.b64 \
  --cosign-pubkey /secure/cosign.pub \
  --expires-in 2160h \
  --min-version <min-version> \
  --out ./olivares-airgap-<version>-ent.tar.gz \
  -o json
```

Every `olivares airgap` subcommand accepts `-o json` or `-o text` for change-control logs and automation.

Key bundle options:

- `--ota-dir <dir>`: Local OTA directory containing `manifest.json`, `manifest.json.sig`, and engine binary archives.
- `--rpm-dir <dir>` and `--deb-dir <dir>` (with `--rpm-gpg <file>` and `--apt-gpg <file>`): Signed local DNF/RPM and APT/DEB package repositories for Linux hosts and Olivares AI Server appliances. For an offline Server edition switch, `--rpm-dir` must contain the complete signed entitled RPM channel with its original signed metadata (`repodata/repomd.xml` and `repodata/repomd.xml.asc`), including `olivares-business` and `olivares-selinux` (`1.0.0-69` or newer when upgrading from an older policy); regenerated metadata is refused at the repository key pin.
- `--image <ref>`, `--fips-image <ref>`, `--stig-image <ref>`, `--collector-image <ref>`: Repeatable digest-pinned OCI images saved as offline OCI layouts.
- `--tools-dir <dir>`: Directory containing `tools-index.v1.json` (`schema_version: 1`) and pinned official AI tool tarballs.
- `--expires-in <duration>`: Anti-freeze expiry window (default `2160h` / 90 days).
- `--revoke-serial`, `--revoke-holder`, `--license-key-epoch`: Embed offline license revocation list (CRL) updates into the kit.

### What the bundle contains

```text
olivares-airgap-<version>-<set>/
├── airgap-manifest.v1.json          # Top-level signed kit manifest (verbatim bytes signed)
├── airgap-manifest.v1.json.sig      # Detached Ed25519 signature (OTA release key)
├── checksums.sha256                 # SHA-256 of every payload file (sorted POSIX paths)
├── checksums.sha256.sig             # Detached Ed25519 signature over checksums.sha256
├── VERIFY.md                        # Offline verification and import walkthrough
├── trust/
│   ├── ota.pub                      # Informational OTA public key (never used as trust root)
│   ├── cosign.pub                   # Cosign public key (SHA-256 pinned in airgap-manifest.v1.json)
│   ├── rpm-gpg.asc                  # Optional GPG public key for RPM/DNF repository verification
│   └── apt-gpg.asc                  # Optional GPG public key for APT/DEB repository verification
├── ota/                             # Directly consumable by `olivares upgrade --bundle ./ota`
│   ├── manifest.json                # Release manifest (schema_version: 1, verbatim signed)
│   ├── manifest.json.sig            # Detached Ed25519 signature
│   └── olivares_<ver>_<os>_<arch>.tar.gz
├── packages/
│   ├── rpm/                         # Local DNF repository (repodata/repomd.xml + .asc + *.rpm)
│   └── deb/                         # Local APT repository (Release, Release.gpg, Packages.gz, *.deb)
├── oci/                             # Offline OCI Image Layouts pinned by digest
│   ├── digests.txt                  # Canonical repo@sha256:... list
│   ├── engine-standard-<arch>/
│   ├── engine-fips-<arch>/          # Optional FIPS 140-3 variant
│   ├── engine-stig-<arch>/          # Optional STIG-hardened variant
│   └── collector-<arch>/            # Optional edge collector image
├── chart/
│   ├── olivares-<chart-ver>.tgz     # Packaged Helm chart
│   ├── olivares-<chart-ver>.tgz.sig # Detached cosign signature (offline, no transparency log)
│   └── olivares-<chart-ver>.tgz.prov
├── tools/                           # Offline local AI tool mirror
│   ├── tools-index.v1.json          # Unified index (schema_version: 1, SHA-256, SPDX license)
│   └── <tool>/<version>/<tool>_<version>_<os>_<arch>.tar.gz
└── supply-chain/
    ├── sbom/                        # CycloneDX 1.6 and SPDX documents
    ├── vex/                         # OpenVEX documents
    └── provenance/                  # SLSA provenance documents
```

Carry the archive across the air gap on read-only media or an approved courier mount (for example `/mnt/courier/olivares-airgap-<version>-ent.tar.gz`).

## 2. Verify and mirror inside the gap

### Verify the entire kit offline (zero network)

Run `olivares airgap verify` on any disconnected host (Community, Business, or Enterprise). It performs no network calls and modifies no local state:

```bash
olivares airgap verify \
  --bundle /mnt/courier/olivares-airgap-<version>-ent.tar.gz \
  -o json
```

Optional verification flags: `--pubkey <base64|@file>` (defaults to the binary's embedded OTA key), `--cosign-pubkey <file>` (external cosign trust pin), `--require-fips`, `--require-stig`, `--require-tools`, `--installed-version <X.Y.Z>`, and `--now <rfc3339>`.

Verification executes fail-closed in this strict order:

1. **Archive safety:** Rejects symlinks, hardlinks, device nodes, `..` traversal, backslashes, and oversized entries before extraction.
2. **Primary trust root (Ed25519 OTA key):** Verifies `airgap-manifest.v1.json.sig` over verbatim `airgap-manifest.v1.json` bytes against the embedded OTA key or `--pubkey`. `trust/ota.pub` inside the bundle is never trusted as a root.
3. **Freshness and anti-rollback:** Rejects missing or expired `expires_at` (anti-freeze) and checks `--installed-version >= min_version` when supplied.
4. **Full-tree checksum binding:** Verifies `checksums.sha256.sig` with the OTA key and confirms every regular file in the bundle is listed with a matching SHA-256 (no unlisted or missing files).
5. **OTA cross-check:** Verifies `ota/manifest.json.sig`, asserts matching version and channel, and checks every platform archive digest.
6. **Secondary trust roots and layout coverage:** Confirms `trust/cosign.pub`, `trust/rpm-gpg.asc`, and `trust/apt-gpg.asc` SHA-256 digests match `trust_roots`, validates `oci/digests.txt` and layout directories, and checks Helm chart and signature presence. Full offline cosign signature verification (`--local-image --insecure-ignore-tlog` and `verify-blob --insecure-ignore-tlog`) executes during `olivares airgap mirror`.
7. **Packages, tools, and supply-chain artifacts:** Verifies all `.rpm`/`.deb` packages and repository metadata digests, `tools/tools-index.v1.json` (`schema_version: 1`) and tool tarballs, and all SBOM, VEX, and SLSA files.

### Import on a Linux host or Server appliance

`olivares airgap import` requires an **Olivares AI Enterprise** binary and a live local Olivares AI Enterprise license. Installed Community and Business binaries refuse `olivares airgap import` with exit `9`.

#### Air-gapped Server edition switch (Community to Enterprise)

On an air-gapped Olivares AI Server appliance switching from Community to Enterprise (the Server must already run a release newer than Olivares AI Server 1.0.0<!-- release-fixed -->, which lacks `olivares airgap` and air-gap mode in `olivares-entitled-repo`):

1. **Copy the kit into a root-owned `0700` directory and verify that copy offline** so the file cannot change on the courier medium between verification and extraction:

```bash
sudo install -d -m 0700 /root/olivares-ent-bootstrap
sudo cp /mnt/courier/olivares-airgap-<version>-ent.tar.gz /root/olivares-ent-bootstrap/
sudo olivares airgap verify \
  --bundle /root/olivares-ent-bootstrap/olivares-airgap-<version>-ent.tar.gz \
  -o json
```

2. **Extract the Enterprise `olivares` binary** from that verified `.tar.gz` copy's `ota/` archive (this uses only `tar` and `gzip`, which are preinstalled on every supported Linux host including Olivares AI Server; if you bundled `.tar.zst`, copy the Enterprise `olivares` binary onto the courier media alongside the kit or extract on a host with `zstd`):

```bash
sudo tar --no-same-owner -xzf /root/olivares-ent-bootstrap/olivares-airgap-<version>-ent.tar.gz \
  -C /root/olivares-ent-bootstrap --wildcards '*/ota/olivares_*_linux_<arch>.tar.gz'
sudo sh -c 'tar --no-same-owner -xzf /root/olivares-ent-bootstrap/*/ota/olivares_*_linux_<arch>.tar.gz -C /root/olivares-ent-bootstrap olivares'
```

3. **Persist `OLIVARES_AIRGAP=1` in `/etc/olivares/olivares.env` first, then install the Enterprise license.** Writing the environment line before `license install` ensures that `olivares-entitled-repo.path` (which wakes on `license.changed`) already sees air-gap mode and makes no outbound network attempt. Use a plain `OLIVARES_AIRGAP=1` line with no `export` prefix and no trailing backslash on the preceding line; `--switch-edition` refuses before staging (exit `15`) if `/etc/olivares/olivares.env` does not enable `OLIVARES_AIRGAP` in a form that both `systemd` and `olivares-entitled-repo` accept:

```bash
sudo grep -Eq '^[[:space:]]*OLIVARES_AIRGAP=' /etc/olivares/olivares.env \
  || echo 'OLIVARES_AIRGAP=1' | sudo tee -a /etc/olivares/olivares.env >/dev/null
sudo olivares license install /mnt/courier/license.key --data-dir /var/lib/olivares
```

*(If `/etc/olivares/olivares.env` already contains `OLIVARES_AIRGAP=0`, `false`, or an `export` prefix, replace that line with a plain `OLIVARES_AIRGAP=1` line.)*

4. **Run the Enterprise binary as root with `--switch-edition --yes`**, then remove the temporary bootstrap directory:

```bash
sudo /root/olivares-ent-bootstrap/olivares airgap import \
  --bundle /root/olivares-ent-bootstrap/olivares-airgap-<version>-ent.tar.gz \
  --switch-edition \
  --yes
sudo rm -rf /root/olivares-ent-bootstrap
```

`olivares airgap import` runs the full `verify` chain first, refuses downgrades against any previously installed kit in `<data-dir>/airgap/installed-kit.json` (older semver version or creation timestamp, unless `--allow-downgrade` is explicitly passed), and atomically stages:

- OTA binary archives at `<data-dir>/airgap/ota/current`,
- Local signed RPM repository at root-owned `/var/lib/olivares-airgap/repo/rpm/current` with `/var/lib/olivares-airgap/repo/state.json` (and DEB repository when present),
- Pinned AI tool tarballs at `<data-dir>/airgap/tools/current` (`0755` directories and `0644` files so the `olivares` service account can install tools offline) with rewritten relative paths in `<data-dir>/airgap/tools/tools-index.v1.json`,
- Monotonic offline CRL updates at `<data-dir>/license-crl.json`.

With `OLIVARES_AIRGAP=1` in `/etc/olivares/olivares.env`, `olivares-entitled-repo` skips online `olivares license connect dnf-refresh`, verifies that `/var/lib/olivares-airgap/repo` and its `state.json` (`schema_version: 1`) are root-owned and not group- or world-writable, verifies `repomd.xml` SHA-256 and `repomd.xml.asc`, verifies that the local RPM GPG key fingerprints are a subset of the root-owned pinned release key at `/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository`, writes `/etc/yum.repos.d/olivares-entitled.repo` pointing to `baseurl=file:///var/lib/olivares-airgap/repo/rpm/current` with `gpgcheck=1` and `repo_gpgcheck=1`, and disables the online `olivares.repo`. `olivares-edition.service` then swaps packages from the local `file://` repository with zero network access and starts `olivares.service` in air-gap mode.

Confirm the switched edition and that the **running service** itself carries `OLIVARES_AIRGAP=1` (reading `/proc/<MainPID>/environ`, not the interactive shell):

```bash
olivares version
sudo sh -c 'tr "\0" "\n" < "/proc/$(systemctl show -p MainPID --value olivares.service)/environ"' | grep '^OLIVARES_AIRGAP='
sudo env OLIVARES_AIRGAP=1 olivares airgap status -o json
```

*(Run `airgap status` with `sudo` on packaged installs; without it, `/var/lib/olivares` is not readable and staged tools and the revocation list read as absent. Note that `olivares doctor --airgap` checks the CLI process's own environment rather than `olivares.service`; use the `/proc/<MainPID>/environ` check above to verify the running service.)*

#### Standalone Enterprise binary hosts (`--apply`)

On a host that already runs a standalone **Olivares AI Enterprise** binary install (not a `.rpm`/`.deb` package or Olivares AI Server), run `airgap import --apply --yes` from that installed binary so `upgrade --bundle` replaces the installed binary in place:

```bash
export OLIVARES_AIRGAP=1
sudo -E olivares airgap import \
  --bundle /mnt/courier/olivares-airgap-<version>-ent.tar.gz \
  --data-dir /var/lib/olivares \
  --apply \
  --yes
```

*(Switching a standalone Community binary installation to Enterprise offline is not covered.)*

### Mirror into your private registry by digest

On a disconnected bastion with access to your internal OCI registry, push the verified images and Helm chart by digest:

The bastion needs `cosign` and `crane`, and `helm` when the kit carries a chart. The kit does not include them: download them on a connected machine, verify them, and carry them across with the kit. Every image must be signed with the `cosign` key whose public half you passed to `--cosign-pubkey`; an image signed only keyless is refused.

```bash
olivares airgap mirror \
  --bundle /mnt/courier/olivares-airgap-<version>-ent.tar.gz \
  --registry registry.internal.example:5000 \
  --values-out ./install-by-digest.yaml \
  -o json
```

`olivares airgap mirror` verifies the bundle offline, verifies every OCI image layout (`cosign verify --local-image --insecure-ignore-tlog`) and Helm chart signature (`cosign verify-blob --insecure-ignore-tlog`) against the bound `cosign.pub`, loads every OCI layout (including FIPS/STIG variants when present) and the Helm chart into the target registry, asserts exact digest preservation on the registry, and emits a digest-pinned `install-by-digest.yaml` Helm values override.

### Install by digest, never by tag

Deploy the chart using the generated digest-pinned values file so Kubernetes never resolves a mutable tag:

```bash
helm upgrade --install olivares oci://registry.internal.example:5000/charts/olivares \
  --version <version> \
  -f ./install-by-digest.yaml \
  --namespace olivares \
  --create-namespace
```

## 3. External-anchored offline lease

Enterprise air-gapped deployments replace the standard 72-hour online instance lease with a contract-scoped offline lease (`olivares.enterprise.offline-lease.v1`, up to 365 days, default 90 days) anchored to hardware or an approved external counter to prevent VM snapshot and wall-clock rollback:

1. **Generate a hardware-anchored request on the disconnected node** as root (required on packaged installs to read `<data-dir>/connect/` and access `/dev/tpmrm0`). Redirect `--out -` so the challenge file is owned by your shell account rather than written `root:root 0600`, or write directly onto your courier media (`--out /mnt/courier/lease-request.json`):
   ```bash
   sudo olivares airgap lease request --data-dir /var/lib/olivares --out - > ./lease-request.json
   ```
   Supported anchors (selected in preference order when `--anchor auto`):
   - `tpm2_nv`: TPM 2.0 NV monotonic counter certified by a persistent Attestation Key (`TPM2_NV_Certify`) via `/dev/tpmrm0` (device configurable via `OLIVARES_AIRGAP_TPM_DEVICE` / `TPM2TOOLS_TCTI` or `--tpm-device`; NV index via `OLIVARES_AIRGAP_TPM_NV_INDEX` or `--tpm-nv-index`, default `0x01800001`; persistent AK handle via `OLIVARES_AIRGAP_TPM_AK_HANDLE` or `--tpm-ak-handle`, default `0x81010002`).
   - `pkcs11_hsm`: Non-exportable PKCS#11 HSM key via a pure-Go Unix-socket agent (`OLIVARES_AIRGAP_PKCS11_SOCKET` / `OLIVARES_AIRGAP_PKCS11_KEY_ID` or `--pkcs11-socket` / `--pkcs11-key-id`).
   - `courier_counter`: Software fallback requiring an explicit contract flag (`allow_software_offline_anchor`) in the signed license, combined with monotonic clock fencing and out-of-band courier renewal.
2. **Sign the request** through your connected Olivares AI Enterprise licensing channel to obtain the signed offline lease file.
3. **Install the lease, restart the service, and inspect the result on the disconnected node** as root (`lease install` transfers ownership of `<data-dir>/connect/offline-lease.json` to the service account; restarting ensures any paid module that was off when the service started comes up):
   ```bash
   sudo olivares airgap lease install --data-dir /var/lib/olivares --lease /mnt/courier/offline-lease.json
   sudo systemctl restart olivares.service
   sudo olivares airgap lease status --data-dir /var/lib/olivares -o json
   sudo journalctl --no-pager -u olivares.service _SYSTEMD_INVOCATION_ID="$(systemctl show -p InvocationID --value olivares.service)" | grep -Ei 'offline lease|instance lease changed'
   ```
   `lease status` checks the lease with the access of the account that runs it, not with the service's. The last line of the `journalctl` output must be `instance lease changed` with `active=true`.

### Grant `olivares.service` access to `/dev/tpmrm0` (TPM 2.0 offline leases on packaged hosts)

The packaged `olivares.service` unit keeps `PrivateDevices=true` and runs as `User=olivares` so hosts that do not use a TPM keep the narrowest sandbox. When you anchor an offline lease in a TPM 2.0 device (`tpm2_nv`), add a systemd drop-in so the running engine can open `/dev/tpmrm0`:

Measured `/dev/tpmrm0` ownership across supported Linux systems:

| System | Default `/dev/tpmrm0` owner and mode | Prerequisite before creating the drop-in | Group for `SupplementaryGroups=` |
|---|---|---|---|
| **AlmaLinux 10** (Olivares AI Server base) | `root:tss` `0660` (`60-tpm-udev.rules` preinstalled) | None (`tss` group exists out of the box) | `tss` |
| **Ubuntu 24.04 LTS** | `tss:tss` `0660` (`tpm-udev` preinstalled) | None (`tss` group exists out of the box) | `tss` |
| **Debian 13** | `root:root` `0600` (no `tss` group by default) | Install `tpm-udev` (or `tpm2-tools`) before enabling the drop-in, so udev sets `tss:tss` `0660` | `tss` |

*(Always confirm the owning group on your host first with `stat -c '%U:%G %a' /dev/tpmrm0`; systemd refuses to start a unit if `SupplementaryGroups=` names a group that does not exist.)*

Create `/etc/systemd/system/olivares.service.d/20-tpm-airgap.conf`, reload systemd, enable the SELinux boolean (on SELinux enforcing hosts), and restart `olivares.service`:

```bash
sudo install -d -m 0755 /etc/systemd/system/olivares.service.d
sudo tee /etc/systemd/system/olivares.service.d/20-tpm-airgap.conf >/dev/null <<'EOF'
[Service]
BindPaths=-/dev/tpmrm0
DeviceAllow=/dev/tpmrm0 rw
SupplementaryGroups=tss
EOF
sudo systemctl daemon-reload
```

On SELinux enforcing hosts (such as AlmaLinux 10 and Olivares AI Server), enable the off-by-default `olivares_airgap_tpm` boolean **before** restarting the service so the `olivares_t` service domain can open, read, and write `/dev/tpmrm0`. This boolean is not needed on hosts that do not use a TPM 2.0 offline lease:

```bash
sudo setsebool -P olivares_airgap_tpm on
```

Then restart `olivares.service`. This is required even if the service is already running: a paid module that was off when the service started answers `404 module_not_enabled` until the next start:

```bash
sudo systemctl restart olivares.service
```

Verify that systemd applied the drop-in, that the SELinux boolean is on (on SELinux hosts), and that the `olivares` service account can open `/dev/tpmrm0` read-write inside the unit's mount namespace:

```bash
systemctl show -p PrivateDevices -p BindPaths -p DeviceAllow -p SupplementaryGroups olivares.service
getsebool olivares_airgap_tpm
sudo nsenter --mount="/proc/$(systemctl show -p MainPID --value olivares.service)/ns/mnt" \
  runuser -u olivares -G tss -- sh -c 'exec 3<>/dev/tpmrm0 && echo "olivares service namespace: /dev/tpmrm0 rw OK"'
sudo journalctl --no-pager -u olivares.service _SYSTEMD_INVOCATION_ID="$(systemctl show -p InvocationID --value olivares.service)" | grep -Ei 'offline lease|instance lease changed'
```

*(Note: `nsenter … runuser` does not run in the `olivares_t` SELinux domain, so it can print `rw OK` even when `olivares_airgap_tpm` is off. Check both `getsebool olivares_airgap_tpm` and that the last line of the `journalctl` output is `instance lease changed` with `active=true`.)*

To remove TPM access from `olivares.service` later:

```bash
sudo rm -f /etc/systemd/system/olivares.service.d/20-tpm-airgap.conf
sudo setsebool -P olivares_airgap_tpm off
sudo systemctl daemon-reload
sudo systemctl restart olivares.service
```

## 4. Local AI tool mirror (`OLIVARES_TOOL_MIRROR_DIR`)

When `OLIVARES_AIRGAP=1` is set, AI tool planning and installation default `OLIVARES_TOOL_MIRROR_DIR` to `<data-dir>/airgap/tools` (for example `/var/lib/olivares/airgap/tools`).

- **In air-gap mode (`OLIVARES_AIRGAP=1`):** `olivares agent tool plan` and `olivares agent tool install` (and server-side tool install jobs) resolve exclusively from the verified local mirror (`tools-index.v1.json`, `schema_version: 1`, with SHA-256 verification and semver version selection). Any attempt to install a tool or version not present in the mirror fails closed with zero outbound network attempts.
- **When `OLIVARES_TOOL_MIRROR_DIR` is explicitly set in connected mode:** Tool installation resolves and verifies strictly against that local mirror and fails closed on missing or tampered entries instead of silently bypassing the mirror.

## Nothing calls out inside the gap

Set `OLIVARES_AIRGAP=1` (parsed as a Go boolean: `1`, `true`, `TRUE`) on every disconnected node. This zero-egress fence is available in all editions:

- `OLIVARES_TOOL_RELEASE_CHECK` is forced off (even if set in the environment), preventing 6-hour vendor version checks.
- Background online OTA update checks (`core/updatecheck`) are disabled; `olivares upgrade --bundle` reads local bundles and Air-Gap Kit v1 archives offline.
- `olivares-entitled-repo` skips online `olivares license connect dnf-refresh`, verifies the root-owned local `file://` RPM repository, and keeps the online `olivares.repo` disabled.
- `olivares agent tool` installs from `OLIVARES_TOOL_MIRROR_DIR` with zero vendor CDN calls and fails closed if a requested tool is absent.
- Enterprise offline leases (`olivares airgap lease`) evaluate locally against the configured hardware or contract-flagged anchor without contacting the licensing service.
- A fail-closed transport dial guard wraps `http.DefaultTransport` and every custom outbound `http.Transport` across the engine, CLI, modules, and connectors, explicitly disabling `HTTP_PROXY` and `HTTPS_PROXY` resolution so proxies cannot tunnel past the guard. Only loopback (`127.0.0.0/8`, `::1/128`), Unix domain sockets, and explicitly configured local/LAN targets listed in `OLIVARES_AIRGAP_ALLOW_CIDRS` (such as an internal inference server or a local OIDC identity provider) are permitted. Any blocked dial fails closed, writes an `airgap.egress.blocked` warning to the engine log, and increments the in-process `egress_blocked_total` counter reported by `olivares airgap status -o json`.
- A connector that runs as a program of its own, such as the cloud queue connectors, starts with the same list and applies the same guard to its HTTP connections. The engine log names each connection that such a connector refuses; `egress_blocked_total` does not count them. A third-party connector does the same once it is rebuilt with the current Go SDK.
- The server asks for its own certificate only at an ACME authority and a DNS provider that are on the server or in `OLIVARES_AIRGAP_ALLOW_CIDRS`. The DNS services of Alibaba Cloud, AWS, Azure, Baidu AI Cloud, Huawei Cloud, Selectel, Volcano Engine, and Yandex Cloud are refused whatever the list holds; `olivares certificate acme show` says so.

Verify the zero-egress posture on the running service and local kit health at any time:

```bash
sudo sh -c 'tr "\0" "\n" < "/proc/$(systemctl show -p MainPID --value olivares.service)/environ"' | grep '^OLIVARES_AIRGAP='
sudo env OLIVARES_AIRGAP=1 olivares airgap status -o json
OLIVARES_AIRGAP=1 olivares doctor --airgap
```

*(Run `airgap status` with `sudo` on packaged installs so staged tools and the revocation list are readable. Note that `olivares doctor --airgap` checks the CLI process's own environment, not `olivares.service`; use the `/proc/<MainPID>/environ` check above to verify the running service.)*

### Connections the fence does not check

The fence checks HTTP, HTTPS, and WebSocket connections. `OLIVARES_AIRGAP=1` neither refuses nor counts the connections below, which use another protocol or belong to another program:

| Connection | What makes it |
|---|---|
| PostgreSQL | The server's database, the PostgreSQL content source, and the `pgvector` index |
| Message brokers | Kafka, AMQP, MQTT, and NATS, including NATS as the event bus |
| Email | The SMTP destination |
| LDAP and KMIP | Sign-in and sync with a directory, the LDAP connector, and the KMIP connector |
| Logs, telemetry, and network flows | Syslog, OTLP over gRPC (the default of `OLIVARES_OTEL_PROTOCOL`), and Cilium Hubble |
| Industrial protocols | Modbus TCP and OPC UA |
| Links between nodes | An edge collector or a fleet node, to its server |
| Network folders | NFS and SMB shares |
| DNS | The host's resolver, and the name servers of a zone when a certificate is proved by DNS |
| Programs that the server starts | Git, OpenTofu, the package manager, the container engine when it pulls an image, Ollama when it downloads a model, and an MCP server that runs as a command without a list of egress hosts |
| Sessions | What a tool or a command opens without the session's proxy, such as Git over SSH or a database client |

On a disconnected site, make the host or network firewall refuse every destination that is not yours. See [Network destinations per tool](/reference/network-destinations/).

## FIPS / STIG variants

Include hardened container images during bundle creation with `--fips-image` (FIPS 140-3 Go crypto build) and `--stig-image` (STIG-hardened image). Enforce their presence during offline verification before mirroring:

```bash
olivares airgap verify \
  --bundle /mnt/courier/olivares-airgap-<version>-ent.tar.gz \
  --require-fips \
  --require-stig
```

`olivares airgap mirror` preserves the exact digests of standard, FIPS, and STIG variants in the target registry and records each variant in the generated Helm values file.

## See also

- [Get started in an air-gapped site](/tutorials/getting-started/air-gapped/)
- [License scope](/explanation/open-core-and-licensing/)
