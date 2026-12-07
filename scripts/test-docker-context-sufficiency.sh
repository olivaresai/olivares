#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Battery for check-docker-context-sufficiency.sh, by MUTATION in both directions.
#
# The half that matters is the CATCHING one, and its reference case is not invented: it is the real
# Dockerfile.fips as it stood on 2026-09-01, a source build wired to a `dockers:` entry. That file
# made the release for v26.8.0 die at `COPY core/internal/webui/dist/index.html`. If this battery's
# case 1 ever goes green, the gate has stopped seeing the very defect it was written for.
#
# The other half — not-catching — is what keeps the gate from being a nuisance that people disable:
# a Dockerfile that legitimately COPYs something listed in extra_files must stay CLEAN, and so must
# a dual-mode file whose source stages are pruned by its build-arg.
#
# Each case builds a THROWAWAY git repo, because the subject derives its corpus from git.
set -uo pipefail
d=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${d:-}"' EXIT   # every exit, success or not

# ⛔ THE AMBIENT GIT ENVIRONMENT BEATS `cd`, and here that would write into the LIVE repository.
#
# Each case does `git init` and `git add` inside a `mktemp -d`. An inherited `GIT_DIR` overrides
# the working directory, and git exports it to every `pre-push` hook — so this
# battery, run FROM THE HOOK (which is where its gate runs it), would operate on the real
# tree instead of on its sandbox. It is not theoretical in this house: the same oversight left
# 21 commits in the wrong repository.
#
# `lint:git-env` caught it at the first gate this file went through, with the name and the
# reason: «pairs 'mktemp -d' with git, does not source lib/git-env.sh».
#
# Fail-closed: a sanitizer that cannot be loaded is «could not isolate», never «no need to».
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "test-docker-context-sufficiency: FATAL: cannot load $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env

# The cases build and run what they check: TMPDIR is the shared executable directory beside the repository
# (scripts/lib/exec-tmpdir.sh), never /tmp (noexec in the development container) or a path of one host's layout.
_here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib/exec-tmpdir.sh
. "$_here/lib/exec-tmpdir.sh"
TMPDIR="$(olivares_exec_tmpdir "$(dirname "$(dirname "$_here")")")" || {
	echo "test-docker-context-sufficiency: COULD NOT LOOK — no executable temporary directory outside the repository (set OLIVARES_EXEC_TMPDIR)" >&2
	exit 2
}
export TMPDIR
SUBJ="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/check-docker-context-sufficiency.sh"
pass=0; fail=0

run_case() { # run_case <name> <expected-rc> <body-that-writes-the-files>
	name="$1"; expected="$2"; body="$3"
	d="$(mktemp -d)" || { echo "cannot create a temporary directory"; exit 2; }
	( cd "$d" && git init -q . && eval "$body" && git add -A 2>/dev/null
	  bash "$SUBJ" >"$d/out.txt" 2>&1 ) ; rc=$?
	if [ "$rc" = "$expected" ]; then
		pass=$((pass+1)); printf '  ok   %-46s rc=%s\n' "$name" "$rc"
	else
		fail=$((fail+1)); printf '  FAIL %-46s rc=%s (expected %s)\n' "$name" "$rc" "$expected"
		sed 's/^/         /' "$d/out.txt" | head -6
	fi
	rm -rf "$d"
}

# --- 1 · THE REAL CASE: source-build wired to a dockers entry. It MUST catch it. ---------------
run_case "source-build without ARG (the v26.8.0 failure)" 1 '
cat > .goreleaser.yaml <<Y
builds:
  - id: olivares-fips
    binary: olivares-fips
dockers:
  - id: fips-image
    ids: [olivares-fips]
    dockerfile: Dockerfile.fips
    extra_files: [LICENSE]
Y
cat > Dockerfile.fips <<D
FROM node:26 AS web
COPY web/package.json ./web/
FROM golang:1.26 AS build
COPY go.work go.work.sum ./
COPY . .
FROM scratch
COPY --from=build /out/olivares /usr/local/bin/olivares
COPY LICENSE /usr/share/doc/
D
touch LICENSE'

# --- 2 · the same file in dual mode: the ARG prunes the source stages. CLEAN. ---------
run_case "dual mode with prebuilt build-arg" 0 '
cat > .goreleaser.yaml <<Y
builds:
  - id: olivares-fips
    binary: olivares-fips
dockers:
  - id: fips-image
    ids: [olivares-fips]
    dockerfile: Dockerfile.fips
    extra_files: [LICENSE]
    build_flag_templates:
      - "--build-arg=BIN_SOURCE=prebuilt"
Y
cat > Dockerfile.fips <<D
ARG BIN_SOURCE=source
FROM node:26 AS web
COPY web/package.json ./web/
FROM golang:1.26 AS build
COPY . .
FROM scratch AS bin-prebuilt
COPY olivares-fips /out/olivares
FROM build AS bin-source
FROM bin-\${BIN_SOURCE} AS bin
FROM scratch
COPY --from=bin /out/olivares /usr/local/bin/olivares
COPY LICENSE /usr/share/doc/
D
touch LICENSE'

