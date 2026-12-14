// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { act, render, screen } from '@testing-library/react'
import { lazy, type ComponentType, type ReactElement } from 'react'
import { expect, it } from 'vitest'
import { ShellSuspense, lazyView } from './lazy-view'

const pending = () =>
  lazy(() => new Promise<{ default: ComponentType }>(() => {}))

it('draws and announces nothing while a chunk may still arrive fast, only aria-busy', () => {
  const { container } = render(<>{lazyView(pending())()}</>)
  expect(screen.queryByRole('status')).toBeNull()
  expect(
    container.querySelector('[data-slot="state-block-skeleton"]'),
  ).toBeNull()
  const wait = container.firstElementChild
  expect(wait).toHaveAttribute('aria-busy', 'true')
  expect(wait).toBeEmptyDOMElement()
})

it('holds skeleton rows, never a spinner, while a slow view loads', async () => {
  render(<>{lazyView(pending())()}</>)
  const status = await screen.findByRole('status')
  expect(status).toHaveTextContent('Loading…')
  expect(status).toHaveAttribute('data-state', 'loading')
  expect(
    status.querySelectorAll('[data-slot="state-block-skeleton"]').length,
  ).toBeGreaterThan(0)
  // The delay is spent once: the rows show with the status, not a delay later.
  expect(
    status.querySelector('[data-slot="state-block-rows"]'),
  ).not.toHaveClass('invisible')
})

it('withholds sibling trailing rows inside ShellSuspense until the lazy view resolves', async () => {
  let resolveChunk!: (mod: { default: () => ReactElement }) => void
  const DelayedView = lazy(
    () =>
      new Promise<{ default: () => ReactElement }>((resolve) => {
        resolveChunk = resolve
      }),
  )
  const Route = lazyView(DelayedView)

  render(
    <ShellSuspense>
      <Route />
      <aside>Edition rows</aside>
    </ShellSuspense>,
  )

  expect(screen.queryByText('Edition rows')).toBeNull()

  await act(async () => {
    resolveChunk({ default: () => <main>Loaded tools view</main> })
  })

  expect(await screen.findByText('Loaded tools view')).toBeVisible()
  expect(screen.getByText('Edition rows')).toBeVisible()
})
