// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'
import type { RunDTO } from '@/lib/api/sessions/types'
import { SessionSubagents } from './session-subagents'

const activity = vi.hoisted(() => vi.fn())
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: 'tenant-one' }),
}))
vi.mock('@/lib/api/sessions/api', async (original) => ({
  ...(await original<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: { activity },
}))

it('does not show the previous session agents while the next session loads', async () => {
  activity.mockResolvedValueOnce({
    agents: [
      {
        tool_use_id: 'one',
        state: 'completed',
        description: 'First session agent',
        summary: 'First result',
      },
    ],
  })
  activity.mockImplementation(() => new Promise(() => {}))
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const show = (ref: string, state = 'running') => (
    <QueryClientProvider client={client}>
      <SessionSubagents
        run={{ run_ref: ref, state, provider_driver: 'claude' } as RunDTO}
        onOpen={() => {}}
      />
    </QueryClientProvider>
  )
  const view = render(show('first'))
  await screen.findByText('First session agent')
  view.rerender(show('first', 'idle'))
  expect(screen.getByText('First session agent')).toBeVisible()
  view.rerender(show('second'))
  await waitFor(() =>
    expect(activity).toHaveBeenCalledWith('second', expect.anything()),
  )
  expect(screen.queryByText('First session agent')).not.toBeInTheDocument()
  expect(screen.queryByText('First result')).not.toBeInTheDocument()
  client.clear()
})

const roster = [
  {
    tool_use_id: 'a',
    state: 'completed',
    description: 'Count entries',
    summary: 'There are 4 entries in the folder.',
    tokens: 1200,
  },
  {
    tool_use_id: 'b',
    state: 'running',
    description: 'Check the lockfile',
    summary: 'Reading package-lock.json',
    tokens: 300,
  },
  {
    tool_use_id: 'c',
    state: 'failed',
    description: 'Run the linter',
    summary: 'The linter exited with 2.',
  },
]

function showRoster(agents: unknown[] = roster, onOpen = vi.fn()) {
  activity.mockReset()
  activity.mockResolvedValue({ agents })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <SessionSubagents
        run={
          {
            run_ref: 'roster',
            state: 'running',
            provider_driver: 'claude',
          } as RunDTO
        }
        onOpen={onOpen}
      />
    </QueryClientProvider>,
  )
  return client
}

it('lists each child session with its state and a one-line result', async () => {
  const client = showRoster()
  const rows = await screen.findAllByTestId('context-subagent')
  expect(rows).toHaveLength(3)
  expect(within(rows[0]!).getByText('Count entries')).toBeVisible()
  expect(within(rows[0]!).getByRole('img', { name: 'Completed' })).toBeVisible()
  expect(
    within(rows[0]!).getByText('There are 4 entries in the folder.'),
  ).toBeVisible()
  expect(within(rows[1]!).getByRole('img', { name: 'Running' })).toBeVisible()
  expect(within(rows[2]!).getByRole('img', { name: 'Failed' })).toBeVisible()
  client.clear()
})

it('says how many child sessions there are and how many finished', async () => {
  const client = showRoster()
  const group = await screen.findByTestId('context-subagents')
  await screen.findAllByTestId('context-subagent')
  expect(group.querySelector('h3')).toHaveTextContent(
    'Subagents1 of 3 finished · Σ 1,500 tokens',
  )
  client.clear()
})

//: the group is the tool's tree, to any depth, and a row opens that agent.
it('draws the agents a subagent spawned under it, and a row opens its agent', async () => {
  const user = userEvent.setup()
  const onOpen = vi.fn()
  const client = showRoster(
    [
      {
        tool_use_id: 'toolu_A',
        agent_id: 'aA',
        state: 'running',
        description: 'Plan the work',
      },
      {
        tool_use_id: 'toolu_B',
        agent_id: 'aB',
        parent_id: 'aA',
        state: 'running',
        description: 'Read the code',
      },
      {
        tool_use_id: 'toolu_C',
        agent_id: 'aC',
        parent_id: 'aB',
        state: 'completed',
        description: 'Count the files',
        summary: '12 files',
      },
    ],
    onOpen,
  )
  const rows = await screen.findAllByTestId('context-subagent')
  expect(rows.map((r) => r.getAttribute('aria-level'))).toEqual(['1', '2', '3'])
  expect(within(rows[2]!).getByText('12 files')).toBeVisible()
  await user.click(rows[2]!)
  expect(onOpen).toHaveBeenCalledWith('toolu_C')
  rows[0]!.focus()
  await user.keyboard('{ArrowDown}{Enter}')
  expect(onOpen).toHaveBeenLastCalledWith('toolu_B')
  client.clear()
})
