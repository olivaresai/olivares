---
title: Install the Codex CLI
description: >-
  Install or verify the official OpenAI Codex CLI with Olivares AI, record the
  probe, author managed config, and launch or stop a governed session.
---

Olivares AI installs the **official Codex CLI**. It does not vendor a copy of
Codex and it does not replace `codex`.

## 1. Install or verify

```sh
olivares agent tool detect --driver codex --probe-path /usr/local/bin/codex
olivares agent tool plan --driver codex --version latest
olivares agent tool install --driver codex --version latest --yes
olivares agent tool list -o json
```

Olivares AI takes Codex from the releases of the official `openai/codex` repository on
GitHub. For `latest` and `stable` it reads the release that GitHub names as latest. It
fetches the platform archive and compares its SHA-256 with the digest in the release's own
checksum file (`codex-package_SHA256SUMS`) before it places anything. It never runs the
vendor's install script. A version that the official releases do not name as a stable
release is refused with `version_unknown`.

The receipt records the version, the fetched-object digest, the `--version` probe, and the
verification class `github-release-sha256`. Probe is not authentication. Presence of
`~/.codex/auth.json` is reported as file presence only.

**Verification class.** The SHA-256 comparison shows that the archive is the one the
official release lists. It is not a publisher signature, and the receipt does not call it
one. A Codex binary that is already on the host needs no install: `detect` finds it, probes
`--version`, and Olivares AI governs it.

Linux on amd64 and arm64 is offered. macOS and Windows are not offered in this increment.

## 2. Managed configuration

Policy file management (`olivares codex managed-config`) requires **Olivares AI
Engineer** (on Olivares AI Community it exits `9`):

```sh
olivares codex managed-config --policy policy.json \
  --requirements-out /etc/codex/requirements.toml \
  --managed-config-out /etc/codex/managed_config.toml
```

`requirements.toml` is the non-overridable layer. `managed_config.toml` holds
defaults. See [Integrate Codex](/how-to/integrations/codex/) for the
can-enforce versus can-only-observe table.

## 3. Launch and stop

The engine can use a managed install or its `PATH`. To select an official
binary explicitly:

```sh
export OLIVARES_SESSION_RUNTIME_CODEX_BIN=/var/lib/olivares/tools/codex/<version>-<platform>/bin/codex
```

If that variable is unset, the session runtime uses the newest verified
managed install, then `codex` on the engine's `PATH`. It resolves the program
at launch.

```sh
olivares agent session create --name "codex-work" --workspace ws-123 --provider-profile prof-123
olivares agent session stop run-123
```

Create and stop go through the sessions API and leave a managed run record.
The CLI does not spawn Codex itself.

Further operate rules: [Operate a provider session](/how-to/operate-provider-sessions/).
