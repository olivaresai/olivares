// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A role change under each extra check for administrative actions, with the REAL assurance
// gate (people-tab.test.tsx doubles it with a pass-through, so it cannot see this).
//
// Found by real use: under the Passkey check, an owner signed in with a password chose a new
// role for a member and nothing happened. No dialog, no step-up, no request; the selector
// showed the old role again. The gate stood OUTSIDE the confirmation dialog, so below the
// check it drew its step-up panel inline in the page, under the tables, and the dialog never
// opened. A demotion the administrator believed applied was not applied.
//
// What holds now: the change opens its dialog at once, named as the change. Below the
// check, the dialog asks for the step-up first and names the action. After the passkey (or
// the authenticator code), the same dialog shows the confirmation, and confirming sends the
// change.
import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useSyncExternalStore, type ReactElement, type ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import './i18n'

type Principal = {
  kind: string
  user_id: string
  actor: string
  display_name: string
  superadmin: boolean
  grants: never[]
  aal: number
  amr: string[]
  admin_step_up: 'none' | 'totp' | 'passkey'
  step_up_satisfied: boolean
}

const owner = (over: Partial<Principal> = {}): Principal => ({
  kind: 'user',
  user_id: 'u-owner',
  actor: 'u-owner',
  display_name: 'Emma',
  superadmin: true,
  grants: [],
  aal: 1,
  amr: ['pwd'],
  admin_step_up: 'passkey',
  step_up_satisfied: false,
  ...over,
})

const { api, authState, ceremony } = vi.hoisted(() => ({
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
    principal: null as unknown,
    confinedWorkspace: null as string | null,
    can: (_p: string, _opts?: unknown): boolean => true,
  },
  ceremony: {
    webauthnAuthOptions: vi.fn(),
    webauthnAuthenticate: vi.fn(),
    totpStatus: vi.fn(),
    confirmPassword: vi.fn(),
    totpStepUp: vi.fn(),
  },
}))

vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => ({ data: {} }),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, consoleApi: api }
})
// The passkey ceremony's and the authenticator code's transport, doubled: jsdom has no
// WebAuthn. The gate, its panels and the episode that resumes the action are the real ones.
vi.mock('@/features/identity/api', async (importOriginal) => {
  const real = await importOriginal<Record<string, unknown>>()
  return {
    ...real,
    identityApi: {
      ...(real.identityApi as object),
      webauthnAuthOptions: ceremony.webauthnAuthOptions,
      webauthnAuthenticate: ceremony.webauthnAuthenticate,
    },
    totpApi: {
      ...(real.totpApi as object),
      status: ceremony.totpStatus,
      confirmPassword: ceremony.confirmPassword,
      stepUp: ceremony.totpStepUp,
    },
  }
})
vi.mock('@/features/identity/webauthn', async (importOriginal) => {
  const real = await importOriginal<Record<string, unknown>>()
  return {
    ...real,
    isWebAuthnSupported: () => true,
    decodeRequestOptions: (pk: unknown) => pk,
    encodeAssertion: () => ({ id: 'c1' }),
  }
})
vi.stubGlobal('navigator', {
  ...globalThis.navigator,
  credentials: { get: vi.fn(async () => ({ id: 'c1' })) },
})

import { authApi } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/query'
import { AuthContext, type AuthContextValue } from '@/lib/auth/context'
import { createTestQueryClient, mockAuth } from '@/test/intel'
import { PeopleTab } from './people-tab'

const ana = {
  user_id: 'u2',
  email: 'ana@acme.io',
  display_name: 'Ana',
  status: 'active',
  role: 'editor' as const,
  workspace_ids: [],
}

