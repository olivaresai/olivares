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
import en from './i18n/en.json'
import './i18n'

// Every language this feature ships, as modules (not a read of the tree): the feature's
// i18n index registers the other languages by URL and exports English alone, so a test
// that walked it checked English only.
const consoleLocales = Object.fromEntries(
  Object.entries(
    import.meta.glob<typeof en>('./i18n/*.json', {
      eager: true,
      import: 'default',
    }),
  ).map(([path, bundle]) => [/(\w+)\.json$/.exec(path)![1], bundle]),
)

const { api, authState, serverInfo, edition } = vi.hoisted(() => ({
  edition: { business: false },
  api: {
    onboard: vi.fn(),
    listInvites: vi.fn(),
    revokeInvite: vi.fn(),
    resendInvite: vi.fn(),
    memberRoster: vi.fn(),
    removeMember: vi.fn(),
    memberToReplace: vi.fn(),
    listSuperadmins: vi.fn(),
    setSuperadminActive: vi.fn(),
    endMemberSessions: vi.fn(),
    resetMemberTOTP: vi.fn(),
    setMemberSuspended: vi.fn(),
    changeMemberRole: vi.fn(),
  },
  authState: {
    activeTenant: 't1' as string | null,
    activeRole: 'owner' as string | null,
    isSuperadmin: true,
    principal: { aal: 3 } as { aal?: number } | null,
    confinedWorkspace: null as string | null,
    can: (_p: string, _opts?: unknown): boolean => true,
  },
  serverInfo: {
    data: {} as {
      invite_delivery_unavailable?: boolean
      roles?: string[]
      licensed_edition?: string
    },
  },
}))

const panels = vi.hoisted(() => ({
  peopleActions: [] as import('@/features/panels').PanelExtension[],
  memberActions: [] as import('@/features/panels').MemberActionExtension[],
}))
vi.mock('@/features/extensions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/extensions')>()
  return {
    ...actual,
    PANEL_EXTENSIONS: {
      ...actual.PANEL_EXTENSIONS,
      get peopleActions() {
        return panels.peopleActions
      },
      get memberActions() {
        return panels.memberActions
      },
    },
  }
})
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))
vi.mock('@/features/business-build', () => ({
  get BUSINESS_BUILD() {
    return edition.business
  },
}))
vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => ({
    isSuccess: true,
    data: {
      edition: 'enterprise',
      licensed_edition: 'business',
      license: { status: 'valid' },
      ...serverInfo.data,
    },
  }),
}))
vi.mock('@/features/identity/assurance', () => ({
  AAL: { PASSWORD: 1, MFA: 2, HARDWARE: 3 },
  // The gate passes; it keeps the act it would name, for the step-up's words.
  RequireAssurance: ({
    children,
    action,
  }: {
    children: ReactNode
    action: string
  }) => <div data-step-up-act={action}>{children}</div>,
  RequireAssuranceDialog: ({
    children,
    action,
  }: {
    children: ReactNode
    action: string
  }) => <div data-step-up-act={action}>{children}</div>,
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, consoleApi: api }
})

import { ApiError } from '@/lib/api/errors'
import { http } from '@/lib/api'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { postureApi, type SecurityPosture } from '@/features/posture/api'
import i18n, { LANGUAGE_CODES } from '@/lib/i18n'
import { PeopleTab } from './people-tab'
import { PageActionsProvider } from '@/components/ui/page-actions'
import { PageHeader } from '@/components/ui/page-header'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

const emptyList = { items: [], has_more: false }
const member = {
  user_id: 'u1',
  email: 'ada@acme.io',
  display_name: 'Ada Lovelace',
  status: 'active',
  external_id: 'okta-ada',
  sso_only: true,
  role: 'admin',
  workspace_ids: ['ws1'],
  groups: ['engineering', 'platform'],
}

function wrap(ui: ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(ui, {
    wrapper: ({ children }) => (
      <QueryClientProvider client={qc}>{children}</QueryClientProvider>
    ),
  })
}

/** The page's buttons painted with the primary variant. */
const primaryButtons = () =>
  screen
    .getAllByRole('button')
    .filter((button) => button.classList.contains('bg-accent'))

/** A member row's actions sit behind its one menu button. */
async function openRowActions(
  user: ReturnType<typeof userEvent.setup>,
  email: string,
) {
  await user.click(
    await screen.findByRole('button', { name: `Row actions for ${email}` }),
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  authState.can = (_p: string, _opts?: unknown) => true
  authState.activeRole = 'owner'
  authState.isSuperadmin = true
  authState.confinedWorkspace = null
  serverInfo.data = {}
  edition.business = false
  panels.peopleActions = []
  panels.memberActions = []
  api.listInvites.mockResolvedValue(emptyList)
  api.memberRoster.mockResolvedValue(emptyList)
  api.listSuperadmins.mockResolvedValue(emptyList)
})

/**
 * ⛔ ONE WITNESS PER QUERY, NOT ONE PER SCREEN. Cross-check (F-02) measured that the
 *    ratchet accepts *any one notice per feature*: on removing the `members` badge,
 *    `people-tab` + `registry.truncation-notice` stayed at **10/10, rc 0**. I reproduced it
 *    exactly before writing this. A notice that can disappear without turning anything red is not
 *    verified: it is asserted — the same class that I myself demanded be closed in (A-09).
 *
 * ⛔ AND THE ASSERTION IS ONE OF CARDINALITY, with ONE single truncated query per case. The three notices
 *    on this screen share the generic text (`intel:notices.listTruncated`), so
 *    presence does not tell which one was rendered: if there is exactly one and only one list says
 *    `has_more`, that one is its own. Removing any of the three leaves its case at ZERO.
 */
describe('PeopleTab — cada lista declara su recorte por separado', () => {
  const invite = {
    id: 'i1',
    email: 'grace@acme.io',
    tenant: 't1',
    role: 'member',
    expires_at: '2030-01-01T00:00:00Z',
    created_at: '2026-01-01T00:00:00Z',
  }
  const superadmin = { user_id: 'sa1', email: 'root@acme.io', active: true }

  it('members: with has_more ONE notice shows, and without it none', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: true })
    wrap(<PeopleTab />)
    await screen.findByText(member.email)
    expect(screen.getAllByText(/there are more/i)).toHaveLength(1)

    cleanup()
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    wrap(<PeopleTab />)
    await screen.findByText(member.email)
    expect(screen.queryByText(/there are more/i)).not.toBeInTheDocument()
  })

  it('invitations: with has_more ONE notice shows, and without it none', async () => {
    api.listInvites.mockResolvedValue({ items: [invite], has_more: true })
    wrap(<PeopleTab />)
    await screen.findByText(invite.email)
    expect(screen.getAllByText(/there are more/i)).toHaveLength(1)

    cleanup()
    api.listInvites.mockResolvedValue({ items: [invite], has_more: false })
    wrap(<PeopleTab />)
    await screen.findByText(invite.email)
    expect(screen.queryByText(/there are more/i)).not.toBeInTheDocument()
  })

  it('superadmins: with has_more ONE notice shows, and without it none', async () => {
    api.listSuperadmins.mockResolvedValue({
      items: [superadmin],
      has_more: true,
    })
    wrap(<PeopleTab />)
    await screen.findByText(superadmin.email)
    expect(screen.getAllByText(/there are more/i)).toHaveLength(1)

    cleanup()
    api.listSuperadmins.mockResolvedValue({
      items: [superadmin],
      has_more: false,
    })
    wrap(<PeopleTab />)
    await screen.findByText(superadmin.email)
    expect(screen.queryByText(/there are more/i)).not.toBeInTheDocument()
  })

  /**
   * ⛔ EMPTY AND TRUNCATED AT THE SAME TIME IS NOT ANNOUNCED. With `{items: [], has_more: true}` the screen
   *    showed «No active members» and «Loaded 0 …; there are more» AT THE SAME TIME: a message
   *    that contradicts itself. The cross-check measured it (F-04). The empty state already explains
   *    everything; the notice is superfluous and confusing.
   */
  it('lista vacia con has_more: sale el estado vacio y NINGUN aviso', async () => {
    api.memberRoster.mockResolvedValue({ items: [], has_more: true })
    wrap(<PeopleTab />)
    await screen.findByText(/no active members/i)
    expect(screen.queryByText(/there are more/i)).not.toBeInTheDocument()
  })

  /** Non-firing direction as a block: with no truncation at all, the screen warns of nothing. */
  it('with no cut in any of the three, zero notices', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    api.listInvites.mockResolvedValue({ items: [invite], has_more: false })
    api.listSuperadmins.mockResolvedValue({
      items: [superadmin],
      has_more: false,
    })
    wrap(<PeopleTab />)
    await screen.findByText(member.email)
    expect(screen.queryAllByText(/there are more/i)).toHaveLength(0)
  })
})

describe('PeopleTab — one primary action', () => {
  it('stays Invite alone with people and invitations listed', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    api.listInvites.mockResolvedValue({
      items: [
        {
          id: 'i1',
          email: 'grace@acme.io',
          tenant: 't1',
          role: 'member',
          expires_at: '2030-01-01T00:00:00Z',
          created_at: '2026-01-01T00:00:00Z',
        },
      ],
      has_more: false,
    })
    wrap(<PeopleTab />)
    await screen.findByText(member.email)
    await screen.findByText('grace@acme.io')
    expect(primaryButtons().map((b) => b.textContent)).toEqual(['Invite'])
  })
})

// One header (CONCEPT §2 P2, capture 49): the page's h1 names People and carries Invite, its
// primary, at the top right; the tab repeats neither. Its sections sit one level below.
describe('PeopleTab — one header, the page’s', () => {
  function inPage(ui: ReactElement) {
    return wrap(
      <PageActionsProvider>
        <PageHeader title="People" />
        {ui}
      </PageActionsProvider>,
    )
  }

  it('has no title of its own: the page names it once', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    inPage(<PeopleTab />)
    await screen.findByText(member.email)
    expect(screen.getAllByRole('heading', { name: 'People' })).toHaveLength(1)
    expect(screen.getByRole('heading', { name: 'People' })).toHaveProperty(
      'tagName',
      'H1',
    )
    expect(
      screen.queryByText(
        'Add a person to this organization: invite them, or set their first password yourself.',
      ),
    ).toBeNull()
  })

  it('puts Invite in the page header as its primary action', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    inPage(<PeopleTab />)
    await screen.findByText(member.email)
    const header = document.querySelector('[data-slot="page-header"]')!
    expect(
      within(header as HTMLElement).getByRole('button', { name: 'Invite' }),
    ).toBeInTheDocument()
    expect(primaryButtons().map((b) => b.textContent)).toEqual(['Invite'])
  })

  it('heads each of its sections one level below the page', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    api.listInvites.mockResolvedValue({
      items: [
        {
          id: 'i1',
          email: 'grace@acme.io',
          tenant: 't1',
          role: 'member',
          expires_at: '2030-01-01T00:00:00Z',
          created_at: '2026-01-01T00:00:00Z',
        },
      ],
      has_more: false,
    })
    inPage(<PeopleTab />)
    await screen.findByText('grace@acme.io')
    for (const name of [en.members.title, en.members.rolesSummary.title])
      expect(screen.getByRole('heading', { name, level: 2 })).toBeVisible()
  })
})