# --- 3 · MUTANT: the same dual file WITHOUT the build-arg -> the defect returns. ------------
# It is the half that proves that case 2's green is produced by the ARG and not by the shape of the file.
run_case "dual mode WITHOUT build-arg (must stop passing)" 1 '
cat > .goreleaser.yaml <<Y
builds:
  - id: olivares-fips
    binary: olivares-fips
dockers:
  - id: fips-image
    ids: [olivares-fips]
    dockerfile: Dockerfile.fips
    extra_files: [LICENSE]
Y
cat > Dockerfile.fips <<D
ARG BIN_SOURCE=source
FROM node:26 AS web
COPY web/package.json ./web/
FROM golang:1.26 AS build
COPY . .
FROM scratch AS bin-prebuilt
COPY olivares-fips /out/olivares
FROM build AS bin-source
FROM bin-\${BIN_SOURCE} AS bin
FROM scratch
COPY --from=bin /out/olivares /usr/local/bin/olivares
COPY LICENSE /usr/share/doc/
D
touch LICENSE'

# --- 4 · MUTANT: a build-arg that names no stage. ----------------------------------------
run_case "build-arg points to a nonexistent stage" 1 '
cat > .goreleaser.yaml <<Y
builds:
  - id: olivares-fips
    binary: olivares-fips
dockers:
  - id: fips-image
    ids: [olivares-fips]
    dockerfile: Dockerfile.fips
    extra_files: [LICENSE]
    build_flag_templates:
      - "--build-arg=BIN_SOURCE=bogus"
Y
cat > Dockerfile.fips <<D
ARG BIN_SOURCE=source
FROM scratch AS bin-prebuilt
COPY olivares-fips /out/olivares
FROM bin-\${BIN_SOURCE} AS bin
FROM scratch
COPY --from=bin /out/olivares /usr/local/bin/olivares
COPY LICENSE /usr/share/doc/
D
touch LICENSE'

# --- 5 · NOT-CATCH: everything that is copied is in extra_files. It must stay CLEAN. ----------
run_case "everything covered by extra_files (must not trigger)" 0 '
cat > .goreleaser.yaml <<Y
builds:
  - id: olivares
    binary: olivares
dockers:
  - id: base
    ids: [olivares]
    dockerfile: Dockerfile.release
    extra_files: [LICENSE, NOTICE, LICENSES]
Y
cat > Dockerfile.release <<D
FROM scratch
COPY olivares /usr/local/bin/olivares
COPY LICENSE NOTICE /usr/share/doc/
COPY LICENSES /usr/share/doc/LICENSES
D
touch LICENSE NOTICE; mkdir -p LICENSES'

# --- 6 · NOT-CATCH: a directory in extra_files covers what is beneath it. ------------------
run_case "extra_files directory covers its children" 0 '
cat > .goreleaser.yaml <<Y
builds:
  - id: olivares
    binary: olivares
dockers:
  - id: base
    ids: [olivares]
    dockerfile: Dockerfile.release
    extra_files: [LICENSES]
Y
cat > Dockerfile.release <<D
FROM scratch
COPY olivares /bin/olivares
COPY LICENSES/AGPL-3.0-only.txt /usr/share/doc/
D
mkdir -p LICENSES; touch LICENSES/AGPL-3.0-only.txt'

# --- 7 · COULD NOT LOOK: the entry points to a Dockerfile that does not exist. rc 2, not 1. ------
# «Could not look» is never spent as a pass NOR as a finding.
run_case "nonexistent Dockerfile -> 2, not 1" 2 '
cat > .goreleaser.yaml <<Y
builds:
  - id: olivares
    binary: olivares
dockers:
  - id: base
    ids: [olivares]
    dockerfile: Dockerfile.nonexistent
    extra_files: [LICENSE]
Y
touch LICENSE'

# --- 8 · COULD NOT LOOK: config without dockers entries. -------------------------------------
run_case "config without dockers -> 2" 2 '
cat > .goreleaser.yaml <<Y
builds:
  - id: olivares
    binary: olivares
Y
true'

# --- 9-11 · SCRIPTED CONTEXTS: CI callers that assemble their own context. --------------
# The real defect (2026-10-05): Dockerfile.release gained a COPY that only GoReleaser's
# extra_files provided, and the qualification scripts' hand-built contexts lacked it.
HELPER="$(dirname "$SUBJ")/assemble-runtime-context.sh"
RUNTIME='
mkdir -p scripts LICENSES packaging/container/data-dir deploy/seccomp deploy/apparmor modules/documents
cp "$HELPER" scripts/
touch LICENSE NOTICE LICENSING.md DISCLAIMER.md packaging/container/uv-LICENSE-MIT.txt packaging/container/bashrc.sh
touch deploy/seccomp/olivares-sessions.json deploy/apparmor/olivares-sessions.conf
touch modules/documents/requirements.txt modules/documents/MarkItDown-LICENSE.txt
cat > .goreleaser.yaml <<Y
builds:
  - id: olivares
    binary: olivares
