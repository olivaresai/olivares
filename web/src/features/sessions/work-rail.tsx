// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE WORK RAIL — every session, grouped by what it needs from the operator.
//
// ⛔ NO GESTURE WITHOUT A KEYBOARD PATH, AND NO KEY WITHOUT A NAMED ONE. A review
//    rejected drag-and-drop as the way to change state for this reason, and the rule is
//    general: `p` pins the focused row, and the SAME action is offered in words, with
//    this key beside it, in the narrative pane's menu — which also names the action
//    before it happens (Pin / Unpin), the other half of the same rule.
//
//    ⛔ EVERY ROW HAS ONE ACTIONS MENU, opened three ways: a right-click (the
//       browser's own menu said Back and Reload), the `⋯` beside the row, and Shift+F10
//       or the menu key on the focused row. The `⋯` is NOT a control inside the row, and
//       that is not a preference: `option` is children-presentational in ARIA, so a
//       focusable control inside one is ignored by assistive technology and reported by
//       axe (`nested-interactive`), and a first draft that put one in every row broke the
//       rail's single tab stop. It is a pointer shortcut beside the option, the way Open
//       beside is; the keyboard's path is the declared key.
//
// ⛔ ARROWS MOVE, ENTER OPENS. Moving focus is not choosing: an operator walking the
//    rail with the keyboard must be able to read the labels without firing a
//    navigation per keystroke, which on this screen would be a request per keystroke.
//    That is the `aria-selected` / focus split a listbox is FOR, so the rail is one:
//    `role="listbox"` with roving tabindex, one tab stop for the whole rail.
//    The pointer's Open beside button is not in that tab order or that tree.
//
// ⛔ AND A ROW IS CALLED BY WHAT IT IS, NOT BY ITS LAST FILE. `sessionNaming` is the list's
//    one policy over the front door's ladder — the operator's name, then the summary or
//    goal the engine sent, then the session's tool and folder, then "untitled" with the
//    distinguishing tail — and it is imported rather than re-derived, so the rail, the
//    table and the sidebar can never tell the same session two different ways. The action
//    and resource a connector reported are the secondary fact: on the row's hover and in
//    the thread, never the title.
import { PathText } from '@/components/ui/path-text'
import {
  CalendarClock,
  ChevronDown,
  Columns2,
  GitBranch,
  MoreHorizontal,
  Pin,
  SquareTerminal,
} from 'lucide-react'
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from 'react'
import { flushSync } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { EmptyState } from '@/components/ui/empty-state'
import { Tag } from '@/components/ui/tag'
import { useMinWidth } from '@/lib/hooks/use-min-width'
import { StateBlock } from '@/components/ui/state-block'
import { Tile } from '@/components/ui/tile'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { runFolder } from './folder'
import { AccountBadge } from '@/features/agent-tools/account-marks'
import { launchedByAnother } from '@/features/agentops/run-state-word'
import { workLine } from '@/features/home/work-line'
import { humanDurationSeconds } from '@/features/shared'
import { resolveBinding } from '@/lib/keybindings/model'
import { KEYBINDINGS } from '@/lib/keybindings/table'
import { formatMicroUsd } from '@/lib/format'
import { useClock } from '@/features/shared/clock'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { usePreferencesStore, type Density } from '@/stores/preferences'
import { IconTip } from './icon-tip'
import { undoLatest } from './list-undo'
import {
  ActivityWhen,
  StateWord,
  useForgetTurnsOnLeave,
  useSeenTurns,
} from './session-state-word'
import {
  primaryRun,
  restartEndedRun,
  runAwaitedApproval,
  sessionDriver,
  sessionFolder,
  sessionNaming,
  sessionPlace,
  sessionWorkspace,
  sessionWorktree,
  sharedNames,
  type UnifiedSession,
} from './provenance'
import { RowContext, RowLines, rowReadsRecord } from './row-facts'
import { runNow } from './run-now'
import type { SessionVerb } from './session-menu'
import { sessionUsage } from './session-usage'
import { addressOf } from './session-address'
import { SessionIdentity } from './session-identity'
import { SessionToolMark } from './session-tool-mark'
import { isPinnable } from './session-pins'
import {
  awaitingRun,
  finishedCount,
  groupSessions,
  isMarkedDone,
  isUnread,
  railOrder,
  WORK_GROUPS,
  type WorkGroup,
  withoutFinished,
} from './session-groups'

export interface WorkRailProps {
  /** The workspaces' names by ref, for the row a workspace's sessions sit under. */
  workspaceNames?: ReadonlyMap<string, string>
  sessions: readonly UnifiedSession[]
  /** The address of the session on screen, or null. */
  selected: string | null
  onOpen: (session: UnifiedSession) => void
  onOpenBeside?: (session: UnifiedSession) => void
  pinned: ReadonlySet<string>
  /** Pin or unpin the session at this address; null offers no pin at all. */
  onTogglePin: ((address: string) => void) | null
  /** The items of a row's actions menu; absent, a row has no menu and a right-click is
   * the browser's. */
  rowMenu?: (session: UnifiedSession) => ReactNode
  /** The one next step of a session at rest (Wake), when its menu offers it. */
  rowStep?: (
    session: UnifiedSession,
  ) => Pick<SessionVerb, 'label' | 'icon' | 'run'> | undefined
  /** Why the estate could not be read. With no session listed it replaces the empty state:
   * "no sessions yet" over an engine that failed to answer is false. */
  error?: unknown
  onRetry?: () => void
  loading?: boolean
  /** The person reading: another person's session never says what it is doing. */
  viewerId?: string
  /** The request a session waits on, drawn under its row; null when this person may not read
   * it. `lead` is true for the oldest request that can be answered here, the one Alt+A
   * approves, and `onAnswers` says whether this one can. */
  renderRequest?: (
    session: UnifiedSession,
    request: {
      name: string
      /** Its place among the requests drawn, from 0. */
      at: number
      lead: boolean
      onAnswers: (answers: boolean) => void
    },
  ) => ReactNode
  /** Two-line rows, or the Sessions table with its column header. Left out, the list is a
   * table from TABLE_MIN_WIDTH up and rows below it. */
  layout?: 'rows' | 'table'
}

