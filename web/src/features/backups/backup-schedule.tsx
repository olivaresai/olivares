// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Schedule configuration form for automated backups. The engine owns the cron
// scheduler; this form reads/writes the {enabled, cron, retain_days} config and
// adds no logic (ARCHITECTURE.md SS8). It also registers the backup disk Cockpit prepared
// and mounted (local_target); the engine checks the disk and asks for the step-up.
// Registering, changing or removing the offsite target asks for it too.
import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Button } from '@/components/ui/button'
import { withInlineCommands } from '@/components/ui/inline-commands'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NewerVersionNotice } from '@/components/ui/newer-version-notice'
import { Spinner } from '@/components/ui/spinner'
import { Switch } from '@/components/ui/switch'
import { KvList, KvRow } from '@/components/ui/kv'
import { MetricStat, StatGrid } from '@/components/ui/figures'
import { useHeldVersion, type HeldPress } from '@/lib/hooks/use-held-version'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { drApi, drKeys } from './api'
import { UnknownContentNotice } from './job-progress'
import type { BackupListItem, DRSchedule, DROffsite } from './types'
import {
  formatBytes,
  formatDateTime,
  formatDuration,
  formatRelativeTime,
} from '@/lib/format'

const emptyOffsite: DROffsite = {
  endpoint: '',
  bucket: '',
  region: '',
  prefix: '',
  credential_ref: '',
  gfs: { daily: 7, weekly: 4, monthly: 12, yearly: 0, keep_last: 1 },
}

function ProtectionStatus({
  data,
  compact = false,
}: {
  data: DRSchedule
  compact?: boolean
}) {
  const { t } = useTranslation('backups')
  return (
    <div className="flex flex-col gap-2" role="status">
      {!compact && (
        <p>
          {t('schedule.lastBackup')}:{' '}
          {data.last_backup
            ? formatDateTime(data.last_backup)
            : t('schedule.notAvailable')}
          {data.backup_age_seconds !== undefined && (
            <>
              {' '}
              ·{' '}
              {t('schedule.age', {
                hours: Math.floor(data.backup_age_seconds / 3600),
              })}
            </>
          )}
          {data.rpo_exceeded && <> · {t('schedule.overdue')}</>}
        </p>
      )}
      {compact && data.rpo_exceeded && (
        <p className="text-warning" role="alert">
          {t('schedule.overdue')}
        </p>
      )}
      <p>
        {t('schedule.lastVerify')}:{' '}
        {data.last_verify
          ? formatDateTime(data.last_verify)
          : data.enabled && data.verify_cron && !data.last_run
            ? t('schedule.nothingToVerify')
            : t('schedule.notAvailable')}
        {data.last_verify_status && (
          <> · {t(`job.status.${data.last_verify_status}`)}</>
        )}
        {data.last_verify_rto_ms !== undefined && (
          <>
            {' '}
            ·{' '}
            {t('schedule.restoreTook', {
              seconds: Math.max(1, Math.round(data.last_verify_rto_ms / 1000)),
            })}
          </>
        )}
      </p>
      {data.rto_exceeded && (
        <p className="text-danger" role="alert">
          {t('schedule.rtoExceeded', { minutes: data.rto_minutes })}
        </p>
      )}
      {data.last_verify_status === 'failed' &&
      data.last_verify_unknown_content?.length ? (
        <UnknownContentNotice paths={data.last_verify_unknown_content} />
      ) : data.last_verify_error ? (
        <p className="text-danger">{data.last_verify_error}</p>
      ) : null}
      {data.last_run_status === 'failed' &&
      data.last_run_unknown_content?.length ? (
        <UnknownContentNotice paths={data.last_run_unknown_content} />
      ) : data.last_run_error ? (
        <p className="text-danger">{data.last_run_error}</p>
      ) : null}
      {data.offsite?.bucket &&
        data.offsite_lock &&
        data.offsite_lock !== 'compliance' && (
          <p className="text-warning">
            {withInlineCommands(
              t(
                data.offsite_lock === 'unknown'
                  ? 'schedule.offsiteLockUnknown'
                  : 'schedule.offsiteLockMissing',
                { bucket: data.offsite.bucket },
              ),
              'code',
            )}
          </p>
        )}
      {!compact && (
        <p>
          {t('schedule.freeSpace')}:{' '}
          {data.target_free_bytes !== undefined
            ? formatBytes(data.target_free_bytes)
            : t('schedule.notAvailable')}
        </p>
      )}
    </div>
  )
}

