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
# The pages start their server on ports 8443 and 8444. The check runs them in a private network
# (scripts/with-loopback-netns.py), where both are free whatever else runs on this machine, another
# check included: the blocks that run use only the loopback address. Where the system gives no
# private network, the helper says so and both ports must be free.
#
# With OLIVARES_DOCS_CLEAN_SYSTEMS=1 (the nightly drill) it also runs the install guide's key check, as printed, in a
# clean container of each host system packaging/supported-systems.json lists, before any repository is configured
# (check-docs-commands.py --clean-systems).
#
# Usage:  scripts/quickstart-smoke.sh            (OLIVARES_BIN names an existing binary)
# Requires: go (to build if ./bin/olivares is absent), bash, curl, python3; docker and the network for the clean systems.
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
pages=0
python3 -I "$ROOT/scripts/with-loopback-netns.py" -- \
  python3 -I "$ROOT/scripts/check-docs-commands.py" --bin "$BIN" || pages=$?
clean=0
if [ "${OLIVARES_DOCS_CLEAN_SYSTEMS:-0}" = 1 ]; then # needs docker and the machine's own network
  python3 -I "$ROOT/scripts/check-docs-commands.py" --clean-systems || clean=$?
fi
# A failed block wins over one that could not be looked at, which wins over a pass.
if [ "$pages" -eq 1 ] || [ "$clean" -eq 1 ]; then exit 1; fi
if [ "$pages" -ne 0 ] || [ "$clean" -ne 0 ]; then exit 2; fi
exit 0
