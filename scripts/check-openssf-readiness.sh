#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# REUSE-IgnoreStart
# check-openssf-readiness.sh — lightweight, read-only local check that
# OpenSSF Best Practices Passing + Silver repository readiness artifacts
# remain present and consistent.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

PASS=0
FAIL=0
SKIP=0

pass() {
  printf '[PASS] %s\n' "$1"
  PASS=$((PASS + 1))
}

fail() {
  printf '[FAIL] %s\n' "$1" >&2
  FAIL=$((FAIL + 1))
}

skip() {
  printf '[SKIP] %s\n' "$1"
  SKIP=$((SKIP + 1))
}

check_file() {
  local path="$1"
  local label="$2"
  if [[ -s "$path" ]]; then
    pass "$label ($path)"
  else
    fail "$label (missing or empty: $path)"
  fi
}

check_grep() {
  local path="$1"
  local pattern="$2"
  local label="$3"
  if [[ -f "$path" ]] && grep -qE "$pattern" "$path"; then
    pass "$label"
  else
    fail "$label (pattern '$pattern' not found in $path)"
  fi
}

# 1. Core community health & governance files
check_file "README.md" "README.md present"
check_file "INSTALL.md" "INSTALL.md present"
check_file "CHANGELOG.md" "CHANGELOG.md present"
check_file "SECURITY.md" "SECURITY.md present"
check_grep "SECURITY.md" "security@olivares\.ai" "SECURITY.md lists private security contact"
check_grep "SECURITY.md" "[Cc]oordinated disclosure" "SECURITY.md documents coordinated disclosure"

check_file ".github/CONTRIBUTING.md" "CONTRIBUTING.md present"
check_grep ".github/CONTRIBUTING.md" "Signed-off-by" "CONTRIBUTING.md documents DCO sign-off"
check_grep ".github/CONTRIBUTING.md" "CLA\.md" "CONTRIBUTING.md documents CLA"

if [[ -s "GOVERNANCE.md" ]]; then
  GOV_FILE="GOVERNANCE.md"
elif [[ -s ".github/GOVERNANCE.md" ]]; then
  GOV_FILE=".github/GOVERNANCE.md"
else
  GOV_FILE=""
fi
if [[ -n "$GOV_FILE" ]]; then
  pass "GOVERNANCE.md present ($GOV_FILE)"
  check_grep "$GOV_FILE" "## Roles" "$GOV_FILE documents project roles"
  check_grep "$GOV_FILE" "How decisions are made" "$GOV_FILE documents decision-making"
  check_grep "$GOV_FILE" "succession|continuity" "$GOV_FILE documents maintainer succession/continuity"
  check_grep "$GOV_FILE" "Security release governance|Security and disclosure" "$GOV_FILE documents security governance"
else
  fail "GOVERNANCE.md present (checked GOVERNANCE.md and .github/GOVERNANCE.md)"
fi

if [[ -s "CITATION.cff" ]]; then
  CFF_FILE="CITATION.cff"
elif [[ -s ".github/CITATION.cff" ]]; then
  CFF_FILE=".github/CITATION.cff"
else
  CFF_FILE=""
fi
if [[ -n "$CFF_FILE" ]]; then
  pass "CITATION.cff present ($CFF_FILE)"
  check_grep "$CFF_FILE" "^cff-version:" "$CFF_FILE declares cff-version"
  check_grep "$CFF_FILE" "^license: AGPL-3\.0-only" "$CFF_FILE declares AGPL-3.0-only"
  check_grep "$CFF_FILE" "https://olivares\.ai" "$CFF_FILE lists https://olivares.ai"
  check_grep "$CFF_FILE" "https://github\.com/olivaresai/olivares" "$CFF_FILE lists https://github.com/olivaresai/olivares"
else
  fail "CITATION.cff present (checked CITATION.cff and .github/CITATION.cff)"
fi

