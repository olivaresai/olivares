#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Install a pinned prebuilt CI tool (go-task or gitleaks) from its GitHub release, verified against
# the SHA-256 the workflow pins, and expose it on PATH for the following steps.
#
# Why this exists (measured, 2026-09-14): `go install …@v3.51.1` compiled go-task
# from source in every one of 15 jobs and took 4m00s–6m20s each (build-host); gitleaks took
# another 45–56 s. A pinned release tarball is ~5 MB and takes seconds, and these self-hosted
# runners keep RUNNER_TOOL_CACHE between jobs, so the second job on a runner does not download.
#
# TRUST MODEL:
#   1) Archive mode (task, gitleaks; native review of c9006234, 2026-09-14 16:05Z):
#      * What the cache keeps is the VERIFIED ARCHIVE, keyed by tool/version/<pinned sha256>.
#        Nothing executable is ever trusted from the cache: on every run the archive is re-hashed
#        against the sha256 the workflow pins, and the binary is extracted fresh from it into a
#        JOB-PRIVATE directory under RUNNER_TEMP. A planted executable, a self-asserted digest
#        sidecar or a changed pin cannot cause a stale or foreign binary to run: a changed pin is
#        a different key.
#      * Publication is serialized with flock and done by rename only. A complete valid archive is
#        never deleted; a replacement (after a failed verification) is renamed over it atomically,
#        so a concurrent consumer that already opened the old inode keeps reading it. No
#        delete-before-publish window.
#      * Fail-closed: a checksum mismatch, a failed download or a binary that does not execute is a
#        red with a reason, never a fallback to `go install`. The diagnostic is also written to
#        $RUNNER_TEMP/ci-fail-<tool>-install.log so the failure reporter can name it.
#   2) Go-tool mode (go-tool <tool>):
#      * Closed allowlist of pinned Go tools with hardcoded module paths and versions (no arbitrary
#        package or path-traversal vector).
#      * Primary source (${OLIVARES_CI_TOOLS_DIR:-/srv/ci-tools}): root-owned read-only host tool
#        directory. Candidates must be regular executable files and not world-writable; when a
#        companion <binary>.sha256 sidecar exists, the binary's SHA-256 must match it (fail-closed
#        on malformed sidecar or digest mismatch).
#      * Secondary source (RUNNER_TOOL_CACHE fallback): restricted to trusted self-hosted runners
#        (RUNNER_ENVIRONMENT != "github-hosted"; self-hosted workflows calling go_tools gate out
#        fork PRs and Dependabot, and scripts/test-public-workflow-cache-poisoning.py ensures
#        shipped public workflows never write caches after a handed ref). On trusted self-hosted
#        runners, publication writes <tool> and <tool>.sha256 under flock and every reuse checks the
#        <tool>.sha256 sidecar so torn or partial writes fail closed (trust still rests on the
#        same-repo self-hosted runner boundary, not on the sidecar alone). On github-hosted
#        runners, RUNNER_TOOL_CACHE reuse is disabled and `go install` builds directly into
#        job-private staging.
#      * Every resolved go-tool binary is copied into a job-private directory under RUNNER_TEMP
#        (mode 0700), verified with a non-mutating version check from that path, and exported on
#        GITHUB_PATH.
#
# Contract:
#   install.sh <tool> <version> <archive-sha256>
#     tool     task | gitleaks
#     version  release version without the leading v (e.g. 3.51.1)
#     sha256   SHA-256 of the linux amd64 release archive, as published in the release checksums
#   install.sh go-tool <tool>
#     tool     golangci-lint | buf | protoc-gen-go | protoc-gen-go-grpc | gosec | govulncheck | actionlint
#              Resolves the pinned binary from ${OLIVARES_CI_TOOLS_DIR:-/srv/ci-tools}/<tool>-<ver>
#              (with optional .sha256 verification) or the verified runner tool cache (falling back
#              to `go install` on a cold runner), proves it executes, and exposes a job-private copy
#              on PATH.
# Environment: RUNNER_TOOL_CACHE (preferred cache root; falls back to RUNNER_TEMP/tool-cache),
#              RUNNER_TEMP (job scratch; the binary lives there), GITHUB_PATH (PATH export),
#              RUNNER_ENVIRONMENT (github-hosted disables RUNNER_TOOL_CACHE reuse for go-tool),
#              OLIVARES_CI_TOOLS_DIR (optional host tool directory, default /srv/ci-tools).
set -euo pipefail

