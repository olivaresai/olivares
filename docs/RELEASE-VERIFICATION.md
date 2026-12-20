<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->
# Release verification contract

For a self-hosted server that runs with access to your hosts the build pipeline is part of the trust model
(`docs/SECURITY-HARDENING.md`): if the artifact is not verifiably ours, nothing else matters.
This document is the contract for **what accompanies every release** and **exactly
how to verify it**, for a buyer, an auditor, or a distrustful sysadmin.

Releases are built on **GitHub Actions** (the substrate where the OIDC issuer
`https://token.actions.githubusercontent.com` is available, where `slsa-github-generator`
and keyless cosign/Sigstore work natively, and where the OpenSSF Scorecard runs).
The pipeline is `.github/workflows/release.yml`; it builds and signs into a **draft**
release: publishing is a deliberate human action.

## Container first-hour qualification

`release-first-hour.yml` runs nightly on `main` at 02:37 UTC and on manual
dispatch. Pull requests use the cheap `first-hour-literals` check in `pr-check`
to catch removed console literals; the full Docker journey runs outside the PR
path. Roles and structure are proved only by the full journey.

Before creating a stable tag, dispatch `release-first-hour.yml` on the exact
candidate commit. It builds the canonical GoReleaser binary and `Dockerfile.release`
runtime, using the version in `RELEASE-VERSION` and the release license/OTA public
keys. No tag is created and nothing is published.

The job caches the newest published version older than the candidate as `:latest`,
then runs the [Compose Quickstart](../deploy/compose/README.md#quickstart-sqlite-one-command)
with an empty store and a fresh Chromium context. It uses the README's literal
setup-token log filter and leaves Compose image selection unchanged. Before the
browser opens, the running image and executable must match the candidate build;
the binary version, source commit and public-key fingerprints must also match.
Then the same executable runs a chat session (`scripts/session-journey-smoke.sh
--large-output`, a stand-in `claude`, no vendor credential): the tool reads a 3 MiB
file, the long frame must come through whole, the answer after it must arrive, and
the session must stay alive. A session ended by one long output line fails the run
before the browser opens.

It runs on `vars.CI_RUNNER` (the shared self-hosted Docker daemon) or, when that
is unset, on a GitHub-hosted runner; no step differs between them. Each run owns
its Compose project, so its network and volume are its own. A CI-only layer,
`deploy/compose/docker-compose.first-hour.ci.yml`, drops the fixed container name
and publishes only the console, on loopback and a free host port that the script
reads back from Compose; the gRPC port stays unpublished. Before anything is
pulled, the run reads the effective Compose configuration and refuses a Compose
that did not apply the layer, and after `up` it refuses any binding beyond
loopback. The `:latest` cache and the candidate's release tag are daemon-wide, so
a run holds a lock on one host path (`/tmp/olivares-first-hour.lock.d`, shared by
runners that are processes of one host). A second run waits up to 60 minutes
for the owner, then fails explicitly if the lock remains held. The journey step
allows 105 minutes (60 waiting plus 45 executing); the job allows 120 minutes.
At the end the run removes its containers, volumes and network, untags exactly those two tags, and
puts back any image a tag pointed at before the run. The older release image it
pulled as the `:latest` cache stays on the daemon.

The journey walks administrator setup, provider registration, real tool installation,
a session prompt and response, Settings, Workspaces and Sessions. The only
stand-in is a labeled local model provider; vendor-account qualification is not
claimed. O1 covers setup through the first answer. O7 rejects unresolved translation
keys, HTTP codes shown to users, loading over five seconds, console errors,
unexplained disabled primary actions, a console identity whose version differs from
the release, and filesystem-path fields.
Both must PASS.

Artifacts retain the image and executable identities, binary/UI versions, videos,
masked screenshots, `failure-list.json` and the redacted engine log. A load over five
seconds is listed there (`slow`, and `slowDetail` with the page's requests during it:
method, path, status, UTC start, duration, the engine's `request_id`; a request the next
page load tore down carries that as its `error` instead of staying `pending`). O1/O7 verdicts
are printed in the job log. Browser output lives in a child directory so Playwright
cannot clear identity evidence. Traces, HTML action reports and automatic DOM failure
snapshots are disabled because they can contain setup credentials. The workflow runs
`task test:release-first-hour` before the journey to verify evidence rejection,
identity checks, log redaction, artifact retention and browser guards.

To read whether a commit, or one with an identical Git tree, has a successful
first-hour run (`GH_TOKEN` set):

```sh
GITHUB_REPOSITORY=olivaresai/olivares GITHUB_SHA=$(git rev-parse HEAD) \
  bash scripts/check-first-hour-evidence.sh
```

The first-hour journey and race-full are evidence, not prerequisites of the tag:
`release.yml` waits on no other workflow. The tagged commit is the head whose
pull request passed the repository's required checks (`pr-lint`, `pr-build`,
`pr-test`, `pr-web`), and `release.yml` itself checks the tag policy, runs the
vulnerability gate, builds, scans and signs the artifacts.

## Install-route qualification

