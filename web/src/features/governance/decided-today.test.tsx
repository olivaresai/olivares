// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// «Decided today» on a page left open across midnight. The poll alone keeps the bound it
// was built with and, with an unchanged answer, never paints again: yesterday's
// decisions stayed under «Decided today». The new day must ask from the new midnight.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { createQueryClient } from '@/lib/api/query'
import type { ApprovalDTO } from './types'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: 't1', can: () => true }),
}))
const api = vi.hoisted(() => ({ listDecidedApprovals: vi.fn() }))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, governanceApi: api }
})
// The request cell reads sessions and member names; this test is about the day bound.
vi.mock('./approval-preview', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./approval-preview')>()
  return {
    ...actual,
    ApprovalRequestCell: ({ approval }: { approval: ApprovalDTO }) => (
      <span>{approval.reason}</span>
    ),
  }
})

import { DecidedToday } from './decided-today'

const POLL_MS = 12_000

const lateYesterday: ApprovalDTO = {
  id: 'apr-late',
  action: 'claude.tool.use',
  subject_kind: 'claude.tool',
  requested_by: 'user:ana',
  reason: 'Rotate the staging key',
  status: 'approved',
  required_approvals: 1,
  approve_count: 1,
  reject_count: 0,
  escalated: false,
  decided_at: new Date(2026, 10, 16, 23, 50).toISOString(),
  decided_by: [
    { user_id: 'u-ana', display_name: 'Ana Ruiz', decision: 'approve' },
  ],
}

const flush = () => act(() => vi.advanceTimersByTimeAsync(0))

describe('Decided today across midnight', () => {
  beforeEach(() => {
    vi.useFakeTimers({
      toFake: [
        'setTimeout',
        'clearTimeout',
        'setInterval',
        'clearInterval',
        'Date',
      ],
    })
    vi.setSystemTime(new Date(2026, 10, 16, 23, 59, 30))
  })
  afterEach(() => {
    vi.useRealTimers()
    api.listDecidedApprovals.mockReset()
  })

  it('asks from the new midnight and drops yesterday when the day turns', async () => {
    const yesterday = new Date(2026, 10, 16).toISOString()
    const today = new Date(2026, 10, 17).toISOString()
    // The server answers by bound: the old midnight always gives the same page.
    api.listDecidedApprovals.mockImplementation((since: string) =>
      Promise.resolve(
        since === yesterday
          ? { items: [lateYesterday], has_more: false }
          : { items: [], has_more: false },
      ),
    )
    render(
      <QueryClientProvider client={createQueryClient()}>
        <DecidedToday
          pollMs={POLL_MS}
          selectedId={undefined}
          onSelect={() => {}}
        />
      </QueryClientProvider>,
    )
    await flush()
    await flush()
    expect(api.listDecidedApprovals).toHaveBeenLastCalledWith(yesterday)
    expect(screen.getByText('Rotate the staging key')).toBeInTheDocument()

    // Two minutes on: midnight passes 30 s in, and the polls keep coming.
    for (let i = 0; i < 10; i++)
      await act(() => vi.advanceTimersByTimeAsync(POLL_MS))
    await flush()

    expect(api.listDecidedApprovals).toHaveBeenLastCalledWith(today)
    expect(screen.queryByText('Rotate the staging key')).toBeNull()
    expect(
      screen.getByText('Nothing has been decided today.'),
    ).toBeInTheDocument()
  })
})

// V4: «Decided today» is the shared boxed list, one row per decided request, each row
// one button that opens it.
describe('Decided today as a list', () => {
  afterEach(() => api.listDecidedApprovals.mockReset())

  it('draws the decided requests on the shared boxed list', async () => {
    api.listDecidedApprovals.mockResolvedValue({
      items: [{ ...lateYesterday, decided_at: new Date().toISOString() }],
      has_more: false,
    })
    render(
      <QueryClientProvider client={createQueryClient()}>
        <DecidedToday
          pollMs={POLL_MS}
          selectedId={undefined}
          onSelect={() => {}}
        />
      </QueryClientProvider>,
    )
    const list = await screen.findByRole('list', { name: 'Decided today' })
    expect(list).toHaveAttribute('data-slot', 'boxed-list')
    const rows = screen.getAllByRole('listitem')
    expect(rows).toHaveLength(1)
    expect(rows[0]).toHaveAttribute('data-slot', 'boxed-list-row')
    expect(rows[0].querySelector('button[data-decided-row]')).not.toBeNull()
    expect(list.tagName).not.toBe('UL')
  })
})
