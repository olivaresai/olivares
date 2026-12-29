// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SESSION WORK SURFACE, from a keyboard, in a real browser, against a live
// `--seed-demo` engine. Nothing here is intercepted.
//
// ⛔ IT CARRIES THE DEMO GUARD the other live specs carry, for their measured reason.
//    `scripts/web-e2e.sh`
//    puts every spec that does not fill `#token` on ONE shared engine that nothing sets
//    up, so a spec signing in as `demo@olivares.local` finds no password box, signs
//    nobody in, and then grades the LOGIN PAGE while reporting every route green. The
//    `DEMO_TENANT` guard turns that silent pass into a visible skip, and
//    `scripts/web-e2e-demo.sh` is where this spec actually runs.
//
// ⛔ WHAT IT ASSERTS THAT A UNIT TEST CANNOT, and each was a real hole before it:
//    · a COLD deep link — a browser that has never loaded this console opening a URL
//      that names one session, and the reload/Back/Forward round trip after it. jsdom
//      has no history stack worth the name and no second page load at all;
//    · the three panes side by side at 1280 px and one at a time below it, which is a
//      LAYOUT fact and jsdom has no layout;
//    · that the rail is ONE tab stop in a real tab order, and that `⌘K` hands focus
//      back to the launcher it was opened from — a focus contract the DOM only has in
//      a browser.
import { expect, test, type Page } from './demo-estate'
import AxeBuilder from '@axe-core/playwright'
import { mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { openWorkingFold, showFinished } from './open-working-fold'
import { expectSessionDialogBounds } from './session-dialog-bounds'
import { sessionToken } from './live-session'

const demoTenant = process.env.DEMO_TENANT ?? ''
const captureDir = process.env.CAPTURE_DIR ?? ''
const EMAIL = 'demo@olivares.local'
const PASSWORD = 'olivares-demo-estate'

/** The eleven the console ships; `lint:i18n` proves the resources exist for each. */
const LANGUAGES = [
  'en',
  'es',
  'de',
  'fr',
  'it',
  'ja',
  'ko',
  'ru',
  'zh',
  'uk',
  'pt',
] as const

async function signIn(page: Page) {
  await page.goto('/login')
  await expect(
    page.locator('input[type=password]'),
    'the login form must be present — without it nothing below measures a screen',
  ).toHaveCount(1)
  await page.locator('input[type=email]').first().fill(EMAIL)
  await page.locator('input[type=password]').first().fill(PASSWORD)
  await page.locator('button[type=submit]').first().click()
  await page.waitForURL((url) => !url.pathname.startsWith('/login'), {
    timeout: 20_000,
  })
  // The console is drawn, its own navigation after the sign-in done: a goto made while it
  // still moves is aborted (net::ERR_ABORTED, Community run).
  await expect(page.locator('#main-content')).toBeVisible({ timeout: 20_000 })
}

/** Set the two persisted preferences BEFORE the first document of this origin. */
async function prefer(page: Page, theme: 'dark' | 'light', lang: string) {
  await page.context().addInitScript(
    ([t, l]) => {
      try {
        window.localStorage.setItem('olivares.theme', t)
        window.localStorage.setItem('olivares.lang', l)
      } catch {
        /* private mode: the run then measures the defaults, and says so */
      }
    },
    [theme, lang],
  )
}

/** A seeded session that made tool calls (cmd/olivares/seed). */
const SEEDED_WITH_CALLS = 'Reconcile the invoice export with the billing ledger'

/** The address of a row the rail is showing: the first one, or the one `name` names. */
async function firstRowAddress(page: Page, name = ''): Promise<string> {
  const row = page.getByTestId('rail-row').filter({ hasText: name }).first()
  await expect(row).toBeVisible()
  const address = await row.getAttribute('data-address')
  expect(address, 'every rail row carries the address it opens').toBeTruthy()
  return address as string
}

/** The address of the first row that is none of `these`. */
async function otherRowAddress(page: Page, these: string[]): Promise<string> {
  let other: string | undefined
  await expect
    .poll(
      async () => {
        const addresses = await page
          .getByTestId('rail-row')
          .evaluateAll((rows) =>
            rows.map((row) => row.getAttribute('data-address') ?? ''),
          )
        other = addresses.find((a) => a && !these.includes(a))
        return other
      },
      { message: 'the demo estate has another session' },
    )
    .toBeTruthy()
  return other as string
}

/** What the URL says the surface is showing. */
function addressInUrl(page: Page): string | null {
  return new URL(page.url()).searchParams.get('session')
}

/**
 * Wait until the shell launcher has decided what it is. It renders nothing but the
 * scope line while the provider-profile plane is still answering — deliberately, so a
 * deployment with no profile never paints a field it is about to remove — and a test
 * that read `count()` during that window saw a field that then vanished under it. That
 * is exactly how the first run of this spec failed.
 */
async function launcherSettled(page: Page) {
  await page.getByTestId('work-composer').waitFor()
  await page
    .locator(
      '[data-testid="launcher-input"], [data-testid="launcher-add-provider"], [data-testid="launcher-blocked"], [data-testid="composer-send"]',
    )
    .first()
    .waitFor()
}

test.describe('the work surface', () => {
  // ⛔ THE DEFAULT 30 s IS NOT ENOUGH FOR THESE, and the first run proved it rather
  //    than suggesting it: signing in, then opening a SECOND browser context that boots
  //    the console from cold, then reloading it, is three full application loads in one
  //    case. Raising the budget is the honest fix; making the assertions weaker would
  //    have hidden exactly what this spec exists to measure.
  test.setTimeout(120_000)

  test.beforeEach(() => {
    test.skip(
      !demoTenant,
      'DEMO_TENANT not set — run this through scripts/web-e2e-demo.sh',
    )
  })

  test('a session is ADDRESSABLE: cold deep link, reload, Back, Forward', async ({
    page,
  }) => {
    await prefer(page, 'dark', 'en')
    await signIn(page)
    await page.goto('/sessions')
    await openWorkingFold(page)
    // Named, not the first one: which row is first changes as the seeded sessions finish, and
    // the fixture's own session made no tool call, so it has no activity to open.
    await showFinished(page)
    const first = await firstRowAddress(page, SEEDED_WITH_CALLS)

    // COLD: a context that has never seen this URL opens it and lands on the session.
    const cold = await page
      .context()
      .browser()!
      .newContext({
        baseURL: new URL(page.url()).origin,
        colorScheme: 'dark',
        // 1600 px ON PURPOSE: below `xl` the rail is behind the pane switcher, and a
        // deep link that names another pane would hide the rows this case goes on to
        // click. The widths themselves are the next test's subject.
        viewport: { width: 1600, height: 1000 },
        storageState: await page.context().storageState(),
      })
    const fresh = await cold.newPage()
    const deepLink = `/sessions?session=${encodeURIComponent(first)}&pane=context&evidence=activity`
    await fresh.goto(deepLink)
    await expect(fresh.getByTestId('session-context')).toBeVisible()
    expect(addressInUrl(fresh)).toBe(first)
    await expect(fresh.getByTestId('context-toggle')).toHaveAttribute(
      'aria-pressed',
      'true',
    )
    await expect(fresh.getByTestId('evidence-toggle-activity')).toHaveAttribute(
      'aria-expanded',
      'true',
    )

    // RELOAD: the state is in the URL, so it survives a new document.
    await fresh.reload()
    await expect(fresh.getByTestId('session-context')).toBeVisible()
    expect(addressInUrl(fresh)).toBe(first)
    await expect(fresh.getByTestId('context-toggle')).toHaveAttribute(
      'aria-pressed',
      'true',
    )

    // BACK and FORWARD: a session is a PLACE, so each one is its own history entry.
    const second = await (async () => {
      // The list is a page of its own (c4fb84d2): Back to Sessions, in words at every
      // width, returns to it, and the other session opens in its place.
      await fresh.getByTestId('pane-button-rail').first().click()
      const rows = fresh.getByTestId('rail-row')
      await expect(rows.first()).toBeVisible()
      const address = await otherRowAddress(fresh, [first])
      await fresh.locator(`[data-address="${address}"]`).click()
      return address
    })()
    await expect(fresh).toHaveURL(new RegExp(encodeURIComponent(second)))

    await fresh.goBack()
    await expect(fresh).toHaveURL(new RegExp(encodeURIComponent(first)))
    await fresh.goForward()
    await expect(fresh).toHaveURL(new RegExp(encodeURIComponent(second)))
    await cold.close()
  })

  // S2: the surface reaches the status bar; what a higher edition adds is in More.
  test('the surface ends where the status bar starts: no strip between them', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await prefer(page, 'dark', 'en')
    await signIn(page)
    await page.goto('/sessions')
    const surface = page.getByTestId('work-surface').filter({ visible: true })
    await expect(surface).toHaveCount(1)
    await expect(page.locator('[data-slot="business-rows"]')).toHaveCount(0)
    const box = (await surface.boundingBox())!
    const bar = (await page.locator('[data-slot="status-bar"]').boundingBox())!
    expect(Math.round(box.y + box.height)).toBe(Math.round(bar.y))
  })

  // V7: the screen's verb is the bar's one filled control, in words, not its smallest icon.
  test("New session is the Sessions bar's one filled, labeled action", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await prefer(page, 'dark', 'en')
    await signIn(page)
    await page.goto('/sessions')
    const bar = page.locator('[data-slot="topbar"]').filter({ visible: true })
    const start = bar.getByRole('button', { name: 'New session', exact: true })
    await expect(start).toHaveCount(1)
    await expect(start).toHaveText('New session')
    await expect(
      bar.locator('button.bg-accent').filter({ visible: true }),
    ).toHaveCount(1)
  })

  // S7: on a thread the place's pages leave the bar; the list keeps them.
  test("a thread owns the bar: the place's pages step aside while a session is open", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await prefer(page, 'dark', 'en')
    await signIn(page)
    await page.goto('/sessions')
    const pages = page.locator('[data-slot="destination-sections"]')
    await expect(pages).toHaveCount(1)
    const first = await firstRowAddress(page)
    await page.goto(`/sessions?session=${encodeURIComponent(first)}`)
    await expect(page.getByTestId('session-narrative')).toBeVisible()
    await expect(pages).toHaveCount(0)
  })

  //a dialog that names no width of its own is 560 px wide where the window allows
  // and the window less 32 px on a phone, every control inside it: the thread's «In a
  // terminal», at 1440 and 390 px, light and dark.
  for (const theme of ['light', 'dark'] as const)
    test(`a dialog is 560 px wide at 1440 px and the window less 32 px at 390 px, its controls inside it (${theme})`, async ({
      page,
    }) => {
      await prefer(page, theme, 'en')
      await signIn(page)
      // The terminal action requires a run; a recent observed session may have none.
      const run = process.env.E2E_CAPTURE_RUN_REF
      expect(
        run,
        'the fixture harness must supply a running session reference',
      ).toBeTruthy()
      const thread = `/sessions?session=${encodeURIComponent(`run:${run}`)}&pane=narrative`
      for (const [width, height] of [
        [1440, 900],
        [390, 844],
      ] as const) {
        await page.setViewportSize({ width, height })
        await page.goto(thread)
        await page.getByTestId('narrative-menu').click()
        await page.getByRole('menuitem', { name: 'In a terminal' }).click()
        const dialog = page.getByTestId('narrative-cli')
        await expect(dialog).toBeVisible()
        // The dialog opens from 98 % of its size: read it once it has settled.
        await expect
          .poll(async () => Math.round((await dialog.boundingBox())!.width))
          .toBe(width >= 592 ? 560 : width - 32)
        const box = (await dialog.boundingBox())!
        expect(
          box.x,
          `${width} px: the dialog starts inside the window`,
        ).toBeGreaterThanOrEqual(0)
        expect(
          box.x + box.width,
          `${width} px: it ends inside the window`,
        ).toBeLessThanOrEqual(width)
        expect(
          box.y + box.height,
          `${width} px: its foot is in the window`,
        ).toBeLessThanOrEqual(height)
        await expectSessionDialogBounds(page)
        if (captureDir) {
          mkdirSync(captureDir, { recursive: true })
          await page.screenshot({
            path: join(captureDir, `session-dialog-${width}-${theme}.png`),
          })
        }
        await page.keyboard.press('Escape')
        await expect(dialog).toBeHidden()
      }
    })

  test('the front door opens the CARD, not the room', async ({ page }) => {
    // A review named this the single largest gap the front door left. A work row on the
    // home screen now carries the address of the one session it tells.
    await prefer(page, 'dark', 'en')
    await signIn(page)
    await page.goto('/now')
    // A live session is a Running row on Overview and an ended one a Recent row.
    const row = page.getByTestId('home-recent-row').first()
    await expect(row).toBeVisible()
    const href = await row.getAttribute('href')
    expect(href, 'the row addresses ONE session').toMatch(
      /\/sessions\?session=/,
    )
    await row.click()
    await expect(page.getByTestId('session-narrative')).toBeVisible()
    expect(addressInUrl(page)).toBeTruthy()
  })

  for (const theme of ['dark', 'light'] as const) {
    test(`the thread and Details side by side from 1120 px, one in front below it (${theme})`, async ({
      page,
    }) => {
      await prefer(page, theme, 'en')
      await signIn(page)
      await page.setViewportSize({ width: 1600, height: 1000 })
      await page.goto('/sessions')
      await openWorkingFold(page)
      // The list is a page of its own (c4fb84d2): a session opens in its place.
      const address = await firstRowAddress(page)
      await page.goto(`/sessions?session=${encodeURIComponent(address)}`)
      await expect(page.getByTestId('work-surface')).toBeVisible()

      // THE LAYOUT CLAIM, measured rather than asserted from a class: Details is open by
      // default, so the thread and Details are on screen side by side rather than stacked,
      // the list is not a column beside them, and the thread keeps its 760 px.
      const rail = page.locator('#work-pane-rail')
      const narrative = page.locator('#work-pane-narrative')
      const context = page.locator('#work-pane-context')
      await expect(narrative).toBeVisible()
      await expect(context).toBeVisible()
      await expect(rail).toHaveCount(0)
      const boxes = await Promise.all(
        [narrative, context].map((p) => p.boundingBox()),
      )
      expect(boxes.every(Boolean)).toBe(true)
      expect(boxes[0]!.x).toBeLessThan(boxes[1]!.x)
      expect(boxes[0]!.width).toBeGreaterThanOrEqual(760)
      // Same row: a two-pane surface that wrapped would be two stacked panes.
      expect(Math.abs(boxes[0]!.y - boxes[1]!.y)).toBeLessThan(4)

      // …below 1120 px the thread stays and Details opens as a sheet over it (the Details
      // icon); closing it leaves the thread where it was…
      await page.setViewportSize({ width: 1024, height: 900 })
      await expect(narrative).toBeVisible()
      await expect(context).toBeHidden()
      await expect(
        page.getByRole('link', { name: 'Back to Sessions' }),
      ).toBeVisible()
      await page.getByTestId('context-toggle').click()
      const sheet = page.getByRole('dialog', { name: 'Session details' })
      await expect(sheet).toBeVisible()
      await page.keyboard.press('Escape')
      await expect(sheet).toBeHidden()
      await expect(page.getByTestId('context-toggle')).toBeFocused()
      await expect(narrative).toBeVisible()
      // …and BELOW 761 px exactly one is in front, with the way back that chooses it.
      await page.setViewportSize({ width: 600, height: 900 })
      await expect(narrative).toBeVisible()
      await page.getByTestId('pane-button-rail').click()
      await expect(page.locator('#work-pane-rail')).toBeVisible()
      await expect(narrative).toBeHidden()
      // The choice is in the address, so it is shareable from a laptop too.
      expect(new URL(page.url()).searchParams.get('pane')).toBe('rail')
    })
  }

  test('the rail is ONE tab stop, arrows move, Enter opens', async ({
    page,
  }) => {
    await prefer(page, 'dark', 'en')
    await signIn(page)
    await page.setViewportSize({ width: 1600, height: 1000 })
    await page.goto('/sessions')
    await openWorkingFold(page)
    await expect(page.getByTestId('work-rail')).toBeVisible()
    await showFinished(page)

    const rows = page.getByTestId('rail-row')
    await expect(rows.nth(1)).toBeVisible()
    await rows.first().focus()
    const before = addressInUrl(page)

    await page.keyboard.press('ArrowDown')
    // MOVING IS NOT CHOOSING: on this screen a navigation is a request, so walking
    // the rail must not fire one per keystroke.
    expect(addressInUrl(page)).toBe(before)
    const focusedAddress = await page.evaluate(() =>
      document.activeElement?.getAttribute('data-address'),
    )
    expect(focusedAddress).toBe(await rows.nth(1).getAttribute('data-address'))

    await page.keyboard.press('Enter')
    await expect(page).toHaveURL(
      new RegExp(encodeURIComponent(focusedAddress as string)),
    )
    // The list is a page of its own (c4fb84d2): the session opens in its place, and Back to
    // Sessions returns to the list with that session's row as its tab stop.
    await page.getByTestId('pane-button-rail').first().click()
    await expect(page.getByTestId('work-rail')).toBeVisible()

    // ONE TAB STOP FOR THE WHOLE RAIL — measured on the row the component actually
    // made its tab stop, which is the correction two failed runs taught. The rail is a
    // roving-tabindex listbox: exactly ONE row is tabbable at a time, and it is not
    // necessarily the first — after opening a session it is that session's row.
    // Focusing a DIFFERENT row by DOM and tabbing from it lands on the roving row,
    // still inside the rail, and the assertion then measured a state the test had
    // created rather than the contract.
    const tabbable = page.locator('[data-testid="rail-row"][tabindex="0"]')
    await expect(
      tabbable,
      'exactly one row carries the rail tab stop',
    ).toHaveCount(1)
    await tabbable.focus()
    await page.keyboard.press('Tab')
    const stillInRail = await page.evaluate(
      () => !!document.activeElement?.closest('[data-testid="work-rail"]'),
    )
    expect(stillInRail).toBe(false)
  })

  test('`]` and `[` move between panes, and the URL follows', async ({
    page,
  }) => {
    await prefer(page, 'dark', 'en')
    await signIn(page)
    await page.setViewportSize({ width: 1024, height: 900 })
    await page.goto('/sessions')
    await openWorkingFold(page)
    await expect(page.getByTestId('work-surface')).toBeVisible()
    const pane = () => new URL(page.url()).searchParams.get('pane')

    await page.keyboard.press(']')
    await expect.poll(pane).toBe('narrative')
    // The pane in front may put focus in its field (the launcher's), and a key typed into a
    // field is the person's text, never a command: leave the field first, as a person would.
    await page.evaluate(() =>
      (document.activeElement as HTMLElement | null)?.blur(),
    )
    await page.keyboard.press('[')
    await expect.poll(pane).toBe('rail')
  })

  test('previous-session chord and numbered palette rows', async ({ page }) => {
    await prefer(page, 'dark', 'en')
    await signIn(page)
    await page.goto('/sessions')
    await openWorkingFold(page)
    await expect(page.getByTestId('work-rail')).toBeVisible()
    await page.keyboard.press('ControlOrMeta+k')
    const dialog = page.getByRole('dialog')
    const recent = dialog.locator('[data-value^="recent-session:"]')
    await expect(recent.nth(1)).toBeVisible()
    const first = (await recent.nth(0).getAttribute('data-value'))!
      .split(' ')[0]
      .slice('recent-session:'.length)
    const second = (await recent.nth(1).getAttribute('data-value'))!
      .split(' ')[0]
      .slice('recent-session:'.length)
    await dialog.getByRole('combobox').fill('1')
    await expect(dialog).toBeVisible()
    await expect(dialog.getByRole('combobox')).toHaveValue('1')
    await dialog.getByRole('combobox').fill('')
    await dialog.getByRole('combobox').press('Tab')
    await expect(dialog.getByRole('listbox')).toBeFocused()
    await page.keyboard.press('1')
    await expect(dialog).toBeHidden()
    await expect(page).toHaveURL(
      (url) => url.searchParams.get('session') === first,
    )
    await page.keyboard.press('ControlOrMeta+k')
    await dialog.getByRole('combobox').press('Tab')
    await page.keyboard.press('2')
    await expect(page).toHaveURL(
      (url) => url.searchParams.get('session') === second,
    )
    await page.keyboard.press('ControlOrMeta+Shift+Enter')
    await expect(page).toHaveURL(
      (url) => url.searchParams.get('session') === first,
    )
    await page.keyboard.press('ControlOrMeta+Shift+Enter')
    await expect(page).toHaveURL(
      (url) => url.searchParams.get('session') === second,
    )
    await page.keyboard.press('ControlOrMeta+k')
    const axe = await new AxeBuilder({ page })
      .include('[role="dialog"]')
      .analyze()
    expect(axe.violations).toEqual([])
    await page.screenshot({ path: 'playwright-report/session-shortcuts.png' })
  })

  test('the palette keeps focus while open and RETURNS it to the list filter', async ({
    page,
  }) => {
    await prefer(page, 'dark', 'en')
    await signIn(page)
    await page.goto('/sessions')
    await openWorkingFold(page)
    const field = page.getByTestId('rail-filter')
    await expect(field).toBeVisible()

    await field.focus()
    await page.keyboard.press('ControlOrMeta+k')
    const dialog = page.getByRole('dialog')
    await expect(dialog).toBeVisible()
    // KEEPS FOCUS WHILE OPEN: focus is inside the dialog, not left on the page behind.
    const insideDialog = await page.evaluate(
      () => !!document.activeElement?.closest('[role="dialog"]'),
    )
    expect(insideDialog).toBe(true)

    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    // …AND RETURNS IT. The measured failure this contract exists for is focus landing
    // on <body>, where the next Tab starts the page again from the top.
    await expect(field).toBeFocused()
  })

  test('`/` goes to the launcher from anywhere, and never while typing', async ({
    page,
  }) => {
    await prefer(page, 'dark', 'en')
    await signIn(page)
    const run = process.env.E2E_CAPTURE_RUN_REF
    expect(
      run,
      'the fixture harness must supply a running session reference',
    ).toBeTruthy()
    await page.goto(`/sessions?session=run:${run}&pane=narrative`)
    await launcherSettled(page)
    const field = page.getByTestId('launcher-input')
    await expect(field).toBeVisible()
    // The list is a page of its own (c4fb84d2): beside an open session there is the work
    // surface, no rail. `/` comes from anywhere, so from no field: the composer takes the
    // focus once when the session opens, and leaving it is what a person does first.
    await page.getByTestId('work-surface').waitFor()
    await expect(field).toBeFocused()
    await page.evaluate(() =>
      (document.activeElement as HTMLElement | null)?.blur(),
    )
    await page.keyboard.press('/')
    await expect(field).toBeFocused()

    // A `/` typed INTO a field is a slash.
    await page.keyboard.type('a/b')
    await expect(field).toHaveValue('a/b')
  })

  test('the help page prints the table the console resolves', async ({
    page,
  }) => {
    await prefer(page, 'dark', 'en')
    await signIn(page)
    await page.goto('/sessions')
    await openWorkingFold(page)
    await page.getByTestId('work-surface').waitFor()
    // `?` comes from no field: a click on the page can land in one (the launcher sits where
    // the viewport's middle may be), so focus is left, as a person does first.
    await page.evaluate(() =>
      (document.activeElement as HTMLElement | null)?.blur(),
    )
    await page.keyboard.press('?')
    const dialog = page.getByRole('dialog')
    await expect(dialog).toBeVisible()
    for (const command of [
      'palette.open',
      'launcher.focus',
      'rail.pin',
      'surface.nextPane',
    ])
      await expect(page.getByTestId(`keybinding-${command}`)).toBeVisible()
    // An invalid rule is reported rather than fatal; the shipped table has none, so
    // the notice must be absent — which is what makes it mean something when it is not.
    await expect(page.getByTestId('keybinding-problems')).toHaveCount(0)
  })

  for (const lang of LANGUAGES) {
    test(`the surface renders in ${lang} with no raw key`, async ({ page }) => {
      // A missing key falls back to the RAW KEY, and the only place that is visible is
      // a running console. The probe walks the whole body, as the first-screens probe does.
      await prefer(page, 'dark', lang)
      await signIn(page)
      await page.setViewportSize({ width: 1600, height: 1000 })
      await page.goto('/sessions')
      await openWorkingFold(page)
      await expect(page.getByTestId('work-surface')).toBeVisible()
      const text = (await page.locator('body').innerText()) ?? ''
      const raw = text.match(
        /\b(rail|surface|narrative|evidence|context|launcher|scope|keys)\.[a-zA-Z.]+\b/g,
      )
      expect(raw ?? [], `raw i18n keys on screen in ${lang}`).toEqual([])
    })
  }
})

