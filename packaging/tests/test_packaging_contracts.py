# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only

"""Contract tests for Olivares AI packaging artifacts.

Verifies static invariants across packaging/nfpm/packages.json,
packaging/systemd/*.service, packaging/**/*.sh,
packaging/container/Dockerfile.release, and packaging/windows/.
"""

import json
import pathlib
import posixpath
import re
import subprocess
import unittest


REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]
PACKAGING_DIR = REPO_ROOT / "packaging"

# Build-time generated binaries referenced by nfpm contents are staged by
# GoReleaser during release builds rather than tracked in git.
BUILD_ARTIFACT_PREFIXES = ("bin/",)

OCTAL_MODE_RE = re.compile(r"^0?[0-7]{3,4}$")


def _parse_systemd_unit(path: pathlib.Path) -> dict[str, dict[str, list[str]]]:
    """Parse a systemd unit file into {section: {key: [values...]}}."""
    sections: dict[str, dict[str, list[str]]] = {}
    current: str | None = None
    for raw_line in path.read_text(encoding="utf-8").splitlines():
        line = raw_line.strip()
        if not line or line.startswith(("#", ";")):
            continue
        if line.startswith("[") and line.endswith("]"):
            current = line[1:-1].strip()
            sections.setdefault(current, {})
            continue
        if current is None or "=" not in line:
            continue
        key, value = line.split("=", 1)
        sections[current].setdefault(key.strip(), []).append(value.strip())
    return sections


def _parse_dockerfile_instructions(path: pathlib.Path) -> list[tuple[str, str]]:
    """Return a list of (INSTRUCTION, argument) tuples from a Dockerfile."""
    instructions: list[tuple[str, str]] = []
    buf: list[str] = []
    for raw_line in path.read_text(encoding="utf-8").splitlines():
        stripped = raw_line.strip()
        if not buf and (not stripped or stripped.startswith("#")):
            continue
        if stripped.endswith("\\"):
            buf.append(stripped[:-1].rstrip())
            continue
        buf.append(stripped)
        full = " ".join(part for part in buf if part).strip()
        buf = []
        if not full or full.startswith("#"):
            continue
        parts = full.split(None, 1)
        instr = parts[0].upper()
        arg = parts[1].strip() if len(parts) > 1 else ""
        instructions.append((instr, arg))
    return instructions


