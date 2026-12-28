// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { CodeLine } from '@/components/ui/code-line'
import { DisabledReason } from '@/components/ui/disabled-reason'
import { SignIn } from '@/features/first-hour/first-hour'
import {
  isUnsettled,
  ownSignInApi,
  signInApi,
  SIGNING_IN_POLL_MS,
  statusSegment,
  type SignInTool,
  type SignInTransport,
} from '@/features/first-hour/api'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { useStepUpOwner } from '@/stores/step-up'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { toolName } from '@/lib/api/sessions/engine-tools'
import { useEngineToolsComing } from '@/lib/api/sessions/engine-tools-coming'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import { type InstallToolAction, useInstallTool } from './install-tool'

/** Native login is a system administrator action, just like the AI tools page.
 * Account bytes and pending gestures end with the provider room's auth boundary.
 * No list of tools lives here: the sign-in route is the engine's answer, and it refuses a
 * tool that has no official sign-in (400), which this renders as nothing. */
export function ProviderAccountSignIn({
  account,
}: {
  account: ProviderAccountDTO
}) {
  const { isSuperadmin, activeTenant, principal } = useAuth()
  // A person's own login is signed in by that person, on the account's own routes; the
  // operator's routes refuse it, so nobody else is offered a sign-in for it.
  const owned = !!account.owner_id
  const own = owned && account.owner_id === principal?.user_id
  if (
    (owned ? !own : !isSuperadmin) ||
    !activeTenant ||
    account.state !== 'active' ||
    account.auth_source !== 'provider_account_home' ||
    account.provider_record_ref
  )
    return null
  return <AccountSignIn account={account} tenant={activeTenant} own={own} />
}

/** The routes an account's login goes through: a person's own account is signed in by
 * its owner on its own routes, every other account by an operator on AI tools' routes.
 * Memoized per account, so a poll keeps one transport. */
function useAccountTransport(
  accountRef: string,
  own: boolean,
): SignInTransport {
  return useMemo(
    () => (own ? ownSignInApi(accountRef) : signInApi),
    [accountRef, own],
  )
}

/** What the tool itself says of this account's login, read in the account's own home. The
 * list rows and the sign-in panel read the same answer (one key). */
export function useAccountSignInStatus(
  account: ProviderAccountDTO,
  tenant: string,
  enabled = true,
  own = false,
) {
  const transport = useAccountTransport(account.account_ref, own)
  const boundary = useAuthBoundary()
  // Refetching status must not retire the active login's owner.
  const captureStatusOwner = useStepUpOwner()
  // The caller asks for a tool that signs in, which the engine's tool table says: before it
  // is here a tool that runs on a key alone would be asked too, and refused (400).
  const toolsComing = useEngineToolsComing()
  const driver = account.driver as SignInTool
  return useQuery({
    queryKey: [
      ...agentOpsKeys.boundaryScope(tenant, boundary.epoch),
      statusSegment(own),
      account.account_ref,
    ],
    queryFn: async ({ signal }) => {
      const owner = captureStatusOwner()
      const options = owner.begin()
      const retire = () => owner.retire()
      signal.addEventListener('abort', retire, { once: true })
      if (signal.aborted) retire()
      try {
        return await transport.status(
          driver,
          tenant,
          options.signal,
          account.account_ref,
          options,
        )
      } finally {
        signal.removeEventListener('abort', retire)
        owner.retire()
      }
    },
    enabled: enabled && !toolsComing,
    gcTime: 0,
    retry: false,
    refetchInterval: (query) =>
      isUnsettled(query.state.data) ? SIGNING_IN_POLL_MS : false,
  })
}

