// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE AGENT'S PAGE, where the session's conversation was: the way back over it, one agent at
// a time, and the agent's own conversation as its tool writes it, drawn by the conversation
// every session has (session-conversation.tsx) and fed by the agent's stream
// (subagent-stream.ts). Nobody writes to an agent, so there is no message box. What the agent
// holds (its model, context, skills and servers) is its card in the side panel's Agents tab
// (session-lineage.tsx). Where the tool keeps no conversation for each agent (Codex), the
// page says so and shows what is known: what it answered and the agents it started.
import { useEffect, useMemo, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { readsAgentTranscripts } from '@/features/agentops/provider-contract'
import type { ActivityAgentDTO, RunDTO } from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { StateGlyph, elapsed, stateWord, summaryOf } from './activity-parts'
import { AgentSilence } from './agent-silence'
import { ConversationPath } from './conversation-path'
import { MarkdownText } from './markdown-text'
import {
  AgentTree,
  agentFacts,
  agentForest,
  agentName,
  agentPath,
} from './session-agent-tree'
import { SessionConversation } from './session-conversation'
import { useConversationTasks } from './use-conversation-tasks'
import './i18n'

/**
 * The agent the address opens (`agentInAddress`), among the agents of the session in front:
 * null where it names none or none of this session's; without an `agent` until the first
 * read says whether it is one.
 */
export function useOpenedAgent(
  run: RunDTO | undefined,
  toolUseId: string | undefined,
): { agents: ActivityAgentDTO[]; agent?: ActivityAgentDTO } | null {
  const { activeTenant } = useAuth()
  const activity = useConversationTasks(run, activeTenant, !!toolUseId)
  if (!toolUseId) return null
  const agents = activity.data?.agents ?? []
  const agent = agents.find((a) => a.tool_use_id === toolUseId)
  return agent || activity.isLoading ? { agents, agent } : null
}

/** Keyed by its agent where it is mounted: another agent is another page. */
export function AgentPage({
  run,
  agents,
  agent,
  onOpen,
}: {
  run: RunDTO
  agents: readonly ActivityAgentDTO[]
  agent: ActivityAgentDTO
  /** Opens another agent of the session, or the session itself. */
  onOpen: (toolUseId: string | undefined) => void
}) {
  const { t } = useTranslation('sessions')
  const forest = useMemo(() => agentForest(agents), [agents])
  const above = agentPath(forest, agent).slice(0, -1)
  const parent = above[above.length - 1]
  const name = agentName(t, agent)
  const time = elapsed(agent)
  // The keyboard comes with the person when what it was on (a row of the thread, a step of
  // the way) left with the page before. In the side panel's tree it stays where it is.
  const heading = useRef<HTMLHeadingElement | null>(null)
  useEffect(() => {
    const held = document.activeElement
    if (!held || held === document.body) heading.current?.focus()
  }, [])
  const kept = readsAgentTranscripts(run)
  return (
    <section
      data-testid="agent-view"
      aria-label={name}
      className="flex min-h-0 flex-1 flex-col"
    >
      <ConversationPath
        label={t('agentView.path')}
        back={{
          label: parent
            ? t('agentView.back', { name: agentName(t, parent) })
            : t('agentView.backToSession'),
          open: () => onOpen(parent?.tool_use_id),
        }}
        steps={[
          {
            key: 'session',
            label: t('agentView.session'),
            open: () => onOpen(undefined),
          },
          ...above.map((step) => ({
            key: step.tool_use_id,
            label: agentName(t, step),
            title: agentName(t, step),
            open: () => onOpen(step.tool_use_id),
          })),
        ]}
        facts={
          <>
            <span>{stateWord(t, agent.state)}</span>
            {time ? <span>· {time}</span> : null}
          </>
        }
      >
        <h2
          ref={heading}
          tabIndex={-1}
          title={name}
          className="flex min-w-0 items-center gap-1.5 rounded-sm text-body font-medium text-text outline-none focus-ring"
        >
          <StateGlyph state={agent.state} />
          <span className="min-w-0 truncate">{name}</span>
        </h2>
      </ConversationPath>
      {kept && agent.agent_id ? (
        <SessionConversation run={run} agent={agent} />
      ) : (
        <div className="min-h-0 flex-1 overflow-y-auto">
          <div className="mx-auto flex w-full max-w-[780px] flex-col gap-4 px-4 py-4">
            <AgentSilence run={run} why={kept ? 'unnamed' : 'unsupported'} />
            <AgentKnown agent={agent} agents={agents} onOpen={onOpen} />
          </div>
        </div>
      )}
    </section>
  )
}

/** What is known of an agent whose conversation is not: its figures, what it answered and
 * the agents it started. */
function AgentKnown({
  agent,
  agents,
  onOpen,
}: {
  agent: ActivityAgentDTO
  agents: readonly ActivityAgentDTO[]
  onOpen: (toolUseId: string) => void
}) {
  const { t } = useTranslation('sessions')
  const facts = agentFacts(t, agent)
  const answered = summaryOf(agent, agent.description ?? '')
  return (
    <>
      {facts.length ? (
        <p className="text-caption tabular-nums text-text-2">
          {facts.join(' · ')}
        </p>
      ) : null}
      {answered ? (
        <div
          data-testid="agent-result"
          className="text-body-l text-text [overflow-wrap:anywhere]"
        >
          <MarkdownText text={answered} />
        </div>
      ) : null}
      <AgentTree
        agents={agents}
        under={agent}
        onOpen={onOpen}
        label={t('agentView.agentsOf', { name: agentName(t, agent) })}
        itemTestId="agent-child"
      />
    </>
  )
}
