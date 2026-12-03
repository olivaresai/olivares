#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-cosign-pins.sh — thin wrapper over cmd/olivares/tools/checkcosignpins.
#
# The enforcement lives in Go because the thing being checked is YAML, and two successive
# text-scanning versions of this gate were broken by an adversarial review: the first
# credited a pin belonging to the next action and accepted `env:` in place of `with:`; the
# second still missed a YAML-ESCAPED action name that GitHub executes but a substring
# search cannot see, and credited a fake `cosign-release:` line inside a block scalar under
# the real `install-dir:` input. Decoding the document removes both classes by
# construction — YAML resolves escapes and aliases before anything is compared, and a block
# scalar is a value, not a mapping key. See the header of that program for the full
# rationale.
#
# This wrapper exists so the call sites (Taskfile `lint:cosign-pins`, `.githooks/pre-push`,
# `.github/workflows/mainline-ci.yml`) stay stable and shell-shaped like every other lint
# in this repository.
#
# COSIGN_PINS_ROOT overrides the tree under inspection; the mutation matrix
# (scripts/test-cosign-pins-gate.sh) uses it to point the gate at throwaway fixtures.
set -euo pipefail

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
export COSIGN_PINS_ROOT="${COSIGN_PINS_ROOT:-$ROOT}"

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
	echo "cosign-pins: COULD NOT CHECK: missing $ROOT/cmd/olivares, so cannot build the" >&2
	echo "cosign-pins: checker. An unread tree cannot be reported as clean." >&2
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
# ⛔ And `$HOME` IS NOT TAKEN FOR GRANTED. Measured on 2026-08-18 on build-host: this script died on
# «HOME: unbound variable» under `set -u`, BEFORE reaching its own fallback, because the runner
# runs without `$HOME`. The gate answered 2 —«could not look»— which is correct, but the
# consequence is that the gate does not run on six of the nine machines.
#
# The directory is not chosen: it is PROVEN. A candidate is valid only if it is possible to create and EXECUTE
# something there — which is the property that is needed and the one `/tmp` does not meet in this container. It is
# proven with a real executable, not by looking at the mode or the mount point: `noexec` and a missing
# bit give the same `permission denied` and here only the result matters.
# shellcheck source=lib/exec-workdir.sh
. "$ROOT/scripts/lib/exec-workdir.sh" || {
	# Without the lib the script is BLIND, and that is 2 — not the shell's raw error. The battery
	# checks it by copying this file alone to an empty tree.
	echo "check-cosign-pins: COULD NOT CHECK: missing scripts/lib/exec-workdir.sh" >&2
	exit 2
}
BINDIR="$(olivares_pick_exec_workdir gatebin)" || {
	echo "cosign-pins: COULD NOT CHECK: no candidate supports creating and executing a binary" >&2
	echo "             tried: OLIVARES_GATE_BINDIR, RUNNER_TEMP, TMPDIR, /tmp, HOME, and container scratch space" >&2
	exit 2
}

# And the Go cache is not taken for granted either, for the SAME reason and with another message: without `$HOME`,
# `go build` dies with «build cache is required, but could not be located: GOCACHE is not defined
# and neither $XDG_CACHE_HOME nor $HOME are defined» — which does not mention HOME as the cause until the
# end of the sentence. If it does not come set, it hangs off the directory we have just PROVEN.
if [ -z "${GOCACHE:-}" ] && [ -z "${HOME:-}" ] && [ -z "${XDG_CACHE_HOME:-}" ]; then
	GOCACHE="$BINDIR/gocache"
	mkdir -p "$GOCACHE" || {
		echo "cosign-pins: COULD NOT CHECK: neither GOCACHE nor HOME is set, and cannot create a cache" >&2
		exit 2
	}
	export GOCACHE
fi
cleanup() { rm -rf "$BINDIR"; }
trap cleanup EXIT HUP INT TERM

if ! go build -o "$BINDIR/checkcosignpins" ./tools/checkcosignpins; then
	echo "cosign-pins: COULD NOT CHECK: the checker does not compile" >&2
	exit 2
fi
"$BINDIR/checkcosignpins"
exit $?