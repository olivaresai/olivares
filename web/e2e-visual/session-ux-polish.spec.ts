// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The live session in a real browser, over a stream that stays open as the engine's does:
// the composer's one row at every width, whatever is typed; the thread without the tool's
// bookkeeping, without a message twice, with the work of each turn above its reply; one
// stream for as long as the process runs; and one count of tool calls on an agent's card.
import { expect, test, type Page } from '@playwright/test'
import { fixtureFor } from './fixtures'

const SHOTS = process.env.SESSION_UX_SHOTS
const PROMPT = 'this is a test, run ls -altrh and pwd and give me the outputs'
const SESSION = '/sessions?session=run:run-live'
/** The same length of words at every width: 200 characters, several lines. */
const LONG = 'compare both outputs and say what differs '
  .repeat(5)
  .slice(0, 200)

const RUN = {
  run_ref: 'run-live',
  name: PROMPT,
  title: PROMPT,
  workspace_ref: 'ws-live',
  workspace_path: '/srv/files',
  state: 'idle',
  process_state: 'running',
  provider_driver: 'claude',
  provider_profile_ref: 'profile-fixture',
  model_ref: 'claude-haiku-5-5',
  effort: 'low',
  reads_conversation: true,
  reads_agent_transcripts: true,
  transport: 'stream-json',
  permission_mode: 'dontAsk',
  tool_mode: 'dontAsk',
  template_id: 'edits-and-commands',
  isolation: 'native',
  last_event_seq: 1,
  record_io: true,
  started_at: '2026-12-02T16:08:00Z',
}

type Pushed = { event: string; data: unknown }

declare global {
  interface Window {
    __attach: {
      opened: number
      aborted: number
      push: (events: Pushed[]) => void
    }
  }
}

async function mount(
  page: Page,
  theme: 'light' | 'dark',
  over: Partial<typeof RUN> = {},
) {
  const state = { run: { ...RUN, ...over } }
  await page.route('**/v1/**', async (route) => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/stream'))
      return route.fulfill({
        contentType: 'text/event-stream',
        body: ': connected\n\n',
      })
    let json: unknown
    if (path === '/v1/m/sessions/runs')
      json = { items: [state.run], has_more: false }
    else if (path === '/v1/m/sessions/runs/run-live') json = state.run
    else if (path === '/v1/m/sessions/live')
      json = { items: [], has_more: false }
    else if (path.endsWith('/activity'))
      json = {
        driver: 'claude',
        transcript: 'read',
        model: 'claude-haiku-5-5',
        effort: 'low',
        context_tokens: 13_269,
        context_window: 1_000_000,
        context_percent: 1.3,
        compactions: [],
        // As a background agent was counted: its launch counts no call.
        agents: [
          {
            tool_use_id: 'toolu_agent',
            agent_id: 'aLs',
            type: 'general-purpose',
            description: 'Run ls and pwd',
            state: 'completed',
            background: true,
            duration_ms: 4000,
            tool_uses: 0,
            model: 'claude-haiku-5-5',
          },
        ],
        tasks: [],
        files: [],
        todos: [],
        skills: [],
        mcp_servers: [],
      }
    else if (path.includes('/activity/agents/'))
      json = {
        agent_id: 'aLs',
        turns: [
          { role: 'user', text: 'Run exactly two commands in bash' },
          { role: 'tool', text: 'Bash {"command":"ls -altrh"}' },
          { role: 'tool', text: 'Bash {"command":"pwd"}' },
          { role: 'assistant', text: 'total 8.0K' },
        ],
      }
    else if (path.endsWith('/messages'))
      json = { messages: [], turns: [], has_more: false }
    else if (path.endsWith('/queue')) json = { items: [] }
    else if (path.endsWith('/changes'))
      json = { folder: 'main', files: [], truncated: false }
    else json = fixtureFor(path) ?? { items: [], has_more: false }
    return route.fulfill({ json })
  })
  await page.addInitScript((chosen) => {
    localStorage.setItem('olivares.lang', 'en')
    localStorage.setItem('olivares.theme', chosen)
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
    // The engine keeps the attach open for as long as the process runs; a fulfilled route
    // would end it. The test sends on this one, and it counts how often it was opened.
    const real = window.fetch.bind(window)
    const live = new Set<ReadableStreamDefaultController<Uint8Array>>()
    const sent: Pushed[] = []
    const bytes = (events: Pushed[]) =>
      new TextEncoder().encode(
        events
          .map((e) => `event: ${e.event}\ndata: ${JSON.stringify(e.data)}\n\n`)
          .join(''),
      )
    window.__attach = {
      opened: 0,
      aborted: 0,
      push: (events) => {
        sent.push(...events)
        for (const c of live) c.enqueue(bytes(events))
      },
    }
    window.fetch = (input, init) => {
      const url = String(input instanceof Request ? input.url : input)
      if (!/\/attach(\?|$)/.test(url)) return real(input, init)
      window.__attach.opened++
      const body = new ReadableStream<Uint8Array>({
        start(c) {
          live.add(c)
          if (sent.length) c.enqueue(bytes(sent))
          init?.signal?.addEventListener('abort', () => {
            window.__attach.aborted++
            live.delete(c)
            c.error(new DOMException('aborted', 'AbortError'))
          })
        },
      })
      return Promise.resolve(
        new Response(body, {
          headers: { 'content-type': 'text/event-stream' },
        }),
      )
    }
  }, theme)
  return state
}

