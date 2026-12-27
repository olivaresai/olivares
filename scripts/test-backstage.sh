#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# The unit tests of the Backstage integration (connectors/backstage) that need no Backstage package: the entity
# provider, and the logic of the backend and frontend plugins. TypeScript and the Node types are the console's locked
# ones, so nothing is installed here. plugin-frontend/tests/material-table.test.cjs reads the installed Backstage packages,
# which have no lockfile in this repository, and does not run here.
#
#   test-backstage.sh [NODE_MODULES]   NODE_MODULES is web/node_modules by default
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
modules="$(realpath "${1:-web/node_modules}")"
[ -f "$modules/typescript/bin/tsc" ] && [ -d "$modules/@types/node" ] || {
  echo "test-backstage: no TypeScript in $modules: run pnpm --dir web install --frozen-lockfile" >&2
  exit 2
}
out="$(mktemp -d)"
trap 'rm -rf "$out"' EXIT
for package in . plugin-backend plugin-frontend; do
  echo "== connectors/backstage/$package"
  # The packages ask for TypeScript 5; 6 wants its own number to accept the same module resolution. The entity
  # provider names types of the Backstage packages, so its code runs here and its types are not checked.
  flags=(--ignoreDeprecations 6.0)
  [ "$package" != . ] || flags+=(--noCheck)
  node "$modules/typescript/bin/tsc" -p "connectors/backstage/$package/tsconfig.test.json" "${flags[@]}" \
    --typeRoots "$modules/@types" --outDir "$out/$package"
  mapfile -t tests < <(find "$out/$package" -path "$out/./plugin-*" -prune -o -name '*.test.js' -print | sort)
  [ "${#tests[@]}" -gt 0 ] || { echo "test-backstage: $package compiled no test" >&2; exit 1; }
  node --test "${tests[@]}"
done
