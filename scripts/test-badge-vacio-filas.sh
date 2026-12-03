#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-badge-vacio-filas.sh — the ratchet's battery.
#
# ⛔ THE ASSERTION THAT JUSTIFIES IT is the one that separates the two sets: a mount WITHOUT `filas` but
#    WITHOUT an `<EmptyState>` beside it does NOT count. If that breaks, the gate goes from 68 to 76 and sends
#    someone to touch eight files that cannot overlap anything, and a gate that asks for
#    useless work gets switched off, which is how these die.
set -u

_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env

AQUI="$(cd "$(dirname "$0")" && pwd)"
GUION="$AQUI/check-badge-vacio-filas.sh"

# ⛔ EVERYTHING is exercised over a COPY of the script in a fake tree with the DEFAULT LAYOUT
#    (`<root>/web/src`, `<root>/web/badge-vacio-filas.baseline`). Before, paths were injected by
#    variable, and those variables were a lever that switched the gate off; removed from the real script, the
#    battery does not need them: it is enough to put the files where the script looks for them.
FALSO=""
GUION_COPIA=""
# ⛔ The monotone half is exercised with a COPY in a directory WITHOUT `.git`: that way the
#    fallback path (`BADGE_ANTERIOR`) is reachable without any override that could weaken the real
#    gate. Inside the git repository git always answers and that path does not exist.
GUION_COPIA=""
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

pass_count=0
fail_count=0
ok() { pass_count=$((pass_count + 1)); printf 'ok   %-56s %s\n' "$1" "${2:-}"; }
malo() {
	fail_count=$((fail_count + 1))
	printf 'FAIL  %-55s %s\n' "$1" "${2:-}"
}

# Synthetic tree: `web/src/…` because the script trims the path against the repo root.
FALSO="$WORK/falso"
SRC="$FALSO/web/src/features"
mkdir -p "$SRC" "$FALSO/scripts"
# A tree that holds the edition folders: one declares its views, as every paid folder does.
# The export has none; the cases at the end of this file run without it.
mkdir -p "$SRC/edicion"
: >"$SRC/edicion/edition-views.tsx"
cp "$GUION" "$FALSO/scripts/"
GUION_COPIA="$FALSO/scripts/check-badge-vacio-filas.sh"
BASE_FALSA="$FALSO/web/badge-vacio-filas.baseline"

pinta() { # <file> <con-filas|sin-filas> <con-vacio|sin-vacio>
	local f="$SRC/$1" filas="" vacio=""
	[ "$2" = "con-filas" ] && filas="        filas={items.length}"
	[ "$3" = "con-vacio" ] && vacio="      <EmptyState title=\"nada\" />"
	cat >"$f" <<FIN
export function V() {
  return (
    <div>
      <ListTruncationBadge
        query={q}
        label="x"
        hint="y"
$filas
      />
$vacio
    </div>
  )
}
FIN
}

# Always the COPY, and the default paths: it is how it really runs.
corre() { bash "$GUION_COPIA" >"$WORK/out.txt" 2>&1; printf '%s' "$?"; }
base() { cp "$1" "$BASE_FALSA"; }

echo "== Empty-row badge checks =="

# 1 · the case that separates the sets: without `filas` but WITHOUT an empty state → does NOT count.
pinta a.tsx sin-filas sin-vacio
: >"$BASE_FALSA"
comprueba_rc="$(corre)"
[ "$comprueba_rc" = "0" ] && ok "no filas and NO <EmptyState> => not counted" "rc=0" || { malo "counted a mount that cannot overlap"; cat "$WORK/out.txt" | head -3; }

# 2 · with `filas` and with an empty state → does not count either.
pinta a.tsx con-filas con-vacio
[ "$(corre)" = "0" ] && ok "with filas => not counted" || malo "counted a mount that already passes filas"

# 3 · ⛔ THE RISK CASE: without `filas` AND with an empty state, and NOT in the baseline => red with path:line
pinta a.tsx sin-filas con-vacio
[ "$(corre)" = "1" ] && ok "without filas AND with <EmptyState> => red" "rc=1" || malo "the risky case did NOT block"
grep -q 'NEW' "$WORK/out.txt" && ok "and labels it NEW" || malo "does not label it as new"
grep -qE 'a\.tsx:[0-9]+' "$WORK/out.txt" && ok "and reports file:line" || malo "does not report the line"
grep -q 'Fix' "$WORK/out.txt" && ok "and the exact remedy" || malo "no remedy"

