#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-quickstart-smoke-boot.sh: selftest of the page-is-the-test check. It runs fixture pages
# through scripts/check-docs-commands.py and requires the verdicts a reader would expect: a good
# page passes; a failing command, a failing first command of a block, a file the earlier steps did
# not create, an undeclared placeholder, a skip without a reason and an unknown marker all fail the
# check; prompts are answered on a terminal. No engine and no network are needed.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
exec python3 -I "$ROOT/scripts/check-docs-commands.py" --selftest
