// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The seam of the console's look: the product's own brand and titles by default, and what a
// licensed build supplies on every page, the public ones included.
import {
  createMemoryHistory,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { queryKeys } from '@/lib/api/query'
import { createTestQueryClient, renderIntel } from '@/test/intel'
import { LookContext, type ConsoleLook } from './console-look'

vi.mock('@/features/extensions', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/extensions')>()),
  CONSOLE_LOOK: {
    useLook: () => 'Production',
    Brand: ({ place, className, children }) => (
      <div data-testid={place} className={className}>
        {children}
      </div>
    ),
  } satisfies ConsoleLook,
}))

import { routeTree } from '@/app/routes'
import { CONSOLE_LOOK } from '@/features/extensions'
import { BrandMark, ConsoleBrand } from './brand'

const marks = (container: HTMLElement) =>
  container.querySelectorAll('[data-slot="brand-mark"]')

describe("the console's brand", () => {
  it("is the product's own where no look is given", () => {
    const { container } = renderIntel(
      <ConsoleBrand place="mark" className="size-6">
        <BrandMark />
      </ConsoleBrand>,
    )
    expect(marks(container)).toHaveLength(1)
    expect(screen.queryByTestId('mark')).toBeNull()
  })

  it("is the look's at its place, which has the product's own to fall back on", () => {
    renderIntel(
      <LookContext value={CONSOLE_LOOK}>
        <ConsoleBrand place="mark" className="size-6">
          <BrandMark />
        </ConsoleBrand>
      </LookContext>,
    )
    const mark = screen.getByTestId('mark')
    expect(mark).toHaveClass('size-6')
    expect(marks(mark)).toHaveLength(1)
  })

  it('reaches the public pages from the root, with the title of the server', async () => {
    const client = createTestQueryClient()
    client.setQueryDefaults(queryKeys.serverInfo, { gcTime: Infinity })
    client.setQueryData(queryKeys.serverInfo, { setup_required: false })
    const router = createRouter({
      routeTree,
      history: createMemoryHistory({ initialEntries: ['/login'] }),
    })
    renderIntel(<RouterProvider router={router} />, {
      queryClient: client,
      auth: { status: 'anonymous', isAuthenticated: false },
    })
    expect(await screen.findByTestId('public')).toContainElement(
      screen.getByRole('img', { name: 'Olivares AI' }),
    )
    await waitFor(() =>
      expect(document.title).toBe('Sign in · Production · Olivares AI'),
    )
  })
})
