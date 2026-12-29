#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""package-repository-index.py — the pages a person gets at the folders of https://packages.olivares.ai.

R2 serves objects, not folder listings: a browser that opens https://packages.olivares.ai/stable/ gets Cloudflare's
«404 Object not found» unless an object is stored under the folder's own key, the key that ends in a slash. This script
writes one page per folder of the promoted publish tree, and index.html for the root: what the repository is and the
exact commands docs/INSTALL-OTHER-WAYS.md gives to add it (read from that file, so the two never differ), then, in each
folder, its subfolders and its files with size and SHA-256.

  render  --tree DIR --readme docs/INSTALL-OTHER-WAYS.md --out DIR
          Offline. Writes the pages and keys.tsv («object key<TAB>file<TAB>content type») into --out. The root page's
          key is index.html (the bare host has no key: a rewrite of / to /index.html serves it there); every other
          folder's key is <folder>/.
  publish --bucket olivares-packages --out DIR [--apply]
          Dry run unless --apply (which needs OLIVARES_PACKAGE_PUBLISH_APPROVED=1): puts every page, the deepest first
          and the root last, and reads each back.
  check   --out DIR
          Every page answers 200 text/html at its public URL and every link on it answers 200.

Environment for publish: CLOUDFLARE_API_TOKEN and CLOUDFLARE_ACCOUNT_ID (never printed, never in argv). OLIVARES_CF_API_URL
and --origin take a loopback address only with OLIVARES_R2_ALLOW_LOOPBACK_TEST_ENDPOINT=1, refused inside GitHub Actions.

