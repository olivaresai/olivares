#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-ci-ports.sh — thin wrapper over cmd/olivares/tools/checkciports.
#
# The enforcement lives in Go because the thing being checked is YAML. The policy: no
# fixed HOST ports in any workflow — every jobs.<id>.services.<sid>.ports[] /
# jobs.<id>.container.ports[] entry must be a loopback ephemeral port (`127.0.0.1::5432` or `[::1]::5432`).
# Every pg_isready command must also name its user with -U <name>. The fixed mapping is how two jobs on one self-hosted
# runner host collided: "Bind for :::5432 failed: port is already allocated" killed the
# second job in "Initialize containers" (run 30541550811). A structural YAML walk, not a
# grep: e2e-operator-kind.yml carries Kubernetes `ports:` keys inside a `run: |` heredoc
# that a key scanner would flag and a decoder ignores by construction. See the header of
# the Go program for the full rationale.
#
# This wrapper exists so the call sites (Taskfile `lint:ci-ports`, `.githooks/pre-push`
# via `task lint:actions`, `.github/workflows/mainline-ci.yml`) stay stable and
# shell-shaped like every other lint in this repository.
#
# CI_PORTS_ROOT overrides the tree under inspection; the mutation matrix
# (scripts/test-ci-ports-gate.sh) uses it to point the gate at throwaway fixtures.
set -euo pipefail

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
# shellcheck source=lib/exec-workdir.sh
# lib/exec-workdir.sh already PROVES that a candidate can create and EXECUTE: the directory is not
# chosen, it is demonstrated. This used to be `mktemp -d "${VAR:-$HOME}/..."`, which under
# `set -u` DIES with «HOME: unbound variable» on runners without $HOME — six out of nine —
# before even reaching its own fallback.
. "$ROOT/scripts/lib/exec-workdir.sh" || {
	# Without the lib the script is BLIND, and that is 2 — not the shell's raw error. The battery
	# checks it by copying this file alone to an empty tree.
	echo "check-ci-ports: COULD NOT CHECK: missing scripts/lib/exec-workdir.sh" >&2
	exit 2
}
export CI_PORTS_ROOT="${CI_PORTS_ROOT:-$ROOT}"

# ⛔ THE `cd` IS GUARDED, AND IT IS NOT STYLE: WITHOUT THIS THE GUARD BELOW IS NEVER REACHED.
# The tool already knows how to refuse well —«no workflow files under … — wrong CI_PORTS_ROOT? refusing
# to report a vacuous pass», with rc 2—, but if the layout is missing, this `cd` fails FIRST and `set -e`
# cuts off with the shell's raw error: `line 29: cd: …: No such file or directory`, rc 1. A
# perfect blindness verdict, unreachable by the line in front of it.
#
# The integration lane measured it with the right decoy —copying the script into an empty tree, not a caller's `cd`,
# because the root is resolved from `$0`— and here it is reproduced in both
# directions: without the guard rc=1 with the shell's error; with it, rc=2 naming what is missing.
if ! cd "$ROOT/cmd/olivares" 2>/dev/null; then
	echo "ci-ports: COULD NOT CHECK: missing $ROOT/cmd/olivares, so cannot build the" >&2
	echo "ci-ports: checker. The tree could not be read and cannot be reported as clean." >&2
	exit 2
fi
# ⛔ `go run` COLLAPSES THE TOOL'S EXIT CODE, and with it the THIRD ANSWER.
# Measured on 2026-08-15, isolated with a program that does `os.Exit(2)`: `go run` prints
# «exit status 2» and **exits 1**. Here that matters more than elsewhere: the tool uses 2
# to say «could not look» —e.g. empty root, «no metadata found»— and the caller received
# «it is broken». A blindness verdict degraded to red sends someone to fix what does not
# exist, and it is exactly the distinction this tree has been defending all day.
#
# It is compiled and executed, which does propagate. The binary's directory CANNOT be `/tmp`: in this
# container it is mounted noexec (measured: execve gives 126 there and 7 in `$HOME`, `$HOME/.cache` and the
# repo itself). If it cannot be compiled or executed, the verdict is 2 — not a green.
BINDIR="$(olivares_pick_exec_workdir gatebin)" || {
	echo "check-ci-ports: COULD NOT CHECK: cannot create the binary directory" >&2
	exit 2
}
cleanup() { rm -rf "$BINDIR"; }
trap cleanup EXIT HUP INT TERM

if ! go build -o "$BINDIR/checkciports" ./tools/checkciports; then
	echo "check-ci-ports: COULD NOT CHECK: the checker does not compile" >&2
	exit 2
fi
"$BINDIR/checkciports"
exit $?