test.describe('URL view and panel history', () => {
  test.setTimeout(120_000)
  test.beforeEach(async ({ page }) => {
    test.skip(!demoTenant, 'DEMO_TENANT not set — run against the demo engine')
    await prefer(page, 'dark', 'en')
    await signIn(page)
  })

  for (const view of ['table', 'workspaces', 'profiles'] as const) {
    test(`${view}: cold URL, reload, Back and Forward`, async ({ page }) => {
      await page.goto(`/sessions?tab=${view}`)
      const heading = {
        table: 'Table',
        workspaces: 'Workspaces',
        profiles: 'Provider profiles',
      }[view]
      const assertView = () =>
        expect(
          page.getByRole('heading', { name: heading, exact: true }),
        ).toBeVisible()
      await assertView()
      await page.reload()
      await assertView()
      await page.getByTestId('sessions-view-back').click()
      await expect(page.getByTestId('sessions-list-menu')).toBeVisible()
      await page.goBack()
      await assertView()
      await page.goForward()
      await expect(page.getByTestId('sessions-list-menu')).toBeVisible()
    })
  }

  for (const panel of ['context', 'changes', 'files'] as const) {
    test(`${panel}: cold URL, reload, Back returns to the first panel, Forward restores`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: 390, height: 844 })
      // The session the case moves to works in a folder: Changes and Files are a launched
      // session's in a folder, and which rows the rail shows first depends on what the specs
      // before this one launched and left. The one it starts from is any other session.
      const runs = await page.request.get('/v1/m/sessions/runs', {
        headers: {
          Authorization: `Bearer ${await sessionToken(page)}`,
          'X-Olivares-Tenant': demoTenant,
        },
      })
      expect(runs.ok(), await runs.text()).toBe(true)
      const inFolder = (
        (await runs.json()) as {
          items: {
            run_ref: string
            live_ref?: string
            workspace_ref?: string
            state?: string
          }[]
        }
      ).items.find((r) => r.workspace_ref && r.state !== 'cleaned')
      expect(inFolder, 'the demo estate has a session in a folder').toBeTruthy()
      const second = `run:${inFolder!.run_ref}`
      await page.goto('/sessions')
      await openWorkingFold(page)
      await expect(page.getByTestId('rail-row').first()).toBeVisible()
      await showFinished(page)
      const first = await otherRowAddress(page, [
        second,
        `live:${inFolder!.live_ref ?? ''}`,
      ])
      // With no panel in the address a session opens on its own first panel: what it
      // changed, else what its tool is doing, else its details (session-context-pane.tsx).
      // Back returns to that one, whichever it is for this session.
      const checked = page
        .getByRole('radiogroup', { name: 'Panels' })
        .getByRole('radio', { checked: true })
      await page.goto(
        `/sessions?session=${encodeURIComponent(first)}&pane=context`,
      )
      await expect(checked).toHaveCount(1)
      const firstPanel = (await checked.textContent()) ?? ''
      expect(firstPanel).not.toBe('')
      await page.goto(
        `/sessions?session=${encodeURIComponent(second)}&pane=context&panel=${panel}`,
      )
      const choice = page.getByRole('radio', {
        name: {
          context: 'Details',
          // The Changes tab carries the file count when the folder changed.
          changes: /^Changes( \d+\+?)?$/,
          files: 'Files',
        }[panel],
        exact: true,
      })
      await expect(choice).toHaveAttribute('aria-checked', 'true')
      await page.reload()
      await expect(choice).toHaveAttribute('aria-checked', 'true')
      await page.goBack()
      await expect(checked).toHaveText(firstPanel)
      await page.goForward()
      await expect(choice).toHaveAttribute('aria-checked', 'true')
    })
  }
})

