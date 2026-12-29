// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// E4a — the ⌘K palette must honour hideInNav: a hidden view is deep-link-only
// with a parameterized path (e.g. /session-viewer/$id), and offering it would
// navigate to the LITERAL "$id" segment (a 404). The anti-regression assertion is
// structural: no palette entry may target a path containing a "$" placeholder.
// Adds the federated search section (GET /v1/search) and per-item
// descriptions; both are covered below.
import { FEATURE_EXTENSIONS } from '@/features/extensions'
import { QueryClient } from '@tanstack/react-query'
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient, renderIntel } from '@/test/intel'

const business = FEATURE_EXTENSIONS.some((view) => view.id === 'finops')
const navigateMock = vi.fn()
vi.mock('@tanstack/react-router', () => ({
  //useUrlState follows the location, so the mock has to answer it.
  useRouterState: () => '',
  useNavigate: () => navigateMock,
}))

// Superadmin-shaped: every permission granted, so ONLY hideInNav can filter. The
// tenant is mutable because the federated search is TENANT-SCOPED: with none
// selected the engine can only answer 400 "tenant required", so the palette must not
// ask — see the last test in this file.
const authState = vi.hoisted(() => ({
  activeTenant: 'tnt-1' as string | null,
  // Mutable, and an honest predicate rather than a constant: the palette-action cases
  // below hand it a principal who holds the three READ permissions and not the writes,
  // which is the exact principal the affordance defect was measured on.
  can: (_permission: string): boolean => true,
  logout: vi.fn(),
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))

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

const searchConsoleMock = vi.fn()
vi.mock('@/lib/api/search', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/search')>()
  return {
    ...actual,
    searchConsole: (q: string) => searchConsoleMock(q),
  }
})

import { CommandMenu } from './command-menu'
import { CONSOLE_ENTRIES, PLACED_MODULES } from '@/features/module-spec.gen'
import { FEATURE_VIEWS } from '@/features/registry'
import { queryKeys } from '@/lib/api/query'
import {
  HOLDS_EDITION_FOLDERS,
  isRegistered,
  serverInfoWithLicense,
} from '@/test/edition-tree'
import { useCommandStore } from '@/stores/command'
import { useModulesStore } from '@/stores/modules'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { useWorkspaceStore } from '@/stores/workspace'

/** The three page permissions, which is all a reader of these pages holds. */
const READS = [
  'eventing:subscription:read',
  'notify:route:read',
  'orchestration:graph:read',
]
/** The permissions the ENGINE requires for the writes the palette's verbs open (the three
 * creation verbs, Stop all agents and Invite people). */
const WRITES = [
  'eventing:subscription:write',
  'notify:route:write',
  'orchestration:schedule:write',
  'governance:killswitch:admin',
  'membership:write',
]

/** A principal holding exactly `permissions`, and the navigation authority for the rest of
 *  the console (so these cases measure the ACTION filter, not an empty palette). */
function holding(permissions: string[]) {
  const held = new Set(permissions)
  authState.can = (permission: string) =>
    held.has(permission) || !isPaletteActionPermission(permission)
}
const isPaletteActionPermission = (permission: string) =>
  READS.includes(permission) || WRITES.includes(permission)

/**
 * A client that has observed a principal — i.e. an ESTABLISHED capability context.
 *
 * Built here rather than with `createTestQueryClient()` for one measured reason: that
 * helper sets `gcTime: 0`, and a `setQueryData` entry with no observer and no gc time is
 * collected on the next tick. The principal then vanishes between the render and the
 * click, and the case would pass for the wrong reason — as "no context", not as "no
 * permission".
 */
function establishedClient() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData(queryKeys.whoami, {
    kind: 'user',
    user_id: 'u-1',
    actor: 'u-1',
    display_name: 'Ada',
    superadmin: false,
    grants: [],
  })
  return qc
}

/** Open the palette on a query client whose identity is (or is not) established. */
function openPalette(qc = establishedClient()) {
  useCommandStore.getState().setOpen(true)
  renderIntel(<CommandMenu />, { queryClient: qc })
  return qc
}

const optionValues = () =>
  screen.getAllByRole('option').map((o) => o.getAttribute('data-value') ?? '')

// THE EXAMPLES THESE CASES TAKE come from the console this tree builds. The tree that
// holds the edition folders takes them from pages of Engineer folders (Alerting,
// Webhooks, Models, Usage); the Community console withholds those folders and registers
// none of their pages, so its run holds the same rules on pages it ships. The cases
// whose subject is a verb of those folders live with them
// (command-menu.creation-verbs.test.tsx).

/** The verb the selection cases choose, and the word that finds it: New alert route,
 * the verb the affordance defect was measured on, or Invite people (People), whose page
 * read (user:read) buys no write (membership:write). */
