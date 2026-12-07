// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// test:autolinks -- placeholder, RFC 2606 example, and loopback bare autolinks
// become plain text while explicit links and real URLs stay clickable links.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { isPlaceholderUrl, noPlaceholderAutolinksPlugin } from '../src/no-placeholder-autolinks-plugin.mjs'

function visit(node) {
  const calls = []
  noPlaceholderAutolinksPlugin().link(node, { replaceNode: (_node, next) => calls.push(next) })
  return calls
}

test('identifies RFC 2606 example, loopback, and angle-bracket placeholder URLs', () => {
  for (const url of [
    'https://git.example.com/team/app.git',
    'https://127.0.0.1:8443',
    'http://localhost:8443/v1/health',
    'https://[::1]:8443',
    'https://github.com/&lt;owner&gt;/&lt;repo',
    'https://github.com/<owner>/<repo>',
    'https://github.com/%3Cowner%3E/%3Crepo%3E',
    'https://app.larkspur.example/hook',
    'https://engine.lan:8443',
  ]) {
    assert.equal(isPlaceholderUrl(url), true, `expected placeholder: ${url}`)
  }
})

test('leaves real public URLs and relative paths alone', () => {
  for (const url of [
    'https://olivares.ai',
    'https://docs.olivares.ai/start/quickstart/',
    'https://github.com/olivaresai/olivares',
    'https://packages.olivares.ai/apt',
    '/reference/cli/',
    '#browsersession',
  ]) {
    assert.equal(isPlaceholderUrl(url), false, `expected real URL: ${url}`)
  }
})

test('replaces bare placeholder autolinks with plain text nodes', () => {
  assert.deepEqual(
    visit({
      type: 'link',
      url: 'https://git.example.com/team/app.git',
      children: [{ type: 'text', value: 'https://git.example.com/team/app.git' }],
    }),
    [{ type: 'text', value: 'https://git.example.com/team/app.git' }],
  )

  assert.deepEqual(
    visit({
      type: 'link',
      url: 'https://127.0.0.1:8443',
      children: [{ type: 'text', value: 'https://127.0.0.1:8443' }],
    }),
    [{ type: 'text', value: 'https://127.0.0.1:8443' }],
  )

  // GFM autolinks over HTML-escaped placeholders keep &lt; in url while text decodes to <.
  assert.deepEqual(
    visit({
      type: 'link',
      url: 'https://github.com/&lt;owner&gt;/&lt;repo',
      children: [{ type: 'text', value: 'https://github.com/<owner>/<repo' }],
    }),
    [{ type: 'text', value: 'https://github.com/<owner>/<repo' }],
  )
})

test('preserves explicit Markdown links and real bare autolinks', () => {
  assert.deepEqual(
    visit({
      type: 'link',
      url: 'https://127.0.0.1:8443',
      children: [{ type: 'text', value: 'local engine' }],
    }),
    [],
  )

  assert.deepEqual(
    visit({
      type: 'link',
      url: 'https://127.0.0.1:8443',
      title: 'Local',
      children: [{ type: 'text', value: 'https://127.0.0.1:8443' }],
    }),
    [],
  )

  assert.deepEqual(
    visit({
      type: 'link',
      url: 'https://docs.olivares.ai/',
      children: [{ type: 'text', value: 'https://docs.olivares.ai/' }],
    }),
    [],
  )
})
