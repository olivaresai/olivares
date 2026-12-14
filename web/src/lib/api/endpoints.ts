// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Typed endpoint helpers for the engine's CORE REST surface (/v1). Each function
// is a thin, named wrapper over the HTTP client — no business logic (ARCHITECTURE.md).
//
// PATTERN: a feature-module adds its own endpoints file under
// `features/<module>/api.ts` calling the same `http` helpers against its module
// routes (`/v1/m/<namespace>/…`), and its own query keys (see query.ts). This file
// owns only the engine-core endpoints (auth, identity, tenants, and the
// representative agents/access/audit surfaces) that the foundation itself uses.
import { http, type RequestOptions, type TenantRequestOptions } from './client'
import type { paths } from './openapi.gen'
import type {
  AcceptInviteRequest,
  AcceptInviteResponse,
  AgentDTO,
  AgentInput,
  AuditEventDTO,
  AuditPubkeyResponse,
  AuditVerifyResponse,
  CreateOrgRequest,
  CreateUserRequest,
  HostAdminRequest,
  HostAdminResult,
  HostAdminState,
  IssueTokenRequest,
  IssueTokenResponse,
  ListResponse,
  LoginRequest,
  LoginResponse,
  LoginResult,
  OrgDTO,
  ServerInfo,
  SetupRequest,
  SetupResponse,
  UserDTO,
  Whoami,
} from './types'

export interface ListParams {
  cursor?: string
  limit?: number
}

/** The ceiling of the CORE lists (`/v1`), and the number is not a preference.
 *
 * The generic store clamps each page in `core/internal/store/sqlstore/generic.go:26-29`:
 * `defaultLimit = 100` and `maxLimit = 1000`. Without `?limit` the engine serves ONE HUNDRED rows and
 * publishes `has_more`; asking for more than a thousand is clamped to a thousand SILENTLY. So a thousand
 * is the maximum the engine grants, and that is why it is a real ceiling and not an ornament.
 *
 * ⚠ `limit: 100` would NOT be a ceiling: it is the engine's default value, so writing it does not
 *   change anything that already happens. The same trap is documented for the family
 *   `/v1/m/sessions` in `features/work/api.ts` (there the maximum is 200, not 1000: each family
 *   has its own, and copying the neighbor's number is how this breaks).
 *
 * ⛔ AND RAISING THE FLOOR DOES NOT COMPLETE THE LIST. With a thousand rows loaded the engine can still
 *   say `has_more`, and what closes that gap is DECLARING it on screen — the shared
 *   `<ListTruncationBadge>` notice, which is per-view work and goes separately. */

