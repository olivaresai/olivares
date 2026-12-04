// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// FOCUS MOVES TO A CONTROL A PERSON JUST OPENED, NOT TO A PAGE THAT HAS LOADED (WCAG 2.4.3).
//
// `autoFocus` is for a dialog. An inline editor, a search bar and a rename field open on a person's
// own action and replace the control they used, so focus would fall to the page if nothing took it.
// `focusOnMount` takes it when the element mounts, once: a later render does not take it back.
import { fireEvent, render, screen } from '@testing-library/react'
import { useState } from 'react'
import { describe, expect, it } from 'vitest'
import { focusOnMount } from './focus-on-mount'

function Editor() {
  const [, setTick] = useState(0)
  return (
    <>
      <input aria-label="editor" ref={focusOnMount} />
      <input aria-label="other" />
      <button type="button" onClick={() => setTick((n) => n + 1)}>
        render
      </button>
    </>
  )
}

describe('focusOnMount', () => {
  it('focuses the element when it mounts', () => {
    render(<Editor />)
    expect(screen.getByLabelText('editor')).toHaveFocus()
  })

  it('does not take focus back on a later render', () => {
    render(<Editor />)
    screen.getByLabelText('other').focus()
    fireEvent.click(screen.getByRole('button', { name: 'render' }))
    expect(screen.getByLabelText('other')).toHaveFocus()
    expect(screen.getByLabelText('editor')).not.toHaveFocus()
  })
})
