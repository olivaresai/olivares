# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Fail while a sentence the engine or the command line serves names an edition without its product name.

The editions are Olivares AI Engineer, Olivares AI Business and Olivares AI Enterprise. A refusal
or a help line that says «requires Business», «is a Business feature» or «the Business edition» names the edition in
a short form that is not its name. This reads every string literal of the Go source of core/, modules/ and cmd/
(tests and testdata aside) and the two catalogs the published descriptions and the environment help are generated
from (scripts/openapi-op-catalog.tsv, scripts/config-env-catalog.tsv), and prints each literal that names Business,
Engineer or Enterprise with no «Olivares AI» before it.

A literal that is exactly the name («Business»), the name of another vendor's plan («Gemini Code Assist Standard or
Enterprise», «Enterprise identity: ID-JAG») and a name beside a slash («Team/Enterprise») are not judged. core/api's
TestNoServedSentenceNamesAnEditionInShortForm holds the same rule on the Go source, with the same exceptions.

  check-edition-names.py            the working tree
  check-edition-names.py --rev REV  the tree of a revision, read with git (the tree is not touched)

Exit 0 clean, 1 with each finding, 2 when it cannot look. Needs no Go and no network.
"""
import re
import subprocess
import sys

ROOT_DIRS = ("core", "modules", "cmd")
CATALOGS = ("scripts/openapi-op-catalog.tsv", "scripts/config-env-catalog.tsv")
EDITION = re.compile(r"(?<![\w/])(Business|Engineer|Enterprise)(?![\w/])")
# One Go token the census cares about, as go/scanner reads it: a comment (skipped), a rune literal (skipped, so
# '"' opens nothing), an interpreted string and a raw string, which may run over several lines.
TOKEN = re.compile(r'//[^\n]*|/\*.*?\*/|\'(?:[^\'\\\n]|\\.)*\'|"(?:[^"\\\n]|\\.)*"|`[^`]*`', re.S)
ESCAPE = re.compile(r'\\(?:[abfnrtv\\\'"]|[0-7]{3}|x[0-9A-Fa-f]{2}|u[0-9A-Fa-f]{4}|U[0-9A-Fa-f]{8})')
SIMPLE_ESCAPE = {"a": "\a", "b": "\b", "f": "\f", "n": "\n", "r": "\r", "t": "\t", "v": "\v", "\\": "\\", "'": "'", '"': '"'}
PRODUCT = "Olivares AI "
OTHER_VENDOR_BEFORE = ("Gemini ", "ChatGPT ", "Claude ", "Vault ", "1Password ", "Standard or ")
OTHER_VENDOR_AFTER = (" identity: ID-JAG",)
# Literals that an applied migration's content hash covers (scripts/check-migration-hashes.py): an applied
# migration is never edited, so their wording stays as it is. Each entry is one exact path and literal.
MIGRATION_BOUND = {
    ("core/internal/store/sqlstore/commercial_admission_graph.go", "%w: a Business node cannot drop its profile delta"),
}


def git(*args, rev=None):
    out = subprocess.run(("git",) + args, capture_output=True)
    if out.returncode != 0:
        raise OSError("git %s: %s" % (" ".join(args), out.stderr.decode(errors="replace").strip()))
    return out.stdout.decode("utf-8", errors="replace")


def judged(text):
    """The names a sentence gives to an edition in a short form: [(start, name)]."""
    if text in ("Business", "Engineer", "Enterprise"):
        return []
    found = []
    for m in EDITION.finditer(text):
        before, after = text[: m.start()], text[m.end():]
        if before.endswith(PRODUCT) or before.endswith(OTHER_VENDOR_BEFORE) or after.startswith(OTHER_VENDOR_AFTER):
            continue
        if re.match(r"-[a-z]*gated", after):
            continue
        found.append((m.start(), m.group(1)))
    return found


def go_files(rev):
    names = git("ls-tree" if rev else "ls-files", *(("-r", "--name-only", rev) if rev else ()), "--", *ROOT_DIRS).split("\n")
    return [n for n in names if n.endswith(".go") and not n.endswith("_test.go") and "/testdata/" not in n]


def read(path, rev):
    if rev:
        return git("show", "%s:%s" % (rev, path))
    with open(path, encoding="utf-8", errors="replace") as f:
        return f.read()


def unescape(escape):
    body = escape.group(0)[1:]
    if body in SIMPLE_ESCAPE:
        return SIMPLE_ESCAPE[body]
    if body[0] in "xuU":
        return chr(int(body[1:], 16))
    return chr(int(body, 8))


def literals(src):
    """Each string literal of a Go source as [(line, value)], the value as the program holds it: a raw string
    as written and an interpreted one with its escapes decoded, so «\\nBusiness» and a raw string over several
    lines are read as go/scanner and strconv.Unquote read them."""
    out = []
    for tok in TOKEN.finditer(src):
        text = tok.group(0)
        if text[0] == "`":
            value = text[1:-1].replace("\r", "")
        elif text[0] == '"':
            value = ESCAPE.sub(unescape, text[1:-1])
        else:
            continue
        out.append((src.count("\n", 0, tok.start()) + 1, value))
    return out


def findings(rev=None):
    out = []
    for path in go_files(rev):
        for n, value in literals(read(path, rev)):
            if (path, value) in MIGRATION_BOUND:
                continue
            for start, name in judged(value):
                context = value[max(0, start - 30): start + len(name) + 30]
                out.append("%s:%d: «%s» in «%s»" % (path, n, name, context))
    for path in CATALOGS:
        for n, line in enumerate(read(path, rev).split("\n"), 1):
            if line.startswith("#"):
                continue
            fields = line.split("\t", 1)
            if len(fields) < 2:
                continue
            for start, name in judged(fields[1]):
                out.append("%s:%d: «%s» in «%s»" % (path, n, name, fields[1][max(0, start - 30): start + len(name) + 30]))
    return out


def main(args):
    rev = None
    if args[:1] == ["--rev"] and len(args) == 2:
        rev = args[1]
    elif args:
        print(__doc__, file=sys.stderr)
        return 2
    try:
        found = findings(rev)
    except OSError as err:
        print("check-edition-names: CANNOT LOOK: %s" % err, file=sys.stderr)
        return 2
    if not found and rev is None:
        # A census over nothing is not a clean one.
        if not go_files(None):
            print("check-edition-names: CANNOT LOOK: no Go source under core/, modules/ or cmd/", file=sys.stderr)
            return 2
    for f in found:
        print(f)
    print("check-edition-names: %d short edition name(s) served" % len(found))
    return 1 if found else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
