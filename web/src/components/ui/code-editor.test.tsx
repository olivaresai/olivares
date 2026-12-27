// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { EditorView } from '@codemirror/view'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { CodeEditor } from './code-editor'

describe('CodeEditor', () => {
  it('renders the document with an accessible textbox name', () => {
    render(
      <CodeEditor
        value={'{\n  "a": 1\n}'}
        language="json"
        ariaLabel="Managed settings"
      />,
    )
    const box = screen.getByRole('textbox', { name: 'Managed settings' })
    expect(box).toBeInTheDocument()
    // CM splits the doc across line elements; the host text still contains it.
    expect(box.textContent).toContain('"a": 1')
  })

  it('highlights a Markdown file: its heading and its code are marked, not plain text', () => {
    // The Files source view of CLAUDE.md was plain monospace.
    const { container } = render(
      <CodeEditor
        value={'# Rules\n\nRun `task build` first.'}
        language="markdown"
        readOnly
        ariaLabel="CLAUDE.md"
      />,
    )
    const marked = [...container.querySelectorAll('.cm-line span')].map(
      (s) => s.textContent,
    )
    expect(marked).toContain('# Rules')
    expect(marked).toContain('`task build`')
  })

  it('is contenteditable when writable and locked when read-only', () => {
    const { rerender } = render(
      <CodeEditor value="permit;" language="cedar" ariaLabel="Policy" />,
    )
    expect(screen.getByRole('textbox', { name: 'Policy' })).toHaveAttribute(
      'contenteditable',
      'true',
    )
    rerender(
      <CodeEditor
        value="permit;"
        language="cedar"
        ariaLabel="Policy"
        readOnly
      />,
    )
    expect(screen.getByRole('textbox', { name: 'Policy' })).toHaveAttribute(
      'contenteditable',
      'false',
    )
  })

  it('emits onChange when the user types', async () => {
    const onChange = vi.fn()
    render(
      <CodeEditor
        value=""
        language="json"
        ariaLabel="Doc"
        onChange={onChange}
      />,
    )
    const box = screen.getByRole('textbox', { name: 'Doc' })
    box.focus()
    await userEvent.type(box, 'x')
    expect(onChange).toHaveBeenCalled()
    expect(onChange.mock.calls.at(-1)?.[0]).toContain('x')
  })

  it('wires aria-describedby when provided', () => {
    render(
      <CodeEditor
        value=""
        language="rego"
        ariaLabel="Rego"
        describedById="rego-help"
      />,
    )
    expect(screen.getByRole('textbox', { name: 'Rego' })).toHaveAttribute(
      'aria-describedby',
      'rego-help',
    )
  })

  it('names the document it holds now, not the one it opened with', () => {
    const { rerender } = render(
      <CodeEditor value="permit;" language="cedar" ariaLabel="Cedar policy" />,
    )
    rerender(
      <CodeEditor
        value="allow := true"
        language="rego"
        ariaLabel="Rego policy"
        describedById="rego-help"
      />,
    )
    const box = screen.getByRole('textbox', { name: 'Rego policy' })
    expect(box).toHaveTextContent('allow := true')
    expect(box).toHaveAttribute('aria-describedby', 'rego-help')
  })
})

it('selects a requested line and clamps it to the loaded document', () => {
  const { container, rerender } = render(
    <CodeEditor
      value={'first\nsecond\nthird'}
      language="text"
      ariaLabel="File"
      line={2}
    />,
  )
  const view = EditorView.findFromDOM(
    container.querySelector<HTMLElement>('.cm-editor')!,
  )!
  expect(view.state.selection.main.from).toBe(6)
  expect(view.state.selection.main.to).toBe(12)
  rerender(
    <CodeEditor value="short" language="text" ariaLabel="File" line={99} />,
  )
  expect(view.state.selection.main.from).toBe(0)
  expect(view.state.selection.main.to).toBe(5)
})
