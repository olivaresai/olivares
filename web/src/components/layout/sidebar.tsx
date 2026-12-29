// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// One navigation column: Overview, work, governance, administration, and Settings.
// Settings replaces the places with its sections; a phone uses the same navigation in a drawer.
import { Link, useRouterState } from '@tanstack/react-router'
import {
  ArrowLeft,
  House,
  MessageSquare,
  MoreHorizontal,
  Plus,
  Search,
  Wrench,
  PanelLeftClose,
  PanelLeftOpen,
  X,
} from 'lucide-react'
import { useRef, type ReactNode, type Ref, type RefObject } from 'react'
import { SettingsSectionNavigation } from './settings-section-navigation'
import { Kbd } from '@/components/ui/kbd'
import { chordHint } from '@/lib/keybindings/model'
import { useCommandKeys } from '@/lib/keybindings/effective'
import { focusPage } from './use-route-focus'
import { useMinWidth } from '@/lib/hooks/use-min-width'
import { UserMenu } from './user-menu'
import { useCommandStore } from '@/stores/command'
import { useNewSession } from './new-session'
import { useTranslation } from 'react-i18next'
import { CountBadge } from '@/components/ui/count-badge'
import { useDecisionOnPage } from '@/components/ui/page-actions'
import { Sheet, SheetContent, SheetTitle } from '@/components/ui/sheet'
import {
  pendingCount,
  useDecides,
  usePendingApprovals,
} from '@/features/governance/use-pending-approvals'
import { useViewAccess } from '@/features/navigation/authorization'
import {
  SessionStatusMark,
  useStatusWord,
} from '@/features/sessions/session-status'
import { modelName } from '@/features/agentops/model-name'
import { ToolMark } from '@/features/agentops/tool-mark'
import { toolName } from '@/lib/api/sessions/engine-tools'
import {
  currentPlace,
  settingsPlace,
  sidebarPlaces,
  sidebarSections,
  type PlaceId,
  type SidebarPlace,
} from '@/features/navigation/places'
import { cn } from '@/lib/utils'
import { usePreferencesStore } from '@/stores/preferences'
import { BrandMark, ConsoleBrand, Wordmark } from './brand'
import { NAV_FOLDED, NAV_ICON, NAV_ROW, NavGroup } from './nav-row'
import { ScopeSwitcher } from './scope-switcher'
import { type RailRow } from './session-rail-model'
import { useSessionRail, type SessionRailData } from './use-session-rail'

const ICON_BUTTON = cn(
  'inline-grid size-8 shrink-0 place-items-center rounded-ctl text-text-2 hover:bg-hover hover:text-text active:bg-[var(--pressed)]',
  'max-[760px]:size-11',
)

interface PlaceCount {
  count: number | string
  /** What a screen reader hears after the place's name, the number in it. */
  words: string
}

/** What waits for the person in each place, in amber; where nothing waits, nothing is drawn.
 * Sessions: their own sessions that need them, the status bar's "N need you" from the same
 * read, so the two never say two numbers. Rules: the requests waiting for this person's
 * decision. */
function usePlaceCounts(
  needsYou: number,
): Partial<Record<PlaceId, PlaceCount>> {
  const { t } = useTranslation('nav')
  const decides = useDecides()
  const pending = usePendingApprovals().query.data
  const mine = pending?.items.filter(decides) ?? []
  const rules =
    mine.length > 0
      ? pendingCount({ items: mine, has_more: pending?.has_more })
      : undefined
  return {
    ...(needsYou
      ? {
          sessions: {
            count: needsYou,
            words: t('shell.status.needYou', { count: needsYou }),
          },
        }
      : {}),
    ...(rules ? { rules: { count: rules, words: rules } } : {}),
  }
}

