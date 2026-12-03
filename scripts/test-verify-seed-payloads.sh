#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Battery for `scripts/verify-seed-payloads.py`. It tests what the script PROMISES, not that it starts:
# the `rc` contract in both of its halves and the secret guard SEEING IT BLOCK and SEEING IT LET
# THROUGH — a control that rejects everything passes any «rejects» test.
#
# ⛔ WHY THERE ARE MUTANTS HERE AND NOT JUST CASES. A green case over a healthy control does not prove that the
#    control does anything: it proves that today it does not get in the way. The mutants below COMPILE and RUN, and each
#    one has to KILL its case. If a mutant survives, the row that covers it covers nothing, and
#    this battery exits 1 saying which.
#
# ⛔ AND NO ENGINE IS NEEDED. The expensive half of the verification (the payloads) requires a live one, but the
#    CONTRACT —the rc and the guard— does not, and tying it to an engine would leave it unrun in the gate. Here the
#    «could not look» path is tested with a port where nobody is listening, which is literally the
#    condition that rc describes.
set -u -o pipefail

# ⛔ THE AMBIENT GIT ENVIRONMENT OVERRIDES `-C` AND THE cwd. With `GIT_DIR` exported —and git exports it
# from ANY linked worktree, that is, from any parallel session— the
# throwaway repositories of this battery would be driven to the LIVE repository. Measured on
# 2026-08-06: it left the branch of PR #526 pointing at a fixture commit. It fails closed: a
# sanitizer that is missing is «could not isolate», never «no need to isolate».
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
SCRIPT="$ROOT_DIR/scripts/verify-seed-payloads.py"
WORKDIR="$(mktemp -d)"
trap 'rm -rf "$WORKDIR"' EXIT

# Preflight (the reviewer/44): without python3 the suite cannot measure anything.
# Report rc 2 instead of failing every case as if the script were defective.
if ! command -v python3 >/dev/null 2>&1; then
	printf 'test-verify-seed-payloads: COULD NOT CHECK: python3 is not on PATH\n' >&2
	exit 2
fi

ok=0
fail=0

pass_case() { printf 'ok   %s\n' "$1"; ok=$((ok + 1)); }
fail_case() { printf 'FAIL %s\n' "$1"; fail=$((fail + 1)); }

# rc_de <script> <args...> — print the exit code, not the script output.
# Retain diagnostics (the reviewer/44, A-08). Discarding them let any rc 2 satisfy a case,
# including unrelated engine failure, URL typos or argparse rejection. A mutant
# must prove its named branch: save output and require matches_message to match the
# case's claimed cause.
OUTPUT="$WORKDIR/output.txt"
rc_of() {
	local g="$1"
	shift
	python3 "$g" "$@" >"$OUTPUT" 2>&1
	printf '%s' "$?"
}

# matches_message <pattern> — true if the LAST captured output contains it.
matches_message() { command grep -qE "$1" "$OUTPUT"; }

# ── mutant_verdict / verdict_readable ─────────────────────────────────────────────────────────
# ⛔ THIS HARNESS REPORTED «SURVIVED» ON AN rc 2, and a reader caught it after the battery itself
#    had already been bitten once: further down there is a comment telling that a moved
#    anchor left the mutant UNBUILT and the message said it had survived. That anchor was
#    fixed and NOT the harness, so the trap stayed set for the next one.
#
#    `rc_of` runs `python3 <file>`: if the mutant was not written —because its `assert` fired when
#    the anchor moved— python exits 2 with «can't open file», and the `else` of each case sang it
#    as survival. **A «could not look» read as a verdict is the most expensive class in
#    this house**, and here it also INVERTS THE SIGN: a harness failure is read as a failure of the
#    code, which is where nobody is going to look.
#
#    And there is a fourth confusion of the same kind: a mutant that exits rc 1 **with ANOTHER message** died
#    in an earlier leg and does NOT accredit the case that names it — the `else` also called it
#    survival. There are FOUR states, not two, and each one is called by its name.
mutant_verdict() { # $1 mutant file · $2 message pattern · rest: subject args
	local m="$1" patron="$2"
	shift 2
	if [ ! -s "$m" ]; then
		printf 'COULDNOTCHECK:mutant was not built (missing or empty file); no artifact means no verdict'
		return
	fi
	local r
	r="$(rc_of "$m" "$@")"
	case "$r" in
	1)
		if matches_message "$patron"; then
			printf 'KILLED'
		else
			printf 'COULDNOTCHECK:rc 1 with a different diagnostic; the mutant failed in an earlier leg'
		fi
		;;
	2) printf 'COULDNOTCHECK:rc 2 means COULD NOT CHECK, not survival' ;;
	0) printf 'SURVIVED' ;;
	*) printf 'COULDNOTCHECK:unexpected rc %s' "$r" ;;
	esac
}

# verdict_readable <file> — rc 0 if the mutant left a READABLE verdict in that file.
# ⛔ The cases judged by FILE already had a fail-closed builder, but their internal check
#    (`grep -q <mark>`) confuses «the mutant produced no verdict» with «it survived»: if the
#    run blows up, the file does not carry the mark and the `else` sings it as survival. The same
#    sign inversion, through another door.
verdict_readable() {
	if [ ! -s "$1" ]; then
		return 1
	fi
	if command grep -qiE 'Traceback|COULD NOT LOOK' "$1"; then
		return 1
	fi
	return 0
}

# ── 0-bis · THE HARNESS MEASURES ITSELF ───────────────────────────────────────────────────
# ⛔ THIS BATTERY REPORTED «SURVIVED» ON AN rc 2 and it had already bitten it ONCE: there is
#    a comment, further down, telling that a moved anchor left a mutant unbuilt and the message
#    said it had survived. **That anchor was fixed and NOT the harness**, so the trap stayed
#    set — and a reader found it again. A defect you already know about and do not close comes back.
#
#    These cases are for `mutant_verdict` and `verdict_readable`, not for the subject: without them, the
#    next harness regression is silent again. Five directions, one per state.
fake_subject() { # $1 = name · $2 = rc · $3 = message
	# ⛔ `%r` DOES NOT EXIST in the shell's printf (it is Python's). The first version used it and wrote
	#    broken files: the two fake subjects exited rc 1 by SyntaxError, and the harness classified them
	#    —correctly— as «died by ANOTHER message». This very case sang it out loud.
	{
		printf 'import sys\n'
		printf 'print("""%s""", file=sys.stderr)\n' "$3"
		printf 'sys.exit(%s)\n' "$2"
	} >"$WORKDIR/$1.py"
	python3 -c 'import ast,sys; ast.parse(open(sys.argv[1]).read())' "$WORKDIR/$1.py" ||
		fail_case "COULD NOT CHECK: fake subject $1 is invalid Python; the harness self-check is invalid"
}
fake_subject f_dies 1 'blocked unexpectedly: valid locator here'
fake_subject f_other 1 'I blew up for a COMPLETELY different reason'
fake_subject f_cannot 2 'COULD NOT LOOK: I am missing the file'
fake_subject f_alive 0 'all fine, I blocked nothing'

# ⛔ THE REASON IS DEMANDED, NOT THE PREFIX, and a reader caught this on the FIRST version of this
#    very case. Comparing with `case "$v" in "$2"*)` all THREE «could not check» states passed
#    with any reason: a harness that collapsed them into one would have stayed green. That is,
#    the case that exists to accredit that FOUR states are distinguished only distinguished TWO — the
#    same defect it cures, committed in its witness.
#
#    `KILLED` and `SURVIVED` are compared WHOLE (`=`), not by prefix. `COULDNOTCHECK` is checked ADDITIONALLY by
#    a piece of its reason, different in each case.
# ⛔ `${v%%:*}` TRUNCATED AT THE FIRST COLON, and a reader caught this on the version that
#    boasted of comparing «whole»: it was true of the PREFIX. `KILLED:whatever` gave head
#    `KILLED` and passed, so a harness that hung a tail on a clean verdict survived
#    27/0. Third round of the same family in this file, and each round has been finer:
#    prefix -> reason -> TAIL. Now `KILLED` and `SURVIVED` go ALONE, with no colon or anything after.
expect_verdict() { # $1 = file · $2 = exact verdict · $3 = piece of reason (empty if not applicable) · $4 = label
	local v
	v="$(mutant_verdict "$1" 'blocked unexpectedly: valid locator')"
	if [ -z "$3" ]; then
		# KILLED / SURVIVED: the verdict goes ALONE. Literal comparison, no slicing.
		if [ "$v" != "$2" ]; then
			fail_case "the harness misclassified $4: returned '$v', expected exactly '$2' with no suffix"
			return 1
		fi
		return 0
	fi
	# COULDNOTCHECK: prefix with its colon, AND its concrete reason.
	case "$v" in
	"$2":*) : ;;
	*)
		fail_case "the harness misclassified $4: returned '$v', expected '$2:' with its reason"
		return 1
		;;
	esac
	if ! command grep -qF "$3" <<<"$v"; then
		fail_case "the harness returned the right verdict for $4 but the wrong reason: got '$v', expected '$3'"
		return 1
	fi
	return 0
}

harness_failures=0
expect_verdict "$WORKDIR/f_dies.py" KILLED '' 'mutant killed by its own diagnostic' || harness_failures=1
expect_verdict "$WORKDIR/f_other.py" COULDNOTCHECK 'a different diagnostic' 'mutant exits 1 with a different diagnostic' || harness_failures=1
expect_verdict "$WORKDIR/f_cannot.py" COULDNOTCHECK 'rc 2 means COULD NOT CHECK' 'mutant exits 2' || harness_failures=1
expect_verdict "$WORKDIR/f_alive.py" SURVIVED '' 'mutant that survives' || harness_failures=1
expect_verdict "$WORKDIR/never-exists.py" COULDNOTCHECK 'was not built' 'mutant was not built' || harness_failures=1
if [ "$harness_failures" = "0" ]; then
	pass_case "the harness separates all FOUR states: killed, survived, could not check, and failed for a different diagnostic"
