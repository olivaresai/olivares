// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE AGENTS OF A SESSION AS A TREE. The tree is the tool's: the engine reads each agent's
// parent from the tool's own records (modules/sessions/session_activity.go, agentTree) and
// this file only draws it. A row opens its agent's page (agent-page.tsx).
import { useQuery } from '@tanstack/react-query'
import { Bot, ChevronDown, ChevronRight } from 'lucide-react'
import { useId, useMemo, useState, type KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { modelName } from '@/features/agentops/model-name'
import type { ActivityAgentDTO, RunDTO } from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { formatInt, formatPercent, formatTokens } from '@/lib/format'
import { StateGlyph, elapsed, summaryOf } from './activity-parts'
import './i18n'

/** The agents by who spawned them. The engine sends only agents whose parents reach the
 * session; an agent whose parent is not in the list is drawn at the top rather than lost. */
export interface AgentForest {
  roots: ActivityAgentDTO[]
  children: (agent: ActivityAgentDTO) => ActivityAgentDTO[]
  parent: (agent: ActivityAgentDTO) => ActivityAgentDTO | undefined
  byKey: (toolUseId: string) => ActivityAgentDTO | undefined
}

export function agentForest(agents: readonly ActivityAgentDTO[]): AgentForest {
  const byId = new Map<string, ActivityAgentDTO>()
  const byKey = new Map<string, ActivityAgentDTO>()
  for (const a of agents) {
    byKey.set(a.tool_use_id, a)
    if (a.agent_id && !byId.has(a.agent_id)) byId.set(a.agent_id, a)
  }
  const parent = (a: ActivityAgentDTO) =>
    a.parent_id ? byId.get(a.parent_id) : undefined
  const kids = new Map<string, ActivityAgentDTO[]>()
  const roots: ActivityAgentDTO[] = []
  for (const a of agents) {
    const p = parent(a)
    if (!p || p === a) {
      roots.push(a)
      continue
    }
    const list = kids.get(p.tool_use_id) ?? []
    list.push(a)
    kids.set(p.tool_use_id, list)
  }
  return {
    roots,
    children: (a) => kids.get(a.tool_use_id) ?? [],
    parent,
    byKey: (k) => byKey.get(k),
  }
}

/** The agent's line of parents, the session's own agent first, the agent last. */
export function agentPath(
  forest: AgentForest,
  agent: ActivityAgentDTO,
): ActivityAgentDTO[] {
  const path = [agent]
  const seen = new Set([agent.tool_use_id])
  for (let p = forest.parent(agent); p && !seen.has(p.tool_use_id);) {
    seen.add(p.tool_use_id)
    path.unshift(p)
    p = forest.parent(p)
  }
  return path
}

export function agentName(t: TFunction, agent: ActivityAgentDTO): string {
  return agent.description || agent.type || t('activity.agent')
}

/** An agent's figures on one line: its model, effort, tokens, tool calls and the share of
 * its own window its context holds. */
export function agentFacts(t: TFunction, agent: ActivityAgentDTO): string[] {
  const c = agent.context
  const model = c?.model || agent.model
  const percent = c?.context_percent
  return [
    // The model by its name («Claude Haiku 5.5»), as the session's own line says it.
    model ? modelName(model) : null,
    c?.effort
      ? t(`agentops:effort.${c.effort}`, { defaultValue: c.effort })
      : null,
    agent.tokens
      ? t('agentView.tok', { value: formatTokens(agent.tokens) })
      : null,
    agent.tool_uses
      ? t('activity.toolUses', {
          count: agent.tool_uses,
          n: formatInt(agent.tool_uses),
        })
      : null,
    percent != null
      ? t('agentView.ofWindow', { percent: formatPercent(percent) })
      : null,
  ].filter((f): f is string => !!f)
}

/** The rows on screen, in order: the walk of a roving tabindex (WAI-ARIA tree). */
function visibleRows(from: HTMLElement): HTMLElement[] {
  const tree = from.closest('[role="tree"]')
  return tree
    ? Array.from(tree.querySelectorAll<HTMLElement>('[role="treeitem"]'))
    : []
}

const levelOf = (row: HTMLElement) => Number(row.getAttribute('aria-level'))

/**
 * The tree of agents, to any depth: each with its state, its name, its one-line result and
 * its figures. A row opens the agent's view (click, Enter or Space); a branch folds with its
 * chevron or the arrow keys. `under` draws only the agents one agent spawned.
 */
export function AgentTree({
  agents,
  under,
  onOpen,
  label,
  itemTestId = 'agent-tree-item',
  compact = false,
}: {
  agents: readonly ActivityAgentDTO[]
  under?: ActivityAgentDTO
  onOpen: (toolUseId: string) => void
  label: string
  itemTestId?: string
  /** One line for each agent, its state, name and time, where many trees share a screen (the
   * cockpit's cards); its result, not drawn, is the row's description. */
  compact?: boolean
}) {
  const forest = useMemo(() => agentForest(agents), [agents])
  const top = under ? forest.children(under) : forest.roots
  const [active, setActive] = useState<string | null>(null)
  const tabStop =
    active && forest.byKey(active) ? active : (top[0]?.tool_use_id ?? '')
  if (!top.length) return null
  return (
    <div role="tree" aria-label={label} className="flex min-w-0 flex-col">
      {top.map((agent, i) => (
        <AgentTreeItem
          key={agent.tool_use_id}
          agent={agent}
          forest={forest}
          level={1}
          setSize={top.length}
          position={i + 1}
          onOpen={onOpen}
          tabStop={tabStop}
          onActive={setActive}
          testId={itemTestId}
          seen={new Set()}
          compact={compact}
        />
      ))}
    </div>
  )
}

function AgentTreeItem({
  agent,
  forest,
  level,
  setSize,
  position,
  onOpen,
  tabStop,
  onActive,
  testId,
  seen,
  compact,
}: {
  agent: ActivityAgentDTO
  forest: AgentForest
  level: number
  setSize: number
  position: number
  onOpen: (toolUseId: string) => void
  tabStop: string
  onActive: (toolUseId: string) => void
  testId: string
  seen: ReadonlySet<string>
  compact: boolean
}) {
  const { t } = useTranslation('sessions')
  const [expanded, setExpanded] = useState(true)
  const nameId = useId()
  const typeId = useId()
  const timeId = useId()
  const lineId = useId()
  const factsId = useId()
  const stateId = useId()
  const path = new Set(seen).add(agent.tool_use_id)
  const kids = forest
    .children(agent)
    .filter((child) => !path.has(child.tool_use_id))
  const name = agentName(t, agent)
  const summary = summaryOf(agent, agent.description ?? '')
  const time = elapsed(agent)
  const facts = compact ? [] : agentFacts(t, agent)
  // Compact, the row is the agent's name and its time: the type («general-purpose» on most
  // rows of a Claude Code session) would take the width the name needs, and the agent's own
  // view says it.
  const type = !compact && agent.description ? agent.type : undefined
  const open = () => onOpen(agent.tool_use_id)
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.target !== event.currentTarget) return
    const rows = visibleRows(event.currentTarget)
    const at = rows.indexOf(event.currentTarget)
    const go = (target: HTMLElement | undefined) => {
      if (!target) return
      event.preventDefault()
      target.focus()
    }
    switch (event.key) {
      case 'ArrowDown':
        go(rows[at + 1])
        break
      case 'ArrowUp':
        go(rows[at - 1])
        break
      case 'Home':
        go(rows[0])
        break
      case 'End':
        go(rows[rows.length - 1])
        break
      case 'ArrowRight': {
        if (!kids.length) break
        event.preventDefault()
        const next = rows[at + 1]
        if (!expanded) setExpanded(true)
        else if (next && levelOf(next) > level) go(next)
        break
      }
      case 'ArrowLeft': {
        event.preventDefault()
        if (expanded && kids.length) setExpanded(false)
        else
          go(
            rows
              .slice(0, at)
              .reverse()
              .find((r) => levelOf(r) < level),
          )
        break
      }
      case 'Enter':
      case ' ':
        event.preventDefault()
        open()
        break
    }
  }
  return (
    <div className="min-w-0">
      <div
        role="treeitem"
        data-testid={testId}
        data-agent={agent.tool_use_id}
        aria-level={level}
        aria-setsize={setSize}
        aria-posinset={position}
        aria-expanded={kids.length ? expanded : undefined}
        // NAMED BY EVERY WORD IT SHOWS, IN ORDER, ITS NAME FIRST: the type, time, result and
        // figures are painted inside the row, so its name holds them too (WCAG 2.5.3, axe
        // label-content-name-mismatch). A name made of the agent's name alone left the rest
        // of the row's label out of what a voice command or a screen reader is given.
        // THEN ITS STATE, LAST: the glyph shows it, and a name that leaves it out never says
        // which agent failed (WCAG 1.3.1). Last, so the words the row shows stay one run.
        aria-labelledby={[
          nameId,
          type ? typeId : '',
          time ? timeId : '',
          summary && !compact ? lineId : '',
          facts.length ? factsId : '',
          stateId,
        ]
          .filter(Boolean)
          .join(' ')}
        // Compact, the result is not drawn, so it is not in the name: it is what the row says.
        aria-describedby={summary && compact ? lineId : undefined}
        tabIndex={tabStop === agent.tool_use_id ? 0 : -1}
        onFocus={(event) => {
          if (event.target === event.currentTarget) onActive(agent.tool_use_id)
        }}
        onKeyDown={onKeyDown}
        onClick={open}
        // Deep trees keep their indentation within a narrow pane: past four levels the
        // level is still said (aria-level) and drawn by the rule on the left.
        style={{ paddingLeft: `${Math.min(level - 1, 4) * 0.75}rem` }}
        // Compact or not, a row is at least 24 px high: the target size a pointer needs (WCAG 2.5.8).
        className="group flex min-h-6 min-w-0 cursor-pointer items-start gap-1.5 rounded-sm py-1 pr-1 text-caption outline-none hover:bg-muted focus-ring"
      >
        {kids.length ? (
          <button
            type="button"
            tabIndex={-1}
            aria-label={
              expanded
                ? t('agentView.collapse', { name })
                : t('agentView.expand', { name })
            }
            onClick={(event) => {
              event.stopPropagation()
              if (expanded) onActive(agent.tool_use_id)
              setExpanded((v) => !v)
            }}
            className="flex size-4 shrink-0 items-center justify-center rounded-sm text-muted-foreground hover:bg-muted"
          >
            {expanded ? (
              <ChevronDown aria-hidden className="size-3.5" />
            ) : (
              <ChevronRight aria-hidden className="size-3.5" />
            )}
          </button>
        ) : (
          <span aria-hidden className="size-4 shrink-0" />
        )}
        {/* A SUBAGENT, by its glyph, then its state's drawing, named by its word: the last
            word of the row's name. */}
        <Bot
          aria-hidden
          data-slot="agent-glyph"
          className="size-3.5 shrink-0 text-muted-foreground"
        />
        <StateGlyph id={stateId} state={agent.state} />
        {/* THREE LINES: the name with its type and time; one line of
            what it answered; its model, effort, tokens, tool calls and share of its window.
            Compact, the first line only: what it answered is said, not drawn. */}
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="flex min-w-0 items-baseline gap-1.5">
            <span
              id={nameId}
              // Cut at the row's edge, whole on hover.
              title={name}
              className="min-w-0 flex-1 truncate text-foreground"
            >
              {name}
            </span>
            {/* Spaces between the parts: a flex row paints none, but the row's text, which
                its name must hold word for word, reads «name type», never «nametype». */}{' '}
            {type ? (
              <span
                id={typeId}
                className="shrink-0 font-mono text-metadata text-muted-foreground"
              >
                {type}
              </span>
            ) : null}{' '}
            {time ? (
              <span
                id={timeId}
                className="shrink-0 tabular-nums text-muted-foreground"
              >
                {time}
              </span>
            ) : null}
          </span>{' '}
          {summary ? (
            <span
              id={lineId}
              className={compact ? 'sr-only' : 'truncate text-muted-foreground'}
            >
              {summary}
            </span>
          ) : null}{' '}
          {facts.length ? (
            <span
              id={factsId}
              className="truncate text-metadata tabular-nums text-muted-foreground"
            >
              {facts.join(' · ')}
            </span>
          ) : null}
        </span>
      </div>
      {kids.length && expanded ? (
        <div role="group" className="min-w-0">
          {kids.map((child, i) => (
            <AgentTreeItem
              key={child.tool_use_id}
              agent={child}
              forest={forest}
              level={level + 1}
              setSize={kids.length}
              position={i + 1}
              onOpen={onOpen}
              tabStop={tabStop}
              onActive={onActive}
              testId={testId}
              seen={path}
              compact={compact}
            />
          ))}
        </div>
      ) : null}
    </div>
  )
}

