// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// YOUR ACCOUNTS: the provider accounts that are the person's own (a tool's login only
// they can use), each with its state and the limits its tool reported, never money.
// A person who has none they can use (none at all, or only retired ones) meets one notice
// with one next step, Create my account: the engine makes it (POST /provider-accounts/mine,
// answering the one they have when it exists, and a new one after a retired one). An
// active one that runs on the tool's own login is signed in to the vendor here, by its
// owner, through the tool's own sign-in on the account's routes
// (/provider-accounts/{ref}/sign-in), and signed out the same way (/sign-out): nobody
// else can. A server that cannot keep the login apart from other people's says so.
import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ChevronDown, KeySquare, Plus, Settings, UserRound } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import {
  EditionRefusalNote,
  QueryErrorState,
} from '@/components/layout/query-error-state'
import { BoxedListRow } from '@/components/ui/boxed-list'
import { AppLink } from '@/components/ui/app-link'
import { Button } from '@/components/ui/button'
import { Meter } from '@/components/ui/meter'
import { ToolMark } from '@/features/agentops/tool-mark'
import { editionRefusal } from '@/components/ui/edition-note'
import { Notice } from '@/components/ui/notice'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { OwnAccountSheet } from '@/features/agent-tools/profile-sheet'
import { useProfileList } from '@/features/agent-tools/use-profiles'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { useEngineToolsComing } from '@/lib/api/sessions/engine-tools-coming'
import {
  AccountSignIn,
  useAccountSignInStatus,
} from '@/features/agentops/provider-account-signin'
import {
  engineTool,
  sessionTools,
  toolName,
  toolOffered,
  toolSignsIn,
} from '@/lib/api/sessions/engine-tools'
import type { paths } from '@/lib/api/openapi.gen'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import { useClientSettings } from '@/features/settings/preferences'
import {
  commercialEdition,
  editionCovers,
} from '@/features/console/commercial-edition'
import { http } from '@/lib/api'
import { ApiError } from '@/lib/api/errors'
import { askedIn } from '@/lib/auth/asked-in'
import { useAuth } from '@/lib/auth/context'
import { useFailedActionReporter } from '@/lib/hooks/use-privileged-mutation'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { HomeBox, HomeRows } from './home-box'
import './i18n'

function useInBusinessEdition(): boolean {
  const info = useServerInfo()
  return (
    info.isSuccess === true &&
    editionCovers(commercialEdition(info.data), 'business')
  )
}

const ACCOUNTS = '/v1/m/sessions/provider-accounts'
const MINE = `${ACCOUNTS}/mine`
/** The person's own account the engine made (or the one they already had of the tool). */
type OwnAccountMade =
  paths['/v1/m/sessions/provider-accounts/mine']['post']['responses'][201]['content']['application/json']
/** The account returned when the caller signs out of its vendor login. */
type SignedOutAccount =
  paths['/v1/m/sessions/provider-accounts/{ref}/sign-out']['post']['responses'][200]['content']['application/json']

/** The page's own sentence for the engine's answers a refused Create my account names by
 * its status; a 403 is read by what refused it, and any other failure is
 * accounts.createFailed. */
const CREATE_REFUSED: Record<number, string> = {
  // No such route on an older engine, or the sessions module switched off.
  404: 'accounts.createUnavailable',
  409: 'accounts.createExists',
}

/** A limit the tool reported, as a meter from this share up. */
const LIMIT_WARN = 80

/** The vendor's sign-in is the owner's to run for an active account on the tool's own
 * login; an account on a managed credential has none, and neither has a tool whose login the
 * engine does not run (runsOnKeyOnly), whose sign-in routes refuse it (400): its row offers
 * the person's own API key instead. */
const signsInHere = (a: ProviderAccountDTO) =>
  toolSignsIn(a.driver) !== false &&
  a.state === 'active' &&
  a.auth_source === 'provider_account_home' &&
  !a.provider_record_ref

/** A tool whose own login the engine does not run (no `sign_in` in its tool table: Qwen
 * Code, Mistral Vibe and GLM Agent run on an API key their vendor issues) is used with a key
 * of the person's own, added on Providers: its row offers that, never a sign-in that cannot
 * happen. */
const runsOnKeyOnly = (driver: string) => toolSignsIn(driver) === false

/** The person has this tool in use: a retired account is not, and one that runs on a key or
 * on a local model signs in to no vendor, so it does not take the place of an account of
 * their own (the engine makes that beside it). A tool that only runs on a key has no other. */
