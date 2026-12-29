// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ORGANIZATION ON OVERVIEW: the health, people and findings of the installation, for an
// administrator of the licensed build (Community shows nothing more here). Each is a figure of
// the shared strip that opens the page it comes from; /dashboards stays the detail. The license
// has its own box (license-box.tsx), and what works and what it cost today is in the day's
// sentence, so each fact is told once.
//
//  - People: the member count, from the roster read People makes (the same cache), for
//    whoever may read it (user:read); loading, failed with Retry, and none yet.
//  - Health and Findings: offered by their own folders (overview-figures.ts), for a role that
//    holds their read, where their module runs.
//
// A figure the role may not read is not drawn and its read is not made.
import type { ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { MetricStat, StatGrid } from '@/components/ui/figures'
import { Skeleton } from '@/components/ui/skeleton'
import { consoleApi, consoleKeys } from '@/features/console/api'
import { useAuth } from '@/lib/auth/context'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { formatInt } from '@/lib/format'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { useModuleEnabled } from '@/stores/modules'
import { HomeBox } from './home-box'
import { OVERVIEW_FIGURES } from './overview-figures'
import './i18n'

const PEOPLE = '/identity'

export function AdminFigures() {
  const { t, i18n } = useTranslation(['home', 'common'])
  const { can, activeTenant, confinedWorkspace } = useAuth()
  const { epoch } = useAuthBoundary()
  const info = useServerInfo()
  // The licensed build names itself "enterprise" (lib/edition.ts editionKey).
  const licensed = info.isSuccess && info.data.edition === 'enterprise'
  const mayPeople = can('user:read')
  const on = useModuleEnabled()
  const members = useQuery({
    queryKey: consoleKeys.memberRoster(
      activeTenant,
      epoch,
      confinedWorkspace ?? null,
    ),
    queryFn: ({ signal }) => consoleApi.memberRoster(activeTenant!, signal),
    enabled: licensed && mayPeople && !!activeTenant,
  })
  if (!licensed) return null

  // Each cell with its place in the strip; the folders' figures sit among them by `order`.
  const cells: { order: number; node: ReactNode }[] = []
  for (const { id, order, permission, Figure } of OVERVIEW_FIGURES)
    if (can(permission) && on(permission))
      cells.push({ order, node: <Figure key={id} /> })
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
          value={formatInt(count, i18n.language)}
          caption={
            count === 0 ? t('admin.people.none') : t('admin.people.caption')
          }
          href={PEOPLE}
        />
      ),
    })
  }
  if (cells.length === 0) return null

  return (
    <HomeBox title={t('admin.title')}>
      {/* The strip's own line is the hairline under the heading; the card clips the rest. */}
      <StatGrid columns={2} className="rounded-none">
        {cells.sort((a, b) => a.order - b.order).map((cell) => cell.node)}
      </StatGrid>
    </HomeBox>
  )
}
