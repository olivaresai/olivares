#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-product-wording.sh: keep the old product description out of the public text.
#
# Olivares AI is not a "control plane", "control console", "control tower" or "security
# product". The editions document says what it is. This check fails when one of those phrases
# comes back in the files a reader meets first:
#
#   README*.md, SECURITY.md, INSTALL.md, DISCLAIMER.md, appliance/server-repo/SECURITY.md,
#   PUBLIC-EXPORT.md (the export stamps it at the root of the public tree),
#   the AsyncAPI source (docs-site/public/asyncapi/asyncapi.yaml),
#   the OpenAPI documents (web/openapi/*.json, web/openapi/whole/*.json),
#   the agent-tool API source (cmd/olivares/internal/agenttoolsapi/*.go, non-test),
#   the first-party client SDKs and generators (clients/generator/*.go, clients/go/*.go,
#   clients/java/src/main/**/*.java, clients/python/src/**/*.py, clients/typescript/src/**/*.ts),
#   the catalogs of the console in every language (web/src/features/**/i18n/**/*.json), of the e-mails
#   (email/locales/*.json) and of the docs site (docs-site/src/locales/*.json),
#   the package metadata (packaging/nfpm/packages.json,
#   .goreleaser.yaml, packaging/openrc, packaging/service,
#   Dockerfile, Dockerfile.release, Dockerfile.agentops),
#   the runnable example smoke script (examples/govern-claude-code/smoke.sh),
#   and the pages of docs-site/src/content/docs in every language.
#   A translation says what its English text says, so the translated pages and catalogs are read
#   too, for the English phrases and for their translations (TRANSLATED below): a sentence the
#   English text no longer says stays out of every language.
#
# Lines inside fenced code blocks of Markdown files are not read.
#
# A phrase that is right stays through ci/product-wording-allowlist.tsv: a third party's product
# name, a Kubernetes control plane, a quoted standard. One entry per line, three tab-separated
# fields: a path glob (`*` stays inside one directory, `**` crosses directories), an extended
# regular expression matched against the line (case-insensitive), and the reason. An entry with
# no reason is refused.
#
#   Usage: check-product-wording.sh [TREE] [--allowlist FILE]
#     TREE       the tree to read; default is the repository root.
#     --allowlist FILE  default is ci/product-wording-allowlist.tsv of this repository.
#
#   Exit: 0 clean, 1 findings, 2 could not look (no tree, bad allowlist).
#
# Three of those files are not in the Community export, so there the list below skips them:
# export-closure: absent-by-design appliance/server-repo/SECURITY.md — read only where the tree carries it; the export withholds it
# export-closure: absent-by-design web/openapi/whole/openapi.json — read only where the tree carries it; the export withholds the whole documents
# export-closure: absent-by-design web/openapi/whole/openapi.beta.json — read only where the tree carries it; the export withholds the whole documents
set -uo pipefail

HOME_DIR="$(cd -P -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd -P)"
TREE="$HOME_DIR"
ALLOW="$HOME_DIR/ci/product-wording-allowlist.tsv"
while [ $# -gt 0 ]; do
	case "$1" in
	--allowlist)
		[ $# -ge 2 ] || { echo "check-product-wording: could not look: --allowlist needs a file" >&2; exit 2; }
		ALLOW="$2"; shift ;;
	-h | --help) sed -n '6,30p' "$0"; exit 0 ;;
	-*) echo "check-product-wording: could not look: unknown option $1" >&2; exit 2 ;;
	*) TREE="$1" ;;
	esac
	shift
done
[ -d "$TREE" ] || { echo "check-product-wording: could not look: $TREE is not a directory" >&2; exit 2; }
[ -r "$ALLOW" ] || { echo "check-product-wording: could not look: cannot read the allowlist $ALLOW" >&2; exit 2; }
ALLOW="$(cd -P -- "$(dirname -- "$ALLOW")" && pwd -P)/$(basename -- "$ALLOW")"
cd -P -- "$TREE" || exit 2

PHRASES='control[- ]plane|control console|control tower|security product|governance control plane'
# The translations of the phrases, as the translated pages and catalogs write them, in every inflection. Written
# as alternations, not bracket classes, so a byte-wise awk reads a non-ASCII letter whole.
# language-data-begin: the old wording as the translations write it, matched to keep it out
TRANSLATED='steuerungsebene|kontrollebene|sicherheitsprodukt|plano de control|producto de seguridad|plan de contr(ô|o)le|produit de s(é|e)curit(é|e)|piano di controllo|prodotto di sicurezza|plano de controle|produto de seguran(ç|c)a|(п|П)лоскост[^ ]* управления|(п|П)родукт[^ ]* безопасности|(п|П)лощин[^ ]* керування|(п|П)родукт[^ ]* безпеки|コントロールプレーン|セキュリティ製品|控制平面|安全产品|제어 평면|컨트롤 플레인|보안 제품'
# language-data-end
PHRASES="$PHRASES|$TRANSLATED"

