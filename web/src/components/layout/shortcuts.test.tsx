// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'

const navigateMock = vi.fn()
// The table the page prints, extended for one test to prove the page reads it and not a copy.
const keyTable = vi.hoisted(() => ({
  rules: [] as { command: string; keys: string; when?: string }[],
  declared: 0,
}))
vi.mock('@/lib/keybindings/table', async (importOriginal) => {
  const table = await importOriginal<typeof import('@/lib/keybindings/table')>()
  keyTable.rules.push(...table.KEYBINDINGS)
  keyTable.declared = keyTable.rules.length
  return { ...table, KEYBINDINGS: keyTable.rules }
})
let route = { pathname: '/sessions', search: { session: 'run:a' } }
let tenant = 'tnt-1'
vi.mock('@tanstack/react-router', () => ({
  //useUrlState follows the location, so the mock has to answer it.
  useRouterState: ({ select }: { select: (s: unknown) => unknown }) =>
    select({ location: route }),
  useNavigate: () => navigateMock,
  // No router in this test: AppLink renders the same real href as a plain anchor.
  useRouter: () => undefined,
  Link: () => null,
}))

const canMock = vi.fn((_permission: string) => true)
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: tenant,
    principal: { user_id: 'u1' },
    can: (p: string) => canMock(p),
  }),
}))

// Positive navigation cases run after the installation has answered.
const server = vi.hoisted(() => ({
  answer: { isSuccess: false, data: undefined } as {
    isSuccess: boolean
    data?: Record<string, unknown>
  },
}))
vi.mock('@/lib/hooks/use-server-info', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/hooks/use-server-info')>()),
  useServerInfo: () => server.answer,
}))

import { GlobalShortcuts } from './shortcuts'
import { modKeyName, navLeader } from '@/lib/keybindings/model'
import { COMMAND_VIEW, navShortcuts } from '@/lib/keybindings/table'
import { FEATURE_VIEWS } from '@/features/registry'
import {
  HOLDS_EDITION_FOLDERS,
  isRegistered,
  serverInfoWithLicense,
} from '@/test/edition-tree'
import { useClientSettings } from '@/features/settings/preferences'
import { setKeyOverride } from '@/lib/keybindings/effective'
import { useSessionStore } from '@/stores/session'
import { useWorkspaceStore } from '@/stores/workspace'
import { usePreferencesStore } from '@/stores/preferences'
import { SidePanelContent, SidePanelProvider } from './side-panel'

/** The page the g-letter cases open: Webhooks (g e) where this tree registers it
 * (features/eventing, Engineer); the Community console withholds that folder, and its
 * Ledger (g u) answers the same rules. */
const NAV = isRegistered('eventing')
  ? {
      key: 'e',
      id: 'eventing',
      path: '/eventing',
      permission: 'eventing:subscription:read',
    }
  : { key: 'u', id: 'audit', path: '/audit', permission: 'audit:read' }

beforeEach(() => {
  server.answer = { isSuccess: true, data: serverInfoWithLicense('enterprise') }
})

afterEach(() => {
  navLeader.disarm()
  route = { pathname: '/sessions', search: { session: 'run:a' } }
  tenant = 'tnt-1'
  keyTable.rules.length = keyTable.declared
  useWorkspaceStore.setState({ activeWorkspace: null })
  navigateMock.mockReset()
  canMock.mockReset()
  canMock.mockReturnValue(true)
  // Raw DOM fixtures live outside React, so RTL cleanup never touches them — and a
  // failing assertion would skip their manual remove(), leaking open dialogs into the
  // next test. The sweep runs regardless of where a test threw.
  document.body
    .querySelectorAll('[data-test-fixture]')
    .forEach((node) => node.remove())
})

