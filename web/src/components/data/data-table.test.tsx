// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ADM-CORE-07 (virtualization) + ADM-CORE-02 (APG grid). jsdom has no layout
// engine, so the scale tests assert the DETERMINISTIC invariants: the public API is
// unchanged for small tables; a 100k-row page advertises the TRUE aria-rowcount +
// per-row aria-rowindex WITHOUT materialising 100k DOM rows; and it renders fast.
// The keyboard tests exercise the APG grid roving-tabindex navigation (focus does
// not need layout). The real-browser virtual WINDOW is asserted in the Playwright
// e2e (e2e/foundation.spec.ts), the honest split for a layout-driven feature.
import type { TableColumn } from '@/components/data/data-table'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { Card, CardContent } from '@/components/ui/card'
import { EmptyState } from '@/components/ui/empty-state'
import { ApiError, NetworkError } from '@/lib/api/errors'
import { DENSITY_ROW, usePreferencesStore } from '@/stores/preferences'
import { DataTable } from './data-table'

interface Row {
  id: string
  name: string
  kind: string
}

const columns: TableColumn<Row, string>[] = [
  { accessorKey: 'name', header: 'Name' },
  { accessorKey: 'kind', header: 'Kind' },
]

const make = (n: number): Row[] =>
  Array.from({ length: n }, (_, i) => ({
    id: String(i),
    name: `row-${i}`,
    kind: i % 2 ? 'agent' : 'resource',
  }))

// The bench's own tables are not product surfaces; `empty` is required, so they
// declare one once and share it. A test that omitted it would not compile — which
// is the point of the prop being required at all.
const BENCH_EMPTY = (
  <EmptyState
    title="Nothing on this bench"
    description="Rows appear here once the read returns some."
  />
)

const bodyRows = () =>
  within(screen.getByRole('grid').querySelector('tbody')!)
    .queryAllByRole('row')
    .filter((r) => r.getAttribute('aria-rowindex'))

function SelectionHarness({
  searchable = false,
  onRowClick,
}: {
  searchable?: boolean
  onRowClick?: (row: Row) => void
}) {
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set())
  return (
    <>
      <DataTable
        columns={columns}
        data={make(3)}
        getRowId={(row) => row.id}
        selectable
        selectedIds={selectedIds}
        onSelectedIdsChange={setSelectedIds}
        onRowClick={onRowClick}
        searchable={searchable}
        empty={BENCH_EMPTY}
      />
      <output data-testid="selected-ids">
        {[...selectedIds].sort().join(',')}
      </output>
    </>
  )
}

describe('DataTable — small (non-virtualized) path is unchanged', () => {
  it('renders every row in flow below the threshold', () => {
    render(
      <DataTable
        columns={columns}
        data={make(5)}
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
      />,
    )
    expect(screen.getByText('row-0')).toBeInTheDocument()
    expect(screen.getByText('row-4')).toBeInTheDocument()
    expect(bodyRows().length).toBe(5)
    expect(screen.getByRole('grid')).toHaveAttribute('aria-rowcount', '6')
  })

  it('gives the first body row aria-rowindex 2 (header occupies grid row 1)', () => {
    render(
      <DataTable
        columns={columns}
        data={make(5)}
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
      />,
    )
    expect(bodyRows()[0]).toHaveAttribute('aria-rowindex', '2')
    expect(bodyRows()[4]).toHaveAttribute('aria-rowindex', '6')
  })

  it('exposes sortable headers with aria-sort', () => {
    render(
      <DataTable
        columns={columns}
        data={make(3)}
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
      />,
    )
    const headers = screen.getAllByRole('columnheader')
    expect(headers.length).toBe(2)
    expect(headers[0]).toHaveAttribute('aria-sort', 'none')
  })

  it('draws the table: one line around it, a 12/500 header in the third ink with no strip, the sorted column in the primary ink', async () => {
    const user = userEvent.setup()
    const { container } = render(
      <DataTable
        columns={columns}
        data={make(3)}
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
        onRowClick={() => {}}
      />,
    )
    // The frame is a surface with the panel's one line and no border of its own.
    const frame = container.querySelector('[data-slot="data-table"] > div')!
    expect(frame).toHaveClass(
      'rounded-card',
      'bg-surface',
      'shadow-[var(--shadow-card)]',
    )
    expect(frame).not.toHaveClass('border')
    // The header is opaque, because it stays put over the rows that scroll under it.
    const header = screen.getAllByRole('columnheader')[0]!
    expect(header).toHaveClass(
      'bg-surface',
      'text-overline',
      'font-medium',
      'text-text-3',
      'aria-[sort=ascending]:text-text',
      'aria-[sort=descending]:text-text',
    )
    expect(header).not.toHaveClass('bg-muted')
    // Sorting moves the column into the primary ink; the arrow takes it, not the orange.
    await user.click(within(header).getByRole('button', { name: 'Name' }))
    expect(header).toHaveAttribute('aria-sort', 'ascending')
    expect(header.querySelector('svg')).not.toHaveClass('text-accent-text')
    // A row reacts to the pointer with the hover layer and settles on the pressed one.
    expect(bodyRows()[0]).toHaveClass(
      'hover:bg-hover',
      'active:bg-[var(--pressed)]',
    )
    expect(bodyRows()[0]).not.toHaveClass('hover:bg-surface')
  })

  it('pads its header and cells 16 px at the sides, as the drawing does', () => {
    render(
      <DataTable
        columns={columns}
        data={make(1)}
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
      />,
    )
    for (const cell of [
      screen.getAllByRole('columnheader')[0]!,
      screen.getAllByRole('gridcell')[0]!,
    ]) {
      expect(cell).toHaveClass('px-4')
      expect(cell).not.toHaveClass('px-3')
    }
  })

  it('lies flat inside a card: the card lifts, the table under it does not', () => {
    const { container } = render(
      <Card>
        <CardContent>
          <DataTable
            columns={columns}
            data={make(1)}
            getRowId={(r) => r.id}
            empty={BENCH_EMPTY}
          />
        </CardContent>
      </Card>,
    )
    const frame = container.querySelector('[data-slot="data-table"] > div')!
    // jsdom matches no ancestor variant, so this pins the relation: the frame drops its
    // shadow under whatever names itself a card, and the card does.
    expect(frame).toHaveClass('[[data-slot=card]_&]:shadow-none')
    expect(frame.closest('[data-slot="card"]')).toBe(container.firstChild)
  })
})

