// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The "/" list: what the person saved and what the tool reports, in named groups.
import { describe, expect, it } from 'vitest'
import type { TFunction } from 'i18next'
import type { MenuCommand } from '@/components/layout/slash-menu-model'
import { mentionGroups, slashGroups } from './slash-groups'
import type { QuickCommand } from './quick-commands-api'

// Its keys are enough here: the words are held where the list is drawn.
const t = ((key: string) =>
  key.replace('sessions:quick.menu.', '')) as TFunction

const command = (name: string, source: string, kind = 'command') =>
  ({ name, source, kind, description: '' }) as MenuCommand
const saved = (name: string, prompt = 'Do it.') =>
  ({ id: name, name, prompt, version: 1 }) as QuickCommand

const groups = (over: Partial<Parameters<typeof slashGroups>[1]> = {}) =>
  slashGroups(t, {
    commands: [],
    own: [],
    shared: [],
    folder: 'accounting',
    tool: 'claude',
    query: '',
    canSave: false,
    ...over,
  }).map((g) => [g.key, g.items.map((e) => e.title)])

describe('slashGroups', () => {
  it('reads what the person saved first, then the tool by where each comes from', () => {
    expect(
      groups({
        commands: [
          command('Explore', '', 'agent'),
          command('compact', 'built-in'),
          command('mine', 'user'),
          command('ours', 'project'),
          command('lint', 'plugin'),
        ],
        own: [saved('Weekly')],
        shared: [saved('Books')],
        canSave: true,
      }),
    ).toEqual([
      ['own', ['Weekly']],
      ['folder', ['Books']],
      ['project', ['/ours']],
      ['user', ['/mine']],
      ['plugin', ['/lint']],
      ['built-in', ['/compact']],
      ['agent', ['@agent-Explore']],
      ['acts', ['save', 'manage']],
    ])
  })

  it('keeps a source it has no word for under the others, never its raw name', () => {
    expect(groups({ commands: [command('policy', 'managed')] })).toEqual([
      ['other', ['/policy']],
    ])
  })

  it('puts the group with the best match first once something is typed', () => {
    expect(
      groups({
        commands: [command('review', 'built-in')],
        own: [saved('Weekly review')],
        query: 'rev',
      })[0],
    ).toEqual(['built-in', ['/review']])
  })

  it("keeps the tool's command typed in full ahead of a saved prompt of that name", () => {
    expect(
      groups({
        commands: [command('review', 'built-in')],
        own: [saved('review')],
        query: 'review',
      }),
    ).toEqual([
      ['built-in', ['/review']],
      ['own', ['review']],
    ])
  })

  it('offers no saving where the saved prompts could not be read or changed', () => {
    expect(groups()).toEqual([])
  })

  it('lists what "@" finds under no name', () => {
    expect(mentionGroups([])).toEqual([])
    expect(mentionGroups([command('README.md', '')])).toHaveLength(1)
  })
})
