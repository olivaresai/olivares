// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Tag (a short state or label word on a soft fill) and MonoMark (the mark of a tool or a
// provider, bare in a line of text and in a tile in a row or a card; else its letters).
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { MonoMark } from './mono-mark'
import { Tag } from './tag'
import { VENDOR_MARKS } from './vendor-marks'

describe('Tag', () => {
  it('shows its word on the soft fill of its tone', () => {
    const { container } = render(<Tag tone="ok">Ready</Tag>)
    const tag = container.firstElementChild!
    expect(tag).toHaveAttribute('data-slot', 'tag')
    expect(tag).toHaveAttribute('data-tone', 'ok')
    expect(tag).toHaveTextContent('Ready')
    expect(tag.className).toMatch(/\bbg-ok-soft\b/)
    expect(tag.className).toMatch(/\btext-ok\b/)
    // A2: a status tag carries its word in bold, with no outline.
    expect(tag).toHaveClass('h-[22px]', 'font-bold')
    expect(tag).not.toHaveClass('border')
  })

  it('is neutral by default, and mono for identifiers', () => {
    const { container } = render(<Tag mono>v2.1.4</Tag>)
    const tag = container.firstElementChild!
    expect(tag).toHaveAttribute('data-tone', 'neutral')
    expect(tag.className).toMatch(/\bfont-mono\b/)
    expect(tag).toHaveClass('font-normal')
  })

  it('draws a neutral fact on the text tint at 12/500, with no outline', () => {
    const { container } = render(<Tag>portal</Tag>)
    const tag = container.firstElementChild!
    expect(tag).toHaveClass(
      'h-[22px]',
      'bg-muted',
      'text-overline',
      'font-medium',
      'text-text-2',
    )
    expect(tag).not.toHaveClass('border', 'bg-surface')
  })
})

