// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Real-browser visual + contrast verification for Web Console Visual Craft V1–V8
// across Light, Dark, and True Black themes.
import { expect, test, type Page } from '@playwright/test'
import AxeBuilder from '@axe-core/playwright'
import { fixtureFor } from './fixtures'

const THEMES = ['light', 'dark', 'black'] as const
type Theme = (typeof THEMES)[number]

const WORKSPACE = {
  workspace_ref: 'ws-craft',
  name: 'olivares',
  root_path: '/srv/repo',
  mount_mode: 'rw',
  max_read_bytes: 1 << 20,
  dlp_mode: 'off',
  state: 'active',
}

const PARENT_RUN = {
  run_ref: 'run-craft',
  canonical_sid: 'osn_craft_parent',
  name: 'Visual craft verification',
  title: 'Visual craft verification',
  workspace_ref: 'ws-craft',
  workspace_path: '/srv/repo',
  state: 'running',
  process_state: 'running',
  provider_driver: 'claude',
  provider_profile_ref: 'profile-fixture',
  model_override: 'claude-sonnet-4-6',
  reads_conversation: true,
  reads_agent_transcripts: true,
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  last_event_seq: 6,
  record_io: true,
  started_at: '2026-12-01T18:00:00Z',
}

const CHILD_DONE = {
  ...PARENT_RUN,
  run_ref: 'run-child-done',
  canonical_sid: 'osn_child_done',
  parent_run_ref: 'run-craft',
  name: 'Audit OAuth callback',
  title: 'Audit OAuth callback',
  provider_driver: 'codex',
  model_override: 'gpt-5.4',
  state: 'completed',
  process_state: 'exited',
  started_at: '2026-12-01T18:01:00Z',
  stopped_at: '2026-12-01T18:02:11Z',
  reason: 'Verified redirect allowlist and state nonce enforcement.',
}

const CHILD_LIVE = {
  ...PARENT_RUN,
  run_ref: 'run-child-live',
  canonical_sid: 'osn_child_live',
  parent_run_ref: 'run-craft',
  name: 'Run browser contrast checks',
  title: 'Run browser contrast checks',
  provider_driver: 'claude',
  model_override: 'claude-sonnet-4-6',
  state: 'running',
  process_state: 'running',
  started_at: '2026-12-01T18:02:30Z',
}

function sseFrame(seq: number, payload: unknown, at: string): string {
  return `event: output\ndata: ${JSON.stringify({
    seq,
    stream: 'stdout',
    line: JSON.stringify(payload),
    at,
  })}\n\n`
}

const ATTACH_STREAM = [
  sseFrame(
    1,
    {
      type: 'user',
      message: {
        role: 'user',
        content:
          '<scheduled_session_turn task="Nightly visual check">\nVerify V1-V8 chips, viewer highlighting, and tooltips.\n</scheduled_session_turn>',
      },
    },
    '2026-12-01T18:00:01Z',
  ),
  sseFrame(
    2,
    {
      type: 'assistant',
      parent_tool_use_id: null,
      message: {
        content: [
          {
            type: 'tool_use',
            id: 'tu_1',
            name: 'Read',
            input: {
              file_path: '/srv/repo/web/src/features/sessions/path-chip.tsx',
            },
          },
        ],
      },
    },
    '2026-12-01T18:00:05Z',
  ),
  sseFrame(
    3,
    {
      type: 'user',
      message: {
        role: 'user',
        content: [{ type: 'tool_result', tool_use_id: 'tu_1', content: 'ok' }],
      },
    },
    '2026-12-01T18:00:08Z',
  ),
  sseFrame(
    4,
    {
      type: 'result',
      subtype: 'success',
      duration_ms: 14_000,
    },
    '2026-12-01T18:00:15Z',
  ),
  sseFrame(
    5,
    {
      type: 'assistant',
      parent_tool_use_id: null,
      message: {
        content: [
          {
            type: 'text',
            text: [
              'Updated [path-chip.tsx:2-4](/srv/repo/web/src/features/sessions/path-chip.tsx), `cmd/main.go:12`, `changes.patch`, and `README.md`.',
              '',
              'Follow-up completed in [Audit OAuth callback](/sessions?session=osn_child_done) and tracked as osn_child_done.',
            ].join('\n'),
          },
        ],
      },
    },
    '2026-12-01T18:02:20Z',
  ),
].join('')

