#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-taskfile-shape.sh — THREE-ANSWER gate on the shape of the Taskfile.
#
# ⛔ WHY IT EXISTS, with the measurement that motivated it (2026-08-21). `scripts/taskfile-shape.py` knows how to
#    detect CADENA, SINCMD and DUPCLAVE, and since 2026-08-20 it had **been invoked by
#    nothing**: not a Taskfile task, not a line of the hook. A detector that nobody runs is a
#    promise, not a control.
#
# ⛔ AND CALLING IT IS NOT ENOUGH, because the reporter **always exits 0**: it prints the findings on
#    stdout and ends with success, even when it prints `NOPUEDO`. That is, wired bare
#    (`python3 ... && ok`) it would have been a gate that never says no — and `NOPUEDO` exiting 0 is
#    precisely the fail-open this repository forbids. The conversion to three answers lives HERE,
#    in the gate, and the reporter is left untouched.
#
# 0 clean · 1 finding · 2 COULD NOT CHECK.
#
# The measurement that asked for it: resolving seven Taskfile conflicts in a single batch, «keeping
# both sides» produced (a) a RENAMED task that survived twice, the old one
# mangled, and (b) a duplicated `desc` that made `task` reject the whole file.
# Neither is visible by reading the hunk.
set -uo pipefail
export LC_ALL=C

ROOT="${OLIVARES_ROOT:-$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)}"
TF="${OLIVARES_TASKFILE:-$ROOT/Taskfile.yml}"
REP="$ROOT/scripts/taskfile-shape.py"

[ -r "$TF" ]  || { echo "check-taskfile-shape: COULD NOT CHECK — cannot read $TF" >&2; exit 2; }
[ -r "$REP" ] || { echo "check-taskfile-shape: COULD NOT CHECK — missing $REP" >&2; exit 2; }

# ⛔ The reporter REQUIRES the path as argv[1]. Calling it without one blows up with IndexError, and with
#    stderr silenced that reads as «zero findings»: measured, and that is why the path is explicit.
output="$(python3 "$REP" "$TF" 2>&1)"; rc=$?
if [ "$rc" -ne 0 ]; then
	echo "check-taskfile-shape: COULD NOT CHECK — reader failed (rc=$rc):" >&2
	printf '%s\n' "$output" | tail -3 >&2
	exit 2
fi
if printf '%s\n' "$output" | command grep -q '^NOPUEDO'; then
	echo "check-taskfile-shape: COULD NOT CHECK — reader cannot parse the file structure:" >&2
	printf '%s\n' "$output" | command grep '^NOPUEDO' >&2
	exit 2
fi
n="$(printf '%s' "$output" | command grep -c . || true)"
if [ "$n" -ne 0 ]; then
	echo "check-taskfile-shape: FAIL — ${n} task(s) with invalid structure:" >&2
	printf '%s\n' "$output" | sed 's/^/  /' >&2
	exit 1
fi
echo "check-taskfile-shape: CLEAN — $(command grep -cE '^  [A-Za-z0-9:_-]+:$' "$TF") task(s), none with invalid structure."
exit 0
