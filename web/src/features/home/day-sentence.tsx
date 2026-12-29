// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE DAY IN ONE SENTENCE, under the greeting: how many things wait for the person, how many
// sessions work, what today's sessions cost, and how many failed or were refused when any did.
// Each fact is a sentence of its own, so a language orders its words as it needs. A fact the
// page has no answer for is left out, never a zero; each one opens the page it comes from where
// the person may open it.
import { useTranslation } from 'react-i18next'
import { AppLink } from '@/components/ui/app-link'
import { formatMicroUsd } from '@/lib/format'
import './i18n'

export function DaySentence({
  waiting,
  working,
  costMicroUsd,
  failed,
  refused,
  links = {},
}: {
  /** What Needs you counts; null while that count is not known. */
  waiting: number | null
  /** The sessions at work now; null where the runs are not read. */
  working: number | null
  /** What today's sessions reported they cost; null where Usage does not open or none did. */
  costMicroUsd: number | null
  /** The sessions that failed today; null while a page cut short makes it a floor. */
  failed: number | null
  /** The tool calls the policy refused today; null where the page cannot read it. */
  refused: number | null
  /** The page each fact comes from, where the person may open it. */
  links?: { sessions?: string; usage?: string; audit?: string }
}) {
  const { t } = useTranslation('home')
  const facts: { key: string; text: string; href?: string; tone?: string }[] =
    []
  if (waiting !== null)
    facts.push({
      key: 'waiting',
      text:
        waiting > 0
          ? t('day.waiting', { count: waiting })
          : t('day.nothingWaits'),
      tone: waiting > 0 ? 'font-medium text-warning' : undefined,
    })
  if (working !== null)
    facts.push({
      key: 'working',
      text:
        working > 0 ? t('day.working', { count: working }) : t('day.noneWorks'),
      href: working > 0 ? links.sessions : undefined,
    })
  if (costMicroUsd)
    facts.push({
      key: 'cost',
      text: t('day.cost', { amount: formatMicroUsd(costMicroUsd) }),
      href: links.usage,
    })
  if (failed)
    facts.push({
      key: 'failed',
      text: t('day.failed', { count: failed }),
      href: links.sessions,
      tone: 'text-danger',
    })
  if (refused)
    facts.push({
      key: 'refused',
      text: t('day.refused', { count: refused }),
      href: links.audit,
    })
  if (facts.length === 0) return null
  return (
    <p
      data-testid="home-day"
      className="max-w-[72ch] text-body-l tabular-nums text-text-2"
    >
      {facts.map((fact, i) => (
        <span key={fact.key} data-fact={fact.key} className={fact.tone}>
          {i > 0 ? ' ' : null}
          {fact.href ? (
            <AppLink
              href={fact.href}
              className="rounded-sm outline-none hover:underline focus-ring"
            >
              {fact.text}
            </AppLink>
          ) : (
            fact.text
          )}
        </span>
      ))}
    </p>
  )
}
