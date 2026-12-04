// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import * as Dialog from '@radix-ui/react-dialog'
import { VisuallyHidden } from '@radix-ui/react-visually-hidden'
import { Command as CommandPrimitive } from 'cmdk'
import { Search } from 'lucide-react'
import type { ComponentProps, ReactNode } from 'react'
import { cn } from '@/lib/utils'
import { usePortalContainer } from './portal-container'

/**
 * Command — the ⌘K palette, built over `cmdk` (Radix-grade a11y: roving focus,
 * type-ahead filter, aria-activedescendant) with our brandv4 skin. Flat,
 * hairline-divided, dense. The active row gets the copper soft fill plus a thin
 * left copper rule (a calm "you are here" marker, not a glow). `CommandDialog`
 * drops the same list into the palette as direction A2 draws it: the highest surface with
 * the pop shadow and no outline, a 56 px search row, 12/700 group headings, 40 px rows with
 * a press layer, and the chosen row shows the Enter key, so it says what Enter does;
 * result ids inside items should be set in `font-mono` by the consumer.
 */
export function Command({
  className,
  ...props
}: ComponentProps<typeof CommandPrimitive>) {
  return (
    <CommandPrimitive
      className={cn(
        'flex flex-col overflow-hidden bg-elevated text-foreground',
        className,
      )}
      {...props}
    />
  )
}

export function CommandInput({
  className,
  leading,
  ...props
}: ComponentProps<typeof CommandPrimitive.Input> & { leading?: ReactNode }) {
  return (
    <div
      className="flex items-center gap-2 border-b border-border px-3 focus-within-ring"
      cmdk-input-wrapper=""
    >
      <Search
        className="size-4 shrink-0 text-muted-foreground"
        aria-hidden="true"
      />
      {leading}
      <CommandPrimitive.Input
        className={cn(
          'h-11 w-full bg-transparent text-body text-foreground outline-none',
          'placeholder:text-muted-foreground disabled:cursor-not-allowed disabled:opacity-50',
          className,
        )}
        {...props}
      />
    </div>
  )
}

export function CommandList({
  className,
  ...props
}: ComponentProps<typeof CommandPrimitive.List>) {
  return (
    <CommandPrimitive.List
      className={cn(
        'max-h-80 overflow-y-auto overflow-x-hidden p-1',
        className,
      )}
      {...props}
    />
  )
}

export function CommandEmpty(
  props: ComponentProps<typeof CommandPrimitive.Empty>,
) {
  return (
    <CommandPrimitive.Empty
      className="py-6 text-center text-body text-muted-foreground"
      {...props}
    />
  )
}

export function CommandGroup({
  className,
  ...props
}: ComponentProps<typeof CommandPrimitive.Group>) {
  return (
    <CommandPrimitive.Group
      className={cn(
        'overflow-hidden text-foreground',
        '[&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:py-1.5',
        '[&_[cmdk-group-heading]]:text-caption [&_[cmdk-group-heading]]:font-medium',
        '[&_[cmdk-group-heading]]:text-muted-foreground',
        className,
      )}
      {...props}
    />
  )
}

export function CommandSeparator({
  className,
  ...props
}: ComponentProps<typeof CommandPrimitive.Separator>) {
  return (
    <CommandPrimitive.Separator
      className={cn('-mx-1 my-1 h-px bg-border', className)}
      {...props}
    />
  )
}

export function CommandItem({
  className,
  ...props
}: ComponentProps<typeof CommandPrimitive.Item>) {
  return (
    <CommandPrimitive.Item
      className={cn(
        // ⛔ A MINIMUM, NOT A FIXED HEIGHT. It was `h-9`, which is right for a
        //    one-line row and clips a two-line one — and the palette's rows carry two
        //    lines, because the name owning line one is what stopped it truncating to
        //    eight characters at 390 px. 36 px floor for a one-line row.
        //
        // ⛔ AND THE VERTICAL PADDING IS `py-0.5`, WHICH IS A MEASURED NUMBER AND NOT A
        //    TASTE. With `py-1` a two-line row measured 48 px in the browser at both
        //    1440 and 390 — 22 px of body line box, 18 px of caption line box and 8 px
        //    of padding — against a 44 px budget for a palette row. The budget is not
        //    decoration: a row taller than the budget is one fewer result above the
        //    fold on every keystroke, and the palette is the console's fastest path.
        //    4 px of padding and a 16 px caption line box put the two-line row at 42.
        'relative flex min-h-9 cursor-default select-none items-center gap-2 rounded-md px-2 py-0.5 text-body outline-none',
        'transition-colors duration-100 ease-out',
        'data-[selected=true]:bg-active data-[selected=true]:text-text',
        'data-[disabled=true]:pointer-events-none data-[disabled=true]:opacity-50',
        '[&_svg]:size-4 [&_svg]:shrink-0 [&_svg]:text-muted-foreground',
        'data-[selected=true]:[&_svg]:text-text',
        className,
      )}
      {...props}
    />
  )
}

export function CommandShortcut({
  className,
  ...props
}: ComponentProps<'span'>) {
  return (
    <span
      className={cn(
        'ml-auto flex h-5 items-center rounded-sm border border-border bg-muted px-1.5',
        'text-metadata-s leading-none tracking-wider text-muted-foreground',
        className,
      )}
      {...props}
    />
  )
}

