---
title: Install with Homebrew
description: >-
  The macOS Homebrew cask coordinate for Olivares AI, macOS kernel confinement
  limits, and what the cask does with Gatekeeper.
draft: false
---

:::caution[macOS runs the CLI and web client; run agent sessions on Linux or Docker Desktop]
macOS lacks Linux kernel session confinement (`cgroup`, memory, and process isolation). An interactive server running natively on macOS refuses to start agent sessions with **`HTTP 502`**, though the CLI, web client, and `--seed-demo` UI preview still run. To host real agent sessions on a Mac, use [Docker Desktop](/how-to/docker-deployment/) or connect to a [Linux server](/how-to/install-from-packages/).
:::

The release <!-- release -->`1.0.1`<!-- /release --> Homebrew cask is the macOS path that `INSTALL.md` recommends for the CLI and client UI. It installs the signed `olivares` binary and clears the Gatekeeper quarantine. For Linux servers, use [Install from a package](/how-to/install-from-packages/) or [Deploy with Docker](/how-to/docker-deployment/).

:::note[How the cask stays aligned with the release]
The release job bumps `Casks/olivares.rb` in the Homebrew tap from `.goreleaser.yaml` `homebrew_casks:` for release <!-- release -->`1.0.1`<!-- /release -->, listing the four platform archives whose SHA-256 digests match the release's signed `checksums.txt`. Verify each artifact with [Verify a release](/how-to/verify-a-release/) and see <!-- release -->`docs/releases/1.0.1-install-surfaces.json`<!-- /release --> for the surface manifest.
:::

## 1. Install the cask

```sh
brew install olivaresai/tap/olivares
```

Homebrew checks each cask download against its recorded SHA-256 (`INSTALL.md`).
The cask installs the signed binary and **clears the Gatekeeper quarantine**.

Darwin binaries are signed by cosign (supply-chain trust) and are **not Apple-notarized**.
A manual archive download is quarantined; the cask handles that, or you clear it
with `xattr -d com.apple.quarantine olivares` as `INSTALL.md` shows for the manual path.

## 2. First run

```sh
olivares quickstart
```

Secure defaults: TLS on, listeners on every interface, no default credentials. The engine prints
the console URL and the one-time setup token. Continue with
[Your first hour](/how-to/first-hour/).

An ephemeral synthetic estate (loopback, plaintext) is for looking around only:

```sh
olivares serve --seed-demo --insecure --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444 \
  --data-dir "$(mktemp -d)"
```

`--seed-demo` is not a product tour. See [Your first hour](/how-to/first-hour/).

## Related

- [Self-host Olivares AI](/how-to/self-hosting/): other install shapes.
- [Verify a release](/how-to/verify-a-release/): cosign, SBOM, provenance.
- [Install from a package](/how-to/install-from-packages/): Linux `.deb` / `.rpm` / `.apk`.