The install-route gate installs the release candidate's own files by each route the product
ships and reaches a working product. It runs in the private development repository on our
self-hosted release-candidate runner: the release route starts it and the development battery's
hold checks automatically as soon as the release commit is fixed (so both run in parallel with the
public pull-request checks), and refuses to create a release tag unless both are green on that
exact commit. `release.yml`, which runs on the public tag, still waits on no private workflow.
When run with `candidate_tag`, its aggregate job records the candidate's number and the lowercase
SHA-256 of the producer's sorted inventory of filenames and byte digests after the install routes
pass. When `candidate_tag` is left empty, a dispatch (`workflow_dispatch`) builds the
dispatched commit (or an optional `commit` input naming a 40-hex commit on `main`) itself, the way
the candidate is built (with a read-only token; nothing is signed, tagged or published), runs every
leg on those files, and records the verified commit identity (`Installed local build commit=<sha40>`)
in its `release-install-gate` verdict job. The `candidate_tag` input accepts the tag of a draft
candidate release (`community-<version>-rc.N-<sha12>`, built by the private release-candidate
workflow; its files carry `<version>-rc.N`) on that commit. The gate runs one leg per system in
`packaging/supported-systems.json`, the single list INSTALL.md also reproduces:

- **deb** (Debian 12 and 13, Ubuntu 24.04 and 26.04 LTS) and **rpm** (AlmaLinux 10, Rocky Linux 10,
  RHEL 10 in its Universal Base Image, Fedora 44 and 45): a systemd container of the system's official
  image, pinned by its multi-arch index digest, `apt install` or `dnf install` of the local file and the `olivares-selinux` policy
  package it requires, then `systemctl enable --now olivares`. On an rpm leg the SELinux module store
  must then hold, at priority 200, the very module the policy package ships (`semodule -lfull -m` against
  the checksum in `/usr/share/olivares-selinux/olivares.cil.sha256`): a system whose SELinux refuses the
  module, or an upgrade that kept the previous one, turns the leg red, since the engine would run outside
  `olivares_t`. `bubblewrap` must be installed, except on RHEL when no enabled repository carries it,
  where the package recommends it. After the journey the policy the system then runs is compared with the
  product's SELinux design: every access the design needs is granted and nothing it denies is, by the
  system's base policy or the module;
- **zypper** (openSUSE Leap 16.0): the same with `zypper install --allow-unsigned-rpm` of both rpm files,
  the same module-store check, `bubblewrap` installed, and the same comparison of the system's policy;
- **container**: `docker run -p 8443` of the candidate image, not Compose, with INSTALL.md's
  `--security-opt no-new-privileges` and the seccomp profile read from the image. The AppArmor profile
  INSTALL.md loads on hosts that restrict user namespaces is not loaded by the gate.

