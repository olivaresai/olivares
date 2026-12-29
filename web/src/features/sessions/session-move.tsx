// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// "Move to…" on a stopped session: the same session continues on another account of its
// tool (a move), or a new, linked session continues in another tool from a summary the
// person reviews (a handoff). Both are the engine's own routes; this renders them.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useId, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Field } from '@/components/ui/field'
import { Segmented } from '@/components/ui/segmented'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { toast } from '@/components/ui/toaster'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { ToolMark } from '@/features/agentops/tool-mark'
import { currentControlFence } from '@/features/agentops/work-fence'
import {
  profileLabel,
  type ProviderProfileDTO,
  type RunDTO,
} from '@/lib/api/sessions/types'
import { ApiError } from '@/lib/api/errors'
import { busyRetry, busyRetryDelay, isBusyWaiting } from '@/lib/api/query'
import { governanceKeys } from '@/features/governance/api'
import { useAuth } from '@/lib/auth/context'
import { useFailedActionReporter } from '@/lib/hooks/use-privileged-mutation'
import { useKeptForm } from '@/lib/kept-text'
import { toolName } from '@/lib/api/sessions/engine-tools'
import { sessionsKeys } from './api'
import { switchRun, type switchChoice } from './live-switch-api'
import { canMoveSession, isLiveRun } from './provenance'
import { useNavigateToSession } from './session-link-chip'
import './i18n'

const NONE = '__none__'

type Mode = 'move' | 'handoff'

/**
 * Mounted only while it is open (its owner renders it conditionally), so a card that
 * never opens it reads no profiles and no preview. `onClose` is the one way out.
 */
