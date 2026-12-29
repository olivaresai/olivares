// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE TWO KINDS OF EMPTY, AND WHY THE SECOND ONE HAS A TYPE.
//
// The visual bar says an empty state is one sentence and the next action. That is
// written for a surface which is empty because work has not been done. Measured on the
// seeded estate, four of the ten actionless empty states are the OTHER kind: an
// approvals queue with nothing waiting, a policy with no drift, a kill switch never
// pulled, an identity plane with no leavers. Nothing is owed there, and a button would
// invent work.
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { Button } from './button'
import { EmptyState } from './empty-state'

/** The empty state's own handle (`data-slot`): it carries no role. */
const emptyState = () =>
  document.querySelector('[data-slot="empty-state"]') as HTMLElement

describe('EmptyState', () => {
  it('is a panel with its action when there is work to start', () => {
    render(
      <EmptyState
        title="No routes yet"
        description="Add a route to send matching findings to a destination."
        action={<Button>New route</Button>}
      />,
    )
    const state = emptyState()
    expect(state.getAttribute('data-quiet')).toBeNull()
    expect(screen.getByRole('button', { name: 'New route' })).toBeTruthy()
  })

  it('shows a 56 px tile with the place icon, a real title and the action as any other button', () => {
    render(
      <EmptyState
        icon={<svg data-testid="place-icon" />}
        title="No sessions yet"
        description="A session runs an AI tool in one of your folders."
        action={<Button>New session</Button>}
      />,
    )
    const state = emptyState()
    // Its words keep the drawing's 480 px measure, centred.
    expect(state).toHaveClass('mx-auto', 'max-w-120')
    // The tile is 56 px with the corner of a card, quiet, and holds the place's own icon.
    const tile = state.querySelector('[data-slot="state-tile"]')!
    expect(tile).toHaveClass(
      'size-14',
      'rounded-card',
      'border-line',
      'bg-tile',
      'text-text-2',
    )
    expect(tile).toHaveAttribute('aria-hidden', 'true')
    expect(tile.querySelector('[data-testid="place-icon"]')).not.toBeNull()
    expect(state.querySelector('[data-slot="state-mark"]')).toBeNull()
    expect(screen.getByText('No sessions yet')).toHaveClass(
      'text-[1.375rem]/7',
      'font-extrabold',
      'text-text',
    )
    expect(
      screen.getByText('A session runs an AI tool in one of your folders.'),
    ).toHaveClass('text-body-l', 'text-text-2')
    // Its action has the corner every button has.
    const button = screen.getByRole('button', { name: 'New session' })
    expect(button).toHaveClass('rounded-ctl')
    expect(button.parentElement!.className).not.toMatch(/rounded-/)
  })

  it('names the region it fills with a heading when asked, and is a paragraph otherwise', () => {
    const { unmount } = render(
      <EmptyState
        heading={2}
        title="No sessions yet"
        description="A session runs an AI tool in one of your folders."
      />,
    )
    const title = screen.getByRole('heading', {
      level: 2,
      name: 'No sessions yet',
    })
    // The same drawing as the paragraph it replaces.
    expect(title).toHaveClass(
      'text-[1.375rem]/7',
      'font-extrabold',
      'text-text',
    )
    unmount()
    render(
      <EmptyState
        title="No routes yet"
        description="Add a route to send matching findings to a destination."
      />,
    )
    expect(screen.queryByRole('heading')).toBeNull()
    expect(screen.getByText('No routes yet').tagName).toBe('P')
  })

  it('draws a tile even when the place gives no icon', () => {
    render(<EmptyState title="Nothing yet" description="Nothing to show." />)
    const tile = emptyState().querySelector('[data-slot="state-tile"]')!
    expect(tile).toHaveClass('size-14')
    expect(tile.querySelector('svg')).not.toBeNull()
  })

  it('in a side panel, a sheet, a card or a table body, is the same page made small', () => {
    render(
      <EmptyState
        size="panel"
        title="No revisions yet"
        description="Each saved change appears here."
        action={<Button>New revision</Button>}
      />,
    )
    const state = emptyState()
    expect(state).toHaveClass('py-8')
    expect(state).not.toHaveClass('pt-26')
    // The same tile, at the 38 px it has at the head of a card.
    const tile = state.querySelector('[data-slot="state-tile"]')!
    expect(tile).toHaveClass('size-9.5', 'rounded-tile')
    expect(tile).not.toHaveClass('size-14')
    const title = screen.getByText('No revisions yet')
    expect(title).toHaveClass('text-heading', 'font-extrabold')
    expect(title).not.toHaveClass('text-[1.375rem]/7')
    // Everything else as the page: the sentence and the button.
    expect(screen.getByText('Each saved change appears here.')).toHaveClass(
      'text-body-l',
      'text-text-2',
    )
    expect(screen.getByRole('button', { name: 'New revision' })).toHaveClass(
      'rounded-ctl',
    )
  })

  it('is one quiet line, with no panel and no control, when nothing is owed', () => {
    render(
      <EmptyState
        quiet
        title="No pending approvals"
        description="The queue is clear — nothing is waiting on a decision."
      />,
    )
    const state = emptyState()
    expect(state.getAttribute('data-quiet')).toBe('true')
    // No icon chip and no centred panel: the classes that make one are not there.
    expect(state.className).not.toContain('py-12')
    expect(state.className).not.toContain('text-center')
    expect(state.querySelector('button')).toBeNull()
    expect(state.textContent).toContain('No pending approvals')
  })

  it('is plain content in both shapes, not a live region', () => {
    // A live region that is already filled when it mounts is not announced by many screen
    // readers, and an empty state sits where a spinner was: the spinner is the live region
    // (StateBlock's loading), the empty state is read where the person looks (4.1.3).
    const { rerender } = render(
      <EmptyState
        quiet
        title="No drift findings"
        description="Nothing to see."
      />,
    )
    expect(emptyState().getAttribute('role')).toBeNull()
    expect(screen.queryByRole('status')).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
    rerender(
      <EmptyState title="No drift findings" description="Nothing to see." />,
    )
    expect(emptyState().getAttribute('role')).toBeNull()
    expect(screen.queryByRole('status')).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.getByText('No drift findings')).toBeTruthy()
  })
})
