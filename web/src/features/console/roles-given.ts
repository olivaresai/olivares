// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useAuth } from '@/lib/auth/context'
import { roleRank } from '@/lib/auth/rbac'
import { useServerInfo } from '@/lib/hooks/use-server-info'

/** The built-in roles a person or a group is given, in increasing privilege: the one list
 * People and Roles › Map role offer, each named `console:members.roles.<role>`. */
export const PERSON_ROLES = [
  'viewer',
  'member',
  'editor',
  'admin',
  'owner',
] as const

/** The roles this server gives (server-info `roles`): the member role only where the edition
 * gives it. An engine from before the field gives every role but member. */
export function useGivenRoles(): (role: string) => boolean {
  const given = useServerInfo().data?.roles
  return (role) => (given ? given.includes(role as never) : role !== 'member')
}

/** The rank of the highest role the caller may give: their own in this organization, a
 * superadmin's the highest. The engine grants no role above it. */
export function useRoleCeiling(): number {
  const { activeRole, isSuperadmin } = useAuth()
  return roleRank(isSuperadmin ? 'owner' : (activeRole ?? undefined))
}
