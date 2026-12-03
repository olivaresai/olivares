#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Step 1 of the TEST purchase journey (the license lifecycle «Done when» run): buy Olivares AI Engineer monthly as a buyer does,
# from the buy link the website's /engineer page shows, through Dodo's TEST checkout with Dodo's TEST card.
# Runs where a headless Chromium may run (the lab runner), never on an agents' host. TEST mode only: it refuses
# any link but https://test.checkout.dodopayments.com/buy/pdt_..., before any browser starts.
#
#   JOURNEY_BUYER_EMAIL=<fresh TEST buyer address> JOURNEY_SITE=<sandbox>/engineer bash scripts/purchase-journey/buy-test.sh
#
# Inputs (environment only; none is a secret):
#   JOURNEY_BUYER_EMAIL  the buyer's address; the license email goes there
#   JOURNEY_SITE         the website sandbox's /engineer page (required: the page whose buy link is tested)
#   JOURNEY_OUT          output directory (default ./out-buy); replaced on each run
#   OLIVARES_PLAYWRIGHT  a @playwright/test package directory; else the one web/ installs
#                        (once on the runner: npm --prefix web ci && npm --prefix web exec -- playwright install chromium)
# Output: screenshots, page texts and the outcome JSON under JOURNEY_OUT, and on stdout:
#   JOURNEY STEP1a PASS|FAIL the page answers 200 and shows the monthly TEST buy link
#   JOURNEY STEP1b PASS|FAIL the buy link answers 307 into a TEST checkout session
#   JOURNEY STEP1c PASS|FAIL the TEST checkout reports success (outcome success-text or redirected)
#   JOURNEY STEP1 PASS|FAIL
# The buyer's address is printed masked. Exit 0 = STEP1 PASS, 1 = FAIL, 2 = bad input.
set -uo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
SITE=${JOURNEY_SITE:-}
O=${JOURNEY_OUT:-$PWD/out-buy}
say() { echo "JOURNEY $*"; }
[ -n "${JOURNEY_BUYER_EMAIL:-}" ] || { say "STEP1 FAIL JOURNEY_BUYER_EMAIL is not set"; exit 2; }
[ -n "$SITE" ] || { say "STEP1 FAIL JOURNEY_SITE is not set"; exit 2; }
case "$JOURNEY_BUYER_EMAIL" in *@*.*) ;; *) say "STEP1 FAIL JOURNEY_BUYER_EMAIL is not an address"; exit 2 ;; esac
MASKED="${JOURNEY_BUYER_EMAIL:0:1}…@${JOURNEY_BUYER_EMAIL#*@}"
rm -rf "$O"; mkdir -p "$O"
say "start $(date -u +%FT%TZ) buyer=$MASKED site=$SITE"

# 1a: the monthly Engineer buy button of the page:
# <a ... data-engineer-buy aria-describedby="engineer-card-monthly-price ...">. Only a TEST link is taken.
code=$(curl -s -m 30 -o "$O/engineer.html" -w '%{http_code}' "$SITE")
LINK=$(python3 -I - "$O/engineer.html" <<'PY'
import re, sys
s = open(sys.argv[1], encoding="utf-8", errors="replace").read()
for a in re.findall(r"<a\s[^>]*>", s):
    if "data-engineer-buy" in a and "engineer-card-monthly-price" in a:
        m = re.search(r'href="([^"]*)"', a)
        print(m.group(1) if m else "")
        break
PY
)
TEST_LINK=$(printf '%s' "$LINK" | grep -E '^https://test\.checkout\.dodopayments\.com/buy/pdt_[A-Za-z0-9]+$' || :)
# A file:// page (the tests use one) has no HTTP status: curl reports 000 for it.
if { [ "$code" = 200 ] || [ "${SITE#file://}" != "$SITE" ]; } && [ -n "$TEST_LINK" ]; then s1a=PASS; else s1a=FAIL; fi
say "STEP1a $s1a $SITE -> $code; monthly buy link: ${LINK:-none}${LINK:+$([ -z "$TEST_LINK" ] && echo ' (not a TEST checkout link: refused)')}"
if [ $s1a = FAIL ]; then say "STEP1b FAIL not attempted"; say "STEP1c FAIL not attempted"; say "STEP1 FAIL (1a=FAIL)"; exit 1; fi

# 1b: the link opens a TEST checkout session (one GET, the redirect not followed).
read -r c2 loc < <(curl -s -m 30 -o /dev/null -w '%{http_code} %{redirect_url}\n' "$TEST_LINK")
case "$c2 $loc" in "307 https://test.checkout.dodopayments.com/session/cks_"*) s1b=PASS ;; *) s1b=FAIL ;; esac
say "STEP1b $s1b buy link -> $c2 ${loc%%/session/*}${loc:+/session/…}"

# 1c: the purchase in the browser.
JOURNEY_BUY_LINK="$TEST_LINK" node "$HERE/buy-test.cjs" "$O/purchase" > "$O/purchase.log" 2>&1; pu=$?
grep -E "outcome|SUMMARY|click|error" "$O/purchase.log" | head -30 | sed 's/^/  | /'
s1c=FAIL; [ $pu = 0 ] && s1c=PASS
say "STEP1c $s1c TEST checkout $(grep -o 'outcome: [a-z-]*' "$O/purchase.log" | tail -1) at $(date -u +%FT%TZ)"
if [ $s1b = PASS ] && [ $s1c = PASS ]; then say "STEP1 PASS"; exit 0; fi
say "STEP1 FAIL (1a=$s1a 1b=$s1b 1c=$s1c)"; exit 1
