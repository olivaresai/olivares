#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Battery for `check-mute-pipefail.sh`. Each case SEES THE GATE CUT on a fake tree, and the
# case that matters most is the REPLACEMENT one: it is the only one that justifies the baseline being a
# list and not a number.
set -uo pipefail

# ⛔ THE AMBIENT GIT ENVIRONMENT TAKES PRECEDENCE OVER `-C` AND OVER THE cwd. With `GIT_DIR` exported —and git
# exports it from ANY linked worktree, that is, from any parallel session— the
# throwaway repositories of this battery would be driven to the LIVE repository. Measured on
# 2026-08-06: it left the branch of PR #526 pointing at a fixture commit. It fails closed: a
# missing sanitizer is «could not isolate», never «isolation was not needed».
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SUT="$ROOT/scripts/check-mute-pipefail.sh"
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
OK=0; BAD=0
pass_case() { OK=$((OK+1)); echo "ok   $*"; }
fail_case() { BAD=$((BAD+1)); echo "FAIL $*" >&2; }

# A fake tree: a real git repository (the gate uses ls-files) with the scripts we give it.
tree() {                       # tree <name> -> prints the root
	local d="$T/$1"
	mkdir -p "$d/scripts" "$d/ci"
	git -C "$d" init -q 2>/dev/null
	printf '%s\n' "$d"
}
script_file() {                       # script_file <raiz> <nombre> <cuerpo>
	printf '%s' "$3" > "$2/scripts/$1" 2>/dev/null || printf '%s' "$3" > "$1"
}
seed() {                     # seed <root> <file> <body>
	printf '%s' "$3" > "$1/scripts/$2"
	git -C "$1" add -A >/dev/null 2>&1
}
run_gate() {                      # run <root> [baseline] -> prints rc and leaves output in $T/out
	local r="$1" b="${2:-$1/ci/mute-pipefail-baseline.txt}" rc=0
	MUTE_PIPEFAIL_ROOT="$r" MUTE_PIPEFAIL_BASELINE="$b" bash "$SUT" >"$T/out" 2>"$T/err" || rc=$?
	printf '%s' "$rc"
}

OFFENDER='#!/usr/bin/env bash
set -euo pipefail
idle="$(grep -E "x" "$F" | head -1)"
[ -n "$idle" ] || fail "could not read x"
'
CURED='#!/usr/bin/env bash
set -euo pipefail
idle="$( { grep -E "x" "$F" || true; } | head -1)"
[ -n "$idle" ] || fail "could not read x"
'
PROTECTED='#!/usr/bin/env bash
set -euo pipefail
H="$(grep -E "x" "$F" | head -1)" \
  || cannot "could not derive it"
[ -n "$H" ] || cannot "empty"
'

# ── 1 · a NEW offender is named and exits 1 ────────────────────────────────────
R="$(tree new)"; seed "$R" a.sh "$OFFENDER"
printf '# empty\n' > "$R/ci/mute-pipefail-baseline.txt"
rc="$(run_gate "$R")"
if [ "$rc" = "1" ] && command grep -q 'scripts/a.sh' "$T/err" && command grep -q 'idle' "$T/err"; then
	pass_case "a new violation returns 1 and names the file and variable"
else
	fail_case "new violation: rc=$rc (expected 1) — err: $(head -c 200 "$T/err")"
fi

# ── 2 · the same one, DECLARED in the baseline, does not fail ──────────────────
printf 'scripts/a.sh\tidle\n' > "$R/ci/mute-pipefail-baseline.txt"
rc="$(run_gate "$R")"
[ "$rc" = "0" ] && pass_case "a violation declared in the baseline does not fail" \
	|| fail_case "declared violation: rc=$rc (expected 0) — $(head -c 200 "$T/err")"

# ── 3 · REPLACEMENT: one cured and another new, the TOTAL does not move ────────
# ⛔ IT IS THE CASE THAT JUSTIFIES THE LIST. With a counter, 1 -> 1 and the gate stays silent.
R3="$(tree replacement)"; seed "$R3" a.sh "$CURED"; seed "$R3" b.sh "$OFFENDER"
printf 'scripts/a.sh\tidle\n' > "$R3/ci/mute-pipefail-baseline.txt"
rc="$(run_gate "$R3")"
if [ "$rc" = "1" ] && command grep -q 'scripts/b.sh' "$T/err"; then
	pass_case "REPLACEMENT: fixing one and breaking another keeps the total stable but the check REJECTS the new violation"
else
	fail_case "replacement: rc=$rc (expected 1, naming b.sh) — $(head -c 200 "$T/err")"
fi