const SAMPLE_FILE = [
  '// SPDX-FileCopyrightText: 2026 Olivares AI',
  'export function PathChip() {',
  '  return "highlighted line range"',
  '}',
  '// trailing line',
].join('\n')

async function mountCraftSession(page: Page, theme: Theme) {
  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname
    if (path.endsWith('/attach')) {
      return route.fulfill({
        contentType: 'text/event-stream',
        body: ATTACH_STREAM,
      })
    }
    if (path.endsWith('/stream')) {
      return route.fulfill({
        contentType: 'text/event-stream',
        body: ': connected\n\n',
      })
    }
    let json: unknown
    if (path === '/v1/m/sessions/runs') {
      json = { items: [PARENT_RUN, CHILD_DONE, CHILD_LIVE], has_more: false }
    } else if (path === '/v1/m/sessions/runs/run-craft') {
      json = PARENT_RUN
    } else if (path === '/v1/m/sessions/runs/run-craft/queue') {
      json = {
        items: [
          { id: 'q1', text: 'Next queued prompt', position: 0 },
          { id: 'q2', text: 'Second queued prompt', position: 1 },
        ],
      }
    } else if (path === '/v1/m/sessions/live') {
      json = { items: [], has_more: false }
    } else if (path === '/v1/m/sessions/workspaces') {
      json = { items: [WORKSPACE], has_more: false }
    } else if (path === '/v1/m/sessions/workspaces/ws-craft') {
      json = WORKSPACE
    } else if (path === '/v1/m/sessions/workspaces/ws-craft/files') {
      json = {
        path: url.searchParams.get('path') ?? '',
        has_more: false,
        entries: [
          {
            name: 'path-chip.tsx',
            path: 'web/src/features/sessions/path-chip.tsx',
            type: 'file',
            size: SAMPLE_FILE.length,
          },
        ],
      }
    } else if (path === '/v1/m/sessions/workspaces/ws-craft/files/raw') {
      if (url.searchParams.get('rev') === 'HEAD') {
        return route.fulfill({ status: 404, json: { error: 'not_found' } })
      }
      json = {
        path:
          url.searchParams.get('path') ??
          'web/src/features/sessions/path-chip.tsx',
        size: SAMPLE_FILE.length,
        encoding: 'utf-8',
        content: SAMPLE_FILE,
      }
    } else if (path.endsWith('/activity')) {
      json = {
        driver: 'claude',
        transcript: 'read',
        model: 'claude-sonnet-4-6',
        context_tokens: 18_000,
        context_window: 200_000,
        context_percent: 9,
        compactions: [],
        agents: [],
        tasks: [],
        files: [],
        todos: [],
        skills: [],
        mcp_servers: [],
      }
    } else if (path.endsWith('/messages')) {
      json = { messages: [], turns: [], has_more: false }
    } else if (path.endsWith('/changes')) {
      json = { folder: 'main', files: [], truncated: false }
    } else {
      json = fixtureFor(path) ?? { items: [], has_more: false }
    }
    return route.fulfill({ json })
  })

  await page.addInitScript((chosenTheme) => {
    localStorage.setItem('olivares.lang', 'en')
    localStorage.setItem('olivares.theme', chosenTheme)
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
  }, theme)
}