function PlaceLink({
  place,
  current,
  count,
  folded,
  onNavigate,
}: {
  place: SidebarPlace
  current: boolean
  count?: PlaceCount
  folded: boolean
  onNavigate?: () => void
}) {
  const { t } = useTranslation('nav')
  const Icon = place.icon
  const label = t(`places.${place.id}`)
  return (
    <Link
      to={place.path as never}
      search={place.search as never}
      // The router marks a link current on its own whenever its path is a prefix of the
      // address (Now on every page, Settings under License). Exact: only on its own address,
      // which is always the place marked here.
      activeOptions={{ exact: true }}
      aria-current={current ? 'page' : undefined}
      title={folded ? label : undefined}
      onClick={onNavigate}
      data-place={place.id}
      className={cn(NAV_ROW, NAV_ICON, folded && NAV_FOLDED)}
    >
      <Icon aria-hidden />
      <span className={cn('min-w-0 flex-1 break-words', folded && 'sr-only')}>
        {label}
      </span>
      {count ? (
        <>
          <CountBadge
            aria-hidden
            count={count.count}
            attention
            compact={folded}
            className={cn(folded && 'absolute top-px -right-[3px]')}
          />
          <span className="sr-only">, {count.words}</span>
        </>
      ) : null}
    </Link>
  )
}

/** The rows the sidebar draws under Sessions, at most. */
const SESSION_ROWS = 5
/** The groups of the rail whose sessions count as open (openSessions). */
const OPEN_GROUPS = new Set(['needsYou', 'working', 'earlier'])

/** The person's open sessions: the ones that need them first, then the working ones, then the
 * ones whose turn ended, the latest first. They are the rail's rows, so this list, the palette
 * and the status bar agree. What ended, and what the person marked done, is the list's; a
 * handoff is Now's, and a snoozed or archived session stays out until the person brings it back.
 * `more` is how many of the `open` ones have no row here.
 *
 * The session open on the work surface keeps its row whatever it is doing: otherwise a row
 * that ended, or fell past the fifth, left the list and every place under it jumped. */
function sidebarSessions(
  groups: SessionRailData['groups'],
  open: number,
  isOpen: (row: RailRow) => boolean,
): { rows: RailRow[]; more: number } {
  const sessions = (g: SessionRailData['groups'][number]) =>
    g.rows.filter((row) => row.kind === 'session')
  const alive = groups
    .filter((g) => OPEN_GROUPS.has(g.id))
    .flatMap(sessions)
    .filter((row) => row.state !== 'ended')
  const listed = alive.filter((row) => !row.markedDone)
  let rows = listed.slice(0, SESSION_ROWS)
  if (!rows.some(isOpen)) {
    const current = groups.flatMap(sessions).find(isOpen)
    if (current) rows = [...rows.slice(0, SESSION_ROWS - 1), current]
  }
  return { rows, more: open - rows.filter((row) => alive.includes(row)).length }
}

/** How long a row has run, in the rail's own words: minutes, then hours, then days. */
function railAge(
  minutes: number,
  t: (key: string, o: { count: number }) => string,
) {
  if (minutes < 60) return t('shell.rail.minutes', { count: minutes })
  if (minutes < 60 * 24)
    return t('shell.rail.hours', { count: Math.floor(minutes / 60) })
  return t('shell.rail.days', { count: Math.floor(minutes / 1440) })
}

