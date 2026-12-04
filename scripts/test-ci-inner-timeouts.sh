#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Battery for check-ci-inner-timeouts.sh — hermetic: fixture workflows, no network and no real repository.
set -u -o pipefail
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
SUT="${SUT:-$ROOT/scripts/check-ci-inner-timeouts.sh}"
TMP=$(mktemp -d "${TMPDIR:-/tmp}/cit.XXXXXX"); trap 'rm -rf "$TMP"' EXIT
PASS=0; FAIL=0
check(){ if [ "$2" = "$3" ]; then PASS=$((PASS+1)); printf 'ok   %-58s rc=%s\n' "$1" "$3"
         else FAIL=$((FAIL+1)); printf 'FAIL %-58s expected %s, got %s\n' "$1" "$2" "$3"; fi; }
run_gate(){ OLIVARES_ROOT="$ROOT" OLIVARES_INNER_WFDIR="$1" OLIVARES_INNER_MIN="${2:-1}" \
         bash "$SUT" > "$TMP/out" 2>&1; echo $?; }
wf(){ mkdir -p "$TMP/$1"; cat > "$TMP/$1/w.yml"; printf '%s' "$TMP/$1"; }

# 1 · THE REAL STEP OF mainline-ci.yml:2839 — must FALL (60 < 80 + 1)
D=$(wf real <<'Y'
on: {push: {branches: [main]}}
jobs:
  secrets:
    runs-on: ubuntu-latest
    steps:
      - name: gitleaks (sweep over every ref)
        id: gitleaks
        timeout-minutes: 60
        run: |
          timeout --signal=TERM --kill-after=60s 80m task lint:secrets
Y
)
check "(1) the REAL gitleaks step FAILS" 1 "$(run_gate "$D")"
check "(1b) names its cap and timer" 0 "$( grep -q 'step timeout 60 min' "$TMP/out" && grep -q '80 min' "$TMP/out"; echo $? )"
check "(1c) counts kill-after without confusing it with the timer" 0 "$( grep -q 'kill-after 1 min' "$TMP/out"; echo $? )"

# 2 · THE SAME STEP FIXED — must PASS
D=$(wf healthy <<'Y'
on: {push: {branches: [main]}}
jobs:
  secrets:
    runs-on: ubuntu-latest
    steps:
      - name: gitleaks (sweep over every ref)
        id: gitleaks
        timeout-minutes: 90
        run: |
          timeout --signal=TERM --kill-after=60s 80m task lint:secrets
Y
)
check "(2) the same step with cap 90 PASSES" 0 "$(run_gate "$D")"

# 3 · the second form: ANOTHER command's INNER clock
D=$(wf goflag <<'Y'
on: {push: {branches: [main]}}
jobs:
  e2e:
    runs-on: ubuntu-latest
    timeout-minutes: 30
    steps:
      - name: e2e
        run: go test ./... -timeout 45m
Y
)
check "(3) '-timeout 45m' under JOB cap 30 FAILS" 1 "$(run_gate "$D")"

# 4 · NO-FIRE · a clock that DOES fit must not light up
D=$(wf fits <<'Y'
on: {push: {branches: [main]}}
jobs:
  e2e:
    runs-on: ubuntu-latest
    timeout-minutes: 60
    steps:
      - name: e2e
        run: kubectl rollout status deploy/x --timeout=180s
Y
)
check "(4) a timer that FITS is not flagged" 0 "$(run_gate "$D")"

# 5 · NO-FIRE · with no inner clock there is nothing to judge
D=$(wf noclock <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    timeout-minutes: 5
    steps:
      - name: nothing
        run: echo hello
Y
)
check "(5) no inner timer => clean" 0 "$(run_gate "$D")"

# 6 · the STEP's ceiling rules over the JOB's
D=$(wf step <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    timeout-minutes: 300
    steps:
      - name: short
        timeout-minutes: 5
        run: go test ./... -timeout 45m
Y
)
check "(6) STEP cap overrides JOB cap" 1 "$(run_gate "$D")"

# 7-9 · FAIL-CLOSED
check "(7) nonexistent directory -> 2" 2 "$( OLIVARES_ROOT="$ROOT" OLIVARES_INNER_WFDIR=/no/such bash "$SUT" >/dev/null 2>&1; echo $? )"
mkdir -p "$TMP/empty"
check "(8) fewer workflows than the minimum -> 2" 2 "$( OLIVARES_ROOT="$ROOT" OLIVARES_INNER_WFDIR="$TMP/empty" OLIVARES_INNER_MIN=1 bash "$SUT" >/dev/null 2>&1; echo $? )"
mkdir -p "$TMP/broken"; printf 'jobs: [this: no\n  is: yaml\n' > "$TMP/broken/w.yml"
check "(9) unreadable YAML -> 2, not 0" 2 "$( OLIVARES_ROOT="$ROOT" OLIVARES_INNER_WFDIR="$TMP/broken" OLIVARES_INNER_MIN=1 bash "$SUT" >/dev/null 2>&1; echo $? )"
check "(10) positional argument -> 2" 2 "$( OLIVARES_ROOT="$ROOT" bash "$SUT" whatever >/dev/null 2>&1; echo $? )"

