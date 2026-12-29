// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A session another person launched is reached under Business oversight for what it is, never
// for what it holds: the engine answers 404 to its conversation, queue, changes, record, ledger
// and the catalog of their own login (readsContent, modules/sessions/run_oversight_record.go).
// Sessions lists such a session to the administrator; opening it must ask none of those reads.
import { renderHook, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClientProvider } from '@tanstack/react-query'
import { createTestQueryClient, mockAuth, renderIntel } from '@/test/intel'
import { stubViewportWidth } from '@/test/viewport'
import { AuthContext } from '@/lib/auth/context'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { ApiError } from '@/lib/api/errors'
import type { RunDTO } from '@/lib/api/sessions/types'
import { useRunQueue } from '@/features/agentops/run-queue'
import { useRunModelName } from '@/features/agentops/model-choices'
import { mergeSessions, sessionLabel } from './provenance'
import type { LiveDTO } from './types'
import {
  useSessionResolution,
  type SessionResolution,
} from './use-session-resolution'
import { WorkSurface } from './work-surface'
import { usePreferencesStore } from '@/stores/preferences'
import './i18n'
import '@/features/agentops/i18n'

const ME = { kind: 'user', user_id: 'u-lena' } as never

const LIVE: LiveDTO = {
  session_ref: 'sess-a',
  live_ref: 'lr-a',
  attribution: 'managed',
  cc_state: 'active',
  input_tokens: 0,
  output_tokens: 0,
  cost_micro_usd: 0,
  event_count: 0,
  tool_call_count: 0,
  first_event_at: '2026-09-18T09:00:00Z',
  last_event_at: '2026-09-18T09:00:10Z',
  duration_seconds: 10,
}

const RUN: RunDTO = {
  process_state: 'running',
  peers: [],
  reads_conversation: true,
  reads_agent_transcripts: true,
  run_ref: 'run-a',
  name: 'nightly',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'running',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: true,
  critical: false,
  provider_driver: 'claude',
  provider_profile_ref: 'ppf_ana',
  live_ref: 'lr-a',
  workspace_ref: 'ws-ana',
  workspace_path: '/srv/olivares/ws-ana',
}

const by = (user: string) =>
  ({ kind: 'user', user_id: `u-${user}`, name: user }) as const

function resolutionOf(run: RunDTO): SessionResolution {
  const session = mergeSessions([LIVE], [run])[0]
  return {
    target: { liveRef: 'lr-a' },
    session,
    live: LIVE,
    runs: [run],
    related: [],
    streamStatus: 'open',
    operateUnknown: false,
    observeUnknown: false,
    loading: false,
    grants: { liveRead: true, runRead: true, runWrite: true, runAdmin: true },
  }
}

const reads = () => ({
  queue: vi
    .spyOn(agentOpsApi, 'queue')
    .mockResolvedValue({ items: [], can_steer: false } as never),
  profileModels: vi
    .spyOn(agentOpsApi, 'profileModels')
    .mockResolvedValue({ state: 'fresh', models: [] } as never),
  changes: vi
    .spyOn(agentOpsApi, 'changes')
    .mockResolvedValue({ files: [], truncated: false } as never),
  activity: vi
    .spyOn(agentOpsApi, 'activity')
    .mockResolvedValue({ agents: [], transcript: 'missing' } as never),
  messages: vi
    .spyOn(agentOpsApi, 'messages')
    .mockResolvedValue({ items: [], has_more: false } as never),
  runEvents: vi
    .spyOn(agentOpsApi, 'runEvents')
    .mockResolvedValue({ items: [], has_more: false } as never),
  // A named profile is an account, so the person's own session also reads its usage.
  getProfile: vi.spyOn(agentOpsApi, 'getProfile').mockImplementation(
    async (ref: string) =>
      ({
        profile_ref: ref,
        name: 'Work login',
        account_name: 'work',
        driver: 'claude',
      }) as never,
  ),
  getAccount: vi
    .spyOn(agentOpsApi, 'getAccount')
    .mockResolvedValue({ usage: [] } as never),
  generateTitle: vi
    .spyOn(agentOpsApi, 'generateTitle')
    .mockResolvedValue({} as never),
})

