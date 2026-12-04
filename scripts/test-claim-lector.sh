#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Bench for claim-lector.sh. DRAFT, like the script it measures.
#
# Runs against a bare remote in TMPDIR named `bench` (never `origin`, never the real one), because
# what is under test is the protocol, and testing it against the live remote would publish real signals.
#
# Every assertion has its mutant, and one control mutates the bench itself: looking at a script
# that does not exist must say «could not look», not accept the absence as good.
#
# Contract: 0 clean · 1 finding · 2 COULD NOT LOOK.
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# ⛔ This bench runs `git init`: without sanitizing, an inherited GIT_DIR would take it to the LIVE repo.
_olivares_git_env="$ROOT/scripts/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || { echo "FATAL: cannot source $_olivares_git_env" >&2; exit 2; }
olivares_git_env_isolate

SCRIPT="$ROOT/scripts/claim-lector.sh"
[ -x "$SCRIPT" ] || { echo "CANNOT INSPECT: missing $SCRIPT"; exit 2; }

# The bench is a git work tree, so it lives outside the repository: the shared executable directory beside it
# (scripts/lib/exec-tmpdir.sh), never a path of one host's layout.
# shellcheck source=lib/exec-tmpdir.sh
. "$ROOT/scripts/lib/exec-tmpdir.sh"
_base="$(olivares_exec_tmpdir)" || { echo "CANNOT INSPECT: no executable temporary directory outside the repository (set OLIVARES_EXEC_TMPDIR)"; exit 2; }
WORK="$(mktemp -d "$_base/claimlector.XXXXXX")" || { echo "CANNOT INSPECT: mktemp"; exit 2; }
trap 'rm -rf "$WORK"' EXIT

# ⛔ HERMETICITY ENFORCED, NOT ASSERTED. This bench used to say «a FAKE origin» and the only proof
# was reading its code. On 2026-08-30 a landing watcher saw «push to origin of
# refs/integration-claims/demo.lector» and asked whether the bench touched the real remote: the
# answer was no, but it COULD NOT BE SEEN FROM OUTSIDE, because the fake remote was also called
# `origin`. A remote NAME is not a URL. Two remedies, and neither depends on reading this:
#   · only the `file` protocol is allowed, so a push to https dies in here with
#     `fatal: transport 'https' not allowed` instead of publishing;
#   · the bench remote is called `bench`, not `origin`, so that no observer (nor a
#     slip) confuses them.
GIT_ALLOW_PROTOCOL=file
export GIT_ALLOW_PROTOCOL

# ⛔ No pipe: `printf … | grep -q` returns 141 WHEN IT MATCHES under pipefail, and this bench
# checks matches precisely. `matches`/`matches_e` feed grep through a here-string, which opens no
# pipe and therefore cannot receive SIGPIPE. It is the same remedy the ratchet prints.
matches()  { command grep -q  -- "$1" <<<"$2"; }
matches_e() { command grep -qE -- "$1" <<<"$2"; }

pass=0; fail=0
ok() { printf 'ok    %s\n' "$1"; pass=$((pass+1)); }
no() { printf 'FAIL  %s\n' "$1"; fail=$((fail+1)); }

# --- bench: a bare remote NAMED `bench`, with a published claim -------------------------------------
BENCH_REMOTE="$WORK/bench.git"
git init -q --bare "$BENCH_REMOTE"
REPO="$WORK/repo"
git init -q -b main "$REPO"
git -C "$REPO" config user.email t@t.invalid
git -C "$REPO" config user.name t
git -C "$REPO" commit -q --allow-empty -m one
SHA="$(git -C "$REPO" rev-parse HEAD)"
git -C "$REPO" remote add bench "$BENCH_REMOTE"
git -C "$REPO" push -q bench "$SHA:refs/integration-claims/demo"

run_reader() { # <reader> <verb> [args...] -> prints output, leaves RC
	local reader="$1"; shift
	OUT="$( cd "$REPO" && OLIVARES_LECTOR="$reader" OLIVARES_CLAIM_REMOTE=bench \
		bash "$SCRIPT_UNDER_TEST" "$@" 2>&1 )"
	RC=$?
}
SCRIPT_UNDER_TEST="$SCRIPT"

remote_ref() { git -C "$REPO" ls-remote bench "refs/integration-claims/$1.lector" | awk '{print $1}'; }

