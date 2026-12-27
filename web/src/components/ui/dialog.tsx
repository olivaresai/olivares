// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { VisuallyHidden } from '@radix-ui/react-visually-hidden'
import { X } from 'lucide-react'
import type {
  ComponentProps,
  HTMLAttributes,
  PointerEvent as ReactPointerEvent,
  SyntheticEvent,
} from 'react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { PortalContainerProvider } from './portal-container'
import { lowerToasts, raiseToasts } from './toast-host'

/**
 * Dialog — the centered modal primitive over Radix Dialog, as direction A2 draws it: the
 * highest surface (`bg-raised`) with the pop shadow and a hairline inside it instead of an
 * outline, a heading title, a small round close and the answers (`DialogFooter`) on their own
 * band behind a hairline. The overlay is a calm dim (`bg-overlay`); enter/exit are subtle
 * data-state opacity (overlay) + opacity/scale (content) transitions at the panel duration
 * token. The close is built into `DialogContent` with an sr-only label. Radix supplies focus
 * trap, Escape-to-close, scroll-lock and full ARIA — never hand-roll those.
 *
 * The content is the platform's modal `<dialog>`, in the top layer (WCAG 2.1.2): the page behind
 * it is inert and its backdrop is the platform's own (`::backdrop`). Three things follow.
 *  - A select, menu, popover, tooltip or sheet opened inside it is portalled INTO it (the layer
 *    below, read through `usePortalContainer`): outside it the top layer would paint over it and
 *    the inert page would not let it be pressed.
 *  - It has no transform (it is centred by its margin) and no scale: a layer inside a
 *    transformed box is placed against the box and clipped by its scroll, not against the window.
 *  - The toasts move into that layer while it is open (`toast-host.ts`): the top layer paints over
 *    the page, and a toast left in the body would sit dimmed under the backdrop.
 *  - It is shown as a modal AFTER Radix's focus scope has chosen where focus lands (`raise`): showing a
 *    modal moves focus at once, and the scope would then skip the caller's `onOpenAutoFocus`, its own
 *    first tabbable and the opener a caller reads there, so focus would fall to <body> on close.
 *  - The platform's own Escape and close are not allowed to act: Radix decides, so a dialog that
 *    refuses to close (a write is pending) stays, and is raised again if the platform closed it
 *    anyway (a second Escape without a press in between).
 */

export const Dialog = DialogPrimitive.Root
export const DialogTrigger = DialogPrimitive.Trigger
export const DialogPortal = DialogPrimitive.Portal
export const DialogClose = DialogPrimitive.Close

export { VisuallyHidden }

export function DialogOverlay({
  className,
  ...props
}: ComponentProps<typeof DialogPrimitive.Overlay>) {
  return (
    <DialogPrimitive.Overlay
      className={cn(
        'fixed inset-0 z-50 bg-overlay',
        'transition-opacity duration-[var(--duration-panel)] ease-out',
        'data-[state=open]:opacity-100 data-[state=closed]:opacity-0',
        className,
      )}
      {...props}
    />
  )
}

export interface DialogContentProps extends ComponentProps<
  typeof DialogPrimitive.Content
> {
  /** Hide the built-in top-right X close button. */
  hideClose?: boolean
  /** The close is a 44 px target below md (a sheet on a phone); from md the small round one. */
  touchClose?: boolean
  /** A consent, approval or step-up dialog: a brand or pack cannot restyle it (TrustChrome). */
  trust?: boolean
}

const raised = new WeakSet<HTMLDialogElement>()

/** The dialog's first element in the tab order, as Radix's scope reads it: no link, nothing disabled
 * or hidden, and nothing of the layer where the toasts and floating parts sit. */
function firstTabbable(node: HTMLElement): HTMLElement | undefined {
  return Array.from(
    node.querySelectorAll<HTMLElement>(
      'button, input, select, textarea, [tabindex], [contenteditable="true"]',
    ),
  ).find(
    (el) =>
      el.tabIndex >= 0 &&
      !(el as HTMLButtonElement).disabled &&
      !el.closest('[hidden], [data-slot="dialog-layer"]') &&
      !(el instanceof HTMLInputElement && el.type === 'hidden') &&
      !styledHidden(el, node),
  )
}

/** Hidden by its style, or by an ancestor's, below the dialog (a class that hides it at this width). */
function styledHidden(el: HTMLElement, node: HTMLElement): boolean {
  for (
    let at: HTMLElement | null = el;
    at && at !== node;
    at = at.parentElement
  ) {
    const style = getComputedStyle(at)
    if (style.display === 'none' || style.visibility === 'hidden') return true
  }
  return false
}