let seq = 0
const frame = (line: unknown, at: string): Pushed => ({
  event: 'output',
  data: { seq: ++seq, stream: 'stdout', line: JSON.stringify(line), at },
})
const T = (s: number) => new Date(Date.UTC(2026, 11, 2, 16, 8, s)).toISOString()
const status = (at: string) =>
  frame({ type: 'system', subtype: 'status', status: 'requesting' }, at)
const says = (id: string, content: unknown[], at: string) =>
  frame(
    {
      type: 'assistant',
      uuid: id,
      timestamp: at,
      parent_tool_use_id: null,
      message: {
        id: `msg_${id}`,
        role: 'assistant',
        model: 'claude-haiku-5-5',
        content,
      },
    },
    at,
  )
const answers = (id: string, tool: string, text: string, at: string) =>
  frame(
    {
      type: 'user',
      uuid: id,
      timestamp: at,
      message: {
        role: 'user',
        content: [{ type: 'tool_result', tool_use_id: tool, content: text }],
      },
    },
    at,
  )
const ends = (id: string, ms: number, at: string) =>
  frame(
    {
      type: 'result',
      subtype: 'success',
      is_error: false,
      uuid: id,
      duration_ms: ms,
      total_cost_usd: 0.001987,
      usage: { input_tokens: 4, output_tokens: 308 },
    },
    at,
  )
const asks = (id: string, text: string, at: string) => ({
  type: 'user',
  uuid: id,
  timestamp: at,
  message: { role: 'user', content: text },
})
const LS =
  'total 8.0K\ndrwx------ 3 olivares olivares 4.0K Dec  2 16:25 ..\ndrwx------ 2 olivares olivares 4.0K Dec  2 16:25 .'

/** The session of the report: a first message both stored and replayed, a turn with a
 * thought and a command, one that only answers, and one a background agent starts. */
