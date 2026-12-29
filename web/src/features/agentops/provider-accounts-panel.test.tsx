// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The provider-account journey: list the tenant's named accounts, open one, and adopt
// an existing provider profile under an explicit name or a server-generated one. What
// these cases pin is the contract with the engine, not the paint: which control issues
// which request with which body; that a tier the principal lacks issues no request (the
// control is not there); that success is announced only after the engine answered; that
// a refusal changes nothing; that a list with more pages says so; and that nothing read
// or half-done under one tenant or credential is painted under the next.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const auth = vi.hoisted(() => ({
  activeTenant: 't1' as string | null,
  perms: new Set<string>(),
  principal: 'u1',
  superadmin: false,
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: auth.activeTenant,
    can: (p: string) => auth.perms.has(p),
    isSuperadmin: auth.superadmin,
    principal: { user_id: auth.principal, aal: 1 },
  }),
}))
const toast = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
  info: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast, Toaster: () => null }))

const api = vi.hoisted(() => ({
  listAccounts: vi.fn(),
  getAccount: vi.fn(),
  adoptAccount: vi.fn(),
  patchAccountMetadata: vi.fn(),
  listProfiles: vi.fn(),
  getProfile: vi.fn(),
  listBindings: vi.fn(),
  listRuns: vi.fn(),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return { ...real, agentOpsApi: { ...(real.agentOpsApi as object), ...api } }
})
// The console the Community export builds: no folder fills the edition seam.
vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: {} }))
vi.mock('@/features/identity/assurance', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  StepUpPanel: ({ action }: { action: string }) => (
    <span>{`step-up ceremony:${action}`}</span>
  ),
}))

const signIn = vi.hoisted(() => ({
  status: vi.fn(),
  start: vi.fn(),
  code: vi.fn(),
  get: vi.fn(),
  cancel: vi.fn(),
}))
vi.mock('@/features/first-hour/api', async (orig) => ({
  ...((await orig()) as object),
  signInApi: signIn,
}))

import { ApiError, NetworkError } from '@/lib/api/errors'
import { useSessionStore } from '@/stores/session'
import { findRawI18nKeys } from '@/test/i18n-keys'
import { readAgain } from '@/test/read-again'
import { ProviderAccountsPanel } from './provider-accounts-panel'
import type {
  ProviderAccountDTO,
  ProviderProfileDTO,
} from '@/lib/api/sessions/types'

const AR = 'sessions:account:read'
const AW = 'sessions:account:write'
const PR = 'sessions:profile:read'

const account = (
  ref: string,
  name: string,
  over: Partial<ProviderAccountDTO> = {},
): ProviderAccountDTO => ({
  account_ref: ref,
  name,
  driver: 'claude',
  environment_ref: 'xenv_1',
  state: 'active',
  home_mode: 'adopted',
  home_generation: 0,
  home_relative: '',
  isolation_level: 'shared',
  auth_source: 'provider_account_home',
  identity: '',
  identity_source: 'none',
  created_at: '2026-09-01T10:00:00Z',
  updated_at: '2026-09-01T10:00:00Z',
  ...over,
})
const workClaude = account('ppf_a', 'work-claude')
const reviewCodex = account('ppf_c', 'review-codex', {
  driver: 'codex',
  // A relative home an older or newer engine might send: never painted.
  home_relative: 'tenant-1/xenv_1/ppf_c',
})
const adopted = account('ppf_b', 'claude-b')
const otherTenant = account('ppf_t2', 'other-tenant-account')

const profile = (
  ref: string,
  display_name: string,
  state = 'active',
): ProviderProfileDTO => ({
  profile_ref: ref,
  driver: 'claude',
  environment_ref: 'xenv_1',
  display_name,
  state,
  local_environment: true,
  operable: true,
})

const page = <T,>(items: T[], more?: string) =>
  more === undefined
    ? { items, has_more: false }
    : { items, has_more: true, cursor: more }

function deferred<T>() {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

function grant(...perms: string[]) {
  auth.perms = new Set(perms)
}

/** A FRESH element per render, so a boundary change reaches the tree like the real
 *  AuthContext delivers it. */
function wrap() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const tree = () => (
    <QueryClientProvider client={qc}>
      <ProviderAccountsPanel />
    </QueryClientProvider>
  )
  const ui = render(tree())
  return { qc, rerender: () => ui.rerender(tree()), container: ui.container }
}

async function openAdopt(user: ReturnType<typeof userEvent.setup>) {
  await user.click(
    await screen.findByRole('button', { name: 'Name a profile as an account' }),
  )
  return screen.findByRole('dialog', { name: 'Name a profile as an account' })
}

beforeEach(() => {
  vi.clearAllMocks()
  auth.activeTenant = 't1'
  auth.principal = 'u1'
  auth.superadmin = false
  grant(AR, AW)
  useSessionStore.setState({
    csrfToken: 'olvs_first',
    sessionId: 'sid-1',
    expiresAt: '2030-01-01T00:00:00Z',
  })
  api.listAccounts.mockResolvedValue(page([workClaude, reviewCodex]))
  api.getAccount.mockImplementation(async (ref: string) => {
    const hit = [workClaude, reviewCodex, adopted].find(
      (a) => a.account_ref === ref,
    )
    if (!hit) throw new ApiError(404, 'not_found', 'provider account not found')
    return hit
  })
  api.listProfiles.mockResolvedValue(page([]))
})

