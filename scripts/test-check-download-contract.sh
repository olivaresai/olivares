#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# The battery of check-download-contract.sh.
#
# ⛔ THE CASE THAT JUSTIFIES THE GATE IS 3, not 2. Changing the versioned file and seeing red only
# proves that it compares something. What has to be proven is that it **regenerates from the SOURCE**: if a
# slug is added to sets.ts and the gate stays green, the exported contract can fall short without anyone
# noticing — which is literally the episode that `sets.ts:24-25` narrates (17 instead of 33, with the test
# green, because it checked agreement against its own copy).
set -uo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
pass=0; fail=0
ok()  { printf 'ok    %-56s %s\n' "$1" "${2:-}"; pass=$((pass+1)); }
bad() { printf 'FAIL  %-56s %s\n' "$1" "${2:-}"; fail=$((fail+1)); }

W="$(mktemp -d "${TMPDIR:-/var/tmp}/dlcbat.XXXXXX")" || { echo "no scratch directory"; exit 2; }
trap 'rm -rf "$W"' EXIT
D=commercial/license-worker/src/download

stage() {
	rm -rf "$W/t"; mkdir -p "$W/t/scripts" "$W/t/ci" "$W/t/$D"
	for par in \
		"scripts/render-download-contract.sh:$W/t/scripts/render-download-contract.sh" \
		"scripts/check-download-contract.sh:$W/t/scripts/check-download-contract.sh" \
		"ci/download-contract.txt:$W/t/ci/download-contract.txt" \
		"$D/artifacts.ts:$W/t/$D/artifacts.ts" \
		"$D/sets.ts:$W/t/$D/sets.ts"; do
		s="$ROOT/${par%%:*}"; d="${par#*:}"
		cp "$s" "$d" 2>/dev/null || { echo "test-check-download-contract: COULD NOT LOOK — could not copy $s" >&2; exit 2; }
		[ -s "$d" ] || { echo "test-check-download-contract: COULD NOT LOOK — $d is empty" >&2; exit 2; }
	done
	chmod +x "$W/t/scripts/"*.sh
}
run_gate() { ( cd "$W/t" && OLIVARES_ROOT="$W/t" bash scripts/check-download-contract.sh >"$W/out" 2>&1 ); echo $?; }

# 1 · NO-FIRE
stage; rc="$(run_gate)"
[ "$rc" = 0 ] && ok "no-fire: the up-to-date contract is clean" "rc=$rc" \
              || { bad "no-fire: expected 0" "rc=$rc"; sed 's/^/       /' "$W/out" | head -4; }

# 2 · the VERSIONED file tampered with -> red
stage
sed -i 's/^artifact_basename_prefix=.*/artifact_basename_prefix=manipulado/' "$W/t/ci/download-contract.txt"
rc="$(run_gate)"
{ [ "$rc" = 1 ] && grep -q 'MISMATCH' "$W/out"; } \
  && ok "tampered file -> red" "rc=$rc" \
  || { bad "tampered file: expected 1" "rc=$rc"; sed 's/^/       /' "$W/out" | head -3; }

# 3 · ⛔ THE SOURCE changes and the contract does not: it HAS to come out red.
stage
python3 - "$W/t/$D/sets.ts" <<'PY'
import sys
p = sys.argv[1]; s = open(p, encoding="utf-8").read()
a = 'export const ALLOWED_SET_SLUGS: ReadonlySet<string> = new Set([\n'
assert s.count(a) == 1, "ALLOWED_SET_SLUGS anchor is not unique"
open(p, "w", encoding="utf-8").write(s.replace(a, a + '  "biz+nuevo",\n', 1))
PY
rc="$(run_gate)"
{ [ "$rc" = 1 ] && grep -q 'biz+nuevo' "$W/out"; } \
  && ok "SOURCE changes -> red, and names the new slug" "rc=$rc" \
  || { bad "source changed but the gate missed it: compares against its own copy" "rc=$rc"; sed 's/^/       /' "$W/out" | head -5; }

# 4 · without the source -> 2, never 0
stage; rm -f "$W/t/$D/sets.ts"; rc="$(run_gate)"
[ "$rc" = 2 ] && ok "missing source: 2, not a vacuous pass" "rc=$rc" \
              || { bad "missing source: expected 2" "rc=$rc"; sed 's/^/       /' "$W/out" | head -3; }

# 5 · without the exported contract -> 2 (the mirror could not check anything)
stage; rm -f "$W/t/ci/download-contract.txt"; rc="$(run_gate)"
[ "$rc" = 2 ] && ok "missing exported contract: 2" "rc=$rc" \
              || { bad "missing contract: expected 2" "rc=$rc"; }

