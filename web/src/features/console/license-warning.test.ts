// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
import { expect, it } from 'vitest'
import type { LicenseStatusDTO } from './api'
import { licenseWarning } from './license-warning'

const now = Date.parse('2026-11-09T12:00:00Z')
const license: LicenseStatusDTO = {
  edition: 'enterprise',
  hot_apply: true,
  managed_externally: false,
  status: 'valid',
  source: 'data-dir',
  expires_at: '2026-12-04T12:00:00Z',
  renewed_by: 'file',
}

it('warns thirty days ahead of the end of a licence nothing on this server renews', () => {
  expect(licenseWarning(license, now)).toBe('expiring')
  expect(
    licenseWarning({ ...license, expires_at: '2026-12-10T12:00:00Z' }, now),
  ).toBeNull()
  // The installed file stops at its effective end: a short lease ends it, whatever the paid term.
  expect(
    licenseWarning(
      {
        ...license,
        expires_at: '2026-11-10T12:00:00Z',
        paid_through: '2027-11-09T12:00:00Z',
        lease_until: '2026-11-10T12:00:00Z',
      },
      now,
    ),
  ).toBe('expiring')
  expect(licenseWarning({ ...license, status: 'grace' }, now)).toBe('grace')
  expect(licenseWarning({ ...license, status: 'expired' }, now)).toBe('expired')
  expect(licenseWarning({ ...license, status: 'invalid' }, now)).toBeNull()
})

// A monthly subscription is always within thirty days of its paid
// term. On a server that renews it with the licence service there is nothing to do, so the banner
// never asks to renew; a failed renewal shows its own notice, then grace or expired.
it('never asks to renew a licence this server renews by itself', () => {
  const connected = { ...license, renewed_by: 'service' as const }
  expect(licenseWarning(connected, now)).toBeNull()
  expect(
    licenseWarning({ ...connected, paid_through: '2026-11-10T12:00:00Z' }, now),
  ).toBeNull()
  expect(licenseWarning({ ...connected, status: 'grace' }, now)).toBe('grace')
  expect(licenseWarning({ ...connected, status: 'expired' }, now)).toBe(
    'expired',
  )
  // An engine that says nothing (an instance-lease licence not activated here) gets no banner:
  // its activation notice is the next step, never a renewal.
  expect(licenseWarning({ ...license, renewed_by: undefined }, now)).toBeNull()
})
