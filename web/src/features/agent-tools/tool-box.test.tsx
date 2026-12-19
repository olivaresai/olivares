// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'
import { ToolBox } from './tool-box'
import './i18n'

describe('ToolBox update disabled reason', () => {
  it('explains why update is disabled and clears the reason once enabled', () => {
    const reason = 'This server is read-only. Installation is disabled.'
    const { rerender } = renderIntel(
      <ToolBox
        driver="claude"
        name="Claude Code"
        version="1.0.0"
        updateTo="1.1.0"
        onUpdateTo={vi.fn()}
        updateDisabled
        updateDisabledReason={reason}
        onDetails={vi.fn()}
      >
        <li />
      </ToolBox>,
    )

    const disabledButton = screen.getByRole('button', {
      name: 'Update to 1.1.0',
    })
    expect(disabledButton).toBeDisabled()
    expect(disabledButton).toHaveAccessibleDescription(reason)
    expect(screen.getByText(reason)).toBeVisible()

    rerender(
      <ToolBox
        driver="claude"
        name="Claude Code"
        version="1.0.0"
        updateTo="1.1.0"
        onUpdateTo={vi.fn()}
        updateDisabled={false}
        onDetails={vi.fn()}
      >
        <li />
      </ToolBox>,
    )

    const enabledButton = screen.getByRole('button', {
      name: 'Update to 1.1.0',
    })
    expect(enabledButton).toBeEnabled()
    expect(enabledButton).not.toHaveAttribute('aria-describedby')
    expect(screen.queryByText(reason)).toBeNull()
  })

  it('falls back to a localized default reason when updateDisabled is set without a custom reason', () => {
    renderIntel(
      <ToolBox
        driver="claude"
        name="Claude Code"
        version="1.0.0"
        updateTo="1.1.0"
        onUpdateTo={vi.fn()}
        updateDisabled
        onDetails={vi.fn()}
      >
        <li />
      </ToolBox>,
    )

    const button = screen.getByRole('button', { name: 'Update to 1.1.0' })
    expect(button).toBeDisabled()
    expect(button).toHaveAccessibleDescription(
      'Updates are currently unavailable.',
    )
  })
})
