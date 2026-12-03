#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# subst-once.py — ANCHORED substitution for mutation batteries, and the half that matters
# is that it FAILS when the anchor is not there.
#
# ⛔ WHY IT EXISTS. A mutant that does not apply is not a weak case: it is a case that
# PASSES the gate without having tested it, and from the outside it reads the same as a mutant that the
# gate caught. In this repository it has already cost taking a blind control as «verified»
# (`a-mutant-that-does-not-apply-reports-the-gate-as-blind`). `sed` cannot tell
# «I substituted» from «I found nothing»: its rc is 0 in both cases.
#
# And it does not use PyYAML although its usual subject is YAML: PyYAML is not in any container
# of this project and there is no `pip` or `ensurepip` (measured on 2026-08-19,
# `scripts/check-ci-env-reach.sh:17-23`). Here it only does anchored text substitution; the one
# that really parses YAML is the Go guard that the battery exercises.
#
# USAGE
#   subst-once.py <file> <anchor> <replacement>
#   subst-once.py --move-step <workflow-file> <step-name-fragment>
#
# The second mode moves a GitHub Actions step to the END of its list of steps, without
# touching anything else. It exists to test ORDER invariants, which are the ones that a
# presence check does not see.
#
# Exit: 0 substituted · 1 the anchor was not there (or the step could not be isolated).
import re
import sys


def die(msg: str) -> None:
    print(f"subst-once: {msg}", file=sys.stderr)
    raise SystemExit(1)


def move_step(path: str, needle: str) -> None:
    text = open(path, encoding="utf-8").read()
    # A step starts at `      - name: …` and ends where the next `      - ` of
    # the same indentation starts, or at the end of the file.
    pattern = re.compile(
        r"^      - name: [^\n]*" + re.escape(needle) + r"[^\n]*\n(?:(?!^      - ).*\n)*",
        re.M,
    )
    m = pattern.search(text)
    if not m:
        die(f"cannot isolate a step whose name contains {needle!r} in {path}")
    step = m.group(0)
    rest = text[: m.start()] + text[m.end():]
    if not rest.endswith("\n"):
        rest += "\n"
    # ⛔ AT THE END OF ITS OWN JOB, NOT AT THE END OF THE FILE. Until 2026-09-02 this
    # appended at the end of the text, and it was CORRECT BY ACCIDENT: the job being mutated
    # was the last one in the file. When a second apply job (`apply-production`) was added, the
    # moved step landed INSIDE the next job — so the mutant no longer tested
    # the order: it tested the absence, and two cases of the battery started naming another guard.
    # A mutant that is applied in the wrong place does not fail noisily: it changes the subject.
    boundary = re.compile(r"^  [A-Za-z0-9_-]+:", re.M).search(rest, m.start())
    cut = boundary.start() if boundary else len(rest)
    open(path, "w", encoding="utf-8").write(rest[:cut] + step + rest[cut:])


def main() -> None:
    argv = sys.argv[1:]
    if argv and argv[0] == "--move-step":
        if len(argv) != 3:
            die("usage: subst-once.py --move-step <file> <step-name-fragment>")
        move_step(argv[1], argv[2])
        return
    if len(argv) != 3:
        die("usage: subst-once.py <file> <anchor> <replacement>")
    path, anchor, replacement = argv
    text = open(path, encoding="utf-8").read()
    if anchor not in text:
        die(f"anchor absent in {path}: {anchor[:120]!r}")
    open(path, "w", encoding="utf-8").write(text.replace(anchor, replacement, 1))


if __name__ == "__main__":
    main()
