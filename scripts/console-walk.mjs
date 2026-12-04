// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// console-walk.mjs — drive the embedded console with a REAL browser and report what a
// real operator would hit: console errors, uncaught page errors, and requests the engine
// answered 4xx/5xx or that never completed.
//
// WHY THIS EXISTS. `task test:web` runs the console against mocks; `web:check` proves the
// committed bundle matches its sources. Neither opens a browser, so neither can see a
// TYPED API CLIENT CALLING AN ENDPOINT THE ENGINE NEVER REGISTERS — the console asks, the
// engine answers 404, and every unit test stays green because the mock answered. The first
// run of this walk found exactly that, twice, on one screen.
//
// WHAT IT IS NOT. It is not a screenshot test and it does not assert layout. It reports
// three facts per screen and lets a human read them.
//
// THE SSE CAVEAT, because it cost a false finding on the first run. Screens that open a
// server-sent-events stream never reach `networkidle` — the connection is meant to stay
// open. That is a property of the product working, not a defect.
//
// It used to be handled with a hand-written `STREAMING` set, and by 2026-08-07 that set had
// gone stale exactly the way this file warns hand-written lists do: /sessions streams through
// the same hook as /health, was not in the set, and got reported as a 40s navigation timeout
// on a working feature. Screens are now classified by ASKING THE CONNECTION — a pending
// request whose response says `content-type: text/event-stream` is a stream; anything else
// still pending when the clock runs out is a genuine stall and IS a finding. See the note
// above classifyPending() for what was measured.
//
// Usage:
//   OLIVARES_WALK_BASE=https://127.0.0.1:8443 \
//   OLIVARES_WALK_TOKEN=olst_... \
//   node scripts/console-walk.mjs
//
// Env:
//   OLIVARES_WALK_BASE     console origin                     (default https://127.0.0.1:8443)
//   OLIVARES_WALK_TOKEN    one-time setup token; when set, the walk creates the first admin
//   OLIVARES_WALK_EMAIL    admin email to create/use          (default admin@example.invalid)
//   OLIVARES_WALK_PASS     admin password
//   OLIVARES_WALK_OUT      artifact directory                 (default ./console-walk-out)
//   OLIVARES_WALK_MIN_ROUTES  fewest console routes a walk may find (default 10; below it: exit 2)
//   OLIVARES_WALK_CHROMIUM explicit browser executable; otherwise Playwright's own is used
//   OLIVARES_WALK_PW       path to the playwright module when it is not resolvable normally
//
// ⛔ THIS INSTRUMENT HAS NO CALLER, AND IT IS DECLARED MANUAL INSTEAD OF PRETENDING (C15-P9).
// Measured on 2026-08-16 on `origin/main`: ZERO references to `console:walk` in `.github/` and in
// `.githooks/`. That is, the only instrument in the repository that opens a REAL browser against
// a live engine runs if someone remembers — which is the same class of defect that this
// file denounces for other things: green locally and nowhere else.
//
// WHAT IT WOULD COST TO WIRE IT, measured so that the decision is not an open question:
//   · Its natural place is `.github/workflows/drills-nightly.yml`, NOT `mainline-ci`: that job ALREADY
//     starts the engine (`task smoke:quickstart`), its steps do not abort each other on purpose
//     —«a DR incident does not hide a PSIRT one»— and the nightly cadence is the one that same
//     file chose in writing so as not to spend a runner on every push.
//   · What that job lacks: `actions/setup-node`, the `web/` dependencies and the Playwright
//     browser. No workflow of the repository mentions playwright or chromium today, so
//     the browser is NOT there and has to be installed — it is not a one-line step.
//   · And the two variables that this file already documents above: OLIVARES_WALK_BASE against the
//     engine that the drill left standing, and OLIVARES_WALK_TOKEN on the first start.
//
// ⛔ This session does NOT wire it, and the reason is not priority: `.github/` and `Taskfile.yml` do not belong
// to the product lane. The proposal goes to the integration lane with this measurement; until it lands,
// the walk is manual AND SAYS SO, which is the opposite of a gate that nobody runs and everybody cites.
//
// FINDING PLAYWRIGHT, because the default could never work and the failure looked like a
// verdict. This script lives at the repo root, whose node_modules holds commitlint and
// nothing else; the browser deps live in web/. `playwright` is only a TRANSITIVE dep of
// @playwright/test, and pnpm does not link transitive deps into web/node_modules — so the
// old bare `import('playwright')` resolved NOWHERE on a correctly installed tree and the
// walk exited 2 ("could not look"). That is the one answer this tool must never give by
// accident: an empty walk reads like a clean one to anyone skimming. We therefore resolve
// against web/'s real dependency graph, preferring the DECLARED direct dependency
// (@playwright/test re-exports chromium) over the undeclared transitive one, and report
// every location we tried when all of them fail.
//
// THE CJS INTEROP, which is why this is not a one-line import. Resolving through
// createRequire yields a FILE PATH, and importing a file path bypasses the package's
// `exports` map, so Node's named-export detection comes back empty: `m.chromium` is
// undefined while `m.default.chromium` is the real object. Reading only the named export
// produced "Cannot read properties of undefined (reading 'launch')" — a browser-launch
// error for what was actually a module-shape problem. Both shapes are accepted below.
//
// Exit codes follow the engine's own convention: 0 clean, 1 defects found, 2 could not look.
// NOTE: `task` collapses every failing exit code to 201, so these three answers only survive
// as themselves when the task is invoked as `task -x console:walk`. Measured 2026-08-07.

import { mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { pathToFileURL } from 'node:url'

const BASE = process.env.OLIVARES_WALK_BASE || 'https://127.0.0.1:8443'
const TOKEN = process.env.OLIVARES_WALK_TOKEN || ''
const EMAIL = process.env.OLIVARES_WALK_EMAIL || 'admin@example.invalid'
const PASS = process.env.OLIVARES_WALK_PASS || 'Olivares-Local-Walk-2026!x'
const OUT = process.env.OLIVARES_WALK_OUT || 'console-walk-out'
const EXEC = process.env.OLIVARES_WALK_CHROMIUM || ''
// Empty by default ON PURPOSE: a non-empty default would shadow the resolution chain below
// and reinstate the bare `playwright` import that could never resolve from this directory.
const PW = process.env.OLIVARES_WALK_PW || ''

// How long we are willing to wait for the network to go quiet before asking WHY it has not.
// Short on purpose: a streaming screen will never reach idle, so this is the cost we pay per
// streaming screen, not a timeout budget for slow ones.
const IDLE_MS = Number(process.env.OLIVARES_WALK_IDLE_MS || 8000)

// The fewest console routes a walk may discover and still count as a walk. The last full run
// of the nightly (2026-11-11, a console walked after first-run setup) found 13 routes in 15
// screens; 10 sits a little under it, so a new page does not break the walk and a walk that never
// left the first-run page (three links there) can never pass. Below it the walk exits 2, "could not
// look", never 0 or 1. OLIVARES_WALK_MIN_ROUTES lowers it for the self-test's small decoys.
const MIN_ROUTES = Number(process.env.OLIVARES_WALK_MIN_ROUTES || 10)

// Every place we are willing to look, in order. An explicit OLIVARES_WALK_PW always wins;
// otherwise the DECLARED direct dependency comes before the undeclared transitive one.
const webRequire = createRequire(new URL('../web/package.json', import.meta.url))
const candidates = PW
  ? [{ how: 'OLIVARES_WALK_PW', spec: PW }]
  : [
      { how: 'web/ @playwright/test', spec: '@playwright/test', via: webRequire },
      { how: 'web/ playwright', spec: 'playwright', via: webRequire },
      { how: 'bare playwright', spec: 'playwright' },
    ]

let chromium
const tried = []
for (const c of candidates) {
  let target = c.spec
  try {
    // A resolver hands back a filesystem path; import() needs a file: URL for it.
    if (c.via) target = pathToFileURL(c.via.resolve(c.spec)).href
    else if (c.spec.startsWith('/') || c.spec.startsWith('.')) target = pathToFileURL(c.spec).href
    const m = await import(target)
    // Named first, then default: importing a resolved PATH skips the exports map, and the
    // named export is then undefined even though the module loaded perfectly well.
    const got = m.chromium ?? m.default?.chromium
    if (!got) throw new Error('module loaded but exports no `chromium` (named or default)')
    chromium = got
    console.log(`console-walk: playwright loaded via ${c.how} (${target})`)
    break
  } catch (e) {
    tried.push(`  ${c.how}: ${target} -> ${e && e.message}`)
  }
}
if (!chromium) {
  console.error('console-walk: cannot load playwright — nothing was measured, which is NOT a clean run.')
  for (const t of tried) console.error(t)
  console.error('  fix: `pnpm --dir web install`, or set OLIVARES_WALK_PW to the module entry point.')
  process.exit(2)
}

// ⛔ A 501 IS NOT A 404, AND THIS WALK COUNTED THEM THE SAME. Measured on 2026-08-13 on `main`:
// 55 screens, a single «finding», and it was `GET /v1/m/reporting/schedules -> 501` — the route
// EXISTS (modules/reporting/enterprise.go:94) and the console GATES it on purpose
// (features/reporting/api.ts:66 `isEnterprisePending = status === 501`, and the view paints an
// honest notice). That is: correct behavior reported as a defect. An instrument that
// does not tell «gated» from «broken» spends somebody's afternoon every time it gets it right.
//
// The list is NOT written by hand —it would age the day a feature gains or loses its gate—:
// it is DERIVED from the repository itself. A `web/src/features/*/api.ts` file that checks
// `status === 501` is declaring that it knows how to live with that response; its `const BASE` says
// on which prefix. What cannot be derived is NAMED, instead of being taken as fine.
function deriveGates501() {
  // ⛔ ENDPOINTS, NOT PREFIXES. The first version derived the `const BASE` and gated the WHOLE
  //    module: an unexpected 501 on `/v1/m/reporting/<anything-else>` disappeared from
  //    `badReq` AND from the console error. The `sol max` contrast caught it on 2026-08-14, and it is the
  //    same defect that I had looked for with the mutant «swallows any 501» — but one
  //    step further down: «swallows any 501 OF THE PREFIX». A gate that covers more than
  //    its feature declares is a silencer with better manners.
  //    Now the concrete ROUTES that this api.ts builds on its BASE are extracted
  //    (`${BASE}/schedules` → `/v1/m/reporting/schedules`), and only those are gated.
  const routes = []
  const noBase = []
  const noRoutes = []
  const root = 'web/src/features'
  let dirs = []
  try {
    dirs = readdirSync(root, { withFileTypes: true }).filter((d) => d.isDirectory())
  } catch {
    return { routes, noBase, noRoutes, wasRead: false }
  }
  for (const d of dirs) {
    const f = `${root}/${d.name}/api.ts`
    let src
    try {
      src = readFileSync(f, 'utf8')
    } catch {
      continue
    }
    if (!/status\s*===\s*501/.test(src)) continue
    // ⛔ ANY literal route constant, not a call named `BASE`. The first version looked for
    //    `const BASE = '…'` and only that, so `features/identity/api.ts` —which calls its own
    //    `SCIM` and `IDENTITY`, and they are just as literal— fell into `noBase` and **its legitimate 501s
    //    kept counting as findings**. Measured on 2026-08-18: the walk gave rc=1 for two
    //    `501 /v1/auth/piv/status`, which are the «PIV not configured» boundary and not a defect.
    //
    //    The contract of this derivation is «a LITERAL route constant», not «a constant that
    //    is called BASE». Demanding a specific name forces renaming product code to
    //    please a script, which is the tail wagging the dog.
    const consts = new Map()
    for (const c of src.matchAll(/const\s+([A-Z][A-Z0-9_]*)\s*=\s*'(\/v1\/[^']*)'/g)) {
      consts.set(c[1], c[2])
    }
    if (consts.size === 0) {
      noBase.push(f)
      continue
    }
    // LITERAL segments hanging off each constant. It is cut at the first interpolation: from
    // `${BASE}/schedules/${id}/runs` only `/schedules` is taken, which is what can be
    // asserted without resolving variables.
    const found = new Set()
    for (const [constName, base] of consts) {
      const re = new RegExp('\\$\\{' + constName + '\\}((?:\\/[A-Za-z0-9._-]+)+)', 'g')
      for (const t of src.matchAll(re)) {
        const seg = t[1].split('/').filter(Boolean)[0]
        if (seg) found.add(`${base}/${seg}`)
      }
    }
    if (found.size === 0) noRoutes.push(f)
    else for (const r of found) routes.push(r)
  }
  return { routes, noBase, noRoutes, wasRead: true }
}
const GATES = deriveGates501()
const esGateado = (x) =>
  x.status === 501 &&
  GATES.routes.some((r) => {
    try {
      const pathname = new URL(x.url).pathname
      // Exact, or a child of THAT route — never a sibling under the same module.
      return pathname === r || pathname.startsWith(r + '/')
    } catch {
      return false
    }
  })

