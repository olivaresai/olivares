// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT EACH TURN CHANGED, and a way back: one row per message the session took,
// newest first, with the files that turn changed. "Rewind" puts the session's folder back
// as it was before that turn, after a confirmation that says how many files it touches,
// and puts the turn's message in the message box to edit and send again; "Undo" puts the
// folder back as the rewind found it. The tool keeps its own conversation: the rewind
// changes files only, and the confirmation says so.
import { useQuery } from '@tanstack/react-query'
import type { TFunction } from 'i18next'
import { ChevronRight, History, Redo2, Undo2 } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { CountBadge } from '@/components/ui/count-badge'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { PathText } from '@/components/ui/path-text'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import type {
  RunCheckpointDTO,
  RunDTO,
  RunRewindDTO,
} from '@/lib/api/sessions/types'
import { RelTimeLabel } from '@/features/shared'
import { useAuth } from '@/lib/auth/context'
import { formatInt } from '@/lib/format'
import { cn } from '@/lib/utils'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import {
  readSessionDraft,
  sessionDraftKey,
  writeSessionDraft,
} from '@/lib/session-drafts'
import './i18n'

/** While the agent works the list follows it; a finished session does not change. */
const WORKING_REFRESH_MS = 5_000

export interface RewindRequest {
  seq: number
  to: 'start' | 'end'
  /** The message to offer again; absent for an undo, and when only part of it is kept. */
  prompt?: string
  /** The tenant the rewind was confirmed in. The privileged hook refuses a
   * resume across tenants; the request names its tenant all the same. */
  tenant: string | null
}

/**
 * The folder put back as it was before a turn (`start`) or as the rewind found it (`end`):
 * one privileged act, and what the folder holds is read again afterwards. Only the Turns
 * list's Rewind and Undo go through it: "Edit from here" puts no folder back, its new
 * session starts from a message's files in a worktree of its own.
 */
export function useRewindRun(
  run: RunDTO,
  onDone: (done: RunRewindDTO, request: RewindRequest) => void,
) {
  const { t } = useTranslation('sessions')
  const { activeTenant } = useAuth()
  const boundary = useAuthBoundary()
  return usePrivilegedMutation<RewindRequest, RunRewindDTO>({
    stepUpAction: 'sessions',
    mutationFn: ({ seq, to, tenant }, authority) =>
      agentOpsApi.rewindRun(run.run_ref, seq, to, { tenant, ...authority }),
    // What the folder holds changed, so the files and the Git status read it again.
    invalidateKeys: [
      agentOpsKeys.runCheckpoints(activeTenant, run.run_ref),
      agentOpsKeys.runChanges(activeTenant, run.run_ref),
      agentOpsKeys.runGit(activeTenant, boundary.epoch, run.run_ref),
    ],
    successMessage: (done) =>
      t(done.to === 'start' ? 'checkpoints.rewound' : 'checkpoints.undone', {
        n: done.files.length,
      }),
    onDone,
  })
}

/** A turn the folder can be rewound to: an older engine lists only those. */
export function hasCheckpoint(turn: RunCheckpointDTO) {
  return (turn.checkpoint ?? 'complete') === 'complete'
}

/** What a turn's row says of its files, or of its checkpoint when it has none yet. */
export function turnFilesNote(
  turn: RunCheckpointDTO,
  t: TFunction<'sessions'>,
): string {
  if (turn.checkpoint === 'delayed') return t('checkpoints.delayed')
  if (turn.checkpoint === 'failed') return t('checkpoints.failed')
  if (turn.files_unreadable) return t('checkpoints.unreadable')
  return t('checkpoints.filesChanged', { n: turn.files.length })
}

