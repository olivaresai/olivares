#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-product-names.sh: the product is written «Olivares AI» in the public English text, and prose has no
# em dash. Four rules over the whole text of the files a reader meets (not only the lines a change adds; the
# diff lint of added lines is scripts/check-product-names.py):
#
#   (a) «Olivares» is not followed by «AI» in prose.
#   (b) «Olivares.AI» in prose. It stays in SPDX lines, the holder lines and the trade mark sentences.
#   (c) the em dash «—» in prose (US English: a period, comma, colon or parentheses reads right).
#   (d) an edition named in short form: «requires Business», «is a Business feature», «part of Business»,
#       «only in Business» (also Engineer and Enterprise). The edition is written in full, «Olivares AI Business».
#       This is the SHORT rule of lint:names (scripts/check-product-names.py), read over the whole text.
#   (e) a product name written twice: «Olivares AI Olivares AI Community». Read in every language, the README
#       translations and CHANGELOG.md too, because a sweep that writes the name in full can double it anywhere.
#   (f) the commercial license titled «Olivares.AI Commercial License». Its title is «Olivares AI Commercial
#       License», the registered word mark (EU trade mark 019380363). Read in the license and notice texts too
#       (NOTICE, LICENSING.md, LICENSES/, and the Server repository's), also across a line break, with no allowlist.
#
# Prose is what is left of a line after inline code, link targets, URLs, HTML tags and quotations
# («...», “...”, "...": not in front matter) are removed, and so is the holder's own name (Francisco Olivares). Fenced code blocks, generated blocks (BEGIN GENERATED ... END GENERATED)
# and SPDX lines are not read. A blockquote line is read without its «>» markers: in these documents a blockquote is a
# note or a status box of the document itself, and a quotation in one is marked as any other quotation is.
# A product name doubled across a line break («Olivares AI» ending one line, «Olivares AI» opening the next) is (e) too.
#
# Files read (the English public text; the documents the export withholds are left out: the folders and
# patterns below, and every docs/*.md file of the export's DOCS_BLOCK, which is read at run time from
# scripts/export-public.sh, a script the public tree does not carry, so no private document is named here):
#   the root *.md files except the internal ones, the README translations and CHANGELOG.md;
#   docs/**/*.md that the export ships; the English pages of docs-site/src/content/docs
#   (not de, es, fr, ja, ru, zh, uk, ko, pt).
#
# A line that is right stays through ci/product-names-allowlist.tsv: three tab-separated fields: a path glob
# (`*` stays inside one directory, `**` crosses directories), an extended regular expression matched against
# the line (`.` matches every line: a whole-file entry), and the reason. An entry with no reason is refused.
# A whole-file entry named «held: changed by open #NNNN» is removed by the sweep that follows that pull request.
#
#   Usage: check-product-names.sh [TREE] [--allowlist FILE] [--export-script FILE] [--list-files]
#   Exit:  0 clean, 1 findings, 2 could not look (no tree, bad allowlist).
set -uo pipefail

HOME_DIR="$(cd -P -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd -P)"
TREE="$HOME_DIR"
ALLOW="$HOME_DIR/ci/product-names-allowlist.tsv"
EXPORT_SCRIPT="$HOME_DIR/scripts/export-public.sh"
LIST=0
while [ $# -gt 0 ]; do
	case "$1" in
	--allowlist)
		[ $# -ge 2 ] || { echo "check-product-names: could not look: --allowlist needs a file" >&2; exit 2; }
		ALLOW="$2"; shift ;;
	--export-script)
		[ $# -ge 2 ] || { echo "check-product-names: could not look: --export-script needs a file" >&2; exit 2; }
		EXPORT_SCRIPT="$2"; shift ;;
	--list-files) LIST=1 ;;
	-h | --help) sed -n '6,32p' "$0"; exit 0 ;;
	-*) echo "check-product-names: could not look: unknown option $1" >&2; exit 2 ;;
	*) TREE="$1" ;;
	esac
	shift