Each leg reads the one-time setup token (the unit's journal, or the container log), posts
`/v1/setup` from a second container on the same network, and fetches `/readyz` there with
`curl --cacert` of the instance's own `tls.crt`. A package whose postinstall does not create
`/var/lib/olivares`, a service that is not active after `enable --now`, a missing token or a
`/readyz` that is not ready turns the leg red; the gate's own self-test proves each
of those against a stub `docker`. The verdict is the aggregate job `release-install-gate`: green
only when the plan, the fetch and every leg succeeded.

**The upgrade-and-rollback leg.** On the systems marked `"upgrade": true` in `packaging/supported-systems.json`
(Debian 13) the gate also upgrades a package install and rolls it back. The leg runs when an earlier 1.x release
is published: the previous release is the newest published 1.x release before the candidate. With none, the
`previous` job says that the leg does not apply and succeeds, the leg is skipped, and the aggregate job accepts that
skip in that case only. Otherwise the `previous` job downloads the previous release's `.deb`, `checksums.txt` and its signature and certificate from the public release,
verifies `checksums.txt` with cosign against the release workflow's signing identity (as `scripts/userspace/compat.sh`
does for the same release) and binds the deb to its line in that file. The leg
(the gate's script, run in its rollback mode) then, in a systemd container of the system's image:
installs the previous deb and starts it; writes known data through the product's API (with the leg's own script:
a registered folder with a file, a session, the ledger's latest entry); takes the pre-upgrade DR bundle with the previous
release's binary; installs the candidate's deb over it and checks that the service is active, the version is the
candidate's, the folder, the session and the ledger entry (byte for byte) are there and `olivares audit verify` passes;
writes one account after the bundle; then rolls back as `docs/UPGRADE-AND-ROLLBACK.md` section 5 says: stops the engine,
installs the previous deb with the package manager's downgrade (`apt-get install --allow-downgrades`), restores the bundle
with the previous release's own `dr restore --in-place`, verifies the ledger before starting, starts the previous release,
and checks the data and the ledger again, with the account written after the bundle gone. The previous release is never
started on the upgraded store, which an older binary refuses (§5). The leg proves the package path, not a signed
`olivares upgrade` in place, and not an appliance's `olivares upgrade rollback` (rpm). Its verdict is part of the aggregate
job `release-install-gate`.

The gate claims only what it proves. If a package cannot install on a listed system, that leg is
red and names the reason, and the system is dropped from `packaging/supported-systems.json`,
INSTALL.md and this page rather than kept on the list. Only the systems listed there are
qualified: no EL9 system is, because neither INSTALL.md (it names the RHEL family without a
release) nor the packages (`packaging/nfpm/packages.json` declares no el-release dependency for the
rpm) claim EL9.

The deb and rpm test hosts are privileged systemd containers, because systemd needs it. The owner
allows that only on the dedicated release-candidate runner, for `workflow_dispatch` and
`workflow_call` runs of the development repository, never for a pull request. The
`route` and `fetch` jobs start with a guard that fails closed, the script refuses the same cases
itself, and every container, network and volume of a leg is removed when it ends (the script's
exit trap, and an `always()` step for a canceled leg). The gate's self-test
asserts the refusals and the cleanup. For 1.0 this gate and the cut block are the enforcement:
there is no public-repository gate.

One more leg runs only when its input is set. It uses the same install, the same guard and the
same cleanup, and the verdict job `release-install-gate` above still reads the four routes and the upgrade-and-rollback leg alone.
It has its own verdict job, and a skipped verdict job is not a green one.

Before a release tag is created, the release route requires two automated verdicts to be green on
the exact development commit whose export is being tagged, and refuses on any red, absent,
cancelled, running, wrong-commit, or unreadable verdict:
- `release-install-gate`, the fresh-install routes on every supported system and, when an earlier
  1.x release is published, the upgrade-and-rollback leg;
- the development battery's hold checks on that commit.

In addition, `release-install-handoff` (the browser handoff) is required by the release procedure:
a candidate on which the handoff never ran, or ran red, does not qualify (the tag route does not
read it). `release.yml`, which runs on the public tag and cannot read private runs, enforces none
of these private verdicts.

### Browser handoff (`handoff_system`)

The other legs drive the product with `curl`. The handoff hands one installed system to a person who
finishes the first-run journey in a real browser on a second machine. Dispatch the gate with:
- `handoff_system`, a system id from the list, such as `deb-debian-12`;
- `handoff_name`, a DNS name you control, such as `olivares-rc.lab.example`. A passkey is bound to a
  domain, never to an address;
- optionally `handoff_port` (default 8443) and `handoff_minutes` (1 to 120, default 60). The
  deadline starts once the system is installed and its token found; the job allows 30 minutes
  beyond the longest deadline for that and for the checks and the teardown.

By hand on the release-candidate host, the gate's script runs the same leg from the same inputs (the
system id with `-handoff` appended, its route and base, the candidate's assets, an empty mode-0700
handoff directory, the name, the port and `GATE_HANDOFF_SECONDS`); its usage text lists them.

The gate installs the system with `OLIVARES_PUBLIC_URL=https://<name>:<port>`, so the instance's own
certificate names that name. It publishes port 8443 of the system on the runner's loopback only, then
checks the instance CA two ways: against the `cert_fingerprint_sha256` the engine logged, and against
the live server under the name. It does not post the setup itself. Instead its log names three files
in the handoff directory:
- `ca.crt`, the verified CA, with its SHA-256;
- `token`, the one-time setup token, mode 0600. The token is never printed, and no command line
  carries it;
- `handoff.json`, with the address, both paths and the deadline.

On the second machine:

1. Forward the port from the runner, `ssh -N -L 8443:127.0.0.1:8443 <runner>`, and map the name to
   `127.0.0.1` in that machine's hosts file.
2. Copy `ca.crt`. Check that `openssl x509 -in ca.crt -noout -fingerprint -sha256` shows the
   fingerprint the log named, then trust it in the browser.
3. Open `https://<name>:<port>`. Read the token in a shell on the runner and paste it into the setup
   page. Create the first administrator.
4. Register a passkey, then upload a company certificate and key for the name (Settings › Server
   address). The upload needs an administrative step-up, which is the passkey (or TOTP).
5. On the runner, in the handoff directory:
   - put the company certificate's CA (the public certificate, never the key) in `company-ca.crt`;
   - write the step-up factor you used for the upload, `passkey` or `totp`, in `factor`;
   - create `done`. Create `abandon` instead to give up.

After `done`, the gate deletes the token file and checks from a second container that:
- the name no longer verifies with the instance CA alone, so the instance's own certificate is not
  what it serves. Only curl's certificate-verification failure (exit 60) passes. Any other result
  after a completed TLS handshake (exit 0, exit 22 for an HTTP error, a later failure) means the
  instance CA still verifies the name and is red; a failure before the handshake (DNS, connect,
  timeout, a handshake error) leaves the leg unable to look (exit 2). The gate tells the two apart
  from curl's `--write-out` of the HTTP status and `time_appconnect`, not from the exit code alone;
- the name serves a certificate that chains to `company-ca.crt` with any copy of the instance CA
  removed from it, so a trust bundle that also holds the instance CA proves nothing. The bundle's
  line endings are normalized first (CRLF, a byte order mark, a trailing NUL), so a bundle saved on
  Windows cannot keep the instance CA;
- `/v1/server-info` no longer reports `setup_required`;
- `/readyz` answers 200 with the company CA;
- for packages, the service is active.

