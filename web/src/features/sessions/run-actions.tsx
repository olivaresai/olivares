// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A session's lifecycle actions (interrupt the turn, stop, resume, clean up, delete), shared
// by the session card, the session's sheet and the menu of its page, and driven by the same
// capability model the card shows. Delete's question is shared with a session row's menu too.
import { useMutation, useQueryClient } from '@tanstack/react-query'
import {
  ArrowRightLeft,
  CirclePause,
  Disc3,
  Play,
  Power,
  Square,
  Trash2,
} from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { DropdownMenuItem } from '@/components/ui/dropdown-menu'
import { toast } from '@/components/ui/toaster'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { DiscardWorktreeOption } from '@/features/agentops/discard-worktree-option'
import { useDiscardedQueueNotice } from '@/features/agentops/run-queue'
import { useTurnInterrupt } from '@/features/agentops/turn-interrupt'
import type { RunDTO } from '@/lib/api/sessions/types'
import { currentControlFence } from '@/features/agentops/work-fence'
import { useClientSettings } from '@/features/settings/preferences'
import { ApiError } from '@/lib/api/errors'
import { governanceKeys } from '@/features/governance/api'
import { useAuth } from '@/lib/auth/context'
import { useFailedActionReporter } from '@/lib/hooks/use-privileged-mutation'
import { sessionsKeys } from './api'
import {
  canHandoffSession,
  isAsleepRun,
  startsAgain,
  type Capability,
} from './provenance'
import { DisabledTip, IconTip } from './icon-tip'
import { MoveSessionDialog } from './session-move'
import { askApprovalAgain } from './wake'
import './i18n'

/**
 * The thread's Stop: it stops the turn in progress and keeps the session, so the next
 * message just sends. Ending the session is a different control. A disabled one keeps its
 * reason reachable by keyboard: the
 * button cannot take focus, so a focusable span around it carries the tooltip.
 */
function InterruptIcon({
  label,
  hint,
  fenceUnavailable,
  disabled,
  onClick,
}: {
  label: string
  hint: string
  fenceUnavailable: string | null
  disabled: boolean
  onClick: () => void
}) {
  const button = (
    <Button
      variant="ghost"
      size="icon"
      aria-label={label}
      onClick={onClick}
      disabled={disabled}
    >
      <Square />
    </Button>
  )
  if (disabled)
    return (
      <DisabledTip reason={`${label}. ${fenceUnavailable ?? hint}`}>
        {button}
      </DisabledTip>
    )
  return <IconTip label={`${label}. ${hint}`}>{button}</IconTip>
}

/**
 * What a person may do with a session's process, for every form that offers it: End session,
 * asked first while their setting says so, Resume, Wake or Start again, and Move to. `dialogs` is
 * drawn by the caller where it stays mounted, never inside a menu that closes under it.
 */
