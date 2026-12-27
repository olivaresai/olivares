#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-community-cockpit-strings.sh — a community (or any non-`ids`) artifact carries
# the session-cockpit literals of scripts/community-session-cockpit-strings.allow
# and no trace of the commercial engine.
#
# THE PROPERTY. Such an artifact registers an AGPL placeholder with a descriptor and
# permissions, but no cockpit routes. Its public seam literals MUST be present, so
# "no cockpit string may appear" is false by construction, which is why this is an
# ALLOWLIST. Contract: docs/contracts/COCKPIT-07-edition-cut.md §7.
#
# The count lives in ONE place, the .allow file, and this header deliberately does not
# repeat it: an earlier version said "five" in three places and two of them went stale
# the day the placeholder gained an sdk.Descriptor.
#
# WHAT ITS DISCOVERY REACHES, said first because a gate says what its discovery
# mechanism reaches, not what it wishes it checked (canon §0-COBERTURA): it reads the
# STRING TABLE of one binary. It sees LITERALS. It does not see linkage, and a private
# symbol with no literal is invisible to it BY CONSTRUCTION. It is one of THREE
# instruments for one property — absence by package path (overlay
# scripts/test-addon-set-cut.sh, which says outright that `strings` does not demonstrate
# linkage) and per-SKU wireproof (overlay scripts/check-wireproof.sh) measure the cut
# itself. Never cite this one alone.
#
# ⛔ WHY THE COMPARISON IS "RESIDUE" AND NOT "EQUALS", measured on the real binary the
# first time this ran: Go packs its string table CONTIGUOUSLY, so `strings` returns runs
# like `failedsession-cockpit:availability:readreflect:` — one run holding an allowed
# literal glued to two unrelated ones. An equality test against the allowlist calls that
# a finding, every time, on a perfectly clean binary. So each run has the allowed
# literals (and the narrow structural exemptions below) DELETED from it, and only what
# REMAINS is judged.
#
# ⛔ ITS IRREDUCIBLE BLIND SPOT, named because a gate that hides one is worse than one
# that has none. In a Go binary an allowed literal and a private one can be
# INDISTINGUISHABLE once packed: `session-cockpitInput` is what you get both from the
# private symbol of that name AND from `session-cockpit` sitting next to an unrelated
# `Input…` in .rodata. No rule over the following character separates them, because both
# worlds produce a letter. This gate therefore does NOT claim to catch every private
# literal; it catches every private SHAPE (the FORBIDDEN list below) plus anything the
# allowlist does not explain. Linkage is measured by the overlay's test-addon-set-cut.sh
# (absence by package path) and check-wireproof.sh (per SKU), and those are not optional
# because of this paragraph.
#
# THREE ANSWERS, by EXIT CODE and never by prose: 0 clean · 1 a trace that is not
# allowed, or a required literal missing · 2 COULD NOT LOOK.
#
#   scripts/check-community-cockpit-strings.sh [binary]   check that binary
#   scripts/check-community-cockpit-strings.sh            build a community binary first
#   scripts/check-community-cockpit-strings.sh --list     print the rules it applies
set -uo pipefail
export LC_ALL=C

# ⛔ GIT ENVIRONMENT ISOLATION, and it is not hygiene: `GIT_DIR` is INHERITED. git exports it to every `pre-push`
# hook, so this script —which runs INSIDE the hook and also creates
# disposable repos/directories with `mktemp -d`— would see the `.git` of ANOTHER tree and measure the wrong
# binary or tree. `lint:git-env` caught it by rejecting my push: *«pairs 'mktemp -d' with git, does not
# source lib/git-env.sh, and does not refuse a poisoned GIT_DIR»*.
#
# Fail-closed: a sanitizer that cannot be loaded is «could not isolate», never «it was not needed».
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "$(basename "$0"): FATAL: cannot load $_olivares_git_env (Git environment isolation)" >&2
	exit 2
}
unset _olivares_git_env

say()  { printf '%s\n' "$*"; }
nope() { say "check-community-cockpit-strings: COULD NOT LOOK — $*" >&2; exit 2; }

