// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// EVERY SHORTCUT SHOWS BESIDE ITS ACTION ( row 3). The table declares every key the
// console answers. This census makes each one say where a person SEES it: in the control or
// menu item that does the same, or why no such control exists. A key added to the table
// without an answer here fails the first case; an answer whose drawing was removed from the
// source fails the second.
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { commandOpens, KEYBINDINGS } from './table'

const SRC = resolve(__dirname, '../..')

/** The command → the file that draws its keys beside the control, and what in that file
 * draws them. A tooltip (`IconTip command`, a `title`) counts: it is how an icon button
 * names its keys. */
const SHOWN: Record<string, readonly [file: string, drawn: RegExp]> = {
  'palette.open': [
    'components/layout/sidebar.tsx',
    /useCommandKeys\('palette\.open'\)/,
  ],
  'shell.sidebar': [
    'components/layout/sidebar.tsx',
    /useCommandKeys\('shell\.sidebar'\)/,
  ],
  'shell.panel': [
    'features/sessions/work-surface.tsx',
    /command="shell\.panel"/,
  ],
  'ask.open': ['components/layout/command-menu.tsx', /keysOf\('ask\.open'\)/],
  'files.goTo': [
    'components/layout/command-menu.tsx',
    /command: 'files\.goTo'/,
  ],
  'files.search': [
    'components/layout/command-menu.tsx',
    /command: 'files\.search'/,
  ],
  'session.new': [
    'components/layout/command-menu.tsx',
    /keysOf\('session\.new'\)/,
  ],
  'help.toggle': [
    'components/layout/user-menu.tsx',
    /<CommandKeys command="help\.toggle"/,
  ],
  'launcher.stash': [
    'components/layout/work-composer.tsx',
    /useCommandKeys\('launcher\.stash'\)/,
  ],
  'launcher.start': [
    'components/layout/work-composer.tsx',
    /chordHint\('Mod\+Enter', keyName\)/,
  ],
  'launcher.startBackground': [
    'components/layout/work-composer.tsx',
    /chordHint\('Mod\+Enter', keyName\)/,
  ],
  'surface.terminal': [
    'features/sessions/terminal-drawer.tsx',
    /<CommandKeys command="surface\.terminal"/,
  ],
  'surface.changes': [
    'features/sessions/session-context-pane.tsx',
    /<KeyedTab command="surface\.changes"/,
  ],
  'surface.preview': [
    'features/sessions/session-context-pane.tsx',
    /<KeyedTab command="surface\.preview"/,
  ],
  'surface.model': [
    'components/layout/work-composer.tsx',
    /useCommandKeys\('surface\.model'\)/,
  ],
  'surface.effort': [
    'components/layout/work-composer.tsx',
    /useCommandKeys\('surface\.effort'\)/,
  ],
  'surface.access': [
    'components/layout/work-composer.tsx',
    /useCommandKeys\('surface\.access'\)/,
  ],
  'surface.openBeside': [
    'features/sessions/work-rail.tsx',
    /command="surface\.openBeside"/,
  ],
  'surface.approve': [
    'features/sessions/conversation-approval.tsx',
    /command="surface\.approve"/,
  ],
  'surface.cite': [
    'features/sessions/selection-cite.tsx',
    /useCommandKeys\('surface\.cite'\)/,
  ],
  'rail.undo': [
    'features/sessions/list-undo.tsx',
    /<CommandKeys command="rail\.undo"/,
  ],
  'approvals.approve': [
    'features/governance/approval-detail.tsx',
    /<CommandKeys command="approvals\.approve"/,
  ],
  'approvals.deny': [
    'features/governance/approval-detail.tsx',
    /<CommandKeys command="approvals\.deny"/,
  ],
  'rail.pin': [
    'features/sessions/thread-header.tsx',
    /<CommandKeys command="rail\.pin"/,
  ],
  'surface.closeBeside': [
    'features/sessions/work-surface.tsx',
    // Both buttons that close the second session: the pane's and the strip's.
    /(command="surface\.closeBeside"[\s\S]*){2}/,
  ],
  'surface.focusBeside': [
    'features/sessions/work-surface.tsx',
    /<CommandKeys\s+command="surface\.focusBeside"/,
  ],
  'rail.menu': ['features/sessions/work-rail.tsx', /command="rail\.menu"/],
  'accessMap.fullScreen': [
    'features/access-map/access-map-view.tsx',
    /<CommandKeys command="accessMap\.fullScreen"/,
  ],
  'terminal.search': [
    'features/sessions/session-terminal.tsx',
    /<CommandKeys command="terminal\.search"/,
  ],
  'terminal.copy': [
    'features/sessions/session-terminal.tsx',
    /<CommandKeys command="terminal\.copy"/,
  ],
  'terminal.selectAll': [
    'features/sessions/session-terminal.tsx',
    /<CommandKeys command="terminal\.selectAll"/,
  ],
  'terminal.links': [
    'features/sessions/session-terminal.tsx',
    /<CommandKeys command="terminal\.links"/,
  ],
  'terminal.scrollBottom': [
    'features/sessions/session-terminal.tsx',
    /<CommandKeys command="terminal\.scrollBottom"/,
  ],
  'terminal.new': [
    'features/sessions/session-terminal.tsx',
    /command="terminal\.new"/,
  ],
  'terminal.close': [
    'features/sessions/session-terminal.tsx',
    /command="terminal\.close"/,
  ],
}

