#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Battery for check-taskfile-shape.sh.
#
# A gate is only worth anything if it is shown that it can say NO, and in the directions that matter:
# duplicate key inside a task (what broke a real batch), chain task, and the two
# forms of «could not look» — missing reporter and unreadable Taskfile—, which must exit 2 and
# NEVER 0, because a shape gate that goes green without having read anything is worse than having none.
#
# It works on fake files in TMPDIR: it does not touch the tree.
set -uo pipefail
export LC_ALL=C

ROOT="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
CHECK="$ROOT/scripts/check-taskfile-shape.sh"
[ -r "$CHECK" ] || { echo "test-taskfile-shape: COULD NOT LOOK — missing $CHECK" >&2; exit 2; }

# shellcheck source=lib/exec-tmpdir.sh
. "$ROOT/scripts/lib/exec-tmpdir.sh"
_base="$(olivares_exec_tmpdir)" || { echo "test-taskfile-shape: COULD NOT LOOK — no executable temporary directory outside the repository (set OLIVARES_EXEC_TMPDIR)" >&2; exit 2; }
TMP="$(mktemp -d "$_base/tfshape.XXXXXX")" || { echo "test-taskfile-shape: COULD NOT LOOK — mktemp" >&2; exit 2; }
trap 'rm -rf "$TMP"' EXIT INT TERM

pass=0; fail=0
ok()  { printf 'ok   %s\n' "$1"; pass=$((pass + 1)); }
bad() { printf 'FAIL %s\n' "$1" >&2; fail=$((fail + 1)); }

# A fake tree with its own scripts/, so the reporter can be removed without touching the real one.
mkdir -p "$TMP/scripts"
cp "$ROOT/scripts/taskfile-shape.py" "$TMP/scripts/"
cp "$CHECK" "$TMP/scripts/"

clean_taskfile() {
	cat > "$1" <<'YAML'
version: '3'

tasks:
  lint:one:
    desc: a healthy task.
    cmds:
      - true

  lint:two:
    desc: another healthy task.
    cmds:
      - true
YAML
}

run_check() { ( OLIVARES_ROOT="$TMP" OLIVARES_TASKFILE="$1" bash "$TMP/scripts/check-taskfile-shape.sh" >"$TMP/out" 2>&1; echo $? ); }

# --- positive control: without it, a script that always exited 1 would pass all the mutants -----
clean_taskfile "$TMP/Taskfile.yml"
rc="$(run_check "$TMP/Taskfile.yml")"
[ "$rc" = 0 ] && ok "control: a valid Taskfile returns CLEAN (0)" || bad "valid input returned $rc: $(head -2 "$TMP/out")"

# --- M1: duplicate key INSIDE a task (the real case that broke a batch) -----------------------
clean_taskfile "$TMP/dup.yml"
python3 - "$TMP/dup.yml" <<'PY'
import sys
p=sys.argv[1]; L=open(p,encoding='utf-8').read().split('\n')
i=next(k for k,l in enumerate(L) if l.strip().startswith('desc: a healthy task'))
L.insert(i+1, '    desc: and a second description of the SAME task.')
open(p,'w',encoding='utf-8').write('\n'.join(L))
PY
rc="$(run_check "$TMP/dup.yml")"
[ "$rc" = 1 ] && ok "mutant: duplicate key inside a task is a FINDING (1)" || bad "duplicate returned $rc: $(head -3 "$TMP/out"|tail -1)"

# --- M2: chain task (a task that only chains others, without cmds) ----------------------------
clean_taskfile "$TMP/chain.yml"
printf '\n  lint:three:\n    desc: chains and runs nothing.\n' >> "$TMP/chain.yml"
rc="$(run_check "$TMP/chain.yml")"
[ "$rc" = 1 ] && ok "mutant: task without cmds or deps is a FINDING (1)" || bad "chain returned $rc: $(head -3 "$TMP/out"|tail -1)"

# --- M2b: a GitHub expression in a task's text (go-task parses it as a template and refuses to run the task) ----
clean_taskfile "$TMP/ghexpr.yml"
python3 - "$TMP/ghexpr.yml" <<'PY'
import sys
p=sys.argv[1]; L=open(p,encoding='utf-8').read().split('\n')
i=next(k for k,l in enumerate(L) if l.strip().startswith('desc: a healthy task'))
L.insert(i+1, '      the job-level if must be one ${{ !github.event.repository.private && x }} expression.')
open(p,'w',encoding='utf-8').write('\n'.join(L))
PY
rc="$(run_check "$TMP/ghexpr.yml")"
[ "$rc" = 1 ] && ok "mutant: a \${{ }} expression in a task's text is a FINDING (1)" || bad "expression returned $rc: $(head -3 "$TMP/out"|tail -1)"