fi

: >"$WORKDIR/empty.txt"
printf 'Traceback (most recent call last):\n  File "x"\n' >"$WORKDIR/crashes.txt"
printf 'MISSING-BLOCK something\n' >"$WORKDIR/good.txt"
if verdict_readable "$WORKDIR/empty.txt"; then
	fail_case "verdict_readable accepts an EMPTY file: a mutant with no output could be classified as surviving"
elif verdict_readable "$WORKDIR/crashes.txt"; then
	fail_case "verdict_readable accepts a traceback: a crashed run could be classified as surviving"
elif ! verdict_readable "$WORKDIR/good.txt"; then
	fail_case "verdict_readable rejects a readable verdict: the harness would accept no cases"
else
	pass_case "verdict_readable distinguishes missing or crashed verdicts from an unblocked case"
fi

# ── 1 · the secret guard, healthy: it blocks what it should and lets through what it should ────
r="$(rc_of "$SCRIPT" x x x --autocomprobar)"
if [ "$r" = "0" ]; then
	pass_case "the secret guard self-check passes (rc 0)"
else
	fail_case "the self-check should exit 0; got $r"
fi

# ── 2 · MUTANT: the guard stops recognizing credential shapes ─────────────────────────────
# It has to KILL case 1. If it survives, case 1 proves nothing.
m1="$WORKDIR/m1.py"
python3 - "$SCRIPT" "$m1" <<'PY'
import sys
src = open(sys.argv[1]).read()
mut = src.replace("CREDENTIAL_SHAPES = [", "CREDENTIAL_SHAPES = [] and [")
assert mut != src, "mutant 1 was not applied: the test would exercise the healthy script"
open(sys.argv[2], "w").write(mut)
PY
v="$(mutant_verdict "$m1" 'FAIL  did not block: aws-access-key' x x x --autocomprobar)"
case "$v" in
KILLED) pass_case "the mutant that disables the guard is KILLED and names the fixture it allowed through" ;;
SURVIVED) fail_case "the mutant that disables the guard SURVIVED (rc 0): case 1 provides no coverage" ;;
*) fail_case "COULD NOT CHECK: no verdict for the guard-disabling mutant: ${v#COULDNOTCHECK:}" ;;
esac

# ── 3 · MUTANT: the guard blocks too much (rejects the legitimate locators) ───────────────
# The NON-FIRE direction. Without this case, a guard that rejects EVERYTHING would pass cases 1 and 2.
m2="$WORKDIR/m2.py"
python3 - "$SCRIPT" "$m2" <<'PY'
import sys
src = open(sys.argv[1]).read()
# ⛔ THE ANCHOR MOVED WITH THE PERSISTENT-CONTEXT CURE, and the case came out red with a message
# that said «SURVIVED» when what was happening is that the mutant WAS NOT BUILT (rc 2). It is re-anchored
# to today's line. The misleading message is recorded here: an rc 2 and a live mutant are not the
# same thing, and this branch confused them.
# ⛔ SECOND TIME THIS ANCHOR MOVES BECAUSE OF A CURE OF MINE (first the persistent context, now
# the move to roots). It is anchored to the FUNCTION that decides, not to the line that uses it: it is what moves the
# least, and if that changed too, the fail-closed says so instead of counting a green.
old = "    return any(r in norm for r in SECRET_ROOTS)"
new = "    return True  # MUTANT: blocks too much, including the legitimate locators"
mut = src.replace(old, new)
assert mut != src, "mutant 2 was not applied"
open(sys.argv[2], "w").write(mut)
PY
v="$(mutant_verdict "$m2" 'blocked unexpectedly: valid locator' x x x --autocomprobar)"
case "$v" in
KILLED) pass_case "the overly broad guard mutant is KILLED and names the valid locator it rejected" ;;
SURVIVED) fail_case "the overly broad guard mutant SURVIVED (rc 0): rejecting everything would pass the tests" ;;
*) fail_case "COULD NOT CHECK: no verdict for the overly broad guard mutant: ${v#COULDNOTCHECK:}" ;;
esac

# ── 3-bis · MUTANT: the scope guard lets an `estate` stop through ─────────────────────────
# It is the script's only OWN prohibition —the engine accepts `estate` without a murmur— and therefore the
# only one that has no second net underneath. If this mutant survives, the script can freeze the
# whole estate and leave the other fifteen captures denied.
m2b="$WORKDIR/m2b.py"
python3 - "$SCRIPT" "$m2b" <<'PY2'
import sys
src = open(sys.argv[1]).read()
old = '    if body.get("scope_kind") != "agent":'
new = '    if False:'
mut = src.replace(old, new)
assert mut != src, "mutant 2b was not applied"
open(sys.argv[2], "w").write(mut)
PY2
v="$(mutant_verdict "$m2b" 'scope guard did NOT block' x x x --autocomprobar)"
case "$v" in
KILLED) pass_case 'the mutant that disables the scope guard is KILLED and names the scope it allowed through' ;;
SURVIVED) fail_case "the scope guard mutant SURVIVED (rc 0): an estate shutdown would be sent" ;;
*) fail_case "COULD NOT CHECK: no verdict for the scope guard mutant: ${v#COULDNOTCHECK:}" ;;
esac

# ── 2-bis · MUTANT: ONE shape is removed and its fixture has to be left unaccredited ──────
# ⛔ IT IS THE CURE FOR A-05, AND THE CASE THAT DID NOT EXIST BEFORE. With the fixtures not declaring their shape, a
#    `sk-…` covered by TWO regexes survived the mutant that removed one of them. Now each
#    fixture names the shape that has to block it, so removing `openai-like-key` leaves its fixture
#    unblocked (or blocked by another) and the self-test fails. If this mutant survives, the
#    accreditation accredits nothing.
m1b="$WORKDIR/m1b.py"
python3 - "$SCRIPT" "$m1b" <<'PY'
import sys, re
src = open(sys.argv[1]).read()
mut = re.sub(r'\n *\("openai-like-key", re\.compile\([^\n]*\),', '', src, count=1)
assert mut != src, "mutant 1b was not applied"
open(sys.argv[2], "w").write(mut)
PY
v="$(mutant_verdict "$m1b" 'did not block: openai' x x x --autocomprobar)"
case "$v" in
KILLED) pass_case "removing one format is KILLED and names the fixture that verifies it" ;;
SURVIVED) fail_case "the format-removal mutant SURVIVED (rc 0): the fixtures verify nothing" ;;
*) fail_case "COULD NOT CHECK: no verdict for the format-removal mutant: ${v#COULDNOTCHECK:}" ;;
esac

# ── 3-ter · MUTANT: the 40-hex shape fires again WITHOUT context ──────────────────────────
# ⛔ It is the non-fire direction of a shape that ALMOST stays unconditional. The legacy global Cloudflare
#    key is 40 hex and a git SHA is too: with the pure shape, an entry that
#    cites `a5433047d14e6ef418a6f438e837e188f030f430` would be cut as if it were a credential. The
#    mutant puts it back in the unconditional list and the two SHA fixtures have to kill it.
m7="$WORKDIR/m7.py"
python3 - "$SCRIPT" "$m7" <<'PY'
import sys
src = open(sys.argv[1]).read()
old = "        k = _normalized_key(key_name) if key_name else \"\""
new = "        k = \"apikey\"  # MUTANT: the context is always taken as good"
mut = src.replace(old, new)
assert mut != src, "mutant 7 was not applied"
open(sys.argv[2], "w").write(mut)
PY
v="$(mutant_verdict "$m7" 'blocked unexpectedly: git SHA' x x x --autocomprobar)"
case "$v" in
KILLED) pass_case "the mutant without CONTEXT is KILLED and names the Git SHA it incorrectly blocked" ;;
SURVIVED) fail_case "the context-free mutant SURVIVED (rc 0): the guard would block valid Git SHAs" ;;
*) fail_case "COULD NOT CHECK: no verdict for the context-free mutant: ${v#COULDNOTCHECK:}" ;;
esac

# ── 3-quater · ABSENCE · two HERMETIC witnesses, one per inversion ────────────────────────
# ⛔ WITHOUT THESE TWO CASES, THE FAIL-CLOSED BRANCH WAS COVERED BY NOTHING — and the worst is that the live pass
#    came out 9/0 and seemed to cover it. Measured: the mutants that reopen ONLY `k not in theirs` (nested
#    level) or ONLY `k not in row` (top level) SURVIVE both against the engine, with rc 0.
#    The reason was given by the reader and it is the lesson: **the nine surfaces are COMPLETE, so a
#    key is never missing and the branch is never exercised.** The live measurement proves COMPATIBILITY —that
#    making it fail-closed breaks nothing—, not BEARING. It is the family of «a cell that survives its
#    mutant measures zero and is read as coverage».
#
#    The witnesses are hermetic on purpose: they call `revalidate` with a fabricated row that
#    lacks the key. Each one kills ONE inversion, and that is why there are two and not one.
if python3 - "$SCRIPT" <<'PY'
import importlib.util, sys
s = importlib.util.spec_from_file_location("v", sys.argv[1])
m = importlib.util.module_from_spec(s)
s.loader.exec_module(m)
mine = {"server_ref": "mcp.github", "transport": "stdio",
       "secret_refs": [{"name": "T", "ref_kind": "env", "ref": "T"}]}
