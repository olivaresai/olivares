// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE CONSOLE'S KEYBINDINGS, DECLARED.
//
// ⛔ ORDER IS PRECEDENCE. `resolveBinding` takes the LAST matching rule, so a rule that
//    narrows another is written BELOW it. Nothing else decides; there is no specificity
//    score and no per-rule weight to reason about.
//
// ⛔ EVERY ROW HAS A `when` EXCEPT THE SHELL-WIDE ONES, and a `when` nobody supplies is
//    false. That is what keeps `p` from pinning while an operator types a session name,
//    and `Enter` from starting a launch while they are walking the rail.
//
// ⛔ AND THE `g`-SEQUENCES ARE NOT CHORDS, so they are not rules of `KEYBINDINGS`. They
//    are a LEADER SEQUENCE — two keystrokes with a timeout — and each names a registry id,
//    not a path: `shortcuts.tsx` reads the destination from the registry at render time.
//    They are DECLARED here, in `navSequences`, so every key the shell answers is declared
//    in this one file. The documentation page shows both, from their own sources, and
//    says which is which.
import type { KeyRule } from './model'
import { COST_VIEW, FEATURE_VIEWS, type FeatureView } from '@/features/registry'

/** The context keys this table uses. Anything else resolves false. */
export const KEY_CONTEXTS = [
  /** The work rail has keyboard focus. */
  'railFocused',
  /** The shell launcher's field has focus. */
  'launcherFocused',
  /** The sessions work surface is the routed view. */
  'workSurface',
  /** No field has focus, so a bare letter is a command and not text. */
  'outsideField',
  /** Focus is not inside a list surface, so bare `j`/`k` move the tracked row. */
  'outsideList',
  /** The source diff view is on screen and the event is outside a field. */
  'sourceDiff',
  /** A previous opened session is available, outside a modal. */
  'sessionHistory',
  /** Palette results have focus and its query is empty. */
  'paletteRecent',
  /** The approvals queue is on screen, outside a field and outside a modal. */
  'approvalQueue',
  /** The access map is on screen, outside a field, a menu and a modal. */
  'accessMap',
  /** The keyboard is in a terminal of the drawer. */
  'terminalFocused',
  /** Words are selected inside one of the tool's replies in the conversation. */
  'replySelection',
  /** This person may read session folders, and no modal is open. */
  'fileSearch',
] as const

export type KeyContextName = (typeof KEY_CONTEXTS)[number]

/** Which group a command belongs to on the documentation page (the keyboard help and
 * Settings › Keyboard): what it acts on, so a person finds a key where they use it. */
export const KEY_GROUPS = [
  'general',
  'launcher',
  'surface',
  'lists',
  'approvals',
] as const
export type KeyGroup = (typeof KEY_GROUPS)[number]

export const PALETTE_RECENT_COMMANDS: readonly string[] = [
  1, 2, 3, 4, 5, 6,
].map((digit) => `palette.recent${digit}`)

// Named, not inline after `keys:`: the secret scanner's generic-api-key rule joins the
// field name `keys` to a long chord and reads it as a credential.
const PREVIOUS_SESSION_CHORD = 'Mod+Shift+Enter'
const PREVIOUS_TERMINAL_CHORD = 'Alt+Shift+ArrowLeft'
const NEXT_TERMINAL_CHORD = 'Alt+Shift+ArrowRight'
const SCROLL_TOP_CHORD = 'Mod+Shift+Home'
const SCROLL_END_CHORD = 'Mod+Shift+End'
const NEXT_IN_LIST_CHORD = 'Alt+Shift+ArrowDown'
const PREVIOUS_IN_LIST_CHORD = 'Alt+Shift+ArrowUp'

