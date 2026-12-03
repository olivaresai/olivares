#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Battery for scripts/check-taskfile-executable.sh.
set -uo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
SUT="$HERE/check-taskfile-executable.sh"
PASS=0; FAIL=0; START=$SECONDS
TMPROOT=$(mktemp -d "${TMPDIR:-/tmp}/tfexec-bat.XXXXXX") || exit 2
d=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf "$TMPROOT"; rm -rf -- "${d:-}"' EXIT

AMB_ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null || true)
[ -n "$AMB_ROOT" ] && AMB_HEAD=$(git -C "$AMB_ROOT" rev-parse HEAD 2>/dev/null || echo NONE)

check() { # check <label> <verdict> <rc> [substring-in-stderr]
	local label="$1" wv="$2" wr="$3" must="${4:-}" ok=1
	[ "$VERD" = "$wv" ] || ok=0
	[ "$RC" -eq "$wr" ] || ok=0
	if [ -n "$must" ]; then case "$ERRS" in *"$must"*) ;; *) ok=0 ;; esac; fi
	if [ "$ok" -eq 1 ]; then
		PASS=$((PASS + 1)); printf 'ok   %-56s %s\n' "$label" "$VERD"
	else
		FAIL=$((FAIL + 1))
		printf 'FAIL %-56s got=%s/rc=%s want=%s/rc=%s\n' "$label" "${VERD:-<empty>}" "$RC" "$wv" "$wr"
		[ -n "$must" ] && printf '     expected in stderr: %s\n' "$must"
		printf '     stdout: %s\n' "$(printf '%s' "$OUTPUT" | head -1 | cut -c1-130)"
	fi
}

run_gate() { # run_gate <repo>
	# The script does `cd` to the root of ITS repo, so it is COPIED into the fixture together with its
	# library: pointing it from outside would make it read this session's tree and the case would test something
	# else. It happened to me with the sibling battery and six cases came out red for the wrong reason.
	mkdir -p "$1/scripts/lib"
	cp -- "$SUT" "$1/scripts/check-taskfile-executable.sh"
	cp -- "$HERE/lib/git-env.sh" "$1/scripts/lib/git-env.sh" 2>/dev/null || :
	cp -- "$HERE/lib/taskfile-scan.sh" "$1/scripts/lib/taskfile-scan.sh"
	OUTPUT=$( cd "$1" && OLIVARES_TASKFILE_BASE=base bash scripts/check-taskfile-executable.sh 2>/dev/null ); RC=$?
	ERRS=$( cd "$1" && OLIVARES_TASKFILE_BASE=base bash scripts/check-taskfile-executable.sh 2>&1 >/dev/null )
	VERD="${OUTPUT%%	*}"; VERD="${VERD%%$'\n'*}"
}

repo() { # repo <taskfile-base> ; deja la base en el tag `base`
	local d; d=$(mktemp -d "$TMPROOT/r.XXXXXX") || return 1
	git init -q "$d"
	git -C "$d" config user.email 'battery@example.invalid'
	git -C "$d" config user.name battery
	printf '%s' "$1" > "$d/Taskfile.yml"
	git -C "$d" add Taskfile.yml >/dev/null
	git -C "$d" -c core.hooksPath=/dev/null commit -qm base
	git -C "$d" tag base
	printf '%s' "$d"
}

commit_over() { printf '%s' "$2" > "$1/Taskfile.yml"; git -C "$1" add Taskfile.yml >/dev/null; git -C "$1" -c core.hooksPath=/dev/null commit -qm change; }

HEALTHY='version: "3"

tasks:
  a:
    desc: a
    cmds:
      - echo a

  z:
    desc: z
    cmds:
      - echo z
'

# 1 — nothing changes: clean.
d=$(repo "$HEALTHY"); run_gate "$d"; check "a valid Taskfile is clean" clean 0

# 2 — the branch BREAKS a task (it loses its cmds): it has to come out finding and NAME IT.
d=$(repo "$HEALTHY")
commit_over "$d" 'version: "3"

tasks:
  a:
    desc: a

  z:
    desc: z
    cmds:
      - echo z
'
run_gate "$d"; check "a task that loses cmds is a finding" finding 1 "· a"

# 3 — MUTANT of 2, and it is the one that avoids the false positive that almost made me NOT write this: a
#     task with only `deps:` is LEGITIMATE and is not flagged. Requiring plain `cmds:` would flag it.
d=$(repo "$HEALTHY")
commit_over "$d" 'version: "3"

tasks:
  a:
    desc: a
    deps: [z]

  z:
    desc: z
    cmds:
      - echo z
'
run_gate "$d"; check "MUTANT: deps: alone is valid, not flagged" clean 0

# 4 — THE BASELINE, which is what separates a control from a blockage: if the base ALREADY carried it broken, it
#     is not this push's. `main` was carrying 16 the day this was written.
BROKEN='version: "3"

tasks:
  a:
    desc: a

  z:
    desc: z
    cmds:
      - echo z
'
d=$(repo "$BROKEN")
commit_over "$d" "$BROKEN"'
  fresh:
    desc: n
    cmds:
      - echo n
'
run_gate "$d"; check "INHERITED baseline defects are not attributed to this push" clean 0

# 5 — MUTANT of 4: on that SAME broken base, breaking ONE MORE is charged. Without this case, 4
#     would pass just the same with the gate turned off entirely.
d=$(repo "$BROKEN")
commit_over "$d" 'version: "3"

tasks:
  a:
    desc: a

  z:
    desc: z
