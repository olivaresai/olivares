// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A restriction the organization stored keeps holding in every license state; below its edition
// an administrator lifts it (modules/sessions restriction_lift.go).
import { http } from '@/lib/api'
import type { RequestOptions, TenantRequestOptions } from '@/lib/api/client'
import type { paths } from '@/lib/api/openapi.gen'

type RestrictionsListResponse =
  paths['/v1/m/sessions/restrictions']['get']['responses'][200]['content']['application/json']

export type RestrictionView = RestrictionsListResponse['restrictions'][number]
export type RestrictionItem = RestrictionView['opens'][number]
export type RestrictionPerson = RestrictionItem['people'][number]
export type StoredItem = NonNullable<RestrictionView['stored']>[number]

/** The controls stored under Olivares AI Business that a build without their enforcer refuses
 * (modules/sessions stored_controls.go). */
export const STORED_CONTROLS = [
  'login-posture',
  'managed-scim',
  'tool-pins',
  'department-policies',
  'recording',
  'decoys',
] as const

export function isStoredControl(
  name: string,
): name is (typeof STORED_CONTROLS)[number] {
  return (STORED_CONTROLS as readonly string[]).includes(name)
}

export const restrictionsApi = {
  get: (
    kind: 'folders' | 'providers',
    opts?: Pick<RequestOptions, 'signal'>,
  ) =>
    kind === 'folders'
      ? http.get<RestrictionView>('/v1/m/sessions/restrictions/folders', opts)
      : http.get<RestrictionView>(
          '/v1/m/sessions/restrictions/providers',
          opts,
        ),
  /** Every stored restriction this administrator lifts, with what is in force. */
  list: (opts?: Pick<RequestOptions, 'signal'>) =>
    http.get<RestrictionsListResponse>('/v1/m/sessions/restrictions', opts),
  liftControl: (
    control: (typeof STORED_CONTROLS)[number],
    request: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => {
    switch (control) {
      case 'login-posture':
        return http.post<RestrictionView>(
          '/v1/m/sessions/restrictions/login-posture/lift',
          { confirm: true },
          request,
        )
      case 'managed-scim':
        return http.post<RestrictionView>(
          '/v1/m/sessions/restrictions/managed-scim/lift',
          { confirm: true },
          request,
        )
      case 'tool-pins':
        return http.post<RestrictionView>(
          '/v1/m/sessions/restrictions/tool-pins/lift',
          { confirm: true },
          request,
        )
      case 'department-policies':
        return http.post<RestrictionView>(
          '/v1/m/sessions/restrictions/department-policies/lift',
          { confirm: true },
          request,
        )
      case 'recording':
        return http.post<RestrictionView>(
          '/v1/m/sessions/restrictions/recording/lift',
          { confirm: true },
          request,
        )
      case 'decoys':
        return http.post<RestrictionView>(
          '/v1/m/sessions/restrictions/decoys/lift',
          { confirm: true },
          request,
        )
    }
  },
  lift: (
    kind: 'folders' | 'providers',
    request: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    kind === 'folders'
      ? http.post<RestrictionView>(
          '/v1/m/sessions/restrictions/folders/lift',
          { confirm: true },
          request,
        )
      : http.post<RestrictionView>(
          '/v1/m/sessions/restrictions/providers/lift',
          { confirm: true },
          request,
        ),
}
