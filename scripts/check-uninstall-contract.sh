#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Static, network-free DIST-24-16 uninstall and migration contract.
set -euo pipefail

root="${OLIVARES_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)}"
for tool in bash grep python3; do
	command -v "$tool" >/dev/null 2>&1 || {
		printf 'uninstall contract: COULD NOT CHECK — missing %s\n' "$tool" >&2
		exit 2
	}
done

for path in \
	cmd/olivares/cmd_uninstall.go cmd/olivares/cmd_uninstall_test.go \
	cmd/olivares/internal/localinstall/manifest.go \
	cmd/olivares/internal/localinstall/manifest_owner_unix.go \
	cmd/olivares/internal/localinstall/manifest_owner_other.go \
	cmd/olivares/internal/localinstall/uninstall.go \
	cmd/olivares/internal/localinstall/uninstall_test.go \
	cmd/olivares/cmd_dr_migration_test.go \
	cmd/olivares/cmd_dr_drill.go core/api/dr_handler.go \
	core/dr/bundle.go core/dr/integrity.go core/dr/lowlevel_test.go \
	docs/contracts/release-index.schema.json scripts/render-release-index.sh \
	scripts/check-release-index.sh \
	scripts/install.sh scripts/install-bootstrap.sh scripts/install-service.sh \
	packaging/nfpm/postinstall.sh packaging/nfpm/preremove.sh packaging/nfpm/postremove.sh \
	packaging/nfpm/preinstall.sh packaging/nfpm/apk-preupgrade.sh packaging/nfpm/rpm-posttrans.sh \
	packaging/openrc/olivares.sh packaging/openrc/load-env.sh \
	packaging/nfpm/package-init-openrc.txt packaging/nfpm/package-init-systemd.txt \
	scripts/check-uninstall-contract.sh scripts/test-uninstall-migration.sh \
	scripts/test-nfpm-openrc.sh scripts/nfpm-apk-postinstall-runtime.sh \
	INSTALL.md docs/RELEASE-INSTALLER.md docs/DR-RUNBOOK.md \
	docs-site/src/content/docs/how-to/install-from-packages.md; do
	[[ -f "$root/$path" ]] || {
		printf 'uninstall contract: FAIL — missing %s\n' "$path" >&2
		exit 1
	}
done
for script in \
	scripts/check-uninstall-contract.sh scripts/test-uninstall-migration.sh \
	scripts/install.sh scripts/install-bootstrap.sh scripts/install-service.sh \
	packaging/nfpm/postinstall.sh packaging/nfpm/preremove.sh packaging/nfpm/postremove.sh \
	packaging/nfpm/preinstall.sh packaging/nfpm/apk-preupgrade.sh packaging/nfpm/rpm-posttrans.sh \
	packaging/openrc/olivares.sh packaging/openrc/load-env.sh \
	scripts/test-nfpm-openrc.sh scripts/nfpm-apk-postinstall-runtime.sh; do
	bash -n "$root/$script"
done

# ⛔ THE .go CENSUS MEASURES TRACKED FILES, NOT THE DISK.
#
# It used to walk `root.rglob("*.go")`, which also descends into IGNORED paths. On 2026-09-03 a
# `.export-tmp/tmp.NZajCfxMeT` leaked on 08-23 (650 files, 20 MB, eleven days old) carried a
# `cmd_support_test.go` with `dr.WriteBundle(` that the tree NO longer has, and the gate went red
# blaming a clean file: measured, 0 occurrences on `origin/main` and 0 on the branch, and the
# only live call in the repository was the allowed one in `core/dr/lowlevel_test.go`.
#
# A census that measures the disk measures the residue of OTHER scripts. `git ls-files` measures
# what the repository says exists, which is the subject this rule is meant to watch.
go_census="$(mktemp)"
trap 'rm -f "$go_census"' EXIT
if ! git -C "$root" ls-files -z -- '*.go' >"$go_census" 2>/dev/null; then
	echo "check-uninstall-contract: 2 COULD NOT CHECK — $root is not a Git tree, so tracked" >&2
	echo "  files cannot be enumerated. A filesystem scan is not a substitute: it would include" >&2
	echo "  ignored residue from other scripts and report findings against valid files." >&2
	exit 2
