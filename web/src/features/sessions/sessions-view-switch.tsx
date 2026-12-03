// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// LIST / COCKPIT (V9): the two views of a person's sessions, one switch apart. The
// switch is drawn only where the edition holds the cockpit (it is Engineer's page): the
// Sessions header takes the cockpit's page from the Sessions place's own pages, which
// list it only where the edition holds it, and the cockpit page draws the same switch with
// Cockpit chosen. A Community console that has no cockpit draws none.
import { useTranslation } from 'react-i18next'
import { Segmented } from '@/components/ui/segmented'
import './i18n'

export type SessionsViewChoice = 'list' | 'cockpit'

export function SessionsViewSwitch({
  value,
  onChange,
  className,
}: {
  value: SessionsViewChoice
  onChange: (value: SessionsViewChoice) => void
  className?: string
}) {
  const { t } = useTranslation('sessions')
  return (
    <Segmented<SessionsViewChoice>
      size="sm"
      aria-label={t('viewSwitch.label')}
      className={className}
      value={value}
      onValueChange={(next) => {
        if (next !== value) onChange(next)
      }}
      options={[
        { value: 'list', label: t('viewSwitch.list') },
        { value: 'cockpit', label: t('viewSwitch.cockpit') },
      ]}
    />
  )
}