ROOT="${OLIVARES_ROOT:-$(git rev-parse --show-toplevel 2>/dev/null || true)}"
[ -n "$ROOT" ] || nope "not inside a git work tree and OLIVARES_ROOT is unset"
cd "$ROOT" || nope "cannot enter $ROOT"

# The allowlist path is overridable so a BATTERY never has to edit the tracked file.
#
# ⛔ IT USED TO, and both the adversarial contrast and this gate's own class flagged it: the
# "empty allowlist" case rewrote scripts/community-session-cockpit-strings.allow in the real
# worktree and restored it on the next line. An interrupt, a kill or two concurrent runs could
# leave the live gate with an empty rule set — a battery that checks integrity must not be able
# to alter its own subject's authority.
ALLOW="${OLIVARES_COCKPIT_ALLOWLIST:-$ROOT/scripts/community-session-cockpit-strings.allow}"
[ -r "$ALLOW" ] || nope "the allowlist is missing at $ALLOW — a gate whose own list is gone has checked nothing"
command -v python3 >/dev/null 2>&1 || nope "no python3 on PATH (the residue analysis needs it)"

if [ "${1:-}" = "--list" ]; then
	MODE=--list
	BIN=""
else
	MODE=check
	BIN="${1:-}"
	if [ -z "$BIN" ]; then
		command -v go >/dev/null 2>&1 || nope "no Go toolchain on PATH and no binary given"
		[ -n "${TMPDIR:-}" ] && mkdir -p "$TMPDIR" 2>/dev/null
		scratch="$(mktemp -d 2>/dev/null)" || nope "cannot create a scratch dir (TMPDIR=${TMPDIR:-unset}); /tmp is noexec here"
		trap 'rm -rf "$scratch"' EXIT
		BIN="$scratch/olivares-community"
		# ⛔ THE PROBE IS BUILT BY scripts/lib/build-bin.sh, AND -trimpath IS WHY.
		# A bare `go build` embeds the checkout path in every source reference, so
		# this gate used to judge WHERE the repository sits as if it were a string
		# the product ships: a working tree whose directory name carries `cockpit`
		# or `xterm` produced ~1950 findings, every one of them a path. Measured on
		# 2026-09-18 from a checkout whose directory name carried both words — the
		# same binary built with -trimpath is clean. Five other scripts had the same
		# drift, and the helper is the single definition that closes it.
		build_err="$(. "$ROOT/scripts/lib/build-bin.sh" && build_olivares_bin "$BIN" 2>&1)" || {
			say "check-community-cockpit-strings: COULD NOT LOOK — the community binary did not build." >&2
			printf '%s\n' "$build_err" | sed 's/^/    /' >&2
			exit 2
		}
	fi
	[ -r "$BIN" ] || nope "cannot read the binary at $BIN"
fi

python3 - "$MODE" "$ALLOW" "$BIN" <<'PY'
import re, sys

mode, allow_path, binpath = sys.argv[1], sys.argv[2], sys.argv[3]

# MARKERS: what makes a run worth judging at all. Broad on purpose — narrowing them is
# how a rename slips past, and the residue step is what keeps the breadth affordable.
#
# ⛔ `xterm` IS CASE-SENSITIVE AND NEEDS A NON-LETTER BEFORE IT, and that is a calibration,
# not a preference. Measured on the real community binary: a case-insensitive `xterm`
# matched FOUR times, and every one of them was `maxTerm` inside the CodeMirror/Lezer
# chunk of the embedded console. A gate whose first real run is four false positives is a
# gate somebody switches off, so the marker was calibrated against the artifact instead
# of being reasoned about. Real xterm ships as `@xterm/xterm`, `xterm.css`, `xterm-` class
# names — all lowercase, all preceded by a separator.
MARKERS = re.compile(r'cockpit|(?<![A-Za-z])xterm', re.IGNORECASE)

