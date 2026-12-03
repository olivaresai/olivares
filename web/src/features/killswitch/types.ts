// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// DTOs for the estate kill switch — derived directly from the generated
// OpenAPI contract (web/src/lib/api/openapi.gen.ts, matching
// modules/governance/{killswitch,killswitch_evidence}.go). The web is a thin
// client (ARCHITECTURE.md): the stop row is the engine's SINGLE source of truth —
// the view renders it and dispatches privileged, audited operations; it never
// derives stop state on its own.
//
// Lifecycle invariants encoded here:
//  - the stored status is ONLY 'active' | 'reenabled'; the post-review is a FLAG on
//    the row, not a third status. The UI presents active → reenabled (post-review
//    due) → reviewed via presentedStopState().
//  - ENGAGE is deliberately cheap (admin-tier + mandatory reason, no approval gate);
//    the engaging session's assurance level (engaged_aal) is recorded for forensics.
//  - RE-ENABLE is NEVER unilateral: the first POST opens an dual-control
//    approval (202 pending_approval envelope, two distinct humans, no break-glass);
//    re-POSTing reports progress and the call that finds it approved flips the stop
//    (200, plain stop DTO).
import type { paths } from '@/lib/api/openapi.gen'

type JsonOf<R> = R extends { content: { 'application/json': infer B } }
  ? B
  : never
type BodyOf<Op> = Op extends {
  requestBody: { content: { 'application/json': infer B } }
}
  ? B
  : Op extends { requestBody?: { content: { 'application/json': infer B } } }
    ? B
    : never

type KillSwitchListPath = paths['/v1/m/governance/killswitch']
type KillSwitchStatePath = paths['/v1/m/governance/killswitch/state']
type KillSwitchItemPath = paths['/v1/m/governance/killswitch/{id}']
type KillSwitchReenablePath = paths['/v1/m/governance/killswitch/{id}/reenable']
type KillSwitchReviewPath = paths['/v1/m/governance/killswitch/{id}/review']
type KillSwitchEvidencePath = paths['/v1/m/governance/killswitch/{id}/evidence']

// --- the stop row --------------------------------------------------------------

/** Stored stop status (review is a flag, never a status). */
export type KillSwitchStatus = 'active' | 'reenabled' | (string & {})
export const KILL_SWITCH_STATUSES: KillSwitchStatus[] = ['active', 'reenabled']

export type KillSwitchScopeKind =
  'estate' | 'agent' | 'person' | 'group' | 'provider' | 'node'
export type KillSwitchSource = 'operator' | 'guardian' | (string & {})

/** Page of stop rows (GET /killswitch). */
export type KillSwitchListResponse = JsonOf<
  KillSwitchListPath['get']['responses'][200]
>

/** One stop row (item of GET /killswitch, body of the engage 201, …). */
export type KillSwitchDTO = JsonOf<KillSwitchItemPath['get']['responses'][200]>

/** Live posture (GET /killswitch/state) — what the banner shows first. */
export type KillSwitchStateDTO = JsonOf<
  KillSwitchStatePath['get']['responses'][200]
>

/** Write body of POST /killswitch. scope_ref MUST be empty for an estate stop and
 * is required for an agent stop; reason is mandatory. */
export type EngageKillSwitchRequest = BodyOf<KillSwitchListPath['post']>

/** Write body of POST /killswitch/{id}/reenable (optional operator note carried
 * onto the dual-control request). */
export type ReenableKillSwitchRequest = NonNullable<
  BodyOf<KillSwitchReenablePath['post']>
>

/** The 202 envelope while the dual-control approval is collecting decisions. */
export type ReenablePendingDTO = JsonOf<
  KillSwitchReenablePath['post']['responses'][202]
>

/** POST /reenable resolves to the pending envelope (202) or, once two distinct
 * humans approved, the flipped stop row (200). */
export type ReenableResponse = KillSwitchDTO | ReenablePendingDTO

export function isReenablePending(
  r: ReenableResponse,
): r is ReenablePendingDTO {
  return (
    'approval' in r && (r as ReenablePendingDTO).status === 'pending_approval'
  )
}

/** Write body of POST /killswitch/{id}/review — the note is mandatory. */
export type ReviewKillSwitchRequest = BodyOf<KillSwitchReviewPath['post']>

/** The UI's presented lifecycle state: active → reenabled-but-unreviewed (the
 * forced post-review is due) → reviewed (incident loop closed). Derived from the
 * stored status + reviewed flag, never stored. */
export type StopPresentedState = 'active' | 'review_due' | 'reviewed'

export function presentedStopState(stop: KillSwitchDTO): StopPresentedState {
  if (stop.status === 'reenabled') {
    return stop.reviewed ? 'reviewed' : 'review_due'
  }
  return 'active'
}

// --- evidence pack -------------------------------------------------------------

/** The incident evidence pack (GET /killswitch/{id}/evidence). The console
 * downloads it VERBATIM as JSON (the bytes are the evidence — pack_sha256 seals
 * them) and reads integrity.timeline_truncated / integrity.findings_truncated
 * to warn the reader when the export was bounded. */
export type EvidencePack = JsonOf<
  KillSwitchEvidencePath['get']['responses'][200]
>