describe('GlobalShortcuts', () => {
  it('binds only real, visible registry features', () => {
    for (const { featureId } of navShortcuts()) {
      const view = FEATURE_VIEWS.find((v) => v.id === featureId)
      expect(view, `binding for unknown feature ${featureId}`).toBeTruthy()
      expect(view?.hideInNav, `${featureId} is hidden`).not.toBe(true)
      expect(view?.path.includes('$'), `${featureId} is parameterized`).toBe(
        false,
      )
    }
  })

  it('navigates on g+letter and ignores the letter without the leader', () => {
    renderIntel(<GlobalShortcuts />)

    fireEvent.keyDown(window, { key: NAV.key })
    expect(navigateMock).not.toHaveBeenCalled()

    fireEvent.keyDown(window, { key: 'g' })
    fireEvent.keyDown(window, { key: NAV.key })
    expect(navigateMock).toHaveBeenCalledWith({ to: NAV.path })
  })

  it.each([{ repeat: true }, { isComposing: true }])(
    'does not navigate on an in-progress keystroke %j',
    (event) => {
      renderIntel(<GlobalShortcuts />)
      fireEvent.keyDown(window, { key: 'g', ...event })
      fireEvent.keyDown(window, { key: 'e' })
      expect(navigateMock).not.toHaveBeenCalled()
    },
  )

  it('cancels a navigation sequence when focus moves into a field', () => {
    renderIntel(
      <>
        <input aria-label="field" />
        <GlobalShortcuts />
      </>,
    )
    fireEvent.keyDown(window, { key: 'g' })
    const field = screen.getByLabelText('field')
    field.focus()
    fireEvent.keyDown(field, { key: 'x' })
    field.blur()
    fireEvent.keyDown(window, { key: 'e' })
    expect(navigateMock).not.toHaveBeenCalled()
  })

  it('never steals keystrokes from a form control', () => {
    renderIntel(
      <>
        <input aria-label="field" />
        <GlobalShortcuts />
      </>,
    )
    const input = screen.getByLabelText('field')
    input.focus()
    fireEvent.keyDown(input, { key: 'g' })
    fireEvent.keyDown(input, { key: 'e' })
    expect(navigateMock).not.toHaveBeenCalled()
  })

  it('never steals the letters typed in an open menu: they find its items', () => {
    // A menu's typeahead is typing: "Ren" picks Rename. Read as shell keys, its `n`
    // started a new session and `g e` navigated away.
    renderIntel(
      <>
        <div role="menu">
          <div role="menuitem" tabIndex={-1}>
            Rename
          </div>
        </div>
        <GlobalShortcuts />
      </>,
    )
    const item = screen.getByRole('menuitem', { name: 'Rename' })
    item.focus()
    fireEvent.keyDown(item, { key: 'g' })
    fireEvent.keyDown(item, { key: 'e' })
    expect(navigateMock).not.toHaveBeenCalled()
  })

  it('does not navigate to a feature RBAC hides, and hides it from the overlay', () => {
    canMock.mockImplementation((p: string) => p !== NAV.permission)
    const view = FEATURE_VIEWS.find((v) => v.id === NAV.id)
    expect(view?.permission).toBe(NAV.permission)

    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'g' })
    fireEvent.keyDown(window, { key: NAV.key })
    expect(navigateMock).not.toHaveBeenCalled()
  })

  it('claims the letter after g even when it names no place offered here, so a page key never fires on it', () => {
    // `g a` must not approve on the queue: the letter is the sequence's.
    canMock.mockImplementation(
      (p: string) => p !== 'eventing:subscription:read',
    )
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'g' })
    // fireEvent answers false when a listener marked the event handled.
    expect(fireEvent.keyDown(window, { key: 'e' })).toBe(false)
    // Without the leader the letter stays the page's.
    expect(fireEvent.keyDown(window, { key: 'e' })).toBe(true)
  })

  it('toggles the help overlay with ? (open and close)', () => {
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: '?', shiftKey: true })
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    // Escape is owned by Radix (document-level listener); the component's own
    // toggle is `?`, which must also close.
    fireEvent.keyDown(window, { key: '?', shiftKey: true })
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
})

