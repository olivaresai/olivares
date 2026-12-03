#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Checks that the `VIEWS` entries in `web/e2e/docs-captures.spec.ts` only use keys that their
# own type declares. rc: 0 up to date · 1 an undeclared key exists · 2 could not look.
#
# ⛔ WHY IT EXISTS, AND IT IS NOT STYLE. Measured on 2026-08-30 on `main`: the harness invokes
#    `view.despues` (`docs-captures.spec.ts:908`) and TWO entries use it, but **`despues` is not
#    in the type of `VIEWS`** — only `prepara`. In TypeScript that would be a compile error… if
#    any `tsconfig` looked at the file, and **none does**: `tsconfig.app.json` includes only
#    `src`, `tsconfig.node.json` only `vite.config.ts`, and nothing mentions `e2e`. Verified today, with
#    the line in front of me. So the disagreement between the type and the usage lives there unseen.
#
# ⛔ AND THE HARM IS NOT THE OUTDATED TYPE: IT IS THE SILENT TYPO. The harness does
#    `if (view.despues) await view.despues(page)`. An entry that writes `despuess`, or that uses
#    `prepara` thinking it is the same thing, **does not fail**: the condition comes out false, nothing is clicked and
#    the capture is saved anyway — with the DEFAULT tab — while its `id` promises the
#    internal state. It is the worst form of green in this repository: the photo exists, the file
#    has weight, the gate passes, and it shows the wrong screen. It already happened once in another guise, which is why
#    the spec itself says of itself *«a capture saved with the skeleton still showing would pass
#    any “the file exists” check, and it already happened once»* (`:591-593`).
#
# ⇒ This gate compares the USED keys against the DECLARED ones, which is the check `tsc`
#   would do if it looked at the file. It does not replace putting it in a `tsconfig` —that would be better and belongs to
#   whoever governs the web configuration—; it cuts off the concrete case in the meantime.
import re
import sys

RC_CLEAN, RC_FINDING, RC_UNAVAILABLE = 0, 1, 2

RUTA = "web/e2e/docs-captures.spec.ts"


def _blank_match(m):
    """Replaces with spaces of the SAME length, so as not to move a single index."""
    return " " * (m.end() - m.start())


def sin_prosa(src):
    """Strips comments and strings. This is NOT hygiene: it is the difference between measuring and counting prose.

    ⛔ CALIBRATED AGAINST THE REAL FILE, and without this the probe lies in both directions. Measured
       on `docs-captures.spec.ts`: `\bview\.` matches **five** times against `adoption-view.tsx`, which
       is a FILE NAME quoted in prose, and there appear `vista.id` / `vista.heading` /
       `vista.path` that live **only inside comments in Spanish**. A gate that counted that would
       invent keys and be switched off at the first chance.

    ⛔⛔ AND THE PREVIOUS VERSION BLANKED THE WHOLE TEMPLATE, `${...}` INCLUDED — which is CODE, not
       prose. The harm was a false negative of this gate's FLAGSHIP case: an invocation written
       inside a template (`page.goto(`/x/$-{view.despuess}`)`, without the hyphen) is a typo that
       nothing ever satisfies, and it came out **rc 0**. Checked by hand BEFORE touching anything: the token
       did not survive the cleanup.

       And it left a trace in the gate itself: the `- {"id", "path"}` list further down was written by
       hand to silence the «dead hook» false positive of two keys that ARE invoked… inside
       templates. A hand-made exemption covering the probe's hole instead of fixing it.
    """
    return _sin_cadenas(src)


def _string_end(src, i):
    """Index past the close of the string that opens at `i`. No close: end of line."""
    quote, j, n = src[i], i + 1, len(src)
    while j < n:
        if src[j] == "\\":
            j += 2
            continue
        if src[j] == quote:
            return j + 1
        if src[j] == "\n":
            return j
        j += 1
    return n


