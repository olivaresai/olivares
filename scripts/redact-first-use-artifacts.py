#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Remove the credentials of a first-use journey from what a failed run uploads.

    redact-first-use-artifacts.py [--secrets-file F] <dir>           redact in place, then check
    redact-first-use-artifacts.py [--secrets-file F] --check <dir>   check only
    redact-first-use-artifacts.py --report-secrets F <dir>           what F holds, by kind and count
    (exit 1 if a secret remains or anything could not be read, 2 on bad arguments)

THE GATE IS BY VALUE. The journey knows the secrets it handled (the account password, the
setup token, the session token and the cookie values the browser held when it looked, after
signing in and after each test) and writes them to F, a JSON list of strings OUTSIDE <dir>.
The workflows give F a path in the runner's temp directory, upload only <dir>, and delete F in
a step that always runs (nothing can delete it if the runner is lost). After the redaction,
every file under <dir>, the inside of every zip too, is searched for each value in its raw,
URL-encoded (upper-case escapes), JSON-escaped (once, and again for each string inside a
string, six levels) and base64 forms (the three alignments, standard and URL-safe, for values
of 6 characters or more). A hit fails the run and names the file and the form, never the value.
A missing or unreadable F fails. EVERY READ ERROR FAILS, naming the path: a directory that
cannot be listed, a file that cannot be read or written, an archive that cannot be unpacked.

