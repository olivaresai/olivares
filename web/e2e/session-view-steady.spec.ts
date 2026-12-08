// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SESSION VIEW HOLDS STILL WHILE A TURN RUNS, against a live engine whose Claude Code is the
// fixture driver in live mode (scripts/e2e-session-conversation.sh with E2E_LIVE_FIXTURE=1): each
// turn streams its thought and reply over a few seconds, and its command asks through the engine's
// hook, so the seeded session (Supervised) waits on a real approval. No response is changed; the
// loading test only delays the session's own read, so its loading frames are seen.
//
//   E2E_LIVE_FIXTURE=1 E2E_SPECS=e2e/session-view-steady.spec.ts bash scripts/e2e-session-conversation.sh
import { expect, test, type Locator, type Page } from '@playwright/test'

const demoTenant = process.env.DEMO_TENANT ?? ''
const runRef = process.env.E2E_CAPTURE_RUN_REF ?? ''
const live = process.env.E2E_LIVE_FIXTURE === '1'
const EMAIL = 'demo@olivares.local'
const PASSWORD = 'olivares-demo-estate'

async function signIn(page: Page) {
  await page.addInitScript(() => {
    try {
      window.localStorage.setItem('olivares.theme', 'dark')
      window.localStorage.setItem('olivares.lang', 'en')
    } catch {
      /* private mode */
    }
  })
  await page.goto('/login')
  await page.locator('input[type=email]').first().fill(EMAIL)
  await page.locator('input[type=password]').first().fill(PASSWORD)
  await page.locator('button[type=submit]').first().click()
  await page.waitForURL((url) => !url.pathname.startsWith('/login'), {
    timeout: 20_000,
  })
}

async function openSession(page: Page) {
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto(`/sessions?session=run:${runRef}&pane=narrative`)
  const composer = page.getByTestId('work-composer')
  await expect(composer).toHaveAttribute('data-attached', 'true', {
    timeout: 30_000,
  })
  await expect(page.getByTestId('launcher-input')).toBeEnabled({
    timeout: 30_000,
  })
  return composer
}

/** Where a control sits in the composer, to the pixel. */
async function leftOf(composer: Locator, control: Locator): Promise<number> {
  const [c, b] = await Promise.all([
    composer.boundingBox(),
    control.boundingBox(),
  ])
  if (!c || !b) throw new Error('a composer control is not on screen')
  return Math.round(b.x - c.x)
}

async function send(page: Page, text: string) {
  const input = page.getByTestId('launcher-input')
  await input.fill(text)
  await input.press('Enter')
}

