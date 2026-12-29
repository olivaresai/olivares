// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { randomBytes } from 'node:crypto'
import { readdirSync, readFileSync, writeFileSync } from 'node:fs'
import { expect, test } from '@playwright/test'
import {
  JOURNEYS,
  stepHref,
  unwalked,
} from '../src/features/navigation/journeys'
import {
  expectReleaseVersion,
  expectPaintedReleaseVersion,
  isExpectedNoRepositoryConsoleError,
  openToolInstall,
  READY_MS,
  RELEASE_VERSION,
  recordSlowLoads,
  SLOW_MS,
  surfaceOptions,
  watchSurface,
} from './surface'

const [, PROVIDERS, SESSIONS] = JOURNEYS.firstHour

// The one path every tool takes: provider, install, a session that asks before it
// acts, stop and resume. Only the provider is a labelled stand-in (provider.py, on
// the engine's loopback); the strings below are the ones it matches and answers.
const MODEL = 'first-hour-stub'
const ANSWER = 'FIRST_HOUR_PROVIDER_STUB_OK'
const RESUMED = 'FIRST_HOUR_RESUMED_STUB_OK'
// Only running it prints first-hour-42; provider.py answers ANSWER on that alone.
const COMMAND = 'echo first-hour-$((6*7))'
const RESUME_PROMPT = 'Answer once more after the resume.'
const ADMIN_EMAIL = 'first-hour@example.invalid'
// `prepared`: the page prepares the tool after the key's first passing test (docs:
// add-a-provider); an OpenAI-compatible key prepares nothing, Codex installs in stage 03.
const TOOLS = [
  // A local model, as before: OpenCode's own route.
  {
    key: 'opencode',
    name: 'OpenCode',
    kind: 'Ollama',
    endpoint: '',
    prepared: true,
  },
  {
    key: 'codex',
    name: 'Codex',
    kind: 'OpenAI-compatible',
    endpoint: '/v1',
    prepared: false,
  },
  {
    key: 'claude',
    name: 'Claude Code',
    kind: 'Anthropic',
    endpoint: '',
    prepared: true,
  },
] as const
// Report signing is the reporting folder's section (Olivares AI Business): Settings offers it only
// where the tree holds that folder. The exported Community tree does not, and the walk skips it there.
const HOLDS_REPORTING = readdirSync(
  new URL('../src/features/', import.meta.url),
).includes('reporting')
// Every planned stage: setup, then provider, install and session per tool, then
// the settings sections this tree has (six, and Report signing where it holds
// reporting), a session started without a first message and three pages. A run
// that stops early never passes.
const JOURNEY_STAGES = 1 + 3 * TOOLS.length
const SETTINGS_STAGES = HOLDS_REPORTING ? 7 : 6
const ALL_STAGES = JOURNEY_STAGES + SETTINGS_STAGES + 1 + 3

