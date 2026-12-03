// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'

import i18n from '@/lib/i18n'

// The global setup loads English only: a test file that reads another language says so with
// withEveryLanguage() (src/test/languages.ts). Loading all eleven languages for every one of
// the suite's files was paid by the files that never read one.
describe('the global test setup', () => {
  it('holds English, and no other language a file did not ask for', () => {
    expect(i18n.hasResourceBundle('en', 'common')).toBe(true)
    expect(i18n.hasResourceBundle('es', 'common')).toBe(false)
    expect(i18n.hasResourceBundle('ja', 'nav')).toBe(false)
  })
})
