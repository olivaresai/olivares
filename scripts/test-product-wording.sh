#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-product-wording.sh: cases for scripts/check-product-wording.sh, then the real tree.
# Every case builds a throwaway tree with one planted line and asserts the exit code, in both
# directions: the old wording must fail, and a line that is right must pass.
#
# Run:  bash scripts/test-product-wording.sh
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
GATE="$ROOT/scripts/check-product-wording.sh"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/product-wording.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT
pass=0
fail=0

# case NAME WANT_RC FILE LINE [ALLOWLIST_LINE]: plant LINE in FILE of a clean tree.
case_() {
	local name="$1" want="$2" file="$3" line="$4" allow="${5:-}" d="$TMP/t$((pass + fail))"
	mkdir -p "$d/tree/docs-site/src/content/docs/start" "$d/tree/docs-site/src/content/docs/de/start" "$d/tree/packaging/nfpm"
	printf 'Olivares AI Community runs the official AI tools on your server.\n' >"$d/tree/README.md"
	mkdir -p "$d/tree/$(dirname "$file")"
	printf '%b\n' "$line" >>"$d/tree/$file"
	printf '# reason column is required\n%b\n' "$allow" >"$d/allow.tsv"
	bash "$GATE" "$d/tree" --allowlist "$d/allow.tsv" >"$d/out" 2>&1
	local rc=$?
	if [ "$rc" = "$want" ]; then
		printf '  ok    %s\n' "$name"; pass=$((pass + 1))
	else
		printf '  FAIL  %s: want rc %s, got %s\n' "$name" "$want" "$rc"; sed 's/^/        /' "$d/out" | head -5; fail=$((fail + 1))
	fi
}

DOC=docs-site/src/content/docs/start/x.md
# export-closure: absent-by-design web/openapi/whole/openapi.beta.json — a file name written into a temporary fixture tree, never read from this checkout
# export-closure: absent-by-design appliance/server-repo/SECURITY.md — a file name written into a temporary fixture tree, never read from this checkout
# export-closure: absent-by-design web/src/features/compliance/i18n/en/nav.json — a file name written into a temporary fixture tree, never read from this checkout
case_ "clean line passes" 0 README.md "Olivares AI integrates, manages and secures AI tools."
case_ "README: governance control plane fails" 1 README.md "An open, self-hosted AI governance control plane."
case_ "README: Control Plane in capitals fails" 1 README.md "The Control Plane for AI."
case_ "SECURITY.md: security product fails" 1 SECURITY.md "Olivares AI is a security product."
case_ "INSTALL.md: control tower fails" 1 INSTALL.md "A control tower for agents."
case_ "DISCLAIMER.md: control plane fails" 1 DISCLAIMER.md "Olivares AI is a control plane."
case_ "PUBLIC-EXPORT.md: control plane fails" 1 PUBLIC-EXPORT.md "This repository is the public, curated export of the Olivares AI control plane."
case_ "OpenAPI document: control plane fails" 1 web/openapi/openapi.json '    "title": "Olivares AI control plane API",'
case_ "whole OpenAPI beta document: control plane fails" 1 web/openapi/whole/openapi.beta.json '    "description": "the control plane tracks the job",'
case_ "appliance SECURITY.md: security product fails" 1 appliance/server-repo/SECURITY.md "Olivares AI is a security product."
case_ "Dockerfile.agentops: control plane fails" 1 Dockerfile.agentops 'LABEL org.opencontainers.image.description="Olivares AI control plane"'
case_ "agenttoolsapi source: read-only control plane fails" 1 cmd/olivares/internal/agenttoolsapi/module.go 'fail(w, 409, "read_only", "This control plane cannot run.")'
case_ "client SDK source: control-plane client fails" 1 clients/go/client.go '// Client is a control-plane API client.'
case_ "example smoke script: control plane fails" 1 examples/govern-claude-code/smoke.sh 'echo "PASS: the control plane governed"'
case_ "console catalog: security product fails" 1 web/src/features/attestation/i18n/en.json '    "description": "for a self-hosted security product.",'
case_ "AsyncAPI source: control plane fails" 1 docs-site/public/asyncapi/asyncapi.yaml "  title: Olivares AI control-plane event bus"
case_ "package metadata: control console fails" 1 packaging/nfpm/packages.json '"description": "the control console"'
case_ "docs page: control plane fails" 1 "$DOC" "The control plane stores sessions."
case_ "docs page: hyphenated control-plane fails" 1 "$DOC" "A control-plane service."
case_ "fenced code block is not read" 0 "$DOC" '```\nkubectl get control plane\n```'
case_ "text after a closed fence is read again" 1 "$DOC" '```\nx\n```\nthe control plane'
# language-data-begin: fixture lines in the languages the gate reads, the old wording planted to fail
case_ "translated page: the English phrase fails" 1 docs-site/src/content/docs/de/start/x.md "Die control plane."
case_ "translated page: the German phrase fails" 1 docs-site/src/content/docs/de/start/x.md "Die Kontrollebene startet kein Training."
case_ "translated page: the Russian phrase in another case fails" 1 docs-site/src/content/docs/ru/start/x.md "через плоскость управления"
case_ "translated page: right Russian text passes" 0 docs-site/src/content/docs/ru/start/x.md "Сервер Olivares AI запускает официальные инструменты."
case_ "e-mail catalog: the Spanish phrase fails" 1 email/locales/es.json '    "attestation": "ni salida hacia el plano de control de forma predeterminada."'
case_ "e-mail catalog: the Japanese phrase fails" 1 email/locales/ja.json '    "attestation": "既定ではコントロールプレーンへの送信も行いません。"'
case_ "console catalog translation: an inflected security product fails" 1 web/src/features/attestation/i18n/ru.json '    "description": "для самостоятельно размещаемого продукта безопасности."'
case_ "console catalog in a language folder is read" 1 web/src/features/compliance/i18n/en/nav.json '    "x": "the control plane of the server"'
case_ "docs site catalog is read" 1 docs-site/src/locales/fr.json '    "fr": "le plan de contrôle"'
case_ "translated third-party line passes through its allowlist entry" 0 docs-site/src/content/docs/zh/reference/connectors.md "某云 org/tenant 控制平面的实时 API 客户端" \
	"docs-site/src/content/docs/*/reference/connectors.md\tcontrol[- ]plane|控制平面\tthird party: the cloud's own control plane"
