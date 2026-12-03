#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Battery of report-prep-gate-pins.sh. Each box names the defect it reproduces, and the four
# mutants are the four that were paid for by hand on 2026-08-21 before the script existed.
set -euo pipefail

_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
export LC_ALL=C

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SCRIPT="$REPO_ROOT/scripts/report-prep-gate-pins.sh"
[ -f "$SCRIPT" ] || { echo "test-prep-gate-pins: ⛔ cannot find the subject"; exit 2; }
TMP="$(mktemp -d "${TMPDIR:-/tmp}/pins-bat.XXXXXX")" || exit 2
trap 'rm -rf "$TMP"' EXIT
passes=0; failures=0

# `cd ""` EXITS 0 and would work in the real repo: the guard is the first box, not a note.
sandbox() {
	local d="$TMP/$1"
	case "$d" in "$TMP"/*) : ;; *) echo "⛔ test outside the sandbox"; exit 2 ;; esac
	mkdir -p "$d/scripts" || return 1
	git -c init.defaultBranch=main init -q "$d" >/dev/null 2>&1 || return 1
	git -C "$d" config user.email t@t; git -C "$d" config user.name t
	git -C "$d" config commit.gpgsign false
	printf '%s' "$d"
}

# A toy prep gate with the SAME shape as the real ones: a variable with DIGITS in the
# name, a default code path, and one assertion of each polarity.
gate() { # $1 dir · $2 name · $3 path · $4 forbidden symbol
	cat > "$1/scripts/check-$2-prep.sh" <<GATE
#!/usr/bin/env bash
set -euo pipefail
ROOT="\${OLIVARES_ROOT:-\$(cd "\$(dirname "\${BASH_SOURCE[0]}")/.." && pwd)}"
SRC1X="\${OLIVARES_$(printf '%s' "$2" | tr 'a-z-' 'A-Z_')1X_SRC:-$3}"
cd "\$ROOT"
fail() { printf 'FAIL %s\n' "\$1" >&2; exit 1; }
grep -q 'anchor_must_stay' "\$SRC1X" || fail "source lost anchor_must_stay"
grep -q '$4' "\$SRC1X" && fail "$4 landed — this HOLD batch does not apply $2"
exit 0
GATE
}

run_script() { # $1 dir · rest: arguments
	local d="$1"; shift
	(cd "$d" && OLIVARES_ROOT="$d" timeout 300 bash "$SCRIPT" "$@" 2>&1)
}

assert_case() { # $1 name · $2 expected rc · $3 pattern (empty = not checked) · $4 dir · rest args
	local n="$1" rc_esp="$2" pat="$3" d="$4"; shift 4
	local out rc
	out="$(run_script "$d" "$@")" && rc=0 || rc=$?
	local ok=1
	[ "$rc" = "$rc_esp" ] || ok=0
	# HERE-STRING, NOT PIPE: `printf | grep -q` returns 141 ON SUCCESS under pipefail.
	if [ -n "$pat" ] && ! grep -q -- "$pat" <<<"$out"; then ok=0; fi
	if [ "$ok" = 1 ]; then printf '  ok   %-56s rc=%s\n' "$n" "$rc"; passes=$((passes+1))
	else printf '  FAIL  %-55s rc=%s (expected %s) pat=%s\n' "$n" "$rc" "$rc_esp" "${pat:-<none>}"
		printf '%s\n' "$out" | sed 's/^/        /' | head -8; failures=$((failures+1)); fi
}

echo "report-prep-gate-pins: test suite"

# ── 1. Census: the gate's variable carries DIGITS. With `[A-Z_]+` this gate is not seen, and that was the
#    defect that made 15 get published where there are 32.
d="$(sandbox census)"
mkdir -p "$d/cmd"; printf 'anchor_must_stay\n' > "$d/cmd/thing.go"
gate "$d" "c99-01-digits" "cmd/thing.go" "forbidden_symbol"
git -C "$d" add -A >/dev/null 2>&1; git -C "$d" commit -qm base --no-verify >/dev/null 2>&1
# (the census is checked below by reading the output; a silenced call here added an
#  invisible failure to the counter — measured while writing this battery)
out="$(OLIVARES_PINS_NO_NET=1 run_script "$d")" && rc=0 || rc=$?
if grep -q '1 anchor CODE' <<<"$out" && [ "$rc" = 0 ]; then
	printf '  ok   %-56s rc=0\n' "a gate with DIGITS in the variable is counted"; passes=$((passes+1))
else printf '  FAIL  %-55s rc=%s\n' "a gate with DIGITS in the variable is counted" "$rc"
	printf '%s\n' "$out" | sed 's/^/        /' | head -6; failures=$((failures+1)); fi

# ── 2. Polarity: a gate that ONLY says «lost …» (must-stay) CANNOT block a landing and
#    must not be counted. Adding it gave 31 where there are 20.
d="$(sandbox polarity)"
mkdir -p "$d/cmd"; printf 'anchor_must_stay\n' > "$d/cmd/thing.go"
# ⛔ THE EXPLANATION GOES HERE AND NOT INSIDE THE HEREDOC, and it is not style: the subject CLASSIFIES THIS
# FILE BY ITS TEXT. My first version put the comment inside, and the comment quoted the
# phrase the filter looks for — so the toy gate PASSED the filter that was meant to exclude it and the
# box measured the opposite of what it says. An annotation inside the compared string.
#
# What it tests: «lost HOLD» matches the FROZEN filter; the polarity phrase does NOT appear, which is the
# only thing that separates a MUST-STAY from a MUST-NOT-LAND. Before it wrote «anchor_must_stay», with an
# underscore, which does not even match the frozen filter: the box fell one step earlier and
# the polarity was not tested. Mutant M2 exposed it by SURVIVING.
cat > "$d/scripts/check-c99-02-only-stay-prep.sh" <<'G2'
#!/usr/bin/env bash
set -euo pipefail
ROOT="${OLIVARES_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
SRC2X="${OLIVARES_C99_02_2X_SRC:-cmd/thing.go}"
cd "$ROOT"
grep -q 'anchor_must_stay' "$SRC2X" || { echo "FAIL source lost HOLD" >&2; exit 1; }
exit 0
G2
git -C "$d" add -A >/dev/null 2>&1; git -C "$d" commit -qm base --no-verify >/dev/null 2>&1
out="$(OLIVARES_PINS_NO_NET=1 run_script "$d" || true)"
if grep -q '0 anchor CODE' <<<"$out" || grep -q 'COULD NOT LOOK' <<<"$out"; then
	printf '  ok   %-56s\n' "a gate requiring only preservation is NOT counted as blocking"; passes=$((passes+1))
else printf '  FAIL  %-55s\n' "a gate requiring only preservation is NOT counted as blocking"
	printf '%s\n' "$out" | sed 's/^/        /' | head -6; failures=$((failures+1)); fi

# ── 3. Baseline: a gate ALREADY RED on the clean tree is NAMED, and its red accuses no one.
d="$(sandbox base)"
mkdir -p "$d/cmd"; printf 'forbidden_symbol\nanchor_must_stay\n' > "$d/cmd/thing.go"
gate "$d" "c99-03-alreadyred" "cmd/thing.go" "forbidden_symbol"
git -C "$d" add -A >/dev/null 2>&1; git -C "$d" commit -qm base --no-verify >/dev/null 2>&1
# NO-NET on purpose: without a queue to consult the script exits 2, and that is CORRECT — what this
# box measures is the BASELINE, not the PR phase. My first version expected 0 and accused the
# subject of a success of its own.
out="$(OLIVARES_PINS_NO_NET=1 run_script "$d")" && rc=0 || rc=$?
if [ "$rc" = 0 ] && grep -q 'ALREADY FAILING on the clean tree' <<<"$out" && grep -q 'baseline — 1' <<<"$out"; then
	printf '  ok   %-56s rc=0\n' "a gate ALREADY RED on the baseline is named and not attributed to a PR"; passes=$((passes+1))
else printf '  FAIL  %-55s rc=%s\n' "a gate ALREADY RED on the baseline is named and not attributed to a PR" "$rc"
	printf '%s\n' "$out" | sed 's/^/        /' | head -6; failures=$((failures+1)); fi

# ── 4. Fail-closed: without PRs and without `gh` it does not say «zero pins», it says it could not look.
d="$(sandbox nonet)"
mkdir -p "$d/cmd"; printf 'anchor_must_stay\n' > "$d/cmd/thing.go"
gate "$d" "c99-04-nonet" "cmd/thing.go" "forbidden_symbol"
git -C "$d" add -A >/dev/null 2>&1; git -C "$d" commit -qm base --no-verify >/dev/null 2>&1
out="$( (cd "$d" && OLIVARES_ROOT="$d" PATH=/usr/bin:/bin timeout 120 bash "$SCRIPT" 2>&1) || true)"
if grep -q 'COULD NOT LOOK' <<<"$out"; then
	printf '  ok   %-56s\n' "an inaccessible queue reports COULD NOT LOOK, not «zero»"; passes=$((passes+1))
else printf '  FAIL  %-55s\n' "an inaccessible queue reports COULD NOT LOOK, not «zero»"
	printf '%s\n' "$out" | sed 's/^/        /' | head -6; failures=$((failures+1)); fi

# ── 5. A dirty tree is REJECTED: the measurement writes and restores, and over uncommitted work that
#    is Rule Zero in reverse.
d="$(sandbox dirty)"
mkdir -p "$d/cmd"; printf 'anchor_must_stay\n' > "$d/cmd/thing.go"
gate "$d" "c99-05-dirty" "cmd/thing.go" "forbidden_symbol"
git -C "$d" add -A >/dev/null 2>&1; git -C "$d" commit -qm base --no-verify >/dev/null 2>&1
printf 'uncommitted\n' > "$d/cmd/other.go"
out="$( (cd "$d" && OLIVARES_ROOT="$d" timeout 120 bash "$SCRIPT" 999 2>&1) || true)"
if grep -q 'is NOT clean' <<<"$out"; then
	printf '  ok   %-56s\n' "a DIRTY tree is rejected before any writes"; passes=$((passes+1))
else printf '  FAIL  %-55s\n' "a DIRTY tree is rejected before any writes"
	printf '%s\n' "$out" | sed 's/^/        /' | head -6; failures=$((failures+1)); fi

# ── 6. Positive control of the sandbox guard.
if ( case "/etc" in "$TMP"/*) exit 0;; *) exit 2;; esac ) 2>/dev/null; then
	echo "  FAIL the guard accepted /etc"; failures=$((failures+1))
else printf '  ok   %-56s\n' "the guard rejects a path outside the sandbox"; passes=$((passes+1)); fi

printf 'report-prep-gate-pins: %s passed, %s failed\n' "$passes" "$failures"
[ "$failures" -eq 0 ]
