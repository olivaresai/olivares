// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE LICENSE ON OVERVIEW: the edition the live license entitles, whom it is made out to and
// when it runs out, from the server-info read the shell already makes (no read of its own). It
// warns as the shell's expiry notice does (license-warning.ts), to the same people (a system or
// tenant administrator), and opens Settings › Edition for whoever may open it (system:admin).
// The page puts it last while there is nothing to do about it, and first when there is
// (`attention`). A Community console has no license to tell and draws nothing.
import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'
import { StatusChip } from '@/components/ui/status-chip'
import { licenseWarning } from '@/features/console/license-warning'
import { useAuth } from '@/lib/auth/context'
import type { ServerInfo } from '@/lib/api/types'
import { editionName } from '@/lib/edition'
import { formatCalendarDate } from '@/lib/format'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { HomeBox, HomeBoxLink } from './home-box'
import './i18n'

const EDITION_SETTINGS = '/settings?section=edition'

/** The license's one line and its tone: the shell's expiry rule (license-warning.ts), then the
 * lifecycle (none | invalid | valid | expired | perpetual). */
function licenseLine(
  license: ServerInfo['license'],
  now: number,
  t: TFunction,
  lang: string,
): { caption: string; tone: 'ok' | 'warn' | 'bad' } {
  const end = license.paid_through ?? license.expires_at
  const on = (iso?: string) => ({ date: formatCalendarDate(iso, lang) })
  if (license.status === 'none')
    return { caption: t('home:admin.license.none'), tone: 'warn' }
  switch (licenseWarning(license, now)) {
    case 'expired':
      return { caption: t('home:admin.license.expired', on(end)), tone: 'bad' }
    case 'grace':
      return {
        caption: t('home:admin.license.grace', on(license.grace_until)),
        tone: 'warn',
      }
    case 'expiring':
      return {
        caption: t('home:admin.license.expiring', on(end)),
        tone: 'warn',
      }
  }
  if (license.status !== 'valid' && license.status !== 'perpetual')
    return { caption: t('home:admin.license.invalid'), tone: 'bad' }
  return {
    caption:
      end && license.status === 'valid'
        ? t('home:admin.license.validUntil', on(end))
        : t('home:admin.license.valid'),
    tone: 'ok',
  }
}

/** What the box says, or null where it is not drawn: a console that is not the licensed build
 * (it names itself "enterprise", lib/edition.ts), or a person who administers neither the
 * server nor the organization. */
function useLicenseFacts() {
  const { t, i18n } = useTranslation(['home', 'settings'])
  const { can } = useAuth()
  const info = useServerInfo()
  if (!info.isSuccess || info.data.edition !== 'enterprise') return null
  if (!can('system:admin') && !can('tenant:admin')) return null
  const { license, edition, licensed_edition: licensed } = info.data
  return {
    ...licenseLine(license, info.dataUpdatedAt, t, i18n.language),
    name:
      license.status === 'none'
        ? t('home:admin.license.noLicense')
        : editionName(edition, t, licensed),
    licensee: license.status === 'none' ? '' : license.licensee,
    href: can('system:admin') ? EDITION_SETTINGS : undefined,
  }
}

/** Whether the license asks for something: missing, not valid, expired, in grace or about to
 * expire. The page then opens with it. */
export function useLicenseAttention(): boolean {
  const facts = useLicenseFacts()
  return facts !== null && facts.tone !== 'ok'
}

export function LicenseBox() {
  const { t } = useTranslation('home')
  const facts = useLicenseFacts()
  if (!facts) return null
  return (
    <HomeBox
      data-testid="home-license"
      title={t('admin.license.label')}
      tone={facts.tone === 'ok' ? undefined : facts.tone}
      end={
        facts.href ? (
          <HomeBoxLink href={facts.href}>{t('admin.license.open')}</HomeBoxLink>
        ) : undefined
      }
    >
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 pb-4">
        <div className="min-w-0 flex-1">
          <p className="text-body-l font-semibold text-text">{facts.name}</p>
          {facts.licensee ? (
            <p className="text-caption text-text-2 [overflow-wrap:anywhere]">
              {t('admin.license.licensedTo', { name: facts.licensee })}
            </p>
          ) : null}
        </div>
        <StatusChip tone={facts.tone} className="whitespace-normal">
          {facts.caption}
        </StatusChip>
      </div>
    </HomeBox>
  )
}
