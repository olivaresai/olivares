// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderWithProviders, testUserPrincipal } from '@/test/intel'
import '@/features/agent-tools/i18n'
import '@/features/governance/i18n'
import '@/features/sessions/i18n'
import './i18n'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

import { firstProfileCatalog } from '@/features/agentops/model-catalog'
import { effortAfterModel } from '@/features/agentops/model-choices'
import { AgentToolsView } from '@/features/agent-tools/agent-tools-view'
import { agentToolsApi } from '@/features/agent-tools/api'
import { ProfileSignInDialog } from '@/features/agent-tools/profile-sign-in'
import { governanceApi } from '@/features/governance/api'
import type { ApprovalDTO } from '@/features/governance/types'
import { ConversationApproval } from '@/features/sessions/conversation-approval'
import { mapConversationFrames } from '@/features/sessions/conversation-frames'
import { ConversationOpenScope } from '@/features/sessions/conversation-open'
import { threadParts, WorkRow } from '@/features/sessions/conversation-work'
import { agentOpsApi } from '@/lib/api/sessions/api'
import type { RunDTO } from '@/lib/api/sessions/types'
import { useTenantStore } from '@/stores/tenant'
import {
  ACP_REGISTRY_SESSION_TOOLS,
  FIRST_HOUR_TOOLS,
  orderedSessionTools,
  signInApi,
} from './api'
import { FirstHourSteps } from './first-hour'
import { readinessOf } from './readiness.fixture'

const ANTIGRAVITY_METHODS = [
  { id: 'oauth-personal', label: 'Google account' },
  { id: 'oauth-business', label: 'Gemini Enterprise (organization account)' },
  { id: 'agent-platform', label: 'Vertex AI (Google Cloud)' },
]

describe('Antigravity tier-2 placement and ACP Registry grouping', () => {
  it('places Antigravity in First-Hour and orders New session by the 1.0 launch order without Gemini CLI', () => {
    expect(FIRST_HOUR_TOOLS).toEqual(['claude', 'antigravity', 'opencode'])
    expect(orderedSessionTools().slice(0, 8)).toEqual([
      'claude',
      'antigravity',
      'opencode',
      'kimi-code',
      'codex',
      'grok',
      'qwen-code',
      'mistral-vibe',
    ])
    expect(orderedSessionTools()).not.toContain('gemini-cli')
    expect(ACP_REGISTRY_SESSION_TOOLS.has('gemini-cli')).toBe(true)
    expect(ACP_REGISTRY_SESSION_TOOLS.has('mistral-vibe')).toBe(true)
    expect(ACP_REGISTRY_SESSION_TOOLS.has('antigravity')).toBe(false)
  })

  it('lists Antigravity before Gemini CLI on AI tools, Gemini CLI marked ACP Registry on its row', async () => {
    useTenantStore.setState({ activeTenant: 'tnt-a' })
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(readinessOf({}))
    vi.spyOn(agentToolsApi, 'inventory').mockResolvedValue({
      drivers: ['antigravity', 'gemini-cli'],
      inventory: {
        installed: [
          {
            driver: 'gemini-cli',
            version: '0.62.0',
            state: 'installed',
            executable: '/managed/gemini',
          },
          {
            driver: 'antigravity',
            version: '1.5.0',
            state: 'installed',
            executable: '/managed/agy_acp_server.par',
          },
        ],
        leftovers: [],
      },
      read_only: false,
      jobs: [],
    })
    vi.spyOn(agentToolsApi, 'pins').mockResolvedValue({ pins: [] })
    vi.spyOn(agentToolsApi, 'providers').mockResolvedValue({ providers: [] })
    vi.spyOn(signInApi, 'status').mockImplementation(async (driver) => ({
      driver,
      installed: true,
      signed_in: false,
    }))

    renderWithProviders(<AgentToolsView />, {
      auth: {
        isSuperadmin: true,
        can: () => false,
        activeTenant: 'tnt-a',
      },
    })

    const agy = await screen.findByTestId('tool-antigravity')
    const gem = await screen.findByTestId('tool-gemini-cli')
    expect(
      agy.compareDocumentPosition(gem) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
    expect(within(gem).getByText('ACP Registry')).toBeInTheDocument()
    expect(within(agy).queryByText('ACP Registry')).toBeNull()
  })

  it('does not poll retired gemini-cli status on FirstHourSteps mount while polling Antigravity', async () => {
    vi.restoreAllMocks()
    useTenantStore.setState({ activeTenant: 'tnt-a' })
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(readinessOf({}))
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [],
      has_more: false,
    })
    const statusSpy = vi
      .spyOn(signInApi, 'status')
      .mockImplementation(async (driver) => ({
        driver,
        installed: false,
        signed_in: false,
      }))

    renderWithProviders(<FirstHourSteps />, {
      auth: {
        isSuperadmin: true,
        can: () => true,
        activeTenant: 'tnt-a',
      },
    })

    await waitFor(() =>
      expect(statusSpy).toHaveBeenCalledWith(
        'antigravity',
        'tnt-a',
        expect.any(AbortSignal),
      ),
    )
    expect(statusSpy).not.toHaveBeenCalledWith(
      'gemini-cli',
      expect.anything(),
      expect.anything(),
    )
  })
})