done
[ -d "$TREE" ] || { echo "check-product-names: could not look: $TREE is not a directory" >&2; exit 2; }
[ -r "$ALLOW" ] || { echo "check-product-names: could not look: cannot read the allowlist $ALLOW" >&2; exit 2; }
ALLOW="$(cd -P -- "$(dirname -- "$ALLOW")" && pwd -P)/$(basename -- "$ALLOW")"
[ -e "$EXPORT_SCRIPT" ] && EXPORT_SCRIPT="$(cd -P -- "$(dirname -- "$EXPORT_SCRIPT")" && pwd -P)/$(basename -- "$EXPORT_SCRIPT")"
cd -P -- "$TREE" || exit 2

# Internal root files and the export's DOCS_BLOCK (scripts/export-public.sh): not public text.
ROOT_SKIP='^(AGENTS|CLAUDE|CODEX|ESTADO-PROYECTO|PLAN-DESARROLLO|SESIONES-ACTIVAS|CHANGELOG)\.md$|^README\.[a-z][a-z]\.md$'
DOCS_SKIP='^docs/(archive|research|superpowers|ai-context|launch|contracts|claims|install-record|i18n)/|^docs/(0[0-9]|1[0-9])-.*\.md$|^docs/UI-CONTRACT-|^docs/integrations/.*-GUIA-BORRADOR\.md$'
# The docs/*.md files the export withholds (DOCS_BLOCK), one per line, read from the export script when this tree
# has it. A public tree has no such script and none of those files, so nothing is left out there.
withheld_docs() {
	[ -r "$EXPORT_SCRIPT" ] || return 0
	awk '/^DOCS_BLOCK=\(/ { on = 1; next } on && /^\)/ { exit } on && $1 ~ /^docs\/[^*]*\.md$/ { print $1 }' "$EXPORT_SCRIPT"
}