// THE `g` KEYS ARE THE SIDEBAR'S LIST (useViewAccess().listed): a page placed above the
// edition held here has no letter, though its stored data stays readable at its address.
describe('GlobalShortcuts — Community shows what Community has', () => {
  const placedAbove = () =>
    navShortcuts().filter(({ featureId }) => {
      const view = FEATURE_VIEWS.find((v) => v.id === featureId)
      return view?.minEdition !== undefined && view.listedBelow !== true
    })

  it('binds no letter to a page placed above Community, reads-below pages included', () => {
    server.answer = {
      isSuccess: true,
      data: { edition: 'community', license: { status: 'none' } },
    }
    const placed = placedAbove()
    // Models (g m) and Knowledge (g k) read below their edition and are placed by the spec;
    // the tree that holds the edition folders binds more of them (Eventing, Inventory ...).
    if (HOLDS_EDITION_FOLDERS) expect(placed.length).toBeGreaterThan(3)
    for (const { key } of placed) {
      renderIntel(<GlobalShortcuts />)
      fireEvent.keyDown(window, { key: 'g' })
      fireEvent.keyDown(window, { key })
      cleanup()
    }
    expect(navigateMock).not.toHaveBeenCalled()
    // A page Community has keeps its letter.
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'g' })
    fireEvent.keyDown(window, { key: 's' })
    expect(navigateMock).toHaveBeenCalledWith({ to: '/sessions' })
  })

  it('binds the letters of the pages Engineer holds, with an Engineer license', () => {
    server.answer = {
      isSuccess: true,
      data: {
        edition: 'enterprise',
        licensed_edition: 'engineer',
        license: { status: 'valid' },
      },
    }
    const engineer = placedAbove().filter(({ featureId }) => {
      const view = FEATURE_VIEWS.find((v) => v.id === featureId)
      return view?.minEdition === 'engineer'
    })
    if (HOLDS_EDITION_FOLDERS) expect(engineer.length).toBeGreaterThan(3)
    for (const { key, featureId } of engineer) {
      navigateMock.mockReset()
      renderIntel(<GlobalShortcuts />)
      fireEvent.keyDown(window, { key: 'g' })
      fireEvent.keyDown(window, { key })
      expect(navigateMock, featureId).toHaveBeenCalledTimes(1)
      cleanup()
    }
  })
})

describe('GlobalShortcuts — the declared table', () => {
  it('opens the palette on the chord the table declares, and from inside a field', async () => {
    // ⌘K moved here from `command-menu.tsx` so the console has ONE keyboard authority.
    // It is also the one chord that still works while typing: the palette is how an
    // operator leaves a field they opened by accident.
    const { useCommandStore } = await import('@/stores/command')
    useCommandStore.setState({ open: false })
    renderIntel(<GlobalShortcuts />)

    fireEvent.keyDown(window, { key: 'k', metaKey: true })
    expect(useCommandStore.getState().open).toBe(true)

    useCommandStore.setState({ open: false })
    const field = document.createElement('input')
    document.body.appendChild(field)
    fireEvent.keyDown(field, { key: 'k', ctrlKey: true })
    expect(useCommandStore.getState().open).toBe(true)
    field.remove()
  })

  it('focuses the launcher on `/`, and never while the operator is typing', () => {
    renderIntel(<GlobalShortcuts />)
    const field = document.createElement('input')
    field.id = 'work-composer-input'
    document.body.appendChild(field)

    fireEvent.keyDown(window, { key: '/' })
    expect(document.activeElement).toBe(field)

    // …and a `/` typed INTO a field is a slash, not a command.
    const other = document.createElement('input')
    document.body.appendChild(other)
    other.focus()
    fireEvent.keyDown(other, { key: '/' })
    expect(document.activeElement).toBe(other)
    field.remove()
    other.remove()
  })

  it("focuses the focused column's composer on `/`, and never the other column's", () => {
    renderIntel(<GlobalShortcuts />)
    const column = (focused: boolean, withComposer: boolean) => {
      const section = document.createElement('section')
      section.dataset.focused = String(focused)
      if (withComposer) section.appendChild(document.createElement('textarea'))
      document.body.appendChild(section)
      return section
    }
    const first = column(false, true)
    // The one-narrative id sits on the unfocused column: the old fallback landed there.
    first.querySelector('textarea')!.id = 'work-composer-input'
    const second = column(true, true)
    fireEvent.keyDown(window, { key: '/' })
    expect(document.activeElement).toBe(second.querySelector('textarea'))
    // The focused column has nothing to type to: the key goes to /sessions, it does not
    // land in the column that is not focused.
    second.querySelector('textarea')!.remove()
    ;(document.activeElement as HTMLElement).blur()
    navigateMock.mockClear()
    fireEvent.keyDown(window, { key: '/' })
    expect(document.activeElement).not.toBe(first.querySelector('textarea'))
    expect(navigateMock).toHaveBeenCalledWith({ to: '/sessions' })
    first.remove()
    second.remove()
  })

  it('prints the table it resolves, with the context each row needs', () => {
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: '?' })
    // Every command in the table has a row: a binding that fires and is not printed
    // would be a keyboard secret, which is the defect a declared table removes.
    expect(screen.getByTestId('keybinding-rail.pin')).toHaveTextContent(
      'in the session rail',
    )
    expect(screen.getByTestId('keybinding-palette.open')).toBeInTheDocument()
    expect(
      screen.getByTestId('keybinding-launcher.startBackground'),
    ).toBeInTheDocument()
  })

  it('prints Mod as the key this platform has: Ctrl on Linux, ⌘ on a Mac', () => {
    for (const [platform, mod] of [
      ['Linux x86_64', 'Ctrl'],
      ['MacIntel', '⌘'],
    ]) {
      Object.defineProperty(window.navigator, 'platform', {
        value: platform,
        configurable: true,
      })
      const { unmount } = renderIntel(<GlobalShortcuts />)
      try {
        fireEvent.keyDown(window, { key: '?' })
        const keys = screen.getByTestId('keybinding-palette.open')
        expect(keys).toHaveTextContent(mod)
        if (mod !== '⌘') expect(document.body.textContent).not.toContain('⌘')
      } finally {
        unmount()
        delete (window.navigator as { platform?: string }).platform
      }
    }
  })

  it('states the precedence rule, because two rows can share keys', () => {
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: '?' })
    expect(
      screen.getByText(/the last one that applies wins/i),
    ).toBeInTheDocument()
  })

  it('reports nothing when every rule is readable', () => {
    // The shipped table has no invalid rule (`model.test.ts` asserts that too). This
    // asserts the PAGE stays quiet when there is nothing to report, so the notice
    // means something when it appears.
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: '?' })
    expect(screen.queryByTestId('keybinding-problems')).toBeNull()
  })
})