/** Authentication + first-boot setup (core/api/handlers_auth.go). */
export const authApi = {
  /** Unauthenticated: version, engine, setup state, license status. */
  serverInfo: () =>
    http.get<ServerInfo>('/v1/server-info', { anonymous: true }),
  /** First-boot: create the first ORGANIZATION and the superadmin that owns it,
   * with the one-time setup token. The response carries the organization, whose
   * tenant id the console selects so the operator lands on a usable panel. */
  setup: (req: SetupRequest) =>
    http.post<SetupResponse>('/v1/setup', req, {
      anonymous: true,
      headers: { 'X-Olivares-Session': 'cookie' },
    }),
  /** A seedless appliance's host administrator step, right after setup
   * (core/api/handlers_setup_host_admin.go): whether it is offered. */
  hostAdminState: () => http.get<HostAdminState>('/v1/setup/host-admin'),
  /** Create the signed-in product administrator's host account in wheel, for
   * Cockpit and SSH, once, with the unused setup token. */
  createHostAdmin: (req: HostAdminRequest) =>
    http.post<HostAdminResult>('/v1/setup/host-admin', req),
  /** Exchange email/password for a cookie session — or, when the
   * account's second factor gates the login, for the pending challenge the
   * caller completes through features/identity's totpApi . */
  login: (req: LoginRequest) =>
    http.post<LoginResult>('/v1/auth/login', req, {
      anonymous: true,
      headers: { 'X-Olivares-Session': 'cookie' },
    }),
  /** Redeem a single-use onboarding invite: sets the password and activates the
   * account. Anonymous — the invitee has no session; the token is the gate.*/
  acceptInvite: (req: AcceptInviteRequest) =>
    http.post<AcceptInviteResponse>('/v1/invites/accept', req, {
      anonymous: true,
      headers: { 'X-Olivares-Session': 'cookie' },
    }),
  acceptPairing: (token: string) =>
    http.post<LoginResponse>(
      '/v1/auth/sessions/pairing/accept',
      { token },
      {
        anonymous: true,
        headers: { 'X-Olivares-Session': 'cookie' },
      },
    ),
  /** Revoke the calling session (204). */
  /**
   * Renew the calling session's token. The engine ROTATES the credential and invalidates the
   * old one (core/api/api_test.go:296-320), so the response is a whole new session
   * envelope and the previous token stops working the moment this returns.
   */
  refresh: () => http.post<LoginResponse>('/v1/auth/refresh'),
  logout: () => http.post<void>('/v1/auth/logout'),
  /** The calling principal and its tenant grants. */
  whoami: (
    opts?: Pick<RequestOptions, 'signal' | 'dispatchGuard' | 'sessionEffects'>,
  ) => http.get<Whoami>('/v1/auth/whoami', opts),
  /**
   * Project the CALLING credential's authority over registered operations.
   *
   * The request and response types come from the GENERATED contract
   * (`paths['/v1/auth/capabilities']['post']`), never from a hand-written DTO: the
   * shape of this wire is owned by the OpenAPI document and its generator, and a
   * second local declaration is how a console starts believing a field the engine
   * stopped sending.
   *
   * ⛔ A GENERATED TYPE IS NOT A RUNTIME CHECK, and this wrapper deliberately does
   *    not pretend otherwise: `T` here is an assertion about JSON that has already
   *    been parsed, so it cannot reject a body that disagrees with it. Admitting a
   *    permit from this response is `lib/auth/capabilities.ts`'s job, and it
   *    validates the envelope, the cardinality, the id/kind and the state/code pair
   *    against the actual value before anything is enabled.
   *
   * The tenant is EXPLICIT rather than ambient: a capability question is asked about
   * one credential in one tenant, and the caller captured that tenant when it built
   * the question. `signal` and `dispatchGuard` are passed through to the shared
   * client so a preflight can be cancelled and can refuse at the transport seam.
   */
  capabilities: (
    req: CapabilityQuestionsRequest,
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.post<CapabilityResults>('/v1/auth/capabilities', req, opts),
}

/* ── the generated capability contract, named once for its consumers ──────────── */

type AuthCapabilitiesOperation = paths['/v1/auth/capabilities']['post']

/** The closed request body of `POST /v1/auth/capabilities` (schema 2). */
export type CapabilityQuestionsRequest =
  AuthCapabilitiesOperation['requestBody']['content']['application/json']

/** The closed 200 body of `POST /v1/auth/capabilities` (schema 2). */
export type CapabilityResults =
  AuthCapabilitiesOperation['responses'][200]['content']['application/json']

/** One typed question about ONE registered operation or collection. */
export type CapabilityQuestion = CapabilityQuestionsRequest['questions'][number]

/** One independent answer, correlated with its question by `id`. */
export type CapabilityResult = CapabilityResults['results'][number]

/** The declared identification inputs of an entity operation. */
export type CapabilitySelectors = NonNullable<CapabilityQuestion['selectors']>

/** Identity & access management (core/api/handlers_core.go). */
// ⛔ THE SHARED LAYER'S CEILING. Every feature starts from these calls, so a silent truncation
//    here is inherited without anyone deciding it. The store's `maxLimit` is 1000
//    (`core/internal/store/sqlstore/generic.go`), so asking for more gives no more: 1000 is the REAL
//    ceiling, and asking for it explicitly is what makes the `has_more` that comes back mean something.
// ⛔ A SINGLE CONSTANT. The merge left two with the SAME value: `LIST_CEILING` (from `main`, 5 uses)
//    and `CORE_LIST_PAGE_MAX` (from this branch, used only by its own test). Two names for one
//    ceiling are two places to change it and one to forget. The tip's is kept and it is
//    EXPORTED so the test has something to tie to instead of declaring its own 1000.
export const LIST_CEILING = 1000

export const iamApi = {
  /** ENGINE MEASURED on 2026-08-27: `handleListUsers` (core/api/handlers_core.go:233-254)
   *  builds its query with `parseListQuery(r)` (:782-793), which READS `?limit` and `?cursor`, and
   *  publishes `out.HasMore`. It is case (b) of the witness recipe: the caller's ceiling
   *  RULES, so it is requested.
   *
   *  ⛔ THE VALUE IS RESOLVED, NOT ORDERED, and that is the fix from the `sol max` cross-check
   *  (finding C). The first version was `{ limit: LIST_CEILING, ...params }`, trusting
   *  that the property written later wins. It does — but `ListParams.limit` is OPTIONAL, so
   *  a caller can pass `{ limit: undefined }` and the later spread **erases the ceiling**;
   *  the serializer omits `undefined`s (`lib/api/client.ts:253-257`) and the engine goes back to its
   *  default of ONE HUNDRED. That is: the ceiling vanished in exactly the form that most resembles «I
   *  don't care about the limit». With `??` the caller's number still rules and the absence —explicit
   *  or implicit— falls to the ceiling. It no longer depends on key order. */
  listUsers: (params?: ListParams) =>
    http.get<ListResponse<UserDTO>>('/v1/users', {
      query: { ...params, limit: params?.limit ?? LIST_CEILING },
    }),
  createUser: (req: CreateUserRequest) => http.post<UserDTO>('/v1/users', req),
  issueToken: (req: IssueTokenRequest) =>
    http.post<IssueTokenResponse>('/v1/tokens', req),
  revokeToken: (id: string) =>
    http.delete<void>(`/v1/tokens/${encodeURIComponent(id)}`),
}

/** Tenant/org provisioning (superadmin) — powers the org switcher. */
export const systemApi = {
  // ⛔ THE ORDER OF THIS COMMENT MATTERS, and I measured it: the witness looks for the exemption in the
  //    SIX lines RIGHT ABOVE the call. With the explanation above and the notice below,
  //    the exemption line falls outside that window and the gate goes red saying «set a
  //    ceiling, or exempt» — with the exemption in place, only one line higher. That is why the
  //    reasoning goes first and the exemption goes GLUED to the call.
  // ⛔ THE LINE BELOW GOES GLUED TO THE CALL AND NOT ABOVE, and it is not aesthetics: the witness reads the
  // six lines above the call, ONE more sentence in this comment pushes the exemption out of the window and the gate goes red
  // above. Measured: it was verified by adding a sentence and the gate went to rc=1. With the reason glued to
  // the subject, this comment can grow as much as needed.

  // SIN TECHO A PROPOSITO: `handleListOrgs` (core/api/handlers_core.go:739) llama a
  // `sys.ListOrgs(ctx)`, which does NOT accept a query: it drains the whole table and does not set `has_more`.
  // There is no truncation to declare, and a ceiling here would be decorative — it would lie by claiming to
  // rule over a query the handler does not even read.
  listOrgs: (opts?: RequestOptions) =>
    http.get<ListResponse<OrgDTO>>('/v1/system/orgs', opts),
  createOrg: (req: CreateOrgRequest) =>
    http.post<OrgDTO>('/v1/system/orgs', req),
}

/** Agents — the representative tenant-scoped resource (the active tenant header is
 * attached automatically by the client). */
export const agentsApi = {
  /** ENGINE MEASURED on 2026-08-27: `handleListAgents` (core/api/handlers_core.go:60-84) uses
   *  `parseFilteredListQuery(r, confinedWS)` (:797-830), which extends `parseListQuery` — READS
   *  `?limit` and `?cursor` — and publishes `out.HasMore`. Case (b): a ceiling is requested.
   *
   *  Same `??` resolution as in `listUsers`, and for the same measured reason: key order
   *  does not protect against a `{ limit: undefined }`. Here the cross-check also found that the
   *  ORDER was only tested for users, so inverting ONLY this call left the whole battery
   *  green — it has its own cell since then. */
  list: (params?: ListParams) =>
    http.get<ListResponse<AgentDTO>>('/v1/agents', {
      query: { ...params, limit: params?.limit ?? LIST_CEILING },
    }),
  get: (id: string) =>
    http.get<AgentDTO>(`/v1/agents/${encodeURIComponent(id)}`),
  create: (input: AgentInput, request: TenantRequestOptions) =>
    http.post<AgentDTO>('/v1/agents', input, request),
  update: (id: string, input: AgentInput, request: TenantRequestOptions) =>
    http.patch<AgentDTO>(
      `/v1/agents/${encodeURIComponent(id)}`,
      input,
      request,
    ),
  remove: (id: string, request: TenantRequestOptions) =>
    http.delete<void>(
      `/v1/agents/${encodeURIComponent(id)}`,
      undefined,
      request,
    ),
}

// The access-graph (R/RW map) client was REMOVED in (C2): it was dead
// code with no importers, and its drift call pointed at the raw, UNRECONCILED core
// route (since removed). The live access-map view uses accessMapApi
// (src/features/access-map/api.ts → /v1/m/accessmap/*), which already consumes the
// reconciled diff — the single source of truth.

/** Page params for the evidence ledger. NOTE the ledger is keyset-paginated by
 * `from` (a 1-based sequence number), NOT the opaque `cursor` the generic ListParams
 * carries. Unfiltered continuation is `lastSeq + 1`; filtered continuation MUST use
 * the response's `next_from` (the last examined sequence may be far beyond the last
 * sparse match). Using `cursor` here would be silently ignored by the engine and pin
 * every request to page one. */
export interface AuditListParams {
  /** 1-based sequence to start the page at (default 1 = the genesis event). */
  from?: number
  limit?: number
  /** Descending reads start at the head and return next_from for older matches. */
  order?: 'asc' | 'desc'
  /** Inclusive RFC3339 lower timestamp bound. */
  since?: string
  /** Inclusive RFC3339 upper timestamp bound. */
  until?: string
  /** Exact audit actor. */
  actor?: string
  /** Audit action prefix. */
  action?: string
  /** Exact target kind. */
  target_kind?: string
  /** Exact target id. */
  target_id?: string
  /** Case-insensitive substring over action/actor/target fields. */
  q?: string
  /** Entries about sessions run with this AI tool (its provider driver, e.g.
   * `codex`), and the approvals those sessions name. The engine answers 501
   * `audit_filter_unavailable` where the sessions module is absent. */
  tool?: string
  /** Entries about sessions working in this exact folder path (not a prefix). */
  folder?: string
  /** Action prefixes to OMIT, using the same prefix rule as `action`. Repeatable —
   * pass an array and each entry becomes its own `exclude_action=` occurrence.
   *
   * It filters what is RETURNED and nothing else: the ledger still records every
   * event, including the `audit.read` this very request appends, and a request
   * without it still returns them all. That distinction is the reason it exists —
   * the alternative fix for a bell drowning in its own reads was to stop recording
   * them, which would have bought a quiet notification by destroying evidence. */
  exclude_action?: string[]
  /** `true` leaves out the engine's supporting records (authorization and policy
   * evidence `*.record`, reads `*.read`, a session being watched). The engine skips
   * them in its own scan, so a page and its `next_from` count only what a person did:
   * an open console writes these records all the time, and a page of them alone used
   * to hold nothing to show. They stay in the ledger. */
  exclude_internal?: boolean
}

/** Filtered list requests expose scan progress because a sparse match page may
 * stop before the ledger head. Unfiltered responses keep the legacy shape and
 * leave these fields absent. */
/** GET /v1/audit/recent: newest first; head_seq is the ledger head it was read at. */
export interface AuditRecentResponse {
  items: AuditEventDTO[]
  head_seq: number
}

/** GET /v1/audit/blocks: the tool calls the policy refused since a time. */
export interface AuditBlocksResponse {
  count: number
  since: string
}

export interface AuditListResponse extends ListResponse<AuditEventDTO> {
  next_from?: number
  scan_complete?: boolean
  /** The highest sequence this tenant's ledger has RECORDED, `0` when it has never
   * recorded one. Present on EVERY audit list response, filtered or not (the engine
   * marks it required in the published contract), and it is the only field that
   * addresses the END of the chain: `from` pages FORWARDS, so the newest activity is
   * `from = max(1, head_seq - N + 1)` with the page reversed for display.
   *
   * Two bounds on that, and they are not pedantry — each one is a real ledger state:
   * the window is N SEQUENCE POSITIONS, not N rows, so a chain carrying a declared
   * `audit.gap` returns a SHORTER page with older events still below it; and while
   * head_seq is read before the request's own self-audit event joins the chain and is
   * never behind the highest `seq` in `items`, it does not identify the exact snapshot
   * the page was read from, because a concurrent append can land between the two
   * reads. */
  head_seq: number
}

/**
 * Evidence ledger (tamper-evident audit): core surface gated by `audit:read`.
 * The web renders engine events and verdicts; it never recomputes or repairs the chain
 * (ARCHITECTURE.md section 8, docs/SECURITY-HARDENING.md section 5).
 *
 * These two lists were invisible to the truncation inventory and gained ceilings in.
 * `AuditListResponse` extends `ListResponse<AuditEventDTO>` above, so both can be truncated.
 * `web/openapi/openapi.json` declares the truncation field in the 200 responses of
 * `listAuditEvents` and `listSystemAuditEvents`. The shared-layer probe matched only the
 * generic wrapper written directly at the call; these calls use the alias and were missed.
 * They were never exempt. The same batch fixed the probe (`alias_de_lista`) and exposed them.
 *
 * Do not repeat the probe's exact search literal in this comment. The shared layer previously
 * counted comments, mistaking the pattern description for an unnamed call at endpoints.ts:199
 * without a ceiling and failing the gate. That was also fixed in the batch; the precaution
 * remains inexpensive and avoids repeating the mistake.
 */
/** The LEDGER's ceiling, and it is NOT `LIST_CEILING` even though the number matches.
 *
 * ⛔ THE RULE IS DIFFERENT, and that is why there is a constant of its own. `handleAuditList`
 *    (core/api/handlers_audit.go:91-94) does:
 *
 *        limit := int(queryInt64(r, "limit", 100))
 *        if limit <= 0 || limit > 1000 { limit = 100 }
 *
 *    The generic store (`sqlstore/generic.go:280-286`) CLAMPS to its maximum; this one **falls back to
 *    100**. Asking for 1001 returns ONE HUNDRED rows, not a thousand. Sharing the core's constant would mean
 *    raising it there —a legitimate change in ITS family— would turn this call into the bare minimum
 *    just when it asks for the maximum. Same lesson as `features/work/api.ts`, where the maximum is 200 and
 *    going over is a hard 400: each family has its own, and copying the neighbor's number is how
 *    this breaks. `core/internal/store/sqlstore` does not tie it: its own parity test does.
 *
 * ⛔ THE CEILING IS RESOLVED WITH `??`, not by key order, so **the caller always wins**.
 *    Today it is inert: both callers bring their own on purpose —`notification-bell` asks for 10 (a
 *    preview) and `audit-view` pages by 100 with «load more»—. It protects the third one that omits it, which
 *    without this would get ONE HUNDRED rows believing it asked for everything there is.
 *
 * ⚠ And it does not complete the list: the ledger paginates by `from`, not by cursor (see `AuditListParams`),
 *   so this raises the floor of ONE page. What closes the gap is declaring the truncation on
 *   screen, and `audit-view` already does it with the envelope field and `fetchNextPage`.
 */
export const AUDIT_PAGE_MAX = 1000

export const auditApi = {
  /** A page of the active tenant's ledger from `from` (default the genesis event). */
  list: (params?: AuditListParams) =>
    http.get<AuditListResponse>('/v1/audit', {
      query: { ...params, limit: params?.limit ?? AUDIT_PAGE_MAX },
    }),
  /** A page of the SYSTEM-tenant ledger (the superadmin auth-partition chain).
   * Superadmin only — the engine returns 403 to a tenant-bound principal. */
  systemList: (params?: AuditListParams) =>
    http.get<AuditListResponse>('/v1/audit/system', {
      query: { ...params, limit: params?.limit ?? AUDIT_PAGE_MAX },
    }),
  /** The newest events, newest first, without the ledger's own reads. The engine does not
   * record this read, so the notification bell can poll it. */
  recent: (params?: { limit?: number; exclude_internal?: boolean }) =>
    http.get<AuditRecentResponse>('/v1/audit/recent', {
      query: { ...params },
    }),
  /** How many tool calls the policy refused since `since` (an RFC 3339 time). Like
   * `recent`, the engine does not record this read, so the Overview can ask on every open. */
  blocks: (params: { since: string }) =>
    http.get<AuditBlocksResponse>('/v1/audit/blocks', {
      query: { ...params },
    }),
  /** The engine's verdict on the chain + its signed checkpoints (from `from`). */
  verify: (params?: { from?: number }) =>
    http.get<AuditVerifyResponse>('/v1/audit/verify', { query: { ...params } }),
  /** The Ed25519 checkpoint key for offline verification of an export. */
  pubkey: () => http.get<AuditPubkeyResponse>('/v1/audit/pubkey'),
}
