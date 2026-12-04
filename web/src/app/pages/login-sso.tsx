// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import type { SsoProvider } from '@/lib/api/types'
import { isPlainOriginPath } from '@/lib/auth/return-path'
import { SSO_REFUSALS, type SsoRefusal } from './login-sso-refusal'

/** The sentence that says why the sign-in could not start, and what the administrator does
 * about it. */
export function SsoRefusalNotice({ reason }: { reason: SsoRefusal }) {
  const { t } = useTranslation('auth')
  return (
    <p className="text-body text-pretty text-text" role="alert">
      {t(SSO_REFUSALS[reason])}
    </p>
  )
}

/** The label the engine gives its default provider; any other label is the
 * operator's own name for the provider and is shown as given. */
const DEFAULT_LABEL = 'Single sign-on'

/**
 * The address one SSO button opens. The engine answers each provider with a
 * same-origin start path; the button navigates the whole page there (never a
 * fetch), always with the cookie session (`browser_session=1`, never the JSON
 * token transport), and carries the same return path the password sign-in uses.
 * Anything that would leave this origin gets no button.
 */
export function ssoStartHref(
  startUrl: unknown,
  returnTo: string | null,
  origin: string,
): string | null {
  if (!isPlainOriginPath(startUrl)) return null
  try {
    const url = new URL(startUrl, origin)
    if (url.origin !== origin) return null
    url.searchParams.set('browser_session', '1')
    if (returnTo) url.searchParams.set('return_to', returnTo)
    return url.pathname + url.search
  } catch {
    return null
  }
}

/** Under the password form: a quiet "or", then the other ways in: what the
 * page passes first (the passkey), then one button per sign-in provider the
 * engine lists. With none of them it renders nothing. */
export function SsoButtons({
  providers,
  returnTo,
  children,
}: {
  providers: SsoProvider[] | undefined
  returnTo: string | null
  children?: ReactNode
}) {
  const { t } = useTranslation('auth')
  const buttons = (providers ?? []).flatMap((p) => {
    const label = typeof p?.label === 'string' ? p.label.trim() : ''
    const href = ssoStartHref(p?.start_url, returnTo, window.location.origin)
    return label && href ? [{ label, href }] : []
  })
  if (buttons.length === 0 && !children) return null
  return (
    <div className="flex flex-col gap-4.5" data-slot="sso-sign-in">
      <div
        className="flex items-center gap-3 text-caption text-text-3"
        role="separator"
        aria-label={t('login.or')}
      >
        <span className="h-px flex-1 bg-line" aria-hidden />
        <span aria-hidden>{t('login.or')}</span>
        <span className="h-px flex-1 bg-line" aria-hidden />
      </div>
      {children}
      {buttons.map((b) => (
        <Button
          key={b.href}
          asChild
          variant="secondary"
          className="h-auto min-h-10 w-full whitespace-normal py-2"
        >
          <a href={b.href}>
            {b.label === DEFAULT_LABEL
              ? t('login.sso')
              : t('login.ssoWith', { label: b.label })}
          </a>
        </Button>
      ))}
    </div>
  )
}
