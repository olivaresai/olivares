// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Console design tokens: DTCG (2025.10) -> Style Dictionary -> src/styles/tokens.css.
// The .tokens.json files under tokens/console/ are the SINGLE SOURCE OF TRUTH for the
// console's visual system. This pipeline writes the :root{} (light) and .dark{}
// CSS-variable blocks, the Tailwind 4 @theme inline{} block, and the density and motion
// blocks from those sources. Run `pnpm tokens` to regenerate; `pnpm tokens:check` fails CI
// if the committed output drifts from the sources.
//
// TWO LAYERS, ON PURPOSE. The files directly under tokens/ are the BRAND source that the
// transactional emails, the documentation site and the release diagrams read; this
// generator does not read them, so a console redesign cannot restyle an email by
// accident. The website parity check (scripts/check-brand-parity.mjs) reads what THIS
// generator emits, src/styles/tokens.css, so the console and the website are pinned to
// one brand by the file the browser really loads.
//
// Style Dictionary PARSES and RESOLVES the DTCG sources; this file emits them with full
// control over ordering and format so the output stays byte-stable and readable. An
// authored value is emitted verbatim (hex, rgba(), color-mix(), multi-layer shadow, font
// stack); a DTCG alias (`{palette.canvas}`), alone or inside a longer value, is emitted as
// the value it resolves to, so a role name and the palette token it stands for can never
// hold two values.
// Node >=22, ESM (style-dictionary@5 is ESM-only).
import StyleDictionary from 'style-dictionary'
import { writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dirname, join } from 'node:path'

const here = dirname(fileURLToPath(import.meta.url))
const OUT = join(here, '..', 'src', 'styles', 'tokens.css')

// name = the LAST path segment; leaf keys ARE the CSS custom-property names
// (background -> --background, accent-soft-foreground -> --accent-soft-foreground),
// so the group key (color/elevation/derived/...) only carries $type inheritance.
StyleDictionary.registerTransform({
  name: 'name/leaf',
  type: 'name',
  transform: (token) => token.path[token.path.length - 1],
})

/** A value authored with a DTCG alias: `{palette.canvas}`, or one inside a longer value,
 * as the line of a panel is (`0 0 0 1px {palette.line-strong}`). */
const hasAlias = (v) => typeof v === 'string' && /\{[^{}]+\}/.test(v)

/** Build one source set into an ordered [{name, value, path}] list. */
async function load(sources) {
  let captured = []
  StyleDictionary.registerFormat({
    name: 'capture/namevalue',
    format: ({ dictionary }) => {
      captured = dictionary.allTokens.map((t) => ({
        name: t.name,
        // original.$value is the authored DTCG value, emitted verbatim (hex,
        // rgba(), color-mix(...), multi-layer shadow, font stack) with no
        // lossy color/size transform — exact identity preservation. An alias is
        // the one exception: it is emitted as the value Style Dictionary resolved.
        value: hasAlias(t.original?.$value)
          ? t.$value
          : (t.original?.$value ?? t.$value ?? t.value),
        path: t.path,
      }))
      return '' // we capture in-memory; no file written by this format
    },
  })
  const sd = new StyleDictionary({
    usesDtcg: true,
    source: sources.map((s) => join(here, s)),
    platforms: {
      capture: {
        transforms: ['name/leaf'],
        files: [{ destination: '__capture__', format: 'capture/namevalue' }],
      },
    },
    log: { verbosity: 'silent', warnings: 'disabled' },
  })
  await sd.buildAllPlatforms()
  return captured
}

/** Render `selector {\n  --name: value;\n}` with section comments interleaved.
 *
 * ⛔ CHECK BOTH DIRECTIONS, and the second one was missing. A name in the PLAN with no token in the
 *    source already blew up («token missing»); a token in the SOURCE with no slot in the plan was
 *    **dropped silently**. Measured on 2026-08-18 on myself: I added `accent-strong` to
 *    `theme.dark.tokens.json`, the build said «32 dark» and did not fail, and the token **did not
 *    reach the CSS**. It is the same defect this repository fixes in its gates — an instrument that
 *    stays silent where it should give a verdict —, with the aggravating factor that here the
 *    consequence is a token the author believes defined and the browser does not have.
 */
