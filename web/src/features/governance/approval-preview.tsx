// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT WILL RUN, BEFORE APPROVE (SC sweep on 09b, Root URGENT): the queue showed
// claude.tool.use, a #plan/singleuse reference and session:osn_…, and the Approve dialog
// only audit wording. A reviewer approved without seeing the command. The request now
// leads with the session, its folder, who asks and the tool, then the reviewed text
// exactly as the engine stored it (`review`, PEP/N1). Without that field it says so in
// one line; the stored `reason` is never cut up to fake it. The references go behind
// Details.
import { useQuery } from '@tanstack/react-query'
import type { TFunction } from 'i18next'
import { CircleAlert, CircleCheck, Waypoints } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { KvList, KvRow } from '@/components/ui/kv'
import { Notice } from '@/components/ui/notice'
import { PathText } from '@/components/ui/path-text'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type { RunDTO } from '@/lib/api/sessions/types'
import { sessionNameLadder } from '@/features/home/work-line'
import { sessionsApi, sessionsKeys } from '@/features/sessions/api'
import { runAwaitedApproval, runName } from '@/features/sessions/provenance'
import { useMemberNames } from '@/features/shared'
import { readableAction } from '@/components/layout/bell-events'
import { useAuth } from '@/lib/auth/context'
import { cn } from '@/lib/utils'
import { RelTime } from '@/features/shared/rel-time'
import { useClock } from '@/features/shared/clock'
import './i18n'
import { governanceApi, governanceKeys } from './api'
import type { ApprovalDTO } from './types'

const SESSION_ACTOR = 'session:'

/** The session a request belongs to: its `session_ref`, or the session that asked (the
 * audit actor `session:<id>`, a structured kind:id, not free text). */
export function approvalSessionId(a: ApprovalDTO): string | undefined {
  if (a.session_ref) return a.session_ref
  return a.requested_by?.startsWith(SESSION_ACTOR)
    ? a.requested_by.slice(SESSION_ACTOR.length) || undefined
    : undefined
}

/** The session's name and folder, from the reads the Sessions page makes. A waiting run
 * names its request (`runAwaitedApproval` is this approval's id, the join the rail's
 * "Needs you" already makes); otherwise the session's live row. Unread or not permitted:
 * undefined, and the preview says less rather than guessing.
 *
 * A name cut from the first message, or a live line of what the session does, is its
 * person's own words: they name the session to that person alone. Everyone else who may
 * decide its requests reads the name somebody typed, else its tool and its folder. */
export function useApprovalSession(approval: ApprovalDTO) {
  const { activeTenant, can, principal } = useAuth()
  const { t } = useTranslation('governance')
  const id = approvalSessionId(approval)
  const runParams = { limit: 200 }
  const runs = useQuery({
    queryKey: agentOpsKeys.runs(activeTenant, runParams),
    queryFn: () => agentOpsApi.listRuns(runParams),
    enabled: !!id && can('sessions:run:read'),
    staleTime: 10_000,
  })
  const waiting = runs.data?.items.find(
    (r) => runAwaitedApproval(r) === approval.id,
  )
  const params = { session_ref: id ?? '', limit: 5 }
  const live = useQuery({
    queryKey: sessionsKeys.live(activeTenant, params),
    queryFn: () => sessionsApi.live(params),
    enabled: !waiting && !!id && can('sessions:live:read'),
    staleTime: 30_000,
  })
  const row = live.data?.items.find(
    (r) => r.session_ref === id || r.canonical_sid === id,
  )
  const runRef = waiting ? undefined : row?.run_ref
  const run = useQuery({
    queryKey: agentOpsKeys.run(activeTenant, runRef ?? ''),
    queryFn: () => agentOpsApi.getRun(runRef as string),
    enabled: !!runRef && can('sessions:run:read'),
    staleTime: 30_000,
  })
  const owner = waiting ?? run.data
  const mine = owner
    ? owner.acts_for?.kind === 'user' &&
      !!principal?.user_id &&
      owner.acts_for.user_id === principal.user_id
    : !!principal?.actor && approval.launched_by === principal.actor
  const workspaceRef = owner?.workspace_ref
  const workspace = useQuery({
    queryKey: ['approval-preview', activeTenant, 'workspace', workspaceRef],
    queryFn: () => agentOpsApi.getWorkspace(workspaceRef as string),
    enabled: !!workspaceRef,
    staleTime: 60_000,
  })
  return {
    name:
      (owner && runName(mine ? owner : { ...owner, title: undefined })) ||
      (owner || row
        ? sessionNameLadder(null, mine ? row : undefined, t('preview.untitled'))
            .text
        : undefined),
    folder: workspace.data?.root_path,
    /** What the session reaches, as the run read reports it. */
    reaches: owner?.reaches,
  }
}

