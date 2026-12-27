#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-console-walk.sh — prove the browser walk tells the three answers apart, against a
# DECOY console rather than the real one.
#
# WHY THIS EXISTS. console-walk.mjs is the only thing in this repository that opens a
# browser, so every claim of the form "the console works" rests on it — and on 2026-08-07
# it was measured wrong in two ways at once, both of which made it QUIETER than the truth:
#
#   1. It could not resolve playwright at all and exited 2, "could not look". An empty walk
#      reads like a clean one to anyone skimming a log.
#   2. Its finding predicate read only (pageErr | badReq | conErr). A screen whose navigation
#      TIMED OUT printed `nav=Timeout 40000ms exceeded` and was then counted as CLEAN, exit
#      code and all. A walk could report "0 with findings" over a screen that never loaded.
#
# Neither is visible to a unit test of the console, because neither is about the console.
# So this drives the real script against a purpose-built decoy server whose four screens are
# each a known answer, and asserts the walk says what the decoy is.
#
# THE DECOY IS THE POINT. Reproducing is mutating: pointing this at the live engine would
# make the test's verdict depend on the engine's current defects, and today the real console
# has two (a 404 and a 501) that would make a correct walk exit 1 forever. The decoy owns its
# own port and a throwaway output directory, touches no repository state, and needs no engine.
#
# Answers: 0 the walk classifies all four screens correctly / 1 it does not / 2 could not look.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}"
bash scripts/test-console-walk-boot.sh
# The walk refuses a run that found fewer console routes than a floor (leg 7). The decoys of
# legs 1-6 have two to seven routes on purpose, so they lower it; legs 7 and 8 set their own.
export OLIVARES_WALK_MIN_ROUTES=1

TMP="$(mktemp -d)"
cleanup() {
  local pid
  for pid in "${SRV_PID:-}" "${SRV3_PID:-}" "${SRV4_PID:-}" "${SRV5_PID:-}" "${SRV6_PID:-}" "${SRV7_PID:-}" "${SRV8_PID:-}" "${SRV9_PID:-}" "${SRV10_PID:-}"; do
    [ -z "${pid}" ] || kill "${pid}" 2>/dev/null || true
  done
  if [ -s "${TMP}/workflow-engine.pid" ]; then
    kill "$(cat "${TMP}/workflow-engine.pid")" 2>/dev/null || true
  fi
  rm -rf "${TMP}"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }

# The nightly's issue text says what the walk measures, and states no count that goes stale: «55 screens» was measured
# before the edition cut moved the Business screens out, and the walk now reads its routes from the console's own
# navigation (12 routes, 15 screens on 2026-11-15). The open issue is found by its TITLE, built from the drill's key
# alone, so rewording the description can never orphan an open issue: both halves are held here.
walk_line="$(grep -F 'open_or_update "console-walk"' .github/workflows/drills-nightly.yml || true)"
[ -n "${walk_line}" ] || fail "the nightly no longer reports a console-walk failure through open_or_update"
if grep -Eq '[0-9]+ (screens?|routes?)' <<<"${walk_line}"; then
  fail "the console-walk issue text states a count of screens or routes, which goes stale: ${walk_line}"
fi
grep -q "the console's own navigation" <<<"${walk_line}" \
  || fail "the console-walk issue text must say the walk reads the console's own navigation: ${walk_line}"
grep -qF 'local title="drills-nightly: ${key} drill failed"' .github/workflows/drills-nightly.yml \
  || fail "the issue title is no longer built from the drill's key alone: the open issue would be orphaned by a rewording"

PW_DIR="$(node --input-type=module - <<'JS'
import { createRequire } from 'node:module'
import { dirname } from 'node:path'
import { pathToFileURL } from 'node:url'
const require = createRequire(pathToFileURL(`${process.cwd()}/web/package.json`))
console.log(dirname(require.resolve('@playwright/test/package.json')))
JS
)" || fail "install the declared web dependencies before testing console-walk"

# Replay the nightly's real run block under the runner's bash -e semantics. The
# disposable engine only supplies a setup token; result 2 comes from the real
# loader in a fresh checkout without dependencies, as in the failed nightly.
mkdir -p "${TMP}/layout/scripts" "${TMP}/layout/web" "${TMP}/bin"
cp scripts/console-walk.mjs "${TMP}/layout/scripts/console-walk.mjs"
cp web/package.json "${TMP}/layout/web/package.json"
awk '
  /^      - name: console walk against a live engine / { step = 1; next }
  step && /^      - / { exit }
  step && /^        run: \|/ { body = 1; next }
  step && body { sub(/^          /, ""); print }
' .github/workflows/drills-nightly.yml > "${TMP}/workflow.sh"
grep -q 'task -x console:walk' "${TMP}/workflow.sh" \
  || fail "could not extract the nightly console walk run block"

cat > "${TMP}/bin/go" <<'SH'
#!/usr/bin/env bash
set -eu
cat > "$RUNNER_TEMP/olivares" <<'ENGINE'
#!/usr/bin/env bash
echo "$$" > "$WALK_TEST_TMP/workflow-engine.pid"
if [ "${WALK_TEST_ENGINE:-}" = dies ]; then
  echo 'Error: listener failed: listen tcp 127.0.0.1:18080: bind: address already in use'
  exit 1
fi
echo 'olst_TESTONLY'
exec sleep 30
ENGINE
chmod +x "$RUNNER_TEMP/olivares"
SH
cat > "${TMP}/bin/task" <<'SH'
#!/usr/bin/env bash
# The real web task installs the locked dependencies before compiling Vite.
# Keep that boundary in the fixture; result codes below belong to the walk.
if [ "$*" = build:web ]; then
  exec pnpm --dir web install --frozen-lockfile