# --- M2c: the forms go-task accepts are NOT findings (a YAML comment, and go-task's own escape of a literal brace pair) ---
clean_taskfile "$TMP/ghok.yml"
python3 - "$TMP/ghok.yml" <<'PY'
import sys
p=sys.argv[1]; L=open(p,encoding='utf-8').read().split('\n')
i=next(k for k,l in enumerate(L) if l.strip().startswith('desc: a healthy task'))
L.insert(i+1, '    # a comment may quote ${{ !github.x }} freely.')
j=next(k for k,l in enumerate(L) if k>i and l.strip()=='cmds:')
L.insert(j+1, "      - echo '${{\"{{\"}} github.x {{\"}}\"}}'")
open(p,'w',encoding='utf-8').write('\n'.join(L))
PY
rc="$(run_check "$TMP/ghok.yml")"
[ "$rc" = 0 ] && ok "control: a comment and go-task's escaped braces are CLEAN (0)" || bad "accepted forms returned $rc: $(head -3 "$TMP/out"|tail -1)"

# --- M3: the reporter MISSING -> 2, never 0 ---------------------------------------------------
clean_taskfile "$TMP/Taskfile.yml"
mv "$TMP/scripts/taskfile-shape.py" "$TMP/scripts/.saved"
rc="$(run_check "$TMP/Taskfile.yml")"
[ "$rc" = 2 ] && ok "missing reporter: COULD NOT LOOK (2), never 0" || bad "missing reporter returned $rc"
mv "$TMP/scripts/.saved" "$TMP/scripts/taskfile-shape.py"

# --- M3b: negative control of the previous one — restored, it exits 0 again --------------------
rc="$(run_check "$TMP/Taskfile.yml")"
[ "$rc" = 0 ] && ok "control: restored reporter returns CLEAN again" || bad "after restoration expected 0, got $rc"

# --- M4: the UNREADABLE Taskfile -> 2 -----------------------------------------------------------
rc="$(run_check "$TMP/does-not-exist.yml")"
[ "$rc" = 2 ] && ok "missing Taskfile: COULD NOT LOOK (2)" || bad "missing Taskfile returned $rc"

# --- M5: the reporter CRASHES -> 2 (it cannot be read as «zero findings») ---------------------
printf 'import sys\nraise SystemExit("boom")\n' > "$TMP/scripts/taskfile-shape.py"
rc="$(run_check "$TMP/Taskfile.yml")"
[ "$rc" = 2 ] && ok "if the reporter crashes: 2, not 0 with empty output" || bad "broken reporter returned $rc"

# ⛔ M5 left the reporter BROKEN on purpose. It is restored HERE and we CHECK that the restoration
#    worked: without this, the following cases exit 2 («could not look») and read as if the
#    detector could not see a duplicate — an unapplied mutant accuses the gate of being blind.
cp "$ROOT/scripts/taskfile-shape.py" "$TMP/scripts/taskfile-shape.py"
clean_taskfile "$TMP/restored.yml"
rc="$(run_check "$TMP/restored.yml")"
[ "$rc" = 0 ] || { echo "test-taskfile-shape: COULD NOT LOOK — could not restore the reporter after M5" >&2; exit 2; }
ok "control: restored reporter returns the valid tree to CLEAN"

# --- M6: a TASK defined twice -----------------------------------------------------------------
# ⛔ The real case that motivated the class: `yaml.safe_load` accepts it (the last one wins) and
#    `task --list-all` does too, so two instruments gave CLEAN. A STRICT parser saw it,
#    and by a path that had nothing to do with it: it refused the whole Taskfile and left another gate with
#    67 failures that read as a Postgres problem.
clean_taskfile "$TMP/duptask.yml"
printf '\n  lint:one:\n    desc: the SAME task again.\n    cmds:\n      - true\n' >> "$TMP/duptask.yml"
rc="$(run_check "$TMP/duptask.yml")"
[ "$rc" = 1 ] && ok "mutant: a TASK defined twice is a FINDING (1)" || bad "duplicate task returned $rc, expected 1"

# --- M6b: negative control — two DIFFERENT tasks are not a duplicate ------------------------
clean_taskfile "$TMP/notdup.yml"
printf '\n  lint:three:\n    desc: a third task, a different one.\n    cmds:\n      - true\n' >> "$TMP/notdup.yml"
rc="$(run_check "$TMP/notdup.yml")"
[ "$rc" = 0 ] && ok "control: two DIFFERENT tasks are not duplicates" || bad "three distinct tasks returned $rc, expected 0"

echo "check-taskfile-shape selftest: $pass passed, $fail failed"
[ "$fail" -eq 0 ] || exit 1
exit 0
