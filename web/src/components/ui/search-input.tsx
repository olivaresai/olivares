// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { Search } from 'lucide-react'
import { cn } from '@/lib/utils'
import { Input, type InputProps } from './input'

/**
 * SearchInput — the find-in-a-list field: an Input of type search with the magnifier at its
 * leading edge. `className` places the field (its width); the field itself keeps the Input's
 * look. Name it with `aria-label` or a label, as any Input.
 */
export function SearchInput({ className, ...props }: Omit<InputProps, 'type'>) {
  return (
    <div className={cn('relative', className)}>
      <Search
        className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground"
        aria-hidden
      />
      <Input type="search" autoComplete="off" {...props} className="pl-9" />
    </div>
  )
}