failures = []
# (a) TOP-LEVEL absence: `transport` is missing
ok, problems = m.revalidate({"server_ref": "mcp.github",
                         "secret_refs": [{"name": "T", "ref_kind": "env", "ref": "T"}]}, mine)
if ok or not any("transport" in x for x in problems):
    failures.append(f"missing top-level key was not identified: ok={ok} errors={problems}")
# (b) NESTED absence: `ref` is missing inside secret_refs[0]
ok, problems = m.revalidate({"server_ref": "mcp.github", "transport": "stdio",
                         "secret_refs": [{"name": "T", "ref_kind": "env"}]}, mine)
if ok or not any("secret_refs[0].ref" in x for x in problems):
    failures.append(f"missing NESTED key was not identified: ok={ok} errors={problems}")
# (c) no-fire: the complete row revalidates clean
ok, problems = m.revalidate(dict(mine), mine)
if not ok:
    failures.append(f"an IDENTICAL row was marked as different: {problems}")
if failures:
    print(failures)
    sys.exit(1)
sys.exit(0)
PY
then
	pass_case "missing top-level and nested fields are identified by path; the complete row passes"
else
	fail_case "the fail-closed branch does not identify a missing key: revalidation is fail-open again"
fi

# ── 3-quinquies · the TWO ABSENCE MUTANTS, killed BY THEIR MESSAGE ────────────────────────
# ⛔ THREE THINGS THIS CASE GOT WRONG, AND ALL THREE WERE FOUND BY A READER OR BY ITS OWN OUTPUT.
#
#  1 · THE MUTANT MANUFACTURED A CRASH, NOT THE REGRESSION. `if False:` made the flow fall into
#      `compare(v, theirs[k], …)` with the key missing ⇒ **KeyError: 'ref'**, and my witness counted that
#      as «killed». A mutant that blows up accredits nothing: it does not reproduce what you want to catch and
#      hides the difference between «it did not detect» and «it broke». The REAL regression was `continue`
#      —fail-open— which is literally what the code did before the cure.
#  2 · IT WAS ACCREDITED BY rc, not by message. Any non-zero was good enough.
#  3 · And the exception was not caught, so a failure of the BATTERY was read as a success of the case.
#
# Now the witness returns THREE states —flagged / not-flagged / BLEW UP— and each one is judged
# differently: blowing up is an error OF THE BATTERY and comes out red saying so.
absence_state() {   # <file.py> <top|nested> -> prints flagged|silent|EXCEPTION:<type>
	python3 - "$1" "$2" <<'PY'
import importlib.util, sys
s = importlib.util.spec_from_file_location("v", sys.argv[1])
m = importlib.util.module_from_spec(s)
s.loader.exec_module(m)
mine = {"server_ref": "x", "transport": "stdio",
       "secret_refs": [{"name": "T", "ref_kind": "env", "ref": "T"}]}
rows = {
    "top": {"server_ref": "x",
                 "secret_refs": [{"name": "T", "ref_kind": "env", "ref": "T"}]},
    "nested": {"server_ref": "x", "transport": "stdio",
                "secret_refs": [{"name": "T", "ref_kind": "env"}]},
}
expected_msg = {"top": "transport: persisted row is MISSING this key",
          "nested": "secret_refs[0].ref: persisted row is MISSING this key"}
try:
    ok, problems = m.revalidate(rows[sys.argv[2]], mine)
except Exception as e:
    print(f"EXCEPTION:{type(e).__name__}")
    sys.exit(0)
if ok:
    print("silent")
elif any(expected_msg[sys.argv[2]] in x for x in problems):
    print("flagged")
else:
    print("other:" + "; ".join(problems)[:60])
PY
}

# positive control of the witness itself, in its two dimensions
for dim in top nested; do
	e="$(absence_state "$SCRIPT" "$dim")"
	if [ "$e" = "flagged" ]; then
		pass_case "the healthy script identifies missing field $dim with its exact diagnostic"
	else
		fail_case "the healthy script should identify missing field $dim; got $e"
	fi
done

# MUTANT A · the NESTED absence goes back to being fail-open (`continue`, the REAL regression)
mA="$WORKDIR/mA.py"
python3 - "$SCRIPT" "$mA" <<'PY'
import sys
src = open(sys.argv[1]).read()
old = ('                    problems.append(f"{route}.{k}: persisted row is MISSING this key")\n'
         '                    continue\n')
mut = src.replace(old, '                    continue\n', 1)
assert mut != src, "mutant A was not applied"
open(sys.argv[2], "w").write(mut)
PY
eA="$(absence_state "$mA" "nested")"
eA_sup="$(absence_state "$mA" "top")"
case "$eA" in
	silent)
		if [ "$eA_sup" = "flagged" ]; then
			pass_case "MUTANT A fails the NESTED dimension and leaves the top-level dimension intact"
		else
			fail_case "MUTANT A also changed the top-level dimension ($eA_sup): the dimensions are not separated"
		fi ;;
	EXCEPTION:*) fail_case "MUTANT A CRASHED ($eA): a broken mutant verifies nothing" ;;
	*) fail_case "MUTANT A survived or returned a different result: $eA" ;;
esac

# MUTANT B · the TOP-LEVEL absence goes back to being fail-open
mB="$WORKDIR/mB.py"
python3 - "$SCRIPT" "$mB" <<'PY'
import sys
src = open(sys.argv[1]).read()
old = ('        if k not in row:\n'
         '            problems.append(f"{k}: persisted row is MISSING this key")\n'
         '            continue\n')
mut = src.replace(old, '        if k not in row:\n            continue\n', 1)
assert mut != src, "mutant B was not applied"
open(sys.argv[2], "w").write(mut)
PY
eB="$(absence_state "$mB" "top")"
eB_nested="$(absence_state "$mB" "nested")"
case "$eB" in
	silent)
		if [ "$eB_nested" = "flagged" ]; then
			pass_case "MUTANT B fails the TOP-LEVEL dimension and leaves the nested dimension intact"
		else
			fail_case "MUTANT B also changed the nested dimension ($eB_nested): the dimensions are not separated"
		fi ;;
	EXCEPTION:*) fail_case "MUTANT B CRASHED ($eB): a broken mutant verifies nothing" ;;
	*) fail_case "MUTANT B survived or returned a different result: $eB" ;;
esac

# ── 4 · the «could not look» rc: a port where nobody is listening ────────────────────────
# A free port is chosen by LOOKING, not by assuming: `/proc/net/tcp` with python3, because this box's `awk`
# is mawk and has NO `strtonum` — a probe with it gives the EMPTY list and that is read as
# «nothing is listening». It is the failure that cost two false readings on 2026-08-30.
dead_port="$(python3 - <<'PY'
ports = set()
for f in ("/proc/net/tcp", "/proc/net/tcp6"):
    try:
        for ln in open(f).read().splitlines()[1:]:
            p = ln.split()
            if len(p) > 3 and p[3] == "0A":
                ports.add(int(p[1].split(":")[1], 16))
    except OSError:
        pass
print(next(p for p in range(29101, 29400) if p not in ports))
PY
)"
r="$(rc_of "$SCRIPT" "http://127.0.0.1:$dead_port" tok ten)"
if [ "$r" = "2" ]; then
	pass_case "an unreachable engine exits 2 (COULD NOT CHECK), rather than 0 or 1"
else
	fail_case "an unreachable engine should exit 2; got $r"
fi

# ── 5 · MUTANT: blindness is confused with cleanliness ────────────────────────────────────
# The most expensive defect in this repository according to the canon (rule 5): treating «could not look»
# as «clean». This mutant commits it, and case 4 has to kill it.
m3="$WORKDIR/m3.py"
python3 - "$SCRIPT" "$m3" <<'PY'
import sys
src = open(sys.argv[1]).read()
old = "RC_CLEAN, RC_REJECTED, RC_UNAVAILABLE = 0, 1, 2"
new = "RC_CLEAN, RC_REJECTED, RC_UNAVAILABLE = 0, 1, 0"
mut = src.replace(old, new)
assert mut != src, "mutant 3 was not applied"
open(sys.argv[2], "w").write(mut)
PY
r="$(rc_of "$m3" "http://127.0.0.1:$dead_port" tok ten)"
if [ "$r" = "0" ]; then
	pass_case "case 4 detects the mutant that reports an unmeasured result as clean"
else
	fail_case "mutant 3 did not produce the 0 that case 4 detects (got $r): case 4 does not distinguish it"
fi

# ── 6 · the script declares its not-viables, and that is not prose: it is the list that avoids sending
#        someone to attempt the impossible. If it disappears, this row says so.
if python3 - "$SCRIPT" <<'PY'
import sys, re
src = open(sys.argv[1]).read()
m = re.search(r"^NOT_VIABLE = \[(.*?)^\]", src, re.S | re.M)
sys.exit(0 if m and "eventing" in m.group(1) else 1)
PY
then
	pass_case "the script still declares eventing unavailable through the API"
else
	fail_case "eventing is absent from NOT_VIABLE: the engine was repaired or the finding was lost"
fi

# ── 7 · OPTIONAL, with an engine: the claude-policy chain has to DIE without `revision` ───
# It is the only case that needs a live engine, so it goes behind a variable. ⛔ And when it does NOT
# run it SAYS SO in so many words: a skipped case printed as an `ok` is the defect this
# battery hunts in others. The mutant removes `revision` from the check-in body, which is
# EXACTLY what step 10 of the plan says; if it survives, the chain does not cover its own finding.
if [ -n "${OLIVARES_VERIFY_ENGINE:-}" ] && [ -n "${OLIVARES_VERIFY_TOKEN:-}" ] && [ -n "${OLIVARES_VERIFY_TENANT:-}" ]; then
	m4="$WORKDIR/m4.py"
	python3 - "$SCRIPT" "$m4" <<'PY'
