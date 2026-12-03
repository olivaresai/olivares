#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-product-names.sh: cases for scripts/check-product-names.sh and scripts/sweep-product-names.py, then the real
# tree. Every case plants one line in a throwaway tree and asserts the exit code, in both directions: the wrong
# form fails, and a line that is right passes.
#
# Run:  bash scripts/test-product-names.sh
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
GATE="$ROOT/scripts/check-product-names.sh"
SWEEP="$ROOT/scripts/sweep-product-names.py"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/product-names.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT
pass=0
fail=0

EXTRA=()   # more arguments for the gate in case_

# case NAME WANT_RC FILE LINE [ALLOWLIST_LINE]: plant LINE in FILE of a clean tree.
case_() {
	local name="$1" want="$2" file="$3" line="$4" allow="${5:-}" d="$TMP/t$((pass + fail))"
	mkdir -p "$d/tree/docs-site/src/content/docs/start" "$d/tree/docs-site/src/content/docs/de/start"
	printf 'Olivares AI Community runs the official AI tools on your server.\n' >"$d/tree/README.md"
	mkdir -p "$d/tree/$(dirname "$file")"
	printf '%b\n' "$line" >>"$d/tree/$file"
	printf '# reason column is required\n%b\n' "$allow" >"$d/allow.tsv"
	bash "$GATE" "$d/tree" --allowlist "$d/allow.tsv" ${EXTRA[@]+"${EXTRA[@]}"} >"$d/out" 2>&1
	local rc=$?
	if [ "$rc" = "$want" ]; then
		printf '  ok    %s\n' "$name"; pass=$((pass + 1))
	else
		printf '  FAIL  %s: want rc %s, got %s\n' "$name" "$want" "$rc"; sed 's/^/        /' "$d/out" | head -5; fail=$((fail + 1))
	fi
}

DOC=docs-site/src/content/docs/start/x.md
case_ "Olivares AI passes" 0 "$DOC" "Olivares AI starts the session."
case_ "Olivares alone fails" 1 "$DOC" "Olivares starts the session."
case_ "Olivares AI Business passes" 0 "$DOC" "Available in Olivares AI Business."
case_ "Olivares Business fails" 1 "$DOC" "Available in Olivares Business."
case_ "Olivares at a line end, AI on the next line, passes" 0 "$DOC" "It is Olivares\nAI that starts the session."
case_ "Olivares at a line end, no AI on the next line, fails" 1 "$DOC" "It is Olivares\nthat starts the session."
case_ "possessive without AI fails" 1 "$DOC" "Olivares' policy decides."
case_ "Olivares.AI in prose fails" 1 README.md "Written by Olivares.AI."
case_ "holder's own name passes" 0 DISCLAIMER.md "Published by Francisco Olivares, trading as Olivares AI."
case_ "SPDX line passes" 0 "$DOC" "SPDX-FileCopyrightText: 2026 Olivares.AI"
case_ "em dash fails" 1 "$DOC" "The engine decides — not the tool."
case_ "em dash inside a code span passes" 0 "$DOC" 'Run `a — b` to see it.'
case_ "em dash inside a quotation passes" 0 "$DOC" 'The log says "denied — no grant".'
case_ "em dash in a blockquote note fails" 1 "$DOC" "> **Status:** the engine decides — not the tool."
case_ "em dash on a later line of a blockquote fails" 1 "$DOC" "> A note of the page\n> that goes on — like this."
case_ "a quotation inside a blockquote passes" 0 "$DOC" "> The log says «denied — no grant»."
case_ "Olivares without AI in a blockquote fails" 1 "$DOC" "> Olivares starts the session."
case_ "a product name doubled across a line break fails" 1 "$DOC" "Some capabilities are placed in Olivares AI\n  Olivares AI Engineer."
case_ "Olivares AI at a line end, other words next, passes" 0 "$DOC" "It is placed in Olivares AI\n  Engineer and Business."
case_ "em dash inside a fence passes" 0 "$DOC" '```\nOlivares — x\n```'
case_ "the commercial license titled Olivares.AI fails" 1 LICENSING.md "| /enterprise | Olivares.AI Commercial License | x |"
case_ "the commercial license titled Olivares.AI fails, allowlisted or not" 1 LICENSING.md "Olivares.AI Commercial License" \
	"LICENSING.md\tOlivares\\.AI Commercial License\tthe title"
