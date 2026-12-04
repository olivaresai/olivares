// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { http } from '@/lib/api'
import type { TenantRequestOptions } from '@/lib/api/client'
import type { operations } from '@/lib/api/openapi.gen'

/** GET /v1/security/posture: the three places this installation enforces, as this build
 * enforces them (confinement is null when the engine was not told what its session runner
 * can confine in, enforcement when it was not told which enforcement points it runs). */
export type SecurityPosture =
  operations['getSecurityPosture']['responses'][200]['content']['application/json']

/** One enforcement point: the three agent hooks, the inference proxy, the MCP gate and the A2A gate. */
export type EnforcementPoint = NonNullable<
  SecurityPosture['enforcement']
>['points'][number]

export const postureKeys = {
  posture: (tenant: string | null) => ['security-posture', tenant] as const,
}

export const postureApi = {
  /** A read: it writes nothing and is not recorded in the ledger it inspects. */
  get: (scope: TenantRequestOptions & { signal?: AbortSignal }) =>
    http.get<SecurityPosture>('/v1/security/posture', {
      tenant: scope.tenant,
      signal: scope.signal,
    }),
}
