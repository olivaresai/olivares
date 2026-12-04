#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-connector-inventory.sh — the connector table of `docs/ai-context/CONNECTORS.md` covers
# EVERY connector with Go code, and names none that does not exist.
#
# ⛔ WHY IT EXISTS, with the case that brought it. On 2026-08-18 `connectors/grok` landed with its
#    code, its cells, its registration in `sources.go` and the three Go gates green — and **without a row
#    in the inventory**. No gate saw it: `check-connectors.sh` derives from the CODE and says
#    explicitly that it does so «rather than trusting docs/ai-context/CONNECTORS.md», which is the
#    right decision for classifying and leaves the table unwatched. A person caught it by reading.
#
#    An inventory that only a person reviews is not an inventory: it is a photo that ages. And it
#    ages toward the dangerous side — what is missing is not seen, whereas an extra row jars.
#
# ⛔ WHAT THIS GATE DOES **NOT** CHECK, stated here so its green is not read as a blessing of
#    the whole document: the "Summary" block carries more metrics, and this gate checks **only**
#    "Connector directories". The metrics derivable from the code (in-process source kind aliases
#    and source directories, plugin binaries, outbound connectors, roster providers, content
#    sources, libraries, integrations, directories without Go) are derived ONCE by
#    `check-public-counts.sh` (check_connectors_context) and compared with that table and with the
#    canonical sentence. Re-deriving them here would be a SECOND implementation, and two copies of
#    a predicate diverge: the trap `web-bundle-source-digest.sh` documents with its measurement.
#    Still unchecked here and there: the no-op Gather list, the source scaffolds, the Git-host
#    write adapter and the unclassified directories.
#
# Output: 0 the table covers the tree · 1 a row is missing or extra · 2 COULD NOT LOOK.
set -uo pipefail
LC_ALL=C
export LC_ALL

ROOT="${OLIVARES_CLONE:-$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd -P)}"
cd "$ROOT" 2>/dev/null || {
	echo "check-connector-inventory: ⛔ COULD NOT CHECK: missing $ROOT" >&2
	exit 2
}
DOC="${OLIVARES_CONNECTOR_INVENTORY:-docs/ai-context/CONNECTORS.md}"
DIR="${OLIVARES_CONNECTOR_DIR:-connectors}"

[ -r "$DOC" ] || {
	echo "check-connector-inventory: ⛔ COULD NOT CHECK: cannot read $DOC" >&2
	exit 2
}
[ -d "$DIR" ] || {
	echo "check-connector-inventory: ⛔ COULD NOT CHECK: missing $DIR/" >&2
	exit 2
}

DOC="$DOC" DIR="$DIR" python3 - <<'PY'
import os, re, sys

doc = os.environ["DOC"]
root_dir = os.environ["DIR"]

def cannot_check(msg):
    # «Could not look» is NOT «it is clean»: 2, never 1 and never 0.
    print(f"check-connector-inventory: ⛔ COULD NOT CHECK: {msg}", file=sys.stderr)
    sys.exit(2)

try:
    text = open(doc, encoding="utf8").read()
except OSError as exc:
    cannot_check(f"{doc} unreadable ({exc})")

# The table lives under «## Truth Table» and ends at the next level-2 heading. If the
# document is restructured, this does NOT guess: it says it could not look.
try:
    i = text.index("## Truth Table")
except ValueError:
    cannot_check(f"{doc} has no «## Truth Table» section — the table may have been renamed")
j = text.find("\n## ", i + 5)
block = text[i:] if j == -1 else text[i:j]

rows = set(re.findall(r"^\| `([^`]+)` \|", block, re.M))
if not rows:
    cannot_check(f"{doc}: the table has no recognizable rows — the scan would compare everything against zero")

# ⛔ THE DENOMINATOR IS «HAS GO CODE», NOT «IS A DIRECTORY». `connectors/backstage` is
#    TypeScript plugins and deliberately has NO row; it is the same «−1 non-Go» that
#    `check-public-counts.sh` subtracts when deriving the public figure. Requiring a row of it would make a correct
#    tree red, which is the fastest way for a gate to get switched off.
# ⛔ THE DENOMINATOR IS «HAS GO CODE», NOT «IS A DIRECTORY». `connectors/backstage` is
#    TypeScript plugins and deliberately has NO row; it is the same «−1 non-Go» that
#    `check-public-counts.sh` subtracts when deriving the public figure. Requiring a row of it would make a correct
#    tree red, which is the fastest way for a gate to get switched off.
#
# ⛔ AND THAT IS WHY THE DEPENDENCY DIRECTORIES ARE PRUNED. Measured on 2026-09-01, with a push dead
#    at 22 minutes: a worktree with the dependencies installed has
#    `connectors/backstage/node_modules/.pnpm/flatted@3.4.2/node_modules/flatted/golang/pkg/
#    flatted/flatted.go` — a `.go` INSIDE an npm package, untracked. Without the pruning, backstage
#    «had Go», lost its exemption and the gate turned a correct tree red: the SAME commit passed
#    or died depending on whether you had run `pnpm install`. A gate whose verdict depends on files
#    that are not the repository's gives different answers on two boxes with the same tree.
#    `vendor/` is NOT pruned: vendored Go code under a connector IS that connector's Go code.
VENDOR = {"node_modules", ".git", ".pnpm-store"}

dirs, no_go = set(), set()
try:
    for d in sorted(os.listdir(root_dir)):
        path = os.path.join(root_dir, d)
        if not os.path.isdir(path):
            continue
        has_go = False
        for _, subdirs, fs in os.walk(path):
            subdirs[:] = [x for x in subdirs if x not in VENDOR]
            if any(f.endswith(".go") for f in fs):
                has_go = True
                break
        (dirs if has_go else no_go).add(d)
except OSError as exc:
    cannot_check(f"could not traverse {root_dir}/ ({exc})")

if not dirs:
    cannot_check(f"no connectors with Go code under {root_dir}/ — this tree does not match the expected layout")

missing_rows = sorted(dirs - rows)
extra_rows = sorted(rows - dirs - no_go)

# The summary figure, which is the ONLY one in the «Summary» block that this gate covers (see header).
total_dirs = len(dirs) + len(no_go)
m = re.search(r"^\| Connector directories \| (\d+) \|", text, re.M)
bad_figure = None
if m and int(m.group(1)) != total_dirs:
    bad_figure = (int(m.group(1)), total_dirs)

if not missing_rows and not extra_rows and bad_figure is None:
    print(
        f"check-connector-inventory: OK — {len(rows)} row(s) cover the {len(dirs)} connector(s) "
        f"with Go ({len(no_go)} without Go, intentionally exempt: {', '.join(sorted(no_go)) or 'none'}). "
        f"The derivable Summary metrics are compared by scripts/check-public-counts.sh; the no-op Gather, scaffold, Git-host and unclassified rows are not checked."
    )
    sys.exit(0)

for c in missing_rows:
    print(
        f"check-connector-inventory: ⛔ `{c}` contains Go code but has no row in {doc} — "
        f"a connector without a row disappears from the inventory and requires manual discovery.",
        file=sys.stderr,
    )
for c in extra_rows:
    print(
        f"check-connector-inventory: ⛔ {doc} has a row for `{c}`, but {root_dir}/{c} is missing — "
        f"the table names something absent from the tree.",
        file=sys.stderr,
    )
if bad_figure:
    print(
        f"check-connector-inventory: ⛔ the summary says «Connector directories | {bad_figure[0]}», but "
        f"there are {bad_figure[1]}; this count is derived from the tree, not copied.",
        file=sys.stderr,
    )
sys.exit(1)
PY