mode="${1:?tool (task|gitleaks|go-tool)}"

if [[ "$mode" == "go-tool" ]]; then
  tool="${2:?go tool name}"
  case "$tool" in
    golangci-lint)
      version="v2.16.0"
      pkg="github.com/golangci/golangci-lint/v2/cmd/golangci-lint@${version}"
      version_flag="--version"
      ;;
    buf)
      version="v1.50.0"
      pkg="github.com/bufbuild/buf/cmd/buf@${version}"
      version_flag="--version"
      ;;
    protoc-gen-go)
      version="v1.36.10"
      pkg="google.golang.org/protobuf/cmd/protoc-gen-go@${version}"
      version_flag="--version"
      ;;
    protoc-gen-go-grpc)
      version="v1.5.1"
      pkg="google.golang.org/grpc/cmd/protoc-gen-go-grpc@${version}"
      version_flag="--version"
      ;;
    gosec)
      version="v2.28.0"
      pkg="github.com/securego/gosec/v2/cmd/gosec@${version}"
      version_flag="--version"
      ;;
    govulncheck)
      version="v1.3.0"
      pkg="golang.org/x/vuln/cmd/govulncheck@${version}"
      version_flag="-version"
      ;;
    actionlint)
      version="v1.7.10"
      pkg="github.com/rhysd/actionlint/cmd/actionlint@${version}"
      version_flag="-version"
      ;;
    *)
      echo "::error::olivares-tool-cache: unknown go-tool '${tool}'"
      exit 1
      ;;
  esac

  verify_sha256_sidecar() {
    local bin_path="$1"
    local sidecar="${bin_path}.sha256"
    if [[ ! -f "$sidecar" ]]; then
      return 2
    fi
    local recorded
    recorded="$(awk 'NR==1 { print $1 }' "$sidecar" | tr -d '\r\n')"
    case "$recorded" in
      *[!0-9a-f]*|"")
        echo "::error::olivares-tool-cache: malformed sha256 sidecar ${sidecar}"
        return 1
        ;;
    esac
    if [[ ${#recorded} -ne 64 ]]; then
      echo "::error::olivares-tool-cache: malformed sha256 sidecar ${sidecar} (expected 64 hex chars, got ${#recorded})"
      return 1
    fi
    local actual
    actual="$(sha256sum "$bin_path" | cut -c1-64)"
    if [[ "$actual" != "$recorded" ]]; then
      echo "::error::olivares-tool-cache: sha256 mismatch for ${bin_path} (expected ${recorded}, got ${actual}); refusing to install"
      return 1
    fi
    return 0
  }

  verify_not_world_writable() {
    local bin_path="$1"
    local perm
    perm="$(stat -c '%a' "$bin_path" 2>/dev/null || echo "")"
    if [[ -z "$perm" ]]; then
      echo "::error::olivares-tool-cache: unable to inspect permissions of ${bin_path}"
      return 1
    fi
    case "${perm: -1}" in
      2|3|6|7)
        echo "::error::olivares-tool-cache: refusing world-writable binary ${bin_path} (mode ${perm})"
        return 1
        ;;
    esac
    return 0
  }

  scratch="${RUNNER_TEMP:-/tmp}"
  cache_root="${RUNNER_TOOL_CACHE:-${scratch}/tool-cache}/olivares"
  ci_tools_dir="${OLIVARES_CI_TOOLS_DIR:-/srv/ci-tools}"
  job_dir="${scratch}/olivares-tool-cache/go-tools/${tool}/${version}"
  mkdir -p "$scratch" "$cache_root"

  src_bin=""
  staging=""
  trap 'if [[ -n "$staging" ]]; then rm -rf "$staging"; fi' EXIT

  if [[ -f "${ci_tools_dir}/${tool}-${version}/${tool}" && -x "${ci_tools_dir}/${tool}-${version}/${tool}" ]]; then
    src_bin="${ci_tools_dir}/${tool}-${version}/${tool}"
  elif [[ -f "${ci_tools_dir}/${tool}-${version}" && -x "${ci_tools_dir}/${tool}-${version}" ]]; then
    src_bin="${ci_tools_dir}/${tool}-${version}"
  fi

  if [[ -n "$src_bin" ]]; then
    verify_not_world_writable "$src_bin" || exit 1
    sidecar_rc=0
    verify_sha256_sidecar "$src_bin" || sidecar_rc=$?
    if [[ "$sidecar_rc" -eq 0 ]]; then
      echo "olivares-tool-cache: ${tool} ${version} resolved from ${src_bin} (sha256 verified)"
    elif [[ "$sidecar_rc" -eq 2 ]]; then
      echo "olivares-tool-cache: ${tool} ${version} resolved from ${src_bin} (host-provisioned, no sidecar)"
    else
      exit 1
    fi
  else
    command -v go >/dev/null 2>&1 || { echo "::error::olivares-tool-cache: go is required to install ${tool} ${version}"; exit 1; }
    go_ver="$(go env GOVERSION 2>/dev/null || echo unknown)"
    if [[ "${RUNNER_ENVIRONMENT:-}" == "github-hosted" ]]; then
      staging="$(mktemp -d "${scratch}/.staging-go-tool.XXXXXX")"
      echo "olivares-tool-cache: installing ${pkg} into job-private staging (${go_ver}, github-hosted)"
      GOBIN="$staging" go install "$pkg"
      if [[ ! -f "${staging}/${tool}" || ! -x "${staging}/${tool}" ]]; then
        echo "::error::olivares-tool-cache: go install ${pkg} did not produce ${staging}/${tool}"
        exit 1
      fi
      src_bin="${staging}/${tool}"
    else
      cache_dir="${cache_root}/go-tools/${tool}/${version}/${go_ver}"
      cached="${cache_dir}/${tool}"
      if [[ -e "$cached" || -e "${cached}.sha256" ]]; then
        if [[ ! -f "$cached" || ! -x "$cached" ]]; then
          echo "::error::olivares-tool-cache: cached ${cached} is missing or not an executable regular file; refusing to trust cache"
          exit 1
        fi
        verify_not_world_writable "$cached" || exit 1
        sidecar_rc=0
        verify_sha256_sidecar "$cached" || sidecar_rc=$?
        if [[ "$sidecar_rc" -ne 0 ]]; then
          if [[ "$sidecar_rc" -eq 2 ]]; then
            echo "::error::olivares-tool-cache: cached binary ${cached} lacks required ${cached}.sha256 sidecar; refusing to trust unverified cache entry"
          fi
          exit 1
        fi
        echo "olivares-tool-cache: ${tool} ${version} (${go_ver}) reused from ${cached} (sha256 verified)"
      else
        staging="$(mktemp -d "${cache_root}/.staging-go-tool.XXXXXX")"
        echo "olivares-tool-cache: installing ${pkg} into runner tool cache (${go_ver})"
        GOBIN="$staging" go install "$pkg"
        if [[ ! -f "${staging}/${tool}" || ! -x "${staging}/${tool}" ]]; then
          echo "::error::olivares-tool-cache: go install ${pkg} did not produce ${staging}/${tool}"
          exit 1
        fi
        sha256sum "${staging}/${tool}" | cut -c1-64 > "${staging}/${tool}.sha256"
        mkdir -p "$cache_dir"
        exec 9>"${cache_root}/.publish.lock"
        flock 9
        if [[ ! -e "$cached" && ! -e "${cached}.sha256" ]]; then
          mv -f "${staging}/${tool}" "$cached"
          mv -f "${staging}/${tool}.sha256" "${cached}.sha256"
          echo "olivares-tool-cache: ${tool} ${version} published to ${cached} (with sha256 sidecar)"
        else
          echo "olivares-tool-cache: ${tool} ${version} published concurrently by another installer; verifying it"
        fi
        flock -u 9
        exec 9>&-
        rm -rf "$staging"
        staging=""
        verify_not_world_writable "$cached" || exit 1
        verify_sha256_sidecar "$cached" || exit 1
      fi
      src_bin="$cached"
    fi
  fi

  rm -rf "$job_dir"
  mkdir -p "$job_dir"
  chmod 0700 "$job_dir"
  cp "$src_bin" "${job_dir}/${tool}"
  chmod 0755 "${job_dir}/${tool}"
  if [[ -n "$staging" ]]; then
    rm -rf "$staging"
    staging=""
  fi
  trap - EXIT

  if ! "${job_dir}/${tool}" "$version_flag" >/dev/null 2>&1; then
    echo "::error::olivares-tool-cache: ${job_dir}/${tool} is present but failed '${tool} ${version_flag}' sanity check"
    exit 1
  fi
  echo "$job_dir" >> "${GITHUB_PATH:?GITHUB_PATH is not set}"
  echo "olivares-tool-cache: ${tool} ${version} reachable at ${job_dir}/${tool}"
  exit 0
fi

tool="$mode"
version="${2:?version}"
expected_sha="${3:?archive sha256}"

case "$expected_sha" in
  *[!0-9a-f]*|"") echo "::error::olivares-tool-cache: the pinned sha256 must be 64 lowercase hex characters"; exit 1 ;;
