#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-taskfile-executable.sh [--base <ref>] [--self-test]
#
# Rejects a `Taskfile.yml` task that cannot execute anything: no `cmds:`, no `deps:` and no
# `cmd:`. Three-answer contract, like the rest of the tree:
#
#   clean<TAB><reason>        exit 0   no NEW task became unexecutable
#   finding<TAB><reason>      exit 1   named: the tasks and why
#   unreadable<TAB><reason>   exit 2   COULD NOT CHECK
#
# ── WHERE IT COMES FROM, MEASURED ON 2026-08-20 ON `main` ─────────────────────────────────────
# SIXTEEN tasks had lost their keys, in a CONTIGUOUS block of 77 lines (1522-1599) — a
# single operation, not sixteen slips. The maintainer split them into two shapes and the second is the
# one to be afraid of:
#
#   7 · the task VALUE is a STRING  ->  `task` sends it to the shell:
#         task lint:c05-08-legal-entities  ->  "C05-08": executable file not found  ·  rc=201
#         and `scripts/check-c05-08-legal-entities.sh` (49 lines, exists) IS NEVER EXECUTED.
#   9 · the task only has `desc:`           ->  running it DOES NOTHING and **exits 0**.
#
# ⇒ Nine gates that would answer «clean» without having looked. **A dead gate does not fail: it certifies.**
# And none of the 16 was called by the hook or by CI, so nothing went red at any point.
#
# ── WHY THE BASELINE IS DERIVED AND NOT WRITTEN ───────────────────────────────────────────────
# `main` carries those 16 today. An absolute gate would reject ALL pushes for damage that is not the
# pusher's — «red baseline», which turns a control into a blockade and ends up disabled. And a
# baseline file ages: someone has to remember to shrink it. Here the base is derived from `$BASE`
# on every run, so **the gate tightens itself** as they are repaired, with nobody maintaining anything,
# and reaches zero tolerance without one more commit.
#
# ── WHAT IT DOES NOT LOOK AT, DECLARED ────────────────────────────────────────────────────────
# L-1 · It does not check that the command exists or does anything useful: only that the task HAS a command.
#       `lint:export-closure` and `lint:taskfile-graph` cover other halves of that question.
# L-2 · It reads the YAML with a two-space indentation grammar, which is the file's. A
#       Taskfile with other indentation would be misread, so if it finds NO task at all it exits 2:
#       «could not check» and not «clean».
set -uo pipefail
cd "$(dirname "$0")/.."
. scripts/lib/git-env.sh 2>/dev/null || {
	printf 'check-taskfile-executable: FATAL: cannot load scripts/lib/git-env.sh\n' >&2
	exit 2
}

di() { printf '%s\t%s\n' "$1" "$2"; }
cannot_check() { di unreadable "$1"; exit 2; }

BASE="${OLIVARES_TASKFILE_BASE:-origin/main}"
[ "${1:-}" = "--self-test" ] && exec bash scripts/test-check-taskfile-executable.sh
[ "${1:-}" = "--base" ] && { BASE="${2:-}"; [ -n "$BASE" ] || cannot_check "--base requires a value"; }

command -v git >/dev/null 2>&1 || cannot_check "check-taskfile-executable: git is not executable"
[ -f Taskfile.yml ] || cannot_check "cannot find Taskfile.yml in the root"

# The tasks with nothing executable, from any file. `deps:` counts: a task that only
# depends on others is legitimate, and demanding a bare `cmds:` produces false positives and ends with the gate switched off.
# That half was contributed by another developer on 2026-08-20; without it I had left it written down as
# a limitation instead of checking it.
#
# Only the keys under `tasks:` count: `includes:` (and any other top-level key) also holds
# two-space entries without `cmds:`, and they are not tasks ( measured the `appliance:`
# include key as one).
# The pending task is closed when `tasks:` ends, and `cmds:`/`deps:`/`cmd:` count only inside
# it: a later `vars:` or include with a `cmd:` key cannot pass the last task as executable.
. scripts/lib/taskfile-scan.sh || cannot_check "cannot load Taskfile scan"

NOW=$(sin_ejecutable Taskfile.yml | LC_ALL=C sort) ||
	cannot_check "no tasks recognized in Taskfile.yml; the grammar does not match and an empty scan cannot pass"

BASE_SHA=$(git rev-parse -q --verify "${BASE}^{commit}" 2>/dev/null) ||
	cannot_check "cannot resolve base '${BASE}'; a base is required to distinguish new tasks from existing ones"
BTMP=$(mktemp "${TMPDIR:-/tmp}/tfexec.XXXXXX") || cannot_check "check-taskfile-executable: mktemp failed"
trap 'rm -f "$BTMP"' EXIT
git show "${BASE_SHA}:Taskfile.yml" > "$BTMP" 2>/dev/null ||
	cannot_check "base '${BASE}' has no Taskfile.yml"
BEFORE=$(sin_ejecutable "$BTMP" | LC_ALL=C sort) ||
	cannot_check "no tasks recognized in the base Taskfile"

NEW=$(comm -13 <(printf '%s\n' "$BEFORE") <(printf '%s\n' "$NOW") 2>/dev/null | grep . || true)
INHERITED=$(printf '%s\n' "$BEFORE" | grep -c . || true)

if [ -n "$NEW" ]; then
	{
		printf 'check-taskfile-executable: these tasks cannot execute and were executable at %s:\n' "$BASE"
		printf '%s\n' "$NEW" | sed 's/^/  · /'
		printf '\n  A task without `cmds:`, `deps:`, or `cmd:` has two outcomes; the second is worse:\n'
		printf '    · if its value is a string, `task` sends it to the shell and exits 127;\n'
		printf '    · if only `desc:` remains, running it does nothing and exits 0, reporting\n'
		printf '      a pass without checking anything.\n'
		printf '\n  This usually comes from a merge that kept the prose but lost the key. Look for a\n'
		printf '  description without its `desc:` or a `- bash ...` without its `cmds:` above.\n'
	} >&2
	di finding "$(printf '%s' "$NEW" | tr '\n' ' ' | sed 's/ $//')"
	exit 1
fi

di clean "no new task became unexecutable (inherited from ${BASE}: ${INHERITED}, outside this push)"
exit 0
