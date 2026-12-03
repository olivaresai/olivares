#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-connector-inventory-gate.sh — the battery for check-connector-inventory.sh.
#
# ⛔ DECOYS, NEVER THE LIVE TREE. The properties that must be tested are the RED ones (a connector
#    without a row, a row without a connector, the transcribed figure) and testing them by mutating `connectors/` or
#    `docs/ai-context/CONNECTORS.md` for real would leave the repository touched if the battery dies
#    halfway. The gate accepts `OLIVARES_CONNECTOR_INVENTORY` and `OLIVARES_CONNECTOR_DIR` precisely
#    so that this bench can exist.
#
# ⚠ AND THE DECOY CARRIES WHAT THE SUBJECT READS: a document without «## Truth Table» does not measure
#   coverage, it measures that the gate does not find the section. Each case builds a COMPLETE document.
#
# Exit: 0 all pass · 1 some fail · 2 the bench could not be set up.
set -uo pipefail
LC_ALL=C
export LC_ALL

REPO_ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)"
GATE="$REPO_ROOT/scripts/check-connector-inventory.sh"
[ -r "$GATE" ] || {
	echo "test-connector-inventory-gate: ⛔ COULD NOT LOOK: $GATE does not exist" >&2
	exit 2
}
BENCH="$(mktemp -d "$REPO_ROOT/.inv-XXXXXX")" || exit 2
trap 'rm -rf "$BENCH"' EXIT

pass_count=0
fail_count=0
assert_rc() {
	if [ "$3" -eq "$2" ]; then
		printf '  ok    %-56s rc=%s\n' "$1" "$3"
		pass_count=$((pass_count + 1))
	else
		printf '  FAIL  %-56s rc=%s (expected %s)\n' "$1" "$3" "$2"
		fail_count=$((fail_count + 1))
	fi
}

# build_doc <connectors-dir> <row-list> <summary-count> → writes a complete doc
build_doc() {
	dest="$1"
	count="$2"
	shift 2
	{
		printf '# Connector Inventory Truth Table (decoy)\n\n## Summary\n\n'
		printf '| Metric | Value | Evidence |\n|---|---:|---|\n'
		printf '| Connector directories | %s | decoy |\n\n' "$count"
		printf '## Truth Table\n\n| Connector | Class | Evidence | Tests | Registry |\n|---|---|---|---|---|\n'
		for c in "$@"; do printf '| `%s` | inproc | x | yes | y |\n' "$c"; done
		printf '\n## Canonical Public Phrasing\n\ntext\n'
	} >"$dest"
}

# builds a connector tree with Go code
build_dirs() {
	base="$1"
	shift
	rm -rf "$base"
	for c in "$@"; do
		mkdir -p "$base/$c"
		printf 'package %s\n' "$(printf '%s' "$c" | tr -cd 'a-z')" >"$base/$c/x.go"
	done
}

run_gate() {
	OLIVARES_CONNECTOR_INVENTORY="$1" OLIVARES_CONNECTOR_DIR="$2" bash "$GATE" >"$BENCH/out.log" 2>&1
}

# ── 1 · FLOOR: tree and table agree ⇒ clean ─────────────────────────────────────────
build_dirs "$BENCH/c" alpha beta
build_doc "$BENCH/d.md" 2 alpha beta
run_gate "$BENCH/d.md" "$BENCH/c"
assert_rc "matching table and tree are clean" 0 "$?"

# ── 2 · THE DEFECT THAT BROUGHT THE GATE: a connector with Go and no row ──────────────────────────
build_dirs "$BENCH/c" alpha beta gamma
build_doc "$BENCH/d.md" 3 alpha beta
run_gate "$BENCH/d.md" "$BENCH/c"
assert_rc "a connector with Go but NO row is a finding" 1 "$?"
if grep -q '`gamma`' "$BENCH/out.log"; then
	printf '  ok    %-56s\n' "message NAMES the missing connector"
	pass_count=$((pass_count + 1))
else
	printf '  FAIL  %-56s\n' "finding does not name the missing connector"
	fail_count=$((fail_count + 1))