fi

# -I keeps PYTHONOPTIMIZE from stripping the asserts below and keeps the working
# directory off sys.path, so a planted json.py cannot answer for the real one.
python3 -I - "$root" "$go_census" <<'PY'
import pathlib
import sys

root = pathlib.Path(sys.argv[1])
# The Go census further down measures the REPOSITORY, not the disk. It arrives already built,
# NUL-separated so that a newline in a file name cannot split an entry.
go_census = [b.decode() for b in pathlib.Path(sys.argv[2]).read_bytes().split(b"\0") if b]
read = lambda p: (root / p).read_text(encoding="utf-8")

main = read("cmd/olivares/main.go")
command = read("cmd/olivares/cmd_uninstall.go")
manifest = read("cmd/olivares/internal/localinstall/manifest.go")
manifest_owner = read("cmd/olivares/internal/localinstall/manifest_owner_unix.go")
uninstall = read("cmd/olivares/internal/localinstall/uninstall.go")
render = read("scripts/render-release-index.sh")
release_checker = read("scripts/check-release-index.sh")
schema = read("docs/contracts/release-index.schema.json")
installer = read("scripts/install.sh")
bootstrap = read("scripts/install-bootstrap.sh")
service = read("scripts/install-service.sh")
postinstall = read("packaging/nfpm/postinstall.sh")
preremove = read("packaging/nfpm/preremove.sh")
postremove = read("packaging/nfpm/postremove.sh")
apk_preupgrade = read("packaging/nfpm/apk-preupgrade.sh")
openrc_unit = read("packaging/openrc/olivares.sh")
openrc_env = read("packaging/openrc/load-env.sh")
goreleaser = read(".goreleaser.yaml")
import json
nfpm = json.loads(read("packaging/nfpm/packages.json"))["nfpms"]
pkg_init_apk = read("packaging/nfpm/package-init-openrc.txt").strip()
pkg_init_sysd = read("packaging/nfpm/package-init-systemd.txt").strip()
dr_command = read("cmd/olivares/cmd_dr.go")
dr_drill = read("cmd/olivares/cmd_dr_drill.go")
dr_api = read("core/api/dr_handler.go")
dr_bundle = read("core/dr/bundle.go")
dr_integrity = read("core/dr/integrity.go")
taskfile = read("Taskfile.yml")
# The development tree's per-pull-request workflow is named in a file the export withholds; the public tree has neither,
# and its own pull-request workflow does not run these legs.
# export-closure: absent-by-design .github/ci/workflow-names-private.json — development-only workflow names; the export withholds it and the read below is guarded by file existence
names = root / ".github/ci/workflow-names-private.json"
pr_check = read(".github/workflows/" + json.loads(names.read_text(encoding="utf-8"))["per_pull_request"]) if names.is_file() else None

assert "newUninstallCmd()" in main
for token in (
    "--plan", "--preserve", "--purge", "confirmDestructive",
    "exitcode.New(exitcode.Usage", "localinstall.Load", "localinstall.Execute",
):
    assert token in command
assert command.index("confirmDestructive") < command.index("localinstall.Execute")
for token in (
    "DisallowUnknownFields", "systemLayout", "userSuffixLayout",
    "absent from release-index install_layout", "must contain one allowed binary, config and unit",
    "unexpected system service account", "validateTuple",
    # Custom data roots: a shape policy, never an allowlist, and the drop-in /
    # runtime env are derived from the closed unit and config paths.
    "LayoutCustom", "customDataDir", "at least two levels deep",
    "DropinPath(units[0])", "RuntimeEnvPath(m.Config)",
):
    assert token in manifest
