// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Journey 2: an administrator resets a member's forgotten password from People. The
// principal reaches the page through the real auth context (renderIntel's auth), never a
// mocked useAuth: the row offers the reset only where the engine accepts it.
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  act,
  cleanup,
  fireEvent,
  renderIntel,
  screen,
  userEvent,
  waitFor,
  within,
} from '@/test/intel'
import { ApiError } from '@/lib/api/errors'
import type { Whoami } from '@/lib/api/types'
import common from '@/lib/i18n/locales/en/common.json'
import errors from '@/lib/i18n/locales/en/errors.json'
import en from './i18n/en.json'
import './i18n'

const api = vi.hoisted(() => ({
  memberRoster: vi.fn(),
  listInvites: vi.fn(),
  listSuperadmins: vi.fn(),
  resetMemberPassword: vi.fn(),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, consoleApi: { ...actual.consoleApi, ...api } }
})
vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => ({ data: {} }),
}))
// The step-up gate passes, keeping the act it would name: the gate's own tests hold it.
vi.mock('@/features/identity/assurance', () => ({
  AAL: { PASSWORD: 1, MFA: 2, HARDWARE: 3 },
  RequireAssurance: ({ children }: { children: ReactNode }) => <>{children}</>,
  RequireAssuranceDialog: ({
    children,
    action,
  }: {
    children: ReactNode
    action: string
  }) => <div data-step-up-act={action}>{children}</div>,
}))

import { MemberPasswordResetDialog } from './member-password-reset'
import { PeopleTab } from './people-tab'
import type { RosterMemberDTO } from './api'

const TENANT = 't-people'
const admin: Whoami = {
  kind: 'user',
  user_id: 'u-admin',
  actor: 'user:u-admin',
  display_name: 'Marta',
  superadmin: false,
  aal: 3,
  grants: [{ tenant: TENANT, role: 'admin', permissions: [] }],
} as Whoami
const auth = {
  principal: admin,
  activeTenant: TENANT,
  activeRole: 'admin',
  can: () => true,
}

const row = (over: Partial<RosterMemberDTO>): RosterMemberDTO => ({
  user_id: 'u-noah',
  email: 'noah@larkspur.example',
  status: 'active',
  sso_only: false,
  password_resettable: true,
  role: 'editor',
  active_sessions: 1,
  ...over,
})
const noah = row({})

beforeEach(() => {
  api.listInvites.mockResolvedValue({ items: [], has_more: false })
  api.listSuperadmins.mockResolvedValue({ items: [], has_more: false })
})
afterEach(() => {
  cleanup()
  vi.clearAllMocks()
  vi.unstubAllGlobals()
})

