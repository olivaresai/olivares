# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Prints, for each JOB of a workflow, its cap and the cap of its steps.

Output: one TSV line per job with a declared cap

    JOB<TAB>file<TAB>job<TAB>cap<TAB>steps_sum<TAB>steps<TAB>guarded_steps

If it cannot look, it prints ONE line `NOPUEDO<TAB>reason` and nothing else. It never
guesses: an empty verdict and an incomplete one are written differently, because whoever
consumes it chooses between 1 (finding) and 2 (could not check).

⛔ WHY THERE IS A PATH WITHOUT PyYAML, AND IT IS NOT FOR CONVENIENCE (2026-08-23).
The lesson was already written in `taskfile-shape.py:14-27` on 2026-08-20 and this
gate, created on 08-22, did not apply it. Measured on 2026-08-23 in a development
container WITHOUT PyYAML, on a pure `origin/main` with no local change:

    check-ci-timeout-arithmetic: 2 COULD NOT CHECK — no PyYAML
    task lint:ci-timeout-arithmetic -> 201

The pre-push hook of that day ran that task in its fast lane, which ran for every
branch, so on a box without PyYAML the hook refused every push of every branch,
and there was no `pip` on that box, so it was not a dependency the hook could
resolve. That hook was rewritten on 2026-10-05 (8dfa44cb0) and no longer runs the
task. The gate now runs on every development pull request, in the `ci-timeouts`
job of the development pull-request workflow, which installs PyYAML first.

And the defect was not seen because **the gate is not reproducible between boxes**: the
same commit gives `CLEAN` where PyYAML is present and `2` where it is not. On 2026-08-23 the
integrator published `check-ci-timeout-arithmetic: CLEAN` while this box gave
`rc=2` on the same tree.

LIMITS OF THE FALLBACK PATH, declared because here they cannot be compared against anything:
  * It is a CONSERVATIVE READING, not a YAML parser. The 18 workflows of this
    repository have no tabs, no anchors, no aliases, no merge keys, no flow-style `jobs:`,
    and their 22 job caps are at indentation 4 and their 27 step guards
    at indentation 8 (measured on 2026-08-23). If it finds ANYTHING it does not
    know how to read with certainty, **it does not guess: it prints NOPUEDO** and the gate goes back to
    refusing, which is today's state and never a false green.
    (2026-10-19, #2635: merge-gate-check.yml grew a second list style, the
    compact one with step guards at indentation 6; the reader now accepts both
    and still refuses every other column.)
  * On THIS box it cannot be compared against PyYAML, because PyYAML is precisely
    what is missing. That is why `OLIVARES_CI_TIMEOUTS_NO_YAML=1` exists: the battery runs
    each case through BOTH paths and demands the same verdict, so on any box
    that DOES have the library the fallback path is checked against the usual
    one on every push. Declaring the limit was not enough: a path that is only
    exercised where there is nothing to compare it with is a path that ages blind.
