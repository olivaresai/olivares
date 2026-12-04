#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-ci-env-reach.sh — thin wrapper over cmd/olivares/tools/checkcienvreach.
#
# ⛔ WHY THE GATE EXISTS, and it is not theoretical. Measured on 2026-08-18 on `mainline-ci.yml`:
#
#     race-rest      RUNS `task test:cloud`  ·  sets NO CLOUD_CP_*
#     control-plane  sets CLOUD_CP_INTEGRATION and CLOUD_CP_REQUIRE_INTEGRATION  ·  does not run those tests
#
# `GITHUB_ENV` is PER JOB and does not cross. The wiring never reached the tests it was written for, and
# the backlog declared «the 21 TestIntegration* are no longer skipped» while that was false for days. Nobody
# lied: it was verified that the variable WAS there and it was deduced that the tests RAN. They are two distinct
# facts.
#
# ⭐ WHY IT IS NO LONGER PYTHON, corrected on 2026-08-19. The previous version did `import yaml`.
# **No container of this project has PyYAML, and none has `pip` or `ensurepip`.** The gate
# answered `2 · COULD NOT LOOK` in all of them and therefore **rejected ALL pushes from ALL
# lanes**, including one of a single markdown file. The 2 was the CORRECT answer —it is what
# you answer when you cannot look— and therein lay the insidious part: the contract worked and still
# the gate was useless, because it could not look ANYWHERE. A gate that nobody can run
# green protects nothing; it only teaches people to use `--no-verify`.
#
# Go is everywhere the gate runs and the YAML dependency was already paid for in
# `cmd/olivares` (`gopkg.in/yaml.v3`), which is exactly what `checkciports` does. The happy path
# goes from being checkable by NOBODY to being checkable by anyone — and the mutation matrix
# (`scripts/test-ci-env-reach-gate.sh`, 8 cases with the happy one included) checks it on every push.
#
# Output: 0 green · 1 finding · 2 COULD NOT LOOK.
set -uo pipefail
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"

# shellcheck source=lib/exec-workdir.sh
# lib/exec-workdir.sh PROVES that a candidate can create and EXECUTE: the directory is not chosen, it is
# demonstrated. In these containers /tmp is mounted noexec and execve gives 126 there.
. "$ROOT/scripts/lib/exec-workdir.sh" || {
	echo "check-ci-env-reach: COULD NOT CHECK: missing scripts/lib/exec-workdir.sh" >&2
	exit 2
}
export CI_ENV_REACH_ROOT="${CI_ENV_REACH_ROOT:-$ROOT}"

BINDIR="$(olivares_pick_exec_workdir gatebin)" || {
	echo "check-ci-env-reach: COULD NOT CHECK: cannot create the binary directory" >&2
	exit 2
}
cleanup() { rm -rf "$BINDIR"; }
trap cleanup EXIT HUP INT TERM

# The `cd` is GUARDED: without this `set -e` would cut off with the shell's raw error and rc 1, that is, a
# blindness verdict degraded to a finding — the same distinction this gate defends.
if ! cd "$ROOT/cmd/olivares" 2>/dev/null; then
	echo "check-ci-env-reach: COULD NOT CHECK: missing $ROOT/cmd/olivares, so cannot" >&2
	echo "check-ci-env-reach: build the checker." >&2
	exit 2
fi

# ⛔ `go build` and NOT `go run`: `go run` COLLAPSES the tool's exit code (it prints
# «exit status 2» and exits 1), and with it the THIRD ANSWER. Measured on 2026-08-15 and documented in
# check-ci-ports.sh.
if ! go build -o "$BINDIR/checkcienvreach" ./tools/checkcienvreach; then
	echo "check-ci-env-reach: COULD NOT CHECK: the checker does not compile" >&2
	exit 2
fi
"$BINDIR/checkcienvreach"
exit $?
