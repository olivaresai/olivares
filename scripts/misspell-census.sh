#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Re-derives the misspell census across every module of go.work.
#
# With `--formas` it prints ALL the forms as `original → correction` with their count, without
# truncating. It exists because the summary cuts at 15 of ~120 and did NOT say the correction, and the correction
# is the half that tells a typo from a change of meaning: `cancelled`→`canceled` is
# British against the US locale, but `comando`→`commando` turns a Spanish word into a
# SOLDIER. Without the pair, the two classes are indistinguishable and a mechanical sweep over the total
# would edit Spanish prose into broken English. The output is adjudicated by hand ONCE; misspell's
# ignore list is fed FROM there, not from a vocabulary that somebody makes up.
#
# With `--clase <name>` it ALSO prints file:line:column of that class. Without that, the census
# said how many and not which ones, so the campaign was not executable: «95 identifiers» does not say
# which file to open the editor on, and the classification was already computed — only the
# key was thrown away when counting it. Classes: comment · test string · production string · identifier (the legacy Spanish names are also accepted). It replaces a table that
# was typed by hand and claimed to partition 817 occurrences while its rows summed to 1022.
# Numbers in prose age in silence; this one is re-derivable in one command, and the Go half
# EXITS NON-ZERO if the rows ever stop summing to the input.
#
#   bash scripts/misspell-census.sh
set -uo pipefail
cd "$(dirname "$0")/.."
root_dir=$(pwd)

# -- THE CENSUS MUST NEVER ANSWER ZERO BECAUSE IT COULD NOT LOOK ----------------------------
# Measured 2026-08-20: this script printed `TOTAL 0` for all twelve modules and exited 0 on a
# tree that has hundreds. golangci-lint is not on PATH in the dev container -- it lives in
# $(go env GOPATH)/bin -- so every invocation died 127, `2>/dev/null` DISCARDED the reason, and
# `| grep | wc -l` turned a dead tool into a clean count. A/B on ./core: 0 without that
# directory on PATH, 298 with it.
#
# The damage is specific to what this file is FOR. It exists because a hand-typed table claimed
# to partition 817 occurrences while its rows summed to 1022, and CLAUDE.md now points here with
# "do not copy these figures by hand: run the census". An instrument named as the authority that
# reports zero when it cannot run does not merely fail -- it certifies. A campaign planned from
# its output would have been closed as already done.
#
# So the tool is resolved explicitly and every module's exit code is judged, on this
# repository's three-answer contract: 0 clean / 1 findings / anything else CANNOT LOOK, and the
# whole run exits 2. golangci-lint returns 1 when it finds issues, which is the EXPECTED case.
GCL=${GOLANGCI_LINT:-}
if [ -z "$GCL" ]; then
	if command -v golangci-lint >/dev/null 2>&1; then
		GCL=golangci-lint
	elif [ -x "$(go env GOPATH 2>/dev/null)/bin/golangci-lint" ]; then
		GCL="$(go env GOPATH)/bin/golangci-lint"
	fi
fi
# ⛔ «--version EXITS 0» IS NOT «it is golangci-lint». The Codex `sol max` contrast of
# 2026-08-20 measured it (VERIFIED) against the previous version of this same guard, which is the one I
# wrote to close the TOTAL 0: with `GOLANGCI_LINT=/bin/true` and with `GOLANGCI_LINT=/usr/bin/git`
# the census walked the twelve modules, printed `TOTAL 0` and exited 0. `git --version` exits 0; the
# `git run ...` afterwards exits 1, which here is the EXPECTED case, so it was accepted.
#
# It is the class «an always-true proxy is not a probe»: I checked that the tool STARTS and
# read it as being the tool. Now it is required to IDENTIFY itself.
if [ -z "$GCL" ]; then
	echo "misspell-census: COULD NOT LOOK - golangci-lint is not executable." >&2
	echo "                  searched PATH and \$(go env GOPATH)/bin; set GOLANGCI_LINT=<path>." >&2
	exit 2
fi
version=$("$GCL" --version 2>&1) || {
	echo "misspell-census: COULD NOT LOOK - '$GCL' --version failed." >&2
	exit 2
}
case "$version" in
*golangci-lint*) ;;
*)
	echo "misspell-census: COULD NOT LOOK - '$GCL' does not identify itself as golangci-lint." >&2
	printf '                  --version returned: %s\n' "$(printf '%s' "$version" | head -1)" >&2
	exit 2
	;;
esac

