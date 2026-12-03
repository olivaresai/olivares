#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Battery for `scripts/check-capture-view-keys.py`.
#
# ⛔ WHAT REALLY HAS TO BE TESTED HERE IS NOT THAT IT FINDS THINGS: it is that it DOES NOT OVER-REPORT. The first
#    version of that gate carried an allowlist of nested names and gave SEVEN false positives
#    (`body`, `status`, `json`… of a `fulfill` inside a closure). A noisy gate gets ignored, and
#    an ignored gate is worse than not having one. That is why half of the cases below are
#    NO-FIRE cases, and case 3 is literally the one that the allowlist version failed.
set -u -o pipefail

if ! command -v python3 >/dev/null 2>&1; then
	printf 'test-check-capture-view-keys: COULD NOT CHECK: python3 is not installed\n' >&2
	exit 2
fi

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
GATE="$ROOT/scripts/check-capture-view-keys.py"
T="$(mktemp -d)"
trap 'rm -rf "$T"' EXIT

ok=0
fail=0
pass_case() { printf 'ok   %s\n' "$1"; ok=$((ok + 1)); }
fail_case() { printf 'FAIL %s\n' "$1"; fail=$((fail + 1)); }
OUTPUT="$T/output.txt"
rc_of() { python3 "$GATE" "$@" >"$OUTPUT" 2>&1; printf '%s' "$?"; }
rc_of_with() { local g="$1"; shift; python3 "$g" "$@" >"$OUTPUT" 2>&1; printf '%s' "$?"; }
matches() { command grep -qE "$1" "$OUTPUT"; }

# The header of the fixtures. ⛔ The closers below ALWAYS add a minimal harness that binds a
# variable to an entry: without `for (const view of VIEWS)` the gate cannot read the invocations and
# answers 2 —correctly—, so a fixture without a harness would not prove what it claims to prove.
fixture_header() {
	cat <<'TS'
const VIEWS: {
  id: string
  path: string
  settle?: number
  despues?: (page: import('@playwright/test').Page) => Promise<void>
}[] = [
TS
}
harness() {
	cat <<'TS'
for (const view of VIEWS) {
  void view.id
  void view.path
  if (view.despues) void view.despues
}
TS
}

# ── 0-bis · THE BATTERY AUDITS ITSELF: NO MESSAGE EXECUTES ANYTHING ───────────────────────────
# ⛔ THIS WITNESS EXISTED IN `test-seed-adoption-otlp.sh` AND NOT HERE, and the asymmetry was not theoretical:
#    one of my messages in this very battery carried `` `alfa.despuess` `` unescaped inside
#    double quotes, that is, a COMMAND SUBSTITUTION. The shell executed it, it came out empty, and the
#    failure read «the diagnostic names : directs the reader to the clean loop» — a mutilated red
#    exactly where one has to understand what happened.
#
#    A mutation uncovered it, not a reading: the mutant died and its message came without the datum.
#    A convention that has a guard in one battery and not in its sibling is a habit, not a rule.
if command grep -q '[^\\]`' <(command grep -nE "^[[:space:]]*(pass_case|fail_case) \"" "$0"); then
	command grep -nE "^[[:space:]]*(pass_case|fail_case) \"" "$0" | command grep '[^\\]`' >&2
	fail_case "messages contain UNESCAPED backticks inside double quotes: the shell executes them"
else
	pass_case "no test message contains an unescaped backtick inside double quotes"
fi

# valid_death — rc 0 if the LAST captured output is a READABLE death of the subject and not a
# blow-up of the mutant.
# ⛔ MEASURED IN THIS SAME BATTERY, not assumed: substituting the template mutant with one that
#    blows up with `NameError`, case 4-sexies said «DIES in case 4-quinquies, AND BY NAME»
#    and the battery stayed at 25/0. The mutant never got to run and the harness credited it.
#    The two cases that are credited by the ABSENCE of a message (`if ! matches …`) have that shape: what
#    they look for is that the mutant STOPS saying something, and a mutant dead before it is born does not
#    say it either. It is the class that a reader found in the sibling battery an hour ago.
valid_death() {
	if [ ! -s "$OUTPUT" ]; then
		return 1
	fi
	if command grep -qE 'Traceback \(most recent call last\)' "$OUTPUT"; then
		return 1
	fi
	return 0
}

# require_built <mutant file> <label> — rc 0 if the mutant EXISTS and DIFFERS from the
# subject. It is called BEFORE running it.
# ⛔ `valid_death` covers the BLOW-UP AT RUNTIME and not the CONSTRUCTION: the constructors of this
#    battery carry `assert mut != src`, so a moved anchor leaves the file UNWRITTEN and what
#    runs afterwards is a file that does not exist. What happens then depends on accidents
#    —that `$OUTPUT` keeps the previous run, that python prints «can't open file»— and none
#    of those is a verdict. It is checked beforehand and stated, instead of deduced from the output.
#
#    And it is also required to DIFFER: a mutant identical to the subject is built without error and mutates nothing.
require_built() {
	if [ ! -s "$1" ]; then
		fail_case "COULD NOT CHECK: $2 was not built (missing or empty file): there is no artifact to judge"
		return 1
	fi
	if cmp -s "$GATE" "$1"; then
		fail_case "COULD NOT CHECK: $2 is IDENTICAL to the subject: no mutation occurred and a pass proves nothing"
		return 1
	fi
	return 0
}

# ── 1 · the REAL file of the repository is up to date ─────────────────────────────────────────
r="$(rc_of "$ROOT/web/e2e/docs-captures.spec.ts")"
if [ "$r" = "0" ] && matches 'no findings: type, entries, and property accesses agree'; then
	pass_case "the repository spec uses no undeclared keys and reports that result"
elif [ "$r" = "0" ]; then
	fail_case "returned 0 without the clean-result line: silence does not prove the subject was checked"
else
	fail_case "repository spec returned $r: an entry key is missing from the type (run the check for details)"
fi

# ── 2 · a TYPO in the hook key must exit 1 ───────────────────────────────────────────────────
# It is the case that gives the gate its meaning: `despuess` fails nowhere — the harness evaluates
# `if (view.despues)`, it comes out false, it hooks nothing, and the capture is saved with the default
# tab while its `id` promises the internal state.
{
	fixture_header
	cat <<'TS'
  { id: 'work-decisions', path: '/work', despuess: async (page) => { await page.click('x') } },
]
TS
	harness
} >"$T/typo.ts"
r="$(rc_of "$T/typo.ts")"
if [ "$r" = "1" ] && matches 'despuess. in typo\.ts' && matches 'an entry uses it, but the type does not declare it'; then
	pass_case "a hook-name typo (despuess) returns 1 with the key, filename and reason"
