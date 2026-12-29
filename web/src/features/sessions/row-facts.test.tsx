// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { RunDTO } from '@/lib/api/sessions/types'
import { RowContext, RowLines, rowReadsRecord } from './row-facts'
import './i18n'

const read = vi.hoisted(() => ({ useRunActivity: vi.fn() }))
vi.mock('./context-ring', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./context-ring')>()),
  useRunActivity: read.useRunActivity,
}))

const RUN: RunDTO = {
  process_state: 'running',
  peers: [],
  reads_conversation: true,
  reads_agent_transcripts: false,
  run_ref: 'run-a',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'running',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: true,
  critical: false,
  provider_driver: 'claude',
  workspace_path: '/srv/storefront-web',
  acts_for: { kind: 'user', user_id: 'u-me' },
}

beforeEach(() => read.useRunActivity.mockReset())

describe('the figures a row takes from its session’s record', () => {
  it('adds up the lines of every file, a new one by what it now holds', () => {
    read.useRunActivity.mockReturnValue({
      data: {
        files: [
          { path: 'a.ts', added: 12, removed: 3, edits: 1 },
          { path: 'b.ts', added: 10, removed: 4, edits: 2, created: true },
        ],
      },
    })
    render(<RowLines run={RUN} />)
    expect(screen.getByTestId('rail-cell-lines')).toHaveTextContent(
      '18 added, 3 removed+18−3',
    )
  })

  it('says how full the context is, and warns when it is nearly full', () => {
    read.useRunActivity.mockReturnValue({
      data: { files: [], context_window: 200_000, context_percent: 61.6 },
    })
    const { rerender } = render(<RowContext run={RUN} />)
    expect(screen.getByTestId('rail-cell-context')).toHaveTextContent(
      '62% of window',
    )
    expect(screen.getByTestId('rail-cell-context')).not.toHaveClass('text-warn')
    read.useRunActivity.mockReturnValue({
      data: { files: [], context_window: 200_000, context_percent: 91 },
    })
    rerender(<RowContext run={RUN} />)
    expect(screen.getByTestId('rail-cell-context')).toHaveClass('text-warn')
  })

  it('draws nothing for a figure the tool did not report', () => {
    read.useRunActivity.mockReturnValue({
      data: { files: [], context_window: null, context_percent: null },
    })
    const { container } = render(
      <>
        <RowLines run={RUN} />
        <RowContext run={RUN} />
      </>,
    )
    expect(container).toBeEmptyDOMElement()
  })

  it('is asked only for the viewer’s own session, while it lives and its tool is read', () => {
    expect(rowReadsRecord(RUN, 'u-me')).toBe(true)
    expect(rowReadsRecord(RUN, 'u-other')).toBe(false)
    expect(rowReadsRecord(RUN, undefined)).toBe(false)
    expect(rowReadsRecord({ ...RUN, state: 'stopped' }, 'u-me')).toBe(false)
    expect(rowReadsRecord({ ...RUN, reads_conversation: false }, 'u-me')).toBe(
      false,
    )
    expect(rowReadsRecord(undefined, 'u-me')).toBe(false)
  })
})