import sys
src = open(sys.argv[1]).read()
old = '        checkin_body = {"scope": scope, "revision": revision,'
new = '        checkin_body = {"scope": scope,'
mut = src.replace(old, new)
assert mut != src, "mutant 4 was not applied"
open(sys.argv[2], "w").write(mut)
PY
	healthy="$(rc_of "$SCRIPT" "$OLIVARES_VERIFY_ENGINE" "$OLIVARES_VERIFY_TOKEN" "$OLIVARES_VERIFY_TENANT")"
	dead_port="$(rc_of "$m4" "$OLIVARES_VERIFY_ENGINE" "$OLIVARES_VERIFY_TOKEN" "$OLIVARES_VERIFY_TENANT")"
	if [ "$healthy" = "0" ] && [ "$dead_port" = "1" ] && matches_message 'omitted .revision.: SHA attestation was never evaluated'; then
		pass_case "against a live engine: the chain passes (0), and its mutant without review is KILLED for missing drift"
	else
		fail_case "against a live engine, expected healthy=0/mutant=1; got healthy=$healthy/mutant=$dead_port"
	fi
	# ── 8 · the `agents` marker is BEARING, and here it shows ───────────────────────────────
	# ⛔ THIS CASE EXISTS BECAUSE I ALMOST TOOK CREDIT FOR SOMEONE ELSE'S CONTROL. On the other surfaces the
	#    duplicate is rejected by the SERVER with a 409, so a mutant that blinds the marker
	#    produces no duplicates and the marker seems bearing without being so. `/v1/agents` is the measured
	#    exception: it does NOT deduplicate ANYTHING — three POSTs with the same `external_id` give three agents, and the
	#    empty body also creates. Here, and only here, the marker IS what prevents the duplicate, and
	#    the way to prove it is BY COUNTING ROWS, not by reading the rc.
	count_agents() {
		printf 'Authorization: Bearer %s\n' "$OLIVARES_VERIFY_TOKEN" | curl -sf -H @- \
			-H "X-Olivares-Tenant: $OLIVARES_VERIFY_TENANT" \
			"$OLIVARES_VERIFY_ENGINE/v1/agents" 2>/dev/null |
			python3 -c 'import sys,json;print(len(json.load(sys.stdin).get("items") or []))' 2>/dev/null || printf 'COULD_NOT_CHECK'
	}
	m5="$WORKDIR/m5.py"
	python3 - "$SCRIPT" "$m5" <<'PY'
import sys
src = open(sys.argv[1]).read()
mut = src.replace("        if isinstance(f, dict) and f.get(field) == value:",
                  "        if False:  # MUTANT: the marker sees no row")
assert mut != src, "mutant 5 was not applied"
open(sys.argv[2], "w").write(mut)
PY
	before="$(count_agents)"
	rc_of "$SCRIPT" "$OLIVARES_VERIFY_ENGINE" "$OLIVARES_VERIFY_TOKEN" "$OLIVARES_VERIFY_TENANT" >/dev/null
	with_marker="$(count_agents)"
	rc_of "$m5" "$OLIVARES_VERIFY_ENGINE" "$OLIVARES_VERIFY_TOKEN" "$OLIVARES_VERIFY_TENANT" >/dev/null
	without_marker="$(count_agents)"
	if [ "$before" = "COULD_NOT_CHECK" ] || [ "$with_marker" = "COULD_NOT_CHECK" ] || [ "$without_marker" = "COULD_NOT_CHECK" ]; then
		fail_case "could not count agents (before=$before with=$with_marker without=$without_marker): no count means no verdict"
	elif [ "$before" = "$with_marker" ] && [ "$without_marker" -gt "$with_marker" ]; then
		pass_case "the agents marker is REQUIRED: with it $before->$with_marker; without it ->$without_marker"
	else
		fail_case "the agents marker did not act as required (before=$before with=$with_marker without=$without_marker)"
	fi
	# ── 10 · A-06 · revalidation has to see INSIDE the nested values ─────────────────────────
	# ⛔ The previous version only compared top-level scalars, so a `secret_refs` with
	#    another locator was read as «revalidated». The mutant changes ONLY a nested field of the
	#    `capabilities` payload —the `server_ref` marker is not touched—, so the row still
	#    matches by marker and differs inside. It has to exit 2.
	m8="$WORKDIR/m8.py"
	python3 - "$SCRIPT" "$m8" <<'PY'
import sys
src = open(sys.argv[1]).read()
old = '"ref": "GITHUB_TOKEN",'
new = '"ref": "OTHER_LOCATOR",'
mut = src.replace(old, new, 1)
assert mut != src, "mutant 8 was not applied"
open(sys.argv[2], "w").write(mut)
PY
	rc_of "$SCRIPT" "$OLIVARES_VERIFY_ENGINE" "$OLIVARES_VERIFY_TOKEN" "$OLIVARES_VERIFY_TENANT" >/dev/null
	r="$(rc_of "$m8" "$OLIVARES_VERIFY_ENGINE" "$OLIVARES_VERIFY_TOKEN" "$OLIVARES_VERIFY_TENANT")"
	if [ "$r" = "2" ] && matches_message 'secret_refs\[0\]\.ref'; then
		pass_case "a changed NESTED field exits 2 and names secret_refs[0].ref"
	elif [ "$r" = "2" ]; then
		fail_case "exited 2 without naming secret_refs[0].ref: nested inspection is unverified"
	else
		fail_case "a changed nested field should exit 2; got $r: nested fields escape revalidation"
	fi

	# ── 9 · A-02 · a row with MY marker and ANOTHER body has to exit rc 2 ─────────────────────
	# ⛔ IT IS THE HALF OF THE LEDGER THAT CANNOT BE SEEN ON ITS OWN. That a pass exits 0 with everything «revalidated» does not
	#    prove that revalidation COMPARES: a revalidation that always returned True would pass it just the same. The
	#    mutant changes the `alerting` payload (min_severity high -> low) WITHOUT touching its marker,
	#    so the seeded row still matches by name and differs in the body. It has to exit
	#    2 —«I cannot assert that this payload is verified»—, never 0 nor 1.
	m6="$WORKDIR/m6.py"
	python3 - "$SCRIPT" "$m6" <<'PY'
import sys
src = open(sys.argv[1]).read()
old = '"name": "sec-high-to-siem", "destination": "siem", "min_severity": "high"'
new = '"name": "sec-high-to-siem", "destination": "siem", "min_severity": "low"'
mut = src.replace(old, new)
assert mut != src, "mutant 6 was not applied"
open(sys.argv[2], "w").write(mut)
PY
	# it is seeded first with the HEALTHY script, so that the row exists with the good body
	rc_of "$SCRIPT" "$OLIVARES_VERIFY_ENGINE" "$OLIVARES_VERIFY_TOKEN" "$OLIVARES_VERIFY_TENANT" >/dev/null
	r="$(rc_of "$m6" "$OLIVARES_VERIFY_ENGINE" "$OLIVARES_VERIFY_TOKEN" "$OLIVARES_VERIFY_TENANT")"
	if [ "$r" = "2" ] && matches_message 'SAME MARKER, DIFFERENT BODY.*min_severity'; then
		pass_case "matching marker with a different body exits 2 and names min_severity"
	elif [ "$r" = "2" ]; then
		fail_case "exited 2 for a different reason: the verdict does not identify the min_severity mismatch"
	else
		fail_case "matching marker with a different body should exit 2; got $r"
	fi
	# ── 11 · A-06b · the protocol-binding CHAIN also revalidates the body ─────────────────────
	# ⛔ It used to return «already seeded» comparing ONLY `binding_key`, so a spec with my key and
	#    another `peer_authority` exited rc 0 without anyone looking inside. The mutant changes the body
	#    without touching the marker: it has to exit 2 AND NAME the field, not just any 2.
	m9="$WORKDIR/m9.py"
	python3 - "$SCRIPT" "$m9" <<'PY'
import sys
src = open(sys.argv[1]).read()
old = '"peer_authority": "https://partner.acme.example",'
new = '"peer_authority": "https://other.acme.example",'
mut = src.replace(old, new, 1)
assert mut != src, "mutant 9 was not applied"
open(sys.argv[2], "w").write(mut)
PY
	rc_of "$SCRIPT" "$OLIVARES_VERIFY_ENGINE" "$OLIVARES_VERIFY_TOKEN" "$OLIVARES_VERIFY_TENANT" >/dev/null
	r="$(rc_of "$m9" "$OLIVARES_VERIFY_ENGINE" "$OLIVARES_VERIFY_TOKEN" "$OLIVARES_VERIFY_TENANT")"
	if [ "$r" = "2" ] && matches_message 'peer_authority'; then
		pass_case "a spec with my binding_key and a different body exits 2 and names peer_authority"
	elif [ "$r" = "2" ]; then
		fail_case "exited 2 without naming peer_authority: body revalidation is unverified"
	else
		fail_case "a spec with a different body should exit 2; got $r"
	fi

else
	printf 'SKIPPED  cases 7 through 11 (live engine) did not run:\n'
	printf '         set OLIVARES_VERIFY_ENGINE / _TOKEN / _TENANT to exercise them.\n'
	printf '         This is unmeasured: the claude-policy chain, required agents marker,\n'
	printf '         and ledger revalidation remain UNCHECKED in this run.\n'
