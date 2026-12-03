#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Battery for scripts/check-cra-pack.sh — the regression guard of the CRA (EU) preparation package.
#
# ⛔ WHY. It is a LIVE leg of the hook and had no test of its own. And its value is not documentary: the
#    CRA package is what holds up a compliance claim made to the outside. A gate that stops
#    looking at it prints CLEAN, which is indistinguishable from a correct package.
#
# ⛔ AND IT HAS THREE ANSWERS, NOT TWO, which is the easiest thing to break when touching it: without GNU
#    `date -d` FRESHNESS cannot be measured, and that is NOT a failure of the package nor a green. The script
#    notes it, CONTINUES with what it can look at, and ends PARTIAL with rc=2.
#
# LIFE CONTROL, measured: substituting the subject with an `exit 0`, the battery turns red
#   (9 rows fall). ⚠ BUT 2 SURVIVE, and it is not a defect that can be removed: they are the
#   ones that assert «clean», and a decoy that does nothing also exits 0. ⇒ The discriminating power
#   of this battery lives in the rows that expect 1 or 2; the rc 0 ones count as a positive control
#   —without them the reds would prove nothing— but they do NOT distinguish a live subject from a dead one.
#
# ELEVEN ROWS, NINE CREDITED BY MUTATION — each one dies with its mutant and ONLY with its own:
#   stops looking at the document · does not require the 72h template · accepts the absence of a date line ·
#   accepts a FUTURE date · accepts one older than 400 days · turns the 180 warning into a FAILURE ·
#   stops requiring UPGRADE-AND-ROLLBACK.md · does not require 'support period' · collapses the blind spot into a FAILURE.
# The TWO that are not credited are POSITIVE CONTROLS and are so on purpose: «the complete package comes out
# clean» and «the decoy date works without -d and fails with -d». Without them the nine reds would prove nothing
# —they could be failing because of the fixture— but they do not distinguish a live subject from a dead one.
#
# HERMETIC: it builds throwaway packages and hands them over through `CRA_PACK_ROOT`. No network.
#
# ⛔ DATES ARE GENERATED RELATIVE TO TODAY, never literal. A hard-wired date turns the battery
#    into a time bomb: it passes today and fails in 400 days without anyone touching anything.
set -uo pipefail

GATE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/check-cra-pack.sh"
[ -f "$GATE" ] || { echo "FATAL: cannot find the subject at $GATE" >&2; exit 2; }
command -v date >/dev/null 2>&1 && date -u -d '1970-01-01' +%s >/dev/null 2>&1 \
	|| { echo "FATAL: this test needs GNU date to GENERATE its dates" >&2; exit 2; }
# ⛔ THE TEMPORARY DIRECTORY HAS TO EXECUTE, and on these boxes `/tmp` does NOT execute (tmpfs with `noexec`).
# Measured on 2026-09-01: with `TMPDIR=/tmp` this battery gives **9 passed, 1 failed** —its `date`
# decoy case REFUSES to measure, which is correct— and with an executable temporary directory it gives **11/0**.
# And it is not cosmetic: the battery is WIRED INTO THE HOOK, so with the default TMPDIR
# **no lane could push a branch**. Two opposite verdicts about the same tree were two
# ENVIRONMENTS, not two opinions: whoever carried `TMPDIR=/workspace/...` saw it green and whoever did not, red.
#
# It is chosen with the house library, as `test-publish-inbox-shape.sh` and
# `test-exec-tmpdir.sh` already do, and if NO candidate executes it refuses with 2: unmeasured is not green.
_cra_lib="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/exec-tmpdir.sh"
# shellcheck source=/dev/null
. "$_cra_lib" || { echo "test-check-cra-pack: FATAL: cannot load $_cra_lib" >&2; exit 2; }
if ! _cra_base="$(olivares_exec_tmpdir)"; then
	echo "test-check-cra-pack: COULD NOT LOOK: no temporary directory allows EXECUTION" >&2
	exit 2
fi
unset _cra_lib
WORK="$(mktemp -d "$_cra_base/cra-bat.XXXXXX")" || exit 2
trap 'rm -rf "$WORK"' EXIT INT TERM
pass=0; fail=0

pack() { # pack <name> <date-offset, as is for `date -d`>  -> path
	# ⛔ THE OFFSET GOES WHOLE, not a number of days with the sign placed outside. The first
	#    version did `date -d "-$2 days"` and for a FUTURE date one had to pass `-3`, which
	#    produced `--3 days`: `date` did not understand it, the date came out as today's and the future case
	#    passed in green WITHOUT exercising anything. The row itself caught it, which is what it is for.
	local d="$WORK/$1" f; f="$(date -u -d "$2" +%Y-%m-%d)" || return 1
	mkdir -p "$d/docs"
	cat >"$d/docs/CRA-READINESS.md" <<CRA
# CRA
### Template: early warning (≤24h)
### Template: notification (≤72h)
### Template: final report (two distinct triggers)
| Release line | First placed on EU market | End of support |
Last re-verification: $f (context in parentheses, which the subject tolerates on purpose)
CRA
	printf '# upgrade\n## 3. Security updates — CRA statement\n' >"$d/docs/UPGRADE-AND-ROLLBACK.md"
	printf 'release:\n  header: |\n    Support period: see CRA-READINESS.md\n' >"$d/.goreleaser.yaml"
	printf '%s' "$d"
}