for token in ("want = 0", "writable by group or others"):
    assert token in manifest_owner
for token in (
    "BuildPlan", "if opts.Operation == Plan", "os.Lstat(target)",
    "through a symlink", "purgeDataTree(target, filepath.Base(m.ManifestPath))", "UserCreated", "GroupCreated",
    "reloadServiceManager",
    # A custom data directory needs the closed-layout unit as a second witness
    # before even a plan is printed; an explicit workspace is never removed.
    "corroborateLayout(m, opts.Root)", "does not name data directory", "UnitDataDir(m.Init",
    # The witness preserve records beside the config is the only thing that can
    # stand in for the unit, and a purge removes the tree before the manifest
    # and the witness last, so an interrupted purge stays retryable.
    #
    # It also has to say WHAT is still pending. A record that only proves an uninstall
    # STARTED was read as proof that the software it listed was already gone, so a purge
    # interrupted before it could remove the binary reported success on the retry and
    # left that binary installed (independent review, 2026-09-05, R2). pending_software
    # is that list, and recordPending keeps it truthful when a removal fails.
    "WitnessPath(m)", "writeWitness(m, opts.Root, opts.Operation, pending)", "purgeDataTree(target",
    "PendingSoftware", "pendingSoftware(m, opts.Operation, kept)", "recordPending(",
    "DisallowUnknownFields",
    # Owning the DATA is not controlling the live SERVICE. Only a definition at the
    # closed unit path that executes THIS estate's engine makes this installation the
    # live one; with somebody else's there, nothing of theirs is stopped, removed or
    # deleted (R1).
    "serviceControlOf(m, opts.Root)", "keptByOthers(m, control, liveUnit, witness)",
    "control == serviceOwn", "control != serviceForeign",
):
    assert token in uninstall
assert uninstall.index("through a symlink") < uninstall.index("stopService(m, opts.Run)")
# The plan is printed as ONE table through the terminal renderer. The order that matters
# is unchanged: the second witness is consulted BEFORE anything is shown to the operator.
# It is asserted twice, because a marker only proves the order of the call it spells:
# the table print comes after the corroboration, and NO use of the operator's output
# other than its nil default precedes the corroboration, whatever the call is named.
corroborated = uninstall.index("corroborateLayout(m, opts.Root)")
assert corroborated < uninstall.index("termrender.New(opts.Out, termrender.Options{}).Table(plan)")
nil_default = ("opts.Out == nil {", "opts.Out = io.Discard")
at, early = uninstall.find("opts.Out"), []
while at != -1 and at < corroborated:
    if not any(uninstall.startswith(form, at) for form in nil_default):
        early.append(uninstall.count("\n", 0, at) + 1)
    at = uninstall.find("opts.Out", at + 1)
assert not early, f"uninstall.go writes to the operator before the layout is corroborated: line(s) {early}"
assert uninstall.index("writeWitness(m, opts.Root, opts.Operation, pending)") < uninstall.index("removeExact(target)")
assert 'Role: "workspace"' in uninstall and 'Role: "witness"' in uninstall
# The service is stopped only when this estate holds the live definition, and the shared
# identities are removed only when it is not somebody else's.
assert 'opts.Root == "" && control == serviceOwn' in uninstall
assert 'opts.Root == "" && m.Mode == "system" && control != serviceForeign' in uninstall
unitparse = read("cmd/olivares/internal/localinstall/unitparse.go")
for token in (
    "func UnitDataDir(", '"ExecStart"', '"command_args="', '"command_args_base"', "ProgramArguments", "ambiguous",
    # OpenRC consumes command_args= only. A command_args_base= witnesses where a
    # command_args= assignment copies it in as the whole word $command_args_base, and
    # every command_args= assignment must prove the same directory: an unreferenced or
    # later-replaced base is a stale mention (independent review 2026-09-05, B1).
    "openrcBaseReference(", "no --data-dir in another",
    # A directive only witnesses when the init system would RUN it and it runs the
    # recorded program: an ExecStart= in [Unit] and one starting another binary are
    # inert text about this estate (R3).
    'section != "Service"', "args[0] != program",
):
    assert token in unitparse, token