const hasInUse = (a: ProviderAccountDTO) =>
  a.state !== 'retired' &&
  (a.auth_source !== 'managed_injection' || runsOnKeyOnly(a.driver))

/** Add an API key for a tool that runs on one: Providers' form opened on the provider kind
 * the tool runs on, and back to this page once the key passes its test. */
function AddKeyLink({ driver }: { driver: string }) {
  const { t } = useTranslation('home')
  const returnTo = window.location.pathname + window.location.search
  const kind = engineTool(driver)?.bindings[0]?.kind
  const query = new URLSearchParams({
    ...(kind ? { add: kind } : {}),
    returnTo,
  })
  return (
    <Button asChild variant="ghost" size="sm">
      <AppLink
        href={`/providers?${query}`}
        aria-label={t('accounts.addKeyFor', { tool: toolName(driver) })}
      >
        <KeySquare aria-hidden />
        {t('accounts.addKey')}
      </AppLink>
    </Button>
  )
}

/** The accounts of one tool, one after the other: a person with two of Codex reads Codex once, with
 * both under it. The tools keep the order their first account has in the list. */
function byTool(own: ProviderAccountDTO[]): ProviderAccountDTO[] {
  const drivers = [...new Set(own.map((a) => a.driver))]
  return drivers.flatMap((d) => own.filter((a) => a.driver === d))
}

/** The accounts that share their tool with another one of the person's: the tool's name alone does
 * not say which of them a control is for. */
const sharesTool = (a: ProviderAccountDTO, own: ProviderAccountDTO[]) =>
  own.some((o) => o.driver === a.driver && o.account_ref !== a.account_ref)