describe('Antigravity 4-method sign-in UX', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    useTenantStore.setState({ activeTenant: 'tnt-a' })
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(readinessOf({}))
    vi.spyOn(signInApi, 'status').mockResolvedValue({
      driver: 'antigravity',
      installed: true,
      signed_in: false,
      methods: ANTIGRAVITY_METHODS,
    })
  })

  it('supports Google OAuth redirect-URL paste, Vertex AI project/location, and Gemini API key', async () => {
    const user = userEvent.setup()
    const startSpy = vi.spyOn(signInApi, 'start').mockResolvedValue({
      id: 'si-agy-1',
      driver: 'antigravity',
      state: 'needs_code',
      url: 'https://accounts.google.com/o/oauth2/v2/auth?state=agy123',
    })
    const codeSpy = vi.spyOn(signInApi, 'code').mockResolvedValue({
      id: 'si-agy-1',
      driver: 'antigravity',
      state: 'signed_in',
    })

    renderWithProviders(
      <ProfileSignInDialog
        driver="antigravity"
        name="Antigravity"
        tenant="tnt-a"
        onOpenChange={() => undefined}
      />,
      {
        auth: {
          isSuperadmin: true,
          can: (p) => p === 'sessions:provider:write',
          activeTenant: 'tnt-a',
        },
      },
    )

    const dialog = await screen.findByRole('dialog', {
      name: /Sign in to Antigravity/,
    })
    expect(
      await within(dialog).findByRole('radio', { name: 'Google account' }),
    ).toBeChecked()
    expect(
      within(dialog).getByRole('radio', {
        name: 'Gemini Enterprise (organization account)',
      }),
    ).toBeInTheDocument()
    expect(
      within(dialog).getByRole('radio', {
        name: 'Vertex AI (Google Cloud)',
      }),
    ).toBeInTheDocument()

    // Method 4: API key form opens in-dialog on Gemini provider.
    await user.click(within(dialog).getByText('Other ways'))
    await user.click(
      within(dialog).getByRole('button', { name: 'Use an API key instead' }),
    )
    expect(within(dialog).getByText('Gemini')).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    // Method 3: Vertex AI requires Google Cloud project ID and forwards project + region.
    await user.click(
      within(dialog).getByRole('radio', { name: 'Vertex AI (Google Cloud)' }),
    )
    const continueBtn = within(dialog).getByRole('button', { name: 'Continue' })
    expect(continueBtn).toBeDisabled()
    await user.type(
      within(dialog).getByLabelText('Google Cloud project ID'),
      'acme-vertex-prod',
    )
    await user.type(
      within(dialog).getByLabelText('Google Cloud region'),
      'europe-west4',
    )
    expect(continueBtn).toBeEnabled()
    await user.click(continueBtn)
    await waitFor(() =>
      expect(startSpy).toHaveBeenCalledWith(
        'antigravity',
        'tnt-a',
        undefined,
        undefined,
        'agent-platform',
        { gcp_project: 'acme-vertex-prod', gcp_location: 'europe-west4' },
      ),
    )

    // Redirect-URL paste step shows clear localhost callback guidance and relays full URL.
    const callbackInput = await within(dialog).findByLabelText(
      'Callback address from the browser',
    )
    const redirectUrl =
      'http://localhost:41923/oauth-callback?code=4/0AeanS0&state=agy123'
    await user.type(callbackInput, redirectUrl)
    await user.click(within(dialog).getByRole('button', { name: 'Continue' }))
    await waitFor(() =>
      expect(codeSpy).toHaveBeenCalledWith('si-agy-1', redirectUrl),
    )
  })
})

