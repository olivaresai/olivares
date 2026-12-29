// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE FRAME FROM A KEYBOARD: a skip link first, then the left navigation, then the top bar,
// then the work. The navigation, the bar and the work are stood in for, each with one
// control, because the claim here is about the ORDER the frame gives them and not about
// their contents (each owns its own suite).
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { AppFrame } from './app-frame'

function Frame() {
  return (
    <AppFrame
      sidebar={
        <nav data-slot="sidebar">
          <a href="/sessions">navigation link</a>
        </nav>
      }
      topbar={
        <header data-slot="topbar">
          <button type="button">top bar button</button>
        </header>
      }
    >
      <button type="button">work button</button>
    </AppFrame>
  )
}

describe('the frame from a keyboard', () => {
  it('offers a skip link as the very first stop, and it moves focus to the work', async () => {
    const user = userEvent.setup()
    render(<Frame />)
    await user.tab()
    const skip = screen.getByRole('link', { name: 'Skip to content' })
    expect(skip).toHaveFocus()
    expect(skip).toHaveAttribute('href', '#main-content')
    await user.keyboard('{Enter}')
    expect(document.getElementById('main-content')).toHaveFocus()
  })

  it('tabs through the navigation, the top bar, then the work', async () => {
    const user = userEvent.setup()
    render(<Frame />)
    await user.tab() // skip link
    await user.tab()
    expect(screen.getByRole('link', { name: 'navigation link' })).toHaveFocus()
    await user.tab()
    expect(screen.getByRole('button', { name: 'top bar button' })).toHaveFocus()
    await user.tab()
    expect(screen.getByRole('button', { name: 'work button' })).toHaveFocus()
  })

  it('puts the navigation beside the sheet, the top bar above the work', () => {
    render(<Frame />)
    const main = document.querySelector('main#main-content') as HTMLElement
    const sheet = main.closest('[data-slot="sheet"]') as HTMLElement
    expect(sheet).not.toBeNull()
    expect(sheet.firstElementChild?.getAttribute('data-slot')).toBe('topbar')
    const sidebar = document.querySelector(
      '[data-slot="sidebar"]',
    ) as HTMLElement
    expect(sidebar.nextElementSibling).toBe(sheet)
    expect(sheet.contains(sidebar)).toBe(false)
    // One sheet on the darker frame: 8 px from the window, inside the one line every panel
    // has and with no shadow under it; flat and edge to edge on a phone.
    expect(sheet).toHaveClass(
      'rounded-panel',
      'my-2',
      'mr-2',
      'shadow-[var(--shadow-card)]',
      'max-[760px]:m-0',
      'max-[760px]:rounded-none',
      'max-[760px]:shadow-none',
    )
    expect(sheet.className).not.toMatch(/shadow-raised|(^|\s)border(-|\s|$)/)
    // No phone bar: below 761 px the same navigation is a drawer.
    expect(document.querySelector('[data-slot="phone-bar"]')).toBeNull()
  })
})

describe('the line at the top of the sheet', () => {
  it('draws the notice above the top bar, inside the sheet', () => {
    render(
      <AppFrame
        sidebar={<nav data-slot="sidebar" />}
        topbar={<header data-slot="topbar" />}
        notice={<p data-slot="notice-line">notice</p>}
      >
        <p>work</p>
      </AppFrame>,
    )
    const sheet = document.querySelector('[data-slot="sheet"]') as HTMLElement
    const first = sheet.firstElementChild as HTMLElement
    expect(first.getAttribute('data-slot')).toBe('notice-line')
    expect(first.nextElementSibling?.getAttribute('data-slot')).toBe('topbar')
  })
})
