#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Catch command substitutions that can exit before their diagnostic under pipefail.
# Findings are identified by file and variable, with a bounded diagnostic search window.
set -uo pipefail
# ⛔ FIXED LOCALE. The two lists are sorted with `LC_ALL=C sort -u` and `comm` used to inherit the user's locale:
#    under es_ES.UTF-8 its collation is different, it warns «file 1 is not in sorted order» and
#    may pair wrongly — measured on 2026-09-05 in the preflight with an inherited LC_ALL=es_ES.UTF-8.
#    An instrument that compares lists fixes its collation and does not inherit the language of whoever launches it.
export LC_ALL=C

# ⛔ `--gate`: the production gate does not admit overrides, because of the finding that once cost an entire
#    `lint:format-ratchet` green without executing anything. The battery calls WITHOUT `--gate`.
GATE=0
for _a in "$@"; do [ "$_a" = "--gate" ] && GATE=1; done
if [ "$GATE" -eq 1 ]; then
	for _v in MUTE_PIPEFAIL_ROOT MUTE_PIPEFAIL_BASELINE; do
		if [ -n "${!_v:-}" ]; then
			echo "check-mute-pipefail: COULD NOT CHECK: $_v is set and --gate does not allow overrides" >&2
			exit 2
		fi
	done
fi

ROOT="${MUTE_PIPEFAIL_ROOT:-$(git rev-parse --show-toplevel 2>/dev/null || true)}"
[ -n "$ROOT" ] || { echo "check-mute-pipefail: COULD NOT CHECK: outside a Git tree" >&2; exit 2; }
# ⛔ WHERE THE BASELINE LIVES WAS DECIDED BY TWO CHECKS PULLING IN OPPOSITE DIRECTIONS, and the
#    first choice failed one of the two silently:
#      · bajo `scripts/`, `check-claim-safety` la trata como un guion y exige el bit de ejecucion;
#      · under `design/`, it passes that check… and DOES NOT TRAVEL IN THE EXPORT (design/ publishes ZERO paths),
#        so the published gate would exit rc 2 —«the baseline is missing»— for the public reader.
#        Measured with `export-public.sh --manifest`: the script travels, the file does not.
#    `ci/` travels and already hosts data (`.github/ci/download-contract.txt`), just as the baseline of the
#    format ratchet travels with its own. It satisfies both.
BASE="${MUTE_PIPEFAIL_BASELINE:-$ROOT/.github/ci/mute-pipefail-baseline.txt}"
[ -f "$BASE" ] || { echo "check-mute-pipefail: COULD NOT CHECK: missing baseline $BASE" >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "check-mute-pipefail: COULD NOT CHECK: python3 is not installed" >&2; exit 2; }

CENSUS="$(ROOT="$ROOT" GATE_BASENAME="$(basename "$0")" python3 - <<'PY'
import os, re, subprocess, sys
root = os.environ["ROOT"]
try:
    fs = subprocess.run(["git","-C",root,"ls-files","scripts/"],capture_output=True,text=True,check=True).stdout.split()
except Exception as e:
    print("ERROR ls-files:", e, file=sys.stderr); sys.exit(2)
# ⛔ THIS GATE'S BATTERY CONTAINS THE CLASS BY CONSTRUCTION: its fixtures ARE examples of an
#    assignment that dies mute, and a text scanner does not tell a fixture from real code.
#    The exclusion is DERIVED from the REAL name this file is invoked with —`$(basename "$0")`,
#    which travels through the environment because whoever knows it is bash, not this block—, it is not a hand list:
#    so it cannot grow in silence and it follows the gate if it is renamed. The battery checks it by
#    RENAMING the gate, not by reading this line.
#
#    ⛔ La version anterior ponia `os.path.basename(__file__ if False else "check-mute-pipefail.sh")`
#       —a LITERAL with a scaffolding `if False`— and the comment claimed that it derived. A reader
#       refuted it by copying the gate under another name: it accused its own battery. A comment that
#       describes what the code does NOT do is worse than not having one.
propio = "scripts/test-" + os.environ.get("GATE_BASENAME", "")
fs = [f for f in fs if f.endswith(".sh") and f != propio]
RC_DATA = re.compile(r'\b(grep|comm|diff|cmp)\b')
MSG     = re.compile(r'\b(fail|malo|cannot|die)\b')

