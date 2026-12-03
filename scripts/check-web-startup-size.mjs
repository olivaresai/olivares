// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The console's startup budget (, row 1). Before the first paint the browser
// loads what the built `index.html` names: the module entry and every `modulepreload`
// chunk. This reads that list from the build, sums each file raw and at gzip -9, prints the
// table, and exits 1 when the gzip sum passes STARTUP_GZIP_BUDGET.
//
// The budget is the sum measured when the startup graph and each feature were cut to English
// and the active language: 379,969 B on main f183dd02 with that change, against
// 956,402 B before it, plus about 2% for bundler and zlib noise. Raise it only with a measurement of why; a feature
// belongs in a lazy view, not in the startup graph.
//
// Usage: node scripts/check-web-startup-size.mjs [dist-dir]   (default core/internal/webui/dist)
import { readFileSync, statSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { gzipSync } from 'node:zlib'

export const STARTUP_GZIP_BUDGET = 388_000

const dist = resolve(process.argv[2] ?? 'core/internal/webui/dist')

function attr(tag, name) {
  return new RegExp(`\\s${name}="([^"]*)"`).exec(tag)?.[1]
}

function tags(html, element) {
  return html.match(new RegExp(`<${element}\\b[^>]*>`, 'g')) ?? []
}

function file(href) {
  if (!href.startsWith('/')) throw new Error(`not a root path: ${href}`)
  const path = join(dist, href)
  const data = readFileSync(path)
  return {
    href,
    raw: statSync(path).size,
    gzip: gzipSync(data, { level: 9 }).length,
  }
}

const html = readFileSync(join(dist, 'index.html'), 'utf8')
const entries = tags(html, 'script')
  .filter((t) => attr(t, 'type') === 'module' && attr(t, 'src'))
  .map((t) => attr(t, 'src'))
const preloads = tags(html, 'link')
  .filter((t) => attr(t, 'rel') === 'modulepreload')
  .map((t) => attr(t, 'href'))
const styles = tags(html, 'link')
  .filter((t) => attr(t, 'rel') === 'stylesheet')
  .map((t) => attr(t, 'href'))
if (entries.length !== 1) {
  console.error(
    `check-web-startup-size: expected one module entry in ${dist}/index.html, found ${entries.length}`,
  )
  process.exit(2)
}

const js = [...entries, ...preloads].map(file)
const sum = (list, key) => list.reduce((n, f) => n + f[key], 0)
const translations = js.filter((f) => /\/i18n-[^/]*\.js$/.test(f.href))
const css = styles.map(file)
const row = (what, raw, gz) =>
  `| ${what} | ${raw.toLocaleString('en-US')} B | ${gz.toLocaleString('en-US')} B |`

console.log('| Loaded before first paint | Raw | gzip -9 |')
console.log('|---|---|---|')
console.log(
  row(
    `the entry and its ${preloads.length} modulepreload chunks`,
    sum(js, 'raw'),
    sum(js, 'gzip'),
  ),
)
console.log(row(`of which the entry ${entries[0]}`, js[0].raw, js[0].gzip))
console.log(
  row(
    `of which ${translations.length} translation chunk(s) (i18n-*.js)`,
    sum(translations, 'raw'),
    sum(translations, 'gzip'),
  ),
)
console.log(row('stylesheets', sum(css, 'raw'), sum(css, 'gzip')))
console.log('\nLargest preloaded chunks (gzip -9):')
for (const f of [...js.slice(1)].sort((a, b) => b.gzip - a.gzip).slice(0, 10))
  console.log(`  ${f.gzip.toLocaleString('en-US').padStart(9)} B  ${f.href}`)

const total = sum(js, 'gzip')
if (total > STARTUP_GZIP_BUDGET) {
  console.error(
    `\ncheck-web-startup-size: the startup JavaScript is ${total.toLocaleString('en-US')} B gzip, over the budget of ${STARTUP_GZIP_BUDGET.toLocaleString('en-US')} B. Move what the first screen does not need behind a lazy import.`,
  )
  process.exit(1)
}
console.log(
  `\ncheck-web-startup-size: ${total.toLocaleString('en-US')} B gzip, inside the budget of ${STARTUP_GZIP_BUDGET.toLocaleString('en-US')} B.`,
)