for (const theme of THEMES) {
  test(`V1–V8 visual craft & contrast pass in ${theme} theme`, async ({
    page,
  }, info) => {
    await mountCraftSession(page, theme)
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto('/sessions?session=run:run-craft')

    // Confirm active theme class on <html>.
    await expect
      .poll(() =>
        page.evaluate(() => ({
          dark: document.documentElement.classList.contains('dark'),
          black: document.documentElement.classList.contains('black'),
        })),
      )
      .toEqual({
        dark: theme === 'dark' || theme === 'black',
        black: theme === 'black',
      })

    // V6: Collapsible Automation trigger pill starts collapsed and expands cleanly.
    const triggerPill = page.getByTestId('trigger-pill')
    await expect(triggerPill).toBeVisible()
    await expect(triggerPill).toHaveAttribute('aria-expanded', 'false')
    await expect(triggerPill).toContainText('Automation')
    await expect(triggerPill).toContainText('Nightly visual check')
    await triggerPill.click()
    await expect(page.getByTestId('trigger-body')).toBeVisible()
    await triggerPill.click()

    // V6: TurnRow right-aligned timestamp is visible.
    await expect(
      page.locator('[data-slot="turn-timestamp"]').first(),
    ).toBeVisible()

    // V1 + V2 + V7: File link chip & inline code file chips with semantic language icons, zero native title=.
    const pathChip = page.getByRole('link', { name: /path-chip\.tsx · L2-4/ })
    await expect(pathChip).toBeVisible()
    await expect(pathChip).not.toHaveAttribute('title', /.+/)
    await expect(pathChip.locator('svg[data-file-kind="react"]')).toHaveCount(1)
    await expect(page.locator('svg[data-file-kind="go"]').first()).toBeVisible()
    await expect(
      page.locator('svg[data-file-kind="diff"]').first(),
    ).toBeVisible()
    await expect(
      page.locator('svg[data-file-kind="markdown"]').first(),
    ).toBeVisible()

    // V3: SessionLinkChip + hover preview popover.
    const sessionChips = page.getByTestId('session-link-chip')
    await expect(sessionChips).toHaveCount(2)
    await sessionChips.first().hover()
    const preview = page.getByTestId('session-preview-popover')
    await expect(preview).toBeVisible()
    await expect(preview).toContainText('Audit OAuth callback')
    await expect(preview).toContainText(/gpt[- ]5\.4/i)
    await page.mouse.move(0, 0)

    // A chip in a sentence stands on the line of its words, not of the mark before them: an
    // empty box put inside the words and one put after the chip end at the same height.
    const offTheLine = await page
      .locator('[data-slot="session-link-chip"], [data-slot="path-chip"]')
      .evaluateAll((chips) => {
        const lineAt = (at: Element, where: InsertPosition) => {
          const probe = document.createElement('span')
          probe.style.display = 'inline-block'
          at.insertAdjacentElement(where, probe)
          const { bottom } = probe.getBoundingClientRect()
          probe.remove()
          return bottom
        }
        return chips.flatMap((chip) => {
          const words = chip.querySelector('.truncate')!
          const gap = lineAt(words, 'afterbegin') - lineAt(chip, 'afterend')
          return Math.abs(gap) > 0.5 ? [`${words.textContent}: ${gap}px`] : []
        })
      })
    expect(offTheLine).toEqual([])

    // V4: Inline delegated child cards + live Waiting on subagents bar.
    await expect(page.getByTestId('delegated-child-card')).toHaveCount(2)
    const waitingBar = page.getByTestId('waiting-on-subagents')
    await expect(waitingBar).toBeVisible()
    await expect(waitingBar).toContainText('Waiting on 1 subagent')

    // V8: Primary click on file chip opens side-by-side Files viewer, highlights lines 2..4, and opens gutter + form.
    await pathChip.click()
    const breadcrumbs = page.getByTestId('file-viewer-breadcrumbs')
    await expect(breadcrumbs).toBeVisible()
    await expect(breadcrumbs).toContainText('path-chip.tsx')
    await expect(page.locator('[data-highlighted-line="true"]')).toHaveCount(3)

    const gutterBtn = page.locator(
      'button[data-testid="code-gutter-comment"][data-line="2"]',
    )
    await expect(gutterBtn).toBeVisible()
    await gutterBtn.click()
    await expect(page.getByTestId('file-line-comment-form')).toBeVisible()

    // Zero horizontal overflow.
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)

    // Zero WCAG / contrast violations across conversation + side-by-side file viewer in this theme.
    const axe = await new AxeBuilder({ page })
      .include('[data-testid="session-conversation"]')
      .include('[data-testid="session-context"]')
      .analyze()
    expect(axe.violations).toEqual([])

    await page.screenshot({
      path: info.outputPath(`visual-craft-${theme}.png`),
    })
  })
}
