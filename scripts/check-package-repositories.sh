#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Static, network-free half of DIST-24-06. The behavioural half is
# test-package-repositories.sh; the hosted workflow owns real native clients.
set -uo pipefail
LC_ALL=C
export LC_ALL

root="${OLIVARES_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)}"
failures=0
fail() { printf 'package repository contract: FAIL — %s\n' "$*" >&2; failures=$((failures + 1)); }
blind() { printf 'package repository contract: COULD NOT CHECK — %s\n' "$*" >&2; exit 2; }

for tool in bash grep python3; do
	command -v "$tool" >/dev/null 2>&1 || blind "required tool is unavailable: $tool"
done
files=(
	.github/workflows/package-repositories.yml
	scripts/package_repository_lib.py
	scripts/package_repository_test_fixtures.py
	scripts/render-package-repositories.py
	scripts/verify-package-repositories.py
	scripts/generate-package-repository-test-key.sh
	scripts/package-repository-client-ci.sh
	scripts/check-package-repositories.sh
	scripts/test-package-repositories.sh
	INSTALL.md
	docs/RELEASE-INSTALLER.md
	docs-site/src/content/docs/how-to/install-from-packages.md
)
for path in "${files[@]}"; do
	[[ -f "$root/$path" ]] || fail "missing $path"
done
for path in \
	scripts/generate-package-repository-test-key.sh \
	scripts/package-repository-client-ci.sh \
	scripts/check-package-repositories.sh \
	scripts/test-package-repositories.sh; do
	bash -n "$root/$path" || fail "$path does not parse as bash"
done

python3 - "$root" <<'PY' || fail 'producer/verifier/workflow/task/document contract is broken'
import pathlib
import sys

root = pathlib.Path(sys.argv[1])
python_files = (
    "scripts/package_repository_lib.py",
    "scripts/package_repository_test_fixtures.py",
    "scripts/render-package-repositories.py",
    "scripts/verify-package-repositories.py",
)
for name in python_files:
    source = (root / name).read_text(encoding="utf-8")
    compile(source, name, "exec")

renderer = (root / "scripts/render-package-repositories.py").read_text(encoding="utf-8")
verifier = (root / "scripts/verify-package-repositories.py").read_text(encoding="utf-8")
keygen = (root / "scripts/generate-package-repository-test-key.sh").read_text(encoding="utf-8")
client = (root / "scripts/package-repository-client-ci.sh").read_text(encoding="utf-8")
battery = (root / "scripts/test-package-repositories.sh").read_text(encoding="utf-8")
workflow = (root / ".github/workflows/package-repositories.yml").read_text(encoding="utf-8")
taskfile = (root / "Taskfile.yml").read_text(encoding="utf-8")
mainline = (root / ".github/workflows/mainline-ci.yml").read_text(encoding="utf-8")

for token in (
    "Packages.gz", "Release.gpg", "InRelease", "pool/main/o/olivares",
    "repodata", "repomd.xml.asc", "primary.xml.gz", "APKINDEX.tar.gz",
    ".SIGN.RSA256.", "include_eof=False", 'fields.append("D:"',
    "repository-manifest.json", 'choices=("stable", "security")',
):
    assert token in renderer, token
for token in (
    "OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE",
    "OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE",
    "OLIVARES_PACKAGE_REPO_APK_PRIVATE_KEY_FILE",
    "OLIVARES_PACKAGE_REPO_TEST_ONLY",
    "CANNOT SIGN",
):
    assert token in renderer, token
assert "exit 2" in keygen and "TEST ONLY" in keygen
for token in (
    "externally trusted OpenPGP public key", "externally trusted APK public key",
    "byte-identical", "manifest identity/version/channel differs",
    "trailing EOF blocks", "APKINDEX dependencies differ",
    # One record per served file, counted from the inventory: each rpm-md tree also serves the
    # noarch policy rpm, so a fixed count would accept a tree that drops or repeats one.
    "len(trees) if package.format == \"rpm\" and package.arch == \"noarch\" else 1 for package in packages",
    'f"repository manifest must contain exactly {wanted_records} {args.inventory} package records"',
):
    assert token in verifier, token

for label in (
    "mutant-wrong-signing-key", "mutant-package-without-index",
    "mutant-stable-serves-security", "mutant-real-key-absent",
    "mutant-unsigned-rpm-as-s3", "mutant-s3-rpm-changed",
    "mutant-s3-rpm-other-payload", "mutant-assemble-unsigned-rpm",
    "mutant-s3-rpm-extra-file",
    "mutant-apkindex-sig-trailing-eof", "mutant-apkindex-sig-minimal-eof",
    "apkindex-depends-propagated", "mutant-apkindex-missing-depends",
):
    assert label in battery, label
assert "9/9 mutants red with positive controls" in battery
# The host block: a real apt on the assembled tree, the assembler's own check of the two user
# files, and the refusals they must keep. Deleting any of them must turn this lint red.
for label in (
    "user-files-check-accepts-assembled-tree", "mutant-check-repo-file-reopens-a-check",
    "mutant-check-sources-file-other-origin", "apt-update-verifies-release-1",
    "apt-package-is-release-1-asset", "mutant-repo-file-without-gpgcheck",
    "mutant-repo-file-appended-override", "mutant-apt-wrong-key",
    "mutant-repo-file-key-from-repository-address", "mutant-repo-file-second-gpgkey-line",
    "mutant-repo-file-gpgkey-continuation",
    "apt-offers-release-1-to-2", "apt-package-is-release-2-asset", "mutant-apt-tampered-index",
):
    assert label in battery, label