function useLifecycle(
  run: RunDTO | undefined,
  caps: readonly Capability[],
  only?: readonly Capability['id'][],
  /** Where the keyboard goes when a question asked from a menu closes. */
  onCloseAutoFocus?: (e: Event) => void,
) {
  const { t } = useTranslation('sessions')
  const { t: tSettings } = useTranslation('settings')
  const { activeTenant } = useAuth()
  const qc = useQueryClient()
  const confirmStop = useClientSettings((s) => s.confirmStop)
  const [askStop, setAskStop] = useState(false)
  // "Move to…": the same session on another account of its tool, or a linked session
  // in another tool. Offered where Resume is, for a session that has a conversation.
  const [moveOpen, setMoveOpen] = useState(false)

  const invalidate = (tenant: string | null) => {
    void qc.invalidateQueries({ queryKey: agentOpsKeys.all(tenant) })
    void qc.invalidateQueries({ queryKey: sessionsKeys.all(tenant) })
  }
  const onErr = (err: unknown) =>
    toast.error(err instanceof ApiError ? err.message : t('card.actionFailed'))
  const report = useFailedActionReporter('sessions')

  // Each control's variable is the tenant it was pressed in: a control paused
  // offline and resumed after a tenant switch still acts there.
  const stop = useMutation({
    mutationFn: async (tenant: string | null) =>
      agentOpsApi.stop(
        run?.run_ref as string,
        run ? await currentControlFence(run, { tenant }) : undefined,
        { tenant },
      ),
    onSuccess: (_data, tenant) => {
      setAskStop(false)
      void qc.invalidateQueries({
        queryKey: governanceKeys.approvals(tenant),
      })
      invalidate(tenant)
    },
    onError: onErr,
  })
  const resume = useMutation({
    mutationFn: (tenant: string | null) =>
      agentOpsApi.resume(run?.run_ref as string, undefined, { tenant }),
    onSuccess: (_data, tenant) => invalidate(tenant),
    // A session that holds secrets can ask the person for the administrative step-up:
    // offer the ceremony, and resume after it.
    onError: (err, tenant) => {
      if (err instanceof ApiError && err.isStepUpRequired)
        report(err, () => resume.mutate(tenant))
      else onErr(err)
    },
  })

  const allow = (id: Capability['id']) =>
    (!only || only.includes(id)) && caps.some((c) => c.id === id && c.available)
  // A Stop question whose session stopped meanwhile is dropped, so it cannot come back
  // by itself the next time Stop is offered.
  if (askStop && !allow('stop')) setAskStop(false)
  const again = !!run && startsAgain(run)
  const movable =
    !!run &&
    (allow('resume') || allow('stop')) &&
    !again &&
    canHandoffSession(run)

  return {
    allow,
    invalidate,
    onErr,
    stopping: stop.isPending,
    end: () => (confirmStop ? setAskStop(true) : stop.mutate(activeTenant)),
    resuming: resume.isPending,
    resume: () => resume.mutate(activeTenant),
    // Asleep first: its conversation is kept, so nothing starts again.
    resumeLabel:
      run && isAsleepRun(run)
        ? t('sleep.wake')
        : again
          ? t('card.actions.startAgain')
          : t('card.actions.resume'),
    movable,
    move: () => setMoveOpen(true),
    dialogs: (
      <>
        {/* ONE STOP QUESTION FOR EVERY FORM: the header's menu, the sheet's icon and the
            card's labelled button all ask first while the person's Stop setting says so. */}
        <ConfirmDialog
          open={askStop}
          onOpenChange={(o) => !o && setAskStop(false)}
          title={tSettings('stopConfirm.title')}
          description={tSettings('stopConfirm.description')}
          confirmLabel={tSettings('stopConfirm.confirm')}
          pending={stop.isPending}
          onConfirm={() => stop.mutate(activeTenant)}
          onCloseAutoFocus={onCloseAutoFocus}
        />
        {/* Mounted only while open: it reads profiles and the handoff preview, and a
            card that never opens it must not pay for either. */}
        {run && movable && moveOpen ? (
          <MoveSessionDialog
            key={run.run_ref}
            run={run}
            onClose={() => setMoveOpen(false)}
          />
        ) : null}
      </>
    ),
  }
}

/**
 * The thread's menu items for the session's process, in words: Stop this turn where the page
 * has no composer to stop it from, Resume or Start again, Move to, and End session.
 */
export function useRunMenu(
  run: RunDTO | undefined,
  caps: readonly Capability[],
  {
    stopsTurn,
    onCloseAutoFocus,
  }: { stopsTurn: boolean; onCloseAutoFocus?: (e: Event) => void },
): { items: ReactNode; dialogs: ReactNode } {
  const { t } = useTranslation('sessions')
  const { t: tOps } = useTranslation('agentops')
  const turn = useTurnInterrupt(run)
  const life = useLifecycle(run, caps, undefined, onCloseAutoFocus)
  if (!run) return { items: null, dialogs: null }
  const stopTurn = stopsTurn && life.allow('interrupt') && turn.offered
  const items = [
    stopTurn ? (
      <DropdownMenuItem
        key="interrupt"
        disabled={!turn.allowed || turn.pending}
        title={
          turn.fenceUnavailable
            ? tOps('live.interruptFenceUnavailable')
            : tOps('live.interruptHint')
        }
        onSelect={turn.interrupt}
      >
        <Square />
        {t('card.actions.stop')}
      </DropdownMenuItem>
    ) : null,
    life.allow('resume') ? (
      <DropdownMenuItem
        key="resume"
        disabled={life.resuming}
        onSelect={life.resume}
      >
        <Play />
        {life.resumeLabel}
      </DropdownMenuItem>
    ) : null,
    life.movable ? (
      <DropdownMenuItem key="move" onSelect={life.move}>
        <ArrowRightLeft />
        {t('move.open')}
      </DropdownMenuItem>
    ) : null,
    life.allow('stop') ? (
      <DropdownMenuItem
        key="end"
        variant="destructive"
        disabled={life.stopping}
        onSelect={life.end}
      >
        <Power />
        {t('card.actions.end')}
      </DropdownMenuItem>
    ) : null,
  ].filter(Boolean)
  return {
    items: items.length > 0 ? items : null,
    dialogs: life.dialogs,
  }
}

