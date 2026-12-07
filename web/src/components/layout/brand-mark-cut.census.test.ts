// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE MARK HAS FOUR ROWS, AT EVERY SIZE. The Ledger O is an arc and four rows, the second one
// orange, as BrandMark draws it (brand.tsx). The three-row «compact» cut, whose orange row is the
// first, was retired and is never used, at any size; it still sits in the brand kit under design/,
// which ships nothing. It came back once anyway: public/favicon-16.png, the tab icon of every 1x
// screen, was a copy of the brand kit's ledger-favicon-16.png, while the 32 and 48 pixel icons
// beside it had four rows.
//
// This census reads every image the product, its documentation site, the repository page and the
// server's logo package ship, and fails on the retired cut in two forms:
//   - drawn: an SVG or a source that draws a row of the retired geometry (y 11, 16 and 21);
//   - painted: a PNG (or an ICO's PNG image) whose orange row has no ink row above it. In the four
//     rows a neutral row sits above the orange one; in the retired cut the orange row is the top.
// A full-size capture of the console (wider or taller than 1280 pixels) is not brand artwork: it
// shows the mark among orange buttons and is replaced from the release's own captures. An image
// with no orange row (a one-color mark, a background) has nothing to judge.
//
// The detector is shown to fail first: the retired cut drawn at sizes from 16 to 180 pixels by the
// same generator as the console's icons (web/scripts/pwa-icons.mjs) must be found, and the four
// rows at the same sizes must pass.
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import { inflateSync } from 'node:zlib'
import { describe, expect, it } from 'vitest'
import {
  drawFavicon,
  INK,
  ORANGE,
  type Row,
} from '../../../scripts/pwa-icons.mjs'

const ROOT = resolve(__dirname, '../../../..')

// What ships an image of the mark, or the code that draws it: the console's public files and
// layout, the documentation site's public files and assets, the repository page, the server's logo
// package, the e-mails and the license portal. design/ is the brand kit: it ships nothing.
const SHIPPED = [
  'web/public',
  'web/src/components/layout',
  'docs-site/public',
  'docs-site/src/assets',
  '.github/assets',
  'appliance/logos',
  'packaging/email',
  'commercial/license-worker/src/portal',
]
const SKIP_DIRS = new Set(['node_modules', 'dist', '.astro', 'coverage'])
const CAPTURE_SIDE = 1280

// The retired cut, as the brand kit's ledger-compact.svg and ledger-favicon.svg draw it.
const RETIRED_ROWS: readonly Row[] = [
  { x1: 8.4, x2: 14, y: 11, w: 3.1, color: ORANGE },
  { x1: 8.4, x2: 15, y: 16, w: 3, color: INK },
  { x1: 8.4, x2: 14, y: 21, w: 3, color: INK },
]
// A row of the retired geometry in path data: a move to x 8.4 at y 11, 16 or 21, then a line to x 14 or 15.
const RETIRED_PATH = /M\s*8\.4[\s,]+(?:11|16|21)\s*H\s*1[45]\b/

function walk(dir: string, out: string[] = []): string[] {
  let names: string[]
  try {
    names = readdirSync(dir)
  } catch {
    return out
  }
  for (const name of names) {
    if (SKIP_DIRS.has(name)) continue
    const path = join(dir, name)
    if (statSync(path).isDirectory()) walk(path, out)
    else out.push(path)
  }
  return out
}

interface Image {
  width: number
  height: number
  // RGBA, 4 bytes per pixel.
  rgba: Uint8Array
}