describe('ProviderAccountsPanel — the list', () => {
  it('lists the accounts the engine returned, states their isolation, and paints no home', async () => {
    wrap()
    expect(
      await screen.findByRole('button', { name: 'work-claude' }),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'review-codex' }),
    ).toBeInTheDocument()
    expect(screen.getAllByText('Shared')).toHaveLength(2)
    expect(screen.queryByText(/tenant-1\/xenv_1/)).not.toBeInTheDocument()
    // One bounded first page, under a signal the boundary can abort.
    expect(api.listAccounts).toHaveBeenCalledOnce()
    const [params, opts] = api.listAccounts.mock.calls[0]
    expect((params as { cursor?: string } | undefined)?.cursor).toBeUndefined()
    expect((opts as { signal?: AbortSignal }).signal).toBeInstanceOf(
      AbortSignal,
    )
    // Reading accounts reads nothing else.
    expect(api.listProfiles).not.toHaveBeenCalled()
    expect(api.listRuns).not.toHaveBeenCalled()
  })

  // The plan each account's tool reports, as its vendor names it (Claude Max, ChatGPT Plus).
  it('names the plan of each account, as its tool reports it', async () => {
    api.listAccounts.mockResolvedValue(
      page([
        account('ppf_a', 'work-claude', { plan: 'max' }),
        account('ppf_c', 'review-codex', { driver: 'codex', plan: 'plus' }),
      ]),
    )
    wrap()
    const claude = (
      await screen.findByRole('button', { name: 'work-claude' })
    ).closest('tr') as HTMLElement
    expect(within(claude).getByText('Claude Max')).toBeInTheDocument()
    const codex = screen
      .getByRole('button', { name: 'review-codex' })
      .closest('tr') as HTMLElement
    expect(within(codex).getByText('ChatGPT Plus')).toBeInTheDocument()
  })

  it('names each tool by its product name and shows a server column only when the list spans servers', async () => {
    const env = 'xenv_01a15d5f-51fc-7739-93b3-9ea041cc5757'
    api.listAccounts.mockResolvedValue(
      page([
        account('ppf_a', 'work-claude', { environment_ref: env }),
        account('ppf_c', 'review-codex', {
          driver: 'codex',
          environment_ref: env,
        }),
      ]),
    )
    wrap()
    await screen.findByRole('button', { name: 'work-claude' })
    // One server: the raw id is no column, and the driver key reads as the tool.
    expect(screen.getByText('Claude Code')).toBeInTheDocument()
    expect(screen.getByText('Codex')).toBeInTheDocument()
    expect(screen.queryByText('claude')).not.toBeInTheDocument()
    expect(screen.queryByText(env)).not.toBeInTheDocument()
    expect(
      screen.queryByRole('columnheader', { name: 'Server' }),
    ).not.toBeInTheDocument()
    cleanup()

    // Two servers: the column appears with the short tail, the whole id on hover.
    api.listAccounts.mockResolvedValue(
      page([
        account('ppf_a', 'work-claude', { environment_ref: env }),
        account('ppf_d', 'far-claude', {
          environment_ref: 'xenv_01a15d5f-0000-7000-8000-00000000beef',
        }),
      ]),
    )
    wrap()
    await screen.findByRole('button', { name: 'far-claude' })
    expect(
      screen.getByRole('columnheader', { name: 'Server' }),
    ).toBeInTheDocument()
    expect(screen.queryByText(env)).not.toBeInTheDocument()
    expect(screen.getByTitle(env)).toHaveTextContent('…9ea041cc5757')
  })

  it('an empty answer is a complete empty list and says who may adopt', async () => {
    api.listAccounts.mockResolvedValue(page([]))
    grant(AR)
    wrap()
    expect(await screen.findByText('No provider accounts')).toBeInTheDocument()
    expect(
      screen.getByText(/Your role cannot name a profile as an account/),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Name a profile as an account' }),
    ).not.toBeInTheDocument()
  })

  it('an empty answer offers the adopt verb to a writer', async () => {
    api.listAccounts.mockResolvedValue(page([]))
    wrap()
    expect(await screen.findByText('No provider accounts')).toBeInTheDocument()
    expect(
      screen.getByText(/name a profile you already have as an account/),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Name a profile as an account' }),
    ).toBeInTheDocument()
  })

  it('a paginated answer says more exist and loads the next page only on request', async () => {
    api.listAccounts
      .mockResolvedValueOnce(page([workClaude], 'c-2'))
      .mockResolvedValueOnce(page([reviewCodex]))
    const user = userEvent.setup()
    wrap()
    await screen.findByRole('button', { name: 'work-claude' })
    // Never a silent first page: the screen says the list goes on.
    expect(screen.getByText(/Shown so far: 1\./)).toBeInTheDocument()
    expect(api.listAccounts).toHaveBeenCalledOnce()
    await user.click(screen.getByRole('button', { name: 'Load more' }))
    expect(
      await screen.findByRole('button', { name: 'review-codex' }),
    ).toBeInTheDocument()
    expect(api.listAccounts).toHaveBeenCalledTimes(2)
    expect(api.listAccounts.mock.calls[1][0]).toEqual({ cursor: 'c-2' })
    // The last page answered has_more=false: the notice and the control leave.
    expect(screen.queryByText(/Shown so far/)).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Load more' }),
    ).not.toBeInTheDocument()
  })

  it('a failed next page keeps the loaded rows, says the list is incomplete, and retries on request', async () => {
    api.listAccounts
      .mockResolvedValueOnce(page([workClaude], 'c-2'))
      .mockRejectedValueOnce(new ApiError(500, 'internal', 'boom'))
      .mockResolvedValueOnce(page([reviewCodex]))
    const user = userEvent.setup()
    wrap()
    await screen.findByRole('button', { name: 'work-claude' })
    await user.click(screen.getByRole('button', { name: 'Load more' }))
    expect(
      await screen.findByText(/The next page of accounts could not be read\./),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'work-claude' }),
    ).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Load more' }))
    expect(
      await screen.findByRole('button', { name: 'review-codex' }),
    ).toBeInTheDocument()
    expect(api.listAccounts.mock.calls[2][0]).toEqual({ cursor: 'c-2' })
    expect(screen.queryByText(/could not be read/)).toBeNull()
  })

  it('a refused list is calm and shows no account', async () => {
    api.listAccounts.mockRejectedValue(
      new ApiError(403, 'forbidden', 'workspace confined'),
    )
    wrap()
    // The calm refusal (a status, not an alert): never an error, never an empty list.
    expect(
      await screen.findByText('You do not have access to this.'),
    ).toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
    expect(screen.queryByText('No provider accounts')).not.toBeInTheDocument()
  })

  it('a failed list is an error with a retry, never an empty list', async () => {
    api.listAccounts
      .mockRejectedValueOnce(new ApiError(500, 'internal', 'boom', 'req-9'))
      .mockResolvedValueOnce(page([workClaude]))
    const user = userEvent.setup()
    wrap()
    const alert = await screen.findByRole('alert')
    expect(within(alert).getByText('req-9')).toBeInTheDocument()
    expect(screen.queryByText('No provider accounts')).not.toBeInTheDocument()
    await user.click(within(alert).getByRole('button', { name: 'Retry' }))
    expect(
      await screen.findByRole('button', { name: 'work-claude' }),
    ).toBeInTheDocument()
  })
})

describe('ProviderAccountsPanel — a subscription the upgrade kept to one person', () => {
  it('marks it in the list and names, in its sheet, who needs a seat of their own', async () => {
    const shared = account('ppf_s', 'team-claude', {
      seat_needed_by: [
        { scope_tree: 'user_group', scope_ref: 'grp_sales' },
        { scope_tree: 'user', scope_ref: 'usr_luis' },
      ],
    })
    api.listAccounts.mockResolvedValue(page([shared, workClaude]))
    api.getAccount.mockResolvedValue(shared)
    const user = userEvent.setup()
    wrap()
    const row = (
      await screen.findByRole('button', { name: 'team-claude' })
    ).closest('tr')!
    expect(within(row).getByText('Needs seats')).toBeInTheDocument()
    const other = screen
      .getByRole('button', { name: 'work-claude' })
      .closest('tr')!
    expect(within(other).queryByText('Needs seats')).toBeNull()

    await user.click(screen.getByRole('button', { name: 'team-claude' }))
    const sheet = await screen.findByRole('dialog')
    expect(
      await within(sheet).findByText("One person's seat"),
    ).toBeInTheDocument()
    expect(within(sheet).getByText('Group grp_sales')).toBeInTheDocument()
    expect(within(sheet).getByText('Person usr_luis')).toBeInTheDocument()
    expect(findRawI18nKeys(sheet)).toEqual([])
  })
})

describe('ProviderAccountsPanel — one account', () => {
  // V11, U7: the account's sheet names every window its tool reported, with when it resets.
  it("lists each window in the account's sheet with when it resets", async () => {
    const used = account('ppf_a', 'work-claude', {
      usage: [
        {
          window: 'five_hour',
          label: '5-hour',
          utilization: 42,
          resets_at: '2030-01-01T16:41:00Z',
          observed_at: '2026-11-21T09:00:00Z',
        },
      ],
    })
    api.listAccounts.mockResolvedValue(page([used]))
    api.getAccount.mockResolvedValue(used)
    const user = userEvent.setup()
    wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    const sheet = await screen.findByRole('dialog')
    expect(await within(sheet).findByText('5-hour 42%')).toBeInTheDocument()
    expect(within(sheet).getByText(/^Resets /)).toBeInTheDocument()
  })

  it('opens from the keyboard and shows the fresh point read, with nothing guessed', async () => {
    const user = userEvent.setup()
    wrap()
    const open = await screen.findByRole('button', { name: 'work-claude' })
    open.focus()
    await user.keyboard('{Enter}')
    const sheet = await screen.findByRole('dialog')
    await waitFor(() =>
      expect(api.getAccount).toHaveBeenCalledWith(
        'ppf_a',
        expect.objectContaining({ signal: expect.any(AbortSignal) }),
      ),
    )
    expect(
      within(sheet).getByRole('heading', { name: /work-claude/ }),
    ).toBeInTheDocument()
    expect(
      await within(sheet).findByText(
        'Not checked: nothing has asked the provider who is signed in.',
      ),
    ).toBeInTheDocument()
    expect(
      within(sheet).getByText(/It is not a dedicated, isolated home\./),
    ).toBeInTheDocument()
    expect(
      within(sheet).getByText('From an existing profile'),
    ).toBeInTheDocument()
    expect(
      within(sheet).getByText('ppf_a', { selector: 'dd, dd *' }),
    ).toBeInTheDocument()
  })

  it('a relative home in the answer is never painted in the detail either', async () => {
    const user = userEvent.setup()
    wrap()
    await user.click(
      await screen.findByRole('button', { name: 'review-codex' }),
    )
    const sheet = await screen.findByRole('dialog')
    await within(sheet).findByText('From an existing profile')
    expect(within(sheet).queryByText(/tenant-1\/xenv_1/)).toBeNull()
  })

  it("carries the profile it is and that profile's bindings, each under its own read tier", async () => {
    // An account IS a named profile (one reference): its settings and the sources bound
    // to it are part of its detail, not a page of their own.
    grant(AR, PR, 'sessions:profile-binding:read')
    api.getProfile.mockResolvedValue(profile('ppf_a', 'work-claude'))
    api.listBindings.mockResolvedValue(page([]))
    const user = userEvent.setup()
    wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    const sheet = await screen.findByRole('dialog')
    expect(
      await within(sheet).findByRole('heading', { name: 'Source bindings' }),
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(api.listBindings).toHaveBeenCalledWith(
        expect.objectContaining({ profile_ref: 'ppf_a' }),
        expect.anything(),
      ),
    )
    expect(api.getProfile).toHaveBeenCalledWith(
      'ppf_a',
      expect.objectContaining({ signal: expect.any(AbortSignal) }),
    )
  })

  it('shows the profile once: its own title and reference rows stay with the account', async () => {
    grant(AR, PR)
    api.getProfile.mockResolvedValue(profile('ppf_a', 'work-claude'))
    api.listBindings.mockResolvedValue(page([]))
    const user = userEvent.setup()
    wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    const sheet = await screen.findByRole('dialog')
    await within(sheet).findByText('Enabled here')
    expect(
      within(sheet).getAllByRole('heading', { name: /work-claude/ }),
    ).toHaveLength(1)
    // The account names its server once; the profile does not repeat it.
    expect(within(sheet).getAllByText('Server')).toHaveLength(1)
    // Without the binding tier no binding is asked for.
    expect(api.listBindings).not.toHaveBeenCalled()
  })

  it('a failed profile read says so with Retry, and Retry reads again', async () => {
    grant(AR, PR)
    api.getProfile.mockRejectedValueOnce(new Error('down'))
    api.getProfile.mockResolvedValue(profile('ppf_a', 'work-claude'))
    const user = userEvent.setup()
    wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    const sheet = await screen.findByRole('dialog')
    await user.click(
      await within(sheet).findByRole('button', { name: /retry/i }),
    )
    expect(await within(sheet).findByText('Enabled here')).toBeInTheDocument()
    expect(api.getProfile.mock.calls.length).toBeGreaterThanOrEqual(2)
  })

  it('a failed refetch keeps the profile detail it already shows', async () => {
    grant(AR, PR, 'sessions:profile-binding:read')
    api.getProfile.mockResolvedValueOnce(profile('ppf_a', 'work-claude'))
    api.getProfile.mockRejectedValue(new Error('down'))
    api.listBindings.mockResolvedValue(page([]))
    const user = userEvent.setup()
    const { qc } = wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    const sheet = await screen.findByRole('dialog')
    await within(sheet).findByRole('heading', { name: 'Source bindings' })
    await act(async () => {
      await qc.invalidateQueries()
    })
    await waitFor(() =>
      expect(api.getProfile.mock.calls.length).toBeGreaterThan(1),
    )
    expect(
      within(sheet).getByRole('heading', { name: 'Source bindings' }),
    ).toBeInTheDocument()
  })

  it('without the profile read tier the detail reads no profile and shows no bindings', async () => {
    grant(AR)
    const user = userEvent.setup()
    wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    const sheet = await screen.findByRole('dialog')
    await within(sheet).findByText('From an existing profile')
    expect(
      within(sheet).queryByRole('heading', { name: 'Source bindings' }),
    ).toBeNull()
    expect(api.getProfile).not.toHaveBeenCalled()
  })

  it('an account that is gone says so and shows no stale field', async () => {
    api.getAccount.mockRejectedValue(
      new ApiError(404, 'not_found', 'provider account not found'),
    )
    const user = userEvent.setup()
    wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    const sheet = await screen.findByRole('dialog')
    expect(
      await within(sheet).findByText(/This account was not found\./),
    ).toBeInTheDocument()
    expect(within(sheet).queryByText('From an existing profile')).toBeNull()
    expect(within(sheet).queryByText(/Not checked/)).toBeNull()
  })
})

