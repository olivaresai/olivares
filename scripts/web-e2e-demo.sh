#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# UI leg of the E2E: drive the EMBEDDED web against the REAL binary serving
# REAL seeded data (no /v1 mocks). Builds the web bundle + binary, boots
# `serve --insecure --seed-demo` (which loads a synthetic estate through the real
# event bus), resolves the demo tenant id, and runs the Playwright demo and focused
# console-functional specs against live backend data.
#
# Usage: [E2E_DEMO_SPECS='e2e/a.spec.ts e2e/b.spec.ts'] scripts/web-e2e-demo.sh [Playwright arguments]
# Requires: go, pnpm, Playwright chromium (`pnpm --dir web exec playwright install chromium`).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

# Isolate engine + Chromium inside a private loopback netns when requested (e.g.
# CI workflows that keep `run: bash scripts/web-e2e-demo.sh` literal). Guarded
# by an env sentinel so re-exec runs at most once, before mktemp/trap are armed.
if [ "${OLIVARES_LOOPBACK_NETNS:-0}" = "1" ] && [ -z "${_OLIVARES_IN_LOOPBACK_NETNS:-}" ]; then
  export _OLIVARES_IN_LOOPBACK_NETNS=1
  exec python3 -I "$ROOT/scripts/with-loopback-netns.py" -- bash "$ROOT/scripts/web-e2e-demo.sh" "$@"
fi

# The engine binary is built ONE way outside a release: see scripts/lib/build-bin.sh.
# Writing the flags out longhand here is what let five scripts drift from build:bin.
. "$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/build-bin.sh"
. "$ROOT/scripts/lib/select-console-modules.sh"
# shellcheck source=lib/edition-probe.sh
. "$ROOT/scripts/lib/edition-probe.sh"
. "$ROOT/scripts/lib/session-conversation-fixture.sh"
# shellcheck source=lib/engine-ready.sh
. "$ROOT/scripts/lib/engine-ready.sh"
# A spec that walks /setup needs an engine nobody has set up: it runs on one of its own (boot_engine_at).
# shellcheck source=lib/engine-boot.sh
. "$ROOT/scripts/lib/engine-boot.sh"
# shellcheck source=lib/redact-log.sh
. "$ROOT/scripts/lib/redact-log.sh"
# E2E_PORT=0 lets the engine take a port the kernel gives it and reads it back from its console.json
# (engine_console_port), so no other process can take the port between a check and the bind. The
# gRPC listener, which nothing here uses, always takes one that way.
PORT="${E2E_PORT:-8466}"
# ⛔ THE TRAP IS ARMED BEFORE THE FIRST TEMPORARY. It used to come AFTER in all four, and
#    a failure between the `mktemp` and the `trap` —measured with rc 7— left all four temporaries
#    alive, ownerless and with nobody to delete them. The cleanup function tolerates its
#    variables not existing yet (all are read with `${VAR:-}`), so arming it early
#    costs nothing and closes the whole window.
cleanup() {
  local rc=$?
  # A failed run leaves the engine's own log beside Playwright's traces, where the workflow uploads it: a trace
  # shows what the page saw, the log says why. Playwright empties that folder when it starts, not when it ends.
  if [ "$rc" -ne 0 ] && [ -n "${DATA:-}" ] && [ -f "$DATA/engine.log" ]; then
    if mkdir -p "$ROOT/web/test-results" &&
      redact_log "$DATA/engine.log" <"$DATA/engine.log" >"$ROOT/web/test-results/demo-engine.log"; then
      echo "web-e2e-demo: failed (exit $rc); the engine log is kept as web/test-results/demo-engine.log" >&2
    fi
  fi
  [ -n "${PID:-}" ] && kill "$PID" 2>/dev/null || true
  [ -n "${PID:-}" ] && wait "$PID" 2>/dev/null || true
  # The first-boot engines, by `<pid> <starttime>` as boot_engine_at recorded them: a pid that
  # is gone or now belongs to another process is not signalled.
  if [ -n "${DATA:-}" ] && [ -s "$DATA/first-boot.pids" ]; then
    local p want
    while read -r p want; do
      if [ -z "${p:-}" ] || [ -z "${want:-}" ] || [ "$(engine_proc_starttime "$p")" != "$want" ]; then
        continue
      fi
      kill "$p" 2>/dev/null || true
      for _ in 1 2 3 4 5 6 7 8 9 10; do engine_proc_gone "$p" && break; sleep 0.2; done
      engine_proc_gone "$p" || kill -9 "$p" 2>/dev/null || true
    done <"$DATA/first-boot.pids"
  fi
  rm -rf "${DATA:-}" ${EXEC_TMP:+"$EXEC_TMP"}
}
DATA=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap cleanup EXIT