'
run_gate "$d"; check "MUTANT: a NEW broken task on a broken baseline is attributed" finding 1 "· z"

# 6 — CANNOT LOOK: nonexistent base. Without a base the new cannot be separated from the inherited, and
#     «I cannot compare» is not «it is clean».
d=$(repo "$HEALTHY")
run_gate "$d"   # ⚠ first, so that the script IS in the fixture: without this it came out rc=127 and the case
             #    failed because «I cannot find the script», not because of the nonexistent base.
OUTPUT=$( cd "$d" && OLIVARES_TASKFILE_BASE=does-not-exist bash scripts/check-taskfile-executable.sh 2>/dev/null ); RC=$?
ERRS=""; VERD="${OUTPUT%%	*}"
check "a nonexistent baseline is CANNOT LOOK, not clean" unreadable 2

# 7 — CANNOT LOOK: grammar that does not fit. A file where it recognizes NO task cannot
#     come out «clean»: it would be a zero for not having looked.
d=$(repo 'version: "3"
tasks: {}
')
run_gate "$d"; check "recognizing no tasks is CANNOT LOOK" unreadable 2

# 8 — the message EXPLAINS both forms, because the operator reads the failure line and not this file.
d=$(repo "$HEALTHY")
commit_over "$d" 'version: "3"

tasks:
  a:
    desc: a

  z:
    desc: z
    cmds:
      - echo z
'
run_gate "$d"; check "message names both outcomes (127 and silent zero)" finding 1 "exits 0"

# 9 — an `includes:` block is NOT a task: its two-space key (`appliance:`) has no `cmds:`, and the
#     gate read it as an unexecutable task ( measured the include going from clean to finding).
INC='  appliance:
    taskfile: ./fragment/Taskfile.yml
    flatten: true
    optional: true
'
d=$(repo "$HEALTHY")
commit_over "$d" 'version: "3"

includes:
'"$INC"'
tasks:
  a:
    desc: a
    cmds:
      - echo a

  z:
    desc: z
    cmds:
      - echo z
'
run_gate "$d"; check "an includes: block is not a task" clean 0

# 10 — the same block AFTER `tasks:` (YAML does not fix the order of top-level keys).
d=$(repo "$HEALTHY")
commit_over "$d" "$HEALTHY"'
includes:
'"$INC"
run_gate "$d"; check "an includes: block after tasks: is not a task" clean 0

# 11 — MUTANT of 9: with the include present, a task that loses its cmds is still charged.
#      Without this case, 9 and 10 would pass with the gate turned off.
d=$(repo "$HEALTHY")
commit_over "$d" 'version: "3"

includes:
'"$INC"'
tasks:
  a:
    desc: a

  z:
    desc: z
    cmds:
      - echo z
'
run_gate "$d"; check "MUTANT: a broken task beside an includes: block is still a finding" finding 1 "· a"

# 12 — a column-0 comment INSIDE `tasks:` does not close the section: the task after it is
#      still scanned (red on a column-0 rule that treats comments as keys).
d=$(repo "$HEALTHY")
commit_over "$d" 'version: "3"

tasks:
  a:
    desc: a
    cmds:
      - echo a

# a section comment at column 0

  z:
    desc: z
'
run_gate "$d"; check "a column-0 comment inside tasks: keeps scanning" finding 1 "· z"

# 13 — a `cmd:` key from ANOTHER block, after `tasks:`, does not pass the last task as
#      executable. The scan keeps the last task open after `tasks:` ends and the loose key
#      marks it (red on the current grammar: it excuses `z` and reports clean).
d=$(repo "$HEALTHY")
commit_over "$d" 'version: "3"

tasks:
  a:
    desc: a
    cmds:
      - echo a

  z:
    desc: z

vars:
  cmd: foo
'
run_gate "$d"; check "a cmd: key after tasks: does not excuse the last task" finding 1 "· z"

# 14 — a quoted header is valid YAML: it is recognized, and a broken task is charged
#      (red on a header regex that only reads a bare tasks: — that exits 2 seeing no task).
d=$(repo "$HEALTHY")
commit_over "$d" 'version: "3"

"tasks":
  a:
    desc: a
    cmds:
      - echo a

  z:
    desc: z
'
run_gate "$d"; check "a quoted \"tasks\": header is recognized" finding 1 "· z"

# Every two-space sibling closes the pending task, even when its name is quoted,
# private, or followed by a comment. Its commands cannot excuse the preceding task.
for sibling in 'b: # note' '_private:' '"quoted":'; do
    d=$(repo "$HEALTHY")
    commit_over "$d" "version: \"3\"

tasks:
  a:
    desc: no command
  $sibling
    cmds:
      - true
"
    run_gate "$d"; check "sibling $sibling cannot excuse a" finding 1 "· a"
done

if [ -n "${AMB_ROOT:-}" ]; then
	now=$(git -C "$AMB_ROOT" rev-parse HEAD 2>/dev/null || echo NONE)
	if [ "$now" = "$AMB_HEAD" ]; then
		PASS=$((PASS + 1)); printf 'ok   %-56s %s\n' "the host repository remains intact" "HEAD"
	else
		FAIL=$((FAIL + 1)); printf 'FAIL %-56s %s\n' "host repo untouched: HEAD moved" "$AMB_HEAD -> $now"
	fi
fi

printf '\ncheck-taskfile-executable self-test: %d passed, %d failed, %ds\n' "$PASS" "$FAIL" "$((SECONDS - START))"
[ "$FAIL" -eq 0 ] || exit 1