mkdirSync(OUT, { recursive: true })
const all = { console: [], pageErrors: [], requests: [] }
const findings = []

const launchOpts = { args: ['--no-sandbox', '--disable-dev-shm-usage', '--ignore-certificate-errors'] }
if (EXEC) launchOpts.executablePath = EXEC

let browser
try {
  browser = await chromium.launch(launchOpts)
} catch (e) {
  console.error('console-walk: no browser could be launched — nothing was measured.')
  console.error(`  ${e && e.message}`)
  console.error('  install one (`pnpm --dir web exec playwright install chromium`) or set OLIVARES_WALK_CHROMIUM.')
  process.exit(2)
}

const ctx = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1600, height: 1000 } })
const page = await ctx.newPage()
// Requests that have not settled. A held-open stream lives here for the life of the screen,
// which is what lets us tell "designed to stay open" from "stuck" by evidence instead of by a list.
const inflight = new Set()
// Which screen issued each request. A screen that holds a stream open (/sessions) leaves it
// pending until the walk's next navigation ends its document; the browser then reports it
// «net::ERR_ABORTED» while the NEXT screen is counting, and the nightlies of 2026-11-24 to 26
// charged /workspace, which opens no stream, with `FAILED /v1/m/sessions/stream`. An abort of
// a request the current screen issued is still that screen's finding.
let screen = 0
const issuedOn = new WeakMap()
page.on('request', (r) => {
  issuedOn.set(r, screen)
  // A new document replaces the old one, and Playwright reports neither `requestfinished` nor
  // `requestfailed` for a request that had no response yet when its document went away. Left
  // in, it was reported as STALLED on a later screen that never made it (the nightly of
  // 2026-11-03: setup's readiness read, reported on /sessions,).
  if (r.isNavigationRequest() && r.frame() === page.mainFrame()) inflight.clear()
  inflight.add(r)
})
// ⛔ `location` IS CAPTURED, and it is not decoration: the browser's text for a failed resource is
// «Failed to load resource: the server responded with a status of 501 ()» — it does NOT name the URL.
// Without the location, discounting the noise of a gated 501 forces discounting ALL the 501s
// of the screen, which is a silencer. Measured on 2026-08-13 on the walk's artifact.
page.on('console', (m) =>
  all.console.push({ type: m.type(), text: m.text(), url: m.location()?.url ?? null }),
)
page.on('pageerror', (e) => all.pageErrors.push({ message: String(e && e.message) }))
page.on('requestfinished', (r) => inflight.delete(r))
page.on('requestfailed', (r) => inflight.delete(r))
page.on('requestfinished', async (r) => {
  try {
    const s = await r.response()
    all.requests.push({ url: r.url(), method: r.method(), status: s ? s.status() : null })
  } catch {
    /* the request died with the navigation; requestfailed covers the real failures */
  }
})
page.on('requestfailed', (r) => {
  const failure = r.failure()?.errorText
  if (failure === 'net::ERR_ABORTED' && (issuedOn.get(r) ?? screen) < screen) return // ended with its document
  all.requests.push({ url: r.url(), method: r.method(), status: 'FAILED', failure })
})