const VERB = isRegistered('alerting')
  ? {
      query: 'new',
      label: 'New alert route',
      name: /New alert route/,
      featureId: 'alerting',
      action: 'createRoute',
      path: '/alerting',
    }
  : {
      query: 'invite',
      label: 'Invite people',
      name: /Invite people/,
      featureId: 'identity',
      action: 'invite',
      path: '/identity',
    }
/** A page the no-tenant case opens: navigation needs no tenant. */
const PAGE = isRegistered('alerting')
  ? { query: 'alert', name: /Alerting/i, path: '/alerting' }
  : { query: 'backups', name: /Backups/i, path: '/backups' }
/** The data search hit the search cases open, and where it lands: an event
 * subscription opens Webhooks, a policy opens Permissions. */
const HIT = isRegistered('eventing')
  ? { kind: 'eventing.subscription', to: '/eventing' }
  : { kind: 'governance.policy', to: '/permissions' }
/** The ranking case: an exact label, a page the same word also finds, and the place
 * beside the first. Models and model operations are Engineer's; the identity inventory
 * (Security) and Identity are every console's. */
const RANKED = isRegistered('models')
  ? { query: 'models', first: 'models', also: 'modelOps', place: 'Tools' }
  : {
      query: 'identities',
      first: 'identities',
      also: 'identity',
      place: 'Security',
    }
/** A page the retired Oversight area held, and its place: Usage, or the Ledger, which
 * leads Audit. */
const OVERSIGHT_PAGE = isRegistered('usage')
  ? { id: 'usage', place: 'Usage', path: '/usage' }
  : { id: 'audit', place: 'Audit', path: '/audit' }

beforeEach(() => {
  server.answer = { isSuccess: true, data: serverInfoWithLicense('enterprise') }
})

afterEach(() => {
  navigateMock.mockReset()
  searchConsoleMock.mockReset()
  authState.activeTenant = 'tnt-1'
  authState.can = () => true
  useTenantStore.setState({ activeTenant: 'tnt-1' })
  useSessionStore.setState({ credentialGeneration: 0 })
  useWorkspaceStore.setState({ activeWorkspace: null })
  useCommandStore.setState({ pendingAction: null, opener: null })
  useCommandStore.getState().setOpen(false)
})