# The shared cache returns paths from ANOTHER tree, and the spec declared that invalid... in prose.
# A precondition that only lives in the documentation is not a precondition: the script enforces it.
if [ -z "${GOLANGCI_LINT_CACHE:-}" ]; then
	GOLANGCI_LINT_CACHE=$(mktemp -d "${TMPDIR:-/tmp}/misspell-census-cache.XXXXXX") || exit 2
	export GOLANGCI_LINT_CACHE
	trap 'rm -rf -- "$GOLANGCI_LINT_CACHE"' EXIT
fi

raw_out=$(mktemp "${TMPDIR:-/tmp}/misspell-census.XXXXXX") || exit 2
# The rc of this substitution was not looked at: with `go work edit -json` failing a Python traceback came out,
# then `TOTAL 0` and rc 0 (measured). And an EMPTY list walked zero modules and summed zero,
# which is the same answer as a clean tree.
mods=$(go work edit -json 2>/dev/null | python3 -c 'import json,sys; print("\n".join(u["DiskPath"] for u in json.load(sys.stdin)["Use"]))' 2>/dev/null) || {
	echo "misspell-census: COULD NOT LOOK - could not read the modules from go.work." >&2
	exit 2
}
n_mods=$(printf '%s\n' "$mods" | grep -c .) || n_mods=0
if [ "$n_mods" -eq 0 ]; then
	echo "misspell-census: COULD NOT LOOK - go.work declares no modules." >&2
	exit 2
fi
while IFS= read -r m; do
	[ -n "$m" ] || continue
	# `cd` into a nonexistent module returned 1 — which here is the linter's EXPECTED case — so
	# the module counted 0 and the run went on. Measured: `cd: ./NO_SUCH_MODULE: No such file
	# or directory` and the run ended with 0. It is separated with an rc that cannot be confused.
	output=$( cd "$m" 2>/dev/null || exit 126
		timeout 900 "$GCL" run --default=none -E misspell \
		--max-issues-per-linter=0 --max-same-issues=0 ./... 2>&1 )
	rc=$?
	if [ "$rc" -eq 126 ]; then
		echo "misspell-census: COULD NOT LOOK ${m}: the module declared in go.work does not exist." >&2
		exit 2
	fi
	if [ "$rc" -gt 1 ]; then
		echo "misspell-census: COULD NOT LOOK ${m}: golangci-lint exited ${rc}." >&2
		printf '%s\n' "$output" | tail -3 | sed 's/^/                  /' >&2
		exit 2
	fi
	n=$( printf '%s\n' "$output" | grep -aE '\(misspell\)$' | tee -a "$raw_out" | wc -l )
	# rc 1 is «found findings», so rc 1 with ZERO parseable rows is a contradiction:
	# either the linter failed in a way that does not raise the rc, or its output stopped having the form that
	# this script reads. Both are «could not look», and without this invariant both counted 0.
	if [ "$rc" -eq 1 ] && [ "$n" -eq 0 ]; then
		echo "misspell-census: COULD NOT LOOK ${m}: rc 1 without any misspell finding." >&2
		printf '%s\n' "$output" | tail -3 | sed 's/^/                  /' >&2
		exit 2
	fi
	printf 'module  %-40s %s\n' "$m" "$n"
done <<CENSUS_MODULES
$mods
CENSUS_MODULES
printf '\n'
# ⛔ HERE THERE WAS A `go run`, AND IT CRUSHES THE EXIT CODE. Measured on this box with a one-line
# program: `os.Exit(7)` under `go run` returns **1**. The Go half uses 1 for «the rows do not
# add up» and 2 for «could not look», and `go run` made them indistinguishable: all the negatives
# of the Go half arrived here as 1, that is, as a finding instead of as blindness.
#
# Today's contrast accepted that the rc was propagated («returned 42»); I checked it with a direct
# control and it does not hold in this container. The binary is compiled and run, which is
# the only way for the code to arrive whole.
bin=$(mktemp -d "${TMPDIR:-/tmp}/misspell-census-bin.XXXXXX") || exit 2
trap 'rm -f -- "$raw_out"; rm -rf -- "$bin"' EXIT
if ! go build -o "$bin/census" "$root_dir/scripts/misspell-census.go" 2>"$bin/err"; then
	echo "misspell-census: COULD NOT LOOK - could not compile the Go component." >&2
	sed 's/^/                  /' "$bin/err" >&2
	exit 2
fi
sort -u "$raw_out" | "$bin/census" "$@"
rc_go=$?
if [ "$rc_go" -eq 126 ] || [ "$rc_go" -eq 127 ]; then
	echo "misspell-census: COULD NOT LOOK - could not run the Go component (rc ${rc_go});" >&2
	echo "                  \$TMPDIR may be mounted noexec. Set TMPDIR to an executable location." >&2
	exit 2
fi
exit "$rc_go"
