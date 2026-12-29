// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Which profile a new session of a tool runs under. The
// default login is the first profile and is picked by the engine's own rule (no profile
// named); a named profile is sent by its reference, even when it is the only choice.
import { useQueries, useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { accountLabel } from '@/features/agent-tools/account-marks'
import {
  needsDefaultRow,
  providerUsable,
  useProfileList,
} from '@/features/agent-tools/use-profiles'
import '@/features/agent-tools/i18n'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { limitReached } from '@/features/agentops/account-usage'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import type {
  ProviderAccountDTO,
  ProviderAccountUsage,
  RunDTO,
} from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { ownSignInApi, signInApi, statusSegment } from './api'
import type { SignInTool } from './api'
import { useToolsReadiness } from './setup-progress'

/**
 * The profile the engine's own rule would reuse for a new session of `tool` (read only,
 * nothing is created). The New session form and the advanced launch both read it, so
 * the default sign-in is the same in both; one read, one cache entry.
 */
export function useReuseProfile(tool: string | undefined, enabled: boolean) {
  const boundary = useAuthBoundary()
  const eligible = enabled && !!boundary.tenant && !!tool
  const query = useQuery({
    queryKey: [
      ...agentOpsKeys.boundaryScope(boundary.tenant, boundary.epoch),
      'reuse-profile',
      tool,
    ],
    queryFn: ({ signal }) =>
      agentOpsApi.previewProfile(tool!, { tenant: boundary.tenant, signal }),
    enabled: eligible,
    retry: false,
  })
  // Disabled queries still expose cached data. An ineligible tool must not take a
  // former sign-in as its default, even while that profile remains in the cache.
  return { ...query, data: eligible ? query.data : undefined }
}

export interface SessionProfileChoice {
  /** '' for the default login, else the profile's reference. */
  value: string
  /** The account's display name, else its name; the default login is called what it is. */
  label: string
  /** The account's stored accent, for the dot beside the label. */
  accent?: string
  ready: boolean
  /** The windows the account's tool last reported; for the default login, the ones the
   * engine's readiness answer carries for the tool's own login. */
  usage?: ProviderAccountUsage[]
  /** Why it cannot start: its login is missing, or the key it runs on is missing, revoked or
   * switched off. */
  missing?: 'signIn' | 'key'
  /** A window its tool reported at 100 %: a first turn there fails with the tool's limit,
   * so it is listed last, cannot be picked, and is never the one preselected. */
  atLimit?: boolean
  /** True when the default row (`value === ''`) stands for a named ready API-key provider
   * rather than the generic "Default sign-in" label. */
  providerLabel?: boolean
}

export interface SessionProfiles {
  choices: SessionProfileChoice[]
  /** The chosen profile's value. */
  selected: string
  select: (value: string) => void
  loading: boolean
}

/**
 * The profile choices of `driver`, or null when only the default login is available. `defaultReady`
 * is the engine's answer for the default login (its readiness for the tool). `runs` are the
 * newest sessions first: the profile used most recently that is ready is the default pick,
 * else the first ready one.
 */
export function useSessionProfiles(
  driver: string | undefined,
  runs: readonly Pick<RunDTO, 'provider_profile_ref' | 'provider_driver'>[],
  defaultReady: boolean,
  preferred = '',
  /** False where the surface may open with no organization: the accounts are tenant-scoped. */
  enabled = true,
): SessionProfiles | null {
  const { activeTenant, isSuperadmin, principal } = useAuth()
  const boundary = useAuthBoundary()
  const list = useProfileList(enabled)
  const { t } = useTranslation('agentTools')
  // The default sign-in's windows travel with the engine's readiness answer (U7): everyone
  // who may start a session on it reads them there.
  const toolReadiness = useToolsReadiness(enabled).data?.tools.find(
    (tool) => tool.driver === driver,
  )
  const defaultUsage = toolReadiness?.usage
  const toolNotInstalled = toolReadiness?.code === 'tool_not_installed'
  // An administrator also reads the sign-ins of other people here, to see them as metadata.
  // Nobody runs a session on another person's sign-in, so those are not a choice.
  const isTheirs = (a: ProviderAccountDTO) =>
    !!a.owner_id && a.owner_id !== principal?.user_id
  const accounts = (list.data?.accounts ?? []).filter(
    (a) => a.driver === driver && !isTheirs(a),
  )
  const keyProfiles = (list.data?.keyProfiles ?? []).filter(
    (p) => p.driver === driver,
  )
  const readinessKey =
    toolReadiness?.ready && toolReadiness.reason === 'api_key'
      ? toolReadiness.provider
      : undefined
  // The accounts and profiles that run on the key the engine's readiness names.
  const onReadinessKey = new Set(
    readinessKey
      ? [
          ...accounts
            .filter((a) => a.provider_record_ref === readinessKey.provider_ref)
            .map((a) => a.account_ref),
          ...keyProfiles
            .filter((p) => p.provider_record_ref === readinessKey.provider_ref)
            .map((p) => p.profile_ref),
        ]
      : [],
  )
  // A system administrator asks a tool for the sign-in of an account nobody owns; a person
  // asks for the sign-in of their own account on its own routes (an ended one is not offered
  // as ready). For any other account an active profile is offered, and the engine refuses
  // one that cannot start, in words.
  const ownOf = (a: ProviderAccountDTO) =>
    !!a.owner_id && a.owner_id === principal?.user_id
  const statuses = useQueries({
    queries: accounts.map((a) => ({
      queryKey: [
        ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
        statusSegment(ownOf(a)),
        a.account_ref,
      ],
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        (ownOf(a) ? ownSignInApi(a.account_ref) : signInApi).status(
          a.driver as SignInTool,
          activeTenant,
          signal,
          a.account_ref,
        ),
      enabled:
        (ownOf(a) || (isSuperadmin && !a.owner_id)) &&
        !!activeTenant &&
        a.auth_source !== 'managed_injection',
      retry: false,
    })),
  })
  const scope = `${driver}:${activeTenant}:${boundary.epoch}`
  const [pick, setPick] = useState<{ scope: string; value: string } | null>(
    null,
  )
  // The default login is the profile without an account name; an engine without names
  // adopted it as a named profile, which is then the one choice, by its reference.
  const hasDefault = needsDefaultRow(accounts, list.data?.named ?? false)
  const isProviderDefault = !!(
    readinessKey &&
    onReadinessKey.size === 0 &&
    readinessKey.display_name?.trim()
  )
  const defaultLabel = isProviderDefault
    ? readinessKey!.display_name!.trim()
    : t('profiles.default')
  // A display name is not unique: two accounts called "Work", or one called like the default
  // login, would be one entry twice in a list that starts a session. The account name, which
  // is unique, tells them apart again.
  const keyProfileLabel = (p: { display_name?: string; profile_ref: string }) =>
    p.display_name?.trim() || p.profile_ref
  const labelCount = new Map<string, number>()
  for (const l of [
    ...(hasDefault ? [defaultLabel] : []),
    ...accounts.map(accountLabel),
    ...keyProfiles.map(keyProfileLabel),
  ])
    labelCount.set(l, (labelCount.get(l) ?? 0) + 1)
  const labelOf = (a: ProviderAccountDTO) =>
    (labelCount.get(accountLabel(a)) ?? 0) > 1
      ? `${accountLabel(a)} · ${a.name}`
      : accountLabel(a)
  const choices: SessionProfileChoice[] = [
    ...(hasDefault
      ? [
          {
            value: '',
            label: defaultLabel,
            ready: defaultReady,
            usage: defaultUsage,
            ...(limitReached(defaultUsage) ? { atLimit: true } : {}),
            ...(defaultReady ? {} : { missing: 'signIn' as const }),
            ...(isProviderDefault ? { providerLabel: true } : {}),
          },
        ]
      : []),
    ...accounts.map((a, i): SessionProfileChoice => {
      const status = statuses[i]
      const ready = toolNotInstalled
        ? false
        : a.auth_source === 'managed_injection'
          ? !!a.provider_record_ref && providerUsable(a)
          : ownOf(a) || (isSuperadmin && !a.owner_id)
            ? status?.data?.installed === true &&
              (status.data.signed_in || status.data.checking === true)
            : true
      return {
        value: a.account_ref,
        label: labelOf(a),
        accent: a.accent,
        ready,
        usage: a.usage,
        ...(limitReached(a.usage) ? { atLimit: true } : {}),
        ...(ready
          ? {}
          : {
              missing: a.auth_source === 'managed_injection' ? 'key' : 'signIn',
            }),
      } as SessionProfileChoice
    }),
    ...keyProfiles.map((p): SessionProfileChoice => {
      const ready = !toolNotInstalled
      return {
        value: p.profile_ref,
        label: keyProfileLabel(p),
        ready,
        ...(ready ? {} : { missing: 'key' as const }),
      }
    }),
  ]
  if (!driver || (choices.length === 1 && choices[0].value === '')) return null
  // Accounts at their limit go last, in their own order (the sort is stable).
  choices.sort((x, y) => Number(!!x.atLimit) - Number(!!y.atLimit))
  const readyValues = new Set(
    choices.filter((c) => c.ready && !c.atLimit).map((c) => c.value),
  )
  const knownRefs = new Set([
    ...accounts.map((a) => a.account_ref),
    ...keyProfiles.map((p) => p.profile_ref),
  ])
  // A session on a profile that was removed or switched off, or on another person's sign-in,
  // says nothing about which profile to start on now.
  const notUsable = new Set([
    ...(list.data?.inactive ?? []),
    ...(list.data?.accounts ?? []).filter(isTheirs).map((a) => a.account_ref),
  ])
  const recent = runs
    .filter(
      (r) =>
        r.provider_driver === driver &&
        !(r.provider_profile_ref && notUsable.has(r.provider_profile_ref)),
    )
    .map((r) =>
      r.provider_profile_ref && knownRefs.has(r.provider_profile_ref)
        ? r.provider_profile_ref
        : hasDefault
          ? ''
          : undefined,
    )
    .find((value) => value !== undefined && readyValues.has(value))
  // When readiness is backed by an API key that already has a concrete profile choice, prefer
  // that concrete profile so Tool and account shows the provider's name and launches on it. A
  // person may have several (an open shared key and one of their own): it is the one readiness
  // names, which is the one the engine runs a start that names no profile on.
  const preferredReady = choices.find(
    (c) => onReadinessKey.has(c.value) && readyValues.has(c.value),
  )?.value
  const fallback =
    preferredReady ??
    choices.find((c) => readyValues.has(c.value))?.value ??
    choices[0].value
  const selected =
    pick?.scope === scope && choices.some((c) => c.value === pick.value)
      ? pick.value
      : preferred
        ? readyValues.has(preferred)
          ? preferred
          : fallback
        : (recent ?? fallback)
  return {
    choices,
    selected,
    select: (value) => setPick({ scope, value }),
    loading:
      list.isLoading ||
      (isSuperadmin &&
        statuses.some(
          (s, i) =>
            accounts[i].auth_source !== 'managed_injection' &&
            s.isPending &&
            s.isFetching,
        )),
  }
}
