#!/usr/bin/env node
// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// test:structured-data — the graph this site publishes, asserted on the ARTIFACT.
//
// ⛔ WHY IT EXISTS. Until 2026-09-01 this site emitted ZERO structured data across its 2,156
// pages, while the main site published a carefully kept graph. To a search engine, the two
// properties were not the same organization: nothing here said whose this was.
//
// It looks at `dist/`, not the sources: a component that stops rendering does not change a single
// line of source, and this class of defect (a declaration nobody honors) is the one this tree has
// been paying for all day.
//
// THREE ANSWERS by exit code (canon §1.5): 0 clean · 1 finding · 2 CANNOT LOOK.

import { readFile } from 'node:fs/promises'
import { existsSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

import { LOCALES, OG_CLASS_CARDS, OPENAPI_BASES, PUBLISHED_LOCALES } from '../src/site-locales.mjs'

const DIST = fileURLToPath(new URL('../dist', import.meta.url))
const APEX_ORG = 'https://olivares.ai/#org'
const LD = /<script type="application\/ld\+json">([\s\S]*?)<\/script>/g

/** The three pages that back the three claims. */
const CASES = [
  { file: 'index.html', expected: ['WebSite'], note: 'the home page' },
  { file: 'how-to/troubleshooting/index.html', expected: ['WebSite', 'BreadcrumbList'], note: 'a deep page', levels: 3 },
  { file: 'es/start/quickstart/index.html', expected: ['WebSite', 'BreadcrumbList'], note: 'a translated locale', levels: 3 },
  { file: 'reference/modules/overview/index.html', expected: ['WebSite', 'BreadcrumbList'], note: 'a modules catalog page', levels: 4 },
]

function types(html) {
  const out = []
  for (const m of html.matchAll(LD)) {
    const j = JSON.parse(m[1])
    for (const n of j['@graph'] ?? [j]) out.push(n['@type'])
  }
  return out
}

if (!existsSync(DIST)) {
  console.error('structured-data: CANNOT LOOK — dist/ does not exist. Run `astro build` first.')
  process.exit(2)
}

const findings = []

// ⛔ THE DECLARATION AND THE FILE, IN BOTH DIRECTIONS. A class declared without its PNG emits an
// `og:image` that returns 404 (worse than the generic card); an undeclared PNG is design work
// that nobody has wired in and nobody will notice. Both halves are needed: checking
// only one lets the other pass in silence.
for (const ogClass of OG_CLASS_CARDS) {
  if (!existsSync(`${DIST}/og/${ogClass}.png`)) {
    findings.push(`the class «${ogClass}» is declared in site-locales.mjs but there is no dist/og/${ogClass}.png, so its og:image would return 404`)
  }
}
if (existsSync(`${DIST}/og`)) {
  const { readdirSync } = await import('node:fs')
  for (const f of readdirSync(`${DIST}/og`)) {
    const ogClass = f.replace(/\.png$/, '')
    if (f.endsWith('.png') && !OG_CLASS_CARDS.includes(ogClass)) {
      findings.push(`dist/og/${f} exists but «${ogClass}» is not in OG_CLASS_CARDS: the card exists and nobody uses it`)
    }
  }
}

for (const testCase of CASES) {
  const path = `${DIST}/${testCase.file}`
  if (!existsSync(path)) {
    console.error(`structured-data: CANNOT LOOK — ${testCase.file} is missing, and it is the subject of a claim.`)
    process.exit(2)
  }
  const html = await readFile(path, 'utf8')
  const t = types(html)
  if (JSON.stringify(t) !== JSON.stringify(testCase.expected)) {
    findings.push(`${testCase.note} (${testCase.file}): expected [${testCase.expected.join(', ')}], found [${t.join(', ')}]`)
    continue
  }
  if (testCase.expected.length === 0) continue

  const j = JSON.parse([...html.matchAll(LD)][0][1])
  const web = j['@graph'].find((n) => n['@type'] === 'WebSite')
  if (web?.publisher?.['@id'] !== APEX_ORG) {
    findings.push(`${testCase.note}: the WebSite does not reference the main site's Organization (${APEX_ORG}); without that, the two properties do not declare themselves the same entity`)
  }
  if (j['@graph'].some((n) => n['@type'] === 'Organization')) {
    findings.push(`${testCase.note}: republishes an Organization. The main site already publishes it behind its own gate; a second copy ages separately`)
  }
  const bc = j['@graph'].find((n) => n['@type'] === 'BreadcrumbList')
  if (bc) {
    if (testCase.levels && bc.itemListElement.length !== testCase.levels) {
      findings.push(`${testCase.note}: expected ${testCase.levels} breadcrumb levels, found ${bc.itemListElement.length}`)
    }
    for (const item of bc.itemListElement) {
      // Every breadcrumb link must resolve to a built page in dist/.
      const rel = item.item.replace('https://docs.olivares.ai/', '')
      const dest = rel === '' ? 'index.html' : `${rel}index.html`
      if (!existsSync(`${DIST}/${dest}`)) {
        findings.push(`${testCase.note}: the breadcrumb «${item.name}» points to ${item.item}, which is NOT built`)
      }
    }
  }
}

// English-only OpenAPI overviews must not advertise non-English hreflang alternates that 301 back
// to English (measured in production: 2,310 invalid hreflang links across 385 REST pages).
const NON_EN_HREFLANGS = new Set(PUBLISHED_LOCALES.map((loc) => LOCALES[loc].lang))
for (const base of OPENAPI_BASES) {
  const apiOverview = `${DIST}/${base}/index.html`
  if (!existsSync(apiOverview)) continue
  const html = await readFile(apiOverview, 'utf8')
  for (const [, hreflang] of html.matchAll(/<link\b[^>]*\brel="alternate"[^>]*\bhreflang="([^"]+)"/g)) {
    if (NON_EN_HREFLANGS.has(hreflang)) {
      findings.push(`${base}/index.html emits non-English hreflang="${hreflang}" for an English-only OpenAPI route`)
    }
  }
}

if (findings.length) {
  console.error('✗ structured-data: the published graph is not the one that was decided.\n')
  for (const h of findings) console.error(`  - ${h}`)
  console.error('\n  The graph is emitted in src/components/Head.astro, with the reason for each half.')
  process.exit(1)
}
console.log(`✓ structured-data: OK — WebSite with publisher at the apex, BreadcrumbList with no broken destinations (${CASES.length} cases).`)
process.exit(0)