# ── 4 · a PROTECTED form (|| cannot attached) is NOT reported ──────────────────
# Real false positive that I committed when taking the census: the `||` is a continuation of the SAME statement.
R4="$(tree protected)"; seed "$R4" a.sh "$PROTECTED"
printf '# empty\n' > "$R4/ci/mute-pipefail-baseline.txt"
rc="$(run_gate "$R4")"
[ "$rc" = "0" ] && pass_case "an assignment with its own || cannot is NOT reported" \
	|| fail_case "protected assignment: rc=$rc (expected 0) — $(head -c 200 "$T/err")"

# ── 5 · debt that CAN SHRINK is reported, and does not fail ───────────────────
R5="$(tree shrink)"; seed "$R5" a.sh "$CURED"
printf 'scripts/a.sh\tidle\n' > "$R5/ci/mute-pipefail-baseline.txt"
rc="$(run_gate "$R5")"
if [ "$rc" = "0" ] && command grep -q 'can shrink' "$T/err"; then
	pass_case "a fixed case remaining in the baseline is reported as removable debt"
else
	fail_case "removable debt: rc=$rc — $(head -c 200 "$T/err")"
fi

# ── 6 · no baseline is COULD NOT LOOK (2), never a green ───────────────────────
rc="$(run_gate "$R5" "$T/no-existe.txt")"
if [ "$rc" = "2" ] && command grep -q 'COULD NOT CHECK' "$T/err"; then
	pass_case "a missing baseline returns 2 with a diagnostic"
else
	fail_case "missing baseline: rc=$rc (expected 2)"
fi

# ── 7 · --gate REJECTS the overrides that the battery does use ─────────────────
rc=0
MUTE_PIPEFAIL_ROOT="$R5" bash "$SUT" --gate >/dev/null 2>"$T/err" || rc=$?
if [ "$rc" = "2" ] && command grep -q 'does not allow overrides' "$T/err"; then
	pass_case "--gate rejects MUTE_PIPEFAIL_ROOT and returns 2"
else
	fail_case "--gate: rc=$rc (expected 2) — $(head -c 200 "$T/err")"
fi

# ── 8 · MUTANT OF THE GATE ITSELF: if it stops looking at `|| true`, the cured one gives itself away ──
# Without this, case 5 could be green because the gate never finds ANYTHING.
M="$T/sut-mutant.sh"
sed 's/|| true|| true/XX/; s/true|:|cannot|fail|malo|die/NEVER_MATCHES/' "$SUT" > "$M"
if cmp -s "$SUT" "$M"; then
	fail_case "could not build the check mutant: there is no artifact to judge"
else
	# ⛔ WITH AN EMPTY BASELINE, not the one from R5: there the file is ALREADY declared, so the
	#    mutant would uncover it and the gate would cover it anyway — the case would come out green measuring nothing.
	#    (It happened to me: 7/1 with the mutant applied and acting. The decoy is built from the
	#    control backwards, and here the control is «comes out as NEW».)
	EMPTY="$T/empty.txt"; printf '# empty\n' > "$EMPTY"
	rc_healthy=0
	MUTE_PIPEFAIL_ROOT="$R5" MUTE_PIPEFAIL_BASELINE="$EMPTY" bash "$SUT" >/dev/null 2>&1 || rc_healthy=$?
	rc=0
	MUTE_PIPEFAIL_ROOT="$R5" MUTE_PIPEFAIL_BASELINE="$EMPTY" bash "$M" >/dev/null 2>"$T/err" || rc=$?
	if [ "$rc_healthy" = "0" ] && [ "$rc" = "1" ] && command grep -q 'scripts/a.sh' "$T/err"; then
		pass_case "mutant: the original check accepts the fixed case (0) and the mutant detects it (1)"
	else
		fail_case "check mutant: original=$rc_healthy (expected 0) mutated=$rc (expected 1) — $(head -c 160 "$T/err")"
	fi
fi

# ── 9 · THE EXCLUSION FOLLOWS THE GATE IF IT IS RENAMED ───────────────────────
# ⛔ THIS CASE WAS BORN FROM A NO. The previous version checked that `test-check-mute-pipefail.sh`
#    was excluded… with the gate being called that, so it credited a
#    LITERAL the same as a derivation — and what was inside WAS a literal (`__file__ if False else
#    "check-mute-pipefail.sh"`) while the comment claimed to derive. A reader refuted it
#    by copying the gate under another name. Now the case does exactly that: it renames.
R9="$(tree excl)"
cp "$SUT" "$R9/scripts/check-renamed.sh"; chmod +x "$R9/scripts/check-renamed.sh"
seed "$R9" test-check-renamed.sh "$OFFENDER"
seed "$R9" test-other-thing.sh "$OFFENDER"
printf '# empty\n' > "$T/empty9.txt"
rc=0
MUTE_PIPEFAIL_ROOT="$R9" MUTE_PIPEFAIL_BASELINE="$T/empty9.txt" \
	bash "$R9/scripts/check-renamed.sh" >/dev/null 2>"$T/err" || rc=$?
