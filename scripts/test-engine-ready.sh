#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-engine-ready.sh — the live browser runners wait for their engine with a readiness wait
# (scripts/lib/engine-ready.sh), never a fixed deadline. A fake engine (a few lines of Python on
# loopback) answers /healthz late, never, or exits; no build, no real engine, a few seconds.
set -uo pipefail
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
fail=0
pass() { echo "PASS: $*"; }
bad() { echo "FAIL: $*"; fail=1; }

[ -r "$ROOT/scripts/lib/engine-ready.sh" ] || { echo "FAIL: scripts/lib/engine-ready.sh is missing"; exit 1; }
# shellcheck source=lib/engine-ready.sh
. "$ROOT/scripts/lib/engine-ready.sh"

T="$(mktemp -d)"
trap 'kill $(jobs -p) 2>/dev/null; rm -rf "$T"' EXIT

free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()'; }

# fake_engine DELAY EXIT PORT — sleeps DELAY seconds, then answers /healthz 200 on PORT for ever;
# with EXIT set it exits with that status after DELAY instead; DELAY «never» listens on nothing.
# It runs as a child of this shell (FAKE_PID), as the runner's engine is of the runner, so the wait
# can read its exit status: never call it inside $(...).
fake_engine() {
  python3 - "$1" "$2" "$3" <<'PY' >"$T/engine.log" 2>&1 &
import http.server, sys, time
delay, code, port = sys.argv[1], sys.argv[2], int(sys.argv[3])
print("fake engine starting", flush=True)
if delay == "never":
    time.sleep(3600)
time.sleep(float(delay))
if code:
    print("fake engine giving up", flush=True)
    sys.exit(int(code))
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200 if self.path == "/healthz" else 404); self.end_headers()
    def log_message(self, *a): pass
http.server.HTTPServer(("127.0.0.1", port), H).serve_forever()
PY
  FAKE_PID=$!
}

# ready PID PORT — runs the wait in this shell; its output in $out, its status in $rc.
ready() { wait_engine_ready "$1" "http://127.0.0.1:$2/healthz" "$T/engine.log" >"$T/out" 2>&1; rc=$?; out=$(cat "$T/out"); }

# The default bound is the measured one, not the old 20 s.
[ "$(ENGINE_READY_BOUND_S= bash -c ". '$ROOT/scripts/lib/engine-ready.sh'; echo \$ENGINE_READY_BOUND_S")" = 180 ] &&
  pass "the default bound is 180 s" || bad "the default bound is not 180 s"

# An engine that needs longer than the old fixed window answers within the bound: ready.
port=$(free_port); fake_engine 3 "" "$port"; ENGINE_READY_BOUND_S=20 ready "$FAKE_PID" "$port"
if [ $rc -eq 0 ] && [[ $out == *"answered http://127.0.0.1:$port/healthz after"* ]]; then pass "a slow engine is waited for: $out"; else bad "a slow engine was not waited for: rc $rc: $out"; fi
kill "$FAKE_PID" 2>/dev/null

# An engine that exits is reported at once, with its status and its log, not after the bound.
port=$(free_port); fake_engine 1 7 "$port"; start=$SECONDS; ENGINE_READY_BOUND_S=60 ready "$FAKE_PID" "$port"
if [ $rc -ne 0 ] && ((SECONDS - start < 20)) && [[ $out == *"exited with status 7"* ]] && [[ $out == *"fake engine giving up"* ]]; then
  pass "an engine that exits is reported at once with its status and log"
else bad "an exited engine: rc $rc after $((SECONDS - start)) s: $out"; fi

# An engine that runs but never answers stops at the bound, saying where, how long and that it still runs.
port=$(free_port); fake_engine never "" "$port"; ENGINE_READY_BOUND_S=2 ready "$FAKE_PID" "$port"
if [ $rc -ne 0 ] && [[ $out == *"still running"* ]] && [[ $out == *"127.0.0.1:$port/healthz within 2 s"* ]] && [[ $out == *"fake engine starting"* ]]; then
  pass "a silent engine stops at the bound and is named"
else bad "a silent engine: rc $rc: $out"; fi
kill "$FAKE_PID" 2>/dev/null

# The runner uses the wait, and no fixed health loop is left in it.
demo="$ROOT/scripts/web-e2e-demo.sh"
grep -q 'wait_engine_ready "\$PID" "http://127.0.0.1:\$PORT/healthz"' "$demo" &&
  pass "web-e2e-demo.sh waits with wait_engine_ready" || bad "web-e2e-demo.sh does not use wait_engine_ready"
grep -q 'engine did not become healthy' "$demo" && bad "web-e2e-demo.sh keeps its fixed health loop" ||
  pass "web-e2e-demo.sh keeps no fixed health loop"

# A failed run leaves its engine's log where the workflow uploads it, without the first-boot token. The engine here
# says why it stops and dies, so no browser is needed; the run is in a tree of links, so nothing lands in this checkout.
# shellcheck source=lib/exec-workdir.sh
. "$ROOT/scripts/lib/exec-workdir.sh"
X="$(olivares_pick_exec_workdir engine-ready-tests)" || { echo "FAIL: no scratch directory can execute a file"; exit 1; }
trap 'kill $(jobs -p) 2>/dev/null; rm -rf "$T" "$X"' EXIT
mkdir -p "$X/tree/web"
ln -s "$ROOT/scripts" "$ROOT/core" "$X/tree/"
ln -s "$ROOT/web/e2e" "$X/tree/web/e2e"
cat >"$X/engine" <<'EOF'
#!/usr/bin/env bash
printf '=== FIRST-BOOT SETUP ===\n  Token: olst_TESTTOKEN42\nthe store is on fire\n'
exit 7
EOF
chmod +x "$X/engine"
out="$(env -u OLIVARES_LOOPBACK_NETNS OLIVARES_BIN="$X/engine" E2E_PORT="$(free_port)" bash "$X/tree/scripts/web-e2e-demo.sh" 2>&1)"; rc=$?
kept="$X/tree/web/test-results/demo-engine.log"
if [ $rc -eq 1 ] && grep -q 'the store is on fire' "$kept" 2>/dev/null && ! grep -q TESTTOKEN42 "$kept"; then
  pass "a failed run of web-e2e-demo.sh keeps its engine's log, without the first-boot token"
else bad "a failed run of web-e2e-demo.sh: rc $rc, kept: $(cat "$kept" 2>&1): $(tail -n 3 <<<"$out")"; fi

# The proofs of one job share web/test-results, and Playwright empties its output folder when it starts: a proof that
# comes after another one names a folder of its own, or the trace of the failed one before it is gone.
flow="$ROOT/.github/workflows/console-first-use.yml"
[ "$(grep -c 'bash scripts/e2e-session-conversation.sh' "$flow")" = "$(grep -c 'bash scripts/e2e-session-conversation.sh --output ' "$flow")" ] &&
  pass "each later proof of console-proofs has an output folder of its own" || bad "a later proof of console-proofs empties web/test-results"

exit $fail
