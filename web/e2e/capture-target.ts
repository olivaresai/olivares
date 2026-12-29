// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The surface a capture accredits is declared by its caller, never inferred from
// what the DOM happens to contain. The app shell exposes headings of its own
// before a lazy route mounts, and a dialog can hold more than one heading, so a
// resolver that picks among them can accredit the wrong screen.
//
// `capture-target.spec.ts` drives these same functions over synthetic DOM.
import { createHash } from 'node:crypto'

import { expect, type Locator, type Page } from '@playwright/test'

export const PLAZO_OBJETIVO = 60_000

// Both facts come from the running engine. A licensed binary can carry a module
// even when its current license does not let it serve the captured view.
export function servesPaidCapture(
  required: string,
  build: string,
  licensed?: string,
): boolean {
  if (required !== 'engineer' && required !== 'business')
    throw new Error(`Unknown capture placement: ${required}`)
  if (build === 'community') return false
  if (!['engineer', 'business', 'enterprise'].includes(build))
    throw new Error(`Unknown capture build: ${build}`)
  return (
    licensed === 'business' ||
    licensed === 'enterprise' ||
    (required === 'engineer' && licensed === 'engineer')
  )
}

// The error route renders its own H1, which is how it stays distinguishable from
// any declared target.
export const paginaDeError = (page: Page): Locator =>
  page.getByRole('heading', { level: 1, name: /^Page not found$/i })

// A page take. Global, not scoped to `main`: login, setup and the status page
// render their H1 outside the app shell and do not use PageHeader.
export const encabezadoDePagina = (
  page: Page,
  nombre: RegExp | string,
): Locator => page.getByRole('heading', { level: 1, name: nombre })

// A dialog take whose title is a fixed string. Selected by exact name because a
// dialog can carry several headings — StepUpHost renders the DialogTitle and the
// panel's own CardTitle, both h2.
export const encabezadoDeDialogo = (page: Page, nombre: string): Locator =>
  page.getByRole('dialog').getByRole('heading', { name: nombre, exact: true })

// A dialog take whose title is dynamic (the session and workspace sheets). The
// heading is resolved through the dialog's `aria-labelledby`, so the surface is
// named by the accessibility tree instead of by heading order.
//
// The dialog must already be unique and labelled: that is waited on, and the
// attribute is only read afterwards.
export async function encabezadoDelDialogoAbierto(
  page: Page,
): Promise<Locator> {
  const dialogo = page.locator('[role="dialog"][aria-labelledby]')
  await expect(
    dialogo,
    'there is not a single open dialog that declares aria-labelledby',
  ).toBeVisible({ timeout: PLAZO_OBJETIVO })
  const id = await dialogo.getAttribute('aria-labelledby')
  if (!id) throw new Error('the open dialog does not declare aria-labelledby')
  return page.locator(`[id="${id}"]`)
}

/**
 * Waits for the declared surface and returns its text.
 *
 * No `.first()` anywhere: an ambiguous target fails on strictness rather than
 * being resolved by DOM order. `or(paginaDeError)` keeps the Page-not-found floor
 * reachable within the same wait, and if both were visible the union would match
 * two elements and fail too — the error is never chosen over the target.
 */
export async function esperarEncabezado(
  page: Page,
  {
    id,
    ruta,
    objetivo,
    // Las celdas reales no lo pasan: usan el plazo de siempre. Solo los controles sinteticos lo
    // acortan, para que un caso negativo no gaste el plazo entero en demostrar que no aparece.
    plazo = PLAZO_OBJETIVO,
  }: { id: string; ruta: string; objetivo: Locator; plazo?: number },
): Promise<string> {
  const error = paginaDeError(page)
  await expect(
    objetivo.or(error),
    `${id}: the declared heading did not appear for ${ruta}`,
  ).toBeVisible({ timeout: plazo })
  expect(
    await error.isVisible(),
    `${id}: route ${ruta} served the ERROR page, not the view`,
  ).toBe(false)
  return ((await objetivo.textContent()) ?? '').trim()
}

// Selection markers a caller needs on top of its heading: the tab that must be
// selected, an overlay that must be open. Retryable, so a slow panel is not a
// false accusation.
export async function exigirMarcadores(
  id: string,
  marcadores: Locator[],
): Promise<void> {
  for (const marcador of marcadores) {
    await expect(
      marcador,
      `${id}: a selection marker declared by the cell was not met`,
    ).toBeVisible({ timeout: PLAZO_OBJETIVO })
  }
}

// A published capture outlives the release that took it. The build number in the top bar and the
// live counts of the shell (open sessions, pending approvals) date it, so they are hidden before the
// shot. Counts a page owns, inside <main>, stay. The version is the string /v1/server-info reports.
export async function ocultarMarcasDeRelease(
  page: Page,
  version: string,
): Promise<void> {
  await page.evaluate((marca) => {
    if (!document.getElementById('capture-release-marks')) {
      const style = document.createElement('style')
      style.id = 'capture-release-marks'
      style.textContent =
        '[data-slot="count-badge"]:not(main *){visibility:hidden}'
      document.head.append(style)
    }
    for (const el of Array.from(document.querySelectorAll('span'))) {
      if (el.children.length === 0 && el.textContent?.trim() === marca) {
        el.style.visibility = 'hidden'
        // The dot that separated the version from what came before it goes with it.
        const antes = el.previousElementSibling as HTMLElement | null
        if (antes?.textContent?.trim() === '·')
          antes.style.visibility = 'hidden'
      }
    }
  }, version)
}