test.describe('running thread and Context capture matrix', () => {
  test.setTimeout(120_000)
  for (const theme of ['dark', 'light'] as const) {
    for (const width of [1280, 390]) {
      test(`${theme}, ${width}px: running thread and Context`, async ({
        page,
      }) => {
        const run = process.env.E2E_CAPTURE_RUN_REF
        const captures = process.env.E2E_SESSIONS_CAPTURES
        test.skip(
          !demoTenant || !run || !captures,
          'capture harness must supply a running run and evidence directory',
        )
        await prefer(page, theme, 'en')
        await page.setViewportSize({ width, height: 900 })
        await signIn(page)
        await page.goto(
          `/sessions?session=${encodeURIComponent(`run:${run}`)}&pane=narrative`,
        )
        await expect(page.getByTestId('session-narrative')).toBeVisible()
        await expect
          .poll(() =>
            page
              .locator('html')
              .evaluate((el) => el.classList.contains('dark')),
          )
          .toBe(theme === 'dark')
        await expect(
          page
            .getByTestId('session-conversation')
            .locator('[data-kind="operator"]')
            .first(),
        ).toContainText('Look up the readme')
        await expect(page.getByTestId('work-composer')).toHaveAttribute(
          'data-attached',
          'true',
        )
        await expect(
          page
            .getByTestId('session-conversation')
            .locator('[data-kind="assistant"]')
            .first(),
        ).toContainText(/look that up/i)
        expect(
          (
            await new AxeBuilder({ page })
              .include('#work-pane-narrative')
              .analyze()
          ).violations,
        ).toEqual([])
        mkdirSync(captures!, { recursive: true })
        await page.screenshot({
          path: join(captures!, `${width}-${theme}-thread.png`),
        })
        if (width === 390) {
          await page.getByTestId('narrative-menu').click()
          await page
            .getByRole('menuitem', { name: 'Details', exact: true })
            .click()
        }
        // From 1120 px Details is open beside the thread by default; on a phone the
        // menu opened it as a sheet.
        await expect(page.getByTestId('session-context')).toBeVisible()
        await expect(
          page.getByRole('radio', { name: 'Details', exact: true }),
        ).toHaveAttribute('aria-checked', 'true')
        expect(
          (
            await new AxeBuilder({ page })
              .include('#work-pane-context')
              .analyze()
          ).violations,
        ).toEqual([])
        await page.screenshot({
          path: join(captures!, `${width}-${theme}-context.png`),
        })
      })
    }
  }
})