/**
 * Shows the dialog as the platform's modal, AFTER Radix's focus scope has chosen where focus lands. The
 * dialog is first rendered open, not modal, so the scope sees focus outside, offers the caller its
 * `onOpenAutoFocus` and records the opener; showing a modal moves focus at once (the platform's focusing
 * steps: the first focusable descendant, links included, or the dialog), and the scope would then skip all
 * of that. A choice made inside the dialog is put back after the platform's move. Without showModal() (an
 * old engine) it stays open, not modal.
 */
function raise(node: HTMLDialogElement | null) {
  if (!node || !node.isConnected || (node.open && raised.has(node))) return
  if (typeof node.showModal !== 'function') {
    node.setAttribute('open', '')
    return
  }
  const chosen = document.activeElement
  // showModal() refuses a dialog that is open but not modal.
  node.removeAttribute('open')
  node.showModal()
  raised.add(node)
  if (chosen instanceof HTMLElement && node.contains(chosen))
    chosen.focus({ preventScroll: true })
}

export function DialogContent({
  className,
  children,
  hideClose = false,
  touchClose = false,
  trust = false,
  onOpenAutoFocus,
  ...props
}: DialogContentProps) {
  const { t } = useTranslation('common')
  const [layer, setLayer] = useState<HTMLElement | null>(null)
  const dismiss = useRef<HTMLButtonElement>(null)
  const dialog = useRef<HTMLDialogElement>(null)
  // The layer is where floating parts are portalled, and where the toasts are while the dialog is open.
  const layerRef = useCallback((node: HTMLDivElement | null) => {
    setLayer(node)
    if (!node) return
    raiseToasts(node)
    return () => lowerToasts(node)
  }, [])
  const { onPointerDownOutside, onInteractOutside } = props

  // Radix's scope offers the open autofocus, then chooses focus itself unless the caller refused. This is
  // the moment after the caller has read the opener and chosen, so the modal is shown here. If focus is
  // already inside (a field marked autoFocus) the scope offers nothing, so the modal is shown now.
  const chooseFocus = (event: Event) => {
    onOpenAutoFocus?.(event)
    const node = dialog.current
    // A caller that did not choose leaves the choice to the scope, which would make it after this
    // handler, once the modal is shown: the platform's focusing steps would already have moved focus,
    // and the scope skips a candidate that holds it. So the scope's choice is made here, before the
    // modal: its first tabbable element, links aside, a field's text selected.
    if (!event.defaultPrevented && node) {
      event.preventDefault()
      const first = firstTabbable(node)
      ;(first ?? node).focus({ preventScroll: true })
      if (first instanceof HTMLInputElement) first.select()
    }
    raise(node)
  }
  useEffect(() => {
    const node = dialog.current
    if (node?.contains(document.activeElement)) raise(node)
  }, [layer])

  // The platform hands a press on the backdrop to the dialog itself. One outside the dialog's box is an
  // outside press: it is offered to the caller as Radix offers it, and closes unless the caller refuses.
  const onBackdropPress = (event: ReactPointerEvent<HTMLDialogElement>) => {
    if (event.target !== event.currentTarget) return
    const box = event.currentTarget.getBoundingClientRect()
    const inside =
      event.clientX >= box.left &&
      event.clientX <= box.right &&
      event.clientY >= box.top &&
      event.clientY <= box.bottom
    if (inside) return
    const outside = new CustomEvent<{ originalEvent: PointerEvent }>(
      'dialog.pointerDownOutside',
      { cancelable: true, detail: { originalEvent: event.nativeEvent } },
    )
    onPointerDownOutside?.(outside)
    onInteractOutside?.(outside)
    if (!outside.defaultPrevented) dismiss.current?.click()
  }
  const keepOpen = (event: SyntheticEvent<HTMLDialogElement>) =>
    event.preventDefault()
  const raiseAgain = (event: SyntheticEvent<HTMLDialogElement>) => {
    if (event.currentTarget.isConnected) raise(event.currentTarget)
  }
  return (
    <DialogPortal>
      {/* A NATIVE <dialog>, in the top layer, that Radix drives (asChild): the element, its implicit role and
          name and its backdrop are the platform's; the focus scope, scroll lock, Escape and focus return stay
          Radix's. */}
      <DialogPrimitive.Content
        asChild
        data-trust-chrome={trust ? '' : undefined}
        className={cn(
          // The user agent paints a dialog in CanvasText; it takes the page's color instead.
          'text-inherit',
          trust && 'text-foreground',
          // The platform's backdrop is the dim; the dialog is centred by its margin, never by a transform.
          'backdrop:bg-overlay',
          // One column that can narrow: an auto column grows to its widest unbreakable line
          // (a command), and the dialog then scrolls sideways; this way that line scrolls alone.
          'fixed inset-0 z-50 m-auto grid h-fit grid-cols-1 w-[calc(100%-2rem)] max-w-[35rem] max-h-[calc(100dvh-2rem)] gap-4 overflow-y-auto',
          'rounded-panel border-0 bg-raised p-6 shadow-[var(--shadow-pop),inset_0_0_0_1px_var(--line)]',
          'transition-opacity duration-[var(--duration-panel)] ease-out',
          'data-[state=open]:opacity-100 data-[state=closed]:opacity-0',
          className,
        )}
        onOpenAutoFocus={chooseFocus}
        {...props}
      >
        <dialog
          ref={dialog}
          open
          onCancel={keepOpen}
          onClose={raiseAgain}
          onPointerDown={onBackdropPress}
        >
          {/* What the backdrop press presses, so the caller's own close handling is the one that runs. */}
          <DialogPrimitive.Close
            ref={dismiss}
            hidden
            tabIndex={-1}
            aria-hidden="true"
            data-slot="dialog-dismiss"
          />
          <PortalContainerProvider value={layer}>
            {children}
          </PortalContainerProvider>
          {/* Where a select, menu, popover or tooltip opened in here is portalled, and the toasts sit while
              the dialog is open; out of the flow. AFTER the content: showing the modal focuses the first
              focusable descendant before the dialog's own choice is put back, and a toast's button there
              took it, which the toaster then gave away again as focus left it. */}
          <div
            ref={layerRef}
            data-slot="dialog-layer"
            className="fixed top-0 left-0 size-0"
          />
          {!hideClose && (
            <DialogPrimitive.Close
              data-slot="dialog-close"
              className={cn(
                // A small round close, as in a GNOME dialog, with a 44 px hit area.
                touchClose
                  ? 'absolute right-4 top-4 inline-flex size-11 items-center justify-center rounded-full md:size-7'
                  : 'absolute right-4 top-4 inline-flex size-7 items-center justify-center rounded-full',
                "bg-active text-text-2 transition-colors ease-out outline-none after:absolute after:-inset-2 after:content-['']",
                touchClose && 'after:hidden md:after:block',
                'hover:bg-[var(--pressed)] hover:text-text',
                'focus-ring',
                'disabled:pointer-events-none disabled:opacity-45',
                '[&_svg]:size-3.5 [&_svg]:shrink-0',
                touchClose && '[&_svg]:size-4 md:[&_svg]:size-3.5',
              )}
            >
              <X />
              <span className="sr-only">{t('actions.close')}</span>
            </DialogPrimitive.Close>
          )}
        </dialog>
      </DialogPrimitive.Content>
    </DialogPortal>
  )
}

