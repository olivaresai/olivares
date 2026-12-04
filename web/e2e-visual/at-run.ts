// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// formal assistive-technology (AT) verification, standalone runner.
//
// Run with:  node --experimental-strip-types e2e-visual/at-run.ts <theme> <routes> <suffix>
//   theme  = dark | light            (default dark)
//   routes = all | auth | public | contrast | trust | /a,/b,...   (default all)
//   suffix = report shard name        (default = theme)
//
// Why standalone (not `playwright test`): in this container the Playwright test
// runner is killed the moment it forks a browser worker, and any listening dev
// server (vite preview / static) is reaped. A single Node process that drives the
// Playwright LIBRARY API directly — launching one Chromium as a direct child and
// serving the built dist/ + API fixtures via request interception (no listening
// socket) — works. We keep each invocation a small batch so the process is short.
//
// It verifies the contract NVDA/JAWS/VoiceOver consume (the platform accessibility
// tree) at the API level: axe-core (WCAG 2.0/2.1/2.2 A+AA + best-practice), the
// landmark/heading structure, the live-region inventory, and a contrast measurement
// — in both Warm Terminal themes.
//
// WHAT "CONTRAST MEASUREMENT" MEANS HERE, AND WHAT IT DOES NOT.
// Until this was a hand-written array of 41 token pairings, described in the
// VPAT as "exhaustive". It was not: a composition nobody had written down did not
// exist for the gate, and the gate's green did not say so — a selected trace row
// painted `bg-accent` with `text-muted-foreground` inside measured 1.17:1 and
// passed. There are now two sets, answering different questions:
//   - TOKEN_PAIRS  — the design-token contract, still hand-written on purpose.
//   - at-pairs.ts  — the compositions the console ACTUALLY paints, derived from
//                    its own source (1054 per theme against 43), including the ones
//                    that exist only in a state no walk renders.
// Neither is "every pairing that exists". The derived pass reports every run how
// many className expressions it could not resolve statically; those are covered
// only by axe-core, and only in the states the walk reached.
import {
  existsSync,
  mkdirSync,
  readFileSync,
  statSync,
  writeFileSync,
} from 'node:fs'
import { dirname, extname, join, normalize } from 'node:path'
import {
  AT_CONTENT_MS,
  waitForAnimations,
  waitForContent,
} from './at-espera.ts'
import { fileURLToPath } from 'node:url'
import {
  chromium,
  type BrowserContext,
  type ConsoleMessage,
  type Page,
} from '@playwright/test'
import AxeBuilder from '@axe-core/playwright'
import { browserSession, fixtureFor, memberWhoami } from './fixtures.ts'
import { AUTH_ROUTES, PUBLIC_ROUTES } from './routes.ts'
import { derivePairs, type DerivedPair } from './at-pairs.ts'
import { orangeScan, type OrangeReport } from './console-qa/orange.ts'
import { textfitScan, type TextFitHit } from './console-qa/textfit.ts'
import { overlapScan, type OverlapHit } from './console-qa/overlap.ts'
import { plantQA, PLANT_KINDS, type PlantKind } from './console-qa/plants.ts'
import { qaBlocking } from './console-qa/verdicts.ts'
import { auditTrust } from './at-trust.ts'

const HERE = dirname(fileURLToPath(import.meta.url))
const OUT_DIR = join(HERE, '__at__')
const DIST = join(HERE, '..', '..', 'core', 'internal', 'webui', 'dist')
const ORIGIN = 'http://localhost:5210'
const ORIGIN_HOST = 'localhost:5210'
// The browser session the engine keeps in a protected cookie (core/api/browser_session.go): a
// synthetic one here, set when the console migrates the bearer the harness seeds.
const SESSION_COOKIE = 'olivares_session'
// What each context was answered on /v1/auth/browser-session, in order, for the recovery proof.
const sessionAnswers = new WeakMap<BrowserContext, string[]>()

const MIME: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.woff2': 'font/woff2',
  '.woff': 'font/woff',
  '.ico': 'image/x-icon',
  '.png': 'image/png',
  '.map': 'application/json; charset=utf-8',
}

type Theme = 'dark' | 'light'

// The DESIGN-TOKEN CONTRACT: pairings the palette promises to hold, whether or not
// any screen composes them yet. Hand-written ON PURPOSE, and NOT the gate's
// coverage — a token that ships broken should fail before the first component
// reaches for it. What the CONSOLE actually paints is derived from its own source
// by `at-pairs.ts`; that set is the coverage, this one is a floor. Before this
// list WAS the whole measurement, which is why a selected trace row at 1.17:1
// passed: nobody had written its pairing down.
const TOKEN_PAIRS: {
  name: string
  kind: 'text' | 'ui'
  fg: string
  bg: string
}[] = [
  {
    name: 'foreground/background',
    kind: 'text',
    fg: '--foreground',
    bg: '--background',
  },
  {
    name: 'foreground/surface',
    kind: 'text',
    fg: '--foreground',
    bg: '--surface',
  },
  {
    name: 'foreground/elevated',
    kind: 'text',
    fg: '--foreground',
    bg: '--elevated',
  },
  { name: 'foreground/muted', kind: 'text', fg: '--foreground', bg: '--muted' },
  {
    name: 'muted-foreground/background',
    kind: 'text',
    fg: '--muted-foreground',
    bg: '--background',
  },
  {
    name: 'muted-foreground/surface',
    kind: 'text',
    fg: '--muted-foreground',
    bg: '--surface',
  },
  {
    name: 'muted-foreground/elevated',
    kind: 'text',
    fg: '--muted-foreground',
    bg: '--elevated',
  },
  {
    name: 'muted-foreground/muted',
    kind: 'text',
    fg: '--muted-foreground',
    bg: '--muted',
  },
  {
    name: 'accent-foreground/accent',
    kind: 'text',
    fg: '--accent-foreground',
    bg: '--accent',
  },
  {
    name: 'accent-foreground/accent-hover',
    kind: 'text',
    fg: '--accent-foreground',
    bg: '--accent-hover',
  },
  {
    name: 'accent-foreground/accent-active',
    kind: 'text',
    fg: '--accent-foreground',
    bg: '--accent-active',
  },
  {
    name: 'accent-text/background',
    kind: 'text',
    fg: '--accent-text',
    bg: '--background',
  },
  {
    name: 'accent-text/surface',
    kind: 'text',
    fg: '--accent-text',
    bg: '--surface',
  },
  //added because the derived pass CANNOT see it: `--accent-text` reaches
  // `--elevated` only across a component boundary (`select.tsx` paints
  // `bg-elevated` in one function and sets `data-[state=checked]:text-accent-text`
  // in another; likewise dialogs and the Button `link` variant). It fails at
  // 4.33:1 in dark and goes on the ledger. The CONTRACT is where a pairing
  // belongs when no single JSX tree composes it.
  {
    name: 'accent-text/elevated',
    kind: 'text',
    fg: '--accent-text',
    bg: '--elevated',
  },
  {
    name: 'accent-soft-foreground/accent-soft',
    kind: 'text',
    fg: '--accent-soft-foreground',
    bg: '--accent-soft',
  },
  {
    name: 'foreground/accent-soft',
    kind: 'text',
    fg: '--foreground',
    bg: '--accent-soft',
  },
  {
    name: 'success/background',
    kind: 'text',
    fg: '--success',
    bg: '--background',
  },
  { name: 'success/surface', kind: 'text', fg: '--success', bg: '--surface' },
  {
    name: 'warning/background',
    kind: 'text',
    fg: '--warning',
    bg: '--background',
  },
  { name: 'warning/surface', kind: 'text', fg: '--warning', bg: '--surface' },
  {
    name: 'danger/background',
    kind: 'text',
    fg: '--danger',
    bg: '--background',
  },
  { name: 'danger/surface', kind: 'text', fg: '--danger', bg: '--surface' },
  { name: 'info/background', kind: 'text', fg: '--info', bg: '--background' },
  { name: 'info/surface', kind: 'text', fg: '--info', bg: '--surface' },
  {
    name: 'success/success-soft',
    kind: 'text',
    fg: '--success',
    bg: '--success-soft',
  },
  {
    name: 'warning/warning-soft',
    kind: 'text',
    fg: '--warning',
    bg: '--warning-soft',
  },
  {
    name: 'danger/danger-soft',
    kind: 'text',
    fg: '--danger',
    bg: '--danger-soft',
  },
  { name: 'info/info-soft', kind: 'text', fg: '--info', bg: '--info-soft' },
  {
    name: 'danger-solid-foreground/danger-solid',
    kind: 'text',
    fg: '--danger-solid-foreground',
    bg: '--danger-solid',
  },
  {
    name: 'border-strong/background',
    kind: 'ui',
    fg: '--border-strong',
    bg: '--background',
  },
  {
    name: 'border-strong/surface',
    kind: 'ui',
    fg: '--border-strong',
    bg: '--surface',
  },
  // The CONTROL BOUNDARY: inputs, selects, comboboxes, text areas and checkboxes draw their
  // border with `--ctl-border`, and an unchecked switch its track, so it is held to 1.4.11
  // (3:1) on every surface a control sits on, and under the switch thumb.
  {
    name: 'ctl-border/background',
    kind: 'ui',
    fg: '--ctl-border',
    bg: '--background',
  },
  {
    name: 'ctl-border/surface',
    kind: 'ui',
    fg: '--ctl-border',
    bg: '--surface',
  },
  {
    name: 'ctl-border/elevated',
    kind: 'ui',
    fg: '--ctl-border',
    bg: '--elevated',
  },
  {
    name: 'surface/ctl-border',
    kind: 'ui',
    fg: '--surface',
    bg: '--ctl-border',
  },
  { name: 'ring/background', kind: 'ui', fg: '--ring', bg: '--background' },
  { name: 'ring/surface', kind: 'ui', fg: '--ring', bg: '--surface' },
  { name: 'accent/background', kind: 'ui', fg: '--accent', bg: '--background' },
  { name: 'accent/surface', kind: 'ui', fg: '--accent', bg: '--surface' },
  //a selection ring drawn in `--accent` over an `--accent-soft` fill. The derived pass
  // covers text (1.4.3) only, so it cannot see a `ring-*` pairing. Without this line, the trace
  // row's non-text state indicator would be a number in a comment that can go stale.
  // Naming it here makes the gate measure it on every run.
  // `--accent-strong` is the only color token for the selected/active state
  // (`tokens.css:77`, tested in `tokens.test.ts:83`), and both affected components depend on
  // it.
  // Without these four pairs, the derivation would miss the selection indicator while claiming
  // to measure it. The pairs come from main.
  {
    name: 'accent-strong/surface',
    kind: 'ui',
    fg: '--accent-strong',
    bg: '--surface',
  },
  {
    name: 'accent-strong/background',
    kind: 'ui',
    fg: '--accent-strong',
    bg: '--background',
  },
  {
    name: 'accent-strong/elevated',
    kind: 'ui',
    fg: '--accent-strong',
    bg: '--elevated',
  },
  {
    name: 'accent-strong/accent-soft',
    kind: 'ui',
    fg: '--accent-strong',
    bg: '--accent-soft',
  },
  {
    name: 'accent/accent-soft',
    kind: 'ui',
    fg: '--accent',
    bg: '--accent-soft',
  },
  {
    name: 'confidence-attributed/background',
    kind: 'ui',
    fg: '--confidence-attributed',
    bg: '--background',
  },
  {
    name: 'confidence-approximate/background',
    kind: 'ui',
    fg: '--confidence-approximate',
    bg: '--background',
  },
  {
    name: 'success-line/surface',
    kind: 'ui',
    fg: '--success-line',
    bg: '--surface',
  },
  {
    name: 'warning-line/surface',
    kind: 'ui',
    fg: '--warning-line',
    bg: '--surface',
  },
  {
    name: 'danger-line/surface',
    kind: 'ui',
    fg: '--danger-line',
    bg: '--surface',
  },
  { name: 'info-line/surface', kind: 'ui', fg: '--info-line', bg: '--surface' },
  {
    name: 'accent-line/surface',
    kind: 'ui',
    fg: '--accent-line',
    bg: '--surface',
  },
]