if [ "$rc" = "1" ] && command grep -q 'test-other-thing.sh' "$T/err" \
	&& ! command grep -q 'test-check-renamed.sh' "$T/err"; then
	pass_case "renaming the check preserves its exclusion: excludes test-check-renamed.sh and reports the other file"
else
	fail_case "derivation: rc=$rc; should report test-other-thing.sh and exclude test-check-renamed.sh: $(head -c 220 "$T/err")"
fi

# ── 10 · THE DEFAULT PATH OF THE BASELINE RESOLVES ────────────────────────────
# ⛔ All the cases above INJECT the baseline, so none of them looks at the default path —
#    and moving that file leaves the gate at rc 2 with the whole battery green. It happened to me: I sent it to
#    `design/` to satisfy `check-claim-safety` and there it DOES NOT TRAVEL IN THE EXPORT (design/ publishes
#    zero paths), that is, the published gate was born broken for the public reader. This case runs
#    the gate WITHOUT injecting anything.
rc=0
bash "$SUT" >/dev/null 2>"$T/err" || rc=$?
if [ "$rc" != "2" ]; then
	pass_case "the default baseline resolves against the actual repository (rc=$rc)"
else
	fail_case "the default baseline does NOT resolve: $(head -c 160 "$T/err")"
fi

# ── 11 · SAVED STATE: `|| _rc=$?` is not an offender ──────────────────────────
# It is the form that the gate itself asks for —the rc is kept and the next guard READS it— and the
# scanner accused it (check-ver-01-build-tree.sh:295, 2026-09-05). The fixture copies that form.
SAVED='#!/usr/bin/env bash
set -euo pipefail
_grc=0
act="$(printf "%s\n" "$comm_nm" | grep -c "enterprise/activation\.")" || _grc=$?
[ "$_grc" -le 1 ] || cannot "the counter exited $_grc: a reader failure, not a count"
[ "${act:-0}" = "0" ] || fail "carries $act activation symbols"
'
R11="$(tree saved)"; seed "$R11" a.sh "$SAVED"
printf '# empty\n' > "$R11/ci/mute-pipefail-baseline.txt"
rc="$(run_gate "$R11")"
[ "$rc" = "0" ] && pass_case "an assignment SAVING its rc (|| _rc=\$?) is NOT reported" \
	|| fail_case "saved rc: rc=$rc (expected 0) — $(head -c 200 "$T/err")"

# ── 12 · THE SAME LINE WITHOUT THE `|| _rc=$?` IS reported ────────────────────
# The control of case 11: the only thing that changes is the discriminant, so if this does not exit 1
# case 11 would be green because the gate sees NOTHING, not because it tells the form apart.
BARE='#!/usr/bin/env bash
set -euo pipefail
_grc=0
act="$(printf "%s\n" "$comm_nm" | grep -c "enterprise/activation\.")"
[ "$_grc" -le 1 ] || cannot "the counter exited $_grc: a reader failure, not a count"
[ "${act:-0}" = "0" ] || fail "carries $act activation symbols"
'
R12="$(tree bare)"; seed "$R12" a.sh "$BARE"
printf '# empty\n' > "$R12/ci/mute-pipefail-baseline.txt"
rc="$(run_gate "$R12")"
if [ "$rc" = "1" ] && command grep -q 'scripts/a.sh' "$T/err" && command grep -q 'act' "$T/err"; then
	pass_case "the same assignment WITHOUT saving rc remains a violation (1, variable act)"
else
	fail_case "unguarded assignment: rc=$rc (expected 1 naming act) — $(head -c 200 "$T/err")"
fi

# ── 13 · VALID FORMS OF THE SUFFIX: `\` continuation and multi-line body ──────
# The suffix can come after a continuation or on the line that closes `)"`: both are code
# attached to the closing of the assignment and both are accepted.
CONTINUATION='#!/usr/bin/env bash
set -euo pipefail
_rc=0
H="$(grep -E "x" "$F" | head -1)" \
  || _rc=$?
[ "$_rc" -le 1 ] || cannot "the reader failed ($_rc)"
[ -n "$H" ] || fail "could not read x"
'
MULTILINE_BODY='#!/usr/bin/env bash
set -euo pipefail
rc=0
matches="$(
  grep -c x "$input"
)" || rc=$?
[ "$rc" -le 1 ] || cannot "the reader failed ($rc)"
[ "${matches:-0}" = "0" ] || fail "could not derive the match count"
'
R13="$(tree forms)"; seed "$R13" a.sh "$CONTINUATION"; seed "$R13" b.sh "$MULTILINE_BODY"
printf '# empty\n' > "$R13/ci/mute-pipefail-baseline.txt"
rc="$(run_gate "$R13")"
[ "$rc" = "0" ] && pass_case "the suffix after a \\ continuation and the suffix on the closing )\" line are accepted" \
	|| fail_case "valid forms: rc=$rc (expected 0) — $(head -c 200 "$T/err")"