function story(): Pushed[] {
  seq = 0
  return [
    {
      event: 'history',
      data: { line: JSON.stringify(asks('u1', PROMPT, T(1))) },
    },
    status(T(1)),
    frame(
      { ...asks('u1', PROMPT, T(1)), isReplay: true, input_id: 'u1' },
      T(1),
    ),
    says(
      'a1',
      [
        {
          type: 'thinking',
          thinking:
            'The person wants both outputs. I run one command for them.',
        },
      ],
      T(2),
    ),
    says(
      'a2',
      [
        {
          type: 'tool_use',
          id: 'toolu_ls',
          name: 'Bash',
          input: {
            command: 'ls -altrh && pwd',
            description: 'List and locate',
          },
        },
      ],
      T(4),
    ),
    answers('r1', 'toolu_ls', `${LS}\n/srv/files`, T(5)),
    status(T(5)),
    says(
      'a3',
      [
        {
          type: 'text',
          text: `Test done. Outputs:\n\n\`ls -altrh\`\n\n\`\`\`\n${LS}\n\`\`\`\n\nThe folder is empty (it only holds \`.\` and \`..\`) and is not a git repository.`,
        },
      ],
      T(6),
    ),
    ends('e1', 3800, T(6)),
    status(T(20)),
    frame(
      {
        ...asks('u2', 'use a subagent', T(20)),
        isReplay: true,
        input_id: 'u2',
      },
      T(20),
    ),
    says(
      'b1',
      [
        {
          type: 'tool_use',
          id: 'toolu_agent',
          name: 'Agent',
          input: {
            description: 'Run ls and pwd',
            subagent_type: 'general-purpose',
            prompt: 'ls and pwd',
          },
        },
      ],
      T(21),
    ),
    frame(
      {
        type: 'system',
        subtype: 'task_started',
        task_id: 'aLs',
        tool_use_id: 'toolu_agent',
        is_backgrounded: true,
      },
      T(21),
    ),
    answers('r2', 'toolu_agent', 'Async agent launched successfully.', T(21)),
    says('b2', [{ type: 'text', text: 'The subagent is running.' }], T(22)),
    ends('e2', 2000, T(22)),
    frame(
      {
        type: 'system',
        subtype: 'task_notification',
        task_id: 'aLs',
        tool_use_id: 'toolu_agent',
        status: 'completed',
        summary: 'both ran',
      },
      T(26),
    ),
    status(T(26)),
    says(
      'c1',
      [
        {
          type: 'text',
          text: 'The subagent (Haiku 5.5, low) finished and gave the same outputs.',
        },
      ],
      T(29),
    ),
    ends('e3', 4000, T(30)),
    status(T(50)),
    frame(
      {
        ...asks('u3', 'what day is it', T(50)),
        isReplay: true,
        input_id: 'u3',
      },
      T(50),
    ),
    says(
      'd1',
      [{ type: 'text', text: 'Today is **December 2, 2026**.' }],
      T(52),
    ),
    ends('e4', 1500, T(52)),
  ]
}

const push = (page: Page, events: Pushed[]) =>
  page.evaluate((e) => window.__attach.push(e), events)