test.describe('the session view holds still while a turn runs', () => {
  test.setTimeout(180_000)

  test.beforeEach(() => {
    test.skip(
      !demoTenant || !runRef || !live,
      'run through scripts/e2e-session-conversation.sh with E2E_LIVE_FIXTURE=1',
    )
  })

  test('Stop takes the place of Send: no control of the composer moves when a turn starts or ends', async ({
    page,
  }) => {
    await signIn(page)
    const composer = await openSession(page)
    const context = composer.getByRole('button', {
      name: 'Context',
      exact: true,
    })
    const dictate = composer.getByTestId('composer-dictate')
    const places = async () => ({
      context: await leftOf(composer, context),
      dictate: await leftOf(composer, dictate),
      height: Math.round((await composer.boundingBox())?.height ?? 0),
    })
    const before = await places()

    await send(page, 'What is in this folder?')
    // The turn works: Stop stands where Send stood, and the two are never side by side.
    const stop = composer.getByTestId('composer-stop')
    await expect(stop).toBeVisible({ timeout: 20_000 })
    await expect(composer.getByTestId('composer-send')).toHaveCount(0)
    expect(await places(), 'while the turn runs').toEqual(before)
    // Typing during the turn brings Send back to the same place, to queue the words.
    await page.getByTestId('launcher-input').fill('and then the README')
    await expect(composer.getByTestId('composer-send')).toBeVisible()
    await expect(stop).toHaveCount(0)
    expect(await places(), 'while typing during the turn').toEqual(before)
    await page.getByTestId('launcher-input').fill('')

    // The request of the turn is answered, and the turn ends.
    const card = page.getByTestId('conversation-approval')
    await expect(card).toBeVisible({ timeout: 60_000 })
    expect(await places(), 'while the request waits').toEqual(before)
    await card.getByRole('button', { name: /^Approve once/ }).click()
    await expect(page.getByTestId('session-conversation')).toContainText(
      'Tell me what you would like to create here',
      { timeout: 60_000 },
    )
    await expect(composer.getByTestId('composer-send')).toBeVisible({
      timeout: 20_000,
    })
    await expect(stop).toHaveCount(0)
    expect(await places(), 'after the turn').toEqual(before)
  })

  test('a request waits quietly: one line to decide, its facts one click away, the composer unchanged', async ({
    page,
  }) => {
    await signIn(page)
    const composer = await openSession(page)
    const sendBox = await composer.getByTestId('composer-send').boundingBox()
    await send(page, 'List the folder')
    const card = page.getByTestId('conversation-approval')
    await expect(card).toBeVisible({ timeout: 60_000 })
    await expect(
      card.getByRole('button', { name: /^Approve once/ }),
    ).toBeVisible()
    const quiet = await card.boundingBox()
    // 1.0.0 drew it 379 px high, every fact spelled out.
    expect(
      quiet?.height ?? 0,
      'the request card stays compact',
    ).toBeLessThanOrEqual(200)
    await expect(
      card.getByRole('button', { name: 'Deny', exact: true }),
    ).toBeVisible()
    // What will run is read at once; why, the rule, the reach and who asks wait under Details.
    await expect(card).toContainText('ls -la')
    await expect(card.getByText('Requested by', { exact: true })).toBeHidden()
    const approve = card.getByRole('button', { name: /^Approve once/ })
    const approveBefore = await approve.boundingBox()
    await card.getByTestId('approval-details').locator('summary').click()
    await expect(card.getByText('Requested by', { exact: true })).toBeVisible()
    // Opening the facts moves no decision.
    const approveAfter = await approve.boundingBox()
    expect(Math.round(approveAfter?.y ?? 0)).toBe(
      Math.round(approveBefore?.y ?? 0),
    )
    // The composer's primary control stays round and in its place while the request waits;
    // typing there declines with the words, as its placeholder says.
    const input = page.getByTestId('launcher-input')
    await expect(input).toHaveAttribute('placeholder', /decline/i)
    await input.fill('use the docs folder instead')
    const decline = composer.getByRole('button', {
      name: 'Decline and send this',
    })
    await expect(decline).toBeVisible()
    const declineBox = await decline.boundingBox()
    expect(Math.round(declineBox?.width ?? 0)).toBe(
      Math.round(sendBox?.width ?? 0),
    )
    expect(Math.round(declineBox?.x ?? 0)).toBe(Math.round(sendBox?.x ?? 0))
    await input.fill('')
    await card.getByRole('button', { name: /^Approve once/ }).click()
    await expect(page.getByTestId('session-conversation')).toContainText(
      'Tell me what you would like to create here',
      { timeout: 60_000 },
    )
  })

  test('a streamed reply moves nothing below it when it ends', async ({
    page,
  }) => {
    await signIn(page)
    await openSession(page)
    // Every frame: the height of the streaming reply's row, its words, and whether it still streams.
    await page.evaluate(() => {
      const w = window as unknown as {
        __rows: { streaming: boolean; text: number; height: number }[]
      }
      w.__rows = []
      const tick = () => {
        const all = document.querySelectorAll(
          '[data-testid="session-conversation"] [data-kind="assistant"]',
        )
        const last = all[all.length - 1]
        const row = last?.closest('li')
        if (row && last)
          w.__rows.push({
            streaming: last.hasAttribute('data-streaming'),
            text: (last.textContent ?? '').trim().length,
            height: Math.round(row.getBoundingClientRect().height),
          })
        requestAnimationFrame(tick)
      }
      requestAnimationFrame(tick)
    })
    await send(page, 'Look around')
    await expect(page.getByTestId('conversation-approval')).toBeVisible({
      timeout: 60_000,
    })
    const rows = await page.evaluate(
      () =>
        (
          window as unknown as {
            __rows: { streaming: boolean; text: number; height: number }[]
          }
        ).__rows,
    )
    // The last frame that streamed, and the first after it with the same words.
    const lastStreamed = rows.findLastIndex((r) => r.streaming)
    expect(lastStreamed, 'the reply was seen streaming').toBeGreaterThan(-1)
    const streamed = rows[lastStreamed]!
    const settled = rows
      .slice(lastStreamed + 1)
      .find((r) => !r.streaming && r.text === streamed.text)
    expect(settled, 'the reply was seen settled').toBeDefined()
    expect(
      settled!.height,
      'the reply row keeps its height when it stops streaming',
    ).toBe(streamed.height)
    await page
      .getByTestId('conversation-approval')
      .getByRole('button', { name: /^Approve once/ })
      .click()
    await expect(page.getByTestId('session-conversation')).toContainText(
      'Tell me what you would like to create here',
      { timeout: 60_000 },
    )
  })

  test('a session opens in the shape it will have: the composer in its place, no state said before it is read', async ({
    page,
  }) => {
    await signIn(page)
    await openSession(page)
    // The session's read arrives late, as on a slow link; what it says is untouched.
    await page.route(`**/v1/m/sessions/runs/${runRef}*`, async (route) => {
      await new Promise((resolve) => setTimeout(resolve, 800))
      await route.continue()
    })
    await page.addInitScript(() => {
      const w = window as unknown as {
        __open: { loading: boolean; composer: boolean; idle: boolean }[]
      }
      w.__open = []
      const started = performance.now()
      const tick = () => {
        const loading = !!document.querySelector(
          '[data-testid="narrative-loading"]',
        )
        const pane = document.querySelector('[data-testid="session-context"]')
        w.__open.push({
          loading,
          composer: !!document.querySelector(
            '[data-testid="work-composer"], [data-testid="composer-resting"]',
          ),
          idle: !!pane && /\bIdle\b/.test(pane.textContent ?? ''),
        })
        if (performance.now() - started < 6000) requestAnimationFrame(tick)
      }
      requestAnimationFrame(tick)
    })
    await page.reload()
    await expect(page.getByTestId('launcher-input')).toBeEnabled({
      timeout: 30_000,
    })
    // The frames are read once the load was seen through: a frame in the
    // loading shape, then one past it.
    await expect
      .poll(
        () =>
          page.evaluate(() => {
            const seen = (
              window as unknown as { __open: { loading: boolean }[] }
            ).__open
            const first = seen.findIndex((f) => f.loading)
            return first >= 0 && seen.slice(first).some((f) => !f.loading)
          }),
        {
          message: 'the session was seen loading, then read',
          timeout: 10_000,
        },
      )
      .toBe(true)
    const frames = await page.evaluate(
      () =>
        (
          window as unknown as {
            __open: { loading: boolean; composer: boolean; idle: boolean }[]
          }
        ).__open,
    )
    const loadingFrames = frames.filter((f) => f.loading)
    expect(
      loadingFrames.length,
      'the session was seen loading',
    ).toBeGreaterThan(0)
    expect(
      loadingFrames.filter((f) => !f.composer).length,
      'frames where the session loads with no composer in its place',
    ).toBe(0)
    expect(
      loadingFrames.filter((f) => f.idle).length,
      'frames where the side pane says Idle before the session is read',
    ).toBe(0)
  })
})
