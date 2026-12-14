// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT THE MODEL AND EFFORT CONTROLS KNOW: the live catalog of one profile, read under the
// authority boundary, and what follows from the current choice (the model a session starts
// on, the effort levels it takes). The controls themselves are model-effort-picker.tsx.
import { useCallback } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { useAuth } from '@/lib/auth/context'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import {
  effortChoices,
  findModel,
  firstProfileCatalog,
  startModel,
} from './model-catalog'
import { modelName } from './model-name'
import { launchedByAnother } from './run-state-word'
import { toolName } from '@/lib/api/sessions/engine-tools'
import type {
  ProfileModelCatalogDTO,
  ProfileModelDTO,
  RunDTO,
} from '@/lib/api/sessions/types'
import { busyRetry, busyRetryDelay, isBusyWaiting } from '@/lib/api/query'
import './i18n'

/** The engine caches a catalog for two minutes; asking again sooner only repeats it. */
const CATALOG_STALE_MS = 120_000

export type CatalogStatus =
  | 'none' // no profile to ask about, or no right to read it
  | 'loading'
  | 'fresh'
  | 'unsupported'
  | 'failed'

export interface ModelChoices {
  status: CatalogStatus
  /** The list is being asked again after the engine said a session's start keeps the tool's
   * home busy: status stays 'loading', and the picker says it waits. */
  waiting: boolean
  /** The catalog, only while it is a real answer with models. */
  catalog: ProfileModelCatalogDTO | undefined
  /** The model a session starts on with the current choice; undefined while none is known. */
  start: ProfileModelDTO | undefined
  /** The effort levels of that model, or null while no model is known. */
  efforts: string[] | null
  /** The effort a session runs at with no effort chosen: the profile's default, else the
   * one the tool says the start model runs at; undefined when neither says. */
  defaultEffort: string | undefined
  /** True when defaultEffort is the profile's default. */
  effortFromProfile: boolean
  /** The profile's default model, "" when it declares none or it is left out. */
  profileModel: string
}

/**
 * The profile's catalog and what follows from the current choice. `fallbackModel` is the
 * model a launch uses when none is picked and the catalog does not say (a key's saved
 * default); the catalog's own default wins over it. The profile's own defaults for its new
 * sessions (`profile_default_model`, `profile_default_effort`, read with the catalog) win
 * over both, as they do at launch; `profileDefaults: false` leaves them out, for a
 * session already running and for the picker that sets them.
 */
export function useModelChoices({
  profileRef,
  driver,
  model,
  enabled,
  fallbackModel = '',
  beforeFirstProfile = false,
  profileDefaults = true,
}: {
  profileRef: string
  driver: string
  model: string
  enabled: boolean
  fallbackModel?: string
  /** Release catalog for a launch that has no profile or tested key models yet. */
  beforeFirstProfile?: boolean
  /** False for a session already running and for the picker that sets the defaults. */
  profileDefaults?: boolean
}): ModelChoices {
  const { activeTenant, can } = useAuth()
  const boundary = useAuthBoundary()
  const allowed =
    enabled && !!profileRef && !!activeTenant && can('sessions:profile:read')
  const query = useQuery({
    queryKey: agentOpsKeys.profileModels(
      activeTenant,
      boundary.epoch,
      profileRef,
    ),
    queryFn: ({ signal }) =>
      agentOpsApi.profileModels(profileRef, { tenant: activeTenant, signal }),
    enabled: allowed,
    staleTime: CATALOG_STALE_MS,
    // A tool that did not answer is not asked again at once; a home that a session's start
    // keeps busy is, after the engine's Retry-After (busyRetry).
    retry: busyRetry,
    retryDelay: busyRetryDelay,
  })
  const answer = allowed && !query.isError ? query.data : undefined
  const shipped = enabled && !profileRef && beforeFirstProfile
  const status: CatalogStatus = shipped
    ? 'fresh'
    : !allowed
      ? 'none'
      : query.isError
        ? 'failed'
        : !answer
          ? 'loading'
          : answer.state === 'fresh' && answer.models.length > 0
            ? 'fresh'
            : answer.state === 'failed'
              ? 'failed'
              : 'unsupported'
  const catalog = shipped
    ? firstProfileCatalog(driver)
    : status === 'fresh'
      ? answer
      : undefined
  const own = profileDefaults && !shipped ? answer : undefined
  const start = startModel(
    catalog,
    model || own?.profile_default_model || fallbackModel,
  )
  const efforts =
    shipped && findModel(catalog, start?.id ?? '')
      ? (start?.effort_levels ?? null)
      : effortChoices(driver, start)
  const effortFromProfile = !!own?.profile_default_effort
  const defaultEffort = own?.profile_default_effort || start?.default_effort
  return {
    status,
    waiting: status === 'loading' && isBusyWaiting(query),
    catalog,
    start,
    efforts,
    defaultEffort,
    effortFromProfile,
    profileModel: own?.profile_default_model ?? '',
  }
}

export function modelLabel(m: ProfileModelDTO): string {
  return modelName(m.id, [m])
}

/** Claude Code lists its own default as a model (`default`, "Default (recommended)"): the
 * same choice as leaving the model empty, so the console names it once, in its own words. */
export function isToolDefault(m: { id: string }): boolean {
  return m.id === 'default'
}

/** What a model trigger shows: the chosen model, else the model the tool starts on, else
 * the tool's default said as such. */
export function useModelTriggerText(
  driver: string,
  choices: ModelChoices,
  model: string,
): string {
  const { t } = useTranslation('agentops')
  if (model && !isToolDefault({ id: model })) {
    const listed = findModel(choices.catalog, model)
    return listed ? modelLabel(listed) : modelName(model)
  }
  if (!choices.start)
    return t('picker.defaultUnnamed', { tool: toolName(driver) })
  return isToolDefault(choices.start)
    ? t('picker.toolDefault')
    : t('picker.defaultNamed', { model: modelLabel(choices.start) })
}

/** The effort a different model keeps: the same level when the new model takes it. */
export function effortAfterModel(
  driver: string,
  catalog: ProfileModelCatalogDTO | undefined,
  model: string,
  fallbackModel: string,
  effort: string,
): string {
  const next = effortChoices(
    driver,
    startModel(catalog, model || fallbackModel),
  )
  return effort && next?.includes(effort) ? effort : ''
}

/** Names from this profile only; the same authority-scoped query as the picker. */
export function useModelName(
  profileRef: string | undefined,
): (id: string) => string {
  const choices = useModelChoices({
    profileRef: profileRef ?? '',
    driver: '',
    model: '',
    enabled: true,
  })
  const models = choices.catalog?.models
  return useCallback((id: string) => modelName(id, models), [models])
}

/**
 * useModelName for a run, by its profile (else `profileRef`, a session's own when it has no
 * run). Another person's session runs on their own login, whose catalog is theirs (the engine
 * answers 404, readsContent): its model is said by its id, and nothing is asked.
 */
export function useRunModelName(
  run: Pick<RunDTO, 'provider_profile_ref' | 'acts_for'> | undefined,
  profileRef?: string,
): (id: string) => string {
  const { principal } = useAuth()
  return useModelName(
    launchedByAnother(run, principal?.user_id)
      ? undefined
      : (run?.provider_profile_ref ?? profileRef),
  )
}