fi
if [ "$WALK_TEST_RC" = 2 ]; then
  exec env -u OLIVARES_WALK_PW node "$WALK_TEST_TMP/layout/scripts/console-walk.mjs"
fi
if [ "$WALK_TEST_RC" = driver ]; then
  [ -f "$WALK_TEST_TMP/browser-install" ] || exit 72
  exec env -u OLIVARES_WALK_PW OLIVARES_WALK_CHROMIUM="$WALK_TEST_TMP/no-browser" \
    OLIVARES_WALK_OUT="$WALK_TEST_TMP/driver-out" \
    node "$WALK_TEST_TMP/layout/scripts/console-walk.mjs"
fi
exit "$WALK_TEST_RC"
SH
# Browser installation is a separate boundary. This replay must not download
# anything. The install fixture exposes the real dependency only when the
# workflow provisions the locked web graph; removing that command must fail.
# The nightly runs on a self-hosted runner without sudo (2026-10-16, the regression:
# `--with-deps` died on "sudo: a password is required"), and on a GitHub-hosted one
# that must install the system libraries, so the fixture refuses the wrong flag
# for each runner.
cat > "${TMP}/bin/pnpm" <<'SH'
#!/usr/bin/env bash
set -eu
if [ "$WALK_TEST_RC" = driver ]; then
  case "$*" in
    '--dir web install --frozen-lockfile')
      mkdir -p "$WALK_TEST_TMP/layout/web/node_modules/@playwright"
      ln -s "$WALK_TEST_PW_DIR" "$WALK_TEST_TMP/layout/web/node_modules/@playwright/test"
      ;;
    '--dir web exec playwright install chromium')
      # A GitHub-hosted runner has sudo and must install the system libraries.
      [ "$RUNNER_ENVIRONMENT" = self-hosted ] || exit 72
      touch "$WALK_TEST_TMP/browser-install"
      ;;
    '--dir web exec playwright install --with-deps chromium')
      # A self-hosted runner has no sudo: Playwright's own refusal, verbatim.
      if [ "$RUNNER_ENVIRONMENT" = self-hosted ]; then
        echo 'sudo: a password is required' >&2
        exit 1
      fi
      touch "$WALK_TEST_TMP/browser-install"
      ;;
    *) exit 72 ;;
  esac
fi
SH
printf '#!/usr/bin/env bash\nexit 0\n' > "${TMP}/bin/npx"
# A regression must never run the old process-pattern cleanup on this host.
printf '#!/usr/bin/env bash\nexit 73\n' > "${TMP}/bin/pkill"
chmod +x "${TMP}/bin/"*

for run in 2 1 0 driver driver-hosted; do
  expected="${run%-hosted}"
  runner=self-hosted
  [ "${run}" != driver-hosted ] || runner=github-hosted
  # Each run starts without the previous run's install, or a skipped install would pass.
  rm -rf "${TMP}/browser-install" "${TMP}/layout/web/node_modules"
  mkdir -p "${TMP}/workflow-${run}"
  : > "${TMP}/workflow-${run}/output"
  set +e
  PATH="${TMP}/bin:${PATH}" WALK_TEST_TMP="${TMP}" WALK_TEST_RC="${expected}" \
    WALK_TEST_PW_DIR="${PW_DIR}" RUNNER_ENVIRONMENT="${runner}" \
    RUNNER_TEMP="${TMP}/workflow-${run}" \
    GITHUB_OUTPUT="${TMP}/workflow-${run}/output" \
    bash -e "${TMP}/workflow.sh" > "${TMP}/workflow-${run}/log" 2>&1
  workflow_rc=$?
  set -e
  # Keep failed test attempts bounded too: the old unguarded pipeline leaves
  # its engine alive when bash -e exits before the reporting code.
  engine_alive=0
  if [ -s "${TMP}/workflow-engine.pid" ]; then
    engine_pid="$(cat "${TMP}/workflow-engine.pid")"
    if kill -0 "${engine_pid}" 2>/dev/null; then
      engine_alive=1
      kill "${engine_pid}" 2>/dev/null || true
    fi
    rm "${TMP}/workflow-engine.pid"
  fi
  [ "${workflow_rc}" = 0 ] \
    || { cat "${TMP}/workflow-${run}/log" >&2; fail "nightly exited ${workflow_rc} before reporting walk result ${expected} (${runner})"; }
  [ "${engine_alive}" = 0 ] || fail "nightly left its engine alive after walk result ${expected} (${runner})"
  failed=true
  [ "${expected}" != 0 ] || failed=false
  grep -qx "failed=${failed}" "${TMP}/workflow-${run}/output" \
    || fail "nightly did not classify walk result ${expected} (${runner}) as failed=${failed}"
  # A walk that could not look (2, a missing driver or browser included) says so, and its issue does not say «failed».
  blind=1
  case "${expected}" in 0 | 1) blind=0 ;; esac
  [ "$(grep -cx 'blind=true' "${TMP}/workflow-${run}/output")" = "${blind}" ] \
    || fail "nightly did not tell walk result ${expected} (${runner}) from one that could not look"
  if [ "${expected}" = 2 ]; then
    grep -q 'console-walk: cannot load playwright' "${TMP}/workflow-${run}/log" \
      || fail "the workflow's exit-2 test did not reach the real loader refusal"
  fi
  if [ "${expected}" = driver ]; then
    grep -q 'playwright loaded via web/ @playwright/test' "${TMP}/workflow-${run}/log" \
      || { cat "${TMP}/workflow-${run}/log" >&2; fail "nightly did not provision its declared web driver"; }
    grep -q 'no browser could be launched' "${TMP}/workflow-${run}/log" \
      || fail "the provisioned driver did not reach browser startup"
  fi
done
echo "OK: nightly provisions the declared driver on self-hosted and GitHub-hosted runners, reports walk results 0/1/2, and reaps its engine."