function SessionLink({
  row,
  current,
  onNavigate,
}: {
  row: RailRow
  /** The row's own address is the page: the session open on the work surface. */
  current: boolean
  onNavigate?: () => void
}) {
  const { t } = useTranslation('nav')
  const word = useStatusWord()
  const title = row.title ?? `${t('shell.rail.session')} ${row.reference}`
  // The hover says the session whole, then its tool and model: the row's mark draws the tool.
  const identity = [
    row.driver ? toolName(row.driver) : null,
    row.model ? modelName(row.model) : null,
  ]
    .filter(Boolean)
    .join(' · ')
  return (
    <Link
      to={row.to as never}
      search={row.search as never}
      activeOptions={{ exact: true, includeSearch: true }}
      aria-current={current ? 'page' : undefined}
      onClick={onNavigate}
      // The mark stands under the place's icon and the name under the place's name.
      className={cn(
        NAV_ROW,
        'min-h-[30px] gap-[7px] py-1 pl-2 text-caption font-normal',
      )}
    >
      {/* THE TOOL'S MARK, WHOLE: which tool runs each session, at a glance. */}
      <ToolMark driver={row.driver ?? null} />
      {/* A long name is cut at the rail's edge and whole on hover. */}
      <span
        className="min-w-0 flex-1 truncate"
        title={identity ? `${title}\n${identity}` : title}
      >
        {title}
      </span>
      <span className="sr-only">
        {identity ? `, ${identity}` : ''}, {word(row.status)}
      </span>
      {/* A session at work says how long it has run; any other, its state by its shape, and
          the amber hand is the only one that asks for the person. */}
      {row.status === 'working' ? (
        <span
          data-slot="session-age"
          className="shrink-0 text-metadata text-text-3 tabular-nums"
        >
          {railAge(row.minutes, t)}
        </span>
      ) : (
        <SessionStatusMark status={row.status} decorative />
      )}
    </Link>
  )
}

/** The navigation itself: brand, scope, the places and Settings. The column and the drawer
 * both render it, so the two cannot disagree about which places exist or which is current. */