files="$(
	{
		ls -1 ./*.md 2>/dev/null | sed 's|^\./||' | grep -Ev "$ROOT_SKIP"
		find docs -type f -name '*.md' 2>/dev/null | grep -Ev "$DOCS_SKIP" | grep -vxFf <(withheld_docs)
		find docs-site/src/content/docs -type f \( -name '*.md' -o -name '*.mdx' \) \
			-not -path 'docs-site/src/content/docs/de/*' -not -path 'docs-site/src/content/docs/es/*' \
			-not -path 'docs-site/src/content/docs/fr/*' -not -path 'docs-site/src/content/docs/ja/*' \
			-not -path 'docs-site/src/content/docs/ru/*' -not -path 'docs-site/src/content/docs/zh/*' \
			-not -path 'docs-site/src/content/docs/uk/*' -not -path 'docs-site/src/content/docs/ko/*' \
			-not -path 'docs-site/src/content/docs/pt/*' 2>/dev/null
	} | LC_ALL=C sort -u
)"
[ -n "$files" ] || { echo "check-product-names: could not look: no public text files in $TREE" >&2; exit 2; }
if [ "$LIST" = 1 ]; then printf '%s\n' "$files"; exit 0; fi

mapfile -t list <<<"$files"
out="$(LC_ALL=C awk -v ALLOW="$ALLOW" '
function globre(g,  r) {
	r = g
	gsub(/\./, "\\.", r); gsub(/\+/, "\\+", r); gsub(/\(/, "\\(", r); gsub(/\)/, "\\)", r)
	gsub(/\*\*/, "\001", r); gsub(/\*/, "[^/]*", r); gsub(/\001/, ".*", r)
	return "^" r "$"
}
function allowed(line,  i) {
	for (i = 1; i <= na; i++) if (FILENAME ~ gp[i] && line ~ rx[i]) return 1
	return 0
}
function report(rule, msg) { print FILENAME ":" FNR ": (" rule ") " msg ": " substr($0, 1, 160) }
# (d) SHORT of scripts/check-product-names.py: a verb of availability, then an edition without «Olivares AI».
function short_edition(t,  pre, hit, rest, c) {
	while (match(t, /(requires?|Requires?|required|Required) (the )?(Business|Engineer|Enterprise)|(is|are) an? (Business|Engineer|Enterprise)|(part of|only in) (the )?(Business|Engineer|Enterprise)/)) {
		pre = (RSTART > 1) ? substr(t, RSTART - 1, 1) : ""
		hit = substr(t, RSTART, RLENGTH)
		rest = substr(t, RSTART + RLENGTH)
		t = rest
		if (pre ~ /[A-Za-z0-9_]/) continue
		c = substr(rest, 1, 1)
		if (c ~ /[A-Za-z0-9_\/]/) continue
		report("d", "short edition name «" hit "»")
		return
	}
}
FILENAME == ALLOW {
	if ($0 ~ /^[ \t]*(#|$)/) next
	n = split($0, f, "\t")
	if (n < 3 || f[1] == "" || f[2] == "" || f[3] ~ /^[ \t]*$/) { print "BAD\t" FNR ": needs a path, a regex and a reason, tab separated"; next }
	na++; gp[na] = globre(f[1]); rx[na] = f[2]
	next
}
FNR == 1 { infence = 0; pending = ""; ingen = 0; prevai = 0; infm = ($0 == "---") }
infm && FNR > 1 && $0 == "---" { infm = 0 }      # front matter: a quoted title is still prose
/<!-- BEGIN GENERATED/ { ingen = 1; next }       # a generated block is regenerated, not edited
/<!-- END GENERATED/ { ingen = 0; next }
ingen { next }
{
	if (pending != "") {                       # «Olivares» ended the last line: the name goes on here
		if ($0 !~ /^[ \t]*AI([^A-Za-z]|$)/) print pending
		pending = ""
	}
}
$0 ~ /^[ \t]*(```|~~~)/ { infence = !infence; prevai = 0; next }
infence { next }
/SPDX-/ { prevai = 0; next }
{
	s = $0
	sub(/^[ \t]*(>[ \t]?)+/, "", s)            # blockquote markers: a note of the document is prose
	gsub(/`[^`]*`/, " ", s)                      # inline code
	gsub(/\]\([^)]*\)/, "] ", s)                 # link targets
	gsub(/https?:\/\/[^ )>\]"]+/, " ", s)        # URLs
	gsub(/<[^>]*>/, " ", s)                      # tags and autolinks
	gsub(/«/, "\001", s); gsub(/»/, "\002", s); gsub(/“/, "\001", s); gsub(/”/, "\002", s)   # byte-safe in mawk
	gsub(/\001[^\002]*\002/, " ", s)              # quotations
	if (!infm) gsub(/"[^"]*"/, " ", s)
	gsub(/Francisco Olivares|Fran Olivares/, " ", s)    # the holder'"'"'s own name
	wrap = prevai && s ~ /^[ \t]*Olivares AI([^A-Za-z]|$)/
	prevai = (s ~ /Olivares AI[ \t]*$/)
	if (wrap && !allowed($0)) report("e", "a product name written twice across a line break")
	if (s !~ /Olivares|—|Business|Engineer|Enterprise/) next
	if (allowed($0)) next
	short_edition(s)
	if (s !~ /Olivares|—/) next
	if (s ~ /—/) report("c", "em dash")
	t = s
	while (match(t, /Olivares/)) {
		pre = (RSTART > 1) ? substr(t, RSTART - 1, 1) : ""
		rest = substr(t, RSTART + RLENGTH)
		t = rest
		if (pre ~ /[A-Za-z0-9_\/.-]/) continue          # inside a longer name or a path
		c = substr(rest, 1, 1)
		if (c ~ /[A-Za-z0-9_\/-]/) continue            # Olivares-x, OlivaresAI, Olivares/x
		if (rest ~ /^\.AI/) { report("b", "Olivares.AI"); break }
		if (rest ~ /^ AI([^A-Za-z]|$)/) continue
		if (rest ~ /^[ \t]*$/) { pending = FILENAME ":" FNR ": (a) Olivares without AI: " substr($0, 1, 160); continue }
		report("a", "Olivares without AI"); break
	}
}
' "$ALLOW" "${list[@]}")" || { echo "check-product-names: could not look: awk failed" >&2; exit 2; }

