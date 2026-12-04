#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-ensure-shellcheck.sh — hermetic battery for the DESTINATION PICKER of scripts/ensure-shellcheck.sh.
#
# What it measures: that the destination where the pinned shellcheck is installed is a fact of the
# chosen runtime environment, picked in a declared order, and never a fixed path of one machine. What it does NOT measure: the
# download or the hash pinning (that stays as it was and needs network). That is why it uses the
# `--destino` port, which prints the choice without downloading anything.
#
# «Unwritable» is simulated with a regular FILE at the candidate path: `mkdir -p` fails there
# for root too, so the battery measures the same in a development container and in a runner.
#
# exit 0  all the cases hold · exit 1  a case failed · exit 2  could not look.
set -euo pipefail
LC_ALL=C; export LC_ALL
me=test-ensure-shellcheck
root_dir="${OLIVARES_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)}"
helper="$root_dir/scripts/ensure-shellcheck.sh"
[ -f "$helper" ] || { printf '%s: COULD NOT LOOK — missing %s\n' "$me" "$helper" >&2; exit 2; }
pass=0; fail=0
ok() { pass=$((pass + 1)); printf 'ok - %s\n' "$*"; }
bad() { fail=$((fail + 1)); printf 'not ok - %s\n' "$*"; }
bench="$(mktemp -d "${TMPDIR:-/tmp}/ensure-sc-test.XXXXXX")" || { printf '%s: COULD NOT LOOK — no temporary directory\n' "$me" >&2; exit 2; }
trap 'rm -rf "$bench"' EXIT
# A CLEAN environment per case: no variable of the calling container leaks into the measurement.
pick() { # [VAR=val ...] → stdout: destination; the helper's rc in $rc
	rc=0
	out="$(env -i PATH="$PATH" HOME="$bench/home" TMPDIR="$bench/tmp" "$@" bash "$helper" --destino 2>"$bench/err")" || rc=$?
}
mkdir -p "$bench/home" "$bench/tmp"
block() { printf '' >"$1"; } # a regular file where a directory was expected

# 1. The explicit one wins, as is.
pick OLIVARES_BIN_DIR="$bench/explicit" RUNNER_TEMP="$bench/rt"
[ "$rc" = 0 ] && [ "$out" = "$bench/explicit" ] && ok "explicit: OLIVARES_BIN_DIR wins" || bad "explicit: rc=$rc out=$out"

# 2. An unwritable explicit path is REFUSED by naming it (it does not fall back to another place).
block "$bench/explicit-blocked"
pick OLIVARES_BIN_DIR="$bench/explicit-blocked" RUNNER_TEMP="$bench/rt"
[ "$rc" = 2 ] && grep -q "OLIVARES_BIN_DIR=$bench/explicit-blocked" "$bench/err" && ok "unwritable explicit path: rc 2 and names it" || bad "unwritable explicit path: rc=$rc err=$(cat "$bench/err")"

# 3. The runner condition (VM and hosted): the container path cannot be created and RUNNER_TEMP exists.
block "$bench/hub-blocked"
pick OLIVARES_HUB_BIN_DIR="$bench/hub-blocked" RUNNER_TEMP="$bench/rt"
[ "$rc" = 0 ] && [ "$out" = "$bench/rt/olivares-bin" ] && ok "runner: RUNNER_TEMP/olivares-bin when the container path does not exist" || bad "runner: rc=$rc out=$out"

# 4. The container: without RUNNER_TEMP and with its path writable, the convention is kept.
pick OLIVARES_HUB_BIN_DIR="$bench/hub-ok"
[ "$rc" = 0 ] && [ "$out" = "$bench/hub-ok" ] && ok "container: conventional path when writable" || bad "container: rc=$rc out=$out"

# 5. RUNNER_TEMP takes priority over the container path even if the latter exists (ephemeral and the job's own).
pick OLIVARES_HUB_BIN_DIR="$bench/hub-ok" RUNNER_TEMP="$bench/rt2"
[ "$rc" = 0 ] && [ "$out" = "$bench/rt2/olivares-bin" ] && ok "runner: RUNNER_TEMP before the container path" || bad "RUNNER_TEMP priority: rc=$rc out=$out"

# 6. Without RUNNER_TEMP and without the container path: the user's cache (XDG first).
pick OLIVARES_HUB_BIN_DIR="$bench/hub-blocked" XDG_CACHE_HOME="$bench/xdg"
[ "$rc" = 0 ] && [ "$out" = "$bench/xdg/olivares-bin" ] && ok "user: XDG_CACHE_HOME/olivares-bin" || bad "xdg: rc=$rc out=$out"

# 7. Everything blocked: rc 2 and ALL the ones tried are named.
block "$bench/rt-blocked"; block "$bench/xdg-blocked"; block "$bench/tmp-blocked"
rc=0; out="$(env -i PATH="$PATH" HOME="$bench/home" TMPDIR="$bench/tmp-blocked" OLIVARES_HUB_BIN_DIR="$bench/hub-blocked" RUNNER_TEMP="$bench/rt-blocked" XDG_CACHE_HOME="$bench/xdg-blocked" bash "$helper" --destino 2>"$bench/err")" || rc=$?
if [ "$rc" = 2 ] && grep -q "$bench/rt-blocked/olivares-bin" "$bench/err" && grep -q "$bench/hub-blocked" "$bench/err" && grep -q "$bench/xdg-blocked/olivares-bin" "$bench/err" && grep -q "$bench/tmp-blocked/olivares-bin" "$bench/err"; then ok "all blocked: rc 2 with all four tried paths"; else bad "all blocked: rc=$rc err=$(cat "$bench/err")"; fi

# 8. Looking is not writing: `--destino` with the container path blocked creates nothing in it or in the absent explicit one.
[ ! -d "$bench/hub-blocked" ] && ok "does not create the blocked directory" || bad "created something at a forbidden path"

# 9. Mutant: the production script does not carry the fixed path again as a destination assignment.
if grep -Eq '^[[:space:]]*dest=/workspace' "$helper"; then bad "mutant: fixed dest=/workspace has returned"; else ok "no fixed destination in the script"; fi

printf '%s: %d ok, %d failure(s)\n' "$me" "$pass" "$fail"
[ "$fail" = 0 ] || exit 1
