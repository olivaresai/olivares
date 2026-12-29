// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT THIS SESSION APPLIES TO — the right pane of the work surface.
//
// The console keeps one rule about scope: *"the scope of the next action is always on
// screen"*. The shell's status line answers that for the NEXT
// action; this answers it for the session the operator is READING, which is a
// different question and usually a different answer — a session launched last week did
// not run under the workspace selected today.
//
// ⛔ EVERY ROW IS A REFERENCE THE ENGINE SENT, AND ABSENT IS A VALUE. `provider`,
//    `environment_ref` and the profile are documented as ABSENT on a legacy row, and a
//    pane that filled them from the topbar would be reporting today's selection as
//    yesterday's fact. So each row says `not declared` or `none` — the two are
//    different sentences: nobody declared it, versus there is none.
//
// ⛔ AND THE GOVERNANCE MARKERS ARE THE SESSION'S OWN, NOT A POSTURE THIS PANE INFERS.
//    `posture` is the WEAKEST value the engine saw across the producing connectors,
//    `pep_provisioned` and `record_io` are stored on the run. A blank badge tells the
//    truth where "enforced" by default would not (features/sessions/types.ts).
import { useCommandKeys } from '@/lib/keybindings/effective'
import { chordHint } from '@/lib/keybindings/model'
import { SessionAllowances } from './conversation-approval'
import { PanelSlot } from '@/components/ui/trust-chrome'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { useEffect, useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { CountBadge } from '@/components/ui/count-badge'
import { StatusDot } from '@/components/ui/status-chip'
import { EmptyState } from '@/components/ui/empty-state'
import { PathText } from '@/components/ui/path-text'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Activity,
  AppWindow,
  ChevronRight,
  Compass,
  Download,
  FolderTree,
  GitCommitHorizontal,
  GitCompareArrows,
  Info,
  Network,
} from 'lucide-react'
import { useProfileList } from '@/features/agent-tools/use-profiles'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { sourceItemLabel } from './source-item'
import {
  keepAcrossRenewal,
  useAuthBoundary,
} from '@/lib/api/sessions/auth-boundary'
import { readsNativeRecord } from '@/features/agentops/provider-contract'
import {
  profileName,
  type RunChangesDTO,
  type RunDTO,
  type WorkspaceDTO,
} from '@/lib/api/sessions/types'
import { WorkspaceBrowser } from '@/features/agentops/workspace-browser'
import { consoleApi } from '@/features/console/api'
import { PANEL_EXTENSIONS } from '@/features/extensions'
import {
  RESERVED_SESSION_PANEL_IDS,
  useOfferedPanels,
  type SessionPanelSession,
} from '@/features/panels'
import { SessionPublish } from '@/features/gitpublish/session-publish'
import { useAuth } from '@/lib/auth/context'
import { useTenantLabel } from '@/components/layout/tenant-label'
import { formatPrettyJson } from './conversation-call'
import type { ConversationItem } from './conversation-frames'
import { primaryRun, type UnifiedSession } from './provenance'
import { agentOfPanel, agentPanel, type EvidenceBlock } from './session-address'
import { hasThread } from './has-thread'
import { PaneNote } from './pane-note'
import { PaneTabs, type PaneTab } from './pane-tabs'
import { launchedByAnother } from '@/features/agentops/run-state-word'
import { SessionFacts } from './session-facts'
import { SessionOverview } from './session-overview'
import { RefChip } from './ref-chip'
import { ChangedFileList, ViewDiffButton } from './session-branch-changes'
import { SessionChanges, type DiffRequest } from './session-changes'
import { SessionGit, useRunGit } from './session-git'
import { SessionResults } from './session-results'
import { pushableHead } from './session-push'
import { SessionActivity } from './session-activity'
import { SessionLineage, type LineageRead } from './session-lineage'
import { SessionScripts } from './session-scripts'
import { TERMINAL_PERMISSION } from './terminal-drawer'
import { SessionSubagents } from './session-subagents'
import { SessionPreview } from './session-preview'
import { sessionDisplayState } from './session-display-state'
import { formatInt } from '@/lib/format'
import type { SessionResolution } from './use-session-resolution'
import './i18n'
import '@/features/agentops/i18n'

/** How often the Agents tab reads the activity again while the agent chosen in it runs,
 * beside the refresh the session's own stream asks for (session-conversation.tsx). */
const AGENT_TAB_REFRESH_MS = 4000

function Row({
  label,
  children,
}: {
  label: string
  children: React.ReactNode
}) {
  return (
    <div className="flex flex-col gap-0.5 py-1.5">
      <dt className="text-overline text-muted-foreground uppercase">{label}</dt>
      <dd className="min-w-0">{children}</dd>
    </div>
  )
}

interface MetadataRowSpec {
  key: string
  label: string
  present: boolean
  content: React.ReactNode
}

/** Renders recorded metadata rows directly and tucks empty ("Not declared" / "Not recorded" /
 * "None") rows into an opt-in collapsed disclosure inside the same section so the inspector
 * stays scannable without hiding governance facts from anyone who opens them. */
function MetadataRows({
  rows,
  undeclaredLabel,
}: {
  rows: readonly MetadataRowSpec[]
  undeclaredLabel: (count: number) => string
}) {
  const present = rows.filter((r) => r.present)
  const undeclared = rows.filter((r) => !r.present)
  return (
    <>
      {present.length > 0 ? (
        <dl className="mt-1 divide-y divide-border">
          {present.map((row) => (
            <Row key={row.key} label={row.label}>
              {row.content}
            </Row>
          ))}
        </dl>
      ) : null}
      {undeclared.length > 0 ? (
        <details
          data-testid="context-undeclared"
          className="group/undeclared mt-1"
        >
          <summary className="flex cursor-pointer list-none items-center gap-1 rounded-sm py-1 text-caption text-text-3 outline-none hover:text-text-2 focus-ring [&::-webkit-details-marker]:hidden">
            <ChevronRight
              aria-hidden
              className="size-3.5 shrink-0 transition-transform group-open/undeclared:rotate-90 motion-reduce:transition-none"
            />
            {undeclaredLabel(undeclared.length)}
          </summary>
          <dl className="mt-0.5 divide-y divide-border border-s border-line ps-2.5">
            {undeclared.map((row) => (
              <Row key={row.key} label={row.label}>
                {row.content}
              </Row>
            ))}
          </dl>
        </details>
      ) : null}
    </>
  )
}