export function BackupProtectionStatus({
  backups = [],
}: {
  backups?: BackupListItem[]
}) {
  const { t } = useTranslation('backups')
  const q = useQuery({
    queryKey: drKeys.schedule(),
    queryFn: () => drApi.getSchedule(),
    refetchInterval: 60_000,
  })
  const latest = backups.reduce<BackupListItem | undefined>(
    (newest, backup) =>
      !newest || Date.parse(backup.created_at) > Date.parse(newest.created_at)
        ? backup
        : newest,
    undefined,
  )
  const last = q.data?.last_backup || latest?.created_at
  const next = q.data?.enabled ? q.data.next_run : undefined
  // When, in words, with the exact time under it: the figures strip of the component system.
  return (
    <>
      {!q.data && q.error ? (
        <QueryErrorState
          error={q.error}
          retry={() => void q.refetch()}
          title={t('schedule.loadFailed')}
        />
      ) : null}
      <section aria-label={t('summary.title')}>
        <StatGrid className="mb-5">
          <MetricStat
            label={t('schedule.lastBackup')}
            value={last ? formatRelativeTime(last) : t('schedule.notAvailable')}
            caption={last ? formatDateTime(last) : undefined}
            tone={q.data?.rpo_exceeded ? 'warning' : 'default'}
          />
          <MetricStat
            label={t('summary.nextBackup')}
            value={
              next
                ? formatRelativeTime(next)
                : q.data && !q.data.enabled
                  ? t('schedule.disabled')
                  : t('summary.notReported')
            }
            caption={
              next && q.data?.cron ? cronPreview(q.data.cron, t) : undefined
            }
          />
          <MetricStat
            label={t('summary.latestSize')}
            value={
              latest
                ? formatBytes(latest.size_bytes)
                : t('schedule.notAvailable')
            }
            caption={
              latest?.duration_ms
                ? t('summary.took', {
                    duration: formatDuration(latest.duration_ms),
                  })
                : undefined
            }
          />
        </StatGrid>
      </section>
    </>
  )
}

export function BackupScheduleSummary() {
  const { t } = useTranslation('backups')
  const q = useQuery({
    queryKey: drKeys.schedule(),
    queryFn: () => drApi.getSchedule(),
  })
  const data = q.data
  return (
    <section
      aria-labelledby="backup-schedule-summary"
      className="mt-6 flex max-w-3xl flex-col gap-3"
    >
      <h2 id="backup-schedule-summary" className="text-heading">
        {t('tabs.schedule')}
      </h2>
      {data ? (
        <>
          <KvList>
            <KvRow label={t('summary.when')}>
              {!data.enabled
                ? t('schedule.disabled')
                : data.cron
                  ? cronPreview(data.cron, t)
                  : t('schedule.notAvailable')}
            </KvRow>
            <KvRow label={t('summary.kept')}>
              {t('summary.keptDays', { count: data.retain_days })}
            </KvRow>
            <KvRow label={t('summary.destination')}>
              {data.offsite?.bucket
                ? `${data.offsite.bucket}${data.offsite.prefix ? '/' + data.offsite.prefix : ''}`
                : t('summary.local')}
            </KvRow>
            <KvRow label={t('schedule.freeSpace')}>
              {formatBytes(data.target_free_bytes)}
            </KvRow>
          </KvList>
          <ProtectionStatus data={data} compact />
        </>
      ) : (
        <p className="text-body text-text-2">{t('summary.notReported')}</p>
      )}
    </section>
  )
}

/** Best-effort human preview of a 5-field cron expression. Covers the common
 *  presets; anything exotic falls back to showing the raw expression. */
