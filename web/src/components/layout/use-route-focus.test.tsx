// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { fireEvent, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { useRouteFocus } from './use-route-focus'

function Shell({
  pathname,
  children,
}: {
  pathname: string
  children?: ReactNode
}) {
  useRouteFocus(pathname)
  return (
    <>
      <nav data-slot="sidebar">
        <a href="/files">Files</a>
      </nav>
      <main id="main-content" tabIndex={-1}>
        <input aria-label="Search" />
        {children}
      </main>
    </>
  )
}

describe('focus after navigation', () => {
  it('moves focus from the navigation to the page when the path changes', () => {
    const { rerender } = render(<Shell pathname="/sessions" />)
    screen.getByRole('link', { name: 'Files' }).focus()
    rerender(<Shell pathname="/files" />)
    expect(document.activeElement).toBe(document.getElementById('main-content'))
  })

  it('leaves focus alone on the first render and when the path does not change', () => {
    const { rerender } = render(<Shell pathname="/sessions" />)
    expect(document.activeElement).toBe(document.body)
    screen.getByRole('link', { name: 'Files' }).focus()
    rerender(<Shell pathname="/sessions" />)
    expect(document.activeElement).toBe(
      screen.getByRole('link', { name: 'Files' }),
    )
  })

  it('does not take focus from a field the new page focused itself', () => {
    const { rerender } = render(<Shell pathname="/sessions" />)
    screen.getByRole('link', { name: 'Files' }).focus()
    rerender(<Shell pathname="/files" />)
    screen.getByRole('textbox', { name: 'Search' }).focus()
    rerender(<Shell pathname="/files" />)
    expect(document.activeElement).toBe(
      screen.getByRole('textbox', { name: 'Search' }),
    )
  })

  it('leaves focus where a page already put it', () => {
    function Focused({ pathname }: { pathname: string }) {
      return (
        <Shell pathname={pathname}>
          <PageField />
        </Shell>
      )
    }
    function PageField() {
      return <input aria-label="Composer" ref={(el) => el?.focus()} />
    }
    const { rerender } = render(<Shell pathname="/sessions" />)
    rerender(<Focused pathname="/sessions/1" />)
    expect(document.activeElement).toBe(
      screen.getByRole('textbox', { name: 'Composer' }),
    )
  })
})

// The mark of the person's first key or pointer is the document's, so each case loads the hook
// afresh, as a newly opened page does.
async function freshShell() {
  vi.resetModules()
  const { useRouteFocus: hook } = await import('./use-route-focus')
  return function FreshShell({ pathname }: { pathname: string }) {
    hook(pathname)
    return (
      <>
        <a href="#main-content">Skip to content</a>
        <nav data-slot="sidebar">
          <a href="/files">Files</a>
        </nav>
        <main id="main-content" tabIndex={-1}>
          <input aria-label="Search" />
        </main>
      </>
    )
  }
}

describe('focus while a fresh page settles', () => {
  it('leaves focus on the document when the console moves the path before the person acts', async () => {
    // `/` redirects to the start page after the shell has drawn: no navigation of theirs,
    // so their first Tab must still reach the skip link.
    const FreshShell = await freshShell()
    const { rerender } = render(<FreshShell pathname="/" />)
    rerender(<FreshShell pathname="/sessions" />)
    expect(document.activeElement).toBe(document.body)
  })

  it('moves focus to the page once the person has pressed a key or a pointer', async () => {
    for (const act of [
      () => fireEvent.keyDown(window, { key: 'Enter' }),
      () => fireEvent.pointerDown(window),
    ]) {
      const FreshShell = await freshShell()
      const { rerender, unmount } = render(<FreshShell pathname="/sessions" />)
      act()
      rerender(<FreshShell pathname="/files" />)
      expect(document.activeElement).toBe(
        document.getElementById('main-content'),
      )
      unmount()
    }
  })
})