function prettyLines(lines: readonly string[]): string {
  return lines.map((line) => formatPrettyJson(line) ?? line).join('\n')
}

/** A tab's name with the keys that open it, as the person has them, on hover. */
function KeyedTab({
  command,
  children,
}: {
  command: string
  children: string
}) {
  const keys = chordHint(useCommandKeys(command))
  return (
    <span title={keys ? `${children} (${keys})` : undefined}>{children}</span>
  )
}

export function SessionContextPane({
  resolution,
  inspected,
  evidence,
  onExpandEvidence,
  peerSessions,
  frameCwd,
  unknownFrames,
  panel,
  onPanel,
  agent,
  onAgent,
  onTab,
}: {
  resolution: SessionResolution
  inspected?: ConversationItem | null
  /** The overview's evidence block that is open (`?evidence=`). */
  evidence?: EvidenceBlock
  onExpandEvidence?: (block: EvidenceBlock) => void
  /** The sessions on the surface, from which "Can message" offers this one's peers. */
  peerSessions?: readonly UnifiedSession[]
  frameCwd?: string | null
  /** The raw frames the conversation does not read: counted under Technical details. */
  unknownFrames?: readonly string[]
  /** The side pane's tab in front (`?panel=`); Context when absent or not one of the tabs. */
  panel?: string
  onPanel?: (panel: string) => void
  /** The agent whose page the thread shows (its call's id), whatever tab is in front. */
  agent?: string
  /** Opens an agent's page, or the session's own conversation. */
  onAgent?: (toolUseId: string | undefined) => void
  /** Told the tab in front, and null once the pane is gone. */
  onTab?: (tab: string | null) => void
}) {
  const { t } = useTranslation(['sessions', 'agentops'])
  const { activeTenant, can, principal } = useAuth()
  const boundary = useAuthBoundary()
  const org = useTenantLabel()
  const { target, session, live } = resolution
  const run = can('sessions:run:read') ? primaryRun(session.runs) : undefined
  // What a session holds (its changes, its agents and record, the app it serves) is its
  // launcher's: oversight reaches another person's session for what it is, and the engine
  // answers 404 to a read of its content (readsContent), so none is asked or offered.
  const theirs = launchedByAnother(run, principal?.user_id)
  const canReadWorkspaces = can('sessions:workspace:read')
  const canReadProfiles = can('sessions:profile:read')
  const canGit = can('sessions:git:write')
  const showResults = !canGit && !!run && !theirs
  const workspaceKey = [
    ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
    'workspace',
    run?.workspace_ref,
  ]
  const workspacesQuery = useQuery({
    queryKey: workspaceKey,
    placeholderData: keepAcrossRenewal(workspaceKey),
    queryFn: ({ signal }) =>
      agentOpsApi.getWorkspace(run!.workspace_ref!, {
        tenant: activeTenant!,
        signal,
      }),
    enabled: canReadWorkspaces && !!activeTenant && !!run?.workspace_ref,
  })
  const workspace = canReadWorkspaces ? workspacesQuery.data : undefined
  // Where a terminal of the session opens, as the drawer resolves it: its scripts run there.
  const terminalFolder = useRunFolder({
    run,
    workspace,
    canRead: canReadWorkspaces,
    loading: false,
    failed: false,
    onRetry: () => {},
  }).actual?.workspace_ref
  // A script runs in the session's terminal.
  const canRunScripts = can(TERMINAL_PERMISSION)
  const folderName = workspace?.name ?? null
  const workspaceId = run?.authz_workspace_id
  const canReadWorkspace = can('tenant:read')
  const workspaceQuery = useQuery({
    // Reuse the boundary's cancellation and retirement, including while this pane is closed.
    queryKey: [
      ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
      'authorization-workspace',
      workspaceId,
    ],
    queryFn: ({ signal }) =>
      consoleApi.getWorkspaceByID(workspaceId!, { signal }),
    enabled: canReadWorkspace && !!activeTenant && !!workspaceId,
  })
  const profileRef = live?.provider_profile_ref || run?.provider_profile_ref
  // The session's own profile, by its ref: a list cached before this session's launch
  // resolved a new profile would not hold it. Another person's session runs on their own
  // login, which does not exist for anyone else (the engine answers 404): not asked.
  const profileQuery = useQuery({
    queryKey: agentOpsKeys.profile(
      activeTenant,
      boundary.epoch,
      profileRef ?? '',
    ),
    queryFn: ({ signal }) => agentOpsApi.getProfile(profileRef!, { signal }),
    enabled: canReadProfiles && !!activeTenant && !!profileRef && !theirs,
  })
  const profile = profileQuery.data
  // A profile that is not read (not allowed, or the read failed) is an account only if the
  // account list, which holds named profiles alone, has it: an unnamed one answers 404.
  const profileUnread =
    !theirs &&
    !profile &&
    !!profileRef &&
    (!canReadProfiles || profileQuery.isError)
  const accountList = useProfileList(profileUnread)
  const unreadIsAccount =
    profileUnread &&
    !!accountList.data &&
    (accountList.data.inactive.has(profileRef!) ||
      accountList.data.accounts.some((a) => a.account_ref === profileRef))
  const profileLabel =
    (profile && profileName(profile)) ||
    profile?.driver ||
    live?.provider ||
    run?.provider_driver ||
    null

  // THE TABS: the console's own, then what a build registers.
  // A registrant that took one of the pane's own ids is ignored, so a build can add tabs
  // and never replace Context, Activity, Changes, Files or Preview.
  const registered = useOfferedPanels(
    (PANEL_EXTENSIONS.sessionPanels ?? []).filter(
      (p) => !(RESERVED_SESSION_PANEL_IDS as readonly string[]).includes(p.id),
    ),
  )
  const [localTab, setLocalTab] = useState<string>()
  // The Git panel's View diff opens its file in Changes, below it.
  const [diffRequest, setDiffRequest] = useState<DiffRequest | null>(null)
  const showChanges = () => {
    setLocalTab('changes')
    onPanel?.('changes')
  }
  // THE AGENTS: the Agents tab draws the session and the agents its tool spawned
  // as one lineage, and an agent a person opens is chosen in it (`?panel=agent:<call id>`):
  // its card opens under the tree, and the address keeps it for a reload or a link.
  // Activity is read from the tool's native record in its account home.
  const hasActivity = !!run && !theirs && readsNativeRecord(run)
  // What the Git panel read, never a read of its own: whether that panel pushes.
  // Members have no Git controls, so the pane never reads Git state for them.
  const git = useRunGit(canGit ? run : undefined, boundary.epoch, 'cached')
  // The same read the Changes tab makes, shared through its cache.
  const changes = useQuery({
    queryKey: agentOpsKeys.runChanges(activeTenant, run?.run_ref ?? ''),
    queryFn: ({ signal }) => agentOpsApi.changes(run!.run_ref, { signal }),
    enabled: !!run && !theirs,
  })
  // The same read the Activity tab makes, shared through its cache. While the agent chosen
  // in the Agents tab runs, it reads again on its own, so that agent's card follows it.
  const asked0 = onPanel ? panel : (panel ?? localTab)
  const chosenAgent = agentOfPanel(asked0)
  const activity = useQuery({
    queryKey: [
      ...agentOpsKeys.runActivity(activeTenant, run?.run_ref ?? ''),
      run?.state,
    ],
    queryFn: ({ signal }) => agentOpsApi.activity(run!.run_ref, { signal }),
    enabled: hasActivity && run?.transport !== 'remote-control',
    placeholderData: keepPreviousData,
    refetchInterval: (q) =>
      chosenAgent &&
      q.state.data?.agents.find((a) => a.tool_use_id === chosenAgent)?.state ===
        'running'
        ? AGENT_TAB_REFRESH_MS
        : false,
  })
  const agents = activity.data?.agents ?? []
  const choose = (value: string) => {
    setLocalTab(value)
    onPanel?.(value)
  }
  // An agent opened from Activity, Details or the thread is chosen in the Agents tab.
  const openAgent = (id: string | undefined) => {
    const next = id ? agentPanel(id) : 'agents'
    setLocalTab(next)
    if (onAgent) onAgent(id)
    else onPanel?.(next)
  }
  const working = agents.filter((a) => a.state === 'running').length
  // THE PANE OPENS ON WHAT CHANGED, when something did: the Changes tab, or Results for a
  // person without Git. Else, where the engine reads the tool's record, on the session's
  // lineage, which says what runs it and what it spawns; else on its details. A tab a person
  // or the address chose wins.
  const nowFirst = showResults
    ? 'results'
    : canGit && changes.data?.files.length
      ? 'changes'
      : hasActivity || agents.length
        ? 'agents'
        : 'context'
  // It is chosen once for each session, when its reads have answered: a file the session
  // writes later is counted on its tab, and never takes the tab a person is reading.
  const [openedOn, setOpenedOn] = useState<{ run: string; tab: string }>()
  if (
    run &&
    !resolution.loading &&
    !changes.isLoading &&
    openedOn?.run !== run.run_ref
  )
    setOpenedOn({ run: run.run_ref, tab: nowFirst })
  const firstTab =
    run && openedOn?.run === run.run_ref ? openedOn.tab : nowFirst
  // THE TABS, the session's own work first and always on the strip (pinned: a narrow pane
  // shows them by their icons, never under More): its agents, what it changed, its folder
  // and its app, each with its count where there is one. Then the results a person without
  // Git downloads, what the tool is doing, the details, and what a build adds.
  const changedCount = changes.data?.files.length
    ? `${formatInt(changes.data.files.length)}${changes.data.truncated ? '+' : ''}`
    : ''
  const options: PaneTab[] = [
    {
      value: 'agents',
      text: t('agentView.tab'),
      label: t('agentView.tab'),
      icon: <Network aria-hidden="true" />,
      pinned: true,
      // The session and the agents it spawned, counted together; a live mark while one works,
      // after the words, which finish the count in the tab's name.
      badge: agents.length ? (
        <span
          data-testid="agents-tab-badge"
          className="inline-flex items-center gap-1"
        >
          <CountBadge compact count={formatInt(agents.length + 1)} />
          {working ? (
            <>
              <span className="sr-only">
                {`, ${t('lineage.working', { count: working, n: formatInt(working) })}`}
              </span>
              <StatusDot tone="ok" ring />
            </>
          ) : null}
        </span>
      ) : undefined,
    },
    ...(canGit &&
    run &&
    !theirs &&
    (run.workspace_ref ||
      run.workspace_path ||
      run.worktree_branch ||
      changes.data?.files.length ||
      panel === 'changes')
      ? [
          {
            value: 'changes',
            text: t('context.tabChanges'),
            label: (
              <KeyedTab command="surface.changes">
                {t('context.tabChanges')}
              </KeyedTab>
            ),
            icon: <GitCompareArrows aria-hidden="true" />,
            pinned: true,
            // The number of files the session changed, when it changed any: a cut-off
            // list says so with a plus. It is the folder's own read; the Git list
            // inside the tab counts what Git reports and can differ.
            badge: changedCount ? (
              <CountBadge compact count={changedCount} />
            ) : undefined,
          },
        ]
      : []),
    ...(run?.workspace_ref
      ? [
          {
            value: 'files',
            text: t('context.tabFiles'),
            label: t('context.tabFiles'),
            icon: <FolderTree aria-hidden="true" />,
            pinned: true,
          },
        ]
      : []),
    // The app the session serves on a local port. Only a launched session has one.
    ...(run && !theirs
      ? [
          {
            value: 'preview',
            text: t('preview.title'),
            label: (
              <KeyedTab command="surface.preview">
                {t('preview.title')}
              </KeyedTab>
            ),
            icon: <AppWindow aria-hidden="true" />,
            pinned: true,
          },
        ]
      : []),
    // It stands for Changes for a person without Git, so it too is always on the strip.
    ...(showResults
      ? [
          {
            value: 'results',
            text: t('context.tabResults'),
            label: t('context.tabResults'),
            icon: <Download aria-hidden="true" />,
            pinned: true,
            badge: changedCount ? (
              <CountBadge compact count={changedCount} />
            ) : undefined,
          },
        ]
      : []),
    ...(hasActivity
      ? [
          {
            value: 'activity',
            text: t('context.tabActivity'),
            label: t('context.tabActivity'),
            icon: <Activity aria-hidden="true" />,
          },
        ]
      : []),
    {
      value: 'context',
      text: t('surface.pane.context'),
      label: t('surface.pane.context'),
      icon: <Info aria-hidden="true" />,
    },
    ...registered.map((p) => ({
      value: p.id,
      text: t(p.labelKey),
      label: t(p.labelKey),
      icon: <p.icon />,
    })),
  ]
  const asked = onPanel ? (panel ?? firstTab) : (panel ?? localTab ?? firstTab)
  // An agent's address opens the Agents tab with that agent chosen.
  const tab =
    agentOfPanel(asked) || options.some((o) => o.value === asked)
      ? asked
      : 'context'
  const stripTab = agentOfPanel(tab) ? 'agents' : tab
  // The line a person inspects comes into view with the details it is the last part of.
  const wire = useRef<HTMLElement>(null)
  useEffect(() => {
    if (inspected) wire.current?.scrollIntoView?.({ block: 'nearest' })
  }, [inspected, stripTab])
  // The inspector is this pane's Details: the thread marks the line it shows only while it
  // is in front.
  useEffect(() => {
    onTab?.(stripTab)
    return () => onTab?.(null)
  }, [onTab, stripTab])
  const extension = registered.find((p) => p.id === tab)
  // What the Agents tab can say of the agents: a session this person reads no run of has
  // nothing to read them from, and a tool whose record the engine does not read is said so.
  const lineageRead: LineageRead =
    !run || theirs
      ? 'unknown'
      : !hasActivity || run.transport === 'remote-control'
        ? 'unread'
        : activity.isError
          ? 'failed'
          : !activity.data
            ? 'loading'
            : activity.data.transcript === 'missing'
              ? 'missing'
              : 'read'
  const display = sessionDisplayState({ runs: run ? [run] : [], live })
  const panelSession: SessionPanelSession = {
    ref: run?.run_ref ?? live?.live_ref ?? session.sessionRef ?? '',
    workspaceRef: run?.workspace_ref,
    tool: run?.provider_driver || live?.provider,
    state: display.runState ?? display.observedState,
  }

  if (!target)
    return (
      <EmptyState
        icon={<Compass />}
        title={t('context.noneTitle')}
        description={t('context.noneDescription')}
      />
    )
  // While the session loads, the pane holds its shape and says nothing about it: its tabs
  // and its state wait for the session they describe (a run-less read said «Idle»).
  if (resolution.loading)
    return (
      <div
        className="flex min-h-0 flex-1 flex-col gap-4"
        data-testid="session-context-loading"
        aria-busy="true"
      >
        <Skeleton className="h-8 w-56 shrink-0" />
        <Skeleton className="h-28 w-full rounded-card" />
      </div>
    )
  // A session whose read answered 404 (another person's, or none) has no facts to show:
  // the pane says what the thread says, never a state («Idle») of a session nobody read.
  if (resolution.notFound)
    return (
      <EmptyState
        icon={<Compass />}
        title={t('narrative.notFoundTitle')}
        description={t('narrative.notFoundDescription')}
      />
    )

  const none = t('context.none')
  const notDeclared = t('context.notDeclared')

  const contextBody = (
    <>
      {/* The session in words first (the regression design); the references stay below. */}
      <SessionFacts
        session={session}
        run={run}
        account={(profile && profileName(profile)) || null}
        accountRef={
          profile
            ? profile.account_name
              ? profile.profile_ref
              : undefined
            : unreadIsAccount
              ? profileRef
              : undefined
        }
        workspace={folderName}
      />
      {/* What the session changed in its folder, as Changes lists it; committing and the
          diff are Changes' own, one click away (the orange Commit is there). Hidden when
          the person has no Git permission (members use the Results tab instead). */}
      {canGit && run && changes.data?.files.length ? (
        <ChangesInFolder
          files={changes.data.files}
          truncated={changes.data.truncated}
          onCommit={showChanges}
          onOpen={(path) => {
            setDiffRequest((last) => ({
              run: run.run_ref,
              path,
              n: (last?.n ?? 0) + 1,
            }))
            showChanges()
          }}
        />
      ) : null}
      {/* What the thread's header no longer says: who manages the session, its mode, the
          folder, what it did and its evidence. A session with no conversation of its own
          paints this block as the thread's body instead (`session-narrative.tsx`). */}
      {/* Another person's session already paints it as the thread's body. */}
      {hasThread(resolution) && !theirs && onExpandEvidence ? (
        <SessionOverview
          resolution={resolution}
          evidence={evidence}
          onExpandEvidence={onExpandEvidence}
          peerSessions={peerSessions}
          frameCwd={frameCwd}
          showMode={false}
        />
      ) : null}
      <SessionAllowances
        sessionRef={run?.canonical_sid ?? live?.canonical_sid}
        active={!!run && ['running', 'idle', 'starting'].includes(run.state)}
      />
      {/* The folder's scripts and the agents the session spawned. */}
      {run?.workspace_ref && canRunScripts && terminalFolder ? (
        <SessionScripts
          runRef={run.run_ref}
          workspaceRef={terminalFolder}
          projectRef={run.workspace_ref}
        />
      ) : null}
      {run && hasActivity ? (
        <SessionSubagents run={run} onOpen={(agent) => openAgent(agent)} />
      ) : null}
      {/* TECHNICAL DETAILS, last and closed: the references, the frames the conversation does
          not read and the selected line as the tool sent it. A line a person inspects opens it. */}
      <details
        key={inspected?.id ?? ''}
        open={!!inspected}
        data-testid="context-details"
      >
        <summary className="cursor-pointer text-caption font-medium text-foreground">
          {t('details.technical')}
        </summary>
        <section data-testid="context-scope">
          <h3 className="text-caption font-medium text-foreground">
            {t('context.scopeTitle')}
          </h3>
          <p className="text-caption text-muted-foreground">
            {t('context.scopeHint')}
          </p>
          <MetadataRows
            undeclaredLabel={(count) =>
              t('context.undeclaredFields', { count })
            }
            rows={[
              {
                key: 'tenant',
                label: t('context.tenant'),
                present: Boolean(org.name),
                content: (
                  <span className="text-caption text-foreground">
                    {org.name || none}
                  </span>
                ),
              },
              {
                key: 'workspace',
                label: t('context.workspace'),
                present: Boolean(
                  (canReadWorkspace && workspaceQuery.isSuccess) || workspaceId,
                ),
                content:
                  canReadWorkspace && workspaceQuery.isSuccess ? (
                    <span className="text-caption text-foreground">
                      {workspaceQuery.data.name}
                    </span>
                  ) : (
                    <RefChip value={workspaceId} absent={notDeclared} />
                  ),
              },
              {
                key: 'folder',
                label: t('context.folder'),
                present: Boolean(run?.workspace_ref || run?.workspace_path),
                content: run?.workspace_ref ? (
                  folderName ? (
                    <span className="text-caption text-foreground">
                      {folderName}
                    </span>
                  ) : (
                    <RefChip value={run.workspace_ref} absent={notDeclared} />
                  )
                ) : (
                  <span className="text-caption text-muted-foreground">
                    {run?.workspace_path ? (
                      <>
                        {t('context.temporaryFolder')}{' '}
                        <PathText value={run.workspace_path} wrap />
                      </>
                    ) : (
                      notDeclared
                    )}
                  </span>
                ),
              },
              ...(canGit && run?.worktree_branch
                ? [
                    {
                      key: 'worktree',
                      label: t('agentops:info.worktreeBranch'),
                      present: true,
                      content: <PathText value={run.worktree_branch} wrap />,
                    },
                  ]
                : []),
              ...(run?.started_by_schedule
                ? [
                    {
                      key: 'schedule',
                      label: t('agentops:info.startedBySchedule'),
                      present: true,
                      content: (
                        <span className="text-caption text-foreground [overflow-wrap:anywhere]">
                          {run.started_by_schedule.name ||
                            run.started_by_schedule.schedule_id}
                        </span>
                      ),
                    },
                  ]
                : []),
              ...(run?.source_url && sourceItemLabel(run.source_url)
                ? [
                    {
                      key: 'source',
                      label: t('agentops:info.sourceItem'),
                      present: true,
                      content: (
                        <a
                          href={run.source_url}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="break-all text-caption text-foreground underline-offset-2 hover:underline"
                        >
                          {sourceItemLabel(run.source_url)}
                        </a>
                      ),
                    },
                  ]
                : []),
              {
                key: 'environment',
                label: t('context.environment'),
                present: Boolean(
                  live?.environment_ref || run?.provider_environment_ref,
                ),
                content: (
                  <span className="text-caption text-foreground">
                    {live?.environment_ref || run?.provider_environment_ref
                      ? t('context.thisNode')
                      : notDeclared}
                  </span>
                ),
              },
              {
                key: 'provider',
                label: t('context.provider'),
                present: Boolean(live?.provider || run?.provider_driver),
                content:
                  live?.provider || run?.provider_driver ? (
                    <span className="text-caption text-foreground">
                      {live?.provider || run?.provider_driver}
                    </span>
                  ) : (
                    <span className="text-caption text-muted-foreground">
                      {notDeclared}
                    </span>
                  ),
              },
              {
                key: 'profile',
                label: t('context.profile'),
                present: Boolean(profileLabel),
                content: profileLabel ? (
                  <span
                    className="text-caption text-foreground"
                    title={profileRef || undefined}
                  >
                    {profileLabel}
                  </span>
                ) : (
                  <span className="text-caption text-muted-foreground">
                    {none}
                  </span>
                ),
              },
            ]}
          />
        </section>

        <section data-testid="context-work-scope">
          <h3 className="text-caption font-medium text-foreground">
            {t('context.workTitle')}
          </h3>
          <p className="text-caption text-muted-foreground">
            {t('context.workHint')}
          </p>
          <MetadataRows
            undeclaredLabel={(count) =>
              t('context.undeclaredFields', { count })
            }
            rows={[
              {
                key: 'processState',
                label: t('context.processState'),
                present: Boolean(run?.process_state),
                content: (
                  <span
                    data-testid="context-process-state"
                    className="text-caption"
                  >
                    {run?.process_state
                      ? t(`context.lifecycle.${run.process_state}`, {
                          defaultValue: run.process_state,
                        })
                      : t('context.notRecorded')}
                  </span>
                ),
              },
              {
                key: 'activityState',
                label: t('context.activityState'),
                present: Boolean(run?.state),
                content: (
                  <span
                    data-testid="context-activity-state"
                    className="text-caption"
                  >
                    {run?.state
                      ? t(`context.lifecycle.${run.state}`, {
                          defaultValue: run.state,
                        })
                      : t('context.notRecorded')}
                  </span>
                ),
              },
              ...(run?.tool_mode
                ? [
                    {
                      key: 'toolMode',
                      label: t('context.toolMode'),
                      present: true,
                      content: (
                        <span
                          data-testid="context-tool-mode"
                          className="text-caption"
                        >
                          {run.tool_mode}
                        </span>
                      ),
                    },
                  ]
                : []),
              {
                key: 'workRole',
                label: t('context.workRole'),
                present: Boolean(run?.work_scope),
                content: (
                  <span className="text-caption">
                    {run?.work_scope
                      ? t(`context.workRoles.${run.work_scope.role}`)
                      : t('context.notRecorded')}
                  </span>
                ),
              },
              {
                key: 'workWorkspace',
                label: t('context.workWorkspace'),
                present: Boolean(run?.work_scope?.workspace_id),
                content: (
                  <RefChip
                    value={run?.work_scope?.workspace_id}
                    absent={t('context.notRecorded')}
                  />
                ),
              },
              ...(run?.work_scope?.capabilities?.length
                ? [
                    {
                      key: 'workActions',
                      label: t('context.workActions'),
                      present: true,
                      content: (
                        <ul className="text-caption">
                          {run.work_scope.capabilities.map((action) => (
                            <li key={action}>
                              {t(
                                `agentops:profiles.workGrant.capabilities.${action.replace('.', '_')}`,
                              )}
                            </li>
                          ))}
                        </ul>
                      ),
                    },
                  ]
                : []),
            ]}
          />
        </section>

        <section data-testid="context-identifiers">
          <h3 className="text-caption font-medium text-foreground">
            {t('context.identifiersTitle')}
          </h3>
          <p className="text-caption text-muted-foreground">
            {t('context.identifiersHint')}
          </p>
          <MetadataRows
            undeclaredLabel={(count) =>
              t('context.undeclaredFields', { count })
            }
            rows={[
              {
                key: 'tenant',
                label: t('context.tenant'),
                present: Boolean(org.tenant || activeTenant),
                content: (
                  <RefChip value={org.tenant || activeTenant} absent={none} />
                ),
              },
              {
                key: 'workspace',
                label: t('context.workspace'),
                present: Boolean(workspaceId),
                content: <RefChip value={workspaceId} absent={notDeclared} />,
              },
              {
                key: 'folder',
                label: t('context.folder'),
                present: Boolean(run?.workspace_ref),
                content: <RefChip value={run?.workspace_ref} absent={none} />,
              },
              {
                key: 'environment',
                label: t('context.environment'),
                present: Boolean(
                  live?.environment_ref || run?.provider_environment_ref,
                ),
                content: (
                  <RefChip
                    value={
                      live?.environment_ref || run?.provider_environment_ref
                    }
                    absent={none}
                  />
                ),
              },
              {
                key: 'profile',
                label: t('context.profile'),
                present: Boolean(profileRef),
                content: <RefChip value={profileRef} absent={none} />,
              },
              {
                key: 'sessionRef',
                label: t('context.sessionRef'),
                present: Boolean(session.sessionRef),
                content: <RefChip value={session.sessionRef} absent={none} />,
              },
              {
                key: 'liveRef',
                label: t('context.liveRef'),
                present: Boolean(live?.live_ref || session.liveRef),
                content: (
                  <RefChip
                    value={live?.live_ref || session.liveRef}
                    absent={none}
                  />
                ),
              },
              {
                key: 'runRef',
                label: t('context.runRef'),
                present: Boolean(run?.run_ref),
                content: <RefChip value={run?.run_ref} absent={none} />,
              },
              ...(session.echoes?.length
                ? [
                    {
                      key: 'echoes',
                      label: t('context.echoes'),
                      present: true,
                      content: (
                        <span className="flex flex-wrap justify-end gap-1">
                          {session.echoes.map((e) => (
                            <RefChip
                              key={e.live_ref}
                              value={e.live_ref}
                              absent={none}
                            />
                          ))}
                        </span>
                      ),
                    },
                  ]
                : []),
              ...(live?.canonical_sid
                ? [
                    {
                      key: 'canonicalSid',
                      label: t('context.canonicalSid'),
                      present: true,
                      content: (
                        <RefChip value={live.canonical_sid} absent={none} />
                      ),
                    },
                  ]
                : []),
              ...(live?.source_binding_ref
                ? [
                    {
                      key: 'binding',
                      label: t('context.binding'),
                      present: true,
                      content: (
                        <RefChip
                          value={live.source_binding_ref}
                          absent={none}
                        />
                      ),
                    },
                  ]
                : []),
              {
                key: 'engine',
                label: t('context.engine'),
                present: Boolean(live?.engine),
                content: (
                  <span className="text-caption text-foreground">
                    {live?.engine || notDeclared}
                  </span>
                ),
              },
              {
                key: 'posture',
                label: t('context.posture'),
                present: Boolean(live?.posture),
                content: (
                  <span className="text-caption text-foreground">
                    {live?.posture
                      ? t(`card.postureValue.${live.posture}`, {
                          defaultValue: live.posture,
                        })
                      : notDeclared}
                  </span>
                ),
              },
              ...(run
                ? [
                    {
                      key: 'governance',
                      label: t('context.governance'),
                      present: true,
                      content: (
                        <ul className="flex flex-col gap-0.5 text-caption text-muted-foreground">
                          <li>
                            {run.pep_provisioned
                              ? t('context.pepOn')
                              : t('context.pepOff')}
                          </li>
                          <li>
                            {run.record_io
                              ? t('context.recordOn')
                              : t('context.recordOff')}
                          </li>
                          {run.approval_ref ? (
                            <li className="flex items-center gap-1.5">
                              {t('context.approval')}
                              <RefChip value={run.approval_ref} absent={none} />
                            </li>
                          ) : null}
                        </ul>
                      ),
                    },
                  ]
                : []),
            ]}
          />
        </section>

        {unknownFrames?.length ? (
          <section data-testid="context-unknown-frames">
            <h3 className="text-caption font-medium text-foreground">
              {t('details.unknownFrames', { count: unknownFrames.length })}
            </h3>
            <pre className="mt-2 max-h-64 overflow-auto whitespace-pre-wrap break-words rounded-md border border-border bg-muted p-2 font-mono text-caption text-foreground">
              {prettyLines(unknownFrames)}
            </pre>
          </section>
        ) : null}

        {/* The line a person selected, as the tool sent it; nothing to explain until then. */}
        {inspected ? (
          <section ref={wire}>
            <h3 className="text-caption font-medium text-foreground">
              {t('context.wireTitle')}
            </h3>
            <p className="text-caption text-muted-foreground">
              {t('context.wireHint')}
            </p>
            <pre
              data-testid="context-wire"
              className="mt-2 max-h-64 overflow-auto whitespace-pre-wrap break-words rounded-md border border-border bg-muted p-2 font-mono text-caption text-foreground"
            >
              {prettyLines(inspected.raw)}
            </pre>
          </section>
        ) : null}
      </details>
    </>
  )
  const changesBody = (
    <>
      {run ? null : (
        <PaneNote icon={<GitCompareArrows aria-hidden="true" />}>
          {t('context.noChanges')}
        </PaneNote>
      )}
      {/* What the session changed comes first, each file with its lines under its row: it is
          what a person reviews beside the conversation. */}
      {run ? (
        <SessionChanges
          key={`changes:${run.run_ref}`}
          run={run}
          openRequest={diffRequest}
        />
      ) : null}
      {/* Then what a person does with it, in the order it is done: commit, push, open the
          pull request. */}
      {run ? (
        <SessionGit
          run={run}
          onViewDiff={(path) =>
            setDiffRequest((last) => ({
              run: run.run_ref,
              path,
              n: (last?.n ?? 0) + 1,
            }))
          }
        />
      ) : null}
      {/* And the publication targets of its workspace. Keyed by run: another session is another decision, never this one's open dialog.
          Once the folder's status names its HEAD, the Git panel above pushes and opens the
          pull request on the target it serves, whose row here drops only Publish and keeps
          Ship and its pull request links; every other target keeps its whole row. */}
      {run ? (
        <SessionPublish
          key={run.run_ref}
          run={run}
          gitPanel={!!pushableHead(git.data)}
        />
      ) : null}
    </>
  )
  // A renewed credential is the same person: the file they are editing stays mounted.
  const filesBody = (
    <SessionFiles
      key={`${boundary.principal}|${boundary.tenant}:${run?.run_ref ?? ''}`}
      run={run}
      workspace={workspace}
      canRead={canReadWorkspaces}
      loading={
        workspacesQuery.isPending && workspacesQuery.fetchStatus !== 'idle'
      }
      failed={workspacesQuery.isError}
      onRetry={() => void workspacesQuery.refetch()}
    />
  )

  return (
    <div
      className="flex min-h-0 flex-1 flex-col gap-4"
      data-testid="session-context"
    >
      {/* THE SIDE PANE HAS TABS: Agents (the session and the agents it spawned, as one
          lineage), Changes (what the session changed, and publishing it), Files (the folder
          it works in), Preview (the app it serves on a local port), Results (what a person
          without Git downloads), Activity (what the tool is doing: its background tasks, files
          and task list), Details (what the header no longer says, the scope and the
          references), then whatever a build registers. */}
      <div className="shrink-0">
        <PaneTabs
          label={t('context.panels')}
          moreLabel={t('context.morePanels')}
          options={options}
          value={stripTab}
          onValueChange={(value) =>
            // Back on the Agents tab, the agent whose page is open is the one chosen in it.
            choose(value === 'agents' && agent ? agentPanel(agent) : value)
          }
        />
      </div>
      {/* THE TAB FILLS THE HEIGHT UNDER THE BAR AND SCROLLS ON ITS OWN: the bar never moves
          between tabs, and the terminal or the Files split takes all of it. */}
      <div
        data-testid="session-pane-body"
        className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto"
      >
        {extension ? (
          <PanelSlot key={extension.id} className="flex flex-1 flex-col">
            <extension.Component session={panelSession} />
          </PanelSlot>
        ) : null}
        {/* Keyed by run: another session's activity is another read. */}
        {!extension && tab === 'activity' && run ? (
          <SessionActivity
            key={run.run_ref}
            run={run}
            onOpenAgent={(agent) => openAgent(agent)}
            onOpenChanges={() => {
              const next = canGit ? 'changes' : 'results'
              setLocalTab(next)
              onPanel?.(next)
            }}
          />
        ) : null}
        {/* Keyed by session: another session is another lineage. */}
        {!extension && stripTab === 'agents' ? (
          <SessionLineage
            key={run?.run_ref ?? session.key}
            session={session}
            run={run}
            agents={agents}
            read={lineageRead}
            onRetry={() => void activity.refetch()}
            folder={folderName}
            selected={agentOfPanel(tab)}
            onSelect={openAgent}
          />
        ) : null}
        {!extension && tab === 'results' && showResults && run ? (
          <SessionResults key={run.run_ref} run={run} />
        ) : null}
        {!extension && tab === 'changes' && canGit ? changesBody : null}
        {!extension && tab === 'files' ? filesBody : null}
        {/* Keyed by run: another session's preview is another URL. */}
        {!extension && tab === 'preview' && run ? (
          <SessionPreview key={run.run_ref} run={run} />
        ) : null}
        {!extension && tab === 'context' ? contextBody : null}
      </div>
    </div>
  )
}

