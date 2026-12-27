#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Check that a failed key import or check preserves the diagnostic evidence of GnuPG and rpmkeys, and that a package
which arrives signed is kept when the repository key signed it and refused when it did not."""

import contextlib
import importlib.util
import inspect
import io
import json
import os
import shutil
import sys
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


OURS, OTHER = "A" * 40, "B" * 40
# The rpm tools over a stand-in package whose one signature tag (268, RSAHEADER) holds "KEY DIGEST". rpmsign answers as
# rpm 6.0.2 does for a v4 package (sign/rpmgensig.cc, putSignature): the same key and digest are skipped, any other
# signature is an error. rpmkeys knows only the key its database imported.
TOOLS = r"""
import json, os, sys
from pathlib import Path

tool, args = Path(sys.argv[0]).name, sys.argv[1:]
with open(os.environ["STUB_CALLS"], "a", encoding="utf-8") as calls:
    calls.write(json.dumps([tool, *args]) + "\n")


def signature(path):
    data = Path(path).read_bytes()
    count, size = int.from_bytes(data[104:108], "big"), int.from_bytes(data[108:112], "big")
    return data[128 : 128 + size].decode().split() if count else None


if tool == "gpg" and "--export" in args:
    print("-----BEGIN PGP PUBLIC KEY BLOCK-----\n%s\n-----END PGP PUBLIC KEY BLOCK-----" % args[-1])
elif tool == "rpm" and "--querytags" in args:
    print("RSAHEADER\nOPENPGP")
elif tool == "rpm":
    print("RSA/%s, stub\n(none)" % signature(args[-1])[1] if signature(args[-1]) else "(none)\n(none)")
elif tool == "rpmkeys" and "--import" in args:
    (Path(args[1]) / "key").write_text(Path(args[-1]).read_text().splitlines()[1])
elif tool == "rpmkeys":
    known, found = (Path(args[1]) / "key").read_text(), signature(args[-1])
    intact = Path(args[-1]).read_bytes().endswith(b"payload\n")
    print(args[-1] + ":")
    if os.environ.get("STUB_RPMKEYS") == "silent":  # digests alone, and success: rpm did not look at the signature
        print("    Header SHA256 digest: OK")
        raise SystemExit(0)
    if found and found[0] == known:
        print("    Header OpenPGP V4 RSA/%s signature, key fingerprint: %s: OK" % (found[1], known.lower()))
    elif found:
        print("    Header OpenPGP V4 RSA/%s signature, key ID %s: NOKEY" % (found[1], found[0][-16:].lower()))
    print("    Header SHA256 digest: OK\n    Payload SHA256 digest: %s" % ("OK" if intact else "BAD"))
    if os.environ.get("STUB_RPMKEYS") == "fails":  # a failed check that prints nothing wrong
        raise SystemExit(1)
    raise SystemExit(0 if intact and (not found or found[0] == known) else 1)
elif tool == "rpmsign":
    path, mine = Path(args[-1]), [args[args.index("--key-id") + 1], "SHA512"]
    if signature(path) == mine:
        print("warning: %s already contains an identical signature, skipping" % path, file=sys.stderr)
    elif signature(path):
        print("error: %s already contains a legacy signature" % path, file=sys.stderr)
        raise SystemExit(1)
    else:
        path.write_bytes(package(path.read_bytes(), " ".join(mine)))
