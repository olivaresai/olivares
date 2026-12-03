// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE PAGES OF THIS PLACE: one row above the page that moves between the pages of the place
// the left navigation marks (Tools: AI tools, Models, Extensions, Knowledge). Under Settings
// the row is led by Settings. The members are registry views, named by their own nav labels
// and gated by the same check as the navigation, so the row never offers a page the route
// guard would refuse. It is drawn as links, not tabs: each member is its own page, with its
// own tabs below its title. At most five pages are drawn; the rest of the place sits in one
// More menu at the row's end, in place order (placePages).
//
// On a work-frame page (Sessions, Files) the surface reaches the status bar, so what a higher
// edition adds to the place is not a strip under it (business-rows.tsx): for a system
// administrator it ends this More menu, one item per closed row, its name then the edition.
// While a session is open there, the row is not drawn: the thread owns the bar.
//
// A row that does not fit the bar beside the page's own actions moves its last pages into
// More, in place order, so no page is ever cut to a glyph at the row's end (at 1440 px,
// Configured resources' actions left Templates one letter). On a phone the row is the bar's
// second line and scrolls instead.
import { Link, useRouterState } from '@tanstack/react-router'
import { Check, ChevronDown } from 'lucide-react'
import {
  useLayoutEffect,
  useRef,
  useState,
  type ReactElement,
  type RefObject,
} from 'react'
import { useTranslation } from 'react-i18next'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { EditionTag } from '@/components/ui/edition-note'
import { useViewAccess } from '@/features/navigation/authorization'
import { SESSION_PARAM } from '@/features/sessions/session-address'
import { resolveLocation, viewById } from '@/features/navigation/model'
import {
  currentPlace,
  placePages,
  type ClosedRow,
  type PageLink,
} from '@/features/navigation/places'
import { closedRowLabel, closedRowSite, useBusinessRows } from './business-rows'
import { frameFor } from './page-frames'
import { pagesThatFit } from './row-fit'

// A 32 px pill; the current page is bold as well as filled (the fill is light on purpose),
// pressing paints the pressed layer, and the focus ring sits inside the pill.
const MEMBER =
  'inline-flex h-8 shrink-0 items-center gap-1.5 rounded-ctl px-2.5 text-[13.5px] font-medium whitespace-nowrap text-text-2 transition-colors duration-fast hover:bg-hover hover:text-text active:bg-[var(--pressed)] aria-[current=page]:bg-active aria-[current=page]:font-bold aria-[current=page]:text-text max-[760px]:min-h-11 focus-ring'

/**
 * Pages of a place behind one native menu button: the row's More. The menu (Radix) opens with
 * Enter or Space, moves with the arrows and closes with Escape, back on its button. The
 * current page is marked and checked. The closed rows of a work-frame place follow its pages,
 * past a separator: each a link named by its pages and the edition that holds them.
 */
export function PagesMenu({
  pages,
  currentId,
  closed = [],
  children,
}: {
  pages: readonly PageLink[]
  currentId: string
  /** What a higher edition adds to the place, after its pages (useBusinessRows). */
  closed?: readonly ClosedRow[]
  /** The button that opens the menu. */
  children: ReactElement
}) {
  const { t, i18n } = useTranslation(['nav', 'common', 'settings'])
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>{children}</DropdownMenuTrigger>
      <DropdownMenuContent align="start">
        {pages.map((p) => (
          <DropdownMenuItem key={p.id} asChild>
            <Link
              to={p.path as never}
              activeOptions={{ exact: true }}
              aria-current={p.id === currentId ? 'page' : undefined}
              data-member={p.id}
              className="aria-[current=page]:font-medium aria-[current=page]:text-text"
            >
              {t(`items.${p.id}`)}
              {p.id === currentId ? (
                <Check aria-hidden="true" className="ml-auto" />
              ) : null}
            </Link>
          </DropdownMenuItem>
        ))}
        {pages.length > 0 && closed.length > 0 ? (
          <DropdownMenuSeparator />
        ) : null}
        {closed.map((row) => {
          const label = closedRowLabel(t, i18n.language, row)
          const edition = (
            <EditionTag edition={row.minEdition} className="ml-auto" />
          )
          return (
            <DropdownMenuItem key={row.id} asChild>
              {row.path ? (
                <Link to={row.path as never} data-closed={row.id}>
                  {label} {edition}
                </Link>
              ) : (
                <a
                  href={closedRowSite(row)}
                  target="_blank"
                  rel="noopener noreferrer"
                  data-closed={row.id}
                >
                  {label} {edition}
                </a>
              )}
            </DropdownMenuItem>
          )
        })}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** The page's own icon (its view's, as the navigation draws it), beside its name. */
