// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { renderWithProviders, withTestLicense } from '@/test/intel'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { QueryClient } from '@tanstack/react-query'
import { screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { configureApiClient } from '@/lib/api/client'
import { WorkspaceContents } from './workspace-contents'

const auth = { read: true }
let requests: { url: string; tenant: string | null }[]

function serve(body: unknown, status = 200) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init: RequestInit) => {
      requests.push({
        url,
        tenant: new Headers(init.headers).get('X-Olivares-Tenant'),
      })
      return new Response(JSON.stringify(body), {
        status,
        headers: { 'Content-Type': 'application/json' },
      })
    }),
  )
}

function show() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return renderWithProviders(
    <WorkspaceContents tenant="tenant-a" workspaceId="ws/one" />,
    {
      queryClient: withTestLicense(client, 'engineer'),
      auth: { can: (p: string) => p === 'agent:read' && auth.read },
    },
  )
}

beforeEach(() => {
  auth.read = true
  requests = []
  configureApiClient({
    getToken: () => null,
    getTenant: () => 'wrong-tenant',
    onUnauthorized: () => {},
    refreshSession: undefined,
    getExpiresAt: undefined,
  })
})
afterEach(() => vi.unstubAllGlobals())

describe('WorkspaceContents reads the engine contents read', () => {
  it('lists every held kind the engine returns, floors included, for the pinned organization', async () => {
    serve({
      workspace_id: 'ws/one',
      kinds: [
        { kind: 'core.agent', count: 2, capped: false },
        { kind: 'core.session', count: 0, capped: false },
        { kind: 'core.agent_group', count: 1, capped: false },
        { kind: 'sessions.work_item', count: 1000, capped: true },
        { kind: 'x.core.y', count: 4, capped: false },
      ],
    })
    show()
    const table = await screen.findByRole('table')
    const rows = within(table).getAllByRole('row').slice(1)
    // A person reads "Agent", not the engine's address of the kind; the address stays on hover.
    expect(rows.map((row) => row.textContent)).toEqual([
      'Agent2',
      ...(HOLDS_EDITION_FOLDERS ? ['Agent group1'] : []),
      'Sessions work item≥ 1,000',
      'X core y4',
    ])
    expect(
      rows.map((row) =>
        within(row).getAllByRole('cell')[0].getAttribute('title'),
      ),
    ).toEqual([
      'core.agent',
      ...(HOLDS_EDITION_FOLDERS ? ['core.agent_group'] : []),
      'sessions.work_item',
      'x.core.y',
    ])
    expect(requests).toEqual([
      { url: '/v1/workspaces/ws%2Fone/contents', tenant: 'tenant-a' },
    ])
    expect(
      screen.getByRole('region', { name: 'Workspace contents' }),
    ).toContainElement(table)
  })

  it('hides the group count from an administrator without agent read', async () => {
    auth.read = false
    serve({
      workspace_id: 'ws/one',
      kinds: [{ kind: 'core.agent_group', count: 9, capped: false }],
    })
    show()
    await screen.findByText('This workspace holds nothing yet.')
    expect(screen.queryByText('Agent group')).toBeNull()
  })
  it('says the workspace is empty when every kind counts zero', async () => {
    serve({
      workspace_id: 'ws/one',
      kinds: [{ kind: 'core.agent', count: 0, capped: false }],
    })
    show()
    expect(
      await screen.findByText('This workspace holds nothing yet.'),
    ).toHaveAttribute('role', 'status')
    expect(screen.queryByRole('table')).toBeNull()
  })

  it('says the read failed instead of showing an empty workspace', async () => {
    serve(
      {
        error: {
          code: 'workspace_contents_unavailable',
          message: 'Workspace contents unavailable.',
        },
      },
      501,
    )
    show()
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Workspace contents are unavailable.',
    )
    expect(screen.queryByText('This workspace holds nothing yet.')).toBeNull()
  })
})