function SidebarBody({
  folded = false,
  control,
  onNavigate,
  onSearchSettings,
}: {
  folded?: boolean
  /** The fold button in the column, the close button in the drawer; none on the fixed rail. */
  control?: ReactNode
  onNavigate?: () => void
  /** Folded in Settings: opens the column on the settings search; none on the fixed rail. */
  onSearchSettings?: () => void
}) {
  const { t } = useTranslation(['nav', 'common'])
  const { listed } = useViewAccess()
  // The palette's keys as the person has them (Settings › Keyboard), not the table's.
  const paletteKeys = useCommandKeys('palette.open')
  const rail = useSessionRail()
  const counts = usePlaceCounts(rail.sessionCounts.needsYou)
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  const search = useRouterState({
    select: (s) => s.location.search as Record<string, unknown>,
  })
  const here = currentPlace(pathname)
  const places = sidebarPlaces(listed)
  const settings = here === 'settings'
  const isOpen = (row: RailRow) =>
    pathname === row.to &&
    Object.entries(row.search).every(([k, v]) => String(search[k] ?? '') === v)
  const open = rail.sessionCounts.open
  const sessions = sidebarSessions(rail.groups, open, isOpen)
  const list = (items: SidebarPlace[]) => (
    <ul className="flex flex-col gap-0.5">
      {items.map((place) => (
        <li key={place.id}>
          <PlaceLink
            place={place}
            current={here === place.id}
            count={counts[place.id]}
            folded={folded}
            onNavigate={onNavigate}
          />
          {place.id === 'sessions' && !folded && sessions.rows.length > 0 ? (
            <ul className="mt-px mb-1.5 flex flex-col">
              {sessions.rows.map((row) => (
                <li key={row.key}>
                  <SessionLink
                    row={row}
                    current={isOpen(row)}
                    onNavigate={onNavigate}
                  />
                </li>
              ))}
              {sessions.more > 0 ? (
                <li>
                  <Link
                    to={'/sessions' as never}
                    onClick={onNavigate}
                    className="flex h-[26px] items-center rounded-ctl pr-[9px] pl-[35px] text-caption text-text-3 hover:text-text max-[760px]:h-11 focus-ring"
                  >
                    {t('nav:shell.rail.more', { count: sessions.more })}
                    <span className="sr-only">
                      , {t('nav:shell.rail.seeAll', { count: open })}
                    </span>
                  </Link>
                </li>
              ) : null}
            </ul>
          ) : null}
        </li>
      ))}
    </ul>
  )
  return (
    <div className="flex h-full min-h-0 flex-col">
      {/* The head: the mark and the traced name (never live text), the fold at the end.
          Folded, the rail opens with the mark alone and the unfold button under it. */}
      <div
        data-slot="sidebar-head"
        className={cn(
          'mt-2.5 flex h-9 shrink-0 items-center gap-2 pr-2 pl-4',
          folded && 'justify-center px-0',
        )}
      >
        {folded ? (
          <ConsoleBrand place="mark" className="size-[26px] shrink-0">
            <BrandMark className="size-[26px] shrink-0 text-text" />
          </ConsoleBrand>
        ) : (
          <>
            <ConsoleBrand place="navigation" className="min-w-0 flex-1">
              <Wordmark
                className="min-w-0 flex-1 gap-2 text-text"
                markClassName="size-6 shrink-0"
              />
            </ConsoleBrand>
            {control}
          </>
        )}
      </div>
      {folded && control ? (
        <div className="mb-1 flex shrink-0 justify-center">{control}</div>
      ) : null}

      {/* The organization and workspace this navigation works in, one control; the
          slot hides when there is nothing to choose (scope-switcher.tsx). Settings has
          its own list and search, so neither the scope nor the palette is drawn there. */}
      {!folded && !settings && (
        <div
          data-slot="sidebar-scope"
          className="mt-1 mr-2 ml-2.5 flex shrink-0 empty:hidden"
        >
          <ScopeSwitcher />
        </div>
      )}

      {!settings && (
        <button
          type="button"
          onClick={() => useCommandStore.getState().setOpen(true)}
          // The name starts with what the button shows (WCAG 2.5.3), then the name it had.
          aria-label={`${t('nav:shell.searchGo')}, ${t('nav:shell.searchCommands')}`}
          // Keep the command name available on hover in either navigation mode.
          title={t('nav:shell.searchCommands')}
          className={cn(
            '@container/search mt-0.5 mr-2 mb-2 ml-2.5 flex h-[34px] shrink-0 items-center gap-1.5 rounded-ctl border border-line bg-hover px-1.5 text-body text-text-3',
            'hover:bg-active hover:text-text active:bg-[var(--pressed)]',
            folded && 'mx-auto size-10 justify-center px-0',
          )}
        >
          <Search aria-hidden className="size-3.75 shrink-0" />
          {!folded && (
            <>
              <span className="min-w-0 flex-1 truncate text-left">
                {t('nav:shell.searchGo')}
              </span>
              {/* Drawn, not text, as in the top bar (WCAG 2.5.3). The column is as wide at
                  every text size: with a larger one the words take the key's room. */}
              {paletteKeys ? (
                <Kbd
                  aria-hidden
                  data-keys={chordHint(paletteKeys)}
                  className="before:content-[attr(data-keys)] @max-[13rem]/search:hidden"
                />
              ) : null}
            </>
          )}
        </button>
      )}
      {settings ? (
        <>
          <Link
            to={'/now' as never}
            className={cn(
              NAV_ROW,
              NAV_ICON,
              'mt-1 mr-2 ml-2.5 text-text',
              folded && NAV_FOLDED,
            )}
            onClick={onNavigate}
          >
            <ArrowLeft aria-hidden />
            <span className={folded ? 'sr-only' : undefined}>
              {t('nav:places.settings')}
            </span>
          </Link>
          <SettingsSectionNavigation
            folded={folded}
            onNavigate={onNavigate}
            onSearch={onSearchSettings}
          />
        </>
      ) : (
        // THE PLACES SCROLL ABOVE SETTINGS, never sliced by it: a list taller than the window
        // fades out over its last 1.5rem, which its own end leaves empty, so the item it cuts
        // reads as more below and the last one, scrolled to, stands whole above Settings. A
        // place reached by keyboard scrolls clear of the fade.
        <div
          data-slot="sidebar-places"
          className="flex min-h-0 flex-1 scroll-pt-2 scroll-pb-6 flex-col gap-0.5 overflow-y-auto pt-1 pr-2 pb-6 pl-2.5 [mask-image:linear-gradient(to_bottom,#000_calc(100%-1.5rem),transparent)]"
        >
          {sidebarSections(places).map(({ group, places: items }, i, all) =>
            group ? (
              <section key={group}>
                <NavGroup folded={folded}>{t(`nav:groups.${group}`)}</NavGroup>
                {list(items)}
              </section>
            ) : (
              // The places of no group are one run after the last group, not a block each.
              <div
                key={items[0].id}
                className={cn(all[i - 1]?.group && 'mt-3.5')}
              >
                {list(items)}
              </div>
            ),
          )}
        </div>
      )}
      <div className="mr-2 mb-2 ml-2.5 flex shrink-0 flex-col gap-0.5 border-t border-line pt-1.5">
        {!settings && (
          <PlaceLink
            place={settingsPlace()}
            current={false}
            folded={folded}
            onNavigate={onNavigate}
          />
        )}
        <UserMenu expanded={!folded} />
      </div>
    </div>
  )
}