/** A command's group, for the one page that documents the table. */
export const COMMAND_GROUP: Readonly<Record<string, KeyGroup>> = {
  'palette.open': 'general',
  'shell.sidebar': 'general',
  'shell.panel': 'general',
  'ask.open': 'general',
  'session.new': 'general',
  'session.previous': 'general',
  'files.goTo': 'general',
  'files.search': 'general',
  ...Object.fromEntries(
    PALETTE_RECENT_COMMANDS.map((command) => [command, 'general' as const]),
  ),
  'help.toggle': 'general',
  'list.next': 'lists',
  'list.previous': 'lists',
  'launcher.focus': 'launcher',
  'launcher.start': 'launcher',
  'launcher.startBackground': 'launcher',
  'launcher.stash': 'launcher',
  'surface.terminal': 'surface',
  'surface.changes': 'surface',
  'surface.preview': 'surface',
  'surface.model': 'surface',
  'surface.effort': 'surface',
  'surface.access': 'surface',
  'surface.nextPane': 'surface',
  'surface.previousPane': 'surface',
  'surface.openBeside': 'surface',
  'surface.closeBeside': 'surface',
  'terminal.new': 'surface',
  'terminal.close': 'surface',
  'terminal.previous': 'surface',
  'terminal.next': 'surface',
  'terminal.search': 'surface',
  'terminal.links': 'surface',
  'terminal.copy': 'surface',
  'terminal.selectAll': 'surface',
  'terminal.scrollTop': 'surface',
  'terminal.scrollBottom': 'surface',
  'surface.focusBeside': 'surface',
  'surface.nextSession': 'surface',
  'surface.previousSession': 'surface',
  'surface.approve': 'approvals',
  'surface.cite': 'surface',
  'rail.next': 'lists',
  'rail.previous': 'lists',
  'rail.first': 'lists',
  'rail.last': 'lists',
  'rail.open': 'lists',
  'rail.pin': 'lists',
  'rail.undo': 'lists',
  'rail.menu': 'lists',
  'sourceDiff.nextFile': 'surface',
  'sourceDiff.previousFile': 'surface',
  'sourceDiff.nextHunk': 'surface',
  'sourceDiff.previousHunk': 'surface',
  'approvals.approve': 'approvals',
  'approvals.deny': 'approvals',
  'accessMap.fullScreen': 'surface',
}

/**
 * The page a command acts on, for the commands whose only use is on one page. A key for a
 * page this build does not open (the access map is Engineer's) is not printed on the
 * keyboard help: a key that can never fire is noise, and "Enter or leave the full-screen
 * map" reads as a feature Community lacks. Every other command works wherever it is.
 */
export const COMMAND_VIEW: Readonly<Record<string, string>> = {
  'accessMap.fullScreen': 'accessMap',
}

/** Whether the command's page opens here (`listed` is the navigation's own answer), or it
 * has no page of its own. One answer for every place that prints keys. */
export function commandOpens(
  listed: (view: FeatureView) => boolean,
  command: string,
): boolean {
  const id = COMMAND_VIEW[command]
  if (id === undefined) return true
  const view = FEATURE_VIEWS.find((v) => v.id === id)
  return !!view && listed(view)
}