describe('CommandMenu', () => {
  it('withholds paid actions and their destination while the licence is pending', async () => {
    server.answer = { isSuccess: false }
    const user = userEvent.setup()
    searchConsoleMock.mockResolvedValue({ results: [], truncated: false })
    openPalette()
    await user.type(screen.getByRole('combobox'), '>New alert route')
    expect(screen.queryByRole('option', { name: /New alert route/ })).toBeNull()
    expect(useCommandStore.getState().pendingAction).toBeNull()
    expect(navigateMock).not.toHaveBeenCalled()
    expect(searchConsoleMock).not.toHaveBeenCalled()
  })

  it.each(['License', 'Edition'])(
    'finds the Settings license entry for %s',
    async (term) => {
      const user = userEvent.setup()
      searchConsoleMock.mockResolvedValue({ results: [], truncated: false })
      openPalette()
      await user.type(screen.getByRole('combobox'), term)
      await waitFor(() => expect(searchConsoleMock).toHaveBeenCalled())
      const entry = (await screen.findAllByRole('option')).find((option) =>
        option.getAttribute('data-value')?.startsWith('settings:edition '),
      )
      expect(entry).toBeDefined()
      expect(entry).toHaveTextContent('Edition')
      await user.click(entry!)
      expect(navigateMock).toHaveBeenCalledWith({
        to: '/settings',
        search: { section: 'edition' },
        hash: '',
      })
    },
  )

  it('offers AI tools as its own page, never as a section of Settings (0.5 fold)', async () => {
    const user = userEvent.setup()
    searchConsoleMock.mockResolvedValue({ results: [], truncated: false })
    openPalette()
    await user.type(screen.getByRole('combobox'), 'AI tools')
    await waitFor(() => expect(searchConsoleMock).toHaveBeenCalled())
    const values = (await screen.findAllByRole('option')).map((option) =>
      option.getAttribute('data-value'),
    )
    expect(values.some((v) => v?.startsWith('settings:aiTools '))).toBe(false)
    expect(values.some((v) => v?.startsWith('view:agent-tools '))).toBe(true)
  })

  it('lists no hideInNav view and therefore no parameterized route', () => {
    // Every parameterized view the registry holds is hidden. (The only one, the session
    // viewer, is a Business page: a Community registry holds none, and the assertion below
    // still pins that no palette entry names a "$" path.)
    for (const view of FEATURE_VIEWS.filter((v) => v.path.includes('$')))
      expect(view.hideInNav, view.id).toBe(true)
    const hidden = FEATURE_VIEWS.filter((v) => v.hideInNav)

    useCommandStore.getState().setOpen(true)
    renderIntel(<CommandMenu />)

    const options = screen.getAllByRole('option')
    const values = options.map((o) => o.getAttribute('data-value') ?? '')

    for (const v of hidden) {
      // The palette keys items by `<label> <id>` — a hidden id must not appear.
      expect(values.some((val) => val.includes(v.id))).toBe(false)
    }
    // Every visible view IS offered, except a second door into a screen this principal
    // already reaches by its own entry: /agentops is Sessions, listed once.
    for (const v of FEATURE_VIEWS.filter((x) => !x.hideInNav && !x.doorTo)) {
      expect(values.some((val) => val.includes(v.id))).toBe(true)
    }
    expect(values.some((val) => val.startsWith('view:agentops '))).toBe(false)
  })

  it('searches the federated endpoint after a pause and navigates to the hit', async () => {
    const user = userEvent.setup()
    searchConsoleMock.mockResolvedValue({
      results: [
        {
          kind: HIT.kind,
          id: 's1',
          name: 'Billing-Alerts',
          detail: 'enabled',
        },
      ],
      truncated: false,
    })

    useCommandStore.getState().setOpen(true)
    renderIntel(<CommandMenu />)

    await user.type(screen.getByRole('combobox'), 'billing')
    await waitFor(() =>
      expect(searchConsoleMock).toHaveBeenCalledWith('billing'),
    )

    const hit = await screen.findByText((_, node) => {
      return (
        node?.getAttribute('data-slot') === 'palette-name' &&
        node.textContent === 'Billing-Alerts'
      )
    })
    expect(hit).toBeInTheDocument()
    await user.click(hit)
    expect(navigateMock).toHaveBeenCalledWith({ to: HIT.to })
    // Selecting a result closes the palette.
    expect(useCommandStore.getState().open).toBe(false)
  })

  // 0.5: Administration no longer opens on its people tab, so a hit that relied on the
  // page's default tab named the wrong list. Each kind names the list that holds it.
  // People is one page: a person opens on its address alone, as a hit without a query does.
  it.each([
    ['user', 'Ada Lovelace', { to: '/identity' }],
    [
      'connector',
      'Ada-Drive',
      { to: '/console', search: { tab: 'connectors' }, hash: '' },
    ],
  ])('opens a %s hit on the list that holds it', async (kind, name, want) => {
    const user = userEvent.setup()
    searchConsoleMock.mockResolvedValue({
      results: [{ kind, id: 'x1', name, detail: '' }],
      truncated: false,
    })
    openPalette()

    await user.type(screen.getByRole('combobox'), 'ada')
    const hit = await screen.findByText(
      (_, node) =>
        node?.getAttribute('data-slot') === 'palette-name' &&
        node.textContent === name,
    )
    await user.click(hit)
    expect(navigateMock).toHaveBeenCalledWith(want)
  })

  // row 2: the engine's search reads the text of a session's messages for a person
  // who may read the conversation (modules/sessions/search.go), so a hit for a word of a
  // reply is a session whose own name does not hold the word. The palette lists it as it
  // lists any hit, never narrowing the engine's answer by the session's name, and opens
  // the session by its address.
  it('finds a session by a word of its reply and opens that session', async () => {
    const user = userEvent.setup()
    searchConsoleMock.mockResolvedValue({
      results: [
        {
          kind: 'sessions.run',
          id: 'run:run_9',
          name: 'Nightly build',
          detail: 'idle',
        },
      ],
      truncated: false,
    })
    openPalette()

    await user.type(screen.getByRole('combobox'), 'timeout')
    await waitFor(() =>
      expect(searchConsoleMock).toHaveBeenCalledWith('timeout'),
    )
    const hit = await screen.findByText(
      (_, node) =>
        node?.getAttribute('data-slot') === 'palette-name' &&
        node.textContent === 'Nightly build',
    )
    expect(hit.closest('[cmdk-item]')).toHaveTextContent('idle')
    await user.click(hit)
    expect(navigateMock).toHaveBeenCalledWith({
      to: '/sessions',
      search: { session: 'run:run_9' },
      hash: '',
    })
  })

  it('does not hit the endpoint below the minimum query length', async () => {
    const user = userEvent.setup()
    useCommandStore.getState().setOpen(true)
    renderIntel(<CommandMenu />)

    await user.type(screen.getByRole('combobox'), 'b')
    // Give the debounce time to elapse; a request now would be a regression.
    await new Promise((r) => setTimeout(r, 400))
    expect(searchConsoleMock).not.toHaveBeenCalled()
  })

  // A DEGRADED SEARCH WITH NO HITS MUST STILL SAY SO (2026-08-06). The warning was first
  // rendered INSIDE the `searchHits.length > 0` block, so it appeared only when something
  // else had matched — and stayed silent in the one case that matters most: the failed
  // provider was the only one that would have matched, so `{results: [], degraded: true}`
  // drew the ordinary "no results" screen. An incomplete list shown as an empty one is
  // exactly the defect the flag exists to remove, surviving in the UI after the API was
  // fixed. Found by the adversarial contrast, not by this suite.
  it('warns that the search is incomplete even when it returned no hits', async () => {
    const user = userEvent.setup()
    searchConsoleMock.mockResolvedValue({
      results: [],
      truncated: false,
      degraded: true,
      degraded_kinds: ['audit'],
    })

    useCommandStore.getState().setOpen(true)
    renderIntel(<CommandMenu />)

    await user.type(screen.getByRole('combobox'), 'billing')
    await waitFor(() =>
      expect(searchConsoleMock).toHaveBeenCalledWith('billing'),
    )

    // The i18n key resolves to prose about the list being incomplete; assert on the key's
    // rendered text rather than the key, because a missing translation would otherwise pass.
    expect(await screen.findByText(/incomplet/i)).toBeInTheDocument()
  })

  // ...and the other direction, so the warning cannot become permanent furniture.
  it('does not warn when every source answered', async () => {
    const user = userEvent.setup()
    searchConsoleMock.mockResolvedValue({
      results: [],
      truncated: false,
      degraded: false,
      degraded_kinds: [],
    })

    useCommandStore.getState().setOpen(true)
    renderIntel(<CommandMenu />)

    await user.type(screen.getByRole('combobox'), 'billing')
    await waitFor(() =>
      expect(searchConsoleMock).toHaveBeenCalledWith('billing'),
    )

    expect(screen.queryByText(/incomplet/i)).not.toBeInTheDocument()
  })

  it('does not search at all while no organization is selected', async () => {
    // GET /v1/search resolves a tenant like every other scoped route
    // (core/api/search.go handleSearch): with none selected it can only answer
    // 400 "tenant required", so the palette must hold the request back. The
    // navigation half of the palette keeps working — only the data search waits.
    authState.activeTenant = null
    const user = userEvent.setup()
    useCommandStore.getState().setOpen(true)
    renderIntel(<CommandMenu />)

    // A term that names a module: the navigation half must keep answering while the
    // data search is held back (N1 ranks the list itself, so an unmatched term shows
    // the empty state — which is a different fact from "the palette stopped working").
    await user.type(screen.getByRole('combobox'), 'audit')
    await new Promise((r) => setTimeout(r, 400))
    expect(searchConsoleMock).not.toHaveBeenCalled()
    // The palette is still a palette: its navigation entries are all there.
    expect(screen.getAllByRole('option').length).toBeGreaterThan(0)
  })

  // N1 — the palette shares the sidebar's index and ranking.
  it('ranks the exact label first and shows its place beside each page', async () => {
    const user = userEvent.setup()
    useCommandStore.getState().setOpen(true)
    renderIntel(<CommandMenu />)
    await user.type(screen.getByRole('combobox'), RANKED.query)
    const options = screen.getAllByRole('option')
    const values = options.map((o) => o.getAttribute('data-value') ?? '')
    expect(values[0]).toMatch(new RegExp(`^view:${RANKED.first} `))
    expect(values.some((v) => v.startsWith(`view:${RANKED.also} `))).toBe(true)
    if (business) {
      expect(
        values.indexOf(values.find((v) => v.startsWith('view:modelOps'))!),
      ).toBeLessThan(
        values.indexOf(values.find((v) => v.startsWith('view:finops'))!),
      )
    } else expect(values.some((v) => v.startsWith('view:finops'))).toBe(false)
    expect(options[0]).toHaveTextContent(RANKED.place)
    expect(options[0]).not.toHaveTextContent('›')
  })

  it('offers no retired area: its name finds the pages it held, each beside its place', async () => {
    const user = userEvent.setup()
    useCommandStore.getState().setOpen(true)
    renderIntel(<CommandMenu />)
    await user.type(screen.getByRole('combobox'), 'oversight')
    const options = screen.getAllByRole('option')
    const values = options.map((o) => o.getAttribute('data-value') ?? '')
    expect(values.some((v) => v.startsWith('area:'))).toBe(false)
    const held = options.find((o) =>
      o.getAttribute('data-value')?.startsWith(`view:${OVERSIGHT_PAGE.id} `),
    )!
    expect(held).toHaveTextContent(OVERSIGHT_PAGE.place)
    expect(held).not.toHaveTextContent('›')
    expect(screen.queryByText(/Oversight ›/)).toBeNull()
    await user.click(held)
    expect(navigateMock).toHaveBeenCalledWith({ to: OVERSIGHT_PAGE.path })
  })

  it('finds the Claude Code doors by their former name and the administration console by its admin name', async () => {
    const user = userEvent.setup()
    useCommandStore.getState().setOpen(true)
    renderIntel(<CommandMenu />)
    // Each name goes in as one paste: this case reads what a whole name finds, not the
    // list between keys. Typed, its 24 keys redrew the palette 24 times, and a case that
    // timed out on a stalled runner kept typing into the next case's palette.
    await user.click(screen.getByRole('combobox'))
    await user.paste('claude code')
    let values = screen
      .getAllByRole('option')
      .map((o) => o.getAttribute('data-value') ?? '')
    // The former operate portal's name finds the one Sessions screen.
    expect(values.some((v) => v.startsWith('view:sessions '))).toBe(true)
    expect(values.some((v) => v.startsWith('view:agentops '))).toBe(false)
    // Managed policy is Engineer's (features/claude-policy): the tree that holds that
    // folder finds it by the same words, and the Community console has no such page.
    expect(values.some((v) => v.startsWith('view:claudePolicy '))).toBe(
      isRegistered('claudePolicy'),
    )
    await user.clear(screen.getByRole('combobox'))
    await user.paste('admin console')
    values = screen
      .getAllByRole('option')
      .map((o) => o.getAttribute('data-value') ?? '')
    expect(values[0]).toMatch(/^view:console /)
  })

  it('disables creation verbs with no tenant selected, and still navigates', async () => {
    const user = userEvent.setup()
    holding([...READS, ...WRITES])
    authState.activeTenant = null
    useTenantStore.setState({ activeTenant: null })
    const qc = openPalette()
    await user.type(screen.getByRole('combobox'), VERB.query)
    const verbs = screen
      .getAllByRole('option')
      .filter((o) => (o.getAttribute('data-value') ?? '').startsWith('action:'))
    expect(verbs.length).toBeGreaterThan(0)
    for (const verb of verbs)
      expect(verb).toHaveAttribute('aria-disabled', 'true')
    await user.clear(screen.getByRole('combobox'))
    await user.type(screen.getByRole('combobox'), PAGE.query)
    // Navigation, theme and sign-out are not mutations and do not need a tenant.
    await user.click(screen.getByRole('option', { name: PAGE.name }))
    expect(navigateMock).toHaveBeenCalledWith({ to: PAGE.path })
    qc.clear()
  })

  it('disables the offered verb as soon as the grant is revoked', async () => {
    const user = userEvent.setup()
    holding([...READS, ...WRITES])
    const qc = openPalette()
    await user.type(screen.getByRole('combobox'), VERB.query)
    expect(screen.getByRole('option', { name: VERB.name })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    )
    // The revocation lands, and the next render of the list is the console's answer to it.
    holding(READS)
    await user.type(screen.getByRole('combobox'), ' ')
    await user.clear(screen.getByRole('combobox'))
    await user.type(screen.getByRole('combobox'), VERB.query)
    const revoked = screen.getByRole('option', { name: VERB.name })
    expect(revoked).toHaveAttribute('aria-disabled', 'true')
    await user.click(revoked)
    expect(useCommandStore.getState().pendingAction).toBeNull()
    qc.clear()
  })

  // ⛔ WHAT THE SELECTION RE-CHECK CAN AND CANNOT SEE, measured rather than asserted in
  //    prose. The identity is read from its own stores at CALL time, so a tenant that goes
  //    away between the render that listed the verb and the keystroke that selects it is
  //    seen right here, with no re-render in between. `can()` is not: it arrives as the
  //    closure of the last committed render, and re-deriving the permission rule
  //    imperatively would be the second RBAC implementation this console deleted in.
  //    The revocation case above and the target view's own check cover that half.
  it('dispatches nothing when the tenant goes away between listing and selection', async () => {
    const user = userEvent.setup()
    holding([...READS, ...WRITES])
    const qc = openPalette()
    await user.type(screen.getByRole('combobox'), VERB.query)
    const item = screen.getByRole('option', { name: VERB.name })
    useTenantStore.setState({ activeTenant: null })
    await user.click(item)
    expect(useCommandStore.getState().pendingAction).toBeNull()
    expect(navigateMock).not.toHaveBeenCalled()
    // AND THE PALETTE IS STILL OPEN: a refused selection spends nothing, so it must not
    // spend the operator's ⌘K either. The list corrects itself on the next render.
    expect(useCommandStore.getState().open).toBe(true)
    qc.clear()
  })

  // ⛔ THE KEYBOARD PATH IS THE ONE THE PALETTE EXISTS FOR, and it is a different code
  //    path from a click: cmdk highlights an item and Enter runs `onSelect`. The verb
  //    filter and the re-check are in that handler, so both paths are pinned.
  it('selects a verb by keyboard, then Escape closes and hands focus back', async () => {
    const user = userEvent.setup()
    holding([...READS, ...WRITES])
    const opener = document.createElement('button')
    document.body.appendChild(opener)
    opener.focus()
    const qc = openPalette()
    await user.type(screen.getByRole('combobox'), VERB.label)
    const option = screen.getByRole('option', { name: VERB.name })
    expect(option).toHaveAttribute('data-selected', 'true')
    await user.keyboard('{Enter}')
    expect(useCommandStore.getState().pendingAction).toEqual(
      expect.objectContaining({
        featureId: VERB.featureId,
        action: VERB.action,
      }),
    )
    expect(navigateMock).toHaveBeenCalledWith({ to: VERB.path })

    // Escape on a REOPENED palette: the dialog closes and the control that opened it gets
    // focus back — the behaviour measured in Chromium on 2026-09-06 and kept here as the
    // seam it runs through (the store's opener, consumed once).
    opener.focus()
    act(() => useCommandStore.getState().setOpen(true))
    expect(useCommandStore.getState().opener).toBe(opener)
    await user.keyboard('{Escape}')
    await waitFor(() => expect(useCommandStore.getState().open).toBe(false))
    await waitFor(() => expect(document.activeElement).toBe(opener))
    opener.remove()
    qc.clear()
  })

  it('dispatches nothing while the identity is still unestablished', async () => {
    const user = userEvent.setup()
    holding([...READS, ...WRITES])
    // A client that has observed no principal: the context cannot be established, so
    // there is nothing to bind a command to. Queuing anyway would leave it for whoever
    // arrives next.
    const qc = openPalette(createTestQueryClient())
    await user.type(screen.getByRole('combobox'), VERB.query)
    await user.click(screen.getByRole('option', { name: VERB.name }))
    expect(useCommandStore.getState().pendingAction).toBeNull()
    expect(navigateMock).not.toHaveBeenCalled()
    expect(useCommandStore.getState().open).toBe(true)
    qc.clear()
  })
})

