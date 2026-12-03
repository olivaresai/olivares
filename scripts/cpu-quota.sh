#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# cpu-quota.sh — how many CPUs we REALLY have, which is not what `nproc` says.
#
# ⛔ WHY IT EXISTS. `nproc` reads the process affinity, not the cgroup quota. On this box it says
#    **16** and the quota is **4.0** (`cpu.max` = 400000/100000). That is not a presentation detail:
#
#    · `with-pg-env.sh` bounded its package parallelism with `nproc` under the comment «never more
#      CPUs than there are». With nproc=16 that bound DOES NOT BITE: the only thing bounding it was memory.
#      It came out right by chance (14 GiB / 4 GiB = 3 ≤ 4), and on a box with more memory and the same
#      quota it would have asked for more parallelism than cores without anyone seeing it.
#    · `time-fast-lints.sh` prints «load X on N cpu(s) — cite these WITH the numbers below», and the
#      canon cites them. With the wrong divisor, a load of 9.4 reads as 0.59x of the box
#      when it is **2.35x overloaded**. The published durations are not invalidated —they carry
#      their conditions, which is what is asked— but their READING is inverted: the 41m45s of 08-25
#      were not a rare pessimist, they were the normal load of four pushes on a 4-CPU box.
#
# Usage:  cpus="$(bash scripts/cpu-quota.sh)"     # prints an integer >= 1
#
# ORDER OF SOURCES, from the most specific to the most general:
#   1. cgroup v2  /sys/fs/cgroup/cpu.max        → "<quota> <period>"  or  "max <period>"
#   2. cgroup v1  cpu.cfs_quota_us / cpu.cfs_period_us  (quota -1 = no limit)
#   3. nproc                                     ← last resort, and only when there is NO quota
#
# Rounding is UPWARD on purpose: with a quota of 2.5 there are two whole cores and a half more, and
# staying at 2 wastes capacity; going up to 3 only costs marginal contention. What is never done
# is rounding to 0: the minimum is 1.
set -uo pipefail

_cq_ceil_div() { # $1/$2 rounded up, in integers
	local n="$1" d="$2"
	[ "$d" -gt 0 ] 2>/dev/null || { printf '1'; return; }
	printf '%s' $(( (n + d - 1) / d ))
}

cpu_quota() {
	local quota period v

	# 1 · cgroup v2
	if [ -r /sys/fs/cgroup/cpu.max ]; then
		read -r quota period < /sys/fs/cgroup/cpu.max 2>/dev/null || true
		if [ "${quota:-max}" != "max" ] && [ -n "${period:-}" ]; then
			case "$quota$period" in
			*[!0-9]*) ;; # garbage: falls through to the next
			*)
				v="$(_cq_ceil_div "$quota" "$period")"
				[ "${v:-0}" -ge 1 ] 2>/dev/null && { printf '%s' "$v"; return 0; }
				;;
			esac
		fi
	fi

	# 2 · cgroup v1
	if [ -r /sys/fs/cgroup/cpu/cpu.cfs_quota_us ] && [ -r /sys/fs/cgroup/cpu/cpu.cfs_period_us ]; then
		quota="$(cat /sys/fs/cgroup/cpu/cpu.cfs_quota_us 2>/dev/null || echo -1)"
		period="$(cat /sys/fs/cgroup/cpu/cpu.cfs_period_us 2>/dev/null || echo 0)"
		if [ "${quota:--1}" -gt 0 ] 2>/dev/null && [ "${period:-0}" -gt 0 ] 2>/dev/null; then
			v="$(_cq_ceil_div "$quota" "$period")"
			[ "${v:-0}" -ge 1 ] 2>/dev/null && { printf '%s' "$v"; return 0; }
		fi
	fi

	# 3 · no quota: the affinity IS the correct answer
	v="$(nproc 2>/dev/null || echo 1)"
	case "$v" in
	'' | *[!0-9]*) v=1 ;;
	esac
	[ "$v" -lt 1 ] && v=1
	printf '%s' "$v"
}

# Run directly: prints the number. Sourced: only defines the function.
case "${0##*/}" in
cpu-quota.sh) cpu_quota; printf '\n' ;;
esac
