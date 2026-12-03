// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

/**
 * Where the toaster lives. A dialog is the platform's modal, in the top layer, which paints over the
 * page: a toast left in the body would sit dimmed under the dialog's backdrop. The toaster renders
 * into ONE host element for the life of the app (a React portal does not care where its container is
 * attached), and this module moves that element: into the layer of the innermost open dialog while
 * there is one, back to the body when the last one closes. A toast is therefore never remounted or
 * lost, one raised as a dialog closes survives it, and inside the dialog it is above the backdrop, not
 * inert, and not hidden from a screen reader.
 */
let host: HTMLElement | null = null
const layers: HTMLElement[] = []

function place() {
  if (!host) return
  const parent = layers.at(-1) ?? document.body
  if (host.parentElement !== parent) parent.appendChild(host)
}

/** The one element the toaster renders into. */
export function toastHost(): HTMLElement {
  if (!host) {
    host = document.createElement('div')
    host.dataset.slot = 'toast-host'
    // It holds a fixed-position region and takes no room of its own.
    host.style.display = 'contents'
  }
  place()
  return host
}

/** A dialog's layer is open: toasts go inside it. Later layers are above earlier ones. */
export function raiseToasts(layer: HTMLElement) {
  layers.push(layer)
  place()
}

/** A dialog's layer is closing: toasts go to the layer under it, or the body. */
export function lowerToasts(layer: HTMLElement) {
  const at = layers.lastIndexOf(layer)
  if (at >= 0) layers.splice(at, 1)
  place()
}
