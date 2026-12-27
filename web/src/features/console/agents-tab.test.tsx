// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  QueryClient,
  QueryClientProvider,
  onlineManager,
} from '@tanstack/react-query'
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement, ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import './i18n'

const { api, authState } = vi.hoisted(() => ({
  api: {
    listAgents: vi.fn(),
    getAgent: vi.fn(),
    createAgent: vi.fn(),
    updateAgent: vi.fn(),
    deleteAgent: vi.fn(),
    listWorkspaces: vi.fn(),
  },
  authState: {
    activeTenant: 't1' as string | null,
    activeRole: 'owner' as string | null,
    isSuperadmin: true,
    principal: { aal: 3 } as { aal?: number } | null,
    confinedWorkspace: null as string | null,
    can: (_p: string): boolean => true,
  },
}))

vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))
vi.mock('@/features/identity/assurance', () => ({
  AAL: { PASSWORD: 1, MFA: 2, HARDWARE: 3 },
  RequireAssurance: ({ children }: { children: ReactNode }) => <>{children}</>,
  RequireAssuranceDialog: ({ children }: { children: ReactNode }) => (
    <>{children}</>
  ),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, consoleApi: api }
})

import { AgentsTab } from './agents-tab'
import { consoleKeys } from './api'
import { HIDDEN_ON_PHONE } from '@/lib/hooks/use-is-phone'

const emptyList = { items: [], has_more: false }
const workspace = {
  id: 'ws1',
  tenant_id: 't1',
  name: 'Engineering',
  slug: 'eng',
  status: 'active',
  is_default: true,
  created_at: '',
  updated_at: '',
  version: 1,
}
const agent = {
  id: 'a1',
  tenant_id: 't1',
  workspace_id: 'ws1',
  name: 'Build bot',
  kind: 'claude-code',
  external_id: 'ext-1',
  status: 'active',
  created_at: '',
  updated_at: '',
  version: 1,
}

