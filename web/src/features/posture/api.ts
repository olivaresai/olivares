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

/** An object, as each section of a JSON answer must be before it is read. */
function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

/** The answer as the console reads it. A malformed one (a stub, a proxy's page, another
 * build's shape) reads each section it lacks as not known: no reader throws on it or shows a
 * state it was not told. */
export function readPosture(posture: unknown) {
  const p = (isRecord(posture) ? posture : {}) as Partial<SecurityPosture>
  const { confinement, sign_in: signIn, audit, enforcement } = p
  return {
    confinement:
      isRecord(confinement) &&
      Array.isArray(confinement.available) &&
      isRecord(confinement.folder)
        ? confinement
        : null,
    signIn:
      isRecord(signIn) && typeof signIn.admin_step_up_asks === 'string'
        ? signIn
        : null,
    audit: isRecord(audit) && typeof audit.ok === 'boolean' ? audit : null,
    enforcement:
      isRecord(enforcement) && Array.isArray(enforcement.points)
        ? enforcement
        : null,
  }
}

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