/** The commands with no control or menu item of their own: they move focus or a
 * selection, or act on the row that has focus. The keyboard help and Settings › Keyboard
 * list every one. */
const KEYS_ONLY: Record<string, string> = {
  'launcher.focus': 'moves focus into the composer; there is no button for it',
  'list.next': 'moves the tracked row of a list',
  'list.previous': 'moves the tracked row of a list',
  'session.previous': 'returns to the previously opened session; no control',
  'surface.nextPane': 'steps the side pane tabs, which are their own controls',
  'surface.previousPane':
    'steps the side pane tabs, which are their own controls',
  'surface.nextSession':
    'steps to the next row of the sessions rail, each row its own item; no next button',
  'surface.previousSession':
    'steps to the previous row of the sessions rail, each row its own item; no previous button',
  'terminal.previous': 'steps the terminal tabs, which are their own controls',
  'terminal.next': 'steps the terminal tabs, which are their own controls',
  'terminal.scrollTop':
    'its menu offers «Jump to latest» only, which shows its own keys',
  'rail.next': 'moves within the focused rail row list',
  'rail.previous': 'moves within the focused rail row list',
  'rail.first': 'moves within the focused rail row list',
  'rail.last': 'moves within the focused rail row list',
  'rail.open': 'opens the focused rail row, which is itself the control',
  'sourceDiff.nextFile':
    'steps the changed-files listbox, which has no next button of its own',
  'sourceDiff.previousFile':
    'steps the changed-files listbox, which has no previous button of its own',
  'sourceDiff.nextHunk':
    'scrolls the diff by hunk; the diff has no hunk buttons',
  'sourceDiff.previousHunk':
    'scrolls the diff by hunk; the diff has no hunk buttons',
}

/** The keys this tree draws. A key whose page this console does not register is printed
 * nowhere (`commandOpens`): the access map is Engineer's, and the Community export withholds
 * the file that draws its key. A tree that holds the edition folders draws every one. */
const DRAWN = Object.entries(SHOWN).filter(
  ([command]) => HOLDS_EDITION_FOLDERS || commandOpens(() => true, command),
)

const commands = [...new Set(KEYBINDINGS.map((rule) => rule.command))].sort()
const PALETTE_RECENT = /^palette\.recent[1-6]$/

describe('every key the console answers shows beside its action', () => {
  it('has an answer for every command of the table, and only one', () => {
    for (const command of commands) {
      if (PALETTE_RECENT.test(command)) continue // the digit is drawn on the palette row
      const answers = [command in SHOWN, command in KEYS_ONLY].filter(Boolean)
      expect(
        answers,
        `${command}: shown or keys-only, exactly one`,
      ).toHaveLength(1)
    }
    for (const command of [...Object.keys(SHOWN), ...Object.keys(KEYS_ONLY)])
      expect(commands, `${command} is not in the table`).toContain(command)
  })

  it.each(DRAWN)(
    '%s is drawn beside its control',
    (_command, [file, drawn]) => {
      expect(readFileSync(resolve(SRC, file), 'utf8')).toMatch(drawn)
    },
  )

  it('says why a keys-only command has no control', () => {
    for (const [command, reason] of Object.entries(KEYS_ONLY))
      expect(reason.length, command).toBeGreaterThan(10)
  })
})
