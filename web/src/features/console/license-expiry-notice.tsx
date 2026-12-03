// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
import { ShieldAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { AppLink } from '@/components/ui/app-link'
import { useAuth } from '@/lib/auth/context'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { currentLanguage } from '@/lib/i18n'
import { licenseWarning } from './license-warning'
import './i18n'

/** Non-sensitive signed dates reach every admin through the existing server-info read. */
export function LicenseExpiryNotice() {
  const { t } = useTranslation('console')
  const { can } = useAuth()
  const info = useServerInfo({ refetchInterval: 60_000 })
  if (!can('system:admin') && !can('tenant:admin')) return null
  if (!info.isSuccess || info.isError || !info.data.license) return null
  const license = info.data.license
  const warning = licenseWarning(license, info.dataUpdatedAt)
  if (!warning) return null
  // «Expiring» is a licence renewed by file: the installed file stops at expires_at.
  const date =
    warning === 'grace'
      ? license.grace_until
      : warning === 'expiring'
        ? license.expires_at
        : (license.paid_through ?? license.expires_at)
  return (
    <aside
      role="status"
      className="flex shrink-0 flex-wrap items-start gap-2 border-b border-warning/30 bg-warning/5 px-4 py-2 text-body text-text"
      data-slot="license-expiry-notice"
    >
      <ShieldAlert
        className="mt-0.5 size-4 shrink-0 text-warning"
        aria-hidden
      />
      <div className="min-w-0 flex-1">
        <p>
          {t(`license.notice.${warning}`, {
            date: date
              ? new Date(date).toLocaleDateString(currentLanguage())
              : '—',
          })}
        </p>
        {warning === 'expired' && (
          <p className="text-caption text-text-2">
            {license.grace_until
              ? t('license.notice.grace', {
                  date: new Date(license.grace_until).toLocaleDateString(
                    currentLanguage(),
                  ),
                })
              : t('license.notice.noGrace')}
          </p>
        )}
      </div>
      {can('system:admin') && (
        <AppLink
          href="/settings?section=edition"
          className="inline-flex min-h-6 shrink-0 items-center underline underline-offset-2"
        >
          {t('license.notice.review')}
        </AppLink>
      )}
    </aside>
  )
}
