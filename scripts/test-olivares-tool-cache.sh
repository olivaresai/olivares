#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Unit tests for .github/actions/olivares-tool-cache/install.sh (go-tool mode)
# and action.yml (task=false skip & version verification), using throwaway stub
# binaries with zero network access and zero real Go compilation.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
INSTALL="$ROOT/.github/actions/olivares-tool-cache/install.sh"
ACTION="$ROOT/.github/actions/olivares-tool-cache/action.yml"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/olivares-tool-cache-test.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT

pass=0
fail=0
check() {
  if [ "$2" -eq 0 ]; then
    pass=$((pass + 1))
    printf '  ok    %s\n' "$1"
  else
    fail=$((fail + 1))
    printf '  FAIL  %s\n' "$1"
  fi
}

make_stub() {
  local dest="$1"
  local expected_flag="$2"
  local output="$3"
  local rc="${4:-0}"
  mkdir -p "$(dirname "$dest")"
  cat > "$dest" <<EOF
#!/usr/bin/env bash
if [[ "\${1:-}" == "${expected_flag}" ]]; then
  echo "${output}"
  exit ${rc}
fi
exit 2
EOF
  chmod 0755 "$dest"
}

# 1. Dir layout in OLIVARES_CI_TOOLS_DIR with valid .sha256 sidecar succeeds.
T1="$WORK/t1"
mkdir -p "$T1/ci-tools" "$T1/temp" "$T1/cache"
: > "$T1/github_path"
make_stub "$T1/ci-tools/golangci-lint-v2.16.0/golangci-lint" "--version" "golangci-lint has version 2.16.0"
sha256sum "$T1/ci-tools/golangci-lint-v2.16.0/golangci-lint" | cut -c1-64 \
  > "$T1/ci-tools/golangci-lint-v2.16.0/golangci-lint.sha256"
out1="$(RUNNER_TEMP="$T1/temp" RUNNER_TOOL_CACHE="$T1/cache" GITHUB_PATH="$T1/github_path" \
  OLIVARES_CI_TOOLS_DIR="$T1/ci-tools" bash "$INSTALL" go-tool golangci-lint 2>&1)"
rc=$?
job_dir1="$(cat "$T1/github_path")"
ok=1
if [ "$rc" -eq 0 ] &&
   grep -Fq "sha256 verified" <<< "$out1" &&
   [ -x "$job_dir1/golangci-lint" ] &&
   [ "$(stat -c '%a' "$job_dir1")" = "700" ] &&
   "$job_dir1/golangci-lint" --version | grep -Fq "2.16.0"; then
  ok=0
fi
check "dir layout in OLIVARES_CI_TOOLS_DIR with valid .sha256 succeeds" "$ok"

# 2. File layout in OLIVARES_CI_TOOLS_DIR (host-provisioned, no sidecar) succeeds.
T2="$WORK/t2"
mkdir -p "$T2/ci-tools" "$T2/temp" "$T2/cache"
: > "$T2/github_path"
make_stub "$T2/ci-tools/actionlint-v1.7.10" "-version" "1.7.10"
out2="$(RUNNER_TEMP="$T2/temp" RUNNER_TOOL_CACHE="$T2/cache" GITHUB_PATH="$T2/github_path" \
  OLIVARES_CI_TOOLS_DIR="$T2/ci-tools" bash "$INSTALL" go-tool actionlint 2>&1)"
rc=$?
job_dir2="$(cat "$T2/github_path")"
ok=1
if [ "$rc" -eq 0 ] &&
   grep -Fq "host-provisioned, no sidecar" <<< "$out2" &&
   [ -x "$job_dir2/actionlint" ] &&
   "$job_dir2/actionlint" -version | grep -Fq "1.7.10"; then
  ok=0
fi
check "file layout in OLIVARES_CI_TOOLS_DIR without sidecar succeeds" "$ok"

# 3. Unknown go-tool fails closed.
T3="$WORK/t3"
mkdir -p "$T3/temp" "$T3/cache"
: > "$T3/github_path"
set +e
out3="$(RUNNER_TEMP="$T3/temp" RUNNER_TOOL_CACHE="$T3/cache" GITHUB_PATH="$T3/github_path" \
  bash "$INSTALL" go-tool ../../evil-tool 2>&1)"
