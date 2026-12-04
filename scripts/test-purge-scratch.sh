#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Bench of scripts/purge-scratch.sh. Each guard brings its MUTANT, and each mutant is checked
# MANUFACTURED (that it differs from the original) before its verdict is believed: a `sed` that does not match produces
# a mutant identical to the original, which dies of the neighboring guard and vouches for zero.
set -u -o pipefail
# Git isolation: this script pairs `mktemp -d` with `git`, and without sanitizing the
# environment a poisoned GIT_DIR points it at the real repo. Fail closed: not being able to
# sanitize is «could not isolate», never «no need to isolate». (Second leg of the
# fast lane that this bench turned red on main: lint:git-env, 2026-08-31.)
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
REPO_ROOT="${OLIVARES_ROOT:-$(git rev-parse --show-toplevel)}"
SUT="$REPO_ROOT/scripts/purge-scratch.sh"
d= H= H2= HOLDERS= TMP= SOCKS=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'kill ${HOLDERS:-} 2>/dev/null; rm -rf -- "${TMP:-}" "${SOCKS:-}" "${d:-}" "${H:-}" "${H2:-}"' EXIT
TMP=$(mktemp -d) || { echo "COULD NOT CHECK: mktemp -d failed" >&2; exit 2; }
# ⛔ THE FIXTURES THAT HOLD UNIX SOCKETS LIVE UNDER A SHORT /tmp BASE, NOT UNDER $TMPDIR. A socket's
# path must fit in sun_path (108 bytes with its NUL on Linux), and `nest` binds two sockets three
# levels below its base. Under the runner's TMPDIR, inside a workspace such as
# /home/runner/actions-runner-<org>-<repo>-2/_work/<repo>/<repo> (95 characters), the bind died with
# «OSError: AF_UNIX path too long» before a single row was judged. /tmp/olv-purge-sock.XXXXXX keeps
# the deepest socket near 55 bytes whatever the checkout's path.
SOCKS=$(mktemp -d /tmp/olv-purge-sock.XXXXXX) || { echo "COULD NOT CHECK: mktemp -d /tmp/olv-purge-sock.XXXXXX failed" >&2; exit 2; }
PASS=0; FAIL=0
check(){ local d="$1" e="$2" g="$3"
  if [ "$e" = "$g" ]; then printf 'ok   %-62s %s\n' "$d" "$g"; PASS=$((PASS+1))
  else printf 'FAIL %s expected [%s], got [%s]\n' "$d" "$e" "$g"; FAIL=$((FAIL+1)); fi; }

# ⛔ AN UNEXPECTED rc IS «COULD NOT LOOK», NEVER A PASS. Reader 47 raised it and the place
# where it happened is the worst possible: THIS script was born to cure the phantom-rc class and had it
# inside. Mechanism: almost all the rows check SURVIVAL (`[ -e ]`), so a mutant
# that dies instantly —`exit 2`, `exit 127`— deletes nothing and **all the survival rows
# pass**. The bench gave 23/0 on a script that had done nothing.
#
# `apply_run` demands that the run produced its verdict: the expected rc AND its summary line. If
# not, it returns a sentinel that no row accepts. And there are two rows that check it with decoys
# that exit 2 and 127: without them, this fix would be one more assertion without a witness.
apply_run(){ # 1=directory  2=script (defaults to SUT)  -> OK | COULD-NOT-CHECK(rc=N)
  local rc; bash "${2:-$SUT}" --apply "$1" > "$TMP/o" 2>&1; rc=$?
  if [ "$rc" != 0 ] || ! grep -q 'purge-scratch: deleted' "$TMP/o"; then echo "COULD-NOT-CHECK(rc=$rc)"; else echo OK; fi; }

