// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A guide embeds a screenshot or a diagram as two <img> lines, one for each theme. This plugin turns each such
// pair into one framed figure and gives each image the size of its file, so the page does not move when the
// image loads. The Markdown stays plain, in every language, and llms-full.txt reads it as before.

import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

const PUBLIC_DIR = fileURLToPath(new URL('../public', import.meta.url))
const IMG = /<img\b[^>]*>/g
const FOLLOWS_THEME = /\bclass="(?:light|dark):sl-hidden"/

/** The width and height in pixels of a PNG, WebP or SVG file. */
export function imageSize(bytes, name) {
  if (name.endsWith('.png') && bytes.toString('latin1', 1, 4) === 'PNG') {
    return { width: bytes.readUInt32BE(16), height: bytes.readUInt32BE(20) }
  }
  if (name.endsWith('.webp') && bytes.toString('latin1', 8, 12) === 'WEBP') {
    const kind = bytes.toString('latin1', 12, 16)
    if (kind === 'VP8X') return { width: 1 + bytes.readUIntLE(24, 3), height: 1 + bytes.readUIntLE(27, 3) }
    if (kind === 'VP8L') {
      const bits = bytes.readUInt32LE(21)
      return { width: 1 + (bits & 0x3fff), height: 1 + ((bits >> 14) & 0x3fff) }
    }
    if (kind === 'VP8 ') return { width: bytes.readUInt16LE(26) & 0x3fff, height: bytes.readUInt16LE(28) & 0x3fff }
  }
  if (name.endsWith('.svg')) {
    const box = bytes.toString('utf8').match(/<svg\b[^>]*\bviewBox="[\d.-]+ [\d.-]+ ([\d.]+) ([\d.]+)"/)
    if (box) return { width: Math.round(Number(box[1])), height: Math.round(Number(box[2])) }
  }
  throw new Error(`screenshots: the size of ${name} could not be read`)
}

const sizes = new Map()
/** The size of a file of public/, read once for each build. */
export function publicImageSize(src) {
  if (!sizes.has(src)) sizes.set(src, imageSize(readFileSync(PUBLIC_DIR + src), src))
  return sizes.get(src)
}

/** One framed figure for each pair of a block that holds only theme images, or null for any other HTML. */
export function framed(html, sizeOf = publicImageSize) {
  const images = html.match(IMG) ?? []
  if (images.length === 0 || images.length % 2 || html.replace(IMG, '').trim() !== '') return null
  if (!images.every((tag) => FOLLOWS_THEME.test(tag))) return null
  const figures = []
  for (let i = 0; i < images.length; i += 2) {
    const pair = images.slice(i, i + 2)
    const sources = pair.map((tag) => tag.match(/\bsrc="([^"]+)"/)?.[1] ?? '')
    const names = sources.map((src) => src.replace(/-(?:dark|light)(?=\.\w+$)/, ''))
    if (!names[0] || names[0] !== names[1] || sources[0] === sources[1]) {
      throw new Error(`screenshots: ${sources.join(' and ')} are not the two themes of one image`)
    }
    const sized = pair.map((tag, n) => {
      const { width, height } = sizeOf(sources[n])
      return tag.replace(/\s*\/?>$/, ` width="${width}" height="${height}" loading="lazy" decoding="async">`)
    })
    const diagram = names[0].startsWith('/diagrams/') ? ' olv-shot-diagram' : ''
    figures.push(`<figure class="olv-shot${diagram}">${sized.join('')}</figure>`)
  }
  return figures.join('')
}

export function screenshotsPlugin() {
  return {
    // Astro keys its content cache on this name: change the number when the output changes.
    name: 'olivares-screenshots-2',
    html(node, ctx) {
      const next = framed(node.value ?? '')
      if (next) ctx.replaceNode(node, { type: 'html', value: next })
    },
  }
}