export const activeAgentStopBanner =
  /^(?:Kill switch\s*)?[1-9]\d* agent stops? active\s*The stopped agents cannot act: their tool calls, MCP calls and other actions are refused\.$/

// Visible data rows in the page tables.
export const filasDeDatos = (page: Page): Promise<number> =>
  page.evaluate(() => {
    const raiz = document.querySelector('main') ?? document.body
    return Array.from(raiz.querySelectorAll('tbody tr')).filter(
      (tr) =>
        tr.getClientRects().length > 0 &&
        !tr.querySelector('[data-slot="empty-state"]'),
    ).length
  })

const MONTH =
  'Jan(?:uary)?|Feb(?:ruary)?|Mar(?:ch)?|Apr(?:il)?|May|June?|July?|Aug(?:ust)?|Sep(?:t(?:ember)?)?|Oct(?:ober)?|Nov(?:ember)?|Dec(?:ember)?'
// A date that dates the image, in any order a locale writes it: "Oct 12", "Oct 12, 2026", "12 Oct 2026",
// "October 2026", "2026-10-12", "2026-10-12T11:54:25Z", "2026/10/12", "12.10.2026", "10/12/2026". Relative times
// ("2 minutes ago"), ratios ("3/4/10"), versions and addresses ("2.4.0", "127.0.0.1") do not date it. A numeric
// date needs a four-digit year. The digit lookarounds, not \b, because an ISO timestamp continues with "T".
// \s, not a space: the console writes a no-break space in some locales.
const dateFor = (month: string) =>
  new RegExp(
    `\\b(?:${month})\\.?\\s\\d{1,2}\\b|\\b\\d{1,2}(?:st|nd|rd|th)?\\s(?:${month})\\b|\\b(?:${month})\\.?\\s\\d{4}\\b` +
      `|(?<!\\d)\\d{4}[./-]\\d{1,2}[./-]\\d{1,2}(?!\\d)|(?<!\\d)\\d{1,2}[./-]\\d{1,2}[./-]\\d{4}(?!\\d)`,
  )
const DATE = dateFor(MONTH)
// text-transform: uppercase is shown by innerText but not spelled in the DOM, so the month names are checked in
// capitals too (not case-insensitively: "may 5 times" is prose).
const DATE_CAPS = dateFor(MONTH.toUpperCase())
// The only e-mail addresses a published capture may show: the demo company's, Larkspur Freight (larkspur.example). The
// same rule as `email-not-demo` in scripts/footage/deny-list.txt, which reads the published images; here it refuses
// the page before the shot.
const EMAIL_NOT_DEMO =
  /[a-z0-9._%+-]+@(?!(?:[a-z0-9-]+\.)*larkspur\.example(?![a-z0-9.-]))[a-z0-9-]+(?:\.[a-z0-9-]+)+/i
// The capture harness signs in as the administrator first-boot setup creates (scripts/docs-captures.sh): the engine's
// demo account, which is not one of the Larkspur cast. Where a page lists it (People), its address is masked the way
// a date is; the row, its name and its role stay.
export const HARNESS_ADMIN_EMAIL = 'demo@olivares.local'
// Names that exist only because a harness or a seeder made them: the capture's own member accounts and
// decisions (also in plural and in capitals), the volume seeder's rows and a mktemp folder.
const HARNESS_NAME =
  /\b(?:docs|demo)-capture[\w-]*|\bdemo-vol-[\w-]*|\btmp\.[a-z0-9]{6,}/
// The per-run demo workspace folder, demo-XXXXXX. A random mktemp suffix has a digit or a capital; a word such as
// "demo-estate" has neither.
const DEMO_FOLDER = /\bdemo-(?=[A-Za-z0-9]*[0-9A-Z])[A-Za-z0-9]{6}\b/

// Text that reads as unfinished: raw markdown the console did not render, or a placeholder that leaked from a
// missing value or an unfilled template. Prose, arithmetic, a "Todo" column and a shell variable in a guide
// (`${TOKEN}`) are none of these. A glob (`src/**/x`) and a masked value (`**** ****`) are not bold text: the
// guards are those of MARKDOWN_CRUDO below, so the two checks never disagree on the same page.
const RAW_MARKDOWN: RegExp[] = [
  /(?<![*/\w])\*\*(?=[^\s*/])[^*\n]{0,80}[^\s*/]\*\*(?![*/\w])/,
  /```/,
  /(^|\n)#{1,6} \S/,
  /\[[^\]\n]{1,80}\]\((?:https?:\/\/|\/)[^)\s]*\)/,
  /(^|\s)`[^`\n]{1,80}`/,
  /(^|\n)\s*[-*] \S[^\n]*\n\s*[-*] \S/,
]
const PLACEHOLDER: RegExp[] = [
  /\b(?:undefined|NaN)\b|\[object Object\]/,
  /\b(?:TODO|TBD|FIXME)\b/,
  /lorem ipsum/i,
  /\{\{[^}\n]+\}\}/,
]
export function unfinishedText(
  text: string,
): { kind: 'markdown' | 'placeholder'; found: string } | null {
  for (const re of RAW_MARKDOWN) {
    const hit = re.exec(text)
    if (hit) return { kind: 'markdown', found: hit[0].trim().slice(0, 80) }
  }
  for (const re of PLACEHOLDER) {
    const hit = re.exec(text)
    if (hit) return { kind: 'placeholder', found: hit[0].trim().slice(0, 80) }
  }
  return null
}

