#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
set -euo pipefail
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
LC_ALL=C
export LC_ALL

repo_root="$(git rev-parse --show-toplevel)"
if [[ "${TMPDIR:-}" != /* || ! -d "$TMPDIR" ]]; then
	printf '%s\n' 'test-package-repositories: COULD NOT CHECK — TMPDIR must be an existing absolute directory' >&2
	exit 2
fi
for tool in python3 gpg openssl jq sha256sum diff cp mv; do
	command -v "$tool" >/dev/null 2>&1 || {
		printf 'test-package-repositories: COULD NOT CHECK — missing %s\n' "$tool" >&2
		exit 2
	}
done

scratch="$(mktemp -d "${TMPDIR:-}/dist24-06.XXXXXX")"
runner_like_tmp=""
unicode_tmp=""
bucket_server=""
# The renderer and the verifier place a gpg home in TMPDIR, and gpg-agent's socket path must
# fit sun_path (108 bytes). A caller's TMPDIR may be long, so both run with a short one, and the
# test keys (whose gpg homes are <key dir>/gnupg) are made there too: under a runner's TMPDIR
# their sockets do not fit wherever /run/user/UID is absent.
short_tmp="$(mktemp -d /tmp/g.XXXXXX)" || {
	printf '%s\n' 'test-package-repositories: COULD NOT CHECK — cannot create a short TMPDIR under /tmp' >&2
	exit 2
}
cleanup() {
	if [[ -n "$bucket_server" ]]; then
		kill "$bucket_server" 2>/dev/null || true
		wait "$bucket_server" 2>/dev/null || true
		bucket_server=""
	fi
	case "$short_tmp" in
	/tmp/g.*)
		gpgconf --kill all >/dev/null 2>&1 || true
		for key_home in "$short_tmp"/key-*/gnupg; do
			[[ -d "$key_home" ]] && { gpgconf --homedir "$key_home" --kill all >/dev/null 2>&1 || true; }
		done
		rm -rf -- "$short_tmp"
		;;
	*) printf 'test-package-repositories: refusing unsafe cleanup: %s\n' "$short_tmp" >&2 ;;
	esac
	for external_tmp in "$runner_like_tmp" "$unicode_tmp"; do
		[[ -n "$external_tmp" ]] || continue
		case "$external_tmp" in
		# language-data-begin: a runner directory named with an accented character, which the cleanup must match
		/dev/shm/package-repo-runner.*|/dev/shm/é*) rm -rf -- "$external_tmp" ;;
		# language-data-end
		*) printf 'test-package-repositories: refusing unsafe cleanup: %s\n' "$external_tmp" >&2 ;;
		esac
	done
	case "$scratch" in
	"${TMPDIR:-}"/dist24-06.*) rm -rf -- "$scratch" ;;
	*) printf 'test-package-repositories: refusing unsafe cleanup: %s\n' "$scratch" >&2 ;;
	esac
}
trap cleanup EXIT INT TERM
epoch=1704067200
valid_until=1735689600
version=1.9.0
checks=0

expect_rc() {
	local label="$1"
	local expected="$2"
	shift 2
	local actual
	set +e
	"$@" >"$scratch/$label.stdout" 2>"$scratch/$label.stderr"
	actual=$?
	set -e
	if [[ "$actual" -ne "$expected" ]]; then
		# A step that could not look (rc=2) keeps the battery at rc=2; it is never
		# reported as a finding.
		if [[ "$actual" -eq 2 ]]; then
			printf 'test-package-repositories: COULD NOT CHECK — %s could not look (rc=2, expected rc=%s)\n' \
				"$label" "$expected" >&2
			sed -n '1,20p' "$scratch/$label.stderr" >&2
			exit 2
		fi
		printf 'test-package-repositories: FINDING — %s expected rc=%s, got rc=%s\n' \
			"$label" "$expected" "$actual" >&2
		sed -n '1,20p' "$scratch/$label.stderr" >&2
		exit 1
	fi
	checks=$((checks + 1))
	printf 'ok %02d - %s (rc=%s)\n' "$checks" "$label" "$actual"
}

render() {
	local key_dir="$1"
	local assets="$2"
	local channel="$3"
	local out="$4"
	local rpm_tree=()
	[[ -z "${5:-}" ]] || rpm_tree=(--rpm-tree "$5")
	local extra_args=("${@:6}")
	# The renderer renames its output out of TMPDIR, so it writes inside the short TMPDIR and
	# the result then moves to OUT.
	local staged="$short_tmp/render-out"
	rm -rf -- "$staged"
	TMPDIR="$short_tmp" \
	OLIVARES_PACKAGE_REPO_TEST_ONLY=1 \
	OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE="$key_dir/descriptor.json" \
	OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE="$key_dir/openpgp-secret.asc" \
	OLIVARES_PACKAGE_REPO_APK_PRIVATE_KEY_FILE="$key_dir/apk-private.pem" \
	python3 "$repo_root/scripts/render-package-repositories.py" \
		--checksums "$assets/checksums.txt" \
		--artifact-dir "$assets" \
		--version "$version" \
		--channel "$channel" \
		--source-date-epoch "$epoch" \
		--valid-until-epoch "$valid_until" \
		--out "$staged" "${rpm_tree[@]}" "${extra_args[@]}" || return $?
	mv -- "$staged" "$out"
}

verify() {
	local key_dir="$1"
	local assets="$2"
	local channel="$3"
	local repository="$4"
	TMPDIR="$short_tmp" python3 "$repo_root/scripts/verify-package-repositories.py" \
		--repo-root "$repository" \
		--checksums "$assets/checksums.txt" \
		--artifact-dir "$assets" \
		--version "$version" \
		--channel "$channel" \
		--openpgp-key "$key_dir/openpgp-public.asc" \
		--apk-key "$key_dir/apk-public.pem" "${@:5}"
}

verify_s3() {
	verify "$@" --rpm-s3
}

expect_rc fixture-stable 0 python3 "$repo_root/scripts/package_repository_test_fixtures.py" \
	--out "$scratch/assets-stable" --variant stable
expect_rc fixture-security 0 python3 "$repo_root/scripts/package_repository_test_fixtures.py" \
	--out "$scratch/assets-security" --variant security
expect_rc key-one 0 env OLIVARES_PACKAGE_REPO_TEST_ONLY=1 \
	"$repo_root/scripts/generate-package-repository-test-key.sh" "$short_tmp/key-one"
expect_rc key-two 0 env OLIVARES_PACKAGE_REPO_TEST_ONLY=1 \
	"$repo_root/scripts/generate-package-repository-test-key.sh" "$short_tmp/key-two"

