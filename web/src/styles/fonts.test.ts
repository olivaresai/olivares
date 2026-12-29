// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The console's type is self-hosted and is the website's: Inter for every text of the interface,
// Space Grotesk for titles and figures, JetBrains Mono for machine text, each one variable, all
// under the SIL Open Font License 1.1. This pins what ships: the exact font files and the
// characters each one is fetched for, their license text next to them in the built console, the
// notice that credits them, and the first-paint budget: three files, at most 115 KB.
/// <reference types="node" />
import { createHash } from 'node:crypto'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// vitest runs with cwd = web/.
const FONTS = 'src/assets/fonts'
const LICENSES = 'public/licenses/fonts'
const LATIN =
  'U+0000-00FF, U+0131, U+0152-0153, U+02BB-02BC, U+02C6, U+02DA, U+02DC, U+0304, U+0308, U+0329, U+2000-206F, U+20AC, U+2122, U+2191, U+2193, U+2212, U+2215, U+FEFF, U+FFFD'
const LATIN_EXT =
  'U+0100-02BA, U+02BD-02C5, U+02C7-02CC, U+02CE-02D7, U+02DD-02FF, U+0304, U+0308, U+0329, U+1D00-1DBF, U+1E00-1E9F, U+1EF2-1EFF, U+2020, U+20A0-20AB, U+20AD-20C0, U+2113, U+2C60-2C7F, U+A720-A7FF'
const CYRILLIC = 'U+0301, U+0400-045F, U+0490-0491, U+04B0-04B1, U+2116'

// Every face, in the order fonts.css declares them. The files are those of the npm packages
// @fontsource-variable/{inter,space-grotesk,jetbrains-mono} 5.3.0, byte for byte, and the ranges
// are the ones those packages give them.
const FACES: [
  family: string,
  weights: string,
  file: string,
  range: string,
  sha256: string,
][] = [
  [
    'Inter',
    '100 900',
    'inter/inter-latin-wght-normal.woff2',
    LATIN,
    '3100e775e8616cd2611beecfa23a4263d7037586789b43f035236a2e6fbd4c62',
  ],
  [
    'Inter',
    '100 900',
    'inter/inter-latin-ext-wght-normal.woff2',
    LATIN_EXT,
    '34b9c504cab7a73e37b746343a449132e56cf7b5481af2cb81dc74dcff25c956',
  ],
  [
    'Inter',
    '100 900',
    'inter/inter-cyrillic-wght-normal.woff2',
    CYRILLIC,
    '71d5ee93cc1e9f1d520a3a8b66456de18c7879d8df09d57fcd2eaff75fef0075',
  ],
  [
    'Space Grotesk',
    '300 700',
    'space-grotesk/space-grotesk-latin-wght-normal.woff2',
    LATIN,
    '0640890476fc1198ab4de571fb658de443c4d85b66466ec09534a8737ab1ce9d',
  ],
  [
    'Space Grotesk',
    '300 700',
    'space-grotesk/space-grotesk-latin-ext-wght-normal.woff2',
    LATIN_EXT,
    '952dddb45d2f96f71cbf3b7f510b24379afc3c89ea02fcf89d377b45d62c0166',
  ],
  [
    'JetBrains Mono',
    '100 800',
    'jetbrains-mono/jetbrains-mono-latin-wght-normal.woff2',
    LATIN,
    '18be452724bfdc236c074ca94a249a7f41a86752c7d04ab258ce9ed5651f6a7e',
  ],
  [
    'JetBrains Mono',
    '100 800',
    'jetbrains-mono/jetbrains-mono-latin-ext-wght-normal.woff2',
    LATIN_EXT,
    '79bfdab9ba467e26eea4122e6f2567e188dd8a09a8c730d501fc487c4ab99c6e',
  ],
  [
    'JetBrains Mono',
    '100 800',
    'jetbrains-mono/jetbrains-mono-cyrillic-wght-normal.woff2',
    CYRILLIC,
    'd274604c40757f98f07df623a8b8fb5194508a6fa4f5413a7a107f09e3b7452a',
  ],
]
// The Latin part of each family: what a page needs before its first render.
const FIRST_PAINT = [
  'inter/inter-latin-wght-normal.woff2',
  'space-grotesk/space-grotesk-latin-wght-normal.woff2',
  'jetbrains-mono/jetbrains-mono-latin-wght-normal.woff2',
]

const stripComments = (css: string) => css.replace(/\/\*[\s\S]*?\*\//g, '')
const indexCss = stripComments(readFileSync('src/index.css', 'utf8'))

/** Every @font-face rule of a stylesheet, as a property map. */
function fontFaces(css: string): Record<string, string>[] {
  return [...stripComments(css).matchAll(/@font-face\s*\{([^}]*)\}/g)].map(
    (m) => {
      const out: Record<string, string> = {}
      for (const d of m[1].matchAll(/([\w-]+)\s*:\s*([^;]+);/g))
        out[d[1]] = d[2].replace(/\s+/g, ' ').trim()
      return out
    },
  )
}