fi

# ── 3 · The opposite direction: a row that names something nonexistent ─────────────────────────
build_dirs "$BENCH/c" alpha
build_doc "$BENCH/d.md" 1 alpha phantom
run_gate "$BENCH/d.md" "$BENCH/c"
assert_rc "a row without a connector is a finding" 1 "$?"

# ── 4 · A directory WITHOUT Go needs no row (the `backstage` case) ──────────────────────
# Without this, the gate would demand a row for the TypeScript plugins and turn a correct tree red —
# the quickest way for a gate to end up disabled.
build_dirs "$BENCH/c" alpha
mkdir -p "$BENCH/c/webonly" && printf '{}' >"$BENCH/c/webonly/package.json"
build_doc "$BENCH/d.md" 2 alpha
run_gate "$BENCH/d.md" "$BENCH/c"
assert_rc "a directory without Go needs no row" 0 "$?"

# ── 5 · The summary figure is re-derived, not transcribed ──────────────────────────────
build_dirs "$BENCH/c" alpha beta
build_doc "$BENCH/d.md" 7 alpha beta
run_gate "$BENCH/d.md" "$BENCH/c"
assert_rc "an incorrectly transcribed summary count is a finding" 1 "$?"

# ── 6 · THIRD ANSWER: what cannot be looked at is not green ──────────────────────────
run_gate "$BENCH/no-such.md" "$BENCH/c"
assert_rc "missing document is COULD NOT LOOK" 2 "$?"
run_gate "$BENCH/d.md" "$BENCH/no-such-dir"
assert_rc "missing connector tree is COULD NOT LOOK" 2 "$?"

# A document WITHOUT the section: the table is not guessed, it says it could not look.
printf '# no table\n\ntext\n' >"$BENCH/no-table.md"
run_gate "$BENCH/no-table.md" "$BENCH/c"
assert_rc "document without «## Truth Table» is COULD NOT LOOK" 2 "$?"

# And a table that is present but EMPTY: zero rows against everything would give one finding per connector, which is
# read as a catastrophe. It is a measurement that could not be made.
build_doc "$BENCH/empty.md" 2
run_gate "$BENCH/empty.md" "$BENCH/c"
assert_rc "table without recognizable rows is COULD NOT LOOK" 2 "$?"

# ── DEPENDENCY PRUNING, in BOTH directions ───────────────────────────────────────────
# Measured on 2026-09-01, with a push dead at 22 minutes: a worktree with the dependencies
# installed has `connectors/backstage/node_modules/.pnpm/flatted@3.4.2/node_modules/flatted/
# golang/pkg/flatted/flatted.go` — a `.go` INSIDE an npm package. Without the pruning, backstage
# «had Go», lost its exemption and the gate reddened a correct tree: the SAME commit passed or
# died depending on whether you had run `pnpm install`. Both directions, because a pruning that overshoots
# hides real Go code and that is worse than the failure it cures.
build_dirs "$BENCH/c" alpha beta
mkdir -p "$BENCH/c/ts-only/node_modules/.pnpm/flatted@3.4.2/node_modules/flatted/golang/pkg/flatted"
printf 'package flatted\n' >"$BENCH/c/ts-only/node_modules/.pnpm/flatted@3.4.2/node_modules/flatted/golang/pkg/flatted/flatted.go"
build_doc "$BENCH/d.md" 3 alpha beta
run_gate "$BENCH/d.md" "$BENCH/c"
assert_rc "a .go in node_modules does NOT make the connector a Go connector" 0 "$?"

# And the control that stops the pruning from loosening the gate: the SAME directory, with a real .go
# outside node_modules, must demand its row.
printf 'package tsonly\n' >"$BENCH/c/ts-only/real.go"
run_gate "$BENCH/d.md" "$BENCH/c"
assert_rc "a REAL .go in the same connector DOES require a row" 1 "$?"

echo "test-connector-inventory-gate: $pass_count passed, $fail_count failed"
[ "$fail_count" -eq 0 ] || exit 1
exit 0