# An engine that exits before it prints a token. On 2026-10-27 the nightly waited
# 120 s on a dead engine, then `TOK="$(grep … | head -1)"` failed under bash -e and pipefail:
# the step ended with a bare exit 1 and the engine's own error never reached the log.
mkdir -p "${TMP}/workflow-dies"
: > "${TMP}/workflow-dies/output"
started="$(date +%s)"
set +e
PATH="${TMP}/bin:${PATH}" WALK_TEST_TMP="${TMP}" WALK_TEST_RC=0 WALK_TEST_ENGINE=dies \
  WALK_TEST_PW_DIR="${PW_DIR}" RUNNER_ENVIRONMENT=self-hosted \
  RUNNER_TEMP="${TMP}/workflow-dies" \
  GITHUB_OUTPUT="${TMP}/workflow-dies/output" \
  bash -e "${TMP}/workflow.sh" > "${TMP}/workflow-dies/log" 2>&1
workflow_rc=$?
set -e
waited="$(( $(date +%s) - started ))"
rm -f "${TMP}/workflow-engine.pid"
[ "${workflow_rc}" = 0 ] \
  || { cat "${TMP}/workflow-dies/log" >&2; fail "nightly exited ${workflow_rc} on an engine that died before its token, instead of reporting it"; }
grep -qx 'failed=true' "${TMP}/workflow-dies/output" \
  || fail "an engine that died before its token was not classified failed=true"
grep -q 'did not print a first-start token' "${TMP}/workflow-dies/log" \
  || { cat "${TMP}/workflow-dies/log" >&2; fail "the nightly did not say the engine printed no token"; }
grep -q 'address already in use' "${TMP}/workflow-dies/log" \
  || { cat "${TMP}/workflow-dies/log" >&2; fail "the engine's own error did not reach the nightly log"; }
[ "${waited}" -lt 30 ] \
  || fail "the nightly waited ${waited}s on an engine that had already exited"
echo "OK: an engine that dies before its token is reported with its own error, at once."

# The browser leg reuses that pnpm layout: no root playwright and no direct
# web/playwright link. Only @playwright/test is visible to the copied real loader.

# ---------------------------------------------------------------------------
# The decoy console. Four screens, four known answers.
#   /clean     nothing pending                      -> clean
#   /sse       a held-open text/event-stream        -> STREAMING, and NOT a finding
#   /stall     a held-open NON-stream response      -> a finding (this is the hole from #2)
#   /notfound  a fetch the server answers 404       -> a finding
# The distinction between /sse and /stall is the whole test: both leave a request pending
# forever, and only the content-type tells them apart.
# ---------------------------------------------------------------------------
cat > "${TMP}/decoy.mjs" <<'JS'
import { createServer } from 'node:http'
// Which screens this instance advertises. Leg 3 starts a second instance carrying ONLY the
// stall, so that a stall is the sole reason the run is not clean.
const ROUTES = (process.env.DECOY_ROUTES || 'clean,sse,stall,notfound,gated501,broken501,neighbor501').split(',')
const page = (body) => `<!doctype html><html><body>
<nav>${ROUTES.map((r) => `<a href="/${r}">${r}</a>`).join('')}</nav>
${body}</body></html>`
const srv = createServer((req, res) => {
  const u = req.url.split('?')[0]
  if (u === '/api/stream') {
    res.writeHead(200, { 'content-type': 'text/event-stream', 'cache-control': 'no-cache' })
    res.write('data: hello\n\n')
    return // held open on purpose, never ended
  }
  if (u === '/api/hang') {
    res.writeHead(200, { 'content-type': 'application/json' })
    return // held open on purpose, and NOT a stream
  }
  if (u === '/api/missing') {
    res.writeHead(404, { 'content-type': 'application/json' })
    return res.end('{"error":"nope"}')
  }
  // The two 501s, which is the distinction this decoy came to test. The gated one uses the
  // REAL prefix of a feature that declares its gate (features/reporting/api.ts checks
  // `status === 501`); the broken one uses a prefix that nobody gates.
  // The third is the one the `sol max` contrast pointed out on 2026-08-14: the SAME module as a
  // declared gate, a different ROUTE. Gating it would swallow an unexpected 501.
  if (
    u === '/v1/m/reporting/schedules' ||
    u === '/v1/m/nobody-gates-this/x' ||
    u === '/v1/m/reporting/other-thing'
  ) {
    res.writeHead(501, { 'content-type': 'application/json' })
    return res.end('{"error":"not implemented"}')
  }
  const scripts = {
    '/sse': `<script>fetch('/api/stream')</script>`,
    '/stall': `<script>fetch('/api/hang')</script>`,
    '/notfound': `<script>fetch('/api/missing')</script>`,
    '/gated501': `<script>fetch('/v1/m/reporting/schedules')</script>`,
    '/broken501': `<script>fetch('/v1/m/nobody-gates-this/x')</script>`,
    '/neighbor501': `<script>fetch('/v1/m/reporting/other-thing')</script>`,
    // Leg 9's control: the screen aborts its own request while it is still on screen.
    '/selfabort': `<script>const c = new AbortController(); fetch('/api/hang', { signal: c.signal }).catch(() => {}); setTimeout(() => c.abort(), 300)</script>`,
  }
  res.writeHead(200, { 'content-type': 'text/html' })
  res.end(page(scripts[u] ?? '<p>clean</p>'))
})
srv.listen(0, '127.0.0.1', () => console.log(srv.address().port))
JS

node "${TMP}/decoy.mjs" > "${TMP}/port" 2>"${TMP}/decoy.err" &
SRV_PID=$!
for _ in $(seq 1 50); do [ -s "${TMP}/port" ] && break; sleep 0.1; done
PORT="$(cat "${TMP}/port" 2>/dev/null || true)"
[ -n "${PORT}" ] || { cat "${TMP}/decoy.err" >&2; fail "decoy server never reported a port"; }

