// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// CLI PARITY: every guided action shows the same thing as a terminal command, in a `code`
// element, and Copy writes exactly that text (never the prompt sign).
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { CodeLine } from './code-line'

describe('CodeLine', () => {
  it('shows the command in a code element, with the prompt sign outside it', () => {
    const { container } = render(
      <CodeLine command="olivares tools install opencode" />,
    )
    const code = container.querySelector('code')!
    expect(code.textContent).toBe('olivares tools install opencode')
    const prompt = container.querySelector('[data-slot="code-line-prompt"]')!
    expect(prompt).toHaveAttribute('aria-hidden', 'true')
    expect(code.contains(prompt)).toBe(false)
  })

  it('names the block for what it is', () => {
    render(<CodeLine command="olivares setup" />)
    expect(screen.getByText('Same thing in a terminal')).toBeVisible()
  })

  it('takes no heading when it sits under one of its own', () => {
    render(<CodeLine command="olivares setup" label={null} />)
    expect(screen.queryByText('Same thing in a terminal')).toBeNull()
    expect(screen.getByText('olivares setup')).toBeInTheDocument()
  })

  it('copies exactly the command and says so', async () => {
    const user = userEvent.setup()
    const write = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue(undefined)
    render(<CodeLine command="olivares session start" />)
    await user.click(screen.getByRole('button', { name: 'Copy command' }))
    expect(write).toHaveBeenCalledWith('olivares session start')
    await waitFor(() =>
      expect(screen.getByRole('status')).toHaveTextContent('Copied'),
    )
  })

  it('says when the copy failed, so the operator copies by hand', async () => {
    const user = userEvent.setup()
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(
      new Error('denied'),
    )
    render(<CodeLine command="olivares session start" />)
    await user.click(screen.getByRole('button', { name: 'Copy command' }))
    await waitFor(() =>
      expect(screen.getByRole('status')).toHaveTextContent(
        'Could not copy. Select the command and copy it.',
      ),
    )
  })

  // A sentence is a paragraph: the inline chip sits inside a <p>, so its root must be phrasing
  // content. A div there is invalid HTML and React reports it.
  it('keeps the inline form valid inside a paragraph', () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const { container } = render(
      <p>
        Run <CodeLine inline command="olivares version" /> to see it.
      </p>,
    )
    expect(container.querySelector('[data-inline="true"]')!.tagName).toBe(
      'SPAN',
    )
    expect(error).not.toHaveBeenCalled()
    error.mockRestore()
  })

  it('has an inline form for a sentence, with the same copy button', () => {
    const { container } = render(
      <CodeLine inline command="olivares session start" />,
    )
    expect(container.firstElementChild).toHaveAttribute('data-inline', 'true')
    expect(container.querySelector('code')!.textContent).toBe(
      'olivares session start',
    )
    expect(
      screen.getByRole('button', { name: 'Copy command' }),
    ).toBeInTheDocument()
    expect(screen.queryByText('Same thing in a terminal')).toBeNull()
  })

  it('keeps a long command on one line that scrolls, never wrapped inside a token', () => {
    const long =
      'olivares login --server https://192.168.8.17:8443 --pin-sha256 EfJGCm29hPXPzWvNkfbTyd7Iao9G3sGKgFcbQDZzkv4'
    const { unmount } = render(<CodeLine command={long} />)
    // jsdom has no layout, so the class is the check.
    const block = screen.getByText(long)
    expect(block).toHaveClass('whitespace-pre', 'overflow-x-auto')
    expect(block.className).not.toMatch(/overflow-wrap|break-all/)
    unmount()
    render(<CodeLine inline command={long} />)
    const chip = screen.getByText(long)
    expect(chip).toHaveClass('whitespace-pre', 'overflow-x-auto')
    expect(chip.className).not.toMatch(/overflow-wrap|break-all/)
    // A region that scrolls takes the keyboard too (axe scrollable-region-focusable).
    expect(chip).toHaveAttribute('tabindex', '0')
    expect(chip).toHaveAccessibleName('Same thing in a terminal')
    expect(block).toHaveAccessibleName('Same thing in a terminal')
  })

  it('sits in a well: the block is recessed with an inner edge, the inline chip a text tint, no outline', () => {
    const { container, unmount } = render(<CodeLine command="olivares up" />)
    const well = container.querySelector('[data-slot="code-line"] > div')!
    expect(well).toContainElement(screen.getByText('olivares up'))
    expect(well).toHaveClass(
      'rounded-ctl',
      'bg-[var(--well)]',
      'shadow-[var(--shadow-well)]',
    )
    expect(well.className).not.toMatch(/\bborder\b|bg-frame/)
    unmount()
    const { container: inline } = render(
      <CodeLine inline command="olivares up" />,
    )
    const chip = inline.querySelector('[data-slot="code-line"]')!
    expect(chip).toHaveClass('rounded-[5px]', 'bg-muted')
    expect(chip.className).not.toMatch(/\bborder\b|bg-surface/)
    // Inline code is 13 px, the size of the code it sits beside.
    expect(screen.getByText('olivares up')).toHaveClass('text-mono')
    expect(screen.getByText('olivares up')).not.toHaveClass('text-mono-s')
  })

  it('refuses an empty command: a missing command is a parity gap, not a blank line', () => {
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => undefined)
    expect(() => render(<CodeLine command=" " />)).toThrow(/command/)
    quiet.mockRestore()
  })
})
