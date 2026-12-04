// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import * as CheckboxPrimitive from '@radix-ui/react-checkbox'
import { Check } from 'lucide-react'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'
import { useOfflineGate } from './offline-actions'

/**
 * Checkbox — Radix checkbox with a crisp lucide Check glyph: an 18 px box with a 1.5 px
 * control-boundary edge (3:1) when unchecked; checked and indeterminate are the ink with the
 * canvas check and an ink edge, as the switch is when on: a value is the person's choice, and
 * orange is not a selection ( V15). Focus is the 2 px outline ring.
 * A checkbox that cannot act is faded to 45 %. Supports the indeterminate state Radix exposes
 * (`checked="indeterminate"`), which renders the same fill (callers can swap the glyph if they
 * need a dash).
 */
export function Checkbox({
  className,
  offlineOk,
  ...props
}: ComponentProps<typeof CheckboxPrimitive.Root> & {
  /** Stays on while the engine cannot be reached: a selection or a view-only choice. */
  offlineOk?: boolean
}) {
  // A checkbox is a write when it applies instantly or fills a form that only a write submits:
  // off while the engine cannot be reached, unless the caller says it only selects.
  const gate = useOfflineGate(offlineOk, props)
  return (
    <CheckboxPrimitive.Root
      data-slot="checkbox"
      className={cn(
        'peer relative size-[18px] shrink-0 rounded-[5px] border-[1.5px] border-ctl-border bg-surface',
        // WCAG 2.2 SC 2.5.8 Target Size (Min): the visual box stays 18 px but a
        // transparent ::before extends the pointer target to 25x25 CSS px: 5 px past the
        // 15 px inside the edge (the pseudo-element belongs to the control, so clicks on
        // it toggle it).
        "before:absolute before:-inset-[5px] before:content-['']",
        'transition-[background-color,border-color] ease-out outline-none',
        'focus-ring',
        'data-[state=checked]:border-text data-[state=checked]:bg-text data-[state=checked]:text-canvas',
        'data-[state=indeterminate]:border-text data-[state=indeterminate]:bg-text data-[state=indeterminate]:text-canvas',
        'disabled:pointer-events-none disabled:opacity-45',
        'aria-disabled:cursor-not-allowed aria-disabled:opacity-45',
        className,
      )}
      {...props}
      {...(gate ? { ...gate.attrs, onClick: gate.refuse } : null)}
    >
      <CheckboxPrimitive.Indicator
        data-slot="checkbox-indicator"
        className="flex items-center justify-center text-current"
      >
        <Check className="size-3 stroke-[3]" />
      </CheckboxPrimitive.Indicator>
    </CheckboxPrimitive.Root>
  )
}