export function DialogHeader({
  className,
  ...props
}: HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={cn('flex flex-col gap-1.5 text-left', className)}
      {...props}
    />
  )
}

export function DialogFooter({
  className,
  ...props
}: HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      data-slot="dialog-footer"
      className={cn(
        // The answers sit on their own band behind a hairline, edge to edge under the
        // body's padding.
        '-mx-6 mt-2 flex flex-col-reverse gap-2 border-t border-line bg-frame/30 px-6 py-3.5 *:min-w-22 sm:flex-row sm:justify-end',
        // And down to the dialog's foot when nothing of the body follows: as the dialog's own
        // last part, or as the last part of the form (or page) that is.
        'has-[+[data-slot=dialog-layer]]:-mb-6 [:has(+[data-slot=dialog-layer])>&:last-child]:-mb-6',
        className,
      )}
      {...props}
    />
  )
}

export function DialogTitle({
  className,
  ...props
}: ComponentProps<typeof DialogPrimitive.Title>) {
  return (
    <DialogPrimitive.Title
      className={cn('font-display text-heading text-foreground', className)}
      {...props}
    />
  )
}

export function DialogDescription({
  className,
  ...props
}: ComponentProps<typeof DialogPrimitive.Description>) {
  return (
    <DialogPrimitive.Description
      className={cn('text-body text-muted-foreground', className)}
      {...props}
    />
  )
}
