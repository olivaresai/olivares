#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Reject internal decision pages, citations, links and generators in the docs site.
# Exit status: 0 clean; 1 finding; 2 unreadable site tree.
set -uo pipefail
base=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${base:-}"' EXIT   # every exit, success or not

ROOT="${OLIVARES_ADR_ROOT:-$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)}"
SITE="$ROOT/docs-site"
CONTENT="$SITE/src/content/docs"

selftest() {
	# Both halves get a positive control. A gate that only proves its green is not proved at all.
	local base rc out fails=0
	base="$(mktemp -d "${TMPDIR:-/tmp}/adr-not-published.XXXXXX")" || { echo "selftest: COULD NOT CHECK: mktemp"; return 2; }
	trap 'rm -rf "$base"' RETURN

	# CASE 1 — a well-formed site with no ADR anywhere must be 0.
	mkdir -p "$base/clean/docs-site/src/content/docs/explanation"
	printf -- '---\ntitle: Overview\n---\nprose\n' > "$base/clean/docs-site/src/content/docs/explanation/index.md"
	out="$(OLIVARES_ADR_ROOT="$base/clean" "$0" 2>&1)"; rc=$?
	[ "$rc" = 0 ] || { echo "selftest CASE 1 (clean) expected 0, got $rc: $out"; fails=$((fails+1)); }

	# CASE 2 — an ADR directory back under content is a FINDING (1), not a warning.
	mkdir -p "$base/dir/docs-site/src/content/docs/explanation/adr"
	printf -- '---\ntitle: x\n---\n' > "$base/dir/docs-site/src/content/docs/explanation/adr/index.md"
	out="$(OLIVARES_ADR_ROOT="$base/dir" "$0" 2>&1)"; rc=$?
	[ "$rc" = 1 ] || { echo "selftest CASE 2 (ADR directory) expected 1, got $rc: $out"; fails=$((fails+1)); }

	# CASE 3 — the DIRECTORY renamed away but the ADR pages kept: caught by filename shape.
	mkdir -p "$base/shape/docs-site/src/content/docs/explanation/decisiones"
	printf -- '---\ntitle: ADR-0009\n---\n' > "$base/shape/docs-site/src/content/docs/explanation/decisiones/0009-append-only-hash-chain-audit.md"
	out="$(OLIVARES_ADR_ROOT="$base/shape" "$0" 2>&1)"; rc=$?
	[ "$rc" = 1 ] || { echo "selftest CASE 3 (NNNN-*.md filename) expected 1, got $rc: $out"; fails=$((fails+1)); }

	# CASE 4 — nothing published but the site still LINKS to the withdrawn route.
	mkdir -p "$base/link/docs-site/src/content/docs/start"
	printf -- 'see [the register](/explanation/adr/)\n' > "$base/link/docs-site/src/content/docs/start/how-the-docs-are-organized.md"
	out="$(OLIVARES_ADR_ROOT="$base/link" "$0" 2>&1)"; rc=$?
	[ "$rc" = 1 ] || { echo "selftest CASE 4 (active link) expected 1, got $rc: $out"; fails=$((fails+1)); }

	# CASE 5 — the generator itself back in the tree, with no page published YET.
	mkdir -p "$base/gen/docs-site/src/content/docs/explanation" "$base/gen/docs-site/scripts"
	printf -- 'x\n' > "$base/gen/docs-site/src/content/docs/explanation/index.md"
	printf -- '// publisher\n' > "$base/gen/docs-site/scripts/sync-adr.mjs"
	out="$(OLIVARES_ADR_ROOT="$base/gen" "$0" 2>&1)"; rc=$?
	[ "$rc" = 1 ] || { echo "selftest CASE 5 (generator restored) expected 1, got $rc: $out"; fails=$((fails+1)); }

	# CASE 6 — NO SUBJECT. An empty tree is «could not look» (2), never a green.
	mkdir -p "$base/empty"
	out="$(OLIVARES_ADR_ROOT="$base/empty" "$0" 2>&1)"; rc=$?
	[ "$rc" = 2 ] || { echo "selftest CASE 6 (missing input) expected 2, got $rc: $out"; fails=$((fails+1)); }

	# CASE 7-bis — the SAME string in docs-site/README.md is documentation of the withdrawal, green;
	#              the same string in a published page is a finding. Both halves, or the exclusion
	#              is an unproved hole.
	mkdir -p "$base/readme/docs-site/src/content/docs/explanation"
	printf -- 'x\n' > "$base/readme/docs-site/src/content/docs/explanation/index.md"
	printf -- 'the explanation/adr section was withdrawn on 2026-08-25\n' > "$base/readme/docs-site/README.md"
	out="$(OLIVARES_ADR_ROOT="$base/readme" "$0" 2>&1)"; rc=$?
	[ "$rc" = 0 ] || { echo "selftest CASE 7-bis (README names the path) expected 0, got $rc: $out"; fails=$((fails+1)); }

	printf -- 'the explanation/adr section was withdrawn on 2026-08-25\n' >> "$base/readme/docs-site/src/content/docs/explanation/index.md"
	out="$(OLIVARES_ADR_ROOT="$base/readme" "$0" 2>&1)"; rc=$?
	[ "$rc" = 1 ] || { echo "selftest CASE 7-ter (same text on a page) expected 1, got $rc: $out"; fails=$((fails+1)); }

	# CASE 7-quater — a numbered citation with no link at all is still a finding; naming the
	#                 PRACTICE is not.
	mkdir -p "$base/quote/docs-site/src/content/docs/reference"
	printf -- 'deliberately not JWTs (ADR-0008).\n' > "$base/quote/docs-site/src/content/docs/reference/glossary.md"
	out="$(OLIVARES_ADR_ROOT="$base/quote" "$0" 2>&1)"; rc=$?
	[ "$rc" = 1 ] || { echo "selftest CASE 7-quater (ADR-NNNN citation) expected 1, got $rc: $out"; fails=$((fails+1)); }

	printf -- 'the reasoning is recorded as architecture decision records.\n' > "$base/quote/docs-site/src/content/docs/reference/glossary.md"
	out="$(OLIVARES_ADR_ROOT="$base/quote" "$0" 2>&1)"; rc=$?
	[ "$rc" = 0 ] || { echo "selftest CASE 7-quinquies (naming the practice) expected 0, got $rc: $out"; fails=$((fails+1)); }

	# CASE 8 — docs/adr/ in the DEV repo is NOT this gate's business: its presence must stay green.
	mkdir -p "$base/dev/docs-site/src/content/docs/explanation" "$base/dev/docs/adr"
	printf -- 'x\n' > "$base/dev/docs-site/src/content/docs/explanation/index.md"
	printf -- '# ADR-0001\n' > "$base/dev/docs/adr/0001-something.md"
	out="$(OLIVARES_ADR_ROOT="$base/dev" "$0" 2>&1)"; rc=$?
	[ "$rc" = 0 ] || { echo "selftest CASE 8 (private docs/adr) expected 0, got $rc: $out"; fails=$((fails+1)); }

	if [ "$fails" -eq 0 ]; then
		echo "check-adr-not-published --selftest: 11/11 (clean · directory · filename · link · generator · missing input · README path mention · page path mention · numbered citation · practice mention · private docs/adr)"
		return 0
	fi
	echo "check-adr-not-published --selftest: $fails failing case(s)"
	return 1
}

