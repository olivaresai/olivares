// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  QueryClient,
  QueryClientProvider,
  onlineManager,
} from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import axe from 'axe-core'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import './i18n'
import { http } from '@/lib/api/client'
import { queryKeys } from '@/lib/api/query'
import { createTestQueryClient } from '@/test/intel'

const { api, authState } = vi.hoisted(() => ({
  api: {
    searchSubjects: vi.fn(),
    searchResources: vi.fn(),
    effectiveRights: vi.fn(),
  },
  authState: {
    activeTenant: 't1' as string | null,
    can: (_p: string): boolean => true,
  },
}))

vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))
vi.mock('@/features/identity/assurance', () => ({
  AAL: { PASSWORD: 1, MFA: 2, HARDWARE: 3 },
  RequireAssurance: ({ children }: { children: ReactNode }) => <>{children}</>,
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, consoleApi: api }
})

import { AccessReviewSection } from './roles-access-review-section'
// Shared with the CLI fixture tests.
import answer from './testdata/effective-rights.json'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

function renderSection() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <AccessReviewSection />
    </QueryClientProvider>,
  )
}

async function ask(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('tab', { name: 'Why' }))
  await user.type(screen.getByLabelText(/Subject id/), ' u-1 ')
  await user.type(screen.getByLabelText(/Resource id/), 'a-1')
  await user.click(screen.getByRole('button', { name: 'Explain' }))
}

describe('EffectiveRightsPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    authState.can = () => true
  })

  it('asks the engine for the subject at the node and shows its path and rights', async () => {
    api.effectiveRights.mockResolvedValue(answer)
    const user = userEvent.setup()
    renderSection()

    await ask(user)

    expect(api.effectiveRights).toHaveBeenCalledExactlyOnceWith({
      subject_type: 'user',
      subject_id: 'u-1',
      kind: 'agent',
      id: 'a-1',
    })
    const path = await screen.findByRole('list', { name: 'Path' })
    const steps = within(path).getAllByRole('listitem')
    expect(steps.map((s) => s.textContent)).toEqual([
      'workspacepayments',
      'agent_groupops(in workspace default)',
      'agenta-1',
    ])
    const rows = within(screen.getByRole('table')).getAllByRole('row').slice(1)
    expect(rows.map((r) => r.textContent)).toEqual([
      'SupervisorNot heldRemoved by IRF irf-1 at workspace payments',
      'BrowseHeldGrant g-1 at workspace payments via user u-1 > group g-1 > group g-2',
      'ReadNot heldRemoved by forbid forbid-1 at workspace payments',
      'WriteUnknown',
      'Access ControlNot applicable',
    ])
    expect(
      screen.getByText('Directory membership as of 2026-10-27T06:30:00Z'),
    ).toBeInTheDocument()
    expect(screen.getByText(/It is not a deny/)).toBeInTheDocument()
  })

  it('accepts an answer from the previous version without explanation fields', async () => {
    api.effectiveRights.mockResolvedValue({
      subject: answer.subject,
      node: answer.node,
      assurance: answer.assurance,
      path: answer.path,
      rights: [{ name: 'Read', state: 'held' }],
    })
    const user = userEvent.setup()
    renderSection()

    await ask(user)

    expect(await screen.findByRole('table')).toHaveTextContent('ReadHeld')
    expect(
      screen.queryByText(/Directory membership as of/),
    ).not.toBeInTheDocument()
    expect(screen.queryByText(/Grant /)).not.toBeInTheDocument()
  })

  it('renders the form and the answer without accessibility violations', async () => {
    api.effectiveRights.mockResolvedValue(answer)
    const user = userEvent.setup()
    const { container } = renderSection()

    await ask(user)
    await screen.findByRole('list', { name: 'Path' })

    // JSDOM has no layout or computed colors, so contrast belongs to the browser checks.
    const results = await axe.run(container, {
      rules: { 'color-contrast': { enabled: false } },
    })
    expect(results.violations.map((v) => `${v.id}: ${v.nodes.length}`)).toEqual(
      [],
    )
  })

  it('shows no unknown note when every right was decided', async () => {
    api.effectiveRights.mockResolvedValue({
      ...answer,
      rights: answer.rights.filter((r) => r.state !== 'unknown'),
    })
    const user = userEvent.setup()
    renderSection()

    await ask(user)

    await screen.findByRole('list', { name: 'Path' })
    expect(screen.queryByText(/It is not a deny/)).not.toBeInTheDocument()
  })

  it('asks for a token subject at a session when those are chosen', async () => {
    api.effectiveRights.mockResolvedValue(answer)
    const user = userEvent.setup()
    renderSection()

    await user.click(screen.getByRole('tab', { name: 'Why' }))
    await user.click(screen.getByRole('combobox', { name: 'Subject type' }))
    await user.click(await screen.findByRole('option', { name: 'Token' }))
    await user.click(screen.getByRole('combobox', { name: 'Resource type' }))
    await user.click(await screen.findByRole('option', { name: 'Session' }))
    await user.type(screen.getByLabelText(/Subject id/), 't-9')
    await user.type(screen.getByLabelText(/Resource id/), 's-1')
    await user.click(screen.getByRole('button', { name: 'Explain' }))

    expect(api.effectiveRights).toHaveBeenCalledExactlyOnceWith({
      subject_type: 'token',
      subject_id: 't-9',
      kind: 'session',
      id: 's-1',
    })
  })

  it('clears the answer when the question changes', async () => {
    api.effectiveRights.mockResolvedValue(answer)
    const user = userEvent.setup()
    renderSection()

    await ask(user)
    await screen.findByRole('list', { name: 'Path' })
    await user.type(screen.getByLabelText(/Subject id/), '2')

    expect(screen.queryByRole('list', { name: 'Path' })).not.toBeInTheDocument()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
  })

  it('refuses a body without the path or the rights', async () => {
    api.effectiveRights.mockResolvedValue({})
    const user = userEvent.setup()
    renderSection()

    await ask(user)

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Could not run the query',
    )
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
  })

  it('shows the engine refusal instead of an answer', async () => {
    api.effectiveRights.mockRejectedValue(new Error('not found'))
    const user = userEvent.setup()
    renderSection()

    await ask(user)

    expect(await screen.findByRole('alert')).toHaveTextContent('not found')
    expect(screen.queryByRole('list', { name: 'Path' })).not.toBeInTheDocument()
  })

  it('is offered only to an authorization administrator', () => {
    authState.can = (p) => p === 'authz:read'
    renderSection()

    expect(
      screen.getByRole('tab', { name: /Who can access/ }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Why' })).not.toBeInTheDocument()
  })
})