# STRUCTURAL EXEMPTIONS. These cover compiler names and embedded metadata for the
# public placeholder, plus one exact window of the public-suffix dependency table.
# They never exempt a bare cockpit marker or private engine name.
EXEMPT = [
    # golang.org/x/net/publicsuffix/data/text packs domain labels together. Keep
    # both neighbors: a bare "cockpit" or "from-cockpit" exemption could hide a
    # provider mark. A dependency update that changes this window fails closed.
    (r'from-callyfrom-cockpitrentin-suedtirol',
     'the packed public-suffix table window'),
    # core/modulespec embeds modules.json. These exact fields identify the public
    # placeholder; other package names and constructors remain findings.
    (r'"package": "sessioncockpit"',
     'the embedded public placeholder package field'),
    (r'"constructor": "sessioncockpit\.NewPlaceholder\(\)"',
     'the embedded public placeholder constructor field'),
    # the AGPL package path and any symbol qualified by it
    # ⛔ NO `/` IN THE TRAILING CLASS, AND THE CONTRAST IS WHY. With `/` in it the pattern
    # ran straight past the end of the public package path and swallowed an
    # `enterprise/sessioncockpit/...` symbol glued behind it — Codex sol built the exact
    # string and the gate answered OK. A Go symbol qualified by this package continues with
    # `.`, `(`, `*`, `)` or `[`, never with `/`; the compiler's SOURCE path does continue
    # with `/`, and that is the NEXT exemption's job, anchored to end in `.go`.
    (r'github\.com/olivaresai/olivares/modules/sessioncockpit[A-Za-z0-9_.*()\[\]\-]*',
     'the AGPL placeholder package path and its symbols'),
    # the source path the compiler embeds for panics/traces
    (r'[^\s]*/modules/sessioncockpit/[A-Za-z0-9_.\-]+\.go',
     'the AGPL placeholder source path'),
    # itab / type names for the placeholder type
    # ⛔ THE LOOK-BEHIND IS THE FIX FOR A FALSE GREEN. Unanchored, this pattern matched
    # the TAIL of `enterprise/sessioncockpit.Placeholder` and left a residue with no
    # marker, so a private symbol passed. The char before must not be a path or
    # identifier char: `R *sessioncockpit.Placeholder` (a space, then `*`) is exempt,
    # `enterprise/sessioncockpit.Placeholder` (a `/`) is not.
    (r'(?<![A-Za-z0-9_./-])\*?sessioncockpit\.Placeholder',
     'the AGPL placeholder type name, never one qualified by a path'),
    # modules/sessions/terminal.go sets TERM=xterm-256color for every session's PTY in every edition
    # (docs/editions.md row T1: a real, complete terminal in each session). Go packs equal-length
    # literals contiguously in .rodata without delimiters (for example `sessions.sftp.xterm-256color`),
    # so the preceding character can be `.` and expose `xterm` to MARKERS. `@xterm/` is still refused
    # in FORBIDDEN before this pass, and `xterm.css` or `xterm-*` DOM classes remain findings.
    (r'xterm-256color',
     "the session terminal's TERM value (modules/sessions/terminal.go, docs/editions.md T1)"),
]