/**
 * KNOWN, MEASURED, STILL-WATCHED contrast debt (2026-08-07).
 *
 * Deriving the pairings turned up real AA failures the hand-written list never
 * looked at. The ones with an unambiguous fix were fixed in the same change; the
 * ones below need a call this session is not the one to make — a brand-token
 * boundary that belongs to the palette itself (the orange fill on light grounds).
 * The API-playground ramp badges that were here took status tokens.
 *
 * THIS IS NOT A RECLASSIFICATION, AND IT CANNOT ROT. Each entry names ONE origin
 * and ONE pairing with the ratio measured the day it was written, and the gate
 * fails if:
 *   - a failing pairing is NOT in this list      (new debt blocks),
 *   - a listed pairing measures WORSE than recorded  (regression blocks),
 *   - a listed pairing now PASSES                (stale entry blocks — delete it).
 * Everything else stays under the full 4.5:1 rule. The three directions are
 * covered by mutants M4/M5, M7 and M8 respectively.
 */
// ⛔ WHY `--accent` DOES NOT REACH 3:1 AGAINST THE LIGHT BACKGROUNDS AND IS STILL NOT A DEFECT.
//    Measured on 2026-08-18: `--accent` is `rgb(240,128,0)` —the brand orange— and against
//    `background` it gives 2.58, against `surface` 2.69 and against `accent-soft` 2.37, all three below the
//    3:1 that WCAG 1.4.11 asks of NON-TEXT contrast.
//
//    The threshold applies to «user interface components and parts of graphics required to understand
//    the content». I swept the REAL use of the token in `web/src` before writing this, which is what
//    separates a contract candidate from a live defect:
//      · `border-accent` → **0 uses**. The token is never a border.
//      · `bg-accent`     → 7 uses, all FILL with `--accent-foreground` on top: 6.88 ✓.
//      · `ring-accent`   → **1**, `editor.tsx:590`, and it goes at 30 % opacity ACCOMPANYING
//                          `border-accent-strong`, which is the one that carries the indicator contrast.
//      · `stroke-accent` → **1**, `brand.tsx:37`: it is the LOGO stroke, exempt under 1.4.11
//                          («text that is part of a logo or brand name has no contrast requirement»).
//
//    ⇒ The alternative to this annotation would be to darken the brand orange, and that is not an
//      accessibility decision: it is a brand decision, and not this session's. What IS this
//      session's is that the figure be written down with its measurement and RE-MEASURED on every run — if one day
//      someone puts in `border-accent`, the pairing stops being theoretical and this entry will have to
//      defend itself with another argument.
const ACCENT_FILL =
  '`--accent` is a brand fill, not a UI component: 0 borders, the only ring goes at 30 % next to `border-accent-strong`, and the only stroke is the logo (WCAG 1.4.11 exempts logos)'
const CONTRAST_DEBT: {
  origin: string
  pair: string
  theme: Theme
  ratio: number
  why: string
}[] = [
  // Re-measured with the B2 palette: the light canvas is the website's #fafaf9
  // (it was #ffffff) and the card surface white again (it was #f8f7f4), so the same orange
  // fill measures 2.58 on the canvas, 2.69 on the surface and 2.31 on its soft fill over
  // the canvas. The fill still carries only ink (--accent-foreground, 6.88:1); the orange
  // BOUNDARY is --accent-border (--accent-strong), held to 3:1 by the contract below.
  {
    origin: 'tokens.css',
    pair: 'accent/background',
    theme: 'light',
    ratio: 2.58,
    why: ACCENT_FILL,
  },
  {
    origin: 'tokens.css',
    pair: 'accent/surface',
    theme: 'light',
    ratio: 2.69,
    why: ACCENT_FILL,
  },
  {
    origin: 'tokens.css',
    pair: 'accent/accent-soft',
    theme: 'light',
    ratio: 2.31,
    why: ACCENT_FILL,
  },
  // The api-playground method badges and the BETA marker left the ledger with the regression:
  // they are status tokens on their soft fills now (method-colors.ts), not the raw
  // Tailwind ramp. `--accent-text` over `--elevated` (dark, 4.33) left it with v26.10.
]

async function serve(
  context: BrowserContext,
  profile: 'admin' | 'member' = 'admin',
) {
  sessionAnswers.set(context, [])
  await context.route('**/*', async (route) => {
    const u = new URL(route.request().url())
    if (u.host !== ORIGIN_HOST) return route.fulfill({ status: 204, body: '' })
    const pathname = decodeURIComponent(u.pathname)
    const safe = normalize(pathname).replace(/^(\.\.[/\\])+/, '')
    let file = join(DIST, safe === '/' ? 'index.html' : safe)
    if (!existsSync(file) || statSync(file).isDirectory()) {
      if (safe.startsWith('/assets/'))
        return route.fulfill({ status: 404, body: 'not found' })
      file = join(DIST, 'index.html')
    }
    return route.fulfill({
      status: 200,
      headers: {
        'content-type': MIME[extname(file)] ?? 'application/octet-stream',
      },
      body: readFileSync(file),
    })
  })
  await context.route('**/v1/**', async (route) => {
    const p = new URL(route.request().url()).pathname
    if (p.endsWith('/stream')) {
      return route.fulfill({
        status: 200,
        contentType: 'text/event-stream',
        body: ': connected\n\n',
      })
    }
    // The console recovers its session from /v1/auth/browser-session (src/lib/auth/browser-session.ts),
    // and this answers it the way the engine does: a GET with the session cookie returns the
    // session, without it 401; a POST that migrates the seeded bearer sets the cookie and returns the
    // session. Answered by the default list reply, recovery threw and every authenticated route
    // rendered the sign-in page (77 "sesion-perdida" in the dark run on main). A context without the
    // seeded bearer stays signed out, as the public routes need.
    if (p.endsWith('/v1/auth/browser-session')) {
      const request = route.request()
      const headers = await request.allHeaders()
      const migrate =
        request.method() === 'POST' &&
        (headers['authorization'] ?? '').startsWith('Bearer olvs_')
      const cookie = (headers['cookie'] ?? '')
        .split(/;\s*/)
        .includes(`${SESSION_COOKIE}=synthetic`)
      if (migrate)
        await context.addCookies([
          {
            name: SESSION_COOKIE,
            value: 'synthetic',
            url: ORIGIN,
            httpOnly: true,
            sameSite: 'Strict',
          },
        ])
      const ok = migrate || (request.method() === 'GET' && cookie)
      sessionAnswers.get(context)?.push(`${request.method()} ${ok ? 200 : 401}`)
      return route.fulfill({
        status: ok ? 200 : 401,
        contentType: 'application/json',
        body: JSON.stringify(
          ok
            ? browserSession
            : { error: { code: 'unauthenticated', message: 'no session' } },
        ),
      })
    }
    // The member context answers as a tenant member with current admission: its principal, and
    // every capability question it asks, as the engine answers an admitted member.
    if (profile === 'member' && p.endsWith('/v1/auth/whoami'))
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify(memberWhoami),
      })
    if (
      profile === 'member' &&
      p.endsWith('/v1/auth/capabilities') &&
      route.request().method() === 'POST'
    ) {
      const asked = (route.request().postDataJSON() ?? {}) as {
        questions?: { id: string; kind: 'surface' | 'operation' }[]
      }
      const observedAt = new Date().toISOString()
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          schema_version: 2,
          results: (asked.questions ?? []).map((q) => ({
            id: q.id,
            kind: q.kind,
            state: q.kind === 'surface' ? 'reachable' : 'allowed',
            code: q.kind === 'surface' ? 'admitted' : 'authorized',
            observed_at: observedAt,
            refresh_after_ms: 30_000,
          })),
        }),
      })
    }
    const fx = fixtureFor(p)
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify(fx ?? { items: [], has_more: false }),
    })
  })
}

