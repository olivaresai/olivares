#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# json-parity.sh BASE — `-o json` of this tree's binary is byte-identical to BASE's.
#
# cmd/olivares/cmd_json_parity_test.go (TestJSONOutputIsUnchangedAgainstABaseBinary) runs eight commands that need no
# engine, database or network through two built binaries and compares their `-o json`; without both binaries it
# skips. This builds them: the candidate from this tree, the base from `git archive BASE` in a scratch directory, and
# runs the test with OLIVARES_JSON_PARITY_BASE and OLIVARES_JSON_PARITY_NEW set, so it runs instead of skipping.
# The battery calls it on main's push with the previous main as BASE.
# Exit: the test's status; 2 when BASE is not a commit of this repository.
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
OLIVARES_JSON_PARITY_BASE="$scratch/olivares-base" OLIVARES_JSON_PARITY_NEW="$scratch/olivares-new" \
  go test -count=1 -run '^TestJSONOutputIsUnchangedAgainstABaseBinary$' -v ./cmd/olivares
