// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// check-client-callers.mjs — does every console client method have a caller?
//
// On 2026-08-17, five C07-04 namespaces gained 97 client methods with passing contract
// tests and killed mutants, but none had a screen caller. Client coverage alone did
// not make the operations usable from the console. The the model regops review (F4)
// and `web/src/features/evals/ab-contract.test.ts:5-9` documented the same failure:
// twelve correct client functions, zero callers, all checks green.
//
// Exclude `*.test.*`: counting contract tests would certify the exact incomplete state
// this census must expose. Count source references, not reachable renders. A panel
// calling three methods reduced the count from 118 to 116 despite never being mounted
// on its tab. tsc caught that unused component, but references from dead code may pass.
// Route reachability needs another instrument. This count reports methods absent from
// all screen files and is a lower bound on debt.
// Exit: 0 current · 1 debt increases · 2 could not check.
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

// ⛔ ANCHORED TO THE LOCATION OF THE SCRIPT ITSELF, NOT TO THE `cwd` OF WHOEVER CALLS IT. With relative paths
//    this ratchet measures THE TREE FROM WHEREVER IT IS INVOKED, and the shared clone of this
//    repository is hundreds of commits behind.
//
//    Measured on 2026-08-17, and it is my own defect: calling it with the `cwd` in the shared clone it
//    answered **651 methods and 87 orphans**; from the correct worktree, **711 and 137**. A
//    ratchet that is wrong in this direction is worse than a broken one: it says «the debt FELL to 87,
//    tighten it», and tightening it would leave the gate RED FOREVER for every contributor.
//
//    It is exactly the defect I already fixed in `scripts/test-format-ratchet.sh` (C15-P7), where
//    `FORMAT_RATCHET_PKG` was relative and measured the caller's cwd. I repeated it in the next
//    script. The rule, now in two places: an instrument that measures a tree is anchored to the tree,
//    never to the working directory.
const _REPO_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const SRC_ROOT = join(_REPO_ROOT, 'web/src')
const FEATURES = join(SRC_ROOT, 'features')

// ⛔ RATCHET. It is TODAY's count, and it can only GO DOWN. Raising it requires saying in the commit which
//    new method is left without a screen and why — which is precisely the conversation that does not happen
//    on its own.
const BASE = 192

function source_files(dir, out = []) {
  let entries
  try {
    entries = readdirSync(dir)
  } catch {
    return out
  }
  for (const e of entries) {
    const p = join(dir, e)
    let st
    try {
      st = statSync(p)
    } catch {
      continue
    }
    if (st.isDirectory()) source_files(p, out)
    else if (p.endsWith('.ts') || p.endsWith('.tsx')) out.push(p)
  }
  return out
}