esac
if [[ ${#expected_sha} -ne 64 ]]; then echo "::error::olivares-tool-cache: the pinned sha256 must be 64 hex characters (got ${#expected_sha})"; exit 1; fi

case "$(uname -m)" in
  x86_64) ;;
  *) echo "::error::olivares-tool-cache supports linux x86_64 runners only; this runner is $(uname -m)"; exit 1 ;;
esac

case "$tool" in
  task)
    repo="go-task/task"; archive="task_linux_amd64.tar.gz"
    binary="task"; version_flag="--version"
    ;;
  gitleaks)
    repo="gitleaks/gitleaks"; archive="gitleaks_${version}_linux_x64.tar.gz"
    binary="gitleaks"; version_flag="version"
    ;;
  *) echo "::error::olivares-tool-cache: unknown tool '${tool}' (task|gitleaks)"; exit 1 ;;
esac
url="https://github.com/${repo}/releases/download/v${version}/${archive}"

scratch="${RUNNER_TEMP:-/tmp}"
cache_root="${RUNNER_TOOL_CACHE:-${scratch}/tool-cache}/olivares"
archive_dir="${cache_root}/${tool}/${version}/${expected_sha}"
cached="${archive_dir}/${archive}"
job_dir="${scratch}/olivares-tool-cache/${tool}/${version}"
fail_log="${scratch}/ci-fail-${tool}-install.log"
mkdir -p "$scratch" "$cache_root"
: > "$fail_log"
log() { printf '%s\n' "$*" | tee -a "$fail_log"; }

