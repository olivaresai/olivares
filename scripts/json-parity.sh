#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# json-parity.sh BASE — `-o json` of this tree's binary keeps BASE's contract.
#
# cmd/olivares/cmd_json_parity_test.go (TestJSONOutputIsUnchangedAgainstABaseBinary) runs eight commands that need no
# engine, database or network through two built binaries and compares their `-o json` by its contract: nothing
# removed, renamed, retyped or answering another value fails; an added field, check or entry and a new order pass and
# are named. Without both binaries it skips. This builds them: the candidate from this tree, the base from
# `git archive BASE` in a scratch directory, and runs the test with OLIVARES_JSON_PARITY_BASE and
# OLIVARES_JSON_PARITY_NEW set, so it runs instead of skipping. The test's report (every difference, allowed or not)
# is printed and, in a GitHub job, added to its summary. The battery calls it on main's push with the previous main
# as BASE.
# Exit: the test's status, 1 when it wrote no report (it could not look: never a pass); 2 when BASE is not a commit
# of this repository.
set -euo pipefail
# This script runs git beside a temporary directory: it isolates from the ambient git environment first
# (scripts/lib/git-env.sh; lint:git-env).
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
base=${1:-}
[[ $base =~ ^[0-9a-f]{40}$ ]] && [[ $(git cat-file -t "$base" 2>/dev/null) == commit ]] ||
  { echo "usage: json-parity.sh BASE (a commit of this repository)" >&2; exit 2; }
cd "$(git rev-parse --show-toplevel)"
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
SECONDS=0
go build -o "$scratch/olivares-new" ./cmd/olivares
mkdir -p "$scratch/base"
git archive "$base" | tar -x -C "$scratch/base"
(cd "$scratch/base" && go build -o "$scratch/olivares-base" ./cmd/olivares)
echo "json-parity: built the candidate and the base ($base) in ${SECONDS}s"
report="$scratch/report.txt"
rc=0
OLIVARES_JSON_PARITY_BASE="$scratch/olivares-base" OLIVARES_JSON_PARITY_NEW="$scratch/olivares-new" \
  OLIVARES_JSON_PARITY_REPORT="$report" \
  go test -count=1 -run '^TestJSONOutputIsUnchangedAgainstABaseBinary$' -v ./cmd/olivares || rc=$?
# The test writes its report as it ends. Without one it did not compare (it skipped, or -run matched nothing, which
# go test also answers with 0): the run could not look, and that is never a pass.
looked=1
if [[ -s $report ]]; then
  said=$(cat "$report")
else
  looked=0
  said="could not look: the comparison wrote no report, so it did not run to its end (go test exit $rc)"
  ((rc != 0)) || rc=1
fi
printf 'json-parity: against %s:\n%s\n' "$base" "$said"
if [[ -n ${GITHUB_STEP_SUMMARY:-} ]]; then
  {
    printf '### -o json against the previous main (%s)\n\n' "$base"
    if ((!looked)); then echo "**Could not look** (exit $rc): not a pass."
    elif ((rc == 0)); then echo "The contract holds. What changed, as the contract allows:"
    else echo "**The contract is broken** (exit $rc). Every difference:"; fi
    echo
    sed 's/^/- /' <<< "$said"
    echo
  } >> "$GITHUB_STEP_SUMMARY"
fi
exit "$rc"