/** The rule that asked: the approval policy the engine matched (by name when this person
 * may read the rules), the default when none matched, or why its name is not shown.
 * Pending while the name is being read, so no line flashes a wrong answer. */
type RuleState =
  | { kind: 'named'; name: string }
  | { kind: 'default' | 'unreadable' | 'unknown' | 'pending' }

function useRuleState(approval: ApprovalDTO): RuleState {
  const { activeTenant, can } = useAuth()
  const readable = can('governance:policy:read')
  const ref = approval.policy_ref
  const policy = useQuery({
    queryKey: governanceKeys.policy(activeTenant, ref ?? ''),
    queryFn: () => governanceApi.getPolicy(ref as string),
    enabled: !!ref && readable,
    staleTime: 60_000,
  })
  if (!ref) return { kind: 'default' }
  if (!readable) return { kind: 'unreadable' }
  if (policy.isPending) return { kind: 'pending' }
  return policy.data?.name
    ? { kind: 'named', name: policy.data.name }
    : { kind: 'unknown' }
}

/** The rule that asked, as one sentence ("Matched: …"). Null while the name is being
 * read; a failed read says so and is never shown as a rule they may not read. */
export function useMatchedRule(approval: ApprovalDTO): string | null {
  const { t } = useTranslation('governance')
  const rule = useRuleState(approval)
  switch (rule.kind) {
    case 'pending':
      return null
    case 'named':
      return t('preview.matched', { rule: rule.name })
    case 'default':
      return t('preview.matchedDefault')
    case 'unreadable':
      return t('preview.matchedUnreadable')
    case 'unknown':
      return t('preview.matchedUnknown')
  }
}

/** The same rule as the value beside a "Rule" label: its name, or what stands for it. */
export function useRuleName(approval: ApprovalDTO): string | null {
  const { t } = useTranslation('governance')
  const rule = useRuleState(approval)
  if (rule.kind === 'pending') return null
  return rule.kind === 'named' ? rule.name : t(`preview.rule.${rule.kind}`)
}

/** Request subjects that are themselves a destination: a new network host, an MCP server.
 * What such a request reaches is the subject it names. */
const DESTINATION_SUBJECTS = new Set(['network_destination', 'mcp_server'])

type ApprovalReach = { path: string; access: string } | { text: string }

/** The full string for the tooltip of a clipped reach list. The visible form uses the
 * inert <path /> slot; replacing that slot only in the attribute cannot inject markup. */
function approvalReachText(
  item: ApprovalReach,
  t: TFunction<'governance'>,
): string {
  return 'path' in item
    ? t(`preview.reachFolder.${item.access}`).replace(
        '<path />',
        () => item.path,
      )
    : item.text
}

/** What a request reaches, as structured values: a folder stays a path until it is rendered,
 * so a translated sentence can give it PathText's middle cut instead of flattening it. */
