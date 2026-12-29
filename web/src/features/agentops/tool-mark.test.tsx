// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it } from 'vitest'
import {
  setEngineTools,
  type EngineTool,
} from '@/lib/api/sessions/engine-tools'
import { ToolMark } from './tool-mark'

// The engine's row for Gemini CLI (core/driverfacts): its vendor is the `gemini` kind,
// which the console has a vendor mark for.
const geminiCli: EngineTool = {
  key: 'gemini-cli',
  name: 'Gemini CLI',
  name_stem: 'gemini',
  vendor: 'gemini',
  monogram: 'GC',
  color: '#5087E8',
  session: true,
  bindings: [{ kind: 'gemini', egress: 'vendor-default-only' }],
  assigned_skill_kinds: ['skill'],
}

describe('ToolMark', () => {
  beforeEach(() => setEngineTools([geminiCli]))

  it("draws Gemini CLI's vendor mark, not its letters", () => {
    render(<ToolMark driver="gemini-cli" labelled />)
    const mark = screen.getByRole('img', { name: 'Gemini CLI' })
    expect(mark).toHaveAttribute('data-vendor', 'gemini')
    expect(mark).not.toHaveTextContent('GC')
    expect(mark.querySelector('img')!.getAttribute('src')).toContain('gemini')
  })

  // Beside words in a line the mark is bare; at the head of a row or a card it has its tile. A
  // tool that is not known holds the same place, so the names under one another still line up.
  it('is bare by default, and takes the tile of a row or of a card', () => {
    const { container } = render(
      <>
        <ToolMark driver="gemini-cli" />
        <ToolMark driver="gemini-cli" size="base" />
        <ToolMark driver="gemini-cli" size="lg" />
        <ToolMark driver={null} size="base" />
      </>,
    )
    const [line, row, card] = screen.getAllByTestId('tool-mark')
    expect(line).toHaveClass('size-6')
    expect(line).not.toHaveClass('bg-tile')
    expect(row).toHaveClass('size-7', 'bg-tile')
    expect(card).toHaveClass('size-9.5', 'bg-tile')
    expect(container.lastElementChild).toHaveClass('size-7')
    expect(container.lastElementChild).not.toHaveClass('bg-tile')
  })
})
