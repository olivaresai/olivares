#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Fixture battery for scripts/check-docs-locale-placement.py: both halves of each claim.
set -uo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
check="$here/check-docs-locale-placement.py"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
D=docs-site/src/content/docs
fails=0

# fixture NAME MANIFEST-ROWS PAGE...: a root with the manifest rows and the named pages.
fixture() {
	local root="$tmp/$1"; local rows="$2"; shift 2
	mkdir -p "$root/ci"
	printf 'pattern\tedition\trows\tnote\n%b' "$rows" >"$root/ci/edition-paths.tsv"
	local p
	for p in "$@"; do mkdir -p "$root/$(dirname "$p")"; : >"$root/$p"; done
}
expect() { # NAME WANT-RC
	python3 -I "$check" --root "$tmp/$1" >"$tmp/out" 2>&1
	local rc=$?
	if [ "$rc" -ne "$2" ]; then echo "FAIL $1: rc $rc, want $2"; cat "$tmp/out"; fails=$((fails + 1)); else echo "ok   $1 (rc $rc)"; fi
}

EN=$D/tutorials/page.mdx
DE=$D/de/tutorials/page.mdx
# 1 a locale copy placed above its Community English page is a finding
fixture withheld "$D/*/tutorials/page.mdx\tengineer\tM1\tn\n$D/tutorials/page.mdx\tcommunity\tS1\tn\n" "$EN" "$DE"
expect withheld 1
grep -q "de/tutorials/page.mdx is placed in engineer" "$tmp/out" || { echo "FAIL withheld: finding does not name the copy"; fails=$((fails + 1)); }
# 2 the same page with no row on the copy is placed with its English page
fixture placed "$D/tutorials/page.mdx\tcommunity\tS1\tn\n" "$EN" "$DE"
expect placed 0
# 3 a paid English page may have a paid copy
fixture paid "$D/*/tutorials/page.mdx\tengineer\tM1\tn\n$D/tutorials/page.mdx\tengineer\tM1\tn\n" "$EN" "$DE"
expect paid 0
# 4 an archived snapshot is not an English page
fixture archive "$D/2026-06/tutorials/page.mdx\tengineer\tM1\tn\n" "$D/2026-06/tutorials/page.mdx" "$EN"
expect archive 0
# 5 no English page: cannot check, never green
fixture empty "$D/tutorials/page.mdx\tcommunity\tS1\tn\n"
mkdir -p "$tmp/empty/$D"
expect empty 2
# 6 a malformed manifest: cannot check
fixture bad "oops\n" "$EN"
expect bad 2
# 7-10 a copy is the page of the same published route, as check-docs-parity.mjs reads it, not
# the file of the same name: another extension, an index page, a frontmatter slug and a
# slugged segment are each the same route, and each withheld copy is a finding.
fixture ext "$D/*/tutorials/page.md\tengineer\tM1\tn\n" "$EN" "$D/de/tutorials/page.md"
expect ext 1
grep -q "de/tutorials/page.md is placed in engineer, its English page $EN" "$tmp/out" || { echo "FAIL ext: finding does not name the copy"; fails=$((fails + 1)); }
fixture index "$D/*/tutorials/page/index.mdx\tengineer\tM1\tn\n" "$EN" "$D/de/tutorials/page/index.mdx"
expect index 1
fixture slug "$D/de/elsewhere.md\tengineer\tM1\tn\n" "$EN"
mkdir -p "$tmp/slug/$D/de"; printf -- '---\ntitle: Seite\nslug: tutorials/page\n---\n' >"$tmp/slug/$D/de/elsewhere.md"
expect slug 1
fixture slugged "$D/*/tutorials/my-page.md\tengineer\tM1\tn\n" "$D/tutorials/My Page.md" "$D/de/tutorials/my-page.md"
expect slugged 1
# 11 a draft copy is not published (Starlight serves the English page): not a copy
fixture draft "$D/*/tutorials/page.mdx\tengineer\tM1\tn\n" "$EN"
mkdir -p "$tmp/draft/$D/de/tutorials"; printf -- '---\ndraft: true\n---\n' >"$tmp/draft/$D/de/tutorials/page.mdx"
expect draft 0
[ "$fails" -eq 0 ] || exit 1
echo "test-docs-locale-placement: OK"
