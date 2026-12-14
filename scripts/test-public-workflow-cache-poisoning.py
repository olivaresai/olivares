#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""No job of a shipped workflow writes a cache after it checked out a ref it was handed.

A job started by push, schedule, workflow_dispatch or a call from one of them holds the default branch's
cache scope: what it saves there, a later run on the default branch and every pull request restores. When
such a job checks out a ref it was given (an input, a needed job's output, a step's output, an event
payload), the code it runs is not necessarily the default branch's, and a cache it writes can carry that
code into the default branch's builds (code scanning's actions/cache-poisoning rules). So, in every
workflow the public export ships:

- a checkout whose `ref:` is such an expression, or a `git checkout|switch|fetch|reset` of a variable the
  step sets from one, is a checkout of a handed ref;
- after it, in the same job, no step may write a cache: `actions/cache` (its `restore` half is fine),
  `actions/cache/save`, `actions/setup-go` unless its `cache:` is false or written for pull requests only,
  `actions/setup-node`, `actions/setup-python` and `actions/setup-java` with a `cache:` that can be
  non-empty outside pull requests. A step whose `if:` holds it to pull requests writes only the pull
  request's own scope and is not counted.

A checkout of the run's own commit (no `ref:`, or `github.sha`) is the default branch's code and is not
counted: nightly.yml checks out the run's own commit in every job for that reason, and installer-matrix.yml
moves to a release's commit only after proving it is the commit of this repository's tag of the release.

No YAML parser, as the sibling workflow tests (PyYAML is not on every runner): the files keep `jobs:` at
indent 0, a job id at 2, its keys at 4, a step's `- ` at 6 and its keys at 8. A shape this reader does not
recognize fails the test rather than reading as "no step".

