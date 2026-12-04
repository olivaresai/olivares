// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A PERSON'S ACCOUNTS, AS AN ADMINISTRATOR SEES THEM (B1 §2.6): per person and tool, only the
// state of their own account and a Sign out (POST /provider-accounts/{ref}/sign-out, which the
// engine lets an administrator of profiles run on any account). Nothing here uses or opens the
// account: an administrator can sign a person's login out, never use it.
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { toolName } from '@/lib/api/sessions/engine-tools'
import type { paths } from '@/lib/api/openapi.gen'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import { http } from '@/lib/api'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import './i18n'

/** An account as an engine with own accounts answers it: `owner_id` names its person. */
export type OwnedAccount = ProviderAccountDTO & { owner_id?: string }
/** The account, signed out: its home holds no login. */
type SignedOut =
  paths['/v1/m/sessions/provider-accounts/{ref}/sign-out']['post']['responses'][200]['content']['application/json']

function PersonAccount({ account }: { account: OwnedAccount }) {
  const { t } = useTranslation('home')
  const { activeTenant } = useAuth()
  const { epoch } = useAuthBoundary()
  const qc = useQueryClient()
  // The tenant of the click travels in the variables (a resumed write keeps it).
  const signOut = useMutation({
    mutationFn: ({ tenant }: { tenant: string | null }) =>
      http.post<SignedOut>(
        `/v1/m/sessions/provider-accounts/${account.account_ref}/sign-out`,
        {},
        { tenant },
      ),
    onSuccess: (_data, { tenant }) =>
      qc.invalidateQueries({ queryKey: agentOpsKeys.accounts(tenant, epoch) }),
  })
  const state =
    account.state === 'disabled'
      ? t('accounts.disabled')
      : account.identity
        ? t('accounts.signedIn', { identity: account.identity })
        : t('accounts.notSignedIn')
  const refusal =
    signOut.error instanceof ApiError && signOut.error.status === 409
      ? t('accounts.signOutBusy')
      : signOut.error
        ? t('accounts.theirSignOutFailed')
        : ''
  return (
    <li className="flex flex-wrap items-center gap-x-2 text-caption text-muted-foreground">
      <span className="font-medium text-foreground">
        {toolName(account.driver)}
      </span>
      <span>{state}</span>
      {account.state === 'active' && account.identity ? (
        <Button
          type="button"
          variant="link"
          size="sm"
          disabled={signOut.isPending}
          onClick={() => signOut.mutate({ tenant: activeTenant })}
        >
          {signOut.isPending ? t('accounts.signingOut') : t('accounts.signOut')}
        </Button>
      ) : null}
      {refusal ? (
        <span role="alert" className="basis-full text-danger">
          {refusal}
        </span>
      ) : null}
    </li>
  )
}

/** The person's own accounts in use (retired ones are not), each with its state and Sign out. */
export function PersonAccounts({ accounts }: { accounts: OwnedAccount[] }) {
  const { t } = useTranslation('home')
  if (accounts.length === 0) return null
  return (
    <ul aria-label={t('accounts.theirAccounts')} className="mt-1 flex flex-col">
      {accounts.map((a) => (
        <PersonAccount key={a.account_ref} account={a} />
      ))}
    </ul>
  )
}
