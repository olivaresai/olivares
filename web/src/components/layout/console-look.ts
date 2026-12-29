// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { createContext, type ComponentType, type ReactNode } from 'react'

/** Where the console shows its brand: the head of the navigation, the bare mark (the navigation
 * folded, a phone's bar) and the public pages. */
export type BrandPlace = 'navigation' | 'mark' | 'public'

/** The look an administrator gives every page of the console, the public ones included
 * (features/extensions.ts CONSOLE_LOOK). */
export interface ConsoleLook {
  /** Called once, by the root of every page: it applies the look, and returns the title they
   * gave this server. */
  readonly useLook: () => string | undefined
  /** What stands at a place of the brand; `children` is the product's own there. */
  readonly Brand: ComponentType<{
    place: BrandPlace
    className?: string
    children: ReactNode
  }>
}

/** The look, from the root of every page to the places of the brand (ConsoleBrand). */
export const LookContext = createContext<ConsoleLook | undefined>(undefined)
