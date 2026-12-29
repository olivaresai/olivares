// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  createContext,
  useCallback,
  useContext,
  useLayoutEffect,
  useState,
  type ReactNode,
  type Ref,
} from 'react'
import { createPortal } from 'react-dom'
import { cn } from '@/lib/utils'

/**
 * PagePrimaryAction / PageSecondaryActions — the controls of a TABBED screen, declared
 * inside the tab that owns them and rendered in the page header's own slots.
 *
 * ⛔ WHY A SLOT AND NOT A PROP. `PageHeader.primaryAction` is the right shape for a page
 *    whose verb belongs to the whole page (`/workspace-templates` creates a template
 *    whatever you are looking at). It is the WRONG shape for the tabbed screens this
 *    console has, and the brief for this pass says why in one line: *on a tabbed screen
 *    the verb belongs to the active tab*. `/catalog` under "Entries" offers *New entry*;
 *    under "Policy" that verb does not exist. A page-level prop would either show a verb
 *    that is wrong for what is on screen, or force every view to mirror its tab state
 *    into its header — and on eleven of these screens the verb lives inside a CHILD
 *    component that owns the dialog it opens, so mirroring means lifting eleven pieces of
 *    state across component boundaries. That is shotgun surgery: eleven edits, eleven
 *    chances to change behaviour, for one layout decision.
 *
 *    Declaring the verb inside the tab keeps its SCOPE visible in the source — the button
 *    is written where it applies — while the header keeps ONE place on screen where the
 *    verb ever appears. Radix unmounts an inactive `TabsContent` (no `forceMount` in this
 *    tree, checked), so exactly one tab's declaration is mounted at a time.
 *
 * ⛔ AND WHY THE HOSTS ARE DETACHED ELEMENTS CREATED ONCE, not nodes captured by a ref.
 *    A ref callback cannot give a portal a target on the FIRST render: it runs during
 *    commit, so the earliest a `useState(node)` host can be read is the second commit,
 *    and the button would paint somewhere else first and jump. The provider creates its
 *    own two `<span>`s at mount, hands them down unchanged, and each slot merely ADOPTS
 *    one into the header's control row. The portals therefore have stable targets from
 *    the first render and the controls paint once, in the right place.
 *
 * ⛔ AND WHY THE FALLBACK RENDERS IN PLACE INSTEAD OF NOTHING. Without a provider —
 *    a view rendered bare in a unit test, a screen outside the authenticated shell — the
 *    host is null. Rendering nothing would DELETE the verb silently, which is the exact
 *    failure class the first pass over `cn` found and paid for. In place is wrong
 *    on screen and impossible to miss; `renderIntel` and `AppLayout` both provide, so the
 *    fallback is what a mistake looks like, not what the console does.
 *
 * ⛔ AND WHY THERE ARE TWO SLOTS AND NOT ONE. `PageHeader` has always had two — `actions`
 *    for the secondary controls and `primaryAction` for the verb — and a tab needs both
 *    or its second control has nowhere to go but back into the filter row.
 *    `/governance`'s approvals tab offers *New request* AND *Run sweep*; its identities
 *    tab offers *Resync*. With one slot those stay where they were and the rule "the
 *    filter row keeps filters only" ships with exceptions in it — and a gate with
 *    exceptions is worth much less than a gate without.
 */
type Hosts = {
  primary: HTMLElement
  secondary: HTMLElement
  title: HTMLElement | null
  actions: HTMLElement | null
} | null

const HostContext = createContext<Hosts>(null)

/**
 * WHETHER A REQUEST THE PERSON CAN APPROVE IS ON THE PAGE. One button of a page is orange: that
 * request's Approve while there is one, else New session or the page's own action. The card that
 * holds the key that approves declares it, New session reads it, and neither knows the other.
 */
const DecisionContext = createContext(false)
const DeclareContext = createContext<((step: 1 | -1) => void) | null>(null)

/** True while a request the person can approve is on the page; false outside the shell. */
export function useDecisionOnPage(): boolean {
  return useContext(DecisionContext)
}

/** Declares, while `here`, that this part of the page holds a request the person can approve. */
export function useDeclareDecision(here: boolean) {
  const declare = useContext(DeclareContext)
  useLayoutEffect(() => {
    if (!here || !declare) return
    declare(1)
    return () => declare(-1)
  }, [here, declare])
}

function detachedHost(name: string): HTMLElement {
  const el = document.createElement('span')
  // `contents` so the adopted wrapper is not a box: the control stays a direct flex
  // item of the header's control row and keeps its gap.
  el.style.display = 'contents'
  el.setAttribute(name, '')
  return el
}

/**
 * Owns the two host elements for one page, and how many requests wait on it for the person's
 * decision. Mounted by `AppLayout` around the routed content, and by `renderIntel`, so a test
 * tree has the same DOM as the console.
 */
export function PageActionsProvider({
  children,
  shell = false,
}: {
  children: ReactNode
  shell?: boolean
}) {
  const [hosts] = useState<Hosts>(() => ({
    primary: detachedHost('data-page-primary-action'),
    title: shell ? detachedHost('data-shell-title') : null,
    actions: shell ? detachedHost('data-shell-actions') : null,
    secondary: detachedHost('data-page-secondary-actions'),
  }))
  const [decisions, setDecisions] = useState(0)
  const declare = useCallback(
    (step: 1 | -1) => setDecisions((n) => n + step),
    [],
  )
  return (
    <HostContext.Provider value={hosts}>
      <DeclareContext.Provider value={declare}>
        <DecisionContext.Provider value={decisions > 0}>
          {children}
        </DecisionContext.Provider>
      </DeclareContext.Provider>
    </HostContext.Provider>
  )
}