/** The column, from 761 px: 248 px, folding to its 60 px icons and back; the rail up to 960 px. */
export function Sidebar() {
  const { t } = useTranslation(['nav', 'common'])
  const chosen = usePreferencesStore((s) => s.navCollapsed)
  const setFolded = usePreferencesStore((s) => s.setNavCollapsed)
  // From 961 px the places are named on every page and folding to icons is the person's own
  // choice; from 761 to 960 px only the rail fits.
  const column = useMinWidth(761)
  const roomy = useMinWidth(961)
  const railOnly = column && !roomy
  const folded = chosen === true || railOnly
  const label = t(folded ? 'nav:shell.expand' : 'nav:shell.collapse')
  // The keys that fold it, as the person has them, beside the name on hover.
  const foldKeys = chordHint(useCommandKeys('shell.sidebar'))
  return (
    <nav
      aria-label={t('common:a11y.mainNavigation')}
      data-slot="sidebar"
      data-folded={folded ? 'true' : undefined}
      className={cn(
        'flex min-h-0 shrink-0 flex-col bg-frame max-[760px]:hidden print:hidden',
        folded ? 'w-[60px]' : 'w-[248px]',
      )}
    >
      <SidebarBody
        folded={folded}
        onSearchSettings={
          railOnly
            ? undefined
            : () => {
                setFolded(false)
                // The field mounts with the open column; focus it on the next frame.
                requestAnimationFrame(() =>
                  document.getElementById('settings-search')?.focus(),
                )
              }
        }
        control={
          railOnly ? undefined : (
            <button
              type="button"
              onClick={() => setFolded(!folded)}
              aria-label={label}
              aria-expanded={!folded}
              title={foldKeys ? `${label} (${foldKeys})` : label}
              className={ICON_BUTTON}
            >
              {folded ? (
                <PanelLeftOpen aria-hidden className="size-4" />
              ) : (
                <PanelLeftClose aria-hidden className="size-4" />
              )}
            </button>
          )
        }
      />
    </nav>
  )
}

/** Below 761 px: the same navigation as a drawer from the left. Choosing a place closes it;
 * the dialog primitive contains focus, and closing returns it to `returnFocus` (the phone
 * bar's More): the drawer has no trigger of its own for the primitive to refocus. */
