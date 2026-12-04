#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# quickstart-smoke.sh: the page is the test. It builds the binary of this tree when none
# exists and runs scripts/check-docs-commands.py, which extracts every command block of the
# first-hour pages (the Quickstart and the two tutorials) and runs exactly those characters, in
# order, on a fresh install of that binary. The old version of this script ran its own arguments
# and asserted what the access map answered, which is how it stayed green or red apart from the
# text a reader follows.
#
# Usage:  scripts/quickstart-smoke.sh            (OLIVARES_BIN names an existing binary)
# Requires: go (to build if ./bin/olivares is absent), bash, curl, python3.
# Exit: 0 every block ran as written or was skipped with a reason; 1 a block failed; 2 could not look.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# The engine binary is built one way outside a release: see scripts/lib/build-bin.sh.
. "$ROOT/scripts/lib/build-bin.sh"
BIN="${OLIVARES_BIN:-$ROOT/bin/olivares}"
if [ ! -x "$BIN" ]; then
  echo "==> building $BIN (the pages' 'task build')"
  build_olivares_bin "$BIN"
fi
exec python3 -I "$ROOT/scripts/check-docs-commands.py" --bin "$BIN"
