// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { createHash } from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import { expect } from '@playwright/test'
import {
  esperarEncabezado,
  exigirMarcadores,
  exigirPantallaTerminada,
  filasDeDatos,
  limpiarBordeInferior,
  ocultarFechas,
  ocultarYExigirInstante,
  ocultarMarcasDeRelease,
  posiciones,
  restaurarBordeInferior,
  restaurarFechas,
} from './capture-target'

// Index English locale keys with and without namespaces to identify untranslated text.
const CLAVES_I18N: string[] = (() => {
  const keys: string[] = []
  const recorre = (o: unknown, pre: string[]) => {
    if (o && typeof o === 'object' && !Array.isArray(o)) {
      for (const [k, v] of Object.entries(o as Record<string, unknown>)) {
        recorre(v, [...pre, k])
      }
    } else {
      keys.push(pre.join('.'))
    }
  }
  const dirs = [
    ...(fs.existsSync('src/features')
      ? fs
          .readdirSync('src/features')
          .map((f) => `src/features/${f}/i18n/en.json`)
      : []),
    ...(fs.existsSync('src/lib/i18n/locales/en')
      ? fs
          .readdirSync('src/lib/i18n/locales/en')
          .map((f) => `src/lib/i18n/locales/en/${f}`)
      : []),
  ]
  for (const f of dirs) {
    if (!fs.existsSync(f) || !f.endsWith('.json')) continue
    try {
      const d = JSON.parse(fs.readFileSync(f, 'utf8'))
      const ns = f.includes('/i18n/')
        ? f.split('/')[2]
        : path.basename(f, '.json')
      recorre(d, [])
      recorre(d, [ns])
    } catch {
      // Warn when a locale cannot be read: the resulting key index is incomplete.
      console.warn(
        `[i18n] could not read ${f}; the untranslated-key probe is incomplete`,
      )
    }
  }
  return keys
})()

// The text a capture shows: rendered, and inside the viewport.
export async function textInCapture(
  page: import('@playwright/test').Page,
  pattern: RegExp,
): Promise<string[]> {
  return page.evaluate(
    ([source, flags]) => {
      const re = new RegExp(source, flags)
      const found: string[] = []
      const walker = document.createTreeWalker(
        document.body,
        NodeFilter.SHOW_TEXT,
      )
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        const text = node.textContent ?? ''
        const el = node.parentElement
        if (!el || !re.test(text)) continue
        const style = getComputedStyle(el)
        if (style.visibility === 'hidden' || style.display === 'none') continue
        const range = document.createRange()
        range.selectNodeContents(node)
        const seen = [...range.getClientRects()].some(
          (r) =>
            r.width > 0 &&
            r.height > 0 &&
            r.bottom > 0 &&
            r.right > 0 &&
            r.top < innerHeight &&
            r.left < innerWidth,
        )
        if (seen) found.push(text.trim())
      }
      return found
    },
    [pattern.source, pattern.flags] as const,
  )
}

// WHAT A PUBLISHED IMAGE MAY NEVER SHOW: the names of earlier demo estates, the model and tool names the estate no
// longer has, the capture's own fixture names and the retired wording of the console. A docs page keeps its image for
// many releases, so each shot that a page, a README or the gallery shows is checked here, wherever the text came from.
const NEVER_PUBLISHED =
  /Northwind|\bAcme\b|Demo Estate|Docs capture|Full control|Control (?:console|plane)|Gemini CLI|claude-(?:opus|sonnet)-[34]\b|claude-3|gpt-4o/i

// The console captures the pages name, as scripts/docs-captures.sh reads them (referenced_captures in
// scripts/lib/capture-refs.sh). A run without that script still checks the README and gallery images.
const REFERENCED_IDS = new Set(
  (process.env.DOCS_REFERENCED_IDS ?? '').split(/\s+/).filter(Boolean),
)
const isPublished = (id: string) =>
  id.startsWith('gallery-') || REFERENCED_IDS.has(id)