def _interp_end(src, i):
    """Index past the `}` that closes the interpolation whose brace opens at `i`."""
    depth, j, n = 0, i, len(src)
    while j < n:
        c = src[j]
        if c in "'\"":
            j = _string_end(src, j)
            continue
        if c == "`":
            j = _template_end(src, j)
            continue
        if c == "{":
            depth += 1
        elif c == "}":
            depth -= 1
            if depth == 0:
                return j + 1
        j += 1
    return n


def _template_end(src, i):
    """Index past the close of the template that opens at `i`."""
    j, n = i + 1, len(src)
    while j < n:
        if src[j] == "\\":
            j += 2
            continue
        if src[j] == "`":
            return j + 1
        if src[j : j + 2] == "${":
            j = _interp_end(src, j + 1)
            continue
        j += 1
    return n


def _sin_cadenas(src):
    """Blanks comments and strings KEEPING the code of the interpolations.

    Returns a string of the SAME length (spaces, and it respects line breaks), which is what lets
    the position-based slicing further down stay valid.
    """
    fuera = list(src)

    def blanquea(a, b):
        for k in range(a, b):
            if fuera[k] != "\n":
                fuera[k] = " "

    i, n = 0, len(src)
    while i < n:
        c = src[i]
        if src[i : i + 2] == "/*":
            j = src.find("*/", i + 2)
            j = n if j < 0 else j + 2
            blanquea(i, j)
            i = j
        elif src[i : i + 2] == "//":
            j = src.find("\n", i)
            j = n if j < 0 else j
            blanquea(i, j)
            i = j
        elif c in "'\"":
            j = _string_end(src, i)
            blanquea(i, j)
            i = j
        elif c == "`":
            j = i + 1
            blanquea(i, i + 1)
            while j < n:
                if src[j] == "\\":
                    blanquea(j, min(j + 2, n))
                    j += 2
                elif src[j] == "`":
                    blanquea(j, j + 1)
                    j += 1
                    break
                elif src[j : j + 2] == "${":
                    end = _interp_end(src, j + 1)
                    blanquea(j, j + 2)
                    fuera[j + 2 : end - 1] = list(_sin_cadenas(src[j + 2 : end - 1]))
                    blanquea(end - 1, end)
                    j = end
                else:
                    blanquea(j, j + 1)
                    j += 1
            i = j
        else:
            i += 1
    return "".join(fuera)


BINDING_FORMS = (
    # ⛔ THIS LIST IS HAND-MADE AND CANNOT STOP BEING SO: these are JavaScript syntactic forms, and there
    #    is no way to derive them without a parser. What CAN be done is not to trust it —see
    #    `usos_no_modelados`—, which is the difference between an incomplete list and a list that lies.
    r"for\s*\(\s*(?:const|let|var)\s+(\w+)\s+of\s+VIEWS\b",
    r"VIEWS\s*\.\s*(?:map|forEach|filter|find|flatMap)\s*\(\s*\(?\s*(\w+)",
    r"(\w+)\s*:\s*\(typeof\s+VIEWS\)\[number\]",
)


def usos_no_modelados(limpio):
    """Places where the code TOUCHES `VIEWS` in a way this gate does not know how to read.

    ⛔ WITHOUT THIS, THE LIST OF FORMS LIES SILENTLY. There was already a guard for «no binding»
       (rc 2), and that covers the easy case: a whole spec written another way. **It does not cover the
       mixed case, which is the one that happens in real life**: a `for … of VIEWS` that the list DOES
       model living alongside a `VIEWS.reduce((acc, v) => …)` that it does not. Then the guard passes
       —there are bindings— and the invocations of the second are invisible. Measured with a test
       file: `v.despuess`, an invocation typo, came out **rc 0 «no findings»**.

       So the list stays hand-made and stops being a promise: every mention of `VIEWS` that falls
       neither in the declaration nor in a modeled form is NAMED, and the gate says it could not
       look instead of saying it is clean.
    """
    covered = []
    for pat in BINDING_FORMS + (r"const\s+VIEWS\b", r"typeof\s+VIEWS\b"):
        covered += [m.span() for m in re.finditer(pat, limpio)]
    sueltos = []
    for m in re.finditer(r"\bVIEWS\b", limpio):
        if not any(a <= m.start() < b for a, b in covered):
            sueltos.append(limpio.count("\n", 0, m.start()) + 1)
    return sueltos


