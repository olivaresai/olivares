#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-launch-image-refs.sh — no image in the launch material points to a missing file.
#
# ⛔ WHY IT IS A GATE AND NOT A ONE-TIME PROBE. C-27 of the release criteria asks for «0
#    references to nonexistent images», and until today it was measured by hand. A check that only
#    exists in the head of whoever ran it does not run again: on 2026-08-18 the material had NINE
#    broken and nobody knew because nothing looked.
#
# ⛔⛔ AND IT EXCLUDES CODE SPANS, which is half of the work. My first measurement counted as broken
#     `![...](./assets/*.png)` inside a `` ` `` in `reddit-pack.md`, where the text QUOTES the
#     syntax to explain a rule —«Images must be real, hosted captures — not placeholders»—.
#     It is not a reference: it is prose about references. I published «nine broken» and one was my own
#     regex reading documentation as if it were markup.
#
# ⚠ AND THE ABSENCE OF THE FILE IS NOT THE ONLY POSSIBLE FAILURE, even though it is the one this measures. An image
#   that EXISTS may not support what its `alt` claims —`killswitch-light.png` said «No active
#   stops» under a caption that announced the ENGAGED stop—, and no script decides that. This gate
#   answers «is the file there?»; the other judgment belongs to whoever looks at the image, and its record lives in
#   `docs/launch/assets/README.md`.
#
# Exit: the list of broken ones · rc 0 green · 1 there are new broken ones · 2 COULD NOT LOOK.
set -uo pipefail
LC_ALL=C
export LC_ALL

ROOT="${OLIVARES_CLONE:-$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd -P)}"
cd "$ROOT" 2>/dev/null || {
	echo "check-launch-image-refs: ⛔ COULD NOT CHECK: missing $ROOT" >&2
	exit 2
}
DIR="${OLIVARES_LAUNCH_DIR:-docs/launch}"
DECLARED_FILE="${OLIVARES_LAUNCH_IMG_DEBT:-docs/launch/broken-image-refs.tsv}"

[ -d "$DIR" ] || {
	echo "check-launch-image-refs: ⛔ COULD NOT CHECK: missing $DIR/" >&2
	exit 2
}

python3 - "$DIR" "$DECLARED_FILE" <<'PY'
import os, re, sys, glob

dir_, debt_path = sys.argv[1], sys.argv[2]
source_files = sorted(glob.glob(os.path.join(dir_, '**', '*.md'), recursive=True))
# POSITIVE CONTROL: zero files is not «zero broken», it is not having looked.
if not source_files:
    print(f'check-launch-image-refs: ⛔ COULD NOT CHECK: no .md files in {dir_}/', file=sys.stderr)
    raise SystemExit(2)

# Code spans are DELETED before searching, so that prose that QUOTES the syntax does not count.
SPAN = re.compile(r'`[^`\n]*`')
IMG = re.compile(r'!\[([^\]]*)\]\(([^)\s]+)')

broken_refs, total = [], 0
for f in source_files:
    text = SPAN.sub('', open(f, encoding='utf8', errors='replace').read())
    for m in IMG.finditer(text):
        alt, ref = m.group(1), m.group(2)
        total += 1
        if ref.startswith(('http://', 'https://', 'data:')):
            continue
        target = os.path.normpath(os.path.join(os.path.dirname(f), ref))
        if not os.path.exists(target):
            broken_refs.append((f, ref, alt))

declared_refs = set()
if os.path.exists(debt_path):
    for line in open(debt_path, encoding='utf8'):
        line = line.rstrip('\n')
        if not line.strip() or line.lstrip().startswith('#'):
            continue
        fields = line.split('\t')
        if len(fields) < 3 or not fields[2].strip():
            print(f'check-launch-image-refs: ⛔ COULD NOT CHECK: line without a reason in {debt_path}: {line!r}',
                  file=sys.stderr)
            raise SystemExit(2)
        declared_refs.add((fields[0], fields[1]))

new_broken = [r for r in broken_refs if (r[0], r[1]) not in declared_refs]
gone = sorted(declared_refs - {(r[0], r[1]) for r in broken_refs})

print(f'check-launch-image-refs: {total} image reference(s) · {len(broken_refs)} broken · '
      f'{len(declared_refs)} declared')
rc = 0
for f, ref, alt in new_broken:
    print(f'check-launch-image-refs: ⛔ {f} → {ref}', file=sys.stderr)
    print(f'    alt: {alt[:100]}', file=sys.stderr)
    rc = 1
if new_broken:
    print('  Capture the image, or declare the missing references in ' + debt_path + ' with a reason; an unexplained absence is'
          ' with a reason; an unexplained absence is indistinguishable from an oversight.', file=sys.stderr)
for f, ref in gone:
    print(f'check-launch-image-refs: ⛔ declared as missing but now exists: {f} → {ref}', file=sys.stderr)
    rc = 1
if gone:
    print('  Remove it from the backlog in this commit: a list that never shrinks keeps reporting gaps'
          ' that have already been filled.', file=sys.stderr)
if rc == 0:
    print('check-launch-image-refs: ✔ broken references exactly match the declared list')
raise SystemExit(rc)
PY
