#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-launch-counts.sh — the launch material declares its OWN counts, and nobody tied them down.
#
# ⛔ WHY IT EXISTS, measured on 2026-08-19 and not assumed. Several pieces of `docs/launch/` publish a
#    number ABOUT THEMSELVES: the Show HN title says «(77 chars)», every tweet carries «— 255 chars»,
#    the Product Hunt description carries «<!-- 257 chars -->». That number is the ONLY check
#    that the piece fits the cap of its platform, because nobody is going to recount by hand on the day of
#    the launch: it is read once and trusted.
#
#    When the «Claude-first» framing was withdrawn (AGT-08), four of those pieces had to be rewritten, and the
#    coupling bit immediately: `docs/launch/README.md` described the package in THREE places
#    and TWO of them fixed «77 chars» of the old title. The handoff listed only one. The other two
#    showed up when re-measuring, not when reading.
#
#    A stale count does not fail loudly: it **certifies**. `SHOW-HN-DRYRUN.md` is a rehearsal
#    record — its entire value is that the numbers are true. A record that declares 77 on a
#    title of 79 warns of nothing; it takes as validated a cap that has no longer been checked.
#
# ⭐ AND HERE THE RIGHT INSTRUMENT IS NOT A CEILING, it is an EQUALITY, which is what makes it stable.
#    What is watched is not «how many characters it has» —that changes legitimately every time someone improves
#    a sentence— but that **what is declared matches what is real**. That invariant does not oscillate: it only
#    breaks when someone edits the text and forgets the number, which is exactly the failure to catch.
#
# ⚠ AND IT CHECKS THE OTHER HALF, which is the one that gets forgotten: that the title tabulated in the record EXISTS
#    literally in `show-hn.md`. Without that, the record can be internally coherent —79 chars and its
#    string measures 79— and still be validating a title that nobody is going to publish anymore.
#
# Exit: 0 green · 1 finding · 2 COULD NOT LOOK (deny-closed: a file is missing, python3 is missing,
# or the census comes out empty — «could not look» is never reported as «it is clean»).

set -uo pipefail
cd "$(dirname "$0")/.." || { echo "check-launch-counts: cannot reach the repository root" >&2; exit 2; }

command -v python3 >/dev/null 2>&1 || {
  echo "check-launch-counts: 2 · COULD NOT CHECK — python3 is not installed" >&2; exit 2; }

DIR="${LAUNCH_DIR:-docs/launch}"
for f in show-hn.md SHOW-HN-DRYRUN.md social-threads.md product-hunt.md reddit-pack.md; do
  [ -r "$DIR/$f" ] || { echo "check-launch-counts: 2 · COULD NOT CHECK — missing $DIR/$f" >&2; exit 2; }
done

LAUNCH_DIR="$DIR" python3 - <<'PYCHECK'
import io, os, re, sys

D = os.environ["LAUNCH_DIR"]
read = lambda n: io.open(os.path.join(D, n), encoding="utf-8").read()
bad, checked = [], 0

showhn  = read("show-hn.md")
dryrun  = read("SHOW-HN-DRYRUN.md")
social  = read("social-threads.md")
ph      = read("product-hunt.md")
reddit  = read("reddit-pack.md")

# 1 · Show HN rehearsal record: declared == real, under the cap, and the title EXISTS in show-hn.md
for m in re.finditer(r"^\| `(Show HN:[^`]+)` \| \*\*(\d+)\*\* \| (\d+) \|", dryrun, re.M):
    title, declared, limit = m.group(1), int(m.group(2)), int(m.group(3))
    checked += 1
    if len(title) != declared:
        bad.append("SHOW-HN-DRYRUN.md declares %d, but the title has %d characters: %s" % (declared, len(title), title))
    if declared > limit:
        bad.append("SHOW-HN-DRYRUN.md: %d exceeds the limit %d: %s" % (declared, limit, title))
    if title not in showhn:
        bad.append("SHOW-HN-DRYRUN.md lists a title absent from show-hn.md: %s" % title)

# 2 · social threads: each post declares its length; the convention is len() of the code block
for m in re.finditer(r"\*\*(\d+)/ \([^)]*\) — (\d+) chars\*\*\n```\n(.*?)\n```", social, re.S):
    n, declared, body = m.group(1), int(m.group(2)), m.group(3)
    checked += 1
    if len(body) != declared:
        bad.append("social-threads.md post %s declares %d but measures %d" % (n, declared, len(body)))
    if len(body) > 280:
        bad.append("social-threads.md post %s has %d characters, above the 280-character limit" % (n, len(body)))

# 3 · Product Hunt: tagline con su tope inline, descripcion con su tope y su recuento en comentario
m = re.search(r"\*\*Tagline\*\* \(≤(\d+) chars[^)]*\)\n(.+)", ph)
if m:
    checked += 1
    if len(m.group(2)) > int(m.group(1)):
        bad.append("product-hunt.md tagline measures %d, limit %s" % (len(m.group(2)), m.group(1)))
m = re.search(r"\*\*Description\*\* \(≤(\d+) chars\)\n(.+)\n<!-- (\d+) chars", ph)
if m:
    checked += 1
    limit, text, declared = int(m.group(1)), m.group(2), int(m.group(3))
    if len(text) != declared:
        bad.append("product-hunt.md description declares %d but measures %d" % (declared, len(text)))
    if len(text) > limit:
        bad.append("product-hunt.md description measures %d, limit %d" % (len(text), limit))

# 4 · Reddit: the title cap belongs to the platform (300), it is not declared in the file
for m in re.finditer(r"^\*\*Title:\*\* (.+)$", reddit, re.M):
    checked += 1
    if len(m.group(1)) > 300:
        bad.append("reddit-pack.md title measures %d, limit 300: %s" % (len(m.group(1)), m.group(1)[:60]))

# population floor: an empty census means the format changed, NOT that it is clean
if checked < 12:
    print("check-launch-counts: 2 · COULD NOT CHECK — only %d counts found "
          "(expected >=12); the material's format may have changed" % checked, file=sys.stderr)
    sys.exit(2)

if bad:
    for b in bad:
        print("check-launch-counts: ⛔ %s" % b, file=sys.stderr)
    print("check-launch-counts: 1 · %d count(s) do not match out of %d checked" % (len(bad), checked), file=sys.stderr)
    sys.exit(1)

print("check-launch-counts: ✔ %d declared counts match the actual text" % checked)
sys.exit(0)
PYCHECK