# THE HOST'S COCKPIT, WHICH IS NOT THE SESSION COCKPIT. The Server image serves Cockpit, the
# Linux web console (cockpit-project.org), on :9090 to administer the host. The Community
# binary names it: the ledger that records who opened and closed a Cockpit session on the host
# (cmd/olivares/hostsessions.go), the port the console hand-over reserves for it, the account
# names the host reserves for it, and the remedies and help that send the administrator there.
# It shares a word with Olivares AI Engineer's session cockpit and nothing else, so a marker
# match on it is a collision, not a leak (measured 2026-11-30 on main's Community binary: 37
# findings, 35 of them this and two the store guard's table names, which the .allow file lists).
# Each entry is the EXACT text the source carries,
# anchored, never the bare word: a new host string is a finding until it is listed here, and
# the forbidden shapes are judged on the whole run before any of these is removed.
HOST_COCKPIT = [
    # hostsessions.go: the helper's socket, the ledger's audit actions and its record kind
    (r'/run/olivares-helpers/cockpit-sessions\.sock', 'the host ledger helper socket'),
    (r'host\.cockpit\.session\.(?:opened|closed|dropped)?', 'the host ledger audit actions'),
    (r'host\.cockpit_session', 'the host ledger record kind'),
    # hostsessions.go and cmd_serve.go: its errors and logs
    (r'the Cockpit sessions helper(?: answered %q %q| answered more than the engine reads|\'s answer is not a document)',
     'the host ledger helper errors'),
    (r'find the last recorded Cockpit session: %w', 'the host ledger resume error'),
    (r'audit: Cockpit sessions are (?:not being recorded; the next tries follow every 30s|recorded again)',
     'the host ledger log lines'),
    (r'the Cockpit session ledger', 'the host ledger serve loop'),
    # hostsessions.go: the Go names of the ledger, as the compiler emits them (functions, methods,
    # closures, types and their equality functions), qualified by package main
    (r'(?:type:\.eq\.)?(?:\[\])?\*?main\.(?:\(\*?)?'
     r'(?:cockpitSession(?:Ledger|Event|Page)|newCockpitSessionLedger|startCockpitSessionLedger|'
     r'readCockpitSessions|validCockpit(?:Event|Cursor))(?![A-Za-z0-9_])\)?',
     'the host ledger Go names'),
    (r'(?<=\.)\(\*cockpitSessionLedger\)|(?<=\.)readCockpitSessions(?![A-Za-z0-9_])',
     'a host ledger Go name inlined into another (a closure path)'),
    # core/serverhandover: the console port the hand-over reserves for it (9090: "Cockpit's")
    (r"Cockpit's(?: Storage page at /mnt/olivares-backups/<filesystem UUID>, writable by the)?",
     'the port the console hand-over reserves, and the backup disk help'),
    # core/api errorremedy.go and the host-admin operation's description
    (r"Sign in to Cockpit or SSH with the host(?: account already created\.|'s existing administrator account\.)",
     'the host-admin remedies'),
    (r'for Cockpit and SSH, once', 'the host-admin operation description'),
]

allowed = []
for line in open(allow_path, encoding='utf-8', errors='replace'):
    line = line.rstrip('\n')
    if not line.strip() or line.lstrip().startswith('#'):
        continue
    allowed.append(line)
if not allowed:
    print('check-community-cockpit-strings: COULD NOT LOOK — the allowlist parsed to ZERO literals; '
          'an empty allowlist would call every binary clean.', file=sys.stderr)
    sys.exit(2)

# REQUIRED is EVERY allowlisted literal, not a chosen two.
#
# ⛔ IT USED TO BE TWO, AND THAT MADE THE POSITIVE CONTROL NEARLY EMPTY: a binary
# carrying only `session-cockpit` and `session_cockpit_unavailable` passed rc 0 while the
# contract says the placeholder ships eight literals. The control is supposed to prove
# the placeholder is THERE; proving two of its eight strings exist does not.
def required_literals(allowed):
    return list(allowed)

if mode == '--list':
    print('markers: %s' % MARKERS.pattern)
    print('allowed literals (%d):' % len(allowed))
    for a in allowed:
        print('  %s' % a)
    print('structural exemptions (the AGPL placeholder, never enterprise/):')
    for pat, why in EXEMPT:
        print('  %-70s  # %s' % (pat, why))
    print("the host's Cockpit, not the session cockpit (exact texts and Go names):")
    for pat, why in HOST_COCKPIT:
        print('  %-70s  # %s' % (pat, why))
    print('  one bare lowercase «cockpit», not after «session»: the host account prefix of core/secure (counted, never two)')
    print('required present (every allowed literal):')
    for r in required_literals(allowed):
        print('  %s' % r)
    sys.exit(0)

data = open(binpath, 'rb').read()
runs = [m.group().decode('ascii') for m in re.finditer(rb'[\x20-\x7e]{4,}', data)]

# Longest first, so deleting "session-cockpit:availability:read" does not leave the tail
# of a shorter prefix behind and turn a clean run into a finding.
allowed_sorted = sorted(allowed, key=len, reverse=True)
exempt_res = [(re.compile(p), why) for p, why in EXEMPT + HOST_COCKPIT]