/** The one next step of a session at rest, beside its notice or on its row: Resume, Wake, or
 * Start again. */
export function ResumeButton({
  run,
  caps,
}: {
  run: RunDTO
  caps: readonly Capability[]
}) {
  const life = useLifecycle(run, caps, ['resume'])
  return life.allow('resume') ? (
    <Button
      variant="secondary"
      size="sm"
      onClick={(e) => {
        // On a row, going on with the session is not opening it.
        e.stopPropagation()
        life.resume()
      }}
      disabled={life.resuming}
    >
      <Play />
      {life.resumeLabel}
    </Button>
  ) : null
}

/** The one next step of a session whose approval request a restart closed: it goes on and its
 * tool asks again. Nothing is approved here; the new request waits for a person as any other. */
export function AskAgainButton({
  run,
  caps,
}: {
  run: RunDTO
  caps: readonly Capability[]
}) {
  const { t } = useTranslation('sessions')
  const { activeTenant } = useAuth()
  const qc = useQueryClient()
  const ask = useMutation({
    mutationFn: (tenant: string | null) =>
      askApprovalAgain(run.run_ref, { tenant }),
    onError: (err: unknown) =>
      toast.error(
        err instanceof ApiError ? err.message : t('card.actionFailed'),
      ),
    // A start that itself needs an approval is refused here and shows on the run.
    onSettled: (_data, _err, tenant) => {
      void qc.invalidateQueries({ queryKey: agentOpsKeys.all(tenant) })
      void qc.invalidateQueries({ queryKey: sessionsKeys.all(tenant) })
      void qc.invalidateQueries({
        queryKey: governanceKeys.approvals(tenant),
      })
    },
  })
  if (!caps.some((c) => (c.id === 'resume' || c.id === 'drive') && c.available))
    return null
  return (
    <Button
      variant="secondary"
      size="sm"
      onClick={() => ask.mutate(activeTenant)}
      disabled={ask.isPending}
    >
      <Play />
      {t('card.actions.askAgain')}
    </Button>
  )
}

/** The real lifecycle controls, driven by the SAME capability model shown above, so a
 * button can never appear that the block just said was unavailable. */
