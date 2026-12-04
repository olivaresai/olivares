#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# with-pg-env.sh — run a test command with the Postgres test DSNs decided, and with the
# helper's EXIT STATUS actually checked.
#
# WHY THIS EXISTS RATHER THAN AN INLINE eval. Two separate defects, both measured:
#
#  1. `eval "$(bash scripts/pg-test-env.sh)"` reports the status of `eval`, not of the
#     command substitution. Measured 2026-07-25:
#         $ bash -c 'set -euo pipefail; eval "$(bash -c "echo :; exit 42")"; echo "$?"'
#         REACHED NEXT COMMAND with status 0
#     So a helper that died left every DSN unset and the suite carried on skipping the
#     Postgres legs behind a green check — reinstating the exact defect the helper was
#     written to close.
#
#  2. Only the pre-push hook evaluated the helper. A developer running `task test`
#     directly got no DSNs at all, so the canonical local entry point was still silently
#     partial. The decision belongs where the tests are run, not only in the hook.
#
# The warning the helper writes to stderr is deliberately NOT captured: it must reach the
# operator even when stdout is consumed by the caller.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

[ "$#" -gt 0 ] || {
	echo "usage: $0 <command> [args...]" >&2
	exit 2
}

if ! pg_exports="$(bash "$ROOT/scripts/pg-test-env.sh")"; then
	echo "::error::with-pg-env: scripts/pg-test-env.sh failed; refusing to run tests with an" >&2
	echo "unknown Postgres posture — an unset DSN is indistinguishable from a passing skip." >&2
	exit 1
fi

eval "$pg_exports"

# --- PACKAGE PARALLELISM UNDER -race, DERIVED FROM THE CGROUP ----------------------------
#
# ⛔ THE PROBLEM, measured on 2026-08-12 and misattributed for months. `go test` parallelizes
# PER PACKAGE up to GOMAXPROCS. This box declares 16 CPUs and the cgroup caps it at 9 GiB; a
# package instrumented with -race takes ~1 GiB, so the default asks for 16 GiB on a
# 9 GiB box and the OOM killer reaps WHOLE packages — which is where «the -race leg
# kills 19 packages with `signal: killed` and ZERO asserts» came from. It was not the detector: it was the width.
#
# Bounded, the whole `./modules/...` leg —two thirds of the workspace leg, which had been
# deferred to a WEEKLY sweep— passes here: **31 packages, 0 data races, 0 failures and the
# cgroup `oom_kill` counter not moving.**
#
# WHY HERE AND NOT IN THE Taskfile: the `lint:pg-env` battery pins the Taskfile command lines
# as WHOLE LITERALS (`scripts/test-pg-test-env.sh`), so inserting a
# flag there blinds 42 of its assertions without breaking any invariant. This wrapper already
# wraps 7 of the 8 -race invocations and the battery does not pin it.
#
# WHY DERIVED AND NOT `-p 2`: 2 is THIS box's number. Put in a
# shared file, it ages badly the day someone runs on a machine with memory to spare.
# It is derived from the real cap and bounded by CPUs.
#
# ⚠ ONLY when the command carries -race: the legs without the detector do not ask for that memory and
# narrowing them would make them much slower for no gain. And it NEVER overrides an explicit GOFLAGS.
case " $* " in
	*" -race "*)
		if [ -z "${GOFLAGS:-}" ] && [ -r /sys/fs/cgroup/memory.max ]; then
			_wpe_cap="$(cat /sys/fs/cgroup/memory.max 2>/dev/null || echo max)"
			case "$_wpe_cap" in
				''|max) : ;;  # no cap: go's default is already correct
				*[!0-9]*) : ;;  # unreadable: I do not guess
				*)
					# ~4 GiB of headroom per package: reproduces the 2 measured on 9 GiB and
					# scales by itself. Never less than 1, never more CPUs than there are.
					_wpe_p=$(( _wpe_cap / 4294967296 ))
					[ "$_wpe_p" -lt 1 ] && _wpe_p=1
					# ⛔ NOT `nproc`: it reads the AFFINITY, not the quota. On this box it says 16 and the quota is 4,
					#    so this cap —«never more CPUs than there are»— DID NOT BITE: the only thing that
					#    bounded it was the memory above. It came out right by chance (14/4 = 3 <= 4).
					_wpe_cpus="$(bash "$(dirname "${BASH_SOURCE[0]:-$0}")/cpu-quota.sh" 2>/dev/null || nproc 2>/dev/null || echo 1)"
					[ "$_wpe_p" -gt "$_wpe_cpus" ] && _wpe_p="$_wpe_cpus"
					export GOFLAGS="-p=$_wpe_p"
					echo "with-pg-env: -race under a cgroup limited to $(( _wpe_cap / 1073741824 )) GiB → GOFLAGS=$GOFLAGS" >&2
					;;
			esac
		fi
		;;
