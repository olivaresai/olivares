// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SIDE PANEL (redesign §3.2): a column beside the work, 380 px (340 px at or below
// 1360 px), and an overlay sheet over the work below 1181 px. The frame owns its place and
// its toggle; a page owns its content. A page declares a panel by rendering
// `<SidePanelContent title=…>`: the frame then shows the toggle in the top bar and draws
// the content in the panel, through a portal, so the page's state stays the page's.
//
// A page that declares nothing gets no panel and no toggle: the work keeps the width.
import { usePreferencesStore } from '@/stores/preferences'
import { PanelRight, X } from 'lucide-react'
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { PaneResizeHandle } from '@/components/ui/pane-resize'
import {
  upTo,
  usePaneVars,
  type ResizablePane,
} from '@/components/ui/pane-vars'
import { useMinWidth } from '@/lib/hooks/use-min-width'
import { cn } from '@/lib/utils'

/** The side panel's width, 380 px by default (340 px at or below 1360 px) until a person drags it: it stops at 50% of the work area so the page keeps room. */
const PANEL_PANE: ResizablePane = {
  id: 'side-panel',
  cssVar: '--panel-w',
  bounds: (w) => upTo(280, 720, 0.5, w),
}

/** Below this width the panel is an overlay sheet over the work. */
const OVERLAY_BELOW = 1181
const OVERLAY_QUERY = `(max-width: ${OVERLAY_BELOW - 1}px)`

interface SidePanelState {
  /** The declared panel's title, or null when the page declares none. */
  title: string | null
  open: boolean
  host: HTMLElement | null
  panelId: string
  /** True once after a person's open (toggle, picked row): the panel takes focus then.
   * Reading it clears it. */
  claimFocus: () => boolean
  declare: (title: string | null) => void
  setOpen: (open: boolean) => void
  setHost: (host: HTMLElement | null) => void
}

const SidePanelContext = createContext<SidePanelState | null>(null)

function startsOpen(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function')
    return true
  return !window.matchMedia(OVERLAY_QUERY).matches
}

export function SidePanelProvider({ children }: { children: ReactNode }) {
  const [title, declare] = useState<string | null>(null)
  const choice = usePreferencesStore((s) => s.panelOpen)
  const saveChoice = usePreferencesStore((s) => s.setPanelOpen)
  const open = choice ?? startsOpen()
  const takeFocus = useRef(false)
  const setOpen = useCallback(
    (next: boolean) => {
      takeFocus.current = next
      saveChoice(next)
    },
    [saveChoice],
  )
  const claimFocus = useCallback(() => {
    const want = takeFocus.current
    takeFocus.current = false
    return want
  }, [])
  const [host, setHost] = useState<HTMLElement | null>(null)
  const panelId = useId()
  const value = useMemo(
    () => ({
      title,
      open,
      host,
      panelId,
      claimFocus,
      declare,
      setOpen,
      setHost,
    }),
    [title, open, host, panelId, claimFocus, setOpen],
  )
  return (
    <SidePanelContext.Provider value={value}>
      {children}
    </SidePanelContext.Provider>
  )
}

/** A page's panel. Rendered wherever the page likes; drawn in the frame's panel. */
export function SidePanelContent({
  title,
  reveal,
  children,
}: {
  title: string
  /** A key that opens the panel each time it changes (a person picked another row);
   *  undefined leaves the panel as the person last set it. */
  reveal?: string
  children: ReactNode
}) {
  const panel = useContext(SidePanelContext)
  const declare = panel?.declare
  const setOpen = panel?.setOpen
  useEffect(() => {
    if (!declare) return
    declare(title)
    return () => declare(null)
  }, [declare, title])
  useEffect(() => {
    if (reveal !== undefined) setOpen?.(true)
  }, [reveal, setOpen])
  if (!panel?.host || !panel.open) return null
  return createPortal(children, panel.host)
}