dockers:
  - id: base
    ids: [olivares]
    dockerfile: Dockerfile.release
    extra_files: [LICENSE, NOTICE, extra.txt, .license-notices/NOTICE-community]
Y
'
run_case "caller assembles its context by hand" 1 "$RUNTIME"'
printf "FROM scratch\nCOPY olivares /bin/\nCOPY LICENSE /doc/\n" > Dockerfile.release
printf "cp Dockerfile.release \"\$ctx/Dockerfile\"\ncp LICENSE \"\$ctx/\"\n" > scripts/qualify.sh'

run_case "helper lacks a COPY that GoReleaser provides" 1 "$RUNTIME"'
printf "FROM scratch\nCOPY olivares /bin/\nCOPY extra.txt /doc/\n" > Dockerfile.release
touch extra.txt
printf "cp Dockerfile.release \"\$ctx/Dockerfile\"\nbash scripts/assemble-runtime-context.sh \"\$ctx\" NOTICE\n" > scripts/qualify.sh'

run_case "helper covers every reached COPY (must not trigger)" 0 "$RUNTIME"'
printf "FROM scratch\nCOPY olivares /bin/\nCOPY LICENSE NOTICE /doc/\nCOPY .license-notices/NOTICE-community /doc/NOTICE\n" > Dockerfile.release
printf "cp Dockerfile.release \"\$ctx/Dockerfile\"\nbash scripts/assemble-runtime-context.sh \"\$ctx\" NOTICE\n" > scripts/qualify.sh'

run_case "caller copying packaging/container/Dockerfile.* without helper is caught" 1 "$RUNTIME"'
printf "FROM scratch\nCOPY olivares /bin/\nCOPY LICENSE /doc/\n" > Dockerfile.release
printf "cp packaging/container/Dockerfile.release \"\$ctx/Dockerfile\"\ncp LICENSE \"\$ctx/\"\n" > scripts/qualify.sh'

# --- 12-14 · MULTI-ARCH BASE SELECTOR (FROM --platform=... AS base-<arch>, TARGETARCH) -----
run_case "multi-arch base selector with goarch resolves cleanly" 0 '
cat > .goreleaser.yaml <<Y
builds:
  - id: olivares
    binary: olivares
dockers:
  - id: base-amd64
    ids: [olivares]
    goos: linux
    goarch: amd64
    dockerfile: Dockerfile.release
    extra_files: [LICENSE]
Y
cat > Dockerfile.release <<D
FROM --platform=linux/amd64/v2 quay.io/almalinuxorg/almalinux:10 AS base-amd64
FROM --platform=linux/arm64 quay.io/almalinuxorg/almalinux:10 AS base-arm64
FROM base-\${TARGETARCH} AS base
FROM scratch
COPY --from=base / /
COPY olivares /usr/local/bin/olivares
COPY LICENSE /usr/share/doc/
D
touch LICENSE'

run_case "multi-arch base selector still catches missing COPY in selected base" 1 '
cat > .goreleaser.yaml <<Y
builds:
  - id: olivares
    binary: olivares
dockers:
  - id: base-amd64
    ids: [olivares]
    goos: linux
    goarch: amd64
    dockerfile: Dockerfile.release
    extra_files: [LICENSE]
Y
cat > Dockerfile.release <<D
FROM --platform=linux/amd64/v2 quay.io/almalinuxorg/almalinux:10 AS base-amd64
COPY missing.txt /etc/
FROM --platform=linux/arm64 quay.io/almalinuxorg/almalinux:10 AS base-arm64
FROM base-\${TARGETARCH} AS base
FROM scratch
COPY --from=base / /
COPY olivares /usr/local/bin/olivares
COPY LICENSE /usr/share/doc/
D
touch LICENSE'

run_case "multi-arch base selector WITHOUT goarch or platform still refuses" 1 '
cat > .goreleaser.yaml <<Y
builds:
  - id: olivares
    binary: olivares
dockers:
  - id: base-no-arch
    ids: [olivares]
    dockerfile: Dockerfile.release
    extra_files: [LICENSE]
Y
cat > Dockerfile.release <<D
FROM --platform=linux/amd64/v2 quay.io/almalinuxorg/almalinux:10 AS base-amd64
FROM base-\${TARGETARCH} AS base
FROM scratch
COPY --from=base / /
COPY olivares /usr/local/bin/olivares
COPY LICENSE /usr/share/doc/
D
touch LICENSE'

echo "test-docker-context-sufficiency: $pass passed, $fail failed"
[ "$fail" -eq 0 ] || exit 1
