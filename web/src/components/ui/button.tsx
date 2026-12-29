// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { Slot } from '@radix-ui/react-slot'
import { cva, type VariantProps } from 'class-variance-authority'
import type { ButtonHTMLAttributes, Ref } from 'react'
import { cn } from '@/lib/utils'
import { useOfflineGate } from './offline-actions'

/**
 * Button — the design-system action primitive: labels at 500 and one state layer. The orange
 * `primary` is the ONE suggested verb a view exists for, at 600 in the graphite ink (white on the
 * orange is 2.7:1); every other labelled action is `secondary`, a tile with one line of the strong
 * hairline that takes 9 % of the text under the pointer and 16 % pressed (`outline` is the same
 * button, kept so no caller breaks); toolbars and pane headers use the flat `ghost`, which
 * `aria-pressed` turns into a selected toggle (the selection fill and the full ink; the label
 * keeps its weight, so nothing beside it moves); `solid`, filled with the text color, is Send with
 * something to send, which stands beside whatever its page suggests and so takes no orange; icon
 * buttons (`icon`, `icon-sm`) keep a 40 px hit area around their 32/28 px face, with that space
 * reserved in the layout, and are 44 px on a phone. The destructive answer is OUTLINED in its colour, on the same edge as the button beside
 * it, and never filled at rest (a fill lowers its label under 4.5:1 on a warm row): 8 % under the
 * pointer, a 2 px edge pressed; the solid fill is for an irreversible confirm step only.
 * Heights ( V16, CONCEPT §3.2): small 28, regular the density token (32), large 40, and
 * 44 px high on a phone. A press scales the button to 0.97; reduced motion, a link and a
 * control that cannot act leave it still. Motion is the duration token. A link
 * is the text colour with its underline at 45 %, full under the pointer: orange is for the
 * primary button and focus, never for a link or a selection ( N1, V15). Focus is a 2 px outline in the focus color with a 2 px offset (an outline, so
 * forced-colors mode keeps it). A control that cannot act — the native `disabled` attribute
 * or `aria-disabled="true"` — is faded to 45 %, and its reason is visible text beside it (wrap
 * it in `DisabledReason`). An `aria-disabled` control keeps its pointer events, so
 * `DisabledReason` refuses the click instead of letting it fall through to a row behind it, and
 * shows the reason on hover; each variant paints its rest look back under the pointer and when
 * pressed (`aria-disabled:hover:`, `aria-disabled:active:`), so it never looks pressable.
 *
 * OFFLINE («actions disabled with a tooltip»): while the engine cannot be reached or
 * the browser is offline, EVERY Button is off, whatever its variant or its word (offline-actions.tsx):
 * `aria-disabled`, the one status line at the top of the sheet as its visible reason (its id beside
 * a DisabledReason's own), a hover `title` that repeats it (a caller's own title wins), and the
 * activation refused. The one opt-out is `offlineOk`, put by the caller on a dismissal (Cancel,
 * Keep editing, Close, Back), a way back (Retry that re-reads) or a view-only toggle. Links
 * (`asChild`) and the triggers that only open something (`aria-expanded`, `aria-haspopup`) stay on.
 */
const SECONDARY =
  'border-line-strong bg-tile text-text hover:bg-[color-mix(in_srgb,var(--tile),var(--text)_9%)] active:bg-[color-mix(in_srgb,var(--tile),var(--text)_16%)] aria-disabled:hover:bg-tile aria-disabled:active:bg-tile'
const GHOST =
  'border-transparent bg-transparent text-text-2 hover:bg-hover hover:text-text active:bg-[var(--pressed)] aria-pressed:bg-active aria-pressed:text-text aria-disabled:hover:bg-transparent aria-disabled:hover:text-text-2 aria-disabled:active:bg-transparent'
// A link's look: the text colour with its underline at 45 %, full under the pointer.
const LINK =
  'font-medium text-text underline underline-offset-[3px] decoration-1 decoration-text/45 hover:decoration-text'

/** A link inside a sentence: the link's look on plain inline text, kept whole on its line, so
 * the sentence wraps between its own words. A Button or buttonVariants always carries a
 * size (a button's height and padding), which would make the link a box of its own. */
export const textLink = `${LINK} whitespace-nowrap`
const DANGER =
  'border-bad/45 bg-transparent text-bad hover:border-bad/70 hover:bg-[color-mix(in_srgb,var(--bad)_8%,transparent)] active:border-bad active:bg-[color-mix(in_srgb,var(--bad)_8%,transparent)] active:shadow-[inset_0_0_0_1px_var(--bad)] aria-disabled:hover:border-bad/45 aria-disabled:hover:bg-transparent aria-disabled:active:border-bad/45 aria-disabled:active:bg-transparent aria-disabled:active:shadow-none'

