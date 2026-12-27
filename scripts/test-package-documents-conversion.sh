#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Package-level proof for offline document conversion on .deb installations:
#   1. Installs a baseline 1.0.5 .deb (no olivares-documents), confirming CSV attachment returns 422
#      (the defect that fails on main / 1.0.5).
#   2. Upgrades 1.0.5 -> fixed build via an APT repository (`apt-get install --only-upgrade olivares`),
#      verifying Recommends automatically installs olivares-documents and existing data keeps working.
#   3. Attaches a CSV and a PDF via POST /v1/m/sessions/runs/{ref}/attachments (HTTP 201) and converts
#      both with `olivares files convert`, verifying Settings > Modules reports documents running.
#   4. Removes olivares-documents, verifying /usr/lib/olivares/markitdown is gone, /v1/console/modules
#      reports documents unavailable (running: false), /v1/server-info reports document_conversion_unavailable,
#      and CSV upload returns HTTP 422 naming olivares-documents.
#   5. Purges olivares and verifies nothing remains under /usr/lib/olivares/markitdown.
#
# Usage:
#   test-package-documents-conversion.sh --fixed-dir ABS_DIR [--from-deb ABS_1_0_5_DEB] [--image debian:13]
set -euo pipefail
export LC_ALL=C

from_deb="" fixed_dir="" image="debian:13"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --from-deb) from_deb="${2:-}"; shift 2 ;;
    --fixed-dir) fixed_dir="${2:-}"; shift 2 ;;
    --image) image="${2:-}"; shift 2 ;;
    *) echo "usage: $0 --fixed-dir ABS_DIR [--from-deb ABS_DEB] [--image IMG]" >&2; exit 2 ;;
  esac
done
[[ -d "$fixed_dir" ]] || { echo "missing --fixed-dir" >&2; exit 2; }
[[ -z "$from_deb" || -f "$from_deb" ]] || { echo "missing --from-deb file: $from_deb" >&2; exit 2; }
engine="${OLIVARES_CONTAINER_ENGINE:-$(command -v docker || command -v podman || :)}"
[[ -n "$engine" ]] || { echo "docker or podman is required" >&2; exit 2; }

root="$(cd -- "$(dirname -- "$0")/.." && pwd)"
seccomp="$root/deploy/seccomp/olivares-sessions.json"
[[ -f "$seccomp" ]] || { echo "missing seccomp profile: $seccomp" >&2; exit 2; }

cname="olv-doc-deb-$$"
trap '"$engine" rm -f "$cname" >/dev/null 2>&1 || true' EXIT

from_mount=()
if [[ -n "$from_deb" ]]; then
  from_mount=(-v "$(realpath "$from_deb"):/from/olivares_1.0.5.deb:ro")
fi

"$engine" run --rm --name "$cname" --memory=2g --memory-swap=2g \
  --security-opt no-new-privileges \
  --security-opt "seccomp=$seccomp" \
  --security-opt systempaths=unconfined \
  "${from_mount[@]}" \
  -v "$(realpath "$fixed_dir"):/fixed:ro" \
  "$image" bash -euo pipefail -c '
export DEBIAN_FRONTEND=noninteractive
apt-get -qq update
apt-get -qq install -y --no-install-recommends ca-certificates curl jq dpkg-dev >/dev/null

mkdir -p /tmp/aptrepo
cp /fixed/olivares_*_linux_amd64.deb /fixed/olivares-documents_*_linux_amd64.deb /tmp/aptrepo/
(cd /tmp/aptrepo && dpkg-scanpackages -m . > Packages)
echo "deb [trusted=yes] file:/tmp/aptrepo ./" > /etc/apt/sources.list.d/olivares-fixed.list
apt-get -qq update

if [ -f /from/olivares_1.0.5.deb ]; then
  # Stage 1: Install published 1.0.5 .deb (proves defect reproduces on main / 1.0.5)
  echo "=== Stage 1: Install 1.0.5 .deb ==="
  apt-get -qq install -y /from/olivares_1.0.5.deb >/dev/null
else
  # Fresh install via APT repository (proves Recommends installs olivares-documents)
  echo "=== Stage 1: Fresh install olivares from fixed APT repository ==="
  apt-get -qq install -y olivares >/dev/null
  dpkg-query -W -f="\${Status}\n" olivares-documents | grep -qx "install ok installed"
