// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { execFileSync } from 'node:child_process'
import {
  mkdtempSync,
  realpathSync,
  rmSync,
  unlinkSync,
  writeFileSync,
} from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test, expect as baseExpect, type Page } from '@playwright/test'
import { consoleTenant } from './console-preferences'
import { sessionToken } from './live-session'
import { openWorkingFold } from './open-working-fold'

process.env.PLAYWRIGHT_NO_COPY_PROMPT = '1'
// EVERY SECRET THIS RUN HANDLES, by kind, written to a file outside web/test-results (the
// workflow names it and never uploads it): the journey's password, the setup token, the
// session token and cookie values the browser held, and the csrf token each sign-in or
// session answer carried. What a failed run uploads is searched for these values by
// scripts/redact-first-use-artifacts.py, whatever shape they are in.
const journeyPassword = 'first-use-browser-password-42'
type SecretKind = 'password' | 'setup_token' | 'session' | 'csrf' | 'cookie'
const secrets: Record<SecretKind, Set<string>> = {
  password: new Set([journeyPassword]),
  setup_token: new Set(),
  session: new Set(),
  csrf: new Set(),
  cookie: new Set(),
}
function keepSecrets() {
  const file = process.env.FIRST_USE_SECRETS_FILE
  if (!file) return
  const inventory = Object.fromEntries(
    Object.entries(secrets).map(([kind, values]) => [kind, [...values]]),
  )
  writeFileSync(file, JSON.stringify(inventory), { mode: 0o600 })
}
function remember(kind: SecretKind, value: unknown) {
  if (typeof value !== 'string' || !value) return
  secrets[kind].add(value)
  keepSecrets()
}
async function collectSecrets(page: Page) {
  try {
    for (const cookie of await page.context().cookies())
      remember(
        cookie.name === '__Host-olivares-session' ? 'session' : 'cookie',
        cookie.value,
      )
    remember('session', await sessionToken(page))
  } catch {
    // not signed in (yet): what is known is written
  }
  keepSecrets()
}
// The csrf token is issued in the body of a sign-in or session answer, not in a cookie. The
// handler, registered before the test's first navigation, starts reading that body when the
// answer arrives. The read is asynchronous, so it is not proved to finish before the page goes
// anywhere: if a navigation discards the body first, the value is not recorded, and the gate
// does not search the artifacts for it. That loss is caught only when it leaves the file with no
// csrf value at all: `--report-secrets`, which the workflow runs after a green journey, then fails
// with "csrf token MISSING". If another answer's csrf value was recorded, the loss is silent. The
// session value is still sampled from the cookie jar after each test.
test.beforeEach(({ page }) => {
  page.on('response', async (response) => {
    try {
      if (!new URL(response.url()).pathname.startsWith('/v1/auth/')) return
      const body = (await response.json()) as Record<string, unknown>
      remember('csrf', body.csrf_token)
      remember('session', body.token)
    } catch {
      // not a JSON answer, or its body is gone
    }
  })
})
test.afterEach(async ({ page }) => collectSecrets(page))
const selectedModel = 'claude-sonnet-5-5' // https://platform.claude.com/docs/en/models/overview
test.use({
  // An action waits for the page to be ready for it, which waits for the engine: 30 s, as the
  // expects below (a create answered after more than 15 s at host load 58, run 43296572307).
  actionTimeout: 30_000,
  // A failure keeps its trace and screenshot (the job uploads web/test-results, after
  // scripts/redact-first-use-artifacts.py): the 2026-11-12 failures were diagnosed from a log
  // line each, which names a step, not a cause. The trace keeps no screencast frames: they are
  // images, which no redaction can read, and the DOM snapshots show the same page.
  screenshot: 'only-on-failure',
  trace: { mode: 'retain-on-failure', screenshots: false },
  video: 'off',
})
test.describe.configure({ retries: 0 })
// Every wait here is for a state the engine produces (a read answered, a session created),
// and on a loaded runner the engine answers a first read in several seconds (3.7 s for the
// provider accounts, 3.5 s for creating a session, 2026-11-12): the default 5 s ended runs
// whose engine was only slow. A wait is for the state; its budget is this one, far inside
// the 240 s of the test.
const expect = baseExpect.configure({ timeout: 30_000 })
// The person's own project: a Git repository with one committed file.
let project = ''
test.beforeAll(() => {
  project = realpathSync(mkdtempSync(join(tmpdir(), 'first-use-project-')))
  writeFileSync(join(project, 'hello.txt'), 'first-use file contents\n')
  // No inherited GIT_* variable may point these commands at another repository.
  const env = Object.fromEntries(
    Object.entries(process.env).filter(([k]) => !k.startsWith('GIT_')),
  )
  const git = (...args: string[]) =>
    execFileSync('git', args, { cwd: project, env })
  git('init', '-q', '-b', 'main')
  git('add', 'hello.txt')
  git(
    '-c',
    'user.name=First Use',
    '-c',
    'user.email=first-use@example.invalid',
    '-c',
    'commit.gpgsign=false',
    'commit',
    '-qm',
    'Initial project',
  )
})
test.afterAll(() => rmSync(project, { recursive: true, force: true }))