function wrap(
  ui: ReactElement,
  qc = new QueryClient({ defaultOptions: { queries: { retry: false } } }),
) {
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

beforeEach(() => {
  vi.clearAllMocks()
  authState.can = (_p: string) => true
  authState.confinedWorkspace = null
  api.listAgents.mockResolvedValue(emptyList)
  api.listWorkspaces.mockResolvedValue({ items: [workspace], has_more: false })
})

describe('AgentsTab', () => {
  it('shows a forbidden state and does not read without agent read access', async () => {
    authState.can = (permission: string) => permission !== 'agent:read'
    wrap(<AgentsTab />)

    expect(
      await screen.findByText(/need agent read access/i),
    ).toBeInTheDocument()
    expect(api.listAgents).not.toHaveBeenCalled()
  })

  it('renders the empty state', async () => {
    wrap(<AgentsTab />)

    expect(await screen.findByText(/no agents yet/i)).toBeInTheDocument()
    expect(api.listAgents).toHaveBeenCalledWith(
      { limit: 1000 },
      { tenant: 't1' },
    )
  })

  it('renders a load error with retry', async () => {
    api.listAgents.mockRejectedValue(new Error('boom'))
    wrap(<AgentsTab />)

    expect(await screen.findByRole('alert')).toBeInTheDocument()
  })

  it('creates an agent through the POST wrapper', async () => {
    api.createAgent.mockResolvedValue({
      ...agent,
      id: 'a2',
      name: 'Deploy bot',
    })
    const user = userEvent.setup()
    wrap(<AgentsTab />)

    await user.click(await screen.findByRole('button', { name: /new agent/i }))
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText(/^name/i), 'Deploy bot')
    await user.type(within(dialog).getByLabelText(/^kind/i), 'codex')
    await user.type(within(dialog).getByLabelText(/external id/i), 'codex-prod')
    await user.click(within(dialog).getByRole('button', { name: /new agent/i }))

    await waitFor(() =>
      expect(api.createAgent).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'Deploy bot',
          kind: 'codex',
          external_id: 'codex-prod',
          status: 'active',
        }),
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('deactivates an active agent with PATCH', async () => {
    api.listAgents.mockResolvedValue({ items: [agent], has_more: false })
    api.updateAgent.mockResolvedValue({ ...agent, status: 'inactive' })
    const user = userEvent.setup()
    wrap(<AgentsTab />)

    const row = (await screen.findByText('Build bot')).closest('tr')!
    await user.click(within(row).getByRole('button', { name: /row actions/i }))
    await user.click(
      await screen.findByRole('menuitem', { name: /deactivate/i }),
    )
    const dialog = await screen.findByRole('dialog')
    await user.click(
      within(dialog).getByRole('button', { name: /deactivate/i }),
    )

    await waitFor(() =>
      expect(api.updateAgent).toHaveBeenCalledWith(
        'a1',
        expect.objectContaining({ status: 'inactive', name: 'Build bot' }),
        { tenant: 't1' },
      ),
    )
  })
})

// The server keeps the identity of an agent that an update leaves out, and refuses a change of
// it (or of the external ID it is found by) to who may not bind agents. The form sends a change
// only when there is one, and offers it only to who may make it.
describe('the identity of an agent', () => {
  const bound = { ...agent, identity_id: 'id-1' }

  async function openEdit(row: typeof agent) {
    api.listAgents.mockResolvedValue({ items: [row], has_more: false })
    api.updateAgent.mockResolvedValue(row)
    const user = userEvent.setup()
    wrap(<AgentsTab />)
    const tr = (await screen.findByText('Build bot')).closest('tr')!
    await user.click(within(tr).getByRole('button', { name: /row actions/i }))
    await user.click(await screen.findByRole('menuitem', { name: /edit/i }))
    const dialog = await screen.findByRole('dialog')
    const save = async () => {
      await user.click(within(dialog).getByRole('button', { name: /save/i }))
      await waitFor(() => expect(api.updateAgent).toHaveBeenCalledTimes(1))
      return api.updateAgent.mock.calls[0]![1]
    }
    return { user, dialog, save }
  }

  it('is not sent by an edit that does not change it', async () => {
    const { user, dialog, save } = await openEdit(bound)
    await user.type(within(dialog).getByLabelText(/^name/i), ' 2')
    const sent = await save()
    expect(sent).toMatchObject({ name: 'Build bot 2', external_id: 'ext-1' })
    expect(sent.identity_id).toBeUndefined()
  })

  it('is removed with an empty value, not by leaving it out', async () => {
    const { user, dialog, save } = await openEdit(bound)
    await user.clear(within(dialog).getByLabelText(/identity id/i))
    await user.clear(within(dialog).getByLabelText(/external id/i))
    expect(await save()).toMatchObject({ identity_id: '', external_id: '' })
  })

  it.each([
    ['who edits agents', false, null],
    ['an administrator confined to a department', true, 'w1'],
  ])('is read only, with the external ID, for %s', async (_who, admin, ws) => {
    authState.can = (permission) =>
      admin || permission !== 'governance:identity:admin'
    authState.confinedWorkspace = ws
    const { dialog, save } = await openEdit(bound)
    expect(within(dialog).getByLabelText(/identity id/i)).toBeDisabled()
    expect(within(dialog).getByLabelText(/external id/i)).toBeDisabled()
    expect(
      within(dialog).getAllByText(
        'An administrator binds an agent to an identity.',
      ),
    ).toHaveLength(2)
    expect((await save()).identity_id).toBeUndefined()
  })

  it('leaves the external ID of an agent with no identity to who edits it', async () => {
    authState.can = (permission) => permission !== 'governance:identity:admin'
    const { user, dialog, save } = await openEdit(agent)
    expect(within(dialog).getByLabelText(/identity id/i)).toBeDisabled()
    const externalId = within(dialog).getByLabelText(/external id/i)
    await user.clear(externalId)
    await user.type(externalId, 'ext-2')
    expect(await save()).toMatchObject({ external_id: 'ext-2' })
  })

  it('is not sent when the agent is deactivated', async () => {
    api.listAgents.mockResolvedValue({ items: [bound], has_more: false })
    api.updateAgent.mockResolvedValue({ ...bound, status: 'inactive' })
    const user = userEvent.setup()
    wrap(<AgentsTab />)
    const row = (await screen.findByText('Build bot')).closest('tr')!
    await user.click(within(row).getByRole('button', { name: /row actions/i }))
    await user.click(
      await screen.findByRole('menuitem', { name: /deactivate/i }),
    )
    const dialog = await screen.findByRole('dialog')
    await user.click(
      within(dialog).getByRole('button', { name: /deactivate/i }),
    )
    await waitFor(() => expect(api.updateAgent).toHaveBeenCalledTimes(1))
    expect(api.updateAgent.mock.calls[0]![1]).not.toHaveProperty('identity_id')
  })
})

describe('el techo se pide y el recorte se declara', () => {
  /** The ceiling goes with the call: without it the store paginates at 100 and the handler publishes `has_more`. */
  it('pide el techo real del motor en agentes y workspaces', async () => {
    wrap(<AgentsTab />)
    await waitFor(() => expect(api.listAgents).toHaveBeenCalled())
    expect(api.listAgents).toHaveBeenLastCalledWith(
      { limit: 1000 },
      { tenant: 't1' },
    )
    expect(api.listWorkspaces).toHaveBeenLastCalledWith({ limit: 1000 })
  })

  /** The notice, in both directions and with the LOADED figure. */
  it('declares the cut with has_more and not without it', async () => {
    api.listAgents.mockResolvedValue({ items: [agent], has_more: true })
    wrap(<AgentsTab />)
    expect(
      await screen.findByText('Loaded 1 agents; there are more'),
    ).toBeVisible()
    // Assert exact cardinality. Two differently worded notices can pass `findByText` while
    // showing truncation twice. Review (F-01) exposed this duplicate-badge defect by
    // counting two.
    expect(screen.getAllByText(/there are more/i)).toHaveLength(1)

    cleanup()
    api.listAgents.mockResolvedValue({ items: [agent], has_more: false })
    wrap(<AgentsTab />)
    await screen.findByText(agent.name)
    expect(screen.queryByText(/Loaded \d+ agents; there are more/i)).toBeNull()
  })
})

// --- the WORKSPACES truncation: it does not hide a row, it prevents an operation -------------------

describe('AgentsTab — la lista de workspaces declara su recorte', () => {
  // ⛔ WHY THIS NOTICE IS DIFFERENT FROM THE OTHERS, and why the audit marked it HIGH:
  //    `workspaces` asked for the store's ceiling and NOBODY read its `has_more`. A workspace beyond
  //    the page does not disappear from the screen — it comes out as a **raw id** in the table, because the
  //    map cannot resolve its name, and it is **not selectable** when creating or editing an agent,
  //    because the selector is fed from that same list. The truncation blocks an OPERATION.
  it('con has_more, avisa y nombra las filas CARGADAS', async () => {
    api.listWorkspaces.mockResolvedValue({ items: [workspace], has_more: true })
    wrap(<AgentsTab />)

    // 1, not 1000: the ceiling is requested and what arrived is shown. Printing the ceiling would be a measure
    // that nobody took — the exact defect the audit found in another of these keys.
    expect(
      await screen.findByText('Loaded 1 workspaces; there are more'),
    ).toBeVisible()
  })

  // The other half of the pair: without it, an unconditional notice would pass the case above.
  it('NON-firing direction: without has_more there is no notice', async () => {
    api.listWorkspaces.mockResolvedValue({
      items: [workspace],
      has_more: false,
    })
    wrap(<AgentsTab />)
    await screen.findByText(/no agents yet/i)

    expect(screen.queryByText(/there are more/i)).not.toBeInTheDocument()
  })

  // ⛔ THE GUARD'S CONTROL (M-01): `has_more` is compared with the BOOLEAN, not by
  //    «truth-by-convenience». With the lax comparison, a `has_more` that arrives as the
  //    STRING "false" —truthy in JavaScript— renders the notice: the gate would claim a truncation
  //    just when the engine says there is none. It is the dangerous direction: inventing truncation
  //    where there is none trains the operator to ignore the notice.
  it('un has_more que no es booleano NO dispara el aviso', async () => {
    api.listWorkspaces.mockResolvedValue({
      items: [workspace],
      has_more: 'false' as unknown as boolean,
    })
    wrap(<AgentsTab />)
    await screen.findByText(/no agents yet/i)

    expect(screen.queryByText(/there are more/i)).not.toBeInTheDocument()
  })

  // ⛔ THIS CASE WAS WRONG AND THE CROSS-CHECK SAID SO (A-01). The first version mounted with an
  //    empty QueryClient and a failing query: then `data` is `undefined`, so the
  //    notice is not rendered **for lack of data**, not because of the error guard. Deleting
  //    `!workspaces.error` survived that test 3 out of 3 — a case that passes for the wrong reason
  //    proves nothing, it only looks like it does.
  //
  //    What has to be built is the coexistence: TRUNCATED data already in cache **and** a
  //    refetch that fails. There `data.has_more` is true and `error` is set at the same time, which is
  //    exactly the state where the guard decides — and where a query that failed DOES NOT KNOW whether
  //    there are still more, so asserting it would be fabricating a fact from an absent datum.
  it('with truncated data IN CACHE and a failed refetch, it does not claim there is more', async () => {
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    qc.setQueryData(consoleKeys.workspaces('t1', { limit: 1000 }), {
      items: [workspace],
      has_more: true,
    })
    api.listWorkspaces.mockRejectedValue(new Error('boom'))
    wrap(<AgentsTab />, qc)

    // It waits until the failure has really happened: without this, the absence would be measured before
    // the error exists, which is the other way of passing for the wrong reason.
    await waitFor(() => expect(api.listWorkspaces).toHaveBeenCalled())
    await screen.findByText(/no agents yet/i)

    expect(screen.queryByText(/there are more/i)).not.toBeInTheDocument()
  })
})

describe('AgentsTab — one-line rows', () => {
  // Name + uuid stacked in the cell is what measured 61 px (181 at 390). The
  // name is the cell; the id lives on title= and in the editor. Secondary
  // columns hide at 390; edit/deactivate/delete sit in one overflow menu.
  it('paints the name on one line and keeps the id on title=', async () => {
    api.listAgents.mockResolvedValue({ items: [agent], has_more: false })
    wrap(<AgentsTab />)
    const name = await screen.findByText('Build bot')
    const cell = name.closest('td')
    expect(cell).toHaveAttribute('title', agent.id)
    expect(cell?.querySelector('.flex.flex-col')).toBeNull()
    expect(within(name.closest('tr')!).queryByText(agent.id)).toBeNull()
  })

  it('hides secondary columns at 390 and keeps one overflow action', async () => {
    api.listAgents.mockResolvedValue({ items: [agent], has_more: false })
    wrap(<AgentsTab />)
    const row = (await screen.findByText('Build bot')).closest('tr')!
    expect(
      within(row).getByRole('button', { name: /row actions/i }),
    ).toBeInTheDocument()
    expect(within(row).queryByRole('button', { name: /^edit$/i })).toBeNull()
    // The shell's own breakpoint, not a second one spelled here: a table that hid at
    // 390 while the header collapsed at 639 disagreed with it across a 249 px band.
    expect(
      screen.getByRole('columnheader', { name: /^kind$/i }).className,
    ).toContain(HIDDEN_ON_PHONE)
  })

  it('shows the id in the editor, not under the name', async () => {
    api.listAgents.mockResolvedValue({ items: [agent], has_more: false })
    const user = userEvent.setup()
    wrap(<AgentsTab />)
    const row = (await screen.findByText('Build bot')).closest('tr')!
    await user.click(within(row).getByRole('button', { name: /row actions/i }))
    await user.click(await screen.findByRole('menuitem', { name: /^edit$/i }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByDisplayValue(agent.id)).toBeInTheDocument()
  })

  // An administrator places an agent in a department: the server refuses an editor's move,
  // so the editor's form keeps the department and says who places it.
  it.each([
    ['an editor', false, false, null],
    ['an administrator', true, true, null],
    ['an administrator confined to a department', false, true, 'w1'],
  ])(
    'offers %s the department of an agent it edits: %s',
    async (_who, place, admin, ws) => {
      authState.can = (permission: string) =>
        permission !== 'membership:write' || admin
      authState.confinedWorkspace = ws
      api.listAgents.mockResolvedValue({ items: [agent], has_more: false })
      const user = userEvent.setup()
      wrap(<AgentsTab />)
      const row = (await screen.findByText('Build bot')).closest('tr')!
      await user.click(
        within(row).getByRole('button', { name: /row actions/i }),
      )
      await user.click(await screen.findByRole('menuitem', { name: /^edit$/i }))
      const dialog = await screen.findByRole('dialog')
      const picker = within(dialog).getByRole('combobox', {
        name: /workspace/i,
      })
      if (place) {
        expect(picker).toBeEnabled()
        expect(
          within(dialog).queryByText(
            'An administrator places an agent in a department.',
          ),
        ).toBeNull()
      } else {
        expect(picker).toBeDisabled()
        expect(
          within(dialog).getByText(
            'An administrator places an agent in a department.',
          ),
        ).toBeInTheDocument()
      }
    },
  )
})

describe('AgentsTab — no dead half, and no stretched row either', () => {
  // Three rows in a 1440×900 frame left 10 empty 200×200 cells (48% fill), so the
  // table was given the remaining height — and a table hands its height to its ROWS:
  // the three then measured 235 px each against a 36 px budget. The REGION takes the
  // height now and the foot absorbs it. Zero rows keep the existing empty state.
  it('gives the region the height and leaves the table element without one', async () => {
    api.listAgents.mockResolvedValue({ items: [agent], has_more: false })
    wrap(<AgentsTab />)
    await screen.findByText('Build bot')
    const table = screen.getByRole('table')
    expect(table.className).not.toMatch(/min-h-/)
    expect(table.closest('[data-slot="table-region"]')!.className).toMatch(
      /min-h-\[calc\(100svh-8rem\)\]/,
    )
    // The surplus goes to the row group, so no body row carries a height of its own.
    expect(table.querySelector('tfoot')!.className).toMatch(/\bh-full\b/)
    for (const row of table.querySelectorAll('tbody tr')) {
      expect(row.className).not.toMatch(/h-\[|min-h-/)
    }
    const next = screen.getByRole('button', { name: /deploy an agent/i })
    expect(next.closest('tfoot')).toBeTruthy()
  })

  /** The same contract as the profiles table's quiet line: it acts, so it is a button,
   *  and nothing in the surface points at a fragment that names no element. */
  it('opens the deploy flow from the keyboard, with no fragment that names nothing', async () => {
    const user = userEvent.setup()
    api.listAgents.mockResolvedValue({ items: [agent], has_more: false })
    const { container } = wrap(<AgentsTab />)
    await screen.findByText('Build bot')

    const dangling = [...container.querySelectorAll('a[href^="#"]')]
      .map((a) => a.getAttribute('href')!.slice(1))
      .filter((id) => id !== '' && !document.getElementById(id))
    expect(dangling).toEqual([])

    const next = screen.getByRole('button', { name: /deploy an agent/i })
    next.focus()
    expect(next).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(await screen.findByRole('dialog')).toBeInTheDocument()
  })

  it('keeps the empty state and no next-action line when there are zero rows', async () => {
    wrap(<AgentsTab />)
    expect(await screen.findByText(/no agents yet/i)).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /deploy an agent/i }),
    ).toBeNull()
  })
})

