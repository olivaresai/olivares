#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-badge-vacio-filas.sh — F-04 ratchet: a `<ListTruncationBadge>` that coexists with an
# `<EmptyState>` has to say how many rows there are.
#
# ⛔ WHAT CLASS IT CLOSES. `ListTruncationBadge` is drawn with `has_more === true && !error`. With
#    `{items: [], has_more: true}` that puts the notice ABOVE the empty state: «there is nothing» and
#    «loaded 0, there is more» at the same time, a message that contradicts itself. The `filas` prop cuts it,
#    but it is OPTIONAL on purpose (the component has ~84 mounts and not all of them pass an envelope with
#    `items`, so requiring it inside would silently switch off other people's notices). This gate is what
#    turns that optionality into a debt that can only go down.
#
# ⛔ THE SET IS NOT «THE ONES THAT DO NOT PASS filas». A notice with no empty state beside it cannot
#    overlap anything. The risk is mounting the badge WITHOUT `filas` **and** drawing an `<EmptyState>`
#    in the same component. Measured on 2026-08-30: 84 mounts, 8 with `filas`, 76 without, and **68** in
#    the risk set. Confusing 76 with 68 would send someone to touch eight files that do not need it.
#    necesitan.
#
# ⛔ THE BASELINE IS PER FILE AND COUNT, NOT PER `file:line`. A line number shifts
#    with any edit above it, so a baseline anchored to lines turns red without
#    anyone having made anything worse, and a gate that lies gets switched off. Per file it is stable
#    under reordering and still exact for what matters: how many remain where.
set -u -o pipefail

# ⛔⛔ NEITHER `BADGE_SRC` NOR `BADGE_BASELINE`: they were the SAME lever under another name. With
#     `BADGE_BASELINE` pointing at an external copy, the same 68→70 that gives rc 1 became rc 0
#     `PARTIAL` even though git existed, because that baseline's relative path is not in the
#     merge-base and the monotone half is declared unverifiable. I removed `BADGE_RAIZ` for this
#     very reason and left two of its siblings alive: a review spotted it when rereading v5.
#
#     The rule that came out of it: when removing a lever, look for ALL of its class, not the one
#     you were pointed at. Here the paths ALWAYS come from the script's root, and the battery exercises the
#     paths by running a COPY over a fake tree with the default layout.
RAIZ="$(cd "$(dirname "$0")/.." && pwd)"
FUENTE="$RAIZ/web/src"
BASE="$RAIZ/web/badge-vacio-filas.baseline"

if [ ! -d "$FUENTE" ]; then
	echo "check-badge-vacio-filas: COULD NOT CHECK: missing $FUENTE" >&2
	exit 2
fi
if [ ! -f "$BASE" ]; then
	echo "check-badge-vacio-filas: COULD NOT CHECK: missing baseline $BASE" >&2
	exit 2
fi

# ⛔⛔ «CAN ONLY GO DOWN» WAS PROSE, NOT A CONTROL, and it was so in the first line of the baseline
#     file itself. The check read ONLY the PRESENT baseline, so a commit that
#     raised the risk in the JSX **and** raised the baseline at the same time came out GREEN: the new baseline
#     authorized itself. A review found it with the exact mutant.
#
#     The real ratchet compares with the baseline from BEFORE: the one at the merge-base with `origin/main`.
#     A rise is rejected by path and by total EVEN IF the new baseline declares it.
#
# ⛔ AND IF THERE IS NO GIT, IT SAYS SO. The bench runs this from a `git archive` without `.git`, where the
#    merge-base does not exist. There the monotone half CANNOT be checked, and keeping quiet about it would be
#    selling a ratchet that in that environment is just a counter. It is declared PARTIAL and it goes on.
# ⛔⛔ `BADGE_RAIZ` REMOVED, and the reason is better than its fix. The earlier version substituted
#     the root BEFORE asking git, so setting `BADGE_RAIZ=<subdir>` moved the question to
#     where git does not answer and the SAME tree went from rc 1 to rc 0 `PARTIAL`: the override DID
#     weaken the gate, exactly the opposite of what the comment promised four lines
#     above. A review measured it.
#
#     Reordering fixed it, but left the lever in place, and a lever that must never be used
#     is better not to have. It is removed: the root is ALWAYS the script's, and since the battery
#     runs a COPY from a directory without `.git`, it exercises the fallback path without
#     needing any override. `BADGE_ANTERIOR` is only looked at when git does not answer there, that is
#     never inside the repository.
#
#     A comment that promises a property the code does not have is worse than not having it: it
#     reads as a guarantee and nobody checks it again. Third of this class tonight, with the
#     «CAN ONLY GO DOWN» of the baseline and the rename sentence.
ANTERIOR=""
MONOTONO="si"
if command -v git >/dev/null 2>&1 && git -C "$RAIZ" rev-parse --git-dir >/dev/null 2>&1; then
	_base_ref="$(git -C "$RAIZ" merge-base origin/main HEAD 2>/dev/null || true)"
	if [ -n "$_base_ref" ]; then
		_rel="${BASE#"$RAIZ"/}"
		ANTERIOR="$(git -C "$RAIZ" show "$_base_ref:$_rel" 2>/dev/null || true)"
		[ -n "$ANTERIOR" ] || MONOTONO="no-baseline-at-base"
	else
		MONOTONO="no-merge-base"
	fi
