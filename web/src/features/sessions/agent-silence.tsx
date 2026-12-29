// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHY AN AGENT'S PAGE HAS NO CONVERSATION, in one sentence. None of them is a fault of the
// page, so none is an alert; only a read the engine refused offers to ask again.
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { toolName } from '@/lib/api/sessions/engine-tools'
import type { RunDTO } from '@/lib/api/sessions/types'
import './i18n'

const WORDS = {
  unsupported: 'agentView.noTranscript',
  unnamed: 'agentView.notNamed',
  waiting: 'agentView.awaitingTranscript',
  empty: 'agentView.noTurns',
  missing: 'agentView.notHere',
  refused: 'activity.agentFailed',
} as const

const TEST_ID = {
  unsupported: 'agent-no-transcript',
  unnamed: 'agent-not-named',
  waiting: 'agent-awaiting-transcript',
  empty: 'agent-no-turns',
  missing: 'agent-not-here',
  refused: 'agent-refused',
} as const

export function AgentSilence({
  run,
  why,
  onRetry,
}: {
  run: RunDTO
  why: keyof typeof WORDS
  onRetry?: () => void
}) {
  const { t } = useTranslation(['sessions', 'common'])
  return (
    <div className="flex flex-col items-start gap-2 py-2">
      <p
        role="status"
        data-testid={TEST_ID[why]}
        className="text-body text-text-2"
      >
        {t(WORDS[why], { tool: toolName(run.provider_driver ?? '') })}
      </p>
      {why === 'refused' && onRetry ? (
        <Button variant="secondary" size="sm" onClick={onRetry} offlineOk>
          {t('common:actions.retry')}
        </Button>
      ) : null}
    </div>
  )
}
