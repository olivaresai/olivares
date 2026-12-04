#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-cli-coverage.sh — a repository gate. Count documented CLI commands.
#
# Measured 2026-08-15: the public reference covered 4 of 42 commands and 7 of 311
# configuration tokens. A manual sweep found the gap; existing gates covered modules,
# but not commands, variables, views or capture freshness. This gate covers commands.
# Derive the denominator from the command tree: a separate member list silently ages,
# as happened with route censuses, canonical package maps, route allowlists and the
# version guard that missed `docs/*.md`.
# Exit: 0 coverage meets threshold · 1 below threshold · 2 could not check.
set -uo pipefail
LC_ALL=C; export LC_ALL

ROOT="${OLIVARES_CLONE:-$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd -P)}"
cd "$ROOT" 2>/dev/null || { echo "check-cli-coverage: ⛔ COULD NOT CHECK: missing $ROOT" >&2; exit 2; }

FLOOR="${OLIVARES_CLI_DOC_FLOOR:-0}"   # ratchet floor: it does not go below what has been achieved
REF="docs-site/src/content/docs/reference"

[ -d "$REF" ] || { echo "check-cli-coverage: ⛔ COULD NOT CHECK: missing $REF" >&2; exit 2; }

# ── Denominator: the commands that the binary DECLARES, not a hand-written list ──────
# Cobra declares each command with `Use:` inside a `&cobra.Command{...}`. The first
# word is taken, which is the verb.
CMDS="$(git grep -ho 'Use:[[:space:]]*"[a-z][a-z0-9-]*' -- 'cmd/olivares/*.go' 2>/dev/null \
        | sed 's/.*"//' | sort -u | grep -v '^$')"
N_CMD="$(printf '%s\n' "$CMDS" | grep -c . || true)"

# POSITIVE CONTROL: if the command tree comes out empty, the probe measures nothing and NOTHING is approved.
if [ "${N_CMD:-0}" -lt 5 ]; then
    echo "check-cli-coverage: ⛔ COULD NOT CHECK: the command tree yielded ${N_CMD:-0} entries." >&2
    echo "                    An empty denominator would make any numerator look like full coverage." >&2
    exit 2
fi

# ── Numerator: which ones appear in the public reference ─────────────────────────────
DOC=0; MISSING_INPUTS=""
while IFS= read -r c; do
    [ -z "$c" ] && continue
    # ⛔ THE PATTERN ADMITS THE SUBCOMMAND'S PATH. Requiring `olivares <cmd>` adjacent loses everything that is
    # documented as `olivares sources export` or `olivares kb label`: the command IS documented and the
    # gate counted it as absent. Measured on 2026-08-18: 8 with the adjacent pattern, 12 admitting the path
    # — it undervalued by four (backup, export, label, verify).
    #
    # An instrument that UNDERVALUES coverage is not «conservative»: it means documenting a subcommand
    # does not move the number, and what does not move the number does not get done. The floor goes up to 12 in the same change,
    # which is what this gate asks for in its own output.
    if grep -rqE "olivares([[:space:]]+[a-z0-9-]+)*[[:space:]]+$c\b" "$REF" 2>/dev/null; then
        DOC=$((DOC+1))
    else
        MISSING_INPUTS="$MISSING_INPUTS $c"
    fi
done <<EOF
$CMDS
EOF

PCT=$(( DOC * 100 / N_CMD ))
echo "check-cli-coverage: $DOC of $N_CMD command(s) documented in the public reference ($PCT %)"

if [ -n "$MISSING_INPUTS" ]; then
    echo "check-cli-coverage: undocumented:$(printf '%s' "$MISSING_INPUTS" | tr ' ' '\n' | sort | tr '\n' ' ')"
fi

# Ratchet: the floor is what has already been achieved. It does not require reaching 100 % today — it requires NOT DROPPING, which is what
# keeps a closed gap from reopening without anyone noticing.
if [ "$DOC" -lt "$FLOOR" ]; then
    echo "check-cli-coverage: ⛔ coverage decreased: $DOC < minimum $FLOOR" >&2
    exit 1
fi
echo "check-cli-coverage: OK (minimum $FLOOR; raise OLIVARES_CLI_DOC_FLOOR as more commands are documented)"
exit 0
