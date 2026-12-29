// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// test:home -- a wrapped command breaks between words or after a slash, and its text stays the same.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ExpressiveCode } from '@astrojs/starlight/expressive-code'
import { toHtml, toText } from '@astrojs/starlight/expressive-code/hast'
import ecConfig from '../ec.config.mjs'
import { INSTALL_COMMANDS } from '../src/docs-map.mjs'

const engine = new ExpressiveCode({ ...ecConfig, defaultProps: { wrap: true, hangingIndent: 2 } })
const render = async (code, props = {}) => {
  const { renderedGroupAst } = await engine.render({ code, language: 'sh', props })
  return renderedGroupAst
}
/** The lines of a block, with `¦` where a long word may break and `[…]` around a word that stays whole. */
const lines = (html) =>
  [...html.matchAll(/<div class="code">(.*?)<\/div>/gs)].map(([, line]) =>
    line
      .replaceAll('<wbr>', '¦')
      .replace(/<span class="olv-word">([^<]*)<\/span>/g, '[$1]')
      .replace(/<[^>]+>/g, '')
      .replaceAll('&#x26;', '&'),
  )

test('the install commands break after a slash, never inside a file name or an option', async () => {
  const [install, firstBoot] = lines(toHtml(await render(INSTALL_COMMANDS.join('\n'))))
  assert.equal(install, 'curl [-fsSL] https://olivares.ai/¦olivares/¦install.sh | sudo sh')
  assert.equal(firstBoot, 'sudo olivares [first-boot] [--data-dir=/var/lib/olivares] [--new-token]')
})

test('the text of the block and of its copy button does not change', async () => {
  const code = INSTALL_COMMANDS.join('\n')
  const block = await render(code)
  assert.equal(lines(toHtml(block)).join('\n').replace(/[¦[\]]/g, ''), code)
  assert.ok(!toText(block).includes('\u200b'))
})

test('a long word with no slash, a short line and a block that does not wrap stay as they are', async () => {
  const token = 'x'.repeat(60)
  assert.deepEqual(lines(toHtml(await render(`echo ${token}`))), [`echo ${token}`])
  assert.deepEqual(lines(toHtml(await render('sudo systemctl daemon-reload'))), ['sudo systemctl daemon-reload'])
  const plain = toHtml(await render(INSTALL_COMMANDS[0], { wrap: false }))
  assert.ok(!/<wbr>|olv-word/.test(plain))
})

test('a path breaks only between two names: not after its first slash, nor inside https://', async () => {
  const [line] = lines(toHtml(await render('cp /srv/tools/grok-home/.grok/config.toml https://example.com/v1/invites/accept')))
  assert.equal(line, 'cp /srv/¦tools/¦[grok-home/]¦.grok/¦config.toml https://example.com/¦v1/¦invites/¦accept')
})