/**
 * THE SESSIONS PAGE ON A WIDE SCREEN IS THE COCKPIT'S ROW, under one header: the tool's mark in
 * its tile with the name, and under it the tool, model, effort and account; what the session is
 * doing now; its folder with the branch and the lines it changed; its cost with the context it
 * has used; its state; and when it last did something with how long it ran. Every column but
 * the first two has a fixed width, so a row nested under its workspace or worktree keeps its
 * cells under their headers, and the state's holds the longest word of the eleven languages.
 * Below this width (a laptop with the sidebar open, a tablet, a phone) the fixed columns would
 * leave the name too little room, and the list keeps its two-line rows.
 */
const TABLE_MIN_WIDTH = 1280
const TABLE_GRID =
  'grid grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)_10rem_6.5rem_9.5rem_5rem] items-center gap-x-3'
const TABLE_COLUMNS = [
  'session',
  'doing',
  'folder',
  'cost',
  'state',
  'activity',
] as const
/** The cells holding a figure are read against their right edge, as numbers are. */
const FIGURE = 'text-right tabular-nums'

/**
 * THE LIST'S LEAST ROW HEIGHT: the `h-*` token of `DENSITY_ROW` for the operator's density
 * (stores/preferences.ts; work-rail.test.tsx pins the two together), from the shell's
 * breakpoint up, as a minimum: a title on two lines makes the row taller. Below it the row
 * keeps a 44 px touch target. A literal per density so the class is in the stylesheet.
 */
const ROW_HEIGHT: Record<Density, string> = {
  compact: 'min-h-14 min-[761px]:min-h-11',
  comfortable: 'min-h-14 min-[761px]:min-h-12',
}

/** Whether every session of the list has the same value: then no row needs to say it. */
function sharedByAll(values: readonly (string | null)[]): boolean {
  return values.length > 1 && values.every((v) => v === values[0])
}

/**
 * A ROW: what the session is called first, on up to two lines, beside the session's identity
 * (the provider's mark, the model and the effort) on every row; under it, small, the folder
 * and at the right what it is doing in a word with its time. The folder is left out when
 * every row of the list shares it. The full path and what it is doing now are on the row's
 * hover and in the thread it opens.
 */