Exit: 0 done · 1 a finding · 2 could not look.
"""
from __future__ import annotations

import argparse
import hashlib
import html
import json
import os
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from html.parser import HTMLParser
from pathlib import Path

ORIGIN = "https://packages.olivares.ai"
DEFAULT_API = "https://api.cloudflare.com/client/v4"
BUCKETS = ("olivares-packages", "olivares-packages-sandbox")
HTML_TYPE = "text/html; charset=utf-8"
CACHE = "public, max-age=300"
ROOT_KEY = "index.html"
REPO = "https://github.com/olivaresai/olivares"
INSTALL = f"{REPO}/blob/main/docs/INSTALL-OTHER-WAYS.md"
SUPPORTED_SYSTEMS = f"{REPO}/blob/main/packaging/supported-systems.json"
DOCS = "https://docs.olivares.ai/"
CODE_LINKS = {
    "packaging/supported-systems.json": SUPPORTED_SYSTEMS,
}
# A browser's user agent: the check asks what a person gets, and Cloudflare answers clients by what they say they are.
BROWSER_UA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
PATH_RE = re.compile(r"^[A-Za-z0-9._+~-]+(/[A-Za-z0-9._+~-]+)*$")
CHANNELS = {
    "stable": "Every release of Olivares AI Community. The install commands on the repository's first page add this channel.",
    "security": "Security releases only.",
}
FAMILIES = {
    "apt": "The apt repository for Debian and Ubuntu, amd64 and arm64.",
    "rpm": "The dnf and zypper repository for AlmaLinux, RHEL, Rocky Linux, Fedora and openSUSE Leap, x86_64 and aarch64.",
    "apk": "The apk repository for Alpine Linux, x86_64 and aarch64.",
    "pacman": "The pacman repository for Arch Linux, x86_64.",
}
FAMILY_ORDER = ("rpm", "apt", "apk", "pacman")


class Refused(Exception):
    """A finding."""


class Blind(Exception):
    """Could not look."""


# --- the README ---------------------------------------------------------------------------------------------------

def install_blocks(readme: str) -> tuple[list[tuple[str, str, str]], str]:
    """([(systems, qualifier, commands)], the key sentence): every README block that adds the signed package repository,
    with the bold systems line and any parenthetical qualification before it, and the sentence that gives the keys'
    fingerprints. Refuses a README without them."""
    blocks = []
    for match in re.finditer(r"(?m)^(?P<lead>[^\n*]*\*\*(?P<systems>[^*\n]+)\*\*(?P<qual>[^\n]*), from the signed package repository[^\n]*:)\s*\n+"
                             r"```sh\n(?P<body>.*?)\n```", readme, re.S):
        body = match["body"]
        if f"{ORIGIN}/" not in body:
            raise Refused(f"the README's block for {match['systems']} does not name {ORIGIN}")
        qual = match["qual"].strip()
        if qual.startswith("(") and qual.endswith(")"):
            qual = qual[1:-1].strip()
        if qual:
            qual = qual[0].upper() + qual[1:]
            if not qual.endswith("."):
                qual += "."
        blocks.append((match["systems"].strip(), qual, body))
    families = {
        "dnf": r"\bdnf\b[^\n]*\binstall\b",
        "apt": r"\bapt\b[^\n]*\binstall\b",
        "zypper": r"\bzypper\b[^\n]*\binstall\b",
        "apk": r"\bapk\b[^\n]*\badd\b",
    }
    for family, pattern in families.items():
        if not any(re.search(pattern, body) for _, _, body in blocks):
            raise Refused(f"the README gives no {family} command block from the signed package repository")
    keys = re.search(r"(?m)^The OpenPGP repository key's fingerprint is .*$", readme)
    if not keys:
        raise Refused("the README gives no sentence with the repository keys' fingerprints")
    return blocks, keys.group(0)


def inline(markdown: str) -> str:
    """Escaped text with `code` spans (linking published repository files); nothing else of markdown is needed."""
    parts = re.split(r"`([^`]+)`", markdown)
    out = []
    for i, p in enumerate(parts):
        if i % 2:
            code = f"<code>{html.escape(p)}</code>"
            href = CODE_LINKS.get(p)
            out.append(f'<a href="{html.escape(href)}">{code}</a>' if href else code)
        else:
            out.append(html.escape(p))
    return "".join(out)


# --- pages --------------------------------------------------------------------------------------------------------

CSS = """:root{color-scheme:light dark;--fg:#16181d;--mu:#5b6270;--bg:#fff;--ln:#e3e6eb;--ac:#0b57d0;--cb:#f5f7fa}
@media (prefers-color-scheme:dark){:root{--fg:#e8eaed;--mu:#9aa3b2;--bg:#0f1115;--ln:#2a2f39;--ac:#8ab4f8;--cb:#171a21}}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--fg);font:16px/1.55 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
main{max-width:960px;margin:0 auto;padding:40px 16px 64px}
h1{font-size:1.6rem;line-height:1.25;margin:0 0 6px;overflow-wrap:anywhere}h2{font-size:1.05rem;margin:32px 0 10px}
p{margin:0 0 12px}ul{padding-left:20px;margin:0 0 12px}li{margin:4px 0}
a{color:var(--ac);overflow-wrap:anywhere}.mu{color:var(--mu)}nav{font-size:.9rem;margin:0 0 16px;overflow-wrap:anywhere}
pre{background:var(--cb);border:1px solid var(--ln);border-radius:8px;padding:12px 14px;overflow-x:auto;margin:0 0 12px}
pre code{font:13px/1.5 ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;white-space:pre}
code{font:12.5px/1.5 ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;overflow-wrap:anywhere}
.t{overflow-x:auto;border:1px solid var(--ln);border-radius:8px;margin:0 0 12px}
table{border-collapse:collapse;width:100%}
th,td{text-align:left;padding:10px 12px;border-bottom:1px solid var(--ln);vertical-align:top}
tr:last-child td{border-bottom:0}th{font-size:.8rem;font-weight:600;color:var(--mu)}td.n{white-space:nowrap}
td code{word-break:break-all}
@media (max-width:640px){thead{display:none}tr{display:block;border-bottom:1px solid var(--ln)}tr:last-child{border-bottom:0}
td{display:block;border:0;padding:4px 12px}td:first-child{padding-top:12px}td:last-child{padding-bottom:12px}}"""


def page(title: str, body: str) -> str:
    return (
        "<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n"
        "<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">\n"
        f"<meta name=\"color-scheme\" content=\"light dark\">\n<title>{html.escape(title)}</title>\n"
        f"<style>\n{CSS}\n</style>\n</head>\n<body>\n<main>\n{body}\n</main>\n</body>\n</html>\n"
    )


def a(href: str, text: str) -> str:
    return f'<a href="{html.escape(href)}">{html.escape(text)}</a>'


def human_size(size: int) -> str:
    if size >= 1 << 30:
        return f"{size / (1 << 30):.2f} GiB"
    if size >= 1 << 20:
        return f"{size / (1 << 20):.1f} MiB"
    if size >= 1 << 10:
        return f"{size / (1 << 10):.1f} KiB"
    return f"{size} bytes"


def digest(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def scan(tree: Path) -> dict[str, dict]:
    """{folder ('' for the root): {"dirs": [...], "files": [(name, size, sha256)]}} of the publish tree."""
    folders: dict[str, dict] = {"": {"dirs": set(), "files": []}}
    for path in sorted(tree.rglob("*")):
        rel = path.relative_to(tree).as_posix()
        if path.is_symlink() or not (path.is_file() or path.is_dir()):
            raise Refused(f"the publish tree holds a link or a special file: {rel}")
        if not PATH_RE.match(rel):
            raise Refused(f"unsafe publish-tree path: {rel}")
        parent = path.parent.relative_to(tree).as_posix()
        parent = "" if parent == "." else parent
        if path.is_dir():
            folders.setdefault(rel, {"dirs": set(), "files": []})
            folders.setdefault(parent, {"dirs": set(), "files": []})["dirs"].add(path.name)
        else:
            if rel == ROOT_KEY:
                raise Refused(f"the publish tree carries {ROOT_KEY}, the root page's own key")
            folders.setdefault(parent, {"dirs": set(), "files": []})["files"].append((path.name, path.stat().st_size, digest(path)))
    return folders


def up(folder: str) -> str:
    """The relative path from FOLDER's page to the root."""
    return "../" * (folder.count("/") + 1) if folder else ""


def breadcrumbs(folder: str) -> str:
    parts = folder.split("/")
    crumbs = [a(up(folder) + ROOT_KEY, "packages.olivares.ai")]
    for i, part in enumerate(parts[:-1]):
        crumbs.append(a("../" * (len(parts) - 1 - i), part))
    crumbs.append(html.escape(parts[-1]))
    return "<nav>" + " / ".join(crumbs) + "</nav>"


def file_table(files: list[tuple[str, int, str]]) -> str:
    rows = [f"<tr><td>{a(name, name)}</td><td class=\"n\">{human_size(size)}</td><td><code>{sha}</code></td></tr>"
            for name, size, sha in sorted(files)]
    return "\n".join(['<div class="t"><table>', "<thead><tr><th>File</th><th>Size</th><th>SHA-256</th></tr></thead>",
                      "<tbody>", *rows, "</tbody>", "</table></div>"])


def describe(folder: str) -> str:
    parts = folder.split("/")
    if len(parts) == 1 and parts[0] in CHANNELS:
        return CHANNELS[parts[0]]
    if len(parts) == 2 and parts[0] in CHANNELS and parts[1] in FAMILIES:
        return FAMILIES[parts[1]] + f" Channel {parts[0]}."
    if parts == ["keys"]:
        return "The public keys that verify the repositories."
    return f"Part of the {parts[1]} repository of the {parts[0]} channel." if len(parts) > 2 and parts[0] in CHANNELS else ""


def folder_page(folder: str, entry: dict) -> str:
    root = up(folder) + ROOT_KEY
    title = f"/{folder}/"
    body = [breadcrumbs(folder), f"<h1>{html.escape(title)}</h1>"]
    text = describe(folder)
    if text:
        body.append(f"<p>{html.escape(text)}</p>")
    body.append(f"<p class=\"mu\">Your package manager reads these files. To install Olivares AI, add the repository with the "
                f"commands on {a(root, 'the first page')}; updates then arrive with the system's own.</p>")
    dirs = sorted(entry["dirs"], key=lambda d: (FAMILY_ORDER.index(d) if d in FAMILY_ORDER else len(FAMILY_ORDER), d))
    if dirs:
        body += ["<h2>Folders</h2>", "<ul>", *[f"<li>{a(d + '/', d + '/')}</li>" for d in dirs], "</ul>"]
    if entry["files"]:
        body += ["<h2>Files</h2>", file_table(entry["files"])]
    return page(f"Olivares AI packages {title}", "\n".join(body))


def root_page(entry: dict, blocks: list[tuple[str, str, str]], keys_sentence: str) -> str:
    body = [
        "<h1>Olivares AI package repositories</h1>",
        "<p>Signed apt, dnf, zypper and apk repositories of Olivares AI Community. Add the repository to your system with the "
        "commands for it below.</p>",
    ]
    for systems, qualifier, commands in blocks:
        body.append(f"<h2>{html.escape(systems)}</h2>")
        if qualifier:
            body.append(f'<p class="mu">{inline(qualifier)}</p>')
        if "apk add" in commands and "sudo " not in commands:
            body.append('<p class="mu">Run as root (a new Alpine has no <code>sudo</code>).</p>')
        body.append(f"<pre><code>{html.escape(commands)}</code></pre>")
    body.append(f"<p>{inline(keys_sentence)}</p>")
    body.append(f"<p>macOS, Windows, Docker, the Server image and the binary alone: {a(INSTALL, 'every way to install')}.</p>")
    channels = [d for d in sorted(entry["dirs"]) if d in CHANNELS]
    if channels:
        body += ["<h2>Channels</h2>", "<ul>"]
        body += [f"<li>{a(c + '/', c + '/')}: {html.escape(CHANNELS[c])}</li>" for c in channels]
        body.append("</ul>")
    others = [d for d in sorted(entry["dirs"]) if d not in CHANNELS]
    if others:
        body += ["<h2>Folders</h2>", "<ul>", *[f"<li>{a(d + '/', d + '/')}</li>" for d in others], "</ul>"]
    if entry["files"]:
        body += ["<h2>Files</h2>", file_table(entry["files"])]
    body += ["<h2>More</h2>", "<ul>", f"<li>{a(DOCS, 'Documentation')}</li>",
             f"<li>{a(REPO, 'Source code')}</li>", "</ul>"]
    return page("Olivares AI package repositories", "\n".join(body))


def render(tree: Path, readme: str) -> dict[str, str]:
    blocks, keys_sentence = install_blocks(readme)
    folders = scan(tree)
    pages = {ROOT_KEY: root_page(folders[""], blocks, keys_sentence)}
    for folder, entry in folders.items():
        if folder:
            pages[folder + "/"] = folder_page(folder, entry)
    return pages


def write_pages(pages: dict[str, str], out: Path) -> None:
    out.mkdir(parents=True, exist_ok=True)
    rows = []
    for key in sorted(pages):
        name = ROOT_KEY if key == ROOT_KEY else key.rstrip("/").replace("/", "_") + ".html"
        (out / name).write_text(pages[key], encoding="utf-8")
        rows.append(f"{key}\t{name}\t{HTML_TYPE}\n")
    (out / "keys.tsv").write_text("".join(rows), encoding="utf-8")


def read_pages(out: Path) -> dict[str, str]:
    try:
        rows = (out / "keys.tsv").read_text(encoding="utf-8").splitlines()
    except OSError as err:
        raise Blind(f"no keys.tsv in {out}: {err}") from None
    pages = {}
    for row in rows:
        key, name, _ = row.split("\t")
        if not (key == ROOT_KEY or (key.endswith("/") and PATH_RE.match(key[:-1]))):
            raise Refused(f"keys.tsv names a key that is not a folder page: {key}")
        pages[key] = (out / name).read_text(encoding="utf-8")
    return pages


def put_order(pages: dict[str, str]) -> list[str]:
    """The deepest folder first and the root last: no page links a page that is not there yet."""
    return sorted(pages, key=lambda k: (k == ROOT_KEY, -k.count("/"), k))


# --- links --------------------------------------------------------------------------------------------------------

class Links(HTMLParser):
    def __init__(self) -> None:
        super().__init__()
        self.hrefs: list[str] = []

    def handle_starttag(self, tag, attrs):
        href = dict(attrs).get("href")
        if tag == "a" and href:
            self.hrefs.append(href)


def page_links(key: str, text: str, origin: str) -> list[str]:
    parser = Links()
    parser.feed(text)
    base = f"{origin}/{key}"
    return [urllib.parse.urldefrag(urllib.parse.urljoin(base, href))[0] for href in parser.hrefs]


def fetch_status(url: str, tries: int = 3) -> tuple[int | None, str, str]:
    """(status, content type, why) for what a browser gets at URL: HEAD, or a one-byte GET where HEAD is refused."""
    why = ""
    for attempt in range(tries):
        for method, extra in (("HEAD", {}), ("GET", {"Range": "bytes=0-0"})):
            request = urllib.request.Request(url, method=method, headers={"User-Agent": BROWSER_UA, **extra})
            try:
                with urllib.request.urlopen(request, timeout=60) as answer:
                    return (200 if answer.status == 206 else answer.status), answer.headers.get("Content-Type", ""), ""
            except urllib.error.HTTPError as err:
                if method == "HEAD" and err.code in (403, 405, 501):
                    continue
                if err.code >= 500 or err.code == 429:
                    why = f"HTTP {err.code}"
                    break
                return err.code, err.headers.get("Content-Type", ""), "challenged by Cloudflare" if err.headers.get("cf-mitigated") else ""
            except (urllib.error.URLError, OSError) as err:
                why = str(getattr(err, "reason", err))
                break
        time.sleep(2 * (attempt + 1))
    return None, "", why or "no answer"


# --- R2 -----------------------------------------------------------------------------------------------------------

def loopback(url: str) -> bool:
    return re.fullmatch(r"http://(127\.0\.0\.1|\[::1\]):[1-9][0-9]{0,4}(/.*)?", url) is not None


def test_overrides_allowed() -> bool:
    if os.environ.get("OLIVARES_R2_ALLOW_LOOPBACK_TEST_ENDPOINT") != "1":
        return False
    if os.environ.get("GITHUB_ACTIONS") == "true":
        raise Blind("OLIVARES_R2_ALLOW_LOOPBACK_TEST_ENDPOINT=1 is not permitted inside GitHub Actions runs")
    return True


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):  # type: ignore[override]
        raise Refused(f"refusing HTTP {code} redirect to avoid forwarding credentials")


_R2_OPENER = urllib.request.build_opener(_NoRedirect)


class R2:
    """The Cloudflare REST API for one bucket: get and put. The token travels in a header and is never printed."""

    def __init__(self, bucket: str) -> None:
        token = os.environ.get("CLOUDFLARE_API_TOKEN", "")
        account = os.environ.get("CLOUDFLARE_ACCOUNT_ID", "")
        if not token:
            raise Blind("CLOUDFLARE_API_TOKEN is absent")
        if not re.fullmatch(r"[\x21-\x7e]+", token):
            raise Blind("CLOUDFLARE_API_TOKEN holds a space, a line break or another character a token cannot have")
        if not re.fullmatch(r"[0-9a-f]{32}", account):
            raise Blind("CLOUDFLARE_ACCOUNT_ID is absent or malformed")
        api = os.environ.get("OLIVARES_CF_API_URL", DEFAULT_API).rstrip("/")
        if api != DEFAULT_API and not (test_overrides_allowed() and loopback(api)):
            raise Blind(f"OLIVARES_CF_API_URL override must be loopback and needs OLIVARES_R2_ALLOW_LOOPBACK_TEST_ENDPOINT=1: {api}")
        self.base = f"{api}/accounts/{account}/r2/buckets/{bucket}/objects/"
        self.token = token

    def call(self, method: str, key: str, data: bytes | None = None, headers: dict | None = None) -> tuple[int, bytes]:
        last = ""
        for attempt in range(3):
            request = urllib.request.Request(self.base + urllib.parse.quote(key, safe=""), data=data, method=method,
                                             headers={"Authorization": "Bearer " + self.token, **(headers or {})})
            try:
                with _R2_OPENER.open(request, timeout=120) as answer:
                    return answer.status, answer.read()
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
        raise Blind(f"R2 {method} {key} did not answer: {last}")

    def put(self, key: str, data: bytes) -> None:
        status, _ = self.call("PUT", key, data, {"Content-Type": HTML_TYPE, "Cache-Control": CACHE})
        if status != 200:
            raise Refused(f"R2 put {key} answered HTTP {status}")
        status, back = self.call("GET", key)
        if status != 200:
            raise Blind(f"R2 get {key} answered HTTP {status} after the put")
        if back != data:
            raise Refused(f"the page read back from {key} is not the page this run wrote")


# --- commands -----------------------------------------------------------------------------------------------------

def cmd_render(args) -> None:
    tree = Path(args.tree)
    if not tree.is_absolute() or not tree.is_dir() or tree.is_symlink():
        raise Blind("--tree must be an existing absolute directory")
    try:
        readme = Path(args.readme).read_text(encoding="utf-8")
    except OSError as err:
        raise Blind(f"cannot read the README: {err}") from None
    pages = render(tree, readme)
    write_pages(pages, Path(args.out))
    print(f"package-repository-index: rendered {len(pages)} pages into {args.out}")


def cmd_publish(args) -> None:
    if args.bucket not in BUCKETS:
        raise Refused(f"the package repository pages go only to {' or '.join(BUCKETS)}")
    pages = read_pages(Path(args.out))
    order = put_order(pages)
    print(f"package-repository-index: plan bucket={args.bucket} pages={len(order)}")
    if not args.apply:
        print("package-repository-index: DRY-RUN — no R2 object was read or written")
        return
    if os.environ.get("OLIVARES_PACKAGE_PUBLISH_APPROVED") != "1":
        raise Blind("--apply requires OLIVARES_PACKAGE_PUBLISH_APPROVED=1 from the reviewed environment job")
    r2 = R2(args.bucket)
    for key in order:
        r2.put(key, pages[key].encode("utf-8"))
        print(f"package-repository-index: stored {key}, read back")
    print(f"package-repository-index: PUBLISHED — {len(order)} pages, each read back")


def cmd_check(args) -> int:
    origin = args.origin.rstrip("/")
    if origin != ORIGIN and not (test_overrides_allowed() and loopback(origin)):
        raise Blind(f"--origin other than {ORIGIN} must be loopback and needs OLIVARES_R2_ALLOW_LOOPBACK_TEST_ENDPOINT=1")
    pages = read_pages(Path(args.out))
    wants = {f"{origin}/{key}": "page" for key in pages}
    for key, text in pages.items():
        for link in page_links(key, text, origin):
            wants.setdefault(link, f"a link on {key}")
    broken, blind = [], []
    for url, where in wants.items():
        status, ctype, why = fetch_status(url)
        if status is None:
            blind.append(f"{url} ({where}): {why}")
        elif status != 200 or (where == "page" and not ctype.startswith("text/html")):
            broken.append(f"{url} ({where}): HTTP {status} {ctype} {why}".rstrip())
    for line in broken:
        print(f"package-repository-index: BROKEN {line}", file=sys.stderr)
    for line in blind:
        print(f"package-repository-index: COULD NOT LOOK {line}", file=sys.stderr)
    if broken:
        return 1
    if blind:
        return 2
    print(f"package-repository-index: CLEAN — {len(wants)} URLs answer 200")
    return 0


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    sub = parser.add_subparsers(dest="command", required=True)
    r = sub.add_parser("render")
    r.add_argument("--tree", required=True)
    r.add_argument("--readme", required=True)
    r.add_argument("--out", required=True)
    p = sub.add_parser("publish")
    p.add_argument("--bucket", required=True)
    p.add_argument("--out", required=True)
    p.add_argument("--apply", action="store_true")
    c = sub.add_parser("check")
    c.add_argument("--out", required=True)
    c.add_argument("--origin", default=ORIGIN)
    args = parser.parse_args(argv)
    try:
        if args.command == "render":
            cmd_render(args)
        elif args.command == "publish":
            cmd_publish(args)
        else:
            return cmd_check(args)
    except Refused as err:
        print(f"package-repository-index: FINDING — {err}", file=sys.stderr)
        return 1
    except Blind as err:
        print(f"package-repository-index: COULD NOT LOOK — {err}", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
