// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { KeptText } from '@/lib/kept-text'
import { Button } from './button'

/**
 * Keeps what a person types in one field and, when the field opens with text kept from
 * before, offers it. Nothing is put in by itself: until the person chooses, what they
 * type is kept after the old text, so neither replaces the other. `value` is what the
 * field shows, where its owner holds it: text it already shows is not offered.
 */
export function useKeptOffer(
  kept: KeptText,
  value: string | undefined,
  put: (text: string) => void,
): { typed: (text: string) => void; offer: ReactNode } {
  const opened = () => ({ key: kept.key, old: kept.read(), newer: '' })
  const [state, setState] = useState(opened)
  // Another thing in the same field (another file, another engine) has its own text.
  if (state.key !== kept.key) setState(opened)
  const old = state.key === kept.key && state.old !== value ? state.old : ''
  const both = (newer: string) => [old, newer].filter(Boolean).join('\n\n')
  const keep = (text: string) => {
    kept.write(text)
    setState({ key: kept.key, old: '', newer: text })
  }
  return {
    typed: (newer) => {
      kept.write(both(newer))
      setState({ key: kept.key, old, newer })
    },
    offer: old ? (
      <KeptOffer
        onRestore={() => {
          const text = both(state.newer)
          put(text)
          // Last: putting it in may be heard as typing.
          keep(text)
        }}
        onDiscard={() => keep(state.newer)}
      />
    ) : null,
  }
}

/** The one choice over text a person typed and did not send: bring it back, or discard it. */
export function KeptOffer({
  onRestore,
  onDiscard,
}: {
  onRestore: () => void
  onDiscard: () => void
}) {
  const { t } = useTranslation('common')
  return (
    <div
      data-testid="kept-text"
      className="flex flex-wrap items-center gap-x-2 gap-y-1 text-caption text-text-2"
    >
      <span className="min-w-0 flex-1 basis-48">{t('kept.unsent')}</span>
      <Button
        type="button"
        variant="secondary"
        size="sm"
        onClick={onRestore}
        offlineOk
      >
        {t('kept.restore')}
      </Button>
      <Button
        type="button"
        variant="ghost"
        size="sm"
        onClick={onDiscard}
        offlineOk
      >
        {t('kept.discard')}
      </Button>
    </div>
  )
}
