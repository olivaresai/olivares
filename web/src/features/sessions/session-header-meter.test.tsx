// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// #427: the session header shows this session's usage; its mode is a fact of the Context pane
// (tokens and cost) beside the plan window of the tool login it spends.
import { clientAtEdition, HOLDS_EDITION_FOLDERS } from '@/test/edition-tree'
import { screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'
import { useTenantStore } from '@/stores/tenant'
import { useModulesStore } from '@/stores/modules'
import { COST_VIEW as INSTALLED_COST_VIEW } from '@/features/registry'
import type { RunDTO } from '@/lib/api/sessions/types'
import { mergeSessions } from './provenance'
import type { LiveDTO } from './types'
import { SessionNarrative } from './session-narrative'
import { SessionOverview } from './session-overview'
import { sessionUsage } from './session-usage'
import type { SessionResolution } from './use-session-resolution'
import './i18n'
import { en } from './i18n'
import es from './i18n/es.json'
import zh from './i18n/zh.json'
import ja from './i18n/ja.json'
import de from './i18n/de.json'
import ru from './i18n/ru.json'
import fr from './i18n/fr.json'
import '@/features/agentops/i18n'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

const auth = vi.hoisted(() => ({
  activeTenant: 'tnt-demo' as string | null,
  principal: { user_id: 'user-a' },
  isSuperadmin: false,
  can: (_: string): boolean => true,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))

vi.mock('./api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./api')>()),
  sessionsApi: {
    timelineById: vi
      .fn()
      .mockResolvedValue({ items: [], has_more: false, cursor: '' }),
    timeline: vi
      .fn()
      .mockResolvedValue({ items: [], has_more: false, cursor: '' }),
  },
}))

const tools = vi.hoisted(() => ({ providers: vi.fn() }))
vi.mock('@/features/agent-tools/api', async (importOriginal) => {
  const real =
    await importOriginal<typeof import('@/features/agent-tools/api')>()
  return {
    ...real,
    agentToolsApi: { ...(real.agentToolsApi as object), ...tools },
  }
})
vi.mock('@/features/agentops/attach', () => ({
  useRunAttach: () => ({
    status: 'open',
    ended: false,
    ioUnavailable: null,
    retry: () => {},
  }),
}))

function live(over: Partial<LiveDTO> = {}): LiveDTO {
  return {
    session_ref: 'sess-a',
    live_ref: 'lr-a',
    attribution: 'managed',
    cc_state: 'active',
    input_tokens: 0,
    output_tokens: 0,
    cost_micro_usd: 0,
    event_count: 1,
    tool_call_count: 1,
    first_event_at: '2026-10-07T08:00:00Z',
    last_event_at: '2026-10-07T08:00:20Z',
    duration_seconds: 20,
    provider: 'claude',
    provider_profile_ref: 'ppf_claude',
    run_ref: 'run-1',
    ...over,
  }
}

function run(over: Partial<RunDTO> = {}): RunDTO {
  return {
    process_state: 'running',
    peers: [],
    reads_conversation: true,
    reads_agent_transcripts: true,
    run_ref: 'run-1',
    name: 'planning',
    transport: 'stream-json',
    permission_mode: 'default',
    isolation: 'native',
    state: 'running',
    last_event_seq: 3,
    pep_provisioned: true,
    record_io: true,
    critical: false,
    provider_profile_ref: 'ppf_claude',
    provider_driver: 'claude',
    live_ref: 'lr-a',
    ...over,
  }
}

function renderHeader(r: RunDTO | RunDTO[], l: LiveDTO = live()) {
  const runs = Array.isArray(r) ? r : [r]
  const session = mergeSessions([l], runs)[0]!
  const resolution: SessionResolution = {
    target: { liveRef: 'lr-a' },
    session,
    live: l,
    runs,
    related: [],
    streamStatus: 'open',
    operateUnknown: false,
    observeUnknown: false,
    loading: false,
    grants: { liveRead: true, runRead: true, runWrite: true, runAdmin: false },
  }
  // The thread's header paints the usage and the plan window; the Context pane's overview
  // paints the mode and the facts line. The surface shows both, so the helper does too.
  renderIntel(
    <>
      <SessionNarrative
        resolution={resolution}
        pinned={false}
        onTogglePin={null}
        onOpenDetail={() => {}}
        evidence="checks"
        onExpandEvidence={() => {}}
      />
      <SessionOverview
        resolution={resolution}
        evidence="checks"
        onExpandEvidence={() => {}}
      />
    </>,
    { queryClient: clientAtEdition('engineer') },
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  auth.isSuperadmin = false
  auth.can = () => true
  useModulesStore.getState().setOff([])
  // The providers read names the organization, whose own logins are the instances.
  useTenantStore.setState({ activeTenant: 'tnt-demo' })
})