// The smallest rectangle that holds these parts of the page and a margin, inside the viewport. A guide's step reads
// better framed on the panel it is about than as a whole window. A part cut by the viewport stops the shot.
export async function cropTo(
  page: import('@playwright/test').Page,
  parts: import('@playwright/test').Locator[],
  margin = 24,
): Promise<{ x: number; y: number; width: number; height: number }> {
  const view = page.viewportSize()
  if (!view) throw new Error('docs-captures: a crop needs a viewport')
  const boxes = []
  for (const part of parts) {
    const box = await part.boundingBox()
    if (!box) throw new Error(`docs-captures: nothing to frame at ${part}`)
    if (box.y < 0 || box.y + box.height > view.height)
      throw new Error(`docs-captures: the window cuts what is framed: ${part}`)
    boxes.push(box)
  }
  const x = Math.floor(Math.max(0, Math.min(...boxes.map((b) => b.x)) - margin))
  const y = Math.floor(Math.max(0, Math.min(...boxes.map((b) => b.y)) - margin))
  const right = Math.min(
    view.width,
    Math.max(...boxes.map((b) => b.x + b.width)) + margin,
  )
  const bottom = Math.min(
    view.height,
    Math.max(...boxes.map((b) => b.y + b.height)) + margin,
  )
  return { x, y, width: Math.ceil(right - x), height: Math.ceil(bottom - y) }
}