# ⛔ AN ALLOWED LITERAL IS NOT REMOVED WHEN A `/` OR `:` FOLLOWS IT, and that rule is the
# difference between this gate working and this gate being decorative.
#
# `session-cockpit` is allowed. `/v1/m/session-cockpit/input-sessions` is a PRIVATE route
# that CONTAINS it, so a blind removal leaves `/v1/m/ /input-sessions` — no marker, no
# finding, and the leak this gate exists to catch walks straight through. Its own battery
# caught that: the "ruta privada completa → rojo" case went green after the residue
# rewrite, which is a false NEGATIVE and the only kind of red that matters here.
#
# The discriminator is what actually follows the literal in each world. A private surface
# continues with a path or permission separator; Go's packed string table continues with
# whatever literal happens to sit next in .rodata — a letter, a digit, a paren — which is
# how `events)session-cockpitreflectlite.Set` arises and why it must still be forgiven.
# The longest allowed literal is tried first, so `session-cockpit:availability:read` is
# consumed whole before the bare `session-cockpit` can refuse to yield on its colon.
#
# ⛔ THE SET IS `[/:._-]`, AND `.` `_` `-` WERE ADDED BY THE ADVERSARIAL CONTRAST WITH A
# MEASUREMENT BEHIND THEM. The first version was `[/:]` only, and Codex sol produced the
# counter-example in one line: a private web chunk named `session-cockpit.js` continues
# with `.`, so the literal WAS removed, the marker vanished and the gate said OK.
#
# Before widening the set, what actually follows these literals in the REAL community
# binary was counted: `session-cockpit` is followed by `:` once (the permission, and the
# longer literal consumes it first) and by `r` once (packing) — and by nothing else. So the
# widening costs ZERO false positives on the artifact it polices, which is what makes the
# bias defensible rather than merely convenient. A false RED here is loud and a human
# resolves it by adding a literal with its reason; a false GREEN is silent, and silence is
# the thing this gate exists to prevent.
CONTINUATION = re.compile(r'[/:._-]')


def strip_literal(text, lit):
    out, i = [], 0
    while True:
        j = text.find(lit, i)
        if j < 0:
            out.append(text[i:])
            return ''.join(out)
        end = j + len(lit)
        nxt = text[end:end + 1]
        # Go's .rodata packs equal-length string literals without delimiters, so an
        # allowlisted 8-byte literal like `/cockpit` can sit immediately before a
        # Go error prefix such as `: chdir `. A permission continuation (`:read`,
        # `:input:write`) never puts a space after the colon; FORBIDDEN already
        # catches `session-cockpit[^A-Za-z0-9]input` before subtraction runs.
        if nxt and CONTINUATION.match(nxt) and text[end:end + 2] != ': ':
            # Part of a longer, cockpit-qualified name: leave it standing so the marker
            # survives into the residue and the run is judged.
            out.append(text[i:end])
        else:
            out.append(text[i:j])
            out.append(' ')
        i = end

# FORBIDDEN shapes, judged on the ORIGINAL run and never on the residue.
#
# ⛔ WHY A SECOND PASS EXISTS AT ALL, and it is a limit of the first one rather than a
# belt-and-braces flourish. Residue subtraction asks "what is left after removing what is
# allowed", and an allowed literal can be a PREFIX of a private one — so removing it can
# erase the very marker that would have flagged the private string. The continuation rule
# handles the separators it knows; an adversarial contrast produced
# `session-cockpit?input-sessions` with one it did not.
#
# These patterns are shapes that are private NO MATTER what packs around them, so they
# are decided before any subtraction can hide them.
FORBIDDEN = [
    (re.compile(r'enterprise/sessioncockpit'), 'a symbol or path of the commercial engine'),
    (re.compile(r'olivares\.cockpit'), 'the private proto package'),
    (re.compile(r'cockpit_agent'), 'the private proto file'),
    (re.compile(r'SessionCockpitAgent'), 'the private gRPC service'),
    (re.compile(r'/v1/m/session-cockpit/.'), 'a private route below the namespace'),
    (re.compile(r'session-cockpit[^A-Za-z0-9]input'), 'an input surface joined to the namespace'),
    (re.compile(r'@xterm/'), 'the terminal renderer package'),
]

