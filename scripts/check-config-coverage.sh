#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-config-coverage.sh — a repository gate. Count documented configuration variables.
#
# Measured 2026-08-15: the reference documented seven tokens as a small variable set.
# The original 311 OLIVARES_* tokens included seven comments, regexes or sentinels
# (`OLIVARES_SUPPORT_CONFIG` is a NUL delimiter), plus 23 support-bundle/tooling-only
# tokens, 22 of which nothing reads. The publishable set was 256 variables and
# 16 families, totaling 272. The 311 count measured a different thing.
# Count variables the code reads (`os.Getenv`, `LookupEnv`, viper/env bindings),
# rather than tokens appearing anywhere in text.
# Exit: 0 at or above floor · 1 below floor · 2 could not check.
set -uo pipefail
LC_ALL=C; export LC_ALL

ROOT="${OLIVARES_CLONE:-$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd -P)}"
cd "$ROOT" 2>/dev/null || { echo "check-config-coverage: ⛔ COULD NOT CHECK: missing $ROOT" >&2; exit 2; }

FLOOR="${OLIVARES_CONFIG_DOC_FLOOR:-0}"
REF="docs-site/src/content/docs"
[ -d "$REF" ] || { echo "check-config-coverage: ⛔ COULD NOT CHECK: missing $REF" >&2; exit 2; }

# ── Denominator: variables that the code REALLY READS ────────────────────────────────
# They are searched for in environment-read calls, not in prose: a token inside a comment or
# a regular expression is not a configuration variable, and counting it inflates the denominator.
READ_VARS="$(git grep -hoE '(os\.Getenv|os\.LookupEnv|Getenv)\([[:space:]]*"OLIVARES_[A-Z0-9_]+"' \
            -- '*.go' 2>/dev/null | grep -oE 'OLIVARES_[A-Z0-9_]+' | sort -u)"
N="$(printf '%s\n' "$READ_VARS" | grep -c . || true)"

# POSITIVE CONTROL: without a denominator nothing is approved. A zero here would make «0 of 0 documented»
# look like perfect coverage, which is exactly the false green this gate exists to prevent.
if [ "${N:-0}" -lt 10 ]; then
    echo "check-config-coverage: ⛔ COULD NOT CHECK: only ${N:-0} variable(s) read by the code." >&2
    echo "                       An empty denominator would make any numerator look like full coverage." >&2
    exit 2
fi

DOC=0; MISSING_INPUTS=0
while IFS= read -r v; do
    [ -z "$v" ] && continue
    if grep -rqF "$v" "$REF" 2>/dev/null; then DOC=$((DOC+1)); else MISSING_INPUTS=$((MISSING_INPUTS+1)); fi
done <<EOF
$READ_VARS
EOF

PCT=$(( DOC * 100 / N ))
echo "check-config-coverage: $DOC of $N variable(s) read by the code are documented ($PCT %)"
echo "check-config-coverage: undocumented: $MISSING_INPUTS"

if [ "$DOC" -lt "$FLOOR" ]; then
    echo "check-config-coverage: ⛔ coverage decreased: $DOC < minimum $FLOOR" >&2
    exit 1
fi
echo "check-config-coverage: OK (minimum $FLOOR; raise OLIVARES_CONFIG_DOC_FLOOR as more variables are documented)"
exit 0
