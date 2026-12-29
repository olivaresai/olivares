// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { SessionToolMark } from './session-tool-mark'

const CORNER = '[data-slot="session-tool-mark-status"]'

describe('SessionToolMark', () => {
  it('stands whole: bare in a line of text, in the tile of a row and of a card', () => {
    const { container } = render(
      <>
        <SessionToolMark driver="claude" />
        <SessionToolMark driver="claude" size="base" />
        <SessionToolMark driver="claude" size="lg" />
      </>,
    )
    const [line, row, card] = screen.getAllByTestId('tool-mark')
    expect(line).toHaveClass('size-5')
    expect(line).not.toHaveClass('bg-tile')
    expect(row).toHaveClass('size-7', 'bg-tile')
    expect(card).toHaveClass('size-9.5', 'bg-tile')
    expect(container.querySelector(CORNER)).toBeNull()
  })

  it('leaves no hole where the tool is not known', () => {
    const { container } = render(<SessionToolMark driver={null} size="lg" />)
    expect(container).toBeEmptyDOMElement()
  })

  // For a rail with no room for a word: the shape on the corner, named by its word.
  it('wears the state on its corner where a caller asks for it', () => {
    const { container, rerender } = render(
      <SessionToolMark driver="claude" status="needs-you" labelled />,
    )
    const image = screen.getByRole('img', { name: 'Needs you' })
    expect(container.querySelector(CORNER)).toContainElement(image)
    // With no tool to stand on, the state keeps the mark's place.
    rerender(<SessionToolMark driver={null} status="needs-you" labelled />)
    expect(screen.getByRole('img', { name: 'Needs you' })).toBeVisible()
    expect(container.querySelector(CORNER)).toBeNull()
  })
})
