#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Static, network-free DIST-24-06 F2 publication contract.
set -euo pipefail

root="${OLIVARES_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)}"
for tool in bash grep python3; do
	command -v "$tool" >/dev/null 2>&1 || {
		printf 'package publish contract: COULD NOT CHECK — missing %s\n' "$tool" >&2
		exit 2
	}
done

files=(
	.github/workflows/publish-packages.yml
	packaging/repositories/production-key-descriptor.json
	scripts/materialize-package-repository-key.sh
	scripts/assemble-package-repository-publish-tree.py
	scripts/publish-package-repositories.sh
	scripts/multipart-object-put.py
	scripts/package-repository-client-ci.sh
	scripts/check-package-publish.sh
	scripts/test-package-publish.sh
	scripts/test-rpm-repository.sh
	scripts/test-server-dnf-upgrade.sh
	scripts/dnf-repository-client.sh
	scripts/render-rpm-repodata.py
	scripts/rpm-payload-sign.py
	scripts/probe-server-release.py
	scripts/inspect-package-channel.py
	scripts/test-server-release-channel-state.py
	packaging/repositories/dnf-repo.template
)
for path in "${files[@]}"; do
	[[ -f "$root/$path" ]] || {
		printf 'package publish contract: FAIL — missing %s\n' "$path" >&2
		exit 1
	}
done
for path in \
	scripts/materialize-package-repository-key.sh \
	scripts/publish-package-repositories.sh \
	scripts/package-repository-client-ci.sh \
	scripts/check-package-publish.sh \
	scripts/test-package-publish.sh \
	scripts/test-package-publish-pacman.sh \
	scripts/test-rpm-repository.sh \
	scripts/test-server-dnf-upgrade.sh \
	scripts/dnf-repository-client.sh; do
	bash -n "$root/$path"
done

python3 - "$root" <<'PY'
import json
import pathlib
import re
import sys

root = pathlib.Path(sys.argv[1])
read = lambda name: (root / name).read_text(encoding="utf-8")
workflow = read(".github/workflows/publish-packages.yml")
publisher = read("scripts/publish-package-repositories.sh")
materializer = read("scripts/materialize-package-repository-key.sh")
assembler = read("scripts/assemble-package-repository-publish-tree.py")
client = read("scripts/package-repository-client-ci.sh")
dnf_client = read("scripts/dnf-repository-client.sh")
dnf_template = read("packaging/repositories/dnf-repo.template")
s3_driver = read("scripts/test-rpm-repository.sh")
fedora_44 = "registry.fedoraproject.org/fedora@sha256:539cadb5d8a43564d8abefd6eafdfcbcd4809070efbb900ec248229903db5911"
taskfile = read("Taskfile.yml")

descriptor = json.loads(read("packaging/repositories/production-key-descriptor.json"))
assert descriptor == {
    "apk_public_key_name": "olivares-packages-apk.rsa.pub",
    "apk_public_key_sha256": "467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0",
    "environment": "production",
    "openpgp_fingerprint": "AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8",
    "purpose": "apt-rpm-apk-repository-metadata",
    "schema": "olivares.ai/package-repository-key/v1",
}

