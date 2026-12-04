#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Battery for `check-ci-timeout-arithmetic.sh`: clean / finding / COULD NOT LOOK, and a NEGATIVE
# CONTROL over the REAL tree — lowering a job's ceiling below the sum of its steps has to
# turn red again. Without that case, a checker that always said CLEAN would pass the
# whole battery.
set -uo pipefail
box=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${box:-}"' EXIT   # every exit, success or not

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GATE="$ROOT/scripts/check-ci-timeout-arithmetic.sh"
HELPER="$ROOT/scripts/ci-timeouts.py"
failures=0
skips=0
oks=0
ok() { printf '  ok    %s\n' "$1"; oks=$((oks + 1)); }
bad() { printf '  FAIL  %s — %s\n' "$1" "$2"; failures=$((failures + 1)); }

[ -r "$GATE" ] || { echo "test-ci-timeout-arithmetic: 2 CANNOT INSPECT — missing $GATE" >&2; exit 2; }
[ -r "$HELPER" ] || { echo "test-ci-timeout-arithmetic: 2 CANNOT INSPECT — missing $HELPER" >&2; exit 2; }

# run_fixture <workflow content> -> prints the rc
#
# ⛔ EVERY CASE RUNS THROUGH BOTH PATHS and has to give the SAME verdict: the PyYAML one and the
# fallback one (`OLIVARES_CI_TIMEOUTS_NO_YAML=1`). If they disagree it prints `MISMATCH:<with>/<without>`, which
# no case expects, so the case fails WITH both codes in view instead of passing through
# whichever path happens to run on this box.
#
# Why it matters: on a box WITHOUT PyYAML the two paths are the same and this proves nothing extra;
# on one that HAS it —the integrating person's, and the runners'— it is the ONLY place where the fallback
# path is contrasted against the usual one. Without this, the fallback is only exercised exactly where
# there is nothing to compare it with, and two copies of the same control end up disagreeing in silence.
run_fixture() {
	local box with_yaml without_yaml
	box="$(mktemp -d)"
	mkdir -p "$box/scripts" "$box/.github/workflows"
	cp "$GATE" "$HELPER" "$box/scripts/"
	printf '%s\n' "$1" > "$box/.github/workflows/test.yml"
	bash "$box/scripts/check-ci-timeout-arithmetic.sh" >/dev/null 2>&1
	with_yaml=$?
	OLIVARES_CI_TIMEOUTS_NO_YAML=1 bash "$box/scripts/check-ci-timeout-arithmetic.sh" >/dev/null 2>&1
	without_yaml=$?
	rm -rf -- "$box"
	# ⛔ THE INVARIANT IS NOT «BOTH EQUAL», AND THAT WAS A DEFECT OF MINE. Demanding equality forces
	# the GOOD reader to blind itself like the fallback one, and it also contradicted the case of the
	# switch further down, which DEMANDS `with=0` and `without=2` on the discriminating fixture. The two
	# things cannot both be true on a box WITH PyYAML, and on one WITHOUT it, `with` and `without`
	# are the SAME reader, so the contradiction was invisible here: `MISMATCH` turned out
	# unreachable by construction. Whoever integrated it found it by reproducing the opposite box.
	#
	# The real property goes in one direction only: **the fallback reading may REFUSE where
	# PyYAML reads, but it can NEVER be less strict**. Refusing too much is recoverable; absolving a
	# finding is the false green that this gate exists not to give.
	if [ "$with_yaml" = "$without_yaml" ]; then
		printf '%s' "$with_yaml"                       # both read the same
	elif [ "$without_yaml" = "2" ]; then
		printf '%s' "$with_yaml"                       # the plain one REFUSES where PyYAML reads: more conservative, correct
	else
		printf 'MISMATCH:%s/%s' "$with_yaml" "$without_yaml"    # any other combination, including without=0 with with=1
	fi
}

echo "test-ci-timeout-arithmetic: a job cap versus the sum of its steps"

rc="$(run_fixture 'on: push
jobs:
  bad:
    timeout-minutes: 30
    steps:
      - name: a
        timeout-minutes: 20
      - name: b
        timeout-minutes: 20')"
[ "$rc" = "1" ] && ok "cap 30 below sum 40: FINDING (1)" || bad "cap below sum" "rc=$rc, expected 1"

rc="$(run_fixture 'on: push
jobs:
  good:
    timeout-minutes: 50
    steps:
      - name: a
        timeout-minutes: 20
      - name: b
        timeout-minutes: 20')"
[ "$rc" = "0" ] && ok "cap 50 above sum 40: clean (0)" || bad "cap above sum" "rc=$rc, expected 0"

# The exact BOUNDARY. A ceiling EQUAL to the sum leaves not one second for checkout or setup, so
# it counts as a finding: `<=`, not `<`. Without this case, a `<` would slip through.
rc="$(run_fixture 'on: push
jobs:
  justo:
    timeout-minutes: 40
    steps:
      - name: a
        timeout-minutes: 20
      - name: b
        timeout-minutes: 20')"
[ "$rc" = "1" ] && ok "cap EQUAL to sum: FINDING, boundary is <= rather than <" || bad "boundary" "rc=$rc, expected 1"

rc="$(run_fixture 'on: push
jobs:
  noguards:
    timeout-minutes: 5
    steps:
      - name: a
      - name: b')"
[ "$rc" = "0" ] && ok "a job without step guards is outside this gate scope" || bad "without guards" "rc=$rc, expected 0"

# ⛔ THIS CASE PASSED FOR ANOTHER REASON, and the contrast found it. Its label said «does not
# parse», but on the fallback path there is NO parse-error detection: the plain reader does not
# recognize anything, prints NOTHING, and the 2 is put there by the shell's empty-result guard. The expected
# rc is correct; the witness that was claimed is not. The MESSAGE is checked for each path, which
# is the only thing that tells «I did not know how to parse» from «there was nothing to read».
box="$(mktemp -d)"
mkdir -p "$box/scripts" "$box/.github/workflows"
cp "$GATE" "$HELPER" "$box/scripts/"
printf '%s\n' 'this: is not
  - a workflow
    valid: 1' > "$box/.github/workflows/test.yml"
yaml_output="$(bash "$box/scripts/check-ci-timeout-arithmetic.sh" 2>&1)"; rc_con=$?
plain_output="$(OLIVARES_CI_TIMEOUTS_NO_YAML=1 bash "$box/scripts/check-ci-timeout-arithmetic.sh" 2>&1)"; rc_sin=$?
rm -rf -- "$box"
if [ "$rc_con" = "2" ] && [ "$rc_sin" = "2" ]; then
	case "$plain_output" in
		*"helper returned no jobs"*)
			ok "an invalid workflow returns 2 through both paths — the fallback recognizes NOTHING rather than detecting the error" ;;
		*) bad "cannot parse (fallback path)" "rc=2 with an unexpected message: $(printf '%s' "$plain_output" | head -1)" ;;
	esac
else
	bad "cannot parse" "rc_con=$rc_con rc_sin=$rc_sin, expected 2 and 2"
fi

# --- sobre el ARBOL REAL ---------------------------------------------------------------------
bash "$GATE" >/dev/null 2>&1
rc=$?
[ "$rc" = "0" ] && ok "the real tree is clean" || bad "real tree" "rc=$rc: jobs have impossible timing totals"
# --- NEGATIVE CONTROL over the real tree ----------------------------------------------------
# The workflow tree is copied and the ceiling of ONE job is lowered below its sum. It has to
# come out 1. If it comes out 0, this gate does not see the defect that it exists to see.
box="$(mktemp -d)"
mkdir -p "$box/scripts" "$box/.github"
cp "$GATE" "$HELPER" "$box/scripts/"
cp -r "$ROOT/.github/workflows" "$box/.github/workflows"
if python3 - "$box/.github/workflows/mainline-ci.yml" <<'PY'
import sys, io, re
# THE MUTANT IS DERIVED FROM THE TREE, NOT PINNED TO A NUMBER.
#
# ⛔ The first version looked for a LITERAL `timeout-minutes: 180`, and that expired on 2026-08-23 as
# soon as a batch moved that value (control-plane 180->240, race-modules 180->210): there was no
# 180 left in the file, the mutant WAS NOT PLANTED and the negative control refused — rightly
# refused, because a mutant that is not applied proves nothing, but blocking the push that made
# the change. It is the same class as the literal pin of `test-pg-test-env.sh`: a typed anchor
# expires exactly when what it watches changes.
#
# Now ALL the JOB ceilings are lowered ONE BY ONE (four-space indentation, which is what separates
# a job ceiling from a step one). Any job with step guards ends up with its ceiling below
# its sum, so the gate HAS to catch it — and the mutant is applied whatever the
# number is tomorrow.
p = sys.argv[1]
s = io.open(p, encoding="utf-8").read()
n, done = [], False
for line in s.split("\n"):
    m = re.match(r"^(    )timeout-minutes:\s*\d+\s*$", line)
    if m:
        line, done = "%stimeout-minutes: 1" % m.group(1), True
    n.append(line)
io.open(p, "w", encoding="utf-8").write("\n".join(n))
raise SystemExit(0 if done else 1)
PY
then
	bash "$box/scripts/check-ci-timeout-arithmetic.sh" >/dev/null 2>&1
	rc=$?
	OLIVARES_CI_TIMEOUTS_NO_YAML=1 bash "$box/scripts/check-ci-timeout-arithmetic.sh" >/dev/null 2>&1
	rc_without=$?
# The real tree is read by both paths, so here the same 1 IS required — and the only unacceptable
# result is also explicitly forbidden: that the plain one absolves it.
	if [ "$rc" = "1" ] && [ "$rc_without" = "1" ]; then
		ok "NEGATIVE CONTROL: lowering a cap to 1 is detected through both paths"
	elif [ "$rc_without" = "0" ]; then
		bad "NEGATIVE CONTROL" "the fallback APPROVES a defect detected by PyYAML (with=$rc without=$rc_without): false success"
	else
		bad "NEGATIVE CONTROL" "rc=$rc (with yaml) / $rc_without (without yaml), expected 1 and 1: the gate misses the defect"
	fi
else
	bad "NEGATIVE CONTROL" "could not plant the mutant: not applied and does not count as passed"
fi
rm -rf -- "$box"


# --- POSITIVE CONTROL over the real tree: that the gate SEES its subjects -----------------------
# ⛔ This case exists because the clean verdict and the blind gate are written almost the same. If the
# reading broke in a way that returned the jobs but with the sums at ZERO, the gate would say
# «CLEAN — 0 of 22» and exit 0: green, silent and false. Over the real tree this repository
# has NINE jobs with step guards (measured 2026-08-23), so a zero here is a break of
# the reading, not a clean tree — and it has to be seen through BOTH paths.
for mode in default-path forced-plain; do
	if [ "$mode" = "forced-plain" ]; then
		output="$(OLIVARES_CI_TIMEOUTS_NO_YAML=1 bash "$GATE" 2>&1)"
	else
		output="$(bash "$GATE" 2>&1)"
	fi
	seen_n="$(printf '%s' "$output" | sed -n 's/.*CLEAN — \([0-9][0-9]*\) of .*/\1/p')"
	# ⛔ The label does NOT claim that PyYAML was used: on a box without the library, `por_yaml`
	# returns None and the «default» path falls to the plain reader anyway. Saying «with yaml» there would be
	# claiming too much, so the INVOKED PATH is named and it is said which one was really resolved.
	if [ "$mode" = "default-path" ] && ! python3 -c 'import yaml' >/dev/null 2>&1; then
		_real="(no PyYAML on this machine: the default path uses the plain reader)"
	else
		_real=""
	fi
	if [ -n "$seen_n" ] && [ "$seen_n" -ge 1 ] 2>/dev/null; then
		ok "POSITIVE CONTROL (path $mode): the gate sees $seen_n guarded job(s), not zero $_real"
	else
		bad "POSITIVE CONTROL (path $mode)" "could not read a count >=1 in: $(printf '%s' "$output" | head -1)"
	fi
done

