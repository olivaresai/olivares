#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Suite for scripts/check-claim-safety.sh. It builds its commits with plumbing in its OWN disposable
# repository: the repository it is invoked from receives no objects, indexes or refs (v4).
set -u

# ⛔ THE AMBIENT GIT ENVIRONMENT OVERRIDES `-C` AND THE cwd. With `GIT_DIR` exported (and git exports it
# from ANY linked worktree, that is, from any parallel session) the disposable
# repositories of this suite would be steered to the LIVE repository. Measured on
# 2026-08-06: it left PR #526's branch pointing at a fixture commit. It fails closed: a
# missing sanitizer is «could not isolate», never «no need to isolate».
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
# ⛔ THE SUBJECT AND THE SUITE ITSELF ARE PINNED BY ABSOLUTE PATH BEFORE LEAVING THE REPOSITORY THAT
# INVOKES THEM: the suite works inside its disposable repository (below) and a relative path would stop
# naming the script under test once the cwd changes. `SUT` keeps its semantics (relative to the cwd of whoever
# invokes it, `scripts/check-claim-safety.sh` by default); it only stops depending on the cwd afterwards.
SUT="${SUT:-scripts/check-claim-safety.sh}"
case "$SUT" in /*) ;; *) SUT="$PWD/$SUT" ;; esac
[ -r "$SUT" ] || { echo "FATAL: cannot read the subject $SUT" >&2; exit 2; }
SUITE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/$(basename -- "${BASH_SOURCE[0]:-$0}")"

# ⛔ THE PROTECTED PREFIX IS SET HERE, AND IT IS NOT COSMETIC. The suite used to build its fixtures under the
# SUT's DEFAULT value, that is, writing the real path of this repo's mailboxes as a literal.
# `lint:export-closure` catches that (rightly: that path does NOT travel in the published tree, so an
# exported script would name it without it existing) and turned the leg RED for all boxes on 2026-08-30.
#
# Setting it also has a value the previous version lacked: by passing its OWN prefix, this
# suite now tests that `OLIVARES_CLAIM_PROTECTED` is HONORED. Before, it only exercised the default.
PROTECTED_FIXTURE="test-mailboxes/"
export OLIVARES_CLAIM_PROTECTED="$PROTECTED_FIXTURE"
PASS=0; FAIL=0
TMP=$(mktemp -d "${TMPDIR:-/tmp}/tcs.XXXXXX") || exit 2
trap 'rm -rf "$TMP"' EXIT
# The mutants are copies of the subject inside `$TMP`, and the subject loads `<its directory>/lib/git-env.sh`:
# without this link a mutant would exit 2 for not finding the library BEFORE reaching the mutated line.
ln -s "$(dirname -- "$SUT")/lib" "$TMP/lib" || exit 2

# ⛔ THE FIXTURES LIVE IN A DISPOSABLE REPOSITORY, NOT IN THE ONE THAT INVOKES THEM. Until 2026-09-11
# this suite (the hook's leg) built blobs, trees, indexes and commits with plumbing IN THE
# REPOSITORY IT WAS RUN FROM: measured by invoking it from a laboratory repository, its
# files under `objects/` went from 2 to 43 in a single pass, and nothing reached them afterwards. The
# sanitizer above goes first; the repository is created under `$TMP` and the suite ENTERS it. If git
# did not resolve THAT repository from inside, it is 2 before the first fixture, not an attempt.
REPO="$TMP/repo"
enter_disposable_repo(){
  git init -q "$REPO" >/dev/null 2>&1 || return 1
  CDPATH= cd -- "$REPO" || return 1
  [ "$(CDPATH= cd -- "$(git rev-parse --absolute-git-dir 2>/dev/null)" 2>/dev/null && pwd -P)" = \
    "$(CDPATH= cd -- "$REPO/.git" && pwd -P)" ] || return 1
  git config user.email suite@example.invalid && git config user.name suite && git config commit.gpgsign false; }
enter_disposable_repo || { echo "FATAL: could not enter the disposable repository $REPO" >&2; exit 2; }
check(){ local n="$1" e="$2" g="$3"
  if [ "$e" = "$g" ]; then PASS=$((PASS+1)); printf 'ok   %-64s %s\n' "$n" "$g"
  else FAIL=$((FAIL+1)); printf 'FAIL %s expected [%s], got [%s]\n' "$n" "$e" "$g"; fi; }

# --- build: a commit from a path=content map, without touching refs ---
mk(){ local parent="$1"; shift
  local idx="$TMP/idx.$$"; rm -f "$idx"
  if [ -n "$parent" ]; then GIT_INDEX_FILE="$idx" git read-tree "$parent"; fi
  local pair path body blob
  for pair in "$@"; do
    path="${pair%%=*}"; body="${pair#*=}"
    blob=$(printf '%s\n' "$body" | git hash-object -w --stdin)
    GIT_INDEX_FILE="$idx" git update-index --add --cacheinfo 100644,"$blob","$path"
  done
  local tree; tree=$(GIT_INDEX_FILE="$idx" git write-tree); rm -f "$idx"
  if [ -n "$parent" ]; then git commit-tree "$tree" -p "$parent" -m t
  else git commit-tree "$tree" -m t; fi; }

LINES=$(printf 'l%s\n' 1 2 3 4 5 6 7 8)
BASE=$(mk "" "wf.yml=ceiling 60" "${PROTECTED_FIXTURE}MAILBOX.md=$LINES")
CLEAN=$(mk "$BASE" "wf.yml=ceiling 82")
DELETES=$(mk "$BASE" "wf.yml=ceiling 82" "${PROTECTED_FIXTURE}MAILBOX.md=l1")
SAME=$(mk "$BASE" "wf.yml=ceiling 60")

# `OLIVARES_CLAIM_FILES` has been REQUIRED since v2 (A-03: while optional, OMITTING IT gave rc 0
# «clean». A guard whose default is to check nothing only protects whoever remembers it). The
# helper sets it to the commit's REAL value so that cases that do not talk about the count do not fail
# because of it; `CF` overrides it when a case DOES want to talk about it.
# The helper declares BOTH figures at the commit's REAL value (files and deletions outside what is
# protected) so that cases that do not talk about them do not fail because of them; `CF` and `CD`
# override them when a case DOES want to talk about one.
nd(){ git show --numstat --format='' "$1" | awk -F'\t' '$3 !~ /^sessions\/status\/inbox\// && $2 ~ /^[0-9]+$/ {s+=$2} END{print s+0}'; }
run_subject(){ local n d
         n=$(git show --numstat --format='' "$1" 2>/dev/null | wc -l)
         d=$(git show --numstat --format='' "$1" 2>/dev/null | awk -F'\t' '$3 !~ /^sessions\/status\/inbox\// && $2 ~ /^[0-9]+$/ {s+=$2} END{print s+0}')
         OLIVARES_CLAIM_FILES="${CF:-$n}" OLIVARES_CLAIM_DELETIONS="${CD:-$d}" \
           bash "${2:-$SUT}" "$1" > "$TMP/out" 2>&1; echo $?; }

check "(1) clean claim returns rc 0" 0 "$(run_subject "$CLEAN")"
check "(1b) reports the file count" 0 "$( grep -q '1 file(s), no deletions' "$TMP/out"; echo $? )"
check "(1c) the base resolves to a SHA instead of a ref name" 0 \
  "$( grep -qE "base ${BASE}\$" "$TMP/out"; echo $? )"

check "(2) claim deleting mailbox contents returns rc 1" 1 "$(run_subject "$DELETES")"
check "(2b) names the file and deleted-line count" 0 \
  "$( grep -q "${PROTECTED_FIXTURE}MAILBOX.md: -7" "$TMP/out"; echo $? )"

check "(3) same tree as base returns 2" 2 "$(run_subject "$SAME")"
check "(3b) reports that the merge contributes nothing" 0 "$( grep -q 'empty change' "$TMP/out"; echo $? )"

# 3c · THE REASON FOR THE REDESIGN: a DIVERGENT claim is not judged by its `diff` against the base.
#      If the base gained lines on its own, `diff` marks them as deleted and the gate raises a false alarm.
#      What lands is the MERGE, and the merge keeps them.
DIVERGE=$(mk "$BASE" "other.txt=something")
BASE2=$(mk "$BASE" "${PROTECTED_FIXTURE}MAILBOX.md=$(printf 'l%s\n' 1 2 3 4 5 6 7 8 9)")
check "(3c) divergent claim with a growing BASE is clean without a false positive" 0 \
  "$( n=$(git show --numstat --format='' "$DIVERGE" | wc -l); OLIVARES_CLAIM_FILES="$n" bash "$SUT" "$DIVERGE" "$BASE2" > "$TMP/out" 2>&1; echo $? )"
check "(3d) the RAW diff against that base would report deletions" 1 \
  "$( git diff --numstat "$BASE2" "$DIVERGE" | awk '$1=="0" && $2>0 {n++} END{print (n>0)?1:0}' )"

check "(4) no argument returns 2" 2 "$( bash "$SUT" > "$TMP/out" 2>&1; echo $? )"
check "(5) nonexistent commit returns 2" 2 "$( bash "$SUT" 0000000000000000000000000000000000000000 > "$TMP/out" 2>&1; echo $? )"
check "(6) unresolved base returns 2" 2 "$( bash "$SUT" "$CLEAN" no-such-base > "$TMP/out" 2>&1; echo $? )"

check "(7) declaring 1 file when 2 are required returns 1" 1 \
  "$( OLIVARES_CLAIM_FILES=1 bash "$SUT" "$DELETES" > "$TMP/out" 2>&1; echo $? )"
check "(7b) its message reports BOTH counts" 0 "$( grep -q '1 file(s) declared, but the change touches 2' "$TMP/out"; echo $? )"
check "(8) declaring the correct count passes" 0 \
  "$( OLIVARES_CLAIM_FILES=1 OLIVARES_CLAIM_DELETIONS="$(nd "$CLEAN")" bash "$SUT" "$CLEAN" > "$TMP/out" 2>&1; echo $? )"
check "(9) nonnumeric OLIVARES_CLAIM_FILES returns 2" 2 \
  "$( OLIVARES_CLAIM_FILES=one bash "$SUT" "$CLEAN" > "$TMP/out" 2>&1; echo $? )"

# 10 · MUTANT · remove the protected-deletions check
sed 's|if \[ -n "$MAL" \]; then|if false; then|' "$SUT" > "$TMP/m1.sh"
check "(10a) deletion mutant ACTUALLY differs" 0 "$( cmp -s "$SUT" "$TMP/m1.sh" && echo 1 || echo 0 )"
M1=$(run_subject "$DELETES" "$TMP/m1.sh")
check "(10b) MUTANT ignoring deletions is detected by rc" 0 "$( [ "$M1" = "0" ] && echo 0 || echo "got $M1" )"
check "(10c) and its MESSAGE: reports CLEAN for a commit deleting 7 mailbox lines" 0 \
  "$( grep -q 'CLEAN —' "$TMP/out"; echo $? )"

# 11 · MUTANT · remove the empty-diff guard (the silent 0)
sed 's|if \[ -z "$NUM" \]; then|if false; then|' "$SUT" > "$TMP/m2.sh"
check "(11a) empty-diff mutant ACTUALLY differs" 0 "$( cmp -s "$SUT" "$TMP/m2.sh" && echo 1 || echo 0 )"
M2=$(CF=1 run_subject "$SAME" "$TMP/m2.sh")
check "(11b) MUTANT accepting an empty diff is detected by rc" 0 "$( [ "$M2" = "0" ] && echo 0 || echo "got $M2" )"
# ⛔ And the mutant counts «1 file(s)», NOT zero: `printf '%s\n' ""` emits ONE empty line, so
# `wc -l` gives 1 on the empty list. It is the class «an empty list brings its delimiters», and that is why
# the case demands the exact text: if «0 file(s)» had been written here by eye, the case would fail and
# would have been «fixed» by loosening it, which is how a mutant survives with the suite green.
check "(11c) and its MESSAGE: reports clean while counting 1 nonexistent file" 0 \
  "$( grep -q '1 file(s), no deletions' "$TMP/out"; echo $? )"

# --- v2 (remedies for the review that rejected v1) -------------------------------------------------------------
# A-03 · WITHOUT the declaration it is 2, NOT 0.
check "(24) omitting OLIVARES_CLAIM_FILES returns 2" 2 \
  "$( bash "$SUT" "$CLEAN" > "$TMP/out" 2>&1; echo $? )"
check "(24b) reports WHAT is missing and how to pass it" 0 \
  "$( grep -q 'OLIVARES_CLAIM_FILES is not set' "$TMP/out" && grep -q 'OLIVARES_CLAIM_FILES=1' "$TMP/out"; echo $? )"

# A-04 · MODES. `--numstat` counts LINES; the mode travels in the TREE and only `--summary` sees it.
# It comes from a real defect: a claim of mine turned this very suite from 100755 into 100644 and the guard
# said «clean». A non-executable suite is a suite the hook cannot run (rc 126).
BLOBX=$(printf 'echo hello\n' | git hash-object -w --stdin)
idx="$TMP/idx.modo"; rm -f "$idx"; GIT_INDEX_FILE="$idx" git read-tree "$BASE"
GIT_INDEX_FILE="$idx" git update-index --add --cacheinfo 100755,"$BLOBX",scripts/x.sh
T755=$(GIT_INDEX_FILE="$idx" git write-tree); CON755=$(git commit-tree "$T755" -p "$BASE" -m t)
rm -f "$idx"; GIT_INDEX_FILE="$idx" git read-tree "$CON755"
GIT_INDEX_FILE="$idx" git update-index --cacheinfo 100644,"$BLOBX",scripts/x.sh
T644=$(GIT_INDEX_FILE="$idx" git write-tree); MODE_CHANGE=$(git commit-tree "$T644" -p "$CON755" -m t); rm -f "$idx"
check "(25) MODE change 755->644 returns rc 1" 1 "$(run_subject "$MODE_CHANGE")"
check "(25b) names it using Git terminology" 0 "$( grep -q 'mode change' "$TMP/out"; echo $? )"
check "(25c) reports that --numstat misses it" 0 "$( grep -q 'numstat' "$TMP/out"; echo $? )"

idx="$TMP/idx.n"; rm -f "$idx"; GIT_INDEX_FILE="$idx" git read-tree "$BASE"
GIT_INDEX_FILE="$idx" git update-index --add --cacheinfo 100644,"$BLOBX",scripts/born-bad.sh
TN=$(GIT_INDEX_FILE="$idx" git write-tree); NACE=$(git commit-tree "$TN" -p "$BASE" -m t); rm -f "$idx"
check "(26) NEW script under scripts/ with mode 100644 returns rc 1" 1 "$(run_subject "$NACE")"
check "(26b) explains the resulting rc 126" 0 "$( grep -q '126' "$TMP/out"; echo $? )"
check "(26c) the SAME script created as 100755 is not a mode finding" 0 \
  "$( run_subject "$CON755" >/dev/null; grep -q 'mode change\|nonexecutable' "$TMP/out" && echo "unexpected finding" || echo 0 )"
check "(26d) reports the new-script warning under scripts/" 0 \
  "$( grep -q 'new script(s) under scripts/' "$TMP/out"; echo $? )"

# MUTANT · remove the mode probe: the real defect would pass as clean again
sed 's|if \[ -n "$MODO" \]; then|if false; then|' "$SUT" > "$TMP/mm.sh"
check "(27a) mode mutant ACTUALLY differs" 0 "$( cmp -s "$SUT" "$TMP/mm.sh" && echo 1 || echo 0 )"
M27=$(run_subject "$MODE_CHANGE" "$TMP/mm.sh")
check "(27b) MUTANT ignoring modes allows the mode change" 0 "$( [ "$M27" = "0" ] && echo 0 || echo "got $M27" )"
check "(27c) and its MESSAGE reports clean" 0 "$( grep -q 'CLEAN —' "$TMP/out"; echo $? )"

# --- v3 · THE CONFLICT BRANCH, WHICH WORKED AND KILLED NOBODY ------------------------------
# ⛔ Measured on 2026-08-30T20:14Z: the guard cuts off the conflict (`merge-tree` rc != 0 -> rc 2) and this
# suite had NOT A SINGLE row on that comparison: removing `RCM -ne 0` kept 34/0. A branch
# that works and that nobody kills is a branch that can be deleted without the green noticing — the
# class «the fix turns it green by another route». Here are its fixture and its mutant.
ANC=$(mk "" "wf.yml=ceiling 60" "${PROTECTED_FIXTURE}MAILBOX.md=$LINES")
SIDE_A=$(mk "$ANC" "wf.yml=ceiling 82")
SIDE_B=$(mk "$ANC" "wf.yml=ceiling 90")
check "(28) both sides actually differ (fixture control)" 0 \
  "$( [ "$(git rev-parse "${SIDE_A}^{tree}")" != "$(git rev-parse "${SIDE_B}^{tree}")" ] && echo 0 || echo "both sides are identical: the fixture has no conflict" )"
C28=$( OLIVARES_CLAIM_FILES=1 bash "$SUT" "$SIDE_B" "$SIDE_A" > "$TMP/out" 2>&1; echo $? )
check "(28b) CONFLICTING merge returns 2 without a verdict" 2 "$C28"
check "(28c) its MESSAGE explicitly reports a CONFLICT" 0 "$( grep -q 'causes conflicts' "$TMP/out"; echo $? )"
check "(28d) names both merge SHAs" 0 \
  "$( grep -q "${SIDE_B}" "$TMP/out" && grep -q "${SIDE_A}" "$TMP/out"; echo $? )"
check "(28e) does NOT emit a clean verdict" 0 \
  "$( grep -q 'CLEAN —' "$TMP/out" && echo "gave a verdict for a nonexistent merge" || echo 0 )"

# 29 · MUTANT · remove the merge-tree rc check: `$FUS` comes back NON-empty even with a
#      conflict (merge-tree writes a tree anyway), so the guard would go on and give a
#      verdict on a merge that nobody can materialize.
sed 's|if \[ "$RCM" -ne 0 \] \|\| \[ -z "$FUS" \]; then|if [ -z "$FUS" ]; then|' "$SUT" > "$TMP/mrcm.sh"
check "(29a) RCM mutant ACTUALLY differs" 0 "$( cmp -s "$SUT" "$TMP/mrcm.sh" && echo 1 || echo 0 )"
M29=$( OLIVARES_CLAIM_FILES=1 bash "$TMP/mrcm.sh" "$SIDE_B" "$SIDE_A" > "$TMP/out" 2>&1; echo $? )
# ⛔ THE MUTANT STILL GIVES 2, AND THAT IS WHY THIS ROW IS JUDGED BY THE MESSAGE. Measured: with a
# real conflict `merge-tree --write-tree` returns **rc 1 and NON-EMPTY stdout** (the tree and the
# conflict information), so with `RCM` removed the guard goes on and dies further down, when
# `git diff` receives that text instead of a tree. That is: **the neighboring guard kills it**, and a
# case demanding «rc other than 2» would vouch for ZERO. What discriminates is that this branch's
# own diagnostic (the phrase «causes conflicts») DISAPPEARS.
#
# ⛔ IT USED TO SAY «272 bytes», AND THAT FIGURE SHOULD NOT HAVE BEEN THERE: **it depends on the FIXTURE, not on git**. Measured
# on 2026-08-30 with git 2.39.5 varying ONLY the conflicting path: `f.txt` 273 · `wf.yml` **278** ·
# `scripts/a-longer-name.sh` 398. The conflict prints the path, so the size scales with
# it. My 272 also came from a disposable probe on `f.txt` and CAPTURED (`$(...)`
# eats the trailing newline: 273 raw -> 272). The reader measured 278 because it measured on `wf.yml`, which is
# THIS suite's fixture: **its figure was right for the subject and mine for another**.
# What the argument needs is «NON-EMPTY»; the exact number supports nothing and goes stale with
# any fixture change.
check "(29b) MUTANT ignoring merge-tree rc no longer names the conflict" 0 \
  "$( grep -q 'causes conflicts' "$TMP/out" && echo "still names it: the mutant made no change" || echo 0 )"
check "(29c) fails in ANOTHER guard, so rc does not discriminate" 0 \
  "$( [ "$M29" = "2" ] && grep -q 'COULD NOT CHECK' "$TMP/out" && echo 0 || echo "failed in another way: rc=$M29" )"

# --- v3 · DELETIONS OUTSIDE WHAT IS PROTECTED --------------------------------------------------------
# ⛔ It comes from a failure of mine that this very guard let through as CLEAN: I published a claim that deleted 24
# lines of the `Taskfile` by reusing files built against an earlier base, and since they were not
# mailbox lines, it passed. A guard that only protects what its author remembered to protect leaves out
# what they did not foresee — and the verification probes inherited it as a side effect.
DELETABLE=$(mk "$BASE" "wf.yml=one single line")
check "(30) claim deleting outside protected paths returns rc 1" 1 "$(CF=1 CD=0 run_subject "$DELETABLE")"
check "(30b) names the file with its count" 0 "$( grep -qE 'wf.yml: -[0-9]+' "$TMP/out"; echo $? )"
check "(30c) reports BOTH possible causes" 0 \
  "$( grep -q 'built against a different base' "$TMP/out" && grep -q 'reverting someone' "$TMP/out"; echo $? )"
check "(30d) provides the recipe for declaring deletions" 0 "$( grep -q 'OLIVARES_CLAIM_DELETIONS=' "$TMP/out"; echo $? )"
n30=$(nd "$DELETABLE")
check "(30e) declaring the exact count passes" 0 \
  "$( OLIVARES_CLAIM_FILES=1 OLIVARES_CLAIM_DELETIONS="$n30" bash "$SUT" "$DELETABLE" > "$TMP/out" 2>&1; echo $? )"
check "(30f) nonnumeric OLIVARES_CLAIM_DELETIONS returns 2" 2 \
  "$( OLIVARES_CLAIM_FILES=1 OLIVARES_CLAIM_DELETIONS=two bash "$SUT" "$DELETABLE" > "$TMP/out" 2>&1; echo $? )"

# 31 · MUTANT · remove the check: the false «clean» returns on a claim that destroys
python3 - "$SUT" "$TMP/mb.sh" <<'PYEOF'
import sys
o=open(sys.argv[1]).read()
v='if [ "$BORRADAS" -gt "$BORRA_OK" ]; then'
n='if false; then'
assert o.count(v)==1, "the deletions mutant's pattern does not match"
open(sys.argv[2],"w").write(o.replace(v,n,1))
PYEOF
check "(31a) deletion mutant was BUILT and differs" 0 \
  "$( [ -s "$TMP/mb.sh" ] && ! cmp -s "$SUT" "$TMP/mb.sh" && echo 0 || echo "was not built" )"
M31=$(CF=1 CD=0 run_subject "$DELETABLE" "$TMP/mb.sh")
check "(31b) MUTANT ignoring deletions returns rc 0 for a destructive claim" 0 \
  "$( [ "$M31" = "0" ] && echo 0 || echo "got $M31" )"
check "(31c) and its MESSAGE reports clean" 0 "$( grep -q 'CLEAN —' "$TMP/out"; echo $? )"

# The MUTANT run of (44d) only has to show that fixtures outside `$REPO` are visible, and
# that has already happened by the time it gets here: with `OLIVARES_TCS_INTERIOR=fixtures` it cuts short and does not repeat all of v4.
if [ "${OLIVARES_TCS_INTERIOR:-}" = fixtures ]; then
  echo; echo "check-claim-safety selftest (fixtures v1-v3 only): $PASS passed, $FAIL failed"; exit 0
fi

# --- v4 · NEITHER THE SUITE NOR THE MERGE WRITE TO THE REPOSITORY THEY MEASURE (RD4, 2026-09-11) -----
# ⛔ TWO WRITE PATHS, EACH WITH ITS MUTANT. (a) This suite's fixtures, once inside
# `$REPO`: its witness is (44). (b) `git merge-tree --write-tree` writes the merged tree (measured
# with git 2.39.5: 2 loose objects on conflict, 1 on a clean divergent merge) and on conflict the subject
# exits 2 without anyone reaching them; its remedy is the owned store of `scripts/lib/git-env.sh`. Everything is
# measured in DEDICATED repositories with the COMPLETE fingerprint of their common git directory (objects, refs,
# indexes, config and alternates), never in the shared repository: other sessions write there and the
# count would not be attributable.
#
# ⚠ The commit dates are FIXED: each mutant runs on a FRESHLY made sandbox (in one already
# used its objects would exist and it would write nothing) and so the SHAs, and with them the entire output, are
# the same in all of them and are compared byte for byte.
g(){ GIT_AUTHOR_DATE='2026-09-11T00:00:00Z' GIT_COMMITTER_DATE='2026-09-11T00:00:00Z' \
     git -c user.name=sandbox -c user.email=sandbox@example.invalid -c commit.gpgsign=false -c init.defaultBranch=main "$@"; }
fingerprint(){ ( CDPATH= cd -- "$1" 2>/dev/null && find . -type f -exec cksum {} + | LC_ALL=C sort -k3 ) || echo "UNREADABLE FINGERPRINT: $1"; }
sb_commit(){ local d="$1" m="$2" pair p; shift 2
  for pair in "$@"; do p="${pair%%=*}"
    mkdir -p "$d/$(dirname -- "$p")" && printf '%s\n' "${pair#*=}" > "$d/$p" && g -C "$d" add -- "$p" || return 1; done
  g -C "$d" commit -qm "$m"; }
new_sb(){ local d="$1"
  { g init -q "$d" && sb_commit "$d" base "wf.yml=ceiling 60" "${PROTECTED_FIXTURE}MAILBOX.md=$LINES" &&
    g -C "$d" branch side_b && g -C "$d" branch clean &&
    g -C "$d" checkout -q -b side_a && sb_commit "$d" a "wf.yml=ceiling 82" &&
    g -C "$d" checkout -q side_b && sb_commit "$d" b "wf.yml=ceiling 90" &&
    g -C "$d" checkout -q clean && sb_commit "$d" clean "other.txt=something" &&
    g -C "$d" checkout -q main; } >/dev/null 2>&1; }
mutate(){ # mutate <source> <destination> <old> <new> ; exits 1 if the pattern does not match exactly ONCE
  python3 - "$@" <<'PYEOF'
import sys
o = open(sys.argv[1]).read()
if o.count(sys.argv[3]) != 1:
    sys.exit(1)
open(sys.argv[2], "w").write(o.replace(sys.argv[3], sys.argv[4], 1))
PYEOF
}
SBR="$TMP/sand box"; SB="$SBR/origin with space"; WT="$SBR/linked with space"; CLONE="$SBR/shared clone"
# The subject's TMPDIR: its owned store is born here and must cease to exist here.
SCR="$TMP/scratch with space"
mkdir -p "$SBR" "$SCR" || exit 2
{ new_sb "$SB" && g -C "$SB" worktree add -q --detach "$WT" side_a && g clone -q --shared "$SB" "$CLONE"; } >/dev/null 2>&1 \
  || { echo "FATAL: could not build the v4 sandbox" >&2; exit 2; }
SB_A=$(git -C "$SB" rev-parse side_a); SB_B=$(git -C "$SB" rev-parse side_b); SB_L=$(git -C "$SB" rev-parse clean)
WT_GIT_DIR=$(git -C "$WT" rev-parse --absolute-git-dir)
run_sb(){ # run_sb <cwd> <subject> <claim> <base> [VAR=value...] -> RSB, output in $TMP/out-sb
  local cwd="$1" subject="$2" claim="$3" base="$4"; shift 4
  ( CDPATH= cd -- "$cwd" && exec env TMPDIR="$SCR" OLIVARES_CLAIM_FILES=1 "$@" bash "$subject" "$claim" "$base" ) > "$TMP/out-sb" 2>&1
  RSB=$?; }
# 0 if the subject's TMPDIR was left empty; it empties it so the next case does not inherit foreign residue.
scratch_empty(){ local q; q=$(ls -A "$SCR" 2>/dev/null); rm -rf "$SCR"; mkdir -p "$SCR"
  [ -z "$q" ] && echo 0 || echo "remained in TMPDIR: $(printf '%s' "$q" | tr '\n' ' ')"; }
unchanged(){ [ "$1" = "$2" ] && echo 0 || echo "the fingerprint changed"; }
same_as(){ # same_as <rc> <reference output> -> 0 if the rc and the output match byte for byte
  [ "$RSB" = "$1" ] && cmp -s "$TMP/out-sb" "$2" && echo 0 || echo "rc=$RSB: $(head -c 160 "$TMP/out-sb" | tr '\n' ' ')"; }

H_SB=$(fingerprint "$SB/.git"); H_CLONE=$(fingerprint "$CLONE/.git")
check "(32) control: both sides conflict and the clean claim DIVERGES from its base" 0 \
  "$( [ "$(git -C "$SB" rev-parse "${SB_A}^{tree}")" != "$(git -C "$SB" rev-parse "${SB_B}^{tree}")" ] &&
      ! git -C "$SB" merge-base --is-ancestor "$SB_A" "$SB_L" && ! git -C "$SB" merge-base --is-ancestor "$SB_L" "$SB_A" &&
      echo 0 || echo "invalid fixture: it would not measure writes" )"
run_sb "$SB" "$SUT" "$SB_B" "$SB_A"; cp -- "$TMP/out-sb" "$TMP/out-conflict"
check "(32b) CONFLICTING merge in a dedicated repository returns 2" 2 "$RSB"
check "(32c) explicitly reports a CONFLICT" 0 "$( grep -q 'causes conflicts' "$TMP/out-sb"; echo $? )"
check "(32d) repository objects, refs, indexes and configuration remain unchanged" 0 "$(unchanged "$(fingerprint "$SB/.git")" "$H_SB")"
check "(32e) the owned store does not survive exit" 0 "$(scratch_empty)"

run_sb "$SB" "$SUT" "$SB_L" "$SB_A"; cp -- "$TMP/out-sb" "$TMP/out-clean"
check "(33) CLEAN divergent merge returns 0" 0 "$RSB"
check "(33b) reports its count" 0 "$( grep -q 'CLEAN — 1 file(s)' "$TMP/out-sb"; echo $? )"
MERGED33=$(sed -n 's/^  merged tree (temporary[^)]*): //p' "$TMP/out-sb")
check "(33c) the printed merge tree is MARKED temporary" 0 "$( [ -n "$MERGED33" ] && echo 0 || echo "unmarked" )"
check "(33d) that tree does NOT exist in the measured repository" 0 \
  "$( [ -n "$MERGED33" ] && ! git -C "$SB" cat-file -e "$MERGED33" 2>/dev/null && echo 0 || echo "exists: it was written there" )"
check "(33e) the measured repository remains unchanged" 0 "$(unchanged "$(fingerprint "$SB/.git")" "$H_SB")"
check "(33f) the owned store does not survive" 0 "$(scratch_empty)"

run_sb "$WT" "$SUT" "$SB_B" "$SB_A" "GIT_DIR=$WT_GIT_DIR"
check "(34) from a LINKED worktree exporting GIT_DIR, as in a hook: IDENTICAL (2)" 0 "$(same_as 2 "$TMP/out-conflict")"
run_sb "$WT" "$SUT" "$SB_L" "$SB_A" "GIT_DIR=$WT_GIT_DIR"
check "(34b) clean case is IDENTICAL (0)" 0 "$(same_as 0 "$TMP/out-clean")"
check "(34c) common directory and linked-worktree index remain unchanged" 0 "$(unchanged "$(fingerprint "$SB/.git")" "$H_SB")"
check "(34d) the owned store does not survive" 0 "$(scratch_empty)"

check "(35) control: --shared clone reads the base ONLY through alternates" 0 \
  "$( [ -s "$CLONE/.git/objects/info/alternates" ] && git -C "$CLONE" cat-file -e "$SB_B" &&
      [ -z "$(find "$CLONE/.git/objects" -mindepth 2 -type f ! -path '*/info/*')" ] &&
      echo 0 || echo "the clone owns a copy: it would not measure alternates" )"
run_sb "$CLONE" "$SUT" "$SB_B" "$SB_A"
check "(35b) conflicting case in that clone is IDENTICAL (2)" 0 "$(same_as 2 "$TMP/out-conflict")"
run_sb "$CLONE" "$SUT" "$SB_L" "$SB_A"
check "(35c) clean case is IDENTICAL (0)" 0 "$(same_as 0 "$TMP/out-clean")"
check "(35d) clone and borrowed store remain unchanged" 0 \
  "$( [ "$(fingerprint "$CLONE/.git")" = "$H_CLONE" ] && [ "$(fingerprint "$SB/.git")" = "$H_SB" ] && echo 0 || echo "a fingerprint changed" )"
check "(35e) the owned store does not survive" 0 "$(scratch_empty)"

# 36 · THE NESTING BUDGET. git follows chained alternates only a few levels below
#      the store that lists them; an owned store that listed ONLY the repository's would spend one.
#      Six --shared clones in a chain is what plain git still reads: that is where the difference shows.
prev="$SB"; n=0
while [ "$n" -lt 6 ]; do n=$((n+1)); g clone -q --shared "$prev" "$SBR/chain $n" >/dev/null 2>&1 || break; prev="$SBR/chain $n"; done
BOTTOM="$SBR/chain 6"
H_BOTTOM=$(fingerprint "$BOTTOM/.git")
check "(36) control: six chained alternates; plain Git reads the base at the bottom" 0 \
  "$( [ "$prev" = "$BOTTOM" ] && git -C "$BOTTOM" cat-file -e "$SB_B" && echo 0 || echo "invalid chain" )"
run_sb "$BOTTOM" "$SUT" "$SB_L" "$SB_A"
check "(36b) the owned store preserves that depth: IDENTICAL (0)" 0 "$(same_as 0 "$TMP/out-clean")"
check "(36c) the bottom of the chain remains unchanged" 0 "$(unchanged "$(fingerprint "$BOTTOM/.git")" "$H_BOTTOM")"
check "(36d) the owned store does not survive" 0 "$(scratch_empty)"
LIB_SUT="$(dirname -- "$SUT")/lib/git-env.sh"
MLIB="$TMP/mlib"; mkdir -p "$MLIB/lib" && cp -- "$SUT" "$MLIB/check-claim-safety.sh" || exit 2
check "(36e) mutant using only repository objects without its alternates was BUILT" 0 \
  "$( mutate "$LIB_SUT" "$MLIB/lib/git-env.sh" 'if [ -e "$objects/info/alternates" ]; then' 'if false; then' && echo 0 || echo "was not built" )"
run_sb "$BOTTOM" "$MLIB/check-claim-safety.sh" "$SB_L" "$SB_A"
check "(36f) MUTANT cannot read the bottom; subject REFUSES (2)" 2 "$RSB"
check "(36g) reports that no owned store capable of reading the base could be opened" 0 "$( grep -q 'could not open a separate object store' "$TMP/out-sb"; echo $? )"
check "(36h) performs no writes and leaves no residue" 0 \
  "$( [ "$(fingerprint "$BOTTOM/.git")" = "$H_BOTTOM" ] && [ "$(scratch_empty)" = 0 ] && echo 0 || echo "wrote or left residue" )"

# 37 · INJECTED ENVIRONMENT. The subject sanitizes before resolving anything; a DECOY repository receives everything
#      an inherited environment could divert, and neither the decoy nor the measured one may move.
D="$SBR/decoy with space"
{ g init -q "$D" && sb_commit "$D" decoy "nothing.txt=nothing"; } >/dev/null 2>&1 || { echo "FATAL: could not build the decoy" >&2; exit 2; }
H_D=$(fingerprint "$D/.git")
INJECTED=("GIT_DIR=$D/.git" "GIT_COMMON_DIR=$D/.git" "GIT_WORK_TREE=$D" "GIT_INDEX_FILE=$D/.git/index"
     "GIT_OBJECT_DIRECTORY=$D/.git/objects" "GIT_ALTERNATE_OBJECT_DIRECTORIES=$D/.git/objects")
check "(37) control: injected environment redirects unsanitized Git (claim not visible)" 0 \
  "$( ( CDPATH= cd -- "$SB" && env "${INJECTED[@]}" git cat-file -e "$SB_B" ) 2>/dev/null && echo "nothing is redirected: the case would measure nothing" || echo 0 )"
run_sb "$SB" "$SUT" "$SB_B" "$SB_A" "${INJECTED[@]}"
check "(37b) injected GIT_DIR/COMMON_DIR/INDEX/OBJECT_DIRECTORY/ALTERNATES: IDENTICAL (2)" 0 "$(same_as 2 "$TMP/out-conflict")"
run_sb "$SB" "$SUT" "$SB_L" "$SB_A" "${INJECTED[@]}"
check "(37c) clean case is IDENTICAL (0)" 0 "$(same_as 0 "$TMP/out-clean")"
check "(37d) measured repository and decoy remain unchanged" 0 \
  "$( [ "$(fingerprint "$SB/.git")" = "$H_SB" ] && [ "$(fingerprint "$D/.git")" = "$H_D" ] && echo 0 || echo "a fingerprint changed" )"
check "(37e) the owned store does not survive" 0 "$(scratch_empty)"

# 38 · COULD NOT CHECK: with nowhere to create the owned store, nothing is merged onto the repository's own.
( CDPATH= cd -- "$SB" && exec env TMPDIR="$TMP/does not exist" OLIVARES_CLAIM_FILES=1 bash "$SUT" "$SB_B" "$SB_A" ) > "$TMP/out-sb" 2>&1; RSB=$?
check "(38) no location for the owned store returns 2, COULD NOT CHECK" 2 "$RSB"
check "(38b) reports the cause and does not merge in repository objects" 0 \
  "$( grep -q 'could not open a separate object store' "$TMP/out-sb" && ! grep -q 'causes conflicts' "$TMP/out-sb" && echo 0 || echo "another diagnostic" )"
check "(38c) the measured repository remains unchanged" 0 "$(unchanged "$(fingerprint "$SB/.git")" "$H_SB")"

# 39-42 · MUTANTS OF PATH (b) AND ITS CLOSURE. Each one restores a write or removes a close, and
#         the row that catches it is the one that vouches for its twin above.
check "(39) plain-Git merge mutant was BUILT" 0 \
  "$( mutate "$SUT" "$TMP/mmerge.sh" 'FUS=$(olivares_git_owned merge-tree' 'FUS=$(git merge-tree' && echo 0 || echo "was not built" )"
new_sb "$SBR/mutant merge" || exit 2; H_M=$(fingerprint "$SBR/mutant merge/.git")
run_sb "$SBR/mutant merge" "$TMP/mmerge.sh" "$SB_B" "$SB_A"
check "(39b) MUTANT on the conflicting case: IDENTICAL output (2)..." 0 "$(same_as 2 "$TMP/out-conflict")"
check "(39c) ...but WRITES in the measured repository: (32d) discriminates" 0 \
  "$( [ "$(fingerprint "$SBR/mutant merge/.git")" != "$H_M" ] && echo 0 || echo "did not write: (32d) measures nothing" )"
H_M=$(fingerprint "$SBR/mutant merge/.git")
run_sb "$SBR/mutant merge" "$TMP/mmerge.sh" "$SB_L" "$SB_A"
check "(39d) MUTANT on the CLEAN case: IDENTICAL output (0)..." 0 "$(same_as 0 "$TMP/out-clean")"
check "(39e) ...and its printed tree EXISTS in the repository: (33d) discriminates" 0 \
  "$( git -C "$SBR/mutant merge" cat-file -e "$MERGED33" 2>/dev/null && [ "$(fingerprint "$SBR/mutant merge/.git")" != "$H_M" ] && echo 0 || echo "was not written" )"
scratch_empty >/dev/null

check "(40) library wrapper mutant without GIT_OBJECT_DIRECTORY was BUILT" 0 \
  "$( mutate "$LIB_SUT" "$MLIB/lib/git-env.sh" 'GIT_OBJECT_DIRECTORY="$OLIVARES_GIT_OWNED_STORE" git "$@"' 'git "$@"' && echo 0 || echo "was not built" )"
new_sb "$SBR/mutant wrapper" || exit 2; H_M=$(fingerprint "$SBR/mutant wrapper/.git")
run_sb "$SBR/mutant wrapper" "$MLIB/check-claim-safety.sh" "$SB_B" "$SB_A"
check "(40b) library MUTANT: IDENTICAL output (2)..." 0 "$(same_as 2 "$TMP/out-conflict")"
check "(40c) ...but WRITES in the measured repository" 0 \
  "$( [ "$(fingerprint "$SBR/mutant wrapper/.git")" != "$H_M" ] && echo 0 || echo "did not write: the wrapper measures nothing" )"
scratch_empty >/dev/null

check "(41) mutant without cleanup was BUILT" 0 \
  "$( mutate "$SUT" "$TMP/mclose.sh" 'trap olivares_git_owned_store_close EXIT' ':' && echo 0 || echo "was not built" )"
run_sb "$SB" "$TMP/mclose.sh" "$SB_B" "$SB_A"
check "(41b) MUTANT without cleanup: same rc, but store SURVIVES and (32e) detects it" 0 \
  "$( [ "$RSB" = 2 ] && [ "$(scratch_empty)" != 0 ] && echo 0 || echo "rc=$RSB or nothing remained: (32e) measures nothing" )"

check "(42) mutant without store opening was BUILT" 0 \
  "$( mutate "$SUT" "$TMP/mopen.sh" 'olivares_git_owned_store_open "$BS" "$CS"' ': "$BS" "$CS"' && echo 0 || echo "was not built" )"
new_sb "$SBR/mutant unopened" || exit 2; H_M=$(fingerprint "$SBR/mutant unopened/.git")
run_sb "$SBR/mutant unopened" "$TMP/mopen.sh" "$SB_L" "$SB_A"
check "(42b) MUTANT: unopened store makes the wrapper REFUSE without a verdict (2)" 2 "$RSB"
check "(42c) no plain-Git fallback: measured repository remains unchanged" 0 "$(unchanged "$(fingerprint "$SBR/mutant unopened/.git")" "$H_M")"
scratch_empty >/dev/null

# 43 · INTERRUPTION. An exported `git` function pauses ONLY `merge-tree` until the suite
#      releases it (no helper executable, which would not run in a noexec /tmp). The signal arrives with the
#      store open; bash handles the trapped TERM when the substitution returns, and the close runs.
rm -f "$TMP/pause-ready" "$TMP/pause-go"
(
  git(){ local n=0
    case " $* " in *" merge-tree "*)
      : > "$TCS_PAUSE_READY"
      while [ ! -e "$TCS_PAUSE_GO" ] && [ "$n" -lt 400 ]; do sleep 0.05; n=$((n+1)); done ;;
    esac
    command git "$@"; }
  export -f git
  CDPATH= cd -- "$SB" && exec env TCS_PAUSE_READY="$TMP/pause-ready" TCS_PAUSE_GO="$TMP/pause-go" \
    TMPDIR="$SCR" OLIVARES_CLAIM_FILES=1 bash "$SUT" "$SB_B" "$SB_A"
) > "$TMP/out-sb" 2>&1 &
PID_INT=$!
n=0; while [ ! -e "$TMP/pause-ready" ] && [ "$n" -lt 400 ]; do sleep 0.05; n=$((n+1)); done
DURING=$(ls -A "$SCR" 2>/dev/null)
kill -TERM "$PID_INT" 2>/dev/null
: > "$TMP/pause-go"
wait "$PID_INT"; RINT=$?
check "(43) control: merge paused WITH the owned store already open" 0 \
  "$( [ -e "$TMP/pause-ready" ] && [ -n "$DURING" ] && echo 0 || echo "did not pause or no store was present" )"
check "(43b) TERM interruption exits without a verdict (143)" 143 "$RINT"
check "(43c) the owned store does NOT survive interruption" 0 "$(scratch_empty)"
check "(43d) the measured repository remains unchanged" 0 "$(unchanged "$(fingerprint "$SB/.git")" "$H_SB")"

# 45 · ALTERNATES THAT GIT QUOTES. An entry in `objects/info/alternates` may be C-style
#      quoted (`\"`, `\\`, `\t`, octal) and may be relative to the objects directory that
#      lists it, and git reads it. The owned store deciphers nothing: it copies the list git already resolved.
#      Each case carries its control with plain git, and the broken ones must REFUSE without anyone gaining
#      an object. The lender carries quotes, a backslash, a colon, a tab and a non-ASCII byte
#      on purpose: they are the ones that force quoting.
LQ_NAME=$'lender "quoted" \\ slash:two\tcolons \xc3\xb1'
LQ="$SBR/$LQ_NAME"
new_sb "$LQ" || { echo "FATAL: could not build the quoted lender" >&2; exit 2; }
quote_c(){ # quote_c <path> -> the path C-style quoted, as a tool that quotes would write it
  local s="$1"
  s=${s//\\/'\\'}; s=${s//\"/'\"'}; s=${s//$'\t'/'\t'}; s=${s//$'\xc3\xb1'/'\303\261'}
  printf '"%s"' "$s"; }
lend(){ # lend <borrower> <line>... ; empty repository whose info/alternates are those lines
  local d="$1"; shift
  { g init -q "$d" && printf '%s\n' "$@" > "$d/.git/objects/info/alternates"; } >/dev/null 2>&1; }
no_own_objects(){ [ -z "$(find "$1/.git/objects" -mindepth 2 -type f ! -path '*/info/*')" ]; }
BQA="$SBR/borrower quoted absolute"; BQR="$SBR/borrower quoted relative"
BQN="$SBR/borrower nested"; BQC="$SBR/borrower raw relative"; BQM="$SBR/borrower broken"
{ lend "$BQA" "$(quote_c "$LQ/.git/objects")" &&
  lend "$BQR" "$(quote_c "../../../$LQ_NAME/.git/objects")" &&
  lend "$BQN" "$(quote_c "$BQR/.git/objects")" &&
  lend "$BQC" "../../../$LQ_NAME/.git/objects" &&
  lend "$BQM" "$(quote_c "$LQ/.git/objects")" "\"$SBR/unclosed/objects"; } || { echo "FATAL: could not build the borrowers" >&2; exit 2; }
H_LQ=$(fingerprint "$LQ/.git"); H_BQA=$(fingerprint "$BQA/.git"); H_BQR=$(fingerprint "$BQR/.git")
H_BQN=$(fingerprint "$BQN/.git"); H_BQC=$(fingerprint "$BQC/.git"); H_BQM=$(fingerprint "$BQM/.git")

check "(45) control: absolute entry is QUOTED with \\\" \\\\ \\t and octal escapes; plain Git reads through it" 0 \
  "$( grep -qF '\"quoted\" \\ slash:two\tcolons \303\261' "$BQA/.git/objects/info/alternates" &&
      [ "$(head -c 1 "$BQA/.git/objects/info/alternates")" = '"' ] && no_own_objects "$BQA" &&
      git -C "$BQA" cat-file -e "$SB_B" && echo 0 || echo "invalid fixture" )"
run_sb "$BQA" "$SUT" "$SB_B" "$SB_A"
check "(45b) absolute QUOTED alternate: conflicting case is IDENTICAL (2)" 0 "$(same_as 2 "$TMP/out-conflict")"
run_sb "$BQA" "$SUT" "$SB_L" "$SB_A"
check "(45c) clean case is IDENTICAL (0)" 0 "$(same_as 0 "$TMP/out-clean")"
check "(45d) control: quoted RELATIVE entry resolves against its OWN directory in plain Git" 0 \
  "$( [ "$(head -c 4 "$BQR/.git/objects/info/alternates")" = '"../' ] && no_own_objects "$BQR" &&
      git -C "$BQR" cat-file -e "$SB_B" && echo 0 || echo "invalid fixture" )"
run_sb "$BQR" "$SUT" "$SB_L" "$SB_A"
check "(45e) relative QUOTED alternate: IDENTICAL (0)" 0 "$(same_as 0 "$TMP/out-clean")"
check "(45f) control: quoted entry borrowing through another quoted relative entry is readable" 0 \
  "$( no_own_objects "$BQN" && git -C "$BQN" cat-file -e "$SB_B" && echo 0 || echo "invalid fixture" )"
run_sb "$BQN" "$SUT" "$SB_L" "$SB_A"
check "(45g) nested through two quoted entries: IDENTICAL (0)" 0 "$(same_as 0 "$TMP/out-clean")"
check "(45h) control: plain Git also reads an UNQUOTED relative entry" 0 \
  "$( no_own_objects "$BQC" && git -C "$BQC" cat-file -e "$SB_B" && echo 0 || echo "invalid fixture" )"
run_sb "$BQC" "$SUT" "$SB_L" "$SB_A"
check "(45i) unquoted relative alternate: IDENTICAL (0)" 0 "$(same_as 0 "$TMP/out-clean")"
check "(45j) borrowers and lender remain unchanged" 0 \
  "$( [ "$(fingerprint "$LQ/.git")" = "$H_LQ" ] && [ "$(fingerprint "$BQA/.git")" = "$H_BQA" ] &&
      [ "$(fingerprint "$BQR/.git")" = "$H_BQR" ] && [ "$(fingerprint "$BQN/.git")" = "$H_BQN" ] &&
      [ "$(fingerprint "$BQC/.git")" = "$H_BQC" ] && echo 0 || echo "a fingerprint changed" )"
check "(45k) the owned store does not survive" 0 "$(scratch_empty)"

check "(45l) control: plain Git READS through a valid entry and WARNS about the broken one" 0 \
  "$( LC_ALL=C git -C "$BQM" cat-file -e "$SB_B" 2>"$TMP/bqm.err" && grep -q '^error: ' "$TMP/bqm.err" && echo 0 || echo "invalid fixture" )"
run_sb "$BQM" "$SUT" "$SB_L" "$SB_A"
check "(45m) broken and valid entries together: COULD NOT CHECK (2), no verdict" 0 \
  "$( [ "$RSB" = 2 ] && grep -q 'could not open a separate object store' "$TMP/out-sb" && echo 0 || echo "rc=$RSB" )"
check "(45n) broken borrower and lender remain unchanged; no store survives" 0 \
  "$( [ "$(fingerprint "$BQM/.git")" = "$H_BQM" ] && [ "$(fingerprint "$LQ/.git")" = "$H_LQ" ] && [ "$(scratch_empty)" = 0 ] && echo 0 || echo "wrote or left residue" )"

# The UNREADABLE alternates: git only WARNS and goes on without it. So that the refusal comes from the owned store and not
# from an earlier resolution, this borrower has objects of its own: plain git WOULD give a verdict.
BQX="$SBR/borrower unreadable"
{ new_sb "$BQX" && printf '%s\n' "$(quote_c "$LQ/.git/objects")" > "$BQX/.git/objects/info/alternates"; } \
  || { echo "FATAL: could not build the unreadable borrower" >&2; exit 2; }
H_BQX=$(fingerprint "$BQX/.git")
chmod 000 "$BQX/.git/objects/info/alternates"
if [ -r "$BQX/.git/objects/info/alternates" ]; then
  chmod 644 "$BQX/.git/objects/info/alternates"
  echo "note (45o-45s) do not apply: this user can read a mode-000 file, so the unreadable case is not built"
else
  check "(45o) control: plain Git reads the base from owned objects and WARNS about unreadable alternates" 0 \
    "$( LC_ALL=C git -C "$BQX" cat-file -e "$SB_B" 2>"$TMP/bqx.err" && grep -q '^warning: ' "$TMP/bqx.err" &&
        ! grep -q '^error: ' "$TMP/bqx.err" && echo 0 || echo "invalid fixture" )"
  run_sb "$BQX" "$SUT" "$SB_L" "$SB_A"
  check "(45p) UNREADABLE alternates: COULD NOT CHECK (2), even though plain Git would give a verdict" 0 \
    "$( [ "$RSB" = 2 ] && grep -q 'could not open a separate object store' "$TMP/out-sb" && echo 0 || echo "rc=$RSB" )"
  check "(45q) library mutant omitting the readability check was BUILT" 0 \
    "$( mutate "$LIB_SUT" "$MLIB/lib/git-env.sh" '[ ! -r "$objects/info/alternates" ] ||' 'false ||' && echo 0 || echo "was not built" )"
  run_sb "$BQX" "$MLIB/check-claim-safety.sh" "$SB_L" "$SB_A"
  check "(45r) MUTANT omitting readability check: gives verdict (0) on unreadable input; (45p) discriminates" 0 \
    "$( [ "$RSB" = 0 ] && echo 0 || echo "rc=$RSB: (45p) does not measure the unreadable file" )"
  chmod 644 "$BQX/.git/objects/info/alternates"
  check "(45s) borrower remains unchanged and no store survives" 0 \
    "$( [ "$(fingerprint "$BQX/.git")" = "$H_BQX" ] && [ "$(scratch_empty)" = 0 ] && echo 0 || echo "wrote or left residue" )"
fi

# 46 · THE NESTING BUDGET WITH A QUOTED, RELATIVE ENTRY AT THE VERY TOP. A clone at the same
#      level as the bottom of the chain whose alternates cites, relative, the fifth link: plain git
#      reaches the base with the last level it allows. A literal copy of the file loses that level
#      (the relative entry resolves against the owned store, fails, and git only reaches it again
#      through the repository, one level further down), and that is why this case discriminates and not a shallow one.
BQD="$SBR/chain quoted"
{ g clone -q --shared "$SBR/chain 5" "$BQD" &&
  printf '%s\n' "$(quote_c "../../../chain 5/.git/objects")" > "$BQD/.git/objects/info/alternates"; } >/dev/null 2>&1 \
  || { echo "FATAL: could not build the quoted chain" >&2; exit 2; }
H_BQD=$(fingerprint "$BQD/.git")
check "(46) control: QUOTED RELATIVE alternates; plain Git reads the base six levels down" 0 \
  "$( [ "$(head -c 4 "$BQD/.git/objects/info/alternates")" = '"../' ] && no_own_objects "$BQD" &&
      git -C "$BQD" cat-file -e "$SB_B" && echo 0 || echo "invalid fixture" )"
run_sb "$BQD" "$SUT" "$SB_L" "$SB_A"
check "(46b) owned store preserves the last level: IDENTICAL (0)" 0 "$(same_as 0 "$TMP/out-clean")"
check "(46c) clone remains unchanged and no store survives" 0 \
  "$( [ "$(fingerprint "$BQD/.git")" = "$H_BQD" ] && [ "$(scratch_empty)" = 0 ] && echo 0 || echo "wrote or left residue" )"
check "(46d) library mutant copying literal alternates was BUILT" 0 \
  "$( mutate "$LIB_SUT" "$MLIB/lib/git-env.sh" "sed -n 's/^alternate: //p' <\"\$store/info/resolve.out\"" 'cat -- "$objects/info/alternates"' && echo 0 || echo "was not built" )"
run_sb "$BQD" "$MLIB/check-claim-safety.sh" "$SB_L" "$SB_A"
check "(46e) literal-copy MUTANT loses the last level and REFUSES (2); (46b) discriminates" 0 \
  "$( [ "$RSB" = 2 ] && grep -q 'could not open a separate object store' "$TMP/out-sb" && echo 0 || echo "rc=$RSB: (46b) does not measure relative resolution" )"
run_sb "$BQR" "$MLIB/check-claim-safety.sh" "$SB_L" "$SB_A"
check "(46f) that mutant reads the shallow relative entry (0): (45e) alone cannot discriminate" 0 "$(same_as 0 "$TMP/out-clean")"
check "(46g) library mutant ignoring Git error: lines was BUILT" 0 \
  "$( mutate "$LIB_SUT" "$MLIB/lib/git-env.sh" "grep -q '^error: ' \"\$store/info/resolve.err\"" 'false' && echo 0 || echo "was not built" )"
run_sb "$BQM" "$MLIB/check-claim-safety.sh" "$SB_L" "$SB_A"
check "(46h) MUTANT ignoring error: lines gives verdict (0) for broken alternates; (45m) discriminates" 0 \
  "$( [ "$RSB" = 0 ] && echo 0 || echo "rc=$RSB: (45m) does not measure the broken entry" )"
scratch_empty >/dev/null

# --- (44) path (a): the whole suite, invoked FROM a dedicated repository --------------------
# ⛔ The fingerprint of the INVOKING repository is the only witness that the fixtures do not land on it, and
# it is not taken on the shared repository: one is built, the suite is run from it and it is demanded
# that it not change. The mutant returns the fixtures to the cwd. `OLIVARES_TCS_INTERIOR=1` keeps the
# inner run from repeating this section.
if [ "${OLIVARES_TCS_INTERIOR:-}" != 1 ]; then
  CALLER="$SBR/caller with space"
  { g init -q "$CALLER" && sb_commit "$CALLER" seed "readme.txt=seed"; } >/dev/null 2>&1 || { echo "FATAL: could not build the caller" >&2; exit 2; }
  mkdir -p "$TMP/interior" || exit 2
  H_CALLER=$(fingerprint "$CALLER/.git")
  ( CDPATH= cd -- "$CALLER" && exec env OLIVARES_TCS_INTERIOR=1 SUT="$SUT" TMPDIR="$TMP/interior" bash "$SUITE" ) > "$TMP/out-interior" 2>&1; RI=$?
  check "(44) complete test suite passes when run FROM another repository" 0 \
    "$( [ "$RI" = 0 ] && grep -q ', 0 failed$' "$TMP/out-interior" && echo 0 || echo "rc=$RI: $(grep '^FAIL' "$TMP/out-interior" | tr '\n' ' ' | head -c 300)" )"
  check "(44b) invoking repository receives no objects, indexes or refs" 0 "$(unchanged "$(fingerprint "$CALLER/.git")" "$H_CALLER")"
  check "(44c) mutant writing fixtures into the invoking repository was BUILT" 0 \
    "$( mutate "$SUITE" "$TMP/suite-mutant.sh" "enter_disposable_repo "'|| {' ': || {' && echo 0 || echo "was not built" )"
  ( CDPATH= cd -- "$CALLER" && exec env OLIVARES_TCS_INTERIOR=fixtures SUT="$SUT" TMPDIR="$TMP/interior" bash "$TMP/suite-mutant.sh" ) > "$TMP/out-interior-mutant" 2>&1
  check "(44d) MUTANT writes fixtures into invoking repository again; (44b) detects it" 0 \
    "$( [ "$(fingerprint "$CALLER/.git")" != "$H_CALLER" ] && echo 0 || echo "did not write: (44b) measures nothing" )"
fi

echo
echo "check-claim-safety selftest: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