describe('PeopleTab members roster', () => {
  it('shows a forbidden state and does not read members without user read access', async () => {
    authState.can = (permission: string) => !permission.startsWith('user:')
    wrap(<PeopleTab />)

    expect(
      await screen.findByText(/need user read access/i),
    ).toBeInTheDocument()
    expect(api.memberRoster).not.toHaveBeenCalled()
  })

  it('renders the empty members state', async () => {
    wrap(<PeopleTab />)

    expect(await screen.findByText(/no active members/i)).toBeInTheDocument()
    expect(api.memberRoster).toHaveBeenCalled()
  })

  it('ends the members table with its counts', async () => {
    const suspended = {
      ...member,
      user_id: 'u2',
      email: 'bob@acme.io',
      display_name: 'Bob',
      status: 'suspended',
    }
    api.memberRoster.mockResolvedValue({
      items: [member, suspended],
      has_more: false,
    })
    wrap(<PeopleTab />)

    const foot = await screen.findByTestId('members-foot')
    expect(foot).toHaveTextContent('Members: 2 · Active: 1 · Suspended: 1')
    expect(foot).not.toHaveTextContent('Shown')
  })

  it('includes the second page in the footer and the members table', async () => {
    authState.can = (permission) => permission === 'user:read'
    const { consoleApi: realApi } =
      await vi.importActual<typeof import('./api')>('./api')
    const { http } = await import('@/lib/api')
    const second = {
      ...member,
      user_id: 'u2',
      email: 'last@example.org',
      status: 'suspended',
    }
    const get = vi
      .spyOn(http, 'get')
      .mockResolvedValueOnce({
        items: [{ ...member, sso_only: false, external_id: undefined }],
        has_more: true,
        cursor: 'next',
      })
      .mockResolvedValueOnce({ items: [second], has_more: false })
    try {
      api.memberRoster.mockImplementation(realApi.memberRoster)
      const view = wrap(<PeopleTab />)
      expect(await screen.findByTestId('members-foot')).toHaveTextContent(
        'Members: 2 · Active: 1 · Suspended: 1',
      )
      expect(screen.getByText(second.email)).toBeVisible()
      expect(screen.getByText(en.members.externalManagedNotice)).toBeVisible()
      const signal = get.mock.calls[0]?.[1]?.signal
      expect(signal).toBeInstanceOf(AbortSignal)
      expect(get.mock.calls[1]?.[1]?.signal).toBe(signal)
      expect(
        get.mock.calls.map(([, opts]) => [opts?.tenant, opts?.query]),
      ).toEqual([
        [authState.activeTenant, { limit: 1000 }],
        [authState.activeTenant, { limit: 1000, cursor: 'next' }],
      ])
      authState.can = () => false
      view.rerender(<PeopleTab />)
      expect(screen.queryByText(en.members.externalManagedNotice)).toBeNull()
      expect(screen.queryByTestId('members-foot')).toBeNull()
      expect(screen.queryByText(second.email)).toBeNull()
      expect(screen.queryByText(member.email)).toBeNull()
      expect(get).toHaveBeenCalledTimes(2)
      expect(api.memberRoster).toHaveBeenCalledTimes(1)
    } finally {
      get.mockRestore()
    }
  })

  it('cancels the second roster page when the tenant changes and ignores its late answer', async () => {
    authState.can = (permission) => permission === 'user:read'
    const { consoleApi: realApi } =
      await vi.importActual<typeof import('./api')>('./api')
    const { http } = await import('@/lib/api')
    const latePage = { items: [member], has_more: true, cursor: 'another' }
    let finish!: (page: typeof latePage) => void
    const previous = new Promise<typeof latePage>((resolve) => {
      finish = resolve
    })
    const other = {
      ...member,
      user_id: 'other',
      email: 'reader@other.org',
      external_id: '',
      sso_only: false,
    }
    const get = vi
      .spyOn(http, 'get')
      .mockResolvedValueOnce({
        items: [member],
        has_more: true,
        cursor: 'next',
      })
      .mockReturnValueOnce(previous)
      .mockResolvedValueOnce({ items: [other], has_more: false })
    try {
      api.memberRoster.mockImplementation(realApi.memberRoster)
      const view = wrap(<PeopleTab />)
      await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
      const signal = get.mock.calls[0][1]?.signal
      expect(signal).toBeInstanceOf(AbortSignal)
      expect(get.mock.calls[1][1]?.signal).toBe(signal)
      expect(signal?.aborted).toBe(false)
      authState.activeTenant = 't2'
      view.rerender(<PeopleTab />)
      expect(await screen.findByText(other.email)).toBeVisible()
      expect(signal?.aborted).toBe(true)
      expect(get.mock.calls[2][1]?.tenant).toBe('t2')
      expect(get.mock.calls[2][1]?.signal).not.toBe(signal)
      await act(async () => {
        finish(latePage)
        await previous
      })
      expect(get).toHaveBeenCalledTimes(3)
      expect(screen.queryByText(member.email)).toBeNull()
      expect(screen.queryByText(en.members.externalManagedNotice)).toBeNull()
      expect(screen.getByTestId('members-foot')).toHaveTextContent('Members: 1')
    } finally {
      authState.activeTenant = 't1'
      get.mockRestore()
    }
  })

  it('reads the 1,001st member and rejects a repeated cursor instead of publishing a partial total', async () => {
    const { consoleApi: realApi } =
      await vi.importActual<typeof import('./api')>('./api')
    const { http } = await import('@/lib/api')
    const items = Array.from({ length: 1000 }, (_, i) => ({
      ...member,
      user_id: String(i),
    }))
    const page = { items, has_more: true, cursor: 'next' }
    const last = { ...member, user_id: 'last', status: 'suspended' }
    const get = vi.spyOn(http, 'get')
    try {
      get
        .mockResolvedValueOnce(page)
        .mockResolvedValueOnce({ items: [last], has_more: false })
      const signal = new AbortController().signal
      const roster = await realApi.memberRoster('t1', signal)
      expect(roster.items).toHaveLength(1001)
      expect(roster.items[1000]).toEqual(last)
      get.mockResolvedValue(page)
      await expect(realApi.memberRoster('t1', signal)).rejects.toMatchObject({
        code: 'invalid_response',
      })
    } finally {
      get.mockRestore()
    }
  })

  it('renders a members load error with retry', async () => {
    api.memberRoster.mockRejectedValue(new Error('boom'))
    wrap(<PeopleTab />)

    expect(await screen.findByRole('alert')).toBeInTheDocument()
  })

  it('renders role, groups and status, then removes a member from the organization', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    api.removeMember.mockResolvedValue(undefined)
    const user = userEvent.setup()
    wrap(<PeopleTab />)

    expect(await screen.findByText('ada@acme.io')).toBeInTheDocument()
    expect(screen.getByText('Ada Lovelace')).toBeInTheDocument()
    const adaRow = screen.getByText('ada@acme.io').closest('tr') as HTMLElement
    expect(within(adaRow).getByText('Admin')).toBeInTheDocument()
    expect(screen.getByText('engineering')).toBeInTheDocument()
    expect(screen.getByText('platform')).toBeInTheDocument()
    // Active is the rest: the row says a state only when it is another one.
    expect(within(adaRow).queryByText('Active')).toBeNull()
    expect(within(adaRow).getByText('Single sign-on')).toBeInTheDocument()
    // One control per row: three action buttons pushed the table past its card.
    const row = screen.getByText('ada@acme.io').closest('tr') as HTMLElement
    expect(within(row).getAllByRole('button')).toHaveLength(1)

    await openRowActions(user, 'ada@acme.io')
    await user.click(
      screen.getByRole('menuitem', {
        name: /remove ada@acme\.io from the organization/i,
      }),
    )
    const dialog = await screen.findByRole('dialog', {
      name: /remove from organization/i,
    })
    expect(
      within(dialog).getByText(/provisioned by an IdP/i),
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: /^remove$/i }))

    await waitFor(() =>
      expect(api.removeMember).toHaveBeenCalledWith('u1', { tenant: 't1' }),
    )
  })

  it('shows what to replace once the person is removed', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    api.removeMember.mockResolvedValue(undefined)
    api.memberToReplace.mockResolvedValue({
      session_secrets: ['env/facturas'],
      vault_items: ['Suppliers / bank'],
      removed_at: '2026-11-16T10:00:00Z',
    })
    const user = userEvent.setup()
    wrap(<PeopleTab />)

    await openRowActions(user, 'ada@acme.io')
    await user.click(
      screen.getByRole('menuitem', {
        name: /remove ada@acme\.io from the organization/i,
      }),
    )
    const confirm = await screen.findByRole('dialog', {
      name: /remove from organization/i,
    })
    expect(api.memberToReplace).not.toHaveBeenCalled()
    await user.click(within(confirm).getByRole('button', { name: /^remove$/i }))

    const dialog = await screen.findByRole('dialog', {
      name: 'What to replace now that ada@acme.io has left',
    })
    expect(await within(dialog).findByText('env/facturas')).toBeInTheDocument()
    expect(within(dialog).getByText('Suppliers / bank')).toBeInTheDocument()
    expect(api.memberToReplace).toHaveBeenCalledWith(
      'u1',
      expect.objectContaining({ tenant: 't1' }),
    )
  })

  it('ends a member sign-in after confirmation', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    api.endMemberSessions.mockResolvedValue(undefined)
    const user = userEvent.setup()
    wrap(<PeopleTab />)

    await openRowActions(user, 'ada@acme.io')
    await user.click(
      await screen.findByRole('menuitem', {
        name: /end sign-ins for ada@acme\.io/i,
      }),
    )
    const dialog = await screen.findByRole('dialog', {
      name: /end sign-ins for ada@acme\.io/i,
    })
    await user.click(
      within(dialog).getByRole('button', { name: /^end sign-ins$/i }),
    )

    await waitFor(() =>
      expect(api.endMemberSessions).toHaveBeenCalledWith(
        'u1',
        expect.objectContaining({
          tenant: 't1',
          signal: expect.any(AbortSignal),
          dispatchGuard: expect.any(Function),
        }),
      ),
    )
  })

  it("offers an edition's act on a person beside End sign-ins, never on your own row", async () => {
    const self = { ...member, user_id: 'u-self', email: 'me@acme.io' }
    const suspended = {
      ...member,
      user_id: 'u2',
      email: 'bo@acme.io',
      status: 'suspended' as const,
    }
    api.memberRoster.mockResolvedValue({
      items: [self, member, suspended],
      has_more: false,
    })
    authState.principal = {
      aal: 3,
      user_id: 'u-self',
    } as typeof authState.principal
    const closed = vi.fn()
    panels.memberActions = [
      {
        id: 'stop-all',
        permission: 'session-cockpit:stop:write',
        label: () => 'Stop all sessions',
        labelFor: (email: string) => `Stop all of ${email}'s sessions`,
        Dialog: ({ member: person, onClose }) => (
          <div role="dialog" aria-label={`stopping ${person.email}`}>
            <button
              type="button"
              onClick={() => {
                closed(person.user_id)
                onClose()
              }}
            >
              Done
            </button>
          </div>
        ),
      },
    ]
    const user = userEvent.setup()
    wrap(<PeopleTab />)

    await openRowActions(user, 'ada@acme.io')
    const items = screen
      .getAllByRole('menuitem')
      .map((item) => item.getAttribute('aria-label'))
    // Placed right after End sign-ins.
    const endSignIns = items.findIndex((label) =>
      /end sign-ins for ada@acme\.io/i.test(label ?? ''),
    )
    expect(endSignIns).toBeGreaterThanOrEqual(0)
    expect(items.indexOf("Stop all of ada@acme.io's sessions")).toBe(
      endSignIns + 1,
    )
    await user.click(
      screen.getByRole('menuitem', {
        name: "Stop all of ada@acme.io's sessions",
      }),
    )
    const dialog = await screen.findByRole('dialog', {
      name: 'stopping ada@acme.io',
    })
    await user.click(within(dialog).getByRole('button', { name: 'Done' }))
    expect(closed).toHaveBeenCalledWith('u1')
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'stopping ada@acme.io' }),
      ).toBeNull(),
    )

    // A suspended person may still have sessions running: the act is offered there too.
    await openRowActions(user, 'bo@acme.io')
    expect(
      screen.getByRole('menuitem', {
        name: "Stop all of bo@acme.io's sessions",
      }),
    ).toBeInTheDocument()
    await user.keyboard('{Escape}')
    // Your own row offers nothing.
    expect(
      screen.queryByRole('button', { name: 'Row actions for me@acme.io' }),
    ).toBeNull()

    // Without the act's permission the menu does not offer it.
    cleanup()
    authState.can = (p: string) => p !== 'session-cockpit:stop:write'
    wrap(<PeopleTab />)
    await openRowActions(user, 'ada@acme.io')
    expect(
      screen.queryByRole('menuitem', {
        name: "Stop all of ada@acme.io's sessions",
      }),
    ).toBeNull()
    authState.principal = { aal: 3 }
  })

  it('never offers to remove yourself or the only owner', async () => {
    const owner = {
      ...member,
      user_id: 'u-owner',
      email: 'owner@acme.io',
      role: 'owner' as const,
    }
    const self = { ...member, user_id: 'u-self', email: 'me@acme.io' }
    api.memberRoster.mockResolvedValue({
      items: [owner, self, member],
      has_more: false,
    })
    authState.principal = {
      aal: 3,
      user_id: 'u-self',
    } as typeof authState.principal
    const user = userEvent.setup()
    wrap(<PeopleTab />)

    expect(await screen.findByText('owner@acme.io')).toBeInTheDocument()
    // Your own row offers nothing: no removal, and your own sign-ins are ended from
    // Settings, never from your own People row.
    expect(
      screen.queryByRole('button', { name: 'Row actions for me@acme.io' }),
    ).toBeNull()
    await openRowActions(user, 'owner@acme.io')
    expect(
      screen.queryByRole('menuitem', { name: /remove owner@acme\.io/i }),
    ).toBeNull()
    await user.keyboard('{Escape}')
    await openRowActions(user, 'ada@acme.io')
    expect(
      screen.getByRole('menuitem', { name: /remove ada@acme\.io/i }),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('menuitem', { name: /end sign-ins for ada@acme\.io/i }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('switch')).toBeNull()
    authState.principal = { aal: 3 }
  })

  // A password account's own row is no exception: its authenticator is reset in Settings ›
  // Sign-in, never from People (the single-sign-on fixture above hides the reset anyway).
  it("offers no act on your own row, a password account's included", async () => {
    const self = {
      ...member,
      user_id: 'u-self',
      email: 'me@acme.io',
      sso_only: false,
    }
    const other = {
      ...member,
      user_id: 'u-ada',
      email: 'ada@acme.io',
      sso_only: false,
    }
    api.memberRoster.mockResolvedValue({
      items: [self, other],
      has_more: false,
    })
    authState.principal = {
      aal: 3,
      user_id: 'u-self',
    } as typeof authState.principal
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    expect(await screen.findByText('me@acme.io')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Row actions for me@acme.io' }),
    ).toBeNull()
    await openRowActions(user, 'ada@acme.io')
    // Another person's password account keeps its reset.
    expect(
      screen.getByRole('menuitem', { name: 'Reset TOTP for ada@acme.io' }),
    ).toBeInTheDocument()
    authState.principal = { aal: 3 }
  })

  // The engine keeps an organization an owner who runs it: active, and over the whole
  // organization. Removal is offered exactly where another such owner remains.
  describe('the last owner, as the engine counts it', () => {
    const owner = {
      ...member,
      user_id: 'u-owner',
      email: 'owner@acme.io',
      role: 'owner' as const,
      workspace_ids: [],
    }

    it('never offers to remove the only owner of the whole organization, and still removes a confined one', async () => {
      const confined = {
        ...owner,
        user_id: 'u-o2',
        email: 'o2@acme.io',
        workspace_ids: ['ws1'],
      }
      api.memberRoster.mockResolvedValue({
        items: [owner, confined],
        has_more: false,
      })
      const user = userEvent.setup()
      wrap(<PeopleTab />)
      await openRowActions(user, 'owner@acme.io')
      expect(
        screen.queryByRole('menuitem', { name: /remove owner@acme\.io/i }),
      ).toBeNull()
      await user.keyboard('{Escape}')
      await openRowActions(user, 'o2@acme.io')
      expect(
        screen.getByRole('menuitem', { name: /remove o2@acme\.io/i }),
      ).toBeInTheDocument()
    })

    it('removes a deactivated owner, and changes its role, while an active owner remains', async () => {
      const away = {
        ...owner,
        user_id: 'u-o2',
        email: 'o2@acme.io',
        status: 'inactive',
      }
      api.memberRoster.mockResolvedValue({
        items: [owner, away],
        has_more: false,
      })
      const user = userEvent.setup()
      wrap(<PeopleTab />)
      expect(
        await screen.findByRole('combobox', { name: 'Role of o2@acme.io' }),
      ).toBeInTheDocument()
      await openRowActions(user, 'o2@acme.io')
      expect(
        screen.getByRole('menuitem', { name: /remove o2@acme\.io/i }),
      ).toBeInTheDocument()
    })
  })

  // Remove is absent where the engine refuses it: a role above the caller's own, and any
  // row for a caller confined to a workspace (a removal is a tenant-wide act).
  describe('Remove, where the engine accepts it', () => {
    const ana = {
      ...member,
      user_id: 'u2',
      email: 'ana@acme.io',
      role: 'editor' as const,
      workspace_ids: [],
    }

    it('offers no removal of a role above your own', async () => {
      authState.activeRole = 'admin'
      authState.isSuperadmin = false
      const owner = {
        ...ana,
        user_id: 'u-owner',
        email: 'owner@acme.io',
        role: 'owner' as const,
      }
      api.memberRoster.mockResolvedValue({
        items: [owner, { ...owner, user_id: 'u-o2', email: 'o2@acme.io' }, ana],
        has_more: false,
      })
      const user = userEvent.setup()
      wrap(<PeopleTab />)
      await openRowActions(user, 'owner@acme.io')
      expect(
        screen.queryByRole('menuitem', { name: /remove owner@acme\.io/i }),
      ).toBeNull()
      await user.keyboard('{Escape}')
      await openRowActions(user, 'ana@acme.io')
      expect(
        screen.getByRole('menuitem', { name: /remove ana@acme\.io/i }),
      ).toBeInTheDocument()
    })

    it('offers no removal to a caller who works within a workspace', async () => {
      authState.confinedWorkspace = 'ws1'
      api.memberRoster.mockResolvedValue({ items: [ana], has_more: false })
      const user = userEvent.setup()
      wrap(<PeopleTab />)
      await openRowActions(user, 'ana@acme.io')
      expect(
        screen.queryByRole('menuitem', { name: /remove ana@acme\.io/i }),
      ).toBeNull()
    })
  })

  it('offers no enable for a member the deployment suspended, only its removal', async () => {
    api.memberRoster.mockResolvedValue({
      items: [{ ...member, status: 'inactive' }],
      has_more: false,
    })
    api.removeMember.mockResolvedValue(undefined)
    const user = userEvent.setup()
    wrap(<PeopleTab />)

    expect(await screen.findByText('ada@acme.io')).toBeInTheDocument()
    expect(screen.getByText(/suspended by the deployment/i)).toBeInTheDocument()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
    expect(screen.queryByText(/^enable$/i)).not.toBeInTheDocument()

    await openRowActions(user, 'ada@acme.io')
    await user.click(
      screen.getByRole('menuitem', {
        name: /remove ada@acme\.io from the organization/i,
      }),
    )
    const dialog = await screen.findByRole('dialog', {
      name: /remove from organization/i,
    })
    await user.click(within(dialog).getByRole('button', { name: /^remove$/i }))

    await waitFor(() =>
      expect(api.removeMember).toHaveBeenCalledWith('u1', { tenant: 't1' }),
    )
  })
})

