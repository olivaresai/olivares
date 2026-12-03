// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The engine's own update, shared by Settings > Updates and the licensed-edition switch: ask
// the engine what it found (`olivares upgrade --check`), apply it (`olivares upgrade`, then the
// engine restarts itself on the new binary), wait for the engine to come back and read the
// result. One mechanism: the licensed switch is the same apply, on a different release.
import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { waitForEngineRestart } from '@/features/console/engine-restart'
import { http, queryKeys } from '@/lib/api'
import { ApiError } from '@/lib/api/errors'
import type { components } from '@/lib/api/openapi.gen'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'

/** The one next step from a Community build to the licensed build, for this installation (core/api/updates.go). */
export type EditionSwitchStep = NonNullable<
  components['schemas']['EngineUpdate']['edition_switch']
>

/** GET /v1/console/updates and POST /v1/console/updates/apply (core/api/updates.go). */
export type EngineUpdate = components['schemas']['EngineUpdate']

export const updatesApi = {
  /** A plain read asks the release channel nothing; `check` asks it now. */
  get: (params?: { check: true }) =>
    http.get<EngineUpdate>(
      '/v1/console/updates',
      params?.check ? { query: { check: 'true' } } : undefined,
    ),
  apply: () => http.post<EngineUpdate>('/v1/console/updates/apply', {}),
}

export const updatesKey = ['settings', 'updates'] as const

/** What the engine answers as: its version and its edition. A switch changes only the edition. */
type ServerInfo = components['schemas']['ServerInfo']

async function engineIdentity(): Promise<ServerInfo | null> {
  try {
    return await http.get<ServerInfo>('/v1/server-info', {
      anonymous: true,
    })
  } catch {
    return null
  }
}

/** The engine is back when it answers as something other than what it was: a new version, or the licensed edition. */
function changedFrom(
  from: { version?: string; edition?: string },
  now: ServerInfo | null,
): boolean {
  if (!now || now.version === undefined) return false
  return now.version !== from.version || now.edition !== from.edition
}

/**
 * An apply whose answer never arrived (a dropped connection, or a proxy that gave up
 * on a long request): the engine keeps installing and restarts, so the page waits for
 * it instead of calling the update refused. The engine's own refusals carry `update_*`.
 */
function answerLost(err: unknown): boolean {
  if (!(err instanceof ApiError)) return true
  return err.status >= 502 && !err.code.startsWith('update_')
}

export type UpdatePhase = 'idle' | 'waiting' | 'stuck'

/** Mounted for a system administrator only; the engine checks system:admin and the step-up itself. */
export function useEngineUpdate() {
  const { t } = useTranslation('settings')
  const queryClient = useQueryClient()
  const query = useQuery({
    queryKey: updatesKey,
    queryFn: () => updatesApi.get(),
    retry: false,
    refetchOnWindowFocus: false,
  })
  // The one act that asks the release channel: opening the page never does.
  const [phase, setPhase] = useState<UpdatePhase>('idle')
  const [refusal, setRefusal] = useState<string | null>(null)
  const check = useMutation({
    mutationFn: () => updatesApi.get({ check: true }),
    onSuccess: (status) => queryClient.setQueryData(updatesKey, status),
    // A check that fails is told where an apply's refusal is; the status shown stays the
    // last one read. The engine's answer says why; a request that never arrived says
    // only that the status could not be read.
    onError: (err) =>
      setRefusal(
        err instanceof ApiError ? err.message : t('updates.loadFailed'),
      ),
  })

  const waitForNewEngine = (from: { version?: string; edition?: string }) => {
    setPhase('waiting')
    void waitForEngineRestart({
      probe: async () => changedFrom(from, await engineIdentity()),
    }).then((ready) => {
      setPhase(ready ? 'idle' : 'stuck')
      void queryClient.invalidateQueries({ queryKey: updatesKey })
      void queryClient.invalidateQueries({ queryKey: queryKeys.serverInfo })
    })
  }

  const apply = usePrivilegedMutation<void, EngineUpdate>({
    mutationFn: () => updatesApi.apply(),
    successMessage: (status) =>
      status.restarting
        ? t(
            query.data?.edition_switch?.console_action
              ? 'updates.switched'
              : 'updates.applied',
          )
        : t('updates.alreadyCurrent'),
    stepUpAction: 'updates',
    onError: (err) => {
      if (answerLost(err)) {
        waitForNewEngine({
          version: query.data?.version ?? '',
          edition: query.data?.edition,
        })
        return true
      }
      setRefusal(err instanceof Error ? err.message : t('updates.failed'))
      void queryClient.invalidateQueries({ queryKey: updatesKey })
      return true
    },
    onDone: (status) => {
      if (!status.restarting) {
        void queryClient.invalidateQueries({ queryKey: updatesKey })
        return
      }
      // No read until the engine is back: the page keeps showing what it knew, with the
      // install disabled, and the answer to the apply (running version old, newest new)
      // would read as "up to date" if it were shown as a status.
      waitForNewEngine({ version: status.version, edition: status.edition })
    },
  })

  return {
    query,
    check,
    apply,
    phase,
    refusal,
    clearRefusal: () => setRefusal(null),
    busy: apply.isPending || check.isPending || phase === 'waiting',
  }
}