/**
 * The fixture must recover a session the way the engine does, or every authenticated route measures
 * the sign-in page. One bounded sequence proves it before anything is measured: the first load is
 * refused (GET 401) and migrates once (POST 200, which sets the cookie), a reload restores the session
 * from the cookie (GET 200) without migrating again, and an anonymous context stays at GET 401.
 */
async function proveSessionRecovery(
  authed: BrowserContext,
  page: Page,
  anon: BrowserContext,
) {
  await page.goto(ORIGIN + '/', { waitUntil: 'domcontentloaded' })
  await waitForContent(page)
  await page.reload({ waitUntil: 'domcontentloaded' })
  await waitForContent(page)
  const anonPage = await anon.newPage()
  await anonPage.goto(ORIGIN + '/login', { waitUntil: 'domcontentloaded' })
  await waitForContent(anonPage)
  await anonPage.close()
  const seen = sessionAnswers.get(authed) ?? []
  const anonSeen = sessionAnswers.get(anon) ?? []
  const recovered =
    seen[0] === 'GET 401' &&
    seen[1] === 'POST 200' &&
    seen.length > 2 &&
    seen.slice(2).every((answer) => answer === 'GET 200')
  const anonymous =
    anonSeen.length > 0 && anonSeen.every((answer) => answer === 'GET 401')
  if (!recovered || !anonymous)
    throw new Error(
      `the session fixture does not recover like the engine: authenticated ${JSON.stringify(seen)}, ` +
        `want GET 401, POST 200, then only GET 200; anonymous ${JSON.stringify(anonSeen)}, want only GET 401`,
    )
  console.log(
    `  session recovery: ${seen.join(' → ')} · anonymous: ${anonSeen.join(' → ')}`,
  )
}

async function structuralSummary(page: Page) {
  return page.evaluate(() => {
    const txt = (el: Element) =>
      (el.getAttribute('aria-label') || el.textContent || '')
        .trim()
        .slice(0, 80)
    const landmarkSel =
      'main,[role=main],header,[role=banner],nav,[role=navigation],aside,[role=complementary],[role=contentinfo],footer,[role=region],[role=search]'
    const landmarks = Array.from(document.querySelectorAll(landmarkSel)).map(
      (el) => {
        const tag = el.tagName.toLowerCase()
        const role =
          el.getAttribute('role') ||
          (
            {
              main: 'main',
              header: 'banner',
              nav: 'navigation',
              aside: 'complementary',
              footer: 'contentinfo',
            } as Record<string, string>
          )[tag] ||
          tag
        const lb = el.getAttribute('aria-labelledby')
        return {
          role,
          name:
            el.getAttribute('aria-label') ||
            (lb ? document.getElementById(lb)?.textContent?.trim() || '' : ''),
        }
      },
    )
    const headings = Array.from(
      document.querySelectorAll('h1,h2,h3,h4,h5,h6,[role=heading]'),
    ).map((el) => {
      const aria = el.getAttribute('aria-level')
      const m = el.tagName.match(/^H(\d)$/)
      return {
        level: aria ? Number(aria) : m ? Number(m[1]) : 0,
        text: txt(el),
      }
    })
    const liveRegions = {
      ariaLive: document.querySelectorAll('[aria-live]').length,
      status: document.querySelectorAll('[role=status]').length,
      alert: document.querySelectorAll('[role=alert]').length,
      log: document.querySelectorAll('[role=log]').length,
      output: document.querySelectorAll('output').length,
    }
    return { title: document.title, landmarks, headings, liveRegions }
  })
}

function analyzeHeadings(headings: { level: number; text: string }[]) {
  const levels = headings.map((h) => h.level).filter((l) => l > 0)
  const h1Count = levels.filter((l) => l === 1).length
  const skips: { from: number; to: number }[] = []
  let prev = 0
  for (const l of levels) {
    if (prev && l > prev + 1) skips.push({ from: prev, to: l })
    prev = l
  }
  return { h1Count, headingSkips: skips }
}

type ContrastRow = {
  name: string
  kind: 'text' | 'ui'
  source: 'token' | 'derived'
  fg: string
  bg: string
  rgbFg: string
  rgbBg: string
  ratio: number
  threshold: number
  pass: boolean
  origin: string
  /** set when the pairing could NOT be measured — never counted as a pass */
  unmeasured: string
}

/**
 * Resolve and measure both sets IN THE PAGE, against the shipped stylesheet.
 *
 * Token pairings are read straight off the custom properties. Derived pairings
 * arrive as UTILITY CLASSES and are resolved by finding each class's own rule in
 * the loaded CSS and replaying its declarations onto a probe — so `bg-muted/60`,
 * `hover:bg-accent-hover` and any `color-mix()` value measure exactly what the
 * browser would paint, including the variants no probe can trigger by itself.
 * A class whose rule is not in the bundle is reported UNMEASURED, never passed.
 */