function block(selector, entries, sections) {
  const byName = new Map(entries.map((e) => [e.name, e.value]))
  const lines = [`${selector} {`]
  const emitidos = new Set()
  for (const section of sections) {
    if (section.comment) lines.push(`  /* ${section.comment} */`)
    for (const name of section.names) {
      if (!byName.has(name))
        throw new Error(`token missing for ${selector}: --${name}`)
      lines.push(`  --${name}: ${byName.get(name)};`)
      emitidos.add(name)
    }
    lines.push('')
  }
  const huerfanos = [...byName.keys()].filter((n) => !emitidos.has(n))
  if (huerfanos.length > 0)
    throw new Error(
      `token(s) in the source with no slot in the emit plan for ${selector}, so they would be ` +
        `DROPPED SILENTLY: ${huerfanos.map((n) => `--${n}`).join(', ')}. ` +
        `Add each to a section's \`names\` (the plan is ordered on purpose) or remove it from the source.`,
    )
  if (lines[lines.length - 1] === '') lines.pop()
  lines.push('}')
  return lines.join('\n')
}

// --- ordered emit plan (the reading order of the generated file) ---
// The palette, under the names the design gives it.
const PALETTE_NEUTRALS = [
  'frame',
  'canvas',
  'surface',
  'raised',
  'tile',
  'well',
  'pane',
  'hover',
  'active',
  'pressed',
  'line',
  'line-strong',
  'ctl-border',
  'scrim',
]
const PALETTE_TEXT = ['text', 'text-2', 'text-3']
const PALETTE_ACCENT = [
  'accent',
  'on-accent',
  'accent-text',
  'accent-soft',
  'accent-line',
  'accent-border',
  'focus',
]
const PALETTE_STATUS = [
  'ok',
  'ok-soft',
  'warn',
  'warn-soft',
  'bad',
  'bad-soft',
  'info',
  'info-soft',
  'diff-add',
  'diff-del',
]
// A toast: the opposite of the theme, its text and its action.
const PALETTE_INVERSE = ['inverse', 'on-inverse', 'inverse-accent']
// The four tool data colours: a fixed order that is the tool, never its rank.
const PALETTE_TOOLS = [
  'tool-claude',
  'tool-codex',
  'tool-opencode',
  'tool-gemini',
  'tool-antigravity',
]
// The nine account accent colors: the server's closed list, in the order the console offers it.
const PALETTE_ACCOUNTS = [
  'account-orange',
  'account-green',
  'account-amber',
  'account-red',
  'account-blue',
  'account-purple',
  'account-pink',
  'account-teal',
  'account-slate',
]
// Depth: the line of a panel, the inner edge of a well and neutral shadows for what floats.
// Plain variables, not Tailwind colors. No glow, blur or halo token.
const PALETTE_DEPTH = [
  'shadow-raised',
  'shadow-pop',
  'shadow-card',
  'shadow-well',
]
// The role names the components use, each an alias of a palette token or a measured value.
const SURFACES = [
  'background',
  'elevated',
  'overlay',
  'muted',
  'muted-foreground',
  'foreground',
  'border',
  'border-strong',
  'ring',
]
const ACCENT = [
  'accent-foreground',
  'accent-hover',
  'accent-active',
  'accent-soft-foreground',
]
const SEMANTIC = [
  'success',
  'warning',
  'danger',
  'danger-solid',
  'danger-solid-foreground',
  'success-soft',
  'warning-soft',
  'danger-soft',
]
const CONFIDENCE = ['confidence-attributed', 'confidence-approximate']
const ELEV = ['elev-xs', 'elev-sm', 'elev-md', 'elev-lg', 'elev-xl']
// Hairlines mixed at runtime from the theme's status color; emitted in :root only.
const DERIVED = ['success-line', 'warning-line', 'danger-line', 'info-line']
// The SOLE identifier of the selected/active state on the session-viewer rows, so it is
// held to SC 1.4.11 (>=3:1): the palette's accent-border under the role name.
const SELECTION = ['accent-strong']
const GRAPHITE = [
  'graphite-50',
  'graphite-100',
  'graphite-200',
  'graphite-300',
  'graphite-400',
  'graphite-500',
  'graphite-600',
  'graphite-700',
  'graphite-800',
  'graphite-900',
  'graphite-950',
]
const FONTS = [
  'font-sans',
  'font-mono',
  'font-display',
  // What Tailwind's `font-bold` and `font-extrabold` set.
  'font-weight-bold',
  'font-weight-extrabold',
]
const RADII = [
  'radius-ctl',
  'radius-well',
  'radius-tile',
  'radius-card',
  'radius-panel',
  'radius-sm',
  'radius-md',
  'radius-lg',
  'radius-xl',
]
// The type ladder. Emitted as Tailwind 4 `--text-<name>` entries WITH their
// `--line-height` / `--letter-spacing` / `--font-weight` sub-keys, so one utility
// (`text-title`) carries all four decisions. Ordered largest-first.
const TYPE_STEPS = [
  'hero',
  'display-lg',
  'display',
  'title',
  'heading',
  'body-l',
  'body',
  'caption',
  'overline',
  'mono',
  'mono-s',
  'metadata',
  'metadata-s',
]
const TYPE_SUBKEYS = ['line-height', 'letter-spacing', 'font-weight']
// The shell's geometry, named instead of bracketed.
const LAYOUT = [
  'container-doc',
  'container-form',
  'console-header-height',
  'console-rail-width',
  'console-inspector-width',
  'console-row-height',
  'console-list-row-height',
]
// The two keys Tailwind reads for EVERY `transition*` utility. There is no
// `--duration-*` namespace in Tailwind 4 (`duration-150` is a bare-number utility),
// so these two are the only place a console-wide motion decision can be made once.
const MOTION_DEFAULTS = [
  'default-transition-duration',
  'default-transition-timing-function',
]
// Density and pace: plain variables switched by an attribute on <html> (and, for pace,
// by the reduced-motion media query), emitted outside @theme.
const DENSITY = ['density-row-list', 'density-row-table', 'density-control']
// The font size: one factor of the root size, switched by an attribute on <html>.
const TYPE_SCALE = ['font-scale']
// The font: the faces of text and of titles, switched by an attribute on <html>.
const TYPEFACE = ['face-text', 'face-title']
const PACE = [
  'duration-fast',
  'duration-panel',
  'duration-sheet',
  'motion-shift',
]