fi
olivares version
mkdir -p /var/lib/olivares /srv/work
chown -R olivares:olivares /var/lib/olivares /srv/work
cat > /usr/local/bin/claude <<'\''STUB'\''
#!/bin/sh
if [ "$1" = auth ] && [ "$2" = status ]; then echo "{\"loggedIn\":true,\"authMethod\":\"claude.ai\",\"email\":\"admin@doc.test\"}"; exit 0; fi
echo "{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"s1\",\"cwd\":\"$PWD\"}"
while IFS= read -r line; do
  case $line in *"\"subtype\":\"initialize\""*)
    id=${line#*"\"request_id\":\""}
    echo "{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"${id%%\"*}\",\"response\":{\"commands\":[]}}}"; continue;;
  esac
  echo "{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"result\":\"ok\",\"session_id\":\"s1\"}"; done
STUB
chmod 0755 /usr/local/bin/claude

start_engine() {
  su -s /bin/sh olivares -c "nohup /usr/bin/olivares serve --data-dir /var/lib/olivares --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444 >/tmp/olivares.log 2>&1 & echo \$! > /tmp/olivares.pid"
  for _ in $(seq 1 60); do
    if curl -fsSk -o /dev/null https://127.0.0.1:8443/readyz 2>/dev/null; then return 0; fi
    sleep 1
  done
  cat /tmp/olivares.log >&2
  return 1
}
stop_engine() {
  if [ -s /tmp/olivares.pid ]; then
    kill "$(cat /tmp/olivares.pid)" 2>/dev/null || true
    for _ in $(seq 1 20); do
      kill -0 "$(cat /tmp/olivares.pid)" 2>/dev/null || break
      sleep 0.5
    done
    rm -f /tmp/olivares.pid
  fi
}
trap stop_engine EXIT

start_engine
setup_tok=$(su -s /bin/sh olivares -c "/usr/bin/olivares first-boot --new-token --data-dir /var/lib/olivares" 2>&1 | grep -oE "olst_[A-Z2-7]+" | head -1)
setup_resp=$(curl -sSk -w "\n%{http_code}" -X POST https://127.0.0.1:8443/v1/setup \
  -H "Content-Type: application/json" \
  -d "{\"token\":\"$setup_tok\",\"email\":\"admin@doc.test\",\"password\":\"DocTestPass123!\",\"organization\":\"DocOrg\",\"display_name\":\"Doc Admin\",\"backup_key_saved\":true}")
setup_code="${setup_resp##*$'\''\n'\''}"
setup_body="${setup_resp%$'\''\n'\''*}"
[ "$setup_code" = "200" ] || [ "$setup_code" = "201" ] || { echo "FAIL /v1/setup HTTP $setup_code: $setup_body" >&2; exit 1; }
token=$(curl -fsSk -X POST https://127.0.0.1:8443/v1/auth/login \
  -H "Content-Type: application/json" \
  -d "{\"email\":\"admin@doc.test\",\"password\":\"DocTestPass123!\"}" | jq -r ".token")
tenant=$(curl -fsSk https://127.0.0.1:8443/v1/auth/whoami \
  -H "Authorization: Bearer $token" | jq -r ".grants[0].tenant // .grants[0].tenant_id")
ws_ref=$(curl -fsSk -X POST https://127.0.0.1:8443/v1/m/sessions/workspaces \
  -H "Authorization: Bearer $token" -H "X-Olivares-Tenant: $tenant" -H "Content-Type: application/json" \
  -d "{\"name\":\"work\",\"root_path\":\"/srv/work\",\"mount_mode\":\"rw\",\"dlp_mode\":\"off\"}" | jq -r ".workspace_ref // .ref // .id")
prof_resp=$(curl -sSk -w "\n%{http_code}" -X POST https://127.0.0.1:8443/v1/m/sessions/provider-profiles \
  -H "Authorization: Bearer $token" -H "X-Olivares-Tenant: $tenant" -H "Content-Type: application/json" \
  -d "{\"driver\":\"claude\",\"config_home\":\"\",\"user_home\":\"\",\"display_name\":\"doc-test\",\"auth_source\":\"provider_account_home\"}")
prof_code="${prof_resp##*$'\''\n'\''}"
prof_body="${prof_resp%$'\''\n'\''*}"
[ "$prof_code" = "200" ] || [ "$prof_code" = "201" ] || { echo "FAIL /v1/m/sessions/provider-profiles HTTP $prof_code: $prof_body" >&2; exit 1; }
prof_ref=$(printf "%s" "$prof_body" | jq -r ".profile_ref // .ref // .id")
run_resp=$(curl -sSk -w "\n%{http_code}" -X POST https://127.0.0.1:8443/v1/m/sessions/runs \
  -H "Authorization: Bearer $token" -H "X-Olivares-Tenant: $tenant" -H "Content-Type: application/json" \
  -d "{\"workspace_ref\":\"$ws_ref\",\"provider_profile_ref\":\"$prof_ref\",\"transport\":\"stream-json\",\"permission_mode\":\"default\",\"name\":\"doc105\"}")
run_code="${run_resp##*$'\''\n'\''}"
run_body="${run_resp%$'\''\n'\''*}"
[ "$run_code" = "200" ] || [ "$run_code" = "201" ] || { echo "FAIL /v1/m/sessions/runs HTTP $run_code: $run_body" >&2; exit 1; }
run_ref=$(printf "%s" "$run_body" | jq -r ".run_ref // .ref")

csv_b64=$(printf "item,amount\nalpha,42\n" | base64 -w0)
if [ -f /from/olivares_1.0.5.deb ]; then
  code_105=$(curl -sSk -o /tmp/att105.json -w "%{http_code}" -X POST "https://127.0.0.1:8443/v1/m/sessions/runs/$run_ref/attachments" \
    -H "Authorization: Bearer $token" -H "X-Olivares-Tenant: $tenant" -H "Content-Type: application/json" \
    -d "{\"media_type\":\"text/csv\",\"data\":\"$csv_b64\"}")
  echo "1.0.5 CSV attach HTTP $code_105: $(cat /tmp/att105.json)"
  [ "$code_105" = "422" ] || { echo "FAIL: expected 1.0.5 CSV attach to fail 422, got $code_105" >&2; exit 1; }
  curl -sSk -X POST -d "{}" "https://127.0.0.1:8443/v1/m/sessions/runs/$run_ref/stop" \
    -H "Authorization: Bearer $token" -H "X-Olivares-Tenant: $tenant" >/dev/null || true
  stop_engine

  # Stage 2: Upgrade 1.0.5 -> fixed build via local APT repository (documented command)
  echo "=== Stage 2: Upgrade 1.0.5 -> fixed build via APT repository ==="
  apt-get -qq install -y --only-upgrade olivares
  dpkg-query -W -f="\${Status}\n" olivares-documents | grep -qx "install ok installed"
  test -x /usr/lib/olivares/markitdown/bin/python3
  test -f /usr/share/doc/olivares-documents/third-party/python-wheels/MANIFEST.tsv
  echo "Upgraded packages: $(dpkg-query -W -f="\${Package}=\${Version} " olivares olivares-documents)"

  start_engine
  # Existing credentials, workspace, and profile from 1.0.5 still work after upgrade
  token=$(curl -fsSk -X POST https://127.0.0.1:8443/v1/auth/login \
    -H "Content-Type: application/json" \
    -d "{\"email\":\"admin@doc.test\",\"password\":\"DocTestPass123!\"}" | jq -r ".token")
else
  curl -sSk -X POST -d "{}" "https://127.0.0.1:8443/v1/m/sessions/runs/$run_ref/stop" \
    -H "Authorization: Bearer $token" -H "X-Olivares-Tenant: $tenant" >/dev/null || true
  test -x /usr/lib/olivares/markitdown/bin/python3
  test -f /usr/share/doc/olivares-documents/third-party/python-wheels/MANIFEST.tsv
  test -f /usr/share/doc/olivares-documents/olivares-documents.spdx.json
fi
mod_doc=$(curl -fsSk https://127.0.0.1:8443/v1/console/modules \
  -H "Authorization: Bearer $token" -H "X-Olivares-Tenant: $tenant" | jq -c ".modules[] | select(.name==\"documents\")")
echo "Fixed /v1/console/modules documents: $mod_doc"
printf "%s" "$mod_doc" | jq -e ".selected == true and .running == true and (.unavailable_reason // \"\") == \"\" and (.unavailable_code // \"\") == \"\"" >/dev/null
sinfo=$(curl -fsSk https://127.0.0.1:8443/v1/server-info)
printf "%s" "$sinfo" | jq -e "(.document_conversion_unavailable // false) == false" >/dev/null

# Stage 3: Attach CSV + PDF -> HTTP 201, plus CLI conversion
echo "=== Stage 3: Attach CSV and PDF on fixed build ==="
run_resp2=$(curl -sSk -w "\n%{http_code}" -X POST https://127.0.0.1:8443/v1/m/sessions/runs \
  -H "Authorization: Bearer $token" -H "X-Olivares-Tenant: $tenant" -H "Content-Type: application/json" \
  -d "{\"workspace_ref\":\"$ws_ref\",\"provider_profile_ref\":\"$prof_ref\",\"transport\":\"stream-json\",\"permission_mode\":\"default\",\"name\":\"doc106\"}")
run_code2="${run_resp2##*$'\''\n'\''}"
run_body2="${run_resp2%$'\''\n'\''*}"
[ "$run_code2" = "200" ] || [ "$run_code2" = "201" ] || { echo "FAIL upgraded /v1/m/sessions/runs HTTP $run_code2: $run_body2" >&2; exit 1; }
run_ref=$(printf "%s" "$run_body2" | jq -r ".run_ref // .ref")
code_csv=$(curl -sSk -o /tmp/att_csv.json -w "%{http_code}" -X POST "https://127.0.0.1:8443/v1/m/sessions/runs/$run_ref/attachments" \
  -H "Authorization: Bearer $token" -H "X-Olivares-Tenant: $tenant" -H "Content-Type: application/json" \
  -d "{\"media_type\":\"text/csv\",\"data\":\"$csv_b64\"}")
echo "Fixed CSV attach HTTP $code_csv: $(cat /tmp/att_csv.json)"
[ "$code_csv" = "201" ]

pdf_b64=$(printf "%s" "%PDF-1.4
1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj
2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj
3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 100]/Resources<</Font<</F1 4 0 R>>>>/Contents 5 0 R>>endobj
4 0 obj<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>endobj
5 0 obj<</Length 44>>stream
BT /F1 12 Tf 20 50 Td (Invoice Total 42) Tj ET
endstream
endobj
xref
0 6
0000000000 65535 f 
0000000009 00000 n 
0000000056 00000 n 
0000000111 00000 n 
0000000229 00000 n 
0000000297 00000 n 
trailer<</Size 6/Root 1 0 R>>
startxref
390
%%EOF
" | base64 -w0)
code_pdf=$(curl -sSk -o /tmp/att_pdf.json -w "%{http_code}" -X POST "https://127.0.0.1:8443/v1/m/sessions/runs/$run_ref/attachments" \
  -H "Authorization: Bearer $token" -H "X-Olivares-Tenant: $tenant" -H "Content-Type: application/json" \
  -d "{\"media_type\":\"application/pdf\",\"data\":\"$pdf_b64\"}")
echo "Fixed PDF attach HTTP $code_pdf: $(cat /tmp/att_pdf.json)"
[ "$code_pdf" = "201" ]

printf "item,amount\nalpha,42\n" > /tmp/sample.csv
printf "%s" "$pdf_b64" | base64 -d > /tmp/sample.pdf
olivares files convert /tmp/sample.csv
olivares files convert /tmp/sample.pdf
grep -q "alpha" /tmp/sample.csv.md && grep -q "42" /tmp/sample.csv.md
grep -q "Invoice Total 42" /tmp/sample.pdf.md
echo "CLI convert CSV + PDF: OK"

# Stage 4: Remove olivares-documents -> clean removal + truthful unavailability
echo "=== Stage 4: Remove olivares-documents -> truthful status & 422 ==="
apt-get -qq remove -y olivares-documents >/dev/null
[ ! -e /usr/lib/olivares/markitdown ] || { echo "FAIL: /usr/lib/olivares/markitdown remained after remove" >&2; exit 1; }
mod_unavail=$(curl -fsSk https://127.0.0.1:8443/v1/console/modules \
  -H "Authorization: Bearer $token" -H "X-Olivares-Tenant: $tenant" | jq -c ".modules[] | select(.name==\"documents\")")
echo "Without converter /v1/console/modules documents: $mod_unavail"
printf "%s" "$mod_unavail" | jq -e ".selected == true and .running == false and .unavailable_code == \"converter_missing\" and (.unavailable_reason | contains(\"olivares-documents\"))" >/dev/null
sinfo_unavail=$(curl -fsSk https://127.0.0.1:8443/v1/server-info)
printf "%s" "$sinfo_unavail" | jq -e ".document_conversion_unavailable == true and .document_conversion_unavailable_code == \"converter_missing\" and (has(\"document_conversion_unavailable_reason\") | not)" >/dev/null
code_422=$(curl -sSk -o /tmp/att_422.json -w "%{http_code}" -X POST "https://127.0.0.1:8443/v1/m/sessions/runs/$run_ref/attachments" \
  -H "Authorization: Bearer $token" -H "X-Olivares-Tenant: $tenant" -H "Content-Type: application/json" \
  -d "{\"media_type\":\"text/csv\",\"data\":\"$csv_b64\"}")
echo "Without converter CSV attach HTTP $code_422: $(cat /tmp/att_422.json)"
[ "$code_422" = "422" ]
grep -q "olivares-documents" /tmp/att_422.json

# Stage 5: Remove olivares cleanly
echo "=== Stage 5: Purge olivares ==="
stop_engine
apt-get -qq purge -y olivares >/dev/null
[ ! -e /usr/lib/olivares/markitdown ]
echo "PASS: all 5 Debian package document conversion stages succeeded"
'