export const KEYBINDINGS: readonly KeyRule[] = [
  // ── shell-wide ────────────────────────────────────────────────────────────
  { command: 'palette.open', keys: 'Mod+k' },
  { command: 'shell.sidebar', keys: 'Mod+b' },
  { command: 'shell.panel', keys: 'Mod+Alt+b' },
  // Ask Olivares: outside a field only, so the chord can never be typed into one; the
  // palette's "Ask Olivares…" opens it from anywhere.
  { command: 'ask.open', keys: 'Alt+Shift+a', when: 'outsideField' },
  // Modified chords, so they work while typing in a field, like the palette. `Mod+p`
  // alone stays the browser's Print.
  { command: 'files.goTo', keys: 'Mod+Alt+p', when: 'fileSearch' },
  { command: 'files.search', keys: 'Mod+Shift+f', when: 'fileSearch' },
  { command: 'help.toggle', keys: '?' },
  { command: 'launcher.focus', keys: '/' },
  // New session (redesign §3.7.13): a bare letter, so only outside a field. `Shift+N`
  // (with another account) waits for the composer's account picker.
  { command: 'session.new', keys: 'n', when: 'outsideField' },
  // List movement: bare `j`/`k` walk the page's list, outside a field and outside a
  // list that answers its own keys.
  { command: 'list.next', keys: 'j', when: 'outsideList' },
  { command: 'list.previous', keys: 'k', when: 'outsideList' },

  // Avoid browser tab/history chords and the launcher's Mod+Enter.
  {
    command: 'session.previous',
    keys: PREVIOUS_SESSION_CHORD,
    when: 'sessionHistory',
  },
  ...PALETTE_RECENT_COMMANDS.map((command, index) => ({
    command,
    keys: String(index + 1),
    when: 'paletteRecent',
  })),

  // ── the launcher, only while its field has focus ──────────────────────────
  { command: 'launcher.start', keys: 'Enter', when: 'launcherFocused' },
  {
    command: 'launcher.startBackground',
    keys: 'Mod+Enter',
    when: 'launcherFocused',
  },
  // Sets the draft aside (the browser's Save is never wanted in a field), or brings back
  // the one set aside when the field is empty.
  { command: 'launcher.stash', keys: 'Mod+s', when: 'launcherFocused' },

  // ── the work surface ──────────────────────────────────────────────────────
  { command: 'surface.terminal', keys: 'Mod+j', when: 'workSurface' },
  { command: 'surface.changes', keys: 'Mod+d', when: 'workSurface' },
  { command: 'surface.preview', keys: 'Mod+Shift+j', when: 'workSurface' },
  { command: 'surface.model', keys: 'Mod+Shift+m', when: 'workSurface' },
  { command: 'surface.effort', keys: 'Mod+Shift+e', when: 'workSurface' },
  { command: 'surface.access', keys: 'Mod+Shift+a', when: 'workSurface' },
  { command: 'surface.nextPane', keys: ']', when: 'workSurface' },
  { command: 'surface.previousPane', keys: '[', when: 'workSurface' },
  { command: 'surface.openBeside', keys: 'Alt+Shift+o', when: 'workSurface' },
  { command: 'surface.closeBeside', keys: 'Alt+Shift+w', when: 'workSurface' },
  {
    command: 'surface.focusBeside',
    keys: 'Alt+Shift+ArrowRight',
    when: 'workSurface',
  },
  // The session next to the open one in the list, from anywhere but a field.
  {
    command: 'surface.nextSession',
    keys: NEXT_IN_LIST_CHORD,
    when: 'workSurface',
  },
  {
    command: 'surface.previousSession',
    keys: PREVIOUS_IN_LIST_CHORD,
    when: 'workSurface',
  },
  // The request in the open conversation, only while all of it is in view.
  { command: 'surface.approve', keys: 'Alt+a', when: 'workSurface' },
  // The words selected in a reply go to the composer as a quote, as their button does.
  { command: 'surface.cite', keys: 'Alt+q', when: 'replySelection' },

  // ── a terminal of the drawer, only while it has the keyboard ──────────────
  { command: 'terminal.new', keys: 'Alt+Shift+n', when: 'terminalFocused' },
  { command: 'terminal.close', keys: 'Alt+Shift+w', when: 'terminalFocused' },
  {
    command: 'terminal.previous',
    keys: PREVIOUS_TERMINAL_CHORD,
    when: 'terminalFocused',
  },
  {
    command: 'terminal.next',
    keys: NEXT_TERMINAL_CHORD,
    when: 'terminalFocused',
  },
  { command: 'terminal.search', keys: 'Mod+Shift+f', when: 'terminalFocused' },
  { command: 'terminal.links', keys: 'Alt+Shift+l', when: 'terminalFocused' },
  { command: 'terminal.copy', keys: 'Mod+Shift+c', when: 'terminalFocused' },
  {
    command: 'terminal.selectAll',
    keys: 'Mod+Shift+a',
    when: 'terminalFocused',
  },
  {
    command: 'terminal.scrollTop',
    keys: SCROLL_TOP_CHORD,
    when: 'terminalFocused',
  },
  {
    command: 'terminal.scrollBottom',
    keys: SCROLL_END_CHORD,
    when: 'terminalFocused',
  },

  // ── the rail, only while it has focus ─────────────────────────────────────
  { command: 'rail.next', keys: 'ArrowDown', when: 'railFocused' },
  { command: 'rail.previous', keys: 'ArrowUp', when: 'railFocused' },
  { command: 'rail.first', keys: 'Home', when: 'railFocused' },
  { command: 'rail.last', keys: 'End', when: 'railFocused' },
  { command: 'rail.open', keys: 'Enter', when: 'railFocused' },
  { command: 'rail.open', keys: 'Space', when: 'railFocused' },
  { command: 'rail.pin', keys: 'p', when: 'railFocused' },
  // Takes back the last archive, snooze, done or unpin while its notice is up.
  { command: 'rail.undo', keys: 'Mod+z', when: 'railFocused' },
  // The row's actions menu, by the two keys a platform's own lists open one with.
  { command: 'rail.menu', keys: 'Shift+F10', when: 'railFocused' },
  { command: 'rail.menu', keys: 'ContextMenu', when: 'railFocused' },
  // The rail walks on `j`/`k` too. These rows sit BELOW the list rows so the rail
  // wins when both contexts are true; an armed `g k` is consumed before either.
  { command: 'rail.next', keys: 'j', when: 'railFocused' },
  { command: 'rail.previous', keys: 'k', when: 'railFocused' },

  // ── source diff, only while that view is listening and the target is not a field
  { command: 'sourceDiff.nextFile', keys: 'Alt+ArrowDown', when: 'sourceDiff' },
  {
    command: 'sourceDiff.previousFile',
    keys: 'Alt+ArrowUp',
    when: 'sourceDiff',
  },
  {
    command: 'sourceDiff.nextHunk',
    keys: 'Alt+ArrowRight',
    when: 'sourceDiff',
  },
  {
    command: 'sourceDiff.previousHunk',
    keys: 'Alt+ArrowLeft',
    when: 'sourceDiff',
  },

  // ── the approvals queue: the open request, outside a field and a modal
  { command: 'approvals.approve', keys: 'a', when: 'approvalQueue' },
  { command: 'approvals.deny', keys: 'd', when: 'approvalQueue' },

  // ── the access map: the graph fills the window, and the same key leaves it
  { command: 'accessMap.fullScreen', keys: 'f', when: 'accessMap' },
]

