// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { http } from '@/lib/api/client'
import type { paths } from '@/lib/api/openapi.gen'

/**
 * P7 puts the masked references to provider keys in every edition. The licensed
 * registration client stays with the models controls. Both consoles share this read.
 */
const BASE = '/v1/m/models'

type KeyPage =
  paths['/v1/m/models/keys']['get']['responses'][200]['content']['application/json']
/** A governed reference to a provider API key or workspace: minimal data, the masked hint
 * only, never the secret. */
export type KeyRef = KeyPage['items'][number]

type KeyParams = Record<string, string | number | boolean | undefined>

export const keyReferenceKeys = {
  keys: (tenant: string | null, params?: KeyParams) =>
    params === undefined
      ? (['models', tenant, 'keys'] as const)
      : (['models', tenant, 'keys', params] as const),
}

export const keyReferencesApi = {
  list: (query?: { limit?: number }) =>
    http.get<KeyPage>(`${BASE}/keys`, { query }),
}
