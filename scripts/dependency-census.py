#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""The nightly census of vulnerable dependencies, kept in one issue of this repository.

It runs the two dependency gates over everything and writes what they refuse to one open issue: each advisory with the
night it was first seen and the day to fix it by (SECURITY.md, clock 2: 7 days for a critical one, 14 for the rest). The
issue is closed when nothing is left. Exit 2: a gate could not look, or the issue could not be written.
"""
import datetime
import json
import os
import re
import subprocess
import sys
import urllib.request

GATES = ("scripts/govulncheck-gate.sh", "scripts/npm-vuln-gate.sh")
TITLE = "Vulnerable dependencies to fix"
LABEL = "patch-velocity"
ADVISORY = re.compile(r"GO-\d{4}-\d+|GHSA(?:-[0-9a-z]{4}){3}")
LINE = re.compile(r"^- (\S+) (.*) \(first seen (\d{4}-\d\d-\d\d), ", re.M)


def run_gate(gate):
    done = subprocess.run(["bash", gate], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    return done.returncode, done.stdout


def github(method, path, payload=None):
    request = urllib.request.Request(
        f"https://api.github.com/repos/{os.environ['GH_REPO']}{path}", method=method,
        data=None if payload is None else json.dumps(payload).encode(),
        headers={"Authorization": "Bearer " + os.environ["GH_TOKEN"], "Accept": "application/vnd.github+json",
                 "Content-Type": "application/json"})
    with urllib.request.urlopen(request, timeout=30) as answer:
        return json.load(answer)


def write_issue(call, found, blind, today):
    """Create, update or close the one issue, and return it (None: nothing to say and nothing open)."""
    issue = next((i for i in call("GET", f"/issues?labels={LABEL}&state=open&per_page=100")
                  if i["title"] == TITLE and "pull_request" not in i), None)
    known = {advisory: (text, seen) for advisory, text, seen in LINE.findall(issue and issue["body"] or "")}
    if blind:   # what that gate would find is unknown: what the issue already says stays
        found = {advisory: text for advisory, (text, _) in known.items()} | found
    if not found:
        return issue and not blind and call("PATCH", f"/issues/{issue['number']}", {"state": "closed"})
    lines = ["Written by the nightly dependency census. A pull request is refused only for what it adds, and a release "
             "only for what ships, so the rest is fixed from here.", ""]
    for advisory, text in sorted(found.items()):
        first = datetime.date.fromisoformat(known.get(advisory, ("", today))[1])
        due = first + datetime.timedelta(days=7 if "critical" in text else 14)
        lines.append(f"- {advisory} {text} (first seen {first}, fix by {due})")
    body = "\n".join([*lines, "", f"Last night's run: {os.environ.get('RUN_URL', '')}"])
    if issue:
        return call("PATCH", f"/issues/{issue['number']}", {"body": body})
    return call("POST", "/issues", {"title": TITLE, "labels": [LABEL], "body": body})


def main(run=run_gate, call=github, today=None):
    found, blind = {}, []
    for gate in GATES:
        code, out = run(gate)
        print(out)
        lines = re.findall(r"BLOCKING — (.+)", out)
        if code not in (0, 1) or (code == 1 and not lines):
            blind.append(gate)
        found.update({(ADVISORY.search(line) or [gate])[0]: line for line in lines})
    try:
        issue = write_issue(call, found, blind, today or datetime.datetime.now(datetime.timezone.utc).date().isoformat())
    except OSError as err:   # urllib's errors are OSErrors
        print(f"::error::dependency census: the issue could not be written: {err}")
        return 2
    print(f"dependency census: {len(found)} advisories to fix: {issue['html_url'] if issue else 'no issue'}")
    if blind:
        print(f"::error::dependency census: could not look: {', '.join(blind)}")
    return 2 if blind else 0


if __name__ == "__main__":
    sys.exit(main())