These turn the leg red:
- no `done` before the deadline (an absent handoff);
- `abandon`;
- no `passkey` or `totp` in `factor`;
- any failed check.

The system is then removed. `evidence/` stays in the handoff directory and is uploaded as
`release-install-handoff-*`: the steps with their times, the redacted guest log, `handoff.json` and
the final `server-info`. Setup and session tokens and database passwords (in a `postgres://` URL, a
`password=` keyword DSN also inside a JSON string with escaped quotes, or under a JSON key such as `"password"`) are masked in everything the gate prints, summarizes or keeps. The verdict job is `release-install-handoff`. A failed or absent handoff
never qualifies a release.

**The gate does not observe the passkey.** It reads only public endpoints. It concludes only that the
upload succeeded, and an upload needs a configured administrative step-up, passkey or TOTP. The
factor is what the person writes in `factor`: without `passkey` or `totp` there the leg is red. The
gate copies the factor into the evidence, the job summary and the `release-install-handoff`
verdict, always marked as reported by the person and not observed by the gate.

## What ships with a release

| Artifact | Produced by | Signature / trust |
|---|---|---|
| `checksums.txt` (SHA-256 of the archives, packages, installer, `release-commit.txt` and `release-build-context.json`) | goreleaser | cosign signature `checksums.txt.sig` (+ `.pem` cert, keyless) |
| static binaries + `tar.gz` archives | goreleaser | covered transitively by the signed checksums |
| `stable-manifest.json` + `.sig` | hub workflow + off-box ceremony | Ed25519 with the dedicated OTA key; the shipped community binary verifies it before attachment |
| `olivares.spdx.sbom.json` (SPDX), one per release | syft over the shipped container image (its binary carries the same Go module set as every archive) + `cosign attest` | **SBOM** in-toto attestation on the image, by digest (SCP-03) |
| `olivares.vex.openvex.json`, one per release | `govulncheck -format openvex` + `cosign attest` | **OpenVEX** driven by reachability, attested to the image by digest (SCP-04) |
| `*.intoto.jsonl` | `slsa-github-generator` (generic + container) | **SLSA Build L3 (SLSA v1.2) provenance** (SCP-01) |
| container image `docker.io/olivaresai/olivares` (Docker Hub: official; `ghcr.io/olivaresai/olivares` is the fallback, identical content by digest) | goreleaser (builds + signs on ghcr.io) + the `mirror-dockerhub` job (`cosign copy` by digest, once the release is published) | cosign signature (keyless) + SBOM + VEX + SLSA attestations, by digest |
| Helm chart (OCI) `ghcr.io/olivaresai/charts/olivares`, **not an asset of Olivares AI <!-- release -->1.0.5<!-- /release -->**: the chart source and signed packages are supplied through Olivares AI Business, outside the Olivares AI Community channel | helm | cosign over the OCI manifest + (optional) GPG `.prov` (SCP-05) |
| Release notes support-period header | goreleaser | declares the release line support period; see [`CRA-READINESS.md`](CRA-READINESS.md#support-period-declarations) |

All container/image/chart references are pinned **by digest**, never by tag.

A release carries no per-archive SBOM or OpenVEX file; the signed `checksums.txt` covers every
archive.

## Verify a binary release (one command)

Run `scripts/verify-release.sh` from a source checkout of the release tag, in the directory
holding the downloaded release files. It is not a release asset: running it trusts the checkout,
so read it first. Without a checkout, the package blocks of
[`INSTALL.md`](../INSTALL.md#install) check the two required links (steps 1 and 2
below) with `cosign verify-blob` and `sha256sum` alone.

<!-- release -->
```sh
/path/to/olivares/scripts/verify-release.sh                    # keyless / Sigstore (default)
/path/to/olivares/scripts/verify-release.sh --source-tag 1.0.5   # also pin the SLSA provenance source tag
```
<!-- /release -->

The release workflow signs keyless: a release carries `checksums.txt.sig` and
`checksums.txt.pem`, and no cosign public key. By default the script requires the fully anchored
identity of `release.yml` on a `MAJOR.MINOR` tag and the GitHub OIDC issuer. That identity accepts
any such tag; `--source-tag` pins the source tag that the SLSA provenance must name.

It verifies, in order (steps 3 and 4 say "skipped" when their bundles are absent; step 5 fails
when `slsa-verifier` is not installed, when no `*.intoto.jsonl` is present, or when no archive is
there to check against it, for every release version, unless `--no-provenance` is given, and the
run then says provenance was NOT verified):

1. the cosign signature over `checksums.txt`;
2. the SHA-256 of every file listed in `checksums.txt`;
3. the **SBOM** in-toto attestation per archive (`cosign verify-blob-attestation --type spdxjson`),
   when a per-archive bundle is present;
4. the **OpenVEX** attestation per archive (`cosign verify-blob-attestation --type openvex`),
   when a per-archive bundle is present;
5. the **SLSA** provenance per archive (`slsa-verifier verify-artifact`).

A release carries no per-archive bundle, so steps 3 and 4 report "skipped". Their one SBOM and
one OpenVEX are attested to the container image by digest: verify them with
`cosign verify-attestation` as shown in [Verify the container image](#verify-the-container-image).

### Key-based verification with an operator-owned key

`--key FILE` checks `checksums.txt.sig`, and any per-archive bundle present, against that public key
instead of a certificate identity, and implies `--insecure-ignore-tlog`. It applies only to files
signed with the matching private key. The operator owns that key pair; this script does not
create the signatures. A key signature proves possession of the key, not that this repository's
release workflow signed the tag. Obtain the public key from its owner through a channel separate
from the files it verifies.

```sh
/path/to/olivares/scripts/verify-release.sh --key /path/to/operator-cosign.pub
```

`--strict-publication` is the publisher mode that `scripts/release-finalize-stable.sh` runs. It
refuses `--key` and `--offline`, and requires `--cert-identity` and `--source-uri` from its caller.

### Network and trusted-root prerequisites

- Keyless verification needs Sigstore trusted-root material (TUF), which cosign fetches unless it
  is already cached.
- `--offline` removes the Rekor lookup. In keyless mode, step 1 passes cosign `--offline` and
  steps 3 and 4 pass `--insecure-ignore-tlog`. It does not remove the trusted-root requirement,
  and the script has no `--trusted-root` option. Keyless verification with `--offline` on a host
  without network has not been measured.
- A per-archive bundle in cosign's new bundle format needs a trusted root even with `--key`. `scripts/check-cosign-contract.sh` passes a minimal local root to verify a
  key-signed bundle; `verify-release.sh` cannot pass one.
- The same contract check measures a key-based `verify-blob` with the Rekor URL and the TUF
  mirror pointed at a refused loopback port, for the cosign version it approves.
- Step 5 runs `slsa-verifier` without an offline option in every mode.

## Verify the container image

```sh
IMAGE=docker.io/olivaresai/olivares       # official registry; the fallback is ghcr.io/olivaresai/olivares
DIGEST=$(crane digest "$IMAGE:<version>")
REF="$IMAGE@$DIGEST"

# signature (keyless):
cosign verify "$REF" \
  --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

# release SBOM (olivares.spdx.sbom.json) and OpenVEX (olivares.vex.openvex.json) attestations:
cosign verify-attestation "$REF" --type spdxjson  --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' --certificate-oidc-issuer https://token.actions.githubusercontent.com
cosign verify-attestation "$REF" --type openvex   --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' --certificate-oidc-issuer https://token.actions.githubusercontent.com

# SLSA provenance:
slsa-verifier verify-image "$REF" --source-uri github.com/olivaresai/olivares --source-tag <version>
```

The image is built and signed on ghcr.io and then copied to Docker Hub **by digest** with
`cosign copy`, which carries the signatures and every attestation across. So the commands above
verify identically against `ghcr.io/olivaresai/olivares`: the digest, signing identity and OIDC
issuer are unchanged regardless of which registry you pull from. The ghcr.io coordinate is the
fallback to reach for when Docker Hub is unreachable or its **anonymous-pull rate limit** bites
(ghcr.io does not rate-limit anonymous pulls of public images). For production, pin by digest
(`docker.io/olivaresai/olivares@sha256:…`); mutable tags are for evaluation only.

## Air-gap / offline

Offline installation requires Olivares AI Enterprise. The complete bundle-building, mirror and
key-authentication procedure is supplied with the Olivares AI Enterprise distribution.
Olivares AI Community verifies a carried update bundle without reading a license or installing it:

```sh
olivares upgrade --bundle ./release-bundle --check
```

Installation without `--check` refuses and names Olivares AI Enterprise before opening the bundle,
license or target. Connected Olivares AI Community upgrades continue to use the signed update channel.

## OTA channel manifest: two-phase, no private key in CI

The tag workflow generates `stable-manifest.json` from the final GoReleaser archives, with a freshness
bound (`--expires-in`, default 90 days: see *Manifest freshness* below), and attaches the **unsigned**
exact bytes to the draft.

Because that draft asset is unsigned, anyone able to write to the release could swap it before the
ceremony. The custodian therefore **cross-checks it against `checksums.txt` before signing**,
`checksums.txt` is the file CI signed with keyless cosign, so it is the link an attacker cannot forge:

<!-- release -->
```sh
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt

olivares release verify-manifest --manifest stable-manifest.json \
  --checksums checksums.txt --dir . --expect-channel stable --expect-version 1.0.5

# --checksums is REQUIRED: the signing step itself re-runs the cross-check.
olivares release sign-manifest --manifest stable-manifest.json \
  --checksums checksums.txt --sign-key @prod-ota.key
```
<!-- /release -->

The identity regexp is **fully anchored** on purpose: cosign matches
`--certificate-identity-regexp` unanchored, so a bare `^https://github.com/olivaresai/olivares`
would also accept a signature from `…/olivares-anything/…` or from any workflow on any branch.

`verify-manifest` fails unless every digest in the manifest equals the `checksums.txt` entry for the
same file, every published archive re-hashes to it, and each filename is the archive that platform
actually carries (a manifest may not point `linux/amd64` at the FIPS variant, whose digest is also in
`checksums.txt`). It additionally bounds-checks the manifest's POLICY (`expires`, `min_version`,
`rollout`, `security`/`advisories`) because `checksums.txt` binds digests and nothing else, and
prints every one of those fields for the custodian to read before signing. A failure means the
manifest does not describe the release that was actually built and signed: do not sign it.

Only the resulting base64 signature (public data) is passed to the protected
`publish-ota-manifest` workflow dispatch. That job runs the chain in an order chosen so that no step
depends on the artifact it is testing:

1. it verifies the cosign signature over `checksums.txt`;
2. it binds the linux/amd64 archive to that `checksums.txt` with plain `sha256sum`
   (`scripts/verify-archive-digest.sh`) **before extracting anything**, without this the rest would
   be circular, since the fingerprints the job checks are public repo variables and a substituted
   archive could simply print them;
3. it runs `release verify-manifest` from the CHECKOUT (`go run`, public OTA anchor passed
   explicitly), so the digest and policy verdict comes from source, not from the downloaded binary;
4. it validates both embedded public anchors and only then runs the *shipped community binary*'s
   `olivares release verify-manifest --sig … --checksums … --dir …` **without `--pubkey`**, which
   adds the one fact the checkout cannot establish: that the EMBEDDED client-side anchor, the one in
   every user's binary, accepts these exact published bytes.

(`upgrade --bundle … --check` also runs, to exercise the updater path; on a same-version manifest it
returns before any digest is compared, so it is not the digest proof.) It attaches the signature only
after all of that passes. The draft is still published by a human.

### Manifest freshness (anti-freeze)

Production manifests carry `expires`. Past it, `olivares upgrade` refuses the manifest even though the
signature is valid: otherwise a hostile or stale mirror could serve one old, validly-signed manifest
forever and pin installations to a superseded version. The default window is **90 days** (repo variable
`OLIVARES_MANIFEST_EXPIRES_IN`). Cutting a release renews it; during a long quiet period the publisher
re-signs before it lapses. If you see the expiry error, you are talking to a
stale endpoint or an out-of-date bundle: fetch a fresh one.

Version contract with the commerce deployment: the release tag is <!-- release -->`1.0.5`<!-- /release -->; GoReleaser archive names,
`manifest.version`, a pinned `ENTERPRISE_VERSION` (the default is `latest`), and channel-object paths use release <!-- release -->`1.0.5`<!-- /release --> without `v`.
The commerce deployment mirrors the verified pair and listed archives under
`https://olivares.ai/updates/stable/{manifest.json,manifest.json.sig,<archive>}`; it never signs.

## Reproducible build & the two embedded public anchors

Release binaries are reproducible: same source + same inputs → byte-identical bytes
(CGO off, `-trimpath`, build id stripped, date pinned to the commit timestamp). The independent
license and OTA **verification public keys** plus `-tags release` are part of that input vector.
A from-source rebuild must supply both to match the published `checksums.txt`:

<!-- release -->
```sh
# Rebuild a release binary from source and compare its SHA-256 to checksums.txt:
git checkout 1.0.5
OLIVARES_LICENSE_PUBKEY="<published license public key, below>" \
OLIVARES_OTA_PUBKEY="<published OTA public key, below>" task build:repro
sha256sum bin/olivares          # compare to checksums.txt
```
<!-- /release -->

Both public keys are public reproducible inputs, not secrets. Their private custody is intentionally
different: license signing is online in the narrow Worker; OTA signing is always off-box/HSM.
Every release publishes both full values and SHA-256 fingerprints here and in its notes. A row
states the FIRST release the pair covers and stays current until the next rotation, so the bound
below is a coverage floor, not a claim about which version ships:

| Releases | Domain | Public key (base64-std) | SHA-256 fingerprint | `version` prefix |
|---|---|---|---|---|
| ≥ 1.0.0<!-- release-fixed --> | license | `45NQjsMHDkEzf12QI9BmOnjX03j3bC/iOwOkvyuHwXk=` | `5144ae08df0ebfd419a8c57a81dc003755fad043c96fa5542dc83779c32b192b` | `5144ae08` |
| ≥ 1.0.0<!-- release-fixed --> | OTA | `2KnIDwyx6cwji/A0zCf61ITEin0I3U66Rdlb7dnrpqA=` | `1eee9d7615cfbb31a8a945c0b7a4a3e4de5e5f0e4a0e09e5b31d13c7ffdfa53a` | `1eee9d76` |

> Rotated in an offline ceremony on 2026-08-23 on the same trusted host (the 2026-07-27 pairs were retired
> the moment a command trace exposed their private halves; no tag or install had ever used them).
> Generated with `olivares license keygen`, never in a code session/repo/CI.
> Fingerprints were verified independently on both sides of the transfer with `base64 -d | sha256sum`
> before the repository Variables (`OLIVARES_LICENSE_PUBKEY` / `OLIVARES_OTA_PUBKEY`) were set.
>
> ⛔ **The clause that used to follow, "and re-verified from the Variables API round-trip", was
> not true, and it is corrected here rather than quietly deleted.** Measured 2026-08-28T23:2xZ: the
> two Variables still held the RETIRED 2026-07-27 pair (`061f8a36…` / `a1240d22…`), with
> `updated_at` **2026-07-27**, four weeks before the rotation. GitHub stamps `updated_at` on every
> write, so the round-trip that sentence attests to never happened: the rotation reached the tree
> and this table, and never the deployment. The Variables were actually set on
> **2026-08-28T23:46Z**, and the values above were then verified against them independently, in
> both fingerprint forms, by someone other than whoever wrote them.
>
> This is why `scripts/check-release-anchor-identity.sh` exists and why `release-preflight` §C.4.8
> now COMPARES the anchor instead of printing its fingerprint: for five days a sentence in this
> file was the only thing asserting a fact that no machine was checking, and it was wrong. Development builds report the public license dev key
> and no OTA key. The sandbox license key (the one the deployed sandbox worker actually signs with) is a
> third, independent pair (key id `0e73e1a0…`, `~/.config/license_signing_key_sandbox` on the
> operator box) and never appears in release artifacts. The O03 record kept with the internal key
> inventory (fingerprint `11a7693c…`) is NOT that signer; its path is not repeated here, because
> this tree does not publish that inventory and a public page must not cite what it cannot show;
> citing it as the
> sandbox anchor was the error this file carried until 2026-08-31.

Confirm a downloaded binary embeds both expected keys without trusting the build narrative:

```sh
olivares version    # → ... license-key=release/<fp>, ota-key=release/<different-fp>
```

The two fields are build-provenance aids, not attestations; trust still comes from cosign/SLSA and
comparison with the published full keys.

## Migration window

OTA starts clean at the first public release: no public manifest was ever signed by a
former shared key, and the license and OTA key domains are separate from day one. The
legacy `OLIVARES_RELEASE_PUBKEY` build variable is rejected rather than mapped to both
domains.

## Air-gapped kit verification and 0-NIC qualification

Enterprise air-gapped deployments use the `olivares airgap` kit format (`olivares.airgap.kit.v1`) and verify every payload fully offline with zero transparency-log or internet lookups.

### Offline verification chain (`olivares airgap verify`)

`olivares airgap verify` is available in Community, Business, and Enterprise builds as a read-only integrity check (Enterprise-only verbs `bundle`, `import`, `mirror`, and `lease` refuse with exit code `9` in Community and Business builds; `OLIVARES_AIRGAP=1` is available in all editions). Verification runs fail-closed in this order:

1. **Archive safety:** rejects symlinks, device nodes, path traversal (`..`), backslashes, and oversized entries before extraction.
2. **Primary trust root (Ed25519 OTA key):** verifies `airgap-manifest.v1.json.sig` over verbatim `airgap-manifest.v1.json` bytes against the binary's embedded OTA public key or an explicit `--pubkey`. `trust/ota.pub` inside the archive is informational and is never trusted as a root.
3. **Freshness and anti-rollback:** parses `airgap-manifest.v1.json` with unknown fields rejected, refuses missing or expired `expires_at` (anti-freeze), and checks `version >= min_version` and CRL monotonicity against any installed node.
4. **Full-tree checksum binding:** verifies `checksums.sha256.sig` with the OTA key and confirms every regular file in the archive matches its recorded SHA-256 (no unlisted or missing files).
5. **OTA cross-check:** verifies `ota/manifest.json.sig`, asserts version and channel match the kit manifest, and validates every platform archive digest.
6. **Cosign trust-root pinning:** confirms `trust/cosign.pub` SHA-256 matches `trust_roots.cosign_pub_sha256` (or an external `--cosign-pubkey`) and checks OCI/Helm digests recorded in the kit manifest; offline `cosign` signature verification (`--local-image --insecure-ignore-tlog` and `verify-blob --insecure-ignore-tlog`) runs fail-closed during `olivares airgap mirror` before pushing images or charts to the local registry.
7. **OS packages, tools, and supply chain:** validates `.rpm`/`.deb` packages (and GPG signatures when present), `tools/tools-index.v1.json` and AI tool tarballs, and all SBOM, VEX, and SLSA files.

### 0-NIC clean-VM qualification harness (`scripts/qualify-airgap-0nic.sh`)

`scripts/qualify-airgap-0nic.sh` encodes the clean-VM no-internet qualification gate executed on a self-hosted CI runner (never on a developer workstation). It supports `--dry-run` for non-destructive syntax and step-plan validation.

The qualification topology separates the connected build from the disconnected runtime:

- **Phase 1 (connected staging, once):** builds a candidate Enterprise kit (`olivares airgap bundle`) containing `ota/`, signed `packages/rpm/`, standard and FIPS `oci/` layouts, `chart/`, at least one pinned AI tool tarball under `tools/`, and `supply-chain/` documents, then stages the archive on read-only courier media (`/mnt/courier/`).
- **Phase 2 (0-NIC clean VM):** runs on a clean Linux VM with no default route, no DNS resolver, `OLIVARES_AIRGAP=1`, `OLIVARES_TOOL_MIRROR_DIR`, `swtpm` (TPM2 NV monotonic counter exposed via `/dev/tpmrm0` / `OLIVARES_AIRGAP_TPM_DEVICE`), and a dedicated `nftables` `table inet olivares_airgap_qualify` `output` chain dropping all non-loopback and non-test-VLAN traffic with a named counter (`airgap_egress_drop`). A second machine on the isolated private VLAN provides a browser client, a local private OCI registry (`registry:2`), and a local mock model endpoint.

Every qualification run must pass all seven gates:

1. **Offline verification and negative tests:** `olivares airgap verify -o json` passes (`status: "ok"`); single-byte tampering of an RPM, tool tarball, or `cosign.pub` fails closed before state mutation; Community and Business binaries refuse `olivares airgap import` with exit code `9`.
2. **Offline import and Server edition switch:** with a plain `OLIVARES_AIRGAP=1` line (no `export` prefix, no preceding backslash continuation) persisted in `/etc/olivares/olivares.env` before installing a valid local Olivares AI Enterprise `license.key` (a live Engineer or Business license is refused with exit `9`; missing or invalid `OLIVARES_AIRGAP` in `/etc/olivares/olivares.env` or missing `/usr/libexec/olivares/olivares-entitled-repo` refuses `--switch-edition` before staging with exit `15`), running the Enterprise `olivares` binary (carried alongside the kit or extracted into root-owned `0700` `/root/olivares-ent-bootstrap` from the verified kit's `ota/` archive) with `airgap import --bundle <kit> --switch-edition --yes` as root stages the root-owned `/var/lib/olivares-airgap/repo/rpm/current` repository and `state.json`, stages `/var/lib/olivares/airgap/tools/` through `os.Root` handles (refusing planted symlinks) with `0755` directories and `0644` files regardless of root's umask, invokes `/usr/libexec/olivares/olivares-entitled-repo refresh` to point `/etc/yum.repos.d/olivares-entitled.repo` at `file:///var/lib/olivares-airgap/repo/rpm/current` and disable `olivares.repo`, starts `olivares-edition.service` to swap to the Enterprise package, verifies `ExecMainStatus=0` and that `olivares-business` is installed (failing with exit `6` if deferred with status `75`), and confirms `/proc/<MainPID>/environ` of `olivares.service` carries `OLIVARES_AIRGAP=1` with zero network calls.
3. **External-anchored offline lease:** `sudo olivares airgap lease request` (anchored to `swtpm`, requiring an active deployment binding created before disconnecting), offline signing, `sudo olivares airgap lease install --lease <file>` (handing `connect/offline-lease*.json` to the service account), TPM systemd drop-in on `olivares.service`, starting the packaged service and exercising a Business capability (`olivares models data-governance -o json`) under the offline lease before and after a full VM reboot (`--post-reboot`), and rollback refusal when the NV counter advances ahead of a restored snapshot.
4. **Offline AI tool mirror and real-use check:** installs the bundled AI tool exclusively from `/var/lib/olivares/airgap/tools/`, completes setup and a local-model session from the second machine, verifies `olivares audit verify`, and confirms requesting an unbundled tool fails closed with zero outbound dials.
5. **Offline OCI/Helm mirror:** `olivares airgap mirror --registry <lan-registry>` pushes standard and FIPS images plus the Helm chart by digest and confirms digest preservation.
6. **Offline upgrade, CRL, and rollback:** backs up state (`olivares dr backup`), applies an upgrade kit carrying a revoked test serial (on a standalone Enterprise host with `olivares airgap import --apply --yes`, or stages the updated kit on a packaged Server with `olivares airgap import --bundle <kit>`), confirms `license-crl.json` and `olivares audit verify`, and verifies clean rollback.
7. **Zero-egress proof:** `olivares doctor --airgap` passes, `olivares airgap status -o json` reports healthy air-gap posture with `egress_blocked_total: 0`, and `nft list counter inet olivares_airgap_qualify airgap_egress_drop` reports `packets 0 bytes 0`.

## Notes on claims

- **CISA SBOM "minimum elements" is a DRAFT.** Our SBOM linter (`scripts/sbom-check-cisa.sh`)
  checks the 2025 draft's fields (Component Hash, License, Tool Name, Generation
  Context, …) but treats them as **draft-pending**: it fails when a field type is
  wholly absent and warns on the per-component omissions the draft itself permits.
  Nothing here is presented as a finalized federal requirement.
- **SLSA Build L2 vs Build L3.** The reusable `slsa-github-generator` workflows are SLSA Build L3 by
  construction (signing runs in an isolated context the build steps can't reach).
  The reusable workflow is pinned by semver tag, not SHA: `slsa-verifier`
  validates the builder ID against the tag, so a SHA pin would break verification.
- **Keyless vs key-based.** Public releases are keyless (Fulcio/Rekor, publicly
  transparent) and publish no cosign public key. The key-based path verifies files signed with
  an operator-owned key, such as an air-gap bundle's chart. It proves possession of that key,
  not that this repository's release workflow signed a tag, and the operator must authenticate
  the public key separately from the files it verifies.