// WHY A SCREEN NEVER WENT QUIET, decided by the wire rather than by a hand-written list.
//
// The old code kept `const STREAMING = new Set(['/health', '/logs'])` and waited for
// `networkidle` on everything else. That is the very "hand-written list that goes stale the
// day a screen is added" this tool refuses to use for ROUTE discovery, and it had already
// gone stale: /sessions holds `/v1/m/sessions/stream` open through the same useLiveStream
// hook as /health, was absent from the set, and so burned 40s and reported
// `nav=Timeout 40000ms exceeded` on a feature that was working perfectly.
//
// So ask the connection what it is. Measured 2026-08-07 against the running engine: the
// pending request reports resourceType `fetch` — NOT `eventsource`, because the console
// streams over fetch rather than the native EventSource — while its RESPONSE HEADERS are
// already available and say `content-type: text/event-stream` with status 200. Headers
// arrive before the body finishes, which is exactly what makes this checkable on a
// connection that never finishes. Verified on all three streaming screens.
//
// Anything else still pending when the clock runs out is a screen that genuinely did not
// settle, and that is a finding.
// WHAT COUNTS AS A FINDING — one definition, used by the per-screen mark, the summary and the
// exit code, so those three can never disagree.
//
// `navError` and `stalled` are in here because they were NOT before, and that was a hole with
// teeth: the old predicate read only (pageErr | badReq | conErr), so a screen whose navigation
// TIMED OUT was printed as `nav=Timeout 40000ms exceeded` and then counted as clean, leaving
// the exit code at 0. A walk could report "53 screens, 0 with findings" over a screen that
// never loaded. An empty walk is never a clean walk, and neither is a stuck one.
const isBad = (f) => !!f.navError || f.stalled.length > 0 || f.pageErr.length > 0 || f.badReq.length > 0 || f.conErr.length > 0