// scripts/check-tenant-bound-writes.sh: a write paused offline and resumed
// after a tenant switch goes out with the tenant that started it, never the
// new one. The re-render after the switch is what would hand a mutationFn
// that read the tenant from its render the new tenant. The search is a plain
// mutation (no step-up owner to refuse the resume), so the tenant in its
// variables is the whole defense.
describe('AccessReviewSection — a paused query keeps its tenant', () => {
  // The suite above ends with an authz:read-only stub; the export tab is
  // offered only to an authorization administrator.
  beforeEach(() => {
    authState.can = () => true
  })

  afterEach(() => {
    onlineManager.setOnline(true)
    authState.activeTenant = 't1'
  })

  /** Mounts it; the returned step switches to t2 and comes back online. */
  function mountSwitchable() {
    const client = createTestQueryClient()
    const tree = () => (
      <QueryClientProvider client={client}>
        <AccessReviewSection />
      </QueryClientProvider>
    )
    const view = render(tree())
    return () => {
      authState.activeTenant = 't2'
      view.rerender(tree())
      act(() => onlineManager.setOnline(true))
    }
  }

  it('searches in the tenant that asked', async () => {
    vi.clearAllMocks()
    api.searchSubjects.mockResolvedValue({ results: [], page: {} })
    const user = userEvent.setup()
    const resumeInT2 = mountSwitchable()
    await user.type(screen.getByLabelText(/^Resource id/), 'r-1')
    await user.type(screen.getByLabelText(/^Permission/), 'agent:read')
    onlineManager.setOnline(false)
    await user.click(screen.getByRole('button', { name: 'Search' }))
    expect(api.searchSubjects).not.toHaveBeenCalled()

    resumeInT2()
    await waitFor(() =>
      expect(api.searchSubjects).toHaveBeenCalledWith(
        expect.objectContaining({ resource: { type: 'resource', id: 'r-1' } }),
        { tenant: 't1' },
      ),
    )
    expect(api.searchSubjects).not.toHaveBeenCalledWith(expect.anything(), {
      tenant: 't2',
    })
  })
})

it.each(['absent', 'pending'])(
  'shows the Business edition for an export while the licence is %s',
  async (licence) => {
    const client = createTestQueryClient()
    client.setQueryDefaults(queryKeys.serverInfo, { gcTime: Infinity })
    if (licence === 'absent') {
      client.setQueryData(queryKeys.serverInfo, {
        edition: 'community',
        licensed_edition: 'community',
      })
    } else {
      void client
        .fetchQuery({
          queryKey: queryKeys.serverInfo,
          queryFn: () => new Promise<never>(() => {}),
        })
        .catch(() => undefined)
    }
    authState.can = (permission) =>
      ['authz:read', 'authz:admin'].includes(permission)
    const transport = vi.spyOn(http, 'post')
    try {
      const user = userEvent.setup()
      render(
        <QueryClientProvider client={client}>
          <AccessReviewSection />
        </QueryClientProvider>,
      )
      await user.click(
        screen.getByRole('tab', { name: 'Export access review' }),
      )
      expect(screen.getByRole('status')).toHaveTextContent(
        /Olivares AI Business/i,
      )
      expect(screen.queryByRole('button', { name: 'Export' })).toBeNull()
      expect(
        transport.mock.calls.filter(
          ([path]) => path === '/access/v1/access-review/export',
        ),
      ).toEqual([])
    } finally {
      transport.mockRestore()
      client.clear()
    }
  },
)
