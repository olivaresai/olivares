#!/usr/bin/env bash
# Purpose: Proves which memory cap scripts/with-pg-env.sh reads and what it hands to go test.
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# The host is a fixture tree (OLIVARES_WPE_HOST) with its own proc/self/cgroup, proc/meminfo and sys/fs/cgroup.
set -euo pipefail

WRAP="$(cd "$(dirname "$0")" && pwd)/with-pg-env.sh"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
GIB=1073741824
fails=0

# host <name> <own cgroup path> [<cgroup path>=<memory.max>]...: a 62 GiB machine.
host() {
	local h="$WORK/$1" path cap
	mkdir -p "$h/proc/self" "$h/sys/fs/cgroup$2"
	printf '0::%s\n' "$2" >"$h/proc/self/cgroup"
	printf 'MemTotal:       %s kB\n' $((62 * 1048576)) >"$h/proc/meminfo"
	shift 2
	for cap in "$@"; do
		path="$WORK/${h##*/}/sys/fs/cgroup${cap%%=*}"
		mkdir -p "$path"
		printf '%s\n' "${cap#*=}" >"$path/memory.max"
	done
	printf '%s' "$h"
}

# got <variable> <host> <command words>...: the value the wrapped command sees, or unset.
got() {
	local var="$1" h="$2"
	shift 2
	env -u GOMEMLIMIT -u GOFLAGS OLIVARES_TEST_POSTGRES_DSN=x OLIVARES_TEST_POSTGRES_ADMIN_DSN=x \
		OLIVARES_TEST_POSTGRES_SUPERUSER_DSN=x OLIVARES_WPE_HOST="$h" ${EXTRA:+"$EXTRA"} \
		bash "$WRAP" sh -c "echo \"\${$var:-unset}\"" "$@" 2>/dev/null
}

is() { # <what> <want> <got>
	if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want $2, got $3"; fails=$((fails + 1)); fi
}

runner="$(host runner /ci.slice/runner.service /ci.slice/runner.service=$((20 * GIB)) /ci.slice=$((40 * GIB)))"
is "a runner's own cap decides, not the machine's 62 GiB" $((5 * GIB)) "$(got GOMEMLIMIT "$runner" test)"
nested="$(host nested /ci.slice/runner.service/job /ci.slice/runner.service/job=max /ci.slice/runner.service=$((40 * GIB)) /ci.slice=$((16 * GIB)))"
is "the smallest cap above the process decides" $((4 * GIB)) "$(got GOMEMLIMIT "$nested" test)"
container="$(host container / /=$((16 * GIB)))"
is "a container's cap is at the root it sees" $((4 * GIB)) "$(got GOMEMLIMIT "$container" test)"
small="$(host small / /=$((8 * GIB)))"
is "never under 2.5 GiB" 2684354560 "$(got GOMEMLIMIT "$small" test)"
free="$(host free /user.slice /user.slice=max)"
is "without a cap, a quarter of the machine" $((62 * GIB / 4)) "$(got GOMEMLIMIT "$free" test)"
is "a test binary built once has one too" $((5 * GIB)) "$(got GOMEMLIMIT "$runner" -test.count=1 '-test.run=^TestX$')"
is "-race has no Go target" unset "$(got GOMEMLIMIT "$runner" test -race)"
is "-race runs at most one package per 4 GiB of the cap" yes \
	"$(p="$(got GOFLAGS "$nested" test -race)"; [[ $p =~ ^-p=[1-4]$ ]] && echo yes || echo "$p")"
is "an explicit target stays" 123456789 "$(EXTRA=GOMEMLIMIT=123456789 got GOMEMLIMIT "$runner" test)"
blind="$(host blind /user.slice)"
echo 'nothing' >"$blind/proc/meminfo"
is "an unreadable machine gives no target" unset "$(got GOMEMLIMIT "$blind" test)"

[ "$fails" -eq 0 ] || { echo "test-with-pg-env: $fails failed"; exit 1; }
echo "test-with-pg-env: PASS"
