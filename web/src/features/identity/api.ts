// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Shared sign-in, passkeys, TOTP and identity inventory transports. The licensed
// build owns the NHI clients in nhi-api.ts (M5) and stored-nhi-remediation-api.ts (M7).
import { http } from '@/lib/api'
import { auditApi } from '@/lib/api/endpoints'
import type { RequestOptions, TenantRequestOptions } from '@/lib/api/client'
import type { components, paths } from '@/lib/api/openapi.gen'
import { ApiError } from '@/lib/api/errors'
import type { ListResponse, LoginResponse } from '@/lib/api/types'
import type {
  AuditEntry,
  AuthSessionItem,
  IdentityDTO,
  IdentityGroupDTO,
  PivStatus,
  WebAuthnChallenge,
  WebAuthnCredentialItem,
} from './types'

/** REAL — NHI roster (governance module). */
const GOVERNANCE = '/v1/m/governance'
/** REAL — tamper-evident audit ledger. */
const AUDIT = '/v1/audit'
/** DECLARED — privileged-login ceremony (first-party auth seam). */
const AUTH = '/v1/auth'

export interface IdentityParams {
  source?: string
  kind?: string
  cursor?: string
  limit?: number
}

/** Closed transport options for an owned ceremony; other callers keep defaults. */
export type CeremonyOptions = Pick<
  RequestOptions,
  'signal' | 'dispatchGuard' | 'sessionEffects'
>
function ceremonyOptions(opts?: CeremonyOptions): CeremonyOptions | undefined {
  return (
    opts && {
      signal: opts.signal,
      dispatchGuard: opts.dispatchGuard,
      sessionEffects: opts.sessionEffects,
    }
  )
}

export const identityApi = {
  ownPasswordStatus: (signal?: AbortSignal) =>
    http.get<
      paths['/v1/account/password']['get']['responses'][200]['content']['application/json']
    >('/v1/account/password', { signal }),
  // --- REAL: NHI roster ------------------------------------------------
  identities: (params?: IdentityParams) =>
    http.get<ListResponse<IdentityDTO>>(`${GOVERNANCE}/identities`, {
      query: { ...params },
    }),
  groups: (params?: { cursor?: string; limit?: number }) =>
    http.get<ListResponse<IdentityGroupDTO>>(`${GOVERNANCE}/groups`, {
      query: { ...params },
    }),

  // --- REAL: audit ledger (leaver evidence) ----------------------------------
  /** One page of the ledger from sequence `from` (default 1), ASCENDING: the ledger has no
   *  cursor and no newest-first order, so the newest events are on the last page. A full
   *  page answers `has_more` with `next_from`, the `from` of the next one. */
  audit: (
    params?: { action?: string; from?: number; limit?: number },
    opts?: Pick<RequestOptions, 'signal'>,
  ) =>
    http.get<ListResponse<AuditEntry> & { next_from?: number }>(AUDIT, {
      query: { ...params },
      signal: opts?.signal,
    }),

  /** The ledger head (`head_seq`, 0 for an empty ledger), from the newest-events read the
   *  engine does not record: the one way to address the END of a ledger that pages forwards. */
  auditHead: async () => (await auditApi.recent({ limit: 1 })).head_seq,

  // --- REAL: privileged-login ceremony --------------------
  /** List the operator's live browser and bearer sign-ins. */
  authSessions: () =>
    http.get<{ items: AuthSessionItem[] }>(`${AUTH}/sessions`),
  pairSession: (name: string) =>
    http.post<{ token: string; expires_at: string }>(
      `${AUTH}/sessions/pairing`,
      { name },
    ),
  /** End another sign-in belonging to the operator. */
  authSessionDelete: (id: string) =>
    http.delete<void>(`${AUTH}/sessions/${encodeURIComponent(id)}`),
  /** List the operator's registered WebAuthn credentials. */
  webauthnCredentials: () =>
    http.get<{ items: WebAuthnCredentialItem[] }>(
      `${AUTH}/webauthn/credentials`,
    ),
  /** Server-issued WebAuthn registration options (the browser consumes them). */
  webauthnRegisterOptions: (opts?: CeremonyOptions) =>
    http.post<WebAuthnChallenge>(
      `${AUTH}/webauthn/register/options`,
      undefined,
      ceremonyOptions(opts),
    ),
  /** Submit the browser's attestation for verification (backend verifies). */
  webauthnRegister: (
    credential: unknown,
    name: string,
    opts?: CeremonyOptions,
  ) =>
    http.post<{ ok: boolean }>(
      `${AUTH}/webauthn/register`,
      {
        credential,
        name,
      },
      ceremonyOptions(opts),
    ),
  /** Rename a registered WebAuthn credential. */
  webauthnRename: (id: string, name: string) =>
    http.patch<{ ok: boolean }>(
      `${AUTH}/webauthn/credentials/${encodeURIComponent(id)}`,
      { name },
    ),
  /** Delete a registered WebAuthn credential (requires AAL3). */
  webauthnDelete: (id: string) =>
    http.delete<void>(`${AUTH}/webauthn/credentials/${encodeURIComponent(id)}`),
  /** Server-issued assertion options for a step-up. */
  webauthnAuthOptions: (opts?: CeremonyOptions) =>
    http.post<WebAuthnChallenge>(
      `${AUTH}/webauthn/authenticate/options`,
      undefined,
      ceremonyOptions(opts),
    ),
  /** Submit the browser's assertion to elevate the session AAL (backend verifies). */
  webauthnAuthenticate: (credential: unknown, opts?: CeremonyOptions) =>
    http.post<{ ok: boolean; aal?: number }>(
      `${AUTH}/webauthn/authenticate`,
      {
        credential,
      },
      ceremonyOptions(opts),
    ),
  /** PIV/CAC client-certificate status (read from the mTLS peer cert server-side). */
  pivStatus: (opts?: CeremonyOptions) =>
    http.get<PivStatus>(`${AUTH}/piv/status`, ceremonyOptions(opts)),
  /** Elevate the CURRENT session with the client certificate already presented on this
   *  connection. No body: the engine reads the TLS peer certificate
   *  (core/api/handlers_piv.go:71 → ElevatePIVSession), so the browser must have attached
   *  one during the handshake — which is why the caller gates on `PivStatus.presented`
   *  rather than on "PIV is configured". A certificate cannot be attached after the fact. */
  pivElevate: (opts?: CeremonyOptions) =>
    http.post<{ ok: boolean; aal: number }>(
      `${AUTH}/piv/elevate`,
      {},
      ceremonyOptions(opts),
    ),
}