// One table: who is waiting comes first, each person reads as a name over an address beside
// their mark, with their role and when they were last seen. Directory groups are Business
// data: a Community table without them has no Groups column.
describe('PeopleTab — the people table', () => {
  it('lists who waits first, in the one table of the page', async () => {
    api.memberRoster.mockResolvedValue({
      items: [
        member,
        {
          ...member,
          user_id: 'u-waiting',
          email: 'zoe@acme.io',
          display_name: '',
          sso_only: false,
          active_sessions: 0,
        },
      ],
      has_more: false,
    })
    api.listInvites.mockResolvedValue({
      items: [
        {
          id: 'i1',
          email: 'grace@acme.io',
          tenant: 't1',
          role: 'member',
          expires_at: '2030-01-01T00:00:00Z',
          created_at: '2026-01-01T00:00:00Z',
        },
        {
          id: 'i2',
          email: 'zoe@acme.io',
          tenant: 't1',
          role: 'member',
          expires_at: '2030-01-01T00:00:00Z',
          created_at: '2026-01-01T00:00:00Z',
        },
      ],
      has_more: false,
    })
    wrap(<PeopleTab />)
    await screen.findByText('grace@acme.io')
    await screen.findByText('ada@acme.io')
    const rows = within(screen.getByRole('table')).getAllByRole('row').slice(1)
    // An invitation on its own, then the invited member once, as one row, then the rest.
    expect(rows).toHaveLength(3)
    expect(rows[0]).toHaveTextContent('grace@acme.io')
    expect(rows[1]).toHaveTextContent('zoe@acme.io')
    expect(rows[2]).toHaveTextContent('ada@acme.io')
    for (const row of rows.slice(0, 2)) {
      expect(row).toHaveTextContent('Invited')
      expect(row).toHaveTextContent('Link works until')
      expect(within(row).getByRole('button', { name: 'Revoke' })).toBeVisible()
    }
    expect(within(rows[2]).queryByRole('button', { name: 'Revoke' })).toBeNull()
  })

  // When each person was last active and the sign-ins they have open, from the members read
  // (active_sessions, last_active_at). Nobody is shown as active who never signed in, and no
  // sign-in open is left out, never a zero.
  it('says when each person was last active, how they sign in and what is open', async () => {
    const twoHoursAgo = new Date(Date.now() - 2 * 3_600_000).toISOString()
    api.memberRoster.mockResolvedValue({
      items: [
        {
          ...member,
          active_sessions: 2,
          last_active_at: twoHoursAgo,
        },
        {
          ...member,
          user_id: 'u2',
          email: 'bo@acme.io',
          sso_only: false,
          active_sessions: 0,
        },
      ],
      has_more: false,
    })
    wrap(<PeopleTab />)
    const active = (await screen.findByText('ada@acme.io')).closest('tr')!
    const idle = screen.getByText('bo@acme.io').closest('tr')!
    expect(
      screen.getAllByRole('columnheader').map((th) => th.textContent),
    ).toEqual(['User', 'Role', 'Last active', 'Groups', 'Action'])
    const last = within(active).getByTestId('member-last-active')
    expect(last).toHaveTextContent('2 hours ago')
    expect(last).toHaveTextContent('Single sign-on · 2 sign-ins now')
    // The exact moment is one hover away, never only the relative words.
    expect(within(last).getByText('2 hours ago')).toHaveAttribute(
      'title',
      expect.stringContaining('20'),
    )
    const never = within(idle).getByTestId('member-last-active')
    expect(never).toHaveTextContent('Never signed in')
    expect(never).toHaveTextContent('Password')
    expect(never).not.toHaveTextContent('0')
  })

  // Beside the people, one line for each role, so a person choosing a role reads what it gives
  // before giving it: every built-in role, the highest first. It says what a role can do,
  // never how many people hold it.
  it('says what each role can do, beside the table', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    wrap(<PeopleTab />)
    await screen.findByText('ada@acme.io')
    const roles = screen.getByTestId('roles-summary')
    const terms = within(roles).getAllByRole('term')
    expect(terms.map((term) => term.textContent)).toEqual([
      'Owner',
      'Admin',
      'Developer',
      expect.stringMatching(/^Member/),
      'Viewer',
    ])
    expect(within(terms[3]!).getByText('Olivares AI Business')).toBeVisible()
    const says = within(roles).getAllByRole('definition')
    expect(says[1]).toHaveTextContent(
      "Adds and removes people, changes their roles and changes this organization's settings.",
    )
    expect(says[3]).toHaveTextContent('No terminal, no Git')
    expect(says[3]).toHaveTextContent('their own API keys')
    expect(within(roles).queryByText(/^\d+$/)).toBeNull()
  })

  it('names how each person signs in', async () => {
    api.memberRoster.mockResolvedValue({
      items: [
        member,
        { ...member, user_id: 'u2', email: 'bo@acme.io', sso_only: false },
      ],
      has_more: false,
    })
    wrap(<PeopleTab />)
    const sso = (await screen.findByText('ada@acme.io')).closest('tr')
    const local = screen.getByText('bo@acme.io').closest('tr')
    expect(sso).toHaveTextContent('Single sign-on')
    expect(local).toHaveTextContent('Password')
    expect(local).not.toHaveTextContent('Single sign-on')
  })

  it('shows the Groups column only where someone has directory groups', async () => {
    api.memberRoster.mockResolvedValue({
      items: [{ ...member, groups: [] }],
      has_more: false,
    })
    wrap(<PeopleTab />)
    await screen.findByText('ada@acme.io')
    expect(screen.queryByRole('columnheader', { name: 'Groups' })).toBeNull()
    expect(screen.queryByText('No groups')).toBeNull()

    cleanup()
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    wrap(<PeopleTab />)
    await screen.findByText('ada@acme.io')
    expect(
      screen.getByRole('columnheader', { name: 'Groups' }),
    ).toBeInTheDocument()
  })
})