# The unattended-upgrades pattern in the install guide matches these Release fields.
for token in ('"Origin: Olivares AI"', 'f"Suite: {channel}"'):
    assert token in renderer, token
for token in (
    'apt-get -y install "olivares=$version"', "repo_gpgcheck=1", "dnf -y install",
    "apk update", 'apk add "olivares=$version"', "apk fetch", "cmp -s",
    "/repository/keys/olivares-package-repository.asc",
):
    assert token in client, token
assert "--allow-untrusted" not in client

assert "workflow_dispatch:" in workflow and "pull_request:" not in workflow
guard = "if: github.repository == 'olivaresai/olivares' || vars.OLIVARES_RELEASE_PROFILE == 'preprod'"
assert workflow.count(guard) == 1
assert "TEST-ONLY-package-repositories" in workflow
assert "actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9" in workflow
for forbidden in ("wrangler ", "aws s3", "rclone ", "gh release upload", "pages deploy"):
    assert forbidden not in workflow.lower(), forbidden

for target in ("lint:package-repos", "lint:package-repos:selftest"):
    assert f"  {target}:" in taskfile
    assert f"run: task {target}" in mainline

# INSTALL.md shows only the install methods the release install gate qualifies (`supported-systems.py table
# --check` refuses the repositories' marker anywhere on it); every other method is kept word for word in the
# install record (docs/install-record), which the Community export withholds, so its entry is read where the
# tree carries it.
# export-closure: absent-by-design docs/install-record/install/033-package-repositories.md — read only where docs/install-record is present; the export withholds the record
docs = [
    (root / "docs/RELEASE-INSTALLER.md").read_text(encoding="utf-8"),
    (root / "docs-site/src/content/docs/how-to/install-from-packages.md").read_text(encoding="utf-8"),
]
page = docs[1]
if (root / "docs/install-record").is_dir():
    docs.append((root / "docs/install-record/install/033-package-repositories.md").read_text(encoding="utf-8"))
# All public surfaces record that https://packages.olivares.ai is live for APT, DNF, and APK
# with the production keys, while keeping the verified GitHub Release assets as a fallback.
for document in docs:
    normalized = " ".join(document.split())
    assert "Proposed package repositories" not in normalized
    assert "No package-repository URL is live" not in normalized
    assert "https://packages.olivares.ai" in normalized
    assert "https://packages.olivares.ai/olivares-packages-apk.rsa.pub" in normalized
    assert "https://packages.olivares.ai/stable/apk" in normalized
    assert "GitHub Release assets" in normalized
normalized_page = " ".join(page.split())
assert "Signed APT (`deb822`), DNF (`rpm-md`), and APK package" in normalized_page
assert "verified GitHub Release assets below remain available as a direct" in normalized_page

# The commands the docs give a host name the files the publish tree carries and the key
# the tracked descriptor pins.
import importlib.util
import json
import re

spec = importlib.util.spec_from_file_location("assembler", root / "scripts/assemble-package-repository-publish-tree.py")
assembler = importlib.util.module_from_spec(spec)
spec.loader.exec_module(assembler)
fingerprint = json.loads((root / "packaging/repositories/production-key-descriptor.json").read_text(encoding="utf-8"))["openpgp_fingerprint"]
for token in (
    fingerprint,
    "https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources",
    "https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo",
    "https://packages.olivares.ai/olivares-packages.asc",
    f"https://packages.olivares.ai/olivares-packages.asc -o {assembler.RPM_KEY_PATH}",
    f"gpg --show-keys --fingerprint {assembler.RPM_KEY_PATH}",
    '"origin=Olivares AI,suite=stable,site=packages.olivares.ai"',
):
    assert token in page, token
# The dnf key is stored and fingerprinted before the repo file that names it exists, and the repo
# file the assembler renders names that stored file and no other key.
store = page.index(f"-o {assembler.RPM_KEY_PATH}")
assert (store < page.index(f"gpg --show-keys --fingerprint {assembler.RPM_KEY_PATH}")
        < page.index("-o /etc/yum.repos.d/olivares.repo") < page.index("sudo dnf install olivares"))
served_repo = assembler.repo_file(assembler.CANONICAL_ORIGIN, assembler.REPO_TEMPLATE.read_text(encoding="utf-8"))
assert re.findall(r"(?mi)^\s*gpgkey\s*=\s*(.*)$", served_repo) == [f"file://{assembler.RPM_KEY_PATH}"], served_repo
PY

shellcheck_bin="$(bash "$root/scripts/ensure-shellcheck.sh")" || blind 'cannot provision the pinned shellcheck'
[[ "$shellcheck_bin" == /* && -x "$shellcheck_bin" ]] || blind 'pinned shellcheck path is not executable'
# -x with the scripts' own directory as the source path: the client sources lib/private-origin.sh (its
# `shellcheck source=` directive names it), and the library is checked as part of the script that runs it.
"$shellcheck_bin" -x -P SCRIPTDIR \
	"$root/scripts/generate-package-repository-test-key.sh" \
	"$root/scripts/package-repository-client-ci.sh" \
	"$root/scripts/check-package-repositories.sh" \
	"$root/scripts/test-package-repositories.sh" || fail 'shellcheck rejected a DIST-24-06 script'

if [[ "$failures" -ne 0 ]]; then
	printf 'package repository contract: %d failure(s)\n' "$failures" >&2
	exit 1
fi
printf '%s\n' 'package repository contract: OK — producers, trust domain, clients, workflow and honesty wiring'
