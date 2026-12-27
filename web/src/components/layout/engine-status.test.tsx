// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { act, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import { authApi } from '@/lib/api/endpoints'
import { NetworkError } from '@/lib/api/errors'
import { createTestQueryClient } from '@/test/intel'
import { EngineStatus } from './engine-status'

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

it('updates a ready engine to unreachable when it stops during use', async () => {
  vi.useFakeTimers()
  const read = vi
    .spyOn(authApi, 'serverInfo')
    .mockResolvedValue({ version: '1.0.0' } as Awaited<
      ReturnType<typeof authApi.serverInfo>
    >)
  const client = createTestQueryClient()
  const view = render(
    <QueryClientProvider client={client}>
      <EngineStatus />
    </QueryClientProvider>,
  )
  await vi.waitFor(() =>
    expect(screen.getByRole('status')).toHaveAttribute(
      'data-engine-state',
      'ready',
    ),
  )
  read.mockRejectedValue(new NetworkError('connection refused'))
  await act(async () => {
    await vi.advanceTimersByTimeAsync(20_000)
  })
  expect(screen.getByRole('status')).toHaveAttribute(
    'data-engine-state',
    'unreachable',
  )
  view.unmount()
  client.clear()
})

it('says the database is damaged while the engine still answers', async () => {
  vi.spyOn(authApi, 'serverInfo').mockResolvedValue({
    version: '1.0.0',
    database_damaged: true,
  } as Awaited<ReturnType<typeof authApi.serverInfo>>)
  const client = createTestQueryClient()
  const view = render(
    <QueryClientProvider client={client}>
      <EngineStatus />
    </QueryClientProvider>,
  )
  expect(await screen.findByText('Database damaged')).toBeVisible()
  expect(screen.getByRole('status')).toHaveAttribute(
    'data-engine-state',
    'damaged',
  )
  view.unmount()
  client.clear()
})
