#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-docs-site-deploy-target.sh — runs the REAL first step of docs-site-deploy.yml, not a copy of it.
#
# That step decides which docs site a dispatch may publish: a fixed table keyed by
# `github.repository_id`, then the explicit PUBLISH confirmation, then the main-only ref. Every later
# step (credential refusal, pinned deploy, live verification) consumes its two outputs. A second
# implementation of the table in this file would test itself, so the step's `run:` block is extracted
# from the workflow and executed with the inputs GitHub would give it.
#
# Three answers: 0 all checks pass · 1 a check failed · 2 could not look (workflow unreadable, or the
# step not found exactly once).
set -uo pipefail
export LC_ALL=C

RAIZ="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd -P)"
WF="$RAIZ/.github/workflows/docs-site-deploy.yml"
cannot() {
	echo "test-docs-site-deploy-target: COULD NOT CHECK: $*" >&2
	exit 2
}
[ -r "$WF" ] || cannot "missing $WF"

WORK="$(mktemp -d "${TMPDIR:-/tmp}/docs-target.XXXXXX")" || cannot "no temporary directory"
trap 'rm -rf -- "$WORK"' EXIT

# The block scalar under `run: |` of the step with `id: target` (steps at six spaces, keys at eight,
# body at ten). Any non-blank line indented less than the body ends it.
awk '
	grab && $0 !~ /^          / && $0 !~ /^[[:space:]]*$/ { grab = 0; in_step = 0 }
	grab { sub(/^          /, ""); print; next }
	/^      - / { in_step = 0 }
	/^        id: target[[:space:]]*$/ { in_step = 1; hits++; next }
	in_step && /^        run: \|[[:space:]]*$/ { grab = 1; next }
	END { if (hits != 1) exit 3 }
' "$WF" >"$WORK/guard.sh" || cannot "the 'id: target' step does not appear exactly once in $WF"
[ -s "$WORK/guard.sh" ] || cannot "the 'id: target' step has no run block"

pasados=0
fallados=0
check() { # etiqueta esperado obtenido
	if [ "$2" = "$3" ]; then
		printf '  ok   %-64s %s\n' "$1" "$3"
		pasados=$((pasados + 1))
	else
		printf '  FAIL %-64s expected=%s got=%s\n' "$1" "$2" "$3"
		fallados=$((fallados + 1))
	fi
}

# guard <script> <repository_id> <ref> <confirm> [target_var] -> prints rc; outputs in $WORK/out, log in $WORK/log
guard() {
	: >"$WORK/out"
	(cd "$WORK" && env -i PATH="$PATH" REPOSITORY_ID="$2" REPOSITORY="owner/name-under-test" \
		REF="$3" CONFIRM="$4" DOCS_SITE_DEPLOY_TARGET="${5:-}" GITHUB_OUTPUT="$WORK/out" bash "$1") >"$WORK/log" 2>&1
	echo $?
}
outputs() { tr '\n' '|' <"$WORK/out"; }

PUBLIC=1268548683    # olivaresai/olivares: built-in public production target
PRIVATE_ID=9000000001 # synthetic private repository id (bound via DOCS_SITE_DEPLOY_TARGET)
STAGING_ID=9000000002 # synthetic secondary target id (bound via DOCS_SITE_DEPLOY_TARGET)
PRIVATE_TARGET="${PRIVATE_ID}:wrangler.jsonc:docs.olivares.ai"
STAGING_TARGET="${STAGING_ID}:wrangler.staging.jsonc:docs-staging.example.invalid"
MAIN=refs/heads/main
G="$WORK/guard.sh"

echo "== positive: built-in public repository and variable-bound private targets"
check "public Community id without variable -> exit 0" 0 "$(guard "$G" "$PUBLIC" "$MAIN" PUBLISH)"
check "public Community id -> production config and host" "config=wrangler.jsonc|host=docs.olivares.ai|" "$(outputs)"
check "private id with matching target variable -> exit 0" 0 "$(guard "$G" "$PRIVATE_ID" "$MAIN" PUBLISH "$PRIVATE_TARGET")"
check "private id -> production config and host" "config=wrangler.jsonc|host=docs.olivares.ai|" "$(outputs)"
check "secondary id with matching target variable -> exit 0" 0 "$(guard "$G" "$STAGING_ID" "$MAIN" PUBLISH "$STAGING_TARGET")"
check "secondary id -> secondary config and host" \
	"config=wrangler.staging.jsonc|host=docs-staging.example.invalid|" "$(outputs)"