# ⛔ A HOLDER IS SEEN IN PLACE BEFORE IT IS RELIED ON, AND IT OUTLIVES THE RUN IT GUARDS. The holders
# used to be `( …; sleep 30 ) &` followed by a blind `sleep 1`: on a loaded CI runner the purge's
# /proc scan outlasted the 30 seconds, the holder exited mid-run, and the guard rows went red on a
# tree whose guard was fine. Now each holder is the `sleep` itself (`exec`, so killing its pid kills
# what holds the fd or the cwd, and no orphan keeps the bench's output open), it lives 300 seconds,
# it is killed as soon as its rows are read and by the EXIT trap, and `held` waits until /proc shows
# it holding the path. A holder that never shows up makes the row's verdict HOLDER-NOT-IN-PLACE, which
# no row accepts: an fd that was never open proves nothing about the guard.
held(){ # 1=pid 2=cwd|fd/9 3=path -> 0 once /proc/<pid>/<2> resolves to <3>; 1 after 30 s
  local want i; want=$(realpath -m -- "$3")
  for i in $(seq 300); do
    [ "$(readlink "/proc/$1/$2" 2>/dev/null)" = "$want" ] && return 0
    sleep 0.1
  done
  return 1; }

# A new fixture per case: a bench that shares state does not measure what it thinks.
nest(){ local d; d=$(mktemp -d -p "$SOCKS"); mkdir -p "$d/wt-a" "$d/cc-socks" "$d/claude-1000"
  : > "$d/tmp.one"; : > "$d/junk.bin"
  python3 -c 'import socket,sys; s=socket.socket(socket.AF_UNIX); s.bind(sys.argv[1])' "$d/wt-a/bus.sock"
  python3 -c 'import socket,sys; s=socket.socket(socket.AF_UNIX); s.bind(sys.argv[1])' "$d/tmp.sock"
  printf '%s' "$d"; }

# --- the argument and the refusals -----------------------------------------------------------
check "(1) no directory -> rc 2" 2 "$( bash "$SUT" >"$TMP/o" 2>&1; echo $? )"
check "(1b) reports what it DOES honor (the env), not only what is missing" 0 "$( grep -q 'OLIVARES_SCRATCH_DIR' "$TMP/o"; echo $? )"
check "(2) nonexistent directory -> rc 2" 2 "$( bash "$SUT" "$TMP/no-such" >"$TMP/o" 2>&1; echo $? )"
check "(3) refuses /workspace, which is not scratch space" 2 "$( bash "$SUT" /workspace >"$TMP/o" 2>&1; echo $? )"
check "(4) also refuses /" 2 "$( bash "$SUT" / >"$TMP/o" 2>&1; echo $? )"

# --- the default mode does NOT delete -----------------------------------------------------------
N=$(nest)
bash "$SUT" "$N" > "$TMP/o" 2>&1
check "(5) defaults to DRY RUN and reports it" 0 "$( grep -q 'DRY RUN' "$TMP/o"; echo $? )"
check "(5b) the candidate file REMAINS" 0 "$( [ -f "$N/tmp.one" ] && echo 0 || echo 'deleted it without --apply' )"

# --- INCLUSION list: only what is named gets deleted -------------------------------------------
N=$(nest); check "(6-pre) the run produced its verdict" OK "$(apply_run "$N")"
check "(6) --apply deletes the file in a named class" 0 "$( [ ! -e "$N/tmp.one" ] && echo 0 || echo 'survived' )"
check "(6b) does NOT delete anything outside the named classes" 0 "$( [ -f "$N/junk.bin" ] && echo 0 || echo 'deleted something outside the named classes' )"

# --- the TYPE rules, even if the name matches ----------------------------------------------------
check "(7) a socket MATCHING the class is rejected by TYPE" 0 "$( [ -S "$N/tmp.sock" ] && echo 0 || echo 'deleted a socket' )"
check "(7b) the reason explains why it matters" 0 "$( grep -q 'must remain discoverable' "$TMP/o"; echo $? )"

# --- the guard I was missing: rm -rf is BLIND to type -----------------------------------------
check "(8) a directory CONTAINING a socket is rejected" 0 "$( [ -d "$N/wt-a" ] && echo 0 || echo 'deleted the directory containing the socket' )"
check "(8b) NAMES the socket protecting it" 0 "$( grep -q 'wt-a/bus.sock' "$TMP/o"; echo $? )"

