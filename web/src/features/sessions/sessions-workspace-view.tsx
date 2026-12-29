// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { sessionDisplayState } from './session-display-state'
import {
  useQuery,
  useQueryClient,
  type QueryClient,
  type QueryKey,
} from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { Activity, Eye, HelpCircle, Terminal } from 'lucide-react'
import {
  Suspense,
  lazy,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ComponentType,
} from 'react'
import { useTranslation } from 'react-i18next'
import type { DataTableProps, TableColumn } from '@/components/data/data-table'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { usePreferencesStore } from '@/stores/preferences'
import { EmptyState } from '@/components/ui/empty-state'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Tabs, TabsContent } from '@/components/ui/tabs'
import { TooltipProvider } from '@/components/ui/tooltip'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import {
  useAuthBoundary,
  type AuthBoundary,
} from '@/lib/api/sessions/auth-boundary'
import { ViewLoading } from '@/features/lazy-view'
import { BrandMark } from '@/components/layout/brand'
import { useNewSession } from '@/components/layout/new-session'
import { NewSessionButton } from '@/features/first-hour/new-session-button'
import { useNewSessionDialog } from '@/features/first-hour/new-session-store'
import { profileName, type RunState } from '@/lib/api/sessions/types'
import { RelTimeLabel, useLiveStream } from '@/features/shared'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { formatInt, formatMicroUsd, formatTokens } from '@/lib/format'
import { useIsPhone } from '@/lib/hooks/use-is-phone'
import { useMaxWidth } from '@/lib/hooks/use-min-width'
import { useUrlState, useValidatedUrlState } from '@/lib/hooks/use-url-state'
import { useClock } from '@/features/shared/clock'
import { dayCost, dayIsFloorOf } from '@/features/home/now-sessions'
import { useViewAccess } from '@/features/navigation/authorization'
import { placePages } from '@/features/navigation/places'
import { NamesUnreadNotice, useUrlStateNotice } from '@/features/shared'
import type { Notice } from '@/lib/notify'
import { useConditionNotice } from '@/lib/use-condition-notice'
import { cn } from '@/lib/utils'
import { sessionsApi, sessionsKeys } from './api'
import {
  AGENT_PARAM,
  EVIDENCE_PARAM,
  PANE_PARAM,
  PANEL_PARAM,
  SHOW_PARAM,
  TAB_PARAM,
  SESSION_ADDRESS_KEYS,
  SESSION_PARAM,
  addressFromTarget,
  addressOf,
  agentInAddress,
  agentOfPanel,
  agentPanel,
  BESIDE_PARAM,
  decodeSessionAddress,
  decodeShow,
  targetFromAddress,
  type EvidenceBlock,
  type WorkPane,
} from './session-address'
import { AttributionChip } from './attribution-chip'
import { useListedFolderNames } from './folder-names'
import { namedByTheirPerson } from './overseen-name'
import { SessionStateBadge } from './session-state-badge'
import {
  isAsleepRun,
  mergeSessions,
  primaryRun,
  sessionSearchKey,
  sessionTitle,
  type Capability,
  type Provenance,
  type UnifiedSession,
} from './provenance'
import { chooseDefaultAddress } from './default-selection'
import {
  WORKING_SET_PAGE_LIMIT,
  finishedCount,
  byTableGroup,
  groupSessions,
  inSection,
  railOrder,
  tableGroupOf,
  workingCount,
} from './session-groups'
import { useRunModelName } from '@/features/agentops/model-choices'
import { launchedByAnother } from '@/features/agentops/run-state-word'
import { sessionModelRef } from './session-usage'
import { useUsagePath } from './session-meter'
import { useSessionPins } from './use-session-pins'
import { useSessionResolution } from './use-session-resolution'
import { useThreadInBar } from './use-thread-in-bar'
import {
  SessionsListHeader,
  SessionsViewHeader,
  type SessionsView,
} from './list-header'
import type { SessionTarget } from './session-target'
import type { ListResponse } from '@/lib/api/types'
import type { RunDTO } from '@/lib/api/sessions/types'
import type { CcState, LiveDTO } from './types'
import './i18n'
import { ActionName } from './action-name'
import { PasskeyOffer } from '@/features/first-hour/passkey-offer'
import { NoSessionStarts } from '@/features/posture/host-refusal'

const LazySessionsDataTable = lazy(() =>
  import('@/components/data/data-table').then((m) => ({
    default: m.DataTable as ComponentType<DataTableProps<UnifiedSession>>,
  })),
)
const ResumeButton = lazy(() =>
  import('./run-actions').then((m) => ({ default: m.ResumeButton })),
)
const SessionCard = lazy(() =>
  import('./session-card').then((m) => ({ default: m.SessionCard })),
)
const WorkSurface = lazy(() =>
  import('./work-surface').then((m) => ({ default: m.WorkSurface })),
)

const ProfilesPanel = lazy(() =>
  import('@/features/agentops/profiles-panel').then((m) => ({
    default: m.ProfilesPanel,
  })),
)
const WorkspacesPanel = lazy(() =>
  import('@/features/agentops/workspaces-panel').then((m) => ({
    default: m.WorkspacesPanel,
  })),
)
const WorkStart = lazy(() =>
  import('@/features/first-hour/first-hour').then((m) => ({
    default: m.WorkStart,
  })),
)
const SetupPath = lazy(() =>
  import('@/features/first-hour/first-hour').then((m) => ({
    default: m.SetupPath,
  })),
)
const ImportConversations = lazy(() =>
  import('./import-conversations').then((m) => ({
    default: m.ImportConversations,
  })),
)

/** The table's columns that wait for a wide screen: a session's Details say both. */
const LAPTOP_HIDDEN = ['instance', 'action']

/** Each half reads one page of this size; Load more asks for one more page of each. */
const PAGE_LIMIT = WORKING_SET_PAGE_LIMIT
/** The longest page the engine's store returns (sqlstore generic.go `maxLimit`). */
const LIST_CEILING = 1000
const ALL = '__all__'
/** What the table's Wake needs to be offered; the row has already asked whose session it is. */
const MAY_RESUME: readonly Capability[] = [{ id: 'resume', available: true }]

/**
 * WAS THIS HALF REFUSED, or did it merely BREAK? The two are not the same answer and
 * this list must not conflate them:
 *
 *  · REFUSED — the engine said "not you" for THIS read: 403, including the assurance
 *    403 `step_up_required` (errors.ts:77) and an edition refusal, and 401. The half's
 *    admission is gone NOW, so nothing it returned earlier may keep being painted: rows,
 *    stream overrides, origin labels, counts and the row-backed open target all leave
 *    with it.
 *  · BROKE — a 5xx, a network failure, a 404. Admission was never withdrawn; the read
 *    failed. The last answer stays on screen under the "could not be read" notice, and
 *    the OTHER half is not touched. Calling this a permission denial would teach the
 *    operator to go ask for a role they already hold.
 *
 * Read by STATUS/CODE, never by matching the message: the message is prose and gets
 * reworded and translated; the status is the contract (errors.ts).
 */
function esRechazo(error: unknown): boolean {
  if (!(error instanceof ApiError)) return false
  return (
    error.isStepUpRequired ||
    error.isForbiddenOrEdition ||
    error.isUnauthenticated
  )
}

/**
 * THE STANDING REFUSALS — one mark per (context, half), written from the read itself.
 *
 * ⛔ WHY A HISTORY AND NOT THE LAST ERROR (independent review finding 1, 2026-09-08). React
 *    Query keeps ONE error per query, and a successful `data` survives every later
 *    failure. So `success → 500 → 403 → 500` ends with the 500 as the whole of the
 *    query's error state, and a rule that reads only that error re-admits the
 *    PRE-REFUSAL page without any successful answer having been given: admitted →
 *    admitted → excluded → admitted again. The refusal is not "the current error"; it
 *    is an event whose consequence lasts until it is lifted.
 *
 * A mark is set the moment a read is refused and cleared ONLY by a read that
 * SUCCEEDS in the same context. An outage, a 404, a network failure or a pending
 * refetch lift nothing: they are not answers. Both are written from the query
 * function, which sees every outcome of every read — a rule that watched renders
 * instead could miss a refusal that a later failure re-renders over.
 *
 * The mark is per (episode, half). A departure ends the episode that owned the refusal,
 * and the returning one is a different reader that must establish its own admission
 * anyway — which it does through `marcasHeredadas` below, not by inheriting a flag.
 * The map holds one boolean per episode this mount has actually acted in.
 */
export type RefusalMarks = Readonly<Record<string, true>>
const NO_REFUSALS: RefusalMarks = Object.freeze({})

/** The marks a newly mounted reader starts with: one for every half whose cached query
 * is already sitting in a failed state it did not witness. */
function marcasHeredadas(
  client: QueryClient,
  halves: readonly (readonly [readonly unknown[], string])[],
): RefusalMarks {
  let marks: RefusalMarks = NO_REFUSALS
  for (const [key, mark] of halves) {
    if (client.getQueryState(key)?.status === 'error')
      marks = conMarca(marks, mark)
  }
  return marks
}

const conMarca = (prev: RefusalMarks, mark: string): RefusalMarks =>
  prev[mark] ? prev : { ...prev, [mark]: true }

const sinMarca = (prev: RefusalMarks, mark: string): RefusalMarks => {
  if (!prev[mark]) return prev
  const { [mark]: _lifted, ...rest } = prev
  return rest
}

/**
 * The admission a half is CURRENTLY in, and how many times it has left.
 *
 * `generation` only ever moves forward, one step per withdrawal, and that is the whole
 * point: an intent stamped with an older generation can never be current again, so
 * regaining a read bit, or a later answer that happens to contain the same row, cannot
 * reopen something chosen under an authority that ended. Recorded by adjusting state
 * during render — the transition is observable there and nowhere else, and an effect
 * may not set state in this codebase.
 */
interface AdmissionState {
  live: boolean
  run: boolean
  liveGen: number
  runGen: number
}
const ADMISSION_AT_MOUNT: AdmissionState = {
  live: true,
  run: true,
  liveGen: 0,
  runGen: 0,
}

/**
 * THE AUTHORITY EPISODE — a local, one-way number naming the stretch of time this view
 * has been acting for ONE principal, in ONE tenant, under ONE credential.
 *
 * ⛔ WHY THE BOUNDARY KEY COULD NOT BE THIS (independent review, 2026-09-08).
 *    `boundaryEpochOf` memoises one epoch PER DISTINCT KEY, so principal A → B → A
 *    hands back A's original epoch. That is right for a cache key — the same boundary
 *    should address the same partition — and wrong for a lifetime: a card chosen by
 *    the first A matched again when A returned, and stayed open through two pending
 *    reads and then an answer with no rows in it. **Key equality is not continuity.**
 *
 * So the episode counts DEPARTURES rather than naming boundaries: every change of the
 * boundary key starts a new one, whichever key it changes to. It is local to this
 * mount, never reused, and deliberately NOT put in a query key — the shared epoch keeps
 * its cache semantics untouched for every other consumer of that hook.
 *
 * One episode owns three things, so they cannot disagree: which row intent may still be
 * open, which stream connection may still deliver, and which queued refresh may still
 * run.
 */
interface AuthorityEpisode {
  key: string
  n: number
}

/**
 * THE OWNER OF THE QUEUED HINT WORK — the queue and its right to act, in ONE object.
 *
 * A stream frame does not carry rows; it asks the current admitted read to run again
 * (see the hint queue below). That request can outlive the thing that authorised it:
 * the promise settles after the view has gone, after the boundary has moved, after the
 * read was refused. So the queue is not a record with a stamp on it — it IS the owner.
 * One object per (episode, live admission), installed by an effect and killed by that
 * effect's cleanup. `vivo` is one-way: a killed owner is never revived, and a returning
 * boundary or a restored read bit is given a NEW one, empty. Every callback re-checks
 * the owner it captured before it touches the record or launches anything, so a dead
 * owner's completion can neither clear nor start a live owner's work.
 *
 * The comparison is the object's IDENTITY, never a field: an owner cannot be
 * reconstructed by anything that happens to hold the same numbers.
 */
