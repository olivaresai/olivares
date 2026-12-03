# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Groups the residue of the TMPDIRs into FAMILIES and flags those that look like a leak.

WHAT IT MEASURES, STATED WITHOUT FRILLS. It observes TWICE who is alive, takes a census of the first-level
entries of each root, discards those that a process holds, revalidates that the others still exist
at the time of deciding, and counts how many remain and how much they weigh. That is all it measures.

WHAT IT DOES NOT MEASURE, and that is why the verdict is called SUSPICION and not LEAK. It does not observe reappearances over
TIME: a single snapshot does not tell "this gate created 120 files just now" from "120 were left over from yesterday".
It does not know the creator. It does not prove that a family is a leak or that it is not a cache. A producer
that closes its descriptors between phases and reopens by name looks dead while it works.

⛔ THIS FILE CLAIMED "it has no false positives by construction". IT WAS FALSE, and an independent review of 2026-09-02
refuted it BY EXECUTION,
reproducing both directions of the error on the previous version:

  . live producer with no open descriptor at the instant of the snapshot      -> said LEAK
  . live `cwd` in a DESCENDANT of the entry, or executable in /proc/PID/exe -> said LEAK
  . 120 entries counted and DELETED before deciding                    -> said LEAK and claimed
                                                                            that "they are still there"
  . 119 orphans and ONE live sibling                                     -> absolved the 119
  . TMPDIR == /tmp, the root counted twice                            -> duplicated n and bytes
  . unreadable descendants                                             -> 0 MiB and CLEAN