# ── The CLOSING of the substitution of an assignment, with lexical state ────────────────────
# What these functions decide is ONE thing: where the substitution of the inspected assignment closes
# (and, for the saved-status exception, what comes JUST AFTER as code).
# It is not a shell parser: it distinguishes single quotes, double quotes and ANSI-C (`$'…'`), escapes,
# comments, `${…}` and nesting of `$(`/`(`, which is what is needed so as not to confuse a
# comment or a string with a closing or with a suffix. Everything it cannot establish (a
# backtick, a heredoc, a closing that does not appear) returns None, and None never grants: doubting
# is not granting — and in the body, None goes back to the usual parenthesis count.
#
# ⛔ ANSI-C, measured by root on 2026-09-06 over 9cfaf1205f: `$'it\'s )" || rc=$?'` is ONE
#    string in bash (`\'` is an escaped quote), and the previous version closed the single
#    quote with a `find` blind to escapes: the rest of the string was read as code. With a
#    `)` inside, moreover, the parenthesis count of the body cut the assignment BEFORE its
#    `grep`, the subject filter did not see an rc reader and the gate said 0 while the script died
#    with 1 and no message. Both things are fixed here: `$'…'` is walked with its escapes, and the
#    body is cut where the lexer says, not where the first `)` falls.
def _cierre_ansi(s, i):
    """s[i] sits just after `$'` -> index of the `'` that closes the ANSI-C string, or None.
    Inside, `\\` escapes the next character, also `'` and `\\`; the FIRST unescaped `'` closes."""
    n = len(s)
    while i < n:
        c = s[i]
        if c == "\\": i += 2; continue
        if c == "'": return i
        i += 1
    return None

def _close_brace(s, i):
    """s[i] sits just after `${` -> index of the `}` that closes, or None. A `)` or a `#`
    inside `${…}` (`${x//)/}`, `${#x}`) neither closes nor comments anything."""
    n = len(s)
    while i < n:
        c = s[i]
        if c == "\\": i += 2; continue
        if c == "}": return i
        if s.startswith("$'", i):
            j = _cierre_ansi(s, i + 2)
            if j is None: return None
            i = j + 1; continue
        if c == "'":
            j = s.find("'", i + 1)
            if j < 0: return None
            i = j + 1; continue
        if c == '"':
            j = _close_double(s, i + 1)
            if j is None: return None
            i = j + 1; continue
        if s.startswith("${", i):
            j = _close_brace(s, i + 2)
            if j is None: return None
            i = j + 1; continue
        if s.startswith("$(", i):
            j = _cierre_sustitucion(s, i + 2)
            if j is None: return None
            i = j + 1; continue
        if c == "`": return None
        i += 1
    return None

def _close_double(s, i):
    """s[i] sits just after an opening `"` -> index of the `"` that closes, or None.
    Between double quotes `$'` and `'` are literals; `${…}` and `$(…)` nest with their own rules."""
    n = len(s)
    while i < n:
        c = s[i]
        if c == "\\": i += 2; continue
        if c == '"': return i
        if s.startswith("${", i):
            j = _close_brace(s, i + 2)
            if j is None: return None
            i = j + 1; continue
        if s.startswith("$(", i):
            j = _cierre_sustitucion(s, i + 2)
            if j is None: return None
            i = j + 1; continue
        if c == "`": return None
        i += 1
    return None