rc=$?
set -e
ok=1
if [ "$rc" -ne 0 ] && grep -Fq "unknown go-tool" <<< "$out3" && [ ! -s "$T3/github_path" ]; then
  ok=0
fi
check "unknown go-tool fails closed" "$ok"

# 4. Digest verification failure in OLIVARES_CI_TOOLS_DIR fails closed.
T4="$WORK/t4"
mkdir -p "$T4/ci-tools" "$T4/temp" "$T4/cache"
: > "$T4/github_path"
make_stub "$T4/ci-tools/buf-v1.50.0/buf" "--version" "1.50.0"
printf '%064d\n' 0 > "$T4/ci-tools/buf-v1.50.0/buf.sha256"
set +e
out4="$(RUNNER_TEMP="$T4/temp" RUNNER_TOOL_CACHE="$T4/cache" GITHUB_PATH="$T4/github_path" \
  OLIVARES_CI_TOOLS_DIR="$T4/ci-tools" bash "$INSTALL" go-tool buf 2>&1)"
rc=$?
set -e
ok=1
if [ "$rc" -ne 0 ] && grep -Fq "sha256 mismatch" <<< "$out4" && [ ! -s "$T4/github_path" ]; then
  ok=0
fi
check "digest mismatch in OLIVARES_CI_TOOLS_DIR fails closed" "$ok"

# 5. World-writable binary in OLIVARES_CI_TOOLS_DIR fails closed.
T5="$WORK/t5"
mkdir -p "$T5/ci-tools" "$T5/temp" "$T5/cache"
: > "$T5/github_path"
make_stub "$T5/ci-tools/gosec-v2.28.0" "--version" "Version: 2.28.0"
chmod 0777 "$T5/ci-tools/gosec-v2.28.0"
set +e
out5="$(RUNNER_TEMP="$T5/temp" RUNNER_TOOL_CACHE="$T5/cache" GITHUB_PATH="$T5/github_path" \
  OLIVARES_CI_TOOLS_DIR="$T5/ci-tools" bash "$INSTALL" go-tool gosec 2>&1)"
rc=$?
set -e
ok=1
if [ "$rc" -ne 0 ] && grep -Fq "world-writable" <<< "$out5" && [ ! -s "$T5/github_path" ]; then
  ok=0
fi
check "world-writable binary in OLIVARES_CI_TOOLS_DIR fails closed" "$ok"

# Stub `go` binary for RUNNER_TOOL_CACHE tests (never compiles anything).
FAKE_GO_BIN="$WORK/fake-go-bin"
mkdir -p "$FAKE_GO_BIN"
cat > "$FAKE_GO_BIN/go" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "env" && "${2:-}" == "GOVERSION" ]]; then
  echo "go1.26.12"
  exit 0
fi
if [[ "${1:-}" == "install" ]]; then
  cat > "${GOBIN}/govulncheck" <<'STUB'
#!/usr/bin/env bash
if [[ "${1:-}" == "-version" ]]; then
  echo "fresh-built-govulncheck v1.3.0"
  exit 0
fi
exit 2
STUB
  chmod 0755 "${GOBIN}/govulncheck"
  exit 0
fi
exit 1
EOF
chmod 0755 "$FAKE_GO_BIN/go"

# 6. Unverified binary in RUNNER_TOOL_CACHE (missing .sha256 sidecar) fails closed.
T6="$WORK/t6"
mkdir -p "$T6/empty-ci-tools" "$T6/temp" "$T6/cache/olivares/go-tools/govulncheck/v1.3.0/go1.26.12"
: > "$T6/github_path"
make_stub "$T6/cache/olivares/go-tools/govulncheck/v1.3.0/go1.26.12/govulncheck" "-version" "cached-govulncheck"
set +e
out6="$(PATH="$FAKE_GO_BIN:$PATH" RUNNER_ENVIRONMENT="self-hosted" RUNNER_TEMP="$T6/temp" \
  RUNNER_TOOL_CACHE="$T6/cache" GITHUB_PATH="$T6/github_path" OLIVARES_CI_TOOLS_DIR="$T6/empty-ci-tools" \
  bash "$INSTALL" go-tool govulncheck 2>&1)"