export function approvalReaches(
  approval: ApprovalDTO,
  reaches: RunDTO['reaches'],
  t: TFunction<'governance'>,
): ApprovalReach[] {
  if (
    approval.subject_kind &&
    approval.subject_ref &&
    DESTINATION_SUBJECTS.has(approval.subject_kind)
  )
    return [{ text: approval.subject_ref }]
  if (!reaches) return []
  const known: ApprovalReach[] = [
    ...reaches.folders.map((folder) => ({
      path: folder.path,
      access: folder.access,
    })),
    ...reaches.hosts.map((text) => ({ text })),
    // A session nothing holds to a list of hosts reaches what this server reaches.
    ...(reaches.network === 'server'
      ? [{ text: t('preview.reachServerNetwork') }]
      : []),
  ]
  // A part the engine could not read is said, never left out as if the list were whole.
  return reaches.reason
    ? [...known, { text: t('preview.reachIncomplete') }]
    : known
}

/** What a request reaches, in a row of words. `whole` never cuts a folder: it is read in
 * full before a decision. */
function ReachList({
  reach,
  whole = false,
}: {
  reach: readonly ApprovalReach[]
  whole?: boolean
}) {
  return reach.map((item, index) => (
    <span key={index}>
      {index > 0 ? ', ' : null}
      {'path' in item ? (
        <Trans
          i18nKey={`preview.reachFolder.${item.access}`}
          ns="governance"
          components={{
            path: <PathText value={item.path} copy={false} wrap={whole} />,
          }}
        />
      ) : (
        item.text
      )}
    </span>
  ))
}

/** Why a request needs a person and what it would reach: the two lines a folded request
 * carries in its row. */
export function ApprovalWhy({
  approval,
  reaches,
  className,
}: {
  approval: ApprovalDTO
  reaches: RunDTO['reaches']
  className?: string
}) {
  const { t } = useTranslation('governance')
  const matched = useMatchedRule(approval)
  const reach = approvalReaches(approval, reaches, t)
  return (
    <span
      className={cn('flex min-w-0 flex-col gap-0.5 text-caption', className)}
      data-slot="approval-why"
    >
      {matched ? (
        <span className="flex min-w-0 items-center gap-1.5 text-text-2">
          <CircleCheck aria-hidden className="size-3.5 shrink-0" />
          <span className="min-w-0 truncate" title={matched}>
            {matched}
          </span>
        </span>
      ) : null}
      {reach.length > 0 ? (
        <span className="flex min-w-0 items-start gap-1.5 text-text-2">
          <Waypoints aria-hidden className="size-3.5 shrink-0" />
          <span
            className="min-w-0 truncate"
            title={`${t('preview.reaches')} ${reach
              .map((item) => approvalReachText(item, t))
              .join(', ')}`}
          >
            {t('preview.reaches')} <ReachList reach={reach} />
          </span>
        </span>
      ) : null}
    </span>
  )
}

/** A person's or an API token's own request, as the engine records the actor. */
const OWN_REQUEST = /^(user|token):./

/** What an earlier engine wrote before the words of a request it opened itself: the
 * action, the subject, its plan and who asked. */
const ENGINE_RECORD =
  /^(governed actuation approval opened by the (?:engine|control-plane) approval bridge\.[\s\S]*?)(?: \| ([\s\S]*))?$/
/** Who asked, on the last line of a request the engine opened for somebody it keeps no
 * field for (cmd/olivares/internal/approvalcore). Read on the engine's own requests only:
 * in anybody else's these are just words. */
const ASKER_LINE = /(?:^|\n)Asked by (\S+)$/
const ENGINE_ACTOR = 'local:engine:'
const openedByEngine = (a: ApprovalDTO) =>
  !!a.requested_by?.startsWith(ENGINE_ACTOR)

/** The request's own words, as a person reads them. What the engine wrote around them
 * stays whole under Details. Undefined when nobody wrote any. */
export function requestWords(approval: ApprovalDTO): string | undefined {
  const reason = approval.reason?.trim() ?? ''
  const record = ENGINE_RECORD.exec(reason)
  const words = record ? (record[2] ?? '') : reason
  return (
    (openedByEngine(approval) ? words.replace(ASKER_LINE, '') : words).trim() ||
    undefined
  )
}