// A role is changed where the person is listed, by whoever may write memberships, after a
// confirmation that names the change, and never into a lock-out: your own role and the
// organization's only owner are read with the reason beside them, never a control.
describe('PeopleTab — a role changes from its row', () => {
  // A tenant-wide member: the one whose role the route changes without touching where
  // they work (the route rewrites the confinement of the row it updates).
  const ana = {
    ...member,
    user_id: 'u2',
    email: 'ana@acme.io',
    display_name: 'Ana',
    role: 'editor' as const,
    workspace_ids: [],
  }
  const owner = {
    ...ana,
    user_id: 'u-owner',
    email: 'owner@acme.io',
    display_name: 'Olga',
    role: 'owner' as const,
  }

  async function pick(
    user: ReturnType<typeof userEvent.setup>,
    email: string,
    role: string,
  ) {
    await user.click(
      await screen.findByRole('combobox', { name: `Role of ${email}` }),
    )
    await user.click(await screen.findByRole('option', { name: role }))
  }

  it('changes a role only once its confirmation names the change', async () => {
    api.memberRoster.mockResolvedValue({ items: [ana], has_more: false })
    api.changeMemberRole.mockResolvedValue({})
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await pick(user, 'ana@acme.io', 'Admin')
    const dialog = await screen.findByRole('dialog', {
      name: 'Change the role of Ana from Developer to Admin?',
    })
    expect(
      within(dialog).getByText(/add and remove people/),
    ).toBeInTheDocument()
    expect(api.changeMemberRole).not.toHaveBeenCalled()
    await user.click(
      within(dialog).getByRole('button', { name: 'Change role' }),
    )
    await waitFor(() => expect(api.changeMemberRole).toHaveBeenCalledTimes(1))
    expect(api.changeMemberRole.mock.calls[0][0]).toEqual({
      user_id: 'u2',
      tenant: 't1',
      role: 'admin',
    })
    expect(api.changeMemberRole.mock.calls[0][0]).not.toHaveProperty(
      'workspace_id',
    )
    expect(api.changeMemberRole.mock.calls[0][1]).toEqual({ tenant: 't1' })
    await waitFor(() => expect(api.memberRoster).toHaveBeenCalledTimes(2))
  })

  it('cancel sends nothing, keeps the old role and returns to the control', async () => {
    api.memberRoster.mockResolvedValue({ items: [ana], has_more: false })
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await pick(user, 'ana@acme.io', 'Viewer')
    const dialog = await screen.findByRole('dialog', {
      name: 'Change the role of Ana from Developer to Viewer?',
    })
    expect(
      within(dialog).getByText(/no longer start sessions/),
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    const control = screen.getByRole('combobox', {
      name: 'Role of ana@acme.io',
    })
    expect(control).toHaveTextContent('Developer')
    await waitFor(() => expect(control).toHaveFocus())
    expect(api.changeMemberRole).not.toHaveBeenCalled()
  })

  it('reads your own role and the only owner with the reason, and no key changes them', async () => {
    const self = {
      ...ana,
      user_id: 'u-self',
      email: 'me@acme.io',
      role: 'admin' as const,
    }
    api.memberRoster.mockResolvedValue({
      items: [owner, self],
      has_more: false,
    })
    authState.principal = {
      aal: 3,
      user_id: 'u-self',
    } as typeof authState.principal
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await screen.findByText('me@acme.io')
    const own = screen.getByText('me@acme.io').closest('tr') as HTMLElement
    const only = screen.getByText('owner@acme.io').closest('tr') as HTMLElement
    expect(within(own).queryByRole('combobox')).toBeNull()
    expect(within(only).queryByRole('combobox')).toBeNull()
    expect(own).toHaveTextContent(
      'This is your own role. Another administrator or an owner can change it.',
    )
    expect(only).toHaveTextContent(
      'The only owner of the whole organization keeps this role. Make someone else an owner first.',
    )
    await openRowActions(user, 'owner@acme.io')
    await user.keyboard('{Escape}')
    await user.keyboard('v')
    expect(api.changeMemberRole).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).toBeNull()
    authState.principal = { aal: 3 }
  })

  it('counts only an owner of the whole organization as one who runs it', async () => {
    const confined = {
      ...owner,
      user_id: 'u-o2',
      email: 'o2@acme.io',
      workspace_ids: ['ws1'],
    }
    api.memberRoster.mockResolvedValue({
      items: [owner, confined],
      has_more: false,
    })
    wrap(<PeopleTab />)
    const only = (await screen.findByText('owner@acme.io')).closest('tr')
    const other = screen.getByText('o2@acme.io').closest('tr')
    expect(
      screen.queryByRole('combobox', { name: 'Role of owner@acme.io' }),
    ).toBeNull()
    expect(only).toHaveTextContent(
      'The only owner of the whole organization keeps this role. Make someone else an owner first.',
    )
    expect(
      screen.getByRole('combobox', { name: 'Role of o2@acme.io' }),
    ).toBeInTheDocument()
    expect(other).not.toHaveTextContent('The only owner')
  })

  it.each(['inactive', 'suspended'] as const)(
    'counts no %s owner as one who runs the organization',
    async (status) => {
      api.memberRoster.mockResolvedValue({
        items: [
          owner,
          { ...owner, user_id: 'u-o2', email: 'o2@acme.io', status },
        ],
        has_more: false,
      })
      wrap(<PeopleTab />)
      const only = (await screen.findByText('owner@acme.io')).closest('tr')
      expect(
        screen.queryByRole('combobox', { name: 'Role of owner@acme.io' }),
      ).toBeNull()
      expect(only).toHaveTextContent(
        'The only owner of the whole organization keeps this role. Make someone else an owner first.',
      )
    },
  )

  it("says who changes an owner's own role", async () => {
    api.memberRoster.mockResolvedValue({
      items: [owner, { ...owner, user_id: 'u-o2', email: 'o2@acme.io' }],
      has_more: false,
    })
    authState.principal = {
      aal: 3,
      user_id: 'u-owner',
    } as typeof authState.principal
    wrap(<PeopleTab />)
    const own = (await screen.findByText('owner@acme.io')).closest('tr')
    expect(own).toHaveTextContent(
      'This is your own role. Another owner can change it.',
    )
    authState.principal = { aal: 3 }
  })

  it('changes the role of a person who works within a workspace and keeps them there', async () => {
    const placed = { ...ana, workspace_ids: ['ws-legal'] }
    api.memberRoster.mockResolvedValue({ items: [placed], has_more: false })
    api.changeMemberRole.mockResolvedValue({})
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    const row = (await screen.findByText('ana@acme.io')).closest('tr')
    expect(row).not.toHaveTextContent('cannot change here yet')
    await pick(user, 'ana@acme.io', 'Viewer')
    const dialog = await screen.findByRole('dialog', {
      name: 'Change the role of Ana from Developer to Viewer?',
    })
    await user.click(
      within(dialog).getByRole('button', { name: 'Change role' }),
    )
    await waitFor(() => expect(api.changeMemberRole).toHaveBeenCalledTimes(1))
    // The re-grant names the workspace: without it the route would also take the
    // person out of it, to the whole organization.
    expect(api.changeMemberRole.mock.calls[0][0]).toEqual({
      user_id: 'u2',
      tenant: 't1',
      role: 'viewer',
      workspace_id: 'ws-legal',
    })
  })

  it('offers no control for a member listed in more than one workspace, and says why', async () => {
    api.memberRoster.mockResolvedValue({
      items: [{ ...member, workspace_ids: ['ws1', 'ws2'] }],
      has_more: false,
    })
    wrap(<PeopleTab />)
    const row = (await screen.findByText('ada@acme.io')).closest('tr')
    expect(screen.queryByRole('combobox', { name: /^Role of / })).toBeNull()
    expect(row).toHaveTextContent(
      'This person works within a workspace, so their role cannot change here yet.',
    )
  })

  it('offers no control to a caller who works within a workspace', async () => {
    authState.confinedWorkspace = 'ws1'
    api.memberRoster.mockResolvedValue({ items: [ana], has_more: false })
    wrap(<PeopleTab />)
    expect(
      within(
        await screen.findByRole('table', { name: 'Active members' }),
      ).getByText('Developer'),
    ).toBeInTheDocument()
    expect(screen.queryByRole('combobox', { name: /^Role of / })).toBeNull()
  })

  it('offers no role above your own, and leaves a higher role as it is', async () => {
    authState.activeRole = 'admin'
    authState.isSuperadmin = false
    api.memberRoster.mockResolvedValue({ items: [owner, ana], has_more: false })
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await user.click(
      await screen.findByRole('combobox', { name: 'Role of ana@acme.io' }),
    )
    const names = (await screen.findAllByRole('option')).map(
      (o) => o.textContent,
    )
    expect(names).toEqual(['Viewer', 'Developer', 'Admin'])
    expect(
      screen.queryByRole('combobox', { name: 'Role of owner@acme.io' }),
    ).toBeNull()
  })

  it('shows the role as read without the right to write memberships', async () => {
    authState.can = (p: string) => p !== 'membership:write'
    api.memberRoster.mockResolvedValue({ items: [ana], has_more: false })
    wrap(<PeopleTab />)
    expect(
      within(
        await screen.findByRole('table', { name: 'Active members' }),
      ).getByText('Developer'),
    ).toBeInTheDocument()
    expect(screen.queryByRole('combobox', { name: /^Role of / })).toBeNull()
  })
})