const opened = async (page: Page) => {
  await page.goto(SESSION)
  await expect
    .poll(() => page.evaluate(() => window.__attach?.opened ?? 0))
    .toBeGreaterThan(0)
}
const shot = async (page: Page, name: string) => {
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/${name}.png` })
}

/** What the composer's row measures: its height, and how far each control's middle is from
 * the row's: a control on a second line is a row's height away. */
const row = (page: Page) =>
  page.getByTestId('composer-bar').evaluate((bar) => {
    const box = bar.getBoundingClientRect()
    // A development console's raw line is folded: its controls are no part of the row.
    const shown = Array.from(bar.querySelectorAll('button')).filter(
      (b) => !b.closest('details') && b.getBoundingClientRect().width > 0,
    )
    const mids = shown.map((b) => {
      const r = b.getBoundingClientRect()
      return r.top + r.height / 2
    })
    return {
      height: box.height,
      spread: Math.max(...mids) - Math.min(...mids),
      over: Math.max(
        ...shown.map((b) => b.getBoundingClientRect().right - box.right),
      ),
      names: shown.map(
        (b) => b.getAttribute('aria-label') ?? b.textContent?.trim() ?? '',
      ),
    }
  })

for (const width of [1280, 1440, 1920, 1000, 390]) {
  test(`the composer keeps one row at ${width} px, empty, with one character and with 200`, async ({
    page,
  }) => {
    await mount(page, 'dark')
    await page.setViewportSize({ width, height: width === 390 ? 844 : 960 })
    await opened(page)
    const field = page.getByTestId('launcher-input')
    await expect(field).toBeEnabled()
    if (width > 390)
      await expect(
        page
          .getByTestId('composer-bar')
          .getByText('2%')
          .or(page.getByTestId('composer-bar').getByText('1%')),
      ).toBeVisible()
    const pane = page.getByTestId('session-context')
    for (const panel of width >= 1280 ? ['shown', 'hidden'] : ['as is']) {
      if (panel !== 'as is') {
        const is = await pane.isVisible()
        if (is !== (panel === 'shown')) {
          await page.getByRole('button', { name: 'Details' }).first().click()
          await expect(pane).toBeVisible({ visible: panel === 'shown' })
        }
      }
      await field.fill('')
      const empty = await row(page)
      expect(empty.spread, `${panel}: one line of controls`).toBeLessThan(4)
      expect(empty.over, `${panel}: nothing past the edge`).toBeLessThanOrEqual(
        0,
      )
      await shot(page, `composer-${width}-${panel.replace(' ', '-')}-empty`)
      for (const [name, text] of [
        ['one', 'y'],
        ['long', LONG],
      ] as const) {
        await field.fill(text)
        expect(await row(page), `${panel}: ${name}`).toEqual(empty)
        await shot(page, `composer-${width}-${panel.replace(' ', '-')}-${name}`)
      }
      // The access says itself whole in a word or two, and the voice is beside Send.
      const access = page.getByTestId('composer-access')
      await expect(access).toHaveAccessibleName(
        'Edits & run. Access: Edit files and run commands',
      )
      if (width >= 1280) {
        const words = access.locator('span')
        await expect(words).toHaveText('Edits & run')
        expect(
          await words.evaluate((el) => el.scrollWidth - el.clientWidth),
        ).toBeLessThanOrEqual(0)
      }
      expect(empty.names.join('|')).not.toMatch(/set this draft aside/i)
    }
  })
}

for (const theme of ['dark', 'light'] as const) {
  test(`the thread reads as it happened, in ${theme}`, async ({ page }) => {
    await mount(page, theme)
    await page.setViewportSize({ width: 1440, height: 1200 })
    await opened(page)
    await push(page, story())
    const thread = page.getByTestId('session-conversation')
    await expect(thread.getByText('December 2, 2026')).toBeVisible()

    // The first message once, and no word of the wire.
    await expect(thread.getByText(PROMPT, { exact: true })).toHaveCount(1)
    await expect(thread.getByText('status', { exact: true })).toHaveCount(0)
    await expect(thread.locator('[data-kind="operator"]')).toHaveCount(3)

    // Each turn's work above its reply, and no row that is only a time.
    const folds = thread.getByTestId('conversation-work')
    await expect(folds.locator(':scope > summary')).toHaveText([
      'Worked for 3.8s · Ran 1 command',
      'Worked for 2s · Ran 1 agent',
      'Worked for 4s · 1 agent finished',
    ])
    const top = async (text: string) =>
      (await thread.getByText(text).first().boundingBox())!.y
    const tops = await folds.evaluateAll((els) =>
      els.map((el) => el.getBoundingClientRect().top),
    )
    expect(tops[0]).toBeLessThan(await top('Test done.'))
    expect(tops[2]).toBeLessThan(await top('The subagent (Haiku'))
    const metas = thread.locator('[data-slot="turn-meta"]')
    await expect(metas).toHaveCount(4)
    for (const meta of await metas.all())
      await expect(
        meta.locator('xpath=..').getByRole('button', { name: 'Copy message' }),
      ).toHaveCount(1)
    await shot(page, `thread-${theme}`)

    // Opened: the reasoning and the command, in order, under the line.
    // The line pressed stays where it is, though the view was following the end.
    const line = folds.first().locator(':scope > summary')
    await line.scrollIntoViewIfNeeded()
    const at = (await line.boundingBox())!.y
    await line.click()
    await expect(folds.first()).toHaveAttribute('open', '')
    await expect(
      folds.first().getByTestId('conversation-thought'),
    ).toBeVisible()
    await expect(folds.first().getByText('ls -altrh && pwd')).toBeVisible()
    await page.evaluate(
      () =>
        new Promise<void>((resolve) =>
          requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
        ),
    )
    expect(Math.abs((await line.boundingBox())!.y - at)).toBeLessThan(2)
    await shot(page, `thread-${theme}-work-open`)

    // A click on the words of a reply changes nothing of the page.
    const reply = thread.locator('[data-kind="assistant"]').first()
    const fill = () =>
      reply.evaluate((el) => getComputedStyle(el).backgroundColor)
    const before = await fill()
    await reply.getByText('The folder is empty').click()
    expect(await fill()).toBe(before)

    // The details of a turn open beside its time, and Show in inspector shows it.
    const last = metas.last()
    await last.locator(':scope > button').click()
    await expect(last).toContainText('1.5s · Claude Haiku 5.5 · 4 in · 308 out')
    await last.getByRole('button', { name: 'Show in inspector' }).click()
    await expect(page.getByTestId('context-wire')).toBeInViewport()
    await shot(page, `thread-${theme}-inspector`)

    // The agent's card counts its calls once.
    await page
      .getByTestId('session-context')
      .getByRole('radio', { name: /^Agents/ })
      .click()
    await page.locator('[data-agent="toolu_agent"]').first().click()
    const card = page.getByTestId('lineage-card')
    await expect(card.getByText('Tool calls · 2')).toBeVisible()
    await expect(
      card.locator('dl > div', { hasText: /^Tool calls/ }).locator('dd'),
    ).toHaveText('2')
    await shot(page, `lineage-${theme}`)
  })
}

test('a turn is followed on one stream, from its reasoning to its reply', async ({
  page,
}) => {
  const server = await mount(page, 'dark')
  await page.setViewportSize({ width: 1440, height: 960 })
  await opened(page)
  await push(page, story())
  const thread = page.getByTestId('session-conversation')
  await expect(thread.getByText('December 2, 2026')).toBeVisible()
  const before = await page.evaluate(() => ({ ...window.__attach, push: 0 }))

  const now = () => new Date().toISOString()
  const writes = (kind: 'text' | 'thinking', text: string): Pushed => ({
    event: 'delta',
    data: {
      stream: 'stdout',
      at: now(),
      line: JSON.stringify({
        type: 'stream_event',
        event: {
          type: 'content_block_delta',
          index: 0,
          delta: { type: `${kind}_delta`, [kind]: text },
        },
      }),
    },
  })
  server.run = { ...server.run, state: 'running' }
  await push(page, [
    status(now()),
    frame({ ...asks('u4', 'once more', now()), isReplay: true }, now()),
  ])
  // The state the engine derives reaches the page by its own poll.
  await expect(page.getByTestId('composer-stop')).toBeVisible({
    timeout: 30_000,
  })
  await expect(thread.getByTestId('conversation-working')).toBeVisible()
  await push(page, [writes('thinking', 'I list the folder again, ')])
  await push(page, [
    writes('thinking', 'I list the folder again, then I compare both outputs.'),
  ])
  await expect(thread.getByTestId('thought-live')).toContainText('compare both')
  await shot(page, 'live-thinking')
  await push(page, [
    says(
      'f1',
      [
        {
          type: 'thinking',
          thinking: 'I list the folder again, then I compare both outputs.',
        },
      ],
      now(),
    ),
    says(
      'f2',
      [
        {
          type: 'tool_use',
          id: 'toolu_live',
          name: 'Bash',
          input: { command: 'ls -altrh' },
        },
      ],
      now(),
    ),
  ])
  await expect(thread.getByTestId('conversation-live')).toContainText(
    'Running ls -altrh',
  )
  await expect(thread.getByTestId('conversation-thought').last()).toBeVisible()
  await shot(page, 'live-command')
  await push(page, [answers('f3', 'toolu_live', LS, now()), status(now())])

  // The reply grows a few words at a time; the end of it stays in view at every step.
  const words = 'The folder is as it was and nothing was added since. '.repeat(
    40,
  )
  for (let i = 60; i <= words.length; i += 120) {
    await push(page, [writes('text', words.slice(0, i))])
    const gap = await thread
      .getByRole('log')
      .evaluate(
        (el) =>
          new Promise<number>((done) =>
            requestAnimationFrame(() =>
              requestAnimationFrame(() =>
                done(el.scrollHeight - el.scrollTop - el.clientHeight),
              ),
            ),
          ),
      )
    expect(gap).toBeLessThan(2)
  }
  await shot(page, 'live-reply')
  await push(page, [
    says('f4', [{ type: 'text', text: words }], now()),
    ends('e5', 5200, now()),
  ])
  server.run = { ...server.run, state: 'idle' }
  await expect(page.getByTestId('composer-stop')).toHaveCount(0, {
    timeout: 30_000,
  })
  await expect(
    thread.getByTestId('conversation-work').last().locator(':scope > summary'),
  ).toHaveText('Worked for 5.2s · Ran 1 command')
  await shot(page, 'live-done')
  const after = await page.evaluate(() => ({ ...window.__attach, push: 0 }))
  expect(after).toEqual(before)
})