/**
 * THE ROW: the NAME owns line one, and it is the only element that can give way.
 *
 * ⛔ THESE CASES EXIST BECAUSE THEIR ABSENCE WAS MEASURED. An independent review ran
 *    the mutation this row was designed against — the name's column turned back into a
 *    `shrink-0` row sibling of its context — and all 19 cases in this file passed. The
 *    design claimed an oracle for the rule; the rule had none. The defect it protects
 *    against was real and recorded: at 390 px five of eight rows cut the module name to
 *    8–11 characters (`Communi…`, `New cha…`) while the path held 60 % of the row.
 *
 * ⛔ AND THEY ARE ABOUT STRUCTURE, NOT ABOUT PIXELS, because jsdom lays nothing out.
 *    What makes the name truncate last is that it is the ONLY flexible child of the
 *    row: a `flex-1 min-w-0` column with the name alone on its first line. That is a
 *    fact about the DOM, and it is exactly the fact the mutation changes. The pixels
 *    themselves are measured in a browser by this pass's probe.
 */
describe('the palette of a new installation', () => {
  it('goes to every page the person may open, offers the verbs of pages that run, and still opens a search hit', async () => {
    const user = userEvent.setup()
    holding([...READS, ...WRITES])
    searchConsoleMock.mockResolvedValue({
      results: [
        {
          kind: HIT.kind,
          id: 's1',
          name: 'Billing-Alerts',
          detail: 'enabled',
        },
      ],
      truncated: false,
    })
    openPalette()
    const views = optionValues()
      .map((v) => /^view:(\S+) /.exec(v)?.[1])
      .filter(Boolean)
    expect(views).toEqual(
      expect.arrayContaining(['audit', 'gitPublication', 'home', 'sessions']),
    )
    await user.type(screen.getByRole('combobox'), VERB.query)
    expect(optionValues().some((v) => v.startsWith('action:'))).toBe(true)
    await user.clear(screen.getByRole('combobox'))
    await user.type(screen.getByRole('combobox'), 'billing')
    const hit = await screen.findByText(
      (_, node) =>
        node?.getAttribute('data-slot') === 'palette-name' &&
        node.textContent === 'Billing-Alerts',
    )
    await user.click(hit)
    expect(navigateMock).toHaveBeenCalledWith({ to: HIT.to })
  })
})

