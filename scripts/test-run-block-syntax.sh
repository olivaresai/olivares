#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md
#
# test-run-block-syntax.sh — a repository gate: battery of check-run-block-syntax.sh.
#
# ⛔ THE FIRST CASE IS TODAY'S REAL DEFECT, not an invented one: the `if … else …` without `fi` that killed
#    the `hook-only-legs` job on its debut (run 33284926144). A gate is tested with the failure that
#    occurred.
# ⛔ AND THE NON-FIRING DIRECTION IS HERE ON PURPOSE: without it, a gate that rejected EVERYTHING
#    would pass all the rejection boxes. That is why there are valid blocks, and in particular one with
#    `${{ }}` INSIDE a heredoc — the form that a naive parser breaks.
set -uo pipefail
LC_ALL=C
export LC_ALL
REPO_ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)" || exit 2
SUT="$REPO_ROOT/scripts/check-run-block-syntax.sh"
[ -r "$SUT" ] || { echo "test-run-block-syntax: ⛔ COULD NOT LOOK: cannot find $SUT" >&2; exit 2; }
PASS=0; FAIL=0
check() { if [ "$2" = "$3" ]; then PASS=$((PASS+1)); printf 'ok   %-56s rc=%s\n' "$1" "$3"
	else FAIL=$((FAIL+1)); printf 'FAIL %-56s expected rc=%s, got rc=%s\n' "$1" "$2" "$3"; fi; }
TMP="$(mktemp -d "${TMPDIR:-/tmp}/rbs.XXXXXX")" || exit 2
trap 'rm -rf "$TMP"' EXIT
run_gate() { OLIVARES_RUNBLOCK_WFDIR="$1" OLIVARES_RUNBLOCK_MIN="${2:-1}" bash "$SUT" >"$TMP/out" 2>&1; echo $?; }
wf() { mkdir -p "$TMP/$1"; cat > "$TMP/$1/w.yml"; printf '%s' "$TMP/$1"; }

# 1 · THE REAL DEFECT: `if … else …` without `fi`
d="$(wf missing_fi <<'EOF'
name: t
on: [push]
jobs:
  j:
    runs-on: ubuntu-latest
    steps:
      - name: step with unclosed if
        id: roto
        run: |
          if [ -n "$X" ]; then
            echo a
          else
            echo b
EOF
)"
check "(1) if/else without \`fi\` -> 1" 1 "$(run_gate "$d")"
grep -q 'roto' "$TMP/out" && { PASS=$((PASS+1)); printf 'ok   %-56s\n' "(1b) NAMES the step by its id"; } \
	|| { FAIL=$((FAIL+1)); printf 'FAIL %-56s\n' "(1b) does not name the step"; }

# 2 · NON-FIRING: a valid block
d="$(wf valido <<'EOF'
name: t
on: [push]
jobs:
  j:
    runs-on: ubuntu-latest
    steps:
      - run: |
          if [ -n "$X" ]; then echo a; else echo b; fi
EOF
)"
check "(2) valid block -> 0" 0 "$(run_gate "$d")"

# 3 · NON-FIRING with `${{ }}` INSIDE a heredoc — the form that breaks a naive parser
d="$(wf expr_heredoc <<'EOF'
name: t
on: [push]
jobs:
  j:
    runs-on: ubuntu-latest
    steps:
      - run: |
          cat <<FIN
          ref=${{ github.ref }} sha=${{ github.sha }}
          FIN
          echo "${{ vars.SOMETHING }}" | tr -d '\n'
EOF
)"
check "(3) \${{ }} inside heredoc -> 0, does not break" 0 "$(run_gate "$d")"

# 4 · an expression that takes up the ENTIRE command does not break it either
d="$(wf expr_sola <<'EOF'
name: t
on: [push]
jobs:
  j:
    runs-on: ubuntu-latest
    steps:
      - run: ${{ vars.COMANDO }}
EOF
)"
check "(4) expression as the entire command -> 0" 0 "$(run_gate "$d")"

# 5 · NON-bash shell: it is SKIPPED and declared, never taken as clean in silence
d="$(wf pwsh <<'EOF'
name: t
on: [push]
jobs:
  j:
    runs-on: ubuntu-latest
    steps:
      - shell: pwsh
        run: |
          if ($true) { Write-Host "this is not bash" }
      - run: echo ok
EOF
)"
check "(5) pwsh shell: skipped, remaining blocks pass -> 0" 0 "$(run_gate "$d")"
grep -q 'skipped:.*pwsh' "$TMP/out" && { PASS=$((PASS+1)); printf 'ok   %-56s\n' "(5b) DECLARES the skip"; } \
	|| { FAIL=$((FAIL+1)); printf 'FAIL %-56s\n' "(5b) skips silently"; }

