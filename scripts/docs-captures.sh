#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Generate console screenshots through the real engine with synthetic data and login.
# Output: web/playwright-report/docs/<view>-<theme>.png.
# Usage: scripts/docs-captures.sh [Playwright args, e.g. --grep sessions].
# Requires Go, pnpm and Chromium (pnpm --dir web exec playwright install chromium).
# This rebuilds core/internal/webui/dist; run only in an owned disposable worktree.
# PUBLICAR=1 copies verified output to docs-site/public/console: the manifest and only the captures
# that a docs page or a README names. The other takes stay in web/playwright-report/docs.
# It also copies the README and docs-home gallery images (WebP pairs the run writes under
# web/playwright-report/docs/publish) to the paths of scripts/docs-captures-publications.txt.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

# Every request this harness makes goes to its own loopback engines. The exclusion is exported as
# well as passed per curl, so the shared helpers it sources or runs (select-console-modules.sh,
# seed-guide-connectors.sh) cannot send a bearer token to an inherited proxy. The caller's own
# exclusions are kept: replacing them would make an unrelated host the environment exempted unreachable.
export no_proxy="127.0.0.1,localhost,::1${no_proxy:+,$no_proxy}"
export NO_PROXY="127.0.0.1,localhost,::1${NO_PROXY:+,$NO_PROXY}"

# Load the shared Git-environment isolation library before any build or probe.
# Its recognized entry point prevents isolation probes from rebuilding the web bundle.
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=lib/git-env.sh
. "$_olivares_git_env" || {
  echo "ERROR: cannot source $_olivares_git_env — refusing to run git beside a mktemp sandbox" >&2
  exit 1
}
unset _olivares_git_env
# Use the shared build flags from scripts/lib/build-bin.sh.
. "$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/build-bin.sh"
. "$ROOT/scripts/lib/select-console-modules.sh"
# shellcheck source=lib/edition-probe.sh
. "$ROOT/scripts/lib/edition-probe.sh"
# shellcheck source=lib/cjk-fonts.sh
. "$ROOT/scripts/lib/cjk-fonts.sh"
# A host without Japanese, Korean or Chinese fonts would photograph the console's language names blank:
# refuse it before any engine starts.
require_cjk_fonts || exit 2
# shellcheck source=lib/review-output.sh
. "$ROOT/scripts/lib/review-output.sh"
# The review set writes where REVIEW_CAPTURE_DIR says (relative to web/), and each run starts it empty,
# as it does docs/ and review/ (clear_capture_outputs below). A directory that leaves
# web/playwright-report is refused here, before any engine starts, and never removed.
check_review_output "$ROOT" || exit 2
. "$ROOT/scripts/lib/redact-log.sh"
. "$ROOT/scripts/lib/capture-publications.sh"
# shellcheck source=lib/capture-refs.sh
. "$ROOT/scripts/lib/capture-refs.sh"
hold_decisions="$(capture_hold_decisions "$ROOT/scripts/docs-captures-held.txt")" || exit 2
if [ -z "${DOCS_CAPTURE_RECEIPT:-}" ]; then
  if [ -n "$hold_decisions" ]; then
    printf 'Held captures (view, UTC date, decision maker, reason)\n%s\n' "$hold_decisions"
  else
    echo "Held captures: none"
  fi
fi
held_ids="$(awk 'NF { print $1 }' <<<"$hold_decisions")"
_held="$(paste -sd'|' - <<<"$held_ids")"
[ -z "$_held" ] || DOCS_CAPTURE_SKIP="$_held${DOCS_CAPTURE_SKIP:+|$DOCS_CAPTURE_SKIP}"
# Fail before any engine starts when a view to leave out does not exist: a typo would otherwise be reported
# as "left out" while the view is still captured.
if [ -n "${DOCS_CAPTURE_SKIP:-}" ]; then
  [[ "$DOCS_CAPTURE_SKIP" =~ ^[A-Za-z0-9-]+(\|[A-Za-z0-9-]+)*$ ]] || { echo "ERROR: DOCS_CAPTURE_SKIP must be ids joined with |" >&2; exit 2; }
  IFS='|' read -ra _skip_ids <<<"$DOCS_CAPTURE_SKIP"
  for _id in "${_skip_ids[@]}"; do
    grep -qE "(^|[^_A-Za-z])id: '$_id'," "$ROOT/web/e2e/docs-captures.spec.ts" || { echo "ERROR: DOCS_CAPTURE_SKIP names an unknown view: $_id" >&2; exit 2; }
  done
