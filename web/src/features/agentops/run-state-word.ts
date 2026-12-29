// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Which word a run's state is said with: the rule, and the one read it may need.
import { useQuery } from '@tanstack/react-query'
import { isAsleepRun } from '@/features/sessions/provenance'
import { limitLifted } from '@/features/sessions/session-limit-text'
import { useTenantStore } from '@/stores/tenant'
import { useAuth } from '@/lib/auth/context'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type { RunDTO, RunEventDTO } from '@/lib/api/sessions/types'

export type RunWordFacts = Pick<
  RunDTO,
  | 'run_ref'
  | 'state'
  | 'reason'
  | 'exit_code'
  | 'turn_failed'
  | 'limit'
  | 'resume_at'
  | 'resume_approval_ref'
  | 'start_queue'
> &
  Partial<Pick<RunDTO, 'acts_for'>> & {
    /** The engine let the process go to free memory; the next message wakes it. */
    hibernated?: unknown
  }

/**
 * Whether another person launched the run. Its ledger, transcript and output are theirs: the
 * engine answers anyone else 404, an administrator under oversight included (readsContent,
 * modules/sessions/run_oversight_record.go), so the console asks none of them. A run no person
 * launched, and one older than the launcher record, are not another person's.
 */
export function launchedByAnother(
  run: Partial<Pick<RunDTO, 'acts_for'>> | undefined,
  userId: string | undefined,
): boolean {
  const by = run?.acts_for
  return by?.kind === 'user' && !!by.user_id && by.user_id !== userId
}

/** The page of a run's ledger the badge reads: the same read as the detail's Events tab. */
const LEDGER_PAGE = { limit: 200 }

/**
 * The word for a run's state (the regression: Recent work read every finished run as Stopped,
 * which reads as cancelled). Finished is Done; Stopped is a stop a person or a policy
 * asked for.
 *
 * ⛔ THE ROW ALONE CANNOT TELL THEM APART. When the tool ends with exit 0 and no stop was
 *    asked, the engine records the reason "exit 0" (modules/sessions/runtime_bridge.go);
 *    a person's Stop records no reason, so a tool that exits cleanly on it leaves the same
 *    row (r08b-rows.fixture.ts, `olivares session stop`). The run's own ledger can: an
 *    asked stop appends `stopping` after the run last started. Without the ledger such a
 *    run says Ended, which is true of both. Any stop that recorded a reason (the idle
 *    policy, a hand-off, an access change) or exit code is Stopped from the row.
 */
export function runStateWord(
  run: Omit<RunWordFacts, 'run_ref'>,
  ledger?: readonly RunEventDTO[],
): string {
  // A start (a create or a resume) waiting for its turn: the server starts one tool at a
  // time in a tool home and only so many at once (start_queue, modules/sessions/start_admission.go).
  if (run.start_queue) return 'queued'
  // The process is open at rest, so only this says the provider refused the last turn.
  if (run.state === 'idle' && run.turn_failed === true) return 'failed'
  // A limit fails nothing. A run at rest waits for the reset its limit names, and a
  // stopped one for the resume a person scheduled (`resume_at`). A run at a turn works
  // whatever its limit says: the engine clears a limit only when a turn succeeds.
  const limit = run.state === 'idle' ? run.limit : undefined
  if (run.state === 'stopped' && run.resume_approval_ref) {
    return 'waiting_approval'
  }
  if (
    (limit?.resets_at && !limitLifted(limit)) ||
    (run.state === 'stopped' && run.resume_at)
  )
    return 'paused'
  // The engine calls a run that sleeps stopped, which reads as cancelled.
  if (isAsleepRun(run)) return 'asleep'
  if (run.state !== 'stopped' || run.exit_code !== 0 || run.reason !== 'exit 0')
    return String(run.state)
  if (!ledger) return 'ended'
  const last = (match: (e: RunEventDTO) => boolean) =>
    ledger.reduce((seq, e) => (match(e) ? Math.max(seq, e.seq) : seq), -1)
  return last((e) => e.event === 'stopping') >
    last((e) => e.to_state === 'running')
    ? 'stopped'
    : 'done'
}

/**
 * The ledger of a run whose row cannot say whether it finished or was stopped, read only
 * for such a run. It is read again like any other read: a run that is resumed and ends
 * again has a newer ledger. Undefined while unread, refused or longer than one page, and for
 * a run another person launched, whose ledger is theirs.
 */
export function useRunLedger(
  run: RunWordFacts | undefined,
): readonly RunEventDTO[] | undefined {
  const tenant = useTenantStore((s) => s.activeTenant)
  const { principal } = useAuth()
  const unsure =
    !!run &&
    runStateWord(run) === 'ended' &&
    !launchedByAnother(run, principal?.user_id)
  const read = useQuery({
    queryKey: agentOpsKeys.runEvents(tenant, run?.run_ref ?? '', LEDGER_PAGE),
    queryFn: () => agentOpsApi.runEvents(run!.run_ref, LEDGER_PAGE),
    enabled: unsure,
    retry: false,
  })
  return unsure && read.data && !read.data.has_more
    ? read.data.items
    : undefined
}