# (e) a doubled product name, in every public text file, the translated ones too (a fixed string: no prose rules).
doubled="$(
	{
		printf '%s\n' "${list[@]}"
		ls -1 ./README.*.md ./docs/i18n/README.*.md ./CHANGELOG.md 2>/dev/null | sed 's|^\./||'
		find docs-site/src/content/docs -type f \( -name '*.md' -o -name '*.mdx' \) 2>/dev/null
	} | LC_ALL=C sort -u | xargs grep -nHF 'Olivares AI Olivares AI' 2>/dev/null |
		sed -E 's/^([^:]+):([0-9]+):(.*)$/\1:\2: (e) a product name written twice: \3/' | cut -c1-240
)"
[ -n "$doubled" ] && out="${out:+$out$'\n'}$doubled"

# (f) the commercial license's title, in the public text and the license and notice texts, across a line break too.
# export-closure: absent-by-design appliance/server-repo/LICENSING.md — read only when present (the -f test below); the export withholds the server recipe's licensing page
title="$(
	{
		printf '%s\n' "${list[@]}"
		for f in NOTICE LICENSING.md appliance/server-repo/NOTICE appliance/server-repo/LICENSING.md; do [ -f "$f" ] && printf '%s\n' "$f"; done
		find LICENSES -type f 2>/dev/null || true
	} | LC_ALL=C sort -u | xargs -r awk '
FNR == 1 { prev = ""; prevhit = 0 }
{
	hit = ($0 ~ /Olivares\.AI[ \t]+Commercial[ \t]+License/)
	if (hit) print FILENAME ":" FNR ": (f) the commercial license titled Olivares.AI: " substr($0, 1, 160)
	else if (!prevhit && (prev " " $0) ~ /Olivares\.AI[ \t]+Commercial[ \t]+License/) print FILENAME ":" FNR - 1 ": (f) the commercial license titled Olivares.AI, across a line break: " substr(prev, 1, 160)
	prev = $0; prevhit = hit
}'
)" || { echo "check-product-names: could not look: the license title rule (f) could not read its files" >&2; exit 2; }
[ -n "$title" ] && out="${out:+$out$'\n'}$title"

if grep -q '^BAD' <<<"$out"; then
	echo "check-product-names: could not look: bad line in $ALLOW:" >&2
	printf '%s\n' "$out" | grep '^BAD' | sed 's/^BAD\t/  line /' >&2
	exit 2
fi
if [ -n "$out" ]; then
	n="$(printf '%s\n' "$out" | grep -c .)"
	{
		echo "check-product-names: $n line(s) break the product-name rules:"
		printf '%s\n' "$out" | head -${CHECK_PRODUCT_NAMES_MAX:-40} | sed 's/^/  /'
		[ "$n" -gt 40 ] && echo "  ... and $((n - 40)) more"
		echo ""
		echo "  Write Olivares AI (a), not Olivares.AI in prose (b), and a period, comma, colon or parentheses"
		echo "  for the em dash (c), and the edition in full, Olivares AI Business, for a short form (d), and a product name once (e)."
		echo "  The commercial license is titled Olivares AI Commercial License (f), with no allowlist. A line that"
		echo "  is right (a holder line, a trade mark sentence, quoted output)"
		echo "  goes into ci/product-names-allowlist.tsv with its reason."
	} >&2
	exit 1
fi
echo "check-product-names: CLEAN in $(pwd -P) ($(printf '%s\n' "$files" | grep -c .) files read)."