/**
 * One agent's transcript in plain turns, read again when the agent's state or its latest
 * record moves: what the Agents tab's card says it was asked, did and answered. Its page
 * follows the agent's own stream instead (subagent-stream.ts).
 */
export function useAgentTranscript(
  run: RunDTO,
  agent: ActivityAgentDTO,
  enabled = true,
) {
  const { activeTenant } = useAuth()
  const agentId = agent.agent_id ?? ''
  const base = [
    ...agentOpsKeys.run(activeTenant, run.run_ref),
    'activity-agent',
    agentId,
  ]
  return useQuery({
    // Read again when the agent's state or its transcript's latest record moves: the
    // activity read that the session's stream refreshes carries both.
    // The key names its tenant itself (tenant-scoped-keys.test.ts), not through `base`.
    queryKey: [
      ...agentOpsKeys.run(activeTenant, run.run_ref),
      'activity-agent',
      agentId,
      agent.state,
      agent.context?.updated_at ?? '',
    ],
    queryFn: ({ signal }) =>
      agentOpsApi.activityAgent(run.run_ref, agentId, { signal }),
    enabled: enabled && !!agentId,
    // The same agent's last answer stays on screen while the next one comes.
    placeholderData: (previous, previousQuery) =>
      base.every((part, i) => previousQuery?.queryKey[i] === part)
        ? previous
        : undefined,
  })
}
