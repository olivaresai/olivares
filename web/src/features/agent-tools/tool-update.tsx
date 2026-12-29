// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The update of a tool this server did not install itself. The installer that put it there
// (npm, Homebrew, the vendor's own) updates it: this says who that is and which command the
// server runs, waits for the sessions that use the program, and shows the installer's output
// while it runs. A tool that cannot be updated from here says why and gives the command.
import { TriangleAlert } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { CodeLine } from '@/components/ui/code-line'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { KvList, KvRow } from '@/components/ui/kv'
import { Notice } from '@/components/ui/notice'
import { PathText } from '@/components/ui/path-text'
import { Well } from '@/components/ui/well'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import type { ToolJob } from './api'
import { toolUpdatesApi } from './tool-updates-api'

/** The installers that are products: their names are the same in every language. */
const INSTALLERS: Record<string, string> = {
  olivares: 'Olivares AI',
  npm: 'npm',
  homebrew: 'Homebrew',
}

/** Who put the tool on this server, in the words the page prints. */
function useInstaller(owner: string): string | undefined {
  const { t } = useTranslation('agentTools')
  if (owner === '') return undefined
  return (
    INSTALLERS[owner] ??
    t(owner === 'vendor' ? 'update.vendor' : 'update.unknown')
  )
}

export function ToolUpdateDialog({
  update,
  name,
  job,
  checking,
  checkFailed,
  onCheck,
  onStarted,
  onClose,
}: {
  update: Awaited<ReturnType<typeof toolUpdatesApi.owner>>
  name: string
  /** The page's read of its latest job; only the one this dialog started is shown here. */
  job?: ToolJob
  /** The owner is being asked again. */
  checking: boolean
  /** Why asking again failed. */
  checkFailed?: string
  /** Asks the owner again: its sessions may have ended meanwhile. */
  onCheck: () => void
  onStarted: (job: ToolJob) => void
  onClose: () => void
}) {
  const { t } = useTranslation('agentTools')
  const { activeTenant } = useAuth()
  const installer = useInstaller(update.owner)
  // One request for as long as the dialog is open: pressed again after an answer that was
  // lost on the way, the engine gives back the job it already started.
  const [requestID] = useState(() => crypto.randomUUID())
  const [refused, setRefused] = useState<string | null>(null)
  const waitReason = useId()
  const start = usePrivilegedMutation<
    { driver: string; request_id: string; tenant: string | null },
    ToolJob
  >({
    stepUpAction: 'agentTools',
    mutationFn: ({ tenant, ...body }, authority) =>
      toolUpdatesApi.start(body, {
        tenant,
        dispatchGuard: authority.dispatchGuard,
      }),
    successMessage: t('update.started', { name }),
    onDone: (started) => {
      setRefused(null)
      onStarted(started)
    },
    // The engine's refusal names the sessions that use the tool, or the job that runs: said
    // here, beside the button it answers.
    onError: (err) => {
      if (!(err instanceof ApiError) || ![409, 503].includes(err.status))
        return false
      setRefused(err.message)
      return true
    },
  })
  const run = job?.id === requestID ? job : start.data
  const byOwner = update.update_with === 'owner'
  const waits = byOwner && update.live_sessions > 0
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('update.title', { name })}</DialogTitle>
          <DialogDescription>
            {byOwner
              ? t('update.byOwner', { name })
              : update.reason || t('update.notFromHere', { name })}
          </DialogDescription>
        </DialogHeader>
        <div className="flex min-w-0 flex-col gap-4">
          <KvList>
            {installer ? (
              <KvRow label={t('update.installedBy')}>
                {update.package
                  ? `${installer} · ${update.package}`
                  : installer}
              </KvRow>
            ) : null}
            {update.version ? (
              <KvRow label={t('update.version')}>{update.version}</KvRow>
            ) : null}
            {update.program ? (
              <KvRow label={t('update.program')} align="start">
                <PathText value={update.program} size="small" wrap />
              </KvRow>
            ) : null}
          </KvList>
          {update.command ? (
            <CodeLine
              label={t(byOwner ? 'update.runs' : 'update.runYourself')}
              command={update.command}
            />
          ) : null}
          {run ? (
            <UpdateRun run={run} name={name} />
          ) : waits ? (
            <Notice
              tone="warn"
              icon={<TriangleAlert />}
              action={
                <Button
                  size="sm"
                  variant="outline"
                  disabled={checking}
                  onClick={onCheck}
                >
                  {t('update.checkAgain')}
                </Button>
              }
            >
              <span id={waitReason}>
                {t('update.inUse', { count: update.live_sessions, name })}
              </span>
            </Notice>
          ) : null}
          {!run && (refused ?? checkFailed) ? (
            <p role="alert" className="break-words text-body text-danger">
              {refused ?? checkFailed}
            </p>
          ) : null}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} offlineOk>
            {t('common:actions.close')}
          </Button>
          {byOwner && !run ? (
            <Button
              variant="primary"
              disabled={waits || start.isPending}
              aria-describedby={waits ? waitReason : undefined}
              onClick={() => {
                setRefused(null)
                start.mutate({
                  driver: update.driver,
                  request_id: requestID,
                  tenant: activeTenant,
                })
              }}
            >
              {t(start.isPending ? 'starting' : 'tool.update')}
            </Button>
          ) : null}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** The update as it runs: its state in words, what its installer writes, and how it ended. */
function UpdateRun({ run, name }: { run: ToolJob; name: string }) {
  const { t } = useTranslation('agentTools')
  return (
    <section
      aria-label={t('update.job')}
      className="flex min-w-0 flex-col gap-2"
    >
      <p role="status" className="text-body font-medium text-text">
        {t(`update.state.${run.state}`)}
        <JobVersions job={run} />
      </p>
      {run.state === 'running' ? (
        <p className="text-caption text-text-2">
          {t('update.keepsRunning', { name })}
        </p>
      ) : null}
      {run.error ? (
        <p role="alert" className="break-words text-body text-danger">
          {run.error}
        </p>
      ) : null}
      {run.audit_error ? (
        <p role="alert" className="break-words text-body text-danger">
          {run.audit_error}
        </p>
      ) : null}
      {run.progress ? (
        <Well
          label={t('update.output')}
          tone={run.state === 'failed' ? 'bad' : undefined}
          // Reversed, so it opens on the newest line and stays there as more is written.
          className="flex max-h-56 flex-col-reverse"
        >
          <span>{run.progress}</span>
        </Well>
      ) : null}
    </section>
  )
}

/** "2.1.0 → 2.2.0" once an update moved the tool; before that, the version it is on. */
export function JobVersions({ job }: { job: ToolJob }) {
  const moved = job.from_version && job.from_version !== job.version
  if (!job.version) return null
  return (
    <>
      {' · '}
      {moved ? `${job.from_version} → ${job.version}` : job.version}
    </>
  )
}
