#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md
#
# Battery for check-web-bundle-freshness.sh, on a lab clone. It does not touch the real clone.
#
# ⛔ WHY IT IS BORN. This subject READS `OLIVARES_PUSH_REFS_FILE` —which the hook EXPORTS— to know WHICH
# RANGE of commits to look at, and until today it had no battery. Taking a census of `scripts/check-*.sh` by «does it read any
# of the hook's seven variables?» came out with six subjects: four with a battery, and this one and
# `check-unpublished-work.sh` with none.
#
# The use is deliberate and correct; what was missing was anything that pinned the DIFFERENTIAL. And that
# differential is the whole point: the variable decides the range, that is, it decides WHAT the gate looks at.
# Without a case that demands that the two passes differ, a regression that stopped reading the file
# would pass in green — the gate would keep answering, but over another range.
set -uo pipefail
export LC_ALL=C
# The battery cannot inherit the variable that redirects its subject (a repository gate).
unset OLIVARES_PUSH_REFS_FILE

# ⛔ GIT ENVIRONMENT ISOLATION. This battery sets up clones with `mktemp -d` and runs `git` inside: with
# the GIT_* variables of the environment inherited, those `git` calls can resolve against ANOTHER repository without saying so —
# and here that would mean measuring the real clone believing it measured the lab. It is demanded by
# `lint:git-env` for every leg that pairs `mktemp -d` with git, and the demand is correct.
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env

ROOT="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
SUT="$ROOT/scripts/check-web-bundle-freshness.sh"
BASE="$(mktemp -d "${TMPDIR:-/tmp}/wbf.XXXXXX")" || exit 2
trap 'rm -rf "$BASE"' EXIT INT TERM

pasados=0; fallados=0
check() { # label expected got
	if [ "$2" = "$3" ]; then
		printf '  ok   %-56s %s\n' "$1" "$3"; pasados=$((pasados + 1))
	else
		printf '  FAIL %-56s expected=%s got=%s\n' "$1" "$2" "$3"; fallados=$((fallados + 1))
	fi
}
g() { git -c user.email=b@b -c user.name=b -c commit.gpgsign=false "$@"; }

# A clone with `web/` and the `dist` embedded, and a real `origin/main` for the common base.
CLONE_DIR="$BASE/clone"; REMOTE_REPO="$BASE/remote.git"
git init -q --bare "$REMOTE_REPO"
git init -q -b main "$CLONE_DIR"
mkdir -p "$CLONE_DIR/web/src" "$CLONE_DIR/core/internal/webui/dist" "$CLONE_DIR/scripts"
printf 'export const a = 1;\n' >"$CLONE_DIR/web/src/a.ts"
printf 'bundle viejo\n' >"$CLONE_DIR/core/internal/webui/dist/app.js"
g -C "$CLONE_DIR" add -A >/dev/null; g -C "$CLONE_DIR" commit -q -m base
g -C "$CLONE_DIR" remote add origin "$REMOTE_REPO"; g -C "$CLONE_DIR" push -q origin main 2>/dev/null
g -C "$CLONE_DIR" fetch -q origin 2>/dev/null
BASE_SHA="$(git -C "$CLONE_DIR" rev-parse HEAD)"
# A source-only push needs no generated commit; CI builds it once.
printf 'export const a = 2;\n' >"$CLONE_DIR/web/src/a.ts"
g -C "$CLONE_DIR" add -A >/dev/null; g -C "$CLONE_DIR" commit -q -m "move source without rebuilding"
rc=$(env OLIVARES_CLONE="$CLONE_DIR" bash "$SUT" >"$BASE/out" 2>&1; echo $?)
check "source-only push needs no generated commit" 0 "$rc"
printf 'generated edit\n' >"$CLONE_DIR/core/internal/webui/dist/app.js"
g -C "$CLONE_DIR" add -A >/dev/null; g -C "$CLONE_DIR" commit -q -m "generated output"
TIP="$(git -C "$CLONE_DIR" rev-parse HEAD)"

run_gate() { # run_gate [VAR=val ...] -> rc; output in $BASE/out
	env OLIVARES_CLONE="$CLONE_DIR" "$@" bash "$SUT" >"$BASE/out" 2>&1
	echo $?
}

# ─────────── (1) WITHOUT the variable: the range is base..HEAD and the bundle falls behind ─────────
rc=$(run_gate)
check "(1) without the hook environment, refuses generated output" 1 "$rc"

# ─── (2) WITH the variable declaring an EMPTY range (the tip is already on the declared remote) ────
REFS="$BASE/refs.txt"
printf 'refs/heads/main %s refs/heads/main %s\n' "$TIP" "$TIP" >"$REFS"
rc_g=$(run_gate OLIVARES_PUSH_REFS_FILE="$REFS")
check "(2) a declared empty range has nothing to inspect" 0 "$rc_g"

# ⛔ THE DIFFERENTIAL, mandatory case: the variable decides WHICH RANGE the gate looks at, so the two
# passes have to give different results. If they gave the same, the read would be doing nothing and a
# regression that removed it would pass in green — the gate would keep answering, but over another range.
check "(D) the clean/hook difference EXISTS" "1/0" "$rc/$rc_g"

# ─────────────────── (3) the variable set and the file UNREADABLE: 2, never guess ───────────────
rc=$(run_gate OLIVARES_PUSH_REFS_FILE="$BASE/no-existe.txt")
check "(3) unreadable refs file -> 2" 2 "$rc"
grep -q 'COULD NOT CHECK' "$BASE/out" && d=si || d=no
check "(3) and reports that inspection was impossible" si "$d"

# ─────────────────────────────────── the reader's mutant ───────────────────────────────────────
# ⛔ The mutant needs its `lib/` NEXT TO IT: the subject loads `lib/git-env.sh` relative to ITS path, and
# a loose copy dies at that FATAL. That red would be because of the location, not because of what was removed from it —
# a mutant that dies of another cause proves nothing.
mkdir -p "$BASE/lib"
cp "$ROOT/scripts/lib/git-env.sh" "$BASE/lib/" 2>/dev/null
MUT="$BASE/mut.sh"
python3 - "$SUT" "$MUT" <<'MUTPY'
import sys
s = open(sys.argv[1], encoding="utf-8").read()
v = 'if [ -n "${OLIVARES_PUSH_REFS_FILE:-}" ]; then'
if v not in s:
    sys.exit(3)
open(sys.argv[2], "w", encoding="utf-8").write(s.replace(v, 'if false; then', 1))
MUTPY
[ -s "$MUT" ] || { echo "  FAIL MUTANT NOT WRITTEN"; fallados=$((fallados + 1)); }
cmp -s "$SUT" "$MUT" && d=NO-DIFIERE || d=ok
check "(M) the mutant ACTUALLY differs" ok "$d"
rcm=$(env OLIVARES_CLONE="$CLONE_DIR" OLIVARES_PUSH_REFS_FILE="$REFS" bash "$MUT" >"$BASE/out.mut" 2>&1; echo $?)
check "(M) without reading refs, inspects ANOTHER range again" 1 "$rcm"

echo "check-web-bundle-freshness: $pasados passed, $fallados failed"
[ "$fallados" -eq 0 ] || exit 1
exit 0
