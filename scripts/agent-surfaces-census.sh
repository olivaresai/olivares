#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# agent-surfaces-census.sh — AGT-01: what the 19 surfaces of the Anthropic/Codex pattern give TODAY.
#
# ⛔ WHY A SCRIPT AND NOT A DOCUMENT. The row asks for a census, and a hand-written census ages
#    while still looking current — the lesson this repository ratified today as a convention («a number
#    describes the size of a problem; only a list identifies it»). This is re-derived from the code
#    on every run, so the AGT-01 answer cannot go stale without it showing.
#
# ⚠ IT IS A PARSE, AND SAYS SO. It reads the `sdk.Descriptor{…}` block of each connector and resolves the
#    constants of its configuration keys. It does not run the binary. Two limits measured while
#    writing it, and both matter:
#
#    1. A `Title:` searched for in the WHOLE FILE returns the first one that appears, which is often
#       the text of a message and not the descriptor's: `claude` came out as «Agent SDK permission
#       mode» instead of «Claude Code (OTEL + hooks)». That is why the search is bounded to the block.
#    2. Configuration keys are declared as CONSTANTS (`{Key: cfgEnableGRPC}`), so a sweep
#       by literals counts ZERO and concludes the connector configures nothing. They are resolved
#       against the package's own `const x = "…"`.
#
# Output: one row per surface · rc 0 · 2 COULD NOT LOOK.
set -uo pipefail
ROOT="${OLIVARES_CLONE:-$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd -P)}"
cd "$ROOT/connectors" 2>/dev/null || {
	echo "agent-surfaces-census: ⛔ COULD NOT LOOK: $ROOT/connectors does not exist" >&2
	exit 2
}

python3 - "$@" <<'PY'
import re, glob, sys, os

# This list deliberately covers coding-agent surfaces, not all ~140 connector directories.
# The guard below keeps that scope aligned with the provider tiers. Promoted Grok
# Build/xAI to TIER 1 on 2026-08-17, but the census reported zero for a day even though
# `connectors/grok` already existed as “Grok Build (governance)”, TypeSource. A census
# that misses a first-class provider measures its own stale list rather than the pattern.
SUP = ['agentsmd','claude','claude-api','claude-apps-gateway','claude-batch','claude-compliance',
       'claude-config','claude-console','claude-managed-agents','claude-projects','claude-routines',
       'claude-wif','codex','codex-managed-config','cowork','cowork-analytics','grok','managedsettings',
       'mcp','mcpb','xai']

# Guard: the census follows the canonical tier table. If a provider reaches TIER 1
# without entering SUP, fail explicitly rather than repeat the Grok Build omission.
# An unreadable tier table returns 2 (could not check), never 0.
_canon = os.path.join(os.path.dirname(os.getcwd()), 'docs', 'ai-context', 'CANON-OPERATIVO.md')
try:
    _txt = open(_canon, encoding='utf8').read()
except OSError as e:
    print(f'agent-surfaces-census: ⛔ COULD NOT LOOK: could not read the canonical reference ({e})', file=sys.stderr)
    raise SystemExit(2)
_row = [l for l in _txt.split('\n') if l.startswith('| **1** |')]
if len(_row) != 1:
    print(f'agent-surfaces-census: ⛔ COULD NOT LOOK: the TIER 1 row in the canonical reference appears '
          f'{len(_row)} times; expected 1', file=sys.stderr)
    raise SystemExit(2)
# Each bold group is ONE provider; it is enough that ONE of its words matches the prefix of a
# surface. «Anthropic / Claude» is covered by `claude`; «Grok Build / xAI», by `grok` or `xai`.
# Cell 2 is the providers cell; cell 1 is the tier number, which is also in bold —
# I learned that the hard way: the first version claimed «the canon puts ['1'] in TIER 1».
_cells = _row[0].split('|')
if len(_cells) < 4:
    print('agent-surfaces-census: ⛔ COULD NOT LOOK: the TIER 1 row does not have three cells',
          file=sys.stderr)
    raise SystemExit(2)
_groups = re.findall(r'\*\*([^*]+)\*\*', _cells[2])
if not _groups:
    print('agent-surfaces-census: ⛔ COULD NOT LOOK: the TIER 1 row has no providers in bold',
          file=sys.stderr)
    raise SystemExit(2)
_sin = []
for _g in _groups:
    _words = [w for w in re.findall(r'[a-z0-9]+', _g.lower()) if len(w) >= 3]
    if not any(sup.split('-')[0] == w or sup == w for w in _words for sup in SUP):
        _sin.append(_g.strip())
if _sin:
    print(f'agent-surfaces-census: ⛔ the canonical reference places {_sin} in TIER 1, but the census has no '
          f'surface for them — extend SUP or correct the canonical reference', file=sys.stderr)
    raise SystemExit(1)

missing_inputs = [s for s in SUP if not os.path.isdir(s)]
if missing_inputs:
    print(f'agent-surfaces-census: ⛔ COULD NOT LOOK: missing {missing_inputs}', file=sys.stderr)
    raise SystemExit(2)

rows = []
for s in SUP:
    txt = ''
    for f in glob.glob(f'{s}/**/*.go', recursive=True):
        if f.endswith('_test.go'):
            continue
        txt += open(f, encoding='utf8', errors='replace').read() + '\n'
    consts = dict(re.findall(r'^\s*(\w+)\s*=\s*"([^"]*)"', txt, re.M))
    block = ''
    m = re.search(r'sdk\.Descriptor\{(.*?)\n\t\}', txt, re.S)
    if m:
        block = m.group(1)
    title = (re.search(r'Title:\s*"([^"]*)"', block) or [None, ''])[1]
    kind = (re.search(r'Type:\s*sdk\.(\w+)', block) or [None, ''])[1]
    keys = sorted({consts.get(k, k.strip('"'))
                     for k in re.findall(r'\{Key:\s*(\w+|"[^"]*")', txt)})
    rows.append((s, kind, title, keys))

# POSITIVE CONTROL: if NO surface declares a title, the parse measured nothing — a census of
# nineteen empty rows reads as «they configure nothing» instead of «I could not read it».
if not any(t for _, _, t, _ in rows):
    print(f'agent-surfaces-census: ⛔ COULD NOT LOOK: no titles read across {len(rows)} '
          f'surfaces', file=sys.stderr)
    raise SystemExit(2)

print(f'agent-surfaces-census: {len(rows)} surfaces in the pattern · '
      f'{sum(len(k) for _, _, _, k in rows)} declared configuration fields')
print()
print(f"  {'surface':24} {'type':11} {'cfg':>3}  title")
for s, t, ti, ks in rows:
    print(f'  {s:24} {t:11} {len(ks):3}  {ti[:56]}')
if '--fields' in sys.argv:
    print()
    for s, _, _, ks in rows:
        if ks:
            print(f'  {s}:')
            for k in ks:
                print(f'    {k}')
PY
