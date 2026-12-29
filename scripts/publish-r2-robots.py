#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Publish explicit robots.txt objects to an R2 bucket with byte-for-byte readback verification.

Pass the target bucket name via --bucket (or R2_BUCKET) and the source robots.txt via --file.
Credentials are read solely from CLOUDFLARE_API_TOKEN and CLOUDFLARE_ACCOUNT_ID in the
environment (never passed on argv, never printed). Redirects are refused so the bearer token
is never forwarded to another host.

Dry-run is the default unless --apply or --check-only is passed.
"""
from __future__ import annotations

import argparse
import hashlib
import http.server
import os
import re
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

DEFAULT_API = "https://api.cloudflare.com/client/v4"
BUCKET_NAME_RE = re.compile(r"^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$")
TOKEN_RE = re.compile(r"[\x21-\x7e]+")
OBJECT_KEY = "robots.txt"
CONTENT_TYPE = "text/plain; charset=utf-8"
CACHE_CONTROL = "public, max-age=3600"


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):  # type: ignore[override]
        raise Refused(f"refusing HTTP {code} redirect to avoid forwarding credentials")


_OPENER = urllib.request.build_opener(_NoRedirect)


class Refused(Exception):
    """Contract or verification failure (exit 1)."""


class Blind(Exception):
    """Missing credential, bad input, or unreachable endpoint (exit 2)."""


def is_loopback(url: str) -> bool:
    return re.fullmatch(r"http://(127\.0\.0\.1|\[::1\]):[1-9][0-9]{0,4}(/.*)?", url) is not None


def loopback_override_allowed() -> bool:
    if os.environ.get("OLIVARES_R2_ALLOW_LOOPBACK_TEST_ENDPOINT") != "1":
        return False
    if os.environ.get("GITHUB_ACTIONS") == "true":
        raise Blind("OLIVARES_R2_ALLOW_LOOPBACK_TEST_ENDPOINT=1 is refused inside GitHub Actions")
    return True


def validate_robots_bytes(path: Path) -> bytes:
    if not path.is_file() or path.is_symlink():
        raise Blind(f"--file must be an existing regular file: {path}")
    data = path.read_bytes()
    try:
        text = data.decode("utf-8", "strict")
    except UnicodeError as exc:
        raise Refused(f"{path} is not valid UTF-8: {exc}") from None
    if "User-agent: *" not in text or "Allow: /" not in text:
        raise Refused(f"{path} lacks required 'User-agent: *' / 'Allow: /' directives")
    if "Content-Signal:" in text:
        raise Refused(f"{path} contains Cloudflare Content-Signal boilerplate")
    return data


def r2_call(base_url: str, token: str, method: str, data: bytes | None = None, headers: dict[str, str] | None = None) -> tuple[int, bytes]:
    last = ""
    url = f"{base_url}/objects/{urllib.parse.quote(OBJECT_KEY, safe='')}"
    for attempt in range(3):
        req = urllib.request.Request(
            url,
            data=data,
            method=method,
            headers={"Authorization": f"Bearer {token}", **(headers or {})},
        )
        try:
            with _OPENER.open(req, timeout=60) as resp:
                return resp.status, resp.read()
        except Refused:
            raise
        except urllib.error.HTTPError as err:
            body = err.read()
            if err.code < 500 and err.code != 429:
                return err.code, body
            last = f"HTTP {err.code}"
        except (urllib.error.URLError, OSError) as err:
            last = str(getattr(err, "reason", err))
        time.sleep(2 * (attempt + 1))
    raise Blind(f"R2 {method} {OBJECT_KEY} did not answer: {last}")


def verify_public_url(public_url: str, expected: bytes) -> None:
    if not public_url.startswith("https://") and not (loopback_override_allowed() and is_loopback(public_url)):
        raise Blind("--public-url must be an https:// URL")
    req = urllib.request.Request(public_url, method="GET", headers={"User-Agent": "olivares-robots-check/1.0"})
    try:
        with _OPENER.open(req, timeout=30) as resp:
            body = resp.read()
            ctype = resp.headers.get("Content-Type", "")
            if resp.status != 200:
                raise Refused(f"public {public_url} returned HTTP {resp.status}")
            if ctype and not ctype.lower().startswith("text/plain"):
                raise Refused(f"public {public_url} returned Content-Type {ctype!r}, expected text/plain")
            if body != expected:
                raise Refused(f"public {public_url} body does not match published bytes")
    except Refused:
        raise
    except (urllib.error.URLError, OSError) as err:
        raise Blind(f"public {public_url} check failed: {getattr(err, 'reason', err)}") from None
    print(f"publish-r2-robots: VERIFIED public {public_url} ({len(expected)} bytes exact match)")


def publish_one(bucket: str, path: Path, apply: bool, public_url: str | None = None, check_only: bool = False) -> None:
    if check_only and apply:
        raise Blind("--apply and --check-only cannot be combined")
    if public_url and not (apply or check_only):
        raise Blind("--public-url requires --apply or --check-only")
    if check_only:
        if not public_url:
            raise Blind("--check-only requires --public-url")
        data = validate_robots_bytes(path)
        verify_public_url(public_url, data)
        return
    if not BUCKET_NAME_RE.fullmatch(bucket):
        raise Refused(f"--bucket must be a valid lowercase R2 bucket name (got {bucket!r})")
    data = validate_robots_bytes(path)
    digest = hashlib.sha256(data).hexdigest()
    print(f"publish-r2-robots: plan bucket={bucket} key={OBJECT_KEY} bytes={len(data)} sha256={digest}")
    if not apply:
        print(f"publish-r2-robots: DRY-RUN ({bucket}/{OBJECT_KEY}) - 0 R2 objects written")
        return

    token = os.environ.get("CLOUDFLARE_API_TOKEN", "")
    account = os.environ.get("CLOUDFLARE_ACCOUNT_ID", "").strip()
    if not token:
        raise Blind("CLOUDFLARE_API_TOKEN is absent")
    if not TOKEN_RE.fullmatch(token):
        raise Blind("CLOUDFLARE_API_TOKEN holds a space, a line break or another character a token cannot have")
    if not re.fullmatch(r"[0-9a-f]{32}", account):
        raise Blind("CLOUDFLARE_ACCOUNT_ID is absent or is not 32 lowercase hexadecimal characters")
    api = os.environ.get("OLIVARES_CF_API_URL", DEFAULT_API).rstrip("/")
    if api != DEFAULT_API and not (loopback_override_allowed() and is_loopback(api)):
        raise Blind("OLIVARES_CF_API_URL override requires loopback and OLIVARES_R2_ALLOW_LOOPBACK_TEST_ENDPOINT=1")

    base_url = f"{api}/accounts/{account}/r2/buckets/{urllib.parse.quote(bucket, safe='')}"
    status, _ = r2_call(
        base_url,
        token,
        "PUT",
        data=data,
        headers={"Content-Type": CONTENT_TYPE, "Cache-Control": CACHE_CONTROL},
    )
    if status != 200:
        raise Refused(f"R2 PUT {bucket}/{OBJECT_KEY} returned HTTP {status}")
    status, back = r2_call(base_url, token, "GET")
    if status != 200:
        raise Blind(f"R2 GET {bucket}/{OBJECT_KEY} returned HTTP {status} after PUT")
    if back != data:
        raise Refused(f"R2 readback mismatch on {bucket}/{OBJECT_KEY}")
    print(f"publish-r2-robots: PUBLISHED {bucket}/{OBJECT_KEY} ({len(data)} bytes, read back verified)")
    if public_url:
        verify_public_url(public_url, data)


def run_self_check(script_dir: Path) -> int:
    repo_root = script_dir.parent
    packages_file = repo_root / "packaging" / "r2" / "packages.robots.txt"
    if not packages_file.is_file():
        packages_file = script_dir / "packages.robots.txt"
    validate_robots_bytes(packages_file)

    downloads_candidates = (
        repo_root / "packaging" / "r2" / "downloads.robots.txt",
        script_dir / "downloads.robots.txt",
    )
    downloads_existing = next((p for p in downloads_candidates if p.is_file()), None)

    account = "0" * 31 + "1"
    store: dict[tuple[str, str], tuple[bytes, str, str]] = {}

    class Handler(http.server.BaseHTTPRequestHandler):
        def log_message(self, *args: object) -> None:
            pass

        def do_PUT(self) -> None:
            if "/buckets/redirect-test/" in self.path:
                self.send_response(307)
                self.send_header("Location", "https://example.invalid/steal")
                self.end_headers()
                return
            m = re.fullmatch(rf"/client/v4/accounts/{account}/r2/buckets/([^/]+)/objects/([^/]+)", self.path)
            if self.headers.get("Authorization") != "Bearer stub-token" or not m:
                self.send_response(403)
                self.end_headers()
                return
            length = int(self.headers.get("Content-Length", "0"))
            store[(m.group(1), urllib.parse.unquote(m.group(2)))] = (
                self.rfile.read(length),
                self.headers.get("Content-Type", ""),
                self.headers.get("Cache-Control", ""),
            )
            self.send_response(200)
            self.end_headers()
            self.wfile.write(b'{"success":true}')

        def do_GET(self) -> None:
            if self.path == "/public/pkg/robots.txt":
                body = store[("stub-packages", OBJECT_KEY)][0]
                self.send_response(200)
                self.send_header("Content-Type", CONTENT_TYPE)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)
                return
            m = re.fullmatch(rf"/client/v4/accounts/{account}/r2/buckets/([^/]+)/objects/([^/]+)", self.path)
            key = (m.group(1), urllib.parse.unquote(m.group(2))) if m else ("", "")
            if self.headers.get("Authorization") != "Bearer stub-token" or key not in store:
                self.send_response(404)
                self.end_headers()
                return
            body = store[key][0]
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    prev_env = os.environ.copy()
    with tempfile.TemporaryDirectory(prefix="r2-robots-check-") as td:
        downloads_file = downloads_existing or (Path(td) / "downloads.robots.txt")
        if downloads_existing is None:
            downloads_file.write_text("User-agent: *\nAllow: /\nDisallow: /*.iso\n", encoding="utf-8")
        validate_robots_bytes(downloads_file)
        try:
            publish_one("stub-packages", packages_file, apply=False)
            publish_one("stub-downloads", downloads_file, apply=False)
            if store:
                raise Refused("dry-run wrote to stub R2")
            os.environ.pop("GITHUB_ACTIONS", None)
            os.environ["CLOUDFLARE_ACCOUNT_ID"] = account
            base = f"http://127.0.0.1:{server.server_address[1]}"
            os.environ["OLIVARES_CF_API_URL"] = f"{base}/client/v4"
            os.environ["OLIVARES_R2_ALLOW_LOOPBACK_TEST_ENDPOINT"] = "1"
            for bad_token in ("FAKETOK123\n", "FAKE\nTOK123", "FAKE TOK123"):
                os.environ["CLOUDFLARE_API_TOKEN"] = bad_token
                try:
                    publish_one("stub-packages", packages_file, apply=True)
                    raise RuntimeError("malformed token was not refused")
                except Blind as err:
                    if "FAKE" in str(err) or "TOK123" in str(err):
                        raise Refused("malformed token value leaked into error text") from None
            os.environ["CLOUDFLARE_API_TOKEN"] = "stub-token"
            try:
                publish_one("redirect-test", packages_file, apply=True)
                raise RuntimeError("redirect was not refused")
            except Refused as err:
                if "redirect" not in str(err):
                    raise
            publish_one("stub-packages", packages_file, apply=True, public_url=f"{base}/public/pkg/robots.txt")
            publish_one("", packages_file, apply=False, public_url=f"{base}/public/pkg/robots.txt", check_only=True)
            publish_one("stub-downloads", downloads_file, apply=True)
            for bucket, path in (("stub-packages", packages_file), ("stub-downloads", downloads_file)):
                got = store.get((bucket, OBJECT_KEY))
                if got != (path.read_bytes(), CONTENT_TYPE, CACHE_CONTROL):
                    raise Refused(f"self-check stored tuple mismatch for {bucket}")
            print("publish-r2-robots: SELF-CHECK PASS")
            return 0
        finally:
            os.environ.clear()
            os.environ.update(prev_env)
            server.shutdown()


def main(argv: list[str]) -> int:
    script_dir = Path(__file__).resolve().parent
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--bucket", default=os.environ.get("R2_BUCKET", ""), help="Target R2 bucket (or R2_BUCKET env)")
    parser.add_argument("--file", type=Path, help="Path to robots.txt source file")
    parser.add_argument("--public-url", help="Optional public robots.txt URL to verify byte-for-byte")
    parser.add_argument("--apply", action="store_true", help="Perform live R2 PUT + GET readback (default is dry-run)")
    parser.add_argument("--check-only", action="store_true", help="Verify --public-url against --file without writing to R2")
    parser.add_argument("--self-check", action="store_true", help="Run offline loopback stub verification")
    args = parser.parse_args(argv)
    try:
        if args.self_check:
            return run_self_check(script_dir)
        if args.check_only:
            if not args.file or not args.public_url:
                raise Blind("--check-only requires both --file and --public-url")
            publish_one("", args.file, apply=False, public_url=args.public_url, check_only=True)
            return 0
        if not args.bucket or not args.file:
            raise Blind("pass --self-check, --check-only, or both --bucket (or R2_BUCKET) and --file")
        publish_one(args.bucket, args.file, args.apply, public_url=args.public_url)
        return 0
    except Refused as err:
        print(f"publish-r2-robots: FINDING - {err}", file=sys.stderr)
        return 1
    except Blind as err:
        print(f"publish-r2-robots: COULD NOT LOOK - {err}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
