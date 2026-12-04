#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-mktemp-cleanup-dynamic.sh — the scripts that kept what mktemp gave them (scripts/check-mktemp-cleanup.py), run for
# real: each cheap, offline one below runs with TMPDIR set to a new empty directory, must pass, and must leave that
# directory empty. Measured 2026-11-18: each of these passes on main too but left 1 to 5 entries behind there.
# A KILL cannot be trapped: the build hosts' job wrapper removes each job's own TMPDIR for that case.
#
# Answers: 0 every script left nothing · 1 a script left something or failed · 2 could not look.
set -uo pipefail
# This script runs git beside a temporary directory: it isolates from the ambient git environment first
# (scripts/lib/git-env.sh; lint:git-env).
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
LC_ALL=C; export LC_ALL
ROOT="$(git rev-parse --show-toplevel 2>/dev/null)" || { echo "test-mktemp-cleanup-dynamic: COULD NOT LOOK: not in a Git tree" >&2; exit 2; }
cd "$ROOT" || exit 2
SCRIPTS=(
	scripts/test-module-bridge.sh
	scripts/test-prep-gate-impact.sh
	scripts/test-tier-card.sh
)
# The development tree's own tooling: the Community export withholds these, so they run where they exist, and a
# development tree that lacks one could not look (a lost script is not a pass).
missing=()
# export-closure: hub-only scripts/test-c13-02-package-view.sh — development-tree tooling the export withholds; guarded here
[ -f scripts/test-c13-02-package-view.sh ] && SCRIPTS+=(scripts/test-c13-02-package-view.sh) || missing+=(scripts/test-c13-02-package-view.sh)
# export-closure: hub-only scripts/test-c13-02-worker-map.sh — development-tree tooling the export withholds; guarded here
[ -f scripts/test-c13-02-worker-map.sh ] && SCRIPTS+=(scripts/test-c13-02-worker-map.sh) || missing+=(scripts/test-c13-02-worker-map.sh)
# export-closure: hub-only scripts/test-c13-05-catalog-diverge-prep.sh — development-tree tooling the export withholds; guarded here
[ -f scripts/test-c13-05-catalog-diverge-prep.sh ] && SCRIPTS+=(scripts/test-c13-05-catalog-diverge-prep.sh) || missing+=(scripts/test-c13-05-catalog-diverge-prep.sh)
# export-closure: hub-only scripts/test-c13-cur-map-prep.sh — development-tree tooling the export withholds; guarded here
[ -f scripts/test-c13-cur-map-prep.sh ] && SCRIPTS+=(scripts/test-c13-cur-map-prep.sh) || missing+=(scripts/test-c13-cur-map-prep.sh)
# export-closure: hub-only scripts/test-reserve-session-number.sh — development-tree tooling the export withholds; guarded here
[ -f scripts/test-reserve-session-number.sh ] && SCRIPTS+=(scripts/test-reserve-session-number.sh) || missing+=(scripts/test-reserve-session-number.sh)
if [[ ${#missing[@]} -gt 0 && "$(bash scripts/hub-leg.sh --classify)" != public ]]; then
	echo "test-mktemp-cleanup-dynamic: COULD NOT LOOK: missing in a development tree: ${missing[*]}" >&2; exit 2
fi
work="$(mktemp -d)" || { echo "test-mktemp-cleanup-dynamic: COULD NOT LOOK: no scratch" >&2; exit 2; }
trap 'rm -rf -- "$work"' EXIT
fail=0
for s in "${SCRIPTS[@]}"; do
	t="$work/$(basename "$s").tmp"; mkdir -p "$t"
	TMPDIR="$t" timeout 300 bash "$s" > "$work/out" 2>&1; rc=$?
	left="$(find "$t" -mindepth 1 -maxdepth 1 | head -3 | tr '\n' ' ')"
	if [[ $rc -ne 0 ]]; then echo "FAIL $s: exit $rc"; tail -3 "$work/out" | sed 's/^/    /'; fail=1
	elif [[ -n $left ]]; then echo "FAIL $s: left in TMPDIR: $left"; fail=1
	else echo "ok   $s: passed and left TMPDIR empty"; fi
	rm -rf -- "$t"
done
[[ ${#SCRIPTS[@]} -gt 0 ]] || { echo "test-mktemp-cleanup-dynamic: COULD NOT LOOK: no script listed" >&2; exit 2; }
exit "$fail"