fi

mutate_file() { # $1 source · $2 target · $3 old · $4 new → rc 0 if it ended up built
	# ⛔ This battery had no builder: each mutant carried its loose `assert`, and a moved anchor
	#    produced an rc 2 that the case read as «it survived». Fail-closed and with the file
	#    named.
	python3 - "$1" "$2" "$3" "$4" <<'PYMF' || return 1
import sys
source, dest, old, new = sys.argv[1:5]
src = open(source, encoding="utf8").read()
if old not in src:
    sys.stderr.write("    ⛔ anchor is absent from %s: %r\n" % (source, old[:70]))
    sys.exit(1)
mut = src.replace(old, new, 1)
if mut == src:
    sys.stderr.write("    ⛔ replacement made no change\n"); sys.exit(1)
compile(mut, dest, "exec")
open(dest, "w", encoding="utf8").write(mut)
PYMF
	[ -s "$2" ] || return 1
	! cmp -s "$1" "$2" || return 1
	return 0
}

# ── E · THE GUARD IS NOT DISABLED BY WRAPPING THE VALUE ────────────────────────────────────
# ⛔ MEASURED BEFORE CURING, on the function itself, with a value that matches no SHAPE:
#      {"password": "hunter2"}        -> cortaba
#      {"password": ["hunter2"]}      -> PASABA
#      {"password": {"v": "hunter2"}} -> PASABA
#    The key rule required `isinstance(v, str)`, so a list or an object skipped it. And
#    propagating the key name was NOT enough: when descending into a nested dict, `key_name` becomes the
#    INNER one («v») and the «I am under password» context is lost. A state that survives
#    the descent is needed. A guard that a list disables is not a guard: it is a convention about
#    how to write the payload.
#
#    The case measures BOTH DIRECTIONS: the four forms with a secret have to be blocked, and the two
#    legitimate ones —including the documented exemption of `ref` with `ref_kind: env`— have to pass. Without
#    the second half, «blocks everything» would be green.
judge_guard() { # $1 = subject script; prints «label<TAB>blocks|passes» per case
	SUBJECT="$1" python3 - <<'PYE'
import importlib.util, os, sys
spec = importlib.util.spec_from_file_location("v", os.environ["SUBJECT"])
v = importlib.util.module_from_spec(spec); sys.modules["v"] = v; spec.loader.exec_module(v)
CASES = [
    ("direct", {"password": "hunter2-sin-forma"}, True),
    ("list", {"password": ["hunter2-sin-forma"]}, True),
    ("object", {"password": {"v": "hunter2-sin-forma"}}, True),
    ("nested", {"a": {"password": "hunter2-sin-forma"}}, True),
    ("legit-ref", {"secret_refs": [{"ref": "MY_VAR", "ref_kind": "env"}]}, False),
    ("legit-note", {"name": "demo", "note": "hello"}, False),
]
for label, body, should in CASES:
    try:
        v.guard_no_secrets(body); blocked = False
    except v.SecretInPayload:
        blocked = True
    except Exception as e:
        print("%s\tREVIENTA(%s)" % (label, type(e).__name__)); continue
    print("%s\t%s" % (label, "ok" if blocked == should else ("MISSING-BLOCK" if should else "EXCESS-BLOCK")))
PYE
}
judge_guard "$SCRIPT" >"$WORKDIR/guard.txt" 2>&1 || true
if [ ! -s "$WORKDIR/guard.txt" ]; then
	fail_case "COULD NOT CHECK: the guard check returned no output"
elif command grep -q . <(command awk -F'\t' '$2 != "ok"' "$WORKDIR/guard.txt"); then
	fail_case "the secret guard does not cover all six formats: $(command awk -F'\t' '$2 != "ok" {printf "%s=%s ", $1, $2}' "$WORKDIR/guard.txt")"
else
	pass_case "the guard blocks all FOUR secret formats, including wrapped lists and objects, and accepts both valid formats"
fi

# Its mutant: without the state that persists, wrapping the value disables it again.
if mutate_file "$SCRIPT" "$WORKDIR/mGuard.py" \
	'        if under_secret and node.strip():' \
	'        if False:  # MUTANT: the secret context stops persisting while descending'; then
	judge_guard "$WORKDIR/mGuard.py" >"$WORKDIR/guard-mut.txt" 2>&1 || true
	if ! verdict_readable "$WORKDIR/guard-mut.txt"; then
		fail_case "COULD NOT CHECK: the persistent-context mutant produced no readable verdict in $WORKDIR/guard-mut.txt"
	elif command grep -q 'MISSING-BLOCK' "$WORKDIR/guard-mut.txt"; then
		pass_case "without persistent state, the wrapped value escapes again: case E verifies that protection"
	else
		fail_case "the persistent-context mutant SURVIVED: case E verifies nothing"
	fi
else
	fail_case "could not build the persistent-context mutant: no artifact means no verdict"
fi

# ── F · A 403 IS NOT «THE ESTATE IS EMPTY» ──────────────────────────────────────────────
# ⛔ `resolve_refs` did `s, b = engine.request(...)` in BOTH of its reads and **never looked at `s`**:
#    a 403 ended up in `json.loads(b).get("items") or []`, the list came out empty, and the script
#    published «the estate does not have a single named agent». It blamed the SEEDING for a
#    PERMISSIONS failure — the class the header of this file condemns. And a 2xx with a non-JSON body
#    blew up with `JSONDecodeError`, which comes out as rc 1 when it is rc 2.
#
#    The case separates the FOUR situations, because the value is in telling them apart: could-not-read,
#    changed-shape, unreadable-body and truly-empty all looked like the last one.
judge_refs() { # $1 = subject script; prints «case<TAB>verdict»
	SUBJECT="$1" python3 - <<'PYF'
import importlib.util, os, sys
spec = importlib.util.spec_from_file_location("v", os.environ["SUBJECT"])
v = importlib.util.module_from_spec(spec); sys.modules["v"] = v; spec.loader.exec_module(v)


class Double:
    def __init__(self, st, body):
        self.st, self.body = st, body

    def request(self, method, route, body=None):
        return self.st, self.body


CASES = [
    ("403", Double(403, '{"error":"forbidden"}'), "could not be read"),
    ("no-json", Double(200, "<html>oops</html>"), "non-JSON body"),
    ("no-items", Double(200, '{"other":1}'), "without the `items` key"),
    ("really-empty", Double(200, '{"items":[]}'), "no named agents"),
]
for label, engine, expect_verdict in CASES:
    try:
        v.resolve_refs(engine)
        print("%s\tNO-CORTA" % label)
    except v.CouldNotCheck as e:
        print("%s\t%s" % (label, "ok" if expect_verdict in str(e) else "WRONG-MESSAGE"))
    except Exception as e:
        print("%s\tREVIENTA(%s)" % (label, type(e).__name__))
PYF
}
judge_refs "$SCRIPT" >"$WORKDIR/refs.txt" 2>&1 || true
if [ ! -s "$WORKDIR/refs.txt" ]; then
	fail_case "COULD NOT CHECK: the resolve_refs check returned no output"
elif command grep -q . <(command awk -F'\t' '$2 != "ok"' "$WORKDIR/refs.txt"); then
	fail_case "resolve_refs does not separate all four conditions: $(command awk -F'\t' '$2 != "ok" {printf "%s=%s ", $1, $2}' "$WORKDIR/refs.txt")"
else
	pass_case "resolve_refs separates 403, non-JSON bodies, changed response shape, and empty results, each with its own diagnostic"
fi

# Its mutant: without looking at the status, the 403 is read as an empty estate.
if mutate_file "$SCRIPT" "$WORKDIR/mRefs.py" \
	'        if not (200 <= st < 300):' \
	'        if False:  # MUTANT: the status stops being checked'; then
	judge_refs "$WORKDIR/mRefs.py" >"$WORKDIR/refs-mut.txt" 2>&1 || true
	if ! verdict_readable "$WORKDIR/refs-mut.txt"; then
		fail_case "COULD NOT CHECK: the status mutant produced no readable verdict in $WORKDIR/refs-mut.txt"
	elif command grep -qE '^403\s+(WRONG-MESSAGE|CRASHES)' "$WORKDIR/refs-mut.txt"; then
		pass_case "ignoring status stops identifying the 403: case F verifies that inspection"
	else
		fail_case "the status mutant SURVIVED: case F verifies nothing ($(cat "$WORKDIR/refs-mut.txt" | tr '\n' ' '))"
	fi
else
	fail_case "could not build the status mutant: no artifact means no verdict"
fi

