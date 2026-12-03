// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// File and folder references in a reply become chips: inline code spans and
// Markdown file links open inside the Files viewer (or external editor fallback),
// show a styled Radix Tooltip with full path + cached byte size, and copy relative
// or full paths from their context menu.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import { MarkdownText } from './markdown-text'
import { pathRef } from './markdown'
import { OpenFileContext, type OpenFileTarget } from './open-file'
import { PathRoot } from './path-chip'

describe('pathRef', () => {
  it('reads a file, line, line range, #L anchor, and folder; leaves words, traversal, or URLs alone', () => {
    expect(pathRef('tools/dispatch.py:3446')).toEqual({
      path: 'tools/dispatch.py',
      line: 3446,
    })
    expect(pathRef('tools/dispatch.py:530-594')).toEqual({
      path: 'tools/dispatch.py',
      line: 530,
      endLine: 594,
    })
    expect(pathRef('cmd/sessionmcp_prwatch.go#L530-L594')).toEqual({
      path: 'cmd/sessionmcp_prwatch.go',
      line: 530,
      endLine: 594,
    })
    expect(pathRef('cmd/sessionmcp_prwatch.go#L530-594')).toEqual({
      path: 'cmd/sessionmcp_prwatch.go',
      line: 530,
      endLine: 594,
    })
    expect(pathRef('README.md')).toEqual({ path: 'README.md' })
    expect(pathRef('0.6-server-site/')).toEqual({ path: '0.6-server-site/' })
    for (const word of [
      'make',
      'v1.2.3',
      'npm run build',
      'https://x.dev/a.md',
      'a = b',
      '~/notes.md',
      '../etc/passwd',
      'a/../b.go:10',
    ])
      expect(pathRef(word)).toBeNull()
  })
})

