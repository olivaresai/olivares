// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Settings › General › Appearance: More contrast, Font size and Font. All are tokens of the
// generated stylesheet, switched by an attribute on <html> (stores/preferences.ts). This
// file pins the half the stylesheet owns:
//   - each theme (light, dark, black) has a MORE CONTRAST block, on the page and on the
//     trust chrome, and the light block never reaches a dark theme;
//   - in each, every text ink is at least 7:1 (WCAG AAA, above the 4.5:1 of AA) on every
//     surface a row sits on, under the hover and selection fills, on every soft fill, on
//     the tile, the well and the pane; control boundaries, the focus ring and the orange edge are
//     at least 4.5:1 (above the 3:1 of AA); a switch knob keeps 3:1 on its track; the
//     stronger hairline is at least 3:1 and a panel's line is that hairline; and no ink
//     loses contrast against its theme;
//   - every role equals the palette token it aliases, as in the theme blocks;
//   - the font size is a factor of the root size, the browser's by default;
//   - the font is the face of text and of titles, each a stack the console ships or the
//     device has, and code keeps its own.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// vitest runs with cwd = web/.
const css = readFileSync('src/styles/tokens.css', 'utf8').replace(
  /\/\*[\s\S]*?\*\//g,
  '',
)
const indexCss = readFileSync('src/index.css', 'utf8').replace(
  /\/\*[\s\S]*?\*\//g,
  '',
)

/** The declarations of the block whose selector list is exactly `selectors`. */
function block(...selectors: string[]): Record<string, string> {
  const head = selectors
    .map((s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
    .join(',\\s*')
  const body = new RegExp(`(?:^|\\n)${head}\\s*\\{([^}]*)\\}`).exec(css)?.[1]
  if (!body) throw new Error(`block not found: ${selectors.join(', ')}`)
  const out: Record<string, string> = {}
  for (const m of body.matchAll(/--([\w-]+):\s*([^;]+);/g))
    out[m[1]] = m[2].replace(/\s+/g, ' ').trim()
  return out
}

const BASE = {
  light: block(':root'),
  dark: block('.dark'),
  black: block('.dark.black'),
}
const MORE = {
  light: block(
    ":root:not(.dark)[data-contrast='more']",
    ":root:not(.dark)[data-contrast='more'] [data-trust-chrome]",
  ),
  dark: block(
    ".dark[data-contrast='more']",
    ".dark[data-contrast='more'] [data-trust-chrome]",
  ),
  black: block(
    ".dark.black[data-contrast='more']",
    ".dark.black[data-contrast='more'] [data-trust-chrome]",
  ),
}

type RGBA = [number, number, number, number]
function parse(v: string): RGBA {
  const hex = /^#([0-9a-f]{6})$/i.exec(v)
  if (hex)
    return [0, 2, 4]
      .map((i) => parseInt(hex[1].slice(i, i + 2), 16))
      .concat(1) as RGBA
  const rgba = /^rgba\(([\d.]+), ([\d.]+), ([\d.]+), ([\d.]+)\)$/.exec(v)
  if (rgba) return [1, 2, 3, 4].map((i) => Number(rgba[i])) as RGBA
  throw new Error(`not a hex or rgba() color: ${v}`)
}
function over(fg: RGBA, bg: RGBA): RGBA {
  const a = fg[3]
  return [0, 1, 2].map((i) => fg[i] * a + bg[i] * (1 - a)).concat(1) as RGBA
}
/** `color-mix(in srgb, a, b <share>)`: the browser mixes the colors premultiplied. */
function mix(a: RGBA, b: RGBA, share: number): RGBA {
  const alpha = a[3] * (1 - share) + b[3] * share
  return [0, 1, 2]
    .map((i) => (a[i] * a[3] * (1 - share) + b[i] * b[3] * share) / alpha)
    .concat(alpha) as RGBA
}
function luminance([r, g, b]: RGBA): number {
  const f = (c: number) => {
    const s = c / 255
    return s <= 0.04045 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4)
  }
  return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b)
}
function ratio(fg: RGBA, bg: RGBA): number {
  const [a, b] = [luminance(fg), luminance(bg)]
  return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05)
}

const INKS = [
  'text',
  'text-2',
  'text-3',
  'accent-text',
  'ok',
  'warn',
  'bad',
  'info',
]
const SOFT = [
  'accent-soft',
  'ok-soft',
  'warn-soft',
  'bad-soft',
  'info-soft',
  'diff-add',
  'diff-del',
]
const ROWS = ['canvas', 'surface', 'raised', 'frame']