// The signed-in principal, through the real auth context. The engine's elevation reaches it
// as the console's own auth does once whoami says so: the doubles below hand it over.
const listeners = new Set<() => void>()
function signedIn(next: Principal) {
  authState.principal = next
  listeners.forEach((notify) => notify())
}
function subscribe(notify: () => void) {
  listeners.add(notify)
  return () => {
    listeners.delete(notify)
  }
}
function Auth({ children }: { children: ReactNode }) {
  const principal = useSyncExternalStore(subscribe, () => authState.principal)
  const value = mockAuth({
    ...authState,
    principal,
  } as Partial<AuthContextValue>)
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

function wrap(ui: ReactElement) {
  const qc = createTestQueryClient()
  // The signed-in principal, where the console keeps it: the step-up checks that the
  // session it elevated is still this one.
  qc.setQueryDefaults(queryKeys.whoami, { gcTime: Infinity })
  qc.setQueryData(queryKeys.whoami, authState.principal)
  return render(
    <QueryClientProvider client={qc}>
      <Auth>{ui}</Auth>
    </QueryClientProvider>,
  )
}

async function pick(user: ReturnType<typeof userEvent.setup>, role: string) {
  await user.click(
    await screen.findByRole('combobox', { name: 'Role of ana@acme.io' }),
  )
  await user.click(await screen.findByRole('option', { name: role }))
}

const roleDialog = () =>
  screen.findByRole('dialog', {
    name: 'Change the role of Ana from Developer to Viewer?',
  })

beforeEach(() => {
  vi.clearAllMocks()
  authState.principal = owner()
  api.memberRoster.mockResolvedValue({ items: [ana], has_more: false })
  api.listInvites.mockResolvedValue({ items: [], has_more: false })
  api.listSuperadmins.mockResolvedValue({ items: [], has_more: false })
  api.changeMemberRole.mockResolvedValue({})
  ceremony.webauthnAuthOptions.mockResolvedValue({
    publicKey: { challenge: 'AA' },
  })
  // The passkey proves the step-up: the engine's session is now elevated, and the console's
  // principal says so once it reads it again.
  const elevated = owner({
    aal: 3,
    amr: ['pwd', 'webauthn'],
    step_up_satisfied: true,
  })
  ceremony.webauthnAuthenticate.mockImplementation(async () => {
    signedIn(elevated)
    return { ok: true }
  })
  vi.spyOn(authApi, 'whoami').mockResolvedValue(elevated as never)
})

describe('a role change under the extra check for administrative actions', () => {
  it('under Passkey, from a password session: the dialog opens, asks for the passkey naming the change, then confirms and sends it', async () => {
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await pick(user, 'Viewer')

    // Never silent: the change's own dialog is open at once, named as the change…
    const dialog = await roleDialog()
    // …and it asks for the passkey, naming the action it is for.
    expect(
      within(dialog).getByText(/Changing a person.s role requires/),
    ).toBeInTheDocument()
    expect(within(dialog).queryByText(/Managing connectors/)).toBeNull()
    expect(api.changeMemberRole).not.toHaveBeenCalled()

    await user.click(
      within(dialog).getByRole('button', { name: 'Authenticate with passkey' }),
    )
    await waitFor(() =>
      expect(ceremony.webauthnAuthenticate).toHaveBeenCalledTimes(1),
    )

    // The same change, now to confirm: the step-up resumed it.
    const confirm = await within(await roleDialog()).findByRole('button', {
      name: 'Change role',
    })
    expect(api.changeMemberRole).not.toHaveBeenCalled()
    await user.click(confirm)
    await waitFor(() => expect(api.changeMemberRole).toHaveBeenCalledTimes(1))
    expect(api.changeMemberRole.mock.calls[0][0]).toEqual({
      user_id: 'u2',
      tenant: 't1',
      role: 'viewer',
    })
  })

  it('under Authenticator code, from a password session: the dialog opens, takes the password and the code naming the change, then confirms and sends it', async () => {
    authState.principal = owner({ admin_step_up: 'totp' })
    const elevated = owner({
      admin_step_up: 'totp',
      amr: ['pwd', 'totp'],
      step_up_satisfied: true,
    })
    ceremony.totpStatus.mockResolvedValue({ enrolled: true })
    ceremony.confirmPassword.mockResolvedValue({})
    ceremony.totpStepUp.mockImplementation(async () => {
      signedIn(elevated)
      return {}
    })
    vi.spyOn(authApi, 'whoami').mockResolvedValue(elevated as never)
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await pick(user, 'Viewer')

    // The change's own dialog, asking for the code in place and naming the change.
    const dialog = await roleDialog()
    expect(
      await within(dialog).findByText(
        /Changing a person.s role needs a code from your authenticator app/,
      ),
    ).toBeInTheDocument()
    expect(
      within(dialog).queryByRole('button', { name: 'Change role' }),
    ).toBeNull()
    await user.type(within(dialog).getByLabelText('Your password'), 'pw-emma')
    await user.type(
      within(dialog).getByLabelText('Code from your app, or a recovery code'),
      '123456',
    )
    await user.click(within(dialog).getByRole('button', { name: 'Confirm' }))
    await waitFor(() =>
      expect(ceremony.totpStepUp).toHaveBeenCalledWith({ code: '123456' }),
    )
    expect(api.changeMemberRole).not.toHaveBeenCalled()

    // The same change, now to confirm: the code resumed it.
    const confirm = await within(await roleDialog()).findByRole('button', {
      name: 'Change role',
    })
    await user.click(confirm)
    await waitFor(() => expect(api.changeMemberRole).toHaveBeenCalledTimes(1))
  })

  it('with no extra check: the confirmation itself, and the change on confirm', async () => {
    authState.principal = owner({
      admin_step_up: 'none',
      step_up_satisfied: true,
    })
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await pick(user, 'Viewer')

    const dialog = await roleDialog()
    await user.click(
      within(dialog).getByRole('button', { name: 'Change role' }),
    )
    await waitFor(() => expect(api.changeMemberRole).toHaveBeenCalledTimes(1))
  })

  it('an invitation under Passkey names the invitation, not connectors', async () => {
    const user = userEvent.setup()
    wrap(<PeopleTab />)
    await user.click(await screen.findByRole('button', { name: 'Invite' }))
    const dialog = await screen.findByRole('dialog')
    expect(
      within(dialog).getByText(/Inviting a person requires/),
    ).toBeInTheDocument()
    expect(within(dialog).queryByText(/Managing connectors/)).toBeNull()
  })
})
