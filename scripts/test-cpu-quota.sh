#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-cpu-quota.sh — battery for `scripts/cpu-quota.sh`.
#
# ⛔ THE CASE THAT REALLY MATTERS is the first one: on THIS box it has to say 4 and not 16. A helper
#    that returned `nproc` would keep passing every synthetic case and would have fixed nothing,
#    because the defect was not the calculation: it was the SOURCE. That is why the live case goes before the
#    synthetic ones and is not skipped.
#
# ⛔ AND THE SYNTHETIC ONES CANNOT READ /sys, so they test the arithmetic through a copy of the
#    script with the paths redirected to a test directory. If one day the script stops reading
#    those paths, the copy fails to build and the case says so: a bench that cannot set up its
#    subject does NOT RULE, it declares so.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2

PASS=0; FAIL=0; NOT_EVALUATED=0
ok()     { PASS=$((PASS+1));   printf 'ok   %-56s %s\n' "$1" "${2:-}"; }
bad()   { FAIL=$((FAIL+1));   printf 'FAIL %-56s %s\n' "$1" "${2:-}"; }
not_evaluated() { NOT_EVALUATED=$((NOT_EVALUATED+1)); printf '?    %-56s %s\n' "$1" "${2:-}"; }

# ── 1 · THE LIVE BOX. Without this, everything else is theater.
live="$(bash scripts/cpu-quota.sh 2>/dev/null)"
np="$(nproc 2>/dev/null || echo '?')"
if [ -r /sys/fs/cgroup/cpu.max ]; then
	read -r q p < /sys/fs/cgroup/cpu.max
	if [ "$q" = "max" ]; then
		if [ "$live" = "$np" ]; then
			ok "no quota on this host: falls back to nproc" "$live"
		else
			bad "no quota on this host: falls back to nproc" "got $live, nproc $np"
		fi
	else
		expected=$(( (q + p - 1) / p ))
		if [ "$live" = "$expected" ]; then
			ok "the live host returns the QUOTA, not CPU affinity" "$live (nproc reports $np)"
		else
			bad "the live host returns the QUOTA, not CPU affinity" "got $live, expected $expected"
		fi
		if [ "$np" != "$expected" ] && [ "$live" = "$np" ]; then
			bad "the helper does NOT merely call nproc" "got $np, which is the actual defect"
		else
			ok "the helper does NOT merely call nproc" "quota=$expected nproc=$np"
		fi
	fi
else
	not_evaluated "the live host" "no readable /sys/fs/cgroup/cpu.max: cannot evaluate this host"
fi

# ── 2 · ARITHMETIC, on a copy with the paths redirected.
T="$(mktemp -d "${TMPDIR:-/tmp}/cq.XXXXXX")" || { not_evaluated "synthetic cases" "no writable TMPDIR"; T=""; }
if [ -n "$T" ]; then
	trap 'rm -rf "$T"' EXIT
	mkdir -p "$T/cg"
	# ⛔ THE COPY KEEPS THE NAME on purpose: the script decides whether to run itself by looking at
	#    `${0##*/}`, so a copy named differently gets sourced and PRINTS NOTHING — my
	#    first version called it `cq.sh` and the six synthetic cases came back empty. A bench that
	#    renames its subject changes its behavior.
	sed "s|/sys/fs/cgroup/cpu.max|$T/cg/cpu.max|g; s|/sys/fs/cgroup/cpu/cpu.cfs_quota_us|$T/cg/q|g; s|/sys/fs/cgroup/cpu/cpu.cfs_period_us|$T/cg/p|g" \
		scripts/cpu-quota.sh > "$T/cpu-quota.sh" 2>/dev/null
	if ! command grep -q "$T/cg/cpu.max" "$T/cpu-quota.sh" 2>/dev/null; then
		not_evaluated "synthetic test" "copy lacks redirected paths: script no longer reads them this way"
	else
		case_row() { # <title> <cpu.max content> <expected>
			printf '%s\n' "$2" > "$T/cg/cpu.max"
			got="$(bash "$T/cpu-quota.sh" 2>/dev/null)"
			if [ "$got" = "$3" ]; then ok "$1" "$got"; else bad "$1" "got '$got', expected '$3'"; fi
		}
		case_row "exact quota 400000/100000 = 4"            "400000 100000" 4
		case_row "single-core quota"                   "100000 100000" 1
		case_row "fractional quota 250000/100000 -> 3 (rounded up)" "250000 100000" 3
		case_row "quota LESS than one core never drops below 1" "50000 100000"  1
		# `max` = no quota ⇒ nproc. It is the ONLY case where nproc is the right answer.
		printf 'max 100000\n' > "$T/cg/cpu.max"
		got="$(bash "$T/cpu-quota.sh" 2>/dev/null)"
		if [ "$got" = "$(nproc 2>/dev/null || echo 1)" ]; then
			ok "cpu.max = 'max' falls back to nproc" "$got"
		else
			bad "cpu.max = 'max' falls back to nproc" "got '$got', nproc reports '$(nproc 2>/dev/null)'"
		fi
	# Garbage: it cannot return empty or 0 — a sizing of 0 starts nothing.
		printf 'basura basura\n' > "$T/cg/cpu.max"
		got="$(bash "$T/cpu-quota.sh" 2>/dev/null)"
		if [ -n "$got" ] && [ "$got" -ge 1 ] 2>/dev/null; then
			ok "an unreadable cpu.max NEVER returns 0 or empty" "$got"
		else
			bad "an unreadable cpu.max NEVER returns 0 or empty" "got '$got'"
		fi
	fi
fi

printf '\ncheck-cpu-quota: %s passed, %s failed, %s not evaluated\n' "$PASS" "$FAIL" "$NOT_EVALUATED"
[ "$FAIL" -eq 0 ] || exit 1
[ "$NOT_EVALUATED" -eq 0 ] || exit 2
exit 0
