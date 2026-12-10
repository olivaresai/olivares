// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient } from '@/test/intel'
import { RolesSummary } from './roles-summary'
import './i18n'

const serverInfo = vi.hoisted(() => ({
  roles: ['viewer', 'editor', 'admin', 'owner'] as string[],
}))

vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => ({ data: { roles: serverInfo.roles } }),
}))

function renderSummary() {
  const client = createTestQueryClient()
  return render(
    <QueryClientProvider client={client}>
      <RolesSummary />
    </QueryClientProvider>,
  )
}

afterEach(() => {
  serverInfo.roles = ['viewer', 'editor', 'admin', 'owner']
})

describe('RolesSummary edition badge', () => {
  it('marks Member with an Olivares AI Business badge when the server does not give the role', () => {
    renderSummary()
    const memberRow = screen
      .getByRole('rowheader', { name: /Member/ })
      .closest('tr')!
    expect(within(memberRow).getByText('Olivares AI Business')).toBeVisible()
    const editorRow = screen
      .getByRole('rowheader', { name: 'Developer' })
      .closest('tr')!
    expect(
      within(editorRow).queryByText('Olivares AI Business'),
    ).not.toBeInTheDocument()
  })

  it('omits the Business badge when the server gives the Member role', () => {
    serverInfo.roles = ['viewer', 'member', 'editor', 'admin', 'owner']
    renderSummary()
    const memberRow = screen
      .getByRole('rowheader', { name: 'Member' })
      .closest('tr')!
    expect(
      within(memberRow).queryByText('Olivares AI Business'),
    ).not.toBeInTheDocument()
  })
})
