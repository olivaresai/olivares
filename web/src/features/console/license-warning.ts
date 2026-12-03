// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
import type { LicenseStatusDTO } from './api'

type WarningFacts = Pick<
  LicenseStatusDTO,
  'status' | 'expires_at' | 'paid_through' | 'lease_until' | 'renewed_by'
>

/**
 * The banner every administrator sees. Grace and expired always show. «Expiring» shows only for a
 * licence nothing on this server renews (renewed_by `file`), thirty days before the installed file
 * stops (`expires_at`, its effective end): the next term is a new file to install before then.
 * A licence this server renews with the licence service never asks to renew: there is nothing to
 * do, and a monthly term is always within thirty days of its end.
 * A failed renewal shows its own notice on the licence card, then grace or expired.
 */
export function licenseWarning(
  license: WarningFacts,
  now: number,
): 'expiring' | 'grace' | 'expired' | null {
  if (license.status === 'expired' || license.status === 'grace')
    return license.status
  if (license.status !== 'valid' || license.renewed_by !== 'file') return null
  const end = Date.parse(license.expires_at ?? '')
  return Number.isFinite(end) &&
    end >= now &&
    end - now <= 30 * 24 * 60 * 60 * 1000
    ? 'expiring'
    : null
}