const buttonVariants = cva(
  cn(
    // The border is every button's edge, and each variant says what it paints: a line, or
    // nothing (which forced-colors mode still draws).
    'inline-flex shrink-0 items-center justify-center gap-2 whitespace-nowrap rounded-ctl border',
    'text-body font-medium transition-[color,background-color,border-color,box-shadow,filter,scale] ease-out select-none outline-none',
    'active:scale-[0.97] motion-reduce:active:scale-100 aria-disabled:active:scale-100',
    'focus-ring',
    'disabled:pointer-events-none disabled:opacity-45',
    'aria-disabled:cursor-not-allowed aria-disabled:opacity-45',
    '[&_svg]:size-4 [&_svg]:shrink-0',
    // A key hint inside a button is a soft key in the button's own ink.
    '[&_kbd]:bg-current/14 [&_kbd]:text-inherit [&_kbd]:shadow-none',
  ),
  {
    variants: {
      variant: {
        primary:
          'bg-accent text-on-accent border-transparent font-semibold hover:bg-accent-hover active:bg-accent-active aria-disabled:hover:bg-accent aria-disabled:active:bg-accent',
        secondary: SECONDARY,
        outline: SECONDARY,
        icon: GHOST,
        ghost: GHOST,
        danger: DANGER,
        destructive: DANGER,
        'destructive-solid':
          'border-transparent bg-danger-solid text-danger-solid-foreground hover:brightness-110 active:brightness-95 aria-disabled:hover:brightness-100 aria-disabled:active:brightness-100',
        solid:
          'border-transparent bg-text text-canvas hover:bg-[color-mix(in_srgb,var(--text),var(--canvas)_12%)] active:bg-[color-mix(in_srgb,var(--text),var(--canvas)_22%)] aria-disabled:hover:bg-text aria-disabled:active:bg-text',
        link: `h-auto rounded-none border-0 p-0 active:scale-100 ${LINK} aria-disabled:hover:decoration-text/45`,
      },
      size: {
        sm: 'h-7 gap-1.5 px-[11px] text-caption max-md:min-h-11 [&_svg]:size-3.5',
        // The small size without its side padding: a link that starts on the edge of the text
        // above it, or follows the words of its row.
        flush: 'h-7 gap-1.5 px-0 text-caption max-md:min-h-11 [&_svg]:size-3.5',
        md: 'h-[var(--density-control)] px-3.5 max-md:min-h-11',
        base: 'h-[var(--density-control)] px-3.5 max-md:min-h-11',
        lg: 'h-10 px-5 text-body-l max-md:min-h-11',
        // Absolute offsets start inside the 1 px border, so the hit area is 40 px:
        // 4 px (icon) and 6 px (icon-sm) outside the face. That space is reserved
        // in the layout so a later action cannot cover this one's face.
        icon: "relative m-1 size-[var(--density-control)] after:absolute after:-inset-[5px] after:content-[''] max-md:size-11",
        'icon-sm':
          "relative m-1.5 size-7 after:absolute after:-inset-[7px] after:content-[''] max-md:size-11 [&_svg]:size-3.5",
      },
    },
    // A link inside a sentence keeps the line's height on a phone.
    compoundVariants: [{ variant: 'link', className: 'max-md:min-h-0' }],
    defaultVariants: { variant: 'secondary', size: 'base' },
  },
)

export interface ButtonProps
  extends
    ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
  /** Render as the child element (Radix Slot) — e.g. an anchor or router Link. */
  asChild?: boolean
  /** React 19 passes `ref` as an ordinary prop; the spread below forwards it to the element. */
  ref?: Ref<HTMLButtonElement>
  /** Stays on while the engine cannot be reached: a read or a way back, never a change. */
  offlineOk?: boolean
}

export function Button({
  className,
  variant,
  size,
  asChild = false,
  offlineOk = false,
  ...props
}: ButtonProps) {
  const Comp = asChild ? Slot : 'button'
  const gate = useOfflineGate(offlineOk, props)
  // Opening something (a menu, a popover) and a link change nothing: they stay on.
  const off =
    asChild ||
    props['aria-expanded'] !== undefined ||
    props['aria-haspopup'] !== undefined
      ? null
      : gate
  return (
    <Comp
      className={cn(
        buttonVariants({
          variant,
          size: size ?? (variant === 'icon' ? 'icon' : undefined),
        }),
        className,
      )}
      {...props}
      {...(off ? { ...off.attrs, onClick: off.refuse } : null)}
    />
  )
}

export { buttonVariants }