// The Community build is the product here: it does not offer, by name or by verb, a page
// the build places above Community and keeps closed.
describe('the palette of a Community build', () => {
  it('offers no page placed above Community, by name or by what it does', async () => {
    const user = userEvent.setup()
    server.answer = {
      isSuccess: true,
      data: { edition: 'community', license: { status: 'none' } },
    }
    holding([...READS, ...WRITES])
    openPalette()
    const closed = FEATURE_VIEWS.filter(
      (v) => v.minEdition && v.listedBelow !== true,
    ).map((v) => v.id)
    // The access map is Engineer's (features/access-map): the tree that holds that folder
    // keeps it closed here; the Community console registers no placed page at all.
    expect(closed.includes('accessMap')).toBe(isRegistered('accessMap'))
    const offered = () =>
      optionValues().map((v) => /^(?:view|action):([^:\s]+)/.exec(v)?.[1])
    expect(offered()).toContain('sessions')
    expect(closed.filter((id) => offered().includes(id))).toEqual([])
    await user.type(screen.getByRole('combobox'), 'access map')
    expect(closed.filter((id) => offered().includes(id))).toEqual([])
  })
})

// A screen reader hears the list change only if something says so: the arrow keys read one
// row at a time and the empty row is no more than a disabled option.
describe('the palette tells a screen reader what the list holds', () => {
  it('says how many results there are, and that there are none', async () => {
    const user = userEvent.setup()
    searchConsoleMock.mockResolvedValue({ results: [], truncated: false })
    openPalette()
    const status = () => screen.getByTestId('palette-status')
    expect(status()).toHaveAttribute('role', 'status')
    await waitFor(() =>
      expect(status()).toHaveTextContent(`Results: ${optionValues().length}`),
    )
    await user.type(screen.getByRole('combobox'), 'zzzzqqqq')
    await waitFor(() => expect(status()).toHaveTextContent('No matches.'))
  })
})