DATA="$(mktemp -d)"
BIN="${OLIVARES_BIN:-$ROOT/bin/olivares}"


# ⛔ THIS GOES AFTER THE `trap`, and it is not aesthetic order. The scratch is created
#    here; if it were created BEFORE the cleanup is armed, any failure in the intermediate
#    setup —another `mktemp`, a `curl`— would leave it hanging with no owner. The window was
#    18 to 41 lines depending on the script. Now there is no window.
# ⛔ THE ENGINE EXTRACTS ITS PLUGINS TO `$TMPDIR` AND EXECUTES THEM (`cmd/olivares/boot.go:1423`), and in these
#    containers `/tmp` is mounted noexec, so the `fork/exec` fails with the bit set and the
#    source is rejected on reload. A directory that executes is PROBED —it is not deduced from the path—
#    and passed to the engine. If none executes it is SAID, because silence here reads as «it was not
#    needed». Detail and honest scope are in the library header.
# shellcheck source=/dev/null
. "$ROOT/scripts/lib/exec-tmpdir.sh"
# ⛔ IT REFUSES, IT DOES NOT WARN. The previous version printed the warning, emptied
#    `EXEC_TMP` and STARTED ANYWAY with `/tmp`: that is, the safeguard secured nothing — the engine
#    went back to extracting its plugins where it cannot execute them and the source was rejected on
#    reload, silently and deny-closed, which is exactly the failure this script exists to
#    close. A control that warns and carries on is not a control: it is a comment with an `echo`.
EXEC_TMP="$(olivares_exec_tmpdir)" || {
  echo "$(basename "$0"): ⛔ CANNOT START: no temporary directory allows EXECUTION." >&2
  echo "   The engine extracts its connector plugins to \$TMPDIR and LAUNCHES them" >&2
  echo "   (cmd/olivares/boot.go), but none of the candidate directories here allows execve —" >&2
  echo "   typically because /tmp is mounted noexec. Starting anyway would silently leave the" >&2
  echo "   connector plane unavailable." >&2
  echo "   Remedy: export OLIVARES_EXEC_TMPDIR pointing to a directory that permits execution." >&2
  exit 2
}

port_is_open() {
  (exec 3<>"/dev/tcp/127.0.0.1/$1") >/dev/null 2>&1
}

if [ "$PORT" != 0 ] && curl -sf "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1; then
  echo "ERROR: port $PORT already serves an Olivares health endpoint" >&2
  exit 1
fi

if [ -n "${OLIVARES_BIN:-}" ]; then
  [ -x "$BIN" ] || { echo 'ERROR: OLIVARES_BIN must name an executable release candidate' >&2; exit 1; }
  echo '==> Using the supplied release candidate'
else
  echo "==> Building web bundle + olivares binary"
  pnpm --dir "$ROOT/web" install --frozen-lockfile >/dev/null
  pnpm --dir "$ROOT/web" run build
  build_olivares_bin "$BIN"
fi

# Recheck the listener after the long build. The early health probe fails fast
# for a stale engine; this TCP check also catches a non-HTTP occupant.
if [ "$PORT" != 0 ] && port_is_open "$PORT"; then
  echo "ERROR: port $PORT is already occupied" >&2
  exit 1
fi

prepare_conversation_fixture

# A new installation runs the standard modules and the ones that hold seeded data
# (cmd/olivares/moduleprofile_settings.go); every other module answers with its calm
# "Turn on" page, which has no grid, no verb and no dashboard section to drive. These specs
# exist to drive the console screens over live data, so the script states what the engine
# runs: this node's own module profile, in the file the engine reads at boot, selecting every
# module the catalog offers. A module this build does not have is ignored by the engine.
mkdir -p "$DATA/estate"
python3 -I - "$ROOT/core/modulespec/modules.json" "$DATA/estate/module-profile.json" <<'PY'
import datetime
import json
import os
import sys

catalog, target = sys.argv[1:3]
with open(catalog) as f:
    selected = sorted(m["namespace"] for m in json.load(f) if m.get("selectable"))
# An empty selection is authoritative to the engine: it would boot with no modules at all.
if not selected:
    sys.exit(f"no selectable module in {catalog}")