# ---------------------------------------------------------------------------
# Leg 1 — classification. IDLE_MS is turned down because the two pending screens are
# SUPPOSED to burn it; that is the cost per streaming screen, not a timeout budget.
# ---------------------------------------------------------------------------
set +e
OLIVARES_WALK_BASE="http://127.0.0.1:${PORT}" \
OLIVARES_WALK_OUT="${TMP}/out" \
OLIVARES_WALK_IDLE_MS=2000 \
OLIVARES_WALK_TOKEN='' \
OLIVARES_WALK_PW='' \
  node "${TMP}/layout/scripts/console-walk.mjs" > "${TMP}/walk.log" 2>&1
RC=$?
set -e

if [ "${RC}" = "2" ]; then
  echo "----- walk output -----" >&2; cat "${TMP}/walk.log" >&2
  fail "the walk could not look (exit 2). That is not a clean run and not a verdict."
fi

grep -q 'playwright loaded via web/ @playwright/test' "${TMP}/walk.log" \
  || { cat "${TMP}/walk.log" >&2; fail "the walk did not load the declared web dependency"; }

grep -q 'route/sse.*(streaming)' "${TMP}/walk.log" \
  || { cat "${TMP}/walk.log" >&2; fail "/sse was not classified STREAMING — a held-open text/event-stream is the feature working, and reporting it as a timeout is the false finding this walk already paid for once."; }

grep -q 'route/stall.*STALLED\|STALLED.*api/hang' "${TMP}/walk.log" \
  || { cat "${TMP}/walk.log" >&2; fail "/stall was not reported STALLED — a screen whose request never settles and is NOT a stream is a real defect, and the old predicate counted it as clean."; }

grep -q '404.*api/missing' "${TMP}/walk.log" \
  || { cat "${TMP}/walk.log" >&2; fail "the 404 on /notfound was not reported"; }

# ⛔ THE DISTINCTION THIS LEG CAME TO TEST: a 501 on a route the console DECLARES it gates
# is not a finding; one on a route nobody gates is. Before 2026-08-13 the two were the
# same thing, and the only «finding» of a walk over a clean `main` turned out to be correct
# behavior — 55 screens to point at reporting's commercial gate.
grep -q 'GATED 501 .*reporting/schedules' "${TMP}/walk.log" \
  || { cat "${TMP}/walk.log" >&2; fail "the gated 501 was not recognized"; }
grep -q 'route/gated501.*gated=1' "${TMP}/walk.log" \
  || { cat "${TMP}/walk.log" >&2; fail "the gated 501 screen did not count it in its own bucket"; }
# Control in the other direction, the one that keeps this from being a silencer: the 501 WITHOUT a gate
# still shows up as a failed request.
grep -qE '^ +501 GET /v1/m/nobody-gates-this/x' "${TMP}/walk.log" \
  || { cat "${TMP}/walk.log" >&2; fail "an ungated 501 must still count as a finding"; }
# ⛔ AND THE CONTROL THAT REALLY PREVENTS THE SILENCER, written in the negative over the exact
# string. Without this line, a gate that swallowed ALL the 501s passed this entire leg:
# measured on 2026-08-13 by mutating `esGateado` into `x.status === 501` — the mutant SURVIVED.
if grep -q 'GATED 501 .*nobody-gates-this' "${TMP}/walk.log"; then
  cat "${TMP}/walk.log" >&2
  fail "the ungated 501 was marked gated: the gate suppresses every 501"
fi
grep -q 'route/broken501.*gated=0' "${TMP}/walk.log" \
  || { cat "${TMP}/walk.log" >&2; fail "the ungated 501 screen must not count any gated response"; }

# ⛔ THE NEIGHBOR: the same module as a declared gate, a different ROUTE. The first version of the
# derivation gated the entire PREFIX and swallowed it; the sol max contrast found it.
if grep -q 'GATED 501 .*reporting/other-thing' "${TMP}/walk.log"; then
  cat "${TMP}/walk.log" >&2
  fail "a 501 on ANOTHER route in the same module was marked gated: the gate covers the entire prefix"
fi
grep -qE '^ +501 GET /v1/m/reporting/other-thing' "${TMP}/walk.log" \
  || { cat "${TMP}/walk.log" >&2; fail "the neighboring 501 must still count as a finding"; }

# The summary and the exit code must agree with the per-screen marks.
grep -qE 'route/sse' <(sed -n '/screen(s), .* with findings/,$p' "${TMP}/walk.log") \
  && { cat "${TMP}/walk.log" >&2; fail "/sse appears in the findings summary; a working stream must never be a finding"; }

[ "${RC}" = "1" ] \
  || { cat "${TMP}/walk.log" >&2; fail "expected exit 1 (findings present: a stall and a 404), got ${RC}"; }

# ---------------------------------------------------------------------------
# Leg 2 — "could not look" stays its own answer, and says where it looked. This is the
# regression guard for the resolution defect: the failure must never be silent.
# ---------------------------------------------------------------------------
set +e
OLIVARES_WALK_BASE="http://127.0.0.1:${PORT}" \
OLIVARES_WALK_OUT="${TMP}/out2" \
OLIVARES_WALK_PW="${TMP}/there-is-no-playwright-here.mjs" \
  node scripts/console-walk.mjs > "${TMP}/walk2.log" 2>&1
RC2=$?
set -e

[ "${RC2}" = "2" ] || { cat "${TMP}/walk2.log" >&2; fail "an unloadable playwright must exit 2 (could not look), got ${RC2}"; }
grep -q 'there-is-no-playwright-here' "${TMP}/walk2.log" \
  || { cat "${TMP}/walk2.log" >&2; fail "the failure must NAME every location it tried; that is what made the original defect unreadable"; }

