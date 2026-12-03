#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-screenshot-coverage.sh — how many console routes have NO published capture.
#
# ⛔ WHY `check-screenshot-freshness.sh` IS NOT ENOUGH, and it is not an overlap: they are different questions and
#    only one of them was being asked.
#
#      freshness → «is what we HAVE stale?»        · today: 0 behind, green
#      coverage  → «is something MISSING?»         · today: 40 of 52 routes with no capture at all
#
#    Measured on 2026-08-18: the freshness gate comes out GREEN with 40 routes without a capture, because a route
#    that has no capture **is not stale: it is absent**, and a gate that walks what exists cannot
#    see what is missing. It is the same class as the phone-home ratchet, which by construction
#    does not detect an ABSENT disclosure because it looks for forbidden phrases.
#
# ⭐ A CEILING IS THE RIGHT INSTRUMENT HERE, and it is worth saying why, because this same campaign
#    WITHDREW a ceiling from freshness for oscillating. The difference is the mechanism: a capture ages
#    BY ITSELF, with every UI commit, so its count rises without anyone deciding anything. A route without a
#    capture only appears when **someone adds a route**, which is a deliberate act. It does not oscillate.
#
#    Proof that it bites: when `/tenants` was added (C07-02) this count rose from 39 to 40, and this gate
#    would have caught it in the same push. It is declared, not assumed.
#
# ⚠ THE ROUTE RULES, NOT THE VIEW NAME. Matching the registry `id` (`accessMap`) against
#    the file (`access-map-drift.png`) crosses two conventions and gives a false absence: measured
#    when writing it: a first count by name said 29 without a capture and was wrong in both
#    directions. It is matched by `path`, which is what the browser visits.
#
# WHAT COUNTS AS A CAPTURE (2026-10-13): the takes in the capture manifest (`take[].id`), not the
# files under docs-site/public/console/. Counting files forced every take to be published for its
# route to look covered, and the public site served 73 views that no page reads. Now the harness
# takes every view and publishes only those a docs page or a README names
# (scripts/lib/capture-refs.sh); this check fails when a published capture is named by nobody.
#
# Output: the list of routes without a capture, always · rc 0 green · 1 the count rose or orphans exist · 2 COULD NOT LOOK.
set -uo pipefail
LC_ALL=C
export LC_ALL

AQUI="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd -P)"
RAIZ="${OLIVARES_CLONE:-$(dirname -- "$AQUI")}"
cd "$RAIZ" 2>/dev/null || {
	echo "check-screenshot-coverage: ⛔ COULD NOT CHECK: missing $RAIZ" >&2
	exit 2
}

# The console's view entries: one features/<dir>/views.tsx per directory, or
# edition-views.tsx for a folder placed above Community (registry.tsx collects both).
REG="web/src/features/*/views.tsx web/src/features/*/edition-views.tsx"
# shellcheck disable=SC2206 # the pattern is meant to expand
shopt -s nullglob
reg_files=($REG)
shopt -u nullglob
CAPS="docs-site/public/console"
MANIFEST="$CAPS/manifest.json"
TECHO="${OLIVARES_SCREENSHOT_UNCOVERED_MAX:-40}"

[ -f "${reg_files[0]}" ] || {
	echo "check-screenshot-coverage: ⛔ COULD NOT CHECK: missing $REG" >&2
	exit 2
}
# In an Olivares AI Business build, extension-routes.ts carries the Olivares AI Business console routes.
[ ! -f web/src/features/extension-routes.ts ] || reg_files+=(web/src/features/extension-routes.ts)
[ -d "$CAPS" ] || {
	echo "check-screenshot-coverage: ⛔ COULD NOT CHECK: missing $CAPS/" >&2
	exit 2
}
# shellcheck source=lib/capture-refs.sh
. "$AQUI/lib/capture-refs.sh" || {
	echo "check-screenshot-coverage: ⛔ COULD NOT CHECK: cannot source $AQUI/lib/capture-refs.sh" >&2
	exit 2
}

