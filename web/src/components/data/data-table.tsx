// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  type ColumnDef,
  type RowData,
  type SortingState,
  columnFilteringFeature,
  columnSizingFeature,
  columnVisibilityFeature,
  createFilteredRowModel,
  createSortedRowModel,
  flexRender,
  globalFilteringFeature,
  rowSortingFeature,
  tableFeatures,
  useTable,
} from '@tanstack/react-table'
import { useVirtualizer } from '@tanstack/react-virtual'
import { ArrowDown, ArrowUp, ChevronsUpDown, Search } from 'lucide-react'
import {
  Fragment,
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactElement,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { ScrollEdgeHints } from './scroll-edges'
import { useScrollEdges } from '@/lib/hooks/use-scroll-edges'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { StateBlock } from '@/components/ui/state-block'
import { isEvidenceUnavailable } from '@/lib/api/errors'
import { DENSITY_ROW, usePreferencesStore } from '@/stores/preferences'

/**
 * DataTable — THE reusable tabular primitive the catalog views build on,
 * so they never reinvent sorting, density, sticky headers, or the loading / empty /
 * error / forbidden states. Sorting + global filter run client-side over the loaded
 * page; server cursor pagination is surfaced via `hasMore`/`onLoadMore`. Density
 * follows the global preference: `DENSITY_ROW` (stores/preferences.ts) gives the ONE
 * row height that header, body rows, skeleton rows, the virtualizer's estimate and
 * the sticky-header scroll padding all use, and the outer element carries
 * `data-density` so a caller, a test or a browser probe can read which one applies.
 * Changing the preference re-measures every virtualized row at once (`measure()`)
 * instead of leaving off-screen rows on the old estimate.
 *
 * Scale (ADM-CORE-07): rows are ROW-VIRTUALIZED with TanStack Virtual once the
 * loaded page exceeds `virtualizeThreshold` — an enterprise estate (tens/hundreds
 * of thousands of rows) renders only the visible window. `aria-rowcount` carries
 * the true total and every rendered row its real `aria-rowindex`, so the position
 * is announced even though only a window is in the DOM.
 *
 * Keyboard (ADM-CORE-02, APG `grid`): the table is a `role="grid"` with a single
 * tab stop into the data region; arrow keys move a roving-tabindex active cell
 * (Right/Left/Up/Down, Home/End = row ends, Ctrl+Home/End = grid corners, PageUp/
 * Down = ±10 rows). Enter/Space on the active cell activates the row (`onRowClick`).
 * Moving to a row outside the virtual window scrolls it into view first, so focus
 * is never lost at scale. Column headers stay `columnheader` cells exposing
 * `aria-sort`; their sort buttons remain operable buttons (the data grid owns the
 * single tab stop, the sort controls are reachable separately). With selection
 * enabled, Space on the first body cell toggles that row without activating it.
 */
/**
 * ⛔ THIS TABLE'S COLUMN TYPE, AND WHY THIS INDIRECTION EXISTS.
 *
 *    Measured on 2026-08-18: **55 files imported `ColumnDef` directly from
 *    `@tanstack/react-table`** and ZERO took it from here. With that, a major version change of the
 *    library does not cost one file: it costs 56. That is exactly what PR (v8 → v9) measures, and its
 *    cost is not caused by v9 — it is caused by **a missing abstraction**.
 *
 * ✅ RE-MEASURED on 2026-09-01, and the figure above NO LONGER DESCRIBES THE TREE — it is left with its date
 *    because it was true, not because it still is. Today: **ONE single file imports from
 *    `@tanstack/react-table` (this one) and 57 take `TableColumn` from here.** The indirection was adopted.
 *
 *    It is corrected here because this figure **is used to size the migration** and today it
 *    overestimates it 56×: reading it as is, one concludes «it costs 56 files» when it costs ONE. It happened
 *    when a PR (v9.2.3) was measured on 2026-09-01, and the canon itself orders the correction —
 *    a figure in prose ages silently.
 *
 * ⚠ That the radius is one file does NOT make the migration trivial, and it should be said next to the good
 *    news: the official SKILL travels INSIDE the package
 *    (`node_modules/@tanstack/react-table/skills/migrate-v8-to-v9/SKILL.md`) and in v9 `useReactTable`
 *    goes away, the row models become *features*, `TFeatures` has to be threaded through, the
 *    pinning goes from `left`/`right` to `start`/`end`, and the methods live on PROTOTYPES — so
 *    destructuring and spread on row/cell/column stop working. Measured on `main` with only
 *    that bump: **914 errors, 820 of them TS18046** («is of type 'unknown'»), which is the signature of
 *    `TData` falling into the `TFeatures` slot.
 *
 *    In v9 the signature goes from `ColumnDef<TData>` to **`ColumnDef<TFeatures, TData, TValue>`**
 *    (verified in TanStack's official migration SKILL). With this alias, that third argument
 *    is absorbed **here and nowhere else**: screens write `TableColumn<Fila>` and do not
 *    notice.
 *
 * ⚠ And it is named differently on purpose. Re-exporting it as `ColumnDef` would have saved renames,
 *   but leaves the reader of a screen believing it touches the library — which is the ambiguity that
 *   caused the coupling. A name of its own makes the indirection visible.
 */
/**
 * ⛔ THE FEATURE REGISTRY — in v9 it replaces the `get*RowModel()` functions that were passed as options.
 *
 * It is declared ONCE, at module level, because `TableColumn` needs it in its first type
 * parameter and because `tableFeatures()` does not depend on anything in the render. The three that go here are
 * exactly the ones this table uses, not one more: the vendor's SKILL recommends explicit features
 * as the end state and discourages `stockFeatures`, which brings them all.
 *
 * ⚠ `columnFilteringFeature` is a prerequisite of `createFilteredRowModel()` and is DECLARED BEFORE
 * its slot, as the SKILL asks. And filtering is ALWAYS registered, even if `searchable` is
 * false: in v8 the row model was passed conditionally on each render, but in v9 the registration is
 * module-level. It does not change behavior —without `globalFilter` in the state it filters nothing— and it avoids
 * a registration that depends on a prop, which is exactly what v9 takes out of the render.
 */
const features = tableFeatures({
  rowSortingFeature,
  columnFilteringFeature,
  globalFilteringFeature,
  // ⚠ These two are NOT optional here, and in v8 you did not have to ask for them: the METHODS come from the
  // feature that declares them. Without `columnVisibilityFeature` there is no `row.getVisibleCells()`, which
  // is how this table walks the cells; without `columnSizingFeature` there is no `header.getSize()`,
  // which the widths depend on. The compiler asked for them by name — they were not guessed.
  columnVisibilityFeature,
  columnSizingFeature,
  sortedRowModel: createSortedRowModel(),
  filteredRowModel: createFilteredRowModel(),
})

/**
 * ⛔ THE CONSTRAINT IS ABSORBED HERE TOO, for the same reason as the third parameter.
 *
 * v9 requires the row data to be a record or an array (`RowData`), so every generic
 * consumer needs to bound its own parameter. If each screen imported `RowData` from
 * `@tanstack/react-table` to do so, we would have coupled 57 files to the library again —
 * exactly what this indirection exists to prevent, and what made the v8→v9 migration
 * cost 56 files in the earlier design.
 *
 * It is re-exported under a name of its own, like `TableColumn`: a consumer writes
 * `<TRow extends TableRowData>` and does not learn which library is underneath.
 */
export type TableRowData = RowData

export type TableColumn<TData extends RowData, TValue = unknown> = ColumnDef<
  typeof features,
  TData,
  TValue
>

export interface DataTableProps<TData extends RowData> {
  // eslint-disable-next-line @typescript-eslint/no-explicit-any -- heterogeneous accessor columns
  columns: ColumnDef<typeof features, TData, any>[]
  data: TData[]
  isLoading?: boolean
  /** An error from the query (ApiError / NetworkError / unknown). The engine sends TWO
   * different 403s and they do not mean the same thing: one of ROLE renders a calm "not
   * authorized" state, never a red error; one of ASSURANCE (`step_up_required`) renders
   * the ceremony that lifts it, because the operator HAS the permission and the session
   * is below AAL3. Never red for either. */
  error?: unknown
  /** Re-runs the refused read. It is also the ceremony's way out, so a table that can
   * take a 403 of assurance should pass it — all 45 that pass `error` today do. */
  onRetry?: () => void
  /** Caller copy for typed `evidence_unavailable` (unknown, not an unexpected 5xx).
   * A 503 without that code still uses the generic server error. */
  unavailableTitle?: string
  unavailableDescription?: string
  /** REQUIRED: what this table means when it holds NO ROWS AT ALL. There is no
   * default, deliberately — the previous one ("No results") was not a decision made
   * once, it was the ABSENCE of a decision inherited by 69 surfaces across 36 files,
   * and on a clean install every list is empty, so it was the customer's first screen.
   * An honest empty state names what is missing AND what makes a first row appear.
   *
   * `ReactElement`, not `ReactNode`, and that is the whole point: `ReactNode` includes
   * `undefined`, so a required `ReactNode` would still accept `empty={undefined}` —
   * the exact shape six call sites shipped, indistinguishable at runtime from omitting
   * the prop. `ReactElement` also rejects `null`, `false` and `''`. A caller that
   * genuinely wants nothing has to say so with a named component that renders null —
   * `<></>` is refused by `task lint:datatable-empty`, because an empty fragment is how
   * "no decision" was spelled at six sites, not how a decision is spelled. That gate is
   * also what covers the residue this type cannot: an element is not proof that
   * anything renders. */
  empty: ReactElement
  getRowId?: (row: TData, index: number) => string
  /** Columns (by id) that are not drawn, as for a region with no room for them. The search
   * still reads them. */
  hiddenColumns?: readonly string[]
  /** Opt-in controlled row selection. `getRowId` should return the stable ID sent
   * to bulk APIs; otherwise TanStack's page-relative row ID is used. */
  selectable?: boolean
  selectedIds?: Set<string>
  onSelectedIdsChange?: (ids: Set<string>) => void
  /** Optional launcher is the node that activated the row. `(row) => …` callers keep working. */
  onRowClick?: (row: TData, launcher?: HTMLElement) => void
  searchable?: boolean
  searchPlaceholder?: string
  /** Observe free-text changes when the owning view also applies a server-side
   * search. The table keeps filtering the loaded rows with the same value. */
  onSearchChange?: (value: string) => void
  /** Extra controls rendered in the toolbar, right of the search box. */
  toolbar?: ReactNode
  stickyHeader?: boolean
  hasMore?: boolean
  onLoadMore?: () => void
  isFetchingMore?: boolean
  /** Accessible name for the grid (WCAG 4.1.2 / axe `aria-required-attr`). Defaults
   * to a generic label; pass a specific one (e.g. "Inventory"). */
  label?: string
  /** Enable APG grid keyboard navigation (default true). */
  gridNavigation?: boolean
  /** Force row virtualization on/off. Default: auto — on above `virtualizeThreshold`. */
  virtualized?: boolean
  /** Auto-virtualize above this many loaded rows (default 100). */
  virtualizeThreshold?: number
  /** Max height (px or CSS length) of the scroll region WHEN virtualizing. */
  maxBodyHeight?: number | string
  className?: string
  /** Extra classes on the `<table>` (layout, not chrome). */
  tableClassName?: string
  /** Per-row extra classes, e.g. `.feed-enter` for a feed row that just arrived
   * (C2-DESIGN §3). Applied after the table's own row classes; return undefined
   * for nothing. */
  rowClassName?: (row: TData, index: number) => string | undefined
  /** Group the rows: the caller orders the data by group, and a header naming the group
   * is drawn before the first row of each run of one. A header is no row of the grid
   * (it is not counted, indexed or reached by the keyboard), and none is drawn while a
   * column sort is on, since the order is then the column's. */
  rowGroup?: (row: TData) => string | null | undefined
}

const PAGE_JUMP = 10
const EMPTY_SELECTED_IDS = new Set<string>()

/** Click: focusable cell of the row that received the event; otherwise that same row. */
function clickRowLauncher(event: {
  target: EventTarget | null
  currentTarget: HTMLElement
}): HTMLElement {
  const row = event.currentTarget
  const origin = event.target
  if (origin instanceof Element) {
    const cell = origin.closest('td[role="gridcell"]')
    if (cell instanceof HTMLElement && row.contains(cell)) return cell
  }
  return row
}

function keyboardRowLauncher(event: {
  target: EventTarget | null
}): HTMLElement | undefined {
  return event.target instanceof HTMLElement ? event.target : undefined
}

export function DataTable<TData extends RowData>({
  columns,
  data,
  isLoading = false,
  error,
  onRetry,
  unavailableTitle,
  unavailableDescription,
  empty,
  getRowId,
  hiddenColumns,
  selectable = false,
  selectedIds,
  onSelectedIdsChange,
  onRowClick,
  searchable = false,
  searchPlaceholder,
  onSearchChange,
  toolbar,
  stickyHeader = false,
  hasMore = false,
  onLoadMore,
  isFetchingMore = false,
  label,
  gridNavigation = true,
  virtualized,
  virtualizeThreshold = 100,
  rowGroup,
  maxBodyHeight = 600,
  className,
  tableClassName,
  rowClassName,
}: DataTableProps<TData>) {
  const { t } = useTranslation('common')
  const density = usePreferencesStore((s) => s.density)
  const [sorting, setSorting] = useState<SortingState>([])
  const [globalFilter, setGlobalFilter] = useState('')
  const scrollRef = useRef<HTMLDivElement>(null)
  const searchRef = useRef<HTMLInputElement>(null)
  const gridId = useId()
  const stateId = `${gridId}-state`
  const controlledSelectedIds = selectedIds ?? EMPTY_SELECTED_IDS

  const toggleRowSelection = useCallback(
    (id: string) => {
      const next = new Set(controlledSelectedIds)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      onSelectedIdsChange?.(next)
    },
    [controlledSelectedIds, onSelectedIdsChange],
  )

  const selectionColumn = useMemo<ColumnDef<typeof features, TData>>(
    () => ({
      id: '__selection',
      size: 40,
      enableSorting: false,
      enableGlobalFilter: false,
      header: ({ table: currentTable }) => {
        const visibleIds = currentTable.getRowModel().rows.map((row) => row.id)
        const selectedVisible = visibleIds.filter((id) =>
          controlledSelectedIds.has(id),
        ).length
        const allVisible =
          visibleIds.length > 0 && selectedVisible === visibleIds.length
        const someVisible = selectedVisible > 0 && !allVisible
        return (
          <Checkbox
            checked={allVisible ? true : someVisible ? 'indeterminate' : false}
            // ⛔ AND WITH `error` NOTHING IS SELECTED, because there is nothing in view: the
            // body is occupied by the state (:660-668) while `rows` keeps the previous
            // rows, so «select visible» ticked entities that the operator
            // CANNOT see and lit up the bulk-action bar over them. The `sol max` cross-check
            // measured it: two retained rows + error + Space ⇒ Set{r1,r2}.
            disabled={
              visibleIds.length === 0 || !onSelectedIdsChange || Boolean(error)
            }
            aria-label={t('table.selectAllVisible')}
            offlineOk
            onClick={(event) => event.stopPropagation()}
            onCheckedChange={(checked) => {
              const next = new Set(controlledSelectedIds)
              for (const id of visibleIds) {
                if (checked === true) next.add(id)
                else next.delete(id)
              }
              onSelectedIdsChange?.(next)
            }}
          />
        )
      },
      cell: ({ row }) => (
        <Checkbox
          checked={controlledSelectedIds.has(row.id)}
          disabled={!onSelectedIdsChange}
          tabIndex={-1}
          aria-label={t('table.selectRow', { id: row.id })}
          offlineOk
          onClick={(event) => event.stopPropagation()}
          onCheckedChange={() => toggleRowSelection(row.id)}
        />
      ),
    }),
    [controlledSelectedIds, error, onSelectedIdsChange, t, toggleRowSelection],
  )
  const tableColumns = useMemo(
    () => (selectable ? [selectionColumn, ...columns] : columns),
    [columns, selectable, selectionColumn],
  )

  const columnVisibility = useMemo(
    () => Object.fromEntries((hiddenColumns ?? []).map((id) => [id, false])),
    [hiddenColumns],
  )
  const table = useTable({
    features,
    data,
    columns: tableColumns,
    state: { sorting, globalFilter, columnVisibility },
    onSortingChange: setSorting,
    onGlobalFilterChange: setGlobalFilter,
    getRowId,
  })

  const rowH = DENSITY_ROW[density].className
  // The header strip is one row tall INCLUDING the rule under it — see DENSITY_ROW.
  const headH = DENSITY_ROW[density].headClassName
  const estRowPx = DENSITY_ROW[density].px
  const rows = table.getRowModel().rows
  const colCount = table.getVisibleLeafColumns().length
  const headerRowCount = table.getHeaderGroups().length

  // A TABLE THAT DOES NOT FIT SAYS SO. The hint itself, and the reason it
  // is a measured fade rather than a CSS scroll shadow, live in `scroll-edges.tsx` —
  // `StaticTable`'s callers need the same thing and a second copy would drift.
  const scrollEdges = useScrollEdges(scrollRef, [
    rows.length,
    colCount,
    density,
  ])

  // Resolve one status block outside the table, preserving loading/error precedence.
  const statusNode: ReactElement | null = isLoading ? null : error ? (
    <TableError
      loadSubject={label}
      error={error}
      onRetry={onRetry}
      unavailableTitle={unavailableTitle}
      unavailableDescription={unavailableDescription}
    />
  ) : rows.length === 0 ? (
    // Distinguish an empty data set from existing rows hidden by a filter.
    data.length === 0 ? (
      empty
    ) : (
      // Nothing about the product is empty here: no mark, the search that hides the
      // rows, how many it hides, and the way back.
      <StateBlock
        state="filtered"
        size="panel"
        title={t('states.noResults')}
        filters={<q>{globalFilter}</q>}
        hiddenCount={data.length}
        onClear={() => {
          setGlobalFilter('')
          onSearchChange?.('')
          // The pressed button leaves; the keyboard goes back to the search.
          searchRef.current?.focus()
        }}
      />
    )
  ) : null

  const enableVirtual =
    (virtualized ?? rows.length > virtualizeThreshold) &&
    !isLoading &&
    !error &&
    rows.length > 0
  const sticky = stickyHeader || enableVirtual

  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => estRowPx,
    // The sticky header is one row tall, so a keyboard `scrollToIndex` lands the
    // target row BELOW it instead of under it (WCAG 2.4.11), in either density.
    scrollPaddingStart: sticky ? estRowPx : 0,
    overscan: 14,
    initialRect: { width: 0, height: 640 },
    measureElement:
      typeof window !== 'undefined' && !navigator.userAgent.includes('Firefox')
        ? (el) => el?.getBoundingClientRect().height
        : undefined,
  })
  // A density change resizes every row; drop the cached measurements so rows that
  // are not in the window right now are re-estimated with the new height too.
  useEffect(() => {
    virtualizer.measure()
  }, [density, virtualizer])
  const virtualItems = enableVirtual ? virtualizer.getVirtualItems() : []
  const padTop = virtualItems.length ? virtualItems[0].start : 0
  const padBottom = virtualItems.length
    ? virtualizer.getTotalSize() - virtualItems[virtualItems.length - 1].end
    : 0

  // --- APG grid keyboard navigation (roving tabindex over body cells) -----------
  const nav = gridNavigation
  const cellId = useCallback(
    (r: number, c: number) => `${gridId}-cell-${r}-${c}`,
    [gridId],
  )
  const [active, setActive] = useState<{ r: number; c: number } | null>(null)

  // ⛔ A STATE IS NOT A GRID. When `error` arrives, the body renders the state instead of
  // the rows (:534) but TanStack's `rows` keeps the previous ones, so the roving grid
  // kept navigating and ACTIVATING rows that are no longer on screen. The `sol max` cross-check
  // reproduced it on the worst case: enter the grid, a step_up_required arrives with the
  // rows kept, focus the ceremony button and press Space → `onRetry=0`,
  // `onRowClick=1`. That is, the keyboard did NOT start the ceremony and opened an old row.
  // The ceremony branch did not introduce it: ErrorState's «retry» button has had the
  // same problem there all along. It is fixed at the root — while there is a state, the grid does not
  // navigate, and the active focus is released so it is not left pointing at a cell that no longer exists.
  useEffect(() => {
    if (error) setActive(null)
  }, [error])

  // ⛔ AND IF THE COLUMNS SHRINK, the mark can be left OUTSIDE. `selectable` going from true
  // to false removes the selection column: with the mark on the last column, `active.c`
  // pointed at a cell that no longer exists and —since the table's tab stop is -1 while there is a
  // mark (:445)— the grid was left with NO keyboard entry point at all. Same with
  // the rows. It is clamped to the range, and only if needed, so as not to refocus for fun.
  useEffect(() => {
    setActive((prev) => {
      if (!prev) return prev
      const r = Math.min(prev.r, rows.length - 1)
      const c = Math.min(prev.c, colCount - 1)
      if (rows.length === 0 || colCount === 0) return null
      return r === prev.r && c === prev.c ? prev : { r, c }
    })
  }, [rows.length, colCount])

  // Focus the active cell after it (and any just-scrolled virtual row) commits.
  //
  // ⛔ THE VIRTUALIZER'S OFFSET IS AN ESTIMATE, THE FOCUS RING IS NOT. Measured in the
  // browser (console-ui-layout-density, 2026-09-06, audit ledger with 201 rows, rows
  // 39–47 px, sticky header): after three PageDown jumps `scrollToIndex` left the active
  // row 1 px BELOW the scroll region on the baseline (focus entirely obscured, WCAG
  // 2.4.11) and 8 px inside it here — rows that were never rendered are positioned by
  // the estimate, and a collapsed-border table adds a fraction of a pixel per row, so
  // the offset drifts by a row's worth over thirty rows. Estimates place the window;
  // the cell's REAL box decides whether it is visible. After focusing, the cell is
  // measured against the table's own scroll region (below the sticky header's real
  // height) and only that region is moved — never `scrollIntoView`, which would also
  // drag `main`.
  const keepActiveCellVisible = useCallback(
    (cell: HTMLElement) => {
      const scroller = scrollRef.current
      if (!scroller || !enableVirtual) return
      const sr = scroller.getBoundingClientRect()
      const cr = cell.getBoundingClientRect()
      if (sr.height === 0 || cr.height === 0) return
      const headerH = sticky
        ? (scroller.querySelector('thead th')?.getBoundingClientRect().height ??
          0)
        : 0
      if (cr.bottom > sr.bottom) {
        scroller.scrollTop += cr.bottom - sr.bottom
      } else if (cr.top < sr.top + headerH) {
        scroller.scrollTop -= sr.top + headerH - cr.top
      }
    },
    [enableVirtual, sticky],
  )
  useEffect(() => {
    if (!nav || !active) return
    if (enableVirtual) virtualizer.scrollToIndex(active.r, { align: 'auto' })
    let second = 0
    const id = requestAnimationFrame(() => {
      const cell = document.getElementById(cellId(active.r, active.c))
      cell?.focus()
      if (cell) keepActiveCellVisible(cell)
      // The virtualizer re-aligns once more after measuring the row it just rendered
      // (a zero-delay timer); check the real box again after that pass.
      second = requestAnimationFrame(() => {
        if (cell) keepActiveCellVisible(cell)
      })
    })
    return () => {
      cancelAnimationFrame(id)
      cancelAnimationFrame(second)
    }
    // virtualizer identity is stable across renders for the same instance.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active, nav, enableVirtual, cellId, keepActiveCellVisible])

  const NAV_KEYS = [
    'ArrowDown',
    'ArrowUp',
    'ArrowRight',
    'ArrowLeft',
    'Home',
    'End',
    'PageDown',
    'PageUp',
    // `j`/`k` are the arrows' letters, owned by the grid whenever
    // focus is inside it — the shell only re-dispatches them OUTSIDE a list.
    // The capitals are the same move (Shift+J is typing, not a new key).
    'j',
    'J',
    'k',
    'K',
  ]
  const onGridKeyDown = (e: KeyboardEvent<HTMLTableElement>) => {
    // `error` goes in the guard for the same reason as `rows.length === 0`: what is under the
    // header is not rows, it is a state, and its controls are its own.
    // ⛔ A CONTROL IS NOT A CELL. This handler is on the <table>, so everything that happens in any
    // descendant reaches it by bubbling: the header's sort button, ErrorState's «retry», the ceremony's
    // «authenticate». Space and Enter did `preventDefault` to them and acted on the ACTIVE row. This
    // table's contract had promised the opposite from the start (:57-59: «its sort buttons
    // remain operable buttons»), so it is not a new rule: it is the one that was missing
    // from the implementation. Measured by the `sol max` cross-check: grid → ArrowDown → Shift+Tab
    // to the «Name» button → Space gave `onRowClick=1` and `aria-sort` stayed at `none`.
    // ⛔ A CONTROL IS NOT A CELL, BUT IT IS STILL INSIDE THE GRID. This handler lives on
    // the <table> and everything from its descendants reaches it by bubbling, so it was swallowing the
    // Space of the sort button, of «retry» and of the ceremony (against its own
    // contract, :57-59). But backing off ON EVERY KEY was overdoing it, and the cross-check measured it:
    // with a cell menu (Radix) focused, ArrowLeft stopped navigating. APG says the
    // opposite — a cell with a single widget keeps arrow navigation. So the
    // boundary is not «control yes / control no», it is WHICH KEY EACH THING OWNS:
    // ⛔ AND IF THE CONTROL HAS ALREADY CONSUMED IT, IT IS NOT OURS. A real menu —a Radix cell menu, such as
    // the schedules table's in the Business overlay's orchestration/components.tsx— uses ArrowDown to OPEN itself and calls
    // `preventDefault`. Letting the NAV_KEYS through «because they come from a button» made the
    // grid process them TOO: the menu opened and, silently, the active row moved
    // down; on closing with Escape and continuing with ArrowLeft, the focus appeared one row
    // lower than where the operator left it. The `sol max` cross-check measured it with the
    // SchedulesTable and the real Radix. `defaultPrevented` is the composition rule that
    // was missing, and it is general: it holds for any widget that manages its own key, not just
    // for the ones I happen to be able to enumerate today.
    if (e.defaultPrevented) return
    const from = e.target as HTMLElement | null
    if (from && from !== e.currentTarget) {
      // A text input owns ALL of them: the arrows move the cursor, Space types.
      // A bare `[contenteditable]` and `plaintext-only` are just as editable as `true`
      // (WHATWG HTML §6.8.1); looking only at `="true"` left out two valid forms.
      if (
        from.closest(
          'input, select, textarea, [contenteditable]:not([contenteditable="false"])',
        )
      ) {
        return
      }
      // A button or a link owns only ACTIVATION. The navigation ones remain the
      // grid's, which is exactly what the pattern asked for.
      const control = from.closest(
        'button, a[href], [role="button"], [role="menuitem"], [role="checkbox"]',
      )
      if (control && !NAV_KEYS.includes(e.key)) return
    }
    if (!nav || error || rows.length === 0) return
    // ⛔ AND THE POSITION COMES FROM THE CELL THAT HAS THE FOCUS, not from `active`. The two do not always
    // coincide: a cell button that is part of the Tab sequence —a Radix cell menu, such as the
    // schedules table's in the Business overlay's orchestration/components.tsx, is one, because `Button` does not set tabIndex=-1 on it—
    // is reached WITHOUT entering the grid, so `active` can be null or point at another
    // row. With `active` as the only reference, ArrowLeft from the SECOND row's menu
    // landed on the first cell of the FIRST. The `sol max` cross-check measured it with the
    // real SchedulesTable. If the event is born inside a cell, that cell IS the position.
    // The HEADER counts: its `th`s carry aria-colindex and its row aria-rowindex=1, and the focus
    // gets there through the sort button. Looking only at `td`, ArrowDown from the header of
    // column 1 navigated from the BODY's mark —another row and another column—, which is what the
    // `sol max` cross-check measured.
    const desdeCelda =
      from?.closest('td[aria-colindex], th[aria-colindex]') ?? null
    const filaDeCelda = desdeCelda?.closest('tr[aria-rowindex]') ?? null
    const posicionDelFoco =
      desdeCelda && filaDeCelda
        ? {
            // aria-* are 1-based and the header takes row 1 (:416, :431).
            r: Number(filaDeCelda.getAttribute('aria-rowindex')) - 2,
            c: Number(desdeCelda.getAttribute('aria-colindex')) - 1,
          }
        : null
    const enRango =
      posicionDelFoco !== null &&
      // -1 is the HEADER (aria-rowindex 1). It is a valid starting position, not a row.
      posicionDelFoco.r >= -1 &&
      posicionDelFoco.r < rows.length &&
      posicionDelFoco.c >= 0 &&
      posicionDelFoco.c < colCount
    const desde = enRango ? posicionDelFoco : active
    // A modified letter (Ctrl/Cmd/Alt+J) is a chord, not a move: the grid
    // neither moves nor swallows it — the browser or the shell owns the key.
    // Shift is deliberately absent: Shift+J arrives as key 'J' and moves.
    const letterMoveModified =
      (e.key === 'j' || e.key === 'J' || e.key === 'k' || e.key === 'K') &&
      (e.metaKey || e.ctrlKey || e.altKey)
    if (letterMoveModified) return
    // First navigation key with nothing active ENTERS the grid at {0,0} rather
    // than moving away from it.
    if (desde === null) {
      if (NAV_KEYS.includes(e.key)) {
        e.preventDefault()
        setActive({ r: 0, c: 0 })
      }
      return
    }
    const last = rows.length - 1
    const lastCol = colCount - 1
    // ⛔ FROM THE HEADER YOU ONLY GO DOWN. Its cells are not focusable (only the sort
    // button they carry inside), so moving WITHIN the header could not focus anything,
    // and going up from the first row is not a movement. Going down is: it enters the body through the
    // SAME column, which is what the operator just pointed at. Everything else is passed to the
    // control, which is whose it is.
    if (desde.r < 0) {
      if (e.key === 'ArrowDown' || e.key === 'PageDown') {
        e.preventDefault()
        setActive({ r: 0, c: Math.min(Math.max(desde.c, 0), colCount - 1) })
      }
      return
    }
    const cur = desde
    // Every case below either assigns `next` or returns, so it is definitely
    // assigned by the time setActive runs (no useless initialiser).
    let next: { r: number; c: number }
    switch (e.key) {
      case 'ArrowDown':
      case 'j':
      case 'J':
        next = { r: Math.min(cur.r + 1, last), c: cur.c }
        break
      case 'ArrowUp':
      case 'k':
      case 'K':
        next = { r: Math.max(cur.r - 1, 0), c: cur.c }
        break
      case 'ArrowRight':
        next = { r: cur.r, c: Math.min(cur.c + 1, lastCol) }
        break
      case 'ArrowLeft':
        next = { r: cur.r, c: Math.max(cur.c - 1, 0) }
        break
      case 'Home':
        next = e.ctrlKey ? { r: 0, c: 0 } : { r: cur.r, c: 0 }
        break
      case 'End':
        next = e.ctrlKey ? { r: last, c: lastCol } : { r: cur.r, c: lastCol }
        break
      case 'PageDown':
        next = { r: Math.min(cur.r + PAGE_JUMP, last), c: cur.c }
        break
      case 'PageUp':
        next = { r: Math.max(cur.r - PAGE_JUMP, 0), c: cur.c }
        break
      // ⛔ ACTIVATING IS ON `cur`, NOT ON `active`, and the REAL typecheck caught it: once
      // the position comes from the focused cell, `active` stopped being the reference and these
      // uses were left un-narrowed. Leaving them on `active` would be worse than a type
      // error: Enter/Space would activate A DIFFERENT ROW from the one where the focus is as soon as
      // the two do not coincide — which is exactly the case this round came to fix.
      case 'Enter':
        if (onRowClick) {
          e.preventDefault()
          onRowClick(rows[cur.r].original, keyboardRowLauncher(e))
        }
        return
      case ' ':
        e.preventDefault()
        if (selectable && cur.c === 0) {
          toggleRowSelection(rows[cur.r].id)
        } else if (onRowClick) {
          onRowClick(rows[cur.r].original, keyboardRowLauncher(e))
        }
        return
      default:
        return
    }
    e.preventDefault()
    setActive(next)
  }

  const clickable = !!onRowClick
  // A header before the first row of a group (rowGroup), outside the grid's rows.
  const groupHead = (dataRowIndex: number) => {
    if (!rowGroup || sorting.length > 0) return null
    const group = rowGroup(rows[dataRowIndex].original)
    const before =
      dataRowIndex > 0 ? rowGroup(rows[dataRowIndex - 1].original) : undefined
    return group && group !== before ? (
      <tr
        key={`group:${rows[dataRowIndex].id}`}
        role="presentation"
        data-slot="group-row"
      >
        <td
          role="presentation"
          colSpan={colCount}
          className="bg-muted/60 px-4 py-1.5 text-overline font-medium text-text-2"
        >
          {group}
        </td>
      </tr>
    ) : null
  }
  const renderRow = (row: (typeof rows)[number], dataRowIndex: number) => (
    <Fragment key={row.id}>
      {groupHead(dataRowIndex)}
      <tr
        role="row"
        {...(enableVirtual ? { 'data-index': dataRowIndex } : {})}
        ref={enableVirtual ? virtualizer.measureElement : undefined}
        aria-rowindex={dataRowIndex + 2}
        aria-selected={
          selectable ? controlledSelectedIds.has(row.id) : undefined
        }
        className={cn(
          'border-b border-border transition-colors last:border-b-0 hover:bg-hover',
          clickable && 'cursor-pointer active:bg-[var(--pressed)]',
          ((selectable && controlledSelectedIds.has(row.id)) ||
            (nav && active?.r === dataRowIndex)) &&
            'bg-active hover:bg-active',
          rowClassName?.(row.original, dataRowIndex),
        )}
        onClick={
          onRowClick
            ? (event) => onRowClick(row.original, clickRowLauncher(event))
            : undefined
        }
      >
        {row.getVisibleCells().map((cell, c) => {
          const isActive = nav && active?.r === dataRowIndex && active?.c === c
          return (
            <td
              key={cell.id}
              role="gridcell"
              id={nav ? cellId(dataRowIndex, c) : undefined}
              aria-colindex={c + 1}
              tabIndex={nav ? (isActive ? 0 : -1) : undefined}
              className={cn(
                // ⛔ ONE LINE PER CELL, AND IT IS THE TABLE'S RULE, NOT EACH TABLE'S
                //    Measured on the seeded estate before this change:
                //    `/platforms` 185 px a row, `/audit` 51, `/inventory` 49 at 1440 and
                //    93 at 390, `/finops` and `/identity` 36 at 1440 and 53 at 390 — none
                //    of them from a cell that ASKED for two lines. They are `Sin cabecera
                //    de espacio` and `Bedrock Converse` wrapping inside a column too
                //    narrow for them, which is the same defect on nine screens and the
                //    reason the two are one defect and not two.
                //
                //    A wrapped cell does not fail quietly: it sets the height of EVERY row
                //    in its table, so one long value costs the operator half the list. A
                //    nowrap cell makes the TABLE wider instead, which the scroller below
                //    already handles and which the hint now makes visible.
                //
                //    A cell that genuinely wants two lines opts out in its own `cell`
                //    renderer (`whitespace-normal`), which is where that decision is
                //    legible. The default is the common case.
                'px-4 align-middle whitespace-nowrap outline-none',
                rowH,
                // A CELL THAT HOLDS A CONTROL SPENDS NO PADDING ON IT — the same rule
                // `StaticTable` carries, for the same measurement. The row is 36 px and
                // `py-1` leaves 28 px of content box; a `size="sm"` button is 28 px of box
                // plus the half-leading of its line, and an icon button is 32. Emptying the
                // cell that held the button brought `/security` 37 → 36 and `/backups`
                // 40.5 → 36 with the text cells untouched, which is what says the padding
                // is the part with no work to do.
                'has-[button]:py-0 has-[a]:py-0 has-[input]:py-0 has-[select]:py-0',
                // The focused cell's ring sits inside it, so it keeps the cell's shape and
                // never covers the neighbor.
                isActive && 'ring-2 ring-focus ring-inset',
                (
                  cell.column.columnDef.meta as
                    { className?: string } | undefined
                )?.className,
              )}
            >
              {flexRender(cell.column.columnDef.cell, cell.getContext())}
            </td>
          )
        })}
      </tr>
    </Fragment>
  )

  // The grid takes the single tab stop until a cell is active (roving tabindex).
  const gridTabIndex = nav ? (active ? -1 : 0) : undefined

  return (
    <div
      data-slot="data-table"
      data-density={density}
      className={cn('flex flex-col gap-3', className)}
    >
      {(searchable || toolbar) && (
        // Straight in an edge-to-edge card the table meets the card's edges; its search row
        // keeps the inset the card's own lines have.
        <div className="flex items-center gap-2 [[data-flush]>*>&]:px-3 [[data-flush]>*>&]:pt-3">
          {searchable && (
            <div className="relative max-w-xs flex-1">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
              <Input
                ref={searchRef}
                value={globalFilter}
                onChange={(e) => {
                  const value = e.target.value
                  setGlobalFilter(value)
                  onSearchChange?.(value)
                }}
                placeholder={searchPlaceholder ?? t('table.search')}
                className="pl-8"
                aria-label={t('actions.search')}
              />
            </div>
          )}
          {toolbar && <div className="flex items-center gap-2">{toolbar}</div>}
        </div>
      )}

      {/* One line around the table; inside a card, which has its own, the table lies flat. */}
      <div className="relative overflow-hidden rounded-card bg-surface shadow-[var(--shadow-card)] [[data-slot=card]_&]:shadow-none">
        <ScrollEdgeHints edges={scrollEdges} />
        <div
          ref={scrollRef}
          className={cn(
            enableVirtual ? 'overflow-auto' : 'overflow-x-auto',
            // WCAG 2.4.11 Focus Not Obscured: reserve the sticky-header height so a
            // focused cell scrolled to the top is not hidden under it (CSS C43). The
            // header is one row tall (rule included, so one pixel less), so the padding
            // follows the density and reserves a little more than the strip needs.
            sticky && (density === 'compact' ? 'scroll-pt-8' : 'scroll-pt-10'),
          )}
          style={
            enableVirtual
              ? {
                  maxHeight:
                    typeof maxBodyHeight === 'number'
                      ? `${maxBodyHeight}px`
                      : maxBodyHeight,
                }
              : undefined
          }
        >
          {/* Announce the busy→idle transition (4.1.3): a SR user hears "Loading…"
              then "Loaded" when rows arrive. Empty/forbidden/error self-announce via
              EmptyState/ForbiddenState (role=status) and ErrorState (role=alert). */}
          <div role="status" aria-live="polite" className="sr-only">
            {isLoading
              ? t('states.loading')
              : !error && rows.length > 0
                ? t('states.loaded')
                : ''}
          </div>
          <table
            className={cn(
              'w-full border-collapse text-body outline-none',
              tableClassName,
            )}
            role={nav ? 'grid' : undefined}
            aria-label={nav ? (label ?? t('table.label')) : undefined}
            aria-busy={isLoading || undefined}
            // Only header rows remain in the grid while a status block is shown.
            aria-rowcount={
              statusNode
                ? headerRowCount
                : rows.length > 0
                  ? rows.length + 1
                  : undefined
            }
            // Link the visible status without adding a live-region role.
            aria-describedby={statusNode ? stateId : undefined}
            aria-colcount={nav ? colCount : undefined}
            tabIndex={gridTabIndex}
            onKeyDown={nav ? onGridKeyDown : undefined}
          >
            <thead role={nav ? 'rowgroup' : undefined}>
              {table.getHeaderGroups().map((hg) => (
                <tr
                  key={hg.id}
                  role={nav ? 'row' : undefined}
                  aria-rowindex={1}
                  className="border-b border-border-strong"
                >
                  {hg.headers.map((header, c) => {
                    const canSort = header.column.getCanSort()
                    const sorted = header.column.getIsSorted()
                    return (
                      <th
                        key={header.id}
                        role={nav ? 'columnheader' : undefined}
                        aria-colindex={nav ? c + 1 : undefined}
                        aria-sort={
                          sorted === 'asc'
                            ? 'ascending'
                            : sorted === 'desc'
                              ? 'descending'
                              : canSort
                                ? 'none'
                                : undefined
                        }
                        className={cn(
                          // One line here too, for the same reason and one more: a
                          // header that wraps makes the header row taller than the
                          // density it declares, and `scroll-pt-*` reserves the density,
                          // so a focused cell scrolled to the top went under it.
                          //
                          // The column's name at 12/500 in the third ink, on the panel's own
                          // fill, which stays opaque over the rows scrolling under a sticky
                          // header; the sorted column takes the primary ink.
                          'bg-surface px-4 text-left align-middle text-overline font-medium tracking-normal whitespace-nowrap text-text-3',
                          'aria-[sort=ascending]:text-text aria-[sort=descending]:text-text',
                          headH,
                          sticky && 'sticky top-0 z-10',
                          (
                            header.column.columnDef.meta as
                              { className?: string } | undefined
                          )?.className,
                        )}
                        style={{
                          width:
                            header.getSize() !== 150
                              ? header.getSize()
                              : undefined,
                        }}
                      >
                        {header.isPlaceholder ? null : canSort ? (
                          // No aria-label here: it would OVERRIDE the header text and
                          // make every sort button announce identically ("Sort
                          // ascending"), dropping the column identity. The visible
                          // header text names the button; the current sort state is
                          // exposed on the parent columnheader via aria-sort.
                          <button
                            type="button"
                            onClick={header.column.getToggleSortingHandler()}
                            className="inline-flex min-h-6 items-center gap-1 rounded-sm outline-none hover:text-foreground focus-ring"
                          >
                            {flexRender(
                              header.column.columnDef.header,
                              header.getContext(),
                            )}
                            {sorted === 'asc' ? (
                              <ArrowUp className="size-3" aria-hidden="true" />
                            ) : sorted === 'desc' ? (
                              <ArrowDown
                                className="size-3"
                                aria-hidden="true"
                              />
                            ) : (
                              <ChevronsUpDown
                                className="size-3 opacity-50"
                                aria-hidden="true"
                              />
                            )}
                          </button>
                        ) : (
                          flexRender(
                            header.column.columnDef.header,
                            header.getContext(),
                          )
                        )}
                      </th>
                    )
                  })}
                </tr>
              ))}
            </thead>
            <tbody role={nav ? 'rowgroup' : undefined}>
              {isLoading ? (
                <SkeletonRows rows={6} cols={colCount} rowH={rowH} />
              ) : statusNode ? null : enableVirtual ? (
                <>
                  {padTop > 0 && (
                    <tr aria-hidden style={{ height: padTop }}>
                      <td colSpan={colCount} className="border-0 p-0" />
                    </tr>
                  )}
                  {virtualItems.map((vi) =>
                    renderRow(rows[vi.index], vi.index),
                  )}
                  {padBottom > 0 && (
                    <tr aria-hidden style={{ height: padBottom }}>
                      <td colSpan={colCount} className="border-0 p-0" />
                    </tr>
                  )}
                </>
              ) : (
                rows.map((row, i) => renderRow(row, i))
              )}
            </tbody>
          </table>

          {/* Keep status content within the scrollport at either horizontal extreme. */}
          {statusNode ? (
            <div
              id={stateId}
              data-slot="data-table-state"
              className="sticky start-0"
            >
              {statusNode}
            </div>
          ) : null}
        </div>

        {hasMore && onLoadMore && (
          <div className="flex justify-center border-t border-border p-2">
            <Button
              variant="ghost"
              size="sm"
              onClick={onLoadMore}
              disabled={isFetchingMore}
            >
              {isFetchingMore ? t('states.loading') : t('table.loadMore')}
            </Button>
          </div>
        )}
      </div>
    </div>
  )
}

function SkeletonRows({
  rows,
  cols,
  rowH,
}: {
  rows: number
  cols: number
  rowH: string
}) {
  return (
    <>
      {Array.from({ length: rows }).map((_, r) => (
        <tr key={r} className="border-b border-border last:border-0">
          {Array.from({ length: cols }).map((__, c) => (
            <td key={c} className={cn('px-4 align-middle', rowH)}>
              <Skeleton className="h-3.5 w-[60%]" />
            </td>
          ))}
        </tr>
      ))}
    </>
  )
}

function TableError({
  loadSubject,
  error,
  onRetry,
  unavailableTitle,
  unavailableDescription,
}: {
  loadSubject?: string
  error: unknown
  onRetry?: () => void
  unavailableTitle?: string
  unavailableDescription?: string
}) {
  // The one mapping (components/layout/query-error-state.tsx), shared with AsyncSection and
  // every query-backed panel: step-up before role, tenant admission, 403, a module that is
  // off, then the failure with Retry and its X-Request-ID. A table only words its own
  // "could not look".
  const unknown = isEvidenceUnavailable(error)
  return (
    <QueryErrorState
      loadSubject={loadSubject}
      error={error}
      retry={onRetry}
      size="panel"
      title={unknown ? unavailableTitle : undefined}
      description={unknown ? unavailableDescription : undefined}
    />
  )
}