# ---------------------------------------------------------------------------
# Leg 3 — A STALL ON ITS OWN MUST TURN THE RUN RED.
#
# This leg exists because leg 1 could not see the defect it was written for. Mutation,
# 2026-08-07: restoring the OLD finding predicate — (pageErr | badReq | conErr), with
# navError and stalled left out, which is the bug — left leg 1 GREEN. Its 404 forced exit 1
# on its own, and the STALLED line is printed per-screen whether or not it counts, so both
# assertions passed while the predicate was broken. The mutant survived.
#
# So here the stall is the ONLY thing wrong: no 404, no page error, nothing else. A walk that
# does not count it must exit 0, and this leg fails. That is the assertion that actually
# holds the fix down.
# ---------------------------------------------------------------------------
DECOY_ROUTES=clean,stall node "${TMP}/decoy.mjs" > "${TMP}/port3" 2>"${TMP}/decoy3.err" &
SRV3_PID=$!
for _ in $(seq 1 50); do [ -s "${TMP}/port3" ] && break; sleep 0.1; done
PORT3="$(cat "${TMP}/port3" 2>/dev/null || true)"
[ -n "${PORT3}" ] || { cat "${TMP}/decoy3.err" >&2; fail "stall-only decoy never reported a port"; }

set +e
OLIVARES_WALK_BASE="http://127.0.0.1:${PORT3}" \
OLIVARES_WALK_OUT="${TMP}/out3" \
OLIVARES_WALK_IDLE_MS=2000 \
OLIVARES_WALK_TOKEN='' \
  node scripts/console-walk.mjs > "${TMP}/walk3.log" 2>&1
RC3=$?
set -e

[ "${RC3}" = "2" ] && { cat "${TMP}/walk3.log" >&2; fail "stall-only leg could not look (exit 2)"; }
[ "${RC3}" = "1" ] \
  || { cat "${TMP}/walk3.log" >&2; fail "a stalled screen is the ONLY defect here and the walk exited ${RC3}. A screen whose request never settles must make the run non-clean on its own — otherwise the walk reports '0 with findings' over a screen that never loaded."; }
grep -q 'route/stall' <(sed -n '/screen(s), .* with findings/,$p' "${TMP}/walk3.log") \
  || { cat "${TMP}/walk3.log" >&2; fail "the stalled screen must appear in the findings summary, not only in its own line"; }

echo "OK: console-walk tells its three answers apart — stream vs stall vs 404, and 'could not look' names where it looked."

# ---------------------------------------------------------------------------
# Leg 4 — SIGN-IN WAITS FOR SETUP TO FINISH.
#
# The setup form submits with fetch and stays on the same document, so `networkidle`, already
# reached, answered at once. On the nightly of 2026-10-28 the login step then found the setup
# form's password box, clicked its submit button while setup was still creating the
# administrator (the button disabled itself), and spent 30 s on a click that could not happen:
# `login: NAV locator.click: Timeout 30000ms exceeded`. Here setup answers after 2.5 s and
# then shows a signed-in shell, so a walk that does not wait for setup reports exactly that.
# ---------------------------------------------------------------------------
cat > "${TMP}/setup-decoy.mjs" <<'JS'
import { createServer } from 'node:http'
// The leak leg adds a screen that, like /sessions, holds a stream open: only a screen that
// never reaches networkidle looks at what is still pending.
const LEAK_NAV = process.env.SETUP_DECOY_SILENT ? '<a href="/sse">sse</a>' : ''
const setup = `<!doctype html><html><body><form id="f">
<input id="token"><input id="setup-email" type="email"><input id="setup-password" type="password">
<button type="submit">Create administrator</button></form>
<script>
document.getElementById('f').addEventListener('submit', async (e) => {
  e.preventDefault()
  e.submitter.disabled = true
  await fetch('/api/setup', { method: 'POST' })
  history.pushState({}, '', '/onboarding')
  document.body.innerHTML = '<nav><a href="/clean">clean</a>${LEAK_NAV}</nav><p>signed in</p>'
  ${process.env.SETUP_DECOY_SILENT ? "fetch('/api/silent')" : ''}
})
</script></body></html>`
const srv = createServer((req, res) => {
  const u = req.url.split('?')[0]
  if (u === '/api/silent') return // never answers, as the engine did for a read its page abandoned
  if (u === '/api/stream') {
    res.writeHead(200, { 'content-type': 'text/event-stream', 'cache-control': 'no-cache' })
    res.write('data: hello\n\n')
    return
  }
  if (u === '/api/setup') {
    setTimeout(() => { res.writeHead(200, { 'content-type': 'application/json' }); res.end('{}') }, 2500)
    return
  }
  res.writeHead(200, { 'content-type': 'text/html' })
  res.end(u === '/' ? setup : `<!doctype html><html><body><nav><a href="/clean">clean</a>${LEAK_NAV}</nav><p>clean</p>${u === '/sse' ? "<script>fetch('/api/stream')</script>" : ''}</body></html>`)
})
srv.listen(0, '127.0.0.1', () => console.log(srv.address().port))
JS
node "${TMP}/setup-decoy.mjs" > "${TMP}/port4" 2>"${TMP}/decoy4.err" &
SRV4_PID=$!
for _ in $(seq 1 50); do [ -s "${TMP}/port4" ] && break; sleep 0.1; done
PORT4="$(cat "${TMP}/port4" 2>/dev/null || true)"
[ -n "${PORT4}" ] || { cat "${TMP}/decoy4.err" >&2; fail "setup decoy never reported a port"; }