# ── 15 · THE REVIEW DECOY: the spelling in a COMMENT inside the substitution ──
# Literal fixture from the independent review (repro-mute-comment-bypass.sh): with a `grep -c`
# that returns 1 the script dies with 1 and with no message before its own guard. The first version
# of the exception accepted it (gate 0). It has to be reported, naming `matches`.
COMMENT_DECOY='#!/usr/bin/env bash
set -euo pipefail
fail() { echo "OWN GUARD: $*" >&2; exit 1; }
input="$1"
matches="$(
  # Suggested saved-status spelling: || read_rc=$?
  grep -c x "$input"
)"
[ "${matches:-0}" = "0" ] || fail "could not derive the match count"
echo "SCRIPT_REACHED_END"
'
R15="$(tree comment)"; seed "$R15" comment-bypass.sh "$COMMENT_DECOY"
printf '# empty\n' > "$R15/ci/mute-pipefail-baseline.txt"
rc="$(run_gate "$R15")"
if [ "$rc" = "1" ] && command grep -q 'scripts/comment-bypass.sh' "$T/err" && command grep -q 'matches' "$T/err"; then
	pass_case "the spelling in a comment INSIDE the substitution provides no protection: reported (1, variable matches)"
else
	fail_case "comment decoy: rc=$rc (expected 1 naming matches) — $(head -c 200 "$T/err")"
fi
# And the fixture script really does die like that: 1, with no line on stdout or stderr.
: > "$T/empty-file.txt"; rc=0
bash "$R15/scripts/comment-bypass.sh" "$T/empty-file.txt" >"$T/rt.out" 2>"$T/rt.err" || rc=$?
if [ "$rc" = "1" ] && [ ! -s "$T/rt.out" ] && [ ! -s "$T/rt.err" ]; then
	pass_case "the fixture exits silently: rc 1 with empty stdout and stderr (the class measured by the check)"
else
	fail_case "the decoy fixture does not exit silently: rc=$rc out=$(wc -c <"$T/rt.out") err=$(wc -c <"$T/rt.err")"
fi

# ── 16 · MORE DECOYS: trailing comment, quoted strings, nested, `|| echo` ─────
# None is an executable suffix attached to the closing of THAT assignment; all five are reported.
DECOYS='#!/usr/bin/env bash
set -euo pipefail
a="$(grep -c x "$f")"   # || rc=$?
[ "${a:-0}" = "0" ] || fail "a"
b="$(grep -c '"'"'|| rc=$?'"'"' "$f")"
[ "${b:-0}" = "0" ] || fail "b"
c="$(grep -c "|| rc=$?" "$f")"
[ "${c:-0}" = "0" ] || fail "c"
d="$( y=$(grep -c a "$f") || inner=$?; grep -c b "$f" )"
[ "${d:-0}" = "0" ] || fail "d"
e="$(grep -c x "$f")" || echo "count failed"
[ "${e:-0}" = "0" ] || fail "e"
'
R16="$(tree decoys)"; seed "$R16" a.sh "$DECOYS"
printf '# empty\n' > "$R16/ci/mute-pipefail-baseline.txt"
rc="$(run_gate "$R16")"
missing_inputs=""
for v in a b c d e; do command grep -q "variable \`$v\`" "$T/err" || missing_inputs="$missing_inputs $v"; done
if [ "$rc" = "1" ] && [ -z "$missing_inputs" ]; then
	pass_case "inline comment, single-quoted string, double-quoted string, nested suffix and || echo: all five reported"
else
	fail_case "decoys: rc=$rc (expected 1) missing:[$missing_inputs] — $(head -c 300 "$T/err")"
fi

# ── 17 · THE REAL CASE that motivated the exception is still accepted ─────────
# The EXACT lines of check-ver-01-build-tree.sh (the `act` counter and its two guards), copied
# from the live source: if that block changes shape, this case follows it.
# export-closure: hub-only scripts/check-ver-01-build-tree.sh — specimen of a guarded assignment; SCRIPTS_BLOCK, so case 17 is SCOPED in the public tree
if [ -f "$ROOT/scripts/check-ver-01-build-tree.sh" ]; then
	_ver01="$ROOT/scripts/check-ver-01-build-tree.sh"
	BLOQUE_VER01="$(sed -n '/^\t\t_grc=0$/,/the record says community is not BASE"/p' "$_ver01")"
	# The guard reads the already captured block: grep can close early without cutting a producer.
	if command grep -q 'act="\$(' <<<"$BLOQUE_VER01" && command grep -q '|| _grc=\$?' <<<"$BLOQUE_VER01"; then
		VER01="$(printf '#!/usr/bin/env bash\nset -euo pipefail\n%s\n' "$BLOQUE_VER01")"
		R17="$(tree ver01)"; seed "$R17" a.sh "$VER01"
		printf '# empty\n' > "$R17/ci/mute-pipefail-baseline.txt"
		rc="$(run_gate "$R17")"
		[ "$rc" = "0" ] && pass_case "the actual check-ver-01-build-tree.sh block (act, || _grc=\$?) remains accepted" \
			|| fail_case "actual ver01: rc=$rc (expected 0) — $(head -c 200 "$T/err")"
	else
		fail_case "cannot find the actual check-ver-01-build-tree.sh block (act / || _grc=\$?): the case cannot be built"
	fi