describe('AgentsTab — first work row', () => {
  // The visual bar: header 48 + title ≤ 40 + one 48 px control line = 136.
  // A section heading between the tab strip and the table is a second chrome
  // band; it is what put the first table row at y=272. The heading goes away
  // (the tab already names the surface). A capture pins the pixel; THIS guarantees
  // the DOM behind it: no heading element between the tab strip and the table, on
  // a screen whose table has rows.
  it('does not paint a section heading above the table', async () => {
    api.listAgents.mockResolvedValue({ items: [agent], has_more: false })
    wrap(<AgentsTab />)
    await screen.findByText('Build bot')
    expect(screen.queryByRole('heading', { name: /^agents$/i })).toBeNull()
  })

  /**
   * ⛔ ZERO ROWS IS THE ONE COUNT WHERE A DEAD HALF IS CERTAIN, and it was the one count
   *    the region never reached. Every other count goes through `FillingTable`, whose
   *    region takes the viewport and whose foot absorbs the surplus; an EMPTY page went
   *    round it: measured in Chromium at 1440×900, a centred panel **220 px** tall with
   *    no region around it at all, against the **772 px** region the same screen gives
   *    its rows. The region here is the SAME piece the table uses — a second height
   *    written beside it would drift the first time one was corrected.
   */
  it('zero rows: the empty state fills the same region the table would have', async () => {
    api.listAgents.mockResolvedValue({ items: [], has_more: false })
    wrap(<AgentsTab />)
    const empty = await screen.findByText(/no agents/i)
    const region = empty.closest('[data-slot="table-region"]')
    expect(region, 'the empty page is inside the region piece').not.toBeNull()
    expect(region!.className).toMatch(/min-h-\[calc\(100svh-8rem\)\]/)
    expect(
      empty.closest('[data-slot="empty-state"]')!.className,
      'and it takes the height rather than sitting at the top of it',
    ).toMatch(/\bflex-1\b/)
  })
})

