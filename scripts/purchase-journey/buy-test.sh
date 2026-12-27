#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Step 1 of the TEST purchase journey (the license lifecycle «Done when» run): buy Olivares AI Engineer monthly as a buyer does,
# from the buy link the website's /engineer page shows, through Stripe's TEST checkout with Stripe's TEST card.
# Runs where a headless Chromium may run (the lab runner), never on an agents' host. TEST mode only: it asks nothing of
# any link but the sandbox's, and starts no browser for a checkout that is not a TEST session (cs_test_...).
#
#   JOURNEY_BUYER_EMAIL=<fresh TEST buyer address> JOURNEY_SITE=<sandbox>/engineer \
#     JOURNEY_CONNECT_ENDPOINT=https://licenses-sandbox.test bash scripts/purchase-journey/buy-test.sh
#
# Inputs (environment only; none is a secret):
#   JOURNEY_BUYER_EMAIL       the buyer's address; the license email goes there
#   JOURNEY_SITE              the website sandbox's /engineer page (required: the page whose buy link is tested)
#   JOURNEY_CONNECT_ENDPOINT  the sandbox license service, as for journey-lab.sh (required: the buy link must be its own;
#                             the live service is refused)
#   JOURNEY_OUT               output directory (default ./out-buy); replaced on each run
#   OLIVARES_PLAYWRIGHT       a @playwright/test package directory; else the one web/ installs
#                             (once on the runner: npm --prefix web ci && npm --prefix web exec -- playwright install chromium)
# Output: screenshots, page texts and the outcome JSON under JOURNEY_OUT, and on stdout:
#   JOURNEY STEP1a PASS|FAIL the page answers 200 and shows the sandbox's monthly buy link
#   JOURNEY STEP1b PASS|FAIL the buy link answers 303 into a TEST checkout session
#   JOURNEY STEP1c PASS|FAIL the TEST checkout sends the buyer who paid back to the website (outcome redirected)
#   JOURNEY STEP1 PASS|FAIL
# The buyer's address is printed masked. Exit 0 = STEP1 PASS, 1 = FAIL, 2 = bad input.
set -uo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
SITE=${JOURNEY_SITE:-}
SANDBOX=${JOURNEY_CONNECT_ENDPOINT:-}; SANDBOX=${SANDBOX%/}
O=${JOURNEY_OUT:-$PWD/out-buy}
say() { echo "JOURNEY $*"; }
masked() { sed -E 's/(cs_[a-z]+_)[^ "]*/\1…/g'; } # whoever has the address of a session can open it
[ -n "${JOURNEY_BUYER_EMAIL:-}" ] || { say "STEP1 FAIL JOURNEY_BUYER_EMAIL is not set"; exit 2; }
[ -n "$SITE" ] || { say "STEP1 FAIL JOURNEY_SITE is not set"; exit 2; }
[ -n "$SANDBOX" ] || { say "STEP1 FAIL JOURNEY_CONNECT_ENDPOINT is not set"; exit 2; }
case "${SANDBOX,,}" in *//licenses.olivares.ai*) say "STEP1 FAIL JOURNEY_CONNECT_ENDPOINT is the live license service"; exit 2 ;; esac
case "$JOURNEY_BUYER_EMAIL" in *@*.*) ;; *) say "STEP1 FAIL JOURNEY_BUYER_EMAIL is not an address"; exit 2 ;; esac
MASKED="${JOURNEY_BUYER_EMAIL:0:1}…@${JOURNEY_BUYER_EMAIL#*@}"
rm -rf "$O"; mkdir -p "$O"
say "start $(date -u +%FT%TZ) buyer=$MASKED site=$SITE"

# 1a: the monthly Engineer buy button of the page:
# <a ... data-engineer-buy aria-describedby="engineer-card-monthly-price ...">. Only the sandbox's link is taken.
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
case "$LINK" in "$SANDBOX/buy/engineer/monthly" | "$SANDBOX/buy/engineer/monthly?lang="[a-z][a-z]) TEST_LINK=$LINK ;; *) TEST_LINK= ;; esac
# A file:// page (the tests use one) has no HTTP status: curl reports 000 for it.
if { [ "$code" = 200 ] || [ "${SITE#file://}" != "$SITE" ]; } && [ -n "$TEST_LINK" ]; then s1a=PASS; else s1a=FAIL; fi
say "STEP1a $s1a $SITE -> $code; monthly buy link: ${LINK:-none}${LINK:+$([ -z "$TEST_LINK" ] && echo ' (not the sandbox buy link: refused)')}"
if [ $s1a = FAIL ]; then say "STEP1b FAIL not attempted"; say "STEP1c FAIL not attempted"; say "STEP1 FAIL (1a=FAIL)"; exit 1; fi

# 1b: the link opens a TEST checkout session (one GET, the redirect not followed). LIVE and TEST sessions are on one host,
# and the id tells them apart. Each visit of the link opens a session, so the browser goes on with this one.
read -r c2 loc < <(curl -s -m 30 -o /dev/null -w '%{http_code} %{redirect_url}\n' "$TEST_LINK")
if [[ "$c2 $loc" =~ ^303\ https://checkout\.stripe\.com/([a-z]+/)+cs_test_[A-Za-z0-9]+(#|$) ]]; then s1b=PASS; else s1b=FAIL; fi
say "STEP1b $s1b buy link -> $c2 $(masked <<< "$loc")"
if [ $s1b = FAIL ]; then say "STEP1c FAIL not attempted"; say "STEP1 FAIL (1a=PASS 1b=FAIL)"; exit 1; fi

# 1c: the purchase in the browser.
JOURNEY_CHECKOUT="$loc" node "$HERE/buy-test.cjs" "$O/purchase" > "$O/purchase.log" 2>&1; pu=$?
grep -E "outcome|SUMMARY|click|error" "$O/purchase.log" | head -30 | masked | sed 's/^/  | /'
s1c=FAIL; [ $pu = 0 ] && s1c=PASS
say "STEP1c $s1c TEST checkout $(grep -o 'outcome: [a-z-]*' "$O/purchase.log" | tail -1) at $(date -u +%FT%TZ)"
if [ $s1c = PASS ]; then say "STEP1 PASS"; exit 0; fi
say "STEP1 FAIL (1a=PASS 1b=PASS 1c=FAIL)"; exit 1
