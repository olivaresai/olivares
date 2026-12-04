#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md
#
# Battery of scan-box-secrets.sh. The SCRIPT reads a box's disk and for that reason it is not gated;
# THIS battery is deterministic —it builds its own tree— and for that reason it can be gated.
set -uo pipefail
export LC_ALL=C
ROOT="$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)"
SUT="$ROOT/scripts/scan-box-secrets.sh"
W="$(mktemp -d)"
trap 'chmod -R u+rwX "$W" 2>/dev/null; rm -rf -- "$W"' EXIT
PASS=0; FAIL=0
ok()  { PASS=$((PASS+1)); printf 'ok   %-58s %s\n' "$1" "${2:-}"; }
bad() { FAIL=$((FAIL+1)); printf 'FAIL %-58s %s\n' "$1" "${2:-}"; }

# The planted value is NOT a real secret and even so it is never printed: the property being
# tested is precisely that the script does not let it out.
PLANTED='AKIAEXAMPLE0000TESTVALUE1234567890abcd'

mkdir -p "$W/clean" "$W/dirty" "$W/cache/go-build/aa"
printf 'nothing to see here\n' > "$W/clean/a.txt"
printf 'junk\nCLOUDFLARE_API_TOKEN=%s\nmore junk\n' "$PLANTED" > "$W/dirty/dump.dmp"
printf 'CLOUDFLARE_API_TOKEN=%s\n' "$PLANTED" > "$W/cache/go-build/aa/binary"

run() { OLIVARES_SCAN_ROOTS="$1" bash "$SUT" ${2:-} >"$W/out" 2>"$W/err"; echo $?; }

# (1) limpio -> rc 0
rc=$(run "$W/clean")
[ "$rc" = 0 ] && ok "a clean tree returns rc 0" || bad "a clean tree returns rc 0" "rc=$rc"

# (2) and its report LISTS what it looked at: a zero without the list is indistinguishable from not looking
grep -q "$W/clean" "$W/out" && ok "the passing report NAMES the inspected root" \
	|| bad "the passing report NAMES the inspected root"

# (3) with a secret -> rc 1 and it names the file
rc=$(run "$W/dirty")
{ [ "$rc" = 1 ] && grep -q 'dump.dmp' "$W/out"; } \
	&& ok "a planted secret returns rc 1 and names the file" \
	|| bad "a planted secret returns rc 1 and names the file" "rc=$rc"

# (4) ⛔ THE PROPERTY THAT MATTERS MOST: the value does NOT appear in any output.
if grep -q "$PLANTED" "$W/out" "$W/err"; then
	bad "the value is NEVER printed" "the script leaked the secret in its own report"
else
	ok "the value is NEVER printed"
fi

# (5) a root that does not exist is SAID, not hushed
rc=$(run "$W/no-such")
{ [ "$rc" = 2 ] && grep -q 'DOES NOT EXIST' "$W/out"; } \
	&& ok "a missing root is named and does not pass" \
	|| bad "a missing root is named and does not pass" "rc=$rc"

# (6) the caches are excluded BY DEFAULT and the exclusion is printed
rc=$(run "$W/cache")
{ [ "$rc" = 0 ] && grep -q 'path exclusions' "$W/out"; } \
	&& ok "go-build excluded by default AND the exclusion is printed" \
	|| bad "go-build excluded by default AND the exclusion is printed" "rc=$rc"

# (7) ...and --incluir-caches lifts it: if not, the exclusion would be a wall
rc=$(run "$W/cache" --incluir-caches)
[ "$rc" = 1 ] && ok "--incluir-caches removes the exclusion" || bad "--incluir-caches removes the exclusion" "rc=$rc"

# (8) an UNREADABLE root is not a green.
# ⛔ IT IS SKIPPED AS ROOT, AND SAID SO: root ignores the permission bits, so `chmod 000` does not
# make anything unreadable for it. Without this guard the case would flip on any runner that
# runs as root and the leg would kill the push of ALL boxes over a difference in the
# environment, not the tree. A case that cannot set up its condition DECLARES itself skipped; it is not
# let through as green, which is the same lie from the other side.
mkdir -p "$W/closed/inside"; printf 'x\n' > "$W/closed/inside/f"; chmod 000 "$W/closed"
if [ "$(id -u)" -eq 0 ]; then
	printf 'skip %-58s %s\n' "an unreadable root does not pass" "running as root: chmod does not restrict access"
elif [ -r "$W/closed" ]; then
	printf 'skip %-58s %s\n' "an unreadable root does not pass" "the filesystem did not apply chmod"
else
	rc=$(run "$W/closed")
	[ "$rc" != 0 ] && ok "an unreadable root does not pass" "rc=$rc" || bad "an unreadable root does not pass" "rc=$rc"
fi
chmod 755 "$W/closed" 2>/dev/null

# ⛔ (9-11) THE VALUE LABEL. It comes from a measured error: without it, two DIFFERENT values of the
# same name read as one and the report says «N files with the token» when they are two
# tokens — and that changes WHAT HAS TO BE ROTATED, which is the only decision the report feeds.
OTHER='BKIAEXAMPLE9999OTHERVALUE0987654321zyxw'
mkdir -p "$W/two"
printf 'CLOUDFLARE_API_TOKEN=%s\n' "$PLANTED" > "$W/two/a.dmp"
printf 'CLOUDFLARE_API_TOKEN=%s\n' "$PLANTED" > "$W/two/b.dmp"
printf 'CLOUDFLARE_API_TOKEN=%s\n' "$OTHER"     > "$W/two/c.dmp"
run "$W/two" >/dev/null
et_a=$(grep 'a.dmp' "$W/out" | sed -n 's/.*\[\([0-9a-f]\{12\}\)\].*/\1/p')
et_b=$(grep 'b.dmp' "$W/out" | sed -n 's/.*\[\([0-9a-f]\{12\}\)\].*/\1/p')
et_c=$(grep 'c.dmp' "$W/out" | sed -n 's/.*\[\([0-9a-f]\{12\}\)\].*/\1/p')
[ -n "$et_a" ] && ok "each finding carries a value label" "[$et_a]" || bad "each finding carries a value label"
[ -n "$et_a" ] && [ "$et_a" = "$et_b" ] && ok "the SAME value shares a label" \
	|| bad "the SAME value shares a label" "a=$et_a b=$et_b"
[ -n "$et_c" ] && [ "$et_a" != "$et_c" ] && ok "DIFFERENT values have different labels" \
	|| bad "DIFFERENT values have different labels" "a=$et_a c=$et_c"

# (12) and the label CANNOT be the value: it is a truncated sha256, it cannot be inverted
if grep -q "$OTHER" "$W/out" "$W/err"; then
	bad "the label does not reveal the value" "the second value appeared in the report"
else
	ok "the label does not reveal the value"
fi

printf '\nscan-box-secrets battery: %d passed, %d failed\n' "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ] || exit 1