test('Files reads and saves the actual worktree and retires its draft on a cached session switch', async ({
  page,
}) => {
  test.setTimeout(120_000)
  const run = process.env.E2E_WORKTREE_RUN_REF
  const scope = process.env.E2E_WORKTREE_SCOPE_REF
  test.skip(
    !demoTenant || !run || !scope,
    'the fixture harness must supply a governed worktree scope',
  )
  await prefer(page, 'dark', 'en')
  await page.setViewportSize({ width: 1600, height: 1000 })
  await signIn(page)
  const listing = page.waitForResponse(
    (response) =>
      response.request().method() === 'GET' &&
      new URL(response.url()).pathname ===
        `/v1/m/sessions/workspaces/${scope}/files`,
  )
  await page.goto(`/sessions?session=run:${run}&pane=context&panel=files`)
  expect((await listing).ok()).toBe(true)
  await page.getByText('README.md', { exact: true }).click()
  expect(new URL(page.url()).searchParams.get('file')).toBe('README.md')
  expect(new URL(page.url()).searchParams.get('session')).toBe(`run:${run}`)
  expect(new URL(page.url()).searchParams.get('panel')).toBe('files')
  await page.reload()
  await expect(
    page.getByRole('button', { name: 'Source', exact: true }),
  ).toBeVisible()
  await page.getByRole('button', { name: 'root', exact: true }).click()
  await expect(page.getByText('Select a file to view or edit.')).toBeVisible()
  expect(new URL(page.url()).searchParams.has('file')).toBe(false)
  expect(new URL(page.url()).searchParams.get('session')).toBe(`run:${run}`)
  expect(new URL(page.url()).searchParams.get('panel')).toBe('files')
  await page.goBack()
  await expect(
    page.getByRole('button', { name: 'Source', exact: true }),
  ).toBeVisible()
  expect(new URL(page.url()).searchParams.get('file')).toBe('README.md')
  await page.getByRole('button', { name: 'Source', exact: true }).click()
  const editor = page.locator('#work-pane-context .cm-content')
  await expect(editor).toContainText('Labelled worktree folder')
  await page.getByRole('button', { name: 'Edit', exact: true }).click()
  await editor.fill('# Saved only in the worktree')
  const saved = page.waitForResponse(
    (response) =>
      response.request().method() === 'PUT' &&
      new URL(response.url()).pathname ===
        `/v1/m/sessions/workspaces/${scope}/files/raw`,
  )
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  expect((await saved).ok()).toBe(true)
  await page.getByRole('button', { name: 'Edit', exact: true }).click()
  await editor.fill('# Unsaved draft from the worktree')
  await page
    .getByTestId('rail-row')
    .filter({ hasText: 'labelled-local-running-session' })
    .click()
  await page.getByRole('radio', { name: 'Files', exact: true }).click()
  await expect(
    page.getByRole('button', { name: 'Save', exact: true }),
  ).toHaveCount(0)
  await page.getByText('README.md', { exact: true }).click()
  await page.getByRole('button', { name: 'Source', exact: true }).click()
  await expect(editor).toContainText('Labelled local session')
  await expect(editor).not.toContainText('Saved only in the worktree')
  await expect(editor).not.toContainText('Unsaved draft from the worktree')
})