for token in (
    "workflow_dispatch:", "release_tag:", "name: packages-publish",
    "actions: read", "--certificate-identity \"$identity\"",
    "bash scripts/assert-cosign-binary.sh --isolate",
    "debian:stable-slim@sha256:04634311a8d5fc442b6eb06d792293c4f3e2268652ca7634e00ce8ef5cc0a28a",
    fedora_44,
    "alpine:latest@sha256:28bd5fe8b56d1bd048e5babf5b10710ebe0bae67db86916198a6eec434943f8b",
    'npm ci --prefix docs-site --ignore-scripts', 'node scripts/check-wrangler-pin.mjs',
    "OLIVARES_REPO_SIGNING_KEY",
    "OLIVARES_REPO_SIGNING_PASSPHRASE", "CLOUDFLARE_API_TOKEN",
    "EXPECTED_REVIEWER_ID: '106011039'", ".reviewer.id == $reviewer_id",
    "custom_branch_policies == true",
    ".total_count == 1", 'select(.type == "required_reviewers")] | length) == 1',
    "--mode stage --apply", "--mode promote --apply",
    "clean apt client verifies staged HTTPS repository",
    "clean rpm client verifies staged HTTPS repository",
    "clean APK client verifies staged HTTPS repository",
    "clean apt client verifies promoted HTTPS repository",
    "olivares-packages.gpg", "cancel-in-progress: false",
    # The rpm trees serve the policy package and the x86_64 Server appliance RPMs together (never olivares-selinux alone).
    '--pattern "olivares-documents_${RELEASE_VERSION}_linux_*.deb"',
    '--pattern "olivares-documents_${RELEASE_VERSION}_linux_*.rpm"',
    '--pattern "olivares-selinux_${RELEASE_VERSION}_linux_noarch.rpm"',
    '--pattern "olivares-appliance-base_${RELEASE_VERSION}_linux_amd64.rpm"',
    '--pattern "olivares-appliance-selinux_${RELEASE_VERSION}_linux_noarch.rpm"',
    'https://github.com/olivaresai/olivares-server/.github/workflows/appliance-image.yml@refs/tags/${tag}',
    'bash scripts/test-server-dnf-upgrade.sh',
    'python3 -I scripts/probe-server-release.py',
    'python3 -I scripts/inspect-package-channel.py',
    'python3 -I scripts/test-server-release-channel-state.py',
    # While no Server release of the version is published, the appliance policy is built for the release's signed
    # olivares-selinux, from the release tag's sources, and the paired shape is published.
    'bash scripts/build-selinux-package.sh --dist "$server_dist"',
    '--appliance-for "$dist/olivares-selinux_${RELEASE_VERSION}_linux_noarch.rpm"',
    '--source "${RUNNER_TEMP}/tag-tree/packaging/selinux"',
    "printf 'inventory=community-paired\\n'",
    "printf 'dnf_shape=community-paired\\n'",
    '--inventory "$INVENTORY"',
    '--existing-rpm-dir "$EXISTING_RPM_DIR"',
    '--shape "${{ steps.release.outputs.dnf_shape }}"',
    # The indexes keep the release before this one, and each clean client goes back to it and forward again.
    # The person who dispatches may leave it out; the input is checked by the inspection, which refuses any other value.
    '--previous-out "${RUNNER_TEMP}/previous-release" --keep-previous "$KEEP_PREVIOUS"',
    "KEEP_PREVIOUS: ${{ inputs.keep_previous_release }}",
    'previous_args=(--previous-dir "$PREVIOUS_DIR")',
):
    assert token in workflow, token
private_ent = "-".join(("olivares", "enterprise"))
private_dev = "-".join(("olivares", "dev"))
assert private_ent not in workflow and private_dev not in workflow, "public publish-packages.yml must never pin a private workflow identity"
images = re.findall(r"--image\s+(\S+)", workflow)
expected_images = {
    "debian:stable-slim@sha256:04634311a8d5fc442b6eb06d792293c4f3e2268652ca7634e00ce8ef5cc0a28a",
    fedora_44,
    "alpine:latest@sha256:28bd5fe8b56d1bd048e5babf5b10710ebe0bae67db86916198a6eec434943f8b",
}
assert len(images) == 6 and set(images) == expected_images
assert all(images.count(image) == 2 for image in expected_images)
assert workflow.count('--previous "$PREVIOUS_VERSION"') == 6 and workflow.count('"${previous_args[@]}"') == 3
assert re.search(r"(?m)^      keep_previous_release:\n(?:        .*\n)*?        default: true\n        type: boolean\n", workflow)
assert "pull_request:" not in workflow and "push:" not in workflow
assert "npm install --global wrangler" not in workflow
assert (workflow.index("npm ci --prefix docs-site --ignore-scripts") < workflow.index("node scripts/check-wrangler-pin.mjs")
        < workflow.index("docs-site/node_modules/.bin/wrangler") < workflow.index("--mode stage --apply"))
