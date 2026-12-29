// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { TFunction } from 'i18next'
import {
  commandLabel,
  filterCommands,
  type MenuCommand,
} from '@/components/layout/slash-menu-model'
import { toolName } from '@/lib/api/sessions/engine-tools'
import type { QuickCommand } from './quick-commands-api'

/** The groups of the "/" menu, in the order they are read with nothing typed: what the person
 * saved, then what the tool reports, by where it says each comes from. */
const ORDER = [
  'own',
  'folder',
  'project',
  'user',
  'plugin',
  'built-in',
  'other',
  'agent',
]
const REPORTED = new Set<string>(['project', 'user', 'plugin', 'built-in'])

/** One entry: what it reads, what it is for the match, and what choosing it does besides
 * typing the tool's command (`act`). */
const entry = (
  group: string,
  title: string,
  command: MenuCommand,
  act?: 'saved' | 'save' | 'manage',
) => ({ group, title, command, act })

/**
 * The "/" menu for what is typed: the saved prompts and the tool's commands that match, under
 * the name of where each comes from. Inside a group the order is the tool's, best match first;
 * with something typed, the group with the best match is the first one. A command of the tool
 * typed in full stays ahead of a saved prompt of the same name: Enter then sends it.
 */
export function slashGroups(
  t: TFunction,
  {
    commands,
    own,
    shared,
    folder,
    tool,
    query,
    canSave,
  }: {
    commands: readonly MenuCommand[]
    own: readonly QuickCommand[]
    shared: readonly QuickCommand[]
    /** The folder's name, for its saved prompts. */
    folder: string
    tool: string
    query: string
    /** The person's own saved prompts were read and may be changed: saving and managing them
     * are the last entries. */
    canSave: boolean
  },
) {
  const typed = query.toLowerCase()
  const saved = (list: readonly QuickCommand[], group: string) =>
    list.map((c) =>
      entry(
        group,
        c.name,
        {
          name: c.name,
          description: c.prompt.replace(/\s+/g, ' ').trim(),
          source: '',
          kind: 'command',
          insert_text: c.prompt,
        },
        'saved',
      ),
    )
  const reported = commands.map((command) =>
    entry(
      command.kind === 'agent'
        ? 'agent'
        : // A newer tool may name a source this console has no word for.
          REPORTED.has(command.source)
          ? command.source
          : 'other',
      commandLabel(command),
      command,
    ),
  )
  const inFull = (e: (typeof reported)[number]) =>
    e.command.kind !== 'agent' && e.command.name.toLowerCase() === typed
  const entries = [
    ...reported.filter(inFull),
    ...saved(own, 'own'),
    ...saved(shared, 'folder'),
    ...reported.filter((e) => !inFull(e)),
  ]
  const entryOf = new Map<MenuCommand, (typeof entries)[number]>(
    entries.map((e) => [e.command, e]),
  )
  const ranked = filterCommands(
    entries.map((e) => e.command),
    query,
  ).map((command) => entryOf.get(command)!)
  const found = [...new Set(ranked.map((e) => e.group))]
  if (!typed) found.sort((a, b) => ORDER.indexOf(a) - ORDER.indexOf(b))
  const acts = (['save', 'manage'] as const)
    .map((act) => {
      const title = t(`sessions:quick.menu.${act}`)
      return entry(
        'acts',
        title,
        { name: title, description: '', source: '', kind: 'command' },
        act,
      )
    })
    .filter((e) => canSave && e.title.toLowerCase().includes(typed))
  return [
    ...found.map((group) => ({
      key: group,
      label: t(`sessions:quick.menu.${group}`, {
        folder,
        tool: toolName(tool),
      }),
      items: ranked.filter((e) => e.group === group),
    })),
    ...(acts.length > 0 ? [{ key: 'acts', label: '', items: acts }] : []),
  ]
}

/** What "@" lists, as one unnamed group: files, folders and sessions are told apart by their
 * own words. */
export function mentionGroups(commands: readonly MenuCommand[]) {
  return [
    {
      key: 'mention',
      label: '',
      items: commands.map((command) =>
        entry('mention', commandLabel(command), command),
      ),
    },
  ].filter((g) => g.items.length > 0)
}
