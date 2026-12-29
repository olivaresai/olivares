// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { Well } from './well'

type Side = 'scrollWidth' | 'clientWidth' | 'scrollHeight' | 'clientHeight'
const restore: Array<() => void> = []

/** The layout jsdom does not have: what a well holds, and how much of it shows. */
function layout(sizes: Partial<Record<Side, () => number>>) {
  for (const [side, read] of Object.entries(sizes)) {
    const own = Object.getOwnPropertyDescriptor(HTMLElement.prototype, side)
    Object.defineProperty(HTMLElement.prototype, side, {
      configurable: true,
      get: read,
    })
    restore.push(() => {
      if (own) Object.defineProperty(HTMLElement.prototype, side, own)
      else
        delete (HTMLElement.prototype as unknown as Record<string, unknown>)[
          side
        ]
    })
  }
}

describe('Well', () => {
  afterEach(() => {
    while (restore.length) restore.pop()!()
  })

  it('is a flat recess that keeps the lines of machine text as they are', () => {
    render(<Well label="Result">{'ok  parts\n  2 files'}</Well>)
    const well = screen.getByText(/2 files/)
    expect(well).toHaveClass(
      'rounded-well',
      'bg-well',
      'font-mono',
      'text-mono-s',
      'whitespace-pre',
      // Nothing is drawn round it, and forced colors still find an edge to draw.
      'border-transparent',
    )
    expect(well.className).not.toMatch(/shadow/)
    expect(well.textContent).toBe('ok  parts\n  2 files')
  })

  it('writes what a failed command said in the color of a failure', () => {
    render(
      <Well label="Result" tone="bad">
        exit 1
      </Well>,
    )
    expect(screen.getByText('exit 1')).toHaveClass('text-bad')
    expect(screen.getByText('exit 1')).not.toHaveClass('text-text-2')
  })

  // A box that shows all it holds is not a place to stop on the way through the page.
  it('is no tab stop while everything shows', () => {
    layout({ scrollHeight: () => 90, clientHeight: () => 90 })
    render(<Well label="Result">ok</Well>)
    const well = screen.getByText('ok')
    expect(well).not.toHaveAttribute('tabindex')
    expect(well).not.toHaveAttribute('role')
    expect(well).not.toHaveAttribute('aria-label')
  })

  it.each([
    ['down', { scrollHeight: () => 900, clientHeight: () => 384 }],
    ['sideways', { scrollWidth: () => 900, clientWidth: () => 322 }],
  ])(
    'takes the keyboard, by its name, when it scrolls %s',
    (_direction, sizes) => {
      layout(sizes)
      render(<Well label="Result">ok</Well>)
      const well = screen.getByRole('group', { name: 'Result' })
      expect(well).toHaveAttribute('tabindex', '0')
      expect(well).toHaveClass('focus-ring')
    },
  )

  it('measures again when what it holds changes', () => {
    let held = 90
    layout({ scrollHeight: () => held, clientHeight: () => 90 })
    const { rerender } = render(<Well label="Result">one line</Well>)
    expect(screen.queryByRole('group')).toBeNull()
    held = 900
    rerender(<Well label="Result">many lines</Well>)
    expect(screen.getByRole('group', { name: 'Result' })).toHaveTextContent(
      'many lines',
    )
    held = 90
    rerender(<Well label="Result">one line</Well>)
    expect(screen.queryByRole('group')).toBeNull()
  })
})
