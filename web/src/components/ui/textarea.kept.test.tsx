// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
import { cleanup, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState, type ReactElement } from 'react'
import { useForm } from 'react-hook-form'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useKeptForm } from '@/lib/kept-text'
import { clearSessionDrafts } from '@/lib/session-drafts'
import { renderWithProviders, testUserPrincipal } from '@/test/intel'
import { Textarea } from './textarea'

const who = { tenant: 't1', user: 'ana' }

/** The field, signed in as who says when it is drawn. */
const render = (ui: ReactElement) =>
  renderWithProviders(ui, {
    auth: {
      activeTenant: who.tenant,
      principal: testUserPrincipal(who.user, 1),
    },
  })

/** One field of a form: Send is a write the server took, Leave is the form going away. */
function Reason({
  name = 'stop:1',
  was = '',
}: {
  name?: string
  was?: string
}) {
  const kept = useKeptForm(name)
  const [value, setValue] = useState(was)
  return (
    <>
      <Textarea
        kept={kept.field('reason')}
        aria-label="Reason"
        value={value}
        onChange={(e) => setValue(e.target.value)}
      />
      <button onClick={() => kept.forget()}>Send</button>
    </>
  )
}
const field = () => screen.getByRole('textbox', { name: 'Reason' })
const offer = () => screen.queryByTestId('kept-text')
const press = (name: string) =>
  userEvent.click(screen.getByRole('button', { name }))

/** What a reload, a renewed sign-in or a closed dialog does to the form. */
function again(ui = <Reason />) {
  cleanup()
  render(ui)
}

beforeEach(() => {
  clearSessionDrafts()
  Object.assign(who, { tenant: 't1', user: 'ana' })
})
afterEach(cleanup)

describe('text a person typed and did not send', () => {
  it('is offered back, and never put in by itself', async () => {
    render(<Reason />)
    expect(offer()).toBeNull()
    await userEvent.type(field(), 'It spent too much')
    again()
    expect(field()).toHaveValue('')
    await press('Bring it back')
    expect(field()).toHaveValue('It spent too much')
    expect(field()).toHaveFocus()
    expect(offer()).toBeNull()
    // Restored is still unsent: it survives a second time, once and not twice.
    again()
    await press('Bring it back')
    expect(field()).toHaveValue('It spent too much')
  })

  it('is gone once the server took it, or once discarded', async () => {
    render(<Reason />)
    await userEvent.type(field(), 'Sent')
    await press('Send')
    again()
    expect(offer()).toBeNull()
    await userEvent.type(field(), 'Not wanted')
    again()
    await press('Discard')
    expect(offer()).toBeNull()
    again()
    expect(offer()).toBeNull()
  })

  it('stays when the person types before they choose: neither text replaces the other', async () => {
    render(<Reason />)
    await userEvent.type(field(), 'First')
    again()
    await userEvent.type(field(), 'Second')
    again()
    await press('Bring it back')
    expect(field()).toHaveValue('First\n\nSecond')
  })

  it('replaces what the form opened with, which nobody typed', async () => {
    render(<Reason was="As saved" />)
    await userEvent.type(field(), ' and changed')
    again(<Reason was="As saved" />)
    expect(field()).toHaveValue('As saved')
    await press('Bring it back')
    expect(field()).toHaveValue('As saved and changed')
  })

  it('is not offered where the field already shows it', async () => {
    render(<Reason />)
    await userEvent.type(field(), 'Same')
    again(<Reason was="Same" />)
    expect(offer()).toBeNull()
    await userEvent.type(field(), ' text')
    again()
    await press('Bring it back')
    expect(field()).toHaveValue('Same text')
  })

  it('belongs to one thing, one person and one organization', async () => {
    render(<Reason />)
    await userEvent.type(field(), 'About stop one')
    again(<Reason name="stop:10" />)
    expect(offer()).toBeNull()
    who.tenant = 't2'
    again()
    expect(offer()).toBeNull()
    who.tenant = 't1'
    who.user = 'bo'
    again()
    expect(offer()).toBeNull()
  })

  it('forgetting one form leaves the text of another whose name starts the same', async () => {
    render(<Reason name="stop:10" />)
    await userEvent.type(field(), 'Ten')
    again(<Reason name="stop:1" />)
    await press('Send')
    again(<Reason name="stop:10" />)
    expect(offer()).not.toBeNull()
  })

  it('reaches a form library that holds the value itself', async () => {
    const submitted = vi.fn()
    function Registered() {
      const kept = useKeptForm('registered')
      const form = useForm({ defaultValues: { note: '' } })
      return (
        <form onSubmit={form.handleSubmit((v) => submitted(v))}>
          <Textarea
            kept={kept.field('note')}
            aria-label="Reason"
            {...form.register('note')}
          />
          <button type="submit">Save</button>
        </form>
      )
    }
    render(<Registered />)
    await userEvent.type(field(), 'A long note')
    again(<Registered />)
    await press('Bring it back')
    await press('Save')
    expect(submitted).toHaveBeenCalledWith({ note: 'A long note' })
  })
})