// Step 4 of the member-role work: the editor role is shown as Developer, and the member role is offered where
// this server gives it (server-info `roles`, the engine's own answer). The stored names do not
// change: the change sends `editor` and `member`.
describe('PeopleTab — the roles this server gives, by their names', () => {
  const ana = {
    ...member,
    user_id: 'u2',
    email: 'ana@acme.io',
    display_name: 'Ana',
    role: 'member' as const,
    workspace_ids: [],
  }
  const options = async (user: ReturnType<typeof userEvent.setup>) => {
    await user.click(
      await screen.findByRole('combobox', { name: 'Role of ana@acme.io' }),
    )
    return (await screen.findAllByRole('option')).map((o) => o.textContent)
  }

  it('offers Member between Viewer and Developer where the server gives it, and reads a member as Member', async () => {
    serverInfo.data = {
      roles: ['viewer', 'member', 'editor', 'admin', 'owner'],
    }
    authState.activeRole = 'admin'
    authState.isSuperadmin = false
    api.memberRoster.mockResolvedValue({ items: [ana], has_more: false })
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    expect(
      await screen.findByRole('combobox', { name: 'Role of ana@acme.io' }),
    ).toHaveTextContent('Member')
    expect(await options(user)).toEqual([
      'Viewer',
      'Member',
      'Developer',
      'Admin',
    ])
  })

  it('makes a member a Developer by sending the stored editor role', async () => {
    serverInfo.data = {
      roles: ['viewer', 'member', 'editor', 'admin', 'owner'],
    }
    api.memberRoster.mockResolvedValue({ items: [ana], has_more: false })
    api.changeMemberRole.mockResolvedValue({})
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await options(user)
    await user.click(await screen.findByRole('option', { name: 'Developer' }))
    const dialog = await screen.findByRole('dialog', {
      name: 'Change the role of Ana from Member to Developer?',
    })
    expect(within(dialog).getByText(/terminal and Git/)).toBeInTheDocument()
    await user.click(
      within(dialog).getByRole('button', { name: 'Change role' }),
    )
    await waitFor(() => expect(api.changeMemberRole).toHaveBeenCalledTimes(1))
    expect(api.changeMemberRole.mock.calls[0][0]).toMatchObject({
      user_id: 'u2',
      role: 'editor',
    })
  })

  it('offers no Member where the server does not give it (Community)', async () => {
    serverInfo.data = { roles: ['viewer', 'editor', 'admin', 'owner'] }
    authState.activeRole = 'admin'
    authState.isSuperadmin = false
    api.memberRoster.mockResolvedValue({
      items: [{ ...ana, role: 'editor' as const }],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    expect(await options(user)).toEqual(['Viewer', 'Developer', 'Admin'])
  })
})

/**
 * PENDING INVITATIONS STAND ABOVE THE MEMBERS ONLY WHEN THERE ARE ANY.
 *
 * The page answers «who is here» first. With nothing pending, an empty invitations panel
 * (its own title, sentence and door) filled the top and pushed the members below the fold
 * of a laptop, though Invite already stood in the header: one sentence per empty group,
 * which the console's empty-state rule refuses. A pending invitation is still shown above
 * the members, and a failed read of them still says so: silence there would read as «none».
 */
describe('PeopleTab — pending invitations, only when there are any', () => {
  const pending = {
    id: 'i1',
    email: 'grace@acme.io',
    tenant: 't1',
    role: 'member',
    expires_at: '2030-01-01T00:00:00Z',
    created_at: '2026-01-01T00:00:00Z',
  }
  const headings = () =>
    screen.getAllByRole('heading').map((h) => h.textContent ?? '')

  it('says nothing of invitations when none is pending', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    wrap(<PeopleTab />)
    await screen.findByText(member.email)
    await waitFor(() => expect(api.listInvites).toHaveBeenCalled())
    expect(screen.queryByText(en.people.pendingCaption)).toBeNull()
    // Invite in the header is the one door to inviting.
    expect(screen.getAllByRole('button', { name: /invite/i })).toHaveLength(1)
    // The members come first, under the page's own title: nothing stands between them.
    expect(headings()[0]).toBe(en.members.title)
  })

  it('says what an invitation waits for, and narrows the table to who is invited', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    api.listInvites.mockResolvedValue({ items: [pending], has_more: false })
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    expect(await screen.findByText(pending.email)).toBeInTheDocument()
    expect(screen.getByText(en.people.pendingCaption)).toBeInTheDocument()
    expect(headings()[0]).toBe(en.members.title)

    await screen.findByText(member.email)
    await user.click(screen.getByRole('combobox', { name: 'Filter by status' }))
    await user.click(await screen.findByRole('option', { name: 'Invited' }))
    expect(screen.getByText(pending.email)).toBeInTheDocument()
    expect(screen.queryByText(member.email)).toBeNull()
  })

  it('says so when the invitations cannot be read', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    api.listInvites.mockRejectedValue(new Error('boom'))
    wrap(<PeopleTab />)
    expect(await screen.findByRole('alert')).toHaveTextContent(
      en.people.pendingTitle,
    )
    // The people it could read stay.
    expect(await screen.findByText(member.email)).toBeInTheDocument()
  })
})