if [ "${1:-}" = "--selftest" ]; then selftest; exit $?; fi

# ── Is there a subject? ──────────────────────────────────────────────────────────────────────
[ -d "$CONTENT" ] || {
	echo "check-adr-not-published: COULD NOT CHECK: missing $CONTENT" >&2
	exit 2
}

findings=0
report_finding() { findings=$((findings+1)); printf '  ✗ %s\n' "$1" >&2; }

# A · no published registry directory.
while IFS= read -r d; do
	[ -n "$d" ] || continue
	report_finding "published ADR directory: ${d#"$ROOT/"}"
done < <(find "$CONTENT" -type d -name adr 2>/dev/null)

# B · not even with the directory renamed: the SHAPE of the MADR file gives the page away.
#     `NNNN-slug.md` under content/docs is nothing else on this site.
while IFS= read -r f; do
	[ -n "$f" ] || continue
	report_finding "page with an ADR filename: ${f#"$ROOT/"}"
done < <(find "$CONTENT" -type f -regextype posix-extended -regex '.*/[0-9]{4}-[^/]+\.mdx?$' 2>/dev/null)

# C · not a single live link to the withdrawn path: a broken link is a half leak and a public 404.
#     ALL of docs-site is swept and not only src/content/docs, because a link hidden in a
#     component, a layout or the JSON of an archived version publishes just the same as one in prose
#     — and the one in `src/content/versions/2026-06.json` is precisely what this withdrawal found
#     and no reading of the content would have seen.
#
#     ⛔ ONLY ONE EXCLUSION, AND IT IS OF SUBJECT, NOT OF CONVENIENCE: `docs-site/README.md` produces
#     no public route — it is repository documentation for whoever maintains the site, and there it
#     has to be able to NAME the withdrawn route to explain what went away and why. A gate that
#     forbade naming it would force the withdrawal to be documented in code. The self-test tests both
#     halves: mention in the README = green, the SAME text in a page = red.
# export-closure: absent-by-design docs-site/README.md — named only to drop it from the grep results, never read on its own;
#   the export withholds it, and then there is nothing to drop.
while IFS= read -r hit; do
	[ -n "$hit" ] || continue
	report_finding "link to the withdrawn path: ${hit#"$ROOT/"}"