def ligaduras(limpio):
    """Variable names that REPRESENT an entry of VIEWS, DERIVED from the code.

    ⛔ THEY ARE NOT FIXED BY HAND. Today the only one is `view` (`for (const view of VIEWS)`), but writing
       «view» in the gate would be a one-element list that expires as soon as someone renames or
       adds a `.map`. The forms through which a name BECOMES BOUND to an entry are searched for.
    """
    n = set()
    for pat in BINDING_FORMS:
        n |= set(re.findall(pat, limpio))
    return n


def razon_de_existir():
    """Checks —does not recite— whether any `tsconfig` looks at `e2e/`, which is this gate's premise.

    ⛔ THIS SENTENCE WAS PRINTED AS A VERDICT WITHOUT BEING CHECKED: «NO tsconfig includes `e2e/`». It was
       verified ONCE by hand, and since then it was asserted on every red. The day someone puts
       `e2e/` in a tsconfig —which would be DESIRABLE, and the header of this file says so— the gate
       would keep saying nobody does, and its own reason for existing would become false while
       it keeps printing it. A guarantee written where there is no control.

       It is measured by SUBSTRING and not by parsing: a `tsconfig` is JSONC —block comments, trailing
       commas— and three attempts to parse it here failed. For the question being asked, «does any
       NAME e2e?», the substring is enough and errs on the safe side: if it appears in a
       comment, it stops asserting instead of asserting too much.
    """
    import glob
    source_files = sorted(glob.glob("web/tsconfig*.json"))
    if not source_files:
        return ("could not check whether any `tsconfig` includes `e2e/`: none were found "
                "(has the path changed?), so this check cannot confirm its premise")
    naming = []
    for f in source_files:
        try:
            if "e2e" in open(f, encoding="utf-8").read():
                naming.append(f)
        except OSError as e:
            return f"could not read {f} ({type(e).__name__}): this check cannot confirm its premise"
    if naming:
        return ("⚠ A tsconfig NAMES `e2e`: " + ", ".join(naming) + " — if it actually "
                "compiles it, `tsc` already catches this and this check may be redundant. Verify it.")
    return (f"`tsc` cannot catch this: none of the {len(source_files)} tsconfig files in `web/` names "
            "`e2e` (checked now)")


def universo():
    """The source_files of `web/e2e/` that DECLARE a `VIEWS` table, enumerated, not hand-listed.

    ⛔ THIS GATE PINNED ITS UNIVERSE TO A SINGLE FILE (`RUTA`) and came out green. Measured: `web/e2e/`
       has TWO `VIEWS` tables —`docs-captures.spec.ts` and `management-views.spec.ts`— and nobody
       looked at the second. A gate with a hand-written universe does not give a noisy false green:
       it gives a silent one, because what it does not enumerate does not exist for it.
    """
    import glob
    return sorted(f for f in glob.glob("web/e2e/*.spec.ts")
                  if "const VIEWS" in open(f, encoding="utf-8", errors="replace").read())


