#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Small judgments of the purchase journey that a shell regex got wrong or could not test.

    python3 -I checks.py cause FILE          exit 0 when FILE holds a sentence the engine prints for a lapsed renewal
    python3 -I checks.py archive NAME ARCH [VERSION]
                                              exit 0 when NAME is the release archive olivares_<version>_linux_<arch>.tar.gz

The sentences are the engine's own, so a correct product passes:
  * core/license/entitlement.go NotRenewedSentence (the instance lease ended without a renewal);
  * the credential lapse sentence (status `message`, the license card's `renewal_diagnostic`).
Each names the cause (the license service could not be reached or the renewal did not complete) and the next step
(connect this server, restore the connection).
"""
import re
import sys

SENTENCES = (
    "license renewal could not complete with the service; restore the connection so automatic renewal can retry.",
    "license not renewed: connect this server to renew",
)


def cause(path):
    text = " ".join(open(path, encoding="utf-8", errors="replace").read().lower().split())
    return any(s in text for s in SENTENCES)


def archive(name, arch, version=""):
    m = re.fullmatch(r"olivares_([0-9][0-9A-Za-z.+~-]*)_linux_([a-z0-9]+)\.tar\.gz", name)
    return bool(m) and m.group(2) == arch and (version == "" or m.group(1) == version)


def main(argv):
    if len(argv) == 3 and argv[1] == "cause":
        return 0 if cause(argv[2]) else 1
    if len(argv) in (4, 5) and argv[1] == "archive":
        return 0 if archive(argv[2], argv[3], argv[4] if len(argv) == 5 else "") else 1
    sys.exit(__doc__)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