# 4 · with the baseline up to date, that same tree is green.
printf 'web/src/features/a.tsx\t1\n' >"$BASE_FALSA"
[ "$(corre)" = "0" ] && ok "in the baseline => green" || malo "an up-to-date baseline returned red"

# 5 · ⛔ SUBIR es rojo (dos montajes donde la baseline dice uno).
cat >"$SRC/a.tsx" <<'FIN'
export function V() {
  return (<div>
      <ListTruncationBadge query={a} label="x" hint="y" />
      <ListTruncationBadge query={b} label="x" hint="y" />
      <EmptyState title="nada" />
  </div>)
}
FIN
[ "$(corre)" = "1" ] && ok "increase from 1 to 2 => red" || malo "an increase did not block"
grep -q 'INCREASE' "$WORK/out.txt" && ok "and labels it INCREASE" || malo "does not distinguish an increase from a new entry"

# 6 · ⛔ GOING DOWN without updating the baseline is ALSO red: otherwise the ratchet never tightens.
pinta a.tsx con-filas con-vacio
[ "$(corre)" = "1" ] && ok "resolve without lowering the baseline => red" || malo "the ratchet does not tighten"
grep -q 'RESOLVED' "$WORK/out.txt" && ok "and says to remove the line" || malo "does not say how to tighten it"

