// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { Kbd } from '@/components/ui/kbd'
import { useCommandKeys } from '@/lib/keybindings/effective'
import { chordKeys } from '@/lib/keybindings/model'
import { cn } from '@/lib/utils'

/** The keys that run a command, at the end of the menu item or the button that does the
 * same: the keys that fire now, a person's own from Settings › Keyboard. Drawn, not
 * read: the name stays its words, and the keyboard help lists every key. Not
 * `DropdownMenuShortcut`: that is a menu's part and draws the keys as one muted text
 * run, where each key here is its own `Kbd` cap, in a menu item and in a button alike.
 * A touch screen has no keys to press, so a coarse pointer does not see them (CONCEPT §8). */
export function CommandKeys({
  command,
  className,
}: {
  command: string
  /** When the keys show, where that is narrower than always (a focused card's). */
  className?: string
}) {
  const keys = chordKeys(useCommandKeys(command))
  if (keys.length === 0) return null
  return (
    <span
      aria-hidden
      data-slot="command-keys"
      className={cn(
        'ms-auto flex shrink-0 gap-1 pointer-coarse:hidden',
        className,
      )}
    >
      {keys.map((key) => (
        <Kbd key={key}>{key.length === 1 ? key.toUpperCase() : key}</Kbd>
      ))}
    </span>
  )
}
