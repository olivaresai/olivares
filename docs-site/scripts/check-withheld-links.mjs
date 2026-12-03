// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// test:withheld-links — a page the Community export ships links only to pages it ships too.
// A link from a shipped page to a page the export withholds is a broken link on the published site:
// name the page and its edition in plain text instead. The shipped set is the one
// `scripts/export-public.sh --manifest` prints; this file holds no list of pages.

import { readdir, readFile, access } from 'node:fs/promises'
import { execFileSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import path from 'node:path'

const DOCS = 'docs-site/src/content/docs'
const LINK = /(?:\]\(|href=["'])(?:https:\/\/docs\.olivares\.ai)?(\/[A-Za-z0-9_\-/]*)(?:#[^)"']*)?[)"']/g

// pages: Map of repository-relative page path -> text; shipped: Set of repository-relative paths.
// Returns [{ file, line, route, target }] for each link from a shipped page to a page that exists and is not shipped.
export function withheldLinks(pages, shipped) {
  const found = []
  const exists = (p) => pages.has(p)
  const targetOf = (route) => {
    const r = route.replace(/^\/+|\/+$/g, '')
    const stem = r === '' ? DOCS : `${DOCS}/${r}`
    for (const c of [`${stem}.md`, `${stem}.mdx`, `${stem}/index.md`, `${stem}/index.mdx`]) if (exists(c)) return c
    return null
  }
  for (const [file, text] of pages) {
    if (!shipped.has(file)) continue
    text.split(/\r?\n/).forEach((line, i) => {
      for (const m of line.matchAll(LINK)) {
        const target = targetOf(m[1])
        if (target && !shipped.has(target)) found.push({ file, line: i + 1, route: m[1], target })
      }
    })
  }
  return found
}

async function readPages(root) {
  const pages = new Map()
  const walk = async (dir) => {
    for (const e of await readdir(path.join(root, dir), { withFileTypes: true })) {
      const rel = `${dir}/${e.name}`
      if (e.isDirectory()) await walk(rel)
      else if (/\.mdx?$/.test(e.name)) pages.set(rel, await readFile(path.join(root, rel), 'utf8'))
    }
  }
  await walk(DOCS)
  return pages
}

async function main() {
  const root = fileURLToPath(new URL('../../', import.meta.url))
  try { await access(path.join(root, 'scripts/export-public.sh')) } catch {
    console.log('withheld-links: no export script here (a public tree ships every page); nothing to check')
    return
  }
  const manifest = execFileSync('bash', ['scripts/export-public.sh', '--manifest'], { cwd: root, encoding: 'utf8', maxBuffer: 1 << 28, stdio: ['ignore', 'pipe', 'ignore'] })
  const shipped = new Set(manifest.split('\n').map((l) => l.trim()).filter(Boolean))
  const pages = await readPages(root)
  const bad = withheldLinks(pages, shipped)
  if (bad.length) {
    for (const b of bad) console.error(`✗ withheld-links: ${b.file}:${b.line} links ${b.route} (${b.target}), a page the Community export withholds; name the page and its edition without a link`)
    process.exit(1)
  }
  console.log(`✓ withheld-links: no shipped page links to a withheld page (${pages.size} pages read)`)
}

if (process.argv[1] && fileURLToPath(import.meta.url) === path.resolve(process.argv[1])) await main()
