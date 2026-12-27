// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect, it } from 'vitest'

const files = import.meta.glob(
  ['@/features/**/i18n/**/*.json', '@/lib/i18n/locales/**/*.json'],
  { eager: true, import: 'default' },
) as Record<string, unknown>

// The words of whoever wrote the code: a component's initials, a source file, a vow about the
// screen itself. A person reading the page needs what happens, not how it was built.
const builderWords =
  /\bPEP\b|minimal[- ]data|\bhonest(?:ly|y)?\b|\w\.(?:go|tsx?)\b|\bAsOf\b|never fabricated|deny[- ]closed/i

function entries(value: unknown, path = ''): [string, string][] {
  if (typeof value === 'string') return [[path, value]]
  if (value && typeof value === 'object')
    return Object.entries(value).flatMap(([key, child]) =>
      entries(child, path ? `${path}.${key}` : key),
    )
  return []
}

it('speaks to the person at the screen, not to whoever built it', () => {
  const failures = Object.entries(files).flatMap(([file, value]) =>
    entries(value)
      .filter(([, text]) => builderWords.test(text))
      .map(([key, text]) => `${file} ${key}: ${text}`),
  )
  expect(failures).toEqual([])
})
