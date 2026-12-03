#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Tests of scripts/redact-first-use-artifacts.py: one test per form a credential header
(or cookie, or token field) can take in a trace, a HAR file, a log or a page snapshot.

    python3 scripts/test-redact-first-use-artifacts.py            # the script next to this file
    REDACTOR=/path/to/older.py python3 scripts/test-redact-first-use-artifacts.py

Every form is written WITHOUT any recognizable prefix in its value (no olst_, olvs_ or Bearer),
so a token rule cannot make a test pass for a header rule that is broken. Each test runs the
check on the untouched file (it must fail: exit 1), the redaction (exit 0), the check again
(exit 0), and then looks for the secret in the bytes, inside the zip where there is one.
The values are made up for these tests.
"""
import base64
import builtins
import contextlib
import importlib.util
import io
import json
import os
import urllib.parse
import subprocess
import sys
import tempfile
import unittest
import zipfile

HERE = os.path.dirname(os.path.abspath(__file__))
REDACTOR = os.environ.get("REDACTOR", os.path.join(HERE, "redact-first-use-artifacts.py"))

BASIC = "Basic c3ludGhldGljLXVzZXI6c3ludGhldGljLXBhc3M="
COOKIE = "synthetic-cookie-value-0123"
KEY = "synthetic-api-key-value-0123"
AUTHTOKEN = "synthetic-auth-token-value-0123"
BODYTOKEN = "synthetic-body-token-value-0123"


def run(*args):
    return subprocess.run([sys.executable, "-I", REDACTOR, *args], capture_output=True, text=True).returncode


def run_out(*args):
    done = subprocess.run([sys.executable, "-I", REDACTOR, *args], capture_output=True, text=True)
    return done.returncode, done.stdout + done.stderr


def all_bytes(root):
    """Every byte under root, the inside of zips included."""
    out = b""
    for base, _dirs, names in os.walk(root):
        for name in names:
            path = os.path.join(base, name)
            if name.endswith(".zip"):
                with zipfile.ZipFile(path) as z:
                    out += b"".join(z.read(n) for n in z.namelist())
            else:
                with open(path, "rb") as f:
                    out += f.read()
    return out


def in_process(*args):
    """main() of the script under test in this process, so that a read error can be injected.
    Returns (exit code, what it printed)."""
    spec = importlib.util.spec_from_file_location("redactor_under_test", REDACTOR)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    err = io.StringIO()
    try:
        with contextlib.redirect_stderr(err), contextlib.redirect_stdout(err):
            rc = mod.main(["redact", *args])
    except Exception as exc:  # a script that crashes did not fail closed with a message
        return "crash", type(exc).__name__ + " " + err.getvalue()
    return rc, err.getvalue()


class ReadErrors(unittest.TestCase):
    """Every read error fails the run and names the path, never a value."""

    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.root = os.path.join(self._tmp.name, "results")
        os.makedirs(os.path.join(self.root, "case", "sub"))
        with open(os.path.join(self.root, "case", "sub", "trace.trace"), "w") as f:
            f.write(json.dumps({"x": COOKIE}) + "\n")
        with open(os.path.join(self.root, "ok.log"), "w") as f:
            f.write("nothing here\n")
        self.secrets = os.path.join(self._tmp.name, "secrets.json")
        with open(self.secrets, "w") as f:
            json.dump([COOKIE], f)

    def tearDown(self):
        self._tmp.cleanup()

    def fails_closed(self, rc, out, path):
        self.assertEqual(rc, 1, "a read error did not fail the run: " + str(out))
        self.assertIn(path, out, "the failure does not name the path")
        self.assertNotIn(COOKIE, out, "the failure printed a secret")
        self.assertNotIn("no secret left", out, "a success message after a read error")

    def test_a_clean_directory_still_succeeds(self):
        os.remove(os.path.join(self.root, "case", "sub", "trace.trace"))
        rc, out = in_process("--secrets-file", self.secrets, self.root)
        self.assertEqual(rc, 0, out)
        self.assertIn("no secret left", out)

    def test_a_directory_that_cannot_be_listed(self):
        blocked = os.path.join(self.root, "case", "sub")
        real = os.scandir

        def scandir(path="."):
            if os.fspath(path) == blocked:
                raise PermissionError(13, "injected", blocked)
            return real(path)

        os.scandir = scandir
        try:
            rc, out = in_process("--secrets-file", self.secrets, self.root)
        finally:
            os.scandir = real
        self.fails_closed(rc, out, os.path.join("case", "sub"))

    def test_the_artifact_directory_itself_cannot_be_listed(self):
        real = os.scandir

        def scandir(path="."):
            if os.fspath(path) == self.root:
                raise PermissionError(13, "injected", self.root)
            return real(path)

        os.scandir = scandir
        try:
            rc, out = in_process("--secrets-file", self.secrets, self.root)
        finally:
            os.scandir = real
        self.assertEqual(rc, 1, out)
        self.assertNotIn("no secret left", out)

    def test_a_file_that_cannot_be_opened(self):
        target = os.path.join(self.root, "case", "sub", "trace.trace")
        real = builtins.open

        def opener(file, *a, **k):
            if os.fspath(file) == target:
                raise PermissionError(13, "injected", target)
            return real(file, *a, **k)

        builtins.open = opener
        try:
            rc, out = in_process("--secrets-file", self.secrets, self.root)
        finally:
            builtins.open = real
        self.fails_closed(rc, out, os.path.join("case", "sub", "trace.trace"))

    def test_an_archive_that_cannot_be_unpacked(self):
        path = os.path.join(self.root, "trace.zip")
        with zipfile.ZipFile(path, "w", zipfile.ZIP_STORED) as z:
            z.writestr("member.txt", "a member of this archive whose data will be damaged")
        data = bytearray(open(path, "rb").read())
        data[data.index(b"a member of")] ^= 0xFF  # the stored bytes no longer match their CRC
        with open(path, "wb") as f:
            f.write(bytes(data))
        rc, out = in_process("--secrets-file", self.secrets, self.root)
        self.fails_closed(rc, out, "trace.zip")

    def test_a_zip_without_its_central_directory_is_rejected_not_scanned(self):
        # A trace cut before its central directory: the members are DEFLATED, so a scan of the
        # bytes finds nothing and proves nothing; the archive must be rejected and named.
        path = os.path.join(self.root, "trace.zip")
        with zipfile.ZipFile(path, "w", zipfile.ZIP_DEFLATED) as z:
            z.writestr("1-trace.network", ("padding " * 50 + COOKIE + " ") * 20)
        data = open(path, "rb").read()
        with open(path, "wb") as f:
            f.write(data[:-22])  # the end-of-central-directory record, which has no comment
        self.assertFalse(zipfile.is_zipfile(path))
        for args in (("--secrets-file", self.secrets, self.root), ("--check", "--secrets-file", self.secrets, self.root)):
            rc, out = in_process(*args)
            self.fails_closed(rc, out, "trace.zip")

    def test_a_secrets_file_that_cannot_be_read_names_no_value(self):
        rc, out = in_process("--secrets-file", os.path.join(self._tmp.name, "nope.json"), self.root)
        self.assertEqual(rc, 1)
        self.assertIn("secrets file", out)


CSRF = "synthetic-csrf-value_0123-ABCDEFGHIJKLMNOPQRSTU"


class CsrfInventory(unittest.TestCase):
    """The csrf token is a secret of the run: the journey records it by value, the gate finds it."""

    def secrets_file(self, outside, kinds):
        path = os.path.join(outside, "secrets.json")
        with open(path, "w") as f:
            json.dump(kinds, f)
        return path

    def test_a_csrf_value_planted_under_an_unrelated_key_fails_the_gate_and_is_not_printed(self):
        kinds = {"password": ["first-use-browser-password-42"], "setup_token": [], "session": [], "csrf": [CSRF], "cookie": []}
        with tempfile.TemporaryDirectory() as root, tempfile.TemporaryDirectory() as outside:
            with open(os.path.join(root, "trace.trace"), "w") as f:
                f.write(json.dumps({"unrelated": {"anything": CSRF}}) + "\n")
            rc, out = run_out("--secrets-file", self.secrets_file(outside, kinds), root)
            self.assertEqual(rc, 1, out)
            self.assertIn("(raw form) in trace.trace", out)
            self.assertNotIn(CSRF, out)

    def test_the_report_accounts_for_the_csrf_token_and_fails_without_one(self):
        kinds = {"password": ["first-use-browser-password-42"], "setup_token": ["olst_" + "SYNTHETICSETUPTOKEN0123"],
                 "session": ["olvs_" + "SYNTHETICSESSION0123"], "csrf": [CSRF], "cookie": ["othercookie0123"]}
        with tempfile.TemporaryDirectory() as root, tempfile.TemporaryDirectory() as outside:
            rc, out = run_out("--report-secrets", self.secrets_file(outside, kinds), root)
            self.assertEqual(rc, 0, out)
            self.assertIn("5 value(s)", out)
            self.assertIn("csrf token(s) 1", out)
            self.assertIn("other cookie value(s) 1", out)
            self.assertNotIn(CSRF, out)
            kinds["csrf"] = []
            rc, out = run_out("--report-secrets", self.secrets_file(outside, kinds), root)
            self.assertEqual(rc, 1, out)
            self.assertIn("csrf token MISSING", out)


class Report(unittest.TestCase):
    """--report-secrets: the value-free account of the secrets file that the journey's run prints."""

    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.root = os.path.join(self._tmp.name, "results")
        os.makedirs(self.root)
        with open(os.path.join(self.root, "a.log"), "w") as f:
            f.write("nothing\n")
        self.file = os.path.join(self._tmp.name, "secrets.json")

    def tearDown(self):
        self._tmp.cleanup()

    def write(self, values, path=None):
        with open(path or self.file, "w") as f:
            json.dump(values, f)

    def test_a_populated_file_outside_the_directory_passes_and_prints_no_value(self):
        values = ["first-use-browser-password-42", "olst_" + "SYNTHETICSETUPTOKEN0123", "olvs_" + "SYNTHETICSESSION0123", "othercookievalue0123"]
        self.write(values)
        rc, out = run_out("--report-secrets", self.file, self.root)
        self.assertEqual(rc, 0, out)
        for needle in ("outside the artifact directory", "journey password present", "setup token present", "session token(s) 1", "0 hit(s)"):
            self.assertIn(needle, out)
        for value in values:
            self.assertNotIn(value, out)

    def test_an_empty_list_fails(self):
        self.write([])
        rc, out = run_out("--report-secrets", self.file, self.root)
        self.assertEqual(rc, 1, out)
        self.assertIn("MISSING", out)

    def test_a_file_inside_the_artifact_directory_fails(self):
        inside = os.path.join(self.root, "secrets.json")
        self.write(["first-use-browser-password-42", "olst_" + "SYNTHETICSETUPTOKEN0123", "olvs_" + "SYNTHETICSESSION0123"], inside)
        rc, out = run_out("--report-secrets", inside, self.root)
        self.assertEqual(rc, 1, out)
        self.assertIn("INSIDE", out)

    def test_a_value_in_an_artifact_fails_and_names_file_and_form(self):
        self.write(["first-use-browser-password-42", "olst_" + "SYNTHETICSETUPTOKEN0123", "olvs_" + "SYNTHETICSESSION0123"])
        with open(os.path.join(self.root, "b.log"), "w") as f:
            f.write("leak olst_" + "SYNTHETICSETUPTOKEN0123" + "\n")
        rc, out = run_out("--report-secrets", self.file, self.root)
        self.assertEqual(rc, 1, out)
        self.assertIn("(raw form) in b.log", out)
        self.assertNotIn("SYNTHETICSETUPTOKEN0123", out)