/** Every background an ink is read on, by name. */
function backgrounds(t: Record<string, string>): Record<string, RGBA> {
  const c = (n: string) => parse(t[n])
  const out: Record<string, RGBA> = {}
  for (const b of ROWS) {
    out[b] = c(b)
    out[`${b}+selected`] = over(c('active'), c(b))
    out[`${b}+hover`] = over(c('hover'), c(b))
    out[`${b}+selected+hover`] = over(c('hover'), out[`${b}+selected`])
  }
  for (const s of SOFT)
    for (const b of ['canvas', 'surface']) out[`${b}+${s}`] = over(c(s), c(b))
  out.tile = c('tile')
  out.well = c('well')
  out.pane = c('pane')
  return out
}

/** The pairs below their bar, as `ink on background ratio`, for a readable failure. */
function shortfalls(t: Record<string, string>): string[] {
  const c = (n: string) => parse(t[n])
  const bgs = backgrounds(t)
  const low: string[] = []
  const need = (fg: string, bg: string, fgv: RGBA, bgv: RGBA, bar: number) => {
    const r = ratio(fgv, bgv)
    if (r < bar) low.push(`${fg} on ${bg} ${r.toFixed(2)}:1 < ${bar}:1`)
  }
  for (const fg of INKS)
    for (const [bg, bgv] of Object.entries(bgs)) need(fg, bg, c(fg), bgv, 7)
  for (const fg of ['text', 'text-2'])
    for (const b of ['surface', 'frame'])
      need(fg, `${b}+pressed`, c(fg), over(c('pressed'), c(b)), 7)
  for (const [fg, bns] of [
    ['ctl-border', ['canvas', 'surface', 'raised', 'frame', 'well', 'pane']],
    ['focus', ['canvas', 'surface', 'raised', 'frame']],
    ['accent-border', ['canvas', 'surface', 'raised']],
  ] as const)
    for (const bg of bns) need(fg, bg, c(fg), bgs[bg], 4.5)
  for (const bg of ['canvas', 'surface', 'raised'])
    need('line-strong', bg, over(c('line-strong'), c(bg)), c(bg), 3)
  need('on-accent', 'accent', c('on-accent'), c('accent'), 7)
  need('on-inverse', 'inverse', c('on-inverse'), c('inverse'), 7)
  need('inverse-accent', 'inverse', c('inverse-accent'), c('inverse'), 4.5)
  return low
}

