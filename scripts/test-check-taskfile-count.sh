#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# The battery of scripts/check-taskfile-count.py: the Taskfile's task count only falls (the CI audit asks for fewer than 250
# tasks), a `X:selftest` task that has a parent `X` is folded into it unless it is NAMED, with a reason, in the keep list, and
# every task and check script has a caller or a line, with its reason, in the manual list.
# Each refusal is paired with the case that must pass; a missing or malformed input is «could not look» (2), never a pass.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
CHECK="$PWD/scripts/check-taskfile-count.py"
[ -f "$CHECK" ] || { echo "FAIL: $CHECK does not exist" >&2; exit 1; }
T="$(mktemp -d "${TMPDIR:-/tmp}/taskfile-count.XXXXXX")"
trap 'rm -rf "$T"' EXIT
pass=0 fail=0
ok() { pass=$((pass + 1)); echo "  ok    $1"; }
bad() { fail=$((fail + 1)); echo "  FAIL  $1" >&2; }
# run <name> <want rc> <stderr regex or ''>  — uses $T/Taskfile.yml $T/ceiling $T/keep
run() {
  local name=$1 want=$2 re=$3 rc=0 err
  err="$(python3 -I "$CHECK" "$T/Taskfile.yml" "$T/ceiling" "$T/keep" 2>&1 >/dev/null)" || rc=$?
  if [ "$rc" != "$want" ]; then bad "$name: rc $rc, want $want ($err)"; return; fi
  if [ -n "$re" ] && ! grep -Eq "$re" <<<"$err"; then bad "$name: stderr lacks /$re/ ($err)"; return; fi
  ok "$name"
}
tasks() { # tasks name... -> a flat Taskfile
  printf 'version: "3"\n\ntasks:\n' > "$T/Taskfile.yml"
  for n in "$@"; do printf '  %s:\n    desc: x\n    cmds:\n      - echo %s\n\n' "$n" "$n" >> "$T/Taskfile.yml"; done
}
: > "$T/keep"
tasks lint:a lint:b lint:c
echo 3 > "$T/ceiling"; run "a count at the ceiling passes" 0 ''
echo 2 > "$T/ceiling"; run "a count above the ceiling is refused and says both numbers" 1 '3 tasks.*ceiling 2'
echo 9 > "$T/ceiling"; run "a count below the ceiling passes (the ceiling is lowered by the author, not by the check)" 0 ''
echo 9 > "$T/ceiling"
tasks lint:a lint:a:selftest lint:b
run "a selftest with a parent is refused and names the pair" 1 'lint:a:selftest.*fold it into lint:a'
printf 'lint:a:selftest\tits script is also called by a workflow step\n' > "$T/keep"
run "the same pair named in the keep list with a reason passes" 0 ''
printf 'lint:a:selftest\n' > "$T/keep"
run "a keep line without a reason is refused (could not look)" 2 'reason'
printf 'lint:gone:selftest\tit was called by a step\n' > "$T/keep"
run "a keep entry whose task is gone is stale and refused" 1 'stale.*lint:gone:selftest'
: > "$T/keep"
tasks lint:a lint:b:selftest
run "a selftest with NO parent is not a pair" 0 ''
tasks lint:a lint:a:selftest:deep lint:a:selftest
run "only the exact :selftest suffix counts as a selftest" 1 'lint:a:selftest.*fold'
echo notanumber > "$T/ceiling"; run "a ceiling that is not a number is could-not-look" 2 'ceiling'
# The ceiling file carries its history: `#` lines name the tasks of each raise and its approval; one number remains.
: > "$T/keep"; tasks lint:a lint:b lint:c
printf '# 2 -> 3: lint:c (abc1234), owner approval\n3\n' > "$T/ceiling"; run "comment lines above the one number are read past" 0 ''
printf '# 2 -> 3: lint:c\n2\n' > "$T/ceiling"; run "the number under the comments is still the ceiling" 1 '3 tasks.*ceiling 2'
printf '3\n4\n' > "$T/ceiling"; run "two numbers are could-not-look, not the first one" 2 'ceiling'
printf '# only a comment\n' > "$T/ceiling"; run "comments with no number are could-not-look" 2 'ceiling'
rm -f "$T/ceiling"; run "a missing ceiling file is could-not-look" 2 'ceiling'
echo 9 > "$T/ceiling"; rm -f "$T/Taskfile.yml"; run "a missing Taskfile is could-not-look" 2 'Taskfile'
printf 'version: "3"\ntasks:\n' > "$T/Taskfile.yml"; run "a Taskfile with no task is could-not-look (a count of zero must not read as a clean pass)" 2 'no task'
# A task that CALLS a task that does not exist (`- task: X`, `deps: [X]`) fails only when it runs: the fold of 49 selftests left
# ten such calls that `task --list-all` and the shape check did not see.
echo 9 > "$T/ceiling"; : > "$T/keep"
calls() { # calls <task line to add to lint:b's cmds or deps> -> lint:a exists, lint:b carries the line
  printf 'version: "3"\n\ntasks:\n  lint:a:\n    cmds:\n      - echo a\n\n  lint:b:\n%s\n' "$1" > "$T/Taskfile.yml"
}
calls $'    cmds:\n      - task: lint:a\n      - echo b'
run "a task: call to an existing task passes" 0 ''
calls $'    cmds:\n      - task: lint:a:selftest\n      - echo b'
run "a task: call to a task that does not exist is refused and names both" 1 'lint:b calls lint:a:selftest.*does not exist'
calls $'    deps: [lint:a]\n    cmds:\n      - echo b'
run "deps on an existing task pass" 0 ''
calls $'    deps: [build:bin, lint:gone] # a comment\n    cmds:\n      - echo b'
run "deps on a task that does not exist are refused (the other dep is not)" 1 'lint:b calls lint:gone.*does not exist'
calls $'    cmds:\n      - task: "lint:{{.NAME}}"\n      - echo b'
run "a templated task name cannot be judged and is not a finding" 0 ''
# Reachability (--root): every task and every scripts/check-*, scripts/test-* file has a caller (a workflow, a hook, a composite
# action or a line of ci/kept-checks.txt, and what they reach), or ci/manual-tasks.txt names it with the reason a person runs it.
R="$T/repo"
reach() { # reach <name> <want rc> <stderr regex or ''>
  local name=$1 want=$2 re=$3 rc=0 err
  echo 99 > "$T/ceiling"; : > "$T/keep"
  err="$(python3 -I "$CHECK" "$R/Taskfile.yml" "$T/ceiling" "$T/keep" --root "$R" 2>&1 >/dev/null)" || rc=$?
  if [ "$rc" != "$want" ]; then bad "$name: rc $rc, want $want ($err)"; return; fi
  if [ -n "$re" ] && ! grep -Eq "$re" <<<"$err"; then bad "$name: stderr lacks /$re/ ($err)"; return; fi
  ok "$name"
}
# export-closure: fixture scripts/check-a.sh — a check planted in this battery's throwaway tree; no tree carries it
fixture() { # a tree whose workflow runs lint:a, whose kept list runs lint:k by name and a script by command
  rm -rf "$R"; mkdir -p "$R/.github/workflows" "$R/.githooks" "$R/ci" "$R/scripts"
  printf 'version: "3"\n\ntasks:\n' > "$R/Taskfile.yml"
  printf '  lint:a:\n    cmds:\n      - bash scripts/check-a.sh\n\n' >> "$R/Taskfile.yml"
  printf '  lint:k:\n    cmds:\n      - echo k\n\n' >> "$R/Taskfile.yml"
  printf 'jobs:\n  x:\n    steps:\n      - run: task lint:a\n' > "$R/.github/workflows/w.yml"
  printf 'lint:k\nlint:c\tbash scripts/test-c.sh\n' > "$R/ci/kept-checks.txt"
  printf '#!/bin/sh\nbash "$(dirname "$0")/test-a.sh"\n' > "$R/scripts/check-a.sh"
  printf '#!/bin/sh\n' > "$R/scripts/test-a.sh"; printf '#!/bin/sh\n' > "$R/scripts/test-c.sh"
  printf '#!/bin/sh\n# lists paths, calls none: scripts/check-listed.sh\n' > "$R/scripts/export-public.sh"
  : > "$R/ci/manual-tasks.txt"
}
fixture
reach "every task and check script reached by a workflow, a kept name, a kept command or a sibling call passes" 0 ''
printf '  lint:lone:\n    cmds:\n      - echo lone\n\n' >> "$R/Taskfile.yml"
reach "a task nothing runs is refused and names the list" 1 'lint:lone: no workflow, hook or kept line runs this task.*manual-tasks.txt'
printf 'lint:lone\ta person runs it before a release\n' > "$R/ci/manual-tasks.txt"
reach "the same task named in the list with its reason passes" 0 ''
printf 'lint:lone\n' > "$R/ci/manual-tasks.txt"
reach "a list line without a reason is could-not-look" 2 'without a reason'
printf 'lint:lone\ta person runs it\nlint:a\tit used to be manual\n' > "$R/ci/manual-tasks.txt"
reach "a list line for a task a workflow reaches is stale" 1 'stale line lint:a.*reaches it now'
printf 'lint:lone\ta person runs it\nlint:gone\tit was manual\n' > "$R/ci/manual-tasks.txt"
reach "a list line for a name that does not exist is stale" 1 'stale line lint:gone.*no such task'
fixture
printf '#!/bin/sh\n' > "$R/scripts/check-orphan.sh"
reach "a check script nothing reaches is refused" 1 'scripts/check-orphan.sh: nothing that runs reaches'
printf '#!/bin/sh\n' > "$R/scripts/check-listed.sh"; rm "$R/scripts/check-orphan.sh"
reach "a script named only by the export's path list is not reached" 1 'scripts/check-listed.sh: nothing that runs'
printf 'scripts/check-listed.sh\ta Go test runs it\n' > "$R/ci/manual-tasks.txt"
reach "the same script named in the list with its reason passes" 0 ''
fixture
mkdir -p "$R/scripts/__pycache__" "$R/scripts/lib/__pycache__"
printf 'bytecode' > "$R/scripts/__pycache__/check-foo.cpython-312.pyc"
printf 'bytecode' > "$R/scripts/__pycache__/test-foo.cpython-312.opt-1.pyc"
printf 'bytecode' > "$R/scripts/lib/__pycache__/check-bar.cpython-312.pyc"
printf 'bytecode' > "$R/scripts/test-baz.pyo"
reach "Python's bytecode cache under scripts/ is not a script nothing reaches" 0 ''
fixture
# export-closure: fixture scripts/test-z.sh — a script named only in a planted comment line; no tree carries it
printf '#!/bin/sh\n# bash scripts/test-z.sh\n' > "$R/scripts/test-c.sh"; printf '#!/bin/sh\n' > "$R/scripts/test-z.sh"
reach "a mention inside a comment line is no caller" 1 'scripts/test-z.sh: nothing that runs'
fixture
# export-closure: fixture scripts/split-gate.sh — a dispatcher planted in this battery's throwaway tree; no tree carries it
printf '  lint:gate:\n    cmds:\n      - bash scripts/split-gate.sh lint:gate lint:legs\n\n  lint:legs:\n    cmds:\n      - echo legs\n\n' >> "$R/Taskfile.yml"
printf 'lint:gate\n' >> "$R/ci/kept-checks.txt"; printf '#!/bin/sh\ntask "$2"\n' > "$R/scripts/split-gate.sh"
reach "a task name handed to a dispatcher by a reached task counts as a call" 0 ''
fixture; rm "$R/ci/manual-tasks.txt"
reach "a missing manual list is could-not-look" 2 'manual list'
fixture; rm "$R/ci/kept-checks.txt"
reach "a missing kept list is could-not-look" 2 'kept-checks'
echo "check-taskfile-count battery: $pass passed, $fail failed"
[ "$fail" = 0 ]
