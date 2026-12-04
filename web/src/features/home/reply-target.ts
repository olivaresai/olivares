// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHICH RUN A NEEDS YOU ROW CAN BE ANSWERED THROUGH. A row is one session, named by the
// address it opens (`?session=`); the run behind it is the one whose reference, live row
// or tool session that address names. Only a live run that Olivares drives on this node
// takes a message: one on another node, one held for its launch approval (the approval
// is the answer it waits for) and an observed session Olivares did not start have none,
// and their row offers no Reply.
import type { RailRow } from '@/components/layout/session-rail-model'
import type { RunDTO } from '@/lib/api/sessions/types'
import { isLiveRun } from '@/features/sessions/provenance'
import { SESSION_PARAM } from '@/features/sessions/session-address'

export function replyRun(
  row: RailRow,
  runs: readonly RunDTO[] | undefined,
): RunDTO | undefined {
  const address = row.search[SESSION_PARAM]
  if (row.kind !== 'session' || !address || !runs) return undefined
  const run = runs.find(
    (r) =>
      address === `run:${r.run_ref}` ||
      (!!r.live_ref && address === `live:${r.live_ref}`) ||
      (!!r.claude_session_id && address === `sess:${r.claude_session_id}`),
  )
  const takesAMessage =
    !!run && isLiveRun(run) && run.state !== 'waiting_approval' && !run.run_on
  return takesAMessage ? run : undefined
}