case_ "the commercial license titled Olivares.AI in NOTICE fails" 1 NOTICE "distributed privately under the Olivares.AI Commercial License"
# export-closure: absent-by-design appliance/server-repo/LICENSING.md — a file name the case writes into its scratch tree, never read from this checkout
case_ "the title across a line break fails" 1 appliance/server-repo/LICENSING.md "distributed privately under the Olivares.AI\nCommercial License and"
case_ "the commercial license titled Olivares AI passes" 0 NOTICE "distributed privately under the Olivares AI Commercial License"
case_ "the title in a license text beside a folder of licenses fails" 1 LICENSES/third-party/x.txt "Olivares.AI Commercial License"
d="$TMP/once"; mkdir -p "$d/tree"; printf 'Olivares AI Community runs.\n' >"$d/tree/README.md"
printf 'under the Olivares.AI Commercial License and\nnot included in this\n' >"$d/tree/NOTICE"; printf '# x\tx\treason\n' >"$d/allow.tsv"
n="$(bash "$GATE" "$d/tree" --allowlist "$d/allow.tsv" 2>&1 | grep -c ': (f) ')"
if [ "$n" = 1 ]; then printf '  ok    a title on one line is reported once\n'; pass=$((pass + 1)); else printf '  FAIL  a title on one line is reported %s times, want 1\n' "$n"; fail=$((fail + 1)); fi
case_ "text after a closed fence is read again" 1 "$DOC" '```\nx\n```\nOlivares starts.'
case_ "em dash in a generated block passes" 0 "$DOC" '<!-- BEGIN GENERATED x -->\na — b\n<!-- END GENERATED x -->'
case_ "name inside a URL, a path and a command passes" 0 "$DOC" 'See https://github.com/Olivares/x and `Olivares/x`, run `olivares serve`.'
case_ "lower-case olivares passes" 0 "$DOC" "Run olivares serve on the olivares-x repository."
case_ "translated page is not read" 0 docs-site/src/content/docs/de/start/x.md "Olivares — Dienst."
# (d) An edition named in short form in prose: the rule of lint:names (scripts/check-product-names.py, SHORT).
case_ "requires Business fails" 1 "$DOC" "This command requires Business."
case_ "Requires the Engineer fails" 1 "$DOC" "Requires the Engineer edition."
case_ "required Enterprise fails" 1 "$DOC" "A license is required Enterprise for this."
case_ "is a Business feature fails" 1 "$DOC" "Break-glass is a Business feature."
case_ "are an Engineer feature fails" 1 "$DOC" "These routes are an Engineer feature."
case_ "part of Enterprise fails" 1 "$DOC" "Several organizations are part of Enterprise."
case_ "only in Business fails" 1 "$DOC" "Available only in Business."
case_ "only in the Business fails" 1 "$DOC" "Available only in the Business edition."
case_ "requires Olivares AI Business passes" 0 "$DOC" "This command requires Olivares AI Business."
case_ "is an Olivares AI Engineer feature passes" 0 "$DOC" "Skill packs are an Olivares AI Engineer feature."
case_ "only in Olivares AI Enterprise passes" 0 "$DOC" "Available only in Olivares AI Enterprise."
case_ "requires Business inside a code span passes" 0 "$DOC" 'The CLI prints `requires Business` for it.'
case_ "requires Business inside a quotation passes" 0 "$DOC" 'The engine answers "requires Business" and exits 1.'
case_ "requires Business inside guillemets passes" 0 "$DOC" 'The engine answers «requires Business» and exits 1.'
case_ "requires Business in a blockquote note fails" 1 "$DOC" "> requires Business"
case_ "requires Business inside a fence passes" 0 "$DOC" '```\nrequires Business\n```'
case_ "requires Business in a generated block passes" 0 "$DOC" '<!-- BEGIN GENERATED x -->\nrequires Business\n<!-- END GENERATED x -->'
case_ "requires Business/Enterprise (a path) passes" 0 "$DOC" "It requires Business/Enterprise paths."
# (e) A product name written twice fails in English and in a translated page; once passes.
case_ "a doubled product name fails" 1 "$DOC" "Olivares AI Olivares AI Community is released under the AGPL."
case_ "a doubled product name in a translated page fails" 1 docs-site/src/content/docs/de/start/x.md "Olivares AI Olivares AI Business ist eine Edition."
case_ "a product name once passes" 0 "$DOC" "Olivares AI Community is released under the AGPL."
case_ "a family under the full name passes" 0 "$DOC" "Olivares AI Business: Identity & Scale adds federation."
case_ "an edition name that is not an availability phrase passes" 0 "$DOC" "Each Business customer asks for it."
for withheld in launch contracts claims install-record; do
	case_ "a withheld docs folder ($withheld) is not read" 0 "docs/$withheld/x.md" "Olivares — old."