findings = []
bare = []
SEPARATORS = ('/', ':', '.', '_', '-')
for run in runs:
    if not MARKERS.search(run):
        continue
    hit = None
    for rx, why in FORBIDDEN:
        m = rx.search(run)
        if m:
            hit = (m, why)
            break
    if hit:
        m, why = hit
        lo, hi = max(0, m.start() - 60), min(len(run), m.end() + 60)
        findings.append((run[lo:hi], why))
        continue
    residue = run
    for rx, _why in exempt_res:
        residue = rx.sub(' ', residue)
    for lit in allowed_sorted:
        residue = strip_literal(residue, lit)
    for m in MARKERS.finditer(residue):
        # Report a WINDOW, not the run. Go glues its whole embedded console bundle into
        # single runs of tens of kilobytes; printing one drowns the finding it contains.
        lo, hi = max(0, m.start() - 60), min(len(residue), m.end() + 60)
        before, after = residue[max(0, m.start() - 7):m.start()], residue[m.end():m.end() + 1]
        if (m.group() == 'cockpit' and before.lower() != 'session'
                and before[-1:] not in SEPARATORS and after not in SEPARATORS):
            bare.append((residue[lo:hi], 'unhandled marker cockpit'))
        else:
            findings.append((residue[lo:hi], 'unhandled marker %s' % m.group()))

# THE HOST ACCOUNT PREFIX, COUNTED AND NOT MATCHED. core/secure (hostaccount.go) reserves the
# prefix «cockpit» of the Cockpit project's own host accounts (cockpit-ws, cockpit-wsinstance).
# Seven bytes are packed among the other seven-byte strings in an order each build chooses
# (measured: «deniedcockpitpolkitd» in one build, «COPYINGcockpitpolkitd» in the next), so no
# window or neighbor rule holds. The count does: the linker stores each distinct string once,
# so the binary carries that bare lowercase word exactly once. ONE leftover bare «cockpit», not
# after «session» and not joined to a separator (/ : . _ -, which make it part of a name or a
# path), is that prefix; a second one is a finding, and so are both.
if len(bare) > 1:
    findings.extend(bare)

req = required_literals(allowed)
present = {r: any(r in run for run in runs) for r in req}
missing = [r for r, ok in present.items() if not ok]

if findings:
    print('check-community-cockpit-strings: TRACE(S) OUTSIDE THE ALLOWLIST in %s:' % binpath, file=sys.stderr)
    for window, why in findings[:40]:
        print('  %-46s …%s…' % (why, window), file=sys.stderr)
    if len(findings) > 40:
        print('  … and %d more' % (len(findings) - 40), file=sys.stderr)
    print('', file=sys.stderr)
    print('  A community artifact carries only the placeholder. A private route, a proto name,', file=sys.stderr)
    print('  an xterm chunk, an enterprise/sessioncockpit symbol or a provider mark here means', file=sys.stderr)
    print('  the cut leaked into a build that must not have it.', file=sys.stderr)
    print('  repair: keep the private surface behind `enterprise && addon_ids`; or, if this', file=sys.stderr)
    print('  literal is genuinely part of the placeholder, add it to', file=sys.stderr)
    print('  scripts/community-session-cockpit-strings.allow WITH ITS REASON.', file=sys.stderr)
    sys.exit(1)

if missing:
    print('check-community-cockpit-strings: MISSING REQUIRED LITERAL(S) in %s:' % binpath, file=sys.stderr)
    for m in missing:
        print('  %s' % m, file=sys.stderr)
    print('', file=sys.stderr)
    print('  These are the positive control. Their absence means this binary never carried the', file=sys.stderr)
    print('  501 placeholder at all, so "no unexpected trace" would have been true and empty.', file=sys.stderr)
    sys.exit(1)

judged = sum(1 for run in runs if MARKERS.search(run))
print('check-community-cockpit-strings: OK — %d run(s) with markers in %s, all covered by the '
      '%d allowed literals, AGPL placeholder exemptions and host Cockpit texts (%d bare host account '
      'prefix); all %d required literals present.'
      % (judged, binpath, len(allowed), len(bare), len(req)))
PY