async function classifyPending() {
  const pend = []
  for (const r of inflight) {
    let ct = null
    let status = null
    try {
      // r.response() resolves on HEADERS, but a request that never gets any would hang the
      // walk, so never wait on it indefinitely.
      const resp = await Promise.race([r.response(), new Promise((res) => setTimeout(() => res(null), 2000))])
      if (resp) {
        ct = resp.headers()['content-type'] ?? null
        status = resp.status()
      }
    } catch {
      /* the request died with the navigation; it is no longer pending in any meaningful sense */
    }
    pend.push({ url: r.url(), method: r.method(), status, ct, streaming: !!ct && ct.includes('text/event-stream') })
  }
  return pend
}

async function step(name, fn) {
  screen += 1
  const b = { c: all.console.length, e: all.pageErrors.length, r: all.requests.length }
  let navError = null
  try {
    await fn()
  } catch (e) {
    navError = String(e && e.message).slice(0, 300)
  }
  // Always navigate to domcontentloaded (above), then ask separately whether the network
  // settled. Splitting the two is what turns "timed out" from a verdict into a question.
  let idle = true
  try {
    await page.waitForLoadState('networkidle', { timeout: IDLE_MS })
  } catch {
    idle = false
  }
  const pending = idle ? [] : await classifyPending()
  const stalled = pending.filter((p) => !p.streaming)
  const streaming = pending.length > 0 && stalled.length === 0
  await page.waitForTimeout(streaming ? 2500 : 1000)
  const conErr = all.console.slice(b.c).filter((x) => x.type === 'error')
  const pageErr = all.pageErrors.slice(b.e)
  const req4xx = all.requests
    .slice(b.r)
    .filter((x) => x.status === 'FAILED' || (typeof x.status === 'number' && x.status >= 400))
  // The gated 501 leaves `badReq` and goes into its own bucket: it is REPORTED, but it is not a defect.
  const gated = req4xx.filter(esGateado)
  const badReq = req4xx.filter((x) => !esGateado(x))
  // …and with it goes the console error that IT ITSELF produces. It is not an application
  // `console.error`: it is the browser saying «Failed to load resource: … 501», which no console
  // can silence. Leaving it counted the same fact twice and kept the screen red.
  // ⛔ BY URL, not «if there is any gated one». The first version of this line discounted
  // ANY console error with a 501 as soon as the screen had a gated one, so
  // a broken 501 on the SAME screen was left without its noise and could pass as clean. A
  // silencer with good intentions is still a silencer.
  const gatedPaths = gated.map((x) => {
    try {
      return new URL(x.url).pathname
    } catch {
      return x.url
    }
  })
  const conErrReal = conErr.filter((x) => {
    const t = x.text || ''
    if (!/Failed to load resource/i.test(t) || !/\b501\b/.test(t)) return true
    // It is discounted by the message's LOCATION, which is the only thing that identifies the resource.
    // If the browser did not give it, the error is KEPT: we prefer one finding too many to a
    // silencer (and the self-test proves it with the «silencer» mutant).
    if (!x.url) return true
    let pathname = x.url
    try {
      pathname = new URL(x.url).pathname
    } catch {
      /* the url stays as it is */
    }
    return !gatedPaths.includes(pathname)
  })
  const s = { name, url: page.url(), streaming, navError, conErr: conErrReal, pageErr, badReq, gated, stalled }
  findings.push(s)
  const mark = isBad(s) ? ' <-- REVIEW' : ''
  console.log(
    `[${name}]${streaming ? ' (streaming)' : ''} ${s.url} nav=${navError ?? 'ok'} gated=${gated.length} conErr=${conErrReal.length} pageErr=${pageErr.length} badReq=${badReq.length} stalled=${stalled.length}${mark}`,
  )
  for (const x of gated.slice(0, 8)) {
    console.log(`      GATED ${x.status} ${x.method} ${x.url.replace(BASE, '')} (the console declares this gate)`)
  }
  for (const x of badReq.slice(0, 8)) {
    console.log(`      ${x.status} ${x.method} ${x.url.replace(BASE, '')}${x.failure ? ' :: ' + x.failure : ''}`)
  }
  for (const x of stalled.slice(0, 8)) {
    console.log(`      STALLED ${x.method} ${x.url.replace(BASE, '')} status=${x.status ?? 'none'} ct=${x.ct ?? 'none'}`)
  }
  for (const x of pageErr.slice(0, 4)) console.log(`      PAGEERROR: ${x.message.slice(0, 220)}`)
  return s
}