set +e
OLIVARES_WALK_BASE="http://127.0.0.1:${PORT4}" \
OLIVARES_WALK_OUT="${TMP}/out4" \
OLIVARES_WALK_IDLE_MS=2000 \
OLIVARES_WALK_TOKEN='olst_TESTONLY' \
  node scripts/console-walk.mjs > "${TMP}/walk4.log" 2>&1
RC4=$?
set -e

grep -q '^\[login\]' "${TMP}/walk4.log" \
  && { cat "${TMP}/walk4.log" >&2; fail "the walk ran its login step on the setup form while setup was still creating the administrator"; }
[ "${RC4}" = "0" ] \
  || { cat "${TMP}/walk4.log" >&2; fail "a setup that takes 2.5 s must end in a clean walk, got exit ${RC4}"; }
echo "OK: the walk waits for setup to finish before it signs in."

# ---------------------------------------------------------------------------
# Leg 5 — A REQUEST THAT DIED WITH ITS PAGE IS NOT A STALL ON THE NEXT SCREEN.
#
# Playwright emits neither `requestfinished` nor `requestfailed` for a request that had no
# response headers yet when its document went away, so the walk kept it in `inflight` and a
# LATER screen reported it as STALLED. On the nightly of 2026-11-03 the setup page, which
# changes view without a new document (`networkidle` was already reached, so that step ends
# at once), had a readiness read in flight when the walk moved on; /sessions, whose own reads
# all finished in 12 ms, failed with `STALLED GET .../provider-profiles/readiness`. Here the
# setup page fires a request nobody answers and the walk leaves it: every later screen is clean.
# ---------------------------------------------------------------------------
SETUP_DECOY_SILENT=1 node "${TMP}/setup-decoy.mjs" > "${TMP}/port5" 2>"${TMP}/decoy5.err" &
SRV5_PID=$!
for _ in $(seq 1 50); do [ -s "${TMP}/port5" ] && break; sleep 0.1; done
PORT5="$(cat "${TMP}/port5" 2>/dev/null || true)"
[ -n "${PORT5}" ] || { cat "${TMP}/decoy5.err" >&2; fail "leak decoy never reported a port"; }

set +e
OLIVARES_WALK_BASE="http://127.0.0.1:${PORT5}" \
OLIVARES_WALK_OUT="${TMP}/out5" \
OLIVARES_WALK_IDLE_MS=2000 \
OLIVARES_WALK_TOKEN='olst_TESTONLY' \
  node scripts/console-walk.mjs > "${TMP}/walk5.log" 2>&1
RC5=$?
set -e

grep -q 'STALLED' "${TMP}/walk5.log" \
  && { cat "${TMP}/walk5.log" >&2; fail "a screen reported a request that died with the previous page as STALLED"; }
[ "${RC5}" = "0" ] \
  || { cat "${TMP}/walk5.log" >&2; fail "a request abandoned by its page must leave the walk clean, got exit ${RC5}"; }
echo "OK: a request that died with its page is not reported on a later screen."

# ---------------------------------------------------------------------------
# Leg 6 — A DOWNLOAD LINK IS NOT A SCREEN.
#
# The nightly of 2026-11-12 onward failed on `[route/v1/server/ca.crt] nav=page.goto:
# Download is starting` and `FAILED GET /v1/server/ca.crt :: net::ERR_ABORTED`: the walk took
# the first-run page's «download the certificate» link for a console route, navigated to it,
# and reported the browser starting a download as a failed screen. The walk must not
# navigate to a link that is marked `download` or that points under /v1/ (the API, not a
# screen); it asks the server for it and checks the status instead, so a download link that
# answers 404 is still a finding (6b) and a working one is not (6a).
# ---------------------------------------------------------------------------
cat > "${TMP}/download-decoy.mjs" <<'JS'
import { createServer } from 'node:http'
const BROKEN = !!process.env.DECOY_DL_BROKEN
const srv = createServer((req, res) => {
  const u = req.url.split('?')[0]
  if (u === '/v1/server/ca.crt') {
    res.writeHead(200, {
      'content-type': 'application/x-x509-ca-cert',
      'content-disposition': 'attachment; filename="ca.crt"',
    })
    return res.end('-----BEGIN CERTIFICATE-----\n-----END CERTIFICATE-----\n')
  }
  if (u === '/v1/server/gone.crt') {
    res.writeHead(404, { 'content-type': 'application/json' })
    return res.end('{"error":"nope"}')
  }
  res.writeHead(200, { 'content-type': 'text/html' })
  res.end(`<!doctype html><html><body><nav><a href="/clean">clean</a>
<a href="/v1/server/ca.crt" download="olivares-ca.crt">certificate</a>${
    BROKEN ? '<a href="/v1/server/gone.crt" download="gone.crt">gone</a>' : ''
  }</nav><p>clean</p></body></html>`)
})
srv.listen(0, '127.0.0.1', () => console.log(srv.address().port))
JS
for leg in 6a 6b; do
  broken=''
  [ "${leg}" = 6b ] && broken=1
  DECOY_DL_BROKEN="${broken}" node "${TMP}/download-decoy.mjs" > "${TMP}/port${leg}" 2>"${TMP}/decoy${leg}.err" &
  pid=$!
  if [ "${leg}" = 6a ]; then SRV6_PID="${pid}"; else SRV7_PID="${pid}"; fi
  for _ in $(seq 1 50); do [ -s "${TMP}/port${leg}" ] && break; sleep 0.1; done
  PORT_DL="$(cat "${TMP}/port${leg}" 2>/dev/null || true)"
  [ -n "${PORT_DL}" ] || { cat "${TMP}/decoy${leg}.err" >&2; fail "download decoy ${leg} never reported a port"; }
  set +e
  OLIVARES_WALK_BASE="http://127.0.0.1:${PORT_DL}" \
  OLIVARES_WALK_OUT="${TMP}/out${leg}" \
  OLIVARES_WALK_IDLE_MS=2000 \
  OLIVARES_WALK_TOKEN='' \
    node scripts/console-walk.mjs > "${TMP}/walk${leg}.log" 2>&1
  RC_DL=$?
  set -e
  [ "${RC_DL}" != 2 ] || { cat "${TMP}/walk${leg}.log" >&2; fail "leg ${leg} could not look (exit 2)"; }
  if grep -q 'route/v1/server/ca.crt' "${TMP}/walk${leg}.log"; then
    cat "${TMP}/walk${leg}.log" >&2
    fail "leg ${leg}: the walk navigated to the certificate download as if it were a screen"
  fi
  grep -qE '^\[download/v1/server/ca.crt\] GET 200 ' "${TMP}/walk${leg}.log" \
    || { cat "${TMP}/walk${leg}.log" >&2; fail "leg ${leg}: the walk did not report the download link's status"; }
  if [ "${leg}" = 6a ]; then
    [ "${RC_DL}" = 0 ] \
      || { cat "${TMP}/walk${leg}.log" >&2; fail "a working download link must leave the walk clean, got exit ${RC_DL}"; }
  else
    [ "${RC_DL}" = 1 ] \
      || { cat "${TMP}/walk${leg}.log" >&2; fail "a download link that answers 404 is the only defect here and the walk exited ${RC_DL}"; }
    grep -qE '^\[download/v1/server/gone.crt\] GET 404 .*REVIEW' "${TMP}/walk${leg}.log" \
      || { cat "${TMP}/walk${leg}.log" >&2; fail "the 404 download link was not marked for review"; }
    grep -q 'download/v1/server/gone.crt: 404' <(sed -n '/screen(s), .* with findings/,$p' "${TMP}/walk${leg}.log") \
      || { cat "${TMP}/walk${leg}.log" >&2; fail "the 404 download link must appear in the findings summary"; }
  fi
