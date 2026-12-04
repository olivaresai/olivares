// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  act,
  renderIntel,
  screen,
  userEvent,
  waitFor,
  within,
} from '@/test/intel'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { UseLiveStreamOptions } from '@/features/shared/sse'
import type { LogEntry } from './types'

const api = vi.hoisted(() => ({
  buffer: vi.fn(),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, logsApi: api }
})

const liveStream = vi.hoisted(() =>
  vi.fn((_options: UseLiveStreamOptions<LogEntry>) => ({
    status: 'open' as const,
  })),
)
vi.mock('@/features/shared/sse', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/shared/sse')>()
  return { ...actual, useLiveStream: liveStream }
})

import { LogsView } from './logs-view'

const debugEntry: LogEntry = {
  timestamp: '2026-07-24T10:00:00Z',
  level: 'DEBUG',
  module: 'database',
  message: 'debug database probe',
}
const infoEntry: LogEntry = {
  timestamp: '2026-07-24T10:01:00Z',
  level: 'INFO',
  module: 'Core',
  message: 'info core ready',
}
const warnEntry: LogEntry = {
  timestamp: '2026-07-24T10:02:00Z',
  level: 'WARN',
  module: 'worker',
  message: 'warn worker retry',
}
const errorEntry: LogEntry = {
  timestamp: '2026-07-24T10:03:00Z',
  level: 'ERROR',
  module: 'CoreAPI',
  message: 'error core failed',
}
const allEntries = [debugEntry, infoEntry, warnEntry, errorEntry]

function bufferResponse(items: LogEntry[] = allEntries, captureLevel = 'info') {
  return {
    items,
    total: items.length,
    capture_level: captureLevel,
  }
}

/** One option of the level switch. */
function level(name: string) {
  const group = screen.getByRole('radiogroup', { name: 'Level' })
  return within(group).getByRole('radio', { name })
}

beforeEach(() => {
  vi.clearAllMocks()
  liveStream.mockReturnValue({ status: 'open' })
  api.buffer.mockResolvedValue(bufferResponse())
})

