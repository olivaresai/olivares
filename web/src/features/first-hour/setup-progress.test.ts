// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
//
// Setup is done when every step of its checklist is: a tool can start a session (it is
// installed and signed in) and a session ran. The Settings list takes Setup out on this
// answer, so unknown must never read as done.
import { createElement, type ReactNode } from 'react'
import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useTenantStore } from '@/stores/tenant'

const toolsReadiness = vi.fn()
const listRuns = vi.fn()
vi.mock('@/lib/api/sessions/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/sessions/api')>()
  return {
    ...actual,
    agentOpsApi: {
      ...actual.agentOpsApi,
      toolsReadiness: (...a: unknown[]) => toolsReadiness(...a),
      listRuns: (...a: unknown[]) => listRuns(...a),
    },
  }
})
vi.mock('@/lib/api/sessions/auth-boundary', () => ({
  useAuthBoundary: () => ({
    tenant: useTenantStore.getState().activeTenant,
    epoch: 0,
  }),
}))

const { useSetupDone } = await import('./setup-progress')

function done(enabled = true) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) =>
    createElement(QueryClientProvider, { client: qc }, children)
  return renderHook(() => useSetupDone(enabled), { wrapper })
}

const ready = { tools: [{ driver: 'claude', ready: true }] }
const notReady = { tools: [{ driver: 'claude', ready: false }] }
const ran = { items: [{ run_ref: 'r1', state: 'stopped' }], has_more: false }

beforeEach(() => {
  useTenantStore.getState().setActiveTenant('t1')
  toolsReadiness.mockReset().mockResolvedValue(ready)
  listRuns.mockReset().mockResolvedValue(ran)
})

afterEach(() => useTenantStore.getState().clear())

describe('useSetupDone', () => {
  it('asks for neither readiness nor sessions without an organization', () => {
    useTenantStore.getState().clear()
    expect(done().result.current).toBe(false)
    expect(toolsReadiness).not.toHaveBeenCalled()
    expect(listRuns).not.toHaveBeenCalled()
  })

  it('is done when a tool can start a session and a session ran', async () => {
    const { result } = done()
    await waitFor(() => expect(result.current).toBe(true))
    expect(listRuns).toHaveBeenCalledWith(
      { limit: 20 },
      expect.objectContaining({ tenant: 't1' }),
    )
  })

  it('is not done while no tool can start a session', async () => {
    toolsReadiness.mockResolvedValue(notReady)
    const { result } = done()
    await waitFor(() => expect(toolsReadiness).toHaveBeenCalled())
    await waitFor(() => expect(listRuns).toHaveBeenCalled())
    expect(result.current).toBe(false)
  })

  it('is not done when the only session failed before it started', async () => {
    listRuns.mockResolvedValue({
      items: [{ run_ref: 'r1', state: 'failed' }],
      has_more: false,
    })
    const { result } = done()
    await waitFor(() => expect(listRuns).toHaveBeenCalled())
    expect(result.current).toBe(false)
  })

  it('is not done while the answers are out, nor when they fail', async () => {
    toolsReadiness.mockReturnValue(new Promise(() => {}))
    expect(done().result.current).toBe(false)
    toolsReadiness.mockRejectedValue(new Error('down'))
    const { result } = done()
    await waitFor(() => expect(toolsReadiness).toHaveBeenCalledTimes(2))
    expect(result.current).toBe(false)
  })

  it('asks nothing when it is not asked', () => {
    expect(done(false).result.current).toBe(false)
    expect(toolsReadiness).not.toHaveBeenCalled()
    expect(listRuns).not.toHaveBeenCalled()
  })
})
