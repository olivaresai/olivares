// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE MODELS AN ADMINISTRATOR WITHHOLDS FROM EVERYONE of the organization (the Models table's
// «offered to everyone» setting): a model-access forbid whose subject is `everyone`, governed,
// audited and enforced at session launch by the engine. This is only the console's view of it:
// a picker leaves such a model out, and a person's own switch for it is locked off, because a
// person can narrow what the organization offers and never widen it. A person who cannot read
// model access reads nothing and sees every model; the engine still refuses the launch.
import { useQuery } from '@tanstack/react-query'
import { useModuleEnabled, useModuleOn } from '@/stores/modules'
import { useAuth } from '@/lib/auth/context'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import type { ModelAccessGrantDTO } from '@/lib/api/sessions/types'

/** A model id as the engine matches a grant's target: any case, its `[1m]` variant is the
 * same model. */
const refOf = (id: string) => id.toLowerCase().replace(/\[1m\]$/, '')

export interface Withheld {
  /** The withheld model refs, lower case. */
  refs: ReadonlySet<string>
  /** The grant that withholds `model`, to remove it and offer the model again. */
  grantOf: (model: string) => string | undefined
}

/** The withheld models of a list of grants: only a forbid for everyone on a model counts. */
export function withheldFrom(grants: readonly ModelAccessGrantDTO[]): Withheld {
  const byRef = new Map<string, string>()
  for (const g of grants)
    if (
      g.subject_kind === 'everyone' &&
      g.target_kind === 'model' &&
      g.effect === 'forbid'
    )
      byRef.set(refOf(g.target_ref), g.id)
  return {
    refs: new Set(byRef.keys()),
    grantOf: (model) => byRef.get(refOf(model)),
  }
}

/** Whether `id` is one of the withheld refs. */
export function isWithheld(refs: ReadonlySet<string>, id: string): boolean {
  return id !== '' && refs.has(refOf(id))
}

const NONE: Withheld = { refs: new Set(), grantOf: () => undefined }

/** The key of the withheld read, for the write that changes it to refresh. */
export const withheldKey = (tenant: string | null, epoch: number) =>
  [...agentOpsKeys.boundaryScope(tenant, epoch), 'models-withheld'] as const

/** The models withheld from everyone in the active organization; none for a person who may not
 * read model access, while the read is out, and when it failed. */
export function useWithheldModels(): Withheld & { failed: boolean } {
  const { activeTenant, can } = useAuth()
  const boundary = useAuthBoundary()
  // The list is the models module's: with that module off there is nothing to read (EU18).
  const modelsOn = useModuleOn('models')
  // Model access is the models module's (EDITIONS P7, Engineer): its permission is asked only
  // where that module runs.
  const on = useModuleEnabled()
  const may = (permission: string) => can(permission) && on(permission)
  const query = useQuery({
    queryKey: withheldKey(activeTenant, boundary.epoch),
    queryFn: ({ signal }) =>
      agentOpsApi.withheldModels({ tenant: activeTenant, signal }),
    enabled: modelsOn && !!activeTenant && may('models:model-access:read'),
    retry: false,
    staleTime: 60_000,
  })
  const withheld = query.data ? withheldFrom(query.data) : NONE
  return { ...withheld, failed: query.isError }
}