# The pinned sha256 is the only trusted identity. It is checked on EVERY run, for a cached archive
# and for a fresh download alike; nothing else (mtime, sidecar, file name) vouches for the bytes.
verified() { [[ -f "$1" ]] && [[ "$(sha256sum "$1" | cut -c1-64)" == "$expected_sha" ]]; }

if verified "$cached"; then
  log "olivares-tool-cache: ${tool} ${version} archive reused from ${cached} (sha256 verified against the pin)"
else
  if [[ -f "$cached" ]]; then
    log "olivares-tool-cache: cached ${archive} does not match the pinned sha256; replacing it"
  fi
  # Staging lives under the cache root so the final publish is a same-filesystem rename.
  staging="$(mktemp -d "${cache_root}/.staging.XXXXXX")"
  trap 'rm -rf "$staging"' EXIT
  fetch() { curl --fail --location --silent --show-error --retry 3 --retry-delay 2 --max-time 120 "$@" 2>>"$fail_log"; }
  log "olivares-tool-cache: downloading ${url}"
  if ! fetch --output "${staging}/${archive}" "$url"; then
    # github.com's release-download front answered 504 for hours on 2026-11-08 while the release API served
    # the same asset. Only the source changes: the pinned sha256 below still decides what is trusted.
    api="https://api.github.com/repos/${repo}/releases/tags/v${version}"
    log "olivares-tool-cache: ${url} failed; fetching the same asset through ${api}"
    if ! asset="$(fetch "$api" | jq -er --arg name "$archive" '.assets[] | select(.name == $name) | .url')" \
       || ! fetch --header 'Accept: application/octet-stream' --output "${staging}/${archive}" "$asset"; then
      echo "::error::olivares-tool-cache: download of ${tool} ${version} failed (see ${fail_log})"
      exit 1
    fi
  fi
  actual_sha="$(sha256sum "${staging}/${archive}" | cut -c1-64)"
  if [[ "$actual_sha" != "$expected_sha" ]]; then
    log "olivares-tool-cache: ${archive} sha256 ${actual_sha} does not match the pinned ${expected_sha}"
    echo "::error::olivares-tool-cache: checksum mismatch for ${tool} ${version}; refusing to install"
    exit 1
  fi
  # Serialized, rename-only publication. Two installers may verify the same bytes concurrently;
  # whichever publishes second finds a valid archive and leaves it alone. A mismatching archive
  # is replaced by rename, never deleted first.
  mkdir -p "$archive_dir"
  exec 9>"${cache_root}/.publish.lock"
  flock 9
  if verified "$cached"; then
    log "olivares-tool-cache: ${archive} published concurrently by another installer; using it"
  else
    mv -f "${staging}/${archive}" "$cached"
    log "olivares-tool-cache: ${archive} published to ${cached} (sha256 ${actual_sha})"
  fi
  flock -u 9
  exec 9>&-
  rm -rf "$staging"; trap - EXIT
