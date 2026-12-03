// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The shapes a build-time policy-authoring extension publishes and rolls back with
// (`PANEL_EXTENSIONS.cedarPolicyAuthoring`, ../panels.ts). They live here, with the seam,
// so the public console names no file of the policy-as-code folder; that folder re-exports
// them (claude-policy/types.ts).

export type PdpEngine = 'cedar' | 'opa'

/** An example authorization request to dry-run a policy against (mirrors
 *  auth.Request / ResourceAttrs). */
export interface PdpExampleRequest {
  /** `person` (user id or email) tests as that person, with their stored role and groups. */
  principal: { kind: string; id?: string; person?: string }
  permission: string
  tenant?: string
  resource: {
    kind: string
    id?: string
    sensitivity?: string
    extra?: Record<string, string>
  }
}

/** Whether the running evaluator actually took the revision the store selects.
 *  • applied        — compiled and swapped on this process's live evaluator.
 *  • deferred       — committed and selected in the STORE, but the swap FAILED:
 *                     the PREVIOUS policy is still deciding requests. `active`
 *                     is still true here — this is the dangerous state.
 *  • not_applicable — OPA: nothing is enforced from this process at all.
 *  • no_policy      — the store selects NO Cedar surface, so there is nothing to
 *                     be in force. READ-ONLY: a publish always has a revision, so
 *                     this never comes back from publish/rollback. It exists
 *                     because reporting a brand-new tenant as `applied` put a
 *                     green "enforcing" badge on a tenant with no policy at all. */
export type PdpLiveActivation =
  'applied' | 'deferred' | 'not_applicable' | 'no_policy'

export interface PdpPublishResult {
  engine: PdpEngine
  revision: number
  /** What the STORE selects — NOT proof the live engine took it. */
  active: boolean
  live_activation: PdpLiveActivation
  note?: string
}

export interface PdpRollbackResult {
  engine: PdpEngine
  /** Absent when nothing was active before this activation. */
  from_revision?: number
  to_revision: number
  active: boolean
  live_activation: PdpLiveActivation
  note?: string
}

/** One expectation an administrator writes about the policy; a publish that breaks it is refused. */
export interface PdpPolicyTest {
  name: string
  request: PdpExampleRequest
  expect: 'allow' | 'deny'
}
