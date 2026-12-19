#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Unit tests for scripts/ci-community-golangci-lint.sh using a throwaway exported
# tree and a recording stand-in golangci-lint binary (no real Go compilation).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPT="$ROOT/scripts/ci-community-golangci-lint.sh"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/olivares-comm-gcl.XXXXXX")"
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

COMM="$WORK/community"
mkdir -p "$COMM/.github/linters" "$COMM/core/api" "$COMM/sdk/plugin/sub" "$COMM/sdk/util"
cat > "$COMM/go.work" <<'EOF'
go 1.26.12
use (
	./core
	./sdk
	./sdk/plugin
)
EOF
printf 'version: "2"\n' > "$COMM/.github/linters/golangci.yml"
printf 'package api\n' > "$COMM/core/api/a.go"
printf 'package sub\n' > "$COMM/sdk/plugin/sub/p.go"
printf 'package util\n' > "$COMM/sdk/util/u.go"

FAKE_GCL="$WORK/fake-golangci-lint"
cat > "$FAKE_GCL" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf '%s|%s\n' "$PWD" "$*" >> "$FAKE_GCL_LOG"
exit "${FAKE_GCL_RC:-0}"
EOF
chmod +x "$FAKE_GCL"

# 1. No changed Go files -> exits 0 without calling golangci-lint.
: > "$WORK/empty.txt"
: > "$WORK/log1.txt"
FAKE_GCL_LOG="$WORK/log1.txt" OLIVARES_GOLANGCI_LINT_BIN="$FAKE_GCL" \
  bash "$SCRIPT" --community "$COMM" --changed-file "$WORK/empty.txt" >/dev/null
rc=$?
ok=1
if [ "$rc" -eq 0 ] && [ ! -s "$WORK/log1.txt" ]; then ok=0; fi
check "no changed Go files skips linter" "$ok"

# 2. Only withheld package changed (directory absent in community/) -> skips linter.
printf 'commercial/billing/invoice.go\n' > "$WORK/withheld.txt"
: > "$WORK/log2.txt"
FAKE_GCL_LOG="$WORK/log2.txt" OLIVARES_GOLANGCI_LINT_BIN="$FAKE_GCL" \
  bash "$SCRIPT" --community "$COMM" --changed-file "$WORK/withheld.txt" >/dev/null
rc=$?
ok=1
if [ "$rc" -eq 0 ] && [ ! -s "$WORK/log2.txt" ]; then ok=0; fi
check "withheld-only Go changes skip linter" "$ok"

# 3. Withheld sibling file removed in a shipped package + nested module -> lints exact modules/packages.
printf 'core/api/paid_only.go\nsdk/plugin/sub/x.go\nsdk/util/y.go\n' > "$WORK/mixed.txt"
: > "$WORK/log3.txt"
FAKE_GCL_LOG="$WORK/log3.txt" OLIVARES_GOLANGCI_LINT_BIN="$FAKE_GCL" \
  bash "$SCRIPT" --community "$COMM" --changed-file "$WORK/mixed.txt" >/dev/null
rc=$?
ok=1
if [ "$rc" -eq 0 ] &&
  grep -Fq "${COMM}/core|run -c ${COMM}/.github/linters/golangci.yml ./api" "$WORK/log3.txt" &&
  grep -Fq "${COMM}/sdk|run -c ${COMM}/.github/linters/golangci.yml ./util" "$WORK/log3.txt" &&
  grep -Fq "${COMM}/sdk/plugin|run -c ${COMM}/.github/linters/golangci.yml ./sub" "$WORK/log3.txt"; then
  ok=0
fi
check "maps changed shipped packages and nested modules accurately" "$ok"

# 4. Failing golangci-lint propagates non-zero exit.
: > "$WORK/log4.txt"
set +e
FAKE_GCL_RC=1 FAKE_GCL_LOG="$WORK/log4.txt" OLIVARES_GOLANGCI_LINT_BIN="$FAKE_GCL" \
  bash "$SCRIPT" --community "$COMM" --changed-file "$WORK/mixed.txt" >/dev/null 2>&1
rc=$?
set -e
ok=1
if [ "$rc" -ne 0 ]; then ok=0; fi
check "propagates non-zero golangci-lint exit" "$ok"

# 5. Missing/invalid --base fails closed with non-zero exit.
: > "$WORK/log5.txt"
set +e
FAKE_GCL_LOG="$WORK/log5.txt" OLIVARES_GOLANGCI_LINT_BIN="$FAKE_GCL" \
  bash "$SCRIPT" --community "$COMM" --base "refs/does-not-exist-olivares-test" >/dev/null 2>"$WORK/err5.txt"
rc=$?
set -e
ok=1
if [ "$rc" -ne 0 ] && [ ! -s "$WORK/log5.txt" ] && grep -Fq "is not a commit" "$WORK/err5.txt"; then
  ok=0
fi
check "invalid --base fails closed with non-zero exit" "$ok"

