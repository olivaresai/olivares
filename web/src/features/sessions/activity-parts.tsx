// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The pieces the Activity tab, the Details «Subagents» group and an agent's own view share:
// an item's state, its one-line result, its time and what a context holds.
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { StatusGlyph, type Status } from '@/components/ui/status-glyph'
import { useModelName } from '@/features/agentops/model-choices'
import type {
  ActivityState,
  RunActivityDTO,
  RunDTO,
} from '@/lib/api/sessions/types'
import { formatDuration, formatInt, formatPercent } from '@/lib/format'
import '@/features/agentops/i18n'
import './i18n'

const GLYPH: Record<ActivityState, Status> = {
  running: 'working',
  completed: 'done',
  failed: 'failed',
  stopped: 'paused',
  scheduled: 'idle',
}

/** The word of an item's state, as its glyph names it. */
export function stateWord(t: TFunction, state: ActivityState): string {
  return t(`activity.state.${state}`, { ns: 'sessions', defaultValue: state })
}

export function StateGlyph({
  state,
  id,
}: {
  state: ActivityState
  /** For a row that says the state in its own name (aria-labelledby). */
  id?: string
}) {
  const { t } = useTranslation('sessions')
  return (
    <StatusGlyph
      id={id}
      status={GLYPH[state] ?? 'idle'}
      label={stateWord(t, state)}
      showLabel={false}
    />
  )
}

/** The tool's own end-of-work line ("Background command "X" completed (exit code 0)",
 * "Agent "X" finished") when it only says again the title the row already shows and
 * that it ended, which the row's state says: shown only when it adds something. */
export function summaryOf(
  item: { summary?: string; state: ActivityState },
  title: string,
): string | undefined {
  const summary = item.summary?.trim()
  if (!summary) return undefined
  if (item.state === 'completed' && title && summary.includes(title))
    return undefined
  return summary
}

export function elapsed(item: {
  duration_ms?: number
  started_at?: string
  ended_at?: string
}): string | null {
  if (item.duration_ms) return formatDuration(item.duration_ms)
  if (item.started_at && item.ended_at) {
    const ms = Date.parse(item.ended_at) - Date.parse(item.started_at)
    if (Number.isFinite(ms) && ms >= 0) return formatDuration(ms)
  }
  return null
}

/** What a context holds: the session's (RunActivityDTO) or one agent's (its `context`). */
export type ContextFigures = Pick<
  RunActivityDTO,
  | 'model'
  | 'effort'
  | 'context_tokens'
  | 'context_window'
  | 'context_percent'
  | 'compactions'
  | 'skills'
  | 'mcp_servers'
>

/** The model, the tokens in context against the window the tool reported, the compactions,
 * and the skills and MCP servers used: the same list for the session and for each agent. */
export function ContextFacts({
  run,
  context: c,
  declared = false,
}: {
  run: RunDTO
  context: ContextFigures
  /** The session's own context (not one agent's): where its transcript names no model, the
   * model and effort the session declared (the one its turns ran on, else the one its launch
   * asked for) are said, as the header says them, never «Not declared» beside a header that
   * names the model. */
  declared?: boolean
}) {
  const { t } = useTranslation('sessions')
  const modelName = useModelName(run.provider_profile_ref)
  const model =
    c.model || (declared ? run.usage_model_ref || run.model_ref : undefined)
  const effort = c.effort || (declared ? run.effort : undefined)
  let usage = t('activity.contextUnknown', {
    tokens: formatInt(c.context_tokens),
  })
  // Nothing in context and no window: the tool has not reported its context yet, which
  // «0 tokens · window unknown» put as a measure.
  if (!c.context_tokens && !(c.context_window != null && c.context_window > 0))
    usage = t('activity.contextNotReported')
  else if (c.context_window != null && c.context_window > 0) {
    usage =
      c.context_percent != null
        ? t('activity.contextUsage', {
            tokens: formatInt(c.context_tokens),
            percent: formatPercent(c.context_percent, { digits: 1 }),
            window: formatInt(c.context_window),
          })
        : `${formatInt(c.context_tokens)} / ${formatInt(c.context_window)}`
  }
  const compactions = c.compactions ?? []
  const skills = c.skills ?? []
  const mcp = c.mcp_servers ?? []
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 text-caption">
      <dt className="text-muted-foreground">{t('activity.model')}</dt>
      <dd className="min-w-0 truncate text-foreground" title={model}>
        {model ? modelName(model) : t('context.notDeclared')}
        {effort
          ? ` · ${t(`agentops:effort.${effort}`, { defaultValue: effort })}`
          : ''}
      </dd>
      <dt className="text-muted-foreground">{t('activity.tokens')}</dt>
      <dd className="tabular-nums text-foreground">{usage}</dd>
      <dt className="text-muted-foreground">{t('activity.compactions')}</dt>
      <dd className="text-foreground">
        {compactions.length
          ? t('activity.compactedTimes', {
              count: compactions.length,
              n: formatInt(compactions.length),
            })
          : t('activity.neverCompacted')}
      </dd>
      {skills.length ? (
        <>
          <dt className="text-muted-foreground">{t('activity.skills')}</dt>
          <dd className="min-w-0 break-words text-foreground">
            {skills.join(', ')}
          </dd>
        </>
      ) : null}
      {mcp.length ? (
        <>
          <dt className="text-muted-foreground">{t('activity.mcp')}</dt>
          <dd className="min-w-0 break-words text-foreground">
            {mcp.join(', ')}
          </dd>
        </>
      ) : null}
    </dl>
  )
}
