// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import {
  RAIL_ROWS_PER_GROUP,
  aliveSessions,
  openSessions,
  ownSources,
  railFolderRefs,
  railGroups,
} from './session-rail-model'

describe('observed sessions of one tool in the rail', () => {
  const observed = (ref: string) =>
    ({
      session_ref: ref,
      live_ref: `lr-${ref}`,
      attribution: 'legacy',
      cc_state: 'active',
      provider: 'claude',
      current_action: 'Read',
      current_resource: 'src/main.go',
      first_event_at: '2026-10-15T10:00:00Z',
      last_event_at: '2026-10-15T10:01:00Z',
    }) as never

  it('names them by the tool, tells twins apart by their tail, and keeps the file out of the title', () => {
    const [, working] = railGroups(
      {
        live: [observed('sess-aaa1'), observed('sess-bbb2')],
        handoffs: [],
      },
      Date.parse('2026-10-15T10:02:00Z'),
    )
    const titles = working.rows.map((r) => r.title).sort()
    expect(titles).toEqual([
      'Claude Code \u00b7 aaa1',
      'Claude Code \u00b7 bbb2',
    ])
    // The tool is the title: the caption does not say it again.
    expect(working.rows.every((r) => r.meta === null)).toBe(true)
  })
})

describe('operated runs in the rail', () => {
  it('lists a launched run by its name, in the group its state says', () => {
    const now = Date.parse('2026-10-01T11:00:00Z')
    const groups = railGroups(
      {
        live: [],
        handoffs: [],
        runs: [
          {
            run_ref: 'r1',
            name: 'What is in this folder?',
            state: 'running',
            provider_driver: '',
            started_at: '2026-10-01T10:58:00Z',
          } as never,
          {
            run_ref: 'r2',
            name: 'Codex in app',
            state: 'waiting_approval',
            provider_driver: 'codex',
          } as never,
          {
            run_ref: 'r3',
            name: '',
            state: 'stopped',
            provider_driver: 'codex',
          } as never,
        ],
      },
      now,
    )
    const [needs, working, earlier] = groups
    expect(working.rows[0]).toMatchObject({
      title: 'What is in this folder?',
      // The tool by its own name, never its driver key: «claude · data-pipelines» read as a slug.
      meta: 'Claude Code',
      driver: 'claude',
      minutes: 2,
      href: '/sessions?session=run%3Ar1',
    })
    expect(needs.rows[0]).toMatchObject({
      title: 'Codex in app',
      meta: 'Codex',
      driver: 'codex',
    })
    // No name and no prompt: the run is called by its tool, never left untitled.
    expect(earlier.rows[0]).toMatchObject({ title: 'Codex', reference: 'r3' })
  })

  it('a run that answered and waits for input is Idle and listed under Earlier, not Working', () => {
    const [needs, working, earlier] = railGroups(
      {
        live: [],
        handoffs: [],
        runs: [
          {
            run_ref: 'r-wait',
            name: 'Answered, waiting',
            state: 'idle',
            provider_driver: 'claude',
          } as never,
          {
            run_ref: 'r-busy',
            name: 'Still answering',
            state: 'running',
            provider_driver: 'claude',
          } as never,
        ],
      },
      Date.parse('2026-10-01T11:00:00Z'),
    )
    expect(needs.rows).toHaveLength(0)
    expect(working.rows.map((row) => row.title)).toEqual(['Still answering'])
    expect(earlier.rows[0]).toMatchObject({
      title: 'Answered, waiting',
      state: 'idle',
    })
  })

  it('a running session whose tool call waits for an approval needs you, and opens the request (HU-R12)', () => {
    const now = Date.parse('2026-10-01T11:00:00Z')
    const [needs, working] = railGroups(
      {
        live: [],
        handoffs: [],
        runs: [
          {
            run_ref: 'r9',
            name: 'Fix the build',
            state: 'running',
            provider_driver: 'claude',
            pending_approval_ref: 'apr_7',
          } as never,
        ],
      },
      now,
    )
    expect(working.rows).toHaveLength(0)
    expect(needs.rows[0]).toMatchObject({
      title: 'Fix the build',
      state: 'need',
      to: '/permissions',
      href: '/permissions?tab=approvals&approval=apr_7',
    })
  })

  it('a launch held for its approval needs you, and opens that approval', () => {
    const [needs] = railGroups(
      {
        live: [],
        handoffs: [],
        runs: [
          {
            run_ref: 'r6',
            name: 'Writes a classified folder',
            state: 'waiting_approval',
            provider_driver: 'codex',
            approval_ref: 'apr_launch',
          } as never,
        ],
      },
      Date.parse('2026-10-01T11:00:00Z'),
    )
    expect(needs.rows[0]).toMatchObject({
      title: 'Writes a classified folder',
      state: 'need',
      to: '/permissions',
      href: '/permissions?tab=approvals&approval=apr_launch',
    })
  })

  it('a running run whose launch was approved opens the session, not the old approval', () => {
    const [, working] = railGroups(
      {
        live: [],
        handoffs: [],
        runs: [
          {
            run_ref: 'r5',
            name: 'Approved',
            state: 'running',
            approval_ref: 'apr_launch',
          } as never,
        ],
      },
      Date.parse('2026-10-01T11:00:00Z'),
    )
    expect(working.rows[0]).toMatchObject({
      title: 'Approved',
      to: '/sessions',
      href: '/sessions?session=run%3Ar5',
    })
  })

  it('files a session the person snoozed under Snoozed only, and one they marked done under Earlier', () => {
    const [needs, working, earlier, snoozed] = railGroups(
      {
        live: [],
        handoffs: [],
        runs: [
          {
            run_ref: 'r8',
            name: 'Snoozed',
            state: 'running',
            provider_driver: 'claude',
            snoozed_until: '2030-01-02T09:00:00Z',
          } as never,
          {
            run_ref: 'r9',
            name: 'Done but asking',
            state: 'running',
            provider_driver: 'claude',
            provider_auth_state: 'required',
            done: true,
          } as never,
        ],
      },
      Date.parse('2026-10-01T11:00:00Z'),
    )
    expect(needs.total).toBe(0)
    expect(working.total).toBe(0)
    expect(earlier.rows.map((row) => row.title)).toEqual(['Done but asking'])
    // Out of every list and count, and still where the command menu searches.
    expect(snoozed.id).toBe('snoozed')
    expect(snoozed.rows.map((row) => row.title)).toEqual(['Snoozed'])
  })

  it('files an archived session under Archived only, counted nowhere', () => {
    const groups = railGroups(
      {
        live: [],
        handoffs: [],
        runs: [
          {
            run_ref: 'r10',
            name: 'Archived but asking',
            state: 'running',
            provider_driver: 'claude',
            provider_auth_state: 'required',
            archived_at: '2026-10-21T12:00:00Z',
          } as never,
        ],
      },
      Date.parse('2026-10-01T11:00:00Z'),
    )
    expect(groups.map((g) => [g.id, g.total])).toEqual([
      ['needsYou', 0],
      ['working', 0],
      ['earlier', 0],
      ['snoozed', 0],
      ['archived', 1],
    ])
    expect(groups[4].rows.map((row) => row.title)).toEqual([
      'Archived but asking',
    ])
  })

  it('a run whose provider needs a login needs you, as Sessions files it', () => {
    const [needs, working] = railGroups(
      {
        live: [],
        handoffs: [],
        runs: [
          {
            run_ref: 'r7',
            name: 'Needs a login',
            state: 'running',
            provider_driver: 'claude',
            provider_auth_state: 'required',
          } as never,
        ],
      },
      Date.parse('2026-10-01T11:00:00Z'),
    )
    expect(working.rows).toHaveLength(0)
    expect(needs.rows[0]).toMatchObject({
      title: 'Needs a login',
      state: 'need',
    })
  })

  it('a stopped run with a stale approval reference is not waiting', () => {
    const [needs, , earlier] = railGroups(
      {
        live: [],
        handoffs: [],
        runs: [
          {
            run_ref: 'r8',
            name: 'Old',
            state: 'stopped',
            pending_approval_ref: 'apr_1',
          } as never,
        ],
      },
      Date.parse('2026-10-01T11:00:00Z'),
    )
    expect(needs.rows).toHaveLength(0)
    expect(earlier.rows[0]).toMatchObject({ title: 'Old', to: '/sessions' })
  })

  it('two sessions with the same name are told apart by their tail', () => {
    const name =
      'Read the repository and write a short summary of what each package'
    const [, working] = railGroups(
      {
        live: [],
        handoffs: [],
        runs: [
          {
            run_ref: '01a0f8bd-0000-7000-8000-00000000aaa1',
            name,
            state: 'running',
          } as never,
          {
            run_ref: '01a0f8bd-0000-7000-8000-00000000bbb2',
            name,
            state: 'running',
          } as never,
          {
            run_ref: '01a0f8bd-0000-7000-8000-00000000ccc3',
            name: 'Something else',
            state: 'running',
          } as never,
        ],
      },
      Date.parse('2026-10-01T11:00:00Z'),
    )
    const titles = working.rows.map((r) => r.title)
    expect(new Set(titles).size).toBe(3)
    expect(titles).toContain('Something else')
    expect(titles.filter((t) => t?.startsWith(name))).toHaveLength(2)
  })
})

