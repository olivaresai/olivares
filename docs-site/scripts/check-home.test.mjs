// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// test:home -- the home page is the same in every language, installs what the quickstart installs, and every
// image follows the theme of the page. The sidebar has no label that stays in English.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { existsSync, readFileSync, readdirSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { DOCS_MAP, INSTALL_COMMANDS, OTHER_INSTALLS } from '../src/docs-map.mjs'
import { SIDEBAR_LABELS } from '../src/sidebar-i18n.mjs'
import { LOCALES, PUBLISHED_LOCALES } from '../src/site-locales.mjs'

const DOCS = fileURLToPath(new URL('../src/content/docs/', import.meta.url))
const PUBLIC = fileURLToPath(new URL('../public/', import.meta.url))
const read = (path) => readFileSync(DOCS + path, 'utf8')
const homes = ['', ...PUBLISHED_LOCALES.map((locale) => `${locale}/`)]

/** The shape of a home page without its words: components, images, headings and links. */
function shape(prefix) {
  return [...read(`${prefix}index.mdx`).matchAll(/<(LinkCard|Shot|DocsMap|div)\b|name="([^"]+)"|^(#+) |^(install|  actions|      variant):|(?:href="|link: |\]\()(\/[^"\s)]*)/gm)].map((m) => {
    const link = m[5]
    if (!link) return m[0].trim()
    assert.ok(link.startsWith(`/${prefix}`), `${prefix}index.mdx links to ${link}, a page of another language`)
    return link.slice(prefix.length).replace(/#.*/, '#')
  })
}

test('the home page has the same parts in every language', () => {
  const english = shape('')
  assert.ok(english.includes('<DocsMap') && english.includes('install:'), 'the English home page was not read')
  for (const prefix of homes.slice(1)) assert.deepEqual(shape(prefix), english, `${prefix}index.mdx`)
})

test('the hero shows the commands and the sentence of the quickstart', () => {
  for (const prefix of homes) {
    const quickstart = read(`${prefix}start/quickstart.md`)
    const block = quickstart.match(/```sh\n([\s\S]*?)\n```\n\n(.+)\n/)
    assert.deepEqual(block?.[1].split('\n'), INSTALL_COMMANDS, `${prefix}start/quickstart.md`)
    assert.ok(read(`${prefix}index.mdx`).includes(`note: ${JSON.stringify(block[2])}`), `${prefix}index.mdx: the note is not the quickstart's`)
  }
})

// A page without a translation shows the English one, so the English page is the one that must exist.
test('every page of the map exists', () => {
  for (const slug of [...OTHER_INSTALLS, ...DOCS_MAP.flatMap(({ index, pages }) => (index ? [index, ...pages] : pages))]) {
    const found = ['.md', '.mdx', '/index.md', '/index.mdx'].some((end) => existsSync(DOCS + slug + end))
    assert.ok(found, `${slug} does not exist`)
  }
})

test('no page takes an image from the system theme, and each theme pair is complete', () => {
  const pages = readdirSync(DOCS, { recursive: true }).filter((name) => /\.mdx?$/.test(name))
  // The public tree holds fewer pages than the development tree; both have several hundred.
  assert.ok(pages.length > 500, `only ${pages.length} pages read`)
  for (const page of pages) {
    const text = read(page)
    if (!text.includes('<')) continue
    assert.ok(!/<picture\b|prefers-color-scheme/.test(text), `${page}: use a light and a dark image, so that the theme menu changes them`)
    const count = (theme) => text.match(new RegExp(`<img class="${theme}:sl-hidden"`, 'g'))?.length ?? 0
    assert.equal(count('light'), count('dark'), `${page}: a screenshot is missing in one theme`)
    for (const [, src] of text.matchAll(/<img\b[^>]*\bsrc="\/([^"]+)"/g)) assert.ok(existsSync(PUBLIC + src), `${page}: ${src} does not exist`)
    for (const [, name] of text.matchAll(/<Shot name="([^"]+)"/g)) {
      for (const theme of ['dark', 'light']) assert.ok(existsSync(`${PUBLIC}overview/${name}-${theme}.webp`), `${page}: ${name}-${theme} does not exist`)
    }
  }
})

// An image that no page shows is one that nobody looks at when it gets old.
test('every image of the gallery and of the console is on a page in every language', () => {
  const pages = readdirSync(DOCS, { recursive: true }).filter((name) => /\.mdx?$/.test(name))
  const shown = Object.fromEntries(homes.map((prefix) => [prefix, new Set()]))
  for (const page of pages) {
    const prefix = homes.slice(1).find((home) => page.startsWith(home)) ?? ''
    const text = read(page)
    for (const [, src] of text.matchAll(/<img\b[^>]*\bsrc="\/((?:console|overview)\/[^"]+)"/g)) shown[prefix].add(src)
    for (const [, name] of text.matchAll(/<Shot name="([^"]+)"/g)) for (const theme of ['dark', 'light']) shown[prefix].add(`overview/${name}-${theme}.webp`)
  }
  const images = ['console', 'overview'].flatMap((dir) =>
    readdirSync(PUBLIC + dir, { recursive: true }).filter((name) => /\.(?:png|webp)$/.test(name)).map((name) => `${dir}/${name}`),
  )
  assert.ok(images.length > 40, `only ${images.length} images read`)
  for (const prefix of homes) assert.deepEqual(images.filter((image) => !shown[prefix].has(image)), [], prefix || 'English')
})

// The manifest is served with the pictures: it names the binary of each run, and the commit stays in the run's own copy.
test('the record of the console pictures names no commit', () => {
  const record = JSON.parse(readFileSync(PUBLIC + 'console/manifest.json', 'utf8'))
  for (const run of [record, ...(record.additional_runs ?? [])]) assert.equal(run.commit, null, `the run of ${run.taken_at}`)
})

test('every label of the sidebar has a translation in every language', () => {
  const config = readFileSync(fileURLToPath(new URL('../astro.config.mjs', import.meta.url)), 'utf8')
  const sidebar = config.slice(config.indexOf('sidebar: localizeSidebar('), config.indexOf('plugins: ['))
  const labels = [...sidebar.matchAll(/\blabel: '([^']+)'/g)].map((m) => m[1])
  assert.ok(labels.length > 50, `only ${labels.length} labels read`)
  const missing = labels.flatMap((label) =>
    PUBLISHED_LOCALES.filter((locale) => !SIDEBAR_LABELS[label]?.[LOCALES[locale].lang]).map((locale) => `${label} (${locale})`),
  )
  assert.deepEqual(missing, [])
})