const light = await load([
  'console/theme.light.tokens.json',
  'console/derived.tokens.json',
])
const dark = await load(['console/theme.dark.tokens.json'])
// Black is the dark theme on true black: the black file overrides some of dark's values,
// and the roles re-resolve against them, so the block carries the whole dark plan.
const black = await load([
  'console/theme.dark.tokens.json',
  'console/theme.black.tokens.json',
])
// More contrast: each theme with its contrast file loaded last, so only those values change
// and the roles re-resolve against them. The black theme takes the dark contrast file under
// its own values, then its own contrast file over them.
const contrastLight = await load([
  'console/theme.light.tokens.json',
  'console/derived.tokens.json',
  'console/theme.contrast.light.tokens.json',
])
const contrastDark = await load([
  'console/theme.dark.tokens.json',
  'console/theme.contrast.dark.tokens.json',
])
const contrastBlack = await load([
  'console/theme.dark.tokens.json',
  'console/theme.contrast.dark.tokens.json',
  'console/theme.black.tokens.json',
  'console/theme.contrast.black.tokens.json',
])
const primAll = await load(['console/primitives.tokens.json'])
// Density and pace carry one value per variant under the same leaf name; they are read
// by their group path and emitted in their own blocks, never through the @theme map.
const variantGroups = new Set(['density', 'pace', 'type-scale', 'typeface'])
const prim = primAll.filter((e) => !variantGroups.has(e.path[0]))
function variant(group, name) {
  const entries = primAll.filter(
    (e) => e.path[0] === group && e.path[1] === name,
  )
  if (entries.length === 0) throw new Error(`no ${group}.${name} tokens`)
  return entries
}

