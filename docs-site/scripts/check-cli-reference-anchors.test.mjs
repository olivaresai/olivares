// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import assert from 'node:assert/strict'
import { test } from 'node:test'

import { commandLinks, danglingAnchors } from './check-cli-reference-anchors.mjs'

test('a link to a heading id, derived or stated, lands', () => {
  const html =
    '<a href="#command-olivares-audit">a</a><a href="#command-enterprise">e</a>' +
    '<h4 id="command-olivares-audit">Command: olivares audit</h4><h4 id="command-enterprise">Command: olivares enterprise</h4>'
  assert.deepEqual(danglingAnchors(html), { links: 2, dangling: [] })
  assert.equal(commandLinks(html), 2)
})

test('a link to an id the page does not have is named', () => {
  const html = '<a href="#command-olivares-gone">g</a><h4 id="command-olivares-audit">x</h4>'
  assert.deepEqual(danglingAnchors(html).dangling, ['command-olivares-gone'])
})
