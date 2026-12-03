// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import test from 'node:test'
import assert from 'node:assert/strict'
import { withheldLinks } from './check-withheld-links.mjs'

const D = 'docs-site/src/content/docs'
const pages = (o) => new Map(Object.entries(o).map(([k, v]) => [`${D}/${k}`, v]))
const ship = (...k) => new Set(k.map((x) => `${D}/${x}`))

test('a shipped page linking to a withheld page is found with file, line and target', () => {
  const p = pages({ 'a.md': 'one\nsee [it](/reference/b/)\n', 'reference/b.md': 'x' })
  const r = withheldLinks(p, ship('a.md'))
  assert.equal(r.length, 1)
  assert.deepEqual([r[0].line, r[0].route, r[0].target], [2, '/reference/b/', `${D}/reference/b.md`])
})
test('a link between two shipped pages passes', () => {
  assert.deepEqual(withheldLinks(pages({ 'a.md': '[b](/b/)', 'b.md': 'x' }), ship('a.md', 'b.md')), [])
})
test('a withheld page may link anywhere', () => {
  assert.deepEqual(withheldLinks(pages({ 'a.md': '[b](/b/)', 'b.md': 'x' }), ship('b.md')), [])
})
test('an anchor, an index page and an href are read; a link to no page is not this check', () => {
  const p = pages({ 'a.md': '[x](/c/#h) <a href="/d/">d</a> [none](/nowhere/)', 'c/index.mdx': 'x', 'd.md': 'x' })
  assert.deepEqual(withheldLinks(p, ship('a.md')).map((b) => b.route), ['/c/', '/d/'])
})
test('the docs home link (/) resolves to index.mdx', () => {
  const p = pages({ 'a.md': '[home](/)', 'index.mdx': 'x' })
  assert.deepEqual(withheldLinks(p, ship('a.md', 'index.mdx')), [])
  assert.equal(withheldLinks(p, ship('a.md')).length, 1)
})
