// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Battery of red cases for check-client-callers.mjs.
//
// ⛔ WHY IT EXISTS, and I write it after finding TWO defects in the ratchet in a single day:
//
//   1. It measured the tree of the CALLER'S `cwd`, not its own: from the shared clone it answered
//      «651 methods and 87 orphans» and from the worktree «711 and 137». A ratchet that errs
//      DOWNWARD says «tighten the baseline» and leaves it red forever.
//   2. It was BLIND to split calls. This repo's idiom breaks long chains
//      —`consoleApi\n  .rotateToken(id)`— and the pattern demanded the dot adjacent, so it counted
//      as an orphan a method with a complete caller. Five of the 110 were.
//
//   A battery that counted FINDINGS would have seen neither: the first changes the
//   total and so does the second, and a total that adds up by chance says nothing. That is why here
//   the EXACT SET of orphans is asserted, never its cardinality.
//
// ⚠ NO BACK DOOR. The ratchet is anchored to the location of its own file, so the
//   battery COPIES it into the decoy tree and runs it there without touching it. No
//   test parameter is added to it: a gate with a door for its own battery has a door.
//
// Run: node scripts/check-client-callers.selftest.mjs   (a line of ci/kept-checks.txt)
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const GATE = path.join(HERE, 'check-client-callers.mjs')

/** Builds a decoy tree with the ratchet inside and returns its root. */
function decoyTree({ patchGuard } = {}) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'callers-'))
  const feat = path.join(root, 'web', 'src', 'features', 'demo')
  fs.mkdirSync(feat, { recursive: true })
  fs.mkdirSync(path.join(root, 'scripts'), { recursive: true })

  let gate = fs.readFileSync(GATE, 'utf8')
  if (patchGuard) gate = patchGuard(gate)
  fs.writeFileSync(path.join(root, 'scripts', 'check-client-callers.mjs'), gate)
  // The baseline travels WITH the decoy. The gate requires it and exits 2 if it is missing —that is
  // deliberate, «could not look» is not a clean tree— so a fixture without it
  // would measure the wrong failure. It carries the two orphans that this very decoy fabricates,
  // so that the `--list` cases keep seeing their output and their exit code 0.
  fs.writeFileSync(
    path.join(root, 'scripts', 'client-callers-baseline.txt'),
    'demoApi.orphan\ndemoApi.onlyInTest\n',
  )

  // Four methods, one for each form that matters.
  fs.writeFileSync(
    path.join(feat, 'api.ts'),
    [
      'export const demoApi = {',
      '  adjacent: () => http.get(`/a`),',
      '  split: () => http.get(`/b`),',
      '  orphan: () => http.get(`/c`),',
      '  onlyInTest: () => http.get(`/d`),',
      '}',
      '',
    ].join('\n'),
  )
  // The screen calls two: one adjacent and one SPLIT, which is the real idiom of the repo.
  fs.writeFileSync(
    path.join(feat, 'view.tsx'),
    [
      "import { demoApi } from './api'",
      'export function View() {',
      '  demoApi.adjacent()',
      '  demoApi',
      '    .split()',
      '  return null',
      '}',
      '',
    ].join('\n'),
  )
  // And a CONTRACT TEST touches the fourth: it does not count as a caller, on purpose.
  fs.writeFileSync(
    path.join(feat, 'demo.test.ts'),
    ["import { demoApi } from './api'", 'demoApi.onlyInTest()', ''].join('\n'),
  )
  return root
}

function orphans(root, cwd) {
  const output = execFileSync(
    process.execPath,
    [path.join(root, 'scripts', 'check-client-callers.mjs'), '--list'],
    { cwd, encoding: 'utf8' },
  )
  return new Set(
    output
      .split('\n')
      .map((l) => l.trim())
      .filter((l) => l.startsWith('demoApi.')),
  )
}

let failures = 0
function check(name, actual, expected) {
  const a = [...actual].sort().join(' ')
  const b = [...expected].sort().join(' ')
  if (a === b) {
    console.log(`  ok    ${name}`)
  } else {
    failures += 1
    console.error(`  FAIL  ${name}\n        got: [${a}]\n        expected: [${b}]`)
  }
}

const EXPECTED = new Set(['demoApi.orphan', 'demoApi.onlyInTest'])

// 1) The base case: an ADJACENT caller and a SPLIT one count; the orphan and the one that only a
//    contract test touches, do not.
{
  const root = decoyTree()
  check(
    'a caller split across two lines COUNTS as a caller',
    orphans(root, root),
    EXPECTED,
  )
  // 2) The anchoring: the answer CANNOT depend on the cwd from which it is invoked.
  check(
    'the result does not change with the caller working directory',
    orphans(root, os.tmpdir()),
    EXPECTED,
  )
  fs.rmSync(root, { recursive: true, force: true })
}

// 3) THE MUTANT that proves that tolerance of the line break is LOAD-BEARING: with the dot required
//    adjacent, `split` reappears as an orphan. If this clause stopped working, this case
//    would turn green and we would see it here.
{
  const root = decoyTree({
    patchGuard: (s) =>
      s.replace(
        'const pat = new RegExp(`\\\\b${obj}\\\\s*\\\\.\\\\s*${met}\\\\b`)',
        'const pat = new RegExp(`\\\\b${obj}\\\\.${met}\\\\b`)',
      ),
  })
  const actual = orphans(root, root)
  check(
    'the adjacent-dot MUTANT misses the split caller again',
    actual,
    new Set([...EXPECTED, 'demoApi.split']),
  )
  fs.rmSync(root, { recursive: true, force: true })
}