/**
 * The registered folder a session really works in. A file or shell route is jailed by its
 * registered reference, and a worktree's original reference still names the checkout, so
 * the worktree's own registration is resolved here. The DTO's root_path is never changed:
 * that would silently send writes to the old reference. Files and Terminal share this.
 */
export function useRunFolder({
  run,
  workspace,
  canRead,
  loading,
  failed,
  onRetry,
}: {
  run: RunDTO | undefined
  workspace: WorkspaceDTO | undefined
  canRead: boolean
  loading: boolean
  failed: boolean
  onRetry: () => void
}) {
  const { activeTenant } = useAuth()
  const boundary = useAuthBoundary()
  const path = run?.workspace_path
  const differentRoot = !!path && !!workspace && path !== workspace.root_path
  const actualKey = [
    ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
    'workspace-files-root',
    path,
  ]
  const actualQuery = useQuery({
    queryKey: actualKey,
    placeholderData: keepAcrossRenewal(actualKey),
    queryFn: ({ signal }) =>
      agentOpsApi.listWorkspaces(
        { root_path: path!, state: 'active', limit: 1 },
        { tenant: activeTenant!, signal },
      ),
    enabled: canRead && !!activeTenant && differentRoot,
  })
  const actual = differentRoot
    ? actualQuery.data?.items.find(
        (w) => w.root_path === path && w.state === 'active',
      )
    : run?.worktree_branch && !path
      ? undefined
      : workspace
  const retry = () => {
    onRetry()
    if (differentRoot) void actualQuery.refetch()
  }
  return {
    actual,
    retry,
    loading: loading || (differentRoot && actualQuery.isPending),
    failed: failed || (differentRoot && actualQuery.isError),
  }
}