/** The handle of who asks: a person who asks themselves, even to publish what another
 * person's session changed; else the person who launched the session, the one the engine
 * opened the request for, or whoever opened it. */
function requesterOf(a: ApprovalDTO): string | undefined {
  if (a.requested_by && OWN_REQUEST.test(a.requested_by)) return a.requested_by
  if (a.launched_by) return a.launched_by
  if (openedByEngine(a)) {
    const reason = a.reason?.trim() ?? ''
    const asker =
      ASKER_LINE.exec(reason) ??
      / requested_by=(\S+)/.exec(ENGINE_RECORD.exec(reason)?.[1] ?? '')
    if (asker) return asker[1]
  }
  return a.requested_by
}

/** Who asks, in words: the session itself, or the actor the engine recorded. */
function askedBy(
  a: ApprovalDTO,
  t: (k: string, options?: { name: string }) => string,
  name?: string | null,
  actor?: string | null,
): string {
  const requester = requesterOf(a)
  if (!requester) return '—'
  const person = requester.startsWith(SESSION_ACTOR)
    ? t('preview.askedBySession')
    : (name ??
      (requester === actor
        ? t('preview.you')
        : requester.startsWith('user:')
          ? t('preview.member')
          : requester.startsWith('token:')
            ? t('preview.apiToken')
            : requester.startsWith(ENGINE_ACTOR)
              ? 'Olivares AI'
              : requester))
  if (requester !== a.launched_by) return person
  if (a.action === SESSION_LAUNCH)
    return t('preview.askedByForSession', { name: person })
  // A Claude Code hook or a gateway call outside a session names its person too. A
  // publication names whose session made its change, also when it names no session.
  return approvalSessionId(a) || a.change_class
    ? t('preview.askedByThroughSession', { name: person })
    : person
}

/** The action of a session launch's own approval: the session does not exist yet. */
const SESSION_LAUNCH = 'sessions.run.launch'

/** The action of a tool's own permission request (cmd/olivares/providerapproval.go). */
const PROVIDER_APPROVAL = 'sessions.provider.approval'
/** Its reason, as the engine writes it: "Provider permission: driver=… method=… kind=…
 * run=… turn=… permissions=<JSON scope>". The fields before the scope are identifiers,
 * so the scope is what follows the first "permissions=". */
const PROVIDER_REASON =
  /^Provider permission: driver=\S+\s+method=\S+\s+kind=(\S+)\s+run=\S*\s+turn=\S*\s+permissions=/

/** The permission scope of a provider permission request, read from its structured reason;
 * null for any other request, or when the scope does not parse (a masked reason). */
function providerScope(
  approval: ApprovalDTO,
): { kind: string; CommandLine?: unknown; FilePaths?: unknown } | null {
  if (approval.action !== PROVIDER_APPROVAL) return null
  const head = PROVIDER_REASON.exec(approval.reason ?? '')
  if (!head) return null
  try {
    const scope: unknown = JSON.parse(approval.reason!.slice(head[0].length))
    return scope && typeof scope === 'object'
      ? { ...(scope as Record<string, unknown>), kind: head[1]! }
      : null
  } catch {
    return null
  }
}

/** A provider permission request that names no command and no path (HU-R32: OpenCode
 * sends "CommandLine":"","FilePaths":null today, and its review lists the permission
 * options, not an operation). It cannot show what will run, and must not look as if it
 * did. Only the structured scope decides (suppressing only for an engine-classified
 * question with no command or path, never because options or a warning are present). */
export function approvalCommandUnknown(approval: ApprovalDTO): boolean {
  const scope = providerScope(approval)
  if (!scope) return false
  const tool = approval.review?.tool
  if (tool === 'Command' || tool === 'File change') return false
  const noCommand =
    typeof scope.CommandLine !== 'string' || scope.CommandLine === ''
  const noPaths =
    scope.FilePaths == null ||
    (Array.isArray(scope.FilePaths) && scope.FilePaths.length === 0)
  if (!noCommand || !noPaths) return false
  return scope.kind !== 'question'
}

