// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Endpoint helpers + query keys for the governance module (VI). Thin wrappers over
// the core HTTP client against /v1/m/governance (ARCHITECTURE.md — no logic here). The
// active tenant header is attached automatically; tenant-scoped keys cache-isolate
// per tenant (query.ts contract).
//
// Pagination note (spec gap #5): /identities, /groups, /policies, /approvals return
// real cursor+has_more; but /bindings, /groups/{ref}/members and
// /approvals/{id}/decisions drain internally (has_more:false, no cursor) — callers
// must NOT render "load more" for those three.
import { http } from '@/lib/api'
import type { TenantRequestOptions } from '@/lib/api/client'
import type { ListResponse } from '@/lib/api/types'
import type {
  EmergingStandardsResponse,
  AgentRiskProfileDTO,
  ApprovalDTO,
  BindingDTO,
  ClassifyAgentRiskInput,
  CreateApprovalRequest,
  DecisionDTO,
  DecisionInput,
  GroupDTO,
  IdentityDTO,
  MemberDTO,
  PolicyDTO,
  PolicyInput,
  SetAgentRiskTierInput,
  SweepReport,
} from './types'

const BASE = '/v1/m/governance'

/** Rows per page of the identity and group lists: the server's default page, named so the
 *  ceiling is explicit. The console walks `cursor` for the rest. */
const LIST_PAGE = 100

/** The start of every record: a decided read takes the time to list from. */
export const EVER = '1970-01-01T00:00:00Z'

export interface ListParams {
  cursor?: string
  limit?: number
}

export const governanceApi = {
  // --- identities & groups ---------------------------------------------------
  listIdentities: (params?: ListParams & { source?: string; kind?: string }) =>
    http.get<ListResponse<IdentityDTO>>(`${BASE}/identities`, {
      query: { limit: LIST_PAGE, ...params },
    }),
  listGroups: (params?: ListParams & { source?: string; kind?: string }) =>
    http.get<ListResponse<GroupDTO>>(`${BASE}/groups`, {
      query: { limit: LIST_PAGE, ...params },
    }),
  listGroupMembers: (ref: string, params?: { transitive?: boolean }) =>
    http.get<
      ListResponse<MemberDTO> & { truncated?: boolean; not_found?: boolean }
    >(`${BASE}/groups/${encodeURIComponent(ref)}/members`, {
      query: { ...params },
    }),
  // Every write below takes the tenant captured when it was pressed, so a write paused
  // offline and resumed after a tenant switch lands in the tenant that asked.
  /** The «design-toward» registry of emerging standards. Pure read. */
  emergingStandards: () =>
    http.get<EmergingStandardsResponse>(`${BASE}/emerging-identity-standards`),

  // --- agent ↔ identity bindings (NHI) ---------------------------------------
  listBindings: () => http.get<ListResponse<BindingDTO>>(`${BASE}/bindings`),
  unbindAgentIdentity: (agentID: string, request: TenantRequestOptions) =>
    http.delete<void>(
      `${BASE}/agents/${encodeURIComponent(agentID)}/identity`,
      undefined,
      request,
    ),

  // --- policies (ABAC + approval) --------------------------------------------
  listPolicies: (params?: ListParams & { kind?: string; enabled?: boolean }) =>
    http.get<ListResponse<PolicyDTO>>(`${BASE}/policies`, {
      query: { ...params },
    }),
  getPolicy: (id: string) =>
    http.get<PolicyDTO>(`${BASE}/policies/${encodeURIComponent(id)}`),
  createPolicy: (input: PolicyInput, request: TenantRequestOptions) =>
    http.post<PolicyDTO>(`${BASE}/policies`, input, request),
  updatePolicy: (
    id: string,
    input: PolicyInput,
    request: TenantRequestOptions,
  ) =>
    http.put<PolicyDTO>(
      `${BASE}/policies/${encodeURIComponent(id)}`,
      input,
      request,
    ),
  deletePolicy: (id: string, request: TenantRequestOptions) =>
    http.delete<void>(
      `${BASE}/policies/${encodeURIComponent(id)}`,
      undefined,
      request,
    ),

  // --- approval queue (HITL) -------------------------------------------------
  listApprovals: (params?: ListParams & { status?: string; action?: string }) =>
    http.get<ListResponse<ApprovalDTO>>(`${BASE}/approvals`, {
      query: { ...params },
    }),
  createApproval: (
    input: CreateApprovalRequest,
    request: TenantRequestOptions,
  ) => http.post<ApprovalDTO>(`${BASE}/approvals`, input, request),
  /** The requests decided at or after `since` (RFC 3339), newest first, each with who
   * decided it (`decided_by`). */
  listDecidedApprovals: (since: string, params?: ListParams) =>
    http.get<ListResponse<ApprovalDTO>>(`${BASE}/approvals`, {
      query: {
        ...params,
        limit: params?.limit ?? LIST_PAGE,
        decided_since: since,
      },
    }),
  getApproval: (id: string) =>
    http.get<ApprovalDTO>(`${BASE}/approvals/${encodeURIComponent(id)}`),
  listDecisions: (id: string) =>
    http.get<ListResponse<DecisionDTO>>(
      `${BASE}/approvals/${encodeURIComponent(id)}/decisions`,
    ),
  // A person's decision counts once: while the request waits for decisions the engine answers
  // the same decision sent again as it did, so it is sent again after a transport failure
  // rather than lost; on a request it resolved, the answer is 409.
  decide: (id: string, input: DecisionInput, request: TenantRequestOptions) =>
    http.post<ApprovalDTO>(
      `${BASE}/approvals/${encodeURIComponent(id)}/decisions`,
      input,
      { ...request, idempotent: true },
    ),
  cancelApproval: (id: string, request: TenantRequestOptions) =>
    http.post<ApprovalDTO>(
      `${BASE}/approvals/${encodeURIComponent(id)}/cancel`,
      undefined,
      request,
    ),
  sweepApprovals: (request: TenantRequestOptions) =>
    http.post<SweepReport>(`${BASE}/approvals/sweep`, undefined, request),

  // --- per-agent risk profiles ---------------------------------------
  // Heuristic classification from observed signals, operator override, human
  // review. effective_tier (operator||suggested) is what enforcement reads.
  listAgentRiskProfiles: (
    params?: ListParams & { effective_tier?: string; state?: string },
  ) =>
    http.get<ListResponse<AgentRiskProfileDTO>>(`${BASE}/agent-risk-profiles`, {
      query: { ...params },
    }),
  getAgentRiskProfile: (id: string) =>
    http.get<AgentRiskProfileDTO>(
      `${BASE}/agent-risk-profiles/${encodeURIComponent(id)}`,
    ),
  classifyAgentRisk: (
    input: ClassifyAgentRiskInput,
    request: TenantRequestOptions,
  ) =>
    http.post<AgentRiskProfileDTO>(
      `${BASE}/agent-risk-profiles/classify`,
      input,
      request,
    ),
  setAgentRiskTier: (
    id: string,
    input: SetAgentRiskTierInput,
    request: TenantRequestOptions,
  ) =>
    http.put<AgentRiskProfileDTO>(
      `${BASE}/agent-risk-profiles/${encodeURIComponent(id)}/tier`,
      input,
      request,
    ),
  // Review takes NO request body — it marks state=reviewed and accepts the
  // current effective tier (agentrisk.go handleReviewAgentRisk).
  reviewAgentRisk: (id: string, request: TenantRequestOptions) =>
    http.post<AgentRiskProfileDTO>(
      `${BASE}/agent-risk-profiles/${encodeURIComponent(id)}/review`,
      undefined,
      request,
    ),
}