//: with no sidebar, every page is two actions away: ⌘K, then the page, with nothing
// typed. All areas retired in 0.5: the left navigation is the one directory.
describe('the palette with no sidebar', () => {
  /** The ids of the pages the palette goes to, as it shows them with nothing typed. */
  const offeredViews = () =>
    new Set(
      optionValues()
        .map((v) => /^view:(\S+) /.exec(v)?.[1])
        .filter(Boolean),
    )
  // A door (/agentops, the folded provider pages,) is reached through its room,
  // which the palette offers.
  const goTo = () =>
    FEATURE_VIEWS.filter(
      (v) => !v.hideInNav && !v.doorTo && v.navigation.kind !== 'detail',
    )
  /** The pages of the modules the module spec places above Community (core/modulespec
   * `edition`), whether or not their stored data stays readable below it. */
  const PLACED_IDS = new Set(
    Object.entries(CONSOLE_ENTRIES)
      .filter(([module]) => Object.hasOwn(PLACED_MODULES, module))
      .flatMap(([, ids]) => ids),
  )
  /** What a page placed above Community is for navigation: not an entry below its edition,
   * unless it is an open read of every edition (the proof of origin). */
  const aboveCommunity = (v: (typeof FEATURE_VIEWS)[number]) =>
    v.minEdition !== undefined && v.listedBelow !== true

  // Before server-info answers every registered page counts as open: the engine is what
  // refuses, so the palette hides nothing it cannot yet name.
  it('lists every page the person may open with nothing typed, so each is two actions away', () => {
    openPalette()
    const offered = offeredViews()
    const pages = goTo().map((v) => v.id)
    // The Community console registers 20 such pages (2026-11-15); the tree that holds the
    // edition folders registers every one.
    expect(pages.length).toBeGreaterThan(HOLDS_EDITION_FOLDERS ? 50 : 15)
    expect(pages.filter((id) => !offered.has(id))).toEqual([])
  })

  // The palette is the sidebar's list (useViewAccess().listed): at Community it goes to the
  // pages Community has. A page the module spec places above it is no entry, though its
  // stored data stays readable at its address (reads below), and Ask Olivares' module,
  // models, is one of them.
  it('goes, at Community, only to the pages Community has, reads-below pages included', () => {
    server.answer = {
      isSuccess: true,
      data: { edition: 'community', license: { status: 'none' } },
    }
    openPalette()
    const offered = offeredViews()
    expect(PLACED_MODULES.models).toEqual({
      edition: 'engineer',
      readsBelow: true,
    })
    const placed = goTo().filter(aboveCommunity)
    // Every registered page of a placed module takes its edition from the spec, so none of
    // them escapes the rule below by carrying no placement.
    expect(
      goTo().filter(
        (v) =>
          PLACED_IDS.has(v.id) &&
          v.minEdition === undefined &&
          v.listedBelow !== true,
      ),
    ).toEqual([])
    // The tree that holds the edition folders registers many placed pages; the Community
    // console registers the few whose folders it still ships, and no placed page at all
    // once none is left, which leaves nothing to hide.
    if (HOLDS_EDITION_FOLDERS) expect(placed.length).toBeGreaterThan(10)
    const leaked = placed.filter((v) => offered.has(v.id)).map((v) => v.id)
    expect(leaked).toEqual([])
    const community = goTo().filter((v) => !placed.includes(v))
    // Twenty-two pages are Community's in the tree that holds the edition folders (each
    // ships with its folder; Usage, Communications, Protocol bindings, Routine policies and
    // Source diff are Engineer; Dashboards, Stored budgets and AgentCore export are Business):
    // the floor is that count, so losing one fails here. The Community console registers fewer
    // pages in all (above), so the export keeps its own floor.
    if (HOLDS_EDITION_FOLDERS)
      expect(community.length).toBeGreaterThanOrEqual(22)
    else expect(community.length).toBeGreaterThan(10)
    const missing = community.filter((v) => !offered.has(v.id)).map((v) => v.id)
    expect(missing).toEqual([])
  })

  it('goes, with an Engineer license, to the pages Engineer holds, and to none of Business', () => {
    server.answer = {
      isSuccess: true,
      data: {
        edition: 'enterprise',
        licensed_edition: 'engineer',
        license: { status: 'valid' },
      },
    }
    openPalette()
    const offered = offeredViews()
    const engineer = goTo().filter((v) => v.minEdition === 'engineer')
    if (HOLDS_EDITION_FOLDERS) expect(engineer.length).toBeGreaterThan(10)
    const missing = engineer.filter((v) => !offered.has(v.id)).map((v) => v.id)
    expect(missing).toEqual([])
    const business = goTo().filter((v) => v.minEdition === 'business')
    const leaked = business.filter((v) => offered.has(v.id)).map((v) => v.id)
    expect(leaked).toEqual([])
  })

  it('offers no All areas row: the left navigation is the one directory (0.5)', async () => {
    const user = userEvent.setup()
    openPalette()
    await user.type(screen.getByRole('combobox'), 'all areas')
    expect(screen.queryByRole('option', { name: 'All areas' })).toBeNull()
  })
})

