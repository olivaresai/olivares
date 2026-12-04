// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
import { useTranslation } from 'react-i18next'
import { AppLink } from '@/components/ui/app-link'

/** The existing backup and restore flow is the recovery point for either update path. */
export function BackupBeforeUpdate() {
  const { t } = useTranslation('settings')
  return (
    <div className="flex flex-col gap-2">
      <p>{t('updates.backup.prompt')}</p>
      <div className="flex flex-wrap gap-x-4 gap-y-2">
        <AppLink
          href="/backups"
          className="inline-flex min-h-6 items-center underline underline-offset-2"
        >
          {t('updates.backup.create')}
        </AppLink>
        <a
          href="https://docs.olivares.ai/how-to/upgrade-and-rollback/"
          target="_blank"
          rel="noreferrer"
          className="inline-flex min-h-6 items-center underline underline-offset-2"
        >
          {t('updates.backup.rollback')}
        </a>
      </div>
    </div>
  )
}