// ID's account sweep (Root 2026-10-02): the onboarding form accepted "bad@" and said "User
// onboarded.". It now holds an address to the sign-in field's own rule, and a refusal from
// the engine reads in the form in the engine's words.
describe('PeopleTab — onboarding checks the address', () => {
  async function openOnboard() {
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await user.click(await screen.findByRole('button', { name: 'Invite' }))
    const dialog = await screen.findByRole('dialog')
    return { user, dialog }
  }

  // Real use: Invite asked «Managing connectors needs …» of a new administrator.
  it('asks the extra check for inviting a person, naming that act', async () => {
    const { dialog } = await openOnboard()
    expect(dialog.querySelector('[data-step-up-act]')).toHaveAttribute(
      'data-step-up-act',
      'invitePerson',
    )
  })

  // A container without the image's AppArmor profile stops every session once there are two
  // people: said here, before the second one is added.
  it('says first that a second person stops the sessions of this server', async () => {
    const posture = vi.spyOn(postureApi, 'get').mockResolvedValue({
      confinement: {
        available: ['native'],
        folder: { mode: 'landlock', abi: 7, reason: '' },
        process_view: {
          state: 'refused',
          reason: 'permission denied',
          remedy: 'load the AppArmor profile',
        },
      },
    } as SecurityPosture)
    const { dialog } = await openOnboard()
    expect(
      await within(dialog).findByText(
        'With two or more people, no session starts on this server',
      ),
    ).toBeVisible()
    expect(
      within(dialog).getByText('To allow it: load the AppArmor profile.'),
    ).toBeVisible()
    posture.mockRestore()
  })

  it('an address the sign-in refuses is refused here too: "bad@" is not onboarded', async () => {
    const { user, dialog } = await openOnboard()
    await user.type(within(dialog).getByLabelText(/^Email/), 'bad@')
    expect(
      within(dialog).getByText('Enter a valid email address.'),
    ).toBeInTheDocument()
    expect(
      within(dialog).getByRole('button', { name: 'Create invitation' }),
    ).toBeDisabled()
    expect(api.onboard).not.toHaveBeenCalled()
  })

  it('an internal-domain address the engine accepts is not refused here', async () => {
    const { user, dialog } = await openOnboard()
    await user.type(
      within(dialog).getByLabelText(/^Email/),
      'ops@corp.internal',
    )
    expect(
      within(dialog).queryByText('Enter a valid email address.'),
    ).toBeNull()
    expect(
      within(dialog).getByRole('button', { name: 'Create invitation' }),
    ).toBeEnabled()
  })

  // ID's account sweep, P2: the Users table showed only the administrator after an
  // onboarding until the page was left.
  it('a new account appears in the Users table without leaving the page', async () => {
    api.onboard.mockResolvedValue({ user: { id: 'u-new' } })
    const { user, dialog } = await openOnboard()
    expect(api.memberRoster).toHaveBeenCalledTimes(1)
    api.memberRoster.mockResolvedValue({
      items: [
        {
          ...member,
          user_id: 'u-new',
          email: 'ana@acme.io',
          display_name: 'Ana',
        },
      ],
      has_more: false,
    })
    await user.type(within(dialog).getByLabelText(/^Email/), 'ana@acme.io')
    await user.click(
      within(dialog).getByRole('button', { name: 'Create invitation' }),
    )
    await waitFor(() => expect(api.memberRoster).toHaveBeenCalledTimes(2))
    expect(await screen.findByText('ana@acme.io')).toBeInTheDocument()
  })

  it("the engine's refusal reads in the form, in its own words", async () => {
    api.onboard.mockRejectedValue(
      new ApiError(400, 'invalid_argument', 'email address is not valid'),
    )
    const { user, dialog } = await openOnboard()
    await user.type(within(dialog).getByLabelText(/^Email/), 'ana@acme.io')
    await user.click(
      within(dialog).getByRole('button', { name: 'Create invitation' }),
    )
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'email address is not valid',
    )
  })

  // The engine writes nothing for an account that exists and is not a member: its holder
  // must consent. A person this organization removed can no longer sign in to do that, so
  // the dialog also says who can add them back.
  it('says who can add back a person who can no longer consent', async () => {
    api.onboard.mockResolvedValue({ status: 'consent_required' })
    const { user, dialog } = await openOnboard()
    await user.type(within(dialog).getByLabelText(/^Email/), 'ana@acme.io')
    await user.click(
      within(dialog).getByRole('button', { name: 'Create invitation' }),
    )
    expect(
      await screen.findByText(
        /^ana@acme\.io already has an account\. Nothing was changed: .* a superadmin can add them back\.$/,
      ),
    ).toBeInTheDocument()
  })

  it('a password the administrator sets is still one choice away', async () => {
    api.onboard.mockResolvedValue({ user: { id: 'u-new' } })
    const { user, dialog } = await openOnboard()
    await user.click(within(dialog).getByLabelText('How they sign in'))
    await user.click(
      await screen.findByRole('option', { name: 'Set an initial password' }),
    )
    await user.type(within(dialog).getByLabelText(/^Email/), 'ana@acme.io')
    await user.type(
      within(dialog).getByLabelText(/^Initial password/),
      'long-enough-1',
    )
    await user.click(within(dialog).getByRole('button', { name: 'Add person' }))
    await waitFor(() => expect(api.onboard).toHaveBeenCalledTimes(1))
    expect(api.onboard.mock.calls[0][0]).toMatchObject({
      mode: 'password',
      password: 'long-enough-1',
    })
    expect(api.onboard.mock.calls[0][0].delivery).toBeUndefined()
  })

  // A person who signs in through the organization's single sign-on takes no
  // password: the engine answers 409 sso_account, and the form says why in the
  // console's own words, never a toast or the engine's English sentence.
  it('says in the form that a person on single sign-on takes no password', async () => {
    api.onboard.mockRejectedValue(
      new ApiError(409, 'sso_account', 'engine sentence that may change'),
    )
    const { user, dialog } = await openOnboard()
    await user.click(within(dialog).getByLabelText('How they sign in'))
    await user.click(
      await screen.findByRole('option', { name: 'Set an initial password' }),
    )
    await user.type(within(dialog).getByLabelText(/^Email/), 'ana@acme.io')
    await user.type(
      within(dialog).getByLabelText(/^Initial password/),
      'long-enough-1',
    )
    await user.click(within(dialog).getByRole('button', { name: 'Add person' }))
    const alert = await within(dialog).findByRole('alert')
    expect(alert).toHaveTextContent(
      "This person signs in through the organization's single sign-on, so a password cannot be set for them.",
    )
    expect(alert).not.toHaveTextContent('engine sentence')
  })

  // A person with their own sign-in, whose account this organization does not hold,
  // is never given a password here: the engine answers 409 account_has_own_credentials
  // and the form says what to do instead, in the console's words.
  it('says in the form that a person with their own sign-in is invited instead', async () => {
    api.onboard.mockRejectedValue(
      new ApiError(
        409,
        'account_has_own_credentials',
        'engine sentence that may change',
      ),
    )
    const { user, dialog } = await openOnboard()
    await user.click(within(dialog).getByLabelText('How they sign in'))
    await user.click(
      await screen.findByRole('option', { name: 'Set an initial password' }),
    )
    await user.type(within(dialog).getByLabelText(/^Email/), 'ana@acme.io')
    await user.type(
      within(dialog).getByLabelText(/^Initial password/),
      'long-enough-1',
    )
    await user.click(within(dialog).getByRole('button', { name: 'Add person' }))
    const alert = await within(dialog).findByRole('alert')
    expect(alert).toHaveTextContent(
      'This person already has their own sign-in, so a password cannot be set for them. Invite them instead.',
    )
    expect(alert).not.toHaveTextContent('engine sentence')
  })

  // A person who is already a member is not given a new password by adding them
  // again (409 already_member): the form says so, in the console's words.
  it('says in the form that a member is not given a new password by adding them again', async () => {
    api.onboard.mockRejectedValue(
      new ApiError(409, 'already_member', 'engine sentence that may change'),
    )
    const { user, dialog } = await openOnboard()
    await user.click(within(dialog).getByLabelText('How they sign in'))
    await user.click(
      await screen.findByRole('option', { name: 'Set an initial password' }),
    )
    await user.type(within(dialog).getByLabelText(/^Email/), 'ana@acme.io')
    await user.type(
      within(dialog).getByLabelText(/^Initial password/),
      'long-enough-1',
    )
    await user.click(within(dialog).getByRole('button', { name: 'Add person' }))
    const alert = await within(dialog).findByRole('alert')
    expect(alert).toHaveTextContent(
      'This person is already a member, so a password cannot be set for them here. To give them a new one, reset their password from their row in People.',
    )
    expect(alert).not.toHaveTextContent('engine sentence')
  })
})

//: with no invitation mailer the engine answers a mailed invitation 409, and the
// console offered it anyway, ending in "Something went wrong.". server-info says so, and
// on such a server the invitation is a link the administrator sends themselves.
describe('PeopleTab — email invitations follow the engine', () => {
  const reason = /cannot send mail/i
  const invite = {
    id: 'i1',
    email: 'grace@acme.io',
    tenant: 't1',
    role: 'member',
    expires_at: '2030-01-01T00:00:00Z',
    created_at: '2026-01-01T00:00:00Z',
  }

  async function openModes() {
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await user.click(await screen.findByRole('button', { name: 'Invite' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByLabelText('How they sign in'))
    const option = await screen.findByRole('option', {
      name: 'Send an email invitation',
    })
    return { user, dialog, option }
  }

  it('without a mailer the invitation is a link, offered first, with the reason', async () => {
    serverInfo.data = { invite_delivery_unavailable: true }
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await user.click(await screen.findByRole('button', { name: 'Invite' }))
    const dialog = await screen.findByRole('dialog')
    expect(
      within(dialog).getByRole('combobox', { name: 'How they sign in' }),
    ).toHaveTextContent('Create an invitation link')
    expect(within(dialog).queryByLabelText(/^Initial password/)).toBeNull()
    expect(within(dialog).getByText(reason)).toBeInTheDocument()
    await user.click(within(dialog).getByLabelText('How they sign in'))
    expect(
      screen.queryByRole('option', { name: 'Send an email invitation' }),
    ).toBeNull()
  })

  // Real use: «Set an initial password» still said «you send them the link yourself».
  it('an initial password says nothing of a link the server cannot mail', async () => {
    serverInfo.data = { invite_delivery_unavailable: true }
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await user.click(await screen.findByRole('button', { name: 'Invite' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(reason)).toBeInTheDocument()
    await user.click(within(dialog).getByLabelText('How they sign in'))
    await user.click(
      await screen.findByRole('option', { name: 'Set an initial password' }),
    )
    expect(
      await within(dialog).findByLabelText(/^Initial password/),
    ).toBeInTheDocument()
    expect(within(dialog).queryByText(reason)).toBeNull()
  })

  it('with a mailer the invitation is offered and no reason shows', async () => {
    const { dialog, option } = await openModes()
    expect(option).not.toHaveAttribute('aria-disabled')
    expect(within(dialog).queryByText(reason)).toBeNull()
  })

  it('the palette request opens on the invitation with a mailer', async () => {
    wrap(<PeopleTab inviteRequested />)
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).queryByLabelText(/^Initial password/)).toBeNull()
  })

  it('the palette request without a mailer opens on the invitation link', async () => {
    serverInfo.data = { invite_delivery_unavailable: true }
    wrap(<PeopleTab inviteRequested />)
    const dialog = await screen.findByRole('dialog')
    expect(
      within(dialog).getByRole('combobox', { name: 'How they sign in' }),
    ).toHaveTextContent('Create an invitation link')
    expect(within(dialog).queryByLabelText(/^Initial password/)).toBeNull()
  })

  // Journey 2 on a server with no mail: the administrator invites in one step and sends
  // the link themselves; the engine hands its secret to this session once.
  it('without a mailer one step gives the link once, to copy', async () => {
    serverInfo.data = { invite_delivery_unavailable: true }
    api.onboard.mockResolvedValue({
      user: { id: 'u-new', email: 'ana@acme.io' },
      created: true,
      membership: {},
      invite: {
        id: 'i9',
        expires_at: '2030-01-08T00:00:00Z',
        delivery: 'link',
        token: 'olvi_sel_secret',
      },
    })
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await user.click(await screen.findByRole('button', { name: 'Invite' }))
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText(/^Email/), 'ana@acme.io')
    await user.click(
      within(dialog).getByRole('button', { name: 'Create invitation' }),
    )
    await waitFor(() => expect(api.onboard).toHaveBeenCalledTimes(1))
    expect(api.onboard.mock.calls[0][0]).toMatchObject({
      email: 'ana@acme.io',
      mode: 'invite',
      delivery: 'link',
    })
    expect(api.onboard.mock.calls[0][0].password).toBeUndefined()

    const link = `${window.location.origin}/accept-invite#token=olvi_sel_secret`
    const field = await within(dialog).findByLabelText('Invitation link')
    expect(field).toHaveValue(link)
    expect(field).toHaveAttribute('readonly')
    expect(within(dialog).getByText(/works only once/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Copy link' }))
    expect(await navigator.clipboard.readText()).toBe(link)
    expect(
      await within(dialog).findByRole('button', { name: 'Copied' }),
    ).toBeInTheDocument()
  })

  it('with a mailer the invitation is mailed and no link comes back', async () => {
    api.onboard.mockResolvedValue({
      user: { id: 'u-new', email: 'ana@acme.io' },
      created: true,
      membership: {},
      invite: {
        id: 'i9',
        expires_at: '2030-01-08T00:00:00Z',
        delivery: 'sent',
      },
    })
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await user.click(await screen.findByRole('button', { name: 'Invite' }))
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText(/^Email/), 'ana@acme.io')
    await user.click(
      within(dialog).getByRole('button', { name: 'Create invitation' }),
    )
    expect(
      await within(dialog).findByText(/An invitation was sent to ana@acme.io/),
    ).toBeInTheDocument()
    expect(api.onboard.mock.calls[0][0].delivery).toBeUndefined()
    expect(within(dialog).queryByLabelText('Invitation link')).toBeNull()
  })

  it("the engine's 409 reads in the form when server-info had not said so", async () => {
    api.onboard.mockRejectedValue(
      new ApiError(
        409,
        'invite_delivery_unavailable',
        'auth: no invitation mailer is configured',
      ),
    )
    const { user, dialog } = await openModes()
    await user.click(
      screen.getByRole('option', { name: 'Send an email invitation' }),
    )
    await user.type(within(dialog).getByLabelText(/^Email/), 'ana@acme.io')
    await user.click(
      within(dialog).getByRole('button', { name: 'Create invitation' }),
    )
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'no invitation mailer is configured',
    )
  })

  it('a pending invitation is mailed again with a mailer, and gets a new link without one', async () => {
    api.listInvites.mockResolvedValue({ items: [invite], has_more: false })
    wrap(<PeopleTab />)
    await screen.findByText(invite.email)
    expect(screen.getByRole('button', { name: 'Resend' })).toBeEnabled()
    expect(screen.queryByRole('button', { name: 'New link' })).toBeNull()

    cleanup()
    serverInfo.data = { invite_delivery_unavailable: true }
    api.resendInvite.mockResolvedValue({
      id: 'i1',
      expires_at: '2030-01-08T00:00:00Z',
      delivery: 'link',
      token: 'olvi_sel_rotated',
    })
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await screen.findByText(invite.email)
    expect(screen.queryByRole('button', { name: 'Resend' })).toBeNull()
    await user.click(screen.getByRole('button', { name: 'New link' }))
    await waitFor(() => expect(api.resendInvite).toHaveBeenCalledTimes(1))
    expect(api.resendInvite.mock.calls[0]).toEqual([
      'i1',
      'link',
      { tenant: 't1' },
    ])
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByLabelText('Invitation link')).toHaveValue(
      `${window.location.origin}/accept-invite#token=olvi_sel_rotated`,
    )
    expect(
      within(dialog).getByText(/The link made before no longer works/),
    ).toBeInTheDocument()
  })
})