interface ColaPista {
  /** The authority episode this queue was installed for. RECORDED, not compared — it
   * says what the object is, while identity is what decides whether it may act. */
  episodio: number
  /** A read this queue started — or joined — that has not answered yet. */
  enVuelo: boolean
  /** A hint arrived while that read was out. Worth exactly one trailing read. */
  sucio: boolean
  /** Still entitled to act. Set false once, never back. */
  vivo: boolean
}

/**
 * ⛔ THE STREAM DELTAS THAT USED TO LIVE HERE ARE GONE, AND THAT IS THE CORRECTION.
 *
 * A `session` frame used to be merged into the list: it replaced the matching row, and
 * one for a session absent from the last page was PREPENDED as an extra row, with its
 * own counts, origin and clickable target. The ratified effective-context contract
 * (2026-09-08) removes that, and the reason is not tidiness:
 *
 *  · the engine's stream is TENANT-WIDE (`modules/sessions/stream.go`) and carries no
 *    core-workspace attribution, and `LiveDTO` has no such field either — so a frame
 *    cannot show which slice of the inventory it belongs to;
 *  · a frame is stamped by the context it ARRIVES in, which is not evidence of the
 *    context it was PRODUCED in;
 *  · and a row that never came through an admitted GET was, in the end, the console
 *    asserting inventory it had not been given.
 *
 * The event still does its real job: it says "the tenant inventory may have changed",
 * and the current admitted read goes and finds out. Rows, counts, provenance, the
 * origin column and every row-backed action now have exactly one source — an accepted
 * response under the current authority.
 */

/**
 * An open card, with what it was opened ON.
 *
 * A row-backed target is DERIVED from halves: clicking a row that exists because the
 * observed half answered is an act of that half's authority. If that half is refused
 * or its read bit leaves, the selection made under it goes too — otherwise a refused
 * origin keeps a card open, and the card is the surface that then asks the engine for
 * more. `needsLive`/`needsRun` record which halves the clicked ROW was made of; a
 * target the card itself navigated to is not row-backed and only carries the episode.
 *
 * ⛔ THIS IS NO LONGER WHAT THE OPERATOR CHOSE — IT IS WHAT THE CHOICE IS STILL WORTH
 *    The choice itself now lives in the address bar (`session-address.ts`), and
 *    nothing writes this record except the one render-time adjustment that watches the
 *    address. The two are not a duplicate of each other and must not be read as one:
 *    the URL says what the operator ASKED FOR, and is shareable, reloadable and
 *    reachable with Back; this says whether the authority that asked for it is still
 *    the authority acting, and it is not shareable at all, because an admission is not
 *    a fact about a link.
 */
interface Selection {
  /** The authority EPISODE that owned the click (see `AuthorityEpisode`). */
  episode: number
  needsLive: boolean
  needsRun: boolean
  /** The admission generation of each half AT THE CLICK. A withdrawal moves the
   * generation on, and this stamp then never matches again — which is what makes the
   * retirement irreversible rather than merely hidden while the half is out. */
  liveGen: number
  runGen: number
  target: SessionTarget
}

// ONE state facet over BOTH halves. The observed states are the engine's derived
// cc_state; the run states are the runtime's stored lifecycle. They are prefixed
// because they are different vocabularies that share words ("idle" means "quiet within
// tolerance" on one side and "no recent activity, process alive" on the other), and
// collapsing them would filter for a state the operator did not choose. The run half is a
// LIFECYCLE control, so it spells the lifecycle words (`context.lifecycle`): the chip's
// `runState` says Working for a running AND an idle run, which would list two options
// under one label.
//
// The run half is here because `/agentops` HAD it (origin/main
// web/src/features/agentops/agentops-view.tsx:36-45) and a unified screen that could no
// longer isolate failed or stopped runs would have taken a function away.
const OBSERVED_STATES: CcState[] = ['active', 'idle', 'ended', 'silent_evasion']
const RUN_STATES: RunState[] = [
  'pending',
  'running',
  'idle',
  'stopped',
  'failed',
  'cleaned',
]

/**
 * SessionsWorkspaceView — ONE destination for sessions, whichever way they reached
 * the plane: `/sessions`.
 *
 * Before this, a session lived in one of two screens in two different nav sections:
 * observed sessions under Visibility (`/sessions`) and launched runs under Management
 * (`/agentops`, labelled "Claude Code"), with a detail card on only one of the two.
 * The operator had to know whether a session had been DISCOVERED or LAUNCHED to pick
 * a section — which is precisely what they came to the screen to find out.
 *
 * Both routes mounted this view for a time, each under its own permission. `/agentops` is now
 * a retired door (area A2, row 2.2: one page per concept, old routes redirect): the
 * router lands it on `/sessions` (FeatureView.redirectTo) and this view has one way in.
 * What a person launched is the Launched choice of the table's source filter; the launch
 * and workspace affordances follow permissions.
 */
export function SessionsWorkspaceView() {
  const { activeTenant } = useAuth()
  /**
   * WHO IS ACTING, IN WHICH TENANT, UNDER WHICH CREDENTIAL — the boundary the provider
   * profile plane already partitions its cache by (agentops/auth-boundary.ts). This
   * screen needs the same three facts and had only one: `Inner` remounted on the
   * TENANT, and both query keys carried the tenant alone. Two principals of one tenant
   * therefore shared cache entries, and a credential renewal — which keeps the session
   * id (core/auth/authenticator.go RefreshSession) — changed nothing at all, so a new
   * boundary was handed the rows the previous one had read. The hook also retires the
   * `sessions` and `agentops` scopes of the boundary that left.
   */
  const boundary = useAuthBoundary()

  // Remount on a tenant switch so no row, override or open card can outlive it. A
  // principal or credential change does NOT remount — a silent token renewal must not
  // throw away the operator's filters — and does not need to: everything derived from
  // a read is fenced by the boundary below.
  return <Inner key={activeTenant ?? 'none'} boundary={boundary} />
}

/**
 * A read that failed is still failing while Retry asks again. A query that never answered goes
 * back to `pending` for the length of a refetch, so `isError` alone says the condition ended
 * and the notice (and a person's dismissal of it) would go with it.
 */
function stillFailing(q: {
  isError: boolean
  isFetching: boolean
  errorUpdatedAt: number
  dataUpdatedAt: number
}) {
  return q.isError || (q.isFetching && q.errorUpdatedAt > q.dataUpdatedAt)
}

/**
 * What a half's failed read says: the notice while it is failing, `null` once it is known
 * clear (the person may not read it, or it answered), `undefined` while it is still pending.
 */
function readFailure(
  canRead: boolean,
  q: Parameters<typeof stillFailing>[0] & { isSuccess: boolean },
  notice: Omit<Notice, 'condition'>,
): Omit<Notice, 'condition'> | null | undefined {
  if (!canRead) return null
  if (stillFailing(q)) return notice
  return q.isSuccess ? null : undefined
}

