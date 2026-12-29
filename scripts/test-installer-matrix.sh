#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Hermetic DIST-24-05 battery.  It exercises the six decisions with fixtures;
# Docker userlands, the public release network path and hosted macOS stay CI-only.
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

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
lib="$root/scripts/installer-matrix-lib.sh"
scratch_parent="${OLIVARES_TEST_SCRATCH_ROOT:-${TMPDIR:-$(dirname -- "$root")}}"
mkdir -p "$scratch_parent"
scratch="$(mktemp -d "$scratch_parent/olivares-installer-matrix-test.XXXXXX")"
trap 'chmod -R u+w "$scratch" 2>/dev/null || true; rm -rf -- "$scratch"' EXIT
passes=0

ok() {
	passes=$((passes + 1))
	printf 'ok %d - %s\n' "$passes" "$1"
}

expect_rc() {
	want="$1"
	label="$2"
	shift 2
	set +e
	"$@" >"$scratch/out" 2>"$scratch/err"
	got=$?
	set -e
	if [[ "$got" -ne "$want" ]]; then
		printf 'not ok - %s (wanted rc=%s, got rc=%s)\n' "$label" "$want" "$got" >&2
		sed -n '1,120p' "$scratch/out" >&2
		sed -n '1,120p' "$scratch/err" >&2
		exit 1
	fi
	ok "$label"
}

# The first four pairs execute the production installer. curl and cosign are
# deterministic test doubles, but archive parsing, checksum selection, destination
# mutation and every fail-closed branch belong to scripts/install.sh itself.
# PR archives must qualify this head without consulting an unpublished tag.
pr_payload="$scratch/pr-payload"
mkdir -p "$pr_payload/scripts" "$pr_payload/packaging/service"
printf '#!/bin/sh\necho olivares PR archive\n' >"$pr_payload/olivares"
chmod 0755 "$pr_payload/olivares"
cp "$root/scripts/install-service.sh" "$pr_payload/scripts/"
cp "$root/packaging/service/"* "$pr_payload/packaging/service/"
tar -C "$pr_payload" -czf "$scratch/pr.tar.gz" olivares scripts/install-service.sh packaging/service
expect_rc 0 "PR archive qualifies this head's binary and bundled service assets" bash "$lib" candidate-archive \
	"$scratch/pr.tar.gz" "$pr_payload/olivares" "$scratch/pr-extracted"
cmp "$pr_payload/olivares" "$scratch/pr-extracted/olivares"
cmp "$root/scripts/install-service.sh" "$scratch/pr-extracted/scripts/install-service.sh"
printf 'different head\n' >"$scratch/other-head"
expect_rc 1 "PR archive from another head is rejected" bash "$lib" candidate-archive \
	"$scratch/pr.tar.gz" "$scratch/other-head" "$scratch/wrong-head"
tar -C "$pr_payload" -czf "$scratch/pr-missing-service.tar.gz" olivares
expect_rc 1 "PR archive without its service assets is rejected" bash "$lib" candidate-archive \
	"$scratch/pr-missing-service.tar.gz" "$pr_payload/olivares" "$scratch/missing-service"
expect_rc 1 "missing PR archive is a failure, never a published-release fallback" bash "$lib" candidate-archive \
	"$scratch/missing.tar.gz" "$pr_payload/olivares" "$scratch/missing-archive"

# Exercise the exact payload selector used by the hosted/container entrypoint.
# curl is only the unavailable external port; archive parsing/install are real.
mkdir -p "$scratch/pr-fakebin" "$scratch/pr-home/.local/bin"
cat >"$scratch/pr-fakebin/curl" <<'PRCURL'
#!/bin/sh
printf '%s\n' "$*" >>"$MATRIX_CURL_TRACE"
exit 22
PRCURL
chmod 0755 "$scratch/pr-fakebin/curl"
payload_env=(HOME="$scratch/pr-home" MATRIX_CURL_TRACE="$scratch/pr-curl.trace"
	PATH="$scratch/pr-fakebin:/usr/bin:/bin")
expect_rc 0 "PR payload installs even when the published tag is unavailable" \
	env "${payload_env[@]}" bash "$lib" payload "$pr_payload/olivares" "$scratch/pr.tar.gz" \
	"$scratch/pr-install" 1.8.0 linux
[[ ! -e "$scratch/pr-curl.trace" ]]
cmp "$pr_payload/olivares" "$scratch/pr-home/.local/bin/olivares"
expect_rc 1 "bad PR payload never falls back to a published download" \
	env "${payload_env[@]}" bash "$lib" payload "$scratch/other-head" "$scratch/pr.tar.gz" \
	"$scratch/pr-bad-install" 1.8.0 linux
[[ ! -e "$scratch/pr-curl.trace" ]]
expect_rc 2 "published payload still fails as unmeasurable for an unavailable tag" \
	env "${payload_env[@]}" bash "$lib" payload "$pr_payload/olivares" "" \
	"$scratch/public-install" 1.8.0 linux