# 6. edition-paths.tsv-only change triggers full module lint even with zero .go diff.
printf '.github/ci/edition-paths.tsv\n' > "$WORK/edition.txt"
: > "$WORK/log6.txt"
FAKE_GCL_LOG="$WORK/log6.txt" OLIVARES_GOLANGCI_LINT_BIN="$FAKE_GCL" \
  bash "$SCRIPT" --community "$COMM" --changed-file "$WORK/edition.txt" >/dev/null
rc=$?
ok=1
if [ "$rc" -eq 0 ] &&
  grep -Fq "${COMM}/core|run -c ${COMM}/.github/linters/golangci.yml ./..." "$WORK/log6.txt" &&
  grep -Fq "${COMM}/sdk|run -c ${COMM}/.github/linters/golangci.yml ./..." "$WORK/log6.txt" &&
  grep -Fq "${COMM}/sdk/plugin|run -c ${COMM}/.github/linters/golangci.yml ./..." "$WORK/log6.txt"; then
  ok=0
fi
check "edition-paths.tsv-only change lints every exported module" "$ok"

# 7. export-public.sh-only change triggers full module lint even with zero .go diff.
printf 'scripts/export-public.sh\n' > "$WORK/export.txt"
: > "$WORK/log7.txt"
FAKE_GCL_LOG="$WORK/log7.txt" OLIVARES_GOLANGCI_LINT_BIN="$FAKE_GCL" \
  bash "$SCRIPT" --community "$COMM" --changed-file "$WORK/export.txt" >/dev/null
rc=$?
ok=1
if [ "$rc" -eq 0 ] &&
  grep -Fq "${COMM}/core|run -c ${COMM}/.github/linters/golangci.yml ./..." "$WORK/log7.txt" &&
  grep -Fq "${COMM}/sdk|run -c ${COMM}/.github/linters/golangci.yml ./..." "$WORK/log7.txt" &&
  grep -Fq "${COMM}/sdk/plugin|run -c ${COMM}/.github/linters/golangci.yml ./..." "$WORK/log7.txt"; then
  ok=0
fi
check "export-public.sh-only change lints every exported module" "$ok"

# 8. Parallel execution propagates failure when only one of several modules fails.
FAIL_ONE_GCL="$WORK/fake-golangci-lint-fail-one"
cat > "$FAIL_ONE_GCL" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf '%s|%s\n' "$PWD" "$*" >> "$FAKE_GCL_LOG"
case "$PWD" in
  */sdk) echo "synthetic lint error in sdk" >&2; exit 1 ;;
esac
exit 0
EOF
chmod +x "$FAIL_ONE_GCL"
: > "$WORK/log8.txt"
set +e
FAKE_GCL_LOG="$WORK/log8.txt" OLIVARES_COMMUNITY_LINT_JOBS=2 OLIVARES_GOLANGCI_LINT_BIN="$FAIL_ONE_GCL" \
  bash "$SCRIPT" --community "$COMM" --changed-file "$WORK/mixed.txt" >"$WORK/out8.txt" 2>&1
rc=$?
set -e
ok=1
if [ "$rc" -ne 0 ] &&
  grep -Fq "synthetic lint error in sdk" "$WORK/out8.txt" &&
  grep -Fq "${COMM}/core|run -c ${COMM}/.github/linters/golangci.yml ./api" "$WORK/log8.txt" &&
  grep -Fq "${COMM}/sdk|run -c ${COMM}/.github/linters/golangci.yml ./util" "$WORK/log8.txt" &&
  grep -Fq "${COMM}/sdk/plugin|run -c ${COMM}/.github/linters/golangci.yml ./sub" "$WORK/log8.txt"; then
  ok=0
fi
check "parallel mode runs all modules and propagates a single-module failure" "$ok"

# 9. Serial fallback (OLIVARES_COMMUNITY_LINT_JOBS=1) works and invalid values fail closed.
: > "$WORK/log9.txt"
FAKE_GCL_LOG="$WORK/log9.txt" OLIVARES_COMMUNITY_LINT_JOBS=1 OLIVARES_GOLANGCI_LINT_BIN="$FAKE_GCL" \
  bash "$SCRIPT" --community "$COMM" --changed-file "$WORK/mixed.txt" >/dev/null
rc1=$?
set +e
FAKE_GCL_LOG="$WORK/log9b.txt" OLIVARES_COMMUNITY_LINT_JOBS=0 OLIVARES_GOLANGCI_LINT_BIN="$FAKE_GCL" \
  bash "$SCRIPT" --community "$COMM" --changed-file "$WORK/mixed.txt" >/dev/null 2>"$WORK/err9.txt"
rc2=$?
set -e
ok=1
if [ "$rc1" -eq 0 ] && [ "$rc2" -eq 2 ] && grep -Fq "positive integer" "$WORK/err9.txt"; then
  ok=0
fi
check "serial mode works and invalid OLIVARES_COMMUNITY_LINT_JOBS fails closed" "$ok"

echo "ci-community-golangci-lint: ${pass} passed, ${fail} failed"
[ "$fail" -eq 0 ] || exit 1