class TestNfpmPackagesContract(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.packages_path = PACKAGING_DIR / "nfpm" / "packages.json"
        cls.data = json.loads(cls.packages_path.read_text(encoding="utf-8"))

    def test_packages_json_structure(self) -> None:
        self.assertIsInstance(self.data, dict)
        nfpms = self.data.get("nfpms")
        self.assertIsInstance(nfpms, list)
        self.assertGreater(len(nfpms), 0, "packages.json must declare at least one nfpm entry")
        for pkg in nfpms:
            with self.subTest(nfpm_id=pkg.get("id")):
                self.assertTrue(pkg.get("id"), "nfpm entry missing id")
                self.assertEqual(pkg.get("package_name"), "olivares")
                self.assertEqual(pkg.get("license"), "AGPL-3.0-only")
                self.assertEqual(pkg.get("vendor"), "Olivares AI")
                self.assertIsInstance(pkg.get("formats"), list)
                self.assertGreater(len(pkg["formats"]), 0)
                self.assertIsInstance(pkg.get("contents"), list)
                self.assertGreater(len(pkg["contents"]), 0)

    def test_declared_local_source_paths_exist(self) -> None:
        missing: list[str] = []
        for pkg in self.data["nfpms"]:
            pkg_id = pkg.get("id", "<unknown>")
            for entry in pkg.get("contents", []):
                src = entry.get("src")
                if not src:
                    continue
                if any(src.startswith(prefix) for prefix in BUILD_ARTIFACT_PREFIXES):
                    continue
                if not (REPO_ROOT / src).exists():
                    missing.append(f"{pkg_id} content src={src!r}")

            script_blocks: list[tuple[str, dict]] = []
            if isinstance(pkg.get("scripts"), dict):
                script_blocks.append(("scripts", pkg["scripts"]))
            for fmt_key in ("deb", "rpm", "apk", "archlinux"):
                fmt_cfg = pkg.get(fmt_key)
                if isinstance(fmt_cfg, dict) and isinstance(fmt_cfg.get("scripts"), dict):
                    script_blocks.append((f"{fmt_key}.scripts", fmt_cfg["scripts"]))
            overrides = pkg.get("overrides")
            if isinstance(overrides, dict):
                for ov_fmt, ov_cfg in overrides.items():
                    if isinstance(ov_cfg, dict) and isinstance(ov_cfg.get("scripts"), dict):
                        script_blocks.append((f"overrides.{ov_fmt}.scripts", ov_cfg["scripts"]))

            for block_name, scripts in script_blocks:
                for hook, rel_path in scripts.items():
                    if not (REPO_ROOT / rel_path).is_file():
                        missing.append(f"{pkg_id} {block_name}.{hook}={rel_path!r}")

        self.assertEqual(missing, [], f"Missing nfpm source/script paths: {missing}")

    def test_file_info_modes_are_valid_permissions(self) -> None:
        invalid: list[str] = []
        for pkg in self.data["nfpms"]:
            pkg_id = pkg.get("id", "<unknown>")
            for entry in pkg.get("contents", []):
                file_info = entry.get("file_info")
                if not isinstance(file_info, dict) or "mode" not in file_info:
                    continue
                mode = file_info["mode"]
                dst = entry.get("dst", "<unknown>")
                if isinstance(mode, bool):
                    invalid.append(f"{pkg_id} {dst}: bool mode {mode!r}")
                    continue
                if isinstance(mode, int):
                    parsed_mode = mode
                elif isinstance(mode, str) and OCTAL_MODE_RE.match(mode):
                    parsed_mode = int(mode, 8)
                else:
                    invalid.append(f"{pkg_id} {dst}: invalid mode {mode!r}")
                    continue
                if not (0 <= parsed_mode <= 0o7777):
                    invalid.append(f"{pkg_id} {dst}: mode out of range {oct(parsed_mode)}")
                elif parsed_mode & 0o002:
                    invalid.append(f"{pkg_id} {dst}: world-writable mode {oct(parsed_mode)}")

        self.assertEqual(invalid, [], f"Invalid nfpm file_info modes: {invalid}")

    def test_no_duplicate_destination_paths_per_format(self) -> None:
        duplicates: list[str] = []
        for pkg in self.data["nfpms"]:
            pkg_id = pkg.get("id", "<unknown>")
            formats = pkg.get("formats", [])
            for fmt in formats:
                seen: set[str] = set()
                for entry in pkg.get("contents", []):
                    packager = entry.get("packager")
                    if packager is not None and packager != fmt:
                        continue
                    dst = entry.get("dst")
                    self.assertTrue(dst, f"{pkg_id} ({fmt}): content entry missing dst")
                    norm_dst = posixpath.normpath(dst)
                    if norm_dst in seen:
                        duplicates.append(f"{pkg_id} ({fmt}): duplicate dst {norm_dst!r}")
                    seen.add(norm_dst)

        self.assertEqual(duplicates, [], f"Duplicate nfpm destinations found: {duplicates}")


class TestSystemdUnitsContract(unittest.TestCase):
    def test_all_service_units_have_required_sections(self) -> None:
        service_files = sorted((PACKAGING_DIR / "systemd").glob("*.service"))
        self.assertGreater(len(service_files), 0, "Expected at least one systemd .service unit")
        for unit_path in service_files:
            with self.subTest(unit=unit_path.name):
                parsed = _parse_systemd_unit(unit_path)
                self.assertIn("Unit", parsed)
                self.assertIn("Service", parsed)
                self.assertTrue(parsed["Unit"].get("Description"), "Missing Unit.Description")
                self.assertTrue(parsed["Service"].get("ExecStart"), "Missing Service.ExecStart")
                self.assertTrue(parsed["Service"].get("KillMode"), "Missing Service.KillMode")

    def test_olivares_service_hardening_directives(self) -> None:
        unit_path = PACKAGING_DIR / "systemd" / "olivares.service"
        parsed = _parse_systemd_unit(unit_path)
        svc = parsed["Service"]

        expected_directives = {
            "User": "olivares",
            "Group": "olivares",
            "NoNewPrivileges": "true",
            "ProtectSystem": "full",
            "PrivateTmp": "false",
            "PrivateDevices": "true",
            "ProtectClock": "true",
            "ProtectKernelModules": "true",
            "ProtectControlGroups": "true",
            "RestrictSUIDSGID": "true",
            "RestrictRealtime": "true",
            "LockPersonality": "true",
            "SystemCallArchitectures": "native",
            "CapabilityBoundingSet": "CAP_NET_BIND_SERVICE",
            "UMask": "0027",
            "KillMode": "mixed",
            "TimeoutStopSec": "90s",
        }
        for key, want in expected_directives.items():
            with self.subTest(directive=key):
                self.assertIn(key, svc, f"olivares.service missing {key}=")
                self.assertEqual(svc[key][-1], want, f"olivares.service {key}={svc[key][-1]!r}, want {want!r}")

    def test_edition_switch_service_contract(self) -> None:
        unit_path = PACKAGING_DIR / "systemd" / "olivares-edition-switch.service"
        parsed = _parse_systemd_unit(unit_path)
        svc = parsed["Service"]
        self.assertEqual(svc.get("Type", [None])[-1], "oneshot")
        self.assertEqual(svc.get("KillMode", [None])[-1], "mixed")
        self.assertTrue(svc.get("TimeoutStartSec"), "Missing TimeoutStartSec")
        self.assertTrue(svc.get("TimeoutStopSec"), "Missing TimeoutStopSec")
        self.assertEqual(
            svc.get("ExecStart", [None])[-1],
            "/usr/libexec/olivares/olivares-edition-switch",
        )
        # A start refused by a rate limit fails olivares-edition-switch.path (unit-start-limit-hit),
        # which then stops watching: the oneshot has no start limit and never restarts itself.
        unit = parsed["Unit"]
        self.assertEqual(unit.get("StartLimitIntervalSec", [None])[-1], "0")
        self.assertNotIn("StartLimitBurst", unit)
        self.assertNotIn("Restart", svc)

    def test_edition_switch_path_contract(self) -> None:
        parsed = _parse_systemd_unit(PACKAGING_DIR / "systemd" / "olivares-edition-switch.path")
        path = parsed["Path"]
        self.assertEqual(
            path.get("PathChanged"),
            ["/var/lib/olivares/public/license.changed"],
        )
        self.assertEqual(path.get("Unit", [None])[-1], "olivares-edition-switch.service")
        # The watched folder can be on network storage: only this unit waits for it, never basic.target
        # and with it the machine's SSH server.
        unit = parsed["Unit"]
        self.assertEqual(unit.get("DefaultDependencies", [None])[-1], "no")
        self.assertEqual(unit.get("Before"), ["shutdown.target"])
        self.assertEqual(unit.get("Conflicts"), ["shutdown.target"])
        self.assertEqual(unit.get("After"), ["sysinit.target"])
        self.assertEqual(parsed["Install"].get("WantedBy"), ["multi-user.target"])
        # systemd's own flood guard stays: no trigger limit is turned off.
        self.assertNotEqual(path.get("TriggerLimitIntervalSec", [None])[-1], "0")
        self.assertNotEqual(path.get("TriggerLimitBurst", [None])[-1], "0")

    def test_edition_switch_path_repair_in_scriptlets(self) -> None:
        reset = "systemctl reset-failed olivares-edition-switch.service olivares-edition-switch.path"
        preinstall = (PACKAGING_DIR / "nfpm" / "preinstall.sh").read_text(encoding="utf-8")
        preremove = (PACKAGING_DIR / "nfpm" / "preremove.sh").read_text(encoding="utf-8")
        postremove = (PACKAGING_DIR / "nfpm" / "postremove.sh").read_text(encoding="utf-8")
        postinstall = (PACKAGING_DIR / "nfpm" / "postinstall.sh").read_text(encoding="utf-8")
        posttrans = (PACKAGING_DIR / "nfpm" / "rpm-posttrans.sh").read_text(encoding="utf-8")

        # DEB install marker is bound to boot, package, version, and old version, and removed on
        # abort-install / abort-upgrade / remove / purge / disappear.
        self.assertIn("schema=olivares.pkg-deb-install/v1", preinstall)
        for field in ("package=", "version=", "old="):
            self.assertIn(field, preinstall)
            self.assertIn(f"s/^{field}//p", postinstall)
        self.assertIn("abort-install", postremove)
        self.assertIn("rm -f /run/olivares.pkg-deb-install", postremove)

        # Operator choice for both olivares.service and olivares-edition-switch.path is recorded
        # before swap (preinstall.sh for dnf swap, preremove.sh for apt/dpkg and zypper swap) and
        # restored in postinstall.sh / rpm-posttrans.sh without re-enabling disabled units.
        self.assertIn("schema=olivares.pkg-replaced-path/v1", preinstall)
        self.assertIn("schema=olivares.pkg-swap-state/v1", preremove)
        self.assertIn("olv_record_ok swap-state", postinstall)
        self.assertIn("olv_record_ok replaced-path", posttrans)
        self.assertIn(reset, postinstall)
        self.assertIn("edition-switch-path-configured", posttrans)
        self.assertIn(reset, posttrans)
        self.assertIn("systemctl restart olivares-edition-switch.path", posttrans)


class TestPackagingShellScriptsSyntax(unittest.TestCase):
    def test_all_packaging_shell_scripts_pass_bash_n(self) -> None:
        scripts = sorted(PACKAGING_DIR.rglob("*.sh"))
        self.assertGreater(len(scripts), 0, "Expected at least one .sh script under packaging/")
        for script in scripts:
            rel = script.relative_to(REPO_ROOT)
            with self.subTest(script=str(rel)):
                proc = subprocess.run(
                    ["bash", "-n", str(script)],
                    capture_output=True,
                    text=True,
                    check=False,
                )
                self.assertEqual(
                    proc.returncode,
                    0,
                    f"bash -n failed for {rel}:\n{proc.stderr}",
                )


class TestContainerReleaseDockerfileContract(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.dockerfile = PACKAGING_DIR / "container" / "Dockerfile.release"
        cls.instructions = _parse_dockerfile_instructions(cls.dockerfile)

    def test_non_root_user(self) -> None:
        users = [arg for instr, arg in self.instructions if instr == "USER"]
        self.assertGreater(len(users), 0, "Dockerfile.release must declare a USER instruction")
        final_user = users[-1]
        user_part = final_user.split(":", 1)[0].strip().lower()
        self.assertNotIn(user_part, {"", "root", "0"}, f"Final USER must be non-root, got {final_user!r}")

    def test_healthcheck_and_volume_present(self) -> None:
        healthchecks = [arg for instr, arg in self.instructions if instr == "HEALTHCHECK"]
        self.assertGreater(len(healthchecks), 0, "Dockerfile.release must declare a HEALTHCHECK")
        self.assertTrue(
            any("readyz" in hc for hc in healthchecks),
            f"HEALTHCHECK should probe readyz, got {healthchecks!r}",
        )

        volumes = [arg for instr, arg in self.instructions if instr == "VOLUME"]
        self.assertGreater(len(volumes), 0, "Dockerfile.release must declare a VOLUME")
        self.assertTrue(
            any("/var/lib/olivares" in vol for vol in volumes),
            f"VOLUME should declare /var/lib/olivares, got {volumes!r}",
        )

    def test_entrypoint_cmd_expose_and_licenses(self) -> None:
        by_instr: dict[str, list[str]] = {}
        for instr, arg in self.instructions:
            by_instr.setdefault(instr, []).append(arg)

        self.assertIn("ENTRYPOINT", by_instr)
        self.assertIn("CMD", by_instr)
        expose_tokens = " ".join(by_instr.get("EXPOSE", [])).split()
        self.assertIn("8443", expose_tokens)
        self.assertIn("8444", expose_tokens)

        labels = " ".join(by_instr.get("LABEL", []))
        self.assertIn('org.opencontainers.image.licenses="AGPL-3.0-only"', labels)

        copies = "\n".join(by_instr.get("COPY", []))
        for required_doc in ("LICENSE", "NOTICE", "DISCLAIMER.md"):
            self.assertIn(required_doc, copies, f"Dockerfile.release must COPY {required_doc}")


    def test_artifact_hub_labels_for_the_community_image(self) -> None:
        labels = " ".join(arg for instr, arg in self.instructions if instr == "LABEL")
        for expected in (
            'io.artifacthub.package.license="AGPL-3.0-only"',
            'io.artifacthub.package.category="ai-machine-learning"',
            'io.artifacthub.package.keywords="claude-code,codex,opencode,coding-agents,self-hosted"',
        ):
            self.assertIn(expected, labels)

        # The two version-bound labels come from GoReleaser, once per architecture.
        goreleaser = (REPO_ROOT / ".goreleaser.yaml").read_text(encoding="utf-8")
        for key, path in (("readme-url", "README.md"), ("logo-url", ".github/assets/olivares-icon-badge.svg")):
            self.assertEqual(goreleaser.count(f"--label=io.artifacthub.package.{key}="), 2, key)
            self.assertEqual(goreleaser.count(f"/{{{{ .Tag }}}}/{path}"), 2, key)


    def test_artifact_hub_labels_reach_the_index_and_never_shadow_the_images(self) -> None:
        # Artifact Hub reads an image index from the index annotations ALONE once the index carries any key it
        # looks for, and ignores the labels of the images inside. scripts/describe-image-index.sh rewrites the
        # release index, so it has to write the whole set; otherwise the index shadows the child labels.
        def labels_of(path: pathlib.Path) -> dict[str, str]:
            out: dict[str, str] = {}
            for instr, arg in _parse_dockerfile_instructions(path):
                if instr != "LABEL":
                    continue
                for key, value in re.findall(r'([A-Za-z0-9_.\-]+)="([^"]*)"', arg):
                    out[key] = value
            return out

        release = labels_of(self.dockerfile)
        root = labels_of(REPO_ROOT / "Dockerfile")
        static_keys = (
            "io.artifacthub.package.license",
            "io.artifacthub.package.category",
            "io.artifacthub.package.keywords",
        )
        for key in static_keys:
            self.assertIn(key, release, key)
            self.assertEqual(root.get(key), release[key], f"root Dockerfile and Dockerfile.release disagree on {key}")

        script = (REPO_ROOT / "scripts" / "describe-image-index.sh").read_text(encoding="utf-8")
        index_keys = (
            "org.opencontainers.image.created",
            "org.opencontainers.image.title",
            "org.opencontainers.image.description",
            "org.opencontainers.image.version",
            "org.opencontainers.image.vendor",
            "org.opencontainers.image.source",
            "org.opencontainers.image.licenses",
            "io.artifacthub.package.readme-url",
            "io.artifacthub.package.logo-url",
            "io.artifacthub.package.license",
            "io.artifacthub.package.category",
            "io.artifacthub.package.keywords",
        )
        for key in index_keys:
            self.assertRegex(script, rf"(?m)^ann {re.escape(key)} ", f"the index does not carry {key}")
        # Every key the index copies from the images must exist in Dockerfile.release, or the script refuses to run.
        for key in ("org.opencontainers.image.title", "org.opencontainers.image.vendor", "org.opencontainers.image.licenses", *static_keys):
            self.assertIn(key, release, key)
        # The two version-bound URLs are the same in the index and in the images' GoReleaser labels.
        goreleaser = (REPO_ROOT / ".goreleaser.yaml").read_text(encoding="utf-8")
        self.assertIn('${raw}/README.md', script)
        self.assertIn('${raw}/.github/assets/olivares-icon-badge.svg', script)
        self.assertIn("/{{ .Tag }}/README.md", goreleaser)
        self.assertIn("/{{ .Tag }}/.github/assets/olivares-icon-badge.svg", goreleaser)


class TestWindowsPackagingContract(unittest.TestCase):
    def test_windows_packaging_required_assets_exist(self) -> None:
        windows_dir = PACKAGING_DIR / "windows"
        required_files = [
            "installer.nsi",
            "launcher.nsi",
            "strings.nsh",
            "setup.ps1",
            "wsl.conf",
            "build-installer.sh",
            "compile.sh",
            "make-rootfs.sh",
        ]
        for name in required_files:
            with self.subTest(file=name):
                self.assertTrue((windows_dir / name).is_file(), f"Missing packaging/windows/{name}")
        icons = sorted((windows_dir / "icons").glob("icon-*.png"))
        self.assertGreater(len(icons), 0, "Expected icon-*.png assets under packaging/windows/icons/")


if __name__ == "__main__":
    unittest.main()