doc = {
    "version": "olivares.module.profile.v2",
    "selected": selected,
    "updated_at": datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
}
with open(os.open(target, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "w") as f:
    json.dump(doc, f, indent=2)
    f.write("\n")
PY

echo "==> Booting engine (insecure, demo-seeded) on 127.0.0.1:$PORT"
TMPDIR="${EXEC_TMP:-${TMPDIR:-/tmp}}" \
"$BIN" serve --insecure --seed-demo --listen "127.0.0.1:$PORT" \
  --grpc-listen "127.0.0.1:0" --data-dir "$DATA/estate" >"$DATA/engine.log" 2>&1 &
PID=$!
if [ "$PORT" = 0 ]; then
  start=$SECONDS
  until PORT="$(engine_console_port "$DATA/estate")"; do
    if ! kill -0 "$PID" 2>/dev/null || ((SECONDS - start >= ENGINE_READY_BOUND_S)); then
      echo "ERROR: the engine (pid $PID) recorded no port in $DATA/estate/console.json within $((SECONDS - start)) s; its log:" >&2
      cat "$DATA/engine.log" >&2
      exit 1
    fi
    sleep 0.5
  done
  echo "==> The engine holds 127.0.0.1:$PORT"
fi

echo "==> Waiting for the engine to answer (at most ${ENGINE_READY_BOUND_S} s; scripts/lib/engine-ready.sh)"
wait_engine_ready "$PID" "http://127.0.0.1:$PORT/healthz" "$DATA/engine.log" || exit 1

# Resolve the demo tenant id (the spec seeds it as the active tenant).
TOKEN=""
for _ in $(seq 1 40); do
  if ! kill -0 "$PID" 2>/dev/null; then
    break
  fi
  LOGIN="$(printf '%s' '{"email":"demo@olivares.local","password":"olivares-demo-estate"}' | curl -sf -X POST "http://127.0.0.1:$PORT/v1/auth/login" \
    -H 'Content-Type: application/json' \
    --data-binary @- || true)"
  TOKEN="$(python3 -c 'import sys,json;print(json.load(sys.stdin).get("token", ""))' \
    <<<"$LOGIN" 2>/dev/null || true)"
  if [ -n "$TOKEN" ]; then
    break
  fi
  sleep 0.5
done
if [ -z "$TOKEN" ]; then
  echo "ERROR: demo login did not become ready" >&2
  cat "$DATA/engine.log" >&2
  exit 1
fi

TENANT=""
for _ in $(seq 1 40); do
  if ! kill -0 "$PID" 2>/dev/null; then
    break
  fi
  WHOAMI="$(printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -sf "http://127.0.0.1:$PORT/v1/auth/whoami" \
    -H @- || true)"
  TENANT="$(python3 -c 'import sys,json;print(json.load(sys.stdin)["grants"][0]["tenant"])' \
    <<<"$WHOAMI" 2>/dev/null || true)"
  if [ -n "$TENANT" ]; then
    break
  fi
  sleep 0.5
done
if [ -z "$TENANT" ]; then
  echo "ERROR: could not resolve the demo tenant" >&2
  cat "$DATA/engine.log" >&2
  exit 1
fi
echo "==> Demo tenant: $TENANT"
seed_conversation_fixture

# Enable the optional shared readers exercised by the browser journey.
enable_console_modules "http://127.0.0.1:$PORT" accessmap catalog compliance evals finops health inventory knowledge models notify observability orchestration recording redteam reporting security sessions voice

# Only authenticated 200, the published 501 refusal and the edition refusal describe a capability. A
# capability placed above Community answers 403 edition_required on a Community build; any other
# 403 is not an answer about the capability.
capability_status() {
  local status
  status="$(printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -sS -o "$DATA/capability.json" -w '%{http_code}' \
    "http://127.0.0.1:$PORT$1" -H @- -H "X-Olivares-Tenant: $TENANT")" || return 1
  case "$status" in
  200|501) ;;
  403) python3 -I -c 'import json,sys; sys.exit(json.load(open(sys.argv[1]))["error"]["code"] != "edition_required")' \
    "$DATA/capability.json" 2>/dev/null || { echo "ERROR: $1 returned HTTP 403 without edition_required" >&2; return 1; } ;;
  *) echo "ERROR: $1 returned HTTP $status; expected 200, 501 or 403 edition_required" >&2; return 1 ;;
  esac
  printf '%s' "$status"
}
GRAPH_STATUS="$(capability_status '/v1/m/accessmap/graph')"
IDENTITY_STATUS="$(capability_status '/v1/m/governance/identities')"
BUILD_EDITION="$(printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -sf "http://127.0.0.1:$PORT/v1/server-info" -H @- \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["edition"])')"
case "$BUILD_EDITION" in community|enterprise|business) ;; *) echo "ERROR: unknown build edition: $BUILD_EDITION" >&2; exit 1 ;; esac
paid_edition_refused "$BUILD_EDITION" "$GRAPH_STATUS" "$IDENTITY_STATUS" && exit 1
# The identity inventory is Community's. The access map is Engineer's (core/modulespec/modules.json): a
# Community build answers it 200 under an Engineer licence and 403 edition_required without one.
if [ "$BUILD_EDITION" = community ] && { [ "$IDENTITY_STATUS" != 200 ] || [ "$GRAPH_STATUS" = 501 ]; }; then
  echo 'ERROR: Community must serve the identity inventory, and the access graph or its edition refusal' >&2; exit 1