describe('aliveSessions: what a stop of every agent would end', () => {
  it('counts idle and waiting sessions with the working ones, and no ended one', () => {
    const run = (run_ref: string, state: string) =>
      ({ run_ref, name: run_ref, state, provider_driver: '' }) as never
    expect(
      aliveSessions({
        live: [],
        handoffs: [],
        runs: [
          run('working', 'running'),
          run('idle', 'idle'),
          run('waiting', 'waiting_approval'),
          run('ended', 'stopped'),
        ],
      }),
    ).toBe(3)
  })
})

describe('openSessions: the total the list shows', () => {
  it('leaves out what the list folds away, archived and snoozed, as the list does', () => {
    const run = (run_ref: string, state: string, more: object = {}) =>
      ({ run_ref, name: run_ref, state, provider_driver: '', ...more }) as never
    const sources = {
      live: [],
      handoffs: [],
      runs: [
        run('working', 'running'),
        run('idle', 'idle'),
        run('archived', 'running', { archived_at: '2026-10-21T12:00:00Z' }),
        run('snoozed', 'running', { snoozed_until: '2030-01-02T09:00:00Z' }),
        run('ended', 'stopped'),
      ],
    }
    expect(openSessions(sources)).toBe(2)
    // Stop all still counts every session it would end.
    expect(aliveSessions(sources)).toBe(4)
  })
})