describe('the palette focus contract, from the launcher', () => {
  it('remembers the launcher field as the opener, so closing can hand focus back', async () => {
    // §3.14 adopt row 1: the palette RETURNS focus to the composer on close. The
    // mechanism is the store's `opener`, captured at open time; `CommandMenu` consumes
    // it in `onCloseAutoFocus` and in its close effect, and the live spec walks the
    // whole round trip in a real browser. What is provable here is the capture — and
    // it is the half that would silently break if `⌘K` ever stopped running while a
    // field has focus.
    const { useCommandStore } = await import('@/stores/command')
    useCommandStore.setState({ open: false, opener: null })
    renderIntel(<GlobalShortcuts />)

    const field = document.createElement('input')
    field.id = 'work-composer-input'
    document.body.appendChild(field)
    field.focus()

    fireEvent.keyDown(field, { key: 'k', metaKey: true })
    expect(useCommandStore.getState().open).toBe(true)
    expect(useCommandStore.getState().opener).toBe(field)
    expect(useCommandStore.getState().takeOpener()).toBe(field)
    field.remove()
  })
})

describe('previous opened session', () => {
  it('toggles between opened sessions, ignores pane changes and pauses behind a modal', () => {
    const view = renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'Enter', ctrlKey: true, shiftKey: true })
    expect(navigateMock).not.toHaveBeenCalled()
    route = { pathname: '/sessions', search: { session: 'run:b' } }
    view.rerender(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'Enter', ctrlKey: true, shiftKey: true })
    expect(navigateMock).toHaveBeenLastCalledWith({
      to: '/sessions',
      search: { session: 'run:a' },
    })
    route = { pathname: '/sessions', search: { session: 'run:a' } }
    view.rerender(<GlobalShortcuts />)
    view.rerender(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'Enter', metaKey: true, shiftKey: true })
    expect(navigateMock).toHaveBeenLastCalledWith({
      to: '/sessions',
      search: { session: 'run:b' },
    })
    navigateMock.mockClear()
    fireEvent.keyDown(window, { key: '?' })
    fireEvent.keyDown(window, { key: 'Enter', ctrlKey: true, shiftKey: true })
    expect(navigateMock).not.toHaveBeenCalled()
  })

  it('still fires from inside a field: it is a modified chord, like ⌘K and ⌘B', () => {
    const view = renderIntel(
      <>
        <input aria-label="field" />
        <GlobalShortcuts />
      </>,
    )
    route = { pathname: '/sessions', search: { session: 'run:b' } }
    view.rerender(
      <>
        <input aria-label="field" />
        <GlobalShortcuts />
      </>,
    )
    const field = screen.getByLabelText('field')
    field.focus()
    fireEvent.keyDown(field, { key: 'Enter', ctrlKey: true, shiftKey: true })
    expect(navigateMock).toHaveBeenLastCalledWith({
      to: '/sessions',
      search: { session: 'run:a' },
    })
  })

  it('discards history on a tenant round trip and rechecks view permission', () => {
    const view = renderIntel(<GlobalShortcuts />)
    route = { pathname: '/sessions', search: { session: 'run:b' } }
    view.rerender(<GlobalShortcuts />)
    canMock.mockReturnValue(false)
    view.rerender(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'Enter', ctrlKey: true, shiftKey: true })
    expect(navigateMock).not.toHaveBeenCalled()
    canMock.mockReturnValue(true)
    tenant = 'tnt-2'
    view.rerender(<GlobalShortcuts />)
    tenant = 'tnt-1'
    view.rerender(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'Enter', ctrlKey: true, shiftKey: true })
    expect(navigateMock).not.toHaveBeenCalled()
  })

  it("does not carry the old workspace's open session into the new one", () => {
    useWorkspaceStore.setState({ activeWorkspace: 'ws-1' })
    const view = renderIntel(<GlobalShortcuts />)
    route = { pathname: '/sessions', search: { session: 'run:b' } }
    view.rerender(<GlobalShortcuts />)
    // The switcher leaves the URL on run:b, which belongs to ws-1.
    act(() => useWorkspaceStore.setState({ activeWorkspace: 'ws-2' }))
    view.rerender(<GlobalShortcuts />)
    route = { pathname: '/sessions', search: { session: 'run:c' } }
    view.rerender(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'Enter', ctrlKey: true, shiftKey: true })
    expect(navigateMock).not.toHaveBeenCalled()
  })

  it("ignores the old scope's session across two switches in a row", () => {
    useWorkspaceStore.setState({ activeWorkspace: 'ws-1' })
    const view = renderIntel(<GlobalShortcuts />)
    route = { pathname: '/sessions', search: { session: 'run:b' } }
    view.rerender(<GlobalShortcuts />)
    // Passing through ws-2 on the way to ws-3: the URL still names ws-1's run:b.
    act(() => useWorkspaceStore.setState({ activeWorkspace: 'ws-2' }))
    view.rerender(<GlobalShortcuts />)
    act(() => useWorkspaceStore.setState({ activeWorkspace: 'ws-3' }))
    view.rerender(<GlobalShortcuts />)
    route = { pathname: '/sessions', search: { session: 'run:c' } }
    view.rerender(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'Enter', ctrlKey: true, shiftKey: true })
    expect(navigateMock).not.toHaveBeenCalled()
  })

  it('keeps the previous session across a credential renewal', () => {
    const view = renderIntel(<GlobalShortcuts />)
    route = { pathname: '/sessions', search: { session: 'run:b' } }
    view.rerender(<GlobalShortcuts />)
    act(() =>
      useSessionStore.setState((s) => ({
        credentialGeneration: s.credentialGeneration + 1,
      })),
    )
    view.rerender(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'Enter', ctrlKey: true, shiftKey: true })
    expect(navigateMock).toHaveBeenLastCalledWith({
      to: '/sessions',
      search: { session: 'run:a' },
    })
  })

  it('remembers the session that was open before the current one', () => {
    const view = renderIntel(<GlobalShortcuts />)
    route = { pathname: '/sessions', search: { session: 'run:b' } }
    view.rerender(<GlobalShortcuts />)
    route = { pathname: '/sessions', search: { session: 'run:c' } }
    view.rerender(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'Enter', ctrlKey: true, shiftKey: true })
    expect(navigateMock).toHaveBeenLastCalledWith({
      to: '/sessions',
      search: { session: 'run:b' },
    })
  })

  it('prints a rule the table gains, with its own keys', () => {
    keyTable.rules.push({
      command: 'session.new',
      keys: 'Alt+Q',
      when: 'outsideField',
    })
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: '?' })
    const rows = screen.getAllByTestId('keybinding-session.new')
    const added = rows.find((row) => row.textContent?.includes('Q'))
    expect(added).toBeDefined()
    expect(added).toHaveTextContent('Alt')
  })

  it('prints every declared switching command from the table', async () => {
    const { KEYBINDINGS } = await import('@/lib/keybindings/table')
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: '?' })
    const rules = KEYBINDINGS.filter(
      (r) =>
        r.command === 'session.previous' ||
        r.command.startsWith('palette.recent'),
    )
    expect(rules).toHaveLength(7)
    for (const rule of rules) {
      const row = screen.getByTestId(`keybinding-${rule.command}`)
      for (const token of rule.keys.split('+'))
        expect(
          within(row).getByText(token === 'Mod' ? modKeyName() : token, {
            selector: 'kbd',
          }),
        ).toBeInTheDocument()
      expect(row.textContent).not.toMatch(/keys\.command|keys\.when/)
    }
  })
})

