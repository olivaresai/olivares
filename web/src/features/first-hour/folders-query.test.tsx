// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { registeredFoldersQuery, useRegisteredFolders } from './folders-query'
import { engineListWorkspaces, registeredFolders } from './folders.fixture'

function hook(tenant: string | null = 'tnt-a', epoch = 0) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={qc}>{children}</QueryClientProvider>
  )
  return {
    qc,
    ...renderHook(() => useRegisteredFolders(tenant, epoch), { wrapper }),
  }
}

afterEach(() => vi.restoreAllMocks())

describe('registered folders', () => {
  it('keeps the tenant in the query key', () => {
    const a = registeredFoldersQuery('tnt-a', 0).queryKey
    const b = registeredFoldersQuery('tnt-b', 0).queryKey
    expect(JSON.stringify(a)).toContain('tnt-a')
    expect(JSON.stringify(b)).toContain('tnt-b')
    expect(a).not.toEqual(b)
  })

  it('reads every page, 201 folders in two reads, and asks for none without a tenant', async () => {
    const list = vi
      .spyOn(agentOpsApi, 'listWorkspaces')
      .mockImplementation(engineListWorkspaces(registeredFolders(201)))
    const { result } = hook()
    await waitFor(() => expect(result.current.data?.items).toHaveLength(201))
    expect(list).toHaveBeenCalledTimes(2)
    for (const call of list.mock.calls)
      expect(call[1]).toMatchObject({ tenant: 'tnt-a' })
    expect(result.current.data?.items.at(-1)?.workspace_ref).toBe('ws_201')
    expect(result.current.data?.has_more).toBe(false)
    list.mockClear()
    hook(null)
    await Promise.resolve()
    expect(list).not.toHaveBeenCalled()
  })

  it('lists the newest first however the pages arrive', async () => {
    const all = registeredFolders(3)
    vi.spyOn(agentOpsApi, 'listWorkspaces').mockImplementation(
      engineListWorkspaces([all[1], all[2], all[0]]),
    )
    const { result } = hook()
    await waitFor(() => expect(result.current.data?.items).toHaveLength(3))
    expect(result.current.data?.items.map((w) => w.workspace_ref)).toEqual([
      'ws_1',
      'ws_2',
      'ws_3',
    ])
  })

  it('stops, and says the list is cut, when the engine offers more with no new cursor', async () => {
    const list = vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue({
      items: registeredFolders(2),
      has_more: true,
      cursor: 'same',
    } as never)
    const { result } = hook()
    await waitFor(() => expect(list).toHaveBeenCalledTimes(2))
    await new Promise((r) => setTimeout(r, 50))
    expect(list).toHaveBeenCalledTimes(2)
    // The same two folders on both pages are listed once.
    expect(result.current.data?.items).toHaveLength(2)
    expect(result.current.data?.has_more).toBe(true)
  })

  it('does not retry in a loop when a later page fails, and keeps what it read', async () => {
    const first = {
      items: registeredFolders(2),
      has_more: true,
      cursor: 'c2',
    }
    const list = vi
      .spyOn(agentOpsApi, 'listWorkspaces')
      .mockResolvedValueOnce(first as never)
      .mockRejectedValue(new Error('offline'))
    const { result } = hook()
    await waitFor(() => expect(result.current.isError).toBe(true))
    await new Promise((r) => setTimeout(r, 50))
    expect(list).toHaveBeenCalledTimes(2)
    expect(result.current.data?.items).toHaveLength(2)
  })
})