await step('root', () => page.goto(BASE + '/', { waitUntil: 'domcontentloaded', timeout: 45000 }))

if (TOKEN && (await page.locator('#token').count())) {
  await step('first-admin', async () => {
    await page.fill('#token', TOKEN)
    await page.fill('#setup-email', EMAIL)
    await page.fill('#setup-password', PASS)
    await page.click('button:has-text("Create administrator")')
    // Setup posts with fetch and stays on this document, so `networkidle`, already reached,
    // answered at once and the login step below clicked the setup form's disabled button
    // Done means the form is gone; if it never goes, the check below says so.
    await page.locator('#token').waitFor({ state: 'detached', timeout: 60000 }).catch(() => {})
  })
}
if ((await page.locator('input[type=password]').count()) > 0) {
  await step('login', async () => {
    const em = page.locator('input[type=email]').first()
    if (await em.count()) await em.fill(EMAIL)
    await page.locator('input[type=password]').first().fill(PASS)
    const btn = page.locator('button[type=submit], button:has-text("Sign in"), button:has-text("Log in")').first()
    if (await btn.count()) await btn.click()
    await page.waitForLoadState('networkidle', { timeout: 30000 }).catch(() => {})
  })
}

// AFTER SIGN-IN THE FIRST-RUN PAGE MAY NOT BE DONE. An engine with its own certificate authority
// stops /setup on an address step once the first administrator exists (a certificate download, a
// «Continue» button, then «Add a person», which opens the console). A person presses through it;
// so does the walk, finding the button and the link by role and name as
// web/src/app/pages/setup.test.tsx finds them. Walking from that page instead measured three links
// of the step and not the console (the nightly of 2026-11-12 on).
const underSetup = () => new URL(page.url()).pathname.startsWith('/setup')
if (underSetup() && !(await page.locator('#token').count())) {
  await step('first-run-address', async () => {
    const next = page.getByRole('button', { name: /continue/i }).or(page.getByRole('link', { name: /add a person/i })).first()
    for (let i = 0; i < 4 && underSetup(); i++) {
      // Either the next control shows, or setup already sent this browser on (no address step
      // applies): whichever comes first ends the wait, and a step that never shows stays under
      // /setup, which the guard below turns into exit 2.
      await Promise.race([
        next.waitFor({ timeout: 10000 }).catch(() => {}),
        page.waitForURL((u) => !u.pathname.startsWith('/setup'), { timeout: 10000 }).catch(() => {}),
      ])
      if (!underSetup()) break
      await next.click({ timeout: 5000 })
      await page.waitForTimeout(500)
    }
  })
}