done
echo "OK: a download link is checked by its status and is not walked as a screen."

# ---------------------------------------------------------------------------
# Leg 7 — A WALK THAT NEVER LEFT SETUP IS NOT A WALK ("could not look", exit 2).
#
# Since 2026-11-12 the nightly's engine serves its own certificate authority, and after
# «Create administrator» the setup page stops on an address step with the certificate download,
# a «Continue» button and then «Add a person». The walk stayed on /setup, discovered the three
# links of that step instead of the console's thirteen, and was green on four screens. The
# 2026-11-11 run (the last full one) found 13 routes and 15 screens; the floor is 10.
#   7a  the step's Continue leads nowhere: still under /setup after sign-in -> exit 2
#   7b  a console with fewer routes than the floor (leg 4's decoy, default floor) -> exit 2
# ---------------------------------------------------------------------------
cat > "${TMP}/address-decoy.mjs" <<'JS'
import { createServer } from 'node:http'
// The first-run page of an engine with a local certificate authority. After «Create
// administrator» it is signed in and shows the address step (a certificate link and «Continue»);
// «Continue» shows «Add a person», which opens the console's people page. With
// ADDRESS_DECOY_STUCK the «Continue» does nothing, so the page never leaves /setup.
const STUCK = !!process.env.ADDRESS_DECOY_STUCK
const consoleNav = Array.from({ length: 12 }, (_, i) => `<a href="/screen-${i}">screen ${i}</a>`).join('')
const setup = `<!doctype html><html><body><form id="f">
<input id="token"><input id="setup-email" type="email"><input id="setup-password" type="password">
<button type="submit">Create administrator</button></form>
<script>
document.getElementById('f').addEventListener('submit', async (e) => {
  e.preventDefault()
  await fetch('/api/setup', { method: 'POST' })
  history.pushState({}, '', '/setup')
  document.body.innerHTML = '<h1>Make the address safe</h1><a href="/v1/server/ca.crt" download>Download</a>' +
    '<a href="/trust">How to install it</a><button id="c">Continue</button>'
  document.getElementById('c').addEventListener('click', () => {
    if (${STUCK}) return
    document.body.innerHTML = '<h1>Add the first person</h1><a href="/identity">Add a person</a>'
  })
})
</script></body></html>`
const srv = createServer((req, res) => {
  const u = req.url.split('?')[0]
  if (u === '/api/setup') {
    res.writeHead(200, { 'content-type': 'application/json' })
    return res.end('{}')
  }
  if (u === '/v1/server/ca.crt') {
    res.writeHead(200, { 'content-type': 'application/x-x509-ca-cert' })
    return res.end('cert')
  }
  res.writeHead(200, { 'content-type': 'text/html' })
  res.end(u === '/' ? setup : `<!doctype html><html><body><nav>${consoleNav}</nav><p>console</p></body></html>`)
})
srv.listen(0, '127.0.0.1', () => console.log(srv.address().port))
JS
ADDRESS_DECOY_STUCK=1 node "${TMP}/address-decoy.mjs" > "${TMP}/port8" 2>"${TMP}/decoy8.err" &
SRV8_PID=$!
node "${TMP}/address-decoy.mjs" > "${TMP}/port9" 2>"${TMP}/decoy9.err" &
SRV9_PID=$!
for _ in $(seq 1 50); do [ -s "${TMP}/port8" ] && [ -s "${TMP}/port9" ] && break; sleep 0.1; done
PORT8="$(cat "${TMP}/port8" 2>/dev/null || true)"
PORT9="$(cat "${TMP}/port9" 2>/dev/null || true)"
[ -n "${PORT8}" ] && [ -n "${PORT9}" ] || { cat "${TMP}/decoy8.err" "${TMP}/decoy9.err" >&2; fail "address decoys never reported a port"; }

