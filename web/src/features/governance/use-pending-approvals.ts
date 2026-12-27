// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE PENDING APPROVALS, read once for the shell (the sidebar's Approvals count) and for Now
// ("Needs you"). It is the approval queue's own read with its own status filter, under the
// queue's own cache key, so the queue, the count and Now share one answer and one poll.
import { useQuery } from '@tanstack/react-query'
import { useLicensedCapability } from '@/features/console/commercial-edition'
import { useAuth } from '@/lib/auth/context'
import { governanceApi, governanceKeys } from './api'
import { canDecideOnRequest, type ApprovalDTO } from './types'

/** The permission the approval queue needs (governance-view.tsx `canReadApprovals`). */
export const APPROVAL_READ = 'governance:approval:read'
/** The permission that decides a request (governance-view.tsx `canDecide`). */
const APPROVAL_DECIDE = 'governance:approval:admin'
const PENDING = { status: 'pending' } as const
/** A glance, not a work surface: the queue itself polls faster while it is open. */
const PENDING_POLL_MS = 30_000

/**
 * Whether this person reads approvals by the member door alone. Role `member` holds no approval
 * permission; the engine lists to them their own sessions' tool requests and, in Business, the
 * requests a group of theirs was asked to decide. The approvals page then opens for them, and
 * it is all of Permissions they have.
 */
export function useMemberApprovals(): boolean {
  const { can, activeRole } = useAuth()
  const { canAuthor } = useLicensedCapability('business')
  return activeRole === 'member' && canAuthor && !can(APPROVAL_READ)
}

export function usePendingApprovals() {
  const { can, activeTenant, principal } = useAuth()
  const member = useMemberApprovals()
  const permitted = can(APPROVAL_READ) || member
  const query = useQuery({
    queryKey: governanceKeys.approvals(activeTenant, PENDING),
    queryFn: () => governanceApi.listApprovals(PENDING),
    enabled: permitted && !!activeTenant,
    refetchInterval: PENDING_POLL_MS,
    // What a member's own session asks is answered in that session, which already waits in
    // Needs you: here they see what others ask of them.
    select: (page) =>
      member
        ? {
            ...page,
            items: page.items.filter((a) => a.launched_by !== principal?.actor),
          }
        : page,
  })
  return { permitted, query }
}

/**
 * Whether this person decides a request, by the one rule every surface follows. The
 * engine's answer (`may_decide`) wins: it also admits the person who launched the session
 * that asks, who holds no approver's permission. An engine that sends none leaves it to the
 * role and the separation of duties: the requester cannot decide their own, and a token
 * has no stable user id.
 */
export function useDecides(): (approval: ApprovalDTO) => boolean {
  const { can, principal } = useAuth()
  return (a) =>
    a.may_decide ??
    (can(APPROVAL_DECIDE) &&
      canDecideOnRequest(a.requested_by, principal?.actor, principal?.kind))
}

/** The count for a page of pending approvals: none for an empty queue (an empty queue asks
 * nothing of anyone), the page's size otherwise, with "+" when there are more. */
export function pendingCount(
  page: { items: readonly unknown[]; has_more?: boolean } | undefined,
): string | undefined {
  if (!page || (page.items.length === 0 && !page.has_more)) return undefined
  return `${page.items.length}${page.has_more ? '+' : ''}`
}
