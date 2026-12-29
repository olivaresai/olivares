// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { TOAST_MS } from './toast'
import type { ToasterProps } from './toaster'

const captured = vi.hoisted(() => [] as ToasterProps[])

vi.mock('sonner', async (importOriginal) => {
  const actual = await importOriginal<typeof import('sonner')>()
  return {
    ...actual,
    Toaster: (props: ToasterProps) => {
      captured.push(props)
      return <div data-testid="sonner-mock" />
    },
  }
})

import { Toaster } from './toaster'

describe('Toaster — WCAG 2.2 AA target-size stack separation', () => {
  beforeEach(() => {
    captured.length = 0
  })

  it('passes expand to Sonner while preserving closeButton, duration, and unstyled', () => {
    render(<Toaster />)

    expect(captured).toHaveLength(1)
    const [props] = captured
    expect(props.expand).toBe(true)
    expect(props.closeButton).toBe(true)
    expect(props.duration).toBe(TOAST_MS)
    expect(props.toastOptions?.unstyled).toBe(true)
  })

  it('allows callers to override expand while keeping unstyled enforced', () => {
    render(<Toaster expand={false} />)

    expect(captured).toHaveLength(1)
    const [props] = captured
    expect(props.expand).toBe(false)
    expect(props.closeButton).toBe(true)
    expect(props.duration).toBe(TOAST_MS)
    expect(props.toastOptions?.unstyled).toBe(true)
  })
})

describe('Toaster — corners', () => {
  // It was a pill among parts of 11 and 9 px. A toast is laid out like a menu: 6 px inside its
  // edge stand its buttons, so they take the corner of a menu's row.
  it("takes a menu's corner, and its buttons the corner of a menu's row", () => {
    captured.length = 0
    render(<Toaster />)
    const { toast, actionButton, cancelButton, closeButton } =
      captured[0]!.toastOptions!.classNames!
    expect(toast).toMatch(/(?:^| )rounded-tile(?: |$)/)
    for (const button of [actionButton, cancelButton, closeButton])
      expect(button).toMatch(/(?:^| )rounded-sm(?: |$)/)
  })

  // As every button's: it paints nothing, and a system that forces its colors draws it.
  it('gives its buttons an edge', () => {
    captured.length = 0
    render(<Toaster />)
    const { actionButton, cancelButton, closeButton } =
      captured[0]!.toastOptions!.classNames!
    for (const button of [actionButton, cancelButton, closeButton])
      expect(button).toMatch(/(?:^| )border border-transparent(?: |$)/)
  })
})
