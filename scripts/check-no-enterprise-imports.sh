#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# No file of this tree imports the private enterprise module. Commercial implementation lives in the
# private repository and joins this tree only when a licensed build is assembled; a file here that
# imports it is commercial code in the tree the Community export publishes. The enterprise
# repository's boundary gate sees such a file only once its pin moves onto it; this check refuses it
# in the pull request that adds it. Imports are parsed (scripts/license-imports), in every Go file
# whatever its build tags, test files included; a string or a comment naming the module is no import.
#
# Exit 0 clean, 1 a file imports the module, 2 the tree could not be read.
set -euo pipefail

root="${1:-$(cd "$(dirname "$0")/.." && pwd)}"
module='github.com/olivaresai/olivares/enterprise'
scanner="$(cd "$(dirname "$0")" && pwd)/license-imports/main.go"

if ! found="$(GOWORK=off go run "$scanner" "$root")"; then
  echo "no-enterprise-imports: COULD NOT CHECK: the Go import declarations of $root could not be read" >&2
  exit 2
fi
# The private repository itself, when it is imported under ee/, is that module: no export carries the folder.
found="$(while IFS= read -r path; do
  [[ "${path#"$root"/}" == ee/* ]] || printf '%s\n' "$path"
done <<<"$found")"
if [ -n "$found" ]; then
  while IFS= read -r path; do
    printf 'LEAK  %s imports %s: commercial code belongs in the private repository\n' "${path#"$root"/}" "$module" >&2
  done <<<"$found"
  exit 1
fi
echo "no-enterprise-imports: OK: no file of this tree imports $module"
