// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// N1: the "Reset" beside a changed setting is a link, so it is neutral text with an
// underline; orange stays for the primary action, the selected pill and focus.
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ChangedReset } from './settings-row'

describe('ChangedReset', () => {
  it('is a neutral underlined link-text, never orange', () => {
    render(<ChangedReset show onReset={() => undefined} label="Size" />)
    const reset = screen.getByRole('button')
    expect(reset).toHaveClass('text-text', 'underline')
    expect(reset.className).not.toMatch(/accent/)
  })

  // Whoever speaks to the page says what they see on the button (WCAG 2.5.3), and whoever
  // hears it knows which of the buttons it is.
  it('is named by the text it shows and by what it resets', () => {
    render(<ChangedReset show onReset={() => undefined} label="Size" />)
    const reset = screen.getByRole('button', { name: 'Changed · reset: Size' })
    expect(reset).toHaveTextContent(/^Changed · reset$/)
  })

  it('draws nothing while the setting is unchanged', () => {
    render(<ChangedReset show={false} onReset={() => undefined} />)
    expect(screen.queryByRole('button')).toBeNull()
  })
})
