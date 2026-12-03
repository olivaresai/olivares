// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SESSION'S IDENTITY: wherever a session is described, the provider's mark, the tool, the
// model's name and the effort. One part, four forms, so a correction to it
// lands on every screen that shows a session:
//
//   header  the thread header's facts: the mark and the tool, then «model · provider · effort»
//   phone   the same in one line, under the name of a header under 60rem: the mark and the
//           tool, «model · provider · effort», where the model's name is cut first
//   panel   the Details rows: Tool with the mark, Account, Model «model · effort»
//   chip    a row of the sessions list: the mark, «model · effort»
//   cell    the Tool cell of the Sessions table: the mark and the tool's name, and under them
//           «model · effort» with the account, so the column named Tool says the tool
//
// ⛔ ONLY WHAT THE ENGINE REPORTED. The model is the one the turns ran on (`usage_model_ref`), else
//    the one the launch asked for (`model_ref`), else the one an observed session's hooks named
//    (the live row's `model_ref`). The effort is the launch's choice (`effort`), the only effort
//    a run carries: a launch that chose none ran on the tool's default, which the run does not
//    record, and an observed session's live row has no effort at all. A fact that is absent is
//    left out of the line, never filled in; a tool that is not known draws nothing. The provider
//    is the session's account's (`providerOf`), passed by a caller that read the account.
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { KvRow } from '@/components/ui/kv'
import { Tag } from '@/components/ui/tag'
import { toolName } from '@/lib/api/sessions/engine-tools'
import { modelName } from '@/features/agentops/model-name'
import {
  providerName,
  type ProviderSaid,
} from '@/features/agentops/provider-name'
import { ToolMark } from '@/features/agentops/tool-mark'
import type { RunDTO } from '@/lib/api/sessions/types'
import { cn } from '@/lib/utils'
import { primaryRun, type UnifiedSession } from './provenance'
import '@/features/agentops/i18n'
import './i18n'

/** The identity facts of a session, each as the engine sent it, or null when it sent none. */
export interface SessionIdentityFacts {
  /** The tool's driver ("claude", "codex"). */
  driver: string | null
  /** The model id. */
  model: string | null
  /** The effort term of the launch. */
  effort: string | null
}

/** What the engine reported for `session`, read from `run` when the caller holds one. */
export function identityOf(
  session: UnifiedSession,
  run: RunDTO | undefined = primaryRun(session.runs),
): SessionIdentityFacts {
  const live = session.live
  return {
    driver: run?.provider_driver || live?.provider || live?.engine || null,
    model: run?.usage_model_ref || run?.model_ref || live?.model_ref || null,
    effort: run?.effort || null,
  }
}

export type SessionIdentityForm = 'header' | 'phone' | 'panel' | 'chip' | 'cell'

const PART = 'session-identity'