grep -Fq '/releases/download/1.8.0/checksums.txt' "$scratch/pr-curl.trace"
grep -Fq 'COULD NOT LOOK' "$scratch/err"

fixture="$scratch/release"
payload="$scratch/payload"
fakebin="$scratch/fakebin"
mkdir -p "$fixture" "$payload" "$fakebin" "$scratch/tmp" "$scratch/home"
archive=olivares_1.8.0_linux_amd64.tar.gz
release_identity='https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.8.0'
sudo_sentinel="$scratch/sudo-ran"

cat >"$fakebin/curl" <<'FAKECURL'
#!/bin/sh
set -eu
url=""
dest=""
while [ "$#" -gt 0 ]; do
	case "$1" in
		-o) dest="$2"; shift 2 ;;
		https://*) url="$1"; shift ;;
		*) shift ;;
	esac
done
[ -n "$url" ] && [ -n "$dest" ]
cp "$INSTALLER_FIXTURE/${url##*/}" "$dest"
FAKECURL
cat >"$fakebin/cosign" <<'FAKECOSIGN'
#!/bin/sh
set -eu
certificate=""
exact_identity=""
regexp_identity=""
issuer=""
while [ "$#" -gt 0 ]; do
	case "$1" in
		--certificate) certificate="$2"; shift 2 ;;
		--certificate-identity) exact_identity="$2"; shift 2 ;;
		--certificate-identity-regexp) regexp_identity="$2"; shift 2 ;;
		--certificate-oidc-issuer) issuer="$2"; shift 2 ;;
		*) shift ;;
	esac
done
[ -r "$certificate" ] && [ "$issuer" = 'https://token.actions.githubusercontent.com' ]
if [ -n "$exact_identity" ]; then
	if [ "$(cat "$certificate")" != "$exact_identity" ]; then
		printf '%s\n' 'cosign fixture: certificate identity does not match' >&2
		exit 1
	fi
elif [ -n "$regexp_identity" ]; then
	if ! grep -Eq -- "$regexp_identity" "$certificate"; then
		printf '%s\n' 'cosign fixture: certificate identity does not match' >&2
		exit 1
	fi
else
	printf '%s\n' 'cosign fixture: missing certificate identity constraint' >&2
	exit 1
fi
FAKECOSIGN
cat >"$fakebin/sudo" <<'FAKESUDO'
#!/bin/sh
: >"$SUDO_SENTINEL"
exit 97
FAKESUDO
chmod 0755 "$fakebin/curl" "$fakebin/cosign" "$fakebin/sudo"

write_checksums() {
	digest="$(sha256sum "$fixture/$archive" | awk '{print $1}')"
	printf '%s  %s\n' "$digest" "$archive" >"$fixture/checksums.txt"
}
write_good_release() {
	cat >"$payload/olivares" <<'FAKEOLIVARES'
#!/bin/sh
if [ "${1:-}" = version ]; then
	printf '%s\n' 'olivares 1.8.0 fixture'
	exit 0
fi
exit 2
FAKEOLIVARES
	chmod 0755 "$payload/olivares"
	tar -C "$payload" -czf "$fixture/$archive" olivares
	write_checksums
	printf '%s\n' "$release_identity" >"$fixture/checksums.txt.pem"
	printf '%s\n' 'fixture-signature' >"$fixture/checksums.txt.sig"
}
common_env=(
	HOME="$scratch/home"
	TMPDIR="$scratch/tmp"
	PATH="$fakebin:/usr/bin:/bin"
	INSTALLER_FIXTURE="$fixture"
	SUDO_SENTINEL="$sudo_sentinel"
	OLIVARES_OS=linux
	OLIVARES_ARCH=amd64
	OLIVARES_GITHUB_URL=https://fixture.invalid
)
run_installer() {
	env "${common_env[@]}" /bin/sh "$root/scripts/install.sh" --version 1.8.0 "$@"
}

# i. Change the downloaded archive after the signed checksum manifest was created.
write_good_release
expect_rc 0 "checksum control: production installer accepts signed bytes" run_installer \
	--bindir "$scratch/bin-checksum"
printf 'checksum mutant\n' >>"$fixture/$archive"
expect_rc 1 "mutant i: production installer rejects changed bytes" run_installer \
	--bindir "$scratch/bin-checksum-mutant"
grep -Fq 'checksum mismatch' "$scratch/err"

# ii. Keep a valid-looking certificate, but give it another workflow identity.
write_good_release
expect_rc 0 "identity control: production installer accepts reviewed workflow" run_installer \
	--bindir "$scratch/bin-identity"
printf '%s\n' 'https://github.com/example/fork/.github/workflows/release.yml@refs/tags/1.8.0' \
	>"$fixture/checksums.txt.pem"
expect_rc 1 "mutant ii: production installer rejects another cosign identity" run_installer \
	--bindir "$scratch/bin-identity-mutant"