# ── G · «IT IS NOT ON THIS PAGE» IS NOT «IT IS NOT SEEDED» ─────────────────────────────────
# ⛔ `seeded_row` asked for the list WITHOUT `limit` and walked only what came back, without looking at
#    `has_more` —this API's pagination signal, 144 occurrences in the tree—. Past the page size,
#    an ALREADY SEEDED row was read as absent and the caller resends the payload:
#    **duplicate seeding from believing an absence that has not been checked**. And in a full estate
#    —which is the state in which captures are taken— that is the NORMAL case, not the rare one.
#
#    The THREE directions matter and that is why the case measures them: present, truly-absent and
#    cannot-know. Without the third, the other two keep passing and the hole stays open.
judge_pagination() { # $1 = subject script
	SUBJECT="$1" python3 - <<'PYG'
import importlib.util, os, sys
spec = importlib.util.spec_from_file_location("v", os.environ["SUBJECT"])
v = importlib.util.module_from_spec(spec); sys.modules["v"] = v; spec.loader.exec_module(v)


class Double:
    def __init__(self, body):
        self.body = body

    def request(self, method, route, body=None):
        return 200, self.body


CASE = {"marker": ("name", "my-row"), "list_path": "/v1/x", "under": "items"}
TESTS = [
    ("present", '{"items":[{"name":"my-row"}],"has_more":true}', "found"),
    ("truly-absent", '{"items":[{"name":"another"}],"has_more":false}', "absent"),
    ("cannot-know", '{"items":[{"name":"another"}],"has_more":true}', "rc2"),
]
for label, body, expect_verdict in TESTS:
    try:
        r = v.seeded_row(Double(body), CASE, {})
        got = "found" if r else "absent"
    except v.CouldNotCheck:
        got = "rc2"
    except Exception as e:
        got = "CRASHES(%s)" % type(e).__name__
    print("%s\t%s" % (label, "ok" if got == expect_verdict else "gave-%s" % got))
PYG
}
judge_pagination "$SCRIPT" >"$WORKDIR/pag.txt" 2>&1 || true
if [ ! -s "$WORKDIR/pag.txt" ]; then
	fail_case "COULD NOT CHECK: the pagination check returned no output"
elif command grep -q . <(command awk -F'\t' '$2 != "ok"' "$WORKDIR/pag.txt"); then
	fail_case "seeded_row does not separate all three outcomes: $(command awk -F'\t' '$2 != "ok" {printf "%s=%s ", $1, $2}' "$WORKDIR/pag.txt")"
else
	pass_case "seeded_row distinguishes present, absent, and unknown results: has_more no longer implies absence"
fi

# Its mutant: without looking at `has_more`, «another page» is read again as «not seeded».
if mutate_file "$SCRIPT" "$WORKDIR/mPag.py" \
	'    if isinstance(j, dict) and j.get("has_more"):' \
	'    if False:  # MUTANT: has_more stops being checked'; then
	judge_pagination "$WORKDIR/mPag.py" >"$WORKDIR/pag-mut.txt" 2>&1 || true
	if ! verdict_readable "$WORKDIR/pag-mut.txt"; then
		fail_case "COULD NOT CHECK: the has_more mutant produced no readable verdict in $WORKDIR/pag-mut.txt"
	elif command grep -q 'cannot-know	gave-absent' "$WORKDIR/pag-mut.txt"; then
		pass_case "ignoring has_more treats more pages as absence: case G verifies that inspection"
	else
		fail_case "the has_more mutant SURVIVED: case G verifies nothing ($(tr '\n' ' ' <"$WORKDIR/pag-mut.txt"))"
	fi
else
	fail_case "could not build the has_more mutant: no artifact means no verdict"
fi

# ── H · A DIAGNOSTIC DOES NOT PICK THE CAUSE IT HAS NOT MEASURED ─────────────────────────────
# ⛔ `_diagnose` returned ONE cause for a symptom with several, and presented it as «the REAL
#    cause». MEASURED over the tree: **86 sites** emit `invalid JSON body` and only **22** use
#    `DisallowUnknownFields`, so «unknown fields» is right at most a quarter of the time
#    — and not even there is it the only one: the same message comes out of malformed JSON, of a type that does not match and
#    of a body that could not be read. A diagnostic that is right 1 time in 4 and sounds sure sends
#    whoever reads it to the wrong place WITH CONFIDENCE, which is worse than having none.
judge_diagnostic() { # $1 = subject script; prints «test<TAB>verdict»
	SUBJECT="$1" python3 - <<'PYI'
import importlib.util, os, sys
spec = importlib.util.spec_from_file_location("v", os.environ["SUBJECT"])
v = importlib.util.module_from_spec(spec); sys.modules["v"] = v; spec.loader.exec_module(v)
d = v._diagnose("400: invalid JSON body")
print("lists-alternatives\t%s" % ("ok" if ("(2)" in d and "(4)" in d) else "NO"))
print("does-not-pick-one\t%s" % ("ok" if "cannot be determined here" in d else "NO"))
print("measured-count\t%s" % ("ok" if "22 of the 86" in d else "NO"))
print("other-empty-message\t%s" % ("ok" if v._diagnose("other input") == "" else "NO"))
PYI
}
judge_diagnostic "$SCRIPT" >"$WORKDIR/diag.txt" 2>&1 || true
if [ ! -s "$WORKDIR/diag.txt" ]; then
	fail_case "COULD NOT CHECK: the diagnostic check returned no output"
elif command grep -q . <(command awk -F'\t' '$2 != "ok"' "$WORKDIR/diag.txt"); then
	fail_case "the diagnostic fails its requirements: $(command awk -F'\t' '$2 != "ok" {printf "%s ", $1}' "$WORKDIR/diag.txt")"
else
	pass_case "the diagnostic lists candidate causes, states that they cannot be distinguished here, and includes its measured count"
fi

# Its mutant: if it goes back to returning A SINGLE cause bare, the case dies.
if mutate_file "$SCRIPT" "$WORKDIR/mDiag.py" \
	'        return ("Generic 400. The engine does not identify the cause, and it cannot be determined here. Candidates are "' \
	'        return ("the handler rejects UNKNOWN fields without identifying which one"  # MUTANT  ("'; then
	judge_diagnostic "$WORKDIR/mDiag.py" >"$WORKDIR/diag-mut.txt" 2>&1 || true
	if ! verdict_readable "$WORKDIR/diag-mut.txt"; then
		fail_case "COULD NOT CHECK: the single-cause mutant produced no readable verdict in $WORKDIR/diag-mut.txt"
	elif command grep -q . <(command awk -F'\t' '$2 != "ok"' "$WORKDIR/diag-mut.txt"); then
		pass_case "case H detects a return to a single cause"
	else
		fail_case "the single-cause mutant SURVIVED: case H verifies nothing"
	fi
else
	fail_case "could not build the diagnostic mutant: no artifact means no verdict"
fi

# ── I · WHAT A LOCAL GUARD CUTS IS NOT RECORDED AS «EXERCISED» ───────────────────────────────
# ⛔ The ledger defines «exercised» as «the payload was sent and the engine judged it», and TWO branches
#    recorded it over payloads that the LOCAL guards cut — which never left this machine.
#    Certifying a call that was not made, the same class as the consent chain.
#    `blocked` is terminal —the cut was deliberate and correct— but it is counted APART.
without_exercised=""
for pat in 'secret guard' 'scope guard'; do
	if command grep -q "record(ident, \"exercised\", f\"blocked by the $pat" "$SCRIPT"; then
		without_exercised="$without_exercised $pat"
	fi
done
if [ -n "$without_exercised" ]; then
	fail_case "a local guard still records blocked payloads as 'exercised':$without_exercised"
elif ! command grep -q 'blocked_n = sum(1 for e in state.values() if e == "blocked")' "$SCRIPT"; then
	fail_case "guards no longer record 'exercised', but 'blocked' states are not counted and vanish from the summary"
elif ! command grep -q 'blocked_n} blocked' "$SCRIPT"; then
	fail_case "'blocked' states are counted but not printed: a state missing from the LEDGER does not inform the user"
else
	pass_case "a local guard records 'blocked', counts it separately, and includes it in the LEDGER"
fi

# ── J · THE SECRET KEY IS RECOGNIZED BY ROOT, NOT BY EXACT EQUALITY ──────────────────────
# ⛔ MEASURED BEFORE CURING: the list had 17 exact names and of TWELVE realistic names SEVEN
#    passed clean — `secret_key`, `secretKey`, `api_secret`, `signing_secret`, `auth_key`,
#    `webhook_token`, `db_password`. Exactly the shapes an operator writes: it covered `password`
#    but not `db_password`, and `clientsecret` but not `api_secret`. A closed list of
#    exact names for an OPEN space of names is not a guard: it is a bet on how someone will
#    name their field.
#
#    The case measures BOTH directions, and the second is the one that prevents «block everything»: the exemption
#    `secret_refs` is the container of LOCATORS, the pattern this script exists to teach.
judge_keys() { # $1 = subject script
	SUBJECT="$1" python3 - <<'PYJ'
import importlib.util, os, sys
spec = importlib.util.spec_from_file_location("v", os.environ["SUBJECT"])
v = importlib.util.module_from_spec(spec); sys.modules["v"] = v; spec.loader.exec_module(v)
MUST_BLOCK = ["secret_key", "secretKey", "api_secret", "signing_secret", "auth_key",
                "webhook_token", "db_password", "client_secret", "password", "token"]
MUST_PASS = ["secret_refs", "name", "note", "scope", "external_id"]
for k in MUST_BLOCK:
    print("%s\t%s" % (k, "ok" if v.is_secret_key(k) else "PASSES"))
for k in MUST_PASS:
    print("%s\t%s" % (k, "EXCESS-BLOCK" if v.is_secret_key(k) else "ok"))
PYJ
}
judge_keys "$SCRIPT" >"$WORKDIR/keys.txt" 2>&1 || true
if [ ! -s "$WORKDIR/keys.txt" ]; then
	fail_case "COULD NOT CHECK: the key check returned no output"
elif command grep -q . <(command awk -F'\t' '$2 != "ok"' "$WORKDIR/keys.txt"); then
	fail_case "the guard does not recognize secret roots: $(command awk -F'\t' '$2 != "ok" {printf "%s=%s ", $1, $2}' "$WORKDIR/keys.txt")"
else
	pass_case "secret keys are recognized by ROOT across all ten realistic formats, and secret_refs is still accepted"
fi