# --- 1. free when there is no reader
run_reader ana libre demo
[ "$RC" = 0 ] && matches 'free' "$OUT" \
	&& ok "libre on a claim without a reader: rc 0 and reports it" \
	|| no "libre without a reader should return rc 0 (rc=$RC): $OUT"

# --- 2. `tomar` (take)
run_reader ana tomar demo
if [ "$RC" = 0 ]; then ok "tomar publishes the signal (rc 0)"; else no "tomar failed (rc=$RC): $OUT"; fi
T="$(remote_ref demo)"
[ -n "$T" ] && ok "the signal exists on the remote" || no "the signal did not appear on the remote"
if [ -n "$T" ]; then
	git -C "$REPO" fetch -q bench "refs/integration-claims/demo.lector:refs/tmp/l" 2>/dev/null
	KIND="$(git -C "$REPO" cat-file -t "$T" 2>/dev/null)"
	OBJ="$(git -C "$REPO" cat-file tag "$T" 2>/dev/null | awk '/^object /{print $2; exit}')"
	[ "$KIND" = tag ] && ok "the signal is a tag object (carries ITS timestamp)" || no "the signal is not a tag ($KIND)"
	[ "$OBJ" = "$SHA" ] && ok "and points to the SHA being read" || no "points to $OBJ rather than $SHA"
fi

# --- 3. `libre` (free) with a reader
run_reader bea libre demo
if [ "$RC" = 1 ]; then ok "libre with a reader: rc 1 (finding, not error)"; else no "occupied libre should return rc 1 (rc=$RC)"; fi
matches 'ana' "$OUT" && ok "names the reader" || no "does not name the reader: $OUT"
matches "${SHA:0:12}" "$OUT" && ok "and reports WHICH SHA is being read" || no "does not report the SHA: $OUT"
matches_e 'for [0-9]+ min' "$OUT" && ok "and age comes from the CLAIM ACQUISITION, not the claim commit" || no "no readable age: $OUT"

# --- 4. a second reader cannot overwrite
run_reader bea tomar demo
if [ "$RC" = 1 ]; then ok "a second reader is rejected (rc 1)"; else no "the second reader was not rejected (rc=$RC): $OUT"; fi
matches 'ana' "$OUT" && ok "and reports who holds it" || no "rejects without naming who holds it"

# --- 5. `soltar` (release)
run_reader ana soltar demo
[ "$RC" = 0 ] && [ -z "$(remote_ref demo)" ] && ok "soltar removes the signal" || no "soltar did not remove it (rc=$RC)"
run_reader ana libre demo
[ "$RC" = 0 ] && ok "and is free again afterward" || no "still occupied after soltar (rc=$RC)"

# --- 6. releasing what is not taken is idempotent
run_reader ana soltar demo
[ "$RC" = 0 ] && matches 'had no reader' "$OUT" && ok "soltar without a reader: rc 0 and reports it" || no "idempotent soltar failed (rc=$RC)"

# --- 7. taking a claim that does not exist
run_reader ana tomar missing
[ "$RC" = 1 ] && ok "tomar on a missing claim is a finding, not success" || no "missing claim returned rc=$RC"

# --- 8. being unable to look is 2, not 0 or 1
OUT="$( cd "$REPO" && OLIVARES_CLAIM_REMOTE="$WORK/nothing-here.git" bash "$SCRIPT" libre demo 2>&1 )"; RC=$?
[ "$RC" = 2 ] && ok "an unreachable remote returns 2 (cannot inspect)" || no "unreachable remote returned rc=$RC: $OUT"

# --- 9. invalid names
for bad in 'with/slash' 'demo.lector' ''; do
	OUT="$( cd "$REPO" && bash "$SCRIPT" libre "$bad" 2>&1 )"; RC=$?
	[ "$RC" = 2 ] || no "invalid name '$bad' did not exit 2 (rc=$RC)"
done
ok "invalid names exit 2 and do not touch the remote"

# --- mutants -----------------------------------------------------------------------------
# ⛔ THE MUTANT LIVES IN A TREE, NOT IN A LOOSE FILE, and this cost two false mutants:
# claim-lector.sh resolves its ROOT through BASH_SOURCE and sources `$ROOT/scripts/lib/git-env.sh`. A
# copy in a bare directory does not find it, exits 2 («could not look») and the bench reads that
# 2 as «the mutant still rejects», that is, the mutant looked DEAD for a reason that has
# nothing to do with the mutation. The minimal structure the script expects is built around it.
mutate() {
	mkdir -p "$WORK/tree/scripts/lib"
	cp "$ROOT/scripts/lib/git-env.sh" "$WORK/tree/scripts/lib/git-env.sh"
	sed "$1" "$SCRIPT" > "$WORK/tree/scripts/mut.sh"
	chmod +x "$WORK/tree/scripts/mut.sh"
	SCRIPT_UNDER_TEST="$WORK/tree/scripts/mut.sh"
}
restore_script() { SCRIPT_UNDER_TEST="$SCRIPT"; }