"""


def package(raw, signature=""):
    """RAW (or a new stand-in) with SIGNATURE as its one signature tag, padded as the format asks; "" leaves it unsigned."""
    lead, body = b"\xed\xab\xee\xdb\x03\x00" + bytes(90), raw[112:] if raw else b"stand-in header and payload\n"
    store = signature.encode()
    entry = b"".join(n.to_bytes(4, "big") for n in (268, 7, 0, len(store))) if store else b""
    header = b"\x8e\xad\xe8\x01" + bytes(4) + (len(entry) // 16).to_bytes(4, "big") + len(store).to_bytes(4, "big")
    data = lead + header + entry + store
    return data + bytes(-len(data) % 8) + body


class AlreadySigned(unittest.TestCase):
    """The Server's packages reach the publication signed by its release with the repository key."""

    def sign(self, *packages):
        """Sign the stand-in PACKAGES in one run. Returns (exit code, output, their bytes after it, the rpmsign calls)."""
        with tempfile.TemporaryDirectory(prefix="signed-") as temporary:
            root = Path(temporary)
            stubs = root / "bin"
            stubs.mkdir()
            source = inspect.getsource(package) + TOOLS
            for tool in ("gpg", "rpm", "rpmkeys", "rpmsign"):
                (stubs / tool).write_text(f"#!{sys.executable}\n{source}")
                (stubs / tool).chmod(0o755)
            descriptor, secret = root / "descriptor.json", root / "secret.asc"
            descriptor.write_text(json.dumps({
                "schema": signer.KEY_SCHEMA, "purpose": signer.KEY_PURPOSE, "environment": "test",
                "openpgp_fingerprint": OURS, "apk_public_key_name": "stub.rsa.pub", "apk_public_key_sha256": "0" * 64}))
            secret.write_text("stub secret\n")
            secret.chmod(0o600)
            paths = [root / f"olivares-appliance-{number}.rpm" for number in range(len(packages))]
            for path, data in zip(paths, packages):
                path.write_bytes(data)
            environment = {
                "PATH": str(stubs), "TMPDIR": temporary, "STUB_CALLS": str(root / "calls"),
                "OLIVARES_PACKAGE_REPO_TEST_ONLY": "1", "OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE": str(descriptor),
                "OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE": str(secret)}
            output, code = io.StringIO(), 0
            with patch.dict(os.environ, environment), contextlib.redirect_stdout(output), contextlib.redirect_stderr(output):
                os.environ.pop("OLIVARES_PACKAGE_REPO_OPENPGP_PASSPHRASE_FILE", None)
                try:
                    code = signer.main([word for path in paths for word in ("--rpm", str(path))])
                except SystemExit as stopped:
                    code = stopped.code
            calls = [json.loads(line) for line in (root / "calls").read_text().splitlines()]
            return code, output.getvalue(), [path.read_bytes() for path in paths], [c for c in calls if c[0] == "rpmsign"]

    def test_an_unsigned_package_is_signed(self):
        code, output, (after,), calls = self.sign(package(b""))
        self.assertEqual((code, len(calls)), (0, 1), output)
        self.assertEqual(after, package(b"", f"{OURS} SHA512"))
        self.assertIn("signed 1 rpm signature header(s), kept 0", output)

    def test_the_same_signature_is_kept_byte_for_byte(self):
        arrived = package(b"", f"{OURS} SHA512")
        code, output, (after,), calls = self.sign(arrived)
        self.assertEqual((code, calls), (0, []), output)
        self.assertEqual(after, arrived)
        self.assertIn("olivares-appliance-0.rpm is already signed with the repository key; kept as it is", output)

    def test_a_legacy_signature_of_the_repository_key_is_kept_byte_for_byte(self):
        # Another digest than the one gpg would choose here: rpmsign --addsign fails on it.
        arrived = package(b"", f"{OURS} SHA256")
        code, output, (after,), calls = self.sign(arrived)
        self.assertEqual((code, calls), (0, []), output)
        self.assertEqual(after, arrived)

    def test_another_keys_signature_is_refused_and_not_signed_over(self):
        arrived = package(b"", f"{OTHER} SHA512")
        code, output, (after,), calls = self.sign(arrived)
        self.assertEqual((code, calls), (1, []), output)
        self.assertEqual(after, arrived)
        self.assertIn("arrived with a signature that does not verify with the repository key", output)
        self.assertIn("NOKEY", output)

    def test_a_damaged_package_of_the_repository_key_is_refused(self):
        code, output, _, calls = self.sign(package(b"", f"{OURS} SHA512") + b"x")
        self.assertEqual((code, calls), (1, []), output)
        self.assertIn("Payload SHA256 digest: BAD", output)

    def test_rpmkeys_must_both_succeed_and_name_the_signature(self):
        for answer in ("silent", "fails"):
            with self.subTest(answer), patch.dict(os.environ, {"STUB_RPMKEYS": answer}):
                code, output, _, calls = self.sign(package(b"", f"{OURS} SHA512"))
                self.assertEqual((code, calls), (1, []), output)

    def test_one_run_keeps_the_signed_and_signs_the_unsigned(self):
        arrived = package(b"", f"{OURS} SHA256")
        code, output, after, calls = self.sign(arrived, package(b""))
        self.assertEqual((code, len(calls)), (0, 1), output)
        self.assertEqual(after, [arrived, package(b"", f"{OURS} SHA512")])
        self.assertIn("signed 1 rpm signature header(s), kept 1 already signed", output)

    def test_only_a_header_signature_line_is_a_verified_header_signature(self):
        for text in ("a.rpm:\n    Header V4 RSA/SHA512 Signature, key ID 550a6ef8: OK\n    Header SHA256 digest: OK\n",
                     "a.rpm:\n    Header OpenPGP V4 RSA/SHA512 signature, key fingerprint: aa: OK\n",
                     "a.rpm:\n    Header V4 EdDSA/SHA256 Signature, key ID 550a6ef8: OK\n",
                     "a.rpm:\n    Header V4 RSA/SHA384 Signature, key ID 550a6ef8: OK\n"):
            self.assertTrue(signer.header_signature_verifies(text), text)
        for text in ("header signature, key a.rpm:\n    Header SHA256 digest: OK\n",
                     "a.rpm:\n    V4 RSA/SHA512 Signature, key ID 550a6ef8: OK\n",
                     "a.rpm:\n    Header V4 RSA/SHA512 Signature, key ID 550a6ef8: OK\n    MD5 digest: NOT OK\n",
                     "a.rpm:\n    Header V4 RSA/SHA512 Signature, key ID 550a6ef8: NOKEY\n    Header SHA256 digest: OK\n",
                     "a.rpm:\n    Header V4 RSA/SHA1 Signature, key ID 550a6ef8: OK\n    Header SHA256 digest: OK\n",
                     "a.rpm:\n    Header V4 DSA/SHA224 Signature, key ID 550a6ef8: OK\n"):
            self.assertFalse(signer.header_signature_verifies(text), text)

    def test_an_untrusted_key_is_a_refusal_beside_a_good_signature(self):
        good = "a.rpm:\n    Header V4 RSA/SHA512 Signature, key ID 550a6ef8: OK\n"
        self.assertTrue(signer.signature_verifies(good))
        for check in (signer.signature_verifies, signer.header_signature_verifies):
            self.assertFalse(check(good + "    V4 RSA/SHA512 Signature, key ID 550a6ef8: NOTTRUSTED\n"))


if __name__ == "__main__":
    unittest.main()