describe('ProviderAccountsPanel — adopt', () => {
  it('an account-only writer adopts by reference under a generated name, and success waits for the answer', async () => {
    const answer = deferred<ProviderAccountDTO>()
    api.adoptAccount.mockReturnValue(answer.promise)
    const user = userEvent.setup()
    wrap()
    const dialog = await openAdopt(user)
    // No profile read: no picker and no profile request — the reference path is enough.
    expect(within(dialog).queryByRole('combobox')).toBeNull()
    expect(api.listProfiles).not.toHaveBeenCalled()
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Profile reference' }),
      'ppf_b',
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Name as account' }),
    )
    await waitFor(() => expect(api.adoptAccount).toHaveBeenCalledOnce())
    const [ref, body, scope] = api.adoptAccount.mock.calls[0]
    expect(ref).toBe('ppf_b')
    expect(body).toEqual({})
    expect(scope).toMatchObject({
      tenant: 't1',
      dispatchGuard: expect.any(Function),
    })
    // In flight: pending, announced as a status, and no success before the answer.
    expect(
      within(dialog).getByRole('button', { name: /Naming/ }),
    ).toBeDisabled()
    expect(
      within(dialog).getByText(/^Naming ppf_b as an account\./),
    ).toHaveAttribute('role', 'status')
    expect(toast.success).not.toHaveBeenCalled()
    await act(async () => {
      answer.resolve(adopted)
    })
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith(
        'Named as claude-b',
        undefined,
      ),
    )
    // The list is read again and the new account opens from the engine's answer.
    expect(api.listAccounts.mock.calls.length).toBeGreaterThanOrEqual(2)
    await waitFor(() =>
      expect(api.getAccount).toHaveBeenCalledWith('ppf_b', expect.anything()),
    )
    expect(
      await screen.findByRole('heading', { name: /claude-b/ }),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('dialog', { name: 'Name a profile as an account' }),
    ).not.toBeInTheDocument()
  })

  it('an explicit name travels exactly as typed', async () => {
    api.adoptAccount.mockResolvedValue(account('ppf_b', 'claude-1'))
    const user = userEvent.setup()
    wrap()
    const dialog = await openAdopt(user)
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Profile reference' }),
      'ppf_b',
    )
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Account name (optional)' }),
      'claude-1',
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Name as account' }),
    )
    await waitFor(() => expect(api.adoptAccount).toHaveBeenCalledOnce())
    expect(api.adoptAccount.mock.calls[0][1]).toEqual({ name: 'claude-1' })
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith(
        'Named as claude-1',
        undefined,
      ),
    )
  })

  it('a name conflict keeps the draft, shows the engine reason, and adds nothing', async () => {
    const reason =
      'account name "claude-1" is already taken in this environment; choose another name'
    api.adoptAccount.mockRejectedValue(new ApiError(409, 'conflict', reason))
    const user = userEvent.setup()
    wrap()
    const dialog = await openAdopt(user)
    const refBox = within(dialog).getByRole('textbox', {
      name: 'Profile reference',
    })
    const nameBox = within(dialog).getByRole('textbox', {
      name: 'Account name (optional)',
    })
    await user.type(refBox, 'ppf_b')
    await user.type(nameBox, 'claude-1')
    await user.click(
      within(dialog).getByRole('button', { name: 'Name as account' }),
    )
    const alert = await within(dialog).findByRole('alert')
    expect(alert).toHaveTextContent('The profile was not named as an account')
    expect(alert).toHaveTextContent(reason)
    expect(refBox).toHaveValue('ppf_b')
    expect(nameBox).toHaveValue('claude-1')
    expect(toast.success).not.toHaveBeenCalled()
    expect(api.listAccounts).toHaveBeenCalledOnce()
    expect(api.getAccount).not.toHaveBeenCalled()
  })

  it('a denied adoption changes nothing and says so', async () => {
    api.adoptAccount.mockRejectedValue(
      new ApiError(403, 'forbidden', 'forbidden'),
    )
    const user = userEvent.setup()
    wrap()
    const dialog = await openAdopt(user)
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Profile reference' }),
      'ppf_b',
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Name as account' }),
    )
    expect(
      await within(dialog).findByText(
        'Your role cannot add accounts in this organization. Nothing was changed.',
      ),
    ).toBeInTheDocument()
    expect(toast.warning).toHaveBeenCalled()
    expect(toast.success).not.toHaveBeenCalled()
    expect(api.listAccounts).toHaveBeenCalledOnce()
    expect(api.getAccount).not.toHaveBeenCalled()
  })

  // A 501 edition refusal reaches the feature's own error handler, which reported
  // everything the engine answered itself: the edition's one line must still be said.
  it('an adoption refused by edition says the edition line and no failure', async () => {
    api.adoptAccount.mockRejectedValue(
      new ApiError(501, 'business_required', 'requires Business'),
    )
    const user = userEvent.setup()
    wrap()
    const dialog = await openAdopt(user)
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Profile reference' }),
      'ppf_b',
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Name as account' }),
    )
    await waitFor(() => expect(toast.info).toHaveBeenCalledTimes(1))
    expect(within(dialog).queryByRole('alert')).toBeNull()
    expect(toast.warning).not.toHaveBeenCalled()
    expect(toast.error).not.toHaveBeenCalled()
    expect(toast.success).not.toHaveBeenCalled()
  })

  it('an unreachable engine leaves the outcome unknown: the draft closes, the accounts are read again, and a read-only check reconciles', async () => {
    api.adoptAccount.mockRejectedValue(new NetworkError('down'))
    api.getAccount
      .mockRejectedValueOnce(
        new ApiError(404, 'not_found', 'provider account not found'),
      )
      .mockResolvedValueOnce(adopted)
    const user = userEvent.setup()
    wrap()
    const dialog = await openAdopt(user)
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Profile reference' }),
      'ppf_b',
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Name as account' }),
    )
    // The draft may already have been applied: it closes, and the panel says so.
    expect(
      await screen.findByText(
        'Whether ppf_b became an account is not known here.',
      ),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('dialog', { name: 'Name a profile as an account' }),
    ).not.toBeInTheDocument()
    // The account list is read again, and the profile's account read answers now.
    await waitFor(() => expect(api.listAccounts).toHaveBeenCalledTimes(2))
    expect(
      await screen.findByText('At this read, ppf_b is not an account.'),
    ).toBeInTheDocument()
    expect(api.getAccount).toHaveBeenCalledWith('ppf_b', expect.anything())
    // Checking again is a read; the adopt is never sent twice.
    await user.click(screen.getByRole('button', { name: 'Check again' }))
    expect(
      await screen.findByText('At this read, ppf_b is the account claude-b.'),
    ).toBeInTheDocument()
    expect(api.adoptAccount).toHaveBeenCalledOnce()
    expect(toast.success).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Open account' }))
    expect(
      await screen.findByRole('heading', { name: /claude-b/ }),
    ).toBeInTheDocument()
  })

  it('a server failure is an unknown outcome as well, never a success or a refusal', async () => {
    api.adoptAccount.mockRejectedValue(
      new ApiError(502, 'bad_gateway', 'upstream unavailable', 'req-5'),
    )
    const user = userEvent.setup()
    wrap()
    const dialog = await openAdopt(user)
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Profile reference' }),
      'ppf_b',
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Name as account' }),
    )
    expect(
      await screen.findByText(
        'Whether ppf_b became an account is not known here.',
      ),
    ).toBeInTheDocument()
    expect(
      screen.queryByText('The profile was not named as an account'),
    ).toBeNull()
    await waitFor(() =>
      expect(api.getAccount).toHaveBeenCalledWith('ppf_b', expect.anything()),
    )
    expect(toast.success).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Dismiss' }))
    expect(
      screen.queryByText('Whether ppf_b became an account is not known here.'),
    ).toBeNull()
    expect(api.adoptAccount).toHaveBeenCalledOnce()
  })

  it('a reader without the write tier has no adopt control and sends nothing', async () => {
    grant(AR, PR)
    wrap()
    await screen.findByRole('button', { name: 'work-claude' })
    expect(
      screen.queryByRole('button', { name: 'Name a profile as an account' }),
    ).not.toBeInTheDocument()
    expect(api.adoptAccount).not.toHaveBeenCalled()
    expect(api.listProfiles).not.toHaveBeenCalled()
  })

  it('with profile read the picker lists loaded profiles, omits retired ones, marks known accounts, and says the list is partial', async () => {
    grant(AR, AW, PR)
    api.listAccounts.mockResolvedValue(page([workClaude]))
    api.listProfiles.mockResolvedValue(
      page(
        [
          profile('ppf_a', 'Home A'),
          profile('ppf_b', 'Home B'),
          profile('ppf_gone', 'Old home', 'retired'),
        ],
        'p-2',
      ),
    )
    api.adoptAccount.mockResolvedValue(adopted)
    const user = userEvent.setup()
    wrap()
    await screen.findByRole('button', { name: 'work-claude' })
    const dialog = await openAdopt(user)
    // The profile page has answered (has_more=true): the picker says it is partial.
    expect(
      await within(dialog).findByText(/Only the loaded profiles are listed\./),
    ).toBeInTheDocument()
    expect(api.listProfiles).toHaveBeenCalledOnce()
    expect(
      within(dialog).getByRole('button', { name: 'Load more profiles' }),
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole('combobox', { name: 'Profile' }))
    expect(
      await screen.findByRole('option', { name: /Home A.*already an account/ }),
    ).toHaveAttribute('aria-disabled', 'true')
    expect(screen.queryByRole('option', { name: /Old home/ })).toBeNull()
    expect(
      screen.getByRole('option', { name: 'Enter a reference…' }),
    ).toBeInTheDocument()
    await user.click(screen.getByRole('option', { name: /Home B/ }))
    await user.click(
      within(dialog).getByRole('button', { name: 'Name as account' }),
    )
    await waitFor(() => expect(api.adoptAccount).toHaveBeenCalledOnce())
    expect(api.adoptAccount.mock.calls[0][0]).toBe('ppf_b')
    expect(api.adoptAccount.mock.calls[0][1]).toEqual({})
  })

  it('the picker names a profile that is already an account by its account name, with its reference beside it', async () => {
    grant(AR, AW, PR)
    api.listAccounts.mockResolvedValue(page([workClaude]))
    api.listProfiles.mockResolvedValue(
      page([
        {
          profile_ref: 'ppf_acc',
          driver: 'claude',
          environment_ref: 'xenv_1',
          account_name: 'claude-b',
          state: 'active',
          local_environment: true,
          operable: true,
        },
      ]),
    )
    const user = userEvent.setup()
    wrap()
    await screen.findByRole('button', { name: 'work-claude' })
    const dialog = await openAdopt(user)
    await user.click(within(dialog).getByRole('combobox', { name: 'Profile' }))
    expect(
      await screen.findByRole('option', { name: /claude-b.*ppf_acc/ }),
    ).toBeInTheDocument()
  })

  it('while the profile page loads the picker says so and the reference path stays available', async () => {
    grant(AR, AW, PR)
    const profiles = deferred<{
      items: ProviderProfileDTO[]
      has_more: boolean
    }>()
    api.listProfiles.mockReturnValue(profiles.promise)
    api.adoptAccount.mockResolvedValue(adopted)
    const user = userEvent.setup()
    wrap()
    const dialog = await openAdopt(user)
    expect(within(dialog).getByText('Loading profiles…')).toHaveAttribute(
      'role',
      'status',
    )
    expect(
      within(dialog).getByRole('combobox', { name: 'Profile' }),
    ).toBeDisabled()
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Profile reference' }),
      'ppf_b',
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Name as account' }),
    )
    await waitFor(() => expect(api.adoptAccount).toHaveBeenCalledOnce())
    expect(api.adoptAccount.mock.calls[0][0]).toBe('ppf_b')
  })

  it('a failed profile read keeps the reference path open', async () => {
    grant(AR, AW, PR)
    api.listProfiles.mockRejectedValue(
      new ApiError(403, 'forbidden', 'workspace confined'),
    )
    api.adoptAccount.mockResolvedValue(adopted)
    const user = userEvent.setup()
    wrap()
    const dialog = await openAdopt(user)
    expect(
      await within(dialog).findByText(/Profiles could not be listed\./),
    ).toBeInTheDocument()
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Profile reference' }),
      'ppf_b',
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Name as account' }),
    )
    await waitFor(() =>
      expect(api.adoptAccount.mock.calls[0]?.[0]).toBe('ppf_b'),
    )
  })

  it('every control of the adopt journey is labelled and no raw key is painted', async () => {
    grant(AR, AW, PR)
    api.listProfiles.mockResolvedValue(page([profile('ppf_b', 'Home B')]))
    const user = userEvent.setup()
    wrap()
    const dialog = await openAdopt(user)
    // The picker is offered once its first page has answered.
    await waitFor(() =>
      expect(
        within(dialog).getByRole('combobox', { name: 'Profile' }),
      ).toBeEnabled(),
    )
    await user.click(within(dialog).getByRole('combobox', { name: 'Profile' }))
    await user.click(
      await screen.findByRole('option', { name: 'Enter a reference…' }),
    )
    expect(
      within(dialog).getByRole('textbox', { name: 'Profile reference' }),
    ).toBeInTheDocument()
    expect(
      within(dialog).getByRole('textbox', { name: 'Account name (optional)' }),
    ).toBeInTheDocument()
    expect(
      within(dialog).getByRole('button', { name: 'Cancel' }),
    ).toBeInTheDocument()
    // Nothing to submit yet: the reference is empty.
    expect(
      within(dialog).getByRole('button', { name: 'Name as account' }),
    ).toBeDisabled()
    expect(findRawI18nKeys(document.body)).toEqual([])
  })
})

