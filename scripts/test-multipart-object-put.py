#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Offline battery of multipart-object-put.py against a loopback S3 stub.

The stub checks what R2 checks: the SigV4 signature of every request (rebuilt from the headers it
received, with the secret R2 derives from the API token), the payload hash against the bytes that arrived,
and, on complete, that the XML is well formed and the parts listed are the parts stored, in order. A wrong
secret, a wrong key id or a body that differs from its signed hash is a 403 there as it is on R2.

The signer itself is held to AWS's published test vectors (get-vanilla, get-vanilla-query-order-key-case and
get-header-value-trim), so the stub agreeing with the helper is not the stub agreeing with the same mistake.

Exit 0 clean · 1 a finding.
"""
import contextlib
import hashlib
import http.server
import importlib.util
import io
import os
import re
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest import mock
import urllib.parse
import xml.etree.ElementTree as ET
from pathlib import Path

sys.dont_write_bytecode = True  # loading the helper must not leave scripts/__pycache__ in the tree
ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "scripts" / "multipart-object-put.py"
spec = importlib.util.spec_from_file_location("r2put", SCRIPT)
r2put = importlib.util.module_from_spec(spec)
spec.loader.exec_module(r2put)

TOKEN = "test-token-not-real"
STUB_ID = "00112233445566778899aabbccddeeff"
SECRET = hashlib.sha256(TOKEN.encode()).hexdigest()
MIB = 1024 * 1024
BUCKET = "olivares-packages-sandbox"
KEY = "stable/rpm/x86_64/olivares_1.0.0_linux_amd64.rpm"


def xml_error(code, message):
    return f"<Error><Code>{code}</Code><Message>{message}</Message></Error>".encode()


class Stub(http.server.ThreadingHTTPServer):
    def __init__(self):
        super().__init__(("127.0.0.1", 0), Handler)
        self.uploads = {}  # upload id -> {"parts": {n: bytes}, "type": ..., "cache": ...}
        self.objects = {}  # key -> {"bytes": ..., "type": ..., "cache": ...}
        self.requests = []  # (method, key, query)
        self.raw_paths = []  # the request path exactly as it arrived
        self.part_sizes = []  # the size of every part stored, in arrival order
        self.part_flaky = {}  # part number -> statuses to answer, one per attempt, before it is stored
        self.part_403 = set()  # part numbers refused outright
        self.complete_error_body = None  # a 200 answer to Complete that carries this error instead
        self.complete_status = None  # a non-200 answer to Complete (the upload is not completed)
        self.abort_status = 204
        self.omit_etag = False  # a part answer without an ETag header
        self.create_status = 200  # the status of CreateMultipartUpload
        self.stall_part = None  # part number whose upload waits on `release` (a client killed mid-part)
        self.release = threading.Event()
        self.etag_suffix = ""  # appended to every ETag (XML-special characters test the Complete body)
        self.max_parts = 50  # a helper that ignores R2's part limit must fail here, not fill the machine
        self.store_digest_only = False  # hash parts incrementally for >= 2 GiB tests without 2 GiB RAM bloat
        self.lock = threading.Lock()

    @property
    def endpoint(self):
        return f"http://127.0.0.1:{self.server_address[1]}"

    def etag(self, data):
        if isinstance(data, tuple):
            return '"' + data[1] + self.etag_suffix + '"'
        return '"' + hashlib.md5(data).hexdigest() + self.etag_suffix + '"'


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, status, body=b"", headers=None):
        try:
            self.send_response(status)
            for k, v in (headers or {}).items():
                self.send_header(k, v)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        except (BrokenPipeError, ConnectionResetError):
            pass  # the client was killed or gave up; that is what some tests do

    def signature_ok(self, body):
        auth = self.headers.get("Authorization", "")
        m = re.fullmatch(r"AWS4-HMAC-SHA256 Credential=([0-9a-f]{32})/(\d{8})/auto/s3/aws4_request, "
                         r"SignedHeaders=([a-z0-9;-]+), Signature=([0-9a-f]{64})", auth)
        if not m:
            return False
        key_id, day, signed, given = m.groups()
        amzdate = self.headers.get("x-amz-date", "")
        if key_id != STUB_ID or not amzdate.startswith(day):
            return False
        if self.headers.get("x-amz-content-sha256") != hashlib.sha256(body).hexdigest():
            return False
        headers = {n: self.headers.get(n, "") for n in signed.split(";")}
        raw_path, _, raw_query = self.path.partition("?")
        pairs = urllib.parse.parse_qsl(raw_query, keep_blank_values=True)
        query = "&".join(sorted(f"{urllib.parse.quote(k, safe='-_.~')}={urllib.parse.quote(v, safe='-_.~')}" for k, v in pairs))
        want = r2put.sign(SECRET, self.command, raw_path, query, headers, hashlib.sha256(body).hexdigest(), amzdate)
        return want == given and {"host", "x-amz-date", "x-amz-content-sha256"} <= set(headers)

    def complete(self, srv, up, key, query, body):
        try:
            listed = [(p.findtext("PartNumber"), p.findtext("ETag")) for p in ET.fromstring(body).iter("Part")]
        except ET.ParseError:
            return self.reply(400, xml_error("MalformedXML", "The XML you provided was not well-formed"))
        for n, etag in listed:
            if etag != srv.etag(up["parts"].get(int(n), b"?")):
                return self.reply(400, xml_error("InvalidPart", "One or more of the specified parts could not be found"))
        if [int(n) for n, _ in listed] != sorted(up["parts"]):
            return self.reply(400, xml_error("InvalidPart", "The parts listed are not the parts stored"))
        if srv.complete_status:
            return self.reply(srv.complete_status, xml_error("InternalError", "We encountered an internal error"))
        if srv.complete_error_body:
            return self.reply(200, srv.complete_error_body)
        if srv.store_digest_only:
            ordered = [up["parts"][n] for n in sorted(up["parts"])]
            srv.objects[key] = {
                "size": sum(size for size, _, _ in ordered),
                "part_digests": [(size, digest) for size, _, digest in ordered],
                "type": up["type"],
                "cache": up["cache"],
            }
        else:
            srv.objects[key] = {"bytes": b"".join(up["parts"][n] for n in sorted(up["parts"])), "type": up["type"], "cache": up["cache"]}
        del srv.uploads[query["uploadId"]]
        return self.reply(200, b"<CompleteMultipartUploadResult><Location>x</Location></CompleteMultipartUploadResult>")

    def handle_any(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        raw_path, _, raw_query = self.path.partition("?")
        query = dict(urllib.parse.parse_qsl(raw_query, keep_blank_values=True))
        prefix = "/" + BUCKET + "/"
        key = urllib.parse.unquote(raw_path)[len(prefix):]
        srv = self.server
        with srv.lock:
            srv.requests.append((self.command, key, query))
            srv.raw_paths.append(raw_path)
            if not raw_path.startswith(prefix) or not self.signature_ok(body):
                return self.reply(403, xml_error("SignatureDoesNotMatch", "The request signature does not match"))
            if self.command == "GET":
                obj = srv.objects.get(key)
                if obj is None or "bytes" not in obj:
                    return self.reply(404, xml_error("NoSuchKey", "The specified key does not exist."))
                return self.reply(200, obj["bytes"], {"Content-Type": obj["type"] or "application/octet-stream"})
            if self.command == "POST" and "uploads" in query:
                if srv.create_status != 200:
                    return self.reply(srv.create_status, xml_error("InternalError", "We encountered an internal error"))
                uid = f"upload-+/=-{len(srv.uploads) + 1}"  # characters a query value must have encoded
                srv.uploads[uid] = {"parts": {}, "type": self.headers.get("content-type"), "cache": self.headers.get("cache-control")}
                return self.reply(200, f"<InitiateMultipartUploadResult><UploadId>{uid}</UploadId></InitiateMultipartUploadResult>".encode())
            up = srv.uploads.get(query.get("uploadId", ""))
            if up is None:
                return self.reply(404, xml_error("NoSuchUpload", "The specified upload does not exist"))
            if self.command == "PUT":
                n = int(query["partNumber"])
                if n in srv.part_403 or len(up["parts"]) >= srv.max_parts:
                    return self.reply(403, xml_error("AccessDenied", "Access Denied"))
                if n == srv.stall_part:
                    srv.lock.release()  # hold no lock while stalled, or the abort could not be served
                    try:
                        srv.release.wait(30)
                    finally:
                        srv.lock.acquire()
                if srv.part_flaky.get(n):
                    return self.reply(srv.part_flaky[n].pop(0), xml_error("SlowDown", "Please reduce your request rate"))
                stored = (len(body), hashlib.md5(body).hexdigest(), hashlib.sha256(body).digest()) if srv.store_digest_only else body
                up["parts"][n] = stored
                srv.part_sizes.append(len(body))
                return self.reply(200, headers={} if srv.omit_etag else {"ETag": srv.etag(stored)})
            if self.command == "DELETE":
                if srv.abort_status in (200, 204):
                    del srv.uploads[query["uploadId"]]
                return self.reply(srv.abort_status)
            if self.command == "POST":
                return self.complete(srv, up, key, query, body)
        return self.reply(405)

    do_GET = do_POST = do_PUT = do_DELETE = handle_any


class MultipartPutTest(unittest.TestCase):
    def setUp(self):
        self.stub = Stub()
        threading.Thread(target=self.stub.serve_forever, daemon=True).start()
        self.addCleanup(self.stub.server_close)
        self.addCleanup(self.stub.shutdown)
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = Path(tmp.name)

    def archive(self, size, name="archive.tar"):
        path = self.dir / name
        block = hashlib.sha256(name.encode()).digest()
        with open(path, "wb") as f:
            written = 0
            while written < size:
                chunk = (block * (MIB // len(block) + 1))[: min(MIB, size - written)]
                f.write(chunk)
                block = hashlib.sha256(block).digest()
                written += len(chunk)
        return path

    def command(self, path, *, key=KEY, endpoint=None, part_size=5 * MIB):
        cmd = [sys.executable, "-I", str(SCRIPT), "--endpoint", endpoint or self.stub.endpoint, "--bucket", BUCKET, "--key", key,
               "--file", str(path), "--content-type", "application/x-tar", "--cache-control", "private, no-store"]
        return cmd + (["--part-size", str(part_size)] if part_size else [])  # part_size=None: the helper's default

    def env(self, token=TOKEN, token_id=STUB_ID):
        env = {k: v for k, v in os.environ.items() if k not in ("R2_TOKEN_ID", "CLOUDFLARE_API_TOKEN")}
        env.update(R2_TOKEN_ID=token_id, CLOUDFLARE_API_TOKEN=token)
        return env

    def run_put(self, path, *, token=TOKEN, token_id=STUB_ID, **kwargs):
        return subprocess.run(self.command(path, **kwargs), env=self.env(token, token_id), capture_output=True, text=True, timeout=300)

    # The signer against AWS's published SigV4 test suite.
    def test_signer_matches_the_aws_published_vectors(self):
        empty = hashlib.sha256(b"").hexdigest()
        plain = {"host": "example.amazonaws.com", "x-amz-date": "20150830T123600Z"}
        spaced = {**plain, "my-header1": "value1", "my-header2": '"a   b   c"'}
        secret = "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"
        for name, query, headers, want in (
            ("get-vanilla", "", plain, "5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"),
            ("get-vanilla-query-order-key-case", "Param1=value1&Param2=value2", plain,
             "b97d918cfa904a5beff61c982a1b6f458b799221646efd99d3219ec94cdf2500"),
            ("get-header-value-trim", "", spaced, "acc3ed3afb60bb290fc8d2dd0098b9911fcaa05412b367055dee359757a9c736"),
        ):
            got = r2put.sign(secret, "GET", "/", query, headers, empty, "20150830T123600Z", "us-east-1", "service")
            self.assertEqual(got, want, name)

    def test_a_file_in_three_parts_is_stored_byte_for_byte(self):
        path = self.archive(2 * 5 * MIB + 123)
        res = self.run_put(path)
        self.assertEqual(res.returncode, 0, res.stderr)
        obj = self.stub.objects[KEY]
        self.assertEqual(hashlib.sha256(obj["bytes"]).hexdigest(), hashlib.sha256(path.read_bytes()).hexdigest())
        self.assertEqual(self.stub.part_sizes, [5 * MIB, 5 * MIB, 123])
        self.assertEqual((obj["type"], obj["cache"]), ("application/x-tar", "private, no-store"))
        self.assertEqual(self.stub.uploads, {}, "no upload is left open")

    def test_a_file_under_one_part_is_one_part(self):
        path = self.archive(41)
        res = self.run_put(path)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(self.stub.objects[KEY]["bytes"], path.read_bytes())
        self.assertEqual(self.stub.part_sizes, [41])

    def test_a_file_over_wranglers_300_mib_limit_goes_up_in_default_parts_and_is_stored_byte_for_byte(self):
        # Exercise a >300 MiB upload on the real helper at the production 64 MiB part size.
        path = self.dir / "big.tar"
        with open(path, "wb") as f:
            f.truncate(300 * MIB + 1)
            f.seek(100 * MIB)
            f.write(b"NOT-ALL-ZEROS")
        res = self.run_put(path, part_size=None)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(self.stub.part_sizes, [64 * MIB] * 4 + [44 * MIB + 1])
        self.assertEqual(hashlib.sha256(self.stub.objects[KEY]["bytes"]).hexdigest(), hashlib.sha256(path.read_bytes()).hexdigest())

    def test_a_size_that_is_an_exact_multiple_of_the_part_size_has_no_empty_part(self):
        for size, parts in ((5 * MIB, [5 * MIB]), (10 * MIB, [5 * MIB, 5 * MIB])):
            self.stub.part_sizes.clear()
            path = self.archive(size)
            res = self.run_put(path)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertEqual(self.stub.part_sizes, parts)
            self.assertEqual(self.stub.objects[KEY]["bytes"], path.read_bytes())

    def test_a_run_killed_by_sigterm_aborts_its_upload(self):
        self.killed_run_aborts(signal.SIGTERM, 143)

    def test_a_run_whose_terminal_hangs_up_aborts_its_upload(self):
        self.killed_run_aborts(signal.SIGHUP, 129)

    def killed_run_aborts(self, sig, want):
        self.stub.stall_part = 1
        proc = subprocess.Popen(self.command(self.archive(41)), env=self.env(), stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        self.addCleanup(self.stub.release.set)
        for _ in range(100):  # until the part is in flight
            if any(m == "PUT" for m, _, _ in self.stub.requests):
                break
            threading.Event().wait(0.1)
        proc.send_signal(sig)
        proc.communicate(timeout=30)
        self.assertEqual(proc.returncode, want)
        self.assertIn("DELETE", [m for m, _, _ in self.stub.requests])
        self.assertEqual(self.stub.uploads, {})

    def test_a_part_answered_without_an_etag_is_a_failure_and_is_aborted(self):
        self.stub.omit_etag = True
        res = self.run_put(self.archive(41))
        self.assertEqual(res.returncode, 1)
        self.assertEqual((self.stub.objects, self.stub.uploads), ({}, {}))

    def test_an_upload_that_cannot_start_is_unavailable_when_r2_errs(self):
        self.stub.create_status = 500
        res = self.run_put(self.archive(41))
        self.assertEqual(res.returncode, 3)
        self.assertIn("cannot start the upload: HTTP 500 InternalError", res.stderr)

    def test_an_empty_file_is_refused_before_any_request(self):
        res = self.run_put(self.archive(0))
        self.assertEqual(res.returncode, 1)
        self.assertIn("the file is empty", res.stderr)
        self.assertEqual(self.stub.requests, [])

    def test_a_key_with_special_characters_is_encoded_once_in_the_request_and_the_signature(self):
        key = "stable/rpm/x86_64/a b+c \u00e9.rpm"
        res = self.run_put(self.archive(41), key=key)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn(key, self.stub.objects)
        self.assertEqual(set(self.stub.raw_paths), {f"/{BUCKET}/stable/rpm/x86_64/a%20b%2Bc%20%C3%A9.rpm"})

    def test_a_wrong_token_is_refused_and_starts_nothing(self):
        res = self.run_put(self.archive(41), token="another-token")
        self.assertEqual(res.returncode, 1)
        self.assertIn("HTTP 403 SignatureDoesNotMatch", res.stderr)
        self.assertEqual((self.stub.objects, self.stub.uploads), ({}, {}))

    def test_neither_the_token_nor_its_hash_is_printed(self):
        for res in (self.run_put(self.archive(41), token="another-token"), self.run_put(self.archive(41))):
            for text in (res.stdout, res.stderr):
                self.assertNotIn("another-token", text)
                self.assertNotIn(hashlib.sha256(b"another-token").hexdigest(), text)
                self.assertNotIn(TOKEN, text)
                self.assertNotIn(SECRET, text)

    def test_a_transient_408_429_and_500_on_a_part_are_retried(self):
        self.stub.part_flaky = {1: [429, 408], 2: [500]}
        path = self.archive(5 * MIB + 7)
        res = self.run_put(path)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(self.stub.objects[KEY]["bytes"], path.read_bytes())
        self.assertEqual([q.get("partNumber") for m, _, q in self.stub.requests if m == "PUT"], ["1", "1", "1", "2", "2"])

    def test_a_part_that_keeps_failing_is_unavailable_not_refused(self):
        self.stub.part_flaky = {1: [500, 500, 500]}
        res = self.run_put(self.archive(41))
        self.assertEqual(res.returncode, 3)
        self.assertIn("part 1 failed after 3 attempt(s): HTTP 500 SlowDown", res.stderr)
        self.assertEqual((self.stub.objects, self.stub.uploads), ({}, {}))

    def test_an_endpoint_that_does_not_answer_is_unavailable_and_says_why(self):
        with socket.socket() as s:
            s.bind(("127.0.0.1", 0))
            port = s.getsockname()[1]  # nothing listens here once the socket is closed
        res = self.run_put(self.archive(41), endpoint=f"http://127.0.0.1:{port}")
        self.assertEqual(res.returncode, 3)
        self.assertIn("network error: ConnectionRefusedError", res.stderr)

    def test_a_refused_part_aborts_the_upload_and_stores_nothing(self):
        self.stub.part_403 = {2}
        res = self.run_put(self.archive(5 * MIB + 7))
        self.assertEqual(res.returncode, 1)
        self.assertIn("part 2 failed after 1 attempt(s): HTTP 403 AccessDenied", res.stderr)
        self.assertEqual((self.stub.objects, self.stub.uploads), ({}, {}))
        self.assertIn("DELETE", [m for m, _, _ in self.stub.requests], "the started upload is aborted")

    def test_an_abort_that_is_refused_says_which_upload_is_left(self):
        self.stub.part_403 = {1}
        self.stub.abort_status = 403
        res = self.run_put(self.archive(41))
        self.assertEqual(res.returncode, 1)
        self.assertIn("could not abort upload upload-+/=-1 (HTTP 403)", res.stderr)

    def test_a_complete_that_answers_200_with_an_error_is_a_failure(self):
        for body in (xml_error("MalformedXML", "The XML you provided was not well-formed"),
                     b'<Error xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Code>AccessDenied</Code></Error>'):
            self.stub.complete_error_body = body
            res = self.run_put(self.archive(41))
            self.assertEqual(res.returncode, 1, body)
            self.assertIn("cannot complete the upload", res.stderr)
            self.assertEqual((self.stub.objects, self.stub.uploads), ({}, {}))

    def test_a_complete_that_answers_5xx_is_unavailable_and_the_upload_is_aborted(self):
        self.stub.complete_status = 500
        res = self.run_put(self.archive(41))
        self.assertEqual(res.returncode, 3)
        self.assertIn("cannot complete the upload: HTTP 500 InternalError", res.stderr)
        self.assertEqual((self.stub.objects, self.stub.uploads), ({}, {}))

    def test_a_complete_that_answers_200_with_a_transient_error_is_unavailable_not_refused(self):
        for body in (xml_error("InternalError", "We encountered an internal error"),
                     b'<Error xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Code>SlowDown</Code></Error>'):
            self.stub.complete_error_body = body
            res = self.run_put(self.archive(41))
            self.assertEqual(res.returncode, 3, body)
            self.assertIn("cannot complete the upload", res.stderr)
            self.assertEqual((self.stub.objects, self.stub.uploads), ({}, {}))

    def test_a_fault_of_the_helper_itself_is_unavailable_not_refused_and_aborts_the_upload(self):
        argv = self.command(self.archive(41))[3:]  # past "python -I script"
        aborted = []
        def boom(*_args):
            raise RuntimeError("boom")
        with mock.patch.object(r2put, "upload_part", boom), mock.patch.object(r2put, "abort", lambda *a: aborted.append(a)), \
                mock.patch.dict(os.environ, self.env()), mock.patch.object(sys, "argv", ["multipart-object-put.py", *argv]), \
                mock.patch.object(signal, "signal"), contextlib.redirect_stderr(io.StringIO()) as err:
            rc = r2put.main()
        self.assertEqual(rc, 3)
        self.assertIn("unexpected RuntimeError: boom", err.getvalue())
        self.assertEqual(len(aborted), 1, "the started upload is aborted")

    def test_an_etag_with_xml_special_characters_is_escaped_in_the_complete_body(self):
        self.stub.etag_suffix = "&<x>"
        path = self.archive(41)
        res = self.run_put(path)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(self.stub.objects[KEY]["bytes"], path.read_bytes())

    def test_an_answer_sent_while_the_part_is_still_going_up_is_read_not_lost(self):
        # R2 answers 403 for a bad signature or clock and closes without reading the body: the client's send
        # then breaks. The 403 is the cause and must be reported as such, not as a network error or retried.
        srv = socket.socket()
        srv.bind(("127.0.0.1", 0))
        srv.listen(1)
        accepted = []

        def serve():
            conn, _ = srv.accept()
            accepted.append(conn.recv(4096))
            body = xml_error("RequestTimeTooSkewed", "The difference between the request time and the current time is too large")
            conn.sendall(b"HTTP/1.1 403 Forbidden\r\nContent-Length: %d\r\nConnection: close\r\n\r\n" % len(body) + body)
            conn.close()

        threading.Thread(target=serve, daemon=True).start()
        self.addCleanup(srv.close)
        r2 = r2put.R2(f"http://127.0.0.1:{srv.getsockname()[1]}", BUCKET, STUB_ID, TOKEN)
        status, _, body = r2.request("PUT", KEY, {"partNumber": "1", "uploadId": "x"}, b"x" * (200 * MIB))
        self.assertEqual(status, 403)
        self.assertIn(b"RequestTimeTooSkewed", body)

    def test_plain_http_off_loopback_is_refused_before_any_request(self):
        res = self.run_put(self.archive(41), endpoint="http://example.com")
        self.assertEqual(res.returncode, 2)
        self.assertIn("must be https", res.stderr)
        self.assertEqual(self.stub.requests, [])

    def test_an_endpoint_with_a_user_in_it_is_refused(self):
        res = self.run_put(self.archive(41), endpoint="https://user:pw@example.com")
        self.assertEqual(res.returncode, 2)
        self.assertIn("must not carry a user", res.stderr)
        self.assertNotIn("pw", res.stderr.replace("password", ""))

    def test_a_part_size_outside_the_r2_bounds_is_refused(self):
        for size in (MIB, 2 * 1024 * MIB):
            res = self.run_put(self.archive(41), part_size=size)
            self.assertEqual(res.returncode, 2, size)
            self.assertIn("--part-size must be between", res.stderr)
        self.assertEqual(self.stub.requests, [])

    def test_a_missing_file_is_a_bad_invocation(self):
        res = self.run_put(self.dir / "nothing.tar")
        self.assertEqual(res.returncode, 2)
        self.assertIn("--file is not a file", res.stderr)
        self.assertEqual(self.stub.requests, [])

    def test_a_file_that_needs_over_ten_thousand_parts_is_refused_before_any_request(self):
        path = self.dir / "huge.tar"
        with open(path, "wb") as f:
            f.truncate(10000 * 5 * MIB + 1)  # sparse
        res = self.run_put(path)
        self.assertEqual(res.returncode, 1)
        self.assertIn("10001 parts", res.stderr)
        self.assertEqual(self.stub.requests, [])

    def test_the_token_id_must_be_32_hex(self):
        res = self.run_put(self.archive(41), token_id="not-an-id")
        self.assertEqual(res.returncode, 2)
        self.assertEqual(self.stub.requests, [])



class MultipartGetTest(unittest.TestCase):
    def setUp(self):
        self.stub = Stub()
        threading.Thread(target=self.stub.serve_forever, daemon=True).start()
        self.addCleanup(self.stub.server_close)
        self.addCleanup(self.stub.shutdown)
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.dir = Path(self.tmp.name)

    def env(self, token=TOKEN, token_id=STUB_ID):
        return {"PATH": os.environ.get("PATH", ""), "R2_TOKEN_ID": token_id, "CLOUDFLARE_API_TOKEN": token}

    def run_get(self, endpoint, *, key=KEY, dest_name="out.bin", token=TOKEN, token_id=STUB_ID):
        dest = self.dir / dest_name
        res = subprocess.run(
            [sys.executable, "-I", str(SCRIPT), "--get",
             "--endpoint", endpoint, "--bucket", BUCKET, "--key", key, "--file", str(dest)],
            env=self.env(token, token_id), text=True, capture_output=True, check=False, timeout=120,
        )
        return res, dest

    def serve_raw(self, raw_responses):
        srv = socket.socket()
        srv.bind(("127.0.0.1", 0))
        srv.listen(8)
        self.addCleanup(srv.close)
        port = srv.getsockname()[1]

        def serve():
            for raw in raw_responses:
                try:
                    conn, _ = srv.accept()
                except OSError:
                    break
                with conn:
                    conn.settimeout(2)
                    try:
                        conn.recv(8192)
                    except OSError:
                        pass
                    conn.sendall(raw)

        threading.Thread(target=serve, daemon=True).start()
        return f"http://127.0.0.1:{port}"

    def call_get_fast(self, raw_responses, dest_name="out.bin"):
        endpoint = self.serve_raw(raw_responses)
        dest = self.dir / dest_name
        r2 = r2put.R2(endpoint, BUCKET, STUB_ID, TOKEN)
        delays = (0,) * max(0, len(raw_responses) - 1)
        with mock.patch.object(r2put, "RETRY_DELAYS", delays):
            try:
                r2put.get(r2, KEY, str(dest))
                return 0, "", dest
            except r2put.NotFound as exc:
                return 4, str(exc), dest
            except r2put.Unavailable as exc:
                return 3, str(exc), dest
            except r2put.Failed as exc:
                return 1, str(exc), dest

    def test_put_then_get_roundtrip_and_special_key_bytes_match(self):
        key = "stable/rpm/x86_64/a b+c \u00e9.rpm"
        payload = (b"0123456789abcdef" * 8192) + b"TAIL"
        src = self.dir / "src.rpm"
        src.write_bytes(payload)
        put_res = subprocess.run(
            [sys.executable, "-I", str(SCRIPT), "--endpoint", self.stub.endpoint, "--bucket", BUCKET,
             "--key", key, "--file", str(src), "--content-type", "application/x-rpm",
             "--cache-control", "public, max-age=31536000, immutable", "--part-size", str(5 * MIB)],
            env=self.env(), text=True, capture_output=True, check=False, timeout=120,
        )
        self.assertEqual(put_res.returncode, 0, put_res.stderr)
        get_res, dest = self.run_get(self.stub.endpoint, key=key, dest_name="roundtrip.rpm")
        self.assertEqual(get_res.returncode, 0, get_res.stderr)
        self.assertEqual(dest.read_bytes(), payload)

    def test_stub_missing_key_returns_4(self):
        res, dest = self.run_get(self.stub.endpoint, key="stable/rpm/x86_64/absent.rpm")
        self.assertEqual(res.returncode, 4, res.stderr)
        self.assertIn("multipart-object-put: NoSuchKey: stable/rpm/x86_64/absent.rpm", res.stderr)
        self.assertFalse(dest.exists())

    def test_404_nosuchkey_xml_variants_return_4(self):
        for body in (
            b"<Error><Code>NoSuchKey</Code><Message>The specified key does not exist.</Message></Error>",
            b'<?xml version="1.0"?><Error xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Code>NoSuchKey</Code></Error>',
        ):
            raw = b"HTTP/1.1 404 Not Found\r\nContent-Length: %d\r\nConnection: close\r\n\r\n" % len(body) + body
            res, dest = self.run_get(self.serve_raw([raw]))
            self.assertEqual(res.returncode, 4, (body, res.stderr))
            self.assertFalse(dest.exists())

    def test_non_nosuchkey_404_and_403_return_1_without_absent_marker(self):
        cases = (
            (404, b"<Error><Code>NoSuchBucket</Code><Message>The specified bucket does not exist.</Message></Error>"),
            (404, b"<html><body>404 Not Found</body></html>"),
            (404, b""),
            (404, b"<!DOCTYPE foo><Error><Code>NoSuchKey</Code></Error>"),
            (404, '<?xml version="1.0"?><!DOCTYPE x [<!ENTITY k "NoSuchKey">]><Error><Code>&k;</Code></Error>'.encode("utf-16")),
            (404, b'<e:Error xmlns:e="urn:example:fake"><e:Code>NoSuchKey</e:Code></e:Error>'),
            (403, b"<Error><Code>InvalidAccessKeyId</Code><Message>The AWS Access Key Id you provided does not exist.</Message></Error>"),
            (403, b"<Error><Code>AccessDenied</Code><Message>NoSuchKey</Message></Error>"),
        )
        for status, body in cases:
            raw = b"HTTP/1.1 %d Err\r\nContent-Length: %d\r\nConnection: close\r\n\r\n" % (status, len(body)) + body
            res, dest = self.run_get(self.serve_raw([raw]))
            self.assertEqual(res.returncode, 1, (status, body, res.stderr))
            self.assertNotIn("NoSuchKey", res.stderr)
            self.assertNotIn("does not exist", res.stderr)
            self.assertFalse(dest.exists())

    def test_200_malformed_or_conflicting_content_length_fails_unavailable(self):
        bad_headers = (
            b"Content-Length: abc\r\n",
            b"Content-Length: -5\r\n",
            b"Content-Length: \r\n",
            b"Content-Length: 5\r\nContent-Length: 10\r\n",
            b"Content-Length: 5, 5\r\n",
            b"Content-Length: 5\r\nContent-Length: 5\r\n",
            b"Content-Length: 5\r\nTransfer-Encoding: chunked\r\n",
        )
        for hdr in bad_headers:
            raw = b"HTTP/1.1 200 OK\r\n" + hdr + b"Connection: close\r\n\r\nhello"
            rc, err, dest = self.call_get_fast([raw, raw], dest_name="badcl.bin")
            self.assertEqual(rc, 3, (hdr, err))
            self.assertFalse(dest.exists())
            self.assertEqual(list(self.dir.glob(".multipart-get.*")), [])

    def test_200_missing_framing_fails_unavailable(self):
        for hdr in (b"Connection: close\r\n", b"Transfer-Encoding: identity\r\nConnection: close\r\n"):
            raw = b"HTTP/1.1 200 OK\r\n" + hdr + b"\r\npartial"
            rc, err, dest = self.call_get_fast([raw, raw], dest_name="unframed.bin")
            self.assertEqual(rc, 3, (hdr, err))
            self.assertIn("unframed HTTP 200", err)
            self.assertFalse(dest.exists())
            self.assertEqual(list(self.dir.glob(".multipart-get.*")), [])

    def test_200_valid_chunked_succeeds_and_truncated_chunked_fails_unavailable(self):
        good = b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nhello\r\n6\r\n world\r\n0\r\n\r\n"
        res, dest = self.run_get(self.serve_raw([good]))
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(dest.read_bytes(), b"hello world")

        trunc = b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nhello\r\n"
        rc, err, bad_dest = self.call_get_fast([trunc, trunc], dest_name="trunc_chunked.bin")
        self.assertEqual(rc, 3, err)
        self.assertFalse(bad_dest.exists())
        self.assertEqual(list(self.dir.glob(".multipart-get.*")), [])

    def test_200_truncated_content_length_fails_unavailable(self):
        trunc = b"HTTP/1.1 200 OK\r\nContent-Length: 50\r\nConnection: close\r\n\r\nshort"
        rc, err, dest = self.call_get_fast([trunc, trunc], dest_name="trunc_cl.bin")
        self.assertEqual(rc, 3, err)
        self.assertIn("truncated S3 read", err)
        self.assertFalse(dest.exists())
        self.assertEqual(list(self.dir.glob(".multipart-get.*")), [])

    def test_transient_503_retries_and_succeeds(self):
        err_body = xml_error("ServiceUnavailable", "retry later")
        r503 = b"HTTP/1.1 503 Service Unavailable\r\nContent-Length: %d\r\nConnection: close\r\n\r\n" % len(err_body) + err_body
        r200 = b"HTTP/1.1 200 OK\r\nContent-Length: 5\r\nConnection: close\r\n\r\nhello"
        rc, err, dest = self.call_get_fast([r503, r200], dest_name="retried.bin")
        self.assertEqual(rc, 0, err)
        self.assertEqual(dest.read_bytes(), b"hello")

    def test_get_never_prints_token_or_its_hash(self):
        err_body = xml_error("AccessDenied", "Access Denied")
        r403 = b"HTTP/1.1 403 Forbidden\r\nContent-Length: %d\r\nConnection: close\r\n\r\n" % len(err_body) + err_body
        for endpoint in (self.stub.endpoint, self.serve_raw([r403]), "http://127.0.0.1:1"):
            res, _ = self.run_get(endpoint, key="stable/rpm/x86_64/absent.rpm", token="super-secret-get-token")
            out = res.stdout + res.stderr
            self.assertNotIn("super-secret-get-token", out)
            self.assertNotIn(hashlib.sha256(b"super-secret-get-token").hexdigest(), out)

    def test_endpoint_with_path_or_query_is_refused(self):
        for ep in (
            f"https://{STUB_ID}.r2.cloudflarestorage.com/extra",
            f"https://{STUB_ID}.r2.cloudflarestorage.com?x=1",
        ):
            res, _ = self.run_get(ep)
            self.assertEqual(res.returncode, 2, (ep, res.stderr))


if __name__ == "__main__":
    unittest.main(verbosity=2)