//: Settings > Modules is where an off module reads as Off.
describe('the palette folds a page whose module is off', () => {
  afterEach(() => useModulesStore.setState({ off: new Set() }))

  it('offers neither the page nor its verbs', async () => {
    const user = userEvent.setup()
    useModulesStore.setState({ off: new Set(['gitpublish']) })
    holding([...READS, ...WRITES])
    openPalette()
    await user.type(screen.getByRole('combobox'), 'git')
    expect(
      optionValues().some((v) => v.startsWith('view:gitPublication ')),
    ).toBe(false)
    expect(
      optionValues().some((v) => v.startsWith('action:gitPublication')),
    ).toBe(false)
  })
})

describe('the palette row gives its width to the name', () => {
  const firstRow = () => screen.getAllByRole('option')[0] as HTMLElement

  /** The row's second line. It is REQUIRED to be there: an absent one is the mutation
   *  this file could not see, not a shape a palette row is allowed to take. */
  function paletteContext(row: HTMLElement): HTMLElement {
    const el = row.querySelector('[data-slot="palette-context"]')
    expect(el, 'the palette row has a second line').not.toBeNull()
    return el as HTMLElement
  }

  it("puts the name alone on line one, in the row's only flexible child", () => {
    openPalette()
    const nameEl = firstRow().querySelector(
      '[data-slot="palette-name"]',
    ) as HTMLElement
    expect(nameEl).not.toBeNull()

    // The column that holds the name: flexible, and allowed to shrink. `min-w-0` is
    // the load-bearing half — without it the text sets its own floor and the row
    // overflows instead of truncating.
    const column = nameEl.parentElement as HTMLElement
    expect(column).toHaveClass('flex', 'min-w-0', 'flex-1', 'flex-col')

    // The name truncates, and it is FIRST in that column: the context is the second
    // line, never a sibling competing for the same one.
    expect(nameEl).toHaveClass('truncate')
    expect(column.firstElementChild).toBe(nameEl)
    // ⛔ UNCONDITIONAL, AND IT USED TO BE `if (context) { … }`. A guarded assertion is
    //    a SWITCH the code under test holds: renaming `data-slot="palette-context"` to
    //    anything at all left this file at 21/21 passed, with the context's position and
    //    its height decision unasserted. The row this case opens on always has a second
    //    line, so there is nothing to guard against — only something to stop measuring.
    const context = paletteContext(firstRow())
    expect(context.parentElement).toBe(column)
    expect(context.previousElementSibling).toBe(nameEl)

    // And nothing ELSE in the row may be flexible: an icon or a shortcut that could
    // grow would take the width back from the name one class at a time.
    const flexible = [...firstRow().children].filter((el) =>
      /\bflex-1\b/.test(el.className),
    )
    expect(flexible).toEqual([column])
  })

  it('keeps the row inside its height budget', () => {
    openPalette()
    // A palette row is allowed 44 px and the two-line row measured 48 with `py-1`
    // (22 px body + 18 px caption + 8 px padding), which is why both numbers below are
    // what they are. jsdom cannot measure a box, so what is pinned here is the pair of
    // decisions the measurement produced; the browser probe owns the pixels.
    expect(firstRow()).toHaveClass('py-0.5', 'min-h-9')
    // 12 px on a 16 px line, the size of every second line.
    expect(paletteContext(firstRow())).toHaveClass('text-metadata')
  })
})