# Its mutant: going back to exact equality, the seven operator shapes slip through.
if mutate_file "$SCRIPT" "$WORKDIR/mKeys.py" \
	'    return any(r in norm for r in SECRET_ROOTS)' \
	'    return norm in SECRET_ROOTS  # MUTANT: goes back to exact equality'; then
	judge_keys "$WORKDIR/mKeys.py" >"$WORKDIR/keys-mut.txt" 2>&1 || true
	n=$(command awk -F'\t' '$2 == "PASSES"' "$WORKDIR/keys-mut.txt" | wc -l)
	if [ "$n" -ge 5 ]; then
		pass_case "exact equality lets $n of the ten formats escape: case J verifies root matching"
	else
		fail_case "the exact-equality mutant let only $n formats escape: case J does not verify root matching"
	fi
else
	fail_case "could not build the exact-equality mutant: no artifact means no verdict"
fi

# ── C · CONSENT IS EXERCISED, NOT INHERITED FROM THE FIRST ROW ───────────────────────────
# ⛔ `chain_redteam_consent` judged on `rows[0]` of a list that BELONGS TO THE TENANT and comes
#    PAGINATED: that first row does not have to be the one this script seeds, and it may belong to another
#    lane. If it was already authorized, the chain returned CLEAN **without sending a single POST**, and the
#    ledger recorded it as «exercised» — which the ledger itself defines as «the payload was sent and the
#    engine judged it». Certifying a call that was not made.
#
#    The double serves a list where the FIRST is already authorized and the SECOND is not, and NOTES which
#    route receives the POST: the case does not only look at the rc, it looks that the POST went out and against WHICH.
cat > "$WORKDIR/double-consent.py" <<'PYC'
import http.server, importlib.util, json, os, subprocess, sys, threading

POSTS = []
ALREADY = {"id": "foreign-from-another-lane", "name": "foreign", "authorized": True}
MINE = {"id": "mine-unauthorized", "name": "mine", "authorized": False}


class H(http.server.BaseHTTPRequestHandler):
    def _json(self, obj, code=200):
        c = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(c)))
        self.end_headers(); self.wfile.write(c)

    def do_GET(self):
        if self.path.startswith("/v1/m/redteam/targets"):
            # The ALREADY AUTHORIZED one goes FIRST on purpose: it is the trap.
            self._json({"items": [ALREADY, MINE]})
        else:
            self._json({"items": []})

    def do_POST(self):
        POSTS.append(self.path)
        n = int(self.headers.get("Content-Length") or 0)
        self.rfile.read(n)
        self._json({"authorized": True, "authorized_by": "bench@olivares.ai"})

    def log_message(self, *a):
        pass


srv = http.server.HTTPServer(("127.0.0.1", 0), H)
threading.Thread(target=srv.serve_forever, daemon=True).start()
base = "http://127.0.0.1:%d" % srv.server_port
spec = importlib.util.spec_from_file_location("v", sys.argv[1])
v = importlib.util.module_from_spec(spec); sys.modules["v"] = v; spec.loader.exec_module(v)
engine = v.Engine(base, "tok", "ten") if hasattr(v, "Engine") else None
if engine is None:
    print("NOENGINE"); raise SystemExit(0)
rc, msg = v.chain_redteam_consent(engine, {})
srv.shutdown()
print("rc=%s posts=%s msg=%s" % (rc, POSTS, msg[:90]))
PYC
if ! command grep -q 'class Engine' "$SCRIPT"; then
	fail_case "COULD NOT CHECK: the script has no Engine class; the test double cannot be built"
else
	output="$(python3 "$WORKDIR/double-consent.py" "$SCRIPT" 2>&1)"
	if command grep -q 'NOENGINE' <<<"$output"; then
		fail_case "COULD NOT CHECK: the test double could not instantiate the script Engine"
	elif command grep -q "posts=\['/v1/m/redteam/targets/mine-unauthorized/authorize'\]" <<<"$output"; then
		pass_case "consent is exercised on the unauthorized row: a POST is sent to the correct row"
	elif command grep -q 'posts=\[\]' <<<"$output"; then
		fail_case "the chain returned without sending a POST, and the first row belonged elsewhere: it certifies an unperformed action ($output)"
	else
		fail_case "the POST reached an unexpected route: $output"
	fi
fi

# Its mutant: if it goes back to judging on `rows[0]` and returning clean when it is already authorized,
# case C has to die — with no POST and with the first row foreign.
python3 - "$SCRIPT" "$WORKDIR/mConsent.py" <<'PYM'
import ast, sys
src = open(sys.argv[1], encoding="utf8").read()
old = "    unauthorized = [f for f in rows if not f.get(\"authorized\")]"
if old not in src:
    sys.stderr.write("    the script no longer selects by `unauthorized`; the mutant cannot be built\n")
    sys.exit(1)
i = src.index(old)
j = src.index("    target = unauthorized[0]", i) + len("    target = unauthorized[0]")
mut = src[:i] + ("    target = rows[0]  # MUTANT: goes back to the first row\n"
                 "    if target.get(\"authorized\"):\n"
                 "        return RC_CLEAN, \"already authorized; I will not repeat it\"") + src[j:]
ast.parse(mut)
open(sys.argv[2], "w", encoding="utf8").write(mut)
PYM
if [ -s "$WORKDIR/mConsent.py" ] && ! cmp -s "$SCRIPT" "$WORKDIR/mConsent.py"; then
	mut_out="$(python3 "$WORKDIR/double-consent.py" "$WORKDIR/mConsent.py" 2>&1)"
	if command grep -q 'posts=\[\]' <<<"$mut_out"; then
		pass_case "returning to rows[0] certifies the chain without a POST: case C verifies row selection"
	else
		fail_case "the rows[0] mutant SURVIVED: case C does not verify row selection ($mut_out)"
	fi
else
	fail_case "could not build the rows[0] mutant: no artifact means no verdict"
fi

# ── D · THE BASE URL DOES NOT COME OUT LITERAL ON EITHER OUTPUT ──────────────────────────
# ⛔ THIS SCRIPT HAD NO REDACTION AT ALL, and it was the only one of the four that was missing. The FIRST
#    line of the report printed `args.base_url` verbatim —and it is exactly the line that gets pasted into a
#    mailbox or a PR— and several exceptions were concatenated with `{e}`. It is tested with an
#    ARBITRARY credential that the script cannot know: if only the remembered values were covered, this would leak.
SEC_D='sk-ARBITRARY-BENCH-SECRET-99'
leak_url() { # $1 = subject script; rc 0 = COVERED
	local out
	# ⛔ THE URL IS MALFORMED ON PURPOSE, and it took me two attempts to see it. With an unreachable host the
	#    message is «URLError: <urlopen error Name or service not known>» and it DOES NOT CONTAIN the URL: the
	#    case passed for a trivial reason, measuring nothing. With `://` the `Request` throws
	#    `ValueError: unknown url type: '<the ENTIRE URL>'`, which is the path by which the
	#    credential really comes out. Measured: that way the mutant leaks at line 18 and the subject covers it.
	out="$(python3 "$1" "://user:$SEC_D@host/" tok ten 2>&1)"
	command grep -qF "$SEC_D" <<<"$out" && return 1
	return 0
}
if leak_url "$SCRIPT"; then
	pass_case "an arbitrary credential in the base URL appears in neither stdout nor stderr"
else
	fail_case "the base URL exposes its credential verbatim: the output boundary does not cover this script"
fi

# Its mutant: if the first line of the report goes back to a raw `print`, it leaks.
# ⛔ THE MUTANT IS ANCHORED TO THE PATH THIS CASE REALLY WALKS, and I correct it here because it went wrong for me the
#    first time: it mutated the report line, which with an unreachable engine NEVER
#    runs —the run dies earlier, at `/healthz`—, so the mutant «did not leak» and the case
#    counted it red without the cure having anything to do with it. A mutant only accredits the leg it
#    NAMES if the case goes through that line. The report one stays cured and without a mutant of its own, and
#    I say so instead of pretending to cover it: exercising it requires a live engine.
python3 - "$SCRIPT" "$WORKDIR/mRed.py" <<'PYD'
import ast, sys
src = open(sys.argv[1], encoding="utf8").read()
# The BEARING line of this path is the `raise`, not the `print`: the message already arrives redacted, and
# mutating the print leaks nothing. It is mutated where the credential enters the text.
old = '            raise CouldNotCheck(redacta(f"{method} {route}: {type(e).__name__}: {e}")) from e'
if old not in src:
    sys.stderr.write("    cannot find the redacted CouldNotCheck raise\n"); sys.exit(1)
mut = src.replace(old,
                  '            raise CouldNotCheck(f"{method} {route}: {type(e).__name__}: {e}") from e',
                  1)
mut = mut.replace('        print(redacta(f"verify-seed-payloads: COULD NOT LOOK: {e}"), file=sys.stderr)',
                  '        print(f"verify-seed-payloads: COULD NOT LOOK: {e}", file=sys.stderr)', 1)
mut = mut.replace('    instala_excepthook(redacta, "verify-seed-payloads")',
                  '    pass  # MUTANT: no boundary for exceptions', 1)
ast.parse(mut)
open(sys.argv[2], "w", encoding="utf8").write(mut)
PYD
if [ -s "$WORKDIR/mRed.py" ] && ! cmp -s "$SCRIPT" "$WORKDIR/mRed.py"; then
	if ! leak_url "$WORKDIR/mRed.py"; then
		pass_case "removing the boundary at the report line LEAKS the credential: case D verifies redaction"
	else
		fail_case "the boundary-removal mutant does not leak: case D verifies nothing"
	fi