fi

# Extract the binary for THIS job from the archive verified above. The job directory is private
# to this job (RUNNER_TEMP), so no other installer can remove it, and nothing cached is executed.
rm -rf "$job_dir"
mkdir -p "$job_dir"
tar -xzf "$cached" -C "$job_dir" "$binary"
chmod 0755 "${job_dir}/${binary}"

# Reaching is not installing (measured 2026-08-18 on build-host: a green install step and no
# `task` three steps later). Export the job directory for the following steps AND prove the
# binary runs right now, from the exported location.
echo "$job_dir" >> "${GITHUB_PATH:?GITHUB_PATH is not set}"
if ! reported="$("${job_dir}/${binary}" "$version_flag" 2>&1)"; then
  echo "::error::olivares-tool-cache: ${job_dir}/${binary} is present but does not execute (noexec mount or wrong binary?)"
  exit 1
fi
# The binary must be the requested tool at the requested version, not merely something that exits 0.
case "$reported" in
  *"$version"*) ;;
  *) echo "::error::olivares-tool-cache: ${binary} reported '${reported}' but version ${version} was requested"; exit 1 ;;
esac
rm -f "$fail_log"
echo "olivares-tool-cache: ${tool} ${version} reachable at ${job_dir}/${binary} (archive ${cached})"
