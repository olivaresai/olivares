#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# test-ci-env-reach-gate.sh — the mutation matrix of check-ci-env-reach.
#
# ⛔ WHY, and it is the house rule written in lint:ci-ports: «a gate that has only been seen passing
# has never been seen working». This gate in particular needs it more than others, because it has just been
# PORTED from python to Go (2026-08-19) and a port is judged by what it still catches, not by compiling.
#
# Each case sets up a complete toy tree (sources + workflow) and demands an EXACT rc. The happy
# case is included on purpose: without it, a gate that always returned 1 would pass the whole matrix.
set -uo pipefail
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"

if ! cd "$ROOT/cmd/olivares" 2>/dev/null; then
	echo "test-ci-env-reach: COULD NOT LOOK: missing $ROOT/cmd/olivares" >&2
	exit 2
fi

# The binary CANNOT live in /tmp: in these containers it is mounted noexec (execve gives 126).
WORK="${TMPDIR:-$ROOT/.tmp}/cienvreach-matrix.$$"
mkdir -p "$WORK" || { echo "test-ci-env-reach: COULD NOT LOOK: cannot create $WORK" >&2; exit 2; }
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT HUP INT TERM

if ! go build -o "$WORK/checkcienvreach" ./tools/checkcienvreach; then
	echo "test-ci-env-reach: COULD NOT LOOK: tool does not compile" >&2
	exit 2
fi
BIN="$WORK/checkcienvreach"

failures=0
cases=0

# fixture <dir> <sources-yes|no> <workflow-body>
fixture() {
	local d="$1" sources="$2" wf="$3"
	mkdir -p "$d/.github/workflows" "$d/cloud/control-plane"
	if [ "$sources" = yes ]; then
		{
			printf 'package cp\n\nimport "os"\n\n'
			printf 'func a() string { return os.Getenv("CLOUD_CP_INTEGRATION") }\n'
			printf 'func b() string { return os.Getenv("CLOUD_CP_REQUIRE_INTEGRATION") }\n'
			printf 'func c() string { return os.Getenv("CLOUD_CP_TEST_DSN") }\n'
			printf 'func d() string { return os.Getenv("CLOUD_CP_INTEGRATION_CHILD") }\n'
		} > "$d/cloud/control-plane/env.go"
	fi
	printf '%s\n' "$wf" > "$d/.github/workflows/mainline-ci.yml"
}

run_case() { # run_case <name> <expected> <dir>
	local label="$1" expected="$2" dir="$3" rc
	cases=$((cases + 1))
	CI_ENV_REACH_ROOT="$dir" "$BIN" >"$WORK/out" 2>&1
	rc=$?
	if [ "$rc" = "$expected" ]; then
		printf 'ok    %-46s rc=%s\n' "$label" "$rc"
	else
		printf 'FAIL  %-46s rc=%s (expected %s)\n' "$label" "$rc" "$expected"
		sed 's/^/        /' "$WORK/out"
		failures=$((failures + 1))
	fi
}

WF_GOOD='name: ci
jobs:
  control-plane:
    runs-on: ubuntu-latest
    env:
      CLOUD_CP_INTEGRATION: "1"
      CLOUD_CP_REQUIRE_INTEGRATION: "1"
    steps:
      - run: task test:cloud
  race-rest:
    runs-on: ubuntu-latest
    steps:
      - run: task test:cloud
  web:
    runs-on: ubuntu-latest
    steps:
      - run: echo web'

# THE REAL DEFECT OF 2026-08-18: the variables are set by a job that does NOT run the suite.
WF_SEPARATE='name: ci
jobs:
  control-plane:
    runs-on: ubuntu-latest
    env:
      CLOUD_CP_INTEGRATION: "1"
      CLOUD_CP_REQUIRE_INTEGRATION: "1"
    steps:
      - run: echo only compiles
  race-rest:
    runs-on: ubuntu-latest
    steps:
      - run: task test:cloud
  web:
    runs-on: ubuntu-latest
    steps:
      - run: echo web'

# Only ONE of the two that turn it on: half a dose does NOT turn the suite on.
WF_HALF='name: ci
jobs:
  control-plane:
    runs-on: ubuntu-latest
    env:
      CLOUD_CP_INTEGRATION: "1"
    steps:
      - run: task test:cloud
  race-rest:
    runs-on: ubuntu-latest
    steps:
      - run: echo nothing
  web:
    runs-on: ubuntu-latest
    steps:
      - run: echo web'

WF_NO_SUITE='name: ci
jobs:
  a:
    steps:
      - run: echo a
  b:
    steps:
      - run: echo b
  c:
    steps:
      - run: echo c'

WF_FEW='name: ci
jobs:
  a:
    steps:
      - run: task test:cloud'

fixture "$WORK/f-ok"        yes "$WF_GOOD";     run_case "happy path"                            0 "$WORK/f-ok"
fixture "$WORK/f-sep"       yes "$WF_SEPARATE";  run_case "set by a job that does NOT run the suite"          1 "$WORK/f-sep"
fixture "$WORK/f-half"     yes "$WF_HALF";     run_case "only one of the two enabling variables"       1 "$WORK/f-half"
fixture "$WORK/f-nosuite"  yes "$WF_NO_SUITE"; run_case "no job runs test:cloud"                2 "$WORK/f-nosuite"
fixture "$WORK/f-few"     yes "$WF_FEW";     run_case "fewer than 3 jobs"                         2 "$WORK/f-few"
fixture "$WORK/f-nosource" no "$WF_GOOD";     run_case "no sources: census below the minimum"        2 "$WORK/f-nosource"

fixture "$WORK/f-broken"      yes "$WF_GOOD"
printf 'jobs:\n  a: [b\n   c\n' > "$WORK/f-broken/.github/workflows/mainline-ci.yml"
run_case "workflow does not parse" 2 "$WORK/f-broken"

mkdir -p "$WORK/f-empty"
run_case "no workflow to inspect" 2 "$WORK/f-empty"

echo
if [ "$failures" -ne 0 ]; then
	echo "test-ci-env-reach: $failures of $cases cases FAIL" >&2
	exit 1
fi
echo "test-ci-env-reach: $cases/$cases — gate is red for each defect and green for the happy path"