# --- the untouchable names, checkable only with the classes open ------------------------
N=$(nest); check "(9-pre) the run produced its verdict" OK "$(OLIVARES_PURGE_DIR_CLASSES='*' apply_run "$N")"
check "(9) with classes set to '*', cc-socks survives by NAME" 0 "$( [ -d "$N/cc-socks" ] && echo 0 || echo 'deleted the bus socket' )"
check "(9b) claude-1000 also survives" 0 "$( [ -d "$N/claude-1000" ] && echo 0 || echo 'deleted the harness scratch space' )"
check "(9c) the reason calls them protected" 0 "$( grep -q 'protected name' "$TMP/o"; echo $? )"

# --- MUTANTES ---------------------------------------------------------------------------------
mutate(){ python3 - "$SUT" "$2" "$3" "$4" <<'PYEOF'
import sys
o=open(sys.argv[1]).read(); v=sys.argv[3]; n=sys.argv[4]
if o.count(v)!=1: sys.exit("the mutant pattern does not match exactly once: "+v[:50])
open(sys.argv[2],"w").write(o.replace(v,n,1))
PYEOF
}

# M1 · blind to what is INSIDE the directory: my cut of the bus comes back
mutate x "$TMP/m1.sh" 'dentro=$(find "$d" \( -type s -o -type p \) 2>/dev/null | head -3)' 'dentro=""'
check "(10a) M1 constructed and differs" 0 "$( [ -s "$TMP/m1.sh" ] && ! cmp -s "$SUT" "$TMP/m1.sh" && echo 0 || echo 'was not constructed' )"
N=$(nest); check "(10-pre) the mutant RAN (not a phantom rc)" OK "$(apply_run "$N" "$TMP/m1.sh")"
check "(10b) M1 DELETES the directory containing the socket" 0 "$( [ ! -e "$N/wt-a" ] && echo 0 || echo 'the mutant changed nothing: ineffective case' )"

# M2 · no list of names: with the classes open, the bus goes down
mutate x "$TMP/m2.sh" '_intocable(){ local n; for n in "${INTOCABLES[@]}"; do [ "$1" = "$n" ] && return 0; done; return 1; }' '_intocable(){ return 1; }'
check "(11a) M2 constructed and differs" 0 "$( [ -s "$TMP/m2.sh" ] && ! cmp -s "$SUT" "$TMP/m2.sh" && echo 0 || echo 'was not constructed' )"
N=$(nest); check "(11-pre) the mutant RAN (not a phantom rc)" OK "$(OLIVARES_PURGE_DIR_CLASSES='*' apply_run "$N" "$TMP/m2.sh")"
check "(11b) M2 deletes cc-socks" 0 "$( [ ! -e "$N/cc-socks" ] && echo 0 || echo 'the mutant changed nothing: ineffective case' )"

# M3 · no type check on files: it deletes the socket that matches the class
mutate x "$TMP/m3.sh" 'if [ -S "$f" ] || [ -p "$f" ]; then' 'if false; then'
check "(12a) M3 constructed and differs" 0 "$( [ -s "$TMP/m3.sh" ] && ! cmp -s "$SUT" "$TMP/m3.sh" && echo 0 || echo 'was not constructed' )"
N=$(nest); check "(12-pre) the mutant RAN (not a phantom rc)" OK "$(apply_run "$N" "$TMP/m3.sh")"
# ⛔ THIS CASE IS JUDGED BY THE MESSAGE, and the mutant itself discovered the reason: on neutralizing the
# type check the socket STILL survives, because the `[ -f ]` further down already excludes it.
# That is, my case (7) passed through a DIFFERENT guard from the one it named. What the branch contributes is
# the diagnostic —without it the socket silently drops off the list—, so what has to
# disappear with the mutant is the REASON, not the file.
check "(12b) M3 still does not delete it (protected by [ -f ], not the branch)" 0 \
  "$( [ -S "$N/tmp.sock" ] && echo 0 || echo 'deleted it' )"
check "(12c) but STOPS REPORTING why it preserves it" 0 \
  "$( grep -q 'tmp.sock' "$TMP/o" && echo 'still reports the reason: the mutant changed nothing' || echo 0 )"