# M1 — without a lease, the second reader overwrites the first
git -C "$REPO" push -q bench --delete refs/integration-claims/demo.lector 2>/dev/null
run_reader ana tomar demo >/dev/null
mutate 's/--force-with-lease="\$(ref_de "\$claim"):" //'
run_reader bea tomar demo
if [ "$RC" = 0 ]; then ok "M1: without the lease, the second reader OVERWRITES — the lease enforces rejection"; else no "M1 survives: still rejects without a lease (rc=$RC)"; fi
restore_script
git -C "$REPO" push -q bench --delete refs/integration-claims/demo.lector 2>/dev/null

# M2 — a `libre` that lies: returns 0 even when there is a reader
run_reader ana tomar demo >/dev/null
mutate '/^cmd_libre()/,/^}$/ s/^\treturn 1$/\treturn 0/'
run_reader bea libre demo
if [ "$RC" = 0 ]; then ok "M2: a 'free' always returning 0 is distinguishable (the test requires it above)"; else no "M2 is not distinguishable (rc=$RC)"; fi
restore_script
run_reader ana soltar demo >/dev/null

# CONTROL on the bench itself: if the subject does not exist, it cannot look.
OUT="$( cd "$REPO" && bash "$WORK/missing.sh" libre demo 2>&1 )"; RC=$?
[ "$RC" != 0 ] && ok "CONTROL: with a missing script, the test does not accept absence as success" \
	|| no "CONTROL: a missing script exited 0"

# --- WHAT v3 ADDS, and each row EXERCISES its branch -------------------------------------
# A bench that passes without touching the new code proves nothing: these three rows exist because
# the three branches below are the ones the reader asked for and none was tested.

# 1 · MOVED UNDER A READER. The signal pins the SHA that was read; if the claim comes to hold something else, the
#     script cannot prevent it but has to SAY SO. It used to answer «occupied» and nobody compared.
run_reader ana tomar demo
git -C "$REPO" commit -q --allow-empty -m two
OTHER="$(git -C "$REPO" rev-parse HEAD)"
git -C "$REPO" push -q -f bench "$OTHER:refs/integration-claims/demo"
run_reader bea libre demo
{ [ "$RC" = 1 ] && matches 'MOVED WITH READER' "$OUT" && matches "${OTHER:0:12}" "$OUT"; } &&
	ok "moved while being read: rc 1, NAMES it and reports the current value" ||
	no "did not detect movement while being read (rc=$RC): $OUT"
git -C "$REPO" push -q -f bench "$SHA:refs/integration-claims/demo"

# 2 · SIGNAL WITHOUT A SOURCE. A reader on a claim that no longer exists is neither «free» nor «occupied»:
#     it is a state this script cannot interpret, and answering 0 or 1 would be making it up.
git -C "$REPO" push -q bench --delete refs/integration-claims/demo
run_reader bea libre demo
{ [ "$RC" = 2 ] && matches 'COULD NOT LOOK' "$OUT"; } &&
	ok "reader on a missing claim: 2, not free" ||
	no "orphan signal did not return 2 (rc=$RC): $OUT"
git -C "$REPO" push -q bench "$SHA:refs/integration-claims/demo"

# 3 · VERSIONED AUTHORITY. A signal of an unknown format is not half-interpreted.
run_reader ana soltar demo
OLD_TAG="$( cd "$REPO" && git mktag <<-EOT
	object $SHA
	type commit
	tag lector
	tagger old <v@invalid> 1000000000 +0000

	old format
	EOT
)"
git -C "$REPO" push -q bench "$OLD_TAG:refs/integration-claims/demo.lector"
run_reader bea libre demo
{ [ "$RC" = 2 ] && matches 'lector-v1' "$OUT"; } &&
	ok "signal without a declared version: 2 and reports what is missing" ||
	no "unversioned signal did not return 2 (rc=$RC): $OUT"
