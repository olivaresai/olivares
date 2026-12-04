// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { TooltipProvider } from '@/components/ui/tooltip'
import { PaneTabs, tabsThatFit } from './pane-tabs'

// jsdom lays nothing out: a tab is 8 px a letter plus 16 px, More is 28 px, the strip 100 px.
function layout() {
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockImplementation(
    function (this: HTMLElement) {
      if (this.getAttribute('role') === 'radio')
        return 8 * (this.textContent ?? '').length + 16
      if (this.getAttribute('aria-label') === 'More') return 28
      return 0
    },
  )
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(
    function (this: Element) {
      return this.getAttribute('data-slot') === 'pane-tabs' ? 100 : 0
    },
  )
}

const tabs = (values: string[]) => values.map((v) => ({ value: v, label: v }))
const strip = () =>
  within(screen.getByRole('radiogroup', { name: 'Panels' }))
    .getAllByRole('radio')
    .map((r) => r.textContent)

afterEach(() => vi.restoreAllMocks())

describe('PaneTabs', () => {
  it('keeps showing the right tabs when a tab before them leaves the list', () => {
    layout()
    const props = {
      value: 'e',
      onValueChange: () => {},
      label: 'Panels',
      moreLabel: 'More',
    }
    // 24 px each: the chosen e and the leading a and b fit beside More in 100 px.
    const view = render(
      <PaneTabs {...props} options={tabs(['a', 'b', 'c', 'd', 'e'])} />,
      { wrapper: TooltipProvider },
    )
    expect(strip()).toEqual(['a', 'b', 'e'])
    // A right withdrawn takes b away: the strip must not shift onto the wrong tabs or
    // past the end of the list before it measures again. Four tabs (96 px) then all fit.
    view.rerender(<PaneTabs {...props} options={tabs(['a', 'c', 'd', 'e'])} />)
    expect(strip()).toEqual(['a', 'c', 'd', 'e'])
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
    expect(screen.getByRole('radio', { name: 'e' })).toBeChecked()
  })

  it('never puts a pinned tab under More: short of room, it shows by its icon and keeps its name', () => {
    vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockImplementation(
      function (this: HTMLElement) {
        if (this.getAttribute('role') === 'radio')
          return this.closest('[data-strip="compact"]')
            ? 20
            : 8 * (this.textContent ?? '').length + 16
        if (this.getAttribute('aria-label') === 'More') return 28
        return 0
      },
    )
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(
      function (this: Element) {
        return this.getAttribute('data-slot') === 'pane-tabs' ? 100 : 0
      },
    )
    const pinned = (v: string) => ({
      value: v,
      label: v,
      text: v,
      icon: <svg data-icon={v} />,
      pinned: true,
    })
    render(
      <PaneTabs
        value="x"
        onValueChange={() => {}}
        label="Panels"
        moreLabel="More"
        options={[
          pinned('alpha'),
          pinned('beta'),
          pinned('gamma'),
          { value: 'x', label: 'x' },
        ]}
      />,
      { wrapper: TooltipProvider },
    )
    // 56 px each with their words: they do not fit in 100; by their icons (20 px) they do.
    expect(strip()).toEqual(['alpha', 'beta', 'gamma', 'x'])
    const alpha = screen.getByRole('radio', { name: 'alpha' })
    expect(alpha).toHaveAttribute('title', 'alpha')
    expect(alpha.querySelector('[data-icon="alpha"]')).not.toBeNull()
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
  })
})

describe('tabsThatFit', () => {
  const chrome = { padding: 0, gap: 0, more: 10 }
  it('shows every tab with its words where they all fit', () => {
    expect(
      tabsThatFit([20, 20, 20], [5, 5, 5], [true, false, false], 2, 60, chrome),
    ).toEqual({ shown: [0, 1, 2], compact: false })
  })
  it('keeps the pinned and the chosen tabs, and the leading others that fit beside More', () => {
    expect(
      tabsThatFit(
        [20, 20, 20, 20],
        [5, 5, 5, 5],
        [true, false, false, false],
        3,
        70,
        chrome,
      ),
    ).toEqual({ shown: [0, 1, 3], compact: false })
  })
  it('draws the pinned tabs by their icons where their words do not fit, the others by theirs', () => {
    // By their icons the two pinned tabs take 10 px; the third keeps its words (40 px).
    expect(
      tabsThatFit([40, 40, 40], [5, 5, 40], [true, true, false], 0, 45, chrome),
    ).toEqual({ shown: [0, 1], compact: true })
    expect(
      tabsThatFit([40, 40, 40], [5, 5, 40], [true, true, false], 0, 50, chrome),
    ).toEqual({ shown: [0, 1, 2], compact: true })
  })
})