else
	fail_case "could not build the boundary mutant: no artifact means no verdict"
fi

# ── K · A COMMUNITY ENGINE IS NOT A SEEDING FAILURE: claude-policy is Business ────────────────
# ⛔ Fleet managed settings (publish, artifact, check-in, drift) answer 501 naming Business on a
#    Community engine. Without this the plain case and the claude-policy chain came out rc 1
#    "rejected" against Community, which blamed the SEEDING for an edition. The verdict is a third
#    thing, "Business only", and it is TERMINAL (the engine ruled: it said this is not its edition).
#
#    And the honest way out is NARROW: only those two ids, only a 501 whose `error.message` says
#    "Business" with that spelling, and only if `/v1/server-info` says `community`. Anything else
#    stays a rejection: a 501 without Business, a 500 that does say it, a Business engine, a
#    lowercase "business", the word outside the message, or a 501 on the check-in AFTER a publish
#    that worked. And a healthy Business engine keeps its verdict (mode `business-ok`).
cat > "$WORKDIR/double-community.py" <<'PYK'
import http.server, json, subprocess, sys, threading

MODE = sys.argv[2]
REF = {"error": {"message": "Fleet-wide managed settings (publish, signed pull, attested check-in and drift) require Business."}}
PUB = (200, {"revision": 1, "artifact": {"artifact_sha256": "ab" * 32, "key_fingerprint": "fp"}})
ART = (200, {"revision": 1, "artifact_sha256": "ab" * 32})
CHK = (200, {"drift": [{"kind": "policy_drift", "severity": "high"}]})
R501 = (501, REF)
MODES = {
    "community": ("community", R501, R501, R501),
    "501-without-business": ("community", (501, {"error": {"message": "module not wired"}}), R501, R501),
    "501-business-lowercase": ("community", (501, {"error": {"message": "requires business"}}), R501, R501),
    "501-business-outside-message": ("community", (501, {"error": {"message": "nope"}, "hint": "Business"}), R501, R501),
    "500-with-business": ("community", (500, {"error": {"message": "internal error while resolving Business licence"}}), R501, R501),
    "engine-business-501": ("business", R501, R501, R501),
    "checkin-501-after-publish": ("community", PUB, ART, R501),
    "business-ok": ("business", PUB, ART, CHK),
    # Another flat case (not claude-policy) that answers 501 naming Business: it is still a rejection.
    "other-spec-501": ("community", PUB, ART, CHK),
}
EDITION, PUBLISH, ARTIFACT, CHECKIN = MODES[MODE]


class H(http.server.BaseHTTPRequestHandler):
    def _json(self, obj, code=200):
        c = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(c)))
        self.end_headers(); self.wfile.write(c)

    def do_GET(self):
        if self.path.startswith("/v1/agents"):
            self._json({"items": [{"id": "a1", "name": "one"}, {"id": "a2", "name": "two"}]})
        elif self.path.startswith("/v1/workspaces"):
            self._json({"items": [{"id": "w1", "slug": "ws"}]})
        elif self.path.startswith("/v1/m/redteam/targets"):
            self._json({"items": [{"id": "t1", "name": "t", "authorized": False}]})
        elif self.path == "/v1/server-info":
            self._json({"edition": EDITION})
        elif self.path.endswith("/claude-policy/managed-settings/artifact"):
            self._json(ARTIFACT[1], ARTIFACT[0])
        else:
            self._json({"items": []})

    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        self.rfile.read(n)
        if self.path.endswith("/claude-policy/managed-settings/publish"):
            self._json(PUBLISH[1], PUBLISH[0])
        elif self.path.endswith("/claude-policy/managed-settings/checkin"):
            self._json(CHECKIN[1], CHECKIN[0])
        elif MODE == "other-spec-501" and self.path.endswith("/governance/killswitch"):
            self._json(REF, 501)
        elif self.path.endswith("/redteam/targets/t1/authorize"):
            self._json({"authorized": True, "authorized_by": "bench@olivares.ai"})
        elif "mode=plan" in self.path:
            self._json({"plan_hash": "h"})
        elif "mode=apply" in self.path:
            self._json({"spec_id": "0123456789abcdef", "validation": {"code": "validated"}})
        else:
            self._json({}, 201)

    def log_message(self, *a):
        pass


srv = http.server.HTTPServer(("127.0.0.1", 0), H)
threading.Thread(target=srv.serve_forever, daemon=True).start()
out = subprocess.run([sys.executable, sys.argv[1], "http://127.0.0.1:%d" % srv.server_port, "tok", "ten"],
                     capture_output=True, text=True, timeout=120)
srv.shutdown()
print("RC=%d" % out.returncode)
for line in (out.stdout + out.stderr).splitlines():
    if "claude-policy" in line or line.startswith("  killswitch") or line.startswith("  LEDGER") or (line.startswith("verify-seed-payloads: ") and " rejected " in line):
        print(line)
PYK
row_k() { # $1 = output, $2 = row id (the line that STARTS with the id)
	command grep -E "^  $2 " <<<"$1" | head -1
}
rejected_k() { # $1 = output; the N of "N rejected" in the summary
	command grep -oE '[0-9]+ rejected' <<<"$1" | head -1 | command grep -oE '^[0-9]+'
}
rc_k() { command grep -oE '^RC=[0-9]+' <<<"$1" | head -1 | command grep -oE '[0-9]+$'; }
declare -A OUTPUT_K
for mode in community 501-without-business 501-business-lowercase 501-business-outside-message \
	500-with-business engine-business-501 checkin-501-after-publish business-ok other-spec-501; do
	output_k="$(python3 "$WORKDIR/double-community.py" "$SCRIPT" "$mode" 2>&1)"
	OUTPUT_K[$mode]="$output_k"
	plain="$(row_k "$output_k" claude-policy-publish)"
	chain="$(row_k "$output_k" claude-policy-checkin)"
	case "$mode" in
	community)
		if command grep -qE ' 0 +501 +BUSINESS ONLY' <<<"$plain" &&
			command grep -qE ' 0 +BUSINESS ONLY' <<<"$chain" &&
			command grep -qE ' 2 Business-only on this engine · 0 without a terminal state' <<<"$output_k" &&
			! command grep -qE '⛔ claude-policy' <<<"$output_k" && [ "$(rc_k "$output_k")" = 0 ]; then
			pass_case "a Community engine (501 naming Business): case and chain are BUSINESS ONLY, counted apart (2), terminal, and the run exits 0"
		else
			fail_case "a Community engine must not read as a seeding failure; got: [$plain] [$chain] [$output_k]"
		fi
		;;
	checkin-501-after-publish)
		if command grep -qE ' 0 +[0-9]+ +EXERCISED' <<<"$plain" && command grep -qE ' 1 +checkin for .* rejected' <<<"$chain" &&
			! command grep -q 'BUSINESS ONLY' <<<"$plain$chain" && [ "$(rc_k "$output_k")" = 1 ]; then
			pass_case "a 501 on the check-in AFTER a working publish stays rejected: the routes exist, so it is not the edition"
		else
			fail_case "$mode was swallowed or misread; got: [$plain] [$chain]"
		fi
		;;
	other-spec-501)
		other="$(row_k "$output_k" killswitch)"
		if command grep -qE ' 1 +501 +EXERCISED . REJECTED' <<<"$other" && ! command grep -q 'BUSINESS ONLY' <<<"$other$plain$chain" &&
			[ "$(rc_k "$output_k")" = 1 ]; then
			pass_case "only the claude-policy ids can be Business-only: another case answering 501 naming Business stays rejected"
		else
			fail_case "the Business-only verdict leaked to another case; got: [$other]"
		fi
		;;
	business-ok)
		if command grep -qE ' 0 +[0-9]+ +EXERCISED . ACCEPTED' <<<"$plain" && command grep -qE ' 0 +A/seeder OK' <<<"$chain" &&
			command grep -qE ' 0 Business-only on this engine ' <<<"$output_k" && [ "$(rc_k "$output_k")" = 0 ]; then
			pass_case "a Business engine keeps its normal verdict: case accepted, chain OK, nothing Business-only, the run exits 0"
		else
			fail_case "the Business-edition path changed; got: [$plain] [$chain] [$output_k]"
		fi
		;;
	*)
		if command grep -qE ' 1 +[0-9]+ +EXERCISED . REJECTED' <<<"$plain" && command grep -qE ' 1 +publish rejected' <<<"$chain" &&
			! command grep -q 'BUSINESS ONLY' <<<"$plain$chain" && [ "$(rc_k "$output_k")" = 1 ]; then
			pass_case "$mode is NOT a Business-only verdict: the claude-policy case and chain stay rejected and the run exits 1"
		else
			fail_case "$mode was swallowed as Business-only; got: [$plain] [$chain]"
		fi
		;;
	esac
done
# The summary counts: going from "rejected" to "Business only" takes EXACTLY those two ids out of
# `rejected` (the rest of the double does not change between the two modes) and puts none elsewhere.
r_com="$(rejected_k "${OUTPUT_K[community]}")"
r_other="$(rejected_k "${OUTPUT_K[501-without-business]}")"
if [ -n "$r_com" ] && [ -n "$r_other" ] && [ $((r_other - r_com)) -eq 2 ]; then
	pass_case "the summary moves exactly the two claude-policy ids out of 'rejected' ($r_other -> $r_com)"
else
	fail_case "the summary does not account for the Business-only ids: rejected community=$r_com, 501-without-business=$r_other"
fi

printf '\ntest-verify-seed-payloads: %d passed, %d failed\n' "$ok" "$fail"
[ "$fail" -eq 0 ] || exit 1
exit 0