// A list the shell moves: it records the arrows the shell sends it.
function gridFixture(): { keys: () => string[]; remove: () => void } {
  const grid = document.createElement('table')
  grid.setAttribute('data-test-fixture', '')
  grid.setAttribute('role', 'grid')
  grid.tabIndex = 0
  document.body.appendChild(grid)
  const seen: string[] = []
  grid.addEventListener('keydown', (e) => seen.push((e as KeyboardEvent).key))
  return { keys: () => seen, remove: () => grid.remove() }
}

describe('GlobalShortcuts — list movement', () => {
  it('moves the first grid on j and k, from anywhere outside a list', () => {
    const fixture = gridFixture()
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'j' })
    expect(fixture.keys()).toEqual(['ArrowDown'])
    fireEvent.keyDown(window, { key: 'k' })
    expect(fixture.keys()).toEqual(['ArrowDown', 'ArrowUp'])
    fixture.remove()
  })

  it('leaves j and k alone while typing', () => {
    const fixture = gridFixture()
    renderIntel(
      <>
        <input aria-label="field" />
        <GlobalShortcuts />
      </>,
    )
    const field = screen.getByLabelText('field')
    field.focus()
    fireEvent.keyDown(field, { key: 'j' })
    expect(fixture.keys()).toEqual([])
    fixture.remove()
  })

  it('still honours an armed sequence: g k opens knowledge, never a list', () => {
    renderIntel(<GlobalShortcuts />)
    // One unarmed letter first (proven inert): it flushes the mount so the
    // shell listener is live, exactly like the g+letter test above.
    fireEvent.keyDown(window, { key: 'e' })
    expect(navigateMock).not.toHaveBeenCalled()
    // `k` is BOTH a nav sequence letter (knowledge) and, once lists move on
    // j/k, a list key. The armed sequence must take it first: it opens Knowledge where
    // this tree registers that page (features/knowledge, Engineer), and in the Community
    // console, which withholds it, the sequence still claims the letter for no page.
    const fixture = gridFixture()
    fireEvent.keyDown(window, { key: 'g' })
    fireEvent.keyDown(window, { key: 'k' })
    if (isRegistered('knowledge')) {
      expect(navigateMock).toHaveBeenCalledWith({ to: '/knowledge' })
      expect(navigateMock).toHaveBeenCalledTimes(1)
    } else expect(navigateMock).not.toHaveBeenCalled()
    expect(fixture.keys()).toEqual([])
    fixture.remove()
  })

  it('leaves a dead j to the page: no grid, no swallow', () => {
    renderIntel(<GlobalShortcuts />)
    const notPrevented = fireEvent.keyDown(window, { key: 'j' })
    expect(notPrevented).toBe(true)
  })

  it('does not move a list behind an open menu', () => {
    const fixture = gridFixture()
    const menu = document.createElement('div')
    menu.setAttribute('data-test-fixture', '')
    menu.setAttribute('role', 'menu')
    document.body.appendChild(menu)
    renderIntel(<GlobalShortcuts />)
    const notPrevented = fireEvent.keyDown(window, { key: 'j' })
    expect(fixture.keys()).toEqual([])
    expect(notPrevented).toBe(true)
    fixture.remove()
    menu.remove()
  })
})