// AUTHENTICATION IS ASSERTED, NOT ASSUMED — the one thing between this walk and a green that
// means nothing. Measured 2026-08-08: `task console:walk` answered
// rc=0, "4 screen(s), 0 with findings", having walked ONE route of fifty-three.
//
// THE MECHANISM, because the zero-route guard below looks like it already covers this and does
// not. `POST /v1/setup` hashes with argon2id m=64MiB,t=3,p=1 (core/auth/credential.go:112-118)
// — 162-175 ms idle, 1880 ms under contention on this three-container host. When the
// first-admin wait times out, its `.catch(() => {})` swallows it and setup is left HALF DONE;
// the login block above then asks for a password field, finds none because the page is still
// /setup, and SKIPS ITSELF in silence. Discovery below therefore runs against the SIGNED-OUT
// SHELL — which still renders a link or two, so `nav.length` is 1, not 0, and the guard passes.
//
// A route-count floor was the other candidate and is worse: a number that goes stale the day a
// screen is added or a community build ships fewer. The precondition itself is the test.
//
// THE INVERSION THIS CLOSES: in this build a SANE walk exits 1 — the honest 501 from
// /v1/m/reporting/schedules — and the blind one exited 0. The exit code was useless in both
// directions, and of the ten instruments on that list this was the only one that REWARDED the
// failure with a green. Exit 2 here, never 0 and never 1: the console was not found clean, it
// was never reached.
const stillOut = []
if (await page.locator('#token').count()) stillOut.push('the setup token field (#token)')
if (await page.locator('input[type=password]').count()) stillOut.push('a password box')
if (underSetup()) {
  console.error('console-walk: still under /setup after the sign-in and first-run steps — nothing was measured.')
  console.error(`  the page at ${page.url()} is the first-run page, not the console. Anything discovered from`)
  console.error('  here is the setup flow\'s own links. A walk that never reached the console is not a clean one.')
  await browser.close()
  process.exit(2)
}
if (stillOut.length) {
  console.error('console-walk: still UNAUTHENTICATED after the sign-in steps — nothing was measured.')
  console.error(`  the page at ${page.url()} still shows ${stillOut.join(' and ')}.`)
  console.error('  Anything discovered from here is the signed-out shell, not the console. Likely')
  console.error('  causes: a wrong or spent OLIVARES_WALK_TOKEN, or the setup POST timing out under')
  console.error('  load — argon2id costs 64 MiB and one thread, measured at 1880 ms on this host')
  console.error('  under contention. Re-run when the box is quiet, or raise the step timeout.')
  await browser.close()
  process.exit(2)
}

// The route list is DISCOVERED from the app's own navigation, never typed here: a hand
// written list goes stale the day a screen is added, and reports full coverage while
// missing it.
const links = await page.evaluate(() => {
  const seen = new Set()
  const out = []
  for (const a of document.querySelectorAll('a[href^="/"]')) {
    const h = a.getAttribute('href')
    if (!h || h.startsWith('//') || seen.has(h)) continue
    seen.add(h)
    out.push({ href: h, download: a.hasAttribute('download') })
  }
  return out
})
// A DOWNLOAD IS NOT A SCREEN. The nightly of 2026-11-12 onward took the first-run page's
// «download the certificate» link (`/v1/server/ca.crt`) for a console route, navigated to it, and
// reported the browser starting a download («Download is starting», net::ERR_ABORTED) as a
// failed screen. A link marked `download`, or one that points under /v1/ (the API, which the
// console never routes to), is asked for its status instead of being navigated to, and a
// status of 400 or more is still a finding.
const isDownload = (l) => l.download || l.href.startsWith('/v1/')
const nav = links.filter((l) => !isDownload(l)).map((l) => l.href)
const downloads = links.filter(isDownload).map((l) => l.href)
if (nav.length === 0) {
  console.error('console-walk: discovered ZERO routes — the walk measured nothing, which is not a clean run.')
  await browser.close()
  process.exit(2)
}
if (nav.length < MIN_ROUTES) {
  console.error(`console-walk: discovered ${nav.length} console route(s), fewer than the ${MIN_ROUTES} a walk must find — nothing was measured.`)
  console.error(`  the page at ${page.url()} offered: ${nav.join(' ') || '(none)'}`)
  console.error('  That is the first-run flow or a signed-out shell, not the console; the last full walk found 13.')
  await browser.close()
  process.exit(2)
}
console.log(`\nconsole-walk: ${nav.length} route(s) discovered from the app's own navigation\n`)
if (downloads.length > 0)
  console.log(
    `console-walk: ${downloads.length} download/API link(s) are checked by status, not walked as screens: ${downloads.join(' ')}\n`,
  )