/** The panel's place beside the work. Nothing is drawn while no page declares a panel. */
export function SidePanelHost() {
  const { t } = useTranslation('nav')
  const panel = useContext(SidePanelContext)
  const title = panel?.title ?? null
  const open = panel?.open ?? false
  const panelId = panel?.panelId
  const setOpen = panel?.setOpen
  const setHost = panel?.setHost
  const aside = useRef<HTMLElement>(null)
  const area = useRef<HTMLElement | null>(null)
  const vars = usePaneVars(PANEL_PANE)
  const covers = !useMinWidth(OVERLAY_BELOW)
  const claimFocus = panel?.claimFocus
  const shown = Boolean(title && open && setOpen && setHost)
  // Over the work the panel is modal, as a sheet is (WCAG 2.4.3, 2.4.11): everything else in
  // the frame is inert, focus moves in when a person opens it and goes back when it closes.
  // Opened on load it only makes the rest inert: focus is not moved on load.
  useEffect(() => {
    const el = aside.current
    if (!shown || !el) return
    const wantFocus = claimFocus?.() ?? false
    if (!covers) return
    // `covers` is the trigger; the browser's own answer is the gate.
    if (typeof window.matchMedia !== 'function') return
    if (!window.matchMedia(OVERLAY_QUERY).matches) return
    const back = document.activeElement
    const made: Element[] = []
    const stop = el.closest('[data-slot="app-frame"]') ?? el.parentElement
    let node: Element = el
    for (let up = node.parentElement; up; up = node.parentElement) {
      for (const sib of Array.from(up.children))
        if (
          sib !== node &&
          !sib.hasAttribute('inert') &&
          sib.getAttribute('data-slot') !== 'side-panel-scrim'
        ) {
          sib.setAttribute('inert', '')
          made.push(sib)
        }
      if (up === stop) break
      node = up
    }
    // Focus left in what just turned inert (the window narrowed under an open panel) would
    // fall to the body: it comes into the panel, as a person's open brings it.
    if (wantFocus || (back instanceof Element && back.closest('[inert]')))
      el.focus()
    return () => {
      for (const sib of made) sib.removeAttribute('inert')
      if (
        back instanceof HTMLElement &&
        back !== document.body &&
        back.isConnected
      )
        back.focus()
    }
  }, [shown, covers, claimFocus])
  if (!title || !open || !setOpen || !setHost) return null
  const close = () => setOpen(false)
  return (
    <>
      {/* Below 1181 px the panel covers the work; the scrim closes it. */}
      <div
        aria-hidden
        data-slot="side-panel-scrim"
        onClick={close}
        className="absolute inset-0 z-10 hidden bg-scrim max-[1180px]:block"
      />
      <aside
        ref={(el) => {
          aside.current = el
          area.current = el?.parentElement ?? null
        }}
        style={vars}
        id={panelId}
        aria-label={title}
        data-slot="side-panel"
        // Over the work it is a layer of its own, as a sheet is; beside it, it is not.
        data-layer={covers || undefined}
        tabIndex={-1}
        onKeyDown={(e) => {
          // A menu or dialog opened from the panel is portalled out of it; its Escape still
          // bubbles here through React and is its own, not the panel's.
          if (
            e.key === 'Escape' &&
            e.target instanceof Node &&
            e.currentTarget.contains(e.target)
          )
            close()
        }}
        className={cn(
          'relative flex min-h-0 w-[min(var(--panel-w),50%)] outline-none shrink-0 flex-col border-l border-line bg-canvas [--panel-w:380px] max-[1360px]:[--panel-w:340px]',
          'max-[1180px]:absolute max-[1180px]:inset-y-0 max-[1180px]:right-0 max-[1180px]:z-20 max-[1180px]:w-[340px] max-[1180px]:max-w-full max-[1180px]:shadow-pop',
        )}
      >
        {/* Overlay sheets (below 1181 px) keep their width: the handle is for the column. */}
        <PaneResizeHandle
          pane={PANEL_PANE}
          container={aside}
          within={area}
          target={aside}
          grow={-1}
          label={t('shell.panel.resize', { title })}
          className="left-0 -translate-x-1/2 max-[1180px]:hidden"
        />
        <div className="flex h-12 shrink-0 items-center gap-2 border-b border-line pr-2 pl-4">
          <h2 className="min-w-0 flex-1 truncate text-heading">{title}</h2>
          <button
            type="button"
            onClick={close}
            aria-label={t('shell.panel.close')}
            className="grid size-8 place-items-center rounded-ctl text-text-2 hover:bg-hover hover:text-text"
          >
            <X aria-hidden className="size-4" />
          </button>
        </div>
        <div
          ref={setHost}
          className="flex min-h-0 flex-1 flex-col overflow-y-auto"
        />
      </aside>
    </>
  )
}

/** The top bar's panel toggle: present only while a page declares a panel. */
export function SidePanelToggle() {
  const { t } = useTranslation('nav')
  const panel = useContext(SidePanelContext)
  if (!panel?.title) return null
  const toggleName = t(panel.open ? 'shell.panel.hide' : 'shell.panel.show', {
    title: panel.title,
  })
  return (
    <button
      type="button"
      onClick={() => panel.setOpen(!panel.open)}
      aria-pressed={panel.open}
      aria-controls={panel.open ? panel.panelId : undefined}
      aria-label={toggleName}
      title={toggleName}
      className="grid size-8 shrink-0 place-items-center rounded-ctl text-text-2 hover:bg-hover hover:text-text aria-pressed:bg-active aria-pressed:text-text max-[760px]:size-11"
    >
      <PanelRight aria-hidden className="size-4" />
    </button>
  )
}

export function useSidePanel() {
  return useContext(SidePanelContext)
}
