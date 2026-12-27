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

# --- MEMORY, FROM THE CAP THIS PROCESS REALLY HAS ----------------------------------------
#
# The smallest memory.max from this process's own cgroup up to the root, or nothing when no cap applies. In a
# container that is the root it sees; under a systemd unit (a CI runner in a slice) it is the unit's or the
# slice's. Reading only the root found no cap there, took the whole machine's 62 GiB and gave each `go test` a
# 15 GiB target under a 20 GiB unit: the kernel killed the test and the runner with it (2026-12-18).
#
# OLIVARES_WPE_HOST is the root of another proc and sys tree, for scripts/test-with-pg-env.sh only.
_wpe_host="${OLIVARES_WPE_HOST:-}"
_wpe_memory_cap() {
	local dir cap least=""
	dir="$(sed -n 's/^0:://p' "$_wpe_host/proc/self/cgroup" 2>/dev/null)" || dir=""
	dir="/${dir#/}"
	while :; do
		cap="$(cat "$_wpe_host/sys/fs/cgroup$dir/memory.max" 2>/dev/null)" || cap=""
		case "$cap" in
			''|*[!0-9]*) : ;;  # max, or unreadable
			*) if [ -z "$least" ] || [ "$cap" -lt "$least" ]; then least="$cap"; fi ;;
		esac
		[ "$dir" != / ] || break
		dir="${dir%/*}"
		dir="${dir:-/}"
	done
	printf '%s' "$least"
}

case " $* " in
	*" -race "*)
		# `go test` runs GOMAXPROCS packages at once and one under -race takes 1 GiB or more, so on a capped
		# host the kernel killed whole packages with no failed assertion. One package per 4 GiB of the cap,
		# never more than the CPUs. An explicit GOFLAGS stays.
		_wpe_cap="$(_wpe_memory_cap)"
		if [ -z "${GOFLAGS:-}" ] && [ -n "$_wpe_cap" ]; then
			_wpe_p=$(( _wpe_cap / 4294967296 ))
			[ "$_wpe_p" -lt 1 ] && _wpe_p=1
			# Not nproc: it reads the affinity, not the quota.
			_wpe_cpus="$(bash "$ROOT/scripts/cpu-quota.sh" 2>/dev/null || nproc 2>/dev/null || echo 1)"
			[ "$_wpe_p" -gt "$_wpe_cpus" ] && _wpe_p="$_wpe_cpus"
			export GOFLAGS="-p=$_wpe_p"
			echo "with-pg-env: -race under a cgroup limited to $(( _wpe_cap / 1073741824 )) GiB → GOFLAGS=$GOFLAGS" >&2
		fi
		;;
	*" test "*|*" -test."*)  # go test, or a test binary built once (pr-suite-shards.sh)
		# A soft target for each Go runtime (https://go.dev/doc/gc-guide#Memory_limit): one quarter of the
		# memory there is, never under 2.5 GiB. It is not a bound on the process or the host, and it also
		# reaches the toolchain's own processes. An explicit GOMEMLIMIT stays.
		if [ -z "${GOMEMLIMIT:-}" ]; then
			_wpe_bytes="$(_wpe_memory_cap)"
			if [ -z "$_wpe_bytes" ]; then
				_wpe_kib="$(awk '/^MemTotal:/ {print $2; exit}' "$_wpe_host/proc/meminfo" 2>/dev/null || true)"
				case "${_wpe_kib:-}" in
					''|*[!0-9]*) : ;;
					# In the shell: awk prints a product this large in scientific notation.
					*) _wpe_bytes=$(( _wpe_kib * 1024 )) ;;
				esac
			fi
			if [ -n "$_wpe_bytes" ] && [ "$_wpe_bytes" -gt 0 ]; then
				_wpe_limit=$(( _wpe_bytes / 4 ))
				[ "$_wpe_limit" -lt 2684354560 ] && _wpe_limit=2684354560
				export GOMEMLIMIT="$_wpe_limit"
				echo "with-pg-env: without -race under $(( _wpe_bytes / 1073741824 )) GiB → GOMEMLIMIT=$_wpe_limit ($(( _wpe_limit / 1073741824 )) GiB)" >&2
			fi
		fi
		;;
esac

exec "$@"