Run: python3 -I scripts/test-public-workflow-cache-poisoning.py -v
"""

import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
WORKFLOWS = ROOT / ".github/workflows"
EXPORT = ROOT / "scripts/export-public.sh"


# An expression whose value a run is handed rather than computes from its own commit.
HANDED = re.compile(r"\b(inputs\.|needs\.|steps\.|env\.|github\.event\.(inputs|client_payload|workflow_run)\b)")
PR_ONLY = re.compile(r"^\$\{\{\s*github\.event_name\s*==\s*'pull_request'\s*(&&|\}\})")
GIT_MOVE = re.compile(r"\bgit\s+(checkout|switch|fetch|reset)\b")


class Unsupported(Exception):
    """A shape this reader does not understand: the test fails instead of passing."""


def jobs(text: str, name: str) -> dict:
    """Job id -> list of step blocks (each a list of lines without the step's own indent)."""
    lines = text.splitlines()
    try:
        start = lines.index("jobs:")
    except ValueError:
        raise Unsupported(f"{name}: no top-level `jobs:`")
    result, job, steps, step, in_steps = {}, None, None, None, False
    for line in lines[start + 1:]:
        if line and not line.startswith(" ") and not line.startswith("#"):
            break
        if re.match(r"^  [A-Za-z0-9_-]+:\s*$", line):
            job, steps, step, in_steps = line.strip()[:-1], [], None, False
            result[job] = steps
            continue
        if job is None:
            continue
        if re.match(r"^    steps:\s*$", line):
            in_steps = True
            continue
        if re.match(r"^    [A-Za-z0-9_-]+:", line):
            in_steps = False
            continue
        if not in_steps:
            continue
        if line.startswith("      - "):
            step = [line[8:]]
            steps.append(step)
        elif line.startswith("        ") and step is not None:
            step.append(line[8:])
        elif line.strip() == "" or line.lstrip().startswith("#"):
            continue
        else:
            raise Unsupported(f"{name}: job {job}: step line at an unexpected indent: {line!r}")
    if not result:
        raise Unsupported(f"{name}: `jobs:` holds no job")
    return result


def key(step: list, name: str):
    """The value of a top-level key of a step (`uses`, `if`, `run`), or None."""
    for line in step:
        m = re.match(rf"^{re.escape(name)}:\s*(.*)$", line)
        if m:
            return m.group(1).strip()
    return None


def nested(step: list, block: str, name: str):
    """The value of `name` inside the step's `with:` or `env:` block, or None."""
    inside = False
    for line in step:
        if re.match(rf"^{block}:\s*$", line):
            inside = True
            continue
        if inside:
            if not line.startswith("  "):
                inside = False
                continue
            m = re.match(rf"^  {re.escape(name)}:\s*(.*)$", line)
            if m:
                value = m.group(1).split(" #", 1)[0].strip()
                return value.strip("'\"") if not value.startswith("${{") else value
    return None


def env_vars(step: list) -> dict:
    out, inside = {}, False
    for line in step:
        if re.match(r"^env:\s*$", line):
            inside = True
            continue
        if inside:
            if not line.startswith("  "):
                inside = False
                continue
            m = re.match(r"^  ([A-Za-z_][A-Za-z0-9_]*):\s*(.*)$", line)
            if m:
                out[m.group(1)] = m.group(2)
    return out


def pr_only(step: list) -> bool:
    cond = key(step, "if")
    return cond is not None and re.fullmatch(r"\$?\{?\{?\s*github\.event_name\s*==\s*'pull_request'\s*\}?\}?", cond) is not None


def handed_checkout(step: list) -> bool:
    uses = key(step, "uses") or ""
    if uses.startswith("actions/checkout@"):
        ref = nested(step, "with", "ref")
        return ref is not None and "${{" in ref and HANDED.search(ref) is not None
    run = "\n".join(step)
    if key(step, "run") is not None and GIT_MOVE.search(run):
        for var, value in env_vars(step).items():
            if HANDED.search(value) and re.search(rf"\$\{{?{var}\b", run):
                return True
    return False


def writes_cache(step: list) -> bool:
    if pr_only(step):
        return False
    uses = (key(step, "uses") or "").split("@", 1)[0]
    if uses in ("actions/cache", "actions/cache/save"):
        return True
    cache = nested(step, "with", "cache")
    if uses == "actions/setup-go":
        # setup-go caches by default.
        return not (cache in ("false", "''", "") and cache is not None) and not (cache and PR_ONLY.match(cache))
    if uses in ("actions/setup-node", "actions/setup-python", "actions/setup-java"):
        return cache not in (None, "", "''", "false") and not PR_ONLY.match(cache)
    return False


def violations(text: str, name: str) -> list:
    found = []
    for job, steps in jobs(text, name).items():
        handed = None
        for index, step in enumerate(steps):
            if handed is None and handed_checkout(step):
                handed = index
            elif handed is not None and writes_cache(step):
                found.append(f"{name}: job {job}: step {index + 1} ({key(step, 'uses') or key(step, 'name')}) "
                             f"writes a cache after step {handed + 1} checked out a handed ref")
    return found


def shipped() -> list:
    """The workflows the public tree ships: where the export script is present, those its GITHUB_BLOCK does
    not withhold; in the public tree itself, every workflow it holds."""
    withheld = set()
    if EXPORT.is_file():
        match = re.search(r"(?ms)^GITHUB_BLOCK=\(\n(.*?)^\)", EXPORT.read_text())
        if not match:
            raise AssertionError("GITHUB_BLOCK not found in scripts/export-public.sh")
        for line in match.group(1).splitlines():
            line = line.split("#", 1)[0].strip()
            if line.startswith(".github/workflows/"):
                withheld.add(line.rsplit("/", 1)[1])
    return sorted(p for p in WORKFLOWS.glob("*.y*ml") if p.name not in withheld)


FIXTURE = """on:
  workflow_dispatch:
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
{steps}
"""


def fixture(*steps: str) -> str:
    return FIXTURE.format(steps="\n".join(steps))


CHECKOUT_INPUT = """      - uses: actions/checkout@0000000000000000000000000000000000000000 # v7
        with:
          ref: ${{ inputs.commit }}"""
CHECKOUT_NEEDS = """      - uses: actions/checkout@0000000000000000000000000000000000000000 # v7
        with:
          ref: ${{ needs.check.outputs.commit }}"""
CHECKOUT_OWN = """      - uses: actions/checkout@0000000000000000000000000000000000000000 # v7
        with:
          persist-credentials: false"""
GIT_HANDED = """      - name: move to the given commit
        env:
          COMMIT: ${{ inputs.commit }}
        run: git checkout --detach "$COMMIT\""""
SETUP_GO = """      - uses: actions/setup-go@0000000000000000000000000000000000000000 # v6
        with:
          go-version-file: go.work"""
SETUP_GO_OFF = """      - uses: actions/setup-go@0000000000000000000000000000000000000000 # v6
        with:
          go-version-file: go.work
          cache: false"""
SETUP_GO_PR = """      - uses: actions/setup-go@0000000000000000000000000000000000000000 # v6
        with:
          cache: ${{ github.event_name == 'pull_request' && runner.environment == 'github-hosted' }}"""
SETUP_NODE = """      - uses: actions/setup-node@0000000000000000000000000000000000000000 # v6
        with:
          cache: ${{ runner.environment == 'github-hosted' && 'pnpm' || '' }}"""
CACHE = """      - uses: actions/cache@0000000000000000000000000000000000000000 # v5
        with:
          path: ~/x
          key: k"""
CACHE_RESTORE = """      - uses: actions/cache/restore@0000000000000000000000000000000000000000 # v5
        with:
          path: ~/x
          key: k"""
CACHE_PR_ONLY = """      - uses: actions/cache@0000000000000000000000000000000000000000 # v5
        if: github.event_name == 'pull_request'
        with:
          path: ~/x
          key: k"""


class Reader(unittest.TestCase):
    def test_refuses_a_cache_write_after_a_handed_ref(self):
        for steps in ((CHECKOUT_INPUT, SETUP_GO), (CHECKOUT_NEEDS, CACHE), (CHECKOUT_INPUT, SETUP_NODE),
                      (CHECKOUT_OWN, GIT_HANDED, SETUP_GO)):
            with self.subTest(steps=steps):
                self.assertEqual(len(violations(fixture(*steps), "fixture.yml")), 1)

    def test_admits_no_write_or_the_runs_own_commit(self):
        for steps in ((CHECKOUT_INPUT, SETUP_GO_OFF), (CHECKOUT_INPUT, SETUP_GO_PR), (CHECKOUT_INPUT, CACHE_RESTORE),
                      (CHECKOUT_INPUT, CACHE_PR_ONLY), (CHECKOUT_OWN, SETUP_GO, SETUP_NODE, CACHE),
                      (SETUP_GO, CHECKOUT_INPUT)):
            with self.subTest(steps=steps):
                self.assertEqual(violations(fixture(*steps), "fixture.yml"), [])

    def test_an_unknown_shape_fails(self):
        with self.assertRaises(Unsupported):
            violations("on: push\n", "fixture.yml")


class ShippedWorkflows(unittest.TestCase):
    def test_no_cache_write_after_a_handed_ref(self):
        files = shipped()
        self.assertIn("installer-matrix.yml", [p.name for p in files])
        self.assertIn("nightly.yml", [p.name for p in files])
        found = []
        for path in files:
            found += violations(path.read_text(), path.name)
        self.assertEqual(found, [])

    def test_the_draft_legs_move_only_to_the_release_tags_commit(self):
        text = (WORKFLOWS / "installer-matrix.yml").read_text()
        self.assertNotIn("ref: ${{ inputs.draft_commit }}", text)
        self.assertEqual(text.count('refs/tags/${DRAFT_RELEASE}^{commit}'), 2)

    def test_every_nightly_job_checks_out_the_runs_own_commit(self):
        text = (WORKFLOWS / "nightly.yml").read_text()
        for job, steps in jobs(text, "nightly.yml").items():
            for step in steps:
                if (key(step, "uses") or "").startswith("actions/checkout@"):
                    self.assertIsNone(nested(step, "with", "ref"), f"nightly.yml job {job} checks out a given ref")


if __name__ == "__main__":
    unittest.main()