Everything that follows is the answer to that contrast. What has NOT been resolved is said in the verdict
instead of being covered up: without a gate activity register (PID + temporary root) or without an age
window, cardinality and size cannot give a categorical verdict.
"""
import os
import re
import subprocess
import sys
from collections import defaultdict

listing, live_file = sys.argv[1], sys.argv[2]
RAIZ = os.environ["RAIZ"]


def integer(name, default):
    """A threshold that is not a number is COULD NOT CHECK, not a silent default."""
    v = os.environ.get(name, "")
    if v == "":
        return default
    try:
        n = int(v)
    except ValueError:
        print(
            "check-disk-residue: COULD NOT CHECK - %s=%r is not an integer." % (name, v),
            file=sys.stderr,
        )
        sys.exit(2)
    if n < 1:
        print(
            "check-disk-residue: COULD NOT CHECK - %s=%d must be >= 1." % (name, n),
            file=sys.stderr,
        )
        sys.exit(2)
    return n


N_MIN = integer("OLIVARES_RESIDUE_MIN_COUNT", 20)
MIB_MIN = integer("OLIVARES_RESIDUE_MIN_MIB", 50)
N_COUNT_ONLY = integer("OLIVARES_RESIDUE_COUNT_ONLY", 100)

with open(live_file, encoding="utf-8", errors="replace") as fh:
    raw_live = [x for x in fh.read().split("\n") if x]

# A live path covers the entry that contains it: a `cwd` in `family.X/sub/f` holds
# `family.X`. The canonical form is also kept, because /proc returns the resolved target
# while `find` enumerates the link.
live = set()
for v in raw_live:
    live.add(v)
    try:
        live.add(os.path.realpath(v))
    except OSError:
        pass


def held(path):
    """True if some process holds this entry or something below it."""
    cands = {path}
    try:
        cands.add(os.path.realpath(path))
    except OSError:
        pass
    for c in cands:
        if c in live:
            return True
        pref = c.rstrip("/") + "/"
        for v in live:
            if v.startswith(pref):
                return True
    return False


def family(base):
    """Normalizes the random segment of the `mktemp` templates that this house uses.

    Covers `name.XXXXXX`, `name-XXXXXX`, `name.XXXXXX.ext` and bare `mktemp`. It does NOT claim to
    cover every imaginable form: what it does not recognize stays as its own family and therefore
    does NOT fire, which is the safe direction to fail for an instrument that accuses.
    """
    f = re.sub(r"^tmp[A-Za-z0-9_]{6,12}$", "tmpXXXXXX", base)
    if f != base:
        return f
    f = re.sub(r"([._-])[A-Za-z0-9]{6,12}(\.[A-Za-z0-9]{1,5})$", r"\1XXXXXX\2", base)
    if f != base:
        return f
    return re.sub(r"([._-])[A-Za-z0-9]{6,12}$", r"\1XXXXXX", base)


class Coverage:
    """What could not be read is NOT turned into zero: it is counted and it degrades the verdict."""

    def __init__(self):
        self.unreadable = 0
        self.vanished = 0


cov = Coverage()
seen_inodes = set()


def weigh(path):
    """Real bytes. Deduplicates by (st_dev, st_ino): a hard link is not counted twice."""
    try:
        st = os.lstat(path)
    except OSError:
        cov.unreadable += 1
        return 0
    if os.path.islink(path):
        return 0
    if not os.path.isdir(path):
        key = (st.st_dev, st.st_ino)
        if key in seen_inodes:
            return 0
        seen_inodes.add(key)
        return st.st_size
    total = 0
    failures = []
    for root, _, files in os.walk(path, onerror=lambda e: failures.append(e)):
        for x in files:
            q = os.path.join(root, x)
            try:
                st = os.lstat(q)
            except OSError:
                cov.unreadable += 1
                continue
            key = (st.st_dev, st.st_ino)
            if key in seen_inodes:
                continue
            seen_inodes.add(key)
            total += st.st_size
    if failures:
        cov.unreadable += len(failures)
    return total


# --- census: the key carries the ROOT, so that two roots do not add up into a false family.
fam = defaultdict(lambda: [0, 0, 0])  # n, bytes, held-discarded
with open(listing, encoding="utf-8", errors="replace") as fh:
    paths = []
    for ln in fh.read().splitlines():
        if not ln:
            continue
        root, _, p = ln.partition("\t")
        paths.append((root, p))

for root, p in paths:
    if not os.path.lexists(p):          # revalidation: it disappeared between the census and the decision
        cov.vanished += 1
        continue
    key = (root, family(os.path.basename(p)))
    if held(p):                    # the ENTRY is discarded, not the whole family
        fam[key][2] += 1
        continue
    fam[key][0] += 1
    fam[key][1] += weigh(p)


def producer(f):
    """(where, None) if it can be attributed; (None, reason) if not. AMBIGUOUS if there are several."""
    pref = re.split(r"[._-]XXXXXX", f)[0]
    if f.startswith("tmpXXXXXX") or len(pref) < 4:
        return None, "no template: plain `mktemp` leaves no identifying name"
    # ⛔ `isdir(RAIZ/.git)` is NOT checked: IN A WORKTREE `.git` IS A FILE, not a
    # directory, and that guard left everything that ran from a worktree unattributed -which is
    # where every session runs-. Git is asked, which is the one that knows.
    try:
        chk = subprocess.run(
            ["git", "-C", RAIZ, "rev-parse", "--git-dir"],
            capture_output=True, text=True, timeout=30,
        )
    except Exception as e:
        return None, "COULD NOT CHECK: could not query git (%s)" % type(e).__name__
    if chk.returncode != 0:
        return None, "COULD NOT CHECK: %s is not a Git worktree" % RAIZ
    try:
        r = subprocess.run(
            ["git", "-C", RAIZ, "grep", "-n", "--", "mktemp.*" + re.escape(pref)],
            capture_output=True, text=True, timeout=60,
        )
    except Exception as e:
        return None, "COULD NOT CHECK: git grep could not run (%s)" % type(e).__name__
    if r.returncode not in (0, 1):
        return None, "COULD NOT CHECK: git grep exited %d" % r.returncode
    hits = []
    for ln in r.stdout.splitlines():
        parts = ln.split(":", 2)
        if len(parts) >= 3 and parts[0].startswith(("scripts/", ".githooks/", "Taskfile")):
            if re.search(re.escape(pref) + r"[._-]?X{4,}", parts[2]):   # the WHOLE template
                hits.append(parts[0] + ":" + parts[1])
    if not hits:
        return None, "no script in the tree creates this template: its producer is outside the tree"
    if len(hits) > 1:
        return "AMBIGUOUS: " + ", ".join(hits[:4]), None
    return hits[0], None


suspects = []
for (root, f), (n, sz, viv) in fam.items():
    mib = sz / 1048576
    if n >= N_COUNT_ONLY or (n >= N_MIN and mib >= MIB_MIN):
        suspects.append((n, mib, f, root, viv))
suspects.sort(key=lambda x: (-x[0], -x[1]))

header = "check-disk-residue: %d family/families . thresholds: %d x %d MiB, or %d by count" % (
    len(fam), N_MIN, MIB_MIN, N_COUNT_ONLY,
)
if cov.unreadable or cov.vanished:
    header += " . PARTIAL COVERAGE: %d unreadable, %d disappeared between scan and decision" % (
        cov.unreadable, cov.vanished,
    )
print(header)

if not suspects:
    if cov.unreadable:
        print(
            "check-disk-residue: COULD NOT CHECK - %d unreadable entry/entries: a CLEAN result from a "
            "partial read would be an unverified pass." % cov.unreadable,
            file=sys.stderr,
        )
        sys.exit(2)
    print("check-disk-residue: CLEAN - no family exceeds the thresholds among the entries that could be read.")
    sys.exit(0)

print("check-disk-residue: SUSPECTED LEAK - families their owners should inspect:", file=sys.stderr)
for n, mib, f, root, viv in suspects:
    loc, reason = producer(f)
    who = loc if loc else "UNATTRIBUTED (%s)" % reason
    extra = " [%d live entry/entries excluded]" % viv if viv else ""
    print("    %5d x %-34s %8.1f MiB  in %s%s   %s" % (n, f, mib, root, extra, who), file=sys.stderr)
print(
    "  SUSPECTED, not a proven leak: this measures count and size in one snapshot. It does not track\n"
    "  recurrence over time or identify the creator; a producer that closes handles between phases\n"
    "  appears inactive while working. A definitive result requires activity records or entry ages.",
    file=sys.stderr,
)
sys.exit(1)