fi
PORT="${E2E_PORT:-8466}"
GRPC_PORT="$((PORT + 1))"
# The demo administrator is a person of the demo company: a page that lists the people shows its address as it shows
# everyone's. The seeder and the capture spec read the same variable.
export DEMO_EMAIL=admin@larkspur.example
# A page that shows a folder shows its whole path, and the shutter check refuses one that names the host: a TMPDIR
# under a home, a checkout or a mount is left for a system directory that runs programs, as the demo tools need.
demo_base() {
  local base="${TMPDIR:-/tmp}" d probe
  case "$base/" in
    /home/* | /root/* | /Users/* | /workspace/* | /mnt/* | /media/*) ;;
    *) printf '%s\n' "$base"; return 0 ;;
  esac
  for d in /tmp /var/tmp; do
    probe="$(mktemp -p "$d" 2>/dev/null)" || continue
    printf '#!/bin/sh\nexit 0\n' >"$probe"
    if chmod 700 "$probe" && "$probe" 2>/dev/null; then rm -f "$probe"; printf '%s\n' "$d"; return 0; fi
    rm -f "$probe"
  done
  printf '%s\n' "$base"
}
DEMO_BASE="$(demo_base)"
# A folder the capture shows is named demo- and six lowercase letters: a mktemp suffix carries digits and capitals,
# which the shutter check reads as a name only this harness knows.
demo_dir() {
  local d
  for _ in $(seq 1 20); do
    # head closes the pipe once it has six letters; under pipefail tr's SIGPIPE must not end the script.
    d="$DEMO_BASE/demo-$(LC_ALL=C tr -dc 'a-z' </dev/urandom | head -c 6 || true)"
    mkdir -m 700 "$d" 2>/dev/null && { printf '%s\n' "$d"; return 0; }
  done
  echo "docs-captures: cannot create a demo directory under $DEMO_BASE" >&2
  return 1
}
# An engine's data directory. The harness's own files (the engine's log and HOME, the keyrings, the answers it
# reads) go beside it in <dir>-run, never in it: a backup reports content it does not know there, and the
# estate's backup must be clean.
engine_dir() {
  local d
  d="$(demo_dir)" && mkdir -m 700 "$d-run" && printf '%s\n' "$d"
}
# The trap is installed before the first directory exists: a later demo_dir that fails must not leak the earlier ones.
DATA="" WS_PARENT="" DATASET_ROOT=""
FRESH_PIDS=() FRESH_DIRS=()
cleanup() {
  # MAIN_PID is the main engine while PID names a fresh one: an exit there must stop both.
  for p in "${PID:-}" "${MAIN_PID:-}" "${FRESH_PIDS[@]}"; do
    [ -z "$p" ] || kill "$p" 2>/dev/null || true
  done
  # An engine still writing its data directory would leave files behind the rm below.
  for p in "${PID:-}" "${MAIN_PID:-}" "${FRESH_PIDS[@]}"; do
    [ -z "$p" ] || wait "$p" 2>/dev/null || true
  done
  for d in "$DATA" "$WS_PARENT" "$DATASET_ROOT" "${FRESH_DIRS[@]}" ${EXEC_TMP:+"$EXEC_TMP"}; do
    [ -z "$d" ] || rm -rf "$d" "$d-run"
  done
}
trap cleanup EXIT
DATA="$(engine_dir)"
BIN="${OLIVARES_BIN:-$ROOT/bin/olivares}"
# Disposable host tree for the governed sessions.workspace shown by video scene 10. The harness
# owns both its creation and cleanup; the API seeder only registers it. Session cards show the folder's
# own name, and the workspace sheet its whole path, so neither is a bare mktemp name.
WS_PARENT="$(demo_dir)"
WS_ROOT="$WS_PARENT/freight-platform"

# The demo dataset's repositories and tool homes live outside the engine's data directory.
DATASET_ROOT="$(demo_dir)"

# The observed-session/run join is a three-file contract. Check it before paying for the web and Go
# builds so a renamed demo session fails at its source rather than much later as a missing tab.
bash "$ROOT/scripts/test-demo-agent.sh"

# The capture spec runs playwright from web/ on every path, so the web deps install before the branch below;
# a failed install stops the run here with pnpm's own message (it was skipped with a supplied binary, and its error was discarded).
pnpm --dir "$ROOT/web" install --frozen-lockfile

if [ -n "${OLIVARES_BIN:-}" ]; then
  [ -x "$BIN" ] || { echo 'ERROR: OLIVARES_BIN must name an executable release candidate' >&2; exit 1; }
  echo '==> Using the supplied release candidate'
else
  echo "==> Building web bundle + olivares binary"
  pnpm --dir "$ROOT/web" run build
  # Build connector plugins before the engine binary; go:embed requires their artifacts.
  bash "$ROOT/scripts/build-connectors.sh"
  build_olivares_bin "$BIN"
fi

# A browsable workspace needs a real tree. These are synthetic service files in the disposable
# scratch directory, not paths or content borrowed from the repository being photographed.
mkdir -p "$WS_ROOT/src" "$WS_ROOT/deploy"
printf 'module larkspur.example/freight-platform\n\ngo 1.26\n' >"$WS_ROOT/go.mod"
printf '# freight-platform\n\nBilling and entitlement services.\n' >"$WS_ROOT/README.md"
printf 'package main\n\nfunc main() {}\n' >"$WS_ROOT/src/main.go"
printf 'package billing\n' >"$WS_ROOT/src/billing.go"
printf 'replicas: 3\n' >"$WS_ROOT/deploy/values.yaml"

# Connector plugins execute from TMPDIR. Use the shared execution probe;
# an unavailable executable directory must refuse startup.
. "$ROOT/scripts/lib/exec-tmpdir.sh"
if EXEC_TMP="$(olivares_exec_tmpdir)"; then
  echo "==> Plugin scratch dir (exec-capable, probed): $EXEC_TMP"
else
  # Exit 2 when no temporary directory executes. OLIVARES_EXEC_TMPDIR can select one.
  echo "docs-captures: ⛔ CANNOT START: no temporary directory permits EXECUTION (/tmp noexec?)." >&2
  echo "   The engine extracts connector plugins to \$TMPDIR and LAUNCHES them; this harness" >&2
  echo "   builds them explicitly before the binary. Starting anyway would silently leave the" >&2
  echo "   connector plane unavailable, and captures would show zero adoption." >&2
  echo "   (the library already reported WHICH paths it tried on stderr)" >&2
  echo "   Remedy: export OLIVARES_EXEC_TMPDIR pointing to a directory that permits execution." >&2
  exit 2
fi

# This synthetic token is valid only with the demo tools, which make no provider calls.
# A real runtime needs a real credential; this fixture cannot qualify vendor
# authentication.
printf 'demo-harness-inference-token-not-a-real-credential\n' >"$DATA-run/demo-inference-token"
chmod 0600 "$DATA-run/demo-inference-token"

# Activate the directory writer on the stopped store, then reopen the same data.
# Both boots use the same custody files and activation settings.
# Disposable keyrings are mode 0600 inside a mode 0700 directory and never printed.
# A routing probe cannot prove readiness: each handoffs capture needs an authorized
# HTTP 200 collection read for its selected workspace.
K3_CUSTODY="$DATA-run/custody"
mkdir -p "$K3_CUSTODY"
chmod 0700 "$K3_CUSTODY"
python3 -I - "$K3_CUSTODY" <<'PYCUSTODIA'
import base64, json, os, secrets, sys

d = sys.argv[1]


def raiz():
    return base64.b64encode(secrets.token_bytes(32)).decode()


def escribe(nombre, doc):
    fd = os.open(os.path.join(d, nombre), os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w") as fh:
        json.dump(doc, fh)


escribe("content-keyring.json", {
    "format": "olivares.communication-content-keyring.v1",
    "current_seal_version": "seal-v1",
    "current_digest_version": "digest-v1",
    "keys": [{"version": "seal-v1", "root_key_base64": raiz()},
             {"version": "digest-v1", "root_key_base64": raiz()}],
})
escribe("cursor-keyring.json", {
    "format": "olivares.communication-cursor-keyring.v1",
    "current_kid": "cursor-k1",
    "keys": [{"kid": "cursor-k1", "key_base64": raiz()}],
})
PYCUSTODIA

# Use only the deterministic fixture runtime; admission, lifecycle and workspace confinement stay active.
# The AI tools of the demo estate: self-contained executables (a confined session child can read only its own
# program) that speak each tool's wire protocol and answer from recorded transcripts. No vendor account and no
# network. Five are pinned by their variables; the ACP Registry's Kimi Code, Qwen Code and Mistral Vibe have none,
# so the engine finds their stand-ins (kimi, qwen, vibe-acp) where it finds an install outside its managed tools:
# on its PATH, ahead of the system directories.
# Built where connector plugins already run: a temporary directory may be mounted noexec.
DEMO_TOOLS="${EXEC_TMP:-$DATA-run}/demo-tools"
python3 -I "$ROOT/scripts/demo-tools/build-demo-tools.py" "$DEMO_TOOLS"

# Disable WIF for this engine so inherited configuration cannot replace the synthetic token issuer.
# Both boots use the same activation and file-based custody settings.
# Keep & on the engine command so $! identifies the engine.
# The engine runs with a minimal PATH and an empty HOME: a capture must not show the tools or the paths of the
# machine that took it, and a clean install is what the guides describe.
mkdir -p "$DATA-run/home"
start_engine() {
  PATH="$DEMO_TOOLS:/usr/local/bin:/usr/bin:/bin" \
  HOME="$DATA-run/home" \
  OLIVARES_SESSION_RUNTIME_CLAUDE_BIN="$DEMO_TOOLS/claude" \
  OLIVARES_SESSION_RUNTIME_CODEX_BIN="$DEMO_TOOLS/codex" \
  OLIVARES_SESSION_RUNTIME_ANTIGRAVITY_BIN="$DEMO_TOOLS/antigravity" \
  OLIVARES_SESSION_RUNTIME_OPENCODE_BIN="$DEMO_TOOLS/opencode" \
  OLIVARES_SESSION_RUNTIME_GROK_BIN="$DEMO_TOOLS/grok" \
  OLIVARES_SESSION_RUNTIME_TOKEN_FILE="$DATA-run/demo-inference-token" \
  OLIVARES_SESSION_RUNTIME_WIF=0 \
  OLIVARES_COMMUNICATION_ACTIVATION=on \
  OLIVARES_COMMUNICATION_CONTENT_KEYRING_FILE="$K3_CUSTODY/content-keyring.json" \
  OLIVARES_COMMUNICATION_CURSOR_KEYRING_FILE="$K3_CUSTODY/cursor-keyring.json" \
  OLIVARES_KEY_WRAP= \
  DEMO_SESSION_LIVE=1 \
  TMPDIR="${EXEC_TMP:-${TMPDIR:-/tmp}}" \
  "$BIN" serve --insecure "$@" --listen "127.0.0.1:$PORT" \
    --grpc-listen "127.0.0.1:$GRPC_PORT" --data-dir "$DATA" >>"$DATA-run/engine.log" 2>&1 &
  PID=$!
}

# A license (OLIVARES_LICENSE_PATH) signed by a key the build does not embed verifies only where the data directory
# trusts that key. OLIVARES_CAPTURE_LICENSE_TRUST_PUB names its public key file: every engine this run boots trusts it.
# OLIVARES_CAPTURE_BEFORE_START_HOOK runs once, as `<hook> <binary> <data-dir>`, on the main store before its first
# boot: the place to activate that license there. Unset, neither changes anything.
trust_capture_license() {
  [ -n "${OLIVARES_CAPTURE_LICENSE_TRUST_PUB:-}" ] || return 0
  "$BIN" license trust set --data-dir "$1" --public-key "@$OLIVARES_CAPTURE_LICENSE_TRUST_PUB" --state current >/dev/null ||
    { echo "docs-captures: ⛔ could not trust the capture license key in $1" >&2; exit 2; }
}
trust_capture_license "$DATA"
if [ -n "${OLIVARES_CAPTURE_BEFORE_START_HOOK:-}" ]; then
  echo "==> Running the before-start hook on the main store"
  "$OLIVARES_CAPTURE_BEFORE_START_HOOK" "$BIN" "$DATA" ||
    { echo "docs-captures: ⛔ the before-start hook failed (exit $?)" >&2; exit 2; }
fi

echo "==> Booting engine (insecure, fresh store, K3 activation requested) on 127.0.0.1:$PORT"
start_engine

echo "==> Waiting for the engine to accept connections"
# Wait up to 240 seconds for health readiness; refusal includes the engine log.
ENGINE_UP=0
for _ in $(seq 1 480); do
  if curl --noproxy '*' -sf "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1; then ENGINE_UP=1; break; fi
  sleep 0.5
done
if [ "$ENGINE_UP" -ne 1 ]; then
  echo "docs-captures: ⛔ THE ENGINE DID NOT ACCEPT CONNECTIONS within 240 s (load1 $(cut -d' ' -f1 /proc/loadavg))." >&2
  echo "  Captures are unverified because no engine is available. Tail of its log:" >&2
  log_tail "$DATA-run/engine.log" 20
  exit 2
fi

# First-boot setup creates the demo administrator and the Larkspur Freight organization. The engine's
# --seed-demo is deliberately NOT used: it also writes ten synthetic observed sessions into the same
# tenant, and the home then counts them beside the canonical twenty-three. The banner prints
# the one-time token once; it is read here and never echoed. The setup reply is the user and its
# organization, with no secret in it. PORT and DATA name the engine (the review set's fresh installs set them).
first_start() {
SETUP_TOKEN="$(awk '/^=== FIRST-BOOT SETUP ===$/ { inside = 1; next }
                    inside && /^  Token: / { print $2; exit }' "$DATA-run/engine.log")"
if [ -z "$SETUP_TOKEN" ]; then
  echo "docs-captures: ⛔ the fresh engine printed no first-boot token; its store was not empty." >&2
  log_tail "$DATA-run/engine.log" 20
  exit 2
fi
SETUP_BODY="$(DEMO_SETUP_TOKEN="$SETUP_TOKEN" python3 -I -c '
import json, os
print(json.dumps({"token": os.environ["DEMO_SETUP_TOKEN"], "email": os.environ["DEMO_EMAIL"],
                  "password": "olivares-demo-estate", "organization": "Larkspur Freight"}))')"
SETUP_HTTP="$(printf '%s' "$SETUP_BODY" | curl -sS --noproxy '*' -o "$DATA-run/setup.json" -w '%{http_code}' \
  -X POST "http://127.0.0.1:$PORT/v1/setup" -H 'Content-Type: application/json' --data-binary @-)" || SETUP_HTTP=000
case "$SETUP_HTTP" in
2??) ;;
*)
  echo "docs-captures: ⛔ first-boot setup returned HTTP $SETUP_HTTP; without the demo administrator the canonical dataset refuses to run." >&2
  exit 2
  ;;
esac
unset SETUP_TOKEN SETUP_BODY
echo "==> First-boot setup created the Larkspur Freight organization and the demo administrator"
}
first_start

# Select the console modules while the first engine is up. The ceremony below stops it anyway, so the engine
# that serves the captures starts with them selected. A module switched on in a running engine is not wired to
# the sessions module: a skills import answers 503 (measured on the released 0.1 image) and
# the communications evidence is unavailable until a restart. This order needs no restart of its own.
TOKEN="$(printf '{"email":"%s","password":"olivares-demo-estate"}' "$DEMO_EMAIL" | curl --noproxy '*' -sf -X POST "http://127.0.0.1:$PORT/v1/auth/login" \
  -H 'Content-Type: application/json' --data-binary @- \
  | python3 -I -c 'import sys,json;print(json.load(sys.stdin)["token"])')"
TENANT="$(printf 'Authorization: Bearer %s\n' "$TOKEN" | curl --noproxy '*' -sf "http://127.0.0.1:$PORT/v1/auth/whoami" -H @- \
  | python3 -I -c 'import sys,json;print(json.load(sys.stdin)["grants"][0]["tenant"])')"
[ -n "$TENANT" ] || { echo "ERROR: could not resolve the demo tenant on the first engine" >&2; exit 1; }
BUILD_EDITION="$(printf 'Authorization: Bearer %s\n' "$TOKEN" | curl --noproxy '*' -sf "http://127.0.0.1:$PORT/v1/server-info" -H @- \
  | python3 -I -c 'import json,sys; print(json.load(sys.stdin)["edition"])')"
case "$BUILD_EDITION" in community|engineer|enterprise|business) ;; *) echo "ERROR: unknown build edition: $BUILD_EDITION" >&2; exit 1 ;; esac
# A build answers 403 edition_required to a module placed above it: select what this build carries.
MODULES="$(modules_in_edition "$BUILD_EDITION" "$ROOT/core/modulespec/modules.json" accessmap adoption catalog claude-agents compliance deploy evals finops gitpublish health inferenceproxy inventory knowledge models notify observability orchestration posture recording redteam reporting sandbox security sessions skills voice)" || exit 1
echo "==> Modules this $BUILD_EDITION build carries: $MODULES"
# shellcheck disable=SC2086 # the names are words
enable_console_modules "http://127.0.0.1:$PORT" $MODULES

echo "==> K3 activation ceremony on the STOPPED store"
kill "$PID" 2>/dev/null || true
ENGINE_STOPPED=0
for _ in $(seq 1 200); do
  # An exited child stays a zombie until it is reaped, so `kill -0` alone would wait the budget out.
  PROC_STATE="$(cut -d' ' -f3 "/proc/$PID/stat" 2>/dev/null || true)"
  if [ -z "$PROC_STATE" ] || [ "$PROC_STATE" = "Z" ]; then
    ENGINE_STOPPED=1
    break
  fi
  sleep 0.1
done
if [ "$ENGINE_STOPPED" -ne 1 ]; then
  echo "docs-captures: ⛔ the seeded engine (pid $PID) did not stop in 20 s; the ceremony needs the store STOPPED." >&2
  exit 2
fi
wait "$PID" 2>/dev/null || true
PID=""
if ! OLIVARES_COMMUNICATION_ACTIVATION=on \
  OLIVARES_COMMUNICATION_CONTENT_KEYRING_FILE="$K3_CUSTODY/content-keyring.json" \
  OLIVARES_COMMUNICATION_CURSOR_KEYRING_FILE="$K3_CUSTODY/cursor-keyring.json" \
  OLIVARES_KEY_WRAP= \
  PATH=/usr/local/bin:/usr/bin:/bin \
  HOME="$DATA-run/home" \
  TMPDIR="${EXEC_TMP:-${TMPDIR:-/tmp}}" \
  "$BIN" db activate-directory-writer --data-dir "$DATA" --expected-generation 1 \
  --writers-upgraded --writers-drained --actor docs-captures \
  --reason "disposable documentation-capture estate, serve stopped" >"$DATA-run/activation.txt" 2>&1; then
  echo "docs-captures: ⛔ the K3 activation ceremony failed; without it every communications door answers 503:" >&2
  tail -20 "$DATA-run/activation.txt" >&2 || true
  exit 2
fi

echo "==> Reopening the same store, so readiness observes the enforced writer"
start_engine
wait_engine() {
ENGINE_UP=0
for _ in $(seq 1 480); do
  kill -0 "$PID" 2>/dev/null || break
  if curl --noproxy '*' -sf "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1; then
    ENGINE_UP=1
    break
  fi
  sleep 0.5
done
if [ "$ENGINE_UP" -ne 1 ]; then
  echo "docs-captures: ⛔ the engine on 127.0.0.1:$PORT did not accept connections in 240 s, or it died. Tail of its log:" >&2
  log_tail "$DATA-run/engine.log" 20
  exit 2
fi
}
wait_engine
# The executable that really serves the captures, read from the running process and not from the path that was asked for.
DOCS_CAPTURE_BINARY_SHA256="$(sha256sum "/proc/$PID/exe" 2>/dev/null | cut -d' ' -f1)" || true
[[ "$DOCS_CAPTURE_BINARY_SHA256" =~ ^[0-9a-f]{64}$ ]] || { echo "docs-captures: cannot read the sha256 of the running engine" >&2; exit 2; }
export DOCS_CAPTURE_BINARY_SHA256
echo "==> Engine executable sha256 $DOCS_CAPTURE_BINARY_SHA256"

enter_demo() {
TOKEN="$(printf '{"email":"%s","password":"olivares-demo-estate"}' "$DEMO_EMAIL" | curl --noproxy '*' -sf -X POST "http://127.0.0.1:$PORT/v1/auth/login" \
  -H 'Content-Type: application/json' \
  --data-binary @- \
  | python3 -I -c 'import sys,json;print(json.load(sys.stdin)["token"])')"
TENANT="$(printf 'Authorization: Bearer %s\n' "$TOKEN" | curl --noproxy '*' -sf "http://127.0.0.1:$PORT/v1/auth/whoami" -H @- \
  | python3 -I -c 'import sys,json;print(json.load(sys.stdin)["grants"][0]["tenant"])')"
if [ -z "$TENANT" ]; then
  echo "ERROR: could not resolve the demo tenant" >&2
  redact_log "$DATA-run/engine.log" <"$DATA-run/engine.log" >&2
  exit 1
fi
}
enter_demo

# Preliminary routing probe only. A 4xx can precede the module's readiness check and therefore
# does not prove effective K3 readiness. Each captured handoffs view must independently obtain
# an authorized HTTP 200 collection read for its selected workspace.
K3_PROBE="$(printf 'Authorization: Bearer %s\n' "$TOKEN" | curl --noproxy '*' -s -o /dev/null -w '%{http_code}' \
  -H @- -H "X-Olivares-Tenant: $TENANT" \
  "http://127.0.0.1:$PORT/v1/m/sessions/inbox?workspace_id=00000000-0000-7000-8000-000000000000" || true)"
case "$K3_PROBE" in
2?? | 4??) echo "==> K3 preliminary routing probe HTTP $K3_PROBE; authorized collection proof remains required" ;;
*)
  echo "docs-captures: ⛔ K3 preliminary routing probe failed after the ceremony (HTTP ${K3_PROBE:-none}). Tail of the engine log:" >&2
  log_tail "$DATA-run/engine.log" 20
  exit 2
  ;;
esac


# Seed the three guide connectors after resolving the tenant and before capturing their
# views.
OLIVARES_TOKEN="$TOKEN" OTLP_BASE="$((PORT + 30))" OLIVARES_ENGINE_PID="$PID" \
  bash "$ROOT/scripts/seed-guide-connectors.sh" \
  "$BIN" "$DATA" "$TENANT" "$PORT" || {
  echo "docs-captures: ⛔ could not seed the guide connectors; the three guide captures" >&2
  echo "   would photograph an empty Connectors tab and look like the product has none." >&2
  exit 1
}
echo "==> Demo tenant: $TENANT"

# Only authenticated 200, the published 501 refusal and the edition refusal describe a capability. A
# capability placed above Community answers 403 edition_required on a Community build; any other
# 403 is not an answer about the capability.
capability_status() {
  local status
  status="$(printf 'Authorization: Bearer %s\n' "$TOKEN" | curl --noproxy '*' -sS -o "$DATA-run/capability.json" -w '%{http_code}' \
    "http://127.0.0.1:$PORT$1" -H @- -H "X-Olivares-Tenant: $TENANT")" || return 1
  case "$status" in
  200|501) ;;
  403)
    case "$(python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1]))["error"]["code"])' "$DATA-run/capability.json" 2>/dev/null)" in
    edition_required) ;;
    license_not_activated) echo "ERROR: $1 returned HTTP 403 license_not_activated — activate the Business license on this data dir before capturing" >&2; return 1 ;;
    *) echo "ERROR: $1 returned HTTP 403 without edition_required" >&2; return 1 ;;
    esac ;;
  *) echo "ERROR: $1 returned HTTP $status; expected 200, 501 or 403 edition_required" >&2; return 1 ;;
  esac
  printf '%s' "$status"
}
GRAPH_STATUS="$(capability_status '/v1/m/accessmap/graph')"
IDENTITY_STATUS="$(capability_status '/v1/m/governance/identities')"
paid_edition_refused "$BUILD_EDITION" "$GRAPH_STATUS" "$IDENTITY_STATUS" && exit 1
# The identity inventory is Community's. The access map is Engineer's (core/modulespec/modules.json): a
# Community build answers it 200 under an Engineer licence and 403 edition_required without one.
if [ "$BUILD_EDITION" = community ] && { [ "$IDENTITY_STATUS" != 200 ] || [ "$GRAPH_STATUS" = 501 ]; }; then
  echo 'ERROR: Community must serve the identity inventory, and the access graph or its edition refusal' >&2; exit 1
fi
echo "==> Build: $BUILD_EDITION; graph HTTP $GRAPH_STATUS; identity inventory HTTP $IDENTITY_STATUS"

# The demo dataset first: it is the one source of the canonical Larkspur Freight estate — the seven
# people, the three waiting approvals, the five folders and the recorded sessions. The seeders below
# fill the surfaces it does not own and must not add a second administrator, approval or run.
echo "==> Seeding the canonical Larkspur estate through the product API"
if ! OLIVARES_TOKEN="$TOKEN" python3 -I "$ROOT/scripts/seed-demo-dataset.py" \
    "http://127.0.0.1:$PORT" - "$TENANT" "$DATASET_ROOT"; then
  echo "docs-captures: ⛔ the demo dataset could not be seeded; refusing the capture phase" >&2
  exit 1
fi

# Seed work items through the product API after authentication, retaining lease and
# acceptance-criteria validation.
# Work item management is Olivares AI Engineer's (core/modulespec/modules.json: sessions work plane); a Community
# build answers 403 edition_required to the create, so it seeds none and no Community capture shows the view.
if [ "$BUILD_EDITION" = community ]; then
  echo "==> Work items are part of Olivares AI Engineer: none seeded on this Community build"
else
echo "==> Seeding work items through the product API"
OLIVARES_TOKEN="$TOKEN" python3 -I "$ROOT/scripts/seed-demo-work.py" \
  "http://127.0.0.1:$PORT" - "$TENANT" "$WS_ROOT" --canonical-estate
fi

# A session that changed two files: the demo tools replay recorded text and write nothing, so the harness makes
# the checkout refactor's two edits in its folder after the run started (Changes lists what changed since then;
# the recorded Edit carries the same change, so the conversation shows its diff). Every run does it, before the
# publications pass: the README's changed-files image and the gallery's session image
# (scripts/docs-captures-publications.txt) show that pane.
STOREFRONT="$DATASET_ROOT/repos/storefront-web"
[ -f "$STOREFRONT/src/checkout/Checkout.tsx" ] || { echo "docs-captures: ⛔ no storefront-web folder in the estate" >&2; exit 1; }
printf '%s\n' 'import { cartTotals } from "./totals"' '' 'export function Checkout({ cart }) {' \
  '  const { subtotal, tax, total } = cartTotals(cart)' '  return { subtotal, tax, total }' '}' \
  >"$STOREFRONT/src/checkout/Checkout.tsx"
printf '%s\n' '// Places an order and expects the confirmation page with the cart total.' \
  'test("checkout shows the total", async ({ page }) => {' '  await page.goto("/checkout")' \
  '  await expect(page.getByText("Total")).toBeVisible()' '})' >"$STOREFRONT/e2e/checkout.spec.ts"

# The gallery shows the real sign-in dialog before the account is connected. The
# estate's accounts drive live sessions, so use a fresh store with the same binary.
# Only the external CLI is a stand-in. Its login waits for a code it never receives.
gallery_data="$(engine_dir)"
FRESH_DIRS+=("$gallery_data")
gallery_bin="${EXEC_TMP:-$gallery_data-run}/gallery-tools"
mkdir -p "$gallery_bin" "$gallery_data-run/home"
trust_capture_license "$gallery_data"
cat >"$gallery_bin/claude" <<'CLAUDE'
#!/bin/sh
if [ "$1" = --setting-sources ]; then shift 2; fi
case "$1 $2" in
  '--version '*|'-v '*) echo '2.1.0 (Claude Code)' ;;
  'auth status') echo '{"loggedIn":false,"authMethod":"none"}'; exit 1 ;;
  'auth login')
    echo 'Open the sign-in page: https://claude.com/cai/oauth/authorize?code=true'
    read -r unused
    exit 1 ;;
  *) exit 2 ;;
esac
CLAUDE
chmod 0755 "$gallery_bin/claude"
gallery_port=$((PORT + 70))
PATH="$gallery_bin:/usr/local/bin:/usr/bin:/bin" HOME="$gallery_data-run/home" \
  OLIVARES_SESSION_RUNTIME_CLAUDE_BIN="$gallery_bin/claude" TMPDIR="${EXEC_TMP:-${TMPDIR:-/tmp}}" \
  "$BIN" serve --insecure --listen "127.0.0.1:$gallery_port" --grpc-listen "127.0.0.1:$((gallery_port + 1))" \
    --data-dir "$gallery_data" >"$gallery_data-run/engine.log" 2>&1 &
gallery_pid=$!
FRESH_PIDS+=("$gallery_pid")
PID=$gallery_pid PORT=$gallery_port DATA=$gallery_data wait_engine
[ "$(sha256sum "/proc/$gallery_pid/exe" | cut -d' ' -f1)" = "$DOCS_CAPTURE_BINARY_SHA256" ] ||
  { echo "The sign-in gallery engine has a different binary" >&2; exit 2; }
PORT=$gallery_port DATA=$gallery_data first_start
DOCS_CONNECT_TENANT="$(PORT=$gallery_port DATA=$gallery_data enter_demo && printf '%s' "$TENANT")"
export DOCS_CONNECT_TENANT DOCS_CONNECT_ORIGIN="http://localhost:$gallery_port"

# THE PUBLICATIONS PASS. The README and docs-home gallery images show the canonical Larkspur Freight estate the dataset
# just seeded, before the seeders below fill the estate to its per-surface targets: their agent stops, extra approval
# requests and adoption rows belong to the views that document those surfaces, and on the README's Overview they read
# as an alarm and a count nobody seeded. Every other view is taken by the estate pass, at the end.
# Clear the output directory so filtered runs cannot publish captures left by an earlier run; the estate pass adds
# to what this one writes.
clear_capture_outputs "$ROOT" || exit 2
mkdir -p "$ROOT/web/playwright-report/docs"
# The spec checks every image a page shows for retired names (NEVER_PUBLISHED in web/e2e/docs-capture-helpers.ts).
DOCS_REFERENCED_IDS="$(referenced_captures "$ROOT" | sed -E 's/-(light|dark)\.png$//' | sort -u)" || exit 2
export DOCS_REFERENCED_IDS
SKIP_IDS="${DOCS_CAPTURE_SKIP:-}"
export DOCS_CAPTURE_SKIP_IDS="$SKIP_IDS" DOCS_CAPTURE_EDITION="$BUILD_EDITION"
SKIP_ARGS=()
if [ -n "$SKIP_IDS" ]; then
  SKIP_ARGS=(--grep-invert "capture ($SKIP_IDS)( —| \\(|\$)")
  echo "==> Leaving out: $SKIP_IDS"
fi
RC=0
echo "==> Taking the README and gallery images on the canonical estate, before it is filled"
(cd "$ROOT/web" && DOCS_CAPTURE_PASS=publications PLAYWRIGHT_BASE_URL="http://localhost:$PORT" DEMO_TENANT="$TENANT" \
  pnpm exec playwright test e2e/docs-captures.spec.ts "${SKIP_ARGS[@]}" --pass-with-no-tests "$@") || RC=$?

# Fill each surface to its target with the idempotent seeder.
# Below-target results warn and continue so the captures show the remaining gaps.
# export-closure: absent-by-design docs/launch/objetivos-sembrado.json — it is the launch
# seeding-target catalogue, and this curation removes `docs/launch` ENTIRELY
# (the export curation script). Here it is DATA, not a call: in the published tree the path
# simply never matches, nothing executes it, and so there is no call to guard. Declaring it
# with the guarded-call class would misstate its class — that class requires a presence guard
# at the call site, and here there is NO call site.
#
echo "==> Filling the estate to the per-surface target"
# --prefijo: the rows are on screen in the lists; a name only this harness knows would date and mark the image.
# --objetivo: every page counts the stopped agents in its status line, and an estate with half of its agents
# stopped is an incident, not a sample; the kill switch page needs one.
VOLUME_RC=0
OLIVARES_TOKEN="$TOKEN" python3 -I "$ROOT/scripts/seed-estate-volume.py" \
  "http://127.0.0.1:$PORT" - "$TENANT" --prefijo larkspur --objetivo killswitch=1 || VOLUME_RC=$?
case "$VOLUME_RC" in
0) ;;
1) echo "    (some surfaces remain below their targets; the distribution above identifies them)" ;;
*)
  # 1 is an answer: the surfaces and their counts were read and are below target. Anything else
  # means the seeder could not look (target file missing, an unreadable agent list): the capture
  # must not publish empty Deploy and Health views as if the estate were complete.
  echo "    ⛔ the estate volume seeder COULD NOT LOOK (rc $VOLUME_RC); refusing the capture phase" >&2
  exit 2
  ;;
esac

# Report synthetic health states through the product API; unreported checks stay
# unknown.
echo "==> Reporting a probe against each declared health check"
OLIVARES_TOKEN="$TOKEN" python3 -I - "$PORT" "$TENANT" "$ROOT" <<'PYHEALTH' || echo "   (health probes skipped; the panel keeps its Unknown rows)" >&2
import json, os, sys, urllib.request

port, tenant, root = sys.argv[1:4]
sys.path.insert(0, os.path.join(root, "scripts", "lib"))
from redaccion import abre

token = os.environ["OLIVARES_TOKEN"]
base = f"http://127.0.0.1:{port}"

# Module requests require X-Olivares-Tenant as well as authentication.
def call(method, path, payload=None):
    data = json.dumps(payload).encode() if payload is not None else None
    req = urllib.request.Request(base + path, data=data, method=method,
                                 headers={"Authorization": f"Bearer {token}",
                                          "X-Olivares-Tenant": tenant,
                                          "Content-Type": "application/json"})
    # The shared opener uses no proxy for loopback and refuses a cross-origin redirect, which would
    # carry the Authorization header to another origin.
    with abre(req, timeout=10) as r:
        return json.loads(r.read() or b"{}")

checks = call("GET", "/v1/m/health/checks").get("items", [])
# Include degraded states so the capture shows the health distinctions.
ok = 0
for n, c in enumerate(checks):
    cid = c.get("id") or c.get("check_id")
    if not cid:
        continue
    estado = "degraded" if n % 5 == 4 else "healthy"
    try:
        call("POST", f"/v1/m/health/checks/{cid}/report",
             {"state": estado, "latency_ms": 40 + (n * 7) % 160})
        ok += 1
    except Exception:
        pass
print(f"   {ok}/{len(checks)} checks reported")
PYHEALTH

# Adoption data comes through OTLP. Register the source before reloading with SIGHUP;
# the runtime-reload API requires AAL3. A receiver already holding the port cannot be
# reconfigured there with the same address.
OTLP_PORT="$((PORT + 30))"
echo "==> Registering the claude connector for the OTLP plane on 127.0.0.1:$OTLP_PORT"
# Use the guide's claude-code-prod row for OTLP too; only one source may own
# olivares.claude.
if PATH=/usr/local/bin:/usr/bin:/bin HOME="$DATA-run/home" "$BIN" sources set --name claude-code-prod --kind claude --tenant "$TENANT" \
  --actor "docs-captures" --reason "seed the adoption plane for documentation captures" \
  --data-dir "$DATA" \
  --config "http_addr=127.0.0.1:$OTLP_PORT" --config enable_grpc=false \
  --config resource_labels=team,project,cost_center >/dev/null 2>&1; then
  # Reload to start the connector receiver before posting metrics.
  kill -HUP "$PID" 2>/dev/null || true
  OTLP_UP=0
  for _ in $(seq 1 20); do
    if curl --noproxy '*' -sf --connect-timeout 1 --max-time 2 -o /dev/null \
      -X POST "http://127.0.0.1:$OTLP_PORT/v1/metrics" \
      -H 'Content-Type: application/json' -d '{"resourceMetrics":[]}'; then
      OTLP_UP=1
      break
    fi
    sleep 0.5
  done
  # Report the engine's rejection reason when the receiver fails to start.
  if [ "$OTLP_UP" != "1" ] && command grep -q 'source rejected on reload' "$DATA-run/engine.log" 2>/dev/null; then
    echo "    ⛔ reload REJECTED the source; the engine explains why:"
    command grep 'source rejected on reload' "$DATA-run/engine.log" | tail -1 | sed 's/^/       /'
  fi
  if [ "$OTLP_UP" = "1" ]; then
    echo "==> Seeding the adoption plane through the connector receiver"
    # resource_labels must be set at registration so team labels reach adoption data.
    # Every session id the receiver sees is also a row of the Sessions list, with one event
    # and no name, so the volume is a team's, not a fleet's: four teams of two sessions
    # (the default of six teams of eight put 48 identical rows on the Sessions and
    # AgentOps views,).
    OLIVARES_TOKEN="$TOKEN" python3 -I "$ROOT/scripts/seed-adoption-otlp.py" \
      "http://127.0.0.1:$PORT" - "$TENANT" \
      --otlp "http://127.0.0.1:$OTLP_PORT/v1/metrics" --equipos 4 --por-equipo 2 || {
      echo "    (adoption seeding failed; captures will show zero adoption)"
    }
    # The subagents those sessions delegated to: the Orchestration page draws them.
    OLIVARES_TOKEN="$TOKEN" python3 -I "$ROOT/scripts/seed-adoption-otlp.py" \
      "http://127.0.0.1:$PORT" - "$TENANT" --delegations \
      --otlp "http://127.0.0.1:$OTLP_PORT/v1/metrics" --equipos 4 --por-equipo 2 || {
      echo "    (the delegations were not taken; the Orchestration page will be empty)"
    }
  else
    # Warn about missing adoption data and continue capturing the other views.
    echo "    ⛔ the OTLP receiver did not start on 127.0.0.1:$OTLP_PORT — captures will show ZERO adoption"
  fi
else
  echo "    ⛔ could not register the claude connector — captures will show ZERO adoption"
fi

# The home counts every observed row, including the adoption rows no run launched. The dataset's
# own check ran before adoption; read the plane back now so a row that landed on today (or still
# reads as live) refuses the capture instead of publishing a figure nobody seeded.
echo "==> Reading back the live plane after adoption"
if ! OLIVARES_TOKEN="$TOKEN" python3 -I "$ROOT/scripts/seed-demo-dataset.py" \
    "http://127.0.0.1:$PORT" - "$TENANT" "$DATASET_ROOT" --verify-live-plane; then
  echo "docs-captures: ⛔ an observed row outside the canonical runs would move the captured home; refusing the capture phase" >&2
  exit 2
fi

# Capture /setup on a separate unseeded engine; the seeded engine redirects to login.
# Only setup_required=true makes this route eligible for capture.
SETUP_PORT="$((PORT + 20))"
SETUP_DATA="$(engine_dir)"
cleanup_setup() {
  [ -n "${SETUP_PID:-}" ] && kill "$SETUP_PID" 2>/dev/null || true
  rm -rf "$SETUP_DATA" "$SETUP_DATA-run"
}
trap 'cleanup; cleanup_setup' EXIT

echo "==> Booting a SECOND engine, UNSEEDED, on 127.0.0.1:$SETUP_PORT (first-boot wizard)"
mkdir -p "$SETUP_DATA-run/home"
trust_capture_license "$SETUP_DATA"
PATH=/usr/local/bin:/usr/bin:/bin HOME="$SETUP_DATA-run/home" \
  "$BIN" serve --insecure --listen "127.0.0.1:$SETUP_PORT" \
  --grpc-listen "127.0.0.1:$((SETUP_PORT + 1))" --data-dir "$SETUP_DATA" >"$SETUP_DATA-run/engine.log" 2>&1 &
SETUP_PID=$!
# Check that the owned engine remains alive so another service cannot satisfy readiness.
SETUP_UP=0
# Same bound as the seeded engine (240 s): a fresh store bootstraps slowly on a loaded host (20 s was too short).
for _ in $(seq 1 480); do
  kill -0 "$SETUP_PID" 2>/dev/null || break
  if curl --noproxy '*' -sf --connect-timeout 2 --max-time 5 "http://127.0.0.1:$SETUP_PORT/healthz" >/dev/null 2>&1; then
    SETUP_UP=1
    break
  fi
  sleep 0.5
done
# False or unknown setup readiness warns and omits /setup; other captures continue.
# Known limit: a server-side user-read failure can also report setup_required=true;
# this client cannot distinguish that result from a fresh installation.
SETUP_REQUIRED=unknown
if [ "$SETUP_UP" = "1" ]; then
  SETUP_REQUIRED="$(python3 -I -c 'import sys,json;v=json.load(sys.stdin).get("setup_required");print("true" if v is True else ("false" if v is False else "unknown"))' \
    <<<"$(curl --noproxy '*' -sf --connect-timeout 2 --max-time 10 "http://127.0.0.1:$SETUP_PORT/v1/server-info")" 2>/dev/null || echo unknown)"
else
  echo "==> ⛔ the SECOND engine did not accept connections (or stopped): COULD NOT LOOK" >&2
fi
if [ "$SETUP_REQUIRED" = "true" ]; then
  echo "==> Second engine reports setup_required=true — the wizard is photographable"
  export SETUP_BASE_URL="http://127.0.0.1:$SETUP_PORT"
else
  echo "==> ⚠ Second engine reports setup_required=$SETUP_REQUIRED — skipping /setup capture (could not look)" >&2
  redact_log "$SETUP_DATA-run/engine.log" <"$SETUP_DATA-run/engine.log" >&2 || true
fi


# The review set (`--grep @review`) starts on a fresh install: one engine where no AI tool is signed in, one
# where the demo tools are signed in and nothing has run yet, and one whose only sessions ended their turn (idle).
# Each boots like the main engine and gets the demo administrator through first-boot setup; a run that does not
# ask for the review set does not pay for them.
case " $* " in
*" @review "*)
  MAIN_PID="$PID" MAIN_TOKEN="$TOKEN" MAIN_TENANT="$TENANT"
  for fresh in empty ready idle; do
    fd="$(engine_dir)"
    FRESH_DIRS+=("$fd")
    mkdir "$fd-run/home"
    trust_capture_license "$fd"
    case "$fresh" in empty) fp=$((PORT + 40)) ;; ready) fp=$((PORT + 50)) ;; idle) fp=$((PORT + 60)) ;; esac
    echo "==> Booting a fresh engine ($fresh) on 127.0.0.1:$fp for the review set"
    if [ "$fresh" = empty ]; then
      # As a person installs it: no AI tool on the engine's path and no inference token, so nothing is ready.
      PATH=/usr/local/bin:/usr/bin:/bin HOME="$fd-run/home" TMPDIR="${EXEC_TMP:-${TMPDIR:-/tmp}}" \
        "$BIN" serve --insecure --listen "127.0.0.1:$fp" --grpc-listen "127.0.0.1:$((fp + 1))" \
        --data-dir "$fd" >>"$fd-run/engine.log" 2>&1 &
      PID=$!
    else
      cp "$DATA-run/demo-inference-token" "$fd-run/demo-inference-token"
      PORT=$fp GRPC_PORT=$((fp + 1)) DATA=$fd start_engine
    fi
    FRESH_PIDS+=("$PID")
    PORT=$fp DATA=$fd wait_engine
    PORT=$fp DATA=$fd first_start
    if [ "$fresh" = empty ]; then
      export FRESH_BASE_URL="http://localhost:$fp"
      continue
    fi
    PORT=$fp DATA=$fd enter_demo
    fw="$(demo_dir)"
    FRESH_DIRS+=("$fw")
    if [ "$fresh" = ready ]; then
      OLIVARES_TOKEN="$TOKEN" python3 -I "$ROOT/scripts/seed-demo-dataset.py" "http://127.0.0.1:$fp" - "$TENANT" "$fw" \
        --steps edition,estate,providers,people,profiles || {
        echo "docs-captures: ⛔ could not sign the demo tools in on the fresh engine; the review set needs it" >&2
        exit 1
      }
      export READY_BASE_URL="http://localhost:$fp"
      continue
    fi
    # The estate's two sessions that end their turn and wait for the next input: idle, none working.
    OLIVARES_TOKEN="$TOKEN" python3 -I "$ROOT/scripts/seed-demo-dataset.py" "http://127.0.0.1:$fp" - "$TENANT" "$fw" \
      --steps edition,estate,providers,people,profiles,workspaces,sessions \
      --sessions 'Reconcile invoice export with billing ledger,Fix flaky checkout e2e test' || {
      echo "docs-captures: ⛔ could not leave two idle sessions on the fresh engine; the review set needs them" >&2
      exit 1
    }
    export IDLE_BASE_URL="http://localhost:$fp"
  done
  PID="$MAIN_PID" TOKEN="$MAIN_TOKEN" TENANT="$MAIN_TENANT"
  # A session waiting for a person: a fixture whose held turn asks once to run a command. It starts after the
  # estate's canonical checks, whose approval queue holds only the people's requests. The wait lasts as long as
  # the engine gives a person to answer (sessions.ApprovalWait), so the screens that show it run first.
  OLIVARES_TOKEN="$TOKEN" python3 -I "$ROOT/scripts/seed-demo-dataset.py" "http://127.0.0.1:$PORT" - "$TENANT" "$DATASET_ROOT" \
    --steps providers,profiles,workspaces,sessions --sessions 'Open the dependency upgrade pull request' || {
    echo "docs-captures: ⛔ no session of the estate waits for a person; the review set needs one" >&2
    exit 1
  }
  ;;
esac


# Recording is a Business capability: only a Business build has a recording session to open in
# the viewer, so a Community build asks for none and the spec skips /session-viewer.
if [ "$BUILD_EDITION" != community ]; then
  # Resolve the recording-session ID from the API and omit its viewer when none exists.
  DEMO_SESSION_ID="$(printf 'Authorization: Bearer %s\n' "$TOKEN" | curl --noproxy '*' -sf "http://127.0.0.1:$PORT/v1/m/recording/sessions" \
    -H @- -H "X-Olivares-Tenant: $TENANT" \
    | python3 -I -c 'import sys,json;d=json.load(sys.stdin);i=(d.get("items") or []);print(i[0]["id"] if i else "")' 2>/dev/null || echo "")"
  if [ -n "$DEMO_SESSION_ID" ]; then
    echo "==> Demo recording session: $DEMO_SESSION_ID"
    export DEMO_SESSION_ID
  else
    echo "==> ⚠ the seeded estate exposes no recording sessions — skipping /session-viewer capture" >&2
  fi
fi

echo "==> Running the docs-captures Playwright spec against live seeded data"
cd "$ROOT/web"
SPECS=(e2e/docs-captures.spec.ts)
# The Community spec above captures the access map itself, in every edition. A private
# capture suite is optional: when one is installed, it runs too.
if [ -f e2e/docs-captures-business.spec.ts ]; then
  SPECS+=(e2e/docs-captures-business.spec.ts)
fi
# The estate pass: every view but the README and gallery images, which the publications pass took above. A filter
# that leaves this pass without a test is no failure here: the evidence check below needs a take from either pass.
# Playwright's request client sends Secure browser-session cookies on localhost.
DOCS_CAPTURE_PASS=estate PLAYWRIGHT_BASE_URL="http://localhost:$PORT" DEMO_TENANT="$TENANT" \
  pnpm exec playwright test "${SPECS[@]}" "${SKIP_ARGS[@]}" --pass-with-no-tests "$@" || RC=$?
if ! compgen -G "$ROOT/web/playwright-report/docs/*.evidence.json" >/dev/null; then
  echo "docs-captures: ⛔ neither pass took a view: the filter matches no capture" >&2
  [ "$RC" -ne 0 ] || RC=1
fi

# Merge per-capture evidence even after a failed run so missing captures remain visible.
echo "==> Merging evidence from each capture into manifest.json"
DOCS_DIR="$ROOT/web/playwright-report/docs" python3 -I - <<'PY'
import glob, json, os, subprocess, time

d = os.environ["DOCS_DIR"]
tomas = []
skipped = {i: "Excluded by DOCS_CAPTURE_SKIP"
           for i in os.environ.get("DOCS_CAPTURE_SKIP_IDS", "").split("|") if i}
for f in sorted(glob.glob(os.path.join(d, "*.evidence.json"))):
    with open(f, encoding="utf8") as fh:
        evidence = json.load(fh)
    if "skipped" in evidence:
        skipped[evidence["id"]] = evidence["skipped"]
    else:
        tomas.append(evidence)
    os.remove(f)  # Per-capture files are merged into the manifest.


def git(*a):
    try:
        return subprocess.run(["git", *a], capture_output=True, text=True, check=True).stdout.strip()
    except Exception:
        return None


# Record dirty state with the commit; a commit alone cannot reproduce a modified tree.
sucio = git("status", "--porcelain")
por_vista = {}
for t in tomas:
    por_vista.setdefault(t["id"], set()).add(t["theme"])

# List views missing either theme in the same run.
descabalados = sorted(k for k, v in por_vista.items() if v != {"light", "dark"})

man = {
    "taken_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    "commit": git("rev-parse", "HEAD"),
    "release_image": os.environ.get("DOCS_CAPTURE_IMAGE"),
    "binary_sha256": os.environ.get("DOCS_CAPTURE_BINARY_SHA256"),
    "edition": os.environ.get("DOCS_CAPTURE_EDITION"),
    "tree_dirty": bool(sucio),
    "views": len(por_vista),
    "captures": len(tomas),
    "unpaired": descabalados,
    "skipped": skipped,
    # List panel IDs and measurements, ordered by text length and empty-panel count.
    # An empty panel does not prove that the view is empty or defective.
    "empty_panels": [
        {"id": i, "paneles_vacios": v, "texto_main": m}
        for i, v, m in sorted(
            {
                (t["id"], t.get("vacios", 0), t.get("texto_main", 0))
                for t in tomas
                if t.get("vacios", 0) > 0 and t["theme"] == "light"
            },
            key=lambda x: (x[2], -x[1]),
        )
    ],
    # Retain the declared reasons for captured panels without rows; do not fabricate
    # data.
    "empty_by_control": {
        "rate-limits": "the Anthropic Admin-API governance ingest is not wired; the view shows"
                       " the reason rather than a fabricated inventory",
        "console": "AAL3 step-up required to issue an invitation, so the pending-invitations"
                   " panel stays empty; a password-token seeder must not mint accounts",
    },
    # Keep uncaptured routes separate from captured panels without rows.
    "not_captured_by_control": {
        "accept-invite": "issuing an invitation requires AAL3 step-up (hardware,"
                         " phishing-resistant) and the harness session is AAL1, so a live"
                         " invitation cannot be seeded; the tokenless screen is an ERROR state"
                         " and publishing it as the view would be false authority. Retired"
                         " 2026-08-29 rather than published stale-by-control: a PNG that can"
                         " never be refreshed is a future trap. Restoring it needs AAL3 in the"
                         " harness, not a new selector.",
    },
    # Raw i18n keys must be zero; the usage check does not cover dynamic keys.
    "raw_i18n_keys": sum(t.get("claves_crudas", 0) for t in tomas),
    "raw_i18n_keys_by_capture": [
        {"id": t["id"], "theme": t["theme"], "n": t.get("claves_crudas", 0),
         "vistas": t.get("claves_crudas_vistas", [])}
        for t in sorted(tomas, key=lambda t: (t["id"], t["theme"]))
        if t.get("claves_crudas", 0) > 0
    ],
    "take": sorted(tomas, key=lambda t: (t["id"], t["theme"])),
}
with open(os.path.join(d, "manifest.json"), "w", encoding="utf8") as fh:
    json.dump(man, fh, indent=2, ensure_ascii=False)
    fh.write("\n")

if man["raw_i18n_keys"]:
    print("    RAW i18n KEYS: %d" % man["raw_i18n_keys"])
    for e in man["raw_i18n_keys_by_capture"][:8]:
        print("        %-26s %-6s %d  %s" % (e["id"], e["theme"], e["n"], ", ".join(e["vistas"][:4])))
else:
    print("    raw i18n keys: 0")

if man["empty_panels"]:
    print(f"    ⚠ {len(man['empty_panels'])} view(s) with an empty panel — C10-02 candidates, NOT empty views:")
    for e in man["empty_panels"][:12]:
        print(f"      {e['id']:24} empty panels={e['paneles_vacios']:2}  text in main={e['texto_main']}")
print(f"    {man['captures']} captures across {man['views']} views · commit {man['commit']}"
      + (" · ⚠ DIRTY TREE: the SHA does NOT reproduce these images" if man["tree_dirty"] else ""))
if descabalados:
    print(f"    ⚠ missing light/dark pair: {', '.join(descabalados)}")
for view, reason in skipped.items():
    print(f"    SKIPPED {view}: {reason}")
PY

# This fresh receipt belongs to the caller that started this run.
# export-closure: fixture web/playwright-report/docs/manifest.json — the capture run above writes it; run output, tracked in no tree
if [ -n "${DOCS_CAPTURE_RECEIPT:-}" ]; then
  cp "$ROOT/web/playwright-report/docs/manifest.json" "$DOCS_CAPTURE_RECEIPT"
fi

# PUBLICAR=1 requires a successful run, a clean tree and a manifest alongside the
# images.
if [ "${PUBLICAR:-0}" = "1" ]; then
  SRC="$ROOT/web/playwright-report/docs"
  if [ "$RC" -ne 0 ]; then
    echo "==> ⛔ NOT publishing: the run exited $RC. A failing batch has unverified captures." >&2
    exit "$RC"
  fi
  # Read the whole status output; an early-exiting consumer can trigger SIGPIPE under
  # pipefail.
  DIRTY="$(cd "$ROOT" && git status --porcelain)"
  if [ -n "$DIRTY" ]; then
    echo "==> ⛔ NOT publishing: the tree is DIRTY, so the manifest SHA does not reproduce these" >&2
    echo "       images. Commit or clean the changes, then run it again." >&2
    exit 2
  fi
  # Without the manifest that records where the captures come from, nothing is copied over the published images.
  has_manifest=0
  for art in "$SRC"/*; do
    if [ -f "$art" ] && [ "${art##*/}" = "manifest.json" ]; then has_manifest=1; fi
  done
  if [ "$has_manifest" -eq 0 ]; then
    echo "==> ⛔ NOT publishing: no manifest.json next to the captures, so their provenance is missing. Rerun the harness." >&2
    exit 2
  fi
  DEST="$ROOT/docs-site/public/console"
  mkdir -p "$DEST"
  # Publish current output by directory glob, excluding intermediate evidence files.
  # The exclusion list is empty because accept-invite is not captured; its missing-route
  # reason stays in the manifest. Keep capture eligibility distinct from publication.
  withheld_ids=""
  n=0
  withheld=0
  unreferenced=0
  # The site serves only captures that a docs page or a README names. Every take stays in $SRC and
  # in the manifest, which is what the route coverage check counts.
  # Verify the whole staged set before replacing the first published image.
  complete=0
  check_referenced_takes "$ROOT" "$SRC" "$SRC/manifest.json" staged || complete=1
  check_publications "$ROOT" "$SRC" staged || complete=1
  [ "$complete" = 0 ] || exit 1
  referenced="$(referenced_captures "$ROOT")" || exit 2
  for art in "$SRC"/*; do
    [ -f "$art" ] || continue
    base="$(basename "$art")"
    case "$base" in
    *.evidence.json) continue ;;
    *.png)
      # Here-string, not a pipe: an early `grep -q` exit would SIGPIPE the writer under pipefail.
      if ! grep -qxF "$base" <<<"$referenced"; then
        unreferenced=$((unreferenced + 1))
        continue
      fi
      ;;
    esac
    capture_id="${base%-light.png}"; capture_id="${capture_id%-dark.png}"
    case " $withheld_ids " in
    *" $capture_id "*)
      withheld=$((withheld + 1))
      continue
      ;;
    esac
    if [ "$base" = manifest.json ]; then
      # The site names the binary and each image. The commit stays in the run's own manifest, in $SRC.
      jq '.commit = null' "$art" >"$DEST/$base"
    else
      cp -f "$art" "$DEST/$base"
    fi
    n=$((n + 1))
  done
  echo "==> PUBLISHED $n artifact(s) in docs-site/public/console/ (including the manifest)"
  [ "$withheld" -gt 0 ] && echo "==> WITHHELD $withheld capture(s) because their declared state is not representative: $withheld_ids" >&2
  [ "$unreferenced" -gt 0 ] && echo "==> NOT PUBLISHED $unreferenced capture(s) that no docs page or README names; they stay in $SRC and in the manifest" >&2

  # The README and docs-home images: each pair the run wrote under publish/ goes to the repository path that
  # scripts/docs-captures-publications.txt names. Both themes passed the staged check above.
  image_count=0
  while read -r id _ stem; do
    mkdir -p "$ROOT/$(dirname "$stem")"
    for theme in light dark; do
      cp -f "$SRC/publish/$stem-$theme.webp" "$ROOT/$stem-$theme.webp"
      image_count=$((image_count + 1))
    done
  done < <(publication_targets "$ROOT")
  echo "==> PUBLISHED $image_count README and gallery images"
fi

exit $RC