function cronPreview(
  cron: string,
  t: (key: string, options?: Record<string, unknown>) => string,
): string {
  const trimmed = cron.trim()
  if (!trimmed) return t('schedule.cronPreview.empty')

  const PRESETS: Record<string, string> = {
    '0 0 * * *': 'schedule.cronPreview.dailyMidnight',
    '0 2 * * *': 'schedule.cronPreview.daily0200',
    '0 3 * * *': 'schedule.cronPreview.daily0300',
    '0 0 * * 0': 'schedule.cronPreview.weeklySundayMidnight',
    '0 0 * * 1': 'schedule.cronPreview.weeklyMondayMidnight',
    '0 0 1 * *': 'schedule.cronPreview.monthlyFirstMidnight',
  }
  if (PRESETS[trimmed]) return t(PRESETS[trimmed])

  // Try to describe minute/hour fields for simple patterns.
  const parts = trimmed.split(/\s+/)
  if (parts.length !== 5) return trimmed
  const [min, hour] = parts
  if (min !== '*' && hour !== '*' && parts[2] === '*' && parts[3] === '*') {
    if (parts[4] === '*') {
      return t('schedule.cronPreview.dailyAt', {
        time: `${hour.padStart(2, '0')}:${min.padStart(2, '0')}`,
      })
    }
  }

  return trimmed
}

/** The policy a save writes, as the form holds it. The rest of the schedule is status. */
interface SchedulePolicy {
  enabled: boolean
  cron: string
  retainDays: number
  dualControl: boolean
  verifyCron: string
  rpoHours: number
  rtoMinutes: number | undefined
  offsite: DROffsite
  localTarget: string
}

const policyOf = (data: DRSchedule): SchedulePolicy => ({
  enabled: data.enabled,
  cron: data.cron,
  retainDays: data.retain_days,
  dualControl: data.require_dual_control_restore ?? false,
  verifyCron: data.verify_cron ?? '',
  rpoHours: data.rpo_hours ?? 24,
  rtoMinutes: data.rto_minutes,
  offsite: data.offsite ?? emptyOffsite,
  localTarget: data.local_target ?? '',
})
const storedPolicy = (data: DRSchedule) => JSON.stringify(policyOf(data))

export function BackupSchedule() {
  const { t } = useTranslation('backups')
  const scheduleQ = useQuery({
    queryKey: drKeys.schedule(),
    queryFn: () => drApi.getSchedule(),
  })
  // Never a form seeded from nothing: its Save would write the defaults over
  // the real schedule (copies off, offsite target and restore gate cleared).
  // Until the first answer: its failure, or the wait (a first read paused
  // offline is neither loading nor failed).
  if (!scheduleQ.data) {
    return scheduleQ.error ? (
      <QueryErrorState
        error={scheduleQ.error}
        retry={() => void scheduleQ.refetch()}
        title={t('schedule.loadFailed')}
      />
    ) : (
      <div className="flex items-center gap-2 p-6 text-muted-foreground">
        <Spinner size="sm" />
        {t('schedule.loading')}
      </div>
    )
  }
  return (
    <ScheduleForm data={scheduleQ.data} reread={() => scheduleQ.refetch()} />
  )
}