done
# The documents the export withholds are read from its script at run time, so none is named in the gate.
cat >"$TMP/export-fixture.sh" <<'FIXTURE'
DOCS_BLOCK=(
  # a comment line names no file
  docs/FIXTURE-WITHHELD.md
  docs/fixture-glob/*.md
  docs/fixture-folder
)
PUBLIC_LIST=(
  docs/FIXTURE-SHIPPED.md
)
FIXTURE
EXTRA=(--export-script "$TMP/export-fixture.sh")
case_ "a docs file the export script withholds is not read" 0 docs/FIXTURE-WITHHELD.md "Olivares — old."
case_ "a docs file the export script ships is read" 1 docs/FIXTURE-SHIPPED.md "Olivares — new."
case_ "a file after the end of the block list is read" 1 docs/FIXTURE-OTHER.md "Olivares — new."
EXTRA=(--export-script "$TMP/does-not-exist.sh")
case_ "with no export script (a public tree) every docs file is read" 1 docs/FIXTURE-WITHHELD.md "Olivares — new."
EXTRA=()
# The real list: every plain docs file the real export withholds is left out of the files read.
# The public tree has no export script and withholds nothing more, so the case is the development
# tree's; a tree that is not the public export and lacks the script fails it.
# export-closure: hub-only scripts/export-public.sh — the real block list exists only in the development tree; run only inside the presence test below
if [ -f "$ROOT/scripts/export-public.sh" ]; then
	real_withheld="$(awk '/^DOCS_BLOCK=\(/ { on = 1; next } on && /^\)/ { exit } on && $1 ~ /^docs\/[^*]*\.md$/ { print $1 }' "$ROOT/scripts/export-public.sh")"
	[ -n "$real_withheld" ] || { echo "  FAIL  the export script's block list is empty or unreadable"; fail=$((fail + 1)); }
	listed="$(bash "$GATE" "$ROOT" --list-files)"
	while IFS= read -r f; do
		[ -n "$f" ] || continue
		if grep -qxF "$f" <<<"$listed"; then
			printf '  FAIL  %s is withheld by the export and still read\n' "$f"; fail=$((fail + 1))
		fi
	done <<<"$real_withheld"
	pass=$((pass + 1))
elif [ "$(bash "$ROOT/scripts/hub-leg.sh" --classify --root "$ROOT" 2>/dev/null || true)" = public ]; then
	printf '  ok    SCOPED: the public tree has no export script, so no docs file is withheld from the files read\n'
	pass=$((pass + 1))
else
	echo "  FAIL  the export script is missing and this tree is not the public export"; fail=$((fail + 1))
fi
case_ "allowlisted line passes" 0 "$DOC" "Ask Olivares in the console." \
	"docs-site/src/content/docs/start/*.md\tAsk Olivares\tfeature name"
case_ "allowlist entry for another path does not hide it" 1 "$DOC" "Ask Olivares in the console." \
	"docs-site/src/content/docs/how-to/*.md\tAsk Olivares\tother path"
case_ "whole-file entry holds a file" 0 "$DOC" "Olivares — x." \
	"docs-site/src/content/docs/start/x.md\t.\theld: changed by open #1"
case_ "allowlist entry without a reason is refused" 2 "$DOC" "Ask Olivares in the console." \
	"docs-site/src/content/docs/start/*.md\tAsk Olivares"

bash "$GATE" "$TMP/does-not-exist" >/dev/null 2>&1
rc=$?
if [ "$rc" = 2 ]; then printf '  ok    missing tree is could-not-look\n'; pass=$((pass + 1)); else printf '  FAIL  missing tree: want rc 2, got %s\n' "$rc"; fail=$((fail + 1)); fi

# The front matter reads a quoted title as prose.
d="$TMP/fm"; mkdir -p "$d/docs-site/src/content/docs/start"; : >"$d/allow.tsv"
printf '%s\n' '---' 'title: "Module IV — orchestration"' '---' 'Body.' >"$d/docs-site/src/content/docs/start/x.md"
bash "$GATE" "$d" --allowlist "$d/allow.tsv" >/dev/null 2>&1; rc=$?
if [ "$rc" = 1 ]; then printf '  ok    a quoted front matter title is prose\n'; pass=$((pass + 1)); else printf '  FAIL  front matter title: want rc 1, got %s\n' "$rc"; fail=$((fail + 1)); fi

# The sweep fixes what the check finds, and leaves code, quotations and the holder's name alone.
f="$d/docs-site/src/content/docs/start/x.md"
printf '%s\n' '---' 'title: "Module IV — orchestration"' '---' \
	'Olivares AI governs the call — Olivares then records it, as `a — b` and "x — y" show.' \
	'Written by Olivares.AI for Francisco Olivares.' \
	'| Name | Value |' '| a | — |' >"$f"
python3 -I "$SWEEP" --write "$f" >/dev/null 2>&1
want='Olivares AI governs the call. Olivares AI then records it, as `a — b` and "x — y" show.'
if grep -qxF "$want" "$f" && grep -qxF 'Written by Olivares AI for Francisco Olivares.' "$f" && grep -qxF '| a | - |' "$f" \
	&& grep -qxF 'title: "Module IV, orchestration"' "$f"; then
	printf '  ok    sweep fixes prose and keeps code, quotations and the holder name\n'; pass=$((pass + 1))
else
	printf '  FAIL  sweep result:\n'; sed 's/^/        /' "$f"; fail=$((fail + 1))
fi
bash "$GATE" "$d" --allowlist "$d/allow.tsv" >/dev/null 2>&1; rc=$?
if [ "$rc" = 0 ]; then printf '  ok    the swept tree passes the check\n'; pass=$((pass + 1)); else printf '  FAIL  swept tree: rc %s\n' "$rc"; fail=$((fail + 1)); fi

# The repository itself, with its own allowlist.
bash "$GATE" "${PRODUCT_NAMES_TREE:-$ROOT}" >"$TMP/real.out" 2>&1
rc=$?
if [ "$rc" = 0 ]; then
	printf '  ok    this repository passes\n'; pass=$((pass + 1))
else
	printf '  FAIL  this repository: rc %s\n' "$rc"; sed 's/^/        /' "$TMP/real.out" | head -12; fail=$((fail + 1))
fi

printf 'test-product-names: %s passed, %s failed\n' "$pass" "$fail"
[ "$fail" = 0 ]