# 6 · the FOURTH fact carries weight: if `artifactFilename` changes shape, it is red.
#     Without this case, `artifact_filename_shape` could be badly derived and nobody would find out
#     —it is the fact that `check-set-producer.sh` requires to certify the name of the tarball.
stage
python3 - "$W/t/$D/artifacts.ts" <<'PY2'
import sys
p=sys.argv[1]; s=open(p,encoding="utf-8").read()
a="${ARTIFACT_BASENAME_PREFIX}_${version}_${os}_${arch}.tar.gz"
assert s.count(a)==1, "filename literal is not unique"
open(p,"w",encoding="utf-8").write(s.replace(a, a.replace(".tar.gz",".tgz"), 1))
PY2
rc="$(run_gate)"
{ [ "$rc" = 1 ] && grep -q 'tgz' "$W/out"; } \
  && ok "artifactFilename changes -> red, and names the new shape" "rc=$rc" \
  || { bad "tarball name changed but the gate missed it" "rc=$rc"; sed 's/^/       /' "$W/out" | head -5; }

# 7 and 8 · THE COMPLETENESS GUARD, which is what makes the contract trustworthy. The mirror does not have the
#          source: it cannot check that the list arrives COMPLETE, it can only believe it. If the renderer
#          emits in silence what its parser understood, the short list travels and the mirror's
#          producer builds one set fewer IN GREEN. These two cases demand 2, never a short 0.
# The declared count is read from the staged block, not written here: a slug added to sets.ts
# must not turn this case red while the guard itself still works.
stage
declared="$(sed -n '/^export const ALLOWED_SET_SLUGS/,/^]);/p' "$W/t/$D/sets.ts" | sed -e '1d' -e '$d' |
	grep -vE '^[[:space:]]*(//|/\*|\*|$)' | grep -c '[^[:space:]]')"
sed -i 's/"biz+reg",/"biz+reg2",/' "$W/t/$D/sets.ts"; rc="$(run_gate)"
{ [ "$rc" = 2 ] && grep -q "declares $declared " "$W/out"; } \
  && ok "unreadable slug -> 2, not a SHORT contract passing" "rc=$rc" \
  || { bad "unreadable slug should return 2 and name the count" "rc=$rc"; sed 's/^/       /' "$W/out" | head -4; }

stage; sed -i "s/ADDON_CODES = \[\"airs\"/ADDON_CODES = ['airs'/" "$W/t/$D/sets.ts"; rc="$(run_gate)"
{ [ "$rc" = 2 ] && grep -q 'ADDON_CODES declares' "$W/out"; } \
  && ok "unreadable add-on -> 2 (its tag would be missing in ALL builds)" "rc=$rc" \
  || { bad "unreadable add-on should return 2" "rc=$rc"; sed 's/^/       /' "$W/out" | head -4; }

# 9 to 11 · THE ENGINEER CODE travels too: the mirror's set-sku-matrix.sh
#          reads it to accept the Engineer slug, which is neither the base nor an add-on. It comes from
#          sets.ts like every other fact: a changed code is red and named, a missing one is 2.
stage; sed -i 's/^export const ENGINEER_CODE = "eng";/export const ENGINEER_CODE = "engx";/' "$W/t/$D/sets.ts"
sed -i 's/^  "eng",$/  "engx",/' "$W/t/$D/sets.ts"; rc="$(run_gate)"
{ [ "$rc" = 1 ] && grep -q '^ *+engineer_code=engx$' "$W/out"; } \
  && ok "ENGINEER_CODE changes -> red, and names the new code" "rc=$rc" \
  || { bad "engineer code changed but the gate missed it" "rc=$rc"; sed 's/^/       /' "$W/out" | head -5; }

stage; sed -i 's/^export const ENGINEER_CODE = "eng";/export const ENGINEER_CODE = "engx";/' "$W/t/$D/sets.ts"; rc="$(run_gate)"
{ [ "$rc" = 2 ] && grep -q 'is not in ALLOWED_SET_SLUGS' "$W/out"; } \
  && ok "ENGINEER_CODE outside the slugs -> 2" "rc=$rc" \
  || { bad "an Engineer code the gate does not serve should return 2" "rc=$rc"; sed 's/^/       /' "$W/out" | head -4; }

stage; sed -i '/^export const ENGINEER_CODE = /d' "$W/t/$D/sets.ts"; rc="$(run_gate)"
{ [ "$rc" = 2 ] && grep -q 'ENGINEER_CODE' "$W/out"; } \
  && ok "missing ENGINEER_CODE -> 2, never a contract without it" "rc=$rc" \
  || { bad "missing ENGINEER_CODE should return 2" "rc=$rc"; sed 's/^/       /' "$W/out" | head -4; }

printf '\ncheck-download-contract selftest: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
