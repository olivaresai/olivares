#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Run from the candidate checkout so packaging and its helpers share one revision.
set -euo pipefail
bash scripts/test-service-install.sh
nfpm="$(bash scripts/ensure-nfpm.sh --dest "$RUNNER_TEMP/package-tools")"
OLIVARES_NFPM="$nfpm" python3 scripts/test-native-release-packages.py \
  NativeReleaseVersions.test_packages_render_systemd_from_template \
  NativeReleaseVersions.test_the_ci_candidate_is_the_release_package_but_for_its_version
mkdir -p "$RUNNER_TEMP/package-service/logs"
# The candidate is built by the release's own package builder from the same recipe (package_config):
# the scriptlets, dependencies, file list, owners and modes a person installs. Only the binary and the
# version, MAJOR.MINOR.PATCH~ci.RUN (below the release it precedes), are the candidate's.
OLIVARES_NFPM_DIR="$RUNNER_TEMP/package-tools" python3 scripts/build-native-release-packages.py --ci-binary bin/olivares \
  --version "$(sh scripts/build-ldflags.sh --version | sed 's/^v//')~ci.$GITHUB_RUN_ID" \
  --dist "$RUNNER_TEMP/package-service"
