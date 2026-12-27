// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  firstHourKeys,
  installLatest,
  signInApi,
  statusSegment,
  type SignInTool,
} from '@/features/first-hour/api'
import { agentToolsKeys } from '@/features/agent-tools/api'
import { useProfileList } from '@/features/agent-tools/use-profiles'
import { useSpend } from '@/features/agent-tools/use-spend'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import {
  engineTool,
  sessionTools,
  toolName,
  vendorColor,
  type EngineTool,
} from '@/lib/api/sessions/engine-tools'
import { useViewAccess } from '@/features/navigation/authorization'
import { viewById } from '@/features/navigation/model'
import { useNewSessionDialog } from '@/features/first-hour/new-session-store'
import { useQuery } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import {
  KeyRound,
  MoreHorizontal,
  PlugZap,
  Plus,
  RefreshCw,
  Trash2,
} from 'lucide-react'
import { useId, useRef, useState, type ReactNode } from 'react'
import { useUrlState } from '@/lib/hooks/use-url-state'
import { moduleEnabled, useModulesStore } from '@/stores/modules'
import { useTranslation } from 'react-i18next'
import { DataTable, type TableColumn } from '@/components/data/data-table'
import { Badge } from '@/components/ui/badge'
import { Tag } from '@/components/ui/tag'
import { MonoMark } from '@/components/ui/mono-mark'
import { Button } from '@/components/ui/button'
import { Notice } from '@/components/ui/notice'
import { withInlineCommands } from '@/components/ui/inline-commands'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Field, FieldError } from '@/components/ui/field'
import { EmptyState } from '@/components/ui/empty-state'
import { ForbiddenState } from '@/components/ui/error-state'
import { Spinner } from '@/components/ui/spinner'
import { ListTruncationBadge } from '@/features/_intel'
import {
  useLicensedCapability,
  useListedAtEdition,
} from '@/features/console/commercial-edition'
import { useAuth } from '@/lib/auth/context'
import { consoleReturnPath } from '@/lib/auth/return-path'
import { formatDateTime, formatMicroUsd } from '@/lib/format'
import { useIsPhone } from '@/lib/hooks/use-is-phone'
import {
  failureText,
  usePrivilegedMutation,
} from '@/lib/hooks/use-privileged-mutation'
import { cn } from '@/lib/utils'
import { providerKeys, providersApi } from './api'
import { useProviderBoundary } from './auth-boundary'
import { ProviderCreateDialog } from './provider-create-dialog'
import { ProviderBindDialog } from './provider-bind-dialog'
import { ProviderRotateDialog } from './provider-rotate-dialog'
import { PROVIDER_KINDS } from './kinds'
import { EDITION_SLOTS } from '@/features/edition-slots'
import type { ProbeState, ProviderKind, ProviderRecordDTO } from './types'
import { StoredRestrictionNotice } from '@/features/restrictions/stored-restriction-notice'
import './i18n'

/**
 * ApiKeys — the API keys on the Providers page (`/providers`, beside AI tools): where a
 * new operator lands when they ask "where do I put my API key".
 *
 * Before it there was no answer: the console had provider PROFILES (which home
 * directory an official CLI runs under) and the server had environment variables, and
 * nothing in between that an operator could name, test or revoke.
 *
 * Three rules this list holds itself to, each of them a measured complaint:
 *  1. The empty state names the next action.
 *  2. A registered provider is NEVER shown as working. Registering is not evidence;
 *     only a connection test is, and an untested one says so in its own column.
 *  3. Nothing ends in a form. Creating offers the test; a tested provider offers
 *     the binding that actually launches something.
 *
 * The list is remounted on the authority boundary: nothing read or half-done under
 * one operator survives into the next.
 */
/** The API keys list. `adding` opens its add form from outside the list, as AI tools'
 * header action does; closing the form reports back through `onAddingChange`. */
export function ApiKeys({
  adding = false,
  onAddingChange,
}: {
  adding?: boolean
  onAddingChange?: (open: boolean) => void
} = {}) {
  const boundary = useProviderBoundary()
  return (
    <Inner key={boundary.key} adding={adding} onAddingChange={onAddingChange} />
  )
}

/** The session tools that run on a key of this kind, as the engine's tool table binds them. */
function toolsOnKind(kind: string): EngineTool[] {
  return sessionTools()
    .map(engineTool)
    .filter(
      (tool): tool is EngineTool =>
        !!tool && tool.bindings.some((b) => b.kind === kind),
    )
}

/** An Ollama that answers with no model downloaded: no session can start on it yet. */
function hasNoModel(record: ProviderRecordDTO) {
  return (
    record.kind === 'ollama' &&
    record.probe_state === 'ok' &&
    !record.models?.length
  )
}

function probeHintKey(record: ProviderRecordDTO) {
  if (hasNoModel(record)) return 'probe.local.noModelHint'
  const state = ['ok', 'refused', 'unreachable'].includes(
    record.probe_state ?? '',
  )
    ? record.probe_state
    : 'never'
  return `probe.${record.kind === 'ollama' ? 'local.' : ''}${state}Hint`
}

const SERVICE_VENDOR_MARKS: Readonly<Record<string, string>> = {
  deepseek: 'deepseek',
  'deepseek-anthropic': 'deepseek',
  zai: 'zai',
  'zai-anthropic': 'zai',
  'kimi-code': 'moonshot',
  moonshot: 'moonshot',
  'moonshot-anthropic': 'moonshot',
  mistral: 'mistral',
  'opencode-zen': 'opencode',
  'opencode-go': 'opencode',
  vllm: 'vllm',
  llamacpp: 'llamacpp',
  lmstudio: 'lmstudio',
}

/** A key's mark: the mark of the vendor whose preset or kind it is, else the initials of its
 * name on that vendor's color; a kind with no vendor tool keeps the neutral square. */
