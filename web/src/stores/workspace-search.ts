// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { create } from 'zustand'

/** Finding a file by name, or lines inside the files by content. */
export type WorkspaceSearchMode = 'name' | 'content'

/** Open state of the file search dialog, shared by its keys and the command palette. */
interface WorkspaceSearchState {
  open: boolean
  mode: WorkspaceSearchMode
  /** The control focus goes back to on close. A DOM node, so it is never persisted. */
  opener: HTMLElement | null
  /** Open in this mode. A caller closing another dialog passes the control that opened it. */
  show: (mode: WorkspaceSearchMode, opener?: HTMLElement | null) => void
  close: () => void
}

function focusedElement(): HTMLElement | null {
  const el = document.activeElement
  return el instanceof HTMLElement && el !== document.body ? el : null
}

export const useWorkspaceSearchStore = create<WorkspaceSearchState>((set) => ({
  open: false,
  mode: 'name',
  opener: null,
  show: (mode, opener) =>
    set({ open: true, mode, opener: opener ?? focusedElement() }),
  close: () => set({ open: false }),
}))
