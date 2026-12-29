// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  useIsMutating,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import {
  ArrowUp,
  ChevronDown,
  MoreHorizontal,
  Shield,
  Square,
} from 'lucide-react'
import {
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ComponentProps,
  type KeyboardEvent,
  type MutableRefObject,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { Button } from '@/components/ui/button'
import { useOfflineGuard } from '@/components/ui/offline-actions'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { toast } from '@/components/ui/toaster'
import {
  PERMISSION_CHOICES,
  PERMISSION_MODE,
  PERMISSION_NAME,
  mayChoosePermission,
} from '@/features/agentops/session-launch'
import { usePermissionRestriction } from '@/features/agentops/permission-restriction'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { AttachButton, AttachmentTray } from '@/features/agentops/attachment-ui'
import { imagesIn, useImageDraft } from '@/features/agentops/attachments'
import { modelName, shortModelName } from '@/features/agentops/model-name'
import { SessionMode, useAccessWords } from '@/features/sessions/session-meter'
import { sessionsKeys } from '@/features/sessions/api'
import { ContextControls } from '@/features/sessions/context-controls'
import { switchChoice } from '@/features/sessions/live-switch-api'
import {
  AccountSelect,
  LiveSwitch,
} from '@/features/sessions/live-switch-controls'
import { QuickCommandsDialog } from '@/features/sessions/quick-commands-dialog'
import { MoveSessionDialog } from '@/features/sessions/session-move'
import { mentionGroups, slashGroups } from '@/features/sessions/slash-groups'
import { useQuickCommands } from '@/features/sessions/use-quick-commands'
import { ContextRing, useRunActivity } from '@/features/sessions/context-ring'
import { compactSession } from '@/features/sessions/compact-session'
import { toolName } from '@/lib/api/sessions/engine-tools'
import { ToolMark } from '@/features/agentops/tool-mark'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { useTurnInterrupt } from '@/features/agentops/turn-interrupt'
import '@/features/agentops/i18n'
import { providerName, providerOf } from '@/features/agentops/provider-name'
import { launchFailureMessage } from '@/lib/api/sessions/launch-readiness'
import { LaunchSpeedFields } from '@/features/agentops/launch-speed-fields'
import { findModel } from '@/features/agentops/model-catalog'
import {
  effortAfterModel,
  useModelChoices,
} from '@/features/agentops/model-choices'
import {
  EffortSelect,
  ModelList,
} from '@/features/agentops/model-effort-picker'
import {
  sendMode,
  useQueueTurn,
  useRunQueue,
} from '@/features/agentops/run-queue'
import { launchedByAnother } from '@/features/agentops/run-state-word'
import { sendBlockedReason, sendTurn } from '@/features/agentops/session-turn'
import {
  BUILD_MODE,
  PLAN_MODE,
  type RunDTO,
  type RunQueueDTO,
} from '@/lib/api/sessions/types'
import { isWorkBound } from '@/features/agentops/work-fence'
import { useOpensAtEdition } from '@/features/console/commercial-edition'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { BackgroundTaskStrip } from '@/features/sessions/background-task-strip'
import { ComposerCitationTray } from '@/features/sessions/citation-chips'
import {
  citedPlainText,
  clearDraftCitations,
  discardDraftCitations,
  readDraftCitations,
  removeDraftCitation,
  replaceDraftCitations,
  serializeCitations,
  subscribeDraftCitations,
} from '@/features/sessions/citations'
import { useNewSessionDialog } from '@/features/first-hour/new-session-store'
import { governanceApi, governanceKeys } from '@/features/governance/api'
import {
  useDecision,
  useMayDecide,
} from '@/features/governance/decision-dialog'
import '@/features/sessions/i18n'
import {
  isResumableRun,
  startsAgain,
  runAwaitedApproval,
  runHasOwnPendingApproval,
  runLabel,
  wakesWithAMessage,
} from '@/features/sessions/provenance'
import { messageOutcome } from '@/features/sessions/wake'
import {
  sentPlace,
  sentTurnsPartition,
  useSentTurns,
  type SentTurn,
} from '@/features/sessions/sent-turns'
import type { WorkGroupId } from '@/features/sessions/session-groups'
import { useClientSettings } from '@/features/settings/preferences'
import { useAuth } from '@/lib/auth/context'
import { ApiError } from '@/lib/api/errors'
import { formatBytes } from '@/lib/format'
import {
  STASH_MAX_BYTES,
  readPromptHistory,
  readSessionDraft,
  rememberPrompt,
  sessionDraftKey,
  sessionDraftRefused,
  sessionDraftSnapshot,
  stashDraft,
  stashedDrafts,
  subscribeSessionDrafts,
  unstashDraft,
  writeSessionDraft,
} from '@/lib/session-drafts'
import { chordHint, resolveBinding } from '@/lib/keybindings/model'
import { useKeyName } from '@/lib/keybindings/key-names'
import { useCommandKeys } from '@/lib/keybindings/effective'
import { KEYBINDINGS } from '@/lib/keybindings/table'
import { useKeyboardRing } from '@/lib/use-keyboard-ring'
import { cn } from '@/lib/utils'
import { useIsPhone } from '@/lib/hooks/use-is-phone'
import { useFailedActionReporter } from '@/lib/hooks/use-privileged-mutation'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { useTenantLabel } from './tenant-label'
import { SlashMenu } from './slash-menu'
import { QueueKeysHint, WorkComposerQueue } from './work-composer-queue'
import {
  COMPOSER_CARD,
  CommandsButton,
  ComposerField,
  PICKER,
  PlanToggle,
  StashedLine,
} from './work-composer-controls'
import { useDraftWords, useOfWords } from './work-composer-words'
import {
  insertText,
  menuKeyOf,
  mentionEntries,
  mentionFolder,
  slashOptionId,
  type SlashMenuEmpty,
  type MenuCommand,
} from './slash-menu-model'
import {
  transcriptText,
  CONTEXT_MAX_BYTES,
} from '@/features/sessions/session-context'
import { sourceItemLabel } from '@/features/sessions/source-item'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { COMPOSER_INPUT_ID } from './work-composer-id'

const PAGE = 200

/** The microphone control of the composer is Dictation's (Engineer): its folder fills
 * this slot (features/edition-slots.ts), and a console without it draws none. */
const Dictation = EDITION_SLOTS.dictation

/** The message field and the row under it: the composer's and its resting shape's. */
const FIELD =
  'max-h-48 min-h-14 w-full resize-none bg-transparent px-4 pt-3.5 pb-1.5 text-body-l text-text outline-none placeholder:text-text-3 disabled:cursor-not-allowed'
/** With the keys under it, the field starts at one row and leaves them the height they take: the
 * composer is as tall while the tool works as before and after. A placeholder longer than that
 * row (a session's name can make it so) ends in an ellipsis, which the browser draws only when the
 * field asks for it too: wrapped, it counts in the field's height until the first key. */
const FIELD_OVER_KEYS = cn(
  FIELD,
  'min-h-11.5 text-ellipsis placeholder:truncate',
)
const BAR = 'flex min-w-0 flex-nowrap items-center gap-0.5 px-2 pt-1 pb-2'

/** A picker's chevron, which a phone and a narrow pane do without. */
const CHEVRON =
  'size-3 shrink-0 max-[760px]:hidden @max-[30rem]/composer:hidden'

function AdvancedDisclosure({
  children,
  label,
}: {
  children: ReactNode
  label: string
}) {
  const detailsRef = useRef<HTMLDetailsElement>(null)
  const summaryRef = useRef<HTMLElement>(null)

  function onKeyDown(event: KeyboardEvent<HTMLDetailsElement>) {
    if (event.key !== 'Escape') return
    // A handled Escape belongs to the child control.
    if (event.defaultPrevented) return
    const details = detailsRef.current
    if (!details?.open) return
    event.preventDefault()
    event.stopPropagation()
    details.open = false
    summaryRef.current?.focus()
  }

  return (
    <details ref={detailsRef} className="shrink-0" onKeyDown={onKeyDown}>
      <summary
        ref={summaryRef}
        data-testid="composer-advanced"
        className="cursor-pointer list-none text-caption text-muted-foreground outline-none hover:text-foreground [&::-webkit-details-marker]:hidden focus-ring"
      >
        {label}
      </summary>
      {children}
    </details>
  )
}

type ScopePart = { label: string; value: string; identifier: boolean }

type OrgLabel = ReturnType<typeof useTenantLabel>

type ScopeInput = {
  workspace: string | null
  environment: string | null

  workspaceId?: string | null

  environmentId?: string | null
}

function environmentFace(
  t: TFunction,
  profile: { local_environment: boolean; environment_ref: string } | undefined,
  fallbackRef?: string | null,
): Pick<ScopeInput, 'environment' | 'environmentId'> {
  const environmentId = profile?.environment_ref || fallbackRef || null
  if (profile?.local_environment) {
    return { environment: t('nav:scope.thisNode'), environmentId }
  }
  if (profile) {
    return {
      environment: t('agentops:profiles.environment.foreign'),
      environmentId,
    }
  }
  return { environment: fallbackRef || null, environmentId }
}

function scopeFacts(
  t: TFunction,
  org: OrgLabel,
  { workspace, environment, workspaceId, environmentId }: ScopeInput,
): { parts: ScopePart[]; title: string } {
  const parts: ScopePart[] = [
    {
      label: t('scope.tenant'),
      value: org.name || t('scope.noTenant'),
      identifier: !org.named,
    },
    ...(workspace
      ? [
          {
            label: t('scope.workspace'),
            value: workspace,
            identifier: Boolean(workspaceId && workspace === workspaceId),
          },
        ]
      : []),
    {
      label: t('scope.environment'),
      value: environment || t('scope.noEnvironment'),
      identifier: Boolean(environmentId && environment === environmentId),
    },
  ]
  // Keep full identifiers available when the visible scope is truncated.
  const ids = [org.tenant, workspaceId, environmentId]
    .filter(Boolean)
    .join(' · ')
  const stated = parts.map((p) => `${p.label}: ${p.value}`).join(' · ')
  return {
    parts,
    title: `${t('scope.hint')} ${stated}${ids ? ` · ${ids}` : ''}`,
  }
}

export function ScopeLine({
  className,
  ...input
}: ScopeInput & { className?: string }) {
  const { t } = useTranslation('nav')
  const org = useTenantLabel()
  const { parts, title } = scopeFacts(t, org, input)
  return (
    <p
      data-testid="work-scope-line"
      title={title}
      className={cn(
        'min-w-0 truncate text-caption leading-4 text-muted-foreground',
        className,
      )}
    >
      {parts.map((part, i) => (
        <span key={part.label}>
          {i > 0 ? <span aria-hidden> · </span> : null}
          {part.label}{' '}
          <span
            className={cn('text-foreground', part.identifier && 'font-mono')}
          >
            {part.value}
          </span>
        </span>
      ))}
    </p>
  )
}

/** Client-only id for optimistic sent turns so a failed send rolls back its own bubble. */
let optimisticTurnSeq = 0
function nextOptimisticTurnId(): string {
  optimisticTurnSeq += 1
  return `opt-${optimisticTurnSeq}`
}

export type ComposerFrame = 'panel' | 'docked'

export type ComposerAttached = {
  run: RunDTO
  group: WorkGroupId
  /** The session's name, which the field's placeholder addresses ("Message <title>…"). */
  title?: string
  /** The session has no turn yet: the field asks for the first message. */
  firstMessage?: boolean
}

/** THE COMPOSER'S PLACE WHILE ITS SESSION LOADS: the docked card at the height it will have,
 * an empty field and a row as tall as its controls, so the composer arrives where it stands
 * instead of appearing under a thread that already moved. Nothing in it can be used. */
export function ComposerResting() {
  return (
    <div
      aria-hidden
      data-testid="composer-resting"
      className="pointer-events-none shrink-0 px-4 pt-2 pb-4"
    >
      <div className="mx-auto w-full max-w-[780px]">
        <div className={COMPOSER_CARD}>
          <textarea
            rows={2}
            tabIndex={-1}
            disabled
            readOnly
            className={FIELD}
          />
          <div className={BAR}>
            <span className="m-1 size-[var(--density-control)] max-md:size-11" />
          </div>
        </div>
      </div>
    </div>
  )
}

export function WorkComposer({
  frame = 'panel',
  attached,
  inputId = COMPOSER_INPUT_ID,
}: {
  frame?: ComposerFrame
  attached: ComposerAttached
  inputId?: string
}) {
  const { activeTenant, principal } = useAuth()
  const draftKey = sessionDraftKey(
    activeTenant,
    principal,
    attached.run.run_ref,
  )
  useEffect(() => {
    if (inputId === COMPOSER_INPUT_ID) document.getElementById(inputId)?.focus()
  }, [inputId])
  // The field of a composer that is replaced (below) leaves with its focus; the next
  // one takes it only if the person was in the field, never from another control.
  const fieldHadFocus = useRef(false)
  // Scope all local composer state at once, including an in-flight send's callbacks. A request
  // that comes or is answered while a person writes is not another composer: the files they
  // attached, the access they chose and an open dialog stay.
  return (
    <SessionComposer
      key={JSON.stringify([draftKey, activeTenant, attached.run.run_ref])}
      frame={frame}
      attached={attached}
      draftKey={draftKey}
      inputId={inputId}
      fieldHadFocus={fieldHadFocus}
    />
  )
}

/** A control's title with the keys that do the same, as the person has them. */
function withKeys(title: string, ...keys: string[]): string {
  const chords = keys.map((k) => chordHint(k)).filter(Boolean)
  return chords.length > 0 ? `${title} (${chords.join(' · ')})` : title
}

function SessionComposer({
  frame,
  attached,
  draftKey,
  inputId,
  fieldHadFocus,
}: {
  frame: ComposerFrame
  attached: ComposerAttached
  draftKey: string | null
  inputId: string
  fieldHadFocus: MutableRefObject<boolean>
}) {
  const { t } = useTranslation('nav')
  const opensAtEdition = useOpensAtEdition()
  const dictationMinEdition = Dictation?.minEdition ?? 'community'
  const canDictate =
    dictationMinEdition === 'community' ||
    opensAtEdition({ minEdition: dictationMinEdition })
  // The keys of the actions the composer's controls do, as the person has them.
  const stashKeys = useCommandKeys('launcher.stash')
  const modelKeys = useCommandKeys('surface.model')
  const effortKeys = useCommandKeys('surface.effort')
  const accessKeys = useCommandKeys('surface.access')
  const sessionLaunch = {
    workspaceRef: attached.run.workspace_ref || undefined,
    profileRef: attached.run.provider_profile_ref,
  }
  const { activeTenant, can, principal } = useAuth()
  // The keyboard sends too: a refused send says why while the engine cannot be reached.
  const offlineGuard = useOfflineGuard()
  const keyboardRing = useKeyboardRing()
  const boundary = useAuthBoundary()
  const org = useTenantLabel()

  const approvalId = runAwaitedApproval(attached.run)
  const canReadApproval =
    can('governance:approval:read') ||
    (can('sessions:run:read') &&
      runHasOwnPendingApproval(attached.run, principal))
  const approvalQuery = useQuery({
    queryKey: governanceKeys.approval(activeTenant, approvalId ?? ''),
    queryFn: () => governanceApi.getApproval(approvalId!),
    enabled: !!approvalId && canReadApproval,
    refetchInterval: (q) =>
      q.state.error instanceof ApiError &&
      (q.state.error.isForbiddenOrEdition || q.state.error.status === 404)
        ? false
        : 12_000,
  })
  const { mayDecide } = useMayDecide(approvalQuery.data)
  const decline = useDecision(approvalId ?? '', 'reject')
  const canDecline = !!approvalId && canReadApproval && mayDecide
  const canWrite = can('sessions:run:write')
  const canReadProfiles = can('sessions:profile:read')
  const canReadWorkspaces = can('sessions:workspace:read')

  const profilesQuery = useQuery({
    queryKey: agentOpsKeys.profiles(activeTenant, boundary.epoch, {
      state: 'active',
    }),
    queryFn: ({ signal }) =>
      agentOpsApi.listProfiles({ state: 'active', limit: PAGE }, { signal }),
    enabled: canWrite && canReadProfiles && !!activeTenant,
  })
  const profiles = profilesQuery.data?.items ?? []

  const workspacesQuery = useQuery({
    queryKey: agentOpsKeys.workspaces(activeTenant),
    queryFn: () => agentOpsApi.listWorkspaces({ limit: PAGE }),
    enabled: canWrite && canReadWorkspaces && !!activeTenant,
  })
  const workspaces = (workspacesQuery.data?.items ?? []).filter(
    (w) => w.state === 'active',
  )

  // THE WORDS LIVE IN THE FIELD (ComposerField), which alone is drawn again with every key.
  // This component, with its pickers and buttons, hears only what they need of the words:
  // whether there are any, and the "/" or "@" being typed.
  const words = useDraftWords(draftKey)
  const hasWords = useOfWords(words, (text) => text.trim() !== '')
  const draftCitations = useSyncExternalStore(subscribeDraftCitations, () =>
    readDraftCitations(draftKey),
  )
  // The draft store keeps refused writes for this tab; the notice follows its verdict.
  const draftSaveFailed = useSyncExternalStore(subscribeSessionDrafts, () =>
    sessionDraftRefused(draftKey),
  )
  const fieldRef = useRef<HTMLTextAreaElement>(null)
  useLayoutEffect(() => {
    const field = fieldRef.current
    if (fieldHadFocus.current && field) {
      field.focus()
      // The new field starts with its caret at the front; the person was at the end.
      field.setSelectionRange(field.value.length, field.value.length)
    }
    fieldHadFocus.current = false
    // React runs this before it removes the old field, so the focus is still readable.
    return () => {
      fieldHadFocus.current = document.activeElement === field
    }
  }, [fieldHadFocus])
  const [accessChoice, setAccessChoice] = useState<string | null>(null)
  const accessRestriction = usePermissionRestriction()
  const [wire, setWire] = useState('')
  const serverInfo = useServerInfo().data
  const documentConversionUnavailable =
    serverInfo?.document_conversion_unavailable === true
  const documentUnavailableReason = documentConversionUnavailable
    ? serverInfo?.document_conversion_unavailable_code ===
      'confinement_unavailable'
      ? t('agentops:attach.documentsUnavailableConfinement')
      : t('agentops:attach.documentsUnavailable')
    : undefined
  // The images of the message being written; they are stored with the session as they
  // are attached and go with the message by id.
  const images = useImageDraft(attached.run.run_ref, documentUnavailableReason)
  const sendReasonId = useId()
  const slashListId = useId()
  const wireReasonId = useId()
  const keysHintId = useId()
  // A session's sends are one queue: a send that outlives its composer instance
  // (a round trip through another session) still blocks the field it came from.
  const queryClient = useQueryClient()
  const [compactBeforeSend, setCompactBeforeSend] = useState(false)
  const compactionAbort = useRef(new AbortController())
  useEffect(() => {
    compactionAbort.current = new AbortController()
    return () => compactionAbort.current.abort()
  }, [])
  const turnQueue = ['session-turn', activeTenant, attached.run.run_ref]
  const report = useFailedActionReporter('sessions')
  const refreshSession = () => {
    void queryClient.invalidateQueries({
      queryKey: agentOpsKeys.all(activeTenant),
    })
    void queryClient.invalidateQueries({
      queryKey: sessionsKeys.all(activeTenant),
    })
  }
  const sendMutation = useMutation({
    mutationKey: turnQueue,
    mutationFn: async (payload: {
      run: string
      value: string
      asWire: boolean
      compactOnly?: boolean
      compactFirst?: boolean
      draftKey?: string | null
      draftSnapshot?: string | null
      draftText?: string
      attachments?: string[]
      citationIds?: string[]
      promptText?: string
      /** The sign-in and organization the message was sent under. */
      partition?: string
      /** Where the session's conversation stood when it was sent. */
      place?: Pick<SentTurn, 'after' | 'shown'>
      /** The tenant it was sent from: a send paused offline and resumed after a
       * tenant switch still goes there. */
      tenant: string | null
    }) => {
      const request = { tenant: payload.tenant }
      let run = attached.run
      if (accessChoice) {
        run = await agentOpsApi.resume(run.run_ref, accessChoice, request)
        setAccessChoice(null)
        refreshSession()
      }
      const signal = compactionAbort.current.signal
      if (payload.compactOnly || payload.compactFirst) {
        await compactSession(
          run,
          { signal, tenant: payload.tenant },
          t('sessions:compact.failed'),
        )
        signal.throwIfAborted()
        void queryClient.invalidateQueries({
          queryKey: agentOpsKeys.runActivity(activeTenant, run.run_ref),
        })
        if (payload.compactOnly) return { accepted: true }
      }
      // A message with images is one body for every tool: the engine encodes it.
      const answer = payload.attachments?.length
        ? await agentOpsApi.inputWithAttachments(
            run.run_ref,
            payload.value,
            payload.attachments,
            request,
          )
        : await sendTurn(
            run,
            payload.value,
            {
              tenant: payload.tenant,
              signal: payload.compactFirst ? signal : undefined,
            },
            payload.asWire,
          )
      // Neither taken nor kept: the words go back to the field, as after a refusal.
      if (messageOutcome(answer) === 'lost')
        throw new Error(t('nav:launcher.turnFailed'))
      return answer
    },
    retry: false,
    onMutate: (payload) => {
      if (payload.compactOnly || payload.asWire) return {}
      const optimisticId = nextOptimisticTurnId()
      const previousTurn = payload.draftText ?? words.read()
      // Show the user's bubble and clear the composer synchronously on Enter so fast
      // turns feel instant and the user can immediately compose a follow-up.
      // A slash command is answered by the tool, not shown as a message.
      let noted = false
      if (
        payload.partition &&
        payload.value.trim() &&
        !payload.value.trimStart().startsWith('/')
      ) {
        useSentTurns.getState().note(
          payload.partition,
          payload.run,
          {
            text: payload.value,
            ...payload.place,
          },
          { id: optimisticId, sentAt: Date.now() },
        )
        noted = true
      }
      const clearedDraft =
        payload.draftKey === null ||
        sessionDraftSnapshot(payload.draftKey ?? null) === payload.draftSnapshot
      if (clearedDraft) changeTurn('')
      return {
        optimisticId: noted ? optimisticId : undefined,
        previousTurn,
        clearedDraft,
      }
    },
    onSuccess: (answer, payload, context) => {
      if (payload.compactOnly) return
      const outcome = messageOutcome(answer)
      // The message waits in the session's queue for the approval that wakes it: it is shown
      // there, so the bubble that said it was sent goes.
      if (outcome === 'waits' && context?.optimisticId)
        useSentTurns.getState().remove(payload.run, context.optimisticId)
      // A session that slept is awake, or waits for a person: every place that says its state
      // reads it again.
      if (outcome === 'woke' || outcome === 'waits') refreshSession()
      // A message that reached the tool starts its turn: the queue's hold is now "turn".
      void queryClient.invalidateQueries({
        queryKey: agentOpsKeys.runQueue(activeTenant, payload.run),
      })
      if (payload.asWire) setWire('')
      else {
        rememberPrompt(draftKey, payload.promptText ?? payload.value)
        // Only if the person is still in the session it went to; its images and citations
        // leave the draft, and anything attached while the message was going stays.
        if (payload.run === attached.run.run_ref) {
          images.discard(payload.attachments ?? [])
          if (payload.citationIds?.length)
            discardDraftCitations(draftKey, payload.citationIds)
        }
      }
    },
    onError: (error: unknown, payload, context) => {
      if (context?.optimisticId)
        useSentTurns.getState().remove(payload.run, context.optimisticId)
      if (context?.clearedDraft && context.previousTurn) {
        const key = payload.draftKey ?? null
        if (key !== null) {
          if (readSessionDraft(key) === '')
            writeSessionDraft(key, context.previousTurn)
        } else if (words.read() === '') {
          changeTurn(context.previousTurn)
        }
      }
      // A session that holds secrets can ask the person for the administrative step-up
      // before it goes on under another access: offer the ceremony, and send the same
      // message after it, from the draft the lines above gave back.
      if (error instanceof ApiError && error.isStepUpRequired)
        report(error, () =>
          sendMutation.mutate({
            ...payload,
            draftSnapshot: sessionDraftSnapshot(payload.draftKey ?? null),
          }),
        )
      else
        toast.error(launchFailureMessage(error, t('nav:launcher.turnFailed')))
    },
  })

  const runLive =
    attached.run.state === 'running' || attached.run.state === 'idle'
  // A SESSION THAT SLEEPS KEEPS ITS MESSAGE BOX: the engine starts it again on the same
  // conversation with the message it is sent, so there is nothing to press first.
  const wakes = wakesWithAMessage(attached.run) && !isWorkBound(attached.run)
  const takesTurn = runLive || wakes
  const waitingApproval = attached.run.state === 'waiting_approval'
  // An in-flight send counts even when this instance did not start it.
  const sendsInQueue = useIsMutating({ mutationKey: turnQueue })
  const sending =
    sendMutation.isPending || sendsInQueue > 0 || decline.isPending
  // THE QUEUE: while the tool works, Enter lines the message up on the server
  // and Ctrl+Enter steers it into the turn. A session started by a work item takes
  // input through its lease, so it has no queue here. The queue of a session another
  // person launched is theirs (the engine answers 404): a message to it is sent directly.
  const queueBound =
    canWrite &&
    runLive &&
    !isWorkBound(attached.run) &&
    !launchedByAnother(attached.run, principal?.user_id)
  // The queue is read in every state but released: a first message a launch waited with
  // is there while the launch waits for its approval or starts, and after one that never ran.
  const queueRead = useRunQueue(
    attached.run,
    canWrite && attached.run.state !== 'cleaned' && !isWorkBound(attached.run),
  )
  const queue = queueRead.data
  const queueTurn = useQueueTurn(attached.run, (text, attachments) => {
    rememberPrompt(draftKey, citedPlainText(text))
    if (words.read().trim() === text) changeTurn('')
    if (attachments?.length) images.discard(attachments)
  })

  // THE "/" MENU: while the first word of the message is a slash command being typed,
  // the session's own tool says what it offers (commands, skills, agents), asked again
  // each time the menu opens so a skill added meanwhile is there. Escape closes it for
  // the word typed so far; the next character brings it back. The same menu lists, after
  // an "@" at the end of the draft, the files and folders of the session's folder.
  // Commands and skills (the row's "/") opens it over words already typed: the command
  // picked goes first, and the words follow it as what the command is given.
  const [slashOver, setSlashOver] = useState(false)
  /** The dialog of the saved prompts: on the words to save, or on the list. */
  const [saving, setSaving] = useState<{ words?: string }>()
  const menuKey = useOfWords(words, menuKeyOf)
  const slash = menuKey?.startsWith('/') ? menuKey.slice(1) : null
  const mention =
    menuKey?.startsWith('@') && !slashOver ? menuKey.slice(1) : null
  const [slashDismissed, setSlashDismissed] = useState<string | null>(null)
  const [slashActive, setSlashActive] = useState(0)
  /** Every change of the draft: the choice goes back to the first entry, and an Escape lasts only while the word is the same. */
  function changeTurn(next: string) {
    words.write(next)
    setSlashActive(0)
    setSlashOver(false)
    if (menuKeyOf(next) !== slashDismissed) setSlashDismissed(null)
  }
  // While a send is pending the field is locked and the list would only be a target
  // for a click that rewrites the draft under it.
  const menuOpen =
    canWrite &&
    !approvalId &&
    takesTurn &&
    !sending &&
    !!activeTenant &&
    (slashOver || (menuKey !== null && slashDismissed !== menuKey))
  const commandsQuery = useQuery({
    queryKey: agentOpsKeys.runCommands(activeTenant, attached.run.run_ref),
    queryFn: ({ signal }) =>
      agentOpsApi.commands(attached.run.run_ref, { signal }),
    enabled: menuOpen && mention === null,
    // Every opening asks again (the engine caches for a few seconds); the last answer
    // shows meanwhile.
    staleTime: 0,
    // A refocused window does not re-ask while the menu is open: that would flicker the
    // one-line state and re-announce it.
    refetchOnWindowFocus: false,
    retry: false,
  })
  const catalog = commandsQuery.data
  // "@": one folder of the session's workspace at a time, read through the jailed files API.
  const workspaceRef = attached.run.workspace_ref ?? ''
  const folder = mention === null ? '' : mentionFolder(mention).folder
  const filesQuery = useQuery({
    // Its own key under the folder's: the Files browser pages the same folder with an
    // infinite query, whose cached data has another shape.
    queryKey: [
      ...agentOpsKeys.files(activeTenant, workspaceRef, folder),
      'mention',
    ],
    queryFn: ({ signal }) =>
      agentOpsApi.listFiles(
        workspaceRef,
        { path: folder || undefined, limit: PAGE },
        { tenant: activeTenant, signal },
      ),
    enabled: menuOpen && mention !== null && workspaceRef !== '',
    refetchOnWindowFocus: false,
    retry: false,
  })
  const contextRuns = useInfiniteQuery({
    queryKey: [
      ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
      'context-runs',
    ],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ signal, pageParam }) =>
      agentOpsApi.listRuns(
        { limit: PAGE, pagination: 'cursor', cursor: pageParam },
        { tenant: activeTenant, signal },
      ),
    getNextPageParam: (page) => (page.has_more ? page.cursor : undefined),
    enabled:
      menuOpen &&
      mention !== null &&
      can('sessions:run:read') &&
      can('sessions:output:read'),
    retry: false,
  })
  const contextEntries = (
    contextRuns.data?.pages.flatMap((page) => page.items) ?? []
  )
    .filter((r) => r.run_ref !== attached.run.run_ref)
    .flatMap((r) => {
      const name = runLabel(r)
      const entries: MenuCommand[] = [
        {
          name,
          description: r.run_ref,
          source: '',
          context: 'session',
          kind: 'command' as const,
          insert_text: r.run_ref,
        },
      ]
      if (r.source_url?.includes('/pull/') && sourceItemLabel(r.source_url))
        entries.push({
          name: sourceItemLabel(r.source_url)!,
          description: r.source_url,
          source: '',
          context: 'pull_request',
          kind: 'command',
          insert_text: r.run_ref,
        })
      return entries
    })
    .filter((e) => e.name.toLowerCase().includes((mention ?? '').toLowerCase()))
  // The prompts the person saved, and their folder's, are listed with the tool's commands.
  const quick = useQuickCommands(
    workspaceRef || undefined,
    menuOpen && mention === null,
  )
  const folderName =
    workspaces.find((w) => w.workspace_ref === workspaceRef)?.name ||
    workspaceRef
  const slashList = useMemo(() => {
    if (!menuOpen) return []
    if (mention !== null)
      return mentionGroups([
        ...contextEntries,
        ...(contextRuns.hasNextPage
          ? [
              {
                name: t('common:table.loadMore'),
                description: '',
                source: '' as const,
                context: 'more' as const,
                kind: 'command' as const,
                insert_text: t('common:table.loadMore'),
              },
            ]
          : []),
        ...(filesQuery.data
          ? mentionEntries(filesQuery.data.entries, mention)
          : []),
      ])
    return slashGroups(t, {
      commands: catalog?.reported ? catalog.commands : [],
      own: quick.own.data?.items ?? [],
      shared: quick.shared.data?.items ?? [],
      folder: folderName,
      tool: attached.run.provider_driver ?? '',
      query: slash ?? '',
      canSave: quick.own.data !== undefined && quick.canSaveOwn,
    })
  }, [
    menuOpen,
    mention,
    filesQuery.data,
    contextEntries,
    contextRuns.hasNextPage,
    t,
    catalog,
    slash,
    quick.own.data,
    quick.shared.data,
    quick.canSaveOwn,
    folderName,
    attached.run.provider_driver,
  ])
  const slashMatches = useMemo(
    () => slashList.flatMap((group) => group.items),
    [slashList],
  )
  const slashIndex = Math.min(slashActive, Math.max(slashMatches.length - 1, 0))
  // Why there is nothing to choose: still reading (also while an old "nothing reported"
  // is being asked again), not readable, nothing reported, or nothing matches.
  const readFailed = commandsQuery.isError && !commandsQuery.isFetching
  const contextReadError =
    mention !== null && contextRuns.isError
      ? contextRuns.error instanceof ApiError
        ? contextRuns.error.message
        : t('sessions:context.readFailed')
      : ''
  const contextLoading =
    mention !== null && contextRuns.isFetching && slashMatches.length === 0
  let slashEmpty: SlashMenuEmpty = 'nomatch'
  if (mention !== null) {
    if (!filesQuery.data)
      slashEmpty =
        filesQuery.isError || workspaceRef === '' ? 'failed' : 'loading'
  } else if (!catalog) slashEmpty = readFailed ? 'failed' : 'loading'
  else if (!catalog.reported || catalog.commands.length === 0)
    slashEmpty = readFailed
      ? 'failed'
      : commandsQuery.isFetching
        ? 'loading'
        : 'unreported'
  const slashEmptyText =
    contextReadError ||
    (contextLoading
      ? t('common:states.loading')
      : mention !== null
        ? t(`nav:launcher.mention.${slashEmpty}`, { query: mention })
        : slashEmpty === 'nomatch'
          ? t('nav:launcher.slashNoMatch', { query: slash ?? '' })
          : t(`nav:launcher.slash.${slashEmpty}`))
  // What is listed may be older than the tool: the engine served what the tool reported
  // before (stale), or this console's own refresh failed and the previous list stays.
  // The one line already says the read failed when there is nothing else to show.
  const slashStale =
    menuOpen &&
    mention === null &&
    !!catalog?.reported &&
    slashEmpty !== 'failed' &&
    (catalog.stale === true || readFailed)
  const slashNotice =
    contextReadError && slashMatches.length > 0
      ? contextReadError
      : slashStale
        ? t('nav:launcher.slash.stale')
        : // Saved prompts are listed whatever the tool answers; why its own are not is said.
          menuOpen &&
            mention === null &&
            slashMatches.length > 0 &&
            slashEmpty !== 'nomatch'
          ? slashEmptyText
          : ''
  // The one live region of the menu: it exists before the menu opens and only its text
  // changes, which is what a screen reader announces. The active option is said here too,
  // because not every reader follows aria-activedescendant on a text field.
  const slashSaid = !menuOpen
    ? ''
    : slashMatches.length > 0
      ? t('nav:launcher.slashOption', {
          name: slashMatches[slashIndex].title,
          i: slashIndex + 1,
          n: slashMatches.length,
        })
      : slashEmptyText
  const pickCommand = async ({
    command,
    act,
  }: (typeof slashMatches)[number]) => {
    if (act) {
      // The "/word" typed to find it goes; words the menu was opened over stay.
      const rest = slash === null ? words.read().trimStart() : ''
      if (act === 'saved') {
        const next = [command.insert_text, rest].filter(Boolean).join('\n\n')
        changeTurn(next)
        // A saved prompt is a message, whatever it starts or ends with: no menu opens on it.
        setSlashDismissed(menuKeyOf(next))
        fieldRef.current?.focus()
        return
      }
      changeTurn(rest)
      setSaving({ words: act === 'save' ? rest : undefined })
      return
    }
    if (command.context === 'more') {
      if (!contextRuns.isFetchingNextPage) await contextRuns.fetchNextPage()
      return
    }
    if (
      mention !== null &&
      (command.context === 'session' || command.context === 'pull_request')
    ) {
      const original = words.read()
      const generation = boundary.credentialGeneration
      const guard = () => {
        if (
          useSessionStore.getState().credentialGeneration !== generation ||
          useTenantStore.getState().activeTenant !== activeTenant
        )
          throw new Error('authority changed')
      }
      setSlashDismissed(menuKey)
      try {
        guard()
        const source = contextRuns.data?.pages
          .flatMap((page) => page.items)
          .find((r) => r.run_ref === command.insert_text)
        if (!source) throw new Error('session no longer listed')
        let text: string
        if (command.context === 'pull_request') {
          if (!workspaceRef || !source.source_url)
            throw new Error('workspace required')
          const item = await agentOpsApi.sourceItem(
            workspaceRef,
            source.source_url,
            { tenant: activeTenant, dispatchGuard: guard },
          )
          text = `${item.url}\n${item.title}\n\n${item.body}`
        } else {
          const transcript = await transcriptText(source, 'User', 'Assistant', {
            tenant: activeTenant,
            dispatchGuard: guard,
          })
          if (transcript.clipped || transcript.unreadable)
            throw new Error('incomplete context')
          text = `Context from session ${source.run_ref}:\n\n${transcript.text}`
        }
        guard()
        if (new TextEncoder().encode(text).length > CONTEXT_MAX_BYTES)
          throw new Error('context too large')
        if (words.read() !== original) return
        changeTurn(
          original.slice(0, original.length - (mention?.length ?? 0) - 1) +
            text +
            '\n\n',
        )
        fieldRef.current?.focus()
      } catch (error) {
        if (
          useSessionStore.getState().credentialGeneration === generation &&
          useTenantStore.getState().activeTenant === activeTenant
        )
          toast.error(
            error instanceof ApiError
              ? error.message
              : t('sessions:context.readFailed'),
          )
      }
      return
    }
    if (mention === null)
      changeTurn(
        insertText(command) +
          (slashOver && slash === null ? words.read().trimStart() : ''),
      )
    else {
      // The mention replaces the "@path" typed at the end; a folder stays open for its own.
      const text = command.name.endsWith('/')
        ? (command.insert_text ?? '')
        : insertText(command)
      const turn = words.read()
      changeTurn(turn.slice(0, turn.length - mention.length - 1) + text)
    }
    fieldRef.current?.focus()
  }
  // A disabled Send says why, from the state that disables it.
  const sendReason = sendBlockedReason({
    live: approvalId ? canDecline : takesTurn,
    // Only whether there is something to send matters here, not what it says.
    draft: hasWords
      ? '[words]'
      : !approvalId && draftCitations.length > 0
        ? '[citation]'
        : '',
    sending,
    uploading: images.uploading,
    waitingApproval: !!approvalId || waitingApproval,
  })
  const wireReason = sendBlockedReason({
    live: runLive && !approvalId,
    draft: wire,
    sending,
    waitingApproval: !!approvalId || waitingApproval,
  })
  // `steer` is the person's other choice while the tool works (Ctrl+Enter): into the
  // running turn now, where the plain Enter lines the message up behind it.
  const sendSentence = (steer = false) => {
    const turn = words.read()
    const value = turn.trim()
    const citations = approvalId ? [] : draftCitations
    const wireText =
      citations.length > 0 ? serializeCitations(value, citations) : value
    if (!wireText || sendReason !== null) return
    if (offlineGuard) return offlineGuard.refuse()
    if (approvalId) {
      const snapshot = sessionDraftSnapshot(draftKey)
      decline.mutate(
        { decision: 'reject', note: value },
        {
          onSuccess: () => {
            if (sessionDraftSnapshot(draftKey) === snapshot) changeTurn('')
          },
        },
      )
      return
    }
    if (queueTurn.isPending) return
    const citationIds = citations.map((c) => c.id)
    const sendNow = () =>
      sendMutation.mutate({
        run: attached.run.run_ref,
        value: wireText,
        promptText: value || undefined,
        compactFirst: compactBeforeSend,
        asWire: false,
        draftKey,
        draftSnapshot: sessionDraftSnapshot(draftKey),
        draftText: turn,
        attachments: images.ids,
        citationIds,
        partition: sentTurnsPartition(),
        place: sentPlace(attached.run.run_ref, wireText),
        tenant: activeTenant,
      })
    // A session with an active access change or no queue sends directly.
    if (accessChoice || !queueBound) return sendNow()
    // Read the cached queue state synchronously instead of blocking Enter on a
    // staleTime: 0 HTTP pre-flight; useRunQueue keeps the cache fresh while active.
    const cachedQueue =
      queryClient.getQueryData<RunQueueDTO>(
        agentOpsKeys.runQueue(activeTenant, attached.run.run_ref),
      ) ?? queue
    if (sendMode(cachedQueue, steer) === 'queue') {
      queueTurn.mutate(
        {
          text: wireText,
          ...(images.ids.length ? { attachments: images.ids } : {}),
          tenant: activeTenant,
        },
        {
          onSuccess: () => {
            if (citationIds.length) discardDraftCitations(draftKey, citationIds)
            if (words.read().trim() === value) changeTurn('')
          },
        },
      )
    } else {
      sendNow()
    }
  }
  const sendWire = () => {
    const value = wire.trim()
    if (!value || sending || !runLive || approvalId) return
    sendMutation.mutate({
      run: attached.run.run_ref,
      value,
      asWire: true,
      tenant: activeTenant,
    })
  }

  const sendKey = useClientSettings((s) => s.sendKey)
  const sendWhileRunning = useClientSettings((s) => s.sendWhileRunning)
  const keyName = useKeyName()
  const turnInterrupt = useTurnInterrupt(attached.run)
  const stashed = useSyncExternalStore(subscribeSessionDrafts, () =>
    stashedDrafts(draftKey),
  )
  // ON A PHONE, ONE ROW IN EVERY STATE: Context and setting a draft aside share
  // one menu. Its Context opens the panel, which then takes focus from the menu.
  const phone = useIsPhone()
  const contextChosen = useRef(false)
  const commandsChosen = useRef(false)
  const moreRef = useRef<HTMLButtonElement>(null)

  // ARROW UP in an empty field brings back the last prompt sent, again the one before;
  // ARROW DOWN walks back toward empty. A recalled prompt of several lines keeps both
  // keys for its caret, and an edited one is the person's own text again.
  const recalled = useRef<number | null>(null)
  function recall(key: 'ArrowUp' | 'ArrowDown'): boolean {
    const turn = words.read()
    const history = readPromptHistory(draftKey)
    const at = recalled.current
    const showing = at !== null && history[at] === turn
    if (key === 'ArrowUp') {
      if (turn !== '' && (!showing || turn.includes('\n'))) return false
      const next = showing ? at + 1 : 0
      if (next >= history.length) return showing
      recalled.current = next
      changeTurn(history[next]!)
      return true
    }
    if (!showing || turn.includes('\n')) return false
    recalled.current = at === 0 ? null : at - 1
    changeTurn(at === 0 ? '' : history[at - 1]!)
    return true
  }

  // CTRL+S sets the draft aside, words and attachments together; in an empty field it
  // brings the last one back. The files stay stored with the session: the draft keeps
  // their ids, and a file the engine has let go since is named beside the words. What
  // became of it is one sentence, said while the field holds what it held then.
  const [stashNote, setStashNote] = useState<{
    said: string
    turn: string
    alert?: boolean
  } | null>(null)
  const stashHolds = useOfWords(
    words,
    (text) => stashNote !== null && stashNote.turn === text,
  )
  const stashShown = stashHolds ? stashNote : null
  function stashOrRestore() {
    if (draftKey === null || sending) return
    setStashNote(null)
    const turn = words.read()
    if (turn.trim() || images.images.length > 0 || draftCitations.length > 0) {
      if (images.uploading) return
      const attachments = images.images.flatMap((i) =>
        i.id ? [{ id: i.id, name: i.name }] : [],
      )
      const citations = draftCitations.map((c) => c.citation)
      const kept = stashDraft(draftKey, {
        text: turn,
        attachments,
        ...(citations.length ? { citations } : {}),
      })
      // Not kept: the draft stays in the field, and the person is told why.
      if (!kept.ok) {
        const said = {
          'too-large': t('nav:launcher.stashTooLarge', {
            limit: formatBytes(STASH_MAX_BYTES),
          }),
          'no-storage': t('nav:launcher.stashNotKept'),
          full: t('nav:launcher.stashNoRoom'),
        }[kept.why]
        setStashNote({ said, turn, alert: true })
        return
      }
      changeTurn('')
      images.discard(images.ids)
      clearDraftCitations(draftKey)
      if (kept.dropped.length > 0)
        setStashNote({
          said: t('nav:launcher.stashDropped', {
            words: kept.dropped.join(' · '),
          }),
          turn: '',
        })
      return
    }
    const back = unstashDraft(draftKey)
    if (!back) {
      // Said only where a draft was offered: another tab took it back, or it
      // aged out, since this one counted it.
      if (stashed > 0)
        setStashNote({ said: t('nav:launcher.stashTaken'), turn })
      return
    }
    changeTurn(back.text)
    if (back.citations?.length) replaceDraftCitations(draftKey, back.citations)
    void images.restore(back.attachments).then((names) => {
      // Said once the files are read, whatever was typed meanwhile.
      if (names.length > 0)
        setStashNote({
          said: t('nav:launcher.stashGone', { names: names.join(', ') }),
          turn: words.read(),
        })
    })
  }

  // PLAN FIRST is the session's plan permission mode, applied with the next message as
  // the access picker applies any mode. Pressed again, it returns to the mode it left.
  const buildBeforePlan = useRef<string | null>(null)
  const effectiveMode = accessChoice ?? attached.run.permission_mode
  const planning = effectiveMode === PLAN_MODE
  function togglePlan() {
    const left = planning ? (buildBeforePlan.current ?? BUILD_MODE) : PLAN_MODE
    if (!planning) buildBeforePlan.current = effectiveMode || BUILD_MODE
    setAccessChoice(left === attached.run.permission_mode ? null : left)
  }

  /** Commands and skills, from the row: an empty message starts with "/", a command being
   * typed gets its list back, and words already typed get the list over them. */
  const openCommands = () => {
    if (words.read().trim() === '') changeTurn('/')
    else if (slash !== null) setSlashDismissed(null)
    else setSlashOver(true)
    fieldRef.current?.focus()
  }

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    // Enter sends and Shift+Enter breaks a line (the binding table matches Enter alone);
    // a key that is choosing a character of an IME composition is not a send.
    if (e.nativeEvent.isComposing) return
    if (menuOpen && e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      setSlashDismissed(menuKey)
      setSlashOver(false)
      return
    }
    const plain = !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey
    if (menuOpen && slashMatches.length > 0 && plain) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault()
        const step = e.key === 'ArrowDown' ? 1 : -1
        setSlashActive(
          (slashIndex + step + slashMatches.length) % slashMatches.length,
        )
        return
      }
      const active = slashMatches[slashIndex]
      // A name typed in full is a command already: Enter sends it (the menu ranks it
      // first), Tab still completes. Any other Enter chooses the active entry.
      const typedInFull =
        !active.act && !active.command.context && active.title === words.read()
      if (e.key === 'Tab' || (e.key === 'Enter' && !typedInFull)) {
        e.preventDefault()
        pickCommand(active)
        return
      }
    }
    if (
      plain &&
      (e.key === 'ArrowUp' || e.key === 'ArrowDown') &&
      recall(e.key)
    ) {
      e.preventDefault()
      return
    }
    const command = resolveBinding(KEYBINDINGS, e, { launcherFocused: true })
    if (command === 'launcher.stash') {
      e.preventDefault()
      stashOrRestore()
      return
    }
    if (command !== 'launcher.start' && command !== 'launcher.startBackground')
      return
    // The person's choice (Settings › General): which key sends, and what it does while
    // the tool works. With Ctrl+Enter chosen, a plain Enter breaks the line.
    const withMod = command === 'launcher.startBackground'
    if (sendKey === 'modEnter' && !withMod) return
    e.preventDefault()
    const primarySteers = sendWhileRunning === 'steer'
    void sendSentence(
      sendKey === 'modEnter' ? primarySteers : withMod !== primarySteers,
    )
  }

  const attachedWorkspace = workspaces.find(
    (w) => w.workspace_ref === attached.run.workspace_ref,
  )
  const attachedProfile = profiles.find(
    (p) => p.profile_ref === attached.run.provider_profile_ref,
  )
  const attachedScope = {
    workspace: attachedWorkspace?.name || attached.run.workspace_ref || null,
    workspaceId: attached.run.workspace_ref || null,
    ...environmentFace(
      t,
      attachedProfile,
      attached.run.provider_environment_ref || null,
    ),
  }
  // THE SESSION'S MODEL, EFFORT AND ACCOUNT. A different choice is made in this session, and
  // the panel says before the click how the engine will do it (LiveSwitch). What it cannot be
  // asked for (a speed, a default no list names) starts a new session from here, preset.
  const sessionModel =
    attached.run.model_ref || attached.run.usage_model_ref || ''
  const sessionEffort = attached.run.effort ?? ''
  // THE PILL NAMES THE MODEL IN USE: a session started on its tool's default reads the
  // model and effort its own record reports (the Context panel's), and "<Tool> default"
  // only while it reports none.
  const reported = useRunActivity(attached.run).data
  const shownModel = sessionModel || reported?.model || ''
  const shownEffort = sessionEffort || reported?.effort || ''
  const [modelOpen, setModelOpen] = useState(false)
  const [draft, setDraft] = useState<{
    /** Another account to go on with; the session's own when absent. */
    profile?: string
    model: string
    effort: string
  } | null>(null)
  // A change that needs a new session: its summary is read in a dialog of its own, which
  // outlives the panel.
  const [handingOff, setHandingOff] =
    useState<ComponentProps<typeof MoveSessionDialog>['to']>()
  // Only who launched it changes a session (the engine answers anyone else 404).
  const launcher = !launchedByAnother(attached.run, principal?.user_id)
  const otherAccount =
    draft?.profile === undefined
      ? undefined
      : profiles.find((p) => p.profile_ref === draft.profile)
  const chosenDriver =
    otherAccount?.driver ?? attached.run.provider_driver ?? ''
  const speedScope = JSON.stringify([
    boundary.key,
    attached.run.run_ref,
    attached.run.provider_profile_ref,
    draft?.model ?? sessionModel,
    attachedProfile?.updated_at,
    attachedProfile?.auth_source,
    attachedProfile?.provider_record_ref,
  ])
  const [speedChoice, setSpeedChoice] = useState<{
    scope: string
    fastMode?: boolean
    serviceTier?: string
  }>()
  const speed = speedChoice?.scope === speedScope ? speedChoice : undefined
  const chosen = draft ?? { model: sessionModel, effort: sessionEffort }
  const modelChoices = useModelChoices({
    profileRef:
      otherAccount?.profile_ref ?? attached.run.provider_profile_ref ?? '',
    driver: chosenDriver,
    model: chosen.model,
    // Another person's session runs on their own login, whose catalog is theirs (the
    // engine answers 404): nothing is asked.
    enabled: canWrite && launcher,
    // A running session keeps what it started on, whatever the profile says now; on another
    // account it starts from that account's own defaults.
    profileDefaults: otherAccount !== undefined,
  })
  const chosenSpeed =
    speed ??
    (chosen.model === sessionModel && !otherAccount
      ? {
          fastMode: attached.run.fast_mode,
          serviceTier: attached.run.service_tier,
        }
      : {})
  const speedModel = attachedProfile?.provider_record_ref
    ? undefined
    : modelChoices.start
  const speedChanged =
    !otherAccount &&
    (chosenSpeed.fastMode !== attached.run.fast_mode ||
      (chosenSpeed.serviceTier ?? '') !== (attached.run.service_tier ?? ''))
  // A Claude session records the exact id its catalog selector launched on
  // (claude-opus-5-5 for a launch with no model). The catalog names that id as the
  // selector's launch_model, so a listed session takes its selector's Fast mode support.
  // An id the catalog neither lists nor launches from has unknown support: its own Fast
  // mode was checked at that launch, so Off stays offered and On waits for a listed model.
  const ownModelUnlisted =
    !!sessionModel &&
    chosen.model === sessionModel &&
    !!modelChoices.catalog &&
    !findModel(modelChoices.catalog, sessionModel)
  const ownFastUnlisted =
    ownModelUnlisted && chosenSpeed.fastMode === attached.run.fast_mode
  const speedUnavailable =
    (chosenSpeed.fastMode === true &&
      !ownFastUnlisted &&
      speedModel?.supports_fast_mode !== true) ||
    (!!chosenSpeed.serviceTier &&
      !speedModel?.service_tiers?.includes(chosenSpeed.serviceTier))
  const change =
    draft && launcher && !speedChanged
      ? switchChoice(attached.run, draft, {
          model: sessionModel,
          start: modelChoices.start,
          defaultEffort: modelChoices.defaultEffort,
        })
      : null
  const closeModel = () => {
    setModelOpen(false)
    setDraft(null)
    setSpeedChoice(undefined)
  }
  const accessRun = accessChoice
    ? { ...attached.run, permission_mode: accessChoice, tool_mode: '' }
    : attached.run
  const accessText = useAccessWords(accessRun)
  // The row holds a word or two of it; its name, its hover and the panel say it whole.
  const accessShort = useAccessWords(accessRun, true)
  // What is read on it begins its name, for a person who speaks to it (WCAG 2.5.3).
  const accessName = [
    accessText.includes(accessShort) ? null : accessShort,
    t('nav:launcher.accessPicker', { value: accessText }),
  ]
    .filter(Boolean)
    .join('. ')
  // Read-only operators still see the scope declared by the run.
  if (!canWrite) {
    return <ScopeLine {...attachedScope} className="px-3 py-2" />
  }

  const hasText = hasWords || draftCitations.length > 0
  // Stop takes Send's place while a turn runs and the field is empty; a message still on its
  // way keeps Send, which says so, until the session takes it.
  const stopping =
    turnInterrupt.offered &&
    turnInterrupt.allowed &&
    !hasText &&
    !canDecline &&
    !sending
  const driver = attached.run.provider_driver
  // The same catalog name as the picker, with the exact id one hover away.
  const effortText = shownEffort
    ? t(`agentops:effort.${shownEffort}`, { defaultValue: shownEffort })
    : ''
  // The provider the session's own account runs on, as its read says: a registered
  // provider's own name, else the service its tool signs in at (provider-name.ts).
  const providerText = providerName(t, providerOf(attachedProfile))
  const chipParts = (model: string) =>
    [
      driver ? toolName(driver) : null,
      model || null,
      model ? providerText || null : null,
      effortText || null,
    ]
      .filter(Boolean)
      .join(' · ')
  const toolModel = chipParts(
    shownModel && modelName(shownModel, modelChoices.catalog?.models),
  )
  const chipText = toolModel || t('agentops:create.model')
  const chipTitle = shownModel ? chipParts(shownModel) : chipText
  // TWO PICKERS: the model by the tool's mark and its name with its effort in a word,
  // as one, and the access in the words New session offers.
  const modelText = shownModel
    ? modelName(shownModel, modelChoices.catalog?.models)
    : t('agentops:picker.defaultUnnamed', { tool: toolName(driver ?? '') })
  // Where room is short (a phone), the name beside the mark leaves out the vendor word the
  // mark draws, so more of the line stays in sight: «Opus 5.5 · Anthropic · Medium».
  const shortText = shownModel
    ? shortModelName(shownModel, driver ?? '', modelChoices.catalog?.models)
    : ''
  const vendorWord =
    shortText !== modelText && modelText.endsWith(shortText)
      ? modelText.slice(0, modelText.length - shortText.length)
      : ''
  // A session that cannot take a turn says why where the sentence would go: the
  // placeholder is the one place a disabled field already is read.
  // A session that is not running offers one step, named as the header's button names it:
  // Resume, or Start again for a run that never got going. One the engine cannot resume
  // has ended, and one still starting says so.
  const notLive =
    sendReason !== 'live.blocked.notLive'
      ? null
      : attached.run.state === 'pending'
        ? t('nav:launcher.starting')
        : !isResumableRun(attached.run)
          ? t('nav:launcher.ended')
          : startsAgain(attached.run)
            ? t('nav:launcher.startAgain')
            : null
  const blockedText =
    notLive ??
    (sendReason === 'live.blocked.notLive' ||
    sendReason === 'live.blocked.approval'
      ? t(`agentops:${sendReason}`)
      : null)
  // The field teaches what can be typed: the pane header names the session.
  // While the tool works the field says what Enter does.
  // The keys it names are the person's choice (Settings › General).
  const mod = chordHint('Mod+Enter', keyName)
  const stashChord = chordHint(stashKeys)
  const hasDraft =
    hasText || images.images.length > 0 || draftCitations.length > 0
  const stashDisabled =
    !takesTurn || sending || images.uploading || draftKey === null
  const planDisabled =
    !takesTurn ||
    sending ||
    isWorkBound(attached.run) ||
    (planning
      ? attached.run.permission_mode === PLAN_MODE &&
        !accessRestriction.allows(PERMISSION_NAME.editsAndCommands)
      : !accessRestriction.allows(PERMISSION_NAME.readOnly))
  const primaryKey = sendKey === 'modEnter' ? mod : keyName('Enter')
  const otherKey = sendKey === 'modEnter' ? null : mod
  const queueKey = sendWhileRunning === 'steer' ? otherKey : primaryKey
  const steerKey = sendWhileRunning === 'steer' ? primaryKey : otherKey
  const customKeys = sendKey !== 'enter' || sendWhileRunning !== 'queue'
  const whileWorking = !queue
    ? ''
    : customKeys
      ? [
          queueKey
            ? t('nav:launcher.queue.placeholderQueueKey', { key: queueKey })
            : '',
          steerKey && queue.can_steer
            ? t('nav:launcher.queue.placeholderSteerKey', { key: steerKey })
            : '',
        ]
          .filter(Boolean)
          .join('; ')
      : t(
          queue.can_steer
            ? 'nav:launcher.queue.placeholderSteer'
            : 'nav:launcher.queue.placeholder',
        )
  const placeholder =
    blockedText ??
    (canDecline ? t('sessions:approval.declinePlaceholder') : null) ??
    (wakes ? t('sessions:sleep.message') : null) ??
    ((queue?.hold === 'turn' && phone && whileWorking) ||
      (attached.firstMessage
        ? t('sessions:conversation.writeFirst')
        : attached.title
          ? t('nav:launcher.messagePlaceholder', { title: attached.title })
          : t('nav:launcher.askPlaceholder')))
  // A keyboard has its keys under the field while the tool works, typing or not; a phone,
  // with no second key to say, keeps them in the empty field.
  const keysHint =
    queue?.hold === 'turn' && !phone && runLive && !approvalId
      ? {
          queue: queue.can_steer ? queueKey : primaryKey,
          steer: queue.can_steer ? steerKey : null,
        }
      : null
  // The phone's menu: the Context panel opens from it, it sets a draft aside, and
  // Plan waits in it while it is off.
  const moreActions = (openContext: () => void) => (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          ref={moreRef}
          type="button"
          variant="ghost"
          size="sm"
          className="relative"
          aria-label={
            stashed > 0
              ? t('nav:launcher.moreActionsStashed')
              : t('nav:launcher.moreActions')
          }
          title={t('nav:launcher.moreActions')}
        >
          <MoreHorizontal aria-hidden />
          {stashed > 0 ? (
            <span
              aria-hidden
              data-testid="composer-more-dot"
              className="absolute top-1 right-1 size-1.5 rounded-full bg-text-2"
            />
          ) : null}
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="end"
        onCloseAutoFocus={(event) => {
          if (contextChosen.current) event.preventDefault()
          contextChosen.current = false
          // Commands and skills open in the field, which keeps the keyboard.
          if (commandsChosen.current) {
            event.preventDefault()
            commandsChosen.current = false
            openCommands()
          }
        }}
      >
        <DropdownMenuItem
          inset
          onSelect={() => {
            contextChosen.current = true
            openContext()
          }}
        >
          {t('nav:launcher.contextAction')}
          {/* How full the context is, as the Context button shows it from sm up. */}
          <span className="ml-auto">
            <ContextRing run={attached.run} />
          </span>
        </DropdownMenuItem>
        <DropdownMenuItem
          inset
          disabled={stashDisabled || (!hasDraft && stashed === 0)}
          onSelect={stashOrRestore}
        >
          {/* Bring back only names a draft that is there. */}
          {hasDraft || stashed === 0
            ? t('nav:launcher.stash')
            : t('nav:launcher.stashRestore')}
          <DropdownMenuShortcut>{stashChord}</DropdownMenuShortcut>
        </DropdownMenuItem>
        <DropdownMenuCheckboxItem
          checked={planning}
          disabled={planDisabled}
          title={accessRestriction.reason || t('nav:launcher.planHint')}
          onCheckedChange={togglePlan}
        >
          {t('nav:launcher.plan')}
        </DropdownMenuCheckboxItem>
        <DropdownMenuItem
          inset
          disabled={!canWrite || !takesTurn || !!approvalId || sending}
          onSelect={() => {
            commandsChosen.current = true
          }}
        >
          {t('nav:launcher.slashLabel')}
          <DropdownMenuShortcut>/</DropdownMenuShortcut>
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
  const card = (
    <div
      role="presentation"
      data-testid="work-composer"
      data-attached="true"
      data-session-state={attached.group}
      title={scopeFacts(t, org, attachedScope).title}
      // An image dropped on the card is attached, as one pasted into the field is.
      onDragOver={(e) => {
        if (takesTurn && e.dataTransfer.types.includes('Files'))
          e.preventDefault()
      }}
      onDrop={(e) => {
        const files = imagesIn(e.dataTransfer)
        if (!takesTurn || files.length === 0) return
        e.preventDefault()
        images.add(files)
      }}
      className={cn(COMPOSER_CARD, keyboardRing.ring)}
    >
      {menuOpen ? (
        <SlashMenu
          listId={slashListId}
          label={t(
            mention !== null
              ? 'nav:launcher.mentionLabel'
              : 'nav:launcher.slashLabel',
          )}
          groups={slashList}
          active={slashIndex}
          emptyText={slashEmptyText}
          notice={slashNotice}
          onPick={(index) => void pickCommand(slashMatches[index])}
        />
      ) : null}
      <p role="status" data-testid="slash-status" className="sr-only">
        {slashSaid}
      </p>
      {/* Its own region, so the notice is said when it appears and not with every key. */}
      <p role="status" data-testid="slash-notice-status" className="sr-only">
        {slashNotice}
      </p>
      {draftSaveFailed ? (
        <p
          role="status"
          aria-label={t('common:status.draft')}
          className="px-4 pt-3 text-caption text-text-2"
        >
          {t('nav:launcher.draftSaveFailed')}
        </p>
      ) : null}
      {/* What the tool runs on its own, each with its Stop. */}
      <BackgroundTaskStrip run={attached.run} />
      <WorkComposerQueue
        run={attached.run}
        queue={queue}
        held={
          queue?.hold !== 'stopped'
            ? undefined
            : approvalId
              ? t('nav:launcher.queue.hold.approval')
              : wakes
                ? t('sessions:sleep.queue')
                : undefined
        }
      />
      {/* What became of a draft set aside: a region there from the start, so the
          sentence is said when it comes, and empty takes no room. A draft that
          could not be set aside is refused aloud instead. */}
      <p
        role="status"
        data-testid="stash-status"
        className="px-4 pt-3 text-caption text-text-2 empty:p-0"
      >
        {stashShown?.alert ? null : stashShown?.said}
      </p>
      {stashShown?.alert ? (
        <p role="alert" className="px-4 pt-3 text-caption text-text-2">
          {stashShown.said}
        </p>
      ) : null}
      {stashed > 0 && !phone ? (
        <StashedLine
          hasDraft={hasDraft}
          disabled={stashDisabled}
          onRestore={stashOrRestore}
        />
      ) : null}
      {documentConversionUnavailable && documentUnavailableReason ? (
        <p
          role="status"
          data-testid="composer-documents-unavailable"
          className="px-4 pt-2 text-caption text-text-2"
        >
          {documentUnavailableReason}
        </p>
      ) : null}
      <AttachmentTray
        images={images.images}
        uploading={images.uploading}
        onRemove={images.remove}
      />
      <ComposerCitationTray
        citations={draftCitations}
        onRemove={(id) => removeDraftCitation(draftKey, id)}
      />
      <ComposerField
        words={words}
        fieldRef={fieldRef}
        id={inputId}
        data-session-draft-key={draftKey ?? undefined}
        rows={keysHint ? 1 : 2}
        onChange={(e) => changeTurn(e.target.value)}
        onKeyDown={onKeyDown}
        onPaste={(e) => {
          const files = imagesIn(e.clipboardData)
          if (files.length === 0) return
          e.preventDefault()
          images.add(files)
        }}
        onFocus={keyboardRing.field.onFocus}
        onPointerDown={keyboardRing.field.onPointerDown}
        // Leaving the field closes the menu: its keys only reach it while it has focus.
        onBlur={() => {
          keyboardRing.field.onBlur()
          if (!menuOpen) return
          setSlashDismissed(menuKey)
          setSlashOver(false)
        }}
        placeholder={placeholder}
        aria-label={t('nav:launcher.turnAria')}
        aria-autocomplete={menuOpen ? 'list' : undefined}
        aria-controls={
          menuOpen && slashMatches.length > 0 ? slashListId : undefined
        }
        aria-activedescendant={
          menuOpen && slashMatches.length > 0
            ? slashOptionId(slashListId, slashIndex)
            : undefined
        }
        data-testid="launcher-input"
        disabled={
          !takesTurn && !waitingApproval && !(!!approvalId && canDecline)
        }
        aria-describedby={keysHint ? keysHintId : undefined}
        className={keysHint ? FIELD_OVER_KEYS : FIELD}
      />
      {keysHint ? (
        <QueueKeysHint
          id={keysHintId}
          queueKey={keysHint.queue}
          steerKey={keysHint.steer}
        />
      ) : null}
      {/* ONE ROW, ONE HEIGHT, whatever is typed, chosen or running: nothing in it comes and
          goes with the message, and it never wraps. The model gives way first, cut at its
          end; in a narrow pane (the composer's own width, not the window's) the pickers shed
          their chevrons and the access its words, as on a phone, where Context, setting a
          draft aside and Plan while it is off share one menu. What the message needs is at
          the end: Context, the microphone, Stop, Send. */}
      <div className="@container/composer">
        <div data-testid="composer-bar" className={BAR}>
          <AttachButton
            disabled={!takesTurn || !!approvalId || sending}
            documentUnavailableReason={documentUnavailableReason}
            onFiles={images.add}
          />
          {/* WHAT "/" OPENS, ALWAYS IN SIGHT: the tool's commands and skills. A phone
            keeps it in More actions. */}
          {phone ? null : (
            <CommandsButton
              disabled={!canWrite || !takesTurn || !!approvalId || sending}
              onOpen={openCommands}
            />
          )}
          {/* The tool default keeps model choices and the next action scope reachable. */}
          <Popover
            open={modelOpen}
            onOpenChange={(next) => {
              if (next) setModelOpen(true)
              else closeModel()
            }}
          >
            <PopoverTrigger asChild>
              <button
                type="button"
                data-testid="composer-tool-model"
                data-session-picker="model"
                aria-label={
                  providerText && shownModel
                    ? effortText
                      ? t('nav:launcher.modelProviderEffortPicker', {
                          model: modelText,
                          provider: providerText,
                          effort: effortText,
                        })
                      : t('nav:launcher.modelProviderPicker', {
                          model: modelText,
                          provider: providerText,
                        })
                    : effortText
                      ? t('nav:launcher.modelEffortPicker', {
                          model: modelText,
                          effort: effortText,
                        })
                      : t('nav:launcher.modelPicker', { value: modelText })
                }
                title={withKeys(chipTitle, modelKeys, effortKeys)}
                // As wide as its words, with no cap of its own; on a phone it takes the
                // room the row leaves, never less than its mark.
                className={cn(
                  PICKER,
                  'max-w-none min-w-11',
                  'max-[760px]:basis-0 max-[760px]:grow',
                )}
              >
                {/* ONE LINE, AS TALL AS THE MARK: the model's name, then its provider and its
                  effort, one run of words cut at its end with an ellipsis where the row is
                  short (a phone), so the name stays in sight. The whole is the picker's
                  name and its hover; the header's line under the session's name says it in
                  full. Wrapped, it stood three lines tall in the composer's foot. */}
                <span className="flex h-5 min-w-0 items-center gap-x-1">
                  <ToolMark driver={driver ?? null} />
                  <span className="min-w-0 truncate">
                    {vendorWord ? (
                      <>
                        <span className="max-[760px]:hidden">{vendorWord}</span>
                        {shortText}
                      </>
                    ) : (
                      modelText
                    )}
                    {providerText && shownModel ? (
                      <span>{` · ${providerText}`}</span>
                    ) : null}
                    {effortText ? <span>{` · ${effortText}`}</span> : null}
                  </span>
                </span>
                <ChevronDown aria-hidden className={CHEVRON} />
              </button>
            </PopoverTrigger>
            <PopoverContent
              side="top"
              align="start"
              className="w-80 max-w-[calc(100vw-2rem)] p-0"
            >
              {launcher ? (
                <div className="border-b border-border p-3 empty:hidden">
                  <AccountSelect
                    run={attached.run}
                    profiles={profiles}
                    value={
                      otherAccount?.profile_ref ??
                      attached.run.provider_profile_ref ??
                      ''
                    }
                    onPick={(account) => {
                      setSpeedChoice(undefined)
                      setDraft(
                        account.profile_ref ===
                          attached.run.provider_profile_ref
                          ? null
                          : {
                              profile: account.profile_ref,
                              // Another account of the same tool goes on with the model and
                              // the effort chosen here; another tool has its own.
                              ...(account.driver ===
                              attached.run.provider_driver
                                ? {
                                    model: attached.run.model_ref ?? '',
                                    effort: sessionEffort,
                                  }
                                : { model: '', effort: '' }),
                            },
                      )
                    }}
                  />
                </div>
              ) : null}
              <ModelList
                driver={chosenDriver}
                choices={modelChoices}
                value={chosen.model}
                onPick={(next) => {
                  setSpeedChoice(undefined)
                  setDraft({
                    profile: draft?.profile,
                    model: next,
                    effort: effortAfterModel(
                      chosenDriver,
                      modelChoices.catalog,
                      next,
                      '',
                      chosen.effort,
                    ),
                  })
                }}
              />
              <div className="flex flex-col gap-2 border-t border-border p-3">
                <label className="flex flex-col gap-1 text-caption text-text-2">
                  {t('agentops:create.effort')}
                  <EffortSelect
                    label={t('agentops:create.effort')}
                    efforts={modelChoices.efforts}
                    value={chosen.effort}
                    onChange={(effort) =>
                      setDraft({
                        profile: draft?.profile,
                        model: chosen.model,
                        effort,
                      })
                    }
                    defaultEffort={modelChoices.defaultEffort}
                    profileDefault={modelChoices.effortFromProfile}
                  />
                </label>
                {otherAccount ? null : (
                  <LaunchSpeedFields
                    driver={attached.run.provider_driver ?? ''}
                    model={speedModel}
                    supportUnknown={
                      ownModelUnlisted && !attachedProfile?.provider_record_ref
                    }
                    fastMode={chosenSpeed.fastMode}
                    serviceTier={chosenSpeed.serviceTier}
                    onFastMode={(fastMode) =>
                      setSpeedChoice({ scope: speedScope, fastMode })
                    }
                    onServiceTier={(serviceTier) =>
                      setSpeedChoice({ scope: speedScope, serviceTier })
                    }
                  />
                )}
                {speedUnavailable ? (
                  <>
                    <p
                      role="alert"
                      className="text-caption text-muted-foreground"
                    >
                      {t('agentops:create.speedUnavailable')}
                    </p>
                    <Button
                      type="button"
                      variant="link"
                      size="sm"
                      onClick={() => setSpeedChoice({ scope: speedScope })}
                    >
                      {t('agentops:create.speedDefault')}
                    </Button>
                  </>
                ) : null}
                {modelChoices.efforts === null ? (
                  <p className="text-caption text-muted-foreground">
                    {t('agentops:picker.effortNeedsModel')}
                  </p>
                ) : null}
                {(draft &&
                  (otherAccount ||
                    draft.model !== sessionModel ||
                    draft.effort !== sessionEffort)) ||
                speedChanged ? (
                  <LiveSwitch
                    run={attached.run}
                    change={change}
                    keeps={t('nav:launcher.sessionKeeps', { value: chipText })}
                    onSwitched={closeModel}
                    onReview={() => {
                      const account = otherAccount ?? attachedProfile
                      if (change && account)
                        setHandingOff({ account, ...change })
                      closeModel()
                    }}
                  >
                    {(offered) => (
                      <Button
                        type="button"
                        variant={offered ? 'ghost' : 'secondary'}
                        size="sm"
                        data-testid="composer-new-with-choice"
                        disabled={speedUnavailable}
                        onClick={() => {
                          useNewSessionDialog.getState().openAdvanced({
                            ...sessionLaunch,
                            ...(otherAccount
                              ? {
                                  profileRef: otherAccount.profile_ref,
                                  driver: otherAccount.driver,
                                }
                              : {}),
                            // A model the tool only reported (usage) was not chosen.
                            model:
                              chosen.model === sessionModel && !otherAccount
                                ? (attached.run.model_ref ?? '')
                                : chosen.model,
                            effort: chosen.effort,
                            ...(chosenSpeed.fastMode !== undefined
                              ? { fastMode: chosenSpeed.fastMode }
                              : {}),
                            ...(chosenSpeed.serviceTier
                              ? { serviceTier: chosenSpeed.serviceTier }
                              : {}),
                          })
                          closeModel()
                        }}
                      >
                        {t('nav:launcher.startWithChoice')}
                      </Button>
                    )}
                  </LiveSwitch>
                ) : null}
                <ScopeLine {...attachedScope} />
              </div>
            </PopoverContent>
          </Popover>
          {/* Access is applied at process start before the next turn. */}
          <Popover>
            {accessText ? (
              <PopoverTrigger asChild>
                <button
                  type="button"
                  data-testid="composer-access"
                  data-session-picker="access"
                  aria-label={accessName}
                  title={withKeys(
                    t('nav:launcher.accessPicker', { value: accessText }),
                    accessKeys,
                  )}
                  className={cn(PICKER, 'max-w-40 shrink-0')}
                >
                  <Shield aria-hidden className="size-3.5 shrink-0" />
                  {/* A phone and a narrow pane show the shield alone; its name says the words. */}
                  <span className="truncate max-[760px]:hidden @max-[30rem]/composer:hidden">
                    {accessShort}
                  </span>
                  <ChevronDown aria-hidden className={CHEVRON} />
                </button>
              </PopoverTrigger>
            ) : null}
            <PopoverContent
              side="top"
              align="start"
              className="w-80 max-w-[calc(100vw-2rem)] p-3"
            >
              <div
                data-testid="composer-access-panel"
                className="flex flex-col items-start gap-2"
              >
                <SessionMode run={attached.run} />
                {PERMISSION_CHOICES.filter((p) =>
                  mayChoosePermission(p, can('sessions:run:admin')),
                ).map((p) => (
                  <Button
                    key={p}
                    type="button"
                    variant="ghost"
                    size="sm"
                    aria-pressed={
                      (accessChoice ?? attached.run.permission_mode) ===
                      (PERMISSION_MODE[p] || 'dontAsk')
                    }
                    disabled={
                      sending ||
                      isWorkBound(attached.run) ||
                      !accessRestriction.allows(PERMISSION_NAME[p])
                    }
                    title={accessRestriction.reason}
                    onClick={() =>
                      setAccessChoice(PERMISSION_MODE[p] || 'dontAsk')
                    }
                    offlineOk
                  >
                    {t(`firstHour:permission.${p}`)}
                  </Button>
                ))}
                <p className="text-caption text-muted-foreground">
                  {t('nav:launcher.accessKeeps')}
                </p>
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  onClick={() =>
                    useNewSessionDialog.getState().openAdvanced({
                      ...sessionLaunch,
                      model: attached.run.model_ref ?? '',
                      effort: sessionEffort,
                    })
                  }
                >
                  {t('nav:launcher.newWithOtherAccess')}
                </Button>
              </div>
            </PopoverContent>
          </Popover>
          {/* PLAN CHANGES WHAT SEND DOES, SO IT IS NEVER HIDDEN WHILE IT IS ON: on a
            phone it waits in More actions while it is off, and shows here, pressed,
            while it is on; pressed off, it leaves and focus goes to that menu. */}
          {!phone || planning ? (
            <PlanToggle
              planning={planning}
              disabled={planDisabled}
              reason={accessRestriction.reason}
              onToggle={() => {
                if (phone) moreRef.current?.focus()
                togglePlan()
              }}
            />
          ) : null}
          {/* THE RAW LINE IS A DEVELOPER'S TOOL: one NDJSON line to the tool's stdin. A
            production console does not show it (the CLI and the API keep it), and it
            carries its own name, not "Advanced". */}
          {import.meta.env.DEV ? (
            <AdvancedDisclosure label={t('nav:launcher.rawLine')}>
              <div className="absolute inset-x-0 bottom-full z-20 mb-1 flex flex-col gap-2 rounded-md border border-border bg-elevated p-2 shadow-lg">
                <p className="text-caption text-muted-foreground">
                  {t('nav:launcher.advancedHint')}
                </p>
                <div className="flex items-center gap-2">
                  <Input
                    value={wire}
                    onChange={(e) => setWire(e.target.value)}
                    placeholder={t('nav:launcher.wirePlaceholder')}
                    aria-label={t('nav:launcher.wireAria')}
                    data-testid="composer-wire-input"
                    disabled={!runLive || sending}
                    mono
                    className="h-8 min-w-0 flex-1"
                  />
                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    className="shrink-0"
                    disabled={wireReason !== null}
                    aria-describedby={wireReason ? wireReasonId : undefined}
                    onClick={sendWire}
                    data-testid="composer-wire-send"
                  >
                    {t('nav:launcher.send')}
                  </Button>
                </div>
                {wireReason && (
                  <p
                    id={wireReasonId}
                    className="text-caption text-muted-foreground"
                  >
                    {t(`agentops:${wireReason}`)}
                  </p>
                )}
              </div>
            </AdvancedDisclosure>
          ) : null}
          {/* SEND IS THE SHARED ICON BUTTON, ROUND: 34 px, 44 px on a phone. Orange only
            while there is something to send (the one primary action of the thread), a
            quiet ghost otherwise. It is never dashed: a control that cannot act says so
            by being quiet, and why in its name. */}
          <div className="ml-auto flex shrink-0 items-center gap-0.5">
            <ContextControls
              run={attached.run}
              busy={sending}
              beforeSend={compactBeforeSend}
              onBeforeSend={setCompactBeforeSend}
              onCompact={() => {
                if (!canWrite || sending || attached.run.state !== 'idle')
                  return
                sendMutation.mutate({
                  run: attached.run.run_ref,
                  value: '/compact',
                  asWire: false,
                  compactOnly: true,
                  tenant: activeTenant,
                })
              }}
              more={phone ? moreActions : undefined}
            >
              {phone
                ? undefined
                : (close) => (
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      className="w-full justify-start"
                      disabled={stashDisabled || !hasDraft}
                      data-testid="composer-stash"
                      onClick={() => {
                        stashOrRestore()
                        close()
                      }}
                    >
                      {t('nav:launcher.stash')}
                      <span className="ms-auto text-text-3">{stashChord}</span>
                    </Button>
                  )}
            </ContextControls>
            {/* THE VOICE IS ANOTHER WAY TO WRITE THE MESSAGE: beside the one that sends it. */}
            {Dictation && canDictate ? (
              <Dictation.DictateButton
                disabled={!takesTurn || sending}
                field={fieldRef}
                onText={(text) =>
                  changeTurn(Dictation.joinDictation(words.read(), text))
                }
              />
            ) : null}
            {/* ONE PRIMARY SLOT, ONE BUTTON: Stop while a turn runs and nothing is typed, Send
              otherwise (typing during a turn queues it; Esc twice still interrupts). The element
              stays the same, so nothing beside it moves when a turn starts or ends, and the
              keyboard stays on it. */}
            <Button
              type="button"
              variant={
                stopping
                  ? 'secondary'
                  : !hasText || sendReason !== null
                    ? 'ghost'
                    : canDecline
                      ? 'danger'
                      : 'primary'
              }
              size="icon"
              className="max-w-full rounded-full disabled:border-solid disabled:border-transparent"
              disabled={stopping ? turnInterrupt.pending : sendReason !== null}
              aria-label={
                stopping
                  ? t('agentops:live.interrupt')
                  : canDecline
                    ? t('sessions:approval.declineSend')
                    : t('nav:launcher.send')
              }
              aria-describedby={
                !stopping && sendReason ? sendReasonId : undefined
              }
              title={
                stopping
                  ? t('agentops:live.interruptHint')
                  : sendReason
                    ? t(`agentops:${sendReason}`)
                    : `${approvalId ? t('sessions:approval.declineSend') : t('nav:launcher.send')} ${sendKey === 'modEnter' ? mod : '⏎'}`
              }
              // Pressed by pointer, the field keeps the keyboard: a key typed next goes to the
              // message, never to the Stop this button turns into.
              onPointerDown={(event) => event.preventDefault()}
              onClick={
                stopping ? turnInterrupt.interrupt : () => void sendSentence()
              }
              data-testid={stopping ? 'composer-stop' : 'composer-send'}
            >
              {stopping ? (
                <Square aria-hidden className="fill-current" />
              ) : (
                <ArrowUp aria-hidden />
              )}
            </Button>
          </div>
          {sendReason ? (
            <span id={sendReasonId} className="sr-only">
              {notLive ?? t(`agentops:${sendReason}`)}
            </span>
          ) : null}
        </div>
      </div>
      {saving ? (
        <QuickCommandsDialog
          folder={
            workspaceRef ? { ref: workspaceRef, name: folderName } : undefined
          }
          words={saving.words}
          onClose={() => setSaving(undefined)}
        />
      ) : null}
      {handingOff ? (
        <MoveSessionDialog
          run={attached.run}
          to={handingOff}
          onClose={() => setHandingOff(undefined)}
        />
      ) : null}
    </div>
  )
  // DOCKED: the card sits at the foot of the thread, in the transcript's own column,
  // 780 px as the drawing has it.
  return frame === 'docked' ? (
    <div className="shrink-0 px-4 pt-2 pb-4">
      <div className="mx-auto w-full max-w-[780px]">{card}</div>
    </div>
  ) : (
    card
  )
}
