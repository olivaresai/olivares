// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { renderIntel, screen, within } from '@/test/intel'
import { TodayColumn } from './today-column'
import './i18n'

const figures = {
  sessions: 3,
  costMicroUsd: 1_200_000,
  approvals: 1,
  failed: 0,
  blocks: null,
}

// V5: the column draws a budget figure an edition hands it, and nothing without one.
describe('Today column: the budget figure an edition fills', () => {
  it('draws the label, the words and a named meter for the figure it is given', () => {
    renderIntel(
      <TodayColumn
        figures={figures}
        budget={{
          label: 'Cost vs daily budget',
          value: '$1.20 of $5.00',
          percent: 24,
          warn: false,
          over: false,
        }}
      />,
    )
    const today = screen.getByRole('region', { name: 'Today' })
    expect(within(today).getByText('Cost vs daily budget')).toBeInTheDocument()
    expect(within(today).getByText('$1.20 of $5.00')).toBeInTheDocument()
    expect(
      within(today).getByRole('meter', { name: 'Cost vs daily budget' }),
    ).toHaveAttribute('aria-valuenow', '24')
  })

  it('draws no meter when the figure has no percent, and tints a figure over its limit', () => {
    renderIntel(
      <TodayColumn
        figures={figures}
        budget={{
          label: 'Cost vs daily budget',
          value: 'At least $5.20 of $5.00',
          percent: null,
          warn: false,
          over: true,
        }}
      />,
    )
    expect(screen.queryByRole('meter')).toBeNull()
    expect(screen.getByText('At least $5.20 of $5.00')).toHaveClass(
      'text-danger',
    )
  })

  it('shows the budget alone when it is the only figure', () => {
    renderIntel(
      <TodayColumn
        figures={{
          sessions: null,
          costMicroUsd: null,
          approvals: null,
          failed: null,
          blocks: null,
        }}
        budget={{
          label: 'Cost vs daily budget',
          value: '$1.20 of $5.00',
          percent: 24,
          warn: false,
          over: false,
        }}
      />,
    )
    expect(screen.getByText('$1.20 of $5.00')).toBeInTheDocument()
  })
})

// V5: the blocks the policy made today are a figure of the column. A count of
// zero is an answer and is drawn; a read the page does not have is left out, never a zero.
describe('Today column: the blocks figure', () => {
  const base = {
    sessions: 3,
    costMicroUsd: 1_200_000,
    approvals: 1,
    failed: 0,
  }

  it('draws the number of blocked calls under its label', () => {
    renderIntel(<TodayColumn figures={{ ...base, blocks: 4 }} />)
    const today = screen.getByRole('region', { name: 'Today' })
    expect(
      within(today).getByText('Blocked calls').closest('[data-slot="figure"]'),
    ).toHaveTextContent('4')
  })

  it('draws a real zero', () => {
    renderIntel(<TodayColumn figures={{ ...base, blocks: 0 }} />)
    const today = screen.getByRole('region', { name: 'Today' })
    expect(
      within(today).getByText('Blocked calls').closest('[data-slot="figure"]'),
    ).toHaveTextContent('0')
  })

  it('leaves the figure out when the page has no answer for it', () => {
    renderIntel(<TodayColumn figures={{ ...base, blocks: null }} />)
    const today = screen.getByRole('region', { name: 'Today' })
    expect(within(today).queryByText('Blocked calls')).toBeNull()
    expect(within(today).getByText('Sessions')).toBeInTheDocument()
  })
})

// The pre-RC4 gallery: on Business the column held three figures in a two-column grid and
// left a fourth cell empty. The figures now share one row that fills whatever their number,
// and each opens the page it comes from where the person may open it.
describe('Today strip: one row of figures, each a way to its page', () => {
  it('lays three figures in one filled row, with no fixed two-column grid', () => {
    renderIntel(
      <TodayColumn
        figures={{ ...figures, sessions: null, costMicroUsd: null, blocks: 0 }}
      />,
    )
    const today = screen.getByRole('region', { name: 'Today' })
    const grid = today.querySelector('[data-slot="figures"] > div')!
    expect(grid.className).not.toMatch(/(^|\s)grid-cols-2(\s|$)/)
    expect(grid.className).toContain('auto-fit')
    expect(today.querySelectorAll('[data-slot="figure"]')).toHaveLength(3)
  })

  it('opens the page of a figure it has a link for, and leaves the others plain', () => {
    renderIntel(
      <TodayColumn
        figures={figures}
        links={{ approvals: '/permissions', sessions: '/sessions' }}
      />,
    )
    const today = screen.getByRole('region', { name: 'Today' })
    expect(
      within(today).getByRole('link', { name: /Approvals waiting/ }),
    ).toHaveAttribute('href', '/permissions')
    expect(
      within(today).getByRole('link', { name: /Sessions/ }),
    ).toHaveAttribute('href', '/sessions')
    expect(within(today).queryByRole('link', { name: /Failed/ })).toBeNull()
  })
})
