#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""multipart-object-put.py — put or get one large object in R2 through the S3-compatible API.

`wrangler r2 object put` refuses any file over 300 MiB (wrangler 4, MAX_UPLOAD_SIZE_BYTES), and
distribution packages can exceed 300 MiB, so publish-package-repositories.sh transfers large objects
through this helper instead: uploads stream in parts and reads stream in chunks, each request signed
with AWS Signature V4 (standard library only; no SDK, no new tool).

The credentials are the ones that already write the bucket through wrangler: Cloudflare accepts an API
token on the S3 API when the access key id is the token's id and the secret access key is the SHA-256 of
its value. The caller looks the id up and passes it in R2_TOKEN_ID; the token is CLOUDFLARE_API_TOKEN.
Both travel in the environment, never in argv, and nothing here prints either.

Usage:
  Put: multipart-object-put.py --endpoint URL --bucket B --key K --file F --content-type T --cache-control C [--part-size BYTES]
  Get: multipart-object-put.py --get --endpoint URL --bucket B --key K --file DEST
Exit: 0 ok · 1 refused by R2 (a 4xx; a started upload is aborted) · 2 bad invocation · 3 R2 not
reachable or answering 5xx/408/429, truncated/unframed read, or an unexpected failure of this helper
(nothing is known about the object; a started upload is aborted) · 4 (--get only) confirmed HTTP 404
with S3 XML <Code>NoSuchKey</Code> · 143 killed by SIGTERM, 129 by SIGHUP (the upload is aborted).
"""
from __future__ import annotations

import argparse
import datetime
import hashlib
import hmac
import http.client
import os
import re
import signal
import sys
import tempfile
import time
import urllib.parse
import xml.etree.ElementTree as ET
from xml.sax.saxutils import escape

MIN_PART = 5 * 1024 * 1024  # R2: every part but the last is at least 5 MiB and all are the same size
DEFAULT_PART = 64 * 1024 * 1024
MAX_PART = 1024 * 1024 * 1024  # a part is held in memory
MAX_PARTS = 10000
CHUNK_SIZE = 65536
TRIES = 3  # per part or get: a transient 5xx or a dropped connection retries cleanly
RETRY_DELAYS = (1, 2)
REGION, SERVICE = "auto", "s3"
NETWORK = 599  # the status given to "no answer": a connection that failed before R2 replied
TRANSIENT_CODES = (b"InternalError", b"SlowDown", b"ServiceUnavailable", b"RequestTimeout")  # S3 errors worth a later rerun
UNRESERVED = "-_.~"
EMPTY_SHA256 = hashlib.sha256(b"").hexdigest()


class Failed(Exception):
    """R2 refused: a 4xx, or an answer that is not the one the protocol promises."""


class NotFound(Failed):
    """R2 confirmed HTTP 404 with strict S3 XML <Error><Code>NoSuchKey</Code></Error>."""


class Unavailable(Failed):
    """R2 did not answer, or answered 5xx, 408 or 429, or truncated/unframed 200: nothing is known."""


def transient(status: int) -> bool:
    return status >= 500 or status in (408, 429)


def refuse(status: int, what: str, body: bytes) -> Failed:
    return (Unavailable if transient(status) else Failed)(f"{what}: {why(status, body)}")


def usage(message: str) -> None:
    print(f"multipart-object-put: {message}", file=sys.stderr)
    sys.exit(2)


def _hmac(key: bytes, msg: str) -> bytes:
    return hmac.new(key, msg.encode(), hashlib.sha256).digest()


def sign(secret: str, method: str, path: str, query: str, headers: dict[str, str], payload_hash: str,
         amzdate: str, region: str = REGION, service: str = SERVICE) -> str:
    """The SigV4 signature (hex) of a request. path and query are already canonical; headers holds every
    header to sign, names in lower case."""
    names = sorted(headers)
    canonical = "\n".join([
        method, path, query,
        "".join(f"{n}:{' '.join(headers[n].split())}\n" for n in names),
        ";".join(names), payload_hash,
    ])
    day = amzdate[:8]
    to_sign = "\n".join([
        "AWS4-HMAC-SHA256", amzdate, f"{day}/{region}/{service}/aws4_request",
        hashlib.sha256(canonical.encode()).hexdigest(),
    ])
    k = _hmac(_hmac(_hmac(_hmac(("AWS4" + secret).encode(), day), region), service), "aws4_request")
    return hmac.new(k, to_sign.encode(), hashlib.sha256).hexdigest()


def why(status: int, body: bytes) -> str:
    """HTTP status plus the S3 error code and message, and nothing else of the response."""
    text = body.decode("utf-8", "replace")
    if status == NETWORK:
        return f"network error: {text[:200]}"
    code = re.search(r"<Code>([^<]{1,80})</Code>", text)
    msg = re.search(r"<Message>([^<]{1,200})</Message>", text)
    return f"HTTP {status}" + (f" {code.group(1)}" if code else "") + (f": {msg.group(1)}" if msg else "")


S3_XMLNS = "http://s3.amazonaws.com/doc/2006-03-01/"


def _s3_tag(tag: str, local: str) -> bool:
    return tag == local or tag == f"{{{S3_XMLNS}}}{local}"


def parse_s3_error_code(body: bytes) -> str | None:
    """Return <Code> from a strict UTF-8, DOCTYPE-free S3 <Error> XML document, else None."""
    if not body or b"\x00" in body:
        return None
    try:
        text = body.decode("utf-8")
    except UnicodeDecodeError:
        return None
    if "<!" in text:
        return None
    try:
        root = ET.fromstring(text)
    except ET.ParseError:
        return None
    if not _s3_tag(root.tag, "Error"):
        return None
    for child in root:
        if _s3_tag(child.tag, "Code") and child.text:
            code = child.text.strip()
            if re.fullmatch(r"[A-Za-z0-9._-]{1,80}", code):
                return code
            return None
    return None


def parse_get_framing(resp: http.client.HTTPResponse) -> tuple[str, int | None]:
    """Validate HTTP 200 framing strictly; reject ambiguous, malformed, or unframed answers."""
    cl_vals = resp.headers.get_all("content-length") or []
    te_vals = resp.headers.get_all("transfer-encoding") or []
    if cl_vals and te_vals:
        raise Unavailable("conflicting Content-Length and Transfer-Encoding headers")
    if cl_vals:
        if len(cl_vals) != 1:
            raise Unavailable("multiple Content-Length headers")
        raw = cl_vals[0].strip()
        if not re.fullmatch(r"[0-9]+", raw):
            raise Unavailable(f"malformed Content-Length header: {raw!r}")
        return "length", int(raw)
    if te_vals:
        tokens = [t.strip().lower() for v in te_vals for t in v.split(",") if t.strip()]
        if tokens == ["chunked"]:
            return "chunked", None
        raise Unavailable(f"unframed HTTP 200 Transfer-Encoding: {','.join(tokens) or '<empty>'}")
    raise Unavailable("unframed HTTP 200 without Content-Length or chunked Transfer-Encoding")


class R2:
    def __init__(self, endpoint: str, bucket: str, token_id: str, token: str) -> None:
        u = urllib.parse.urlsplit(endpoint)
        if u.scheme != "https" and not (u.scheme == "http" and u.hostname in ("127.0.0.1", "localhost", "::1")):
            raise ValueError("the endpoint must be https (plain http only on loopback)")
        if u.username or u.password:
            raise ValueError("the endpoint must not carry a user or password")
        if u.path not in ("", "/") or u.query or u.fragment:
            raise ValueError("the endpoint must not carry a path, query, or fragment")
        self.tls, self.host, self.bucket, self.token_id = u.scheme == "https", u.netloc, bucket, token_id
        self.secret = hashlib.sha256(token.encode()).hexdigest()

    def _prepare(self, method: str, key: str, query: dict[str, str], payload_hash: str,
                 extra: dict[str, str] | None = None) -> tuple[str, dict[str, str]]:
        path = "/" + urllib.parse.quote(f"{self.bucket}/{key}", safe="/" + UNRESERVED)
        canon_query = "&".join(sorted(
            f"{urllib.parse.quote(k, safe=UNRESERVED)}={urllib.parse.quote(v, safe=UNRESERVED)}" for k, v in query.items()))
        amzdate = datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%dT%H%M%SZ")
        headers = {"host": self.host, "x-amz-content-sha256": payload_hash, "x-amz-date": amzdate, **(extra or {})}
        signature = sign(self.secret, method, path, canon_query, headers, payload_hash, amzdate)
        signed = ";".join(sorted(h for h in headers if h != "authorization"))
        headers["authorization"] = (
            f"AWS4-HMAC-SHA256 Credential={self.token_id}/{amzdate[:8]}/{REGION}/{SERVICE}/aws4_request, "
            f"SignedHeaders={signed}, Signature={signature}")
        return path + ("?" + canon_query if canon_query else ""), headers

    def request(self, method: str, key: str, query: dict[str, str], body: bytes = b"",
                extra: dict[str, str] | None = None) -> tuple[int, dict[str, str], bytes]:
        target, headers = self._prepare(method, key, query, hashlib.sha256(body).hexdigest(), extra)
        conn = (http.client.HTTPSConnection if self.tls else http.client.HTTPConnection)(self.host, timeout=600)
        try:
            send_error = None
            try:
                conn.request(method, target, body=body, headers=headers)
            except OSError as exc:
                send_error = exc  # R2 may have answered (403 for a bad signature or clock) and closed mid-part
                if conn.sock is None:
                    raise  # never connected: there is no answer to read
            try:
                resp = conn.getresponse()
            except (OSError, http.client.HTTPException) as exc:
                raise send_error or exc  # with no answer, the send error is the cause
            return resp.status, {k.lower(): v for k, v in resp.getheaders()}, resp.read()
        finally:
            conn.close()

    def open_get(self, key: str) -> tuple[http.client.HTTPConnection, http.client.HTTPResponse]:
        target, headers = self._prepare("GET", key, {}, EMPTY_SHA256)
        conn = (http.client.HTTPSConnection if self.tls else http.client.HTTPConnection)(self.host, timeout=600)
        try:
            conn.request("GET", target, headers=headers)
            resp = conn.getresponse()
        except Exception:
            conn.close()
            raise
        return conn, resp


def upload_part(r2: R2, key: str, upload_id: str, number: int, data: bytes) -> str:
    for attempt in range(1, TRIES + 1):
        try:
            status, headers, body = r2.request("PUT", key, {"partNumber": str(number), "uploadId": upload_id}, data)
        except (OSError, http.client.HTTPException) as exc:
            status, headers, body = NETWORK, {}, f"{type(exc).__name__}: {exc}".encode()
        if status == 200 and headers.get("etag"):
            return headers["etag"]
        if not transient(status) or attempt == TRIES:  # a 4xx is the credentials or the request: trying again changes nothing
            raise refuse(status, f"part {number} failed after {attempt} attempt(s)", body)
        time.sleep(attempt)


def put(r2: R2, key: str, path: str, content_type: str, cache_control: str, part_size: int) -> None:
    size = os.path.getsize(path)
    count = -(-size // part_size)
    if count < 1:
        raise Failed("the file is empty")
    if count > MAX_PARTS:
        raise Failed(f"{count} parts of {part_size} bytes is over R2's {MAX_PARTS}-part limit: raise --part-size")
    status, _, body = r2.request("POST", key, {"uploads": ""},
                                 extra={"content-type": content_type, "cache-control": cache_control})
    found = re.search(rb"<UploadId>([^<]{1,1024})</UploadId>", body)
    if status != 200 or not found:
        raise refuse(status, "cannot start the upload", body)
    upload_id = found.group(1).decode()
    try:
        etags = []
        with open(path, "rb") as f:
            for number in range(1, count + 1):
                etags.append(upload_part(r2, key, upload_id, number, f.read(part_size)))
        listing = "".join(f"<Part><PartNumber>{n}</PartNumber><ETag>{escape(e)}</ETag></Part>" for n, e in enumerate(etags, 1))
        status, _, body = r2.request("POST", key, {"uploadId": upload_id},
                                     f"<CompleteMultipartUpload>{listing}</CompleteMultipartUpload>".encode(),
                                     {"content-type": "application/xml"})
        if status != 200:
            raise refuse(status, "cannot complete the upload", body)
        if re.search(rb"<Error[\s>]", body):  # S3 can answer 200 and carry the error in the body
            code = re.search(rb"<Code>([^<]{1,80})</Code>", body)
            raise (Unavailable if code and code.group(1) in TRANSIENT_CODES else Failed)(
                f"cannot complete the upload: {why(status, body)}")
    except BaseException:
        abort(r2, key, upload_id)
        raise


def get(r2: R2, key: str, dest: str) -> None:
    """Stream one object from R2 over S3 SigV4 into dest atomically, failing closed on any ambiguity."""
    dest_abs = os.path.abspath(dest)
    parent = os.path.dirname(dest_abs)
    attempts = len(RETRY_DELAYS) + 1
    for attempt in range(1, attempts + 1):
        tmp_path: str | None = None
        conn: http.client.HTTPConnection | None = None
        try:
            conn, resp = r2.open_get(key)
            if resp.status == 200:
                mode, expected_len = parse_get_framing(resp)
                fd, tmp_path = tempfile.mkstemp(prefix=".multipart-get.", dir=parent)
                written = 0
                try:
                    with os.fdopen(fd, "wb") as out:
                        while True:
                            chunk = resp.read(CHUNK_SIZE)
                            if not chunk:
                                break
                            out.write(chunk)
                            written += len(chunk)
                except http.client.IncompleteRead as exc:
                    raise Unavailable(f"truncated S3 read: {exc}") from exc
                if mode == "length" and written != expected_len:
                    raise Unavailable(f"truncated S3 read: got {written} of {expected_len} bytes")
                os.replace(tmp_path, dest_abs)
                tmp_path = None
                return
            body = resp.read(65536)
            code = parse_s3_error_code(body)
            if resp.status == 404 and code == "NoSuchKey":
                raise NotFound(f"NoSuchKey: {key}")
            if transient(resp.status):
                detail = f"HTTP {resp.status}" + (f" {code}" if code else "")
                raise Unavailable(f"get failed after {attempt} attempt(s): {detail}")
            # Non-NoSuchKey 4xx: never echo raw XML <Message>, which could contain misleading text.
            safe_code = code if (code and code != "NoSuchKey") else None
            detail = f"HTTP {resp.status}" + (f" {safe_code}" if safe_code else "")
            raise Failed(f"get refused: {detail}")
        except NotFound:
            raise
        except Unavailable:
            if attempt == attempts:
                raise
            delay = RETRY_DELAYS[attempt - 1]
            if delay > 0:
                time.sleep(delay)
        except (OSError, http.client.HTTPException) as exc:
            if attempt == attempts:
                raise Unavailable(
                    f"get failed after {attempt} attempt(s): {why(NETWORK, f'{type(exc).__name__}: {exc}'.encode())}"
                ) from exc
            delay = RETRY_DELAYS[attempt - 1]
            if delay > 0:
                time.sleep(delay)
        finally:
            if conn is not None:
                conn.close()
            if tmp_path is not None:
                try:
                    os.unlink(tmp_path)
                except OSError:
                    pass


def abort(r2: R2, key: str, upload_id: str) -> None:
    """Nothing is left billing in R2; if it cannot be aborted, say which upload."""
    try:
        status, _, _ = r2.request("DELETE", key, {"uploadId": upload_id})
        done = status in (200, 204, 404)  # 404: it is already gone
        problem = f"HTTP {status}"
    except (OSError, http.client.HTTPException) as exc:
        done, problem = False, type(exc).__name__
    if not done:
        print(f"multipart-object-put: could not abort upload {upload_id} ({problem}); R2 drops it after 7 days", file=sys.stderr)


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--get", action="store_true", help="Stream an object from R2 to --file instead of uploading.")
    for flag in ("endpoint", "bucket", "key", "file"):
        ap.add_argument("--" + flag, required=True)
    ap.add_argument("--content-type")
    ap.add_argument("--cache-control")
    ap.add_argument("--part-size", type=int, default=DEFAULT_PART)
    args = ap.parse_args()
    token_id, token = os.environ.get("R2_TOKEN_ID", ""), os.environ.get("CLOUDFLARE_API_TOKEN", "")
    if not re.fullmatch(r"[0-9a-f]{32}", token_id) or not token:
        usage("R2_TOKEN_ID (32 hex) and CLOUDFLARE_API_TOKEN are required in the environment")
    if args.get:
        dest_abs = os.path.abspath(args.file)
        if os.path.isdir(dest_abs) or not os.path.isdir(os.path.dirname(dest_abs)):
            usage(f"--file destination is not writable: {args.file}")
    else:
        if not args.content_type or not args.cache_control:
            usage("--content-type and --cache-control are required for upload")
        if not MIN_PART <= args.part_size <= MAX_PART:
            usage(f"--part-size must be between {MIN_PART} and {MAX_PART} bytes")
        if not os.path.isfile(args.file):
            usage(f"--file is not a file: {args.file}")
    for sig, status in ((signal.SIGTERM, 143), (signal.SIGHUP, 129)):  # so a killed run still aborts its upload
        signal.signal(sig, lambda *_, status=status: sys.exit(status))
    try:
        r2 = R2(args.endpoint, args.bucket, token_id, token)
        if args.get:
            get(r2, args.key, args.file)
            return 0
        put(r2, args.key, args.file, args.content_type, args.cache_control, args.part_size)
    except ValueError as exc:
        usage(str(exc))
    except NotFound:
        print(f"multipart-object-put: NoSuchKey: {args.key}", file=sys.stderr)
        return 4
    except Unavailable as exc:
        print(f"multipart-object-put: {args.key}: {exc}", file=sys.stderr)
        return 3
    except Failed as exc:
        print(f"multipart-object-put: {args.key}: {exc}", file=sys.stderr)
        return 1
    except (OSError, http.client.HTTPException) as exc:
        print(f"multipart-object-put: {args.key}: {why(NETWORK, f'{type(exc).__name__}: {exc}'.encode())}", file=sys.stderr)
        return 3
    except Exception as exc:  # a fault of this helper is not R2 refusing; the upload is already aborted
        print(f"multipart-object-put: {args.key}: unexpected {type(exc).__name__}: {exc}", file=sys.stderr)
        return 3
    print(f"multipart-object-put: stored {args.key}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