function RailRow({
  session,
  selected,
  focused,
  pinned,
  onOpen,
  registerRef,
  shared,
  onOpenBeside,
  step,
  menu,
  menuOpen,
  onMenuOpenChange,
  onMenuClosed,
  onFocused,
  showFolder,
  showBranch,
  table,
  workspaceNames,
  viewerId,
}: {
  session: UnifiedSession
  selected: boolean
  focused: boolean
  pinned: boolean
  onOpen: (session: UnifiedSession) => void
  registerRef: (address: string, el: HTMLDivElement | null) => void
  /** Names another row of this rail also carries: those rows show their tail. */
  shared: ReadonlySet<string>
  onOpenBeside?: (session: UnifiedSession) => void
  /** The one next step of a session at rest: a verb of its menu, drawn on the row as well. */
  step?: Pick<SessionVerb, 'label' | 'icon' | 'run'>
  /** The row's actions menu items; absent, the row has no menu. */
  menu?: (session: UnifiedSession) => ReactNode
  menuOpen: boolean
  onMenuOpenChange: (open: boolean) => void
  /** Where focus goes when the menu closes: back to this row, not to the `⋯`. */
  onMenuClosed: () => void
  /** The row took DOM focus, by a click or by the keyboard. */
  onFocused: () => void
  /** Draw the folder: false when every row of the list shares it. */
  showFolder: boolean
  /** Name the worktree's branch on the row: false under the worktree's own heading. */
  showBranch: boolean
  /** Draw the row as a line of the Sessions table. */
  table: boolean
  /** The registered folders' names by workspace ref: a folder is called by its name, never
   * by the directory its owner's id names. */
  workspaceNames?: ReadonlyMap<string, string>
  viewerId?: string
}) {
  const { t } = useTranslation('sessions')
  const density = usePreferencesStore((s) => s.density)
  const address = addressOf(session)
  const run = primaryRun(session.runs)
  const unread = isUnread(session)
  // The clause comes from the OBSERVED half, through that same ladder. With no observed
  // half there is no sentence to tell — a launched run whose telemetry has not arrived
  // is a real state, and saying so beats printing its reference twice.
  // Another person's session shows facts and none of its words, whatever the engine sent.
  const theirs = launchedByAnother(run, viewerId)
  const line = session.live && !theirs ? workLine(session.live).text : null
  const seconds = session.live?.duration_seconds ?? 0
  // What the session cost, as the engine reported it: nothing when it reported none, and
  // never a printed $0. A subtotal of runs that did not all report one is said to be partial,
  // as the session's own meter says it.
  const usage = sessionUsage(session.runs, session.live)
  const cost = usage?.costMicroUsd
  // ⛔ THE ROW IS CALLED WHAT IT IS DOING, AND IT USED TO BE CALLED BY ITS REFERENCE.
  //    `sessionLabel`'s second rung is `s.sessionRef`, so a rail of six discovered
  //    sessions read `sess-coder-7a3f`, `sess-batch-1` … — six machine ids where the
  //    operator has to choose one. `sessionNaming` is the front door's ladder; when it
  //    has no sentence the row says so, and the distinguishing tail stays in its description.
  const naming = sessionNaming(session, t('untitled'), shared, workspaceNames)
  const branch = showBranch ? sessionWorktree(session) : null
  // A session a recurring schedule started for its owner says so on its row.
  const scheduled = run?.started_by_schedule
    ? t('rail.startedBySchedule', {
        name:
          run.started_by_schedule.name || run.started_by_schedule.schedule_id,
      })
    : null
  // Name, tail and WHOLE reference on one hover, the way the front door's rows do it:
  // a truncated name stays readable and the identifier stays reachable from the row
  // that no longer paints it. Duplicates are dropped — an untitled row whose tail IS
  // its reference would otherwise say it twice.
  const nameTitle = [naming.name, naming.shortId, naming.reference]
    .filter((part, i, all) => part && all.indexOf(part) === i)
    .join(' · ')
  // The hover text: the tool and folder when the name is not already them, the folder's
  // full path, the elapsed time and the observed clause — the facts the row used to spend
  // a second line on, which was blank for every observed session. `undefined` and not an
  // empty string when there is none: a tooltip that says nothing is worse than no tooltip.
  const place = sessionPlace(session, workspaceNames)
  const folder = sessionFolder(session, workspaceNames)
  const driver = sessionDriver(session)
  const readsRecord = table && rowReadsRecord(run, viewerId)
  const rowTitle =
    [
      place && place !== naming.name ? place : null,
      // The folder Olivares made for the run is named by the run's id and is no place
      // an operator chose (`runFolder`): its path is not painted either.
      runFolder(run) ? run?.workspace_path : null,
      seconds > 0 ? humanDurationSeconds(seconds) : null,
      line,
      // The tail that tells two untitled rows apart is no text on the row: it stays in the
      // row's description, on the name's hover and under Technical details.
      naming.shortId,
    ]
      .filter(Boolean)
      .join(' · ') || undefined

  // The account and the state fade, not hide, under the pointer's row buttons: they keep
  // their place and the row's accessible name. Hover only: a focused row is not asking for
  // the buttons.
  const fade = (onOpenBeside || menu) && 'min-[761px]:group-hover/row:opacity-0'

  // The title, with its pin, unread mark and worktree branch: the same in both layouts.
  const nameEl = (
    <span
      data-testid="rail-row-name"
      title={nameTitle}
      className={cn(
        'line-clamp-2 min-w-0 flex-1 text-body [overflow-wrap:anywhere] text-text',
        unread ? 'font-semibold' : 'font-medium',
      )}
    >
      {pinned ? (
        <>
          {/* An `aria-label` on a bare <svg> is not reliably announced: the icon is
          hidden and the WORD joins the row's accessible name, which for a
          `role="option"` is composed from its contents. A pin is a state the
          operator put the row in, so it is painted in the muted register: the
          accent is not a second meaning in a 360 px list. */}
          <Pin
            className="mr-1 inline size-3 align-[-1px] text-muted-foreground"
            aria-hidden="true"
          />
          <span className="sr-only">{t('rail.pinnedMark')}</span>{' '}
        </>
      ) : null}
      {unread ? (
        <>
          {/* The word joins the row's accessible name, as the pin's does; the dot is
          the sighted person's mark. */}
          <span
            aria-hidden="true"
            className="mr-1.5 inline-block size-1.5 rounded-full bg-text align-[1px]"
          />
          <span className="sr-only">{t('rail.unreadMark')}</span>{' '}
        </>
      ) : null}
      <span>{naming.name}</span>
      {branch && !table ? (
        <span className="font-normal text-caption text-text-3">
          {' '}
          <GitBranch
            className="inline size-3 align-[-1px]"
            aria-hidden="true"
          />{' '}
          <PathText value={branch} size="small" tone="muted" copy={false} />
        </span>
      ) : null}
      {scheduled ? (
        <span
          data-testid="rail-row-schedule"
          className="block font-normal text-caption text-text-3"
        >
          <CalendarClock
            className="mr-1 inline size-3 align-[-1px]"
            aria-hidden="true"
          />
          {scheduled}
        </span>
      ) : null}
    </span>
  )
  // WHAT THE SESSION IS DOING NOW: the line its agent wrote, else the observed clause when the
  // title is not already it, else the action the tool is on.
  const said = theirs ? null : runNow(run)
  const nowLine = (() => {
    if (theirs || said) return said
    const action = session.live?.current_action?.trim()
    const resource = session.live?.current_resource?.trim()
    const acting = action
      ? resource
        ? `${action} · ${resource}`
        : action
      : null
    return line && line !== naming.name ? line : acting
  })()
  // Why a session that a restart ended sits still: its state alone (Paused, Failed) does not
  // say it. The person's own mark of done ends the matter.
  const restartLine =
    run && restartEndedRun(run) && !isMarkedDone(session) ? (
      <span
        data-testid="rail-row-restart"
        className="truncate text-caption text-text-2"
      >
        {t('list.restartEnded')}
      </span>
    ) : null
  // How long the session ran: what the engine observed, else its run's own times. A run still
  // going is measured against a clock that ticks every 30 s, read by a hook, never in render.
  const nowMs = useClock(table && !!run?.started_at && !run.stopped_at, {
    everyMs: 30_000,
  })
  const ranSeconds =
    seconds > 0
      ? seconds
      : run?.started_at
        ? Math.max(
            0,
            ((run.stopped_at ? Date.parse(run.stopped_at) : nowMs) -
              Date.parse(run.started_at)) /
              1000,
          )
        : 0
  const costText = cost
    ? usage?.costPartial
      ? t('meter.costPartial', {
          cost: formatMicroUsd(cost, { compact: true }),
        })
      : formatMicroUsd(cost, { compact: true })
    : null

  return (
    <div className="group/row relative">
      {/* eslint-disable-next-line jsx-a11y/click-events-have-key-events -- the rail's wrapper handles the arrow keys and Enter for every option */}
      <div
        ref={(el) => registerRef(address, el)}
        role="option"
        aria-selected={selected}
        tabIndex={focused ? 0 : -1}
        data-testid="rail-row"
        data-address={address}
        onClick={() => onOpen(session)}
        onFocus={onFocused}
        onContextMenu={
          menu
            ? (e) => {
                e.preventDefault()
                onMenuOpenChange(true)
              }
            : undefined
        }
        /* ⛔ TWO SHORT LINES, BOTH WITH WORDS: the folder and the state above,
         the name below. The old second line was blank for every observed session
; this one carries the place and what the session is doing, which is what
         a person picks a row BY. The name is cut with an ellipsis and its whole text
         (name, tail, reference) is on the name's hover.

         ⛔ SELECTED IS NEUTRAL. The orange marks the one action, the focus ring and the
         brand; "this is open" is a tonal fill, and the state is a word. */
        title={rowTitle}
        className={cn(
          'group relative cursor-pointer px-3 py-1.5 outline-none transition-colors',
          table ? TABLE_GRID : 'flex items-center gap-2.5',
          ROW_HEIGHT[density],
          selected ? 'bg-active' : 'hover:bg-hover',
          'focus-ring',
          // The pointer's Open beside button takes the time's place on hover (below), so the
          // name keeps the room: reserving 48 px for it on every row left a title 103 px.
          // With a coarse pointer from the shell breakpoint up (a tablet has no hover to
          // reveal it), the button is always painted and keeps its own column. A phone has
          // no row buttons at all: a tap opens the thread, whose `⋯` holds the same
          // actions, and a long press opens the row's menu where the browser offers one.
          onOpenBeside && menu
            ? 'min-[761px]:pointer-coarse:pr-22'
            : (onOpenBeside || menu) && 'min-[761px]:pointer-coarse:pr-12',
        )}
      >
        {table ? (
          <>
            <span className="flex min-w-0 items-center gap-3">
              {driver ? (
                <SessionToolMark driver={driver} size="base" />
              ) : (
                <Tile size="row">
                  <SquareTerminal />
                </Tile>
              )}
              <span className="flex min-w-0 flex-1 flex-col justify-center gap-0.5">
                <span className="flex min-w-0">{nameEl}</span>
                <span data-testid="rail-cell-tool" className="flex min-w-0">
                  <SessionIdentity
                    session={session}
                    run={run}
                    form="cell"
                    className="max-w-full"
                    account={
                      <AccountBadge
                        profileRef={session.profileRef}
                        className="min-w-0 shrink"
                      />
                    }
                  />
                </span>
              </span>
            </span>
            <span
              data-testid="rail-cell-now"
              className="line-clamp-2 min-w-0 text-caption [overflow-wrap:anywhere] text-text-2"
            >
              {restartLine ??
                (nowLine ? (
                  <span data-testid="rail-row-now">{nowLine}</span>
                ) : null)}
            </span>
            <span
              data-testid="rail-cell-folder"
              className="flex min-w-0 flex-col items-start gap-0.5"
            >
              {folder ? (
                <Tag className="min-w-0">
                  <span className="truncate">{folder}</span>
                </Tag>
              ) : null}
              {branch || readsRecord ? (
                <span className="flex max-w-full min-w-0 items-center gap-1.5 text-caption text-text-3 empty:hidden">
                  {branch ? (
                    <span className="flex min-w-0 items-center gap-1">
                      <GitBranch
                        className="size-3 shrink-0"
                        aria-hidden="true"
                      />
                      <PathText
                        value={branch}
                        size="small"
                        tone="muted"
                        copy={false}
                      />
                    </span>
                  ) : null}
                  {readsRecord ? <RowLines run={run} /> : null}
                </span>
              ) : null}
            </span>
            <span
              className={cn(
                FIGURE,
                'flex min-w-0 flex-col items-end text-caption text-text-3',
              )}
            >
              <span
                data-testid="rail-cell-cost"
                className="font-medium text-text-2"
              >
                {costText}
              </span>
              {readsRecord ? <RowContext run={run} /> : null}
            </span>
            <span
              data-testid="rail-cell-state"
              className="flex min-w-0 flex-col items-start justify-center"
            >
              <StateWord session={session} wordOnly />
            </span>
            <span
              className={cn(
                FIGURE,
                'flex min-w-0 flex-col items-end text-caption text-text-3',
                fade,
              )}
            >
              <span data-testid="rail-cell-activity">
                <ActivityWhen session={session} />
              </span>
              {ranSeconds > 0 ? (
                <span
                  data-testid="rail-cell-duration"
                  title={t('list.table.duration')}
                >
                  <span className="sr-only">{t('list.table.duration')} </span>
                  {humanDurationSeconds(ranSeconds)}
                </span>
              ) : null}
            </span>
          </>
        ) : (
          <span className="flex min-w-0 flex-1 flex-col justify-center gap-0.5">
            {/* The name, then the session's identity as a chip on every row (session-identity.tsx):
            the provider's mark, the model and the effort, the tool said to a reader. The
            chip gives up room before the name does, and its whole text is on its hover. */}
            <span className="flex min-w-0 items-start gap-2">
              {nameEl}
              <SessionIdentity
                session={session}
                run={run}
                form="chip"
                className="max-w-[45%] shrink"
              />
            </span>
            {restartLine ??
              (said ? (
                <span
                  data-testid="rail-row-now"
                  className="truncate text-caption text-text-2"
                >
                  {said}
                </span>
              ) : null)}
            {/* Under the name, small: the folder, and the state and its time at the right.
            The folder and the account give up room together, by their length, and the
            folder keeps six characters; the state word never gives up any. A folder left to
            shrink alone was cut to one letter ("d.", "i...") beside a whole account. */}
            <span className="flex min-w-0 items-center justify-end gap-2">
              {showFolder ? (
                <span
                  data-testid="rail-row-place"
                  className="min-w-[6ch] flex-auto truncate text-overline font-normal text-text-3"
                >
                  {folder}
                </span>
              ) : null}
              {cost ? (
                <span
                  data-testid="rail-row-cost"
                  className={cn(
                    'shrink-0 text-overline font-normal tabular-nums text-text-3',
                    fade,
                  )}
                >
                  {costText}
                </span>
              ) : null}
              <AccountBadge
                profileRef={session.profileRef}
                className={cn('max-w-24', fade)}
              />
              <span className={cn('flex shrink-0 items-center gap-1.5', fade)}>
                <StateWord session={session} />
              </span>
            </span>
          </span>
        )}
      </div>
      {step ? (
        <Button
          variant="secondary"
          size="sm"
          // Another of the row's pointer shortcuts, painted on hover beside them: the menu says
          // it to a keyboard, a coarse pointer and a phone. The keyboard stays on the row,
          // since the button goes with the state it was for.
          aria-hidden="true"
          tabIndex={-1}
          data-testid="rail-row-step"
          onPointerDown={(e) => e.preventDefault()}
          onClick={step.run}
          className={cn(
            'pointer-events-none absolute top-1/2 -translate-y-1/2 opacity-0 group-hover/row:pointer-events-auto group-hover/row:opacity-100 max-[760px]:hidden pointer-coarse:hidden',
            onOpenBeside && menu ? 'right-21' : 'right-11',
          )}
        >
          <step.icon aria-hidden="true" />
          {step.label}
        </Button>
      ) : null}
      {onOpenBeside ? (
        <IconTip label={t('surface.openBeside')} command="surface.openBeside">
          <Button
            variant="ghost"
            size="icon"
            aria-label={t('surface.openBeside')}
            // A POINTER SHORTCUT, not a second control in the listbox: a listbox owns
            // options, and a button per row would add a tab stop per row. Keyboard and
            // screen-reader users have the declared command (Alt+Shift+O on the row)
            // and the palette; this stays for the mouse and the touch screen.
            // Painted on hover (always with a coarse pointer, which has no hover; never on a
            // phone, which cannot open a session beside another,) and never on focus: a clicked or arrowed-to row is focus-within with
            // the pointer elsewhere, and the button sits over the time's end, which only a
            // hover fades out.
            aria-hidden="true"
            tabIndex={-1}
            onClick={() => onOpenBeside(session)}
            className={cn(
              'absolute top-1/2 -translate-y-1/2 opacity-0 group-hover/row:opacity-100 pointer-coarse:opacity-100 max-[760px]:hidden',
              menu ? 'right-11' : 'right-1',
            )}
          >
            <Columns2 aria-hidden="true" />
          </Button>
        </IconTip>
      ) : null}
      {menu ? (
        <DropdownMenu open={menuOpen} onOpenChange={onMenuOpenChange}>
          <IconTip
            label={t('rail.rowMenu', { name: naming.name })}
            command="rail.menu"
          >
            <DropdownMenuTrigger asChild>
              <Button
                variant="ghost"
                size="icon"
                aria-label={t('rail.rowMenu', { name: naming.name })}
                // THE POINTER'S WAY TO THE MENU, beside the option and not in it (see the
                // head of this file): out of the tab order and the accessibility tree,
                // like Open beside. Painted on hover, while its menu is open, and always
                // with a coarse pointer; not on a phone, where the thread's `⋯` and a long
                // press on the row hold the same items. There it stays laid out,
                // unseen and untouchable, because the menu a long press opens is placed
                // against it: a `display:none` trigger would put the menu at the corner.
                aria-hidden="true"
                tabIndex={-1}
                data-testid="rail-row-menu"
                className="absolute top-1/2 right-1 -translate-y-1/2 opacity-0 group-hover/row:opacity-100 data-[state=open]:opacity-100 min-[761px]:pointer-coarse:opacity-100 max-[760px]:pointer-events-none"
              >
                <MoreHorizontal aria-hidden="true" />
              </Button>
            </DropdownMenuTrigger>
          </IconTip>
          <DropdownMenuContent
            align="end"
            onCloseAutoFocus={(e) => {
              // The `⋯` is out of the tab order: focus returns to the row it acted on.
              e.preventDefault()
              onMenuClosed()
            }}
          >
            {menu(session)}
          </DropdownMenuContent>
        </DropdownMenu>
      ) : null}
    </div>
  )
}

