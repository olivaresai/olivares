// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

/** A named console URL-state snapshot returned by the consoleviews module. */
export interface SavedView {
  id: string
  feature_id: string
  name: string
  description?: string
  /** The server accepts any JSON object. Consumers must validate values before use. */
  params: Record<string, unknown>
  owner: string
  shared: boolean
  mine: boolean
  created_at: string
  updated_at: string
}

export interface SavedViewInput {
  feature_id: string
  name: string
  description?: string
  params: Record<string, string>
  shared: boolean
}

export interface SavedViewsResponse {
  items: SavedView[]
}

/** A starred console page: a registry view id, or the Settings utility. */
export interface FavoriteLink {
  kind: 'feature' | 'utility'
  id: string
}

export interface FavoritesResponse {
  favorites: FavoriteLink[]
  /** False until the user saves favorites for the first time. */
  stored: boolean
  updated_at?: string
}

/** The person's interface state on the engine. Omitted fields retain their saved values. */
/**
 * A weekly window, in the person's own time zone, when the engine sends them no
 * browser or email notification; days are 0 (Sunday) to 6 (Saturday).
 */
export interface QuietHours {
  enabled: boolean
  /** 24-hour HH:MM. */
  start: string
  end: string
  /** An IANA time zone. */
  time_zone: string
  days: number[]
}

export interface UiState {
  /** Preference keys merge; null deletes a key. */
  preferences?: Record<string, string | null>
  sidebar?: 'full' | 'rail'
  show_edition_badge?: boolean
  /** Panel widths in px by pane id. A save merges the panes it names; 0 puts a pane back to its default. */
  pane_widths?: Record<string, number>
  /** Replaced whole when named, kept when not. */
  quiet_hours?: QuietHours
}

export interface UiStateResponse extends Partial<Omit<UiState, 'preferences'>> {
  preferences?: Record<string, string>
  /** False until the person changes the state for the first time. */
  stored: boolean
  updated_at?: string
}