set +e
OLIVARES_WALK_BASE="http://127.0.0.1:${PORT8}" \
OLIVARES_WALK_OUT="${TMP}/out8" \
OLIVARES_WALK_IDLE_MS=2000 \
OLIVARES_WALK_TOKEN='olst_TESTONLY' \
  node scripts/console-walk.mjs > "${TMP}/walk8.log" 2>&1
RC8=$?
set -e
[ "${RC8}" = "2" ] \
  || { cat "${TMP}/walk8.log" >&2; fail "a walk that never left /setup must exit 2 (could not look), got ${RC8}"; }
grep -q 'still under /setup' "${TMP}/walk8.log" \
  || { cat "${TMP}/walk8.log" >&2; fail "the walk that never left /setup did not say so"; }

set +e
env -u OLIVARES_WALK_MIN_ROUTES \
OLIVARES_WALK_BASE="http://127.0.0.1:${PORT4}" \
OLIVARES_WALK_OUT="${TMP}/out8b" \
OLIVARES_WALK_IDLE_MS=2000 \
OLIVARES_WALK_TOKEN='olst_TESTONLY' \
  node scripts/console-walk.mjs > "${TMP}/walk8b.log" 2>&1
RC8B=$?
set -e
[ "${RC8B}" = "2" ] \
  || { cat "${TMP}/walk8b.log" >&2; fail "a console with fewer routes than the floor must exit 2, got ${RC8B}"; }
grep -q 'fewer than' "${TMP}/walk8b.log" \
  || { cat "${TMP}/walk8b.log" >&2; fail "the walk below the route floor did not say how many it found"; }
echo "OK: a walk that never left setup, or found too few routes, exits 2 and says why."

# ---------------------------------------------------------------------------
# Leg 8 — THE WALK GOES THROUGH THE ADDRESS STEP AS A FIRST-RUN PERSON DOES.
# «Continue», then «Add a person», found by role and name as web/src/app/pages/setup.test.tsx
# finds them; then the routes come from the console's own navigation. Default floor, no override.
# ---------------------------------------------------------------------------
set +e
env -u OLIVARES_WALK_MIN_ROUTES \
OLIVARES_WALK_BASE="http://127.0.0.1:${PORT9}" \
OLIVARES_WALK_OUT="${TMP}/out9" \
OLIVARES_WALK_IDLE_MS=2000 \
OLIVARES_WALK_TOKEN='olst_TESTONLY' \
  node scripts/console-walk.mjs > "${TMP}/walk9.log" 2>&1
RC9=$?
set -e
[ "${RC9}" = "0" ] \
  || { cat "${TMP}/walk9.log" >&2; fail "a walk through the address step to a console of 12 routes must be clean, got exit ${RC9}"; }
grep -q 'route/screen-11\]' "${TMP}/walk9.log" \
  || { cat "${TMP}/walk9.log" >&2; fail "the walk did not reach the console's own navigation after the address step"; }
if grep -q 'route/trust\|route/v1/server' "${TMP}/walk9.log"; then
  cat "${TMP}/walk9.log" >&2
  fail "the walk took the address step's own links for console routes"
fi
echo "OK: the walk presses Continue through the address step and walks the console behind it."

# ---------------------------------------------------------------------------
# Leg 9 — A STREAM THE PREVIOUS SCREEN HELD OPEN IS NOT A FAILURE OF THE NEXT ONE.
#
# /sessions holds /v1/m/sessions/stream open for as long as it is shown; the walk's next
# navigation ends that document, and the browser reports the stream «net::ERR_ABORTED» after
# the next screen has started counting. The nightlies of 2026-11-24 to 26 reported
# `route/workspace: FAILED /v1/m/sessions/stream` for exactly that: /workspace opens no stream.
#   9a  /sse, then /clean                    -> exit 0, nothing FAILED on route/clean
#   9b  /selfabort aborts its own request    -> exit 1: an abort on its own screen stays a finding
# ---------------------------------------------------------------------------
DECOY_ROUTES=sse,clean,selfabort node "${TMP}/decoy.mjs" > "${TMP}/port10" 2>"${TMP}/decoy10.err" &
SRV10_PID=$!
for _ in $(seq 1 50); do [ -s "${TMP}/port10" ] && break; sleep 0.1; done
PORT10="$(cat "${TMP}/port10" 2>/dev/null || true)"
[ -n "${PORT10}" ] || { cat "${TMP}/decoy10.err" >&2; fail "leg 9 decoy never reported a port"; }

set +e
OLIVARES_WALK_BASE="http://127.0.0.1:${PORT10}" \
OLIVARES_WALK_OUT="${TMP}/out10" \
OLIVARES_WALK_IDLE_MS=2000 \
OLIVARES_WALK_TOKEN='' \
  node scripts/console-walk.mjs > "${TMP}/walk10.log" 2>&1
RC10=$?
set -e
grep -q 'route/sse.*(streaming)' "${TMP}/walk10.log" \
  || { cat "${TMP}/walk10.log" >&2; fail "leg 9: /sse was not walked as a streaming screen"; }
grep -q '^\[route/clean\].*badReq=0' "${TMP}/walk10.log" \
  || { cat "${TMP}/walk10.log" >&2; fail "leg 9a: the stream /sse held open was reported as a failure of the next screen, /clean"; }
grep -q '^\[route/selfabort\].*badReq=1' "${TMP}/walk10.log" \
  || { cat "${TMP}/walk10.log" >&2; fail "leg 9b: a request a screen aborts while it is shown must stay that screen's finding"; }
[ "${RC10}" = "1" ] \
  || { cat "${TMP}/walk10.log" >&2; fail "leg 9b: the self-aborting screen is the only defect and the walk exited ${RC10}, want 1"; }
echo "OK: a stream the previous screen held open is not the next screen's failure; a screen's own abort still is."