# 6 · the JOB's shell rules over the default, and the STEP's over the job's
d="$(wf shell_job <<'EOF'
name: t
on: [push]
jobs:
  j:
    runs-on: ubuntu-latest
    defaults:
      run:
        shell: pwsh
    steps:
      - run: |
          if ($true) { Write-Host "job en pwsh" }
      - shell: bash
        run: |
          if [ 1 ]; then echo a
EOF
)"
check "(6) job and step shells: only bash is assessed -> 1" 1 "$(run_gate "$d")"

# 7 · zero analyzable blocks is NOT clean
d="$(wf empty <<'EOF'
name: t
on: [push]
jobs:
  j:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
EOF
)"
check "(7) zero analyzable blocks -> 2, not 0" 2 "$(run_gate "$d" 1)"

# 8 · unreadable YAML -> 2, never clean
d="$(wf roto_yaml <<'EOF'
jobs:
  j:
   steps:
  - - :
EOF
)"
check "(8) unparseable workflow -> 2" 2 "$(run_gate "$d")"

# 9 · nonexistent directory -> 2
check "(9) missing workflow directory -> 2" 2 "$(run_gate "$TMP/no-such")"

# 10 · the REAL TREE comes out clean
check "(10) real repository -> 0" 0 "$( OLIVARES_RUNBLOCK_WFDIR="$REPO_ROOT/.github/workflows" bash "$SUT" >/dev/null 2>&1; echo $? )"

# ── 11-14 · AN ARGUMENT THAT IS NOT HONORED EXITS 2 ───────────────────────────────────────
# The defect that motivates them is real and it is mine: on 2026-08-30 I passed the path of the `origin/main` tree
# as a positional, the script ignored it, measured MY worktree and answered 0. A wrong subject with a
# convincing verdict.
check "(11) positional argument -> 2, even with a valid tree" 2 \
  "$( OLIVARES_RUNBLOCK_WFDIR="$REPO_ROOT/.github/workflows" bash "$SUT" /da/igual >/dev/null 2>&1; echo $? )"
check "(12) also WITH explicit OLIVARES_ROOT" 2 \
  "$( OLIVARES_ROOT="$REPO_ROOT" bash "$SUT" "$REPO_ROOT/.github/workflows" >/dev/null 2>&1; echo $? )"
# ⛔ NO PIPE: under `pipefail` a `bash "$SUT" x | grep -q …` returns the script's 2 and not the
# grep's verdict, so the case failed measuring something else. It is captured first and judged
# afterwards, which is the same lesson as `$?` after a `| head`.
OLIVARES_RUNBLOCK_WFDIR="$REPO_ROOT/.github/workflows" bash "$SUT" x >"$TMP/msg" 2>&1 || true
check "(13) message NAMES BOTH supported variables" 0 \
  "$( grep -q OLIVARES_ROOT "$TMP/msg" && grep -q OLIVARES_RUNBLOCK_WFDIR "$TMP/msg"; echo $? )"

# MUTANT · if someone removes the guard, the script goes back to IGNORING the argument and answering 0.
# The mutant has to DIE here, and it is required to die for this reason and not another.
# ⛔ THIS CASE WAS WRONG: it judged ONLY the
# mutant —«the mutant does not exit 2»—, and that is true WHETHER OR NOT the guard exists in the original. Removing
# the guard from the real script, 11/12/13 fell and **14 stayed GREEN**: it vouched for a leg it did not measure.
# A mutant vouches for the leg it NAMES, and for that it has to judge the DIFFERENCE between the script
# with the guard and without it, not the mutant's behavior alone.
MUT="$TMP/mutante.sh"
sed '/^if \[ "\$#" -gt 0 \]; then$/,/^fi$/d' "$SUT" > "$MUT"
# And before anything else: a `sed` that matches nothing produces a «mutant» IDENTICAL to the original, and then
# the case compares something with itself and comes out green without having mutated. They are required to differ.
check "(14a) mutant ACTUALLY differs from the original" 0 \
  "$( cmp -s "$SUT" "$MUT" && echo 1 || echo 0 )"
check "(14b) MUTANT 'ignore positional argument' is CAUGHT by the DIFFERENCE" 0 \
  "$( OLIVARES_RUNBLOCK_WFDIR="$REPO_ROOT/.github/workflows" bash "$SUT" /da/igual >/dev/null 2>&1; real=$?
      OLIVARES_RUNBLOCK_WFDIR="$REPO_ROOT/.github/workflows" bash "$MUT" /da/igual >/dev/null 2>&1; mut=$?
      if [ "$real" -eq 2 ] && [ "$mut" -ne 2 ]; then echo 0; else echo "real=$real mut=$mut"; fi )"

echo
echo "check-run-block-syntax selftest: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