export interface CommandDialogProps extends ComponentProps<typeof Dialog.Root> {
  /** Accessible dialog title (visually hidden by default to keep the bare palette look). */
  title?: string
  /** Accessible description for screen readers. */
  description?: string
  /** Extra classes for the dialog panel. */
  className?: string
  /**
   * Let cmdk filter and re-order items by its own fuzzy score (the default), or hand it a
   * list the CALLER already filtered and ranked (`false`). The ⌘K palette passes `false`
   * so its order is the shared navigation ranking (features/navigation/model.ts) — the
   * same one the sidebar filter uses — and never a per-keystroke reshuffle.
   */
  shouldFilter?: boolean
  /** Radix's close-time focus event, so a caller can decide where focus goes back to. */
  onCloseAutoFocus?: (event: Event) => void
  children: ReactNode
}

export function CommandDialog({
  title = 'Command palette',
  description = 'Search for a command to run.',
  className,
  shouldFilter,
  onCloseAutoFocus,
  children,
  ...props
}: CommandDialogProps) {
  const container = usePortalContainer()
  return (
    <Dialog.Root {...props}>
      <Dialog.Portal container={container}>
        <Dialog.Overlay
          className={cn(
            'fixed inset-0 z-50 bg-overlay',
            'transition-opacity duration-[var(--duration-panel)] ease-out',
            'data-[state=closed]:opacity-0 data-[state=open]:opacity-100',
          )}
        />
        <Dialog.Content
          onCloseAutoFocus={onCloseAutoFocus}
          className={cn(
            // FULL WIDTH ON A PHONE, A PANEL ON A DESKTOP. Below `sm` the
            // palette is the viewport: square corners, because a rounded panel flush
            // against both edges shows four notches of the page behind it, and higher
            // up the screen, because every 40 px of offset is one fewer result above
            // the fold on an 844 px phone.
            'fixed left-1/2 top-[6%] z-50 w-full max-w-xl -translate-x-1/2 sm:top-[15%]',
            'overflow-hidden rounded-none border-0 bg-raised p-0 shadow-[var(--shadow-pop),inset_0_0_0_1px_var(--line)] sm:rounded-panel',
            'transition-[opacity,scale] duration-[var(--duration-panel)] ease-out',
            'data-[state=closed]:opacity-0 data-[state=closed]:scale-[0.98]',
            'data-[state=open]:opacity-100 data-[state=open]:scale-100',
            // The search row: 56 px, the query at 16 px.
            '[&_[cmdk-input-wrapper]]:gap-3 [&_[cmdk-input-wrapper]]:border-line [&_[cmdk-input-wrapper]]:px-[18px] [&_[cmdk-input]]:h-14 [&_[cmdk-input]]:text-[1rem]',
            '[&_[cmdk-list]]:px-2 [&_[cmdk-list]]:pt-1.5 [&_[cmdk-list]]:pb-2',
            '[&_[cmdk-group]_[cmdk-group-heading]]:px-2.5 [&_[cmdk-group]_[cmdk-group-heading]]:pt-3 [&_[cmdk-group]_[cmdk-group-heading]]:pb-1.5 [&_[cmdk-group]_[cmdk-group-heading]]:text-overline [&_[cmdk-group]_[cmdk-group-heading]]:font-bold',
            // Rows: 40 px (44 px on a phone) and a press layer.
            '[&_[cmdk-item]]:min-h-10 [&_[cmdk-item]]:gap-3 [&_[cmdk-item]]:rounded-ctl [&_[cmdk-item]]:px-2.5 max-md:[&_[cmdk-item]]:min-h-11 [&_[cmdk-item]:active]:bg-[var(--pressed)]',
            // The pressed row reads its context line and its keycaps in the primary ink.
            '[&_[cmdk-item]:active_[data-slot=palette-context]]:text-text [&_[cmdk-item]:active_kbd]:text-text [&_[cmdk-item][data-selected=true]:active]:after:text-text',
            // The chosen row says what Enter does: the Enter key, as a soft key at its end,
            // drawn and never read (an empty text alternative keeps the option's name).
            "[&_[cmdk-item][data-selected=true]]:font-medium [&_[cmdk-item][data-selected=true]]:after:ms-2.5 [&_[cmdk-item][data-selected=true]]:after:min-w-5 [&_[cmdk-item][data-selected=true]]:after:rounded-[5px] [&_[cmdk-item][data-selected=true]]:after:bg-text/8 [&_[cmdk-item][data-selected=true]]:after:text-center [&_[cmdk-item][data-selected=true]]:after:text-metadata/[18px] [&_[cmdk-item][data-selected=true]]:after:font-semibold [&_[cmdk-item][data-selected=true]]:after:text-text-2 [&_[cmdk-item][data-selected=true]]:after:shadow-[inset_0_-1.5px_0_var(--line-strong)] [&_[cmdk-item][data-selected=true]]:after:content-['↵'_/_'']",
            className,
          )}
        >
          <VisuallyHidden>
            <Dialog.Title>{title}</Dialog.Title>
            <Dialog.Description>{description}</Dialog.Description>
          </VisuallyHidden>
          {/* `label` becomes cmdk's hidden root label that names the role=combobox
              search input (its aria-labelledby points at it) — without it the input
              has no accessible name. */}
          <Command
            label={title}
            shouldFilter={shouldFilter}
            className="[&_[cmdk-group-heading]]:text-muted-foreground"
          >
            {children}
          </Command>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}
