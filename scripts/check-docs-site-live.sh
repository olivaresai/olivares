#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-docs-site-live.sh — does the LIVE docs site keep the promises this tree makes?
#
# ⛔ THE DEFECT THIS EXISTS FOR, measured 2026-08-27 and not hypothetical.
# `docs-site/public/_redirects` landed on main (31e13c238) declaring
#   /cli/*        -> /reference/cli/     301
#   /quickstart/* -> /start/quickstart/  301
# derived from 35 measured external mentions. In production BOTH answered 404. The deploy of the
# docs site is manual, so main moved and the site did not, and NOTHING said so — the site can only
# be published by somebody remembering, and a site that depends on remembering goes stale in
# silence. The live build carried the ADR sweep of 08-25 22:56 and nothing after it.
#
# ⛔ AND THE EXPECTATIONS ARE DERIVED FROM THE TREE, NEVER TYPED HERE. A hardcoded list is the
# form of gate this repository has found broken most often: it certifies the drift it exists to
# catch the moment somebody edits `_redirects` and forgets the copy. Every redirect asserted below
# is PARSED out of docs-site/public/_redirects, and the structural pages are DISCOVERED from
# docs-site/src/content/docs/. If a rule is added to the tree, this gate starts demanding it with
# no edit here.
#
# THREE ANSWERS, AND THE CODE CARRIES THEM — never the prose (canon §1.5):
#   0  the live site agrees with the tree
#   1  it disagrees, or the tree lacks the source needed to state the promise
#   2  I COULD NOT LOOK at the live host: no curl/network, including a WAF refusal. Not a pass.
#
# Usage:  bash scripts/check-docs-site-live.sh [--host docs.olivares.ai]
set -uo pipefail
export LC_ALL=C

HOST="docs.olivares.ai"
while [ $# -gt 0 ]; do
	case "$1" in
	--host)
		# ⛔ `shift 2 || true` DOES NOT TERMINATE when the value is missing: shift fails, `|| true` swallows the
		# failure, `$#` does not go down and the loop repeats forever. A gate that hangs on a
		# mistyped argument is worse than one that fails: it gives no verdict and nobody knows why.
		if [ $# -lt 2 ] || [ -z "${2:-}" ]; then
			echo "check-docs-site-live: ⛔ --host requires a value." >&2
			exit 2
		fi
		HOST="$2"
		shift 2
		;;
	*)
		echo "check-docs-site-live: unknown argument: $1" >&2
		exit 2
		;;
	esac
done

ROOT="${OLIVARES_CLONE:-$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd -P)}"
REDIRECTS="$ROOT/docs-site/public/_redirects"
CONTENT="$ROOT/docs-site/src/content/docs"

command -v curl >/dev/null 2>&1 || {
	echo "check-docs-site-live: ⛔ COULD NOT CHECK: curl is not installed." >&2
	exit 2
}
[ -r "$REDIRECTS" ] || {
	echo "check-docs-site-live: ✗ the tree does not contain $REDIRECTS; redirects cannot be determined." >&2
	exit 1
}
[ -d "$CONTENT" ] || {
	echo "check-docs-site-live: ✗ the tree does not contain $CONTENT; routes cannot be determined." >&2
	exit 1
}

# ⛔ A NON-BROWSER User-Agent gets a 1010 from workers.dev-class hosts, measured in this repo. A
# gate that trips on its own client is a gate that reports the site broken when it is not.
UA='Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36'
CURL=(curl -sS --max-time 20 -A "$UA" -o /dev/null)
# The deploy runner's source IP is behind the docs host's WAF (403 measured in Actions run
# 33254456401), while the same host answers 200 from an allowed vantage. agreed bypass is
# one exact secret header; the workflow supplies only its value. No domain rule is edited here and
# the value is never printed. With no secret the ordinary browser probe remains useful, but a WAF
# refusal stays answer 2 instead of becoming a finding about this tree.
if [ -n "${DOCS_LIVE_PROBE:-}" ]; then
	CURL+=(-H "X-Olivares-Docs-Live: ${DOCS_LIVE_PROBE}") # OLIVARES_DOCS_LIVE_HEADER:
