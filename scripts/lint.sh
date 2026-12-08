#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# lint.sh — run golangci-lint on every module in the go.work workspace.
#
# WHY: `golangci-lint run ./...` from the workspace root does NOT lint
# sub-modules — it fails with
#   "directory prefix . does not contain modules listed in go.work ..."
# (verified: exit code 7, lints nothing). golangci-lint v2 has no built-in
# "whole workspace" mode, so we run it once per module. The single repo
# .github/linters/golangci.yml is passed explicitly via -c.
#
# Usage:
#   scripts/lint.sh          # run linters
#   scripts/lint.sh fmt      # check formatting (no writes)
#   scripts/lint.sh fmt-fix  # apply formatting
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}"

[ -f go.work ] || { echo "go.work not found at ${ROOT}" >&2; exit 1; }

mapfile -t MODULES < <(go work edit -json | sed -n 's/.*"DiskPath": "\(.*\)".*/\1/p')
[ "${#MODULES[@]}" -gt 0 ] || { echo "no modules found in go.work" >&2; exit 1; }

CFG="${ROOT}/.github/linters/golangci.yml"
mode="${1:-run}"
# Bound Go heap growth during SSA analysis of large modules (cmd/olivares
# reaches ~7-11 GiB RSS without a soft memory limit on 16 GiB hosted runners).
export GOGC="${GOGC:-50}"
export GOMEMLIMIT="${GOMEMLIMIT:-10GiB}"

# In the Community export (.github/ci/edition-paths.tsv is absent), files placed
# above Community are withheld while shared unexported seam helpers and test
# fixtures remain in cmd/olivares and modules/governance. The full tree carries
# every caller and enforces `unused` across every module; the Community
# export keeps `unused` enabled on the other seven modules and runs every other
# configured linter on cmd/olivares and modules.
community_export=false
if [ ! -f "${ROOT}/.github/ci/edition-paths.tsv" ]; then
  community_export=true
fi

rc=0
for m in "${MODULES[@]}"; do
  echo "==> ${m}"
  case "${mode}" in
    run)
      if [ "${community_export}" = true ] && { [ "${m}" = "./cmd/olivares" ] || [ "${m}" = "cmd/olivares" ] || [ "${m}" = "./modules" ] || [ "${m}" = "modules" ]; }; then
        ( cd "${m}" && golangci-lint run -c "${CFG}" --disable=unused ./... ) || rc=1
      else
        ( cd "${m}" && golangci-lint run -c "${CFG}" ./... ) || rc=1
      fi
      ;;
    fmt)     ( cd "${m}" && golangci-lint fmt -c "${CFG}" --diff ./... ) || rc=1 ;;
    fmt-fix) ( cd "${m}" && golangci-lint fmt -c "${CFG}" ./... ) || rc=1 ;;
    *)       echo "unknown mode: ${mode}" >&2; exit 2 ;;
  esac
done
exit "${rc}"