elif [ "$r" = "1" ]; then
	fail_case "returned 1 without key+filename+reason: entry-to-type validation is unverified"
else
	fail_case "the typo should return 1 but returned $r: the check missed its intended defect"
fi

# ── 3 · NO-FIRE · NESTED keys inside a closure ───────────────────────────────────────────────
# ⛔ THIS IS THE CASE THAT THE ALLOWLIST VERSION FAILED. `status`, `body` and `contentType` belong
#    to a Playwright `fulfill`, not to the entry. If the gate reports them, someone switches it off.
{
	fixture_header
	cat <<'TS'
  {
    id: 'x',
    path: '/x',
    despues: async (page) => {
      await page.route('**/v1/x', (route) =>
        route.fulfill({ status: 200, contentType: 'application/json', body: '{}' }),
      )
      await page.getByRole('tab', { name: /^y$/i }).click({ timeout: 8_000 })
    },
  },
]
TS
	harness
} >"$T/nested.ts"
r="$(rc_of "$T/nested.ts")"
if [ "$r" = "0" ] && matches 'no findings'; then
	pass_case "nested closure keys are NOT reported (depth-based, without an allowlist)"
elif [ "$r" = "0" ]; then
	fail_case "returned 0 without a clean-result line: the check may not have measured anything"
else
	fail_case "the check reported nested keys (rc $r): false positives have returned"
fi

# ── 4 · NO-FIRE · the prose of comments is not code ─────────────────────────────────────────
# The real spec has huge comments that cite `id:`, `path:` and field names. A token regex
# would count the prose of the file it measures — a defect already on file in this house.
{
	fixture_header
	cat <<'TS'
  {
    id: 'x',
    // ⛔ The prose goes INSIDE the entry on purpose: outside, the depth already discards it and the
    //    case would not test comment deletion. The first version put it outside and its
    //    mutant survived — the fixture did not exercise what it claimed to exercise.
    // Here it is explained that there used to be an invented field: and another phantom: that were removed.
    /* A multi-line block, and the next line STARTS as if it were a key:
    phantom: 'this is prose, not a field'
    */
    path: '/x',
  },
]
TS
	harness
} >"$T/prose.ts"
r="$(rc_of "$T/prose.ts")"
if [ "$r" = "0" ] && matches 'no findings'; then
	pass_case "keys mentioned in COMMENTS do not count as usage"
elif [ "$r" = "0" ]; then
	fail_case "returned 0 without a clean-result line: the check may not have measured anything"
else
	fail_case "the check counted prose (rc $r)"
fi