assert "continue-on-error" not in workflow
assert workflow.index("--mode stage --apply") < workflow.index("clean apt client verifies staged HTTPS repository")
assert workflow.index("clean APK client verifies staged HTTPS repository") < workflow.index("--mode promote --apply")
assert workflow.index("--mode promote --apply") < workflow.index("clean apt client verifies promoted HTTPS repository")

# rpm is S3's signed path end to end: rendered by S3, adopted by the renderer,
# verified with S3's verifier, and checked by the DNF5 client with both gpg
# checks and the pinned key. No gpgcheck=0 rpm path and no test latch remain.
for token in (
    "bash scripts/test-rpm-repository.sh --self-test",
    'bash scripts/test-rpm-repository.sh --publish-rpm --assets "$DIST"',
    '--server-assets "$SERVER_DIST" --server-checksums "$SERVER_DIST/SHA256SUMS-server"',
    '--public-key "$KEY_DIR/olivares-packages.asc" --out "$rpm_tree"',
    '--work "${RUNNER_TEMP}/rpm-publish-work"',
    'work="${RUNNER_TEMP}/rpm-publish-work"',
    '--out "$output" --rpm-tree "$rpm_tree"',
    '--apk-key "$KEY_DIR/$APK_PUBLIC_KEY_NAME" --rpm-s3',
    '--baseurl "$PACKAGE_ORIGIN/staging/$STAGING_ID/stable/rpm/\\$basearch"',
    '--baseurl "$PACKAGE_ORIGIN/stable/rpm/\\$basearch"',
    '--gpgkey "$KEY_DIR/olivares-packages.asc"',
    '--evidence-file "${RUNNER_TEMP}/package-evidence/rpm.ok" --staging-id "$STAGING_ID"',
):
    assert token in workflow, token
assert workflow.count("bash scripts/dnf-repository-client.sh") == 2
for absent in (
    "--family rpm",
    "gpgcheck=0",
    "fedora:latest",
    "OLIVARES_PACKAGE_REPO_TEST_ONLY",
    "--test-install-pins-script",
    "--test-install-script",
):
    assert absent not in workflow, absent
assert workflow.index("--publish-rpm") < workflow.index("scripts/render-package-repositories.py")
assert workflow.index("scripts/inspect-package-channel.py") < workflow.index("scripts/materialize-package-repository-key.sh")
# What the publication installs is pinned by digest and fetched before the key is on the host: the policy's build tools
# and the signing tools. A step that installs a package by name from a distribution's repository stops the day that
# repository drops the build.
materialize = workflow.index("scripts/materialize-package-repository-key.sh")
for step in ("scripts/build-selinux-package.sh --dist", "scripts/test-rpm-repository.sh --build-tools"):
    assert workflow.index(step) < materialize, step
assert '--tools-image "$TOOLS_IMAGE"' in workflow and "TOOLS_IMAGE: ${{ steps.tools.outputs.image }}" in workflow
installs = re.findall(r"(?m)^(?!\s*#).*\b(?:dnf5?|microdnf|yum|apt|apt-get|zypper|apk)\b.*\b(?:install|add)\b.*$", workflow)
assert not installs, installs
assert re.search(r"id:\s*key\n\s*if:\s*steps\.channel\.outputs\.action == 'publish'", workflow), (
    "signing key decryption must run only when steps.channel.outputs.action == 'publish'"
)
assert workflow.index("--mode stage --apply") < workflow.index("clean rpm client verifies staged HTTPS repository")
assert workflow.index("clean rpm client verifies staged HTTPS repository") < workflow.index("bash scripts/test-server-dnf-upgrade.sh")
assert workflow.index("bash scripts/test-server-dnf-upgrade.sh") < workflow.index("--mode promote --apply")
assert workflow.index("--mode promote --apply") < workflow.index("clean rpm client verifies promoted HTTPS repository")
assert "pkg_gpgcheck=1" in dnf_template and "repo_gpgcheck=1" in dnf_template
# DNF 4 (AlmaLinux 10, RHEL 10) checks package signatures only through gpgcheck.
assert re.findall(r"(?m)^\s*gpgcheck=(.*)$", dnf_template) == ["1"]
for token in (
    "REVIEWED_BASEURL", "render_repo_file", "repo_file_is_closed", "--evidence-file", "--staging-id",
    "makecache --setopt=olivares.skip_if_unavailable=False",
    "--from-repo=olivares", "--installed-from-repo=olivares",
    "--setopt=install_weak_deps=False", "/etc/dnf/libdnf5.conf.d/99-olivares-gpgcheck.conf",
    '"downgrade $package-$previous" "upgrade $package"',
):
    assert token in dnf_client, token
