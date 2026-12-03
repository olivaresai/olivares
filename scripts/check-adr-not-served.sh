#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Are the ADRs still SERVED on the public documentation site?
#
# ⛔ WHY IT EXISTS, and no tree gate covers it. On 2026-08-25 two branches cut the
# ADRs: one removed the pages from the SOURCE, the other took them out of the EXPORT. Both gates came back
# green — «0 of 205 ADRs in the exported tree» — and the whole registry kept returning 200 on the
# live site, all six languages and the archived snapshot included.
#
# ⇒ *What stops being exported is not what stops being served.* A published site has its
#   own life: until someone deploys, what is already deployed stays there. The ONLY valid measure of
#   «it is no longer public» is a request to the site.
#
# ⛔ IT IS NOT WIRED INTO THE HOOK OR INTO CI. A push gate that goes out to the network is a gate that fails
# for causes that are not the change. This runs BY HAND, or from a job of its own with its own cadence.
#
# THE THREE ANSWERS, and the third is the reason the script exists:
#   0  no ADR route answers 200             -> the exposure is closed
#   1  at least one answers 200             -> STILL PUBLIC, with the list
#   2  could not look                       -> no network, no tool, or the POSITIVE CONTROL failed
#
# ⛔⛔ THE POSITIVE CONTROL IS WHAT MAKES THIS WORTH ANYTHING. If the whole site is down, ALL the
# routes give errors and a naive script would declare «closed» — the comfortable verdict, and a false one. That is why
# a route that MUST answer 200 is requested first; if it does not answer, nothing else is looked at and
# 2 is returned. Without this control, «all 404» does not distinguish «we removed them» from «I could not reach the site».
set -uo pipefail

SITE="${OLIVARES_DOCS_SITE:-https://docs.olivares.ai}"
CONTROL="${OLIVARES_DOCS_CONTROL:-/}"

say() { printf '%s\n' "$*"; }
cannot_check() { say "check-adr-not-served: ⛔ COULD NOT CHECK — $*" >&2; exit 2; }

command -v curl >/dev/null || cannot_check "curl is not installed on this host"

# fetch_code(): prints ONLY the HTTP code, or the empty string if there was no response at all.
# --max-time bounds it; -o /dev/null discards the body; -s -S lets the error through to stderr.
fetch_code() {
	local url="$1" c
	c="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 20 -L "$url" 2>/dev/null)" || return 1
	printf '%s' "$c"
}

# --- POSITIVE CONTROL, before anything else ---
_ctrl="$(fetch_code "${SITE}${CONTROL}")" || _ctrl=""
case "$_ctrl" in
	200) : ;;
	"")  cannot_check "positive control ${SITE}${CONTROL} did not respond (network, DNS, or site unavailable)" ;;
	*)   cannot_check "positive control ${SITE}${CONTROL} returned ${_ctrl}, not 200: cannot distinguish a removed page from an unavailable site" ;;
esac

# ADR registry routes. The six language roots plus the root and the archived snapshot:
# this is the population that was measured as served on 2026-08-25.
ROUTES=(
	/explanation/adr/
	/de/explanation/adr/
	/es/explanation/adr/
	/fr/explanation/adr/
	/ja/explanation/adr/
	/ru/explanation/adr/
	/zh/explanation/adr/
	/2026-06/explanation/adr/
)

served=()
unreadable=()
for r in "${ROUTES[@]}"; do
	c="$(fetch_code "${SITE}${r}")" || c=""
	case "$c" in
		200)         served+=("${r} 200") ;;
		404|410)     : ;;
		"")          unreadable+=("${r} no-response") ;;
		*)           unreadable+=("${r} ${c}") ;;
	esac
done

# ⛔ A route that could not be read does NOT count as withdrawn. If any is left, the verdict is 2
# even if the others are clean: a census with a gap is not a census.
if [ "${#unreadable[@]}" -gt 0 ]; then
	say "check-adr-not-served: ⛔ COULD NOT CHECK — ${#unreadable[@]} path(s) could not be checked:" >&2
	printf '             %s\n' "${unreadable[@]}" >&2
	say "             The positive control returned 200, so the site is available." >&2
	exit 2
fi

if [ "${#served[@]}" -gt 0 ]; then
	say "check-adr-not-served: ⛔ ${#served[@]} of ${#ROUTES[@]} ADR paths ARE STILL SERVED at ${SITE}:" >&2
	printf '             %s\n' "${served[@]}" >&2
	say "             Removing the source does not remove deployed content: deploy the updated site." >&2
	exit 1
fi

say "check-adr-not-served: OK — 0 of ${#ROUTES[@]} ADR paths served at ${SITE} (positive control ${CONTROL} = 200)."
exit 0