function AccountRow({
  account,
  own,
  tenant,
  follows = false,
}: {
  account: ProviderAccountDTO
  own: ProviderAccountDTO[]
  tenant: string | null
  /** The row above is an account of the same tool: its mark and name stand for this one too. */
  follows?: boolean
}) {
  const { t } = useTranslation(['home', 'firstHour'])
  const inBusiness = useInBusinessEdition()
  const signIn = !!tenant && signsInHere(account)
  // The account's own settings (its runtime and its models) are its owner's to read and
  // set: the sheet the deployment administrator opens from the tool's box. An account its
  // owner cannot use (its tool withdrawn, or a login the server cannot keep apart) offers none.
  const [settings, setSettings] = useState(false)
  // The same read the sign-in panel makes (one cache entry). The sessions module's own 403
  // on it (`module_error`) is the tool's assignment, withdrawn: said as that, never as a
  // failed read, and no sign-in is offered.
  const status = useAccountSignInStatus(account, tenant ?? '', signIn, true)
  const notAssigned =
    status.error instanceof ApiError &&
    status.error.isForbidden &&
    status.error.code === 'module_error'
  // The engine refuses a person's login it cannot keep apart from other people's (502):
  // that is the server's state, said with the check that names its cause.
  const cannotIsolate =
    status.error instanceof ApiError && status.error.status === 502
  const qc = useQueryClient()
  const { epoch } = useAuthBoundary()
  // The tenant of the click travels in the variables: a resume after the session left it is
  // refused, never sent (`askedIn`).
  const signOut = useMutation({
    mutationFn: ({ tenant }: { tenant: string | null }) =>
      http.post<SignedOutAccount>(
        `${ACCOUNTS}/${account.account_ref}/sign-out`,
        {},
        askedIn(tenant),
      ),
    onSuccess: (_data, { tenant }) =>
      qc.invalidateQueries({
        queryKey: agentOpsKeys.boundaryScope(tenant, epoch),
      }),
  })
  const signOutRefusal =
    signOut.error instanceof ApiError && signOut.error.status === 409
      ? t('accounts.signOutBusy')
      : signOut.error
        ? t('accounts.signOutFailed')
        : ''
  // An account that runs on an API key the person bound to it (provider_record_ref) has no
  // vendor sign-in: it is usable on that key, and says so (on 1.0.0 it read «Not
  // signed in. Signing in to your own account is not available» while sessions ran on it).
  const keyName = account.provider_name || account.provider_kind || ''
  const onKey = account.state === 'active' && !!account.provider_record_ref
  const state =
    account.state === 'disabled'
      ? t('accounts.disabled')
      : account.state === 'retired'
        ? t('accounts.retired')
        : account.identity
          ? t('accounts.signedIn', { identity: account.identity })
          : onKey
            ? t('accounts.onKey', { name: keyName })
            : runsOnKeyOnly(account.driver)
              ? t('accounts.keyOnly', { tool: toolName(account.driver) })
              : t('accounts.signInWaits')
  // The limits the tool reported, as the share of each window used; a credit
  // balance is money, and a member is shown none.
  const limits = (account.usage ?? []).flatMap((u) =>
    u.utilization === undefined
      ? []
      : [
          {
            percent: Math.round(u.utilization),
            text: t('accounts.limit', {
              label: u.label,
              percent: Math.round(u.utilization),
            }),
          },
        ],
  )
  // THE ROW in a narrow column (Overview's right column is 20rem): the mark, the tool's name
  // with its state under it, and the row's actions on one line at its end, never wrapped under
  // the name. Settings is a gear (its name and tooltip say what it opens) so that beside Sign out
  // the name keeps room for a whole «Claude Code». A sentence that explains (a withdrawn tool, a login the server cannot keep apart,
  // the tool's own sign-in while it is not signed in) takes the row's full width below.
  const signedIn =
    signIn && !notAssigned && !cannotIsolate && !!status.data?.signed_in
  // The tool's own word for a signed-in login, as its sign-in panel says it.
  const signedInWord = status.data?.account
    ? t('firstHour:status.signedInAs', { account: status.data.account })
    : t('firstHour:status.signedIn')
  const settingsOffered =
    account.state === 'active' && !notAssigned && !cannotIsolate
  // A tool that runs on a key is used with the person's own key: the row offers it.
  const addKey =
    account.state === 'active' &&
    !account.identity &&
    !onKey &&
    runsOnKeyOnly(account.driver)
  // Under another account of its tool the row is its state alone; one that still waits for its
  // sign-in has no state line, so it keeps the name.
  const continues = follows && !(signIn && !signedIn)
  return (
    <BoxedListRow
      role="listitem"
      continues={continues}
      className="flex-wrap items-center gap-x-2.5 gap-y-1.5"
    >
      <ToolMark
        driver={account.driver}
        size="base"
        className={continues ? 'invisible' : undefined}
      />
      <span className="flex min-w-0 flex-1 flex-col">
        <span
          className={continues ? 'sr-only' : 'truncate font-medium text-text'}
        >
          {toolName(account.driver)}
        </span>
        {signedIn ? (
          <span
            className="truncate text-caption text-text-2"
            title={signedInWord}
          >
            {signedInWord}
          </span>
        ) : signIn ? null : account.state === 'disabled' ||
          account.state === 'retired' ? (
          // What to do about it is the whole sentence: it wraps under the name.
          <span className="text-caption break-words text-text-2">{state}</span>
        ) : account.identity ? (
          <span className="truncate text-caption text-text-2" title={state}>
            {state}
          </span>
        ) : onKey ? (
          // Usable on the person's key: the key's name under the tool's, the sentence for
          // the pointer and the reader.
          <span className="text-caption text-text-2" title={state}>
            <span aria-hidden className="block truncate">
              {t('accounts.onKeyShort', { name: keyName })}
            </span>
            <span className="sr-only">{state}</span>
          </span>
        ) : (
          // An account whose login is not signed in here: one short word on the row, the
          // whole sentence (why it cannot be signed in yet) for the pointer and the reader.
          <span className="text-caption text-text-2" title={state}>
            <span aria-hidden className="block truncate">
              {t('firstHour:status.notSignedIn')}
            </span>
            <span className="sr-only">{state}</span>
          </span>
        )}
      </span>
      {signedIn || settingsOffered || addKey ? (
        <span className="flex shrink-0 items-center gap-1 whitespace-nowrap">
          {addKey ? <AddKeyLink driver={account.driver} /> : null}
          {signedIn ? (
            <Button
              type="button"
              variant="secondary"
              size="sm"
              disabled={signOut.isPending}
              onClick={() => signOut.mutate({ tenant })}
            >
              {signOut.isPending
                ? t('accounts.signingOut')
                : t('accounts.signOut')}
            </Button>
          ) : null}
          {settingsOffered ? (
            <TooltipProvider>
              <Tooltip>
                <TooltipTrigger asChild>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t('accounts.settingsFor', {
                      tool: sharesTool(account, own)
                        ? `${toolName(account.driver)}, ${account.display_name || account.name}`
                        : toolName(account.driver),
                    })}
                    onClick={() => setSettings(true)}
                  >
                    <Settings aria-hidden />
                  </Button>
                </TooltipTrigger>
                <TooltipContent>{t('accounts.settings')}</TooltipContent>
              </Tooltip>
            </TooltipProvider>
          ) : null}
        </span>
      ) : null}
      {signIn && notAssigned ? (
        <p className="basis-full text-caption text-text-2">
          {t(
            inBusiness
              ? 'accounts.signInNotAssigned'
              : 'accounts.signInNotAssignedAdmin',
            { tool: toolName(account.driver) },
          )}
        </p>
      ) : signIn && cannotIsolate ? (
        <p role="status" className="basis-full text-caption text-text-2">
          {t('accounts.cannotIsolate')}
        </p>
      ) : signIn && !signedIn ? (
        // What the tool itself says of the login, and its sign-in while it is not. An
        // account that was signed in (it names who) and that the tool now says is not has
        // an ended or expired login: said as that, above the sign-in (§2.6 «expired»).
        <div className="min-w-0 basis-full">
          {account.identity &&
          status.data?.signed_in === false &&
          !status.data.checking ? (
            <p className="text-caption text-text-2">{t('accounts.expired')}</p>
          ) : null}
          <AccountSignIn account={account} tenant={tenant!} own />
        </div>
      ) : null}
      {limits.length > 0 ? (
        <span className="flex basis-full flex-col gap-1">
          {limits.map((l) => (
            <span
              key={l.text}
              className="flex items-center gap-2 text-caption text-text-2 tabular-nums"
            >
              <Meter
                className="w-16 shrink-0"
                value={l.percent}
                warn={l.percent >= LIMIT_WARN}
                over={l.percent >= 100}
              />
              {l.text}
            </span>
          ))}
        </span>
      ) : null}
      {signOutRefusal ? (
        <p role="alert" className="basis-full text-caption text-danger">
          {signOutRefusal}
        </p>
      ) : null}
      {settings ? (
        <OwnAccountSheet account={account} onOpenChange={setSettings} />
      ) : null}
    </BoxedListRow>
  )
}