describe('DataTable — ADM-CORE-02 APG grid', () => {
  it('is a labelled grid with a single tab stop and column count', () => {
    render(
      <DataTable
        columns={columns}
        data={make(3)}
        getRowId={(r) => r.id}
        label="Inventory"
        empty={BENCH_EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    expect(grid).toHaveAttribute('aria-label', 'Inventory')
    expect(grid).toHaveAttribute('aria-colcount', '2')
    expect(grid).toHaveAttribute('tabindex', '0')
    // Cells expose 1-based aria-colindex.
    const cells = within(bodyRows()[0]).getAllByRole('gridcell')
    expect(cells[0]).toHaveAttribute('aria-colindex', '1')
    expect(cells[1]).toHaveAttribute('aria-colindex', '2')
  })

  it('navigates cells with arrow keys (roving tabindex) and activates a row', async () => {
    const onRowClick = vi.fn()
    render(
      <DataTable
        columns={columns}
        data={make(4)}
        getRowId={(r) => r.id}
        onRowClick={onRowClick}
        empty={BENCH_EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    // First navigation key enters the grid at the top-left cell.
    fireEvent.keyDown(grid, { key: 'ArrowDown' })
    await waitFor(() =>
      expect(document.activeElement).toHaveAttribute('aria-colindex', '1'),
    )
    expect(document.activeElement).toHaveAttribute('role', 'gridcell')
    // Right moves a column; Down moves a row.
    fireEvent.keyDown(grid, { key: 'ArrowRight' })
    await waitFor(() =>
      expect(document.activeElement).toHaveAttribute('aria-colindex', '2'),
    )
    fireEvent.keyDown(grid, { key: 'ArrowDown' })
    await waitFor(() =>
      expect(
        document.activeElement?.closest('tr')?.getAttribute('aria-rowindex'),
      ).toBe('3'),
    )
    // Enter on the active cell activates the row.
    fireEvent.keyDown(grid, { key: 'Enter' })
    expect(onRowClick).toHaveBeenCalledTimes(1)
    expect(onRowClick).toHaveBeenCalledWith(
      expect.objectContaining({ id: '1' }),
      expect.any(HTMLElement),
    )
  })

  it('Ctrl+Home / Ctrl+End jump to the grid corners', async () => {
    render(
      <DataTable
        columns={columns}
        data={make(6)}
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    fireEvent.keyDown(grid, { key: 'ArrowDown' }) // enter at {0,0}
    fireEvent.keyDown(grid, { key: 'End', ctrlKey: true })
    await waitFor(() => {
      expect(document.activeElement).toHaveAttribute('aria-colindex', '2')
      expect(
        document.activeElement?.closest('tr')?.getAttribute('aria-rowindex'),
      ).toBe('7') // last of 6 body rows (header = 1)
    })
    fireEvent.keyDown(grid, { key: 'Home', ctrlKey: true })
    await waitFor(() => {
      expect(document.activeElement).toHaveAttribute('aria-colindex', '1')
      expect(
        document.activeElement?.closest('tr')?.getAttribute('aria-rowindex'),
      ).toBe('2')
    })
  })

  it('moves rows with j and k like the arrows, and Enter still activates', async () => {
    const onRowClick = vi.fn()
    render(
      <DataTable
        columns={columns}
        data={make(3)}
        getRowId={(r) => r.id}
        onRowClick={onRowClick}
        empty={BENCH_EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    // j enters the grid at the top-left cell, exactly like the first ArrowDown.
    fireEvent.keyDown(grid, { key: 'j' })
    await waitFor(() =>
      expect(document.activeElement).toHaveAttribute('aria-colindex', '1'),
    )
    expect(document.activeElement).toHaveAttribute('role', 'gridcell')
    // Then it moves down one row at a time, and k moves back up, clamping at the top.
    fireEvent.keyDown(grid, { key: 'j' })
    await waitFor(() =>
      expect(
        document.activeElement?.closest('tr')?.getAttribute('aria-rowindex'),
      ).toBe('3'),
    )
    fireEvent.keyDown(grid, { key: 'k' })
    await waitFor(() =>
      expect(
        document.activeElement?.closest('tr')?.getAttribute('aria-rowindex'),
      ).toBe('2'),
    )
    fireEvent.keyDown(grid, { key: 'k' })
    await waitFor(() =>
      expect(
        document.activeElement?.closest('tr')?.getAttribute('aria-rowindex'),
      ).toBe('2'),
    )
    // Enter on the keyboard-reached cell activates its row.
    fireEvent.keyDown(grid, { key: 'Enter' })
    expect(onRowClick).toHaveBeenCalledTimes(1)
    expect(onRowClick).toHaveBeenCalledWith(
      expect.objectContaining({ id: '0' }),
      expect.any(HTMLElement),
    )
  })

  it('moves with Shift+J and Shift+K exactly like the lowercase letters', async () => {
    render(
      <DataTable
        columns={columns}
        data={make(3)}
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    // Shift+J arrives as key 'J': the capital is the same move, not a dead key.
    fireEvent.keyDown(grid, { key: 'J', shiftKey: true })
    await waitFor(() =>
      expect(document.activeElement).toHaveAttribute('aria-colindex', '1'),
    )
    fireEvent.keyDown(grid, { key: 'J', shiftKey: true })
    await waitFor(() =>
      expect(
        document.activeElement?.closest('tr')?.getAttribute('aria-rowindex'),
      ).toBe('3'),
    )
    fireEvent.keyDown(grid, { key: 'K', shiftKey: true })
    await waitFor(() =>
      expect(
        document.activeElement?.closest('tr')?.getAttribute('aria-rowindex'),
      ).toBe('2'),
    )
  })

  it('leaves a Ctrl/Cmd-modified letter to its chord: no move and no swallowed key', async () => {
    render(
      <DataTable
        columns={columns}
        data={make(3)}
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    // As the FIRST key, a modified letter must not even "enter" the grid.
    const first = fireEvent.keyDown(grid, { key: 'J', ctrlKey: true })
    expect(first).toBe(true)
    expect(document.activeElement).not.toHaveAttribute('aria-colindex')
    // Enter the grid, then prove the chord neither moves nor is swallowed.
    fireEvent.keyDown(grid, { key: 'j' })
    await waitFor(() =>
      expect(document.activeElement).toHaveAttribute('aria-colindex', '1'),
    )
    const before = document.activeElement
    const dispatched = fireEvent.keyDown(grid, { key: 'j', ctrlKey: true })
    // Not prevented: the chord belongs to the browser, and the row did not move.
    expect(dispatched).toBe(true)
    expect(document.activeElement).toBe(before)
  })
})

describe('DataTable — controlled row selection', () => {
  it('selects rows and all currently visible rows without activating them', async () => {
    const onRowClick = vi.fn()
    const user = userEvent.setup()
    render(<SelectionHarness onRowClick={onRowClick} />)

    const grid = screen.getByRole('grid')
    expect(grid).toHaveAttribute('aria-colcount', '3')

    await user.click(screen.getByRole('checkbox', { name: 'Select row 1' }))
    expect(screen.getByTestId('selected-ids')).toHaveTextContent('1')
    expect(bodyRows()[1]).toHaveAttribute('aria-selected', 'true')
    // Selection is the neutral tone: orange is the primary action, no coloured side border.
    expect(bodyRows()[1]).toHaveClass('bg-active')
    expect(bodyRows()[1]).not.toHaveClass('border-l-accent')
    expect(onRowClick).not.toHaveBeenCalled()

    const selectAll = screen.getByRole('checkbox', {
      name: 'Select all visible rows',
    })
    expect(selectAll).toHaveAttribute('data-state', 'indeterminate')
    await user.click(selectAll)
    expect(screen.getByTestId('selected-ids')).toHaveTextContent('0,1,2')
  })

  it('limits select-all to filtered rows', async () => {
    const user = userEvent.setup()
    render(<SelectionHarness searchable />)

    await user.type(screen.getByRole('textbox', { name: /search/i }), 'row-1')
    await user.click(
      screen.getByRole('checkbox', { name: 'Select all visible rows' }),
    )

    expect(screen.getByTestId('selected-ids')).toHaveTextContent(/^1$/)
  })

  it('toggles the selection checkbox with Space in grid navigation', async () => {
    render(<SelectionHarness />)
    const grid = screen.getByRole('grid')

    fireEvent.keyDown(grid, { key: 'ArrowDown' })
    await waitFor(() =>
      expect(document.activeElement).toHaveAttribute('aria-colindex', '1'),
    )
    fireEvent.keyDown(grid, { key: ' ' })

    expect(screen.getByTestId('selected-ids')).toHaveTextContent('0')
    expect(bodyRows()[0]).toHaveAttribute('aria-selected', 'true')
  })
})

//. A table with zero rows has TWO causes and they are NOT the same screen.
// Before this, both painted the generic "No results": on a clean install — where
// every list is empty — that string WAS the customer's first screen on 69 surfaces.
// Making `empty` required fixes the first cause; if the caller's copy then painted
// on the SECOND cause too, "No agents enrolled yet" would appear over three records
// that exist — a poor string swapped for a false one. Both directions are asserted
// here, because a test that cannot tell the two apart is worth nothing.
describe('DataTable — zero rows has two causes', () => {
  const CALLER_EMPTY = (
    <EmptyState
      title="No agents enrolled yet"
      description="Install the CLI on a workstation to enrol its first agent."
    />
  )
  const GENERIC = 'No results'
  const search = () => screen.getByRole('textbox', { name: /search/i })

  it('paints the CALLER copy when nothing is loaded and no filter is typed', () => {
    render(
      <DataTable columns={columns} data={[]} empty={CALLER_EMPTY} searchable />,
    )
    expect(screen.getByText('No agents enrolled yet')).toBeInTheDocument()
    expect(screen.queryByText(GENERIC)).not.toBeInTheDocument()
  })

  it('paints the CALLER copy when nothing is loaded even with a filter typed', async () => {
    const user = userEvent.setup()
    render(
      <DataTable columns={columns} data={[]} empty={CALLER_EMPTY} searchable />,
    )
    await user.type(search(), 'anything')
    // The filter is not WHY it is empty — there was never anything to filter.
    expect(screen.getByText('No agents enrolled yet')).toBeInTheDocument()
    expect(screen.queryByText(GENERIC)).not.toBeInTheDocument()
  })

  it('paints the GENERIC copy when rows exist but the filter matches none', async () => {
    const user = userEvent.setup()
    render(
      <DataTable
        columns={columns}
        data={make(3)}
        getRowId={(r) => r.id}
        empty={CALLER_EMPTY}
        searchable
      />,
    )
    expect(bodyRows().length).toBe(3)

    await user.type(search(), 'zzz-matches-nothing')
    await waitFor(() => expect(bodyRows().length).toBe(0))

    expect(screen.getByText(GENERIC)).toBeInTheDocument()
    // THE lie this branch exists to prevent: three rows are loaded, so claiming
    // the estate has no agents would be false.
    expect(screen.queryByText('No agents enrolled yet')).not.toBeInTheDocument()
  })

  it('returns to the rows when the filter is cleared — neither state lingers', async () => {
    const user = userEvent.setup()
    render(
      <DataTable
        columns={columns}
        data={make(3)}
        getRowId={(r) => r.id}
        empty={CALLER_EMPTY}
        searchable
      />,
    )
    await user.type(search(), 'zzz-matches-nothing')
    await waitFor(() => expect(screen.getByText(GENERIC)).toBeInTheDocument())

    await user.clear(search())
    await waitFor(() => expect(bodyRows().length).toBe(3))
    expect(screen.queryByText(GENERIC)).not.toBeInTheDocument()
    expect(screen.queryByText('No agents enrolled yet')).not.toBeInTheDocument()
  })

  it('says a filter hid every row without the product’s mark, and Clear filters brings them back', async () => {
    const onSearchChange = vi.fn()
    const user = userEvent.setup()
    render(
      <DataTable
        columns={columns}
        data={make(3)}
        getRowId={(r) => r.id}
        empty={CALLER_EMPTY}
        searchable
        onSearchChange={onSearchChange}
      />,
    )
    await user.type(search(), 'zzz-matches-nothing')
    const title = await screen.findByText(GENERIC)
    const state = title.closest('[data-slot="state-block"]') as HTMLElement
    expect(state).toHaveAttribute('data-state', 'filtered')
    // The table's own size: compact, and no tile (nothing is empty, the filters hide rows).
    expect(state).toHaveClass('py-8')
    expect(state.querySelector('[data-slot="state-tile"]')).toBeNull()
    expect(state).toHaveTextContent('zzz-matches-nothing')
    expect(state).toHaveTextContent('3 items are hidden by the filters.')

    await user.click(
      within(state).getByRole('button', { name: 'Clear filters' }),
    )
    await waitFor(() => expect(bodyRows().length).toBe(3))
    expect(search()).toHaveValue('')
    expect(onSearchChange).toHaveBeenLastCalledWith('')
  })

  it('after Clear filters, the keyboard is back in the search field, not on the page', async () => {
    const user = userEvent.setup()
    render(
      <DataTable
        columns={columns}
        data={make(3)}
        getRowId={(r) => r.id}
        empty={CALLER_EMPTY}
        searchable
      />,
    )
    await user.type(search(), 'zzz-matches-nothing')
    await user.click(
      await screen.findByRole('button', { name: 'Clear filters' }),
    )
    await waitFor(() => expect(bodyRows().length).toBe(3))
    expect(search()).toHaveFocus()
  })
})

describe('DataTable — ADM-CORE-07 virtualization at scale', () => {
  it('handles a 100k-row page WITHOUT materialising 100k DOM rows, fast', () => {
    const data = make(100_000)
    const t0 = performance.now()
    render(
      <DataTable
        columns={columns}
        data={data}
        getRowId={(r) => r.id}
        virtualized
        maxBodyHeight={600}
        empty={BENCH_EMPTY}
      />,
    )
    const elapsed = performance.now() - t0

    const grid = screen.getByRole('grid')
    expect(grid).toHaveAttribute('aria-rowcount', '100001')

    // The DOM does NOT contain 100k rows (under jsdom's null layout the window
    // collapses to spacers; in a real browser it is the visible slice). THIS row
    // ceiling is the virtualization guard — a non-virtualized render of 100k
    // rows fails it structurally, on any machine.
    expect(grid.querySelectorAll('tr').length).toBeLessThan(100)
    // The wall-clock bound is a secondary catastrophe detector, not a perf
    // budget. 60s, not 2s: the suite now runs in the pre-push gate on a
    // shared container where THIS correct render was measured at 25.7s under
    // parallel-session load (12x degradation) — any tight bound is machine
    // noise there. A genuinely broken virtualization materialises 100k jsdom
    // rows and takes minutes, so the loose bound still catches it.
    expect(elapsed).toBeLessThan(60_000)
  })

  it('auto-virtualizes above the threshold and not below', () => {
    const { rerender } = render(
      <DataTable
        columns={columns}
        data={make(20)}
        getRowId={(r) => r.id}
        virtualizeThreshold={50}
        empty={BENCH_EMPTY}
      />,
    )
    expect(bodyRows().length).toBe(20)

    rerender(
      <DataTable
        columns={columns}
        data={make(5_000)}
        getRowId={(r) => r.id}
        virtualizeThreshold={50}
        empty={BENCH_EMPTY}
      />,
    )
    expect(
      screen.getByRole('grid').querySelectorAll('tbody tr').length,
    ).toBeLessThan(100)
    expect(screen.getByRole('grid')).toHaveAttribute('aria-rowcount', '5001')
  })
})

// ---------------------------------------------------------------------------
// Density (console-ui-layout-density, 2026-09-06). The Settings preference used to
// set `h-7`/`h-8` as a MINIMUM height on cells whose content was already taller, so
// it changed nothing visible. These pin that the preference now decides the header,
// body and skeleton row heights, the virtualizer's estimate for rows that are not
// in the DOM, and the sticky-header scroll padding — and that a change re-measures
// instead of remounting. Pixel truth is in the browser evidence.
describe('DataTable — density preference', () => {
  afterEach(() => {
    usePreferencesStore.setState({ density: 'comfortable' })
  })

  const wrapper = () =>
    document.querySelector('[data-slot="data-table"]') as HTMLElement
  const cellClasses = () =>
    screen.getAllByRole('gridcell').map((c) => c.className)
  const headerClasses = () =>
    screen.getAllByRole('columnheader').map((c) => c.className)

  it('applies the comfortable density to header and body by default', () => {
    render(
      <DataTable
        columns={columns}
        data={make(3)}
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
      />,
    )
    expect(wrapper()).toHaveAttribute('data-density', 'comfortable')
    const tokens = DENSITY_ROW.comfortable.className.split(' ')
    for (const c of cellClasses())
      expect(c.split(' ')).toEqual(expect.arrayContaining(tokens))
    // ⛔ THE HEADER IS ONE ROW TALL INCLUDING ITS RULE, so it is the density's HEADER
    //    token and not the row's: `border-collapse` draws the hairline inside the strip,
    //    and a header given `h-9` measured 36 where a row measures 36 + no rule, which is
    //    the pixel that put `/audit`'s first row at 137 against a budget of 136.
    const headTokens = DENSITY_ROW.comfortable.headClassName.split(' ')
    for (const c of headerClasses())
      expect(c.split(' ')).toEqual(expect.arrayContaining(headTokens))
    expect(headerClasses()[0].split(' ')).not.toContain('py-2')
    expect(headerClasses()[0].split(' ')).not.toContain('h-9')
  })

  it('switches every row to compact when the preference changes, without remounting', () => {
    render(
      <DataTable
        columns={columns}
        data={make(3)}
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
      />,
    )
    const firstCell = screen.getAllByRole('gridcell')[0]
    act(() => usePreferencesStore.setState({ density: 'compact' }))
    expect(wrapper()).toHaveAttribute('data-density', 'compact')
    const compact = DENSITY_ROW.compact.className.split(' ')
    const comfortable = DENSITY_ROW.comfortable.className.split(' ')
    for (const c of cellClasses()) {
      expect(c.split(' ')).toEqual(expect.arrayContaining(compact))
      for (const token of comfortable) expect(c.split(' ')).not.toContain(token)
    }
    for (const c of headerClasses()) {
      expect(c.split(' ')).toEqual(
        expect.arrayContaining(DENSITY_ROW.compact.headClassName.split(' ')),
      )
      for (const token of DENSITY_ROW.comfortable.headClassName.split(' '))
        expect(c.split(' ')).not.toContain(token)
    }
    // Same element, re-rendered — not a new table.
    expect(screen.getAllByRole('gridcell')[0]).toBe(firstCell)
  })

  it('sizes the loading skeleton rows with the same height', () => {
    const { rerender } = render(
      <DataTable
        columns={columns}
        data={[]}
        isLoading
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
      />,
    )
    const skeletonCells = () =>
      Array.from(screen.getByRole('grid').querySelectorAll('tbody td')).map(
        (td) => td.className.split(' '),
      )
    expect(skeletonCells().length).toBeGreaterThan(0)
    for (const c of skeletonCells())
      expect(c).toEqual(
        expect.arrayContaining(DENSITY_ROW.comfortable.className.split(' ')),
      )
    act(() => usePreferencesStore.setState({ density: 'compact' }))
    rerender(
      <DataTable
        columns={columns}
        data={[]}
        isLoading
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
      />,
    )
    for (const c of skeletonCells())
      expect(c).toEqual(
        expect.arrayContaining(DENSITY_ROW.compact.className.split(' ')),
      )
  })

  it('keeps the empty state and reports the density around it', () => {
    render(
      <DataTable
        columns={columns}
        data={[]}
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
      />,
    )
    expect(screen.getByText('Nothing on this bench')).toBeInTheDocument()
    act(() => usePreferencesStore.setState({ density: 'compact' }))
    expect(wrapper()).toHaveAttribute('data-density', 'compact')
    expect(screen.getByText('Nothing on this bench')).toBeInTheDocument()
  })

  it('estimates virtualized rows with the density height and re-estimates on change', () => {
    // jsdom reports every box as 0 × 0, which collapses the virtual window to
    // nothing (see the 100k test above). Simulate the two facts a browser supplies:
    // the scroll region is 640 px tall (the virtualizer reads clientWidth/Height)
    // and each row measures exactly its density height (getBoundingClientRect).
    const originalRect = Element.prototype.getBoundingClientRect
    const originalClientHeight = Object.getOwnPropertyDescriptor(
      Element.prototype,
      'clientHeight',
    )
    const originalClientWidth = Object.getOwnPropertyDescriptor(
      Element.prototype,
      'clientWidth',
    )
    const isScroller = (el: Element) =>
      el instanceof HTMLElement && el.classList.contains('overflow-auto')
    const rect = (height: number) =>
      ({
        x: 0,
        y: 0,
        top: 0,
        left: 0,
        right: 800,
        bottom: height,
        width: 800,
        height,
        toJSON: () => ({}),
      }) as DOMRect
    Element.prototype.getBoundingClientRect = function (this: Element) {
      if (isScroller(this)) return rect(640)
      if (this.tagName === 'TR') {
        const density = this.closest('[data-density]')?.getAttribute(
          'data-density',
        ) as keyof typeof DENSITY_ROW | null
        return rect(density ? DENSITY_ROW[density].px : 0)
      }
      return originalRect.call(this)
    }
    Object.defineProperty(Element.prototype, 'clientHeight', {
      configurable: true,
      get(this: Element) {
        return isScroller(this) ? 640 : 0
      },
    })
    Object.defineProperty(Element.prototype, 'clientWidth', {
      configurable: true,
      get(this: Element) {
        return isScroller(this) ? 800 : 0
      },
    })
    try {
      exerciseVirtualDensity()
    } finally {
      Element.prototype.getBoundingClientRect = originalRect
      if (originalClientHeight)
        Object.defineProperty(
          Element.prototype,
          'clientHeight',
          originalClientHeight,
        )
      if (originalClientWidth)
        Object.defineProperty(
          Element.prototype,
          'clientWidth',
          originalClientWidth,
        )
    }
  })

  function exerciseVirtualDensity() {
    const data = make(1_000)
    render(
      <DataTable
        columns={columns}
        data={data}
        getRowId={(r) => r.id}
        virtualized
        empty={BENCH_EMPTY}
      />,
    )
    const tailSpacerHeight = () => {
      const spacers = Array.from(
        screen.getByRole('grid').querySelectorAll('tbody tr[aria-hidden]'),
      )
      const last = spacers[spacers.length - 1] as HTMLElement
      return parseFloat(last.style.height)
    }
    const lastRenderedIndex = () => {
      const rows = bodyRows()
      return Number(rows[rows.length - 1].getAttribute('aria-rowindex')) - 2
    }
    // Only a window is in the DOM; rows below it are the estimate, and the
    // estimate is the density height.
    const renderedComfortable = bodyRows().length
    expect(renderedComfortable).toBeGreaterThan(0)
    expect(renderedComfortable).toBeLessThan(100)
    let tail = 1_000 - lastRenderedIndex() - 1
    expect(tail).toBeGreaterThan(0)
    expect(tailSpacerHeight()).toBe(tail * DENSITY_ROW.comfortable.px)

    act(() => usePreferencesStore.setState({ density: 'compact' }))
    // Denser rows: the same 640 px window holds MORE rows, and the tail is
    // re-estimated with the compact height at once (measure()), not row by row.
    expect(bodyRows().length).toBeGreaterThan(renderedComfortable)
    tail = 1_000 - lastRenderedIndex() - 1
    expect(tailSpacerHeight()).toBe(tail * DENSITY_ROW.compact.px)
    for (const c of cellClasses())
      expect(c.split(' ')).toEqual(
        expect.arrayContaining(DENSITY_ROW.compact.className.split(' ')),
      )
  }

  it('moves only the table scroll region when the virtualizer leaves the active cell outside it', async () => {
    // Simulated layout (jsdom has none): a 640 px scroll region whose sticky header is
    // 40 px tall, rows measuring their density height, and — the defect — the cell the
    // keyboard lands on reported 20 px BELOW the region's bottom edge, then 10 px UNDER
    // the sticky header. Only `scrollTop` of the region may change; the document must
    // not be scrolled (no scrollIntoView).
    const originalRect = Element.prototype.getBoundingClientRect
    const originalClientHeight = Object.getOwnPropertyDescriptor(
      Element.prototype,
      'clientHeight',
    )
    const originalClientWidth = Object.getOwnPropertyDescriptor(
      Element.prototype,
      'clientWidth',
    )
    const isScroller = (el: Element) =>
      el instanceof HTMLElement && el.classList.contains('overflow-auto')
    let cellTop = 660
    const box = (top: number, height: number, width = 800) =>
      ({
        x: 0,
        y: top,
        top,
        left: 0,
        right: width,
        bottom: top + height,
        width,
        height,
        toJSON: () => ({}),
      }) as DOMRect
    Element.prototype.getBoundingClientRect = function (this: Element) {
      if (isScroller(this)) return box(0, 640)
      if (this.tagName === 'TH') return box(0, 40)
      if (this.tagName === 'TR') return box(0, DENSITY_ROW.comfortable.px)
      if (this.tagName === 'TD' && this === document.activeElement) {
        // The cell's viewport box follows the region's scroll position, as in a browser.
        const region = document.querySelector(
          '.overflow-auto',
        ) as HTMLElement | null
        const shift = (region?.scrollTop ?? 100) - 100
        return box(cellTop - shift, DENSITY_ROW.comfortable.px)
      }
      return originalRect.call(this)
    }
    Object.defineProperty(Element.prototype, 'clientHeight', {
      configurable: true,
      get(this: Element) {
        return isScroller(this) ? 640 : 0
      },
    })
    Object.defineProperty(Element.prototype, 'clientWidth', {
      configurable: true,
      get(this: Element) {
        return isScroller(this) ? 800 : 0
      },
    })
    const scrollIntoView = Element.prototype.scrollIntoView as ReturnType<
      typeof vi.fn
    >
    const scrollIntoViewCalls = scrollIntoView.mock.calls.length
    try {
      const user = userEvent.setup()
      render(
        <DataTable
          columns={columns}
          data={make(1_000)}
          getRowId={(r) => r.id}
          virtualized
          stickyHeader
          empty={BENCH_EMPTY}
        />,
      )
      const scroller = screen.getByRole('grid').parentElement as HTMLElement
      scroller.scrollTop = 100
      screen.getByRole('grid').focus()
      await user.keyboard('{ArrowDown}')
      await waitFor(() =>
        expect(document.activeElement?.getAttribute('role')).toBe('gridcell'),
      )
      // The cell sits at 660 and is one row tall, so its bottom overflows the region's
      // 640 by `20 + rowHeight`, and the region scrolls down by exactly that.
      //
      // ⛔ DERIVED FROM THE DENSITY, NOT WRITTEN AS 160. It WAS 160, and the
      // console's step from a
      //    40 px comfortable row to 36 turned this case red while the behaviour it
      //    measures was untouched: the mock already builds its boxes from
      //    `DENSITY_ROW.comfortable.px`, so a literal here asserted the old constant
      //    against a new layout. A test that has to be edited whenever a token moves
      //    teaches the next author to edit the test.
      await waitFor(() =>
        expect(scroller.scrollTop).toBe(120 + DENSITY_ROW.comfortable.px),
      )
      // Now the next cell reports itself 10 px under the 40 px sticky header
      // (layout top 90 − current shift 60 = viewport top 30 < header bottom 40).
      cellTop = 90
      await user.keyboard('{ArrowDown}')
      // 150 is density-independent here and that is arithmetic, not luck: the region has
      // to put the cell's top at the header's bottom (40) from a layout top of 90, and
      // the row's height cancels out of that subtraction.
      await waitFor(() => expect(scroller.scrollTop).toBe(150))
      expect(scrollIntoView.mock.calls.length).toBe(scrollIntoViewCalls)
    } finally {
      Element.prototype.getBoundingClientRect = originalRect
      if (originalClientHeight)
        Object.defineProperty(
          Element.prototype,
          'clientHeight',
          originalClientHeight,
        )
      if (originalClientWidth)
        Object.defineProperty(
          Element.prototype,
          'clientWidth',
          originalClientWidth,
        )
    }
  })

  it('reserves the sticky header height for keyboard scroll positioning per density', () => {
    render(
      <DataTable
        columns={columns}
        data={make(3)}
        getRowId={(r) => r.id}
        stickyHeader
        empty={BENCH_EMPTY}
      />,
    )
    const scroller = screen.getByRole('grid').parentElement as HTMLElement
    expect(scroller).toHaveClass('scroll-pt-10')
    act(() => usePreferencesStore.setState({ density: 'compact' }))
    expect(scroller).toHaveClass('scroll-pt-8')
    expect(scroller).not.toHaveClass('scroll-pt-10')
  })
})

// UIQ1 D1 (2026-09-11): GET /v1/m/sessions/inbox/handoffs answers 503
// evidence_unavailable / NO_HE_PODIDO_MIRAR. The table's error branch is the
// real boundary the browser hit. Map THAT code as unknown; do not relabel every
// 503, and never paint empty / success / the raw verdict.
describe('DataTable — evidence_unavailable is unknown, not an unexpected 503', () => {
  const envelope = {
    code: 'evidence_unavailable',
    error: {
      code: 'evidence_unavailable',
      message: 'evidence_unavailable',
    },
    verdict: 'NO_HE_PODIDO_MIRAR',
  }
  const unavailable = new ApiError(
    503,
    'evidence_unavailable',
    'evidence_unavailable',
    'req-uiq1',
    {},
    envelope,
  )
  const retry = vi.fn()
  const mount = (error: unknown) =>
    render(
      <DataTable
        columns={columns}
        data={make(1)}
        empty={BENCH_EMPTY}
        error={error}
        onRetry={retry}
        getRowId={(row) => row.id}
      />,
    )

  it('keeps the unknown state, Retry, request id and alert; hides rows and the verdict', () => {
    mount(unavailable)
    const alert = screen.getByRole('alert')
    expect(alert).toHaveTextContent(/cannot currently be (verified|loaded)/i)
    expect(alert).not.toHaveTextContent(/unexpected error/i)
    expect(alert).not.toHaveTextContent('NO_HE_PODIDO_MIRAR')
    expect(screen.queryByText('Nothing on this bench')).not.toBeInTheDocument()
    expect(screen.queryByText('row-0')).not.toBeInTheDocument()
    expect(screen.getByText(/req-uiq1/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
  })

  it('does not relabel a generic 503 without that code', () => {
    mount(new ApiError(503, 'internal', 'boom', 'req-gen'))
    expect(screen.getByRole('alert')).toHaveTextContent(/unexpected error/i)
    expect(
      screen.queryByText(/cannot currently be (verified|loaded)/i),
    ).not.toBeInTheDocument()
  })

  it('keeps a transport failure as the network state', () => {
    mount(new NetworkError('socket closed'))
    expect(screen.getByRole('alert')).toHaveTextContent(
      /could not reach the server/i,
    )
    expect(screen.queryByText(/unexpected error/i)).not.toBeInTheDocument()
    expect(
      screen.queryByText(/cannot currently be (verified|loaded)/i),
    ).not.toBeInTheDocument()
  })

  it('keeps a 403 as a calm denial, never as unknown or unexpected', () => {
    mount(new ApiError(403, 'forbidden', 'no'))
    expect(screen.getByText(/you do not have access/i)).toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.queryByText(/unexpected error/i)).not.toBeInTheDocument()
    expect(
      screen.queryByText(/cannot currently be (verified|loaded)/i),
    ).not.toBeInTheDocument()
  })
})

// ⛔ THE STATE IS NOT A ROW, AND NOW IT DOES NOT OCCUPY ONE EITHER. UI-T4 moves the state to a block
// sibling INSIDE the same horizontal scrollport. These cells pin what is STRUCTURAL —where the node
// lives, how many there are and what the grid announces— because the geometry (automatic width
// equal to the scrollport, `sticky` at both ends) can only be measured in a real
// browser: jsdom has no layout engine and would give green to anything.
describe('DataTable — the state is a sibling of the table, not a row in it', () => {
  const CALLER_EMPTY = (
    <EmptyState
      title="No agents enrolled yet"
      description="Rows appear here once the read returns some."
    />
  )
  const scrollport = () => screen.getByRole('grid').parentElement as HTMLElement
  const stateBlock = () =>
    document.querySelectorAll('[data-slot="data-table-state"]')

  const mount = (props: Partial<Parameters<typeof DataTable<Row>>[0]>) =>
    render(
      <DataTable
        columns={columns}
        data={make(2)}
        getRowId={(r) => r.id}
        empty={CALLER_EMPTY}
        {...props}
      />,
    )

  it('paints the error ONCE, after the table and inside the horizontal scrollport', () => {
    mount({ error: new NetworkError('socket closed') })
    const grid = screen.getByRole('grid')
    const blocks = stateBlock()
    expect(blocks).toHaveLength(1)
    const state = blocks[0]
    // Sibling of the table, not a descendant: if it went back to a `<td>` this breaks.
    expect(state.parentElement).toBe(grid.parentElement)
    // AFTER the table, which is the reading order the construction demands.
    expect(
      grid.compareDocumentPosition(state) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
    // And INSIDE the scrollport, not outside: the same element that scrolls the header.
    expect(scrollport().className).toContain('overflow-x-auto')
    expect(scrollport().contains(state)).toBe(true)
    expect(state).toContainElement(screen.getByRole('alert'))
  })

  it('draws its failure small, as a table body draws a state page', () => {
    mount({ error: new ApiError(500, 'internal', 'boom') })
    expect(screen.getByRole('alert')).toHaveClass('py-8')
    expect(screen.getByRole('alert')).not.toHaveClass('pt-26')
  })

  it('no fabrica una fila de estado ni conserva las filas que el error oculta', () => {
    mount({ error: new NetworkError('socket closed') })
    const grid = screen.getByRole('grid')
    // The body is EMPTY: neither the fabricated row from before nor the two loaded rows.
    expect(grid.querySelector('tbody')?.children).toHaveLength(0)
    expect(screen.queryByText('row-0')).not.toBeInTheDocument()
    expect(bodyRows()).toHaveLength(0)
    expect(grid).toHaveAttribute('aria-rowcount', '1')
  })

  it('the wrapper is NOT a second live region; the state keeps its own', () => {
    mount({ error: new NetworkError('socket closed') })
    const state = stateBlock()[0]
    // The wrapper does not announce: duplicating it would make the reader hear the state twice.
    expect(state).not.toHaveAttribute('role')
    expect(state).not.toHaveAttribute('aria-live')
    // The state component does, exactly as before (ErrorState = alert).
    expect(within(state as HTMLElement).getByRole('alert')).toBeInTheDocument()
  })

  it('describes the grid with the empty state of the caller, and places it the same', () => {
    mount({ data: [] })
    const grid = screen.getByRole('grid')
    const state = stateBlock()[0]
    expect(state.parentElement).toBe(grid.parentElement)
    expect(grid.getAttribute('aria-describedby')).toBe(state.id)
    expect(state).toContainElement(screen.getByText('No agents enrolled yet'))
    expect(grid).toHaveAttribute('aria-rowcount', '1')
  })

  it('the empty BY FILTER comes out through the same seam, with the generic copy', async () => {
    const user = userEvent.setup()
    mount({ data: make(3), searchable: true })
    await user.type(
      screen.getByRole('textbox', { name: /search/i }),
      'zzz-matches-nothing',
    )
    await waitFor(() => expect(stateBlock()).toHaveLength(1))
    const grid = screen.getByRole('grid')
    const state = stateBlock()[0]
    expect(state).toContainElement(screen.getByText('No results'))
    expect(state.parentElement).toBe(grid.parentElement)
    expect(grid.querySelector('tbody')?.children).toHaveLength(0)
    expect(grid).toHaveAttribute('aria-rowcount', '1')
  })

  it('CARGANDO gana al error: el esqueleto sigue en el cuerpo y no hay bloque de estado', () => {
    // The precedence did not change, and that is what this cell protects: moving the state to a
    // sibling would have been the perfect occasion to also render it WHILE loading.
    mount({ isLoading: true, error: new NetworkError('socket closed') })
    const grid = screen.getByRole('grid')
    expect(stateBlock()).toHaveLength(0)
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(grid.querySelectorAll('tbody tr')).toHaveLength(6)
    expect(grid).not.toHaveAttribute('aria-describedby')
  })

  it('con filas no hay bloque de estado, y el recuento vuelve a describirlas', () => {
    mount({})
    expect(stateBlock()).toHaveLength(0)
    expect(screen.getByRole('grid')).toHaveAttribute('aria-rowcount', '3')
    expect(bodyRows()).toHaveLength(2)
  })
})

/**
 * A ROW THAT HOLDS A CONTROL IS STILL A 36 PX ROW — the same rule `StaticTable`
 * carries, pinned here so the two primitives cannot drift apart on it.
 *
 * Measured in a real browser against the seeded estate: `/security` 37 px and
 * `/backups` 40.5 px, both back to exactly 36 when the cell holding the button was
 * emptied, while emptying any text cell beside it changed nothing. jsdom has no layout
 * engine, so this pins the RULE; the pixel is the browser probe's job.
 */
describe('DataTable rows that hold a control', () => {
  it('takes the vertical padding off the cell that holds one', () => {
    render(
      <DataTable
        columns={columns}
        data={make(1)}
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
      />,
    )
    const cell = screen.getByRole('grid').querySelector('tbody td')!
    const classes = cell.className.split(/\s+/)
    expect(classes).toContain('has-[button]:py-0')
    expect(classes).toContain('has-[a]:py-0')
    expect(classes).toContain('has-[input]:py-0')
    expect(classes).toContain('has-[select]:py-0')
  })

  it('keeps the height token and the padding the ordinary row needs', () => {
    render(
      <DataTable
        columns={columns}
        data={make(1)}
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
      />,
    )
    const cell = screen.getByRole('grid').querySelector('tbody td')!
    const classes = cell.className.split(/\s+/)
    for (const token of DENSITY_ROW.comfortable.className.split(/\s+/)) {
      expect(classes).toContain(token)
    }
  })
})

// V10: a table can be grouped: the caller orders its rows by group and a header names
// each run of them. The headers are no rows of the grid.
describe('DataTable — row groups', () => {
  const grouped: Row[] = [
    { id: '1', name: 'a', kind: 'x' },
    { id: '2', name: 'b', kind: 'x' },
    { id: '3', name: 'c', kind: 'y' },
  ]
  const draw = () =>
    render(
      <DataTable
        columns={columns}
        data={grouped}
        getRowId={(r) => r.id}
        empty={BENCH_EMPTY}
        rowGroup={(r) => (r.kind === 'x' ? 'Group X' : 'Group Y')}
      />,
    )
  const heads = () =>
    [...document.querySelectorAll('[data-slot="group-row"]')] as HTMLElement[]

  it('draws a header before the first row of each group, and counts none of them as a row', () => {
    draw()
    expect(heads().map((h) => h.textContent)).toEqual(['Group X', 'Group Y'])
    expect(bodyRows()).toHaveLength(3)
    // The header row of the grid and the three data rows: the group headers are not rows.
    expect(screen.getAllByRole('row')).toHaveLength(4)
    expect(heads()[0].nextElementSibling).toBe(bodyRows()[0])
    expect(heads()[1].nextElementSibling).toBe(bodyRows()[2])
  })

  it('leaves the headers out while a column sort is on: the order is then the column’s', async () => {
    const user = userEvent.setup()
    draw()
    await user.click(
      within(screen.getAllByRole('columnheader')[0]!).getByRole('button', {
        name: 'Name',
      }),
    )
    expect(heads()).toHaveLength(0)
    expect(bodyRows()).toHaveLength(3)
  })
})

it('names the failed list and offers recovery without printing the server error', () => {
  render(
    <DataTable
      columns={columns}
      data={[]}
      label="Providers"
      empty={BENCH_EMPTY}
      error={new ApiError(500, 'internal_error', 'database failed')}
      onRetry={vi.fn()}
    />,
  )
  expect(screen.getByRole('alert')).toHaveTextContent(
    'Could not load Providers',
  )
  expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible()
  expect(screen.queryByText('database failed')).toBeNull()
})