# 15-17 · THE USE GUARDS, SEEN CUTTING WITH A REAL fd AND A REAL cwd. v1 did not have them and the
#         header talked about them: reader 47 deleted a file with an open descriptor and a
#         directory that was a process's cwd, with rc 0. These rows exist so that this
#         cannot happen again without the bench saying so, and they carry their NEGATIVE CONTROL next to them: if
#         the guard were too wide and rejected everything, the bench would come out equally green.
U=$(nest); : > "$U/tmp.conFD"
( exec 9< "$U/tmp.conFD"; exec sleep 300 ) >/dev/null 2>&1 & FDPID=$!; HOLDERS="$HOLDERS $FDPID"
# ⛔ The cwd goes in a directory WITHOUT a socket inside: `wt-a` has one, and then the socket
#    guard would reject it and this row would vouch for the wrong guard — the same defect that
#    mutant M3 taught me a while earlier. A row has to die by the leg it NAMES.
mkdir -p "$U/wt-cwd"
( cd "$U/wt-cwd" && exec sleep 300 ) >/dev/null 2>&1 & CWDPID=$!; HOLDERS="$HOLDERS $CWDPID"
if held "$FDPID" fd/9 "$U/tmp.conFD" && held "$CWDPID" cwd "$U/wt-cwd"; then
  V=$(OLIVARES_PURGE_DIR_CLASSES='wt-*' apply_run "$U")
else V=HOLDER-NOT-IN-PLACE; fi
check "(15-pre) the run produced its verdict" OK "$V"
check "(15) a file with an OPEN DESCRIPTOR is preserved" 0 "$( [ -f "$U/tmp.conFD" ] && echo 0 || echo 'deleted it with an open fd' )"
check "(15b) reports it with the reason" 0 "$( grep -q 'IN USE: a process has it open' "$TMP/o"; echo $? )"
check "(16) a directory used as a process CWD is preserved" 0 "$( [ -d "$U/wt-cwd" ] && echo 0 || echo 'deleted a live process cwd' )"
check "(16b) reports it" 0 "$( grep -q 'IN USE: a process has its working directory' "$TMP/o"; echo $? )"
check "(17) NEGATIVE CONTROL: the UNUSED file is deleted" 0 "$( [ ! -e "$U/tmp.one" ] && echo 0 || echo 'deletes nothing: the guard is too broad' )"

# 18 · MUTANT of the use guards: without them reader 47's case comes back
python3 - "$SUT" "$TMP/m18.sh" <<'PYEOF'
import sys
o=open(sys.argv[1]).read()
v='case "$u" in "$r"|"$r"/*) return 0;; esac'
n='case "$u" in __never_matches__) return 0;; esac'
if o.count(v)!=1: sys.exit("mutant 18 pattern does not match")
open(sys.argv[2],"w").write(o.replace(v,n,1))
PYEOF
check "(18a) M18 constructed and differs" 0 "$( [ -s "$TMP/m18.sh" ] && ! cmp -s "$SUT" "$TMP/m18.sh" && echo 0 || echo 'was not constructed' )"
U2=$(nest); : > "$U2/tmp.conFD"
( exec 9< "$U2/tmp.conFD"; exec sleep 300 ) >/dev/null 2>&1 & FDPID2=$!; HOLDERS="$HOLDERS $FDPID2"
check "(18-pre) the mutant RAN" OK "$(held "$FDPID2" fd/9 "$U2/tmp.conFD" && apply_run "$U2" "$TMP/m18.sh" || echo HOLDER-NOT-IN-PLACE)"
check "(18b) M18 DELETES the file with an open fd" 0 "$( [ ! -e "$U2/tmp.conFD" ] && echo 0 || echo 'the mutant changed nothing: ineffective case' )"
kill $FDPID $CWDPID $FDPID2 2>/dev/null; wait $FDPID $CWDPID $FDPID2 2>/dev/null