class Redaction(unittest.TestCase):
    def check_form(self, files, secrets, parse=(), shape_check=True):
        """files: {relative path: text}; secrets: strings that must be gone; parse: JSON files to re-read."""
        with tempfile.TemporaryDirectory() as root:
            for rel, text in files.items():
                path = os.path.join(root, rel)
                os.makedirs(os.path.dirname(path), exist_ok=True)
                with open(path, "w") as f:
                    f.write(text)
            if shape_check:  # the shape check is the fallback; the value gate is what no shape escapes
                self.assertEqual(run("--check", root), 1, "the check passes a file that carries the secret")
            self.assertEqual(run(root), 0, "the redaction does not end clean")
            self.assertEqual(run("--check", root), 0, "the check fails after the redaction")
            data = all_bytes(root)
            for secret in secrets:
                self.assertNotIn(secret.encode(), data, "the secret is still in the artifact: " + secret)
            for rel in parse:
                with open(os.path.join(root, rel)) as f:
                    json.load(f)

    # --- the forms of a header object -------------------------------------------------------
    def test_object_name_before_value(self):
        text = json.dumps({"headers": [{"name": "Authorization", "value": BASIC}, {"name": "Cookie", "value": COOKIE}]})
        self.check_form({"trace.network": text}, [BASIC, COOKIE], ["trace.network"])

    def test_object_value_before_name(self):
        # The reviewer's counterexample of 935cd28a.
        text = '{"value":"%s","name":"Authorization"}\n{"value":"%s","name":"Cookie"}\n' % (BASIC, COOKIE)
        self.check_form({"trace.network": text}, [BASIC, COOKIE])

    def test_object_pretty_printed_with_line_breaks(self):
        # A HAR file.
        text = json.dumps({"log": {"entries": [{"request": {"headers": [
            {"name": "Authorization", "value": BASIC}, {"name": "Cookie", "value": COOKIE}]}}]}}, indent=2)
        self.check_form({"session.har": text}, [BASIC, COOKIE], ["session.har"])

    def test_object_value_before_name_pretty_printed(self):
        text = '{\n  "log": {\n    "headers": [\n      {\n        "value": "%s",\n        "name": "Set-Cookie"\n      }\n    ]\n  }\n}\n' % COOKIE
        self.check_form({"session.har": text}, [COOKIE], ["session.har"])

    def test_object_escaped_inside_a_json_string(self):
        inner = json.dumps({"name": "Cookie", "value": COOKIE})
        text = json.dumps({"type": "console", "text": "request " + inner}) + "\n"
        self.assertIn('\\"name\\"', text)
        self.check_form({"trace.trace": text}, [COOKIE], ["trace.trace"])

    def test_object_escaped_value_before_name(self):
        inner = json.dumps({"value": BASIC, "name": "Authorization"})
        text = json.dumps({"type": "console", "text": inner}) + "\n"
        self.check_form({"trace.trace": text}, [BASIC])

    def test_object_with_a_token_style_header_name(self):
        text = '{"name":"X-Api-Key","value":"%s"}\n{"value":"%s","name":"X-Auth-Token"}\n' % (KEY, AUTHTOKEN)
        self.check_form({"trace.network": text}, [KEY, AUTHTOKEN])

    # --- the other forms --------------------------------------------------------------------
    def test_map_entry(self):
        text = json.dumps({"request": {"headers": {"authorization": BASIC, "cookie": COOKIE, "accept": "text/html"}}})
        self.check_form({"trace.trace": text}, [BASIC, COOKIE], ["trace.trace"])

    def test_map_entry_with_a_list_of_values(self):
        text = json.dumps({"headers": {"cookie": [COOKIE, COOKIE + "-2"], "set-cookie": [KEY]}})
        self.check_form({"trace.trace": text}, [COOKIE, COOKIE + "-2", KEY], ["trace.trace"])

    def test_raw_header_lines(self):
        text = "GET / HTTP/1.1\nAuthorization: %s\nAccept: */*\nSet-Cookie: sid=%s; Path=/; HttpOnly\n" % (BASIC, COOKIE)
        self.check_form({"engine.log": text}, [BASIC, COOKIE])

    def test_raw_header_in_a_curl_line(self):
        text = "curl -H 'Authorization: %s' http://127.0.0.1/\n" % BASIC
        self.check_form({"error-context.md": text}, [BASIC])

    def test_cookie_dump_with_any_cookie_name(self):
        text = json.dumps({"cookies": [{"name": "sid", "value": COOKIE, "domain": "127.0.0.1", "path": "/", "httpOnly": True}]})
        self.check_form({"trace.trace": text}, [COOKIE], ["trace.trace"])

    def test_cookie_list_without_domain(self):
        text = json.dumps({"request": {"cookies": [{"name": "sid", "value": COOKIE}]}})
        self.check_form({"trace.network": text}, [COOKIE], ["trace.network"])

    def test_token_field_of_a_body(self):
        text = json.dumps({"token": BODYTOKEN, "refresh_token": BODYTOKEN + "-2", "ok": True})
        self.check_form({"resources/body.json": text}, [BODYTOKEN, BODYTOKEN + "-2"], ["resources/body.json"])

    # --- the structured redaction by name (third review round) -------------------------------
    def test_cookie_header_whose_value_holds_braces(self):
        # The reviewer's counterexample of 731ab9b3: braces inside a cookie value.
        brace = "sid=" + COOKIE + "{a:{b}}; theme={dark}"
        text = json.dumps({"snapshot": {"request": {"headers": [{"name": "Cookie", "value": brace}]}}}) + "\n"
        text += json.dumps({"snapshot": {"response": {"headers": [{"name": "Set-Cookie", "value": "sid=" + COOKIE + "}{"}]}}}) + "\n"
        self.check_form({"trace.network": text}, [COOKIE], shape_check=False)

    def test_header_value_of_any_content_is_replaced_by_name(self):
        odd = 'quote " backslash \\ brace { } bracket [ ] ' + COOKIE
        text = json.dumps({"log": {"entries": [{"request": {"headers": [
            {"name": "authORIZation", "value": odd}, {"name": "Proxy-Authorization", "value": odd}]}}]}}, indent=2)
        self.check_form({"s.har": text}, [COOKIE], ["s.har"], shape_check=False)

    def test_header_inside_a_string_inside_a_string(self):
        inner = json.dumps({"headers": [{"name": "Cookie", "value": "x={" + COOKIE + "}"}]})
        outer = json.dumps({"text": inner})
        text = json.dumps({"type": "console", "text": outer}) + "\n"
        self.check_form({"trace.trace": text}, [COOKIE], shape_check=False)

    # --- the gate by value --------------------------------------------------------------------
    def gate(self, files, secrets, want_form=None, name="trace.trace"):
        """Run the redaction with a secrets file; the gate must stop it and name file and form."""
        with tempfile.TemporaryDirectory() as root, tempfile.TemporaryDirectory() as outside:
            for rel, data in files.items():
                path = os.path.join(root, rel)
                os.makedirs(os.path.dirname(path), exist_ok=True)
                with open(path, "wb") as f:
                    f.write(data)
            secrets_file = os.path.join(outside, "secrets.json")
            with open(secrets_file, "w") as f:
                json.dump(secrets, f)
            rc, out = run_out("--secrets-file", secrets_file, root)
            self.assertEqual(rc, 1, "a known secret value got through the gate")
            for secret in secrets:
                self.assertNotIn(secret, out, "the gate printed a secret")
            self.assertIn(name, out, "the gate did not name the file")
            if want_form:
                self.assertIn(want_form + " form", out, "the gate did not name the form")

    def test_value_planted_in_an_unknown_shape_is_caught(self):
        # No header, no cookie, no token field: a string inside a string inside a string.
        value = 'synthetic"cookie\\value-0123'  # a quote and a backslash: each level escapes it again
        planted = json.dumps({"a": json.dumps({"b": json.dumps({"c": "see " + value + " here"})})})
        self.gate({"trace.trace": (json.dumps({"x": planted}) + "\n").encode()}, [value], "json-escaped")

    def test_gate_names_the_raw_form(self):
        self.gate({"engine.log": ("started with value " + COOKIE + " ok\n").encode()}, [COOKIE], "raw", "engine.log")

    def test_gate_names_the_url_encoded_form(self):
        value = "a b/c+d=" + COOKIE
        self.gate({"trace.network": ("GET /x?v=" + urllib.parse.quote(value, safe="") + "\n").encode()}, [value], "url-encoded", "trace.network")

    def test_gate_names_the_base64_form_at_every_alignment(self):
        for pad in ("", "x", "xy"):
            with self.subTest(pad=pad):
                encoded = base64.b64encode((pad + COOKIE).encode()).decode()
                self.gate({"trace.trace": ("blob " + encoded + " end\n").encode()}, [COOKIE], "base64")
        basic = base64.b64encode(("user:" + COOKIE).encode()).decode()
        self.gate({"trace.trace": ("auth Basic " + basic + "\n").encode()}, [COOKIE], "base64")

    def test_gate_looks_inside_a_zip_and_in_an_image_file(self):
        with tempfile.TemporaryDirectory() as root, tempfile.TemporaryDirectory() as outside:
            with zipfile.ZipFile(os.path.join(root, "trace.zip"), "w") as z:
                z.writestr("resources/blob.bin", b"\x00\x01" + COOKIE.encode() + b"\x02")
            with open(os.path.join(root, "shot.png"), "wb") as f:
                f.write(b"\x89PNG" + (COOKIE + "-2").encode())
            secrets_file = os.path.join(outside, "s.json")
            with open(secrets_file, "w") as f:
                json.dump([COOKIE, COOKIE + "-2"], f)
            rc, out = run_out("--secrets-file", secrets_file, root)
            self.assertEqual(rc, 1)
            self.assertIn("trace.zip!resources/blob.bin", out)
            self.assertIn("shot.png", out)

    def test_clean_artifacts_pass_the_gate(self):
        with tempfile.TemporaryDirectory() as root, tempfile.TemporaryDirectory() as outside:
            with open(os.path.join(root, "trace.trace"), "w") as f:
                f.write(json.dumps({"ok": True}) + "\n")
            secrets_file = os.path.join(outside, "s.json")
            with open(secrets_file, "w") as f:
                json.dump([COOKIE, "short"], f)
            self.assertEqual(run("--secrets-file", secrets_file, root), 0)

    def test_a_secrets_file_that_is_missing_fails_closed(self):
        with tempfile.TemporaryDirectory() as root:
            with open(os.path.join(root, "trace.trace"), "w") as f:
                f.write("{}\n")
            rc, out = run_out("--secrets-file", os.path.join(root, "no-such.json"), root)
            self.assertEqual(rc, 1)
            self.assertIn("secrets file", out)

    # --- where they are --------------------------------------------------------------------
    def test_inside_a_trace_zip_and_a_zip_inside_it(self):
        with tempfile.TemporaryDirectory() as root:
            inner = os.path.join(root, "inner.zip")
            with zipfile.ZipFile(inner, "w") as z:
                z.writestr("a.har", '{"value":"%s","name":"Authorization"}' % BASIC)
            with zipfile.ZipFile(os.path.join(root, "trace.zip"), "w") as z:
                z.writestr("1-trace.network", '{"value":"%s","name":"Cookie"}\n' % COOKIE)
                z.write(inner, "nested/inner.zip")
            os.remove(inner)
            self.assertEqual(run("--check", root), 1)
            self.assertEqual(run(root), 0)
            self.assertEqual(run("--check", root), 0)
            with zipfile.ZipFile(os.path.join(root, "trace.zip")) as z:
                self.assertIsNone(z.testzip())
                data = z.read("1-trace.network")
                self.assertNotIn(COOKIE.encode(), data)
                nested = os.path.join(root, "n.zip")
                with open(nested, "wb") as f:
                    f.write(z.read("nested/inner.zip"))
            with zipfile.ZipFile(nested) as z:
                self.assertNotIn(BASIC.encode(), z.read("a.har"))

    def test_playwright_failure_bundle_with_sources_attachments_and_resources(self):
        session = "olvs_" + "SYNTHETICSESSION0123456789"
        csrf = "synthetic-csrf-bundle-0123456789"
        demo_pw = "synthetic-demo-estate-pw-0123"
        with tempfile.TemporaryDirectory() as root, tempfile.TemporaryDirectory() as outside:
            case = os.path.join(root, "session-long-thread-budget-chromium")
            os.makedirs(case)
            snapshot = "# Page snapshot\n\n```yaml\n- paragraph: \"session token: %s\"\n```\n" % session
            with open(os.path.join(case, "error-context.md"), "w") as f:
                f.write(snapshot)
            with zipfile.ZipFile(os.path.join(case, "trace.zip"), "w", zipfile.ZIP_DEFLATED) as z:
                z.writestr("1-trace.network", json.dumps({
                    "snapshot": {
                        "request": {
                            "headers": [{"name": "Authorization", "value": "Bearer " + session}],
                            "cookies": [{"name": "olivares_session", "value": session}],
                        }
                    }
                }) + "\n")
                z.writestr("src/spec.ts", "await signIn(page, { email: 'demo@olivares.local', password: '%s' })\n" % demo_pw)
                z.writestr("attachments/a4a4", snapshot)
                z.writestr("resources/login.json", json.dumps({"token": session, "csrf_token": csrf, "ok": True}))
                z.writestr("resources/transcript.json", json.dumps({"turn": "note token: inline-demo-note\\nnext line"}))
            self.assertEqual(run("--check", root), 1)
            self.assertEqual(run(root), 0)
            self.assertEqual(run("--check", root), 0)
            data = all_bytes(root)
            for secret in (session, csrf, demo_pw, "inline-demo-note"):
                self.assertNotIn(secret.encode(), data)
            with zipfile.ZipFile(os.path.join(case, "trace.zip")) as z:
                self.assertIsNone(z.testzip())
                for member in ("resources/login.json", "resources/transcript.json"):
                    json.loads(z.read(member))

    # --- what must stay ---------------------------------------------------------------------
    def test_ordinary_headers_are_left_as_they_are(self):
        text = json.dumps({"headers": [{"name": "Accept", "value": "application/json"},
                                       {"value": "text/html", "name": "Content-Type"}],
                           "map": {"accept": "*/*", "content-length": "12"}}) + "\nAccept: */*\n"
        with tempfile.TemporaryDirectory() as root:
            path = os.path.join(root, "trace.network")
            with open(path, "w") as f:
                f.write(text)
            self.assertEqual(run("--check", root), 0)
            self.assertEqual(run(root), 0)
            with open(path) as f:
                self.assertEqual(f.read(), text)

    def test_a_missing_directory_has_nothing_to_redact(self):
        self.assertEqual(run(os.path.join(tempfile.gettempdir(), "no-such-first-use-results")), 0)


if __name__ == "__main__":
    unittest.main(verbosity=2)