const PUBLISH_SUBJECT = 'gitpublish.target'
/** Requests, besides `*.tool` calls, whose approval makes the engine run something: an
 * MCP tool call (cmd/olivares/mcpgateway.go; its arguments are not in the reason), a
 * deploy plan the executor applies or retires (modules/deploy/lifecycle.go) and an
 * AgentCore export apply (cmd/olivares/agentcoreexportgate.go). */
const RUNS_ON_APPROVAL = new Set([
  PROVIDER_APPROVAL,
  'mcp.tool.call',
  'deploy.apply',
  'deploy.retire',
  'agentcore.export.apply',
  'agentcore.export.apply_weakening',
])

/** The requester's own reason, beside what will run: shown only when the reviewed text is
 * what runs (otherwise `ApprovalWhatRuns` already leads with the reason), and never the
 * structured scope a tool's permission request carries in place of words. */
export function approvalWhy(approval: ApprovalDTO): string | undefined {
  const reason = requestWords(approval)
  if (!reason || !approval.review?.text) return undefined
  if (
    approval.subject_kind === 'claude.tool' &&
    reason.startsWith('Claude Code requests ')
  )
    return undefined
  if (approval.action === PROVIDER_APPROVAL && PROVIDER_REASON.test(reason))
    return undefined
  return reason
}

/** Where a command, a tool call or a plan is expected: the requests the engine raises to
 * run something. Only on these is a missing review worth saying. A request a person
 * raised (a deploy, an export, a launch) runs nothing by itself, so the note would only
 * repeat under it. */
export function approvalExpectsCommand(approval: ApprovalDTO): boolean {
  return (
    !!approval.subject_kind?.endsWith('.tool') ||
    approval.subject_kind === PUBLISH_SUBJECT ||
    (!!approval.action && RUNS_ON_APPROVAL.has(approval.action))
  )
}

/** Reviewed text this long is cut to a few lines until the person opens it in full. */
export function reviewIsLong(text: string): boolean {
  return text.split('\n').length > 4 || text.length > 320
}

/** How long a request that just took a place on screen ignores Approve: the queue's poll
 * can swap or move it under a pointer already on its way to the button. */
export const FLAG_ARM_MS = 500

/**
 * One click approves only what the card shows in full: a reviewed command short enough
 * not to be cut, or a request that runs nothing by itself. A long command, one the tool
 * did not name, or a tool call stored without its review opens the request beside the
 * queue, where the whole of it is read above Approve once.
 */
export function oneClickApprove(approval: ApprovalDTO): boolean {
  if (approvalCommandUnknown(approval)) return false
  const text = approval.review?.text
  return text ? !reviewIsLong(text) : !approvalExpectsCommand(approval)
}

/** The reviewed text, verbatim and monospace; long text opens in full on demand. */
export function ReviewText({
  text,
  compact = false,
}: {
  text: string
  compact?: boolean
}) {
  const { t } = useTranslation('governance')
  const [all, setAll] = useState(false)
  const long = reviewIsLong(text)
  if (compact)
    return (
      <span
        data-slot="approval-review"
        className="block min-w-0 truncate font-mono text-caption text-foreground"
        title={text}
      >
        {text.replace(/\s*\n\s*/g, ' ')}
      </span>
    )
  return (
    <div className="flex min-w-0 flex-col items-start gap-1">
      <pre
        data-slot="approval-review"
        className={cn(
          'm-0 w-full overflow-x-auto whitespace-pre-wrap break-all rounded-md bg-muted px-2.5 py-2 font-mono text-caption text-foreground',
          long && !all && 'max-h-24 overflow-hidden',
        )}
      >
        {text}
      </pre>
      {long ? (
        <button
          type="button"
          className="text-caption text-foreground underline underline-offset-2"
          aria-expanded={all}
          onClick={() => setAll((v) => !v)}
        >
          {all ? t('preview.showLess') : t('preview.showAll')}
        </button>
      ) : null}
    </div>
  )
}