describe('session header — the tool’s own mode', () => {
  it('shows the mode the tool reported, not the one the launch asked for', () => {
    renderHeader(run({ permission_mode: 'default', tool_mode: 'plan' }))
    const mode = screen.getByTestId('narrative-mode')
    expect(mode).toHaveTextContent('Read only')
    expect(mode).toHaveAttribute('title', 'Claude Code reports: plan')
  })

  it('says the permission the person chose for Codex, not Codex’s own sandbox names', () => {
    renderHeader(
      run({
        provider_driver: 'codex',
        permission_mode: 'default',
        tool_mode: 'untrusted · dangerFullAccess',
      }),
    )
    const mode = screen.getByTestId('narrative-mode')
    expect(mode).toHaveTextContent('Supervised')
    expect(mode).not.toHaveTextContent('dangerFullAccess')
    expect(mode).not.toHaveTextContent('untrusted')
    // Codex's own words stay one hover away, named as Codex's.
    expect(mode).toHaveAttribute(
      'title',
      'Codex reports: untrusted · dangerFullAccess',
    )
  })

  it.each([
    ['dontAsk', 'Edit files and run commands'],
    ['acceptEdits', 'Auto-accept edits'],
    ['plan', 'Read only'],
    ['default', 'Supervised'],
  ])(
    'words the launch permission %s as New session does',
    async (mode, words) => {
      renderHeader(
        run({
          provider_driver: 'codex',
          permission_mode: mode,
          template_id: mode === 'dontAsk' ? 'edits-and-commands' : undefined,
          tool_mode: 'on-request · workspaceWrite',
        }),
      )
      await waitFor(() =>
        expect(screen.getByTestId('narrative-mode')).toHaveTextContent(words),
      )
    },
  )

  it('does not word dontAsk without a template to prove it', () => {
    renderHeader(
      run({
        provider_driver: 'codex',
        permission_mode: 'dontAsk',
        tool_mode: 'on-request · workspaceWrite',
      }),
    )
    expect(screen.getByTestId('narrative-mode')).toHaveTextContent(
      'Mode: Asks when it needs to',
    )
  })

  it('words Claude Code’s bypassPermissions as Full from its own word, never from the launch permission', () => {
    renderHeader(
      run({ permission_mode: 'default', tool_mode: 'bypassPermissions' }),
    )
    const mode = screen.getByTestId('narrative-mode')
    // the regression: "Never asks for permission" alarmed and said nothing of the boundary.
    // the regression: the same words say it under the name the person chose it by.
    expect(mode.textContent).toBe(
      'Full: runs without asking, confined by Olivares policy',
    )
    // The policy is linked where its page opens (features/claude-policy, EDITIONS R7):
    // a tree without that page names it in the same words, unlinked.
    if (HOLDS_EDITION_FOLDERS)
      expect(
        within(mode).getByRole('link', { name: 'Olivares policy' }),
      ).toHaveAttribute('href', '/claude-policy')
    else expect(within(mode).queryByRole('link')).toBeNull()
    expect(mode).toHaveAttribute(
      'title',
      'Claude Code reports: bypassPermissions',
    )
  })

  it.each(['constructor', '__proto__'])(
    'never words a Claude session in %s as the launch permission',
    (word) => {
      renderHeader(run({ permission_mode: 'default', tool_mode: word }))
      expect(screen.getByTestId('narrative-mode')).toHaveTextContent(
        `Mode: ${word}`,
      )
    },
  )

  it.each([
    ['acceptEdits', 'Auto-accept edits'],
    ['default', 'Supervised'],
    ['auto', 'Auto'],
  ])('words a Claude session in %s from its own word', (word, words) => {
    renderHeader(run({ permission_mode: 'plan', tool_mode: word }))
    expect(screen.getByTestId('narrative-mode')).toHaveTextContent(words)
  })

  // the regression: the chip says what the person gets, not only the name.
  it.each([
    ['plan', 'Read only: Reads and plans. Every change is refused.'],
    ['default', 'Supervised: Asks before every action that is not a read.'],
    [
      'acceptEdits',
      'Auto-accept edits: Reads and edits files without asking. Everything else asks.',
    ],
    [
      'auto',
      "Auto: The tool's own reviewed automatic mode decides. A tool without one asks, as in Supervised. Needs run administration.",
    ],
  ])('says what a Claude session in %s gets', (word, text) => {
    renderHeader(run({ permission_mode: 'default', tool_mode: word }))
    expect(screen.getByTestId('narrative-mode').textContent).toBe(text)
  })

  it.each([
    [
      'untrusted · dangerFullAccess',
      'Mode: Asks before commands it does not trust',
    ],
    ['on-failure · workspaceWrite', 'Mode: Asks when a command fails'],
    [
      'never · dangerFullAccess',
      'Runs without asking: confined by Olivares policy',
    ],
    ['granular · readOnly', 'Mode: Asks by its own rules'],
  ])(
    'words Codex’s approval policy in %s when the launch has no console wording, never its sandbox',
    (toolMode, words) => {
      renderHeader(
        run({
          provider_driver: 'codex',
          permission_mode: 'dontAsk',
          tool_mode: toolMode,
        }),
      )
      const mode = screen.getByTestId('narrative-mode')
      // Exactly the approval policy in plain words: no sandbox word, raw or reworded.
      expect(mode.textContent).toBe(words)
      expect(mode).not.toHaveTextContent(toolMode.split(' · ')[1])
      // Codex's own words stay one hover away; its policy has no page to link to.
      expect(mode).toHaveAttribute('title', `Codex reports: ${toolMode}`)
      expect(within(mode).queryByRole('link')).toBeNull()
    },
  )

  it('words a Codex session launched in Full as Full, not by its own sandbox names', () => {
    renderHeader(
      run({
        provider_driver: 'codex',
        permission_mode: 'bypassPermissions',
        tool_mode: 'untrusted · dangerFullAccess',
      }),
    )
    const mode = screen.getByTestId('narrative-mode')
    expect(mode.textContent).toBe(
      'Full: runs without asking, confined by Olivares policy',
    )
    expect(mode).toHaveAttribute(
      'title',
      'Codex reports: untrusted · dangerFullAccess',
    )
  })

  it('keeps a word it has no console wording for, rather than guessing one', () => {
    renderHeader(
      run({
        provider_driver: 'codex',
        permission_mode: 'dontAsk',
        tool_mode: 'someday · dangerFullAccess',
      }),
    )
    expect(screen.getByTestId('narrative-mode')).toHaveTextContent(
      'Mode: someday · dangerFullAccess',
    )
  })

  it('shows no mode before the tool has reported one', () => {
    renderHeader(run({ permission_mode: 'plan' }))
    expect(screen.queryByTestId('narrative-mode')).toBeNull()
  })
})

