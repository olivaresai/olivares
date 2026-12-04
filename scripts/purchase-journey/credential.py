#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Read `olivares license verify -o json` output: the credential's issue time and its earliest active lease.

    python3 -I credential.py VERIFY.json

Prints one line: issued_at lease_until lease_until_epoch issuance_phase ("-" for a missing field).
A term credential (issuance_phase term, after the refund window) has no lease: the line is
issued_at expires_at - term, with the grant's expires_at (its paid_through) in the second field.
Exit 1 when the file holds no credential with an active grant that has a lease_until or is in the term phase.
"""
import calendar
import json
import sys
import time

d = json.load(open(sys.argv[1], encoding="utf-8"))
cred = d.get("credential") or {}
grants = [g for g in cred.get("grants") or [] if g.get("active", True) and g.get("lease_until")]
if not grants:
    term = [g for g in cred.get("grants") or [] if g.get("active", True) and g.get("issuance_phase") == "term"]
    if not term:
        sys.exit("credential: no active grant with a lease_until, and none in the term phase")
    print(cred.get("issued_at") or "-", min(g.get("expires_at") or "-" for g in term), "-", "term")
    sys.exit(0)
first = min(grants, key=lambda g: g["lease_until"])
epoch = calendar.timegm(time.strptime(first["lease_until"][:19], "%Y-%m-%dT%H:%M:%S"))
print(cred.get("issued_at") or "-", first["lease_until"], epoch, first.get("issuance_phase") or "-")