echo "== negative: unmapped or variable-missing repository ids fail closed and emit no target"
for id in 1 "" "*" "$PRIVATE_ID" "$STAGING_ID" "${PUBLIC}9" "x$PUBLIC" "$PUBLIC;true"; do
	check "id '$id' without variable -> exit 1" 1 "$(guard "$G" "$id" "$MAIN" PUBLISH)"
	check "id '$id' without variable -> no outputs" "" "$(outputs)"
done
check "mismatched target variable id -> exit 1" 1 "$(guard "$G" "$STAGING_ID" "$MAIN" PUBLISH "$PRIVATE_TARGET")"
check "mismatched target variable id -> no outputs" "" "$(outputs)"
for bad in \
	"${PRIVATE_ID}:../evil.jsonc:docs.olivares.ai" \
	"${PRIVATE_ID}:wrangler.jsonc:bad/host" \
	"${PRIVATE_ID}:wrangler.jsonc:docs.olivares.ai:extra" \
	"${PRIVATE_ID}:wrangler.jsonc:docs.olivares.ai:" \
	":wrangler.jsonc:docs.olivares.ai" \
	"0:wrangler.jsonc:docs.olivares.ai"; do
	check "malformed target '$bad' -> exit 1" 1 "$(guard "$G" "$PRIVATE_ID" "$MAIN" PUBLISH "$bad")"
	check "malformed target '$bad' -> no outputs" "" "$(outputs)"
done
guard "$G" 1 "$MAIN" PUBLISH >/dev/null
grep -q 'has no docs deploy target' "$WORK/log" && d=si || d=no
check "unmapped refusal says why" si "$d"

echo "== negative: mapped repository, wrong ref"
for ref in refs/heads/feature refs/tags/v26.9.0 refs/heads/main2 ""; do
	check "secondary id, ref '$ref' -> exit 1" 1 "$(guard "$G" "$STAGING_ID" "$ref" PUBLISH "$STAGING_TARGET")"
	check "secondary id, ref '$ref' -> no outputs" "" "$(outputs)"
done
guard "$G" "$STAGING_ID" refs/heads/feature PUBLISH "$STAGING_TARGET" >/dev/null
grep -q 'publishes https://docs-staging.example.invalid and may only run from main' "$WORK/log" && d=si || d=no
check "ref refusal names the selected host" si "$d"

echo "== negative: mapped repository, confirmation not given exactly"
for c in "" publish "PUBLISH " PUBLISHED; do
	check "public id, confirm '$c' -> exit 1" 1 "$(guard "$G" "$PUBLIC" "$MAIN" "$c")"
	check "public id, confirm '$c' -> no outputs" "" "$(outputs)"
done

echo "== the selected public config really declares the selected host"
guard "$G" "$PUBLIC" "$MAIN" PUBLISH >/dev/null
cfg="$(sed -n 's/^config=//p' "$WORK/out")"
host="$(sed -n 's/^host=//p' "$WORK/out")"
if [ -r "$RAIZ/docs-site/$cfg" ] && grep -Fq "\"pattern\": \"$host/*\"" "$RAIZ/docs-site/$cfg"; then d=si; else d=no; fi
check "id $PUBLIC: docs-site/$cfg routes $host/*" si "$d"

echo "== wiring: the outputs reach the deploy and the live verification, after the guard"
n() { grep -n -F -- "$1" "$WF" | head -1 | cut -d: -f1; }
# The first step of the deploy job (the authorize job before it holds the dispatch confirmation).
deploy_job="$(n '  deploy:')"
first_step="$(awk -v from="$deploy_job" 'NR > from && /^      - / { print NR; exit }' "$WF")"
check "the guard is the deploy job's first step" "$((first_step + 1))" "$(n '        id: target')"
check "no secret is referenced before the guard's env ends" yes \
	"$([ "$(n 'secrets.')" -gt "$(n 'DOCS_SITE_DEPLOY_TARGET: ${{ vars.DOCS_SITE_DEPLOY_TARGET }}')" ] && echo yes || echo no)"
check "the guard block interpolates no expression" 0 "$(grep -c -F '${{' "$G")"
check "deploy passes the selected config" 1 \
	"$(grep -c -F 'wrangler deploy --cwd docs-site --config "${DOCS_WRANGLER_CONFIG}"' "$WF")"
check "no run line deploys without --config" 0 \
	"$(grep -E '^[[:space:]]*run:.*wrangler deploy' "$WF" | grep -c -v -- '--config')"
check "config output wired to credential message and deploy" 2 \
	"$(grep -c -F 'DOCS_WRANGLER_CONFIG: ${{ steps.target.outputs.config }}' "$WF")"
