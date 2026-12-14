#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# End-to-end smoke for the embedded web UI. Builds the web bundle into the Go embed
# dir, compiles the olivares binary, boots it on localhost in --insecure mode
# with a fresh data dir, captures the one-time setup token, and runs the Playwright
# specs against the REAL embedded artifact.
#
# WHY THIS RUNS MORE THAN ONE ENGINE (2026-08-05). Until today it booted ONE engine
# and handed every spec to it. But the setup token is SINGLE-USE by design, so the
# first spec that walks /setup consumes it and every later first-boot spec finds a
# configured engine, no #token field, and dies on a 30 s locator timeout. Measured on
# this repo: agentops (first alphabetically) did the setup, and onboarding-first-hour
# and smoke both failed with `waiting for locator('#token')`. Neither was a real
# defect and neither had ever been seen, because the battery had never run here.
#
# So first-boot specs now get a VIRGIN ENGINE EACH, and the rest share one. Which
# specs those are is DERIVED, never listed: a spec that fills `#token` is doing a
# first boot. A hard-coded list would drift the first time somebody adds a spec.
#
# Usage: scripts/web-e2e.sh [extra playwright args]
#   Extra args are forwarded to the SHARED run only — passing a filter that selects a
#   first-boot spec is handled by matching it there too, so `scripts/web-e2e.sh
#   e2e/smoke.spec.ts` still does the right thing.
# Requires: go, pnpm, and Playwright's chromium (`pnpm --dir web exec playwright install chromium`).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
PORT="${E2E_PORT:-8456}"
BIN="$ROOT/bin/olivares"
WORK="$(mktemp -d)"

# The pids live in a FILE, not in PIDS, because every boot happens inside a command
# substitution and an array append there dies with the subshell. Measured 2026-08-08: this
# trap had never killed anything, and the engines it leaked went on to squat the ports for
# more than a day. See scripts/lib/engine-boot.sh for the full account.
# Sourced HERE, before cleanup() is defined and before the trap is armed, and the order is
# load-bearing: cleanup calls engine_proc_starttime, so a failure between `trap` and the
# old source position would have run a cleanup whose helpers did not exist yet. That is a
# trap that reports success at doing nothing, which is the class this whole file removes.
# shellcheck source=lib/engine-boot.sh
. "$ROOT/scripts/lib/engine-boot.sh"

# THIS SCRIPT BUILDS THROWAWAY DIRECTORIES AND NOW RUNS GIT, SO IT SANITISES FIRST.
#
# git exports GIT_DIR to every hook invoked from a LINKED WORKTREE, and GIT_DIR OUTRANKS `-C`.
# A script that pairs `mktemp -d` with a git call can therefore drive the LIVE repository
# instead of its sandbox — measured on 2026-08-06, when it left the branch of a pull request pointing
# at a fixture commit and stamped core.bare=true on the shared config.
#
# It became a member of that class in this repository's own history rather than by design:
# restoring `build_olivares_bin` here (the fix a merge had reverted) is what introduced the
# git call, and lint:git-env went red on main for every contributor. Sourcing IS the unset — the
# helper clears the inherited environment in the caller's shell, which is exactly what a
# script with its own working tree wants.
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=lib/git-env.sh
. "$_olivares_git_env" || {
  echo "ERROR: cannot source $_olivares_git_env — refusing to run git beside a mktemp sandbox" >&2
  exit 1
}

# The engine binary is built ONE way outside a release: see scripts/lib/build-bin.sh.
# Writing the flags out longhand here is what let five scripts drift from build:bin — and
# RESTORING it is not decoration: the union of two earlier changes was resolved with
# `git checkout --theirs`, which takes the WHOLE file and silently dropped this line and its
# call below. The first of them had already fixed this script; the merge un-fixed it.
. "$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/build-bin.sh"

PIDFILE="$WORK/engine.pids"
: >"$PIDFILE"