done < <(grep -rIl -e 'explanation/adr' "$SITE" \
	--exclude-dir=node_modules --exclude-dir=dist --exclude-dir=.astro 2>/dev/null \
	| grep -v -x -e "$SITE/README.md")

# Reject numbered citations to internal records, even without a link.
while IFS= read -r hit; do
	[ -n "$hit" ] || continue
	report_finding "numbered citation to an internal record: ${hit#"$ROOT/"}"
done < <(grep -rIlE 'ADR-[0-9]{4}' "$CONTENT" 2>/dev/null)

# D · not the generator back either: without it the section cannot reappear on its own.
#
#     ⛔ IT IS SEARCHED FOR BY PATTERN, NOT BY THE EXACT NAME, and both reasons matter:
#
#     (1) `lint:export-closure` rejected this script when it named `docs-site/scripts/sync-adr.mjs`
#         and `adr-i18n.json` literally: it reads them as DEPENDENCIES of a published script, and those
#         files no longer exist — «dangling reference». It was right from its side: it cannot
#         distinguish «I need this» from «this must NOT exist», and from mine the right phrase
#         is the second. An ABSENCE gate cannot be written as a reference.
#     (2) And it is a better check: a generator that comes back under another name —`publish-adr.mjs`,
#         `adr-sync.mjs`— would slip past a list of two names. A name base cannot
#         ratchet; a pattern over the directory can.
while IFS= read -r gen; do
	[ -n "$gen" ] || continue
	report_finding "generator restored: ${gen#"$ROOT/"}"
done < <(find "$SITE/scripts" -maxdepth 1 -type f \( -iname '*adr*' \) 2>/dev/null)

if [ "$findings" -gt 0 ]; then
	{
		echo "check-adr-not-published: $findings finding(s) — the ADR section is returning to the public site."
		echo "  Internal development records must remain outside the public repository and site."
	} >&2
	exit 1
fi

echo "check-adr-not-published: the ADR section is not published (checked $CONTENT)."
exit 0
