#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# goreleaser-build-wrapper.sh — the `tool:` GoReleaser invokes instead of `go`
# for the olivares builds (.goreleaser.yaml). Before each target's `go build` it
# refreshes cmd/olivares/firstparty/bins with the first-party connector plugins
# compiled FOR THAT TARGET (GOOS/GOARCH are in the env GoReleaser sets), then
# adds the shared version stamps and execs `go` (E1: releases previously
# ran no connector build at all, so every published artifact embedded ZERO
# plugins and `serve` warned "connector not embedded in this build").
#
# The flock serializes [connector build + go build] per target: GoReleaser builds
# targets IN PARALLEL and the go:embed dir is shared mutable state — without the
# lock, target A's engine build could embed target B's plugin binaries. The lock
# fd survives the exec, so it is held until `go build` itself exits.
# (flock(1) is util-linux; release builds run on Linux — CI runner, dev
# container, Docker build stage. Darwin artifacts are cross-built FROM Linux.)

set -euo pipefail

repo_root="$(cd "$(dirname "$0")/.." && pwd)"
# No release build carries a test-only build tag. olivares_testabi lets a test cap the Landlock ABI
# from an environment variable (core/runtime/confine/abicap_testabi_linux.go); CI's test scripts set
# it, a release binary must never read that variable. Refused on the command line and in GOFLAGS,
# before anything is built.
if [ "${1:-}" = "build" ]; then
  case " $* ${GOFLAGS:-} " in
    *olivares_testabi*)
      echo "goreleaser-build-wrapper: a release build may not carry the test-only build tag olivares_testabi" >&2
      exit 1 ;;
  esac
fi

# Compile-only qualification may opt out; distributable builds require the console.
if [ "${1:-}" = "build" ] && [ "${OLIVARES_REQUIRE_CONSOLE:-1}" != 0 ] && ! bash "${repo_root}/scripts/check-web-bundle-freshness.sh" --built >&2; then
  echo "console build failed or output is missing; run bash scripts/build-web.sh before the Go build" >&2
  exit 1
fi

# Anything that is not a target build (e.g. `go env`, or a build with no
# cross-target env) passes straight through to the toolchain.
if [ "${1:-}" != "build" ] || [ -z "${GOOS:-}" ] || [ -z "${GOARCH:-}" ]; then
  exec go "$@"
fi

# GoReleaser owns snapshot naming; the helper owns the three linker assignments.
version_flags="$(sh "${repo_root}/scripts/build-ldflags.sh" \
  "${OLIVARES_BUILD_VERSION:?}" "${OLIVARES_BUILD_COMMIT:?}" "${OLIVARES_BUILD_DATE:?}")"
args=()
stamped=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    -ldflags) args+=("$1" "${2:?missing ldflags value} $version_flags"); stamped=1; shift 2 ;;
    -ldflags=*) args+=("$1 $version_flags"); stamped=1; shift ;;
    *) args+=("$1"); shift ;;
  esac
done
if [ "$stamped" = 0 ]; then args=("${args[0]}" "-ldflags" "$version_flags" "${args[@]:1}"); fi

exec 9>"${repo_root}/.connector-embed.lock"
flock 9
bash "${repo_root}/scripts/build-connectors.sh" "${GOOS}" "${GOARCH}"
# An evidence-producing candidate keeps, per target, the connector executables this build
# embeds: scripts/release/installed-evidence/stage.py stages exactly those bytes, still under
# the lock, so another target's build cannot have replaced them.
if [ -n "${OLIVARES_FIRSTPARTY_KEEP:-}" ]; then
  keep="${OLIVARES_FIRSTPARTY_KEEP}/${GOOS}_${GOARCH}"
  rm -rf "${keep}"
  mkdir -p "${keep}"
  find "${repo_root}/cmd/olivares/firstparty/bins" -maxdepth 1 -type f ! -name PLACEHOLDER -exec cp -p -- {} "${keep}/" \;
fi
exec go "${args[@]}"
