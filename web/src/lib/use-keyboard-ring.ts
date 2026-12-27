// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useState } from 'react'

// A browser matches `:focus-visible` on a text field however it was focused, so a field
// that is calm under the pointer has to know which of the two the person last used.
let keyboard = false
if (typeof document !== 'undefined') {
  document.addEventListener('keydown', () => (keyboard = true), true)
  document.addEventListener('pointerdown', () => (keyboard = false), true)
}

/**
 * For a bare field whose frame draws its focus, and only the keyboard's: `ring` is the
 * frame's class, there while a field the person reached with the keyboard has focus
 * (WCAG 2.2 SC 2.4.7). Spread `field` on the field.
 */
export function useKeyboardRing() {
  const [on, setOn] = useState(false)
  return {
    ring: on ? 'focus-within-ring' : undefined,
    field: {
      onFocus: () => setOn(keyboard),
      onBlur: () => setOn(false),
      // Pressed by pointer while it already has focus: calm, as when the pointer gives it.
      onPointerDown: () => setOn(false),
    },
  }
}