check "live verification checks the selected host" 1 \
	"$(grep -c -F 'check-docs-site-live.sh --host "${DOCS_HOST}"' "$WF")"
check "host output wired to credential message and live check" 2 \
	"$(grep -c -F 'DOCS_HOST: ${{ steps.target.outputs.host }}' "$WF")"
check "pin check still runs before the deploy" yes \
	"$([ "$(n 'run: node scripts/check-wrangler-pin.mjs')" -lt "$(n 'wrangler deploy --cwd docs-site')" ] && echo yes || echo no)"
check "deploys still serialize without cancelling" 1 "$(grep -c -E '^  cancel-in-progress: false$' "$WF")"
check "non-production unauth refusal check runs after deploy" yes \
	"$([ "$(n '        id: verify-unauth-refusal')" -gt "$(n 'wrangler deploy --cwd docs-site')" ] && echo yes || echo no)"
check "non-production unauth refusal check gates on non-production config" 1 \
	"$(grep -c -F "if: \${{ steps.target.outputs.config != 'wrangler.jsonc' }}" "$WF")"
check "non-production unauth refusal check targets the selected host" 1 \
	"$(grep -c -F 'TARGET_HOST: ${{ steps.target.outputs.host }}' "$WF")"

echo "== non-production unauthenticated refusal step: extracts and runs the real step"
awk '
	grab && $0 !~ /^          / && $0 !~ /^[[:space:]]*$/ { grab = 0; in_step = 0 }
	grab { sub(/^          /, ""); print; next }
	/^      - / { in_step = 0 }
	/^        id: verify-unauth-refusal[[:space:]]*$/ { in_step = 1; hits++; next }
	in_step && /^        run: \|[[:space:]]*$/ { grab = 1; next }
	END { if (hits != 1) exit 3 }
' "$WF" >"$WORK/unauth.sh" || cannot "the 'id: verify-unauth-refusal' step does not appear exactly once in $WF"
[ -s "$WORK/unauth.sh" ] || cannot "the 'id: verify-unauth-refusal' step has no run block"
mkdir -p "$WORK/bin"
cat >"$WORK/bin/curl" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "${FAKE_CURL_REPLY:?}"
STUB
chmod +x "$WORK/bin/curl"
run_unauth() {
	(cd "$WORK" && env -i PATH="$WORK/bin:$PATH" TARGET_HOST="docs-staging.example.invalid" \
		FAKE_CURL_REPLY="$1" bash "$WORK/unauth.sh") >"$WORK/unauth.log" 2>&1
	echo $?
}
check "unauth refusal accepts HTTP 401" 0 "$(run_unauth "401 ")"
check "unauth refusal accepts HTTP 403" 0 "$(run_unauth "403 ")"
check "unauth refusal accepts Cloudflare Access HTTPS sign-in redirect" 0 \
	"$(run_unauth "302 https://team.cloudflareaccess.com/cdn-cgi/access/login")"
check "unauth refusal fails on HTTP 200 (exposed docs)" 1 "$(run_unauth "200 ")"
check "unauth refusal fails on HTTP 404" 1 "$(run_unauth "404 ")"
check "unauth refusal fails on HTTP 000" 1 "$(run_unauth "000 ")"
check "unauth refusal fails on non-Access redirect" 1 \
	"$(run_unauth "302 https://docs-staging.example.invalid/start/")"
check "unauth refusal fails on plaintext HTTP Access redirect" 1 \
	"$(run_unauth "302 http://team.cloudflareaccess.com/cdn-cgi/access/login")"
check "unauth refusal fails on spoofed userinfo redirect" 1 \
	"$(run_unauth "302 https://evil@team.cloudflareaccess.com/cdn-cgi/access/login")"

echo "== control: the test notices a missing built-in public row or dropped id equality"
grep -v -F "$PUBLIC)" "$G" >"$WORK/mutant.sh"
check "mutant without the public row refuses the public id" 1 "$(guard "$WORK/mutant.sh" "$PUBLIC" "$MAIN" PUBLISH)"
grep -v -F 'target_id}" = "${REPOSITORY_ID}' "$G" >"$WORK/mutant-id.sh"
check "mutant without id equality admits mismatched id (proves guard is load-bearing)" 0 "$(guard "$WORK/mutant-id.sh" "$STAGING_ID" "$MAIN" PUBLISH "$PRIVATE_TARGET")"

echo "test-docs-site-deploy-target: $pasados passed, $fallados failed"
[ "$fallados" -eq 0 ] || exit 1
exit 0
