// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A person's own API keys for the vendors the server knows: /v1/m/sessions/providers/mine*,
// under `sessions:own-vendor-key:write`. The engine answers only the caller's own keys, each
// the provider record without its key, as /v1/m/sessions/providers does.
import {
  http,
  type RequestOptions,
  type TenantRequestOptions,
} from '@/lib/api/client'
import type { paths } from '@/lib/api/openapi.gen'
import { readAllPages } from '@/features/console/read-all'
import { providerKeys } from './api'
import type { ProviderPageDTO, ProviderRecordDTO } from './types'

const MINE = '/v1/m/sessions/providers/mine'
const ref = (r: string) => encodeURIComponent(r)

/** `custom_endpoints_allowed`: whether this person may also name an endpoint of their own, or
 * a local model server. `policy`: whether the organization lets them hold keys of their own,
 * and the rule if not. */
type VendorCatalog =
  paths['/v1/m/sessions/providers/mine/vendors']['get']['responses'][200]['content']['application/json']

export const myVendorKeysApi = {
  vendors: (signal?: AbortSignal) =>
    http.get<VendorCatalog>(`${MINE}/vendors`, { signal }),
  /** Every key of the person's own, read through its pages: the revoked ones too. */
  list: (signal?: AbortSignal) =>
    readAllPages('provider key', (cursor) =>
      http.get<ProviderPageDTO>(MINE, {
        query: { limit: 100, cursor },
        signal,
      }),
    ),
  /** The key travels once, here, and no answer carries it. */
  create: (
    body: {
      kind?: string
      preset?: string
      display_name?: string
      base_url?: string
      api_key?: string
      default_model?: string
    },
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.post<ProviderRecordDTO>(MINE, body, opts),
  /** Replaces the key, or turns it on or off. */
  patch: (
    r: string,
    body: { api_key: string } | { state: 'active' | 'disabled' },
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.patch<ProviderRecordDTO>(`${MINE}/${ref(r)}`, body, opts),
  /** One model-list call with the key, never a completion. */
  test: (
    r: string,
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.post<ProviderRecordDTO>(`${MINE}/${ref(r)}/test`, undefined, opts),
  /** Final for that key: the engine destroys the copy it sealed. */
  remove: (
    r: string,
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.delete<ProviderRecordDTO>(`${MINE}/${ref(r)}`, undefined, opts),
}

/** Under the provider plane's own boundary scope: a change of authority drops them with it. */
export const myVendorKeysKeys = {
  vendors: (tenant: string | null, epoch: number) =>
    [...providerKeys.boundaryScope(tenant, epoch), 'mine', 'vendors'] as const,
  list: (tenant: string | null, epoch: number) =>
    [...providerKeys.boundaryScope(tenant, epoch), 'mine', 'list'] as const,
}
