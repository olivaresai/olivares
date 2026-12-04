// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Endpoint helpers + query keys for the estate kill switch (governance module
// routes). Thin wrappers over the core HTTP client against /v1/m/governance
// (ARCHITECTURE.md — no logic here). The active tenant header is attached automatically;
// tenant-scoped keys cache-isolate per tenant (query.ts contract).
//
// Status-shape note: POST /killswitch/{id}/reenable answers 202 with the
// pending_approval envelope while the dual-control approval collects decisions and
// 200 with the flipped stop once two distinct humans approved — both are 2xx; the
// client inspects the status via postWithMeta and returns the matching generated shape.
import { http } from '@/lib/api'
import type { TenantRequestOptions } from '@/lib/api/client'
import type {
  EngageKillSwitchRequest,
  EvidencePack,
  KillSwitchDTO,
  KillSwitchListResponse,
  KillSwitchStateDTO,
  ReenableKillSwitchRequest,
  ReenablePendingDTO,
  ReenableResponse,
  ReviewKillSwitchRequest,
} from './types'

const BASE = '/v1/m/governance'

export const killswitchApi = {
  // --- stop rows + live posture ----------------------------------------------
  list: (params?: { cursor?: string; limit?: number; status?: string }) =>
    http.get<KillSwitchListResponse>(`${BASE}/killswitch`, {
      query: { ...params },
    }),
  state: () => http.get<KillSwitchStateDTO>(`${BASE}/killswitch/state`),
  get: (id: string) =>
    http.get<KillSwitchDTO>(`${BASE}/killswitch/${encodeURIComponent(id)}`),

  // --- the lifecycle: engage → dual-control re-enable → forced post-review ----
  engage: (input: EngageKillSwitchRequest, request: TenantRequestOptions) =>
    http.post<KillSwitchDTO>(`${BASE}/killswitch`, input, request),
  reenable: async (
    id: string,
    input: ReenableKillSwitchRequest,
    request: TenantRequestOptions,
  ): Promise<ReenableResponse> => {
    const { status, data } = await http.postWithMeta<KillSwitchDTO>(
      `${BASE}/killswitch/${encodeURIComponent(id)}/reenable`,
      input,
      request,
    )
    if (status === 202) return data as unknown as ReenablePendingDTO
    return data
  },
  review: (
    id: string,
    input: ReviewKillSwitchRequest,
    request: TenantRequestOptions,
  ) =>
    http.post<KillSwitchDTO>(
      `${BASE}/killswitch/${encodeURIComponent(id)}/review`,
      input,
      request,
    ),
  evidence: (id: string) =>
    http.get<EvidencePack>(
      `${BASE}/killswitch/${encodeURIComponent(id)}/evidence`,
    ),
}

/** Tenant-scoped query keys (query.ts contract: tenant id FIRST). */
export const killswitchKeys = {
  all: (t: string | null) => ['killswitch', t] as const,
  state: (t: string | null) => ['killswitch', t, 'state'] as const,
  stops: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['killswitch', t, 'stops'] as const)
      : (['killswitch', t, 'stops', params] as const),
  stop: (t: string | null, id: string) =>
    ['killswitch', t, 'stop', id] as const,
}
