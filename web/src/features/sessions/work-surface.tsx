// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { CommandKeys } from '@/components/layout/command-keys'
import { preferenceStorage } from '@/lib/preference-storage'
import { ArrowLeft, PanelRight, Plus, SquareTerminal, X } from 'lucide-react'
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
} from 'react'
import { useTranslation } from 'react-i18next'
import { useQuery } from '@tanstack/react-query'
import { Link, useRouter, type AnyRouter } from '@tanstack/react-router'
import {
  ComposerResting,
  WorkComposer,
} from '@/components/layout/work-composer'
import { COMPOSER_INPUT_ID } from '@/components/layout/work-composer-id'
import { AppLink } from '@/components/ui/app-link'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { PaneResizeHandle } from '@/components/ui/pane-resize'
import { usePaneVars } from '@/components/ui/pane-vars'
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { useMinWidth } from '@/lib/hooks/use-min-width'
import {
  isTypingTarget,
  modalIsOpen,
  resolveBinding,
} from '@/lib/keybindings/model'
import { KEYBINDINGS } from '@/lib/keybindings/table'
import { cn } from '@/lib/utils'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { StateBlock } from '@/components/ui/state-block'
import { usePreferencesStore } from '@/stores/preferences'
import { OpenAgentContext } from './open-agent'
import {
  formatLineRangeParam,
  OpenFileContext,
  type OpenFileTarget,
} from './open-file'
import type { ConversationItem } from './conversation-frames'
import {
  hostBoundaryBlocked,
  isAsleepRun,
  operatorName,
  runTitle,
  primaryRun,
  sessionPlace,
  sessionShortId,
  sessionFolder,
  type UnifiedSession,
} from './provenance'
import { useOpenedAgent } from './agent-page'
import {
  addressOf,
  agentInAddress,
  BESIDE_PARAM,
  PANE_PARAM,
  SESSION_PARAM,
  SHOW_PARAM,
  WORK_PANES,
  type EvidenceBlock,
  type SessionAddress,
  type StripFilter,
  type WorkPane,
} from './session-address'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useEngineToolsComing } from '@/lib/api/sessions/engine-tools-coming'
import { SessionContextPane } from './session-context-pane'
import { useSessionMenu, useSessionVerbsInPalette } from './session-menu'
import { isPinnable, isPinned, preferenceStorageKey } from './session-pins'
import { useAuth } from '@/lib/auth/context'
import { IconTip } from './icon-tip'
import {
  facetOptions,
  filterByFacets,
  filterSessions,
  sessionFolders,
  type FacetChoice,
  type Facets,
} from './session-filter'
import { useStatusWord } from './session-status'
import { ConversationApproval, readsRequest } from './conversation-approval'
import {
  awaitingRun,
  groupOf,
  groupSessions,
  inSection,
  railOrder,
} from './session-groups'
import { SessionStrip } from './session-strip'
import {
  TERMINAL_PERMISSION,
  ownFolderOf,
  TerminalDrawer,
  TerminalHost,
  useTerminalDrawer,
  useTerminalPlace,
} from './terminal-drawer'
import { SessionNarrative } from './session-narrative'
import { launchedByAnother } from '@/features/agentops/run-state-word'
import { BESIDE_PANE, CONTEXT_PANE, LIST_PANE } from './surface-resize'
import { useAutoTitle } from './use-auto-title'
import { useThreadInBar } from './use-thread-in-bar'
import { useFarSessionHits } from './far-session-hits'
import type { SessionResolution } from './use-session-resolution'
import { WorkRail } from './work-rail'
import './i18n'

export interface WorkSurfaceProps {
  sessions: readonly UnifiedSession[]
  /** The workspaces' names by ref, for the rail's workspace rows. */
  workspaceNames?: ReadonlyMap<string, string>
  loading: boolean
  address: SessionAddress
  resolution: SessionResolution
  besideResolution?: SessionResolution
  onOpenBeside?: (session: UnifiedSession) => void
  onCloseBeside?: () => void
  onOpenBesideDetail?: () => void
  pinned: ReadonlySet<string>
  onTogglePin: ((address: string, session?: UnifiedSession) => void) | null
  onOpen: (session: UnifiedSession) => void
  onPane: (pane: WorkPane) => void
  onEvidence: (block: EvidenceBlock) => void
  onOpenDetail: () => void

  /** The work region of an empty estate, gated by the caller: the composer that starts the
   * first session. */
  emptyAction?: React.ReactNode
  /** New session was asked for: `emptyAction` is in front of the sessions listed. */
  starting?: boolean
  /** Why the list could not be read, and the way to ask again; see WorkRail. */
  error?: unknown
  onRetry?: () => void
  /** The side pane's tab was chosen (`?panel=`). */
  onPanel?: (panel: string) => void
  /** Opens an agent's page where the conversation is, or the conversation again. */
  onAgent?: (toolUseId: string | undefined) => void
  /** The page's heading and verbs (name, count, New session, the views menu). Always the
   * root's first child: it reaches the shell's header from every state of this surface and
   * stays mounted across them, so the focus it restores is not taken again. */
  listHeader?: React.ReactNode
  /** The foot of the list: what it does not show, and Load more. */
  listFooter?: React.ReactNode
  /** The strip's facts: who waits, what runs, today's cost (session-strip.tsx). */
  strip?: Omit<
    React.ComponentProps<typeof SessionStrip>,
    'show' | 'toList' | 'className'
  >
  /** The section the strip narrowed the list to (`?show=`). */
  show?: StripFilter
  /** When true, the caller owns the outer `data-testid="work-surface"` container and list header. */
  embedded?: boolean
}

const paneId = (pane: WorkPane) => `work-pane-${pane}`

function focusColumn(column: HTMLElement | null) {
  const field = column?.querySelector<HTMLTextAreaElement>('textarea')
  ;(field && !field.disabled ? field : column)?.focus()
}

/** The name under which this browser remembers, per person, whether the side pane is open. */
const PANEL_OPEN_KEY = 'olivares.sessions.sidePane'

/** Where Details opens by default: from here the conversation keeps the main column with
 * the navigation, the list and Details beside it. Narrower (a 1280 px laptop) it starts
 * closed, one click away, so the conversation keeps the room, unless the session
 * changed files. */
const DETAILS_OPEN_BY_DEFAULT_PX = 1440

