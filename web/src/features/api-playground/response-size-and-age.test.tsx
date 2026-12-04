// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The playground says a response size and a request's age the way the rest of the console
// does: through `lib/format`, not a copy of its own.
import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { formatBytes, formatRelativeTime } from '@/lib/format'
import { RequestHistory } from './request-history'
import { ResponsePanel } from './response-panel'
import './i18n'

describe('the playground uses the shared formatters', () => {
  it('writes the response size with lib/format', () => {
    render(
      <ResponsePanel
        response={{
          status: 200,
          statusText: 'OK',
          headers: {},
          body: '{}',
          durationMs: 12,
          size: 2048,
        }}
        isLoading={false}
        isStreaming={false}
      />,
    )
    expect(screen.getByText(formatBytes(2048))).toBeInTheDocument()
  })

  it('writes a request age as a localized time with the instant', () => {
    const timestamp = Date.now() - 5 * 60_000
    const iso = new Date(timestamp).toISOString()
    render(
      <RequestHistory
        entries={[
          {
            timestamp,
            method: 'GET',
            path: '/healthz',
            status: 200,
            durationMs: 3,
          },
        ]}
        onClear={vi.fn()}
      />,
    )
    const age = screen.getByText(formatRelativeTime(iso))
    expect(age.tagName).toBe('TIME')
    expect(age).toHaveAttribute('datetime', iso)
  })

  it('renders a persisted row whose timestamp is missing or out of range', () => {
    // History is hydrated from browser storage without validation (usePlayground →
    // preferenceStorage), so a row may carry no timestamp or one outside Date's range.
    // The History tab must still render, with its Clear button, and say the age is unknown.
    const onClear = vi.fn()
    const rows = [
      { method: 'GET', path: '/a', status: 200, durationMs: 1 },
      {
        timestamp: 1e20,
        method: 'GET',
        path: '/b',
        status: 200,
        durationMs: 1,
      },
      {
        timestamp: Number.NaN,
        method: 'GET',
        path: '/c',
        status: 200,
        durationMs: 1,
      },
    ] as unknown as Parameters<typeof RequestHistory>[0]['entries']
    render(<RequestHistory entries={rows} onClear={onClear} />)
    expect(screen.getByText('/a')).toBeInTheDocument()
    expect(screen.getByText('/b')).toBeInTheDocument()
    expect(screen.getByText('/c')).toBeInTheDocument()
    expect(screen.getAllByText('—')).toHaveLength(3)
    expect(screen.getByRole('button')).toBeInTheDocument()
  })
})