# 12 · BOUNDARY · here the kill-after DECIDES, and that is why it kills the mutant that removes it
D=$(wf boundary-falls <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    steps:
      - name: just below
        timeout-minutes: 11
        run: timeout --kill-after=2m 10m task something
Y
)
check "(12a) BOUNDARY cap=inner+kill-1 FAILS" 1 "$(run_gate "$D")"
D=$(wf boundary-passes <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    steps:
      - name: just above
        timeout-minutes: 13
        run: timeout --kill-after=2m 10m task something
Y
)
check "(12b) BOUNDARY cap=inner+kill+margin PASSES" 0 "$(run_gate "$D")"

# 13 · Coverage: flag with a separate value (the defect the reviewer found).
D=$(wf separate <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    steps:
      - name: separate signal
        timeout-minutes: 5
        run: timeout --signal TERM 10m task something
Y
)
check "(13) 'timeout --signal TERM 10m' (separate value) FAILS" 1 "$(run_gate "$D")"

# 14 · FAIL-OPEN CLOSED · a workflow of only `uses:` is not a green
D=$(wf usesonly <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
Y
)
check "(14) workflow WITHOUT any run: -> 2, not 0" 2 "$(run_gate "$D")"

# 16-18 · THE DIMENSION THAT WAS MISSING: the clock is not always a literal of the `run:`
D=$(wf var <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    env: {INNER_TIMEOUT: 10m}
    steps:
      - name: clock by variable
        timeout-minutes: 5
        run: timeout "$INNER_TIMEOUT" task something
Y
)
check "(16) timer in \$VAR with static env is RESOLVED and FAILS" 1 "$(run_gate "$D")"
D=$(wf goflags <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    env: {GOFLAGS: -timeout=45m}
    timeout-minutes: 30
    steps:
      - name: goflags
        run: go test ./...
Y
)
check "(17) timer hidden in env GOFLAGS FAILS" 1 "$(run_gate "$D")"
D=$(wf expr <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    steps:
      - name: expression
        timeout-minutes: 5
        run: timeout ${{ vars.T }} task something
Y
)
check "(18) expression \${{ }} in duration -> 2, NEVER clean" 2 "$(run_gate "$D")"

# 19 · NO-FIRE · variables in the shell that do NOT touch the clock must not give 2
D=$(wf loosevar <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    steps:
      - name: literal with variables around
        timeout-minutes: 90
        run: |
          timeout --kill-after=60s 80m task something | tee "$RUNNER_TEMP/x.log"
          rc=$?
Y
)
check "(19) variables OUTSIDE the duration do not return 2" 0 "$(run_gate "$D")"

# 20-24 · THE CLOCK THAT LIVES IN THE TASKFILE (the blind spot that this gate declared)
cat > "$TMP/Taskfile.yml" <<'TF'
version: '3'
tasks:
  test:race-hot:modules:
    cmds:
      - bash scripts/go-work-each.sh go test -race -count=1 -timeout 150m ./...
  with-dep:
    deps: [test:race-hot:modules]
    cmds: [echo hello]
  with-var:
    # ⛔ QUOTING: `{{.T}}` without quotes opens a flow map in YAML and **the whole Taskfile
    # stops parsing**, so the SIX cases came out 2 because of a failure of the battery, not of the subject.
    cmds: ["go test -timeout {{.T}} ./..."]
TF
run_gate_tf(){ OLIVARES_ROOT="$ROOT" OLIVARES_INNER_WFDIR="$1" OLIVARES_INNER_MIN=1            OLIVARES_INNER_TASKFILE="$TMP/Taskfile.yml" bash "${2:-$SUT}" > "$TMP/out" 2>&1; echo $?; }

D=$(wf tf-fits <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    steps:
      - name: race (./modules, on Postgres)
        timeout-minutes: 210
        run: task test:race-hot:modules
Y
)
check "(20) REAL case: 150m under cap 210 FITS" 0 "$(run_gate_tf "$D")"
D2=$(wf tf-no-fit <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    steps:
      - name: race (./modules, on Postgres)
        timeout-minutes: 140
        run: task test:race-hot:modules
Y
)
check "(21) with cap 140, FAILS" 1 "$(run_gate_tf "$D2")"
check "(21b) NAMES the task containing the timer" 0 "$( grep -Fq '(inside `task test:race-hot:modules`)' "$TMP/out"; echo $? )"