// Whoever holds oversight is sent everybody's sessions in the same read.
describe('ownSources: the sessions the shell lists and counts', () => {
  const run = (run_ref: string, by?: string, more: object = {}) =>
    ({
      run_ref,
      name: run_ref,
      state: 'running',
      transport: 'stream-json',
      provider_driver: 'claude',
      ...(by ? { acts_for: { kind: 'user', user_id: by } } : {}),
      ...more,
    }) as never
  const observed = (session_ref: string) =>
    ({
      session_ref,
      attribution: 'legacy',
      cc_state: 'active',
      provider: 'claude',
    }) as never
  const names = (sources: Parameters<typeof railGroups>[0]) =>
    railGroups(sources, 0).flatMap((g) => g.rows.map((r) => r.reference))

  it('leaves out what another person launched, with what was observed of it', () => {
    const everybody = {
      live: [observed('claude-ana'), observed('claude-me'), observed('shell')],
      handoffs: [],
      runs: [
        run('mine', 'me', { claude_session_id: 'claude-me' }),
        run('hers', 'ana', { claude_session_id: 'claude-ana' }),
      ],
    }
    expect(names(everybody)).toHaveLength(3)
    const own = ownSources(everybody, 'me')
    expect(own.runs).toEqual([everybody.runs[0]])
    expect(own.live).toEqual([everybody.live[1], everybody.live[2]])
    // Hers left whole: nothing of it stays behind as an observed session of nobody.
    expect(names(own)).toHaveLength(2)
    expect(openSessions(own)).toBe(2)
  })

  it('keeps a session no person launched, and one older than the launcher record', () => {
    const sources = {
      live: [],
      handoffs: [],
      runs: [
        run('old'),
        run('scheduled', undefined, { acts_for: { kind: 'service' } }),
      ],
    }
    expect(ownSources(sources, 'me')).toBe(sources)
  })

  it('takes a session for whose run it is now, not for who had it before', () => {
    const same = { claude_session_id: 'moved' }
    const sources = {
      live: [],
      handoffs: [],
      runs: [
        run('before', 'ana', { ...same, state: 'stopped' }),
        run('now', 'me', same),
      ],
    }
    expect(ownSources(sources, 'me').runs).toHaveLength(2)
    expect(ownSources(sources, 'ana').runs).toHaveLength(0)
  })
})