/** What will run, as the engine stored it for review: the reviewed text verbatim, a note
 * when the tool's request names no command, or the request's own words otherwise. */
export function ApprovalWhatRuns({ approval }: { approval: ApprovalDTO }) {
  const { t } = useTranslation('governance')
  const review = approval.review
  const toolCall = approval.subject_kind?.endsWith('.tool')
  const words = requestWords(approval)
  const warningBanner = review?.security_warning ? (
    <Notice
      tone="bad"
      icon={<CircleAlert />}
      data-testid="approval-security-warning"
    >
      <span className="font-semibold">
        {t('preview.securityWarning')}
        {': '}
      </span>
      <span className="break-words">{review.security_warning}</span>
    </Notice>
  ) : null
  if (approvalCommandUnknown(approval))
    return warningBanner ? (
      <div className="flex min-w-0 flex-col gap-2">
        {warningBanner}
        <p
          className="text-body text-warning"
          data-slot="approval-command-unknown"
        >
          {t('preview.commandUnknown')}
        </p>
      </div>
    ) : (
      <p
        className="text-body text-warning"
        data-slot="approval-command-unknown"
      >
        {t('preview.commandUnknown')}
      </p>
    )
  if (review?.text)
    return (
      <div className="flex min-w-0 flex-col gap-2">
        {warningBanner}
        <div className="flex min-w-0 flex-col gap-1">
          <span className="text-overline text-text-3">
            {t('preview.willRun')}
          </span>
          <ReviewText text={review.text} />
        </div>
      </div>
    )
  if (warningBanner) return warningBanner
  return (
    <div className="flex flex-col gap-1 text-body">
      {!toolCall && words ? (
        <p className="break-words font-medium">{words}</p>
      ) : !toolCall && approval.action ? (
        <p className="font-medium">{readableAction(approval.action)}</p>
      ) : null}
      {approvalExpectsCommand(approval) ? (
        <p className="text-text-2" data-slot="approval-no-review">
          {t('preview.noReview')}
        </p>
      ) : null}
    </div>
  )
}

/** The classes of change the engine records for a publication, each with its words. */
const CHANGE_CLASSES = new Set(['docs_only', 'code', 'sensitive'])

/** Who approved it so far, as names where the engine gives them, and how many it needs.
 * A decided-since read carries the people; a waiting request has them in its trail, read
 * only once somebody approved. A handle nobody can name is left out: the count says it. */
function useApprovedBy(approval: ApprovalDTO): string {
  const { t } = useTranslation('governance')
  const { activeTenant, can } = useAuth()
  const members = useMemberNames()
  const trail = useQuery({
    queryKey: governanceKeys.decisions(activeTenant, approval.id),
    queryFn: () => governanceApi.listDecisions(approval.id),
    enabled:
      !approval.decided_by &&
      approval.approve_count > 0 &&
      can('governance:approval:read'),
    staleTime: 10_000,
  })
  const names = approval.decided_by
    ? approval.decided_by
        .filter((p) => p.decision === 'approve')
        .map((p) => p.display_name || p.user_id)
    : can('user:read')
      ? (trail.data?.items ?? [])
          .filter((d) => d.decision === 'approve')
          .map((d) => members.nameOf(d.decider))
          .filter((name): name is string => !!name)
      : []
  return [
    ...names,
    t('approvals.progressOf', {
      approved: approval.approve_count,
      required: approval.required_approvals,
    }),
  ].join(', ')
}

/** One request, as a person reviews it: why, what runs, the rule that asked and what it
 * reaches, who asks, who approved, and when an open request lapses. */