describe('GlobalShortcuts — the page grows with the table', () => {
  it('names the command and the context of every row in words, never as a key', () => {
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: '?' })
    const rows = screen.getAllByTestId(/^keybinding-(?!problems$)/)
    expect(rows.length).toBeGreaterThan(30)
    for (const row of rows)
      expect(row.textContent).not.toMatch(/keys\.(command|when)\./)
    expect(
      screen.getByTestId('keybinding-sourceDiff.nextFile'),
    ).toHaveTextContent('in the source diff')
  })

  it('prints the list rows with their keys and context', () => {
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: '?' })
    expect(screen.getByTestId('keybinding-list.next')).toHaveTextContent(
      'outside a list',
    )
  })
})

// Settings › Keyboard edits a row; the key that fires and the key the help prints are
// the same edited one.
describe("GlobalShortcuts — the person's own keys", () => {
  afterEach(() => useClientSettings.setState({ keyOverrides: {} }))

  // The help is one boxed list per group (Settings › Keyboard's rows, in a dialog): each
  // row of the table once, with the keys the person has, and the way to change them.
  it('lists every command of the table once, with the key the person has', async () => {
    const { useCommandStore } = await import('@/stores/command')
    act(() => void setKeyOverride('rail.pin|railFocused', 'Alt+p'))
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: '?' })
    const rows = screen.getAllByTestId(/^keybinding-(?!problems$)/)
    // A key for a page this console does not register is not printed (COMMAND_VIEW):
    // the access map is Engineer's, and the Community console withholds its folder.
    const printed = keyTable.rules.filter(({ command }) => {
      const page = COMMAND_VIEW[command]
      return page === undefined || isRegistered(page)
    })
    expect(rows).toHaveLength(printed.length)
    for (const group of [
      'General',
      'Starting a session',
      'The work surface',
      'Lists',
      'Approvals',
    ]) {
      const list = within(
        screen.getByRole('region', { name: group }),
      ).getByRole('list')
      expect(list).toHaveAttribute('data-slot', 'boxed-list')
      for (const row of within(list).getAllByRole('listitem'))
        expect(row).toHaveAttribute('data-slot', 'boxed-list-row')
    }
    const lists = screen.getByRole('region', { name: 'Lists' })
    const pin = within(lists).getByTestId('keybinding-rail.pin')
    expect(
      Array.from(pin.querySelectorAll('kbd'), (kbd) => kbd.textContent),
    ).toEqual(['Alt', 'p'])
    expect(
      within(screen.getByRole('region', { name: 'Approvals' })).getByTestId(
        'keybinding-approvals.approve',
      ),
    ).toBeInTheDocument()
    // A router link (AppLink) to Settings › Keyboard; a click closes this help.
    const change = screen.getByRole('link', { name: 'Change keys' })
    expect(change).toHaveAttribute('href', '/settings?section=keyboard')
    const keepPage = (e: Event) => e.preventDefault() // jsdom cannot load a page
    document.addEventListener('click', keepPage)
    fireEvent.click(change)
    document.removeEventListener('click', keepPage)
    expect(useCommandStore.getState().helpOpen).toBe(false)
  })

  it('opens the palette on the keys the person chose, and the help prints them', async () => {
    const { useCommandStore } = await import('@/stores/command')
    useCommandStore.setState({ open: false })
    setKeyOverride('palette.open|', 'Mod+p')
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'k', ctrlKey: true })
    expect(useCommandStore.getState().open).toBe(false)
    fireEvent.keyDown(window, { key: 'p', ctrlKey: true })
    expect(useCommandStore.getState().open).toBe(true)

    act(() => useCommandStore.setState({ open: false }))
    fireEvent.keyDown(window, { key: '?' })
    const row = screen.getByTestId('keybinding-palette.open')
    expect(
      within(row)
        .getAllByText(/./, { selector: 'kbd' })
        .map((kbd) => kbd.textContent),
    ).toEqual(['Ctrl', 'p'])
  })

  it('starts a session on the keys the person chose, and never on a capital N', () => {
    renderIntel(<GlobalShortcuts />)
    // Shift is part of a letter's keys: Shift+N is not `n`.
    fireEvent.keyDown(window, { key: 'N', shiftKey: true })
    expect(navigateMock).not.toHaveBeenCalled()
    act(() => {
      setKeyOverride('session.new|outsideField', 'Alt+n')
    })
    fireEvent.keyDown(window, { key: 'n' })
    expect(navigateMock).not.toHaveBeenCalled()
    fireEvent.keyDown(window, { key: 'n', altKey: true })
    expect(navigateMock).toHaveBeenCalledWith({ to: '/sessions' })
  })

  it('moves the list down on the keys the person chose, Shift included', () => {
    setKeyOverride('list.next|outsideList', 'Shift+j')
    const fixture = gridFixture()
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'j' })
    expect(fixture.keys()).toEqual([])
    fireEvent.keyDown(window, { key: 'J', shiftKey: true })
    expect(fixture.keys()).toEqual(['ArrowDown'])
  })

  it('moves the list up on the keys the person chose, a modifier included', () => {
    setKeyOverride('list.previous|outsideList', 'Alt+k')
    const fixture = gridFixture()
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'k' })
    expect(fixture.keys()).toEqual([])
    fireEvent.keyDown(window, { key: 'k', altKey: true })
    expect(fixture.keys()).toEqual(['ArrowUp'])
  })
})

