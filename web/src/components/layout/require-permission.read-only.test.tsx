// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A PAGE THIS PERSON CAN READ BUT NOT CHANGE SAYS SO, once, at the top. It follows the
// registry's `changes` through the engine's effective set; it decides nothing.
import { authApi } from '@/lib/api/endpoints'
import { useEffect } from 'react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { queryKeys } from '@/lib/api/query'
import { createTestQueryClient, renderIntel, screen } from '@/test/intel'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'

vi.mock('@tanstack/react-router', () => ({
  useRouterState: ({
    select,
  }: {
    select: (s: { location: { searchStr: string } }) => unknown
  }) => select({ location: { searchStr: '' } }),
}))
const held = vi.hoisted(() => ({ permissions: new Set<string>() }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    isSuperadmin: false,
    can: (p: string) => held.permissions.has(p),
  }),
}))
vi.mock('@/features/navigation/authorization', () => ({
  useRouteAccess: () => ({ kind: 'permitted', observed: undefined }),
}))
vi.mock('@/features/navigation/permitted-visit', () => ({
  PermittedVisit: () => null,
}))

import { FEATURE_VIEWS } from '@/features/registry'
import { RequirePermission } from './require-permission'

const SENTENCE = /You can read this page but not change it\./
const view = (id: string) => FEATURE_VIEWS.find((v) => v.id === id)!
function page(id: string) {
  const queryClient = createTestQueryClient()
  queryClient.setQueryData(queryKeys.serverInfo, {
    edition: 'enterprise',
    licensed_edition: 'engineer',
  })
  return renderIntel(
    <RequirePermission view={view(id)}>
      <p>The screen</p>
    </RequirePermission>,
    { queryClient },
  )
}

beforeEach(() => held.permissions.clear())

it('keeps a permitted paid page and its reader unmounted until licence resolution', () => {
  const answer = vi
    .spyOn(authApi, 'serverInfo')
    .mockImplementationOnce(() => new Promise(() => {}))
  const read = vi.fn()
  function Reader() {
    useEffect(read, [])
    return <button>Manage reports</button>
  }
  renderIntel(
    <RequirePermission
      view={{ ...view('audit'), minEdition: 'business', readsBelow: true }}
    >
      <Reader />
    </RequirePermission>,
  )
  expect(screen.queryByRole('button', { name: 'Manage reports' })).toBeNull()
  expect(read).not.toHaveBeenCalled()
  answer.mockRestore()
})

it('retries a failed licence check without mounting the paid page', async () => {
  const queryClient = createTestQueryClient()
  queryClient.setQueryDefaults(queryKeys.serverInfo, { retryDelay: 0 })
  const answer = vi.spyOn(authApi, 'serverInfo').mockRejectedValue(new Error())
  const read = vi.fn()
  function Reader() {
    useEffect(read, [])
    return <button>Manage reports</button>
  }
  try {
    renderIntel(
      <RequirePermission view={{ ...view('audit'), minEdition: 'business' }}>
        <Reader />
      </RequirePermission>,
      { queryClient },
    )
    const retry = await screen.findByRole('button', { name: 'Retry' })
    expect(screen.queryByRole('button', { name: 'Manage reports' })).toBeNull()
    const attempts = answer.mock.calls.length
    answer.mockImplementation(() => new Promise(() => {}))
    await userEvent.click(retry)
    expect(answer).toHaveBeenCalledTimes(attempts + 1)
    expect(read).not.toHaveBeenCalled()
  } finally {
    answer.mockRestore()
  }
})

// The page these cases read declares what changes it. Health is a page of
// features/health (EDITIONS V11): a tree without that folder reads Git publication,
// which every edition holds.
const sample = HOLDS_EDITION_FOLDERS
  ? { id: 'health', read: 'health:status:read', write: 'health:check:write' }
  : {
      id: 'gitPublication',
      read: 'gitpublish:target:read',
      write: 'gitpublish:push:write',
    }

describe('a page the person can read but not change', () => {
  it('says so above the page, and who can change it', () => {
    held.permissions.add(sample.read)
    page(sample.id)
    const note = screen.getByText(SENTENCE)
    expect(note).toHaveTextContent('An organization admin can.')
    expect(note.compareDocumentPosition(screen.getByText('The screen'))).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    )
  })

  it('stays silent when the person holds any permission that changes the page', () => {
    held.permissions.add(sample.write)
    page(sample.id)
    expect(screen.queryByText(SENTENCE)).toBeNull()
  })

  it('stays silent on a page that has nothing to change', () => {
    page('audit')
    expect(screen.queryByText(SENTENCE)).toBeNull()
    expect(screen.getByText('The screen')).toBeInTheDocument()
  })
})