test('release container: a fresh administrator reaches a first answer and the console pages', async ({
  page,
}, info) => {
  const version = process.env.PLAYWRIGHT_RELEASE_VERSION
  const tokenFile = process.env.PLAYWRIGHT_SETUP_TOKEN_FILE
  expect(
    version,
    'release version is mandatory; never skip qualification',
  ).toMatch(RELEASE_VERSION)
  expect(tokenFile, 'fresh Compose setup token file is mandatory').toBeTruthy()
  test.setTimeout(25 * 60_000)
  const token = readFileSync(tokenFile!, 'utf8').trim()
  const password = randomBytes(24).toString('hex')
  // Generated keys the stand-in accepts; a key kind needs one to be registered.
  const keys = TOOLS.map(() => randomBytes(24).toString('hex'))
  const secrets = [token, password, ...keys]
  // Compose cleanup redacts these generated values before publishing its log.
  if (process.env.FIRST_HOUR_SECRETS_FILE)
    writeFileSync(
      process.env.FIRST_HOUR_SECRETS_FILE,
      JSON.stringify(secrets),
      {
        mode: 0o600,
      },
    )
  const failures = new Set<string>()
  const completed: string[] = []
  const journeyFailures = new Set<string>()
  const redact = (text: string) =>
    secrets.reduce((out, secret) => out.replaceAll(secret, '<redacted>'), text)
  const record = (message: string) => failures.add(redact(message))
  await page.exposeFunction('__firstHourFinding', record)
  // Loads past the console's 5 s target: evidence, not a failure, each with the
  // requests the page made while it waited, so a slow load names what it waited on.
  const slowLoads = await recordSlowLoads(page, redact)
  await page.addInitScript(watchSurface, surfaceOptions(version!))
  page.on('console', (message) => {
    if (
      message.type() === 'error' &&
      !isExpectedNoRepositoryConsoleError(message)
    )
      record(
        `${new URL(page.url()).pathname}: console error: ${message.text()}`,
      )
  })
  page.on('pageerror', (error) => record(`page error: ${error.message}`))
  const visited: string[] = []
  page.on('framenavigated', (frame) => {
    if (frame === page.mainFrame()) visited.push(frame.url())
  })
  const capture = async (name: string) => {
    // Every stage ends on a ready page: waiting returns as soon as it is, and a page
    // still loading after READY_MS fails the stage.
    await page
      .waitForFunction(() => !window.__firstHourLoading?.(), undefined, {
        timeout: READY_MS,
      })
      .catch(() => record(`${name}: still loading after ${READY_MS / 1000} s`))
    try {
      await expectReleaseVersion(page, version!)
    } catch (error) {
      record(
        `${name}: ${error instanceof Error ? error.message : String(error)}`,
      )
    }
    // Only About paints a version. Its empty read is a failure, not a skipped check.
    if (name === '05-settings-about') {
      try {
        const versions = await expectPaintedReleaseVersion(page, version!)
        console.log(`UI version ${name}: ${redact(versions.join(', '))}`)
      } catch (error) {
        record(
          `${name}: ${error instanceof Error ? error.message : String(error)}`,
        )
      }
    }
    const path = info.outputPath(`${name}.png`)
    await page.screenshot({
      path,
      fullPage: true,
      mask: [page.locator('#token, input[type=password]')],
    })
    await info.attach(name, { path, contentType: 'image/png' })
  }
  const stage = async (name: string, action: () => Promise<void>) => {
    await test.step(name, async () => {
      try {
        await action()
        completed.push(name)
      } catch (error) {
        const failure = `${name}: ${error instanceof Error ? error.message : String(error)}`
        record(failure)
        if (/^0[1-4]-/.test(name)) journeyFailures.add(redact(failure))
      } finally {
        await capture(name)
      }
    })
  }
  const visit = async (path: string) => {
    await page.goto(path)
    await expect(page.getByRole('main')).toBeVisible()
    await expect(
      page.locator(
        '.animate-spin:visible, .animate-pulse:visible, [aria-busy=true]:visible',
      ),
    ).toHaveCount(0)
  }
  try {
    await stage('01-setup-administrator', async () => {
      await page.goto('/setup')
      await expect(page.locator('#token')).toBeVisible()
      await capture('setup-empty')
      // Mask the token in the video, too; this changes only paint. No seeded auth,
      // storageState, passkey, request interception or bypass of the setup form.
      await page.addStyleTag({
        content: '#token { -webkit-text-security: disc !important; }',
      })
      await page.locator('#token').fill(token)
      await page.locator('#setup-email').fill(ADMIN_EMAIL)
      await page.locator('#setup-password').fill(password)
      await page.getByRole('button', { name: /create administrator/i }).click()
      // The release container serves its own authority, so setup goes on to make the
      // address safe and then to the first person (setup-address.ts: the step applies
      // wherever the server serves a local authority, loopback included), and lands
      // the administrator, signed in, on People.
      await expect(
        page.getByRole('heading', {
          name: 'Make the address safe',
          exact: true,
        }),
      ).toBeVisible()
      await capture('setup-address')
      // The administrator exists: release-a11y.spec.ts signs in with it. The file lives
      // in the run's private work directory, which the script removes, never in evidence.
      if (process.env.FIRST_HOUR_ADMIN_FILE)
        writeFileSync(
          process.env.FIRST_HOUR_ADMIN_FILE,
          JSON.stringify({ email: ADMIN_EMAIL, password }),
          { mode: 0o600 },
        )
      await page.getByRole('button', { name: 'Continue', exact: true }).click()
      await expect(
        page.getByRole('heading', {
          name: 'Add the first person',
          exact: true,
        }),
      ).toBeVisible()
      await page
        .getByRole('link', { name: 'Add a person', exact: true })
        .click()
      await page.waitForURL('**/identity')
      // The wizard's "Add a person" link opens the Invite dialog on /identity
      // (identity-page.tsx: /identity?action=invite). Verify it opened, then
      // dismiss it so the main navigation leaves the modal's inert background.
      const inviteDialog = page.getByRole('dialog', {
        name: 'Invite a person',
        exact: true,
      })
      await expect(inviteDialog).toBeVisible()
      await inviteDialog
        .getByRole('button', { name: 'Cancel', exact: true })
        .click()
      await expect(inviteDialog).toBeHidden()
      const nav = page.getByRole('navigation', {
        name: 'Main navigation',
        exact: true,
      })
      await expect(
        page
          .getByRole('navigation', { name: 'Main navigation', exact: true })
          .getByRole('link', { name: 'Settings', exact: true }),
      ).toBeVisible()
      // The first hour starts in Sessions (JOURNEYS.firstHour): from People, the way a
      // person gets there is the main navigation.
      await nav.getByRole('link', { name: 'Sessions', exact: true }).click()
      await page.waitForURL(`**${stepHref(SESSIONS)}`)
    })
    // Keep later pages measurable even when the first answer is blocked. Every
    // failed stage remains a failure; none is retried, seeded or marked skipped.
    for (const [index, tool] of TOOLS.entries()) {
      await stage(`02-provider-${tool.key}`, async () => {
        const name = `First-hour ${tool.name} stub`
        await page.goto(stepHref(PROVIDERS))
        // API keys live on Providers. While the list holds no key its empty state carries
        // the verb as the screen's one primary and the header's copy steps back; with keys,
        // the header's is the only one (V1). Click the one a person is shown.
        const firstKey = page.getByRole('button', {
          name: 'Add your first provider',
          exact: true,
        })
        if (index === 0) {
          await firstKey.click()
        } else {
          const previous = `First-hour ${TOOLS[index - 1].name} stub`
          await expect(
            page.getByRole('row').filter({ hasText: previous }),
          ).toBeVisible()
          await expect(firstKey).toHaveCount(0)
          await page
            .getByRole('button', { name: 'Add an API key', exact: true })
            .click()
        }
        const dialog = page.getByRole('dialog', {
          name: 'Add a provider',
          exact: true,
        })
        await dialog.getByRole('combobox').click()
        await page.getByRole('option', { name: tool.kind, exact: true }).click()
        await dialog
          .getByRole('textbox', { name: 'Name', exact: true })
          .fill(name)
        if (tool.kind === 'Anthropic')
          await dialog
            .getByRole('button', { name: 'Advanced: custom endpoint' })
            .click()
        await dialog
          .getByRole('textbox', { name: /^Endpoint\b/ })
          .fill(`http://127.0.0.1:11434${tool.endpoint}`)
        if (tool.kind !== 'Ollama')
          await dialog.getByLabel('API key').fill(keys[index])
        await dialog
          .getByRole('textbox', { name: 'Default model', exact: true })
          .fill(MODEL)
        await capture(`provider-${tool.key}-filled`)
        await dialog
          .getByRole('button', { name: 'Add provider', exact: true })
          .click()
        await expect(dialog).toBeHidden()
        const row = page.getByRole('row').filter({ hasText: name })
        await row
          .getByRole('button', { name: 'Test connection', exact: true })
          .click()
        await expect(row.getByText('Accepted', { exact: true })).toBeVisible()
        // A new key's first passing test prepares its tool (docs: add-a-provider), and
        // leaving the page cancels that. Wait as a person does: Add an API key comes back
        // when the preparation is done, and says so.
        await expect(
          page.getByRole('button', { name: 'Add an API key', exact: true }),
        ).toBeEnabled({ timeout: 180_000 })
        await expect(
          page.getByText(/^Provider saved\. Session setup failed/),
        ).toHaveCount(0)
        if (tool.prepared)
          await expect(
            page
              .getByRole('main')
              .getByText('Ready to start a session.', { exact: true }),
          ).toBeVisible()
      })
    }
    for (const tool of TOOLS) {
      await stage(`03-install-${tool.key}`, async () => {
        await page.goto('/agent-tools')
        // A tool that is not installed is one line with an Install menu; one that a
        // provider's first test already installed is a boxed list with Update in its menu.
        // The engine runs one install at a time: the item is enabled once that job is done.
        const review = await openToolInstall(page, tool.name)
        await expect(review).toBeEnabled({ timeout: 180_000 })
        await review.click()
        await page
          .getByRole('button', {
            name: 'Install approved version',
            exact: true,
          })
          .click()
        await expect(
          page.getByText(new RegExp(`^Installation complete · ${tool.name} `)),
        ).toBeVisible({ timeout: 180_000 })
      })
    }
    for (const tool of TOOLS) {
      await stage(`04-session-${tool.key}`, async () => {
        // New session on Sessions brings the start composer forward; the New session
        // form, with its permission choice, opens from its newSession=1 link.
        await page.goto(stepHref(SESSIONS, { newSession: '1' }))
        const dialog = page.getByRole('dialog', {
          name: 'New session',
          exact: true,
        })
        // The tool is one radio per session tool, drawn with its mark (V7).
        const choice = dialog
          .getByRole('radiogroup', { name: 'Tool', exact: true })
          .getByRole('radio', { name: tool.name, exact: true })
        await choice.click()
        await expect(choice).toBeChecked()
        await dialog
          .getByRole('textbox', {
            name: 'First message (optional)',
            exact: true,
          })
          .fill(`${tool.name}: run this command: ${COMMAND}`)
        await dialog
          .getByRole('button', { name: 'More options', exact: true })
          .click()
        await dialog
          .getByRole('combobox', { name: 'What the agent may do', exact: true })
          .click()
        await page
          .getByRole('option', { name: 'Supervised', exact: true })
          .click()
        await capture(`new-session-${tool.key}-filled`)
        await dialog
          .getByRole('button', { name: 'Start session', exact: true })
          .click()
        // The launch retries the first message for up to 15 s while the tool starts.
        await expect(dialog).toBeHidden({ timeout: 30_000 })
        await page.waitForURL(/[?&]session=run(:|%3A)/)
        const session = page.url()
        // The tool asks before it runs the command; the administrator approves it
        // in the queue the Rules place opens: the row its first message named opens
        // beside the queue, and Approve once is the one action.
        await page
          .getByRole('navigation')
          .getByRole('link', { name: /^Rules\b/ })
          .click()
        await page
          .getByRole('list', { name: 'Approval queue' })
          .getByRole('button')
          .filter({ hasText: `${tool.name}: run this command` })
          .click({ timeout: 90_000 })
        await page
          .getByRole('complementary', { name: 'Request' })
          .getByRole('button', { name: 'Approve once', exact: true })
          .click()
        await expect(
          page.getByText('Decision recorded — approved'),
        ).toBeVisible()
        await page.goto(session)
        // No prompt contains these sentinels: only the provider's answer after the
        // approved command's own output, and after the resume, supplies them.
        const conversation = page.getByTestId('session-conversation')
        await expect(conversation).toContainText(ANSWER, { timeout: 90_000 })
        // The engine cut the session's title from that first message, and the session is
        // headed by it. Every console error on the way fails the run: a title, attach or
        // queue request the engine refuses is one.
        // One session open on its own is headed by the console's bar, above the page.
        await expect(
          page.getByRole('heading', {
            level: 2,
            name: new RegExp(`^${tool.name}: run this command`),
          }),
        ).toBeVisible({ timeout: 30_000 })
        // What acts on the session is in words in its menu.
        const menu = page.getByTestId('narrative-menu')
        await menu.click()
        await page
          .getByRole('menuitem', { name: 'End session', exact: true })
          .click()
        await page
          .getByRole('dialog', { name: 'End this session?', exact: true })
          .getByRole('button', { name: 'End the session', exact: true })
          .click()
        await expect(
          page.getByRole('dialog', { name: 'End this session?', exact: true }),
        ).toBeHidden({ timeout: 60_000 })
        await menu.click()
        await page
          .getByRole('menuitem', { name: 'Resume', exact: true })
          .click({ timeout: 30_000 })
        await expect(menu).toHaveAttribute('aria-expanded', 'false')
        await menu.click()
        await expect(
          page.getByRole('menuitem', { name: 'End session', exact: true }),
        ).toBeVisible({ timeout: 60_000 })
        await page.keyboard.press('Escape')
        await page
          .getByTestId('launcher-input')
          .fill(RESUME_PROMPT, { timeout: 30_000 })
        await page.getByTestId('composer-send').click()
        await expect(conversation).toContainText(RESUMED, { timeout: 90_000 })
        await expect(conversation).toContainText(ANSWER)
        // The first-hour steps come from the journeys table the console specs walk.
        expect(unwalked(JOURNEYS.firstHour, visited)).toEqual([])
      })
    }
    for (const [section, label] of [
      ['general', 'General'],
      ['keyboard', 'Keyboard'],
      ['signIn', 'Sign-in'],
      ['tracing', 'Tracing'],
      ...(HOLDS_REPORTING ? [['signing', 'Report signing']] : []),
      ['about', 'About'],
    ]) {
      await stage(`05-settings-${section}`, async () => {
        await visit('/settings')
        await page
          .getByRole('navigation', { name: 'Settings sections', exact: true })
          .getByRole('button', { name: label, exact: true })
          .click()
        if (section === 'about')
          await expect(page.getByTestId('about-version')).toHaveText(
            RELEASE_VERSION,
          )
        await expect(
          page.locator(
            '.animate-spin:visible, .animate-pulse:visible, [aria-busy=true]:visible',
          ),
        ).toHaveCount(0)
      })
    }
    // Edition is a section of Settings (0.7): the Settings link, then Edition in its list.
    await stage('05-settings-edition', async () => {
      await visit('/')
      await page
        .getByRole('navigation', { name: 'Main navigation', exact: true })
        .getByRole('link', { name: 'Settings', exact: true })
        .click()
      await page
        .getByRole('navigation', { name: 'Settings sections' })
        .getByRole('button', { name: 'Edition', exact: true })
        .click()
      await expect(page).toHaveURL(/\/settings\?section=edition$/)
      await expect(
        page.locator(
          '.animate-spin:visible, .animate-pulse:visible, [aria-busy=true]:visible',
        ),
      ).toHaveCount(0)
    })
    // The first message is optional. A session started without one is in view before
    // the engine has anything to title it from; OpenCode keeps its record its own way,
    // so the console must not ask the engine for a title it cannot cut (: that
    // request answered 422 and the browser logged it).
    await stage('06-session-without-first-message', async () => {
      await page.goto(stepHref(SESSIONS, { newSession: '1' }))
      const dialog = page.getByRole('dialog', {
        name: 'New session',
        exact: true,
      })
      const choice = dialog
        .getByRole('radiogroup', { name: 'Tool', exact: true })
        .getByRole('radio', { name: 'OpenCode', exact: true })
      await choice.click()
      await expect(choice).toBeChecked()
      await dialog
        .getByRole('button', { name: 'Start session', exact: true })
        .click()
      await expect(dialog).toBeHidden({ timeout: 30_000 })
      await page.waitForURL(/[?&]session=run(:|%3A)/)
      const menu = page.getByTestId('narrative-menu')
      await menu.click({ timeout: 60_000 })
      await page
        .getByRole('menuitem', { name: 'End session', exact: true })
        .click({ timeout: 60_000 })
      await page
        .getByRole('dialog', { name: 'End this session?', exact: true })
        .getByRole('button', { name: 'End the session', exact: true })
        .click()
      await expect(
        page.getByRole('dialog', { name: 'End this session?', exact: true }),
      ).toBeHidden({ timeout: 60_000 })
      await menu.click()
      await expect(
        page.getByRole('menuitem', { name: 'Resume', exact: true }),
      ).toBeVisible({ timeout: 30_000 })
      await page.keyboard.press('Escape')
    })
    await stage('07-workspaces', async () => {
      await visit('/sessions')
      await page.getByTestId('sessions-list-menu').click()
      await page
        .getByRole('menuitem', { name: 'Workspaces', exact: true })
        .click()
      const panel = page.getByRole('tabpanel', {
        name: 'Workspaces',
        exact: true,
      })
      await expect(panel).toBeVisible()
      await expect(
        panel.locator(
          '.animate-spin:visible, .animate-pulse:visible, [aria-busy=true]:visible',
        ),
      ).toHaveCount(0)
    })
    for (const [name, path] of [
      ['08-sessions', '/sessions'],
      ['09-onboarding', '/onboarding'],
    ] as const) {
      await stage(name, () => visit(path))
    }
  } finally {
    for (const failure of failures) console.log(`FAIL ${failure}`)
    for (const { load, requests, omitted } of slowLoads) {
      console.log(`SLOW ${load}`)
      for (const request of requests)
        console.log(
          `SLOW   ${request.method} ${request.path} (${request.type}) ${request.status ?? request.error ?? 'no response'}${request.pending ? ' (still open)' : ''} from ${request.startedAt} for ${request.ms} ms${request.requestId ? ` request_id=${request.requestId}` : ''}`,
        )
      if (omitted) console.log(`SLOW   and ${omitted} more requests`)
    }
    console.log(
      `SLOW loads over the console's ${SLOW_MS / 1000} s target: ${slowLoads.length}`,
    )
    console.log(
      `O1 J1-release-container: ${journeyFailures.size === 0 && completed.filter((name) => /^0[1-4]-/.test(name)).length === JOURNEY_STAGES ? 'PASS' : 'FAIL'}`,
    )
    console.log(
      `O7 J7-release-container: ${failures.size === 0 && completed.length === ALL_STAGES ? 'PASS' : 'FAIL'}`,
    )
    // Persist independently of reporters: only explicit evidence is uploaded.
    const failureList = info.outputPath('failure-list.json')
    writeFileSync(
      failureList,
      JSON.stringify(
        {
          release: version,
          completed,
          failures: [...failures],
          slow: slowLoads.map(({ load }) => load),
          slowDetail: slowLoads,
        },
        null,
        2,
      ),
    )
    await info.attach('failure-list', {
      path: failureList,
      contentType: 'application/json',
    })
  }
  expect(
    [...failures],
    'all first-hour stages and surface guards must pass',
  ).toEqual([])
})