export function RunActions({
  run,
  caps,
  onClose,
  only,
  compact = false,
}: {
  run?: RunDTO
  caps: Capability[]
  onClose: () => void
  /** Limit to these actions (the session sheet shows Interrupt, Stop and Resume). */
  only?: readonly Capability['id'][]
  /**
   * The session sheet's form, which has no composer: Interrupt and Stop as icon buttons (a
   * name and a hover each, Stop in the danger tone, asking first when the person's Stop
   * setting says so), Resume as the one labelled button. The session card keeps the labelled
   * buttons, and a session's page has them in its menu (`useRunMenu`).
   */
  compact?: boolean
}) {
  const { t } = useTranslation('sessions')
  const { t: tOps } = useTranslation('agentops')
  const { activeTenant } = useAuth()
  const turn = useTurnInterrupt(run)
  const noticeDiscarded = useDiscardedQueueNotice()
  const life = useLifecycle(run, caps, only)
  const { allow } = life
  const [confirm, setConfirm] = useState<null | 'cleanup' | 'delete'>(null)
  // The person's confirmation to discard the session's git worktree and branch with
  // unmerged or uncommitted work; asked only of a session that has one.
  const [discardWorktree, setDiscardWorktree] = useState(false)
  const closeConfirm = () => {
    setConfirm(null)
    setDiscardWorktree(false)
  }
  const cleanup = useMutation({
    mutationFn: (tenant: string | null) =>
      agentOpsApi.cleanup(run?.run_ref as string, discardWorktree, {
        tenant,
      }),
    onSuccess: (released, tenant) => {
      noticeDiscarded(released.discarded_queue)
      closeConfirm()
      life.invalidate(tenant)
    },
    onError: life.onErr,
  })

  if (!run) return null
  if (
    !allow('interrupt') &&
    !allow('stop') &&
    !allow('resume') &&
    !allow('cleanup') &&
    !allow('delete')
  )
    return null

  if (compact)
    return (
      <div className="flex items-center gap-0.5" data-slot="thread-actions">
        {allow('interrupt') && turn.offered && (
          <InterruptIcon
            label={t('card.actions.stop')}
            hint={tOps('live.interruptHint')}
            fenceUnavailable={
              turn.fenceUnavailable
                ? tOps('live.interruptFenceUnavailable')
                : null
            }
            disabled={!turn.allowed || turn.pending}
            onClick={turn.interrupt}
          />
        )}
        {allow('stop') && (
          <IconTip label={t('card.actions.end')}>
            {/* ENDING THE SESSION IS QUIET UNTIL IT IS MEANT: a ghost icon whose glyph is the
                danger tone, tinted on hover, named for what it does. The visible Stop above
                only stops the turn. The loud, filled version belongs to the confirm. */}
            <Button
              variant="ghost"
              size="icon"
              aria-label={t('card.actions.end')}
              className="text-bad hover:bg-bad-soft hover:text-bad"
              onClick={life.end}
              disabled={life.stopping}
            >
              <Power />
            </Button>
          </IconTip>
        )}
        {allow('resume') && (
          <Button
            variant="secondary"
            size="sm"
            onClick={life.resume}
            disabled={life.resuming}
          >
            <Play />
            {life.resumeLabel}
          </Button>
        )}
        {life.movable && (
          <IconTip label={t('move.open')}>
            <Button
              variant="ghost"
              size="icon"
              aria-label={t('move.open')}
              onClick={life.move}
            >
              <ArrowRightLeft />
            </Button>
          </IconTip>
        )}
        {life.dialogs}
      </div>
    )

  return (
    <div className="flex flex-wrap items-center gap-2">
      {allow('interrupt') && turn.offered && (
        <Button
          variant="secondary"
          size="sm"
          title={
            turn.fenceUnavailable
              ? tOps('live.interruptFenceUnavailable')
              : tOps('live.interruptHint')
          }
          onClick={turn.interrupt}
          disabled={!turn.allowed || turn.pending}
        >
          <CirclePause className="size-3.5" />
          {tOps('live.interrupt')}
        </Button>
      )}
      {allow('stop') && (
        <Button
          variant="secondary"
          size="sm"
          onClick={life.end}
          disabled={life.stopping}
        >
          <Power className="size-3.5" />
          {t('card.actions.end')}
        </Button>
      )}
      {allow('resume') && (
        <Button
          variant="secondary"
          size="sm"
          onClick={life.resume}
          disabled={life.resuming}
        >
          <Play className="size-3.5" />
          {life.resumeLabel}
        </Button>
      )}
      {life.movable && (
        <Button variant="secondary" size="sm" onClick={life.move}>
          <ArrowRightLeft className="size-3.5" />
          {t('move.open')}
        </Button>
      )}
      {allow('cleanup') && (
        <Button
          variant="secondary"
          size="sm"
          onClick={() => setConfirm('cleanup')}
        >
          <Disc3 className="size-3.5" />
          {t('card.actions.cleanup')}
        </Button>
      )}
      {allow('delete') && (
        <Button
          variant="destructive"
          size="sm"
          onClick={() => setConfirm('delete')}
        >
          <Trash2 className="size-3.5" />
          {t('card.actions.delete')}
        </Button>
      )}
      {life.dialogs}
      <ConfirmDialog
        open={confirm === 'cleanup'}
        onOpenChange={(o) => !o && closeConfirm()}
        title={t('card.actions.cleanup')}
        description={t('card.actions.cleanupHint')}
        confirmLabel={t('card.actions.cleanup')}
        pending={cleanup.isPending}
        onConfirm={() => cleanup.mutate(activeTenant)}
      >
        {run.worktree_branch && run.state !== 'cleaned' && (
          <DiscardWorktreeOption
            branch={run.worktree_branch}
            checked={discardWorktree}
            onCheckedChange={setDiscardWorktree}
          />
        )}
      </ConfirmDialog>
      <DeleteRunDialog
        // A cleanup made for one run says nothing about the next one the card shows.
        key={run.run_ref}
        run={run}
        open={confirm === 'delete'}
        onOpenChange={(o) => !o && closeConfirm()}
        onDeleted={onClose}
      />
    </div>
  )
}