# ── 4-bis · THE INVOCATION TYPO, which is the only one that does real harm ───────────────────
# ⛔ IT IS THE CASE THAT THE GATE PROMISED AND DID NOT HAVE. The entry is FINE —`despues` declared and used—
#    and the harness reads `view.despuess`. It fails nowhere: the condition comes out false, nothing
#    gets hooked, and the capture is saved with the default tab while its `id` promises the
#    internal state. The previous version of the gate exited **rc 0** here, saying «none».
{
	cat <<'TS'
const VIEWS: {
  id: string
  path: string
  despues?: (page: import('@playwright/test').Page) => Promise<void>
}[] = [
  { id: 'x', path: '/x', despues: async (page) => { await page.click('t') } },
]
async function capturar(view: (typeof VIEWS)[number], page: any) {
  if (view.despuess) await view.despuess(page)
}
TS
} >"$T/invocation-typo.ts"
r="$(rc_of "$T/invocation-typo.ts")"
if [ "$r" = "1" ] && matches 'despuess.*invocation-typo\.ts' && matches 'property-access typo'; then
	pass_case "a property-access typo returns 1 with the key AND filename"
elif [ "$r" = "1" ]; then
	fail_case "returned 1 without key+filename: the failure does not identify where to look"
else
	fail_case "the property-access typo should return 1 but returned $r: the intended defect was missed"
fi

# ── 4-ter · MUTANT: the cross-check with the INVOCATIONS is removed ───────────────────────────
# It is exactly the previous version of the gate. It must DIE in case 4-bis, and by MESSAGE.
mI="$T/mI.py"
python3 - "$GATE" "$mI" <<'PY'
import sys
src = open(sys.argv[1]).read()
# ⛔ I MOVED THIS ANCHOR MYSELF, THIS SAME NIGHT, and the battery did not notice: the cure that makes the
# diagnostic name the REAL invoker rewrote this loop, the constructor's `assert` fired, the
# file was not written… and case 4-bis stayed GREEN crediting nothing. `require_built`
# uncovered it, not a reading. A cure disarms the mutants that point at what it cures.
old = (
    "    for n in sorted(nombres):\n"
    "        for k in re.findall(rf\"\\b{re.escape(n)}\\.(\\w+)\", limpio_todo):\n"
    "            invocadas.add(k)\n"
    "            quien.setdefault(k, []).append(n)"
)
new = "    pass  # MUTANT: invocations are not read (the version that exited rc 0 on the typo)"
mut = src.replace(old, new)
assert mut != src, "the property-access mutant was not applied"
open(sys.argv[2], "w").write(mut)
PY
if require_built "$mI" "mutant without property accesses"; then
	r="$(rc_of_with "$mI" "$T/invocation-typo.ts")"
	# ⛔ THE JUDGMENT GOES INSIDE THE SUCCESS BRANCH, and a reader caught this on the version that introduced the
	#    guard. Before, the failure branch did `r=99` and the judgment block ran ANYWAY — against the
	#    `$OUTPUT` of the PREVIOUS run, which is still on disk. That is: the guard cut properly and
	#    also produced a SECOND false diagnostic, over the output of another case.
	#
	#    It is literally the accident that I named when writing it («that `$OUTPUT` keeps the previous
	#    run»), biting through the path that the guard itself opens when it fails. A new control
	#    brings its own failure branch, and that branch also has to be written.
	# ⛔ IT IS NOT CREDITED BY rc, AND THIS BIT ME WHILE WRITING IT. Without reading invocations the mutant KEEPS
	#    exiting 1 — but through the «dead hook» leg, which is ANOTHER finding. A mutant that dies in
	#    the previous leg does not credit the one it names: it is required NOT to say the typo thing.
	if ! valid_death; then
		fail_case "COULD NOT CHECK: the mutant without property accesses CRASHED (Traceback): a crash proves nothing"
	elif ! matches 'property-access typo'; then
		pass_case "the mutant that ignores PROPERTY ACCESSES no longer reports the typo: case 4-bis covers it"
	else
		fail_case "the mutant without property accesses still reports the typo (rc $r): inspect the mutant"
	fi
fi

# ── 4-quater · MUTANT: the diagnostic loses the FILE ──────────────────────────────────────────
# ⛔ The reader pointed out that removing the key+path diagnostic left the battery at 7/0: the message that
#    makes the gate useful was not protected by anything. This mutant removes it and case 4-bis, which
#    now requires the file on the line, has to see it.
mF="$T/mF.py"
python3 - "$GATE" "$mF" <<'PY'
import sys
src = open(sys.argv[1]).read()
old = 'print(f"  ⛔ `{k}` in {file_name}: {porque}")'
new = 'print(f"  ⛔ {porque}")'
mut = src.replace(old, new)
assert mut != src, "the diagnostic mutant was not applied"
open(sys.argv[2], "w").write(mut)
PY
r="$(rc_of_with "$mF" "$T/invocation-typo.ts")"
if [ "$r" = "1" ] && ! matches 'despuess.*invocation-typo\.ts'; then
	pass_case "removing the FILENAME from the diagnostic is DETECTABLE: the failure no longer identifies the location"