// Write each image and its evidence separately to avoid concurrent workers overwriting
// a shared manifest. The runner later combines them.
export async function tomar(
  page: import('@playwright/test').Page,
  {
    id,
    theme,
    ruta,
    objetivo,
    marcadores,
    settle,
    live,
    recorte,
    actor,
    testigo,
    aviso,
  }: {
    id: string
    theme: string
    ruta: string
    // The declared target identifies the captured surface.
    objetivo: import('@playwright/test').Locator
    // Markers identify state that the heading cannot distinguish.
    marcadores?: import('@playwright/test').Locator[]
    settle?: number
    live?: boolean
    recorte?: (
      page: import('@playwright/test').Page,
    ) => Promise<{ x: number; y: number; width: number; height: number }>
    // Non-secret provenance of the principal, when the cell is not the demo superadmin.
    actor?: Record<string, unknown>
    // What the cell's `despues` proved about the data it photographs (the HTTP 200 read).
    testigo?: Record<string, unknown>
    // The alert a view that shows a refusal exists to show; it must be on the page and no other alert may be.
    aviso?: RegExp
  },
) {
  // Wait for the declared route or modal heading; the shell heading can appear before
  // the view mounts.
  const texto = await esperarEncabezado(page, { id, ruta, objetivo })
  if (marcadores) await exigirMarcadores(id, marcadores)

  if (!live) await page.waitForLoadState('networkidle')
  if (settle) await page.waitForTimeout(settle)

  // The image outlives this release: hide the build number and the shell's live counts, then check
  // errors, dates, harness names and empty pages after loading and settling, immediately before the shot.
  const info = await page.request.get(
    new URL('/v1/server-info', page.url()).href,
  )
  expect(info.status(), `${id}: /v1/server-info`).toBe(200)
  const { version } = (await info.json()) as { version?: string }
  if (!version)
    throw new Error(`${id}: /v1/server-info reports no version to hide`)
  await ocultarMarcasDeRelease(page, version)
  // Errors, unavailable features, raw markdown and placeholders are checked on the text as the product wrote it;
  // then the dates, which are the day of the capture, are masked, and the check below refuses any left.
  await exigirPantallaTerminada(page, id, { aviso })
  await ocultarYExigirInstante(page, id, { version })
  if (isPublished(id))
    expect(
      await textInCapture(page, NEVER_PUBLISHED),
      `${id}: a published image shows a retired name`,
    ).toEqual([])

  // Record empty-panel counts and main-text size without assigning a cause to empty
  // content.
  const vacios = await page.locator('[data-slot="empty-state"]:visible').count()
  // Count empty tables separately from table-free forms; data rows come from the shared counter.
  const filas = await filasDeDatos(page)
  const tablasVacias = await page.evaluate(() => {
    const raiz = document.querySelector('main') ?? document.body
    const esDato = (tr: Element) =>
      !tr.querySelector('[data-slot="empty-state"]')
    return Array.from(raiz.querySelectorAll('table')).filter((tabla) => {
      const cabeceras = tabla.querySelectorAll('thead th').length
      const datos = Array.from(tabla.querySelectorAll('tbody tr')).filter(
        esDato,
      ).length
      return cabeceras > 0 && datos === 0
    }).length
  })
  // Match untranslated text against known locale keys rather than treating dotted
  // domain names as keys.
  const clavesCrudas = await page.evaluate((conocidas: string[]) => {
    const raiz = document.querySelector('main') ?? document.body
    const texto = (raiz as HTMLElement).innerText ?? ''
    const set = new Set(conocidas)
    // Require both a dot and a known locale key; ordinary translated words can equal
    // undotted keys.
    return texto.split(/\s+/).filter((t) => t.includes('.') && set.has(t))
  }, CLAVES_I18N)

  const hayMain = (await page.locator('main').count()) > 0
  const textoMain = hayMain
    ? (
        (await page
          .locator('main')
          .first()
          .innerText()
          .catch(() => '')) ?? ''
      ).trim().length
    : 0

  // Blur keyboard focus separately from moving the pointer.
  await page.evaluate(() =>
    (document.activeElement as HTMLElement | null)?.blur(),
  )

  const png = `playwright-report/docs/${id}-${theme}.png`
  // A declared crop preserves the viewport layout; record its rectangle with the image.
  let clip: Awaited<ReturnType<NonNullable<typeof recorte>>> | undefined
  // An answer that arrives between the cut of the lower edge and the shot moves the page under the cut: a row in the
  // middle goes blank and one at the edge stays cut. The shot is taken again until the page is at rest.
  for (let intento = 1; ; intento += 1) {
    const antes = await posiciones(page)
    clip = recorte ? await recorte(page) : undefined
    if (isPublished(id)) await limpiarBordeInferior(page)
    await page.screenshot(clip ? { path: png, clip } : { path: png })
    // A date drawn again while the shutter was open is in the image too.
    const fechas = await ocultarFechas(page, { version })
    if (!fechas && (!isPublished(id) || (await posiciones(page)) === antes))
      break
    expect(
      intento,
      `${id}: the page still moves while it is photographed`,
    ).toBeLessThan(5)
    await restaurarBordeInferior(page)
    // At rest is the same place in two reads half a second apart; the first read only fills `previas`.
    let previas = ''
    await expect
      .poll(
        async () => {
          const ahora = await posiciones(page)
          const quieta = ahora === previas
          previas = ahora
          return quieta
        },
        {
          intervals: [500],
          message: `${id}: the page still moves while it is photographed`,
        },
      )
      .toBe(true)
    await ocultarYExigirInstante(page, id, { version })
  }
  // The page is reused for the other theme: give the framework its own text nodes back.
  await restaurarBordeInferior(page)
  await restaurarFechas(page)
  const sha = createHash('sha256').update(fs.readFileSync(png)).digest('hex')
  fs.writeFileSync(
    path.join('playwright-report', 'docs', `${id}-${theme}.evidence.json`),
    `${JSON.stringify(
      {
        id,
        theme,
        route: ruta,
        h1: texto,
        vacios,
        filas,
        tablas_vacias: tablasVacias,
        hay_main: hayMain,
        texto_main: textoMain,
        claves_crudas: clavesCrudas.length,
        claves_crudas_vistas: clavesCrudas.slice(0, 8),
        // Record the crop rectangle so the saved image can be interpreted.
        recorte_declarado: clip ?? null,
        ...(actor ? { actor } : {}),
        ...(testigo ? { testigo_coleccion: testigo } : {}),
        sha256: sha,
      },
      null,
      2,
    )}\n`,
  )

  // The light and dark images must have different hashes.
  if (theme === 'dark') {
    const claro = path.join(
      'playwright-report',
      'docs',
      `${id}-light.evidence.json`,
    )
    if (fs.existsSync(claro)) {
      const otro = JSON.parse(fs.readFileSync(claro, 'utf8')) as {
        sha256?: string
      }
      expect(
        sha,
        `The dark image for \`${id}\` is byte-identical to its light image: the theme did not change. ` +
          'The published pair contains two copies of the same image. Check the view’s theme ' +
          'control and whether its colors use CSS variables or fixed values.',
      ).not.toBe(otro.sha256)
    }
  }
}
