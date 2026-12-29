// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT A RULE BEING WRITTEN WOULD MATCH, read the way the engine reads it
// (modules/governance/evaluator.go `matchesExact`, approvals.go `matchApprovalSpec`): every
// condition that is set must be equal, and one left empty matches anything. It answers
// "which", for the person writing the rule; the engine alone decides a request.
import type { AbacRule, ApprovalDTO, ApprovalSpec } from './types'

/** Permissions split off an older one: a rule that names the older one still stops them
 * (modules/governance/session_permission_upgrade.go `legacySessionPermissions`). */
const SPLIT_FROM: Readonly<Record<string, string>> = {
  'sessions:output:read': 'sessions:run:read',
  'sessions:stop:write': 'sessions:run:write',
  'sessions:git:write': 'sessions:run:write',
  'sessions:terminal:write': 'sessions:workspace:write',
  'sessions:workspace-content:read': 'sessions:workspace:read',
}

function matchesPermission(rule: AbacRule, permission: string): boolean {
  // The verb is the last segment, the resource the one before it.
  const parts = permission.split(':')
  const verb = parts.length > 1 ? parts.at(-1) : ''
  const resource = parts.length > 1 ? parts.at(-2) : ''
  return (
    (!rule.permission || rule.permission === permission) &&
    (!rule.verb || rule.verb === verb) &&
    (!rule.resource || rule.resource === resource)
  )
}

/** The permissions of `known` that a deny rule matches, its caller aside. */
export function permissionsMatched(
  rule: AbacRule,
  known: readonly string[],
): string[] {
  return known.filter((permission) => {
    const older = SPLIT_FROM[permission]
    return (
      matchesPermission(rule, permission) ||
      (!!older && matchesPermission(rule, older))
    )
  })
}

/** Whom a deny rule stops: people, API tokens or both, and, where it asks for a minimum
 * sign-in, only below it. A token's sign-in is level 0, so it is always below. */
export function whoItStops(
  rule: AbacRule,
): 'everyone' | 'people' | 'tokens' | 'below' | 'peopleBelow' {
  if (rule.principal_kind === 'token') return 'tokens'
  if (rule.principal_kind === 'user')
    return rule.min_aal ? 'peopleBelow' : 'people'
  return rule.min_aal ? 'below' : 'everyone'
}

/** The requests an approval rule asks about. */
export function requestsMatched(
  spec: ApprovalSpec,
  requests: readonly ApprovalDTO[],
): ApprovalDTO[] {
  const match = (spec.match ?? {}) as Record<string, string | undefined>
  return requests.filter(
    (r) =>
      (!match.action || match.action === r.action) &&
      (!match.subject_kind || match.subject_kind === r.subject_kind) &&
      (!match.change_class || match.change_class === r.change_class),
  )
}