function ScheduleForm({
  data,
  reread,
}: {
  data: DRSchedule
  reread: () => unknown
}) {
  const { t } = useTranslation(['backups', 'common'])
  const [policy, setPolicy] = useState(() => policyOf(data))
  const {
    enabled,
    cron,
    retainDays,
    dualControl,
    verifyCron,
    rpoHours,
    rtoMinutes,
    offsite,
    localTarget,
  } = policy
  const change = (part: Partial<SchedulePolicy>) =>
    setPolicy((now) => ({ ...now, ...part }))
  const held = useHeldVersion({
    latest: data,
    versionOf: storedPolicy,
    draft: JSON.stringify(policy),
    draftOf: storedPolicy,
    fill: (stored) => setPolicy(policyOf(stored)),
    stored: async () => storedPolicy(await drApi.getSchedule()),
    reread,
  })
  // The restore gate another administrator set or lifted holds at once, also in a form with
  // unsaved changes: saving the rest over their version must not undo it by the way.
  const gate = data.require_dual_control_restore ?? false
  const [gateSeen, setGateSeen] = useState(gate)
  if (gate !== gateSeen) {
    setGateSeen(gate)
    change({ dualControl: gate })
  }

  const saveMutation = usePrivilegedMutation<
    { body: DRSchedule; press: HeldPress },
    DRSchedule
  >({
    stepUpAction: 'backups',
    mutationFn: async ({ body, press }) => {
      await held.check(press, null)
      return drApi.updateSchedule(body)
    },
    invalidateKeys: [drKeys.schedule()],
    successMessage: t('schedule.updated'),
    onDone: (stored, { press }) => held.saved(press, storedPolicy(stored)),
    onError: held.refused,
  })
  const newer = held.newer && !saveMutation.isPending
  // What is on the page at the press is what is sent, also after a step-up.
  const save = () =>
    saveMutation.mutate({
      body: {
        enabled,
        cron: cron.trim(),
        retain_days: retainDays,
        require_dual_control_restore: dualControl,
        verify_cron: verifyCron.trim(),
        rpo_hours: rpoHours,
        rto_minutes: rtoMinutes ?? 0,
        offsite,
        // Sent only when it changed: the engine checks a named disk is mounted and
        // writable and asks a system administrator for it, which a cron change must
        // not depend on. Changing it asks for the step-up, retention on or off.
        ...(localTarget.trim() !== (data.local_target ?? '')
          ? { local_target: localTarget.trim() }
          : {}),
      },
      press: held.now,
    })

  return (
    <div className="flex flex-col gap-6 rounded-lg border border-border bg-surface p-6">
      <div>
        <h2 className="text-heading">{t('schedule.title')}</h2>
        <p className="text-caption text-muted-foreground">
          {t('schedule.description')}
        </p>
      </div>

      <ProtectionStatus data={data} />

      <div className="flex items-center gap-3">
        <Switch
          id="schedule-enabled"
          checked={enabled}
          onCheckedChange={(v) => {
            change({ enabled: v })
          }}
          aria-label={t('schedule.enableAria')}
        />
        <label
          htmlFor="schedule-enabled"
          className="text-body font-medium select-none"
        >
          {enabled ? t('schedule.enabled') : t('schedule.disabled')}
        </label>
      </div>

      <Field
        label={t('schedule.cronLabel')}
        htmlFor="schedule-cron"
        description={cronPreview(cron, t)}
      >
        <Input
          id="schedule-cron"
          value={cron}
          onChange={(e) => {
            change({ cron: e.target.value })
          }}
          placeholder={t('schedule.cronPlaceholder')}
          mono
          disabled={!enabled}
        />
      </Field>

      <Field
        label={t('schedule.retentionLabel')}
        htmlFor="schedule-retain"
        description={t('schedule.retentionDescription')}
      >
        <Input
          id="schedule-retain"
          type="number"
          min={1}
          max={3650}
          value={retainDays}
          onChange={(e) => {
            change({ retainDays: Number(e.target.value) || 0 })
          }}
          disabled={!enabled}
          className="w-32"
        />
      </Field>

      <Field
        label={t('schedule.localTarget')}
        htmlFor="schedule-local-target"
        description={t('schedule.localTargetDescription')}
      >
        <Input
          id="schedule-local-target"
          value={localTarget}
          onChange={(e) => {
            change({ localTarget: e.target.value })
          }}
          placeholder={t('schedule.localTargetPlaceholder')}
          mono
        />
      </Field>

      <Field label={t('schedule.verifyCron')} htmlFor="verify-cron">
        <Input
          id="verify-cron"
          value={verifyCron}
          onChange={(e) => {
            change({ verifyCron: e.target.value })
          }}
          mono
        />
      </Field>
      <Field label={t('schedule.rpoHours')} htmlFor="rpo-hours">
        <Input
          id="rpo-hours"
          type="number"
          min={1}
          max={8760}
          value={rpoHours}
          onChange={(e) => {
            change({ rpoHours: Number(e.target.value) })
          }}
          className="w-32"
        />
      </Field>
      <Field label={t('schedule.rtoMinutes')} htmlFor="rto-minutes">
        <Input
          id="rto-minutes"
          type="number"
          min={0}
          max={10080}
          value={rtoMinutes ?? ''}
          onChange={(e) => {
            change({
              rtoMinutes:
                e.target.value === '' ? undefined : Number(e.target.value),
            })
          }}
          className="w-32"
        />
      </Field>
      <p className="text-caption text-muted-foreground">
        {t('schedule.offsiteDescription')}
      </p>
      <div className="grid gap-4 sm:grid-cols-2">
        {(
          ['endpoint', 'bucket', 'region', 'prefix', 'credential_ref'] as const
        ).map((key) => (
          <Field
            key={key}
            label={t(`schedule.${key}`)}
            htmlFor={`offsite-${key}`}
          >
            <Input
              id={`offsite-${key}`}
              value={offsite[key] ?? ''}
              onChange={(e) => {
                change({ offsite: { ...offsite, [key]: e.target.value } })
              }}
            />
          </Field>
        ))}
      </div>
      {offsite.bucket && (
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-5">
          {(['daily', 'weekly', 'monthly', 'yearly', 'keep_last'] as const).map(
            (key) => (
              <Field
                key={key}
                label={t(`schedule.${key}`)}
                htmlFor={`gfs-${key}`}
              >
                <Input
                  id={`gfs-${key}`}
                  type="number"
                  min={0}
                  max={3650}
                  value={offsite.gfs[key]}
                  onChange={(e) => {
                    change({
                      offsite: {
                        ...offsite,
                        gfs: { ...offsite.gfs, [key]: Number(e.target.value) },
                      },
                    })
                  }}
                />
              </Field>
            ),
          )}
        </div>
      )}

      <div className="flex flex-col gap-2 border-t border-border pt-6">
        <div className="flex items-center gap-3">
          <Switch
            id="schedule-dual-control"
            checked={dualControl}
            onCheckedChange={(v) => {
              change({ dualControl: v })
            }}
            aria-label={t('schedule.dualControlAria')}
          />
          <label
            htmlFor="schedule-dual-control"
            className="text-body font-medium select-none"
          >
            {t('schedule.dualControlLabel')}
          </label>
        </div>
        <p className="text-caption text-muted-foreground">
          {withInlineCommands(t('schedule.dualControlDescription'))}
        </p>
        {/* A requested disarm is not immediate, so the toggle snapping back to ON
            after a save would otherwise read as "the save failed". Say what is
            actually happening: the request is recorded, the gate still holds
            until the stated instant, and re-enabling cancels it. */}
        {data.dual_control_disarm_effective_at && (
          <p className="text-caption font-medium text-warning" role="status">
            {t('schedule.dualControlDisarmPending', {
              when: formatDateTime(data.dual_control_disarm_effective_at),
            })}{' '}
            {/* WHO asked is the load-bearing half of a two-person control, and the
                engine has been sending it (core/api/dr_schedule.go
                dual_control_disarm_requested_by) while nothing rendered it: the field
                existed in types.ts and in no component. The second administrator was
                being asked to let a removal stand without being told whose it is.

                Rendered ONLY when the field is non-empty, and that is not defensive
                nicety: an empty value means the reference carries NO ACCOUNT
                ATTRIBUTION — a legacy token actor, say — never "nobody requested it".
                Interpolating it anyway would print a blank name where the operator
                reads an identity, which is the failure this line exists to remove. */}
            {data.dual_control_disarm_requested_by
              ? t('schedule.dualControlDisarmRequestedBy', {
                  who: data.dual_control_disarm_requested_by,
                })
              : null}
          </p>
        )}
      </div>

      {newer && <NewerVersionNotice onLoad={held.load} />}
      <div>
        <Button
          variant="primary"
          onClick={save}
          disabled={saveMutation.isPending || !held.changed}
        >
          {saveMutation.isPending && <Spinner size="sm" aria-hidden />}
          {newer ? t('common:newerVersion.saveOver') : t('schedule.save')}
        </Button>
      </div>
    </div>
  )
}