/** The palette's chord, as the table declares it (Mod+k): no rule, no hint. */
export const PALETTE_KEYS = KEYBINDINGS.find(
  (rule) => rule.command === 'palette.open',
)?.keys

/** Citing the words selected in a reply, as the table declares it (Alt+q). */
export const CITE_KEYS = KEYBINDINGS.find(
  (rule) => rule.command === 'surface.cite',
)?.keys

/** The key that arms a navigation sequence, and how long it stays armed. */
export const NAV_LEADER = 'g'
export const NAV_SEQUENCE_TIMEOUT_MS = 1200

let navSequenceList:
  ReadonlyArray<{ key: string; featureId: string }> | undefined

/**
 * THE `g`-SEQUENCES: letter → registry id. A sequence only fires (and only shows on the
 * documentation page) when the principal may open that view — the sidebar's rule.
 *
 * The five journeys come first, on the letters of redesign §3.7.13: Home, Sessions,
 * Workspaces, AI tools (T), Deploy (D). `d` named Dashboards before the journeys; it moved
 * to `b` so that no destination lost its sequence.
 *
 * Read on first use, never while this module loads: the cost letter follows the registry's
 * COST_VIEW, and this module loads inside the registry's own load through a view's preload
 * (navigation/model.ts navViews says how), where the registry is not built yet.
 */
export function navSequences(): ReadonlyArray<{
  key: string
  featureId: string
}> {
  navSequenceList ??= [
    { key: 'h', featureId: 'home' },
    { key: 's', featureId: 'sessions' },
    { key: 'w', featureId: 'workspaceDashboard' },
    { key: 't', featureId: 'providers' },
    { key: 'd', featureId: 'deploy' },
    { key: 'i', featureId: 'inventory' },
    { key: 'a', featureId: 'automations' },
    { key: 'e', featureId: 'eventing' },
    { key: 'n', featureId: 'alerting' },
    { key: 'o', featureId: 'orchestration' },
    { key: 'c', featureId: 'console' },
    { key: 'p', featureId: 'permissions' },
    { key: 'm', featureId: 'models' },
    ...(COST_VIEW ? [{ key: 'f', featureId: COST_VIEW.id }] : []),
    { key: 'b', featureId: 'dashboards' },
    { key: 'u', featureId: 'audit' },
    { key: 'k', featureId: 'knowledge' },
  ]
  return navSequenceList
}

/** The g+letter navigation map, declared in the keybindings table: letter →
 * registry id. A binding only fires (and only shows in the help overlay) when the
 * operator may open that view — the same visibility rule as the sidebar. The table
 * keeps every edition's bindings; this edition exposes only registered views.
 * Read on first use, not while this module loads (navSequences says why). */
let navShortcutList: ReturnType<typeof navSequences> | undefined
export function navShortcuts(): ReturnType<typeof navSequences> {
  navShortcutList ??= navSequences().filter(({ featureId }) =>
    FEATURE_VIEWS.some((view) => view.id === featureId),
  )
  return navShortcutList
}