describe('Settings › Appearance › More contrast', () => {
  it.each(['light', 'dark', 'black'] as const)(
    'the %s set holds AAA text and 4.5:1 edges on every surface',
    (theme) => {
      expect(shortfalls(MORE[theme])).toEqual([])
    },
  )

  it.each(['light', 'dark', 'black'] as const)(
    'the %s set keeps the switch knob 3:1 on its track',
    (theme) => {
      const t = MORE[theme]
      const knob = theme === 'light' ? t.surface : t.inverse
      expect(ratio(parse(knob), parse(t['ctl-border']))).toBeGreaterThan(3)
    },
  )

  it.each(['light', 'dark', 'black'] as const)(
    'no ink of the %s set has less contrast than its theme',
    (theme) => {
      // The least contrast an ink has on any background of its set.
      const worst = (t: Record<string, string>, fg: string) => {
        const ink = parse(t[fg])
        return Math.min(
          ...Object.values(backgrounds(t)).map((bg) => ratio(ink, bg)),
        )
      }
      for (const fg of [...INKS, 'ctl-border', 'focus']) {
        const [more, base] = [worst(MORE[theme], fg), worst(BASE[theme], fg)]
        expect(more, `${theme} ${fg}`).toBeGreaterThanOrEqual(base)
      }
    },
  )

  // The parts mix their own hover and press fills (button.tsx, card.tsx), so no token holds
  // those colors: they are computed here, in the six sets.
  it.each(['light', 'dark', 'black'] as const)(
    'the %s sets keep a button readable at rest, under the pointer and held down',
    (theme) => {
      for (const [t, bar] of [
        [BASE[theme], 4.5],
        [MORE[theme], 7],
      ] as const)
        for (const share of [0, 0.09, 0.16]) {
          const fill = mix(parse(t.tile), parse(t.text), share)
          expect(
            ratio(parse(t.text), fill),
            `label, ${share} of the text over the tile`,
          ).toBeGreaterThanOrEqual(bar)
          // What is quiet inside a button (a count, a hint) takes the second ink there.
          expect(
            ratio(parse(t['text-2']), fill),
            `second ink, ${share} of the text over the tile`,
          ).toBeGreaterThanOrEqual(4.5)
        }
    },
  )

  it.each(['light', 'dark', 'black'] as const)(
    'the %s sets darken the line of a card under the pointer, never lighten it',
    (theme) => {
      for (const t of [BASE[theme], MORE[theme]]) {
        const page = parse(t.canvas)
        const seen = (line: RGBA) => ratio(over(line, page), page)
        const line = parse(t['line-strong'])
        expect(seen(mix(line, parse(t.text), 0.12))).toBeGreaterThan(seen(line))
      }
    },
  )

  it('declares the plan of its theme, each role equal to its palette token', () => {
    const ALIASES: Record<string, string> = {
      background: 'canvas',
      elevated: 'raised',
      foreground: 'text',
      'muted-foreground': 'text-2',
      border: 'line',
      'border-strong': 'line-strong',
      ring: 'focus',
      'accent-foreground': 'on-accent',
      'accent-soft-foreground': 'accent-text',
      'accent-strong': 'accent-border',
      success: 'ok',
      warning: 'warn',
      danger: 'bad',
    }
    for (const theme of ['light', 'dark', 'black'] as const) {
      expect(Object.keys(MORE[theme]).sort(), theme).toEqual(
        Object.keys(BASE[theme]).sort(),
      )
      for (const [role, token] of Object.entries(ALIASES))
        expect(MORE[theme][role], `${theme} --${role}`).toBe(MORE[theme][token])
      expect(MORE[theme]['shadow-card'], `${theme} --shadow-card`).toBe(
        `0 0 0 1px ${MORE[theme]['line-strong']}`,
      )
    }
  })

  it('keeps the black theme black and the light set off the dark themes', () => {
    expect(MORE.black.canvas).toBe(BASE.black.canvas)
    expect(MORE.black.surface).toBe(BASE.black.surface)
    // `:not(.dark)`: the light block is never a candidate on a dark <html>.
    expect(css).not.toMatch(/(?:^|\n)\[data-contrast='more'\]\s*[,{]/)
  })
})

describe('Settings › Appearance › Font size', () => {
  it('scales the root by a token: the browser size by default, larger by attribute', () => {
    expect(block(':root', "[data-font-size='default']")['font-scale']).toBe('1')
    expect(block("[data-font-size='large']")['font-scale']).toBe('1.125')
    expect(block("[data-font-size='larger']")['font-scale']).toBe('1.25')
    expect(indexCss).toMatch(
      /html\s*\{[^}]*font-size:\s*calc\(var\(--font-scale\) \* 100%\);/,
    )
  })
})

describe('Settings › Appearance › Font', () => {
  const theme = block('@theme inline')
  const fonts = {
    default: block(':root', "[data-font='default']"),
    system: block("[data-font='system']"),
    mono: block("[data-font='mono']"),
  }

  it('changes the face of text and of titles, in the utilities as in the page', () => {
    // `@theme inline` writes a value into each utility: a stack there would keep `font-sans`
    // and `font-display` in the first font whatever the person chose.
    expect(theme['font-sans']).toBe('var(--face-text)')
    expect(theme['font-display']).toBe('var(--face-title)')
    for (const [name, faces] of Object.entries(fonts))
      expect(Object.keys(faces), name).toEqual(['face-text', 'face-title'])
    expect(fonts.default['face-text']).toMatch(/^'Inter', /)
    expect(fonts.default['face-title']).toMatch(/^'Space Grotesk', 'Inter', /)
    expect(fonts.system['face-text']).toMatch(/^system-ui, .*, sans-serif$/)
    expect(fonts.system['face-title']).toBe(fonts.system['face-text'])
  })

  it('sets Monospace in the face of code, which no choice changes', () => {
    expect(theme['font-mono']).toMatch(/^'JetBrains Mono', .*, monospace$/)
    expect(fonts.mono['face-text']).toBe(theme['font-mono'])
    expect(fonts.mono['face-title']).toBe(theme['font-mono'])
    // As in code, no ligature joins two characters into one sign.
    expect(indexCss).toMatch(
      /\[data-font='mono'\]\s*\{\s*font-variant-ligatures:\s*none;/,
    )
  })
})