expect_rc render-stable 0 render "$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-stable"
expect_rc verify-stable 0 verify "$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-stable"
# The failing self-hosted runner had a 41-character TMPDIR. Recreate that length exactly under
# /dev/shm so this control is independent of the caller's path. With the old verifier prefix the
# gpg-agent socket exceeded sun_path; the shorter prefix plus --no-autostart must verify normally.
[[ -d /dev/shm ]] || {
	printf '%s\n' 'test-package-repositories: COULD NOT CHECK — /dev/shm is required for the runner-path control' >&2
	exit 2
}
runner_prefix='/dev/shm/package-repo-runner.'
runner_pad=$((41 - ${#runner_prefix} - 7))
[[ "$runner_pad" -ge 1 ]] || {
	printf '%s\n' 'test-package-repositories: FINDING — runner-path fixture no longer fits 41 characters' >&2
	exit 1
}
runner_like_tmp="$(mktemp -d "${runner_prefix}$(printf 'x%.0s' $(seq 1 "$runner_pad")).XXXXXX")" # mktemp-keep: runner_like_tmp removed by cleanup through external_tmp, behind its path guard
[[ "${#runner_like_tmp}" -eq 41 ]] || {
	printf 'test-package-repositories: FINDING — runner-path fixture has %s chars, expected 41\n' \
		"${#runner_like_tmp}" >&2
	exit 1
}
expect_rc verify-stable-runner-tmpdir 0 env TMPDIR="$runner_like_tmp" \
	python3 "$repo_root/scripts/verify-package-repositories.py" \
		--repo-root "$scratch/repo-stable" \
		--checksums "$scratch/assets-stable/checksums.txt" \
		--artifact-dir "$scratch/assets-stable" \
		--version "$version" \
		--channel stable \
		--openpgp-key "$short_tmp/key-one/openpgp-public.asc" \
		--apk-key "$short_tmp/key-one/apk-public.pem"

# Even with --no-autostart, some gpg builds connect to an existing agent after import. A path that
# cannot represent that socket is the third answer, with the length named instead of blaming a key
# that gpg imported successfully.
too_long_tmp="$scratch/$(printf 'l%.0s' $(seq 1 90))"
mkdir -p "$too_long_tmp"
expect_rc verify-too-long-tmpdir 2 env TMPDIR="$too_long_tmp" \
	python3 "$repo_root/scripts/verify-package-repositories.py" \
		--repo-root "$scratch/repo-stable" \
		--checksums "$scratch/assets-stable/checksums.txt" \
		--artifact-dir "$scratch/assets-stable" \
		--version "$version" \
		--channel stable \
		--openpgp-key "$short_tmp/key-one/openpgp-public.asc" \
		--apk-key "$short_tmp/key-one/apk-public.pem"
grep -q 'too long for gpg-agent' "$scratch/verify-too-long-tmpdir.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — long TMPDIR did not name gpg-agent length' >&2
	exit 1
}
# sun_path counts bytes, not Unicode code points. This homedir is short by character count but too
# long in UTF-8; a len(str(home)) guard would accept it and let gpg emit the opaque rc 2 again.
unicode_prefix='éééééééééééééééééééé'  # language-data: UTF-8 path-length fixture
unicode_tmp="$(mktemp -d "/dev/shm/$unicode_prefix.XXXXXX")" # mktemp-keep: unicode_tmp removed by cleanup through external_tmp, behind its path guard
expect_rc verify-nonascii-long-tmpdir 2 env TMPDIR="$unicode_tmp" \
	python3 "$repo_root/scripts/verify-package-repositories.py" \
		--repo-root "$scratch/repo-stable" \
		--checksums "$scratch/assets-stable/checksums.txt" \
		--artifact-dir "$scratch/assets-stable" \
		--version "$version" \
		--channel stable \
		--openpgp-key "$short_tmp/key-one/openpgp-public.asc" \
		--apk-key "$short_tmp/key-one/apk-public.pem"
grep -q 'bytes.*too long\|too long.*bytes' "$scratch/verify-nonascii-long-tmpdir.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — non-ASCII TMPDIR did not report a byte length' >&2
	exit 1
}
expect_rc render-stable-repeat 0 render \
	"$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-stable-repeat"
expect_rc deterministic-tree 0 diff -qr "$scratch/repo-stable" "$scratch/repo-stable-repeat"

expect_rc render-security 0 render \
	"$short_tmp/key-one" "$scratch/assets-security" security "$scratch/repo-security"
expect_rc verify-security 0 verify \
	"$short_tmp/key-one" "$scratch/assets-security" security "$scratch/repo-security"

# The publisher's rpm trees come from S3's signed path (publish-packages). The
# fixture trees are S3's own inside publish step, with stub Fedora tools and
# key one; render --rpm-tree adopts them, and verify --rpm-s3 checks them with
# S3's verifier and binds each rpm to its release asset's payload. The stub
# tools execute from TMPDIR; a host whose short TMPDIR is mounted noexec may
# name an exec-capable OLIVARES_EXEC_TMPDIR for that step alone.
s3_tmpdir="${OLIVARES_EXEC_TMPDIR:-$TMPDIR}"
[[ "$s3_tmpdir" == /* && -d "$s3_tmpdir" ]] || {
	printf '%s\n' 'test-package-repositories: COULD NOT CHECK — OLIVARES_EXEC_TMPDIR must be an existing absolute directory' >&2
	exit 2
}
for channel in stable security; do
	expect_rc "s3-rpm-$channel" 0 env OLIVARES_PACKAGE_REPO_TEST_ONLY=1 TMPDIR="$s3_tmpdir" \
		bash "$repo_root/scripts/test-rpm-repository.sh" --fixture-publish-tree \
		--assets "$scratch/assets-$channel" --version "$version" --key-dir "$short_tmp/key-one" \
		--out "$scratch/rpm-s3-$channel"
	expect_rc "render-$channel-s3" 0 render \
		"$short_tmp/key-one" "$scratch/assets-$channel" "$channel" "$scratch/repo-$channel-s3" "$scratch/rpm-s3-$channel"
	# The apt and apk trees are the same bytes whichever rpm path is used.
	for family in apt apk; do
		expect_rc "same-$family-$channel" 0 diff -r \
			"$scratch/repo-$channel/$channel/$family" "$scratch/repo-$channel-s3/$channel/$family"
	done
	expect_rc "verify-$channel-s3" 0 verify_s3 \
		"$short_tmp/key-one" "$scratch/assets-$channel" "$channel" "$scratch/repo-$channel-s3"
done

# Mutant 5: the unsigned rpm render is not an S3 tree.
expect_rc mutant-unsigned-rpm-as-s3 1 verify_s3 \
	"$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-stable"
# Mutant 6: an S3 rpm changed after its metadata was signed.
cp -a "$scratch/repo-stable-s3" "$scratch/repo-s3-changed"
printf 'x' >>"$scratch/repo-s3-changed/stable/rpm/x86_64/olivares_${version}_linux_amd64.rpm"
expect_rc mutant-s3-rpm-changed 1 verify_s3 \
	"$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-s3-changed"
# Mutant 9: a file outside S3's declared delivery set in an rpm arch tree.
cp -a "$scratch/repo-stable-s3" "$scratch/repo-s3-extra"
printf 'not delivered\n' >"$scratch/repo-s3-extra/stable/rpm/x86_64/extra-unsigned.txt"
expect_rc mutant-s3-rpm-extra-file 1 verify_s3 \
	"$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-s3-extra"
grep -q 'unexpected=\[.extra-unsigned.txt.\]' "$scratch/mutant-s3-rpm-extra-file.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — the extra-file mutant was refused for another reason' >&2
	exit 1
}
# Mutant 7: a consistently signed S3 tree whose rpm payload is not the release
# asset's. Its own metadata agrees; only the payload binding can refuse it.
cp -a "$scratch/assets-stable" "$scratch/assets-other"
printf 'x' >>"$scratch/assets-other/olivares_${version}_linux_amd64.rpm"
expect_rc s3-rpm-other-payload 0 env OLIVARES_PACKAGE_REPO_TEST_ONLY=1 TMPDIR="$s3_tmpdir" \
	bash "$repo_root/scripts/test-rpm-repository.sh" --fixture-publish-tree \
	--assets "$scratch/assets-other" --version "$version" --key-dir "$short_tmp/key-one" \
	--out "$scratch/rpm-s3-other"
expect_rc render-stable-other-payload 0 render \
	"$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-s3-other" "$scratch/rpm-s3-other"
expect_rc mutant-s3-rpm-other-payload 1 verify_s3 \
	"$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-s3-other"
grep -q 'payload of its authenticated release asset' "$scratch/mutant-s3-rpm-other-payload.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — the payload mutant was refused for another reason' >&2
	exit 1
}

# Each rpm-md tree serves its arch's olivares rpm and the noarch policy rpm (olivares-selinux, which
# the rpm requires on a host with SELinux's targeted policy): the manifest holds one record per
# served file, so the policy asset has one record in each arch tree, in both rpm paths.
policy_asset="olivares-selinux_${version}_linux_noarch.rpm"
for repository in repo-stable repo-stable-s3; do
	expect_rc "$repository-policy-in-each-tree" 0 test "$(jq -r --arg asset "$policy_asset" \
		'[.packages[] | select(.asset == $asset) | .repo_path | split("/")[2]] | sort | join(" ")' \
		"$scratch/$repository/stable/repository-manifest.json")" = "aarch64 x86_64"
done
expect_rc s3-delivery-names-both 0 test "$(jq -r '[.packages[].name] | join(" ")' \
	"$scratch/repo-stable-s3/stable/rpm/aarch64/delivery.json")" = "olivares olivares-documents olivares-selinux"
expect_rc s3-delivery-names-x86-64-server-set 0 test "$(jq -r '[.packages[].name] | join(" ")' \
	"$scratch/repo-stable-s3/stable/rpm/x86_64/delivery.json")" = "olivares olivares-appliance-base olivares-appliance-selinux olivares-documents olivares-selinux"
# SRV-D8 controls: refusing solo olivares-selinux, policy EVR drift, and olivares-logos in a shared release repo.
expect_rc fixture-without-appliance-policy 0 python3 "$repo_root/scripts/package_repository_test_fixtures.py" \
	--out "$scratch/assets-no-app-policy" --variant stable --without-appliance-policy
expect_rc control-release-without-appliance-policy 1 render \
	"$short_tmp/key-one" "$scratch/assets-no-app-policy" stable "$scratch/repo-no-app-policy"
expect_rc fixture-policy-evr-drift 0 python3 "$repo_root/scripts/package_repository_test_fixtures.py" \
	--out "$scratch/assets-evr-drift" --variant stable --policy-release 53.el10 --appliance-policy-release 52.el10
expect_rc control-policy-evr-drift 1 render \
	"$short_tmp/key-one" "$scratch/assets-evr-drift" stable "$scratch/repo-evr-drift"
grep -qF "EVR" "$scratch/control-policy-evr-drift.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — policy EVR drift was refused for another reason' >&2
	exit 1
}
expect_rc fixture-with-logos 0 python3 "$repo_root/scripts/package_repository_test_fixtures.py" \
	--out "$scratch/assets-with-logos" --variant stable --with-logos
expect_rc control-release-with-logos 1 render \
	"$short_tmp/key-one" "$scratch/assets-with-logos" stable "$scratch/repo-with-logos"
grep -qF "olivares-logos" "$scratch/control-release-with-logos.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — olivares-logos in shared repo was refused for another reason' >&2
	exit 1
}
# Community-only release inventory (when Server release is absent or draft):
# allowed when olivares-selinux EVR <= Server 1.0.0 baseline (0:1.0.0-52.el10),
# refused when olivares-selinux EVR advances past baseline without olivares-appliance-selinux.
for channel in stable security; do
	expect_rc "fixture-community-$channel" 0 python3 "$repo_root/scripts/package_repository_test_fixtures.py" \
		--out "$scratch/assets-comm-$channel" --variant "$channel" \
		--policy-version 1.0.0 --policy-release 52.el10 \
		--without-appliance-base --without-appliance-policy
	expect_rc "s3-community-$channel" 0 env OLIVARES_PACKAGE_REPO_TEST_ONLY=1 TMPDIR="$s3_tmpdir" \
		bash "$repo_root/scripts/test-rpm-repository.sh" --fixture-publish-tree --inventory community-release \
		--assets "$scratch/assets-comm-$channel" --version "$version" --key-dir "$short_tmp/key-one" \
		--out "$scratch/rpm-comm-$channel"
	expect_rc "render-community-$channel" 0 render \
		"$short_tmp/key-one" "$scratch/assets-comm-$channel" "$channel" \
		"$scratch/repo-comm-$channel" "$scratch/rpm-comm-$channel" --inventory community-release
	expect_rc "verify-community-$channel" 0 verify_s3 \
		"$short_tmp/key-one" "$scratch/assets-comm-$channel" "$channel" \
		"$scratch/repo-comm-$channel" --inventory community-release
done
expect_rc fixture-community-ceiling-plus-one 0 python3 "$repo_root/scripts/package_repository_test_fixtures.py" \
	--out "$scratch/assets-comm-ceiling-plus-one" --variant stable \
	--policy-version 1.0.0 --policy-release 53.el10 \
	--without-appliance-base --without-appliance-policy
expect_rc control-community-ceiling-plus-one 1 render \
	"$short_tmp/key-one" "$scratch/assets-comm-ceiling-plus-one" stable "$scratch/repo-comm-ceiling-plus-one" "" --inventory community-release
grep -qF "Wait for the matching olivares-server release" "$scratch/control-community-ceiling-plus-one.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — ceiling+1 solo policy refusal lacked actionable guidance' >&2
	exit 1
}
grep -qF "SERVER_BASELINE_POLICY_EVR" "$scratch/control-community-ceiling-plus-one.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — ceiling+1 solo policy refusal lacked ceiling warning' >&2
	exit 1
}
expect_rc fixture-community-bumped-policy 0 python3 "$repo_root/scripts/package_repository_test_fixtures.py" \
	--out "$scratch/assets-comm-bumped" --variant stable \
	--policy-version 1.0.0 --policy-release 55.el10 \
	--without-appliance-base --without-appliance-policy
expect_rc control-community-bumped-policy 1 render \
	"$short_tmp/key-one" "$scratch/assets-comm-bumped" stable "$scratch/repo-comm-bumped" "" --inventory community-release
grep -qF "best=True" "$scratch/control-community-bumped-policy.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — bumped solo policy in community-release was refused for another reason' >&2
	exit 1
}
# The paired shape: the same bumped policy with the appliance policy the publication builds, and no Server base.
for channel in stable security; do
	expect_rc "fixture-paired-$channel" 0 python3 "$repo_root/scripts/package_repository_test_fixtures.py" \
		--out "$scratch/assets-paired-$channel" --variant "$channel" \
		--policy-version 1.0.0 --policy-release 55.el10 \
		--without-appliance-base --appliance-policy-build community
	expect_rc "s3-paired-$channel" 0 env OLIVARES_PACKAGE_REPO_TEST_ONLY=1 TMPDIR="$s3_tmpdir" \
		bash "$repo_root/scripts/test-rpm-repository.sh" --fixture-publish-tree --inventory community-paired \
		--assets "$scratch/assets-paired-$channel" --version "$version" --key-dir "$short_tmp/key-one" \
		--out "$scratch/rpm-paired-$channel"
	expect_rc "render-paired-$channel" 0 render \
		"$short_tmp/key-one" "$scratch/assets-paired-$channel" "$channel" \
		"$scratch/repo-paired-$channel" "$scratch/rpm-paired-$channel" --inventory community-paired
	expect_rc "verify-paired-$channel" 0 verify_s3 \
		"$short_tmp/key-one" "$scratch/assets-paired-$channel" "$channel" \
		"$scratch/repo-paired-$channel" --inventory community-paired
done
expect_rc control-paired-without-appliance-policy 1 render \
	"$short_tmp/key-one" "$scratch/assets-comm-bumped" stable "$scratch/repo-paired-alone" "" --inventory community-paired
expect_rc control-paired-as-release 1 render \
	"$short_tmp/key-one" "$scratch/assets-paired-stable" stable "$scratch/repo-paired-as-release" ""
# The release before this one stays in each index, so that a host can go back to it by version: its olivares and
# olivares-documents, as the channel already serves them, and neither its policies nor its Server packages.
keep_previous() {
	local repository="$1" out="$2"
	python3 "$repo_root/scripts/package_repository_test_fixtures.py" --previous-of "$repository" --out "$out"
}
version=1.8.0
expect_rc fixture-previous 0 python3 "$repo_root/scripts/package_repository_test_fixtures.py" \
	--out "$scratch/assets-previous" --variant stable --version "$version" \
	--policy-version 1.0.0 --policy-release 54.el10 --without-appliance-base --appliance-policy-build community
expect_rc s3-previous 0 env OLIVARES_PACKAGE_REPO_TEST_ONLY=1 TMPDIR="$s3_tmpdir" \
	bash "$repo_root/scripts/test-rpm-repository.sh" --fixture-publish-tree --inventory community-paired \
	--assets "$scratch/assets-previous" --version "$version" --key-dir "$short_tmp/key-one" --out "$scratch/rpm-previous"
expect_rc render-previous 0 render "$short_tmp/key-one" "$scratch/assets-previous" stable \
	"$scratch/repo-previous" "$scratch/rpm-previous" --inventory community-paired
version=1.9.0
previous="$scratch/previous-release"
expect_rc previous-release 0 keep_previous "$scratch/repo-previous" "$previous"
for channel in stable security; do
	expect_rc "s3-keeps-$channel" 0 env OLIVARES_PACKAGE_REPO_TEST_ONLY=1 TMPDIR="$s3_tmpdir" \
		bash "$repo_root/scripts/test-rpm-repository.sh" --fixture-publish-tree --inventory community-paired \
		--assets "$scratch/assets-paired-$channel" --version "$version" --key-dir "$short_tmp/key-one" \
		--out "$scratch/rpm-keeps-$channel" --previous-dir "$previous"
	expect_rc "render-keeps-$channel" 0 render "$short_tmp/key-one" "$scratch/assets-paired-$channel" "$channel" \
		"$scratch/repo-keeps-$channel" "$scratch/rpm-keeps-$channel" --inventory community-paired --previous-dir "$previous"
	expect_rc "verify-keeps-$channel" 0 verify_s3 "$short_tmp/key-one" "$scratch/assets-paired-$channel" "$channel" \
		"$scratch/repo-keeps-$channel" --inventory community-paired --previous-dir "$previous"
done
expect_rc render-keeps-unsigned-rpm 0 render "$short_tmp/key-one" "$scratch/assets-paired-stable" stable \
	"$scratch/repo-keeps-local" "" --inventory community-paired --previous-dir "$previous"
expect_rc verify-keeps-unsigned-rpm 0 verify "$short_tmp/key-one" "$scratch/assets-paired-stable" stable \
	"$scratch/repo-keeps-local" --inventory community-paired --previous-dir "$previous"
# The rows of the release itself are those of a channel that keeps none, and each kept rpm has its published bytes.
expect_rc keeps-the-same-release-rows 0 diff \
	<(jq -r '.packages[].repo_path' "$scratch/repo-paired-stable/stable/repository-manifest.json") \
	<(jq -r '.packages[].repo_path' "$scratch/repo-keeps-stable/stable/repository-manifest.json")
for file in "$previous"/*.rpm; do
	arch=x86_64; [[ "$file" != *_arm64.rpm ]] || arch=aarch64
	expect_rc "kept-bytes-${file##*/}" 0 cmp "$file" "$scratch/repo-keeps-stable/stable/rpm/$arch/${file##*/}"
done
expect_rc keeps-both-in-the-delivery 0 test "$(jq -r '[.packages[] | .name + " " + (.file | split("_")[1])] | join(", ")' \
	"$scratch/repo-keeps-stable/stable/rpm/aarch64/delivery.json")" = \
	"olivares 1.8.0, olivares 1.9.0, olivares-documents 1.8.0, olivares-documents 1.9.0, olivares-selinux 1.9.0"
expect_rc keeps-both-in-apkindex 0 test "$(tar -xzOf "$scratch/repo-keeps-stable/stable/apk/x86_64/APKINDEX.tar.gz" \
	--ignore-zeros APKINDEX | sed -n 's/^V://p' | LC_ALL=C sort | tr '\n' ' ')" = "1.8.0-r0 1.9.0-r0 "

# refused LABEL TEXT COMMAND...: COMMAND ends 1 and says TEXT.
refused() {
	local label="$1" text="$2"
	expect_rc "$label" 1 "${@:3}"
	grep -qF -- "$text" "$scratch/$label.stderr" || {
		printf 'test-package-repositories: FINDING — %s was refused for another reason\n' "$label" >&2
		sed -n '1,10p' "$scratch/$label.stderr" >&2
		exit 1
	}
}
# render_keeping DIR: the stable render of this release that keeps DIR.
render_keeping() {
	render "$short_tmp/key-one" "$scratch/assets-paired-stable" stable "$scratch/repo-keeps-mutant" \
		"$scratch/rpm-keeps-stable" --inventory community-paired --previous-dir "$1"
}
expect_rc previous-of-this-release 0 keep_previous "$scratch/repo-paired-stable" "$scratch/previous-same"
refused control-previous-not-older 'the previous release 1.9.0 is not older than 1.9.0' render_keeping "$scratch/previous-same"
cp -a "$previous" "$scratch/previous-short"
rm -- "$scratch/previous-short/olivares_1.8.0_linux_arm64.apk"
refused control-previous-lacks-a-file 'previous release directory is not exact' render_keeping "$scratch/previous-short"
cp -a "$previous" "$scratch/previous-changed"
printf 'x' >>"$scratch/previous-changed/olivares_1.8.0_linux_amd64.rpm"
refused control-previous-changed 'is not the file the signed manifest records for the previous release' \
	render_keeping "$scratch/previous-changed"
cp -a "$previous" "$scratch/previous-policy"
cp -- "$scratch/repo-previous/stable/rpm/x86_64/olivares-selinux_1.8.0_linux_noarch.rpm" "$scratch/previous-policy/"
jq --slurpfile manifest "$scratch/repo-previous/stable/repository-manifest.json" \
	'.packages += [$manifest[0].packages[] | select(.asset == "olivares-selinux_1.8.0_linux_noarch.rpm")]' \
	"$previous/previous-release.json" >"$scratch/previous-policy/previous-release.json"
refused control-previous-policy-kept 'unexpected or repeated package: olivares-selinux_1.8.0_linux_noarch.rpm' \
	render_keeping "$scratch/previous-policy"
refused control-rpm-tree-without-previous 'packages signed by the descriptor key' render \
	"$short_tmp/key-one" "$scratch/assets-paired-stable" stable "$scratch/repo-keeps-mutant" \
	"$scratch/rpm-paired-stable" --inventory community-paired --previous-dir "$previous"
# The verifier is told what the channel keeps: a tree that keeps something it was not told of, or not what it was told, fails.
expect_rc control-kept-but-not-told 1 verify_s3 "$short_tmp/key-one" "$scratch/assets-paired-stable" stable \
	"$scratch/repo-keeps-stable" --inventory community-paired
expect_rc control-told-but-not-kept 1 verify_s3 "$short_tmp/key-one" "$scratch/assets-paired-stable" stable \
	"$scratch/repo-paired-stable" --inventory community-paired --previous-dir "$previous"
for kept in apt/pool/main/o/olivares/olivares_1.8.0_linux_amd64.deb apk/x86_64/olivares-1.8.0-r0.apk \
	rpm/x86_64/olivares_1.8.0_linux_amd64.rpm; do
	rm -rf -- "$scratch/repo-keeps-changed"
	cp -a "$scratch/repo-keeps-stable" "$scratch/repo-keeps-changed"
	expect_rc "kept-${kept%%/*}-is-there" 0 test -f "$scratch/repo-keeps-changed/stable/$kept"
	printf 'x' >>"$scratch/repo-keeps-changed/stable/$kept"
	expect_rc "mutant-kept-${kept%%/*}-changed" 1 verify_s3 "$short_tmp/key-one" "$scratch/assets-paired-stable" stable \
		"$scratch/repo-keeps-changed" --inventory community-paired --previous-dir "$previous"
done
# Mutant 10: a release without its policy rpm is not a release inventory.
expect_rc fixture-without-policy 0 python3 "$repo_root/scripts/package_repository_test_fixtures.py" \
	--out "$scratch/assets-no-policy" --variant stable --without-policy
expect_rc mutant-release-without-policy 1 render \
	"$short_tmp/key-one" "$scratch/assets-no-policy" stable "$scratch/repo-no-policy"
grep -qF "missing=['$policy_asset']" "$scratch/mutant-release-without-policy.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — the release without olivares-selinux was refused for another reason' >&2
	exit 1
}
# Mutant 11: an arch tree that lost the policy rpm, in each rpm path. The unsigned render's verifier
# names a served file it cannot read as a check it could not make (rc=2), as for any package.
cp -a "$scratch/repo-stable" "$scratch/repo-no-policy-tree"
rm -- "$scratch/repo-no-policy-tree/stable/rpm/aarch64/Packages/$policy_asset"
expect_rc mutant-tree-without-policy 2 verify \
	"$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-no-policy-tree"
grep -qF "stable/rpm/aarch64/Packages/$policy_asset" "$scratch/mutant-tree-without-policy.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — the tree without olivares-selinux was refused for another reason' >&2
	exit 1
}
cp -a "$scratch/repo-stable-s3" "$scratch/repo-s3-no-policy-tree"
rm -- "$scratch/repo-s3-no-policy-tree/stable/rpm/aarch64/$policy_asset"
expect_rc mutant-s3-tree-without-policy 1 verify_s3 \
	"$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-s3-no-policy-tree"

# The assembled publish tree holds S3's rpm trees, with repomd.xml.asc and
# delivery.json for stable and security, and never the unsigned rpm render.
key_view="$scratch/key-view"
mkdir -m 0755 "$key_view"
apk_name="$(jq -r .apk_public_key_name "$short_tmp/key-one/descriptor.json")"
cp "$scratch/repo-stable/keys/olivares-package-repository.asc" "$key_view/olivares-packages.asc"
gpg --homedir "$short_tmp/key-one/gnupg" --batch --dearmor --output "$key_view/olivares-packages.gpg" \
	"$key_view/olivares-packages.asc"
cp "$scratch/repo-stable/keys/$apk_name" "$key_view/$apk_name"
chmod 0644 "$key_view"/*
expect_rc assemble-s3 0 python3 "$repo_root/scripts/assemble-package-repository-publish-tree.py" \
	--stable "$scratch/repo-stable-s3" --security "$scratch/repo-security-s3" \
	--key-dir "$key_view" --out "$scratch/publish-s3"
expect_rc assemble-s3-community 0 python3 "$repo_root/scripts/assemble-package-repository-publish-tree.py" \
	--inventory community-release \
	--stable "$scratch/repo-comm-stable" --security "$scratch/repo-comm-security" \
	--key-dir "$key_view" --out "$scratch/publish-s3-comm"
expect_rc assemble-s3-paired 0 python3 "$repo_root/scripts/assemble-package-repository-publish-tree.py" \
	--inventory community-paired \
	--stable "$scratch/repo-paired-stable" --security "$scratch/repo-paired-security" \
	--key-dir "$key_view" --out "$scratch/publish-s3-paired"
expect_rc assemble-keeps 0 python3 "$repo_root/scripts/assemble-package-repository-publish-tree.py" \
	--inventory community-paired \
	--stable "$scratch/repo-keeps-stable" --security "$scratch/repo-keeps-security" \
	--key-dir "$key_view" --out "$scratch/publish-keeps"
refused control-assemble-one-channel-keeps 'disagree on the previous release: 1.8.0 and None' \
	python3 "$repo_root/scripts/assemble-package-repository-publish-tree.py" --inventory community-paired \
	--stable "$scratch/repo-keeps-stable" --security "$scratch/repo-paired-security" \
	--key-dir "$key_view" --out "$scratch/publish-keeps-one"
for channel in stable security; do
	for arch in x86_64 aarch64; do
		for object in delivery.json repodata/repomd.xml.asc; do
			[[ -s "$scratch/publish-s3/$channel/rpm/$arch/$object" ]] || {
				printf 'test-package-repositories: FINDING — publish tree lacks %s/rpm/%s/%s\n' \
					"$channel" "$arch" "$object" >&2
				exit 1
			}
		done
		[[ ! -e "$scratch/publish-s3/$channel/rpm/$arch/Packages" ]] || {
			printf 'test-package-repositories: FINDING — publish tree holds an unsigned rpm tree\n' >&2
			exit 1
		}
	done
done
checks=$((checks + 1))
printf 'ok %02d - publish tree holds S3 rpm-md, repomd.xml.asc and delivery.json for both channels\n' "$checks"
# Mutant 8: the unsigned rpm render cannot be assembled for publication.
expect_rc mutant-assemble-unsigned-rpm 1 python3 "$repo_root/scripts/assemble-package-repository-publish-tree.py" \
	--stable "$scratch/repo-stable" --security "$scratch/repo-security" \
	--key-dir "$key_view" --out "$scratch/publish-unsigned"

# Mutant 1: a valid repository signed by a different key must be rejected by the
# externally provisioned client anchors. Rendering and verifying with key two are
# its positive control before the same tree is checked against key one.
expect_rc render-wrong-key-control 0 render \
	"$short_tmp/key-two" "$scratch/assets-stable" stable "$scratch/repo-wrong-key"
expect_rc verify-wrong-key-control 0 verify \
	"$short_tmp/key-two" "$scratch/assets-stable" stable "$scratch/repo-wrong-key"
expect_rc mutant-wrong-signing-key 1 verify \
	"$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-wrong-key"

# Mutant 2: package bytes changed after index generation must not pass, while the
# untouched repository already passed verify-stable above.
cp -a "$scratch/repo-stable" "$scratch/repo-swapped"
printf 'swapped\n' >>"$scratch/repo-swapped/stable/apt/pool/main/o/olivares/olivares_${version}_linux_amd64.deb"
expect_rc mutant-package-without-index 1 verify \
	"$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-swapped"

# apt reads each index at the name of its digest, by-hash/SHA256/<digest>, beside the plain one: the signed Release says
# so and the file is there with the same bytes. A tree without it, or with other bytes at that name, must not pass.
by_hash_is_whole() {
	local dists="$scratch/repo-stable/stable/apt/dists/stable" digest size relative count=0
	grep -qxF 'Acquire-By-Hash: yes' "$dists/Release" || return 1
	while read -r digest size relative; do
		cmp -s "$dists/$relative" "$dists/${relative%/*}/by-hash/SHA256/$digest" || return 1
		[[ "$(sha256sum <"$dists/$relative")" == "$digest  -" && "$(wc -c <"$dists/$relative")" -eq "$size" ]] || return 1
		count=$((count + 1))
	done < <(sed '1,/^SHA256:$/d' "$dists/Release")
	[[ "$count" -eq 4 ]]
}
expect_rc apt-indexes-are-served-by-hash 0 by_hash_is_whole
for state in missing changed; do
	cp -a "$scratch/repo-stable" "$scratch/repo-by-hash-$state"
	index="$(find "$scratch/repo-by-hash-$state/stable/apt/dists/stable/main/binary-arm64/by-hash/SHA256" -type f | LC_ALL=C sort | head -n 1)"
	if [[ "$state" == missing ]]; then want=2; rm -- "$index"; else want=1; printf 'x' >>"$index"; fi
	expect_rc "mutant-by-hash-index-$state" "$want" verify "$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-by-hash-$state"
	grep -qF 'by-hash' "$scratch/mutant-by-hash-index-$state.stderr" || {
		printf '%s\n' "test-package-repositories: FINDING — the by-hash index $state was refused for another reason" >&2
		exit 1
	}
done

# Mutant 3: serving a correctly signed security tree at the stable route must fail
# on the signed channel identity. verify-security above is its positive control.
cp -a "$scratch/repo-security" "$scratch/repo-channel"
mv "$scratch/repo-channel/security" "$scratch/repo-channel/stable"
expect_rc mutant-stable-serves-security 1 verify \
	"$short_tmp/key-one" "$scratch/assets-security" stable "$scratch/repo-channel"

# Mutant 4: no real signing inputs is explicitly unmeasurable (rc=2), never an
# unsigned repository. render-stable above is the key-present positive control.
expect_rc mutant-real-key-absent 2 env \
	-u OLIVARES_PACKAGE_REPO_TEST_ONLY \
	-u OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE \
	-u OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE \
	-u OLIVARES_PACKAGE_REPO_APK_PRIVATE_KEY_FILE \
	python3 "$repo_root/scripts/render-package-repositories.py" \
		--checksums "$scratch/assets-stable/checksums.txt" \
		--artifact-dir "$scratch/assets-stable" \
		--version "$version" \
		--channel stable \
		--source-date-epoch "$epoch" \
		--valid-until-epoch "$valid_until" \
		--out "$scratch/repo-no-key"
[[ ! -e "$scratch/repo-no-key" ]] || {
	printf '%s\n' 'test-package-repositories: FINDING — missing-key mutant left output behind' >&2
	exit 1
}
checks=$((checks + 1))
printf 'ok %02d - missing-key failure left no unsigned output\n' "$checks"

# APKINDEX signature stream framing (apk-tools 3.0.6): stream 0 must carry only the
# ustar header and 512-byte-padded signature payload with zero trailing tar EOF NUL
# blocks. Repacking stream 0 with standard tarfile EOF padding (10240 bytes) or two
# trailing 512-byte EOF blocks keeps the RSA signature valid while failing the verifier.
cp -a "$scratch/repo-stable" "$scratch/repo-apk-sig-eof"
PYTHONPATH="$repo_root/scripts" python3 - "$scratch/repo-apk-sig-eof/stable/apk/x86_64/APKINDEX.tar.gz" <<'PY'
import gzip, io, pathlib, sys, tarfile
from package_repository_lib import gzip_members

index_path = pathlib.Path(sys.argv[1])
members = gzip_members(index_path.read_bytes())
with tarfile.open(fileobj=io.BytesIO(members[0][1]), mode="r:") as archive:
    info = archive.getmembers()[0]
    sig_bytes = archive.extractfile(info).read()
out = io.BytesIO()
with tarfile.open(fileobj=out, mode="w", format=tarfile.USTAR_FORMAT) as archive:
    rebuilt = tarfile.TarInfo(info.name)
    rebuilt.size = len(sig_bytes)
    rebuilt.mode = info.mode
    rebuilt.uid = 0
    rebuilt.gid = 0
    rebuilt.uname = ""
    rebuilt.gname = ""
    rebuilt.mtime = info.mtime
    archive.addfile(rebuilt, io.BytesIO(sig_bytes))
assert len(out.getvalue()) == 10240
index_path.write_bytes(gzip.compress(out.getvalue(), compresslevel=9, mtime=0) + members[1][0])
PY
expect_rc mutant-apkindex-sig-trailing-eof 1 verify \
	"$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-apk-sig-eof"
grep -qF 'trailing EOF blocks' "$scratch/mutant-apkindex-sig-trailing-eof.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — trailing-EOF APKINDEX mutant was refused for another reason' >&2
	exit 1
}

cp -a "$scratch/repo-stable" "$scratch/repo-apk-sig-minimal-eof"
PYTHONPATH="$repo_root/scripts" python3 - "$scratch/repo-apk-sig-minimal-eof/stable/apk/x86_64/APKINDEX.tar.gz" <<'PY'
import gzip, pathlib, sys, tarfile
from package_repository_lib import gzip_members

index_path = pathlib.Path(sys.argv[1])
members = gzip_members(index_path.read_bytes())
padded = members[0][1] + (b"\0" * (tarfile.BLOCKSIZE * 2))
index_path.write_bytes(gzip.compress(padded, compresslevel=9, mtime=0) + members[1][0])
PY
expect_rc mutant-apkindex-sig-minimal-eof 1 verify \
	"$short_tmp/key-one" "$scratch/assets-stable" stable "$scratch/repo-apk-sig-minimal-eof"
grep -qF 'trailing EOF blocks' "$scratch/mutant-apkindex-sig-minimal-eof.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — minimal-EOF APKINDEX mutant was refused for another reason' >&2
	exit 1
}

# APK .PKGINFO runtime dependencies propagate to APKINDEX D: in deterministic sorted
# order, and dropping D: from a freshly signed index is refused by the verifier.
cp -a "$scratch/assets-stable" "$scratch/assets-apk-deps"
PYTHONPATH="$repo_root/scripts" python3 - "$scratch/assets-apk-deps" "$version" <<'PY'
import gzip, io, pathlib, sys, tarfile
from package_repository_lib import digest_file, gzip_members

assets = pathlib.Path(sys.argv[1])
ver = sys.argv[2]
for asset_arch in ("amd64", "arm64"):
    apk_path = assets / f"olivares_{ver}_linux_{asset_arch}.apk"
    members = gzip_members(apk_path.read_bytes())
    with tarfile.open(fileobj=io.BytesIO(members[0][1]), mode="r:") as archive:
        info = archive.getmember(".PKGINFO")
        pkginfo = archive.extractfile(info).read().decode("utf-8")
    updated = (pkginfo.rstrip("\n") + "\ndepend = passt\ndepend = git\n").encode("utf-8")
    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode="w", format=tarfile.USTAR_FORMAT) as archive:
        rebuilt = tarfile.TarInfo(".PKGINFO")
        rebuilt.size = len(updated)
        rebuilt.mode = 0o644
        rebuilt.mtime = info.mtime
        archive.addfile(rebuilt, io.BytesIO(updated))
    encoded = bytearray(gzip.compress(out.getvalue(), compresslevel=9, mtime=0))
    encoded[9] = 255
    apk_path.write_bytes(bytes(encoded) + members[1][0])

rows = []
for path in sorted(assets.iterdir()):
    if path.name == "checksums.txt" or not path.is_file():
        continue
    rows.append(f"{digest_file(path)}  {path.name}\n")
(assets / "checksums.txt").write_text("".join(rows), encoding="utf-8")
PY
expect_rc render-apk-deps 0 render \
	"$short_tmp/key-one" "$scratch/assets-apk-deps" stable "$scratch/repo-apk-deps"
expect_rc verify-apk-deps 0 verify \
	"$short_tmp/key-one" "$scratch/assets-apk-deps" stable "$scratch/repo-apk-deps"
expect_rc apkindex-depends-propagated 0 env PYTHONPATH="$repo_root/scripts" python3 - \
	"$scratch/repo-apk-deps/stable/apk/x86_64/APKINDEX.tar.gz" <<'PY'
import io, pathlib, sys, tarfile
from package_repository_lib import gzip_members

members = gzip_members(pathlib.Path(sys.argv[1]).read_bytes())
with tarfile.open(fileobj=io.BytesIO(members[1][1]), mode="r:") as archive:
    text = archive.extractfile("APKINDEX").read().decode("utf-8")
assert "\nD:git passt\n" in text, text
PY

cp -a "$scratch/repo-apk-deps" "$scratch/repo-apk-missing-deps"
PYTHONPATH="$repo_root/scripts" python3 - \
	"$scratch/repo-apk-missing-deps/stable/apk/x86_64/APKINDEX.tar.gz" \
	"$short_tmp/key-one/apk-private.pem" <<'PY'
import gzip, io, pathlib, subprocess, sys, tarfile
from package_repository_lib import gzip_members

index_path = pathlib.Path(sys.argv[1])
priv_key = pathlib.Path(sys.argv[2])
members = gzip_members(index_path.read_bytes())
with tarfile.open(fileobj=io.BytesIO(members[0][1]), mode="r:") as archive:
    sig_info = archive.getmembers()[0]
with tarfile.open(fileobj=io.BytesIO(members[1][1]), mode="r:") as archive:
    idx_info = archive.getmember("APKINDEX")
    idx_text = archive.extractfile(idx_info).read().decode("utf-8")
stripped = "\n".join(line for line in idx_text.splitlines() if not line.startswith("D:")) + "\n"
idx_out = io.BytesIO()
with tarfile.open(fileobj=idx_out, mode="w", format=tarfile.USTAR_FORMAT) as archive:
    rebuilt = tarfile.TarInfo("APKINDEX")
    rebuilt.size = len(stripped.encode("utf-8"))
    rebuilt.mode = 0o644
    rebuilt.mtime = idx_info.mtime
    archive.addfile(rebuilt, io.BytesIO(stripped.encode("utf-8")))
unsigned = gzip.compress(idx_out.getvalue(), compresslevel=9, mtime=0)
sig_bytes = subprocess.run(
    ["openssl", "dgst", "-sha256", "-sign", str(priv_key)],
    input=unsigned,
    capture_output=True,
    check=True,
).stdout
sig_header = tarfile.TarInfo(sig_info.name)
sig_header.size = len(sig_bytes)
sig_header.mode = 0o644
sig_header.mtime = sig_info.mtime
sig_raw = sig_header.tobuf(tarfile.USTAR_FORMAT) + sig_bytes + (b"\0" * ((-len(sig_bytes)) % tarfile.BLOCKSIZE))
index_path.write_bytes(gzip.compress(sig_raw, compresslevel=9, mtime=0) + unsigned)
PY
expect_rc mutant-apkindex-missing-depends 1 verify \
	"$short_tmp/key-one" "$scratch/assets-apk-deps" stable "$scratch/repo-apk-missing-deps"
grep -qF 'APKINDEX dependencies differ' "$scratch/mutant-apkindex-missing-depends.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — missing-depends APKINDEX mutant was refused for another reason' >&2
	exit 1
}

# A host adds the repository with the two files the publish tree carries, then takes releases
# from it with the package manager. The tree is assembled as the publisher assembles it (the
# canonical origin), the publisher's user-file check must accept it, and a real apt (rootless, a private
# state tree) then reads the deb822 file for a local copy of the same tree. The rpm file is checked
# as text, because dnf runs in the clean-client legs.
for tool in apt-get apt-cache gpgv; do
	command -v "$tool" >/dev/null 2>&1 || {
		printf 'test-package-repositories: COULD NOT CHECK — %s is required for the apt host checks\n' "$tool" >&2
		exit 2
	}
done
served="$scratch/served"
# apt refuses metadata that is not yet valid or already expired, so this block signs for now.
epoch=$(($(date -u +%s) - 3600))
valid_until=$((epoch + 31536000))

# release_tree VERSION: stable and security for VERSION, assembled as the publisher would.
release_tree() {
	local release="$1" channel
	for channel in stable security; do
		python3 "$repo_root/scripts/package_repository_test_fixtures.py" \
			--out "$scratch/rel-$release-$channel" --variant "$channel" --version "$release" || return 1
		env OLIVARES_PACKAGE_REPO_TEST_ONLY=1 TMPDIR="$s3_tmpdir" \
			bash "$repo_root/scripts/test-rpm-repository.sh" --fixture-publish-tree \
			--assets "$scratch/rel-$release-$channel" --version "$release" --key-dir "$short_tmp/key-one" \
			--out "$scratch/rel-$release-$channel-rpm" || return 1
		version="$release" render "$short_tmp/key-one" "$scratch/rel-$release-$channel" "$channel" \
			"$scratch/rel-$release-$channel-repo" "$scratch/rel-$release-$channel-rpm" || return 1
	done
	python3 "$repo_root/scripts/assemble-package-repository-publish-tree.py" \
		--stable "$scratch/rel-$release-stable-repo" --security "$scratch/rel-$release-security-repo" \
		--key-dir "$key_view" --out "$served"
}
# user_files_check TREE: the check the publisher runs on a tree before any R2 access (its own
# tests cover that call; this tree is signed with a test key, so the full plan does not apply).
user_files_check() {
	python3 "$repo_root/scripts/assemble-package-repository-publish-tree.py" --check-user-files "$1"
}
# canonical_user_files_ok TREE: the files name the one production origin and its key.
canonical_user_files_ok() {
	grep -qxF 'URIs: https://packages.olivares.ai/stable/apt' "$1/olivares.sources" &&
		grep -qxF "baseurl=https://packages.olivares.ai/stable/rpm/\$basearch" "$1/olivares.repo" &&
		grep -qxF 'gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' "$1/olivares.repo"
}
# localize_user_files TREE: the same two files for a copy of the tree that is served from TREE
# itself, made with the assembler's own renderers, so a real apt can read it without a network.
localize_user_files() {
	python3 - "$repo_root/scripts/assemble-package-repository-publish-tree.py" "$1" <<'PY'
import importlib.util
import pathlib
import sys

spec = importlib.util.spec_from_file_location("assemble", sys.argv[1])
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
tree = pathlib.Path(sys.argv[2])
origin = "file://" + str(tree)
key = (tree / "olivares-packages.asc").read_text(encoding="utf-8")
(tree / "olivares.sources").write_text(module.sources_file(origin, key), encoding="utf-8")
template = module.REPO_TEMPLATE.read_text(encoding="utf-8")
(tree / "olivares.repo").write_text(module.repo_file(origin, template), encoding="utf-8")
PY
}

# apt_host DIR SOURCES [INSTALLED]: a private apt state that reads SOURCES and, when INSTALLED
# is given, holds olivares at that version as installed.
apt_host() {
	local dir="$1" sources="$2" installed="${3:-}"
	mkdir -p "$dir/apt.conf.d" "$dir/sources.list.d" "$dir/trusted.gpg.d" "$dir/lists/partial" "$dir/archives/partial"
	cp -- "$sources" "$dir/sources.list.d/olivares.sources"
	: >"$dir/status"
	if [[ -n "$installed" ]]; then
		printf 'Package: olivares\nStatus: install ok installed\nPriority: optional\nSection: admin\nInstalled-Size: 1\nMaintainer: Olivares AI <release@olivares.ai>\nArchitecture: amd64\nVersion: %s\nDescription: installed fixture\n\n' \
			"$installed" >"$dir/status"
	fi
	cat >"$dir/apt.conf" <<CONF
Dir::Etc::parts "$dir/apt.conf.d";
Dir::Etc::sourcelist "/dev/null";
Dir::Etc::sourceparts "$dir/sources.list.d";
Dir::Etc::trusted "/dev/null";
Dir::Etc::trustedparts "$dir/trusted.gpg.d";
Dir::State::lists "$dir/lists";
Dir::State::status "$dir/status";
Dir::Cache::archives "$dir/archives";
Dir::Cache::pkgcache "";
Dir::Cache::srcpkgcache "";
Dir::Log "$dir/log";
Debug::NoLocking "true";
APT::Architecture "amd64";
APT::Architectures "amd64";
Acquire::Languages "none";
Acquire::http::Proxy::127.0.0.1 "DIRECT";
APT::Sandbox::User "";
CONF
}
apt_in() {
	local dir="$1"
	shift
	env APT_CONFIG="$dir/apt.conf" "$@"
}
apt_candidate_is() {
	[[ "$(apt_in "$1" apt-cache policy olivares | awk '$1 == "Candidate:" {print $2}')" == "$2" ]]
}
# apt_download_is DIR ASSET: the package apt downloads is the release asset, byte for byte.
apt_download_is() {
	local dir="$1" asset="$2" got="$1.download"
	mkdir -p "$got"
	(cd "$got" && apt_in "$dir" apt-get download olivares) || return 1
	cmp -s "$got"/olivares_*.deb "$asset"
}
# user_repo_file_ok FILE ORIGIN: the dnf file sets exactly the three signature checks, once each
# (DNF 4 reads gpgcheck, DNF5 pkg_gpgcheck; a later line would win), keeps $basearch for dnf to
# expand, and names the key file the host stores (never an address the repository answers) and
# both architectures' metadata this tree serves.
user_repo_file_ok() {
	local file="$1" origin="$2" arch
	[[ "$(grep -E '^[[:space:]]*(pkg_|repo_)?gpgcheck[[:space:]]*=' "$file" | LC_ALL=C sort)" == \
		$'gpgcheck=1\npkg_gpgcheck=1\nrepo_gpgcheck=1' ]] || return 1
	grep -qxF "baseurl=$origin/stable/rpm/\$basearch" "$file" || return 1
	[[ "$(grep -Ec '^[[:space:]]*gpgkey[[:space:]]*=' "$file")" -eq 1 ]] || return 1
	! grep -Eq '^[[:space:]]+[^[:space:]#]' "$file" || return 1
	grep -qxF 'gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' "$file" || return 1
	! grep -q '{{' "$file" || return 1
	cmp -s "$served/olivares-packages.asc" "$served/keys/olivares-package-repository.asc" || return 1
	for arch in x86_64 aarch64; do
		[[ -s "$served/stable/rpm/$arch/repodata/repomd.xml" && -s "$served/stable/rpm/$arch/repodata/repomd.xml.asc" ]] || return 1
	done
}
# wrong_key_sources OUT: the same deb822 file carrying key two instead of the repository key.
wrong_key_sources() {
	python3 - "$repo_root/scripts/assemble-package-repository-publish-tree.py" \
		"$short_tmp/key-two/openpgp-public.asc" "file://$served" "$1" <<'PY'
import importlib.util
import pathlib
import sys

spec = importlib.util.spec_from_file_location("assemble", sys.argv[1])
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
text = module.sources_file(sys.argv[3], pathlib.Path(sys.argv[2]).read_text(encoding="utf-8"))
pathlib.Path(sys.argv[4]).write_text(text, encoding="utf-8")
PY
}
same_user_files() {
	cmp -s "$1/olivares.sources" "$2/olivares.sources" && cmp -s "$1/olivares.repo" "$2/olivares.repo"
}
# upgrade_is_offered FILE FROM TO: FILE is an apt upgrade simulation (no dpkg) with one upgrade,
# FROM to TO.
upgrade_is_offered() {
	grep -qF "Inst olivares [$2] ($3 " "$1" && grep -q '^1 upgraded' "$1"
}

# These trees carry the APK key under its production name, which the publisher requires.
apk_production_name=olivares-packages-apk.rsa.pub
jq --arg name "$apk_production_name" '.apk_public_key_name = $name' "$short_tmp/key-one/descriptor.json" >"$scratch/descriptor.json"
cat "$scratch/descriptor.json" >"$short_tmp/key-one/descriptor.json"
[[ "$apk_name" == "$apk_production_name" ]] || mv -- "$key_view/$apk_name" "$key_view/$apk_production_name"
expect_rc release-1-tree 0 release_tree 1.9.0
expect_rc user-files-are-published 0 test -s "$served/olivares.sources" -a -s "$served/olivares.repo"
# The tree exactly as the production assembler writes it: the one canonical origin, the
# check accepts it, and a file that differs from what the assembler writes is refused.
expect_rc canonical-user-files-name-the-origin 0 canonical_user_files_ok "$served"
expect_rc user-files-check-accepts-assembled-tree 0 user_files_check "$served"
# Mutant 10: the dnf file gains a line that reopens a package check.
cp -a "$served" "$scratch/served-reopened"
printf 'gpgcheck = 0\n' >>"$scratch/served-reopened/olivares.repo"
expect_rc mutant-check-repo-file-reopens-a-check 1 user_files_check "$scratch/served-reopened"
grep -q 'is not what the assembler writes for https://packages.olivares.ai' "$scratch/mutant-check-repo-file-reopens-a-check.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — the reopened repo file was refused for another reason' >&2
	exit 1
}
# Mutant 11: the apt file names a local origin, as a tree assembled for a test would.
cp -a "$served" "$scratch/served-local-origin"
localize_user_files "$scratch/served-local-origin"
expect_rc mutant-check-sources-file-other-origin 1 user_files_check "$scratch/served-local-origin"

# From here the tree is served from its own path, as a host with a local mirror would see it.
expect_rc localize-release-1 0 localize_user_files "$served"
expect_rc user-repo-file-is-closed 0 user_repo_file_ok "$served/olivares.repo" "file://$served"
# Positive control for the next three: a host with the published file updates and sees release 1.
apt_host "$scratch/host-new" "$served/olivares.sources"
expect_rc apt-update-verifies-release-1 0 apt_in "$scratch/host-new" apt-get update
expect_rc apt-candidate-is-release-1 0 apt_candidate_is "$scratch/host-new" 1.9.0
expect_rc apt-package-is-release-1-asset 0 apt_download_is "$scratch/host-new" "$scratch/rel-1.9.0-stable/olivares_1.9.0_linux_amd64.deb"

# Mutant 12: the dnf file loses the package check DNF 4 reads, or has another one appended.
sed '/^gpgcheck=1$/d' "$served/olivares.repo" >"$scratch/repo-no-gpgcheck"
expect_rc mutant-repo-file-without-gpgcheck 1 user_repo_file_ok "$scratch/repo-no-gpgcheck" "file://$served"
{ cat "$served/olivares.repo"; printf 'repo_gpgcheck = 0\n'; } >"$scratch/repo-appended"
expect_rc mutant-repo-file-appended-override 1 user_repo_file_ok "$scratch/repo-appended" "file://$served"
# Mutant 12b: the dnf file fetches its key from the repository address, as it did before.
sed "s#^gpgkey=.*#gpgkey=file://$served/olivares-packages.asc#" "$served/olivares.repo" >"$scratch/repo-key-from-address"
expect_rc mutant-repo-file-key-from-repository-address 1 user_repo_file_ok "$scratch/repo-key-from-address" "file://$served"
# Mutants 12c, 12d: dnf reads gpgkey as a list, so a second line, spaced or continued, adds a key address.
{ cat "$served/olivares.repo"; printf 'gpgkey = file://%s/olivares-packages.asc\n' "$served"; } >"$scratch/repo-second-key"
expect_rc mutant-repo-file-second-gpgkey-line 1 user_repo_file_ok "$scratch/repo-second-key" "file://$served"
{ cat "$served/olivares.repo"; printf '\tfile://%s/olivares-packages.asc\n' "$served"; } >"$scratch/repo-key-continued"
expect_rc mutant-repo-file-gpgkey-continuation 1 user_repo_file_ok "$scratch/repo-key-continued" "file://$served"
# Mutant 13: the apt file carries a key that did not sign the repository.
expect_rc wrong-key-sources 0 wrong_key_sources "$scratch/wrong-key.sources"
apt_host "$scratch/host-wrong-key" "$scratch/wrong-key.sources"
expect_rc mutant-apt-wrong-key 100 apt_in "$scratch/host-wrong-key" apt-get update
grep -q 'NO_PUBKEY\|not signed' "$scratch/mutant-apt-wrong-key.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — the wrong-key host was refused for another reason' >&2
	exit 1
}

# Release 2 lands in the same place. A host that holds release 1 sees one upgrade, with the
# files it already has.
apt_host "$scratch/host-old" "$served/olivares.sources" 1.9.0
expect_rc apt-old-host-updates-release-1 0 apt_in "$scratch/host-old" apt-get update
expect_rc apt-old-host-simulates-upgrade-1 0 apt_in "$scratch/host-old" apt-get -s upgrade
grep -q '^0 upgraded' "$scratch/apt-old-host-simulates-upgrade-1.stdout" || {
	printf '%s\n' 'test-package-repositories: FINDING — a host at the latest release was offered an upgrade' >&2
	exit 1
}
mv -- "$served" "$scratch/served-release-1"
epoch=$((epoch + 60))
valid_until=$((epoch + 31536000))
expect_rc release-2-tree 0 release_tree 1.9.1
expect_rc user-files-check-accepts-release-2-tree 0 user_files_check "$served"
expect_rc localize-release-2 0 localize_user_files "$served"
expect_rc user-files-same-across-releases 0 same_user_files "$served" "$scratch/served-release-1"
expect_rc apt-old-host-updates-release-2 0 apt_in "$scratch/host-old" apt-get update
expect_rc apt-old-host-simulates-upgrade-2 0 apt_in "$scratch/host-old" apt-get -s upgrade
expect_rc apt-offers-release-1-to-2 0 upgrade_is_offered "$scratch/apt-old-host-simulates-upgrade-2.stdout" 1.9.0 1.9.1
expect_rc apt-package-is-release-2-asset 0 apt_download_is "$scratch/host-old" "$scratch/rel-1.9.1-stable/olivares_1.9.1_linux_amd64.deb"

# The publisher replaces release 1 with release 2 in the bucket the hosts read, and is killed at its first stable package,
# so it rolls nothing back. Release 1 is still whole for apt: a host that is new and a host that holds release 1 update and
# get its package, from stable and from security. The same run again completes release 2. A directory stands in for R2.
mkdir -p "$scratch/r2/bin" "$scratch/r2/evidence" "$scratch/r2/store"
cat >"$scratch/r2/bin/wrangler" <<'FAKE'
#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == --version ]]; then printf '%s\n' "$FAKE_WRANGLER_VERSION"; exit 0; fi
verb="$3"; ref="$4"; shift 4
file=""
while [[ "$#" -gt 0 ]]; do case "$1" in --file) file="$2"; shift 2 ;; *) shift ;; esac; done
case "$verb" in
put)
  mkdir -p "$(dirname "$FAKE_STORE/$ref")"
  cp -- "$file" "$FAKE_STORE/$ref"
  # shellcheck disable=SC2053 # a pattern
  if [[ -n "${FAKE_KILL_AFTER:-}" && "$ref" == $FAKE_KILL_AFTER ]]; then kill -KILL "$PPID"; fi ;;
get)
  [[ -f "$FAKE_STORE/$ref" ]] || { printf '✘ [ERROR] The specified key does not exist.\n' >&2; exit 1; }
  cp -- "$FAKE_STORE/$ref" "$file" ;;
*) exit 9 ;;
esac
FAKE
chmod +x "$scratch/r2/bin/wrangler"
bucket="$scratch/r2/store/olivares-packages"
cp -a "$scratch/served-release-1" "$bucket"
cp -a "$served" "$scratch/r2/release-2"
rm -- "$scratch/r2/release-2/olivares.sources" "$scratch/r2/release-2/olivares.repo"
expect_rc release-2-canonical-user-files 0 python3 "$repo_root/scripts/assemble-package-repository-publish-tree.py" \
	--write-user-files "$scratch/r2/release-2"
for pin in repo_asc:olivares-packages.asc apt_sources:olivares.sources "apk_pub:keys/$apk_production_name"; do
	digest=$(sha256sum <"$scratch/r2/release-2/${pin#*:}")
	printf "%s_digest() { printf '%%s' %s; }\n" "${pin%%:*}" "${digest%% *}"
done >"$scratch/r2/install-pins.sh"
# publish_release_2 MODE-ARGS: the publisher, against the directory.
publish_release_2() {
	TMPDIR="$short_tmp" OLIVARES_PACKAGE_REPO_TEST_ONLY=1 OLIVARES_PACKAGE_PUBLISH_APPROVED=1 \
		CLOUDFLARE_API_TOKEN=test-only CLOUDFLARE_ACCOUNT_ID=0123456789abcdef0123456789abcdef \
		FAKE_STORE="$scratch/r2/store" OLIVARES_WRANGLER_BIN="$scratch/r2/bin/wrangler" \
		FAKE_WRANGLER_VERSION="$(sed -nE 's/^[[:space:]]*"wrangler": "([0-9.]+)",?$/\1/p' "$repo_root/docs-site/package.json")" \
		bash "$repo_root/scripts/publish-package-repositories.sh" --apply --bucket olivares-packages \
		--tree "$scratch/r2/release-2" --staging-id run-42-attempt-1 \
		--test-install-pins-script "$scratch/r2/install-pins.sh" "$@"
}
# serve_bucket: the hosts read the bucket over HTTP, as they read https://packages.olivares.ai. apt 3 does not use the
# by-hash indexes of a file: origin: it reads the plain names there, which belong to two releases during a publication.
serve_bucket() {
	local _ out
	out="$(mktemp "$scratch/bucket-http.XXXXXX")"
	python3 -I -u -m http.server --bind 127.0.0.1 --directory "$bucket" 0 >"$out" 2>"$scratch/bucket-http.log" &
	bucket_server=$!
	for _ in {1..100}; do
		bucket_origin="$(sed -nE 's#^Serving HTTP on 127\.0\.0\.1 port ([0-9]+) .*#http://127.0.0.1:\1#p' "$out")"
		if [[ -n "$bucket_origin" ]]; then
			rm -f -- "$out"
			return 0
		fi
		kill -0 "$bucket_server" 2>/dev/null || break
		sleep 0.1
	done
	rm -f -- "$out"
	printf '%s\n' 'test-package-repositories: COULD NOT CHECK — the loopback HTTP server of the bucket did not start' >&2
	sed -n '1,20p' "$scratch/bucket-http.log" >&2
	exit 2
}
# bucket_hosts_get STATE VERSION: a new host and the one that held release 1 before the run, on both channels.
bucket_hosts_get() {
	local state="$1" want="$2" channel age host
	for channel in stable security; do
		apt_host "$scratch/bucket-new-$channel-$state" "$scratch/bucket-$channel.sources"
		for age in "new-$channel-$state" "old-$channel"; do
			host="$scratch/bucket-$age"
			expect_rc "apt-bucket-$age-updates-$state" 0 apt_in "$host" apt-get update
			expect_rc "apt-bucket-$age-candidate-$state" 0 apt_candidate_is "$host" "$want"
			rm -rf -- "$host.download"
			expect_rc "apt-bucket-$age-package-$state" 0 apt_download_is "$host" "$scratch/rel-$want-$channel/olivares_${want}_linux_amd64.deb"
		done
	done
}
serve_bucket
sed "s#file://$served#$bucket_origin#" "$served/olivares.sources" >"$scratch/bucket-stable.sources"
sed -e 's#/stable/apt#/security/apt#' -e 's/^Suites: stable$/Suites: security/' "$scratch/bucket-stable.sources" >"$scratch/bucket-security.sources"
for channel in stable security; do apt_host "$scratch/bucket-old-$channel" "$scratch/bucket-$channel.sources" 1.9.0; done
bucket_hosts_get before 1.9.0
expect_rc publisher-stages-release-2 0 publish_release_2 --mode stage
for family in apt rpm apk; do printf 'run-42-attempt-1\n' >"$scratch/r2/evidence/$family.ok"; done
FAKE_KILL_AFTER='olivares-packages/stable/apt/pool/*' \
	expect_rc publisher-killed-at-its-first-stable-package 137 publish_release_2 --mode promote --evidence-dir "$scratch/r2/evidence"
expect_rc publisher-had-written-release-2-packages 0 test -n "$(find "$bucket/stable/apt/pool" -name '*_1.9.1_*.deb' -print -quit)"
bucket_hosts_get killed 1.9.0
# In the course of a publication a host can read an InRelease of one release and find the Packages of the other: an object
# store writes one object at a time. With by-hash each InRelease leads to its own index, so the host gets one whole release.
# plain_names_fail STATE CHANNEL: in the same state a new host that reads the plain names cannot update; without it the
# rows beside it would prove nothing.
plain_names_fail() {
	local host="$scratch/bucket-plain-$2-$1"
	apt_host "$host" "$scratch/bucket-$2.sources"
	expect_rc "apt-bucket-plain-names-$2-$1" 100 apt_in "$host" apt-get -o Acquire::By-Hash=false update
	grep -q 'Hash Sum mismatch\|unexpected size' "$scratch/apt-bucket-plain-names-$2-$1.stderr" || {
		printf '%s\n' "test-package-repositories: FINDING — the plain names of $2 failed for another reason ($1)" >&2
		exit 1
	}
}
# A host read release 1's InRelease; when it asks for the index, release 2's Packages are there.
for channel in stable security; do
	for index in Packages Packages.gz; do
		cp -- "$scratch/r2/release-2/$channel/apt/dists/$channel/main/binary-amd64/$index" "$bucket/$channel/apt/dists/$channel/main/binary-amd64/$index"
	done
	plain_names_fail index-first "$channel"
done
bucket_hosts_get index-first 1.9.0
# The publisher is killed right after it wrote the new InRelease of stable, with release 1's Packages still beside it.
for index in Packages Packages.gz; do
	cp -- "$scratch/served-release-1/stable/apt/dists/stable/main/binary-amd64/$index" "$bucket/stable/apt/dists/stable/main/binary-amd64/$index"
done
FAKE_KILL_AFTER='olivares-packages/stable/apt/dists/stable/InRelease' \
	expect_rc publisher-killed-after-stable-inrelease 137 publish_release_2 --mode promote --evidence-dir "$scratch/r2/evidence"
plain_names_fail inrelease-first stable
bucket_hosts_get inrelease-first 1.9.1
expect_rc publisher-completes-release-2 0 publish_release_2 --mode promote --evidence-dir "$scratch/r2/evidence"
bucket_hosts_get complete 1.9.1
# The indexes of release 1 stay at their digests for a host that read its InRelease before.
release_1_indexes_stay() {
	local index count=0
	while IFS= read -r index; do
		cmp -s "$scratch/served-release-1/$index" "$bucket/$index" || return 1
		count=$((count + 1))
	done < <(cd "$scratch/served-release-1" && find stable/apt security/apt -path '*/by-hash/SHA256/*' -type f)
	[[ "$count" -eq 8 ]]
}
expect_rc apt-bucket-keeps-the-indexes-of-release-1 0 release_1_indexes_stay

# Mutant 14: the Packages index the signed Release names changes after signing, under both its names; apt must refuse the update.
packages_gz="$served/stable/apt/dists/stable/main/binary-amd64/Packages.gz"
digest="$(sha256sum <"$packages_gz")"
printf 'x' | tee -a "${packages_gz%/*}/by-hash/SHA256/${digest%% *}" >>"$packages_gz"
apt_host "$scratch/host-tampered" "$served/olivares.sources"
expect_rc mutant-apt-tampered-index 100 apt_in "$scratch/host-tampered" apt-get update
grep -q 'Hash Sum mismatch\|unexpected size' "$scratch/mutant-apt-tampered-index.stderr" || {
	printf '%s\n' 'test-package-repositories: FINDING — the tampered index was refused for another reason' >&2
	exit 1
}

printf 'test-package-repositories: hosts — the assembled tree passes the user-file check; a real apt verified it, was offered release 2, kept release 1 after a killed publication and refused a wrong key and a tampered index\n'
printf 'test-package-repositories: OK — %d checks; 9/9 mutants red with positive controls\n' "$checks"