grep -Fq 'certificate identity does not match' "$scratch/err"
printf '%s\n' 'https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.7.0' \
	>"$fixture/checksums.txt.pem"
expect_rc 1 "mutant ii-b: production installer rejects a valid signature from another release tag" run_installer \
	--bindir "$scratch/bin-identity-other-tag"
grep -Fq 'certificate identity does not match' "$scratch/err"

# iii. Sign the checksum row for a readable archive that lacks top-level olivares.
write_good_release
expect_rc 0 "archive control: production installer extracts top-level olivares" run_installer \
	--bindir "$scratch/bin-archive"
printf '%s\n' 'not the binary' >"$payload/README"
tar -C "$payload" -czf "$fixture/$archive" README
write_checksums
expect_rc 1 "mutant iii: production installer rejects archive without olivares" run_installer \
	--bindir "$scratch/bin-archive-mutant"
grep -Fq 'could not extract olivares into' "$scratch/err"

# iv. /proc is not a writable install destination even for uid 0. A fake sudo in
# PATH records any forbidden escalation attempt.
write_good_release
expect_rc 0 "destination control: production installer accepts writable path" run_installer \
	--bindir "$scratch/bin-destination"
expect_rc 1 "mutant iv: production installer refuses unwritable destination" run_installer \
	--bindir /proc/self
grep -Fq 'choose a writable --bindir' "$scratch/err"
expect_rc 0 "destination control: sudo sentinel was not invoked" bash "$lib" no-sudo "$sudo_sentinel"

# v. The expected available version comes from the trusted signed-channel fixture; changing
# only that field must not retain a green doctor verdict in the matrix assertion.
cat >"$scratch/doctor-good.json" <<'JSON'
{"schema":"olivares.ai/doctor/v1","overall":"healthy","checks":[{"name":"update-channel","status":"pass","detail":"current=1.8.0 available=1.9.0 status=upgrade-available"}]}
JSON
cat >"$scratch/doctor-fake-available.json" <<'JSON'
{"schema":"olivares.ai/doctor/v1","overall":"healthy","checks":[{"name":"update-channel","status":"pass","detail":"current=1.8.0 available=24.0.0 status=upgrade-available"}]}
JSON
expect_rc 0 "OTA control: trusted available version matches" bash "$lib" doctor \
	"$scratch/doctor-good.json" 1.8.0 1.9.0 upgrade-available
expect_rc 1 "mutant v: falsified OTA available version is rejected" bash "$lib" doctor \
	"$scratch/doctor-fake-available.json" 1.8.0 1.9.0 upgrade-available
grep -Fq 'differs from trusted fixture' "$scratch/err"

# vi. Known userlands are measurable; an unknown one is the explicit third answer.
printf 'ID=debian\n' >"$scratch/os-release"
expect_rc 0 "platform control: Debian fixture is measurable" bash "$lib" platform debian "$scratch/os-release"
expect_rc 2 "mutant vi: unsupported distro is not reported green" bash "$lib" platform plan9 "$scratch/os-release"
grep -Fq 'COULD NOT LOOK' "$scratch/err"

# vii. The release train qualifies a DRAFT: its signed assets served from a directory (install.sh's
# OLIVARES_GITHUB_URL) through the real curl, verified by the production installer like a published release.
# Another repository's draft (the private rehearsal) verifies only under that repository's identity, given by
# --release-repository, which olivaresai/olivares itself never gets.
command -v curl >/dev/null || { printf 'not ok - vii needs curl for file:// downloads\n' >&2; exit 1; }
draft_root="$scratch/draft"
draft_dir="$draft_root/olivaresai/olivares/releases/download/1.8.0"
mkdir -p "$draft_dir" "$scratch/draft-fakebin" "$scratch/draft-home/.local/bin"
cp "$fakebin/cosign" "$fakebin/sudo" "$scratch/draft-fakebin/"
write_good_release
cp "$fixture/$archive" "$fixture/checksums.txt" "$fixture/checksums.txt.pem" "$fixture/checksums.txt.sig" "$draft_dir/"
draft_env=(HOME="$scratch/draft-home" TMPDIR="$scratch/tmp" PATH="$scratch/draft-fakebin:/usr/bin:/bin"
	SUDO_SENTINEL="$sudo_sentinel" OLIVARES_ARCH=amd64 OLIVARES_GITHUB_URL="file://$draft_root")
expect_rc 0 "draft control: the payload installs the draft's signed binary from a local directory" \
	env "${draft_env[@]}" bash "$lib" payload "$payload/olivares" "" "$scratch/draft-install" 1.8.0 linux
cmp "$payload/olivares" "$scratch/draft-home/.local/bin/olivares"
printf 'draft mutant\n' >>"$draft_dir/$archive"
expect_rc 1 "mutant vii: a draft archive changed after signing is refused" \
	env "${draft_env[@]}" bash "$lib" payload "$payload/olivares" "" "$scratch/draft-install-2" 1.8.0 linux