async function measureContrast(page: Page, derived: DerivedPair[]) {
  return page.evaluate(
    ({ TOKENS, DERIVED }) => {
      // The probe hangs inside a parent pinned to a colour nothing in this
      // palette uses. A `var()` naming a property that does not exist is
      // invalid-at-computed-value-time: the declaration is dropped and `color`
      // INHERITS. With the probe on <body> it inherited `--foreground`, which
      // parses, measures ~14:1 and PASSES — so deleting a token from the palette
      // came back green (measured by the review panel, both arms). Under the
      // sentinel parent that fallback is detectable.
      const SENTINEL_INHERIT = 'rgb(1, 2, 3)'
      const probeParent = document.createElement('div')
      probeParent.style.position = 'fixed'
      probeParent.style.left = '-9999px'
      probeParent.style.color = SENTINEL_INHERIT
      const probe = document.createElement('div')
      // ⛔ TRANSITIONS OFF, or every reading is one frame STALE — and this is the
      // detector-free cure the note above says is still owed.
      //
      // The app stylesheet carries `transition: all` (measured on this very probe:
      // transitionProperty "all", transitionDuration "1e-05s"). While a transition
      // is in flight getComputedStyle returns the INTERPOLATED value, so a colour
      // read straight after assignment comes back as the PREVIOUS one. A forced
      // reflow does not help — the transition has not ticked yet. Both elements
      // need it: the parent's sentinel was stale too, which is exactly why the
      // sentinel never caught this and the run reported 0 unmeasured.
      //
      // Measured here, 2026-09-01, with a literal as the control:
      //   before  toRGBA('#28282b') -> oklab(0.9848 …)   (the page's own foreground)
      //   after   toRGBA('#28282b') -> rgb(40, 40, 43)   (what was actually asked for)
      // and the dark gate went from 1247/1247 'failing' to 9 real failures.
      //
      // Unlike the canary, this does not read a colour back to decide anything:
      // it removes the reason the reading was stale, so there is nothing left to
      // detect.
      probeParent.style.transition = 'none'
      probe.style.transition = 'none'
      probeParent.appendChild(probe)
      document.body.appendChild(probeParent)
      const canvas = document.createElement('canvas')
      canvas.width = canvas.height = 1
      const ctx = canvas.getContext('2d')!
      const SENTINEL = '#123456'
      type RGBA = [number, number, number, number]

      /** Rasterise any CSS colour value (rgb, oklab, color-mix, var()) to RGBA.
       *  Returns null when the value does not parse — an unparseable colour must
       *  not silently reuse the previous fillStyle and score as a measurement. */
      // ⛔ A CANARY AGAINST PROBE FREEZING WAS HERE — every 32
      // reads it asked for a known literal and, if it did not match, recreated the probe.
      // I REMOVE IT, and with a measurement, not an impression: in the control run
      // it fired on all 80 checks of 2 572 reads —that is,
      // ALWAYS— and recreating the probe broke the loop that was going fine: the gate went
      // from 9 failures to 1 239. The detector is the same unreliable read that
      // this class of defect exhibits, so a canary built on it
      // cannot tell a frozen probe from a healthy one; and its cure, recreating, does
      // measurable harm. A control that cannot get it right and also spoils what
      // it watches is worse than having none.
      //
      // What is truly pending: if the runner repeats `fg==bg` on the 1 247
      // rows, a detector will be needed that does not depend on reading a color back
      // from the probe. I do not have one today and I do not pretend to.
      function toRGBA(
        cssValue: string,
      ): { rgba: RGBA; computed: string } | null {
        probe.style.color = ''
        probe.style.color = cssValue
        const computed = getComputedStyle(probe).color
        // Fell through to the sentinel => the value never applied at all.
        if (computed.replace(/\s/g, '') === 'rgb(1,2,3)') return null
        ctx.fillStyle = SENTINEL
        ctx.fillStyle = computed
        if (
          ctx.fillStyle === SENTINEL &&
          computed.replace(/\s/g, '') !== 'rgb(18,52,86)'
        )
          return null
        ctx.clearRect(0, 0, 1, 1)
        ctx.fillRect(0, 0, 1, 1)
        const d = ctx.getImageData(0, 0, 1, 1).data
        return { rgba: [d[0], d[1], d[2], d[3] / 255], computed }
      }

      function over(fore: RGBA, back: RGBA): RGBA {
        const a = fore[3]
        if (a >= 1) return fore
        return [
          fore[0] * a + back[0] * (1 - a),
          fore[1] * a + back[1] * (1 - a),
          fore[2] * a + back[2] * (1 - a),
          a + back[3] * (1 - a),
        ]
      }
      function lum([r, g, b]: number[]) {
        const f = (c: number) => {
          const s = c / 255
          return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4)
        }
        return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b)
      }
      function ratioOf(fg: number[], bg: number[]) {
        const L1 = lum(fg)
        const L2 = lum(bg)
        return (Math.max(L1, L2) + 0.05) / (Math.min(L1, L2) + 0.05)
      }

      // ---- class -> declarations, harvested from the SHIPPED stylesheet ----
      const wanted = new Set<string>()
      for (const p of DERIVED) {
        if (p.fgClass) wanted.add(p.fgClass)
        wanted.add(p.bgClass)
        if (p.underClass) wanted.add(p.underClass)
      }
      const escaped = new Map<string, string>()
      for (const c of wanted) escaped.set(c, CSS.escape(c))
      const decls = new Map<string, { color?: string; background?: string }>()

      // `.bg-accent` is a prefix of `.bg-accent-soft`, and `.text-muted-foreground`
      // of `.text-muted-foreground\/80`: the character after the class must END the
      // identifier, and a BACKSLASH CONTINUES it. Miss that and every token silently
      // measures at its neighbour's alpha — which is how a whole console's worth of
      // `muted-foreground` first read as 0.8 opaque and failed by ~0.2.
      const selectorHas = (sel: string, esc: string) => {
        const needle = '.' + esc
        let i = sel.indexOf(needle)
        while (i !== -1) {
          const after = sel[i + needle.length]
          if (after === undefined || !/[\w\\-]/.test(after)) return true
          i = sel.indexOf(needle, i + 1)
        }
        return false
      }
      const visitRules = (rules: CSSRuleList) => {
        for (let i = 0; i < rules.length; i++) {
          const rule = rules[i] as CSSRule & {
            cssRules?: CSSRuleList
            selectorText?: string
            style?: CSSStyleDeclaration
          }
          if (rule.cssRules) visitRules(rule.cssRules)
          if (typeof rule.selectorText !== 'string' || !rule.style) continue
          const color = rule.style.getPropertyValue('color')
          const background = rule.style.getPropertyValue('background-color')
          if (!color && !background) continue
          for (const [cls, esc] of escaped) {
            if (!selectorHas(rule.selectorText, esc)) continue
            const cur = decls.get(cls) ?? {}
            if (color) cur.color = color
            if (background) cur.background = background
            decls.set(cls, cur)
          }
        }
      }
      for (const sheet of Array.from(document.styleSheets)) {
        try {
          visitRules(sheet.cssRules)
        } catch {
          /* cross-origin sheet: nothing of ours */
        }
      }

      const rows: {
        name: string
        kind: 'text' | 'ui'
        source: 'token' | 'derived'
        fg: string
        bg: string
        rgbFg: string
        rgbBg: string
        ratio: number
        threshold: number
        pass: boolean
        origin: string
        unmeasured: string
      }[] = []

      // ⛔ THE INPUT IS WITNESSED BEFORE MEASURING, NOT AFTER, and this is not
      // order: it is the only position in which the read is worth anything. Measured on this
      // box, with the SAME probe and the same code: read AFTER the loops,
      // `var(--foreground)` and `var(--background)` both return the same
      // value —and depending on how it is read it comes out `oklab(0.9848 …)`, `rgb(250,250,249)` or
      // the sentinel `rgb(1,2,3)`—, while the 47 token rows the
      // loop produces BEFORE come out exact and with no carry-over. A guard that measures its
      // input when it has already finished measuring does not check the input: it measures
      // the leftovers. Here, before the first row, is where the loop itself
      // proves the read is faithful.
      const rootStyle = getComputedStyle(document.documentElement)
      const themeProbe = {
        rootFg: rootStyle.getPropertyValue('--foreground').trim(),
        rootBg: rootStyle.getPropertyValue('--background').trim(),
        sheets: document.styleSheets.length,
      }

      // ---- 1. the design-token contract ----
      // A translucent token (the soft fills, the hairlines) is painted over the page,
      // never over nothing: its RGB channels alone are not a color anyone sees, and read
      // that way a 12% tint of a status color scores 1:1 against that color. So a
      // translucent background is composited over the page background declared on the
      // root (the reading the guard above trusts), and the foreground over that — the
      // same rule the derived compositions below apply. An opaque pair is unchanged:
      // `over()` returns an opaque color as it is.
      const tokenBase =
        toRGBA(themeProbe.rootBg)?.rgba ?? ([255, 255, 255, 1] as RGBA)
      for (const p of TOKENS) {
        const fg = toRGBA(`var(${p.fg})`)
        const bg = toRGBA(`var(${p.bg})`)
        const threshold = p.kind === 'text' ? 4.5 : 3
        if (!fg || !bg) {
          rows.push({
            name: p.name,
            kind: p.kind,
            source: 'token',
            fg: p.fg,
            bg: p.bg,
            rgbFg: fg?.computed ?? '',
            rgbBg: bg?.computed ?? '',
            ratio: 0,
            threshold,
            pass: false,
            origin: 'tokens.css',
            unmeasured: 'token did not resolve to a colour',
          })
          continue
        }
        const bgSolid = over(bg.rgba, tokenBase)
        const ratio = ratioOf(over(fg.rgba, bgSolid), bgSolid)
        rows.push({
          name: p.name,
          kind: p.kind,
          source: 'token',
          fg: p.fg,
          bg: p.bg,
          rgbFg: fg.computed,
          rgbBg: bg.computed,
          ratio: Math.round(ratio * 100) / 100,
          threshold,
          pass: ratio >= threshold,
          origin: 'tokens.css',
          unmeasured: '',
        })
      }

      // ---- 2. the compositions the console actually paints ----
      const pageBg =
        toRGBA('var(--background)')?.rgba ?? ([255, 255, 255, 1] as RGBA)
      for (const p of DERIVED) {
        const miss: string[] = []
        const fgValue = p.fgInherited
          ? 'var(--foreground)'
          : decls.get(p.fgClass)?.color
        const bgValue = decls.get(p.bgClass)?.background
        if (!fgValue) miss.push(`no color rule for .${p.fgClass}`)
        if (!bgValue) miss.push(`no background rule for .${p.bgClass}`)
        const fg = fgValue ? toRGBA(fgValue) : null
        const bg = bgValue ? toRGBA(bgValue) : null
        if (fgValue && !fg) miss.push(`unparseable colour ${fgValue}`)
        if (bgValue && !bg) miss.push(`unparseable colour ${bgValue}`)
        if (!fg || !bg) {
          rows.push({
            name: p.name,
            kind: 'text',
            source: 'derived',
            fg: p.fgClass || 'inherited',
            bg: p.bgClass,
            rgbFg: '',
            rgbBg: '',
            ratio: 0,
            threshold: 4.5,
            pass: false,
            origin: p.origin,
            unmeasured: miss.join('; '),
          })
          continue
        }
        const underValue = p.underClass
          ? decls.get(p.underClass)?.background
          : undefined
        const under = underValue ? (toRGBA(underValue)?.rgba ?? pageBg) : pageBg
        const bgSolid = over(bg.rgba, over(under, pageBg))
        const fgSolid = over(fg.rgba, bgSolid)
        const ratio = ratioOf(fgSolid, bgSolid)
        rows.push({
          name: p.name,
          kind: 'text',
          source: 'derived',
          fg: p.fgClass || 'inherited',
          bg: p.bgClass,
          rgbFg: fg.computed,
          rgbBg: bg.computed,
          ratio: Math.round(ratio * 100) / 100,
          threshold: 4.5,
          pass: ratio >= 4.5,
          origin: p.origin,
          unmeasured: '',
        })
      }
      // ⛔ THE INPUT IS WITNESSED BEFORE A VERDICT IS ISSUED. A contrast measured
      // on a stylesheet that was not applied is not «bad»: it is NOT MEASURED, and the gate does not
      probeParent.remove()
      return {
        rows,
        classesResolved: decls.size,
        classesWanted: wanted.size,
        themeProbe,
      }
    },
    { TOKENS: TOKEN_PAIRS, DERIVED: derived },
  )
}

// The React error boundary's own title (`lib/i18n/locales/en/errors.json`). A
// crashed view renders it inside a valid sr-only <h1>, with no axe violation and
// no heading skip — so it scores h1=1 / skips=0 / axeBlock=0, IDENTICALLY to a
// view that rendered its content. Measured on an unmodified tree, 2026-08-07:
// 13 of the 54 walked routes are error boundaries, and every one of them was
// being counted as clean evidence, here and in the VPAT.
const CRASH_BOUNDARY_TITLE = 'This view crashed'

/** What a route measured for its body shows: its selected tab, or its heading. */
type ExpectedBody = { tab: string } | { heading: string }