function ProviderMark({ record }: { record: ProviderRecordDTO }) {
  const vendor =
    (record.service ? SERVICE_VENDOR_MARKS[record.service] : undefined) ??
    record.kind
  return (
    <MonoMark
      name={record.display_name || record.kind}
      vendor={vendor}
      color={vendorColor(vendor)}
      size="sm"
      data-testid="provider-mark"
    />
  )
}

/** The provider `?add=<kind>` asks for: the setup wizard's "Add an API key" or "Add a
 * local model" opens the form on that provider; anything else opens nothing. */
function addFromURL(want: string | undefined): ProviderKind | undefined {
  return PROVIDER_KINDS.find((k) => k === want)
}

/** Where the wizard's "Add an API key" came from (`?returnTo=`, a console page on this
 * origin only): the person goes back there once the new key passes its test; a refused key
 * keeps them here, where it is fixed. */
function returnFromURL(want: string | undefined): string | null {
  return consoleReturnPath(want ?? null, window.location.origin)
}

/** The engine's latest "downloaded …" line of a tool job: how far the download is. The
 * job's other lines (URLs, digests, paths) stay in AI tools. */
function downloadLine(progress: string | undefined): string | null {
  const lines = (progress ?? '').split('\n').map((line) => line.trim())
  return lines.filter((line) => line.startsWith('downloaded ')).at(-1) ?? null
}

/** The tool a newly added key prepares for the first session, as its kind's hint names it:
 * a Gemini key prepares Antigravity, Google's tool (Gemini CLI stays installable from AI tools). */
const SESSION_TOOL: Partial<Record<ProviderKind, SignInTool>> = {
  anthropic: 'claude',
  openai: 'codex',
  gemini: 'antigravity',
  ollama: 'opencode',
}