function PageIcon({ page }: { page: PageLink }) {
  const location = resolveLocation(page.path)
  const Icon =
    viewById(page.id)?.icon ??
    (location.kind === 'view' ? location.view.icon : undefined)
  return Icon ? (
    <Icon
      aria-hidden="true"
      data-slot="page-icon"
      className="size-4 shrink-0 opacity-80"
    />
  ) : null
}

/** Below this width the row is the bar's second line and scrolls (concept section 8). */
const PHONE = '(max-width: 760px)'
/** The More pill's width before it was ever drawn: «More» and its chevron. */
const MORE_PX = 76

/** How many of `ids` the row draws inline, measured on screen: every page is drawn and
 * measured once (and again when the pages or their words change), then the row follows its
 * own width. On a phone, and where nothing can be measured, every page stays inline. */
function useRowFit(
  row: RefObject<HTMLElement | null>,
  ids: readonly string[],
  moreDrawn: boolean,
  wordsKey: string,
): number {
  const [fit, setFit] = useState(Infinity)
  const widths = useRef(new Map<string, number>())
  const moreWidth = useRef(0)
  const measuredFor = useRef('')
  const key = `${ids.join(' ')}\n${wordsKey}`
  useLayoutEffect(() => {
    const el = row.current
    if (!el) return
    if (measuredFor.current !== key) {
      // New pages, or new words: every page is measured afresh.
      measuredFor.current = key
      widths.current.clear()
    }
    const order = key.split('\n')[0].split(' ').filter(Boolean)
    const measure = () => {
      for (const member of el.querySelectorAll<HTMLElement>(
        ':scope > [data-member]',
      ))
        if (member.offsetWidth)
          widths.current.set(member.dataset.member!, member.offsetWidth)
      const pill = el.querySelector<HTMLElement>(':scope > [data-row-more]')
      if (pill?.offsetWidth) moreWidth.current = pill.offsetWidth
      const known = order.map((id) => widths.current.get(id))
      // A page never measured (drawn under More since) is drawn inline once to be measured.
      if (
        window.matchMedia?.(PHONE)?.matches === true ||
        known.some((w) => w === undefined)
      ) {
        setFit(Infinity)
        return
      }
      const style = getComputedStyle(el)
      const room =
        el.clientWidth -
        (parseFloat(style.paddingLeft) || 0) -
        (parseFloat(style.paddingRight) || 0)
      const next = pagesThatFit(
        known as number[],
        room,
        moreWidth.current || MORE_PX,
        parseFloat(style.columnGap) || 0,
        moreDrawn,
      )
      setFit(next >= order.length ? Infinity : next)
    }
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(measure)
    observer.observe(el)
    return () => observer.disconnect()
  }, [row, key, moreDrawn, fit])
  return fit
}

