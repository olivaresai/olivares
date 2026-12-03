#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Selftest for the private-suite guard of scripts/web-e2e-demo.sh, and for the private capture suite
# of scripts/docs-captures.sh being optional.
#
# A Community build serves the identity inventory with the public specs. Any other edition that
# serves the access graph or the identity inventory must bring the end-to-end proof of what only that
# edition holds of it, or the demo run refuses: the graph's is web/e2e/grants-reach.spec.ts
# (EDITIONS.md M6, a group's or a department's reach: Business; the rest of the map is Engineer, which the
# public demo-graph spec covers), the identity inventory's console-func-l4-business.spec.ts. The guard was dropped once for every edition and nothing failed, so this test runs the
# REAL guard text, cut out of the script, over every edition, status and suite-presence case, and
# also runs two weakened copies that the matrix must catch.
#
# The docs captures need no private suite: the Community spec captures the access map in every
# edition, so a Business build runs without one, and runs one when it is installed. This test runs
# the REAL lines that choose the capture specs over the same cases.
set -u -o pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
T="$(mktemp -d)"
dir=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf "$T"; rm -rf -- "${dir:-}"' EXIT
ok=0
fail=0
pass() { printf 'ok   %s\n' "$1"; ok=$((ok + 1)); }
bad() { printf 'FAIL %s\n' "$1"; fail=$((fail + 1)); }

# guard_of <script> <first line of the guard>: that line up to the first top-level `fi`.
guard_of() {
  awk -v start="$2" 'index($0, start) == 1 { on = 1 } on { print } on && $0 == "fi" { exit }' "$1"
}

# refuses <guard file> <edition> <graph> <identity> <spec file>...: exit status of the guard in a
# directory that holds exactly the named spec files under e2e/.
refuses() {
  local guard=$1 edition=$2 graph=$3 identity=$4 dir
  shift 4
  dir="$(mktemp -d "$T/case.XXXXXX")"
  mkdir "$dir/e2e"
  for spec in "$@"; do : >"$dir/e2e/$spec"; done
  (cd "$dir" && BUILD_EDITION=$edition GRAPH_STATUS=$graph IDENTITY_STATUS=$identity bash "$guard" >/dev/null 2>&1)
  return $?
}

CAPTURES_SPEC=docs-captures-business.spec.ts
GRAPH_SPEC=grants-reach.spec.ts
IDENTITY_SPEC=console-func-l4-business.spec.ts

# mismatches <guard file>: how many cases the guard answers differently from the rule.
# Rule: only a non-Community build that serves a capability (status 200) without that capability's
# private suite is refused; a 501 or an installed suite always passes.
mismatches() {
  local guard=$1 n=0 edition graph identity have_a have_b want got
  local specs
  for edition in community enterprise business; do
    for graph in 200 501; do
      for identity in 200 501; do
        for have_a in 0 1; do
          for have_b in 0 1; do
            specs=()
            want=0
            [ "$have_a" = 1 ] && specs+=("$GRAPH_SPEC")
            [ "$have_b" = 1 ] && specs+=("$IDENTITY_SPEC")
            if [ "$edition" != community ]; then
              [ "$graph" = 200 ] && [ "$have_a" = 0 ] && want=1
              [ "$identity" = 200 ] && [ "$have_b" = 0 ] && want=1
            fi
            refuses "$guard" "$edition" "$graph" "$identity" ${specs[@]+"${specs[@]}"}
            got=$?
            [ "$got" -ne 0 ] && got=1
            [ "$got" = "$want" ] || n=$((n + 1))
          done
        done
      done
    done
  done
  printf '%s' "$n"
}

check_script() {
  local kind=$1 script=$2 start=$3 guard n
  guard="$T/$kind.guard.sh"
  guard_of "$ROOT/scripts/$script" "$start" >"$guard"
  if [ ! -s "$guard" ] || ! grep -q 'exit 1' "$guard"; then
    bad "$script: the guard block was not found (or has no refusal): the test would pass on nothing"
    return
  fi
  pass "$script: the guard block is present"

  n="$(mismatches "$guard")"
  if [ "$n" = 0 ]; then
    pass "$script: the guard refuses exactly the non-Community builds that serve a capability without its private suite"
  else
    bad "$script: the guard disagrees with the rule in $n cases"
  fi

  sed 's/!= community/= community/' "$guard" >"$T/$kind.mut-edition.sh"
  n="$(mismatches "$T/$kind.mut-edition.sh")"
  if [ "$n" != 0 ]; then pass "$script: a guard that inverts the edition test is caught"; else bad "$script: an inverted edition test goes unnoticed"; fi

  sed 's/exit 1/true/' "$guard" >"$T/$kind.mut-exit.sh"
  n="$(mismatches "$T/$kind.mut-exit.sh")"
  if [ "$n" != 0 ]; then pass "$script: a guard that never refuses is caught"; else bad "$script: a guard that never refuses goes unnoticed"; fi
}

