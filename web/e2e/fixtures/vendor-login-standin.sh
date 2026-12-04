#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# A zero-network stand-in for Claude Code's own login, and nothing else: the vendor boundary
# of a browser journey that signs a person's own account in. scripts/web-e2e.sh starts the
# engine of a spec that asks for it (the line «e2e-engine: vendor-login-standin») with
# OLIVARES_SESSION_RUNTIME_CLAUDE_BIN pointing here, so the engine's real sign-in routes run
# this program in the account's own home, as they run the vendor's tool.
#
#   --version            the tool's version line
#   auth login           prints the vendor's sign-in link, asks for the code; the code
#                        «standin-good-code» stores a login in CLAUDE_CONFIG_DIR, any other fails
#   auth status          signed in (with the account the vendor names) once a login is stored
# It starts no model and opens no connection.
sources=all
if [ "$1" = "--setting-sources" ]; then sources="$2"; shift 2; fi
: "$sources"
case "$1 $2" in
"--version "|"-v ") echo "2.1.0 (Claude Code)"; exit 0;;
"auth login")
  echo "Opening browser to sign in..."
  echo "If the browser didn't open, visit: https://claude.com/cai/oauth/authorize?code=true&state=e2e-standin"
  printf "Paste code here if prompted > "
  read -r code
  if [ "$code" = "standin-good-code" ]; then
    mkdir -p "$CLAUDE_CONFIG_DIR"
    echo '{"standin":"login"}' > "$CLAUDE_CONFIG_DIR/.credentials.json"
    echo "Login successful"
    exit 0
  fi
  echo "Invalid code"; exit 1;;
"auth status")
  if [ -f "$CLAUDE_CONFIG_DIR/.credentials.json" ]; then
    echo '{"loggedIn":true,"authMethod":"claude.ai","email":"avery@vendor.invalid"}'; exit 0
  fi
  echo '{"loggedIn":false,"authMethod":"none"}'; exit 1;;
esac
exit 2