else
	fail_case "the diagnostic mutant is indistinguishable: the message remains unprotected"
fi

# ── 5 · missing file => 2, not 0 ─────────────────────────────────────────────────────────────
r="$(rc_of "$T/missing.ts")"
if [ "$r" = "2" ] && matches 'COULD NOT CHECK' && matches 'No such file'; then
	pass_case "a missing file returns rc 2 (could not check), with the reason"
elif [ "$r" = "2" ]; then
	fail_case "returned 2 without explaining why the subject could not be checked"
else
	fail_case "a missing file should return 2 but returned $r"
fi

# ── 6 · a spec that the gate does NOT understand => 2, not 0 ──────────────────────────────────
# ⛔ IT IS RULE 5 OF THE CANON. If tomorrow the spec declares `VIEWS` in another way, the gate CANNOT
#    say «clean»: it could not look. Without this case, a refactor would switch the gate off in green.
printf 'const SOMETHING_ELSE = []\n' >"$T/odd.ts"
r="$(rc_of "$T/odd.ts")"
if [ "$r" = "2" ] && matches 'COULD NOT CHECK' && matches 'cannot find the declaration'; then
	pass_case "an unsupported spec format returns rc 2 and names the missing declaration"
elif [ "$r" = "2" ]; then
	fail_case "returned 2 without naming the missing item: the failed refactor cannot be located"
else
	fail_case "an unrecognized spec should return 2 but returned $r"
fi

# ── 7 · MUTANT: the deletion of BLOCK comments is removed ────────────────────────────────────
# ⛔ IT ATTACKS THE BLOCK ONE AND NOT THE LINE ONE, AND THE REASON IS A MEASUREMENT. The first attempt mutated the
#    deletion of `//` and SURVIVED — and chasing it shows why: the key is recognized with the
#    anchor `^|{|,`, and on a `//` comment line the `//` comes first, so a `//` can NEVER
#    produce a false key. Line deletion is redundant defense with that anchor; the
#    BLOCK one is not, because a line INSIDE `/* */` can start with `word:`. A mutant that
#    survives does not always accuse the case: sometimes it says that the line it attacks holds nothing up.
m1="$T/m1.py"
python3 - "$GATE" "$m1" <<'PY'
import sys
src = open(sys.argv[1]).read()
old = '    limpio = re.sub(r"/\\*.*?\\*/", blanquea, cuerpo, flags=re.S)'
new = '    limpio = cuerpo  # MUTANT: BLOCK comments are no longer deleted'
mut = src.replace(old, new)
assert mut != src, "mutant 1 was not applied"
open(sys.argv[2], "w").write(mut)
PY
r="$(rc_of_with "$m1" "$T/prose.ts")"
if [ "$r" = "1" ] && matches 'phantom'; then
	pass_case "the mutant that keeps BLOCK comments FAILS in case 4 for the invented key"
elif [ "$r" = "1" ]; then
	fail_case "the mutant returned 1 for ANOTHER reason: block-comment removal is unverified (inspect output)"
else
	fail_case "the block-comment mutant SURVIVED (rc $r): case 4 proves nothing"
fi

# ── 2-bis · THE FIRST KEY OF AN ENTRY WRITTEN ON ONE LINE ─────────────────────────────────────
# ⛔ THIS CASE WAS MISSING AND THE GATE LET A REAL TYPO THROUGH. Case 2 claims to be «the one that gives the
#    gate its meaning», but puts its typo in THIRD position, so it measured something else: the scanner's
#    alternation consumed the `{` and the FIRST key of an inline entry did not enter `usadas`.
#    Measured on the real spec before curing: `{ idd: 'inventory', …}` gave «no findings» and
#    rc 0 — and `id` is the key with which the harness NAMES the test and the capture file.
{
	fixture_header
	cat <<'TS'
  { idd: 'x', path: '/x' },
]
TS
	harness
} >"$T/first-key.ts"
r="$(rc_of "$T/first-key.ts")"
if [ "$r" = "1" ] && matches 'idd. in first-key\.ts' && matches 'the type does not declare it'; then
	pass_case "a typo in the FIRST key of an inline entry returns 1 and names it"
elif [ "$r" = "1" ]; then
	fail_case "returned 1 without naming the key: the failure cannot be located"
else
	fail_case "a typo in the first inline-entry key returned $r: the scanner missed it"
fi