const PALETTE = [
  { comment: 'Palette — neutrals', names: PALETTE_NEUTRALS },
  { comment: 'Palette — text', names: PALETTE_TEXT },
  { comment: 'Palette — the brand orange, by role', names: PALETTE_ACCENT },
  { comment: 'Palette — status and diff', names: PALETTE_STATUS },
  { comment: 'Palette — inverse (the toast)', names: PALETTE_INVERSE },
  { comment: 'Palette — tool data colours', names: PALETTE_TOOLS },
  { comment: 'Palette — account accent colours', names: PALETTE_ACCOUNTS },
  { comment: 'Palette — depth', names: PALETTE_DEPTH },
]
const ROLES = [
  { comment: 'Roles — surfaces and text', names: SURFACES },
  { comment: 'Roles — the orange', names: ACCENT },
  { comment: 'Roles — status', names: SEMANTIC },
  {
    comment: 'Roles — access-graph confidence (a cool axis apart from status)',
    names: CONFIDENCE,
  },
  { comment: 'Roles — elevation', names: ELEV },
  {
    comment: 'Roles — selection indicator, >=3:1 on its neighbours (SC 1.4.11)',
    names: SELECTION,
  },
]

const rootBlock = block(':root', light, [
  ...PALETTE.map((s) => ({ ...s, comment: `${s.comment} — LIGHT` })),
  ...ROLES,
  {
    comment: 'Status hairlines, mixed at runtime from the theme status color',
    names: DERIVED,
  },
])

const darkBlock = block('.dark', dark, [
  ...PALETTE.map((s) => ({ ...s, comment: `${s.comment} — DARK` })),
  ...ROLES,
])

// `.dark.black`: the html element carries both classes, so every dark style still applies
// and this block, more specific than `.dark`, swaps the values.
const blackBlock = block('.dark.black', black, [
  ...PALETTE.map((s) => ({ ...s, comment: `${s.comment} — BLACK` })),
  ...ROLES,
])

// TRUST CHROME. The approval card, the consent and step-up dialogs, the
// provenance chips and the edition badges carry a decision, so a brand accent or a pack
// variable set on :root or <html> must not reach them. Each of these blocks declares the
// SAME plan at the surface itself (a declaration on the element always beats an inherited
// one), so inside `[data-trust-chrome]` every colour is the host's, per theme. They are
// emitted from the sources above: a token changed once changes here too, and the three
// selectors mirror the three theme blocks.
const trustSections = (suffix) => [
  ...PALETTE.map((s) => ({ ...s, comment: `${s.comment} — ${suffix}` })),
  ...ROLES,
]
const trustLightBlock = block('[data-trust-chrome]', light, [
  ...trustSections('TRUST CHROME, LIGHT'),
  { comment: 'Status hairlines', names: DERIVED },
])
const trustDarkBlock = block('.dark [data-trust-chrome]', dark, [
  ...trustSections('TRUST CHROME, DARK'),
])
const trustBlackBlock = block('.dark.black [data-trust-chrome]', black, [
  ...trustSections('TRUST CHROME, BLACK'),
])

// MORE CONTRAST. Settings › General › Appearance sets `data-contrast="more"` on <html>.
// Each block declares the whole plan of its theme, on the page and on the trust chrome
// alike (the chrome keeps the host's colours, and more contrast is the host's choice).
// The light block skips `.dark`, so it never reaches the dark themes, and each selector
// is more specific than the theme block it raises, wherever it sits in the file.
const contrastLightBlock = block(
  ":root:not(.dark)[data-contrast='more'], :root:not(.dark)[data-contrast='more'] [data-trust-chrome]",
  contrastLight,
  [
    ...PALETTE.map((s) => ({
      ...s,
      comment: `${s.comment} — LIGHT, MORE CONTRAST`,
    })),
    ...ROLES,
    { comment: 'Status hairlines', names: DERIVED },
  ],
)
const contrastDarkBlock = block(
  ".dark[data-contrast='more'], .dark[data-contrast='more'] [data-trust-chrome]",
  contrastDark,
  [
    ...PALETTE.map((s) => ({
      ...s,
      comment: `${s.comment} — DARK, MORE CONTRAST`,
    })),
    ...ROLES,
  ],
)
const contrastBlackBlock = block(
  ".dark.black[data-contrast='more'], .dark.black[data-contrast='more'] [data-trust-chrome]",
  contrastBlack,
  [
    ...PALETTE.map((s) => ({
      ...s,
      comment: `${s.comment} — BLACK, MORE CONTRAST`,
    })),
    ...ROLES,
  ],
)

