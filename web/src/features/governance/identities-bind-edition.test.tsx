// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// BINDING AN AGENT TO AN IDENTITY IS FROM ENGINEER (an internal design note (not shipped) row M4, dev row 1).
// Reading the inventory and removing a binding are every edition. Below Engineer the Bindings
// tab says, in place of the bind button, the one line that names Olivares AI Engineer, read
// from the engine's placement in server-info (capability `identity-binding`), never a copy.
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { http } from '@/lib/api/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api/errors'
import { IdentitiesView } from './identities-view'
import type { BindingDTO } from './types'

const toast = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
  info: vi.fn(),
  dismiss: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast, Toaster: () => null }))

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    can: () => true,
    isSuperadmin: true,
    principal: null,
  }),
}))

/** The engine's own row, as server-info serves it (core/api edition_routes.go). */
const BIND_ROW = {
  prefix: '/v1/m/governance/agents/{agentID}/identity',
  methods: ['POST'],
  edition: 'engineer' as const,
  capability: 'identity-binding',
  title: 'Binding an agent to an identity',
}
const server = vi.hoisted(() => ({
  answer: { isSuccess: false, data: undefined } as {
    isSuccess: boolean
    data?: Record<string, unknown>
  },
}))
vi.mock('@/lib/hooks/use-server-info', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/hooks/use-server-info')>()),
  useServerInfo: () => server.answer,
}))
const answered = (data: Record<string, unknown>) => {
  server.answer = {
    isSuccess: true,
    data: {
      license: { status: 'valid' },
      placement: { modules: [], routes: [BIND_ROW] },
      ...data,
    },
  }
}

const api = vi.hoisted(() => ({
  listIdentities: vi.fn(),
  listGroups: vi.fn(),
  listBindings: vi.fn(),
  bindAgentIdentity: vi.fn(),
  unbindAgentIdentity: vi.fn(),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, governanceApi: api }
})

const binding: BindingDTO = {
  agent_id: 'ag-1',
  agent_name: 'planner',
  identity_id: 'id-1',
  identity_ref: 'entity:svc',
  shared: false,
  agent_count: 1,
}

function wrap(ui: ReactNode) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

/** The edition note of the Bindings tab: the status that holds its line (the tab has other statuses). */
async function editionNote() {
  const line = await screen.findByText(/is part of Olivares AI Engineer/)
  const note = line.closest('[data-slot="edition-note"]')
  expect(note).toHaveAttribute('role', 'status')
  return note as HTMLElement
}

async function openBindings() {
  wrap(<IdentitiesView />)
  await userEvent.click(screen.getByRole('tab', { name: /agent bindings/i }))
  expect(await screen.findByText('entity:svc')).toBeInTheDocument()
}

beforeEach(() => {
  vi.clearAllMocks()
  server.answer = { isSuccess: false, data: undefined }
  // The page opens on Identities: its list answers too (empty), as the engine would.
  api.listIdentities.mockResolvedValue({ items: [], has_more: false })
  api.listGroups.mockResolvedValue({ items: [], has_more: false })
  api.listBindings.mockResolvedValue({ items: [binding], has_more: false })
})

describe('the directory action in the Community inventory', () => {
  it.each(['absent', 'pending'])(
    'offers no resync with the licence %s',
    async (state) => {
      if (state === 'absent') answered({ edition: 'community' })
      const transport = vi.spyOn(globalThis, 'fetch')
      try {
        wrap(<IdentitiesView />)
        // The identities tab is the identity inventory's roster, which reads no governance
        // identity list: the view has loaded once its edition line is there.
        expect(
          await screen.findByText(
            /Resync roster is part of Olivares AI Business/,
          ),
        ).toBeVisible()
        expect(screen.queryByRole('button', { name: /resync/i })).toBeNull()
        expect(
          transport.mock.calls.filter(([url]) =>
            String(url).includes('/v1/m/governance/roster/sync'),
          ),
        ).toHaveLength(0)
      } finally {
        transport.mockRestore()
      }
    },
  )
})

describe('IdentitiesView — the bind is from Engineer', () => {
  it('a Community server says the line naming Engineer and offers no bind; the list and the unbind stay', async () => {
    answered({ edition: 'community', licensed_edition: 'community' })
    await openBindings()

    const line = await editionNote()
    expect(line).toHaveTextContent(
      'Binding an agent to an identity is part of Olivares AI Engineer.',
    )
    expect(
      within(line).getByRole('link', { name: 'Settings > Edition' }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^bind$/i })).toBeNull()
    expect(screen.getByRole('button', { name: /unbind/i })).toBeInTheDocument()
  })

  it('a licensed build below Engineer (no live license) says the same line', async () => {
    answered({ edition: 'enterprise', licensed_edition: 'community' })
    await openBindings()

    expect(await editionNote()).toHaveTextContent(/Olivares AI Engineer/)
    expect(screen.queryByRole('button', { name: /^bind$/i })).toBeNull()
  })

  it('Engineer offers the bind and says no line', async () => {
    answered({ edition: 'enterprise', licensed_edition: 'engineer' })
    await openBindings()

    if (HOLDS_EDITION_FOLDERS) {
      expect(
        screen.getByRole('button', { name: /^bind$/i }),
      ).toBeInTheDocument()
      expect(screen.queryByText(/is part of Olivares AI Engineer/)).toBeNull()
    } else {
      expect(await editionNote()).toHaveTextContent(/Olivares AI Engineer/)
      expect(screen.queryByRole('button', { name: /^bind$/i })).toBeNull()
    }
  })

  it('offers no binding action until placement and licence are known', async () => {
    const write = vi.spyOn(http, 'post')
    await openBindings()
    expect(screen.queryByRole('button', { name: /^bind$/i })).toBeNull()
    expect(write).not.toHaveBeenCalled()
    write.mockRestore()
  })

  it("a bind that reaches a Community engine anyway says the engine's edition sentence, not a blank dialog", async () => {
    // The licence changes after the console last read server-info.
    answered({ edition: 'enterprise', licensed_edition: 'engineer' })
    const write = vi
      .spyOn(http, 'post')
      .mockRejectedValue(
        new ApiError(
          403,
          'edition_required',
          'Binding an agent to an identity is part of Olivares AI Engineer.',
          undefined,
          { edition: 'engineer', capability: 'identity-binding' },
        ),
      )
    await openBindings()
    if (!HOLDS_EDITION_FOLDERS) {
      expect(await editionNote()).toHaveTextContent(/Olivares AI Engineer/)
      expect(screen.queryByRole('button', { name: /^bind$/i })).toBeNull()
      expect(write).not.toHaveBeenCalled()
      write.mockRestore()
      return
    }
    await userEvent.click(screen.getByRole('button', { name: /^bind$/i }))
    const dialog = await screen.findByRole('dialog')
    await userEvent.type(within(dialog).getByLabelText(/^agent/i), 'ag-9')
    await userEvent.type(
      within(dialog).getByLabelText(/^identity ref/i),
      'entity:svc',
    )
    await userEvent.click(
      within(dialog).getByRole('button', { name: /^bind$/i }),
    )

    await vi.waitFor(() => expect(toast.info).toHaveBeenCalledTimes(1))
    expect(toast.error).not.toHaveBeenCalled()
    write.mockRestore()
  })
})
