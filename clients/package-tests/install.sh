#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: Apache-2.0
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$root"

if [[ -f .olivares-public-export ]]; then
  python3 -I clients/package-tests/check.py "$root" "$work/consumer"
else
  failure=0
  community=${1:-"$work/community"}
  if [[ $# == 0 ]]; then
    bash scripts/export-public.sh "$community" || failure=1
  fi
  if [[ ! -f "$community/.olivares-public-export" ]]; then
    echo "Missing Community export marker in $community" >&2
    failure=1
  else
    python3 -I clients/package-tests/check.py "$community" "$work/community-consumer" || failure=1
  fi
  # A licensed source tree also installs its own SDK entry points; the Community export withholds that leg.
  if [[ -f clients/package-tests/install_whole.sh ]]; then
    bash clients/package-tests/install_whole.sh "$work" || failure=1
  fi
  exit "$failure"
fi