describe('MemberPasswordResetDialog', () => {
  // The engine's reset is the whole way back in for a person: their passkeys, authenticator
  // apps and recovery codes go with the password, so the administrator reads it before.
  it('says before the reset what else it takes away', () => {
    renderIntel(
      <MemberPasswordResetDialog
        member={noah}
        tenant={TENANT}
        onClose={vi.fn()}
      />,
      { auth },
    )
    const dialog = screen.getByRole('dialog')
    for (const lost of ['passkeys', 'authenticator apps', 'recovery codes'])
      expect(dialog).toHaveTextContent(lost)
  })

  it('sends a typed temporary password once it is long enough, and closes', async () => {
    api.resetMemberPassword.mockResolvedValue(undefined)
    const onClose = vi.fn()
    renderIntel(
      <MemberPasswordResetDialog
        member={noah}
        tenant={TENANT}
        onClose={onClose}
      />,
      { auth },
    )
    const user = userEvent.setup()
    const field = screen.getByLabelText(en.members.passwordResetField, {
      exact: false,
    })
    expect(field).toHaveAttribute('type', 'password')
    const confirm = screen.getByRole('button', {
      name: en.members.passwordReset,
    })
    await user.type(field, 'short')
    expect(confirm).toBeDisabled()
    await user.type(field, '-but-now-long')
    expect(confirm).toBeEnabled()
    await user.click(confirm)
    await waitFor(() =>
      expect(api.resetMemberPassword).toHaveBeenCalledWith(
        'u-noah',
        'short-but-now-long',
        { tenant: TENANT },
      ),
    )
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    expect(
      document.querySelector('[data-step-up-act="resetPassword"]'),
    ).not.toBeNull()
  })

  it('generates a temporary password and shows it this once', async () => {
    api.resetMemberPassword.mockResolvedValue(undefined)
    renderIntel(
      <MemberPasswordResetDialog
        member={noah}
        tenant={TENANT}
        onClose={() => {}}
      />,
      { auth },
    )
    const user = userEvent.setup()
    // A typed password is the administrator's own: nothing offers to copy it.
    expect(
      screen.queryByRole('button', { name: en.members.passwordResetCopy }),
    ).toBeNull()
    await user.click(
      screen.getByRole('button', { name: en.members.passwordResetGenerate }),
    )
    const field = screen.getByLabelText(en.members.passwordResetField, {
      exact: false,
    }) as HTMLInputElement
    expect(field.type).toBe('text')
    expect(field.value).toMatch(/^[A-Za-z2-9]{16}$/)
    // Read aloud or typed from the screen: the monospace face tells 2 from Z.
    expect(field).toHaveClass('font-mono')
    expect(
      screen.getByRole('button', { name: en.members.passwordResetCopy }),
    ).toBeInTheDocument()
    expect(
      screen.getByText(en.members.passwordResetShownOnce),
    ).toBeInTheDocument()
    await user.click(
      screen.getByRole('button', { name: en.members.passwordReset }),
    )
    await waitFor(() =>
      expect(api.resetMemberPassword).toHaveBeenCalledWith(
        'u-noah',
        field.value,
        {
          tenant: TENANT,
        },
      ),
    )
  })

  it('copies the generated password, says so, and takes it back off the clipboard', async () => {
    renderIntel(
      <MemberPasswordResetDialog
        member={noah}
        tenant={TENANT}
        onClose={() => {}}
      />,
      { auth },
    )
    await userEvent
      .setup()
      .click(
        screen.getByRole('button', { name: en.members.passwordResetGenerate }),
      )
    const field = screen.getByLabelText(en.members.passwordResetField, {
      exact: false,
    }) as HTMLInputElement
    const copy = screen.getByRole('button', {
      name: en.members.passwordResetCopy,
    })
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', {
      clipboard: {
        writeText,
        readText: vi.fn().mockResolvedValue(field.value),
      },
    })
    vi.useFakeTimers()
    try {
      await act(async () => {
        fireEvent.click(copy)
      })
      expect(writeText).toHaveBeenCalledWith(field.value)
      expect(screen.getByText(common.ui.copy.copied)).toBeInTheDocument()
      await act(async () => {
        await vi.advanceTimersByTimeAsync(30_000)
      })
      expect(writeText).toHaveBeenLastCalledWith('')
    } finally {
      vi.useRealTimers()
    }
  })

  it('keeps the password and Generate as they are while the reset is on its way', async () => {
    api.resetMemberPassword.mockReturnValue(new Promise(() => {}))
    renderIntel(
      <MemberPasswordResetDialog
        member={noah}
        tenant={TENANT}
        onClose={() => {}}
      />,
      { auth },
    )
    const user = userEvent.setup()
    const generate = screen.getByRole('button', {
      name: en.members.passwordResetGenerate,
    })
    await user.click(generate)
    await user.click(
      screen.getByRole('button', { name: en.members.passwordReset }),
    )
    await waitFor(() => expect(api.resetMemberPassword).toHaveBeenCalled())
    expect(
      screen.getByLabelText(en.members.passwordResetField, { exact: false }),
    ).toBeDisabled()
    expect(generate).toBeDisabled()
  })

  it.each([
    ['sso_account', undefined, en.members.passwordResetSso],
    [
      'account_has_own_credentials',
      undefined,
      en.members.passwordResetOwnCredentials,
    ],
    ['cannot_reset_own_password', undefined, en.members.passwordResetOwn],
    [
      'role_ceiling',
      'role_ceiling_person_above',
      en.members.passwordResetCeiling,
    ],
    ['role_ceiling', 'role_ceiling_directory', errors.roleCeiling.directory],
  ])(
    'says the refusal %s (%s) in the console words and stays open',
    async (code, remedy_key, words) => {
      api.resetMemberPassword.mockRejectedValue(
        new ApiError(409, code, 'engine sentence that may change', undefined, {
          remedy_key,
        }),
      )
      const onClose = vi.fn()
      renderIntel(
        <MemberPasswordResetDialog
          member={noah}
          tenant={TENANT}
          onClose={onClose}
        />,
        { auth },
      )
      const user = userEvent.setup()
      await user.type(
        screen.getByLabelText(en.members.passwordResetField, { exact: false }),
        'temporary-pass-9',
      )
      await user.click(
        screen.getByRole('button', { name: en.members.passwordReset }),
      )
      const alert = await screen.findByRole('alert')
      expect(alert).toHaveTextContent(words)
      // Not by its color alone: the refusal carries the alert's icon.
      expect(alert.querySelector('svg')).not.toBeNull()
      expect(onClose).not.toHaveBeenCalled()
    },
  )
})

describe('People › a member › Reset password', () => {
  const offered = async (member: RosterMemberDTO) => {
    api.memberRoster.mockResolvedValue({ items: [member], has_more: false })
    renderIntel(<PeopleTab />, { auth })
    const user = userEvent.setup()
    await screen.findByText(member.email)
    const actions = screen.queryByRole('button', {
      name: `Row actions for ${member.email}`,
    })
    // A row with nothing to offer has no actions menu at all.
    if (!actions) return null
    await user.click(actions)
    const menu = await screen.findByRole('menu')
    return within(menu).queryByRole('menuitem', {
      name: `Reset the password of ${member.email}`,
    })
  }

  it('is offered for a member whose credentials this organization holds', async () => {
    const item = await offered(noah)
    expect(item).not.toBeNull()
    await userEvent.setup().click(item!)
    expect(
      await screen.findByText(en.members.passwordResetTitle, {
        selector: 'h2',
      }),
    ).toBeInTheDocument()
  })

  it.each([
    [
      'an account the engine does not let this organization reset',
      row({ password_resettable: false }),
    ],
    ['a member above the caller', row({ role: 'owner' })],
    [
      'the caller’s own row',
      row({ user_id: 'u-admin', email: 'marta@larkspur.example' }),
    ],
  ])('is not offered for %s', async (_name, member) => {
    expect(await offered(member)).toBeNull()
  })
})