fi
echo "==> Build: $BUILD_EDITION; graph HTTP $GRAPH_STATUS; identity inventory HTTP $IDENTITY_STATUS"


if ! kill -0 "$PID" 2>/dev/null; then
  echo "ERROR: engine exited before Playwright" >&2
  cat "$DATA/engine.log" >&2
  exit 1
fi

echo "==> Running Playwright demo and console-functional specs against live seeded data"
cd "$ROOT/web"
# console-keyboard-routes.spec.ts runs HERE and not in scripts/web-e2e.sh, and the reason is
# measured rather than stylistic: that script puts every spec which does not fill `#token`
# on one shared engine that nothing sets up, so a spec signing in as demo@olivares.local
# finds no login form, signs nobody in, and then grades the login page as if it were the
# ten routes. The spec carries the DEMO_TENANT guard so that case is a visible SKIP; this
# line is what makes it actually RUN.
# first-screens.spec.ts joins them for the same reason and with the same
# guard: it signs in as the demo operator, and on the shared engine of scripts/web-e2e.sh
# it would grade the login page in nine languages and call it green.
# session-work-surface.spec.ts likewise: it opens a COLD deep link in a second
# browser context carrying the signed-in state, which only means anything against an
# engine that actually has sessions in it.
# console-wide-standard.spec.ts for the same reason again, and with one of its own:
# it MEASURES the rail in nine languages (`scrollWidth > clientWidth`) and the computed
# font size of a painted element, and both of those need a real console with a real
# estate behind it — on the shared engine it would measure the login page nine times.
# pane-resize.spec.ts for the same reason: it signs in as the demo operator and drags a handle,
# then opens a second browser to see the width the engine kept.
# session-row-menu.spec.ts comes after the session specs: it launches, stops and deletes a session of its own on
# the conversation fixture's profile, and no session spec after it should see that estate move.
# theme-black.spec.ts MEASURES the painted background of the main places in Black, Dark and
# Light; on the shared engine it would measure the login page, so it carries the same guard.
# settings-sections.spec.ts for the same reason: it signs in as the demo operator and walks AI tools,
# Workspaces and Back inside Settings, which the shared engine cannot sign in to. It creates a
# profile on this engine (Playwright runs the files in name order, not in the order of this list).
# console-keyboard-actions.spec.ts for the same reason: its keyboard-only approve walk needs the
# seeded estate's pending approvals, and on the shared engine it would grade the login page.
SPECS=(e2e/demo-graph.spec.ts e2e/console-func-l4.spec.ts e2e/console-keyboard-routes.spec.ts
  e2e/first-screens.spec.ts e2e/session-work-surface.spec.ts e2e/console-wide-standard.spec.ts
  e2e/pane-resize.spec.ts e2e/session-row-menu.spec.ts e2e/theme-black.spec.ts
  e2e/settings-sections.spec.ts e2e/console-keyboard-actions.spec.ts
  e2e/console-every-route-phone.spec.ts)
# The access map is Engineer's, which demo-graph.spec.ts above covers; what only Business holds of it
# is M6, a group's or a department's reach, proved end to end by grants-reach.spec.ts (it skips itself, saying why, on a
# build without departments). The identity inventory is Community's; a Business build adds console-func-l4-business.
# A non-Community build that serves either must carry that proof, or this script refuses; an installed one always runs.
if [ "$BUILD_EDITION" != community ]; then
  if [ "$GRAPH_STATUS" = 200 ]; then
    [ -f e2e/grants-reach.spec.ts ] || { echo "ERROR: available Business graph requires its Business E2E suite (grants-reach: a group's and a department's reach)" >&2; exit 1; }
  fi
  if [ "$IDENTITY_STATUS" = 200 ]; then
    [ -f e2e/console-func-l4-business.spec.ts ] || { echo 'ERROR: available Business identity inventory requires its private E2E suite' >&2; exit 1; }
  fi
