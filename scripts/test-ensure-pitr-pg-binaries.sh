#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-ensure-pitr-pg-binaries.sh — offline selftest for scripts/ensure-pitr-pg-binaries.sh.
#
# The negative cases run offline. Pass --real on a runner with glibc >= 2.38 to
# stage the real pinned packages and check PostgreSQL 18 uses the staged liburing.
set -uo pipefail
[[ $# -eq 0 || ( $# -eq 1 && "$1" == --real ) ]] || exit 2

here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
script="$here/ensure-pitr-pg-binaries.sh"
workflow="$here/../.github/workflows/drills-nightly.yml"
work="$(mktemp -d "${TMPDIR:-/tmp}/test-pitr-pg.XXXXXX")"
trap 'rm -rf -- "$work"' EXIT

fails=0
pass() { printf 'ok   %s\n' "$1"; }
fail() {
	printf 'FAIL %s\n' "$1"
	shift
	printf '    %s\n' "$@"
	fails=$((fails + 1))
}

# expect_rc NAME WANT_RC COMMAND...: the command must exit WANT_RC; its output is shown on failure.
expect_rc() {
	local name=$1 want=$2 out rc
	shift 2
	out="$("$@" 2>&1)"
	rc=$?
	if [[ $rc -eq $want ]]; then
		pass "$name"
	else
		fail "$name: rc=$rc, want $want" "$out"
	fi
}

expect_rc "refuses without --dest" 2 bash "$script"
expect_rc "refuses a relative --dest" 2 bash "$script" --dest relative/dir
expect_rc "refuses an unknown argument" 2 bash "$script" --dest "$work/d" --bogus

# PostgreSQL 18 requires liburing; provisioning must not rely on a host install.
if grep -q '^liburing2|' "$script"; then
	pass "the manifest stages liburing2 for PostgreSQL 18"
else
	fail "the manifest stages liburing2 for PostgreSQL 18"
fi

# A pin is a fixed file, so it is fetched from where that file stays. apt.postgresql.org's pool drops
# superseded builds: on 2026-11-27 it held libpq5 18.7 and no longer 18.6, and the nightly pitr job
# failed on its 146-byte 404 page. apt-archive.postgresql.org keeps every build it published.
pool_pins="$(grep -E '^[a-z0-9-]+\|' "$script" | cut -d'|' -f3 | grep -v '^https://apt-archive\.postgresql\.org/pub/repos/apt/pool/' | grep -v '^https://archive\.ubuntu\.com/ubuntu/pool/' || true)"
if [[ -z "$pool_pins" ]]; then
	pass "every pinned package is fetched from an archive that keeps superseded builds"
else
	fail "every pinned package is fetched from an archive that keeps superseded builds" $pool_pins
fi

# Every pinned artifact name, with the wrong bytes: size and digest checks must refuse it.
mkdir -p "$work/wrong"
for pkg in postgresql-15 postgresql-16 postgresql-17 postgresql-18 \
	postgresql-client-15 postgresql-client-16 postgresql-client-17 postgresql-client-18 libpq5; do
	printf 'not a package\n' >"$work/wrong/$pkg.deb"
done
expect_rc "refuses artifacts that are not the pinned packages" 2 \
	bash "$script" --dest "$work/d1" --artifact-dir "$work/wrong"

mkdir -p "$work/empty"
expect_rc "refuses an empty --artifact-dir" 2 bash "$script" --dest "$work/d2" --artifact-dir "$work/empty"

# A refused run must publish nothing: no root, no stage left behind under --dest.
if [[ -e "$work/d1/root" || -n "$(ls -A "$work/d1" 2>/dev/null)" ]]; then
	fail "a refused run leaves nothing published under --dest" "$(ls -A "$work/d1")"
else
	pass "a refused run leaves nothing published under --dest"
fi

# The workflow must provision the binaries on self-hosted runners and export them to later steps.
if grep -q 'ensure-pitr-pg-binaries.sh' "$workflow" && grep -q "runner.environment != 'github-hosted'" "$workflow"; then
	pass "drills-nightly pitr job provisions the binaries on self-hosted runners"
else
	fail "drills-nightly pitr job provisions the binaries on self-hosted runners" \
		"no ensure-pitr-pg-binaries.sh step guarded by runner.environment != 'github-hosted' in $workflow"
fi

# An earlier job's root that a partial cleanup emptied (run 46757514348: no 15/bin/initdb) is refused and
# left as it is, never repaired or reused.
mkdir -p "$work/d3/root/usr/lib/postgresql/15/bin"
out="$(bash "$script" --dest "$work/d3" --artifact-dir "$work/empty" 2>&1)"
rc=$?
if [[ $rc -eq 2 && "$out" == *"existing root $work/d3/root"*"missing $work/d3/root/usr/lib/postgresql/15/bin/initdb"*"new, empty --dest"* &&
	-d "$work/d3/root/usr/lib/postgresql/15/bin" ]]; then
	pass "a half-removed existing root is refused, named and left untouched"
else
	fail "a half-removed existing root is refused, named and left untouched: rc=$rc" "$out"
fi

# Without dpkg-deb (a runner that is not Ubuntu or Debian) the refusal names the way out.
nodpkg="$work/nodpkg-bin"
mkdir -p "$nodpkg"
for t in bash sha256sum stat mktemp mkdir mv cp cut ldd curl env dirname rm; do
	p="$(command -v "$t" 2>/dev/null)" && ln -s "$p" "$nodpkg/$t"
done
out="$(PATH="$nodpkg" bash "$script" --dest "$work/d4" 2>&1)"
rc=$?
if [[ $rc -eq 2 && "$out" == *"missing dpkg-deb"*"OLIVARES_TEST_PITR_BINDIRS"* && ! -e "$work/d4" ]]; then
	pass "a runner without dpkg-deb is refused before anything is created, with the way out"
else
	fail "a runner without dpkg-deb is refused before anything is created, with the way out: rc=$rc" "$out"
fi

# Each run unpacks into a directory the step itself creates: nothing an earlier job left under
# $RUNNER_TEMP can stand in for the root.
if grep -Eq 'dest="\$\(mktemp -d "\$RUNNER_TEMP/pitr-pg\.XXXXXX"\)"' "$workflow" &&
	grep -q 'ensure-pitr-pg-binaries.sh --dest "$dest"' "$workflow" &&
	! grep -q -- '--dest "$RUNNER_TEMP/pitr-pg"' "$workflow"; then
	pass "drills-nightly gives the helper a new directory of its own each run"
else
	fail "drills-nightly gives the helper a new directory of its own each run" \
		"expected dest=\"\$(mktemp -d \"\$RUNNER_TEMP/pitr-pg.XXXXXX\")\" and --dest \"\$dest\" in $workflow"
fi

if [[ "${1-}" == --real ]]; then
	if bash "$script" --dest "$work/real" >"$work/env"; then
		libpath="$work/real/root/usr/lib/x86_64-linux-gnu"
		deps="$(env LD_LIBRARY_PATH="$libpath" ldd "$work/real/root/usr/lib/postgresql/18/bin/postgres")"
		if [[ "$deps" == *"liburing.so.2 => $libpath/"* ]]; then
			pass "PostgreSQL 18 loads the staged liburing without a host install"
		else
			fail "PostgreSQL 18 loads the staged liburing without a host install" "$deps"
		fi
	else
		fail "real pinned packages provision successfully"
	fi
fi

if ((fails)); then
	printf '%d failing\n' "$fails"
	exit 1
fi
printf 'all ok\n'