system_paths = (
    "/opt/olivares", "/opt/olivares/bin/olivares", "/usr/bin/olivares",
    "/usr/local/bin/olivares", "/etc/olivares/olivares.env",
    "/Library/Preferences/dev.olivares.olivares.env", "/var/lib/olivares",
    "/Library/Application Support/Olivares", "/etc/init.d/olivares",
    "/etc/systemd/system/olivares.service", "/usr/lib/systemd/system/olivares.service",
    "/Library/LaunchDaemons/dev.olivares.olivares.plist",
)
for path in system_paths:
    assert path in render, path
    assert path in manifest, path
    assert path in release_checker, path
for suffix in (
    "/.local/bin/olivares", "/.config/olivares/olivares.env",
    "/.local/share/olivares", "/.config/systemd/user/olivares.service",
    "/Library/LaunchAgents/dev.olivares.olivares.plist",
):
    assert suffix in render, suffix
    assert suffix in manifest, suffix
    assert suffix in release_checker, suffix
for token in ("install_layout", "olivares.ai/install-layout/v1", "uniqueItems"):
    assert token in schema

for source in (installer, bootstrap):
    assert source.index('if [ "$uninstall" -eq 1 ]') < source.index("dl() {")
    assert 'exec "$@"' in source
    assert '--yes is valid only with --uninstall --purge' in source
    assert 'installed binary path is not absolute' in source
for source in (service, postinstall):
    assert "olivares.ai/local-install/v2" in source
    assert "user_created" in source and "group_created" in source
# The adapter records which layout it rendered and refuses the shapes the
# consumer refuses, so no manifest it writes is one the uninstaller rejects.
for token in ('"layout": "%s"', "at least two levels deep", "refuse_link_components", "quote_unit"):
    assert token in service, token