describe('ProviderAccountsPanel — authority boundary and revocation', () => {
  it('a tenant switch while adopt is in flight paints, announces and opens nothing of the old answer', async () => {
    const answer = deferred<ProviderAccountDTO>()
    api.adoptAccount.mockReturnValue(answer.promise)
    const user = userEvent.setup()
    const { rerender } = wrap()
    const dialog = await openAdopt(user)
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Profile reference' }),
      'ppf_b',
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Name as account' }),
    )
    await waitFor(() => expect(api.adoptAccount).toHaveBeenCalledOnce())

    auth.activeTenant = 't2'
    api.listAccounts.mockResolvedValue(page([otherTenant]))
    rerender()
    expect(
      await screen.findByRole('button', { name: 'other-tenant-account' }),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('dialog', { name: 'Name a profile as an account' }),
    ).not.toBeInTheDocument()

    await act(async () => {
      answer.resolve(adopted)
    })
    expect(toast.success).not.toHaveBeenCalled()
    expect(api.getAccount).not.toHaveBeenCalled()
    expect(screen.queryByText('claude-b')).not.toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('a late list answer of the previous tenant is canceled and never painted', async () => {
    const first = deferred<{ items: ProviderAccountDTO[]; has_more: boolean }>()
    api.listAccounts
      .mockReturnValueOnce(first.promise)
      .mockResolvedValue(page([otherTenant]))
    const { qc, rerender } = wrap()
    await waitFor(() => expect(api.listAccounts).toHaveBeenCalledOnce())
    const signal = (
      api.listAccounts.mock.calls[0][1] as { signal?: AbortSignal }
    ).signal

    auth.activeTenant = 't2'
    rerender()
    expect(
      await screen.findByRole('button', { name: 'other-tenant-account' }),
    ).toBeInTheDocument()
    expect(signal?.aborted).toBe(true)
    await act(async () => {
      first.resolve(page([workClaude]))
    })
    expect(screen.queryByText('work-claude')).not.toBeInTheDocument()
    const stale = qc
      .getQueryCache()
      .findAll()
      .filter((q) => JSON.stringify(q.state.data ?? null).includes('ppf_a'))
    expect(stale).toEqual([])
  })

  it('losing write ends the adopt draft; regaining it does not reopen the dialog', async () => {
    const user = userEvent.setup()
    const { rerender } = wrap()
    const dialog = await openAdopt(user)
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Profile reference' }),
      'ppf_b',
    )
    grant(AR)
    rerender()
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
    )
    grant(AR, AW)
    rerender()
    expect(
      await screen.findByRole('button', {
        name: 'Name a profile as an account',
      }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(api.adoptAccount).not.toHaveBeenCalled()
    // A new gesture starts from an empty draft.
    const fresh = await openAdopt(user)
    expect(
      within(fresh).getByRole('textbox', { name: 'Profile reference' }),
    ).toHaveValue('')
  })
})

describe('provider account creation is the edition seam’s', () => {
  it('has no create control where nothing fills the seam, and names Olivares AI Engineer once to a writer', async () => {
    api.listAccounts.mockResolvedValue(page([]))
    wrap()
    await screen.findByText('No provider accounts')
    expect(
      screen.queryByRole('button', { name: 'Create account' }),
    ).not.toBeInTheDocument()
    // Its whole line the first time, its tag afterwards: either names the edition.
    expect(
      (await screen.findAllByText(/Olivares AI Engineer/)).length,
    ).toBeGreaterThan(0)
    // What stays: adopting a profile as an account.
    expect(
      screen.getByRole('button', { name: 'Name a profile as an account' }),
    ).toBeInTheDocument()
  })

  it('offers neither a create control nor the edition line without the account write tier', async () => {
    grant(AR)
    api.listAccounts.mockResolvedValue(page([]))
    wrap()
    await screen.findByText('No provider accounts')
    expect(
      screen.queryByRole('button', { name: 'Create account' }),
    ).not.toBeInTheDocument()
    expect(screen.queryByText(/Olivares AI Engineer/)).not.toBeInTheDocument()
  })
})

describe('ProviderAccountsPanel — display name metadata', () => {
  it('changes only the selected color and keeps the existing display label', async () => {
    const user = userEvent.setup()
    let current = {
      ...workClaude,
      display_name: 'Research account',
      accent: 'blue',
    }
    api.getAccount.mockImplementation(async () => current)
    api.patchAccountMetadata.mockImplementation(async (_ref, body) => {
      current = { ...current, ...body }
      return current
    })
    wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    await user.click(
      await screen.findByRole('button', { name: 'Edit label and color' }),
    )
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Color' }),
      'green',
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(api.patchAccountMetadata).toHaveBeenCalledOnce())
    expect(api.patchAccountMetadata).toHaveBeenCalledWith(
      'ppf_a',
      { accent: 'green' },
      { tenant: 't1', dispatchGuard: expect.any(Function) },
    )
    await waitFor(() =>
      expect(
        screen.queryByRole('combobox', { name: 'Color' }),
      ).not.toBeInTheDocument(),
    )
    expect(
      screen.getByRole('heading', { name: 'Research account' }),
    ).toBeInTheDocument()
  })

  it('keeps the label being typed when the account cannot be read again for a moment', async () => {
    const user = userEvent.setup()
    const { qc } = wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    await user.click(
      await screen.findByRole('button', { name: 'Edit label and color' }),
    )
    await user.type(
      screen.getByRole('textbox', { name: 'Display name' }),
      'Research',
    )

    api.getAccount.mockRejectedValueOnce(
      new ApiError(503, 'unavailable', 'The database is restarting.'),
    )
    await readAgain(qc)
    expect(screen.getByRole('textbox', { name: 'Display name' })).toHaveValue(
      'Research',
    )

    // A refusal does take it away.
    api.getAccount.mockRejectedValueOnce(
      new ApiError(404, 'not_found', 'provider account not found'),
    )
    await readAgain(qc)
    expect(
      screen.queryByRole('textbox', { name: 'Display name' }),
    ).not.toBeInTheDocument()
  })

  it('retires the editor when account write is revoked, without retaining its draft', async () => {
    const user = userEvent.setup()
    const ui = wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    await user.click(
      await screen.findByRole('button', { name: 'Edit label and color' }),
    )
    await user.type(
      screen.getByRole('textbox', { name: 'Display name' }),
      'Private draft',
    )
    grant(AR)
    ui.rerender()
    expect(
      screen.queryByRole('textbox', { name: 'Display name' }),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Edit label and color' }),
    ).not.toBeInTheDocument()
    expect(api.patchAccountMetadata).not.toHaveBeenCalled()
    grant(AR, AW)
    ui.rerender()
    await user.click(
      await screen.findByRole('button', { name: 'Edit label and color' }),
    )
    expect(screen.getByRole('textbox', { name: 'Display name' })).toHaveValue(
      '',
    )
  })

  it('edits and clears the label while preserving the stable account name and reference', async () => {
    const user = userEvent.setup()
    let current = workClaude
    api.getAccount.mockImplementation(async () => current)
    api.patchAccountMetadata.mockImplementation(async (_ref, body) => {
      current = { ...current, ...body }
      api.listAccounts.mockResolvedValue(page([current, reviewCodex]))
      return current
    })
    wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    for (const label of ['Research account', '']) {
      await user.click(
        await screen.findByRole('button', { name: 'Edit label and color' }),
      )
      const input = screen.getByRole('textbox', { name: 'Display name' })
      await user.clear(input)
      if (label) await user.type(input, label)
      await user.click(screen.getByRole('button', { name: 'Save' }))
      await waitFor(() => expect(input).not.toBeInTheDocument())
      expect(api.patchAccountMetadata).toHaveBeenLastCalledWith(
        'ppf_a',
        { display_name: label },
        { tenant: 't1', dispatchGuard: expect.any(Function) },
      )
      const detail = screen.getByRole('dialog')
      expect(
        within(detail).getByText('work-claude', {
          exact: true,
          selector: 'dd',
        }),
      ).toBeInTheDocument()
      expect(within(detail).getAllByText('ppf_a').length).toBeGreaterThan(0)
      if (label)
        expect(within(detail).getAllByText(label).length).toBeGreaterThan(0)
    }
    expect(api.adoptAccount).not.toHaveBeenCalled()
    expect(toast.success).toHaveBeenCalledTimes(2)
  })

  it.each(['read-only', 'retired'])(
    'does not offer metadata edit for %s accounts',
    async (state) => {
      if (state === 'read-only') grant(AR)
      else api.getAccount.mockResolvedValue({ ...workClaude, state: 'retired' })
      const user = userEvent.setup()
      wrap()
      await user.click(
        await screen.findByRole('button', { name: 'work-claude' }),
      )
      await screen.findByText(
        'Not checked: nothing has asked the provider who is signed in.',
      )
      expect(
        screen.queryByRole('button', { name: 'Edit label and color' }),
      ).not.toBeInTheDocument()
    },
  )

  it('preserves the submitted label after an unknown response for deliberate retry', async () => {
    const user = userEvent.setup()
    api.patchAccountMetadata.mockRejectedValue(
      new NetworkError('Lost response'),
    )
    wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    await user.click(
      await screen.findByRole('button', { name: 'Edit label and color' }),
    )
    await user.type(
      screen.getByRole('textbox', { name: 'Display name' }),
      'Research account',
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'The save may have completed',
    )
    expect(screen.getByRole('textbox', { name: 'Display name' })).toHaveValue(
      'Research account',
    )
    expect(toast.success).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(api.patchAccountMetadata).toHaveBeenCalledTimes(2)
    expect(api.patchAccountMetadata.mock.calls[1][1]).toEqual(
      api.patchAccountMetadata.mock.calls[0][1],
    )
  })

  it.each(['tenant', 'principal', 'credential'])(
    'discards the draft and late result when %s changes',
    async (kind) => {
      const user = userEvent.setup()
      const pending = deferred<ProviderAccountDTO>()
      api.patchAccountMetadata.mockReturnValue(pending.promise)
      const ui = wrap()
      await user.click(
        await screen.findByRole('button', { name: 'work-claude' }),
      )
      await user.click(
        await screen.findByRole('button', { name: 'Edit label and color' }),
      )
      await user.type(
        screen.getByRole('textbox', { name: 'Display name' }),
        'Private draft',
      )
      await user.click(screen.getByRole('button', { name: 'Save' }))
      if (kind === 'tenant') auth.activeTenant = 't2'
      if (kind === 'principal') auth.principal = 'u2'
      if (kind === 'credential')
        useSessionStore.getState().setSession({
          csrfToken: 'olvs_rotated',
          sessionId: 'sid-1',
          expiresAt: '2030-01-01T00:00:00Z',
        })
      api.listAccounts.mockResolvedValue(page([]))
      ui.rerender()
      await waitFor(() =>
        expect(
          screen.queryByRole('textbox', { name: 'Display name' }),
        ).not.toBeInTheDocument(),
      )
      await act(async () =>
        pending.resolve({ ...workClaude, display_name: 'Private draft' }),
      )
      expect(toast.success).not.toHaveBeenCalled()
      expect(screen.queryByText('Private draft')).not.toBeInTheDocument()
      expect(api.patchAccountMetadata).toHaveBeenCalledOnce()
      expect(api.patchAccountMetadata.mock.calls[0][2].tenant).toBe('t1')
    },
  )
})

