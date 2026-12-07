#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Battery for check-runtime-base.sh, in both directions.
#
# The known-bad sample is the runtime as a Dependabot update left it on 2026-10-10, an odd Node
# line (then node:25-trixie-slim, here AppStream's nodejs25), which patch-velocity's hard-coded
# node:24 parse missed, so the weekly rescan stopped before it scanned anything. The others hold
# the AlmaLinux pin: one index digest for both architectures, AlmaLinux's x86_64_v2 build for
# amd64 (the image's CPU floor), the same four lines in Dockerfile's runtime stage. The last case
# runs the gate on this repository. No git, no docker, no network.
set -euo pipefail
# This script runs git beside a temporary directory: it isolates from the ambient git environment first
# (scripts/lib/git-env.sh; lint:git-env).
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
export LC_ALL=C

here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
GATE="$here/check-runtime-base.sh"
scratch="$(mktemp -d "${TMPDIR:-/tmp}/runtime-base.XXXXXX")"
trap 'rm -rf -- "$scratch"' EXIT
D1="sha256:$(printf '1%.0s' {1..64})"
D2="sha256:$(printf '2%.0s' {1..64})"
ALMA=quay.io/almalinuxorg/almalinux:10
pass=0
fail=0
n=0
# base AMD64_FROM ARM64_FROM: the four FROM lines of the runtime and the copy that follows them.
base() { printf '%s\n%s\n%s\n%s\n%s\n' "$1" "$2" 'FROM base-${TARGETARCH} AS base' 'FROM scratch' 'COPY --from=base / /'; }
good="$(base "FROM --platform=linux/amd64/v2 $ALMA@$D1 AS base-amd64" "FROM --platform=linux/arm64 $ALMA@$D1 AS base-arm64")"
# tree RELEASE_FROMS RUNTIME_FROMS [RELEASE_NODE [RUNTIME_NODE]]: a scratch root with both
# Dockerfiles, each installing its Node packages; "-" omits a file.
tree() {
	n=$((n + 1))
	root="$scratch/$n"
	mkdir -p "$root"
	mkdir -p "$root/packaging/container"
	[ "$1" = - ] || printf '# comment\n%s\nRUN dnf -y install git %s\n' "$1" "${3:-nodejs24 nodejs24-npm}" >"$root/packaging/container/Dockerfile.release"
	[ "$2" = - ] || printf 'FROM node:26-bookworm-slim AS web\nFROM golang:1.26.9-bookworm AS build\n%s\nRUN dnf -y install git %s\n' "$2" "${4:-${3:-nodejs24 nodejs24-npm}}" >"$root/Dockerfile"
}
# expect NAME RC [STDOUT]: run the gate on the last tree.
expect() {
	local rc=0 out
	out="$(bash "$GATE" "$root" 2>"$scratch/err")" || rc=$?
	# A refusal must name its class on stderr: a crash that happens to exit 1 is not a VIOLATION.
	case "$2" in 1) grep -q 'VIOLATION' "$scratch/err" || rc="$rc (no VIOLATION line)" ;; 2) grep -q 'COULD NOT LOOK' "$scratch/err" || rc="$rc (no COULD NOT LOOK line)" ;; esac
	if [ "$rc" = "$2" ] && { [ $# -lt 3 ] || [ "$out" = "$3" ]; }; then
		pass=$((pass + 1))
	else
		fail=$((fail + 1))
		printf 'FAIL %s: rc=%s want %s; stdout=%q\n' "$1" "$rc" "$2" "$out"
		sed 's/^/  /' "$scratch/err"
	fi
}

tree "$good" "$good"
expect "AlmaLinux index pinned in both files, Node 24" 0 "$ALMA $D1"
tree "$good" "$good" "nodejs25 nodejs25-npm"
expect "KNOWN-BAD: an odd Node line, as the 2026-10-10 Dependabot update left it" 1
tree "$good" "$(base "FROM --platform=linux/amd64/v2 $ALMA@$D2 AS base-amd64" "FROM --platform=linux/arm64 $ALMA@$D2 AS base-arm64")"
expect "runtime stage pinned to another digest" 1
tree "$(base "FROM --platform=linux/amd64/v2 $ALMA@$D1 AS base-amd64" "FROM --platform=linux/arm64 $ALMA@$D2 AS base-arm64")" "$(base "FROM --platform=linux/amd64/v2 $ALMA@$D1 AS base-amd64" "FROM --platform=linux/arm64 $ALMA@$D2 AS base-arm64")"
expect "arm64 on another digest than amd64" 1
tree "$(base "FROM --platform=linux/amd64 $ALMA@$D1 AS base-amd64" "FROM --platform=linux/arm64 $ALMA@$D1 AS base-arm64")" "$(base "FROM --platform=linux/amd64 $ALMA@$D1 AS base-amd64" "FROM --platform=linux/arm64 $ALMA@$D1 AS base-arm64")"
expect "AlmaLinux's default x86_64 build (x86-64-v3) for amd64" 1
tree "$(base "FROM --platform=linux/amd64/v2 $ALMA AS base-amd64" "FROM --platform=linux/arm64 $ALMA AS base-arm64")" "$(base "FROM --platform=linux/amd64/v2 $ALMA AS base-amd64" "FROM --platform=linux/arm64 $ALMA AS base-arm64")"
expect "base not pinned by digest" 1
tree "$(base "FROM --platform=linux/amd64/v2 $ALMA@sha256:abc AS base-amd64" "FROM --platform=linux/arm64 $ALMA@sha256:abc AS base-arm64")" "$(base "FROM --platform=linux/amd64/v2 $ALMA@sha256:abc AS base-amd64" "FROM --platform=linux/arm64 $ALMA@sha256:abc AS base-arm64")"
expect "digest shorter than 64 hex" 1
tree "FROM node:24-trixie-slim@$D1" "FROM node:24-trixie-slim@$D1"
expect "the Debian base this runtime replaced" 1
tree "$good" "$good" "nodejs24 nodejs24-npm nodejs26 nodejs26-npm"
expect "two Node lines" 1
tree "$good" "$good" "nodejs24"
expect "nodejs24 without its npm" 1
tree "$good" "$good" "nodejs24 nodejs24-npm" "nodejs26 nodejs26-npm"
expect "Dockerfile on another Node line than Dockerfile.release" 1
tree "$good" "$(printf '%s\nfrom node:25-trixie-slim@%s' "$good" "$D2")"
expect "lowercase from appends a node:25 runtime stage" 1
tree "$(printf '%s\n  from %s@%s' "$good" "$ALMA" "$D2")" "$good"
expect "indented lowercase fifth FROM in Dockerfile.release" 1
tree "$good" -
expect "no Dockerfile" 2
tree - "$good"
expect "no Dockerfile.release" 2

root="$(cd -- "$here/.." && pwd)"
expect "this repository" 0

echo "test-check-runtime-base: $pass passed, $fail failed"
[ "$fail" -eq 0 ] && [ "$pass" -eq 16 ]
