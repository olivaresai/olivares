// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The timeline of CONCEPT §3 (prototype `.timeline`): a list of events on one rule, each with a
// hollow dot in its tone, a title and a caption. Enterprise V11 (Budgets › recent alerts)
// and §4.19 (automations › recent runs) draw it. The tone is never carried by the color alone:
// the dot is decoration and the title says what happened.
import { render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { Timeline, TimelineEvent } from './timeline'

describe('Timeline', () => {
  it('is a list of events, each a title and a caption with its tone on the dot', () => {
    render(
      <Timeline aria-label="Recent alerts">
        <TimelineEvent
          tone="warn"
          title="Daily reached 80 %"
          caption="Today 15:12"
        />
        <TimelineEvent
          tone="bad"
          title="Monthly exceeded its limit"
          caption="8 Nov 18:40"
        />
        <TimelineEvent title="Monthly reached 50 %" caption="5 Nov 11:02" />
      </Timeline>,
    )
    const list = screen.getByRole('list', { name: 'Recent alerts' })
    const items = within(list).getAllByRole('listitem')
    expect(items).toHaveLength(3)
    expect(within(items[0]).getByText('Daily reached 80 %')).toBeInTheDocument()
    expect(within(items[0]).getByText('Today 15:12')).toBeInTheDocument()
    const dots = list.querySelectorAll('[data-slot="timeline-dot"]')
    expect(dots).toHaveLength(3)
    for (const d of dots) expect(d).toHaveAttribute('aria-hidden', 'true')
    expect(dots[0].className).toMatch(/border-warn/)
    expect(dots[1].className).toMatch(/border-bad/)
    expect(dots[2].className).toMatch(/border-text-3/)
    // One rule joins the events, beside the list (decoration, hidden from the tree).
    const rule = list.parentElement?.querySelector(
      '[data-slot="timeline-rule"]',
    )
    expect(rule).toHaveAttribute('aria-hidden', 'true')
  })
})
