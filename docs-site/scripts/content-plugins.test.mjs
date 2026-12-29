// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// test:content-plugins -- screenshots become framed figures with a size, and tables get a frame that scrolls.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { satteri } from '@astrojs/markdown-satteri'
import { withBreaks } from '../src/api-path-breaks.mjs'
import { framed, imageSize, screenshotsPlugin } from '../src/screenshots-plugin.mjs'
import { inlineCodePlugin } from '../src/inline-code-plugin.mjs'
import { linkListPlugin } from '../src/link-list-plugin.mjs'
import { tableScrollPlugin } from '../src/table-scroll-plugin.mjs'

const PAIR = [
  '<img class="light:sl-hidden" src="/console/health-dark.png" alt="Health">',
  '<img class="dark:sl-hidden" src="/console/health-light.png" alt="Health" />',
].join('\n')
const size = () => ({ width: 1440, height: 900 })

test('a pair of theme images becomes one figure, and each image has its size', () => {
  const html = framed(PAIR, size)
  assert.match(html, /^<figure class="olv-shot"><img [^>]+><img [^>]+><\/figure>$/)
  assert.equal(html.match(/width="1440" height="900" loading="lazy" decoding="async">/g).length, 2)
  assert.equal(html.match(/class="(?:light|dark):sl-hidden"/g).length, 2)
})

test('two pairs in one block become two figures', () => {
  const html = framed(`${PAIR}\n${PAIR.replaceAll('health', 'security')}`, size)
  assert.equal(html.match(/<figure class="olv-shot"><img [^>]+health-dark[^>]+><img [^>]+health-light[^>]+><\/figure>/g).length, 1)
  assert.equal(html.match(/<figure class="olv-shot"><img [^>]+security-dark[^>]+><img [^>]+security-light[^>]+><\/figure>/g).length, 1)
})

test('two theme images that are not one image stop the build', () => {
  assert.throws(() => framed(PAIR.replace('health-light', 'security-light'), size), /not the two themes of one image/)
  assert.throws(() => framed(PAIR.replace('health-light', 'health-dark'), size), /not the two themes of one image/)
})

test('other HTML is left alone', () => {
  assert.equal(framed('<img src="/a.png" alt="">', size), null)
  assert.equal(framed('<img src="/a.png" alt=""><img src="/b.png" alt="">', size), null)
  assert.equal(framed(`<p>${PAIR}</p>`, size), null)
  assert.equal(framed('<!-- olv-check: skip -->', size), null)
})

test('the size of a PNG, a WebP and an SVG is read from the file', () => {
  const png = Buffer.alloc(24)
  png.write('\x89PNG', 0, 'latin1')
  png.writeUInt32BE(2880, 16)
  png.writeUInt32BE(1800, 20)
  assert.deepEqual(imageSize(png, 'a.png'), { width: 2880, height: 1800 })
  const webp = Buffer.alloc(30)
  webp.write('RIFF', 0, 'latin1')
  webp.write('WEBPVP8 ', 8, 'latin1')
  webp.writeUInt16LE(1440, 26)
  webp.writeUInt16LE(900, 28)
  assert.deepEqual(imageSize(webp, 'a.webp'), { width: 1440, height: 900 })
  assert.deepEqual(imageSize(Buffer.from('<svg xmlns="x" viewBox="0 0 1200 640">'), 'a.svg'), { width: 1200, height: 640 })
  assert.throws(() => imageSize(Buffer.from('not an image'), 'a.png'), /could not be read/)
})

const processor = satteri({
  mdastPlugins: [screenshotsPlugin()],
  hastPlugins: [tableScrollPlugin(), inlineCodePlugin(), linkListPlugin()],
})
const rendered = async (markdown) => (await (await processor.createRenderer({ syntaxHighlight: false })).render(markdown)).code

test('the Markdown processor applies the plugins', async () => {
  const html = await rendered(`Text.\n\n${PAIR}\n\n| A | B |\n| --- | --- |\n| 1 | 2 |\n`)
  assert.equal(html.match(/<figure class="olv-shot">/g)?.length, 1)
  assert.match(html, /<div class="olv-table"><table>[\s\S]*<\/table><\/div>/)
})

test('a list of links alone is laid out in columns; a list with other text is not', async () => {
  const links = (n) => Array.from({ length: n }, (_, i) => `- [Guide ${i}](/how-to/${i}/)`).join('\n')
  assert.match(await rendered(links(4)), /<ul class="olv-links">\s*<li><a href="\/how-to\/0\/">/)
  assert.match(await rendered(links(4).replaceAll('\n', '\n\n')), /<ul class="olv-links">/)
  assert.doesNotMatch(await rendered(links(3)), /olv-links/)
  assert.doesNotMatch(await rendered(`${links(4)}: what it does`), /olv-links/)
  assert.doesNotMatch(await rendered(`${links(4)}\n  - [Part](/how-to/part/)`), /olv-links/)
})

test('short inline code that could break after a hyphen stays on one line; long code and code blocks do not change', async () => {
  const html = await rendered(
    'Use `--data-dir` or `sudo`. The license is **AGPL-3.0-only**, not a **self-hosted** or **open-source license**.\n\n| A |\n| --- |\n| `kimi-code` |\n\n`GET /v1/m/session-cockpit/runs/events`\n\n```sh\nls -l\n```\n',
  )
  assert.match(html, /<code class="olv-word">--data-dir<\/code>/)
  assert.match(html, /<code class="olv-word">kimi-code<\/code>/)
  assert.match(html, /<code>sudo<\/code>/)
  assert.match(html, /<code>GET \/v1\/m\/session-cockpit\/runs\/events<\/code>/)
  assert.match(html, /<strong class="olv-word">AGPL-3.0-only<\/strong>/)
  assert.match(html, /<strong>open-source license<\/strong>/)
  assert.equal(html.match(/olv-word/g).length, 4)
})

test('an API path of the sidebar can break after a slash; the other links do not change', () => {
  const link = (label) => ({ type: 'link', label, href: '/x/' })
  const [group] = withBreaks([{ type: 'group', label: 'a/b', entries: [link('/v1/console/{id}'), link('/healthz'), link('Read/write')] }])
  assert.deepEqual(
    group.entries.map((entry) => entry.label),
    ['/v1/\u200bconsole/\u200b{id}', '/healthz', 'Read/write'],
  )
  assert.equal(group.label, 'a/b')
})
