// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ORGANIZATION ON OVERVIEW: the license, health, people, sessions, spend and findings of
// the installation, for an administrator of the licensed build (Community shows nothing more
// here). Each is a figure of the shared strip that opens the page it comes from. The owner's
// ruling of 2026-11-15 (area A2, row 2.4): one admin Overview holds all six; /dashboards
// stays the detail.
//
//  - License: the edition the live license entitles and when it runs out, from the
//    server-info read the shell already makes (no read of its own). It warns as the shell's
//    expiry notice does (license-warning.ts), to the same people (a system or tenant
//    administrator), and opens Settings › Edition for whoever may open it (system:admin).
//  - People: the member count, from the roster read People makes (the same cache), for
//    whoever may read it (user:read); loading, failed with Retry, and none yet.
//
//  - Health and Findings: offered by their own folders (overview-figures.ts), for a role that
//    holds their read, where their module runs.
//  - Sessions and Spend: what the page already reads (the working sessions, and the cost of
//    today's), handed in by the page: no read of their own. Each is drawn only where the page
//    gives it: sessions for a person who reads them, spend where Usage opens for them.
//
// A figure the role may not read is not drawn and its read is not made.
import type { TFunction } from 'i18next'
import { useId, type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { MetricStat, StatGrid } from '@/components/ui/figures'
import { Skeleton } from '@/components/ui/skeleton'
import { consoleApi, consoleKeys } from '@/features/console/api'
import { licenseWarning } from '@/features/console/license-warning'
import { useAuth } from '@/lib/auth/context'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { editionName } from '@/lib/edition'
import { formatCalendarDate, formatInt, formatMicroUsd } from '@/lib/format'
import type { ServerInfo } from '@/lib/api/types'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { useModuleEnabled } from '@/stores/modules'
import { OVERVIEW_FIGURES } from './overview-figures'
import type { TileState } from './view-state'
import './i18n'

const EDITION_SETTINGS = '/settings?section=edition'
const PEOPLE = '/identity'

export interface AdminFiguresProps {
  /** The sessions working now, from the page's own read; absent where the person reads none. */
  sessions?: { state: TileState; running: number | null }
  /** The cost of today's sessions, from the page's own reads; absent where Usage does not open. */
  spend?: { state: TileState; costMicroUsd: number | null; path: string }
}

/** The server's facts where the figures are drawn: the licensed build names itself
 * "enterprise" (lib/edition.ts editionKey); any other console draws none. */
function licensedFacts(info: ReturnType<typeof useServerInfo>) {
  return info.isSuccess && info.data.edition === 'enterprise'
    ? info.data
    : undefined
}

/** Whether this console draws the figures (the shared server-info read, no read of its own):
 * the page keeps from its own Today column what they already tell. */
export function useShowsAdminFigures(): boolean {
  return licensedFacts(useServerInfo()) !== undefined
}

export function AdminFigures({ sessions, spend }: AdminFiguresProps) {
  const { t, i18n } = useTranslation(['home', 'common', 'settings'])
  const lang = i18n.language
  const { can, activeTenant, confinedWorkspace } = useAuth()
  const { epoch } = useAuthBoundary()
  const headingId = useId()
  const info = useServerInfo()
  const facts = licensedFacts(info)
  const mayLicense = can('system:admin') || can('tenant:admin')
  const mayPeople = can('user:read')
  const on = useModuleEnabled()
  const members = useQuery({
    queryKey: consoleKeys.memberRoster(
      activeTenant,
      epoch,
      confinedWorkspace ?? null,
    ),
    queryFn: ({ signal }) => consoleApi.memberRoster(activeTenant!, signal),
    enabled: !!facts && mayPeople && !!activeTenant,
  })
  if (!facts) return null

  // Each cell with its place in the strip; the folders' figures sit among them by `order`.
  const cells: { order: number; node: ReactNode }[] = []
  for (const { id, order, permission, Figure } of OVERVIEW_FIGURES)
    if (can(permission) && on(permission))
      cells.push({ order, node: <Figure key={id} /> })
  if (mayLicense) {
    const none = facts.license.status === 'none'
    const { caption, tone } = licenseLine(
      facts.license,
      info.dataUpdatedAt,
      t,
      lang,
    )
    cells.push({
      order: 10,
      node: (
        <MetricStat
          key="license"
          label={t('admin.license.label')}
          value={
            none
              ? t('admin.license.noLicense')
              : editionName(facts.edition, t, facts.licensed_edition)
          }
          caption={caption}
          tone={tone}
          href={can('system:admin') ? EDITION_SETTINGS : undefined}
        />
      ),
    })
  }
  if (mayPeople) {
    const count = members.data?.items.length
    cells.push({
      order: 30,
      node: members.isError ? (
        <MetricStat
          key="people"
          label={t('admin.people.label')}
          value="—"
          caption={t('admin.people.error')}
          aside={
            <Button
              variant="ghost"
              size="sm"
              onClick={() => void members.refetch()}
              offlineOk
            >
              {t('common:actions.retry')}
            </Button>
          }
        />
      ) : count === undefined ? (
        <MetricStat
          key="people"
          label={t('admin.people.label')}
          value={<Skeleton className="h-8 w-12" />}
        />
      ) : (
        <MetricStat
          key="people"
          label={t('admin.people.label')}
          value={formatInt(count, lang)}
          caption={
            count === 0 ? t('admin.people.none') : t('admin.people.caption')
          }
          href={PEOPLE}
        />
      ),
    })
  }
  if (sessions) cells.push({ order: 40, node: sessionsCell(sessions, t, lang) })
  if (spend) cells.push({ order: 50, node: spendCell(spend, t) })
  if (cells.length === 0) return null

  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-1.5">
      <h2 id={headingId} className="text-heading font-semibold text-text">
        {t('admin.title')}
      </h2>
      <StatGrid>
        {cells.sort((a, b) => a.order - b.order).map((cell) => cell.node)}
      </StatGrid>
    </section>
  )
}