function clientMethods() {
  const defs = []
  for (const p of source_files(FEATURES)) {
    if (!p.endsWith('/api.ts')) continue
    const s = readFileSync(p, 'utf8')
    for (const m of s.matchAll(/export const (\w*[Aa]pi)\s*=\s*\{/g)) {
      const obj = m.group ?? m[1]
      let i = m.index + m[0].length
      let d = 1
      while (i < s.length && d > 0) {
        if (s[i] === '{') d += 1
        else if (s[i] === '}') d -= 1
        i += 1
      }
      const body = s.slice(m.index + m[0].length, i)
      for (const mm of body.matchAll(/^ {2}(\w+):\s*(?:\(|async)/gm)) {
        defs.push({ obj, met: mm[1], def: p })
      }
    }
  }
  return defs
}

const defs = clientMethods()
if (defs.length === 0) {
  console.error(
    'check-client-callers: ⛔ COULD NOT LOOK: no client methods found. ' +
      'The parser no longer recognizes `export const xApi = { … }`; a scan that ' +
      'finds nothing does NOT demonstrate a clean tree.',
  )
  process.exit(2)
}

const sources = source_files(SRC_ROOT)
  .filter((p) => !/\.test\./.test(p))
  .map((p) => {
    const text = readFileSync(p, 'utf8')
    return [p, text, importAliases(text)]
  })

// The local names a file gives a client object: `import { workspaceDashboardApi as api } from …`
// makes `api.folderSftp(…)` a call of workspaceDashboardApi.folderSftp. Matching the object's own
// name only counted such a caller as none (measured 2026-11-30: folder-connect.tsx calls both
// folderSftp methods through `api`, and both were listed with no screen calling them). An alias is
// local to the file that declares it, so it is looked for in that file alone.
function importAliases(source) {
  const aliases = new Map()
  for (const list of source.matchAll(/\bimport\s+(?:type\s+)?\{([^}]*)\}\s*from\b/g)) {
    for (const spec of list[1].matchAll(/\b(\w+)\s+as\s+(\w+)\b/g)) {
      if (!aliases.has(spec[1])) aliases.set(spec[1], [])
      aliases.get(spec[1]).push(spec[2])
    }
  }
  return aliases
}

const orphans = []
for (const { obj, met, def } of defs) {
  // ⛔ TOLERATES THE LINE BREAK, and it is not cosmetic: the idiom of this repo breaks long
  //    chains —`consoleApi\n  .rotateToken(id)`— and a pattern that demanded the dot ADJACENT counts
  //    that call as nonexistent. Measured on 2026-08-17: `consoleApi.rotateToken` has a
  //    complete caller (confirmation in danger tone + reveal dialog with copy) and this
  //    ratchet counted it as an orphan. The error goes in the PESSIMISTIC direction —it inflates the debt—,
  //    which is the less dangerous of the two, but it is still a false number.
  const pat = new RegExp(`\\b${obj}\\s*\\.\\s*${met}\\b`)
  const aliased = (s, aliases) =>
    (aliases.get(obj) ?? []).some((name) =>
      new RegExp(`\\b${name}\\s*\\.\\s*${met}\\b`).test(s),
    )
  const found = sources.some(
    ([p, s, aliases]) => p !== def && (pat.test(s) || aliased(s, aliases)),
  )
  if (!found) orphans.push(`${obj}.${met}  (${def.slice(_REPO_ROOT.length + 1)})`)
}

const n = orphans.length
console.log(
  `check-client-callers: ${defs.length} client method(s) · ${n} with no screen calling them (baseline ${BASE})`,
)

// ⛔ `--list` is NOT a convenience. Until now the list was only printed when the debt ROSE, that
//    is: the instrument showed the detail to whoever makes it worse and hid it from whoever comes to
//    bring it down. Whoever wants to pay down debt needs to know WHICH, and was forced to reimplement the
//    sweep on their own to find out — which is the way the two measurements drift apart.
//    It is the same rule the development repository applied to itself this morning with its web-fidelity lint: a
//    gate should only charge you for what you can fix, and to fix it you have to be able to see it.
if (process.argv.includes('--list')) {
  const byNamespace = new Map()
  for (const h of orphans) {
    const ns = h.split('.')[0]
    if (!byNamespace.has(ns)) byNamespace.set(ns, [])
    byNamespace.get(ns).push(h)
  }
  for (const [ns, names] of [...byNamespace].sort((a, b) => b[1].length - a[1].length)) {
    console.log(`\n  ${ns}  (${names.length})`)
    for (const h of names) console.log(`    ${h.split('  ')[0]}`)
  }
  console.log('')
}

// `--list` is an INVENTORY, not a verdict: it exits here, before the ratchet. I learned it
// by breaking the battery — when the baseline was put in front, `--list` began to require it and to
// exit 1 on a decoy whose orphans vary per case. A mode that exists to
// SHOW what is there cannot depend on a baseline that describes what is accepted.
if (process.argv.includes('--list')) process.exit(0)

// ⛔ THE AUTHORITY IS THE LIST, NOT THE NUMBER. `BASE` stays below for continuity of the
// message, but what decides is the SET. A total allows SUBSTITUTION: a branch
// can add two orphans and remove two others and the counter does not move while the
// set has changed entirely. Measured on 2026-08-18 integrating #856 — the real delta
// (`complianceApi.aimsPack`, `complianceApi.fedrampPack`) had to be computed BY HAND
// comparing the complete lists of two trees, because the gate only knew how to say 102>100.
//
// Fail-closed: without a baseline file this is not «clean», it is COULD NOT LOOK (2).
const BASELINE_PATH = new URL('./client-callers-baseline.txt', import.meta.url)
// A Community client method whose only screens are placed above Community has a caller here and
// none in the Community export, which ships no such screen. Its baseline line says so:
// `above-community: <object>.<method>`. The absence of that caller is sanctioned only in an export
// tree (the generated .olivares-public-export marker, as for the other curated-out inputs); in
// this tree the name must still have a caller, or it is debt and belongs with the plain names.
const ABOVE_COMMUNITY = 'above-community:'
const PUBLIC_EXPORT = existsSync(join(_REPO_ROOT, '.olivares-public-export'))
let baseline
let aboveCommunity
try {
  const lines = readFileSync(BASELINE_PATH, 'utf8')
    .split('\n')
    .map((x) => x.trim())
    .filter((x) => x && !x.startsWith('#'))
  baseline = new Set(lines.filter((x) => !x.startsWith(ABOVE_COMMUNITY)))
  aboveCommunity = new Set(
    lines.filter((x) => x.startsWith(ABOVE_COMMUNITY)).map((x) => x.slice(ABOVE_COMMUNITY.length).trim()),
  )
} catch (e) {
  console.error(
    'check-client-callers: ⛔ COULD NOT LOOK: cannot read scripts/client-callers-baseline.txt. ' +
      'Without the list, claiming there are no new names would be vacuously true. ' + String(e.message ?? e),
  )
  process.exit(2)
}

const orphanNames = orphans.map((h) => h.split('  ')[0])
const defined = new Set(defs.map(({ obj, met }) => `${obj}.${met}`))
const staleAbove = [...aboveCommunity].filter((x) => !defined.has(x)).sort()
const uncalledAbove = PUBLIC_EXPORT ? [] : [...aboveCommunity].filter((x) => orphanNames.includes(x)).sort()
if (staleAbove.length > 0 || uncalledAbove.length > 0) {
  console.error('')
  for (const x of staleAbove) console.error(`  ⛔ above-community name this tree does not define: ${x}`)
  for (const x of uncalledAbove) console.error(`  ⛔ above-community name no screen of this tree calls: ${x}`)
  console.error('')
  console.error(
    'check-client-callers: ⛔ an above-community line of scripts/client-callers-baseline.txt is wrong. ' +
      'It names a Community method that screens placed above Community call: remove a name this tree ' +
      'no longer defines, and move a name nothing calls to the plain names, with the reason.',
  )
  process.exit(1)
}
const added = orphanNames.filter((x) => !baseline.has(x) && !aboveCommunity.has(x)).sort()
// In an export, a plain name the tree does not define is a client the export curated out with its
// screens: it is not resolved, and the development tree's count is not this tree's to lower.
const resolved = [...baseline]
  .filter((x) => !orphanNames.includes(x) && (defined.has(x) || !PUBLIC_EXPORT))
  .sort()

if (added.length > 0) {
  console.error('')
  for (const x of added) console.error(`  ⛔ NEW with no caller: ${x}`)
  console.error('')
  console.error(
    `check-client-callers: ⛔ ${added.length} NEW client method(s) without a screen calling them ` +
      `(the baseline has ${baseline.size}). A client without a caller passes all its ` +
      'contract tests but does NOT make the operation available from the console as required. Wire up the ' +
      'screen, or add the name to scripts/client-callers-baseline.txt and STATE in the commit what ' +
      'remains unavailable and why. Names are listed individually because a count cannot identify them.',
  )
  process.exit(1)
}

if (resolved.length > 0) {
  console.log('')
  for (const x of resolved) console.log(`  ✔ now has a caller: ${x}`)
  console.log(
    `check-client-callers: ✔ ${resolved.length} resolved — remove them from ` +
      'scripts/client-callers-baseline.txt IN THIS COMMIT: a ratchet that is not tightened is not ' +
      'a ratchet.',
  )
}

if (n > BASE) {
  console.error('')
  for (const h of orphans.slice(0, 40)) console.error(`  no caller: ${h}`)
  if (n > 40) console.error(`  … and ${n - 40} more`)
  console.error('')
  console.error(
    `check-client-callers: ⛔ debt INCREASED (${n} > ${BASE}) — a client method was added without a ` +
      'screen calling it. A client without a caller passes all its contract tests but does NOT ' +
      'make the operation available from the console as required. Wire up the screen, ' +
      'or increase the baseline and STATE in the commit what remains unavailable and why.',
  )
  process.exit(1)
}

if (n < BASE && !PUBLIC_EXPORT) {
  console.log(
    `check-client-callers: ✔ debt DECREASED — the baseline can be reduced to ${n}. ` +
      'Lower it in this commit so the ratchet keeps enforcing the measured baseline.',
  )
}
process.exit(0)