/**
 * The folder the session works in, in the workspace browser the Workspaces view opens.
 * Four answers, never merged: nothing to browse, no right to browse it, the read is on its
 * way, and the read failed (with a way to ask again).
 */
function SessionFiles({
  run,
  workspace,
  canRead,
  loading,
  failed,
  onRetry,
}: {
  run: RunDTO | undefined
  workspace: WorkspaceDTO | undefined
  canRead: boolean
  loading: boolean
  failed: boolean
  onRetry: () => void
}) {
  const { t } = useTranslation(['sessions', 'common'])
  const folder = useRunFolder({
    run,
    workspace,
    canRead,
    loading,
    failed,
    onRetry,
  })
  const { actual, retry } = folder
  loading = folder.loading
  failed = folder.failed
  if (!run?.workspace_ref)
    return (
      <PaneNote
        data-testid="context-no-files"
        icon={<FolderTree aria-hidden="true" />}
      >
        {t('sessions:context.noFiles')}
      </PaneNote>
    )
  if (!canRead)
    return (
      <PaneNote
        data-testid="context-files-forbidden"
        icon={<FolderTree aria-hidden="true" />}
      >
        {t('sessions:context.filesNoAccess')}
      </PaneNote>
    )
  if (loading)
    return (
      <div
        aria-busy="true"
        data-testid="context-files-loading"
        className="flex flex-col gap-2"
      >
        <Skeleton className="h-5 w-2/3" />
        <Skeleton className="h-5 w-full" />
        <Skeleton className="h-5 w-1/2" />
      </div>
    )
  if (failed)
    return (
      <div
        role="alert"
        data-testid="context-files-failed"
        className="flex items-center gap-2 text-caption text-warning"
      >
        <span className="min-w-0 flex-1">
          {t('sessions:context.filesFailed')}
        </span>
        <Button variant="secondary" size="sm" onClick={retry} offlineOk>
          {t('common:actions.retry')}
        </Button>
      </div>
    )
  if (!actual)
    return (
      <PaneNote
        data-testid="context-files-forbidden"
        icon={<FolderTree aria-hidden="true" />}
      >
        {t('sessions:context.filesUnavailable')}
      </PaneNote>
    )
  return <WorkspaceBrowser workspace={actual} activeRun={run} />
}

/** Context's «Changes in the folder»: the files the session changed, each with its lines,
 * then «Commit changes» (secondary: the commit itself is the Changes tab's primary) and
 * «View diff». Both, and a file's row, go to Changes. */
function ChangesInFolder({
  files,
  truncated,
  onCommit,
  onOpen,
}: {
  files: RunChangesDTO['files']
  truncated: boolean
  onCommit: () => void
  onOpen: (path: string) => void
}) {
  const { t } = useTranslation('sessions')
  const id = useId()
  return (
    <section aria-labelledby={id} className="flex min-w-0 flex-col gap-2">
      <h3 id={id} className="text-caption font-medium text-foreground">
        {t('context.changesInFolder')}
      </h3>
      <ChangedFileList
        files={files}
        onOpen={onOpen}
        testId="context-changes"
        foot={
          truncated ? t('changes.truncated', { count: files.length }) : null
        }
      />
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="secondary" size="sm" onClick={onCommit}>
          <GitCommitHorizontal aria-hidden="true" />
          {t('context.commitChanges')}
        </Button>
        <ViewDiffButton files={files} onOpen={onOpen} />
      </div>
    </section>
  )
}