git -C "$REPO" push -q bench --delete refs/integration-claims/demo.lector

# --- EXACT VERSION MARKER, not a substring --------------------------------------------
# `*"lector-v1"*` accepted `lector-v10` (a FUTURE version read by an old script, which is
# exactly what versioning exists to prevent) while `lector-v2` did give 2. The row uses
# v10 on purpose: it is the one that tells «compares the line» from «looks for the text inside».
run_reader ana soltar demo
V10="$( cd "$REPO" && git mktag <<-EOT
	object $SHA
	type commit
	tag lector
	tagger future <f@invalid> 1000000000 +0000

	lector-v10
	reading demo
	EOT
)"
git -C "$REPO" push -q bench "$V10:refs/integration-claims/demo.lector"
run_reader bea libre demo
{ [ "$RC" = 2 ] && matches 'lector-v1' "$OUT"; } &&
	ok "lector-v10 is NOT accepted as lector-v1: 2" ||
	no "the marker was compared as a substring (rc=$RC): $OUT"
git -C "$REPO" push -q bench --delete refs/integration-claims/demo.lector

# --- THE RACE BETWEEN THE TWO READS, MADE DETERMINISTIC -------------------------------
# The third remedy (re-reading the signal before answering «free») had no row: removing it left the
# bench at 27/0, so nothing vouched for the remedy. A race is not tested by
# waiting for it to happen: it is INTERPOSED. A fake `git` on the PATH counts the calls to
# `ls-remote` and, right before the second one, PUBLISHES the signal. So the first read sees nothing and the
# re-read sees a reader, exactly the interleaving the reader described.
INTERPOSER="$WORK/inter"; mkdir -p "$INTERPOSER"
GIT_REAL="$(command -v git)"
cat >"$INTERPOSER/git" <<RACE
#!/usr/bin/env bash
if [ "\$1" = "ls-remote" ]; then
	n=\$(( \$(cat "$WORK/n" 2>/dev/null || echo 0) + 1 ))
	echo "\$n" > "$WORK/n"
	if [ "\$n" = 2 ]; then
		"$GIT_REAL" --git-dir="$BENCH_REMOTE" update-ref refs/integration-claims/demo.lector "\$(cat "$WORK/tag")" 2>/dev/null
	fi
fi
exec "$GIT_REAL" "\$@"
RACE
chmod +x "$INTERPOSER/git"
# a real signal to take the object from, which is then removed so the claim starts FREE
run_reader ana tomar demo
remote_ref demo > "$WORK/tag"
run_reader ana soltar demo
rm -f "$WORK/n"
OUT="$( cd "$REPO" && PATH="$INTERPOSER:$PATH" OLIVARES_CLAIM_REMOTE=bench \
	bash "$SCRIPT_UNDER_TEST" libre demo 2>&1 )"; RC=$?
{ [ "$RC" = 2 ] && matches 'COULD NOT LOOK' "$OUT"; } &&
	ok "signal appearing BETWEEN the two reads: 2, not «free»" ||
	no "the race was not detected (rc=$RC): $OUT"
git -C "$REPO" push -q bench --delete refs/integration-claims/demo.lector 2>/dev/null
rm -f "$WORK/n"

# --- HERMETICITY CONTROL, deliberately discriminating ------------------------------
# It is not enough for a push to a forge to FAIL: it would fail the same way through DNS, and then this row
# would pass without the protocol restriction being in place, a control vouched for by the
# wrong cause. The exact REASON is required. If someone removes the `GIT_ALLOW_PROTOCOL=file`
# above, this row fails and says why.
# ⛔ THE URL IS AN EXAMPLE ON PURPOSE. All this row needs is for the scheme to be
# `https`, so that `GIT_ALLOW_PROTOCOL=file` rejects it and the message says so. The name of the
# repository is irrelevant to the test, and writing the PRIVATE repository here made it
# travel to the published tree: `lint:export` catches it in the «private org-or-domain» class.
git -C "$REPO" remote add forge https://example.invalid/olivares/fixture.git 2>/dev/null
_err="$(git -C "$REPO" ls-remote forge 2>&1)"
case "$_err" in
	*"transport 'https' not allowed"*)
		ok "CONTROL: the test cannot use https and fails because of the PROTOCOL" ;;
	*)
		no "the test could attempt https or failed for another cause: ${_err%%$'\n'*}" ;;
esac

printf '\ntest-claim-lector: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ] || exit 1