check_script demo web-e2e-demo.sh 'if [ "$BUILD_EDITION" != community ]; then'

# The map's Business proof is named outright: a Business build that serves the graph without grants-reach.spec.ts
# is refused, and with it (and the identity suite) it runs.
guard_of "$ROOT/scripts/web-e2e-demo.sh" 'if [ "$BUILD_EDITION" != community ]; then' >"$T/demo.m6.sh"
if refuses "$T/demo.m6.sh" business 200 200 "$IDENTITY_SPEC"; then
  bad "web-e2e-demo.sh: a Business build that serves the map without $GRAPH_SPEC is not refused"
else
  pass "web-e2e-demo.sh: a Business build that serves the map without $GRAPH_SPEC is refused"
fi
if refuses "$T/demo.m6.sh" business 200 200 "$GRAPH_SPEC" "$IDENTITY_SPEC"; then
  pass "web-e2e-demo.sh: a Business build with $GRAPH_SPEC and $IDENTITY_SPEC runs"
else
  bad "web-e2e-demo.sh: a Business build with $GRAPH_SPEC and $IDENTITY_SPEC is refused"
fi

# The docs captures: the lines from the public spec to the private suite's, as the script has them.
awk 'index($0, "SPECS=(e2e/docs-captures.spec.ts)") == 1 { on = 1 } on { print }
     on && index($0, "  SPECS+=(e2e/'"$CAPTURES_SPEC"')") == 1 { last = 1 } last && $0 == "fi" { exit }' \
  "$ROOT/scripts/docs-captures.sh" >"$T/captures.specs.sh"
if ! grep -q "SPECS+=(e2e/$CAPTURES_SPEC)" "$T/captures.specs.sh"; then
  bad "docs-captures.sh: the lines that choose the capture specs were not found: the test would pass on nothing"
else
  pass "docs-captures.sh: the lines that choose the capture specs are present"
  # specs_of <edition> <graph> <0|1 private suite installed>: the specs the run takes, or "refused".
  specs_of() {
    local dir
    dir="$(mktemp -d "$T/case.XXXXXX")"
    mkdir "$dir/e2e"
    [ "$3" = 1 ] && : >"$dir/e2e/$CAPTURES_SPEC"
    (cd "$dir" && BUILD_EDITION=$1 GRAPH_STATUS=$2 IDENTITY_STATUS=200 \
      bash -c 'source "$1" >/dev/null 2>&1 && printf "%s " "${SPECS[@]}"' _ "$T/captures.specs.sh") || printf refused
  }
  n=0
  for edition in community enterprise business; do
    for graph in 200 501; do
      for have in 0 1; do
        want="e2e/docs-captures.spec.ts "
        [ "$have" = 1 ] && want+="e2e/$CAPTURES_SPEC "
        got="$(specs_of "$edition" "$graph" "$have")"
        [ "$got" = "$want" ] || { n=$((n + 1)); printf '  %s graph %s suite %s: %s\n' "$edition" "$graph" "$have" "$got"; }
      done
    done
  done
  if [ "$n" = 0 ]; then
    pass "docs-captures.sh: every edition runs the public capture spec, with or without a private suite, and an installed one too"
  else
    bad "docs-captures.sh: the capture specs disagree with the rule in $n cases"
  fi
fi

# The suites the guards demand must be the ones the scripts really add to the Playwright run.
for pair in "web-e2e-demo.sh $GRAPH_SPEC" "web-e2e-demo.sh $IDENTITY_SPEC"; do
  set -- $pair
  if [ "$(grep -c "e2e/$2" "$ROOT/scripts/$1")" -ge 2 ]; then
    pass "$1: e2e/$2 is both required by the guard and added to the run"
  else
    bad "$1: e2e/$2 is not both required and run"
  fi
done

printf '%s ok, %s failed\n' "$ok" "$fail"
[ "$fail" = 0 ]