run_case() { # run_case <name> <expected-rc> <substring|-> <dir> [VAR=VAL...]
	local n="$1" want="$2" sub="$3" d="$4"; shift 4
	local out rc=0
	out="$(env "$@" CRA_PACK_ROOT="$d" sh "$GATE" 2>&1)" || rc=$?
	if [ "$rc" -ne "$want" ]; then
		printf 'FAIL  %s: rc=%s, expected %s\n' "$n" "$rc" "$want"
		printf '%s\n' "$out" | head -3 | sed 's/^/        /'; fail=$((fail + 1)); return
	fi
	if [ "$sub" != "-" ]; then
		case "$out" in *"$sub"*) : ;; *)
			printf 'FAIL  %s: correct rc (%s) but did not report %s\n' "$n" "$rc" "$sub"
			printf '%s\n' "$out" | head -3 | sed 's/^/        /'; fail=$((fail + 1)); return ;;
		esac
	fi
	printf 'ok    %s (rc %s)\n' "$n" "$rc"; pass=$((pass + 1))
}

# 1 · the complete and fresh package comes out clean. Without this positive control, the reds below
#     prove nothing: they could be failing because of how I assemble the fixture.
run_case "a complete fresh package is clean" 0 "-" "$(pack complete '-10 days')"

# 2 · the whole document is missing
d="$(pack no-cra '-10 days')"; rm -f "$d/docs/CRA-READINESS.md"
run_case "missing docs/CRA-READINESS.md is FAIL" 1 "missing docs/CRA-READINESS.md" "$d"

# 3 · one of the notification templates is missing (the heart of the duty to notify)
d="$(pack no-72h '-10 days')"; sed -i '/notification (≤72h)/d' "$d/docs/CRA-READINESS.md"
run_case "missing notification template (72h) is FAIL" 1 "notification template heading" "$d"

# 4 · without a re-verification line freshness CANNOT be asserted
d="$(pack no-date '-10 days')"; sed -i '/^Last re-verification:/d' "$d/docs/CRA-READINESS.md"
run_case "missing 'Last re-verification' is FAIL" 1 "missing Last re-verification" "$d"

# 5 · a date in the FUTURE is not freshness, it is a badly set clock or a copy
run_case "a re-verification in the FUTURE is FAIL" 1 "in the future" "$(pack future '+3 days')"

# 6 · truly stale (>400 days)
run_case "a re-verification older than 400 days is FAIL" 1 "older than 400 days" "$(pack stale '-500 days')"

# 7 · ⛔ BETWEEN 180 AND 400 DAYS IS A WARNING, NOT A FAILURE. It is the distinction that a lazy mutant erases:
#     turning the warn into a fail blocks every contributor over a document that is still valid.
run_case "between 180 and 400 days WARNS but does not fail" 0 "older than 180 days" "$(pack lukewarm '-200 days')"

# 8 · the upgrade and rollback document is missing
d="$(pack no-upgrade '-10 days')"; rm -f "$d/docs/UPGRADE-AND-ROLLBACK.md"
run_case "missing docs/UPGRADE-AND-ROLLBACK.md is FAIL" 1 "missing docs/UPGRADE-AND-ROLLBACK.md" "$d"

# 9 · the release header has to MENTION the support period: it is the claim that travels
#     to the end user in every release.
d="$(pack no-support '-10 days')"
printf 'release:\n  header: |\n    nothing to declare\n' >"$d/.goreleaser.yaml"
run_case "a release header missing 'support period' is FAIL" 1 "support period" "$d"

# 10 · ⛔ WITHOUT GNU `date -d`: PARTIAL with rc=2, neither 0 nor 1. A decoy `date` is injected that fails
#      with -d and works without it; the POSITIVE CONTROL goes first, because a decoy that cannot do
#      anything would prove the same with a broken or a healthy subject.
mkdir -p "$WORK/bin"
cat >"$WORK/bin/date" <<'SH'
#!/bin/sh
for a in "$@"; do case "$a" in -d|-d*) exit 1 ;; esac; done
exec /usr/bin/date "$@"
SH
chmod +x "$WORK/bin/date"
if "$WORK/bin/date" -u +%Y >/dev/null 2>&1 && ! "$WORK/bin/date" -u -d '1970-01-01' +%s >/dev/null 2>&1; then
	printf 'ok    positive control: decoy date works WITHOUT -d and fails WITH -d\n'; pass=$((pass + 1))
	run_case "without GNU date, freshness cannot be checked: PARTIAL rc=2, neither 0 nor 1" 2 "COULD NOT CHECK" \
		"$(pack blind '-10 days')" "PATH=$WORK/bin:$PATH"
else
	printf 'FAIL  decoy date does not behave as required by the case: nothing measured\n'; fail=$((fail + 1))
fi

printf '\ntest-check-cra-pack: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
