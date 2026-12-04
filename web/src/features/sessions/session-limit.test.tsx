// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A turn the tool ended on a limit: the header says "Out of quota until HH:MM" and offers
// Move to. A session that is still running is stopped first, because the engine moves
// only a stopped one; a rate limit is told but not moved.
import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const { api, toast, auth } = vi.hoisted(() => ({
  auth: { activeTenant: 't1' as string | null, can: () => true },
  api: {
    listProfiles: vi.fn(),
    limitResumeSettings: vi.fn(),
    setLimitResumeSettings: vi.fn(),
    resumeAtReset: vi.fn(),
    cancelResumeAtReset: vi.fn(),
    snooze: vi.fn(),
    move: vi.fn(),
    stop: vi.fn(),
    handoffPreview: vi.fn(),
    handoff: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => auth,
}))
vi.mock('@/lib/api/sessions/auth-boundary', () => ({
  useAuthBoundary: () => ({ epoch: 1 }),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: api,
}))
vi.mock('@/components/ui/toaster', () => ({ toast }))
const server = vi.hoisted(() => ({
  answer: { isSuccess: false, data: undefined } as {
    isSuccess: boolean
    data?: Record<string, unknown>
  },
}))
vi.mock('@/lib/hooks/use-server-info', async (orig) => ({
  ...(await orig<typeof import('@/lib/hooks/use-server-info')>()),
  useServerInfo: () => server.answer,
}))

import type { RunDTO } from '@/lib/api/sessions/types'
import type { Capability } from './provenance'
import { LimitNotice } from './session-limit'
import { LimitResumePreference } from './limit-resume-preference'
import { limitSentence } from './session-limit-text'
import i18n from 'i18next'
import './i18n'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

const caps = (...available: Capability['id'][]): Capability[] =>
  available.map((id) => ({ id, available: true }))

const run = (over: Partial<RunDTO> = {}) =>
  ({
    run_ref: 'run_1',
    state: 'running',
    transport: 'stream-json',
    provider_driver: 'claude',
    provider_profile_ref: 'ppf_a',
    claude_session_id: 'sid-1',
    limit: {
      kind: 'usage',
      resets_at: new Date(Date.now() + 90 * 60_000).toISOString(),
      account_ref: 'ppf_a',
    },
    ...over,
  }) as unknown as RunDTO

function show(ui: React.ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

beforeEach(() => {
  vi.clearAllMocks()
  server.answer = {
    isSuccess: true,
    data: { edition: 'enterprise', licensed_edition: 'engineer' },
  }
  auth.activeTenant = 't1'
  api.limitResumeSettings.mockResolvedValue({ automatic: false })
  api.listProfiles.mockResolvedValue({
    items: [
      {
        profile_ref: 'ppf_a',
        driver: 'claude',
        display_name: 'Account A',
        state: 'active',
        local_environment: true,
        operable: true,
        environment_ref: 'env1',
      },
      {
        profile_ref: 'ppf_b',
        driver: 'claude',
        display_name: 'Account B',
        state: 'active',
        local_environment: true,
        operable: true,
        environment_ref: 'env1',
      },
    ],
    has_more: false,
  })
  api.stop.mockResolvedValue({})
  api.move.mockResolvedValue({})
})

describe('limitSentence', () => {
  const t = i18n.getFixedT('en', 'sessions')
  const now = new Date(2026, 9, 14, 12, 0)
  it('names the reset time, with the day when it is not today', () => {
    const today = new Date(2026, 9, 14, 15, 45)
    const later = new Date(2026, 9, 15, 9, 30)
    expect(
      limitSentence({ kind: 'usage', resets_at: today.toISOString() }, t, now),
    ).toBe(
      `Out of quota until ${today.toLocaleString('en', { hourCycle: 'h23', hour: '2-digit', minute: '2-digit' })}`,
    )
    expect(
      limitSentence({ kind: 'usage', resets_at: later.toISOString() }, t, now),
    ).toBe(
      `Out of quota until ${later.toLocaleString('en', { hourCycle: 'h23', dateStyle: 'short', timeStyle: 'short' })}`,
    )
  })
  it('uses the chosen language for the reset date', async () => {
    const later = new Date(2026, 9, 15, 9, 30)
    // A language switch fetches that language's auth dictionary, which this test does
    // not use. It answers empty, so the test reads nothing from the tree
    // (src/test/disk-reads.ts).
    const online = globalThis.fetch
    const dictionaries = vi.spyOn(globalThis, 'fetch')
    dictionaries.mockImplementation((input, init) => {
      if (!/\/(i18n|locales)\//.test(String(input))) return online(input, init)
      return Promise.resolve(new Response('{}'))
    })
    try {
      await i18n.changeLanguage('de')
      const expected = new Intl.DateTimeFormat('de', {
        dateStyle: 'short',
        timeStyle: 'short',
        hourCycle: 'h23',
      }).format(later)
      expect(
        limitSentence(
          { kind: 'usage', resets_at: later.toISOString() },
          t,
          now,
        ),
      ).toBe(`Out of quota until ${expected}`)
    } finally {
      await i18n.changeLanguage('en')
      dictionaries.mockRestore()
    }
  })
  it('says what it knows when the tool named no time', () => {
    expect(limitSentence({ kind: 'usage' }, t, now)).toBe('Out of quota')
    expect(limitSentence({ kind: 'usage', resets_at: 'soon' }, t, now)).toBe(
      'Out of quota',
    )
    expect(limitSentence({ kind: 'rate' }, t, now)).toBe(
      'Rate limited by the provider. Try again in a moment.',
    )
  })
  it('resolves its keys from the sessions bundle whatever namespace t is bound to', () => {
    const common = i18n.getFixedT('en', 'common')
    expect(limitSentence({ kind: 'usage' }, common, now)).toBe('Out of quota')
    expect(limitSentence({ kind: 'rate' }, common, now)).toBe(
      'Rate limited by the provider. Try again in a moment.',
    )
    const today = new Date(2026, 9, 14, 15, 45)
    expect(
      limitSentence(
        { kind: 'usage', resets_at: today.toISOString() },
        common,
        now,
      ),
    ).toBe(
      `Out of quota until ${today.toLocaleString('en', { hourCycle: 'h23', hour: '2-digit', minute: '2-digit' })}`,
    )
  })
})

describe('LimitNotice', () => {
  it('shows nothing once the limit has lifted', () => {
    show(
      <LimitNotice
        run={run({
          limit: {
            kind: 'usage',
            resets_at: new Date(Date.now() - 60_000).toISOString(),
          },
        })}
        caps={caps('stop')}
      />,
    )
    expect(screen.queryByTestId('thread-limit')).toBeNull()
  })

  it('shows nothing for a session with no limit', () => {
    show(<LimitNotice run={run({ limit: undefined })} caps={caps('stop')} />)
    expect(screen.queryByTestId('thread-limit')).toBeNull()
  })

  it('tells when the session stopped but the move failed', async () => {
    const user = userEvent.setup()
    api.move.mockRejectedValueOnce(new Error('no'))
    show(<LimitNotice run={run()} caps={caps('stop')} />)
    await user.click(screen.getByRole('button', { name: 'Move to…' }))
    await user.click(await screen.findByRole('combobox', { name: 'Account' }))
    await user.click(await screen.findByRole('option', { name: /Account B/ }))
    await user.click(screen.getByRole('button', { name: 'Move' }))
    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith(
        'The session was stopped, but the move failed. Try the move again.',
      ),
    )
    expect(api.stop).toHaveBeenCalledTimes(1)
  })

  it('stops a running session, then moves it to the chosen account', async () => {
    const user = userEvent.setup()
    show(<LimitNotice run={run()} caps={caps('stop')} />)
    expect(screen.getByTestId('thread-limit')).toHaveTextContent(
      /Out of quota until/,
    )
    await user.click(screen.getByRole('button', { name: 'Move to…' }))
    expect(
      await screen.findByText(/it is stopped first, then moved/),
    ).toBeInTheDocument()
    await user.click(await screen.findByRole('combobox', { name: 'Account' }))
    await user.click(await screen.findByRole('option', { name: /Account B/ }))
    await user.click(screen.getByRole('button', { name: 'Move' }))
    await waitFor(() =>
      expect(api.move).toHaveBeenCalledWith('run_1', 'ppf_b', { tenant: 't1' }),
    )
    expect(api.stop).toHaveBeenCalledTimes(1)
    expect(api.stop.mock.calls[0][0]).toBe('run_1')
    expect(api.stop.mock.invocationCallOrder[0]).toBeLessThan(
      api.move.mock.invocationCallOrder[0],
    )
  })

  it('moves a stopped session without stopping it', async () => {
    const user = userEvent.setup()
    show(<LimitNotice run={run({ state: 'stopped' })} caps={caps('resume')} />)
    await user.click(screen.getByRole('button', { name: 'Move to…' }))
    expect(screen.queryByText(/it is stopped first/)).toBeNull()
    await user.click(await screen.findByRole('combobox', { name: 'Account' }))
    await user.click(await screen.findByRole('option', { name: /Account B/ }))
    await user.click(screen.getByRole('button', { name: 'Move' }))
    await waitFor(() =>
      expect(api.move).toHaveBeenCalledWith('run_1', 'ppf_b', { tenant: 't1' }),
    )
    expect(api.stop).not.toHaveBeenCalled()
  })

  it('offers no move for a rate limit, a tool that cannot move, or a person who cannot control it', () => {
    const { unmount } = show(
      <LimitNotice
        run={run({ limit: { kind: 'rate', account_ref: 'ppf_a' } })}
        caps={caps('stop')}
      />,
    )
    expect(screen.getByTestId('thread-limit')).toHaveTextContent(
      'Rate limited by the provider',
    )
    expect(screen.queryByRole('button', { name: 'Move to…' })).toBeNull()
    unmount()

    const other = show(
      <LimitNotice
        run={run({ provider_driver: 'codex' })}
        caps={caps('stop')}
      />,
    )
    expect(screen.getByTestId('thread-limit')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Move to…' })).toBeNull()
    other.unmount()

    show(<LimitNotice run={run()} caps={[]} />)
    expect(screen.queryByRole('button', { name: 'Move to…' })).toBeNull()
  })
})

it('offers a server-owned wait and snooze only for a usage reset', () => {
  show(<LimitNotice run={run()} caps={caps('resume', 'stop')} />)
  expect(
    screen.getByRole('button', { name: 'Resume at reset' }),
  ).toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Snooze until reset' }),
  ).toBeInTheDocument()
})

it('schedules the same session on the server', async () => {
  api.resumeAtReset.mockResolvedValue({})
  show(<LimitNotice run={run()} caps={caps('stop')} />)
  await userEvent.click(screen.getByRole('button', { name: 'Resume at reset' }))
  expect(api.resumeAtReset).toHaveBeenCalledWith('run_1', { tenant: 't1' })
})

// A schedule paused offline is stored in the tenant it was asked in: the tenant travels
// in the mutation's variables, not in the closure react-query refreshes on a render.
it('keeps the tenant a paused schedule was asked in across a switch', async () => {
  api.resumeAtReset.mockResolvedValue({})
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const tree = () => (
    <QueryClientProvider client={qc}>
      <LimitNotice run={run()} caps={caps('stop')} />
    </QueryClientProvider>
  )
  const view = render(tree())
  onlineManager.setOnline(false)
  try {
    await userEvent.click(
      screen.getByRole('button', { name: 'Resume at reset' }),
    )
    expect(api.resumeAtReset).not.toHaveBeenCalled()

    auth.activeTenant = 't2'
    view.rerender(tree())
    act(() => onlineManager.setOnline(true))

    await waitFor(() =>
      expect(api.resumeAtReset).toHaveBeenCalledWith('run_1', {
        tenant: 't1',
      }),
    )
  } finally {
    onlineManager.setOnline(true)
  }
})

it('cancels a stored schedule', async () => {
  api.cancelResumeAtReset.mockResolvedValue({})
  show(
    <LimitNotice
      run={run({ resume_at: new Date(Date.now() + 90 * 60_000).toISOString() })}
      caps={caps('resume')}
    />,
  )
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(api.cancelResumeAtReset).toHaveBeenCalledWith('run_1', {
    tenant: 't1',
  })
})

it('snoozes to the provider reset without scheduling a message', async () => {
  api.snooze.mockResolvedValue({})
  const limited = run()
  show(<LimitNotice run={limited} caps={caps('stop')} />)
  await userEvent.click(
    screen.getByRole('button', { name: 'Snooze until reset' }),
  )
  expect(api.snooze).toHaveBeenCalledWith('run_1', limited.limit!.resets_at, {
    tenant: 't1',
  })
  expect(api.resumeAtReset).not.toHaveBeenCalled()
})

it('stores the automatic preference on the server', async () => {
  api.setLimitResumeSettings.mockResolvedValue({ automatic: true })
  show(<LimitNotice run={run()} caps={caps('stop')} />)
  await userEvent.click(
    await screen.findByRole('checkbox', {
      name: 'Resume automatically when a limit resets',
    }),
  )
  expect(api.setLimitResumeSettings).toHaveBeenCalledWith(
    true,
    expect.any(Object),
  )
})

it('offers no schedule when the usage reset is unknown', () => {
  show(
    <LimitNotice run={run({ limit: { kind: 'usage' } })} caps={caps('stop')} />,
  )
  expect(
    screen.queryByRole('button', { name: 'Resume at reset' }),
  ).not.toBeInTheDocument()
})

it('offers resume for an ordinary session with its default worker scope', () => {
  show(
    <LimitNotice
      run={run({
        work_scope: {
          role: 'worker',
          workspace_id: '01a18905-54ed-7d17-a82e-64a6fccff8f5',
        },
      })}
      caps={caps('stop')}
    />,
  )
  expect(
    screen.getByRole('button', { name: 'Resume at reset' }),
  ).toBeInTheDocument()
})

it('waits for a tenant before reading automatic resume preferences', async () => {
  auth.activeTenant = null
  const client = new QueryClient()
  const content = () => (
    <QueryClientProvider client={client}>
      <LimitResumePreference />
    </QueryClientProvider>
  )
  const view = render(content())
  expect(api.limitResumeSettings).not.toHaveBeenCalled()
  expect(screen.queryByRole('checkbox')).toBeNull()

  auth.activeTenant = 't1'
  view.rerender(content())
  await waitFor(() => expect(api.limitResumeSettings).toHaveBeenCalledOnce())
  expect(await screen.findByRole('checkbox')).not.toBeChecked()
})

// Continuing a session after its usage limit resets is Olivares AI Engineer (EDITIONS.md
// U3): below it the engine refuses a resume scheduled for the reset and the automatic
// setting turned on, and keeps cancelling and turning off open.
describe('resume after a limit reset, by edition', () => {
  it('withholds scheduling and stored preferences while the licence is unanswered', () => {
    server.answer = { isSuccess: false }
    show(<LimitNotice run={run()} caps={caps('resume')} />)
    expect(screen.queryByRole('checkbox')).toBeNull()
    expect(
      screen.queryByRole('button', { name: /resume at reset/i }),
    ).toBeNull()
    expect(api.limitResumeSettings).not.toHaveBeenCalled()
    expect(api.resumeAtReset).not.toHaveBeenCalled()
  })

  const community = () => {
    server.answer = { isSuccess: true, data: { edition: 'community' } }
  }
  const engineer = () => {
    server.answer = {
      isSuccess: true,
      data: {
        edition: 'enterprise',
        licensed_edition: 'engineer',
        license: { status: 'valid' },
      },
    }
  }
  const automatic = { name: 'Resume automatically when a limit resets' }

  it('Community offers no Resume at reset, and no automatic setting while it is off', async () => {
    community()
    show(<LimitNotice run={run()} caps={caps('resume', 'stop')} />)
    await waitFor(() => expect(api.limitResumeSettings).toHaveBeenCalled())
    expect(screen.queryByRole('button', { name: 'Resume at reset' })).toBeNull()
    expect(screen.queryByRole('checkbox', automatic)).toBeNull()
    // Snoozing to the reset is the inbox's, in every edition.
    expect(
      screen.getByRole('button', { name: 'Snooze until reset' }),
    ).toBeInTheDocument()
  })

  it('Community shows the automatic setting while it is on, and it leaves once turned off', async () => {
    community()
    api.limitResumeSettings.mockResolvedValue({ automatic: true })
    api.setLimitResumeSettings.mockResolvedValue({ automatic: false })
    show(<LimitResumePreference />)
    const box = await screen.findByRole('checkbox', automatic)
    expect(box).toBeChecked()
    await userEvent.click(box)
    expect(api.setLimitResumeSettings).toHaveBeenCalledWith(
      false,
      expect.any(Object),
    )
    await waitFor(() =>
      expect(screen.queryByRole('checkbox', automatic)).toBeNull(),
    )
  })

  it('Community keeps Cancel for a resume scheduled before', async () => {
    community()
    api.cancelResumeAtReset.mockResolvedValue({})
    show(
      <LimitNotice
        run={run({
          resume_at: new Date(Date.now() + 90 * 60_000).toISOString(),
        })}
        caps={caps('resume')}
      />,
    )
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(api.cancelResumeAtReset).toHaveBeenCalledWith('run_1', {
      tenant: 't1',
    })
    expect(screen.queryByRole('button', { name: 'Resume at reset' })).toBeNull()
  })

  it('Engineer offers Resume at reset and the automatic setting while it is off', async () => {
    engineer()
    show(<LimitNotice run={run()} caps={caps('resume', 'stop')} />)
    expect(
      screen.getByRole('button', { name: 'Resume at reset' }),
    ).toBeInTheDocument()
    expect(await screen.findByRole('checkbox', automatic)).not.toBeChecked()
  })
})
