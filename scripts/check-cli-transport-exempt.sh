#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-cli-transport-exempt.sh — every network path of `cmd/olivares` goes through `cliTransport`
# or DECLARES IN WRITING why it does not.
#
# ⛔ WHY THIS SCRIPT EXISTS IF THERE IS ALREADY A TEST THAT CHECKS IT.
#
# `TestOnlyOneCLITransport` still exists and is still the integration witness. But on
# 2026-08-25 where it lives was measured: `test:functional` is NOT in the pre-push hook —neither in the
# fast ones nor in the heavy one— and only runs in `mainline-ci.yml:1109`, which fires **on push to
# `main`**. ⇒ the author of a network path **had no way to see their own red until after
# landing**. The red of was nobody's carelessness: it was the geography of the control.
#
# This scan is glob + line comparison: no engine, no DB, no network. Nothing justifies it
# living an hour away from the author.
#
# ⛔ ADJACENCY IS PART OF THE CONTRACT, and that is why it is documented here and NAMED in the failure.
#
# The original test looked at a FIXED WINDOW of six lines above. That bit silently:
# `cmd_upgrade.go:644-649` was at distance 5 —ONE line from breaking— with the CORRECT
# exemption in place, and the message said it was missing. An undocumented limit bites where it
# hurts most: on a well-written exemption.
#
# The rule here has NO number: **the marker goes in the CONTIGUOUS COMMENT BLOCK
# immediately above the `http.Client{`**.
#
# ⛔ And it is not plainly «equivalent», which is how I first wrote it: it is an IMPROVEMENT, not a
# refactor. Measured over the three exemptions that exist TODAY it gives the same verdict on all three
# —the distance IS the size of the block in cmd_upgrade (5), haleaderlabel (4) and mcpgateway (3)—
# but they **diverge on cases that are not yet written**. Saying so matters: an «it is equivalent»
# gets cited tomorrow to NOT re-measure when someone writes the first divergent case.
#
#   equivalent over the measured corpus (3/3) · STRICTLY MORE DEMANDING outside it ·
#   and that extra demand is the intention, not a side effect.
#
# Moreover:
#   · it does not run out: a comment that grows does not break its own exemption;
#   · it is the rule that people already believe exists («the marker goes in the comment of this
#     client»), not an approximation with a number;
#   · and it is STRICTER where it matters: a marker separated by a line of CODE no longer
#     counts, even if it is three lines away.
#
# Three answers, never two:  0 clean · 1 finding · 2 could not look.
set -u -o pipefail

ROOT="${1:-$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")/.." && pwd)}"
PKG="$ROOT/cmd/olivares"
MARKER="cli-transport-exempt:"
REASON_MIN=10   # a bare marker is not a justification: «someone typed the magic word»

if [ ! -d "$PKG" ]; then
	printf 'check-cli-transport-exempt: ⛔ COULD NOT CHECK: missing %s\n' "$PKG" >&2
	exit 2
fi

# ⛔ POPULATION FLOOR. Without it, a glob that sees nothing comes out CLEAN — the comfortable zero. The original
# test carries the same floor and for the same reason.
N=$(find "$PKG" -maxdepth 1 -name '*.go' ! -name '*_test.go' | wc -l)
if [ "$N" -lt 50 ]; then
	printf 'check-cli-transport-exempt: ⛔ COULD NOT CHECK: the glob sees %d .go files, but the\n' "$N" >&2
	printf '  package contains dozens. A scan that cannot read the package cannot report it as clean.\n' >&2
	exit 2
fi

OUTPUT=$(ROOT="$PKG" MARKER="$MARKER" REASON_MIN="$REASON_MIN" python3 - <<'PY'
import glob, io, os, sys
root = os.environ["ROOT"]; marker = os.environ["MARKER"]; rmin = int(os.environ["REASON_MIN"])
bad = []
for path in sorted(glob.glob(os.path.join(root, "*.go"))):
    base = os.path.basename(path)
    if base.endswith("_test.go") or base == "clitransport.go":
        continue
    lines = io.open(path, encoding="utf-8", errors="replace").read().split("\n")
    for i, l in enumerate(lines):
        if "http.Client{" not in l:
            continue
        # the CONTIGUOUS COMMENT BLOCK right above: it climbs while the line is
        # a comment or blank; the first line of CODE closes the block.
        exempt = False
        # ⛔ IT STARTS ON THE CLIENT'S OWN LINE, not above it. A marker at the END of that
        # line is as attached to the statement as the comment above it, and the declaredExempt
        # test (clitransport_single_test.go:71, `for i := idx`) already exempted it.
        # Starting at i-1 made the TWO gates disagree about the SAME file.
        # Measured on 2026-08-25 on the real tree, injecting the marker at the end of the
        # client's line: its test rc=0 (exempts it) and this one rc=1 (accuses it) -- printing
        # the reason on the same line of which it said it did not have it.
        j = i
        while j >= 0:
            s = lines[j].strip()
            if j != i and not (s.startswith("//") or s == ""):
                break
            pos = lines[j].find(marker)
            if pos >= 0:
                reason = lines[j][pos + len(marker):].strip()
                exempt = len(reason) >= rmin
                break
            j -= 1
        if not exempt:
            bad.append("%s:%d: %s" % (base, i + 1, l.strip()))
print("\n".join(bad))
PY
) || { printf 'check-cli-transport-exempt: ⛔ COULD NOT CHECK: scan failed\n' >&2; exit 2; }

if [ -n "$OUTPUT" ]; then
	printf 'check-cli-transport-exempt: ⛔ %d network path(s) create their own http.Client without\n' \
		"$(printf '%s\n' "$OUTPUT" | grep -c .)" >&2
	printf '  using cliTransport or declaring a reason:\n' >&2
	printf '%s\n' "$OUTPUT" | sed 's/^/    /' >&2
	printf '\n  To declare it: put `// %s <reason of at least %d characters>` in the contiguous\n' "$MARKER" "$REASON_MIN" >&2
	printf '  comment block immediately above `http.Client{`. Adjacency is part of the\n' >&2
	printf '  contract: a code line between the marker and the client breaks the block, so\n' >&2
	printf '  the exemption does not apply. There is no line limit; the entire block counts.\n' >&2
	exit 1
fi

printf 'check-cli-transport-exempt: CLEAN — %d file(s) scanned; every network path uses\n' "$N"
printf '  cliTransport or declares its reason in the adjacent comment.\n'
exit 0
