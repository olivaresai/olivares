#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# launch-state-captures.sh — the STATE captures that `docs/launch/` references.
#
# Sibling of `docs-captures.sh` and deliberately separate: that one captures ROUTES and this one STATES, which
# require steps and —three of them— MUTATE the seeded estate. Sharing a run would make a sent
# session or an activated kill-switch change what the route captures see.
set -euo pipefail
ROOT="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd -P)"

PORT="${PORT:-18091}"
GRPC_PORT="${GRPC_PORT:-18092}"
# ⛔ THE TRAP IS ARMED BEFORE THE FIRST TEMPORARY (the reviewer, A-02). It was AFTER in all four, and
#    a failure between the `mktemp` and the `trap` —measured with rc 7— left the four temporaries
#    alive, ownerless and with nobody to delete them. The cleanup function tolerates its
#    variables not existing yet (all are read with `${VAR:-}`), so arming it early
#    costs nothing and closes the whole window.
cleanup() {
	[ -n "${PID:-}" ] && kill "$PID" 2>/dev/null || true
	rm -rf ${EXEC_TMP:+"$EXEC_TMP"}
	rm -rf -- "${DATA:-}"
}
DATA=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap cleanup EXIT

DATA="$(mktemp -d)"
BIN="${OLIVARES_BIN:-$ROOT/bin/olivares}"


# ⛔ THIS GOES AFTER THE `trap`, and it is not aesthetic ordering (the reviewer, A-02). The scratch is created
#    here; if it were created BEFORE the cleanup is armed, any failure in the
#    intermediate setup —another `mktemp`, a `curl`— would leave it hanging ownerless. The window was
#    18 to 41 lines depending on the script. Now there is no window.
# ⛔ THE ENGINE EXTRACTS ITS PLUGINS TO `$TMPDIR` AND EXECUTES THEM (`cmd/olivares/boot.go:1423`), and in these
#    containers `/tmp` is mounted noexec, so the `fork/exec` fails with the bit set and the
#    source is rejected on reload. A directory that executes is PROBED —it is not deduced from the path—
#    and handed to the engine. If none executes it is SAID, because silence here reads as «it
#    was not needed». Detail and honest scope are in the header of the library.
# shellcheck source=/dev/null
. "$ROOT/scripts/lib/exec-tmpdir.sh"
# ⛔ IT REFUSES, IT DOES NOT WARN (the reviewer, A-01). The previous version printed the warning, emptied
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

[ -x "$BIN" ] || { echo "launch-state-captures: ⛔ COULD NOT LOOK: no binary at $BIN" >&2; exit 2; }

# ⛔ THE BINARY EMBEDS THE BUNDLE, so an old one photographs an old console — and the batch's
#    manifest would point at TODAY's commit. A capture that lies about its provenance is worse than
#    not having it: the freshness gates trust that date.
#
#    Measured on 2026-08-18: the binary was from 10:46 and the `dist` was committed at 14:21, with
#    a console fix in between. The script captured with the interface from four hours earlier and said
#    nothing. Its sibling `docs-captures.sh` does rebuild; this difference between two twin
#    scripts was not a decision, it was an omission.
#
# ⚠ IT REFUSES instead of rebuilding on its own when the binary is old: compiling Go here
#    would duplicate what `task build:go` already does and would hide a half-built tree. What it
#    cannot do is go ahead quietly.
if [ -d "$ROOT/core/internal/webui/dist" ]; then
	dist_ts="$(find "$ROOT/core/internal/webui/dist" -type f -newer "$BIN" -print -quit 2>/dev/null || true)"
	if [ -n "$dist_ts" ]; then
		echo "launch-state-captures: ⛔ COULD NOT LOOK: the binary is OLDER than the embedded bundle." >&2
		echo "  $BIN was built before $dist_ts, so it would serve a console predating the fix" >&2
		echo "  being captured — while the manifest would claim it is current." >&2
		# ⚠ `task build:go` does NOT write `bin/olivares` — it exits rc=0 and leaves the binary intact, measured.
		#    The one that produces it is `build:bin`, which compiles through `scripts/lib/build-bin.sh`.
		echo "  Rebuild:  task build:web && task build:bin" >&2
		exit 2
	fi
fi

# ⛔ THE SPEC IS TYPESCRIPT THAT PLAYWRIGHT TRANSPILES WITHOUT TYPE CHECKING: a type error in
#    `e2e/launch-states.spec.ts` only came out after seeding the engine and opening the browser, or
#    never. The harness project (`web/tsconfig.e2e.json`, `pnpm run typecheck:e2e`)
#    checks all the `e2e*/` suites and the Playwright configs with noEmit. It goes HERE: after
#    validating the executable directory, binary and bundle, and before starting anything. It refuses with 2
#    like the other controls: without a spec that compiles there is no capture to look at.
pnpm --dir "$ROOT/web" run typecheck:e2e || {
	echo "launch-state-captures: ⛔ COULD NOT LOOK: the browser harness does not compile (tsc error shown above)." >&2
	exit 2
}

echo "==> Seeded engine at 127.0.0.1:$PORT"
TMPDIR="${EXEC_TMP:-${TMPDIR:-/tmp}}" \
"$BIN" serve --insecure --seed-demo --listen "127.0.0.1:$PORT" \
  --grpc-listen "127.0.0.1:$GRPC_PORT" --data-dir "$DATA" >"$DATA/engine.log" 2>&1 &
PID=$!
for _ in $(seq 1 40); do
  curl -sf "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1 && break
  sleep 0.5
done

TOKEN="$(python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])' <<<"$(curl -sf -X POST "http://127.0.0.1:$PORT/v1/auth/login" \
  -H 'Content-Type: application/json' \
  -d '{"email":"demo@olivares.local","password":"olivares-demo-estate"}')")"
TENANT="$(printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -sf "http://127.0.0.1:$PORT/v1/auth/whoami" -H @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["grants"][0]["tenant"])')"
[ -n "$TENANT" ] || { echo "launch-state-captures: ⛔ COULD NOT LOOK: no demo tenant" >&2; cat "$DATA/engine.log" >&2; exit 2; }
echo "==> Demo tenant: $TENANT"

cd "$ROOT/web"
# ⛔ THE WORKSPACE ROOT IS PASSED, NOT GUESSED. The spec reads it from `WS_ROOT` and falls back to
#    `/workspace` when nobody gives it one — and this launcher never gave it one, so it registered
#    the container's parent directory (524 entries of other products) and then checked
#    `.github`, which does not exist there. Measured on 2026-09-18: «the browser opened without listing the
#    tree». The spec itself says which root it wants — «the repository's own tree» — and it is the
#    only one that supports its witness, so it is named here.
WS_ROOT="$ROOT" \
PLAYWRIGHT_BASE_URL="http://127.0.0.1:$PORT" DEMO_TENANT="$TENANT" \
  pnpm exec playwright test e2e/launch-states.spec.ts "$@"
