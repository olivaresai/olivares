// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE NAME OF AN ICON BUTTON, SHOWN. An icon button carries its name in `aria-label` for a
// screen reader and in a tooltip for everyone else, on hover and on keyboard focus, with
// the keys that do the same when it has any (the person's own, `CommandKeys`). A
// button that is disabled cannot take focus, so its REASON rides on a focusable span around
// it: the tooltip is then reachable by keyboard too.
import type { ReactElement } from 'react'
import { CommandKeys } from '@/components/layout/command-keys'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'

export function IconTip({
  label,
  command,
  children,
}: {
  label: string
  /** The keybinding command the button does, whose keys the tooltip shows beside the name. */
  command?: string
  children: ReactElement
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>{children}</TooltipTrigger>
      <TooltipContent>
        {command ? (
          <span className="flex items-center gap-2">
            {label}
            <CommandKeys command={command} />
          </span>
        ) : (
          label
        )}
      </TooltipContent>
    </Tooltip>
  )
}

/** A disabled control with its reason: focusable, so a keyboard reaches the words. */
export function DisabledTip({
  reason,
  children,
}: {
  reason: string
  children: ReactElement
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <span
          tabIndex={0}
          data-slot="disabled-tip"
          className="inline-flex rounded-ctl outline-none focus-ring"
        >
          {children}
          <span className="sr-only">{reason}</span>
        </span>
      </TooltipTrigger>
      <TooltipContent>{reason}</TooltipContent>
    </Tooltip>
  )
}