export function ApprovalPreview({ approval }: { approval: ApprovalDTO }) {
  const { t } = useTranslation('governance')
  const now = useClock(true, { everyMs: 60_000 })
  const session = useApprovalSession(approval)
  const rule = useRuleName(approval)
  const asker = useAskedBy(approval)
  const approvedBy = useApprovedBy(approval)
  const why = approvalWhy(approval)
  const reach = approvalReaches(approval, session.reaches, t)
  const review = approval.review
  const toolCall = approval.subject_kind?.endsWith('.tool')
  return (
    <section
      className="flex min-w-0 flex-col gap-2"
      aria-label={toolCall ? t('preview.title') : t('preview.requestSummary')}
      data-slot="approval-preview"
    >
      {why ? (
        <p className="text-body break-words" data-slot="approval-reason">
          {why}
        </p>
      ) : null}
      <ApprovalWhatRuns approval={approval} />
      {/* One column of labels, so the facts of a request are read down one line. */}
      <KvList className="[&_dt]:w-28">
        {rule ? (
          <KvRow label={t('preview.ruleLabel')} align="start">
            {rule}
          </KvRow>
        ) : null}
        {reach.length > 0 ? (
          <KvRow label={t('preview.reachLabel')} align="start">
            <ReachList reach={reach} whole />
          </KvRow>
        ) : null}
        <KvRow label={t('preview.askedBy')} align="start">
          {asker}
        </KvRow>
        {session.name ? (
          <KvRow label={t('preview.session')} align="start">
            {session.name}
          </KvRow>
        ) : null}
        {session.folder ? (
          <KvRow label={t('preview.folder')} align="start">
            {/* Read in full before Approve: it wraps, it is not cut. */}
            <PathText value={session.folder} wrap />
          </KvRow>
        ) : null}
        {review?.tool ? (
          <KvRow label={t('preview.tool')} align="start">
            {review.tool}
          </KvRow>
        ) : null}
        {approval.change_class ? (
          <KvRow label={t('preview.touches')} align="start">
            <span className="flex min-w-0 flex-col gap-1">
              {CHANGE_CLASSES.has(approval.change_class) ? (
                <span>{t(`preview.changeClass.${approval.change_class}`)}</span>
              ) : null}
              {approval.change_paths?.map((path) => (
                <PathText key={path} value={path} />
              ))}
            </span>
          </KvRow>
        ) : null}
        <KvRow label={t('preview.approvedBy')} align="start">
          {approvedBy}
        </KvRow>
        {approval.status === 'pending' && approval.expires_at ? (
          // What happens at the end, as the engine does it: an open request past its
          // time is expired, nobody can decide it, and what it asked for never runs.
          // The clock decides which is true now, not the last poll.
          <KvRow label={t('detail.expiresAt')} align="start">
            <Trans
              i18nKey={
                Date.parse(approval.expires_at) > now
                  ? 'preview.lapses'
                  : 'preview.lapsed'
              }
              ns="governance"
              components={{ when: <RelTime ts={approval.expires_at} /> }}
            />
          </KvRow>
        ) : null}
      </KvList>
    </section>
  )
}

/** The engine's references for a request, behind one disclosure. */
export function ApprovalDetails({
  approval,
  open,
  children,
}: {
  approval: ApprovalDTO
  /** Starts open; the person folds it as any other. */
  open?: boolean
  children?: ReactNode
}) {
  const { t } = useTranslation('governance')
  return (
    <details className="group min-w-0" data-slot="approval-details" open={open}>
      <summary className="cursor-pointer text-caption text-text-2 select-none">
        {t('preview.details')}
      </summary>
      <div className="mt-2 flex min-w-0 flex-col gap-2">
        {children ?? (
          <KvList>
            {approval.action ? (
              <KvRow label={t('detail.action')} mono>
                {approval.action}
              </KvRow>
            ) : null}
            {approval.subject_kind ? (
              <KvRow label={t('detail.subjectKind')}>
                {approval.subject_kind}
              </KvRow>
            ) : null}
            {approval.subject_ref ? (
              <KvRow label={t('detail.subjectRef')} mono align="start">
                <span className="break-all">{approval.subject_ref}</span>
              </KvRow>
            ) : null}
            <KvRow label={t('preview.id')} mono>
              {approval.id}
            </KvRow>
            {approval.reason ? (
              <KvRow label={t('detail.reason')} align="start">
                <span className="break-words">{approval.reason}</span>
              </KvRow>
            ) : null}
          </KvList>
        )}
      </div>
    </details>
  )
}

