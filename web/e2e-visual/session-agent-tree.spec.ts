// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// In a real browser: the session and its agents as one lineage in the Agents tab, an
// agent's card opened from the tree, from its child and from Details, followed live while it
// runs, at 1280 px and at 390 px, by keyboard alone and with no axe violation. The engine's answers are the ones
// modules/sessions/session_activity_tree_test.go proves.
import { test, expect, type Page } from '@playwright/test'
import AxeBuilder from '@axe-core/playwright'
import { fixtureFor } from './fixtures'

const run = (driver: 'claude' | 'codex') => ({
  run_ref: `tree-${driver}`,
  name: `Agent tree (${driver})`,
  state: 'running',
  provider_driver: driver,
  provider_profile_ref: 'profile-fixture',
  reads_conversation: true,
  reads_agent_transcripts: driver === 'claude',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  last_event_seq: 0,
  record_io: true,
})

const context = (model: string, tokens: number, updated: string) => ({
  model,
  context_tokens: tokens,
  context_window: 200000,
  context_percent: (tokens / 200000) * 100,
  compactions: [],
  skills: [],
  mcp_servers: [],
  updated_at: updated,
})

async function serve(page: Page, driver: 'claude' | 'codex') {
  const state = { wrote: false }
  const r = run(driver)
  const agents = () =>
    driver === 'codex'
      ? [
          {
            tool_use_id: 'call_spawn',
            agent_id: '019a4c2e-agent-child',
            description: 'Summarize the logs',
            type: 'worker',
            state: 'completed',
            background: true,
            summary: 'The logs show two restarts.',
          },
        ]
      : [
          {
            tool_use_id: 'toolu_A',
            agent_id: 'aA',
            description: 'Plan the work',
            state: 'running',
            context: context('claude-sonnet-5-5', 40000, 't1'),
          },
          {
            tool_use_id: 'toolu_B',
            agent_id: 'aB',
            parent_id: 'aA',
            description: 'Read the code and every file it imports',
            state: 'running',
            context: context('claude-haiku-5-5', 20000, 't1'),
          },
          {
            tool_use_id: 'toolu_C',
            agent_id: 'aC',
            parent_id: 'aB',
            description: 'Count the files under each folder of the project',
            state: 'running',
            context: context(
              'claude-haiku-5-5',
              state.wrote ? 3500 : 3000,
              state.wrote ? 't2' : 't1',
            ),
          },
        ]
  await page.route('**/v1/**', async (route) => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/stream') || path.endsWith('/attach'))
      return route.fulfill({
        contentType: 'text/event-stream',
        body: ': connected\n\n',
      })
    let json: unknown
    if (path === '/v1/m/sessions/runs') json = { items: [r], has_more: false }
    else if (path === `/v1/m/sessions/runs/${r.run_ref}`) json = r
    else if (path === '/v1/m/sessions/live')
      json = { items: [], has_more: false }
    else if (path.endsWith('/activity'))
      json = {
        driver,
        transcript: 'read',
        model: driver === 'claude' ? 'claude-opus-5-5' : 'gpt-5.5',
        context_tokens: 90010,
        context_window: 200000,
        context_percent: 45.005,
        compactions: [],
        agents: agents(),
        tasks: [],
        files: [],
        todos: [],
        skills: [],
        mcp_servers: [],
      }
    else if (path.includes('/activity/agents/')) {
      const id = decodeURIComponent(path.split('/').pop() ?? '')
      json = {
        agent_id: id,
        turns: [
          { role: 'user', text: `What ${id} was asked` },
          {
            role: 'assistant',
            text: id === 'aC' && state.wrote ? 'found 12 files' : 'counting',
          },
        ],
      }
    } else if (path.endsWith('/messages'))
      json = { messages: [], turns: [], has_more: false }
    else if (path.endsWith('/changes'))
      json = { folder: 'main', files: [], truncated: false }
    else json = fixtureFor(path) ?? { items: [], has_more: false }
    return route.fulfill({ json })
  })
  await page.addInitScript(() => {
    localStorage.setItem('olivares.lang', 'en')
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
    localStorage.setItem(
      'olivares.preferences',
      JSON.stringify({ state: { theme: 'light' }, version: 0 }),
    )
  })
  return { state, ref: r.run_ref }
}

/** Nothing of the page scrolls sideways, and nothing in the pane is wider than the pane. */
async function staysInside(page: Page) {
  const widths = await page.evaluate(() => {
    const pane = document.querySelector<HTMLElement>(
      '[data-testid="session-lineage"]',
    )
    return {
      page: document.documentElement.scrollWidth,
      viewport: window.innerWidth,
      pane: pane ? pane.scrollWidth - pane.clientWidth : -1,
    }
  })
  expect(widths.pane).toBe(0)
  expect(widths.page).toBeLessThanOrEqual(widths.viewport)
}

async function axeClean(page: Page) {
  const scope = (await page.getByRole('dialog').count())
    ? '[role="dialog"]'
    : '[data-testid="session-context"]'
  expect(
    (await new AxeBuilder({ page }).include(scope).analyze()).violations,
  ).toEqual([])
}

