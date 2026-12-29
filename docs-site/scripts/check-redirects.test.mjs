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
const genScript = await readFile(new URL('./gen-redirects.mjs', import.meta.url), 'utf8')
const locales = await readFile(new URL('../src/site-locales.mjs', import.meta.url), 'utf8')
const repo = fileURLToPath(new URL('../../', import.meta.url))
const L = ['es', 'zh', 'ru', 'ja', 'de', 'fr']
const ALL_LOCS = ['', ...L]

function extractPairs(src, varName, fileName) {
  const m = src.match(new RegExp(`const ${varName} = \\[([\\s\\S]*?)\\n\\]`))
  assert.ok(m, `missing ${varName} in ${fileName}`)
  return [...m[1].matchAll(/\['([^']+)',\s*'([^']+)'\]/g)].map((x) => [x[1], x[2]])
}

const isApiSlug = (slug) => slug === 'reference/api' || slug.startsWith('reference/api/')
  || slug === 'reference/api-beta' || slug.startsWith('reference/api-beta/')

const WITHHELD_PAIRS = extractPairs(script, 'WITHHELD_FALLBACKS', 'check-redirects.mjs')
const RETIRED_API_PAIRS = extractPairs(script, 'RETIRED_API_FALLBACKS', 'check-redirects.mjs')
const ALL_FALLBACK_TARGETS = [...new Set([...WITHHELD_PAIRS, ...RETIRED_API_PAIRS].map(([, dst]) => dst))]

const fallbackRules = (pairs) => pairs.flatMap(([oldSlug, targetSlug]) => ALL_LOCS.map((loc) => {
  const p = loc ? `/${loc}` : ''
  const dst = isApiSlug(targetSlug) ? `/${targetSlug}/` : `${p}/${targetSlug}/`
  return `${p}/${oldSlug}/  ${dst}  301`
}))

// The shape of public/_redirects: exact rules (retired snapshot, withdrawn positioning, locale roots,
// withheld fallbacks, retired API fallbacks) first, then splats (API locales, snapshot, positioning).
const exact = ALL_LOCS.map((l) => {
  const p = l ? `/${l}` : ''
  return `${p}/2026-06  ${p || '/'}${p ? '/' : ''}  301`
})
const splats = ALL_LOCS.map((l) => {
  const p = l ? `/${l}` : ''
  return `${p}/2026-06/*  ${p}/:splat  301`
})
const wExact = ALL_LOCS.map((l) => {
  const p = l ? `/${l}` : ''
  return `${p}/explanation/positioning  ${p}/explanation/  301`
})
const wSplats = ALL_LOCS.map((l) => {
  const p = l ? `/${l}` : ''
  return `${p}/explanation/positioning/*  ${p}/explanation/  301`
})
const shortAddresses = ALL_LOCS.flatMap((l) => {
  const p = l ? `/${l}` : ''
  return ['', '/'].map((end) => `${p}/editions${end}  ${p}/explanation/open-core-and-licensing/  301`)
})
const apiSplats = [
  ...L.map((l) => `/${l}/reference/api/*  /reference/api/:splat  301`),
  ...L.map((l) => `/${l}/reference/api-beta/*  /reference/api-beta/:splat  301`),
]
const GOOD = [
  ...exact,
  ...wExact,
  ...shortAddresses,
  ...L.map((l) => `/${l}  /${l}/  301`),
  ...fallbackRules(WITHHELD_PAIRS),
  ...fallbackRules(RETIRED_API_PAIRS),
  ...apiSplats,
  ...splats,
  ...wSplats,
]

