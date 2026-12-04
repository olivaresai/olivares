#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Visual e2e for the management views. Unlike scripts/web-e2e.sh (which boots a
# real engine for the setup→login smoke), this is HERMETIC: it builds the SPA to a
# private dir, serves it with `vite preview`, and runs the Playwright spec, which
# recovers a synthetic browser session and intercepts every /v1 call with fixtures. So it renders the four
# management views (capabilities, catalog, permissions, deploy, knowledge) in light
# AND dark with no backend, and writes a screenshot per view per theme into
# web/playwright-report/. Building to a private dir keeps it immune to other build
# outputs under core/internal/webui/dist.
#
# Usage: scripts/web-visual-e2e.sh
# Requires: pnpm and Playwright's chromium (`pnpm --dir web exec playwright install chromium`).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

# ⛔ GIT ENVIRONMENT ISOLATION, AND HERE IT IS NOT JUST HYGIENE: IT IS WHAT STOPS THIS SCRIPT
#    FROM BUILDING INSIDE ANOTHER GATE. Measured and caught live on 2026-08-26.
#
#    `lint:git-env` runs in the `pre-push` hook. It does not CALL the scripts of its class: it EXECUTES
#    them with `--olivares-git-env-probe` to see whether they isolate themselves. This script is in the class (it pairs
#    `mktemp -d` with git) and did not load the library, so the probe ran it whole — and this
#    script rebuilds the console in ITS OWN worktree (`ROOT` comes from `dirname "$0"`, and
#    `vite.config.ts` has `emptyOutDir: true`). Result: the gate emptied and rewrote
#    `core/internal/webui/dist` of the tree being pushed, and the push died at the END with
#    «A GATE MODIFIED THE WORKING TREE» after paying for the whole thing. Measured cost: 1 h 48.
#
#    And it was only NOTICED when the committed bundle of that branch was stale: if it was up to date the
#    rebuild came out byte-identical and left no trace. That is why it looked intermittent and why a
#    test on an up-to-date tree «refuted» it — a false negative.
#
#    Loading the library cuts it off at the root by the route the repo already has:
#    `check-git-env-isolation.sh:156` treats as isolated —WITHOUT EXECUTING IT— every script that loads it.
#    `scripts/web-e2e.sh` has carried it for longer and is the proof that the pattern works.
#    (Exiting early on the flag does NOT work: `:143-152` requires the poisoned run to fail AND to behave
#    DIFFERENTLY from the clean one, and two identical early exits take the member down.)
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=lib/git-env.sh
. "$_olivares_git_env" || {
  echo "ERROR: cannot source $_olivares_git_env — refusing to run git beside a mktemp sandbox" >&2
  exit 1
}
unset _olivares_git_env
WEB="$ROOT/web"
PORT="${VISUAL_E2E_PORT:-5210}"
DIST="$(mktemp -d)"

cleanup() {
  [ -n "${PID:-}" ] && kill "$PID" 2>/dev/null || true
  [ -n "${PID:-}" ] && wait "$PID" 2>/dev/null || true
  rm -rf "$DIST"
}
trap cleanup EXIT

if curl -sf --max-time 1 "http://127.0.0.1:$PORT/" >/dev/null 2>&1; then
  echo "ERROR: 127.0.0.1:$PORT already has a listener; refusing to use another server" >&2
  exit 1
fi

# The spec and its harness are TypeScript that Playwright transpiles WITHOUT type-checking, so
# a type error in e2e/management-views.spec.ts surfaced only after the build and the preview
# server had been paid for — or never, if the branch was not run. The harness project
# (web/tsconfig.e2e.json, `pnpm run typecheck:e2e`) checks every e2e*/ suite and Playwright
# config with noEmit. It runs FIRST: after the tool checks above, before anything is built or
# started. A red compiler stops the run here (set -e), with the error already on stderr.
echo "==> Type-checking the browser harness (tsc --noEmit over web/tsconfig.e2e.json)"
pnpm --dir "$WEB" run typecheck:e2e

echo "==> Building the SPA to a private dir ($DIST)"
pnpm --dir "$WEB" exec vite build --outDir "$DIST" --emptyOutDir
# A foreign listener, including one that appears during the build, cannot prove
# that this private output is being served. Probe content unique to our directory.
READY_MARKER="$DIST"
printf '%s\n' "$READY_MARKER" > "$DIST/visual-e2e-ready.txt"

echo "==> Serving the frozen build on 127.0.0.1:$PORT"
pnpm --dir "$WEB" exec vite preview --outDir "$DIST" --host 127.0.0.1 --port "$PORT" --strictPort >"$DIST/preview.log" 2>&1 &
PID=$!

READY=false
for _ in $(seq 1 40); do
  if ! kill -0 "$PID" 2>/dev/null; then break; fi
  if RESPONSE="$(curl -sf --max-time 1 "http://127.0.0.1:$PORT/visual-e2e-ready.txt" 2>/dev/null)" &&
     [ "$RESPONSE" = "$READY_MARKER" ]; then
    READY=true
    break
  fi
  sleep 0.5
done
if [ "$READY" != true ] || ! kill -0 "$PID" 2>/dev/null; then
  echo "ERROR: preview did not become ready on 127.0.0.1:$PORT; refusing to run Playwright" >&2
  cat "$DIST/preview.log" >&2
  exit 1
fi

echo "==> Running the visual spec"
PLAYWRIGHT_BASE_URL="http://127.0.0.1:$PORT" \
  pnpm --dir "$WEB" exec playwright test e2e/management-views.spec.ts "$@"

echo "==> Screenshots in web/playwright-report/"
