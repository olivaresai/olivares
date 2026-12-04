// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { StateChip, useProfileDetail } from '@/features/agent-tools/profile-row'
import '@/features/agent-tools/i18n'
import { isSigningIn } from '@/features/first-hour/api'
import { useAuth } from '@/lib/auth/context'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import { useAccountSignInStatus } from './provider-account-signin'

/** On its owner's row: an own account whose sign-in ended says so, in amber, with why and
 * the way back (its sheet holds the sign-in). Signed in, or not readable yet, it says
 * nothing here: its usage says the rest. */
export function OwnSignInState({
  account,
  onSignIn,
}: {
  account: ProviderAccountDTO
  onSignIn: () => void
}) {
  const { activeTenant, principal } = useAuth()
  const { t } = useTranslation('agentTools')
  const own = !!account.owner_id && account.owner_id === principal?.user_id
  const status = useAccountSignInStatus(
    account,
    activeTenant ?? '',
    own &&
      !!activeTenant &&
      account.state === 'active' &&
      account.auth_source === 'provider_account_home' &&
      !account.provider_record_ref,
    true,
  )
  const data = status.data
  const detail = useProfileDetail({
    kind: 'account',
    signedIn: data?.signed_in,
    expired: data?.signed_in === false && !!data.last_signed_in_at,
    lastSignedIn: data?.last_signed_in_at,
    endedReason: data?.ended_reason,
  })
  if (!own || !data || data.signed_in || isSigningIn(data) || !data.installed)
    return null
  return (
    <span className="flex flex-wrap items-center gap-x-2 gap-y-1 pt-1">
      <StateChip tone="wait">
        {data.last_signed_in_at
          ? t('profiles.expired')
          : t('profiles.signedOut')}
      </StateChip>
      <span className="text-caption text-text-2">{detail}</span>
      <Button
        variant="ghost"
        size="sm"
        onClick={(event) => {
          event.stopPropagation()
          onSignIn()
        }}
      >
        {t('profiles.signIn')}
        <span className="sr-only"> {account.display_name || account.name}</span>
      </Button>
    </span>
  )
}