// A feature the build or the edition does not serve says so in one of these slots.
const UNAVAILABLE_SLOTS = [
  'module-not-enabled',
  'not-in-edition',
  'capability-undisclosed',
  'capability-unavailable',
]
  .map((slot) => `[data-slot="${slot}"]:visible`)
  .join(', ')

// A date the product prints is the day the capture was taken, and no seeder can move it: the console formats the
// server's own timestamps. It is masked the way the version mark is hidden: the text keeps its box and is drawn as a
// soft bar, so a column of times reads as deliberately not shown and not as missing data. Nothing is rewritten and
// nothing is invented. The mask takes the year and the time that follow the day with it ("Oct 12, 2026, 3:15 PM",
// "2026-10-12T11:54:25Z"). A value in a field is not text and stays, so the shutter check still refuses it.
const DATE_TAIL =
  '(?:,?\\s*(?:19|20)\\d{2}\\b)?(?:T\\d{2}:\\d{2}(?::\\d{2}(?:\\.\\d+)?)?(?:Z|[+-]\\d{2}:?\\d{2})?|,?\\s*(?:at\\s*)?\\d{1,2}:\\d{2}(?::\\d{2})?(?:\\s?[AaPp]\\.?[Mm]\\.?)?)?'

// A clock time on its own, the way the console writes the hour of a read ("Last updated: 3:15:42 PM"). The date
// that dates the image does not reach it, and it changes on every run, so the same estate would never give the same
// bytes twice. Only the 12-hour form with AM/PM: a duration ("1:30:00") and a timecode are not the hour of the shot.
// \s, not a space: ICU writes a narrow no-break space before PM.
const CLOCK = '\\b\\d{1,2}:\\d{2}(?::\\d{2})?\\s?[AaPp]\\.?[Mm]\\.?(?![A-Za-z])'

// Words that only introduce the date go with it: "attested through entry 793 by the checkpoint of <date>" reads
// whole as "attested through entry 793", where a bar at its end reads as an error. The comma of "Last day, <date>" and
// the dot of "No sign-in · <date>" go the same way, and so do the words of "Renews automatically; next refresh <date>".
const LEAD_IN = '(?:\\s+by the checkpoint of|;\\s+next refresh|,|\\s*·)\\s+'

// A chart whose labels are days ("Dec 3", "Dec 5", "Dec 7") keeps them: with no year they do not date the image, and
// a trend without its axis cannot be read. One day alone is not an axis and is hidden like any other date.
const AXIS_DAY = `^(?:${MONTH})\\.?\\s\\d{1,2}$`
const AXIS_MARK = 'data-capture-axis'

// The release number, however it is written (V0.1, v0.1, "Released in 0.1."), is masked the same way when the caller
// names it. A "$0.1" or "10.1" is not it. The shutter check reads the same pattern.
const releasePattern = (version: string) =>
  `(?<![\\w.$])[Vv]?${version.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}(?!\\w|\\.\\d|%)`