grep -Fq 'checksum mismatch' "$scratch/err"
cp "$fixture/$archive" "$draft_dir/"
rehearsal_identity='https://github.com/example/release-mirror/.github/workflows/release.yml@refs/tags/1.8.0'
printf '%s\n' "$rehearsal_identity" >"$draft_dir/checksums.txt.pem"
expect_rc 1 "mutant vii: another repository's draft fails the production identity" \
	env "${draft_env[@]}" bash "$lib" payload "$payload/olivares" "" "$scratch/draft-install-3" 1.8.0 linux
grep -Fq 'certificate identity does not match' "$scratch/err"
rehearsal_rx='^https://github\.com/example/release-mirror/\.github/workflows/release\.yml@refs/tags/1\.8\.0$'
expect_rc 0 "rehearsal control: that draft verifies under its own repository's identity" \
	env "${draft_env[@]}" OLIVARES_CERT_IDENTITY="$rehearsal_rx" bash "$lib" payload "$payload/olivares" "" \
	"$scratch/draft-install-4" 1.8.0 linux
expect_rc 2 "--release-repository never names olivaresai/olivares" bash "$root/scripts/installer-matrix-ci.sh" \
	--family debian --release-version 1.8.0 --release-assets "$draft_dir" --release-repository olivaresai/olivares
grep -Fq 'names another repository' "$scratch/err"
expect_rc 2 "--release-repository needs the draft's assets" bash "$root/scripts/installer-matrix-ci.sh" \
	--family debian --release-version 1.8.0 --release-repository example/release-mirror
expect_rc 2 "--release-assets refuses a directory without checksums.txt" bash "$root/scripts/installer-matrix-ci.sh" \
	--family debian --release-version 1.8.0 --release-assets "$scratch/draft-home"
# The candidate the legs run after the installer is the draft's own binary, checked against checksums.txt.
expect_rc 0 "draft candidate: the draft's binary, extracted after its digest matched" \
	bash "$root/scripts/installer-matrix-draft-candidate.sh" "$draft_dir" 1.8.0 linux amd64 "$scratch/draft-candidate"
cmp "$payload/olivares" "$scratch/draft-candidate/olivares"
printf 'candidate mutant\n' >>"$draft_dir/$archive"
expect_rc 1 "mutant vii: a draft candidate whose archive changed after signing is refused" \
	bash "$root/scripts/installer-matrix-draft-candidate.sh" "$draft_dir" 1.8.0 linux amd64 "$scratch/draft-candidate-2"
grep -Fq 'checksums.txt lists' "$scratch/err"
expect_rc 1 "a draft without the platform's archive is refused" \
	bash "$root/scripts/installer-matrix-draft-candidate.sh" "$draft_dir" 1.8.0 darwin arm64 "$scratch/draft-candidate-3"

# viii. AppArmor host pre-flight and Docker failure diagnosis (failing case from published 1.0.0 runs):
# an unloaded olivares-sessions profile must report COULD NOT LOOK (exit 2) before or after docker run,
# and a published Linux run must accept no --candidate (never overwriting published bytes with a checkout build).
aa_fakebin="$scratch/aa-fakebin"
aa_dir="$scratch/apparmor-unloaded"
aa_loaded="$scratch/apparmor-loaded"
mkdir -p "$aa_fakebin" "$aa_dir" "$aa_loaded"
cat >"$aa_fakebin/docker" <<'FAKEDOCKER'
#!/bin/sh
printf '%s\n' "$*" >>"$MATRIX_DOCKER_TRACE"
case "${FAKE_DOCKER_MODE:-ok}" in
	apparmor-error)
		printf '%s\n' 'docker: Error response from daemon: unable to apply apparmor profile: apparmor failed to apply profile: no such file or directory' >&2
		exit 127
		;;
	*)
		exit 0
		;;
esac
FAKEDOCKER
cat >"$aa_fakebin/cosign" <<'FAKECOSIGN2'
#!/bin/sh
exit 0
FAKECOSIGN2
chmod 0755 "$aa_fakebin/docker" "$aa_fakebin/cosign"
printf 'docker-default (enforce)\n' >"$aa_dir/profiles"
expect_rc 2 "mutant viii-a: unloaded olivares-sessions profile stops with COULD NOT LOOK before docker run" \
	env PATH="$aa_fakebin:/usr/bin:/bin" OLIVARES_COSIGN_BIN="$aa_fakebin/cosign" \
	OLIVARES_APPARMOR_DIR="$aa_dir" MATRIX_DOCKER_TRACE="$scratch/docker-unloaded.trace" \
	bash "$root/scripts/installer-matrix-ci.sh" --family debian --image debian:stable-slim --release-version 1.8.0
grep -Fq 'COULD NOT LOOK — AppArmor profile olivares-sessions is not loaded' "$scratch/err"
[[ ! -e "$scratch/docker-unloaded.trace" ]]

