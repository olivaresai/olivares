// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useTranslation } from 'react-i18next'
import { Well } from '@/components/ui/well'
import './i18n'

/** How many of its last lines a call that still runs shows. */
const LIVE_LINES = 6

/**
 * THE LAST LINES OF THE CALL AT WORK, in the well machine text stands in, with a cursor where
 * the next ones come. The cursor stands still: the clock of the line above says that it works.
 * The thread is a log a screen reader reads out, so the output that comes is not announced.
 */
export function LiveOutput({ text }: { text: string }) {
  const { t } = useTranslation('sessions')
  const lines = text.trimEnd().split('\n').slice(-LIVE_LINES).join('\n')
  return (
    <div aria-live="off" className="px-2 py-1">
      <Well data-testid="live-output" label={t('conversation.call.result')}>
        {lines}
        <span
          aria-hidden
          data-slot="cursor"
          className="ms-0.5 inline-block h-3.5 w-1.75 bg-text-2 align-text-bottom"
        />
      </Well>
    </div>
  )
}