assert "uninstall --preserve" in preremove and "uninstall --plan" in preremove
assert "rm -rf /var/lib/olivares" not in postremove
assert "uninstall --purge" in postremove
assert pkg_init_apk == "openrc", pkg_init_apk
assert pkg_init_sysd == "systemd", pkg_init_sysd
assert '"init": "$OLIVARES_PKG_INIT"' in postinstall
assert '"init": "systemd"' not in postinstall
assert postinstall.index("pkg_init") < postinstall.index("command -v systemctl")
assert 'OLIVARES_PKG_INIT" = systemd ] && command -v systemctl' in postinstall
assert "/etc/init.d/olivares" in postinstall
assert "rc-service olivares start" in postinstall
assert "rc-update add olivares default" in postinstall
assert "does not enable or start" in postinstall
assert "journalctl -u olivares" in postinstall
assert "rc-service olivares status" in preremove
assert "rc-service olivares stop" in preremove
assert "rc-update del olivares default" in preremove
assert "apk-preupgrade.sh" in preremove
assert "rc-service olivares stop" in apk_preupgrade
assert "rc-update add" not in apk_preupgrade
assert "pkg-upgrade-was-active" in apk_preupgrade and "pkg-upgrade-was-active" in postinstall
assert "export \"$line\"" not in openrc_unit
assert "export \"$line\"" not in openrc_env
assert "olivares_load_env" in openrc_env
assert "command_user=\"olivares:olivares\"" in openrc_unit
assert "command=\"/usr/bin/olivares\"" in openrc_unit
assert "serve --data-dir=/var/lib/olivares" in openrc_unit
assert "--listen=:8443" in openrc_unit
assert "--grpc-listen=:8444" in openrc_unit
assert "/usr/lib/olivares/openrc-load-env.sh" in openrc_unit
assert "output_log=\"/var/log/olivares.log\"" in openrc_unit
assert "error_log=\"/var/log/olivares.log\"" in openrc_unit
assert "output_logger" not in openrc_unit
assert "chown olivares:olivares /var/lib/olivares" in openrc_unit
assert "ip link set lo up" in openrc_unit
assert "/var/log/olivares.log" in postinstall
assert ". \"$olivares_config\"" not in openrc_unit
assert "source " not in openrc_env
assert all(entry["version_schema"] == "none" for entry in nfpm)
assert "nfpms:" not in goreleaser, "the builtin packager would normalize monthly versions"
assert sum(c.get("src") == "packaging/systemd/olivares.service" for entry in nfpm for c in entry["contents"]) == 3
# Two entries: deb/rpm/apk from both base builds, and the Arch Linux package from the
# linux/amd64 build only.
assert len(nfpm) == 2
assert nfpm[0]["formats"] == ["deb", "rpm", "apk"] and nfpm[0]["ids"] == ["olivares", "olivares-ports"]
contents = nfpm[0]["contents"]
apk_units = [c for c in contents if c.get("dst") == "/etc/init.d/olivares"]
assert len(apk_units) == 1 and apk_units[0].get("packager") == "apk"
assert int(apk_units[0].get("file_info", {}).get("mode", 0)) in (0o755, 755, 493)
sysd = [c for c in contents if c.get("src") == "packaging/systemd/olivares.service"]
assert {c.get("packager") for c in sysd} == {"deb", "rpm"}
stamps = [c for c in contents if c.get("dst") == "/usr/lib/olivares/package-init"]
assert {c.get("packager") for c in stamps} == {"deb", "rpm", "apk"}
arch = nfpm[1]
assert arch["formats"] == ["archlinux"] and arch["ids"] == ["olivares"]
arch_dst = {c.get("dst"): c for c in arch["contents"]}
assert arch_dst["/usr/lib/olivares/package-init"]["src"] == "packaging/nfpm/package-init-systemd.txt"
assert arch_dst["/usr/lib/systemd/system/olivares.service"]["src"] == "packaging/systemd/olivares.service"
assert "/var/lib/olivares" not in arch_dst and "/etc/init.d/olivares" not in arch_dst
assert arch["scripts"] == {"postinstall": "packaging/nfpm/archlinux-postinstall.sh",
                           "preremove": "packaging/nfpm/archlinux-preremove.sh",
                           "postremove": "packaging/nfpm/archlinux-postremove.sh"}
assert arch["archlinux"]["scripts"] == {"postupgrade": "packaging/nfpm/archlinux-postinstall.sh"}
apk_stamp = [c for c in stamps if c.get("packager") == "apk"][0]
assert apk_stamp.get("src") == "packaging/nfpm/package-init-openrc.txt"
data_dirs = [c for c in contents if c.get("dst") == "/var/lib/olivares"]
assert {c.get("packager") for c in data_dirs} == {"deb", "rpm"}
assert nfpm[0]["apk"]["scripts"]["preupgrade"] == "packaging/nfpm/apk-preupgrade.sh"
assert nfpm[0]["overrides"]["deb"]["scripts"]["preinstall"] == "packaging/nfpm/preinstall.sh"
assert nfpm[0]["overrides"]["rpm"]["scripts"]["preinstall"] == "packaging/nfpm/preinstall.sh"
assert "preinstall" not in nfpm[0]["scripts"]
assert nfpm[0]["rpm"]["scripts"] == {"posttrans": "packaging/nfpm/rpm-posttrans.sh"}
assert "posttrans" not in nfpm[0]["scripts"]
assert nfpm[0]["apk"]["scripts"]["postupgrade"] == "packaging/nfpm/postinstall.sh"
assert "scripts/test-nfpm-openrc.sh" in taskfile
assert "scripts/nfpm-apk-postinstall-runtime.sh" in taskfile
assert "  lint:nfpm-apk-postinstall-runtime:" in taskfile
assert pr_check is None or "run: task lint:nfpm-apk-postinstall-runtime" in pr_check