const TREE = 'The session and the agents it spawned'
// The Agents tab, named by the session and its agents counted together and by how many work.
// A browser names the badge's count and its working clause as two of its blocks, so a space
// may stand before the comma; jsdom, which lays nothing out, joins them.
const AGENTS_TAB = /^Agents 4 ?, 3 working/

for (const width of [1280, 390]) {
  test(`the Agents tab at ${width} px: the session and three levels, an agent's card, by keyboard, live`, async ({
    page,
  }, info) => {
    const { state, ref } = await serve(page, 'claude')
    await page.setViewportSize({ width, height: 900 })
    await page.goto(`/sessions?session=run:${ref}&panel=agents&pane=context`)
    await expect(page.getByRole('radio', { name: AGENTS_TAB })).toBeChecked()
    const tree = page.getByRole('tree', { name: TREE })
    await expect(tree.getByRole('treeitem')).toHaveCount(4)
    await expect(
      tree
        .getByRole('treeitem')
        .evaluateAll((items) => items.map((i) => i.getAttribute('aria-level'))),
    ).resolves.toEqual(['1', '2', '3', '4'])
    await expect(page.getByTestId('lineage-summary')).toHaveText(
      '4 agents · 3 working',
    )
    await staysInside(page)
    await axeClean(page)
    await page.screenshot({ path: info.outputPath(`agents-${width}.png`) })

    // By keyboard alone: to the deepest agent, which opens its card under the lineage.
    // A card is named by every word it shows, the agent's name first.
    await tree.getByRole('treeitem', { name: /^Plan the work / }).focus()
    await page.keyboard.press('ArrowDown')
    await page.keyboard.press('ArrowDown')
    const deepest = tree.getByRole('treeitem', { name: /^Count the files/ })
    await expect(deepest).toBeFocused()
    await page.keyboard.press('Enter')
    await expect(deepest).toHaveAttribute('aria-selected', 'true')
    const card = page.getByTestId('lineage-card')
    await expect(
      card.getByRole('heading', { name: /Count the files/ }),
    ).toBeVisible()
    await expect(card.getByTestId('lineage-task')).toContainText(
      'What aC was asked',
    )
    await card.getByTestId('lineage-context').locator('summary').click()
    await expect(card.getByTestId('lineage-context')).toContainText(
      '3,000 tokens · 1.5% of 200,000',
    )
    await card.getByTestId('lineage-conversation').locator('summary').click()
    await expect(card.getByTestId('agent-conversation')).toContainText(
      'counting',
    )
    await staysInside(page)
    await axeClean(page)
    await page.screenshot({ path: info.outputPath(`agent-${width}.png`) })

    // It writes; the card follows without a reload.
    state.wrote = true
    await expect(card.getByTestId('agent-conversation')).toContainText(
      'found 12 files',
      { timeout: 15_000 },
    )
    await expect(card.getByTestId('lineage-context')).toContainText(
      '3,500 tokens',
    )

    // Its parent is one click away, and Back to the session closes the card.
    await card
      .getByRole('button', { name: 'Read the code and every file it imports' })
      .click()
    await expect(
      page.getByTestId('lineage-card').getByRole('heading', {
        name: /Read the code/,
      }),
    ).toBeVisible()
    await staysInside(page)
    await page
      .getByTestId('lineage-card')
      .getByRole('button', { name: 'Back to the session' })
      .click()
    await expect(page.getByTestId('lineage-card')).toHaveCount(0)
    await expect(page.getByTestId('lineage-root')).toHaveAttribute(
      'aria-selected',
      'true',
    )
  })
}

test('Details opens an agent in the Agents tab, and a Codex agent says why it has no conversation', async ({
  page,
}) => {
  const claude = await serve(page, 'claude')
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.goto(
    `/sessions?session=run:${claude.ref}&panel=context&pane=context`,
  )
  const group = page.getByTestId('context-subagents')
  await group.getByRole('treeitem', { name: /Read the code/ }).click()
  await expect(page.getByRole('radio', { name: AGENTS_TAB })).toBeChecked()
  await expect(
    page
      .getByTestId('lineage-card')
      .getByRole('heading', { name: /Read the code/ }),
  ).toBeVisible()
  // An agent takes no tab of its own: the strip keeps the session's tabs.
  await expect(page.getByRole('radio', { name: /Read the code/ })).toHaveCount(
    0,
  )

  await page.unrouteAll({ behavior: 'ignoreErrors' })
  const codex = await serve(page, 'codex')
  await page.setViewportSize({ width: 390, height: 900 })
  await page.goto(
    `/sessions?session=run:${codex.ref}&panel=agents&pane=context`,
  )
  await expect(page.getByTestId('lineage-summary')).toHaveText(
    '2 agents · 1 settled',
  )
  await page
    .getByRole('treeitem', { name: /^Summarize the logs(?: |$)/ })
    .click()
  const card = page.getByTestId('lineage-card')
  await expect(card.getByTestId('agent-no-transcript')).toHaveText(
    'Codex keeps no conversation for each agent it spawns, so this agent shows its state and its result only.',
  )
  await expect(card.getByTestId('lineage-outcome')).toContainText(
    'The logs show two restarts.',
  )
  await expect(card.getByRole('alert')).toHaveCount(0)
  await expect(card.getByTestId('agent-conversation')).toHaveCount(0)
  await staysInside(page)
  await axeClean(page)
})