# Even when securityfs profiles cannot be read by an unprivileged user (mode 0444 with CAP_MAC_ADMIN
# check returning EACCES on Linux), a Docker AppArmor error still exits 2 (COULD NOT LOOK), not 127.
touch "$aa_loaded/profiles"
chmod 0000 "$aa_loaded/profiles"
expect_rc 2 "mutant viii-b: unreadable profiles falls through to docker run and reports AppArmor error as COULD NOT LOOK" \
	env PATH="$aa_fakebin:/usr/bin:/bin" OLIVARES_COSIGN_BIN="$aa_fakebin/cosign" \
	OLIVARES_APPARMOR_DIR="$aa_loaded" FAKE_DOCKER_MODE=apparmor-error \
	MATRIX_DOCKER_TRACE="$scratch/docker-err.trace" \
	bash "$root/scripts/installer-matrix-ci.sh" --family debian --image debian:stable-slim --release-version 1.8.0
grep -Fq 'COULD NOT LOOK — Docker could not apply AppArmor profile olivares-sessions' "$scratch/err"
grep -Fq -- '--security-opt apparmor=olivares-sessions' "$scratch/docker-err.trace"

# Control: with olivares-sessions loaded, a published run without --candidate reaches docker run cleanly
# with empty MATRIX_CANDIDATE so the installed published binary is never replaced.
chmod 0644 "$aa_loaded/profiles"
printf 'docker-default (enforce)\nolivares-sessions (enforce)\n' >"$aa_loaded/profiles"
expect_rc 0 "AppArmor control: loaded olivares-sessions admits published run without --candidate" \
	env PATH="$aa_fakebin:/usr/bin:/bin" OLIVARES_COSIGN_BIN="$aa_fakebin/cosign" \
	OLIVARES_APPARMOR_DIR="$aa_loaded" FAKE_DOCKER_MODE=ok \
	MATRIX_DOCKER_TRACE="$scratch/docker-ok.trace" \
	bash "$root/scripts/installer-matrix-ci.sh" --family debian --image debian:stable-slim --release-version 1.8.0
grep -Fq -- '--env MATRIX_CANDIDATE=' "$scratch/docker-ok.trace"
! grep -Fq '/matrix/candidate/olivares' "$scratch/docker-ok.trace"

# Exact installed-version comparison (1.0.1 must not match 1.0.10 or prerelease/prefix substrings).
ver_dir="$scratch/version-checks"
mkdir -p "$ver_dir"
printf '%s\n' 'olivares 1.0.1 Olivares AI Community (commit 00d436a6a, built 2026-12-08T18:10:00Z, linux/amd64, go1.26.0, fips140=off)' >"$ver_dir/exact.log"
printf '%s\n' 'olivares 1.0.1' >"$ver_dir/bare.log"
printf '%s\n%s\n' 'olivares 1.0.1 Olivares AI Community (commit 00d436a6a)' 'WARNING: extra line' >"$ver_dir/multiline.log"
printf '%s\n' 'olivares 1.0.10 Olivares AI Community (commit 00d436a6a, built 2026-12-08T18:10:00Z)' >"$ver_dir/prefix-10.log"
printf '%s\n' 'olivares 1.0.1-rc.1 Olivares AI Community (commit 00d436a6a)' >"$ver_dir/rc.log"
printf '%s\n' 'olivares 11.0.1 Olivares AI Community (commit 00d436a6a)' >"$ver_dir/leading-digit.log"
printf '%s\n' 'olivares v1.0.1 Olivares AI Community (commit 00d436a6a)' >"$ver_dir/v-prefix.log"
printf '%s\n' 'olivares 1.0.1.0 Olivares AI Community (commit 00d436a6a)' >"$ver_dir/extra-dot.log"
printf '%s\n' 'warning: expected 1.0.1' >"$ver_dir/wrong-prog.log"
: >"$ver_dir/empty.log"
expect_rc 0 "exact version: full olivares 1.0.1 line passes" bash "$lib" version "$ver_dir/exact.log" 1.0.1
expect_rc 0 "exact version: bare olivares 1.0.1 line passes" bash "$lib" version "$ver_dir/bare.log" 1.0.1
expect_rc 0 "exact version: multiline output with exact first line passes" bash "$lib" version "$ver_dir/multiline.log" 1.0.1
expect_rc 1 "exact version: 1.0.10 does not match 1.0.1" bash "$lib" version "$ver_dir/prefix-10.log" 1.0.1
expect_rc 1 "exact version: 1.0.1-rc.1 does not match 1.0.1" bash "$lib" version "$ver_dir/rc.log" 1.0.1
expect_rc 1 "exact version: 11.0.1 does not match 1.0.1" bash "$lib" version "$ver_dir/leading-digit.log" 1.0.1
expect_rc 1 "exact version: v1.0.1 does not match 1.0.1" bash "$lib" version "$ver_dir/v-prefix.log" 1.0.1
expect_rc 1 "exact version: 1.0.1.0 does not match 1.0.1" bash "$lib" version "$ver_dir/extra-dot.log" 1.0.1
expect_rc 1 "exact version: wrong first token containing 1.0.1 is refused" bash "$lib" version "$ver_dir/wrong-prog.log" 1.0.1
expect_rc 1 "exact version: empty version output is refused" bash "$lib" version "$ver_dir/empty.log" 1.0.1
expect_rc 2 "exact version: malformed expected version is COULD NOT LOOK" bash "$lib" version "$ver_dir/exact.log" 1.0.1x

