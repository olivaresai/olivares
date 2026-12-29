// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import type { RunDTO } from '@/lib/api/sessions/types'
import { folderNamesOf } from './folder-names'
import { namedByTheirPerson } from './overseen-name'

const RUN: RunDTO = {
  process_state: 'running',
  peers: [],
  reads_conversation: true,
  reads_agent_transcripts: false,
  run_ref: 'run-a',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'running',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: true,
  critical: false,
  provider_driver: 'claude',
  workspace_path: '/srv/storefront-web',
  acts_for: { kind: 'user', user_id: 'u-me' },
}
const theirs: RunDTO = {
  ...RUN,
  run_ref: 'run-b',
  title: 'the words of their first message',
  acts_for: { kind: 'user', user_id: 'u-liam', name: 'Liam Foster' },
}

describe('what a list calls another person’s session', () => {
  it('is that person and the folder, never a phrase cut from their message', () => {
    const [run] = namedByTheirPerson([theirs], 'u-me')
    expect(run!.title).toBe('Liam Foster, storefront-web')
  })

  it('is that person and their personal folder, never the account id that names it', () => {
    const names = folderNamesOf([], 'u-me', {
      myFiles: 'My files',
      personal: 'Personal folder',
    })
    const [run] = namedByTheirPerson(
      [{ ...theirs, workspace_path: '/var/lib/olivares/personal/t-1/u-liam' }],
      'u-me',
      names,
    )
    expect(run!.title).toBe('Liam Foster, Personal folder')
  })

  it('is the name a person typed, when there is one, and drops any message-cut title', () => {
    const named = { ...theirs, name: 'Release checks' }
    expect(namedByTheirPerson([named], 'u-me')).toEqual([
      { ...named, title: undefined },
    ])
  })

  it('leaves the viewer’s own sessions and the ones no person launched as they are', () => {
    const own = { ...RUN, title: 'my words' }
    const nobodys = { ...RUN, acts_for: undefined, title: 'a schedule' }
    const [first, second] = namedByTheirPerson([own, nobodys], 'u-me')
    expect(first).toBe(own)
    expect(second).toBe(nobodys)
  })

  it('keeps no title when the engine names neither the person nor the folder', () => {
    const [run] = namedByTheirPerson(
      [
        {
          ...theirs,
          workspace_path: undefined,
          acts_for: { kind: 'user', user_id: 'u-liam' },
        },
      ],
      'u-me',
    )
    expect(run!.title).toBeUndefined()
  })
})