# EACH LINE IS `<pid> <starttime>`, NOT A BARE PID. Written by boot_engine_at; read here.
# The identity is what makes this trap safe on a host three containers share — see
# engine_proc_starttime in the library for the demonstration that a bare pid killed an
# innocent `sleep 300`.
cleanup() {
  # Kill BEFORE rm -rf: the old order removed the data directories out from under engines
  # that went on running, which is exactly the state found on this box.
  if [ -s "$PIDFILE" ]; then
    local p want now i
    while read -r p want; do
      [ -n "${p:-}" ] || continue
      now="$(engine_proc_starttime "$p")"
      # THREE ANSWERS, NOT TWO. The pid is GONE, it is PROVABLY ours, or we cannot tell —
      # and the third must never fall through to the second.
      if [ -z "$now" ]; then continue; fi          # gone: nothing to signal
      if [ -z "$want" ]; then
        # No identity was recorded at launch, so ownership cannot be established NOW
        # either: signalling would be the bare-pid behaviour this block exists to remove.
        # Refuse, and SAY it — silence here leaks an engine, which is the defect that
        # produced a squatter alive for a day and five hours.
        echo "cleanup: pid $p has NO recorded identity — refusing to signal it." >&2
        echo "         If an engine is still holding a port, it is this one; kill it BY PID." >&2
        continue
      fi
      if [ "$now" != "$want" ]; then
        echo "cleanup: pid $p was recycled (started $now, ours started $want) — NOT signalling it" >&2
        continue
      fi
      kill "$p" 2>/dev/null || true
    done <"$PIDFILE"
    while read -r p want; do
      [ -n "${p:-}" ] || continue
      for i in 1 2 3 4 5 6 7 8 9 10; do
        engine_proc_gone "$p" && break
        sleep 0.2
      done
      if ! engine_proc_gone "$p"; then
        now="$(engine_proc_starttime "$p")"
        # Same three answers: an unidentified pid never reaches SIGKILL.
        if [ -n "$want" ] && [ "$now" = "$want" ]; then
          kill -9 "$p" 2>/dev/null || true
          for i in 1 2 3 4 5; do engine_proc_gone "$p" && break; sleep 0.2; done
          # Say it. Deleting the data directory under a live engine is the state this
          # block exists to prevent, and a quiet failure to kill walks straight back in.
          engine_proc_gone "$p" || echo "cleanup: engine pid $p SURVIVED SIGKILL — $WORK is being removed under it" >&2
        fi
      fi
    done <"$PIDFILE"
  fi
  rm -rf "$WORK"
}
trap cleanup EXIT

echo "==> Building web bundle + olivares binary"
pnpm --dir "$ROOT/web" install --frozen-lockfile >/dev/null 2>&1 || true
pnpm --dir "$ROOT/web" run build
build_olivares_bin "$BIN"

# boot_engine <port> <data-dir> — starts an engine, PROVES it is ours, prints its one-time
# setup token on stdout. Registers the PID for cleanup. Fails loudly: a boot we could not
# confirm is never reported as a boot that worked.
#
# The body moved to scripts/lib/engine-boot.sh so its FAILURE paths can be exercised without
# pnpm, a web bundle and a Go build — inline, the only way it ever ran was the slow way, and
# the ways it broke never ran at all. scripts/test-web-e2e-boot.sh sources the same file.
# Prove the squatter probe works in THIS bash before trusting a single negative from it.
# Built without /dev/tcp, the pre-flight would call every port free and wave through the
# exact leaked engine it exists to stop.
# `|| probe_rc=$?` and NOT a bare call: this script runs under `set -e` (line 28), so a bare
# `engine_probe_usable` that returns non-zero kills the shell BEFORE the case below and the two
# diagnostics never reach the operator. The refusal survived either way — errexit exits 1 — but
# the whole point of this block is to say WHICH of the two "could not look" cases happened, and
# a message that cannot be printed is not a message. Reproduced: `set -e; f(){ return 2; }; f;
# case "$?" ...` prints nothing at all.
probe_rc=0
engine_probe_usable || probe_rc=$?
case "$probe_rc" in
0) ;;
2)
  echo "ERROR: cannot build the control listener (no python3), so the port pre-flight is" >&2
  echo "       UNVERIFIED. That is 'could not look', and it is not a licence to boot anyway." >&2
  exit 1
  ;;
*)
  echo "ERROR: this bash cannot connect through /dev/tcp, so the port pre-flight cannot" >&2
  echo "       detect a squatter. Refusing rather than reporting every port free." >&2
  exit 1
  ;;
esac

boot_engine() {
  boot_engine_at "$BIN" "$1" "$2" "$PIDFILE"
}

# ⛔ SPECS THAT BELONG TO ANOTHER RUNNER. They are not excluded on a whim: they used to run here and
# were skipped wholesale for lack of `DEMO_TENANT`, which this script does not seed. Measured on
# 2026-08-19: «7 passed, 124 skipped» with rc=0 — a green over 5 % of what the count
# suggests, with the other 95 % skipped because it belongs to another flow, not because it is covered.
#
# The number was not false; it was UNREADABLE, which in a verdict is just as bad.
#
# And the list must NOT rot silently: if one of these stops existing, this script STOPS. An
# exclusion that names a nonexistent file excludes nothing and nobody notices.
OTHER_RUNNERS=(
  "e2e/console-first-use.spec.ts" # scripts/console-first-use.sh — fresh engine and tool double
  "e2e/console-func-l4.spec.ts" # scripts/web-e2e-demo.sh — demo estate + live functional batch
  "e2e/demo-graph.spec.ts"      # scripts/web-e2e-demo.sh — graph and drift on the demo estate
  "e2e/docs-captures.spec.ts"   # scripts/docs-captures.sh — seeds the estate and captures
  "e2e/launch-states.spec.ts"   # scripts/launch-state-captures.sh — MUTATES the estate, goes last
  "e2e/console-keyboard-actions.spec.ts" # scripts/web-e2e-demo.sh — keyboard actions on the demo estate
)
for _o in "${OTHER_RUNNERS[@]}"; do
  [ -f "$ROOT/web/$_o" ] || { echo "web-e2e: COULD NOT LOOK: the exclusion names $_o, which does not exist" >&2; exit 2; }