export async function ocultarFechas(
  page: Page,
  { version }: { version?: string } = {},
): Promise<number> {
  return page.evaluate(
    ({ date, caps, tail, clock, account, release, leadIn, day, axis }) => {
      const lead = new RegExp(`^${leadIn}`)
      const isDay = new RegExp(day)
      for (const chart of document.querySelectorAll('svg')) {
        const days = [...chart.querySelectorAll('text, tspan')].filter(
          (el) => !el.children.length && isDay.test(el.textContent ?? ''),
        )
        if (days.length > 2) for (const el of days) el.setAttribute(axis, '')
      }
      const re = new RegExp(
        `${leadIn}(?:${date})${tail}|(?:${date})${tail}|(?:${caps})${tail}|${clock}|${account}${release ? `|${release}` : ''}`,
        'g',
      )
      const skip = new Set([
        'SCRIPT',
        'STYLE',
        'NOSCRIPT',
        'TEXTAREA',
        'OPTION',
      ])
      const texts: Text[] = []
      const walker = document.createTreeWalker(
        document.body,
        NodeFilter.SHOW_TEXT,
      )
      for (let n = walker.nextNode(); n; n = walker.nextNode()) {
        const node = n as Text
        const parent = node.parentElement
        if (
          !parent ||
          skip.has(parent.tagName) ||
          parent.closest(`[data-capture-mask], [${axis}]`)
        )
          continue
        re.lastIndex = 0
        if (!re.test(node.data)) continue
        // A chart's label hidden by an earlier call stays hidden and is not a new one: the count says what appeared.
        if (getComputedStyle(parent).visibility === 'hidden') continue
        texts.push(node)
      }
      // What was replaced, so that `restaurarFechas` puts the page's own nodes back after the shot: the framework
      // that rendered them keeps a reference to each, and the light and dark shots share one page.
      const w = window as unknown as { __captureMasks?: unknown[] }
      const registry = (w.__captureMasks ??= [])
      let masked = 0
      for (const node of texts) {
        const parent = node.parentElement!
        if (
          parent instanceof SVGElement ||
          (parent.closest('figure') && !parent.children.length)
        ) {
          // A chart's label is the date alone, hidden whole: an SVG one has no inline box to wrap, and a bar
          // under an axis reads as data.
          registry.push({ svg: parent, was: parent.style.visibility })
          parent.style.visibility = 'hidden'
          masked += 1
          continue
        }
        const pieces = document.createDocumentFragment()
        let last = 0
        re.lastIndex = 0
        for (let m = re.exec(node.data); m; m = re.exec(node.data)) {
          if (m.index > last) pieces.append(node.data.slice(last, m.index))
          const bar = document.createElement('span')
          bar.setAttribute('data-capture-mask', '')
          bar.style.cssText = lead.test(m[0])
            ? 'display:none'
            : 'display:inline-block;border-radius:4px;background:rgba(127,127,127,.26)'
          const hidden = document.createElement('span')
          hidden.style.visibility = 'hidden'
          hidden.textContent = m[0]
          bar.append(hidden)
          pieces.append(bar)
          last = m.index + m[0].length
          masked += 1
        }
        if (last < node.data.length) pieces.append(node.data.slice(last))
        registry.push({ original: node, made: Array.from(pieces.childNodes) })
        node.replaceWith(pieces)
      }
      return masked
    },
    {
      date: DATE.source,
      caps: DATE_CAPS.source,
      tail: DATE_TAIL,
      clock: CLOCK,
      account: HARNESS_ADMIN_EMAIL.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'),
      release: version ? releasePattern(version) : '',
      leadIn: LEAD_IN,
      day: AXIS_DAY,
      axis: AXIS_MARK,
    },
  )
}

// The page keeps reading while it is photographed, and a chart or a table it draws again brings its dates back
// between the mask and the check. They are masked and checked again; a date the mask does not reach is refused as
// before, a moment later.
export async function ocultarYExigirInstante(
  page: Page,
  id: string,
  { version }: { version: string },
): Promise<void> {
  await expect(async () => {
    await ocultarFechas(page, { version })
    await exigirInstanteLimpio(page, id, { version })
  }).toPass({ intervals: [200], timeout: 5_000 })
}