it('clearing accent must remove the original detail-title swatch', async () => {
  const user = userEvent.setup()
  const colored = account('ppf_a', 'work-claude', { accent: 'blue' })
  let current: ProviderAccountDTO = colored
  api.listAccounts.mockImplementation(async () => page([current]))
  api.getAccount.mockImplementation(async () => current)
  api.patchAccountMetadata.mockImplementation(async (_ref, body) => {
    expect(body).toEqual({ accent: '' })
    current = account('ppf_a', 'work-claude') // real Go DTO omits cleared accent
    return current
  })
  wrap()
  await user.click(await screen.findByRole('button', { name: 'work-claude' }))
  const dialog = await screen.findByRole('dialog')
  expect(
    within(dialog)
      .getByRole('heading', { name: 'work-claude' })
      .querySelector('[data-provider-accent="blue"]'),
  ).not.toBeNull()
  await user.click(
    await screen.findByRole('button', { name: 'Edit label and color' }),
  )
  await user.selectOptions(screen.getByRole('combobox', { name: 'Color' }), '')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(api.patchAccountMetadata).toHaveBeenCalledOnce())
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Edit label and color' }),
    ).toBeInTheDocument(),
  )
  expect(api.getAccount.mock.calls.length).toBeGreaterThan(1)
  expect(
    within(dialog)
      .getByRole('heading', { name: 'work-claude' })
      .querySelector('[data-provider-accent]'),
  ).toBeNull()
})

