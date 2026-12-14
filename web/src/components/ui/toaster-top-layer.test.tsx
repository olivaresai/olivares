// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The rest of the dialog's contract: a dialog is the platform's modal, in the top layer, and the top layer paints
// over the page, so a toast that stays in the body would sit under the dialog's backdrop. The toaster's
// host is ONE element for the life of the app, so a toast is never remounted or lost; it moves into the
// innermost open dialog's layer while there is one, and back to the body when the last one closes. Inside
// the dialog it is above the backdrop, not inert, and read by a screen reader.
import { act, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { describe, expect, it } from 'vitest'
import { Dialog, DialogContent, DialogTitle } from './dialog'
import { Toaster, toast } from './toaster'

const host = () =>
  document.querySelector<HTMLElement>('[data-slot="toast-host"]')
const dialogs = () =>
  Array.from(document.querySelectorAll<HTMLDialogElement>('dialog'))

function Page({
  open = false,
  inner = false,
  children,
}: {
  open?: boolean
  inner?: boolean
  children?: ReactNode
}) {
  return (
    <>
      <Toaster />
      <Dialog open={open}>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>Outer</DialogTitle>
          <Dialog open={inner}>
            <DialogContent aria-describedby={undefined}>
              <DialogTitle>Inner</DialogTitle>
            </DialogContent>
          </Dialog>
          {children}
        </DialogContent>
      </Dialog>
    </>
  )
}

describe('Toaster — top layer', () => {
  it('has one host, in the body, while no dialog is open', () => {
    render(<Page />)
    expect(document.querySelectorAll('[data-slot="toast-host"]')).toHaveLength(
      1,
    )
    expect(host()?.parentElement).toBe(document.body)
  })

  it('moves into the open dialog, which the top layer paints above its backdrop', () => {
    render(<Page open />)
    const [dialog] = dialogs()
    expect(host()?.closest('dialog')).toBe(dialog)
  })

  it('returns to the body when the dialog closes', () => {
    const { rerender } = render(<Page open />)
    rerender(<Page open={false} />)
    expect(host()?.parentElement).toBe(document.body)
  })

  it('shows a toast raised while the dialog is open inside it', async () => {
    render(<Page open />)
    act(() => {
      toast('Saved')
    })
    const text = await screen.findByText('Saved')
    expect(text.closest('dialog')).toBe(dialogs()[0])
  })

  it('keeps the same host element, so a toast raised before the dialog opened is not lost', async () => {
    const { rerender } = render(<Page />)
    act(() => {
      toast('Before')
    })
    const before = await screen.findByText('Before')
    const element = host()
    rerender(<Page open />)
    expect(host()).toBe(element)
    expect(before.isConnected).toBe(true)
    expect(before.closest('dialog')).toBe(dialogs()[0])
  })

  it('keeps the toast that is raised as the dialog closes', async () => {
    const { rerender } = render(<Page open />)
    act(() => {
      toast('After')
    })
    await screen.findByText('After')
    rerender(<Page open={false} />)
    const text = screen.getByText('After')
    expect(text.isConnected).toBe(true)
    expect(text.closest('dialog')).toBeNull()
    expect(document.body.contains(text)).toBe(true)
  })

  // A dialog shown as the platform's modal focuses its first focusable descendant before the
  // console puts focus back where the dialog chose. A toast's close button ahead of the dialog's
  // own fields was that descendant: the toaster then gave focus back as it left, and the Rename
  // field opened from a row's ⋯ while «Back in the list.» showed ended without it (the demo run's
  // row-menu journey). jsdom has no showModal(), so the order the platform walks is what is held.
  it('puts the toasts after the dialog’s own content, so the platform focuses the dialog’s', () => {
    render(
      <Page open>
        <input aria-label="Name" />
      </Page>,
    )
    const field = screen.getByRole('textbox', { name: 'Name' })
    const toasts = host()!
    expect(toasts.closest('dialog')).toBe(dialogs()[0])
    expect(
      field.compareDocumentPosition(toasts) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
  })

  it('follows the innermost dialog, and goes back to the one under it', () => {
    const { rerender } = render(<Page open />)
    rerender(<Page open inner />)
    const all = dialogs()
    expect(all).toHaveLength(2)
    expect(host()?.closest('dialog')).toBe(all[1])
    rerender(<Page open inner={false} />)
    expect(host()?.closest('dialog')).toBe(dialogs()[0])
  })
})