for token in ("publish_rpm()", "check_tool_identity \"$image_id\"", "--init --rm --network none --security-opt no-new-privileges",
              "cleanup_publish_work"):
    assert token in s3_driver, token

for token in (
    "DRY-RUN", "OLIVARES_PACKAGE_PUBLISH_APPROVED", "docs-site/package.json", "want pinned $wrangler_pin",
    "olivares-packages | olivares-packages-sandbox", "staging/$staging_id",
    "families=(apt rpm apk)", 'for family in "${families[@]}"', '"$evidence_dir/$family.ok"',
    "root_files", "content_files",
    "families+=(pacman)", "pacman_verify_tree", "pacman-render)",
    "*/pacman/*/olivares.db | */pacman/*/olivares.db.sig", "*.pkg.tar.zst | *.pkg.tar.zst.sig | keys/*",
    "*.sig) printf '%s\\n' application/pgp-signature", "pacman database is unsigned",
    "signature does not verify with $pacman_key_rel", "OLIVARES_PACMAN_SIGNING_FINGERPRINT",
    "OLIVARES_PACMAN_EXPECTED_FINGERPRINT", "is not the expected key", '-path "$tree/pacman/*"',

    "for rel in \"${content_files[@]}\"", "for rel in \"${root_files[@]}\"",
    "rolling canonical objects back", "wrangler_says_absent", "'✘ [ERROR] The specified key does not exist.'",
    "put_and_verify", "is_immutable_key", "refusing overwrite",
    "cache_for_key", "private, no-store", ".inventory.sha256",
):
    assert token in publisher, token
# A wrong "absent" skips the immutability check and lets a rollback delete a live object: only
# wrangler's exact missing-key answer counts, never a substring of an error that echoes the key.
assert "grep -Eiq '10007" not in publisher, "loose absent-object match"
assert publisher.index('for rel in "${content_files[@]}"') < publisher.index('for rel in "${root_files[@]}"')
# The two files a host adds the repository with: one canonical origin in the assembler, and the
# publisher refuses a tree whose files differ from what the assembler writes before any R2 access.
assert 'CANONICAL_ORIGIN = "https://packages.olivares.ai"' in assembler
assert "--check-pins" in assembler
assert 'args.inventory in ("release", "community-paired", "community-release")' in assembler
assert publisher.index("--check-user-files") < publisher.index("DRY-RUN")
assert publisher.index("--check-pins") < publisher.index("DRY-RUN")
for name in ("olivares.sources", "olivares.repo"):
    assert name in publisher, name
# The pacman checks run before the dry-run exit, so an unsigned database never stages.
assert publisher.index("\tpacman_verify_tree\n\tfamilies+=(pacman)") < publisher.index("DRY-RUN")
# S3's rpm delivery.json and checksums.txt name the rpms and the signed repomd:
# they are promoted after both, last, and apt/apk classification is unchanged.
for token in ('pointer_files+=("$rel")', "*/rpm/*/delivery.json | */rpm/*/checksums.txt)"):
    assert token in publisher, token
assert (
    publisher.index('for rel in "${root_files[@]}"')
    < publisher.index('for rel in "${pointer_files[@]}"')
    < publisher.index("promote_one .inventory.sha256")
)