// Compatibility controls: only a supported current value paints a swatch.
it.each([
  ['empty string', '', null],
  ['literal default', 'default', null],
  ['numeric zero', 0, null],
  ['supported current green', 'green', 'green'],
  ['omitted', undefined, null],
])(
  'current detail %s takes precedence over initial blue',
  async (_name, accent, expected) => {
    const user = userEvent.setup()
    const initial = account('ppf_a', 'work-claude', { accent: 'blue' })
    const current = account('ppf_a', 'work-claude', {
      display_name: 'Current detail',
      accent: accent as ProviderAccountDTO['accent'],
    })
    api.listAccounts.mockResolvedValue(page([initial]))
    api.getAccount.mockResolvedValue(current)
    wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    const heading = await screen.findByRole('heading', {
      name: 'Current detail',
    })
    const swatch = heading.querySelector('[data-provider-accent]')
    if (expected === null) expect(swatch).toBeNull()
    else expect(swatch).toHaveAttribute('data-provider-accent', expected)
  },
)

it('can restore the opening label after an applied write loses its response', async () => {
  const user = userEvent.setup()
  let current = account('ppf_a', 'work-claude', {
    display_name: 'Original label',
  })
  api.listAccounts.mockImplementation(async () => page([current]))
  api.getAccount.mockImplementation(async () => current)
  api.patchAccountMetadata.mockImplementation(async (_ref, body) => {
    current = { ...current, ...body }
    throw new ApiError(503, 'unavailable', 'response lost after commit')
  })
  wrap()
  await user.click(
    await screen.findByRole('button', { name: 'Original label' }),
  )
  await user.click(
    await screen.findByRole('button', { name: 'Edit label and color' }),
  )
  const input = screen.getByRole('textbox', { name: 'Display name' })
  await user.clear(input)
  await user.type(input, 'Changed label')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await screen.findByRole('alert')
  expect(current.display_name).toBe('Changed label')
  await user.clear(input)
  await user.type(input, 'Original label')
  expect(screen.getByRole('button', { name: 'Save' })).not.toBeDisabled()
})