/** What a request is called on one line: its tool and its session, else, where a person
 * raised it without writing why, the kind of request. Empty when its own words lead. */
export function approvalHead(
  approval: ApprovalDTO,
  sessionName: string | undefined,
): string {
  return (
    [approval.review?.tool, sessionName].filter(Boolean).join(' · ') ||
    (!approval.subject_kind?.endsWith('.tool') &&
    approval.action &&
    !requestWords(approval)
      ? readableAction(approval.action)
      : '')
  )
}

/** The list's Request cell: session and tool on the first line, what runs on the second
 * (one line; whole in the review), the folder on the third. */
export function ApprovalRequestCell({
  approval,
  className,
}: {
  approval: ApprovalDTO
  /** Another surface's width (Now's card fills its row); the list keeps its fixed column. */
  className?: string
}) {
  const { t } = useTranslation('governance')
  const session = useApprovalSession(approval)
  const review = approval.review
  const toolCall = approval.subject_kind?.endsWith('.tool')
  const words = requestWords(approval)
  // A request a person raised leads with their own words; the kind of request
  // ("Killswitch release") names it only when they wrote none (, audit finding 8).
  const head = approvalHead(approval, session.name)
  return (
    // A fixed width with every line cut to one: a long folder widened the column and
    // pushed Approve and Reject off the right edge at 1280 (Root, 09b capture review).
    // A span, because the queue's row is a button and holds phrasing content only.
    <span
      className={cn(
        'flex w-[20rem] min-w-0 max-w-[20rem] flex-col gap-0.5',
        className,
      )}
      data-slot="approval-request"
    >
      {head ? (
        <span className="truncate font-medium text-foreground">{head}</span>
      ) : null}
      {approvalCommandUnknown(approval) ? (
        <span
          className="text-caption text-warning"
          data-slot="approval-command-unknown"
        >
          {t('preview.commandUnknown')}
        </span>
      ) : review?.text ? (
        <ReviewText text={review.text} compact />
      ) : (
        <>
          {!toolCall && words ? (
            <span
              className={cn(
                'truncate',
                head
                  ? 'text-caption text-text-2'
                  : 'font-medium text-foreground',
              )}
              title={words}
            >
              {words}
            </span>
          ) : null}
          {approvalExpectsCommand(approval) ? (
            <span className="text-caption text-text-2">
              {t('preview.noReview')}
            </span>
          ) : null}
        </>
      )}
      {session.folder ? (
        // The row is a button: no copy action inside it, the cut and the hover stay.
        <PathText value={session.folder} tone="muted" copy={false} />
      ) : null}
      {/* On a phone only this column is in view: say that the row opens the decision. */}
      {approval.status === 'pending' ? (
        <span
          className="text-caption text-text-2 md:hidden"
          data-slot="approval-open-hint"
        >
          {t('preview.openToDecide')}
        </span>
      ) : null}
    </span>
  )
}

/** Who asks, as words only. The engine's handle stays in Details. */
export function useAskedBy(approval: ApprovalDTO): string {
  const { t } = useTranslation('governance')
  const members = useMemberNames()
  const { principal, can } = useAuth()
  const requester = requesterOf(approval)
  return askedBy(
    approval,
    t,
    can('user:read') && requester?.startsWith('user:')
      ? members.nameOf(requester)
      : null,
    principal?.actor,
  )
}

/** The queue's row names the person and opens nothing inside itself. */
export function AskedByName({ approval }: { approval: ApprovalDTO }) {
  return useAskedBy(approval)
}
