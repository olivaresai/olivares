// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'

/**
 * The ids, versions and keys a person needs only to report a problem or to follow a record in
 * the audit log. They stay on the screen, closed, so the lines that say what happens come first.
 */
export function TechnicalDetails({
  className,
  children,
}: {
  className?: string
  children: ReactNode
}) {
  const { t } = useTranslation('common')
  return (
    <details
      data-slot="technical-details"
      className={cn('text-caption text-text-2', className)}
    >
      <summary className="w-fit cursor-pointer rounded-ctl outline-none focus-ring">
        {t('ui.technicalDetails')}
      </summary>
      <div className="mt-2 flex flex-col gap-2">{children}</div>
    </details>
  )
}