export function DestinationSections() {
  const { t, i18n } = useTranslation('nav')
  const { listed } = useViewAccess()
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  // `?tab=` under this row's own name, as the address holds it: a string or nothing.
  const pageTab = useRouterState({
    select: (s) => new URLSearchParams(s.location.searchStr).get('tab'),
  })
  // Whether the address names a session: on a work surface its thread then owns the bar.
  const sessionOpen = useRouterState({
    select: (s) =>
      Boolean(new URLSearchParams(s.location.searchStr).get(SESSION_PARAM)),
  })
  const row = useRef<HTMLElement>(null)
  const closedRows = useBusinessRows()
  // On a narrow screen the row scrolls: bring the current member into view, moving the
  // row only (never the page). Where the current member fits with the row at its start,
  // the row stays at its start: on a phone it opened scrolled past its first member, cut
  // to «ckpit». The place is measured on screen (getBoundingClientRect), not by offsetLeft,
  // whose parent is the header's, not the row's.
  const place = currentPlace(pathname)
  // The row is measured again when its members change (the views a person may open arrive
  // after the first paint), not only when the address does.
  const members = place ? placePages(place, listed) : []
  const memberKey = members.map((m) => m.id).join(' ')
  const work = frameFor(pathname) === 'work'
  // A work-frame page's closed rows end its More (a document page draws them after its content).
  const closed = work ? closedRows : []
  // One permitted member is just the page: no row to move between, and More only for the
  // closed rows.
  const pages = members.length < 2 ? [] : members
  const inline = pages.filter((m) => !m.more)
  const fit = useRowFit(
    row,
    inline.map((m) => m.id),
    inline.length < pages.length || closed.length > 0,
    i18n.language,
  )
  useLayoutEffect(() => {
    const el = row.current
    const current = el?.querySelector<HTMLElement>(
      '[aria-current="page"], [data-current]',
    )
    if (!el || !current) return
    const box = el.getBoundingClientRect()
    const at = current.getBoundingClientRect()
    // Where the member starts and ends in the row's content, whatever its scroll.
    const start = at.left - box.left + el.scrollLeft
    const end = start + at.width
    if (end + 8 <= el.clientWidth) el.scrollLeft = 0
    else if (start < el.scrollLeft || end > el.scrollLeft + el.clientWidth)
      el.scrollLeft = Math.max(0, start - 8)
  }, [pathname, memberKey, fit])

  if (!place || place === 'settings' || place === 'now') return null
  // A session open on the work surface: the thread owns the bar, and the place's pages step
  // aside (its head takes the bar, an internal design note (not shipped)). The list keeps them.
  if (work && sessionOpen) return null
  if (pages.length === 0 && closed.length === 0) return null
  const location = resolveLocation(pathname)
  // A deep-link detail (a recording's viewer) reads as its parent's page; a door folded
  // into a member (/provider-profiles into AI tools) reads as its room.
  let currentId = 'settings'
  if (location.kind === 'view') {
    const view = location.parent ?? location.view
    const room = view.doorTo ? viewById(view.doorTo) : undefined
    currentId =
      room && members.some((m) => m.id === room.id) ? room.id : view.id
    // A section that is a page of the row (Rules: Approvals) is current at its own tab and
    // at the bare address, which opens on it.
    const section = members.find(
      (m) => m.path === view.path && m.id !== view.id,
    )
    if (section && (pageTab === null || pageTab === section.search?.tab))
      currentId = section.id
  }
  // The pages drawn inline, as many as fit whole; the rest lead More, in place order.
  const shown = inline.slice(0, fit)
  const more = [...inline.slice(fit), ...pages.filter((m) => m.more)]
  return (
    <nav
      ref={row}
      aria-label={t(`places.${place}`)}
      data-slot="destination-sections"
      // On a phone the row is the header's second line, full width (concept section 8):
      // squeezed beside the controls it ran under the search button.
      className="-my-1 flex min-w-0 flex-1 gap-0.5 overflow-x-auto px-1 py-1 [scrollbar-width:none] max-[760px]:order-last max-[760px]:basis-full max-[760px]:pb-2"
    >
      {shown.map((m) => (
        <Link
          key={m.id}
          to={m.path as never}
          search={m.search as never}
          // One current member, the page itself: the router would also mark every
          // member whose path is a prefix of this one (/communications under its inbox).
          activeOptions={{ exact: true }}
          aria-current={m.id === currentId ? 'page' : undefined}
          data-member={m.id}
          className={MEMBER}
        >
          <PageIcon page={m} />
          {t(`items.${m.id}`)}
        </Link>
      ))}
      {more.length > 0 || closed.length > 0 ? (
        <PagesMenu pages={more} currentId={currentId} closed={closed}>
          <button
            type="button"
            // Measured with the pages it follows (useRowFit).
            data-row-more=""
            // The current page is inside: the button wears the current member's look.
            data-current={more.some((m) => m.id === currentId) ? '' : undefined}
            className={`${MEMBER} gap-1 data-[current]:bg-active data-[current]:font-bold data-[current]:text-text data-[state=open]:bg-hover`}
          >
            {t('shell.more')}
            <ChevronDown aria-hidden="true" className="size-3.5" />
          </button>
        </PagesMenu>
      ) : null}
    </nav>
  )
}