describe('MonoMark', () => {
  it('takes the initials of the name', () => {
    const { container } = render(<MonoMark name="Claude Code" />)
    expect(container.firstElementChild).toHaveTextContent('CC')
    const { container: one } = render(<MonoMark name="telescopes" />)
    expect(one.firstElementChild).toHaveTextContent('T')
  })

  it('is decoration beside the name by default, and an image named by it alone', () => {
    const { container } = render(<MonoMark name="Codex" />)
    expect(container.firstElementChild).toHaveAttribute('aria-hidden', 'true')
    render(<MonoMark name="Grok Build" labelled />)
    expect(screen.getByRole('img', { name: 'Grok Build' })).toHaveTextContent(
      'GB',
    )
  })

  it("draws the vendor's own mark, and letters for a vendor without one", () => {
    render(
      <MonoMark
        name="Claude Code"
        letters="CC"
        vendor="anthropic"
        color="#CA7152"
        labelled
      />,
    )
    const claude = screen.getByRole('img', { name: 'Claude Code' })
    expect(claude).toHaveAttribute('data-vendor', 'claude')
    expect(claude).not.toHaveTextContent('CC')
    expect(claude.querySelector('svg path')).toHaveAttribute(
      'd',
      expect.stringMatching(/^M4\.709 15\.955/),
    )
    // Codex and Grok Build are drawn too (lobe-icons); only a vendor no set draws keeps letters.
    render(
      <MonoMark
        name="Codex"
        letters="CX"
        vendor="openai"
        color="#129C6E"
        labelled
      />,
    )
    const codex = screen.getByRole('img', { name: 'Codex' })
    expect(codex).toHaveAttribute('data-vendor', 'openai')
    expect(codex).not.toHaveTextContent('CX')
    render(<MonoMark name="Grok Build" letters="GB" vendor="xai" labelled />)
    expect(screen.getByRole('img', { name: 'Grok Build' })).toHaveAttribute(
      'data-vendor',
      'grok',
    )
    render(
      <MonoMark name="Telescope" letters="TS" vendor="telescope" labelled />,
    )
    const letters = screen.getByRole('img', { name: 'Telescope' })
    expect(letters).not.toHaveAttribute('data-vendor')
    expect(letters).toHaveTextContent('TS')
    expect(letters.querySelector('svg')).toBeNull()
  })

  // One ink of ours made Gemini and Antigravity two marks in the same blue, and Mistral's bands
  // one orange. DeepSeek and vLLM have no color in the engine's tool table to be drawn in.
  it.each(['gemini', 'antigravity', 'mistral', 'deepseek', 'vllm'])(
    'draws %s in its own colors, as its owner does',
    (vendor) => {
      render(
        <MonoMark name={vendor} vendor={vendor} color="#5087E8" labelled />,
      )
      const mark = screen.getByRole('img', { name: vendor })
      expect(mark).toHaveAttribute('data-vendor', vendor)
      const drawing = mark.querySelector('img')!
      expect(VENDOR_MARKS[vendor]?.art).toBeTruthy()
      expect(drawing).toHaveAttribute('src', VENDOR_MARKS[vendor]?.art)
      // The mark has the name; the picture inside says nothing of its own.
      expect(drawing).toHaveAttribute('alt', '')
      expect(mark.querySelector('svg')).toBeNull()
      expect(mark).toHaveTextContent('')
    },
  )

  it("draws OpenCode's frame with the block inside its window, never a hollow square", () => {
    render(<MonoMark name="OpenCode" vendor="opencode" labelled />)
    const mark = screen.getByRole('img', { name: 'OpenCode' })
    expect(mark).toHaveAttribute('data-vendor', 'opencode')
    const paths = mark.querySelectorAll('svg path')
    expect(paths).toHaveLength(2)
    expect(paths[0]).toHaveAttribute('d', 'M16 6H8v12h8V6zm4 16H4V2h16v20z')
    // The lower two thirds of the window, in the softer tone of the same ink.
    expect(paths[1]).toHaveAttribute('d', 'M16 10v8H8v-8h8z')
    expect(paths[1]).toHaveAttribute('opacity', '0.45')
    // A mark with one path draws one.
    render(<MonoMark name="Codex" vendor="openai" labelled />)
    expect(
      screen.getByRole('img', { name: 'Codex' }).querySelectorAll('svg path'),
    ).toHaveLength(1)
  })

  // Both were shapes of our own under the icon set's credit.
  it("draws LM Studio's own bars, and llama.cpp, which the set does not draw, by its letters", () => {
    render(
      <>
        <MonoMark name="LM Studio" vendor="lmstudio" labelled />
        <MonoMark name="llama.cpp" vendor="llamacpp" labelled />
      </>,
    )
    const [bars, rest] = screen
      .getByRole('img', { name: 'LM Studio' })
      .querySelectorAll('svg path')
    expect(bars!.getAttribute('d')).toMatch(/^M2\.84 2a1\.273.{12,20}h10\.287/)
    expect(rest!.getAttribute('d')).toMatch(/^M2\.84 2a1\.273.{12,20}h14\.107/)
    const llama = screen.getByRole('img', { name: 'llama.cpp' })
    expect(llama).not.toHaveAttribute('data-vendor')
    expect(llama).toHaveTextContent('LC')
  })

  it('is bare in a line of text, and stands in a tile in a row and at the head of a card', () => {
    const { container } = render(
      <>
        <MonoMark name="Codex" vendor="openai" size="sm" />
        <MonoMark name="Codex" vendor="openai" />
        <MonoMark name="Codex" vendor="openai" size="lg" />
      </>,
    )
    const [line, row, card] = container.querySelectorAll(
      '[data-slot="mono-mark"]',
    )
    expect(line).toHaveClass('size-6')
    expect(line!.className).not.toMatch(/\b(?:bg|border)-/)
    for (const tile of [row, card])
      expect(tile).toHaveClass('border', 'border-line', 'bg-tile', 'text-text')
    expect(row).toHaveClass('size-7', 'rounded-[8px]')
    expect(row!.querySelector('svg')).toHaveClass('size-[17px]')
    expect(card).toHaveClass('size-9.5', 'rounded-tile')
    expect(card!.querySelector('svg')).toHaveClass('size-[23px]')
  })

  it('gives letters a square in every size, on their color when the catalog has one', () => {
    const { container } = render(
      <>
        <MonoMark name="Telescope" size="sm" />
        <MonoMark name="Telescope" />
        <MonoMark name="Telescope" color="#329797" />
      </>,
    )
    const [small, row, colored] = container.querySelectorAll(
      '[data-slot="mono-mark"]',
    )
    for (const square of [small, row])
      expect(square).toHaveClass('border-line', 'bg-tile', 'text-text')
    expect(colored).toHaveClass('border-transparent', 'text-white')
    expect(colored).toHaveStyle({ backgroundColor: '#329797' })
  })

  it('carries the account hue as a dot that never stands alone', () => {
    const { container } = render(
      <MonoMark name="claude-b" letters="C" hue={2} />,
    )
    const dot = container.querySelector('[data-slot="mono-mark-hue"]')!
    expect(dot).toHaveAttribute('data-hue', '2')
    expect(dot).toHaveAttribute('aria-hidden', 'true')
  })
})