/**
 * True when a DECLARED endpoint is not implemented by the backend yet (404 / 501 /
 * 405) — render the honest pending seam instead of a red error. Identical contract
 * to the governance console.
 */
export function isContractPending(error: unknown): boolean {
  if (!(error instanceof ApiError)) return false
  return error.status === 404 || error.status === 501 || error.status === 405
}

/** True for the backend's "PIV/CAC not configured on this deployment" signal
 *  (501 piv_not_configured) — a real, known state (set OLIVARES_PIV_CONFIG),
 *  NOT the backend-pending seam (the route is live). */
export function isPivNotConfigured(error: unknown): boolean {
  return error instanceof ApiError && error.code === 'piv_not_configured'
}

/** True when a step-up cannot start because the user has no registered passkey
 *  yet (400 no_webauthn_credential). Add Connector explicitly opts into
 *  inline enrollment; other callers retain Privileged-login guidance. */
export function isNoWebAuthnCredential(error: unknown): boolean {
  return error instanceof ApiError && error.code === 'no_webauthn_credential'
}

/** True when the engine could not build a relying party for this deployment at
 *  all (503 webauthn_relying_party_unusable): the address the console was reached
 *  on cannot be one, or the configured one was refused.
 *
 *  It is a CONFIGURATION state and not a ceremony outcome, and the panel must say
 *  so. Rendered as the generic failure it became "Step-up did not complete",
 *  which tells an operator that something went wrong with their click when what
 *  actually happened is that no click at this address can ever succeed. */
export function isRelyingPartyUnusable(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    error.code === 'webauthn_relying_party_unusable'
  )
}

/** Tenant-scoped query keys (same convention as queryKeys / claudePolicyKeys). */
export const identityKeys = {
  all: (t: string | null) => ['identity', t] as const,
  /** The signed-in person's own password, read again at each sign-in. */
  ownPassword: (t: string | null, userId: string, signInEpoch: number) =>
    ['identity', t, 'own-password', userId, signInEpoch] as const,
  sso: (t: string | null) => ['identity', t, 'sso'] as const,
  identities: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['identity', t, 'identities'] as const)
      : (['identity', t, 'identities', params] as const),
  groups: (t: string | null) => ['identity', t, 'groups'] as const,
  nhiAll: (t: string | null) => ['identity', t, 'nhi-lifecycle'] as const,
  nhi: (t: string | null, params?: unknown) =>
    params === undefined
      ? ([...identityKeys.nhiAll(t)] as const)
      : ([...identityKeys.nhiAll(t), params] as const),
  nhiPosture: (t: string | null) =>
    [...identityKeys.nhiAll(t), 'posture'] as const,
  nhiDetail: (t: string | null, ref: string) =>
    [...identityKeys.nhiAll(t), 'detail', ref] as const,
  nhiEvents: (t: string | null, ref: string) =>
    [...identityKeys.nhiAll(t), 'events', ref] as const,
  audit: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['identity', t, 'audit'] as const)
      : (['identity', t, 'audit', params] as const),
  wif: (t: string | null) => ['identity', t, 'wif'] as const,
  externalKeys: (t: string | null) => ['identity', t, 'external-keys'] as const,
  residency: (t: string | null) => ['identity', t, 'residency'] as const,
  piv: (t: string | null) => ['identity', t, 'piv'] as const,
  authSessions: () => ['identity', 'auth', 'sessions'] as const,
  webauthnCredentials: (t: string | null) =>
    ['identity', t, 'webauthn', 'credentials'] as const,
  totp: (t: string | null) => ['identity', t, 'totp'] as const,
  totpPolicy: (t: string | null) => ['identity', t, 'totp', 'policy'] as const,
}

