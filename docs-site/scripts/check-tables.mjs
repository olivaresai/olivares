// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// test:tables — a blank line between two rows of a Markdown table splits the table: the rows after it stop
// rendering as rows. A merge of two edits can leave one. This check reads the docs-site pages (every language),
// the public root *.md files and docs/**/*.md, and fails on a row, a blank line, then another row that is not the
// header of a new table (a header is followed by its separator row).

import { readdir, readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import path from 'node:path'

const isRow = (l) => l.trimStart().startsWith('|')
const isSeparator = (l) => /^\s*\|[\s:|-]*-[\s:|-]*$/.test(l)

// Returns the 1-based line numbers of the blank lines that split a table.
export function tableBreaks(text) {
  const lines = text.split(/\r?\n/)
  const found = []
  let fence = false
  for (let i = 0; i < lines.length - 1; i++) {
    if (/^\s*(```|~~~)/.test(lines[i])) fence = !fence
    if (fence || i === 0) continue
    if (lines[i].trim() === '' && isRow(lines[i - 1]) && isRow(lines[i + 1]) && !(i + 2 < lines.length && isSeparator(lines[i + 2]))) {
      found.push(i + 1)
    }
  }
  return found
}

async function walk(dir, out, filter) {
  let entries
  try { entries = await readdir(dir, { withFileTypes: true }) } catch { return }
  for (const e of entries) {
    const p = path.join(dir, e.name)
    if (e.isDirectory()) { if (e.name !== 'node_modules' && e.name !== 'archive') await walk(p, out, filter) }
    else if (filter(e.name)) out.push(p)
  }
}

async function main() {
  const root = fileURLToPath(new URL('../../', import.meta.url))
  const files = []
  await walk(path.join(root, 'docs-site/src/content/docs'), files, (n) => /\.mdx?$/.test(n))
  await walk(path.join(root, 'docs'), files, (n) => n.endsWith('.md'))
  // The internal root files are not public text (the names gate skips the same ones).
  const INTERNAL = /^(AGENTS|CLAUDE|CODEX|ESTADO-PROYECTO|PLAN-DESARROLLO|SESIONES-ACTIVAS)\.md$/
  for (const n of await readdir(root)) if (n.endsWith('.md') && !INTERNAL.test(n)) files.push(path.join(root, n))
  let bad = 0
  for (const f of files) {
    for (const n of tableBreaks(await readFile(f, 'utf8'))) {
      console.error(`✗ tables: ${path.relative(root, f)}:${n} a blank line splits a table`)
      bad++
    }
  }
  if (bad) process.exit(1)
  console.log(`✓ tables: no blank line splits a table (${files.length} files read)`)
}

if (process.argv[1] && fileURLToPath(import.meta.url) === path.resolve(process.argv[1])) await main()