/** Whether this person left Details open, or null with no choice yet: then it is open
 * where the window is at least DETAILS_OPEN_BY_DEFAULT_PX wide, or when the session
 * changed files. A principal with no partition (a token) is never remembered and sees
 * the default. */
function storedPanelChoice(key: string | null): boolean | null {
  if (!key) return null
  try {
    // A person with no choice yet keeps the one this browser saved for everyone before.
    const stored =
      preferenceStorage.getItem(key) ??
      preferenceStorage.getItem(PANEL_OPEN_KEY)
    return stored === null ? null : stored !== 'closed'
  } catch {
    // A browser that refuses storage keeps the default.
    return null
  }
}

function rememberPanelOpen(key: string | null, open: boolean) {
  if (!key) return
  try {
    preferenceStorage.setItem(key, open ? 'open' : 'closed')
  } catch {
    // Not remembered: the pane still opens and closes.
  }
}

/**
 * WHERE DETAILS SITS BESIDE THE CONVERSATION (the regression design): from 1120 px, where the
 * 264 px list and the 280 px pane leave the conversation 576 px; with two conversations,
 * from 2201 px, where each keeps 760 px. Narrower, Details opens as a dialog sheet over
 * the list and the conversation, which stay where they are.
 */
const DETAILS_BESIDE_PX = { one: 1120, two: 2201 } as const

/** Where focus goes when the Details sheet closes: what opened it, else the Details
 * button, else (on a phone, where that button is hidden) the thread's menu. */
function returnFocus(...candidates: (Element | null | undefined)[]) {
  const target = candidates.find(
    (el): el is HTMLElement =>
      el instanceof HTMLElement &&
      el.isConnected &&
      // A hidden element cannot take focus; where the check is missing, try it.
      (typeof el.checkVisibility !== 'function' || el.checkVisibility()),
  )
  target?.focus()
}

/** The facets «+ Filter» adds, in the order the toolbar draws them. */
const FACET_KEYS = ['state', 'tool', 'person'] as const
type FacetKey = (typeof FACET_KEYS)[number]

