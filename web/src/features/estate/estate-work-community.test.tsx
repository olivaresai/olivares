// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE COMMUNITY ESTATE HAS NO WORK ITEMS (EDITIONS K2, Engineer; the estate page is T7).
// Work items, their dependencies and the change of one are the Work folder's, which the
// Community export withholds, so the page reaches them through the EstateWork slot. A
// console that holds no fill reads no work family and its inspector has no work part: no
// request, no dependency line, no refresh, no dialog.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { configureApiClient } from '@/lib/api/client'
import { readEstateFamily } from './api'
import { EstateInspector } from './estate-inspector'
import type { EstateNode } from './types'
import './i18n'

vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: {} }))

const fetched = vi.fn()

beforeEach(() => {
  fetched.mockReset()
  vi.stubGlobal('fetch', fetched)
  configureApiClient({
    getToken: () => null,
    getTenant: () => 'tenant-a',
    onUnauthorized: () => {},
    refreshSession: undefined,
    getExpiresAt: undefined,
  })
})
afterEach(() => vi.unstubAllGlobals())

it('reads no work family: an empty page and no request', async () => {
  const page = await readEstateFamily('work', {
    tenant: 'tenant-a',
    signal: new AbortController().signal,
  })
  expect(page.nodes).toEqual([])
  expect(page.hasMore).toBe(false)
  expect(fetched).not.toHaveBeenCalled()
})

it('opens a work node without a work part and asks the engine for nothing', () => {
  const node: EstateNode = {
    kind: 'work',
    ref: 'work-a',
    label: 'Build',
    status: 'draft',
    workspaceId: 'workspace-a',
  }
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <EstateInspector
        tenant="tenant-a"
        lifetime={1}
        node={node}
        nodes={[node]}
        canWriteWork
        canOpenOwner={false}
        isCurrent={() => true}
        onClose={() => {}}
        onRefresh={() => {}}
        onRestoreFocus={() => {}}
      />
    </QueryClientProvider>,
  )
  expect(screen.getByRole('dialog')).toHaveTextContent('Build')
  expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Add dependency' })).toBeNull()
  expect(screen.queryByRole('status')).toBeNull()
  expect(fetched).not.toHaveBeenCalled()
})
