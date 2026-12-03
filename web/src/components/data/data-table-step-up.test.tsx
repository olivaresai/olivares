// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.
//
// ⛔ THIS TABLE'S ERROR BRANCH DECIDES FOR HALF THE CONSOLE. Blast radius measured by AST in the
// `sol max` cross-check, and it corrects the figure I had written from memory: 52 files and 87
// PRODUCTION uses (53/101 mixed in the test bench's own tables). Of those 87, the ones
// that can enter here are the 45 that pass `error` — and all 45 also pass `onRetry`, so
// the ceremony's exit exists in all of them. The other 42 never mount this branch. Until this change it
// read `isForbidden` first —which is ONLY the status (lib/api/errors.ts:59)— so a `step_up_required`,
// which satisfies both, came out as «you are not authorized»: a false accusation, with no way out, in
// any table that the engine refuses for assurance reasons.
//
// It goes in a separate file from the big bench `data-table.test.tsx` for one reason: that bench
// mocks nothing and mounts 100k-row tables. Here a double of the ceremony is needed, and a
// `vi.mock` is MODULE-wide — it would contaminate the 20 virtualization cells that do not ask for it.
import type { TableColumn } from '@/components/data/data-table'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { EmptyState } from '@/components/ui/empty-state'
import { ApiError } from '@/lib/api/errors'

// ⛔ THE INTERNAL PANEL IS DOUBLED, NOT THE WRAPPER, and the nuance is everything: by doubling
// `StepUpRequiredState` the cell would never have seen that that wrapper was not announced to
// assistive technology —the `sol max` cross-check caught it, not me—. Doubling only the panel
// (the `lazy()` in step-up-state.tsx:24) renders the REAL wrapper and puts it under test.
// And the double exposes `onElevated`, which is the ONLY way out of the refusal: a double without props
// lets `onElevated={undefined}` through at the production site without anyone noticing.
vi.mock('@/features/identity/assurance', () => ({
  StepUpPanel: ({
    action,
    onElevated,
  }: {
    minAal: number
    currentAal: number
    action: string
    className?: string
    onElevated?: () => void
  }) => (
    <div>
      <span>step-up ceremony</span>
      <span>{`action:${action}`}</span>
      <button type="button" onClick={() => onElevated?.()}>
        elevar
      </button>
    </div>
  ),
}))

import { DataTable } from './data-table'

interface Row {
  id: string
  name: string
}

const columns: TableColumn<Row, string>[] = [
  { accessorKey: 'name', header: 'Name' },
]
const EMPTY = (
  <EmptyState
    title="Nothing here"
    description="Rows appear here once the read returns some."
  />
)

const stepUp = () =>
  new ApiError(403, 'step_up_required', 'assurance level too low')

// ⛔ THIS TABLE ALREADY BRINGS A `role="status"` OF ITS OWN: the sr-only announcer for the
// busy→idle transition (data-table.tsx:429), which is in ALL tables and in all states. It is a
// stranger that on its own satisfies any assertion about `role="status"` — my first
// version of these cells broke against it («Found multiple elements with the role
// status»), which is the friendly way to break; the expensive way would have been passing. So the
// query is narrowed to the SUBJECT, and the exclusion is VERIFIED below instead of declared.
// And the criterion is a class TOKEN, not a substring: `className.includes('sr-only')` is
// true for `not-sr-only`, which is the utility that makes it VISIBLE. The cross-check mutated the
// announcer to `not-sr-only` and the four cells stayed green with the live region in
// view. `classList.contains` compares tokens and does not swallow that.
// It lets the frames pass in which the grid's focus effect would act. Asserting an
// ABSENCE in the same tick does not distinguish «it did not move» from «it has not had time yet»:
// the effect focuses inside a requestAnimationFrame (data-table.tsx:280-289), so without
// this the mutant that only honors `defaultPrevented` for ArrowDown stayed green.
const dosFrames = async () => {
  await new Promise<void>((r) => requestAnimationFrame(() => r()))
  await new Promise<void>((r) => requestAnimationFrame(() => r()))
}

const stateStatus = () =>
  screen
    .queryAllByRole('status')
    .filter((el) => !el.classList.contains('sr-only'))
const announcer = () =>
  screen
    .queryAllByRole('status')
    .filter((el) => el.classList.contains('sr-only'))

