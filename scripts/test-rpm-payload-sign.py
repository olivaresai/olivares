#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Check that a failed key import or check preserves the diagnostic evidence of GnuPG and rpmkeys."""

import contextlib
import importlib.util
import io
import os
import shutil
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("rpm_payload_sign", Path(__file__).with_name("rpm-payload-sign.py"))
signer = importlib.util.module_from_spec(spec)
spec.loader.exec_module(signer)


class ImportDiagnostics(unittest.TestCase):
    def test_failed_import_reports_gpg_diagnostics(self):
        gpg = shutil.which("gpg")
        self.assertIsNotNone(gpg, "gpg is required")
        self.assertIsNotNone(shutil.which("gpgconf"), "gpgconf is required")
        with tempfile.TemporaryDirectory(prefix="rpm-import-") as temporary:
            secret = Path(temporary) / "invalid.asc"
            secret.write_text("invalid OpenPGP input\n", encoding="utf-8")
            with signer.gnupg_home() as home:
                output = io.StringIO()
                with contextlib.redirect_stderr(output), self.assertRaises(SystemExit) as failure:
                    signer.import_secret(gpg, home, secret)
                self.assertEqual(failure.exception.code, 2)
                diagnostic = output.getvalue()
                self.assertIn("no valid OpenPGP data found", diagnostic)
                self.assertIn(f"{gpg} --homedir {home} --batch --import {secret}", diagnostic)
                self.assertIn("exit code: 2", diagnostic)
                self.assertIn("--list-dirs", diagnostic)
                self.assertIn(f"homedir:{home}", diagnostic)
                self.assertNotIn(secret.read_text(), diagnostic)


