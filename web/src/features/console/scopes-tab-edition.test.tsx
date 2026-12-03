// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { withTestLicense } from '@/test/intel'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import './i18n'

const { api, httpGet, slots } = vi.hoisted(() => ({
  slots: {},
  httpGet: vi.fn(),
  api: {
    listWorkspaces: vi.fn(),
    listAgentGroups: vi.fn(),
    listAgentGroupMembers: vi.fn(),
    listAgents: vi.fn(),
  },
}))

// The Community console: no edition folder fills a slot (features/edition-slots.ts), so
// session templates (Engineer) are not offered where a department is created.
vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: slots }))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    activeRole: 'owner',
    isSuperadmin: true,
    principal: { aal: 3 },
    can: () => true,
  }),
}))
vi.mock('@/lib/hooks/use-workspace-filter', () => ({
  useWorkspaceFilter: () => ({ workspaceId: undefined, queryKey: '__all__' }),
}))
vi.mock('@/features/identity/assurance', () => ({
  AAL: { PASSWORD: 1, MFA: 2, HARDWARE: 3 },
  RequireAssurance: ({ children }: { children: ReactNode }) => <>{children}</>,
  RequireAssuranceDialog: ({ children }: { children: ReactNode }) => (
    <>{children}</>
  ),
}))
vi.mock('@/lib/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/client')>()
  return { ...actual, http: { ...actual.http, get: httpGet } }
})
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, consoleApi: api }
})

import { ScopesTab } from './scopes-tab'

const emptyList = { items: [], has_more: false }

beforeEach(() => {
  api.listWorkspaces.mockResolvedValue(emptyList)
  api.listAgentGroups.mockResolvedValue(emptyList)
  api.listAgentGroupMembers.mockResolvedValue(emptyList)
  api.listAgents.mockResolvedValue(emptyList)
  httpGet.mockResolvedValue(emptyList)
})

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

const client = new QueryClient({
  defaultOptions: { queries: { retry: false } },
})

describe('the new-workspace dialog in the Community console', () => {
  it('offers no session template and reads none', async () => {
    const user = userEvent.setup()
    render(
      <QueryClientProvider client={withTestLicense(client, 'business')}>
        <ScopesTab />
      </QueryClientProvider>,
    )
    await user.click(
      await screen.findByRole('button', { name: /new workspace/i }),
    )
    const dialog = await screen.findByRole('dialog')
    // The name and the slug are the whole form: the template choice is Engineer.
    expect(within(dialog).getByLabelText(/^name/i)).toBeInTheDocument()
    expect(
      within(dialog).queryByRole('combobox', {
        name: /start from a template/i,
      }),
    ).not.toBeInTheDocument()
    expect(
      httpGet.mock.calls.filter(([path]) => String(path).includes('templates')),
    ).toEqual([])
  })
})