check_file ".github/CODE_OF_CONDUCT.md" "CODE_OF_CONDUCT.md present"
check_file ".github/DCO" "DCO text present"
check_file ".github/CLA.md" "CLA.md present"
check_file ".github/secret_scanning.yml" "GitHub secret_scanning.yml present"

# 2. Licensing & REUSE compliance
check_file "LICENSE" "Root LICENSE present"
check_file "LICENSING.md" "LICENSING.md present"
check_file "NOTICE" "NOTICE present"
check_file "DISCLAIMER.md" "DISCLAIMER.md present"
check_file "LICENSES/AGPL-3.0-only.txt" "LICENSES/AGPL-3.0-only.txt present"
check_file "LICENSES/Apache-2.0.txt" "LICENSES/Apache-2.0.txt present"
check_file "REUSE.toml" "REUSE.toml present"
check_grep "REUSE.toml" "^version = 1" "REUSE.toml declares schema version 1"
check_grep "REUSE.toml" "SPDX-License-Identifier" "REUSE.toml contains SPDX license annotations"

# 3. Release versioning
check_file "RELEASE-VERSION" "RELEASE-VERSION present"
check_grep "RELEASE-VERSION" "^[0-9]+\.[0-9]+\.[0-9]+$" "RELEASE-VERSION contains valid SemVer"

# 4. Supply-chain & release signing (.goreleaser.yaml)
check_file ".goreleaser.yaml" ".goreleaser.yaml present"
check_grep ".goreleaser.yaml" "checksums\.txt" ".goreleaser.yaml generates checksums.txt"
check_grep ".goreleaser.yaml" "cosign-verified\.sh" ".goreleaser.yaml signs artifacts with cosign"
check_file "scripts/sbom-generate.sh" "scripts/sbom-generate.sh present"

# 5. CI security, vulnerability, race, and scorecard workflows
check_file ".github/workflows/pr-ci.yml" "pr-ci.yml workflow present"
check_grep ".github/workflows/pr-ci.yml" "golangci-lint" "pr-ci.yml runs golangci-lint"
check_grep ".github/workflows/pr-ci.yml" "gosec" "pr-ci.yml runs gosec"
check_grep ".github/workflows/pr-ci.yml" "govulncheck" "pr-ci.yml runs govulncheck"
check_grep ".github/workflows/pr-ci.yml" "gitleaks" "pr-ci.yml runs gitleaks"

check_file ".github/workflows/release.yml" "release.yml workflow present"
check_grep ".github/workflows/release.yml" "govulncheck-gate\.sh" "release.yml enforces govulncheck-gate.sh"
check_grep ".github/workflows/release.yml" "cosign" "release.yml uses cosign"
check_grep ".github/workflows/release.yml" "sbom-generate\.sh" "release.yml generates SPDX SBOMs"
check_grep ".github/workflows/release.yml" "slsa" "release.yml includes SLSA provenance"

check_file ".github/workflows/scorecard.yml" "scorecard.yml workflow present"
check_grep ".github/workflows/scorecard.yml" "upload-sarif" "scorecard.yml uploads SARIF"

check_file ".github/workflows/race-full.yml" "race-full.yml workflow present"
check_grep ".github/workflows/race-full.yml" "\-race" "race-full.yml runs Go race detector"

# 6. Fuzz targets (continuous/dynamic analysis readiness)
if find core modules -maxdepth 4 -name '*_fuzz_test.go' -print -quit 2>/dev/null | grep -q .; then
  pass "Go Fuzz* targets present"
else
  fail "Go Fuzz* targets present"
fi

# 7. Optional local REUSE lint
if command -v reuse >/dev/null 2>&1; then
  if reuse lint >/dev/null 2>&1; then
    pass "reuse lint"
  else
    fail "reuse lint"
  fi
else
  skip "reuse lint (reuse CLI not installed)"
fi

printf '\nOpenSSF readiness summary: %d passed, %d failed, %d skipped\n' "$PASS" "$FAIL" "$SKIP"
if [[ "$FAIL" -gt 0 ]]; then
  exit 1
fi
# REUSE-IgnoreEnd