# The draft legs' checkout contract (check-installer-matrix.sh): on a copy of the files it reads, the workflow as it is
# passes, and each way of letting a handed ref run before it is proven the release's own tagged commit is refused.
contract="$scratch/contract"
for path in .github/workflows/installer-matrix.yml .github/workflows/release.yml .github/workflows/release-train.yml \
	scripts/installer-matrix-lib.sh scripts/installer-matrix-ci.sh scripts/check-installer-matrix.sh \
	scripts/test-installer-matrix.sh Taskfile.yml INSTALL.md docs/RELEASE-INSTALLER.md \
	docs-site/src/content/docs/how-to/install-from-packages.md; do
	mkdir -p "$contract/$(dirname -- "$path")"
	cp "$root/$path" "$contract/$path"
done
pristine="$scratch/installer-matrix.yml"
cp "$contract/.github/workflows/installer-matrix.yml" "$pristine"
# mutate LEGS OLD NEW: replace OLD by NEW in the pristine workflow, in both legs (all) or the macOS leg only (macos).
mutate() {
	python3 - "$pristine" "$contract/.github/workflows/installer-matrix.yml" "$@" <<'MUT'
import sys
src, dst, legs, old, new = sys.argv[1:6]
text = open(src, encoding="utf-8").read()
assert text.count(old) == 2, f"the mutant's anchor is not in both legs: {old!r}"
if legs == "macos":
    head, sep, tail = text.partition("macos-installer:\n")
    text = head + sep + tail.replace(old, new, 1)
else:
    text = text.replace(old, new)
open(dst, "w", encoding="utf-8").write(text)
MUT
}
contract_check() { env OLIVARES_ROOT="$contract" bash "$root/scripts/check-installer-matrix.sh"; }
expect_rc 0 "checkout control: the draft legs' checkout and proof as they are pass the contract" contract_check
fetch_tags="          fetch-tags: \${{ inputs.draft_release != '' }}
"
tag_proof='          tagged="$(git rev-parse -q --verify "refs/tags/${DRAFT_RELEASE}^{commit}" || true)"
          if [[ "$tagged" != "$DRAFT_COMMIT" ]]; then
            echo "::error::${DRAFT_COMMIT} is not the commit of this repository'"'"'s tag ${DRAFT_RELEASE} (${tagged:-no such tag})"
            exit 1
          fi
'
move='          git checkout --quiet --detach "$DRAFT_COMMIT"
'
semver='          if [[ ! "$DRAFT_RELEASE" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then'
head_check='          if [[ "$head" != "$DRAFT_COMMIT" ]]; then'
mutate all "$fetch_tags" "          ref: \${{ inputs.draft_commit }}
$fetch_tags"
expect_rc 1 "mutant ix-a: a checkout of the handed commit is refused" contract_check
mutate macos "$fetch_tags" "          ref: \${{ inputs.draft_commit }}
$fetch_tags"
expect_rc 1 "mutant ix-a: a handed ref in the macOS leg alone is refused" contract_check
mutate all "$tag_proof" ""
expect_rc 1 "mutant ix-b: the comparison with this repository's tag removed is refused" contract_check
mutate macos "$tag_proof" ""
expect_rc 1 "mutant ix-b: the tag comparison removed from the macOS leg alone is refused" contract_check
mutate all "$tag_proof$move" "$move$tag_proof"
expect_rc 1 "mutant ix-c: the move to the commit before the tag comparison is refused" contract_check
mutate all "$fetch_tags" "          fetch-tags: true
"
expect_rc 1 "mutant ix-d: tags fetched on every event, not only for a draft qualification, is refused" contract_check
mutate all "$semver" '          if [[ ! "$DRAFT_RELEASE" =~ ^[0-9.]+$ ]]; then'
expect_rc 1 "mutant ix-e: a release that is not MAJOR.MINOR.PATCH accepted is refused" contract_check
mutate macos "$head_check" '          if false; then'
expect_rc 1 "mutant ix-f: the HEAD == DRAFT_COMMIT assertion dropped from the macOS leg is refused" contract_check
mutate all "$move" '          git checkout --quiet "$DRAFT_COMMIT"
'
expect_rc 1 "mutant ix-g: a checkout of the commit that is not detached is refused" contract_check
mutate all "      - name: the draft legs run the release's own commit
" "      - run: bash scripts/installer-matrix-ci.sh --help
      - name: the draft legs run the release's own commit