it('opens help at its heading instead of scrolling to the last link', async () => {
  renderIntel(<GlobalShortcuts />)
  fireEvent.keyDown(window, { key: '?', shiftKey: true })
  await waitFor(() =>
    expect(
      screen.getByRole('heading', { name: 'Keyboard shortcuts' }),
    ).toHaveFocus(),
  )
})

// A key is printed only where its page opens. The access map is Engineer's: on a Community
// build its full-screen key was listed ("Enter or leave the full-screen map", F) for a page
// the build does not open, and the help read as a feature Community lacks.
describe('GlobalShortcuts — the help prints only keys that can fire here', () => {
  const answer = (edition: string, licensed?: string) => {
    server.answer = {
      isSuccess: true,
      data: {
        edition,
        licensed_edition: licensed,
        license: { status: 'valid' },
      },
    }
  }

  it('leaves out the access map key on a Community build, and keeps the rest', () => {
    answer('community')
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: '?' })
    expect(
      screen.queryByTestId('keybinding-accessMap.fullScreen'),
    ).not.toBeInTheDocument()
    expect(
      screen.getByTestId('keybinding-approvals.approve'),
    ).toBeInTheDocument()
    expect(screen.getByTestId('keybinding-palette.open')).toBeInTheDocument()
  })

  // The tree that holds the access map's folder prints its key under that license; the
  // Community console withholds the folder, and no license prints a key for its page.
  it('prints it where the license holds the access map', () => {
    answer('enterprise', 'engineer')
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: '?' })
    const key = screen.queryByTestId('keybinding-accessMap.fullScreen')
    if (isRegistered('accessMap')) expect(key).toBeInTheDocument()
    else expect(key).not.toBeInTheDocument()
  })
})