def _cierre_sustitucion(s, i):
    """s[i] sits just after a `$(` -> index of the `)` that closes it, or None."""
    n, depth = len(s), 1
    while i < n:
        c = s[i]
        if c == "\\": i += 2; continue
        if s.startswith("$'", i):
            j = _cierre_ansi(s, i + 2)
            if j is None: return None
            i = j + 1; continue
        if c == "'":
            j = s.find("'", i + 1)
            if j < 0: return None
            i = j + 1; continue
        if c == '"':
            j = _close_double(s, i + 1)
            if j is None: return None
            i = j + 1; continue
        if s.startswith("${", i):
            j = _close_brace(s, i + 2)
            if j is None: return None
            i = j + 1; continue
        if c == "`" or s.startswith("<<", i): return None
        if c == "#" and (i == 0 or s[i - 1] in " \t\n;|&("):
            j = s.find("\n", i)
            if j < 0: return None
            i = j; continue
        if s.startswith("$(", i): depth += 1; i += 2; continue
        if c == "(": depth += 1; i += 1; continue
        if c == ")":
            depth -= 1
            if depth == 0: return i
        i += 1
    return None

# The suffix: only spaces and `\`+newline continuations between the end of the word and the `||`,
# Accept raw or double-quoted status, followed by the existing list boundary.
# A `||` on the next line WITHOUT `\` is not a continuation in bash: it is a syntax error, and
# does not count.
# After a quoted value, an adjacent # is part of the word, not a comment.
SUFFIX_RC = re.compile(
    r'(?:[ \t]|\\\n)*\|\|[ \t]*[A-Za-z_]\w*='
    r'(?:\$\?(?=[ \t\n;&|#)}]|$)|"\$\?"(?=[ \t\n;&|)}]|$))'
)

def rc_guardado_ejecutable(cuerpo, after_open, quoted):
    """-> True only if the substitution of the assignment closes inside `body` and what
    follows, as code, is `|| name=$?` closing the list. `after_open` is the index just
    after the `$(` of the assignment; `quoted`, if it opened with `"$(` (then the closing is `)"`)."""
    k = _cierre_sustitucion(cuerpo, after_open)
    if k is None: return False
    pos = k + 1
    if quoted:
        if pos >= len(cuerpo) or cuerpo[pos] != '"': return False
        pos += 1
    return SUFFIX_RC.match(cuerpo, pos) is not None