describe('DataTable — los dos 403 no son el mismo, y esta tabla los ve por 45 sitios', () => {
  it('names tenant admission and hides old rows without offering a retry', () => {
    render(
      <DataTable
        columns={columns}
        data={[{ id: 'old', name: 'old channel' }]}
        error={
          new ApiError(403, 'tenant_admission_required', 'admission required')
        }
        onRetry={vi.fn()}
        empty={EMPTY}
      />,
    )
    expect(screen.getByText('Tenant admission required')).toBeInTheDocument()
    expect(
      screen.getByText(
        'Sign in with a tenant-admitted directory identity. Global bootstrap authority cannot operate workspace communications.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByText('old channel')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /retry/i }),
    ).not.toBeInTheDocument()
    expect(screen.queryByText('step-up ceremony')).not.toBeInTheDocument()
  })
  it('offers the CEREMONY when the engine refuses for assurance', async () => {
    render(
      <DataTable columns={columns} data={[]} error={stepUp()} empty={EMPTY} />,
    )

    expect(await screen.findByText('step-up ceremony')).toBeInTheDocument()
    // With the action that applies: `action` picks the copy the operator reads
    // (features/identity/i18n/en.json), so a wrong value NAMES something else: a page's read
    // is named as showing that page. Without this line, mutating `showPage` to `wif` survived.
    expect(screen.getByText('action:showPage')).toBeInTheDocument()
    // And IT IS ANNOUNCED: the table's live region empties as soon as there is an error (:429-434), so
    // if the state does not announce itself the screen reader goes from «loading» to silence.
    expect(stateStatus()).toHaveLength(1)
    // And neither of the other two responses accompanies it: not the red breakdown
    // (`role="alert"`, error-state.tsx:41) nor the permission boundary (`role="status"`, :99).
    // Anchored to the POSITIVE, which is already on screen: an absence alone would be satisfied on the
    // first tick, before anything could have rendered.
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    // And it does not accompany the accusation: «You do not have access to this.» is ForbiddenState's EXACT copy
    // (lib/i18n/locales/en/errors.json:8), not a generic role that any state satisfies.
    expect(
      screen.queryByText('You do not have access to this.'),
    ).not.toBeInTheDocument()
    // The exclusion is checked, not declared: the sr-only announcer is STILL there. If the filter
    // took everything out, the assertion above would pass without looking at anything.
    expect(announcer()).toHaveLength(1)
  })

  it('and elevating RETRIES the refused read, which is the way out', async () => {
    const onRetry = vi.fn()
    render(
      <DataTable
        columns={columns}
        data={[]}
        error={stepUp()}
        onRetry={onRetry}
        empty={EMPTY}
      />,
    )

    await userEvent.click(
      await screen.findByRole('button', { name: /elevar/i }),
    )
    expect(onRetry).toHaveBeenCalledTimes(1)
  })

  it('a 403 WITHOUT a ceremony code keeps the ROLE refusal', () => {
    // Negative control, and it is the half that really protects the change: the role refusal
    // is TRUE and stays as it is. Asserting only «the ceremony comes out» would leave green a
    // change that sent both 403s to the ceremony, which is the symmetric defect.
    render(
      <DataTable
        columns={columns}
        data={[]}
        error={new ApiError(403, 'forbidden', 'no')}
        empty={EMPTY}
      />,
    )

    // ⛔ BY ITS EXACT COPY, not by `role="status"`: the cross-check mutated `ForbiddenState` to
    // `EmptyState` —which ALSO carries role="status" (components/ui/empty-state.tsx:36)— and
    // this cell, titled «conserva la negativa de ROL», stayed green showing «Nothing
    // here» to someone who really lacks the permission. A role does not identify a state.
    expect(
      screen.getByText('You do not have access to this.'),
    ).toBeInTheDocument()
    expect(stateStatus()).toHaveLength(1)
    expect(screen.queryByText('step-up ceremony')).not.toBeInTheDocument()
  })

  it('the keyboard on the ceremony STARTS the ceremony, not the row that was left underneath', async () => {
    // ⛔ THE DEFECT THE CROSS-CHECK REPRODUCED, AND THE CEREMONY DID NOT INTRODUCE IT. When
    // `error` arrives the body renders the state, but TanStack's `rows` keeps the rows and the
    // roving grid kept navigating: Space on ANY descendant did preventDefault and
    // activated the old row (data-table.tsx:330). Measured by `sol max`: `onRetry=0`,
    // `onRowClick=1` — the keyboard did not start the ceremony and opened something else. The real button
    // that fires WebAuthn is a descendant of this table (features/identity/assurance.tsx:158),
    // so this left the refusal's only exit unreachable without a mouse.
    // The same hole had always been swallowing ErrorState's «retry» button.
    const onRetry = vi.fn()
    const onRowClick = vi.fn()
    const row = [{ id: 'r1', name: 'row-1' }]
    const { rerender } = render(
      <DataTable
        columns={columns}
        data={row}
        onRowClick={onRowClick}
        empty={EMPTY}
      />,
    )

    // The grid is ENTERED, which is what arms the `active` state.
    screen.getByRole('grid').focus()
    await userEvent.keyboard('{ArrowDown}')

    // And the refusal arrives WITH the rows kept, which is the real case: react-query
    // keeps the previous data while refetching.
    rerender(
      <DataTable
        columns={columns}
        data={row}
        onRowClick={onRowClick}
        error={stepUp()}
        onRetry={onRetry}
        empty={EMPTY}
      />,
    )

    const elevar = await screen.findByRole('button', { name: /elevar/i })
    elevar.focus()
    // Same race as in the sort button's cell: where the focus is gets checked
    // before typing, so that a failure means the subject and not the clock.
    expect(document.activeElement).toBe(elevar)
    await userEvent.keyboard(' ')

    expect(onRetry).toHaveBeenCalledTimes(1)
    expect(onRowClick).not.toHaveBeenCalled()
  })

  it('with the refusal in place, a key on the TABLE does not navigate the hidden rows', async () => {
    // ⛔ ONE CELL PER INVARIANT. My earlier control removed the guard AND the effect at the same time,
    // so it measured neither: the `sol max` cross-check removed ONLY `error ||` and the
    // five cells stayed green, because the effect cleared `active` before the Space. It is my
    // own rule —a mutant on an invariant measures nothing if another redundant one blocks the
    // same path— and I skipped it. This one isolates the GUARD: the key arrives from the table itself,
    // not from a control, which is the only path the other line does not cover.
    const onRowClick = vi.fn()
    const row = [{ id: 'r1', name: 'row-1' }]
    render(
      <DataTable
        columns={columns}
        data={row}
        onRowClick={onRowClick}
        error={stepUp()}
        onRetry={vi.fn()}
        empty={EMPTY}
      />,
    )
    await screen.findByText('step-up ceremony')

    const grid = screen.getByRole('grid')
    grid.focus()
    await userEvent.keyboard('{ArrowDown}')
    await userEvent.keyboard(' ')

    expect(onRowClick).not.toHaveBeenCalled()
  })

  it('the refusal RELEASES the active focus: the grid becomes a single tab stop again', async () => {
    // And this one isolates the EFFECT. Without it, the table keeps `tabindex="-1"` —the value that
    // means «there is an active cell inside»— pointing at a cell the error already
    // unmounted: the operator loses the grid's tab stop. The cross-check caught it with the
    // mutant that deletes only the effect: 5/5 green.
    const row = [{ id: 'r1', name: 'row-1' }]
    const { rerender } = render(
      <DataTable columns={columns} data={row} empty={EMPTY} />,
    )
    const grid = screen.getByRole('grid')
    grid.focus()
    await userEvent.keyboard('{ArrowDown}')
    // Positive control: with an active cell, the grid is NOT the tab stop.
    expect(grid).toHaveAttribute('tabindex', '-1')

    rerender(
      <DataTable
        columns={columns}
        data={row}
        error={stepUp()}
        onRetry={vi.fn()}
        empty={EMPTY}
      />,
    )
    await screen.findByText('step-up ceremony')
    expect(screen.getByRole('grid')).toHaveAttribute('tabindex', '0')
  })

  it('the header SORT button sorts, and does not open the active row', async () => {
    // The same hijack, in the control that has had it from the start and that the table's contract
    // already promised as operable (data-table.tsx:57-59). It is not about the ceremony: it is about
    // ANY control inside the <table>, and that is why it is fixed in the handler and not with a
    // patch for the error. Entry measured by `sol max`: grid → ArrowDown → the «Name»
    // button → Space gave onRowClick=1 and aria-sort stayed at `none`.
    const onRowClick = vi.fn()
    render(
      <DataTable
        columns={columns}
        data={[
          { id: 'r1', name: 'b' },
          { id: 'r2', name: 'a' },
        ]}
        onRowClick={onRowClick}
        empty={EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    grid.focus()
    await userEvent.keyboard('{ArrowDown}')

    // ⛔ WAIT FOR THE FOCUS TO SETTLE, and it is not paranoia: the grid focuses its active cell
    // inside a `requestAnimationFrame` (data-table.tsx:280-289). In isolation that rAF runs
    // before the next line; with the whole suite and the box loaded it landed AFTER
    // my `.focus()` and stole the focus from the button, so Space ended up on the cell and the cell
    // failed from a race, not from the subject. 2060 green and this one red: exactly the
    // look of a test that measures the clock instead of the code.
    await waitFor(() => expect(document.activeElement?.tagName).toBe('TD'))

    const sortBtn = screen.getByRole('button', { name: /name/i })
    sortBtn.focus()
    expect(document.activeElement).toBe(sortBtn)
    await userEvent.keyboard(' ')

    expect(onRowClick).not.toHaveBeenCalled()
    expect(screen.getByRole('columnheader', { name: /name/i })).toHaveAttribute(
      'aria-sort',
      'ascending',
    )
  })

  it('with the refusal in place, aria-rowcount does not announce rows that nobody can walk', async () => {
    render(
      <DataTable
        columns={columns}
        data={[
          { id: 'r1', name: 'a' },
          { id: 'r2', name: 'b' },
        ]}
        error={stepUp()}
        onRetry={vi.fn()}
        empty={EMPTY}
      />,
    )
    await screen.findByText('step-up ceremony')
    // The header remains. It used to say 3, describing a two-row grid that the body
    // had already replaced with the state; then TWO, counting the fabricated row that carried
    // the state inside the body.
    // The state is no longer a row at all — it is a block sibling of the table — so the
    // only row the grid renders is its header. Asserted against the ACTUAL accessible
    // tree, not against a literal: a count that agrees with itself cannot drift into a
    // third false number the way the previous two did.
    const grid = screen.getByRole('grid')
    const renderedRows = screen.getAllByRole('row')
    expect(renderedRows).toHaveLength(1)
    expect(grid).toHaveAttribute('aria-rowcount', String(renderedRows.length))
    // And the row that remains is the HEADER, not a kept data row: without this, a
    // body that rendered just one of the two retained rows would satisfy the count.
    expect(
      within(renderedRows[0]).getByRole('columnheader'),
    ).toBeInTheDocument()
    expect(grid.querySelector('tbody')?.children).toHaveLength(0)
    // The state lives OUTSIDE the grid and is associated by description while it exists.
    const state = document.querySelector('[data-slot="data-table-state"]')!
    expect(state).toBeInTheDocument()
    expect(grid.contains(state)).toBe(false)
    expect(grid.getAttribute('aria-describedby')).toBe(state.id)
    expect(state).toContainElement(screen.getByText('step-up ceremony'))
  })

  it('without a state, neither a dangling description nor a sibling block', async () => {
    // The symmetric half: the description ID is local and only while the state exists.
    // Without it, leaving `aria-describedby` fixed pointing at a node that is no longer there —the
    // classic defect of this seam— stayed green.
    render(
      <DataTable
        columns={columns}
        data={[
          { id: 'r1', name: 'a' },
          { id: 'r2', name: 'b' },
        ]}
        empty={EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    expect(grid).not.toHaveAttribute('aria-describedby')
    expect(
      document.querySelector('[data-slot="data-table-state"]'),
    ).not.toBeInTheDocument()
    expect(grid).toHaveAttribute('aria-rowcount', '3')
  })

  it('the sort button also responds to ENTER, and does not open the row either', async () => {
    // ⛔ SPACE IS NOT «THE KEYBOARD». The cross-check mutated the guard so that it protected ONLY
    // Space and the nine cells stayed green, because the only one that exercised it pressed
    // Space: with Enter, the button kept opening the row instead of sorting. An invariant
    // over a set of keys is not pinned by just one of them.
    const onRowClick = vi.fn()
    render(
      <DataTable
        columns={columns}
        data={[
          { id: 'r1', name: 'b' },
          { id: 'r2', name: 'a' },
        ]}
        onRowClick={onRowClick}
        empty={EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    grid.focus()
    await userEvent.keyboard('{ArrowDown}')
    await waitFor(() => expect(document.activeElement?.tagName).toBe('TD'))

    const sortBtn = screen.getByRole('button', { name: /name/i })
    sortBtn.focus()
    expect(document.activeElement).toBe(sortBtn)
    await userEvent.keyboard('{Enter}')

    expect(onRowClick).not.toHaveBeenCalled()
    expect(screen.getByRole('columnheader', { name: /name/i })).toHaveAttribute(
      'aria-sort',
      'ascending',
    )
  })

  it('from a cell control, the ARROWS keep navigating the grid', async () => {
    // ⛔ AND THE HALF THAT WAS MISSING, which is a regression I introduced myself: backing off on EVERY
    // key born in a control left the grid with no navigation as soon as the focus was
    // on a cell button —a real cell menu (Radix) is exactly that case—.
    // APG says just the opposite: a cell with a single widget keeps the arrows. The
    // boundary is which key each thing OWNS: activation belongs to the button, navigation to
    // the grid.
    const onRowClick = vi.fn()
    render(
      <DataTable
        columns={[
          { accessorKey: 'name', header: 'Name' },
          { accessorKey: 'kind', header: 'Kind' },
          {
            id: 'acciones',
            header: 'Acciones',
            cell: () => (
              <button type="button" tabIndex={-1}>
                menu
              </button>
            ),
          },
        ]}
        data={[{ id: 'r1', name: 'a', kind: 'x' }]}
        onRowClick={onRowClick}
        empty={EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    grid.focus()
    await userEvent.keyboard('{ArrowDown}{ArrowRight}')
    // Wait for the cell the keys settle on (column 2), not for any cell: the grid focuses
    // the active cell in a requestAnimationFrame, so column 1 is focused first and the
    // frame that focuses column 2 can still be pending. On a slow host it then fired after
    // `menu.focus()` and the next key started from that cell, not from the control.
    await waitFor(() =>
      expect(document.activeElement).toHaveAttribute('aria-colindex', '2'),
    )
    // The active cell is the 2nd column. Now the focus moves to the button that lives inside.
    const menu = screen.getByRole('button', { name: /menu/i })
    menu.focus()
    expect(document.activeElement).toBe(menu)

    await userEvent.keyboard('{ArrowLeft}')

    // ⛔ THREE columns and the control in the THIRD, on purpose: with two, «one column to the
    // left» and «column 1» are the same place, and the cross-check left alive a mutant that
    // pinned `c: 0`. With three, the correct answer is 2 and the mutant's is 1.
    await waitFor(() =>
      expect(document.activeElement).toHaveAttribute('aria-colindex', '2'),
    )
    // Y navegar no activa nada.
    expect(onRowClick).not.toHaveBeenCalled()
  })

  it('una entrada de texto en celda posee TODAS sus teclas, incluida `plaintext-only`', async () => {
    // The cross-check measured that the selector only recognized `[contenteditable="true"]`, and
    // `plaintext-only` (and the empty value) are just as editable according to HTML §6.8.1: with the
    // editor focused, Space opened the row instead of typing. There is no production callsite like that
    // today, but the defect is in the primitive that all 52 use, and a branch without a
    // cell is a branch someone reverts without noticing.
    const onRowClick = vi.fn()
    render(
      <DataTable
        columns={[
          { accessorKey: 'name', header: 'Name' },
          {
            id: 'nota',
            header: 'Nota',
            cell: () => (
              <div
                contentEditable="plaintext-only"
                suppressContentEditableWarning
              >
                nota
              </div>
            ),
          },
        ]}
        data={[{ id: 'r1', name: 'a' }]}
        onRowClick={onRowClick}
        empty={EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    grid.focus()
    await userEvent.keyboard('{ArrowDown}')
    await waitFor(() => expect(document.activeElement?.tagName).toBe('TD'))

    const editor = screen.getByText('nota')
    editor.focus()
    expect(document.activeElement).toBe(editor)
    await userEvent.keyboard(' ')

    expect(onRowClick).not.toHaveBeenCalled()
  })

  it('if the control already consumed the key, the grid does NOT process it again', async () => {
    // ⛔ THE COMPOSITION RULE. A real cell menu (Radix; the schedules table's menu in the
    // Business overlay's orchestration/components.tsx) uses ArrowDown to OPEN itself and calls
    // `preventDefault`. Letting navigation keys through «because they come from a button»
    // made the grid process them too: the menu opened and the active row moved
    // silently. Here the double does exactly what Radix does — consume the key.
    const onRowClick = vi.fn()
    render(
      <DataTable
        columns={[
          { accessorKey: 'name', header: 'Name' },
          {
            id: 'menu',
            header: 'Menu',
            cell: () => (
              <button
                type="button"
                tabIndex={-1}
                onKeyDown={(e) => {
                  // Like Radix: the widget consumes its own.
                  if (e.key === 'ArrowDown' || e.key === 'Home')
                    e.preventDefault()
                }}
              >
                abrir
              </button>
            ),
          },
        ]}
        data={[
          { id: 'r1', name: 'a' },
          { id: 'r2', name: 'b' },
        ]}
        onRowClick={onRowClick}
        empty={EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    grid.focus()
    await userEvent.keyboard('{ArrowDown}')
    await waitFor(() => expect(document.activeElement?.tagName).toBe('TD'))
    const activa = document.activeElement as HTMLElement
    const filaAntes = activa.closest('tr')?.getAttribute('aria-rowindex')

    // Two rows ⇒ two «open» buttons: the subject is the one in the ACTIVE row, not «the button».
    const abrir = screen.getAllByRole('button', { name: /abrir/i })[0]
    abrir.focus()

    // ⛔ THE ASSERTION IS WHERE THE FOCUS ENDS UP, not where the row ends up. My first version
    // checked the row, and with `Home` that distinguishes nothing: the grid would have processed it
    // by moving to column 0 of THE SAME row. That is why the mutant that only honored
    // `defaultPrevented` for ArrowDown stayed green. If the grid processes the key, it moves
    // `active` and its effect takes the focus to a cell — so the focus IS the signal.
    // TWO consumed keys, not one, for the same reason ArrowLeft was before.
    await userEvent.keyboard('{ArrowDown}')
    await dosFrames()
    expect(document.activeElement).toBe(abrir)
    await userEvent.keyboard('{Home}')
    await dosFrames()
    expect(document.activeElement).toBe(abrir)

    // And the active row did not move either: on returning to the grid, it stays where it was left.
    grid.focus()
    await userEvent.keyboard('{ArrowLeft}')
    await waitFor(() => expect(document.activeElement?.tagName).toBe('TD'))
    expect(
      (document.activeElement as HTMLElement).closest('tr'),
    ).toHaveAttribute('aria-rowindex', filaAntes!)
  })

  it('from a control, ALL the navigation keys remain the grid, not only one', async () => {
    // The cross-check left alive a mutant that only let ArrowLeft through: my previous cell
    // exercised exactly that one. `Home` is of the same family and is enough to tell «I let the
    // NAV_KEYS through» from «I let the one they tried through».
    render(
      <DataTable
        columns={[
          { accessorKey: 'name', header: 'Name' },
          { accessorKey: 'kind', header: 'Kind' },
          {
            id: 'acciones',
            header: 'Acciones',
            cell: () => (
              <button type="button" tabIndex={-1}>
                menu
              </button>
            ),
          },
        ]}
        data={[{ id: 'r1', name: 'a', kind: 'x' }]}
        empty={EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    grid.focus()
    await userEvent.keyboard('{ArrowDown}{ArrowRight}')
    // Wait for the cell the keys settle on (column 2), not for any cell: the grid focuses
    // the active cell in a requestAnimationFrame, so column 1 is focused first and the
    // frame that focuses column 2 can still be pending. On a slow host it then fired after
    // `menu.focus()` and the next key started from that cell, not from the control.
    await waitFor(() =>
      expect(document.activeElement).toHaveAttribute('aria-colindex', '2'),
    )

    const menu = screen.getByRole('button', { name: /menu/i })
    menu.focus()
    expect(document.activeElement).toBe(menu)
    await userEvent.keyboard('{Home}')

    await waitFor(() =>
      expect(document.activeElement).toHaveAttribute('aria-colindex', '1'),
    )
  })

  it('arriving by TAB at a control of another row, the arrow starts from THAT cell', async () => {
    // ⛔ THE ENTRY THAT MY TWO NAVIGATION CELLS DID NOT EXERCISE, and that is why they did not see the
    // defect: both pre-armed `active` and focused buttons with `tabIndex={-1}`. The production
    // menu (a Radix dropdown button inside a cell, in the schedules table of the Business overlay's
    // orchestration/components.tsx) does NOT carry tabIndex=-1, so it is reachable by Tab without passing through the grid —
    // and then `active` is null or points at another row. Measured by the `sol max` cross-check with
    // the real SchedulesTable: ArrowLeft from the SECOND row's menu landed on the first cell of the FIRST.
    render(
      <DataTable
        columns={[
          { accessorKey: 'name', header: 'Name' },
          {
            id: 'menu',
            header: 'Menu',
            cell: ({ row }) => (
              <button type="button">{`abrir ${row.original.id}`}</button>
            ),
          },
        ]}
        data={[
          { id: 'r1', name: 'a' },
          { id: 'r2', name: 'b' },
        ]}
        empty={EMPTY}
      />,
    )

    // No pre-arming: the SECOND row's control is reached directly, as with Tab.
    const menu2 = screen.getByRole('button', { name: /abrir r2/i })
    menu2.focus()
    expect(document.activeElement).toBe(menu2)

    await userEvent.keyboard('{ArrowLeft}')

    await waitFor(() => expect(document.activeElement?.tagName).toBe('TD'))
    const celda = document.activeElement as HTMLElement
    // Second data row: aria-rowindex 3 (the header is 1). And the column to the
    // left: 1. It used to give row 2, column 1 — another row.
    expect(celda.closest('tr')).toHaveAttribute('aria-rowindex', '3')
    expect(celda).toHaveAttribute('aria-colindex', '1')
  })

  it('Enter/Space activate the row OF THE FOCUS, not the one that was marked before', async () => {
    // ⛔ THE INVARIANT I INTRODUCED WHEN FIXING NAVIGATION, and which I almost did not test: if the
    // position comes from the focused cell, the ACTIVATION has to come from the same one or the
    // two drift apart. The real typecheck forced me to look at it (`active` stopped being
    // narrowed) and what was behind it was not a type error: Space would have opened a
    // DIFFERENT row from the one where the focus is as soon as the two stopped coinciding.
    const onRowClick = vi.fn()
    render(
      <DataTable
        columns={columns}
        data={[
          { id: 'r1', name: 'a' },
          { id: 'r2', name: 'b' },
        ]}
        onRowClick={onRowClick}
        empty={EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    grid.focus()
    await userEvent.keyboard('{ArrowDown}')
    await waitFor(() => expect(document.activeElement?.tagName).toBe('TD'))

    // The focus is moved to the SECOND row's cell without touching `active`, which is what happens
    // when a cell is reached from outside the arrows.
    const filas = screen.getAllByRole('row')
    const celda2 = filas[2].querySelector(
      'td[aria-colindex="1"]',
    ) as HTMLElement
    celda2.focus()
    expect(document.activeElement).toBe(celda2)

    await userEvent.keyboard(' ')

    expect(onRowClick).toHaveBeenCalledTimes(1)
    expect(onRowClick).toHaveBeenCalledWith(
      { id: 'r2', name: 'b' },
      expect.any(HTMLElement),
    )

    // And with ENTER, which is the other activation key: the cross-check left alive a mutant that
    // returned only the Enter case to `active`, because this cell only pressed Space.
    onRowClick.mockClear()
    celda2.focus()
    await userEvent.keyboard('{Enter}')
    expect(onRowClick).toHaveBeenCalledTimes(1)
    expect(onRowClick).toHaveBeenCalledWith(
      { id: 'r2', name: 'b' },
      expect.any(HTMLElement),
    )
  })

  it('from the HEADER one goes down to the indicated column, not to the body mark', async () => {
    // ⛔ The header is a position too. Its `th`s carry aria-colindex and its row
    // aria-rowindex=1, but the focus gets there through the sort BUTTON, and looking only at `td` the
    // navigation fell on the BODY's mark: with active at row 2/column 2 and the focus in the
    // header of column 1, ArrowDown went to row 2/column 2. `sol max` measured it.
    render(
      <DataTable
        columns={[
          { accessorKey: 'name', header: 'Name' },
          { accessorKey: 'kind', header: 'Kind' },
        ]}
        data={[
          { id: 'r1', name: 'a', kind: 'x' },
          { id: 'r2', name: 'b', kind: 'y' },
        ]}
        empty={EMPTY}
      />,
    )
    const grid = screen.getByRole('grid')
    grid.focus()
    // The body's mark is left at the SECOND row, SECOND column.
    await userEvent.keyboard('{ArrowDown}{ArrowDown}{ArrowRight}')
    await waitFor(() => expect(document.activeElement?.tagName).toBe('TD'))

    // ⛔ AND BEFORE MOVING THE FOCUS, LET THE GRID FINISH SETTLING IT: it focuses its active cell
    // in TWO chained requestAnimationFrames (data-table.tsx:486-492). `waitFor(TD)` sees
    // the first; with the whole suite and the box loaded the second landed AFTER my
    // `.focus()` on the header and returned the focus to the cell, so ArrowDown started from the
    // body's mark (row 3) and not from the header. Measured in the development repository's CI on 2026-09-16 (run
    // 35127191064, web, build-host): 5253 passed; this test failed with aria-rowindex 3. Same cause
    // as the note at :289-295: a test that measured the clock instead of the code.
    await dosFrames()
    // And the focus is moved to the header of the FIRST column, and it is checked that it STAYS there.
    const cabecera = screen.getByRole('button', { name: /name/i })
    cabecera.focus()
    expect(document.activeElement).toBe(cabecera)
    await userEvent.keyboard('{ArrowDown}')

    await waitFor(() => expect(document.activeElement?.tagName).toBe('TD'))
    const celda = document.activeElement as HTMLElement
    // First data row (aria-rowindex 2) and the column the header was pointing at.
    expect(celda.closest('tr')).toHaveAttribute('aria-rowindex', '2')
    expect(celda).toHaveAttribute('aria-colindex', '1')

    // And with PageDown, which is the other one that goes down: without this line, the mutant that only let
    // ArrowDown through survived. A pair of keys is not pinned by one of them.
    await dosFrames()
    const cabecera2 = screen.getByRole('button', { name: /name/i })
    cabecera2.focus()
    expect(document.activeElement).toBe(cabecera2)
    await userEvent.keyboard('{PageDown}')
    await waitFor(() => expect(document.activeElement?.tagName).toBe('TD'))
    expect(
      (document.activeElement as HTMLElement).closest('tr'),
    ).toHaveAttribute('aria-rowindex', '2')
  })

  it('with the refusal in place, «select visible» does not select what nobody sees', async () => {
    // ⛔ THE WORST OF ALL THE ONES THE CROSS-CHECK HAS PULLED OUT, and it is not a keyboard one: with `error` the
    // body is occupied by the state, but `rows` keeps the previous rows, so the header's
    // checkbox ticked entities the operator CANNOT SEE and lit up the bulk-action
    // bar over them (`bulk-action-bar.tsx`). Measured: two retained rows + error +
    // Space ⇒ Set{r1,r2}. Selecting is an act on what you are looking at.
    const onSelectedIdsChange = vi.fn()
    render(
      <DataTable
        columns={columns}
        data={[
          { id: 'r1', name: 'a' },
          { id: 'r2', name: 'b' },
        ]}
        getRowId={(row) => row.id}
        selectable
        selectedIds={new Set<string>()}
        onSelectedIdsChange={onSelectedIdsChange}
        error={stepUp()}
        onRetry={vi.fn()}
        empty={EMPTY}
      />,
    )
    await screen.findByText('step-up ceremony')

    const todas = screen.getByRole('checkbox', { name: /select all/i })
    expect(todas).toBeDisabled()
    await userEvent.click(todas)
    expect(onSelectedIdsChange).not.toHaveBeenCalled()
  })

  it('if the grid SHRINKS, the mark is clamped and the table keeps its tab stop', async () => {
    // Removing `selectable` removes the selection column. With the mark on the last column,
    // it pointed at a cell that no longer exists and —since the table's tab stop is -1 while
    // there is a mark— the grid was left with NO keyboard entry point at all.
    const props = {
      columns,
      data: [{ id: 'r1', name: 'a' }],
      getRowId: (row: Row) => row.id,
      empty: EMPTY,
    }
    const { rerender } = render(
      <DataTable
        {...props}
        selectable
        selectedIds={new Set<string>()}
        onSelectedIdsChange={vi.fn()}
      />,
    )
    const grid = screen.getByRole('grid')
    grid.focus()
    // Down to the last column, which is the one that will disappear on shrinking.
    await userEvent.keyboard('{ArrowDown}{End}')
    await waitFor(() => expect(document.activeElement?.tagName).toBe('TD'))
    expect(grid).toHaveAttribute('tabindex', '-1')

    rerender(<DataTable {...props} />)

    await waitFor(() => {
      const celda = screen
        .getByRole('grid')
        .querySelector('td[tabindex="0"], td[tabindex="-1"]')
      expect(celda).not.toBeNull()
    })
    // The mark fell inside the range: there is an active cell or the table recovers the tab stop, but
    // NOT both at -1, which is how a grid is left with no entry.
    const tabla = screen.getByRole('grid')
    const activa = tabla.querySelector('td[tabindex="0"]')
    expect(tabla.getAttribute('tabindex') === '0' || activa !== null).toBe(true)
  })

  it('a 500 is still a breakdown, not a ceremony', () => {
    // Third control: the change cannot have eaten the breakdown branch.
    render(
      <DataTable
        columns={columns}
        data={[]}
        error={new ApiError(500, 'internal', 'boom')}
        empty={EMPTY}
      />,
    )

    expect(screen.getByRole('alert')).toBeInTheDocument()
    expect(screen.queryByText('step-up ceremony')).not.toBeInTheDocument()
  })
})