function renderOpen(run: RunDTO) {
  const resolution = resolutionOf(run)
  return renderIntel(
    <WorkSurface
      sessions={[resolution.session]}
      loading={false}
      address={{
        address: resolution.session.key,
        pane: 'narrative',
        evidence: 'checks',
      }}
      resolution={resolution}
      pinned={new Set()}
      onTogglePin={vi.fn()}
      onOpen={vi.fn()}
      onPane={vi.fn()}
      onEvidence={vi.fn()}
      onOpenDetail={vi.fn()}
    />,
    { auth: { principal: ME, activeTenant: 'tnt-demo' } },
  )
}

beforeEach(() => {
  vi.restoreAllMocks()
  usePreferencesStore.setState({ finishedShown: true })
  stubViewportWidth(1440)
})

describe('Sessions, a session another person launched', () => {
  it('opens on its overview and asks none of its content: conversation, queue, changes, record, login, title', async () => {
    const spy = reads()
    // Untitled, so a session of one's own would be asked for its title.
    renderOpen({ ...RUN, name: '', acts_for: by('ana') })
    await screen.findByTestId('session-narrative')
    await screen.findByTestId('session-context')
    expect(screen.queryByTestId('session-conversation')).toBeNull()
    // Its overview is the thread's body, once: Details beside it does not repeat it.
    expect(screen.getAllByTestId('session-overview')).toHaveLength(1)
    // Its changes and the app it serves are not offered beside it.
    expect(screen.queryByRole('tab', { name: /changes/i })).toBeNull()
    expect(screen.queryByRole('tab', { name: /preview/i })).toBeNull()
    // Give every query a turn to start.
    await new Promise((r) => setTimeout(r, 50))
    const asked = Object.entries(spy)
      .filter(([, read]) => read.mock.calls.length > 0)
      .map(([name]) => name)
    expect(asked).toEqual([])
  })

  it("keeps the person's own session as it was: its conversation, queue, changes, catalog, login and title are read", async () => {
    const spy = reads()
    renderOpen({
      ...RUN,
      name: '',
      provider_profile_ref: 'ppf_lena',
      acts_for: by('lena'),
    })
    expect(
      await screen.findByTestId('session-conversation'),
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(spy.changes).toHaveBeenCalledWith('run-a', expect.anything()),
    )
    await waitFor(() =>
      expect(spy.queue).toHaveBeenCalledWith('run-a', expect.anything()),
    )
    await waitFor(() =>
      expect(spy.profileModels).toHaveBeenCalledWith(
        'ppf_lena',
        expect.anything(),
      ),
    )
    await waitFor(() =>
      expect(spy.getProfile).toHaveBeenCalledWith(
        'ppf_lena',
        expect.anything(),
      ),
    )
    // Details draws the account's usage; one's own session opens Details on Agents.
    await userEvent.setup().click(
      within(screen.getByTestId('session-context')).getByRole('radio', {
        name: 'Details',
      }),
    )
    await waitFor(() =>
      expect(spy.getAccount).toHaveBeenCalledWith(
        'ppf_lena',
        expect.anything(),
      ),
    )
    await waitFor(() =>
      expect(spy.generateTitle).toHaveBeenCalledWith(
        'run-a',
        expect.objectContaining({ if_untitled: true }),
        expect.anything(),
      ),
    )
  })
})

