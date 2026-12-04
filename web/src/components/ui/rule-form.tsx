// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'

/**
 * RuleForm — the one rule form (the Business distribution row 5.1, owner's ruling
 * of 2026-11-17). Every page that holds rules of its own — Routine policies, Kill switch
 * rules, Circuit breaker rules — writes them in this form: what the rule applies to, when
 * it holds, what it then does, and the rule read back in the admin's words. The page keeps
 * its own fields and its own save; the form is the same on every page.
 */
export function RuleForm({
  name,
  appliesTo,
  when,
  then,
  details,
  reads,
  className,
}: {
  /** The rule's name, above the three parts. */
  name?: ReactNode
  appliesTo?: ReactNode
  when?: ReactNode
  then?: ReactNode
  /** What follows the three parts (a note, an on/off switch). */
  details?: ReactNode
  /** The rule as one sentence, read back from the fields. */
  reads?: string
  className?: string
}) {
  const { t } = useTranslation('common')
  const part = (label: string, body: ReactNode) =>
    body ? (
      <fieldset
        role="group"
        aria-label={label}
        className="flex flex-col gap-3 border-l-2 border-line pl-3"
      >
        <legend className="mb-1 text-caption font-semibold tracking-wide text-text-2 uppercase">
          {label}
        </legend>
        {body}
      </fieldset>
    ) : null
  return (
    <div data-slot="rule-form" className={cn('flex flex-col gap-4', className)}>
      {name}
      {part(t('ui.ruleForm.appliesTo'), appliesTo)}
      {part(t('ui.ruleForm.when'), when)}
      {part(t('ui.ruleForm.then'), then)}
      {details}
      {reads ? (
        <p
          data-slot="rule-reads"
          className="rounded-md bg-muted px-3 py-2 text-body text-text-2"
        >
          <span className="font-medium text-text">
            {t('ui.ruleForm.reads')}{' '}
          </span>
          {reads}
        </p>
      ) : null}
    </div>
  )
}