/**
 * Adopts the host into the slot, and ONLY when it is not already there.
 *
 * ⛔ THE GUARD IS THE WHOLE FUNCTION, and it is not defensive coding. `ref={(el) => …}`
 *    is a new function on every render, so React detaches and re-attaches it each time
 *    the header re-renders — and a header re-renders on every poll, because it carries
 *    the refresh state and the live dot. An unconditional `appendChild` MOVES a live
 *    subtree on each of those, and moving a node that contains the focused element blurs
 *    it: an operator who had tabbed to the verb loses it a second later, silently.
 *    Measured with `page-actions.test.tsx`'s focus case, which fails without this guard.
 *
 *    And there is no cleanup on purpose: the host is MOVED when the next header adopts
 *    it, and when a route with no header is on screen it stays inside the detached
 *    subtree of the header that unmounted — which paints nothing, which is right.
 */
function useAdopt(
  pick: (h: NonNullable<Hosts>) => HTMLElement,
): Ref<HTMLSpanElement> {
  const hosts = useContext(HostContext)
  return (el) => {
    if (!el || !hosts) return
    const host = pick(hosts)
    if (host.parentNode !== el) el.appendChild(host)
  }
}

/**
 * Rendered by `PageHeader`, LAST in the control row, so a verb declared by a tab lands
 * exactly where `PageHeader.primaryAction` lands and the header has one rightmost verb.
 */
export function PagePrimaryActionSlot() {
  return (
    <span
      data-slot="page-primary-slot"
      className="contents"
      ref={useAdopt((h) => h.primary)}
    />
  )
}

/** Rendered by `PageHeader` beside `actions`, before the primary action. */
export function PageSecondaryActionsSlot() {
  return (
    <span
      data-slot="page-secondary-slot"
      className="contents"
      ref={useAdopt((h) => h.secondary)}
    />
  )
}

/** Declares THE verb of the screen while this subtree is mounted. */
export function PagePrimaryAction({ children }: { children: ReactNode }) {
  const hosts = useContext(HostContext)
  if (!hosts) return <>{children}</>
  return createPortal(children, hosts.primary)
}

/** Declares the tab's secondary controls — never the verb the operator came for. */
export function PageSecondaryActions({ children }: { children: ReactNode }) {
  const hosts = useContext(HostContext)
  if (!hosts) return <>{children}</>
  return createPortal(children, hosts.secondary)
}

/** The page declares its heading and controls; the shell owns their only visible row. */
export function ShellHeaderContent({
  part,
  children,
}: {
  part: 'title' | 'actions'
  children: ReactNode
}) {
  const hosts = useContext(HostContext)
  const host = hosts?.[part]
  return host ? createPortal(children, host) : <>{children}</>
}
export function ShellHeaderSlot({
  part,
  lead,
  said = false,
}: {
  part: 'title' | 'actions'
  /** The title's first words, before the page's own heading: the name of its place. */
  lead?: ReactNode
  /** The bar already says the page's name: its heading stays for assistive technology only. */
  said?: boolean
}) {
  const hosts = useContext(HostContext)
  // The title is one line of the title face, 17 px on 22: the place, then the page's heading
  // after a slash where the bar does not say that name already. On a phone it takes the width
  // its controls leave and is cut short there: a long name never sends them to a second line.
  // A secondary button is flat inside the bar: no fill or line at rest, the hover and pressed
  // layers on use; a pressed or selected toggle keeps its fill, and the page's own verb
  // (`data-verb`, New session while it is not the orange one) keeps its tile and line.
  return (
    <div
      data-slot={part === 'title' ? 'topbar-title' : 'topbar-actions'}
      className={
        part === 'title'
          ? cn(
              'flex min-w-0 items-center gap-2 text-heading max-[760px]:flex-[1_1_6rem] [&_[data-shell-title]>div]:contents [&_h1]:truncate [&_h1]:text-heading',
              said && '[&_h1]:sr-only',
              '[&:not(:has(h1:not(.sr-only)))>[data-slash]]:hidden',
            )
          : 'flex min-w-0 items-center gap-1.5 [&_button.bg-tile:not([aria-pressed=true],[data-state=on],[data-verb])]:border-transparent [&_button.bg-tile:not([aria-pressed=true],[data-state=on],[data-verb])]:bg-transparent [&_button.bg-tile:not([aria-pressed=true],[data-state=on],[data-verb]):hover]:bg-hover [&_button.bg-tile:not([aria-pressed=true],[data-state=on],[data-verb]):active]:bg-[var(--pressed)]'
      }
    >
      {lead}
      {lead && !said ? (
        <span data-slash aria-hidden className="font-normal text-text-3">
          /
        </span>
      ) : null}
      <span
        className="contents"
        ref={(el) => {
          const host = hosts?.[part]
          if (el && host && host.parentNode !== el) el.appendChild(host)
        }}
      />
    </div>
  )
}
