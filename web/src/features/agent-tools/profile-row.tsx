// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// One row per profile of a tool: its name, how it signs in and whether it is ready, then
// one state word or one Sign in button, then an arrow that opens the profile.
import { ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { StatusChip } from '@/components/ui/status-chip'
import { Switch } from '@/components/ui/switch'
import { Button } from '@/components/ui/button'
import { ProviderAccent } from '@/features/agentops/provider-accent'
import { useProfileProviders } from '@/features/agentops/profile-authentication'
import { isSigningIn, type SignInTool } from '@/features/first-hour/api'
import { useAccountSignInStatus } from '@/features/agentops/provider-account-signin'
import { AccountUsage, hasFigures } from '@/features/agentops/account-usage'
import { toolSignsIn } from '@/lib/api/sessions/engine-tools'
import type {
  ProviderAccountDTO,
  ProviderAccountUsage,
} from '@/lib/api/sessions/types'
import {
  useToolReadiness,
  useToolStatus,
} from '@/features/first-hour/first-hour'
import { useAuth } from '@/lib/auth/context'
import { formatDate, formatMicroUsd } from '@/lib/format'
import { cn } from '@/lib/utils'
import { accountLabel } from './account-marks'
import { useOwnAccount } from './own-account'
import { planName } from './plan-name'
import { SPEND_DAYS, useSpend, type Spend } from './use-spend'
import type { ProfileEnabled } from './use-profile-enabled'

/** What a row says about a profile, in the words the page prints. */
export type ProfileState =
  | {
      kind: 'account'
      signedIn: boolean | undefined
      /** The tool still runs a login: no second one is offered. */
      signingIn?: boolean
      /** Signed out, but signed in through the product before (the sign-in status read's
       * last_signed_in_at): it ended, which is not the same as one that never was. */
      expired?: boolean
      /** When the product last confirmed the sign-in (RFC 3339), with `expired`. */
      lastSignedIn?: string
      /** Why it ended, when the engine can tell (the status read's ended_reason). */
      endedReason?: 'credential_removed' | 'credential_refused'
      failed?: boolean
      error?: string
      /** The plan its tool reports, as its vendor names it ("Claude Max"). */
      plan?: string
      /** The account the tool says is signed in (its own status read). */
      who?: string
      /** Another person's own login: that person reads and signs it in, on its own routes. */
      othersOwn?: boolean
      /** A tool whose own login the engine does not run (no `sign_in` in its tool table). */
      noSignIn?: boolean
    }
  | { kind: 'key'; name?: string; hint?: string }

export interface ProfileRowModel {
  /** The row's stable id: the account's name, or `default` for the default login. */
  id: string
  /** What the row is called: the account's display name, else its name, or "Default
   * sign-in". */
  name: string
  /** The account's stored accent: the dot before the name. */
  accent?: string
  /** The account's own name when a display name hides it: the CLI names the account by it. */
  handle?: string
  state: ProfileState
  /** Ready to start a session. */
  ready: boolean
  /** The profile cannot run: switched off, or a key it needs is gone. */
  off?: boolean
  /** The windows the account's tool last reported; for the default login, the ones the
   * engine's readiness answer carries for the tool's own login. */
  usage?: ProviderAccountUsage[]
  /** What a profile that runs on an API key spent in 30 days, where the person is told
   * money and the engine gave it: the figure a key has in place of a plan window. */
  spend?: Spend
}

export { isSigningIn }

/** Compatibility name for the AI-tools states; styling lives in components/ui. */
export function StateChip({
  tone,
  children,
}: {
  tone: 'ready' | 'wait' | 'off'
  children: string
}) {
  return (
    <StatusChip
      tone={tone === 'ready' ? 'ok' : tone === 'wait' ? 'warn' : 'neutral'}
    >
      {children}
    </StatusChip>
  )
}

/** "Account · signed in · Claude Max", "API key · Local stub · sk-…7f2a". */
export function useProfileDetail(state: ProfileState): string {
  const { t, i18n } = useTranslation('agentTools')
  if (state.kind === 'key') {
    if (!state.name) return t('profiles.keyNone')
    return state.hint
      ? t('profiles.keyDetail', { name: state.name, hint: state.hint })
      : t('profiles.keyName', { name: state.name })
  }
  if (state.othersOwn)
    return [t('profiles.accountOthersOwn'), state.plan]
      .filter(Boolean)
      .join(' · ')
  if (state.failed) return t('profiles.accountUnreadable')
  if (state.noSignIn) return t('profiles.accountNotSignedIn')
  if (state.signingIn) return t('profiles.accountSigningIn')
  if (state.signedIn === undefined) return t('profiles.accountChecking')
  // Signed out after being signed in: when it last was, and why it ended when the engine can
  // tell from the tool's own credential file (gone, or kept and no longer accepted).
  const ended = {
    credential_removed: 'profiles.accountEndedRemoved',
    credential_refused: 'profiles.accountEndedRefused',
  } as const
  const text =
    !state.signedIn && state.expired && state.lastSignedIn
      ? t(
          state.endedReason
            ? ended[state.endedReason]
            : 'profiles.accountSignedOutSince',
          { date: formatDate(state.lastSignedIn, i18n.language) },
        )
      : t(
          state.signedIn
            ? 'profiles.accountSignedIn'
            : 'profiles.accountNotSignedIn',
        )
  if (!state.signedIn) return text
  return [text, state.plan, state.who].filter(Boolean).join(' · ')
}

export function ProfileRowView({
  model,
  onOpen,
  onSignIn,
  enabled,
}: {
  model: ProfileRowModel
  onOpen: () => void
  onSignIn: () => void
  /** The profile's on/off switch; absent for the default login and for a role that
   * cannot change profiles. */
  enabled?: ProfileEnabled
}) {
  const { t } = useTranslation('agentTools')
  const detail = useProfileDetail(model.state)
  // The account name ends the line and a phone width cuts it first: the title keeps it.
  const line = model.handle ? `${model.handle} · ${detail}` : detail
  const needsSignIn =
    model.state.kind === 'account' && model.state.signedIn === false
  const signingIn = model.state.kind === 'account' && !!model.state.signingIn
  // The whole row opens the profile (the name's button covers it); the state, or the
  // Sign in button above it, comes before the arrow, which ends the row.
  return (
    <li
      className="relative grid min-h-14 grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-x-3 px-4 py-2 transition-colors duration-fast hover:bg-hover active:bg-[var(--pressed)] sm:grid-cols-[minmax(0,1fr)_auto_auto_auto]"
      data-testid={`profile-${model.id}`}
    >
      <button
        type="button"
        onClick={onOpen}
        className={cn(
          'col-start-1 row-start-1 flex min-w-0 flex-col rounded-ctl py-1 text-left outline-none',
          'after:absolute after:inset-0 after:content-[""]',
          'focus-ring',
        )}
      >
        <span className="flex min-w-0 items-center text-body font-medium text-text">
          <ProviderAccent accent={model.accent} />
          <span className="truncate">{model.name}</span>
        </span>
        <span className="truncate text-caption text-text-2" title={line}>
          {line}
        </span>
        {model.state.kind === 'account' &&
        model.state.failed &&
        model.state.error ? (
          <span className="break-words text-caption text-warning" role="status">
            {model.state.error}
          </span>
        ) : null}
      </button>
      {/* The limit sits beside the state at the right (A2); a phone keeps it under the
          name. One element: the grid places it. */}
      {model.state.kind === 'key' && model.spend && !hasFigures(model.usage) ? (
        <ProfileSpend
          spend={model.spend}
          className="col-start-1 row-start-2 truncate pb-1 sm:col-start-2 sm:row-start-1 sm:pb-0"
        />
      ) : (
        <AccountUsage
          usage={model.usage}
          className="col-start-1 row-start-2 truncate pb-1 sm:col-start-2 sm:row-start-1 sm:pb-0"
        />
      )}
      <span className="relative z-10 col-start-2 row-span-2 row-start-1 flex shrink-0 items-center sm:col-start-3 sm:row-span-1">
        {needsSignIn && signingIn ? (
          // The tool confirms the login, not this page: until then nothing new starts.
          <Button variant="secondary" size="sm" disabled>
            {t('profiles.signingIn')}
            <span className="sr-only"> {model.name}</span>
          </Button>
        ) : needsSignIn ? (
          // Signed out is a state: the word in amber with its dot, then the quiet way back.
          <>
            <StateChip tone="wait">
              {model.state.kind === 'account' && model.state.expired
                ? t('profiles.expired')
                : t('profiles.signedOut')}
            </StateChip>
            <Button
              variant="ghost"
              size="sm"
              className="ml-2"
              onClick={onSignIn}
            >
              {t('profiles.signIn')}
              <span className="sr-only"> {model.name}</span>
            </Button>
          </>
        ) : model.off ? (
          <StateChip tone="off">{t('profiles.off')}</StateChip>
        ) : model.ready ? (
          <StateChip tone="ready">{t('profiles.ready')}</StateChip>
        ) : model.state.kind === 'key' ? (
          <StateChip tone="wait">{t('profiles.needsKey')}</StateChip>
        ) : model.state.failed ? (
          // An account whose sign-in could not be read: its line says why.
          <StateChip tone="off">{t('providers.state.error')}</StateChip>
        ) : null}
        {enabled?.set ? (
          <Switch
            className="ml-3"
            checked={enabled.on}
            disabled={enabled.pending}
            onCheckedChange={enabled.set}
            // Named by what it decides, the same on and off: its state is its own.
            aria-label={t('profiles.useForNew', { name: model.name })}
          />
        ) : null}
      </span>
      <ChevronRight
        aria-hidden
        data-slot="row-arrow"
        className="col-start-3 row-span-2 row-start-1 size-4 shrink-0 text-text-3 sm:col-start-4 sm:row-span-1"
      />
    </li>
  )
}

/** The words of a spend, by whose sessions it totals. */
const SPEND_WORDS = {
  all: {
    amount: 'profiles.spend.amount',
    unreported: 'profiles.spend.unreported',
    none: 'profiles.spend.none',
  },
  own: {
    amount: 'profiles.spend.ownAmount',
    unreported: 'profiles.spend.ownUnreported',
    none: 'profiles.spend.ownNone',
  },
} as const

/** "$4.20 in 30 days", "Cost not reported in 30 days" or "No sessions in 30 days": what a
 * profile on an API key spent. Never $0.00 for a profile that did not run or whose runs
 * reported no cost. */
function ProfileSpend({
  spend,
  className,
}: {
  spend: Spend
  className?: string
}) {
  const { t, i18n } = useTranslation('agentTools')
  // Below Engineer the engine totals the person's own sessions only: the words say so.
  const words = spend.own ? SPEND_WORDS.own : SPEND_WORDS.all
  const text =
    spend.runs === 0
      ? t(words.none, { days: SPEND_DAYS })
      : spend.microUsd === null
        ? t(words.unreported, { days: SPEND_DAYS })
        : t(words.amount, {
            amount: formatMicroUsd(spend.microUsd, { locale: i18n.language }),
            days: SPEND_DAYS,
          })
  return (
    <span
      data-testid="profile-spend"
      className={cn('text-caption tabular-nums text-text-2', className)}
    >
      {text}
    </span>
  )
}

/** The key a profile runs on, by name and hint, when it runs on one. */
function useKeyOf(account: ProviderAccountDTO): {
  name?: string
  hint?: string
} {
  const keyed =
    account.auth_source === 'managed_injection' && !!account.provider_record_ref
  // The key is named whatever its kind: the engine already checked it serves the tool.
  const { records } = useProfileProviders(null, keyed)
  if (!keyed) return {}
  const record = records.find(
    (r) => r.provider_ref === account.provider_record_ref,
  )
  return record
    ? { name: record.display_name || record.kind, hint: record.key_hint }
    : {}
}

/** The model of an account row: its sign-in read from the tool, or the key it runs on. */
export function useAccountRow(account: ProviderAccountDTO): ProfileRowModel {
  const { activeTenant } = useAuth()
  const keyed = account.auth_source === 'managed_injection'
  const own = useOwnAccount(account)
  // Another person's own login is theirs to read and sign in: the operator's routes refuse it.
  const othersOwn = !!account.owner_id && !own
  const noSignIn = toolSignsIn(account.driver) === false
  const status = useAccountSignInStatus(
    account,
    activeTenant ?? '',
    !keyed &&
      !othersOwn &&
      !noSignIn &&
      !!activeTenant &&
      account.state === 'active',
    own,
  )
  const key = useKeyOf(account)
  const spend = useSpend('account').of(account.account_ref)
  const off = account.state !== 'active'
  const label = accountLabel(account)
  const shown = {
    id: account.name,
    name: label,
    accent: account.accent,
    handle: label === account.name ? undefined : account.name,
  }
  if (keyed)
    return {
      ...shown,
      state: { kind: 'key', ...key },
      ready: !off && !!account.provider_record_ref,
      off,
      usage: account.usage,
      spend,
    }
  // A status still checking is unknown, as before the first answer.
  const signedIn =
    status.data && !status.data.checking ? status.data.signed_in : undefined
  return {
    ...shown,
    state: {
      kind: 'account',
      signedIn,
      signingIn: signedIn === false && isSigningIn(status.data),
      expired: signedIn === false && !!status.data?.last_signed_in_at,
      lastSignedIn: status.data?.last_signed_in_at,
      endedReason: status.data?.ended_reason,
      failed: status.isError,
      error: status.error instanceof Error ? status.error.message : undefined,
      // The plan the engine last read for the account, else the one its sign-in read reports.
      plan: planName(account.driver, account.plan || status.data?.plan),
      who: signedIn ? status.data?.account : undefined,
      othersOwn,
      noSignIn,
    },
    ready: !off && signedIn === true,
    off,
    usage: account.usage,
  }
}

/** The tenant's default login: the first profile of a tool until a named profile is it. It
 * has no name of its own, so it is called what it is, never the tool's key. It signs in
 * with the tool's own login, or runs on the key the tool resolves to. */
export function useDefaultRow(driver: string): {
  model: ProfileRowModel
  /** The sign-in route refused the tool: it has no login of its own. */
  noSignIn: boolean
} {
  const { t } = useTranslation('agentTools')
  const status = useToolStatus(driver as SignInTool)
  const answer = useToolReadiness(driver)
  const signedIn =
    status.data && !status.data.checking ? status.data.signed_in : undefined
  // A key the provider refused runs nothing: the tool's own sign-in stays the way in.
  const key =
    signedIn === false && answer?.reason === 'api_key' && answer.ready
      ? answer.provider
      : undefined
  // The readiness names the key; its hint is on the record.
  const { records } = useProfileProviders(driver, !!key)
  const hint = records.find(
    (r) => r.provider_ref === key?.provider_ref,
  )?.key_hint
  const noSignIn =
    toolSignsIn(driver) === false ||
    (status.isError &&
      typeof status.error === 'object' &&
      (status.error as { status?: number }).status === 400)
  const model: ProfileRowModel = key
    ? {
        id: 'default',
        name: t('profiles.default'),
        state: {
          kind: 'key',
          name: key.display_name || key.kind,
          hint,
        },
        ready: true,
      }
    : {
        id: 'default',
        name: t('profiles.default'),
        state: {
          kind: 'account',
          signedIn,
          signingIn: signedIn === false && isSigningIn(status.data),
          failed: status.isError,
          error:
            status.error instanceof Error ? status.error.message : undefined,
          plan: planName(driver, status.data?.plan),
          who: signedIn ? status.data?.account : undefined,
        },
        ready: signedIn === true,
        // Its 5-hour and weekly windows (U7), from the readiness answer.
        usage: signedIn ? answer?.usage : undefined,
      }
  return { model, noSignIn }
}
