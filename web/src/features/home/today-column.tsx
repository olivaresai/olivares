// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// TODAY, THE STRIP OF FIGURES above the work (V5): how many sessions worked today, what
// they cost, the approvals waiting, the calls blocked and the sessions that failed. A figure
// the page has no answer for is left out, never a zero; the cost is told only where Usage
// opens for the person, as everywhere else on the page. The cells share one row and fill it
// whatever their number, so no cell is ever an empty quadrant; each one opens the page its
// figure comes from where the person may open it. The cost against the daily budget (a
// Business capability) is a figure an edition hands in; without one the strip has none.
import { useId, type ReactNode } from 'react'
import {
  Ban,
  CircleAlert,
  MessageSquare,
  ShieldCheck,
  Wallet,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { MetricStat, StatGrid } from '@/components/ui/figures'
import { Meter } from '@/components/ui/meter'
import type { DailyBudgetFigure } from '@/features/edition-slots'
import { formatMicroUsd } from '@/lib/format'
import './i18n'

export interface TodayFigures {
  sessions: number | null
  costMicroUsd: number | null
  approvals: number | null
  failed: number | null
  /** The tool calls the policy refused today; null where the page cannot read it. */
  blocks: number | null
}

/** The page each figure comes from, where the person may open it. */
export type TodayLinks = Partial<Record<keyof TodayFigures, string>>

export function TodayColumn({
  figures,
  budget,
  links = {},
  className,
}: {
  figures: TodayFigures
  /** Where each figure opens; a figure without one is not a link. */
  links?: TodayLinks
  /** The cost against the daily budget, where the edition tells it. */
  budget?: DailyBudgetFigure | null
  className?: string
}) {
  const { t } = useTranslation('home')
  const headingId = useId()
  const cells: {
    key: keyof TodayFigures
    label: string
    value: ReactNode
    icon: ReactNode
    tone?: 'danger'
  }[] = [
    figures.sessions != null
      ? {
          key: 'sessions' as const,
          label: t('today.sessions'),
          value: figures.sessions,
          icon: <MessageSquare />,
        }
      : null,
    figures.costMicroUsd != null
      ? {
          key: 'costMicroUsd' as const,
          icon: <Wallet />,
          label: t('today.cost'),
          value: formatMicroUsd(figures.costMicroUsd, { compact: true }),
        }
      : null,
    figures.approvals != null
      ? {
          key: 'approvals' as const,
          icon: <ShieldCheck />,
          label: t('today.approvals'),
          value: figures.approvals,
        }
      : null,
    figures.blocks != null
      ? {
          key: 'blocks' as const,
          icon: <Ban />,
          label: t('today.blocks'),
          value: figures.blocks,
        }
      : null,
    figures.failed != null
      ? {
          key: 'failed' as const,
          icon: <CircleAlert />,
          label: t('today.failed'),
          value: figures.failed,
          tone: figures.failed > 0 ? ('danger' as const) : undefined,
        }
      : null,
  ].filter((c) => c !== null)
  if (cells.length === 0 && !budget) return null
  return (
    <section aria-labelledby={headingId} className={className}>
      <h2
        id={headingId}
        className="mb-2 text-caption font-medium tracking-wide text-text-2 uppercase"
      >
        {t('overview.today')}
      </h2>
      <StatGrid>
        {cells.map((c) => (
          <MetricStat
            key={c.key}
            icon={c.icon}
            label={c.label}
            value={c.value}
            tone={c.tone}
            href={links[c.key]}
          />
        ))}
        {budget ? (
          <MetricStat
            density="compact"
            className="col-span-full"
            label={budget.label}
            value={budget.value}
            tone={budget.over ? 'danger' : budget.warn ? 'warning' : undefined}
            caption={
              budget.percent != null || budget.caption ? (
                <span className="flex min-w-0 flex-col gap-1">
                  {budget.percent != null ? (
                    <Meter
                      className="w-full"
                      value={budget.percent}
                      warn={budget.warn}
                      over={budget.over}
                      label={budget.label}
                      valueText={budget.value}
                    />
                  ) : null}
                  {budget.caption ? (
                    <span className="truncate">{budget.caption}</span>
                  ) : null}
                </span>
              ) : undefined
            }
          />
        ) : null}
      </StatGrid>
    </section>
  )
}
