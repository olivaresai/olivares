// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// check-locale-links: a link in a translated page opens the page in the same language when that page exists. A link
// without the language opens the English page: it resolves, so the check of broken links says nothing about it.
// It reads the source, so it runs before the build.
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

export const LOCALES = ['de', 'es', 'fr', 'ja', 'ru', 'zh']
const LINK = /(?:\]\(|\bhref=["']|\blink:\s*["']?)(\/[^)\s"'#?]*)/g

/** The source file of the page at `url` in `locale` ('' for English), or undefined. */
export function pageFile(docs, locale, url) {
  const base = path.join(docs, locale, url)
  return [`${base.replace(/\/$/, '')}.md`, `${base.replace(/\/$/, '')}.mdx`, path.join(base, 'index.md'), path.join(base, 'index.mdx')].find(existsSync)
}

/** The links of the translated pages that open the English page of a translated one. */
export function englishLinks(docs) {
  const found = []
  for (const locale of LOCALES) {
    const root = path.join(docs, locale)
    if (!existsSync(root)) continue
    for (const file of readdirSync(root, { recursive: true }).map(String).filter((f) => /\.mdx?$/.test(f)).sort()) {
      let fence = false
      readFileSync(path.join(root, file), 'utf8').split('\n').forEach((line, i) => {
        if (/^\s*(```|~~~)/.test(line)) fence = !fence
        if (fence) return
        for (const [, url] of line.matchAll(LINK)) {
          if (LOCALES.includes(url.split('/')[1]) || !pageFile(docs, '', url) || !pageFile(docs, locale, url)) continue
          found.push({ file: path.join(locale, file), line: i + 1, url })
        }
      })
    }
  }
  return found
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const found = englishLinks(fileURLToPath(new URL('../src/content/docs', import.meta.url)))
  for (const { file, line, url } of found) console.error(`  - ${file}:${line}  ${url}`)
  if (found.length) {
    console.error(`✗ locale links: ${found.length} link(s) of translated pages open the English page although a translation exists`)
    process.exit(1)
  }
  console.log('✓ locale links: every link of a translated page opens its own language where the page is translated')
}