// --- TOTP second factor  -------------------------------------------------
//
// The three completion endpoints take the pending credential a factor-gated
// password login returned (no session exists yet); the management endpoints
// carry the acting session. The enrolment material (secret + otpauth URI + QR
// PNG) is shown once; every later response is the non-secret status shape.

export interface TOTPEnrolmentDTO {
  secret: string
  uri: string
  algorithm: string
  digits: number
  period: number
  qr_png_base64: string
}

export interface TOTPStatusDTO {
  enrolled: boolean
  algorithm?: string
  digits?: number
  period?: number
  seed_hint?: string
  activated_at?: string
  recovery_codes_remaining: number
}

type TOTPActivationResponse =
  | { recovery_codes: string[]; csrf_token?: undefined }
  | ({ csrf_token: string; session_id: string; expires_at: string } & {
      recovery_codes?: string[]
    })

export const totpApi = {
  /** Start an enrolment: self-service (session) or a pending login (mfa_token). */
  enrol: (req: { mfa_token?: string }) =>
    http.post<TOTPEnrolmentDTO>('/v1/auth/totp/enrol', req, {
      anonymous: req.mfa_token !== undefined,
      headers:
        req.mfa_token !== undefined ? { 'X-Olivares-Session': 'cookie' } : {},
    }),
  /** Confirm with the app's code. Self-service returns the recovery codes; a
   * pending login's activation completes the login (session + codes). */
  activate: (req: { code: string; mfa_token?: string }) =>
    http.post<TOTPActivationResponse>('/v1/auth/totp/activate', req, {
      anonymous: req.mfa_token !== undefined,
      headers:
        req.mfa_token !== undefined ? { 'X-Olivares-Session': 'cookie' } : {},
      // In a session the engine answers a mistyped code 401: it is no lost session,
      // so it must not sign the person out where they were setting it up.
      ...(req.mfa_token === undefined
        ? { sessionEffects: 'none' as const }
        : {}),
    }),
  /** Complete a factor-gated login with a code or a recovery code. */
  challenge: (req: {
    mfa_token: string
    code?: string
    recovery_code?: string
  }) =>
    http.post<LoginResponse>('/v1/auth/totp/challenge', req, {
      anonymous: true,
      headers: { 'X-Olivares-Session': 'cookie' },
    }),
  /** Give this session the authenticator-code step-up with a code from the app or a
   * recovery code, where an act asked for it; the act then goes on in this session. */
  stepUp: (req: { code: string }) =>
    http.post<components['schemas']['TOTPOK']>('/v1/auth/totp/step-up', req),
  /** Prove the account's password for this session: a factor set up after the session
   * signed in meets the extra check for it only with this proof (15 minutes). A wrong
   * password answers 400, never 401: the session stays signed in. */
  confirmPassword: (req: { password: string }) =>
    http.post<components['schemas']['TOTPOK']>(
      '/v1/auth/confirm-password',
      req,
    ),
  /** The calling account's factor (non-secret). */
  status: () => http.get<TOTPStatusDTO>('/v1/auth/totp/status'),
  /** Remove the calling account's own factor (AAL3-gated by the engine). */
  remove: () => http.delete<void>('/v1/auth/totp'),
  /** The deployment policy. */
  policy: () =>
    http.get<{ require_for_admins: boolean }>('/v1/auth/totp/policy'),
  setPolicy: (requireForAdmins: boolean) =>
    http.put<{ require_for_admins: boolean }>('/v1/auth/totp/policy', {
      require_for_admins: requireForAdmins,
    }),
  /** An administrator's view of another account's factor. */
  userStatus: (userID: string) =>
    http.get<TOTPStatusDTO>(`/v1/users/${encodeURIComponent(userID)}/totp`),
  /** An administrator's reset of another account's factor. */
  userReset: (userID: string, request: TenantRequestOptions) =>
    http.post<{ ok: boolean }>(
      `/v1/users/${encodeURIComponent(userID)}/totp/reset`,
      {},
      request,
    ),
}