// The server refuses the deletion of an agent that has an identity to who may not unbind it.
describe('AgentsTab: deleting an agent that has an identity', () => {
  const row = { ...agent, identity_id: 'id-1' }

  async function openMenu(item: typeof agent) {
    api.listAgents.mockResolvedValue({ items: [item], has_more: false })
    const user = userEvent.setup()
    wrap(<AgentsTab />)
    const tr = (await screen.findByText('Build bot')).closest('tr')!
    await user.click(within(tr).getByRole('button', { name: /row actions/i }))
    await screen.findByRole('menuitem', { name: /edit/i })
    return screen.queryByRole('menuitem', { name: /^delete$/i })
  }

  it.each([
    ['is not offered to an editor', row, false, null, false],
    ['is offered to an administrator', row, true, null, true],
    ['is not offered to one confined to a department', row, true, 'w1', false],
    ['is offered to them when it has none', agent, true, 'w1', true],
    ['is offered to an editor when it has none', agent, false, null, true],
  ])('%s', async (_name, item, admin, ws, offered) => {
    authState.can = (permission) =>
      admin || permission !== 'governance:identity:admin'
    authState.confinedWorkspace = ws
    const remove = await openMenu(item)
    if (offered) expect(remove).toBeInTheDocument()
    else expect(remove).not.toBeInTheDocument()
  })
})