/**
 * Delete, asked first: the session card's button and a session row's menu. A
 * stopped or failed session is cleaned up first: the server deletes only a cleaned
 * record, and "Delete" is one action for the person asking.
 */
export function DeleteRunDialog({
  run,
  open,
  onOpenChange,
  onDeleted,
  onCloseAutoFocus,
}: {
  run: RunDTO
  open: boolean
  onOpenChange: (open: boolean) => void
  onDeleted?: () => void
  /** Where focus goes on close, for a dialog opened from a menu (no trigger). */
  onCloseAutoFocus?: (e: Event) => void
}) {
  const { t } = useTranslation('sessions')
  const { activeTenant } = useAuth()
  const qc = useQueryClient()
  // The person's confirmation to discard the session's git worktree and branch with
  // unmerged or uncommitted work; asked only of a session that has one.
  const [discardWorktree, setDiscardWorktree] = useState(false)
  // Released is the run's state NOW, or a cleanup this dialog already made: the card keeps
  // the dialog mounted while the run changes under it, and a retry after a cleanup that
  // went through must not clean up again (refused: state=cleaned).
  const [cleanedHere, setCleanedHere] = useState(false)
  const noticeDiscarded = useDiscardedQueueNotice()
  const cleaned = run.state === 'cleaned' || cleanedHere
  const close = () => {
    setDiscardWorktree(false)
    onOpenChange(false)
  }
  // The lists refreshed are those of the tenant Delete was confirmed in, not
  // the one on screen when it settles.
  const invalidate = (tenant: string | null) => {
    void qc.invalidateQueries({ queryKey: agentOpsKeys.all(tenant) })
    void qc.invalidateQueries({ queryKey: sessionsKeys.all(tenant) })
  }
  const del = useMutation({
    // The tenant Delete was confirmed in: the release and the delete both go
    // there.
    mutationFn: async (tenant: string | null) => {
      if (!cleaned) {
        const released = await agentOpsApi.cleanup(
          run.run_ref,
          discardWorktree,
          { tenant },
        )
        setCleanedHere(true)
        noticeDiscarded(released.discarded_queue)
      }
      return agentOpsApi.deleteRun(run.run_ref, { tenant })
    },
    onSuccess: (_, tenant) => {
      close()
      invalidate(tenant)
      onDeleted?.()
    },
    onError: (err: unknown, tenant) => {
      // Released but not deleted is a state of its own: the lists must show it.
      invalidate(tenant)
      toast.error(
        err instanceof ApiError ? err.message : t('card.actionFailed'),
      )
    },
  })
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      tone="danger"
      title={t('card.actions.delete')}
      description={t('card.actions.deleteHint')}
      confirmLabel={t('card.actions.delete')}
      pending={del.isPending}
      onConfirm={() => del.mutate(activeTenant)}
      onCloseAutoFocus={onCloseAutoFocus}
    >
      {run.worktree_branch && !cleaned && (
        <DiscardWorktreeOption
          branch={run.worktree_branch}
          checked={discardWorktree}
          onCheckedChange={setDiscardWorktree}
        />
      )}
    </ConfirmDialog>
  )
}