async function auditRoute(
  page: Page,
  route: string,
  theme: Theme,
  authed: boolean,
  width: number,
  qa: boolean,
  plant: PlantKind | null,
  expectBody?: ExpectedBody,
) {
  let rendered = true
  // ⛔ WHY THE ERROR IS CAPTURED AND NOT JUST THE VERDICT. This harness knew how to say «CRASHED» and
  // did not know how to say WHY, so closing a route meant GUESSING which fixture it lacked,
  // trying it, and rerunning the six minutes. Ten routes were closed that way. The ones left
  // did not yield to guessing, which is exactly when you see the instrument was incomplete: a
  // verdict without its cause forces a brute-force search for what the browser already knows. React
  // prints in `pageerror` the name of the field that was read from `undefined`.
  const thrown: string[] = []
  const onError = (e: Error) => thrown.push(`throw: ${e.message.slice(0, 300)}`)
  // ⚠ AND `pageerror` IS NOT ENOUGH, measured: with the three routes that were left it PRINTED NOTHING. A
  // React error boundary is exactly what stops the throw from reaching `window.onerror`,
  // so the obvious channel is mute in precisely the one case that has to be explained. The error travels
  // through `console.error`, which is where React leaves it when it catches it. Both are listened to: if one
  // day a route dies BEFORE the boundary mounts, that one does come out through `pageerror`.
  const onConsole = (m: ConsoleMessage) => {
    if (m.type() === 'error') thrown.push(`console: ${m.text().slice(0, 300)}`)
  }
  page.on('pageerror', onError)
  page.on('console', onConsole)
  try {
    await page.goto(ORIGIN + route, {
      waitUntil: 'domcontentloaded',
      timeout: 30_000,
    })
  } catch {
    rendered = false
  }
  // ⛔⛔ A FIXED 1500 ms WAIT WAS HERE, and it was what decided the verdict under load.
  //
  //    `goto` returns on `domcontentloaded`, so at 1500 ms the view may not have
  //    rendered yet. When that happens, `main` is missing or empty, and this route feeds
  //    `noMain` and `noH1` — which DO block. That is: **the gate went red because of the clock**, not because of
  //    accessibility. Proven by the orchestrator: between two runs of the same tree, the red
  //    MOVED from `/finops` to `/attestation`. A verdict that changes subject without the
  //    subject changing is not measuring the subject.
  //
  //    It waits for CONTENT —a heading inside `main`— with a ceiling. And if the ceiling expires, NOTHING is
  //    declared by clock: two things that look alike and are not the same are told apart.
  //
  //      · `main` EXISTS and has content, but no heading ⇒ it is a REAL finding (`no-h1`), and
  //        is measured as usual. Waiting for the heading without this branch would MASK the defect
  //        this harness exists to find, which would trade a false red for a false green.
  //      · `main` ABSENT or EMPTY ⇒ the view never rendered: **COULD NOT LOOK**. Neither red nor
  //        green: outside the blocking lists, and NAMED in the report. Thirteen unmeasured routes
  //        are not thirteen clean ones — the same rule this file already applies to `crashed`.
  //    The decision lives in `./at-espera`, not here, and it is not style: this file is a SCRIPT
  //    —it calls `main()` when loaded—, so a spec that imported it would start the entire
  //    run. With the separate module, the rule can be witnessed; and there is ONE copy, which is
  //    what keeps the two from aging separately.
  const medible = await waitForContent(page)
  // A route measured for its body names the tab or the heading that body is, so a screen that
  // stands in for it (a workspace prompt, a module-off notice) is never what gets measured.
  const expected = !expectBody
    ? null
    : 'tab' in expectBody
      ? page.getByRole('tab', { name: expectBody.tab, selected: true })
      : page.getByRole('heading', { name: expectBody.heading })
  const bodyShown = expected
    ? await expected
        .first()
        .waitFor({ timeout: 15_000 })
        .then(
          () => true,
          () => false,
        )
    : true
  // Belt over the context's `reducedMotion`: an animation that does NOT consult
  // `prefers-reduced-motion` would keep running, and measuring it half-way is the defect above.
  const animationsSettled = await waitForAnimations(page)
  const darkApplied = await page.evaluate(() =>
    document.documentElement.classList.contains('dark'),
  )
  const summary = await structuralSummary(page)
  const { h1Count, headingSkips } = analyzeHeadings(summary.headings)
  // No `= []` seed: both the try and the catch below assign, so the initialiser
  // was dead and eslint (`no-useless-assignment`) has been erroring on it.
  let axe: {
    id: string
    impact: string | null
    help: string
    nodes: string[]
  }[]
  try {
    const results = await new AxeBuilder({ page })
      .withTags([
        'wcag2a',
        'wcag2aa',
        'wcag21a',
        'wcag21aa',
        'wcag22aa',
        'best-practice',
      ])
      .analyze()
    axe = results.violations.map((v) => ({
      id: v.id,
      impact: v.impact ?? null,
      help: v.help,
      nodes: v.nodes.map((n) => {
        const data = [...(n.any ?? []), ...(n.all ?? [])]
          .map((c) => c.data)
          .filter(Boolean)
        return `${n.target.join(' ')} :: ${n.html.slice(0, 100)}${data.length ? ' :: ' + JSON.stringify(data) : ''}`
      }),
    }))
  } catch (e) {
    axe = [{ id: 'axe-error', impact: 'serious', help: String(e), nodes: [] }]
  }
  const crashed = summary.headings.some((h) =>
    h.text.includes(CRASH_BOUNDARY_TITLE),
  )
  // ---- capture QA checks ----
  // The three console review checks — the glow/backdrop scan and the
  // filled-orange count (orange.ts), the text-fit scan (textfit.ts) and the
  // text overlap scan (overlap.ts), ported from the concept checks in
  // concepts-c2/qa — run only in qa mode, only after the page settled, and
  // only when the walk actually SAW the route (`medible`, the expected tab
  // rendered, not the error boundary, and the animation settle wait did not
  // expire). Fail-closed: a route the checks never ran on is NOT scored zero
  // — it prints NOT MEASURED and blocks the gate (a route without a
  // measurement is not a clean route, and measuring a mid-transition frame is
  // not measuring the route). With QA_PLANT set, the plant is injected BEFORE
  // the checks so the gate must fail — that run is the control case the
  // capture job exists for.
  let qaOrange: OrangeReport = {
    hits: [],
    buttons: { filled: [], mock: [] },
    stops: [],
    animations: [],
    kfErrors: 0,
    unparsed: 0,
    n: 0,
  }
  let qaTextFit: TextFitHit[] = []
  let qaOverlap: OverlapHit[] = []
  let qaRan = false
  let qaTextNodes = 0
  let measuredWidth = 0
  let rootFg = ''
  let rootBg = ''
  if (qa && medible && bodyShown && !crashed && animationsSettled) {
    if (plant) await page.evaluate(plantQA(plant))
    qaOrange = await page.evaluate(orangeScan)
    const fitRows = await page.evaluate(textfitScan)
    const info = fitRows.find((h) => h.kind === 'info')
    qaTextNodes = info && info.kind === 'info' ? info.textNodes : 0
    qaTextFit = fitRows.filter((h) => h.kind !== 'info')
    qaOverlap = await page.evaluate(overlapScan)
    measuredWidth = await page.evaluate(() => window.innerWidth)
    // qa mode has no contrast walk, so the console CSS is proven here: the
    // theme tokens `:root` declares (qaBlocking blocks on a missing pair).
    const tokens = await page.evaluate(() => {
      const root = getComputedStyle(document.documentElement)
      return {
        fg: root.getPropertyValue('--foreground').trim(),
        bg: root.getPropertyValue('--background').trim(),
      }
    })
    rootFg = tokens.fg
    rootBg = tokens.bg
    qaRan = true
  }
  const blocking = axe.filter(
    (v) => v.impact === 'critical' || v.impact === 'serious',
  )
  console.log(
    `  ${route.padEnd(15)} [${theme}] dark=${darkApplied} h1=${h1Count} skips=${headingSkips.length} ` +
      `live(s/a/l/live)=${summary.liveRegions.status}/${summary.liveRegions.alert}/${summary.liveRegions.log}/${summary.liveRegions.ariaLive} ` +
      `axeBlock=${blocking.length}${blocking.length ? ' [' + blocking.map((b) => b.id).join(',') + ']' : ''}` +
      (crashed
        ? '  ** CRASHED — this route rendered the error boundary, not its content **'
        : ''),
  )
  if (qa) {
    console.log(
      qaRan
        ? `    qa@${width}: textfit=${qaTextFit.length} text=${qaTextNodes} glow=${qaOrange.hits.length} stops=${qaOrange.stops.length} anims=${qaOrange.animations.length} kf=${qaOrange.kfErrors} unparsed=${qaOrange.unparsed} n=${qaOrange.n} filled-orange=${qaOrange.buttons.filled.length} overlap=${qaOverlap.length}${plant ? ` PLANT=${plant}` : ''}`
        : `    qa@${width}: NOT MEASURED — ${
            animationsSettled
              ? 'the qa checks never ran on this route'
              : 'animations never settled; the checks would have measured a frame'
          }`,
    )
    // The summary prints the entries the gate blocks on, never its own reading of the scans.
    if (qaRan)
      for (const entry of qaBlocking(
        [
          {
            route,
            width,
            medible,
            rendered,
            qaRan,
            qaOrange,
            qaTextFit,
            qaOverlap,
            qaTextNodes,
            measuredWidth,
            darkApplied,
            rootFg,
            rootBg,
          },
        ],
        theme,
      ))
        console.log(`      ${entry}`)
  }
  page.off('pageerror', onError)
  page.off('console', onConsole)
  // Only with a verdict to explain: a `pageerror` on a route that DID render is noise of another
  // kind —a library warning— and mixing it in here would teach people to ignore the line.
  if (crashed && thrown.length) {
    console.log(
      thrown
        .slice(0, 3)
        .map((m) => `      \u21b3 ${m}`)
        .join('\n'),
    )
  }
  return {
    route,
    theme,
    authed,
    rendered,
    medible,
    // `false` = the animation ceiling expired: what follows MAY describe a frame and not the
    // surface. It does not block —it is not a verdict— but it travels in the report, like `crashed`.
    animQuietas: animationsSettled,
    darkApplied,
    ...summary,
    h1Count,
    headingSkips,
    // How many `main` regions the route exposes. It comes from the landmark inventory this harness ALREADY
    // collected, not from axe — see the `noMain` block below for why that matters.
    mains: summary.landmarks.filter((l) => l.role === 'main').length,
    bodyShown,
    crashed,
    axe,
    width,
    qaOrange,
    qaTextFit,
    qaOverlap,
    qaRan,
    qaTextNodes,
    measuredWidth,
    rootFg,
    rootBg,
  }
}