for (const href of downloads) {
  let status = null
  let ct = null
  let failure = null
  try {
    // The context's own request client: same cookies and TLS settings as the page.
    const r = await ctx.request.get(BASE + href, { timeout: 15000 })
    status = r.status()
    ct = r.headers()['content-type'] ?? null
  } catch (e) {
    failure = String(e && e.message).split('\n')[0]
  }
  const ok = typeof status === 'number' && status < 400
  console.log(
    `[download${href}] GET ${status ?? 'FAILED'} content-type=${ct ?? 'none'}${failure ? ` :: ${failure}` : ''} (not navigated: a download is not a screen)${ok ? '' : ' <-- REVIEW'}`,
  )
  if (!ok)
    findings.push({
      name: `download${href}`,
      url: BASE + href,
      streaming: false,
      navError: null,
      conErr: [],
      pageErr: [],
      gated: [],
      stalled: [],
      badReq: [{ url: BASE + href, method: 'GET', status: status ?? 'FAILED', failure }],
    })
}

for (const href of nav) {
  await step(`route${href}`, () => page.goto(BASE + href, { waitUntil: 'domcontentloaded', timeout: 40000 }))
  await page.screenshot({ path: `${OUT}/route-${href.replace(/[^a-z0-9]+/gi, '_')}.png`, fullPage: true }).catch(() => {})
}

writeFileSync(`${OUT}/report.json`, JSON.stringify({ base: BASE, findings, all }, null, 2))
const bad = findings.filter(isBad)
const gatedTotal = findings.reduce((n, f) => n + (f.gated?.length ?? 0), 0)
console.log(`\nconsole-walk: ${findings.length} screen(s), ${bad.length} with findings. Artifacts in ${OUT}`)
// What is gated is ALWAYS SAID, even when the walk comes out clean: a silenced 501 without
// mentioning it would be the same class of lie as counting it as a defect, only in the
// comfortable direction. And if the derivation could not read the tree, or there are gates whose base could not
// be derived, it is named here — the walk does not pretend to know what it could not look at.
if (gatedTotal > 0 || GATES.noBase.length > 0 || GATES.noRoutes.length > 0 || !GATES.wasRead) {
  console.log(
    `console-walk: ${gatedTotal} 501 response(s) on routes the console DECLARES gated ` +
      `(${GATES.routes.length} ROUTE(s) derived from web/src/features/*/api.ts) — these are not findings.`,
  )
  if (!GATES.wasRead)
    console.log(
      '  ⚠ COULD NOT read web/src/features: every 501 counts as a FINDING to fail safely.',
    )
  for (const f of GATES.noBase)
    console.log(`  ⚠ ${f} checks for 501 but declares no literal BASE: its 501 responses still count as findings.`)
  for (const f of GATES.noRoutes)
    console.log(`  ⚠ ${f} declares BASE but builds no literal routes from it: its module is NOT treated as gated.`)
}
for (const f of bad) {
  const why = [
    ...f.badReq.map((r) => `${r.status} ${r.url.replace(BASE, '')}`),
    ...f.stalled.map((r) => `STALLED ${r.url.replace(BASE, '')}`),
    ...(f.navError ? [`NAV ${f.navError.split('\n')[0]}`] : []),
    ...(f.pageErr.length ? [`${f.pageErr.length} page error(s)`] : []),
    ...(f.conErr.length && !f.badReq.length ? [`${f.conErr.length} console error(s)`] : []),
  ]
  console.log(`  ${f.name}: ${why.join(', ') || '-'}`)
}
await browser.close()
process.exit(bad.length ? 1 : 0)
