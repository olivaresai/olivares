#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Bench of a repository gate: the sealer and the reader, with their EXECUTABLE mutants.
#
# ⛔ WHY THIS FILE EXISTS, said without ornament: the first version of this batch **had no
# bench**. I published a table of results (0/7, 7/7...) in the datasheet and presented it as if it were
# a witness. The `sol max` contrast caught it (A-03): zero test files touched, zero tests that
# mention the seal. Worse: my manual runs passed **because I had left a seal by hand**
# in the tree. It is the class I myself documented tonight — «a battery that inherits its environment» —
# committed inside the fix for a freshness problem. A result that cannot be run again
# is not a witness: it is an assertion.
#
# Each mutant moves ONE single dimension, and each carries its control that it moved it.

set -uo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# ⛔ GIT ENVIRONMENT ISOLATION, and here it is no ceremony: the line below does `git init "$ENT"`.
# Git EXPORTS `GIT_DIR` to hooks from every LINKED worktree (that is, from any session in
# parallel) and `GIT_DIR` OVERRIDES `-C`: unsanitized, that `git init` initializes the LIVE repository
# and the three `git -C "$ENT" commit` on the following lines land their fixture commits on the
# branch of whoever is working.
#
# MEASURED on 2026-08-30 against a disposable repository, with this very file and without this line:
# the battery goes from 17/0 to 13/4 and the poisoned repository goes from ONE commit to THREE, with HEAD
# moved. With the line in place: 17/0 and the repository intact.
#
# ⛔ AND THE RATCHET DID NOT CATCH IT, which is the half worth knowing: `lint:git-env` passed this file
# as good —«isolates by REFUSING a poisoned environment (probed, sandbox untouched)»— because its
# damage detector looks at `core.bare` and the sandbox's `ls -A`, and neither changes when the
# only thing that happens is that commits get written into you. The next commit gives that detector eyes.
# It fails closed: not being able to isolate is «could not look», never «no need to».
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
olivares_git_env_isolate
_tmp_base="${TMPDIR:-/workspace/.olivares-tmptest}"
case "$_tmp_base" in "$ROOT" | "$ROOT"/*) _tmp_base=/workspace/.olivares-tmptest ;; esac
mkdir -p "$_tmp_base"
TMP="$(mktemp -d "$_tmp_base/ovlseal.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT
pass=0; fail=0
ok() { printf 'ok   %s\n' "$1"; pass=$((pass + 1)); }
bad() { printf 'FAIL %s\n' "$1" >&2; fail=$((fail + 1)); }

# ── fixture: a toy overlay with its origin/main, and a tree that only has what is needed ──
ENT="$TMP/ent"
git init -q "$ENT"
git -C "$ENT" -c user.email=t@t -c user.name=t commit -q --allow-empty -m one
OLD="$(git -C "$ENT" rev-parse HEAD)"
git -C "$ENT" -c user.email=t@t -c user.name=t commit -q --allow-empty -m two
NEW="$(git -C "$ENT" rev-parse HEAD)"
git -C "$ENT" update-ref refs/remotes/origin/main "$NEW"
git -C "$ENT" remote add origin "$ENT" 2>/dev/null || true

TREE="$TMP/tree"
mkdir -p "$TREE/scripts/lib"
cp "$ROOT/scripts/lib/overlay-seal.sh" "$TREE/scripts/lib/"
SEAL="$TREE/.overlay-fetch-seal"

# A toy reader: it does what the seven do — resolves the ref and demands the seal.
cat >"$TREE/scripts/check-toy-reader.sh" <<'EOF'
#!/usr/bin/env bash
set -uo pipefail
ROOT="${OLIVARES_ROOT:?}"
cannot() { echo "check-toy-reader: COULD NOT LOOK — $*" >&2; exit 2; }
ENT="${OLIVARES_ENT_DIR:?}"
. "$ROOT/scripts/lib/overlay-seal.sh" || cannot "cannot load the seal lib"
overlay_seal_require "$ENT" || cannot "$OVERLAY_SEAL_WHY"
echo "check-toy-reader: CLEAN"
EOF
chmod +x "$TREE/scripts/check-toy-reader.sh"

read_seal() { # $1 = act id that this act claims to have
	local rc=0
	OLIVARES_ROOT="$TREE" OLIVARES_ENT_DIR="$ENT" OLIVARES_ACT_ID="${1:-ACT1}" \
		OLIVARES_OVERLAY_SEAL="$SEAL" \
		bash "$TREE/scripts/check-toy-reader.sh" >"$TMP/out" 2>"$TMP/err" || rc=$?
	echo "$rc"
}
write_seal() { printf '%s\n' "$1" >"$SEAL"; }

# ── POSITIVO ───────────────────────────────────────────────────────────────────────────────────
write_seal "$(date -u +%s) ACT1 $NEW rc=0"
[ "$(read_seal ACT1)" = 0 ] && ok "positive: seal from this operation, matching ref -> compares (0)" \
	|| bad "positive case should return 0 ($(cat "$TMP/err"))"

# ── MUTANT 1 · OLD seal (moves ONLY the age) ───────────────────────────────────────────────
write_seal "$(( $(date -u +%s) - 100000 )) ACT1 $NEW rc=0"
[ "$(read_seal ACT1)" = 2 ] && ok "age mutant: an old seal returns 2" || bad "old seal should return 2"

# ── MUTANT 2 · another ACT (moves ONLY the id; age and SHA correct) ─────────────────────────────
write_seal "$(date -u +%s) ACT0 $NEW rc=0"
r="$(read_seal ACT1)"
if [ "$r" = 2 ] && grep -q 'ANOTHER act' "$TMP/err"; then
	ok "operation mutant: a FRESH seal from the previous operation returns 2 through its own check"
else
	bad "seal from another operation should return 2 through its own check ($r $(cat "$TMP/err"))"
fi

# ── MUTANT 3 · DIFFERENT ref (moves ONLY the SHA) ──────────────────────────────────────────────
write_seal "$(date -u +%s) ACT1 $OLD rc=0"
r="$(read_seal ACT1)"
if [ "$r" = 2 ] && grep -q 'does NOT describe the clone' "$TMP/err"; then
	ok "ref mutant: fresh seal from THIS operation naming another ref returns 2 through its own check"
else
	bad "different ref should return 2 through its own check ($r $(cat "$TMP/err"))"
fi

# ── MUTANT 4 · FAILED fetch sealed (moves ONLY the rc) ───────────────────────────────────────
write_seal "$(date -u +%s) ACT1 $NEW rc=128"
[ "$(read_seal ACT1)" = 2 ] && ok "rc mutant: a seal recording a failed fetch returns 2" \
	|| bad "rc!=0 should return 2"

# ── MUTANT 5 · NO seal ──────────────────────────────────────────────────────
rm -f "$SEAL"
[ "$(read_seal ACT1)" = 2 ] && ok "absence mutant: no seal returns 2" || bad "no seal should return 2"

# ── MUTANT 6 · MALFORMED seal ────────────────────────────────────────────
write_seal "this is not a seal"
[ "$(read_seal ACT1)" = 2 ] && ok "shape mutant: malformed seal returns 2" || bad "malformed seal should return 2"

# ── THE SEALER: success, and ALL failure is sealed ─────────────────────────────────────────
cp "$ROOT/scripts/fetch-overlay-seal.sh" "$TREE/scripts/"
rm -f "$SEAL"
OLIVARES_ROOT="$TREE" OLIVARES_ENT_DIR="$ENT" OLIVARES_ACT_ID=ACT1 OLIVARES_OVERLAY_SEAL="$SEAL" \
	bash "$TREE/scripts/fetch-overlay-seal.sh" >/dev/null 2>&1
if [ -s "$SEAL" ] && grep -q " ACT1 .* rc=0" "$SEAL"; then
	ok "sealer: writes a seal for this operation with rc=0"
else
	bad "sealer did not leave a valid seal ($(cat "$SEAL" 2>/dev/null))"
fi
[ "$(read_seal ACT1)" = 0 ] && ok "sealer + reader: the pair works end to end" \
	|| bad "after sealing, the reader should return 0"

# ⛔ The A-02 control: an INVALID clone cannot leave the PREVIOUS seal standing.
write_seal "$(date -u +%s) ACT1 $NEW rc=0"
OLIVARES_ROOT="$TREE" OLIVARES_ENT_DIR="$TMP/no-such" OLIVARES_ACT_ID=ACT1 \
	OLIVARES_OVERLAY_SEAL="$SEAL" bash "$TREE/scripts/fetch-overlay-seal.sh" >/dev/null 2>&1
rc=$?
if [ "$rc" = 2 ] && ! grep -q 'rc=0' "$SEAL"; then
	ok "A-02: invalid clone exits 2 and SEALS the failure (does not retain the previous good seal)"
else
	bad "A-02: previous seal survived a failure ($rc · $(cat "$SEAL"))"
fi

# ⛔ ABSENT-PATH MUTANT (A-02, second round of the contrast). Until now the bench only
# mutated the VARIABLE; if the DOC names a sibling clone and that path does not exist, the earlier version
# treated it as «not named», exited 0 and left the PREVIOUS seal standing. Naming is naming, whether it is done
# by the variable or by the document.
mkdir -p "$TREE/design"
printf 'sibling-clone-dir: no-existe-este-clon\n' >"$TREE/design/INT-12-NO-LAND-ENT58-2026-08-19.md"
write_seal "$(date -u +%s) ACT1 $NEW rc=0"
rc=0
OLIVARES_ROOT="$TREE" OLIVARES_ACT_ID=ACT1 OLIVARES_OVERLAY_SEAL="$SEAL" \
	env -u OLIVARES_ENT_DIR bash "$TREE/scripts/fetch-overlay-seal.sh" >/dev/null 2>&1 || rc=$?
if [ "$rc" = 2 ] && ! grep -q 'rc=0' "$SEAL"; then
	ok "A-02 path: missing clone NAMED BY THE DOC seals failure (does not retain the good seal)"
else
	bad "A-02 path: previous seal survived a missing path ($rc · $(cat "$SEAL"))"
fi
rm -f "$TREE/design/INT-12-NO-LAND-ENT58-2026-08-19.md"

# ⛔ REPEATED-ACT MUTANT (A-04, second round). The case that AGE does not distinguish: TWO
# consecutive acts with the SAME HEAD. If the id were derived from the commit, the first one's seal would pass as
# fresh in the second and the ref would not have been fetched again. With a nonce per run, the second
# act does NOT accept the first one's seal until it reseals.
rm -f "$SEAL"
OLIVARES_ROOT="$TREE" OLIVARES_ENT_DIR="$ENT" OLIVARES_ACT_ID="HEADX-pid1-1000" \
	OLIVARES_OVERLAY_SEAL="$SEAL" bash "$TREE/scripts/fetch-overlay-seal.sh" >/dev/null 2>&1
if [ "$(read_seal 'HEADX-pid1-1000')" = 0 ]; then
	ok "operation 1: seals and its own reader accepts it"
else
	bad "operation 1 should accept its seal"
fi
# Second act, SAME HEAD, different nonce — and without resealing.
if [ "$(read_seal 'HEADX-pid2-2000')" = 2 ]; then
	ok "operation 2 with the SAME HEAD does not inherit freshness from operation 1 (nonce, not commit)"
else
	bad "two operations with the same HEAD shared freshness: the ID is not a nonce"
fi

# And with no id in the environment, neither writer nor reader invents one.
rm -f "$SEAL"
rc=0
OLIVARES_ROOT="$TREE" OLIVARES_ENT_DIR="$ENT" OLIVARES_OVERLAY_SEAL="$SEAL" \
	env -u OLIVARES_ACT_ID bash "$TREE/scripts/fetch-overlay-seal.sh" >/dev/null 2>&1 || rc=$?
[ "$rc" = 2 ] && ok "without an operation ID, the sealer refuses (2)" || bad "without an ID, should refuse ($rc)"
write_seal "$(date -u +%s) ACT1 $NEW rc=0"
rc=0
OLIVARES_ROOT="$TREE" OLIVARES_ENT_DIR="$ENT" OLIVARES_OVERLAY_SEAL="$SEAL" \
	env -u OLIVARES_ACT_ID bash "$TREE/scripts/check-toy-reader.sh" >/dev/null 2>&1 || rc=$?
[ "$rc" = 2 ] && ok "without an operation ID, the reader refuses (2)" || bad "without an ID, the reader should refuse ($rc)"

# ⛔ INHERITED-ENVIRONMENT MUTANT (A-04, THIRD round of the contrast). This is the one that was missing and
# the one that explains why it was missing: my act mutants assigned TWO DIFFERENT IDS BY HAND, so
# they tested the READER and never the GENERATOR. With `${OLIVARES_ACT_ID:-...}` in the hook, an id
# inherited from the environment survived and two runs shared an act — and my bench came out green anyway.
# Now the REAL generator is exercised with an id already set in the environment.
. "$ROOT/scripts/lib/act-id.sh" || bad "cannot load scripts/lib/act-id.sh"
(
	export OLIVARES_ACT_ID="OLD_ACT_INHERITED"
	id1="$(olivares_nuevo_act_id)"
	id2="$(olivares_nuevo_act_id)"
	[ "$id1" != "OLD_ACT_INHERITED" ] || exit 11
	[ "$id2" != "OLD_ACT_INHERITED" ] || exit 12
	[ "$id1" != "$id2" ] || exit 13
)
case $? in
0) ok "A-04 environment: generator IGNORES the inherited ID and does not repeat across runs" ;;
11 | 12) bad "A-04 environment: generator returned the INHERITED ID" ;;
13) bad "A-04 environment: consecutive runs returned the SAME ID (not a nonce)" ;;
*) bad "A-04 environment: could not exercise the generator" ;;
esac

# And the consequence that really matters: with two distinct run ids, the second does NOT inherit
# the freshness of the first even if the HEAD is the same.
rm -f "$SEAL"
_i1="$(olivares_nuevo_act_id)"; _i2="$(olivares_nuevo_act_id)"
OLIVARES_ROOT="$TREE" OLIVARES_ENT_DIR="$ENT" OLIVARES_ACT_ID="$_i1" \
	OLIVARES_OVERLAY_SEAL="$SEAL" bash "$TREE/scripts/fetch-overlay-seal.sh" >/dev/null 2>&1
if [ "$(read_seal "$_i1")" = 0 ] && [ "$(read_seal "$_i2")" = 2 ]; then
	ok "A-04 environment: run 2 does not inherit freshness from run 1 (generator IDs)"
else
	bad "A-04 environment: two generator runs shared freshness"
fi

echo
echo "test-overlay-seal: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
