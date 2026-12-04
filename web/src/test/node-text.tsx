// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'

/** The nodes a mocked API took in place of a string (a notice's action label), drawn
 * into a detached element so a test can say what is first and what follows: its text
 * as a person reads it, and the keys drawn after it. */
export function labelNodes(node: ReactNode): HTMLElement {
  const host = document.createElement('span')
  host.innerHTML = renderToStaticMarkup(<>{node}</>)
  return host
}