# ── 2-ter · MUTANT: back to the alternation that consumed the brace ────────────────────────
mP="$T/mP.py"
python3 - "$GATE" "$mP" <<'PY2'
import sys
src = open(sys.argv[1]).read()
old = '(?<=[\\{,])\\s*(\\w+)\\s*:|^\\s*(\\w+)\\s*:'
# ⛔ Group 2 has to KEEP EXISTING: my first version suppressed it and the mutant died
# with `IndexError: no such group` — by CRASH and not by the defect, which is the class of mutant that
# credits that the script breaks and not that the guard works. `(?!)` never matches and keeps the group.
new = '(?:^|[\\{,])\\s*(\\w+)\\s*:|(?!)(\\w+)'
mut = src.replace(old, new, 1)
assert mut != src, "the lookbehind mutant was not applied"
compile(mut, "mP", "exec")
open(sys.argv[2], "w").write(mut)
PY2
r="$(rc_of_with "$mP" "$T/first-key.ts")"
# ⛔ The DEFECT is required, not just any rc: the mutant has to exit 0 saying «no
#    findings» —which is the blindness— and NOT die with an exception. A mutant that blows up credits
#    that the script breaks, not that the guard works.
if [ "$r" = "0" ] && matches 'no findings'; then
	pass_case "the mutant consuming the brace ALLOWS the typo and reports no findings: case 2-bis catches it"
elif matches 'Traceback'; then
	fail_case "the mutant crashed with an EXCEPTION instead of reproducing the blind spot: lookbehind is unverified"
else
	fail_case "the mutant did not reproduce the blind spot (rc $r): case 2-bis proves nothing"
fi

# ── 8 · THE DEAD HOOK, third direction of the cross-check ─────────────────────────────────────
# ⛔ THIS DIRECTION HAD NEITHER FIXTURE NOR MUTANT, and the battery came out 10/0 with the loop REMOVED —
#    I checked by removing it before writing this. It is the symmetric case of 4-bis: there the harness
#    invokes something that no entry brings; here the entries bring something that the harness NEVER
#    invokes. It hurts just the same and in silence: the author believes they asked for a wait and the capture comes out without
#    it. `settle` is declared in the type and set by the entry, and the harness only reads
#    id/path/despues.
{
	fixture_header
	cat <<'TS'
  { id: 'x', path: '/x', settle: 900 },
]
TS
	harness
} >"$T/unused-hook.ts"
r="$(rc_of "$T/unused-hook.ts")"
if [ "$r" = "1" ] && matches 'settle. in unused-hook\.ts' && matches 'unused hook'; then
	pass_case "a key supplied by ENTRIES but never accessed by the harness returns 1 as an unused hook"
elif [ "$r" = "1" ]; then
	fail_case "returned 1 without key+filename+unused hook: the third direction is unverified"
else
	fail_case "the unused hook should return 1 but returned $r: entries request a key nobody reads"
fi

# ── 8-bis · MUTANT: the dead-hook loop is removed ─────────────────────────────────────────────
# ⛔ IT IS THE MUTANT THAT THE BATTERY DID NOT HAVE. Without it, removing those two lines leaves the battery green and
#    the third direction is left as decoration. It dies in case 8, and it is required to DIE BY ITS
#    NAME: it is not enough that the rc changes, it has to stop saying 'unused hook'.
mG="$T/mG.py"
python3 - "$GATE" "$mG" <<'PY2'
import sys
src = open(sys.argv[1]).read()
old = ('    for k in sorted((usadas & declaradas) - invocadas):\n'
       '        anota(k, "entries provide it, but the harness never accesses it: unused hook")')
new = "    pass  # MUTANT: the unused-hook cross-check is no longer done"
mut = src.replace(old, new)
assert mut != src, "the unused-hook mutant was not applied"
open(sys.argv[2], "w").write(mut)
PY2
r="$(rc_of_with "$mG" "$T/unused-hook.ts")"
if [ "$r" = "0" ] && ! matches 'unused hook'; then
	pass_case "the mutant removing unused-hook validation FAILS in case 8 for that hook"
else
	fail_case "the unused-hook mutant survived (rc $r): case 8 does not verify that direction"
fi

# ── 2-quater · A «DECLARED» KEY INSIDE A COMMENT OF THE TYPE ──────────────────────────────────
# ⛔ SECOND FALSE NEGATIVE OF THE SAME GATE, and of the same day. The gate blanked out prose for the
#    body of the array and for the sweep of invocations, and the TYPE SIDE was the only one that ran
#    on the raw source — so a comment line that starts with `word:` entered
#    `declaradas` as if it were a declaration. Measured on the REAL spec before curing:
#    removing `despues` from the type and leaving it MENTIONED in a `/* */`, the gate listed it under
#    «declared in the type» and exited rc 0 «no findings». And that is, word for word, the state
#    that the gate's header declares as its reason for existing (`despues` invoked and absent from the type): a
#    comment that names the missing key was enough to switch off the finding that justifies it.
{
	cat <<'TS'
const VIEWS: {
  id: string
  path: string
  /* PENDING to be properly declared (this is PROSE, not a declaration):
     despues: (page: Page) => Promise<void>
  */
}[] = [
  { id: 'x', path: '/x', despues: async () => {} },
]
TS
	harness
	printf '  void view.despues\n}\n'
} >"$T/type-in-prose.ts"
r="$(rc_of "$T/type-in-prose.ts")"
if [ "$r" = "1" ] && matches 'despues. in type-in-prose\.ts'; then
	pass_case "a key mentioned ONLY in a type comment is undeclared: returns 1 and names it"
