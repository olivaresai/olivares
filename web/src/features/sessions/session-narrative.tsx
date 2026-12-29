// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT THIS SESSION DID, TOLD AS A THREAD — the middle pane of the work surface.
//
// Its head (`thread-header.tsx`), which is the console's own bar while it is the page's one
// session, then the conversation in one centered column.
// A session Olivares did not start has no conversation to tell; there the body is the
// overview (`session-overview.tsx`), the sentence and the figures the engine sent, with
// its evidence. For every other session the overview is the Context pane's first block.
//
// ⛔ THE SENTENCE AND THE FIGURES ARE THE FRONT DOOR's, IMPORTED (see the overview): the
//    pane never re-derives what the front door already says.
//
// ⛔ THE THREE ANSWERS STAY THREE ANSWERS. Nothing here, a read that failed,
//    and a permission boundary are three different screens, and the cheapest place to
//    collapse them into one is a new pane.
import { SlidersHorizontal } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { EmptyState } from '@/components/ui/empty-state'
import { useRunModelName } from '@/features/agentops/model-choices'
import { launchedByAnother } from '@/features/agentops/run-state-word'
import type { RunDTO } from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { ForbiddenState } from '@/components/ui/error-state'
import { ShellHeaderContent } from '@/components/ui/page-actions'
import { Skeleton } from '@/components/ui/skeleton'
import type { ConversationItem } from './conversation-frames'
import {
  canAskApprovalAgain,
  capabilities,
  isAsleepRun,
  operatorName,
  runTitle,
  primaryRun,
  sessionFolder,
  sessionPlace,
  isEngineStoppedRun,
  restartClosedApproval,
  restartFailedRun,
  runAwaitedApproval,
  sessionReference,
  sessionShortId,
  type UnifiedSession,
} from './provenance'
import { useFolderNames } from './folder-names'
import { addressOf, type EvidenceBlock } from './session-address'
import { hasThread } from './has-thread'
import { modelMismatch } from './session-usage'
import { AgentPage, type useOpenedAgent } from './agent-page'
import { ConversationPath } from './conversation-path'
import { useDelegatedPath } from './session-lineage'
import { SessionConversation } from './session-conversation'
import { SessionOverview } from './session-overview'
import { useMarkSeen } from './use-session-marks'
import { SessionFailure } from './session-failure'
import type { SessionResolution } from './use-session-resolution'
import { AskAgainButton, ResumeButton } from './run-actions'
import { ThreadHeader } from './thread-header'
import { PathRoot } from './path-chip'
import './i18n'

/** What happened to the session, in a sentence, with the one thing to do about it. */
function StopNotice({
  action,
  children,
}: {
  action?: ReactNode
  children: ReactNode
}) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 border-b border-line px-3 py-2">
      <p role="status" className="text-body-sm text-text-2">
        {children}
      </p>
      {action}
    </div>
  )
}