# --- the absent helper is COULD NOT LOOK, not CLEAN -------------------------------------------
# The reading of the workflows lives in a separate file. If it is missing, the gate has nothing to look with,
# and that is 2. Without this case, deleting the helper would turn the gate permanently green.
box="$(mktemp -d)"
mkdir -p "$box/scripts" "$box/.github/workflows"
cp "$GATE" "$box/scripts/"
cp "$ROOT/.github/workflows/mainline-ci.yml" "$box/.github/workflows/"
output="$(bash "$box/scripts/check-ci-timeout-arithmetic.sh" 2>&1)"
rc=$?
rm -rf -- "$box"
# ⛔ The MESSAGE is checked and not just the rc. There are TWO guards able to return 2 here — the
# explicit one (`[ -f "$AYUDANTE" ]`) and the `||` that catches the death of python3 — and a case that only
# looked at the rc measures whichever fires SECOND: removing the first left it GREEN. Measured with a
# mutant on 2026-08-23, which survived for exactly this reason.
case "$rc/$output" in
	2/*"COULD NOT CHECK — missing "*)
		ok "missing helper => CANNOT INSPECT (2) through the explicit guard, not CLEAN" ;;
	2/*)
		bad "missing helper" "rc=2 through another guard: $(printf '%s' "$output" | head -1)" ;;
	*)
		bad "missing helper" "rc=$rc, expected 2" ;;
esac

# --- the fallback reading REFUSES a shape it does not know how to read -------------------------
# The path without PyYAML is a conservative reading, not a parser. Faced with an unknown shape its
# contract is NOPUEDO -> 2, never guess. Here the `timeout-minutes` hangs from a nested key
# that the plain reading does not know how to attribute, so it has to refuse. This case only says something about the
# fallback path, so it is run ONLY through that path.
box="$(mktemp -d)"
mkdir -p "$box/scripts" "$box/.github/workflows"
cp "$GATE" "$HELPER" "$box/scripts/"
printf '%s\n' 'on: push
jobs:
  odd:
    timeout-minutes: 30
    strategy:
      matrix:
        timeout-minutes: 7
    steps:
      - name: a
        timeout-minutes: 20' > "$box/.github/workflows/test.yml"
OLIVARES_CI_TIMEOUTS_NO_YAML=1 bash "$box/scripts/check-ci-timeout-arithmetic.sh" >/dev/null 2>&1
rc=$?
rm -rf -- "$box"
[ "$rc" = "2" ] && ok "the fallback REFUSES a form it cannot read (2)" \
	|| bad "unknown form" "rc=$rc, expected 2: the plain reader guessed"

# --- the fallback READS the compact list style (dash at the key's column) ----------------------
# merge-gate-check.yml writes `steps:` with its `- ` at column 4 and the step keys at column 6; the
# fallback used to read only the indented style (dash 6, keys 8) and refused the real tree.
# These cases force the plain reader and demand its exact verdict: `run_fixture` accepts a refusal
# where PyYAML reads, so it cannot catch a fallback that stays blind to this style.
plain() {
	local box out txt
	box="$(mktemp -d)"
	mkdir -p "$box/scripts" "$box/.github/workflows"
	cp "$GATE" "$HELPER" "$box/scripts/"
	printf '%s\n' "$1" > "$box/.github/workflows/test.yml"
	txt="$(OLIVARES_CI_TIMEOUTS_NO_YAML=1 bash "$box/scripts/check-ci-timeout-arithmetic.sh" 2>&1)"
	out=$?
	rm -rf -- "$box"
	if [ "${2:-}" = text ]; then printf '%s' "$txt"; else printf '%s' "$out"; fi
}

rc="$(plain 'jobs:
  compact:
    runs-on:
    - self-hosted
    timeout-minutes: 50
    steps:
    - uses: actions/checkout@v4
      timeout-minutes: 20
    - name: b
      timeout-minutes: 20
      run: echo hi')"
[ "$rc" = "0" ] && ok "the fallback READS the compact list style: cap 50 above sum 40 is clean (0)" \
	|| bad "compact style clean" "rc=$rc, expected 0"

rc="$(plain 'jobs:
  compact:
    runs-on:
    - self-hosted
    timeout-minutes: 30
    steps:
    - uses: actions/checkout@v4
      timeout-minutes: 20
    - name: b
      timeout-minutes: 20
      run: echo hi')"
[ "$rc" = "1" ] && ok "the fallback READS the compact list style: cap 30 below sum 40 is a FINDING (1)" \
	|| bad "compact style finding" "rc=$rc, expected 1"

rc="$(plain 'jobs:
  compact:
    timeout-minutes: 10
    steps:
    - timeout-minutes: 20
      run: echo hi')"
[ "$rc" = "2" ] && ok "the fallback REFUSES a compact step key written on the dash line (2)" \
	|| bad "compact inline key" "rc=$rc, expected 2: the dash-line key was not attributed and the reader did not refuse"

rc="$(plain 'jobs:
  compact:
    timeout-minutes: 30
    steps:
    - name: a
      timeout-minutes: 20
    strategy:
      timeout-minutes: 40')"
[ "$rc" = "2" ] && ok "the fallback REFUSES a column-6 cap outside the steps of a compact job (2)" \
	|| bad "compact cap outside steps" "rc=$rc, expected 2: the 40 was read as a step guard or as nothing"

rc="$(plain 'jobs:
  deep:
    timeout-minutes: 50
    steps:
        - name: a
          timeout-minutes: 20')"
[ "$rc" = "2" ] && ok "the fallback REFUSES a steps list whose dash is at neither known column (2)" \
	|| bad "unknown list column" "rc=$rc, expected 2: the reader accepted a list style it was never measured on"

# A quoted key after the steps is a job key the reader does not name, so it must still END the
# steps: the 5 below is not a step guard (PyYAML sums 40, a reader that kept going sums 45).
rc="$(plain 'jobs:
  quoted:
    timeout-minutes: 30
    steps:
    - name: x
      timeout-minutes: 20
    - name: y
      timeout-minutes: 20
    "strategy":
      timeout-minutes: 5')"
[ "$rc" = "2" ] && ok "the fallback REFUSES a column-6 cap under a quoted job key after compact steps (2)" \
	|| bad "compact quoted key" "rc=$rc, expected 2: the 5 was added to the steps (30 against 45 is a finding PyYAML does not see)"

rc="$(plain 'jobs:
  quoted:
    timeout-minutes: 30
    steps:
      - name: x
        timeout-minutes: 20
      - name: y
        timeout-minutes: 20
    "strategy":
      matrix:
        timeout-minutes: 5')"
[ "$rc" = "2" ] && ok "the fallback REFUSES a column-8 cap under a quoted job key after indented steps (2)" \
	|| bad "indented quoted key" "rc=$rc, expected 2: the 5 was added to the steps"

# The guard sits at the dash column + 2 and nowhere else: a cap nested under a step key (column 8)
# in a compact job is not a step guard, and a reader that took 6 or 8 would sum 104 against 5.
rc="$(plain 'jobs:
  nested:
    timeout-minutes: 50
    steps:
    - name: a
      timeout-minutes: 5
      with:
        timeout-minutes: 99')"
[ "$rc" = "2" ] && ok "the fallback REFUSES a column-8 cap nested under a compact step (2)" \
	|| bad "compact nested cap" "rc=$rc, expected 2: the 99 was read as a step guard"

# Mixed styles in one file, both orders: the dash column is read again for every steps list.
txt="$(plain 'jobs:
  compact:
    timeout-minutes: 30
    steps:
    - name: a
      timeout-minutes: 20
    - name: b
      timeout-minutes: 20
  indented:
    timeout-minutes: 25
    steps:
      - name: c
        timeout-minutes: 15
      - name: d
        timeout-minutes: 20' text)"
case "$txt" in
*compact*"job limit 30"*"sum of steps 40"*indented*"job limit 25"*"sum of steps 35"*)
	ok "the fallback reads a compact job then an indented job in one file, with their own sums" ;;
*) bad "mixed styles, compact first" "expected 30/40 then 25/35, got: ${txt//$'\n'/ }" ;;
esac

txt="$(plain 'jobs:
  indented:
    timeout-minutes: 25
    steps:
      - name: c
        timeout-minutes: 15
      - name: d
        timeout-minutes: 20
  compact:
    timeout-minutes: 30
    steps:
    - name: a
      timeout-minutes: 20
    - name: b
      timeout-minutes: 20' text)"
case "$txt" in
*indented*"job limit 25"*"sum of steps 35"*compact*"job limit 30"*"sum of steps 40"*)
	ok "the fallback reads an indented job then a compact job in one file, with their own sums" ;;
*) bad "mixed styles, indented first" "expected 25/35 then 30/40, got: ${txt//$'\n'/ }" ;;
esac

# The diagnostic counts steps too: four steps, two guarded, and lists nested inside a step (one at
# the step-key column, one deeper) are not steps. A reader counting every "- " says 4 unguarded.
txt="$(plain 'jobs:
  counted:
    timeout-minutes: 30
    steps:
    - name: a
      timeout-minutes: 20
      with:
        files:
        - one
    - name: b
      timeout-minutes: 20
      args:
      - one
      - two
    - name: unguarded-one
    - name: unguarded-two' text)"
case "$txt" in
*"(+2 step(s) without timeouts)"*) ok "the fallback counts the steps of a compact job, not the lists nested in them (2 of 4 unguarded)" ;;
*) bad "compact step count" "the diagnostic does not report '+2 step(s) without timeouts': ${txt//$'\n'/ }" ;;
esac


# --- that the path switch truly SWITCHES -------------------------------------------------------
# ⛔ Without this case, `OLIVARES_CI_TIMEOUTS_NO_YAML` could do NOTHING and the whole battery stayed
# green: on a box without PyYAML the two paths are the same, so a dead switch is
# indistinguishable from a live one. Measured with a mutant on 2026-08-23, which survived for this reason.
#
# The discriminator is a fixture that the two readings judge DIFFERENTLY on purpose: a
# `timeout-minutes` hanging from `strategy.matrix` — PyYAML reads it and ignores it (CLEAN, 0), and the
# plain reading does not know how to attribute it and REFUSES (2). If the two paths coincide, the switch does not
# switch.
#
# And where there is no PyYAML this CANNOT BE MEASURED. It is said with its own word instead of counting it
# as passed: a skip that is written the same as an ok is a silent pass.
disc='on: push
jobs:
  odd:
    timeout-minutes: 30
    strategy:
      matrix:
        timeout-minutes: 7
    steps:
      - name: a
        timeout-minutes: 20'
if python3 -c 'import yaml' >/dev/null 2>&1; then
	box="$(mktemp -d)"
	mkdir -p "$box/scripts" "$box/.github/workflows"
	cp "$GATE" "$HELPER" "$box/scripts/"
	printf '%s\n' "$disc" > "$box/.github/workflows/test.yml"
	bash "$box/scripts/check-ci-timeout-arithmetic.sh" >/dev/null 2>&1
	with_yaml=$?
	OLIVARES_CI_TIMEOUTS_NO_YAML=1 bash "$box/scripts/check-ci-timeout-arithmetic.sh" >/dev/null 2>&1
	without_yaml=$?
	rm -rf -- "$box"
	if [ "$with_yaml" = "0" ] && [ "$without_yaml" = "2" ]; then
		ok "the switch WORKS: PyYAML returns 0, forced plain reading returns 2"
	else
		bad "the switch does not work" "with=$with_yaml without=$without_yaml, expected 0 and 2"
	fi
else
	skips=$((skips + 1))
	printf '  skip  the switch WORKS: UNMEASURABLE on this machine, no PyYAML for comparison\n'
fi


# --- REGRESSIONS FROM THE CONTRAST (Codex sol max, 2026-08-23) -----------------------------------
# The first two were FALSE GREENS VERIFIED before the attribution net: the tree carried
# the defect and the gate exited 0. No mutant over lines that the scanner ALREADY recognized could
# catch them, because the defect was not in what it recognized but in what it silently IGNORED.

rc="$(run_fixture 'jobs:
  bad:
    runs-on: ubuntu-latest
    timeout-minutes: 10
    steps:
      - timeout-minutes: 20
        run: echo hi')"
# The property is «does not exit 0», and both LEGITIMATE answers satisfy it: the real reader READS the
# inline key and says 1 (ceiling 10 against sum 20 IS a finding, and it is the correct verdict); the
# fallback one does not know how to read that shape and refuses with 2. Anchoring to `2` demanded that the good reader
# be wrong in the same way as the other one.
case "$rc" in
1) ok "REGRESSION: the real reader READS an inline step key — 1, the actual finding" ;;
2) ok "REGRESSION: an inline step key means CANNOT INSPECT (2), not false CLEAN" ;;
*) bad "REGRESSION inline key" "rc=$rc, expected 1 (real reader) or 2 (fallback) — never 0, the measured false success (10 versus 20 returned 0)" ;;
esac

rc="$(run_fixture 'jobs: # a perfectly valid comment
  bad:
    timeout-minutes: 10
    steps:
      - name: a
        timeout-minutes: 20')"
[ "$rc" = "1" ] && ok "REGRESSION: jobs with an inline comment are READ, and their defect is reported as FINDING (1)" \
	|| bad "REGRESSION commented jobs" "rc=$rc, expected 1 — previously the ENTIRE file silently disappeared"

# M7 · THE TRANSITION THAT SWITCHES OFF `en_steps`, which no case exercised: the unknown-shape
# fixture puts `strategy` BEFORE `steps`, so it never needs the transition it claims to
# cover. Here it goes AFTER. If `en_steps` were not switched off, the 40 would be attributed as a step guard and
# the job would come out CLEAN with ceiling 100.
rc="$(run_fixture 'jobs:
  odd:
    runs-on: ubuntu-latest
    timeout-minutes: 30
    steps:
      - name: guarded
        timeout-minutes: 20
        run: echo hi
    strategy:
      matrix:
        timeout-minutes: 40')"
# ⛔ THE CEILING DROPS FROM 100 TO 30, AND IT IS INSEPARABLE FROM RELAXING THE ASSERTION. With 100 the correct reading
# (sum 20) and the one that has the defect (20+40=60) come out BOTH CLEAN, so the only witness was
# that the fallback refused: the case measured the fallback's BLINDNESS, not the transition. While the
# assertion demanded `2` that was enough; as soon as it accepts `0` —and it has to accept it, or the real reader never
# passes— the case goes blind. With 30 it discriminates: 30 > 20 clean · 30 <= 60 finding. Measured
# with the mutant that switches off the transition: with 30 the case fails (rc=1); with 100 it passes.
# The property is «the 40 is NEVER attributed to the steps», that is, «does not exit 1».
case "$rc" in
0) ok "M7: the real reader disables the transition — 30 versus sum 20, CLEAN, and 40 is not counted" ;;
2) ok "M7: a cap under another key AFTER steps makes the fallback refuse — the disabled transition now has a witness" ;;
*) bad "M7 transition off" "rc=$rc, expected 0 (real reader) or 2 (fallback) — 1 would mean 40 was attributed to steps" ;;
esac

# MARGIN. It enters into `ceiling <= sum + margin`, so a NEGATIVE one relaxes the predicate until it
# certifies a defective tree — measured rc=0 on a real 30-against-40. And a non-integer one
# blew up with a traceback returning 1, which says «there is a defect» when it cannot even be looked at.
DEFECTIVE='jobs:
  bad:
    timeout-minutes: 30
    steps:
      - name: a
        timeout-minutes: 20
      - name: b
        timeout-minutes: 20'
box="$(mktemp -d)"; mkdir -p "$box/scripts" "$box/.github/workflows"
cp "$GATE" "$HELPER" "$box/scripts/"
printf '%s\n' "$DEFECTIVE" > "$box/.github/workflows/test.yml"
bash "$box/scripts/check-ci-timeout-arithmetic.sh" >/dev/null 2>&1; rc_def=$?
OLIVARES_CI_TIMEOUT_MARGIN=-20 bash "$box/scripts/check-ci-timeout-arithmetic.sh" >/dev/null 2>&1; rc_neg=$?
OLIVARES_CI_TIMEOUT_MARGIN=abc bash "$box/scripts/check-ci-timeout-arithmetic.sh" >/dev/null 2>&1; rc_abc=$?
OLIVARES_CI_TIMEOUT_MARGIN=100 bash "$box/scripts/check-ci-timeout-arithmetic.sh" >/dev/null 2>&1; rc_100=$?
rm -rf -- "$box"
[ "$rc_def" = "1" ] && [ "$rc_neg" = "2" ] && [ "$rc_abc" = "2" ] && [ "$rc_100" = "1" ] \
	&& ok "MARGIN: default 1 · negative 2 (previously CERTIFIED the defect) · noninteger 2 (previously 1 with traceback) · valid 1" \
	|| bad "MARGIN" "default=$rc_def negative=$rc_neg noninteger=$rc_abc valid=$rc_100, expected 1/2/2/1"

# M8 · AN UNREADABLE ROW FROM THE HELPER. No case injected one, so the mutant that changes
# that `exit 2` into a `continue` survived whole: it printed «COULD NOT LOOK», went on, printed
# CLEAN and exited 0. It is the exact direction of the false green in the row protocol.
box="$(mktemp -d)"; mkdir -p "$box/scripts" "$box/.github/workflows"
cp "$GATE" "$box/scripts/"
# The stub goes in PYTHON, not in bash: the gate invokes it with `python3`, so a shell stub
# dies when parsed and the case would measure the «the helper died» guard instead of the row
# protocol's. The case itself caught it by MESSAGE, which is what it is for.
printf '%s\n' 'print("JOB\tx.yml\tjob1\t50\t10\t2\t1")' 'print("ROW-BROKEN")' > "$box/scripts/ci-timeouts.py"
printf '%s\n' 'jobs:
  x:
    timeout-minutes: 5
    steps:
      - name: a' > "$box/.github/workflows/test.yml"
output="$(bash "$box/scripts/check-ci-timeout-arithmetic.sh" 2>&1)"; rc=$?
rm -rf -- "$box"
case "$rc/$output" in
	2/*"unreadable helper row"*) ok "M8: an unreadable helper row blocks with 2 and does NOT continue to print CLEAN" ;;
	2/*) bad "M8 unreadable row" "rc=2 through another guard: $(printf '%s' "$output" | head -1)" ;;
	*) bad "M8 unreadable row" "rc=$rc, expected 2 — the gate continues reading after a row it cannot understand" ;;
esac

# M9 · THE STEP COUNT OF THE DIAGNOSTIC. Removing `pasos += 1` leaves the verdicts intact
# —they still come out 1— and corrupts the number of UNGUARDED steps that the message reports, which is
# computed as `pasos - conguarda` and would become NEGATIVE. No case looked at that number, so
# the mutant survived whole. A correct verdict with false evidence is worse than a
# red: it sends you to fix what is not broken.
box="$(mktemp -d)"; mkdir -p "$box/scripts" "$box/.github/workflows"
cp "$GATE" "$HELPER" "$box/scripts/"
printf '%s\n' 'jobs:
  bad:
    timeout-minutes: 30
    steps:
      - name: a
        timeout-minutes: 20
      - name: b
        timeout-minutes: 20
      - name: unguarded-one
      - name: unguarded-two' > "$box/.github/workflows/test.yml"
output="$(bash "$box/scripts/check-ci-timeout-arithmetic.sh" 2>&1)"; rc=$?
rm -rf -- "$box"
# Four steps, two with a guard -> the diagnostic has to say exactly 2 unguarded.
if [ "$rc" = "1" ] && printf '%s' "$output" | command grep -q '(+2 step(s) without timeouts)'; then
	ok "M9: the diagnostic correctly counts unguarded steps (2 of 4), beyond producing the correct verdict"
else
	bad "M9 step count" "rc=$rc and the diagnostic does not report '+2 unguarded step(s)': $(printf '%s' "$output" | command grep 'job limit' | tail -1)"
fi

# --- the plain reader REFUSES the shapes it would otherwise guess ---------------------
# Forced plain path, one fixture per shape, exact verdict AND reason: rc 2 through the guard that
# names the shape, never a row (a row is a guess: shapes 1-4 used to print one, 5 a traceback).
# plain_v <workflow> -> "<rc>/<first line of the gate output>", built on the plain helper above
plain_v() {
	printf '%s/%s' "$(plain "$1")" "$(plain "$1" text | head -1)"
}
# refuses <label> <reason substring> <workflow>
refuses() {
	local got
	got="$(plain_v "$3")"
	case "$got" in
		2/*"$2"*) ok "plain reader refuses $1 (2): $2" ;;
		2/*) bad "$1" "rc=2 through another guard: $got" ;;
		*) bad "$1" "got ${got%%/*}, expected 2 — the plain reader guessed: $got" ;;
	esac
}
GUARDS='    steps:
      - name: x
        timeout-minutes: 20
      - name: y
        timeout-minutes: 20'
refuses "a quoted job id" "unsupported job line" 'jobs:
  a:
    timeout-minutes: 30
'"$GUARDS"'
  "b":
    timeout-minutes: 100
    steps:
      - name: z'
# Any other column-2 spelling of a job id is refused the same way, not only the double-quoted one.
refuses "a single-quoted job id" "unsupported job line" "jobs:
  a:
    timeout-minutes: 30
$GUARDS
  'b':
    timeout-minutes: 100"
refuses "a job id with a space before the colon" "unsupported job line" "jobs:
  a:
    timeout-minutes: 30
$GUARDS
  b :
    timeout-minutes: 100"
# An explicit `? env` key is not the plain `key:` this reader knows: it used to stay inside job
# `a`, and the cap of `env` replaced a's own (100 against 40 instead of 30). A column-0 line that
# is not a plain mapping key is refused now (the regression review).
refuses "a column-0 explicit key after jobs" "unsupported top-level line" "jobs:
  a:
    timeout-minutes: 30
$GUARDS
? env
:
    timeout-minutes: 100"
# A top-level key that does not start with a letter ends `jobs:` too: `1:`, `0x:` and `.x:`
# are plain keys for YAML, and the cap under each one is not job a's (PyYAML reads 30 against 40).
for key_case in '1' '0x' '.x'; do
	refuses "a column-0 key '$key_case:' after jobs" "4 mention(s) of timeout-minutes and only 3 attributed" "jobs:
  a:
    timeout-minutes: 30
$GUARDS
$key_case:
    timeout-minutes: 99"
done
refuses "an anchored job line" "anchor or alias" 'jobs:
  j:
    timeout-minutes: 30
'"$GUARDS"'
  k: &k
    timeout-minutes: 99
    steps:
      - name: z'
refuses "an alias reusing a step" "anchor or alias" 'jobs:
  j:
    timeout-minutes: 30
    steps:
      - &s
        name: x
        timeout-minutes: 20
      - *s'
# The anchored node's own timeout is attributed once; every alias to it adds timeouts nobody
# counts, so the anchor is refused wherever it hides (own line, behind a tag) and so is each alias
# position. The alias fixtures anchor OUTSIDE `jobs:` so only the alias can trip them.
refuses "an anchor on its own line" "anchor or alias" 'jobs:
  a:
    timeout-minutes: 100
    steps:
      -
        &s
        name: x
        timeout-minutes: 20
  b:
    timeout-minutes: 30
    steps: [x, y]'
refuses "a tagged anchor" "anchor or alias" 'jobs:
  a:
    timeout-minutes: 100
    steps:
      - !!map &s
        name: x
        timeout-minutes: 20'
OUTSIDE='x-step: &s
  name: x
  timeout-minutes: 20
jobs:
  b:
    timeout-minutes: 30
    steps'
refuses "an alias after a list dash" "anchor or alias" "$OUTSIDE:
      - *s
      - *s"
refuses "an alias after a key" "anchor or alias" "$OUTSIDE: *s"
refuses "an alias first in a flow list" "anchor or alias" "$OUTSIDE: [*s]"
refuses "an alias after a flow comma" "anchor or alias" "$OUTSIDE: [x, *s]"
refuses "a Unicode line break hiding a job line" "Unicode line breaks" 'jobs:
  a:
    timeout-minutes: 30
'"$GUARDS"'
  # c'"$(printf '\xe2\x80\xa8')"'  b:
    timeout-minutes: 100'
refuses "a leading-zero value (YAML 1.1 octal)" "is not a literal" 'jobs:
  j:
    timeout-minutes: 010
    steps:
      - name: x'
refuses "a non-ASCII digit" "is not a literal" 'jobs:
  j:
    timeout-minutes: ²
    steps:
      - name: x'
# `²` is no Unicode decimal, so even `\d` rejects it; an Arabic-Indic digit parses with int() and
# is what separates `[0-9]` from `\d`, in the first position and in the rest.
refuses "a leading non-ASCII decimal digit" "is not a literal" 'jobs:
  j:
    timeout-minutes: ٣
    steps:
      - name: x'
refuses "a trailing non-ASCII decimal digit" "is not a literal" 'jobs:
  j:
    timeout-minutes: 1٣
    steps:
      - name: x'
# A block-scalar indicator counts only at the value position. The same characters inside a trailing
# comment (`: |`, `- >`) are comment text, and treating them as a block switched the anchor check off
# for every deeper line: a false CLEAN where a real YAML reader sums 30 against 40.
refuses "a block indicator in a job-line comment" "anchor or alias" 'jobs:
  j: # see: |
    timeout-minutes: 30
    steps:
      - &s
        timeout-minutes: 20
        run: echo
      - *s'
refuses "a block indicator in a steps-line comment" "anchor or alias" 'jobs:
  j:
    timeout-minutes: 30
    steps: # - >
      - &s
        timeout-minutes: 20
        run: echo
      - *s'
# For `- run: |` the block belongs to the key (column 8), not to the dash (column 6): a sibling key
# of the same step mapping is YAML, not script text.
refuses "a sibling key after a dash-line block scalar" "anchor or alias" 'jobs:
  j:
    timeout-minutes: 30
    steps:
      - run: |
        name: &n x
        timeout-minutes: 20'
# A header-looking line inside a multi-line quoted scalar is string text, not a block header: it
# used to open a fake block, and the alias on the closing line escaped the refusal. A quoted scalar
# that does not close on its line is refused outright, in both quote styles and after a flow `[`.
refuses "a header-looking line in a multi-line double-quoted scalar" "multi-line quoted scalar" 'env: &d {runs-on: ubuntu-latest}
jobs:
  j:
    timeout-minutes: 5
    x: ["a
      b: |
        ", *d ]
    steps:
      - run: echo hi'
refuses "a header-looking line in a multi-line single-quoted scalar" "multi-line quoted scalar" "env: &d {runs-on: ubuntu-latest}
jobs:
  j:
    timeout-minutes: 5
    x: ['a
      b: >
        ', *d ]
    steps:
      - run: echo hi"
# A quoted scalar has many spellings of its opener (behind a `!tag`, as a JSON-like key's value with
# or without a space before the colon, after `? `, after `{`, `[` or a comma, with a key that is
# itself a flow collection) and an escaped line break ends a double-quoted line still open. The
# continuation line `b: |` sits left of the key (a PyYAML or js-yaml reader still takes it), opens a
# fake block that hides the alias below, and a real YAML reader sums 30 against 40 where the plain
# one printed a row (a false CLEAN). Each opener is a fixture: <opener line> <text that closes the
# string on the line after `b: |`, its quote included>; every one is valid YAML.
open_one() {
	refuses "a header-looking line after the quoted opener '${3:-$1}'" "multi-line quoted scalar" "jobs:
  j:
    timeout-minutes: 30
    $1
   b: |
     $2
    steps:
      - &s
        name: x
        timeout-minutes: 20
      - *s"
}
open_one 'x: !!str "a' '"'
open_one "x: !!str 'a" "'"
open_one 'x: {"k":"a' '"}'
open_one "x: {'k':'a" "'}"
open_one '? "a' '"'
open_one 'x: [!!str "a' '"]'
open_one 'x: [1, "a' '"]'
open_one 'x: "a\' '"'
open_one 'x: "a \' '"'
open_one 'x: "a\"' '"'
open_one $'x:\n      "a' '"' 'x:, then "a on its own line'
open_one $'x:\n      - "a' '"' 'x:, then - "a as a list item'
open_one 'x: {? "a' '" : 1}'
open_one 'x: [? "a' '" : 1]'
open_one 'x: {"k" :"a' '"}'
open_one 'x: {[a]:"b' '"}'
open_one 'x: {{a: 1}:"b' '"}'
refuses "an escaped steps key" "quoted key with a backslash escape" 'jobs:
  a:
    timeout-minutes: 30
    "st\x65ps":
      - name: x
        timeout-minutes: 20'
# A quoted KEY with a backslash escape hides its name from the plain reader: `"timeout\x2dminutes"`
# is `timeout-minutes` to YAML, while the reader finds no literal to count (a CLEAN that summed 0
# where PyYAML sums 40). Every spelling of the escape is refused, at any column and in a flow map.
ESCAPE='quoted key with a backslash escape'
refuses "an escaped step key, \\x2d" "$ESCAPE" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        "timeout\x2dminutes": 20
      - name: y
        "timeout\x2dminutes": 20'
BS='\'
refuses "an escaped step key, \\u002d" "$ESCAPE" "jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        \"timeout${BS}u002dminutes\": 20"
refuses "an escaped step key, \\U0000002d" "$ESCAPE" "jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        \"timeout${BS}U0000002dminutes\": 20"
refuses "an escaped step key, uppercase hex digits" "$ESCAPE" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        "timeout\x2Dminutes": 20'
refuses "an escaped step key, a letter spelled with \\U" "$ESCAPE" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        "\U00000074imeout-minutes": 20'
refuses "an escaped steps key, \\u" "$ESCAPE" 'jobs:
  a:
    timeout-minutes: 30
    "\u0073teps":
      - name: x
        timeout-minutes: 20'
refuses "an escaped key name inside a flow sequence value" "$ESCAPE" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        env: ["timeout\x2dminutes"]
        timeout-minutes: 20'
refuses "an escaped job ceiling key" "$ESCAPE" 'jobs:
  a:
    "timeout\x2dminutes": 30
    steps:
      - name: x
        timeout-minutes: 20'
refuses "an escaped step key in a flow mapping" "$ESCAPE" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - {"timeout\x2dminutes": 20, name: x}'
refuses "an escaped step key after an explicit ?" "$ESCAPE" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        ? "timeout\x2dminutes"
        : 20'
refuses "an escaped step key after a ? alone on its line" "$ESCAPE" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        ?
          "timeout\x2dminutes"
        : 20'
# A top-level key is never block text, so an escaped `jobs` key is refused even when no line of the
# file spells the literal (the reader would otherwise drop the file and print no row).
refuses "an escaped top-level jobs key" "$ESCAPE" '"jo\x62s":
  a:
    steps:
      - name: x
        run: true'
# The key can be hidden behind a `?`, a tag, an anchor or a root flow map; each one is refused. A
# `?` line, a root flow map and a key split over lines stop at the top-level line guard first.
TOPLINEA='unsupported top-level line'
refuses "an escaped top-level jobs key after ?" "$TOPLINEA" '? "jo\x62s"
:
  a:
    steps:
      - name: x
        run: true'
refuses "an escaped top-level jobs key behind a tag" "$ESCAPE" '!!map "jo\x62s":
  a:
    steps:
      - name: x
        run: true'
refuses "an escaped top-level jobs key in a root flow map" "$TOPLINEA" '{"jo\x62s": {a: {steps: [{name: x}]}}}'
refuses "an escaped key after ? alone, tag on the next line" "$ESCAPE" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        ?
          !!str "timeout\x2dminutes"
        : 20'
refuses "an escaped key after a ? with a comment" "$ESCAPE" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        ? # c
          "timeout\x2dminutes"
        : 20'
refuses "a top-level jobs key split over two lines" "$TOPLINEA" '"jo\
bs":
  a:
    steps:
      - name: x
        run: true'
# Not refused: a single-quoted key is a literal backslash in YAML (no escape, no timeout key), and a
# column-0 value with a backslash is not a key. Both must be read, with the step guard summed: a
# step of 40 under a ceiling of 30 is rc 1 only when the reader reads the step line.
ctl2="$(plain 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        '"'"'timeout\x2dminutes'"'"': 20
        timeout-minutes: 40')"
[ "$ctl2" = 1 ] && ok "a single-quoted key with a backslash is a literal, read and summed (1)" \
	|| bad "single-quoted key control" "rc=$ctl2, expected 1"
# An escape that does not spell a name exactly is not the key: the trailing \n makes it another string.
ctl5="$(plain 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        env: "timeout\x2dminutes\n"
        timeout-minutes: 40')"
[ "$ctl5" = 1 ] && ok "a quoted token that only starts like a key name is read and summed (1)" \
	|| bad "near-name control" "rc=$ctl5, expected 1"
# A block scalar body is script text to YAML, and the reader skips it, so an escape spelling inside a
# run: body is read, not refused (ordinary escapes in a body stay readable too).
ctl4="$(plain 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        run: |
          echo "timeout\x2dminutes": 99
        timeout-minutes: 40')"
[ "$ctl4" = 1 ] && ok "an escape spelling inside a run: body is script text, read and summed (1)" \
	|| bad "run body control" "rc=$ctl4, expected 1"
ctl3="$(plain 'name: "a\tb"
jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        timeout-minutes: 40')"
[ "$ctl3" = 1 ] && ok "a column-0 double-quoted value with a backslash is read and summed (1)" \
	|| bad "column-0 value control" "rc=$ctl3, expected 1"
# Control: a double-quoted VALUE with a backslash is read, not refused (the run: scripts of the tree
# are full of them), and the step guard next to it is summed.
ctl="$(plain 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        run: printf "%s\n" x
        timeout-minutes: 40')"
if [ "$ctl" = 1 ]; then
	ok "plain reader reads a double-quoted value with a backslash (a run: line) and sums the step (1)"
else
	bad "escape control" "rc=$ctl, expected 1: the key rule refused a value or skipped the step"
fi
# A quote inside a plain key is a literal and must not pair with the real opener: `'s: '` is not a
# closed string, whether the stray one follows a space or a letter, and whatever follows the pair.
open_one "it 's: 'a" "'"
open_one "don't: 'a" "'"
open_one "k ': ' abc" "z'"
open_one 'k ": " abc' 'z"'
# Quotes glued to `-`, `?`, `:`, `,` or `[` are an opener in a flow collection and text in a plain
# scalar; the line cannot say which, so the reading that leaves the string open is enough to refuse.
open_one 'a-"b: "c' 'x"'
open_one 'a? "b: "c' 'x"'
open_one 'a:"b: "c' 'x"'
open_one "a,'b: 'c" "x'"
open_one "a['b: 'c" "x'"
open_one 'k: [a-"b, "c' 'x"]'
# `??` is a plain scalar, not two indicators: its quote is text, and the `'` after `: ` opens.
open_one '?? "a: '"'"'b"c' "x'"
# A flow collection that spans lines is refused at its own first line, before its continuation
# lines are read at all: the quote reading of a continuation that starts with a quote is never
# reached. This is a stronger guard than the quoted-scalar one, and the reason names it.
refuses "a flow mapping left open at 'k: {ab, then a continuation line" "multi-line flow collection" 'jobs:
  j:
    timeout-minutes: 30
    k: {ab
      '"'"'x,'"'"'
   b: |
     x'"'"'}
    steps:
      - &s
        name: x
        timeout-minutes: 20
      - *s'
refuses "a flow sequence left open at 'k: [ab, then a continuation line" "multi-line flow collection" 'jobs:
  j:
    timeout-minutes: 30
    k: [ab
      "c, '"'"'d" e
   b: |
     x'"'"']
    steps:
      - &s
        name: x
        timeout-minutes: 20
      - *s'
# A quote after an anchor is the quote after a node property.
open_one '? &a "b' 'x"'
open_one 'k: {&a "b' 'x"}'
open_one 'k: [? &a "b' 'x"]'
open_one 'k: [{&a "b' 'x"}]'
open_one '? ? &a "b' 'x"'
# A `''` inside a single-quoted string is an escaped quote, so it can also reopen one.
open_one "k: 'a''" "x'"
# A flow mapping may hold a multi-line quoted key, and a tag may be glued to the token before it.
open_one 'k: {"a' 'x"}'
open_one 'k: [a,!!str "a' 'x"]'
open_one 'k: {"b":!!str "a' 'x"}'
# Control: text that only LOOKS like the shapes above is still read, so the refusals do not eat
# real workflows (`&&`, `*` globs and a quoted `&` are everyday shell and expression syntax, and
# a `run: |` block is script text: a `*pattern)` case arm or a `, *args` splat there is not an
# alias; measured on release.yml).
got="$(plain_v 'jobs:
  ok:
    timeout-minutes: 50
    if: ${{ github.ref == '"'"'x'"'"' && github.actor != '"'"'y'"'"' }}
    steps:
      - name: "build & test"
        timeout-minutes: 20
        run: |
          cp *foo bar \
          && ls -l *
          case "$v" in
            *GitVersion:*) echo skip ;;
          esac
          python3 -c "check_output([x, *args])"
      - name: tail')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "plain reader still READS jobs with &&, * globs and a quoted & (0)" ;;
	*) bad "over-refusal control" "got $got, expected 0/..." ;;
esac
# Quoted scalars that close on their own line, an escaped quote, a doubled single quote and quotes
# inside an expression are everyday workflow text and are still read.
got="$(plain_v 'jobs:
  ok:
    timeout-minutes: 50
    if: ${{ contains(github.event.head_commit.message, '"'"'[skip ci]'"'"') }}
    steps:
      - name: "say \"hi\", then go"
        timeout-minutes: 20
      - name: '"'"'it'"''"'s fine'"'"'
      - run: echo ok # it'"'"'s a note')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "plain reader still READS quoted scalars that close on their line (0)" ;;
	*) bad "over-refusal control (quoted scalars)" "got $got, expected 0/..." ;;
esac
# A quote inside a plain scalar is literal text: an apostrophe after a letter (`run's`), quotes in
# the middle of a shell word (`x="a"b`, `echo "x"y`), the shell's `'\''` idiom, and a quote that only
# appears in a trailing comment. A first version of the scan that refused them refused 13 of the 37
# real workflows.
Q="'"
got="$(plain_v "jobs:
  ok:
    timeout-minutes: 50
    steps:
      - name: remove this run${Q}s image tag
        timeout-minutes: 20
      - run: x=\"a\"b
      - run: echo \"x\"y
      - run: echo ${Q}it${Q}\\${Q}${Q}s${Q}
      - name: tail # todo: \"the docs")"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "plain reader still READS a plain scalar with literal quotes and a quote in a comment (0)" ;;
	*) bad "over-refusal control (literal quotes)" "got $got, expected 0/..." ;;
esac
# A string that closes on its line is read whatever its last characters are: a quote that follows
# `, `, `: ` or `- ` inside it is its end, not a second opener.
got="$(plain_v "jobs:
  ok:
    timeout-minutes: 50
    steps:
      - name: \"Build, test, \"
        timeout-minutes: 20
      - name: ${Q}Usage: ${Q}
      - name: \"a - \"
      - name: {\"k\": \"v\"}
      - run: echo \"a\" \"b\"
      - if: env.A != ${Q}${Q}
        run: echo ${Q}${Q} \"\"")"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "plain reader still READS closed strings that end in punctuation and flow mappings (0)" ;;
	*) bad "over-refusal control (closed strings)" "got $got, expected 0/..." ;;
esac
# The block-scalar form with a dash and a comment after the indicator is still a block: its script
# text (a `*pattern)` case arm) is not an alias.
got="$(plain_v 'jobs:
  ok:
    timeout-minutes: 50
    steps:
      - run: | # note
          case "$v" in
            *x*) echo skip ;;
          esac
        timeout-minutes: 20')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "plain reader still READS a dash-line block scalar with a trailing comment (0)" ;;
	*) bad "over-refusal control (dash-line block)" "got $got, expected 0/..." ;;
esac

# --- a multi-line flow collection, a block scalar body and a very long line ------------
# A flow collection may span lines, and a `#` after a space hides its closing bracket. Read line by
# line, `env: { # }` left the reader in job a with its `}` three lines below, so the cap inside the
# collection replaced the job's own (1000 against 10), and a header-looking line inside one (`>`
# alone) opened a fake block that hid an escaped key (the reader summed 0 where PyYAML sums 40).
# A collection that opens at a node start and is still open at the end of its line is refused.
refuses "a flow mapping whose closing brace hides behind a comment" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    runs-on: x
    env: { # }
      A: 1,
    timeout-minutes: 1000
    }
    steps:
      - run: x
        timeout-minutes: 50'
refuses "flow mappings that hold a header-looking line and an escaped key" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - {name: foo
         >
           , "timeout\x2dminutes": 20}
      - {name: foo
         |
           , "timeout\x2dminutes": 20}'
# A closer only closes its own opener: `{]` is invalid YAML, and popping the `{` with the `]` would
# approve a file PyYAML rejects.
refuses "a flow collection whose closer does not match its opener" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    steps:
      - run: x
        timeout-minutes: 30
    env: {]
    timeout-minutes: 1000'
refuses "a flow sequence closed by a mapping brace" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    steps:
      - run: x
        timeout-minutes: 30
    env: [}
    timeout-minutes: 1000'
# A mismatched closer stays mismatched even when a matching one follows: `{a] }` is invalid YAML,
# and letting the later `}` close the `{` printed a row for a file PyYAML rejects.
refuses "a mismatched closer followed by a matching one" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    steps:
      - run: x
        timeout-minutes: 30
    env: {a] }
    timeout-minutes: 1000'
# Outside jobs the open collection and the open quote change what this reader sees just the same:
# either can hide the `jobs:` line below it, and PyYAML rejects the file in both cases.
refuses "a flow collection left open outside jobs" "multi-line flow collection" 'on: {push,
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
refuses "a quoted scalar left open outside jobs" "multi-line quoted scalar" 'name: "unterminated
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
# The same check runs after `jobs:` ends: the old reader ended the block at the top-level line and
# never looked at it, so a row was printed for a file PyYAML rejects.
refuses "a flow collection left open after jobs" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20
on: {push,'
# Every opener spelling: after `key: `, behind a tag, nested, and with a `#` that hides the closer.
# Each hides a `timeout-minutes: 1000` that a line-by-line reader takes for the job cap (PyYAML
# reads 30 against 20); every one is valid YAML.
open_two() {
	refuses "a flow collection left open after '$1'" "multi-line flow collection" "jobs:
  j:
    timeout-minutes: 30
    $1
    timeout-minutes: 1000
    $2
    steps:
      - name: x
        timeout-minutes: 20"
}
open_two 'x: [a,' ']'
open_two 'x: {a: 1,' '}'
open_two 'x: [' ']'
open_two 'x: !!seq [a,' ']'
open_two 'x: [[a,' ']]'
open_two 'x: {a: [1,' ']}'
open_two 'x: [a, # ]' ']'
open_two 'x:   {   # }' '}'
# Inside a flow collection the colon may touch the opener (`{x:[a]}`, JSON style); at block level
# `x:[a]` is a plain scalar, so the space is only required there. Missing the adjacent form closed
# the collection early and printed a row for a file PyYAML rejects (the regression review).
refuses "a flow sequence opened after a colon with no space" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    env: {x:[a}
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50'
# A closer or a comma where a node starts is invalid YAML: a plain scalar cannot begin with a flow
# indicator, and a second closer after a collection just closed has nothing to close (`[x]]`).
# Text inside a plain scalar (`echo a, b ]`) stays text (control below).
closes() {
	refuses "a stray '$1' where a node starts" "multi-line flow collection" "jobs:
  a:
    timeout-minutes: 10
    $1
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50"
}
closes 'env: ]'
closes 'env: }'
closes 'env: ,'
closes 'env: [x]]'
# Text after a closed collection is not YAML: the value ended at the closer. Reading the rest as a
# plain scalar printed a row PyYAML rejects (the regression review).
refuses "text after a closed flow sequence" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    env: [x] y
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50'
refuses "a quoted scalar after a closed flow mapping" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    env: {x: 1} "y"
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50'
refuses "a flow opener after a closed collection" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    env: [x] [y]
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50'
refuses "a comma after a closed collection" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    env: [x],
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50'
# A closer or comma where a node starts is refused at the line start too: only a `}` there is
# expression text from a `${{ }}` that continues on the next line (control below).
refuses "a stray ']' at the line start" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    env:
      ]
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50'
refuses "a stray ',' at the line start" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    env:
      ,
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50'
# A lone `}` at the line start has nothing to close. Only the doubled `}}` of a `${{ ... }}`
# expression that continues on the next line is excused; excusing any `}` let a lone one close
# nothing and the cap after it became the job's own (PyYAML rejects the file) (the regression review).
refuses "a lone '}' at the line start" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    env:
      }
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50'
# A quote where a separator would be, after a collection that already closed, cannot start a
# scalar: `env: [x] ""` ended the value at the closer (the regression review).
refuses "a quoted scalar with nothing after it" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    env: [x] ""
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50'
# An explicit-key indicator stands alone: the opener after it is a node start, and the collection
# is still open at the end of the line (PyYAML rejects the explicit key here) (the regression review).
refuses "a flow after an explicit key indicator" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    k: ? [a,
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50'
# A flow collection may also start at the line start (a value on the line below its key). The
# opener must be read there; a mutation that only kept the after-dash case stayed green
# (the regression review).
refuses "a flow collection opened at the line start" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    env:
      {A: 1,
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50'
# The quote scanner's escape rules are load-bearing: without them a `\"` or `''` closes the
# string early, the collection looks closed, and the cap after it is read as the job's own
# (PyYAML reads the collection over the next line) (the regression review).
refuses "a flow mapping whose quoted value escapes the closing quote" "multi-line flow collection" 'jobs:
  a:
    timeout-minutes: 10
    env: {a: "b\"}c",
      d: 1}
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50'
refuses "a flow mapping whose quoted value doubles a single quote" "multi-line flow collection" "jobs:
  a:
    timeout-minutes: 10
    env: {a: 'it''}s',
      d: 1}
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50"
# Control: collections that close on their line, and brackets that are text (inside a plain scalar,
# a quoted string or a comment), are still read. `${{ }}` is the everyday one.
got="$(plain_v 'jobs:
  ok:
    timeout-minutes: 50
    strategy: { matrix: { os: [a, b] } }
    env: { A: 1 } # a { comment
    needs: [x, y] # ]
    if: ${{ contains(fromJSON('"${Q}"'["a","b"]'"${Q}"'), matrix.os) }}
    steps:
      - name: "[ x"
        run: echo ${{ matrix.os }} [x] {y} [ {
        timeout-minutes: 20
      - name: '"${Q}"'{'"${Q}"'')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "plain reader still READS closed flow collections and bracket text (0)" ;;
	*) bad "over-refusal control (flow collections)" "got $got, expected 0/..." ;;
esac
# Controls for the review shapes: an adjacent colon inside a collection, escapes that close on
# their line, and flow indicators as plain-scalar text are still read, not refused.
got="$(plain_v 'jobs:
  ok:
    timeout-minutes: 50
    env: {x:[a]}
    steps:
      - run: echo a, b ] } ,
        timeout-minutes: 20')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "plain reader READS an adjacent colon in a closed collection and indicators as text (0)" ;;
	*) bad "over-refusal control (adjacent colon, flow text)" "got $got, expected 0/..." ;;
esac
got="$(plain_v 'jobs:
  ok:
    timeout-minutes: 50
    env: {a: "b\"c"}
    steps:
      - run: x
        timeout-minutes: 20')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "plain reader READS a closed flow collection with an escaped double quote (0)" ;;
	*) bad "over-refusal control (escaped double quote)" "got $got, expected 0/..." ;;
esac
got="$(plain_v "jobs:
  ok:
    timeout-minutes: 50
    env: {a: 'it''s'}
    steps:
      - run: x
        timeout-minutes: 20")"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "plain reader READS a closed flow collection with a doubled single quote (0)" ;;
	*) bad "over-refusal control (doubled single quote)" "got $got, expected 0/..." ;;
esac
# A collection that closes and is followed by a comma and another key is valid YAML; the comma
# resets the just-closed state, so the following text is not a stray token.
got="$(plain_v 'jobs:
  ok:
    timeout-minutes: 50
    env: {x: [1, 2], y: 3}
    steps:
      - run: x
        timeout-minutes: 20')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "plain reader READS a closed collection followed by a comma and a key (0)" ;;
	*) bad "over-refusal control (comma inside a collection)" "got $got, expected 0/..." ;;
esac
# A `?` glued to the word before it is plain-scalar text, not an explicit-key indicator: the `[`
# after it does not open a collection. PyYAML reads the multi-line scalar.
got="$(plain_v 'jobs:
  ok:
    timeout-minutes: 50
    steps:
      - run: echo really? [x,
          y]
        timeout-minutes: 20')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "plain reader READS a question mark inside a plain scalar (0)" ;;
	*) bad "over-refusal control (question mark in text)" "got $got, expected 0/..." ;;
esac
# A multi-line `${{ }}` expression continues on a line that starts with `}}`: that is text, not a
# stray closer (the real tree has `}}/postgres?sslmode=disable`).
got="$(plain_v 'jobs:
  ok:
    timeout-minutes: 50
    steps:
      - name: x
        run: echo ${{ github.event.client_payload
          }}done
        timeout-minutes: 20')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "plain reader READS a line starting with }} as expression text (0)" ;;
	*) bad "over-refusal control (line-start }})" "got $got, expected 0/..." ;;
esac

# The reader knows job ids at column 2 only. With `jobs:` indented by one space they sit at column 1,
# which it did not see, so what it read at column 2 was nested in them: the body of `k: |` made
# `fake` a job and the `timeout-minutes` in the body of `z: |` replaced a ceiling (PyYAML reads job
# a, 10 against 50), and a nested key was a job where PyYAML has none. Refused at the first column-1 line.
refuses "block scalar bodies read as a job id and a ceiling" "jobs indented by one space" 'jobs:
 k: |
  fake:
 a:
    timeout-minutes: 10
    steps:
      - run: x
        timeout-minutes: 50
 z: |
    timeout-minutes: 1000'
refuses "a key nested under a column-1 job read as a job" "jobs indented by one space" 'jobs:
 a:
  b:
    timeout-minutes: 10
    steps:
      - run: x
        timeout-minutes: 5'
# The text of a block scalar is script text: a `timeout-minutes` written there is neither a cap nor
# a guard. It is still counted as a mention, so the reader refuses the file instead of printing a
# row PyYAML would not (the regression, shape 3).
refuses "a timeout-minutes written in a block scalar body" "mention(s) of timeout-minutes" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: |
          timeout-minutes: 1000
        timeout-minutes: 20'
# A keyless `- |` scalar is the dash's node: its body may start at the dash column + 2, which is
# also the column a step guard would use, so the header's parent is the dash and not the indicator.
refuses "a timeout-minutes written in a keyless block scalar body" "mention(s) of timeout-minutes" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - |
        timeout-minutes: 1000
      - name: x
        timeout-minutes: 20'
# Node properties do not stop the indicator from being a header: without the tag the body was
# read as YAML and `timeout-minutes: 1000` replaced the step guard (PyYAML reads a string step).
refuses "a timeout-minutes written in a tagged keyless block body" "mention(s) of timeout-minutes" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - !!str |
        timeout-minutes: 1020'
# An indicator alone on its line has no parent on that line: its body's end cannot be derived, so
# the reader refuses instead of swallowing the rest of the job as body.
refuses "a block scalar indicator on its own line" "indicator on its own line" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20
    x:
      |
      text'
# A block header's key cannot hold an unquoted `: `: PyYAML rejects `if: echo a: |`, but RE_BLOQUE
# took the whole text as the key and skipped the next line, which could hide a cap (the regression
# review).
refuses "a block scalar key holding an unquoted colon" "unquoted colon" 'jobs:
  a:
    timeout-minutes: 10
    if: echo a: |
      whatever
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50'
# A quoted key is refused the same way: the guard cannot tell a quoted `: ` from a plain one
# (PyYAML reads this key; refusing more is the allowed direction) (the regression review).
refuses "a quoted block scalar key holding a colon" "unquoted colon" 'jobs:
  a:
    timeout-minutes: 10
    "a: b": |
      whatever
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50'
# A block indicator whose suffix is not a YAML header is not a header: PyYAML rejects all four,
# but the reader took the next cap as the job's own (the regression review). `|0` is an invalid indent
# indicator, `|#c` needs a space before the comment, and text after the indicator is not a
# chomping/indent suffix. The keyless form is the same shape at the dash's node.
bad_block() {
	refuses "$1" "block scalar indicator" "jobs:
  a:
    timeout-minutes: 10
    $2
    timeout-minutes: 1000
    steps:
      - run: x
        timeout-minutes: 50"
}
bad_block "a block header with text after the indicator" 'run: | junk'
bad_block "a block header with a zero indent indicator" 'run: |0'
bad_block "a block header whose comment has no space" 'run: |#c'
bad_block "a block header whose suffix is text" 'run: >good'
# An explicit indentation indicator (`|2`) is valid YAML, but it says where the body starts, and
# the reader does not place it: ignoring it read the body as structure. The strict header accepts
# only the chomping signs, so the loose detector refuses every other suffix (the regression review).
bad_block "a block header with an explicit indent indicator" 'run: |2'
bad_block "a block header with an indent indicator and chomping" 'run: |2+'
bad_block "a block header with chomping and an indent indicator" 'run: |-2'
# A `#` inside a plain key is the key's text when no space precedes it, so `run: a#b: |` is a
# block header spelling the strict key pattern cannot hold. PyYAML rejects the line; missing it
# read the next cap as the job's own (the regression review).
bad_block "a block header whose key holds a hash" 'run: a#b: |'
refuses "a keyless block header with text after the indicator" "block scalar indicator" 'jobs:
  a:
    timeout-minutes: 10
    steps:
      - run: x
        timeout-minutes: 20
      - | junk
        timeout-minutes: 30'
# The body skip is not jobs-only: a top-level `env: X: |` body is text too, and a `{` there must
# not be read as an open flow collection.
got="$(plain_v 'env:
  X: |
    timeout-minutes: 1
    { unclosed
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "a top-level block scalar body is not read as YAML (0)" ;;
	*) bad "top-level block scalar body" "got ${got:0:200}, expected 0/..." ;;
esac
# Guard order: the body skip runs before the quote/flow checks, so script text containing an
# unclosed `{` is still just text.
got="$(plain_v 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: |
          { echo start;
        timeout-minutes: 20')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "an unclosed brace inside a run body is not read as YAML (0)" ;;
	*) bad "flow text inside a block body" "got ${got:0:200}, expected 0/..." ;;
esac
# The body starts one column past the key: the threshold is exactly `sangria > bloque` (in ci-timeouts.py).
got="$(plain_v 'jobs:
  a:
    timeout-minutes: 30
    x: |
     { body
    steps:
      - run: x
        timeout-minutes: 20')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "a block body at key column + 1 is skipped (0)" ;;
	*) bad "block body boundary" "got ${got:0:200}, expected 0/..." ;;
esac
# RE_COL1 is a guard INSIDE jobs: a one-space indented mapping outside them is read past.
got="$(plain_v 'env:
 FOO: bar
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "a one-space indented mapping outside jobs does not trip RE_COL1 (0)" ;;
	*) bad "column-1 control outside jobs" "got ${got:0:200}, expected 0/..." ;;
esac
# A `jobs:` with a value is not a mapping. The global body tracker used to take `jobs: |` for a
# block header, skip its body and print no row; a readable sibling file then turned the missing
# rows into CLEAN. The header itself is refused now (the regression review).
refuses "a jobs: scalar instead of a mapping" "jobs with a value" 'jobs: |
  timeout-minutes: 1000'
# YAML needs whitespace between a key's colon and its value: `#` without a space before it is not
# a comment (`jobs:#c` is a plain scalar), and NBSP is not a separation character. The structural
# patterns accepted zero spaces via `\s*`, so these read as the bare forms and a file PyYAML
# rejects printed rows (the regression review).
refuses "a jobs: header whose comment has no space" "jobs with a value" 'jobs:#comment
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
refuses "a jobs: header with a non-breaking space" "jobs with a value" "$(printf 'jobs:\302\240\n  a:\n    timeout-minutes: 30\n    steps:\n      - run: x\n        timeout-minutes: 20')"
refuses "a job id whose colon has no space before a comment" "unsupported job line" 'jobs:
  a:#comment
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
refuses "a steps: key whose comment has no space" "steps with a value" 'jobs:
  a:
    timeout-minutes: 30
    steps:#comment
      - run: x
        timeout-minutes: 20'
refuses "a timeout-minutes value with no space" "mention(s) of timeout-minutes" 'jobs:
  a:
    timeout-minutes:30
    steps:
      - run: x
        timeout-minutes: 20'
# The same no-space rule on the other three structural patterns: ` +` that drifts back to `\s+`
# would read these as the bare forms and approve a file PyYAML rejects (the regression review).
refuses "a job id whose colon has a non-breaking space" "unsupported job line" "$(printf 'jobs:\n  a:\302\240#c\n    timeout-minutes: 30\n    steps:\n      - run: x\n        timeout-minutes: 20')"
refuses "a steps: key with a non-breaking space" "steps with a value" "$(printf 'jobs:\n  a:\n    timeout-minutes: 30\n    steps:\302\240#c\n      - run: x\n        timeout-minutes: 20')"
refuses "a timeout-minutes key whose space is a non-breaking space" "mention(s) of timeout-minutes" "$(printf 'jobs:\n  a:\n    timeout-minutes:\302\24030\n    steps:\n      - run: x\n        timeout-minutes: 20')"
# CRLF files are legal YAML and must stay readable. The reader opens files in text mode, whose
# universal newlines turn `\r\n` into `\n` before matching, so the patterns carry no `\r?`; this
# test pins the outcome (a Windows checkout still reads), not a dead regex branch.
got="$(plain_v "$(printf 'jobs:\r\n  a:\r\n    timeout-minutes: 30\r\n    steps:\r\n      - run: x\r\n        timeout-minutes: 20\r\n')")"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "a CRLF workflow is read (0), 1 of 1 job(s)" ;;
	*) bad "CRLF workflow" "got ${got:0:200}, expected 0/1 of 1 job(s)" ;;
esac
# A second YAML document is not something `safe_load` reads: it raises ("expected a single
# document"), so the gate refuses, while reading only the first and printing a row approved a
# file PyYAML rejects (the regression review). A directive is the same class: `%TAG` can change what a
# tag means, which the plain reader cannot follow, so it refuses too — over-refusal is the
# allowed direction of the one-way rule.
refuses "a second YAML document" "document marker" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20
---
foo: bar'
refuses "a YAML directive" "document marker" '%YAML 1.2
---
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
# A marker or directive is refused wherever it is structural, not only at column 0 and not only in
# its exact spelling. PyYAML raises on every one of these (`mapping values are not allowed here`,
# `while scanning a directive`), and skipping the line printed the rows below it (the regression review).
refuses "an indented document marker" "document marker" ' ---
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
refuses "a marker glued to a comment" "document marker" '---#c
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
refuses "an unknown directive" "document marker" '%FOO bar
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
refuses "a YAML directive without its separator" "document marker" '%YAML1.2
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
refuses "a BOM before a directive" "document marker" "$(printf '\357\273\277')%TAG ! !foo
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20"
# A UTF-8 BOM at the start of a stream is legal and PyYAML ignores it, so the plain reader strips
# it too instead of losing the first line and printing no row at all.
got="$(plain_v "$(printf '\357\273\277')jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        timeout-minutes: 20")"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "a BOM before jobs: is read (0), 1 of 1 job(s)" ;;
	*) bad "BOM workflow" "got ${got:0:200}, expected 0/1 of 1 job(s)" ;;
esac
# A marker needs whitespace, a comment or the end of the line after it, so these two are mapping
# keys for YAML and stay readable. Refusing them would turn a valid workflow into a NOPUEDO.
for key_case in '---foo' '...foo'; do
	got="$(plain_v "$key_case: bar
jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: x
        timeout-minutes: 20")"
	case "$got" in
		0/*"1 of 1 job(s)"*) ok "a top-level key '$key_case:' is read (0)" ;;
		*) bad "top-level key $key_case" "got ${got:0:200}, expected 0/1 of 1 job(s)" ;;
	esac
done
# A column-0 line that is not a mapping key is block structure this reader cannot attribute.
# PyYAML rejects a sequence root, the malformed marker and plain junk; it reads a flow root as a
# mapping with `jobs`, which makes the plain reader's refusal the allowed direction (the regression
# review).
refuses "a malformed document marker" "unsupported top-level line" '----
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
refuses "a sequence document" "unsupported top-level line" '- foo
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
refuses "a flow-style document" "unsupported top-level line" '{jobs: {a: {timeout-minutes: 30, steps: [{name: x, timeout-minutes: 20}]}}}'
refuses "a top-level line that is not a key" "unsupported top-level line" 'not a key
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
# GitHub reads a positive number of minutes; zero and negative values were literals to the plain
# path. Both are refused now, on both paths (the regression review).
refuses "a zero timeout" "timeout-minutes is not a literal" 'jobs:
  a:
    timeout-minutes: 0
    steps:
      - run: x
        timeout-minutes: 20'
refuses "a negative timeout" "timeout-minutes is not a literal" 'jobs:
  a:
    timeout-minutes: -20
    steps:
      - run: x
        timeout-minutes: 20'
# --- fourth review round: shapes the plain reader approved where PyYAML refuses ---------------
# plain_two <suspect file contents> -> "<rc>/<first line>" via the forced plain path,
# with a valid workflow next to it. Alone, the shell's "no jobs" guard gives 2 through both paths
# and hides the divergence; beside a readable file, the missing rows used to become CLEAN.
plain_two() {
	local box out txt
	box="$(mktemp -d)"
	mkdir -p "$box/scripts" "$box/.github/workflows"
	cp "$GATE" "$HELPER" "$box/scripts/"
	printf '%s\n' 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20' > "$box/.github/workflows/valid.yml"
	printf '%s\n' "$1" > "$box/.github/workflows/suspicious.yml"
	txt="$(OLIVARES_CI_TIMEOUTS_NO_YAML=1 bash "$box/scripts/check-ci-timeout-arithmetic.sh" 2>&1)"
	out=$?
	rm -rf -- "$box"
	printf '%s/%s' "$out" "$(printf '%s' "$txt" | head -1)"
}
# A job with no lines under it is a null value, not a job without a cap: the PyYAML path refuses
# it as a non-mapping, while the plain reader printed nothing for it and CLEANed the tree when a
# readable sibling had rows (the regression review).
refuses "a null job" "job 'a' is not a mapping" 'jobs:
  a:
  b:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
# An empty or comment-only workflow is not a document with jobs: `safe_load` returns None and the
# PyYAML path refuses it. The plain reader printed no rows and a readable sibling turned that
# silence into CLEAN (the regression review).
for empty in '' '# only a comment'; do
	label="an empty document"
	[ -n "$empty" ] && label="a comment-only document"
	got="$(plain_two "$empty")"
	case "$got" in
		2/*"document is not a mapping"*) ok "plain reader refuses $label beside a valid file (2)" ;;
		2/*) bad "$label" "rc=2 through another guard: $got" ;;
		*) bad "$label" "got $got, expected 2 — the plain reader approved the tree" ;;
	esac
done
# A plain scalar cannot hold an unquoted `: `: PyYAML rejects `env: FOO: bar` with "mapping
# values are not allowed here", while the reader ignored the line and printed a row. A quote in
# the middle of a plain scalar is text for YAML, so `run: echo "a: b"` is refused too; only a
# quote that certainly opens a string (`name: "a: b"`) hides the colon (the regression review).
refuses "an unquoted colon in a step value" "unquoted colon in a value" 'jobs:
  a:
    runs-on: ubuntu: latest
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
refuses "an unquoted colon in a top-level value" "unquoted colon in a value" 'on: push
env: FOO: bar
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
refuses "a value ending in a colon" "unquoted colon in a value" 'jobs:
  a:
    name: b:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
refuses "a quoted colon inside a plain scalar" "unquoted colon in a value" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: echo "a: b"
        timeout-minutes: 20'
# Control: a flow mapping is read (the colon inside it is not the plain marker), as are a URL and
# a quoted string opened right after its key. Without this, a scanner that refuses every second
# colon would pass the four cases above and break the real tree.
got="$(plain_v 'on: push
env: {FOO: bar}
jobs:
  a:
    timeout-minutes: 30
    steps:
      - name: "a: b"
        run: see https://example.com/x
        timeout-minutes: 20')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "a flow mapping, a URL and a quoted value stay readable (0)" ;;
	*) bad "colon controls" "got ${got:0:200}, expected 0/1 of 1 job(s)" ;;
esac
# A `jobs` key written as a quoted string (or with a space before the colon) is the same mapping
# for YAML, but the plain reader only knows `jobs:` at column 0: it ignored the key, and a valid
# sibling turned the missing rows into CLEAN. PyYAML reads the key and refuses a non-mapping
# value, so approving the tree was the wrong direction (the regression review).
got="$(plain_two '"jobs": [a, b]')"
case "$got" in
	2/*"quoted key or a space before the colon"*) ok "plain reader refuses a quoted jobs key beside a valid file (2)" ;;
	2/*) bad "quoted jobs key" "rc=2 through another guard: $got" ;;
	*) bad "quoted jobs key" "got $got, expected 2 — the plain reader approved the tree" ;;
esac
got="$(plain_two 'jobs :
  a:
    timeout-minutes: 30')"
case "$got" in
	2/*"quoted key or a space before the colon"*) ok "plain reader refuses a space before the jobs colon (2)" ;;
	2/*) bad "jobs key with a space" "rc=2 through another guard: $got" ;;
	*) bad "jobs key with a space" "got $got, expected 2 — the plain reader approved the tree" ;;
esac
# The two top-level structure branches that carry a colon are pinned on their own: a sequence
# entry and an explicit key that hold a mapping. PyYAML refuses both, and deleting either
# alternative of RE_TOP_ESTRUCTURA made the reader print a JOB row (the regression review).
refuses "a top-level sequence entry holding a mapping" "unsupported top-level line" '- a: b
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
refuses "a top-level explicit key holding a mapping" "unsupported top-level line" '? a: b
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
# A bare `...` is an end marker wherever it is structural: indented inside a job, PyYAML fails
# scanning a simple key, and without the `\.\.\.` branch the reader printed the cap that follows
# it (the regression review).
refuses "an end marker inside a job" "document marker" 'jobs:
  a:
    timeout-minutes: 10
    ...
    timeout-minutes: 1000
    steps:
      - run: x'
# Control: `+` chomping is valid block-scalar header syntax and the real tree uses `>-`; narrowing
# RE_BLOQUE to `-` alone would break a valid workflow without any case saying so.
got="$(plain_v 'x: |+
  body
jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20')"
case "$got" in
	0/*"1 of 1 job(s)"*) ok "a block scalar with + chomping stays readable (0)" ;;
	*) bad "valid + chomping" "got ${got:0:200}, expected 0/1 of 1 job(s)" ;;
esac
# MAX_LINEA applies to every line, not only to lines inside jobs: a 100 KB top-level value is the
# same unbounded work as one inside a step (the regression review, shape 4).
length="$(printf 'a%.0s' $(seq 1 100000))"
refuses "a 100 KB top-level line" "characters in a line" "name: $length
jobs:
  a:
    timeout-minutes: 30"
# On a box WITH PyYAML these are valid YAML and the reader reads them: the one-way rule lets the
# plain reader refuse them, but it must agree with PyYAML's verdict where PyYAML reads. This is
# the only block that catches a fixture that refuses for the wrong reason (invalid YAML).
if python3 -c 'import yaml' >/dev/null 2>&1; then
	# yaml_v <workflow> -> "<rc>/<first line>", default (PyYAML) path only. rehusa_yaml demands the
	# exact NOPUEDO reason: a traceback also reaches the gate as 2 ("helper failed"), and without
	# the message the two are indistinguishable — the crash would pass as a refusal.
	yaml_v() {
		local box out txt
		box="$(mktemp -d)"
		mkdir -p "$box/scripts" "$box/.github/workflows"
		cp "$GATE" "$HELPER" "$box/scripts/"
		printf '%s\n' "$1" > "$box/.github/workflows/test.yml"
		txt="$(bash "$box/scripts/check-ci-timeout-arithmetic.sh" 2>&1)"
		out=$?
		rm -rf -- "$box"
		printf '%s/%s' "$out" "$(printf '%s' "$txt" | head -1)"
	}
	rehusa_yaml() {
		local got
		got="$(yaml_v "$3")"
		case "$got" in
			2/*"$2"*) ok "PyYAML path refuses $1 (2): $2" ;;
			2/*) bad "$1" "rc=2 through another guard: $got" ;;
			*) bad "$1" "got ${got%%/*}, expected 2 — the PyYAML path crashed or guessed: $got" ;;
		esac
	}
	# A value PyYAML reads as a string, a float or a bool is not the integer GitHub accepts.
	# `int(techo)` raised ValueError, `sum(...)` raised TypeError, the helper exited 1 and the gate
	# said "helper failed": a crash where the contract promises NOPUEDO (the regression review).
	rehusa_yaml "a non-numeric cap" "timeout-minutes is not an integer" 'jobs:
  a:
    timeout-minutes: abc
    steps:
      - run: x
        timeout-minutes: 20'
	rehusa_yaml "a cap with a zero-width space" "timeout-minutes is not an integer" "$(printf 'jobs:\n  a:\n    timeout-minutes: 30\342\200\213\n    steps:\n      - run: x\n        timeout-minutes: 20')"
	rehusa_yaml "a fractional cap" "timeout-minutes is not an integer" 'jobs:
  a:
    timeout-minutes: 1.5
    steps:
      - run: x
        timeout-minutes: 20'
	rehusa_yaml "a boolean cap" "timeout-minutes is not an integer" 'jobs:
  a:
    timeout-minutes: true
    steps:
      - run: x
        timeout-minutes: 20'
	rehusa_yaml "a quoted cap" "timeout-minutes is not an integer" 'jobs:
  a:
    timeout-minutes: "20"
    steps:
      - run: x
        timeout-minutes: 20'
	rehusa_yaml "a quoted step guard" "timeout-minutes is not an integer" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: "20"'
	rehusa_yaml "a fractional step guard" "timeout-minutes is not an integer" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 1.5'
	# `for s in 5` raised TypeError; a string was walked character by character and the job printed
	# with zero steps. Neither is the list the reader knows.
	rehusa_yaml "a steps value that is not a list" "steps is not a list" 'jobs:
  a:
    timeout-minutes: 30
    steps: 5'
	rehusa_yaml "a steps value that is a mapping" "steps is not a list" 'jobs:
  a:
    timeout-minutes: 30
    steps: {run: x}'
	# `jobs: |` is a scalar, already refused as non-mapping; pin it on this path too.
	rehusa_yaml "a jobs value that is a block scalar" "jobs is not a mapping" 'jobs: |
  a:
    timeout-minutes: 1
    steps:
      - run: x
        timeout-minutes: 2'
	# A document or job the walk skipped is not a file it read: `- a` has no jobs mapping, and a
	# scalar job has no key whose cap could be attributed. Both were dropped silently while the
	# plain reader refuses them (the regression review).
	rehusa_yaml "a document that is not a mapping" "document is not a mapping" '- a
- b'
	rehusa_yaml "a job that is not a mapping" "job 'b' is not a mapping" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20
  b: literal'
	# A job with no lines under it parses as None; the walk refuses it as a non-mapping, and the
	# plain reader must not print CLEAN for the same file (the regression review).
	rehusa_yaml "a null job" "job 'a' is not a mapping" 'jobs:
  a:
  b:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20'
	# `safe_load` of an empty or comment-only stream is None, not a mapping.
	rehusa_yaml "an empty document" "document is not a mapping" ''
	# A quoted `jobs` key is still the jobs mapping for YAML; a sequence value is refused by the
	# walk. The plain reader must refuse the key it cannot read (the regression review).
	rehusa_yaml "a quoted jobs key with a sequence" "jobs is not a mapping" '"jobs": [a, b]'
	# A declared-null step guard is present with value None: filtering by truthiness dropped it
	# from the count. Zero is present too, and GitHub reads a positive number of minutes; a
	# `guarda < 0` mutant would stay green on both (the regression review).
	rehusa_yaml "a declared-null step guard" "a step timeout-minutes is not an integer" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes:'
	rehusa_yaml "a zero step guard" "a step timeout-minutes is not a positive integer" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 0'
	# A long value is cut before `repr`: the refusal reports its length without rendering it.
	length="$(printf 'a%.0s' $(seq 1 200))"
	rehusa_yaml "a long string cap" "(200 chars)" "jobs:
  a:
    timeout-minutes: $length
    steps:
      - run: x
        timeout-minutes: 20"
	# A declared null cap is present, and a present value this reader cannot attribute is not a
	# job to skip: `.get()` returned None and the whole job disappeared (the regression review).
	rehusa_yaml "a declared-null cap" "timeout-minutes is not an integer" 'jobs:
  a:
    timeout-minutes:
    steps:
      - run: x
        timeout-minutes: 20'
	# GitHub reads a positive number of minutes. A negative guard made the sum smaller and could
	# approve a job whose real guards exceed its cap (the regression review).
	rehusa_yaml "a zero cap" "timeout-minutes is not a positive integer" 'jobs:
  a:
    timeout-minutes: 0
    steps:
      - run: x
        timeout-minutes: 20'
	rehusa_yaml "a negative cap" "timeout-minutes is not a positive integer" 'jobs:
  a:
    timeout-minutes: -20
    steps:
      - run: x
        timeout-minutes: 20'
	rehusa_yaml "a negative step guard" "a step timeout-minutes is not a positive integer" 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: -20'
	# A scalar step carries no guard, so filtering it out of the count does not change the
	# verdict, but it printed a different row than the plain reader. Both count list items now
	# (the regression review).
	box="$(mktemp -d)"
	mkdir -p "$box/scripts" "$box/.github/workflows"
	cp "$GATE" "$HELPER" "$box/scripts/"
	printf '%s\n' 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - x
      - name: x
        timeout-minutes: 20' > "$box/.github/workflows/test.yml"
	yaml_rows="$(python3 "$HELPER" "$box/.github/workflows")"
	plain_rows="$(OLIVARES_CI_TIMEOUTS_NO_YAML=1 python3 "$HELPER" "$box/.github/workflows")"
	rm -rf -- "$box"
	case "$yaml_rows" in
		"$plain_rows") case "$yaml_rows" in
			*$'\t2\t1') ok "PyYAML counts a scalar step like the plain reader: row parity (2 steps, 1 guarded)" ;;
			*) bad "scalar step row parity" "unexpected rows: $yaml_rows" ;;
		esac ;;
		*) bad "scalar step row parity" "PyYAML rows differ: $yaml_rows / $plain_rows" ;;
	esac
	# A bare `-` is a null step. PyYAML counts it as an item; the plain reader did not, so the
	# same file printed `2 1` and `1 1`. Both list styles are read, so both are pinned
	# (the regression review).
	for null_steps in '      -
      - name: x
        timeout-minutes: 20' '    -
    - name: x
      timeout-minutes: 20'; do
		box="$(mktemp -d)"
		mkdir -p "$box/scripts" "$box/.github/workflows"
		cp "$GATE" "$HELPER" "$box/scripts/"
		printf 'jobs:
  a:
    timeout-minutes: 30
    steps:
%s\n' "$null_steps" > "$box/.github/workflows/test.yml"
		yaml_rows="$(python3 "$HELPER" "$box/.github/workflows")"
		plain_rows="$(OLIVARES_CI_TIMEOUTS_NO_YAML=1 python3 "$HELPER" "$box/.github/workflows")"
		rm -rf -- "$box"
		case "$yaml_rows" in
			"$plain_rows") case "$yaml_rows" in
				*$'\t2\t1') ok "PyYAML counts a bare-dash step like the plain reader: row parity (2 steps, 1 guarded)" ;;
				*) bad "bare-dash step row parity" "unexpected rows: $yaml_rows" ;;
			esac ;;
			*) bad "bare-dash step row parity" "PyYAML rows differ: $yaml_rows / $plain_rows" ;;
		esac
	done
	rc="$(run_fixture 'on: push
jobs:
  a:
    timeout-minutes: 10
    runs-on: x
    env: { # }
      A: 1,
    timeout-minutes: 1000
    }
    steps:
      - run: x
        timeout-minutes: 50')"
	[ "$rc" = "1" ] && ok "PyYAML reads the hidden-brace mapping: cap 10 below sum 50 (1)" \
		|| bad "PyYAML parity: hidden brace" "rc=$rc, expected 1"
	rc="$(run_fixture 'jobs:
  j:
    timeout-minutes: 30
    x: [a,
      b]
    steps:
      - name: x
        timeout-minutes: 20')"
	[ "$rc" = "0" ] && ok "PyYAML reads a multi-line flow collection: cap 30 above sum 20 (0)" \
		|| bad "PyYAML parity: flow collection" "rc=$rc, expected 0"
	rc="$(run_fixture ' jobs:
  a:
    timeout-minutes: 10
    steps:
      - run: x
        timeout-minutes: 50')"
	[ "$rc" = "1" ] && ok "PyYAML reads jobs: indented by one space: cap 10 below sum 50 (1)" \
		|| bad "PyYAML parity: column-1 jobs" "rc=$rc, expected 1"
	rc="$(run_fixture 'jobs:
  a:
    timeout-minutes: 30
    steps:
      - |
        timeout-minutes: 1000
      - name: x
        timeout-minutes: 20')"
	[ "$rc" = "0" ] && ok "PyYAML reads the keyless body as text: cap 30 above sum 20 (0)" \
		|| bad "PyYAML parity: keyless body" "rc=$rc, expected 0"
	rc="$(run_fixture "jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: a$(printf '%0100000d' 0)
        timeout-minutes: 20")"
	[ "$rc" = "0" ] && ok "PyYAML reads a 100000-character scalar: cap 30 above sum 20 (0)" \
		|| bad "PyYAML parity: long line" "rc=$rc, expected 0"
	# The real tree both ways: the same rows, byte for byte. The gate case above only checks rc 0,
	# so a row silently lost would stay green; this is the case that notices (the regression review).
	# A `jobs:` that PyYAML reads as a sequence or a scalar is not the mapping the helper walks:
	# `.items()` raised AttributeError, the helper exited 1, and the gate reported a helper crash
	# instead of the documented NOPUEDO (the regression review).
	box="$(mktemp -d)"
	mkdir -p "$box/scripts" "$box/.github/workflows"
	cp "$GATE" "$HELPER" "$box/scripts/"
	printf '%s\n' 'jobs: [a]' > "$box/.github/workflows/test.yml"
	output="$(bash "$box/scripts/check-ci-timeout-arithmetic.sh" 2>&1)"
	rc=$?
	rm -rf -- "$box"
	case "$rc/$output" in
		2/*"jobs is not a mapping"*) ok "PyYAML refuses a jobs: sequence with a NOPUEDO, not a crash (2)" ;;
		2/*) bad "PyYAML non-mapping jobs" "rc=2 through another guard: ${output:0:200}" ;;
		*) bad "PyYAML non-mapping jobs" "got rc=$rc, expected 2: ${output:0:200}" ;;
	esac
	yaml_tree="$(python3 "$HELPER" "$ROOT/.github/workflows")"
	plain_tree="$(OLIVARES_CI_TIMEOUTS_NO_YAML=1 python3 "$HELPER" "$ROOT/.github/workflows")"
	# Two empty outputs compare equal too: require the comparison to hold real rows (the regression
	# review).
	case "$yaml_tree" in
		JOB*) [ "$yaml_tree" = "$plain_tree" ] \
			&& ok "PyYAML and the plain reader print the same rows on the real tree" \
			|| bad "real-tree parity" "the two readers disagree on the real workflows" ;;
		*) bad "real-tree parity" "the PyYAML path printed no JOB rows; the comparison would be vacuous" ;;
	esac
else
	skips=$((skips + 1))
	printf '  skip  the PyYAML parity fixtures: UNMEASURABLE on this machine, no PyYAML for comparison\n'
fi

# A line longer than the reader has ever needed is refused before any pattern runs: the anchor
# pattern backtracks, and `,!` fifty thousand times held a pre-push hook for 48 s. Lines inside a
# block scalar body are script text and are not read, so a long one there is fine.
MAXL="$(sed -n 's/^MAX_LINEA = \([0-9]*\).*/\1/p' "$HELPER")"
case "$MAXL" in
	''|*[!0-9]*) bad "line length cap" "no MAX_LINEA = <number> in ci-timeouts.py" ;;
	*)
		# long_fn <length> [block] -> a job whose step has one line of exactly <length> characters: the
		# `run:` line itself, made of the `,!` that backtracks, or with `block` the body of `run: |`
		long_fn() {
			python3 -c 'import sys
n = int(sys.argv[1])
cab = "jobs:\n  a:\n    timeout-minutes: 30\n    steps:\n"
if sys.argv[2:] == ["block"]:
    print(cab + "      - run: |\n          " + "a" * (n - 10) + "\n        timeout-minutes: 20")
else:
    cl = "      - run: a"
    print(cab + cl + (",!" * n)[: n - len(cl)] + "\n        timeout-minutes: 20")' "$@"
		}
		refuses "a line of $((MAXL + 1)) characters" "characters in a line" "$(long_fn $((MAXL + 1)))"
		# The cap must run BEFORE the patterns: with the cap moved after RE_ANCLA, the same
		# fixture still refuses with the same reason but takes about a minute.
		SECONDS=0
		refuses "a line of 100000 characters" "characters in a line" "$(long_fn 100000)"
		[ "$SECONDS" -lt 10 ] && ok "the 100000-character line is refused in $SECONDS s, under 10" \
			|| bad "long-line refusal time" "took $SECONDS s"
		# The cap runs before the quote and flow checks: a long line that also opens one still
		# reports the cap, the reason that costs no scan of the line.
		padding="$(printf '%05000d' 0)"
		refuses "a line over the cap that also opens a quote" "characters in a line" "jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20
    env: x: \"$padding"
		refuses "a line over the cap that also opens a flow collection" "characters in a line" "jobs:
  a:
    timeout-minutes: 30
    steps:
      - run: x
        timeout-minutes: 20
    env: x: [$padding"
		SECONDS=0
		got="$(plain_v "$(long_fn "$MAXL")")"
		case "$got" in
			0/*"1 of 1 job(s)"*) [ "$SECONDS" -lt 10 ] && ok "a line of exactly $MAXL characters is read (0), in $SECONDS s" \
				|| bad "line at the cap" "took $SECONDS s" ;;
			*) bad "line at the cap" "got ${got:0:200}, expected 0/..." ;;
		esac
		got="$(plain_v "$(long_fn $((MAXL * 10)) block)")"
		case "$got" in
			0/*"1 of 1 job(s)"*) ok "a line of $((MAXL * 10)) characters inside a block scalar body is still read (0)" ;;
			*) bad "long line in a block scalar body" "got ${got:0:200}, expected 0/..." ;;
		esac ;;
esac

# --- THE VERDICT LOGIC, tested by PAIRS and not by behavior --------------------------------------
# ⛔ THIS CASE EXISTS BECAUSE THIS BATTERY CANNOT TEST ITSELF ON A BOX WITHOUT PyYAML.
# There `with` and `without` are THE SAME reader, so `with != without` is unreachable and the whole comparison
# of `run_fixture` goes unexercised — a verifier built from the same assumption as
# the code verifies what the code BELIEVES. The person merging found it by reproducing the opposite
# box, and that is why the property is tested here with SIMULATED pairs, which do not depend on whether the
# library is there or not.
#
# The property goes in ONE DIRECTION: the fallback reading may REFUSE where PyYAML reads, but it can
# NEVER be less strict. Refusing too much is recoverable; absolving a finding is not.
_verdict() {
	if [ "$1" = "$2" ]; then printf '%s' "$1"
	elif [ "$2" = "2" ]; then printf '%s' "$1"
	else printf 'MISMATCH:%s/%s' "$1" "$2"; fi
}
_pair() {
	local got; got="$(_verdict "$1" "$2")"
	[ "$got" = "$3" ] || bad "verdict logic" "with=$1 without=$2 -> $got, expected $3"
}
_before=$failures
_pair 0 0 0             ; _pair 1 1 1             ; _pair 2 2 2
_pair 0 2 0             ; _pair 1 2 1
_pair 1 0 MISMATCH:1/0  ; _pair 0 1 MISMATCH:0/1
_pair 2 0 MISMATCH:2/0  ; _pair 2 1 MISMATCH:2/1
if [ "$failures" -eq "$_before" ]; then
	ok "verdict logic is ONE-WAY: the plain reader may refuse, never approve (9 pairs)"
fi

if [ "$failures" -eq 0 ]; then
	echo "test-ci-timeout-arithmetic: 0 CLEAN — $oks cases, $skips unmeasurable on this machine"
	exit 0
fi
echo "test-ci-timeout-arithmetic: 1 — $failures failed case(s)"
exit 1