else
	_cls=""
	if [ -f "$ROOT/scripts/hub-leg.sh" ]; then
		_cls="$(bash "$ROOT/scripts/hub-leg.sh" --classify --root "$ROOT" 2>/dev/null || true)"
	fi
	if [ "$_cls" = "public" ]; then
		pass_case "SCOPED — specimen scripts/check-ver-01-build-tree.sh is hub-only; case 17 has no subject in the public tree"
	else
		fail_case "cannot find the actual check-ver-01-build-tree.sh block (act / || _grc=\$?): the case cannot be built"
	fi
fi

# ── 18 · DISCRIMINATOR: the PREVIOUS regex accepts the comment decoy; the gate does not ──
# The gate is mutated back to its first version —the search over the raw text— and is given
# the tree of case 15. It has to exit 0 (the mockery that the review measured) while the real gate
# exits 1. Without this contrast, case 15 could be green for any other reason.
M18="$T/sut-regex-previous.sh"
python3 - "$SUT" "$M18" <<'MUT'
import sys
s = open(sys.argv[1], encoding="utf-8").read()
v = """rc_guardado_ejecutable(cuerpo, m.end(), l[m.end() - 3] == '"')"""
if v not in s:
    sys.exit(3)
open(sys.argv[2], "w", encoding="utf-8").write(s.replace(v, r"""re.search(r'\|\|\s*[A-Za-z_]\w*=\$\?', cuerpo)""", 1))
MUT
if [ ! -s "$M18" ] || cmp -s "$SUT" "$M18"; then
	fail_case "could not build the previous-regex mutant: there is no artifact to judge"
else
	rc=0
	MUTE_PIPEFAIL_ROOT="$R15" MUTE_PIPEFAIL_BASELINE="$R15/ci/mute-pipefail-baseline.txt" bash "$M18" >/dev/null 2>"$T/err" || rc=$?
	[ "$rc" = "0" ] && pass_case "discriminator: the previous regex accepts the raw-text comment (0); the actual check reports it (1)" \
		|| fail_case "the previous-regex mutant does not reproduce the bypass: rc=$rc (expected 0) — $(head -c 160 "$T/err")"
fi

# ── 19 · MUTANT WITHOUT EXCEPTION: case 11 is reported only because the exception is alive ──
M19="$T/sut-sin-excepcion.sh"
python3 - "$SUT" "$M19" <<'MUT'
import sys
s = open(sys.argv[1], encoding="utf-8").read()
v = """rc_guardado_ejecutable(cuerpo, m.end(), l[m.end() - 3] == '"')"""
if v not in s:
    sys.exit(3)
open(sys.argv[2], "w", encoding="utf-8").write(s.replace(v, "False", 1))
MUT
if [ ! -s "$M19" ] || cmp -s "$SUT" "$M19"; then
	fail_case "could not build the mutant without the exception: there is no artifact to judge"
else
	rc=0
	MUTE_PIPEFAIL_ROOT="$R11" MUTE_PIPEFAIL_BASELINE="$R11/ci/mute-pipefail-baseline.txt" bash "$M19" >/dev/null 2>"$T/err" || rc=$?
	if [ "$rc" = "1" ] && command grep -q 'scripts/a.sh' "$T/err"; then
		pass_case "mutant: removing the exception reports case 11 (1): the exception determines the result"
	else
		fail_case "mutant without the exception: rc=$rc (expected 1 reporting a.sh) — $(head -c 160 "$T/err")"
	fi
fi