/** The refusal of Create my account (or of a tool's Sign in, which makes the account first),
 * as the page says it; '' for none or a step-up, which the shared ceremony asks. */
function createRefusalKey(
  failure: ApiError | undefined,
  inBusiness: boolean,
): string {
  if (!failure || failure.isStepUpRequired) return ''
  // The sessions module's own 403 (`module_error`) on this route: the tool is not
  // assigned to this person. The role's is the core's permission gate (`forbidden`).
  if (failure.isForbidden && failure.code === 'module_error')
    return inBusiness
      ? 'accounts.createNotAssigned'
      : 'accounts.createNotAssignedAdmin'
  if (failure.isForbidden) return 'accounts.createForbidden'
  return CREATE_REFUSED[failure.status] ?? 'accounts.createFailed'
}

/** A tool the engine drives that the person has no account of their own for (§2.6: one row
 * per vendor): not signed in, and Sign in makes their account (POST /provider-accounts/mine),
 * whose row then offers the tool's own sign-in. */
function ToolWithoutAccount({ driver }: { driver: string }) {
  const { t } = useTranslation('home')
  const inBusiness = useInBusinessEdition()
  const { activeTenant } = useAuth()
  const { epoch } = useAuthBoundary()
  const qc = useQueryClient()
  const report = useFailedActionReporter('providers')
  // The tenant of the click travels in the variables (a resumed write keeps it).
  const create = useMutation({
    mutationFn: ({ tenant }: { tenant: string | null }) =>
      http.post<OwnAccountMade>(MINE, { driver }, { tenant }),
    onSuccess: (_data, { tenant }) =>
      qc.invalidateQueries({ queryKey: agentOpsKeys.accounts(tenant, epoch) }),
  })
  const signIn = (): void =>
    create.mutate(
      { tenant: activeTenant },
      {
        onError: (err) => {
          if (err instanceof ApiError && err.isStepUpRequired)
            report(err, signIn)
        },
      },
    )
  const refused = createRefusalKey(
    create.error instanceof ApiError ? create.error : undefined,
    inBusiness,
  )
  // A tool that runs on a key: the person adds their own; no account is made for it.
  if (runsOnKeyOnly(driver))
    return (
      <div
        role="listitem"
        className="flex min-w-0 flex-wrap items-center gap-2 rounded-tile border border-line px-2.5 py-2"
      >
        <ToolMark driver={driver} size="base" />
        <span className="min-w-0 flex-1 truncate text-body font-medium text-text">
          {toolName(driver)}
        </span>
        <span className="sr-only">
          {t('accounts.keyOnly', { tool: toolName(driver) })}
        </span>
        <AddKeyLink driver={driver} />
      </div>
    )
  return (
    <div
      role="listitem"
      className="flex min-w-0 flex-wrap items-center gap-2 rounded-tile border border-line px-2.5 py-2"
    >
      <ToolMark driver={driver} size="base" />
      <span className="min-w-0 flex-1 truncate text-body font-medium text-text">
        {toolName(driver)}
      </span>
      <span className="sr-only">{t('accounts.notSignedIn')}</span>
      <Button
        type="button"
        variant="ghost"
        size="sm"
        disabled={create.isPending}
        onClick={signIn}
        aria-label={t('accounts.signInTool', { tool: toolName(driver) })}
      >
        {t('accounts.signInShort')}
      </Button>
      {create.isError && !(create.error instanceof ApiError) ? (
        <p role="alert" className="basis-full text-caption text-danger">
          {t('accounts.createFailed')}
        </p>
      ) : refused ? (
        <p role="alert" className="basis-full text-caption text-danger">
          {t(refused, { tool: toolName(driver) })}
        </p>
      ) : null}
    </div>
  )
}