// A person's own folder lives in a directory named by their account's id; «My files» is its
// name. The sidebar never paints that id where the folder has a name.
describe('a launched run in a registered folder', () => {
  const ACCOUNT = '0b6f6c1e-9d2a-4f3b-8c7d-5e4a3b2c1d0f'
  const now = Date.parse('2026-10-01T11:00:00Z')
  const run = (over: Record<string, unknown> = {}) =>
    ({
      run_ref: 'run-7c1d',
      state: 'running',
      provider_driver: 'claude',
      started_at: '2026-10-01T10:58:00Z',
      workspace_ref: 'ws-personal',
      workspace_path: `/var/lib/olivares/personal/tenant-1/${ACCOUNT}`,
      ...over,
    }) as never
  const folderNames = new Map([['ws-personal', 'My files']])

  it('is called by its tool and the folder’s name, never the directory’s id', () => {
    const [, working] = railGroups(
      { live: [], handoffs: [], runs: [run()], folderNames },
      now,
    )
    const [row] = working.rows
    expect(row!.title).toBe('Claude Code · My files')
    expect(JSON.stringify(row)).not.toContain(ACCOUNT)
  })

  it('keeps its typed name and says the folder by name beside it', () => {
    const [, working] = railGroups(
      {
        live: [],
        handoffs: [],
        runs: [run({ name: 'Sort the invoices' })],
        folderNames,
      },
      now,
    )
    const [row] = working.rows
    expect(row!.title).toBe('Sort the invoices')
    expect(row!.meta).toBe('Claude Code · My files')
    expect(row!.folder).toBe('My files')
  })

  it('falls back to the directory’s name while the names are not read', () => {
    const [, working] = railGroups(
      {
        live: [],
        handoffs: [],
        runs: [
          run({ workspace_ref: 'ws-shop', workspace_path: '/srv/work/shop' }),
        ],
      },
      now,
    )
    expect(working.rows[0]!.title).toBe('Claude Code · shop')
  })
})

// The rail is on every page: the folders whose names it reads are those of the rows it
// draws, under the cap, and no other.
describe('the folders a rail reads', () => {
  const now = Date.parse('2026-10-01T11:00:00Z')
  const running = (i: number) =>
    ({
      run_ref: `run-${i}`,
      state: 'running',
      provider_driver: 'claude',
      started_at: '2026-10-01T10:58:00Z',
      workspace_ref: `ws-${i}`,
      workspace_path: `/srv/work/f${i}`,
    }) as never

  it('are the drawn rows’ folders, each once, under the cap', () => {
    const runs = Array.from({ length: 12 }, (_, i) => running(i))
    const groups = railGroups({ live: [], handoffs: [], runs }, now)
    const refs = railFolderRefs(groups)
    expect(refs).toHaveLength(RAIL_ROWS_PER_GROUP)
    expect(new Set(refs).size).toBe(refs.length)
  })

  it('are none of a group the caller does not draw', () => {
    const groups = railGroups(
      { live: [], handoffs: [], runs: [running(1)] },
      now,
    )
    expect(railFolderRefs(groups, ['needsYou'])).toEqual([])
    expect(railFolderRefs(groups)).toEqual(['ws-1'])
  })
})

describe('the tool and the model of a row', () => {
  it('carries the driver and the model the run ran on, for the mark and the line under the name', () => {
    const [, working] = railGroups(
      {
        live: [],
        handoffs: [],
        runs: [
          {
            run_ref: 'r-oc',
            name: 'Write docs for the export API',
            state: 'running',
            provider_driver: 'opencode',
            model_ref: 'claude-sonnet-5-5',
            usage_model_ref: 'claude-sonnet-5-5-20261101',
          } as never,
        ],
      },
      Date.parse('2026-10-01T11:00:00Z'),
    )
    expect(working.rows[0]).toMatchObject({
      driver: 'opencode',
      model: 'claude-sonnet-5-5-20261101',
      meta: 'OpenCode',
    })
  })
})