export function MoveSessionDialog({
  run,
  to,
  onClose,
}: {
  run: RunDTO
  /** The choice made in the model's panel, when it needs a new session: only its summary is
   * left to read, and the new session starts on that account, model and effort. */
  to?: { account: ProviderProfileDTO } & NonNullable<
    ReturnType<typeof switchChoice>
  >
  onClose: () => void
}) {
  const { t } = useTranslation('sessions')
  const kept = useKeptForm(`handoff-summary:${run.run_ref}`)
  const { activeTenant, can } = useAuth()
  const boundary = useAuthBoundary()
  const qc = useQueryClient()
  const summaryId = useId()
  const openSession = useNavigateToSession()
  // The run was stopped by this dialog's own move, whatever the move then did.
  const stopped = useRef(false)
  // Only a Claude Code session moves between accounts; every tool a handoff reads is
  // handed off.
  const movable = !to && canMoveSession(run)
  const [mode, setMode] = useState<Mode>(movable ? 'move' : 'handoff')
  const [chosen, setChosen] = useState(to?.account.profile_ref ?? NONE)
  // The person's edit of the generated text; null means they left it as generated.
  const [edited, setEdited] = useState<string | null>(null)
  // A handoff that started but whose first message is not certainly there: the dialog
  // stays, with the text, rather than the person's reviewed words disappearing.
  // What both ways to a new session answer: the session, and what became of its first turn.
  const [result, setResult] = useState<{
    run_ref: string
    summary_state: string
    first_turn?: string
  } | null>(null)

  const canListProfiles = can('sessions:profile:read')
  const profilesQuery = useQuery({
    queryKey: agentOpsKeys.profiles(activeTenant, boundary.epoch, {
      state: 'active',
    }),
    queryFn: ({ signal }) =>
      agentOpsApi.listProfiles({ state: 'active', limit: 200 }, { signal }),
    enabled: canListProfiles && !to,
  })
  const choices = useMemo(
    () =>
      (profilesQuery.data?.items ?? []).filter(
        (p) =>
          p.state === 'active' &&
          p.local_environment &&
          p.operable &&
          p.profile_ref !== run.provider_profile_ref &&
          (mode === 'handoff' || p.driver === run.provider_driver),
      ),
    [profilesQuery.data, run.provider_profile_ref, run.provider_driver, mode],
  )
  const profile = to?.account ?? choices.find((p) => p.profile_ref === chosen)

  const previewQuery = useQuery({
    // Under the boundary scope the auth boundary clears, so a conversation summary
    // never outlives the principal or credential that read it.
    queryKey: [
      ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
      'handoff-preview',
      run.run_ref,
    ],
    queryFn: ({ signal }) =>
      agentOpsApi.handoffPreview(run.run_ref, { signal }),
    enabled: mode === 'handoff',
    staleTime: 0,
    // A tool home a session's start keeps busy is read again after the engine's Retry-After.
    retry: busyRetry,
    retryDelay: busyRetryDelay,
  })
  const generated = previewQuery.data?.summary ?? ''
  const summary = edited ?? generated

  // The person's text stays kept until it was used: closing the form is not using it.
  const done = () => {
    kept.forget()
    leave()
  }
  const leave = () => {
    onClose()
    // A change made in the session goes on in the new one, whatever became of its first turn.
    if (to && result) openSession(`run:${result.run_ref}`)
    // After the close, so the preview query is already inactive and is not refetched.
    void qc.invalidateQueries({ queryKey: agentOpsKeys.all(activeTenant) })
    void qc.invalidateQueries({ queryKey: sessionsKeys.all(activeTenant) })
  }
  const onErr = (err: unknown) =>
    toast.error(err instanceof ApiError ? err.message : t('move.failed'))
  const report = useFailedActionReporter('sessions')

  const move = useMutation({
    // A session that is still running (one a limit stopped answering) is stopped first:
    // the engine moves only a stopped session.
    // `tenant` is the one the move was confirmed in: the stop and the move go
    // there.
    mutationFn: async (tenant: string | null) => {
      if (isLiveRun(run)) {
        await agentOpsApi.stop(
          run.run_ref,
          await currentControlFence(run, { tenant }),
          { tenant },
        )
        void qc.invalidateQueries({
          queryKey: governanceKeys.approvals(activeTenant),
        })
        stopped.current = true
      }
      return agentOpsApi.move(run.run_ref, chosen, { tenant })
    },
    onSuccess: () => {
      toast.success(
        t('move.moved', { name: profile ? profileLabel(profile) : '' }),
      )
      done()
    },
    onError: (err) => {
      if (!stopped.current) return onErr(err)
      // The session is stopped now: refresh, so a retry moves it without stopping again.
      toast.error(t('move.stoppedNotMoved'))
      void qc.invalidateQueries({ queryKey: agentOpsKeys.all(activeTenant) })
      void qc.invalidateQueries({ queryKey: sessionsKeys.all(activeTenant) })
    },
  })
  const handoff = useMutation({
    // The text on screen at the press is what is sent, also after the extra check: the engine
    // would regenerate it otherwise, and a person who read one version would start from another.
    mutationFn: async ({
      tenant,
      summary,
    }: {
      tenant: string | null
      summary: string
    }) => {
      if (!to)
        return agentOpsApi.handoff(
          run.run_ref,
          { provider_profile_ref: chosen, summary },
          { tenant },
        )
      const { account: _account, ...change } = to
      const { handoff } = await switchRun(
        run.run_ref,
        {
          ...change,
          summary,
          work_lease_fence: await currentControlFence(run, { tenant }),
        },
        { tenant },
      )
      // The engine answers a change that needs a new session with that session.
      if (!handoff) throw new Error('no new session in the answer')
      return handoff
    },
    onSuccess: (started) => {
      void qc.invalidateQueries({
        queryKey: governanceKeys.approvals(activeTenant),
      })
      if (started.summary_state === 'delivered') {
        toast.success(t('move.started'))
        if (to) openSession(`run:${started.run_ref}`)
        done()
        return
      }
      setResult(started)
      void qc.invalidateQueries({ queryKey: agentOpsKeys.all(activeTenant) })
      void qc.invalidateQueries({ queryKey: sessionsKeys.all(activeTenant) })
    },
    // A session that is given secrets can ask the person for the administrative step-up:
    // offer the ceremony, and hand off after it.
    onError: (err, pressed) => {
      if (err instanceof ApiError && err.isStepUpRequired)
        report(err, () => handoff.mutate(pressed))
      else onErr(err)
    },
  })

  const pending = move.isPending || handoff.isPending

  if (result) {
    const message =
      result.summary_state === 'unknown'
        ? t('move.stateUnknown')
        : result.summary_state === 'waits_for_approval'
          ? t('move.stateWaits')
          : t('move.stateNotDelivered')
    return (
      <ConfirmDialog
        open
        onOpenChange={(o) => !o && done()}
        title={t('move.title')}
        description={message}
        confirmLabel={t('move.close')}
        cancelLabel={t('move.close')}
        hideAuditNotice
        onConfirm={done}
      >
        <Field label={t('move.firstTurn')} htmlFor={summaryId}>
          <Textarea
            id={summaryId}
            rows={9}
            readOnly
            value={result.first_turn ?? summary}
          />
        </Field>
      </ConfirmDialog>
    )
  }

  const profilesProblem = to
    ? null
    : !canListProfiles
      ? t('move.profilesDenied')
      : profilesQuery.isError
        ? t('move.profilesFailed')
        : null
  const summaryEmpty = mode === 'handoff' && summary.trim() === ''
  const previewReady =
    mode !== 'handoff' || (!previewQuery.isPending && !previewQuery.isError)

  return (
    <ConfirmDialog
      open
      onOpenChange={(o) => !o && !pending && leave()}
      title={t('move.title')}
      description={
        mode === 'move'
          ? t('move.moveHint') +
            (isLiveRun(run) ? ' ' + t('move.stopsFirst') : '')
          : t('move.handoffHint') +
            (isLiveRun(run) ? ' ' + t('move.handoffStopsFirst') : '')
      }
      confirmLabel={
        mode === 'move' ? t('move.confirmMove') : t('move.confirmHandoff')
      }
      confirmDisabled={
        chosen === NONE ||
        profile === undefined ||
        !previewReady ||
        summaryEmpty
      }
      pending={pending}
      onConfirm={() =>
        mode === 'move'
          ? move.mutate(activeTenant)
          : handoff.mutate({ tenant: activeTenant, summary })
      }
    >
      <div className="flex flex-col gap-3">
        {movable && (
          <Segmented<Mode>
            aria-label={t('move.mode')}
            value={mode}
            onValueChange={(next) => {
              if (pending) return
              setMode(next)
              setChosen(NONE)
            }}
            options={[
              { value: 'move', label: t('move.modeMove') },
              { value: 'handoff', label: t('move.modeHandoff') },
            ]}
          />
        )}
        {to ? (
          <p className="flex items-center gap-1.5 text-body-s">
            <ToolMark driver={to.account.driver} />
            {toolName(to.account.driver)} · {profileLabel(to.account)}
          </p>
        ) : (
          <Field label={t('move.target')}>
            <Select
              value={chosen}
              disabled={pending}
              onValueChange={(v) => {
                if (choices.some((p) => p.profile_ref === v)) setChosen(v)
              }}
            >
              <SelectTrigger aria-label={t('move.target')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={NONE} disabled>
                  {profilesQuery.isPending && canListProfiles
                    ? t('move.loading')
                    : choices.length === 0
                      ? t('move.noTargets')
                      : t('move.pick')}
                </SelectItem>
                {choices.map((p) => (
                  <SelectItem
                    key={p.profile_ref}
                    value={p.profile_ref}
                    title={p.profile_ref}
                  >
                    {profileLabel(p)} · {p.driver}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        )}
        {profilesProblem && (
          <p role="alert" className="text-caption text-danger">
            {profilesProblem}
          </p>
        )}
        {mode === 'handoff' && (
          <Field label={t('move.summary')} htmlFor={summaryId}>
            <Textarea
              kept={kept.field('summary')}
              id={summaryId}
              rows={9}
              value={summary}
              disabled={previewQuery.isPending || pending}
              onChange={(e) => setEdited(e.target.value)}
              placeholder={
                isBusyWaiting(previewQuery)
                  ? t('move.waiting')
                  : previewQuery.isPending
                    ? t('move.loading')
                    : undefined
              }
            />
          </Field>
        )}
        {mode === 'handoff' && previewQuery.isError && (
          <p role="alert" className="text-caption text-danger">
            {previewQuery.error instanceof ApiError
              ? previewQuery.error.message
              : t('move.failed')}
          </p>
        )}
        {mode === 'handoff' && previewQuery.data && (
          <p className="text-caption text-muted-foreground">
            {t('move.transcript', {
              turns: previewQuery.data.turns,
              bytes: previewQuery.data.transcript_bytes,
            })}
          </p>
        )}
      </div>
    </ConfirmDialog>
  )
}