fi

# probe <url> -> prints "<http_code> <redirect_url>"; empty output means the request itself failed,
# which is a COULD-NOT-LOOK for that probe and never a finding about the site.
probe() {
	local url="$1" out
	out="$("${CURL[@]}" -w '%{http_code} %{redirect_url}' "$url" 2>/dev/null)" || return 1
	printf '%s\n' "$out"
}

findings=0
blind=0
nota() { printf '  %s\n' "$*"; }

echo "check-docs-site-live: https://$HOST"

# ---------------------------------------------------------------------------------------------
# 1 · POSITIVE CONTROL. Before believing any 404, prove this client can get a 200 out of the host.
#     Without it, "everything is 404" and "the network is down" are written the same way.
# ---------------------------------------------------------------------------------------------
control="$(probe "https://$HOST/")" || control=""
control_code="${control%% *}"
if [ -z "$control" ] || [ "$control_code" = "000" ] || [ "$control_code" = "403" ]; then
	echo "check-docs-site-live: ⛔ COULD NOT CHECK: positive control https://$HOST/ returned" \
		"'${control:-no response}' instead of 200. Without it, a 404 cannot distinguish a broken site from" \
		"an unavailable network." >&2
	exit 2
fi
if [ "$control_code" != "200" ]; then
	echo "check-docs-site-live: ✗ positive control https://$HOST/ returned HTTP $control_code;" \
		"the host was reachable, but the published root is broken." >&2
	exit 1
fi
nota "positive control: / -> 200"

# ---------------------------------------------------------------------------------------------
# 2 · THE REDIRECTS THE TREE PROMISES. Parsed, not typed.
#     `_redirects` lines are: <source> <destination> [code]. Splats are matched by requesting the
#     splat-less prefix, which is what an external mention actually looks like (/cli, /quickstart).
# ---------------------------------------------------------------------------------------------
rules_n=0
malformed_n=0
# ⛔ `set -f` BEFORE THE LOOP, and it is not ceremony: an unquoted `set -- $rule_line` does PATH
# expansion on top of word splitting, and the sources in `_redirects` carry `*` by design
# (`/cli/*`). Tested on this box: with a `cli/` directory containing `a` and `b`,
# `set -- "cli/*  /reference/cli/  301"` returns FOUR fields —`cli/a cli/b /reference/cli/ 301`—
# and the destination becomes `cli/b`. The gate would then compare against an invented destination and
# publish a FALSE finding, or worse, pass a check it did not perform. That today the
# patterns are absolute (`/cli/*`) and `/cli/` does not exist is luck, not a guard.
set -f
while IFS= read -r rule_line; do
	case "$rule_line" in '' | '#'*) continue ;; esac
	# shellcheck disable=SC2086
	set -- $rule_line
	[ $# -ge 2 ] || { malformed_n=$((malformed_n + 1)); continue; }
	src="$1" dst="$2" code="${3:-301}"
	case "$src" in /*) ;; *) malformed_n=$((malformed_n + 1)); continue ;; esac
	# ⛔ A SPLAT RULE IS EXERCISED WITH THE SPLAT. `/cli/*` and `/cli` are TWO rules in
	# `_redirects` and this loop probed `/cli` for both — that is, it checked the bare rule
	# twice and the wildcard NEVER. Cloudflare documents that `*` greedily consumes the rest of the
	# path, so the fact that `/cli` redirects says nothing about `/cli/something`. Now each rule is probed in
	# its own form: the bare one as is, and the splat one with a segment after it.
	case "$src" in
	*'/*')
		probe_label="${src%\*}olivares-splat-probe"
		# A destination with `:splat` ends in what the splat matched, which here is the probe itself.
		dst="${dst//:splat/olivares-splat-probe}"
		;;
	# The platform matches an exact source by its literal key: ask for it as written.
	*) probe_label="$src" ;;
	esac
	[ -n "$probe_label" ] || continue
	rules_n=$((rules_n + 1))
	probe_response="$(probe "https://$HOST$probe_label")" || {
		nota "⚠ COULD NOT CHECK $probe_label (request failed)"
		blind=$((blind + 1))
		continue
	}
	got_code="${probe_response%% *}"
	got_loc="${probe_response#* }"
	if [ "$got_code" != "$code" ]; then
		nota "✗ $probe_label -> $got_code (the tree declares $code to $dst)"
		findings=$((findings + 1))
		continue
	fi
	# ⛔ THE DESTINATION IS COMPARED BY PATH, NOT BY SUBSTRING. `*"$dst"*` accepted
	# `https://other-host.example/reference/cli/garbage` — a correct code and a correct substring are
	# not a correct Location. The contrast run reproduced that false green. The PATH is extracted from the
	# Location (stripping scheme+host if present) and compared whole, tolerating only the trailing
	# slash, which is the only variation the site itself introduces.
	loc_host=""
	loc_path="$got_loc"
	case "$got_loc" in
	http://* | https://*)
		sin_esquema="${got_loc#*://}"
		loc_host="${sin_esquema%%/*}"
		loc_path="/${sin_esquema#*/}"
		[ "$sin_esquema" = "$loc_host" ] && loc_path="/"
		;;
	esac
	if [ -n "$loc_host" ] && [ "$loc_host" != "$HOST" ]; then
		nota "✗ $probe_label -> $got_code to ANOTHER HOST ('$loc_host'), not to $HOST"
		findings=$((findings + 1))
		continue
	fi
	loc_path="${loc_path%%[?#]*}"
	if [ "$loc_path" = "$dst" ] || [ "$loc_path" = "${dst%/}" ] || [ "$loc_path" = "${dst%/}/" ]; then
		nota "✓ $probe_label -> $got_code $loc_path"
	else
		nota "✗ $probe_label -> $got_code but redirects to '$loc_path', not '$dst'"
		findings=$((findings + 1))
	fi
