#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-state-adapters-ratchet.sh - the baseline of direct state-adapter importers only falls.
#
# web/src/components/ui/state-adapters.baseline.json lists the files (relative to web/src) that imported
# EmptyState or AsyncSection directly before StateBlock became the one way in (QueryErrorState is the one
# mapping of a failed read, not an adapter: the census says why). The census
# (web/src/components/ui/state-adapters.census.test.ts) holds the list exact against the tree, but a list
# checked only against itself can grow in the same diff that adds the importer: the new baseline authorizes
# itself. This compares the committed list with the one at the base (refs/remotes/origin/main, which a pull
# request's merge commit points at HEAD^1, as the format ratchet's step sets it) and refuses a file the base
# did not hold, whatever the new baseline says. A file git sees as renamed since the base (git diff
# --find-renames) keeps its row under the new name when the old row is gone; a copied or split file is new.
#
#   scripts/check-state-adapters-ratchet.sh
#
# Exit 0: no file was added (a deleted row is the ratchet working); 1: a file was added; 2: could not look
# (origin/main is not a ref, the baseline cannot be read, it is not a JSON list of paths).
# "Could not look" is never a pass. A baseline absent at the base is an initial landing, said as such.
set -uo pipefail

HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)"
# shellcheck source=lib/git-env.sh
. "$HERE/lib/git-env.sh" || {
	echo "state-adapters-ratchet: COULD NOT LOOK: cannot source $HERE/lib/git-env.sh (git isolation)" >&2
	exit 2
}
ROOT="$(cd "$HERE/.." && pwd)"
BASELINE="web/src/components/ui/state-adapters.baseline.json"
BASE_REF="origin/main"

if [ ! -r "$ROOT/$BASELINE" ]; then
	echo "state-adapters-ratchet: COULD NOT LOOK: cannot read $BASELINE" >&2
	exit 2
fi
if ! git -C "$ROOT" rev-parse --verify --quiet "$BASE_REF^{commit}" >/dev/null 2>&1; then
	echo "state-adapters-ratchet: COULD NOT LOOK: $BASE_REF is not a ref here; on a pull request's merge" >&2
	echo "  commit set it first: git update-ref refs/remotes/origin/main HEAD^1" >&2
	exit 2
fi

BASE_JSON=""
BASE_STATE="present"
if BASE_JSON="$(git -C "$ROOT" show "$BASE_REF:$BASELINE" 2>/dev/null)"; then
	:
else
	BASE_JSON=""
	BASE_STATE="absent"
fi

# Renames under web/src since the base, as NUL-separated «R<score> old new» triples (tracked files, the
# working tree included); an empty list when git cannot say is only stricter: every moved row is new.
RENAMES="$(git -C "$ROOT" diff --find-renames --name-status -z "$BASE_REF" -- web/src 2>/dev/null | tr '\0' '\n')"

RENAMES="$RENAMES" BASE_JSON="$BASE_JSON" python3 - "$ROOT/$BASELINE" "$BASE_STATE" "$BASE_REF" <<'PY'
import json, os, sys

path, state, ref = sys.argv[1:4]


def load(text, what):
    try:
        data = json.loads(text)
        if not isinstance(data, list) or any(not isinstance(f, str) or not f for f in data):
            raise ValueError("not a list of file paths")
        return set(data)
    except ValueError as error:
        print(f"state-adapters-ratchet: COULD NOT LOOK: {what} is unreadable: {error}", file=sys.stderr)
        sys.exit(2)


with open(path, encoding="utf-8") as stream:
    now = load(stream.read(), "the baseline")
if state == "absent":
    print(f"state-adapters-ratchet: the baseline is absent from {ref}; initial landing, "
          f"{len(now)} file(s), nothing to compare")
    sys.exit(0)
base = load(os.environ["BASE_JSON"], f"the baseline at {ref}")

fields = os.environ.get("RENAMES", "").split("\n")
moved = {}
i = 0
while i < len(fields):
    status = fields[i]
    if status.startswith(("R", "C")) and i + 2 < len(fields):
        old, new = (p.removeprefix("web/src/") for p in fields[i + 1:i + 3])
        if status.startswith("R"):
            moved[new] = old
        i += 3
    else:
        i += 2

added = []
for f in sorted(now):
    if f in base:
        continue
    old = moved.get(f)
    if old in base and old not in now:
        print(f"state-adapters-ratchet: {old} moved to {f}; its row moves with it")
        continue
    added.append(f)
print(f"state-adapters-ratchet: {len(now)} file(s); at {ref} {len(base)}")
if added:
    print(f"state-adapters-ratchet: the baseline gained {len(added)} file(s); it can only fall:")
    for f in added:
        print(f"  {f}  (a file the baseline did not hold)")
    print("state-adapters-ratchet: draw the state with StateBlock instead of adding the file to the baseline.")
    sys.exit(1)
fell = len(base) - len(now)
print("state-adapters-ratchet: no file was added" + (f"; the baseline fell by {fell}" if fell > 0 else ""))
PY
exit $?