export function AccountSignIn({
  account,
  tenant,
  autoStart = false,
  onSignedIn,
  quiet = false,
  explainRefusal = false,
  own = false,
}: {
  account: ProviderAccountDTO
  tenant: string
  /** Start the login at once (Add profile continues here). */
  autoStart?: boolean
  /** Runs once the tool says the account is signed in. */
  onSignedIn?: () => void
  /** No status sentence above the flow: the dialog around it already says what it is. */
  quiet?: boolean
  /** Say, in one sentence, that this tool has no official sign-in here (the route's 400)
   * instead of showing nothing: the person asked for one. */
  explainRefusal?: boolean
  /** The caller's own account: signed in on its own routes, by its owner alone. */
  own?: boolean
}) {
  const transport = useAccountTransport(account.account_ref, own)
  const { t } = useTranslation('firstHour')
  const boundary = useAuthBoundary()
  const qc = useQueryClient()
  const captureOwner = useStepUpOwner()
  const requestOptions = useCallback(
    () => captureOwner().begin(),
    [captureOwner],
  )
  const driver = account.driver as SignInTool
  // On AI tools the deployment administrator installs a missing tool from its row.
  const installTool = useInstallTool()
  const queryKey = [
    ...agentOpsKeys.boundaryScope(tenant, boundary.epoch),
    statusSegment(own),
    account.account_ref,
  ]
  const status = useAccountSignInStatus(account, tenant, true, own)
  const refresh = useCallback(() => {
    void qc.invalidateQueries({
      queryKey: [
        ...agentOpsKeys.boundaryScope(tenant, boundary.epoch),
        statusSegment(own),
        account.account_ref,
      ],
    })
    onSignedIn?.()
  }, [qc, tenant, boundary.epoch, account.account_ref, onSignedIn, own])

  // The route refuses a tool with no sign-in; that is not a failed read.
  if (
    status.error instanceof ApiError &&
    status.error.status === 400 &&
    !status.data
  )
    return explainRefusal ? (
      <p role="status" className="text-body text-text-2">
        {t('status.noSignIn')}
      </p>
    ) : null

  return (
    <div className="flex flex-col gap-3">
      {quiet && status.data?.installed && !status.isError ? null : (
        <p role="status" className="text-body">
          {status.isPending
            ? t('common:states.loading')
            : status.isError
              ? t('errors.status')
              : !status.data.installed
                ? t('status.notInstalled')
                : status.data.signed_in
                  ? status.data.account
                    ? t('status.signedInAs', { account: status.data.account })
                    : t('status.signedIn')
                  : status.data.checking
                    ? t('status.checking')
                    : t('status.notSignedIn')}
        </p>
      )}
      {status.data && !status.data.installed && !status.isError ? (
        <div className="flex flex-wrap items-center gap-2">
          {installTool ? (
            <InstallFromRow driver={driver} action={installTool} />
          ) : null}
          <CodeLine inline command={`olivares tool install ${driver}`} />
        </div>
      ) : null}
      {status.isError ? (
        <Button
          variant="secondary"
          className="self-start"
          onClick={() => void status.refetch()}
          offlineOk
        >
          {t('actions.retry')}
        </Button>
      ) : null}
      {status.data?.installed &&
      !status.data.signed_in &&
      !status.data.checking &&
      !status.isError ? (
        <SignIn
          driver={driver}
          accountRef={account.account_ref}
          tenantId={tenant}
          methods={status.data.methods}
          onSignedIn={refresh}
          mutationScope={queryKey}
          requestOptions={requestOptions}
          autoStart={autoStart}
          transport={transport}
        />
      ) : null}
    </div>
  )
}

/** Install, on the row of a tool that is not installed: the AI tools page's own review of the
 * tool's default release. While none can be planned, the reason is said beside it. */
function InstallFromRow({
  driver,
  action,
}: {
  driver: string
  action: InstallToolAction
}) {
  const { t } = useTranslation('firstHour')
  const button = (
    <Button variant="primary" size="sm" onClick={() => action.review(driver)}>
      {t('actions.installTool', { tool: toolName(driver) })}
    </Button>
  )
  return action.disabledReason ? (
    <DisabledReason disabled reason={action.disabledReason} layout="inline">
      {button}
    </DisabledReason>
  ) : (
    button
  )
}
