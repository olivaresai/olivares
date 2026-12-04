// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// apply-font-display: makes the `display: 'optional'` that astro.config.mjs declares take EFFECT.
//
// ⛔ WHY THIS IS NEEDED, and it is not a preference: the Astro option is declared and is NOT
// APPLIED. Measured on 2026-09-01 on Astro 6.4.4, in three steps, each one checkable:
//
//   1. `@fontsource-variable/inter/index.css` declares `font-display: swap` (7 times).
//   2. `unifont/dist/index.mjs:9` maps that CSS `font-display` to the face's `display` field.
//   3. `astro/dist/assets/fonts/core/collect-component-data.js:19` composes
//      `display: data.display ?? family.display`.
//
// ⇒ The `swap` that comes from the PACKAGE always beats the `display` the USER sets. And the
// comment on line 18 of that same file literally says *"User settings override the generated font
// settings"*, so the code does the opposite of what it declares. Also verified against the
// artifact: with `display: 'optional'` set on all three families and the font cache deleted,
// the build still emitted `font-display:swap` 19 times per page.
//
// `display: 'optional'` stays in the configuration ON PURPOSE: it is the correct declaration
// of the intent, and the day Astro fixes the precedence this step becomes a harmless no-op.
//
// WHAT IT FIXES, measured with Chromium on the locally served dist and the regime pinned by CDP:
//
//   route                         swap (before)  optional (after)
//   /start/quickstart/            0.1552 x5      0.0000 x5
//   /how-to/troubleshooting/      0.1344         0.0000
//   /start/what-is-olivares-ai/   0.1160         0.0000
//   /explanation/work-plane/      0.0988         0.0001
//
// And the obvious alternative is REFUTED: preloading the three critical faces leaves CLS at 0.1552
// (one run came out worse, 0.4288) and combined it doubles LCP. It is not preload: it is `optional`.
//
// THREE ANSWERS by exit code: 0 applied · 1 not applied where it should have been · 2 cannot look.

import { readdir, readFile, writeFile } from 'node:fs/promises'
import { existsSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import path from 'node:path'

const DIST = fileURLToPath(new URL('../dist', import.meta.url))
const FROM = /font-display:\s*swap/g
const TO = 'font-display:optional'

async function htmlFiles(dir, acc = []) {
  for (const e of await readdir(dir, { withFileTypes: true })) {
    const full = path.join(dir, e.name)
    if (e.isDirectory()) await htmlFiles(full, acc)
    else if (e.name.endsWith('.html') || e.name.endsWith('.css')) acc.push(full)
  }
  return acc
}

if (!existsSync(DIST)) {
  console.error('font-display: CANNOT LOOK — dist/ does not exist. Run `astro build` first.')
  process.exit(2)
}

const files = await htmlFiles(DIST)
if (files.length === 0) {
  console.error('font-display: CANNOT LOOK — dist/ contains no HTML or CSS.')
  process.exit(2)
}

let touched = 0
let replacements = 0
for (const f of files) {
  const before = await readFile(f, 'utf8')
  if (!FROM.test(before)) { FROM.lastIndex = 0; continue }
  FROM.lastIndex = 0
  const after = before.replace(FROM, TO)
  const n = (before.match(FROM) ?? []).length
  FROM.lastIndex = 0
  await writeFile(f, after)
  touched++
  replacements += n
}

// CONTROL: after the pass, not a single one may remain. If one does, the step did not do its job and
// saying «applied» would be the same class of defect this step came to fix.
const remaining = []
for (const f of files) {
  const t = await readFile(f, 'utf8')
  if (/font-display:\s*swap/.test(t)) remaining.push(path.relative(DIST, f))
}
if (remaining.length) {
  console.error(`✗ font-display: ${remaining.length} file(s) still contain \`swap\` after applying.`)
  for (const r of remaining.slice(0, 5)) console.error(`  - ${r}`)
  process.exit(1)
}

if (replacements === 0) {
  // Not a failure: this is what will happen the day Astro honors `display` in the configuration.
  console.log('✓ font-display: nothing to do — the build already emits `optional` (Astro honored the configuration).')
  process.exit(0)
}
console.log(`✓ font-display: optional applied — ${replacements} declaration(s) in ${touched} file(s); zero \`swap\` remaining.`)
process.exit(0)
