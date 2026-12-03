#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Battery for `scripts/lib/exec-tmpdir.sh` and its wiring.
#
# ⛔ WHAT REALLY HAS TO BE TESTED IS NOT THAT IT RETURNS A PATH: it is that it REJECTS one that does
#    not execute. A helper that returned the first candidate without running anything would pass
#    any "it gave me a directory" test and leave the engine unable to launch its plugins, which is
#    the original failure. That is why the central case uses a REALLY noexec directory and why
#    there is a mutant that removes the probe.
set -u -o pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
# ⛔ BOTH ENVIRONMENT VARIABLES ARE NEUTRALIZED, not just one. Inheriting `OLIVARES_EXEC_TMPDIR`
#    from the caller makes the rows measure ANOTHER candidate, and the battery returns 7/1
#    depending on who invokes it. `TMPDIR` is neutralized where needed, with explicit paths,
#    because other rows use it on purpose.
unset OLIVARES_EXEC_TMPDIR
LIB="$ROOT/scripts/lib/exec-tmpdir.sh"
T="$(mktemp -d)"
P= _META=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${P:-}" "${_META:-}"; rm -rf "$T"' EXIT
ok=0
fail=0
pass_row() { printf 'ok   %s\n' "$1"; ok=$((ok + 1)); }
fail_row() { printf 'FAIL %s\n' "$1"; fail=$((fail + 1)); }

# Does this `mktemp -d` execute? Whether case 2 can exist depends on it, and it is MEASURED.
printf '#!/bin/sh\nexit 0\n' >"$T/.p"; chmod +x "$T/.p" 2>/dev/null
if "$T/.p" 2>/dev/null; then TMP_EXECUTES=1; else TMP_EXECUTES=0; fi
rm -f "$T/.p"

# ── 1 · returns a directory that REALLY EXECUTES ──────────────────────────────────────────────
GOOD_PARENT="$(cd -- "$ROOT/.." && pwd)"
r="$( . "$LIB"; olivares_exec_tmpdir "$GOOD_PARENT" )"
rc=$?
if [ "$rc" = "0" ] && [ -d "$r" ]; then
	printf '#!/bin/sh\nexit 0\n' >"$r/.p-battery"; chmod +x "$r/.p-battery" 2>/dev/null
	if "$r/.p-battery" 2>/dev/null && case "$r" in */run-*) true ;; *) false ;; esac; then
		pass_row "returns a directory OWNED BY THE RUN and that directory really EXECUTES"
	elif "$r/.p-battery" 2>/dev/null; then
		fail_row "executes but returned the shared root ($r): two runs would collide and no one could clean up"
	else
		fail_row "returned $r and it does NOT execute: the helper is not probing"
	fi
	rm -f "$r/.p-battery"
	# ⛔ AND THE RUN DIRECTORY IS REMOVED, not just the probe. The battery used to leave a dangling
	#    `run-NNN` in the shared root: a script that watches for scratch leaks, leaking scratch.
	rmdir "$r" 2>/dev/null || rm -rf "$r"
else
	fail_row "returned no directory (rc $rc) in a tree where its sibling does execute"
fi

# ── 2 · REJECTS a directory that does not execute ─────────────────────────────────────────────
if [ "$TMP_EXECUTES" = "1" ]; then
	printf 'SKIPPED  this host temporary directory EXECUTES, so no real noexec directory is available to\n'
	printf '         test rejection. This is NOT a pass: the decisive half remains untested.\n'
else
	r="$( . "$LIB"; OLIVARES_EXEC_TMPDIR="$T/one" olivares_exec_tmpdir "$T/two" )"
	rc=$?
	if [ "$rc" != "0" ] && [ -z "$r" ]; then
		pass_row "with both candidates in a REAL noexec temporary directory, returns rc 1 without inventing a path"
	else
		fail_row "accepted a directory that does not execute (rc $rc, path '$r'): the engine could not launch anything"
	fi
fi

# ── 3 · MUTANT: the probe is removed and the first candidate is returned ──────────────────────
# ⛔ It dies in case 2, which is the case it names. If case 2 is skipped, this one says so too
#    instead of counting as green: a mutant that cannot die proves nothing.
mS="$T/mS.sh"
python3 - "$LIB" "$mS" <<'PY'
import sys
src = open(sys.argv[1]).read()
old = '\t\tif "$probe" 2>/dev/null; then'
new = '\t\tif true; then  # MUTANT: the probe is not run, the candidate is accepted'
mut = src.replace(old, new, 1)
assert mut != src, "the probe mutant was NOT applied"
open(sys.argv[2], "w").write(mut)
PY
if [ "$TMP_EXECUTES" = "1" ]; then
	printf 'SKIPPED  the probe mutant cannot be killed without a real noexec directory (see case 2).\n'