// A window ends where it ends, and a line of text it cuts through the middle reads as a broken image. Whatever the
// lower edge of a scrolling region (or of the window) cuts is left out of the shot: a control, an icon or a badge
// whole, a paragraph from the cut line on, and what else stands on that line of its row. A card's border runs on, so the
// page still reads as one that continues.
export async function limpiarBordeInferior(page: Page): Promise<number> {
  return page.evaluate(() => {
    const regions = [...document.querySelectorAll<HTMLElement>('body *')]
      .filter(
        (el) =>
          // A region no taller than one control cuts no row: a name for a screen reader is one clipped pixel.
          el.clientHeight > 44 &&
          el.scrollHeight - el.clientHeight > 1 &&
          /auto|scroll|hidden|clip/.test(getComputedStyle(el).overflowY) &&
          el.getClientRects().length > 0,
      )
      .map((el) => ({
        el: el as Element,
        edge: Math.min(el.getBoundingClientRect().bottom, innerHeight),
      }))
    regions.push({ el: document.body, edge: innerHeight })
    const cuts = (r: DOMRect, edge: number) =>
      r.width > 0 && r.top < edge - 1 && r.bottom > edge + 1
    const drop = (el: HTMLElement | SVGElement, clip: string) => {
      el.setAttribute('data-capture-cut', el.style.clipPath)
      el.style.clipPath = clip
    }
    let dropped = 0
    for (const { el: region, edge } of regions) {
      const cut: { el: Element; middle: number }[] = []
      const middleOf = (r: DOMRect) => (r.top + r.bottom) / 2
      for (const el of region.querySelectorAll<HTMLElement | SVGElement>(
        'a, button, svg, img, input, select, [role="switch"]',
      )) {
        if (el.closest('[data-capture-cut]')) continue
        if (!cuts(el.getBoundingClientRect(), edge)) continue
        // A row that is one large link holds lines of its own: they are cut below, one by one.
        if (el.getBoundingClientRect().height > 44) continue
        cut.push({ el, middle: middleOf(el.getBoundingClientRect()) })
        drop(el, 'inset(100%)')
        dropped += 1
      }
      // A badge or a tile has its own ground, so its edge shows before its text is cut.
      for (const el of region.querySelectorAll<HTMLElement>('span, div, p')) {
        const box = el.getBoundingClientRect()
        if (box.height > 40 || !cuts(box, edge)) continue
        if (el.closest('[data-capture-cut]')) continue
        const { backgroundColor, borderTopWidth, borderBottomWidth } =
          getComputedStyle(el)
        const ground = !/^(transparent|rgba\(.*, 0\))$/.test(backgroundColor)
        const framed = borderTopWidth !== '0px' && borderBottomWidth !== '0px'
        if (!ground && !framed) continue
        cut.push({ el, middle: middleOf(box) })
        drop(el, 'inset(100%)')
        dropped += 1
      }
      const walker = document.createTreeWalker(region, NodeFilter.SHOW_TEXT)
      for (let n = walker.nextNode(); n; n = walker.nextNode()) {
        const el = n.parentElement
        if (!el || !n.textContent?.trim() || el.closest('[data-capture-cut]'))
          continue
        const range = document.createRange()
        range.selectNodeContents(n)
        const line = [...range.getClientRects()].find((r) => cuts(r, edge))
        if (!line) continue
        const box = el.getBoundingClientRect()
        drop(el, `inset(0 0 ${Math.ceil(box.bottom - line.top)}px 0)`)
        cut.push({ el, middle: middleOf(line) })
        dropped += 1
      }
      // The smaller text of the same row ends above the edge, and alone it reads as a row with half its cells.
      for (const { el: part, middle } of cut) {
        let row = part
        while (
          row.parentElement &&
          row.parentElement.getBoundingClientRect().height <= 96
        )
          row = row.parentElement
        for (const el of row.querySelectorAll<HTMLElement | SVGElement>('*')) {
          if (el.closest('[data-capture-cut]')) continue
          const box = el.getBoundingClientRect()
          const leaf =
            el instanceof SVGSVGElement ||
            [...el.childNodes].some(
              (c) => c.nodeType === Node.TEXT_NODE && c.textContent?.trim(),
            )
          if (!leaf || box.height > 40) continue
          if (Math.abs(middleOf(box) - middle) > 6) continue
          drop(el, 'inset(100%)')
          dropped += 1
        }
      }
      // A card of which only the upper border and nothing of its content is left reads as an empty box.
      for (const el of region.querySelectorAll<HTMLElement>(
        'div, section, article, li',
      )) {
        const { borderTopWidth, borderTopLeftRadius } = getComputedStyle(el)
        if (borderTopWidth === '0px' || borderTopLeftRadius === '0px') continue
        if (!cuts(el.getBoundingClientRect(), edge)) continue
        if (el.closest('[data-capture-cut]')) continue
        const texts = document.createTreeWalker(el, NodeFilter.SHOW_TEXT)
        let shown = [...el.querySelectorAll('svg, img, button, input')].some(
          (c) => {
            const r = c.getBoundingClientRect()
            return r.width > 0 && r.bottom <= edge + 1
          },
        )
        for (let n = texts.nextNode(); n && !shown; n = texts.nextNode()) {
          if (!n.textContent?.trim()) continue
          const range = document.createRange()
          range.selectNodeContents(n)
          shown = [...range.getClientRects()].some((r) => r.bottom <= edge + 1)
        }
        if (shown) continue
        drop(el, 'inset(100%)')
        dropped += 1
      }
    }
    return dropped
  })
}

/** Where the page's boxes stand, to tell a page at rest from one that a late answer still moves. */
export const posiciones = (page: Page): Promise<string> =>
  page.evaluate(() =>
    Array.from(document.querySelectorAll('main *:not(svg, svg *)'), (el) =>
      Math.round(el.getBoundingClientRect().top),
    ).join(),
  )

/** Puts back what `limpiarBordeInferior` left out. */
export async function restaurarBordeInferior(page: Page): Promise<void> {
  await page.evaluate(() => {
    for (const el of document.querySelectorAll<HTMLElement | SVGElement>(
      '[data-capture-cut]',
    )) {
      el.style.clipPath = el.getAttribute('data-capture-cut') ?? ''
      el.removeAttribute('data-capture-cut')
    }
  })
}

/** Puts back what `ocultarFechas` replaced: the page's own text nodes, in place, and the chart labels' visibility. */
export async function restaurarFechas(page: Page): Promise<void> {
  await page.evaluate(() => {
    type Mask = {
      original?: Text
      made?: Node[]
      svg?: SVGElement | HTMLElement
      was?: string
    }
    const w = window as unknown as { __captureMasks?: Mask[] }
    for (const m of (w.__captureMasks ?? []).reverse()) {
      if (m.svg) {
        m.svg.style.visibility = m.was ?? ''
        continue
      }
      const [first, ...rest] = m.made ?? []
      if (first?.parentNode && m.original)
        first.parentNode.insertBefore(m.original, first)
      for (const n of first ? [first, ...rest] : [])
        n.parentNode?.removeChild(n)
    }
    w.__captureMasks = []
  })
}