const comfortableBlock = block(
  ":root, [data-density='comfortable']",
  variant('density', 'comfortable'),
  [{ comment: 'Density — comfortable (the default)', names: DENSITY }],
)
// Its own :root block, after the two themes: the first :root of the file stays the
// light theme, and this one sits before the two blocks that stop movement.
const motionBlock = block(':root', variant('pace', 'full'), [
  { comment: 'Motion — durations and entrance distance', names: PACE },
])
const compactBlock = block(
  "[data-density='compact']",
  variant('density', 'compact'),
  [
    {
      comment: 'Density — compact (spacing only; type does not change)',
      names: DENSITY,
    },
  ],
)
// The font size: the browser's by default, larger by attribute (src/index.css sizes the
// root from it, and every rem follows).
const fontDefaultBlock = block(
  ":root, [data-font-size='default']",
  variant('type-scale', 'default'),
  [{ comment: "Font size — the browser's (the default)", names: TYPE_SCALE }],
)
const fontLargeBlock = block(
  "[data-font-size='large']",
  variant('type-scale', 'large'),
  [{ comment: 'Font size — large', names: TYPE_SCALE }],
)
const fontLargerBlock = block(
  "[data-font-size='larger']",
  variant('type-scale', 'larger'),
  [{ comment: 'Font size — larger', names: TYPE_SCALE }],
)
// The font: the product's own faces by default, the device's or the face of code by
// attribute. The @theme entries `font-sans` and `font-display` read these two.
const faceDefaultBlock = block(
  ":root, [data-font='default']",
  variant('typeface', 'default'),
  [{ comment: "Font — the product's own (the default)", names: TYPEFACE }],
)
const faceSystemBlock = block(
  "[data-font='system']",
  variant('typeface', 'system'),
  [{ comment: "Font — the device's own", names: TYPEFACE }],
)
const faceMonoBlock = block("[data-font='mono']", variant('typeface', 'mono'), [
  { comment: 'Font — the face of code', names: TYPEFACE },
])
const reduced = variant('pace', 'reduced')
const reducedSections = [
  { comment: 'Reduced motion — movement stops', names: PACE },
]
const reducedMediaBlock = block(':root', reduced, reducedSections)
  .split('\n')
  .map((l) => `  ${l}`)
  .join('\n')
const reducedBlock = block("[data-motion='reduce']", reduced, reducedSections)

// @theme inline maps the theme-switched CSS vars to Tailwind 4 color utilities
// (re-resolved per theme at runtime), plus the theme-independent primitives.
const themeColorNames = [
  ...PALETTE_NEUTRALS,
  ...PALETTE_TEXT,
  ...PALETTE_ACCENT,
  ...PALETTE_STATUS,
  ...PALETTE_INVERSE,
  ...PALETTE_TOOLS,
  ...PALETTE_ACCOUNTS,
  ...SURFACES,
  ...ACCENT,
  ...SEMANTIC,
  ...CONFIDENCE,
  ...DERIVED,
  ...SELECTION,
]
const primMap = new Map(prim.map((e) => [e.name, e.value]))
const themeLines = ['@theme inline {']
themeLines.push('  /* Palette and roles — mapped to the theme vars */')
for (const name of themeColorNames)
  themeLines.push(`  --color-${name}: var(--${name});`)
themeLines.push('')
themeLines.push(
  '  /* Neutral graphite ramp — surfaces/wells + access-graph neutrals beyond the semantic tokens */',
)
for (const name of GRAPHITE)
  themeLines.push(`  --color-${name}: ${primMap.get(name)};`)
themeLines.push('')
themeLines.push('  /* Typography — self-hosted in src/styles/fonts.css */')
for (const name of FONTS)
  themeLines.push(`  --${name}:\n    ${primMap.get(name)};`)
themeLines.push('')
themeLines.push('  /* Radii — controls, wells, tiles, cards, panels */')
for (const name of RADII) themeLines.push(`  --${name}: ${primMap.get(name)};`)
themeLines.push('')
themeLines.push('  /* Elevation (theme-switched via --elev-*) */')
for (const name of ELEV)
  themeLines.push(`  --shadow-${name.replace('elev-', '')}: var(--${name});`)
