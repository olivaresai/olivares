// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import census from '@/features/route-census.json'
import { preferenceStorage } from '@/lib/preference-storage'
import { NotFoundPage } from './not-found'

beforeEach(() => {
  localStorage.clear()
  preferenceStorage.attach(null, {})
})
afterEach(cleanup)

async function renderAt(path: string) {
  const rootRoute = createRootRoute({
    component: () => <Outlet />,
    notFoundComponent: NotFoundPage,
  })
  const router = createRouter({
    routeTree: rootRoute,
    history: createMemoryHistory({ initialEntries: [path] }),
  })
  render(<RouterProvider router={router} />)
  await screen.findByRole('main')
}

describe('a bookmarked page this edition does not include', () => {
  it.each(census.business_paths)(
    '%s says it is part of Business and links to it, with no action button',
    async (path) => {
      await renderAt(path.replace(/\$\w+/g, 'x1'))
      expect(
        screen.getByRole('heading', {
          name: 'This page is part of Olivares AI Business',
        }),
      ).toBeInTheDocument()
      expect(
        screen.getByText(/Your data and your pages stay the same/),
      ).toBeInTheDocument()
      expect(
        screen.getByRole('link', { name: 'View editions' }),
      ).toHaveAttribute('href', '/settings?section=edition')
      const link = screen.getByRole('link', { name: 'About Business' })
      expect(link).toHaveAttribute('href', 'https://olivares.ai/business')
      expect(link).toHaveAttribute('target', '_blank')
      expect(link).toHaveAttribute('rel', 'noopener noreferrer')
      expect(screen.queryByRole('button')).toBeNull()
    },
  )

  // R13 (from): on Community, People › Departments (/organization, a Business
  // path the Community route tree does not mount: registry.route-conservation.test.ts)
  // names Business once, and never a 501, a code or the engine's refusal words.
  it('says People › Departments is part of Business on Community, never a 501', async () => {
    expect(census.business_paths).toContain('/organization')
    await renderAt('/organization')
    expect(
      screen.getByRole('heading', {
        name: 'This page is part of Olivares AI Business',
      }),
    ).toBeInTheDocument()
    const said = document.body.textContent ?? ''
    expect(said).not.toMatch(/\b501\b|business_required|not implemented/i)
    for (const el of document.body.querySelectorAll('*'))
      for (const name of ['title', 'aria-label', 'aria-description'])
        expect(el.getAttribute(name) ?? '').not.toMatch(
          /\b501\b|business_required/,
        )
    expect(screen.queryByRole('alert')).toBeNull()
  })

  // Session sharing (`ent:session-sharing`): the Business console's Shared sessions page
  // is a bookmark the Community console answers with the Business notice, never «not found».
  it('says Shared sessions is part of Business on Community, never not found', async () => {
    expect(census.business_paths).toContain('/app/session-guests')
    await renderAt('/app/session-guests')
    expect(
      screen.getByRole('heading', {
        name: 'This page is part of Olivares AI Business',
      }),
    ).toBeInTheDocument()
    expect(document.body.textContent ?? '').not.toMatch(/not found|404/i)
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('offers View editions as its one act, never as a failure, and keeps About Business quiet', async () => {
    await renderAt('/deploy')
    // The empty state is plain content with its own handle, not a live region.
    expect(
      document.querySelector('[data-slot="empty-state"]'),
    ).toHaveTextContent('View editions')
    expect(screen.queryByRole('alert')).toBeNull()
    expect(
      screen.getByRole('link', { name: 'About Business' }).className,
    ).not.toMatch(/accent/)
  })

  it('draws a package icon in its tile, calm and never red', async () => {
    await renderAt('/deploy')
    // The empty state is plain content with its own handle, not a live region.
    const state = document.querySelector('[data-slot="empty-state"]')!
    const tile = state.querySelector('[data-slot="state-tile"]')!
    expect(tile).toHaveClass('size-12', 'bg-active')
    expect(tile.querySelector('svg')).toHaveClass('lucide-package')
    expect(state.innerHTML).not.toMatch(/\b(bg|text|border)-(bad|danger)/)
  })

  it.each(['/deploy/', '/Deploy', '/session-viewer/abc/'])(
    'answers %s like its published address',
    async (path) => {
      await renderAt(path)
      expect(
        screen.getByRole('heading', {
          name: 'This page is part of Olivares AI Business',
        }),
      ).toBeInTheDocument()
    },
  )

  it.each(['/deploy/x', '/session-viewer', '/session-viewer/a/b'])(
    'keeps the plain 404 for %s, which is not a published address',
    async (path) => {
      await renderAt(path)
      expect(
        screen.getByRole('heading', { name: 'Page not found' }),
      ).toBeInTheDocument()
    },
  )

  it('keeps the plain 404 for a path nobody published', async () => {
    await renderAt('/no-such-page')
    expect(
      screen.getByRole('heading', { name: 'Page not found' }),
    ).toBeInTheDocument()
    expect(screen.queryByText(/Business/)).toBeNull()
  })
})

describe('a bookmarked Engineer page shows its line once per capability, then a quiet tag', () => {
  it('shows the Engineer line on the first visit to /knowledge and only the quiet edition tag on the second', async () => {
    await renderAt('/knowledge')
    expect(
      screen.getByRole('heading', { name: 'Knowledge' }),
    ).toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent(
      'Knowledge is part of Olivares AI Engineer.',
    )
    cleanup()

    await renderAt('/knowledge')
    expect(
      screen.getByRole('heading', { name: 'Knowledge' }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('status')).toBeNull()
    expect(screen.queryByText(/is part of|Ask an administrator/)).toBeNull()
    expect(screen.getByText('Olivares AI Engineer')).toBeInTheDocument()
    cleanup()

    // A different capability still gets its full line on its first visit.
    await renderAt('/usage')
    expect(screen.getByRole('heading', { name: /Usage/ })).toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent(
      'Usage and limits is part of Olivares AI Engineer.',
    )
  })
})
