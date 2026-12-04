// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { mkdtemp, mkdir, readFile, rm, writeFile } from 'node:fs/promises'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'

const script = await readFile(new URL('./check-redirects.mjs', import.meta.url), 'utf8')
const locales = await readFile(new URL('../src/site-locales.mjs', import.meta.url), 'utf8')
const repo = fileURLToPath(new URL('../../', import.meta.url))
const L = ['es', 'zh', 'ru', 'ja', 'de', 'fr']

// The shape of public/_redirects for the retired snapshot: seven exact rules, then one splat per language.
const exact = ['', ...L.map((l) => `/${l}`)].flatMap((p) => [`${p}/2026-06  ${p || '/'}${p ? '/' : ''}  301`])
const splats = ['', ...L.map((l) => `/${l}`)].map((p) => `${p}/2026-06/*  ${p}/:splat  301`)
// The withdrawn positioning pages: one exact rule and one splat per language, to the explanation overview.
const wExact = ['', ...L.map((l) => `/${l}`)].map((p) => `${p}/explanation/positioning  ${p}/explanation/  301`)
const wSplats = ['', ...L.map((l) => `/${l}`)].map((p) => `${p}/explanation/positioning/*  ${p}/explanation/  301`)
const GOOD = [...exact, ...wExact, ...L.map((l) => `/${l}  /${l}/  301`), ...splats, ...wSplats]

/** Runs the real script against a stand-in dist/ of empty pages and the given _redirects lines. */
async function check(t, lines, { englishOnly = [] } = {}) {
  // Keep scratch on the same filesystem as the checkout, rather than shared /tmp.
  const root = await mkdtemp(join(repo, '.redirects-test-'))
  t.after(() => rm(root, { recursive: true, force: true }))
  const put = async (path, content) => {
    const target = join(root, path)
    await mkdir(dirname(target), { recursive: true })
    await writeFile(target, content)
  }
  await put('docs-site/scripts/check-redirects.mjs', script)
  await put('docs-site/src/site-locales.mjs', locales)
  for (const p of ['', ...L.map((l) => `${l}/`)]) {
    await put(`docs-site/dist/${p}index.html`, '<html></html>')
    await put(`docs-site/dist/${p}start/quickstart/index.html`, '<html></html>')
    await put(`docs-site/dist/${p}explanation/index.html`, '<html></html>')
  }
  // A generated REST page exists in English alone; its locale URLs are 301s to it (gen-redirects.mjs).
  for (const slug of englishOnly) await put(`docs-site/dist/${slug}/index.html`, '<html></html>')
  await put('docs-site/dist/_redirects', `${lines.join('\n')}\n`)
  return spawnSync(process.execPath, [join(root, 'docs-site/scripts/check-redirects.mjs')],
    { encoding: 'utf8', timeout: 10000 })
}

test('accepts a splat per language that keeps the language', async (t) => {
  const r = await check(t, GOOD)
  assert.equal(r.status, 0, r.stderr)
})

test('rejects a splat that drops the language: /es/2026-06/* to /:splat', async (t) => {
  const r = await check(t, GOOD.map((l) => (l.startsWith('/es/2026-06/*') ? '/es/2026-06/*  /:splat  301' : l)))
  assert.equal(r.status, 1, r.stdout + r.stderr)
  assert.match(r.stderr, /\/es\/2026-06\/start\/quickstart\/ .* ends on \/start\/quickstart\//)
})

test('rejects a splat that adds a language: /2026-06/* to /es/:splat', async (t) => {
  const r = await check(t, GOOD.map((l) => (l.startsWith('/2026-06/*') ? '/2026-06/*  /es/:splat  301' : l)))
  assert.equal(r.status, 1, r.stdout + r.stderr)
})

test('rejects a splat that sends one language to another: /de/2026-06/* to /fr/:splat', async (t) => {
  const r = await check(t, GOOD.map((l) => (l.startsWith('/de/2026-06/*') ? '/de/2026-06/*  /fr/:splat  301' : l)))
  assert.equal(r.status, 1, r.stdout + r.stderr)
})

test('rejects a language without its splat', async (t) => {
  const r = await check(t, GOOD.filter((l) => !l.startsWith('/es/2026-06/*')))
  assert.equal(r.status, 1, r.stdout + r.stderr)
})

test('accepts a page that only English has: its language URL may end on the English page', async (t) => {
  const generated = L.map((l) => `/${l}/reference/api/x/  /reference/api/x/  301`)
  const rules = [...generated, ...GOOD]
  const r = await check(t, rules, { englishOnly: ['reference/api/x'] })
  assert.equal(r.status, 0, r.stderr)
})

test('rejects a splat that drops the language even when other pages are English only', async (t) => {
  const generated = L.map((l) => `/${l}/reference/api/x/  /reference/api/x/  301`)
  const bad = GOOD.map((l) => (l.startsWith('/es/2026-06/*') ? '/es/2026-06/*  /:splat  301' : l))
  const r = await check(t, [...generated, ...bad], { englishOnly: ['reference/api/x'] })
  assert.equal(r.status, 1, r.stdout + r.stderr)
})

test('rejects a language without the splat for the withdrawn positioning pages', async (t) => {
  const r = await check(t, GOOD.filter((l) => !l.startsWith('/ja/explanation/positioning/*')))
  assert.equal(r.status, 1, r.stdout + r.stderr)
  assert.match(r.stderr, /\/ja\/explanation\/positioning\/.*\(withdrawn\) ends on no built page, not on \/ja\/explanation\//)
})

test('rejects a withdrawn positioning page sent to another language', async (t) => {
  const bad = GOOD.map((l) => (l.startsWith('/de/explanation/positioning/*') ? '/de/explanation/positioning/*  /explanation/  301' : l))
  const r = await check(t, bad)
  assert.equal(r.status, 1, r.stdout + r.stderr)
  assert.match(r.stderr, /\/de\/explanation\/positioning\/.*\(withdrawn\) ends on \/explanation\/, not on \/de\/explanation\//)
})

test('rejects a withdrawn positioning directory without its exact rule', async (t) => {
  const r = await check(t, GOOD.filter((l) => !l.startsWith('/explanation/positioning  ')))
  assert.equal(r.status, 1, r.stdout + r.stderr)
  assert.match(r.stderr, /\/explanation\/positioning without a trailing slash has no 301 rule/)
})