export function TurnCheckpoints({ run }: { run: RunDTO }) {
  const { t } = useTranslation('sessions')
  const { activeTenant, principal, can } = useAuth()
  const canWrite = can('sessions:run:write')
  const working = run.state === 'running' || run.state === 'idle'
  const id = useId()
  const [target, setTarget] = useState<RunCheckpointDTO | null>(null)
  // The newest turn when a rewind was made: its end is where Undo puts the folder.
  const [undoSeq, setUndoSeq] = useState<number | null>(null)
  const key = agentOpsKeys.runCheckpoints(activeTenant, run.run_ref)
  const checkpoints = useQuery({
    queryKey: key,
    queryFn: ({ signal }) =>
      agentOpsApi.runCheckpoints(run.run_ref, { signal }),
    refetchInterval: working ? WORKING_REFRESH_MS : false,
  })
  const turns = checkpoints.data?.available ? checkpoints.data.turns : []
  // A rewind closes the newest turn with a checkpoint at the folder as it finds it, so
  // that turn's end is where Undo puts the folder back. While any checkpoint is delayed,
  // the engine refuses every rewind.
  const newest = turns.findLast(hasCheckpoint)?.seq
  const delayed = turns.some((turn) => turn.checkpoint === 'delayed')
  const draftKey = sessionDraftKey(activeTenant, principal, run.run_ref)
  const rewind = useRewindRun(run, (_done, { to, prompt }) => {
    setTarget(null)
    setUndoSeq(to === 'start' ? (newest ?? null) : null)
    // The message goes after what the person already typed, as a quote does.
    if (to === 'start' && prompt) {
      const draft = readSessionDraft(draftKey)
      writeSessionDraft(draftKey, draft ? `${draft}\n\n${prompt}` : prompt)
    }
  })

  if (turns.length === 0) return null
  // Every file this turn or a later one changed is what the rewind touches.
  const touched = target
    ? new Set(
        turns
          .filter((turn) => turn.seq >= target.seq)
          .flatMap((turn) => turn.files.map((f) => f.path)),
      ).size
    : 0

  // THE TURNS AS A TIMELINE, newest first: each the words it was asked, when, what it
  // changed, and Rewind. What a rewind does is said where it is confirmed, not above.
  return (
    <section
      data-testid="turn-checkpoints"
      aria-labelledby={`${id}-title`}
      className="flex min-w-0 flex-col gap-2"
    >
      <div className="flex min-w-0 items-center gap-2">
        <History aria-hidden className="size-4 shrink-0 text-text-3" />
        <h3
          id={`${id}-title`}
          className="flex min-w-0 flex-1 items-center gap-1.5 text-caption font-medium text-text"
        >
          {t('checkpoints.title')}{' '}
          <CountBadge count={formatInt(turns.length)} />
        </h3>
        {undoSeq !== null && canWrite ? (
          <Button
            variant="outline"
            size="sm"
            disabled={rewind.isPending || delayed}
            onClick={() =>
              rewind.mutate({ seq: undoSeq, to: 'end', tenant: activeTenant })
            }
          >
            <Redo2 aria-hidden />
            {t('checkpoints.undo')}
          </Button>
        ) : null}
      </div>
      <ol
        className={cn(
          'relative flex min-w-0 flex-col gap-1.5',
          // The thread of the timeline, behind the turns' marks.
          "before:pointer-events-none before:absolute before:top-3 before:bottom-3 before:start-[7px] before:border-s before:border-line before:content-['']",
        )}
      >
        {[...turns].reverse().map((turn, i) => (
          <li
            key={turn.seq}
            data-testid="turn-checkpoint"
            className="relative flex min-w-0 gap-2.5"
          >
            {/* The turn's mark on the thread: the newest one filled. */}
            <span
              aria-hidden
              className={cn(
                'relative mt-3 size-[15px] shrink-0 rounded-full border-2 border-surface',
                i === 0 ? 'bg-text-2' : 'bg-line-strong',
              )}
            />
            <div className="flex min-w-0 flex-1 flex-col gap-1 rounded-card border border-line bg-surface px-2.5 py-2">
              <div className="flex min-w-0 items-start gap-2">
                <p
                  className="min-w-0 flex-1 truncate text-caption text-text"
                  title={turn.prompt}
                >
                  {turn.prompt.split('\n', 1)[0] || t('checkpoints.noWords')}
                </p>
                {canWrite ? (
                  <Button
                    variant="ghost"
                    size="sm"
                    className="-my-1 shrink-0"
                    disabled={delayed || !hasCheckpoint(turn)}
                    aria-label={t('checkpoints.rewindTurn', { n: turn.seq })}
                    onClick={() => setTarget(turn)}
                  >
                    <Undo2 aria-hidden />
                    {t('checkpoints.rewind')}
                  </Button>
                ) : null}
              </div>
              <p className="flex min-w-0 flex-wrap items-center gap-x-1.5 text-metadata tabular-nums text-text-3">
                <span className="font-medium text-text-2">
                  {t('checkpoints.turn', { n: turn.seq })}
                </span>
                <span aria-hidden>·</span>
                <RelTimeLabel ts={turn.at} />
                <span aria-hidden>·</span>
                <span>
                  {turnFilesNote(turn, t)}
                  {turn.truncated ? '+' : ''}
                </span>
              </p>
              {turn.files.length > 0 ? (
                <details className="group/files">
                  <summary className="flex w-fit cursor-pointer list-none items-center gap-1 rounded-sm text-metadata text-text-2 outline-none hover:text-text focus-ring [&::-webkit-details-marker]:hidden">
                    <ChevronRight
                      aria-hidden
                      className="size-3 transition-transform group-open/files:rotate-90 motion-reduce:transition-none"
                    />
                    {t('checkpoints.showFiles')}
                  </summary>
                  <ul className="mt-1 flex min-w-0 flex-col gap-0.5">
                    {turn.files.map((f) => (
                      <li
                        key={f.path}
                        className="flex min-w-0 items-center gap-2"
                      >
                        <PathText
                          value={f.path}
                          copy={false}
                          className="flex-1"
                        />
                        <span className="shrink-0 text-metadata text-text-3">
                          {t(`checkpoints.status.${f.status}`)}
                        </span>
                      </li>
                    ))}
                  </ul>
                </details>
              ) : null}
            </div>
          </li>
        ))}
      </ol>
      <ConfirmDialog
        open={target !== null}
        onOpenChange={(open) => {
          if (!open) setTarget(null)
        }}
        title={t('checkpoints.confirm.title', { n: target?.seq ?? 0 })}
        description={t('checkpoints.confirm.description', { n: touched })}
        tone="danger"
        confirmLabel={t('checkpoints.confirm.action')}
        pending={rewind.isPending}
        onConfirm={() =>
          target &&
          rewind.mutate({
            seq: target.seq,
            to: 'start',
            prompt: target.clipped ? undefined : target.prompt,
            tenant: activeTenant,
          })
        }
      >
        <p className="text-caption text-muted-foreground">
          {t('checkpoints.confirm.conversation')}
        </p>
      </ConfirmDialog>
    </section>
  )
}