// What is on screen as text: the page's rendered text and the values of its fields, which are on screen but not in
// innerText. A native select the page hides from everyone (aria-hidden: the one Radix keeps beside its listbox for
// forms) is not on screen, yet innerText reads every option of it, and an option cannot hold the mask a date gets:
// it is left out for the read and put back at once.
const visibleText = (page: Page): Promise<string> =>
  page.evaluate(() => {
    const hidden = Array.from(document.querySelectorAll('select')).filter(
      (el) => el.closest('[aria-hidden="true"]') !== null,
    )
    const was = hidden.map((el) => el.style.display)
    for (const el of hidden) el.style.display = 'none'
    try {
      return [
        document.body.innerText,
        ...Array.from(
          document.querySelectorAll('input,textarea'),
          (el) => (el as HTMLInputElement).value,
        ),
      ].join('\n')
    } finally {
      hidden.forEach((el, i) => (el.style.display = was[i]))
    }
  })

/**
 * What a reader takes for broken or unfinished: an error screen, a feature the build does not serve, raw markdown
 * and a leaked placeholder. Run before `ocultarFechas`: a date inside backticks or a list item would otherwise
 * be masked to nothing and the markdown around it would pass. A view that cannot pass is held in
 * scripts/docs-captures-held.txt.
 *
 * A view whose subject is a refusal declares the alert it exists to show (`aviso`). That alert is not an error of the
 * page, and it must be there: a view that never reached its refusal fails here, not on a reader's screen. Any other
 * alert still fails.
 */
export async function exigirPantallaTerminada(
  page: Page,
  id: string,
  { aviso }: { aviso?: RegExp } = {},
): Promise<void> {
  const avisos = await page
    .locator('[role="alert"]:visible, [role="status"]:visible')
    .evaluateAll((els) =>
      els.map((el) => ({
        alert: el.getAttribute('role') === 'alert',
        text: (el.textContent ?? '').replace(/\s+/g, ' ').trim(),
      })),
    )
  const esperado = (a: { text: string }) => aviso?.test(a.text) === true
  const alerta =
    avisos.find(
      (a) =>
        !esperado(a) &&
        (a.alert
          ? a.text !== ''
          : /^(?:Not authorized|Something went wrong)| is not in your role|You have no role in this organization/.test(
              a.text,
            )),
    )?.text ?? null
  expect(
    alerta,
    `${id}: the page shows an error (${alerta}); fix its cause or hold the capture`,
  ).toBeNull()
  if (aviso)
    expect(
      avisos.some(esperado),
      `${id}: the alert this view exists to show (${aviso}) is not on the page; the state its id names was not reached`,
    ).toBe(true)
  const sinServir = await page.locator(UNAVAILABLE_SLOTS).count()
  expect(
    sinServir,
    `${id}: the page says the build does not serve this feature; hold the capture`,
  ).toBe(0)
  const sinTerminar = unfinishedText(await visibleText(page))
  expect(
    sinTerminar?.found ?? null,
    `${id}: the page shows ${sinTerminar?.kind} (${sinTerminar?.found}); render it or seed the value`,
  ).toBeNull()
}

// The characters the page prints that no installed font draws. A capture host without a font for the language names
// photographs a missing-glyph box in their place. The browser is asked, not fontconfig: each distinct character is
// drawn on a canvas with the page's own font stack and compared with a code point no font has (U+10FFFD). Where that
// reference itself draws nothing, a box cannot be told from a blank, and nothing is claimed.
export async function unglyphedCharacters(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const texto = [
      document.body.innerText,
      ...Array.from(
        document.querySelectorAll('input,textarea'),
        (el) => (el as HTMLInputElement).value,
      ),
    ].join('\n')
    // Beyond Latin: spaces, controls, zero-width and variation selectors draw nothing and are not a missing font.
    const caracteres = new Set<string>()
    for (const c of texto) {
      const cp = c.codePointAt(0) ?? 0
      if (
        cp > 0x2ff &&
        !(cp >= 0xfe00 && cp <= 0xfe0f) &&
        !/[\p{Z}\p{Cc}\p{Cf}]/u.test(c)
      )
        caracteres.add(c)
    }
    if (caracteres.size === 0) return []
    const lienzo = document.createElement('canvas')
    lienzo.width = lienzo.height = 40
    const ctx = lienzo.getContext('2d', { willReadFrequently: true })
    if (!ctx) return []
    ctx.font = `28px ${getComputedStyle(document.body).fontFamily}`
    ctx.textBaseline = 'top'
    const pinta = (c: string) => {
      ctx.clearRect(0, 0, 40, 40)
      ctx.fillText(c, 4, 4)
      return ctx.getImageData(0, 0, 40, 40).data.join(',')
    }
    const caja = pinta('\u{10FFFD}')
    if (caja === pinta(' ')) return []
    return [...caracteres].filter((c) => pinta(c) === caja)
  })
}

// `display`, not `visibility`: reduced motion gives every element a transition of 0.01 ms, and a transition of
// `visibility` leaves the text on the page for the read that follows it.
const axisDays = (page: Page, display: '' | 'none') =>
  page.evaluate(
    ({ axis, display }) => {
      for (const el of document.querySelectorAll<SVGElement>(`[${axis}]`))
        el.style.display = display
    },
    { axis: AXIS_MARK, display },
  )