# ── 20 · ANSI-C: the root's mockery (`$'it\'s )" || read_rc=$?'`) is reported ─────────
# Literal fixture from the root's review (root-review/fixtures/ansi_quote_decoy). In bash
# `$'…'` closes at the FIRST unescaped quote and `\'` is an escaped quote, so the whole
# string is a single argument of printf; the `)` it carries inside used to cut the body before the `grep` and
# the gate said 0 while the script died with 1 and no message. It is reported, naming `matches`.
ANSI_DECOY='#!/usr/bin/env bash
set -euo pipefail
fail() { echo "OWN GUARD: $*" >&2; exit 1; }
input="$1"
read_rc=0
matches="$(
  printf '"'"'%s'"'"' $'"'"'it\'"'"'s )" || read_rc=$?'"'"'
  grep -c x "$input"
)"
[ "${matches:-0}" = "0" ] || fail "no match count"
echo SCRIPT_REACHED_END
'
R20="$(tree ansi)"; seed "$R20" probe.sh "$ANSI_DECOY"
printf '# empty\n' > "$R20/ci/mute-pipefail-baseline.txt"
bash -n "$R20/scripts/probe.sh" 2>/dev/null && d=ok || d=NO
[ "$d" = "ok" ] && pass_case "the ANSI-C fixture is valid Bash (bash -n)" || fail_case "the ANSI-C fixture is not valid Bash: the case would measure something else"
rc="$(run_gate "$R20")"
if [ "$rc" = "1" ] && command grep -q 'scripts/probe.sh' "$T/err" && command grep -q 'matches' "$T/err"; then
	pass_case "ANSI-C: an escaped quote does not close the string; the body reaches grep and is reported (1, matches)"
else
	fail_case "ANSI-C decoy: rc=$rc (expected 1 naming matches) — $(head -c 200 "$T/err")"
fi
: > "$T/empty20.txt"; rc=0
bash "$R20/scripts/probe.sh" "$T/empty20.txt" >"$T/rt20.out" 2>"$T/rt20.err" || rc=$?
if [ "$rc" = "1" ] && [ ! -s "$T/rt20.out" ] && [ ! -s "$T/rt20.err" ]; then
	pass_case "the fixture exits silently: rc 1 with empty stdout and stderr"
else
	fail_case "the ANSI-C fixture does not exit silently: rc=$rc out=$(wc -c <"$T/rt20.out") err=$(wc -c <"$T/rt20.err")"
fi

# ── 21 · ANSI-C, variant in which a badly read suffix WOULD match ─────────────
# With a space before the final quote, the text left after a badly closed escaped quote
# would be exactly `)" || read_rc=$? ` — a suffix with its delimiter. It is still a
# string, and it is still reported.
ANSI_DECOY2="$(printf '%s\n' "$ANSI_DECOY" | sed 's/read_rc=\$?'"'"'$/read_rc=$? '"'"'/')"
# It is an executable guard of the battery, not fixture text: it keeps the pattern without a pipe.
command grep -q 'read_rc=\$? '"'"'$' <<<"$ANSI_DECOY2" || fail_case "could not build the ANSI-C variant with a trailing space"
R21="$(tree ansi2)"; seed "$R21" probe.sh "$ANSI_DECOY2"
printf '# empty\n' > "$R21/ci/mute-pipefail-baseline.txt"
rc="$(run_gate "$R21")"
if [ "$rc" = "1" ] && command grep -q 'matches' "$T/err"; then
	pass_case "ANSI-C with trailing space (the fake suffix would have a delimiter) is also reported"
else
	fail_case "ANSI-C variant: rc=$rc (expected 1) — $(head -c 200 "$T/err")"
fi

# ── 22 · ANSI-C and `${…}` in POSITIVE: the valid form with those strings inside is accepted ──
# Without this, «recognizing ANSI-C» could become «refusing everything that carries $'»: a positive with the
# escaped quote inside and the real suffix outside, and another with a `)` inside `${…}`.
ANSI_POSITIVE='#!/usr/bin/env bash
set -euo pipefail
rc=0
x="$(printf '"'"'%s\n'"'"' $'"'"'it\'"'"'s'"'"' | grep -c x)" || rc=$?
[ "$rc" -le 1 ] || cannot "reader failed ($rc)"
[ "${x:-0}" = "0" ] || fail "x"
y="$(grep -c "${f//)/}" "$f")" || rc=$?
[ "$rc" -le 1 ] || cannot "reader failed ($rc)"
[ "${y:-0}" = "0" ] || fail "y"
'
R22="$(tree ansi-positive)"; seed "$R22" a.sh "$ANSI_POSITIVE"
printf '# empty\n' > "$R22/ci/mute-pipefail-baseline.txt"
bash -n "$R22/scripts/a.sh" 2>/dev/null || fail_case "the ANSI-C positive control is not valid Bash"
rc="$(run_gate "$R22")"
[ "$rc" = "0" ] && pass_case "positive controls: a real suffix with escaped \$'…' inside and with \${…} containing a ) are accepted" \
	|| fail_case "ANSI-C/braces positive control: rc=$rc (expected 0) — $(head -c 200 "$T/err")"

# ── 23 · FORMS THAT THE LEXER DOES NOT ESTABLISH: there is no exception, and it says so ──
# A backtick or a heredoc inside the substitution returns «unknown»; «unknown» does not grant,
# so the real suffix that follows does NOT count and the assignment is judged as usual (here, it is
# reported because its guard is below). It is the lexer's declared limit, not a failure.
UNKNOWN_FORM='#!/usr/bin/env bash
set -euo pipefail
rc=0
p="$(grep -c `cat pat` "$f")" || rc=$?
[ -n "$p" ] || fail "p"
q="$(grep -c x <<HERE
line)
HERE
)" || rc=$?
[ -n "$q" ] || fail "q"
'
R23="$(tree unknown)"; seed "$R23" a.sh "$UNKNOWN_FORM"
printf '# empty\n' > "$R23/ci/mute-pipefail-baseline.txt"
rc="$(run_gate "$R23")"
if [ "$rc" = "1" ] && command grep -q 'variable `p`' "$T/err" && command grep -q 'variable `q`' "$T/err"; then
	pass_case "backtick and heredoc inside substitution: unsupported form, no exception (p and q reported)"
