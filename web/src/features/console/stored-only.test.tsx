// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A page open below its edition for what it stored: a control that creates or changes asks
// `useMayAuthor` and is not offered; one that removes keeps the person's own permission.
import { expect, it } from 'vitest'
import { useAuth } from '@/lib/auth/context'
import { renderIntel, screen } from '@/test/intel'
import { StoredOnlyContext, useMayAuthor, useStoredOnly } from './stored-only'

function Page() {
  const { can } = useAuth()
  const mayAuthor = useMayAuthor()
  return (
    <>
      <p>{useStoredOnly() ? 'stored only' : 'held'}</p>
      {mayAuthor('notify:route:write') ? <button>New route</button> : null}
      {mayAuthor('notify:route:admin') ? <button>Test route</button> : null}
      {can('notify:route:write') ? <button>Delete route</button> : null}
    </>
  )
}
const auth = { can: (p: string) => p === 'notify:route:write' }
const buttons = () =>
  screen.getAllByRole('button').map((button) => button.textContent)

it('offers what the permission allows on a page whose edition is held', () => {
  renderIntel(<Page />, { auth })
  expect(screen.getByText('held')).toBeInTheDocument()
  expect(buttons()).toEqual(['New route', 'Delete route'])
})

it('offers the removal alone on a page open only for what it stored', () => {
  renderIntel(
    <StoredOnlyContext value>
      <Page />
    </StoredOnlyContext>,
    { auth },
  )
  expect(screen.getByText('stored only')).toBeInTheDocument()
  expect(buttons()).toEqual(['Delete route'])
})