export function SessionIdentity({
  session,
  run,
  form,
  account,
  provider = null,
  nameModel = modelName,
  className,
}: {
  session: UnifiedSession
  /** The run the caller already holds; the session's primary run otherwise. */
  run?: RunDTO
  form: SessionIdentityForm
  /** The panel's Account row, when the person may read the account's name; the cell's
   * account, after the model. */
  account?: ReactNode
  /** The provider the session's account runs on (its kind, or the registered provider's
   * own name), for the header and phone forms; null when the account does not say it. */
  provider?: string | ProviderSaid | null
  /** The model's name; a caller that read the profile's catalog passes its namer. */
  nameModel?: (id: string) => string
  className?: string
}) {
  const { t } = useTranslation(['sessions', 'agentops'])
  const { driver, model, effort } = identityOf(session, run)
  const effortWord = effort
    ? t(`agentops:effort.${effort}`, { defaultValue: effort })
    : null
  // «Claude Opus 5.5 · High», or the half the engine sent.
  const name = model ? nameModel(model) : null
  const modelEffort = [name, effortWord].filter(Boolean).join(' · ') || null
  // The header and the phone line add the provider: «Claude Opus 5.5 · Anthropic · High».
  // Only the model's name gives way where the room is short; what follows it stays whole.
  const tail =
    [providerName(t, provider) || null, effortWord]
      .filter(Boolean)
      .join(' · ') || null
  const identity = (
    <>
      {name ? <span className="min-w-0 truncate">{name}</span> : null}
      {tail ? (
        <span className="shrink-0 whitespace-nowrap">
          {/* A space that a flex item does not drop at its start. */}
          {name ? `\u00a0· ${tail}` : tail}
        </span>
      ) : null}
    </>
  )
  const line = [name, tail].filter(Boolean).join(' · ') || null

  // The panel lists each fact on its own row, so the account and the model stand without a
  // tool; every other form starts from the tool, and a tool that is not known draws nothing.
  if (form === 'panel')
    return (
      <>
        {driver ? (
          <KvRow label={t('context.facts.tool')} align="start">
            <span
              data-part={PART}
              data-form="panel"
              className="inline-flex items-center gap-1.5"
            >
              <ToolMark driver={driver} />
              {toolName(driver)}
            </span>
          </KvRow>
        ) : null}
        {account ? (
          <KvRow label={t('context.facts.account')} align="start">
            {account}
          </KvRow>
        ) : null}
        {modelEffort ? (
          <KvRow label={t('context.facts.model')} align="start">
            {modelEffort}
          </KvRow>
        ) : null}
      </>
    )

  if (!driver) return null
  const tool = toolName(driver)

  if (form === 'header')
    return (
      <>
        <span
          data-part={PART}
          data-form="header"
          className={cn(
            'inline-flex min-w-[4ch] shrink-[0.25] items-center gap-1',
            className,
          )}
        >
          <ToolMark driver={driver} />
          {/* The tool's name gives way last: the folder, then the model, are cut before it. */}
          <span
            data-testid="thread-tool"
            className="min-w-0 truncate font-medium text-text"
          >
            {tool}
          </span>
        </span>
        {line ? (
          <span
            data-testid="thread-model"
            title={model ?? undefined}
            className={cn('inline-flex min-w-[8ch] shrink', className)}
          >
            {identity}
          </span>
        ) : null}
      </>
    )

  // The phone line and the chip draw the mark alone, so the tool is said to a reader. With no
  // model and no effort known, the tool's name is the text and is said once.
  const text = modelEffort ?? tool
  const said = modelEffort ? (
    <span className="sr-only">{`${tool}, `}</span>
  ) : null
  const title = [tool, modelEffort].filter(Boolean).join(' · ')

  // THE TOOL CELL OF THE TABLE names the tool, as its heading says: the model was the line a
  // reader took for the tool («Claude Sonnet 5.5» on an OpenCode session). The model and the
  // effort, and the account, are the quieter line under it.
  if (form === 'cell')
    return (
      <span
        data-part={PART}
        data-form="cell"
        data-testid="session-identity-cell"
        title={title}
        className={cn('flex min-w-0 flex-col gap-0.5', className)}
      >
        <span className="flex min-w-0 items-center gap-1.5 text-body font-medium text-text">
          <ToolMark driver={driver} className="size-5 rounded-[5px]" />
          <span
            data-testid="session-identity-tool"
            className="min-w-0 truncate"
          >
            {tool}
          </span>
        </span>
        {modelEffort || account ? (
          <span className="flex min-w-0 items-center gap-1.5 ps-[26px] text-caption text-text-3">
            {modelEffort ? (
              <span
                data-testid="session-identity-model"
                className="min-w-0 truncate"
              >
                {modelEffort}
              </span>
            ) : null}
            {account}
          </span>
        ) : null}
      </span>
    )

  // The phone line has the header's whole width (thread-header.tsx puts it under the name),
  // so it names the tool beside its mark, as the header does: the tool's name gives way
  // last, after the model's.
  if (form === 'phone')
    return (
      <span
        data-part={PART}
        data-form="phone"
        data-testid="thread-identity-phone"
        title={[tool, line].filter(Boolean).join(' · ')}
        className={cn(
          'flex min-w-0 items-center gap-1 text-overline font-normal text-text-2',
          className,
        )}
      >
        <ToolMark driver={driver} />
        <span className="flex min-w-0">
          <span
            data-testid="thread-tool-phone"
            className="min-w-[4ch] shrink-[0.25] truncate font-medium text-text"
          >
            {tool}
          </span>
          {line ? (
            <span className="shrink-0 whitespace-nowrap">
              {'\u00a0·\u00a0'}
            </span>
          ) : null}
          {identity}
        </span>
      </span>
    )

  return (
    <Tag
      data-part={PART}
      data-form="chip"
      data-testid="session-identity-chip"
      title={title}
      className={cn('min-w-0', className)}
    >
      <ToolMark driver={driver} className="size-3.5" />
      <span className="min-w-0 truncate">
        {said}
        {text}
      </span>
    </Tag>
  )
}
