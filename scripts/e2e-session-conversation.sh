#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Live Playwright specs for the session conversation surface and the composer's "/"
# menu. Boots `serve --insecure --seed-demo` with the fixture driver (no provider
# account, no model turn), creates a named running session, and runs
# web/e2e/session-conversation.spec.ts and web/e2e/session-slash-menu.spec.ts.
# Extra arguments go to Playwright.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
. "$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/build-bin.sh"
. "$ROOT/scripts/lib/exec-tmpdir.sh"
. "$ROOT/scripts/lib/session-conversation-fixture.sh"
# shellcheck source=lib/engine-ready.sh
. "$ROOT/scripts/lib/engine-ready.sh"
# shellcheck source=lib/engine-boot.sh
. "$ROOT/scripts/lib/engine-boot.sh"

pick_ports() {
  python3 -c '
import random, socket
def free(p):
    a, b = socket.socket(), socket.socket()
    try:
        a.bind(("127.0.0.1", p)); b.bind(("127.0.0.1", p + 1))
        return True
    except (OSError, OverflowError):
        return False
    finally:
        a.close(); b.close()
low = 32768
try:
    low = int(open("/proc/sys/net/ipv4/ip_local_port_range").read().split()[0])
except (OSError, ValueError, IndexError):
    pass
for _ in range(100):
    p = random.randint(20000, low - 3) if low > 20010 else 0
    if p == 0:
        s = socket.socket(); s.bind(("127.0.0.1", 0)); p = s.getsockname()[1]; s.close()
    if free(p):
        print(p)
        raise SystemExit(0)
raise SystemExit("e2e-session-conversation: no free pair of ports on 127.0.0.1")
'
}
# E2E_PORT=0: the engine binds a port the kernel gives it (gRPC too) and the script reads the HTTP
# one back from its console.json (engine_console_port), so nothing can take it between a check
# and the bind. Without it, a free pair is picked as before.
PORT="${E2E_PORT:-$(pick_ports)}"
if [ "$PORT" = 0 ]; then
  GRPC_PORT=0
else
  GRPC_PORT="${E2E_GRPC_PORT:-$((PORT + 1))}"
fi
BIN="${OLIVARES_BIN:-$ROOT/bin/olivares}"

cleanup() {
  local rc=$?
  if [ "$rc" -ne 0 ] && [ -n "${DATA:-}" ] && [ -f "$DATA/engine.log" ]; then
    echo "==> e2e-session-conversation failed (rc=$rc); engine log tail:" >&2
    tail -n 80 "$DATA/engine.log" >&2 || true
  fi
  [ -n "${PID:-}" ] && kill "$PID" 2>/dev/null || true
  [ -n "${PID:-}" ] && wait "$PID" 2>/dev/null || true
  rm -rf "${DATA:-}" ${EXEC_TMP:+"$EXEC_TMP"}
}
DATA=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap cleanup EXIT

DATA="$(mktemp -d)"
PID=""

EXEC_TMP="$(olivares_exec_tmpdir)" || {
  echo "$(basename "$0"): no temporary directory on this box can execute" >&2
  exit 2
}

if [ ! -x "$BIN" ]; then
  echo "==> building $BIN"
  build_olivares_bin "$BIN"
fi
prepare_conversation_fixture

if [ "$PORT" != 0 ] && curl -sf --connect-timeout 1 "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1; then
  echo "$(basename "$0"): something already answers on 127.0.0.1:$PORT" >&2
  exit 2
fi

echo "==> serve --insecure --seed-demo with the conversation fixture driver"
TMPDIR="$EXEC_TMP" \
"$BIN" serve --insecure --seed-demo \
  --listen "127.0.0.1:$PORT" \
  --grpc-listen "127.0.0.1:$GRPC_PORT" \
  --data-dir "$DATA/estate" >"$DATA/engine.log" 2>&1 &
PID=$!
if [ "$PORT" = 0 ]; then
  start=$SECONDS
  until PORT="$(engine_console_port "$DATA/estate")"; do
    if ! kill -0 "$PID" 2>/dev/null || ((SECONDS - start >= ENGINE_READY_BOUND_S)); then
      echo "$(basename "$0"): the engine (pid $PID) recorded no port in $DATA/estate/console.json within $((SECONDS - start)) s; its log:" >&2
      cat "$DATA/engine.log" >&2
      exit 1
    fi
    sleep 0.5
  done
  echo "==> the engine holds 127.0.0.1:$PORT"
fi

wait_engine_ready "$PID" "http://127.0.0.1:$PORT/healthz" "$DATA/engine.log" || exit 1

LOGIN="$(curl -sf -X POST "http://127.0.0.1:$PORT/v1/auth/login" \
  -H 'Content-Type: application/json' \
  -d '{"email":"demo@olivares.local","password":"olivares-demo-estate"}')"
TOKEN="$(python3 -c 'import sys,json;print(json.load(sys.stdin).get("token",""))' <<<"$LOGIN")"
[ -n "$TOKEN" ] || { echo "demo login failed"; cat "$DATA/engine.log" >&2; exit 1; }

WHOAMI="$(printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -sf "http://127.0.0.1:$PORT/v1/auth/whoami" -H @-)"
TENANT="$(python3 -c 'import sys,json;print(json.load(sys.stdin)["grants"][0]["tenant"])' <<<"$WHOAMI")"
[ -n "$TENANT" ] || { echo "could not resolve demo tenant"; exit 1; }
echo "==> demo tenant $TENANT"

seed_conversation_fixture
# The message navigator's journey reads a long conversation from the tool's own transcript.
if [ -n "${E2E_MESSAGES_FIXTURE:-}" ]; then
  seed_messages_transcript
fi
# The member's own journey (`E2E_MEMBER_FIXTURE=1 E2E_SPECS=e2e/member-works.spec.ts`, on a build
# that gives the member role): a member given the fixture's folder.
if [ "${E2E_MEMBER_FIXTURE:-}" = 1 ]; then
  seed_member_fixture
fi

# Specs to run (default: the conversation and the slash menu); the message navigator's
# journey is `E2E_MESSAGES_FIXTURE=1 E2E_SPECS=e2e/session-messages.spec.ts`, and the
# sent-message journey `E2E_SENT_FIXTURE=1 E2E_SPECS=e2e/session-sent-message.spec.ts`.
SPECS="${E2E_SPECS:-e2e/session-conversation.spec.ts e2e/session-slash-menu.spec.ts}"
echo "==> Playwright $SPECS"
cd "$ROOT/web"
PLAYWRIGHT_BASE_URL="http://127.0.0.1:$PORT" \
DEMO_TENANT="$TENANT" \
E2E_SESSION_FOLDER="$CONVERSATION_FIXTURE_FOLDER" \
  nice -n 10 pnpm exec playwright test $SPECS "$@"