done <"$REDIRECTS"
set +f
nota "_redirects rules verified: $rules_n (unreadable lines: $malformed_n)"
# ⛔ POSTCONDITION: ZERO RULES IS NOT CLEAN. An empty, truncated or entirely
# malformed `_redirects` made this loop check NOTHING and the gate exit 0 — «I did not look» written
# as «it is fine», which is the defect this repository hunts above all others. Zero
# rules is COULD NOT LOOK (2), and a line the gate does not understand is a finding, because
# Cloudflare silently IGNORES any rule that does not satisfy `source destination [code]`: a rule
# unreadable here is a redirect that does not exist in production.
if [ "$rules_n" -eq 0 ]; then
	echo "check-docs-site-live: ✗ no readable rules in $REDIRECTS." \
		"An empty or malformed file leaves the check without input; it does not prove the site has no redirects." >&2
	exit 1
fi
if [ "$malformed_n" -gt 0 ]; then
	nota "✗ $malformed_n unreadable _redirects line(s) — Cloudflare ignores them" \
		"silently, so they promise a redirect that is missing in production"
	findings=$((findings + 1))
fi

# ---------------------------------------------------------------------------------------------
# 3 · STRUCTURAL PAGES, DISCOVERED. Every top-level section of the English tree must resolve, and
#     every published locale root must resolve. Discovered from the filesystem so a new section is
#     demanded automatically — the property `console:walk` taught this repository to prefer
#     (canon §0-COBERTURA: a gate says what its DISCOVERY reaches).
# ---------------------------------------------------------------------------------------------
routes_n=0
locales=""
for dir in "$CONTENT"/*/; do
	dir_name="$(basename "$dir")"
	# 2026-06 is the frozen version snapshot; it is served, but it is not a section of the
	# current site and its own README forbids treating it as one.
	case "$dir_name" in 2026-06) continue ;; esac
	# ⛔ LOCALES DISCOVERED, NOT TYPED. There used to be `case "$dir_name" in de|es|fr|ja|ru|zh`, and
	# a hand-written list is the form of gate this repository has found broken most
	# often: the day a new locale is published, the gate stays green over a tree it no longer
	# covers, and nothing says so. A locale directory is recognized by what it IS —it carries its own
	# index and its own `how-to/`—, which is what distinguishes it from a section.
	if [ -f "$dir/index.mdx" ] && [ -d "$dir/how-to" ]; then
		locales="${locales}${dir_name}
"
		continue
	fi
	# ⛔ ONLY sections that ACTUALLY BUILD a root page. Starlight emits a page per content file;
	# a section without index.md/index.mdx has no root and 404s BY DESIGN — measured 2026-08-27:
	# /how-to/, /start/ and /tutorials/ have no index in the tree and answer 404 in production,
	# while /explanation/ and /reference/ do have one and answer 200. Demanding all five would
	# have made this gate report three permanent findings that no deploy can ever clear, which is
	# how a gate teaches its readers to ignore it.
	if [ ! -f "$dir/index.md" ] && [ ! -f "$dir/index.mdx" ]; then
		continue
	fi
	routes_n=$((routes_n + 1))
	probe_response="$(probe "https://$HOST/$dir_name/")" || {
		nota "⚠ COULD NOT CHECK /$dir_name/"
		blind=$((blind + 1))
		continue
	}
	got_code="${probe_response%% *}"
	if [ "$got_code" != "200" ]; then
		nota "✗ /$dir_name/ -> $got_code (the section exists in the tree)"
		findings=$((findings + 1))
	fi
done
# ⛔ A LOOP OVER AN UNQUOTED VARIABLE DEPENDS ON THE SHELL SPLITTING ON WORDS, and zsh
# does NOT: there it would run ONCE over the whole string and the gate would claim to have looked at a
# locale without looking at any. This file declares bash, but a gate must not depend on its
# shebang being honored: `while read` behaves the same in both.
while IFS= read -r loc; do
	[ -n "$loc" ] || continue
	routes_n=$((routes_n + 1))
	probe_response="$(probe "https://$HOST/$loc/")" || {
		nota "⚠ COULD NOT CHECK /$loc/"
		blind=$((blind + 1))
		continue
	}
	got_code="${probe_response%% *}"
	if [ "$got_code" != "200" ]; then
		nota "✗ /$loc/ -> $got_code (the locale exists in the tree)"
		findings=$((findings + 1))
	fi
done <<EOF
$locales
EOF
nota "structural routes checked: $routes_n"
# ⛔ POSTCONDITION, the sister of the rules one: if discovery finds NOTHING —tree
# moved, wrong path— this stretch checks nothing and the gate used to exit 0. Zero routes means not having
# looked, not a correct site.
if [ "$routes_n" -eq 0 ]; then
	echo "check-docs-site-live: ✗ no structural routes discovered under" \
		"$CONTENT. Discovering no routes does not verify the site." >&2
	exit 1
fi

# ---------------------------------------------------------------------------------------------
# 4 · THE HONEST 404. `not_found_handling: 404-page` is declared in docs-site/wrangler.jsonc; if a
#     nonsense path answers 200 the site is serving the index for everything, and every check
#     above would pass while nothing works. This is the NEGATIVE control of the whole gate.
# ---------------------------------------------------------------------------------------------
probe_response="$(probe "https://$HOST/olivares-negative-control-$$/")" || probe_response=""
if [ -z "$probe_response" ]; then
	nota "⚠ COULD NOT CHECK the negative control"
	blind=$((blind + 1))
elif [ "${probe_response%% *}" != "404" ]; then
	nota "✗ negative control: a nonexistent route returned ${probe_response%% *}, not 404 — the site is" \
		"serving the index for every path, making the passes above meaningless"
	findings=$((findings + 1))
else
	nota "negative control: nonexistent route -> 404"
fi

# ---------------------------------------------------------------------------------------------
if [ "$findings" -gt 0 ]; then
	echo "check-docs-site-live: $findings finding(s) — the live site does not match" \
		"this tree. Publish docs-site (workflow docs-site-deploy), then measure again." >&2
	exit 1
fi
if [ "$blind" -gt 0 ]; then
	echo "check-docs-site-live: ⛔ COULD NOT CHECK $blind probe(s). This is not a pass." >&2
	exit 2
fi
echo "check-docs-site-live: ✔ the live site matches the tree ($rules_n redirects, $routes_n routes)"
exit 0