describe("the header's Git of a session another person launched", () => {
  // A folder known only by its path, so the header names it without a workspace read and
  // the header's Git control would mount. The engine answers another person's Git 404, the
  // answer an older server gives a plain folder.
  const notRepository = () =>
    vi
      .spyOn(agentOpsApi, 'gitStatus')
      .mockRejectedValue(new ApiError(404, 'not_found', 'not found'))

  it("reads no Git status and offers no «Initialize Git» for another person's folder", async () => {
    reads()
    const git = notRepository()
    renderOpen({ ...RUN, workspace_ref: undefined, acts_for: by('ana') })
    await screen.findByTestId('session-narrative')
    await new Promise((r) => setTimeout(r, 50))
    expect(git).not.toHaveBeenCalled()
    expect(screen.queryAllByText('Initialize Git')).toEqual([])
  })

  it('still offers «Initialize Git» for one’s own plain folder', async () => {
    reads()
    const git = notRepository()
    renderOpen({ ...RUN, workspace_ref: undefined, acts_for: by('lena') })
    expect(
      (await screen.findAllByText('Initialize Git')).length,
    ).toBeGreaterThan(0)
    expect(git).toHaveBeenCalledWith('run-a', expect.anything())
  })
})

describe('the reads a session view shares', () => {
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={createTestQueryClient()}>
      <AuthContext.Provider
        value={mockAuth({ principal: ME, activeTenant: 'tnt-demo' })}
      >
        {children}
      </AuthContext.Provider>
    </QueryClientProvider>
  )

  // The engine sends the title it cut from their first message: the list replaces it with
  // the person and the folder, and the open session is called the same.
  it("calls another person's open session by them and its folder, and one's own by its title", async () => {
    const folder = vi
      .spyOn(agentOpsApi, 'getWorkspace')
      .mockResolvedValue({ workspace_ref: 'ws-ana', name: 'web-app' } as never)
    const run = vi.spyOn(agentOpsApi, 'getRun')
    const opened = (acts_for: RunDTO['acts_for'], runRef: string) => {
      run.mockResolvedValue({
        ...RUN,
        run_ref: runRef,
        name: '',
        live_ref: undefined,
        provider_profile_ref: undefined,
        title: 'the words of their first message',
        acts_for,
      })
      return renderHook(() => useSessionResolution({ runRef }), { wrapper })
        .result
    }
    const theirs = opened(by('ana'), 'run-a')
    await waitFor(() =>
      expect(sessionLabel(theirs.current.session)).toBe('ana, web-app'),
    )
    expect(JSON.stringify(theirs.current)).not.toContain('the words of')
    folder.mockClear()
    const own = opened(by('lena'), 'run-own')
    await waitFor(() =>
      expect(sessionLabel(own.current.session)).toBe(
        'the words of their first message',
      ),
    )
    expect(folder).not.toHaveBeenCalled()
  })

  it("does not read another person's queue, and reads one's own", async () => {
    const spy = reads()
    renderHook(() => useRunQueue({ ...RUN, acts_for: by('ana') }, true), {
      wrapper,
    })
    renderHook(
      () =>
        useRunQueue({ ...RUN, run_ref: 'run-own', acts_for: by('lena') }, true),
      {
        wrapper,
      },
    )
    await waitFor(() =>
      expect(spy.queue).toHaveBeenCalledWith('run-own', expect.anything()),
    )
    expect(spy.queue).toHaveBeenCalledTimes(1)
  })

  it("asks nothing of the catalog of another person's login, and asks one's own", async () => {
    const spy = reads()
    renderHook(
      () =>
        useRunModelName({
          provider_profile_ref: 'ppf_ana',
          acts_for: by('ana'),
        }),
      {
        wrapper,
      },
    )
    renderHook(
      () =>
        useRunModelName({
          provider_profile_ref: 'ppf_lena',
          acts_for: by('lena'),
        }),
      {
        wrapper,
      },
    )
    await waitFor(() =>
      expect(spy.profileModels).toHaveBeenCalledWith(
        'ppf_lena',
        expect.anything(),
      ),
    )
    expect(spy.profileModels).toHaveBeenCalledTimes(1)
  })
})