// scripts/check-tenant-bound-writes.sh: a write paused offline and resumed
// after a tenant switch goes out with the tenant that started it, never the
// new one. The switch moves useAuth only: the step-up owner reads the tenant
// store, which in the product refuses such a resume outright, so here the
// request itself is what is proven to carry the origin tenant.
// The re-render after the switch is what would hand a mutationFn that read
// the tenant from its render the new tenant.
describe('AgentsTab — a paused write keeps its tenant', () => {
  afterEach(() => {
    onlineManager.setOnline(true)
    authState.activeTenant = 't1'
  })

  it('deletes the agent in the tenant that asked', async () => {
    api.listAgents.mockResolvedValue({ items: [agent], has_more: false })
    api.deleteAgent.mockResolvedValue(undefined)
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const tree = () => (
      <QueryClientProvider client={qc}>
        <AgentsTab />
      </QueryClientProvider>
    )
    const view = render(tree())
    const user = userEvent.setup()
    const row = (await screen.findByText('Build bot')).closest('tr')!
    await user.click(within(row).getByRole('button', { name: /row actions/i }))
    await user.click(await screen.findByRole('menuitem', { name: /^delete$/i }))
    const dialog = await screen.findByRole('dialog', { name: /delete agent/i })
    onlineManager.setOnline(false)
    await user.click(within(dialog).getByRole('button', { name: /^delete$/i }))
    expect(api.deleteAgent).not.toHaveBeenCalled()

    authState.activeTenant = 't2'
    view.rerender(tree())
    act(() => onlineManager.setOnline(true))
    await waitFor(() =>
      expect(api.deleteAgent).toHaveBeenCalledWith('a1', { tenant: 't1' }),
    )
    expect(api.deleteAgent).not.toHaveBeenCalledWith('a1', { tenant: 't2' })
  })
})