elif [ -n "${BADGE_ANTERIOR:-}" ] && [ -f "$BADGE_ANTERIOR" ]; then
	ANTERIOR="$(cat "$BADGE_ANTERIOR")"
	MONOTONO="si"
else
	MONOTONO="no-git"
fi

ANTERIOR="$ANTERIOR" python3 - "$FUENTE" "$BASE" "$MONOTONO" <<'PY'
import pathlib, sys, collections, os

fuente, base = pathlib.Path(sys.argv[1]), pathlib.Path(sys.argv[2])
monotono = sys.argv[3]
anterior_txt = os.environ.get('ANTERIOR', '')

actual = collections.Counter()
detalle = collections.defaultdict(list)
montajes = con_filas = 0
for f in sorted(fuente.rglob('*.tsx')):
    if '.test.' in f.name:
        continue
    s = f.read_text()
    tiene_vacio = '<EmptyState' in s
    i = s.find('<ListTruncationBadge')
    while i >= 0:
        j = s.find('/>', i) + 2
        if j <= 1:
            break
        montajes += 1
        if 'filas=' in s[i:j]:
            con_filas += 1
        elif tiene_vacio:
            rel = str(f.relative_to(fuente.parent.parent))
            actual[rel] += 1
            detalle[rel].append(s[:i].count('\n') + 1)
        i = s.find('<ListTruncationBadge', j)

# The Community export withholds the paid console folders, and every one of them
# declares its views in `edition-views.tsx`. A tree without any such file is that export: a
# baseline row for a file it does not hold has nothing left to count, so it is set aside.
# A tree that holds the folders (this development tree, the licensed build) reads every row,
# and in the export a row for a file that IS present is still held to its count.
raiz = fuente.parent.parent
exportado = not any(fuente.glob('features/*/edition-views.tsx'))

def presentes(c):
    if not exportado:
        return c
    return collections.Counter({r: n for r, n in c.items() if (raiz / r).exists()})

esperado = collections.Counter()
for linea in base.read_text().splitlines():
    linea = linea.strip()
    if not linea or linea.startswith('#'):
        continue
    ruta, _, n = linea.rpartition('\t')
    esperado[ruta] = int(n)
esperado = presentes(esperado)

print(f"check-badge-vacio-filas: {montajes} uses · {con_filas} with `filas` · "
      f"{montajes - con_filas} without · {sum(actual.values())} at risk (baseline {sum(esperado.values())})")

subidas, nuevos, bajadas = [], [], []
for ruta, n in sorted(actual.items()):
    e = esperado.get(ruta)
    if e is None:
        nuevos.append((ruta, n))
    elif n > e:
        subidas.append((ruta, e, n))
    elif n < e:
        bajadas.append((ruta, e, n))
idos = [(r, e) for r, e in sorted(esperado.items()) if r not in actual]

rc = 0
for ruta, n in nuevos:
    rc = 1
    print(f"  ⛔ NEW: {ruta} renders {n} badge(s) without `filas` alongside an <EmptyState>")
    for l in detalle[ruta]:
        print(f"       {ruta}:{l}")
    print("     Fix: pass `filas={…length ?? 0}` to <ListTruncationBadge>, or move the badge")
    print("     into the branch for nonempty results. With `{items: [], has_more: true}`, they overlap.")