describe('a path in a reply', () => {
  const reply = 'See `tools/dispatch.py:3446` and `docs/` before `make`.'

  it('is a chip without native title= that shows full path and cached byte size in a styled Tooltip', async () => {
    const user = userEvent.setup()
    const qc = new QueryClient()
    qc.setQueryData(agentOpsKeys.file(null, 'ws-1', 'tools/dispatch.py'), {
      path: 'tools/dispatch.py',
      size: 14_500,
      content: 'print("ok")',
      encoding: 'utf-8',
    })
    render(
      <QueryClientProvider client={qc}>
        <PathRoot root="/home/dev/work/app" workspaceRef="ws-1">
          <MarkdownText text={reply} />
        </PathRoot>
      </QueryClientProvider>,
    )
    const file = screen.getByRole('link', { name: /dispatch\.py · L3446/ })
    expect(file).toHaveAttribute(
      'href',
      'vscode://file/home/dev/work/app/tools/dispatch.py:3446',
    )
    expect(file).not.toHaveAttribute('title')
    await user.hover(file)
    const tooltip = await screen.findByRole('tooltip')
    expect(tooltip).toHaveTextContent('/home/dev/work/app/tools/dispatch.py')
    expect(tooltip).toHaveTextContent('L3446')
    expect(tooltip).toHaveTextContent(/14\s*KiB/i)
    expect(screen.getByRole('link', { name: /docs\// })).toBeInTheDocument()
    // A word is still code.
    expect(screen.getByText('make').tagName).toBe('CODE')
  })

  it('uses distinct semantic language icons in reply chips and keeps folder icons', () => {
    render(
      <PathRoot root="/home/dev/work/app">
        <MarkdownText
          text={
            '`main.go:12` `app.py` `README.md` `package.json` `run.sh` `app.ts` `fix.patch` `App.tsx` `docs/`'
          }
        />
      </PathRoot>,
    )
    for (const [name, kind] of [
      ['main.go · L12', 'go'],
      ['app.py', 'python'],
      ['README.md', 'markdown'],
      ['package.json', 'json'],
      ['run.sh', 'shell'],
      ['app.ts', 'typescript'],
      ['fix.patch', 'diff'],
      ['App.tsx', 'react'],
    ]) {
      const chip = screen.getByRole('link', { name })
      const icon = chip.querySelector(`svg[data-file-kind="${kind}"]`)
      expect(icon, `${name} should render ${kind}`).not.toBeNull()
      expect(icon).toHaveAttribute('aria-hidden', 'true')
    }
    const folderChip = screen.getByRole('link', { name: 'docs/' })
    expect(folderChip.querySelector('svg.lucide-folder')).toHaveAttribute(
      'aria-hidden',
      'true',
    )
  })

  it('renders Markdown file links with line ranges as interactive chips and rejects unsafe or out-of-workspace links', async () => {
    const user = userEvent.setup()
    const opened: OpenFileTarget[] = []
    render(
      <OpenFileContext.Provider value={(req) => opened.push(req)}>
        <PathRoot root="/home/dev/work/app" workspaceRef="ws-1">
          <MarkdownText
            text={
              'Check [sessionmcp_prwatch.go:530-594](/home/dev/work/app/cmd/sessionmcp_prwatch.go) and [guide.md](file:///home/dev/work/app/docs/guide.md#L10-L24), ignore [secret](/etc/passwd) and [xss](javascript:alert(1)).'
            }
          />
        </PathRoot>
      </OpenFileContext.Provider>,
    )
    const goChip = screen.getByRole('link', {
      name: /sessionmcp_prwatch\.go · L530-594/,
    })
    expect(goChip.querySelector('svg[data-file-kind="go"]')).not.toBeNull()
    await user.click(goChip)
    expect(opened).toEqual([
      { relativePath: 'cmd/sessionmcp_prwatch.go', line: 530, endLine: 594 },
    ])

    const mdChip = screen.getByRole('link', { name: /guide\.md · L10-24/ })
    await user.click(mdChip)
    expect(opened[1]).toEqual({
      relativePath: 'docs/guide.md',
      line: 10,
      endLine: 24,
    })

    // Out-of-workspace & javascript: links stay plain text, never rendered as links.
    expect(screen.queryByRole('link', { name: /secret/ })).toBeNull()
    expect(screen.queryByRole('link', { name: /xss/ })).toBeNull()
    expect(screen.getByText(/\[secret\]\(\/etc\/passwd\)/)).toBeInTheDocument()
  })

  it('opens the in-app Files viewer on primary click and offers viewer, external editor, and copy in its menu', async () => {
    const user = userEvent.setup()
    const onOpenFile = vi.fn()
    const writeText = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue(undefined)
    render(
      <OpenFileContext.Provider value={onOpenFile}>
        <PathRoot root="/home/dev/work/app">
          <MarkdownText text="Inspect `tools/dispatch.py:530-594`." />
        </PathRoot>
      </OpenFileContext.Provider>,
    )
    const chip = screen.getByRole('link', { name: /dispatch\.py · L530-594/ })
    await user.click(chip)
    expect(onOpenFile).toHaveBeenCalledWith({
      relativePath: 'tools/dispatch.py',
      line: 530,
      endLine: 594,
    })

    fireEvent.contextMenu(chip)
    expect(
      await screen.findByRole('menuitem', { name: 'Open in Files viewer' }),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('menuitem', { name: /Open in VS Code/ }),
    ).toBeInTheDocument()
    await user.click(
      screen.getByRole('menuitem', { name: 'Copy relative path' }),
    )
    await waitFor(() =>
      expect(writeText).toHaveBeenLastCalledWith('tools/dispatch.py'),
    )
    fireEvent.contextMenu(chip)
    await user.click(
      await screen.findByRole('menuitem', { name: 'Copy full path' }),
    )
    await waitFor(() =>
      expect(writeText).toHaveBeenLastCalledWith(
        '/home/dev/work/app/tools/dispatch.py',
      ),
    )
  })

  it('stays code where no session folder is known', () => {
    render(<MarkdownText text={reply} />)
    expect(screen.queryByRole('link')).not.toBeInTheDocument()
    expect(screen.getByText('tools/dispatch.py:3446').tagName).toBe('CODE')
  })
})