type License = ServerInfo['license']

/** The license's one line under its figure, and its tone: the shell's expiry rule
 * (license-warning.ts), then the lifecycle (none | invalid | valid | expired | perpetual). */
function licenseLine(
  license: License,
  now: number,
  t: TFunction,
  lang: string,
): { caption: string; tone: 'default' | 'warning' | 'danger' } {
  const end = license.paid_through ?? license.expires_at
  const on = (iso?: string) => ({ date: formatCalendarDate(iso, lang) })
  if (license.status === 'none')
    return { caption: t('admin.license.none'), tone: 'warning' }
  switch (licenseWarning(license, now)) {
    case 'expired':
      return { caption: t('admin.license.expired', on(end)), tone: 'danger' }
    case 'grace':
      return {
        caption: t('admin.license.grace', on(license.grace_until)),
        tone: 'warning',
      }
    case 'expiring':
      return { caption: t('admin.license.expiring', on(end)), tone: 'warning' }
  }
  if (license.status !== 'valid' && license.status !== 'perpetual')
    return { caption: t('admin.license.invalid'), tone: 'danger' }
  return {
    caption:
      end && license.status === 'valid'
        ? t('admin.license.validUntil', on(end))
        : t('admin.license.valid'),
    tone: 'default',
  }
}

/** The tile of a read the page already made: its figure, "—" and a line when it failed
 * (the page's own list says why, and retries), a skeleton while it loads. */
function sessionsCell(
  sessions: NonNullable<AdminFiguresProps['sessions']>,
  t: TFunction,
  lang: string,
): ReactNode {
  const label = t('admin.sessions.label')
  if (sessions.state === 'unavailable')
    return (
      <MetricStat
        key="sessions"
        label={label}
        value="—"
        caption={t('admin.sessions.error')}
      />
    )
  if (sessions.state === 'loading' || sessions.running === null)
    return (
      <MetricStat
        key="sessions"
        label={label}
        value={<Skeleton className="h-8 w-12" />}
      />
    )
  return (
    <MetricStat
      key="sessions"
      label={label}
      value={formatInt(sessions.running, lang)}
      caption={t('admin.sessions.caption')}
      href="/sessions"
    />
  )
}

function spendCell(
  spend: NonNullable<AdminFiguresProps['spend']>,
  t: TFunction,
): ReactNode {
  const label = t('admin.spend.label')
  if (spend.state === 'unavailable')
    return (
      <MetricStat
        key="spend"
        label={label}
        value="—"
        caption={t('admin.spend.error')}
      />
    )
  if (spend.state === 'loading')
    return (
      <MetricStat
        key="spend"
        label={label}
        value={<Skeleton className="h-8 w-12" />}
      />
    )
  return (
    <MetricStat
      key="spend"
      label={label}
      value={
        spend.costMicroUsd === null ? '—' : formatMicroUsd(spend.costMicroUsd)
      }
      caption={
        spend.costMicroUsd === null
          ? t('admin.spend.unknown')
          : t('admin.spend.caption')
      }
      href={spend.path}
    />
  )
}