class RpmkeysDiagnostics(unittest.TestCase):
    """A failed or refusing rpmkeys step names its cause: the command, its exit code and what rpmkeys printed. A Server
    image build stopped on «rpmkeys --import failed» with nothing more to read."""

    def verify(self, rpmkeys):
        """verify_with on one rpm, with RPMKEYS (a sh script; $3 is the operation) as the only rpmkeys on PATH."""
        with tempfile.TemporaryDirectory(prefix="rpmkeys-") as temporary:
            stubs = Path(temporary) / "bin"
            stubs.mkdir()
            (stubs / "rpmkeys").write_text("#!/bin/sh\n" + rpmkeys)
            (stubs / "rpmkeys").chmod(0o755)
            key = Path(temporary) / "pinned.asc"
            key.write_text("-----BEGIN PGP PUBLIC KEY BLOCK-----\n-----END PGP PUBLIC KEY BLOCK-----\n")
            rpm = Path(temporary) / "dracut-kiwi-oem-dump-11.0.4-1.noarch.rpm"
            rpm.write_bytes(b"not an rpm")
            output = io.StringIO()
            with patch.dict(os.environ, {"PATH": str(stubs), "TMPDIR": temporary}), contextlib.redirect_stderr(output), \
                    self.assertRaises(SystemExit) as failure:
                signer.verify_with(key, [str(rpm)])
            return failure.exception.code, output.getvalue()

    def test_a_failed_import_reports_rpmkeys_exit_code_and_output(self):
        code, diagnostic = self.verify('case "$3" in --import) echo "error: pinned.asc: import read failed(-1)." >&2; exit 1;; '
                                       "esac\nexit 0\n")
        self.assertEqual(code, 2)
        self.assertIn("rpmkeys --import of the pinned key failed", diagnostic)
        self.assertIn("--import", diagnostic)
        self.assertIn("exit code: 1", diagnostic)
        self.assertIn("import read failed(-1)", diagnostic)

    def test_a_refused_check_reports_what_rpmkeys_said(self):
        code, diagnostic = self.verify('case "$3" in -Kv) printf "%s\\n" "dracut-kiwi-oem-dump-11.0.4-1.noarch.rpm:" '
                                       '"    Header V4 EdDSA/SHA512 Signature, key ID be434847: NOKEY"; exit 1;; esac\nexit 0\n')
        self.assertEqual(code, 1)
        self.assertIn("NOKEY", diagnostic)
        self.assertIn("exit code: 1", diagnostic)

    def test_failed_import_in_verify_and_sign_logs_public_packets_without_secret_key(self):
        gpg = shutil.which("gpg")
        self.assertIsNotNone(gpg, "gpg is required")
        with tempfile.TemporaryDirectory(prefix="rpmkeys-pkt-") as temporary:
            root = Path(temporary)
            gpghome = root / "gpghome"
            gpghome.mkdir(mode=0o700)
            subprocess = signer.subprocess
            subprocess.run(
                [gpg, "--homedir", str(gpghome), "--batch", "--no-tty", "--passphrase", "",
                 "--quick-generate-key", "Test Signer <signer@invalid.olivares.ai>", "ed25519", "sign", "1d"],
                check=True, capture_output=True,
            )
            listed = subprocess.run([gpg, "--homedir", str(gpghome), "--with-colons", "--list-secret-keys"],
                                    check=True, capture_output=True, text=True).stdout
            fingerprint = next(line.split(":")[9] for line in listed.splitlines() if line.startswith("fpr:"))
            secret_bytes = subprocess.run([gpg, "--homedir", str(gpghome), "--armor", "--export-secret-keys", fingerprint],
                                          check=True, capture_output=True).stdout
            public_bytes = subprocess.run([gpg, "--homedir", str(gpghome), "--armor", "--export", fingerprint],
                                          check=True, capture_output=True).stdout
            subprocess.run(["gpgconf", "--homedir", str(gpghome), "--kill", "all"], capture_output=True)
            public_file = root / "public.asc"
            public_file.write_bytes(public_bytes)
            stubs = root / "bin"
            stubs.mkdir()
            (stubs / "gpg").symlink_to(gpg)
            (stubs / "rpmkeys").write_text(
                '#!/bin/sh\ncase "$3" in --import) echo "error: Policy rejects key: No binding signature" >&2; exit 1;; esac\nexit 0\n'
            )
            (stubs / "rpmkeys").chmod(0o755)
            rpm = root / "dracut-kiwi-oem-dump-11.0.4-1.noarch.rpm"
            rpm.write_bytes(signer.RPM_LEAD_MAGIC + b"\x00" * (signer.RPM_LEAD_SIZE - 4)
                            + signer.RPM_HEADER_MAGIC + b"\x00" * 12 + b"payload")
            output = io.StringIO()
            with patch.dict(os.environ, {"PATH": str(stubs), "TMPDIR": temporary}), contextlib.redirect_stderr(output), \
                    self.assertRaises(SystemExit) as failure:
                signer.verify_with(public_file, [str(rpm)])
            self.assertEqual(failure.exception.code, 2)
            diagnostic = output.getvalue()
            self.assertIn("No binding signature", diagnostic)
            self.assertIn("--list-packets", diagnostic)
            self.assertIn(":public key packet:", diagnostic)
            self.assertNotIn("PRIVATE KEY BLOCK", diagnostic)
            self.assertNotIn(secret_bytes.decode("utf-8", "replace"), diagnostic)

    def test_rpmkeys_runs_with_c_locale(self):
        with tempfile.TemporaryDirectory(prefix="rpmkeys-locale-") as temporary:
            stubs = Path(temporary) / "bin"
            stubs.mkdir()
            (stubs / "rpmkeys").write_text(
                '#!/bin/sh\n'
                'if [ "${LC_ALL:-}" != "C" ]; then echo "firma incorrecta" >&2; exit 1; fi\n'
                'if [ "$3" = "-Kv" ]; then echo "pkg.rpm: Header V4 EdDSA/SHA512 Signature, key ID 1234: OK"; fi\n'
                'exit 0\n'
            )
            (stubs / "rpmkeys").chmod(0o755)
            key = Path(temporary) / "pinned.asc"
            key.write_text("-----BEGIN PGP PUBLIC KEY BLOCK-----\n-----END PGP PUBLIC KEY BLOCK-----\n")
            rpm = Path(temporary) / "pkg.rpm"
            rpm.write_bytes(b"stub")
            with patch.dict(os.environ, {"PATH": str(stubs), "TMPDIR": temporary, "LC_ALL": "es_ES.UTF-8"}):
                self.assertEqual(signer.verify_with(key, [str(rpm)]), 0)


if __name__ == "__main__":
    unittest.main()
