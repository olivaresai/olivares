// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE AGENTS A SESSION SPAWNED, in its Details: the tree of them to any depth, each with its
// state and one line of what it answered, and the total (DESIGN-CONSOLE §4.9). The same read
// the Activity tab makes (session-activity.tsx), shared through its cache; a row opens that
// agent's own view (session-agent-tree.tsx).
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { BoxedList } from '@/components/ui/boxed-list'
import type { RunDTO } from '@/lib/api/sessions/types'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { formatInt, formatTokens } from '@/lib/format'
import { AgentTree } from './session-agent-tree'
import { useConversationTasks } from './use-conversation-tasks'
import './i18n'

export function SessionSubagents({
  run,
  onOpen,
}: {
  run: RunDTO
  /** Opens one agent's own view (its tool_use_id). */
  onOpen: (toolUseId: string) => void
}) {
  const { t } = useTranslation('sessions')
  const { activeTenant } = useAuth()
  const query = useConversationTasks(run, activeTenant)
  // The engine's 4xx: it does not show this session's activity (another tool, a session
  // that held secrets) and the Activity tab says why, so the group stays out. Any other
  // failure (the network, a 5xx) is a read that failed: said here, with Retry.
  const refused = query.error instanceof ApiError && query.error.status < 500
  if (query.isError && !refused)
    return (
      <section data-testid="context-subagents">
        <h3 className="text-caption font-medium text-foreground">
          {t('context.subagents')}
        </h3>
        <QueryErrorState
          error={query.error}
          retry={() => void query.refetch()}
          title={t('activity.failed')}
          className="mt-1"
        />
      </section>
    )
  const agents = query.data?.agents ?? []
  if (!agents.length) return null
  const finished = agents.filter((a) => a.state === 'completed').length
  const tokens = agents.reduce((sum, a) => sum + (a.tokens ?? 0), 0)
  return (
    <section data-testid="context-subagents">
      <h3 className="flex items-baseline gap-2 text-caption font-medium text-foreground">
        {t('context.subagents')}
        <span className="ml-auto font-normal tabular-nums text-muted-foreground">
          {t('context.subagentsTotal', {
            finished: formatInt(finished),
            total: formatInt(agents.length),
            tokens: formatTokens(tokens),
          })}
        </span>
      </h3>
      <BoxedList className="mt-1">
        <div className="px-2 py-1">
          <AgentTree
            agents={agents}
            onOpen={onOpen}
            label={t('context.subagents')}
            itemTestId="context-subagent"
          />
        </div>
      </BoxedList>
    </section>
  )
}