describe('ProviderAccountsPanel — uncertain metadata fields', () => {
  async function openEditor(user: ReturnType<typeof userEvent.setup>) {
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    await user.click(
      await screen.findByRole('button', { name: 'Edit label and color' }),
    )
    return screen.findByRole('textbox', { name: 'Display name' })
  }

  it.each(['display_name', 'accent'] as const)(
    'restores an uncertain %s without overwriting a concurrent other field',
    async (field) => {
      const user = userEvent.setup()
      let current = {
        ...workClaude,
        display_name: 'Original label',
        accent: 'blue',
      }
      api.getAccount.mockImplementation(async () => current)
      let lost = true
      api.patchAccountMetadata.mockImplementation(async (_ref, body) => {
        current = { ...current, ...body }
        if (lost) {
          lost = false
          throw new ApiError(503, 'unavailable', 'lost after commit')
        }
        return current
      })
      wrap()
      const input = await openEditor(user)
      const select = screen.getByRole('combobox', { name: 'Color' })
      if (field === 'display_name') {
        await user.clear(input)
        await user.type(input, 'Changed label')
      } else await user.selectOptions(select, 'green')
      await user.click(screen.getByRole('button', { name: 'Save' }))
      await screen.findByRole('alert')
      if (field === 'display_name') {
        current = { ...current, accent: 'red' }
        await user.clear(input)
        await user.type(input, 'Original label')
      } else {
        current = { ...current, display_name: 'Concurrent label' }
        await user.selectOptions(select, 'blue')
      }
      expect(screen.getByRole('button', { name: 'Save' })).not.toBeDisabled()
      await user.click(screen.getByRole('button', { name: 'Save' }))
      await waitFor(() =>
        expect(api.patchAccountMetadata).toHaveBeenCalledTimes(2),
      )
      expect(api.patchAccountMetadata.mock.calls[1][1]).toEqual(
        field === 'display_name'
          ? { display_name: 'Original label' }
          : { accent: 'blue' },
      )
      expect(current).toMatchObject(
        field === 'display_name'
          ? { display_name: 'Original label', accent: 'red' }
          : { display_name: 'Concurrent label', accent: 'blue' },
      )
      await waitFor(() => expect(toast.success).toHaveBeenCalledOnce())
    },
  )

  it.each([400, 409, 422])(
    'keeps a submitted field uncertain after HTTP %s without write-phase evidence',
    async (status) => {
      const user = userEvent.setup()
      let current = { ...workClaude, display_name: 'Original' }
      api.getAccount.mockImplementation(async () => current)
      api.patchAccountMetadata.mockImplementation(async (_ref, body) => {
        current = { ...current, ...body }
        throw new ApiError(status, 'unclassified', 'Unknown write phase')
      })
      wrap()
      const input = await openEditor(user)
      await user.clear(input)
      await user.type(input, 'Changed')
      await user.click(screen.getByRole('button', { name: 'Save' }))
      await screen.findByRole('alert')
      await user.clear(input)
      await user.type(input, 'Original')
      await user.click(screen.getByRole('button', { name: 'Save' }))
      await waitFor(() =>
        expect(api.patchAccountMetadata).toHaveBeenCalledTimes(2),
      )
      expect(api.patchAccountMetadata.mock.calls[1][1]).toEqual({
        display_name: 'Original',
      })
      expect(current.display_name).toBe('Original')
    },
  )

  it.each(['display_name', 'accent'] as const)(
    'retries an uncertain explicit clear of %s without adding the other field',
    async (field) => {
      const user = userEvent.setup()
      let current: ProviderAccountDTO = {
        ...workClaude,
        display_name: 'Original',
        accent: 'blue',
      }
      api.getAccount.mockImplementation(async () => current)
      api.patchAccountMetadata.mockImplementation(async (_ref, body) => {
        const next = { ...current, ...body }
        if (next.display_name === '') delete next.display_name
        if (next.accent === '') delete next.accent
        current = next
        if (api.patchAccountMetadata.mock.calls.length === 1)
          throw new NetworkError('lost after clear')
        return current
      })
      wrap()
      const input = await openEditor(user)
      if (field === 'display_name') await user.clear(input)
      else
        await user.selectOptions(
          screen.getByRole('combobox', { name: 'Color' }),
          '',
        )
      await user.click(screen.getByRole('button', { name: 'Save' }))
      await screen.findByRole('alert')
      await user.click(screen.getByRole('button', { name: 'Save' }))
      await waitFor(() => expect(toast.success).toHaveBeenCalledOnce())
      expect(
        api.patchAccountMetadata.mock.calls.map((call) => call[1]),
      ).toEqual([{ [field]: '' }, { [field]: '' }])
      expect(current[field]).toBeUndefined()
    },
  )

  it('keeps the union of uncertain fields across later edits and restores both original values', async () => {
    const user = userEvent.setup()
    let current = { ...workClaude, display_name: 'Original', accent: 'blue' }
    api.getAccount.mockImplementation(async () => current)
    api.patchAccountMetadata.mockImplementation(async (_ref, body) => {
      current = { ...current, ...body }
      throw new NetworkError('lost after commit')
    })
    wrap()
    const input = await openEditor(user)
    await user.clear(input)
    await user.type(input, 'Changed')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await screen.findByRole('alert')
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Color' }),
      'green',
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await screen.findByRole('alert')
    await user.clear(input)
    await user.type(input, 'Original')
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Color' }),
      'blue',
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(api.patchAccountMetadata).toHaveBeenCalledTimes(3),
    )
    expect(api.patchAccountMetadata.mock.calls.map((call) => call[1])).toEqual([
      { display_name: 'Changed' },
      { display_name: 'Changed', accent: 'green' },
      { display_name: 'Original', accent: 'blue' },
    ])
    expect(current).toMatchObject({ display_name: 'Original', accent: 'blue' })
  })

  it('does not send known no-ops, including an unsent edit restored before saving', async () => {
    const user = userEvent.setup()
    api.getAccount.mockResolvedValue({
      ...workClaude,
      display_name: 'Original',
      accent: 'blue',
    })
    wrap()
    const input = await openEditor(user)
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    await user.clear(input)
    await user.type(input, 'Changed')
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Color' }),
      'green',
    )
    await user.clear(input)
    await user.type(input, 'Original')
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Color' }),
      'blue',
    )
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(api.patchAccountMetadata).not.toHaveBeenCalled()
  })

  it('requires a successful new GET after uncertain cancel, even when the old detail remains cached', async () => {
    const user = userEvent.setup()
    let current = { ...workClaude, display_name: 'Original', accent: 'blue' }
    api.getAccount.mockImplementation(async () => current)
    api.patchAccountMetadata.mockImplementation(async (_ref, body) => {
      current = { ...current, ...body }
      throw new NetworkError('lost after commit')
    })
    wrap()
    const input = await openEditor(user)
    await user.clear(input)
    await user.type(input, 'Applied')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await screen.findByRole('alert')
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    const readCount = api.getAccount.mock.calls.length
    const pending = deferred<ProviderAccountDTO>()
    api.getAccount.mockReturnValueOnce(pending.promise)
    await user.click(
      screen.getByRole('button', { name: 'Edit label and color' }),
    )
    expect(api.getAccount.mock.calls.length).toBe(readCount + 1)
    expect(
      screen.queryByRole('textbox', { name: 'Display name' }),
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Edit label and color' }),
    ).toBeDisabled()
    await act(async () => pending.reject(new NetworkError('read unavailable')))
    await screen.findByRole('alert')
    expect(
      screen.queryByRole('textbox', { name: 'Display name' }),
    ).not.toBeInTheDocument()
    current = { ...current, accent: 'red' }
    await user.click(
      screen.getByRole('button', { name: 'Edit label and color' }),
    )
    expect(
      await screen.findByRole('textbox', { name: 'Display name' }),
    ).toHaveValue('Applied')
    expect(screen.getByRole('combobox', { name: 'Color' })).toHaveValue('red')
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    const restored = screen.getByRole('textbox', { name: 'Display name' })
    await user.clear(restored)
    await user.type(restored, 'Original')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(api.patchAccountMetadata).toHaveBeenCalledTimes(2),
    )
    expect(api.patchAccountMetadata.mock.calls[1][1]).toEqual({
      display_name: 'Original',
    })
    expect(current.accent).toBe('red')
  })

  it.each(['permission', 'tenant', 'principal', 'credential', 'unmount'])(
    'discards an opening GET when %s changes before its answer',
    async (kind) => {
      const user = userEvent.setup()
      const ui = wrap()
      await user.click(
        await screen.findByRole('button', { name: 'work-claude' }),
      )
      await screen.findByRole('button', { name: 'Edit label and color' })
      const pending = deferred<ProviderAccountDTO>()
      api.getAccount.mockReturnValueOnce(pending.promise)
      await user.click(
        screen.getByRole('button', { name: 'Edit label and color' }),
      )
      const signal = api.getAccount.mock.calls.at(-1)?.[1].signal as AbortSignal
      if (kind === 'permission') grant(AR)
      if (kind === 'tenant') auth.activeTenant = 't2'
      if (kind === 'principal') auth.principal = 'u2'
      if (kind === 'credential')
        useSessionStore.getState().setSession({
          csrfToken: 'olvs_rotated',
          sessionId: 'sid-1',
          expiresAt: '2030-01-01T00:00:00Z',
        })
      if (kind === 'unmount') await user.keyboard('{Escape}')
      else ui.rerender()
      await waitFor(() => expect(signal.aborted).toBe(true))
      await act(async () =>
        pending.resolve({ ...workClaude, display_name: 'Late private value' }),
      )
      expect(
        screen.queryByDisplayValue('Late private value'),
      ).not.toBeInTheDocument()
      expect(
        screen.queryByRole('textbox', { name: 'Display name' }),
      ).not.toBeInTheDocument()
      expect(api.patchAccountMetadata).not.toHaveBeenCalled()
    },
  )

  it('regrant reads the applied value anew and suppresses a late PATCH success', async () => {
    const user = userEvent.setup()
    let current = { ...workClaude, display_name: 'Original' }
    api.getAccount.mockImplementation(async () => current)
    const pending = deferred<ProviderAccountDTO>()
    api.patchAccountMetadata.mockImplementation((_ref, body) => {
      current = { ...current, ...body }
      return pending.promise
    })
    const ui = wrap()
    const input = await openEditor(user)
    await user.clear(input)
    await user.type(input, 'Applied')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    grant(AR)
    ui.rerender()
    await act(async () => pending.resolve(current))
    expect(toast.success).not.toHaveBeenCalled()
    grant(AR, AW)
    ui.rerender()
    const readCount = api.getAccount.mock.calls.length
    await user.click(
      await screen.findByRole('button', { name: 'Edit label and color' }),
    )
    expect(
      await screen.findByRole('textbox', { name: 'Display name' }),
    ).toHaveValue('Applied')
    expect(api.getAccount.mock.calls.length).toBe(readCount + 1)
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  })

  it('does not edit a freshly retired account even if the detail snapshot was active', async () => {
    const user = userEvent.setup()
    wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    await screen.findByRole('button', { name: 'Edit label and color' })
    api.getAccount.mockResolvedValue({ ...workClaude, state: 'retired' })
    await user.click(
      screen.getByRole('button', { name: 'Edit label and color' }),
    )
    expect(await screen.findByRole('status')).toHaveTextContent('Retired')
    expect(
      screen.queryByRole('textbox', { name: 'Display name' }),
    ).not.toBeInTheDocument()
    expect(api.patchAccountMetadata).not.toHaveBeenCalled()
  })
})