"
expect_rc 1 "mutant ix-h: a step of the checkout run before the proof is refused" contract_check
# append TEXT: the pristine workflow with TEXT after its last line (a step of the macOS leg, or a job when TEXT
# starts at two spaces).
append() {
	cp "$pristine" "$contract/.github/workflows/installer-matrix.yml"
	printf '%s' "$1" >>"$contract/.github/workflows/installer-matrix.yml"
}
# A third job outside the two legs runs outside their proof: handed the release (the house spelling) or the commit
# (any spelling), it can run code that was never proven the release's own tagged commit.
append '
  extra:
    uses: ./.github/workflows/installer-extra.yml
    with:
      release: ${{ inputs.draft_release }}
'
expect_rc 1 "mutant ix-i: a third job, a reusable workflow handed the release, is refused" contract_check
append '
  extra:
    uses: ./.github/workflows/installer-extra.yml
    with:
      commit: ${{inputs.draft_commit}}
'
expect_rc 1 "mutant ix-j: a third job handed the commit, unspaced, is refused" contract_check
append "
  extra:
    uses: ./.github/workflows/installer-extra.yml
    with:
      commit: \${{ inputs['draft_commit'] }}
"
expect_rc 1 "mutant ix-k: a third job handed the commit by index, is refused" contract_check
python3 - "$pristine" "$contract/.github/workflows/installer-matrix.yml" <<'MUT'
import sys
text = open(sys.argv[1], encoding="utf-8").read()
open(sys.argv[2], "w", encoding="utf-8").write(text.split("\n  macos-installer:\n", 1)[0] + "\n")
MUT
expect_rc 1 "mutant ix-l: the macOS leg removed is refused" contract_check
# Inside a leg, after its proof: the commit read again under another spelling, or the checkout moved by a git command
# with git's own options before it, or an action handed a ref in a flow mapping.
later_step() {
	append "      - name: a later step
        env:
          C: $1
        run: git rev-parse HEAD
"
}
later_step "\${{ inputs['draft_commit'] }}"
expect_rc 1 "mutant ix-m: the commit read by index in a later step is refused" contract_check
later_step '${{ INPUTS.Draft_Commit }}'
expect_rc 1 "mutant ix-m: the commit read in another case in a later step is refused" contract_check
later_step '${{ github.event.inputs.draft_commit }}'
expect_rc 1 "mutant ix-m: the commit read through the event in a later step is refused" contract_check
later_step '${{ toJSON(inputs) }}'
expect_rc 1 "mutant ix-m: the whole inputs context read in a later step is refused" contract_check
append '      - name: a later step
        run: git -c advice.detachedHead=false checkout --quiet "$C"
'
expect_rc 1 "mutant ix-n: a later git -c … checkout is refused" contract_check
append '      - name: a later step
        run: git -C "$GITHUB_WORKSPACE" checkout --quiet "$C"
'
expect_rc 1 "mutant ix-n: a later git -C … checkout is refused" contract_check
append '      - uses: ./.github/actions/prepare
        with: { ref: "${{ github.head_ref }}" }
'
expect_rc 1 "mutant ix-o: an action handed a ref in a flow mapping is refused" contract_check
mutate all "        timeout-minutes: 1
        shell: bash
" "        timeout-minutes: 1
        shell: sh
"
expect_rc 1 "mutant ix-p: the proof run by sh, where [[ is not a test, is refused" contract_check
# The proof names its own shell: left to the workflow's `defaults.run.shell`, a change there (to sh) would run it
# where every `[[` guard is skipped.
mutate all "        timeout-minutes: 1
        shell: bash
" "        timeout-minutes: 1
"
expect_rc 1 "mutant ix-r: the proof left to the workflow's default shell is refused" contract_check
# A refused proof ends its leg. A later step whose `if:` calls a status function runs after the refusal, with the
# release name it was handed and never proven: it can fetch that name and run it.
status_step() {
	append "      - name: a later step
        if: $1
        env:
          R: \${{ inputs.draft_release }}
        run: git clone --branch \"\$R\" \"\$GITHUB_SERVER_URL/\$GITHUB_REPOSITORY\" rel && bash rel/scripts/installer-matrix-ci.sh
"
}
status_step 'always()'
expect_rc 1 "mutant ix-s: a later step run with always() after a refused proof is refused" contract_check
status_step 'failure()'
expect_rc 1 "mutant ix-s: a later step run with failure() after a refused proof is refused" contract_check
status_step '${{ !cancelled() }}'
expect_rc 1 "mutant ix-s: a later step run with !cancelled() after a refused proof is refused" contract_check
status_step '${{ !SUCCESS() }}'
expect_rc 1 "mutant ix-s: a later step run with !success(), in another case, after a refused proof is refused" contract_check
append '      - name: a later step
        if: always()
        uses: ./.github/actions/prepare
        with:
          tag: ${{ inputs.draft_release }}
