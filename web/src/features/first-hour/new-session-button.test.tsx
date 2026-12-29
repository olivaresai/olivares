// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { describe, expect, it, vi } from 'vitest'
import {
  PageActionsProvider,
  useDeclareDecision,
} from '@/components/ui/page-actions'

const newSession = vi.hoisted(() => vi.fn())
vi.mock('@/components/layout/new-session', () => ({
  useNewSession: () => newSession,
}))

import { NewSessionButton } from './new-session-button'
import '@/features/sessions/i18n'

/** A request the person can approve, somewhere on the page. */
const Request = () => {
  useDeclareDecision(true)
  return null
}
const page = (children: ReactNode) =>
  render(<PageActionsProvider>{children}</PageActionsProvider>)
const button = () => screen.getByRole('button', { name: 'New session' })

describe('New session, drawn one way', () => {
  it("is the page's orange action, and starts a session the shell's way", async () => {
    page(<NewSessionButton />)
    expect(button()).toHaveClass('bg-accent')
    await userEvent.click(button())
    expect(newSession).toHaveBeenCalledOnce()
  })

  it('turns grey while a request the person can approve is on the page: its Approve is the orange one', () => {
    const { rerender } = page(
      <>
        <NewSessionButton />
        <Request />
      </>,
    )
    expect(button()).not.toHaveClass('bg-accent')
    // A tile with its line, also in the bar, whose other actions are flat.
    expect(button()).toHaveClass('bg-tile', 'border-line-strong')
    expect(button()).toHaveAttribute('data-verb')
    rerender(
      <PageActionsProvider>
        <NewSessionButton />
      </PageActionsProvider>,
    )
    expect(button()).toHaveClass('bg-accent')
  })

  it("runs the page's own way to start one where the page has it", async () => {
    newSession.mockClear()
    const onClick = vi.fn()
    page(<NewSessionButton onClick={onClick} data-testid="here" />)
    await userEvent.click(screen.getByTestId('here'))
    expect(onClick).toHaveBeenCalledOnce()
    expect(newSession).not.toHaveBeenCalled()
  })
})