else
	fail_case "unsupported forms: rc=$rc (expected 1 reporting p and q) — $(head -c 200 "$T/err")"
fi

# ── 24 · MUTANT OF THE PREVIOUS LEXER: without ANSI-C, the root's mockery gets through again ──
# The `$'` branch of the lexer is removed (both, in the substitution and in `${…}`): the escaped
# quote closes the string again, the inner `)` cuts the body before the grep and the mutated
# gate says 0 on the tree of case 20 while the real one says 1.
M24="$T/sut-sin-ansi.sh"
python3 - "$SUT" "$M24" <<'MUT'
import sys
s = open(sys.argv[1], encoding="utf-8").read()
v = """        if s.startswith("$'", i):
            j = _cierre_ansi(s, i + 2)"""
if s.count(v) < 2:
    sys.exit(3)
open(sys.argv[2], "w", encoding="utf-8").write(s.replace(v, """        if False:
            j = _cierre_ansi(s, i + 2)"""))
MUT
if [ ! -s "$M24" ] || cmp -s "$SUT" "$M24"; then
	fail_case "could not build the mutant without ANSI-C: there is no artifact to judge"
else
	rc=0
	MUTE_PIPEFAIL_ROOT="$R20" MUTE_PIPEFAIL_BASELINE="$R20/ci/mute-pipefail-baseline.txt" bash "$M24" >/dev/null 2>"$T/err" || rc=$?
	[ "$rc" = "0" ] && pass_case "mutant without ANSI-C: the root-review bypass is accepted again (0); the actual check reports it (1)" \
		|| fail_case "the mutant without ANSI-C does not reproduce the bypass: rc=$rc (expected 0) — $(head -c 160 "$T/err")"
fi

# ── 25 · BODY MUTANT: with the usual parenthesis count, the mockery gets through too ──
# It is the other half of the defect: even if the lexer knows ANSI-C, if the body were cut at the
# first `)` the grep would be left outside and the subject filter would skip the assignment.
M25="$T/sut-cuenta-parentesis.sh"
python3 - "$SUT" "$M25" <<'MUT'
import sys
s = open(sys.argv[1], encoding="utf-8").read()
v = r"""        _k = _cierre_sustitucion("\n".join(ls[i:]), m.end())"""
if v not in s:
    sys.exit(3)
open(sys.argv[2], "w", encoding="utf-8").write(s.replace(v, "        _k = None", 1))
MUT
if [ ! -s "$M25" ] || cmp -s "$SUT" "$M25"; then
	fail_case "could not build the parenthesis-count mutant: there is no artifact to judge"
else
	rc=0
	MUTE_PIPEFAIL_ROOT="$R20" MUTE_PIPEFAIL_BASELINE="$R20/ci/mute-pipefail-baseline.txt" bash "$M25" >/dev/null 2>"$T/err" || rc=$?
	[ "$rc" = "0" ] && pass_case "parenthesis-count mutant: the body stops before grep and the bypass is accepted (0)" \
		|| fail_case "the counting mutant does not reproduce the bypass: rc=$rc (expected 0) — $(head -c 160 "$T/err")"
fi

# A quoted status expansion preserves the same value as the existing raw form.
R26="$(tree quoted-status)"
cat > "$R26/scripts/capture.sh" <<'EOF_QUOTED_STATUS'
#!/usr/bin/env bash
set -euo pipefail
count="$(grep -c x "$input")" || result="$?"
[ "${count:-0}" = "0" ] || fail "unexpected count: $count"
EOF_QUOTED_STATUS
git -C "$R26" add -A
printf '# empty\n' > "$R26/ci/mute-pipefail-baseline.txt"
rc="$(run_gate "$R26")"
if [ "$rc" = 0 ]; then
	pass_case "quoted exit-status capture protects the outer assignment"
else
	fail_case "quoted exit-status capture: rc=$rc, expected 0 — $(head -c 200 "$T/err")"
fi