themeLines.push('')
themeLines.push('  /* Motion — one easing curve, no bounce */')
themeLines.push(`  --ease-out: ${primMap.get('ease-out')};`)
themeLines.push(`  --ease-in: ${primMap.get('ease-in')};`)
// The defaults every `transition`/`transition-colors` utility inherits. They are
// emitted next to the curves they use so a reader sees the whole motion decision at
// once, and `block()`'s orphan check (above) still guarantees nothing is dropped.
for (const name of MOTION_DEFAULTS) {
  if (!primMap.has(name))
    throw new Error(`token missing for @theme inline: --${name}`)
  themeLines.push(`  --${name}: ${primMap.get(name)};`)
}
themeLines.push('')
themeLines.push(
  '  /* Type ladder — size + leading + tracking + weight per step */',
)
for (const step of TYPE_STEPS) {
  const base = `text-${step}`
  if (!primMap.has(base))
    throw new Error(`token missing for @theme inline: --${base}`)
  themeLines.push(`  --${base}: ${primMap.get(base)};`)
  for (const sub of TYPE_SUBKEYS) {
    const name = `${base}--${sub}`
    // Tracking and weight are optional per step on purpose: `text-body` inherits the
    // page's, and emitting an empty sub-key would override it with nothing.
    if (primMap.has(name)) themeLines.push(`  --${name}: ${primMap.get(name)};`)
  }
}
themeLines.push('')
themeLines.push(
  '  /* Layout — the shell geometry, named rather than bracketed */',
)
for (const name of LAYOUT) {
  if (!primMap.has(name))
    throw new Error(`token missing for @theme inline: --${name}`)
  themeLines.push(`  --${name}: ${primMap.get(name)};`)
}
themeLines.push('}')

const header = `/* SPDX-FileCopyrightText: 2026 Olivares AI */
/* SPDX-License-Identifier: AGPL-3.0-only */

/*
 * Olivares AI console — design tokens (direction A2).
 *
 * GENERATED FILE — DO NOT EDIT. Source of truth: web/tokens/console/*.tokens.json
 * (DTCG 2025.10). Regenerate with \`pnpm tokens\`; \`pnpm tokens:check\` guards drift in CI.
 * Blocks, in order: the LIGHT theme (:root), the DARK theme (.dark), the BLACK theme
 * (.dark.black, dark on true black), the Tailwind 4
 * @theme inline mapping, the trust chrome, more contrast for each theme (by attribute),
 * density (comfortable by default, compact by attribute), the font size and the font (by
 * attribute) and motion (stopped under prefers-reduced-motion and under the Reduce motion
 * setting).
 * Each theme holds the palette — four neutrals with a tile, a well, a pane and the hover,
 * selection and pressed layers, three text tones, the single brand orange #f08000 by role,
 * status colors with soft fills, the inverse surface of a toast, four tool data colours, nine
 * account accent colours, the one line of a panel and the neutral shadows of what floats —
 * and the role names the components use, each resolved from the palette.
 * scripts/check-brand-parity.mjs pins the subset the website shares to this file. Every text
 * token is at least 4.5:1 and every control boundary, focus ring and selection border at
 * least 3:1 on every surface of its theme (src/styles/tokens.test.ts measures the 840 pairs).
 */
`

writeFileSync(
  OUT,
  `${header}\n${rootBlock}\n\n${darkBlock}\n\n${blackBlock}\n\n${themeLines.join('\n')}\n\n` +
    `${trustLightBlock}\n\n${trustDarkBlock}\n\n${trustBlackBlock}\n\n` +
    `${contrastLightBlock}\n\n${contrastDarkBlock}\n\n${contrastBlackBlock}\n\n` +
    `${comfortableBlock}\n\n${compactBlock}\n\n` +
    `${fontDefaultBlock}\n\n${fontLargeBlock}\n\n${fontLargerBlock}\n\n` +
    `${faceDefaultBlock}\n\n${faceSystemBlock}\n\n${faceMonoBlock}\n\n${motionBlock}\n\n` +
    `@media (prefers-reduced-motion: reduce) {\n${reducedMediaBlock}\n}\n\n${reducedBlock}\n`,
)
console.log(
  `tokens.css written (${light.length} light, ${dark.length} dark, ${black.length} black, ${primAll.length} primitives)`,
)