elif [ "$r" = "1" ]; then
	fail_case "returned 1 without naming the key: the failure cannot be located"
else
	fail_case "a key mentioned only in type prose returned $r: the type is still read without stripping comments"
fi

# ── 2-quinquies · MUTANT: the type is read from the raw source again ─────────────────────────
mQ="$T/mQ.py"
python3 - "$GATE" "$mQ" <<'PY2'
import sys
src = open(sys.argv[1]).read()
old = 'm = re.search(r"const " + nombre + r":\\s*\\{(.*?)\\}\\[\\]\\s*=", src_sin_prosa, re.S)'
new = 'm = re.search(r"const " + nombre + r":\\s*\\{(.*?)\\}\\[\\]\\s*=", src, re.S)  # MUTANT: raw type'
mut = src.replace(old, new, 1)
assert mut != src, "the raw-type mutant was not applied"
compile(mut, "mQ", "exec")  # a mutant that does not compile credits nothing
open(sys.argv[2], "w").write(mut)
PY2
r="$(rc_of_with "$mQ" "$T/type-in-prose.ts")"
# The DEFECT is required —rc 0 saying «no findings»— and NOT just any exception.
if [ "$r" = "0" ] && matches 'no findings'; then
	pass_case "reading the raw type counts a prose key as declared and reports no findings: case 2-quater catches it"
elif matches 'Traceback'; then
	fail_case "the raw-type mutant crashed with an EXCEPTION instead of reproducing the blind spot"
else
	fail_case "the raw-type mutant did not reproduce the blind spot (rc $r): case 2-quater proves nothing"
fi