describe('Gemini 4 per-model thought_level catalog and clamping', () => {
  it('enables xhigh on Neon, Hydrogen and Orchestrators and clamps Carbon, Argon and Flash to high', () => {
    const catalog = firstProfileCatalog('antigravity')
    expect(catalog.default_model).toBe('gemini-4-neon')
    const byId = new Map(catalog.models.map((m) => [m.id, m]))
    for (const id of [
      'gemini-4-neon',
      'gemini-4-hydrogen',
      'gemini-pro-orchestrator-neon',
      'gemini-pro-orchestrator',
      'gemini-pro-orchestrator-argon',
    ]) {
      expect(byId.get(id)?.effort_levels).toEqual([
        'low',
        'medium',
        'high',
        'xhigh',
      ])
      expect(byId.get(id)?.default_effort).toBe('high')
    }
    for (const id of [
      'gemini-4-carbon',
      'gemini-4-argon',
      'gemini-3.8-flash',
    ]) {
      expect(byId.get(id)?.effort_levels).toEqual(['low', 'medium', 'high'])
      expect(byId.get(id)?.default_effort).toBe('high')
    }

    expect(
      effortAfterModel('antigravity', catalog, 'gemini-4-neon', '', 'xhigh'),
    ).toBe('xhigh')
    expect(
      effortAfterModel('antigravity', catalog, 'gemini-4-carbon', '', 'xhigh'),
    ).toBe('')
    expect(
      effortAfterModel('antigravity', catalog, 'gemini-4-carbon', '', 'high'),
    ).toBe('high')
  })
})