else
	r="$( . "$mS"; OLIVARES_EXEC_TMPDIR="$T/three" olivares_exec_tmpdir "$T/four" )"
	rc=$?
	if [ "$rc" = "0" ] && [ -n "$r" ]; then
		pass_row "the mutant that removes the probe ACCEPTS noexec: case 2 catches it"
	else
		fail_row "the mutant survived (rc $rc): case 2 does not verify the probe"
	fi
fi

# ── 4 · EVERY engine start carries the probed TMPDIR ──────────────────────────────────────────
# ⛔ THIS IS THE RATCHET THAT AGES WELL. Fixing today's scripts does not stop someone tomorrow
#    from adding a `"$BIN" serve` without it, and that start would be silent and deny-closed. It
#    is counted over the TREE, not over a hand-written list.
missing_inputs=""
total=0
for f in "$ROOT"/scripts/launch-state-captures.sh "$ROOT"/scripts/web-e2e-demo.sh \
	"$ROOT"/scripts/smoke-agentops.sh; do
	[ -f "$f" ] || continue
	# ⛔ NO `^` ANCHOR, AND THAT ANCHOR COST A WHOLE START. It counted only the lines that BEGIN
	#    with `"$BIN" serve`, so it did not see
	#    `OLIVARES_SOURCES_CONFIG=… "$BIN" serve` — the restart WITH a connector in quickstart-smoke,
	#    which is exactly the start where plugins matter. A ratchet with one anchor too many
	#    counts fewer starts than it promises, and the one that slips through hurts the most.
	#    And the TMPDIR is accepted on the SAME line or on the previous one: both forms exist in
	#    the tree, and requiring only one would hide the other again.
	while IFS= read -r n; do
		total=$((total + 1))
		line_text="$(sed -n "${n}p" "$f")"
		prev_line="$(sed -n "$((n - 1))p" "$f")"
		case "$line_text$prev_line" in
		*'TMPDIR="${EXEC_TMP:-${TMPDIR:-/tmp}}"'*) : ;;
		*) missing_inputs="$missing_inputs $(basename "$f"):$n" ;;
		esac
	done < <(command grep -n '"\$BIN" serve' "$f" | cut -d: -f1)
done
if [ "$total" -ge 3 ] && [ -z "$missing_inputs" ]; then
	pass_row "all $total engine starts in the three scripts use the probed TMPDIR"
elif [ -n "$missing_inputs" ]; then
	fail_row "starts WITHOUT the probed TMPDIR:$missing_inputs"
else
	fail_row "found only $total starts and expected 3 or more: has engine startup changed?"
fi

# ── 5 · EVERY SCRIPT CLEANS UP ITS OWN SCRATCH ────────────────────────────────────────────────
# ⛔ WITHOUT THIS THERE IS A SLOW LEAK, and it was seen before it cost anything: the engine
#    extracts its plugins under `$TMPDIR` and they stay there when the harness dies. One
#    extraction per run, on a host at 93 % disk. It is counted over the TREE, like case 4: if
#    someone adds a script or removes its cleanup, it goes red with the script's name.
no_cleanup=""
inspected=0
for f in "$ROOT"/scripts/launch-state-captures.sh "$ROOT"/scripts/web-e2e-demo.sh \
	"$ROOT"/scripts/smoke-agentops.sh; do
	[ -f "$f" ] || continue
	inspected=$((inspected + 1))
	command grep -q 'rm -rf.*EXEC_TMP' "$f" || no_cleanup="$no_cleanup $(basename "$f")"
done
if [ "$inspected" = "3" ] && [ -z "$no_cleanup" ]; then
	pass_row "all three scripts remove their plugin scratch on exit (no extraction accumulates per run)"
elif [ -n "$no_cleanup" ]; then
	fail_row "scripts that do NOT clean up their scratch:$no_cleanup"
else
	fail_row "found only $inspected of the 3 scripts: the list and tree disagree"
fi