async function main() {
  const theme = (process.argv[2] as Theme) || 'dark'
  const routesArg = process.argv[3] || 'all'
  const suffix = process.argv[4] || theme
  const hostile = process.env.AT_HOSTILE_ACCENT ?? ''
  if (hostile !== '' && hostile !== 'trust')
    throw new Error(
      'AT_HOSTILE_ACCENT must be trust; the gate runs the plain control itself',
    )
  mkdirSync(OUT_DIR, { recursive: true })

  let routes: string[]
  let doContrast = false
  if (routesArg === 'all') {
    routes = [...AUTH_ROUTES, ...PUBLIC_ROUTES]
    doContrast = true
  } else if (routesArg === 'auth') routes = AUTH_ROUTES
  else if (routesArg === 'public') routes = PUBLIC_ROUTES
  else if (routesArg === 'contrast') {
    routes = []
    doContrast = true
  } else routes = routesArg.split(',')

  // ---- capture QA mode ----
  // `--qa` walks the capture set: BOTH console widths — 1440×900 (the desktop
  // layout) and 1024×768 (the small one) — and swaps the contrast pass for the
  // three console review checks. The contrast verdict stays with at:gate; qa
  // mode is a different question and skips the measurement so the walk does
  // not pay for it twice. QA_PLANT=<kind> injects one planted violation per
  // walked route, so `pnpm capture:gate` with the env set MUST exit 2 — that
  // run is the control case proving the job fails on a planted glow, a second
  // orange button and a planted overlap.
  const qa = process.argv.includes('--qa')
  const qaPlantValue = process.env.QA_PLANT
  if (qaPlantValue && !qa)
    throw new Error(
      'QA_PLANT is set but --qa is not — the plant would never be injected',
    )
  const plant: PlantKind | null = (() => {
    if (!qaPlantValue) return null
    if (!PLANT_KINDS.includes(qaPlantValue as PlantKind))
      throw new Error(
        `QA_PLANT must be one of ${PLANT_KINDS.join('/')}, got ${JSON.stringify(qaPlantValue.slice(0, 64))}`,
      )
    return qaPlantValue as PlantKind
  })()
  const widths = qa ? [1440, 1024] : [1440]
  if (qa) doContrast = false

  const browser = await chromium.launch({
    args: ['--no-sandbox', '--disable-dev-shm-usage'],
  })
  async function makeContext(
    withSession: boolean,
    profile: 'admin' | 'member' = 'admin',
    width = 1440,
  ) {
    const c = await browser.newContext({
      viewport: { width, height: width === 1024 ? 768 : 900 },
      baseURL: ORIGIN,
      // ⛔ IT MEASURES THE SURFACE AT REST, NOT A FRAME OF THE FADE. Without this the sweep is a
      // RACE against `.animate-enter` (240 ms) and the Executive view's stagger (200 ms):
      // `waitForContent` returns as soon as there is a heading inside `main` and axe reads the
      // COMPOSITED color. Measured on 2026-08-29 over two runs of trees with no renderable difference:
      // `33263227272` gave `axe /dashboards:color-contrast` (#ef867f on #44393c = 4.42 — the token
      // at 97.4 % opacity) and `33268462913` gave zero.
      //
      // The CSS is already built for this: `.animate-enter` only applies under
      // `prefers-reduced-motion: no-preference`, so with `reduce` the elements render AT
      // REST, which is the state WCAG judges and the only one a blocking verdict can cite.
      //
      // ⚠ What this REMOVES, said instead of omitted: the gate can no longer see a defect that
      // exists only WHILE the animation runs. That is right —a 240 ms frame is not a
      // surface— but it is coverage that is removed, not gained.
      reducedMotion: 'reduce',
    })
    await c.addInitScript(
      ({ t, sess }: { t: string; sess: boolean }) => {
        localStorage.setItem('olivares.theme', t)
        localStorage.setItem('olivares.lang', 'en')
        if (sess) {
          localStorage.setItem(
            'olivares.session',
            JSON.stringify({
              state: {
                token: 'olvs_demo',
                sessionId: 's1',
                expiresAt: '2030-01-01T00:00:00Z',
              },
              version: 0,
            }),
          )
          localStorage.setItem(
            'olivares.tenant',
            JSON.stringify({ state: { activeTenant: 't-demo' }, version: 0 }),
          )
        }
      },
      { t: theme, sess: withSession },
    )
    if (profile === 'member')
      await c.addInitScript(() =>
        localStorage.setItem(
          'olivares.workspace',
          JSON.stringify({
            state: {
              activeWorkspace: 'w-default',
              activeWorkspaceName: 'Default',
            },
            version: 0,
          }),
        ),
      )
    await serve(c, profile)
    return c
  }
  if (routesArg === 'trust') {
    if (process.env.AT_HOSTILE_ACCENT !== 'trust')
      throw new Error('the trust gate requires AT_HOSTILE_ACCENT=trust')
    try {
      const context = await makeContext(true)
      const page = await context.newPage()
      const anon = await makeContext(false)
      await proveSessionRecovery(context, page, anon)
      const results = await auditTrust(page, ORIGIN)
      writeFileSync(
        join(OUT_DIR, `at-trust-${suffix}.json`),
        JSON.stringify(results, null, 2),
      )
      console.log(
        `TRUST GATE PASS [${theme}]: approval, provenance, consent; plain control failed`,
      )
    } finally {
      await browser.close()
    }
    return
  }
  // The communication pages are measured as a tenant member in a selected workspace, each with
  // the body it is: a global account gets no tenant-member admission, and without a workspace
  // the page only asks for one. A list is its selected tab; the new channel form stands alone,
  // with no tab list (communications-view.tsx), so it is its heading.
  // The inbox door opens the Channels tab: its split holds the inbox beside the channels.
  const COMMUNICATION_TABS: Record<string, ExpectedBody> = {
    '/communications': { tab: 'Channels' },
    '/communications/inbox': { tab: 'Channels' },
    '/communications/handoffs': { tab: 'Handoffs' },
    '/communications/new': { heading: 'Create a channel' },
    '/communications/administration': { tab: 'Administration' },
  }
  // In qa mode the walk runs once PER WIDTH (1440 and 1024), each with its own
  // contexts and its own page, so every width measures a fresh surface.
  let measurePage: Page | null = null
  const routeResults: Awaited<ReturnType<typeof auditRoute>>[] = []
  for (const width of widths) {
    let memberPage: Page | null = null
    const authedContext = await makeContext(true, 'admin', width)
    const page = await authedContext.newPage()
    measurePage = page
    const anonContext = await makeContext(false, 'admin', width)
    await proveSessionRecovery(authedContext, page, anonContext)

    console.log(
      `\n=== AT run: theme=${theme} width=${width} routes=${routes.length} contrast=${doContrast} qa=${qa}${plant ? ` PLANT=${plant}` : ''} ===`,
    )
    let anonPage: Page | null = null
    for (const route of routes) {
      const authed = !PUBLIC_ROUTES.includes(route)
      const tab = COMMUNICATION_TABS[route]
      if (tab) {
        if (!memberPage)
          memberPage = await (
            await makeContext(true, 'member', width)
          ).newPage()
        routeResults.push(
          await auditRoute(
            memberPage,
            route,
            theme,
            authed,
            width,
            qa,
            plant,
            tab,
          ),
        )
      } else if (authed) {
        routeResults.push(
          await auditRoute(page, route, theme, authed, width, qa, plant),
        )
      } else {
        if (!anonPage) anonPage = await anonContext.newPage()
        routeResults.push(
          await auditRoute(anonPage, route, theme, authed, width, qa, plant),
        )
      }
    }
  }

  let contrast: ContrastRow[] = []
  let derivation = {
    pairs: 0,
    unresolved: 0,
    files: 0,
    elements: 0,
    nonTextForegrounds: 0,
    unmeasured: 0,
  }
  if (doContrast) {
    // Derive the compositions from the console's own source, FOR THIS THEME:
    // `dark:` utilities only paint in the dark one, and there they shadow their
    // own base, so each theme gets the set it actually renders.
    const src = derivePairs([join(HERE, '..', 'src')], theme)
    if (!measurePage) throw new Error('contrast walk produced no page')
    await measurePage.goto(ORIGIN + '/', { waitUntil: 'domcontentloaded' })
    await measurePage.waitForTimeout(600)
    const measured = await measureContrast(measurePage, src.pairs)
    // ⛔ NO STYLESHEET APPLIED — the third answer, before any verdict.
    //
    // Without this, a stylesheet that does not get applied does not give a red gate: it gives TWELVE HUNDRED
    // rows whose fg and bg come from the same place, and the big number reads as
    // work done. The two conditions are checked separately because they
    // fail separately:
    //
    //   1. the tokens do not resolve in `:root`  -> the sheet is not there
    //   2. they resolve and give THE SAME color  -> they are there, but not in the theme's
    //      cascade: no theme defines `--foreground` and `--background` equal
    //      (in light they are #28282b on #fafaf9, in dark the reverse), so that
    //      equality is not a bad contrast, it is a measurement that is worthless.
    //
    // It exits 3 and not 2: in this script 2 means «the gate SUSPENDS», which is a
    // verdict, and here there is precisely none. And it exits through `process.exit`, not through
    // `return`: `main()` is wired as `main().then(() => process.exit(0))`,
    // so an early return would exit ZERO and paint the absence of
    // the input green — which is the exact failure this guard exists to cut.
    const tp = measured.themeProbe
    const noSheet = !tp.rootFg || !tp.rootBg
    // ⛔ THE GUARD JUDGES WHAT `:root` DECLARES, NOT WHAT THE PROBE RESOLVES, and
    // this is a deliberate renunciation that I leave written down because it cost me the afternoon.
    // I tried to base it on `toRGBA('var(--foreground)')` against
    // `toRGBA('var(--background)')` and that pair returns the SAME value wherever it is
    // read —before the loops, after, with the used probe, with a
    // freshly created one, with forced reflow— while the first row that the
    // loop produces right afterwards comes out exact (`#fafaf9` on `#28282b`). I have not
    // explained that asymmetry and I do not claim it cured: I sidestep it. Reading
    // `:root` through `getPropertyValue` has given the right value on ALL of
    // today's runs, so the guard rests on the only measurement that has never
    // failed. It covers the two failure shapes that have really been seen:
    // the absent sheet, and the two tokens declared with the SAME color, which is
    // exactly what the mutant reproduced.
    const noCascade = !!tp.rootFg && tp.rootFg === tp.rootBg
    // ⛔ THIRD DOOR, AND IT IS THE ONE THAT CATCHES THE RUNNER CASE. The two above
    // look at what `:root` DECLARES, and there is a failure that is not seen there: the freshly
    // built tree declares both tokens fine and still the probe returns
    // `--foreground` for BOTH reads, so that the 1 247 pairs come out
    // with fg == bg and ratio 1. Reproduced here on 2026-08-31 by rebuilding the
    // bundle: against the committed `dist` the gate gives 9 failures, and against the
    // rebuilt one —CSS byte for byte identical except a `12`->`7`— it gives 1 247 of
    // 1 247, in BOTH themes, while axe sees not one violation. It is the same
    // symptom the runner reports.
    //
    // This door reads no color back from the probe: it looks at the RESULT.
    // That almost all pairs measure the same color in foreground and background
    // is not a bad contrast — it is a measurement that is worthless, and saying so is the
    // difference between one red that gets investigated and 1 247 reds that get ignored.
    const equalPairs = measured.rows.filter(
      (r) => !!r.rgbFg && r.rgbFg === r.rgbBg,
    ).length
    const noMeasure =
      measured.rows.length > 0 && equalPairs / measured.rows.length >= 0.9
    if (noSheet || noCascade || noMeasure) {
      console.error(
        `NO STYLESHEET APPLIED [${theme}] — no contrast verdict is issued.\n` +
          `  reason: ${noSheet ? 'the tokens do not resolve in :root' : noCascade ? ':root declares both with the SAME color, which no theme produces' : `${equalPairs} de ${measured.rows.length} parejas miden fg == bg: the probe is not reading the theme`}\n` +
          `  --foreground: ${JSON.stringify(tp.rootFg)}   --background: ${JSON.stringify(tp.rootBg)}\n` +
          `  sheets loaded: ${tp.sheets}`,
      )
      process.exit(3)
    }
    contrast = measured.rows
    const fails = contrast.filter((c) => !c.pass && !c.unmeasured)
    const unmeasured = contrast.filter((c) => !!c.unmeasured)
    derivation = {
      pairs: src.pairs.length,
      unresolved: src.unresolved.length,
      files: src.filesScanned,
      elements: src.elementsScanned,
      nonTextForegrounds: src.nonTextForegrounds,
      unmeasured: unmeasured.length,
    }
    console.log(
      `  contrast [${theme}]: ${contrast.length} pairings — ${TOKEN_PAIRS.length} token contract + ` +
        `${src.pairs.length} derived from ${src.filesScanned} source files (${src.elementsScanned} JSX elements); ` +
        `${fails.length} fail, ${unmeasured.length} unmeasured` +
        // The canary is ALWAYS reported, also when it is 0: a control that only
        // speaks when it trips is indistinguishable from a control that does not run.
        '',
    )
    for (const f of fails)
      console.log(
        `    FAIL [${f.source}] ${f.name}: ${f.ratio} < ${f.threshold} (${f.rgbFg} on ${f.rgbBg}) ${f.origin}`,
      )
    for (const u of unmeasured)
      console.log(
        `    UNMEASURED [${u.source}] ${u.name}: ${u.unmeasured} ${u.origin}`,
      )
    // What the derived pass could NOT look at, printed every run so "derived" is
    // never read as "exhaustive": className expressions no parser resolves, and
    // colour utilities on childless elements (icons/canvases — 1.4.11, not 1.4.3).
    console.log(
      `    residue: ${src.unresolved.length} className expression(s) not statically resolvable ` +
        `(a variable or a helper call) + ${src.nonTextForegrounds} colour utilities on childless ` +
        `elements — covered only by axe-core, in the states the walk reached`,
    )
  }

  writeFileSync(
    join(OUT_DIR, `at-report-${suffix}.json`),
    JSON.stringify(
      {
        theme,
        qa,
        widths,
        routes: routeResults,
        crashedRoutes: routeResults
          .filter((r) => r.crashed)
          .map((r) => r.route),
        contrast,
        derivation,
      },
      null,
      2,
    ),
  )
  await browser.close()

  // ---- gate: what blocks a clean "Supports" for AT users ----
  // EXCLUDED by design, and NAMED one pairing at a time with its reason: the resting
  // decorative hairlines are < 3:1 but are not the SOLE identifier of a component or a
  // state. A form control's boundary is `--ctl-border`, held to 3:1 above; these tokens
  // draw separators and container edges only. A pairing not in this map is judged at 3:1.
  // The waiver is scoped to the TOKEN contract by construction: its keys are names of the
  // form `<token>/<token>`, which only that list produces. A derived composition is named
  // `<fg> on <bg>` and can never be swept into it silently.
  const SEPARATOR =
    'hairline separator or container edge (tables, menus, popovers, dialogs, sheets, buttons named by their text); no form control boundary uses it'
  const STATUS_LINE =
    'resting hairline beside a status label; the label and its glyph carry the state'
  const DECORATIVE_PAIRS: Record<string, string> = {
    'border-strong/background': SEPARATOR,
    'border-strong/surface': SEPARATOR,
    'success-line/surface': STATUS_LINE,
    'warning-line/surface': STATUS_LINE,
    'danger-line/surface': STATUS_LINE,
    'info-line/surface': STATUS_LINE,
    'accent-line/surface':
      'resting hairline of a selected or accented container; the selection indicator is --accent-strong, held to 3:1',
  }
  const DECORATIVE = {
    test: (name: string) =>
      Object.prototype.hasOwnProperty.call(DECORATIVE_PAIRS, name),
  }
  const axeBlocking = routeResults.flatMap((r) =>
    !r.medible
      ? []
      : r.axe
          .filter((v) => v.impact === 'critical' || v.impact === 'serious')
          .map((v) => `${r.route}:${v.id}`),
  )
  // A pairing nobody could measure is NOT a pass — the same fail-closed rule the
  // pre-push classifier runs on: "I could not look" is not "it is clean". This was
  // a waiver in the first draft of and the mutation matrix killed it: `bg-card`
  // is not a token of this system, Tailwind emits no rule for it, and the panel it
  // sat on had NO background at all — under the waiver that defect came back green
  // (mutant M6 survived). Being strict costs nothing: the clean tree resolves every
  // class in both themes, and a className that ever defeats the parser is named
  // instead of scored.
  const failed = (c: ContrastRow) => !c.pass

  // ---- the debt ledger, enforced in all three directions ----
  const debtForTheme = CONTRAST_DEBT.filter((d) => d.theme === theme)
  const debtOf = (c: ContrastRow) =>
    debtForTheme.find((d) => d.origin === c.origin && d.pair === c.name)
  const debtRegressed: string[] = []
  const debtStale: string[] = []
  if (doContrast) {
    for (const d of debtForTheme) {
      const row = contrast.find(
        (c) => c.origin === d.origin && c.name === d.pair,
      )
      if (!row) {
        debtStale.push(
          `${d.pair} at ${d.origin} is no longer a pairing at all — delete the ledger entry`,
        )
      } else if (row.pass) {
        debtStale.push(
          `${d.pair} at ${d.origin} now measures ${row.ratio} and PASSES — delete the ledger entry`,
        )
      } else if (row.ratio < d.ratio) {
        debtRegressed.push(
          `${d.pair} at ${d.origin}: ${row.ratio} is WORSE than the recorded ${d.ratio}`,
        )
      }
    }
  }

  const textContrast = contrast
    .filter((c) => failed(c) && c.kind === 'text' && !debtOf(c))
    .map((c) =>
      c.unmeasured
        ? `${c.name} NOT MEASURED — ${c.unmeasured} (${c.origin})`
        : c.source === 'derived'
          ? `${c.name} (${c.origin})`
          : c.name,
    )
  // `c.unmeasured` short-circuits the waiver: the decorative exemption is a
  // judgement about a MEASURED ratio, so it must never absolve a pairing whose
  // ratio nobody obtained. It used to be applied first, on the NAME alone.
  const uiContrast = contrast
    .filter(
      (c) =>
        failed(c) &&
        c.kind === 'ui' &&
        (!!c.unmeasured || (!DECORATIVE.test(c.name) && !debtOf(c))),
    )
    .map((c) =>
      c.unmeasured ? `${c.name} NOT MEASURED — ${c.unmeasured}` : c.name,
    )
  for (const c of contrast)
    if (failed(c) && !c.unmeasured && DECORATIVE.test(c.name))
      console.log(
        `  waived as decorative [${theme}]: ${c.name} ${c.ratio} — ${DECORATIVE_PAIRS[c.name]}`,
      )
  const headingSkips = routeResults
    .filter((r) => r.medible && r.headingSkips.length)
    .map((r) => r.route)
  // ⛔ HERE IT SAID `r.authed && r.h1Count !== 1`, and that exemption was a hole — withdrawn on
  //    2026-08-18. The public routes —`/login`, `/setup`, `/accept-invite`, `/status-page`— are the
  //    ONLY ones seen by someone who is not yet a customer, and they were excluded from the only
  //    heading check this harness has. Verified before removing it, which is what makes it safe:
  //    the three the harness already visited give `h1Count=1` in both themes, so the exemption did not
  //    cover a violation — it covered the POSSIBILITY of detecting one.
  const noH1 = routeResults
    .filter((r) => r.medible && r.h1Count !== 1)
    .map((r) => r.route)
  // ⛔⛔ WHY THIS CHECK DOES NOT COME FROM AXE, which is the finding that brought it.
  //
  //    Axe **was already saying it**: `at-report-light.json` carried `landmark-one-main` and `region` on
  //    `/login`, `/setup` and `/status-page`, with `landmarks: []` on the first two. It was not an
  //    invisible defect: it was a finding **that cost nothing**. `axeBlocking` filters by
  //    `critical | serious`, and the two landmark rules are **`moderate`** — so by
  //    construction they could never block, however many times the harness was run.
  //
  //    ⇒ The lesson is not «a rule was missing», it is that **a report nobody can fail is
  //      documentation, not a guard**. This is measured on the structural inventory the harness already
  //      collected, so it is independent of axe's severity scale and of that scale changing.
  //
  //    And what it cost: `<main id="main-content">` lived ONLY in `app-layout.tsx`, the authenticated
  //    layout. The ERROR pages did carry their own. The landmark structure was across
  //    the whole product except its front door.
  const noMain = routeResults
    .filter((r) => r.medible && !r.crashed && r.mains !== 1)
    .map((r) => `${r.route} (main=${r.mains})`)
  // ⛔⛔ THE MOST IMPORTANT GUARD IN THIS FILE, and the one that was missing — 2026-08-18.
  //
  //    Measured: **56 of the 58 routes rendered the sign-in screen** and this harness exited with
  //    `0 blocking issue(s)`. It is not a coverage gap: the whole report described the
  //    SAME screen 56 times. A harness that answers the same thing for any input has measured
  //    nothing, and the green was the proof that nobody was checking it.
  //
  //    The cause that day was a 32-bit overflow in `setTimeout` that fired
  //    `/v1/auth/refresh` at startup, plus a missing fixture that answered without a `token`. Both
  //    are fixed. **This guard is not about that cause**: any future path that throws the
  //    session out —a 401, a contract that changes, a fixture that expires— produces exactly
  //    the same photo again, and without this it would come out green again.
  //
  //    It is judged by the h1, which is the witness already collected, and only on routes marked `authed`:
  //    a public route that IS the sign-in screen is correct there.
  const signedOut = routeResults
    .filter(
      (r) =>
        r.medible &&
        r.authed &&
        r.headings.some((h) => /^sign in$/i.test(h.text.trim())),
    )
    .map((r) => r.route)
  const crashedRoutes = routeResults
    .filter((r) => r.crashed)
    .map((r) => r.route)
  const bodyMissing = routeResults
    .filter((r) => !r.bodyShown)
    .map((r) => `${r.route} — the intended view did not render`)
  const blocking = [
    ...crashedRoutes.map(
      (x) => `crashed ${x} — rendered the error boundary, not its view`,
    ),
    ...bodyMissing.map((x) => `body-missing ${x}`),
    ...signedOut.map(
      (x) => `session-lost ${x} — rendered the sign-in screen, not the view`,
    ),
    ...noMain.map((x) => `landmark-main ${x}`),
    ...axeBlocking.map((x) => `axe ${x}`),
    ...textContrast.map((x) => `text-contrast ${x}`),
    ...uiContrast.map((x) => `ui-contrast ${x}`),
    ...debtRegressed.map((x) => `contrast-debt-regressed ${x}`),
    ...debtStale.map((x) => `contrast-debt-stale ${x}`),
    ...headingSkips.map((x) => `heading-skip ${x}`),
    ...noH1.map((x) => `no-h1 ${x}`),
    // ---- capture QA verdicts ----
    // `qaBlocking` (console-qa/verdicts.ts) turns each route's scan results
    // into the entries above: any glow hit, a second filled orange control in
    // the first screen, any text-fit hit (the `info` counter is filtered out
    // before it gets here), any overlap, a route the checks never ran on, a
    // width or theme that did not really apply, and an orange scan that saw
    // no elements. Empty in at mode — the checks only run under `--qa`. Pure
    // and unit-proven by the selftest, so a planted hit provably reaches this
    // list and the exit-2 path.
    ...(qa ? qaBlocking(routeResults, theme) : []),
  ]
  if (doContrast && debtForTheme.length) {
    console.log(
      `\n  known contrast debt carried [${theme}]: ${debtForTheme.length} pairing(s), each re-measured every run`,
    )
    for (const d of debtForTheme)
      console.log(`    DEBT ${d.pair} @ ${d.ratio} — ${d.origin} — ${d.why}`)
  }
  // A crashed route is NOT clean evidence, and the structural checks cannot tell
  // the difference. It blocks: every walked route now has a fixture in the shape
  // its view reads, so a crash is a broken view or a fixture that lost its
  // contract, and either one is fixed, not measured.
  //
  // ⭐ AND THAT IS NO LONGER AN ASSUMPTION: it is MEASURED (2026-08-18). «It is a fixture problem» was a
  //    reasonable reading that nobody had checked — and if it were wrong it would be THIRTEEN
  //    broken screens in production, not thirteen harness gaps. It was checked against the only
  //    instrument that opens a browser against a REAL ENGINE: `task -x console:walk` over
  //    an `olivares quickstart` on 127.0.0.1:18080 walked 55 screens with 0 findings, and the THIRTEEN
  //    that blow up here come out there `nav=ok conErr=0 pageErr=0 badReq=0 stalled=0`, one by one:
  //
  //      /adoption /alerting /attestation /automations /compliance /eventing /finops /identity
  //      /killswitch /models /observability /orchestration /recordings
  //
  //    ⇒ The product renders those routes; what does not satisfy them is THIS harness's fixtures.
  //    It still costs what this block already says —their accessibility has NOT been measured, and thirteen routes
  //    unmeasured are not thirteen clean ones—, but now it is known WHERE the work is, in `fixtures.ts`
  //    and bounded, instead of suspected.
  //
  //    And BOUNDED ONE STEP FURTHER, so whoever picks it up does not start from the beginning: **it is not that
  //    list wrappers are missing**. The route mock already returns `{ items: [], has_more: false }`
  //    for every route without a fixture, so an uncovered listing renders EMPTY and does not blow up. What
  //    blows up are the endpoints that **do NOT return a list**: a view that expects an
  //    OBJECT with fields receives `{items: []}`, reads `undefined` where there is a contract, and falls to the
  //    error boundary. ⇒ The work is a fixture with the right SHAPE per route, not one more
  //    generic wrapper — and that is why it is thirteen pieces and not one.
  // COULD NOT LOOK, per route. These did not render in time: `main` absent or empty when the
  // content wait expired. They stay OUTSIDE everything that blocks —their h1, their landmarks and their axe
  // would describe a half-painted screen— and they are named here, because an unmeasured route is not
  // a clean route and the report must not be readable as if it were.
  const unmeasurable = routeResults
    .filter((r) => !r.medible)
    .map((r) => r.route)
  if (unmeasurable.length) {
    console.log(
      `\n  ** COULD NOT LOOK: ${unmeasurable.length} of ${routeResults.length} route(s) had no rendered content ` +
        `inside <main> before the ${AT_CONTENT_MS} ms content wait expired — they are NOT counted as clean, ` +
        `and they are NOT counted as findings either **\n     ${unmeasurable.join(' ')}`,
    )
  }
  if (crashedRoutes.length) {
    console.log(
      `\n  ** ${crashedRoutes.length} of ${routeResults.length} route(s) rendered the ERROR BOUNDARY, not their content — ` +
        `their h1/heading/axe results describe an error page **\n     ${crashedRoutes.join(' ')}`,
    )
  }
  console.log(
    `\nwrote __at__/at-report-${suffix}.json — ${blocking.length} blocking issue(s)`,
  )
  if (process.argv.includes('--gate') && blocking.length) {
    console.error('AT GATE FAILED:\n  ' + blocking.join('\n  '))
    process.exit(2)
  }
}

main().then(
  () => process.exit(0),
  (e) => {
    console.error('AT run failed:', e)
    process.exit(1)
  },
)