describe('Antigravity ACP conversation frames and approvals', () => {
  it('maps thoughts, PascalCase CommandLine/combinedOutput/exitCode, diffs and start_subagent rows', async () => {
    const user = userEvent.setup()
    const lines = [
      JSON.stringify({
        jsonrpc: '2.0',
        method: 'session/update',
        params: {
          update: {
            sessionUpdate: 'agent_thought_chunk',
            messageId: 'msg-1',
            content: { type: 'text', text: 'Checking repository layout. ' },
          },
        },
      }),
      JSON.stringify({
        jsonrpc: '2.0',
        method: 'session/update',
        params: {
          update: {
            sessionUpdate: 'agent_thought_chunk',
            messageId: 'msg-1',
            content: { type: 'text', text: 'Running unit tests next.' },
          },
        },
      }),
      JSON.stringify({
        jsonrpc: '2.0',
        method: 'session/update',
        params: {
          update: {
            sessionUpdate: 'tool_call',
            toolCallId: 'call-cmd-1',
            title: 'run_command',
            kind: 'execute',
            status: 'in_progress',
            rawInput: {
              CommandLine: 'go test ./...',
              WorkingDirectory: '/srv/work/app',
            },
          },
        },
      }),
      JSON.stringify({
        jsonrpc: '2.0',
        method: 'session/update',
        params: {
          update: {
            sessionUpdate: 'tool_call_update',
            toolCallId: 'call-cmd-1',
            status: 'completed',
            rawOutput: {
              combinedOutput: 'ok  \texample.com/app\t0.014s',
              exitCode: 0,
            },
          },
        },
      }),
      JSON.stringify({
        jsonrpc: '2.0',
        method: 'session/update',
        params: {
          update: {
            sessionUpdate: 'tool_call',
            toolCallId: 'call-edit-1',
            title: 'edit_file',
            kind: 'edit',
            status: 'completed',
            rawInput: {
              TargetFile: '/srv/work/app/main.go',
              Target: 'oldLine()',
              Replacement: 'newLine()',
            },
          },
        },
      }),
      JSON.stringify({
        jsonrpc: '2.0',
        method: 'session/update',
        params: {
          update: {
            sessionUpdate: 'tool_call',
            toolCallId: 'call-sub-1',
            title: 'start_subagent',
            kind: 'other',
            status: 'completed',
            rawInput: {
              Role: 'Database Debugger',
              TypeName: 'research',
              Prompt: 'Inspect migration indexes',
            },
          },
        },
      }),
    ]

    const items = mapConversationFrames(lines)
    expect(items[0]).toMatchObject({
      kind: 'thought',
      thinkingText: 'Checking repository layout. Running unit tests next.',
    })
    expect(items[1]).toMatchObject({
      kind: 'tool',
      toolKind: 'command',
      toolCommand: 'go test ./...',
      toolExitCode: 0,
      toolResultText: 'ok  \texample.com/app\t0.014s',
    })
    expect(items[2]).toMatchObject({
      kind: 'tool',
      toolKind: 'edit',
      toolPath: '/srv/work/app/main.go',
      toolDiff: { added: 1, removed: 1, lines: ['-oldLine()', '+newLine()'] },
    })
    expect(items[3]).toMatchObject({
      kind: 'tool',
      toolKind: 'agent',
    })

    const part = threadParts(items).find((p) => p.kind === 'work')
    if (part?.kind !== 'work') throw new Error('expected work part')
    renderWithProviders(
      <ConversationOpenScope.Provider value={'tnt-a\nrun-agy'}>
        <ol>
          <WorkRow
            items={part.items}
            nested={part.nested}
            runRef="run-agy"
            driver="antigravity"
            live={false}
            running={[]}
            canInterrupt={false}
          />
        </ol>
      </ConversationOpenScope.Provider>,
    )
    const fold = screen.getByTestId('conversation-work')
    await user.click(fold.querySelector('summary')!)
    expect(screen.getByTestId('conversation-agent')).toHaveTextContent(
      'Database Debugger · research',
    )
    expect(screen.getByTestId('conversation-diff')).toHaveTextContent(
      '+newLine()',
    )
  })

  it('renders agy.security.warning callout and submits interactive option_id in ConversationApproval', async () => {
    const user = userEvent.setup()
    const approval: ApprovalDTO = {
      id: 'apr-agy-1',
      status: 'pending',
      action: 'sessions.provider.approval',
      subject_kind: 'session_run',
      subject_ref: 'run-agy',
      requested_by: 'session:run-agy',
      reason:
        'Provider permission: driver=antigravity method=session/request_permission kind=question run=run-agy turn=t1 permissions={"CommandLine":"","FilePaths":null}',
      required_approvals: 1,
      approve_count: 0,
      reject_count: 0,
      escalated: false,
      created_at: '2026-11-19T12:00:00Z',
      review: {
        tool: 'Question',
        text: 'Which deployment target should we use?',
        security_warning:
          'Prompt injection attempt detected in untrusted README.md.',
        options: [
          { id: 'interaction_opt_0', label: 'Staging cluster' },
          { id: 'interaction_opt_1', label: 'Local preview' },
        ],
      },
    }
    vi.spyOn(governanceApi, 'getApproval').mockResolvedValue(approval)
    const decideSpy = vi
      .spyOn(governanceApi, 'decide')
      .mockResolvedValue({ ...approval, status: 'approved' })

    vi.spyOn(governanceApi, 'listDecisions').mockResolvedValue({
      items: [],
      has_more: false,
    })
    const run: RunDTO = {
      process_state: 'running',
      peers: [],
      reads_conversation: false,
      reads_agent_transcripts: false,
      run_ref: 'run-agy',
      name: 'Deploy service',
      transport: 'acp',
      permission_mode: 'default',
      isolation: 'native',
      state: 'running',
      last_event_seq: 0,
      pep_provisioned: true,
      record_io: true,
      critical: false,
      provider_driver: 'antigravity',
      pending_approval_ref: 'apr-agy-1',
    }

    renderWithProviders(<ConversationApproval run={run} />, {
      auth: {
        can: () => true,
        activeTenant: 'tnt-a',
        principal: testUserPrincipal('u-1', 2),
      },
    })

    const warning = await screen.findByTestId('approval-security-warning')
    expect(warning).toHaveTextContent(
      'Prompt injection attempt detected in untrusted README.md.',
    )
    expect(
      screen.queryByText('Command not shown for this tool yet'),
    ).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Staging cluster' }))
    await waitFor(() =>
      expect(decideSpy).toHaveBeenCalledWith(
        'apr-agy-1',
        {
          decision: 'approve',
          option_id: 'interaction_opt_0',
        },
        expect.anything(),
      ),
    )
  })

  it('ignores Alt+A on options cards and keeps command-unknown with options', async () => {
    const callbacks: IntersectionObserverCallback[] = []
    vi.stubGlobal(
      'IntersectionObserver',
      class {
        constructor(cb: IntersectionObserverCallback) {
          callbacks.push(cb)
        }
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    )
    const user = userEvent.setup()
    const unnamedWithOptionsAndWarning: ApprovalDTO = {
      id: 'apr-agy-unnamed',
      status: 'pending',
      action: 'sessions.provider.approval',
      subject_kind: 'session_run',
      subject_ref: 'run-agy',
      requested_by: 'session:run-agy',
      reason:
        'Provider permission: driver=antigravity method=session/request_permission kind=tool_call_permission run=run-agy turn=t2 permissions={"Permissions":["interaction_0"],"CommandLine":"","FilePaths":null}',
      required_approvals: 1,
      approve_count: 0,
      reject_count: 0,
      escalated: false,
      created_at: '2026-11-19T12:05:00Z',
      review: {
        tool: 'Question',
        text: 'Agent-supplied prompt text',
        security_warning: 'Untrusted content warning.',
        options: [
          { id: 'interaction_0', label: 'Option A' },
          { id: 'interaction_1', label: 'Option B' },
        ],
      },
    }
    vi.spyOn(governanceApi, 'getApproval').mockResolvedValue(
      unnamedWithOptionsAndWarning,
    )
    const decideSpy = vi.spyOn(governanceApi, 'decide').mockResolvedValue({
      ...unnamedWithOptionsAndWarning,
      status: 'approved',
    })
    decideSpy.mockClear()
    vi.spyOn(governanceApi, 'listDecisions').mockResolvedValue({
      items: [],
      has_more: false,
    })
    const run: RunDTO = {
      process_state: 'running',
      peers: [],
      reads_conversation: false,
      reads_agent_transcripts: false,
      run_ref: 'run-agy',
      name: 'Audit run',
      transport: 'acp',
      permission_mode: 'default',
      isolation: 'native',
      state: 'running',
      last_event_seq: 0,
      pep_provisioned: true,
      record_io: true,
      critical: false,
      provider_driver: 'antigravity',
      pending_approval_ref: 'apr-agy-unnamed',
    }
    try {
      renderWithProviders(<ConversationApproval run={run} />, {
        auth: {
          can: () => true,
          activeTenant: 'tnt-a',
          principal: testUserPrincipal('u-1', 2),
        },
      })
      // Both the security warning Notice AND command-unknown must render for tool_call_permission!
      const notice = await screen.findByTestId('approval-security-warning')
      expect(notice).toHaveAttribute('data-slot', 'notice')
      expect(
        screen.getByText('Command not shown for this tool yet'),
      ).toBeInTheDocument()

      // Mark card fully in view and press Alt+A: must NOT call decide() without an option_id!
      act(() => {
        for (const cb of callbacks) {
          cb(
            [{ intersectionRatio: 1 } as IntersectionObserverEntry],
            {} as IntersectionObserver,
          )
        }
      })
      await user.keyboard('{Alt>}a{/Alt}')
      expect(decideSpy).not.toHaveBeenCalled()
    } finally {
      vi.unstubAllGlobals()
      vi.restoreAllMocks()
    }
  })
})
