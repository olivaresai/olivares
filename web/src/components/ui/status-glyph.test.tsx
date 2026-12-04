// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// COLOR NEVER CARRIES A STATUS ALONE. A `StatusGlyph` renders its word, beside the shape or
// as the shape's accessible name, and it fails when it has no word to render.
import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { RunningRing, StatusGlyph, type Status } from './status-glyph'

const WORDS: Array<[Status, string]> = [
  ['working', 'Working'],
  ['needs-you', 'Needs you'],
  ['done', 'Done'],
  ['failed', 'Failed'],
  ['paused', 'Paused'],
  ['idle', 'Not started'],
]

describe('StatusGlyph without its word fails', () => {
  const quiet = vi.spyOn(console, 'error').mockImplementation(() => undefined)
  afterEach(() => quiet.mockClear())

  it('throws on a blank word', () => {
    expect(() => render(<StatusGlyph status="done" label="  " />)).toThrow(
      /word/,
    )
    expect(() => render(<StatusGlyph status="done" label="" />)).toThrow(/word/)
  })

  it('throws on a status it has no word for', () => {
    expect(() =>
      render(<StatusGlyph status={'finished' as unknown as Status} />),
    ).toThrow(/word/)
  })
})

describe('StatusGlyph renders its word', () => {
  it.each(WORDS)('%s shows the word "%s" beside its shape', (status, word) => {
    const { container } = render(<StatusGlyph status={status} />)
    const glyph = container.querySelector('[data-slot="status-glyph"]')!
    expect(glyph).toHaveAttribute('data-status', status)
    expect(glyph).toHaveTextContent(word)
    // The shape is decoration once the word is there.
    expect(glyph.querySelector('svg, [data-shape]')).toHaveAttribute(
      'aria-hidden',
      'true',
    )
  })

  it.each(WORDS)(
    '%s without a visible word is an image named "%s"',
    (status, word) => {
      render(<StatusGlyph status={status} showLabel={false} />)
      const img = screen.getByRole('img', { name: word })
      expect(img).toHaveAttribute('data-status', status)
      expect(img.textContent).toBe('')
    },
  )

  it('carries a detail after the word, in the visible text and in the name', () => {
    const { container, rerender } = render(
      <StatusGlyph status="working" detail="6m 12s" />,
    )
    expect(container).toHaveTextContent('Working · 6m 12s')
    rerender(<StatusGlyph status="working" detail="6m 12s" showLabel={false} />)
    expect(
      screen.getByRole('img', { name: 'Working · 6m 12s' }),
    ).toBeInTheDocument()
  })

  it('takes a caller word in place of the default one', () => {
    render(<StatusGlyph status="needs-you" label="Handoff to you" />)
    expect(screen.getByText('Handoff to you')).toBeInTheDocument()
  })

  it.each(WORDS)('%s uses the shared 8 px dot without a box', (status) => {
    const { container } = render(<StatusGlyph status={status} />)
    const dot = container.querySelector('[data-slot="status-dot"]')!
    expect(dot).not.toBeNull()
    expect(dot).toHaveClass('size-2', 'rounded-full')
    expect(container.firstChild).not.toHaveClass('border', 'bg-surface')
  })

  it('says «needs you» in bold warm ink and a failure in its own ink; the rest stay calm', () => {
    const { container, rerender } = render(<StatusGlyph status="needs-you" />)
    expect(container.firstChild).toHaveClass('font-bold', 'text-warn')
    rerender(<StatusGlyph status="failed" />)
    expect(container.firstChild).toHaveClass('font-medium', 'text-bad')
    rerender(<StatusGlyph status="working" />)
    expect(container.firstChild).toHaveClass('text-text-2')
    expect(container.firstChild).not.toHaveClass('font-bold')
  })

  it('working is a solid green dot: the word carries the state, nothing pulses', () => {
    const { container } = render(<StatusGlyph status="working" />)
    const dot = container.querySelector('[data-slot="status-dot"]')!
    expect(dot).toHaveClass('bg-ok')
    expect(dot).not.toHaveClass(
      'animate-pulse-live',
      '[animation-duration:2s]',
      'motion-reduce:animate-none',
      '[[data-motion=reduce]_&]:animate-none',
    )
  })

  // V10: live work is the green dot with a static ring, in every drawing of it.
  it('working draws its dot with the static ring, with the word and without it', () => {
    const { container, rerender } = render(<StatusGlyph status="working" />)
    const dot = () => container.querySelector('[data-slot="status-dot"]')!
    expect(dot()).toHaveAttribute('data-ring', 'static')
    expect(dot().className).toMatch(/shadow-\[0_0_0_3px/)
    rerender(<StatusGlyph status="working" showLabel={false} />)
    expect(dot()).toHaveAttribute('data-ring', 'static')
  })

  it('done has no ring: it shares the green but is a check, and the others are plain dots', () => {
    const { container } = render(<StatusGlyph status="done" />)
    expect(container.querySelector('[data-ring]')).toBeNull()
  })

  // WCAG 1.4.1: without its word, a failure is told by its shape, not by its red alone.
  it('failed without its word is a cross, never a dot another state shares', () => {
    const { container } = render(
      <>
        <StatusGlyph status="failed" showLabel={false} />
        <StatusGlyph status="paused" showLabel={false} />
        <StatusGlyph status="idle" showLabel={false} />
      </>,
    )
    const failed = screen.getByRole('img', { name: 'Failed' })
    expect(failed.querySelector('[data-slot="status-dot"]')).toBeNull()
    expect(failed.querySelector('svg')).toHaveClass('text-bad')
    expect(failed.querySelector('svg')).toHaveAttribute('aria-hidden', 'true')
    // The calm states keep their dot.
    expect(
      container.querySelectorAll(
        '[data-status="paused"] [data-slot="status-dot"], [data-status="idle"] [data-slot="status-dot"]',
      ),
    ).toHaveLength(2)
  })

  it('keeps the legacy working indicator on the shared green dot, solid', () => {
    const { container } = render(<RunningRing />)
    const dot = container.querySelector('[data-slot="status-dot"]')!
    expect(dot).toHaveClass('bg-ok')
    expect(dot).not.toHaveClass('animate-pulse-live')
    expect(container.querySelector('svg')).toBeNull()
  })
})