rc=$?
set -e
ok=1
if [ "$rc" -ne 0 ] && grep -Fq "lacks required" <<< "$out6" && [ ! -s "$T6/github_path" ]; then
  ok=0
fi
check "RUNNER_TOOL_CACHE binary without .sha256 sidecar fails closed" "$ok"

# 7. Tampered binary in RUNNER_TOOL_CACHE (mismatched .sha256 sidecar) fails closed.
printf '%064d\n' 0 > "$T6/cache/olivares/go-tools/govulncheck/v1.3.0/go1.26.12/govulncheck.sha256"
set +e
out7="$(PATH="$FAKE_GO_BIN:$PATH" RUNNER_ENVIRONMENT="self-hosted" RUNNER_TEMP="$T6/temp" \
  RUNNER_TOOL_CACHE="$T6/cache" GITHUB_PATH="$T6/github_path" OLIVARES_CI_TOOLS_DIR="$T6/empty-ci-tools" \
  bash "$INSTALL" go-tool govulncheck 2>&1)"
rc=$?
set -e
ok=1
if [ "$rc" -ne 0 ] && grep -Fq "sha256 mismatch" <<< "$out7" && [ ! -s "$T6/github_path" ]; then
  ok=0
fi
check "RUNNER_TOOL_CACHE binary with mismatched .sha256 fails closed" "$ok"

# 8. Verified binary in RUNNER_TOOL_CACHE succeeds on trusted self-hosted runner.
sha256sum "$T6/cache/olivares/go-tools/govulncheck/v1.3.0/go1.26.12/govulncheck" | cut -c1-64 \
  > "$T6/cache/olivares/go-tools/govulncheck/v1.3.0/go1.26.12/govulncheck.sha256"
out8="$(PATH="$FAKE_GO_BIN:$PATH" RUNNER_ENVIRONMENT="self-hosted" RUNNER_TEMP="$T6/temp" \
  RUNNER_TOOL_CACHE="$T6/cache" GITHUB_PATH="$T6/github_path" OLIVARES_CI_TOOLS_DIR="$T6/empty-ci-tools" \
  bash "$INSTALL" go-tool govulncheck 2>&1)"
rc=$?
job_dir8="$(cat "$T6/github_path")"
ok=1
if [ "$rc" -eq 0 ] &&
   grep -Fq "reused from" <<< "$out8" &&
   grep -Fq "sha256 verified" <<< "$out8" &&
   "$job_dir8/govulncheck" -version | grep -Fq "cached-govulncheck"; then
  ok=0
fi
check "verified RUNNER_TOOL_CACHE binary reused on self-hosted runner" "$ok"

# 9. RUNNER_ENVIRONMENT=github-hosted ignores RUNNER_TOOL_CACHE and builds into job-private staging.
T9="$WORK/t9"
mkdir -p "$T9/empty-ci-tools" "$T9/temp"
: > "$T9/github_path"
out9="$(PATH="$FAKE_GO_BIN:$PATH" RUNNER_ENVIRONMENT="github-hosted" RUNNER_TEMP="$T9/temp" \
  RUNNER_TOOL_CACHE="$T6/cache" GITHUB_PATH="$T9/github_path" OLIVARES_CI_TOOLS_DIR="$T9/empty-ci-tools" \
  bash "$INSTALL" go-tool govulncheck 2>&1)"
rc=$?
job_dir9="$(cat "$T9/github_path")"
ok=1
if [ "$rc" -eq 0 ] &&
   grep -Fq "github-hosted" <<< "$out9" &&
   ! grep -Fq "reused from" <<< "$out9" &&
   "$job_dir9/govulncheck" -version | grep -Fq "fresh-built-govulncheck"; then
  ok=0
fi
check "github-hosted runner does not reuse RUNNER_TOOL_CACHE for go-tool" "$ok"