function Inner({
  adding,
  onAddingChange,
}: {
  adding: boolean
  onAddingChange?: (open: boolean) => void
}) {
  const { t, i18n } = useTranslation(['providers', 'errors'])
  const navigate = useNavigate()
  const { activeTenant, can } = useAuth()
  const { navigable } = useViewAccess()
  const aiAccessView = viewById('group-access')
  const aiAccess =
    aiAccessView && navigable(aiAccessView) ? aiAccessView : undefined
  // The page is the edition's, and only its module being off keeps it closed: below that
  // edition no switch opens it, so none is named.
  const editionHolds = useListedAtEdition()
  const modulesOff = useModulesStore((s) => s.off)
  const aiAccessOff =
    !!aiAccessView &&
    editionHolds(aiAccessView) &&
    !moduleEnabled(modulesOff, aiAccessView.permission, aiAccessView.id)
  const phone = useIsPhone()
  const boundary = useProviderBoundary()
  const canRead = can('sessions:provider:read')
  const canWrite = can('sessions:provider:write')
  const canAdmin = can('sessions:provider:admin')
  // Below Olivares AI Engineer a provider key with no owner is used by administrators only:
  // a person who does not administer keys is told why it is not offered, and what to do.
  const { canAuthor: sharesKeys, licenseStatus } =
    useLicensedCapability('engineer')
  // Sharing an organization key is the edition's (Engineer): a console without it shares nothing.
  const shareAction = (EDITION_SLOTS.useProviderShareAction ?? noShareAction)()

  const addReasonId = useId()
  const headingId = useId()
  // The wizard's hand-off lives in the address, so a second link to this page while it is
  // mounted opens the form again and a reload keeps it. Closing the form clears `add`.
  const [urlParams, patchUrl] = useUrlState(['add', 'returnTo'])
  const addKind = addFromURL(urlParams.add)
  const returnTo = returnFromURL(urlParams.returnTo)
  // The provider this page just created, whose first test decides the return.
  const created = useRef<string | null>(null)
  const [ownOpen, setOwnOpen] = useState(!!addKind)
  const createOpen = ownOpen || adding
  const setCreateOpen = (open: boolean) => {
    setOwnOpen(open)
    onAddingChange?.(open)
  }
  // The form starts over on the provider a new link names; leaving the address also resets it,
  // so Back cannot retain a typed credential. Closing keeps its exit and focus return.
  const [seenAdd, setSeenAdd] = useState(addKind)
  const [dialogKind, setDialogKind] = useState(addKind)
  if (addKind !== seenAdd) {
    setSeenAdd(addKind)
    setDialogKind(addKind)
    setOwnOpen(!!addKind)
  }
  const onCreateOpenChange = (open: boolean) => {
    setCreateOpen(open)
    if (!open && addKind) patchUrl({ add: undefined })
  }
  const [binding, setBinding] = useState<ProviderRecordDTO | null>(null)
  const [rotating, setRotating] = useState<ProviderRecordDTO | null>(null)
  const [revoking, setRevoking] = useState<ProviderRecordDTO | null>(null)
  const [testing, setTesting] = useState<string | null>(null)
  const [editingDefault, setEditingDefault] =
    useState<ProviderRecordDTO | null>(null)
  const [defaultModel, setDefaultModel] = useState('')
  // The refusal of the default-model or revoke dialog: the open dialog hides the
  // toast from screen readers, so the dialog says it (one is open at a time).
  const [dialogError, setDialogError] = useState<string>()
  const [preparing, setPreparing] = useState<SignInTool | null>(null)
  // The engine's latest line about the download a preparation is waiting for.
  const [download, setDownload] = useState<string | null>(null)
  const canPrepare = can('system:admin') && can('sessions:profile:write')
  // The tenant travels in the variables, captured at the click (react-query
  // gives a paused mutation the newest render's closure); the hook also refuses
  // a resume across tenants.
  const prepare = usePrivilegedMutation<
    { driver: SignInTool; tenant: string | null },
    void
  >({
    stepUpAction: 'providers',
    mutationFn: async ({ driver, tenant }, authority) => {
      const status = await signInApi.status(
        driver,
        tenant,
        undefined,
        undefined,
        authority,
      )
      authority.dispatchGuard()
      if (!status.installed) {
        let job
        try {
          job = await installLatest(driver, authority, (polled) =>
            setDownload(
              polled.state === 'running' ? downloadLine(polled.progress) : null,
            ),
          )
        } finally {
          // A failed or finished install leaves no download for the next run (Retry).
          setDownload(null)
        }
        authority.dispatchGuard()
        if (job.state !== 'succeeded')
          throw new Error(
            job.error || t('prepare.incomplete', { state: job.state }),
          )
      }
      // The engine's existing rule owns the choice and creates/reuses private homes.
      await agentOpsApi.resolveProfile(driver, { tenant, ...authority })
    },
    invalidateKeys: () => [
      firstHourKeys.all(activeTenant),
      agentToolsKeys.all,
      agentOpsKeys.profiles(activeTenant, boundary.epoch),
      [
        ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
        statusSegment(false),
      ],
      [
        ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
        statusSegment(true),
      ],
    ],
    successMessage: t('prepare.ready'),
    onDone: () => {
      if (returnTo)
        void navigate({ to: returnTo.split(/[?#]/)[0] as '/', href: returnTo })
    },
  })

  const listQ = useQuery({
    queryKey: providerKeys.list(activeTenant, boundary.epoch),
    queryFn: ({ signal }) => providersApi.list(undefined, { signal }),
    enabled: canRead,
  })
  // Which profiles run on each key: the profile list AI tools reads, for whoever
  // may read the accounts (without that tier there is no column). «None» says only that
  // no account is set to the key: while the read is out, or when it failed or was cut, a
  // cell claims nothing and a line under the table says why.
  const accountsRead = canRead && can('sessions:account:read')
  const profiles = useProfileList(accountsRead)
  const fullAnswer = profiles.isSuccess && !profiles.data.truncated
  const usersOf = (ref: string) =>
    [...(profiles.data?.accounts ?? []), ...(profiles.data?.disabled ?? [])]
      .filter((a) => a.provider_record_ref === ref)
      .map((a) => a.name)
  const usersLine = (ref: string) =>
    usersOf(ref).join(', ') || (fullAnswer ? t('columns.usedByNone') : '')
  const usersNote = profiles.isError
    ? 'columns.usedByUnread'
    : profiles.data?.truncated
      ? 'columns.usedByPartial'
      : null

  // What each key spent in 30 days: one read by key, told only where the Usage place opens
  // for the person. A key no session used says so; a cost no run reported is not 0.
  const spend = useSpend('key')
  const spendLine = (ref: string): string => {
    const s = spend.of(ref)
    if (!s) return ''
    if (s.runs === 0) return t(s.own ? 'spend.ownNone' : 'spend.none')
    if (s.microUsd === null) return t('spend.notReported')
    return formatMicroUsd(s.microUsd, { locale: i18n.language })
  }

  const test = usePrivilegedMutation<string, ProviderRecordDTO>({
    mutationFn: (ref) => providersApi.test(ref),
    // The test's verdict decides whether a tool can start on the key (first hour).
    invalidateKeys: () => [
      providerKeys.list(activeTenant, boundary.epoch),
      firstHourKeys.all(activeTenant),
    ],
    // ⛔ THE DIALOGS ARE NOT WRAPPED IN RequireAssurance, and that is deliberate.
    // That wrapper renders the ceremony IN PLACE of its children, so wrapping a
    // dialog would paint a step-up panel on the page whenever the session is below
    // AAL3 — with the dialog closed and nothing asked for. It is the right tool for
    // an always-visible inline form (the onboarding wizard uses it that way); for a
    // dialog, usePrivilegedMutation raises the demand AT DISPATCH, which is the
    // pattern the profile plane beside this one already uses.
    stepUpAction: 'providers',
    // The toast reports the VERDICT, not "the request worked". A probe that reached
    // the provider and was refused is a successful test with a negative answer, and
    // telling the operator "tested" without the answer is the report this screen exists
    // to remove. Only an accepted credential is good news: refused and unreachable
    // are warnings, never a green check beside "Rotate it".
    successMessage: (record) =>
      [t(probeHintKey(record)), probeCause(record)].filter(Boolean).join(' '),
    successIntent: (record) =>
      record.probe_state === 'ok' && !hasNoModel(record)
        ? 'success'
        : 'warning',
    onDone: (tested, ref) => {
      setTesting(null)
      if (ref !== created.current || tested.probe_state !== 'ok') return
      // Nothing is ready without a model; the next test of this row goes on from here.
      if (hasNoModel(tested)) return
      const driver = SESSION_TOOL[tested.kind]
      if (driver && canPrepare) {
        if (prepare.isPending || prepare.stepUpRequest) return
        setPreparing(driver)
        prepare.mutate({ driver, tenant: activeTenant })
      } else if (returnTo) {
        void navigate({ to: returnTo.split(/[?#]/)[0] as '/', href: returnTo })
      }
    },
    onError: () => {
      setTesting(null)
      // Not handled here: an authorization or assurance failure is reported by the
      // hook itself, and suppressing it would hide the only thing worth saying.
      return false
    },
  })

  const revoke = usePrivilegedMutation<string, ProviderRecordDTO>({
    mutationFn: (ref) => providersApi.revoke(ref),
    invalidateKeys: () => [
      providerKeys.list(activeTenant, boundary.epoch),
      // What a tool can start on may change with the keys (the first-hour readiness).
      firstHourKeys.all(activeTenant),
    ],
    stepUpAction: 'providers',
    successMessage: (record) =>
      t(record.kind === 'ollama' ? 'revoke.localSuccess' : 'revoke.success'),
    onDone: () => setRevoking(null),
    onError: (err) => {
      setDialogError(failureText(err) ?? t('errors:generic'))
      return true
    },
  })

  const changeState = usePrivilegedMutation<
    { ref: string; state: 'active' | 'disabled' },
    ProviderRecordDTO
  >({
    mutationFn: ({ ref, state }) => providersApi.patch(ref, { state }),
    invalidateKeys: () => [
      providerKeys.list(activeTenant, boundary.epoch),
      firstHourKeys.all(activeTenant),
    ],
    stepUpAction: 'providers',
    successMessage: (record) => t(`stateChange.${record.state}`),
  })

  const saveDefault = usePrivilegedMutation<
    { ref: string; model: string },
    ProviderRecordDTO
  >({
    stepUpAction: 'providers',
    mutationFn: ({ ref, model }) =>
      providersApi.patch(ref, { default_model: model }),
    invalidateKeys: () => [
      providerKeys.list(activeTenant, boundary.epoch),
      firstHourKeys.all(activeTenant),
    ],
    successMessage: t('defaultModel.success'),
    onDone: () => setEditingDefault(null),
    onError: (err) => {
      setDialogError(failureText(err) ?? t('errors:generic'))
      return true
    },
  })

  const [dismissedSharedKey, setDismissedSharedKey] = useState<string>('')
  // Assigning a shared key to a department is Business's; Engineer stops sharing it.
  const { canAuthor: assignsKeys } = useLicensedCapability('business')

  if (!canRead) {
    return (
      <ForbiddenState
        title={t('forbidden.title')}
        description={t('forbidden.description')}
      />
    )
  }

  const addReason = prepare.stepUpRequest
    ? t('common:privileged.stepUp.title')
    : prepare.isPending && preparing
      ? download
        ? t('prepare.installing', {
            tool: toolName(preparing),
            progress: download,
          })
        : t('prepare.pending', { tool: toolName(preparing) })
      : test.isPending
        ? t('actions.testing')
        : undefined
  const addingBlocked =
    test.isPending || prepare.isPending || !!prepare.stepUpRequest
  const rows = listQ.data?.items ?? []
  const isProviderAdmin = can('sessions:provider:admin')
  const canShareOrgKeys =
    isProviderAdmin && !!EDITION_SLOTS.useProviderShareAction
  const unsharedOrgRows = canShareOrgKeys
    ? rows.filter((r) => !r.own && !r.shared && r.state === 'active')
    : []
  const sharedOrgRows = canShareOrgKeys
    ? rows.filter(
        (r) =>
          !r.own &&
          r.shared === true &&
          r.state === 'active' &&
          r.open_to_everyone === true,
      )
    : []
  const sharedNoticeKey =
    sharedOrgRows.length > 0
      ? `olivares:providers:shared-open-notice:${activeTenant ?? ''}:${sharedOrgRows
          .map((r) => r.provider_ref)
          .sort()
          .join(',')}`
      : ''
  const sharedNoticeDismissed = (() => {
    if (!sharedNoticeKey) return true
    if (dismissedSharedKey === sharedNoticeKey) return true
    try {
      return window.localStorage.getItem(sharedNoticeKey) === '1'
    } catch {
      return false
    }
  })()
  const dismissSharedNotice = () => {
    if (!sharedNoticeKey) return
    try {
      window.localStorage.setItem(sharedNoticeKey, '1')
    } catch {
      // Ignore storage errors in restricted browser contexts.
    }
    setDismissedSharedKey(sharedNoticeKey)
  }
  // The name is what a person and the command line use; the reference tells two providers of
  // one name apart, so only those show it.
  const sharesName = (record: ProviderRecordDTO) =>
    rows.some(
      (r) =>
        r.provider_ref !== record.provider_ref &&
        r.display_name === record.display_name,
    )

  const usedBy: TableColumn<ProviderRecordDTO> = {
    id: 'usedBy',
    header: t('columns.usedBy'),
    accessorFn: (r) => usersOf(r.provider_ref).join(' '),
    cell: ({ row }) => {
      const names = usersOf(row.original.provider_ref)
      if (!names.length) return fullAnswer ? t('columns.usedByNone') : null
      return (
        <span className="flex flex-wrap gap-1">
          {names.map((name) => (
            <Tag key={name} mono>
              {name}
            </Tag>
          ))}
        </span>
      )
    },
  }
  const spendColumn: TableColumn<ProviderRecordDTO> = {
    id: 'spend',
    header: t(spend.own ? 'columns.spendOwn' : 'columns.spend'),
    accessorFn: (r) => spendLine(r.provider_ref),
    cell: ({ row }) => (
      <span className="tabular-nums">
        {spendLine(row.original.provider_ref)}
      </span>
    ),
  }
  const columns: TableColumn<ProviderRecordDTO>[] = [
    {
      id: 'name',
      header: t('columns.name'),
      accessorFn: (r) => r.display_name,
      cell: ({ row }) => {
        const ScopeBadge = EDITION_SLOTS.ProviderScopeBadge
        return (
          <div className="flex items-center gap-2">
            <ProviderMark record={row.original} />
            <div className="flex min-w-0 flex-col gap-0.5">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="font-medium text-foreground">
                  {row.original.display_name}
                </span>
                {ScopeBadge ? <ScopeBadge record={row.original} /> : null}
              </div>
              {sharesName(row.original) ? (
                <span className="font-mono text-xs text-muted-foreground">
                  {row.original.provider_ref}
                </span>
              ) : null}
            </div>
          </div>
        )
      },
    },
    {
      id: 'kind',
      header: t('columns.kind'),
      accessorFn: (r) => r.kind,
      cell: ({ row }) => (
        <div className="flex flex-col">
          <span>{t(`kinds.${row.original.kind}`)}</span>
          {row.original.base_url ? (
            <span className="font-mono text-xs text-muted-foreground">
              {row.original.base_url}
            </span>
          ) : null}
        </div>
      ),
    },
    {
      id: 'key',
      header: t('columns.key'),
      accessorFn: (r) => r.key_hint ?? '',
      cell: ({ row }) => (
        <span className="font-mono text-xs">
          {row.original.key_hint ?? '—'}
        </span>
      ),
    },
    {
      id: 'rotated',
      header: t('columns.lastRotated'),
      accessorFn: (r) => r.rotated_at ?? '',
      cell: ({ row }) => (
        <RotatedAt when={row.original.rotated_at} lang={i18n.language} />
      ),
    },
    ...(accountsRead ? [usedBy] : []),
    ...(spend.money ? [spendColumn] : []),
    {
      id: 'state',
      header: t('columns.state'),
      accessorFn: (r) => r.state,
      cell: ({ row }) => (
        <Badge
          variant={row.original.state === 'active' ? 'success' : 'neutral'}
        >
          {t(`states.${row.original.state}`)}
        </Badge>
      ),
    },
    {
      id: 'connection',
      header: t('columns.connection'),
      accessorFn: (r) => r.probe_state ?? '',
      cell: ({ row }) => <ConnectionCell record={row.original} />,
    },
    {
      id: 'defaultModel',
      header: t('defaultModel.title'),
      accessorFn: (r) => r.default_model ?? '',
      cell: ({ row }) => {
        const record = row.original
        const caps = record.capabilities
        return (
          <div className="flex max-w-sm flex-col gap-1 whitespace-normal">
            <span>{record.default_model || t('defaultModel.native')}</span>
            {caps ? (
              <span className="text-xs text-muted-foreground">
                {t('deepSummary', {
                  model: caps.model,
                  tools: t(
                    caps.tools ? 'common:states.yes' : 'common:states.no',
                  ),
                  streaming: t(
                    caps.streaming ? 'common:states.yes' : 'common:states.no',
                  ),
                  usage: t(
                    caps.usage ? 'common:states.yes' : 'common:states.no',
                  ),
                  context:
                    caps.max_context > 0 ? String(caps.max_context) : '?',
                })}
              </span>
            ) : null}
            {caps?.detail && (!caps.tools || !caps.streaming || !caps.usage) ? (
              <span className="text-xs text-muted-foreground">
                {caps.detail}
              </span>
            ) : null}
          </div>
        )
      },
    },
    {
      id: 'actions',
      // Named for a screen reader, not shown: an empty header is a column with no name.
      header: () => <span className="sr-only">{t('columns.actions')}</span>,
      cell: ({ row }) => actionsFor(row.original, true),
    },
  ]

  /** A row's actions: Test connection always in view; the rest as buttons on a phone card,
   * and in the row's own menu on the table, where five buttons ran past the right edge at
   * 1280 px. */
  function actionsFor(record: ProviderRecordDTO, inMenu = false) {
    // A person's own key is theirs to disable, enable, revoke, rotate and default; any other
    // needs the admin right. Using a key is not changing it: who may only use a shared key is
    // offered no write on it.
    const mayAdminister = canAdmin || record.own === true
    if (record.state === 'disabled')
      return mayAdminister ? (
        <Button
          variant="ghost"
          size="sm"
          disabled={changeState.isPending}
          onClick={() =>
            changeState.mutate({ ref: record.provider_ref, state: 'active' })
          }
        >
          {t('actions.enable')}
        </Button>
      ) : null
    if (record.state !== 'active') return null
    const more = [
      canWrite &&
        mayAdminister && {
          key: 'default',
          label: t('defaultModel.title'),
          run: () => {
            setDefaultModel(record.default_model ?? '')
            setDialogError(undefined)
            setEditingDefault(record)
          },
        },
      can('sessions:profile:read') &&
        can('sessions:profile:write') && {
          key: 'bind',
          label: t('bind.title'),
          run: () => setBinding(record),
        },
      // Who may use the key, and its tools, is set on AI access (Business), offered where it
      // opens. In Business a key reaches nobody but its administrators until it is assigned.
      ...(aiAccess
        ? [
            {
              key: 'assign:provider',
              label: t('actions.assignProvider'),
              run: () =>
                void navigate({
                  to: aiAccess.path,
                  search: { provider: record.provider_ref },
                } as never),
            },
          ]
        : []),
      ...(aiAccess
        ? toolsOnKind(record.kind).map((tool) => ({
            key: `assign:${tool.key}`,
            label: t('actions.assign', { tool: tool.name }),
            run: () =>
              void navigate({
                to: aiAccess.path,
                search: { tool: tool.key },
              } as never),
          }))
        : []),
      canWrite &&
        mayAdminister &&
        record.kind !== 'ollama' && {
          key: 'rotate',
          label: t('actions.rotate'),
          icon: <RefreshCw className="size-3.5" />,
          run: () => setRotating(record),
        },
      shareAction(record),
      mayAdminister && {
        key: 'disable',
        label: t('actions.disable'),
        run: () =>
          changeState.mutate({ ref: record.provider_ref, state: 'disabled' }),
      },
      mayAdminister && {
        key: 'revoke',
        label: t('actions.revoke'),
        icon: <Trash2 className="size-3.5" />,
        run: () => {
          setDialogError(undefined)
          setRevoking(record)
        },
      },
    ].filter(Boolean) as {
      key: string
      label: string
      icon?: ReactNode
      run: () => void
    }[]
    const busy = test.isPending && testing === record.provider_ref
    return (
      <div
        className={cn(
          'flex items-center gap-1 sm:justify-end',
          !inMenu && 'flex-wrap',
        )}
      >
        {canWrite && (
          <Button
            variant="ghost"
            size="sm"
            disabled={busy}
            onClick={() => {
              setTesting(record.provider_ref)
              test.mutate(record.provider_ref)
            }}
          >
            {busy ? (
              <Spinner className="size-3.5" />
            ) : (
              <PlugZap className="size-3.5" />
            )}
            {busy ? t('actions.testing') : t('actions.test')}
          </Button>
        )}
        {inMenu && more.length > 0 ? (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={t('rowMenu', {
                  name: record.display_name || record.kind,
                })}
              >
                <MoreHorizontal />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              {more.map((a) => (
                <DropdownMenuItem key={a.key} onSelect={a.run}>
                  {a.icon}
                  {a.label}
                </DropdownMenuItem>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
        ) : (
          more.map((a) => (
            <Button key={a.key} variant="ghost" size="sm" onClick={a.run}>
              {a.icon}
              {a.label}
            </Button>
          ))
        )}
      </div>
    )
  }

  return (
    <section
      aria-labelledby={headingId}
      className="flex min-w-0 flex-col gap-3"
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="flex min-w-0 flex-col gap-0.5">
          <h2 id={headingId} className="text-body-l font-semibold text-text">
            {t('section.title')}
          </h2>
          <p className="text-caption text-text-2">{t('subtitle')}</p>
          {/* Business: a key reaches nobody but its administrators until it is assigned, and
              it is assigned on AI access. Where the edition opens that page but its module is
              off, the administrator is told how to assign, not left with a key nobody uses. */}
          {aiAccessOff && canAdmin ? (
            <p className="text-caption text-text-2">{t('assignOff')}</p>
          ) : null}
        </div>
        {/* The page that owns the verb (AI tools: its header) offers it once; a list on its
            own, or an empty one (its empty state), carries it. */}
        {canWrite &&
        !onAddingChange &&
        !(listQ.isSuccess && rows.length === 0) ? (
          <Button
            variant="secondary"
            onClick={() => setCreateOpen(true)}
            disabled={addingBlocked}
            aria-describedby={addingBlocked ? addReasonId : undefined}
          >
            <Plus className="size-4" />
            {t('section.add')}
          </Button>
        ) : null}
      </div>
      {/* A provider assignment stored under Business keeps holding without its license; its
          administrators read so, and how to lift it. */}
      {can('sessions:profile:admin') && (
        <StoredRestrictionNotice kind="providers" />
      )}

      {unsharedOrgRows.length > 0 ? (
        <Notice
          tone="neutral"
          icon={<KeyRound className="size-4" aria-hidden />}
          action={
            <div className="flex flex-wrap gap-2">
              {unsharedOrgRows.map((record) => {
                const action = shareAction(record)
                if (!action) return null
                return (
                  <Button
                    key={record.provider_ref}
                    size="sm"
                    variant="secondary"
                    onClick={action.run}
                  >
                    {unsharedOrgRows.length === 1
                      ? action.label
                      : `${action.label}: ${record.display_name || record.provider_ref}`}
                  </Button>
                )
              })}
            </div>
          }
        >
          {t('organization.unsharedNotice', {
            names: unsharedOrgRows
              .map((r) => r.display_name || r.provider_ref)
              .join(', '),
          })}
        </Notice>
      ) : null}

      {sharedOrgRows.length > 0 && !sharedNoticeDismissed ? (
        <Notice
          tone="neutral"
          icon={<KeyRound className="size-4" aria-hidden />}
          action={
            <Button size="sm" variant="ghost" onClick={dismissSharedNotice}>
              {t('organization.dismissNotice')}
            </Button>
          }
        >
          {t(
            assignsKeys
              ? 'organization.sharedOpenNotice'
              : 'organization.sharedOpenNoticeEngineer',
            {
              names: sharedOrgRows
                .map((r) => r.display_name || r.provider_ref)
                .join(', '),
            },
          )}
        </Notice>
      ) : null}

      {addReason && (
        <p
          id={addReasonId}
          role="status"
          className="flex items-center gap-2 text-body"
        >
          {(prepare.isPending && !download) || test.isPending ? (
            <Spinner className="size-4" aria-hidden />
          ) : null}
          {addReason}
        </p>
      )}
      {preparing && !prepare.isPending && (
        <div className="flex flex-wrap items-center gap-3 rounded-lg border border-border p-3">
          {prepare.isSuccess ? (
            <>
              <p role="status" className="text-body">
                {t('prepare.ready')}
              </p>
              <Button
                onClick={() => useNewSessionDialog.getState().setOpen(true)}
              >
                {t('prepare.start')}
              </Button>
            </>
          ) : prepare.isError ? (
            <>
              <p
                role="alert"
                className="min-w-0 break-words text-body text-danger"
              >
                {t('prepare.failed', {
                  error:
                    prepare.error instanceof Error
                      ? prepare.error.message
                      : t('prepare.retry'),
                })}
              </p>
              {canPrepare && (
                <Button
                  onClick={() =>
                    prepare.mutate({ driver: preparing, tenant: activeTenant })
                  }
                  disabled={!!prepare.stepUpRequest}
                >
                  {t('prepare.retry')}
                </Button>
              )}
            </>
          ) : null}
        </div>
      )}

      {/* The list is ONE PAGE. A screen that shows a page says so — otherwise an
          operator reads "these are my providers" off a list that is missing some,
          and binds the wrong one because the right one was on page two. */}
      <ListTruncationBadge
        query={listQ}
        label={t('truncation.label', { count: rows.length })}
        hint={withInlineCommands(t('truncation.hint'))}
        filas={rows.length}
        className="px-0 pt-0"
      />

      {phone && !listQ.isLoading && !listQ.error && rows.length > 0 ? (
        <ul
          aria-label={t('section.title')}
          className="flex min-w-0 flex-col gap-3"
        >
          {rows.map((record) => (
            <li key={record.provider_ref}>
              <article
                aria-label={record.display_name}
                data-testid="provider-card"
                className="flex min-w-0 flex-col gap-3 rounded-lg border border-border p-3"
              >
                <div className="flex min-w-0 items-start gap-2">
                  <ProviderMark record={record} />
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <h3 className="break-words text-sm font-medium">
                        {record.display_name}
                      </h3>
                      {EDITION_SLOTS.ProviderScopeBadge ? (
                        <EDITION_SLOTS.ProviderScopeBadge record={record} />
                      ) : null}
                    </div>
                    {sharesName(record) ? (
                      <p className="break-all font-mono text-xs text-muted-foreground">
                        {record.provider_ref}
                      </p>
                    ) : null}
                  </div>
                </div>
                <dl className="grid min-w-0 grid-cols-2 gap-3 text-xs">
                  <div>
                    <dt className="mb-1 text-muted-foreground">
                      {t('columns.state')}
                    </dt>
                    <dd>
                      <Badge
                        variant={
                          record.state === 'active' ? 'success' : 'neutral'
                        }
                      >
                        {t(`states.${record.state}`)}
                      </Badge>
                    </dd>
                  </div>
                  <div>
                    <dt className="mb-1 text-muted-foreground">
                      {t('columns.connection')}
                    </dt>
                    <dd>
                      <ConnectionCell record={record} />
                    </dd>
                  </div>
                  <div>
                    <dt className="mb-1 text-muted-foreground">
                      {t('columns.kind')}
                    </dt>
                    <dd>{t(`kinds.${record.kind}`)}</dd>
                  </div>
                  <div>
                    <dt className="mb-1 text-muted-foreground">
                      {t('columns.key')}
                    </dt>
                    <dd className="font-mono">{record.key_hint ?? '—'}</dd>
                  </div>
                  <div>
                    <dt className="mb-1 text-muted-foreground">
                      {t('columns.lastRotated')}
                    </dt>
                    <dd>
                      <RotatedAt
                        when={record.rotated_at}
                        lang={i18n.language}
                      />
                    </dd>
                  </div>
                  {accountsRead ? (
                    <div className="col-span-2 min-w-0">
                      <dt className="mb-1 text-muted-foreground">
                        {t('columns.usedBy')}
                      </dt>
                      <dd className="break-all font-mono">
                        {usersLine(record.provider_ref)}
                      </dd>
                    </div>
                  ) : null}
                  {spend.money ? (
                    <div className="col-span-2 min-w-0">
                      <dt className="mb-1 text-muted-foreground">
                        {t(spend.own ? 'columns.spendOwn' : 'columns.spend')}
                      </dt>
                      <dd className="tabular-nums">
                        {spendLine(record.provider_ref) || '—'}
                      </dd>
                    </div>
                  ) : null}
                  <div className="col-span-2 min-w-0">
                    <dt className="mb-1 text-muted-foreground">
                      {t('defaultModel.title')}
                    </dt>
                    <dd className="break-all">
                      {record.default_model || t('defaultModel.native')}
                    </dd>
                  </div>
                  <div className="col-span-2 min-w-0">
                    <dt className="mb-1 text-muted-foreground">
                      {t('detail.endpoint')}
                    </dt>
                    <dd className="break-all">
                      {record.base_url || t('detail.officialEndpoint')}
                    </dd>
                  </div>
                </dl>
                {actionsFor(record)}
              </article>
            </li>
          ))}
        </ul>
      ) : (
        <DataTable
          columns={columns}
          data={rows}
          isLoading={listQ.isLoading}
          error={listQ.error}
          onRetry={() => void listQ.refetch()}
          label={t('section.title')}
          getRowId={(r) => r.provider_ref}
          empty={
            <EmptyState
              icon={<KeyRound />}
              title={t('empty.title')}
              description={t('empty.description')}
              action={
                canWrite ? (
                  <Button
                    variant="primary"
                    onClick={() => setCreateOpen(true)}
                    disabled={addingBlocked}
                    aria-describedby={addingBlocked ? addReasonId : undefined}
                  >
                    <Plus className="size-4" />
                    {t('empty.action')}
                  </Button>
                ) : undefined
              }
            />
          }
        />
      )}
      {accountsRead && usersNote ? (
        <p role="status" className="text-caption text-text-2">
          {t(usersNote)}
        </p>
      ) : null}
      {spend.money && spend.failed ? (
        <p role="status" className="text-caption text-text-2">
          {t('columns.spendUnread')}
        </p>
      ) : null}
      {!canAdmin && !sharesKeys ? (
        <p className="text-caption text-text-2">
          {t(ownerlessNote(licenseStatus))}
        </p>
      ) : null}

      {canWrite && (
        <ProviderCreateDialog
          key={dialogKind ?? 'new'}
          signInElsewhere
          open={createOpen}
          onOpenChange={onCreateOpenChange}
          initialKind={dialogKind}
          onCreated={(record) => {
            setPreparing(null)
            prepare.reset()
            // The screen does not stop at "registered". The next question an
            // operator has is whether it works, so the answer is offered as the
            // action rather than left as an exercise.
            setTesting(record.provider_ref)
            created.current = record.provider_ref
            test.mutate(record.provider_ref)
          }}
        />
      )}

      {binding && (
        <ProviderBindDialog
          record={binding}
          open
          onOpenChange={(open) => {
            if (!open) setBinding(null)
          }}
        />
      )}
      {canWrite && editingDefault && (
        <Dialog
          open
          onOpenChange={(o) => {
            if (!o && !saveDefault.isPending) setEditingDefault(null)
          }}
        >
          <DialogContent className="max-w-lg">
            <DialogHeader>
              <DialogTitle>{t('defaultModel.title')}</DialogTitle>
              <DialogDescription>{t('defaultModel.hint')}</DialogDescription>
            </DialogHeader>
            <Field
              label={t('defaultModel.model')}
              description={t('defaultModel.modelsHint')}
              error={dialogError}
              fix={t('common:fix.rejected')}
            >
              <select
                value={defaultModel}
                onChange={(e) => setDefaultModel(e.target.value)}
                className="h-8 w-full rounded-ctl border border-ctl-border bg-canvas px-3 text-body text-text outline-none focus-ring"
              >
                <option value="">{t('defaultModel.native')}</option>
                {Array.from(
                  new Set([
                    ...(editingDefault.models ?? []),
                    ...(editingDefault.default_model
                      ? [editingDefault.default_model]
                      : []),
                  ]),
                ).map((model) => (
                  <option key={model} value={model}>
                    {model}
                  </option>
                ))}
              </select>
            </Field>
            <DialogFooter>
              <Button
                variant="secondary"
                onClick={() => setEditingDefault(null)}
                disabled={saveDefault.isPending}
                offlineOk
              >
                {t('create.cancel')}
              </Button>
              <Button
                variant="primary"
                disabled={saveDefault.isPending}
                onClick={() => {
                  setDialogError(undefined)
                  saveDefault.mutate({
                    ref: editingDefault.provider_ref,
                    model: defaultModel,
                  })
                }}
              >
                {t('defaultModel.save')}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      {canWrite && rotating && (
        <ProviderRotateDialog
          record={rotating}
          open
          onOpenChange={(o) => (o ? undefined : setRotating(null))}
        />
      )}

      {revoking && (canAdmin || revoking.own === true) && (
        <ConfirmDialog
          open
          onOpenChange={(o) => (o ? undefined : setRevoking(null))}
          title={t('revoke.title')}
          description={
            revoking.kind === 'ollama'
              ? t('revoke.localDescription')
              : `${t('revoke.description')} ${t('revoke.consequence')}`
          }
          confirmLabel={t('revoke.confirm')}
          tone="danger"
          pending={revoke.isPending}
          onConfirm={() => {
            setDialogError(undefined)
            revoke.mutate(revoking.provider_ref)
          }}
        >
          {dialogError ? (
            <FieldError fix={t('common:fix.notDone')}>{dialogError}</FieldError>
          ) : null}
        </ConfirmDialog>
      )}
    </section>
  )

  // Why the last test did not get an accepted answer: the engine's one bounded sentence
  // about that probe (a refused connection, a timeout, a host's policy), never a value.
  function probeCause(record: ProviderRecordDTO) {
    const failed = !!record.probe_state && record.probe_state !== 'ok'
    return failed && record.probe_detail
      ? t('probe.cause', { detail: record.probe_detail })
      : ''
  }

  function ConnectionCell({ record }: { record: ProviderRecordDTO }) {
    const state: ProbeState = record.probe_state ?? ''
    const noModel = hasNoModel(record)
    const label = noModel
      ? t('probe.local.noModel')
      : state === 'ok'
        ? t('probe.ok')
        : state === 'refused'
          ? t('probe.refused')
          : state === 'unreachable'
            ? t('probe.unreachable')
            : t('probe.never')
    const hint = t(probeHintKey(record))
    // `refused` is a WARNING and not an error: the call worked, the provider
    // answered, and the answer was no. `unreachable` is neutral for the same
    // reason in reverse — it is not a verdict about the credential at all.
    const variant =
      noModel || state === 'refused'
        ? 'warning'
        : state === 'ok'
          ? 'success'
          : 'outline'
    return (
      <div className="flex flex-col gap-0.5">
        <Badge variant={variant} title={hint}>
          {label}
        </Badge>
        {state === 'ok' && record.models?.length ? (
          <span className="text-xs text-muted-foreground">
            {t('probe.models', { count: record.models.length })}
            {record.probe_latency_ms
              ? ` · ${t('probe.latency', { ms: record.probe_latency_ms })}`
              : ''}
          </span>
        ) : null}
        {noModel ? (
          <span className="text-xs text-muted-foreground break-words">
            {hint}
          </span>
        ) : null}
        {probeCause(record) ? (
          <span className="text-xs text-muted-foreground break-words">
            {probeCause(record)}
          </span>
        ) : null}
        {record.probed_at ? (
          <span className="text-xs text-muted-foreground">
            {t('probe.at', {
              when: formatDateTime(record.probed_at, i18n.language),
            })}
          </span>
        ) : null}
      </div>
    )
  }
}

/** When a key was last stored, as a `time`; a dash when the engine does not know. */
function RotatedAt({ when, lang }: { when?: string; lang: string }) {
  if (!when) return <span className="text-muted-foreground">—</span>
  return <time dateTime={when}>{formatDateTime(when, lang)}</time>
}

/** Why a provider key with no owner is not offered, said as what is true on this server:
 * a licensed build tells a lapsed license (expired or revoked), no license installed, or an
 * invalid one from Community, each with what brings Olivares AI Engineer's shared key. */
function ownerlessNote(licenseStatus: string | undefined) {
  switch (licenseStatus) {
    case 'expired':
    case 'revoked':
      return 'ownerless.lapsed'
    case 'none':
      return 'ownerless.unlicensed'
    case 'invalid':
      return 'ownerless.invalid'
    default:
      return 'ownerless.note'
  }
}

/** The share action of a console without organization keys: none. */
function noShareAction() {
  return (_record: ProviderRecordDTO) => null
}
