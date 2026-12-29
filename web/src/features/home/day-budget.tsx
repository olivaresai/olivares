// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// TODAY'S COST AGAINST THE DAILY BUDGET, where the edition tells it (the slot of
// edition-slots.ts): the amount, its meter, and what it is measured against. The day's sentence
// says the cost; only this box says the limit.
import { useTranslation } from 'react-i18next'
import { Meter } from '@/components/ui/meter'
import type { DailyBudgetFigure } from '@/features/edition-slots'
import { cn } from '@/lib/utils'
import { HomeBox } from './home-box'
import './i18n'

export function DayBudget({ budget }: { budget: DailyBudgetFigure }) {
  const { t } = useTranslation('home')
  return (
    <HomeBox
      title={t('overview.today')}
      tone={budget.over ? 'bad' : budget.warn ? 'warn' : undefined}
    >
      <div className="flex flex-col gap-1.5 px-4 pb-4">
        <p className="flex flex-wrap items-baseline justify-between gap-x-3">
          <span className="text-body text-text-2">{budget.label}</span>
          <span
            className={cn(
              'text-body-l font-semibold tabular-nums text-text',
              budget.over && 'text-danger',
            )}
          >
            {budget.value}
          </span>
        </p>
        {budget.percent !== null ? (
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
          <p className="text-caption text-text-2 [overflow-wrap:anywhere]">
            {budget.caption}
          </p>
        ) : null}
      </div>
    </HomeBox>
  )
}