export function YourAccounts() {
  const { t } = useTranslation(['home', 'errors'])
  const { activeTenant, principal } = useAuth()
  const { epoch } = useAuthBoundary()
  const qc = useQueryClient()
  const defaultTool = useClientSettings((s) => s.sessionDefaults.tool)
  // Drawn only for whoever holds sessions:own-account:write, a person placed in a department
  // included: an account of one's own is in every edition everyone's to add.
  const list = useProfileList()
  const toolsComing = useEngineToolsComing()
  // The notice offers an account of the default tool only when one can be made for it: not
  // a tool the console does not offer (Gemini CLI) nor one that runs on a key only.
  const accountTool = (d: string): boolean =>
    toolOffered(d) && !runsOnKeyOnly(d)
  const tool =
    sessionTools().find((d) => d === defaultTool && accountTool(d)) ??
    sessionTools().find(accountTool)
  const report = useFailedActionReporter('providers')
  const inBusiness = useInBusinessEdition()
  // The tenant of the click travels in the variables: a resume after the session left it is
  // refused, never sent (`askedIn`).
  const create = useMutation({
    mutationFn: ({ tenant }: { tenant: string | null }) =>
      http.post<OwnAccountMade>(MINE, { driver: tool }, askedIn(tenant)),
    onSuccess: (_data, { tenant }) =>
      qc.invalidateQueries({
        queryKey: agentOpsKeys.accounts(tenant, epoch),
      }),
  })
  // A step-up is the shared ceremony, which asks again once it is done; every other
  // refusal is said under the button.
  const makeAccount = (): void =>
    create.mutate(
      { tenant: activeTenant },
      {
        onError: (err) => {
          if (err instanceof ApiError && err.isStepUpRequired)
            report(err, makeAccount)
        },
      },
    )
  // An engine without the accounts read leaves the page as it was.
  if (list.error instanceof ApiError && list.error.status === 404) return null
  // An account of one's own belongs to a person: a sign-in with no person behind it (a
  // token) has none and is offered none, as the engine refuses it one.
  if (!principal?.user_id) return null
  // Retired ones too: an own account in any state is theirs, and no other is made.
  const all: ProviderAccountDTO[] = [
    ...(list.data?.accounts ?? []),
    ...(list.data?.disabled ?? []),
    ...(list.data?.retired ?? []),
  ]
  const own = byTool(
    all.filter((a) => !!a.owner_id && a.owner_id === principal?.user_id),
  )
  // "None of your own" is said only of a whole list; a retired one is not one they can
  // use, and Create my account makes a new one (the retired ones stay listed). Nor before
  // the engine's tool table is here: it says which tool that new one can be of.
  const none =
    !toolsComing &&
    !!list.data &&
    !list.data.truncated &&
    own.every((a) => a.state === 'retired')
  if (list.isSuccess && own.length === 0 && (!none || !tool)) return null
  // Every other tool the engine drives with no account of theirs in use (§2.6: one row per
  // vendor); one that runs on a key is not
  // one (hasInUse). The notice already offers the default one when they have none.
  const missing = list.isSuccess
    ? sessionTools().filter(
        (d) =>
          toolOffered(d) &&
          !own.some((a) => a.driver === d && hasInUse(a)) &&
          !(none && d === tool),
      )
    : []
  // A 403 is not one thing: a step-up, an edition answer, a tenant that has not
  // admitted the person and a policy each say what they are, and only a refusal by
  // role reads as the role's.
  const failure = create.error instanceof ApiError ? create.error : undefined
  const edition = editionRefusal(failure)
  const admission =
    failure?.isForbidden && failure.code === 'tenant_admission_required'
  // The sessions module's own 403 (`module_error`) on this route: the tool is not
  // assigned to this person. The role's is the core's permission gate (`forbidden`).
  const notAssigned = failure?.isForbidden && failure.code === 'module_error'
  const policy = failure?.isForbidden
    ? (failure.detailString('policy_name') ?? failure.detailString('policy'))
    : undefined
  const refused = notAssigned
    ? inBusiness
      ? 'accounts.createNotAssigned'
      : 'accounts.createNotAssignedAdmin'
    : failure?.isForbidden
      ? 'accounts.createForbidden'
      : failure
        ? CREATE_REFUSED[failure.status]
        : ''

  return (
    <HomeBox title={t('accounts.title')}>
      {list.isError ? (
        // A failed read is not a missing account, and the two never look alike. A
        // refusal is not a failure either: it says who can grant it, no Retry.
        <QueryErrorState
          error={list.error}
          title={t('accounts.unavailableTitle')}
          description={t('accounts.unavailableDescription')}
          retry={() => void list.refetch()}
        />
      ) : list.isPending ? (
        <div role="status" className="px-4 pb-4">
          <span className="sr-only">{t('accounts.loading')}</span>
          <Skeleton className="h-10 w-full" />
        </div>
      ) : none ? (
        <div className="px-4 pb-4">
          <Notice tone="warn" icon={<UserRound />}>
            <p>{t('accounts.none', { tool: toolName(tool!) })}</p>
            <Button
              type="button"
              variant="secondary"
              size="sm"
              className="mt-2"
              disabled={create.isPending}
              onClick={makeAccount}
            >
              {t('accounts.create')}
            </Button>
            {!create.isError || failure?.isStepUpRequired ? null : edition ? (
              <EditionRefusalNote refusal={edition} className="mt-2" />
            ) : (
              <p role="alert" className="mt-2 text-danger">
                {admission ? (
                  <>
                    <span className="block">
                      {t('errors:tenantAdmission.title')}
                    </span>
                    <span className="block">
                      {t('errors:tenantAdmission.description')}
                    </span>
                  </>
                ) : policy ? (
                  t('errors:forbidden.deniedByPolicy', { policy })
                ) : (
                  t(refused || 'accounts.createFailed', {
                    tool: toolName(tool!),
                  })
                )}
              </p>
            )}
            {own.length > 0 ? (
              <HomeRows
                role="list"
                aria-label={t('accounts.title')}
                className="mt-2"
              >
                {own.map((a, i) => (
                  <AccountRow
                    key={a.account_ref}
                    account={a}
                    own={own}
                    tenant={activeTenant}
                    follows={own[i - 1]?.driver === a.driver}
                  />
                ))}
              </HomeRows>
            ) : null}
          </Notice>
        </div>
      ) : (
        <HomeRows role="list" aria-label={t('accounts.title')}>
          {own.map((a, i) => (
            <AccountRow
              key={a.account_ref}
              account={a}
              own={own}
              tenant={activeTenant}
              follows={own[i - 1]?.driver === a.driver}
            />
          ))}
        </HomeRows>
      )}
      {missing.length > 0 ? (
        // The tools not connected yet, folded: one line until the person asks for them,
        // then a compact grid of marks, each with its one Sign in.
        <details className="group border-t border-line">
          <summary className="flex cursor-pointer list-none items-center gap-2 px-4 py-2.5 text-body font-medium text-text focus-ring hover:bg-hover [&::-webkit-details-marker]:hidden">
            <Plus aria-hidden className="size-4 text-text-2" />
            <span className="flex-1">{t('accounts.connectAnother')}</span>
            <span className="text-caption text-text-2 tabular-nums">
              {missing.length}
            </span>
            <ChevronDown
              aria-hidden
              className="size-4 text-text-2 transition-transform duration-fast group-open:rotate-180"
            />
          </summary>
          <div
            role="list"
            aria-label={t('accounts.otherTools')}
            className="grid grid-cols-1 gap-2 px-4 pb-4 sm:grid-cols-2 lg:grid-cols-1 xl:grid-cols-2"
          >
            {missing.map((d) => (
              <ToolWithoutAccount key={d} driver={d} />
            ))}
          </div>
        </details>
      ) : null}
    </HomeBox>
  )
}
