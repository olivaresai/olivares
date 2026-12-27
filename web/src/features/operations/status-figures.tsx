// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The figures Status leads with: only what this server measures and this person may read.
// The live sessions come from the read Now already makes; the load, the memory and the free
// disk of the data folder from the host read (a system administrator's). A figure the engine
// does not report is not drawn: availability, requests per minute and the job queue come
// from the health summary (what this engine process measured), and a host it cannot
// read (501) gives none of its three. A system administrator
// also gets what the last check of the server's database file found, and the last backup,
// which opens Backups; a read that fails draws none, never a made-up state. The update figure reads the engine's last update check, which the engine
// keeps (the health summary's update status): opening this page asks the release channel
// nothing, and an engine that checks no channel, or has not checked yet, gives no figure.
import { useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { MetricStat, StatGrid } from '@/components/ui/figures'
import { drApi, drKeys } from '@/features/backups/api'
import { consoleApi, consoleKeys } from '@/features/console/api'
import { useRecentSessions } from '@/features/home/use-recent-sessions'
import { useAuth } from '@/lib/auth/context'
import {
  formatBytes,
  formatDateTime,
  formatInt,
  formatRelativeTime,
} from '@/lib/format'
import { filesystemOf, useHostQuery } from './use-host'
import { liveBreakdown } from './live'
import { localeTag } from '@/lib/i18n'
import './i18n'

const decimals = (lang: string, value: number) =>
  new Intl.NumberFormat(localeTag(lang), { maximumFractionDigits: 2 }).format(
    value,
  )

export function StatusFigures() {
  const { t, i18n } = useTranslation('operations')
  const lang = i18n.language
  const { can } = useAuth()
  const cells = []

  const liveCount = useLiveCount(can('sessions:live:read'))
  if (liveCount !== null)
    cells.push(
      <MetricStat
        key="live"
        label={t('figures.live')}
        value={formatInt(liveCount.count, lang)}
        caption={t(liveCount.partial ? 'live.more' : 'figures.liveCaption')}
      />,
    )

  // The read is a system administrator's: nobody else asks for it.
  const mayReadHost = can('system:admin')
  const host = useHostQuery(mayReadHost)
  const facts = mayReadHost && host.isSuccess ? host.data : undefined
  if (facts) {
    cells.push(
      <MetricStat
        key="load"
        label={t('figures.load')}
        value={decimals(lang, facts.load.one)}
        caption={t('figures.loadCaption', {
          five: decimals(lang, facts.load.five),
          fifteen: decimals(lang, facts.load.fifteen),
        })}
      />,
      <MetricStat
        key="memory"
        label={t('figures.memory')}
        value={formatBytes(facts.memory.used_bytes, lang)}
        caption={t('figures.of', {
          total: formatBytes(facts.memory.total_bytes, lang),
        })}
      />,
    )
    const data = filesystemOf(facts.filesystems, facts.session_folders.root)
    if (data)
      cells.push(
        <MetricStat
          key="disk"
          label={t('figures.disk')}
          value={formatBytes(data.total_bytes - data.used_bytes, lang)}
          caption={t('figures.diskCaption', {
            total: formatBytes(data.total_bytes, lang),
            mount: data.mount,
          })}
        />,
      )
  }

  cells.push(...useDatabaseCells(mayReadHost))
  cells.push(...useInstallationCells(mayReadHost))
  cells.push(...useBackupCells(mayReadHost))
  cells.push(...useUpdateCells(mayReadHost))

  return cells.length > 0 ? <StatGrid>{cells}</StatGrid> : null
}

/** The last backup, for a system administrator: the figure opens Backups. */
function useBackupCells(may: boolean) {
  const { t, i18n } = useTranslation('operations')
  const lang = i18n.language
  const backups = useQuery({
    queryKey: drKeys.backups(),
    queryFn: () => drApi.listBackups(),
    enabled: may,
  })
  const schedule = useQuery({
    queryKey: drKeys.schedule(),
    queryFn: () => drApi.getSchedule(),
    enabled: may,
  })
  const cells = []
  // The list answers what exists; the schedule answers how old is too old. Neither read
  // alone says "no backup yet", so both must have answered.
  if (may && backups.isSuccess && schedule.isSuccess) {
    const newest = backups.data.items.reduce<string | undefined>(
      (latest, b) =>
        !latest || Date.parse(b.created_at) > Date.parse(latest)
          ? b.created_at
          : latest,
      schedule.data.last_backup,
    )
    cells.push(
      <MetricStat
        key="backup"
        href="/backups"
        label={t('figures.backup')}
        value={
          newest ? formatRelativeTime(newest, lang) : t('figures.noBackup')
        }
        caption={
          !newest
            ? t('figures.noBackupCaption')
            : schedule.data.rpo_exceeded
              ? t('figures.backupOld')
              : formatDateTime(newest)
        }
        tone={!newest || schedule.data.rpo_exceeded ? 'warning' : 'default'}
      />,
    )
  }
  return cells
}

/** What the engine's last check of its own database file found. An engine that keeps no such
 *  file (PostgreSQL) reports nothing, and no figure is drawn. */
function useDatabaseCells(may: boolean) {
  const { t, i18n } = useTranslation('operations')
  const lang = i18n.language
  const summary = useQuery({
    queryKey: consoleKeys.healthSummary(),
    queryFn: () => consoleApi.healthSummary(),
    enabled: may,
  })
  const database = may && summary.isSuccess ? summary.data.database : undefined
  if (!database) return []
  const word = {
    intact: 'figures.databaseIntact',
    damaged: 'figures.databaseDamaged',
    unchecked: 'figures.databaseUnchecked',
  } as const
  return [
    <MetricStat
      key="database"
      label={t('figures.database')}
      value={t(word[database.state])}
      caption={
        database.checked_at
          ? t('figures.updateChecked', {
              time: formatRelativeTime(database.checked_at, lang),
            })
          : undefined
      }
      tone={database.state === 'damaged' ? 'danger' : 'default'}
    />,
  ]
}

/** The installation's own figures, from the health summary: what the engine
 *  process measured of its requests and its queue. A figure it does not report
 *  is not drawn. */
function useInstallationCells(may: boolean) {
  const { t, i18n } = useTranslation('operations')
  const lang = i18n.language
  const summary = useQuery({
    queryKey: consoleKeys.healthSummary(),
    queryFn: () => consoleApi.healthSummary(),
    enabled: may,
  })
  const figures =
    may && summary.isSuccess ? summary.data.installation : undefined
  if (!figures) return []
  const cells = []
  if (figures.availability !== undefined) {
    const minutes = figures.window_minutes
    cells.push(
      <MetricStat
        key="availability"
        label={t('figures.availability')}
        value={new Intl.NumberFormat(localeTag(lang), {
          style: 'percent',
          maximumFractionDigits: 1,
        }).format(figures.availability)}
        caption={
          minutes >= 60
            ? t('figures.windowHours', { count: Math.floor(minutes / 60) })
            : t('figures.windowMinutes', { count: minutes })
        }
        tone={figures.availability < 0.99 ? 'warning' : 'default'}
      />,
    )
  }
  cells.push(
    <MetricStat
      key="rpm"
      label={t('figures.requestsPerMinute')}
      value={decimals(lang, figures.requests_per_minute)}
      caption={t('figures.requestsCaption')}
    />,
  )
  if (figures.queued_events !== undefined)
    cells.push(
      <MetricStat
        key="queue"
        label={t('figures.jobQueue')}
        value={formatInt(figures.queued_events, lang)}
        caption={t('figures.jobQueueCaption')}
      />,
    )
  return cells
}

/** The engine's last update check, for a system administrator: the figure opens Updates. */
function useUpdateCells(may: boolean) {
  const { t, i18n } = useTranslation('operations')
  const lang = i18n.language
  const summary = useQuery({
    queryKey: consoleKeys.healthSummary(),
    queryFn: () => consoleApi.healthSummary(),
    enabled: may,
  })
  const update = may && summary.isSuccess ? summary.data.update : undefined
  if (!update?.enabled || !update.checked_at) return []
  const checked = t('figures.updateChecked', {
    time: formatRelativeTime(update.checked_at, lang),
  })
  if (update.available && update.latest_version)
    return [
      <MetricStat
        key="update"
        href="/updates"
        label={t('figures.update')}
        value={t('figures.updateAvailable', { version: update.latest_version })}
        caption={update.security ? t('figures.updateSecurity') : checked}
        tone="warning"
      />,
    ]
  if (update.up_to_date)
    return [
      <MetricStat
        key="update"
        href="/updates"
        label={t('figures.update')}
        value={t('figures.upToDate')}
        caption={checked}
      />,
    ]
  return []
}

/** The live sessions Now counts, once its read has answered; null until then, on a failure
 *  and for a person who may not read them. */
function useLiveCount(may: boolean) {
  const { recentSessions, sessionsQ, liveAnswer } = useRecentSessions()
  return useMemo(
    () =>
      may && recentSessions && !sessionsQ.isError
        ? {
            count: liveBreakdown(recentSessions).total,
            partial: Boolean(liveAnswer?.has_more),
          }
        : null,
    [may, recentSessions, sessionsQ.isError, liveAnswer?.has_more],
  )
}