export function WorkRail({
  sessions,
  selected,
  onOpen,
  pinned,
  workspaceNames,
  onTogglePin,
  error,
  onRetry,
  loading,
  onOpenBeside,
  rowMenu,
  rowStep,
  layout,
  viewerId,
  renderRequest,
}: WorkRailProps) {
  const { t } = useTranslation('sessions')
  const wide = useMinWidth(TABLE_MIN_WIDTH)
  const table = (layout ?? (wide ? 'table' : 'rows')) === 'table'
  useForgetTurnsOnLeave()
  useSeenTurns(sessions)
  const groups = groupSessions(sessions, pinned)
  // THE SNOOZED SECTION IS FOLDED: a snooze takes the session out of the list
  // until its moment, and one toggle under the list keeps it reachable, so a snooze is
  // never a way to lose a session. Folded, its rows are not drawn and not walked.
  const [showSnoozed, setShowSnoozed] = useState(false)
  const snoozedCount =
    groups.find((group) => group.id === 'snoozed')?.sessions.length ?? 0
  // THE ARCHIVED SECTION FOLDS THE SAME WAY, under its own toggle: one rule for
  // every session that is out of the list, whoever put it there.
  const [showArchived, setShowArchived] = useState(false)
  const archivedCount =
    groups.find((group) => group.id === 'archived')?.sessions.length ?? 0
  // THE WORKING SECTION ARRIVES OPEN: what is working now is what a person opens
  // the list for, so it is never hidden under what has finished. Its rows keep the order
  // they started in (`groupSessions`), so a running session does not move under the
  // pointer. A fold is the person's choice and the console remembers it.
  const showWorking = !usePreferencesStore((s) => s.workingFolded)
  const setWorkingFolded = usePreferencesStore((s) => s.setWorkingFolded)
  // SHOW FINISHED is the foot's choice, kept as a preference: the finished sections are
  // neither drawn nor walked while it is off.
  const showFinished = usePreferencesStore((s) => s.finishedShown)
  const setFinishedShown = usePreferencesStore((s) => s.setFinishedShown)
  // The session the person has open keeps its row when it finishes, finished hidden or not:
  // without it the thread has no highlighted row and the arrow keys have no start.
  const isOpen = (s: UnifiedSession) => !!selected && addressOf(s) === selected
  const order = railOrder(
    groups,
    showSnoozed,
    showArchived,
    showWorking,
    showFinished,
    isOpen,
  )
  const shared = sharedNames(sessions, t('untitled'), workspaceNames)
  const showFolder = !sharedByAll(
    sessions.map((s) => sessionFolder(s, workspaceNames)),
  )
  // Which requests, by their own ids, can be answered from their rows.
  const [answerable, setAnswerable] = useState<
    Readonly<Record<string, boolean>>
  >({})
  const rowRefs = useRef(new Map<string, HTMLDivElement>())

  // WHICH ROW THE KEYBOARD IS ON. It is NOT the selection: moving focus down a rail of
  // sessions must not open one per keystroke. It starts on the open session so a
  // deep-linked arrival can walk away from where it landed.
  const [focusedAddress, setFocusedAddress] = useState<string | null>(null)
  // The one row whose actions menu is open, if any.
  const [menuAddress, setMenuAddress] = useState<string | null>(null)
  const focused =
    (focusedAddress && order.some((s) => addressOf(s) === focusedAddress)
      ? focusedAddress
      : null) ??
    (selected && order.some((s) => addressOf(s) === selected)
      ? selected
      : (order[0] && addressOf(order[0])) || null)

  const registerRef = useCallback(
    (address: string, el: HTMLDivElement | null) => {
      if (el) rowRefs.current.set(address, el)
      else rowRefs.current.delete(address)
    },
    [],
  )

  const moveTo = useCallback((address: string) => {
    setFocusedAddress(address)
    rowRefs.current.get(address)?.focus()
  }, [])

  // THE FOCUS FOLLOWS A SESSION OPENED FROM OUTSIDE THE ROWS (the next or previous
  // session key) while it is in the list, so the next key acts on the open row.
  const listRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (selected && listRef.current?.contains(document.activeElement))
      rowRefs.current.get(selected)?.focus()
  }, [selected])

  /**
   * EVERY KEY HERE COMES FROM THE DECLARED TABLE, not from this switch. The table is
   * what the documentation page prints and what `model.test.ts` enumerates; a key
   * matched by hand here would be a binding nobody could find and nothing could check.
   * The context is `railFocused`, which is true because this handler only runs when the
   * rail has focus — and an unknown context key is false, so these rows cannot fire
   * anywhere else.
   */
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    // A row's open menu is portalled out of the rail's DOM but not out of its React
    // tree: its keys bubble here, and Enter on an item must not also open the session,
    // nor `p` typed to find an item pin it. Only keys pressed in the rail itself count.
    if (!e.currentTarget.contains(e.target as Node)) return
    // Row action buttons keep their native Enter/Space activation.
    if (e.target instanceof Element && e.target.closest('button')) return
    if (order.length === 0) return
    const command = resolveBinding(KEYBINDINGS, e, { railFocused: true })
    if (!command) return
    const index = order.findIndex((s) => addressOf(s) === focused)
    const at = index === -1 ? 0 : index

    if (command === 'rail.next' || command === 'rail.previous') {
      e.preventDefault()
      const next = command === 'rail.next' ? at + 1 : at - 1
      // No wrap: a rail that jumps from the last row to the first hides the fact that
      // the operator reached the end of the estate.
      if (next < 0 || next >= order.length) return
      moveTo(addressOf(order[next]))
      return
    }
    if (command === 'rail.first' || command === 'rail.last') {
      e.preventDefault()
      moveTo(addressOf(order[command === 'rail.first' ? 0 : order.length - 1]))
      return
    }
    if (command === 'rail.open') {
      e.preventDefault()
      const row = order[at]
      if (row) onOpen(row)
      return
    }
    if (command === 'rail.menu' && rowMenu) {
      e.preventDefault()
      const row = order[at]
      if (row) setMenuAddress(addressOf(row))
      return
    }
    if (command === 'rail.undo') {
      // Nothing to take back is not a claim on the key: the browser keeps it.
      if (undoLatest()) e.preventDefault()
      return
    }
    if (command === 'rail.pin' && onTogglePin) {
      e.preventDefault()
      const row = order[at]
      // A session with neither a run nor an observed live row has nothing to keep a pin on
      // (`isPinnable`): not offered.
      if (row && isPinnable(row)) onTogglePin(addressOf(row))
    }
  }

  if (!loading && sessions.length === 0) {
    if (error) return <QueryErrorState error={error} retry={onRetry} />
    return (
      <EmptyState
        size="panel"
        icon={<SquareTerminal />}
        title={t('empty.title')}
        description={t('empty.description')}
      />
    )
  }

  // The sections drawn: a folded one only while it is open (Working has its own control).
  const shown = showFinished ? groups : withoutFinished(groups, isOpen)
  const visible = shown.filter(
    (group) =>
      group.sessions.length > 0 &&
      (group.id !== 'snoozed' || showSnoozed) &&
      (group.id !== 'archived' || showArchived),
  )
  const fold = visible.find((group) => group.id === 'active')
  const above = visible.filter(
    (group) => group.id === 'pinned' || group.id === 'attention',
  )
  const below = visible.filter(
    (group) => group !== fold && !above.includes(group),
  )
  // THE SESSIONS OF ONE WORKSPACE ARE ONE GROUP (the section already put them side by side):
  // "shop · 2 sessions" above them, each still its own row with its mark, state and age.
  // One session of a workspace in a section is a row like any other. Inside it (or
  // alone), a session in a git worktree sits under that worktree's branch.
  const workspaceName = (run: readonly UnifiedSession[], ref: string) =>
    workspaceNames?.get(ref) ??
    run
      .map((s) =>
        sessionWorktree(s) ? null : sessionFolder(s, workspaceNames),
      )
      .find(Boolean) ??
    t('list.unnamedFolder')
  const nested = (key: string, name: string, children: ReactNode) => (
    <div key={key} role="group" aria-label={name}>
      <p
        aria-hidden="true"
        className="truncate px-3 pt-2 pb-0.5 text-caption text-text-3"
      >
        {name}
      </p>
      <div className="ms-3 border-s border-line">{children}</div>
    </div>
  )
  const worktreeRows = (list: readonly UnifiedSession[]) =>
    list.map((s) => {
      const branch = sessionWorktree(s)
      return branch
        ? nested(`wt:${s.key}`, branch, rowList([s], false))
        : rowList([s])
    })
  const rowsOf = (list: readonly UnifiedSession[]) => {
    const runs: UnifiedSession[][] = []
    for (const s of list) {
      const last = runs[runs.length - 1]
      const ref = sessionWorkspace(s)
      if (last && ref && sessionWorkspace(last[0]!) === ref) last.push(s)
      else runs.push([s])
    }
    return runs.map((run) => {
      const ref = run.length > 1 ? sessionWorkspace(run[0]!) : null
      if (!ref) return worktreeRows(run)
      const name = `${workspaceName(run, ref)} · ${t('summary.sessions', { count: run.length, n: run.length })}`
      return nested(`ws:${ref}`, name, worktreeRows(run))
    })
  }
  const rowList = (list: readonly UnifiedSession[], showBranch = true) =>
    list.map((s) => (
      <RailRow
        key={s.key}
        session={s}
        selected={addressOf(s) === selected}
        focused={addressOf(s) === focused}
        pinned={pinned.has(s.key)}
        onOpen={onOpen}
        onOpenBeside={addressOf(s) !== selected ? onOpenBeside : undefined}
        registerRef={registerRef}
        shared={shared}
        step={rowStep?.(s)}
        menu={rowMenu}
        menuOpen={menuAddress === addressOf(s)}
        onMenuOpenChange={(open) => {
          if (open) setFocusedAddress(addressOf(s))
          setMenuAddress(open ? addressOf(s) : null)
        }}
        onMenuClosed={() => moveTo(addressOf(s))}
        // THE KEYBOARD'S ROW IS THE ONE THAT HAS FOCUS, however it got there:
        // a click on a row moves it too, so `p` and Shift+F10 act on that row.
        onFocused={() => setFocusedAddress(addressOf(s))}
        showFolder={showFolder}
        showBranch={showBranch}
        table={table}
        workspaceNames={workspaceNames}
        viewerId={viewerId}
      />
    ))
  const requestId = (s: UnifiedSession) => {
    const run = awaitingRun(s)
    return run && runAwaitedApproval(run)
  }
  // ONE REQUEST LEADS: the oldest on screen that can be answered here has the orange button and
  // Alt+A. A session that waits does nothing else, so a request that arrives later is behind.
  const asking = above
    .flatMap((group) => group.sessions)
    .filter((s) => !!requestId(s))
  const lead = asking
    .filter((s) => answerable[requestId(s)!])
    .sort((a, b) => a.lastActivityMs - b.lastActivityMs)[0]
  const requestOf = (s: UnifiedSession) => {
    const id = requestId(s)
    return id && renderRequest
      ? renderRequest(s, {
          name: sessionNaming(s, t('untitled'), shared, workspaceNames).name,
          at: asking.indexOf(s),
          lead: s === lead,
          onAnswers: (answers) =>
            setAnswerable((was) =>
              !!was[id] === answers ? was : { ...was, [id]: answers },
            ),
        })
      : null
  }
  const heading = (group: WorkGroup) => (
    <p
      className="sticky top-0 z-10 bg-canvas px-3 pt-4 pb-1 text-overline font-medium text-text-3"
      id={`rail-group-${group.id}`}
    >
      {/* THE SPACE IS NOT DECORATION. This paragraph is the group's accessible
          name (`aria-labelledby`), and without it the name is the two run
          together: "Working1". A group with no rows is not drawn, and no
          sentence stands in for it. */}
      {t(`list.group.${group.id}`)}{' '}
      <span className="tabular-nums">{group.sessions.length}</span>
    </p>
  )
  // A REQUEST IS NOT A CHILD OF A LISTBOX: its Deny and Approve are controls with tab stops of
  // their own, right after the row that asks. So a section where sessions can ask is a run of
  // listboxes, each under the section's name, with a request between two of them; the arrow
  // keys walk the rows across all of them, as they do across the sections.
  const askingSection = (group: WorkGroup) => {
    const parts: { key: string; rows: UnifiedSession[]; request: ReactNode }[] =
      []
    for (const s of group.sessions) {
      const request = requestOf(s)
      const last = parts[parts.length - 1]
      if (!request && last && !last.request) last.rows.push(s)
      else
        parts.push({
          // A run of plain rows is known by its place, so the first of them can leave it.
          key: request ? s.key : `rows:${parts.length}`,
          rows: [s],
          request,
        })
    }
    return (
      <div
        key={group.id}
        role="group"
        aria-labelledby={`rail-group-${group.id}`}
      >
        {heading(group)}
        {parts.map(({ key, rows, request }) => (
          <div key={key}>
            <div
              role="listbox"
              aria-labelledby={`rail-group-${group.id}`}
              aria-busy={loading ? true : undefined}
            >
              {rowsOf(rows)}
            </div>
            {request}
          </div>
        ))}
      </div>
    )
  }
  const sections = (list: WorkGroup[]) =>
    list.map((group) => (
      <div
        key={group.id}
        role="group"
        aria-labelledby={`rail-group-${group.id}`}
      >
        {heading(group)}
        {rowsOf(group.sessions)}
      </div>
    ))

  return (
    <>
      {/* Roles, not tags: the ARIA tree a listbox must have is `listbox > group >
        option`, and a group HEADING is a child of its group, never of the listbox.
        Wrapping each section in a presentational <li> put that heading directly under
        the listbox, where it is not an allowed child — a structure axe reads as broken
        and a screen reader reads as a stray line of text.

        ⛔ THE WORKING FOLD'S BUTTON IS NOT A CHILD OF A LISTBOX EITHER (axe,
        aria-required-children: a button under a listbox is unallowed, group or no
        group). It sits where the Working section belongs, between the listbox that holds
        Pinned and Needs you and the one that holds the rest, so the order a person reads
        is kept and each listbox owns options only. One wrapper owns the keys, so the
        arrow keys walk across all of them. With every session folded there is no option
        to own, and no listbox is drawn. */}
      {/* The first read: what loads, and rows where the sessions will be. */}
      {loading && sessions.length === 0 ? <StateBlock state="loading" /> : null}
      {loading || visible.length > 0 ? (
        // eslint-disable-next-line jsx-a11y/no-static-element-interactions -- one wrapper owns the arrow keys for every option; it is not itself a control
        <div
          ref={listRef}
          data-testid="work-rail"
          onKeyDown={onKeyDown}
          className="flex flex-col"
        >
          {/* The column header is drawn for the eye: each cell already says what it is
            (a state word, a time, a price), and a listbox has no column headers to own. */}
          {table ? (
            <div
              data-testid="rail-table-header"
              aria-hidden="true"
              className={cn(
                TABLE_GRID,
                'border-b border-line px-3 pt-2 pb-1.5 text-overline font-medium text-text-3',
              )}
            >
              {TABLE_COLUMNS.map((column) => (
                <span
                  key={column}
                  data-testid="rail-column"
                  className={cn(
                    'truncate',
                    (column === 'cost' || column === 'activity') &&
                      'text-right',
                  )}
                >
                  {t(`list.table.${column}`)}
                </span>
              ))}
            </div>
          ) : null}
          {renderRequest ? (
            above.map(askingSection)
          ) : above.length > 0 ? (
            <div
              role="listbox"
              aria-label={t('rail.label')}
              aria-busy={loading ? true : undefined}
            >
              {sections(above)}
            </div>
          ) : null}
          {fold ? (
            <div>
              <button
                type="button"
                id="rail-group-active"
                aria-expanded={showWorking}
                onClick={() => setWorkingFolded(showWorking)}
                className="sticky top-0 z-10 flex w-full items-center gap-1 bg-canvas px-3 pt-4 pb-1 text-left text-overline font-medium text-text-3 outline-none hover:text-text-2 focus-ring"
              >
                <ChevronDown
                  aria-hidden="true"
                  className={cn(
                    'size-3 transition-transform',
                    !showWorking && '-rotate-90',
                  )}
                />
                {t('list.group.active')}{' '}
                <span className="tabular-nums">{fold.sessions.length}</span>
              </button>
              {showWorking ? (
                <div
                  role="listbox"
                  aria-labelledby="rail-group-active"
                  aria-busy={loading ? true : undefined}
                >
                  <div role="group" aria-labelledby="rail-group-active">
                    {rowsOf(fold.sessions)}
                  </div>
                </div>
              ) : null}
            </div>
          ) : null}
          {below.length > 0 || (loading && above.length === 0 && !fold) ? (
            // A listbox with no option yet is only a valid tree while it says it is busy.
            <div
              role="listbox"
              aria-label={t('rail.label')}
              aria-busy={loading ? true : undefined}
            >
              {sections(below)}
            </div>
          ) : null}
        </div>
      ) : !showFinished && finishedCount(groups) === sessions.length ? (
        // Every session is one that Show finished hides: the list says so where its rows
        // would be, with the way to bring them back. The keyboard lands on the first row.
        <EmptyState
          size="panel"
          data-testid="rail-all-finished"
          title={t('list.allFinished')}
          description={t('list.allFinishedHint')}
          action={
            <Button
              variant="secondary"
              size="sm"
              onClick={() => {
                flushSync(() => setFinishedShown(true))
                rowRefs.current.values().next().value?.focus()
              }}
            >
              {t('list.showFinished')}
            </Button>
          }
        />
      ) : null}
      {/* OUTSIDE the listbox: a listbox owns options, and a button in it would be a
        second kind of child and a second tab stop inside the rail's one. */}
      <FoldToggle
        label={t('list.group.snoozed')}
        count={snoozedCount}
        shown={showSnoozed}
        onToggle={() => setShowSnoozed((shown) => !shown)}
      />
      <FoldToggle
        label={t('list.group.archived')}
        count={archivedCount}
        shown={showArchived}
        onToggle={() => setShowArchived((shown) => !shown)}
      />
    </>
  )
}

/** The toggle under the rail that unfolds one section kept out of the list. */
function FoldToggle({
  label,
  count,
  shown,
  onToggle,
}: {
  label: string
  count: number
  shown: boolean
  onToggle: () => void
}) {
  if (count === 0) return null
  return (
    <button
      type="button"
      aria-expanded={shown}
      onClick={onToggle}
      className="flex items-center gap-1 px-3 pt-4 pb-2 text-left text-overline font-medium text-text-3 outline-none hover:text-text-2 focus-ring"
    >
      <ChevronDown
        aria-hidden="true"
        className={cn('size-3 transition-transform', !shown && '-rotate-90')}
      />
      {label} <span className="tabular-nums">{count}</span>
    </button>
  )
}

export { WORK_GROUPS }