# 8 · ⛔ A RENAME MUST NOT BE READ AS A WORSENING. Moving a file produces a NEW one and
#    a RESOLVED one from an edit that did not change a line of JSX. It is still red (the baseline
#    has to match the tree) but the message must SAY SO and give the exact edit, or it accuses
#    of two things that did not happen and people learn to ignore it.
rm -f "$SRC"/*.tsx
pinta renombrado.tsx sin-filas con-vacio
printf 'web/src/features/original.tsx\t1\n' >"$BASE_FALSA"
rc="$(corre)"
[ "$rc" = "1" ] && ok "rename => still red" "rc=1" || malo "a rename did not block"
grep -q 'rename or a redistribution' "$WORK/out.txt" && ok "and NAMES it as a possible rename" || malo "reports it as a regression"
grep -q 'or a resolved case plus a new one' "$WORK/out.txt" && ok "and does NOT claim that nothing was added" || malo "⛔ claims something it cannot know"
grep -q 'THE TOTAL IS UNCHANGED (1)' "$WORK/out.txt" && ok "and cites the unchanged total" || malo "does not say that the total is unchanged"
grep -q -- '- web/src/features/original.tsx' "$WORK/out.txt" && ok "and reports the line to remove" || malo "does not provide the edit"
grep -q -- '+ web/src/features/renombrado.tsx' "$WORK/out.txt" && ok "and the line to add" || malo "does not provide the new line"

# 8 bis · and a REAL worsening is not disguised as a rename: the total rises, so there is no notice.
cat >"$SRC/renombrado.tsx" <<'FIN'
export function V() {
  return (<div>
      <ListTruncationBadge query={a} label="x" hint="y" />
      <ListTruncationBadge query={b} label="x" hint="y" />
      <EmptyState title="nada" />
  </div>)
}
FIN
corre >/dev/null
grep -q 'rename or a redistribution' "$WORK/out.txt" && malo "⛔ called an actual regression a rename" || ok "an actual regression is NOT disguised" "the total increases"

# 8 ter · ⛔⛔ THE CASE THAT BREAKS THE RENAME NOTICE, and that my first negative did NOT cover: an
#     invariant total also comes from «one FIXED + one NEW». If the notice claimed that nobody
#     added anything, a real addition would slip in behind an arithmetic coincidence. The gate stays
#     red; what is demanded here is that it does NOT lie.
rm -f "$SRC"/*.tsx
pinta C.tsx sin-filas con-vacio      # A renombrado a C
pinta B.tsx con-filas con-vacio      # B fixed
pinta D.tsx sin-filas con-vacio      # D NUEVO — el empeoramiento escondido
printf 'web/src/features/A.tsx\t1\nweb/src/features/B.tsx\t1\n' >"$BASE_FALSA"
[ "$(corre)" = "1" ] && ok "rename + fix + addition => red" "rc=1" || malo "did not block"
grep -q 'or a resolved case plus a new one' "$WORK/out.txt" && ok "and NAMES the alternative interpretation" || malo "⛔ the notice claims it is a move"
grep -q 'cannot distinguish them' "$WORK/out.txt" && ok "and admits it cannot distinguish them" || malo "does not acknowledge the limit"
grep -qE '\+ web/src/features/D\.tsx' "$WORK/out.txt" && ok "and the actual addition appears in the list" || malo "the addition is not shown"

# 9 · ⛔⛔ THE REAL RATCHET: matching the PRESENT baseline is not enough. A commit that
#     raised the risk in the JSX **and** raised the baseline at the same time came out GREEN: the new baseline
#     authorized itself, and «CAN ONLY GO DOWN» was prose in the file header, not a
#     control. A review found it with this exact mutant. It is compared with the baseline
#     of the merge-base with origin/main; here it is injected per file because the battery is hermetic.
mono() { # <baseline-antes> <baseline-ahora> -> rc
	cp "$2" "$BASE_FALSA"
	BADGE_ANTERIOR="$1" bash "$GUION_COPIA" >"$WORK/m.txt" 2>&1
	printf '%s' "$?"
}
cat >"$SRC/M.tsx" <<'FIN'
export function V() {
  return (<div>
      <ListTruncationBadge query={a} label="x" hint="y" />
      <ListTruncationBadge query={b} label="x" hint="y" />
      <EmptyState title="nada" />
  </div>)
}
FIN
rm -f "$SRC"/a.tsx "$SRC"/renombrado.tsx "$SRC"/B.tsx "$SRC"/C.tsx "$SRC"/D.tsx
printf 'web/src/features/M.tsx\t1\n' >"$WORK/antes.txt"
printf 'web/src/features/M.tsx\t2\n' >"$WORK/ahora.txt"
[ "$(mono "$WORK/antes.txt" "$WORK/ahora.txt")" = "1" ] &&
	ok "JSX increases + baseline increases => RED" "rc=1" || malo "⛔ the baseline authorized itself"
grep -q 'RISK INCREASED FROM THE BASE' "$WORK/m.txt" && ok "and says so explicitly" || malo "does not name the cause"
grep -q 'web/src/features/M.tsx: 1 → 2' "$WORK/m.txt" && ok "and names the path with the increase" || malo "does not provide the path"
grep -q 'TOTAL increased from the base' "$WORK/m.txt" && ok "and also checks the total" || malo "does not check the total"

# ⛔ EL NEGATIVO: una BAJADA real sigue siendo verde, o el trinquete impediria mejorar.
cat >"$SRC/M.tsx" <<'FIN'
export function V() {
  return (<div>
      <ListTruncationBadge query={a} label="x" hint="y" filas={n} />
      <EmptyState title="nada" />
  </div>)
}
FIN
: >"$WORK/vacia.txt"
[ "$(mono "$WORK/antes.txt" "$WORK/vacia.txt")" = "0" ] &&
	ok "fix and empty the baseline => GREEN" "the ratchet allows improvements" || { malo "an actual decrease returned red"; head -4 "$WORK/m.txt"; }

# ⛔ Y SIN forma de leer la base, se DECLARA parcial: no es verde silencioso.
cp "$WORK/vacia.txt" "$BASE_FALSA"
bash "$GUION_COPIA" >"$WORK/m2.txt" 2>&1
grep -q 'PARTIAL' "$WORK/m2.txt" && ok "no git or baseline => DECLARES it partial" || malo "did not disclose that the monotonic half was not checked"
grep -q 'could not verify that the baseline' "$WORK/m2.txt" && ok "and says WHAT was not verified" || malo "does not say what is missing"

# 10 · Overrides must not weaken the gate. v4 replaced the root before querying Git,
# so BADGE_RAIZ=<nongit-subdirectory> changed the same tree from rc 1 to rc 0 PARCIAL.
# the reviewer measured it. This case enforces the opposite guarantee the comment had
# already claimed without a control.
rm -f "$SRC"/*.tsx
pinta OV.tsx sin-filas con-vacio
: >"$BASE_FALSA"                       # empty baseline ⇒ the mount is NEW ⇒ red
rc_normal="$(corre)"
[ "$rc_normal" = "1" ] && ok "without an override, the test tree is red" "rc=1" || malo "the fixture was not red"
mkdir -p "$WORK/sin-git"
: >"$WORK/baseline-mentirosa"
BADGE_RAIZ="$WORK/sin-git" BADGE_SRC="$WORK/no-existe" BADGE_BASELINE="$WORK/baseline-mentirosa" \
	bash "$GUION_COPIA" >"$WORK/ov.txt" 2>&1
rc_ov="$?"
[ "$rc_ov" = "1" ] &&
	ok "all THREE variables are INERT: the gate stays red" "rc=1" ||
	malo "⛔ the override disabled the gate (rc=$rc_ov)"
# ⛔ The EXECUTABLE USE is looked for, not the word: the script documents in prose why the
#    lever was removed, and a per-token probe would count that comment as if it were code.
# ⛔ AND THE PROBE LOOKS FOR ALL THREE, not the one pointed out to me. I removed `BADGE_RAIZ` and left its
#    two siblings alive: when removing a lever its CLASS is swept.
_vivas="$(grep -vE '^[[:space:]]*#' "$GUION" | grep -cE 'BADGE_(RAIZ|SRC|BASELINE)' || true)"
if [ "${_vivas:-0}" -eq 0 ]; then
	ok "none of the three has executable uses" "only explanatory prose"
else
	malo "⛔ $_vivas executable use(s) of BADGE_RAIZ/SRC/BASELINE remain"
fi
grep -q 'NEW' "$WORK/ov.txt" && ok "and still names the finding" || malo "the override hid the details"

# 7 · «I cannot look» ≠ «it is clean»
mv "$FALSO/web/src" "$FALSO/web/src-guardado"
bash "$GUION_COPIA" >/dev/null 2>&1
[ "$?" = "2" ] && ok "missing source => rc=2" || malo "does not distinguish 'could not inspect'"
mv "$FALSO/web/src-guardado" "$FALSO/web/src"
mv "$BASE_FALSA" "$WORK/base-guardada"
bash "$GUION_COPIA" >/dev/null 2>&1
[ "$?" = "2" ] && ok "missing baseline => rc=2" || malo "without a baseline, did not report that inspection was impossible"

# 11 · The exported Community tree holds no edition folder, and its baseline still lists the rows
#      of the folders it withholds. A row for an ABSENT file is set aside there; a row for a
#      present file, a new risk and a missing baseline stay red, and a tree that holds the
#      edition folders keeps reading every row (cases 6 and 7 above).
mv "$WORK/base-guardada" "$BASE_FALSA"
rm -f "$SRC"/*.tsx
pinta a.tsx sin-filas con-vacio
printf 'web/src/features/a.tsx\t1\nweb/src/features/retirado.tsx\t4\n' >"$BASE_FALSA"
[ "$(corre)" = "1" ] && ok "with the edition folders, a row for an absent file => red" "rc=1" ||
	malo "a development tree ignored a row for a missing file"
rm -f "$SRC/edicion/edition-views.tsx"
[ "$(corre)" = "0" ] && ok "export: a row for a withheld file is set aside => green" "rc=0" ||
	{ malo "the export went red on a row for a withheld file"; head -4 "$WORK/out.txt"; }
printf 'web/src/features/a.tsx\t2\nweb/src/features/retirado.tsx\t4\n' >"$BASE_FALSA"
[ "$(corre)" = "1" ] && ok "export: a present file still held to its count => red" "rc=1" ||
	malo "the export stopped counting a present file"
pinta b.tsx sin-filas con-vacio
printf 'web/src/features/a.tsx\t1\nweb/src/features/retirado.tsx\t4\n' >"$BASE_FALSA"
[ "$(corre)" = "1" ] && grep -q 'NEW: web/src/features/b.tsx' "$WORK/out.txt" &&
	ok "export: a new risk is still red" "rc=1" || malo "the export let a new risk through"

echo
echo "test-badge-vacio-filas: $pass_count passed, $fail_count failed"
[ "$fail_count" -eq 0 ]
