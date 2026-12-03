// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ⛔ THE RULE LIVES HERE, SO ITS WITNESS LIVES HERE. `has_more && !error` I wrote by hand twelve
// times in four features before extracting it, and each copy needed its own cell; this one
// tests it ONCE, in the four combinations, so that no screen has to
// prove it again.
//
// The two halves cost, and in opposite directions:
//   · without `has_more`, the notice shows ALWAYS and declares a truncation that does not exist;
//   · without `!error`, it stays floating over a screen that now only shows the failure — and that is not
//     a theoretical case: react-query KEEPS the last good data while flagging the error.
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ListTruncationBadge } from './notices'

it('renders a rich hint visibly instead of coercing it into a native title', () => {
  const { container } = render(
    <ListTruncationBadge
      query={{ data: { has_more: true } }}
      label="Showing one page"
      hint={<code>executed_at</code>}
    />,
  )
  expect(screen.getByText('executed_at').tagName).toBe('CODE')
  expect(container.querySelector('[title]')).toBeNull()
})
import './i18n'

const AVISO = 'Loaded 3 rows; there are more'

function pinta(query: { data?: unknown; error?: unknown }) {
  return render(<ListTruncationBadge query={query} label={AVISO} hint="why" />)
}

describe('ListTruncationBadge — las cuatro combinaciones', () => {
  it('shows when there is more and the read went well', () => {
    pinta({ data: { has_more: true }, error: null })
    expect(screen.getByText(AVISO)).toBeVisible()
  })

  it('does NOT show when the engine says there is no more', () => {
    pinta({ data: { has_more: false }, error: null })
    expect(screen.queryByText(AVISO)).toBeNull()
  })

  /** The case that motivated the guard: stale data with `has_more` AND an error on top. */
  it('does NOT show on error, even if the old data says there is more', () => {
    pinta({ data: { has_more: true }, error: new Error('boom') })
    expect(screen.queryByText(AVISO)).toBeNull()
  })

  it('does NOT show with no data at all', () => {
    pinta({ data: undefined, error: null })
    expect(screen.queryByText(AVISO)).toBeNull()
  })

  /**
   * ⛔ AND A `has_more` THAT IS NOT THE BOOLEAN `true` TURNS NOTHING ON. The type of `data` is
   * `unknown` with a cast inside —a TypeScript assertion, not a runtime check—,
   * so a `"false"` string from the transport would be truthy and would render the notice. The check
   * is `=== true` and this cell is what pins it; without it, the mutant that goes back to truthy
   * ESCAPES. The external cross-check pointed it out.
   */
  it('a truthy has_more that is not true does NOT turn the notice on', () => {
    pinta({ data: { has_more: 'false' }, error: null })
    expect(screen.queryByText(AVISO)).toBeNull()
  })

  /** The `hint` text travels to the attribute that shows it; otherwise the notice is a headline with no reason. */
  it('the reason travels in the title', () => {
    pinta({ data: { has_more: true }, error: null })
    expect(screen.getByText(AVISO)).toHaveAttribute('title', 'why')
  })
})

/**
 * ⛔ THE `filas` PROP, AND THE DIRECTION THAT REALLY MATTERS IS THE THIRD. It was added because with
 *    `{items: [], has_more: true}` the notice rendered ON TOP of the empty state —«No active
 *    members» and «Loaded 0 …; there are more» at once, a message that contradicts itself
 *    (cross-check F-04)—. It is OPTIONAL on purpose: this component has ~100 callers in
 *    `web/src` and not all of them pass an envelope with `items`, so requiring it inside would have turned off
 *    other people's notices SILENTLY. The third case is the one that guards that promise.
 */
// Partial data is one muted line under the toolbar, as the state set draws it: a fact about
// the list, never a warning chip and never a banner. The line is a block of its own, not a
// paragraph: a rich hint is the notice's paragraph, the first one a reader of it finds.
it('says partial data in one muted line, not a warning chip', () => {
  pinta({ data: { has_more: true }, error: null })
  const line = screen.getByText(AVISO)
  expect(line.tagName).toBe('DIV')
  expect(line).toHaveClass('text-caption', 'text-text-3')
  expect(line).not.toHaveClass('bg-warning-soft')
  expect(line).not.toHaveClass('text-warning')
})

// V4: the verdict on f8f16fe4 read Providers' notice as two lines, the count and then
// its hint as a paragraph of its own. Partial data is ONE muted line: the hint follows the
// count on it, after a middle dot.
it('keeps a rich hint on the one muted line of the count', () => {
  const { container } = render(
    <ListTruncationBadge
      query={{ data: { has_more: true } }}
      label="Showing 1,000 providers; there are more"
      hint={
        <>
          Narrow it, or use <code>olivares provider ls</code>.
        </>
      }
    />,
  )
  const line = container.querySelector('[data-slot="list-truncation"]')!
  expect(line).toHaveClass('text-caption', 'text-text-3')
  expect(line).toHaveTextContent(
    'Showing 1,000 providers; there are more · Narrow it, or use olivares provider ls.',
  )
  expect(line.contains(screen.getByText('olivares provider ls'))).toBe(true)
  expect(container.querySelectorAll('p')).toHaveLength(0)
  expect(
    container.querySelectorAll('[data-slot="list-truncation"]'),
  ).toHaveLength(1)
})

describe('ListTruncationBadge — la guarda de filas', () => {
  it('with rows 0 it does NOT show, even if the engine says there is more', () => {
    render(
      <ListTruncationBadge
        query={{ data: { has_more: true }, error: null }}
        label={AVISO}
        hint="why"
        filas={0}
      />,
    )
    expect(screen.queryByText(AVISO)).toBeNull()
  })

  it('with rows > 0 it shows as always', () => {
    render(
      <ListTruncationBadge
        query={{ data: { has_more: true }, error: null }}
        label={AVISO}
        hint="why"
        filas={3}
      />,
    )
    expect(screen.getByText(AVISO)).toBeVisible()
  })

  it('⛔ WITHOUT the prop it behaves as before — callers that do not pass it do not change', () => {
    pinta({ data: { has_more: true }, error: null })
    expect(screen.getByText(AVISO)).toBeVisible()
  })
})
