// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// SSE-connected job progress display for backup and restore operations. Subscribes
// to the engine's job stream and renders the phase, a progress bar, and the status
// badge. LiveDot shows the honest connection state. The web adds no logic — the
// engine owns progress computation (ARCHITECTURE.md SS8).
import { useQueryClient } from '@tanstack/react-query'
import { useCallback, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge, type BadgeVariant } from '@/components/ui/badge'
import { withInlineCommands } from '@/components/ui/inline-commands'
import { useLiveStream } from '@/features/shared/sse'
import { LiveDot } from '@/features/shared/live-dot'
import { drApi, drKeys } from './api'
import type { DRJob } from './types'

const STATUS_VARIANT: Record<string, BadgeVariant> = {
  running: 'neutral',
  completed: 'success',
  failed: 'danger',
}

const TERMINAL = new Set(['completed', 'failed'])

/** The variable and the file that leave the administrator's own content out of every backup. */
const LEAVE_OUT_VARIABLE = 'OLIVARES_DR_LEAVE_OUT'
const SERVER_ENVIRONMENT_FILE = '/etc/olivares/olivares.env'

/**
 * What a backup that failed with `unknown_content` does not carry, each path, and what to do:
 * the same answer `olivares dr backup` gives with exit 7.
 */
export function UnknownContentNotice({ paths }: { paths: string[] }) {
  const { t } = useTranslation('backups')
  const names = paths.map((p) => p.split('/').filter(Boolean).pop() ?? p)
  return (
    <div className="flex flex-col gap-1 text-body text-warning" role="alert">
      <p>{t('job.unknownContent')}</p>
      <ul className="list-disc pl-5 font-mono text-mono break-all">
        {paths.map((p) => (
          <li key={p}>{p}</li>
        ))}
      </ul>
      <p>
        {withInlineCommands(
          t('job.unknownContentRemedy', {
            variable: LEAVE_OUT_VARIABLE,
            value: names.join(','),
            file: SERVER_ENVIRONMENT_FILE,
          }),
          'code',
        )}
      </p>
    </div>
  )
}

export interface JobProgressProps {
  jobId: string
  /** Called once when the job reaches a terminal state (completed or failed). */
  onFinished?: (job: DRJob) => void
}

export function JobProgress({ jobId, onFinished }: JobProgressProps) {
  const { t } = useTranslation('backups')
  const queryClient = useQueryClient()
  const [job, setJob] = useState<DRJob | null>(null)
  const finishedJob = useRef<string | null>(null)

  const onSnapshot = useCallback(
    (snapshot: DRJob) => {
      setJob(snapshot)
      if (
        TERMINAL.has(snapshot.status) &&
        finishedJob.current !== snapshot.id
      ) {
        finishedJob.current = snapshot.id
        // Acceptance precedes the snapshot. Refresh when the operation ends,
        // once per job even if the SSE connection replays its terminal state.
        for (const queryKey of [
          drKeys.backups(),
          drKeys.jobs(),
          drKeys.pending(),
        ]) {
          void queryClient.invalidateQueries({ queryKey })
        }
        onFinished?.(snapshot)
      }
    },
    [onFinished, queryClient],
  )

  const { status: streamStatus } = useLiveStream<DRJob>({
    path: drApi.jobStreamPath(jobId),
    onSnapshot,
    events: ['job'],
    enabled: !!jobId,
  })

  const progress = job?.progress ?? 0
  const jobStatus = job?.status ?? 'running'
  const phase = job?.phase
    ? t(`job.phases.${job.phase}`, {
        defaultValue: t(`job.status.${jobStatus}`),
      })
    : t('job.initializing')

  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center justify-between">
        <span className="text-body font-medium">{phase}</span>
        <div className="flex items-center gap-2">
          <Badge variant={STATUS_VARIANT[jobStatus] ?? 'neutral'}>
            {t(`job.status.${jobStatus}`)}
          </Badge>
          <LiveDot status={streamStatus} />
        </div>
      </div>

      {/* Progress bar */}
      <div className="h-2 w-full overflow-hidden rounded-full bg-muted">
        <div
          className="h-full rounded-full bg-text-2 transition-[width] duration-300 ease-out"
          style={{ width: `${Math.min(100, Math.max(0, progress))}%` }}
          role="progressbar"
          aria-valuenow={progress}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-label={t('job.progressAria', { phase, progress })}
        />
      </div>

      <p className="text-caption tabular-nums text-muted-foreground">
        {t('job.complete', { progress })}
      </p>

      {job?.notes && (
        <p role="status" className="break-words text-body">
          {job.notes}
        </p>
      )}

      {job?.status === 'failed' && job.unknown_content?.length ? (
        <UnknownContentNotice paths={job.unknown_content} />
      ) : job?.error ? (
        <p className="break-words text-body text-danger">{job.error}</p>
      ) : null}
    </div>
  )
}