export function NavigationDrawer({
  open,
  onOpenChange,
  returnFocus,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  returnFocus?: RefObject<HTMLElement | null>
}) {
  const { t } = useTranslation(['nav', 'common'])
  // Choosing a place sends focus to the page (use-route-focus.ts); closing without
  // choosing one gives it back to the bar's More.
  const chose = useRef(false)
  const close = () => onOpenChange(false)
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="left"
        hideClose
        aria-describedby={undefined}
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          const toPage = chose.current
          chose.current = false
          if (toPage) focusPage()
          else returnFocus?.current?.focus()
        }}
        className="w-72 max-w-[88vw] gap-0 bg-frame p-0"
      >
        <SheetTitle className="sr-only">
          {t('common:a11y.mainNavigation')}
        </SheetTitle>
        <nav
          aria-label={t('common:a11y.mainNavigation')}
          data-slot="navigation-drawer"
          className="h-full"
        >
          <SidebarBody
            onNavigate={() => {
              chose.current = true
              close()
            }}
            control={
              <button
                type="button"
                onClick={close}
                aria-label={t('nav:shell.closeNavigation')}
                title={t('nav:shell.closeNavigation')}
                className={ICON_BUTTON}
              >
                <X aria-hidden className="size-4" />
              </button>
            }
          />
        </nav>
      </SheetContent>
    </Sheet>
  )
}

/** A place in the phone bar: icon over a 12 px label, a 44 px target, the current place
 * bold and in full ink as well as marked for assistive technology. */
const PHONE_ITEM =
  'flex min-h-11 min-w-0 flex-col items-center justify-center gap-1 rounded-ctl text-metadata font-medium text-text-3 hover:text-text active:bg-[var(--pressed)] aria-[current=page]:font-bold aria-[current=page]:text-text [&_svg]:size-5 focus-ring'

/** Its label, on one line in every language: a long one takes the room at its sides. */
const PHONE_LABEL = '-mx-1.5 max-w-[calc(100%+0.75rem)] truncate'

/** Below 761 px: five columns on the frame. Overview, Sessions, a new session, Tools, and
 * More, which opens the navigation drawer. Overview and Tools have the longest names in most
 * languages, so theirs are wider, and the new-session button stays in the middle. A place the
 * person may not open keeps its column empty. */
export function PhoneNavigation({
  onMore,
  moreRef,
}: {
  onMore: () => void
  moreRef?: Ref<HTMLButtonElement>
}) {
  const { t } = useTranslation('nav')
  const { listed } = useViewAccess()
  const places = sidebarPlaces(listed)
  const newSession = useNewSession()
  const decision = useDecisionOnPage()
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  const here = currentPlace(pathname)
  const link = (id: 'now' | 'sessions' | 'tools', Icon: typeof House) => {
    const place = places.find((p) => p.id === id)
    return place ? (
      <Link
        to={place.path as never}
        search={place.search as never}
        activeOptions={{ exact: true }}
        aria-current={here === id ? 'page' : undefined}
        className={PHONE_ITEM}
      >
        <Icon aria-hidden />
        <span className={PHONE_LABEL}>{t(`places.${id}`)}</span>
      </Link>
    ) : (
      <span aria-hidden />
    )
  }
  return (
    <nav
      aria-label={t('common:a11y.mainNavigation')}
      data-slot="phone-navigation"
      className="fixed inset-x-0 bottom-0 z-20 grid h-14 grid-cols-[1.25fr_1fr_2.75rem_1.25fr_1fr] items-center border-t border-line bg-frame px-1.5 min-[761px]:hidden print:hidden"
    >
      {link('now', House)}
      {link('sessions', MessageSquare)}
      <button
        type="button"
        onClick={newSession}
        aria-label={t('shell.keys.command.session.new')}
        // The orange button of the phone, unless a request waits on the page for the person's
        // decision: its Approve is then the orange one (new-session-button.tsx says the same).
        className={cn(
          'mx-auto grid size-11 place-items-center rounded-tile',
          decision
            ? 'border border-line-strong bg-tile text-text'
            : 'bg-accent text-on-accent',
        )}
      >
        <Plus aria-hidden className="size-5" />
      </button>
      {link('tools', Wrench)}
      <button
        ref={moreRef}
        type="button"
        onClick={onMore}
        className={PHONE_ITEM}
      >
        <MoreHorizontal aria-hidden />
        <span className={PHONE_LABEL}>{t('shell.more')}</span>
      </button>
    </nav>
  )
}