# ⛔ THE DENOMINATOR IS THE UNION OF THE TWO SOURCES, AND IT USED TO BE ONLY ONE.
# This gate read the routes of `registry.tsx` (52) while `route-census.json` declares **58**.
# The SIX that were missing were not minor routes: `/login`, `/setup`, `/accept-invite`, `/settings`,
# `/status-page` and `/session-viewer/$id`, the path a NEW customer walks before seeing
# anything else. Measured on 2026-08-18: none of the six has a capture, and the gate reported
# «0 of 52 without a capture, ceiling 0», a perfect clean sweep, because they were not in its count.
#
# An instrument with a denominator shorter than reality is not optimistic: it takes as covered
# what it does not even look at. Now the two sources are joined, so that neither can hide a
# route on its own, and the debt of six is DECLARED in the ceiling instead of invisible.
CENSUS="${OLIVARES_ROUTE_CENSUS:-web/src/features/route-census.json}"
registry_routes="$(grep -ohE '(^|[^A-Za-z0-9_])path: '\''(/[A-Za-z0-9/_$-]*)'\''' "${reg_files[@]}" 2>/dev/null |
	sed -E "s/.*path: '([^']*)'.*/\1/")"
# business_paths in route-census.json are Olivares AI Business pages not mounted in Olivares AI Community
# (matching registry.capture-coverage.test.ts and registry.route-conservation.test.ts); an Olivares AI Business
# tree supplies its mounted pages through web/src/features/extension-routes.ts above.
census_routes=""
if [ -e "$CENSUS" ]; then
	[ -r "$CENSUS" ] || {
		echo "check-screenshot-coverage: ⛔ COULD NOT CHECK: cannot read $CENSUS." >&2
		exit 2
	}
	census_routes="$(jq -r '
		if type == "object" then
			if (.paths | type) != "array" or ((.business_paths // []) | type) != "array" then
				error("invalid census arrays")
			else
				(.paths - (.business_paths // []))[]
			end
		elif type == "array" then
			.[]
		elif type == "string" then
			.
		else
			error("unexpected census")
		end
	' "$CENSUS" 2>/dev/null)" || {
		echo "check-screenshot-coverage: ⛔ COULD NOT CHECK: cannot read $CENSUS." >&2
		exit 2
	}
fi
routes="$(printf '%s\n%s\n' "$registry_routes" "$census_routes" | grep -v '^$' | sort -u)"
n_routes="$(grep -c . <<<"$routes" || true)"
# POSITIVE CONTROL on BOTH sources: zero routes or zero captures is not a green, it is not having
# looked. An empty census approves anything, which is the defect this gate comes to close.
if [ "${n_routes:-0}" -lt 10 ]; then
	echo "check-screenshot-coverage: ⛔ COULD NOT CHECK: registry yielded $n_routes routes (<10)." >&2
	exit 2
fi
# Positive control: a manifest without takes is not a green, it is not having looked.
# A take counts only with the sha256 the harness records, so a hand-added id cannot cover a route.
bases="$(jq -r '.take[] | select(.sha256 != null) | .id' "$MANIFEST")" || {
	echo "check-screenshot-coverage: ⛔ COULD NOT CHECK: cannot read the takes in $MANIFEST." >&2
	exit 2
}
bases="$(sort -u <<<"$bases")"
n_caps="$(grep -c . <<<"$bases" || true)"
if [ "${n_caps:-0}" -eq 0 ]; then
	echo "check-screenshot-coverage: ⛔ COULD NOT CHECK: no takes in $MANIFEST." >&2
	exit 2
fi

sin=""
n_sin=0
while IFS= read -r r; do
	[ -n "$r" ] || continue
	# ⛔ PARAMETRIC SEGMENTS DROP OUT OF THE SLUG, and without this a parametric route CAN NEVER
	# be covered. The harness names the file by the view's `id` (`session-viewer`),
	# because a concrete capture uses ONE session id and publishing `session-viewer-01a01f52-….png`
	# would tie the name of the public artifact to the seeding. The slug came from the ROUTE
	# (`/session-viewer/$id` -> `session-viewer-$id`) and matched neither side:
	# neither the file, nor the `^slug-` variant (where moreover `$id` is literal, not an anchor).
	#
	# Measured on 2026-08-20 with the captures already published: without this line the gate said «1 of 58 without a
	# capture» naming `/session-viewer/$id` **with its two PNGs in front of it**. A capture of
	# `/session-viewer/<an id>` IS the capture of `/session-viewer/$id`: the screen is the same.
	slug="$(printf '%s' "$r" | sed -E 's#/\$[A-Za-z0-9_]+##g; s#^/##; s#/#-#g')"
	[ -n "$slug" ] || slug="home"
	# A capture of the bare route AND that of one of its STATES counts as covered
	# (`access-map-drift` covers `/access-map`): a state capture is still that screen.
	# ⛔ HERE-STRING, NOT PIPE. `printf … | grep -q` kills the writer with SIGPIPE as soon as `grep`
	#    finds and exits: with small output it fits in the 64 KiB buffer and goes unnoticed, and as soon as
	#    the list grows it returns **141 ON SUCCESS**. That is: it passes until there are enough captures,
	#    which is exactly when this gate starts to be useful.
	#
	#    I introduced it today, in this same script, and `lint:sigpipe-booleans` caught it: a
	#    per-FILE ratchet whose rejection is paid by **the next person to push**, not by whoever introduced it.
	if grep -qxF "$slug" <<<"$bases" || grep -qE "^${slug}-" <<<"$bases"; then
		continue
	fi
	sin="$sin$r"$'\n'
	n_sin=$((n_sin + 1))
done <<EOF
$routes
EOF

echo "check-screenshot-coverage: $n_sin of $n_routes route(s) without screenshots (maximum $TECHO) · $n_caps takes in $MANIFEST"
if [ "$n_sin" -gt 0 ]; then
	echo "  without screenshots:"
	printf '%s' "$sin" | sed 's/^/    /'
fi

# A published capture that no docs page, README or launch post names is served and read by nothing. Hand
# the here-string to grep instead of a pipe: `grep -q` exiting early would SIGPIPE the writer.
referenced="$(referenced_captures "$RAIZ")" || exit 2
orphans=""
while IFS= read -r png; do
	[ -n "$png" ] || continue
	grep -qxF "$png" <<<"$referenced" || orphans="$orphans$png"$'\n'
done < <(find "$CAPS" -maxdepth 1 -name '*.png' -type f -printf '%f\n' | sort)
if [ -n "$orphans" ]; then
	echo "check-screenshot-coverage: ⛔ ORPHAN: $(grep -c . <<<"$orphans") published capture(s) that no docs page, README or launch post names:" >&2
	printf '%s' "$orphans" | sed 's/^/    /' >&2
	echo "  Delete them from $CAPS/ (the harness keeps them in web/playwright-report/docs/), or reference" >&2
	echo "  them from the page that shows them. scripts/docs-captures.sh publishes only referenced captures." >&2
fi

if [ "$n_sin" -gt "$TECHO" ]; then
	echo "check-screenshot-coverage: ⛔ INCREASE: $n_sin without screenshots, above maximum $TECHO." >&2
	echo "  A new route without a screenshot is allowed when declared. Capture it, or" >&2
	echo "  raise OLIVARES_SCREENSHOT_UNCOVERED_MAX in the Taskfile in this commit and name the route." >&2
	# ⛔ WITH THE CEILING AT 0 (since 2026-08-20) THIS MESSAGE IS THE FIRST THING SEEN BY WHOEVER ADDS A ROUTE,
	# and until today it said «capture it» without saying HOW. A ratchet that bites without giving the command sends
	# whoever hits it off to read the whole harness, and the comfortable way out becomes raising the ceiling.
	echo "Capture it in two steps:" >&2
	echo "    1) add the route to VIEWS in web/e2e/docs-captures.spec.ts with its \`heading\`, the view's" >&2
	echo "       actual h1. Without it, a loading-skeleton screenshot can pass file-existence checks" >&2
	echo "       (registry.capture-coverage.test.ts requires it and explains why)." >&2
	echo "    2) PUBLICAR=1 bash scripts/docs-captures.sh — starts engines, captures screenshots, and publishes." >&2
	echo "  If the route should not be captured, declare it in SIN_CAPTURA with a reason on the same line," >&2
	echo "  not in a separate comment. Resolve avoidable exclusions instead of declaring them." >&2
	exit 1
fi
[ -z "$orphans" ] || exit 1
if [ "$n_sin" -lt "$TECHO" ]; then
	echo "check-screenshot-coverage: ✔ decreased to $n_sin; lower the maximum in this commit."
fi
echo "check-screenshot-coverage: ✔ screenshot coverage backlog has not increased"
