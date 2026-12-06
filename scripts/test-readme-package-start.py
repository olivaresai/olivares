#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""The install pages say what each Linux package does with the service, as the package scripts do it.

A new .deb or .rpm install on a running systemd host enables and starts the service
(packaging/nfpm/postinstall.sh, «Olivares AI installed and started.»); the Arch Linux package never
enables or starts it (packaging/nfpm/archlinux-postinstall.sh, «The package does not enable or
start the service.»). A reader who follows the rpm route and reads «you start it», or nothing, is
told something the package contradicts.

The READMEs' install blocks are generated from the install record (docs/install-record, one piece
per method and page; scripts/supported-systems.py), so each package paragraph is held to its script
in the record's English piece, and the generated README must show the record's rpm and deb
paragraphs. No README and no piece of the record says «you start it».

Usage: python3 -I scripts/test-readme-package-start.py   (exit 0 green, 1 a page contradicts a script)
"""
# export-closure: absent-by-design scripts/supported-systems.py — cited in the docstring as the README generator, never read or run here
import re
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
RECORD = ROOT / "docs/install-record"


def paragraph(path):
    """The body of the first bold-headed paragraph of a record piece: `**<heading>.** <body>`."""
    text = path.read_text(encoding="utf-8")
    match = re.search(r"(?m)^\*\*[^*\n]+\*\*(.*)$", text)
    if not match:
        raise AssertionError(f"{path.relative_to(ROOT)} has no **heading** paragraph")
    return match.group(1).strip()


class ReadmePackageStart(unittest.TestCase):
    readme = (ROOT / "README.md").read_text(encoding="utf-8")

    def test_the_scripts_still_do_what_this_test_holds(self):
        native = (ROOT / "packaging/nfpm/postinstall.sh").read_text(encoding="utf-8")
        self.assertIn("if systemctl enable --now olivares; then", native)
        self.assertIn("Olivares AI installed and started.", native)
        arch = (ROOT / "packaging/nfpm/archlinux-postinstall.sh").read_text(encoding="utf-8")
        self.assertIn("The package does not enable or start the service.", arch)
        self.assertNotRegex(arch, r"(?m)^\s*systemctl (enable|start) ", "the Arch script itself enables or starts nothing")

    def test_the_deb_and_rpm_paragraphs_say_the_package_starts_the_service(self):
        for piece in ("020-deb.md", "010-rpm.md"):
            with self.subTest(piece):
                text = paragraph(RECORD / "readme/en" / piece)
                self.assertRegex(text, r"on a running systemd host it starts (it|the service)")
                self.assertNotIn("you start it", text)
                self.assertIn(text, self.readme, "README.md shows the record's paragraph (supported-systems.py table --write)")

    def test_the_arch_paragraph_says_the_package_never_starts_it(self):
        self.assertIn("never starts it", paragraph(RECORD / "readme/en/035-arch.md"))
        install = (RECORD / "install/032-arch.md").read_text(encoding="utf-8")
        self.assertIn("it never enables or starts it", install)

    def test_no_page_says_you_start_it_beside_a_package_that_starts_it(self):
        pages = sorted(ROOT.glob("README*.md")) + sorted((ROOT / "docs/i18n").glob("README.*.md")) + [ROOT / "INSTALL.md"]
        pages += sorted(p for p in RECORD.glob("*/*/*.md")) + sorted(RECORD.glob("install/*.md"))
        for path in pages:
            with self.subTest(str(path.relative_to(ROOT))):
                self.assertNotIn("you start it", path.read_text(encoding="utf-8"))


if __name__ == "__main__":
    sys.exit(0 if unittest.main(exit=False).result.wasSuccessful() else 1)