'
expect_rc 1 "mutant ix-s: another action handed the release with always() is refused" contract_check
# A git command that moves or fetches the checkout, outside the proof, under each spelling the reading must see:
# a clone, a quoted option value with a space, a line continuation, the name quoted.
move_step() {
	append "      - name: a later step
        env:
          R: \${{ inputs.draft_release }}
        run: |
          $1
"
}
move_step 'git clone --branch "$R" "$GITHUB_SERVER_URL/$GITHUB_REPOSITORY" rel && bash rel/scripts/installer-matrix-ci.sh'
expect_rc 1 "mutant ix-t: a later git clone is refused" contract_check
move_step "git -c 'user.name=A B' checkout \"\$R\" && bash scripts/install.sh"
expect_rc 1 "mutant ix-t: a later git -c with a quoted value and a space, then checkout, is refused" contract_check
move_step 'git \
            checkout "$R" && bash scripts/install.sh'
expect_rc 1 "mutant ix-t: a later git checkout split over a line continuation is refused" contract_check
move_step '"git" checkout "$R" && bash scripts/install.sh'
expect_rc 1 "mutant ix-t: a later checkout by a quoted \"git\" is refused" contract_check
# Every refusal can be read: it names its cause, or the line of the contract that refused.
said() {
	if ! grep -Eq -- "$1" "$scratch/err"; then
		printf 'not ok - the refusal does not say /%s/\n' "$1" >&2
		sed -n '1,40p' "$scratch/err" >&2
		exit 1
	fi
	ok "the refusal says /$1/"
}
mutate all "    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
" "    steps:
      - uses: step-security/harden-runner@0123456789abcdef0123456789abcdef01234567 # v2.0.0
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
"
expect_rc 1 "mutant ix-u: a step placed before the checkout and its proof is refused" contract_check
said "linux-installer: a step runs before the checkout and its proof"
# A third leg, the macOS leg copied with its own checkout and proof, trips the line counts too: the job set answers.
third_leg="$(python3 - "$pristine" <<'LEG'
import sys
text = open(sys.argv[1], encoding="utf-8").read()
print(text[text.index("\n  macos-installer:\n") + 1:].replace("macos-installer", "extra", 1), end="")
LEG
)"
append "
$third_leg
"
expect_rc 1 "mutant ix-u: a third leg with its own checkout and proof is refused" contract_check
said "the workflow's jobs are \\['linux-installer', 'macos-installer', 'extra'\\]"
mutate all "cosign-release: 'v2.6.4'" "cosign-release: 'v2.6.5'"
expect_rc 1 "mutant ix-u: another cosign release is refused" contract_check
said "^FAIL: check-installer-matrix.sh:[0-9]+: assert \"cosign-release: 'v2.6.4'\" in workflow$"
# Control: a version bump of the pinned checkout action (a new commit id and its version comment) keeps the contract.
mutate all "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1" \
	"actions/checkout@0123456789abcdef0123456789abcdef01234567 # v7.0.2"
expect_rc 0 "checkout control: a bump of the checkout action's pin keeps the contract" contract_check
mutate all "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1" "actions/checkout@v7"
expect_rc 1 "mutant ix-q: the checkout action not pinned by a commit id is refused" contract_check
cp "$pristine" "$contract/.github/workflows/installer-matrix.yml"

# The live legs' stand-in systemctl. A leg fails when anything was recorded before --start, so the installer's
# question about the version leaves no record, and a start always does.
sed -n "/<<'FAKESYSTEMCTL'\$/,/^FAKESYSTEMCTL\$/p" "$root/scripts/installer-matrix-ci.sh" | sed '1d;$d' >"$scratch/systemctl"
chmod 0755 "$scratch/systemctl"
stand_in() {
	env MATRIX_INIT_TRACE="$scratch/init.trace" MATRIX_PID_FILE="$scratch/engine.pid" MATRIX_BINARY=/bin/true \
		MATRIX_DATA="$scratch/data" MATRIX_ENGINE_LOG="$scratch/engine.log" "$scratch/systemctl" "$@"
}
expect_rc 0 "the stand-in systemctl answers --version" stand_in --version
grep -Eq '^systemd [0-9]+' "$scratch/out" || { printf 'not ok - the stand-in names no systemd version\n' >&2; exit 1; }
[[ ! -e "$scratch/init.trace" ]] || { printf 'not ok - the version question was recorded as a start\n' >&2; exit 1; }
ok "the version question leaves no record"
for start in "enable --now olivares" "--user enable --now olivares"; do
	rm -f "$scratch/init.trace"
	# shellcheck disable=SC2086 # the words of one systemctl call
	expect_rc 0 "the stand-in systemctl starts: $start" stand_in $start
	grep -Fxq -- "$start" "$scratch/init.trace" || { printf 'not ok - a start left no record: %s\n' "$start" >&2; exit 1; }
	ok "a start is recorded: $start"
done

printf 'CI-ONLY: real 1.8.0 cosign/download/install, five Docker userlands, hosted macOS, actual service start and TLS doctor probes.\n'
printf '1..%d\n' "$passes"