export function SessionNarrative({
  resolution,
  pinned,
  onTogglePin,
  onOpenDetail,
  evidence,
  onExpandEvidence,
  inspectedId,
  onInspect,
  contextToggle,
  contextPaneButton,
  onOpenContext,
  onFolder,
  onUnknownFrames,
  onFirstMessage,
  back,
  peerSessions,
  stacked,
  inBar = false,
  composerId,
  opened,
  onAgent,
}: {
  resolution: SessionResolution
  pinned: boolean
  onTogglePin: ((address: string) => void) | null
  /** The full session controls — attach, drive, stop, governance — live in the card;
   * absent where no card is on hand (the Estate sheet). */
  onOpenDetail?: () => void
  evidence?: EvidenceBlock
  onExpandEvidence: (block: EvidenceBlock) => void
  inspectedId?: string | null
  onInspect?: (item: ConversationItem) => void
  /** The work surface's Context icon toggle, shown beside the session's own actions. */
  contextToggle?: ReactNode
  /** The Context icon that brings the pane forward where it is a pane of its own. */
  contextPaneButton?: ReactNode
  onOpenContext?: () => void
  /** Told the folder the tool's own first frame names. */
  onFolder?: (cwd: string | null) => void
  /** Told the raw frames this console does not read. */
  onUnknownFrames?: (frames: readonly string[]) => void
  /** Told whether the session waits for its first message, for the composer to ask. */
  onFirstMessage?: (runRef: string, asks: boolean) => void
  /** The way back to the list: a labelled link, at every width. */
  back?: ReactNode
  /** The sessions on the surface, from which "Can message" offers this one's peers. */
  peerSessions?: readonly UnifiedSession[]
  /** The header's sheet form: the facts on a line of their own (`ThreadHeader`). */
  stacked?: boolean
  /** The page's one session: its header is the console's bar (`ThreadHeader`). */
  inBar?: boolean
  composerId?: string
  /** The agent whose page takes the conversation's place, as the address opens it. */
  opened?: ReturnType<typeof useOpenedAgent>
  onAgent?: (toolUseId: string | undefined) => void
}) {
  const { t } = useTranslation('sessions')
  const { target, session, live, loading, grants } = resolution
  const { principal } = useAuth()
  const modelName = useRunModelName(
    primaryRun(session.runs),
    session.profileRef,
  )
  const [inUseModel, setInUseModel] = useState<string | null>(null)
  // The folder by the name it was registered under («My files»), never the directory its
  // owner's account id names: the header reads the same folder under the same key.
  const folderNames = useFolderNames([primaryRun(session.runs)?.workspace_ref])
  // Back from an agent's page, the keyboard is on the conversation it left.
  const root = useRef<HTMLDivElement>(null)
  const openAgent = opened?.agent?.tool_use_id
  const wasOpen = useRef(openAgent)
  useEffect(() => {
    const left = wasOpen.current && !openAgent
    wasOpen.current = openAgent
    const held = document.activeElement
    if (left && (!held || held === document.body))
      root.current?.querySelector<HTMLElement>('[role="log"]')?.focus()
  }, [openAgent])
  // Opening a session is seeing it; the pane is where a session is open.
  useMarkSeen(session, !!target && !loading && grants.runRead)

  // A SESSION ON ITS WAY HAS THE SHAPE IT WILL HAVE: the header's own frame, the back link
  // where it stays and the title's lines where they come, over an empty thread. A shape of
  // its own was replaced at once by the real one.
  if (target && loading)
    return (
      <div
        className="flex min-h-0 flex-1 flex-col"
        aria-busy="true"
        data-testid="narrative-loading"
      >
        {inBar ? (
          <ShellHeaderContent part="title">
            <span className="flex min-w-0 items-center gap-2.5">
              {back}
              <Skeleton className="h-4 w-48 max-w-full" />
            </span>
          </ShellHeaderContent>
        ) : (
          <div className="flex min-h-12 shrink-0 items-center gap-2 border-b border-line px-3 py-1">
            {back}
            <div className="flex min-w-0 flex-1 flex-col gap-1.5 py-1.5">
              <Skeleton className="h-4 w-64 max-w-full" />
              <Skeleton className="h-3 w-44 max-w-full" />
            </div>
          </div>
        )}
        <div className="flex-1" />
      </div>
    )
  // Recovery belongs to the pane, including before its session can be read.
  if (!target || resolution.notFound || (!grants.liveRead && !grants.runRead))
    return (
      <div className="flex min-h-0 flex-1 flex-col">
        {back && inBar ? (
          <ShellHeaderContent part="title">{back}</ShellHeaderContent>
        ) : back ? (
          <div className="flex h-12 shrink-0 items-center px-3">{back}</div>
        ) : null}
        {!target ? (
          <EmptyState
            icon={<SlidersHorizontal />}
            title={t('narrative.noneTitle')}
            description={t('narrative.noneDescription')}
          />
        ) : resolution.notFound ? (
          <EmptyState
            icon={<SlidersHorizontal />}
            title={t('narrative.notFoundTitle')}
            description={t('narrative.notFoundDescription')}
          />
        ) : (
          <ForbiddenState
            title={t('forbidden.title')}
            description={t('forbidden.description')}
          />
        )}
      </div>
    )

  const run = primaryRun(session.runs)
  const mismatch = modelMismatch(run, inUseModel)
  const caps = capabilities({ ...session, runs: run ? [run] : [] }, grants)
  // ⛔ THE HEADING ANSWERS *WHICH* SESSION, in words a person reads. It must not be the
  //    sentence the overview tells (*what it did*), nor the raw reference. So: the name its
  //    operator typed, else the title the engine cut from its first message (it says which
  //    session this is, as no later action does), else where it works and with what
  //    (`sessionPlace`, "Claude Code · billing-api"), as the lists call it, once its folder
  //    is known: the tool alone is every session of that tool and tells none apart. Only
  //    a session with none of these is headed by the distinguishing tail of its reference,
  //    in the monospaced face; the tail and the whole reference stay on `title` and in the
  //    identifiers block.
  const named =
    operatorName(session) ??
    runTitle(session) ??
    (sessionFolder(session, folderNames)
      ? sessionPlace(session, folderNames)
      : null)
  const shortId = sessionShortId(session)
  // ONE STEP FOR ONE STOP: a request a restart closed is asked again by the button that also
  // goes on with the session, so nothing beside it says Resume.
  const waitsToWake = !!run && !!runAwaitedApproval(run)
  const asksAgain = !!run && canAskApprovalAgain(run) && !waitsToWake
  const reference = sessionReference(session)
  const titleHint = [named, shortId, reference]
    .filter((part, i, all) => part && all.indexOf(part) === i)
    .join(' · ')

  return (
    <div
      ref={root}
      className="flex min-h-0 flex-1 flex-col"
      data-testid="session-narrative"
    >
      <ThreadHeader
        session={session}
        run={run}
        live={live}
        caps={caps}
        title={named ?? shortId}
        titleHint={titleHint}
        titleMono={!named}
        address={addressOf(session)}
        reference={reference ?? null}
        pinned={pinned}
        onTogglePin={onTogglePin}
        onOpenDetail={onOpenDetail}
        onOpenContext={onOpenContext}
        back={back}
        contextToggle={contextToggle}
        contextPaneButton={contextPaneButton}
        stacked={stacked}
        inBar={inBar}
        stopsTurn={!composerId}
      />
      {mismatch ? (
        <p
          role="status"
          data-testid="thread-model-mismatch"
          title={t('thread.modelTitle', mismatch)}
          className="border-b border-line px-3 py-2 text-caption font-medium text-warning"
        >
          {t('thread.modelMismatch', {
            requested: modelName(mismatch.requested),
            inUse: modelName(mismatch.inUse),
          })}
        </p>
      ) : null}
      {asksAgain || !run ? null : isAsleepRun(run) ? (
        <StopNotice
          action={
            waitsToWake ? undefined : <ResumeButton run={run} caps={caps} />
          }
        >
          {t(waitsToWake ? 'sleep.waiting' : 'sleep.notice')}
        </StopNotice>
      ) : run.state === 'stopped' && run.reason === 'idle_policy' ? (
        <StopNotice action={<ResumeButton run={run} caps={caps} />}>
          {t('card.idlePolicyStopped')}
        </StopNotice>
      ) : run.state === 'stopped' &&
        (isEngineStoppedRun(run) || run.last_turn?.state === 'cut') ? (
        <StopNotice action={<ResumeButton run={run} caps={caps} />}>
          {t(
            runAwaitedApproval(run)
              ? 'card.engineCutApprovalStopped'
              : 'card.engineCutStopped',
          )}
        </StopNotice>
      ) : restartFailedRun(run) ? (
        <StopNotice action={<ResumeButton run={run} caps={caps} />}>
          {t('card.restartFailed')}
        </StopNotice>
      ) : null}
      {run && restartClosedApproval(run) ? (
        <StopNotice
          action={
            asksAgain ? <AskAgainButton run={run} caps={caps} /> : undefined
          }
        >
          {t('card.engineCutApprovalClosed')}
        </StopNotice>
      ) : null}

      {/* MC: a Grok Build or OpenCode run can reach MCP servers named in the tool's own
          settings, outside Olivares. The engine says so; the sentence is shown as-is. */}
      {run?.mcp_governance_warning ? (
        <p
          role="note"
          className="px-4 pt-2 text-caption text-warning"
          data-slot="mcp-governance-warning"
        >
          {run.mcp_governance_warning}
        </p>
      ) : null}

      {/* A secret granted to the person who started the session is not in it
          yet. The engine says so; the sentence is shown as-is. */}
      {run?.secret_grant_notice ? (
        <p
          role="note"
          className="px-4 pt-2 text-caption text-text-2"
          data-slot="secret-grant-notice"
        >
          {run.secret_grant_notice}
        </p>
      ) : null}

      {grants.runRead && run?.state === 'failed' && (
        <div className="px-4 py-3">
          <SessionFailure run={run} />
        </div>
      )}

      {/* The conversation is its launcher's: oversight reaches another person's session for
          what it is, never for its words (the engine answers 404, readsContent), so their
          session's body is its overview and nothing of the conversation is asked. */}
      {hasThread(resolution) &&
      run &&
      !launchedByAnother(run, principal?.user_id) ? (
        // Paths in the replies are read against the session's folder.
        <PathRoot root={run.workspace_path} workspaceRef={run.workspace_ref}>
          {opened?.agent && onAgent ? (
            <AgentPage
              key={opened.agent.tool_use_id}
              run={run}
              agents={opened.agents}
              agent={opened.agent}
              onOpen={onAgent}
            />
          ) : opened ? (
            <div aria-busy="true" className="flex-1" />
          ) : (
            <>
              <DelegatedPath run={run} name={named ?? shortId} />
              <SessionConversation
                run={run}
                composerId={composerId}
                selectedId={inspectedId}
                onInspect={onInspect}
                onFolder={onFolder}
                onUnknownFrames={onUnknownFrames}
                onFirstMessage={onFirstMessage}
                onModel={setInUseModel}
              />
            </>
          )}
        </PathRoot>
      ) : (
        <div className="min-h-0 flex-1 overflow-y-auto p-4">
          <SessionOverview
            resolution={resolution}
            evidence={evidence}
            onExpandEvidence={onExpandEvidence}
            peerSessions={peerSessions}
          />
        </div>
      )}
    </div>
  )
}

/** A SESSION THAT ANOTHER ONE STARTED says so over its conversation, with the way back to the
 * one that asked for the work, whatever tool each of them runs. */
function DelegatedPath({ run, name }: { run: RunDTO; name: string }) {
  const { t } = useTranslation('sessions')
  const above = useDelegatedPath(run)
  if (!above.length) return null
  return (
    <ConversationPath
      label={t('agentView.delegatedPath')}
      steps={above.map((step) => ({ ...step, key: step.title }))}
    >
      <span className="min-w-0 truncate text-body font-medium text-text">
        {name}
      </span>
    </ConversationPath>
  )
}