describe('self-hosted type: Inter, Space Grotesk and JetBrains Mono', () => {
  it('ships the eight font files and no other', () => {
    const shipped = readdirSync(FONTS, { recursive: true, encoding: 'utf8' })
      .filter((f) => statSync(`${FONTS}/${f}`).isFile())
      .sort()
    expect(shipped).toEqual(FACES.map(([, , file]) => file).sort())
    for (const [, , file, , sha256] of FACES)
      expect(
        createHash('sha256')
          .update(readFileSync(`${FONTS}/${file}`))
          .digest('hex'),
        file,
      ).toBe(sha256)
  })

  it('declares each file for the weights it holds and the characters it draws', () => {
    expect(fontFaces(readFileSync('src/styles/fonts.css', 'utf8'))).toEqual(
      FACES.map(([family, weights, file, range]) => ({
        'font-family': `'${family}'`,
        'font-style': 'normal',
        'font-weight': weights,
        'font-display': 'swap',
        'unicode-range': range,
        src: `url('../assets/fonts/${file}') format('woff2')`,
      })),
    )
    expect(indexCss).toContain("@import './styles/fonts.css';")
  })

  it('ships the license of the three families and credits them in NOTICE', () => {
    expect(readdirSync(LICENSES)).toEqual(['OFL.txt'])
    const text = readFileSync(`${LICENSES}/OFL.txt`, 'utf8')
    const notice = readFileSync('../NOTICE', 'utf8')
    expect(text).toContain(
      'SIL OPEN FONT LICENSE Version 1.1 - 26 February 2007',
    )
    for (const authors of [
      'Copyright 2016 The Inter Project Authors',
      'Copyright 2020 The Space Grotesk Project Authors',
      'Copyright 2020 The JetBrains Mono Project Authors',
    ]) {
      expect(text).toContain(authors)
      expect(notice).toContain(authors)
    }
    expect(notice).toContain(`web/${LICENSES}/OFL.txt`)
  })

  it('loads three files on first paint, within 115 KB, and the others on demand', () => {
    const html = readFileSync('index.html', 'utf8')
    const fonts = [...html.matchAll(/<link\b[^>]*\brel="preload"[^>]*>/g)]
      .map((m) => m[0])
      .filter((l) => /\bas="font"/.test(l))
    for (const l of fonts) {
      expect(l).toContain('type="font/woff2"')
      expect(l).toMatch(/\bcrossorigin\b/)
    }
    expect(fonts.map((l) => /href="([^"]+)"/.exec(l)![1])).toEqual(
      FIRST_PAINT.map((file) => `/${FONTS}/${file}`),
    )
    // 110,948 bytes measured.
    const bytes = FIRST_PAINT.map((file) => statSync(`${FONTS}/${file}`).size)
    expect(bytes.reduce((a, b) => a + b)).toBeLessThanOrEqual(115_000)
  })

  it('takes no face from a package or another host', () => {
    for (const file of [
      'src/styles/fonts.css',
      'src/index.css',
      'index.html',
      'src/main.tsx',
      'package.json',
    ])
      expect(readFileSync(file, 'utf8'), file).not.toMatch(
        /@fontsource|fonts\.(?:googleapis|gstatic)\.com|Adwaita|Geist/,
      )
  })

  it('sets every title and figure of 17 px or more in the title face, by its step', () => {
    const rule =
      /:is\(([^)]*)\):not\(:lang\(ru\), :lang\(uk\)\)\s*\{\s*font-family: var\(--font-display\);/.exec(
        indexCss,
      )
    const wear = rule![1].split(',').map((s) => s.trim().slice(1))
    const steps = [
      ...readFileSync('src/styles/tokens.css', 'utf8').matchAll(
        /--(text-[a-z]+(?:-[a-z]+)*): ([\d.]+)rem;/g,
      ),
    ]
    expect(steps.length).toBeGreaterThan(5)
    expect(wear.sort()).toEqual(
      steps
        .filter(([, , rem]) => Number(rem) * 16 >= 17)
        .map(([, step]) => step)
        .sort(),
    )
    // Space Grotesk draws no Cyrillic: there the title face is Inter, by the step and by name.
    expect(indexCss).toMatch(
      /\.font-display:is\(:lang\(ru\), :lang\(uk\)\)\s*\{\s*font-family: var\(--font-sans\);/,
    )
  })

  it('sets the text as drawn: no forced feature, no synthesized bold, emphasis still slanted', () => {
    // Bold comes from the variable face's real weights. No italic face ships, so <em>, the
    // italic classes and italic code comments keep the slant the browser draws.
    const body = /\bbody\s*\{([^}]*)\}/.exec(indexCss)![1]
    expect(body).toMatch(/font-feature-settings:\s*normal;/)
    expect(body).toMatch(/font-synthesis-weight:\s*none;/)
    expect(indexCss).not.toMatch(/font-synthesis:\s*none/)
    expect(indexCss).not.toMatch(/font-synthesis-style:\s*none/)
    for (const m of indexCss.matchAll(/font-feature-settings:\s*([^;]+);/g))
      expect(m[1]).toBe('normal')
  })

  it('shows code as typed: no ligature turns >= into one glyph in machine text', () => {
    // JetBrains Mono joins >=, != and -> into one sign (its `calt` feature); a command or a
    // script must show the characters it holds. Commands in tool rows are spans with the
    // font-mono utility, the code editor and the terminal set the face themselves.
    const off = [...indexCss.matchAll(/([^{}]+)\{([^}]*)\}/g)]
      .filter((m) => /font-variant-ligatures:\s*none;/.test(m[2]))
      .flatMap((m) => m[1].split(',').map((s) => s.trim()))
    for (const selector of [
      'code',
      'kbd',
      'samp',
      'pre',
      '.font-mono',
      '.cm-scroller',
      '.xterm',
    ])
      expect(off).toContain(selector)
  })
})