for f in fs:
    try: s = open(os.path.join(root,f), encoding="utf8", errors="replace").read()
    except OSError: continue
    if "pipefail" not in s or not re.search(r"set -[a-z]*e", s): continue
    ls = s.split("\n")
    for i, l in enumerate(ls):
        m = re.match(r'^\s*([A-Za-z_]\w*)=\"?\$\(', l)
        if not m: continue
        var = m.group(1)
        # consume the substitution, its continuations and an OWN adjacent `||`
        # ⛔ THE BODY IS CUT WHERE THE LEXER CLOSES the substitution. The usual parenthesis count
        #    stopped at the first `)` even if it was inside a string or a
        #    comment, and a body truncated before its `grep` took the assignment out of the census
        #    (the root's ANSI-C bypass). If the lexer does not establish the closing, it is counted as
        #    before: the count grants nothing, it only delimits.
        cuerpo, j = l, i
        _k = _cierre_sustitucion("\n".join(ls[i:]), m.end())
        if _k is not None:
            j = i + "\n".join(ls[i:]).count("\n", 0, _k)
            cuerpo = "\n".join(ls[i:j+1])
        else:
            while j+1 < len(ls) and cuerpo.count("$(") > cuerpo.count(")"):
                j += 1; cuerpo += "\n" + ls[j]
        while j+1 < len(ls) and (ls[j].rstrip().endswith("\\") or re.match(r'^\s*\|\|', ls[j+1])):
            j += 1; cuerpo += "\n" + ls[j]
        if not RC_DATA.search(cuerpo): continue
        if re.search(r'\|\|\s*(true|:|cannot|fail|malo|die)', cuerpo): continue   # already protected
        # ⛔ SAVED STATUS, ONLY AS AN EXECUTABLE SUFFIX. `x="$(grep …)" || _rc=$?` cannot
        #    die mute: the `||` disarms `set -e` for THAT list. That it also keeps the rc is what
        #    makes the form useful (check-ver-01-build-tree.sh:295 separates «zero
        #    matches» from «broken reader» this way; the scanner accused it, measured on 2026-09-05), but it
        #    is NOT what grants the exception: the header admits `|| true` and `|| :`, which keep
        #    nothing. What grants it is that the suffix EXISTS and is CODE attached to the closing
        #    of this assignment. `|| echo x` is not that form and still counts.
        #    ⛔ AND IT IS NOT DECIDED ON RAW TEXT. The first version looked for the spelling with a regex
        #       over the whole multiline body and the independent review defeated it with a
        #       comment INSIDE the substitution (`# … || read_rc=$?`): gate 0, the script dies
        #       with 1 and no message. A comment —also at the end of a line—, a quoted string,
        #       interior text or a nested structure are not a suffix. The assignment is walked
        #       with lexical state up to ITS closing and only what comes after counts; if the form
        #       is not established, there is no exception. The three protections of the line above
        #       keep their usual scope: they do not share this analysis.
        if rc_guardado_ejecutable(cuerpo, m.end(), l[m.end() - 3] == '"'): continue   # EXECUTABLE suffix
        sig = "\n".join(ls[j+1:j+5])
        if MSG.search(sig) and re.search(r'\$\{?'+var+r'\b', sig):
            print(f"{f}\t{var}\t{i+1}")
PY
)" || { echo "check-mute-pipefail: COULD NOT CHECK: scan failed" >&2; exit 2; }

# An empty output is legitimate (zero findings) and is not told apart from a failure by the text: that is why
# the rc of the census is read above and this block only compares.
TODAY="$(printf '%s\n' "$CENSUS" | awk -F'\t' 'NF>=2 {print $1"\t"$2}' | LC_ALL=C sort -u)"
LB="$(command grep -vE '^\s*(#|$)' "$BASE" | LC_ALL=C sort -u)"

NEW_FINDINGS="$(comm -23 <(printf '%s\n' "$TODAY") <(printf '%s\n' "$LB") | command grep -v '^$' || true)"
IDOS="$(comm -13 <(printf '%s\n' "$TODAY") <(printf '%s\n' "$LB") | command grep -v '^$' || true)"

n_today=$(printf '%s\n' "$TODAY" | command grep -c . || true)
n_lb=$(printf '%s\n' "$LB" | command grep -c . || true)
echo "check-mute-pipefail: $n_today current violation(s), $n_lb in the baseline."

if [ -n "$IDOS" ]; then
	echo "check-mute-pipefail: the backlog can shrink; these cases no longer violate the rule but remain in the baseline:" >&2
	printf '%s\n' "$IDOS" | sed 's/^/    /' >&2
	echo "    Remove them from $BASE in the commit that fixes them." >&2
fi

if [ -n "$NEW_FINDINGS" ]; then
	echo "check-mute-pipefail: ⛔ NEW VIOLATION — may exit silently before its own diagnostic:" >&2
	while IFS=$'\t' read -r f v; do
		[ -n "$f" ] || continue
		ln="$(printf '%s\n' "$CENSUS" | awk -F'\t' -v a="$f" -v b="$v" '$1==a && $2==b {print $3; exit}')"
		echo "    $f:${ln:-?}  variable \`$v\`" >&2
	done <<EOF_NEW
$NEW_FINDINGS
EOF_NEW
	echo "    Fix: n=\"\$( { grep … || true; } | head -1 )\" — \`|| true\` handles exit 1 and SIGPIPE exit 141." >&2
	exit 1
fi

echo "check-mute-pipefail: the backlog has not increased."
exit 0
