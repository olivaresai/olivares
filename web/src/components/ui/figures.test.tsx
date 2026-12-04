// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { MetricStat, StatGrid } from './figures'

describe('linked figures', () => {
  it('names the link by its caption and excludes the icon', () => {
    render(
      <MetricStat
        href="/backups"
        label="Last backup"
        value="7 hours ago"
        caption="Within target"
        icon={<svg role="img" aria-label="Backup icon" />}
      />,
    )

    expect(
      screen.getByRole('link', {
        name: /^Last backup\s+7 hours ago\s*Within target$/,
      }),
    ).toHaveAttribute('href', '/backups')
  })

  it('names the link by its visible badge', () => {
    render(
      <MetricStat
        href="/usage"
        label="Requests"
        value="12"
        aside={<span>Live</span>}
      />,
    )

    expect(
      screen.getByRole('link', { name: /^Requests\s*Live\s+12$/ }),
    ).toHaveAttribute('href', '/usage')
  })
})

// V13: from 761 to 960 px the sidebar is the rail and the figures strip is two per row;
// below and above that band the cells fit as many as the width holds.
describe('the figures strip by width', () => {
  it('is two per row in the rail band only, unless it is two at every width', () => {
    const { container, rerender } = render(
      <StatGrid>
        <MetricStat label="Spend" value="12" />
        <MetricStat label="Runs" value="3" />
        <MetricStat label="Findings" value="0" />
      </StatGrid>,
    )
    const grid = () =>
      container.querySelector('[data-slot="figures"] > div') as HTMLElement
    const classes = () => grid().className.split(/\s+/)
    expect(classes()).toContain('min-[761px]:max-[960px]:grid-cols-2')
    expect(classes()).toContain(
      'grid-cols-[repeat(auto-fit,minmax(11rem,1fr))]',
    )
    rerender(
      <StatGrid columns={2}>
        <MetricStat label="Spend" value="12" />
      </StatGrid>,
    )
    expect(classes()).toContain('grid-cols-2')
    expect(classes().some((c) => c.startsWith('min-[761px]'))).toBe(false)
  })
})