What the gate does not cover, so that nobody reads more into a pass: images and videos are
searched as bytes for those forms, never decoded or read as pictures; a value split across two
JSON strings or two lines, an application payload that is itself gzip-compressed, lower-case or
mixed-case percent escapes (none of the journey's values needs one) and a value the journey did
not collect are not searched for. The inventory is the values the journey saw: the password,
the setup token, the session and csrf values each login or session answer carried (the spec's
response handler starts reading the body when the answer arrives; a navigation that discards it
first loses that answer's values, which are then not searched for; --report-secrets fails on that
only when no csrf value at all was recorded), and two samples of the cookie jar.
An archive that is not a valid ZIP (a trace cut before its central directory) is rejected and
named, never scanned as bytes: its members are compressed and a scan would prove nothing.

THE REDACTION IS BY NAME. Where a file is JSON (a trace, a HAR file, a body) it is parsed, also
the JSON that sits inside a string, and the value of every Authorization, Cookie, Set-Cookie
and Proxy-Authorization header, and of every cookie, is replaced whatever its content (a value
may hold braces, quotes or anything). The shape rules below are the fallback for raw text.

The shape rules replace, in every text file under <dir> (trace files, .har files, logs, page
snapshots) and, recursively, inside every .zip (a Playwright trace is one) which is then
written again, by what it is and not by what it looks like:

  * a header, in every form an artifact carries it, whatever the value (a "Basic ..." or a
    plain cookie needs no recognizable prefix). A header name is one that holds
    authorization, cookie, token, api-key, secret, csrf or xsrf:
      1. a {"name": ..., "value": ...} object, the keys in either order, with any
         whitespace or line breaks between them (Playwright trace.network, HAR)
      2. the same object escaped inside a JSON string (\\"name\\": \\"Cookie\\" ...)
      3. a map entry  "authorization": "..."  (CDP and Playwright request.headers)
      4. a map entry whose value is a list of strings  "cookie": ["..."]
      5. a raw header line  Authorization: ...  /  Set-Cookie: ...  (a log, a curl line)
  * a cookie a trace dumps: an object with a "domain", "httpOnly" or "sameSite" key, whatever
    the cookie's name, its "value"
  * a "password" or "token" field of a JSON body
  * the one-time setup token olst_..., a session token olvs_..., Bearer ..., and the journey's
    password, wherever they are

The marker is <redacted>.

Image files (the failure screenshot is a PNG) are not redacted by name and not read as pictures:
the test masks the one field that could show a secret there (the setup token field is a
password field after it is filled), and the trace is recorded without screencast frames.

The check applies the same forms to what the replacement left: it fails when any header
object, map entry, raw header line, cookie object or token is still there with a value other
than the marker (an empty value holds nothing), in a text file or inside a zip, so the
upload step that follows it does not run on a file that carries one.
"""
import base64
import json
import os
import re
import shutil
import sys
import tempfile
import urllib.parse
import zipfile
import zlib

MARK = b"<redacted>"
PASSWORD = b"first-use-browser-password-42"
SKIP = (".png", ".jpg", ".jpeg", ".webp", ".webm", ".woff", ".woff2", ".gif", ".ico")

# A header or field name that can hold a credential.
SECRET = rb"[A-Za-z0-9_.\-]*(?:authorization|cookie|token|api-?key|apikey|secret|csrf|xsrf|password)[A-Za-z0-9_.\-]*"
# A quote the way JSON writes it, or escaped once more inside a JSON string.
Q = rb'\\*"'
# The text of a JSON string value (no quote, escapes allowed), up to its closing quote.
VAL = rb'(?:[^"\\]|\\[^"])*'

# An innermost JSON object: no braces inside it.
OBJECT = re.compile(rb"\{[^{}]*\}")
NAME = re.compile(Q + rb"name" + Q + rb"\s*:\s*" + Q + rb"(" + VAL + rb")" + Q, re.I)
VALUE = re.compile(rb"(" + Q + rb"value" + Q + rb"\s*:\s*" + Q + rb")(" + VAL + rb")(" + Q + rb")", re.I)
COOKIE_KEY = re.compile(Q + rb"(?:domain|httpOnly|sameSite)" + Q + rb"\s*:", re.I)
SECRET_NAME = re.compile(SECRET, re.I)
# "authorization": "..." and "cookie": "..." (a map entry), and "cookie": ["...", "..."].
ENTRY = re.compile(rb"(" + Q + SECRET + Q + rb"\s*:\s*" + Q + rb")(" + VAL + rb")(" + Q + rb")", re.I)
ENTRY_LIST = re.compile(rb'(' + Q + SECRET + Q + rb'\s*:\s*\[)((?:\s*"' + VAL + rb'"\s*,?)+)(\s*\])', re.I)
# "cookies": [{"name": ..., "value": ...}, ...]: every value in the list is a cookie's.
COOKIES = re.compile(rb"(" + Q + rb"cookies" + Q + rb"\s*:\s*\[)([^\]]*)(\])", re.I)
# A raw header line: Authorization: Basic ...  (to the end of the line or the next quote).
RAW = re.compile(rb"(?<![A-Za-z0-9_\"\\])(" + SECRET + rb"[ \t]*:[ \t]*)([^\r\n\"\\]+)", re.I)
TOKENS = [
    (re.compile(rb"olst_[A-Za-z0-9]+"), b"olst_" + MARK),
    (re.compile(rb"olvs_[A-Za-z0-9_\-]+"), b"olvs_" + MARK),
    (re.compile(rb"Bearer [^\"\\\s]+"), b"Bearer " + MARK),
]
# What a token looks like once the rules ran and it is still there.
LEFT_TOKENS = [
    ("setup token", re.compile(rb"olst_(?!<redacted>)[A-Za-z0-9<]+")),
    ("session token", re.compile(rb"olvs_(?!<redacted>)[A-Za-z0-9_\-<]+")),
    ("bearer credential", re.compile(rb"Bearer (?!<redacted>)[^\"\\\s]+")),
    ("account password", re.compile(re.escape(PASSWORD))),
]


def _is_cookie_or_header(obj: bytes) -> bool:
    m = NAME.search(obj)
    return bool(COOKIE_KEY.search(obj)) or bool(m and SECRET_NAME.fullmatch(m.group(1)))


def _object(match):
    obj = match.group(0)
    if not _is_cookie_or_header(obj):
        return obj
    return VALUE.sub(lambda v: v.group(1) + MARK + v.group(3), obj)


SECRET_KEY = re.compile(SECRET.decode(), re.I)
HEADER_NAMES = {"authorization", "cookie", "set-cookie", "proxy-authorization"}
MARK_TEXT = MARK.decode()


def _walk(node):
    """Redact a parsed JSON value in place by name; return (node, changed)."""
    changed = False
    if isinstance(node, dict):
        name = node.get("name")
        cookie_like = any(k in node for k in ("domain", "httpOnly", "sameSite"))
        if isinstance(node.get("value"), str) and (
            (isinstance(name, str) and name.lower() in HEADER_NAMES) or cookie_like
        ):
            if node["value"] and node["value"] != MARK_TEXT:
                node["value"] = MARK_TEXT
                changed = True
        for key in list(node):
            value = node[key]
            lower = key.lower() if isinstance(key, str) else ""
            named = lower in HEADER_NAMES or bool(SECRET_KEY.fullmatch(lower))
            if named and isinstance(value, str) and value and value != MARK_TEXT:
                node[key] = MARK_TEXT
                changed = True
            elif named and isinstance(value, list) and any(isinstance(v, str) and v != MARK_TEXT for v in value):
                node[key] = [MARK_TEXT if isinstance(v, str) else v for v in value]
                changed = True
            elif lower == "cookies" and isinstance(value, list):
                for item in value:
                    if isinstance(item, dict) and isinstance(item.get("value"), str) and item["value"] not in ("", MARK_TEXT):
                        item["value"] = MARK_TEXT
                        changed = True
                _, inner = _walk(value)
                changed = changed or inner
            else:
                node[key], inner = _walk(value)
                changed = changed or inner
    elif isinstance(node, list):
        for i, item in enumerate(node):
            node[i], inner = _walk(item)
            changed = changed or inner
    elif isinstance(node, str):
        text = node.strip()
        if len(text) > 1 and text[0] in "{[":
            try:
                inner_node = json.loads(text)
            except ValueError:
                return node, False
            if isinstance(inner_node, (dict, list)):
                inner_node, inner = _walk(inner_node)
                if inner:
                    return json.dumps(inner_node, ensure_ascii=False, separators=(",", ":")), True
    return node, changed


def redact_structured(data: bytes) -> bytes:
    """Parse a JSON file (or a file of JSON lines) and redact it by name; other text as it is."""
    try:
        text = data.decode("utf-8")
    except UnicodeDecodeError:
        return data
    stripped = text.strip()
    if not stripped or stripped[0] not in "{[":
        return data
    try:
        whole = json.loads(text)
    except ValueError:
        whole = None
    if whole is not None:
        whole, changed = _walk(whole)
        if not changed:
            return data
        pretty = "\n" in stripped
        return (json.dumps(whole, ensure_ascii=False, indent=2 if pretty else None, separators=None if pretty else (",", ":")) + "\n").encode()
    out, changed = [], False
    for line in text.split("\n"):
        if line.strip()[:1] in ("{", "["):
            try:
                node = json.loads(line)
            except ValueError:
                out.append(line)
                continue
            node, did = _walk(node)
            if did:
                line, changed = json.dumps(node, ensure_ascii=False, separators=(",", ":")), True
        out.append(line)
    return "\n".join(out).encode() if changed else data


def value_forms(value: str):
    """The forms one secret value can take in a file: [(form name, bytes)]."""
    raw = value.encode()
    forms = [("raw", raw)]
    for quoted in (urllib.parse.quote(value, safe=""), urllib.parse.quote_plus(value)):
        forms.append(("url-encoded", quoted.encode()))
    # JSON-escaped once for each level of string inside a string, up to six levels deep.
    level = value
    for _ in range(6):
        level = json.dumps(level)[1:-1]
        forms.append(("json-escaped", level.encode()))
    forms.append(("json-escaped", json.dumps(value, ensure_ascii=True)[1:-1].encode()))
    for lead in (0, 1, 2):
        # Base64 of the value at any of the three alignments inside a longer text: keep only the
        # characters that do not depend on the bytes around it.
        encoded = base64.b64encode(b"\0" * lead + raw).decode()
        rest = (lead + len(raw)) % 3
        end = len(encoded.rstrip("="))
        if rest:
            end -= 1
        part = encoded[{0: 0, 1: 2, 2: 3}[lead]:end]
        if len(part) >= 8:
            forms.append(("base64", part.encode()))
            forms.append(("base64", part.replace("+", "-").replace("/", "_").encode()))
    seen, unique = set(), []
    for name, form in forms:
        if form and form not in seen:
            seen.add(form)
            unique.append((name, form))
    return unique


VALUE_FORMS = []  # set by main from --secrets-file: [(form name, bytes)]
MIN_SECRET = 6    # shorter values would match anything


def flat_secrets(data):
    """The secrets file is a JSON list of strings, or an object of kind -> list of strings."""
    if isinstance(data, dict):
        return [v for kind in data.values() if isinstance(kind, list) for v in kind]
    if isinstance(data, list):
        return data
    raise ValueError("the secrets file is not a JSON list or object")


def load_secrets(path):
    with open(path) as f:
        values = flat_secrets(json.load(f))
    forms = []
    for value in values:
        if isinstance(value, str) and len(value) >= MIN_SECRET:
            forms += value_forms(value)
    return forms


def value_hits(data: bytes):
    """The forms (names only, never a value) in which a known secret value is in data."""
    return sorted({name for name, form in VALUE_FORMS if form in data})


def redact_bytes(data: bytes) -> bytes:
    data = data.replace(PASSWORD, MARK)
    data = redact_structured(data)
    data = OBJECT.sub(_object, data)
    data = ENTRY.sub(lambda m: m.group(1) + MARK + m.group(3), data)
    data = ENTRY_LIST.sub(lambda m: m.group(1) + b'"' + MARK + b'"' + m.group(3), data)
    data = COOKIES.sub(lambda m: m.group(1) + VALUE.sub(lambda v: v.group(1) + MARK + v.group(3), m.group(2)) + m.group(3), data)
    data = RAW.sub(lambda m: m.group(1) + MARK, data)
    for rule, replacement in TOKENS:
        data = rule.sub(replacement, data)
    return data


def _carries(value: bytes) -> bool:
    return bool(value) and not value.startswith(MARK)


def leftovers(data: bytes):
    """What a secret still looks like in data, by form."""
    left = []
    for obj in OBJECT.findall(data):
        if _is_cookie_or_header(obj) and any(_carries(v.group(2)) for v in VALUE.finditer(obj)):
            left.append("header or cookie object")
            break
    if any(_carries(m.group(2)) for m in ENTRY.finditer(data)):
        left.append("header or secret map entry")
    if any(m.group(2).strip() != b'"' + MARK + b'"' for m in ENTRY_LIST.finditer(data)):
        left.append("header list entry")
    if any(_carries(v.group(2)) for m in COOKIES.finditer(data) for v in VALUE.finditer(m.group(2))):
        left.append("cookie list entry")
    if any(_carries(m.group(2)) for m in RAW.finditer(data)):
        left.append("raw header line")
    for what, rule in LEFT_TOKENS:
        if rule.search(data):
            left.append(what)
    return left


def files(root, left):
    """Every file under root. A directory that cannot be listed is a leftover, never skipped."""

    def unreadable(err):
        left.append((os.path.relpath(err.filename or root, root), "directory cannot be listed (%s)" % type(err).__name__))

    for base, _dirs, names in os.walk(root, onerror=unreadable):
        for name in sorted(names):
            yield os.path.join(base, name)


def is_text(path):
    return not path.lower().endswith(SKIP)


def process(root, write):
    """Redact (when write) every file under root, zips included; return the leftovers.

    Every error is a leftover that names the path (never a value): a directory that cannot be
    listed, a file that cannot be read or written, an archive that cannot be unpacked or packed.
    """
    left = []
    for path in files(root, left):
        rel = os.path.relpath(path, root)
        if path.lower().endswith(".zip") and not zipfile.is_zipfile(path):
            # Never scanned as bytes: its members are compressed, so a scan would prove nothing.
            left.append((rel, "archive is not a valid ZIP"))
            continue
        if path.lower().endswith(".zip"):
            with tempfile.TemporaryDirectory(prefix="redact-") as tmp:
                try:
                    with zipfile.ZipFile(path) as z:
                        z.extractall(tmp)
                        names = z.namelist()
                except (OSError, EOFError, RuntimeError, NotImplementedError, ValueError, zipfile.BadZipFile, zlib.error) as err:
                    left.append((rel, "archive cannot be unpacked (%s)" % type(err).__name__))
                    continue
                inner = process(tmp, write)
                left += [(rel + "!" + where, what) for where, what in inner]
                if write:
                    tmp_zip = path + ".new"
                    try:
                        with zipfile.ZipFile(tmp_zip, "w", zipfile.ZIP_DEFLATED) as out:
                            for name in names:
                                full = os.path.join(tmp, name)
                                if os.path.isfile(full):
                                    out.write(full, name)
                        shutil.move(tmp_zip, path)
                    except (OSError, ValueError, zipfile.BadZipFile) as err:
                        left.append((rel, "archive cannot be packed again (%s)" % type(err).__name__))
            continue
        try:
            with open(path, "rb") as f:
                data = f.read()
        except OSError as err:
            left.append((rel, "file cannot be read (%s)" % type(err).__name__))
            continue
        if not is_text(path):
            for form in value_hits(data):
                left.append((rel, "secret value (%s form)" % form))
            continue
        if write:
            clean = redact_bytes(data)
            if clean != data:
                try:
                    with open(path, "wb") as f:
                        f.write(clean)
                except OSError as err:
                    left.append((rel, "file cannot be written (%s)" % type(err).__name__))
                    continue
            data = clean
        for what in leftovers(data):
            left.append((rel, what))
        for form in value_hits(data):
            left.append((rel, "secret value (%s form)" % form))
    return left


def report(secrets_file, root):
    """--report-secrets: what the secrets file holds, by kind and count only; 0 when it is as it must be."""
    try:
        with open(secrets_file) as f:
            data = json.load(f)
        values = [v for v in flat_secrets(data) if isinstance(v, str)]
    except (OSError, ValueError) as err:
        print("redact-first-use-artifacts: the secrets file cannot be read (%s)" % type(err).__name__, file=sys.stderr)
        return 1
    outside = not os.path.realpath(secrets_file).startswith(os.path.realpath(root) + os.sep)
    if isinstance(data, dict):
        # The journey's own account: password, setup_token, session, csrf and cookie values.
        count = {k: len([v for v in data.get(k, []) if isinstance(v, str) and v]) for k in ("password", "setup_token", "session", "csrf", "cookie")}
        need_csrf = True
    else:
        # A plain list: the kinds are recognized by what they look like; a CSRF value cannot be.
        count = {
            "password": int(PASSWORD.decode() in values),
            "setup_token": sum(1 for v in values if v.startswith("olst_")),
            "session": sum(1 for v in values if v.startswith("olvs_")),
            "csrf": 0,
            "cookie": 0,
        }
        count["cookie"] = len(values) - sum(count.values())
        need_csrf = False

    def state(n):
        return "present" if n else "MISSING"

    print(
        "redact-first-use-artifacts: secrets file is %s the artifact directory; %d value(s): journey password %s, setup token %s, session token(s) %d, csrf token(s) %d, other cookie value(s) %d"
        % ("outside" if outside else "INSIDE", len(values), state(count["password"]), state(count["setup_token"]), count["session"], count["csrf"], count["cookie"]),
        file=sys.stderr,
    )
    if need_csrf and not count["csrf"]:
        print("redact-first-use-artifacts: csrf token MISSING from the secrets file", file=sys.stderr)
    global VALUE_FORMS
    VALUE_FORMS = load_secrets(secrets_file)
    left = process(root, write=False) if os.path.isdir(root) else []
    visited = sum(len(names) for _b, _d, names in os.walk(root)) if os.path.isdir(root) else 0
    for where, what in left:
        print("redact-first-use-artifacts: %s in %s" % (what, where), file=sys.stderr)
    print("redact-first-use-artifacts: the gate read %d file(s) under %s: %d hit(s)" % (visited, root, len(left)), file=sys.stderr)
    ok = outside and count["password"] and count["setup_token"] and count["session"] and (count["csrf"] or not need_csrf) and not left
    return 0 if ok else 1


def main(argv):
    global VALUE_FORMS
    args, check_only, secrets_file = argv[1:], False, None
    while args and args[0].startswith("--"):
        if args[0] == "--check":
            check_only, args = True, args[1:]
        elif args[0] == "--secrets-file" and len(args) > 1:
            secrets_file, args = args[1], args[2:]
        elif args[0] == "--report-secrets" and len(args) == 3:
            return report(args[1], args[2])
        else:
            print(__doc__.split("\n\n")[0], file=sys.stderr)
            return 2
    if len(args) != 1:
        print(__doc__.split("\n\n")[0], file=sys.stderr)
        return 2
    if not os.path.isdir(args[0]):
        print("redact-first-use-artifacts: %s is not there; nothing to redact" % args[0], file=sys.stderr)
        return 0
    if secrets_file is not None:
        try:
            VALUE_FORMS = load_secrets(secrets_file)
        except (OSError, ValueError) as err:
            print("redact-first-use-artifacts: the secrets file cannot be read (%s); nothing is uploaded" % type(err).__name__, file=sys.stderr)
            return 1
    left = process(args[0], write=not check_only)
    for where, what in left:
        print("redact-first-use-artifacts: %s in %s" % (what, where), file=sys.stderr)
    if left:
        print("redact-first-use-artifacts: %d leftover(s); nothing is uploaded" % len(left), file=sys.stderr)
        return 1
    print("redact-first-use-artifacts: no secret left under %s%s" % (args[0], "" if secrets_file else " (no secrets file: the value gate did not run)"), file=sys.stderr)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