# 19-21 · THE SHAPE OF THE ENTRY. The use guards existed, were tested... and I had only
#         exercised them with `mktemp -d` paths, which are ABSOLUTE. Reader 47 passed a
#         RELATIVE one and the guards did not cut: `/proc/<pid>/cwd` and `/proc/<pid>/fd/*` always resolve
#         to absolute paths, and I compared against the path as it arrived. **Testing the function
#         with a single shape of its argument is not testing it.**
R1=$(nest); : > "$R1/tmp.conFD"
( exec 9< "$R1/tmp.conFD"; exec sleep 300 ) >/dev/null 2>&1 & RFD=$!; HOLDERS="$HOLDERS $RFD"
if held "$RFD" fd/9 "$R1/tmp.conFD"; then
  V=$( cd "$(dirname "$R1")" && OLIVARES_PURGE_DIR_CLASSES='wt-*' bash "$SUT" --apply "$(basename "$R1")" > "$TMP/o" 2>&1; echo $? )
else V=HOLDER-NOT-IN-PLACE; fi
check "(19-pre) with a RELATIVE path, the run produced its verdict" 0 "$V"
check "(19) the file with an open FD REMAINS" 0 \
  "$( [ -f "$R1/tmp.conFD" ] && echo 0 || echo 'a relative path bypasses the in-use guard' )"
check "(19b) reports it with its reason" 0 "$( grep -q 'IN USE' "$TMP/o"; echo $? )"
check "(20) NEGATIVE CONTROL: with a relative path, the UNUSED file is deleted" 0 \
  "$( [ ! -e "$R1/tmp.one" ] && echo 0 || echo 'deletes nothing: the guard is too broad' )"
kill $RFD 2>/dev/null; wait $RFD 2>/dev/null

# 21 · the SAME defect in the root refusal: it compared TEXT, so a `.` sitting in a dangerous
#      root did not match. With canonicalization first, it does.
check "(21) a RELATIVE path pointing to a dangerous root is rejected" 2 \
  "$( cd / && bash "$SUT" . > "$TMP/o" 2>&1; echo $? )"

# 22-24 · THE TWO HALVES OF THE COMPARISON. v3 canonicalized the ARGUMENT and compared against
#         `$HOME` **raw**: with HOME being a link to the scratch, the refusal did not fire and
#         reader 47 deleted a file with rc 0 and zero refusals. **Canonicalizing one half leaves the
#         guard just as blind.** And the class is tested, not the instance: `/tmp` may be a link
#         on another machine and the defect would be the same.
H=$(mktemp -d -p "$TMP"); mkdir -p "$H/real"; : > "$H/real/tmp.owned"; ln -sfn "$H/real" "$H/house"
RC22=$( HOME="$H/house" bash "$SUT" --apply "$H/real" > "$TMP/o" 2>&1; echo $? )
check "(22) a DIR resolving to \$HOME through a symlink is rejected" 2 "$RC22"
check "(22b) the reason names the resolved root" 0 "$( grep -q 'resolves to' "$TMP/o"; echo $? )"
check "(22c) the file REMAINS" 0 "$( [ -f "$H/real/tmp.owned" ] && echo 0 || echo 'deleted it' )"

# 23 · NEGATIVE CONTROL: with the same linked HOME, a real scratch is still purged —
#      if the refusal were too wide, the bench would come out equally green.
L=$(nest)
check "(23) NEGATIVE CONTROL: normal scratch space is still purged" OK "$( HOME="$H/house" apply_run "$L" )"
check "(23b) actually deleted the file in the named class" 0 \
  "$( [ ! -e "$L/tmp.one" ] && echo 0 || echo 'deleted nothing' )"

# 24 · MUTANT: comparing against the RAW reference goes back to the hole of 47
python3 - "$SUT" "$TMP/m24.sh" <<'PYEOF'
import sys
o=open(sys.argv[1]).read()
v='if [ "$DIR" = "$(_canon "$_raiz")" ]; then'
n='if [ "$DIR" = "$_raiz" ]; then'
if o.count(v)!=1: sys.exit("mutant 24 pattern does not match")
open(sys.argv[2],"w").write(o.replace(v,n,1))
PYEOF
check "(24a) M24 constructed and differs" 0 "$( [ -s "$TMP/m24.sh" ] && ! cmp -s "$SUT" "$TMP/m24.sh" && echo 0 || echo 'was not constructed' )"
H2=$(mktemp -d -p "$TMP"); mkdir -p "$H2/real"; : > "$H2/real/tmp.owned"; ln -sfn "$H2/real" "$H2/house"
( HOME="$H2/house" bash "$TMP/m24.sh" --apply "$H2/real" > "$TMP/o" 2>&1 )
check "(24b) M24 again DELETES contents under symlinked \$HOME" 0 \
  "$( [ ! -e "$H2/real/tmp.owned" ] && echo 0 || echo 'the mutant changed nothing: ineffective case' )"

