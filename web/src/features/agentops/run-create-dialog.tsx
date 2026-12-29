// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useProfileList } from '@/features/agent-tools/use-profiles'
import { AppLink } from '@/components/ui/app-link'
import { AccountUsage, AtLimit } from './account-usage'
import { QueryErrorState } from '@/components/layout/query-error-state'
import {
  usePermissionRestriction,
  permissionNameForMode,
} from './permission-restriction'
import { ProviderAccent } from './provider-accent'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { AlertTriangle } from 'lucide-react'
import {
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { DisabledReason } from '@/components/ui/disabled-reason'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'
import { toast } from '@/components/ui/toaster'
import { useAuth } from '@/lib/auth/context'
import { ApiError } from '@/lib/api/errors'
import { useFailedActionReporter } from '@/lib/hooks/use-privileged-mutation'
import { useTemplateLaunch } from './template-slot'
import { PANEL_EXTENSIONS } from '@/features/extensions'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { RUN_ON_EXTENSION } from '@/features/extensions'
import {
  DEFAULT_PERMISSION,
  EDITS_AND_COMMANDS_REF,
  launchSession,
  PERMISSION_MODE,
  PERMISSION_NAME,
  type PermissionChoice,
} from './session-launch'
import { profileOwnedEnvNames } from './provider-contract'
import { sessionTools, toolName } from '@/lib/api/sessions/engine-tools'
import { useReadyTools } from '@/features/first-hour/first-hour'
import { useReuseProfile } from '@/features/first-hour/session-profiles'
import { LaunchSpeedFields } from './launch-speed-fields'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { useStepUpOwner, type StepUpAttempt } from '@/stores/step-up'
import {
  LaunchIdentityFields,
  LaunchPreflight,
  useLaunchIdentities,
} from './launch-identity'
import {
  LaunchReadinessPanel,
  useProfileLaunchReadiness,
} from './launch-readiness-panel'
import { SignInFirst } from '@/features/home/sign-in-first'
import { isSignInRequired } from '@/features/home/sign-in-required'
import {
  DEFAULT_READINESS_ISOLATION,
  checkHasCause,
  currentLaunchReadinessObservation,
  effectiveLaunchTransport,
  isProfileChangedError,
  launchFailureMessage,
  readinessObservationIsUnusable,
  stoppedAtStartReason,
  launchRequestPermission,
  type LaunchReadinessIsolation,
  type SessionLaunchReadiness,
} from '@/lib/api/sessions/launch-readiness'
import {
  BUILD_MODE,
  CRITICAL_PERMISSION_MODES,
  PERMISSION_MODES,
  type CreateRunRequest,
  type PermissionMode,
  profileName,
  type RunDTO,
  type Transport,
} from '@/lib/api/sessions/types'
import { ModelEffortFields } from './model-effort-picker'
import { startModel } from './model-catalog'
import {
  folderLabels,
  mayWorkIn,
  useDistinctLabel,
} from '@/features/shared/folder-access'
import { START_SESSION_TEXT, useKeptForm } from '@/lib/kept-text'
import '@/features/first-hour/i18n'
import '@/features/sessions/i18n'
import '@/features/first-hour/i18n'
import './i18n'

const NONE = '__none__'
/** The Account choice of a ready tool that has no account yet: its value is this prefix
 * and the tool. The engine sets its account up at Start, as the New session form's
 * Start does (its own sign-in, or the person's key from Providers). */
const TOOL = 'tool:'

/** A turn of another of the person's sessions in the same folder: the new worktree starts
 * with the files that session's folder held when the turn began (`from_checkpoint` of the
 * create; `turn` is the checkpoint's `seq`). */
export type FromCheckpoint = NonNullable<CreateRunRequest['from_checkpoint']>

/** The engine's refusals of a start from a message's files that say what happened to those
 * files, by code (sessions words). */
const FORK_REFUSALS = new Map([
  ['checkpoint_not_found', 'conversation.edit.refused.notFound'],
  ['checkpoint_files_gone', 'conversation.edit.refused.filesGone'],
  ['not_a_git_repository', 'conversation.edit.notGit'],
])

/**
 * RunCreateDialog — the full launch: the profile, a first message, the model and its
 * effort up front, and the visual equivalent of the CLI launch (identity / name /
 * transport / permission mode / workspace / template / env) under Advanced options, each
 * on today's default. The governance posture is explicit BEFORE launch: a
 * privileged permission mode (or a read-write classified workspace) warns that the launch
 * needs human approval and is recorded. A Start that cannot act says beside it what is
 * missing, and the backend's honest denial (402/403/429 — budget cap, pending approval) is
 * shown verbatim rather than as a generic error.
 */
export function RunCreateDialog({
  open,
  onOpenChange,
  initialMessage,
  initialWorkspaceRef,
  initialTemplateId,
  initialWorktree,
  initialPermission,
  initialWorktreeFrom,
  initialFromCheckpoint,
  initialDriver,
  initialProfileRef,
  initialModel,
  initialEffort,
  initialFastMode,
  initialServiceTier,
  initialRunOn,
  onCloseAutoFocus,
}: {
  open: boolean
  onOpenChange: (o: boolean) => void
  /** Context from a finished turn, reviewed before starting the new session. */
  initialMessage?: string
  initialWorkspaceRef?: string
  /** Pre-select a workspace template (the templates catalog launches through here, so
   * "Apply to session" means the session actually comes up under the template). */
  initialTemplateId?: string
  /** Open with a new worktree chosen: the New session form's choice, at the folder's
   * current commit unless `initialWorktreeFrom` names a start. */
  initialWorktree?: boolean
  /** What the New session form lets the agent do: a plain mode opens as the launch's own,
   * and Edit files and run commands as the built-in template, as Start sends it. */
  initialPermission?: PermissionChoice
  /** Open with a new worktree chosen, starting at this commit id or branch (the work a
   * handoff names). The person still picks the workspace whose repository holds it. */
  initialWorktreeFrom?: string
  /** Open on a new worktree that starts with the files of a message (Edit from here). The
   * worktree stays on: the engine refuses those files without one. */
  initialFromCheckpoint?: FromCheckpoint
  /** The tool the New session form had chosen: the default profile is the one the engine
   * would reuse for it. Without one, the first ready tool, as the form opens. */
  initialDriver?: string
  /** Open on a profile, a model and an effort already chosen: what a session's message
   * bar hands over when the person wants those for a new session. */
  initialProfileRef?: string
  initialModel?: string
  initialEffort?: string
  initialFastMode?: boolean
  initialServiceTier?: string
  initialRunOn?: string
  /** Where focus goes on close, for an opener that is gone by then (the New session
   * form hands over to this dialog and unmounts its own button). */
  onCloseAutoFocus?: (event: Event) => void
}) {
  const { t } = useTranslation('agentops')
  const kept = useKeptForm(START_SESSION_TEXT)
  const { t: tSession } = useTranslation('sessions')
  const { t: tStart } = useTranslation('firstHour')
  const navigate = useNavigate()
  const { activeTenant, can } = useAuth()
  const boundary = useAuthBoundary()
  const qc = useQueryClient()
  const canRunWrite = can('sessions:run:write')
  const advancedId = useId()
  const promptId = useId()

  const [prompt, setPrompt] = useState(initialMessage ?? '')
  // A new worktree the opener asked for (the New session form's choice, a handoff's start
  // or a message's files) is ticked and shown, never dropped for the folder's checkout.
  const worktreeAsked =
    !!initialWorktree || !!initialWorktreeFrom || !!initialFromCheckpoint
  // What the agent may do, from the New session form: a plain mode as the launch's own,
  // Edit files and run commands uses the engine's native permission preset.
  const handedMode = initialPermission && PERMISSION_MODE[initialPermission]
  const handsEdits =
    initialPermission === 'editsAndCommands' && !initialTemplateId
  // The form's default comes over closed, as before; any other choice opens what shows it.
  const handsOther =
    !!initialPermission && initialPermission !== DEFAULT_PERMISSION
  // Closed, so the first screen is the profile, the message and Start. A template opened
  // from the catalog opens it: that choice is the point of the launch.
  const [advanced, setAdvanced] = useState(
    !!initialTemplateId || worktreeAsked || handsOther,
  )
  const [name, setName] = useState('')
  const [transport, setTransport] = useState<Transport>('stream-json')
  const [permissionMode, setPermissionMode] = useState<PermissionMode>(
    (handsEdits ? BUILD_MODE : handedMode || 'default') as PermissionMode,
  )
  // The model and effort belong to the profile they were chosen for: another profile (or
  // none) shows and sends none of them. Derived below, once the profile is known.
  const [modelPick, setModelPick] = useState({
    profile: initialProfileRef ?? NONE,
    model: initialModel ?? '',
    effort: initialEffort ?? '',
  })
  const [speedChoice, setSpeedChoice] = useState<{
    scope: string
    fastMode?: boolean
    serviceTier?: string
  }>()
  const [speedPreset, setSpeedPreset] = useState(
    initialFastMode !== undefined || !!initialServiceTier
      ? {
          authority: boundary.key,
          profile: initialProfileRef,
          model: initialModel ?? '',
          fastMode: initialFastMode,
          serviceTier: initialServiceTier,
        }
      : undefined,
  )
  const [runOn, setRunOn] = useState(initialRunOn ?? '')
  // The files of a message, until the person starts from the folder as it is now instead.
  const [fromCheckpoint, setFromCheckpoint] = useState(initialFromCheckpoint)
  // A machine takes no folder, worktree or page of this server: the session gets a new
  // folder there. What was chosen here stays, for when this server is chosen again. The
  // files of a message come only from its own folder, so that one stays locked.
  const onMachine = !!runOn && !fromCheckpoint
  const [folderHere, setWorkspaceRef] = useState<string>(
    initialWorkspaceRef ?? NONE,
  )
  const workspaceRef = onMachine ? NONE : folderHere
  const [worktreeHere, setWorktree] = useState(worktreeAsked)
  const worktree = worktreeHere && !onMachine
  // The page of a GitHub issue or pull request to start from; it needs a folder.
  const [sourceUrlHere, setSourceUrl] = useState('')
  const sourceUrl = onMachine ? '' : sourceUrlHere
  const sourceUrlId = useId()
  const [isolation, setIsolation] = useState<LaunchReadinessIsolation>(
    DEFAULT_READINESS_ISOLATION,
  )
  const [envAllow, setEnvAllow] = useState('')
  const [templateId, setTemplateId] = useState<string>(
    initialTemplateId ?? (handsEdits ? EDITS_AND_COMMANDS_REF : NONE),
  )
  // The profile the operator picked; NONE until they pick one (see profileRef below).
  const [chosenProfile, setChosenProfile] = useState<string>(
    initialProfileRef ?? NONE,
  )
  const [agentRef, setAgentRef] = useState('')
  const identities = useLaunchIdentities(open && agentRef !== '')
  const captureOwner = useStepUpOwner()
  const report = useFailedActionReporter('sessions')

  // Adjust the draft when the parent opens another template. This is a guarded
  // update of this component during render, so no effect can overwrite a choice.
  const [previousSelection, setPreviousSelection] = useState({
    open,
    initialTemplateId,
    initialWorktreeFrom,
  })
  if (
    previousSelection.open !== open ||
    previousSelection.initialTemplateId !== initialTemplateId ||
    previousSelection.initialWorktreeFrom !== initialWorktreeFrom
  ) {
    setPreviousSelection({ open, initialTemplateId, initialWorktreeFrom })
    if (open) {
      setTemplateId(
        initialTemplateId ?? (handsEdits ? EDITS_AND_COMMANDS_REF : NONE),
      )
      if (handsEdits) setPermissionMode(BUILD_MODE)
      setFromCheckpoint(initialFromCheckpoint)
      // A message's files come only from its own folder, which stays locked.
      if (initialFromCheckpoint) setWorkspaceRef(initialWorkspaceRef ?? NONE)
      if (worktreeAsked) setWorktree(true)
      if (initialTemplateId || worktreeAsked || handsOther) setAdvanced(true)
    }
  }

  const canReadWs = can('sessions:workspace:read')
  const wsQuery = useQuery({
    queryKey: agentOpsKeys.workspaces(activeTenant),
    queryFn: () => agentOpsApi.listWorkspaces({ limit: 200 }),
    enabled: open && canReadWs,
  })
  // Only the folders a session of this person may start in: an administrator's listing
  // also holds every other person's «My files», to manage.
  const workspaces = useMemo(
    () =>
      (wsQuery.data?.items ?? []).filter(
        (w) => w.state === 'active' && mayWorkIn(w),
      ),
    [wsQuery.data],
  )
  const distinct = useDistinctLabel()
  const workspaceLabels = useMemo(
    () => folderLabels(workspaces, distinct, (w) => w.name || w.workspace_ref),
    [workspaces, distinct],
  )
  const selectedWs = workspaces.find((w) => w.workspace_ref === workspaceRef)

  // The profile picked here was learned under ONE authority boundary (principal,
  // tenant, credential). When the boundary moves — a renewal rotates the credential
  // under the same session id — that choice is forgotten with the list it came from;
  // the read below restarts under the current boundary's own key. Guarded update of
  // this component during render, like the template adjustment above.
  const [seenBoundary, setSeenBoundary] = useState(boundary.key)
  if (seenBoundary !== boundary.key) {
    setSeenBoundary(boundary.key)
    setChosenProfile(NONE)
    setAgentRef('')
  }

  const canReadProfiles = can('sessions:profile:read')
  const profilesQuery = useQuery({
    queryKey: agentOpsKeys.profiles(activeTenant, boundary.epoch, {
      state: 'active',
    }),
    // The signal is TanStack's: cancelling the previous boundary's scope aborts a
    // read still in flight instead of letting its answer land late.
    queryFn: ({ signal }) =>
      agentOpsApi.listProfiles({ state: 'active', limit: 200 }, { signal }),
    enabled: open && canReadProfiles,
  })
  const profiles = useMemo(
    () => profilesQuery.data?.items ?? [],
    [profilesQuery.data],
  )
  // The usage each account's tool reported: the account list every launch surface shares.
  const accountList = useProfileList(open)
  const usageOf = (ref: string) =>
    accountList.data?.accounts.find((a) => a.account_ref === ref)?.usage
  // Defaults follow what exists: the only active profile of the
  // current boundary's list is the one a session can run on, so it is the choice until
  // the operator picks another. With several, the default is the profile the New session
  // form shows: the engine's reuse profile for the form's own tool (the first ready one),
  // the same read. A ready tool with no account yet (the person's own key, or the tool's
  // own sign-in, before its first session) is a choice of its own beside the accounts:
  // the New session form starts it in one step, and Start here sets its account up the
  // same way (POST provider-profiles/resolve), so a ready tool never reads «No account
  // yet». When the form's tool is such a tool, it is the default. The default is taken
  // once, as a choice, so a later refetch never moves it under the person. Only the
  // reference still leaves the browser, and the engine still validates it.
  // Setting an account up is a write of accounts: without it no tool is offered that
  // Start could not set up. The tools' readiness is read only where it can change what is
  // offered: no account yet, a handed tool that has none, several accounts to choose a
  // default from, or the Account list opened. One account, or one handed over, reads
  // nothing to find its default.
  const canSetUpAccount = can('sessions:profile:write')
  const [listOpened, setListOpened] = useState(false)
  const handedTool =
    !initialProfileRef &&
    initialDriver &&
    !profiles.some((p) => p.driver === initialDriver)
      ? initialDriver
      : undefined
  const pickedProfile = profiles.some((p) => p.profile_ref === chosenProfile)
  const readsTools =
    open &&
    canReadProfiles &&
    !!profilesQuery.data &&
    (profiles.length === 0 ||
      !!handedTool ||
      listOpened ||
      (profiles.length > 1 && !pickedProfile))
  const tools = useReadyTools(readsTools)
  const { ready: readyTools, boundKey } = tools
  const toolChoices =
    readsTools && canSetUpAccount
      ? readyTools.filter((tool) => !profiles.some((p) => p.driver === tool))
      : []
  const choiceCount = profiles.length + toolChoices.length
  // A choice the list no longer holds (retired, revoked, or a tool no longer ready) is no
  // choice.
  const chosen =
    pickedProfile || toolChoices.some((tool) => TOOL + tool === chosenProfile)
      ? chosenProfile
      : NONE
  // What exists decides alone: the only account (unless the form handed over a tool that
  // has none), else the only ready tool when there is no account. Opening the list never
  // moves it.
  const handedChoice =
    handedTool && toolChoices.includes(handedTool)
      ? TOOL + handedTool
      : undefined
  const single =
    profiles.length === 1 && !handedChoice
      ? profiles[0].profile_ref
      : profiles.length === 0 && toolChoices.length === 1
        ? TOOL + toolChoices[0]
        : NONE
  const needsDefault =
    open &&
    canReadProfiles &&
    chosen === NONE &&
    single === NONE &&
    choiceCount > 1
  const formTool =
    sessionTools().find((tool) => tool === initialDriver) ??
    readyTools[0] ??
    sessionTools()[0]
  // The form's own tool with no account yet is what its Start would run: the same here.
  const formToolChoice =
    needsDefault && toolChoices.includes(formTool) ? TOOL + formTool : undefined
  const reuse = useReuseProfile(
    formTool,
    needsDefault &&
      !formToolChoice &&
      readyTools.includes(formTool) &&
      !boundKey(formTool),
  )
  const reused = profiles.find(
    (p) => p.profile_ref === reuse.data?.profile?.profile_ref,
  )?.profile_ref
  if (needsDefault && (formToolChoice ?? reused))
    setChosenProfile((formToolChoice ?? reused)!)
  const source = chosen !== NONE ? chosen : single
  // The tool whose account Start sets up, or the account chosen; never both.
  const toolChoice = source.startsWith(TOOL)
    ? source.slice(TOOL.length)
    : undefined
  const profileRef = toolChoice ? NONE : source
  const toolKey = toolChoice ? boundKey(toolChoice) : undefined
  const selectedProfile = profiles.find((p) => p.profile_ref === profileRef)
  // The model and effort belong to the choice they were made for (an account, or a tool
  // that has none yet).
  const model = modelPick.profile === source ? modelPick.model : ''
  const effort = modelPick.profile === source ? modelPick.effort : ''
  // A tool on a key offers the models of the key's last connection test, as the New
  // session form does; a key with no default model needs one chosen.
  const keyDefault = toolKey?.record.default_model || ''
  const keyModels = toolKey?.record.models ?? []
  const keyNeedsModel = toolKey?.modelRequired === true && !keyDefault
  const speedScope = JSON.stringify([
    boundary.key,
    source,
    model,
    selectedProfile?.updated_at,
    selectedProfile?.auth_source,
    selectedProfile?.provider_record_ref,
  ])
  // Consume the handoff once the named profile is known. The existing scope then
  // retires it on any model, profile, credential or profile-configuration change.
  if (speedPreset && selectedProfile) {
    setSpeedPreset(undefined)
    if (
      speedPreset.authority === boundary.key &&
      speedPreset.profile === profileRef &&
      speedPreset.model === model
    )
      setSpeedChoice({
        scope: speedScope,
        fastMode: speedPreset.fastMode,
        serviceTier: speedPreset.serviceTier,
      })
  }
  const speed = speedChoice?.scope === speedScope ? speedChoice : undefined
  const canReadModels = open && canReadProfiles && profileRef !== NONE
  const modelsQuery = useQuery({
    queryKey: agentOpsKeys.profileModels(
      activeTenant,
      boundary.epoch,
      profileRef,
    ),
    queryFn: ({ signal }) => agentOpsApi.profileModels(profileRef, { signal }),
    enabled: canReadModels,
    staleTime: 120_000,
    retry: false,
  })
  const catalog =
    canReadModels && !modelsQuery.isError && modelsQuery.data?.state === 'fresh'
      ? modelsQuery.data
      : undefined
  // With no model picked, the session starts on the profile's default, as the engine does.
  const selectedSpeedModel = startModel(
    catalog,
    model.trim() || catalog?.profile_default_model || '',
  )
  const speedUnavailable =
    (speed?.fastMode === true &&
      selectedSpeedModel?.supports_fast_mode !== true) ||
    (speed?.serviceTier &&
      !selectedSpeedModel?.service_tiers?.includes(speed.serviceTier))
  const requiresAgent =
    selectedProfile?.session_work_grant?.role === 'orchestrator'
  const agentReady =
    agentRef === ''
      ? !requiresAgent
      : identities.agents.some((a) => a.identity_ref === agentRef)
  const liveAuthority = useRef({
    key: boundary.key,
    canRunWrite,
    agentRef,
    source,
  })
  // A layout effect, as for the other authority refs: the dispatch guard reads this after an
  // await, so it holds the committed authority before any promise callback can run.
  useLayoutEffect(() => {
    liveAuthority.current = {
      key: boundary.key,
      canRunWrite,
      agentRef,
      source,
    }
  })
  // The server refuses an env_allow that names a variable the profile owns; say so
  // before the 400 rather than after it. The list is the server's WHOLE owned family
  // (providerHomeEnvName), not the current driver's two: the engine refuses another
  // provider's home variable as well, so a Codex operator forwarding CODEX_HOME has to
  // hear it here instead of from an avoidable 400. Ordinary names are untouched.
  const profileEnvConflict =
    source !== NONE && profileOwnedEnvNames(envAllow).length > 0

  const preset = templateId === EDITS_AND_COMMANDS_REF
  const templateLaunch = useTemplateLaunch({
    open,
    tenant: activeTenant,
    selected: templateId === NONE || preset ? undefined : templateId,
    onChange: (id) => setTemplateId(id ?? NONE),
    transport,
    permissionMode,
    effort,
    model,
    workspaceRef: workspaceRef === NONE ? undefined : workspaceRef,
  })
  const previewReady = templateLaunch.ready
  const effectiveTransport = effectiveLaunchTransport(
    transport,
    templateLaunch.transport,
  )
  const readinessQuery = useProfileLaunchReadiness({
    enabled: open && profileRef !== NONE && previewReady,
    profileRef: profileRef === NONE ? null : profileRef,
    transport: effectiveTransport,
    isolation,
    profileState: selectedProfile?.state,
    authSource: selectedProfile?.auth_source,
    updatedAt: selectedProfile?.updated_at,
  })
  const currentReadiness = currentLaunchReadinessObservation(readinessQuery, {
    profileRef,
    transport: effectiveTransport,
    isolation,
  })
  const requestPermission = launchRequestPermission(currentReadiness)

  // The warning describes the mode the session will run in (a template's pins it), as
  // the engine judges it: dontAsk is privileged under a custom template or with no
  // allowlist, and not under the engine's built-in template with its allowlist (Edit
  // files and run commands), which runs those tools without asking and refuses the rest.
  const effectiveMode = (templateLaunch.permissionMode ??
    permissionMode) as PermissionMode
  const restriction = usePermissionRestriction(open)
  const builtinBuild =
    effectiveMode === BUILD_MODE && (preset || templateLaunch.builtinAllowlist)
  const isCriticalMode =
    CRITICAL_PERMISSION_MODES.includes(effectiveMode) && !builtinBuild
  const isClassifiedRw =
    !!selectedWs &&
    selectedWs.dlp_mode !== 'off' &&
    selectedWs.mount_mode !== 'ro' // write_no_delete still writes

  /** The requirement that stops this profile, in the panel's own words. */
  function readinessCause(data: SessionLaunchReadiness): string {
    const check =
      data.checks.find((c) => c.state === data.configuration_state) ??
      data.checks.find(checkHasCause)
    if (!check) return t('readiness.requestBlocked')
    const cause = t(`readiness.code.${check.code}`)
    return check.remediation
      ? `${cause} ${t(`readiness.remediation.${check.remediation}`)}`
      : cause
  }

  const reread = (
    <Button
      type="button"
      variant="link"
      size="sm"
      onClick={() => void readinessQuery.refetch()}
    >
      {t('readiness.reread')}
    </Button>
  )
  // What keeps Start from acting, first missing piece first. It is said beside the
  // button (a disabled button that says nothing is a dead end), and it is
  // the ONLY gate: the button, Enter and the mutation all read this one answer.
  const blocker = ((): {
    reason: string
    action?: ReactNode
    /** Offers the folder as it is now beside the reason and its action (`keepNow`). */
    keep?: boolean
  } | null => {
    if (!canRunWrite) return { reason: t('readiness.noWrite') }
    // The engine's launch check ranks dontAsk under any built-in template with its
    // allowlist as edits and commands (the warning's own rule); otherwise dontAsk is Full.
    if (
      !restriction.allows(
        builtinBuild
          ? PERMISSION_NAME.editsAndCommands
          : permissionNameForMode(effectiveMode),
      )
    )
      return {
        reason: restriction.reason ?? '',
        action: restriction.error ? (
          <QueryErrorState
            error={restriction.error}
            retry={restriction.retry}
          />
        ) : restriction.retry ? (
          <Button
            type="button"
            variant="link"
            onClick={restriction.retry}
            offlineOk
          >
            {t('common:actions.retry')}
          </Button>
        ) : undefined,
      }
    if (!canReadProfiles)
      return { reason: t('create.blocked.profilesForbidden') }
    if (profilesQuery.isError && !profilesQuery.data)
      return {
        reason: t('create.blocked.profilesFailed'),
        action: (
          <Button
            type="button"
            variant="link"
            size="sm"
            onClick={() => void profilesQuery.refetch()}
            offlineOk
          >
            {t('profiles.authentication.retry')}
          </Button>
        ),
      }
    if (
      !profilesQuery.data ||
      (choiceCount === 0 && canSetUpAccount && tools.isLoading)
    )
      return { reason: t('create.blocked.profilesLoading') }
    if (choiceCount === 0)
      return {
        reason: t('create.blocked.noProfile'),
        action: (
          <AppLink
            href="/providers"
            // This dialog lives in the shell, so the router leaves it open over the
            // next page: close it on a plain click; a new-tab click keeps it.
            onClick={(e) => {
              if (e.button === 0 && !(e.metaKey || e.ctrlKey || e.shiftKey))
                onOpenChange(false)
            }}
          >
            {t('create.blocked.openProviders')}
          </AppLink>
        ),
      }
    if (source === NONE) return { reason: t('create.blocked.chooseProfile') }
    if (keyNeedsModel && !model)
      return {
        reason:
          keyModels.length === 0
            ? tStart('start.noTestedModel')
            : tStart('start.chooseModel'),
      }
    if (speedUnavailable)
      return {
        reason: t('create.speedUnavailable'),
        action: (
          <Button
            type="button"
            variant="link"
            size="sm"
            onClick={() => setSpeedChoice(undefined)}
          >
            {t('create.speedDefault')}
          </Button>
        ),
      }
    // A message's files come only from its own folder, with the folder and the worktree
    // locked to it: until the list of folders answers, Start says it is being read.
    if (fromCheckpoint && !selectedWs && canReadWs && wsQuery.isPending)
      return { reason: tSession('conversation.edit.folderReading') }
    // A list that could not be read says nothing of that folder: it says so, with Retry,
    // and the folder as it is now, which needs no list.
    if (fromCheckpoint && !selectedWs && canReadWs && wsQuery.isError)
      return {
        reason: tSession('conversation.edit.folderUnread'),
        keep: true,
        action: (
          <Button
            type="button"
            variant="link"
            size="sm"
            onClick={() => void wsQuery.refetch()}
            offlineOk
          >
            {t('common:actions.retry')}
          </Button>
        ),
      }
    // The list may not hold that folder: archived since, past the list's end, or out of
    // the person's view.
    if (fromCheckpoint && !selectedWs)
      return {
        reason: tSession('conversation.edit.folderUnlisted'),
        keep: true,
      }
    if ((worktree || sourceUrl.trim()) && !selectedWs)
      return { reason: t('create.blocked.worktreeFolder') }
    if (requiresAgent && agentRef === '')
      return { reason: t('create.identity.required') }
    if (!agentReady) return { reason: t('create.blocked.chooseAgent') }
    if (profileEnvConflict) return { reason: t('create.blocked.envConflict') }
    if (!previewReady) return { reason: t('readiness.waitingPreview') }
    if (templateLaunch.refused)
      return { reason: t('create.blocked.templateRefused') }
    // A tool with no account yet was ready in the engine's own answer (readiness); the
    // account Start sets up is checked by the engine at the launch.
    if (toolChoice) return null
    if (currentReadiness)
      return requestPermission === 'permit' || requestPermission === 'uncertain'
        ? null
        : { reason: readinessCause(currentReadiness) }
    const err = readinessQuery.error
    if (isProfileChangedError(err))
      return { reason: t('readiness.conflict'), action: reread }
    if (readinessObservationIsUnusable(err))
      return {
        reason:
          err instanceof ApiError && err.status === 401
            ? t('readiness.unauthenticated')
            : err instanceof ApiError && err.isForbidden
              ? t('readiness.forbidden')
              : err instanceof ApiError && err.isEditionRefusal
                ? err.message
                : t('readiness.notFound'),
      }
    if (readinessQuery.isFetching) return { reason: t('readiness.loading') }
    return { reason: t('create.blocked.readinessFailed'), action: reread }
  })()

  const reset = () => {
    setPrompt('')
    setAdvanced(false)
    setName('')
    setTransport('stream-json')
    setPermissionMode('default')
    setModelPick({ profile: NONE, model: '', effort: '' })
    setSpeedChoice(undefined)
    setWorkspaceRef(NONE)
    setRunOn('')
    setWorktree(false)
    setSourceUrl('')
    setIsolation(DEFAULT_READINESS_ISOLATION)
    setEnvAllow('')
    setTemplateId(NONE)
    setChosenProfile(NONE)
    setAgentRef('')
  }

  const requestBody = (): CreateRunRequest => ({
    // Without a name of its own, the engine titles it from what it was asked first.
    name,
    transport,
    // The built-in Edits and commands template under its own mode is the quick form's Edit
    // files and run commands: sent as the quick launch sends it, the mode unnamed, so the
    // template's applies and both launches ask the engine the same.
    permission_mode:
      (preset || templateLaunch.builtinEdits) && permissionMode === BUILD_MODE
        ? ''
        : permissionMode,
    effort,
    model,
    ...(speed?.fastMode !== undefined ? { fast_mode: speed.fastMode } : {}),
    ...(speed?.serviceTier ? { service_tier: speed.serviceTier } : {}),
    workspace_ref: workspaceRef === NONE ? '' : workspaceRef,
    ...(runOn ? { run_on: runOn } : {}),
    isolation,
    env_allow: envAllow
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean),
    // The blocker requires a folder for any requested worktree. Keep the intent in
    // the body, rather than silently changing it to an ordinary launch.
    ...(worktree
      ? {
          worktree: true,
          // The start of a handoff's work, only when the dialog was opened with one.
          ...(initialWorktreeFrom
            ? { worktree_from: initialWorktreeFrom }
            : {}),
          // The files of a message, only for a fork that asked for them.
          ...(fromCheckpoint ? { from_checkpoint: fromCheckpoint } : {}),
        }
      : {}),
    // The engine works in a worktree named after the item; the launch reads it first.
    ...(sourceUrl.trim() ? { source_url: sourceUrl.trim() } : {}),
    ...(templateId === NONE ? {} : { template_id: templateId }),
    // Only the REFERENCE leaves the browser: the server resolves the homes. A tool with
    // no account yet gets the one Start sets up (create, below).
    ...(profileRef === NONE ? {} : { provider_profile_ref: profileRef }),
  })

  const create = useMutation({
    mutationFn: async ({
      body,
      chose,
      actor,
      tenant,
      boundaryKey,
      attempt,
      message,
    }: {
      body: CreateRunRequest
      /** The Account choice Start was pressed on: an account, or a tool with none yet. */
      chose: string
      actor: string
      tenant: string | null
      boundaryKey: string
      attempt: StepUpAttempt
      message: string
    }): Promise<RunDTO> => {
      const tool = chose.startsWith(TOOL) ? chose.slice(TOOL.length) : ''
      if (
        blocker ||
        chose === NONE ||
        chose !== source ||
        (tool
          ? !!body.provider_profile_ref
          : body.provider_profile_ref !== chose) ||
        actor !== agentRef
      ) {
        throw new Error(blocker?.reason ?? t('create.blocked.chooseProfile'))
      }
      const dispatchGuard = () => {
        attempt.dispatchGuard()
        if (
          liveAuthority.current.key !== boundaryKey ||
          !liveAuthority.current.canRunWrite ||
          liveAuthority.current.agentRef !== actor ||
          liveAuthority.current.source !== chose
        )
          throw new Error(t('profiles.authority.lost'))
      }
      const authority = { tenant, signal: attempt.signal, dispatchGuard }
      // A tool with no account yet gets it as the New session form's Start gets it: the
      // engine's one rule (its own sign-in, or the person's key from Providers).
      const run = tool
        ? {
            ...body,
            provider_profile_ref: (
              await agentOpsApi.resolveProfile(tool, authority)
            ).profile.profile_ref,
          }
        : body
      // The one launch both New session forms use, under this dialog's guard.
      return launchSession({ run, actor, message }, authority)
    },
    retry: false,
    // A start as an agent obtains a token for it, which may ask the person for the
    // administrative step-up: offer the ceremony, and start again after it.
    onError: (err, intent) => {
      if (!intent.attempt.current()) return
      if (err instanceof ApiError && err.isStepUpRequired)
        report(err, () =>
          create.mutate({ ...intent, attempt: captureOwner().begin() }),
        )
    },
    onSuccess: (run, intent) => {
      if (!intent.attempt.current()) return
      void qc.invalidateQueries({ queryKey: agentOpsKeys.all(activeTenant) })
      toast.success(t('create.success'))
      kept.forget()
      reset()
      onOpenChange(false)
      // The conversation in front, as the New session form does.
      if (run?.run_ref)
        void navigate({
          to: '/sessions' as '/',
          search: { session: `run:${run.run_ref}`, pane: 'narrative' } as never,
        })
    },
  })

  // The way out of a message's files: the folder as it is now, with the folder and
  // the worktree free to choose again. Start offers it when it cannot use those
  // files, and so does every refusal of them. It resets the launch, so it is declared
  // after it; the blocker, which the launch reads, only asks for it.
  const keepNow = () => {
    setFromCheckpoint(undefined)
    setWorktree(false)
    create.reset()
  }
  const keepLink = (
    <Button type="button" variant="link" size="sm" onClick={keepNow}>
      {tSession('conversation.edit.keep')}
    </Button>
  )

  // A start from a message's files: what the engine says happened to those files, in the
  // person's words, by code; an engine before the field refuses it as unknown (400).
  // Any other refusal is said as every launch says it.
  // shortcut: reads the engine's message for an unknown field, until the engine gives
  // unknown fields a code. Every 400 carries the same code and no field detail, so only
  // the exact quoted name in its message tells an engine without the field apart.
  const unknownField =
    create.error instanceof ApiError &&
    create.error.status === 400 &&
    create.error.message.includes('"from_checkpoint"')
  const forkRefusal =
    fromCheckpoint && create.error instanceof ApiError
      ? (FORK_REFUSALS.get(create.error.code) ??
        (unknownField ? 'conversation.edit.refused.unsupported' : undefined))
      : undefined
  const failureReason = forkRefusal
    ? tSession(forkRefusal)
    : create.isError
      ? launchFailureMessage(
          create.error,
          t('create.title'),
          (reason) => reason || t('readiness.stoppedSilently'),
        )
      : ''
  const AccessRequestAction = PANEL_EXTENSIONS.accessRequestAction
  const failedRun = create.variables?.body
  const failedProfileRef = failedRun?.provider_profile_ref
  const requestSourceType = failedProfileRef
    ? 'profile'
    : profileRef === NONE
      ? 'tool'
      : 'profile'
  const requestSourceRef =
    failedProfileRef ??
    (profileRef === NONE
      ? (toolChoice ?? selectedProfile?.driver ?? '')
      : profileRef)
  const requestWorkspaceRef = failedRun?.workspace_ref ?? ''

  const onSubmit = (e: FormEvent) => {
    e.preventDefault()
    if (!create.isPending && !blocker)
      create.mutate({
        body: requestBody(),
        chose: source,
        actor: agentRef,
        tenant: activeTenant,
        boundaryKey: boundary.key,
        attempt: captureOwner().begin(),
        message: prompt,
      })
  }

  // An orchestration profile needs an agent identity, so the choice comes forward; and a
  // non-default identity never hides behind a closed Advanced options.
  const identityUpFront = requiresAgent || (agentRef !== '' && !advanced)
  const identityFields = (
    <LaunchIdentityFields
      value={agentRef}
      onChange={setAgentRef}
      identities={identities}
      pending={create.isPending}
    />
  )

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (create.isPending ? undefined : onOpenChange(o))}
    >
      {/* ONE SCROLL OWNER, AND IT IS THIS DIALOG'S. DialogContent is fixed and
          centred with no height bound (components/ui/dialog.tsx), so a fully
          expanded New session form grew past the viewport with no scrolling
          ancestor and the footer sat below the fold — unreachable by pointer,
          which is how the keyboard path came to be the only way to submit. The
          bound lives here rather than on the shared primitive: 99 files consume
          DialogContent, and a height rule applied to all of them is a redesign,
          not this repair. Header and footer stay pinned so Cancel, Close and
          Start are always on screen; only the field region scrolls. */}
      <DialogContent
        className="flex max-h-[calc(100dvh-2rem)] max-w-lg flex-col overflow-hidden"
        onCloseAutoFocus={onCloseAutoFocus}
        // The first message is what this dialog asks for: start there.
        onOpenAutoFocus={(event) => {
          event.preventDefault()
          document.getElementById(promptId)?.focus()
        }}
      >
        <DialogHeader>
          <DialogTitle>
            {/* The chosen tool, never a fixed one (acceptance: a Grok profile read "New
                Claude Code session"). */}
            {selectedProfile || toolChoice
              ? t('create.titleTool', {
                  tool: toolName(selectedProfile?.driver ?? toolChoice!),
                })
              : t('create.title')}
          </DialogTitle>
          <DialogDescription>{t('create.description')}</DialogDescription>
        </DialogHeader>

        <form
          onSubmit={onSubmit}
          className="flex min-h-0 flex-1 flex-col gap-3"
        >
          {/* min-h-0 lets this shrink inside the flex column; the negative margin
              with matching padding keeps focus rings from clipping at the edge. */}
          <div className="-mx-1 flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-1">
            {canReadProfiles && (
              <Field
                label={t('create.profile')}
                description={
                  toolChoice ? t('create.firstStartHint') : undefined
                }
              >
                {/* Only a profile of this list, or a ready tool with no account yet, is
                    a choice. Radix bubbles '' through its hidden native select when the
                    value moves to the preselected profile before that option is
                    mounted, and taking it would undo the preselection. */}
                <Select
                  value={source}
                  // The tools with no account yet are listed once the list opens.
                  onOpenChange={(o) => {
                    if (o) setListOpened(true)
                  }}
                  onValueChange={(v) => {
                    if (
                      profiles.some((p) => p.profile_ref === v) ||
                      toolChoices.some((tool) => TOOL + tool === v)
                    )
                      setChosenProfile(v)
                  }}
                >
                  <SelectTrigger aria-label={t('create.profile')}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent className="max-w-[var(--radix-select-content-available-width)]">
                    <SelectItem value={NONE} disabled>
                      {t('create.profileNone')}
                    </SelectItem>
                    {profiles.map((p) => (
                      <SelectItem
                        key={p.profile_ref}
                        className="h-auto min-h-8 whitespace-normal"
                        value={p.profile_ref}
                        aria-description={p.profile_ref}
                        title={p.profile_ref}
                      >
                        <ProviderAccent accent={p.accent} />
                        {profileName(p) ?? p.profile_ref} · {toolName(p.driver)}
                        {!p.operable && ` — ${t('create.profileNotOperable')}`}
                        <AccountUsage
                          usage={usageOf(p.profile_ref)}
                          className="ms-2"
                        />
                      </SelectItem>
                    ))}
                    {toolChoices.map((tool) => {
                      const key = boundKey(tool)?.record
                      return (
                        <SelectItem
                          key={TOOL + tool}
                          className="h-auto min-h-8 whitespace-normal"
                          value={TOOL + tool}
                        >
                          {key
                            ? t('create.toolOnKey', {
                                key: key.display_name || key.kind,
                                tool: toolName(tool),
                              })
                            : t('create.toolOwnLogin', {
                                tool: toolName(tool),
                              })}
                        </SelectItem>
                      )
                    })}
                  </SelectContent>
                </Select>
                {/* An account at its limit is said before Start, with when it resets. */}
                <AtLimit usage={usageOf(profileRef)} className="mt-1 block" />
              </Field>
            )}

            {RUN_ON_EXTENSION ? (
              <RUN_ON_EXTENSION
                value={runOn}
                onChange={setRunOn}
                pending={create.isPending}
              />
            ) : null}

            <LaunchSpeedFields
              driver={selectedProfile?.driver ?? toolChoice ?? ''}
              model={
                selectedProfile?.provider_record_ref || toolChoice
                  ? undefined
                  : selectedSpeedModel
              }
              fastMode={speed?.fastMode}
              serviceTier={speed?.serviceTier}
              onFastMode={(fastMode) =>
                setSpeedChoice({ ...speed, scope: speedScope, fastMode })
              }
              onServiceTier={(serviceTier) =>
                setSpeedChoice({ ...speed, scope: speedScope, serviceTier })
              }
            />
            {canReadModels &&
            (modelsQuery.isError || modelsQuery.data?.state === 'failed') ? (
              <p role="status" className="text-caption text-text-2">
                {t('create.speedLoadFailed')}
              </p>
            ) : null}
            <Field label={t('create.prompt')} htmlFor={promptId}>
              <Textarea
                kept={kept.field('prompt')}
                id={promptId}
                value={prompt}
                onChange={(e) => setPrompt(e.target.value)}
                placeholder={t('create.promptPlaceholder')}
                rows={3}
              />
            </Field>

            <LaunchPreflight />
            {identityUpFront && identityFields}

            {/* A tool on the person's key: the models its last connection test listed,
                as the New session form offers them. */}
            {toolKey ? (
              <Field
                label={tStart('start.model')}
                description={tStart('start.modelChoice')}
              >
                <Select
                  disabled={keyNeedsModel && keyModels.length === 0}
                  // Always controlled: '' shows the placeholder, so a forgotten pick is gone.
                  value={model || (keyNeedsModel ? '' : NONE)}
                  onValueChange={(v) =>
                    setModelPick({
                      profile: source,
                      model: v === NONE ? '' : v,
                      // An effort is a level of a model: no model known, no effort kept.
                      effort: v === NONE && !keyDefault ? '' : effort,
                    })
                  }
                >
                  <SelectTrigger aria-label={tStart('start.model')}>
                    <SelectValue placeholder={tStart('start.model')} />
                  </SelectTrigger>
                  <SelectContent>
                    {keyNeedsModel ? null : (
                      <SelectItem value={NONE}>
                        {keyDefault
                          ? tStart('start.providerDefault', {
                              model: keyDefault,
                            })
                          : tStart('start.nativeDefault', {
                              tool: toolName(toolChoice!),
                            })}
                      </SelectItem>
                    )}
                    {keyModels.map((m) => (
                      <SelectItem key={m} value={m}>
                        {m}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
            ) : null}
            {/* THE MOST COMMON LAUNCH CHOICE, IN FRONT: no Advanced step to reach it. */}
            <ModelEffortFields
              profileRef={profileRef === NONE ? '' : profileRef}
              driver={selectedProfile?.driver ?? toolChoice ?? ''}
              model={model}
              effort={effort}
              onChange={(next) => setModelPick({ profile: source, ...next })}
              enabled={open}
              fallbackModel={keyDefault}
              withModel={!toolKey}
            />

            <div>
              <Button
                type="button"
                variant="link"
                aria-expanded={advanced}
                aria-controls={advanced ? advancedId : undefined}
                onClick={() => setAdvanced((v) => !v)}
              >
                {t('create.advanced')}
              </Button>
            </div>

            {advanced && (
              <div id={advancedId} className="flex flex-col gap-3">
                {!identityUpFront && identityFields}
                <Field label={t('create.name')}>
                  <Input
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    placeholder={t('create.namePlaceholder')}
                  />
                </Field>

                <div className="grid grid-cols-2 gap-3">
                  <Field label={t('create.transport')}>
                    <Select
                      value={transport}
                      onValueChange={(v) => setTransport(v as Transport)}
                    >
                      <SelectTrigger aria-label={t('create.transport')}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="stream-json">
                          {t('transport.stream-json')}
                        </SelectItem>
                        <SelectItem value="remote-control">
                          {t('transport.remote-control')}
                        </SelectItem>
                      </SelectContent>
                    </Select>
                  </Field>

                  <Field
                    label={t('create.permissionMode')}
                    description={restriction.reason}
                  >
                    <Select
                      value={preset ? EDITS_AND_COMMANDS_REF : permissionMode}
                      onValueChange={(v) => {
                        if (v === EDITS_AND_COMMANDS_REF) {
                          setTemplateId(EDITS_AND_COMMANDS_REF)
                          setPermissionMode(BUILD_MODE)
                          return
                        }
                        if (preset) setTemplateId(NONE)
                        setPermissionMode(v as PermissionMode)
                      }}
                    >
                      <SelectTrigger aria-label={t('create.permissionMode')}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem
                          value={EDITS_AND_COMMANDS_REF}
                          disabled={
                            !restriction.allows(
                              PERMISSION_NAME.editsAndCommands,
                            )
                          }
                        >
                          {t('firstHour:permission.editsAndCommands')}
                        </SelectItem>
                        {PERMISSION_MODES.map((m) => (
                          <SelectItem
                            key={m}
                            value={m}
                            disabled={
                              !restriction.allows(permissionNameForMode(m))
                            }
                            title={
                              !restriction.allows(permissionNameForMode(m))
                                ? restriction.reason
                                : undefined
                            }
                          >
                            {t(`permissionMode.${m}`)}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </Field>
                </div>

                <Field
                  label={t('create.workspace')}
                  description={
                    fromCheckpoint
                      ? tSession('conversation.edit.folderLocked')
                      : undefined
                  }
                >
                  <Select
                    value={workspaceRef}
                    // The files of a message come only from its own folder.
                    disabled={!!fromCheckpoint}
                    onValueChange={(value) => {
                      // Only an offered folder: Radix sends '' when the value moves to one
                      // whose option is not mounted yet.
                      if (
                        onMachine ||
                        (value !== NONE &&
                          !workspaces.some((w) => w.workspace_ref === value))
                      )
                        return
                      setWorkspaceRef(value)
                      if (value === NONE) setSourceUrl('')
                      if (value === NONE && !initialWorktreeFrom)
                        setWorktree(false)
                    }}
                  >
                    <SelectTrigger aria-label={t('create.workspace')}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value={NONE}>
                        {onMachine
                          ? tStart('start.folderNew')
                          : t('create.workspaceNone')}
                      </SelectItem>
                      {(onMachine ? [] : workspaces).map((w) => (
                        <SelectItem
                          key={w.workspace_ref}
                          value={w.workspace_ref}
                        >
                          {workspaceLabels.get(w.workspace_ref)} (
                          {t(`workspaces.mount.${w.mount_mode}`, {
                            defaultValue: w.mount_mode,
                          })}
                          )
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </Field>

                {(workspaceRef !== NONE ||
                  worktree ||
                  (initialWorktreeFrom && !onMachine)) && (
                  <div className="flex items-start gap-3">
                    <Checkbox
                      id="create-worktree"
                      checked={worktree}
                      // The files of a message come only in a worktree.
                      disabled={!!fromCheckpoint}
                      onCheckedChange={(checked) =>
                        setWorktree(checked === true)
                      }
                      aria-describedby={
                        fromCheckpoint
                          ? 'create-worktree-hint create-worktree-locked'
                          : 'create-worktree-hint'
                      }
                    />
                    <div className="flex flex-col gap-1">
                      <label htmlFor="create-worktree" className="text-body">
                        {t('create.worktree')}
                      </label>
                      <p
                        id="create-worktree-hint"
                        className="text-caption text-muted-foreground"
                      >
                        {t('create.worktreeHint')}
                      </p>
                      {fromCheckpoint ? (
                        <p
                          id="create-worktree-locked"
                          className="text-caption text-muted-foreground"
                        >
                          {tSession('conversation.edit.locked')}
                        </p>
                      ) : null}
                      {initialWorktreeFrom && worktree ? (
                        <p
                          data-testid="create-worktree-from"
                          className="text-caption text-muted-foreground"
                        >
                          {t('create.worktreeFrom')}{' '}
                          <span className="break-all font-mono text-foreground">
                            {initialWorktreeFrom}
                          </span>
                        </p>
                      ) : null}
                    </div>
                  </div>
                )}

                {workspaceRef !== NONE && (
                  <Field
                    label={t('create.sourceUrl')}
                    htmlFor={sourceUrlId}
                    description={t('create.sourceUrlHint')}
                  >
                    <Input
                      id={sourceUrlId}
                      type="url"
                      inputMode="url"
                      value={sourceUrl}
                      onChange={(e) => setSourceUrl(e.target.value)}
                      placeholder={t('create.sourceUrlPlaceholder')}
                      autoComplete="off"
                      spellCheck={false}
                    />
                  </Field>
                )}

                {templateLaunch.fields}

                <Field
                  label={t('create.envAllow')}
                  description={t('create.envAllowHint')}
                >
                  <Input
                    value={envAllow}
                    onChange={(e) => setEnvAllow(e.target.value)}
                    placeholder={t('create.envAllowPlaceholder')}
                    mono
                  />
                </Field>
                {profileEnvConflict && (
                  <div className="flex items-start gap-2 rounded-md border border-danger-line bg-danger-soft px-2.5 py-2 text-caption text-danger">
                    <AlertTriangle className="mt-0.5 size-3.5 shrink-0" />
                    <span>{t('create.profileEnvConflict')}</span>
                  </div>
                )}

                <Field
                  label={t('create.isolation')}
                  description={
                    isolation === 'container'
                      ? t('create.isolationContainerHint')
                      : undefined
                  }
                >
                  <Select
                    value={isolation}
                    onValueChange={(v) =>
                      setIsolation(v as LaunchReadinessIsolation)
                    }
                  >
                    <SelectTrigger aria-label={t('create.isolation')}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="native">
                        {t('isolation.native')}
                      </SelectItem>
                      <SelectItem value="container">
                        {t('isolation.container')}
                      </SelectItem>
                    </SelectContent>
                  </Select>
                </Field>

                {/* The chosen profile's requirements in full; what stops the launch is
                    also said beside Start. */}
                {selectedProfile && (
                  <p className="font-mono text-caption text-muted-foreground">
                    {selectedProfile.profile_ref} ·{' '}
                    {selectedProfile.environment_ref}
                  </p>
                )}
                {profileRef !== NONE && previewReady && (
                  <LaunchReadinessPanel
                    query={readinessQuery}
                    profileRef={profileRef}
                    transport={effectiveTransport}
                    isolation={isolation}
                    compact
                  />
                )}
                {requestPermission === 'permit' && currentReadiness && (
                  <p className="text-caption text-muted-foreground">
                    {t('readiness.requestHintReady')}
                  </p>
                )}
              </div>
            )}

            {requestPermission === 'uncertain' && currentReadiness && (
              <p className="text-caption text-muted-foreground">
                {t('readiness.requestHintUnknown')}
              </p>
            )}

            {(isCriticalMode || isClassifiedRw) && (
              <div className="flex items-start gap-2 rounded-md border border-warning-line bg-warning-soft px-2.5 py-2 text-caption text-warning">
                <AlertTriangle className="mt-0.5 size-3.5 shrink-0" />
                <span>
                  {isCriticalMode
                    ? t('create.criticalWarning')
                    : t('create.classifiedWarning')}
                </span>
              </div>
            )}

            {create.isError && isSignInRequired(create.error) ? (
              // No account of their own signed in to run on: the single state, one button.
              <SignInFirst
                onGo={() => onOpenChange(false)}
                orAsk={!canSetUpAccount}
              />
            ) : (
              create.isError && (
                <div
                  className="flex items-start gap-2 rounded-md border border-danger-line bg-danger-soft px-2.5 py-2 text-caption text-danger"
                  role="alert"
                >
                  <AlertTriangle className="mt-0.5 size-3.5 shrink-0" />
                  <div className="min-w-0">
                    <p>
                      {stoppedAtStartReason(create.error) !== null
                        ? t('readiness.stoppedAtStart')
                        : t('readiness.failedInline')}
                    </p>
                    <p className="mt-0.5 break-words">{failureReason}</p>
                    {AccessRequestAction &&
                      failureReason.includes('request access') &&
                      requestSourceRef && (
                        <AccessRequestAction
                          key={`${requestSourceType}:${requestSourceRef}:${requestWorkspaceRef}`}
                          sourceType={requestSourceType}
                          sourceRef={requestSourceRef}
                          workspaceRef={requestWorkspaceRef}
                        />
                      )}
                    {forkRefusal ? (
                      <Button
                        type="button"
                        variant="secondary"
                        size="sm"
                        className="mt-2"
                        onClick={keepNow}
                      >
                        {tSession('conversation.edit.keep')}
                      </Button>
                    ) : null}
                    {isProfileChangedError(create.error) && (
                      <Button
                        type="button"
                        variant="secondary"
                        size="sm"
                        className="mt-2"
                        onClick={() => void readinessQuery.refetch()}
                      >
                        {t('readiness.reread')}
                      </Button>
                    )}
                  </div>
                </div>
              )
            )}
          </div>

          <DialogFooter className="sm:flex-wrap">
            <Button
              type="button"
              variant="secondary"
              onClick={() => onOpenChange(false)}
              disabled={create.isPending}
              offlineOk
            >
              {t('browser.cancel')}
            </Button>
            {/* DisabledReason checks its text even while Start can act, when it
                renders none; the label stands in then. */}
            <DisabledReason
              disabled={!!blocker}
              reason={blocker?.reason ?? t('create.submit')}
              action={
                blocker?.keep ? (
                  <>
                    {blocker.action} {keepLink}
                  </>
                ) : (
                  blocker?.action
                )
              }
              mode="native"
              // Start stays beside Cancel; the reason takes a line of its own.
              className="contents [&>[data-slot=disabled-reason-text]]:basis-full [&>[data-slot=disabled-reason-text]]:justify-end"
            >
              <Button
                type="submit"
                variant="primary"
                disabled={create.isPending}
              >
                {create.isPending && <Spinner className="size-3.5" />}
                {create.isPending ? t('create.submitting') : t('create.submit')}
              </Button>
            </DisabledReason>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