"""
import glob
import os
import re
import sys

DIRECTORY = sys.argv[1]


def cannot_check(reason):
    print("NOPUEDO\t%s" % str(reason).replace("\n", " ")[:160])
    raise SystemExit(0)


def visible_value(value, limit=80):
    """The value shown in a refusal, bounded before any `repr`.

    `cannot_check` truncates the message, but the formatting runs first: a multi-megabyte string
    or bytes value was rendered in full only to be cut. Cut first, then quote, so the refusal
    stays a bounded amount of work whatever the value holds (the regression review).
    """
    if isinstance(value, (str, bytes)) and len(value) > limit:
        return "%r... (%d chars)" % (value[:limit], len(value))
    return repr(value)


def source_files():
    fs = sorted(glob.glob(os.path.join(DIRECTORY, "*.yml")))
    fs += sorted(glob.glob(os.path.join(DIRECTORY, "*.yaml")))
    return fs


def por_yaml(fs):
    """The usual path. Returns the rows, or None if PyYAML is not there.

    `OLIVARES_CI_TIMEOUTS_NO_YAML=1` skips it on purpose. It is not a convenience
    flag: it is what lets the battery run EVERY case through the two
    paths and demand the SAME verdict. Without it, on a box with PyYAML the
    fallback path is never exercised and it ages without anybody seeing it — which is how
    two copies of the same control end up silently disagreeing.
    """
    if os.environ.get("OLIVARES_CI_TIMEOUTS_NO_YAML") == "1":
        return None
    try:
        import yaml
    except Exception:
        return None
    rows = []
    for f in fs:
        try:
            with open(f, encoding="utf-8") as fh:
                d = yaml.safe_load(fh)
        except Exception as exc:
            cannot_check("%s could not be parsed: %s" % (os.path.basename(f), exc))
        # A document that is not a mapping (a sequence, or a bare scalar) cannot hold jobs. It
        # was skipped silently while the plain reader refuses the same file; skipping it let a
        # readable sibling workflow turn the missing rows into CLEAN (the regression review).
        if not isinstance(d, dict):
            cannot_check("%s: document is not a mapping" % os.path.basename(f))
        # `jobs:` may parse as a string or a sequence (`jobs: |`, `jobs: [a]`). Walking it raised
        # AttributeError, the helper exited 1, and the gate reported a crash instead of the
        # documented NOPUEDO (the regression review).
        jobs_map = d.get("jobs")
        if jobs_map is not None and not isinstance(jobs_map, dict):
            cannot_check("%s: jobs is not a mapping" % os.path.basename(f))
        for name, job in (jobs_map or {}).items():
            # A scalar job holds no cap and no steps; skipping it hid a shape the plain reader
            # refuses, so the two paths disagreed on the same file (the regression review).
            if not isinstance(job, dict):
                cannot_check("%s: job %s is not a mapping"
                             % (os.path.basename(f), visible_value(name)))
            # Presence, not truthiness: a declared null cap (`.get()` returned None) used to
            # drop the whole job from the rows (the regression review).
            if "timeout-minutes" not in job:
                continue
            cap = job["timeout-minutes"]
            # `int(cap)` raised on a string and truncated a float or a bool; GitHub accepts
            # only an integer, so any other type is a value the reader cannot attribute. A
            # traceback is not the documented NOPUEDO (the regression review).
            if type(cap) is not int:
                cannot_check("%s: timeout-minutes is not an integer (%s)"
                             % (os.path.basename(f), visible_value(cap)))
            # GitHub reads a positive number of minutes. Zero or a negative cap was printed as a
            # row the plain reader refuses (the regression review).
            if cap < 1:
                cannot_check("%s: timeout-minutes is not a positive integer (%s)"
                             % (os.path.basename(f), visible_value(cap)))
            steps_val = job.get("steps")
            # `for s in 5` raised TypeError; a string was walked per character and a mapping per
            # key, so the job printed with zero steps and hid its guards.
            if steps_val is not None and not isinstance(steps_val, list):
                cannot_check("%s: steps is not a list (%s)"
                             % (os.path.basename(f), visible_value(steps_val)))
            steps = steps_val or []
            # A scalar step carries no guard, but it is still an item of the list: filtering it
            # out printed a different step count than the plain reader (the regression review).
            guarded = [s for s in steps
                         if isinstance(s, dict) and "timeout-minutes" in s]
            for s in guarded:
                guard = s["timeout-minutes"]
                if type(guard) is not int:
                    cannot_check("%s: a step timeout-minutes is not an integer (%s)"
                                 % (os.path.basename(f), visible_value(guard)))
                if guard < 1:
                    cannot_check("%s: a step timeout-minutes is not a positive integer (%s)"
                                 % (os.path.basename(f), visible_value(guard)))
            total = sum(s["timeout-minutes"] for s in guarded)
            rows.append((os.path.basename(f), name, int(cap), total,
                          len(steps), len(guarded)))
    return rows


# --- Fallback path ----------------------------------------------------------
# The shape it knows how to read, and ONLY that:
#     jobs:                        col 0
#       <job>:                     col 2
#         timeout-minutes: N       col 4
#         steps:                   col 4
#           - <key>: ...           col 6 ("      - ", the dash takes 6-7)
#             timeout-minutes: N   col 8  <- key of the item, aligned after the "- "
# Any `timeout-minutes:` at another column, or a value that is not a literal
# integer, is a shape it does not know how to read -> NOPUEDO.
#
# The step list has a second style, the compact one: the "- " sits at the column of
# `steps:` and the step keys at column 6. merge-gate-check.yml writes its jobs that way (and its
# `check` job in the indented style above). The column of the "- " is read from the first item
# after `steps:` (LIST_STYLES, nothing else is accepted) and the step guard sits two columns to
# its right; a `timeout-minutes` anywhere else is still unattributed -> NOPUEDO.
LIST_STYLES = (4, 6)
# A structural key's colon must be followed by whitespace: `jobs:#c` is a plain scalar (`#` needs
# a space before it), NBSP is not a separator in YAML, and `timeout-minutes:30` is not a key the
# reader can attribute. `\s*` accepted all three and turned an unreadable file into rows
# (the regression review). CRLF needs no pattern support: text mode's universal newlines turn `\r\n`
# into `\n` before any match, so a `\r?` here would be dead.
RE_JOBS = re.compile(r"^jobs:(?: +(#.*)?)?$")
# YAML also reads `"jobs":` and `jobs :` as the jobs key, and the reader knows neither: it ignored
# the key, and a valid sibling file turned the missing rows into CLEAN. PyYAML walks the quoted
# key and refuses a non-mapping value, so refusing the spelling is the safe direction (the regression
# review). Only the top-level jobs key is spelled out here; every other quoted key stays unread
# as before.
RE_JOBS_KEY = re.compile(r"""^(?:["']jobs["'][ \t]*|jobs[ \t]+):""")
RE_TOP = re.compile(r"^\S")
# A column-0 line that is not a mapping key is block structure this reader cannot attribute: a
# sequence or flow document (`- a`, `{jobs: ...}`), a malformed marker (`----`), or junk. PyYAML
# rejects those streams, and ignoring the line let a later `jobs:` block be read from a file it
# rejects (the regression review). `---foo: bar` and `...foo: bar` are mapping keys and stay readable.
RE_TOP_KEY = re.compile(r"^[^\s#][^#]*?:(?:[ \t]|$)")
# At column 0, a sequence entry or an explicit key is block structure even when the line holds a
# colon: `- a: b` is a sequence of mappings and `? x: y` an explicit key. A flow node has no
# plain mapping key either. `---foo: bar` stays readable: a dash is not a sequence marker unless
# whitespace (or the end of the line) follows it.
RE_TOP_STRUCTURE = re.compile(r"^(?:-(?:[ \t]|$)|\?(?:[ \t]|$)|[\[{])")
RE_JOB = re.compile(r"^  ([A-Za-z_][\w.\-]*):(?: +(#.*)?)?$")
RE_TIMEOUT = re.compile(r"^( *)timeout-minutes: +(\S+) *(?:#.*)?$")
RE_STEPS = re.compile(r"^    steps:(?: +(#.*)?)?$")
RE_ITEM = re.compile(r"^( *)-(?: |$)")
# Any column-4 line that is not a list item ends the steps: the job's next key, quoted or not. A
# pattern that only knew unquoted names let `    "strategy":` stay inside the steps, so a cap
# under it was summed as a step guard (30 against 45 where PyYAML reads 30 against 40).
RE_END_STEPS = re.compile(r"^    (?!-(?: |$))\S")
# ⛔ THE NET THAT CLOSES THE CONTRACT, and without it the promise above was FALSE (Codex contrast
# `sol max`, 2026-08-23, two VERIFIED false greens). The scanner recognized the shapes it knew
# and IGNORED the rest, which is not the same as refusing: a step key written on the line of the
# dash —`      - timeout-minutes: 20`, perfectly valid YAML— did not match RE_TIMEOUT, the
# sum came out 0, and the gate certified CLEAN on a job with a cap of 10 and a step of 20. Instead of
# enumerating every hostile shape, the burden is inverted: ALL the mentions of the subject are counted and
# each one is required to have been ATTRIBUTED. The one left over is, by definition, a shape that
# could not be read -> NOPUEDO.
#
# It sweeps the whole line on purpose, trailing comment included. It costs one extra NOPUEDO if someone
# writes `timeout-minutes` in a comment at the end of a line of code, and that price is
# right: over-refusing is recoverable, a false green in a deny-closed gate is not. Measured
# over today's 18 workflows: 51 mentions = 22 job caps + 27 step guards + 2 lines
# of pure comment (skipped earlier), so the net produces not a single false refusal.
RE_MENTION = re.compile(r"timeout-minutes")
# Three more shapes the reader cannot attribute, refused instead of guessed. A quoted,
# anchored or otherwise unusual job id did not match RE_JOB, so the PREVIOUS job kept reading and
# the new job's ceiling overwrote its own (a false CLEAN); an alias hides a step's guard; and a
# leading zero is octal in YAML 1.1, so `010` is 8 there and 10 here (the larger ceiling is the
# unsafe direction).
#   RE_COL2   a column-2 line inside `jobs:` that RE_JOB did not take.
#   RE_COL1   a column-1 line inside `jobs:`: the mapping is indented by one space, so the job
#             ids are at column 1 and what sits at column 2 is nested in them, a block scalar body or a
#             nested key, never a job. Reading it as a job printed a row PyYAML does not have, and
#             the body of a `z: |` job replaced the ceiling of the one before it.
#   RE_ANCLA  an anchor or alias where a YAML node starts: line start or after `- `, `key: `, a flow
#             `[` or `,`, with an optional `!tag` before it. The mention count below does NOT
#             cover this: the anchored node's own timeout is attributed once, and every alias to it
#             adds timeouts nobody counts (`steps: [*s, *s]`). `&&`, `*.txt` and `cp *foo` are not
#             node starts, and the lines of a `run: |` block (RE_BLOQUE) are script text, not YAML
#             (measured on the real tree: `*pattern)` case arms, `, *args` splats).
#   RE_BREAK  U+0085, U+2028 and U+2029 end a line for YAML but not for `split("\n")`, so a job line
#             hidden behind one inside a comment is invisible to this reader.
#   RE_BLOQUE a block scalar header: the indicator sits at the VALUE position (after the optional
#             `- ` dashes, node properties such as `!!str`, and `key: `), with only a comment after
#             it. group(1) is the line start, group(2) the dashes, group(3) the node properties and
#             group(4) the key. The block belongs to the key's column when there is one, and to the
#             last dash's column when there is not, so the body of a keyless `- |` at the dash
#             column + 2 is still body and not structure. An indicator alone on its line has no
#             parent on that line, so the parent's column cannot be derived: refused, never
#             guessed. An explicit indentation indicator (`|2`, `|2+`, `|-2`) is refused too: it
#             derives the body's indent from the parent, while this reader only knows "more
#             indented than the key", so it could read body lines as structure. The same
#             characters inside a trailing comment (`j: # see: |`) are not a header.
#   unclosed_quote  a quoted string that may stay open at the end of its line. The continuation
#             lines of such a scalar are string text, so a header-looking one (`b: |`) would open a
#             fake block and hide an alias on the closing line; no workflow of the tree has one. It
#             follows every reading of the line instead of matching where the scalar opens, because
#             an opener has too many spellings to list (behind a `!tag`, `"k":"a`, `{? "a`, `[`,
#             `,`, a flow collection as the key, `"a\` at the end of the line) and each list missed
#             one, and a classifier of "opener or text" fails on the quotes that are ambiguous from
#             the line alone (`a-"b: "c`). Those are both, see quote_class.
#   RE_INTEGER a positive plain decimal with no leading zero; `\d` would accept `²` and `٣`,
#             `[0-9]` does not. Zero minutes is not a value GitHub reads, and it used to print a
#             row PyYAML's path now refuses (the regression review).
RE_COL1 = re.compile(r"^ \S")
RE_COL2 = re.compile(r"^  \S")
RE_ANCLA = re.compile(r"(?:^\s*(?:-\s+)*|:\s+|[\[,]\s*)(?:![^\s]*\s+)?[&*][\w-]")
RE_BLOQUE = re.compile(r"^( *)((?:- +)*)((?:[!&][^\s#]*\s+)*)((?:[^\s#][^#]*?:\s+)?)[|>](?:[+-])?(?:[ \t]+#.*|[ \t]*)$")
# Any indicator at the value position, whatever its suffix. A suffix the strict form rejects
# (`| junk`, `|0`, `|2`, `|#c`, `>good`, and `a#b: |`, whose key's `#` is a plain scalar char, not
# a comment) is invalid YAML or not modelled by this reader, but it used to ignore the line, read
# the body as structure and print a row: an approval PyYAML does not give (the regression review).
RE_BLOQUE_LAXO = re.compile(r"^ *(?:- +)*(?:[!&][^\s#]*\s+)*(?:[^\s](?:(?![ \t]#).)*?:\s+)?[|>]")
RE_BREAK = re.compile("[\\x85\\u2028\\u2029]")
# A document marker or directive is structure this reader cannot follow: `safe_load` reads one
# document and raises on a second, and a directive changes how the document is read. Malformed
# spellings (`---#c`, `%YAML1.2`, an indented ` ---`) are refused too: PyYAML raises on them, and
# skipping the line printed rows from a stream it rejects. A marker needs whitespace, a comment or
# the end of the line after it, so `---foo: bar` stays a mapping key and is read (the regression review).
RE_DOC = re.compile(r"^\s*(?:---|\.\.\.)(?=[ \t#]|$)|^\s*%")
RE_INTEGER = re.compile(r"[1-9][0-9]*")
# A line longer than this is refused before any pattern runs: RE_ANCLA backtracks, and a line of
# 100 KB held the reader for 48.7 s. The longest line of the 37 workflows has 796
# characters. The body of a block scalar is script text, so its lines are not read and not capped.
MAX_LINEA = 4096
# A double-quoted token whose escapes spell a name this reader reads (timeout-minutes, steps, jobs)
# is refused wherever it stands. The mention count sees only the literal, so an escaped key is
# invisible to it, and the reader cannot tell a key from a value by position: a `?` line, a tag, a
# flow map or a key split over lines all hide it. Every token that starts at a quote is decoded, so
# an inner quote cannot shadow one. Ordinary text (run: scripts) decodes to itself and stays readable.
KEY_NAMES = ("timeout-minutes", "steps", "jobs")
RE_QUOTE = re.compile(r'(?="((?:[^"\\]|\\.){0,256})")')
# The only escapes that can spell an ASCII letter of a key name. Every other YAML escape (\n, \t,
# \/, \", \\ ...) stays as text: none of them yields a letter, a digit or a dash of the names.
RE_HEX = re.compile(r'\\(x[0-9A-Fa-f]{2}|u[0-9A-Fa-f]{4}|U[0-9A-Fa-f]{8})')


def escaped_key(ln):
    """True when ln holds a quoted token whose escapes spell a key name this reader reads."""
    for m in RE_QUOTE.finditer(ln):
        if "\\" in m.group(1) and RE_HEX.sub(_letter, m.group(1)) in KEY_NAMES:
            return True
    return False


def _letter(m):
    code = int(m.group(1)[1:], 16)
    return chr(code) if code < 128 else "?"  # a non-ASCII spelling can never match a name


def quote_class(ln, i):
    """What a quote at ln[i] can be outside a quoted string: "opens", "text" or "either" (either).

    "opens": right after `key: `. A plain scalar cannot hold `: `, so the quote starts a string; it
    is the only place where the line alone settles it. "either": at the line start or after `- ` /
    `? ` indicators (the line may continue a flow collection or a plain scalar, where a quote is
    text), right after `:`, `[`, `{`, `,` or `?`, or after a word holding
    `!` or `&` (a tag or an anchor). It is an opener in a flow collection or a JSON-like key and
    text in a plain scalar (`a:"b`, `a,'b`), and the line cannot say which. "text": anywhere else,
    such as after a letter or digit (`run's`, `x="a"b`), where a quote is a character of a plain
    scalar. A `-` glued to a quote is text too: `echo a - "b`.
    """
    k = i
    while k and ln[k - 1] == " ":
        k -= 1
    before = ln[:k]
    if before.endswith(":") and k < i:
        return "opens"
    if not before.strip(" -?") or before[-1] in ":[{,?" or (k < i and re.search("[!&]", before.rsplit(" ", 1)[-1])):
        return "either"
    return "text"


def unclosed_quote(ln):
    """True when some reading of `ln` leaves a quoted string open at the end of the line.

    The line is read once per way it may be read: a "either" quote is both an opener and text, and
    all the readings run side by side. Inside a string the next quote of its kind closes it (a
    backslash escapes in double quotes, so a trailing `\\` leaves the line open). Right after a
    single-quoted string closes, another `'` is also an escaped quote that continues it (`'a''`).
    A `#` after a space ends the readings that are outside a string. Refusing when any reading is
    open is the safe side: reading an opener as text is what would let a continuation line open a
    fake block.
    """
    readings = {""}  # "" outside, '"' or "'" inside a string, '"\\' after a backslash, "'~" just closed
    for i, c in enumerate(ln):
        sig = set()
        for m in readings:
            if m in ("", "'~"):
                if m == "'~" and c == "'":
                    sig.add("'")
                if c == "#" and (i == 0 or ln[i - 1] == " "):
                    continue
                kind = quote_class(ln, i) if c in "\"'" else "text"
                if kind != "opens":
                    sig.add("")
                if kind != "text":
                    sig.add(c)
            elif m == '"\\':
                sig.add('"')
            elif c == m:
                sig.add("'~" if c == "'" else "")
            elif c == "\\" and m == '"':
                sig.add('"\\')
            else:
                sig.add(m)
        if not sig:
            return False
        readings = sig
    return any(m in ('"', "'", '"\\') for m in readings)


def flow_node_start(ln, i, stack, closing=False):
    """True when the `[` or `{` at ln[i] opens a YAML node, not text of a plain scalar.

    A flow indicator opens a node only at a node start: the line start, after a `- ` or
    `? ` indicator, after `key: `, after a tag or anchor, or after `[`, `{` or `,` inside a flow
    collection. Anywhere else it is a character of a plain scalar (`echo [x]`). A `[`, `{` or `,`
    outside a flow collection is such a character too, so `[ {` in a shell line is text. Inside a
    flow collection the colon may touch the indicator (JSON style `{x:[a]}`); at block level it
    may not, because `x:[a]` is a plain scalar. With `closing`, the caller is a closer or a comma:
    a tag or anchor cannot start one, and the loose tag test would read `!cancelled() }` in an
    `if:` line as a node start. A line start is not a node start for one either: a line beginning
    `}}/postgres?sslmode=disable` is how a multi-line `${{ ... }}` expression continues, which the
    reader already treats as text (the regression review).
    """
    k = i
    while k and ln[k - 1] == " ":
        k -= 1
    before = ln[:k]
    if not before.strip(" -?"):
        # An opener at the line start opens a value written on the line below its key. For a
        # closer or a comma only a doubled `}}` is excused: that is how a multi-line `${{ ... }}`
        # expression continues in the real tree (merge-gate-check.yml). A lone `}` has nothing to
        # close in a file this reader can read, because a collection left open on its line was
        # already refused. A line starting with `]` or `,` is refused too: it can only be a
        # plain-scalar continuation, which this reader does not attribute — over-refusal, the
        # allowed direction of the one-way rule (the regression review).
        return not closing or ln[i:i + 2] != "}}"
    if before.endswith(":") and (k < i or stack):
        return True
    if before[-1] in "[{,":
        return bool(stack)
    if before[-1] == "?" and before.rsplit(" ", 1)[-1] == "?":
        # An explicit-key indicator stands alone (the line start or `key: ?` case is handled
        # above). A question mark glued to a word (`really?`) is plain-scalar text, and a flow
        # opener after it is text too (the regression review).
        return True
    if closing:
        return False
    return bool(re.search("[!&]", before.rsplit(" ", 1)[-1]))


def unclosed_flow(ln):
    """True when a flow collection opens at a node start and is still open at the end of the line.

    A flow collection may span lines, and a `#` after a space hides its closing bracket, so read
    line by line `env: { # }` left the reader in the job and a cap inside the collection replaced
    the job's own (1000 against 10, the regression); a header-looking line inside one opened a fake block
    that hid an escaped key. A collection that does not close on its line is a shape the reader
    cannot attribute, so it refuses it the way `unclosed_quote` refuses an open quote. Brackets
    inside a quoted string are text, and a `#` after a space ends the line. A closer or a comma
    where a node starts is invalid YAML (`env: ]`, `env: ,`) and so is a second closer after a
    collection just closed (`env: [x]]`); inside plain-scalar text (`echo a, b ]`) they are text.
    """
    stack = []
    broken = False
    just_closed = False  # the previous indicator closed a collection: nothing here is open to close
    quote = None
    i, n = 0, len(ln)
    while i < n:
        c = ln[i]
        if quote is not None:
            if quote == '"':
                if c == "\\":
                    i += 2
                    continue
                if c == '"':
                    quote = None
            elif c == "'":
                if i + 1 < n and ln[i + 1] == "'":
                    i += 2
                    continue
                quote = None
            i += 1
            continue
        if c == "#" and (i == 0 or ln[i - 1] in " \t"):
            break
        if c in "\"'":
            if quote_class(ln, i) != "text":
                quote = c
            elif just_closed:
                # A quote where a separator would be is text after a collection that already
                # closed: the value cannot continue with a scalar (the regression review).
                broken = True
            i += 1
            continue
        if c in "[{":
            if flow_node_start(ln, i, stack):
                stack.append(c)
            elif just_closed:
                # `[x] [y]`: the value ended at the first closer.
                broken = True
            just_closed = False
        elif c in "]}":
            # Only the matching closer closes the collection. A mismatched one leaves it open and
            # marks the line unsupported, so `env: {]` and `env: {a] }` are both refused: PyYAML
            # rejects them, and the later `}` must not turn the first one into a read. A closer
            # with nothing open is invalid where a node starts, or right after a collection that
            # just closed; inside plain-scalar text it is a character.
            if stack and ((c == "]") == (stack[-1] == "[")):
                stack.pop()
                just_closed = True
            elif stack or flow_node_start(ln, i, stack, closing=True) or just_closed:
                broken = True
        elif c == ",":
            # A comma separates entries inside a collection. At a node start outside one it is
            # invalid YAML (`env: ,`); inside a plain scalar (`echo a, b`) it is text.
            if stack:
                just_closed = False
            elif flow_node_start(ln, i, stack, closing=True) or just_closed:
                broken = True
        elif c not in " \t":
            # Text where a separator or the end of the line would be: the collection closed and
            # the value cannot continue with a plain scalar. PyYAML rejects the line; reading it
            # printed a row (the regression review).
            if just_closed:
                broken = True
            just_closed = False
        i += 1
    return bool(stack) or broken


def plain_colons(ln):
    """Count the `: ` separators YAML would see in a block-context line.

    A plain scalar cannot hold an unquoted `: `: PyYAML rejects `env: FOO: bar` and
    `runs-on: ubuntu: latest` with "mapping values are not allowed here", while the reader
    ignored the line and printed a row (the regression review). Only a colon followed by a space or
    the end of the line separates here; `https://` is one plain scalar. A quote hides a colon
    only when it certainly opens a string (`key: "a: b"`): a quote inside a plain scalar is text
    for YAML, so `run: echo "a: b"` is refused exactly as PyYAML refuses it. A colon inside a
    flow collection or after a `#` comment is not a block separator.
    """
    stack = []  # flow collections opened at a node start, as in `unclosed_flow`
    quote = None
    colons = 0
    i, n = 0, len(ln)
    while i < n:
        c = ln[i]
        if quote is not None:
            if quote == '"':
                if c == "\\":
                    i += 2
                    continue
                if c == '"':
                    quote = None
            elif c == "'":
                if i + 1 < n and ln[i + 1] == "'":
                    i += 2
                    continue
                quote = None
            i += 1
            continue
        if c == "#" and (i == 0 or ln[i - 1] in " \t"):
            break
        if c in "\"'":
            if quote_class(ln, i) == "opens":
                quote = c
        elif c in "[{":
            if flow_node_start(ln, i, stack):
                stack.append(c)
        elif c in "]}":
            if stack and ((c == "]") == (stack[-1] == "[")):
                stack.pop()
        elif c == ":" and not stack and (i + 1 == n or ln[i + 1] in " \t"):
            colons += 1
        i += 1
    return colons


def read_plain(fs):
    rows = []
    for f in fs:
        base = os.path.basename(f)
        try:
            # `utf-8-sig` strips a BOM at the start of the stream, which YAML allows and PyYAML
            # ignores. With plain `utf-8` the first line kept it (`jobs:` did not match) and the
            # file printed no rows although PyYAML reads it (the regression review).
            with open(f, encoding="utf-8-sig") as fh:
                lines = fh.read().split("\n")
        except Exception as exc:
            cannot_check("%s could not be read: %s" % (base, exc))
        if any("\t" in ln for ln in lines):
            cannot_check("%s contains TABs: the plain-text reader cannot handle them" % base)
        if any(RE_BREAK.search(ln) for ln in lines):
            cannot_check("%s contains Unicode line breaks: the plain-text reader cannot handle them" % base)

        seen_any = False  # the file has at least one line that is not blank or a comment
        in_jobs = False
        job = None
        cap = None
        in_steps = False
        dash_col = None  # column of the "- " of the current steps list (LIST_STYLES)
        block_col = None  # column of the `key: |` key (after any `- `) whose block scalar is being read
        steps = 0
        guarded = 0
        total = 0
        seen_child = False  # the current job has at least one line at its mapping's child level
        mentions = 0
        attributed = 0

        def close_job():
            if job is not None and not seen_child:
                # A job id with no lines under it is a null value, not a job without a cap: the
                # PyYAML path refuses it as a non-mapping. Printing only the sibling jobs let a
                # readable tree turn the missing one into CLEAN (the regression review).
                cannot_check("%s: job %r is not a mapping" % (base, job))
            if job is not None and cap is not None:
                rows.append((base, job, cap, total, steps, guarded))

        for ln in lines:
            if not ln.strip() or ln.lstrip().startswith("#"):
                continue
            seen_any = True
            indent = len(ln) - len(ln.lstrip(" "))
            # The body of a block scalar is script text, not YAML: a `timeout-minutes` written
            # there is neither a ceiling nor a guard. Inside jobs it is still counted as a
            # mention, so the attribution check below refuses it instead of letting it pass
            # unread; outside jobs the gate does not read it at all. The block is
            # tracked everywhere, because a top-level `env: X: |` body must not be read either.
            if block_col is not None and indent > block_col:
                if in_jobs and RE_MENTION.search(ln):
                    mentions += 1
                continue
            if in_jobs and job is not None and indent > 2:
                seen_child = True
            if len(ln) > MAX_LINEA:
                cannot_check("%s: %d characters in a line, over the %d the plain reader checks"
                             % (base, len(ln), MAX_LINEA))
            # Checked here, after the body skip, so a marker or directive inside a block scalar is
            # text: only structural lines are refused (the regression review).
            if RE_DOC.match(ln):
                cannot_check("%s: document marker or directive, unsupported format" % base)
            # A `jobs:` with a value is not the bare mapping the reader knows: `jobs: |` is a
            # scalar whose body may hide the real jobs, `jobs: {}` is inline. The body tracker
            # used to skip the scalar and print nothing, so a readable sibling file turned the
            # missing rows into CLEAN; refuse the header itself (the regression review).
            if ln.startswith("jobs:") and not RE_JOBS.match(ln):
                cannot_check("%s: jobs with a value (%r), unsupported format" % (base, ln.strip()))
            if RE_JOBS_KEY.match(ln):
                cannot_check("%s: jobs written with a quoted key or a space before the colon, "
                             "unsupported format" % base)
            # A column-0 line that is not a plain key ends the document this reader knows. Ignoring
            # it kept the reader inside the previous job, so an explicit `? env` key's cap replaced
            # the job's own (the regression review). Sequence/flow documents, malformed markers and junk
            # are refused here too; PyYAML rejects every one of those streams.
            if RE_TOP.match(ln) and (RE_TOP_STRUCTURE.match(ln) or not RE_TOP_KEY.match(ln)):
                cannot_check("%s: unsupported top-level line (%r), only mapping keys are read"
                             % (base, ln.strip()))
            b = RE_BLOQUE.match(ln)
            if b is None:
                block_col = None
                if RE_BLOQUE_LAXO.match(ln):
                    cannot_check("%s: block scalar indicator with an unsupported suffix (%r)"
                                 % (base, ln.strip()))
            elif b.group(4):
                # A plain key cannot hold `: `: PyYAML rejects `if: echo a: |`, but the regex took
                # the whole text as the key and skipped the following line, which could hide a
                # cap. A quoted key holding `: ` is refused too; the real tree has none
                # (the regression review).
                key = re.sub(r":\s+$", "", b.group(4))
                if ": " in key:
                    cannot_check("%s: block scalar key with an unquoted colon (%r), unsupported format"
                                 % (base, ln.strip()))
                # The key's column: its body is indented further than the key.
                block_col = len(b.group(1)) + len(b.group(2)) + len(b.group(3))
            elif b.group(2):
                # No key: the scalar is the dash's node, so its body starts past the dash.
                block_col = len(b.group(1)) + b.group(2).rindex("-")
            else:
                # The indicator stands alone: its parent is on the line above, so this line does
                # not say where its body may end. Refuse rather than swallow the rest of the job.
                cannot_check("%s: block scalar indicator on its own line (%r), unsupported format"
                             % (base, ln.strip()))
            # A value cannot hold a second unquoted `: `. PyYAML refuses the line ("mapping
            # values are not allowed here"); the reader ignored it and printed a row (the regression
            # review). Checked after the block header so its key keeps its own, more precise
            # refusal, and after the body skip because script text is not YAML.
            if plain_colons(ln) > 1:
                cannot_check("%s: unquoted colon in a value (%r), unsupported format"
                             % (base, ln.strip()))
            # An open quote or flow collection can hide a `jobs:` line below it, inside the block
            # or above it, and PyYAML rejects the file either way; both are refused everywhere.
            if unclosed_quote(ln):
                cannot_check("%s: multi-line quoted scalar (%r), unsupported format" % (base, ln.strip()))
            if unclosed_flow(ln):
                cannot_check("%s: multi-line flow collection (%r), unsupported format" % (base, ln.strip()))
            if RE_MENTION.search(ln):
                mentions += 1
            if escaped_key(ln):
                cannot_check("%s: quoted key with a backslash escape (%r), unsupported format" % (base, ln.strip()))
            if RE_JOBS.match(ln):
                in_jobs = True
                continue
            if in_jobs and RE_TOP.match(ln):
                # another top-level key: the jobs block ends
                close_job()
                job, cap, in_steps, steps, guarded, total = None, None, False, 0, 0, 0
                seen_child = False
                in_jobs = False
                continue
            if not in_jobs:
                continue
            if RE_ANCLA.search(ln):
                cannot_check("%s: anchor or alias in jobs (%r), unsupported format" % (base, ln.strip()))
            m = RE_JOB.match(ln)
            if m:
                close_job()
                job, cap, in_steps, steps, guarded, total = m.group(1), None, False, 0, 0, 0
                seen_child = False
                continue
            if RE_COL1.match(ln):
                cannot_check("%s: jobs indented by one space (%r), only job ids at column 2 are read" % (base, ln.strip()))
            if RE_COL2.match(ln):
                cannot_check("%s: unsupported job line (%r), only a plain job id is read" % (base, ln.strip()))
            if job is None:
                continue
            # A `steps:` that is not the bare key is not the list the reader knows. The line used
            # to be ignored as a job key, so the job printed with zero steps and no guards, and a
            # zero-space `steps:#c` was read as the list itself (the regression review).
            if ln.startswith("    steps:") and not RE_STEPS.match(ln):
                cannot_check("%s/%s: steps with a value (%r), unsupported format"
                             % (base, job, ln.strip()))
            if RE_STEPS.match(ln):
                in_steps = True
                dash_col = None
                continue
            if RE_END_STEPS.match(ln):
                in_steps = False
            item = RE_ITEM.match(ln) if in_steps else None
            if item:
                col = len(item.group(1))
                if dash_col is None:
                    if col not in LIST_STYLES:
                        cannot_check("%s/%s: steps list starts at column %d, unsupported format"
                                     % (base, job, col))
                    dash_col = col
                if col == dash_col:
                    steps += 1
            t = RE_TIMEOUT.match(ln)
            if t:
                col, value = len(t.group(1)), t.group(2)
                if not RE_INTEGER.fullmatch(value):
                    cannot_check("%s/%s: timeout-minutes is not a literal (%r)" % (base, job, value))
                value = int(value)
                if col == 4:
                    cap = value
                    attributed += 1
                elif in_steps and dash_col is not None and col == dash_col + 2:
                    guarded += 1
                    total += value
                    attributed += 1
                else:
                    cannot_check("%s/%s: timeout-minutes at column %d, unsupported format"
                             % (base, job, col))
        close_job()
        if not seen_any:
            # `safe_load` of an empty or comment-only stream is None, not a mapping, and the
            # PyYAML path refuses it. The plain reader printed no rows, so a readable sibling
            # turned the silence into CLEAN (the regression review).
            cannot_check("%s: document is not a mapping" % base)
        if mentions != attributed:
            cannot_check("%s: %d mention(s) of timeout-minutes and only %d attributed — an unsupported format "
                     "was found; guessing would produce a false pass"
                     % (base, mentions, attributed))
    return rows


def main():
    fs = source_files()
    if not fs:
        cannot_check("no workflows in %s" % DIRECTORY)
    rows = por_yaml(fs)
    if rows is None:
        rows = read_plain(fs)
    for row in rows:
        print("JOB\t%s\t%s\t%d\t%d\t%d\t%d" % row)


main()