# language-data-end
case_ "gRPC name ControlPlane is not the phrase" 0 "$DOC" "The ControlPlane service."
case_ "allowlisted line passes" 0 "$DOC" "Kubernetes control plane runs the pods." \
	"docs-site/src/content/docs/start/*.md\tKubernetes control plane\tthird party: the Kubernetes term"
case_ "allowlist entry for another path does not hide it" 1 "$DOC" "Kubernetes control plane runs the pods." \
	"docs-site/src/content/docs/how-to/*.md\tKubernetes control plane\tother path"
case_ "allowlist entry for another phrase does not hide it" 1 "$DOC" "The control plane stores sessions." \
	"docs-site/src/content/docs/start/*.md\tKubernetes control plane\tthird party"
case_ "allowlist entry without a reason is refused" 2 "$DOC" "Kubernetes control plane runs the pods." \
	"docs-site/src/content/docs/start/*.md\tKubernetes control plane"
case_ "** crosses directories" 0 "$DOC" "Kubernetes control plane runs the pods." \
	"docs-site/**\tKubernetes control plane\tthird party"

bash "$GATE" "$TMP/does-not-exist" >/dev/null 2>&1
rc=$?
if [ "$rc" = 2 ]; then printf '  ok    missing tree is could-not-look\n'; pass=$((pass + 1)); else printf '  FAIL  missing tree: want rc 2, got %s\n' "$rc"; fail=$((fail + 1)); fi

# The repository itself, with its own allowlist.
bash "$GATE" "${PRODUCT_WORDING_TREE:-$ROOT}" >"$TMP/real.out" 2>&1
rc=$?
if [ "$rc" = 0 ]; then
	printf '  ok    this repository passes\n'; pass=$((pass + 1))
else
	printf '  FAIL  this repository: rc %s\n' "$rc"; sed 's/^/        /' "$TMP/real.out" | head -12; fail=$((fail + 1))
fi

# The marker the export stamps at the root of the public tree (PUBLIC-EXPORT.md) exists only there; in the
# development tree its text is the exporter's heredoc, which passes the gate as that file. The public tree
# has no exporter and reads its PUBLIC-EXPORT.md above.
# export-closure: absent-by-design scripts/export-public.sh — its marker heredoc is read as text where the tree carries it, never run; the export withholds it
if [ -f "$ROOT/scripts/export-public.sh" ]; then
	d="$TMP/marker"
	mkdir -p "$d/tree"
	sed -n "/^cat >\"\$OUT\/PUBLIC-EXPORT.md\" <<'MARKER'\$/,/^MARKER\$/p" "$ROOT/scripts/export-public.sh" | sed '1d;$d' >"$d/tree/PUBLIC-EXPORT.md"
	if [ ! -s "$d/tree/PUBLIC-EXPORT.md" ]; then
		printf '  FAIL  the export marker: no PUBLIC-EXPORT.md heredoc in scripts/export-public.sh\n'; fail=$((fail + 1))
	elif bash "$GATE" "$d/tree" >"$d/out" 2>&1; then
		printf '  ok    the marker the export stamps passes\n'; pass=$((pass + 1))
	else
		printf '  FAIL  the marker the export stamps:\n'; sed 's/^/        /' "$d/out" | head -5; fail=$((fail + 1))
	fi
fi

printf 'test-product-wording: %s passed, %s failed\n' "$pass" "$fail"
[ "$fail" = 0 ]