test('first use: setup, choose model and folder, work, change model, stop', async ({
  page,
}) => {
  test.setTimeout(240_000)
  const token = process.env.PLAYWRIGHT_SETUP_TOKEN
  // A missing runner is a failed gate, never a successful skipped test.
  expect(
    token,
    'scripts/console-first-use.sh supplies a fresh setup token',
  ).toBeTruthy()
  await page.addInitScript(() => localStorage.setItem('olivares.lang', 'en'))
  await page.goto('/setup')
  remember('setup_token', token)
  await page.locator('#token').fill(token!)
  // The one-time setup token is a credential and /setup shows it as plain text: from here on
  // it is dots in every screenshot a failed run keeps (the form's own field is unchanged).
  await page
    .locator('#token')
    .evaluate((el) => ((el as HTMLInputElement).type = 'password'))
  await page.locator('#setup-email').fill('first-use@example.invalid')
  await page.locator('#setup-password').fill(journeyPassword)
  await page.getByRole('button', { name: /create administrator/i }).click()
  await page.waitForURL('**/sessions')
  // A dispatch with planted_failure fails here, on a navigation, before this test samples the
  // cookie jar itself. The csrf value in the secrets file can then only come from the response
  // handler; the session and cookie values may also come from the afterEach sample, which runs
  // after the failure as it does on a real failed run. The workflow's "planted failure" steps check
  // the kinds --report-secrets requires and that the uploaded artifact holds none of the values.
  if (process.env.FIRST_USE_PLANTED_FAILURE === '1') {
    await page.route('**/*', (route) =>
      route.request().isNavigationRequest()
        ? route.abort('failed')
        : route.continue(),
    )
    await page.reload()
  }
  await collectSecrets(page)

  // First run is the empty list as a state ( V14): its name, one sentence and one
  // New session pill. The composer comes when the pill is pressed.
  const main = page.getByRole('main')
  await expect(
    main.getByRole('heading', { name: 'No sessions yet', exact: true }),
  ).toBeVisible()
  await expect(
    main.getByText(
      'A session runs Claude Code, Codex or another tool in one of your folders. Start with a message.',
    ),
  ).toBeVisible()
  await expect(main.locator('[data-slot="brand-mark"]')).toBeVisible()
  const pill = main.getByRole('button', { name: 'New session', exact: true })
  await expect(pill).toHaveCount(1)
  await expect(page.getByTestId('work-start')).toHaveCount(0)
  await pill.click()
  const start = page.getByTestId('work-start')
  await expect(
    start.getByRole('heading', {
      name: 'What should we work on?',
      exact: true,
    }),
  ).toBeVisible()
  // No second instruction to get a tool ready (the tool here is signed in on the server).
  await expect(page.getByTestId('tool-claude')).toHaveCount(0)
  const headers = {
    Authorization: `Bearer ${await sessionToken(page)}`,
    'X-Olivares-Tenant': await consoleTenant(page),
  }
  for (const path of ['provider-profiles', 'runs']) {
    const before = await page.request.get(`/v1/m/sessions/${path}`, { headers })
    expect(before.status()).toBe(200)
    expect((await before.json()).items).toEqual([])
  }
  const modelPill = start.getByRole('button', { name: /^Model:/ })
  await expect(modelPill, 'own-login models before any profile').toBeEnabled()
  await modelPill.click()
  await page.getByRole('option', { name: /^Claude Sonnet 5\.5/ }).click()
  // The effort is chosen in the model's own pill, under its list.
  await page.getByRole('combobox', { name: 'Effort', exact: true }).click()
  await page.getByRole('option', { name: 'High', exact: true }).click()
  await page.keyboard.press('Escape')
  await expect(modelPill).toHaveAccessibleName(/, effort High$/)
  // The folder menu must name personal storage without exposing its internal path.
  const folderPill = start.getByRole('button', { name: /^Folder:/ })
  await expect.soft(folderPill).toContainText('My files')
  await folderPill.click()
  await expect
    .soft(page.getByRole('menu'))
    .not.toContainText(/tenant-|\/files\/|workspace_/i)
  await page.getByRole('menuitemradio', { name: /^Another folder/ }).click()
  await start
    .getByRole('textbox', { name: 'Folder', exact: true })
    .fill(project)
  await start
    .getByRole('textbox', { name: 'First message (optional)', exact: true })
    .fill('Read hello.txt')
  const created = page.waitForResponse(
    (r) =>
      r.request().method() === 'POST' &&
      new URL(r.url()).pathname === '/v1/m/sessions/runs',
    { timeout: 60_000 },
  )
  await start
    .getByRole('button', { name: 'Start session', exact: true })
    .click()
  const response = await created
  expect(response.status(), response.ok() ? '' : await response.text()).toBe(
    201,
  )
  const run = await response.json()
  expect(run.model_ref).toBe(selectedModel)
  expect(run.effort).toBe('high')
  expect(
    run.workspace_ref,
    'the first session must have a working folder',
  ).toBeTruthy()
  // The fixture holds the tool's first output until the finally below, so every
  // label here comes from the launch: on 0.7 these stayed placeholders.
  const composer = page.getByTestId('work-composer')
  const header = page.locator('[data-slot="thread-header"]')
  try {
    await expect(composer).toBeVisible()
    await expect(header).toBeVisible()
    // One read of the mounted frame, so a placeholder that settles later still fails.
    const firstFrame = `${await composer.innerText()}\n${await header.innerText()}`
    expect
      .soft(firstFrame)
      .not.toMatch(
        /not reported|^Model$|tenant[-_]|run_|workspace_|\/sessions\/workspaces\//im,
      )
    // The model and its effort are one picker, named for both, with the provider the
    // session's account signs in at between them (Anthropic for a Claude Code login).
    const model = composer.getByRole('button', {
      name: 'Model: Claude Sonnet 5.5 from Anthropic, effort High',
      exact: true,
    })
    await expect(model).toBeEnabled()
    await expect(model).toHaveText('Claude Sonnet 5.5 · Anthropic · High')
    await expect(
      composer.getByRole('button', {
        name: 'Edits & run. Access: Edit files and run commands',
        exact: true,
      }),
    ).toBeVisible()
    await expect(header).toContainText('Claude Code')
    // Reachable on the first turn: the pill opens its picker.
    await model.click()
    await expect(page.getByPlaceholder('Search models')).toBeVisible()
    await page.keyboard.press('Escape')
    expect(
      await page.getByText('Identify clients').count(),
      'observe before the first answer',
    ).toBe(0)
  } finally {
    unlinkSync(process.env.PLAYWRIGHT_FIRST_TURN_GATE!)
  }
  const saved = await page.request.get(`/v1/m/sessions/runs/${run.run_ref}`, {
    headers,
  })
  expect(saved.status()).toBe(200)
  expect((await saved.json()).model_ref).toBe(selectedModel)
  const workspace = await page.request.get(
    `/v1/m/sessions/workspaces/${run.workspace_ref}`,
    { headers },
  )
  expect(workspace.status()).toBe(200)
  const folder = (await workspace.json()).root_path as string
  expect(folder, 'the session works in the typed folder').toBe(project)
  const runs = await page.request.get('/v1/m/sessions/runs', { headers })
  expect(runs.status()).toBe(200)
  expect((await runs.json()).items).toHaveLength(1)
  await expect(page.getByTestId('session-conversation')).toContainText(
    'Identify clients',
    { timeout: 30_000 },
  )

  const details = page.getByTestId('session-context')
  if (!(await details.isVisible()))
    await page.getByTestId('context-toggle').click()
  // The Changes tab carries the file count («Changes 1», «Changes 100+»), so a
  // tab is named by a string for an exact match or a pattern for one with a count.
  const panel = async (name: string | RegExp) => {
    const choice = details.getByRole('radio', { name, exact: true })
    if (await choice.isVisible()) await choice.click()
    else {
      await details.getByRole('button', { name: 'More panels' }).click()
      await page.getByRole('menuitemradio', { name, exact: true }).click()
    }
  }
  // A change to the committed file is what Git-backed Changes lists.
  writeFileSync(join(folder, 'hello.txt'), 'first-use file contents\nupdated\n')
  await panel(/^Changes( \d+\+?)?$/)
  await expect(details.getByTestId('session-pane-body')).toContainText(
    'hello.txt',
  )
  await panel('Files')
  await details.getByText('hello.txt', { exact: true }).click()
  await expect(details.getByTestId('session-pane-body')).toContainText(
    'first-use file contents',
  )
  // The terminal is the drawer under the session; opening it starts a shell.
  await page
    .getByTestId('terminal-drawer')
    .getByRole('button', { name: 'Terminal', exact: true })
    .click()
  const terminal = page.getByTestId('terminal-screen')
  await expect(terminal).toContainText('$', { timeout: 30_000 })
  await page.locator('.xterm-helper-textarea').focus()
  await page.keyboard.type("printf 'first-use-pwd='; pwd")
  await page.keyboard.press('Enter')
  // A long path wraps across terminal rows: compare the text without its breaks.
  await expect
    .poll(async () => (await terminal.textContent())?.replace(/\s+/g, ''), {
      timeout: 30_000,
    })
    .toContain(`first-use-pwd=${folder}`)

  const width = async (testId: string) =>
    Math.round((await page.getByTestId(testId).boundingBox())?.width ?? 0)
  // Each step reads the count only after the size it set has reached the
  // shell: its waiter starts before the window changes.
  const sized = () => page.waitForResponse((r) => r.url().endsWith('/size'))

  // At 1440 x 800 with Details open (the spec's 1440, where 120 columns
  // leave a margin; at 1280 an 8 px cell leaves one): the drawer lies under
  // the whole sheet, Details included, and keeps at least 120 columns. The
  // window grows from 1280 x 720, so the drawer widens and a size call comes.
  const narrowSized = sized()
  await page.setViewportSize({ width: 1440, height: 800 })
  await narrowSized
  await expect(details).toBeVisible()
  await page.locator('.xterm-helper-textarea').focus()
  await page.keyboard.type(`clear; printf 'narrow=%s\\n' "$(tput cols)"`)
  await page.keyboard.press('Enter')
  await expect(terminal).toContainText(/narrow=\d+/, { timeout: 30_000 })
  const narrow = Number(
    /narrow=(\d+)/.exec((await terminal.textContent()) ?? '')![1],
  )
  console.log(
    `At 1440 px, Details open: ${narrow} columns; drawer ${await width('terminal-drawer')} px`,
  )
  expect(narrow, 'cols at 1440 px, Details open').toBeGreaterThanOrEqual(120)

  // J7.2: at 1600 px with Details open the shell has at least 120 columns, and a web
  // address it prints opens in a new tab on a click. The drawer widens, so a
  // size call comes.
  const wideSized = sized()
  await page.setViewportSize({ width: 1600, height: 900 })
  await wideSized
  await expect(details).toBeVisible()
  await page.locator('.xterm-helper-textarea').focus()
  await page.keyboard.type(
    `clear; printf 'https://example.invalid/j7\\nsize=%s,%s\\n' "$(tput lines)" "$(tput cols)"`,
  )
  await page.keyboard.press('Enter')
  await expect(terminal).toContainText(/size=\d+,\d+/, { timeout: 30_000 })
  const [rows, cols] = /size=(\d+),(\d+)/
    .exec((await terminal.textContent()) ?? '')!
    .slice(1)
    .map(Number)
  console.log(
    `J7.2 at 1600 px: ${cols} columns, ${rows} rows; drawer ${await width('terminal-drawer')} px, details ${await width('session-context')} px`,
  )
  expect(cols, 'tput cols at 1600 px with Details open').toBeGreaterThanOrEqual(
    120,
  )
  await page
    .context()
    .route('https://example.invalid/**', (r) => r.fulfill({ body: 'j7' }))
  const cells = (await page.locator('.xterm-screen').boundingBox())!
  const at = {
    x: cells.x + (cells.width / cols) * 5.5,
    y: cells.y + (cells.height / rows) * 0.5,
  }
  await page.mouse.move(at.x, at.y)
  const opened = page.context().waitForEvent('page')
  await page.mouse.click(at.x, at.y)
  const tab = await opened
  await expect.poll(() => tab.url()).toBe('https://example.invalid/j7')
  await tab.close()

  // At 390 px the drawer's one title row keeps every control inside the screen.
  const drawer = page.getByTestId('terminal-drawer')
  const toggle = drawer.locator('[data-slot="terminal-toggle"]')
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(toggle).toBeVisible()
  const row = await drawer
    .locator('[data-testid="session-terminal"] > div')
    .first()
    .evaluate((el) => ({ scroll: el.scrollWidth, client: el.clientWidth }))
  console.log(`At 390 px: title row ${row.scroll} px of ${row.client} px`)
  expect(row.scroll, 'title row overflow at 390 px').toBeLessThanOrEqual(
    row.client,
  )
  const right = await toggle.evaluate((el) => el.getBoundingClientRect().right)
  expect(right, 'drawer toggle inside a 390 px screen').toBeLessThanOrEqual(390)
  // The terminals stay in sight: the tab in front is shown whole, not squeezed away.
  const front = await drawer
    .getByRole('tab', { selected: true })
    .evaluate((el) => {
      const box = el.getBoundingClientRect()
      return { width: box.width, right: box.right }
    })
  console.log(
    `At 390 px: the tab in front is ${Math.round(front.width)} px wide`,
  )
  expect(front.width, 'tab in front at 390 px').toBeGreaterThan(40)
  expect(front.right, 'tab in front inside 390 px').toBeLessThanOrEqual(390)
  // On a phone there is no room for the session and the terminal together: open, the
  // terminal covers the session; shut, the session is whole again. In both, every button
  // on the screen is the element a press in its middle reaches.
  const covered = () =>
    page.getByTestId('work-surface').evaluate((surface) =>
      [...surface.querySelectorAll('button, a[href], textarea')]
        .filter((el) => {
          const r = el.getBoundingClientRect()
          const x = r.x + r.width / 2
          const y = r.y + r.height / 2
          if (!el.checkVisibility({ visibilityProperty: true })) return false
          // The terminal's own input is a one-character box behind its screen.
          if (el.matches('.xterm-helper-textarea, :disabled')) return false
          if (r.width < 2 || r.height < 2) return false
          if (x < 0 || y < 0 || x > innerWidth || y > innerHeight) return false
          // Scrolled out of its own list, it is not on the screen.
          for (let p = el.parentElement; p; p = p.parentElement) {
            const box = p.getBoundingClientRect()
            if (
              getComputedStyle(p).overflowY !== 'visible' &&
              (y < box.top || y > box.bottom || x < box.left || x > box.right)
            )
              return false
          }
          const hit = document.elementFromPoint(x, y)
          return !hit || !(el.contains(hit) || hit.contains(el))
        })
        .map((el) => el.getAttribute('aria-label') || el.textContent?.trim()),
    )
  for (const [w, h] of [
    [390, 664],
    [360, 740],
    [390, 844],
    [412, 915],
  ] as const) {
    await page.setViewportSize({ width: w, height: h })
    await expect(drawer).toHaveAttribute('data-covers')
    await expect(composer).toBeHidden()
    await expect.poll(covered, `covered at ${w} x ${h}, open`).toEqual([])
    const sizes = await drawer.evaluate((el) => ({
      drawer: el.getBoundingClientRect().height,
      surface: el
        .closest('[data-testid="work-surface"]')!
        .getBoundingClientRect().height,
    }))
    console.log(
      `At ${w} x ${h}: the terminal takes ${Math.round(sizes.drawer)} px of ${Math.round(sizes.surface)} px`,
    )
    await toggle.click()
    await expect(composer).toBeVisible()
    await expect.poll(covered, `covered at ${w} x ${h}, shut`).toEqual([])
    await toggle.click()
    await expect(terminal).toBeVisible()
  }
  await page.setViewportSize({ width: 390, height: 844 })
  // Mod+J from the shell shuts the drawer and gives the keyboard to its toggle.
  await page.locator('.xterm-helper-textarea').focus()
  await page.keyboard.press('Control+j')
  await expect(toggle).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(terminal).toBeVisible()
  await page.setViewportSize({ width: 1600, height: 900 })

  await page
    .getByRole('button', { name: 'Close Terminal 1', exact: true })
    .click()
  await page
    .getByRole('dialog', { name: 'Close Terminal 1?', exact: true })
    .getByRole('button', { name: 'Close terminal', exact: true })
    .click()

  await composer
    .getByRole('button', {
      name: 'Model: Claude Sonnet 5.5 from Anthropic, effort High',
      exact: true,
    })
    .click()
  await page.getByRole('option', { name: /^Claude Opus 5\.5/ }).click()
  // The panel says what the change does to the running session, and still offers a new one.
  await expect(page.getByTestId('composer-switch-says')).toBeVisible()
  await expect(page.getByTestId('composer-new-with-choice')).toBeVisible()
  await page.keyboard.press('Escape')
  await page.locator('[data-slot="sidebar"] a[data-place="sessions"]').click()
  await openWorkingFold(page)
  const listed = page
    .getByTestId('rail-row')
    .filter({ hasText: 'Read hello.txt' })
  await expect(listed).toBeVisible()
  await listed.click()
  await page.getByTestId('narrative-menu').click()
  await page.getByRole('menuitem', { name: 'End session', exact: true }).click()
  const ending = page.getByRole('dialog', {
    name: 'End this session?',
    exact: true,
  })
  await ending
    .getByRole('button', { name: 'End the session', exact: true })
    .click()
  // The engine answers End session only once the tool has exited, and it waits up to
  // 2 x 5 s (waitDelay) for that: 10 s at most on an idle host. On a loaded runner every
  // request takes 1 to 2 s and the answer was still missing after 20 s (run 43294621284, jobs
  // 1 and 3: the stop request never answered), so this wait is 60 s, six times those 10 s.
  await expect(ending).toBeHidden({ timeout: 60_000 })
  await page.getByTestId('narrative-menu').click()
  await expect(
    page.getByRole('menuitem', { name: 'Resume', exact: true }),
  ).toBeVisible({ timeout: 60_000 })
  console.log('First-use journey reached Stop/Resume.')
})