function Inner({ boundary }: { boundary: AuthBoundary }) {
  const { t, i18n } = useTranslation('sessions')
  // The provider-profile plane's own copy lives in the agentops namespace, which the
  // panels below register when they load.
  const { t: ta } = useTranslation('agentops')
  const lang = i18n.language
  const { activeTenant, can, principal } = useAuth()

  const canLiveRead = can('sessions:live:read')
  const canRunRead = can('sessions:run:read')
  const canRunWrite = can('sessions:run:write')
  const canProfileRead = can('sessions:profile:read')

  // The three column widths below are declared only where the region can hold them;
  // the shell's own breakpoint decides, so the table and the chrome collapse together.
  const phone = useIsPhone()
  // The table's eight columns fill a laptop's region; Instance and Current action, which the
  // session's Details say too, take their place from this width up.
  const laptop = useMaxWidth(1759)

  const decodeView = useCallback(
    (raw: Record<string, string | undefined>) => {
      const requested = raw[TAB_PARAM] ?? 'sessions'
      const valid =
        requested === 'sessions' ||
        requested === 'table' ||
        (requested === 'workspaces' && canRunRead) ||
        (requested === 'profiles' && canProfileRead)
      return {
        value: valid ? requested : 'sessions',
        issues: valid ? [] : [TAB_PARAM],
      }
    },
    [canRunRead, canProfileRead],
  )
  const [view, patchView, viewIssues] = useValidatedUrlState(
    [TAB_PARAM],
    decodeView,
    { history: 'push' },
  )
  const tab = view
  const [show, , showIssues] = useValidatedUrlState([SHOW_PARAM], decodeShow)
  const setTab = (value: string) =>
    patchView({ [TAB_PARAM]: value === 'sessions' ? undefined : value })
  // Back from another view of the page puts the keyboard on the list's menu button.
  const [returned, setReturned] = useState(false)
  const [state, setState] = useState<string>(ALL)
  const [source, setSource] = useState<string>(ALL)
  const [selection, setSelection] = useState<Selection | null>(null)
  // The shell's one New session: the start composer, in front and focused.
  const openNewSession = useNewSession()
  const composing = useNewSessionDialog((s) => s.composing)
  /**
   * IS THE FULL DETAIL SHEET OPEN? Selecting a session no longer opens it: the three
   * panes are where a session is READ, and the sheet is where it is OPERATED — attach,
   * drive, stop, governance, the live console. Keeping the sheet on selection would put
   * a modal over the surface the moment the operator chose anything, which is the
   * opposite of a place to work.
   *
   * It is local state and deliberately NOT in the address: a sheet is a control
   * surface, not a place. What is worth sharing — which session, which pane, which
   * evidence — is in the URL; "and a modal was open" is not.
   */
  const [detailOpen, setDetailOpen] = useState(false)
  const [detailBeside, setDetailBeside] = useState(false)

  /**
   * WHICH SESSION IS ON SCREEN — IN THE ADDRESS BAR.
   *
   * A review named this the largest gap the front door left: a work row there could
   * open `/sessions` and no further, *"the ROOM, not the card"*, because this view held
   * its selection in `useState` and nothing outside the component could name a session.
   *
   * `history: 'push'` is the decision that makes it a place rather than a filter. The
   * two facets beside it — which pane, which evidence — patch with `'replace'` at their
   * own call sites, because they are facets OF the place. So Back means "the session I
   * was reading a moment ago", which is what an operator pressing it means.
   *
   * The value is untrusted (`decodeSessionAddress` validates and reports), and the
   * report is rendered — a deep link that quietly ignored half of what it was handed
   * would show the recipient a different screen than the author saw.
   */
  const [urlAddress, patchAddress, addressIssues] = useValidatedUrlState(
    SESSION_ADDRESS_KEYS,
    decodeSessionAddress,
    { history: 'push' },
  )
  // A session in the address ends the start New session asked for, however it was opened
  // (the list, the Table, a link, the start itself): Back then shows the list.
  useEffect(() => {
    if (urlAddress.address) useNewSessionDialog.getState().stopComposing()
  }, [urlAddress.address])
  // The sheet for the beside session goes when that session does: left open, it would
  // appear over the surface by itself the next time anything is opened beside.
  if (detailBeside && !urlAddress.beside) {
    setDetailBeside(false)
    setDetailOpen(false)
  }

  const [importState, setImportState] = useUrlState(['import'])
  const queryClient = useQueryClient()

  /**
   * THE EPISODE THIS SCREEN IS CURRENTLY ACTING IN. It starts again whenever the
   * boundary key changes — to a key never seen or to one seen before, which is the
   * whole point (see `AuthorityEpisode`). Adjusted during render because that is where
   * the change is observable and an effect may not set state here.
   */
  const [episode, setEpisode] = useState<AuthorityEpisode>({
    key: boundary.key,
    n: 1,
  })
  if (episode.key !== boundary.key) {
    setEpisode({ key: boundary.key, n: episode.n + 1 })
  }
  const episodio = episode.n

  /**
   * HOW MANY PAGES THE LIST HAS ASKED FOR. Load more asks again for a longer
   * page of each half, up to the engine's ceiling; a new episode starts from one page.
   * The rows already read stay on screen while the longer page comes, but only when they
   * are THIS episode's previous page still in the cache (`keepPage`), never another
   * tenant's or epoch's, and never an entry a departed read bit removed.
   */
  const [more, setMore] = useState({ episode: episodio, pages: 1 })
  const pages = more.episode === episodio ? more.pages : 1
  const limitAt = (n: number) => Math.min(PAGE_LIMIT * n, LIST_CEILING)
  const listLimit = limitAt(pages)
  const loadMore =
    listLimit < LIST_CEILING
      ? () => setMore({ episode: episodio, pages: pages + 1 })
      : undefined

  /** Where each half's standing refusal is recorded, for THIS episode. */
  const liveMark = `${episodio}|live`
  const runMark = `${episodio}|run`

  /**
   * ⛔ NO WORKSPACE IN THE KEY, THE REQUEST OR THE FENCE — and this is a correction,
   *    not a simplification. This view used to send `workspace_id` to the live list and
   *    append the selected workspace to its cache key. The engine's handler never reads
   *    that field (`modules/sessions/api.go` builds its query from limit/cursor alone),
   *    the run list has no such parameter at all, and the stream is tenant-wide — so the
   *    console was partitioning its cache, and its authority fence, by a filter that did
   *    not exist. What the operator saw was a global inventory dressed as a scoped one.
   *
   *    The scope is now stated instead of implied (the tenant-wide notice below), and
   *    the topbar selector is left alone: it is a real selection for the views that DO
   *    scope by it, and changing it here manufactures no departure — see the label.
   */
  const liveKeyAt = useCallback(
    (limit: number) =>
      sessionsKeys.liveScoped(activeTenant, boundary.epoch, { limit }),
    [activeTenant, boundary.epoch],
  )
  const runsKeyAt = useCallback(
    (limit: number) =>
      agentOpsKeys.runsScoped(activeTenant, boundary.epoch, { limit }),
    [activeTenant, boundary.epoch],
  )
  const liveKey = useMemo(() => liveKeyAt(listLimit), [liveKeyAt, listLimit])
  const runsKey = useMemo(() => runsKeyAt(listLimit), [runsKeyAt, listLimit])
  /** The shorter page's rows, held while the longer one is read: only the page just
   * before it under the SAME tenant and epoch, never an answer from another scope. */
  // Read from the cache by key, never from the observer's last answer: an entry removed
  // when a read bit left (the departure handling below) cannot come back as a placeholder.
  const keepPage =
    <T,>(keyAt: (limit: number) => QueryKey) =>
    // The observer's own previous answer is ignored on purpose (see above).
    (_previous: T | undefined): T | undefined =>
      pages > 1
        ? queryClient.getQueryData<T>(keyAt(limitAt(pages - 1)))
        : undefined

  const profilesQuery = useQuery({
    queryKey: agentOpsKeys.profiles(activeTenant, boundary.epoch, {
      limit: 200,
    }),
    queryFn: ({ signal }) =>
      agentOpsApi.listProfiles({ limit: 200 }, { signal }),
    enabled: canProfileRead && !!activeTenant,
  })
  const profileNameByRef = useMemo(() => {
    const map = new Map<string, string>()
    for (const p of profilesQuery.data?.items ?? []) {
      const name = profileName(p) ?? p.driver
      if (name) map.set(p.profile_ref, name)
    }
    return map
  }, [profilesQuery.data])

  /**
   * ⛔ A NEW READER DOES NOT INHERIT THE PREVIOUS ONE'S PERMISSION TO PAINT.
   *
   * The marks live with this mount; the QueryCache outlives it. So a page read
   * successfully, then refused, then failed with an ordinary outage leaves an entry
   * holding PRE-REFUSAL rows whose last error is a plain 500 — and a fresh mount, with
   * no memory of the refusal, would have read that as "an outage over good data" and
   * painted it. The refusal was real and nothing has answered since.
   *
   * A reader arriving over a query that is already in a failed state cannot tell an
   * inherited outage from an inherited refusal, and must not guess: it starts with the
   * mark set and lifts it the same way as any other — with an answer of its own. React
   * Query re-fetches a query left in error on mount, so that answer is one round trip
   * away and nothing is lost but the right to paint in the meantime. A cached entry in
   * a SUCCESSFUL state is a different matter: its data is what a read last returned,
   * and it is admitted as it always was.
   */
  // Every page size a Load more may have read is inherited, not only the first.
  const [refusals, setRefusals] = useState<RefusalMarks>(() =>
    marcasHeredadas(
      queryClient,
      Array.from({ length: LIST_CEILING / PAGE_LIMIT }, (_, i) =>
        limitAt(i + 1),
      ).flatMap(
        (limit) =>
          [
            [liveKeyAt(limit), `${episodio}|live`],
            [runsKeyAt(limit), `${episodio}|run`],
          ] as const,
      ),
    ),
  )

  const liveQuery = useQuery<ListResponse<LiveDTO>>({
    queryKey: liveKey,
    // The request is pinned to the context its KEY was built for, and carries the
    // query's own abort signal: a read cannot be answered under a tenant this entry
    // never named, and a boundary that moves aborts it instead of letting it land.
    //
    // The outcome is also where this half's admission is decided: a refusal leaves a
    // mark that only a SUCCEEDING read in the same context lifts. An abort is not an
    // outcome of the read at all and marks nothing.
    queryFn: async ({ signal }) => {
      try {
        const answer = await sessionsApi.live(
          { limit: listLimit },
          { tenant: activeTenant, signal },
        )
        setRefusals((prev) => sinMarca(prev, liveMark))
        return answer
      } catch (failure) {
        if (esRechazo(failure)) setRefusals((prev) => conMarca(prev, liveMark))
        throw failure
      }
    },
    enabled: canLiveRead,
    placeholderData: keepPage<ListResponse<LiveDTO>>(liveKeyAt),
  })

  // The folders' names, for the rail's workspace rows and every row's folder: the one read
  // the sidebar, Overview and the cockpit name a folder by.
  const workspaceNames = useListedFolderNames(200)
  const runsQuery = useQuery<ListResponse<RunDTO>>({
    queryKey: runsKey,
    queryFn: async ({ signal }) => {
      try {
        const answer = await agentOpsApi.listRuns(
          { limit: listLimit },
          { tenant: activeTenant, signal },
        )
        setRefusals((prev) => sinMarca(prev, runMark))
        return answer
      } catch (failure) {
        if (esRechazo(failure)) setRefusals((prev) => conMarca(prev, runMark))
        throw failure
      }
    },
    enabled: canRunRead,
    refetchInterval: 8_000,
    placeholderData: keepPage<ListResponse<RunDTO>>(runsKeyAt),
  })

  /**
   * WHAT MAY BE PAINTED IS WHAT IS ADMITTED NOW — one decision per half, made before
   * anything is derived, so the grid, the tiles, the origin column, the filters, the
   * search index and the open card all answer to the same rule instead of each
   * repeating it.
   *
   * ⛔ THE DEFECT THIS REPLACES. `enabled` only stops a query being ISSUED. React Query
   *    keeps the last `data` when a later fetch fails, and holds it for `gcTime` (five
   *    minutes, query.ts:24) when the read bit leaves. Neither list was gated on the
   *    CURRENT permission or the CURRENT error, so after a success the refused half
   *    kept its rows in the grid, its stream overrides, its share of the summary tiles
   *    and its clickable target — under a warning strip that said the half could not be
   *    read. A strip beside the table is not exclusion (review 2026-09-07).
   *
   * A half that BROKE is not a half that was refused: it keeps its last answer (see
   * `esRechazo`). And neither state says anything about the other half, or about
   * `sessions:run:write`, which is its own grant and stays where it is.
   *
   * ⛔ AND A REFUSAL OUTLIVES THE ERROR THAT REPORTED IT (review finding 1). Reading only the
   *    CURRENT error made `success → 500 → 403 → 500` end admitted, because by the last
   *    step the 403 was no longer the query's error and the pre-refusal page was still
   *    in the cache. The standing mark is therefore consulted as well, and it is lifted
   *    by one thing only: a read that succeeded in this context. An outage after a
   *    refusal is still a refused half that has not answered since.
   */
  const liveAdmitted =
    canLiveRead && !esRechazo(liveQuery.error) && !refusals[liveMark]
  const runAdmitted =
    canRunRead && !esRechazo(runsQuery.error) && !refusals[runMark]

  /**
   * EVERY DEPARTURE IS COUNTED, AND COUNTED ONCE. The generation of a half moves on
   * whenever it stops being admitted — a refusal, a read bit that left, a context that
   * changed — and never moves back. Anything stamped with the generation it was chosen
   * under is therefore retired for good at that moment, instead of waiting to see
   * whether the half ever looks admitted again.
   *
   * Adjusting state during render is how a transition is observed here: an effect may
   * not set state in this codebase (react-hooks/set-state-in-effect), and there is no
   * callback for "a permission stopped being granted". React re-renders with the new
   * value before committing, so nothing is painted from the stale one.
   */
  const [admission, setAdmission] = useState<AdmissionState>(ADMISSION_AT_MOUNT)
  if (admission.live !== liveAdmitted || admission.run !== runAdmitted) {
    setAdmission({
      live: liveAdmitted,
      run: runAdmitted,
      liveGen: admission.liveGen + (admission.live && !liveAdmitted ? 1 : 0),
      runGen: admission.runGen + (admission.run && !runAdmitted ? 1 : 0),
    })
  }

  /**
   * A READ BIT THAT LEFT TAKES ITS CACHE WITH IT. Without this the entry survives for
   * `gcTime` and, being inside `staleTime`, is served INSTANTLY and silently the moment
   * the bit comes back — the old rows painted for a permission that has only just been
   * restored, with no request made under it. Regaining a permission has to mean asking
   * again, so the entry is dropped and re-admission starts from a fetch.
   *
   * Removing by the boundary-scoped prefix takes every workspace variant of that half's
   * list, which is the point: no workspace's rows survive the bit either.
   *
   * A REFUSAL is deliberately not removed here: the refusal IS the query's error, the
   * notice above the table is derived from it, and dropping it would erase the only
   * account the operator gets of what happened. Nothing can be resurrected from it in
   * the meantime — `liveAdmitted`/`runAdmitted` exclude a refused half until a fetch
   * SUCCEEDS under the current admission, and React Query re-fetches a query left in
   * error on its next mount.
   */
  useEffect(() => {
    if (canLiveRead) return
    queryClient.removeQueries({
      queryKey: sessionsKeys.liveScoped(activeTenant, boundary.epoch),
    })
  }, [canLiveRead, queryClient, activeTenant, boundary.epoch])

  useEffect(() => {
    if (canRunRead) return
    queryClient.removeQueries({
      queryKey: agentOpsKeys.runsScoped(activeTenant, boundary.epoch),
    })
  }, [canRunRead, queryClient, activeTenant, boundary.epoch])

  /**
   * ⛔ REFRESH ONLY WHAT CAN BE READ. Both queries are already guarded with `enabled`,
   *    but the button called `refetch()` on BOTH without looking at the permission, and `refetch` is
   *    an explicit order: it asks the engine for a read this operator has no right to make, and
   *    the response is a 403 that nobody shows. The `enabled` guard protects the
   *    automatic load and not this one.
   */
  const refrescarLegibles = useCallback(() => {
    if (canLiveRead) void liveQuery.refetch()
    if (canRunRead) void runsQuery.refetch()
  }, [canLiveRead, canRunRead, liveQuery, runsQuery])

  /** No readable source ⇒ the button has nothing to refresh and is not rendered. */

  /**
   * ONE REFRESH IN FLIGHT, AND ONE MORE IF SOMETHING HAPPENED WHILE IT RAN — held by
   * an owner that can END.
   *
   * A burst of frames must not become a burst of requests, and it must not keep
   * cancelling a read that was about to answer. So a hint either starts the read or
   * marks the in-flight one dirty; the dirty flag buys exactly one trailing read when
   * the current one finishes. The record is a ref because it is only ever touched from
   * callbacks and effects — never read while rendering.
   *
   * ⛔ WHY AN OWNER AND NOT AN EPISODE STAMP (independent review R3, 2026-09-08). The
   *    queue used to stamp `episodio` on its work and compare it in a `finally`. That
   *    question — "is the same principal still acting?" — is not the one a queued read
   *    has to answer. Three things end the work and none of them moves the episode:
   *
   *     · THE READ WAS REFUSED. `finally` runs whatever the outcome, and
   *       `refetchQueries` swallows the failure unless told not to (query-core 5.102.8,
   *       `queryClient.js`: `if (!fetchOptions.throwOnError) promise =
   *       promise.catch(noop)`), so a 403 and an admitted answer were the SAME event to
   *       that callback. A hint queued during a read that came back 403 therefore
   *       started another read under the refusal — the returned defect.
   *     · THE VIEW WENT AWAY. The effect had no cleanup, and the promise outlives the
   *       component: React Query cancels the fetch when the last observer leaves
   *       (`query.js` removeObserver → `cancel({ revert: true })`), the callback fires,
   *       and the trailing `refetchQueries` finds the cached entry still there —
   *       `isDisabled()` is false for a query that has been fetched — and issues a
   *       request for a screen nobody is looking at.
   *     · THE LIVE READ BIT LEFT. A queue that survives the gap hands work queued
   *       BEFORE the permission was granted to the permission that has just come back.
   *
   * So the queue IS the owner: one object per (episode, live admission), installed by
   * the effect below and killed by its cleanup — on unmount, on a departure, and on the
   * withdrawal of the live admission (a refusal, a read bit, a boundary). See
   * `ColaPista`.
   */
  const cola = useRef<ColaPista | null>(null)
  useEffect(() => {
    // No admitted live half ⇒ nothing for a hint to refresh, so there is no queue to
    // own. Whatever the previous owner had queued died in the cleanup of the run that
    // installed it, which React has already called by the time this body runs.
    if (!liveAdmitted) {
      cola.current = null
      return
    }
    const mia: ColaPista = {
      episodio,
      enVuelo: false,
      sucio: false,
      vivo: true,
    }
    cola.current = mia
    return () => {
      mia.vivo = false
      if (cola.current === mia) cola.current = null
    }
  }, [episodio, liveAdmitted])

  const refrescarPorPista = useCallback(() => {
    const mia = cola.current
    if (!mia?.vivo) return

    /** Is it still THIS queue's turn? A dead owner — or one already replaced — acts on
     * nothing: not on its own record, and least of all on its successor's. */
    const vigente = () => mia.vivo && cola.current === mia

    const lanzar = () => {
      if (!vigente()) return
      mia.enVuelo = true
      void queryClient
        .refetchQueries(
          { queryKey: liveKey, exact: true },
          {
            // `cancelRefetch` DEFAULTS TO TRUE, i.e. "kill the read that is running and
            // start again" (`queryClient.js` refetchQueries → `Query.fetch`). A hint has
            // no business doing that: the operator's own Refresh, a mount fetch or an
            // invalidation may already be out, and this queue only ever knew about the
            // reads IT started. `false` makes the hint JOIN the running read instead —
            // `Query.fetch` returns the live retryer's promise — so the answer already
            // on its way is what settles this queue, and nothing in flight is thrown
            // away to ask the same question again.
            cancelRefetch: false,
            // And this is what makes the OUTCOME visible at all. Without it the promise
            // is fulfilled however the read ended, so the queue could not tell an
            // admitted answer from a refusal and authorised its trailing read anyway.
            throwOnError: true,
          },
        )
        .then(
          () => false,
          (failure: unknown) => esRechazo(failure),
        )
        .then((rechazada) => {
          if (!vigente()) return
          mia.enVuelo = false
          if (rechazada) {
            // THE READ THIS QUEUE EXISTS TO REPEAT WAS REFUSED. The admission it was
            // acting under is gone NOW — not at the next render, which may well commit
            // after this callback — so the owner ends here and its queued work with it.
            // A restored admission installs a queue of its own, empty.
            mia.vivo = false
            mia.sucio = false
            if (cola.current === mia) cola.current = null
            return
          }
          // An ordinary outage is not a withdrawal (see `esRechazo`): the half keeps its
          // last answer, it is still admitted, and the hint that arrived is still worth
          // exactly one read.
          const seguia = mia.sucio
          mia.sucio = false
          if (seguia) lanzar()
        })
    }

    if (mia.enVuelo) {
      mia.sucio = true
      return
    }
    lanzar()
  }, [queryClient, liveKey])

  /**
   * A FRAME IS A HINT, NOT A ROW. `session` means "the tenant inventory may have
   * changed"; what is on screen still comes from a response this principal was given.
   * The payload is deliberately not read — not merged, not appended, not counted, not
   * turned into a click target, and its timestamp is not admission.
   *
   * A hint can only ask the CURRENT admitted read to run again. It cannot bootstrap a
   * half that is refused, has lost its read bit, or has not yet had an answer of its
   * own: in those states there is no read for it to refresh, and a frame must never be
   * the thing that re-admits one.
   */
  const alLlegarPista = useCallback(() => {
    if (!liveAdmitted) return
    refrescarPorPista()
  }, [liveAdmitted, refrescarPorPista])

  /**
   * The subscription belongs to the EPISODE, not to the URL. Path, token and tenant are
   * unchanged by a same-tenant principal or credential change, so without an explicit
   * owner the previous connection would keep delivering into the new one — and on an
   * A → B → A return the reused boundary key would even make it look correct. The
   * episode is opaque, local and never reused, which is exactly what that lifetime
   * needs; it carries no id, no token and no secret.
   *
   * It is opened only over a live half that is admitted AND has an answer of its own:
   * an initial pending read, a refusal and a lost read bit each leave nothing for a
   * hint to refresh.
   */
  const { status: streamStatus } = useLiveStream<LiveDTO>({
    path: '/v1/m/sessions/stream',
    events: ['session'],
    enabled: liveAdmitted && liveQuery.data !== undefined,
    contextKey: episodio,
    onSnapshot: alLlegarPista,
  })

  /** The observed half is the ADMITTED ANSWER and nothing else. */
  const live = useMemo(
    () => (liveAdmitted ? (liveQuery.data?.items ?? []) : []),
    [liveAdmitted, liveQuery.data],
  )

  /**
   * EXACT-ORIGIN STRIPPING, AT THE INPUT OF THE JOIN. A half that is not admitted
   * contributes an EMPTY list rather than being subtracted afterwards, so a JOINED row
   * loses exactly the half that left and keeps the one that stayed: a session whose run
   * half is refused stops reading "Launched" and remains as the observed row it still
   * is, and one whose observed half is refused keeps its run and loses the telemetry.
   * Doing it here is also what makes every downstream answer agree — rows, counts,
   * filters, search and the open target read the same list.
   */
  const sessions = useMemo(
    () =>
      mergeSessions(
        live,
        runAdmitted
          ? namedByTheirPerson(
              runsQuery.data?.items ?? [],
              principal?.user_id,
              workspaceNames,
            )
          : [],
      ),
    [live, runAdmitted, runsQuery.data, principal?.user_id, workspaceNames],
  )

  /**
   * THE SURFACE OPENS ON THE SESSION THAT MOST NEEDS A PERSON.
   *
   * ⛔ THE FLAGSHIP SCREEN OF THIS CYCLE ARRIVED EMPTY. With no session in the address
   *    the narrative pane said `Select a session`, the context pane said `No session
   *    selected` — two empty states side by side saying the same thing — and 60 % of
   *    the screen was blank on arrival. A DOCUMENT may legitimately open empty. A
   *    WORKBENCH never does: the reference opens on the thread that needs attention,
   *    and so does this.
   *
   * ⛔ AND IT IS NOT A NEW ORDERING. `railOrder(groupSessions(...))` is the rail's OWN
   *    reading order — needs attention first, then working, then settled, most recent
   *    activity inside each — so the session the surface opens on is exactly the row
   *    the rail puts at the top. A second ordering computed here would have been a
   *    second answer to a question the rail already answers, and the two would have
   *    disagreed the first time a group changed.
   *
   * ⛔ IT DOES NOT WRITE THE URL, AND THAT IS THE POINT. The address stays what the
   *    author of a link wrote: a link that names no session still names no session, and
   *    the recipient sees the same default the author saw rather than a url that
   *    rewrote itself under them. `patchAddress` still owns every real choice — the
   *    moment the operator opens a row, the address is theirs. The retired-selection
   *    machinery below is untouched for the same reason: a default is not a selection
   *    that was refused.
   */
  /**
   * ⛔ AND IT NEVER OPENS ON A SESSION THIS EPISODE ALREADY RETIRED. That is the R2
   *    invariant — *"restoring a read bit cannot revive a selected target"* — and a
   *    default that ignored it would look exactly like the revival R2 forbids, even
   *    though nothing here is a selection. The latch below is cleared only when the URL
   *    names a session that resolves, i.e. when the operator chooses again, so a row
   *    whose authority walked away stays out of the default until they do.
   */
  const [retiredAddress, setRetiredAddress] = useState<string | null>(null)

  /**
   * ⛔ AND IT DECIDES ONCE, WHICH IS A CORRECTION MEASURED IN A BROWSER, NOT A
   *    REFINEMENT. The first version of this default recomputed on every change to
   *    `sessions`, and `sessions` is a MERGE of two queries that answer at different
   *    times and is then updated by a tenant-wide stream. `task -x console:walk` against
   *    the seeded engine caught what that costs, and it was the walk's only finding on
   *    77 screens:
   *
   *        200    /v1/m/sessions/live/sess-coder-9c21
   *        FAILED /v1/m/sessions/stream?ref=sess-coder-9c21   net::ERR_ABORTED
   *        200    /v1/m/sessions/live/by-id/01a0b46a-b277-…
   *
   *    The run half arrived first, the default resolved to a run-keyed address, the work
   *    pane subscribed to its stream — and then the observed half landed, the merged row
   *    changed address shape, and the subscription was torn down mid-open.
   *
   *    An aborted stream is the cheap half of the cost. The expensive half is that the
   *    surface MOVED under whoever was reading it: a default that follows the list makes
   *    the newest session steal the pane from the one an operator opened the screen to
   *    read. A default is a starting point, not a live query.
   *
   *    So: nothing is defaulted while either half is still loading — "the session that
   *    most needs a person" cannot be decided from half a list — and once a default is
   *    chosen it is LATCHED. It moves only if its row leaves the list or is retired, and
   *    any real selection is the operator's, through `patchAddress`.
   */
  const [latchedDefault, setLatchedDefault] = useState<string | null>(null)
  // An archived or snoozed session is folded out of the rail's order (`railOrder`), so it
  // is never the one opened by default either; a link to it still opens it.
  const finishedShown = usePreferencesStore((s) => s.finishedShown)
  const setFinishedShown = usePreferencesStore((s) => s.setFinishedShown)
  const railOrdered = useMemo(
    () => railOrder(groupSessions(sessions), false, false, true, finishedShown),
    [sessions, finishedShown],
  )
  const listSettling = liveQuery.isLoading || runsQuery.isLoading
  const railDefault = chooseDefaultAddress({
    settling: listSettling,
    order: railOrdered,
    retiredAddress,
    latched: latchedDefault,
    // Only the signed-in person's own session is ever opened by default.
    userId: principal?.user_id ?? null,
  })
  // Adjusted during render, like the address latch below and for the same reason: this
  // is where the change is observable, and the guard makes it converge in one pass.
  if (!listSettling && railDefault !== latchedDefault) {
    setLatchedDefault(railDefault)
  }

  /**
   * THE ADDRESS BECOMES AN ADMITTED SELECTION — ONCE, WHEN IT CHANGES.
   *
   * Adjusted during render because that is where the change is observable and an effect
   * may not set state in this codebase. The guard is the ADDRESS, never the episode or
   * the admission, and that is the whole correctness of it: re-stamping on anything but
   * an address change would undo the one-way retirement below, and a returning
   * permission would reopen a card the operator never re-chose — the defect review R2
   * found in this file and the one the generation stamps exist to close.
   *
   * ROW-BACKING IS READ FROM THE PAGE, AT THE INSTANT OF THE CHANGE. A click resolves
   * the row it clicked, so a session opened from the list keeps exactly the authority
   * it always had: refuse the half that row was made of and the card goes with it. A
   * COLD DEEP LINK has no page yet, so it is not row-backed — the same standing a
   * target the card navigated to has always had. That is not a loophole: the card's own
   * reads are answered by the engine, which refuses what this principal may not read.
   */
  const [seenAddress, setSeenAddress] = useState<string | null>(null)
  if (seenAddress !== urlAddress.address) {
    setSeenAddress(urlAddress.address)
    const intent = urlAddress.address
      ? targetFromAddress(urlAddress.address)
      : null
    if (!intent) setSelection(null)
    else {
      const row = sessions.find((s) => addressOf(s) === urlAddress.address)
      setSelection({
        episode: episodio,
        needsLive: !!row?.live,
        needsRun: (row?.runs.length ?? 0) > 0,
        liveGen: admission.liveGen,
        runGen: admission.runGen,
        target: intent,
      })
    }
  }

  const [seenBeside, setSeenBeside] = useState<string | undefined>()
  const [besideSelection, setBesideSelection] = useState<Selection | null>(null)
  if (seenBeside !== urlAddress.beside) {
    setSeenBeside(urlAddress.beside)
    const intent = urlAddress.beside
      ? targetFromAddress(urlAddress.beside)
      : null
    const row = sessions.find((s) => addressOf(s) === urlAddress.beside)
    setBesideSelection(
      intent
        ? {
            episode: episodio,
            needsLive: !!row?.live || !!intent.liveRef || !!intent.sessionRef,
            needsRun: (row?.runs.length ?? 0) > 0 || !!intent.runRef,
            liveGen: admission.liveGen,
            runGen: admission.runGen,
            target: intent,
          }
        : null,
    )
  }

  const rows = useMemo(
    () =>
      byTableGroup(sessions).filter((s) => {
        if (source !== ALL && s.provenance !== (source as Provenance))
          return false
        if (state !== ALL) {
          const [half, value] = state.split(':')
          if (half === 'obs' && s.live?.cc_state !== value) return false
          if (half === 'run' && !s.runs.some((r) => r.state === value))
            return false
        }
        return true
      }),
    [sessions, state, source],
  )

  // The header's two figures (Root, 09): how many sessions, and how many run now, by the
  // same rule as the rail's Active section.
  const counts = useMemo(
    () => ({
      total: sessions.length,
      running: workingCount(sessions),
    }),
    [sessions],
  )

  // A page that reports has_more is a page, not the estate. Provenance in THIS TABLE
  // is joined over what is loaded, so a run older than the run page would leave its
  // session reading "discovered" here. Say so rather than let the column imply a
  // completeness it does not have — the card resolves each session against the
  // engine, which is where the answer has to be right.
  //
  // Only an ADMITTED half can declare its page truncated: `has_more` from a read that
  // is no longer admitted is a fact about somebody else's answer, and it would make the
  // notice appear — or, worse, disappear — for a page that is not being shown.
  const truncated =
    (liveAdmitted && (liveQuery.data?.has_more ?? false)) ||
    (runAdmitted && (runsQuery.data?.has_more ?? false))

  // THE RUN HALF WAS NOT READ. Missing permission, a refusal or a failed lookup all
  // mean the same thing here: a row with no runs is a row nothing could be checked
  // against, and rendering it "Discovered" would state a fact this list does not hold
  // (contrast finding, 2026-08-10 — a notice beside the table does not unsay the
  // column).
  const originUnknown = !runAdmitted || runsQuery.isError

  // THE STRIP AT THE TOP OF THE LIST (session-strip.tsx): who waits for the person, what
  // runs, and today's cost, from the rows already loaded and the rules the list and Now
  // use. Without the run half, what runs and what it cost are not known, so they are left
  // out; the cost is what today's sessions reported, a session that reported none left out
  // of it, and it is not said while a page cut may hide one of today's sessions. That
  // total across sessions is told only where Usage opens for the person; each session's
  // own cost is on its row in every edition (U1).
  const now = useClock(true, { everyMs: 60_000 })
  const { listed } = useViewAccess()
  const usagePath = useUsagePath()
  const strip = useMemo(() => {
    const floor = dayIsFloorOf(
      liveAdmitted ? liveQuery.data : undefined,
      runAdmitted ? runsQuery.data : undefined,
      now,
    )
    const today = originUnknown || floor ? null : dayCost(sessions, now)
    return {
      needYou: sessions.filter((s) => inSection(s, 'attention')).length,
      running: originUnknown ? null : counts.running,
      costMicroUsd: usagePath ? (today?.costMicroUsd ?? null) : null,
      usagePath,
    }
  }, [
    sessions,
    liveAdmitted,
    liveQuery.data,
    runAdmitted,
    runsQuery.data,
    originUnknown,
    counts.running,
    now,
    usagePath,
  ])

  // THE PROFILE DIRECTORY WAS NOT READ, and WHICH of the two ways it was not read.
  // Refused and failed are separate lines because they are separate facts: one is a
  // grant the reader does not hold, the other an answer that did not arrive, and only
  // the second is worth retrying. Both are withheld unless a row in this table actually
  // paints the dash — the cell falls back to the driver the row itself declares, so a
  // table that never needed the directory gets no notice about it.
  const profileNamesUnread = sessions.some(
    (s) =>
      s.profileRef && !profileNameByRef.get(s.profileRef) && !s.live?.provider,
  )
  const profileNamesRefused = !canProfileRead && profileNamesUnread
  const profileNamesFailed =
    canProfileRead && profilesQuery.isError && profileNamesUnread

  // An error blanks the table ONLY when it leaves nothing to show. A failed run lookup
  // while the observed half answered must not throw away the rows that DID arrive: it
  // becomes the "origin not read" column and the notice above, which is the honest
  // reading — half the picture, said out loud, beats an error page over data we have.

  const columns = useMemo<TableColumn<UnifiedSession>[]>(
    () => [
      {
        id: 'session',
        /* THE WIDTH IS DECLARED BECAUSE THE TABLE IS FIXED. Under `table-fixed` a column that
           claims nothing is handed an equal share of what is left, and a cell that does not fit
           its share is painted over the next one: at 1440 px «Managed by Olivares» covered the
           state and the model ran into the tokens. So every column claims what its longest
           usual value takes, and this one, the name an operator reads the row by, the most. A
           region narrower than the sum scrolls sideways inside the table. (150 is TanStack's
           default and means "unset", so it is not a value any column here declares.)

           A phone has no room for the claims: there none is made and the columns share the
           region. */
        size: phone ? undefined : 320,
        // Searched by label AND by every reference: naming a row after the run an
        // operator typed must not make it unfindable by the session id the ledger,
        // the API and any saved deep link use.
        accessorFn: (s) => sessionSearchKey(s),
        header: t('cols.session'),
        cell: ({ row }) => {
          const label = sessionTitle(row.original, t('untitled'))
          const ref = row.original.sessionRef
          /* ONE LINE, AND THE REFERENCE IS NOT LOST. The cell stacked the label over
             the session reference, which with the INSTANCE column's own stack made
             every row 110 px — and the widest column carried the least information.
             The reference stays: it is still what `accessorFn: sessionSearchKey`
             searches, so typing an id still finds the row; it is on the `title` here;
             and it is printed in full in the inspector's identifiers block. */
          /* …AND THE ROW STAYS ADDRESSABLE WITHOUT BEING READABLE. `data-address`
             paints nothing: it carries the row's ADDRESS — `addressOf(s) === s.key`,
             one of `sess:`/`live:`/`run:` plus the reference — which is the same string
             the URL carries and the rail paints as `data-address` (work-rail.tsx:106).
             It exists because once the label became a NAME, nothing in the row's DOM
             named which session the row is: every observed row of one tool paints the
             same name (`Claude Code`, or `Untitled session` with no tool), so a test (or any other reader) locating a row by its
             text can no longer tell two of them apart — and an assertion that a row
             LEFT would hold for a row that never announced itself. The address is the
             one name that covers all three row kinds: `sessionRef` alone is undefined
             on a run-only row. */
          return (
            <span
              className="block truncate text-caption font-medium text-foreground"
              data-address={addressOf(row.original)}
              title={ref && ref !== label ? `${label} · ${ref}` : label}
            >
              {label}
            </span>
          )
        },
      },
      {
        id: 'provenance',
        size: phone ? undefined : 104,
        meta: { className: 'px-2' },
        accessorFn: (s) =>
          originUnknown && s.provenance === 'discovered'
            ? 'unknown'
            : s.provenance,
        header: t('cols.provenance'),
        cell: ({ row }) => (
          <ProvenanceChip
            provenance={row.original.provenance}
            unknown={originUnknown}
          />
        ),
      },
      {
        // Which provider INSTANCE the row belongs to: the profile it is attributed to, after
        // the channel it was folded from when Olivares did not launch it (Origin says that it
        // did). Legacy rows honestly show nothing.
        id: 'instance',
        size: phone ? undefined : 140,
        meta: { className: 'px-2' },
        accessorFn: (s) => s.profileRef ?? s.attribution ?? '',
        header: t('cols.instance'),
        cell: ({ row }) => {
          const s = row.original
          const a = s.live?.attribution
          const scoped = !!a && a !== 'legacy' && a !== 'managed'
          if (!scoped && !s.profileRef)
            return <span className="text-muted-foreground">—</span>
          /* ⛔ A FIELD LABEL IS NOT A VALUE, AND THIS RUNG USED TO BE ONE. The last
             fallback here was `t('context.profile')` — "Provider profile", the label
             the context pane puts BESIDE this reference — so a refused
             `sessions:profile:read`, a failed lookup and a reference outside the page
             the engine returned all painted a name no profile in the estate carries,
             and the three were indistinguishable from a real one.

             The ladder is now facts only: the name the directory read answered, else
             the driver THIS ROW declares (`live.provider`), else nothing. With nothing
             the cell paints the same quiet dash an empty cell paints and keeps the
             whole reference on `title=` — the one place this screen has always left an
             identifier reachable without reading it out. */
          const profileLabel = s.profileRef
            ? (profileNameByRef.get(s.profileRef) ?? s.live?.provider ?? null)
            : null
          return (
            <span className="flex min-w-0 items-center gap-1.5">
              {scoped && <AttributionChip attribution={a} />}
              {s.profileRef && (
                <span
                  className="min-w-0 truncate text-metadata text-muted-foreground"
                  title={s.profileRef}
                >
                  {profileLabel ?? (
                    /* ⛔ THE DASH SAYS "not known" TO A READER WHO CANNOT SEE IT. On its
                       own it is a glyph, and the only accessible text on this cell was
                       the raw `ppf_…` reference on `title` — which names the profile
                       without saying that its NAME is the thing missing. The words are
                       `sr-only` and not an `aria-label`: an `aria-label` on a generic
                       `span` with no role is not reliably exposed. The reference stays
                       on `title=`, where it always was. */
                    <>
                      <span aria-hidden="true">{'—'}</span>
                      <span className="sr-only">
                        {t('cols.instanceUnknown')}
                      </span>
                    </>
                  )}
                </span>
              )}
            </span>
          )
        },
      },
      {
        id: 'state',
        size: phone ? undefined : 112,
        meta: { className: 'px-2' },
        accessorFn: (s) => {
          const display = sessionDisplayState(s)
          return display.runState ?? display.observedState ?? ''
        },
        header: t('cols.state'),
        cell: ({ row }) => {
          const s = row.original
          const run = primaryRun(s.runs)
          /* `flex-nowrap`: the observed state and the run state are two
             facts about one row and they belong on one line. `flex-wrap` stacked them
             the moment the column narrowed, which doubled the height of every row in
             the table to keep two 20 px badges apart. */
          return (
            <span className="flex flex-nowrap items-center gap-1">
              <SessionStateBadge run={run} live={s.live} />
              {!s.live && !run && (
                <span className="text-muted-foreground">—</span>
              )}
            </span>
          )
        },
      },
      {
        id: 'control',
        size: phone ? undefined : 112,
        meta: { className: 'px-2' },
        accessorFn: (s) => s.control,
        header: t('cols.control'),
        cell: ({ row }) => {
          const run = primaryRun(row.original.runs)
          const level = (
            <span className="block truncate text-caption text-muted-foreground">
              {t(`card.control.${row.original.control}`)}
            </span>
          )
          // A session that sleeps has one next step, and whoever it is theirs to take has it
          // here, in place of the words for what could be done with it.
          return run &&
            isAsleepRun(run) &&
            canRunWrite &&
            !launchedByAnother(run, principal?.user_id) ? (
            <Suspense fallback={level}>
              <ResumeButton run={run} caps={MAY_RESUME} />
            </Suspense>
          ) : (
            level
          )
        },
      },
      {
        id: 'action',
        size: phone ? undefined : 160,
        meta: { className: 'px-2' },
        accessorFn: (s) => s.live?.current_action ?? '',
        header: t('cols.action'),
        enableSorting: false,
        cell: ({ row }) => {
          const v = row.original.live?.current_action
          return v ? (
            <ActionName value={v} className="block truncate" copy={false} />
          ) : (
            <span className="text-muted-foreground">—</span>
          )
        },
      },
      {
        id: 'model',
        size: phone ? undefined : 140,
        meta: { className: 'px-2' },
        accessorFn: (s) => sessionModelRef(primaryRun(s.runs), s.live) ?? '',
        header: t('cols.model'),
        cell: ({ getValue, row }) => {
          const v = getValue<string>()
          // The model by its name; the id it sorts and filters by is the hover.
          return v ? (
            <span
              className="block truncate text-caption text-muted-foreground"
              title={v}
            >
              <CatalogModelName
                id={v}
                run={primaryRun(row.original.runs)}
                profileRef={row.original.profileRef}
              />
            </span>
          ) : (
            <span className="text-muted-foreground">—</span>
          )
        },
      },
      {
        id: 'tokens',
        size: phone ? undefined : 136,
        meta: { className: 'px-2' },
        accessorFn: (s) =>
          s.live ? s.live.input_tokens + s.live.output_tokens : -1,
        header: t('cols.tokens'),
        cell: ({ row }) => {
          const l = row.original.live
          return l ? (
            <span className="font-mono text-caption tabular-nums text-muted-foreground">
              {formatTokens(l.input_tokens, lang)} /{' '}
              {formatTokens(l.output_tokens, lang)}
            </span>
          ) : (
            <span className="text-muted-foreground">—</span>
          )
        },
      },
      {
        id: 'cost',
        size: phone ? undefined : 80,
        meta: { className: 'px-2' },
        accessorFn: (s) => s.live?.cost_micro_usd ?? -1,
        header: t('cols.cost'),
        cell: ({ row }) => {
          const l = row.original.live
          return l ? (
            <span className="font-mono text-caption tabular-nums text-foreground">
              {formatMicroUsd(l.cost_micro_usd, { locale: lang })}
            </span>
          ) : (
            <span className="text-muted-foreground">—</span>
          )
        },
      },
      {
        id: 'lastSeen',
        // The phrase is a relative time, and 8 rem is what it takes in the longest
        // of the console languages.
        size: phone ? undefined : 128,
        accessorFn: (s) => s.lastActivityMs,
        header: t('cols.lastSeen'),
        meta: { className: 'min-w-0 pl-2' },
        cell: ({ row }) =>
          row.original.lastActivityMs > 0 ? (
            <RelTimeLabel
              className="block truncate"
              ts={new Date(row.original.lastActivityMs).toISOString()}
            />
          ) : (
            <span className="truncate text-muted-foreground" title="—">
              —
            </span>
          ),
      },
    ],
    [
      t,
      lang,
      originUnknown,
      phone,
      profileNameByRef,
      canRunWrite,
      principal?.user_id,
    ],
  )

  /**
   * The open card, admitted NOW. A selection survives only while the context it was
   * made in still holds and every half the clicked row was made of is STILL IN THE SAME
   * ADMISSION it was chosen under.
   *
   * ⛔ HIDING IS NOT RETIRING (review R2). This used to ask only whether the half looks
   *    admitted at this instant, so the intent sat in state waiting: restoring the read
   *    bit brought the old card straight back — before the new read had answered, and
   *    again after that read answered with NO ROWS AT ALL. The card was reopened by a
   *    permission returning, not by anything the operator chose or the engine sent.
   *
   * Comparing the generation instead makes the retirement one-way: the moment the half
   * left, its generation moved, and this stamp cannot match again. Coming back is a new
   * admission, and opening a session under it takes a fresh click on a row that is
   * currently there.
   *
   * ⛔ AND THE SAME HAD TO BE TRUE OF THE CONTEXT ITSELF (review, 2026-09-08). The stamp
   *    used to be the boundary FENCE, which A → B → A recreates: with both read bits
   *    still effective, neither generation moved, the fence matched again, and A's old
   *    card reopened — through two pending reads and then an answer with no rows in it.
   *    The stamp is now the EPISODE, which counts departures and never repeats.
   */
  const target =
    selection &&
    selection.episode === episodio &&
    (!selection.needsLive ||
      (liveAdmitted && selection.liveGen === admission.liveGen)) &&
    (!selection.needsRun ||
      (runAdmitted && selection.runGen === admission.runGen))
      ? selection.target
      : null
  const besideTarget =
    besideSelection &&
    besideSelection.episode === episodio &&
    (!besideSelection.needsLive ||
      (liveAdmitted && besideSelection.liveGen === admission.liveGen)) &&
    (!besideSelection.needsRun ||
      (runAdmitted && besideSelection.runGen === admission.runGen))
      ? besideSelection.target
      : null

  const besideToClear = urlAddress.beside && !besideTarget
  useEffect(() => {
    if (besideToClear)
      patchAddress(
        {
          [BESIDE_PARAM]: undefined,
          ...(urlAddress.pane === 'beside'
            ? { [PANE_PARAM]: 'narrative' }
            : {}),
        },
        { history: 'replace' },
      )
  }, [besideToClear, patchAddress, urlAddress.pane])

  /**
   * THE ADDRESS OUTLIVED THE AUTHORITY THAT CHOSE IT — SAY SO, AND CLEAR IT.
   *
   * A retirement leaves the URL naming a session the screen is no longer showing. That
   * is the one state a deep-linkable surface must not sit in quietly: the operator
   * copies the link, the recipient is shown something else, and neither is told. So the
   * key goes (a REPLACE — a value that was never in effect is not a place to go Back
   * to), and the fact is LATCHED across that cleanup so the notice survives long enough
   * to be read. It clears when a session is successfully open again.
   *
   * Both halves are adjusted during render; the clearing itself is a navigation and
   * lives in the effect below, which sets no state.
   */
  /* ⛔ THE RETIREMENT MACHINERY READS THE **URL**, NOT THE EFFECTIVE ADDRESS, and the
     difference is the whole reason the two are separate values. A retirement
     is a statement about a session the OPERATOR chose: their link named it and their
     authority moved. The surface's default named nothing and was chosen by nobody, so
     it can neither be retired nor produce the notice that says a choice expired — and
     a `patchAddress` clearing a key that is already absent would be a navigation for
     no reason on every render of an empty address. The state itself is declared beside
     `railDefault` above, because the default reads it. */
  if (urlAddress.address && !target && retiredAddress !== urlAddress.address)
    setRetiredAddress(urlAddress.address)
  if (urlAddress.address && target && retiredAddress !== null)
    setRetiredAddress(null)

  const addressToClear =
    urlAddress.address && !target ? urlAddress.address : null
  useEffect(() => {
    if (!addressToClear) return
    // The pane goes with the session it was showing: a narrow screen that opened the
    // retired session's work returns to the list instead of an empty work pane.
    patchAddress(
      {
        [SESSION_PARAM]: undefined,
        [BESIDE_PARAM]: undefined,
        [PANE_PARAM]: undefined,
        [AGENT_PARAM]: undefined,
      },
      { history: 'replace' },
    )
  }, [addressToClear, patchAddress])

  /**
   * WHAT THE SURFACE SHOWS: the admitted target the URL named, or — when the URL names
   * none — the top row of the rail's own order.
   *
   * ⛔ THE DEFAULT DOES NOT GO THROUGH THE SELECTION MACHINERY, AND THE FIRST ATTEMPT
   *    AT THIS DID. Writing it into `address` upstream looked tidier and was wrong in a
   *    way a test caught: `setSelection` only re-runs when the address STRING changes,
   *    so a row that was already the default kept a selection stamped before an
   *    authority change, and clicking it — the same string — re-ran nothing. The row
   *    stayed unopenable. Measured on
   *    `sessions-workspace-view.partial-read-authority.test.tsx`, case
   *    `spr-auth/joined-run-out/observed-target`.
   *
   * ⇒ The machinery exists for the HARD case: an address that arrives cold from a link
   *   with no list behind it, which has to be admitted before anything is shown. A
   *   default never arrives cold — it is READ OFF `sessions`, which is already the
   *   admitted, half-stripped join — so it is derived fresh on every render and an
   *   authority change moves it in the same render that strips the row.
   *
   * ⛔ AND IT IS NOT A SELECTION. It writes no URL, so a link that named no session
   *   still names none and its recipient sees the same default its author saw; it is
   *   never retired, because nobody chose it; and `retiredAddress` is excluded from it,
   *   so the R2 invariant — a read bit coming back cannot revive a target the operator
   *   never re-chose — holds by construction and not by argument.
   */
  const shownTarget =
    target ?? (railDefault ? targetFromAddress(railDefault) : null)
  const shownAddress = target ? urlAddress.address : railDefault
  const address = useMemo(
    () => ({ ...urlAddress, address: shownAddress }),
    [urlAddress, shownAddress],
  )

  /**
   * THE OPEN SESSION, RESOLVED ONCE. The panes and the detail card are two views of
   * one answer, and the resolution carries an SSE subscription — so it is read here
   * and handed down, rather than each surface asking the engine for the same row.
   */
  const resolution = useSessionResolution(shownTarget)
  const besideResolution = useSessionResolution(besideTarget)
  const threadInBar = useThreadInBar(address, resolution, besideResolution)

  /** Opening the session that is beside takes it out of the beside slot, and the pane
   * that named that slot goes with it: `pane=beside` without a `beside` is refused. */
  const leaveBesideFor = useCallback(
    (address: string) =>
      address === urlAddress.beside
        ? {
            [BESIDE_PARAM]: undefined,
            ...(urlAddress.pane === 'beside'
              ? { [PANE_PARAM]: 'narrative' }
              : {}),
          }
        : {},
    [urlAddress.beside, urlAddress.pane],
  )
  /** An agent's page is its session's: another session opens on its own conversation. */
  const leaveAgent = useMemo(
    () => ({
      [AGENT_PARAM]: undefined,
      ...(agentOfPanel(urlAddress.panel) ? { [PANEL_PARAM]: 'agents' } : {}),
    }),
    [urlAddress.panel],
  )
  const openBeside = useCallback(
    (s: UnifiedSession) => {
      if (!shownAddress || addressOf(s) === shownAddress) return
      patchAddress({
        [SESSION_PARAM]: shownAddress,
        [BESIDE_PARAM]: addressOf(s),
        [PANE_PARAM]: 'narrative',
      })
    },
    [shownAddress, patchAddress],
  )
  const closeBeside = useCallback(() => {
    patchAddress({
      [BESIDE_PARAM]: undefined,
      ...(urlAddress.pane === 'beside' ? { [PANE_PARAM]: 'narrative' } : {}),
    })
  }, [patchAddress, urlAddress.pane])

  /**
   * OPENING A SESSION IS A NAVIGATION, and the address is the only thing written here.
   * The adjustment above turns it into an admitted selection, so there is exactly one
   * writer of what is on screen and the URL can never disagree with the card.
   */
  /** The RAIL opens a session: the panes are the destination, no modal. */
  const openFromRail = useCallback(
    (s: UnifiedSession) => {
      // Below `xl` one pane is in front: opening a session from the list brings its
      // work forward, so a phone goes list → detail in one tap (AU5-06). The list as its
      // own destination (`pane=rail`) does the same at any width, or the click would leave
      // the list on screen. Otherwise, at `xl`, the pane in the address is left as it is.
      const narrow =
        typeof window !== 'undefined' &&
        typeof window.matchMedia === 'function' &&
        !window.matchMedia('(min-width: 80rem)').matches
      patchAddress({
        [SESSION_PARAM]: addressOf(s),
        ...leaveBesideFor(addressOf(s)),
        ...leaveAgent,
        ...(narrow || urlAddress.pane === 'rail'
          ? { [PANE_PARAM]: 'narrative' }
          : {}),
      })
    },
    [patchAddress, leaveBesideFor, leaveAgent, urlAddress.pane],
  )

  /**
   * The TABLE opens a session AND its detail sheet — which is exactly what a row click
   * on this screen did before the work surface, and taking that away would have removed a function
   * from the table in the same commit that promised to keep it.
   */
  const abrirFila = useCallback(
    (s: UnifiedSession) => {
      patchAddress({
        [SESSION_PARAM]: addressOf(s),
        ...leaveBesideFor(addressOf(s)),
        ...leaveAgent,
      })
      setDetailBeside(false)
      setDetailOpen(true)
    },
    [patchAddress, leaveBesideFor, leaveAgent],
  )

  /** Which pane is in front below `xl`, and which evidence block is open. Both are
   * FACETS of the session on screen, so they replace rather than push: Back means the
   * previous session, not the previous scroll of the same one. */
  const elegirPanel = useCallback(
    (pane: WorkPane) => {
      patchAddress({ [PANE_PARAM]: pane }, { history: 'replace' })
    },
    [patchAddress],
  )

  const elegirPanelTab = useCallback(
    (panel: string) => {
      // The Agents tab names the agent whose page is open; any other tab leaves the page.
      const open =
        panel === 'agents' || agentOfPanel(panel)
          ? undefined
          : agentInAddress(urlAddress)
      patchAddress(
        { [PANEL_PARAM]: panel, [AGENT_PARAM]: open },
        { history: 'replace' },
      )
    },
    [patchAddress, urlAddress],
  )

  /** An agent's page takes the conversation's place, so Back returns to what was there. The
   * side pane keeps the tab the person chose beside an agent's page; otherwise its Agents tab
   * says what the agent holds. */
  const openAgent = useCallback(
    (toolUseId: string | undefined) => {
      patchAddress(
        urlAddress.agent && !agentOfPanel(urlAddress.panel)
          ? { [AGENT_PARAM]: toolUseId }
          : {
              [PANEL_PARAM]: toolUseId ? agentPanel(toolUseId) : 'agents',
              [AGENT_PARAM]: undefined,
            },
        { history: 'push' },
      )
    },
    [patchAddress, urlAddress.agent, urlAddress.panel],
  )

  const elegirEvidencia = useCallback(
    (block: EvidenceBlock) => {
      patchAddress({ [EVIDENCE_PARAM]: block }, { history: 'replace' })
    },
    [patchAddress],
  )

  /** The card navigating to a RELATED session: resolved by the card against the engine,
   * not backed by a row here, so it depends on the context and on nothing else. A
   * target carrying no reference addresses nothing, and moving to it would blank the
   * card while leaving the address bar pointing at the session the operator can still
   * see — so it is refused here rather than half-applied. */
  const navegarDesdeTarjeta = useCallback(
    (next: SessionTarget) => {
      const to = addressFromTarget(next)
      if (to)
        patchAddress(
          detailBeside
            ? { [BESIDE_PARAM]: to }
            : { [SESSION_PARAM]: to, ...leaveBesideFor(to), ...leaveAgent },
        )
    },
    [patchAddress, detailBeside, leaveBesideFor, leaveAgent],
  )

  /** Closing the SHEET leaves the session on screen: the panes are still reading it,
   * and clearing the address would send the operator back to an empty surface. */
  const cerrarTarjeta = useCallback(() => setDetailOpen(false), [])

  const pins = useSessionPins(sessions, runAdmitted && runsQuery.isSuccess)

  const showWorkspaces = canRunRead
  // Managing provider profiles belongs to administrators and developers; members hold
  // sessions:profile:read only so their sessions can resolve assigned profiles.
  const showProfiles = can('sessions:profile:write')
  const loadingCounts = liveQuery.isLoading || runsQuery.isLoading
  /**
   * NEW SESSION IS OFFERED ONCE PER SCREEN (the 26.10.1 review counted four on one screen,
   * and three remained). The list's header carries it while sessions are listed; an empty
   * list shows the composer instead, whose Start is the screen's one primary action, so the
   * header has none there. The Table's empty state and the tabs that list no sessions keep
   * it in their own place.
   */
  const newSession = canRunWrite ? <NewSessionButton size="sm" /> : undefined
  const canImport =
    canRunWrite && can('sessions:output:read') && can('sessions:account:read')
  // THE EMPTY LIST IS A STATE ( V14): the Olivares AI mark, its name, one sentence and
  // the screen's only New session (capture X-state-empty-sessions). It asks for the start
  // composer, which takes the work region as soon as it is asked for; the composer offers the
  // conversations the tools already had through the list's own import.
  const emptyStart = canRunWrite ? (
    composing ? (
      <Suspense fallback={<ViewLoading />}>
        <WorkStart
          onImport={
            canImport ? () => setImportState({ import: '1' }) : undefined
          }
        />
      </Suspense>
    ) : (
      <div className="flex flex-col items-center px-6 pb-12">
        <EmptyState
          icon={<BrandMark className="size-7 text-foreground" />}
          // The first run's main region holds nothing else: the state's name is its
          // heading, under the page's "Sessions", as the start composer's is.
          heading={2}
          title={t('empty.title')}
          description={t('empty.start')}
          action={<NewSessionButton />}
        />
        {/* On a new server, what is missing before that session can run. */}
        <Suspense fallback={null}>
          <SetupPath />
        </Suspense>
      </div>
    )
  ) : undefined
  // New session puts the same composer in front of the list's sessions until one is
  // opened or started; a session named in the address is in front instead.
  const starting = composing && !!emptyStart && !urlAddress.address
  const listTab = tab === 'sessions' || tab === 'table'
  const tableError =
    (!canLiveRead || liveQuery.isError) && (!canRunRead || runsQuery.isError)
      ? (liveQuery.error ?? runsQuery.error)
      : undefined
  // WHAT THE PAGE COULD NOT DO IS SAID IN A TOAST, NOT IN A STRIP ABOVE THE WORK.
  // A strip here pushed the list and the thread down for as long as the condition held. A failed
  // read is an error, so its toast stays until the person closes it: it is the only place that
  // says why half of the list is missing and offers the way out.
  //
  // A HALF THAT FAILED CAN BE ASKED AGAIN. The observed half has no timer and its stream
  // opens only over an answer, so without the action a failed first read stayed failed until
  // the page was reloaded. Retry is the same permission-guarded read the table's Retry makes,
  // and every failed-read toast carries it whichever tab is open: the toast outlives the tab.
  const retry = { label: t('common:actions.retry'), onClick: refrescarLegibles }
  useConditionNotice(
    'sessions.run-lookup-failed',
    readFailure(canRunRead, runsQuery, {
      level: 'error',
      message: t('partial.runLookupFailed'),
      action: retry,
    }),
  )
  useConditionNotice(
    'sessions.live-lookup-failed',
    readFailure(canLiveRead, liveQuery, {
      level: 'error',
      message: t('partial.liveLookupFailed'),
      action: retry,
    }),
  )
  useConditionNotice(
    'sessions.address-retired',
    // Per visit: no retired address is "nothing to say here", not "the condition is over",
    // so a dismissal of this address is kept for the next visit.
    retiredAddress
      ? { message: t('address.retired'), signature: retiredAddress }
      : undefined,
  )
  // One array per change, never per render: the notice reads a new array as a new event.
  const urlIssues = useMemo(
    () => [...addressIssues, ...viewIssues, ...showIssues],
    [addressIssues, viewIssues, showIssues],
  )
  useUrlStateNotice(urlIssues)
  // A selected session can hide the empty rail on narrow screens. Keep its action
  // in the header; only an unselected surface gives the action to the empty state.
  const emptyActionVisible =
    listTab &&
    sessions.length === 0 &&
    !loadingCounts &&
    !tableError &&
    (tab === 'table' || !resolution.target)
  // Without the run half a launched session's state is not known, so "running" is left
  // out rather than guessed from the observed half; the partial notice says which half.
  // No sessions: the empty state says it; a "0 sessions · 0 running" line above it says
  // nothing more (CLX, Root 2026-10-02).
  const countText =
    loadingCounts || counts.total === 0
      ? ''
      : [
          t('summary.sessions', {
            count: counts.total,
            n: formatInt(counts.total, lang),
          }),
          originUnknown
            ? null
            : t('summary.running', { n: formatInt(counts.running, lang) }),
        ]
          .filter(Boolean)
          .join(' · ')

  // THE LIST SAYS ITS OWN LIMITS, AT ITS FOOT: what the role cannot see, and
  // that the page is the most recent part with the way to load more. Nothing of it sits
  // over the rail and the conversation.
  const recentText = t('list.recent', {
    count: sessions.length,
    n: formatInt(sessions.length, lang),
  })
  // THE FOOT ALWAYS COUNTS ( V12): how many sessions the list holds and how many of
  // them finished, with Show finished beside it; what is cut off, and what the role
  // cannot see, follows.
  const finished = finishedCount(groupSessions(sessions, pins.pinned))
  const countsText = [
    t('summary.sessions', {
      count: sessions.length,
      n: formatInt(sessions.length, lang),
    }),
    t('list.finishedCount', { n: formatInt(finished, lang) }),
  ].join(' · ')
  const showFooter =
    sessions.length > 0 || truncated || !canLiveRead || !canRunRead
  const listFooter = showFooter ? (
    <div
      data-testid="rail-footer"
      className="flex shrink-0 flex-col gap-1 border-t border-line px-3 py-2 text-caption text-text-3"
    >
      {sessions.length > 0 ? (
        <div className="flex min-w-0 items-center justify-between gap-2">
          <span
            data-testid="rail-footer-counts"
            className="min-w-0 truncate"
            title={countsText}
          >
            {countsText}
          </span>
          <label className="flex shrink-0 items-center gap-1.5">
            <Checkbox
              checked={finishedShown}
              onCheckedChange={(checked) => setFinishedShown(checked === true)}
            />
            {t('list.showFinished')}
          </label>
        </div>
      ) : null}
      {/* ONE LINE: the count gives way to the list's width with an ellipsis (its
          whole text on the hover) and Load more stays whole at the end, so the foot never
          breaks into a count with a dangling separator and a button below it. */}
      {truncated ? (
        <div
          data-testid="rail-footer-line"
          className="flex min-w-0 items-center justify-between gap-2"
        >
          <span className="min-w-0 truncate" title={recentText}>
            {recentText}
          </span>
          {loadMore ? (
            <Button
              variant="link"
              size="sm"
              className="h-auto shrink-0 p-0 text-caption"
              onClick={loadMore}
              // One page at a time: the longer page is read before the next is asked.
              disabled={
                liveQuery.isPlaceholderData || runsQuery.isPlaceholderData
              }
            >
              {t('list.loadMore')}
            </Button>
          ) : null}
        </div>
      ) : null}
      {!canLiveRead ? <p>{t('partial.noLiveRead')}</p> : null}
      {!canRunRead ? <p>{t('partial.noRunRead')}</p> : null}
    </div>
  ) : undefined

  const listViews: SessionsView[] = [
    'table',
    ...(showWorkspaces ? (['workspaces'] as const) : []),
    ...(showProfiles ? (['profiles'] as const) : []),
  ]
  const viewTitle: Record<SessionsView, string> = {
    table: t('tabs.table'),
    workspaces: t('tabs.workspaces'),
    profiles: t('tabs.profiles'),
  }
  // The New session of a view that is not the list: the list carries its own in its head.
  const viewNewSession = (
    <div className="flex gap-2">
      {canImport ? (
        <Button
          variant="outline"
          size="sm"
          onClick={() => setImportState({ import: '1' })}
        >
          {t('import.title')}
        </Button>
      ) : null}
      {emptyActionVisible ? undefined : newSession}
    </div>
  )
  const importDialog =
    canImport && importState.import === '1' ? (
      <Suspense fallback={null}>
        <ImportConversations
          key={boundary.key}
          onClose={() => setImportState({ import: undefined })}
          onImported={(run) => {
            setImportState({ import: undefined })
            patchAddress({
              [SESSION_PARAM]: `run:${run.run_ref}`,
              [PANE_PARAM]: 'narrative',
            })
          }}
        />
      </Suspense>
    ) : null
  const subview = (view: SessionsView, children: React.ReactNode) => (
    <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-4 pb-4 sm:px-6">
      <SessionsViewHeader
        title={viewTitle[view]}
        count={counts.total}
        countLabel={countText}
        onBack={() => {
          setReturned(true)
          setTab('sessions')
        }}
        actions={viewNewSession}
      />
      {children}
    </div>
  )

  const listHeader = (
    <SessionsListHeader
      count={counts.total}
      countLabel={countText}
      onNew={
        canRunWrite && (!emptyActionVisible || starting)
          ? openNewSession
          : undefined
      }
      onImport={canImport ? () => setImportState({ import: '1' }) : undefined}
      views={listViews}
      onView={setTab}
      streamFailed={canLiveRead && streamStatus === 'error'}
      focusMenu={returned}
      pages={placePages('sessions', listed)}
      threadOpen={threadInBar && !starting}
    />
  )
  const cardResolution = detailBeside ? besideResolution : resolution
  // Suppress the Day-1 passkey banner while step-up is off (StepUpNone); voluntary passkey
  // setup stays available under Settings > Sign-in.
  const stepUpPolicy = principal?.admin_step_up ?? 'none'

  return (
    /* WORK MODE. `min-h-0` and `flex-1` so this screen DIVIDES the viewport it was given
       instead of stacking inside a page that scrolls: the notices are `shrink-0`, the
       body is `flex-1 min-h-0`, and the list and the thread scroll on their own. There is
       no padding here: the list and the thread are regions of the sheet and own theirs,
       and a frame that padded them would take space from the work on every side. */
    <TooltipProvider delayDuration={300}>
      {importDialog}
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        <div className="shrink-0 px-4 pt-3 empty:hidden sm:px-6">
          {stepUpPolicy !== 'none' ? <PasskeyOffer /> : null}
        </div>
        <Tabs
          value={tab}
          onValueChange={setTab}
          className="flex min-h-0 flex-1 flex-col gap-0"
        >
          {/* ⛔ THE VIEWS OF THIS PAGE ARE NOT A TAB STRIP ANY MORE. The list header's `⋯`
            opens them (the table, the workspaces, the provider profiles) and `tab` is
            still the state that says which one is on screen; the list is its default. */}
          <div
            data-testid="sessions-panes"
            className="flex min-h-0 flex-1 flex-col"
          >
            <TabsContent
              value="sessions"
              aria-label={t('title')}
              className="flex min-h-0 flex-1 flex-col pt-0"
            >
              <div
                className={
                  !loadingCounts &&
                  emptyStart &&
                  (emptyActionVisible || starting)
                    ? 'flex min-h-0 min-w-0 flex-1 flex-col overflow-y-auto'
                    : 'flex min-h-0 min-w-0 flex-1 flex-col'
                }
                data-testid="work-surface"
              >
                {listHeader}
                {!loadingCounts &&
                emptyStart &&
                (emptyActionVisible || starting) ? (
                  <>
                    <div className="mx-auto w-full max-w-2xl shrink-0 px-4 pt-4 empty:hidden sm:px-6">
                      <NoSessionStarts />
                    </div>
                    {emptyStart}
                  </>
                ) : loadingCounts &&
                  sessions.length === 0 &&
                  !resolution.target &&
                  !tableError ? (
                  <ViewLoading />
                ) : (
                  <Suspense fallback={<ViewLoading />}>
                    <WorkSurface
                      embedded
                      sessions={sessions}
                      workspaceNames={workspaceNames}
                      loading={liveQuery.isLoading || runsQuery.isLoading}
                      address={address}
                      resolution={resolution}
                      besideResolution={besideResolution}
                      onOpenBeside={openBeside}
                      onCloseBeside={closeBeside}
                      onOpenBesideDetail={() => {
                        setDetailBeside(true)
                        setDetailOpen(true)
                      }}
                      pinned={pins.pinned}
                      onTogglePin={pins.toggle}
                      onOpen={openFromRail}
                      onPane={elegirPanel}
                      onPanel={elegirPanelTab}
                      onAgent={openAgent}
                      onEvidence={elegirEvidencia}
                      onOpenDetail={() => {
                        setDetailBeside(false)
                        setDetailOpen(true)
                      }}
                      emptyAction={
                        emptyActionVisible || starting ? emptyStart : undefined
                      }
                      starting={starting}
                      error={tableError}
                      onRetry={refrescarLegibles}
                      listFooter={listFooter}
                      strip={loadingCounts ? undefined : strip}
                      show={show}
                    />
                  </Suspense>
                )}
              </div>
            </TabsContent>

            <TabsContent
              value="table"
              aria-label={viewTitle.table}
              className="flex min-h-0 flex-1 flex-col pt-0"
            >
              {subview(
                'table',
                <>
                  {/* WHAT THIS TABLE COULD NOT SEE, said in the table it is about and
                      nowhere else: a missing grant and a page that is not the
                      whole list change what the Origin column can claim, so they sit above
                      it, quietly, and never over the rail and the conversation. */}
                  {!canLiveRead && (
                    <p className="text-caption text-muted-foreground">
                      {t('partial.noLiveRead')}
                    </p>
                  )}
                  {!canRunRead && (
                    <p className="text-caption text-muted-foreground">
                      {t('partial.noRunRead')}
                    </p>
                  )}
                  {truncated && (
                    <p
                      data-testid="sessions-table-page-note"
                      className="text-caption text-muted-foreground"
                    >
                      {t('partial.truncated')}
                    </p>
                  )}
                  {/* ⛔ THE INSTANCE CELL'S DASH HAS FOUR CAUSES AND SAYS ONE THING. Refused (the
                  grant is absent, so the read is never made), refused by the engine, failed,
                  and "the profile is older than the page the engine returned" all reach the
                  same quiet dash. The row can only be honest about the VALUE; WHICH of the
                  four happened is a fact about the READ, and only this surface holds it.
                  Said once for the table, in the shape the findings table already uses, and
                  only when it changes something: a table with no unnamed profile in it gets
                  no line regretting a read it did not need. The fourth cause stays silent on
                  purpose — there the read ANSWERED, and "it is not in this page" is what the
                  page note above already says. */}
                  {profileNamesRefused && (
                    <NamesUnreadNotice testId="sessions-profile-names-refused">
                      {t('partial.noProfileRead')}
                    </NamesUnreadNotice>
                  )}
                  {profileNamesFailed && (
                    <NamesUnreadNotice testId="sessions-profile-names-failed">
                      {t('partial.profileLookupFailed')}
                    </NamesUnreadNotice>
                  )}
                  <div className="flex flex-wrap items-center justify-end gap-2">
                    <Select value={source} onValueChange={setSource}>
                      <SelectTrigger
                        className="h-7 w-auto min-w-[9rem] text-caption"
                        aria-label={t('allSources')}
                      >
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value={ALL}>{t('allSources')}</SelectItem>
                        <SelectItem value="launched">
                          {t('card.provenance.launched')}
                        </SelectItem>
                        <SelectItem value="discovered">
                          {t('card.provenance.discovered')}
                        </SelectItem>
                      </SelectContent>
                    </Select>
                    <Select value={state} onValueChange={setState}>
                      <SelectTrigger
                        className="h-7 w-auto min-w-[11rem] text-caption"
                        aria-label={t('allStates')}
                      >
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value={ALL}>{t('allStates')}</SelectItem>
                        {OBSERVED_STATES.map((s) => (
                          <SelectItem key={`obs:${s}`} value={`obs:${s}`}>
                            {t('facet.observed', { state: t(`state.${s}`) })}
                          </SelectItem>
                        ))}
                        {RUN_STATES.map((s) => (
                          <SelectItem key={`run:${s}`} value={`run:${s}`}>
                            {t('facet.run', {
                              state: t(`context.lifecycle.${s}`),
                            })}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>

                  <Suspense fallback={<ViewLoading />}>
                    <LazySessionsDataTable
                      className="min-w-0"
                      tableClassName="table-fixed"
                      columns={columns}
                      hiddenColumns={laptop ? LAPTOP_HIDDEN : undefined}
                      data={rows}
                      isLoading={liveQuery.isLoading || runsQuery.isLoading}
                      /* THE REPLACEMENT IS FOR WHEN NOTHING IS LEFT TO SHOW, and its condition is
               unchanged on purpose: both readable halves have to be out before the grid
               becomes a state. Admission decides what is PAINTED; this decides whether
               there is a table at all, and conflating them would turn one half's refusal
               into a whole-screen Forbidden — the exact over-reach this correction is
               against. `TableError` then reports what actually happened (step-up before
               plain 403, network apart from both — data-table.tsx:932), so a 5xx is never
               dressed as a permission denial. */
                      error={tableError}
                      onRetry={refrescarLegibles}
                      getRowId={(s) => s.key}
                      rowGroup={(s) => t(`list.group.${tableGroupOf(s)}`)}
                      onRowClick={abrirFila}
                      searchable
                      searchPlaceholder={t('search')}
                      stickyHeader
                      label={t('title')}
                      empty={
                        /* Sessions exist and only the filters hide them: say so and offer the
                   way back, never "no sessions yet" over a list that is not empty. */
                        sessions.length > 0 ? (
                          <EmptyState
                            icon={<Activity />}
                            title={t('filtered.title')}
                            description={t('filtered.description')}
                            action={
                              <Button
                                variant="secondary"
                                size="sm"
                                onClick={() => {
                                  setSource(ALL)
                                  setState(ALL)
                                }}
                              >
                                {t('common:ui.state.filtered.clear')}
                              </Button>
                            }
                          />
                        ) : (
                          <EmptyState
                            icon={
                              <BrandMark className="size-7 text-foreground" />
                            }
                            title={t('empty.title')}
                            description={
                              newSession
                                ? t('empty.start')
                                : t('empty.description')
                            }
                            action={newSession}
                          />
                        )
                      }
                    />
                  </Suspense>
                </>,
              )}
            </TabsContent>

            {showWorkspaces && (
              <TabsContent
                value="workspaces"
                aria-label={viewTitle.workspaces}
                className="flex min-h-0 flex-1 flex-col pt-0"
              >
                {subview(
                  'workspaces',
                  <Suspense fallback={<ViewLoading />}>
                    <WorkspacesPanel />
                  </Suspense>,
                )}
              </TabsContent>
            )}
            {showProfiles && (
              <TabsContent
                value="profiles"
                aria-label={viewTitle.profiles}
                flush
                className="flex min-h-0 flex-1 flex-col"
              >
                {subview(
                  'profiles',
                  <>
                    {/* Each account, with its profile and bindings, is on Tools too:
                        offered to whoever may open Tools (the account read tier). */}
                    {can('sessions:account:read') && (
                      <p className="text-caption text-muted-foreground">
                        {ta('profiles.view.crossHint')}{' '}
                        <Link
                          to={'/agent-tools' as never}
                          className="underline"
                        >
                          {ta('profiles.view.openProfiles')}
                        </Link>
                      </p>
                    )}
                    <Suspense fallback={<ViewLoading />}>
                      <ProfilesPanel />
                    </Suspense>
                  </>,
                )}
              </TabsContent>
            )}
          </div>
        </Tabs>

        {detailOpen || cardResolution.target ? (
          <Suspense fallback={null}>
            <SessionCard
              open={detailOpen}
              resolution={cardResolution}
              onClose={cerrarTarjeta}
              onNavigate={navegarDesdeTarjeta}
            />
          </Suspense>
        ) : null}
      </div>
    </TooltipProvider>
  )
}

function ProvenanceChip({
  provenance,
  unknown,
}: {
  provenance: Provenance
  unknown?: boolean
}) {
  const { t } = useTranslation('sessions')
  const launched = provenance === 'launched'
  // A linked run outranks not having looked: with one in hand the origin is known.
  const notKnown = !!unknown && !launched
  const key = notKnown ? 'unknown' : provenance
  return (
    <span
      data-trust-chrome=""
      title={t(`card.provenance.${key}Explain`)}
      className={cn(
        'inline-flex items-center gap-1 rounded-sm border px-1.5 py-0.5 text-metadata font-medium',
        launched
          ? 'border-line-strong bg-active text-text'
          : notKnown
            ? 'border-warning-line bg-warning-soft text-warning'
            : 'border-border bg-muted text-muted-foreground',
      )}
    >
      {launched ? (
        <Terminal className="size-3" />
      ) : notKnown ? (
        <HelpCircle className="size-3" />
      ) : (
        <Eye className="size-3" />
      )}
      {t(`card.provenance.${key}`)}
    </span>
  )
}

function CatalogModelName({
  id,
  run,
  profileRef,
}: {
  id: string
  run?: RunDTO
  profileRef?: string
}) {
  const modelName = useRunModelName(run, profileRef)
  return modelName(id)
}