# 10. Non-executing / failing version sanity check fails closed.
T10="$WORK/t10"
mkdir -p "$T10/ci-tools" "$T10/temp" "$T10/cache"
: > "$T10/github_path"
make_stub "$T10/ci-tools/protoc-gen-go-v1.36.10" "--version" "broken" 1
set +e
out10="$(RUNNER_TEMP="$T10/temp" RUNNER_TOOL_CACHE="$T10/cache" GITHUB_PATH="$T10/github_path" \
  OLIVARES_CI_TOOLS_DIR="$T10/ci-tools" bash "$INSTALL" go-tool protoc-gen-go 2>&1)"
rc=$?
set -e
ok=1
if [ "$rc" -ne 0 ] && grep -Fq "sanity check" <<< "$out10" && [ ! -s "$T10/github_path" ]; then
  ok=0
fi
check "failing version sanity check fails closed" "$ok"

# 11. action.yml task=false skip contract and verification step behavior without task on PATH.
ok=1
if grep -Fq "if: \${{ inputs.task == 'true' }}" "$ACTION" &&
   grep -Fq 'INSTALL_TASK: ${{ inputs.task }}' "$ACTION" &&
   grep -Fq 'if [[ "$INSTALL_TASK" == "true" ]]; then' "$ACTION"; then
  # Run the verification logic with task=false and a PATH that has golangci-lint but NO task.
  T11_PATH="$job_dir1:/usr/bin:/bin"
  if env -i PATH="$T11_PATH" INSTALL_TASK="false" INSTALL_GITLEAKS="false" INSTALL_GO_TOOLS="golangci-lint" \
     bash -euo pipefail -c '
       if [[ "$INSTALL_TASK" == "true" ]]; then
         command -v task >/dev/null || exit 1
         task --version >/dev/null
       fi
       if [[ -n "$INSTALL_GO_TOOLS" ]]; then
         IFS=$'\'' ,\t\n'\'' read -r -a tools <<< "$INSTALL_GO_TOOLS"
         for tool in "${tools[@]}"; do
           [[ -n "$tool" ]] || continue
           command -v "$tool" >/dev/null || exit 1
           "$tool" --version >/dev/null
         done
       fi
     '; then
    ok=0
  fi
fi
check "action.yml task=false skips go-task install and PATH check" "$ok"

# 12. Cold self-hosted install publishes binary + matching .sha256 sidecar, and a second run reuses it.
T12="$WORK/t12"
mkdir -p "$T12/empty-ci-tools" "$T12/temp1" "$T12/temp2" "$T12/cache"
: > "$T12/github_path1"
: > "$T12/github_path2"
out12a="$(PATH="$FAKE_GO_BIN:$PATH" RUNNER_ENVIRONMENT="self-hosted" RUNNER_TEMP="$T12/temp1" \
  RUNNER_TOOL_CACHE="$T12/cache" GITHUB_PATH="$T12/github_path1" OLIVARES_CI_TOOLS_DIR="$T12/empty-ci-tools" \
  bash "$INSTALL" go-tool govulncheck 2>&1)"
rc12a=$?
cache_bin12="$T12/cache/olivares/go-tools/govulncheck/v1.3.0/go1.26.12/govulncheck"
cache_sha12="${cache_bin12}.sha256"
out12b="$(PATH="$FAKE_GO_BIN:$PATH" RUNNER_ENVIRONMENT="self-hosted" RUNNER_TEMP="$T12/temp2" \
  RUNNER_TOOL_CACHE="$T12/cache" GITHUB_PATH="$T12/github_path2" OLIVARES_CI_TOOLS_DIR="$T12/empty-ci-tools" \
  bash "$INSTALL" go-tool govulncheck 2>&1)"
rc12b=$?
ok=1
if [ "$rc12a" -eq 0 ] && [ "$rc12b" -eq 0 ] &&
   [ -x "$cache_bin12" ] && [ -s "$cache_sha12" ] &&
   [ "$(sha256sum "$cache_bin12" | cut -c1-64)" = "$(tr -d '[:space:]' < "$cache_sha12")" ] &&
   grep -Fq "published to" <<< "$out12a" &&
   grep -Fq "reused from" <<< "$out12b" &&
   grep -Fq "sha256 verified" <<< "$out12b"; then
  ok=0
fi
check "cold self-hosted install publishes verified binary and second run reuses it" "$ok"

echo "olivares-tool-cache: ${pass} passed, ${fail} failed"
[ "$fail" -eq 0 ] || exit 1
