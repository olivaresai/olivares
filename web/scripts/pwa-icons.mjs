// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Draws the installed console's icons (public/icon-192.png, icon-512.png and
// apple-touch-icon.png) from the geometry of public/favicon.svg: the Ledger O on the brand's
// dark ground, scaled to sit inside the 80% circle a maskable icon keeps safe. It also draws
// public/favicon-16.png, the tab icon of a 1x screen: the same four rows, the second one orange,
// on the rounded dark tile of favicon-32.png and favicon-48.png. Node's standard library only;
// run it again when the mark changes:
//
//   node scripts/pwa-icons.mjs
//
// The module exports its drawing so a test can draw the mark, and the retired three-row cut,
// at any size (src/components/layout/brand-mark-cut.census.test.ts).
import { writeFileSync } from 'node:fs'
import { deflateSync } from 'node:zlib'
import { fileURLToPath } from 'node:url'

const GROUND = [0x0a, 0x0a, 0x0a]
export const INK = [0xfa, 0xfa, 0xf9]
export const ORANGE = [0xf0, 0x80, 0x00]

// favicon.svg, in its own units: the arc is centred on (16, 16) with radius 10.5 and runs
// clockwise from the top to the bottom; each row is a round-capped line.
const ARC = { cx: 16, cy: 16, r: 10.5, w: 3 }
export const ROWS = [
  { x1: 8.4, x2: 13.2, y: 10.5, w: 2.6, color: INK },
  { x1: 8.4, x2: 15.4, y: 14.5, w: 3.1, color: ORANGE },
  { x1: 8.4, x2: 15, y: 18.5, w: 2.6, color: INK },
  { x1: 8.4, x2: 13.4, y: 22.5, w: 2.6, color: INK },
]
// The mark's own centre, which goes to the middle of the icon.
const MARK_CENTER = { x: 17.5, y: 16 }
// 40 icon-widths of the mark's units across the canvas keep its 16-unit half-diagonal inside
// 0.4 of the canvas, the radius of the maskable safe zone.
const UNITS_ACROSS = 40

const distToSegment = (px, py, x1, y1, x2, y2) => {
  const dx = x2 - x1
  const dy = y2 - y1
  const t = Math.max(
    0,
    Math.min(1, ((px - x1) * dx + (py - y1) * dy) / (dx * dx + dy * dy || 1)),
  )
  return Math.hypot(px - (x1 + t * dx), py - (y1 + t * dy))
}

// Distance to the arc's stroke centre line: the right half circle, with round caps at its ends.
const distToArc = (x, y) => {
  if (x >= ARC.cx) return Math.abs(Math.hypot(x - ARC.cx, y - ARC.cy) - ARC.r)
  return Math.min(
    Math.hypot(x - ARC.cx, y - (ARC.cy - ARC.r)),
    Math.hypot(x - ARC.cx, y - (ARC.cy + ARC.r)),
  )
}

// colorAt is the icon's colour at one point of the mark's units.
const colorAt = (x, y) => {
  for (const row of ROWS) {
    if (distToSegment(x, y, row.x1, row.y, row.x2, row.y) <= row.w / 2)
      return row.color
  }
  return distToArc(x, y) <= ARC.w / 2 ? INK : GROUND
}

const SAMPLES = 4

const render = (size) => {
  const scale = UNITS_ACROSS / size
  const raw = Buffer.alloc((size * 3 + 1) * size)
  for (let py = 0; py < size; py++) {
    raw[py * (size * 3 + 1)] = 0 // filter: none
    for (let px = 0; px < size; px++) {
      const sum = [0, 0, 0]
      for (let sy = 0; sy < SAMPLES; sy++) {
        for (let sx = 0; sx < SAMPLES; sx++) {
          const x =
            MARK_CENTER.x + (px + (sx + 0.5) / SAMPLES - size / 2) * scale
          const y =
            MARK_CENTER.y + (py + (sy + 0.5) / SAMPLES - size / 2) * scale
          const c = colorAt(x, y)
          sum[0] += c[0]
          sum[1] += c[1]
          sum[2] += c[2]
        }
      }
      const at = py * (size * 3 + 1) + 1 + px * 3
      for (let i = 0; i < 3; i++)
        raw[at + i] = Math.round(sum[i] / (SAMPLES * SAMPLES))
    }
  }
  return png(size, raw)
}

const crcTable = Array.from({ length: 256 }, (_, n) => {
  let c = n
  for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
  return c >>> 0
})
const crc32 = (buf) => {
  let c = 0xffffffff
  for (const b of buf) c = crcTable[(c ^ b) & 0xff] ^ (c >>> 8)
  return (c ^ 0xffffffff) >>> 0
}
const chunk = (type, data) => {
  const body = Buffer.concat([Buffer.from(type, 'ascii'), data])
  const out = Buffer.alloc(body.length + 8)
  out.writeUInt32BE(data.length, 0)
  body.copy(out, 4)
  out.writeUInt32BE(crc32(body), body.length + 4)
  return out
}
const png = (size, raw, colorType = 2) => {
  const header = Buffer.alloc(13)
  header.writeUInt32BE(size, 0)
  header.writeUInt32BE(size, 4)
  header[8] = 8 // bit depth
  header[9] = colorType // 2: RGB, 6: RGBA
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk('IHDR', header),
    chunk('IDAT', deflateSync(raw, { level: 9 })),
    chunk('IEND', Buffer.alloc(0)),
  ])
}

