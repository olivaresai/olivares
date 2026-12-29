// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { BoxedListRow } from '@/components/ui/boxed-list'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ApiError } from '@/lib/api/errors'

/** What a form says beside the value that was not saved; the notice of the failed request tells
 * why. A step-up still waiting for the person is a question, not a failure. */
export function NotSaved({ error }: { error: unknown }) {
  const { t } = useTranslation('settings')
  if (!error || (error instanceof ApiError && error.isStepUpRequired))
    return null
  return (
    <p role="alert" className="text-caption text-bad">
      {t('notSaved')}
    </p>
  )
}

/** Gives a changed setting back its default. Its name is the text it shows, and then what it
 * resets: whoever speaks to the page says what they see (WCAG 2.5.3). */
export function ChangedReset({
  show,
  onReset,
  label,
}: {
  show: boolean
  onReset: () => void
  /** What it resets: the name of its row. */
  label?: string
}) {
  const { t } = useTranslation('settings')
  if (!show) return null
  return (
    <button
      type="button"
      onClick={onReset}
      aria-label={label && `${t('changedReset')}: ${label}`}
      className="inline-flex items-center gap-1 text-caption font-medium text-text underline underline-offset-[3px]"
    >
      {t('changedReset')}
    </button>
  )
}

export function SettingsRow({
  name,
  description,
  changed = false,
  onReset,
  control,
  descriptionId,
  error,
}: {
  name: string
  description: string
  /** A row with no default to return to passes neither. */
  changed?: boolean
  onReset?: () => void
  control: ReactNode
  /** The sentence's id, for a control it describes (`aria-describedby`). */
  descriptionId?: string
  /** The failed save of this row's value: the row says it was not saved. */
  error?: unknown
}) {
  return (
    <BoxedListRow className="grid grid-cols-1 sm:grid-cols-[minmax(0,1fr)_auto]">
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-2 text-body font-medium text-text">
          <span>{name}</span>
          {onReset ? (
            <ChangedReset show={changed} onReset={onReset} label={name} />
          ) : null}
        </div>
        {description ? (
          <p id={descriptionId} className="text-caption text-text-2">
            {description}
          </p>
        ) : null}
        <NotSaved error={error} />
      </div>
      <div className="justify-self-start sm:justify-self-end">{control}</div>
    </BoxedListRow>
  )
}
