#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""What the license email (and the portal's Downloads page) tell a buyer to run, as JSON.

    python3 -I email-steps.py --email EMAIL.txt [--portal DOWNLOADS.txt]

EMAIL.txt is the text part of the license email as received. DOWNLOADS.txt is the text of the portal's
Downloads page as the buyer's browser saved it (HTML) or its visible text. Prints:
  download_url          the line after "Download commercial binary:" ("" when the email has none)
  portal_links          only with --portal: the page's per-platform download links, {"linux/amd64": url, ...}
  binary_commands       the "A binary you installed yourself" lines, in order, exactly as printed
  apply_binary          how the email says to apply the key to a running binary engine ("kill -HUP <pid>")
  portal_matches_email  only with --portal: its binary lines equal the email's
Exit 1 when the email lacks the binary block, or when neither the email nor the portal page gives a download
link: a journey never invents a step.
"""
import argparse
import html
import json
import re
import sys

BINARY_KIND = "A binary you installed yourself"


def kind_lines(text, heading=BINARY_KIND):
    """The command lines that follow the install kind's heading: every next non-blank line that starts
    with `olivares `, up to the first line that does not."""
    lines = text.splitlines()
    for i, line in enumerate(lines):
        if line.strip().startswith(heading):
            out = []
            for nxt in lines[i + 1:]:
                s = nxt.strip()
                if not s:
                    if out:
                        break
                    continue
                if not s.startswith("olivares "):
                    break
                out.append(s)
            return out
    return []


def page_text(page):
    """The visible text of a saved HTML page, one element per line; plain text is returned as it is."""
    if "<" not in page:
        return page
    page = re.sub(r"<(style|script).*?</(style|script)>", "", page, flags=re.S)
    return html.unescape(re.sub(r"<[^>]+>", "\n", page))


def platform_links(page):
    """The page's /download/release-v1 links by os/arch (the query names both)."""
    links = {}
    for href in re.findall(r'href="(https://[^"]*/download/release-v1\?[^"]*)"', page):
        url = html.unescape(href)
        q = dict(re.findall(r"[?&](os|arch)=([a-z0-9]+)", url))
        if "os" in q and "arch" in q:
            links.setdefault(q["os"] + "/" + q["arch"], url)
    return links


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--email", required=True)
    ap.add_argument("--portal")
    a = ap.parse_args()
    email = open(a.email, encoding="utf-8", errors="replace").read()
    m = re.search(r"Download commercial binary:\s*\n\s*(https://\S+)", email)
    cmds = kind_lines(email)
    if not cmds:
        sys.exit("email-steps: the email has no binary install block")
    apply = re.search(r"Binary:\s*(kill -HUP <pid>)", email)
    got = {"download_url": m.group(1) if m else "", "binary_commands": cmds, "apply_binary": apply.group(1) if apply else ""}
    if a.portal:
        portal = open(a.portal, encoding="utf-8", errors="replace").read()
        got["portal_links"] = platform_links(portal)
        got["portal_binary_commands"] = kind_lines(page_text(portal))
        got["portal_matches_email"] = got["portal_binary_commands"] == cmds
    if not got["download_url"] and not got.get("portal_links"):
        sys.exit("email-steps: no download link in the email" + (" nor on the portal page" if a.portal else ", and no portal page (JOURNEY_PORTAL) given"))
    print(json.dumps(got, indent=1))


if __name__ == "__main__":
    main()