esac

# --- SOFT GO RUNTIME MEMORY TARGET FOR COMMANDS WITHOUT -race -------------------------
#
# Hosted jobs observed on 2026-09-19 ended with a shutdown signal and exit 143,
# without a test-failure line. Those observations do not establish OOM as the cause.
# Local sampling found substantial root-package memory use, motivating this mitigation.
# The early comparisons were cut short; their sampled peaks and counts of tests started
# do not establish a completed-run memory bound or a marginal wall-clock cost.
#
# Public PR 67, run 35446229978 at 095e1ffbde44403d73534d4717ce2fae0bf3a0bb,
# completed once with GOMEMLIMIT=4191344640 (about 3.90 GiB). The root package took
# 2207.705 s under its 2700 s timeout. The witness's highest sample was 12.74 GiB
# used of 15.61 GiB for the HOST (MemTotal - MemAvailable), not root-process RSS.
# This is one completion with observed margins, not a paired causal comparison or
# evidence that future shutdowns cannot occur. Keep the witness on later candidates.
#
# GOMEMLIMIT targets memory managed by each Go runtime, not total process RSS or the
# aggregate host. It is soft: Go may exceed it to avoid excessive GC work. It does not
# prevent an OS-level OOM. See https://go.dev/doc/gc-guide#Memory_limit.
# The exported value also reaches Go toolchain subprocesses; compilation can be affected.
#
# Leave -race commands to the separate package-parallelism policy above, and preserve
# an explicit GOMEMLIMIT. Neither policy is a guarantee against memory exhaustion.
case " $* " in
	*" -race "*) : ;;  # the detector is already bounded by the package width above
	*" test "*)
		if [ -z "${GOMEMLIMIT:-}" ]; then
			# BOTH reads carry their path in a variable, with the real one as the default. It is the
			# only seam, and it exists so that the wrapper's battery
			# (scripts/test-pg-test-env.sh) can point them at files and see the derivation
			# —and its unreadable branch— without a cgroup of its own or a 16 GiB machine.
			_wpe_cgroup_file="${OLIVARES_WPE_CGROUP_MAX:-/sys/fs/cgroup/memory.max}"
			_wpe_meminfo_file="${OLIVARES_WPE_MEMINFO:-/proc/meminfo}"
			# The real cap of the machine: the cgroup's if there is one, and otherwise physical memory.
			_wpe_bytes=""
			if [ -r "${_wpe_cgroup_file}" ]; then
				_wpe_bytes="$(cat "${_wpe_cgroup_file}" 2>/dev/null || true)"
			fi
			case "${_wpe_bytes:-max}" in
				''|max|*[!0-9]*)
					# Without a capped cgroup: MemTotal, which comes in KiB.
					#
					# ⛔ THE MULTIPLICATION IS DONE IN THE SHELL AND NOT IN awk, and this was caught by the
					# battery of this wrapper, not by a review. `awk '{print $2 * 1024}'`
					# prints **1,71799e+10** for a 16 GiB machine —scientific notation
					# from OFMT and a decimal comma from the locale— and `printf "%d"` clips it to
					# 2147483647. Both forms fail the digit check of this
					# very `case`, so the ceiling was NOT set: inert EXACTLY on the
					# machine WITHOUT a cgroup cap, which is the hosted runner it targets.
					# Measured 2026-09-19.
					_wpe_kib="$(awk '/^MemTotal:/ {print $2; exit}' "${_wpe_meminfo_file}" 2>/dev/null || true)"
					case "${_wpe_kib:-}" in
						''|*[!0-9]*) _wpe_bytes="" ;;
						*) _wpe_bytes=$(( _wpe_kib * 1024 )) ;;
					esac
					;;
			esac
			if [ -n "${_wpe_bytes}" ] && [ "${_wpe_bytes}" -gt 0 ]; then
				# One quarter of the detected memory, with a 2.5 GiB floor. This is a
				# per-runtime target inherited by tests and toolchain subprocesses, not
				# a reservation or an exemption for compilation. Exactly 16 GiB gives
				# 4 GiB; the diagnostic's integer GiB display truncates other values.
				_wpe_limit=$(( _wpe_bytes / 4 ))
				[ "${_wpe_limit}" -lt 2684354560 ] && _wpe_limit=2684354560
				export GOMEMLIMIT="${_wpe_limit}"
				echo "with-pg-env: without -race on a machine with $(( _wpe_bytes / 1073741824 )) GiB → GOMEMLIMIT=${_wpe_limit} ($(( _wpe_limit / 1073741824 )) GiB)" >&2
			fi
		fi
		;;
esac

exec "$@"