D3=$(wf tf-dep <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    steps:
      - name: by deps
        timeout-minutes: 140
        run: task with-dep
Y
)
check "(22) timer reached through 'deps:' still FAILS" 1 "$(run_gate_tf "$D3")"

D4=$(wf tf-missing <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    steps:
      - name: nonexistent task
        timeout-minutes: 10
        run: task never-exists
Y
)
check "(23) task NOT present in the Taskfile -> 2" 2 "$(run_gate_tf "$D4")"

D5=$(wf tf-var <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    steps:
      - name: clock with template
        timeout-minutes: 10
        run: task with-var
Y
)
check "(24) {{.VAR}} in duration -> 2, never clean" 2 "$(run_gate_tf "$D5")"

# ⛔ NO-FIRE · `task` in the PROSE of a comment must not fire anything. My first version matched
# «task is not in PATH» and gave 24 false «could not look» over the real tree.
D6=$(wf tf-prose <<'Y'
on: {push: {branches: [main]}}
jobs:
  x:
    runs-on: ubuntu-latest
    steps:
      - name: prose
        timeout-minutes: 10
        run: |
          # command -v task || { echo "task is not in PATH"; exit 1; }
          echo hello
Y
)
check "(25) 'task' in a COMMENT triggers nothing" 0 "$(run_gate_tf "$D6")"

# 11 · MUTANT · remove the comparison
cat > "$TMP/mut.py" <<PYEOF
import sys
o = open(sys.argv[1]).read()
v = "                if float(techo) < exige:"
n = "                if False:"
assert o.count(v) == 1, "mutant pattern does not match"
open(sys.argv[2], "w").write(o.replace(v, n, 1))
PYEOF
python3 "$TMP/mut.py" "$SUT" "$TMP/m.sh" || { echo "MUTANT NOT CONSTRUCTED"; exit 1; }
chmod +x "$TMP/m.sh"
check "(11a) the mutant ACTUALLY differs" 0 "$( cmp -s "$SUT" "$TMP/m.sh" && echo 1 || echo 0 )"
D=$(wf mut <<'Y'
on: {push: {branches: [main]}}
jobs:
  secrets:
    runs-on: ubuntu-latest
    steps:
      - name: gitleaks
        timeout-minutes: 60
        run: timeout --kill-after=60s 80m task lint:secrets
Y
)
check "(11b) MUTANT 'without comparison' is DETECTED" 0 \
  "$( OLIVARES_ROOT="$ROOT" OLIVARES_INNER_WFDIR="$D" OLIVARES_INNER_MIN=1 bash "$TMP/m.sh" >/dev/null 2>&1
      m=$?; [ "$m" -eq 0 ] && echo 0 || echo "the mutant still returned $m: invalid case" )"

# 15 · MUTANT · remove the `+ K` (the kill-after stops counting). It dies at the BOUNDARY of (12a):
# without K the requirement drops from 13 to 11 and the ceiling 11 comes to fit, that is, the finding disappears.
# With gitleaks it would NOT die —60 < 80 already falls without kill-after—, which is exactly what the reviewer pointed out:
# a mutant only credits if there is a case where its dimension DECIDES.
cat > "$TMP/mut2.py" <<PYEOF
import sys
o = open(sys.argv[1]).read()
v = "                exige = D + K + margen"
n = "                exige = D + margen"
assert o.count(v) == 1, "mutant pattern does not match"
open(sys.argv[2], "w").write(o.replace(v, n, 1))
PYEOF
python3 "$TMP/mut2.py" "$SUT" "$TMP/m2.sh" || { echo "MUTANT NOT CONSTRUCTED"; exit 1; }
check "(15a) the kill-after mutant ACTUALLY differs" 0 "$( cmp -s "$SUT" "$TMP/m2.sh" && echo 1 || echo 0 )"
check "(15b) MUTANT 'without kill-after' is DETECTED at the BOUNDARY" 0 \
  "$( OLIVARES_ROOT="$ROOT" OLIVARES_INNER_WFDIR="$TMP/boundary-falls" OLIVARES_INNER_MIN=1 bash "$TMP/m2.sh" >/dev/null 2>&1
      m=$?; [ "$m" -eq 0 ] && echo 0 || echo "the mutant still returned $m: invalid case" )"

echo
echo "check-ci-inner-timeouts selftest: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
