// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { ShieldAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { CodeLine } from '@/components/ui/code-line'
import { Notice } from '@/components/ui/notice'
import {
  formatSELinuxFolderDescription,
  selinuxFolderRefusal,
} from '@/lib/api/errors'

/**
 * Visible inline refusal when host SELinux enforcing policy denies access to a
 * folder on disk: explains the label mismatch in the reader's language and shows
 * the exact copyable `semanage` / `restorecon` command instead of a generic
 * "Not authorized" or "could not load" error.
 */
export function SELinuxFolderRefusalAlert({
  error,
  onRetry,
  className,
}: {
  error: unknown
  onRetry?: () => void
  className?: string
}) {
  const { t } = useTranslation(['errors', 'common'])
  const refusal = selinuxFolderRefusal(error)
  if (!refusal) return null
  const description = formatSELinuxFolderDescription(refusal, t)
  return (
    <Notice
      tone="warn"
      role="alert"
      data-testid="selinux-folder-refusal"
      icon={<ShieldAlert />}
      action={
        onRetry ? (
          <Button variant="secondary" size="sm" onClick={onRetry}>
            {t('common:actions.retry')}
          </Button>
        ) : undefined
      }
      className={className}
    >
      <div className="flex w-full min-w-0 flex-col gap-2">
        <p className="font-medium text-text">
          {t('errors:selinuxFolder.title')}
        </p>
        <p className="text-text-2 [overflow-wrap:anywhere]">{description}</p>
        {refusal.command && (
          <CodeLine
            command={refusal.command}
            label={t('errors:selinuxFolder.commandLabel')}
          />
        )}
      </div>
    </Notice>
  )
}
