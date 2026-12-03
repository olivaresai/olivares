#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-primitive-restyle-ratchet.sh - the baseline of the console's primitive-restyle rule only falls.
#
# web/eslint-rules/primitive-restyle-baseline.json lists, per file, the sites that restyled a primitive
# before the rule existed (web/eslint-rules/no-primitive-restyle.js, registered in web/eslint.config.js).
# The rule and its test hold the counts exact against the tree, but a count that is checked only against
# itself can be raised in the same diff that adds the site: the new baseline authorizes itself. This
# compares the committed file with the one at the base (refs/remotes/origin/main, which a pull request's
# merge commit points at HEAD^1, as the format ratchet's step sets it) and refuses a file whose count
# rose and a file that is new, whatever the new baseline says. A file git sees as renamed since the base
# (git diff --find-renames) keeps its count under the new name: its row moves with it, and a row that
# moved is held to the count the old name had. A copied or split file is new.
#
#   scripts/check-primitive-restyle-ratchet.sh [BASELINE [LABEL [HINT]]]
#
# With no argument it holds the restyle baseline. scripts/check-class-ratchets.sh runs it again, told the
# tone-box and the text-px baselines, a name for each in its messages and what to do
# instead of raising a number: one comparison, three baselines.
#
# Exit 0: no file rose (a lower count or a deleted row is the ratchet working); 1: a count rose or a file
# was added; 2: could not look (origin/main is not a ref, the baseline cannot be read, it is not JSON).
# "Could not look" is never a pass. A baseline absent at the base is an initial landing, said as such.
set -uo pipefail

HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)"
LABEL="${2:-primitive-restyle-ratchet}"
# shellcheck source=lib/git-env.sh
. "$HERE/lib/git-env.sh" || {
	echo "$LABEL: COULD NOT LOOK: cannot source $HERE/lib/git-env.sh (git isolation)" >&2
	exit 2
}
ROOT="$(cd "$HERE/.." && pwd)"
BASELINE="${1:-web/eslint-rules/primitive-restyle-baseline.json}"
HINT="${3:-use the variant of the primitive, or add one to components/ui, instead of raising a number.}"
BASE_REF="origin/main"

if [ ! -r "$ROOT/$BASELINE" ]; then
	echo "$LABEL: COULD NOT LOOK: cannot read $BASELINE" >&2
	exit 2
fi
if ! git -C "$ROOT" rev-parse --verify --quiet "$BASE_REF^{commit}" >/dev/null 2>&1; then
	echo "$LABEL: COULD NOT LOOK: $BASE_REF is not a ref here; on a pull request's merge" >&2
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

# Renames under web/ since the base, as NUL-separated «R<score> old new» triples (tracked files, the
# working tree included); an empty list when git cannot say is only stricter: every moved row is new.
RENAMES="$(git -C "$ROOT" diff --find-renames --name-status -z "$BASE_REF" -- web 2>/dev/null | tr '\0' '\n')"

RENAMES="$RENAMES" BASE_JSON="$BASE_JSON" python3 - "$ROOT/$BASELINE" "$BASE_STATE" "$BASE_REF" "$LABEL" "$HINT" <<'PY'
import json, os, sys

path, state, ref, label, hint = sys.argv[1:6]


def load(text, what):
    try:
        data = json.loads(text)
        if not isinstance(data, dict) or any(
                not isinstance(k, str) or type(v) is not int or v < 1 for k, v in data.items()):
            raise ValueError("not an object of file -> positive whole count")
        return data
    except ValueError as error:
        print(f"{label}: COULD NOT LOOK: {what} is unreadable: {error}", file=sys.stderr)
        sys.exit(2)


with open(path, encoding="utf-8") as stream:
    now = load(stream.read(), "the baseline")
total_now = sum(now.values())
if state == "absent":
    print(f"{label}: the baseline is absent from {ref}; initial landing, "
          f"{total_now} site(s) in {len(now)} file(s), nothing to compare")
    sys.exit(0)
base = load(os.environ["BASE_JSON"], f"the baseline at {ref}")
total_base = sum(base.values())

# The base row a file's count is held to: its own, or the row of the name it had at the base when git sees
# a rename and that old row is gone from the new baseline (a row moved with its file).
fields = os.environ.get("RENAMES", "").split("\n")
moved = {}
i = 0
while i < len(fields):
    status = fields[i]
    if status.startswith(("R", "C")) and i + 2 < len(fields):
        old, new = (p.removeprefix("web/") for p in fields[i + 1:i + 3])
        if status.startswith("R"):
            moved[new] = old
        i += 3
    else:
        i += 2


def held(f):
    if f in base:
        return base[f], None
    old = moved.get(f)
    if old in base and old not in now:
        return base[old], old
    return 0, None


for f in sorted(now):
    before, old = held(f)
    if old is not None:
        print(f"{label}: {old} moved to {f}; its row is held to {before}")
raised = sorted((f, held(f)[0], n) for f, n in now.items() if n > held(f)[0])
print(f"{label}: {total_now} site(s) in {len(now)} file(s); at {ref} {total_base} in {len(base)}")
if raised:
    print(f"{label}: the baseline rose in {len(raised)} file(s); it can only fall:")
    for f, before, after in raised:
        print(f"  {f}: {before} -> {after}" + ("  (a file the baseline did not hold)" if before == 0 else ""))
    print(f"{label}: {hint}")
    sys.exit(1)
fell = total_base - total_now
print(f"{label}: no file rose" + (f"; the baseline fell by {fell}" if fell > 0 else ""))
PY
exit $?
