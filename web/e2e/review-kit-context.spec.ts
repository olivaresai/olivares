// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A review picture pins its time zone and locale whatever the capture host's own are: Settings writes
// the zone it reads, and dates and numbers follow the locale. Run this spec under another zone and
// language (TZ=Europe/Madrid LANG=es_ES.UTF-8) and the page must still read UTC and en-US through the
// kit's REVIEW_CONTEXT, the options console-review-captures.spec.ts spreads into its test.use.
import { expect, test } from '@playwright/test'
import { REVIEW_CONTEXT } from './review-kit'

test.use({ ...REVIEW_CONTEXT })

test('a review picture reads UTC and en-US whatever the host runs in', async ({
  page,
}) => {
  await page.setContent('<!doctype html><html><body>zone</body></html>')
  const seen = await page.evaluate(() => ({
    zone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    language: navigator.language,
  }))
  expect(seen).toEqual({ zone: 'UTC', language: 'en-US' })
})