fi
for private in e2e/grants-reach.spec.ts e2e/console-func-l4-business.spec.ts; do
  [ -f "$private" ] && SPECS+=("$private")
done
# The timed proofs are not in this list: a reload to a usable composer and a cold load's
# first paint are timings, taken only on CPUs the proof has to itself, and on a shared runner they
# can only answer «could not measure». The workflows name them, with their self-test e2e/quiet-cpu.spec.ts,
# on the speed runner (console-first-use's console-proofs).
# The shell: the bar's controls at 390 px do not overlap, and Ctrl+B and Ctrl+Alt+B survive a reload
# (R2 and row 3 of the shell area). It skips without DEMO_TENANT, which this script sets.
SPECS+=(e2e/navigation-places.spec.ts)
# E2E_DEMO_SPECS (space-separated spec paths under web/) replaces the list above. A workflow that
# proves one console row against this seeded engine names its specs and runs nothing else: the
# whole list is the manual `task e2e:web:demo`.
if [ -n "${E2E_DEMO_SPECS:-}" ]; then
  read -r -a SPECS <<<"$E2E_DEMO_SPECS"
fi
# A spec that fills the setup form's #token walks /setup, which the seeded engine has done long
# before: on it such a spec can only fail (grants-reach did, on the Business tree). As in
# scripts/web-e2e.sh, which specs those are is derived, never listed, and each gets a virgin engine
# of this same binary (and license) after the demo run.
DEMO=() FIRSTBOOT=()
for spec in "${SPECS[@]}"; do
  if grep -qE "locator\('#token'\)" "$spec" 2>/dev/null; then FIRSTBOOT+=("$spec"); else DEMO+=("$spec"); fi
done
# The demo operator's interface state (language, theme, density, the folded navigation, pane widths)
# is kept on the engine, so a fresh browser does not clear it: web/e2e/demo-estate.ts puts this
# state back before every test, and a spec that chose Spanish no longer leaves the next one in it.
printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -sf "http://127.0.0.1:$PORT/v1/m/consoleviews/ui-state" \
  -H @- -H "X-Olivares-Tenant: $TENANT" >"$DATA/ui-state.json" ||
  { echo "ERROR: could not read the demo operator's interface state to restore it between tests" >&2; exit 1; }
rc=0
if [ "${#DEMO[@]}" -gt 0 ]; then
  # Playwright sends Secure browser-session cookies over the trusted localhost origin.
  PLAYWRIGHT_BASE_URL="http://localhost:$PORT" DEMO_TENANT="$TENANT" E2E_DEMO_UI_STATE="$DATA/ui-state.json" \
    pnpm exec playwright test "${DEMO[@]}" "$@" || rc=$?
fi
if [ "${#FIRSTBOOT[@]}" -gt 0 ]; then
  : >"$DATA/first-boot.pids"
  for spec in "${FIRSTBOOT[@]}"; do
    # Port 0: the engine binds what the kernel gives it, and its console.json says which.
    echo "==> [$spec] booting a virgin engine on a port of its own"
    first="$DATA/first-boot-$(basename "$spec" .spec.ts)"
    setup_token="$(TMPDIR="${EXEC_TMP:-${TMPDIR:-/tmp}}" boot_engine_at "$BIN" 0 "$first" "$DATA/first-boot.pids")" || exit 1
    port="$(engine_console_port "$first")" || { echo "ERROR: the first-boot engine of $spec recorded no port in $first/console.json" >&2; exit 1; }
    echo "==> [$spec] the virgin engine holds 127.0.0.1:$port"
    # Playwright empties its output directory when it starts, so a caller's --output gets a
    # subdirectory per first-boot spec here: the demo run's traces and screenshots stay.
    sub="first-boot-$(basename "$spec" .spec.ts)" args=() next_is_output="" output=""
    for arg in "$@"; do
      if [ -n "$next_is_output" ]; then arg="$arg/$sub"; next_is_output=""
      elif [ "$arg" = --output ]; then next_is_output=1 output=1
      elif [ "${arg#--output=}" != "$arg" ]; then arg="$arg/$sub" output=1
      fi
      args+=("$arg")
    done
    [ -n "$output" ] || args+=("--output=test-results/$sub")
    PLAYWRIGHT_BASE_URL="http://localhost:$port" PLAYWRIGHT_SETUP_TOKEN="$setup_token" \
      pnpm exec playwright test "$spec" ${args[@]+"${args[@]}"} || rc=$?
  done
fi
exit "$rc"