# The extra spelling grants no exemption to an incomplete value or quoted text.
quoted_status_case() {
	local name="$1" expected="$2" assignment="$3" fixture got
	fixture="$(tree "quoted-$name")"
	seed "$fixture" capture.sh "#!/usr/bin/env bash
set -euo pipefail
$assignment
[ \"\${count:-0}\" = 0 ] || fail \"unexpected count: \$count\"
"
	printf '# empty\n' > "$fixture/ci/mute-pipefail-baseline.txt"
	got="$(run_gate "$fixture")"
	if [ "$got" = "$expected" ] && { [ "$expected" = 0 ] || command grep -q "variable \`count\`" "$T/err"; }; then
		pass_case "quoted status $name: rc=$got"
	else
		fail_case "quoted status $name: rc=$got, expected $expected — $(head -c 200 "$T/err")"
	fi
}
# These literals are scanner input; this shell must not expand their expressions.
# shellcheck disable=SC2016
{
	quoted_status_case continued 0 'count=$(grep -c x "$input") \
	  || result="$?" # captured'
	quoted_status_case suffix 1 'count="$(grep -c x "$input")" || result="$?"suffix'
	quoted_status_case hash_suffix 1 'count="$(grep -c x "$input")" || result="$?"#suffix'
	quoted_status_case extra_value 1 'count="$(grep -c x "$input")" || result="$? extra"'
	quoted_status_case escaped 1 'count="$(grep -c x "$input")" || result="\$?"'
	quoted_status_case literal 1 'count="$(grep -c x "$input")" || result='"'"'$?'"'"''
	quoted_status_case incomplete 1 'count="$(grep -c x "$input")" || result="$?'
	quoted_status_case comment 1 'count="$(grep -c x "$input")" # || result="$?"'
	quoted_status_case argument 1 'count="$(grep -c '"'"'|| result="$?"'"'"' "$input")"'
}

# Bash, separately from the scanner, must deliver the producer status to its owner.
cat > "$T/quoted-runtime.sh" <<'EOF_QUOTED_RUNTIME'
#!/usr/bin/env bash
set -euo pipefail
produce() { printf '%s\n' x; return 7; }
result=0
count="$(produce | grep -c x)" || result="$?"
printf 'OWNER status=%s count=%s\n' "$result" "$count" >&2
[ "$result" -le 1 ] || exit 2
EOF_QUOTED_RUNTIME
rc=0
bash "$T/quoted-runtime.sh" >"$T/runtime.out" 2>"$T/runtime.err" || rc=$?
if [ "$rc" = 2 ] && command grep -Fxq 'OWNER status=7 count=1' "$T/runtime.err"; then
	pass_case "Bash quoted capture preserves producer status and reaches its owner"
else
	fail_case "Bash quoted capture: rc=$rc — $(head -c 200 "$T/runtime.err")"
fi
sed 's/ || result="\$?"//' "$T/quoted-runtime.sh" > "$T/quoted-unguarded.sh"
rc=0
bash "$T/quoted-unguarded.sh" >"$T/runtime.out" 2>"$T/runtime.err" || rc=$?
if [ "$rc" = 7 ] && [ ! -s "$T/runtime.err" ]; then
	pass_case "Bash unguarded control exits before the diagnostic owner"
else
	fail_case "Bash unguarded control: rc=$rc — $(head -c 200 "$T/runtime.err")"
fi

# ── 14 · LOCALE: the gate does not inherit the collation of whoever launches it ──
# Measured on 2026-09-05: under LC_ALL=es_ES.UTF-8 `comm` warned «not in sorted order» about lists
# sorted in C. It runs under an installed locale other than C, if there is one; if there
# is none it is SAID, and it does not count as passed.
# es_ES is preferred, which is the locale the warning was measured with; if it is missing, any other
# installed locale other than C will do to exercise the collation.
LOC="$(locale -a 2>/dev/null | command grep -iE '^es_ES\.(utf8|UTF-8)$' | head -1 || true)"
[ -n "$LOC" ] || LOC="$(locale -a 2>/dev/null | command grep -iE '^(en_US|de_DE|fr_FR)\.(utf8|UTF-8)$' | head -1 || true)"
if [ -n "$LOC" ]; then
	rc=0
	LC_ALL="$LOC" MUTE_PIPEFAIL_ROOT="$R11" MUTE_PIPEFAIL_BASELINE="$R11/ci/mute-pipefail-baseline.txt" bash "$SUT" >/dev/null 2>"$T/err" || rc=$?
	if [ "$rc" = "0" ] && ! command grep -q 'not in sorted order' "$T/err"; then
		pass_case "under LC_ALL=$LOC the check compares as in C: no sorting warning and rc 0"
	else
		fail_case "locale $LOC: rc=$rc — $(head -c 200 "$T/err")"
	fi
else
	SKIPPED=1
	echo "SKIP no non-C locale is installed: the collation case was NOT exercised"
fi

echo "check-mute-pipefail selftest: $OK passed, $BAD failed${SKIPPED:+, 1 skipped (locale)}"
[ "$BAD" -eq 0 ]