# 25-27 · «ABSENT HOME» REGRESSION. With `${HOME:-}` the loop's fourth element was left EMPTY and
#         the next line skipped it: it worked, but the skip was SILENT — neither canonicalized nor
#         diagnosed. With the sentinel, the arm is compared and does not match: same effect, explicit.
#         And what has to be pinned is not just that it does not die, but that **the other three roots stay
#         protected** and that the normal purge keeps working. It is seen cutting, not assumed.
S1=$(nest)
check "(25) without HOME, normal scratch space is still purged" 0 \
  "$( env -u HOME bash "$SUT" --apply "$S1" > "$TMP/o" 2>&1; echo $? )"
check "(25b) actually deleted the file in the named class" 0 \
  "$( [ ! -e "$S1/tmp.one" ] && echo 0 || echo 'deleted nothing' )"
check "(26) without HOME, /workspace REMAINS protected" 2 \
  "$( env -u HOME bash "$SUT" /workspace > "$TMP/o" 2>&1; echo $? )"
check "(26b) / also remains protected" 2 "$( env -u HOME bash "$SUT" / > "$TMP/o" 2>&1; echo $? )"
check "(26c) /tmp also remains protected" 2 "$( env -u HOME bash "$SUT" /tmp > "$TMP/o" 2>&1; echo $? )"
check "(27) the sentinel is NOT accepted as a real root" 0 \
  "$( env -u HOME bash "$SUT" --apply "$S1" > "$TMP/o" 2>&1; grep -q 'sin-home' "$TMP/o" && echo 'names it during a normal purge' || echo 0 )"

# 28 · THE BATCHED SCAN FAILS CLOSED. The in-use set is read with one readlink per batch of links; a
#      readlink that resolves only ONE operand (busybox) would leave the set EMPTY, and an empty set
#      says «nothing is in use»: the purge would delete under a live process with rc 0. The shim below
#      is such a readlink, first on PATH; the run must refuse to look, and delete nothing.
mkdir -p "$TMP/one-operand"
printf '#!/bin/sh\n[ "$1" = -- ] && shift\n[ "$#" -gt 1 ] && { echo "readlink: extra operand" >&2; exit 1; }\nexec %s -- "$1"\n' \
  "$(command -v readlink)" > "$TMP/one-operand/readlink"; chmod +x "$TMP/one-operand/readlink"
N=$(nest)
check "(28) a one-operand readlink is COULD NOT LOOK (rc 2)" 2 \
  "$( PATH="$TMP/one-operand:$PATH" bash "$SUT" --apply "$N" > "$TMP/o" 2>&1; echo $? )"
check "(28b) and says why" 0 "$( grep -q 'does not resolve several links' "$TMP/o"; echo $? )"
check "(28c) and deleted nothing" 0 "$( [ -f "$N/tmp.one" ] && echo 0 || echo 'deleted with an empty in-use set' )"

# 13-14 · THE DECOYS THAT VOUCH FOR THE SENTINEL. Without them, «I reject the unexpected rcs» would be an
#         assertion without a witness — exactly what this script exists not to be.
printf '#!/usr/bin/env bash\nexit 2\n'   > "$TMP/decoy2.sh"
printf '#!/usr/bin/env bash\nexit 127\n' > "$TMP/decoy127.sh"
N=$(nest)
check "(13) a script exiting 2 does NOT count as a run" "COULD-NOT-CHECK(rc=2)" "$(apply_run "$N" "$TMP/decoy2.sh")"
check "(13b) the fixture remains INTACT, which previously concealed the defect" 0 "$( [ -f "$N/tmp.one" ] && echo 0 || echo 'deleted it' )"
check "(14) a script exiting 127 does not count either" "COULD-NOT-CHECK(rc=127)" "$(apply_run "$N" "$TMP/decoy127.sh")"

echo
echo "purge-scratch selftest: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