/** One chip of the list's toolbar: a choice among what the list holds, or all of it. */
function FacetChip({
  label,
  all,
  value,
  choices,
  onChange,
  defaultOpen,
}: {
  label: string
  all: string
  value: string | null
  choices: readonly FacetChoice[]
  onChange: (value: string | null) => void
  /** Opens on its choices when «+ Filter» has just added it. */
  defaultOpen?: boolean
}) {
  return (
    <Select
      defaultOpen={defaultOpen}
      value={value ?? 'all'}
      onValueChange={(next) => onChange(next === 'all' ? null : next)}
    >
      <SelectTrigger aria-label={label} className="w-auto max-w-[40%] shrink-0">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value="all">{all}</SelectItem>
        {choices.map((choice) => (
          <SelectItem key={choice.value} value={choice.value}>
            {choice.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

/** A button of the thread's header that shows or hides a part of the surface. */
function PaneToggle({ className, ...props }: ComponentProps<typeof Button>) {
  return (
    <Button
      variant="ghost"
      size="icon"
      className={cn('aria-pressed:bg-active', className)}
      {...props}
    />
  )
}

export function WorkSurface({
  sessions,
  workspaceNames,
  loading,
  address,
  resolution,
  besideResolution,
  onOpenBeside,
  onCloseBeside,
  onOpenBesideDetail,
  pinned,
  onTogglePin,
  onOpen,
  onPane,
  onEvidence,
  onOpenDetail,
  emptyAction,
  starting = false,
  error,
  onRetry,
  listHeader,
  listFooter,
  onPanel,
  onAgent,
  strip,
  show,
  embedded = false,
}: WorkSurfaceProps) {
  const { t } = useTranslation('sessions')
  // The conversation in front and the one beside it each get a title from their first
  // message when they have neither a name nor a title.
  useAutoTitle(primaryRun(resolution.runs))
  useAutoTitle(primaryRun(besideResolution?.runs ?? []))
  const selected = address.address
  const split = !!address.beside && !!besideResolution?.target
  // The page's one session has the console's bar for its header (thread-header.tsx).
  const inBar = useThreadInBar(address, resolution, besideResolution)
  const primaryColumn = useRef<HTMLElement>(null)
  const besideColumn = useRef<HTMLElement>(null)
  // The grids and panes the resize handles measure; each pane's stored width reaches its
  // grid as a custom property (the stylesheet default applies until one is stored).
  const surfaceGrid = useRef<HTMLDivElement>(null)
  const threadsGrid = useRef<HTMLDivElement>(null)
  const contextColumn = useRef<HTMLElement>(null)
  const detailsButton = useRef<HTMLButtonElement>(null)
  const surfaceVars = usePaneVars(LIST_PANE, CONTEXT_PANE)
  const threadsVars = usePaneVars(BESIDE_PANE)
  const focusedColumn = address.pane === 'beside' ? 'beside' : 'narrative'
  const [inspected, setInspected] = useState<ConversationItem | null>(null)
  const [paneTab, setPaneTab] = useState<string | null>(null)
  const [frameCwd, setFrameCwd] = useState<string | null>(null)
  const [unknownFrames, setUnknownFrames] = useState<readonly string[]>([])
  // The sessions whose conversation waits for a first message: their composer asks for it.
  const [asksFirst, setAsksFirst] = useState<Readonly<Record<string, boolean>>>(
    {},
  )
  const onFirstMessage = useCallback(
    (runRef: string, asks: boolean) =>
      setAsksFirst((was) =>
        !!was[runRef] === asks ? was : { ...was, [runRef]: asks },
      ),
    [],
  )
  const closeBeside = useCallback(() => {
    onCloseBeside?.()
    requestAnimationFrame(() => focusColumn(primaryColumn.current))
  }, [onCloseBeside])

  // Keep the list and the conversation mounted; the URL selects the one in front below 761 px.
  // DETAILS IS OPEN BY DEFAULT beside the conversation; once a person has opened or closed
  // it, that choice is remembered for that person in this browser. The address naming it
  // (`?pane=context`) opens it either way: beside the work, or as the sheet below 1120 px.
  const { principal, activeTenant, can } = useAuth()
  const panelKey =
    typeof window === 'undefined'
      ? null
      : preferenceStorageKey(
          PANEL_OPEN_KEY,
          window.location.origin,
          principal ?? null,
          activeTenant ?? null,
        )
  const roomy = useMinWidth(DETAILS_OPEN_BY_DEFAULT_PX)
  const [contextOpen, setContextOpenState] = useState(
    () => address.pane === 'context' || (storedPanelChoice(panelKey) ?? roomy),
  )
  // Another person or organization: read that person's choice, never carry the last one.
  const [seenPanelKey, setSeenPanelKey] = useState(panelKey)
  if (seenPanelKey !== panelKey) {
    setSeenPanelKey(panelKey)
    setContextOpenState(
      address.pane === 'context' || (storedPanelChoice(panelKey) ?? roomy),
    )
  }
  // A session that changed files opens Details, on Changes, wherever it fits beside the
  // work, unless this person chose: the same read the Changes tab makes, from its cache.
  // What another person's session changed is theirs (the engine answers 404, readsContent).
  const run = can('sessions:run:read')
    ? primaryRun(resolution.session.runs)
    : undefined
  // The agent whose page takes the conversation's place, while the address names one of this
  // session's.
  const agentKey = agentInAddress(address)
  const opened = useOpenedAgent(run, onAgent ? agentKey : undefined)
  const changes = useQuery({
    queryKey: agentOpsKeys.runChanges(activeTenant, run?.run_ref ?? ''),
    queryFn: ({ signal }) => agentOpsApi.changes(run!.run_ref, { signal }),
    enabled: !!run && !launchedByAnother(run, principal?.user_id),
  })
  // An address that names the terminal (`?panel=terminal`, a link kept from the side tab it
  // used to be) opens the drawer.
  const wantsTerminal =
    address.panel === 'terminal' && !!(run?.workspace_ref || ownFolderOf(run))
  const terminalRun = run?.run_ref
  useEffect(() => {
    if (wantsTerminal && terminalRun)
      useTerminalDrawer.getState().setOpen(terminalRun, true)
  }, [wantsTerminal, terminalRun])
  const changedRun = changes.data?.files.length ? run?.run_ref : undefined
  const [seenChangedRun, setSeenChangedRun] = useState<string>()
  if (seenChangedRun !== changedRun) {
    setSeenChangedRun(changedRun)
    if (changedRun && storedPanelChoice(panelKey) === null)
      setContextOpenState(true)
  }
  const setContextOpen = (open: boolean | ((was: boolean) => boolean)) =>
    setContextOpenState((was) => {
      const next = typeof open === 'function' ? open(was) : open
      rememberPanelOpen(panelKey, next)
      return next
    })
  const besideFits = useMinWidth(DETAILS_BESIDE_PX[split ? 'two' : 'one'])
  const detailsBeside = besideFits && contextOpen
  const sheetOpen = !besideFits && address.pane === 'context'
  const [seenPane, setSeenPane] = useState(address.pane)
  if (seenPane !== address.pane) {
    setSeenPane(address.pane)
    if (address.pane === 'context') setContextOpenState(true)
  }
  // A pane that closes with the focus in it gives it to the button that opens it again.
  const focusToToggle = useCallback(() => {
    if (contextColumn.current?.contains(document.activeElement))
      detailsButton.current?.focus()
  }, [])
  useEffect(() => {
    if (!detailsBeside) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return
      if (isTypingTarget(e.target)) return
      // An open dialog or menu owns this Escape: it closes that, not the pane.
      if (
        modalIsOpen() ||
        document.querySelector('[role="menu"][data-state="open"]')
      )
        return
      // A pane closed by Escape is not a choice to remember: the stored state stays.
      setContextOpenState(false)
      focusToToggle()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [detailsBeside, focusToToggle])
  // DETAILS: one icon in the thread's header. Where Details fits beside the conversation it
  // shows and hides the pane; narrower, it opens the sheet (`?pane=context`). On a phone the
  // thread's menu holds the same entry, so the header keeps its room for the title.
  const sheetOpener = useRef<Element | null>(null)
  const openSheet = (from: Element | null | undefined) => {
    sheetOpener.current = from ?? null
    onPane('context')
  }
  const closeSheet = () => {
    if (address.pane === 'context') onPane('narrative')
  }
  // SHOW IN INSPECTOR SHOWS IT: the line goes to Details, and Details comes to the front, as
  // an agent's row opens its own tab. The rows of a long thread are memoized on this one
  // function, so it stays the same and reads the latest of what it calls.
  const showInspector = useRef(() => {})
  useEffect(() => {
    showInspector.current = () => {
      onPanel?.('context')
      setContextOpen(true)
      if (!besideFits) openSheet(document.activeElement)
    }
  })
  const inspectHere = useCallback((item: ConversationItem) => {
    setInspected(item)
    showInspector.current()
  }, [])
  const contextToggle = (
    <IconTip label={t('surface.details')} command="shell.panel">
      <PaneToggle
        ref={detailsButton}
        // It names the pane only while the pane is in the document: a closed pane is not
        // rendered, and a reference to a missing id is an invalid ARIA value.
        aria-controls={
          detailsBeside || sheetOpen ? paneId('context') : undefined
        }
        aria-label={t('surface.details')}
        data-testid="context-toggle"
        {...(besideFits
          ? {
              'aria-pressed': contextOpen,
              onClick: () => setContextOpen((open) => !open),
            }
          : {
              'aria-haspopup': 'dialog' as const,
              'aria-expanded': sheetOpen,
              onClick: (e: React.MouseEvent<HTMLButtonElement>) =>
                openSheet(e.currentTarget),
            })}
        className={besideFits ? undefined : 'max-[760px]:hidden'}
        offlineOk
      >
        <PanelRight />
      </PaneToggle>
    </IconTip>
  )
  // THE TERMINAL: one button in the thread's header, for the drawer the same key opens.
  const terminalFor = useTerminalPlace(run)?.run.run_ref
  const terminalOpen = useTerminalDrawer((s) =>
    terminalFor ? (s.open[terminalFor] ?? false) : false,
  )
  const terminalToggle = terminalFor ? (
    <IconTip label={t('terminal.drawer')} command="surface.terminal">
      <PaneToggle
        aria-label={t('terminal.drawer')}
        aria-pressed={terminalOpen}
        data-testid="thread-terminal"
        onClick={() => useTerminalDrawer.getState().toggle(terminalFor)}
        className="max-[760px]:hidden"
      >
        <SquareTerminal />
      </PaneToggle>
    </IconTip>
  ) : null
  // BACK TO THE LIST, at every width: a link to the list's own address, so the
  // list keeps what it holds (the folder filter in the preferences, the section the strip
  // narrowed it to and the session in front in the address) and Back returns here.
  const listHref = `/sessions?${new URLSearchParams({
    ...(selected ? { [SESSION_PARAM]: selected } : {}),
    ...(address.beside ? { [BESIDE_PARAM]: address.beside } : {}),
    ...(show ? { [SHOW_PARAM]: show } : {}),
    [PANE_PARAM]: 'rail',
  })}`
  const backLabel = t('surface.backTo', { pane: t('surface.pane.rail') })
  const back = inBar ? (
    // The bar already says the place's name: the way back beside it is its arrow.
    <IconTip label={backLabel}>
      <Button variant="ghost" size="icon" asChild>
        <AppLink
          href={listHref}
          aria-label={backLabel}
          data-testid="pane-button-rail"
        >
          <ArrowLeft aria-hidden="true" />
        </AppLink>
      </Button>
    </IconTip>
  ) : (
    <Button variant="ghost" size="sm" asChild className="-ml-1">
      <AppLink
        href={listHref}
        aria-label={backLabel}
        data-testid="pane-button-rail"
      >
        <ArrowLeft aria-hidden="true" />
        {t('surface.pane.rail')}
      </AppLink>
    </Button>
  )

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (
        e.defaultPrevented ||
        modalIsOpen() ||
        document.querySelector('[role="menu"][data-state="open"]')
      )
        return
      const command = resolveBinding(KEYBINDINGS, e, { workSurface: true })
      if (command === 'surface.focusBeside' && split) {
        e.preventDefault()
        const next = primaryColumn.current?.contains(document.activeElement)
          ? 'beside'
          : 'narrative'
        onPane(next)
        const column =
          next === 'beside' ? besideColumn.current : primaryColumn.current
        // The narrow-screen column becomes visible after the URL navigation.
        requestAnimationFrame(() => focusColumn(column))
        // A visible desktop column can take focus immediately.
        focusColumn(column)
        return
      }
      if (command === 'surface.closeBeside' && split && onCloseBeside) {
        e.preventDefault()
        closeBeside()
        return
      }
      if (isTypingTarget(e.target)) return
      if (command === 'surface.openBeside' && onOpenBeside && selected) {
        const focusedAddress = (document.activeElement as HTMLElement | null)
          ?.closest('[data-address]')
          ?.getAttribute('data-address')
        // The command names the row the person is on. Anywhere else it does nothing:
        // it never picks a session they did not point at.
        const row = sessions.find(
          (s) => s.key === focusedAddress && s.key !== selected,
        )
        if (row) {
          e.preventDefault()
          onOpenBeside(row)
        }
        return
      }
      if (command !== 'surface.nextPane' && command !== 'surface.previousPane')
        return
      e.preventDefault()
      const panes: readonly WorkPane[] = split
        ? ['rail', 'narrative', 'beside', 'context']
        : WORK_PANES
      const at = panes.indexOf(address.pane)
      const step = command === 'surface.nextPane' ? 1 : -1
      const next = panes[(at + step + panes.length) % panes.length]
      onPane(next)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [
    address.pane,
    onPane,
    split,
    onCloseBeside,
    closeBeside,
    onOpenBeside,
    selected,
    sessions,
  ])

  // Capture session chords, leaving terminal input to the shell except its toggle.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.isComposing || !resolution.target) return
      if (
        modalIsOpen() ||
        document.querySelector('[role="menu"][data-state="open"]')
      )
        return
      const command = resolveBinding(KEYBINDINGS, e, { workSurface: true })
      if (
        e.target instanceof Element &&
        e.target.closest('.xterm') &&
        command !== 'surface.terminal'
      )
        return
      if (command === 'shell.panel') {
        e.preventDefault()
        e.stopPropagation()
        if (e.repeat) return
        const next = !(detailsBeside || sheetOpen)
        setContextOpen(next)
        if (!besideFits) {
          if (next) openSheet(document.activeElement)
          else closeSheet()
        }
        return
      }
      // The terminal is the drawer under the conversation, not a tab of the side pane.
      if (
        command === 'surface.terminal' &&
        run &&
        (run.workspace_ref || ownFolderOf(run)) &&
        can(TERMINAL_PERMISSION)
      ) {
        e.preventDefault()
        e.stopPropagation()
        if (!e.repeat) useTerminalDrawer.getState().toggle(run.run_ref)
        return
      }
      const panel =
        command === 'surface.changes'
          ? 'changes'
          : command === 'surface.preview'
            ? 'preview'
            : null
      if (
        panel &&
        onPanel &&
        run &&
        (panel === 'preview' || run.workspace_ref)
      ) {
        e.preventDefault()
        e.stopPropagation()
        if (e.repeat) return
        if ((detailsBeside || sheetOpen) && address.panel === panel) {
          setContextOpen(false)
          closeSheet()
        } else {
          onPanel(panel)
          setContextOpen(true)
          if (!besideFits) openSheet(document.activeElement)
        }
        return
      }
      const picker =
        command === 'surface.model' || command === 'surface.effort'
          ? 'model'
          : command === 'surface.access'
            ? 'access'
            : null
      if (!picker) return
      const column =
        split &&
        (besideColumn.current?.contains(e.target as Node) ||
          (!primaryColumn.current?.contains(e.target as Node) &&
            address.pane === 'beside'))
          ? besideColumn.current
          : primaryColumn.current
      const button = column?.querySelector<HTMLButtonElement>(
        `[data-session-picker="${picker}"]`,
      )
      // On an agent's page the session's message box is put away, with its pickers.
      if (!button || button.disabled || button.closest('[hidden]')) return
      e.preventDefault()
      e.stopPropagation()
      if (e.repeat) return
      button.focus()
      button.click()
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  })

  // THE FILTER FIELD narrows what the rows show: by name, tool or folder, in this browser,
  // with no request.
  const [query, setQuery] = useState('')
  // THE FOLDER FILTER is the person's choice and the console remembers it. A stored folder
  // with no session left in it filters nothing: the list is never empty for a stale choice.
  const storedFolder = usePreferencesStore((s) => s.sessionsFolder)
  const setStoredFolder = usePreferencesStore((s) => s.setSessionsFolder)
  const folders = useMemo(
    () => sessionFolders(sessions, workspaceNames),
    [sessions, workspaceNames],
  )
  const folder =
    storedFolder && folders.includes(storedFolder) ? storedFolder : null
  // THE STATE, TOOL AND PERSON CHIPS narrow the same list beside the field: each offers only
  // what the sessions hold, and a choice no session holds any more filters nothing.
  const [chosen, setChosen] = useState<Facets>({
    state: null,
    tool: null,
    person: null,
  })
  const statusWord = useStatusWord()
  // The tool chips and the names the field searches say the tool by its name, which is the
  // engine's tool table's: both are worked out again when it arrives.
  const toolsComing = useEngineToolsComing()
  const facetChoices = useMemo(
    () => facetOptions(sessions),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- toolName reads the table that toolsComing says is here
    [sessions, toolsComing],
  )
  const facetState =
    chosen.state && facetChoices.states.includes(chosen.state)
      ? chosen.state
      : null
  const facetTool = facetChoices.tools.some((c) => c.value === chosen.tool)
    ? chosen.tool
    : null
  const facetPerson = facetChoices.persons.some(
    (c) => c.value === chosen.person,
  )
    ? chosen.person
    : null
  const facets: Facets = {
    state: facetState,
    tool: facetTool,
    person: facetPerson,
  }
  const facetsActive = !!(facetState || facetTool || facetPerson)
  // «+ FILTER» ADDS A CHIP: a facet is on the toolbar once it is added, or while it holds a
  // choice, and leaves when All is chosen. Only a facet the list has a choice for is offered.
  const [added, setAdded] = useState<ReadonlySet<FacetKey>>(new Set())
  const [justAdded, setJustAdded] = useState<FacetKey | null>(null)
  const offered: Record<FacetKey, boolean> = {
    state: facetChoices.states.length > 1,
    tool: facetChoices.tools.length > 1,
    person: facetChoices.persons.length > 1,
  }
  const onBar = (key: FacetKey) =>
    offered[key] && (added.has(key) || facets[key] !== null)
  const addable = FACET_KEYS.filter((key) => offered[key] && !onBar(key))
  const setFacet = (key: FacetKey, value: string | null) => {
    setChosen((was) => ({ ...was, [key]: value }) as Facets)
    if (value === null)
      setAdded((was) => new Set([...was].filter((k) => k !== key)))
  }
  // Clear filters empties all three, the strip's section in the address too, and the
  // field takes the keyboard back. Outside a router (a view on its own) there is none.
  const router = useRouter({ warn: false }) as AnyRouter | undefined
  const filterField = useRef<HTMLInputElement>(null)
  const clearFilters = () => {
    setQuery('')
    setStoredFolder(null)
    setChosen({ state: null, tool: null, person: null })
    setAdded(new Set())
    if (show)
      void router?.navigate({
        to: '.',
        search: ((prev: Record<string, unknown>) => ({
          ...prev,
          [SHOW_PARAM]: undefined,
        })) as never,
        hash: true,
      })
    filterField.current?.focus()
  }
  // The strip's need you and running links narrow the list to their section first. A
  // section that empties has no strip part to clear it: the whole list is back.
  const shown = useMemo(() => {
    const inFolder = filterByFacets(
      folder
        ? sessions.filter((s) => sessionFolder(s, workspaceNames) === folder)
        : sessions,
      { state: facetState, tool: facetTool, person: facetPerson },
    )
    const section = show ? inFolder.filter((s) => inSection(s, show)) : []
    return filterSessions(
      section.length > 0 ? section : inFolder,
      query,
      t('untitled'),
      workspaceNames,
    )
    // eslint-disable-next-line react-hooks/exhaustive-deps -- toolName reads the table that toolsComing says is here
  }, [
    toolsComing,
    show,
    folder,
    sessions,
    query,
    t,
    facetState,
    facetTool,
    facetPerson,
    workspaceNames,
  ])
  const noMatch = (query.trim() !== '' || facetsActive) && shown.length === 0
  // THE NEXT AND PREVIOUS SESSION, in the order the list draws them. Never while typing:
  // on a Mac, Option+Shift+Up and Down extend a selection to the paragraph's edge in a
  // field. An open dialog owns the keyboard. It stops at the ends, as the arrows in the
  // list do, and needs a session open: in the list itself the arrows and `j`/`k` walk the
  // rows.
  const workingFolded = usePreferencesStore((s) => s.workingFolded)
  const finishedShown = usePreferencesStore((s) => s.finishedShown)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (
        e.defaultPrevented ||
        e.isComposing ||
        isTypingTarget(e.target) ||
        modalIsOpen() ||
        document.querySelector('[role="menu"][data-state="open"]') ||
        !resolution.target
      )
        return
      const command = resolveBinding(KEYBINDINGS, e, { workSurface: true })
      if (
        command !== 'surface.nextSession' &&
        command !== 'surface.previousSession'
      )
        return
      e.preventDefault()
      if (e.repeat) return
      // The open session keeps its row when it finishes (the rail's own rule), so the
      // keys start from it whether Show finished is on or off.
      const order = railOrder(
        groupSessions(shown, pinned),
        false,
        false,
        !workingFolded,
        finishedShown,
        (s) => addressOf(s) === selected,
      )
      const at = order.findIndex((s) => addressOf(s) === selected)
      if (at === -1) return
      const next = order[command === 'surface.nextSession' ? at + 1 : at - 1]
      if (next) onOpen(next)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [
    shown,
    pinned,
    workingFolded,
    finishedShown,
    selected,
    onOpen,
    resolution.target,
  ])
  const farHits = useFarSessionHits(query, noMatch)
  const railSection = useRef<HTMLElement>(null)
  const menu = useSessionMenu(resolution.grants, (address) => {
    // Back to the row the dialog acted on; a row that left the list (archived, deleted)
    // hands focus to the rail's own tab stop instead of the page. With no list on
    // screen (a thread), the dialog gives focus back to what had it.
    const rail = railSection.current
    const row =
      rail?.querySelector<HTMLElement>(
        `[role="option"][data-address="${CSS.escape(address)}"]`,
      ) ?? rail?.querySelector<HTMLElement>('[role="option"][tabindex="0"]')
    row?.focus()
    return !!row
  })
  // The session in front is the palette's object: ⌘K opens on its verbs.
  useSessionVerbsInPalette(
    menu.verbs,
    resolution.target && !starting ? resolution.session : null,
    {
      pinned: isPinned(pinned, resolution.session),
      onTogglePin:
        onTogglePin && isPinnable(resolution.session)
          ? () => onTogglePin(addressOf(resolution.session), resolution.session)
          : null,
    },
  )
  const rail = (
    <WorkRail
      sessions={shown}
      workspaceNames={workspaceNames}
      selected={selected}
      onOpen={onOpen}
      onOpenBeside={selected ? onOpenBeside : undefined}
      pinned={pinned}
      onTogglePin={onTogglePin}
      viewerId={principal?.user_id}
      renderRequest={(s, { name, at, lead, onAnswers }) => {
        const run = awaitingRun(s)
        return run && readsRequest(run, can, principal) ? (
          <ConversationApproval
            run={run}
            lead={lead}
            row={{ name, at, onOpen: () => onOpen(s), onAnswers }}
          />
        ) : null
      }}
      rowMenu={(s) =>
        menu.items(s, {
          pinned: isPinned(pinned, s),
          onTogglePin:
            onTogglePin && isPinnable(s)
              ? () => onTogglePin(addressOf(s), s)
              : null,
        })
      }
      rowStep={(s) => {
        const run = primaryRun(s.runs)
        return run && isAsleepRun(run)
          ? menu
              .verbs(s, { pinned: false, onTogglePin: null })
              .find((verb) => verb.id === 'wake')
          : undefined
      }}
      error={error}
      onRetry={onRetry}
      loading={loading}
    />
  )

  const column = (current: SessionResolution, beside: boolean) => {
    const currentRun = primaryRun(current.session.runs)
    const pinnedHere = isPinned(pinned, current.session)
    const composerId =
      currentRun && !hostBoundaryBlocked(currentRun)
        ? beside
          ? `${COMPOSER_INPUT_ID}-beside`
          : COMPOSER_INPUT_ID
        : undefined
    // An Agent row opens that agent's page here, and the Agents tab, where it fits beside,
    // says what the agent holds. An empty toolUseId opens the Agents tab alone.
    const openAgentHere =
      beside || !onPanel || !onAgent
        ? null
        : (toolUseId: string) => {
            if (toolUseId) {
              onAgent(toolUseId)
              return
            }
            onPanel('agents')
            setContextOpen(true)
            if (!besideFits) openSheet(document.activeElement)
          }
    const page = beside ? null : opened
    // A file chip or Markdown file link opens WorkspaceFileViewer side-by-side in the
    // Files tab at the exact start/end line range.
    const openFileHere =
      beside || !onPanel || !currentRun?.workspace_ref
        ? null
        : ({ relativePath, line, endLine }: OpenFileTarget) => {
            const clean = relativePath.replace(/^\/+/, '').replace(/\/+$/, '')
            if (!clean) return
            const slash = clean.lastIndexOf('/')
            const dir = slash >= 0 ? clean.slice(0, slash) : undefined
            const lineParam = formatLineRangeParam(line, endLine)
            if (router) {
              void router.navigate({
                search: (prev: Record<string, unknown>) => {
                  const next: Record<string, unknown> = {
                    ...prev,
                    panel: 'files',
                    file: clean,
                  }
                  delete next.workspace
                  if (dir) next.path = dir
                  else delete next.path
                  if (lineParam) next.line = lineParam
                  else delete next.line
                  return next
                },
                hash: true,
              } as never)
            } else {
              onPanel('files')
            }
            setContextOpen(true)
            if (!besideFits) openSheet(document.activeElement)
          }
    return (
      <TerminalHost run={beside ? undefined : currentRun}>
        <OpenAgentContext.Provider value={openAgentHere}>
          <OpenFileContext.Provider value={openFileHere}>
            <SessionNarrative
              resolution={current}
              composerId={composerId}
              pinned={pinnedHere}
              onTogglePin={
                onTogglePin && isPinnable(current.session)
                  ? (address) => onTogglePin(address, current.session)
                  : null
              }
              onOpenDetail={
                beside ? (onOpenBesideDetail ?? (() => {})) : onOpenDetail
              }
              evidence={address.evidence}
              onExpandEvidence={onEvidence}
              inspectedId={
                beside || paneTab !== 'context' ? null : (inspected?.id ?? null)
              }
              onInspect={beside ? undefined : inspectHere}
              contextToggle={
                beside ? (
                  <IconTip
                    label={t('surface.closeBeside')}
                    command="surface.closeBeside"
                  >
                    <Button
                      variant="ghost"
                      size="icon"
                      className="hidden min-[1280px]:inline-flex"
                      aria-label={t('surface.closeBeside')}
                      onClick={closeBeside}
                    >
                      <X aria-hidden="true" />
                    </Button>
                  </IconTip>
                ) : (
                  <>
                    {terminalToggle}
                    {contextToggle}
                  </>
                )
              }
              onOpenContext={
                beside || besideFits
                  ? undefined
                  : () =>
                      openSheet(
                        document.querySelector(
                          '[data-testid="narrative-menu"]',
                        ),
                      )
              }
              onFolder={beside ? undefined : setFrameCwd}
              onUnknownFrames={beside ? undefined : setUnknownFrames}
              onFirstMessage={onFirstMessage}
              back={beside ? undefined : back}
              inBar={inBar}
              peerSessions={sessions}
              opened={page}
              onAgent={onAgent}
            />
          </OpenFileContext.Provider>
        </OpenAgentContext.Provider>
        {currentRun && composerId ? (
          // Nobody writes to an agent: on its page the session's message box is put away,
          // with everything the person has in it.
          <div key={currentRun.run_ref} hidden={!!page} className="contents">
            <WorkComposer
              inputId={composerId}
              frame="docked"
              attached={{
                run: currentRun,
                group: groupOf(current.session),
                firstMessage: !!asksFirst[currentRun.run_ref],
                title:
                  operatorName(current.session) ??
                  runTitle(current.session) ??
                  sessionPlace(current.session, workspaceNames) ??
                  sessionShortId(current.session),
              }}
            />
          </div>
        ) : current.loading ? (
          <ComposerResting />
        ) : null}
      </TerminalHost>
    )
  }

  // ONE DETAILS, mounted where it is shown: beside the work or in the sheet, never both.
  const details = (
    <SessionContextPane
      resolution={resolution}
      inspected={inspected}
      evidence={address.evidence}
      onExpandEvidence={onEvidence}
      peerSessions={sessions}
      frameCwd={frameCwd}
      unknownFrames={unknownFrames}
      panel={address.panel}
      onPanel={onPanel}
      agent={opened ? agentKey : undefined}
      onAgent={onAgent}
      onTab={setPaneTab}
    />
  )

  // A new session uses the work region; the sidebar already holds the work list.
  if (
    !loading &&
    emptyAction &&
    (starting || (sessions.length === 0 && !resolution.target))
  )
    return (
      <div
        className="flex min-h-0 min-w-0 flex-1 flex-col overflow-y-auto"
        data-testid={embedded ? undefined : 'work-surface'}
      >
        {listHeader}
        {emptyAction}
      </div>
    )

  // The list is a destination of its own, never a second column beside the thread.
  if (!resolution.target || address.pane === 'rail')
    return (
      <div
        className="flex min-h-0 min-w-0 flex-1 flex-col"
        data-testid={embedded ? undefined : 'work-surface'}
      >
        {listHeader}
        <section
          ref={railSection}
          id={paneId('rail')}
          aria-label={t('surface.pane.rail')}
          className="flex min-h-0 min-w-0 flex-1 flex-col"
        >
          {strip ? <SessionStrip {...strip} show={show} /> : null}
          {sessions.length > 0 ? (
            <div className="flex shrink-0 flex-wrap items-center gap-2 px-3 pb-2">
              <Input
                ref={filterField}
                type="search"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={t('list.filter')}
                aria-label={t('list.filter')}
                data-testid="rail-filter"
                className="min-w-0 flex-1"
              />
              {folders.length > 1 ? (
                <Select
                  value={folder ? `folder:${folder}` : 'all'}
                  onValueChange={(value) =>
                    setStoredFolder(
                      value === 'all' ? null : value.slice('folder:'.length),
                    )
                  }
                >
                  <SelectTrigger
                    aria-label={t('list.folderFilter')}
                    className="w-auto max-w-[40%] shrink-0"
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="all">{t('list.allFolders')}</SelectItem>
                    {folders.map((name) => (
                      <SelectItem key={name} value={`folder:${name}`}>
                        {name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              ) : null}
              {onBar('state') ? (
                <FacetChip
                  label={t('list.stateFilter')}
                  all={t('list.allStates')}
                  value={facets.state}
                  defaultOpen={justAdded === 'state'}
                  choices={facetChoices.states.map((state) => ({
                    value: state,
                    label: statusWord(state),
                  }))}
                  onChange={(state) => setFacet('state', state)}
                />
              ) : null}
              {onBar('tool') ? (
                <FacetChip
                  label={t('list.toolFilter')}
                  all={t('list.allTools')}
                  value={facets.tool}
                  defaultOpen={justAdded === 'tool'}
                  choices={facetChoices.tools}
                  onChange={(tool) => setFacet('tool', tool)}
                />
              ) : null}
              {onBar('person') ? (
                <FacetChip
                  label={t('list.personFilter')}
                  all={t('list.allPeople')}
                  value={facets.person}
                  defaultOpen={justAdded === 'person'}
                  choices={facetChoices.persons}
                  onChange={(person) => setFacet('person', person)}
                />
              ) : null}
              {addable.length > 0 ? (
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button
                      variant="ghost"
                      size="sm"
                      className="shrink-0"
                      aria-label={t('list.addFilter')}
                    >
                      <Plus aria-hidden />
                      {t('list.filterButton')}
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="start">
                    {addable.map((key) => (
                      <DropdownMenuItem
                        key={key}
                        onSelect={() => {
                          setJustAdded(key)
                          setAdded((was) => new Set([...was, key]))
                        }}
                      >
                        {t(`list.facet.${key}`)}
                      </DropdownMenuItem>
                    ))}
                  </DropdownMenuContent>
                </DropdownMenu>
              ) : null}
            </div>
          ) : null}
          <div className="min-h-0 flex-1 scroll-py-2 overflow-y-auto px-1">
            {noMatch && farHits.length > 0 ? (
              // Sessions older than the loaded page, found by the console's search.
              <ul data-testid="rail-far-hits" className="flex flex-col">
                {farHits.map((hit) => (
                  <li key={hit.id}>
                    <Link
                      to={'/sessions' as never}
                      search={{ [SESSION_PARAM]: hit.id } as never}
                      className="line-clamp-2 px-3 py-2 text-body font-medium [overflow-wrap:anywhere] text-text outline-none hover:bg-hover focus-ring"
                    >
                      {hit.name}
                    </Link>
                  </li>
                ))}
              </ul>
            ) : noMatch ? (
              <StateBlock
                state="filtered"
                size="panel"
                data-testid="rail-no-match"
                title={t('list.noMatch')}
                filters={[
                  query.trim(),
                  folder,
                  facets.state ? statusWord(facets.state) : null,
                  facetChoices.tools.find((c) => c.value === facets.tool)
                    ?.label,
                  facetChoices.persons.find((c) => c.value === facets.person)
                    ?.label,
                  show ? t(`list.group.${show}`) : null,
                ]
                  .filter(Boolean)
                  .join(' · ')}
                hiddenCount={sessions.length}
                onClear={clearFilters}
              />
            ) : (
              rail
            )}
          </div>
          {listFooter}
          {menu.dialogs}
        </section>
      </div>
    )

  return (
    <div
      className="group/surface relative flex min-h-0 min-w-0 flex-1 flex-col"
      data-testid={embedded ? undefined : 'work-surface'}
    >
      {listHeader}
      <div
        ref={surfaceGrid}
        data-context={detailsBeside ? 'open' : 'closed'}
        style={surfaceVars}
        className={cn(
          // The list is 292 px wide and Details 304 px, 264 and 280 px at 1350 px and below
          // (the regression design); the conversation takes the rest. A row's title is cut with an
          // ellipsis and its whole text is on the row's hover.
          // A person can drag either edge (--list-w, --ctx-w are then set inline); each
          // pane stops at 35% of the surface, so a width stored on a wide screen never
          // squeezes the thread on a narrow one.
          'relative grid min-h-0 flex-1 [--ctx-w:304px] [--list-w:292px] max-[1350px]:[--ctx-w:280px] max-[1350px]:[--list-w:264px]',
          // ONE column template: a media-prefixed one beside another would outrank it.
          detailsBeside
            ? 'grid-cols-[minmax(0,1fr)_min(var(--ctx-w),35%)]'
            : 'grid-cols-1',
          // Under a terminal that covers the session (terminal-drawer.tsx) nothing is seen,
          // pressed or focused, and the conversation keeps its size and scroll position.
          split && address.pane === 'beside'
            ? 'min-[1280px]:group-has-[[data-covers]]/surface:invisible'
            : 'group-has-[[data-covers]]/surface:invisible',
        )}
      >
        <div className={cn('flex min-h-0 min-w-0 flex-col overflow-clip')}>
          {/* A phone shows one pane: the strip is above the conversation too, and its
              filters bring the list in front. */}
          {strip ? (
            <SessionStrip
              {...strip}
              show={show}
              toList
              className="pt-2 min-[761px]:hidden"
            />
          ) : null}
          {split ? (
            <div
              role="group"
              className="flex h-12 shrink-0 items-center gap-1 border-b border-line px-2 min-[1280px]:hidden"
              aria-label={t('surface.switchSession')}
            >
              <div className="flex min-w-0 flex-1 gap-1">
                {(['narrative', 'beside'] as const).map((value) => {
                  const pressed =
                    (address.pane === 'beside' ? 'beside' : 'narrative') ===
                    value
                  return (
                    <Button
                      key={value}
                      variant="ghost"
                      size="sm"
                      aria-pressed={pressed}
                      aria-controls={paneId(value)}
                      onClick={() => onPane(value)}
                      className="min-w-0 truncate aria-pressed:bg-active"
                      offlineOk
                    >
                      {t(
                        value === 'beside'
                          ? 'surface.besideSession'
                          : 'surface.currentSession',
                      )}
                      {/* The key moves to the other column: it is drawn on the one it
                          would open. */}
                      {pressed ? null : (
                        <CommandKeys command="surface.focusBeside" />
                      )}
                    </Button>
                  )
                })}
              </div>
              <IconTip
                label={t('surface.closeBeside')}
                command="surface.closeBeside"
              >
                <Button
                  variant="ghost"
                  size="icon"
                  className="ml-auto"
                  aria-label={t('surface.closeBeside')}
                  onClick={closeBeside}
                >
                  <X aria-hidden="true" />
                </Button>
              </IconTip>
            </div>
          ) : null}
          <div
            ref={threadsGrid}
            style={threadsVars}
            className={cn(
              'relative grid min-h-0 min-w-0 flex-1',
              // Two threads split the width evenly until a person drags the divider
              // (--beside-w, the second thread's width), within 30% to 70%.
              split &&
                '[--beside-w:50%] min-[1280px]:grid-cols-[minmax(0,1fr)_clamp(30%,var(--beside-w),70%)]',
            )}
          >
            <section
              id={paneId('narrative')}
              ref={primaryColumn}
              tabIndex={split ? -1 : undefined}
              aria-label={t(
                split ? 'surface.currentSession' : 'surface.pane.narrative',
              )}
              onFocusCapture={() => {
                if (split && address.pane !== 'narrative') onPane('narrative')
              }}
              data-focused={!split || focusedColumn === 'narrative'}
              className={cn(
                'flex min-h-0 min-w-0 flex-col overflow-clip',
                // The ring says which of two columns takes the keys; one narrative has no
                // such question.
                split && 'outline-none focus-within-ring',
                split &&
                  address.pane === 'beside' &&
                  'hidden min-[1280px]:flex',
              )}
            >
              {column(resolution, false)}
            </section>
            {split && besideResolution ? (
              <section
                id={paneId('beside')}
                ref={besideColumn}
                tabIndex={-1}
                aria-label={t('surface.besideSession')}
                onFocusCapture={() => {
                  if (address.pane !== 'beside') onPane('beside')
                }}
                data-focused={focusedColumn === 'beside'}
                className={cn(
                  'flex min-h-0 min-w-0 flex-col overflow-hidden border-line outline-none min-[1280px]:border-l focus-within-ring',
                  address.pane !== 'beside' && 'hidden min-[1280px]:flex',
                )}
              >
                {column(besideResolution, true)}
              </section>
            ) : null}
            {split && besideResolution ? (
              <PaneResizeHandle
                pane={BESIDE_PANE}
                container={threadsGrid}
                target={besideColumn}
                grow={-1}
                label={t('surface.resize.beside')}
                style={{ right: 'clamp(30%, var(--beside-w), 70%)' }}
                className="translate-x-1/2 max-[1279px]:hidden"
              />
            ) : null}
          </div>
        </div>

        {detailsBeside ? (
          <>
            <PaneResizeHandle
              pane={CONTEXT_PANE}
              container={surfaceGrid}
              target={contextColumn}
              grow={-1}
              label={t('surface.resize.context')}
              style={{ right: 'min(var(--ctx-w), 35%)' }}
              className="translate-x-1/2"
            />
            <section
              ref={contextColumn}
              id={paneId('context')}
              aria-label={t('surface.pane.context')}
              // The column does not scroll: the pane's tab bar stays put and each tab
              // fills the height below it (session-context-pane.tsx).
              className="flex min-h-0 min-w-0 flex-col border-l border-line p-4"
            >
              <div className="mb-2 flex shrink-0 items-center justify-end">
                <Button
                  variant="ghost"
                  size="icon"
                  onClick={() => {
                    setContextOpen(false)
                    focusToToggle()
                  }}
                  aria-label={t('surface.closeContext')}
                  title={t('surface.closeContext')}
                  data-testid="context-close"
                >
                  <X />
                </Button>
              </div>
              {details}
            </section>
          </>
        ) : null}
      </div>
      {/* Under the whole surface, Details included: the terminal keeps the width.
          It is the current session's, so it hides with that session's column. */}
      <div
        className={cn(
          'contents',
          split && address.pane === 'beside' && 'max-[1279px]:hidden',
        )}
      >
        <TerminalDrawer run={primaryRun(resolution.session.runs)} />
      </div>
      <Sheet
        open={sheetOpen}
        onOpenChange={(open) => {
          if (!open) closeSheet()
        }}
      >
        <SheetContent
          id={paneId('context')}
          aria-describedby={undefined}
          className="max-w-md overflow-y-auto p-4"
          onCloseAutoFocus={(e) => {
            e.preventDefault()
            returnFocus(
              sheetOpener.current,
              detailsButton.current,
              document.querySelector('[data-testid="narrative-menu"]'),
            )
            sheetOpener.current = null
          }}
        >
          <SheetHeader>
            <SheetTitle>{t('surface.details')}</SheetTitle>
          </SheetHeader>
          {sheetOpen ? details : null}
        </SheetContent>
      </Sheet>
      {/* The verbs the palette offers on this thread open their dialogs here. */}
      {menu.dialogs}
    </div>
  )
}
