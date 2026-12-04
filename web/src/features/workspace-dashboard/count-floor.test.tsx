// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A file OF ITS OWN on purpose: another change edits `workspace-dashboard-view.test.tsx`, and this one does not compete with
// it for the same lines. What is pinned here is the SCREEN half of the count-cap contract.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { ReactNode } from 'react'
import { useWorkspaceStore } from '@/stores/workspace'
import { cuentaConSuelo } from './count-floor'

vi.mock('@tanstack/react-router', () => ({
  Link: ({ to, children }: { to: string; children: ReactNode }) => (
    <a href={to}>{children}</a>
  ),
  useNavigate: () => () => {},
  useRouterState: () => '/',
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: 't1', can: () => false }),
}))

const summaryMock = vi.fn()
const agentsMock = vi.fn()
const groupsMock = vi.fn()
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return {
    ...actual,
    workspaceDashboardApi: {
      summary: (...a: unknown[]) => summaryMock(...a),
      agents: (...a: unknown[]) => agentsMock(...a),
      groups: (...a: unknown[]) => groupsMock(...a),
    },
  }
})
const { WorkspaceDashboardView } = await import('./workspace-dashboard-view')

function show() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <WorkspaceDashboardView />
    </QueryClientProvider>,
  )
}
function resumen(extra: Record<string, unknown>) {
  summaryMock.mockReset().mockResolvedValue({
    id: 'w1',
    name: 'Engineering',
    slug: 'eng',
    is_default: true,
    agent_count: 1000,
    session_count: 3,
    resource_count: 11,
    group_count: 2,
    ...extra,
  })
}
beforeEach(() => {
  useWorkspaceStore.getState().setActiveWorkspace('w1', 'Engineering')
  resumen({})
  agentsMock.mockReset().mockResolvedValue({ items: [], has_more: false })
  groupsMock.mockReset().mockResolvedValue({ items: [], has_more: false })
})

describe('cuentaConSuelo — la regla, en las dos direcciones', () => {
  const f = (n: number) => String(n)
  it('con capped true dice que es un SUELO', () => {
    expect(cuentaConSuelo(1000, true, f)).toBe('≥ 1000')
  })
  it('with capped false it draws the EXACT number', () => {
    expect(cuentaConSuelo(1000, false, f)).toBe('1000')
  })
  it('sin el campo (motor anterior) NO se inventa un suelo', () => {
    expect(cuentaConSuelo(1000, undefined, f)).toBe('1000')
  })
})

describe('WorkspaceDashboardView · el recuento saturado se declara', () => {
  /**
   * THE CONTROL: with `agent_count_capped: true` the screen has to say «≥».
   *
   * THE MUTATION this catches: the view rendering a bare `formatInt(s.agent_count)`. The card
   * would keep showing «1,000» —looking exact— over a total that is really a floor,
   * which is exactly the defect `` fixes in the engine.
   *
   * THE DIRECTION THAT DOES NOT FIRE is the next case: without the field the «≥» CANNOT appear, so
   * a view that always rendered it satisfies this one and fails that one.
   */
  it('con agent_count_capped declara el suelo', async () => {
    resumen({ agent_count_capped: true })
    show()
    await waitFor(() => expect(summaryMock).toHaveBeenCalled())
    expect(await screen.findAllByText(/≥/)).not.toHaveLength(0)
  })

  it('without the field no invented «≥» appears', async () => {
    resumen({})
    show()
    await waitFor(() => expect(summaryMock).toHaveBeenCalled())
    await screen.findAllByText(/Engineering/)
    expect(screen.queryAllByText(/≥/)).toHaveLength(0)
  })
})
