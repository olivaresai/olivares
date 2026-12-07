---
title: Install the Grok CLI
description: >-
  Install or verify the official Grok Build CLI with Olivares AI, record the
  probe, author managed requirements, and launch or stop a governed session.
---

Olivares AI installs the **official Grok Build CLI**. It does not vendor a copy
of Grok and it does not replace `grok`.

## 1. Install or verify

```sh
olivares agent tool detect --driver grok --probe
olivares agent tool plan --driver grok --version stable
olivares agent tool install --driver grok --version stable --yes
olivares agent tool list -o json
```

**Ask for the channel the origin publishes.** The Grok origin publishes
`stable`. It answers HTTP 404 for `latest`, and Olivares AI then refuses with
`version_unknown` and prints the URL and the status. Channel names belong to
the vendor.

The receipt records the version, the measured digest, the `--version` probe,
and the verification class. Probe is not authentication. Presence of
`~/.grok/config.toml` is reported as file presence only.

**Verification class:** Grok origin-install is `none-origin-only`.
Olivares AI fetches from the official HTTPS origin, places `bin/grok`, and probes
`--version`. That is **not** a publisher signature. The receipt says so.

Linux on amd64 and arm64 is offered. macOS and Windows are not offered in this increment.

## 2. Managed configuration

Policy file management (`olivares grok managed-config`) requires **Olivares AI
Engineer** (on Olivares AI Community it exits `9`):

```sh
olivares grok managed-config --policy policy.json \
  --requirements-out /etc/grok/requirements.toml
```

Grok **clamps** `/etc/grok/requirements.toml` as the highest layer (sandbox
profile and MCP allowlist). A user can still disable a hook by writing its name
in `~/.grok/disabled-hooks`; that file is **observe-only**.

See [Integrate Grok Build](/how-to/integrations/grok/) for the can-enforce
versus can-only-observe table.

## 3. Launch and stop

Pin the official binary, or use a managed install receipt:

```sh
export OLIVARES_SESSION_RUNTIME_GROK_BIN=/var/lib/olivares/tools/grok/<version>-<platform>/bin/grok
```

If that variable is unset, the session runtime uses the newest verified
managed install, then `grok` on the engine's `PATH`. It resolves the program
at launch.

```sh
olivares agent session create --name "grok-work" --workspace ws-123 --provider-profile prof-123
olivares agent session stop run-123
```

Create and stop go through the sessions API and leave a managed run record.
Compatibility with an authenticated official Grok account is **not claimed**
here.

## 4. Requirements and limits

Each step of a Grok Build session, measured on the engine with the official CLI
(the container image contents are read from its Dockerfile):

| Step | What to know |
| --- | --- |
| Install | `olivares tool install grok` takes the `stable` channel from the official origin. The check is origin-only, as above. |
| Bind | Grok Build runs only on its own sign-in. It cannot run on a key from Providers: the key stays in the server, and Grok Build's requests do not go through the server. Use OpenCode with an `xai` key at xAI's own address, or sign Grok Build in under **AI tools**. In this release no tool runs on an `xai` key with a custom `base_url`. |
| Start | On Linux, the ask, read-only, edits-only and edits-and-commands presets run Grok's own sandbox, which needs bubblewrap (`bwrap`). Without it the start is refused before anything runs, and the message names the package. The official container image does not ship bubblewrap, so install bubblewrap on the engine's host to start Grok Build sessions. |
| Answer, stop, resume | A resumed session continues the same conversation. |

Further operate rules: [Operate a provider session](/how-to/operate-provider-sessions/).