# ── 2-sexies · THE GATE'S PREMISE IS MEASURED, NOT RECITED ────────────────────────────────────
# ⛔ The gate printed as part of its verdict «NO tsconfig includes `e2e/`» — a fact about
#    the repository, verified ONCE by hand and asserted ever since in every red. The day
#    someone puts `e2e/` in a tsconfig —which is DESIRABLE, and the header of this very file says
#    so— the gate would go on saying that nobody does it: its reason for existing would become false
#    while it keeps printing it. A guarantee written where there is no control.
reason_with() { # $1 = dir with the tsconfig files (the gate cwd)
	( cd "$1" && python3 -c '
import importlib.util, sys
spec = importlib.util.spec_from_file_location("g", sys.argv[1])
g = importlib.util.module_from_spec(spec); sys.modules["g"] = g; spec.loader.exec_module(g)
print(g.razon_de_existir())
' "$GATE" )
}
mkdir -p "$T/ts-without/web" "$T/ts-with/web" "$T/ts-empty"
printf '{"include":["src"]}\n' >"$T/ts-without/web/tsconfig.app.json"
printf '{"include":["src","e2e"]}\n' >"$T/ts-with/web/tsconfig.app.json"
r_without="$(reason_with "$T/ts-without")"
r_with="$(reason_with "$T/ts-with")"
r_empty="$(reason_with "$T/ts-empty")"
if ! command grep -q 'checked now' <<<"$r_without"; then
	fail_case "with a tsconfig excluding e2e, the check does not report measuring it: $r_without"
elif ! command grep -q 'A tsconfig NAMES' <<<"$r_with"; then
	fail_case "with a tsconfig including e2e, the check still claims none includes it: $r_with"
elif ! command grep -q 'could not check' <<<"$r_empty"; then
	fail_case "without any tsconfig, the check makes an unverified assertion: $r_empty"
else
	pass_case "the check measures its premise: asserts it, retracts it if a tsconfig includes e2e, and makes no claim if unreadable"
fi

# ── 2-septies · THE UNIVERSE IS DERIVED, NOT WRITTEN BY HAND ──────────────────────────────────
# ⛔ The gate pinned its universe to ONE file (`RUTA`) and came out green. Measured on the real tree:
#    `web/e2e/` has TWO `VIEWS` tables, and the one in `management-views.spec.ts` was looked at by NOBODY —
#    also with no declared type, that is, with the door wide open. A universe written by
#    hand does not give a noisy false green: it gives a SILENT one, because what it does not enumerate does not exist.
mkdir -p "$T/uni/web/e2e"
cat >"$T/uni/web/e2e/a-clean.spec.ts" <<'TS'
const VIEWS: {
  id: string
  path: string
}[] = [{ id: 'x', path: '/x' }]
for (const view of VIEWS) { await page.goto(view.path); use(view.id) }
TS
cat >"$T/uni/web/e2e/z-dirty.spec.ts" <<'TS'
const VIEWS: {
  id: string
  path: string
}[] = [{ id: 'y', path: '/y', despues: 1 }]
for (const view of VIEWS) { await page.goto(view.path); use(view.id) }
TS
output="$( cd "$T/uni" && python3 "$GATE" 2>&1 )"; rc=$?
if [ "$rc" != 1 ]; then
	fail_case "with TWO VIEWS tables and a defect in the second, the check returns rc=$rc instead of 1"
elif ! command grep -q 'z-dirty' <<<"$output"; then
	fail_case "the check does not name the finding’s filename: $output"
elif ! command grep -q 'a-clean' <<<"$output"; then
	fail_case "the check does not report inspecting the clean file TOO: its coverage is unknown"
else
	pass_case "the scope is derived: both VIEWS tables are inspected and the second file’s defect is caught"
fi

# And the other direction: with no table at all it does not say «clean», it says it could not look.
mkdir -p "$T/empty-universe/web/e2e"
output="$( cd "$T/empty-universe" && python3 "$GATE" 2>&1 )"; rc=$?
if [ "$rc" != 2 ]; then
	fail_case "without any VIEWS tables the check returns rc=$rc: an empty scope is not a clean tree"
else
	pass_case "an empty scope returns rc 2 (could not check)"
fi

# ── 4-quinquies · AN INVOCATION INSIDE A TEMPLATE IS SEEN ─────────────────────────────────────
# ⛔ `sin_prosa` blanked the WHOLE template, `${...}` included, which is CODE. The damage was a
#    false negative of this gate's FLAGSHIP case: an invocation typo written inside a
#    template came out **rc 0 «no findings»**. And it left a trace: the hand-written exemption `{"id","path"}`
#    existed to silence the twin false positive of two keys invoked that way.
{
	cat <<'TS'
const VIEWS: {
  id: string
  path: string
}[] = [
  { id: 'x', path: '/x' },
]
TS
	printf 'for (const view of VIEWS) {\n  await page.goto(view.path)\n'
# The bad invocation goes INSIDE a template, which is precisely where the gate was blind.
	printf '  await page.screenshot({ path: `report/%s-${view.despuess}.png` })\n' 'x'
	printf '  use(view.id)\n}\n'
} >"$T/typo-in-template.ts"
r="$(rc_of "$T/typo-in-template.ts")"
if [ "$r" = "1" ] && matches 'property-access typo' && matches 'despuess'; then
	pass_case "a property-access typo INSIDE a template returns 1 and names it"
elif [ "$r" = "0" ]; then
	fail_case "the template typo returns rc 0: the probe again ignores code inside \${}"
else
	fail_case "the template typo returns rc $r without naming it: $(cat "$T/output" 2>/dev/null | head -3)"
fi

# ── 4-sexies · MUTANT: the template is blanked out whole again ────────────────────────────────
# It is required to DIE BY ITS NAME: it is not enough that the rc changes, it has to stop saying the typo.
# ⛔ ITS OWN NAME, AND NOT FOR STYLE. This file was called `$T/mP.py`, THE SAME as the mutant of
#    «the first key» further up. Measured consequence: if the constructor of THIS one fails, the
#    `require_built` guard finds the artifact left by the OTHER case —it exists and differs from the
#    subject—, passes it, and the case judges A MUTANT THAT IS NOT ITS OWN. That is: the construction
#    guard is satisfied by a stale artifact of another test, which is worse than not having it.
mTemplate="$T/mTemplate.py"
python3 - "$GATE" "$mTemplate" <<'PY2'
import sys
src = open(sys.argv[1]).read()
old = "    return _sin_cadenas(src)"
# The mutant blanks the WHOLE template over the SOURCE and then lets the scanner run: that is
# exactly the original blind spot. Doing it the other way round blinds nothing — when the scanner finishes there
# are no backticks left to match, and the first attempt at this mutant survived for that reason.
new = ('    import re as _re\n'
       '    _bl = lambda m: "".join(c if c == "\\n" else " " for c in m.group(0))\n'
       '    return _sin_cadenas(_re.sub(r"`(?:\\\\.|[^`\\\\])*`", _bl, src, flags=_re.S))  # MUTANT')
mut = src.replace(old, new, 1)
assert mut != src, "the template mutant was not applied"
open(sys.argv[2], "w").write(mut)
PY2
if require_built "$mTemplate" "mutant ignoring template code"; then
	r="$(rc_of_with "$mTemplate" "$T/typo-in-template.ts")"
	# ⛔ THE JUDGMENT GOES INSIDE THE SUCCESS BRANCH, and a reader caught this on the version that introduced the
	#    guard. Before, the failure branch did `r=99` and the judgment block ran ANYWAY — against the
	#    `$OUTPUT` of the PREVIOUS run, which is still on disk. That is: the guard cut properly and
	#    also produced a SECOND false diagnostic, over the output of another case.
	#
	#    It is literally the accident that I named when writing it («that `$OUTPUT` keeps the previous
	#    run»), biting through the path that the guard itself opens when it fails. A new control
	#    brings its own failure branch, and that branch also has to be written.
	if ! valid_death; then
		fail_case "COULD NOT CHECK: the mutant ignoring template code CRASHED (Traceback): a crash proves nothing"
	elif ! matches 'property-access typo'; then
		pass_case "the mutant blanking the entire template FAILS in case 4-quinquies for the intended defect"
	else
		fail_case "the mutant ignoring template code still reports the typo (rc $r): inspect the mutant"
	fi
fi

# ── 5-bis · A USE OF VIEWS THAT THE GATE CANNOT READ IS NOT «CLEAN» ───────────────────────────
# ⛔ There was already a guard for «no binding», and it covered the easy case: a whole spec written in
#    another way. It did NOT cover the MIXED one, which is the real-life one: a modeled `for … of VIEWS`
#    coexisting with a `VIEWS.reduce((acc, v) => …)` that is not. The guard passed —there are
#    bindings— and the invocations of the second were invisible: `v.despuess` came out **rc 0**.
{
	cat <<'TS'
const VIEWS: {
  id: string
  path: string
}[] = [
  { id: 'x', path: '/x' },
]
for (const view of VIEWS) { use(view.id, view.path) }
VIEWS.reduce((acc, v) => { use(v.despuess); return acc }, 0)
TS
} >"$T/mixed-form.ts"
r="$(rc_of "$T/mixed-form.ts")"
if [ "$r" = "2" ] && matches 'COULD NOT CHECK' && matches 'unsupported form'; then
	pass_case "an unsupported VIEWS usage returns rc 2 and names its line"
elif [ "$r" = "0" ]; then
	fail_case "the unsupported form returns rc 0: the check reports unreadable input as clean"
else
	fail_case "the unsupported form returns rc $r without explaining that it could not be checked"
fi

# ── 5-ter · MUTANT: the detection of unmodeled uses is removed ────────────────────────────────
mN="$T/mN.py"
python3 - "$GATE" "$mN" <<'PY2'
import sys
src = open(sys.argv[1]).read()
old = "    sueltos = usos_no_modelados(limpio_todo)"
new = "    sueltos = []  # MUTANT: the list of forms goes back to being a promise"
mut = src.replace(old, new, 1)
assert mut != src, "the unsupported-usage mutant was not applied"
open(sys.argv[2], "w").write(mut)
PY2
r="$(rc_of_with "$mN" "$T/mixed-form.ts")"
if [ "$r" = "0" ]; then
	pass_case "the mutant trusting the list of forms FAILS in case 5-bis: returns rc 0 with the typo present"
else
	fail_case "the mutant ignoring unsupported usage returns rc $r; a false pass was expected"
fi

# ── 6-bis · THE DIAGNOSTIC NAMES WHO INVOKES, NOT THE FIRST BY ORDER ──────────────────────────
# ⛔ It said `{sorted(nombres)[0]}.{k}`. With two bindings, the typo of one was announced with the name
#    of the other — and the loop it pointed to was CLEAN, so the red looked like a false positive.
{
	cat <<'TS'
const VIEWS: {
  id: string
  path: string
}[] = [
  { id: 'x', path: '/x' },
]
for (const alfa of VIEWS) { use(alfa.id, alfa.path) }
VIEWS.map((zeta) => use(zeta.despuess))
TS
} >"$T/two-bindings.ts"
r="$(rc_of "$T/two-bindings.ts")"
if [ "$r" = "1" ] && matches 'zeta\.despuess' && ! matches 'alfa\.despuess'; then
	pass_case "with two bindings the diagnostic names the actual accessor (zeta) instead of the first alphabetic name"
elif matches 'alfa\.despuess'; then
	fail_case "the diagnostic names \`alfa.despuess\`: directs the reader to the clean loop"
else
	fail_case "the two-binding case returns rc $r without naming the property access"
fi

printf '\ntest-check-capture-view-keys: %d passed, %d failed\n' "$ok" "$fail"
[ "$fail" -eq 0 ] || exit 1
exit 0