export const governanceKeys = {
  /** The registry belongs to the BINARY, not the tenant: the key carries no tenant on purpose. */
  emergingStandards: () => ['governance', 'emerging-standards'] as const,
  all: (t: string | null) => ['governance', t] as const,
  vaults: (t: string | null) => ['governance', t, 'vaults'] as const,
  sessionSecrets: (t: string | null) =>
    ['governance', t, 'session-secrets'] as const,
  vaultShares: (t: string | null, vaultId: string) =>
    ['governance', t, 'vaults', vaultId, 'shares'] as const,
  identities: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['governance', t, 'identities'] as const)
      : (['governance', t, 'identities', params] as const),
  groups: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['governance', t, 'groups'] as const)
      : (['governance', t, 'groups', params] as const),
  groupMembers: (t: string | null, ref: string, params?: unknown) =>
    params === undefined
      ? (['governance', t, 'groupMembers', ref] as const)
      : (['governance', t, 'groupMembers', ref, params] as const),
  bindings: (t: string | null) => ['governance', t, 'bindings'] as const,
  policies: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['governance', t, 'policies'] as const)
      : (['governance', t, 'policies', params] as const),
  policy: (t: string | null, id: string) =>
    ['governance', t, 'policy', id] as const,
  approvals: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['governance', t, 'approvals'] as const)
      : (['governance', t, 'approvals', params] as const),
  decidedSince: (t: string | null, since: string) =>
    ['governance', t, 'approvals', 'decidedSince', since] as const,
  approval: (t: string | null, id: string) =>
    ['governance', t, 'approval', id] as const,
  decisions: (t: string | null, id: string) =>
    ['governance', t, 'approval', id, 'decisions'] as const,
  breakGlass: (t: string | null) => ['governance', t, 'breakGlass'] as const,
  breakGlassList: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['governance', t, 'breakGlass', 'list'] as const)
      : (['governance', t, 'breakGlass', 'list', params] as const),
  breakGlassDetail: (t: string | null, id: string) =>
    ['governance', t, 'breakGlass', 'detail', id] as const,
  breakGlassUses: (t: string | null, id: string) =>
    ['governance', t, 'breakGlass', 'detail', id, 'uses'] as const,
  agentRiskProfiles: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['governance', t, 'agentRiskProfiles'] as const)
      : (['governance', t, 'agentRiskProfiles', params] as const),
  agentRiskProfile: (t: string | null, id: string) =>
    ['governance', t, 'agentRiskProfile', id] as const,
  routinePolicies: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['governance', t, 'routinePolicies'] as const)
      : (['governance', t, 'routinePolicies', params] as const),
  routinePolicy: (t: string | null, id: string) =>
    ['governance', t, 'routinePolicy', id] as const,
  // The posture key carries the resolution scope: two scopes are two different
  // answers and must not share a cache entry.
  routinePosture: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['governance', t, 'routinePosture'] as const)
      : (['governance', t, 'routinePosture', params] as const),
}