def check_file(ruta):
    try:
        src = open(ruta, encoding="utf-8").read()
    except OSError as e:
        print(f"check-capture-view-keys: COULD NOT CHECK: {e}", file=sys.stderr)
        return RC_UNAVAILABLE

    # ── the TYPE ──────────────────────────────────────────────────────────────────────────────
    # ⛔ THE TYPE IS READ WITHOUT PROSE, LIKE EVERYTHING ELSE. This gate already blanked comments and
    #    strings for the array body and for the invocation sweep, and the TYPE SIDE was
    #    the only one that ran on the raw source. Consequence measured on the REAL spec: if
    #    `despues` is removed from the declaration and left MENTIONED inside a `/* */`, the gate
    #    counts it in `declared in the type` and comes out **rc 0 «no findings»** — that is, a comment
    #    that names the missing key is enough to switch off the finding. And it is not an invented case: it is
    #    word for word the state that this gate's header describes as its motive
    #    (`despues` invoked at `:908` and absent from the type). The gate existed to catch that.
    #
    #    `sin_prosa` substitutes spaces of the SAME length, so the indices do not move and the
    #    depth-based slicing further down —which depends on positions— stays valid.
    src_sin_prosa = sin_prosa(src)
    # The hand-written list is `A_MANO` when the file declares it (Business extensions
    # are added to `VIEWS` after filtering against it); otherwise the table is `VIEWS`.
    nombre = "A_MANO" if re.search(r"const A_MANO:", src) else "VIEWS"
    m = re.search(r"const " + nombre + r":\s*\{(.*?)\}\[\]\s*=", src_sin_prosa, re.S)
    if not m:
        print(f"check-capture-view-keys: COULD NOT CHECK: cannot find the declaration "
              f"`const {nombre}: {{ … }}[] =`; if the spec format changed, this check cannot read it "
              "and cannot report it as clean", file=sys.stderr)
        return RC_UNAVAILABLE
    declaradas = set(re.findall(r"^\s*(\w+)\??\s*:", m.group(1), re.M))
    if not declaradas:
        print("check-capture-view-keys: COULD NOT CHECK: the VIEWS type declares no "
              "keys — this indicates a failed read, not a type without keys", file=sys.stderr)
        return RC_UNAVAILABLE

    # ── the USAGE ─────────────────────────────────────────────────────────────────────────────
    # The array literal is cut by counting braces from `= [` to its close, so as not to
    # drag in the rest of the file (which has objects all over the place and would give phantom keys).
    start_idx = src.index("const " + nombre + ":")
    bracket = src.index("[", src.index("= [", start_idx))
    depth, end = 0, None
    for i in range(bracket, len(src)):
        if src[i] == "[":
            depth += 1
        elif src[i] == "]":
            depth -= 1
            if depth == 0:
                end = i
                break
    if end is None:
        print("check-capture-view-keys: COULD NOT CHECK: the VIEWS literal is not closed",
              file=sys.stderr)
        return RC_UNAVAILABLE
    cuerpo = src[bracket:end]

    # ⛔ COMMENTS AND STRINGS ARE REMOVED BEFORE LOOKING FOR KEYS. Without this, the prose of the
    #    comments —which in this spec is very long and quotes `id:`, `path:` and field names—
    #    would enter as if it were code. It is the defect this repository has already measured: «a token
    #    regex counts the prose of the file it measures». They are replaced by spaces of the SAME
    #    length so as not to move a single index: the depth below depends on the positions.
    def blanquea(m):
        return " " * (m.end() - m.start())

    limpio = re.sub(r"/\*.*?\*/", blanquea, cuerpo, flags=re.S)
    limpio = re.sub(r"//[^\n]*", blanquea, limpio)
    limpio = re.sub(r"'(?:\\.|[^'\\\n])*'|\"(?:\\.|[^\"\\\n])*\"|`(?:\\.|[^`\\])*`",
                    blanquea, limpio, flags=re.S)

    # ⛔ AN ENTRY'S KEY IS RECOGNIZED BY DEPTH, NOT BY A LIST OF EXCEPTIONS.
    #    The first version carried an allowlist of nested names (`timeout`, `name`, `state`…)
    #    and gave SEVEN false positives: `body`, `status`, `json`… are keys of an object of
    #    `page.route(...).fulfill(...)` INSIDE a closure, not keys of `VIEWS`. A list of
    #    exceptions is «the form of gate we have found broken most often» (canon §0-COVERAGE):
    #    it expires with the first new name and produces noise that makes the gate get ignored. Depth
    #    does not expire: an entry key lives ONE brace level inside the array.
    usadas, brace_depth, bracket_depth = set(), 0, 0
    # ⛔ THIS ALTERNATION DID NOT SEE THE FIRST KEY OF AN INLINE ENTRY, and it was a FALSE
    #    NEGATIVE in the place that hurts most. `re.finditer` does NOT overlap: in `{ id: 'x'` the branch
    #    `[{}\[\]]` matched and CONSUMED the brace, so on reaching ` id:` the scanner no longer had
    #    in front of it either `^` (it is not the start of a line) or `{` or `,`, and the key did not enter `usadas`.
    #
    #    Measured on the REAL spec: changing `{ id: 'inventory'` to `{ idd: …` the gate printed
    #    «no findings: type, entries and invocations agree» and exited 0 — with an entry that
    #    had lost precisely the key with which the harness NAMES the test and the capture file
    #    (`docs-captures.spec.ts`: `test(\`capture ${view.id} …\`)`). The SAME typo one key further
    #    along did exit 1: it was the POSITION, not the typo. And the bench case that is supposed to give the gate
    #    its meaning put its typo in third position, so it was measuring something else.
    #
    #    The cure is a LOOKBEHIND: `(?<=[\{,])` inspects the previous character WITHOUT consuming it,
    #    so the brace branch keeps counting depth and the key behind it is seen all the same.
    #    The `^` branch is kept for the multiline form.
    for m2 in re.finditer(r"[{}\[\]]|(?<=[\{,])\s*(\w+)\s*:|^\s*(\w+)\s*:", limpio, re.M):
        tok = m2.group(0).strip()
        clave = m2.group(1) or m2.group(2)
        if clave is None:
            if tok == "{":
                brace_depth += 1
            elif tok == "}":
                brace_depth -= 1
            elif tok == "[":
                bracket_depth += 1
            elif tok == "]":
                bracket_depth -= 1
            continue
        # inside the array (bracket 1) and in the entry's object (brace 1): that is a key.
        if bracket_depth == 1 and brace_depth == 1:
            usadas.add(clave)

    if not usadas:
        print("check-capture-view-keys: COULD NOT CHECK: no entry keys were recognized; "
              "the spec format changed and this check cannot read it", file=sys.stderr)
        return RC_UNAVAILABLE
    hallazgos = sorted(k for k in usadas if k not in declaradas)

    # ── the INVOCATIONS, which is the side where the failure is silent ───────────────────────
    #
    # ⛔ THIS BLOCK WAS MISSING AND WAS EXACTLY THE ONE THE GATE PROMISED (the reviewer). The previous version
    #    crossed the TYPE with the ENTRY KEYS and exited rc 0 on the only typo that really
    #    does harm: the INVOCATION one. Reproduced with a synthetic fixture — correct entry,
    #    harness reading `view.despuess` — and it gave **rc 0 saying «none»**. I built a control that
    #    measured what is next door and billed it to me as if it covered what is in the middle.
    limpio_todo = sin_prosa(src)
    nombres = ligaduras(limpio_todo)
    if not nombres:
        print("check-capture-view-keys: COULD NOT CHECK: no variable bound to a "
              "VIEWS entry was found (no `for … of VIEWS`, `.map`, or typed parameter). The "
              "spec format changed; this check cannot validate the property accesses",
              file=sys.stderr)
        return RC_UNAVAILABLE
    sueltos = usos_no_modelados(limpio_todo)
    if sueltos:
        print(f"check-capture-view-keys: COULD NOT CHECK: {ruta} uses `VIEWS` on line(s) "
              f"{sueltos} in an unsupported form (not the declaration, `for … of`, "
              "`.map`/`.forEach`/`.filter`/`.find`/`.flatMap`, or a typed parameter). Property accesses "
              "in those forms are not inspected, so this check cannot report a clean result",
              file=sys.stderr)
        return RC_UNAVAILABLE

    # ⛔ WHO INVOKES EACH KEY, NOT «THE FIRST IN ALPHABETICAL ORDER». The diagnostic said
    #    `{sorted(nombres)[0]}.{k}` — with two bindings (`for (const alfa of VIEWS)` and
    #    `VIEWS.map((zeta) => …)`) the typo of `zeta` was announced as `alfa.despuess`. Measured: the
    #    gate sent the reader to the wrong loop, and the wrong loop is CLEAN, so the
    #    red looked like a false positive. A diagnostic that points wrongly gets filed as noise.
    invocadas = set()
    quien = {}
    for n in sorted(nombres):
        for k in re.findall(rf"\b{re.escape(n)}\.(\w+)", limpio_todo):
            invocadas.add(k)
            quien.setdefault(k, []).append(n)

    def como(k):
        """The literal invocation, with ALL its bindings if there are several."""
        return " / ".join(f"{n}.{k}" for n in dict.fromkeys(quien.get(k, sorted(nombres)[:1])))

    file_name = ruta.rsplit("/", 1)[-1]
    # ⛔ ONE FINDING PER KEY, WITH ITS MOST SPECIFIC REASON. The first version listed `despuess`
    #    TWICE —«not declared» and «no entry provides it»— because both are true at once.
    #    A gate that repeats reads as noise and gets switched off; the order below goes from most informative to
    #    least, and the first one that matches is kept.
    hallazgos = {}

    def anota(k, porque):
        hallazgos.setdefault(k, porque)

    for k in sorted(invocadas - usadas - declaradas):
        anota(k, f"the harness accesses it ({como(k)}), but the type does not declare it and no "
                 "entry provides it: this is a property-access typo that no entry can satisfy")
    for k in sorted(invocadas - declaradas):
        anota(k, f"the harness accesses it ({como(k)}), but the type does not declare it")
    for k in sorted(usadas - declaradas):
        anota(k, "an entry uses it, but the type does not declare it")
    # Declared, set by some entry, and never read by the harness: dead hook.
    # ⛔ THERE WAS A HAND-MADE EXEMPTION HERE: `- {"id", "path"}`, with the comment «the harness consumes them
    #    by another route». The route was a TEMPLATE (`mgmt-${view.id}-${theme}.png`), and it did not see them
    #    because `sin_prosa` blanked the whole templates. That is: the exemption did not describe an
    #    exception of the domain, it COVERED A HOLE IN THE PROBE — and incidentally hid the twin
    #    false negative, which was this gate's flagship case. With the probe fixed, the exemption is superfluous and is
    #    withdrawn: a list of exempt items is where defects that nobody looks at again go to die.
    for k in sorted((usadas & declaradas) - invocadas):
        anota(k, "entries provide it, but the harness never accesses it: unused hook")

    print(f"check-capture-view-keys: {ruta}")
    print(f"  declared in type     : {sorted(declaradas)}")
    print(f"  used in entries      : {sorted(usadas)}")
    print(f"  accessed by harness : {sorted(invocadas)}  (bound variables: {sorted(nombres)})")
    if not hallazgos:
        print("  no findings: type, entries, and property accesses agree")
        return RC_CLEAN
    for k, porque in sorted(hallazgos.items()):
        # ⛔ KEY **AND** FILE ON EVERY LINE. Without the file, whoever reads the red in a hook with
        #    one hundred and sixty legs does not know where to look; the bench protects this form with a mutant.
        print(f"  ⛔ `{k}` in {file_name}: {porque}")
    print(f"  ⇒ {razon_de_existir()}", file=sys.stderr)
    return RC_FINDING


def main(argv):
    if len(argv) > 1:
        return check_file(argv[1])
    paths = universo()
    if not paths:
        print("check-capture-view-keys: COULD NOT CHECK: no `VIEWS` tables found in "
              "`web/e2e/*.spec.ts`. They may have moved, or this check may be running from another "
              "directory; it cannot report a clean result", file=sys.stderr)
        return RC_UNAVAILABLE
    print(f"check-capture-view-keys: {len(paths)} VIEWS table(s): {', '.join(paths)}")
    # ⛔ ALL ARE CHECKED AND THE WORST WINS: stopping at the first red would leave the rest unmeasured, which
    #    is the curtain this project has already eaten (an early red hides what is behind it).
    peor = RC_CLEAN
    for r in paths:
        rc = check_file(r)
        peor = max(peor, rc) if rc != RC_UNAVAILABLE and peor != RC_UNAVAILABLE else RC_UNAVAILABLE
    return peor


if __name__ == "__main__":
    sys.exit(main(sys.argv))
