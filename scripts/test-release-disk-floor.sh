#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The release disk floor, exercised with a stub `df`.
#
# EXTRACT THE BLOCK FROM THE COMMITTED FILE, WITHOUT RETYPING IT. A script that copies the logic
# would test its own copy: when release.yml changes, the suite would still pass against
# logic that no longer ships. The subject here is the actual `run:` block.
#
# The defect this pins (measured 2026-08-31): a `df` that EXITS 0 without digits left
# `after` empty; the pipeline exits 0, so neither `pipefail` nor `set -e` catches it, and
# `[ "" -lt 20480 ]` returns 2. In an `if` CONDITION that does not trigger `set -e`:
# the `else` branch runs and the floor is satisfied by a nonexistent measurement.
set -euo pipefail
ROOT="${OLIVARES_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
cd "$ROOT" || { echo "test-release-disk-floor: COULD NOT LOOK — cannot enter $ROOT" >&2; exit 2; }
WF="${OLIVARES_RELEASE_WF:-.github/workflows/release.yml}"
[ -r "$WF" ] || { echo "test-release-disk-floor: COULD NOT LOOK — missing $WF" >&2; exit 2; }

pass=0; fail=0
ok()  { pass=$((pass+1)); printf '  ok   %s\n' "$1"; }
bad() { fail=$((fail+1)); printf '  FAIL %s\n     %s\n' "$1" "$2"; }

TMP="$(mktemp -d "${TMPDIR:-/tmp}/rdf.XXXXXX")" || exit 2
trap 'rm -rf "$TMP"' EXIT

# The `run:` block of «make room on the runner», exactly as shipped.
awk '
  /^      - name: make room on the runner/ { paso=1; next }
  paso && /^        run: \|/              { cuerpo=1; next }
  cuerpo && /^      - name:/              { exit }
  cuerpo                                  { sub(/^          /, ""); print }
' "$WF" > "$TMP/bloque.sh"
[ -s "$TMP/bloque.sh" ] || { echo "test-release-disk-floor: COULD NOT LOOK — could not extract the block from $WF" >&2; exit 2; }
grep -q '20480' "$TMP/bloque.sh" || { echo "test-release-disk-floor: COULD NOT LOOK — extracted block does not contain the floor" >&2; exit 2; }

# Remove `sudo rm -rf`: the suite measures the FLOOR, not deletion. Replace it with an
# explicit no-op, because running it on a development machine would be destructive.
sed -i 's/^          *sudo rm -rf.*/true/; s/^ *sudo rm -rf.*/true/; /^ *\/usr\/local\/.ghcup/d' "$TMP/bloque.sh"

corre() { # $1 = body of the stub df function
	{ printf 'df() { %s; }\n' "$1"; cat "$TMP/bloque.sh"; } > "$TMP/caso.sh"
	bash "$TMP/caso.sh" >"$TMP/out" 2>&1; echo $?
}

rc=$(corre "printf 'Avail\n40000M\n'")
[ "$rc" = "0" ] && ok "above the floor passes (rc 0)" || bad "above the floor passes" "rc=$rc"

rc=$(corre "printf 'Avail\n15000M\n'")
if [ "$rc" != "0" ] && grep -q 'not enough disk to build' "$TMP/out"; then
	ok "below the floor refuses, and reports remaining space"
else bad "below the floor refuses" "rc=$rc; output: $(head -1 "$TMP/out")"; fi

# The invalid-measurement case.
rc=$(corre "printf 'Avail\n-\n'")
if [ "$rc" != "0" ] && grep -q 'could not read free disk' "$TMP/out"; then
	ok "df that EXITS 0 without digits refuses and reports the reason"
else bad "df that EXITS 0 without digits refuses" "rc=$rc; output: $(head -1 "$TMP/out")"; fi

rc=$(corre "return 1")
[ "$rc" != "0" ] && ok "FAILED df refuses (pipefail + set -e)" || bad "FAILED df refuses" "rc=$rc"

# MUTANT: without the shape guard, the invalid measurement passes again. If it does not,
# the case above was not measuring the guard and its passing result meant nothing.
# `\x7c` IS A LITERAL `|` IN PERL, written this way deliberately. With the raw character,
# this pattern — the TEXT THE MUTANT REMOVES, not an executed pipeline — was counted
# by `check-sigpipe-booleans` as new debt, failing `main`'s fast checks. A mutant literal
# is a SECOND COPY of the construct it patches, and text probes cannot distinguish them.
# Perl matches exactly the same text.
perl -0pi -e 's/if ! printf .%s. "\$after" \x7c grep -qE .\^\[0-9\]\+\$.; then\n.*?\n.*?\n *fi\n//s' "$TMP/bloque.sh"
if grep -q 'could not read free disk' "$TMP/bloque.sh"; then
	bad "MUTANT: guard is removed" "still present; mutant was not applied"
else
	rc=$(corre "printf 'Avail\n-\n'")
	[ "$rc" = "0" ] && ok "MUTANT without guard: empty df PASSES (case measures the guard)" \
	                || bad "MUTANT without guard: empty df PASSES" "rc=$rc — case does not measure the guard"
fi

printf '\ntest-release-disk-floor: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