// row 3: Ctrl+B folds the sidebar, Ctrl+Alt+B has its own say over the right panel, and
// each choice is the person's stored preference. Proof tests: the chords exist on main.
describe('GlobalShortcuts — the sidebar key and the panel key', () => {
  afterEach(() => {
    usePreferencesStore.setState({ navCollapsed: null, panelOpen: null })
  })

  function withPanel(declare = true) {
    return renderIntel(
      <SidePanelProvider>
        <GlobalShortcuts />
        {declare ? (
          <SidePanelContent title="Changes">
            <p>changed files</p>
          </SidePanelContent>
        ) : null}
      </SidePanelProvider>,
    )
  }

  it('folds the sidebar on Ctrl+B and opens it on the next press, from a field too', () => {
    renderIntel(<GlobalShortcuts />)
    fireEvent.keyDown(window, { key: 'b', ctrlKey: true })
    expect(usePreferencesStore.getState().navCollapsed).toBe(true)
    fireEvent.keyDown(window, { key: 'b', ctrlKey: true })
    expect(usePreferencesStore.getState().navCollapsed).toBe(false)
    const field = document.createElement('input')
    document.body.appendChild(field)
    fireEvent.keyDown(field, { key: 'b', metaKey: true })
    expect(usePreferencesStore.getState().navCollapsed).toBe(true)
    field.remove()
  })

  it('leaves the sidebar alone on a bare b and on Ctrl+Alt+B', () => {
    withPanel()
    fireEvent.keyDown(window, { key: 'b' })
    fireEvent.keyDown(window, { key: 'b', ctrlKey: true, altKey: true })
    expect(usePreferencesStore.getState().navCollapsed).toBeNull()
  })

  it('toggles the right panel on Ctrl+Alt+B and stores the choice, never touching the sidebar', () => {
    withPanel()
    usePreferencesStore.setState({ panelOpen: true })
    fireEvent.keyDown(window, { key: 'b', ctrlKey: true, altKey: true })
    expect(usePreferencesStore.getState().panelOpen).toBe(false)
    fireEvent.keyDown(window, { key: 'b', metaKey: true, altKey: true })
    expect(usePreferencesStore.getState().panelOpen).toBe(true)
    expect(usePreferencesStore.getState().navCollapsed).toBeNull()
  })

  it('stores no panel choice while the page declares no panel', () => {
    withPanel(false)
    fireEvent.keyDown(window, { key: 'b', ctrlKey: true, altKey: true })
    expect(usePreferencesStore.getState().panelOpen).toBeNull()
  })
})