/** Runs the real script against a stand-in dist/ of empty pages and the given _redirects lines. */
async function check(t, lines, { englishOnly = [], omitTargets = [] } = {}) {
  // Keep scratch on the same filesystem as the checkout, rather than shared /tmp.
  const root = await mkdtemp(join(repo, '.redirects-test-'))
  t.after(() => rm(root, { recursive: true, force: true }))
  const put = async (path, content) => {
    const target = join(root, path)
    await mkdir(dirname(target), { recursive: true })
    await writeFile(target, content)
  }
  const omitted = new Set(omitTargets)
  await put('docs-site/scripts/check-redirects.mjs', script)
  await put('docs-site/src/site-locales.mjs', locales)
  for (const p of ['', ...L.map((l) => `${l}/`)]) {
    await put(`docs-site/dist/${p}index.html`, '<html></html>')
    await put(`docs-site/dist/${p}start/quickstart/index.html`, '<html></html>')
    await put(`docs-site/dist/${p}explanation/index.html`, '<html></html>')
    await put(`docs-site/dist/${p}explanation/open-core-and-licensing/index.html`, '<html></html>')
  }
  for (const target of ALL_FALLBACK_TARGETS) {
    if (omitted.has(target)) continue
    if (isApiSlug(target)) {
      await put(`docs-site/dist/${target}/index.html`, '<html></html>')
    } else {
      for (const p of ['', ...L.map((l) => `${l}/`)]) {
        await put(`docs-site/dist/${p}${target}/index.html`, '<html></html>')
      }
    }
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
  assert.match(r.stderr, /\/es\/2026-06\/explanation\/ \(retired snapshot\) ends on \/explanation\/, not on \/es\/explanation\//)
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

test('rejects a short address that answers 404 without its trailing slash', async (t) => {
  const r = await check(t, GOOD.filter((l) => !l.startsWith('/editions  ')))
  assert.equal(r.status, 1)
  assert.match(r.stderr, /\/editions \(short address\) ends on no built page/)
})

test('rejects a short address sent to another language', async (t) => {
  const bad = GOOD.map((l) => (l.startsWith('/de/editions/  ') ? '/de/editions/  /explanation/open-core-and-licensing/  301' : l))
  const r = await check(t, bad)
  assert.equal(r.status, 1)
  assert.match(r.stderr, /\/de\/editions\/ \(short address\) ends on \/explanation\/open-core-and-licensing\/, not on \/de\//)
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

test('gen-redirects.mjs and check-redirects.mjs declare identical WITHHELD_FALLBACKS', () => {
  const genList = extractPairs(genScript, 'WITHHELD_FALLBACKS', 'gen-redirects.mjs').map(([s, d]) => `${s}->${d}`)
  const chkList = WITHHELD_PAIRS.map(([s, d]) => `${s}->${d}`)
  assert.ok(genList.length >= 48, `expected at least 48 withheld fallbacks, got ${genList.length}`)
  assert.deepEqual(genList, chkList)
  assert.ok(genList.includes('how-to/claude-code-enterprise-otel->how-to/connectors/otel-genai'))
})

test('rejects a missing withheld fallback rule', async (t) => {
  const withoutOtel = GOOD.filter((l) => !l.startsWith('/how-to/claude-code-enterprise-otel/  '))
  const r = await check(t, withoutOtel)
  assert.equal(r.status, 1, r.stdout + r.stderr)
  assert.match(r.stderr, /\/how-to\/claude-code-enterprise-otel\/ \(withheld\) should 301 to \/how-to\/connectors\/otel-genai\//)
})

test('rejects a withheld fallback whose target page is missing (with or without its rule)', async (t) => {
  const withRule = await check(t, GOOD, { omitTargets: ['how-to/connectors/otel-genai'] })
  assert.equal(withRule.status, 1, withRule.stdout + withRule.stderr)
  assert.match(withRule.stderr, /\/how-to\/claude-code-enterprise-otel\/ \(withheld\) targets \/how-to\/connectors\/otel-genai\/, which is not a built page/)

  const withoutRule = await check(
    t,
    GOOD.filter((l) => !l.includes('/how-to/connectors/otel-genai/')),
    { omitTargets: ['how-to/connectors/otel-genai'] },
  )
  assert.equal(withoutRule.status, 1, withoutRule.stdout + withoutRule.stderr)
  assert.match(withoutRule.stderr, /\/how-to\/claude-code-enterprise-otel\/ \(withheld\) targets \/how-to\/connectors\/otel-genai\/, which is not a built page/)
})

test('gen-redirects.mjs and check-redirects.mjs declare identical RETIRED_API_FALLBACKS', () => {
  const genList = extractPairs(genScript, 'RETIRED_API_FALLBACKS', 'gen-redirects.mjs').map(([s, d]) => `${s}->${d}`)
  const chkList = RETIRED_API_PAIRS.map(([s, d]) => `${s}->${d}`)
  assert.ok(genList.length >= 58, `expected at least 58 retired API fallbacks, got ${genList.length}`)
  assert.deepEqual(genList, chkList)
  assert.ok(genList.includes(
    'reference/api-beta/operations/v1mgovernanceapprovalsiddecisions/post->reference/api/operations/v1mgovernanceapprovalsiddecisions/post',
  ))
  assert.ok(genList.includes(
    'reference/api-beta/operations/v1msessionsworkspacesreffilesmove->reference/api/operations/v1msessionsworkspacesreffilesmove',
  ))
  assert.ok(genList.includes(
    'reference/api-beta/operations/v1maccessmapdrift->reference/modules/overview',
  ))
})

test('rejects a missing retired API fallback rule', async (t) => {
  const withoutApi = GOOD.filter((l) => !l.startsWith('/reference/api-beta/operations/v1mgovernanceapprovalsiddecisions/post/  '))
  const r = await check(t, withoutApi)
  assert.equal(r.status, 1, r.stdout + r.stderr)
  assert.match(r.stderr, /\/reference\/api-beta\/operations\/v1mgovernanceapprovalsiddecisions\/post\/ \(retired API\) should 301 to \/reference\/api\/operations\/v1mgovernanceapprovalsiddecisions\/post\//)
})

test('rejects a retired API fallback whose target page is missing (with or without its rule)', async (t) => {
  const deadTarget = 'reference/api/operations/v1mgovernanceapprovalsiddecisions/post'
  const withRule = await check(t, GOOD, { omitTargets: [deadTarget] })
  assert.equal(withRule.status, 1, withRule.stdout + withRule.stderr)
  assert.match(withRule.stderr, /\/reference\/api-beta\/operations\/v1mgovernanceapprovalsiddecisions\/post\/ \(retired API\) targets \/reference\/api\/operations\/v1mgovernanceapprovalsiddecisions\/post\/, which is not a built page/)

  const withoutRule = await check(
    t,
    GOOD.filter((l) => !l.includes(`/${deadTarget}/`)),
    { omitTargets: [deadTarget] },
  )
  assert.equal(withoutRule.status, 1, withoutRule.stdout + withoutRule.stderr)
  assert.match(withoutRule.stderr, /\/reference\/api-beta\/operations\/v1mgovernanceapprovalsiddecisions\/post\/ \(retired API\) targets \/reference\/api\/operations\/v1mgovernanceapprovalsiddecisions\/post\/, which is not a built page/)
})

test('rejects a locale retired API source that falls through to the English splat instead of reaching its translated target in one hop', async (t) => {
  const withoutEsExact = GOOD.filter((l) => !l.startsWith('/es/reference/api-beta/operations/v1mreportingreportstype/  '))
  const r = await check(t, withoutEsExact)
  assert.equal(r.status, 1, r.stdout + r.stderr)
  assert.match(r.stderr, /\/es\/reference\/api-beta\/operations\/v1mreportingreportstype\/ \(retired API\) should 301 to \/es\/reference\/modules\/overview\/, got 301 -> \/reference\/api-beta\/operations\/v1mreportingreportstype\//)
})

// The public export has no dist/ when it writes public/_redirects: gen-redirects.mjs reads the source pages there.
test('a page without a translation gets no rule when the rules are written from the source pages', async (t) => {
  const root = await mkdtemp(join(repo, '.redirects-test-'))
  t.after(() => rm(root, { recursive: true, force: true }))
  const put = async (path, content) => {
    const target = join(root, 'docs-site', path)
    await mkdir(dirname(target), { recursive: true })
    await writeFile(target, content)
  }
  const run = (name, ...args) => {
    const r = spawnSync(process.execPath, [join(root, 'docs-site/scripts', name), ...args], { encoding: 'utf8', timeout: 10000 })
    assert.equal(r.status, 0, r.stdout + r.stderr)
  }
  await put('scripts/gen-redirects.mjs', genScript)
  await put('scripts/check-redirects.mjs', script)
  await put('src/site-locales.mjs', locales)
  const marker = (name) => genScript.match(new RegExp(`const ${name} = '([^']+)'`))[1]
  await put('public/_redirects', [
    ...exact, ...wExact, ...shortAddresses, marker('BEGIN'), marker('END'), ...splats, ...wSplats, '',
  ].join('\n'))

  const translated = ['index', 'start/quickstart', 'explanation/index', 'explanation/open-core-and-licensing',
    ...ALL_FALLBACK_TARGETS.filter((slug) => !isApiSlug(slug))]
  const englishOnly = 'how-to/english-only'
  for (const slug of [...translated, englishOnly]) {
    const address = slug.replace(/(^|\/)index$/, '')
    for (const loc of ALL_LOCS) {
      // The site builds the page in every language, and only the source of the English one is there.
      await put(['dist', loc, address, 'index.html'].filter(Boolean).join('/'), '<html></html>')
      if (loc && slug === englishOnly) continue
      await put(['src/content/docs', loc, `${slug}.md`].filter(Boolean).join('/'), '')
    }
  }
  for (const slug of ALL_FALLBACK_TARGETS.filter(isApiSlug)) await put(`dist/${slug}/index.html`, '<html></html>')

  run('gen-redirects.mjs', '--from-content')
  const rules = await readFile(join(root, 'docs-site/public/_redirects'), 'utf8')
  assert.deepEqual(rules.split('\n').filter((line) => line.includes('english-only')), [])
  await put('dist/_redirects', rules)
  run('check-redirects.mjs')
})