// 4) And exit 2 when the parser stops recognizing the client's form: not having been able to
//    look is NEVER a clean tree.
{
  const root = decoyTree()
  fs.writeFileSync(
    path.join(root, 'web', 'src', 'features', 'demo', 'api.ts'),
    'export const demoApi = new Map()\n',
  )
  let code = 0
  try {
    execFileSync(
      process.execPath,
      [path.join(root, 'scripts', 'check-client-callers.mjs')],
      { cwd: root, encoding: 'utf8', stdio: 'pipe' },
    )
  } catch (e) {
    code = e.status
  }
  if (code === 2) console.log('  ok    zero recognized methods exits 2, not 0')
  else {
    failures += 1
    console.error(`  FAIL  zero recognized methods exited ${code}; expected 2`)
  }
  fs.rmSync(root, { recursive: true, force: true })
}

// 5) A caller through an import ALIAS counts, in the file that declares the alias and only there:
//    `import { demoApi as client }` makes `client.orphan()` a call of demoApi.orphan, and another
//    file's alias of the same local name for a different object calls nothing of demoApi.
{
  const root = decoyTree()
  const feat = path.join(root, 'web', 'src', 'features', 'demo')
  fs.writeFileSync(
    path.join(feat, 'aliased.tsx'),
    [
      "import {",
      "  demoApi as client,",
      "} from './api'",
      'export function Aliased() {',
      '  client',
      '    .orphan()',
      '  return null',
      '}',
      '',
    ].join('\n'),
  )
  fs.writeFileSync(
    path.join(feat, 'other.tsx'),
    [
      "import { otherApi as client } from './other-api'",
      'export function Other() {',
      '  client.onlyInTest()',
      '  return null',
      '}',
      '',
    ].join('\n'),
  )
  check(
    'a caller through an import alias COUNTS, in its own file only',
    orphans(root, root),
    new Set(['demoApi.onlyInTest']),
  )
  fs.rmSync(root, { recursive: true, force: true })
}

// 6) A comment line of the baseline is not a name: it is never reported as resolved, and the
//    names under it still hold the debt they held.
{
  const root = decoyTree()
  fs.writeFileSync(
    path.join(root, 'scripts', 'client-callers-baseline.txt'),
    '# accepted debt, with its reason\ndemoApi.orphan\n\n# another section\ndemoApi.onlyInTest\n',
  )
  let code = 0
  let output = ''
  try {
    output = execFileSync(
      process.execPath,
      [path.join(root, 'scripts', 'check-client-callers.mjs')],
      { cwd: root, encoding: 'utf8', stdio: 'pipe' },
    )
  } catch (e) {
    code = e.status
    output = String(e.stdout) + String(e.stderr)
  }
  if (code === 0 && !output.includes('now has a caller')) {
    console.log('  ok    comment lines of the baseline are not names')
  } else {
    failures += 1
    console.error(`  FAIL  baseline comments: exit ${code}\n${output}`)
  }
  fs.rmSync(root, { recursive: true, force: true })
}

// 7) An `above-community:` line: a Community method whose screens are placed above Community. Its
//    missing caller is accepted only in an export tree (the .olivares-public-export marker); in
//    the development tree it must have a caller, and in either tree it must name a method the tree defines.
{
  const run = (root) => {
    try {
      const out = execFileSync(
        process.execPath,
        [path.join(root, 'scripts', 'check-client-callers.mjs')],
        { cwd: root, encoding: 'utf8', stdio: 'pipe' },
      )
      return { code: 0, out }
    } catch (e) {
      return { code: e.status, out: String(e.stdout) + String(e.stderr) }
    }
  }
  const tree = ({ line, dropScreen, marker }) => {
    const root = decoyTree()
    fs.writeFileSync(
      path.join(root, 'scripts', 'client-callers-baseline.txt'),
      `demoApi.orphan\ndemoApi.onlyInTest\n${line}\n`,
    )
    if (dropScreen) fs.rmSync(path.join(root, 'web', 'src', 'features', 'demo', 'view.tsx'))
    if (marker) fs.writeFileSync(path.join(root, '.olivares-public-export'), 'olivares-public-export-marker v1\n')
    return root
  }
  const cases = [
    ['development tree, called: accepted', { line: 'above-community: demoApi.split', dropScreen: false, marker: false }, 0, ''],
    // Dropping the screen orphans `adjacent` too: it is plain debt here, so the case isolates `split`.
    ['export, uncalled: accepted', { line: 'above-community: demoApi.split\ndemoApi.adjacent', dropScreen: true, marker: true }, 0, ''],
    ['development tree, uncalled: refused', { line: 'above-community: demoApi.split', dropScreen: true, marker: false }, 1,
      'no screen of this tree calls: demoApi.split'],
    ['a name the tree does not define: refused', { line: 'above-community: demoApi.gone', dropScreen: false, marker: true }, 1,
      'this tree does not define: demoApi.gone'],
    ['a plain name stays debt, not an above-community one', { line: '', dropScreen: true, marker: true }, 1,
      'NEW with no caller: demoApi.adjacent'],
  ]
  for (const [name, spec, code, needle] of cases) {
    const root = tree(spec)
    const got = run(root)
    if (got.code === code && got.out.includes(needle)) console.log(`  ok    above-community line, ${name}`)
    else {
      failures += 1
      console.error(`  FAIL  above-community line, ${name}: exit ${got.code}\n${got.out}`)
    }
    fs.rmSync(root, { recursive: true, force: true })
  }
}

if (failures > 0) {
  console.error(`check-client-callers --self-test: ${failures} failing case(s)`)
  process.exit(1)
}
console.log('check-client-callers --self-test: OK — 11 cases')
