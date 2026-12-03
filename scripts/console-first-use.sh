#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# One fresh engine, no seeded sessions; only the external tool is a stand-in.
#   console-first-use.sh [SPEC]   SPEC defaults to e2e/console-first-use.spec.ts; any other
#   first-boot spec (one that fills the setup form's #token) runs on its own fresh engine the same way.
set -euo pipefail
SPEC="${1:-e2e/console-first-use.spec.ts}"
[ -f "$(cd "$(dirname "$0")/.." && pwd)/web/$SPEC" ] || { echo "console-first-use: no spec web/$SPEC" >&2; exit 2; }
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
. "$ROOT/scripts/lib/engine-boot.sh"
. "$ROOT/scripts/lib/exec-workdir.sh"
. "$ROOT/scripts/lib/session-conversation-fixture.sh"
BIN="${OLIVARES_BIN:-$ROOT/bin/olivares}"
# A port per run, so two runs on one runner never share one, and the engine's gRPC port, the
# next one, must bind too. Both are closed before the engine binds them, and a port in the
# kernel's ephemeral range is not safe in that window: any outbound connection on the host
# (another job's browser, a download) can be given it as its source port, and then the
# engine's bind fails with "address already in use" though nothing listens (run
# 43294621284, job 2). So the pair is drawn below that range when there is room, and a boot
# that still loses the race is retried on another pair (see the boot below).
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
raise SystemExit("console-first-use: no free pair of ports on 127.0.0.1")
'
}
PORT="${E2E_PORT:-$(pick_ports)}"
# The engine runs the tool stand-in from here, and /tmp is noexec on some hosts.
DATA="$(olivares_pick_exec_workdir console-first-use)" || {
  echo "console-first-use: no executable scratch directory" >&2
  exit 2
}
PIDFILE="$DATA/engine.pids"
touch "$PIDFILE"
# A failed run leaves what its cause needs where the workflow uploads it: the engine's own
# log (the boot time is spent inside it) next to Playwright's traces in its own subdirectory
# under web/test-results, so a later spec in the same job cannot wipe an earlier spec's trace.
SPEC_NAME="$(basename "${SPEC%.spec.ts}")"
DIAG="$ROOT/web/test-results/$SPEC_NAME"
host_load() {
  printf 'load=%s mem_available_mib=%s cpus=%s' "$(cut -d' ' -f1-3 /proc/loadavg)" \
    "$(awk '/^MemAvailable:/ {print int($2/1024)}' /proc/meminfo)" "$(nproc)"
}
# The one-time setup token is a credential: the engine log, as printed here and as kept in
# web/test-results, shows olst_<redacted>. That is all this script redacts. What Playwright
# writes into web/test-results (the trace's tokens, Authorization and Cookie values, cookies,
# the journey's password) is removed by scripts/redact-first-use-artifacts.py, which the
# workflow runs before it uploads and which fails the upload if a secret is left; the
# failure screenshot is a PNG that no script can read, so the spec masks the token field.
redact_token() { sed -E 's/olst_[A-Z0-9]+/olst_<redacted>/g'; }
cleanup() {
  local rc=$? pid started i
  if [ "$rc" -ne 0 ] && [ -f "$DATA/engine/engine.log" ]; then
    mkdir -p "$DIAG"
    redact_token <"$DATA/engine/engine.log" >"$DIAG/engine.log" 2>/dev/null || true
    echo "console-first-use: failed (exit $rc); the engine log is kept as web/test-results/$SPEC_NAME/engine.log, host $(host_load)" >&2
  fi
  while read -r pid started; do
    if [ -n "$started" ] && [ "$(engine_proc_starttime "$pid")" = "$started" ]; then
      kill "$pid" 2>/dev/null || true
      for i in {1..20}; do
        engine_proc_gone "$pid" && break
        sleep 0.1
      done
      if ! engine_proc_gone "$pid" && [ "$(engine_proc_starttime "$pid")" = "$started" ]; then
        kill -9 "$pid" 2>/dev/null || true
        for i in {1..10}; do engine_proc_gone "$pid" && break; sleep 0.1; done
        engine_proc_gone "$pid" || echo "cleanup: engine $pid survived SIGKILL" >&2
      fi
    fi
  done < "$PIDFILE"
  rm -rf "$DATA"
}
trap cleanup EXIT
# The values this run handles (password, setup token, session and cookie values) are written
# by the spec to FIRST_USE_SECRETS_FILE, a path outside web/test-results that the workflow
# gives, never uploads and deletes at the end; the redaction step searches the artifacts for
# them. It exists from the start, so a run that never reaches the spec still has one.
if [ -n "${FIRST_USE_SECRETS_FILE:-}" ]; then (umask 077; printf '[]' >"$FIRST_USE_SECRETS_FILE"); fi
prepare_conversation_fixture
# Detection and execution see the same zero-network tool. No ambient vendor login.
mkdir -p "$DATA/tools" "$DATA/home"
cp "$ROOT/web/e2e/fixtures/conversation-driver.py" "$DATA/tools/claude"
export OLIVARES_SESSION_RUNTIME_CLAUDE_BIN="$DATA/tools/claude"
export PLAYWRIGHT_FIRST_TURN_GATE="$DATA/tools/.fixture-first-turn"
touch "$PLAYWRIGHT_FIRST_TURN_GATE" "$DATA/tools/.fixture-signed-in"
# The engine's start budget is fixed: a virgin store's first boot took 23 to 123 s on the
# loaded CI hosts (2026-11-07 to 2026-11-12; the engine's own log is silent between "directory
# writer control posture resolved" and its first audit line, and that is where the time passes), so the engine gets ENGINE_START_BUDGET_S seconds, no more, to answer /healthz (which
# answers only after the setup token is printed). An engine that exits fails at once, and
# one that is still silent at the budget fails with this message and the host's load, never
# as a Playwright timeout minutes later. The workflow step allows 10 minutes: this budget
# plus the test's own 240 s plus the browser's start.
ENGINE_START_BUDGET_S="${ENGINE_START_BUDGET_S:-240}"
boot_started=$SECONDS
echo "console-first-use: starting the engine (budget ${ENGINE_START_BUDGET_S} s), host $(host_load)" >&2
export PLAYWRIGHT_SETUP_TOKEN
boot_attempt=1
until PLAYWRIGHT_SETUP_TOKEN="$(HOME="$DATA/home" PATH="$DATA/tools:$PATH" boot_engine_at "$BIN" "$PORT" "$DATA/engine" "$PIDFILE" "$((ENGINE_START_BUDGET_S * 2))")"; do
  # Another process took one of the ports between the pick and the bind (not for E2E_PORT,
  # which a caller chose): the engine has exited, so start again on another pair.
  if [ -z "${E2E_PORT:-}" ] && [ "$boot_attempt" -lt 3 ] && grep -q 'address already in use' "$DATA/engine/engine.log" 2>/dev/null; then
    echo "console-first-use: 127.0.0.1:$PORT was taken before the engine bound it; starting again on another port" >&2
    rm -rf "$DATA/engine"
    PORT="$(pick_ports)"
    boot_attempt=$((boot_attempt + 1))
    continue
  fi
  # Alive at this point means it was silent at the budget; gone means it exited, and the
  # boot helper has printed its log.
  read -r last_pid last_started < <(tail -n 1 "$PIDFILE")
  if [ -n "${last_started:-}" ] && [ "$(engine_proc_starttime "$last_pid")" = "$last_started" ] && ! engine_proc_gone "$last_pid"; then
    echo "console-first-use: the engine did not answer within its ${ENGINE_START_BUDGET_S} s start budget (still running, silent), host $(host_load)" >&2
  else
    echo "console-first-use: the engine exited before it answered, after $((SECONDS - boot_started)) s of its ${ENGINE_START_BUDGET_S} s start budget; its log is above, host $(host_load)" >&2
  fi
  exit 1
done
echo "console-first-use: the fresh engine answered after $((SECONDS - boot_started)) s, host $(host_load)" >&2
# What the engine did while it started, so a slow start shows where the time went.
head -n 60 "$DATA/engine/engine.log" | redact_token | sed 's/^/  engine: /' >&2
export PLAYWRIGHT_BASE_URL="http://127.0.0.1:$PORT"
cd "$ROOT/web"
pnpm exec playwright test "$SPEC" --output "$DIAG" --workers=1 --retries=0
