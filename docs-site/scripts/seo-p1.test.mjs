// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import assert from 'node:assert/strict'
import { mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import {
  DOCS_ORIGIN,
  LLMS_SECTION_MAX_BYTES,
  SECTIONS,
  markdownAlternateHref,
  renderLlmsSectionTxt,
  renderLlmsTxt,
  renderPageMarkdown,
} from '../src/llms.mjs'
import { apiBaseOf, isApiReferencePath, trimApiSidebar } from '../src/sidebar-trim.mjs'
import {
  buildLastmodMap,
  fileToSlug,
  parseFrontmatterLastUpdated,
  pathnameToSlug,
} from '../src/sitemap-lastmod.mjs'
import { checkHeaders } from './check-response-policy.mjs'

const DOCS_DIR = fileURLToPath(new URL('../src/content/docs', import.meta.url))
const PUBLIC_HEADERS = fileURLToPath(new URL('../public/_headers', import.meta.url))

function sampleSidebar() {
  return [
    {
      type: 'group',
      label: 'Start here',
      collapsed: false,
      entries: [
        { type: 'link', label: 'Quickstart', href: '/start/quickstart/', isCurrent: true, attrs: {} },
      ],
    },
    {
      type: 'group',
      label: 'Reference',
      collapsed: true,
      entries: [
        { type: 'link', label: 'Overview', href: '/reference/', isCurrent: false, attrs: {} },
        {
          type: 'group',
          label: 'REST API',
          collapsed: true,
          entries: [
            {
              type: 'group',
              label: 'Olivares AI REST API',
              collapsed: true,
              entries: [
                { type: 'link', label: 'Overview', href: '/reference/api/', isCurrent: false, attrs: {} },
                {
                  type: 'group',
                  label: 'sessions',
                  collapsed: true,
                  entries: [
                    { type: 'link', label: '/api/v1/sessions', href: '/reference/api/operations/list-sessions/', isCurrent: false, attrs: {} },
                    { type: 'link', label: '/api/v1/sessions/{id}', href: '/reference/api/operations/get-session/', isCurrent: false, attrs: {} },
                  ],
                },
              ],
            },
          ],
        },
        { type: 'link', label: 'API stability & deprecation policy', href: '/reference/api-stability/', isCurrent: false, attrs: {} },
      ],
    },
  ]
}

function collectLinks(entries, out = []) {
  for (const entry of entries) {
    if (entry.type === 'link') out.push(entry)
    else if (entry.type === 'group') collectLinks(entry.entries, out)
  }
  return out
}

function loadEnglishDocs() {
  const skip = new Set(['de', 'es', 'fr', 'ja', 'ru', 'zh'])
  const entries = []
  const walk = (dir) => {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name)
      if (entry.isDirectory()) {
        if (dir === DOCS_DIR && skip.has(entry.name)) continue
        walk(full)
      } else if (/\.mdx?$/.test(entry.name) && !entry.name.startsWith('_')) {
        const rel = path.relative(DOCS_DIR, full)
        const id = fileToSlug(rel) || 'index'
        const raw = readFileSync(full, 'utf8')
        const [, fm = '', body = raw] = /^---\r?\n([\s\S]*?)\r?\n---\r?\n?([\s\S]*)$/.exec(raw) ?? []
        const draft = /^draft:\s*true\s*$/m.test(fm)
        if (draft) continue
        const title = /^title:\s*(.+)$/m.exec(fm)?.[1]?.replace(/^['"]|['"]$/g, '').trim() ?? id
        const descBlock = /^description:\s*>-?\r?\n((?:[ \t]+.+\r?\n?)+)/m.exec(fm)
        const description = descBlock
          ? descBlock[1].replace(/\s+/g, ' ').trim()
          : (/^description:\s*(.+)$/m.exec(fm)?.[1]?.replace(/^['"]|['"]$/g, '').trim() ?? '')
        entries.push({ id, body, data: { title, description, draft: false } })
      }
    }
  }
  walk(DOCS_DIR)
  return entries
}

function parseDescription(markdown) {
  const fm = /^---\r?\n([\s\S]*?)\r?\n---/.exec(markdown)?.[1]
  assert.ok(fm, 'missing frontmatter')
  const folded = /^description:\s*>-?\r?\n((?:[ \t]+.+\r?\n?)+)/m.exec(fm)
  if (folded) return folded[1].replace(/\s+/g, ' ').trim()
  const inline = /^description:\s*(.+)$/m.exec(fm)?.[1]?.trim()
  assert.ok(inline, 'missing description')
  return inline.replace(/^['"]|['"]$/g, '')
}

test('sidebar trim: strips API operations outside /reference/api* and inserts both overview links', () => {
  const input = sampleSidebar()
  for (const pathname of ['/', '/start/quickstart/', '/es/start/quickstart/', '/reference/', '/reference/api-stability/']) {
    const trimmed = trimApiSidebar(input, pathname, pathname.startsWith('/es/') ? 'es' : 'en')
    const links = collectLinks(trimmed)
    const hrefs = links.map((l) => l.href)

    assert.ok(!hrefs.some((h) => h.includes('/operations/')), `operation leaked on ${pathname}`)
    assert.equal(hrefs.filter((h) => h === '/reference/api/').length, 1, `missing stable index on ${pathname}`)
    assert.equal(hrefs.filter((h) => h === '/reference/api-beta/').length, 1, `missing beta index on ${pathname}`)
    assert.ok(hrefs.includes('/reference/api-stability/'), `sibling page dropped on ${pathname}`)
    assert.equal(trimmed[0], input[0], 'non-API top group should remain untouched')
  }
})

test('sidebar trim: deduplicates when beta API group is also present', () => {
  const input = sampleSidebar()
  input[1].entries.push({
    type: 'group',
    label: 'Module routes (beta)',
    collapsed: true,
    entries: [
      { type: 'link', label: 'Overview', href: '/reference/api-beta/', isCurrent: false, attrs: {} },
      { type: 'link', label: '/api/beta/foo', href: '/reference/api-beta/operations/foo/', isCurrent: false, attrs: {} },
    ],
  })
  const hrefs = collectLinks(trimApiSidebar(input, '/start/quickstart/')).map((l) => l.href)
  assert.equal(hrefs.filter((h) => h === '/reference/api/').length, 1)
  assert.equal(hrefs.filter((h) => h === '/reference/api-beta/').length, 1)
  assert.ok(!hrefs.some((h) => h.includes('/operations/')))
})

test('sidebar trim: preserves full API operation tree inside /reference/api* routes', () => {
  const input = sampleSidebar()
  for (const pathname of [
    '/reference/api/',
    '/reference/api/operations/list-sessions/',
    '/reference/api-beta/',
    '/reference/api-beta/operations/foo/',
  ]) {
    assert.equal(isApiReferencePath(pathname), true, pathname)
    assert.equal(trimApiSidebar(input, pathname), input, `tree altered on ${pathname}`)
  }
  assert.equal(isApiReferencePath('/reference/api-stability/'), false)
  assert.equal(apiBaseOf('/reference/api-errors/'), null)
  assert.equal(apiBaseOf('/es/reference/api/operations/x/'), 'reference/api')
})

test('llms helpers: section inline/index fallback, standalone .md, optional links, and head alternates', () => {
  const smallEntries = [
    { id: 'start/a', body: 'Hello [world](/start/b/).', data: { title: 'A', description: 'First page.' } },
    { id: 'start/b', body: 'There are {{core-paths}} paths.', data: { title: 'B', description: 'Second page.' } },
    { id: 'es/start/a', body: undefined, data: { title: 'A ES', description: 'Locale copy.' } },
    { id: 'start/draft', body: 'Hidden.', data: { title: 'Draft', draft: true } },
  ]

  const inline = renderLlmsSectionTxt('start', smallEntries, 24)
  assert.match(inline, /# Olivares AI documentation - Start here/)
  assert.match(inline, new RegExp(`Markdown: ${DOCS_ORIGIN}/start/a\\.md`))
  assert.match(inline, /There are 24 paths\./)
  assert.doesNotMatch(inline, /Draft|A ES/)

  const describedIndex = renderLlmsSectionTxt('start', smallEntries, 24, 300)
  assert.match(describedIndex, /\(index\)/)
  assert.match(describedIndex, new RegExp(`\\(${DOCS_ORIGIN}/start/a\\.md\\): First page\\.`))

  const compactIndex = renderLlmsSectionTxt('start', smallEntries, 24, 100)
  assert.match(compactIndex, /Descriptions are omitted/)
  assert.match(compactIndex, new RegExp(`- \\[A\\]\\(${DOCS_ORIGIN}/start/a\\.md\\)`))
  assert.doesNotMatch(compactIndex, /First page\./)

  assert.throws(() => renderLlmsSectionTxt('unknown', smallEntries, 24))

  const pageMd = renderPageMarkdown(smallEntries[1], 24)
  assert.match(pageMd, /^# B\n\n> Second page\.\n\nSource: https:\/\/docs\.olivares\.ai\/start\/b\/\n\nThere are 24 paths\.\n$/)

  const llmsTxt = renderLlmsTxt(smallEntries)
  for (const [dir] of SECTIONS) {
    assert.ok(llmsTxt.includes(`${DOCS_ORIGIN}/llms-${dir}.txt`), `missing llms-${dir}.txt in Optional`)
  }
  assert.ok(llmsTxt.includes(`${DOCS_ORIGIN}/llms-full.txt`), 'must keep /llms-full.txt for backwards compatibility')

  assert.equal(markdownAlternateHref('/start/quickstart/'), '/start/quickstart.md')
  assert.equal(markdownAlternateHref('/how-to/'), '/how-to.md')
  assert.equal(markdownAlternateHref('/reference/api-stability/'), '/reference/api-stability.md')
  for (const excluded of ['/', '/404', '/404/', '/es/start/quickstart/', '/reference/api/', '/reference/api/operations/list/', '/reference/api-beta/']) {
    assert.equal(markdownAlternateHref(excluded), null, `should omit alternate on ${excluded}`)
  }
})

test('llms sections on real EN docs stay compact (inline <=150 KiB or .md index)', () => {
  const entries = loadEnglishDocs()
  for (const [dir] of SECTIONS) {
    const out = renderLlmsSectionTxt(dir, entries, 24)
    const bytes = Buffer.byteLength(out, 'utf8')
    if (['start', 'tutorials', 'explanation'].includes(dir)) {
      assert.ok(bytes <= LLMS_SECTION_MAX_BYTES, `llms-${dir}.txt inline is ${bytes} bytes (> ${LLMS_SECTION_MAX_BYTES})`)
      assert.doesNotMatch(out, /\(index\)/)
    } else {
      assert.match(out, /\(index\)/, `llms-${dir}.txt should emit a compact index`)
      assert.ok(bytes <= 200 * 1024, `llms-${dir}.txt index is ${bytes} bytes (> 200 KiB)`)
      assert.ok(out.includes(`${DOCS_ORIGIN}/${dir}/`), `llms-${dir}.txt must link to .md pages`)
    }
  }
})

test('sitemap-lastmod: parses real frontmatter dates and never invents today', () => {
  assert.equal(parseFrontmatterLastUpdated('---\nlastUpdated: 2026-11-05\n---'), '2026-11-05T00:00:00.000Z')
  assert.equal(parseFrontmatterLastUpdated('---\nlastUpdated: true\n---'), null)
  assert.equal(parseFrontmatterLastUpdated('---\nlastUpdated: false\n---'), null)
  assert.equal(parseFrontmatterLastUpdated('---\nlastUpdated: not-a-date\n---'), null)
  assert.equal(parseFrontmatterLastUpdated('---\ntitle: Test\n---'), null)
  assert.equal(pathnameToSlug('/es/start/quickstart/'), 'es/start/quickstart')
  assert.equal(pathnameToSlug('/'), '')

  const tmp = mkdtempSync(path.join(tmpdir(), 'olv-lastmod-'))
  try {
    writeFileSync(path.join(tmp, 'with-date.md'), '---\ntitle: Dated\nlastUpdated: 2026-10-01\n---\n')
    writeFileSync(path.join(tmp, 'no-date.md'), '---\ntitle: Undated\n---\n')
    const map = buildLastmodMap(tmp)
    assert.equal(map.get('with-date'), '2026-10-01T00:00:00.000Z')
    assert.equal(map.has('no-date'), false, 'undated file outside git must be omitted')
  } finally {
    rmSync(tmp, { recursive: true, force: true })
  }
})

test('non-EN otel-genai.md descriptions fit length budgets and keep required terms', () => {
  const limits = { de: 155, es: 155, fr: 155, ru: 155, ja: 110, zh: 110 }
  const required = ['Claude Code', 'OpenTelemetry GenAI', 'OTLP', 'gen_ai.*', 'semconv v1.41.1']
  for (const [locale, maxLen] of Object.entries(limits)) {
    const file = path.join(DOCS_DIR, locale, 'how-to/connectors/otel-genai.md')
    const desc = parseDescription(readFileSync(file, 'utf8'))
    assert.ok(desc.length <= maxLen, `${locale} description is ${desc.length} chars (max ${maxLen}): ${desc}`)
    for (const term of required) {
      assert.ok(desc.includes(term), `${locale} description missing required term "${term}": ${desc}`)
    }
  }
})

test('public/_headers keeps security headers clean and defines mutually exclusive llms/md content types', () => {
  const headers = readFileSync(PUBLIC_HEADERS, 'utf8')
  assert.deepEqual(checkHeaders(headers), [])
  for (const [dir] of SECTIONS) {
    assert.match(headers, new RegExp(`^/llms-${dir}\\.txt\\n  Content-Type: text/plain; charset=utf-8$`, 'm'))
  }
  assert.doesNotMatch(headers, /^\/llms-\*\.txt$/m, 'wildcard /llms-*.txt would overlap /llms-full.txt Content-Type')
  assert.match(headers, /^\/\*\.md\n  Content-Type: text\/markdown; charset=utf-8\n  X-Robots-Tag: noindex$/m)
})