describe('PeopleTab — the language bundles the tests walk', () => {
  it('holds every shipped language', () => {
    expect(Object.keys(consoleLocales).sort()).toEqual(
      [...LANGUAGE_CODES].sort(),
    )
  })
})

describe('PeopleTab — the TOTP reset names what it shows', () => {
  // A speech user says the text on the button: its name must hold it, in one run
  // (WCAG 2.5.3, axe label-content-name-mismatch), in every language.
  it.each(Object.entries(consoleLocales))('%s', (_language, bundle) => {
    const { totpReset, totpResetLabel } = bundle.members
    expect(totpResetLabel.replace('{{email}}', 'ana@example.com')).toContain(
      totpReset,
    )
  })
})

describe('PeopleTab — role names are translated', () => {
  // Spanish showed "Admin" and "Owner", Italian "Admin": English words in a translated table.
  it.each(
    Object.entries(consoleLocales).filter(([language]) => language !== 'en'),
  )('%s', (_language, bundle) => {
    for (const role of [
      'viewer',
      'member',
      'editor',
      'admin',
      'owner',
    ] as const) {
      expect(bundle.members.roles[role]).not.toBe(en.members.roles[role])
    }
  })
})

describe('PeopleTab — find people and suspend them (A4 rows 4.1, 4.7)', () => {
  const bob = {
    ...member,
    user_id: 'u2',
    email: 'bob@acme.io',
    display_name: 'Bob',
    status: 'suspended',
    external_id: undefined,
    sso_only: false,
    role: 'editor',
  }
  const ada = { ...member, external_id: undefined, sso_only: false }

  it('narrows the roster by search and by status', async () => {
    edition.business = true
    api.memberRoster.mockResolvedValue({ items: [ada, bob], has_more: false })
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await screen.findByText(ada.email)
    await user.type(
      screen.getByRole('searchbox', { name: 'Search people' }),
      'bob',
    )
    expect(screen.queryByText(ada.email)).toBeNull()
    expect(screen.getByText(bob.email)).toBeTruthy()
    await user.clear(screen.getByRole('searchbox', { name: 'Search people' }))
    await user.click(screen.getByRole('combobox', { name: 'Filter by status' }))
    await user.click(await screen.findByRole('option', { name: 'Suspended' }))
    expect(screen.queryByText(ada.email)).toBeNull()
    expect(screen.getByText(bob.email)).toBeTruthy()
  })

  it('suspends an active person after confirmation and reactivates a suspended one', async () => {
    edition.business = true
    api.memberRoster.mockResolvedValue({ items: [ada, bob], has_more: false })
    api.setMemberSuspended.mockResolvedValue(undefined)
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await screen.findByText(ada.email)
    await openRowActions(user, ada.email)
    await user.click(
      await screen.findByRole('menuitem', { name: `Suspend ${ada.email}` }),
    )
    await user.click(await screen.findByRole('button', { name: 'Suspend' }))
    await waitFor(() =>
      expect(api.setMemberSuspended).toHaveBeenCalledWith('u1', true, {
        tenant: 't1',
      }),
    )

    await openRowActions(user, bob.email)
    await user.click(
      await screen.findByRole('menuitem', { name: `Reactivate ${bob.email}` }),
    )
    await waitFor(() =>
      expect(api.setMemberSuspended).toHaveBeenCalledWith('u2', false, {
        tenant: 't1',
      }),
    )
  })

  it('shows what to replace for a suspended person, and offers it for no active one', async () => {
    edition.business = true
    api.memberRoster.mockResolvedValue({ items: [ada, bob], has_more: false })
    api.memberToReplace.mockResolvedValue({
      session_secrets: [],
      vault_items: ['Payroll / portal'],
      removed_at: '2026-11-16T10:00:00Z',
    })
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await screen.findByText(ada.email)
    await openRowActions(user, ada.email)
    expect(
      screen.queryByRole('menuitem', {
        name: `What to replace for ${ada.email}`,
      }),
    ).toBeNull()
    await user.keyboard('{Escape}')

    await openRowActions(user, bob.email)
    await user.click(
      await screen.findByRole('menuitem', {
        name: `What to replace for ${bob.email}`,
      }),
    )
    const dialog = await screen.findByRole('dialog', {
      name: `What to replace now that ${bob.email} has left`,
    })
    expect(
      await within(dialog).findByText('Payroll / portal'),
    ).toBeInTheDocument()
    expect(api.memberToReplace).toHaveBeenCalledWith(
      'u2',
      expect.objectContaining({ tenant: 't1' }),
    )
  })

  it('never offers to suspend the only owner of the whole organization', async () => {
    edition.business = true
    const owner = {
      ...ada,
      user_id: 'u-owner',
      email: 'owner@acme.io',
      role: 'owner',
      workspace_ids: [],
    }
    const confined = {
      ...owner,
      user_id: 'u-o2',
      email: 'o2@acme.io',
      workspace_ids: ['ws1'],
    }
    api.memberRoster.mockResolvedValue({
      items: [owner, confined],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await openRowActions(user, owner.email)
    expect(
      screen.queryByRole('menuitem', { name: `Suspend ${owner.email}` }),
    ).toBeNull()
    await user.keyboard('{Escape}')
    await openRowActions(user, confined.email)
    expect(
      screen.getByRole('menuitem', { name: `Suspend ${confined.email}` }),
    ).toBeInTheDocument()
  })

  it('offers no suspension in Community', async () => {
    api.memberRoster.mockResolvedValue({ items: [ada], has_more: false })
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await screen.findByText(ada.email)
    await openRowActions(user, ada.email)
    expect(
      screen.queryByRole('menuitem', { name: `Suspend ${ada.email}` }),
    ).toBeNull()
    expect(
      screen.queryByRole('checkbox', { name: 'Select every person shown' }),
    ).toBeNull()
  })
})

describe('PeopleTab — an edition adds ways to add people (A4 row 4.2)', () => {
  it('shows an added action beside Invite, only with its permission', async () => {
    panels.peopleActions = [
      {
        id: 'import',
        permission: 'membership:write',
        Component: () => <button type="button">Import from a file</button>,
      },
    ]
    wrap(<PeopleTab />)
    expect(
      await screen.findByRole('button', { name: 'Import from a file' }),
    ).toBeTruthy()

    cleanup()
    authState.can = (p: string) => p !== 'membership:write'
    wrap(<PeopleTab />)
    await screen.findByText('No active members.')
    expect(
      screen.queryByRole('button', { name: 'Import from a file' }),
    ).toBeNull()
  })
})

describe('invitation roles', () => {
  it('offers an administrator only roles within their ceiling', async () => {
    authState.isSuperadmin = false
    authState.activeRole = 'admin'
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await user.click(await screen.findByRole('button', { name: 'Invite' }))
    await user.click(
      within(screen.getByRole('dialog')).getByRole('combobox', {
        name: 'Role',
      }),
    )
    expect(
      screen.queryByRole('option', { name: /owner/i }),
    ).not.toBeInTheDocument()
    expect(screen.getAllByRole('option')).toHaveLength(3)
  })

  it.each(Object.entries(consoleLocales))(
    'uses %s role labels in the invitation form and pending list',
    async (language, words) => {
      await i18n.changeLanguage(language)
      try {
        api.listInvites.mockResolvedValue({
          ...emptyList,
          items: [
            {
              id: 'i1',
              email: 'invitee@example.com',
              role: 'editor',
              expires_at: '2030-01-01T00:00:00Z',
            },
          ],
        })
        const user = userEvent.setup()
        wrap(<PeopleTab />)
        const row = (await screen.findByText('invitee@example.com')).closest(
          'tr',
        )!
        expect(within(row).getByText(words.members.roles.editor)).toBeVisible()
        await user.click(
          screen.getByRole('button', { name: words.people.onboard }),
        )
        await user.click(
          within(screen.getByRole('dialog')).getByRole('combobox', {
            name: words.people.role,
          }),
        )
        for (const role of ['viewer', 'editor', 'admin', 'owner'] as const) {
          expect(
            screen.getByRole('option', { name: words.members.roles[role] }),
          ).toBeVisible()
        }
      } finally {
        cleanup()
        await i18n.changeLanguage('en')
      }
    },
  )
})

it('names the People table and the lists beside it for assistive navigation', async () => {
  api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
  api.listInvites.mockResolvedValue({
    ...emptyList,
    items: [
      {
        id: 'i1',
        email: 'invitee@example.com',
        role: 'editor',
        expires_at: '2030-01-01T00:00:00Z',
      },
    ],
  })
  wrap(<PeopleTab />)
  expect(
    await screen.findByRole('table', { name: 'Active members' }),
  ).toBeVisible()
  expect(await screen.findByText('invitee@example.com')).toBeVisible()
  expect(screen.getAllByRole('table')).toHaveLength(1)
  expect(
    await screen.findByRole('list', { name: 'Installation administrators' }),
  ).toBeVisible()
})

// dev (CS-15), journey 9 Engineer step 2: an administrator of people opens, from a
// member's row, what that person reaches.
describe('PeopleTab: what a member reaches', () => {
  it("opens from the row menu and reads that person's reach", async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    serverInfo.data = { licensed_edition: 'engineer' }
    const get = vi.spyOn(http, 'get').mockResolvedValue({
      subject: {
        kind: 'user',
        ref: 'u1',
        name: 'Ada Lovelace',
        state: 'active',
      },
      closed: [],
      folders: [],
      providers: [],
      secrets: [],
      mcp_servers: [],
    })
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await openRowActions(user, 'ada@acme.io')
    if (!EDITION_SLOTS.ReachPanel) {
      expect(
        screen.queryByRole('menuitem', { name: 'What ada@acme.io reaches' }),
      ).toBeNull()
      expect(get).not.toHaveBeenCalledWith(
        '/v1/console/reach',
        expect.anything(),
      )
      get.mockRestore()
      return
    }
    await user.click(
      await screen.findByRole('menuitem', { name: 'What ada@acme.io reaches' }),
    )
    expect(
      await screen.findByRole('heading', { name: 'What Ada Lovelace reaches' }),
    ).toBeInTheDocument()
    expect(get).toHaveBeenCalledWith('/v1/console/reach', {
      query: { subject_kind: 'user', subject_ref: 'u1' },
    })
    get.mockRestore()
  })
})

// scripts/check-tenant-bound-writes.sh: a write paused offline and resumed
// after a tenant switch goes out with the tenant that started it, never the
// new one. The switch moves useAuth only: the step-up owner reads the tenant
// store, which in the product refuses such a resume outright, so here the
// request itself is what is proven to carry the origin tenant.
describe('PeopleTab — a paused write keeps its tenant', () => {
  afterEach(() => {
    onlineManager.setOnline(true)
    authState.activeTenant = 't1'
  })

  /** Mounts the tab; the returned step switches to t2 and comes back online. */
  function mountSwitchable() {
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const tree = () => (
      <QueryClientProvider client={qc}>
        <PeopleTab />
      </QueryClientProvider>
    )
    const view = render(tree())
    return () => {
      authState.activeTenant = 't2'
      view.rerender(tree())
      act(() => onlineManager.setOnline(true))
    }
  }

  it('removes the member in the tenant that asked', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    api.removeMember.mockResolvedValue(undefined)
    const user = userEvent.setup()
    const resumeInT2 = mountSwitchable()
    await openRowActions(user, 'ada@acme.io')
    await user.click(
      screen.getByRole('menuitem', {
        name: /remove ada@acme\.io from the organization/i,
      }),
    )
    const dialog = await screen.findByRole('dialog', {
      name: /remove from organization/i,
    })
    onlineManager.setOnline(false)
    await user.click(within(dialog).getByRole('button', { name: /^remove$/i }))
    expect(api.removeMember).not.toHaveBeenCalled()

    resumeInT2()
    await waitFor(() =>
      expect(api.removeMember).toHaveBeenCalledWith('u1', { tenant: 't1' }),
    )
    expect(api.removeMember).not.toHaveBeenCalledWith('u1', { tenant: 't2' })
  })

  it('revokes the invitation in the tenant that asked', async () => {
    api.listInvites.mockResolvedValue({
      items: [
        {
          id: 'i1',
          email: 'grace@acme.io',
          tenant: 't1',
          role: 'member',
          expires_at: '2030-01-01T00:00:00Z',
          created_at: '2026-01-01T00:00:00Z',
        },
      ],
      has_more: false,
    })
    api.revokeInvite.mockResolvedValue(undefined)
    const user = userEvent.setup()
    const resumeInT2 = mountSwitchable()
    await screen.findByText('grace@acme.io')
    await user.click(screen.getByRole('button', { name: /^revoke$/i }))
    const dialog = await screen.findByRole('dialog', {
      name: /revoke invitation/i,
    })
    onlineManager.setOnline(false)
    await user.click(within(dialog).getByRole('button', { name: /^revoke$/i }))
    expect(api.revokeInvite).not.toHaveBeenCalled()

    resumeInT2()
    await waitFor(() =>
      expect(api.revokeInvite).toHaveBeenCalledWith('i1', { tenant: 't1' }),
    )
    expect(api.revokeInvite).not.toHaveBeenCalledWith('i1', { tenant: 't2' })
  })

  it('ends the sign-ins in the tenant that asked', async () => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    api.endMemberSessions.mockResolvedValue(undefined)
    const user = userEvent.setup()
    const resumeInT2 = mountSwitchable()
    await openRowActions(user, 'ada@acme.io')
    await user.click(
      await screen.findByRole('menuitem', {
        name: /end sign-ins for ada@acme\.io/i,
      }),
    )
    const dialog = await screen.findByRole('dialog', {
      name: /end sign-ins for ada@acme\.io/i,
    })
    onlineManager.setOnline(false)
    await user.click(
      within(dialog).getByRole('button', { name: /^end sign-ins$/i }),
    )
    expect(api.endMemberSessions).not.toHaveBeenCalled()

    resumeInT2()
    await waitFor(() =>
      expect(api.endMemberSessions).toHaveBeenCalledWith(
        'u1',
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
    expect(api.endMemberSessions).not.toHaveBeenCalledWith(
      'u1',
      expect.objectContaining({ tenant: 't2' }),
    )
  })

  it('resets the TOTP factor in the tenant that asked', async () => {
    api.memberRoster.mockResolvedValue({
      items: [{ ...member, sso_only: false, external_id: undefined }],
      has_more: false,
    })
    api.resetMemberTOTP.mockResolvedValue({ ok: true })
    const user = userEvent.setup()
    const resumeInT2 = mountSwitchable()
    await openRowActions(user, 'ada@acme.io')
    await user.click(
      await screen.findByRole('menuitem', {
        name: /reset totp for ada@acme\.io/i,
      }),
    )
    const dialog = await screen.findByRole('dialog', {
      name: /reset this member's totp factor/i,
    })
    onlineManager.setOnline(false)
    await user.click(
      within(dialog).getByRole('button', { name: /^reset totp$/i }),
    )
    expect(api.resetMemberTOTP).not.toHaveBeenCalled()

    resumeInT2()
    await waitFor(() =>
      expect(api.resetMemberTOTP).toHaveBeenCalledWith('u1', { tenant: 't1' }),
    )
    expect(api.resetMemberTOTP).not.toHaveBeenCalledWith('u1', {
      tenant: 't2',
    })
  })
})

it('displays a pending local invite as Invited instead of Single sign-on · Active without IdP notice', async () => {
  api.listInvites.mockResolvedValue({
    items: [
      {
        id: 'inv-1',
        email: 'pending@acme.io',
        role: 'member',
        created_at: '2026-06-03T12:00:00Z',
        expires_at: '2026-06-10T12:00:00Z',
      },
    ],
    has_more: false,
  })
  api.memberRoster.mockResolvedValue({
    items: [
      {
        ...member,
        user_id: 'u-pending',
        email: 'pending@acme.io',
        display_name: '',
        sso_only: false,
        external_id: undefined,
        status: 'active',
        active_sessions: 0,
      },
    ],
    has_more: false,
  })
  wrap(<PeopleTab />)
  const table = await screen.findByRole('table', { name: 'Active members' })
  const row = within(table).getByText('pending@acme.io').closest('tr')!
  expect(within(row).getByRole('button', { name: 'Revoke' })).toBeVisible()
  expect(within(row).getByText('Invited')).toBeVisible()
  expect(within(row).queryByText('Single sign-on')).toBeNull()
  expect(within(row).queryByText('Active')).toBeNull()
  expect(screen.queryByText(en.members.externalManagedNotice)).toBeNull()
})

// The count under the table reads as the rows do: a member whose invitation is pending
// is counted Invited, not Active.
it('counts a pending local invite as Invited, not Active, under the table', async () => {
  api.listInvites.mockResolvedValue({
    items: [
      {
        id: 'inv-1',
        email: 'pending@acme.io',
        role: 'member',
        created_at: '2026-06-03T12:00:00Z',
        expires_at: '2026-06-10T12:00:00Z',
      },
    ],
    has_more: false,
  })
  api.memberRoster.mockResolvedValue({
    items: [
      { ...member, sso_only: false, external_id: undefined, status: 'active' },
      {
        ...member,
        user_id: 'u-2',
        email: 'bo@acme.io',
        sso_only: false,
        external_id: undefined,
        status: 'active',
      },
      {
        ...member,
        user_id: 'u-pending',
        email: 'pending@acme.io',
        display_name: '',
        sso_only: false,
        external_id: undefined,
        status: 'active',
        active_sessions: 0,
      },
    ],
    has_more: false,
  })
  wrap(<PeopleTab />)
  expect(await screen.findByTestId('members-foot')).toHaveTextContent(
    'Members: 3 · Active: 2 · Invited: 1',
  )
})