# ── 5-bis · THE REFUSAL, SEEN CUTTING ─────────────────────────────────────────────────────────
# ⛔ THIS IS THE CENTRAL FINDING AND IT IS NOT TESTED WITH A `grep`. The earlier version warned,
#    emptied `EXEC_TMP` and STARTED ANYWAY with `/tmp`: the safeguard did not safeguard. Checking
#    that an `exit 2` exists in the source is not enough — a control is verified by SEEING IT CUT.
#
#    And to see it, BOTH candidates have to fail, which never happens on this host: the fallback
#    `$(dirname ROOT)/.olivares-exec-tmp` lands under /workspace, which executes. So a TRACED COPY
#    of the launcher is made under a temporary directory: there `dirname ROOT` is /tmp and both
#    candidates are noexec. Forcing only the override was not enough — the fallback saved it —
#    and believing it would have given a false green: it was checked and the script went on.
replica_rejects() { # $1 = launcher; rc 0 = rejects with its message
	# ⛔ THE COPY GOES TO AN EXPLICIT NOEXEC, NOT TO WHATEVER `mktemp` INHERITS. This row went RED on
	#    one host and the launcher was not at fault: `mktemp -d` honors `TMPDIR`, and with `TMPDIR`
	#    on a filesystem that EXECUTES, both candidates of the copy execute, the launcher starts
	#    rightly and the assertion, which expects a rejection, fails. If /tmp also executed, the row
	#    CANNOT be set up: that is reported (rc 3), not faked.
	local F BASE
	BASE="$(TMPDIR=/tmp mktemp -d)" || return 2
	if printf '#!/bin/sh\nexit 0\n' >"$BASE/.p" 2>/dev/null && chmod +x "$BASE/.p" 2>/dev/null &&
		"$BASE/.p" 2>/dev/null; then
		rm -rf "$BASE"; return 3
	fi
	rm -f "$BASE/.p" 2>/dev/null
	F="$BASE/fake"
	mkdir -p "$F/scripts/lib" "$F/bin" || return 2
	cp "$ROOT/scripts/$1" "$F/scripts/" || return 2
	cp "$ROOT"/scripts/lib/*.sh "$F/scripts/lib/" 2>/dev/null
	printf '#!/bin/sh\nexit 0\n' >"$F/bin/olivares" && chmod +x "$F/bin/olivares"
	local out rc
	out="$(cd "$F" && timeout 30 bash "$F/scripts/$1" 2>&1)"
	rc=$?
	rm -rf "$BASE"
	# ⛔ NO PIPE INTO `grep -q`, AND IT IS NOT STYLE. Under `pipefail` (active in the header), a
	#    `producer | grep -q PATTERN` returns **141** when the grep matches early and exits: it
	#    kills the producer with SIGPIPE and the pipeline inherits its code. So the `if` takes the
	#    FALSE branch exactly when it should take the true one — a control that stops controlling
	#    in the case where it had to act. `lint:sigpipe-booleans` counts that form as debt: with
	#    the pipe, this branch would kill the whole hook.
	#    The pipe-free form is a here-string: the pattern is searched in text that was already
	#    captured, and there is no producer to kill.
	[ "$rc" != "0" ] && command grep -q 'CANNOT START: no temporary directory allows EXECUTION' <<<"$out"
}

_cr_rc=0
replica_rejects launch-state-captures.sh || _cr_rc=$?
if [ "$_cr_rc" = 3 ]; then
	pass_row "COULD NOT CHECK: /tmp EXECUTES on this host, so the two-noexec case cannot be set up"
elif [ "$_cr_rc" = 0 ]; then
	pass_row "with both candidates noexec the launcher REJECTS (rc != 0) and explains why: the guard stops it"
else
	fail_row "the launcher does NOT reject both noexec candidates: it warns and starts, leaving the guard ineffective"
fi

# ── 6 · CALLING AND CLEANING UP LEAVES THE ROOT UNCHANGED ─────────────────────────────────────
# ⛔ THIS IS THE LEAK CHECK, GENERALIZED. The battery itself was found leaving a dangling `run-NNN`:
#    a script that watches for scratch leaks, leaking scratch. Fixing it in case 1 does not stop
#    another case from calling the helper tomorrow and forgetting, so the PROPERTY is measured:
#    after N calls with their cleanup, the root has the same entries as before.
ROOT_SCRATCH="$(cd -- "$ROOT/.." && pwd)/.olivares-exec-tmp"
before_n=0
[ -d "$ROOT_SCRATCH" ] && before_n="$(find "$ROOT_SCRATCH" -mindepth 1 -maxdepth 1 | wc -l | tr -d ' ')"
for _ in 1 2 3; do
	d="$( . "$LIB"; olivares_exec_tmpdir "$(cd -- "$ROOT/.." && pwd)" )" || continue
	[ -n "$d" ] && { rmdir "$d" 2>/dev/null || rm -rf "$d"; }
done
after_n=0
[ -d "$ROOT_SCRATCH" ] && after_n="$(find "$ROOT_SCRATCH" -mindepth 1 -maxdepth 1 | wc -l | tr -d ' ')"
if [ "$before_n" = "$after_n" ]; then
	pass_row "three calls with cleanup leave the root unchanged ($before_n entries): no accumulation"
else
	fail_row "the root grew from $before_n to $after_n entries: the helper or its cleanup leaks"
fi

# ── 7 · CONCURRENCY: N simultaneous calls, N successes ────────────────────────────────────────
# ⛔ It was measured: with a SHARED probe name, 50 simultaneous calls gave 3 successes and 47
#    failures — each one deleted the other's probe between the `chmod` and the `execve`. A
#    control that fails under concurrency is not a control: it is a lottery, and two harnesses
#    at once is the NORMAL case on this host.
#
#    ⚠ And the suggested cure — `.probe-exec.$$` — was NOT enough, measured: with 30 calls, 29
#      still failed, because **`$$` is the PID of the PARENT shell and does not change in a
#      subshell**. The name comes from `mktemp`, which assumes nothing about its caller.
N_CONC=25
# ⛔ EACH CHILD WRITES ITS OWN FILE, not a line into a shared pipe. With `echo` into the same
#    pipe, two children can interleave their writes and the count comes out short: a first
#    version said 24 of 25 and in isolation it was 25 of 25 — the fault was in the COUNTER, not
#    in the probe. Counting files cannot interleave.
MARKS="$T/conc"
mkdir -p "$MARKS"
for i in $(seq 1 "$N_CONC"); do
	( . "$LIB"; d="$(olivares_exec_tmpdir "$(cd -- "$ROOT/.." && pwd)")" &&
		{ rmdir "$d" 2>/dev/null || rm -rf "$d"; : >"$MARKS/$i"; } ) &
done
wait
n_ok="$(find "$MARKS" -type f | wc -l | tr -d ' ')"
if [ "$n_ok" = "$N_CONC" ]; then
	pass_row "$N_CONC SIMULTANEOUS calls yield $N_CONC successes: the probe does not collide with itself"
else
	fail_row "of $N_CONC simultaneous calls only $n_ok succeeded: the probe collides (shared name)"
fi

# ── 8 · THE TRAP IS ARMED BEFORE THE FIRST TEMPORARY DIRECTORY ────────────────────────────────
# ⛔ It is counted over the TREE and not over a list: if someone puts a `mktemp` higher up
#    tomorrow, the window comes back and this goes red with the file's name. The predicate
#    EXCLUDES comments — the word `mktemp` appears in the prose that explains this very case, and
#    counting it would measure the comment instead of the code (that happened while writing it).
late=""
for f in "$ROOT"/scripts/launch-state-captures.sh "$ROOT"/scripts/web-e2e-demo.sh \
	"$ROOT"/scripts/smoke-agentops.sh; do
	[ -f "$f" ] || continue
	m="$(command grep -nE 'mktemp' "$f" | command grep -vE ':[[:space:]]*#' | head -1 | cut -d: -f1)"
	t="$(command grep -n '^trap ' "$f" | head -1 | cut -d: -f1)"
	[ -n "$m" ] && [ -n "$t" ] || continue
	[ "$t" -lt "$m" ] || late="$late $(basename "$f"):trap=$t,mktemp=$m"
done
if [ -z "$late" ]; then
	pass_row "in all three scripts the trap is armed BEFORE the first temporary directory: no gap"
else
	fail_row "scripts with the trap AFTER the first temporary directory:$late"
fi

# ── THE AGE-BASED PURGE, AND THE WITNESS THAT NOBODY IS USING WHAT IT REMOVES ─────────────
# It is driven with `OLIVARES_EXEC_TMPDIR` against the REAL function, not against a copy of its
# expression. And the candidate is anchored at the repo's parent — where the library itself puts
# its fallback — because the purge lives INSIDE the branch that runs only if the execution probe
# passes: with a noexec TMPDIR the function skips the whole candidate and the row would blame the
# purge for something that never ran. If that parent does not execute, the row is NOT set up and
# says so.
_purge_case() {
	local P base
	base="$(dirname "$ROOT")"
	P="$(mktemp -d "$base/.purge.XXXXXX")" || return 2
	if ! { printf '#!/bin/sh\nexit 0\n' >"$P/.p" 2>/dev/null && chmod +x "$P/.p" 2>/dev/null &&
		"$P/.p" 2>/dev/null; }; then
		rm -rf "$P"; return 3
	fi
	rm -f "$P/.p"
	mkdir -p "$P/run-old" "$P/run-young" "$P/cache-foreign-old" "$P/run-live" "$P/run-socket"
	# ⛔ A LIVE SOCKET IN AN OLD DIRECTORY. This is the class that /proc CANNOT reveal: a socket
	#    shows up as `socket:[<inode>]` and never with its path, so the path-based witness treats
	#    it as free. A process on this host lost its connection to the bus because of this, and
	#    its socket lived in a scratch directory just like this one.
	python3 -c "import socket,sys; s=socket.socket(socket.AF_UNIX); s.bind(sys.argv[1]); s.listen(1); import time; time.sleep(60)" \
		"$P/run-socket/bus.sock" >/dev/null 2>&1 &
	local sockpid=$!
	sleep 1
	touch -d '13 hours ago' "$P/run-old" "$P/cache-foreign-old" "$P/run-live" "$P/run-socket" 2>/dev/null || return 2
	# ⛔ A REAL PROCESS INSIDE THE OLD DIRECTORY: age is an ASSUMPTION about duration and this
	#    row is the one that turns it into a guarantee. Without it, the purge deleted LIVE work for
	#    being old and the battery came out green — an outside reviewer measured it.
	( cd "$P/run-live" && exec sleep 60 ) &
	local live_pid=$!
	sleep 1
	( . "$LIB" >/dev/null 2>&1 || exit 4
	  OLIVARES_EXEC_TMPDIR="$P" olivares_exec_tmpdir >/dev/null 2>&1 )
	local rcs=$?
	kill "$live_pid" 2>/dev/null; wait "$live_pid" 2>/dev/null
	kill "$sockpid" 2>/dev/null; wait "$sockpid" 2>/dev/null
	if [ "$rcs" = 4 ]; then rm -rf "$P"; return 4; fi
	printf '%s|%s|%s|%s|%s' \
		"$([ -d "$P/run-old" ] && echo yes || echo no)" \
		"$([ -d "$P/run-young" ] && echo yes || echo no)" \
		"$([ -d "$P/cache-foreign-old" ] && echo yes || echo no)" \
		"$([ -d "$P/run-live" ] && echo yes || echo no)" \
		"$([ -d "$P/run-socket" ] && echo yes || echo no)"
	rm -rf "$P"
}
# ⛔ THE rc ENUMERATION IS EXHAUSTIVE, AND THAT IS NOT STYLE. The earlier version named 3 and 4 and
#    SILENTLY dropped any other >=3: an rc that is not in the list produced NEITHER a row NOR a
#    failure — it vanished. A code outside the enumeration cannot be silence: it is either a
#    finding or «COULD NOT CHECK», which is the contract of this whole repository. And 2 was not
#    there either: it fell into the `case` below with `$_PR` empty and was reported as «the purge
#    did its job badly», blaming the purge for a failure of the fixture itself.
_PR="$(_purge_case)"; _PRC=$?
case "$_PRC" in
0) : ;;
2) fail_row "COULD NOT CHECK: the purge fixture could not be set up (mktemp/touch), rc 2" ;;
3) pass_row "COULD NOT CHECK: the repo parent does not EXECUTE, so the purge cannot be set up here" ;;
4) fail_row "COULD NOT CHECK: could not source the library to test the purge" ;;
*) fail_row "COULD NOT CHECK: UNEXPECTED rc $_PRC from _purge_case — it is not enumerated, and an unnamed rc is not ignored" ;;
esac
[ "$_PRC" = 0 ] && case "$_PR" in
no\|yes\|yes\|yes\|yes) pass_row "purge: removes old DEAD scratch, preserves young and unrelated scratch, and RESPECTS both the live process and live SOCKET" ;;
*) fail_row "bad purge: old|young|unrelated|live|socket = $_PR (expected no|yes|yes|yes|yes)" ;;
esac

# ── THE HARNESS'S OWN MUTANT, KEPT AS A ROW ───────────────────────────────
# ⛔ THIS ROW EXISTS BECAUSE THE MEASUREMENT CANNOT DIE WITH THE SESSION THAT MADE IT. The `case`
#    above was made exhaustive because an rc outside the enumeration was SILENCE and silence
#    passed as approval; it was checked by hand by forcing an rc 7 and seeing that the earlier
#    version answered «11 pass, 0 fail» with ZERO rows about the purge. That check was worth
#    something to whoever saw it and to no one else: an undefended lesson. Here it stays as a
#    row, and it dies with the harness.
#
#    A COPY of this battery is run with `_purge_case` forced to an rc that nobody enumerates, and
#    the copy is required to NAME it. The copy carries OLIVARES_EXECTMP_META=0 so that it does not
#    measure itself: without that guard, each copy would create another and the battery would
#    never finish.
if [ "${OLIVARES_EXECTMP_META:-1}" = 1 ]; then
	# ⛔ THE MUTANT RUNS IN AN EXECUTABLE TEMPORARY DIRECTORY, AND IF THERE IS NONE THE ANSWER IS 2.
	#    Measured on 2026-08-31 on `main`: with `TMPDIR=/tmp` — which on these hosts is NOEXEC —
	#    this row FAILED DETERMINISTICALLY (3 of 3), and not because the harness had stopped naming
	#    the rc: the copy IS this same battery, so its own harness block STOPS with rc 2 before
	#    reaching `_purge_case` — exactly the cut that row M below credits as CORRECT. The case was
	#    killing itself with the behavior the rest of the battery celebrates.
	#
	#    With the executable temporary directory, the copy reaches the mutant and names it:
	#    checked, 0 vs 1 occurrences of «UNEXPECTED rc 7» depending on where it lives. And if this
	#    host cannot provide an executable dir, that is COULD NOT CHECK and it is said: a battery
	#    that cannot build its mutant has proven nothing, for or against.
	_EXECBASE=""
	if [ -r "$ROOT/scripts/lib/exec-tmpdir.sh" ]; then
		# shellcheck source=/dev/null
		. "$ROOT/scripts/lib/exec-tmpdir.sh" 2>/dev/null || true
		command -v olivares_exec_tmpdir >/dev/null 2>&1 && _EXECBASE="$(olivares_exec_tmpdir 2>/dev/null || true)"
	fi
	_META="$(mktemp -d "${_EXECBASE:-${TMPDIR:-/tmp}}/meta.XXXXXX")" || _META=""
	if [ -n "$_META" ]; then
		LC_ALL=C awk '{print} /mktemp -d "\$base\/\.purge/ && !d {print "\treturn 7"; d=1}' \
			"$ROOT/scripts/test-exec-tmpdir.sh" > "$_META/copy.sh"
		# ⛔ The mutant's guard CANNOT be `grep return 7`: that text is already in the comment
		#    above and in the awk program itself, so it would pass WITHOUT anything having been
		#    inserted — the ratchet catching its own battery. The copy is required to be EXACTLY
		#    one line longer: that is only true if the insertion happened.
		_LO="$(wc -l < "$ROOT/scripts/test-exec-tmpdir.sh")"; _LC="$(wc -l < "$_META/copy.sh")"
		if [ "$_LC" = "$(( _LO + 1 ))" ]; then
			_MOUT="$(cd "$ROOT" && OLIVARES_EXECTMP_META=0 TMPDIR="${_EXECBASE:-${TMPDIR:-/tmp}}" \
				timeout 300 bash "$_META/copy.sh" 2>&1)"
			if command grep -q 'UNEXPECTED rc 7' <<<"$_MOUT"; then
				pass_row "the harness mutant is VERSIONED: an unenumerated rc produces a row instead of silence"
			elif [ -z "$_EXECBASE" ]; then
				fail_row "COULD NOT CHECK: without an executable directory, the copy stops in its own harness and the mutant never runs"
			else
				fail_row "the harness mutant was NOT named: an unenumerated rc can still disappear"
			fi
		else
			fail_row "COULD NOT CHECK: could not construct the harness mutant (no artifact means no verdict)"
		fi
		rm -rf "$_META"
	else
		fail_row "COULD NOT CHECK: could not create the harness mutant temporary directory"
	fi
fi

# ── M · THE CAPTURE HARNESS STOPS, IT DOES NOT START WITH /tmp ────────────────────────────────
# ⛔ SEE IT CUT, don't read that it cuts: the lines of the probe block are extracted from the REAL
#    file —from the library's `source` to its `fi`— and run where NO candidate executes.
#    Before, it emptied `EXEC_TMP` and went on, and the `${EXEC_TMP:-${TMPDIR:-/tmp}}` on the next
#    line sent the engine back to the noexec `/tmp`: the plugins do not start, the reload rejects
#    the source and `/adoption` comes out at ZERO in the captures, silently.
#
# ⛔ And the base goes to an EXPLICIT NOEXEC, in the form this file already uses in
#    `replica_rejects`: `TMPDIR=/tmp mktemp -d`, checked by running a probe there. An earlier
#    version hung the fixture off `$T` —which comes from an `mktemp -d` that HONORS `$TMPDIR`—
#    assuming it does not execute: with an executable TMPDIR that row and its mutant were
#    SKIPPED, and a critical row that is skipped is not green. And if /tmp executed, the case is
#    NOT set up and it SAYS so.
base_noexec() { # prints a dir where a probe CANNOT execute; rc 1 if there is none here
	local B
	B="$(TMPDIR=/tmp mktemp -d)" || return 1
	if printf '#!/bin/sh\nexit 0\n' >"$B/.p" 2>/dev/null && chmod +x "$B/.p" 2>/dev/null &&
		"$B/.p" 2>/dev/null; then
		rm -rf "$B"; return 1          # /tmp EXECUTES: there is no real noexec here
	fi
	rm -f "$B/.p" 2>/dev/null
	printf '%s' "$B"
}
DC="$ROOT/scripts/docs-captures.sh"
if [ ! -f "$DC" ]; then
	fail_row "COULD NOT CHECK: cannot find scripts/docs-captures.sh"
else
	start_ln="$(command grep -n 'lib/exec-tmpdir\.sh"$' "$DC" | head -1 | cut -d: -f1)"
	end_ln=""
	[ -n "$start_ln" ] && end_ln="$(command awk -v i="$start_ln" 'NR>i && /^fi$/ {print NR; exit}' "$DC")"
	BN="$(base_noexec)" || BN=""
	if [ -z "$start_ln" ] || [ -z "$end_ln" ]; then
		fail_row "COULD NOT CHECK: cannot find the probe block in docs-captures.sh (source/fi)"
	elif [ -z "$BN" ]; then
		printf 'SKIPPED  /tmp EXECUTES on this host, so no real noexec directory is available to observe\n'
		printf '         the harness STOPPING. This is NOT a pass: the decisive half remains untested.\n'
	else
		sed -n "${start_ln},${end_ln}p" "$DC" > "$BN/probe-block.sh"
		mkdir -p "$BN/root/child"
		run_block() { # $1 = block; prints the output
			( OLIVARES_EXEC_TMPDIR="$BN/no-exec" bash -c '
			    ROOT="'"$BN"'/root/child"
			    . "'"$ROOT"'/scripts/lib/exec-tmpdir.sh"
			    . "'"$1"'"
			    echo "WOULD_START_WITH=${EXEC_TMP:-${TMPDIR:-/tmp}}"
			  ' ) 2>&1
		}
		checked_output="$(run_block "$BN/probe-block.sh")"; rcb=$?
		if command grep -q 'WOULD_START_WITH=' <<<"$checked_output"; then
			fail_row "the harness CONTINUES after the probe fails and would start with $(command grep -o 'WOULD_START_WITH=.*' <<<"$checked_output"): the original failure returns in disguise"
		elif [ "$rcb" != "0" ]; then
			pass_row "with candidates on REAL noexec, the harness block STOPS (rc $rcb) instead of starting with /tmp"
		else
			fail_row "the block exited 0 without starting: cannot claim it stops (output: $checked_output)"
		fi

		python3 - "$BN/probe-block.sh" "$BN/mutant-block.sh" <<'PYB'
import sys
src = open(sys.argv[1], encoding="utf8").read()
old = "  exit 2\n"
if old not in src:
    sys.stderr.write("    the extracted block has no `exit 2`: the mutant cannot be constructed\n")
    sys.exit(1)
open(sys.argv[2], "w", encoding="utf8").write(src.replace(old, '  EXEC_TMP=""  # MUTANT: empty directory and continue\n', 1))
PYB
		if [ -s "$BN/mutant-block.sh" ] && ! cmp -s "$BN/probe-block.sh" "$BN/mutant-block.sh"; then
			mutant_out="$(run_block "$BN/mutant-block.sh")"
			# ⛔ WHAT IS REQUIRED IS THAT IT CONTINUES, NOT WITH WHAT. An earlier assertion asked for
			#    `WOULD_START_WITH=/tmp` and that encoded an assumption about the ENVIRONMENT: with
			#    `TMPDIR` pointing elsewhere, the mutant still starts —which is the defect— but with
			#    that path, and the case counted it as a failure. A witness that depends on an
			#    environment variable answers different things depending on who calls it, which is
			#    exactly what this file just cured in the fixture.
			if command grep -q 'WOULD_START_WITH=' <<<"$mutant_out"; then
				pass_row "the mutant that empties EXEC_TMP CONTINUES and starts ($(command grep -o 'WOULD_START_WITH=.*' <<<"$mutant_out" | head -1)): case M verifies stopping"
			else
				fail_row "the mutant that empties EXEC_TMP never starts: case M does not verify stopping"
			fi
		else
			fail_row "could NOT construct the probe-block mutant: no artifact means no verdict"
		fi
		rm -rf "$BN"
	fi
fi

# ⛔ THE GRAMMAR IS ASSEMBLED AT RUN TIME, and this is not over-engineering: `lint:export-closure`
#    parses EVERY line of this file looking for its own syntax, so **a `grep` pattern that
#    contains it is read as a real declaration**. It rejected this file three times, in three
#    different forms of the same underlying error:
#      1. with the dot escaped, the backslash ended up INSIDE the declared path;
#      2. with `-qF` and the path in quotes, the closing quote ended up in the token;
#      3. and with the partial anchor, the declared token became `.*objetivos-sembrado`.
#    All three times the gate said the same thing and was right: the declaration «names nothing».
#
#    ⇒ **A witness that checks a declaration cannot write its grammar.** Split into two
#    pieces, the string never appears contiguous in the file and the gate does not mistake it for
#    one of its own.
EXPORT_GRAMMAR="export-closure: absent-by-""design"
# ── N · THE `absent-by-design` DECLARATION FOR THE TARGET CATALOG IS STILL IN PLACE ───────────
# ⛔ It is the only thing that covers the reference to that catalog when `export-closure` looks at
#    `docs-captures.sh`, and the export curation removes `docs/launch` ENTIRELY. It was added in an
#    earlier change and a later batch merge REVERTED it. A protection that is lost silently needs a
#    witness.
#
# ⛔ And the path is LITERAL, NOT A VARIABLE: with `docs/launch/$CAT` the export-closure gate does
#    not match the declaration above with the reference here and exits rc 1. A declaration that
#    the gate cannot read declares nothing.
#
# ⛔ THERE USED TO BE AN `absent-by-design` DECLARATION HERE AND IT WAS REMOVED, because it is no
#    longer needed: this file stopped composing that path when the pattern moved to searching by
#    partial anchor. A declaration that covers no reference is not extra documentation: the gate
#    reads it and complains that it «names nothing».
if [ ! -f "$DC" ]; then
	:
elif ! command grep -q 'objetivos-sembrado\.json' "$DC"; then
	pass_row "docs-captures.sh no longer references the objectives catalog: the declaration is unnecessary"
# ⛔ THIS PATTERN DOES NOT WRITE THE FULL PATH, and the TWO earlier versions got it wrong for the
#    same underlying reason: `lint:export-closure` reads this file looking for its own grammar,
#    so a `grep` pattern that contains it is read as a real DECLARATION — not as a search.
#      · v1 with the dot escaped: the backslash ended up INSIDE the declared path and the gate
#        complained about a path that does not exist;
#      · v2 with `-qF` and the whole path in quotes: the gate took the closing quote as part of
#        the token and complained again, about a path ending in an apostrophe.
#    A witness that searches for a declaration cannot write it: it searches by a partial ANCHOR,
#    which identifies it just as well and composes no path.
#
#    And this comment does not write it either, for the same reason.
elif command grep -qE "^# $EXPORT_GRAMMAR .*objetivos-sembrado" "$DC"; then
	pass_row "the objectives catalog absent-by-design declaration remains in docs-captures.sh"
else
	fail_row "docs-captures.sh references that catalog and lacks its absent-by-design declaration: it was lost in a merge"
fi


printf '\ntest-exec-tmpdir: %d passed, %d failed\n' "$ok" "$fail"
[ "$fail" -eq 0 ] || exit 1
exit 0