for ruta, e, n in subidas:
    rc = 1
    print(f"  ⛔ INCREASE: {ruta} goes from {e} to {n}")
    for l in detalle[ruta]:
        print(f"       {ruta}:{l}")

# ⛔ Bajar SIN actualizar la baseline tambien es rojo: si no, el trinquete no aprieta nunca y el
#    numero se queda congelado mientras el arbol mejora. El remedio es una linea.
for ruta, e, n in bajadas:
    rc = 1
    print(f"  ⛔ DECREASE without a baseline update: {ruta} {e} → {n}. Update {base.name}.")
for ruta, e in idos:
    rc = 1
    print(f"  ⛔ RESOLVED without a baseline update: {ruta} ({e}). Remove its entry from {base.name}.")

# ⛔ A RENAME IS NOT A WORSENING, AND THE MESSAGE CANNOT SAY IT IS. Moving a
#    file produces a NEW one and a RESOLVED one from an edit that did not change a single line of JSX, and
#    the two messages accuse of something that did not happen: one of adding a defect, the other of having
#    fixed it. It is still red (the baseline HAS to reflect the tree) but the red tells
#    the truth and gives the exact edit. A gate whose message lies gets switched off, which is how they die.
# ⛔⛔ AND THE NOTICE CANNOT CLAIM THAT NOBODY ADDED ANYTHING, because from here it CANNOT BE KNOWN.
#     It said «nobody has added a notice; it has been moved» and I tested it with the case that
#     breaks it: baseline {A:1, B:1}; tree with A renamed to C, B FIXED and D NEW. Total 2 = 2,
#     the notice fired, and its sentence was FALSE: there was a real addition hidden behind
#     an arithmetic coincidence. An unchanged total is compatible with a rename AND with
#     «fix + addition», and this gate cannot tell the two apart: what it can do is SAY SO.
#     My first negative («if the total rises, it is not disguised») was too weak and that is why it did not
#     see it: it covered the easy direction.
if nuevos and idos and sum(actual.values()) == sum(esperado.values()):
    print()
    print("  ⚠ THE TOTAL IS UNCHANGED ({}). This may be a rename or a redistribution across"
          .format(sum(actual.values())))
    print("    files — or a resolved case plus a new one, which is a regression.")
    print("    This check cannot distinguish them: inspect both lists before updating the baseline.")
    print("    If this is a move, make these edits:")
    for ruta, e in idos:
        print(f"      - {ruta}\t{e}")
    for ruta, n in nuevos:
        print(f"      + {ruta}\t{n}")

# ⛔ EL TRINQUETE DE VERDAD: contra la baseline de ANTES, no contra la del arbol.
def lee(txt):
    c = collections.Counter()
    for l in txt.splitlines():
        l = l.strip()
        if not l or l.startswith('#'):
            continue
        r, _, n = l.rpartition('\t')
        c[r] = int(n)
    return c

if monotono == 'si':
    antes = presentes(lee(anterior_txt))
    subidas_reales = [(r, antes.get(r, 0), n) for r, n in sorted(actual.items()) if n > antes.get(r, 0)]
    if subidas_reales:
        rc = 1
        print()
        print("  ⛔ RISK INCREASED FROM THE BASE; the current baseline does not authorize the increase:")
        for r, a, n in subidas_reales:
            print(f"       {r}: {a} → {n}")
            for l in detalle.get(r, []):
                print(f"         {r}:{l}")
        print("     Raising the baseline in the same commit does not count: comparison uses the merge-base")
        print("     with origin/main. Pass `filas` or move the badge into the branch for nonempty results.")
    if sum(actual.values()) > sum(antes.values()):
        rc = 1
        print(f"  ⛔ TOTAL increased from the base: {sum(antes.values())} → {sum(actual.values())}")
else:
    print(f"  ⚠ PARTIAL: could not compare with the baseline at the base ({monotono}).")
    print("    The tree matches its current baseline; this check could not verify that the baseline")
    print("    has not increased. That check requires `.git`.")

if rc == 0:
    print("  OK — the at-risk set matches the baseline exactly.")
sys.exit(rc)
PY
