#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Read the license e-mail of a TEST purchase from the sandbox Worker's own outbox (sandbox D1, table dodo_delivery_outbox).

    JOURNEY_BUYER_EMAIL=<buyer address> JOURNEY_SINCE=<ISO time> \\
    JOURNEY_EMAIL_OUT=<file> JOURNEY_KEY_OUT=<file> \\
    CLOUDFLARE_API_TOKEN_FILE=<file> CLOUDFLARE_ACCOUNT_ID_FILE=<file> \\
    CLOUDFLARE_D1_DATABASE_ID_FILE=<file> \\
      python3 -I scripts/purchase-journey/email-from-outbox.py

It takes the newest outbox row for that recipient created at or after JOURNEY_SINCE, and writes
  JOURNEY_EMAIL_OUT  the e-mail's text part, as received and unredacted (it holds the download token), mode 600
                     (default ./license-email.txt: journey-lab.sh reads it as JOURNEY_EMAIL)
  JOURNEY_KEY_OUT    the attached olivares-license.key, decoded, mode 600
                     (default ./olivares-license.key: journey-lab.sh reads it as JOURNEY_KEY)
It prints only the masked address, the first 8 characters of the payment id, the relay state and sent_at.

Credentials are read in-process from the three files whose paths the environment names: a Cloudflare API token with
D1 read, the account id, and the sandbox license database id. Nothing secret is read from, or printed to, argv; the script takes no arguments.
JOURNEY_D1_BASE_URL exists for tests only and is refused unless it is a loopback address.

Exit 0 the files are written; 1 the outbox row failed terminally, lacks the key, or D1 did not answer;
2 bad input; 3 no row yet, or the row is not sent yet (nothing is written: retry).
"""
import base64
import datetime
import json
import os
import re
import sys
import urllib.error
import urllib.parse
import urllib.request

API = "https://api.cloudflare.com"
SQL = ("SELECT payment_id, recipient, relay_state, created_at, sent_at, request_body FROM dodo_delivery_outbox "
       "WHERE channel = 'license_email' AND lower(recipient) = ?1 AND created_at >= ?2 ORDER BY created_at DESC LIMIT 1")


def bad(msg):
    sys.stderr.write("email-from-outbox: " + msg + "\n")
    sys.exit(2)


def fail(msg):
    sys.stderr.write("email-from-outbox: " + msg + "\n")
    sys.exit(1)


def read_secret(var, what):
    path = os.environ.get(var, "")
    if not path:
        bad(f"{var} (a file holding the {what}) is required")
    try:
        with open(path, encoding="utf-8") as f:
            value = f.read().strip()
    except OSError as e:
        bad(f"{var}: cannot read the file ({e.strerror})")
    if not value:
        bad(f"{var}: the file is empty")
    return value


def since_time():
    raw = os.environ.get("JOURNEY_SINCE", "")
    if not raw:
        bad("JOURNEY_SINCE (an ISO time, e.g. 2026-11-15T21:30:00Z) is required")
    try:
        t = datetime.datetime.fromisoformat(raw.replace("Z", "+00:00"))
    except ValueError:
        bad("JOURNEY_SINCE is not an ISO time")
    if t.tzinfo is None:
        t = t.replace(tzinfo=datetime.timezone.utc)
    t = t.astimezone(datetime.timezone.utc)
    return t.strftime("%Y-%m-%dT%H:%M:%S.") + f"{t.microsecond // 1000:03d}Z"  # the outbox's created_at format


def base_url():
    override = os.environ.get("JOURNEY_D1_BASE_URL", "")
    if not override:
        return API
    u = urllib.parse.urlparse(override)
    if u.scheme != "http" or u.hostname not in ("127.0.0.1", "localhost", "::1"):
        bad("JOURNEY_D1_BASE_URL must be a loopback http address (a test stub); the Cloudflare token is never sent elsewhere")
    return override.rstrip("/")


def mask(addr):
    local, _, domain = addr.partition("@")
    return local[:1] + "***@" + domain


def write_secret_file(path, data):
    """Create (or truncate) path with mode 600 and write data; never wider, even over an older file."""
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    try:
        os.fchmod(fd, 0o600)
        with os.fdopen(fd, "wb") as f:
            fd = -1
            f.write(data)
    finally:
        if fd != -1:
            os.close(fd)


def main():
    if len(sys.argv) > 1:
        bad("no arguments: inputs are environment variables and files (nothing secret in argv)")
    buyer = os.environ.get("JOURNEY_BUYER_EMAIL", "").strip().lower()
    if not re.fullmatch(r"[^@\s]+@[^@\s]+\.[^@\s]+", buyer):
        bad("JOURNEY_BUYER_EMAIL (the buyer's address) is required")
    since = since_time()
    email_out = os.environ.get("JOURNEY_EMAIL_OUT") or "license-email.txt"
    key_out = os.environ.get("JOURNEY_KEY_OUT") or "olivares-license.key"
    token = read_secret("CLOUDFLARE_API_TOKEN_FILE", "Cloudflare API token with D1 read")
    account = read_secret("CLOUDFLARE_ACCOUNT_ID_FILE", "Cloudflare account id")
    if not re.fullmatch(r"[0-9a-f]{32}", account):
        bad("CLOUDFLARE_ACCOUNT_ID_FILE does not hold a 32-character account id")
    database = read_secret("CLOUDFLARE_D1_DATABASE_ID_FILE", "id of the sandbox license database")
    if not re.fullmatch(r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}", database):
        bad("CLOUDFLARE_D1_DATABASE_ID_FILE does not hold a database id (a lower-case UUID)")
    url = f"{base_url()}/client/v4/accounts/{account}/d1/database/{database}/query"

    req = urllib.request.Request(url, method="POST", data=json.dumps({"sql": SQL, "params": [buyer, since]}).encode(),
                                 headers={"Authorization": "Bearer " + token, "Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            answer = json.load(resp)
    except urllib.error.HTTPError as e:
        fail(f"D1 answered HTTP {e.code}")  # the body can echo credentials: never printed
    except (urllib.error.URLError, OSError, ValueError):
        fail("D1 did not answer")
    try:
        if not answer.get("success"):
            raise KeyError
        rows = answer["result"][0]["results"]
    except (KeyError, IndexError, TypeError, AttributeError):
        fail("D1 answered without a result")
    if not rows:
        sys.stderr.write(f"email-from-outbox: no outbox row for {mask(buyer)} since {since} yet\n")
        return 3

    row = rows[0]
    state = row.get("relay_state") or "?"
    print(f"outbox {mask(row.get('recipient') or buyer)} payment {str(row.get('payment_id') or '')[:8]}… relay_state {state} sent_at {row.get('sent_at') or '-'}")
    if state == "failed_terminal":
        fail("the outbox row failed terminally: the e-mail was not sent")
    if state != "sent":
        sys.stderr.write(f"email-from-outbox: the row is {state}, not sent yet\n")
        return 3
    try:
        body = json.loads(row["request_body"])
        text = body["text"]
    except (KeyError, TypeError, ValueError):
        fail("the outbox row holds no e-mail text part")
    key = next((a for a in body.get("attachments") or [] if a.get("filename") == "olivares-license.key"), None)
    try:
        key_bytes = base64.b64decode(key["content"], validate=True)
    except (TypeError, KeyError, ValueError):
        fail("the outbox row has no olivares-license.key attachment")
    write_secret_file(email_out, text.encode("utf-8"))
    write_secret_file(key_out, key_bytes)
    return 0


if __name__ == "__main__":
    sys.exit(main())