// The favicon tile, as favicon-32.png and favicon-48.png draw it: a rounded square whose ground
// runs from #3e3e42 at the top to #232325 at the bottom, a hairline of 8% white inside its edge,
// the ink running from white at the mark's top to #e4dfd7 at its bottom, and the orange row
// running from #ffa257 through #f08000 to #df6d00 along it.
const TILE_TOP = [0x3e, 0x3e, 0x42]
const TILE_BOTTOM = [0x23, 0x23, 0x25]
const INK_TOP = [0xff, 0xff, 0xff]
const INK_BOTTOM = [0xe4, 0xdf, 0xd7]
const ORANGE_STOPS = [
  [0, [0xff, 0xa2, 0x57]],
  [0.5, [0xf0, 0x80, 0x00]],
  [1, [0xdf, 0x6d, 0x00]],
]
const mix = (a, b, t) => a.map((v, i) => v + (b[i] - v) * t)
const clamp01 = (t) => Math.max(0, Math.min(1, t))
const orangeAt = (x, y) => {
  // Along (8, 13.4) -> (16.4, 15.8), the gradient vector of the mark's orange row.
  const t = clamp01(
    ((x - 8) * 8.4 + (y - 13.4) * 2.4) / (8.4 * 8.4 + 2.4 * 2.4),
  )
  for (let i = 1; i < ORANGE_STOPS.length; i++) {
    const [t0, c0] = ORANGE_STOPS[i - 1]
    const [t1, c1] = ORANGE_STOPS[i]
    if (t <= t1) return mix(c0, c1, (t - t0) / (t1 - t0))
  }
  return ORANGE_STOPS[ORANGE_STOPS.length - 1][1]
}
const inkAt = (y) => mix(INK_TOP, INK_BOTTOM, clamp01((y - 4) / 24))

// Signed distance to a rounded square of side `side` and corner radius `r`, centred on the canvas.
const roundedSquare = (px, py, side, r) => {
  const h = side / 2
  const qx = Math.abs(px - h) - (h - r)
  const qy = Math.abs(py - h) - (h - r)
  return (
    Math.hypot(Math.max(qx, 0), Math.max(qy, 0)) +
    Math.min(Math.max(qx, qy), 0) -
    r
  )
}

// Where the mark sits on a favicon of `size` pixels: pixels per unit of the mark and the offset
// of its origin. From 24 pixels up it is favicon-32.png's placement scaled. At 16 pixels the rows
// are 1.5 pixels apart in that placement and run into one another, so the mark is drawn at half a
// pixel per unit, with each row on the centre of a pixel row: four rows 2 pixels apart.
export const faviconPlacement = (size) =>
  size < 24
    ? { scale: 0.5, x: size / 2 - 17.55 * 0.5, y: size / 2 - 16 * 0.5 + 0.25 }
    : {
        scale: (0.74 * size) / 32,
        x: (3.12 * size) / 32,
        y: (4.16 * size) / 32,
      }

const FAVICON_SAMPLES = 8

// drawFavicon draws the tile and the mark with the given rows (by default the four rows of the
// Ledger O) and returns the RGBA PNG.
export const drawFavicon = (size, rows = ROWS) => {
  const { scale, x: ox, y: oy } = faviconPlacement(size)
  const radius = (7 * size) / 32
  const edge = (0.6 * size) / 32
  const hairline = (0.8 * size) / 32
  const raw = Buffer.alloc((size * 4 + 1) * size)
  for (let py = 0; py < size; py++) {
    raw[py * (size * 4 + 1)] = 0 // filter: none
    for (let px = 0; px < size; px++) {
      const sum = [0, 0, 0, 0]
      for (let sy = 0; sy < FAVICON_SAMPLES; sy++) {
        for (let sx = 0; sx < FAVICON_SAMPLES; sx++) {
          const cx = px + (sx + 0.5) / FAVICON_SAMPLES
          const cy = py + (sy + 0.5) / FAVICON_SAMPLES
          if (roundedSquare(cx, cy, size, radius) > 0) continue // outside the tile: clear
          let color = mix(TILE_TOP, TILE_BOTTOM, cy / size)
          const inner = roundedSquare(cx, cy, size, radius) + edge
          if (Math.abs(inner) <= hairline / 2)
            color = mix(color, [255, 255, 255], 0.08)
          const mx = (cx - ox) / scale
          const my = (cy - oy) / scale
          let mark = distToArc(mx, my) <= ARC.w / 2 ? inkAt(my) : null
          for (const row of rows) {
            if (
              distToSegment(mx, my, row.x1, row.y, row.x2, row.y) <=
              row.w / 2
            )
              mark = row.color === ORANGE ? orangeAt(mx, my) : inkAt(my)
          }
          if (mark) color = mark
          sum[0] += color[0]
          sum[1] += color[1]
          sum[2] += color[2]
          sum[3] += 255
        }
      }
      const at = py * (size * 4 + 1) + 1 + px * 4
      const alpha = sum[3] / (FAVICON_SAMPLES * FAVICON_SAMPLES)
      for (let i = 0; i < 3; i++)
        raw[at + i] = alpha === 0 ? 0 : Math.round(sum[i] / (sum[3] / 255))
      raw[at + 3] = Math.round(alpha)
    }
  }
  return png(size, raw, 6)
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const publicDir = new URL('../public/', import.meta.url)
  for (const [name, size] of [
    ['icon-192.png', 192],
    ['icon-512.png', 512],
    ['apple-touch-icon.png', 180],
  ]) {
    writeFileSync(fileURLToPath(new URL(name, publicDir)), render(size))
  }
  writeFileSync(
    fileURLToPath(new URL('favicon-16.png', publicDir)),
    drawFavicon(16),
  )
}