for token in (
    "AuthenticateBundle", "VerifyBundleIntegrity", "hmac-sha256-kek-v1",
    "manifest authentication mismatch", "payload digest mismatch",
):
    assert token in dr_integrity
for token in (
    "CheckImportCompatibility", "allow-legacy-unsigned", "VerifyBundleIntegrity",
):
    assert token in dr_command
for source in (dr_command, dr_drill, dr_api):
    assert "WriteAuthenticatedBundle" in source
for source in (dr_command, dr_api):
    assert "CheckImportCompatibility" in source
for source in (dr_command, dr_drill, dr_api):
    assert "VerifyBundleIntegrity" in source
assert "refusing DR import from newer engine" in dr_integrity
assert "requires an authenticated manifest" in dr_bundle

# The low-level serializer is deliberately internal-by-convention: an added
# producer must not bypass AuthenticateBundle. This census scans every tracked
# Go file for the literal WriteBundle( (qualified, aliased or in-package),
# without relying on rg (which the house hook does not provide).
# A line whose first non-space characters are // is a comment, not a caller.
# Every allowlisted file must be tracked and be a test file, so a stale entry
# cannot sit inert and the set cannot silently widen to production code.
#
# The test files below call the serializer directly, by design:
# - Fixture builders must hand the writer a member it would not produce itself:
#   a pre-v2 manifest, or a sealed stream mutated before it is read. They cannot
#   use WriteAuthenticatedBundle, which stamps the current format and seals the
#   snapshot, so each authenticates its manifest once and only then writes it.
# - Refusal tests call the serializer to prove it rejects unsafe input; the
#   call itself is the subject under test and must return an error.
bundle_fixtures = {
    "cmd/olivares/cmd_dr_sealed_test.go",
    "core/api/dr_sealed_restore_test.go",
    "core/dr/bundle_format_test.go",
    "core/dr/bundle_manifest_test.go",
    "core/dr/dr_test.go",
}
serializer_refusal_tests = {
    "core/dr/lowlevel_test.go",
    "core/dr/snapshot_seal_test.go",
}
tracked = set(go_census)
assert tracked, "tracked Go census is empty"
for rel in bundle_fixtures | serializer_refusal_tests:
    assert rel in tracked, rel
    assert rel.endswith("_test.go"), rel


def call_lines(lines, name):
    return [
        n
        for n, line in enumerate(lines)
        if name in line and not line.lstrip().startswith("//")
    ]


for rel in go_census:
    if rel in ("core/dr/bundle.go",):
        continue
    lines = (root / rel).read_text(encoding="utf-8").splitlines()
    writes = call_lines(lines, "WriteBundle(")
    if rel in bundle_fixtures:
        auths = call_lines(lines, "AuthenticateBundle(")
        assert len(writes) == 1, rel
        assert len(auths) == 1, rel
        assert auths[0] < writes[0], rel
        continue
    if rel in serializer_refusal_tests:
        assert len(writes) == 1, rel
        continue
    assert not writes, rel

for target in ("lint:uninstall-contract", "lint:uninstall-contract:selftest"):
    assert f"  {target}:" in taskfile
    assert pr_check is None or f"run: task {target}" in pr_check

docs = "\n".join(read(p) for p in (
    "INSTALL.md", "docs/RELEASE-INSTALLER.md", "docs/DR-RUNBOOK.md",
    "docs-site/src/content/docs/how-to/install-from-packages.md",
))
for token in (
    "olivares uninstall --plan", "olivares uninstall --preserve",
    "olivares uninstall --purge", "hmac-sha256-kek-v1",
    "--allow-legacy-unsigned", "newer engine",
):
    assert token in docs, token
PY

printf '%s\n' 'uninstall contract: OK — indexed removal, authenticated migration and gate parity wired'