// A path of the capture host: a home or workspace directory, or any mount under /mnt or /media. The one mount a
// capture may show is the product's own backup mountpoint, /mnt/olivares-backups/<filesystem UUID>, which the
// backups page documents; a `..` segment leaves it and is refused like any other mount.
const HOST_PATH = /\/(?:workspace|home|Users|root)\/\S*|\/(?:mnt|media)\/\S*/g
const BACKUP_MOUNTPOINT = /^\/mnt\/olivares-backups(?:\/|$)/
const PARENT_SEGMENT = /\/\.\.(?:\/|$)/

function hostPathIn(text: string): string | null {
  for (const [path] of text.matchAll(HOST_PATH)) {
    if (!BACKUP_MOUNTPOINT.test(path) || PARENT_SEGMENT.test(path)) return path
  }
  return null
}

// A disk of the capture hosts is refused by its name wherever the page shows it: under any root, relative, under
// `~`, URL-encoded or with Windows separators. The name is held as its SHA-256, compared with every path segment,
// so this exported file does not spell it.
const HOST_DISK_SHA256 =
  '7c0e353a3f04cc205a129fa57f1affae0697162b4c2d468819edab83bfeb8321'

function namesHostDisk(text: string): boolean {
  const decoded = text.replace(/%2f/gi, '/').replace(/%5c/gi, '\\')
  return decoded
    .split(/[^A-Za-z0-9._-]+/)
    .some(
      (segment) =>
        segment !== '' &&
        createHash('sha256').update(segment.toLowerCase()).digest('hex') ===
          HOST_DISK_SHA256,
    )
}

/**
 * The shutter-time checks, run after settle and immediately before the shot.
 *
 * `count()` is correct here and is not the premature sampling this module
 * removes: these demand ABSENCE at the instant of the photo, and retrying would
 * give the indicator time to disappear.
 */
export async function exigirInstanteLimpio(
  page: Page,
  id: string,
  { version }: { version: string },
): Promise<void> {
  const boundary = await page
    .getByText('This view crashed', { exact: false })
    .count()
  expect(
    boundary,
    `${id}: the view fell into the error boundary AFTER loading — the capture would show the failure`,
  ).toBe(0)
  // A bar that states its value is content (a budget's use, a step count); one without a value is loading.
  const loading = await page
    .locator('[role="progressbar"]:not([aria-valuenow]):visible')
    .count()
  expect(
    loading,
    `${id}: a loading indicator was still visible at the shot; raise \`settle\` for this view`,
  ).toBe(0)
  // A published capture must not carry a path of the machine that took it. Field values are on screen
  // but not in innerText, and a path split across elements reads as one with the whitespace removed.
  const visible = await visibleText(page)
  const collapsed = visible.replace(/\s+/g, '')
  const hostPath = hostPathIn(visible) ?? hostPathIn(collapsed)
  expect(
    hostPath,
    `${id}: the page shows a path of the capture host (${hostPath}); take it with a neutral TMPDIR`,
  ).toBeNull()
  // The disk's name is not echoed: the message reaches CI logs.
  expect(
    namesHostDisk(visible) || namesHostDisk(collapsed),
    `${id}: the page names a disk of the capture host; take it with a neutral TMPDIR`,
  ).toBe(false)
  // The reported version, however it is written: V0.1, v0.1, "Released in 0.1." A "$0.1" or "10.1" is not it.
  const escaped = version.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  const releaseMark = new RegExp(
    `(?<![\\w.$])v?${escaped}(?!\\w|\\.\\d|%)`,
    'i',
  ).exec(visible)
  expect(
    releaseMark?.[0] ?? null,
    `${id}: the page still shows the release number; hide it before the shot`,
  ).toBeNull()
  // Read again without the days of a chart's axis, which stay in the image.
  await axisDays(page, 'none')
  const undated = await visibleText(page)
  await axisDays(page, '')
  const shownDate = DATE.exec(undated) ?? DATE_CAPS.exec(undated)
  expect(
    shownDate?.[0] ?? null,
    `${id}: the page shows a date that dates the image (${shownDate?.[0]}); the capture must stay valid for later releases`,
  ).toBeNull()
  const unglyphed = await unglyphedCharacters(page)
  expect(
    unglyphed.join(' '),
    `${id}: the page prints characters that no installed font draws; the capture would show missing-glyph boxes. Install a font that covers them (Debian: fonts-noto-cjk) or hold the capture`,
  ).toBe('')
  const clockTime = new RegExp(CLOCK).exec(visible)
  expect(
    clockTime?.[0] ?? null,
    `${id}: the page shows the clock time of the capture (${clockTime?.[0]}); hide it before the shot`,
  ).toBeNull()
  const harnessName =
    HARNESS_NAME.exec(visible.toLowerCase()) ?? DEMO_FOLDER.exec(visible)
  expect(
    harnessName?.[0] ?? null,
    `${id}: the page shows a name that only the capture harness knows (${harnessName?.[0]})`,
  ).toBeNull()
  // After the harness names: an account the harness made is named as that, the more precise cause.
  const email = EMAIL_NOT_DEMO.exec(visible)
  expect(
    email?.[0] ?? null,
    `${id}: the page shows an e-mail address outside the Larkspur cast (${email?.[0]}); a published image shows only larkspur.example`,
  ).toBeNull()
  // A page that is nothing but an empty state shows no product. An empty panel beside data is fine.
  const dialog = page.getByRole('dialog')
  const surface = (await dialog.count()) === 1 ? dialog : page.locator('main')
  const emptyStates = await surface
    .locator('[data-slot="empty-state"]:visible')
    .count()
  const articles = surface.locator(
    '[data-slot="boxed-list-row"]:visible article[aria-label]:visible',
  )
  expect(
    emptyStates > 0 &&
      (await filasDeDatos(page)) === 0 &&
      (await articles.count()) === 0,
    `${id}: the page is an empty state with no data row; seed it or hold the capture`,
  ).toBe(false)
  if (VISTAS_DE_SESION.has(id)) await requireCoherentSessions(page, id, visible)
}

