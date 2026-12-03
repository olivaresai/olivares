// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { beforeAll } from 'vitest'

import i18n, { i18nReady, LANGUAGE_CODES } from '@/lib/i18n'
import { installDictionaryFetch } from './dictionary-fetch'

/**
 * A test file that reads a language other than English loads every language of every
 * namespace it registered, once, before its first test. The global setup loads English only
 * (src/test/languages.test.ts), so a file that never reads another language does not pay for
 * the other ten. Also works in Node tests without jsdom by installing the lazy dictionary
 * fetch shim before loading languages.
 */
export function withEveryLanguage(): void {
  // Install synchronously so tests that top-level await i18n.loadLanguages(...)
  // (such as parity.test.ts and plural-counts.test.ts) resolve dictionaries in Node too.
  installDictionaryFetch()
  beforeAll(async () => {
    await i18nReady
    await i18n.loadLanguages([...LANGUAGE_CODES])
  })
}
