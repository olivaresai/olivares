# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: Apache-2.0
"""TLS trust configuration tests for the Python client (ca_cert / ssl_context)."""

from __future__ import annotations

import json
import os
import pathlib
import shutil
import ssl
import subprocess
import sys
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib import error as urlerror

sys.path.insert(0, os.path.join(os.path.dirname(__file__), "..", "src"))

from olivares_client import Client  # noqa: E402
from olivares_client.licensed import Client as LicensedClient  # noqa: E402


def _generate_ca_and_server_cert(directory: pathlib.Path, prefix: str = "test") -> tuple[pathlib.Path, pathlib.Path, pathlib.Path]:
    """Generate a private CA and a 127.0.0.1 server certificate signed by it."""
    ca_key = directory / f"{prefix}-ca.key"
    ca_cert = directory / f"{prefix}-ca.pem"
    srv_key = directory / f"{prefix}-srv.key"
    srv_csr = directory / f"{prefix}-srv.csr"
    srv_cert = directory / f"{prefix}-srv.pem"
    ext_file = directory / f"{prefix}-ext.cnf"
    ext_file.write_text(
        "basicConstraints=CA:FALSE\n"
        "keyUsage=digitalSignature,keyEncipherment\n"
        "extendedKeyUsage=serverAuth\n"
        "subjectAltName=IP:127.0.0.1\n",
        encoding="utf-8",
    )
    subprocess.run(
        [
            "openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
            "-keyout", str(ca_key), "-out", str(ca_cert),
            "-days", "2", "-subj", f"/CN=Olivares Test CA {prefix}",
            "-addext", "basicConstraints=critical,CA:TRUE",
            "-addext", "keyUsage=critical,keyCertSign,cRLSign",
        ],
        check=True,
        capture_output=True,
    )
    subprocess.run(
        [
            "openssl", "req", "-newkey", "rsa:2048", "-nodes",
            "-keyout", str(srv_key), "-out", str(srv_csr),
            "-subj", "/CN=127.0.0.1",
        ],
        check=True,
        capture_output=True,
    )
    subprocess.run(
        [
            "openssl", "x509", "-req", "-in", str(srv_csr),
            "-CA", str(ca_cert), "-CAkey", str(ca_key), "-CAcreateserial",
            "-out", str(srv_cert), "-days", "2", "-extfile", str(ext_file),
        ],
        check=True,
        capture_output=True,
    )
    return ca_cert, srv_cert, srv_key


class _JSONHandler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        body = json.dumps({"version": "tls-ok"}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


class TLSConfigTests(unittest.TestCase):
    def test_conflicting_and_invalid_options_fail_closed(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = pathlib.Path(tmp)
            missing = tmp_path / "does-not-exist.pem"
            empty = tmp_path / "empty.pem"
            empty.write_text("", encoding="utf-8")
            garbage = tmp_path / "garbage.pem"
            garbage.write_text("not a PEM certificate\n", encoding="utf-8")
            ctx = ssl.create_default_context()

            with self.assertRaises(ValueError):
                Client("https://127.0.0.1:8443", ca_cert=str(empty), ssl_context=ctx)
            with self.assertRaises(ValueError):
                Client("https://127.0.0.1:8443", verify=False, ca_cert=str(empty))
            with self.assertRaises(ValueError):
                Client("https://127.0.0.1:8443", verify=False, ssl_context=ctx)
            with self.assertRaises(TypeError):
                Client("https://127.0.0.1:8443", ssl_context="not-an-ssl-context")  # type: ignore[arg-type]
            with self.assertRaises(ValueError):
                Client("https://127.0.0.1:8443", ca_cert="   ")
            with self.assertRaises(ValueError):
                Client("https://127.0.0.1:8443", ca_cert=b"/tmp/ca.pem")  # type: ignore[arg-type]
            with self.assertRaises(FileNotFoundError):
                Client("https://127.0.0.1:8443", ca_cert=missing)
            with self.assertRaises(IsADirectoryError):
                Client("https://127.0.0.1:8443", ca_cert=tmp_path)
            with self.assertRaises((ssl.SSLError, ValueError)):
                Client("https://127.0.0.1:8443", ca_cert=empty)
            with self.assertRaises((ssl.SSLError, ValueError)):
                Client("https://127.0.0.1:8443", ca_cert=garbage)

    @unittest.skipUnless(shutil.which("openssl"), "openssl binary required for local TLS handshake test")
    def test_private_ca_cert_and_ssl_context_verify_real_tls_server(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = pathlib.Path(tmp)
            ca_cert, srv_cert, srv_key = _generate_ca_and_server_cert(tmp_path, "primary")
            other_ca, _, _ = _generate_ca_and_server_cert(tmp_path, "other")

            server_ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            server_ctx.load_cert_chain(certfile=str(srv_cert), keyfile=str(srv_key))
            server = ThreadingHTTPServer(("127.0.0.1", 0), _JSONHandler)
            server.socket = server_ctx.wrap_socket(server.socket, server_side=True)
            thread = threading.Thread(target=server.serve_forever, kwargs={"poll_interval": 0.01})
            thread.start()

            def stop():
                server.shutdown()
                server.server_close()
                thread.join(timeout=2)

            self.addCleanup(stop)
            endpoint = f"https://127.0.0.1:{server.server_port}"

            # Default trust store rejects the private CA.
            with self.assertRaises(urlerror.URLError):
                Client(endpoint, timeout=2).get_v1_server_info()

            # A different private CA is also rejected.
            with self.assertRaises(urlerror.URLError):
                Client(endpoint, ca_cert=other_ca, timeout=2).get_v1_server_info()

            # Explicit ca_cert accepts both str and pathlib.Path with full verification.
            c_str = Client(endpoint, ca_cert=str(ca_cert), timeout=2)
            self.assertEqual(c_str.get_v1_server_info(), {"version": "tls-ok"})
            self.assertIsNotNone(c_str._ssl_ctx)
            self.assertEqual(c_str._ssl_ctx.verify_mode, ssl.CERT_REQUIRED)
            self.assertTrue(c_str._ssl_ctx.check_hostname)

            c_path = Client(endpoint, ca_cert=ca_cert, timeout=2)
            self.assertEqual(c_path.get_v1_server_info(), {"version": "tls-ok"})

            # Custom ssl_context works identically on both Community and Licensed clients.
            custom_ctx = ssl.create_default_context(cafile=str(ca_cert))
            self.assertEqual(
                Client(endpoint, ssl_context=custom_ctx, timeout=2).get_v1_server_info(),
                {"version": "tls-ok"},
            )
            self.assertEqual(
                LicensedClient(endpoint, ca_cert=ca_cert, timeout=2).get_v1_server_info(),
                {"version": "tls-ok"},
            )

            # Escape hatch verify=False remains available when explicitly requested.
            self.assertEqual(
                Client(endpoint, verify=False, timeout=2).get_v1_server_info(),
                {"version": "tls-ok"},
            )


if __name__ == "__main__":
    unittest.main()