describe('Provider account sign-in', () => {
  it.each(['credential', 'unmount', 'query cancellation'] as const)(
    'retires the captured account status on %s',
    async (change) => {
      auth.superadmin = true
      const pending = deferred<{
        driver: string
        installed: boolean
        signed_in: boolean
      }>()
      signIn.status.mockReturnValue(pending.promise)
      const user = userEvent.setup()
      const { qc } = wrap()
      await user.click(
        await screen.findByRole('button', { name: 'work-claude' }),
      )
      await waitFor(() => expect(signIn.status).toHaveBeenCalledOnce())
      const options = signIn.status.mock.calls[0][4] as
        { signal?: AbortSignal; dispatchGuard?: () => void } | undefined
      expect(options?.signal?.aborted).toBe(false)
      if (change === 'credential') {
        act(() =>
          useSessionStore.setState((s) => ({
            credentialGeneration: s.credentialGeneration + 1,
          })),
        )
      } else if (change === 'unmount') {
        await user.keyboard('{Escape}')
      } else {
        await act(async () =>
          qc.cancelQueries({
            predicate: (query) => query.queryKey.includes('account-sign-in'),
          }),
        )
      }
      expect(options?.signal?.aborted).toBe(true)
      expect(() => options?.dispatchGuard?.()).toThrow()
      await act(async () =>
        pending.resolve({
          driver: 'claude',
          installed: true,
          signed_in: false,
        }),
      )
      expect(
        screen.queryByRole('button', { name: 'Sign in with Claude' }),
      ).not.toBeInTheDocument()
    },
  )

  it('keeps an active account sign-in when status is refetched', async () => {
    auth.superadmin = true
    signIn.status.mockResolvedValue({
      driver: 'claude',
      installed: true,
      signed_in: false,
    })
    const pending = deferred<{ id: string; driver: string; state: string }>()
    signIn.start.mockReturnValue(pending.promise)
    const user = userEvent.setup()
    const { qc } = wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    await user.click(
      await screen.findByRole('button', { name: 'Sign in with Claude' }),
    )
    const options = signIn.start.mock.calls[0][3] as {
      signal: AbortSignal
      dispatchGuard: () => void
    }
    await act(async () => {
      await qc.invalidateQueries({
        predicate: (query) => query.queryKey.includes('account-sign-in'),
      })
    })
    expect(signIn.status).toHaveBeenCalledTimes(2)
    expect(options.signal.aborted).toBe(false)
    expect(() => options.dispatchGuard()).not.toThrow()
    await act(async () =>
      pending.resolve({ id: 'flow-a', driver: 'claude', state: 'needs_code' }),
    )
  })

  it('shows and starts the selected account login, independently of the default login', async () => {
    auth.superadmin = true
    signIn.status.mockResolvedValue({
      driver: 'claude',
      installed: true,
      signed_in: false,
    })
    signIn.start.mockResolvedValue({
      id: 'sign-b',
      driver: 'claude',
      account_ref: 'ppf_a',
      state: 'needs_code',
      url: 'https://claude.com/fixture',
    })
    const user = userEvent.setup()
    wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    await user.click(
      await screen.findByRole('button', { name: 'Sign in with Claude' }),
    )
    expect(signIn.start).toHaveBeenCalledWith(
      'claude',
      't1',
      'ppf_a',
      expect.objectContaining({
        signal: expect.any(AbortSignal),
        dispatchGuard: expect.any(Function),
      }),
    )
    expect(
      await screen.findByRole('link', { name: 'Open the sign-in page' }),
    ).toHaveAttribute('href', 'https://claude.com/fixture')
    expect(signIn.status.mock.calls[0]).toEqual([
      'claude',
      't1',
      expect.any(AbortSignal),
      'ppf_a',
      expect.objectContaining({
        signal: expect.any(AbortSignal),
        sessionEffects: 'none',
        dispatchGuard: expect.any(Function),
      }),
    ])
  })

  it('does not ask for account sign-in as a non-administrator', async () => {
    const user = userEvent.setup()
    wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    await screen.findByRole('button', { name: 'Edit label and color' })
    expect(
      screen.queryByRole('button', { name: 'Sign in with Claude' }),
    ).not.toBeInTheDocument()
    expect(signIn.status).not.toHaveBeenCalled()
    expect(signIn.start).not.toHaveBeenCalled()
  })

  it.each(['start', 'code'] as const)(
    'retires a pending account %s and its cache when the credential changes',
    async (action) => {
      auth.superadmin = true
      signIn.status.mockResolvedValue({
        driver: 'claude',
        installed: true,
        signed_in: false,
      })
      const flow = {
        id: 'old-login',
        driver: 'claude',
        account_ref: 'ppf_a',
        state: 'needs_code',
        url: 'https://claude.com/old-account',
      }
      const answer = deferred<typeof flow>()
      signIn.start.mockResolvedValue(flow)
      signIn[action].mockReturnValue(answer.promise)
      const user = userEvent.setup()
      const { qc } = wrap()
      await user.click(
        await screen.findByRole('button', { name: 'work-claude' }),
      )
      await user.click(
        await screen.findByRole('button', { name: 'Sign in with Claude' }),
      )
      if (action === 'code') {
        await user.type(
          await screen.findByRole('textbox', {
            name: 'Code from the sign-in page',
          }),
          'fixture-code',
        )
        await user.click(screen.getByRole('button', { name: 'Continue' }))
      }
      await waitFor(() => expect(signIn[action]).toHaveBeenCalledOnce())
      expect(qc.getMutationCache().getAll().length).toBeGreaterThan(0)
      const options = signIn[action].mock.calls[0][
        action === 'start' ? 3 : 2
      ] as { signal?: AbortSignal; dispatchGuard?: () => void } | undefined
      act(() =>
        useSessionStore.setState((s) => ({
          credentialGeneration: s.credentialGeneration + 1,
        })),
      )
      await waitFor(() => expect(qc.getMutationCache().getAll()).toEqual([]))
      expect(options?.signal?.aborted).toBe(true)
      expect(() => options?.dispatchGuard?.()).toThrow()
      await act(async () => answer.resolve(flow))
      expect(
        screen.queryByRole('link', { name: 'Open the sign-in page' }),
      ).not.toBeInTheDocument()
      expect(qc.getMutationCache().getAll()).toEqual([])
    },
  )

  it('retires account cancellation before a changed credential can dispatch it', async () => {
    auth.superadmin = true
    signIn.status.mockResolvedValue({
      driver: 'claude',
      installed: true,
      signed_in: false,
    })
    signIn.start.mockResolvedValue({
      id: 'old-login',
      driver: 'claude',
      account_ref: 'ppf_a',
      state: 'needs_code',
      url: 'https://claude.com/old-account',
    })
    const answer = deferred<{ ok: boolean }>()
    signIn.cancel.mockReturnValue(answer.promise)
    const user = userEvent.setup()
    wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    await user.click(
      await screen.findByRole('button', { name: 'Sign in with Claude' }),
    )
    await user.click(await screen.findByRole('button', { name: 'Cancel' }))
    expect(signIn.cancel).toHaveBeenCalledOnce()
    const options = signIn.cancel.mock.calls[0][1] as
      { signal?: AbortSignal; dispatchGuard?: () => void } | undefined
    expect(options?.signal?.aborted).toBe(false)
    act(() =>
      useSessionStore.setState((s) => ({
        credentialGeneration: s.credentialGeneration + 1,
      })),
    )
    expect(options?.signal?.aborted).toBe(true)
    expect(() => options?.dispatchGuard?.()).toThrow()
    await act(async () => answer.resolve({ ok: true }))
  })

  it('aborts an account flow poll when its credential leaves', async () => {
    auth.superadmin = true
    signIn.status.mockResolvedValue({
      driver: 'claude',
      installed: true,
      signed_in: false,
    })
    const flow = {
      id: 'old-login',
      driver: 'claude',
      account_ref: 'ppf_a',
      state: 'needs_code',
      url: 'https://claude.com/old-account',
    }
    signIn.start.mockResolvedValue(flow)
    const answer = deferred<typeof flow>()
    signIn.get.mockReturnValue(answer.promise)
    const user = userEvent.setup()
    const { qc } = wrap()
    await user.click(await screen.findByRole('button', { name: 'work-claude' }))
    await user.click(
      await screen.findByRole('button', { name: 'Sign in with Claude' }),
    )
    await waitFor(() => expect(signIn.get).toHaveBeenCalledOnce(), {
      timeout: 3000,
    })
    const signal = signIn.get.mock.calls[0][1] as AbortSignal | undefined
    const options = signIn.get.mock.calls[0][2] as
      { dispatchGuard?: () => void } | undefined
    act(() =>
      useSessionStore.setState((s) => ({
        credentialGeneration: s.credentialGeneration + 1,
      })),
    )
    expect(signal?.aborted).toBe(true)
    expect(() => options?.dispatchGuard?.()).toThrow()
    await act(async () => answer.resolve(flow))
    expect(
      screen.queryByRole('link', { name: 'Open the sign-in page' }),
    ).not.toBeInTheDocument()
    expect(qc.getMutationCache().getAll()).toEqual([])
  })
})

describe('ProviderAccountsPanel — usage', () => {
  const usage = (five: number, week: number) => [
    {
      window: 'five_hour',
      label: '5-hour',
      utilization: five,
      observed_at: '2026-10-29T10:00:00Z',
    },
    {
      window: 'seven_day',
      label: 'Weekly',
      utilization: week,
      observed_at: '2026-10-29T10:00:00Z',
    },
  ]

  it("shows each account's share of the week and of five hours next to its name, and unknown when the tool reported none", async () => {
    api.listAccounts.mockResolvedValue(
      page([{ ...workClaude, usage: usage(41, 17) }, reviewCodex]),
    )
    wrap()
    const row = (
      await screen.findByRole('button', { name: 'work-claude' })
    ).closest('tr')!
    expect(within(row).getByTestId('account-usage')).toHaveTextContent(
      '17% of the week · 41% of 5 hours',
    )
    const other = screen
      .getByRole('button', { name: 'review-codex' })
      .closest('tr')!
    // Unknown is said in words; it is never painted as 0 %.
    expect(within(other).getByText('Usage unknown')).toBeVisible()
    expect(within(other).queryByText(/%/)).toBeNull()
  })

  it('reads the list again by itself, so the figures follow the tool without a reload', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      // A cold account has no usage on the first read and has it on the next.
      api.listAccounts
        .mockResolvedValueOnce(page([workClaude]))
        .mockResolvedValue(page([{ ...workClaude, usage: usage(8, 3) }]))
      wrap()
      expect(await screen.findByText('Usage unknown')).toBeVisible()
      await act(() => vi.advanceTimersByTimeAsync(30_000))
      expect(await screen.findByTestId('account-usage')).toHaveTextContent(
        '3% of the week · 8% of 5 hours',
      )
      expect(screen.queryByText('Usage unknown')).toBeNull()
    } finally {
      vi.useRealTimers()
    }
  })
})
