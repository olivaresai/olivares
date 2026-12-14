#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Tests of email-from-outbox.py with a stubbed D1: no network beyond 127.0.0.1, no Cloudflare, no browser.

    python3 -I scripts/purchase-journey/test_email_from_outbox.py -v

The D1 answer is canned (invented identifiers, token and key). The stub is a local HTTP server; the script
sends its Cloudflare token only to a loopback address when it is told to, and refuses any other override.
"""
import base64
import http.server
import json
import os
import shutil
import stat
import subprocess
import tempfile
import threading
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
SCRIPT = os.path.join(HERE, "email-from-outbox.py")
CF_TOKEN = "wwwwwwwwwwwwwwww"
ACCOUNT = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
DATABASE = "00000000-0000-4000-8000-0000000000d1"  # synthetic
DL_TOKEN = "xxxxxxxxxxxxxxxxxx"
KEY_TEXT = "yyyyyyyyyyyyyyyyyyy\nsecond line\n"
BUYER = "Buyer.One+t1@Example.Test"
PAYMENT = "pay_0TESTpayment123"
SENT_AT = "2026-11-15T21:40:03.512Z"
TEXT = (f"Your commercial license\n\nDownload commercial binary:\nhttps://licenses-sandbox.olivares.ai/download?token={DL_TOKEN}\n"
        "\r\nA binary you installed yourself:\n  olivares license install --data-dir /var/lib/olivares olivares-license.key\n")


def outbox_row(state="sent", sent_at=SENT_AT, attachments=True, text=TEXT):
    body = {"from": "Olivares AI (sandbox) <licenses@mail.olivares.ai>", "to": [BUYER.lower()],
            "subject": "Your Olivares AI commercial license", "text": text, "html": "<p>html</p>"}
    if attachments:
        body["attachments"] = [{"filename": "olivares-license.key", "content_type": "text/plain",
                                "content": base64.b64encode(KEY_TEXT.encode()).decode()}]
    return {"payment_id": PAYMENT, "recipient": BUYER.lower(), "relay_state": state, "created_at": "2026-11-15T21:40:01.000Z",
            "sent_at": sent_at, "request_body": json.dumps(body)}


class Stub(http.server.BaseHTTPRequestHandler):
    seen = []
    answer = {"status": 200, "body": {"success": True, "result": [{"results": []}]}}

    def do_POST(self):
        n = int(self.headers.get("content-length") or 0)
        Stub.seen.append({"path": self.path, "auth": self.headers.get("authorization"), "body": json.loads(self.rfile.read(n) or b"{}")})
        data = json.dumps(Stub.answer["body"]).encode()
        self.send_response(Stub.answer["status"])
        self.send_header("content-type", "application/json")
        self.send_header("content-length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *args):
        pass


class OutboxEmail(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = http.server.HTTPServer(("127.0.0.1", 0), Stub)
        cls.port = cls.server.server_address[1]
        threading.Thread(target=cls.server.serve_forever, daemon=True).start()

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.server.server_close()

    def setUp(self):
        Stub.seen = []
        Stub.answer = {"status": 200, "body": {"success": True, "result": [{"results": []}]}}
        self.tmp = tempfile.mkdtemp(prefix="email-from-outbox-test-")
        self.token_file = self.write("cf-token", CF_TOKEN + "\n")
        self.account_file = self.write("cf-account", ACCOUNT + "\n")
        self.database_file = self.write("cf-database", DATABASE + "\n")
        self.email_out = os.path.join(self.tmp, "out", "license-email.txt")
        self.key_out = os.path.join(self.tmp, "out", "olivares-license.key")
        os.makedirs(os.path.dirname(self.email_out))

    def tearDown(self):
        shutil.rmtree(self.tmp, ignore_errors=True)

    def write(self, name, text, mode=0o600):
        path = os.path.join(self.tmp, name)
        with open(path, "w", encoding="utf-8") as f:
            f.write(text)
        os.chmod(path, mode)
        return path

    def rows(self, *rows):
        Stub.answer = {"status": 200, "body": {"success": True, "result": [{"results": list(rows)}]}}

    def env(self, **over):
        env = {"JOURNEY_BUYER_EMAIL": BUYER, "JOURNEY_SINCE": "2026-11-15T21:30:00Z",
               "JOURNEY_EMAIL_OUT": self.email_out, "JOURNEY_KEY_OUT": self.key_out,
               "CLOUDFLARE_API_TOKEN_FILE": self.token_file, "CLOUDFLARE_ACCOUNT_ID_FILE": self.account_file,
               "CLOUDFLARE_D1_DATABASE_ID_FILE": self.database_file,
               "JOURNEY_D1_BASE_URL": f"http://127.0.0.1:{self.port}"}
        env.update(over)
        return {k: v for k, v in env.items() if v is not None}

    def run_script(self, args=(), **over):
        full = {"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "HOME": self.tmp}
        full.update(self.env(**over))
        return subprocess.run(["python3", "-I", SCRIPT, *args], env=full, cwd=self.tmp, capture_output=True, text=True, timeout=60)

    def mode(self, path):
        return stat.S_IMODE(os.stat(path).st_mode)

    # What it writes: the text part as received and the decoded key, both mode 600.
    def test_it_writes_the_text_part_unredacted_and_the_decoded_key_both_mode_600(self):
        self.rows(outbox_row())
        r = self.run_script()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        with open(self.email_out, "rb") as f:
            self.assertEqual(f.read(), TEXT.encode(), "the text part is not byte-equal to the e-mail's")
        with open(self.key_out, "rb") as f:
            self.assertEqual(f.read(), KEY_TEXT.encode())
        self.assertEqual(self.mode(self.email_out), 0o600)
        self.assertEqual(self.mode(self.key_out), 0o600)

    def test_it_narrows_a_wider_existing_output_file_to_mode_600(self):
        self.rows(outbox_row())
        for p in (self.email_out, self.key_out):
            with open(p, "w") as f:
                f.write("old")
            os.chmod(p, 0o644)
        r = self.run_script()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertEqual(self.mode(self.email_out), 0o600)
        self.assertEqual(self.mode(self.key_out), 0o600)

    # What it prints: the masked address, the payment id prefix, the relay state and sent_at. Nothing secret.
    def test_it_prints_only_the_masked_address_payment_prefix_state_and_sent_at(self):
        self.rows(outbox_row())
        r = self.run_script()
        out = r.stdout + r.stderr
        self.assertEqual(r.returncode, 0, out)
        self.assertIn("b***@example.test", out)
        self.assertIn(PAYMENT[:8], out)
        self.assertNotIn(PAYMENT, out)
        self.assertIn("sent", out)
        self.assertIn(SENT_AT, out)
        for secret in (BUYER, BUYER.lower(), "Buyer.One", DL_TOKEN, KEY_TEXT.split()[0], CF_TOKEN, ACCOUNT, "licenses-sandbox"):
            self.assertNotIn(secret, out)

    # What it asks D1: a SELECT on the outbox with the recipient and the time as parameters.
    def test_it_queries_the_outbox_with_bound_parameters_and_the_token_from_its_file(self):
        self.rows(outbox_row())
        self.assertEqual(self.run_script().returncode, 0)
        self.assertEqual(len(Stub.seen), 1)
        seen = Stub.seen[0]
        self.assertEqual(seen["auth"], "Bearer " + CF_TOKEN)
        self.assertTrue(seen["path"].startswith(f"/client/v4/accounts/{ACCOUNT}/d1/database/{DATABASE}/query"), seen["path"])
        sql = seen["body"]["sql"]
        self.assertTrue(sql.lstrip().upper().startswith("SELECT"))
        self.assertIn("dodo_delivery_outbox", sql)
        self.assertNotIn("example.test", sql.lower(), "the address was interpolated into the SQL")
        self.assertEqual(seen["body"]["params"], [BUYER.lower(), "2026-11-15T21:30:00.000Z"])

    def test_it_takes_the_latest_row_when_there_are_several(self):
        older = outbox_row(text="older text", sent_at="2026-11-15T21:35:00.000Z")
        self.rows(outbox_row(), older)
        self.assertEqual(self.run_script().returncode, 0)
        with open(self.email_out, encoding="utf-8", newline="") as f:
            self.assertEqual(f.read(), TEXT)
        self.assertIn("ORDER BY created_at DESC", Stub.seen[0]["body"]["sql"])

    # Exit 3: no row yet, or the row is not sent yet; nothing is written, so a caster can retry.
    def test_no_row_yet_exits_3_and_writes_nothing(self):
        r = self.run_script()
        self.assertEqual(r.returncode, 3, r.stdout + r.stderr)
        self.assertFalse(os.path.exists(self.email_out))
        self.assertFalse(os.path.exists(self.key_out))
        self.assertNotIn(BUYER, r.stdout + r.stderr)

    def test_a_pending_row_exits_3_and_writes_nothing(self):
        self.rows(outbox_row(state="pending", sent_at=None))
        r = self.run_script()
        self.assertEqual(r.returncode, 3, r.stdout + r.stderr)
        self.assertIn("pending", r.stdout + r.stderr)
        self.assertFalse(os.path.exists(self.email_out))

    def test_a_terminally_failed_row_exits_1_not_3(self):
        self.rows(outbox_row(state="failed_terminal", sent_at=None))
        r = self.run_script()
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertIn("failed_terminal", r.stdout + r.stderr)
        self.assertFalse(os.path.exists(self.email_out))

    def test_a_row_without_the_key_attachment_exits_1_and_writes_nothing(self):
        self.rows(outbox_row(attachments=False))
        r = self.run_script()
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertIn("olivares-license.key", r.stdout + r.stderr)
        self.assertFalse(os.path.exists(self.email_out))
        self.assertFalse(os.path.exists(self.key_out))

    def test_a_d1_error_exits_1_and_leaks_no_secret(self):
        Stub.answer = {"status": 403, "body": {"success": False, "errors": [{"code": 10000, "message": f"Authentication error {CF_TOKEN}"}]}}
        r = self.run_script()
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertNotIn(CF_TOKEN, r.stdout + r.stderr)
        self.assertFalse(os.path.exists(self.email_out))

    # Exit 2: bad input. Inputs by environment and files only.
    def test_bad_input_exits_2_and_never_queries(self):
        cases = {
            "no buyer address": {"JOURNEY_BUYER_EMAIL": None},
            "not an address": {"JOURNEY_BUYER_EMAIL": "not-an-address"},
            "no since-time": {"JOURNEY_SINCE": None},
            "since is not ISO": {"JOURNEY_SINCE": "yesterday"},
            "no token file variable": {"CLOUDFLARE_API_TOKEN_FILE": None},
            "no account file variable": {"CLOUDFLARE_ACCOUNT_ID_FILE": None},
            "token file missing": {"CLOUDFLARE_API_TOKEN_FILE": os.path.join(self.tmp, "absent")},
            "token file empty": {"CLOUDFLARE_API_TOKEN_FILE": self.write("empty", "\n")},
            "account id malformed": {"CLOUDFLARE_ACCOUNT_ID_FILE": self.write("badacct", "short\n")},
            "no database file variable": {"CLOUDFLARE_D1_DATABASE_ID_FILE": None},
            "database id malformed": {"CLOUDFLARE_D1_DATABASE_ID_FILE": self.write("baddb", "olivares-licenses\n")},
            "the base URL is not loopback": {"JOURNEY_D1_BASE_URL": "https://api.example.test"},
        }
        for name, over in cases.items():
            with self.subTest(name):
                Stub.seen = []
                r = self.run_script(**over)
                self.assertEqual(r.returncode, 2, r.stdout + r.stderr)
                self.assertEqual(Stub.seen, [], "a query was sent for bad input")
                self.assertNotIn(CF_TOKEN, r.stdout + r.stderr)
                self.assertFalse(os.path.exists(self.email_out))

    def test_an_argument_is_refused_so_nothing_secret_travels_in_argv(self):
        r = self.run_script(args=[CF_TOKEN])
        self.assertEqual(r.returncode, 2, r.stdout + r.stderr)
        self.assertNotIn(CF_TOKEN, r.stdout + r.stderr)
        self.assertEqual(Stub.seen, [])


if __name__ == "__main__":
    unittest.main()
