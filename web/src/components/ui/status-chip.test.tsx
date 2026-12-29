// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { StatusChip, StatusDot, StatusShape, type Status } from './status-chip'

describe('StatusChip', () => {
  it('keeps a state name as text and hides its decorative dot', () => {
    const { container } = render(
      <StatusChip tone="warn">{'Needs <script>you</script>'}</StatusChip>,
    )
    expect(screen.getByText('Needs <script>you</script>')).toBeInTheDocument()
    expect(container.querySelector('script')).toBeNull()
    expect(container.querySelector('[data-slot="status-dot"]')).toHaveAttribute(
      'aria-hidden',
      'true',
    )
  })

  it('is an 8 px dot and its word: calm in the second tone, a failure in its ink', () => {
    render(
      <>
        <StatusChip tone="ok">Valid</StatusChip>
        <StatusChip tone="warn">Rotate in 12 days</StatusChip>
        <StatusChip tone="bad">Failed</StatusChip>
      </>,
    )
    const chip = (word: string) =>
      screen.getByText(word).closest('[data-slot="status-chip"]')!
    expect(chip('Valid')).toHaveClass(
      'gap-2',
      'text-caption',
      'font-medium',
      'text-text-2',
    )
    expect(chip('Valid').querySelector('[data-slot="status-dot"]')).toHaveClass(
      'size-2',
      'rounded-full',
      'bg-ok',
    )
    // A warning is the dot alone; the word stays calm.
    expect(chip('Rotate in 12 days')).toHaveClass('text-text-2')
    expect(
      chip('Rotate in 12 days').querySelector('[data-slot="status-dot"]'),
    ).toHaveClass('bg-warn')
    expect(chip('Failed')).toHaveClass('font-medium', 'text-bad')
  })

  // What waits for the person is warm before it is read: a hand, and the word heavier too.
  it('says what waits for the person with a hand and a warm word', () => {
    render(<StatusChip tone="need">Waiting for approval</StatusChip>)
    const chip = screen
      .getByText('Waiting for approval')
      .closest('[data-slot="status-chip"]')!
    expect(chip).toHaveClass('font-bold', 'text-warn')
    expect(chip.querySelector('[data-shape="hand"]')).toHaveClass('text-warn')
    expect(chip.querySelector('[data-slot="status-dot"]')).toBeNull()
  })

  it('takes a state of work, with its shape and its ink', () => {
    render(
      <>
        <StatusChip status="working">Working</StatusChip>
        <StatusChip status="failed">Failed</StatusChip>
      </>,
    )
    const chip = (word: string) =>
      screen.getByText(word).closest('[data-slot="status-chip"]')!
    expect(chip('Working')).toHaveClass('text-text-2')
    expect(chip('Working').querySelector('[data-shape="ring"]')).not.toBeNull()
    expect(chip('Failed')).toHaveClass('text-bad')
    expect(chip('Failed').querySelector('[data-shape="cross"]')).not.toBeNull()
  })

  it('rejects a blank state word', () => {
    expect(() => render(<StatusChip>{'  '}</StatusChip>)).toThrow(/state word/)
  })
})

// THE ONE DRAWING OF EACH STATE, for every place that says what a session, an agent or a task is
// doing. Green is right or at work, amber waits for a person, red failed, grey is at rest; the
// shapes differ, so a color never says a state alone (WCAG 1.4.1), and none of them moves.
describe('StatusShape', () => {
  const SHAPES: [Status, string, string][] = [
    ['working', 'ring', 'text-ok'],
    ['needs-you', 'hand', 'text-warn'],
    ['done', 'check', 'text-ok'],
    ['failed', 'cross', 'text-bad'],
    ['paused', 'circled-pause', 'text-text-3'],
    ['asleep', 'moon', 'text-text-3'],
    ['idle', 'pause', 'text-text-3'],
  ]

  it.each(SHAPES)('draws %s as a still, 14 px %s', (status, shape, ink) => {
    const { container } = render(<StatusShape status={status} />)
    const drawn = container.querySelector('svg')!
    expect(drawn).toHaveAttribute('data-shape', shape)
    expect(drawn).toHaveAttribute('aria-hidden', 'true')
    expect(drawn).toHaveClass('size-3.5', ink)
    expect(drawn.getAttribute('class')).not.toMatch(
      /animate-|transition|pulse|ping|spin|shadow-/,
    )
  })

  it('is an image where a word names it', () => {
    render(<StatusShape status="working" role="img" aria-label="Working" />)
    expect(screen.getByRole('img', { name: 'Working' })).toHaveAttribute(
      'data-shape',
      'ring',
    )
  })

  it('takes the place of the dot for live work', () => {
    const { container } = render(<StatusDot tone="ok" ring />)
    expect(container.querySelector('[data-shape="ring"]')).not.toBeNull()
    expect(container.querySelector('[data-slot="status-dot"]')).toBeNull()
  })
})
