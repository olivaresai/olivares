// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// test:terms: the words no documentation page uses, in any of its languages.
//
// - A release before 1.0. 1.0 is the first release of Olivares AI, so no page calls the product «pre-1.0» or
//   names a version before it (stored before 0.1, a bundle pre-v26.9) or a package previously published, in any
//   language.
// - «сеанс» on a Russian page. A session is «сессия», as the console's Russian catalogs say.
//
// It reads every page of src/content/docs and the sidebar's label maps of src/locales.
// The lines between «BEGIN GENERATED» and «END GENERATED» are written from the code (the CLI and configuration
// references). Their words change in the code, so this check does not read them.

import { readdir, readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import path from 'node:path'

const LANGS = new Set(['de', 'es', 'fr', 'ja', 'ru', 'zh'])
const START = '(?<![\\p{L}\\p{N}])'
// A version, bare or inside the release marks that the release stamps («<!-- release -->1.0<!-- /release -->»).
const VERSION = '(?:<!-- release -->)?(?:0\\.\\d+|1\\.0)(?![\\d.]*\\d)(?:<!-- /release -->)?'

export const RULES = [
  {
    name: 'a release before 1.0 (1.0 is the first release)',
    langs: null,
    re: new RegExp(
      [
        // language-data-begin: the words of the seven documentation languages that name a release before 1.0
        `${START}pr[eé]-v?\\d+(?:\\.\\d+)+`, // pre-1.0, Pre-1.0-Status, pré-1.0, pré-v26.9
        `${START}(?:before|vor|antes de|avant|до|до версии) (?:la )?${VERSION}`,
        `${START}anterior a (?:la )?1\\.0`,
        `${START}${VERSION}\\s*(?:之前|以前|未満|より前)`,
        `尚未到\\s*1\\.0`,
        // a package or a release «published before», which, with 1.0 the first release, is one before 1.0
        `previously published|zuvor veröffentlicht|publicad[oa]s? anteriormente|publiée?s? précédemment|以前に公開され|ранее опубликованн|此前发布的`,
        // language-data-end
      ].join('|'),
      'iu',
    ),
  },
  // language-data-begin: the Russian word for a session that the console never uses
  { name: '«сеанс» for a session (in Russian a session is «сессия»)', langs: ['ru'], re: /сеанс/iu },
  // language-data-end
]

// The language of a page: the first folder under the docs root when it is a locale, English otherwise.
export function pageLanguage(relative) {
  const first = relative.split(/[\\/]/)[0]
  return LANGS.has(first) ? first : 'en'
}

// Returns { line, rule, text } for each line of a page that holds a refused term.
export function findTerms(text, lang) {
  const found = []
  let generated = false
  text.split(/\r?\n/).forEach((line, i) => {
    if (line.includes('BEGIN GENERATED')) generated = true
    if (generated) {
      if (line.includes('END GENERATED')) generated = false
      return
    }
    for (const rule of RULES) {
      if (rule.langs && !rule.langs.includes(lang)) continue
      const m = rule.re.exec(line)
      if (m) found.push({ line: i + 1, rule: rule.name, text: m[0] })
    }
  })
  return found
}

async function walk(dir, out) {
  for (const e of await readdir(dir, { withFileTypes: true })) {
    const p = path.join(dir, e.name)
    if (e.isDirectory()) await walk(p, out)
    else if (/\.mdx?$/.test(e.name)) out.push(p)
  }
}

async function main() {
  const docs = fileURLToPath(new URL('../src/content/docs/', import.meta.url))
  const files = []
  await walk(docs, files)
  if (files.length === 0) {
    console.error('✗ terms: no page found under src/content/docs: nothing was read')
    process.exit(2)
  }
  // The sidebar's label maps, one per language (src/locales/<lang>.json).
  const labels = fileURLToPath(new URL('../src/locales/', import.meta.url))
  const maps = (await readdir(labels)).filter((n) => LANGS.has(n.replace(/\.json$/, '')))
  const site = fileURLToPath(new URL('../', import.meta.url))
  const read = [
    ...files.map((f) => ({ f, lang: pageLanguage(path.relative(docs, f)) })),
    ...maps.map((n) => ({ f: path.join(labels, n), lang: n.replace(/\.json$/, '') })),
  ]
  let bad = 0
  for (const { f, lang } of read) {
    for (const hit of findTerms(await readFile(f, 'utf8'), lang)) {
      console.error(`✗ terms: ${path.relative(site, f)}:${hit.line} «${hit.text}»: ${hit.rule}`)
      bad++
    }
  }
  if (bad) process.exit(1)
  console.log(`✓ terms: no page or label names a release before 1.0 or says «сеанс» (${files.length} pages, ${maps.length} label maps read)`)
}

if (process.argv[1] && fileURLToPath(import.meta.url) === path.resolve(process.argv[1])) await main()
