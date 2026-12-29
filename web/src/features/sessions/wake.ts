// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A SESSION THAT SLEEPS WAKES WITH THE NEXT MESSAGE. The engine takes the message on the same
// route as any other, starts the tool again on the same conversation and hands it over. When
// that start needs a person's approval it keeps the message in the session's own queue and
// says so in its answer, which this file reads.
import { http, type TenantRequestOptions } from '@/lib/api/client'
import type { RunDTO } from '@/lib/api/sessions/types'

/**
 * What became of a message: `taken` by the session, `woke` it first, `waits` in its queue for
 * the approval that wakes it, or `lost`: the engine neither took nor kept it, so the words go
 * back to the person. An engine that does not say is read as having taken it.
 */
export function messageOutcome(
  answer: { accepted: boolean } | undefined,
): 'taken' | 'woke' | 'waits' | 'lost' {
  const said = answer as
    | { accepted: boolean; woke?: boolean; waking?: boolean; stashed?: boolean }
    | undefined
  if (said?.accepted === false)
    return said.waking && said.stashed ? 'waits' : 'lost'
  return said?.woke ? 'woke' : 'taken'
}

/** Goes on with a session whose approval a restart closed, and has its tool ask for it again:
 * the call it waited on never ran, and it runs only if a person approves the new request. */
export const askApprovalAgain = (
  runRef: string,
  request: TenantRequestOptions,
) =>
  http.post<RunDTO>(
    `/v1/m/sessions/runs/${encodeURIComponent(runRef)}/resume`,
    { continue_cut_approval: true },
    request,
  )