describe('LogsView', () => {
  it('offers a retry when the server log buffer cannot be read', async () => {
    api.buffer.mockRejectedValueOnce(new Error('Buffer unavailable'))
    renderIntel(<LogsView />)
    const retry = await screen.findByRole('button', { name: /retry/i })
    const latest = liveStream.mock.calls.at(-1)?.[0]
    if (!latest) throw new Error('live stream was not mounted')
    act(() => latest.onSnapshot(infoEntry, 'log'))
    expect(await screen.findByText(infoEntry.message)).toBeInTheDocument()
    api.buffer.mockResolvedValue(bufferResponse())
    await userEvent.click(retry)
    // The retried read seeds the buffer's rows on the next frame, and the live row is drawn
    // again among them (a row's key holds its place). So wait for a row only the buffer has,
    // then read the live entry from that list: a `findBy` here could return the row from
    // before the seed, which a loaded runner removes before the assertion reads it.
    await waitFor(() =>
      expect(screen.getByText(warnEntry.message)).toBeInTheDocument(),
    )
    expect(screen.getByText(infoEntry.message)).toBeInTheDocument()
  })

  it('switches the level with one Segmented choice, All first and checked', async () => {
    renderIntel(<LogsView />)
    const group = await screen.findByRole('radiogroup', { name: 'Level' })
    expect(
      within(group)
        .getAllByRole('radio')
        .map((r) => r.textContent),
    ).toEqual(['All', 'DEBUG', 'INFO', 'WARN', 'ERROR'])
    expect(within(group).getByRole('radio', { name: 'All' })).toHaveAttribute(
      'aria-checked',
      'true',
    )
    expect(screen.queryByRole('button', { name: /Filter .* logs/i })).toBeNull()

    await userEvent.click(within(group).getByRole('radio', { name: 'WARN' }))
    expect(within(group).getByRole('radio', { name: 'WARN' })).toHaveAttribute(
      'aria-checked',
      'true',
    )
    await waitFor(() =>
      expect(api.buffer).toHaveBeenLastCalledWith({
        levels: 'warn',
        limit: 1000,
      }),
    )

    await userEvent.click(within(group).getByRole('radio', { name: 'All' }))
    await waitFor(() =>
      expect(api.buffer).toHaveBeenLastCalledWith({ limit: 1000 }),
    )
  })

  it('sends the chosen level and raw module to both buffer and stream', async () => {
    renderIntel(<LogsView />)
    await waitFor(() =>
      expect(api.buffer).toHaveBeenCalledWith({ limit: 1000 }),
    )
    expect(liveStream.mock.calls.at(-1)?.[0].query).toEqual({})

    await userEvent.click(level('ERROR'))
    await userEvent.type(screen.getByLabelText(/Filter by module/i), 'Core')

    await waitFor(() =>
      expect(api.buffer).toHaveBeenLastCalledWith({
        levels: 'error',
        module: 'Core',
        limit: 1000,
      }),
    )
    expect(liveStream.mock.calls.at(-1)?.[0].query).toEqual({
      levels: 'error',
      module: 'Core',
    })
  })

  it('shows the DEBUG capture note only when DEBUG is chosen and not captured', async () => {
    const first = renderIntel(<LogsView />)
    await userEvent.click(level('DEBUG'))
    expect(
      await screen.findByText(
        /Debug entries are not recorded at the current log level/i,
      ),
    ).toBeInTheDocument()

    await userEvent.click(level('All'))
    await waitFor(() =>
      expect(
        screen.queryByText(
          /Debug entries are not recorded at the current log level/i,
        ),
      ).not.toBeInTheDocument(),
    )

    first.unmount()
    vi.clearAllMocks()
    liveStream.mockReturnValue({ status: 'open' })
    api.buffer.mockResolvedValue(bufferResponse(allEntries, 'debug'))
    renderIntel(<LogsView />)
    await userEvent.click(level('DEBUG'))
    await waitFor(() =>
      expect(api.buffer).toHaveBeenLastCalledWith({
        levels: 'debug',
        limit: 1000,
      }),
    )
    expect(
      screen.queryByText(
        /Debug entries are not recorded at the current log level/i,
      ),
    ).not.toBeInTheDocument()
  })

  it('re-seeds from the buffer when the chosen level changes', async () => {
    api.buffer.mockImplementation(({ levels }: { levels?: string }) =>
      Promise.resolve(
        levels === 'debug'
          ? bufferResponse([debugEntry])
          : levels === 'info'
            ? bufferResponse([infoEntry])
            : bufferResponse([]),
      ),
    )
    renderIntel(<LogsView />)

    await userEvent.click(level('DEBUG'))
    expect(await screen.findByText(debugEntry.message)).toBeInTheDocument()

    await userEvent.click(level('INFO'))

    await waitFor(() =>
      expect(api.buffer).toHaveBeenLastCalledWith({
        levels: 'info',
        limit: 1000,
      }),
    )
    expect(await screen.findByText(infoEntry.message)).toBeInTheDocument()
    await waitFor(() =>
      expect(screen.queryByText(debugEntry.message)).not.toBeInTheDocument(),
    )

    // Return to the already-cached DEBUG level. The filter-content effect must
    // clear and re-seed even though TanStack has no new network result to emit.
    await userEvent.click(level('DEBUG'))
    expect(await screen.findByText(debugEntry.message)).toBeInTheDocument()
    await waitFor(() =>
      expect(screen.queryByText(infoEntry.message)).not.toBeInTheDocument(),
    )
  })

  it('keeps level, case-insensitive module substring, and message filters client-side', async () => {
    // Deliberately return unfiltered rows: the view must keep its consistency
    // filter even when a buffer or live frame does not match the active query.
    api.buffer.mockResolvedValue(bufferResponse())
    renderIntel(<LogsView />)
    expect(await screen.findByText(infoEntry.message)).toBeInTheDocument()

    await userEvent.click(level('ERROR'))
    await userEvent.type(screen.getByLabelText(/Filter by module/i), 'corea')

    expect(await screen.findByText(errorEntry.message)).toBeInTheDocument()
    expect(screen.queryByText(infoEntry.message)).not.toBeInTheDocument()
    expect(screen.queryByText(debugEntry.message)).not.toBeInTheDocument()

    const latest = liveStream.mock.calls.at(-1)?.[0]
    if (!latest) throw new Error('live stream was not mounted')
    act(() => latest.onSnapshot(infoEntry, 'log'))
    await waitFor(() =>
      expect(screen.queryByText(infoEntry.message)).not.toBeInTheDocument(),
    )

    await userEvent.type(
      screen.getByLabelText(/Search in log messages/i),
      'missing',
    )
    expect(
      await screen.findByText(/No log entries to display/i),
    ).toBeInTheDocument()
  })

  //the structured attributes ARE the diagnosis. The engine redacts every
  // attribute at the log broker before publishing it, and this row painted only
  // timestamp/level/module/message, so the `err` an engine module logs crossed
  // the wire and was rendered nowhere. A viewer that shows the failure without
  // showing what failed is the same defect as a silent failure.
  it('renders the structured attributes an engine module logged', async () => {
    const entryWithAttrs: LogEntry = {
      timestamp: '2026-08-09T10:04:00Z',
      level: 'ERROR',
      module: 'governance',
      message: 'governance: roster snapshot failed',
      attrs: {
        err: 'parse "postgres://[REDACTED:url-userinfo]@db.internal.corp:5432/alma": FATAL 28P01',
        attempt: 3,
      },
    }
    api.buffer.mockResolvedValue(bufferResponse([entryWithAttrs]))
    renderIntel(<LogsView />)

    // WHAT failed, WHERE, and WHY — the three things an operator acts on.
    expect(
      await screen.findByText(/db\.internal\.corp:5432/),
    ).toBeInTheDocument()
    expect(screen.getByText(/28P01/)).toBeInTheDocument()
    // And the marker, so a scrubbed line is distinguishable from a clean one.
    expect(screen.getByText(/\[REDACTED:url-userinfo\]/)).toBeInTheDocument()
    // Non-string attribute values are shown too, not dropped. Asserting the KEY
    // alone would stay green if the value were omitted, which is the same
    // false-green this whole surface exists to avoid — so assert the pair.
    const attrs = screen.getByLabelText(/Structured log attributes/i)
    expect(attrs).toHaveTextContent('attempt=3')
  })

  // V9: the stream is a table of time, level, component and message, as the
  // concept's Logs capture (42-audit-logs) draws it; the level in words, with its dot.
  it('draws the stream as a table: time, level, component, message', async () => {
    api.buffer.mockResolvedValue(bufferResponse([infoEntry, errorEntry]))
    renderIntel(<LogsView />)

    const table = await screen.findByRole('table', { name: 'Log stream' })
    expect(
      within(table)
        .getAllByRole('columnheader')
        .map((h) => h.textContent),
    ).toEqual(['Time', 'Level', 'Component', 'Message'])
    const rows = within(table).getAllByRole('row').slice(1)
    expect(rows).toHaveLength(2)
    const cells = within(rows[1]!).getAllByRole('cell')
    expect(cells.map((c) => c.textContent)).toEqual([
      expect.stringMatching(/^\d{2}:\d{2}:\d{2}\.\d{3}$/),
      'Error',
      'CoreAPI',
      'error core failed',
    ])
    expect(within(rows[0]!).getAllByRole('cell')[1]).toHaveTextContent('Info')
  })

  // axe-core's scrollable-region-focusable (serious) failed on /logs in the Business
  // cast: the stream scrolls inside its own box, and a box that takes no focus cannot be
  // scrolled from the keyboard (WCAG 2.1.1). jsdom lays nothing out, so axe sees no
  // scroll here; the focus stop it asks for is what this pins.
  it('the stream takes keyboard focus, so it scrolls from the keyboard', async () => {
    api.buffer.mockResolvedValue(bufferResponse([infoEntry]))
    renderIntel(<LogsView />)

    const stream = await screen.findByRole('log')
    // In the tab order (0, not -1), and it takes focus.
    expect(stream).toHaveAttribute('tabindex', '0')
    act(() => stream.focus())
    expect(stream).toHaveFocus()
  })
})
