// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHERE THE PERSON IS, SAID ONCE: the title of the bar and, beside it, the pages of this place.
//
// THE TITLE is the place the left navigation marks (Tools). Where the place has a page of its
// own name (Sessions, People, Operations), the title is the link to it, and the row does not
// draw it a second time; the name is compared as it reads, so a language that tells them apart
// draws both. The page's own heading follows the place only where nothing else in the bar says
// it: a page the row does not hold, a recording under its list, a section of Settings.
//
// THE ROW moves between the other pages (Tools: AI tools, Models, Extensions, Knowledge). The
// members are registry views, named by their own nav labels and gated by the same check as the
// navigation, so the row never offers a page the route guard would refuse. It is drawn as
// links, not tabs: each member is its own page, with its own tabs below its title. At most five
// pages are drawn; the rest of the place sits in one More menu at the row's end, in place order
// (placePages), and More wears the name of the open page while it holds it.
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
import { ShellHeaderSlot } from '@/components/ui/page-actions'
import { useViewAccess } from '@/features/navigation/authorization'
import { SESSION_PARAM } from '@/features/sessions/session-address'
import {
  resolveLocation,
  viewById,
  viewLabel,
} from '@/features/navigation/model'
import {
  currentPlace,
  placeById,
  placePages,
  type ClosedRow,
  type PageLink,
  type Place,
} from '@/features/navigation/places'
import { closedRowLabel, closedRowSite, useBusinessRows } from './business-rows'
import { topBarLabel } from './document-title'
import { frameFor } from './page-frames'
import { pagesThatFit } from './row-fit'
import { cn } from '@/lib/utils'

// A 30 px pill in the quiet ink; the current page is filled and takes the full ink, at the same
// weight, so no pill changes its width as a person moves along the row.
const MEMBER =
  'inline-flex h-7.5 shrink-0 items-center gap-1.5 rounded-ctl px-2.5 text-caption font-medium whitespace-nowrap text-text-3 transition-colors duration-fast hover:bg-hover hover:text-text active:bg-[var(--pressed)] aria-[current=page]:bg-active aria-[current=page]:text-text max-[760px]:min-h-11 focus-ring'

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
      className="size-3.75 shrink-0"
    />
  ) : null
}

/** The place's icon, before its name. A phone's bar has no room for it. */
function PlaceIcon({ place }: { place: Place }) {
  const Icon = place.icon
  return (
    <Icon
      aria-hidden
      className="size-4.5 shrink-0 text-text-3 max-[760px]:hidden"
    />
  )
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
  const rowRef = useRef<HTMLElement>(null)
  const closedRows = useBusinessRows()
  // On a narrow screen the row scrolls: bring the current member into view, moving the
  // row only (never the page). Where the current member fits with the row at its start,
  // the row stays at its start: on a phone it opened scrolled past its first member, cut
  // to «ckpit». The place is measured on screen (getBoundingClientRect), not by offsetLeft,
  // whose parent is the header's, not the row's.
  const place = currentPlace(pathname)
  const name = topBarLabel(t, pathname)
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
  // The page of the place's own name is the title's link, not a member of the row.
  const own = pages.find((m) => t(`items.${m.id}`) === name)
  const inline = pages.filter((m) => !m.more && m !== own)
  const fit = useRowFit(
    rowRef,
    inline.map((m) => m.id),
    closed.length > 0 || pages.some((m) => m.more),
    i18n.language,
  )
  useLayoutEffect(() => {
    const el = rowRef.current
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

  // Settings draws its sections in the left navigation and Overview is one page. With a session
  // open on the work surface the place's pages step aside, and the title leads back to the list.
  const listOnly = work && sessionOpen
  const row =
    place !== null &&
    place !== 'settings' &&
    place !== 'now' &&
    !listOnly &&
    pages.length + closed.length > 0
  const location = resolveLocation(pathname)
  // A deep-link detail (a recording's viewer) reads as its parent's page; a door folded
  // into a member (/provider-profiles into AI tools) reads as its room.
  let currentId = 'settings'
  let said = location.kind === 'home'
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
    // The bar says the page by its place's name or by its member of the row. A detail has a
    // name of its own, which only its heading says.
    said =
      !location.parent &&
      (viewLabel(t, (room ?? view).id) === name ||
        (row && pages.some((m) => m.id === currentId)))
  }
  // The pages drawn inline, as many as fit whole; the rest lead More, in place order.
  const shown = inline.slice(0, fit)
  const more = [...inline.slice(fit), ...pages.filter((m) => m.more)]
  const inMore = more.find((m) => m.id === currentId)
  return (
    <>
      <ShellHeaderSlot
        part="title"
        said={said}
        lead={
          place ? (
            <>
              <PlaceIcon place={placeById(place)} />
              {own ? (
                <Link
                  to={own.path as never}
                  search={own.search as never}
                  activeOptions={{ exact: true }}
                  // Not while a session is open on the list, nor over a section of Settings.
                  aria-current={
                    said && !listOnly && own.id === currentId
                      ? 'page'
                      : undefined
                  }
                  data-place-name=""
                  data-member={own.id}
                  className="min-w-0 truncate rounded-sm py-1 text-text-2 transition-colors duration-fast hover:text-text aria-[current=page]:text-text max-[760px]:py-2.75 focus-ring"
                >
                  {name}
                </Link>
              ) : (
                <span
                  data-place-name=""
                  className={cn('min-w-0 truncate', !said && 'text-text-2')}
                >
                  {name}
                </span>
              )}
            </>
          ) : undefined
        }
      />
      {row ? (
        <nav
          ref={rowRef}
          aria-label={name}
          data-slot="destination-sections"
          // On a phone the row is the header's second line, full width (concept section 8):
          // squeezed beside the controls it ran under the search button. Its 4 px hold the
          // focus ring inside the scroller, and never less than More fits beside the title.
          // `relative` holds More's hidden words. They are placed absolutely, and the row clips
          // only what is placed inside it: on a phone they made the whole page wider than the
          // screen. It is not on the button, which would then be painted over the focus ring of
          // the page beside it.
          className="relative -m-1 flex min-w-21 flex-1 gap-0.5 overflow-x-auto p-1 [scrollbar-width:none] max-[760px]:order-last max-[760px]:basis-full max-[760px]:pb-2"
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
                // The open page is inside: the button is its member of the row.
                data-current={inMore ? '' : undefined}
                className={`${MEMBER} data-[current]:bg-active data-[current]:text-text data-[state=open]:bg-hover`}
              >
                {inMore ? (
                  <>
                    <PageIcon page={inMore} />
                    {t(`items.${inMore.id}`)}
                    <span className="sr-only">, {t('shell.more')}</span>
                  </>
                ) : (
                  t('shell.more')
                )}
                <ChevronDown aria-hidden="true" className="size-3.5" />
              </button>
            </PagesMenu>
          ) : null}
        </nav>
      ) : null}
    </>
  )
}
