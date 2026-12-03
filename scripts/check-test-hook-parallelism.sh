#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-test-hook-parallelism.sh — wrapper for the gate. The rule lives in scripts/hookpar (go/ast).
#
# ⛔ WHY, AND IT IS NOT HYGIENE: a test that assigns a PACKAGE VARIABLE inside a parallel scope
# does not control who fires it. If another test of the same package runs at the same time and reaches
# that point, it writes to the first one's variable, and its assertion then judges the spend, the commit
# or the clock OF ANOTHER TEST. Someone else's number looks exactly like your own.
#
# ⛔ WHY THIS IS NO LONGER AWK, and it was decided by measuring, not by taste.
#
# The previous implementation rebuilt Go's lexical grammar by hand. It received THREE correct fixes
# in a row —line comment, /* */ block, multiline raw string— and each one closed its case without
# closing the CLASS, because all three were the same mistake: reimplementing a parser. And two
# structural approximations remained:
#
#   PARALLEL SCOPE by INDENTATION. It kept the minimum indentation at which it had seen a
#   `t.Parallel()` and flagged assignments at an indentation >=. **False negative MEASURED on 2026-08-25**:
#
#       if testing.Short() {
#           t.Parallel()          <- indent 2
#       }
#       observedHook = "x"        <- indent 1  =>  indent < indent_par  =>  did NOT flag it
#
#   The test IS parallel from that call on. Old rc=0, new rc=1. It is pinned as a
#   regression case in scripts/hookpar/main_test.go.
#
#   PACKAGE VARIABLE by SUBTRACTION. It collected those declared with `:=` in the function and subtracted, which
#   confuses a local of an inner block, a parameter and a named return. Now membership
#   comes from the package's real declarations and `=` versus `:=` is a TOKEN.
#
# Measured the same day over the whole tree: the two gates agree (300 packages, 1873 test
# files, 0 findings) and the new one takes **4 s against 23 s**.
#
# Three answers: 0 clean · 1 finding · 2 COULD NOT CHECK. A tree without Go passes and that is correct;
# what it CANNOT do is pass without having been able to read it.
set -euo pipefail

cannot() { echo "check-test-hook-parallelism: ⛔ COULD NOT CHECK: $*" >&2; exit 2; }

# ⛔ THE SUBJECT AND THE TOOL ARE TWO DIFFERENT ROOTS, and confusing them was a real defect of
# the first version of this wrapper: `OLIVARES_ROOT` is what the BATTERY points at a tree of
# fixtures, so looking there for the analyzer made it «could not check» in every case. The source
# is ALWAYS resolved from the location of this script; the subject, from `OLIVARES_ROOT`.
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)" || cannot "cannot resolve the script location"
# The subject is accepted in THREE forms, and the order matters: positional argument (it is how
# scripts/test-test-hook-parallelism.sh calls it, and omitting it made its twenty cases measure the real repo
# instead of the fixture — twenty greens that proved nothing), then OLIVARES_ROOT, then myself.
SUBJECT_ROOT="${1:-${OLIVARES_ROOT:-$HERE}}"
[ -d "$SUBJECT_ROOT" ] || cannot "missing input tree $SUBJECT_ROOT"

command -v go >/dev/null || cannot "no Go toolchain available for the analyzer"
SRC_DIR="$HERE/scripts/hookpar"
[ -r "$SRC_DIR/go.mod" ] && [ -r "$SRC_DIR/main.go" ] || cannot "missing analyzer under scripts/hookpar"

# The analyzer is built and then run: its binary goes to the shared executable directory beside the repository
# (scripts/lib/exec-tmpdir.sh), never /tmp (noexec in the development container) or a path of one host's layout.
# shellcheck source=lib/exec-tmpdir.sh
. "$HERE/scripts/lib/exec-tmpdir.sh"
_tmp_base="$(olivares_exec_tmpdir "$(dirname "$HERE")")" || cannot "no executable temporary directory outside the repository (set OLIVARES_EXEC_TMPDIR)"
_bin="$(mktemp "$_tmp_base/hookpar.XXXXXX")" || cannot "cannot reserve a path for the binary"
trap 'rm -f "$_bin"' EXIT

# GOWORK=off keeps this standard-library-only helper independent of workspace dependencies.
if ! (cd "$SRC_DIR" || exit 2; GOWORK=off go build -o "$_bin" .); then
	cannot "cannot build the analyzer"
fi

rc=0
output="$("$_bin" -raiz "$SUBJECT_ROOT" 2>&1)" || rc=$?
printf '%s\n' "$output" >&2
case "$rc" in
0)
	# The word «CLEAN» is deliberate: it is the pattern the battery looks for, and changing it
	# would have broken twenty inherited lexical-coverage cases without anything saying so.
	echo "check-test-hook-parallelism: CLEAN — no package-variable assignments in parallel scopes."
	exit 0
	;;
1 | 2) exit "$rc" ;;
*) cannot "analyzer exited $rc, outside its three defined exit codes" ;;
esac