battery = read("scripts/test-package-publish.sh")
for token in (
    "mutant without client evidence", "mutant partial promotion",
    "mutant ambiguous canonical read", "FAKE_GET_ERROR_KEY",
    "mutant immutable package collision",
    "previous canonical package", "FAKE_FAIL_KEY=stable/apt/dists/stable/InRelease",
    "positive promotion writes content before signed discovery roots",
    "positive promotion writes the by-hash indexes before the InRelease that names them",
    "scripts/test-package-publish-pacman.sh", "19/19 cases green",
):
    assert token in battery, token
pacman_battery = read("scripts/test-package-publish-pacman.sh")
for token in (
    "case_unsigned_database", "case_wrongly_signed_database", "case_altered_database",
    "case_unsigned_package", "case_database_names_other_bytes", "case_promote_needs_pacman_evidence",
    "case_render_then_publish_roots_last", "TEST ONLY", "case_tree_wholly_signed_by_another_key",
    "case_pacman_without_expected_fingerprint", "case_toplevel_pacman_tree_is_checked",
    "case_render_under_a_long_tmpdir",
):
    assert token in pacman_battery, token

for token in (
    "member.isfile()", "member.name.startswith", "PurePosixPath",
    "O_NOFOLLOW", "set(names) != expected", "tracked production anchor",
    "OpenPGP secret does not match", "APK private key does not match",
):
    assert token in materializer, token
for token in (
    "stable/security renders disagree", "contains a non-regular entry",
    "differs from the materialized production anchor", "olivares-packages.gpg",
):
    assert token in assembler, token
for token in (
    "--repository-url", "https://packages[.]olivares[.]ai",
    "--evidence-file", "--staging-id", "curl --fail", "repo_gpgcheck=1",
    "checked by dnf-repository-client.sh, not this gpgcheck=0 client",
    "/etc/apt/sources.list.d/olivares.list",
    'Dir::Etc::sourcelist=$olivares_list', "Dir::Etc::sourceparts=-",
    "--print-uris", "--no-install-recommends",
    "--repositories-file", 'olivares@olivares=$version',
    '--allow-downgrades install "olivares=$previous"', 'apk add "$apk_name=$previous"',
):
    assert token in client, token
for token in ("require_s3_rpm", "unsigned rpm render, not S3's signed tree", "olivares.ai/rpm-delivery/v1"):
    assert token in assembler, token

for target in ("lint:package-publish", "lint:package-publish:selftest"):
    assert f"  {target}:" in taskfile

# INSTALL.md shows only the install methods the release install gate qualifies (`supported-systems.py table
# --check` refuses the package repositories' marker anywhere on it); every other method is kept word for word in
# the install record (docs/install-record), which the Community export withholds, so its entry is read where the
# tree carries it.
# export-closure: absent-by-design docs/install-record/install/033-package-repositories.md — read only where docs/install-record is present; the export withholds the record
documents = [
    read("docs/RELEASE-INSTALLER.md"),
    read("docs-site/src/content/docs/how-to/install-from-packages.md"),
]
record = root / "docs/install-record/install/033-package-repositories.md"
if (root / "docs/install-record").is_dir():
    documents.append(record.read_text(encoding="utf-8"))
# All public surfaces record that https://packages.olivares.ai is live for APT, DNF, and APK
# with the production keys, while keeping the verified GitHub Release assets as a fallback.
for document in documents:
    normalized = " ".join(document.split())
    assert "Proposed package repositories" not in normalized
    assert "No package-repository URL is live" not in normalized
    assert "https://packages.olivares.ai" in normalized
    assert "AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8" in normalized
    assert "https://packages.olivares.ai/olivares-packages.asc" in normalized
    assert "https://packages.olivares.ai/olivares.sources" in normalized
    assert "https://packages.olivares.ai/olivares.repo" in normalized
    assert "https://packages.olivares.ai/olivares-packages-apk.rsa.pub" in normalized
    assert "https://packages.olivares.ai/stable/apk" in normalized
    assert "GitHub Release assets" in normalized
assert "verified GitHub Release assets below remain available as a direct" in " ".join(documents[1].split())
PY

printf '%s\n' 'package publish contract: OK — custody, protected dispatch, staged reread, native evidence and roots-last rollback wired'