done

# Derive the first-boot specs: the ones that fill the setup form's #token field.
FIRSTBOOT=()
while IFS= read -r spec; do
  [ -z "${E2E_FIRSTBOOT_SPEC:-}" ] || [ "$spec" = "$E2E_FIRSTBOOT_SPEC" ] || continue
  for other in "${OTHER_RUNNERS[@]}"; do [ "$spec" = "$other" ] && continue 2; done
  FIRSTBOOT+=("$spec")
done < <(cd "$ROOT/web" && grep -lE "locator\('#token'\)" e2e/*.spec.ts 2>/dev/null | sort)

if [ "${#FIRSTBOOT[@]}" -eq 0 ]; then
  echo "ERROR: no first-boot spec found (none fills #token). The derivation above is" >&2
  echo "       stale, or e2e/ moved — refusing to run a battery whose shape I cannot see." >&2
  exit 1
fi

# Everything else shares one engine, as before.
SHARED=()
while IFS= read -r spec; do
  keep=1
  for fb in "${FIRSTBOOT[@]}"; do [ "$spec" = "$fb" ] && keep=0; done
  for ot in "${OTHER_RUNNERS[@]}"; do [ "$spec" = "$ot" ] && keep=0; done
  [ "$keep" -eq 1 ] && SHARED+=("$spec")
done < <(cd "$ROOT/web" && ls e2e/*.spec.ts | sort)
echo "==> ${#OTHER_RUNNERS[@]} spec(s) excluded because they have their own runner: ${OTHER_RUNNERS[*]}"

echo "==> ${#FIRSTBOOT[@]} first-boot spec(s), each on its own virgin engine; ${#SHARED[@]} shared"
cd "$ROOT/web"
rc=0
next_port="$PORT"

# A first-boot spec that signs a person's own account in through the vendor's login asks for
# the vendor stand-in with the line «e2e-engine: vendor-login-standin»: its engine runs
# web/e2e/fixtures/vendor-login-standin.sh in Claude Code's place, the one seam, and everything
# else stays the engine's own.
STANDIN="$ROOT/web/e2e/fixtures/vendor-login-standin.sh"
for spec in "${FIRSTBOOT[@]}"; do
  echo "==> [$spec] booting a virgin engine on 127.0.0.1:$next_port"
  if grep -q 'e2e-engine: vendor-login-standin' "$spec"; then
    [ -x "$STANDIN" ] || { echo "web-e2e: COULD NOT LOOK: $spec asks for the vendor stand-in and $STANDIN is not executable" >&2; exit 2; }
    token="$(OLIVARES_SESSION_RUNTIME_CLAUDE_BIN="$STANDIN" boot_engine "$next_port" "$WORK/$(basename "$spec" .spec.ts)")"
  else
    token="$(boot_engine "$next_port" "$WORK/$(basename "$spec" .spec.ts)")"
  fi
  PLAYWRIGHT_BASE_URL="http://127.0.0.1:$next_port" PLAYWRIGHT_SETUP_TOKEN="$token" \
    pnpm exec playwright test "$spec" || rc=1
  next_port="$((next_port + 2))"
done

# A targeted first-boot check has no shared-engine journeys.
[ -z "${E2E_FIRSTBOOT_SPEC:-}" ] || exit "$rc"

# Deploy's journey has a second half that needs a runtime executor, so its spec gets one more
# virgin engine, started with a test executor: a Docker backend whose socket does not exist.
# That wires the executor without reaching any infrastructure; the spec never plans or applies.
DEPLOY_SPEC="e2e/deploy-executor.spec.ts"
[ -f "$DEPLOY_SPEC" ] || { echo "web-e2e: CANNOT LOOK: $DEPLOY_SPEC is gone; update this run" >&2; exit 2; }
printf '%s\n' '{"docker":{"socket_path":"/nonexistent/olivares-e2e-docker.sock"}}' >"$WORK/test-executor.json"
echo "==> [$DEPLOY_SPEC] booting a virgin engine with a test executor on 127.0.0.1:$next_port"
token="$(OLIVARES_DEPLOY_EXECUTOR_CONFIG="$WORK/test-executor.json" \
  boot_engine "$next_port" "$WORK/deploy-executor-configured")"
PLAYWRIGHT_BASE_URL="http://127.0.0.1:$next_port" PLAYWRIGHT_SETUP_TOKEN="$token" \
  PLAYWRIGHT_DEPLOY_EXECUTOR=configured pnpm exec playwright test "$DEPLOY_SPEC" || rc=1
next_port="$((next_port + 2))"

if [ "${#SHARED[@]}" -gt 0 ]; then
  echo "==> [shared] booting the engine for the remaining specs on 127.0.0.1:$next_port"
  token="$(boot_engine "$next_port" "$WORK/shared")"
  PLAYWRIGHT_BASE_URL="http://127.0.0.1:$next_port" PLAYWRIGHT_SETUP_TOKEN="$token" \
    pnpm exec playwright test "${SHARED[@]}" "$@" || rc=1
fi

exit "$rc"
