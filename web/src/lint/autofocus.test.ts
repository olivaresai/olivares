// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// `autoFocus` MOVES FOCUS ONLY WHEN A PERSON ASKED FOR WHAT HOLDS IT (WCAG 2.4.3).
//
// On a page that has just loaded it skips the page's heading and landmarks for a screen
// reader. It is right in a dialog, a menu, an editor a person opened, and the one field of a
// single-purpose sign-in page. `jsx-a11y/no-autofocus` is the same rule in the linter; this
// test reads the same list, so the two cannot disagree: every file that sets it is listed with
// why, and a new file is a row added in a review.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { stripComments, walk } from '@/test/empty-state-census'

const SRC = resolve(__dirname, '..')

// The list lives in eslint-rules/autofocus-allowed.json, beside the rule that reads it: the
// ESLint config turns `jsx-a11y/no-autofocus` off for exactly these files, and this test holds
// that no other file sets the attribute.
const MAY_AUTOFOCUS: Readonly<Record<string, string>> = JSON.parse(
  readFileSync(resolve(SRC, '../eslint-rules/autofocus-allowed.json'), 'utf8'),
)

// Folders `ci/edition-paths.tsv` places above Community. The Community export withholds them,
// so a row naming a file there is checked only in a tree that holds the folder; every other
// row must name a file that is there.
const WITHHELD_FROM_COMMUNITY: readonly string[] = ['features/communications/']

// `focusOnMount` (lib/focus-on-mount.ts) focuses a field once, when it mounts. It is not the
// attribute, so the lint does not see it; this list does. Each row is a control that mounts
// after a person's own action (opening an editor, starting a sign-in, pressing New channel),
// never a page at load. A page that wrote `ref={focusOnMount}` would be a row added in review.
const MAY_FOCUS_ON_MOUNT: Readonly<Record<string, string>> = {
  'components/layout/work-composer-queue.tsx': 'the edit a person started',
  'features/agentops/provider-account-metadata.tsx':
    'the metadata form, once editing starts',
  'features/communications/channel-create-form.tsx':
    'the form, once New channel is pressed',
  'features/first-hour/first-hour.tsx':
    'the sign-in code field, once the sign-in is started',
  'features/first-hour/key-instead.tsx': 'the field a person asked for',
  'features/sessions/quick-commands-dialog.tsx':
    'the quick command editor and inline delete confirmation a person opened',
  'features/sessions/session-scripts.tsx': 'the script editor a person opened',
  'features/sessions/session-terminal.tsx': 'the rename and search fields',
  'features/vault/item-form.tsx': 'the form a person opened',
}

describe('autoFocus', () => {
  it('is set only by the files listed above', () => {
    const extra: string[] = []
    for (const file of walk(SRC, ['.tsx'])) {
      if (/\.test\.tsx$/.test(file)) continue
      const rel = relative(SRC, file).split('\\').join('/')
      if (/\bautoFocus\b/.test(stripComments(readFileSync(file, 'utf8'))))
        if (!(rel in MAY_AUTOFOCUS)) extra.push(rel)
    }
    expect(extra).toEqual([])
  })

  it('lists no file that does not set it, so a row cannot outlive its use', () => {
    const unused = Object.keys(MAY_AUTOFOCUS)
      .filter(
        (rel) =>
          HOLDS_EDITION_FOLDERS ||
          !WITHHELD_FROM_COMMUNITY.some((folder) => rel.startsWith(folder)),
      )
      .filter(
        (rel) =>
          !/\bautoFocus\b/.test(
            stripComments(readFileSync(resolve(SRC, rel), 'utf8')),
          ),
      )
    expect(unused).toEqual([])
  })

  it('is listed only for a file that holds a dialog: the owner’s rule is dialogs only', () => {
    const outside = Object.keys(MAY_AUTOFOCUS).filter(
      (rel) =>
        !/<(?:DialogContent|AlertDialogContent|SheetContent)\b/.test(
          readFileSync(resolve(SRC, rel), 'utf8'),
        ),
    )
    expect(outside).toEqual([])
  })

  it('moves focus on no sign-in or setup page at load, and on no inline editor', () => {
    for (const rel of [
      'app/pages/setup.tsx',
      'app/pages/accept-invite.tsx',
      'app/pages/choose-password.tsx',
      'features/identity/totp-login.tsx',
      'features/vault/item-form.tsx',
      'features/sessions/session-terminal.tsx',
      'features/first-hour/key-instead.tsx',
      'features/first-hour/first-hour.tsx',
    ])
      expect(
        stripComments(readFileSync(resolve(SRC, rel), 'utf8')),
        rel,
      ).not.toMatch(/\bautoFocus\b/)
  })

  it('is taken on mount only by the files listed: a ref cannot walk round the autoFocus rule', () => {
    const users: string[] = []
    for (const file of walk(SRC, ['.ts', '.tsx'])) {
      if (/\.test\.tsx?$/.test(file)) continue
      const rel = relative(SRC, file).split('\\').join('/')
      if (
        /@\/lib\/focus-on-mount\b/.test(
          stripComments(readFileSync(file, 'utf8')),
        )
      )
        users.push(rel)
    }
    const listed = Object.keys(MAY_FOCUS_ON_MOUNT).filter(
      (rel) =>
        HOLDS_EDITION_FOLDERS ||
        !WITHHELD_FROM_COMMUNITY.some((folder) => rel.startsWith(folder)),
    )
    expect(users.sort()).toEqual(listed.sort())
  })

  it('moves focus on no page at load: the folder pill and Home take no autoFocus', () => {
    for (const rel of [
      'features/first-hour/start-pills.tsx',
      'features/home/your-folders.tsx',
    ])
      expect(
        stripComments(readFileSync(resolve(SRC, rel), 'utf8')),
        rel,
      ).not.toMatch(/\bautoFocus\b/)
  })
})