// decodePng reads an 8-bit, non-interlaced RGB or RGBA PNG; anything else is a failure to look,
// never a pass.
function decodePng(data: Uint8Array): Image {
  const view = Buffer.from(data)
  if (view.readUInt32BE(0) !== 0x89504e47) throw new Error('not a PNG')
  let at = 8
  let width = 0
  let height = 0
  let colorType = -1
  const idat: Buffer[] = []
  while (at < view.length) {
    const length = view.readUInt32BE(at)
    const type = view.toString('ascii', at + 4, at + 8)
    const body = view.subarray(at + 8, at + 8 + length)
    if (type === 'IHDR') {
      width = body.readUInt32BE(0)
      height = body.readUInt32BE(4)
      const depth = body[8]
      colorType = body[9]
      if (depth !== 8 || (colorType !== 2 && colorType !== 6) || body[12] !== 0)
        throw new Error(
          `cannot look: bit depth ${depth}, color type ${colorType}, interlace ${body[12]}`,
        )
    }
    if (type === 'IDAT') idat.push(body)
    at += 12 + length
  }
  const channels = colorType === 6 ? 4 : 3
  const stride = width * channels
  const raw = inflateSync(Buffer.concat(idat))
  const rgba = new Uint8Array(width * height * 4)
  let prev = new Uint8Array(stride)
  for (let y = 0; y < height; y++) {
    const filter = raw[y * (stride + 1)]
    const line = Uint8Array.from(
      raw.subarray(y * (stride + 1) + 1, (y + 1) * (stride + 1)),
    )
    for (let i = 0; i < stride; i++) {
      const a = i >= channels ? line[i - channels] : 0
      const b = prev[i]
      const c = i >= channels ? prev[i - channels] : 0
      let add = 0
      if (filter === 1) add = a
      else if (filter === 2) add = b
      else if (filter === 3) add = (a + b) >> 1
      else if (filter === 4) {
        const p = a + b - c
        const pa = Math.abs(p - a)
        const pb = Math.abs(p - b)
        const pc = Math.abs(p - c)
        add = pa <= pb && pa <= pc ? a : pb <= pc ? b : c
      }
      line[i] = (line[i] + add) & 0xff
    }
    for (let x = 0; x < width; x++) {
      const o = (y * width + x) * 4
      rgba[o] = line[x * channels]
      rgba[o + 1] = line[x * channels + 1]
      rgba[o + 2] = line[x * channels + 2]
      rgba[o + 3] = channels === 4 ? line[x * channels + 3] : 255
    }
    prev = line
  }
  return { width, height, rgba }
}

// The PNG images of an ICO file; an image stored as a bitmap is a failure to look.
function icoImages(data: Buffer): Buffer[] {
  const count = data.readUInt16LE(4)
  const images: Buffer[] = []
  for (let i = 0; i < count; i++) {
    const size = data.readUInt32LE(6 + 16 * i + 8)
    const offset = data.readUInt32LE(6 + 16 * i + 12)
    const image = data.subarray(offset, offset + size)
    if (image.readUInt32BE(0) !== 0x89504e47)
      throw new Error('cannot look: an ICO image that is not a PNG')
    images.push(image)
  }
  return images
}

type Verdict = 'four rows' | 'retired cut' | 'no orange row' | 'capture'