// A tree that holds features/finops (this development tree, the licensed build) has a
// cost view; the Community export has none, and the meter keeps its figures unlinked.
const COST_VIEW = INSTALLED_COST_VIEW

describe('session header — this session’s usage', () => {
  it('links the meter to the installed cost view, without an unsupported session filter', () => {
    renderHeader(run({ input_tokens: 10, cost_micro_usd: 27430 }))
    const meter = screen.getByTestId('context-usage')
    if (!HOLDS_EDITION_FOLDERS) {
      expect(meter).toHaveTextContent('$0.027')
      expect(within(meter).queryByRole('link')).toBeNull()
      return
    }
    const link = within(meter).getByRole('link', { name: /View costs/ })
    expect(link).toHaveAttribute('href', COST_VIEW!.path)
    expect(link).toHaveTextContent('$0.027')
    expect(
      within(screen.getByTestId('context-usage')).getByRole('link'),
    ).toHaveAttribute('href', COST_VIEW!.path)
  })

  it('keeps the figures without a cost link when the view is denied', () => {
    // A tree without a cost view has none to deny.
    if (HOLDS_EDITION_FOLDERS) {
      const denied = COST_VIEW!.permission
      auth.can = (permission) => permission !== denied
    }
    renderHeader(run({ input_tokens: 10, cost_micro_usd: 27430 }))
    const meter = screen.getByTestId('context-usage')
    expect(meter).toHaveTextContent('$0.027')
    expect(within(meter).queryByRole('link')).toBeNull()
  })

  it('keeps the figures without a cost link when the module is off', () => {
    useModulesStore.getState().setOff(['finops'])
    renderHeader(run({ input_tokens: 10, cost_micro_usd: 27430 }))
    const meter = screen.getByTestId('context-usage')
    expect(meter).toHaveTextContent('$0.027')
    expect(within(meter).queryByRole('link')).toBeNull()
  })

  it('marks a known subtotal as partial when another run has no amount', () => {
    renderHeader([
      run({ input_tokens: 10, output_tokens: 2, cost_micro_usd: 27430 }),
      run({ run_ref: 'run-2', input_tokens: 20, output_tokens: 3 }),
    ])
    for (const id of ['context-usage', 'context-usage']) {
      const meter = screen.getByTestId(id)
      expect(meter).toHaveTextContent('30 in / 5 out tokens')
      expect(meter).toHaveTextContent('$0.0274 (partial)')
    }
  })

  it('totals known amounts across runs without a partial label', () => {
    renderHeader([
      run({ input_tokens: 10, cost_micro_usd: 20000 }),
      run({ run_ref: 'run-2', input_tokens: 20, cost_micro_usd: 30000 }),
    ])
    const meter = screen.getByTestId('context-usage')
    expect(meter).toHaveTextContent('$0.05')
    expect(meter).not.toHaveTextContent('partial')
  })

  it('never turns entirely absent amounts into a zero total', () => {
    renderHeader([
      run({ input_tokens: 10 }),
      run({ run_ref: 'run-2', input_tokens: 20 }),
    ])
    const meter = screen.getByTestId('context-usage')
    expect(meter).toHaveTextContent('cost not reported')
    expect(meter).not.toHaveTextContent('$0')
    expect(meter).not.toHaveTextContent('partial')
    if (HOLDS_EDITION_FOLDERS)
      expect(
        within(meter).getByRole('link', { name: /View costs/ }),
      ).toHaveAttribute('href', COST_VIEW!.path)
    else expect(within(meter).queryByRole('link')).toBeNull()
  })

  it('preserves an explicitly reported zero amount', () => {
    renderHeader(run({ input_tokens: 10, cost_micro_usd: 0 }))
    const meter = screen.getByTestId('context-usage')
    expect(meter).toHaveTextContent('$0.00')
    expect(meter).not.toHaveTextContent('cost not reported')
    expect(meter).not.toHaveTextContent('partial')
  })

  it('shows the cost alone when the tool reported a cost and no tokens', () => {
    renderHeader(run({ cost_micro_usd: 120_000 }))
    const meter = screen.getByTestId('context-usage')
    expect(meter).toHaveTextContent(/^\$0\.12$/)
    expect(meter).not.toHaveTextContent('0 in')
  })

  it.each([
    ['en', en, '{{cost}} (partial)', 'View costs'],
    ['es', es, '{{cost}} (parcial)', 'Ver costes'],
    ['zh', zh, '{{cost}}（部分）', '查看费用'],
    ['ja', ja, '{{cost}}（一部）', '費用を表示'],
    ['de', de, '{{cost}} (teilweise)', 'Kosten ansehen'],
    ['ru', ru, '{{cost}} (частично)', 'Посмотреть расходы'],
    ['fr', fr, '{{cost}} (partiel)', 'Voir les coûts'],
  ])('ships partial and link wording in %s', (_, strings, partial, link) => {
    expect(strings.meter).toHaveProperty('costPartial', partial)
    expect(strings.meter).toHaveProperty('viewCosts', link)
  })

  it('shows the run’s tokens and cost once, not again in the facts line', () => {
    renderHeader(
      run({ input_tokens: 52755, output_tokens: 4, cost_micro_usd: 27430 }),
      live({ cost_micro_usd: 27430 }),
    )
    const usage = screen.getByTestId('context-usage')
    expect(usage).toHaveTextContent('52,755 in / 4 out tokens')
    expect(usage).toHaveTextContent('$0.027')
    expect(screen.getByTestId('narrative-facts')).not.toHaveTextContent('$')
  })

  it('never shows a cost in the facts line beside the meter, even an unknown one', () => {
    renderHeader(
      run({ input_tokens: 7855, output_tokens: 13 }),
      live({ cost_micro_usd: 4200 }),
    )
    expect(screen.getByTestId('context-usage')).toHaveTextContent(
      'cost not reported',
    )
    expect(screen.getByTestId('narrative-facts')).not.toHaveTextContent('$')
  })

  it('says the cost is unknown when the tool reported tokens and no money', () => {
    renderHeader(run({ input_tokens: 7855, output_tokens: 13 }))
    expect(screen.getByTestId('context-usage')).toHaveTextContent(
      'cost not reported',
    )
    expect(screen.getByTestId('context-usage')).not.toHaveTextContent('$0')
  })

  it('shows no meter when the tool reported nothing', () => {
    renderHeader(run())
    expect(screen.queryByTestId('context-usage')).toBeNull()
  })

  it('leaves the cost to the facts line when there is no meter', () => {
    renderHeader(run(), live({ cost_micro_usd: 4200 }))
    expect(screen.queryByTestId('context-usage')).toBeNull()
    expect(screen.getByTestId('narrative-facts')).toHaveTextContent('$')
  })

  it('reads a launched session from its run, an observed one from its live row', () => {
    expect(
      sessionUsage([run()], live({ input_tokens: 9, output_tokens: 1 })),
    ).toBeNull()
    expect(
      sessionUsage([], live({ input_tokens: 9, output_tokens: 1 })),
    ).toEqual({
      input: 9,
      output: 1,
      costMicroUsd: undefined,
      costPartial: false,
    })
  })
})