files="$(
	{
		ls -1 README*.md docs/i18n/README.*.md SECURITY.md INSTALL.md DISCLAIMER.md PUBLIC-EXPORT.md appliance/server-repo/SECURITY.md docs-site/public/asyncapi/asyncapi.yaml web/openapi/openapi.json web/openapi/openapi.beta.json web/openapi/whole/openapi.json web/openapi/whole/openapi.beta.json .goreleaser.yaml Dockerfile Dockerfile.release Dockerfile.agentops examples/govern-claude-code/smoke.sh 2>/dev/null
		find packaging/nfpm/packages.json packaging/openrc packaging/service \
			-type f 2>/dev/null
		find cmd/olivares/internal/agenttoolsapi -maxdepth 1 -type f -name '*.go' -not -name '*_test.go' 2>/dev/null
		find clients/generator clients/go -maxdepth 1 -type f -name '*.go' -not -name '*_test.go' 2>/dev/null
		find clients/java/src/main -type f -name '*.java' 2>/dev/null
		find clients/python/src -type f -name '*.py' 2>/dev/null
		find clients/typescript/src -type f -name '*.ts' 2>/dev/null
		find web/src/features -path '*/i18n/*' -name '*.json' -type f 2>/dev/null
		find email/locales docs-site/src/locales -maxdepth 1 -name '*.json' -type f 2>/dev/null
		find docs-site/src/content/docs -type f \( -name '*.md' -o -name '*.mdx' \) 2>/dev/null
	} | LC_ALL=C sort -u
)"
[ -n "$files" ] || { echo "check-product-wording: could not look: no public text files in $TREE" >&2; exit 2; }

mapfile -t list <<<"$files"
out="$(awk -v ALLOW="$ALLOW" -v PHRASES="$PHRASES" '
function globre(g,  r) {
	r = g
	gsub(/\./, "\\.", r); gsub(/\+/, "\\+", r); gsub(/\(/, "\\(", r); gsub(/\)/, "\\)", r)
	gsub(/\*\*/, "\001", r); gsub(/\*/, "[^/]*", r); gsub(/\001/, ".*", r)
	return "^" r "$"
}
FILENAME == ALLOW {
	if ($0 ~ /^[ \t]*(#|$)/) next
	n = split($0, f, "\t")
	if (n < 3 || f[1] == "" || f[2] == "" || f[3] ~ /^[ \t]*$/) { print "BAD\t" FNR ": needs a path, a regex and a reason, tab separated"; next }
	na++; gp[na] = globre(f[1]); rx[na] = tolower(f[2])
	next
}
FNR == 1 { infence = 0; md = (FILENAME ~ /\.mdx?$/) }
md && $0 ~ /^[ \t]*(```|~~~)/ { infence = !infence; next }
md && infence { next }
tolower($0) ~ PHRASES {
	low = tolower($0)
	for (i = 1; i <= na; i++) if (FILENAME ~ gp[i] && low ~ rx[i]) next
	print FILENAME ":" FNR ":" substr($0, 1, 200)
}
' "$ALLOW" "${list[@]}")" || { echo "check-product-wording: could not look: awk failed" >&2; exit 2; }

if grep -q '^BAD' <<<"$out"; then
	echo "check-product-wording: could not look: bad line in $ALLOW:" >&2
	printf '%s\n' "$out" | grep '^BAD' | sed 's/^BAD\t/  line /' >&2
	exit 2
fi
if [ -n "$out" ]; then
	n="$(printf '%s\n' "$out" | grep -c .)"
	{
		echo "check-product-wording: $n line(s) describe the product as a control plane, control console, control tower or security product:"
		printf '%s\n' "$out" | head -40 | sed 's/^/  /'
		[ "$n" -gt 40 ] && echo "  ... and $((n - 40)) more"
		echo ""
		echo "  Say what the product does instead: the server, the engine, the console, or Olivares AI"
		echo "  (the editions document). A phrase that is right (a third party's product name, a Kubernetes"
		echo "  control plane) goes into ci/product-wording-allowlist.tsv with its reason."
	} >&2
	exit 1
fi
echo "check-product-wording: CLEAN in $(pwd -P) ($(printf '%s\n' "$files" | grep -c .) files read)."