// judge finds the mark's orange row (the largest run of brand orange shaped like a row) and asks
// whether a neutral ink row stands above it, over the row's left half (the arc is to the right).
function judge({ width, height, rgba }: Image): Verdict {
  if (Math.max(width, height) > CAPTURE_SIDE) return 'capture'
  const at = (x: number, y: number) => {
    const o = (y * width + x) * 4
    return [rgba[o], rgba[o + 1], rgba[o + 2], rgba[o + 3]] as const
  }
  type Px = readonly [number, number, number, number]
  const orange = ([r, g, b, a]: Px) =>
    a >= 128 && r >= 170 && r - b >= 90 && g >= 0.3 * r && g <= 0.8 * r
  const warm = ([r, g, b, a]: Px) => a >= 64 && r - b >= 40 && r >= g && g >= b
  const neutral = ([r, g, b]: Px) => Math.max(r, g, b) - Math.min(r, g, b) <= 40
  const luminance = ([r, g, b]: Px) => 0.2126 * r + 0.7152 * g + 0.0722 * b

  const seen = new Uint8Array(width * height)
  let best: [number, number][] = []
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      if (seen[y * width + x] || !orange(at(x, y))) continue
      const part: [number, number][] = []
      const stack: [number, number][] = [[x, y]]
      seen[y * width + x] = 1
      while (stack.length) {
        const [px, py] = stack.pop()!
        part.push([px, py])
        for (const [dx, dy] of [
          [1, 0],
          [-1, 0],
          [0, 1],
          [0, -1],
        ]) {
          const qx = px + dx
          const qy = py + dy
          if (qx < 0 || qy < 0 || qx >= width || qy >= height) continue
          if (seen[qy * width + qx] || !orange(at(qx, qy))) continue
          seen[qy * width + qx] = 1
          stack.push([qx, qy])
        }
      }
      if (part.length > best.length) best = part
    }
  }
  if (best.length === 0) return 'no orange row'
  const xs = best.map(([x]) => x)
  const ys = best.map(([, y]) => y)
  const x0 = Math.min(...xs)
  const x1 = Math.max(...xs)
  let y0 = Math.min(...ys)
  let y1 = Math.max(...ys)
  const rowLike =
    x0 > 0 &&
    y0 > 0 &&
    x1 < width - 1 &&
    y1 < height - 1 &&
    x1 - x0 + 1 >= 1.5 * (y1 - y0 + 1) &&
    x1 - x0 + 1 <= 8 * (y1 - y0 + 1)
  // A stripe or a bar across the image is decoration, not the mark's row.
  if (!rowLike) return 'no orange row'
  const columns: number[] = []
  for (let x = x0; x < x0 + Math.max(1, (x1 - x0 + 1) >> 1); x++)
    columns.push(x)
  // The orange row's antialiased edge belongs to it, not to a row above or below.
  while (y0 > 0 && columns.some((x) => warm(at(x, y0 - 1)))) y0--
  while (y1 < height - 1 && columns.some((x) => warm(at(x, y1 + 1)))) y1++
  const band = y1 - y0 + 1
  const inkAt = (y: number) => {
    const row = Array.from({ length: width }, (_, x) => at(x, y))
    const opaque = row.filter((p) => p[3] >= 200).map(luminance)
    opaque.sort((a, b) => a - b)
    // On an opaque ground, ink is what stands out of the row's median; on a clear one, any
    // neutral paint is ink.
    const ground =
      opaque.length >= width / 2 ? opaque[opaque.length >> 1] : null
    return columns.some((x) => {
      const p = row[x]
      return (
        p[3] >= 128 &&
        neutral(p) &&
        (ground === null || Math.abs(luminance(p) - ground) >= 40)
      )
    })
  }
  for (let y = y0 - 1; y >= Math.max(0, y0 - 2 * band); y--) {
    if (inkAt(y)) return 'four rows'
  }
  return 'retired cut'
}

describe('the brand mark: four rows at every size, never the retired cut', () => {
  const sizes = [16, 22, 24, 32, 48, 64, 128, 180]

  it.each(sizes)('finds the retired cut drawn at %i pixels', (size) => {
    expect(judge(decodePng(drawFavicon(size, RETIRED_ROWS)))).toBe(
      'retired cut',
    )
  })

  it.each(sizes)('passes the four rows drawn at %i pixels', (size) => {
    expect(judge(decodePng(drawFavicon(size)))).toBe('four rows')
  })

  const files = SHIPPED.flatMap((dir) => walk(join(ROOT, dir)))

  it('paints no shipped image with the retired cut', () => {
    const rasters = files.filter((f) => /\.(png|ico)$/i.test(f))
    expect(rasters.length).toBeGreaterThan(20)
    const retired: string[] = []
    let judged = 0
    for (const file of rasters) {
      const data = readFileSync(file)
      const images = /\.ico$/i.test(file) ? icoImages(data) : [data]
      images.forEach((image, i) => {
        const verdict = judge(decodePng(image))
        if (verdict === 'four rows') judged++
        if (verdict === 'retired cut')
          retired.push(
            `${relative(ROOT, file)}${images.length > 1 ? `#${i}` : ''}`,
          )
      })
    }
    expect(retired).toEqual([])
    // The console's own icons are among what was judged, so an empty list is a measure.
    expect(judged).toBeGreaterThan(10)
  })

  it('draws no row of the retired geometry in any shipped SVG or source', () => {
    const drawn = files
      .filter((f) => /\.(svg|tsx?|mjs|html|astro|css|py)$/i.test(f))
      .filter((f) => RETIRED_PATH.test(readFileSync(f, 'utf8')))
      .map((f) => relative(ROOT, f))
    expect(drawn).toEqual([])
  })
})
