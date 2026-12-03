// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SEND KEYS IN THE READER'S WORDS. A language writes Enter and Ctrl as its own
// keyboards print them (German writes Strg for Ctrl), as the composer's sentences already
// do; ⌘, letters and every other name stay as the keycap.
import { useCallback } from 'react'
import { useTranslation } from 'react-i18next'

/** The reader's word for a named key, for chordHint's `name` and a lone key. */
export function useKeyName(): (key: string) => string {
  const { t } = useTranslation('common')
  return useCallback(
    (key: string) =>
      key === 'Enter'
        ? t('keys.name.enter')
        : key === 'Ctrl'
          ? t('keys.name.ctrl')
          : key,
    [t],
  )
}
