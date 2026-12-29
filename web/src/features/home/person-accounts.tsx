// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A PERSON'S ACCOUNTS, AS AN ADMINISTRATOR SEES THEM (B1 §2.6): per person and tool, only the
// state of their own account and a Sign out (POST /provider-accounts/{ref}/sign-out, which the
// engine lets an administrator of profiles run on any account). Nothing here uses or opens the
// account: an administrator can sign a person's login out, never use it. A Sign out empties the
// account's home, another person's conversation records included, so it is asked first.
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { toolName } from '@/lib/api/sessions/engine-tools'
import type { paths } from '@/lib/api/openapi.gen'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import { http } from '@/lib/api'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { formatDateTime } from '@/lib/format'
import './i18n'

/** An account as an engine with own accounts answers it: `owner_id` names its person. */
export type OwnedAccount = ProviderAccountDTO & { owner_id?: string }
/** The account, signed out: its home holds no login. */
type SignedOut =
  paths['/v1/m/sessions/provider-accounts/{ref}/sign-out']['post']['responses'][200]['content']['application/json']

/** What an administrator is told of the account's login: the provider key it runs on, who is
 * signed in when the engine names them, whether its home holds a login, or, where the engine
 * cannot tell, when it was last signed in. Never «Not signed in» for a login nobody looked for. */
function useLoginState(account: OwnedAccount): {
  words: string
  signedOut?: true
} {
  const { t } = useTranslation('home')
  if (account.state === 'disabled')
    return { words: t('accounts.disabled'), signedOut: true }
  if (
    account.auth_source === 'managed_injection' ||
    account.provider_record_ref
  )
    return {
      words: account.provider_name
        ? t('accounts.onKeyShort', { name: account.provider_name })
        : t('accounts.keyOnly', { tool: toolName(account.driver) }),
      signedOut: true,
    }
  if (account.identity)
    return { words: t('accounts.signedIn', { identity: account.identity }) }
  if (account.login_present) return { words: t('accounts.signedInHere') }
  if (account.login_present === false)
    return { words: t('accounts.notSignedIn'), signedOut: true }
  return {
    words: account.last_login_at
      ? t('accounts.lastSignedIn', {
          when: formatDateTime(account.last_login_at),
        })
      : t('accounts.signInUnknown'),
  }
}

function PersonAccount({ account }: { account: OwnedAccount }) {
  const { t } = useTranslation('home')
  const { activeTenant } = useAuth()
  const { epoch } = useAuthBoundary()
  const qc = useQueryClient()
  const [asking, setAsking] = useState(false)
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
    // A refusal is said in the account's row.
    onSettled: () => setAsking(false),
  })
  const login = useLoginState(account)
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
      <span>{login.words}</span>
      {/* A home the operator keeps is never emptied by the engine: no Sign out for it. */}
      {account.state === 'active' &&
      !login.signedOut &&
      account.home_mode !== 'adopted' ? (
        <Button
          type="button"
          variant="link"
          size="flush"
          disabled={signOut.isPending}
          onClick={() => setAsking(true)}
        >
          {signOut.isPending ? t('accounts.signingOut') : t('accounts.signOut')}
        </Button>
      ) : null}
      {refusal ? (
        <span role="alert" className="basis-full text-danger">
          {refusal}
        </span>
      ) : null}
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        title={t('accounts.theirSignOutTitle', {
          tool: toolName(account.driver),
        })}
        description={t('accounts.theirSignOutWhat')}
        confirmLabel={t('accounts.signOut')}
        tone="danger"
        pending={signOut.isPending}
        onConfirm={() => signOut.mutate({ tenant: activeTenant })}
      />
    </li>
  )
}

/** How many of a person's accounts their row shows before the rest is asked for: someone with an
 * account of every tool made a row taller than the page. */
const SHOWN = 3

/** The person's own accounts in use (retired ones are not), each with its state and Sign out. */
export function PersonAccounts({ accounts }: { accounts: OwnedAccount[] }) {
  const { t } = useTranslation('home')
  const [all, setAll] = useState(false)
  if (accounts.length === 0) return null
  // One more than SHOWN is drawn: the control would take its line.
  const folded = accounts.length > SHOWN + 1 ? accounts.length - SHOWN : 0
  return (
    <>
      <ul
        aria-label={t('accounts.theirAccounts')}
        className="mt-1 flex flex-col"
      >
        {(folded && !all ? accounts.slice(0, SHOWN) : accounts).map((a) => (
          <PersonAccount key={a.account_ref} account={a} />
        ))}
      </ul>
      {folded ? (
        <Button
          type="button"
          variant="link"
          size="flush"
          aria-expanded={all}
          onClick={() => setAll(!all)}
          offlineOk
        >
          {all ? t('needs.fewer') : t('needs.more', { count: folded })}
        </Button>
      ) : null}
    </>
  )
}
