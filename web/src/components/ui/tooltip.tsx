// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import * as TooltipPrimitive from '@radix-ui/react-tooltip'
import { createContext, useContext, type ComponentProps } from 'react'
import { cn } from '@/lib/utils'
import { usePortalContainer } from './portal-container'

const HasTooltipProvider = createContext(false)

/**
 * Tooltip — the tiny on-hover/focus label over Radix Tooltip. Intentionally small:
 * `text-caption`, flat `bg-elevated` chip with a strong hairline and `shadow-md`. A
 * 400ms open delay keeps the UI calm; `skipDelayDuration={0}` so moving between
 * adjacent triggers still re-arms the delay. Radix handles pointer/keyboard focus
 * triggers and ARIA. Wrap the app (or a region) once in `TooltipProvider`; standalone
 * callers (such as unit tests rendering a chip directly) safely self-provide without
 * nesting when a provider is already mounted.
 */

export function TooltipProvider({
  delayDuration = 400,
  skipDelayDuration = 0,
  children,
  ...props
}: ComponentProps<typeof TooltipPrimitive.Provider>) {
  return (
    <HasTooltipProvider.Provider value={true}>
      <TooltipPrimitive.Provider
        delayDuration={delayDuration}
        skipDelayDuration={skipDelayDuration}
        {...props}
      >
        {children}
      </TooltipPrimitive.Provider>
    </HasTooltipProvider.Provider>
  )
}

export function Tooltip(props: ComponentProps<typeof TooltipPrimitive.Root>) {
  const hasProvider = useContext(HasTooltipProvider)
  if (hasProvider) return <TooltipPrimitive.Root {...props} />
  return (
    <TooltipProvider delayDuration={props.delayDuration ?? 200}>
      <TooltipPrimitive.Root {...props} />
    </TooltipProvider>
  )
}

export const TooltipTrigger = TooltipPrimitive.Trigger

/** It flips and shifts to stay inside the window, with a margin from its edge. */
export function TooltipContent({
  className,
  sideOffset = 6,
  collisionPadding = 8,
  ...props
}: ComponentProps<typeof TooltipPrimitive.Content>) {
  const container = usePortalContainer()
  return (
    <TooltipPrimitive.Portal container={container}>
      <TooltipPrimitive.Content
        sideOffset={sideOffset}
        collisionPadding={collisionPadding}
        className={cn(
          'z-50 max-w-xs bg-elevated border border-border-strong rounded-md px-2 py-1',
          'text-caption text-foreground shadow-md',
          'transition-opacity duration-150 ease-out',
          'data-[state=delayed-open]:opacity-100 data-[state=instant-open]:opacity-100 data-[state=closed]:opacity-0',
          className,
        )}
        {...props}
      />
    </TooltipPrimitive.Portal>
  )
}