// The views that show sessions and their conversation, which the 0.1 console painted wrong.
// The recording replay (session-viewer) and the workspace sheet (video-10) are not here: recorded terminal
// output may hold a code fence, and a file list holds no conversation. `exigirPantallaTerminada` still reads
// every view, so a replay that shows a code fence is judged when it is retaken.
export const VISTAS_DE_SESION = new Set([
  'home',
  'estate',
  'agentops',
  'sessions',
  'video-07-live',
  'video-08-governance',
])
// What the defect showed: a list item or a bold span the reply left unrendered, and a code fence. Other markdown
// (headings, tables, inline code) is not looked for, so "no raw markdown" is not proven beyond these.
// A glob (`src/**/x`) and a masked value (`****`) are not markdown.
const MARKDOWN_CRUDO =
  /(?:^|\n)\s*[-*] \*\*|(?<![*/\w])\*\*(?=[^\s*/])[^*\n]*[^\s*/]\*\*(?![*/\w])|```/
// The rows the defect and the regression showed. The console paints no rate-limit report as a row: only a refusal that
// stopped the turn, as a sentence ("Claude Code reached its weekly limit…", conversation-frames.ts
// `rateLimitStop`). So any raw report, "allowed · <window> [· 42%]", "allowed warning · seven day · 93%",
// "rejected · five hour" or "allowed · overage", is a defect.
const THINKING_TOKENS = /\bthinking tokens\b/i
const LIMITE_CRUDO =
  /\b(?:allowed(?: warning)?|rejected)\s*·\s*(?:five hour|seven day(?: opus| sonnet)?|overage)(?:\s*·\s*\d{1,3}%)?/i
// A row that names no session at all: an observed session the demo never titled.
const SIN_TITULO = /\bUntitled session\b/

function filaInterna(visible: string): string | null {
  const tokens = THINKING_TOKENS.exec(visible)?.[0]
  if (tokens) return tokens
  return LIMITE_CRUDO.exec(visible)?.[0] ?? null
}

async function requireCoherentSessions(
  page: Page,
  id: string,
  visible: string,
): Promise<void> {
  const crudo = MARKDOWN_CRUDO.exec(visible)?.[0].trim() ?? null
  expect(
    crudo,
    `${id}: the page shows raw markdown (${crudo}); the reply must render`,
  ).toBeNull()
  const fila = filaInterna(visible)
  expect(
    fila,
    `${id}: the page shows an internal row (${fila}); bookkeeping belongs in the inspector`,
  ).toBeNull()
  const sinTitulo = SIN_TITULO.exec(visible)?.[0] ?? null
  expect(
    sinTitulo,
    `${id}: the page shows an untitled session; the demo estate names its sessions`,
  ).toBeNull()
  if (id === 'home') await exigirEstateCoherente(page, id, visible)
}

// Now marked every session Working while the page counted them idle. On Overview the
// strip counts the sessions running (the Working section, as on Sessions; absent when none runs), so a
// Running or Recent row can read Working only for one of those, and a strip that counts sessions
// running needs a row on the page. The rows are a recent page of the sessions, so fewer is fine.
async function exigirEstateCoherente(
  page: Page,
  id: string,
  visible: string,
): Promise<void> {
  // The strip's word is lower case; a row's state word, "Working", starts with a capital.
  const running = /(\d[\d,]*) working\b/.exec(visible)
  const vivas = Number((running?.[1] ?? '0').replace(/,/g, ''))
  // A row starts with its state word.
  const filas = await page.getByTestId('home-recent-row').allInnerTexts()
  expect(
    filas.length > 0 || vivas === 0,
    `${id}: the strip counts ${vivas} sessions running but no row is on the page`,
  ).toBe(true)
  const filasTrabajando = filas.filter((f) => /^\s*Working\b/.test(f)).length
  expect(
    filasTrabajando,
    `${id}: ${filasTrabajando} rows read Working beside a strip that counts ${vivas} sessions running`,
  ).toBeLessThanOrEqual(vivas)
}
