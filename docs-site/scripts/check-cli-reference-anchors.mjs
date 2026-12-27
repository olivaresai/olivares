#!/usr/bin/env node
// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// test:cli-anchors — every in-page link of the built CLI reference, in every locale, lands on an element of the
// same page with that id. The index links each command to its section; most sections are markdown headings whose id
// the site derives from the text, a few are HTML headings with an id of their own (scripts/cli-ref-docs/render.go,
// explicitID). scripts/check-docs-anchors.mjs reads the markdown; this reads what the site built from it.
//
// Usage: node scripts/check-cli-reference-anchors.mjs (after astro build). rc 0 every link lands, 1 a link does not
// (or a page has no index), 2 could not look (no dist/, a page missing).

import { existsSync, readFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

import { LOCALES } from '../src/site-locales.mjs'

/** The fragments of `href="#…"` links in html that no `id="…"` of html names. */
export function danglingAnchors(html) {
  const ids = new Set([...html.matchAll(/\bid="([^"]+)"/g)].map((m) => m[1]))
  const links = [...html.matchAll(/\bhref="#([^"]+)"/g)].map((m) => decodeURIComponent(m[1]))
  return { links: links.length, dangling: [...new Set(links.filter((f) => !ids.has(f)))] }
}

/** How many index links name a command section (`#command-…`). */
export function commandLinks(html) {
  return [...html.matchAll(/\bhref="#command-[^"]+"/g)].length
}

function main() {
  const dist = fileURLToPath(new URL('../dist', import.meta.url))
  if (!existsSync(dist)) {
    console.error('cli-anchors: could not look: dist/ does not exist. Run `astro build` first.')
    return 2
  }
  let worst = 0
  for (const locale of Object.keys(LOCALES)) {
    const rel = path.join(locale === 'root' ? '' : locale, 'reference/cli/index.html')
    const file = path.join(dist, rel)
    if (!existsSync(file)) {
      console.error(`cli-anchors: could not look: ${rel} was not built`)
      worst = 2
      continue
    }
    const html = readFileSync(file, 'utf8')
    const { links, dangling } = danglingAnchors(html)
    const commands = commandLinks(html)
    if (commands === 0) {
      console.error(`✗ ${rel}: the index links no command section`)
      worst = Math.max(worst, 1)
    }
    for (const f of dangling) console.error(`✗ ${rel}: #${f} names no element of the page`)
    if (dangling.length) worst = Math.max(worst, 1)
    else console.log(`✓ ${rel}: ${links} in-page links (${commands} to command sections), each lands`)
  }
  return worst
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) process.exit(main())
